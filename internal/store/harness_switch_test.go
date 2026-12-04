package store

import (
	"path/filepath"
	"strings"
	"testing"

	"shioji/internal/domain"
)

func TestHarnessSwitchFullDeltaRollbackAndRestartInvalidation(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	w, err := s.CreateWorkspace("demo", []string{"/tmp/demo"})
	if err != nil {
		t.Fatal(err)
	}
	launch := domain.LaunchContext{DeviceID: s.DeviceID(), CWD: "/tmp/demo"}
	cfgA := domain.RunConfig{Model: "codex-5", Permission: "default"}
	cfgB := domain.RunConfig{Model: "claude-opus", Permission: "default"}

	// Turn 1 on codex
	op1, err := s.AcceptForHarness(domain.Submission{
		OperationID: "op-1", WorkspaceID: w.ID, HarnessID: "codex", Text: "analyze auth bug", Config: cfgA,
	}, "codex", launch)
	if err != nil {
		t.Fatal(err)
	}
	sid := op1.SessionID
	if _, err := s.Apply(sid, domain.Event{Type: "session", Session: &domain.Session{
		ID: sid, WorkspaceID: w.ID, HarnessID: "codex", ThreadID: "thr-codex-1", Status: domain.ExecutionRunning, Config: cfgA, Context: launch,
	}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Apply(sid, domain.Event{Type: "turn", Turn: &domain.Turn{ID: "turn-1", Status: domain.ExecutionRunning}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Apply(sid, domain.Event{Type: "item.upsert", Item: &domain.Item{ID: "u1", TurnID: "turn-1", Kind: "user", Text: "analyze auth bug", Final: true}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Apply(sid, domain.Event{Type: "item.upsert", Item: &domain.Item{
		ID: "t1", TurnID: "turn-1", Kind: "tool", Name: "Bash", Text: "go test ./auth", Status: "completed", Final: true,
		Files: []domain.FileChange{{Path: "auth/token.go"}},
	}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Apply(sid, domain.Event{Type: "item.upsert", Item: &domain.Item{ID: "a1", TurnID: "turn-1", Kind: "assistant", Text: "Found missing expiry check in auth/token.go", Final: true}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Apply(sid, domain.Event{Type: "plan", Plan: &domain.Plan{
		TurnID: "turn-1", Explanation: "Fix token expiry", Steps: []domain.PlanStep{{Text: "Patch auth/token.go", Status: "in_progress"}},
	}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Apply(sid, domain.Event{Type: "turn", Turn: &domain.Turn{ID: "turn-1", Status: domain.ExecutionCompleted}}); err != nil {
		t.Fatal(err)
	}
	if err := s.CompleteInput("op-1", domain.DeliveryOutcome(false, false), "", "turn-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Apply(sid, domain.Event{Type: "session", Session: &domain.Session{
		ID: sid, WorkspaceID: w.ID, HarnessID: "codex", ThreadID: "thr-codex-1", Status: domain.ExecutionCompleted, Config: cfgA, Context: launch,
	}}); err != nil {
		t.Fatal(err)
	}

	// Verify Turn 1 got HarnessID populated automatically.
	detail, err := s.Session(sid, 0, 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(detail.Turns) != 1 || detail.Turns[0].HarnessID != "codex" {
		t.Fatalf("expected turn 1 harnessId=codex, got %+v", detail.Turns)
	}

	// Switch attempt that fails before native delivery -> must roll back completely.
	opFail, err := s.AcceptForHarnessSwitch(domain.Submission{
		OperationID: "op-fail", WorkspaceID: w.ID, SessionID: sid, HarnessID: "claude", Text: "fix it", Config: cfgB,
	}, "claude", "Codex", "Claude Code", launch)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.RejectUnhandedInput(opFail.ID, "claude binary missing"); err != nil {
		t.Fatal(err)
	}
	afterFail, err := s.Session(sid, 0, 50)
	if err != nil {
		t.Fatal(err)
	}
	if afterFail.Session.HarnessID != "codex" || afterFail.Session.ThreadID != "thr-codex-1" || afterFail.Session.Config != cfgA {
		t.Fatalf("rollback failed: got session %+v", afterFail.Session)
	}
	if _, exists, err := s.SessionHarnessBinding(sid, "codex"); err != nil || exists {
		t.Fatalf("rollback should remove newly created codex binding, exists=%v err=%v", exists, err)
	}

	// Now perform real switch codex -> claude (first time => full handoff).
	if _, err := s.Apply(sid, domain.Event{Type: "session", Session: &domain.Session{
		ID: sid, WorkspaceID: w.ID, HarnessID: "codex", ThreadID: "thr-codex-1", Status: domain.ExecutionCompleted, Config: cfgA, Context: launch,
	}}); err != nil {
		t.Fatal(err)
	}
	op2, err := s.AcceptForHarnessSwitch(domain.Submission{
		OperationID: "op-2", WorkspaceID: w.ID, SessionID: sid, HarnessID: "claude", Text: "implement the fix", Config: cfgB,
	}, "claude", "Codex", "Claude Code", launch)
	if err != nil {
		t.Fatal(err)
	}
	plan2, ok, err := s.PendingHarnessSwitch(op2.ID)
	if err != nil || !ok {
		t.Fatalf("expected pending switch plan, ok=%v err=%v", ok, err)
	}
	if plan2.HandoffMode != domain.HandoffModeFull || plan2.MaxTurnOrder != 1 {
		t.Fatalf("unexpected plan2: %+v", plan2)
	}
	handoff2, err := s.ContextHandoff(sid, op2.ID, false, true)
	if err != nil {
		t.Fatal(err)
	}
	if handoff2.Mode != domain.HandoffModeFull || len(handoff2.Entries) != 2 || len(handoff2.ChangedFiles) != 1 || handoff2.LatestPlan == nil || !handoff2.HistoryTools {
		t.Fatalf("unexpected full handoff: %+v", handoff2)
	}
	formatted := handoff2.FormatText()
	if !strings.Contains(formatted, "auth/token.go") || !strings.Contains(formatted, "shioji_history_list") {
		t.Fatalf("unexpected formatted handoff:\n%s", formatted)
	}

	// Confirm claude created thread and completed turn 2.
	if err := s.BeginInputHandoff(op2.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Apply(sid, domain.Event{Type: "session", Session: &domain.Session{
		ID: sid, WorkspaceID: w.ID, HarnessID: "claude", ThreadID: "thr-claude-1", Status: domain.ExecutionRunning, Config: cfgB, Context: launch,
	}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Apply(sid, domain.Event{Type: "turn", Turn: &domain.Turn{ID: "turn-2", Status: domain.ExecutionCompleted}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Apply(sid, domain.Event{Type: "item.upsert", Item: &domain.Item{ID: "u2", TurnID: "turn-2", Kind: "user", Text: "implement the fix", Final: true}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Apply(sid, domain.Event{Type: "item.upsert", Item: &domain.Item{ID: "a2", TurnID: "turn-2", Kind: "assistant", Text: "Patched expiry validation and added unit tests.", Final: true}}); err != nil {
		t.Fatal(err)
	}
	if err := s.CompleteInput(op2.ID, domain.DeliveryOutcome(false, false), "", "turn-2"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Apply(sid, domain.Event{Type: "session", Session: &domain.Session{
		ID: sid, WorkspaceID: w.ID, HarnessID: "claude", ThreadID: "thr-claude-1", Status: domain.ExecutionCompleted, Config: cfgB, Context: launch,
	}}); err != nil {
		t.Fatal(err)
	}

	// Verify system notice was appended.
	detail2, err := s.Session(sid, 0, 50)
	if err != nil {
		t.Fatal(err)
	}
	foundNotice := false
	for _, it := range detail2.Items {
		if it.SystemNotice != nil && it.SystemNotice.Category == "harness_switch" {
			foundNotice = true
		}
	}
	if !foundNotice {
		t.Fatalf("expected harness_switch system notice in items: %+v", detail2.Items)
	}

	// Switch back claude -> codex: must reuse thr-codex-1 and produce DELTA handoff (only turn 2).
	op3, err := s.AcceptForHarnessSwitch(domain.Submission{
		OperationID: "op-3", WorkspaceID: w.ID, SessionID: sid, HarnessID: "codex", Text: "review the patch", Config: cfgA,
	}, "codex", "Claude Code", "Codex", launch)
	if err != nil {
		t.Fatal(err)
	}
	detail3, err := s.Session(sid, 0, 50)
	if err != nil {
		t.Fatal(err)
	}
	if detail3.Session.ThreadID != "thr-codex-1" {
		t.Fatalf("expected reused codex thread thr-codex-1, got %q", detail3.Session.ThreadID)
	}
	handoff3, err := s.ContextHandoff(sid, op3.ID, false, true)
	if err != nil {
		t.Fatal(err)
	}
	if handoff3.Mode != domain.HandoffModeDelta {
		t.Fatalf("expected delta handoff, got %+v", handoff3)
	}
	for _, e := range handoff3.Entries {
		if e.TurnOrder != 2 {
			t.Fatalf("delta handoff should only contain turn 2, got entry %+v", e)
		}
	}

	// Test HistoryReader scoping and search/read.
	reader := s.HistoryReader(sid, 2)
	turns, err := reader.ListTurns(domain.SessionHistoryListQuery{Limit: 10})
	if err != nil || len(turns) != 2 {
		t.Fatalf("expected 2 turns from HistoryReader, got %d err=%v", len(turns), err)
	}
	hits, err := reader.SearchHistory(domain.SessionHistorySearchQuery{Query: "expiry"})
	if err != nil || len(hits) < 2 {
		t.Fatalf("expected search hits for 'expiry', got %+v err=%v", hits, err)
	}
	turnDetail, err := reader.ReadTurn(domain.SessionHistoryReadQuery{TurnOrder: 1, IncludeToolOutput: true})
	if err != nil || turnDetail.TurnID != "turn-1" || len(turnDetail.Items) == 0 {
		t.Fatalf("unexpected ReadTurn(1): %+v err=%v", turnDetail, err)
	}
	if _, err := reader.ReadTurn(domain.SessionHistoryReadQuery{TurnOrder: 3}); err == nil {
		t.Fatal("expected error reading turn above maxTurnOrder")
	}
}
