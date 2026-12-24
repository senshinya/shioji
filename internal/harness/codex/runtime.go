package codex

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"shioji/internal/diagnostics"
	"shioji/internal/domain"
	"shioji/internal/harness"
	"shioji/internal/harness/codex/wire"
	"shioji/internal/harness/localmcp"
	"shioji/internal/managedexec"
)

type Options struct {
	titleCatalog     *domain.Readiness
	PluginTools      []harness.PluginTool
	modelProbe       bool
	launchEnv        []string
	authentication   bool
	apiPreset        *apiPreset
	effortHome       string
	ImportResource   func(harness.OutputResource) (domain.Attachment, error)
	OnMessage        func(context.Context, harness.IncomingMessage) error
	OnStart          func(int) error
	Executable, Home string
	Arguments        []string
	Environment      []domain.EnvironmentVariable
	Instructions     string
	OnEvent          func(domain.Event) error
	Scope            *managedexec.Scope
	Executor         *Executor
	HistoryReader    domain.HistoryReader
	Orchestration    domain.OrchestrationController
	CallerSessionID  string
}
type Runtime struct {
	modelProbe            bool
	profileID             string
	effortHome            string
	processEnv            []string
	loginEvents           chan json.RawMessage
	toolLogin             *toolServiceLogin
	account               *domain.RuntimeAccount
	apiPreset             *apiPreset
	desktop               *desktopBridge
	historyServer         *localmcp.HistoryServer
	pluginServer          *localmcp.HistoryServer
	orchServer            *localmcp.OrchestrationServer
	cmd                   *exec.Cmd
	stdin                 io.WriteCloser
	writeOnce             sync.Once
	writeSlot             chan struct{}
	mu                    sync.Mutex
	eventMu               sync.Mutex
	hookRefreshMu         sync.Mutex
	hookConfig            [32]byte
	hookConfigKnown       bool
	pending               map[string]chan wire.Message
	pendingActivity       map[string]nativeCallActivity
	suggestion            *suggestionSource
	done                  chan struct{}
	normalizer            *Normalizer
	onEvent               func(domain.Event) error
	ready                 domain.Readiness
	fastServiceTiers      map[string]string
	protocol              *protocolSupport
	err                   error
	scope                 *managedexec.Scope
	executor              *Executor
	managedCoverage       bool
	launchedContextWindow int64
	launchedContextKnown  bool
	quotaMu               sync.Mutex
	lastRateLimits        *codexRateLimitSnapshot
}

// CallError distinguishes explicit rejection from an unconfirmed external send.
type CallError = harness.DeliveryError

func IsUncertain(err error) bool { return harness.IsUncertain(err) }
func Start(ctx context.Context, opts Options) (*Runtime, error) {
	env := opts.launchEnv
	if env == nil {
		env, _ = codexEnvironment(ctx, opts.Home, opts.Environment)
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	binary, support, err := compatibleExecutable(ctx, opts.Executable, env)
	if err != nil {
		return nil, err
	}
	r := &Runtime{modelProbe: opts.modelProbe, protocol: support, pending: map[string]chan wire.Message{}, done: make(chan struct{}), normalizer: NewNormalizer(), onEvent: opts.OnEvent, scope: opts.Scope, executor: opts.Executor, apiPreset: opts.apiPreset, effortHome: opts.effortHome}
	r.normalizer.importResource = opts.ImportResource
	r.normalizer.workControl = r.supports("turn/interrupt")
	r.normalizer.workSteer = r.supports("turn/steer")
	r.normalizer.workContinue = r.supports("turn/start")
	if opts.authentication {
		r.loginEvents = make(chan json.RawMessage, 8)
	}
	if len(opts.PluginTools) > 0 {
		srv, e := localmcp.StartPluginServer(opts.PluginTools)
		if e != nil {
			return nil, e
		}
		r.pluginServer = srv
		defer func() {
			if r.cmd == nil {
				_ = srv.Close()
			}
		}()
	}
	if opts.HistoryReader != nil {
		if srv, srvErr := localmcp.StartHistoryServer(opts.HistoryReader); srvErr == nil {
			r.historyServer = srv
			defer func() {
				if r.cmd == nil && r.historyServer != nil {
					_ = r.historyServer.Close()
				}
			}()
		}
	}
	if opts.Orchestration != nil && opts.CallerSessionID != "" {
		if srv, srvErr := localmcp.StartOrchestrationServer(opts.CallerSessionID, opts.Orchestration); srvErr == nil {
			r.orchServer = srv
			defer func() {
				if r.cmd == nil && r.orchServer != nil {
					_ = r.orchServer.Close()
				}
			}()
		}
	}
	if opts.OnMessage != nil {
		node, nodeErr := lookPathEnvironment("node", env)
		if nodeErr == nil {
			node, err = filepath.Abs(node)
			if err != nil {
				return nil, err
			}
			r.desktop, err = newDesktopBridge(func(ctx context.Context, thread, callID, text string) error {
				return r.receiveDesktopMessage(ctx, thread, callID, text, opts.OnMessage)
			})
			if err != nil {
				return nil, err
			}
			defer func() {
				if r.cmd == nil {
					r.desktop.close()
				}
			}()
			env = desktopEnvironment(env, r.desktop, node)
		} else {
			env = desktopEnvironment(env, nil, "")
		}
	} else {
		env = desktopEnvironment(env, nil, "")
	}
	r.processEnv = slices.Clone(env)
	argv := append([]string{binary}, opts.Arguments...)
	if opts.Instructions != "" {
		if r.orchServer != nil && !support.additionalContext {
			opts.Instructions += "\n\n" + localmcp.UIInstructions
		}
		encoded, _ := json.Marshal(opts.Instructions)
		argv = append(argv, "-c", "developer_instructions="+string(encoded))
	}
	argv = append(argv, "app-server", "--listen", "stdio://")
	if opts.Executor != nil {
		argv = append(argv, "-c", "features.shell_snapshot=false", "-c", "features.shell_snapshot_v2=false")
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Stderr = io.Discard
	cmd.Env = env
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if opts.Scope != nil {
		stdin.Close()
		stdout.Close()
		resolved, resolveErr := lookPathEnvironment(binary, env)
		if resolveErr != nil {
			return nil, resolveErr
		}
		argv[0] = resolved
		var ownedOut io.Reader
		cmd, stdin, ownedOut, err = opts.Scope.StartOwned(ctx, "agent-runtime", argv, env, opts.OnStart)
		if err != nil {
			return nil, err
		}
		stdoutReader := ownedOut
		r.cmd, r.stdin = cmd, stdin
		return initializeRuntime(ctx, r, stdoutReader, opts.titleCatalog)
	}
	if err = cmd.Start(); err != nil {
		return nil, err
	}
	if opts.OnStart != nil {
		if err = opts.OnStart(cmd.Process.Pid); err != nil {
			stdin.Close()
			cmd.Process.Kill()
			cmd.Wait()
			return nil, err
		}
	}
	r.cmd, r.stdin = cmd, stdin
	return initializeRuntime(ctx, r, stdout, opts.titleCatalog)
}
func initializeRuntime(ctx context.Context, r *Runtime, stdout io.Reader, titleCatalog *domain.Readiness) (*Runtime, error) {
	go r.read(stdout)
	var init json.RawMessage
	err := r.call(ctx, "initialize", map[string]any{"clientInfo": map[string]string{"name": "shioji", "version": "0.1.0"}, "capabilities": map[string]bool{"experimentalApi": true}}, &init)
	if err == nil {
		err = r.send(wire.Message{Method: "initialized", Params: json.RawMessage(`{}`)})
	}
	if err == nil {
		if r.executor != nil {
			err = r.call(ctx, "environment/add", map[string]any{"environmentId": r.executionEnvironmentID(), "execServerUrl": r.executor.URL(), "authBearerToken": r.executor.Token()}, &init)
		}
	}
	if err == nil && titleCatalog != nil {
		// The isolated API title probe needs fresh authentication and config,
		// but must not rediscover every model for each new conversation.
		err = r.checkAuthentication(ctx)
		if err == nil {
			old, now := titleCatalog.Account, r.account
			if now == nil || now.Mode != "api" || now.Endpoint != old.Endpoint || now.Profile != old.Profile || now.Label != old.Label || now.Model != old.Model {
				err = errors.New("标题模型所属的 API 配置已变化，请重新检测")
			} else {
				r.ready = *titleCatalog
			}
		}
	} else if err == nil && r.loginEvents == nil {
		err = r.catalog(ctx)
	}
	if err != nil {
		r.Close()
		return nil, err
	}
	return r, nil
}
func (r *Runtime) read(stdout io.Reader) {
	if r.desktop != nil {
		defer r.desktop.close()
	}
	// Like Lody's LineSplitter, frame on LF only and grow with the actual
	// message. Turn/item pagination cannot bound a single item's JSON size.
	// Keep the presentation limits in normalization, after protocol decoding.
	reader := bufio.NewReaderSize(stdout, 64<<10)
	var stream *domain.Event
	var flushTimer *time.Timer
	// Only consecutive updates to the same item share a display frame. Any
	// other native frame flushes the preceding projection first.
	flush := func() error {
		if flushTimer != nil {
			flushTimer.Stop()
			flushTimer = nil
		}
		if stream == nil {
			return nil
		}
		event := *stream
		stream = nil
		return r.emit([]domain.Event{event})
	}
	for {
		frame, err := reader.ReadBytes('\n')
		if err != nil && err != io.EOF {
			r.fail(errors.New("app-server stream failed"))
			break
		}
		if len(frame) == 0 && err == io.EOF {
			break
		}
		if len(bytes.TrimSpace(frame)) == 0 {
			continue
		}
		var m wire.Message
		if err := json.Unmarshal(frame, &m); err != nil {
			r.fail(errors.New("malformed app-server frame"))
			break
		}
		delta := isCoalesceableCodexDelta(m.Method)
		if !delta {
			r.eventMu.Lock()
			err = flush()
			r.eventMu.Unlock()
			if err != nil {
				r.fail(err)
				break
			}
		}
		if m.Method == "" {
			r.deliverResponse(m)
			continue
		}
		if m.Method == "mcpServer/oauthLogin/completed" {
			r.receiveToolLogin(m.Params)
			continue
		}
		if m.Method == "account/rateLimits/updated" {
			r.receiveRateLimitsUpdated(m.Params)
			continue
		}
		if m.Method == "account/login/completed" && r.loginEvents != nil {
			select {
			case r.loginEvents <- append(json.RawMessage(nil), m.Params...):
			default:
				r.fail(errors.New("authorization notification limit exceeded"))
			}
			continue
		}
		r.eventMu.Lock()
		events, reply, err := r.normalizer.FeedMessage(m)
		if err == nil && reply != nil {
			err = r.write(reply)
		}
		if err == nil && delta && len(events) == 1 && isCoalesceableDomainEvent(events[0]) {
			next := events[0]
			if stream != nil && !sameCoalescedTarget(*stream, next) {
				err = flush()
			}
			if err == nil {
				stream = &next
				if flushTimer == nil {
					var timer *time.Timer
					timer = time.AfterFunc(33*time.Millisecond, func() {
						r.eventMu.Lock()
						defer r.eventMu.Unlock()
						if flushTimer == timer {
							if err := flush(); err != nil {
								r.fail(err)
							}
						}
					})
					flushTimer = timer
				}
			}
		} else if err == nil {
			err = flush()
			if err == nil {
				err = r.emit(events)
			}
			if err == nil {
				r.settleTurnActivity(m)
			}
		}
		r.eventMu.Unlock()
		if err != nil {
			r.fail(err)
			break
		}
	}
	r.signalProcess(syscall.SIGKILL)
	r.cmd.Wait()
	r.eventMu.Lock()
	if err := flush(); err != nil {
		r.fail(err)
	}
	r.emit(r.normalizer.Invalidate())
	r.eventMu.Unlock()
	r.mu.Lock()
	clear(r.pendingActivity)
	if r.err == nil {
		r.err = errors.New("app-server exited")
	}
	r.mu.Unlock()
	close(r.done)
}
func (r *Runtime) deliverResponse(m wire.Message) {
	r.mu.Lock()
	ch := r.pending[string(m.ID)]
	delete(r.pendingActivity, string(m.ID))
	r.mu.Unlock()
	if ch != nil {
		select {
		case ch <- m:
		default:
		}
	}
}

func isCoalesceableCodexDelta(method string) bool {
	switch method {
	case "item/agentMessage/delta",
		"item/commandExecution/outputDelta",
		"item/plan/delta",
		"item/reasoning/summaryTextDelta",
		"item/reasoning/textDelta",
		"item/mcpToolCall/progress":
		return true
	default:
		return false
	}
}

func isCoalesceableDomainEvent(e domain.Event) bool {
	if e.Type == "item.upsert" && e.Item != nil && !e.Item.Final {
		return true
	}
	return e.Type == "plan.text" && e.Plan != nil
}

func sameCoalescedTarget(a, b domain.Event) bool {
	if a.SessionID != b.SessionID || a.Type != b.Type {
		return false
	}
	if a.Item != nil && b.Item != nil {
		return a.Item.ID == b.Item.ID
	}
	if a.Plan != nil && b.Plan != nil {
		return a.Plan.TurnID == b.Plan.TurnID
	}
	return false
}

func (r *Runtime) emit(events []domain.Event) error {
	if r.onEvent == nil {
		return nil
	}
	for _, e := range events {
		// Prefer a native cancel decision. Otherwise a foreground approval
		// can be cancelled by the same interrupt as the composer Stop button.
		if p := e.Request; e.Type == "request.open" && p != nil && p.State == domain.RequestPending &&
			(p.Kind == "approval" || p.Kind == "permissions") && p.DenyAndStop == "" &&
			p.WorkID == "" && p.TurnID != "" && r.supports("turn/interrupt") {
			p.DenyAndStop = domain.NewID()
		}
		if err := r.onEvent(e); err != nil {
			return err
		}
	}
	return nil
}
func (r *Runtime) fail(err error) {
	r.mu.Lock()
	r.err = err
	r.mu.Unlock()
	r.signalProcess(syscall.SIGKILL)
}

func (r *Runtime) signalProcess(sig syscall.Signal) error {
	if r.scope != nil {
		return r.scope.SignalRoot(r.cmd.Process.Pid, sig)
	}
	return r.cmd.Process.Signal(sig)
}

type nativeCallActivity struct {
	ThreadID       string `json:"threadId"`
	TurnID         string `json:"turnId"`
	ExpectedTurnID string `json:"expectedTurnId"`
}

func (r *Runtime) write(b []byte) error {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	_, err := r.writeContext(ctx, b)
	return err
}

func (r *Runtime) writeContext(ctx context.Context, b []byte, beforeWrite ...func() error) (int, error) {
	if len(b) > 16<<20 {
		return 0, errors.New("app-server request too large")
	}
	r.writeOnce.Do(func() { r.writeSlot = make(chan struct{}, 1) })
	select {
	case r.writeSlot <- struct{}{}:
		defer func() { <-r.writeSlot }()
	case <-ctx.Done():
		return 0, ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if len(beforeWrite) > 0 && beforeWrite[0] != nil {
		if err := beforeWrite[0](); err != nil {
			return 0, err
		}
		if err := ctx.Err(); err != nil {
			return 0, err
		}
	}
	wakeWrite := func() { _ = r.stdin.Close() }
	reset := func() {}
	if pipe, ok := r.stdin.(interface{ SetWriteDeadline(time.Time) error }); ok {
		deadline, _ := ctx.Deadline()
		if pipe.SetWriteDeadline(deadline) == nil {
			wakeWrite = func() { _ = pipe.SetWriteDeadline(time.Now()) }
			reset = func() { _ = pipe.SetWriteDeadline(time.Time{}) }
		}
	}
	done := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		wakeWrite()
		close(done)
	})
	raw := append(b, '\n')
	n, err := r.stdin.Write(raw)
	if !stop() {
		<-done
	}
	reset()
	if n != len(raw) && err == nil {
		err = io.ErrShortWrite
	}
	if n > 0 && err != nil && r.cmd != nil && r.cmd.Process != nil {
		// A partial JSON line is no longer a reusable native pipe.
		r.fail(err)
	}
	return n, err
}

func (r *Runtime) settleTurnActivity(m wire.Message) {
	if m.Method != "turn/completed" {
		return
	}
	var p wire.Params
	if json.Unmarshal(m.Params, &p) != nil || p.ThreadID == "" || p.Turn.ID == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if src := r.suggestion; src != nil && src.thread == p.ThreadID {
		r.suggestion = nil
		if p.Turn.Status == "completed" {
			go r.sampleSuggestion(src, p.Turn.ID)
		}
	}
	for id, activity := range r.pendingActivity {
		turn := activity.TurnID
		if turn == "" {
			turn = activity.ExpectedTurnID
		}
		if activity.ThreadID == p.ThreadID && turn == p.Turn.ID {
			delete(r.pendingActivity, id)
		}
	}
}

func (r *Runtime) send(m wire.Message) error {
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return r.write(b)
}
func (r *Runtime) call(ctx context.Context, method string, params, out any, beforeWrite ...func() error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	id, _ := json.Marshal("shioji:" + domain.NewID())
	ch := make(chan wire.Message, 1)
	key := string(id)
	b, err := json.Marshal(params)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(wire.Message{ID: id, Method: method, Params: b})
	if err != nil {
		return err
	}
	var activity nativeCallActivity
	r.mu.Lock()
	r.pending[key] = ch
	switch method {
	case "turn/start", "turn/steer", "turn/interrupt", "thread/start", "thread/resume", "thread/fork", "thread/compact/start", "thread/goal/set", "thread/goal/clear":
		if r.pendingActivity == nil {
			r.pendingActivity = map[string]nativeCallActivity{}
		}
		_ = json.Unmarshal(b, &activity)
		r.pendingActivity[key] = activity
	}
	r.mu.Unlock()
	attempted := false
	defer func() {
		r.mu.Lock()
		delete(r.pending, key)
		if !attempted {
			delete(r.pendingActivity, key)
		}
		r.mu.Unlock()
	}()
	var claimErr error
	var claim func() error
	if len(beforeWrite) > 0 && beforeWrite[0] != nil {
		claim = func() error {
			claimErr = beforeWrite[0]()
			return claimErr
		}
	}
	n, err := r.writeContext(ctx, raw, claim)
	attempted = n != 0
	if claimErr != nil {
		return claimErr
	}
	if err != nil {
		if !attempted {
			return &CallError{Message: "app-server write did not send the request: " + err.Error()}
		}
		return &CallError{Uncertain: true, Message: "app-server send failed; external acceptance is unknown"}
	}
	select {
	case m := <-ch:
		// The reader normally releases ownership. Keep direct in-process
		// transports consistent with the same response boundary.
		r.mu.Lock()
		delete(r.pendingActivity, key)
		r.mu.Unlock()
		if m.Error != nil {
			issue := authenticationIssue(m.Error.Code, m.Error.Message)
			if method == "account/read" && m.Error.Code == -32603 {
				switch m.Error.Message {
				case "workspace routing discovery failed", "workspace routing discovery timed out":
					return errAccountRoutingUnavailable
				case "workspace routing discovery unauthorized (401)":
					issue = domain.RuntimeAuthenticationExpired
				}
			}
			if issue != "" {
				return &harness.SetupError{Issue: issue, Message: "登录已失效，请在该设备重新登录"}
			}
			message := fmt.Sprintf("Codex rejected %s (code %d)", method, m.Error.Code)
			// Only expose conversation diagnostics. Account and configuration
			// errors can include private setup values or authorization payloads.
			if strings.HasPrefix(method, "thread/") || strings.HasPrefix(method, "turn/") {
				if detail := diagnostics.Redact(m.Error.Message); detail != "" {
					message += ": " + boundedTo(detail, 4<<10)
				}
			}
			// -32600 also covers missing or invalid history. Only an explicit
			// refusal for this exact thread permits another resume attempt.
			busy := method == "thread/resume" && m.Error.Code == -32600 && activity.ThreadID != "" &&
				strings.TrimSpace(m.Error.Message) == "thread "+activity.ThreadID+" already has an active writer"
			return &CallError{Message: message, HistoryInUse: busy}
		}
		if out != nil {
			return json.Unmarshal(m.Result, out)
		}
		return nil
	case <-ctx.Done():
		return &CallError{Uncertain: true, Message: "app-server response timed out; external acceptance is unknown"}
	case <-r.done:
		return &CallError{Uncertain: true, Message: "app-server exited before confirming the request"}
	}
}
func (r *Runtime) catalog(ctx context.Context) (err error) {
	defer func() {
		if !r.modelProbe && err != nil && r.account != nil && (r.account.State == "authenticated" || r.account.State == "configured" || r.account.State == "notRequired") {
			var setup *harness.SetupError
			if !errors.As(err, &setup) {
				err = &harness.SetupError{Issue: domain.RuntimeUnavailableIssue, Account: r.account, Message: "模型或能力读取失败，请重新检测"}
			}
		}
	}()
	if err := r.checkAuthentication(ctx); err != nil {
		return err
	}
	ready := domain.Readiness{State: "ready", Account: r.account}
	models, err := r.nativeModels(ctx)
	if err != nil {
		return err
	}
	ready.Models = models
	if r.account != nil && r.account.Mode == "api" {
		models, err := r.availableAPIModels(ctx, ready.Models)
		if r.modelProbe && errors.Is(err, errEmptyModels) {
			err = nil
		}
		if err != nil {
			if r.modelProbe {
				return err
			}
			return &harness.SetupError{Issue: domain.RuntimeUnavailableIssue, Account: r.account, Message: err.Error()}
		}
		ready.Models = models
	}
	if len(ready.Models) == 0 && !r.modelProbe {
		return errors.New("Codex returned no available models")
	}
	var modes struct {
		Data []struct {
			Mode string `json:"mode"`
		} `json:"data"`
	}
	if r.supports("collaborationMode/list") && r.protocol.collaborationMode {
		if err := r.call(ctx, "collaborationMode/list", struct{}{}, &modes); err != nil {
			return err
		}
	}
	for _, m := range modes.Data {
		if m.Mode == "plan" {
			ready.Plan = true
		}
	}
	var requirements struct {
		Requirements *struct {
			AllowedApprovalPolicies   []string        `json:"allowedApprovalPolicies"`
			AllowedSandboxModes       []string        `json:"allowedSandboxModes"`
			AllowedPermissionProfiles map[string]bool `json:"allowedPermissionProfiles"`
		} `json:"requirements"`
	}
	if err := r.call(ctx, "configRequirements/read", struct{}{}, &requirements); err != nil {
		return err
	}
	for _, permission := range []string{"read-only", "default", "auto-approve", "yolo"} {
		sandbox, approval, _ := permissionPolicy(permission)
		allowed := true
		if req := requirements.Requirements; req != nil {
			allowed = (req.AllowedApprovalPolicies == nil || slices.Contains(req.AllowedApprovalPolicies, approval)) && (req.AllowedSandboxModes == nil || slices.Contains(req.AllowedSandboxModes, sandbox)) && req.AllowedPermissionProfiles == nil
		}
		if allowed {
			ready.Permissions = append(ready.Permissions, permission)
		}
	}
	// Discover named profiles without silently mapping them onto the four prototype presets.
	var profiles json.RawMessage
	if r.supports("permissionProfile/list") {
		if err := r.call(ctx, "permissionProfile/list", map[string]any{"limit": 100}, &profiles); err != nil {
			return err
		}
	}
	if len(ready.Permissions) == 0 {
		return errors.New("managed permission profiles require a supported explicit mapping")
	}
	ready.Capabilities.Goals = r.goalsEnabled(ctx, "")
	r.ready = ready
	return nil
}
func (r *Runtime) Readiness() domain.Readiness {
	return harness.ApplyProfileContextWindows(r.effortHome, harness.ApplyProfileEfforts(r.effortHome, r.nativeReadiness()))
}

func (r *Runtime) effectiveContextWindow(modelID string) int64 {
	return domain.EffectiveContextWindow(r.Readiness().Models, modelID)
}

func (r *Runtime) recordLaunchedContextWindow(tokens int64) {
	r.mu.Lock()
	r.launchedContextWindow = tokens
	r.launchedContextKnown = true
	r.mu.Unlock()
}

func (r *Runtime) needsConfigReload(config domain.RunConfig) bool {
	r.mu.Lock()
	known, launched := r.launchedContextKnown, r.launchedContextWindow
	r.mu.Unlock()
	if !known {
		return false
	}
	return r.effectiveContextWindow(config.Model) != launched
}

func (r *Runtime) nativeReadiness() domain.Readiness {
	select {
	case <-r.done:
		return domain.Readiness{State: "unavailable", Error: "Codex app-server stopped; reconcile existing sessions before retrying"}
	default:
		return r.ready
	}
}
func permissionPolicy(permission string) (string, string, string) {
	switch permission {
	case "read-only":
		return "read-only", "never", "readOnly"
	case "auto-approve":
		return "workspace-write", "never", "workspaceWrite"
	case "yolo":
		return "danger-full-access", "never", "dangerFullAccess"
	default:
		return "workspace-write", "on-request", "workspaceWrite"
	}
}
func (r *Runtime) Validate(config domain.RunConfig) error {
	return validateCodexConfig(r.Readiness(), config)
}

func validateCodexConfig(ready domain.Readiness, config domain.RunConfig) error {
	if ready.State != "ready" {
		return errors.New("Codex runtime unavailable")
	}
	if !slices.Contains(ready.Permissions, config.Permission) {
		return errors.New("permission is unavailable under current policy")
	}
	for _, m := range ready.Models {
		if m.ID != config.Model {
			continue
		}
		if config.Effort != "" && !slices.Contains(m.Efforts, config.Effort) {
			return errors.New("unsupported reasoning effort")
		}
		if config.Fast && !m.Fast {
			return errors.New("Fast unavailable for this model")
		}
		if config.Plan && !ready.Plan {
			return errors.New("Plan mode unavailable")
		}
		return nil
	}
	return errors.New("model is not in the runtime catalog")
}
func (r *Runtime) Create(ctx context.Context, s domain.Session) (string, error) {
	return r.create(ctx, s, false)
}

func (r *Runtime) create(ctx context.Context, s domain.Session, goal bool) (string, error) {
	if err := r.Validate(s.Config); err != nil {
		return "", err
	}
	if err := r.refreshHooksBeforeInput(ctx); err != nil {
		return "", err
	}
	sandbox, approval, kind := permissionPolicy(s.Config.Permission)
	var out struct {
		Thread struct {
			ID   string  `json:"id"`
			Name *string `json:"name"`
		} `json:"thread"`
		CWD     string `json:"cwd"`
		Model   string `json:"model"`
		Sandbox struct {
			Type string `json:"type"`
		} `json:"sandbox"`
	}
	params := wire.ThreadParams{CWD: s.Context.CWD, Model: s.Config.Model, ApprovalPolicy: approval, Sandbox: sandbox, RuntimeWorkspaceRoots: append([]string{s.Context.CWD}, s.Context.AdditionalDirectories...)}
	if r.protocol != nil && r.protocol.threadSource {
		params.ThreadSource = "user"
		if s.Lineage.IsDelegated() {
			params.ThreadSource = "subagent"
		}
	}
	configuration, ctxWindow, err := r.executionConfig(ctx, s)
	if err != nil {
		return "", err
	}
	if goal && s.Config.Effort != "" {
		if configuration == nil {
			configuration = make(map[string]any)
		}
		configuration["model_reasoning_effort"] = s.Config.Effort
	}
	if goal && s.Config.Fast {
		params.ServiceTier = r.fastServiceTiers[s.Config.Model]
		if params.ServiceTier == "" || r.protocol == nil || !r.protocol.threadStartServiceTier {
			return "", harness.Unsupported("goal speed")
		}
	}
	params.Config = configuration
	params.Environments = r.executionEnvironment(s)
	if err := r.call(ctx, "thread/start", params, &out); err != nil {
		return "", err
	}
	if out.Thread.ID == "" || sourceExecutionPath(out.CWD) != s.Context.CWD || out.Model != s.Config.Model || out.Sandbox.Type != kind {
		return "", errors.New("Codex did not accept the requested execution context")
	}
	if err := r.bindThread(out.Thread.ID, s.ID, true, out.Thread.Name); err != nil {
		return "", err
	}
	r.recordLaunchedContextWindow(ctxWindow)
	return out.Thread.ID, nil
}
func (r *Runtime) Resume(ctx context.Context, s domain.Session) error {
	if err := r.Validate(s.Config); err != nil {
		return err
	}
	if err := r.refreshHooksBeforeInput(ctx); err != nil {
		return err
	}
	var out struct {
		Thread struct {
			ID   string  `json:"id"`
			Name *string `json:"name"`
		} `json:"thread"`
		CWD string `json:"cwd"`
	}
	configuration, ctxWindow, err := r.executionConfig(ctx, s)
	if err != nil {
		return err
	}
	params := map[string]any{"threadId": s.ThreadID, "excludeTurns": true, "config": configuration}
	err = r.call(ctx, "thread/resume", params, &out)
	// Allow a retiring writer to finish. This runs before any turn input
	// handoff, and never retries a timeout or an ambiguous delivery.
	for delay := 100 * time.Millisecond; delay <= 800*time.Millisecond && harness.IsHistoryInUse(err); delay *= 2 {
		select {
		case <-ctx.Done():
			return err
		case <-r.done:
			return err
		case <-time.After(delay):
		}
		next := r.call(ctx, "thread/resume", params, &out)
		if next != nil && !harness.IsHistoryInUse(next) {
			// Keep the original refusal, but classify the final outcome.
			return fmt.Errorf("%v\n%w", err, next)
		}
		err = next
	}
	if err != nil {
		return err
	}
	if sourceExecutionPath(out.CWD) != s.Context.CWD || out.Thread.ID != s.ThreadID {
		return errors.New("restored thread execution context differs")
	}
	if err := r.bindThread(s.ThreadID, s.ID, false, out.Thread.Name); err != nil {
		return err
	}
	r.recordLaunchedContextWindow(ctxWindow)
	return nil
}
func (r *Runtime) bindThread(thread, session string, fresh bool, name *string) error {
	// Response metadata precedes notifications handled after this binding.
	r.eventMu.Lock()
	defer r.eventMu.Unlock()
	r.normalizer.Bind(thread, session, fresh)
	if name == nil || strings.TrimSpace(*name) == "" {
		return nil
	}
	return r.emit([]domain.Event{{SessionID: session, Type: "session.title", Text: boundedTo(strings.TrimSpace(*name), 4<<10)}})
}
func (r *Runtime) Submit(ctx context.Context, s domain.Session, operationID, text string, attachments ...AttachmentInput) (string, error) {
	return r.submit(ctx, s, operationID, "", "", "", text, attachments, nil, false, nil)
}

// Pass the full set on each turn. Omitting additionalContext would retain
// the previous turn's diagnostic. Never interpolate transcript text here.
func uiContext(issue domain.PresentationIssue) map[string]wire.AdditionalContextEntry {
	guidance := localmcp.UIInstructions
	if note := localmcp.UIFeedback(issue); note != "" {
		guidance += "\n" + note
	}
	return map[string]wire.AdditionalContextEntry{"shioji_ui": {Kind: "application", Value: guidance}}
}

func (r *Runtime) turnTrigger(origin domain.InputOrigin) string {
	if r.protocol == nil || !r.protocol.turnTrigger {
		return ""
	}
	switch origin {
	case "":
		return "user"
	case domain.InputAgent, domain.InputFollowup:
		return "agent"
	case domain.InputAutomation:
		return "automation"
	default:
		return ""
	}
}
func (r *Runtime) submit(ctx context.Context, s domain.Session, operationID string, origin domain.InputOrigin, issue domain.PresentationIssue, handoffText, text string, attachments []AttachmentInput, skills []domain.SkillReference, suggest bool, beforeWrite func() error) (string, error) {
	if err := r.Validate(s.Config); err != nil {
		return "", err
	}
	if err := r.refreshHooksBeforeInput(ctx); err != nil {
		return "", err
	}
	_, approval, kind := permissionPolicy(s.Config.Permission)
	policy := wire.SandboxPolicy{Type: kind}
	if kind == "workspaceWrite" {
		policy.WritableRoots = append([]string{s.Context.CWD}, s.Context.AdditionalDirectories...)
	}
	if len(skills) > 0 && !r.supports("skills/list") {
		return "", harness.Unsupported("skills")
	}
	input, err := attachmentInputs(text, attachments)
	input = append(input, skillInputs(skills)...)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(handoffText) != "" {
		input = append([]wire.Input{{Type: "text", Text: handoffText}}, input...)
	}
	params := wire.TurnParams{TurnTrigger: r.turnTrigger(origin), ThreadID: s.ThreadID, Input: input, ClientUserMessageID: "input:" + operationID, Model: s.Config.Model, Effort: s.Config.Effort, ApprovalPolicy: approval, SandboxPolicy: policy}
	params.Environments = r.executionEnvironment(s)
	tier := "default"
	if s.Config.Fast {
		tier = r.fastServiceTiers[s.Config.Model]
		if tier == "" {
			return "", errors.New("Fast unavailable for this model")
		}
	}
	if r.protocol.serviceTierForTurn {
		params.ServiceTierForTurn = &tier
	} else if r.protocol.serviceTier {
		var threadTier *string
		if s.Config.Fast {
			threadTier = &tier
		}
		params.ServiceTier = &threadTier
	}
	if r.protocol.collaborationMode {
		mode := "default"
		if s.Config.Plan {
			mode = "plan"
		}
		var effort *string
		if s.Config.Effort != "" {
			effort = &s.Config.Effort
		}
		params.CollaborationMode = &wire.CollaborationMode{Mode: mode, Settings: wire.ModeSettings{Model: s.Config.Model, Effort: effort}}
	}
	var out struct {
		Turn wire.Turn `json:"turn"`
	}
	if r.orchServer != nil && r.protocol.additionalContext {
		params.AdditionalContext = uiContext(issue)
	}
	// The read loop can observe completion before this goroutine resumes
	// from turn/start. Join both identities without blocking the reader.
	var source *suggestionSource
	if suggest && r.supports("thread/sample") {
		source = &suggestionSource{session: s.ID, thread: s.ThreadID, started: make(chan string, 1)}
		defer close(source.started)
	}
	r.mu.Lock()
	r.suggestion = source
	r.mu.Unlock()
	if err := r.call(ctx, "turn/start", params, &out, beforeWrite); err != nil {
		return "", err
	}
	if out.Turn.ID == "" {
		return "", &CallError{Uncertain: true, Message: "turn response omitted its source identity"}
	}
	if source != nil {
		source.started <- out.Turn.ID
	}
	return out.Turn.ID, nil
}

// Steer uses the pinned app-server schema's active-turn precondition.
func (r *Runtime) Steer(ctx context.Context, s domain.Session, turnID, operationID, text string, attachments ...AttachmentInput) error {
	return r.steer(ctx, s, turnID, operationID, text, attachments, nil, nil)
}
func (r *Runtime) steer(ctx context.Context, s domain.Session, turnID, operationID, text string, attachments []AttachmentInput, skills []domain.SkillReference, beforeWrite func() error) error {
	if !r.supports("turn/steer") {
		return harness.Unsupported("steer")
	}
	if len(skills) > 0 && !r.supports("skills/list") {
		return harness.Unsupported("skills")
	}
	input, err := attachmentInputs(text, attachments)
	input = append(input, skillInputs(skills)...)
	if err != nil {
		return err
	}
	params := struct {
		ThreadID            string       `json:"threadId"`
		ExpectedTurnID      string       `json:"expectedTurnId"`
		ClientUserMessageID string       `json:"clientUserMessageId"`
		Input               []wire.Input `json:"input"`
	}{s.ThreadID, turnID, "input:" + operationID, input}
	var out struct {
		TurnID string `json:"turnId"`
	}
	if err := r.call(ctx, "turn/steer", params, &out, beforeWrite); err != nil {
		return err
	}
	if out.TurnID != turnID {
		return &CallError{Uncertain: true, Message: "steer response omitted or changed the active turn identity"}
	}
	return nil
}
func (r *Runtime) Respond(answer domain.Answer) error {
	r.eventMu.Lock()
	data, err := r.normalizer.Response(answer)
	if err != nil {
		r.eventMu.Unlock()
		return err
	}
	request, _ := r.normalizer.Pending(answer.RequestID)
	err = r.emit([]domain.Event{{Type: "request.open", SessionID: request.SessionID, Request: &request}})
	r.eventMu.Unlock()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	n, err := r.writeContext(ctx, data)
	if err != nil && n == 0 {
		r.eventMu.Lock()
		defer r.eventMu.Unlock()
		if pending, ok := r.normalizer.retryUnwrittenAnswer(answer); ok {
			err = errors.Join(err, r.emit([]domain.Event{{Type: "request.open", SessionID: pending.SessionID, Request: &pending}}))
		}
		return err
	}
	if err != nil {
		return &CallError{Uncertain: true, Message: "response delivery is unknown; do not resend"}
	}
	return nil
}
func (r *Runtime) Interrupt(ctx context.Context, s domain.Session, turnID string) error {
	return r.call(ctx, "turn/interrupt", map[string]string{"threadId": s.ThreadID, "turnId": turnID}, nil)
}
func (r *Runtime) Close() error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return r.close(ctx)
}

func (r *Runtime) close(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if r.desktop != nil {
		r.desktop.close()
	}
	if r.pluginServer != nil {
		_ = r.pluginServer.Close()
	}
	if r.historyServer != nil {
		_ = r.historyServer.Close()
	}
	if r.orchServer != nil {
		_ = r.orchServer.Close()
	}
	r.stdin.Close()
	if r.scope != nil && !r.scope.ForceAllowed() {
		select {
		case <-r.done:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(3 * time.Second):
			return managedexec.ErrManualStillRunning
		}
	}
	// Leave time for TERM, KILL and observing exit inside the caller budget.
	grace := 3 * time.Second
	if deadline, ok := ctx.Deadline(); ok {
		grace = min(grace, max(0, time.Until(deadline)/3))
	}
	select {
	case <-r.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(grace):
		if r.scope != nil {
			r.signalProcess(syscall.SIGTERM)
		} else {
			syscall.Kill(-r.cmd.Process.Pid, syscall.SIGTERM)
		}
	}
	grace = 2 * time.Second
	if deadline, ok := ctx.Deadline(); ok {
		grace = min(grace, max(0, time.Until(deadline)/2))
	}
	select {
	case <-r.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(grace):
		if r.scope != nil {
			if err := r.signalProcess(syscall.SIGKILL); err != nil {
				return err
			}
		} else {
			syscall.Kill(-r.cmd.Process.Pid, syscall.SIGKILL)
		}
		select {
		case <-r.done:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (r *Runtime) nativeModels(ctx context.Context) ([]domain.Model, error) {
	var models []domain.Model
	fastTiers := map[string]string{}
	var cursor *string
	for {
		var result struct {
			Data       []wire.Model `json:"data"`
			NextCursor *string      `json:"nextCursor"`
		}
		if err := r.call(ctx, "model/list", map[string]any{"limit": 100, "includeHidden": false, "cursor": cursor}, &result); err != nil {
			return nil, err
		}
		if r.modelProbe && result.Data == nil {
			return nil, errors.New("模型列表缺失")
		}
		for _, m := range result.Data {
			if r.modelProbe && m.Model == "" {
				return nil, errors.New("模型条目无效")
			}
			model := domain.Model{ID: m.Model, Name: m.DisplayName, Default: m.IsDefault, DefaultEffort: m.DefaultReasoningEffort}
			for _, e := range m.SupportedReasoningEfforts {
				model.Efforts = append(model.Efforts, e.ReasoningEffort)
			}
			if r.protocol.serviceTier || r.protocol.serviceTierForTurn {
				tier := nativeFastServiceTier(m)
				model.Fast = tier != ""
				if model.Fast {
					fastTiers[m.Model] = tier
				}
			}
			models = append(models, model)
		}
		if result.NextCursor == nil {
			break
		}
		if cursor != nil && *cursor == *result.NextCursor {
			return nil, errors.New("model catalog cursor did not advance")
		}
		cursor = result.NextCursor
	}
	r.fastServiceTiers = fastTiers
	return models, nil
}

// Keep native service-tier identifiers inside the Codex adapter. The current
// catalog names priority "Fast"; older catalogs advertised fast directly.
func nativeFastServiceTier(model wire.Model) string {
	for _, id := range []string{"priority", "fast"} {
		for _, tier := range model.ServiceTiers {
			if tier.ID == id {
				return id
			}
		}
	}
	if model.ServiceTiers == nil && slices.Contains(model.AdditionalSpeedTiers, "fast") {
		return "fast"
	}
	return ""
}

// Cmd.Env describes the clean managed bootstrap when a scope is used. Runtime
// configuration reads must use the authorized target's immutable environment.
func (r *Runtime) processEnvironment() []string {
	if r.processEnv != nil {
		return r.processEnv
	}
	if r.cmd != nil {
		return r.cmd.Env
	}
	return nil
}
