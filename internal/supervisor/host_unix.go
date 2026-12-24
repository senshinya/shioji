//go:build (darwin && !ios) || (linux && !android)

package supervisor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"golang.org/x/sys/unix"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"shioji/internal/devicehealth"
	"shioji/internal/domain"
	"shioji/internal/managedexec"
	"shioji/internal/protocol"
	"shioji/internal/store"
	"sync"
	"syscall"
	"time"
)

type Options struct {
	DisableBackground      func(context.Context) (domain.BackgroundService, error)
	LegacyInstall          *LegacyInstall
	Directory, InitialPath string
	Arguments              []string
	Verify                 func(context.Context, string) (string, domain.WorkerBuild, error)
	Select                 func(string) error
	// Internal test clocks; the product uses the defaults below.
	ReadyTimeout, DrainTimeout, StopGrace, KillWait time.Duration
	PrepareDrainTimeout, PrepareDrainRetryInterval  time.Duration
	RetryMin, RetryMax                              time.Duration
}
type child struct {
	lifecycle *lifecycleClient
	cmd       *exec.Cmd
	identity  managedexec.ProcessInfo
	instance  string
	build     domain.WorkerBuild
	done      chan struct{}
	err       error
	startedAt time.Time
}
type host struct {
	background        *backgroundOperation
	health            serviceHealth
	retry             crashRetry
	updateID          string
	readyDone         bool
	options           Options
	journal           journal
	instance          string
	mu                sync.Mutex
	child             *child
	device            string
	updating, blocked bool
	wake              chan struct{}
	cancelUpdate      context.CancelFunc
	updateDone        chan struct{}
	ctx               context.Context
}

func Run(ctx context.Context, o Options) error {
	if o.ReadyTimeout == 0 {
		o.ReadyTimeout = 3 * time.Minute
	}
	if o.DrainTimeout == 0 {
		o.DrainTimeout = 30 * time.Second
	}
	if o.StopGrace == 0 {
		o.StopGrace = 8 * time.Second
	}
	if o.KillWait == 0 {
		o.KillWait = 5 * time.Second
	}
	if !filepath.IsAbs(o.Directory) || o.Verify == nil || o.Select == nil {
		return errors.New("incomplete supervisor configuration")
	}
	if err := os.MkdirAll(o.Directory, 0700); err != nil {
		return err
	}
	st, err := os.Lstat(o.Directory)
	if err != nil {
		return err
	}
	owner, ok := st.Sys().(*syscall.Stat_t)
	if !ok || !st.IsDir() || st.Mode().Perm() != 0700 || owner.Uid != uint32(os.Getuid()) {
		return errors.New("unsafe supervisor directory")
	}
	var lease *os.File
	if o.LegacyInstall != nil {
		lease = o.LegacyInstall.Lease
		if lease == nil {
			return errors.New("missing installation control lease")
		}
		actual, e := lease.Stat()
		expected, e2 := os.Lstat(filepath.Join(o.Directory, "supervisor.lock"))
		if e != nil || e2 != nil || !os.SameFile(actual, expected) {
			return errors.New("installation control lease changed")
		}
		if e = unix.Flock(int(lease.Fd()), unix.LOCK_EX|unix.LOCK_NB); e != nil {
			return e
		}
	} else {
		lease, err = AcquireLease(o.Directory)
		if err != nil {
			return err
		}
	}
	defer lease.Close()
	if o.LegacyInstall == nil {
		pending, ok, err := PendingInstallation(o.Directory)
		if err != nil {
			return err
		}
		if ok {
			if pending.ExecutionRegistration != "" && pending.ExecutionRegistration != ExecutionRegistrationEnabled {
				return errors.New("执行服务正在刷新系统注册，等待交接完成")
			}
			// The SSH installer has released both source processes and its
			// control lease. Only this Runtime-owned host may open admission.
			device, schema, err := store.ReadWorkerIdentity(ctx, o.Directory)
			if err != nil || device != pending.DeviceID || pending.Input.BuildID == "" ||
				pending.SourceSchema > 0 && schema != pending.SourceSchema ||
				pending.SourceSchema == 0 && pending.TargetSchema > 0 && schema != pending.TargetSchema {
				return errors.New("installation handoff device or schema changed")
			}
			o.LegacyInstall = &LegacyInstall{Operation: pending, Lease: lease}
		}
	}

	path := filepath.Join(o.Directory, "supervisor.sock")
	if existing, e := os.Lstat(path); e == nil {
		if existing.Mode()&os.ModeSocket == 0 {
			return errors.New("refusing to replace non-socket control path")
		}
		if err = os.Remove(path); err != nil {
			return err
		}
	} else if !os.IsNotExist(e) {
		return e
	}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return err
	}
	defer listener.Close()
	if err = os.Chmod(path, 0600); err != nil {
		return err
	}
	h := &host{options: o, journal: journal{filepath.Join(o.Directory, "supervisor")}, instance: domain.NewID(), wake: make(chan struct{}, 1), ctx: ctx}
	if err = h.loadHealth(); err != nil {
		return err
	}
	identity, schema, identityErr := store.ReadWorkerIdentity(ctx, o.Directory)
	if identityErr == nil {
		h.device = identity
		h.health.DeviceID, h.health.Schema = identity, schema
	}
	var recovered Operation
	if o.LegacyInstall != nil {
		recovered = o.LegacyInstall.Operation
		recovered.Phase = "observing"
		err = h.journal.save(recovered)
		if err == nil {
			h.health = serviceHealth{Phase: "installing", DeviceID: recovered.DeviceID, Schema: schema}
			err = h.saveHealth()
		}
	} else if current, interrupted := InterruptedSchemaControl(o.Directory); interrupted {
		recovered, err = h.recoverSchemaMigration(ctx, current)
		if err == nil && recovered.Phase == "rolled-back" {
			h.health.Phase, h.health.Error = "reconnecting", ""
		}
	} else {
		recovered, err = h.journal.recover()
	}
	if err != nil {
		return err
	}

	h.blocked = recovered.Phase == "blocked" || h.health.Phase == "blocked" && !h.health.CrashLoop
	go h.serve(listener)
	go h.monitor()
	if o.LegacyInstall != nil && recovered.SourceSchema > 0 {
		h.finishSchemaBootstrap(ctx, recovered)
	} else if !h.blocked {
		paused := recovered.Phase == "applied" || recovered.Phase == "rolled-back" || o.LegacyInstall != nil
		opID := ""
		if paused {
			opID = recovered.Input.ID
		}
		h.mu.Lock()
		h.updateID = opID
		h.mu.Unlock()
		if o.LegacyInstall != nil {
			// This is still an uncommitted candidate. Its first failure must
			// retain the installation handoff rather than retry another writer.
			path, build, verifyErr := o.Verify(ctx, recovered.Input.BuildID)
			err = verifyErr
			if err == nil {
				var candidate *child
				candidate, err = h.launch(path, build, true, opID)
				if err == nil {
					var ready Ready
					end := Measure(h.options.Directory, opID, "candidate-ready")
					ready, err = h.ready(ctx, candidate, true)
					end(err)
					if err == nil && ready.DeviceID != recovered.DeviceID {
						err = errors.New("installed candidate device identity changed")
					}
				}
				if err == nil {
					h.mu.Lock()
					h.child = candidate
					h.device = recovered.DeviceID
					h.mu.Unlock()
				} else if candidate != nil {
					err = errors.Join(err, h.stopExact(candidate, o.StopGrace))
				}
			}
		} else {
			// Applied/rolled-back selections may start paused until resume;
			// they retain ordinary dependency and endpoint retry semantics.
			err = h.startSelectedRetry(o.InitialPath, paused, opID)
		}
		if ctx.Err() != nil {
			return nil
		}
		if err == nil && o.LegacyInstall != nil {
			if h.device != recovered.DeviceID || h.child.build.BuildID != recovered.Input.BuildID {
				err = errors.New("installed candidate identity differs from accepted update")
			} else {
				err = o.Select(recovered.Input.BuildID)
				if err == nil {
					err = h.phase(&recovered, "applied")
				}
			}
		}
		committed := false
		if err == nil && paused {
			expected := recovered.Input.BuildID
			if recovered.Phase == "rolled-back" {
				expected = recovered.PreviousBuild
			}
			if h.child.build.BuildID != expected {
				err = errors.New("selected build differs from committed receipt")
			} else {
				h.completeCommitted(h.child, opID, h.resume(ctx, h.child, opID))
				committed = true
			}
		}
		if err != nil {
			if e := h.blockStartup(err); e != nil {
				return errors.Join(err, e)
			}
		} else if !committed {
			h.mu.Lock()
			h.readyDone = true
			h.updateID = ""
			h.health.Phase, h.health.Error = "ready", ""
			h.health.CrashLoop = false
			err = h.saveHealth()
			h.mu.Unlock()
			if err != nil {
				return err
			}
		}
	}

	for {
		h.mu.Lock()
		c := h.child
		var exited <-chan struct{}
		if c != nil && !h.updating && !h.blocked && !h.backgroundStopping() {
			exited = c.done
		}
		h.mu.Unlock()
		select {
		case <-ctx.Done():
			h.mu.Lock()
			if h.cancelUpdate != nil {
				h.cancelUpdate()
			}
			pending := h.updateDone
			h.mu.Unlock()
			if pending != nil {
				select {
				case <-pending:
				case <-time.After(o.DrainTimeout + o.StopGrace + o.KillWait):
					return errors.New("update coordinator did not stop")
				}
			}
			h.mu.Lock()
			c = h.child
			h.mu.Unlock()
			if _, interrupted := InterruptedSchemaControl(o.Directory); interrupted {
				// The original writer already gave its drain receipt. If a
				// paused candidate exists, leave the migration receipt intact
				// for rollback on the next start.
				if c != nil {
					return h.stopExact(c, o.StopGrace)
				}
				return nil
			}
			if c != nil {
				select {
				case <-c.done:
					return nil // A crash is not an unconfirmed update handoff.
				default:
				}
				id := "shutdown-" + domain.NewID()
				err := h.shutdown(c, id, o.DrainTimeout)
				if err != nil {
					record := Operation{Input: domain.WorkerReplacement{ID: id, ExpectedBuildID: c.build.BuildID, BuildID: c.build.BuildID, Policy: "immediate", Explicit: true}, Phase: "blocked", Instance: h.instance, DeviceID: h.device, SourcePID: c.cmd.Process.Pid, SourceInstance: c.instance, PreviousBuild: c.build.BuildID, Error: err.Error(), Created: time.Now().UTC()}
					h.mu.Lock()
					_ = h.journal.save(record)
					h.mu.Unlock()
				}
				return err
			}
			return nil
		case <-h.wake:
		case <-exited:
			h.mu.Lock()
			// A source drained by a newly accepted update is an expected exit,
			// even if this select began before that update was accepted.
			if h.child != c || h.updating || h.blocked || h.backgroundStopping() {
				h.mu.Unlock()
				continue
			}
			h.readyDone = false
			attempt, exhausted := h.retry.failed(time.Now(), c.startedAt)
			h.health.Phase = "restarting"
			if exhausted {
				h.health.Phase = "blocked"
				h.health.Error = "执行服务在 5 分钟内异常退出 10 次，已停止自动重启"
				h.health.CrashLoop = true
				h.blocked = true
			}
			err = h.saveHealth()
			h.mu.Unlock()
			if err != nil {
				_ = h.blockHealth(err)
				continue
			}
			if exhausted {
				continue
			}
			timer := time.NewTimer(crashRetryDelay(attempt, o.RetryMin, o.RetryMax, 0))
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil
			case <-timer.C:
			}
			// No unknown prompt is replayed; the worker reconciles accepted records.
			if err = h.startSelectedRetry(o.InitialPath, false, ""); err != nil {
				if ctx.Err() != nil {
					return nil
				}
				_ = h.blockStartup(err)
				continue
			}
			h.mu.Lock()
			h.readyDone = true
			h.updateID = ""
			h.health.Phase, h.health.Error = "ready", ""
			err = h.saveHealth()
			h.mu.Unlock()
			if err != nil {
				_ = h.blockHealth(err)
			}
		}
	}
}
func (h *host) signalWake() {
	select {
	case h.wake <- struct{}{}:
	default:
	}
}
func (h *host) serve(l *net.UnixListener) {
	for {
		conn, err := l.AcceptUnix()
		if err != nil {
			return
		}
		go func() {
			defer conn.Close()
			conn.SetDeadline(time.Now().Add(10 * time.Minute))
			if localPrincipal(conn) != nil {
				return
			}
			var req Request
			if err := json.NewDecoder(io.LimitReader(conn, 1<<20)).Decode(&req); err != nil {
				return
			}
			var reply response
			var err error
			var after func()
			if req.Action == "background-stop" || req.Action == "background-status" {
				reply.Background, after, err = h.backgroundControl(req)
			} else {
				reply.Operation, err = h.control(req)
			}
			if err != nil {
				reply.Error = err.Error()
				var remote *protocol.RemoteError
				if errors.As(err, &remote) {
					reply.Code = remote.Code
				} else {
					reply.Code = "receiptUnknown"
				}
			}
			_ = json.NewEncoder(conn).Encode(reply)
			// The request never waits inside the worker being unregistered.
			// A lost reply is queried by ID; the accepted action is not replayed.
			if after != nil {
				go after()
			}
		}()
	}
}
func (h *host) control(req Request) (Operation, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	switch req.Action {
	case "schema-capability":
		return Operation{DeviceID: h.device, Phase: "schema-capable"}, nil
	case "source":
		if !h.readyDone || h.blocked || h.updating || h.backgroundStopping() || h.child == nil {
			return Operation{}, errors.New("execution service is not ready for handoff")
		}
		// Keep the current receipt identity for the existing bootstrap's
		// before/after concurrency checks; only refresh the actual writer.
		op, err := h.journal.current()
		if err != nil {
			return op, err
		}
		if op.Input.ID == "" {
			op.DeviceID, op.Phase = h.device, "ready"
		}
		op.SourcePID, op.SourceInstance = h.child.cmd.Process.Pid, h.child.instance
		return op, nil
	case "status":
		var op Operation
		var err error
		if req.ID == "" {
			op, err = h.journal.current()
		} else {
			op, err = h.journal.load(req.ID)
		}
		if err == nil && op.Input.ID == "" {
			op.DeviceID = h.device
			op.Phase = "starting"
			if h.readyDone && !h.blocked {
				op.Phase = "ready"
			}
			if h.blocked {
				op.Phase = "blocked"
			}
			if h.child != nil {
				op.SourcePID = h.child.cmd.Process.Pid
			}
		}
		if err == nil && req.ID == "" && !h.updating && h.health.Phase == "blocked" {
			op.Phase, op.Error = "blocked", h.health.Error
			if op.DeviceID == "" {
				op.DeviceID = h.health.DeviceID
			}
		}
		// Applied is persisted before resume, but is published as complete only
		// after the captured candidate actually opens acceptance.
		if err == nil && h.updateID == op.Input.ID && h.updateID != "" && (op.Phase == "applied" || op.Phase == "rolled-back") {
			op.Phase = "observing"
		}
		if err == nil && req.ID == "" && !h.updating && h.health.Phase == "reconnecting" {
			op.Phase, op.Error = h.health.Phase, h.health.Error
		}
		return op, err
	case "repair":
		return h.beginRepair(req)
	case "cancel":
		o, err := h.journal.load(req.ID)
		if err != nil {
			return o, err
		}
		if req.DeviceID != "" && req.DeviceID != o.DeviceID {
			return o, &protocol.RemoteError{Code: "notSent", Message: "更新不属于所选设备"}
		}
		if o.Terminal() {
			return o, nil
		}
		if o.Phase != "preparing" && o.Phase != "waiting" {
			return o, errors.New("切换已经开始，不能取消")
		}
		if h.cancelUpdate != nil {
			h.cancelUpdate()
		}
		return o, nil
	case "start":
		if req.DeviceID != "" && req.DeviceID != h.device {
			return Operation{}, &protocol.RemoteError{Code: "notSent", Message: "更新不属于所选设备"}
		}
		if h.ctx.Err() != nil {
			return Operation{}, &protocol.RemoteError{Code: "notSent", Message: "服务控制正在关闭"}
		}
		if h.blocked {
			return Operation{}, &protocol.RemoteError{Code: "notSent", Message: "服务切换未确认；保留原数据，请使用可信兼容安装器修复"}
		}
		if req.Input.Policy == "immediate" && !req.Input.Explicit {
			return Operation{}, &protocol.RemoteError{Code: "notSent", Message: "立即更新需要明确确认"}
		}
		if prior, err := h.journal.load(req.Input.ID); err == nil {
			if prior.Input != req.Input {
				return prior, &protocol.RemoteError{Code: "notSent", Message: "更新标识与原目标不同"}
			}
			return prior, nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return prior, err
		}
		if active, e := h.journal.current(); e == nil && active.Input.ID != "" && active.Input.ExpectedBuildID == req.Input.ExpectedBuildID && active.Input.BuildID == req.Input.BuildID &&
			active.Input.Policy == req.Input.Policy && active.Input.RuntimeHandoff == req.Input.RuntimeHandoff && active.Input.SchemaMigration == req.Input.SchemaMigration && (!active.Terminal() || active.Phase == "applied") {
			if h.updating && (active.Phase == "applied" || active.Phase == "rolled-back") {
				active.Phase = "observing"
			}
			return active, nil
		}
		if h.backgroundStopping() || h.background != nil && !h.background.isDone() || h.updating || h.updateID != "" || !h.readyDone || h.child == nil || h.device == "" {
			return Operation{}, &protocol.RemoteError{Code: "notSent", Message: "服务尚未就绪或已有不同更新"}
		}
		if h.child.build.BuildID != req.Input.ExpectedBuildID || req.Input.BuildID == req.Input.ExpectedBuildID {
			return Operation{}, &protocol.RemoteError{Code: "notSent", Message: "执行服务版本已变化，请重新检查"}
		}
		o, err := h.journal.accept(req.Input, h.instance, h.device)
		if err != nil {
			if errors.Is(err, errAutomaticHeld) {
				return o, &protocol.RemoteError{Code: "notSent", Message: err.Error()}
			}
			return o, err
		}
		o.SourceInstance = h.child.instance
		o.SourcePID = h.child.cmd.Process.Pid
		if err = h.journal.save(o); err != nil {
			return o, err
		}
		h.updating = true
		h.updateID = o.Input.ID
		ctx, cancel := context.WithCancel(h.ctx)
		h.cancelUpdate = cancel
		old := h.child
		done := make(chan struct{})
		h.updateDone = done
		go func() { defer close(done); h.update(ctx, o, old) }()
		h.signalWake()
		return o, nil
	default:
		return Operation{}, errors.New("unknown supervisor command")
	}
}
func (h *host) workerCall(ctx context.Context, c *child, method string, in, out any) error {
	client, err := protocol.Dial(ctx, func(ctx context.Context) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", filepath.Join(h.options.Directory, "worker.sock"))
	}, "")
	if err != nil {
		return err
	}
	defer client.Close()
	if client.Worker == nil || client.Worker.BuildID != c.build.BuildID {
		return errors.New("worker build differs from captured child")
	}
	return client.Call(ctx, method, in, out)
}
func (h *host) launch(path string, b domain.WorkerBuild, paused bool, op string) (*child, error) {
	c := &child{instance: domain.NewID(), build: b, done: make(chan struct{}), startedAt: time.Now()}
	args := append([]string{}, h.options.Arguments...)
	args = append(args, "--service-child")
	c.cmd = exec.Command(path, args...)
	c.cmd.Env = append(os.Environ(), "SHIOJI_WORKER_INSTANCE="+c.instance, "SHIOJI_SUPERVISOR_OPERATION="+op, fmt.Sprintf("SHIOJI_WORKER_PAUSED=%t", paused))
	if b.PrivateControl > 0 {
		control, inherited, err := lifecyclePair()
		if err != nil {
			return nil, err
		}
		c.lifecycle = control
		c.cmd.ExtraFiles = []*os.File{inherited}
		c.cmd.Env = append(c.cmd.Env, lifecycleFDEnv+"=3")
		defer inherited.Close()
	}
	c.cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	c.cmd.Stdout = os.Stdout
	c.cmd.Stderr = os.Stderr
	if err := c.cmd.Start(); err != nil {
		if c.lifecycle != nil {
			c.lifecycle.Close()
		}
		return nil, err
	}
	list, err := managedexec.Processes()
	if err == nil {
		for _, p := range list {
			if p.Identity.PID == c.cmd.Process.Pid {
				c.identity = p
				break
			}
		}
	}
	go func() {
		c.err = c.cmd.Wait()
		if c.lifecycle != nil {
			c.lifecycle.Close()
		}
		close(c.done)
	}()
	h.mu.Lock()
	h.child = c
	h.mu.Unlock()
	if c.identity.Identity.PID == 0 {
		return c, errors.New("started worker identity could not be observed")
	}
	return c, nil
}
func (h *host) ready(ctx context.Context, c *child, paused bool) (Ready, error) {
	var out Ready
	wait, cancel := context.WithTimeout(ctx, h.options.ReadyTimeout)
	defer cancel()
	tick := time.NewTicker(40 * time.Millisecond)
	defer tick.Stop()
	for {
		call, stop := context.WithTimeout(wait, time.Second)
		err := h.workerCall(call, c, "worker.local-ready", Control{Instance: c.instance}, &out)
		stop()
		if err == nil && out.PID == c.cmd.Process.Pid && out.Instance == c.instance && out.Build.BuildID == c.build.BuildID && out.DeviceID != "" && out.Paused == paused && managedexec.ProcessState(c.identity) == "running" {
			return out, nil
		}
		select {
		case <-c.done:
			return out, errors.New("candidate exited before local ready")
		case <-wait.Done():
			return out, wait.Err()
		case <-tick.C:
		}
	}
}
func (h *host) startSelected(initial string, paused bool, op string) error {
	prepare, cancel := context.WithTimeout(h.ctx, 8*time.Minute)
	path, b, err := h.options.Verify(prepare, "")
	cancel()
	if err != nil {
		return err
	}
	if path == "" {
		path = initial
	}
	c, err := h.launch(path, b, paused, op)
	if err != nil {
		if c != nil {
			if stop := h.stopExact(c, h.options.StopGrace); stop != nil {
				return PermanentStartup(errors.Join(err, stop))
			}
		}
		if c != nil {
			err = errors.Join(err, c.err)
		}
		return err
	}
	ready, err := h.ready(h.ctx, c, paused)
	if err != nil {
		if stop := h.stopExact(c, h.options.StopGrace); stop != nil {
			return PermanentStartup(errors.Join(err, stop))
		}
		return errors.Join(err, c.err)
	}
	h.mu.Lock()
	h.child = c
	h.device = ready.DeviceID
	h.health.DeviceID, h.health.BuildID, h.health.Schema = ready.DeviceID, b.BuildID, b.Schema
	h.mu.Unlock()
	return nil
}
func (h *host) phase(o *Operation, phase string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	o.Phase = phase
	return h.journal.save(*o)
}
func (h *host) stopExact(c *child, grace time.Duration) error {
	select {
	case <-c.done:
		return nil
	default:
	}
	if managedexec.ProcessState(c.identity) == "running" {
		_ = managedexec.SignalExact(c.identity, unix.SIGTERM)
	}
	timer := time.NewTimer(grace)
	defer timer.Stop()
	select {
	case <-c.done:
		return nil
	case <-timer.C:
	}
	if managedexec.ProcessState(c.identity) == "running" {
		_ = managedexec.SignalExact(c.identity, unix.SIGKILL)
	}
	timer.Reset(h.options.KillWait)
	select {
	case <-c.done:
		return nil
	case <-timer.C:
		return errors.New("captured worker did not exit after KILL")
	}
}

var errDrainAdmission = errors.New("business became active before drain")
var errDrainExpired = errors.New("prepared update expired")
var errDrainReceiptMissing = errors.New("worker exited without a drained receipt")

func (h *host) shutdown(c *child, id string, grace time.Duration, controls ...Control) error {
	control := Control{Replacement: domain.WorkerReplacement{Policy: "immediate", Explicit: true}}
	if len(controls) > 0 {
		control = controls[0]
	}
	control.Instance, control.OperationID = c.instance, id
	ctx, cancel := context.WithTimeout(context.Background(), grace)
	defer cancel()
	// Keep a complete graceful interval after a failed business request. The
	// private channel is available even while the public socket is unavailable.
	request, stop := context.WithTimeout(ctx, min(time.Second, grace/4))
	if control.Replacement.Policy != "immediate" {
		control.AdmitBefore, _ = request.Deadline()
	}
	var ignored domain.WorkerUpdateResult
	var err error
	if c.lifecycle != nil {
		ignored, err = c.lifecycle.request(request, control)
	} else {
		err = errors.New("private lifecycle channel unavailable")
	}
	if err != nil {
		err = h.workerCall(request, c, "worker.drain", control, &ignored)
	}
	stop()
	if err == nil && !ignored.Ready {
		return errDrainAdmission
	}
	if err != nil {
		// Unknown delivery is not authority to interrupt a newly busy session.
		intent, e := ReadDrainIntent(h.options.Directory, id)
		accepted := e == nil && intent.Instance == c.instance && intent.DeviceID == h.device && intent.BuildID == c.build.BuildID
		if !accepted && !control.ExpiresAt.IsZero() && !time.Now().Before(control.ExpiresAt) {
			return errDrainExpired
		}
		if !accepted && !(control.Replacement.Policy == "immediate" && control.Replacement.Explicit) {
			// This attempt can no longer be admitted later. Keep the old writer and
			// retry from waiting rather than persisting a blocked/offline transition.
			if !control.AdmitBefore.IsZero() && !time.Now().Before(control.AdmitBefore) {
				return errDrainAdmission
			}
			return err
		}
		if managedexec.ProcessState(c.identity) == "running" {
			_ = managedexec.SignalExact(c.identity, unix.SIGTERM)
		}
	}
	select {
	case <-c.done:
	case <-ctx.Done():
		if err := h.stopExact(c, 0); err != nil {
			return err
		}
	}
	var drained Drained
	if err := readJSON(drainPath(h.options.Directory, id, c.instance), &drained); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("%w: %w", errDrainReceiptMissing, err)
		}
		return fmt.Errorf("worker exited without a drained receipt: %w", err)
	}
	if drained.PID != c.cmd.Process.Pid || drained.Instance != c.instance || drained.OperationID != id || drained.BuildID != c.build.BuildID || drained.DeviceID != h.device {
		return errors.New("drained receipt does not identify captured writer")
	}
	return nil
}
func (h *host) update(ctx context.Context, o Operation, old *child) {
	failed := func(cause error, blocked bool) {
		h.failUpdate(o, cause, blocked)
	}
	if o.ExpiresAt.IsZero() {
		o.ExpiresAt = o.Created.Add(24 * time.Hour)
	}
	if !time.Now().Before(o.ExpiresAt) {
		failed(errors.New("prepared update expired"), false)
		return
	}
	prepare, cancel := context.WithTimeout(ctx, 8*time.Minute)
	path, b, err := h.options.Verify(prepare, o.Input.BuildID)
	if err == nil && b.Schema != old.build.Schema {
		if !o.Input.Explicit || !o.Input.SchemaMigration || o.Input.Policy != "when-idle" || !b.MigratesSchema(old.build.Schema) {
			o.ReasonCode = reasonIncompatibleSchema
			err = errors.New(incompatibleSchemaError)
		} else {
			o.SourceSchema, o.TargetSchema = old.build.Schema, b.Schema
			actual, e := schemaAt(prepare, h.options.Directory, o.DeviceID)
			if e != nil {
				err = e
			} else if actual != o.SourceSchema {
				err = errors.New("实际数据库 schema 与原执行服务不一致")
			} else {
				err = schemaMigrationSpace(h.options.Directory)
			}
			if err == nil {
				err = saveSchemaPlan(h.options.Directory, o)
			}
		}
	}
	if err == nil {
		err = probeCandidate(prepare, h.options.Directory, path, b)
	}
	if err == nil && o.SourceSchema == 0 {
		var backup domain.WorkerUpdateResult
		err = h.workerCall(prepare, old, "worker.local-backup", Control{Instance: old.instance, OperationID: o.Input.ID}, &backup)
	}
	cancel()
	if err != nil {
		failed(err, false)
		return
	}
	if !time.Now().Before(o.ExpiresAt) {
		failed(errors.New("prepared update expired"), false)
		return
	}
	if err = h.phase(&o, "waiting"); err != nil {
		failed(err, false)
		return
	}
	expires := time.NewTimer(time.Until(o.ExpiresAt))
	defer expires.Stop()
	prepareTimeout := h.options.PrepareDrainTimeout
	if prepareTimeout <= 0 {
		prepareTimeout = 10 * time.Second
	}
	prepareRetry := h.options.PrepareDrainRetryInterval
	if prepareRetry <= 0 {
		prepareRetry = time.Second
	}
	const maxConsecutivePrepareErrors = 3
	consecutivePrepareErrors := 0
waitForIdle:
	for {
		if !time.Now().Before(o.ExpiresAt) {
			failed(errors.New("prepared update expired"), false)
			return
		}
		callTimeout := prepareTimeout
		if remaining := time.Until(o.ExpiresAt); remaining < callTimeout {
			callTimeout = remaining
		}
		if callTimeout <= 0 {
			failed(errors.New("prepared update expired"), false)
			return
		}
		call, stop := context.WithTimeout(ctx, callTimeout)
		var ready domain.WorkerUpdateResult
		err = h.workerCall(call, old, "worker.prepare-drain", Control{Instance: old.instance, OperationID: o.Input.ID, Replacement: o.Input, ExpiresAt: o.ExpiresAt}, &ready)
		stop()
		if err == nil && ready.Ready {
			break
		}
		if err == nil {
			consecutivePrepareErrors = 0
		} else {
			select {
			case <-old.done:
				failed(errors.New("old worker exited before drain acceptance"), false)
				return
			case <-ctx.Done():
				failed(ctx.Err(), false)
				return
			default:
			}
			if !time.Now().Before(o.ExpiresAt) {
				failed(errors.New("prepared update expired"), false)
				return
			}
			consecutivePrepareErrors++
			if consecutivePrepareErrors >= maxConsecutivePrepareErrors {
				failed(fmt.Errorf("执行服务连续未响应更新排空探测：%w", err), false)
				return
			}
		}
		select {
		case <-old.done:
			failed(errors.New("old worker exited before drain acceptance"), false)
			return
		case <-ctx.Done():
			failed(ctx.Err(), false)
			return
		case <-expires.C:
			failed(errors.New("prepared update expired"), false)
			return
		case <-time.After(prepareRetry):
		}
	}
	if old.build.PowerService || b.PowerService {
		powerExecutable := path
		if old.build.PowerService {
			powerExecutable = old.cmd.Path
		}
		power := devicehealth.PowerService{Directory: h.options.Directory, Executable: powerExecutable}
		if _, err = power.PrepareUpgrade(ctx); err != nil {
			failed(fmt.Errorf("接管保持唤醒失败：%w", err), false)
			return
		}
	}
	h.mu.Lock()
	err = ctx.Err()
	if err == nil && !time.Now().Before(o.ExpiresAt) {
		err = errors.New("prepared update expired")
	}
	if err != nil {
		h.mu.Unlock()
		failed(err, false)
		return
	}
	o.Phase = "switching"
	err = h.journal.save(o)
	h.mu.Unlock()
	if err != nil {
		failed(err, true)
		return
	}
	if err = h.shutdown(old, o.Input.ID, h.options.DrainTimeout, Control{Replacement: o.Input, ExpiresAt: o.ExpiresAt}); err != nil {
		if errors.Is(err, errDrainExpired) {
			failed(err, false)
			return
		}
		if errors.Is(err, errDrainAdmission) {
			if err = h.phase(&o, "waiting"); err != nil {
				failed(err, true)
				return
			}
			consecutivePrepareErrors = 0
			goto waitForIdle
		}
		if errors.Is(err, errDrainReceiptMissing) && ctx.Err() == nil {
			o.ReasonCode = "drain_unconfirmed"
			o.Error = err.Error()
			if recoveryErr := h.restoreSourceWithoutDrain(ctx, &o, old); recoveryErr == nil {
				return
			} else {
				err = errors.Join(err, recoveryErr)
			}
		}
		failed(err, true)
		return
	}
	if err = h.phase(&o, "observing"); err != nil {
		failed(err, true)
		return
	}
	h.finishUpdate(ctx, o, path, b)
}

func (h *host) failUpdate(o Operation, cause error, blocked bool) {
	phase := "failed"
	if errors.Is(cause, context.Canceled) && h.ctx.Err() == nil {
		o.ReasonCode = "cancelled"
	}
	if blocked {
		phase = "blocked"
	}
	o.Error = cause.Error()
	_ = h.phase(&o, phase)
	h.mu.Lock()
	h.blocked = blocked
	h.updating = false
	h.cancelUpdate = nil
	h.updateID = ""
	h.mu.Unlock()
	h.signalWake()
}

func (h *host) finishUpdate(ctx context.Context, o Operation, path string, b domain.WorkerBuild) {
	failed := func(cause error) {
		if o.SourceSchema > 0 && h.ctx.Err() != nil {
			return // Keep the precommit phase available to startup recovery.
		}
		h.failUpdate(o, cause, true)
	}
	var candidate *child
	var err error
	if o.SourceSchema > 0 {
		if err = h.phase(&o, "migrating"); err != nil {
			failed(err)
			return
		}
		migrate, stop := context.WithTimeout(ctx, 8*time.Minute)
		err = h.withSchemaLease(func() error {
			return stageSchemaMigration(migrate, h.options.Directory, o, o.SourceSchema, o.TargetSchema, func(copy string) error {
				return probeWorkerDatabase(migrate, copy, path, b)
			})
		})
		stop()
		if err == nil {
			err = h.phase(&o, "observing")
		}
	}
	if err == nil {
		end := Measure(h.options.Directory, o.Input.ID, "candidate-start")
		candidate, err = h.launch(path, b, true, o.Input.ID)
		end(err)
	}
	if err == nil {
		var ready Ready
		end := Measure(h.options.Directory, o.Input.ID, "candidate-ready")
		ready, err = h.ready(ctx, candidate, true)
		end(err)
		if err == nil && (ready.DeviceID != o.DeviceID || o.SourceSchema > 0 && ready.Build.Schema != o.TargetSchema) {
			err = errors.New("candidate device identity changed")
		}
	}
	if err != nil {
		if o.SourceSchema > 0 && h.ctx.Err() != nil {
			return
		}
		if candidate != nil {
			var e error
			if o.SourceSchema > 0 {
				// The candidate has never opened admission. Confirm process exit
				// and reacquire the data lease before replacing its private copy.
				e = h.stopExact(candidate, h.options.StopGrace)
			} else {
				e = h.shutdown(candidate, o.Input.ID+"-candidate", h.options.StopGrace)
			}
			if e != nil {
				failed(errors.Join(err, e))
				return
			}
		}
		if e := h.phase(&o, "rollback-stop"); e != nil {
			failed(e)
			return
		}
		if o.SourceSchema > 0 {
			restore, cancel := context.WithTimeout(h.ctx, time.Minute)
			e := h.withSchemaLease(func() error {
				return restoreSchemaMigration(restore, h.options.Directory, o, o.SourceSchema, o.TargetSchema)
			})
			cancel()
			if e != nil {
				failed(errors.Join(err, e))
				return
			}
			o.Error = err.Error()
		}
		previous, build, e := h.options.Verify(ctx, o.PreviousBuild)
		if e != nil {
			failed(e)
			return
		}
		restored, e := h.launch(previous, build, true, o.Input.ID)
		if e != nil {
			failed(e)
			return
		}
		ready, e := h.ready(ctx, restored, true)
		if e != nil || ready.DeviceID != o.DeviceID {
			failed(errors.New("compatible rollback failed local ready"))
			return
		}
		h.mu.Lock()
		h.child = restored
		h.mu.Unlock()
		if e = h.options.Select(o.PreviousBuild); e == nil {
			e = h.phase(&o, "rolled-back")
		}
		if e != nil {
			failed(e)
			return
		}
		candidate = restored
	} else {
		if err = h.options.Select(b.BuildID); err == nil {
			err = h.phase(&o, "applied")
		}
		if err != nil {
			failed(err)
			return
		}
		h.mu.Lock()
		h.child = candidate
		h.mu.Unlock()
	}
	h.completeCommitted(candidate, o.Input.ID, h.resume(h.ctx, candidate, o.Input.ID))
}

// A committed selection remains applied even if its resume acknowledgement is
// lost. Monitoring retries the exact candidate; an exit uses normal crash recovery.
func (h *host) completeCommitted(c *child, id string, resumeErr error) {
	h.mu.Lock()
	h.blocked = false
	h.updating = false
	h.updateID = ""
	h.cancelUpdate = nil
	h.readyDone = true
	h.health = serviceHealth{Phase: "ready", DeviceID: h.device, BuildID: c.build.BuildID, Schema: c.build.Schema}
	if resumeErr != nil {
		h.updateID = id
		h.health.Phase, h.health.Error = "reconnecting", resumeErr.Error()
	} else {
		h.retry = crashRetry{}
	}
	err := h.saveHealth()
	h.mu.Unlock()
	if err != nil {
		_ = h.blockHealth(err)
	}
	h.signalWake()
}
func (h *host) resume(ctx context.Context, c *child, id string) error {
	call, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	for {
		attempt, stop := context.WithTimeout(call, time.Second)
		in := Control{Action: "resume", Instance: c.instance, OperationID: id}
		var err error
		if c.build.PrivateControl >= PrivateControlVersion && c.lifecycle != nil {
			var result domain.WorkerUpdateResult
			result, err = c.lifecycle.request(attempt, in)
			if err == nil && !result.Ready {
				err = errors.New("candidate has not opened acceptance")
			}
		} else {
			// A compatible rollback can still be the previous protocol version.
			err = h.workerCall(attempt, c, "worker.resume", in, nil)
		}
		stop()
		if err == nil {
			return nil
		}
		probe, endProbe := context.WithTimeout(call, time.Second)
		var ready Ready
		probeErr := h.workerCall(probe, c, "worker.local-ready", Control{Instance: c.instance}, &ready)
		endProbe()
		if probeErr == nil && ready.PID == c.cmd.Process.Pid && ready.Instance == c.instance && ready.DeviceID == h.device && ready.Build.BuildID == c.build.BuildID && !ready.Paused && managedexec.ProcessState(c.identity) == "running" {
			return nil
		}
		select {
		case <-c.done:
			return errors.Join(err, errors.New("committed candidate exited before resume"), c.err)
		case <-call.Done():
			return errors.Join(err, call.Err())
		case <-time.After(100 * time.Millisecond):
		}
	}
}
