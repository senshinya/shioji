package worker

import (
	"shioji/internal/domain"
	"shioji/internal/protocol"
	"testing"
)

func TestImportedConversationCapturesGitAtFirstAdmissionThenDetectsBranchChanges(t *testing.T) {
	s, w, dir := gitTestServer(t)
	p := domain.ConversationPreview{Candidate: domain.ConversationCandidate{SourceRef: "external", HarnessID: "memory", Title: "History", Directory: dir}, ResumeRef: "opaque-prefix", Turns: []domain.Turn{{ID: "source-turn", Status: "completed"}}, Items: []domain.Item{{ID: "source-input", TurnID: "source-turn", Kind: "user", Text: "original", Status: "sent", Final: true}, {ID: "source-reply", TurnID: "source-turn", Kind: "assistant", Text: "reply", Final: true}}}
	imported, err := s.store.ImportConversation(w, "memory", p, domain.RunConfig{Model: "model"})
	if err != nil {
		t.Fatal(err)
	}
	if imported.GitBranch != "" {
		t.Fatal("read-only import already accepted execution branch")
	}
	input := domain.Submission{OperationID: "first-continued-input", WorkspaceID: w.ID, SessionID: imported.ID, Text: "continue", Config: domain.RunConfig{Model: "model"}}
	launch, err := prepareGitForTest(s, input, imported.Context)
	if err != nil {
		t.Fatal("Git import cannot continue", err)
	}
	op, err := s.store.AcceptForHarness(input, "memory", launch)
	if err != nil {
		t.Fatal(err)
	}
	d, err := s.store.Session(op.SessionID, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	if d.Session.GitBranch != "main" || d.Session.GitHead == "" || d.Session.Context.Repository != dir || d.Session.Context.Branch != "main" {
		t.Fatal("first admission omitted durable Git baseline", d.Session)
	}
	gitTestRun(t, dir, "switch", "other")
	input.OperationID = "second-continued-input"
	if _, err = prepareGitForTest(s, input, d.Session.Context); err == nil {
		t.Fatal("import bypassed later branch-change protection")
	}
	current, _ := s.store.Session(imported.ID, 0, 100)
	if !current.Session.ContextChanged {
		t.Fatal("branch drift was not persisted")
	}
}

func TestPortableForkWithoutPinnedGitBaselinePinsOnFirstInput(t *testing.T) {
	s, w, dir := gitTestServer(t)
	bundle := protocol.SessionHandoffBundle{
		SourceDeviceID:      "remote-dev",
		SourceWorkspaceID:   "remote-ws",
		SourceWorkspaceName: "Remote",
		SourceSessionID:     "source-session",
		Session: domain.Session{
			ID:        "source-session",
			Title:     "Handoff",
			HarnessID: "memory",
			Config:    domain.RunConfig{Model: "model"},
		},
		Turns: []domain.Turn{{ID: "source-turn", Order: 1, Status: "completed"}},
		Items: []domain.Item{
			{ID: "source-input", TurnID: "source-turn", Order: 1, Kind: "user", Text: "original", Status: "sent", Final: true},
			{ID: "source-reply", TurnID: "source-turn", Order: 2, Kind: "assistant", Text: "reply", Final: true},
		},
	}
	forked, err := s.store.ImportSessionHandoff(w.ID, bundle, domain.LaunchContext{CWD: dir}, "memory", "Local")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := gitTestCall(s, "git.status", map[string]any{"workspaceId": w.ID, "sessionId": forked.ID}); err != nil {
		t.Fatal(err)
	}
	afterStatus, err := s.store.SessionRecord(forked.ID)
	if err != nil || afterStatus.ContextChanged {
		t.Fatalf("portable fork without pinned Git baseline should not be marked ContextChanged by git.status: %+v %v", afterStatus, err)
	}
	input := domain.Submission{OperationID: "first-fork-input", WorkspaceID: w.ID, SessionID: forked.ID, Text: "continue fork", Config: domain.RunConfig{Model: "model"}}
	launch, err := prepareGitForTest(s, input, afterStatus.Context)
	if err != nil {
		t.Fatalf("portable fork should pin current Git baseline on first input: %v", err)
	}
	accepted, err := s.store.AcceptForHarness(input, "memory", launch)
	if err != nil {
		t.Fatal(err)
	}
	d, err := s.store.Session(accepted.SessionID, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	if d.Session.ContextChanged || d.Session.GitBranch != "main" || d.Session.GitHead == "" || d.Session.Context.Repository != dir {
		t.Fatalf("unexpected Git baseline after first fork submission: %+v", d.Session)
	}
}
