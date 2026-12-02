package worker

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"testing"

	"shioji/internal/domain"
	"shioji/internal/protocol"
	"shioji/internal/transport"
)

func newSelfHealTestServer(t *testing.T, managed bool) *Server {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "shioji-sh-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	s, err := New(t.Context(), Config{
		Directory:          dir,
		LauncherExecutable: "/bin/sh",
		RequestUpdate:      func(domain.WorkerReplacement) (domain.WorkerUpdateResult, error) { return domain.WorkerUpdateResult{Ready: true}, nil },
		BackgroundManaged:  managed,
		RuntimeHosted:      true,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	s.build.BuildID = "worker-build-v1"
	s.build.BuiltAt = 1700000100
	s.build.RuntimeHost = domain.RuntimeHostRegistrationRefresh
	return s
}

func TestServerReportsRuntimeHostStaleInWelcomeAndWorkerInfo(t *testing.T) {
	s := newSelfHealTestServer(t, false)
	wantReason := "Shioji 已更新，旧版后台 Runtime 将在空闲时安全切换"
	wantTarget := "/Applications/Shioji.app/Contents/MacOS/shioji-runtime#1:9001"
	s.checkRuntimeHost = func(context.Context) transport.RuntimeHostHealth {
		return transport.RuntimeHostHealth{
			NeedsHandoff: true,
			Reason:       wantReason,
			Target:       wantTarget,
			AppHostPath:  "/Applications/Shioji.app",
		}
	}

	go func() { _ = s.Serve() }()

	conn, err := net.Dial("unix", filepath.Join(s.config.Directory, "worker.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	client, err := protocol.Connect(t.Context(), conn, s.store.DeviceID())
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	if client.Worker == nil || !client.Worker.RuntimeHostStale || client.Worker.RuntimeHostReason != wantReason || client.Worker.RuntimeHostTarget != wantTarget {
		t.Fatalf("welcome did not report stale runtime host: %+v", client.Worker)
	}

	var info domain.WorkerBuild
	if err := client.Call(t.Context(), "worker.info", nil, &info); err != nil {
		t.Fatal(err)
	}
	if !info.RuntimeHostStale || info.RuntimeHostReason != wantReason || info.RuntimeHostTarget != wantTarget {
		t.Fatalf("worker.info did not report stale runtime host: %+v", info)
	}
}

func TestWorkerSelfHealsStaleManagedRuntimeHostWhenIdleAndPreventsLoops(t *testing.T) {
	// Unmanaged workers must never trigger autonomous background handoff.
	unmanaged := newSelfHealTestServer(t, false)
	unmanaged.checkRuntimeHost = func(context.Context) transport.RuntimeHostHealth {
		return transport.RuntimeHostHealth{
			NeedsHandoff: true,
			Reason:       "stale",
			Target:       "/Applications/Shioji.app/Contents/MacOS/shioji-runtime#1:100",
			AppHostPath:  "/Applications/Shioji.app",
		}
	}
	unmanaged.dispatchSelfHealUpdate = func(context.Context, string, string, string, domain.WorkerReplacement) error {
		t.Fatal("unmanaged worker must not autonomously dispatch handoff")
		return nil
	}
	if dispatched, retrySoon := unmanaged.trySelfHealRuntimeHost(t.Context()); dispatched || retrySoon {
		t.Fatalf("unmanaged worker returned dispatched=%v retrySoon=%v, want false/false", dispatched, retrySoon)
	}

	// Managed worker defers while busy, dispatches once idle, prevents loops for same
	// target across restarts, and dispatches again when a new App bundle inode arrives.
	s := newSelfHealTestServer(t, true)
	currentTarget := "/Applications/Shioji.app/Contents/MacOS/shioji-runtime#1:200"
	s.checkRuntimeHost = func(context.Context) transport.RuntimeHostHealth {
		return transport.RuntimeHostHealth{
			NeedsHandoff: true,
			Reason:       "Shioji 已更新，旧版后台 Runtime 将在空闲时安全切换",
			Target:       currentTarget,
			AppHostPath:  "/Applications/Shioji.app",
		}
	}
	var stagedFrom []string
	s.stageSelfHealWorker = func(_ context.Context, _, binary string) (domain.WorkerBuild, error) {
		stagedFrom = append(stagedFrom, binary)
		return s.build, nil // same-BuildID worker reuse
	}
	var dispatched []domain.WorkerReplacement
	s.dispatchSelfHealUpdate = func(_ context.Context, _, _, device string, in domain.WorkerReplacement) error {
		if device != s.store.DeviceID() {
			t.Fatalf("wrong device id %q, want %q", device, s.store.DeviceID())
		}
		dispatched = append(dispatched, in)
		return nil
	}

	// 1. Busy with an active interactive terminal: defer without dispatching.
	s.activeTerminals.Store(1)
	if ok, retrySoon := s.trySelfHealRuntimeHost(t.Context()); ok || !retrySoon {
		t.Fatalf("busy terminal should defer self-heal: ok=%v retrySoon=%v", ok, retrySoon)
	}
	if len(dispatched) != 0 {
		t.Fatalf("dispatched while terminal active: %+v", dispatched)
	}
	s.activeTerminals.Store(0)

	// 2. Busy with an active turn reservation: defer without dispatching.
	release := s.reserveDispatch(domain.Operation{ID: "op-busy", SessionID: "sess-1"})
	if ok, retrySoon := s.trySelfHealRuntimeHost(t.Context()); ok || !retrySoon {
		t.Fatalf("busy dispatch should defer self-heal: ok=%v retrySoon=%v", ok, retrySoon)
	}
	if len(dispatched) != 0 {
		t.Fatalf("dispatched while turn reserved: %+v", dispatched)
	}
	release()

	// 3. Idle: stages Shioji.app/Contents/MacOS/shioji-worker and dispatches drained RuntimeHandoff.
	if ok, retrySoon := s.trySelfHealRuntimeHost(t.Context()); !ok || retrySoon {
		t.Fatalf("idle managed worker did not self-heal: ok=%v retrySoon=%v", ok, retrySoon)
	}
	if len(stagedFrom) != 1 || stagedFrom[0] != filepath.Join("/Applications/Shioji.app", "Contents", "MacOS", "shioji-worker") {
		t.Fatalf("unexpected stage paths: %+v", stagedFrom)
	}
	if len(dispatched) != 1 {
		t.Fatalf("expected 1 dispatch, got %d", len(dispatched))
	}
	got := dispatched[0]
	if !got.RuntimeHandoff || got.SchemaMigration || got.Explicit || got.Policy != "when-idle" ||
		got.ExpectedBuildID != s.build.BuildID || got.BuildID != s.build.BuildID {
		t.Fatalf("unexpected self-heal replacement: %+v", got)
	}

	// 4. Loop prevention: clearing in-memory attempted target still respects durable record on disk.
	s.runtimeHostMu.Lock()
	s.runtimeHostAttempted = ""
	s.runtimeHostMu.Unlock()
	if ok, retrySoon := s.trySelfHealRuntimeHost(t.Context()); ok || retrySoon {
		t.Fatalf("same target re-triggered self-heal after reload: ok=%v retrySoon=%v", ok, retrySoon)
	}
	if len(dispatched) != 1 {
		t.Fatalf("self-heal looped for same target: %d dispatches", len(dispatched))
	}

	// 5. New App bundle update (new inode) triggers self-heal again cleanly.
	currentTarget = "/Applications/Shioji.app/Contents/MacOS/shioji-runtime#1:300"
	if ok, retrySoon := s.trySelfHealRuntimeHost(t.Context()); !ok || retrySoon {
		t.Fatalf("new target inode did not trigger self-heal: ok=%v retrySoon=%v", ok, retrySoon)
	}
	if len(dispatched) != 2 {
		t.Fatalf("expected 2 dispatches after new bundle inode, got %d", len(dispatched))
	}
}

func TestWorkerSelfHealSkipsSchemaMismatchAndDowngrade(t *testing.T) {
	s := newSelfHealTestServer(t, true)
	s.checkRuntimeHost = func(context.Context) transport.RuntimeHostHealth {
		return transport.RuntimeHostHealth{
			NeedsHandoff: true,
			Reason:       "stale",
			Target:       "/Applications/Shioji.app/Contents/MacOS/shioji-runtime#1:400",
			AppHostPath:  "/Applications/Shioji.app",
		}
	}
	s.dispatchSelfHealUpdate = func(context.Context, string, string, string, domain.WorkerReplacement) error {
		t.Fatal("unsafe candidate must not be auto-dispatched")
		return nil
	}

	// Cross-schema candidate must NOT auto-migrate in background.
	s.stageSelfHealWorker = func(context.Context, string, string) (domain.WorkerBuild, error) {
		cand := s.build
		cand.BuildID = "worker-build-v2"
		cand.BuiltAt = s.build.BuiltAt + 100
		cand.Schema = s.build.Schema + 1
		return cand, nil
	}
	if ok, retrySoon := s.trySelfHealRuntimeHost(t.Context()); ok || retrySoon {
		t.Fatalf("cross-schema candidate triggered self-heal: ok=%v retrySoon=%v", ok, retrySoon)
	}

	// Older candidate must NOT downgrade the running worker.
	s.stageSelfHealWorker = func(context.Context, string, string) (domain.WorkerBuild, error) {
		cand := s.build
		cand.BuildID = "worker-build-v0"
		cand.BuiltAt = s.build.BuiltAt - 100
		return cand, nil
	}
	if ok, retrySoon := s.trySelfHealRuntimeHost(t.Context()); ok || retrySoon {
		t.Fatalf("downgrade candidate triggered self-heal: ok=%v retrySoon=%v", ok, retrySoon)
	}
}
