package worker

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"testing"

	"shioji/internal/domain"
	"shioji/internal/harness"
	"shioji/internal/harness/claudecode"
	"shioji/internal/protocol"
)

func TestProfileContextWindowChangesPersistAndRejectStaleOrInvalidEdits(t *testing.T) {
	s, _ := memoryWorker(t, memoryHarness{id: "memory"}, claudecode.Adapter{State: t.TempDir()})
	id := domain.NewID()
	if _, err := s.createAgentProfile(domain.AgentProfile{
		ID: id, Name: "Gateway API", HarnessID: domain.AgentAnthropic, Mode: domain.AgentProfileAPI,
	}); err != nil {
		t.Fatal(err)
	}
	// Unauthorized profile must reject context window edits.
	badVal := int64(1_000_000)
	if body, err := json.Marshal(protocol.ProfileContextWindowInput{ID: id, Model: "m", ContextWindow: &badVal}); err != nil {
		t.Fatal(err)
	} else if _, err := s.handle("runtime.profile.context_window", body); err == nil || err.Error() != "请先连接此 Profile" {
		t.Fatalf("unauthorized profile must be rejected, got %v", err)
	}

	if err := s.bindAgentProfile(id); err != nil {
		t.Fatal(err)
	}
	runtime, err := (memoryHarness{id: id}).Start(s.ctx, harness.StartOptions{})
	if err != nil {
		t.Fatal(err)
	}
	s.runtimeMu.Lock()
	s.catalogs[id] = runtime
	s.runtimeMu.Unlock()

	model := id + "-model"
	change := func(previous, next *int64) (protocol.AgentSetupResult, error) {
		body, err := json.Marshal(protocol.ProfileContextWindowInput{
			ID: id, Model: model, Previous: previous, ContextWindow: next,
		})
		if err != nil {
			t.Fatal(err)
		}
		value, err := s.handle("runtime.profile.context_window", body)
		if err != nil {
			return protocol.AgentSetupResult{}, err
		}
		return value.(protocol.AgentSetupResult), nil
	}

	// Out-of-bounds values must be rejected.
	tooSmall := int64(8192)
	if _, err := change(nil, &tooSmall); err == nil {
		t.Fatal("expected < 32,000 context window to be rejected")
	}
	tooLarge := int64(3_000_000)
	if _, err := change(nil, &tooLarge); err == nil {
		t.Fatal("expected > 2,000,000 context window to be rejected")
	}

	// Valid save persists to disk and surfaces in HarnessInfo.ContextWindowOverrides.
	oneM := int64(1_048_576)
	saved, err := change(nil, &oneM)
	if err != nil || !saved.Ready {
		t.Fatalf("save 1M failed: %+v, %v", saved, err)
	}
	stored, err := harness.ReadProfileContextWindows(s.agentProfileHome(id))
	if err != nil || stored[model] != oneM {
		t.Fatalf("stored context windows = %v, %v", stored, err)
	}
	var found bool
	for _, info := range saved.Catalog {
		if info.ID == id {
			found = info.ContextWindowOverrides[model] == oneM
		}
	}
	if !found {
		t.Fatalf("catalog did not expose ContextWindowOverrides for %s: %+v", id, saved.Catalog)
	}

	// Stale optimistic-lock Previous must be rejected.
	small := int64(128_000)
	if _, err := change(nil, &small); err == nil {
		t.Fatal("stale client overwrote context window")
	}

	// Updating with matching Previous succeeds.
	if _, err := change(&oneM, &small); err != nil {
		t.Fatalf("update with matching previous failed: %v", err)
	}

	// Clearing back to automatic (nil) removes override without stopping runtime.
	if _, err := change(&small, nil); err != nil {
		t.Fatalf("restore automatic failed: %v", err)
	}
	if stored, err = harness.ReadProfileContextWindows(s.agentProfileHome(id)); err != nil || len(stored) != 0 || runtime.Stopped() {
		t.Fatalf("automatic restore failed: stored=%v err=%v stopped=%v", stored, err, runtime.Stopped())
	}
}

type reloadableHarness struct {
	memoryHarness
	needsReload *atomic.Bool
	starts      *atomic.Int32
}

type reloadableRuntime struct {
	*memoryRuntime
	needsReload *atomic.Bool
}

func (a reloadableHarness) Start(ctx context.Context, options harness.StartOptions) (harness.Runtime, error) {
	base, err := a.memoryHarness.Start(ctx, options)
	if err != nil {
		return nil, err
	}
	if !options.CatalogOnly {
		a.starts.Add(1)
	}
	return &reloadableRuntime{memoryRuntime: base.(*memoryRuntime), needsReload: a.needsReload}, nil
}

func (r *reloadableRuntime) NeedsConfigReload(domain.RunConfig) bool {
	return r.needsReload.Load()
}

func TestConfigReloadRuntimeReplacesOnlyWhenIdle(t *testing.T) {
	var needsReload atomic.Bool
	var starts atomic.Int32
	s, ws := memoryWorker(t, reloadableHarness{
		memoryHarness: memoryHarness{id: "reloadable", hold: true},
		needsReload:   &needsReload,
		starts:        &starts,
	})
	op, err := s.submit(domain.Submission{
		HarnessID:   "reloadable",
		OperationID: "op-1",
		WorkspaceID: ws.ID,
		Text:        "hello",
		Config:      domain.RunConfig{Model: "reloadable-model", Permission: "limited"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := awaitReceipt(t, s, "op-1"); got.State != "confirmed" {
		t.Fatalf("op-1 state = %+v", got)
	}
	if starts.Load() != 1 {
		t.Fatalf("initial starts = %d, want 1", starts.Load())
	}

	s.dispatchMu.Lock()
	first, err := s.openSessionRuntime(s.ctx, op.SessionID, nil)
	s.dispatchMu.Unlock()
	if err != nil {
		t.Fatal(err)
	}

	// Mark runtime as needing a context window reload while the held turn is still active:
	// must NOT interrupt or reject, and must retain the existing runtime.
	needsReload.Store(true)
	s.dispatchMu.Lock()
	same, err := s.openSessionRuntime(s.ctx, op.SessionID, nil)
	s.dispatchMu.Unlock()
	if err != nil {
		t.Fatalf("active turn should not fail on ConfigReloadRuntime: %v", err)
	}
	if same != first || starts.Load() != 1 {
		t.Fatalf("active turn unexpectedly replaced runtime (starts=%d)", starts.Load())
	}

	// Complete the held turn via its runtime event channel, making the session idle.
	rr := first.(*reloadableRuntime)
	if err := rr.options.OnEvent(domain.Event{
		SessionID: op.SessionID,
		Type:      "turn",
		Turn:      &domain.Turn{ID: "turn/op-1", Status: "completed"},
	}); err != nil {
		t.Fatal(err)
	}

	// Once idle, submitting the next turn must seamlessly replace the old runtime.
	if _, err := s.submit(domain.Submission{
		HarnessID:   "reloadable",
		OperationID: "op-2",
		WorkspaceID: ws.ID,
		SessionID:   op.SessionID,
		Text:        "after reload",
		Config:      domain.RunConfig{Model: "reloadable-model", Permission: "limited"},
	}); err != nil {
		t.Fatal(err)
	}
	if got := awaitReceipt(t, s, "op-2"); got.State != "confirmed" {
		t.Fatalf("op-2 state = %+v", got)
	}
	if starts.Load() != 2 {
		t.Fatalf("idle session did not reload runtime on next turn (starts=%d, want 2)", starts.Load())
	}
}
