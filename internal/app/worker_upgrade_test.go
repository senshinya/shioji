package app

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"shioji/internal/domain"
	"shioji/internal/protocol"
	"shioji/internal/supervisor"
	"shioji/internal/transport"
	"strings"
	"testing"
	"time"
)

func TestConnectedControllerRefreshesPreparingUpgrade(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	controller := NewController(t.TempDir())
	controller.ExpectedDeviceID = "device"
	in := domain.WorkerReplacement{ID: "upgrade", ExpectedBuildID: "old", BuildID: "next", Policy: "when-idle"}
	if err := controller.upgradeObserver("device", nil).save(&workerUpgradeRecord{DeviceID: "device", Input: in}); err != nil {
		t.Fatal(err)
	}
	controller.Dial = func(ctx context.Context) (net.Conn, error) {
		a, b := net.Pipe()
		go func() {
			defer b.Close()
			stop := context.AfterFunc(ctx, func() { b.Close() })
			defer stop()
			codec, _, err := protocol.Welcome(b, "device", domain.WorkerBuild{BuildID: "old", Lifecycle: 1, SafeUpdate: true})
			if err != nil {
				return
			}
			queries := 0
			for {
				var f protocol.Frame
				if codec.Read(&f) != nil {
					return
				}
				switch f.Method {
				case "snapshot":
					result(codec, f, domain.Snapshot{DeviceID: "device", Generation: "g"})
				case "readiness":
					result(codec, f, domain.Readiness{State: "ready"})
				case "worker.update.status":
					var query struct{ ID string }
					if err := json.Unmarshal(f.Body, &query); err != nil {
						return
					}
					op := supervisor.Operation{DeviceID: "device", Input: in, Phase: "preparing"}
					if query.ID == in.ID {
						queries++
						if queries > 1 {
							op.Phase, op.Error = "failed", "schema mismatch"
						}
					}
					result(codec, f, op)
				case "events.watch":
					<-ctx.Done()
					return
				case "device.health":
					result(codec, f, domain.DeviceHealth{})
				default:
					return
				}
			}
		}()
		return a, nil
	}
	done := make(chan struct{})
	go func() { controller.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	model := NewModel()
	for {
		select {
		case update := <-controller.Updates:
			update(model)
			if model.Connected && model.WorkerService != nil && model.WorkerService.Phase == WorkerUpdateFailed {
				if model.WorkerService.Message != "schema mismatch" {
					t.Fatal("lost actual failure reason", model.WorkerService)
				}
				return
			}
		case <-ctx.Done():
			t.Fatal("connected controller did not observe terminal receipt", model.WorkerService)
		}
	}
}

func TestOlderAppliedReceiptDoesNotMaskAvailableWorker(t *testing.T) {
	receipt := supervisor.Operation{Input: domain.WorkerReplacement{ID: "previous", ExpectedBuildID: "old", BuildID: "previous"}, Phase: "applied"}
	current := &domain.WorkerBuild{BuildID: "current", SafeUpdate: true, BuiltAt: 20}
	candidate := &domain.WorkerBuild{BuildID: "next", SafeUpdate: true, BuiltAt: 30}
	state := upgradeService(current, candidate, &workerUpgradeRecord{Input: receipt.Input, Operation: &receipt})
	if state.Phase != WorkerAvailable {
		t.Fatal("older applied receipt masked the upgrade", state)
	}
	current.BuildID = "old"
	state = upgradeService(current, candidate, &workerUpgradeRecord{Input: receipt.Input, Operation: &receipt})
	if state.Phase != WorkerAvailable {
		t.Fatal("live build still relies on a historical operation", state)
	}
}

func TestDisconnectedControllerProjectsSavedUpgradeAsHistorical(t *testing.T) {
	for _, tc := range []struct {
		receipt string
		phase   WorkerUpdatePhase
		message string
	}{
		{receipt: "applied"},
		{receipt: "waiting", phase: WorkerUpdateUnconfirmed, message: "重新连接后继续核对更新结果"},
	} {
		t.Run(tc.receipt, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			c := NewController(t.TempDir())
			c.ExpectedDeviceID = "device"
			c.Dial = func(context.Context) (net.Conn, error) { return nil, errors.New("device offline") }
			in := domain.WorkerReplacement{ID: "saved-upgrade", ExpectedBuildID: "old", BuildID: "next", Policy: "when-idle"}
			observer := c.upgradeObserver(c.ExpectedDeviceID, nil)
			receipt := &supervisor.Operation{DeviceID: "device", Input: in, Phase: tc.receipt}
			if err := observer.save(&workerUpgradeRecord{DeviceID: "device", Input: in, Operation: receipt}); err != nil {
				t.Fatal(err)
			}
			done := make(chan struct{})
			go func() { c.Run(ctx); close(done) }()
			defer func() { cancel(); <-done }()
			m := NewModel()
			for {
				select {
				case apply := <-c.Updates:
					apply(m)
					if state := m.WorkerService; state != nil && state.OperationID == in.ID {
						if state.Phase != tc.phase || state.Message != tc.message || state.OperationPhase != tc.receipt {
							t.Fatalf("lost connection turned a saved receipt into live status: %+v", state)
						}
						return
					}
				case <-ctx.Done():
					t.Fatal("controller did not publish the saved receipt")
				}
			}
		})
	}
}

func TestWaitingUpgradeNoticeUsesCurrentDeviceActions(t *testing.T) {
	m := NewModel()
	m.Preferences = m.Preferences.Normalized()
	m.Preferences.Notifications.Enabled, m.Preferences.Notifications.Attention = true, true
	m.ApplyDeviceUpdate("local", func(p *Model) {
		p.Snapshot = domain.Snapshot{DeviceID: "device"}
		p.WorkerService = &WorkerService{Phase: WorkerWaiting, OperationID: "upgrade"}
	})
	if len(m.Notifications) != 1 || !strings.Contains(m.Notifications[0].Body, "取消更新") || strings.Contains(m.Notifications[0].Body, "强制") {
		t.Fatal("waiting notice still directs users to the removed force workflow", m.Notifications)
	}
}

func TestDetachedCompletedUpgradeShowsCurrentServiceCircuitFailure(t *testing.T) {
	u := workerUpgradeClient{directory: t.TempDir(), device: "device", knownBuild: &domain.WorkerBuild{BuildID: "next", Lifecycle: 1}}
	in := domain.WorkerReplacement{ID: "completed", ExpectedBuildID: "old", BuildID: "next", Policy: "when-idle"}
	if err := u.save(&workerUpgradeRecord{DeviceID: "device", Input: in}); err != nil {
		t.Fatal(err)
	}
	u.control = func(_ context.Context, action, id string) (supervisor.Operation, error) {
		op := supervisor.Operation{Input: in, DeviceID: "device", Phase: "applied"}
		if id == "" {
			op.Phase, op.Error = "blocked", "执行服务连续异常退出；可重试兼容安装"
		}
		return op, nil
	}
	state, err := u.observe(context.Background(), nil, &domain.WorkerBuild{BuildID: "next", Lifecycle: 1})
	if err != nil || state.Phase != WorkerUpdateFailed || !strings.Contains(state.Message, "连续异常退出") {
		t.Fatal("old completion hides current service failure", state, err)
	}
	r, err := u.load()
	if err != nil || r.Operation.Phase != "applied" {
		t.Fatal("health overlay rewrote immutable completion", r, err)
	}
}

func TestWorkerUpgradeLostReceiptRestartQueriesSameOperation(t *testing.T) {
	dir := t.TempDir()
	var accepted domain.WorkerReplacement
	peer := func(query bool) *protocol.Client {
		a, b := net.Pipe()
		go func() {
			defer b.Close()
			codec, epoch, err := protocol.Welcome(b, "device", domain.WorkerBuild{BuildID: "old", Lifecycle: 1, SafeUpdate: true})
			if err != nil {
				return
			}
			var f protocol.Frame
			if codec.Read(&f) != nil {
				return
			}
			if !query {
				if f.Method != "worker.update" {
					t.Error("first dispatch", f.Method)
				}
				_ = json.Unmarshal(f.Body, &accepted)
				return
			}
			if f.Method != "worker.update.status" {
				t.Error("unknown update was resent after restart", f.Method)
			}
			var in struct{ ID string }
			_ = json.Unmarshal(f.Body, &in)
			if in.ID != accepted.ID {
				t.Error("query changed operation ID", in.ID, accepted.ID)
			}
			raw, _ := json.Marshal(supervisor.Operation{Input: accepted, DeviceID: "device", Phase: "waiting"})
			_ = codec.Write(protocol.Frame{Type: "result", Epoch: epoch, DeviceID: "device", ID: f.ID, Body: raw})
		}()
		c, err := protocol.Connect(context.Background(), a, "device")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		return c
	}
	candidate := &domain.WorkerBuild{BuildID: "next", Lifecycle: 1, SafeUpdate: true, BuiltAt: 200}
	first := workerUpgradeClient{directory: dir, device: "device"}
	if _, err := first.update(context.Background(), peer(false), candidate, true, "when-idle", false); err == nil {
		t.Fatal("lost acceptance was reported as success")
	}
	if accepted.ID == "" {
		t.Fatal("operation ID was not saved before dispatch")
	}
	restarted := workerUpgradeClient{directory: dir, device: "device"}
	service, err := restarted.update(context.Background(), peer(true), candidate, false, "when-idle", false)
	if err != nil || service.Phase != WorkerWaiting || service.OperationID != accepted.ID {
		t.Fatal("restart did not observe original waiting operation", service, err)
	}
}

func TestWorkerUpgradeDefiniteRejectionIsNotKeptAsUnknown(t *testing.T) {
	a, b := net.Pipe()
	go func() {
		defer b.Close()
		codec, epoch, e := protocol.Welcome(b, "device", domain.WorkerBuild{BuildID: "old", Lifecycle: 1, SafeUpdate: true})
		if e != nil {
			return
		}
		var f protocol.Frame
		if codec.Read(&f) != nil {
			return
		}
		_ = codec.Write(protocol.Frame{Type: "result", ID: f.ID, Epoch: epoch, DeviceID: "device", ErrorCode: "notSent", Error: "已有不同的更新"})
	}()
	c, e := protocol.Connect(context.Background(), a, "device")
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	client := workerUpgradeClient{directory: t.TempDir(), device: "device"}
	state, e := client.update(context.Background(), c, &domain.WorkerBuild{BuildID: "next"}, true, "when-idle", false)
	if e == nil || state == nil || state.Phase != WorkerUpdateFailed {
		t.Fatal("definite refusal became permanent unknown intent", state, e)
	}
}

// Remote worker paths are device-owned; update intents must still be durable
// on the controlling Mac, including after a route or client restart.
func TestRemoteUpgradeObserverPersistsIntentOnControllingMac(t *testing.T) {
	directory := t.TempDir()
	connection := DeviceConnection{ID: "remote", DeviceID: "device-B", SSH: transport.SSH{Target: "peer", Worker: "/remote/worker", StateDirectory: "/remote/state"}}
	controller := NewDeviceController(directory, "device-A", []DeviceConnection{connection}, "", nil)
	child := controller.fleet.sources["remote"].controller
	observer := child.upgradeObserver("device-B", nil)
	record := &workerUpgradeRecord{DeviceID: "device-B", Input: domain.WorkerReplacement{ID: "saved-update", BuildID: "next", Policy: "when-idle", Explicit: true}}
	if err := observer.save(record); err != nil {
		t.Fatal(err)
	}
	restarted := NewDeviceController(directory, "device-A", []DeviceConnection{connection}, "", nil)
	loaded, err := restarted.fleet.sources["remote"].controller.upgradeObserver("device-B", nil).load()
	if err != nil || loaded == nil || loaded.Input.ID != "saved-update" {
		t.Fatal("remote update lost its durable local intent", loaded, err)
	}
	if child.Directory != "" || child.currentSSH().StateDirectory != "/remote/state" {
		t.Fatal("local receipt storage changed remote execution paths")
	}
}

// A second client repaired the device, but this client still owns the failed
// original receipt. That receipt must remain historical rather than blocking
// the next explicit update forever.
func TestBlockedUpgradeFollowsRepairAcceptedByAnotherClient(t *testing.T) {
	for _, test := range []struct {
		name, liveBuild, repairPhase string
		update                       bool
	}{
		{name: "observe", liveBuild: "repaired", repairPhase: "applied"},
		{name: "update", liveBuild: "repaired", repairPhase: "applied", update: true},
		{name: "different-live-build", liveBuild: "different", repairPhase: "applied"},
		{name: "uncommitted-repair", liveBuild: "repaired", repairPhase: "observing"},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			old := domain.WorkerReplacement{ID: "failed-original", ExpectedBuildID: "before", BuildID: "repaired", Policy: "when-idle", Explicit: true}
			blocked := supervisor.Operation{DeviceID: "device", Input: old, Phase: "blocked", Error: "worker exited without a drained receipt"}
			repair := supervisor.Operation{DeviceID: "device", Input: domain.WorkerReplacement{ID: "other-client-repair", ExpectedBuildID: "before", BuildID: "repaired", Policy: "when-idle", Explicit: true}, Phase: test.repairPhase}
			u := workerUpgradeClient{directory: t.TempDir(), device: "device"}
			if err := u.save(&workerUpgradeRecord{DeviceID: "device", Input: old, Operation: &blocked}); err != nil {
				t.Fatal(err)
			}
			a, b := net.Pipe()
			var submitted *domain.WorkerReplacement
			go func() {
				defer b.Close()
				codec, _, err := protocol.Welcome(b, "device", domain.WorkerBuild{BuildID: test.liveBuild, SafeUpdate: true, Lifecycle: 1})
				if err != nil {
					return
				}
				for {
					var frame protocol.Frame
					if codec.Read(&frame) != nil {
						return
					}
					switch frame.Method {
					case "worker.update":
						var input domain.WorkerReplacement
						if err := json.Unmarshal(frame.Body, &input); err != nil {
							t.Error(err)
							return
						}
						submitted = &input
						result(codec, frame, domain.WorkerUpdateResult{OperationID: input.ID, Phase: "waiting"})
					case "worker.update.status":
						var query struct{ ID string }
						if err := json.Unmarshal(frame.Body, &query); err != nil {
							t.Error(err)
							return
						}
						op := repair
						if query.ID == old.ID {
							op = blocked
						} else if submitted != nil && (query.ID == submitted.ID || query.ID == "") {
							op = supervisor.Operation{DeviceID: "device", Input: *submitted, Phase: "waiting"}
						} else if query.ID != "" && query.ID != repair.Input.ID {
							t.Error("unexpected operation query", query.ID)
							return
						}
						result(codec, frame, op)
					default:
						t.Error("unexpected command", frame.Method)
						return
					}
				}
			}()
			client, err := protocol.Connect(ctx, a, "device")
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			candidate := &domain.WorkerBuild{BuildID: "newest", SafeUpdate: true, Lifecycle: 1}
			var state *WorkerService
			if test.update {
				state, err = u.update(ctx, client, candidate, true, "when-idle", false)
			} else {
				state, err = u.observe(ctx, client, candidate)
			}
			if err != nil {
				t.Fatal(err)
			}
			if test.liveBuild != "repaired" || test.repairPhase != "applied" {
				if state.Phase != WorkerUpdateFailed || state.OperationID != old.ID {
					t.Fatal("unconfirmed repair erased the historical failure", state)
				}
			} else if test.update {
				if state.Phase != WorkerWaiting || state.OperationID == old.ID || state.OperationID == repair.Input.ID {
					t.Fatal("new explicit update remains blocked by the historical failure", state)
				}
			} else if state.Phase != WorkerAvailable || state.OperationID != repair.Input.ID {
				t.Fatal("another client's confirmed repair was not adopted", state)
			}
			raw, err := os.ReadFile(filepath.Join(u.directory, "client-updates", "receipts", old.ID+".json"))
			var retained workerUpgradeRecord
			if err != nil || json.Unmarshal(raw, &retained) != nil || retained.Operation == nil || retained.Operation.Phase != "blocked" {
				t.Fatal("reconciliation overwrote the original failed receipt", string(raw), err)
			}
		})
	}
}

func TestBlockedUpgradeDoesNotTrustDetachedKnownBuild(t *testing.T) {
	original := domain.WorkerReplacement{ID: "original", ExpectedBuildID: "old", BuildID: "new"}
	blocked := supervisor.Operation{DeviceID: "device", Input: original, Phase: "blocked"}
	u := workerUpgradeClient{directory: t.TempDir(), device: "device", knownBuild: &domain.WorkerBuild{BuildID: "new"}}
	if err := u.save(&workerUpgradeRecord{DeviceID: "device", Input: original, Operation: &blocked}); err != nil {
		t.Fatal(err)
	}
	u.control = func(_ context.Context, _, id string) (supervisor.Operation, error) {
		if id == original.ID {
			return blocked, nil
		}
		return supervisor.Operation{DeviceID: "device", Input: domain.WorkerReplacement{ID: "repair", BuildID: "new"}, Phase: "applied"}, nil
	}
	state, err := u.observe(context.Background(), nil, &domain.WorkerBuild{BuildID: "newest"})
	if err != nil || state.Phase != WorkerUpdateFailed || state.OperationID != original.ID {
		t.Fatal("cached build was treated as a live recovery confirmation", state, err)
	}
}

func TestRejectedWorkerReceiptFollowsApplied(t *testing.T) {
	t.Run("same-build-rejection", func(t *testing.T) {
		testRejectedWorkerReceiptFollowsApplied(t, "current", "current", true)
	})
	t.Run("rejected-before-different-build-applied", func(t *testing.T) {
		testRejectedWorkerReceiptFollowsApplied(t, "old", "abandoned-candidate", true)
	})
	t.Run("current-build-still-matches-rejected-upgrade-source", func(t *testing.T) {
		testRejectedWorkerReceiptFollowsApplied(t, "current", "new", false)
	})
	t.Run("unknown-source-build", func(t *testing.T) {
		testRejectedWorkerReceiptFollowsApplied(t, "", "legacy-candidate", false)
	})
}

func TestWorkerUpgradeFollowsLatestDeviceReceipt(t *testing.T) {
	current := domain.WorkerBuild{BuildID: "current", Lifecycle: 1, Managed: true, SafeUpdate: true}
	now := time.Now()
	old := supervisor.Operation{DeviceID: "device", Created: now.Add(-time.Minute), Phase: "applied",
		Input: domain.WorkerReplacement{ID: "old", BuildID: "old-build"}}
	applied := supervisor.Operation{DeviceID: "device", Created: now, Phase: "applied",
		Input: domain.WorkerReplacement{ID: "latest", BuildID: current.BuildID}}
	waiting := supervisor.Operation{DeviceID: "device", Created: now, Phase: "waiting",
		Input: domain.WorkerReplacement{ID: "latest", ExpectedBuildID: current.BuildID, BuildID: "next"}}
	for _, tc := range []struct {
		name      string
		prior     *supervisor.Operation
		latest    supervisor.Operation
		wantPhase WorkerUpdatePhase
	}{
		{"first connection", nil, applied, WorkerCurrent},
		{"stale applied receipt", &old, applied, WorkerCurrent},
		{"newer operation waiting", &old, waiting, WorkerWaiting},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			u := workerUpgradeClient{directory: t.TempDir(), device: "device"}
			if tc.prior != nil {
				if err := u.save(&workerUpgradeRecord{DeviceID: u.device, Input: tc.prior.Input, Operation: tc.prior}); err != nil {
					t.Fatal(err)
				}
			}
			a, b := net.Pipe()
			go func() {
				defer b.Close()
				codec, _, err := protocol.Welcome(b, u.device, current)
				if err != nil {
					return
				}
				for {
					var f protocol.Frame
					if codec.Read(&f) != nil {
						return
					}
					var request struct{ ID string }
					if f.Method != "worker.update.status" || json.Unmarshal(f.Body, &request) != nil {
						t.Errorf("expected receipt status request, got %s", f.Method)
						return
					}
					if request.ID == "" {
						result(codec, f, tc.latest)
					} else if tc.prior != nil && request.ID == tc.prior.Input.ID {
						result(codec, f, tc.prior)
					} else {
						t.Errorf("unexpected receipt ID: %s", request.ID)
						return
					}
				}
			}()
			client, err := protocol.Connect(ctx, a, u.device)
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			state, err := u.observe(ctx, client, &current)
			if err != nil || state.Phase != tc.wantPhase || state.OperationID != tc.latest.Input.ID {
				t.Fatalf("latest receipt was not reflected: state=%+v err=%v", state, err)
			}
			r, err := u.load()
			if err != nil || r == nil || r.Input.ID != tc.latest.Input.ID {
				t.Fatalf("latest receipt was not persisted: record=%+v err=%v", r, err)
			}
		})
	}
}

func testRejectedWorkerReceiptFollowsApplied(t *testing.T, source, target string, shouldFollow bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	build := domain.WorkerBuild{BuildID: "current", SafeUpdate: true, Lifecycle: 1}
	applied := supervisor.Operation{
		DeviceID: "device", Phase: "applied",
		Input: domain.WorkerReplacement{ID: "applied", ExpectedBuildID: "old", BuildID: "current", SchemaMigration: true},
	}
	u := workerUpgradeClient{directory: t.TempDir(), device: "device"}
	rejected := workerUpgradeRecord{
		DeviceID: "device", Rejected: true, Error: "执行服务版本已变化，请重新检查",
		Input: domain.WorkerReplacement{ID: "rejected", ExpectedBuildID: source, BuildID: target},
	}
	if err := u.save(&rejected); err != nil {
		t.Fatal(err)
	}

	a, b := net.Pipe()
	go func() {
		defer b.Close()
		codec, epoch, err := protocol.Welcome(b, "device", build)
		if err != nil {
			return
		}
		observed := applied
		observed.Phase = "observing"
		for {
			var frame protocol.Frame
			if codec.Read(&frame) != nil {
				return
			}
			if frame.Method != "worker.update.status" {
				_ = codec.Write(protocol.Frame{
					Type: "result", ID: frame.ID, Epoch: epoch, DeviceID: "device",
					ErrorCode: "notSent", Error: "unexpected update submission",
				})
				continue
			}
			result(codec, frame, observed)
			observed = applied
		}
	}()
	client, err := protocol.Connect(ctx, a, "device")
	if err != nil {
		a.Close()
		t.Fatal(err)
	}
	defer client.Close()

	candidate := build
	if !shouldFollow {
		candidate.BuildID = target
	}
	state, err := u.observe(ctx, client, &candidate)
	if err != nil || state.Phase != WorkerUpdateFailed || state.OperationID != "rejected" {
		t.Fatalf("unconfirmed update hid the rejected receipt: state=%+v err=%v", state, err)
	}
	state, err = u.observe(ctx, client, &candidate)
	if !shouldFollow {
		if err != nil || state.Phase != WorkerUpdateFailed || state.OperationID != "rejected" {
			t.Fatalf("an applied receipt displaced a rejection without evidence the writer changed: state=%+v err=%v", state, err)
		}
		return
	}
	if err != nil || state.Phase != WorkerCurrent || state.OperationID != "applied" || state.Message != "" {
		t.Fatalf("a stale rejection masked the applied update: state=%+v err=%v", state, err)
	}
	state, err = u.update(ctx, client, &build, true, "when-idle", false)
	if err != nil || state.Phase != WorkerCurrent || state.OperationID != "applied" || state.Message != "" {
		t.Fatalf("retry dispatched an update for the current build: state=%+v err=%v", state, err)
	}
	current, err := u.load()
	if err != nil || current == nil || current.Input.ID != "applied" {
		t.Fatalf("retry replaced the applied receipt: record=%+v err=%v", current, err)
	}
	raw, err := os.ReadFile(filepath.Join(u.directory, "client-updates", "receipts", "rejected.json"))
	var archived workerUpgradeRecord
	if err != nil || json.Unmarshal(raw, &archived) != nil || !archived.Rejected || archived.Input.ID != "rejected" {
		t.Fatalf("reconciliation lost the rejected receipt: record=%+v err=%v", archived, err)
	}
}

func TestFirstUpgradeWithIndependentPowerRequiresSuccessfulHandoff(t *testing.T) {
	refusal := errors.New("device power service unavailable")
	client := workerUpgradeClient{
		directory:  t.TempDir(),
		device:     "device",
		knownBuild: &domain.WorkerBuild{BuildID: "old", Schema: 18},
		preparePower: func(context.Context, string) error {
			return refusal
		},
		legacy: func(context.Context, domain.WorkerReplacement) (supervisor.Operation, error) {
			t.Fatal("installer would stop the only process holding the assertions")
			return supervisor.Operation{}, nil
		},
	}
	candidate := &domain.WorkerBuild{BuildID: "new", Schema: 18, PowerService: true}
	state, err := client.update(t.Context(), nil, candidate, true, "when-idle", false)
	if !errors.Is(err, refusal) || state == nil || state.Phase != WorkerUpdateFailed {
		t.Fatalf("power failure must be definite before upgrade submission: state=%+v err=%v", state, err)
	}
	if intent, err := client.load(); err != nil || intent != nil {
		t.Fatalf("upgrade intent persisted despite failed preflight: %+v %v", intent, err)
	}
}
