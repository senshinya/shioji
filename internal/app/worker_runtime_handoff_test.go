package app

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"shioji/internal/domain"
	"shioji/internal/protocol"
	"shioji/internal/supervisor"
)

func TestSSHOwnedFixedHostUpgradePersistsRuntimeHandoffBeforeDispatch(t *testing.T) {
	u := workerUpgradeClient{directory: t.TempDir(), device: "device",
		knownBuild: &domain.WorkerBuild{BuildID: "old", Schema: 17, Lifecycle: 1}}
	candidate := &domain.WorkerBuild{BuildID: "next", Schema: 17, Lifecycle: 1, RuntimeHost: 1}
	u.legacy = func(_ context.Context, in domain.WorkerReplacement) (supervisor.Operation, error) {
		stored, err := u.load()
		if err != nil || stored == nil || stored.Input != in || !in.RuntimeHandoff || in.SchemaMigration {
			t.Fatal("Runtime ownership upgrade was not durably accepted before sending", stored, in, err)
		}
		return supervisor.Operation{}, errors.New("lost SSH response")
	}
	if _, err := u.update(context.Background(), nil, candidate, true, "when-idle", false); err == nil {
		t.Fatal("unknown receipt was reported as completed")
	}
	prior, err := u.load()
	if err != nil || prior == nil {
		t.Fatal(prior, err)
	}
	u.legacy = func(context.Context, domain.WorkerReplacement) (supervisor.Operation, error) {
		t.Fatal("unknown Runtime handoff was resent")
		return supervisor.Operation{}, nil
	}
	u.control = func(_ context.Context, action, id string) (supervisor.Operation, error) {
		if action != "status" || (id != "" && id != prior.Input.ID) {
			t.Fatalf("wrong observation: %s %s", action, id)
		}
		return supervisor.Operation{DeviceID: "device", Input: prior.Input, Phase: "waiting"}, nil
	}
	state, err := u.update(context.Background(), nil, candidate, false, "when-idle", false)
	if err != nil || state.Phase != WorkerWaiting {
		t.Fatal("reconnection did not observe the original handoff", state, err)
	}
}

func TestRegistrationRetryResumesOriginalDrainedUpgrade(t *testing.T) {
	op := supervisor.Operation{Legacy: true, Phase: "blocked", DeviceID: "device",
		Input:                 domain.WorkerReplacement{ID: "drained-upgrade", Policy: "when-idle", BuildID: "next", ExpectedBuildID: "old", RuntimeHandoff: true},
		ExecutionRegistration: supervisor.RestoreExecutionRegistration}
	u := workerUpgradeClient{directory: t.TempDir(), device: op.DeviceID}
	u.control = func(_ context.Context, action, id string) (supervisor.Operation, error) {
		return op, nil
	}
	u.repair = func(_ context.Context, in domain.WorkerReplacement) (supervisor.Operation, error) {
		if in != op.Input {
			t.Fatalf("retry sent a new upgrade: %+v", in)
		}
		resumed := op
		resumed.Phase = "installing"
		return resumed, nil
	}
	state, err := u.retryDetached(t.Context(), op.Input.ID, nil)
	if err != nil || state.OperationID != op.Input.ID || state.OperationPhase != "installing" {
		t.Fatalf("retry did not track the original installation: %+v, %v", state, err)
	}
	state, err = u.update(t.Context(), nil, nil, true, "when-idle", false)
	if err != nil || state.OperationID != op.Input.ID || state.OperationPhase != "installing" {
		t.Fatalf("update retry did not track the original installation: %+v, %v", state, err)
	}
}

func TestRuntimeHandoffPreparationFailureIsDefiniteRejection(t *testing.T) {
	u := workerUpgradeClient{directory: t.TempDir(), device: "device",
		knownBuild: &domain.WorkerBuild{BuildID: "old", Schema: 17, Lifecycle: 1}}
	u.legacy = func(context.Context, domain.WorkerReplacement) (supervisor.Operation, error) {
		return supervisor.Operation{}, &protocol.RemoteError{Code: "notSent", Message: "Runtime unavailable"}
	}
	state, err := u.update(context.Background(), nil, &domain.WorkerBuild{BuildID: "next", Schema: 17, RuntimeHost: 1}, true, "when-idle", false)
	if err == nil || state.Phase != WorkerUpdateFailed {
		t.Fatal("failed preflight became an unknown in-flight operation", state, err)
	}
}

func TestFirstUpgradeOfRegisteredExecutionRuntimeUsesDrainedHandoff(t *testing.T) {
	for _, tc := range []struct {
		name        string
		version     int
		managed     bool
		wantHandoff bool
	}{
		{"previously registered v1", 1, true, true},
		{"previously registered v2", 2, true, true},
		{"registration already migrated", domain.RuntimeHostRegistrationRefresh, true, false},
		{"login startup disabled", 2, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u := workerUpgradeClient{directory: t.TempDir(), device: "device",
				knownBuild: &domain.WorkerBuild{BuildID: "old", Schema: 17, Lifecycle: 1, RuntimeHost: tc.version, RuntimeHosted: true, Managed: tc.managed}}
			u.legacy = func(_ context.Context, in domain.WorkerReplacement) (supervisor.Operation, error) {
				if in.RuntimeHandoff != tc.wantHandoff || in.SchemaMigration || in.Policy != "when-idle" {
					t.Fatalf("unexpected update path: %+v", in)
				}
				return supervisor.Operation{}, &protocol.RemoteError{Code: "notSent", Message: "test reached installer"}
			}
			candidate := &domain.WorkerBuild{BuildID: "next", Schema: 17, Lifecycle: 1, RuntimeHost: domain.RuntimeHostRegistrationRefresh}
			if _, err := u.update(t.Context(), nil, candidate, false, "when-idle", false); err == nil {
				t.Fatal("the installer result was not observed")
			}
		})
	}
}

func TestSameBuildIDStaleRuntimeHostTriggersAutomaticDrainedHandoffAndPreventsLoops(t *testing.T) {
	dir := t.TempDir()
	build := &domain.WorkerBuild{
		BuildID:       "reused-worker",
		BuiltAt:       1700000000,
		Schema:        17,
		SafeUpdate:    true,
		Lifecycle:     1,
		RuntimeHost:   domain.RuntimeHostRegistrationRefresh,
		RuntimeHosted: true,
		Managed:       true,
	}
	client := &protocol.Client{DeviceID: "device", Worker: build}

	// Seed an older applied receipt for the same BuildID from a previous update.
	seed := workerUpgradeClient{directory: dir, device: "device", knownBuild: build}
	oldOp := supervisor.Operation{
		DeviceID: "device",
		Phase:    "applied",
		Input: domain.WorkerReplacement{
			ID:              "previous-upgrade",
			ExpectedBuildID: "older-worker",
			BuildID:         build.BuildID,
			Policy:          "when-idle",
			RuntimeHandoff:  true,
		},
	}
	if err := seed.save(&workerUpgradeRecord{
		DeviceID:          "device",
		RuntimeHostTarget: "/Applications/Shioji.app/Contents/MacOS/shioji-runtime#1:100",
		Input:             oldOp.Input,
		Operation:         &oldOp,
	}); err != nil {
		t.Fatal(err)
	}

	// Healthy host with same BuildID stays current and does not trigger handoff.
	healthy := workerUpgradeClient{directory: dir, device: "device", knownBuild: build}
	healthy.control = func(context.Context, string, string) (supervisor.Operation, error) {
		return oldOp, nil
	}
	healthy.legacy = func(context.Context, domain.WorkerReplacement) (supervisor.Operation, error) {
		t.Fatal("healthy same-BuildID worker should not trigger handoff")
		return supervisor.Operation{}, nil
	}
	if s := healthy.baseService(build, build); s.Phase != WorkerCurrent || s.Automatic() {
		t.Fatalf("healthy same-BuildID service = %+v, want WorkerCurrent/non-automatic", s)
	}

	// Stale Runtime host (e.g. App-only update reusing worker BuildID) marks WorkerAvailable + Automatic.
	targetV2 := "/Applications/Shioji.app/Contents/MacOS/shioji-runtime#1:200"
	reason := "Shioji 已更新，旧版后台 Runtime 将在空闲时安全切换"
	var sent []domain.WorkerReplacement
	var lastOp supervisor.Operation
	stale := workerUpgradeClient{
		directory:              dir,
		device:                 "device",
		knownBuild:             build,
		runtimeHandoffRequired: true,
		runtimeHandoffReason:   reason,
		runtimeHostTarget:      targetV2,
		control: func(_ context.Context, action, id string) (supervisor.Operation, error) {
			if action != "status" {
				t.Fatalf("unexpected control action %q", action)
			}
			if id == oldOp.Input.ID || id == "" && lastOp.Input.ID == "" {
				return oldOp, nil
			}
			return lastOp, nil
		},
		legacy: func(_ context.Context, in domain.WorkerReplacement) (supervisor.Operation, error) {
			sent = append(sent, in)
			return supervisor.Operation{}, &protocol.RemoteError{Code: "notSent", Message: "preflight failed"}
		},
	}

	observed, err := stale.observe(t.Context(), client, build)
	if err != nil {
		t.Fatal(err)
	}
	if observed.Phase != WorkerAvailable || !observed.RuntimeHandoffNeeded || !observed.Automatic() || observed.Message != reason {
		t.Fatalf("stale runtime host was not surfaced for automatic handoff: %+v", observed)
	}

	// Automatic dispatch for targetV2 sends a when-idle RuntimeHandoff even though BuildID is identical.
	state, err := stale.update(t.Context(), client, build, false, "when-idle", false)
	if err == nil || state.Phase != WorkerUpdateFailed {
		t.Fatalf("expected preflight failure state, got %+v err=%v", state, err)
	}
	if len(sent) != 1 {
		t.Fatalf("expected 1 handoff dispatch, got %d", len(sent))
	}
	if !sent[0].RuntimeHandoff || sent[0].SchemaMigration || sent[0].ExpectedBuildID != build.BuildID || sent[0].BuildID != build.BuildID || sent[0].Policy != "when-idle" {
		t.Fatalf("unexpected same-BuildID handoff input: %+v", sent[0])
	}

	// A second automatic attempt for the SAME failed targetV2 must NOT loop.
	state, err = stale.update(t.Context(), client, build, false, "when-idle", false)
	if err != nil || state.Phase != WorkerUpdateFailed || len(sent) != 1 {
		t.Fatalf("automatic retry looped for same target: state=%+v err=%v dispatches=%d", state, err, len(sent))
	}

	// An explicit user retry for targetV2 IS allowed.
	stale.legacy = func(_ context.Context, in domain.WorkerReplacement) (supervisor.Operation, error) {
		sent = append(sent, in)
		lastOp = supervisor.Operation{DeviceID: "device", Legacy: true, Phase: "waiting", Input: in}
		return lastOp, nil
	}
	state, err = stale.update(t.Context(), client, build, true, "when-idle", false)
	if err != nil || state.Phase != WorkerWaiting || len(sent) != 2 {
		t.Fatalf("explicit retry did not dispatch handoff: state=%+v err=%v dispatches=%d", state, err, len(sent))
	}

	// Mark targetV2 handoff as failed, then simulate a NEW App update (targetV3):
	// automatic handoff MUST run for the new bundle inode.
	lastOp.Phase, lastOp.Error = "failed", "transient failure"
	if _, err := stale.observe(t.Context(), client, build); err != nil {
		t.Fatal(err)
	}
	stale.runtimeHostTarget = "/Applications/Shioji.app/Contents/MacOS/shioji-runtime#1:300"
	state, err = stale.update(t.Context(), client, build, false, "when-idle", false)
	if err != nil || state.Phase != WorkerWaiting || len(sent) != 3 {
		t.Fatalf("new App bundle inode did not trigger automatic handoff: state=%+v err=%v dispatches=%d", state, err, len(sent))
	}
}

func TestDifferentBuildIDWithStaleRuntimeHostUsesDrainedRuntimeHandoff(t *testing.T) {
	current := &domain.WorkerBuild{
		BuildID:       "old-worker",
		BuiltAt:       1700000000,
		Schema:        17,
		SafeUpdate:    true,
		Lifecycle:     1,
		RuntimeHost:   domain.RuntimeHostRegistrationRefresh,
		RuntimeHosted: true,
		Managed:       true,
	}
	candidate := &domain.WorkerBuild{
		BuildID:     "new-worker",
		BuiltAt:     1700000100,
		Schema:      17,
		SafeUpdate:  true,
		Lifecycle:   1,
		RuntimeHost: domain.RuntimeHostRegistrationRefresh,
	}
	var got domain.WorkerReplacement
	u := workerUpgradeClient{
		directory:              t.TempDir(),
		device:                 "device",
		knownBuild:             current,
		runtimeHandoffRequired: true,
		runtimeHandoffReason:   "Shioji 已更新，旧版后台 Runtime 将在空闲时安全切换",
		runtimeHostTarget:      "/Applications/Shioji.app/Contents/MacOS/shioji-runtime#1:400",
		legacy: func(_ context.Context, in domain.WorkerReplacement) (supervisor.Operation, error) {
			got = in
			return supervisor.Operation{}, &protocol.RemoteError{Code: "notSent", Message: "reached installer"}
		},
	}
	if _, err := u.update(t.Context(), nil, candidate, false, "when-idle", false); err == nil {
		t.Fatal("expected installer rejection")
	}
	if !got.RuntimeHandoff || got.ExpectedBuildID != "old-worker" || got.BuildID != "new-worker" {
		t.Fatalf("different-BuildID update with stale runtime host did not use RuntimeHandoff: %+v", got)
	}
}

func TestRequireRuntimeHandoffDoesNotOverrideNewerOrUnsafeWorker(t *testing.T) {
	newer := &domain.WorkerBuild{BuildID: "newer", BuiltAt: 200, Schema: 17, SafeUpdate: true, Lifecycle: 1, RuntimeHost: 3}
	older := &domain.WorkerBuild{BuildID: "older", BuiltAt: 100, Schema: 17, SafeUpdate: true, Lifecycle: 1, RuntimeHost: 3}
	s := newWorkerService(newer, older).requireRuntimeHandoff("stale")
	if s.Phase != WorkerNewer || s.RuntimeHandoffNeeded || s.Automatic() {
		t.Fatalf("requireRuntimeHandoff overrode WorkerNewer: %+v", s)
	}

	unsafe := &domain.WorkerBuild{BuildID: "same", BuiltAt: 100, Schema: 17, SafeUpdate: false, Lifecycle: 1, RuntimeHost: 3}
	s2 := newWorkerService(unsafe, unsafe).requireRuntimeHandoff("stale")
	if s2.Phase != WorkerCurrent || s2.RuntimeHandoffNeeded || s2.Automatic() {
		t.Fatalf("requireRuntimeHandoff overrode non-SafeUpdate worker: %+v", s2)
	}
}

func TestRemoteWorkerBuildRuntimeHostStaleTriggersRemoteHandoffVisibility(t *testing.T) {
	reason := "Shioji 已更新，旧版后台 Runtime 将在空闲时安全切换"
	target := "/Applications/Shioji.app/Contents/MacOS/shioji-runtime#1:777"
	remoteBuild := &domain.WorkerBuild{
		BuildID:           "same-remote-worker",
		BuiltAt:           1700000000,
		Schema:            17,
		SafeUpdate:        true,
		Lifecycle:         1,
		RuntimeHost:       domain.RuntimeHostRegistrationRefresh,
		RuntimeHosted:     true,
		Managed:           true,
		RuntimeHostStale:  true,
		RuntimeHostReason: reason,
		RuntimeHostTarget: target,
	}
	candidate := &domain.WorkerBuild{
		BuildID:     "same-remote-worker",
		BuiltAt:     1700000000,
		Schema:      17,
		SafeUpdate:  true,
		Lifecycle:   1,
		RuntimeHost: domain.RuntimeHostRegistrationRefresh,
	}

	var sent domain.WorkerReplacement
	u := workerUpgradeClient{
		directory:              t.TempDir(),
		device:                 "remote-mac",
		knownBuild:             remoteBuild,
		runtimeHandoffRequired: remoteBuild.RuntimeHostStale,
		runtimeHandoffReason:   remoteBuild.RuntimeHostReason,
		runtimeHostTarget:      remoteBuild.RuntimeHostTarget,
		control: func(_ context.Context, action, _ string) (supervisor.Operation, error) {
			if action != "status" {
				t.Fatalf("unexpected control action %q", action)
			}
			return supervisor.Operation{DeviceID: "remote-mac", Legacy: true, Phase: "waiting", Input: sent}, nil
		},
		legacy: func(_ context.Context, in domain.WorkerReplacement) (supervisor.Operation, error) {
			sent = in
			return supervisor.Operation{DeviceID: "remote-mac", Legacy: true, Phase: "waiting", Input: in}, nil
		},
	}

	service := u.baseService(remoteBuild, candidate)
	if service.Phase != WorkerAvailable || !service.RuntimeHandoffNeeded || service.Message != reason {
		t.Fatalf("remote stale worker did not surface handoff: %+v", service)
	}

	client := &protocol.Client{DeviceID: "remote-mac", Worker: remoteBuild}
	state, err := u.update(t.Context(), client, candidate, true, "when-idle", false)
	if err != nil || state.Phase != WorkerWaiting {
		t.Fatalf("remote explicit same-BuildID handoff failed: state=%+v err=%v", state, err)
	}
	if !sent.RuntimeHandoff || sent.ExpectedBuildID != remoteBuild.BuildID || sent.BuildID != candidate.BuildID {
		t.Fatalf("remote handoff did not send RuntimeHandoff: %+v", sent)
	}
}

func TestEnsureWorkerWaitsWithoutSpawningWhenSupervisorLeaseIsOwned(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	lease, err := supervisor.AcquireLease(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()

	started := time.Now()
	ctx, cancel := context.WithTimeout(t.Context(), 150*time.Millisecond)
	defer cancel()
	err = EnsureWorker(ctx, dir, "/nonexistent/shioji-worker")
	if err == nil || !strings.Contains(err.Error(), "后台服务尚未启动") || time.Since(started) < 120*time.Millisecond {
		t.Fatalf("EnsureWorker should wait for owned lease rather than failing to spawn: elapsed=%v err=%v", time.Since(started), err)
	}
}

func TestBootstrapFailureSurvivesOlderFixedHostReceipt(t *testing.T) {
	current := &domain.WorkerBuild{BuildID: "build", Lifecycle: 1, SafeUpdate: true, RuntimeHost: 3}
	client := &protocol.Client{Worker: current, DeviceID: "device"}
	u := workerUpgradeClient{directory: t.TempDir(), device: "device", runtimeHandoffRequired: true, runtimeHostTarget: "first"}
	old := supervisor.Operation{DeviceID: "device", Input: domain.WorkerReplacement{ID: "previous", BuildID: "build"}, Phase: "applied", Created: time.Now().Add(-time.Hour)}
	blocked := supervisor.Operation{DeviceID: "device", Legacy: true, Input: domain.WorkerReplacement{ID: "bootstrap", ExpectedBuildID: "build", BuildID: "build", RuntimeHandoff: true}, Phase: "blocked", Created: time.Now()}
	u.control = func(_ context.Context, _, id string) (supervisor.Operation, error) {
		if id == blocked.Input.ID {
			return blocked, nil
		}
		return old, nil
	}
	if err := u.save(&workerUpgradeRecord{DeviceID: u.device, Input: blocked.Input, Operation: &blocked, RuntimeHostTarget: "first"}); err != nil {
		t.Fatal(err)
	}
	state, err := u.observe(t.Context(), client, current)
	if err != nil || state.Phase != WorkerUpdateFailed || state.OperationID != "bootstrap" {
		t.Fatal(state, err)
	}
	u.runtimeHostTarget = "second"
	state, err = u.observe(t.Context(), client, current)
	if err != nil || !state.Automatic() {
		t.Fatal("changed installation still blocked", state, err)
	}
}

func TestLostSupervisorDoesNotReopenCompletedReceipt(t *testing.T) {
	u := workerUpgradeClient{directory: t.TempDir(), device: "device"}
	op := supervisor.Operation{DeviceID: u.device, Phase: "applied", Input: domain.WorkerReplacement{ID: "done", BuildID: "current"}}
	if err := u.save(&workerUpgradeRecord{DeviceID: u.device, Input: op.Input, Operation: &op}); err != nil {
		t.Fatal(err)
	}
	op.Phase = "observing" // Query's fallback when the fixed host has no socket.
	u.control = func(context.Context, string, string) (supervisor.Operation, error) { return op, nil }
	state, err := u.observe(t.Context(), nil, nil)
	prior, e := u.load()
	if err != nil || e != nil || state.OperationPhase != "applied" || prior.Operation.Phase != "applied" {
		t.Fatal("lost supervisor reopened terminal receipt", state, err, e)
	}
}
