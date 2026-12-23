package store_test

import (
	"database/sql"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"shioji/internal/domain"
	"shioji/internal/store"
)

func TestHistoryRestartAtomicallyReplacesSuffixAndPreservesQueue(t *testing.T) {
	s := open(t)
	w := workspace(t, s)
	var sid string
	for i, text := range []string{"keep", "old question", "old tail"} {
		in := domain.Submission{OperationID: []string{"one", "two", "three"}[i], SessionID: sid, WorkspaceID: w.ID, Text: text}
		op, err := s.Accept(in)
		if err != nil {
			t.Fatal(err)
		}
		sid = op.SessionID
		id := []string{"t1", "t2", "t3"}[i]
		s.SetOperation(op.ID, "confirmed", "")
		s.Apply(sid, domain.Event{Type: "item.upsert", Item: &domain.Item{ID: "input:" + op.ID, TurnID: id, Kind: "user", Text: text, Status: "sent", Final: true}})
		s.Apply(sid, domain.Event{Type: "item.upsert", Item: &domain.Item{ID: "reply:" + id, TurnID: id, Kind: "assistant", Text: "reply " + text, Final: true}})
		s.Apply(sid, domain.Event{Type: "turn", Turn: &domain.Turn{ID: id, Status: "completed"}})
	}
	d, _ := s.Session(sid, 0, 100)
	d.Session.ThreadID = "old-thread"
	s.Apply(sid, domain.Event{Type: "session", Session: &d.Session})
	s.Apply(sid, domain.Event{Type: "item.upsert", Item: &domain.Item{ID: "late", TurnID: "t1", Kind: "tool", Text: "late output from first turn", Final: true}})
	s.Enqueue(domain.Submission{OperationID: "queued", SessionID: sid, WorkspaceID: w.ID, Text: "keep queued"})
	for _, turn := range []string{"t1", "t2"} {
		work := domain.WorkActivity{ID: "work-" + turn, Kind: "agent", TurnID: turn, Title: turn, State: "completed", CanContinue: true}
		if _, err := s.Apply(sid, domain.Event{Type: "work.upsert", Work: &work}); err != nil {
			t.Fatal(err)
		}
	}
	d, _ = s.Session(sid, 0, 100)
	in := domain.HistoryChange{OperationID: "restart", SessionID: sid, Revision: d.Session.Revision, ItemID: "input:two", Restart: true, RequestPromptSuggestion: true, Text: "new question", Config: d.Session.Config}
	op, err := s.PrepareHistory(in)
	if err != nil {
		t.Fatal(err)
	}
	if !op.Submission.RequestPromptSuggestion {
		t.Fatal("restart lost prediction preference")
	}
	if _, err = s.PrepareHistory(in); err != nil {
		t.Fatal("intent is not idempotent", err)
	}
	prefix, err := s.RestartContext(op)
	if err != nil || len(prefix.Entries) != 2 || prefix.Entries[0].Text != "keep" || prefix.Entries[1].Text != "reply keep" {
		t.Fatal("history edit leaked removed content", prefix, err)
	}
	if _, err = s.CommitReplacement(op.ID, "old-thread"); err == nil {
		t.Fatal("reused source thread")
	}
	if err = s.SetHistoryThread(op.ID, "new-thread"); err != nil {
		t.Fatal(err)
	}
	result, err := s.CommitHistory(op.ID)
	if err != nil {
		t.Fatal(err)
	}
	if result.Session.ID != sid || result.Session.ThreadID != "new-thread" {
		t.Fatal("restart changed session identity", result)
	}
	d, _ = s.Session(sid, 0, 100)
	if len(d.Works) != 1 || d.Works[0].TurnID != "t1" {
		t.Fatal("history reset retained removed work", d.Works)
	}
	if d.Works[0].CanContinue {
		t.Fatal("history replacement retained old source control")
	}
	if len(d.Items) != 4 || d.Items[0].Text != "keep" || d.Items[3].Text != "new question" || len(d.Turns) != 1 || !d.Queue.Paused || len(d.Queue.Items) != 1 {
		t.Fatal("suffix or queue incorrect", d)
	}
	cancelled, err := s.CancelHistory(op.ID, sid)
	if err != nil || cancelled.State != "complete" {
		t.Fatal("cancel changed accepted restart", cancelled, err)
	}
	again, err := s.CommitHistory(op.ID)
	if err != nil || again.Session.ThreadID != "new-thread" {
		t.Fatal("commit is not idempotent", again, err)
	}
	s.SetOperation("restart", "confirmed", "")
	d, _ = s.Session(sid, 0, 100)
	if len(d.Items) != 4 {
		t.Fatal("repeated commit duplicated input")
	}
}

func TestForkCopiesOnlySelectedPrefixAndKeepsSource(t *testing.T) {
	s := open(t)
	w := workspace(t, s)
	op, _ := s.Accept(domain.Submission{OperationID: "fork-source", WorkspaceID: w.ID, Text: "source"})
	s.SetOperation(op.ID, "confirmed", "")
	s.Apply(op.SessionID, domain.Event{Type: "item.upsert", Item: &domain.Item{ID: "input:" + op.ID, Kind: "user", Text: "source", TurnID: "t1", Status: "sent", Final: true}})
	s.Apply(op.SessionID, domain.Event{Type: "turn", Turn: &domain.Turn{ID: "t1", Status: "completed"}})
	d, _ := s.Session(op.SessionID, 0, 100)
	d.Session.ThreadID = "thread"
	s.Apply(op.SessionID, domain.Event{Type: "session", Session: &d.Session})
	child := domain.WorkActivity{ID: "child", Reference: "child-ref", OriginRef: "thread", Kind: "agent", TurnID: "t1", State: "completed", CanContinue: true}
	s.Apply(op.SessionID, domain.Event{Type: "work.upsert", Work: &child})
	if _, _, err := s.EnableAutoApproval(d.Session, "first"); err != nil {
		t.Fatal(err)
	}
	d, _ = s.Session(op.SessionID, 0, 100)
	in := domain.HistoryChange{OperationID: "fork", SessionID: op.SessionID, Revision: d.Session.Revision, TurnID: "t1"}
	fork, err := s.PrepareHistory(in)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.SetHistoryThread(fork.ID, "forked-thread"); err != nil {
		t.Fatal(err)
	}
	beforeCommit := time.Now()
	got, err := s.CommitHistory(fork.ID)
	if err != nil {
		t.Fatal(err)
	}
	copied, err := s.Session(got.Session.ID, 0, 100)
	if err != nil || copied.Session.ID == op.SessionID || len(copied.Items) != 1 || copied.Session.ForkedFrom != op.SessionID || len(copied.Queue.Items) > 0 {
		t.Fatal(copied, err)
	}
	if d.Session.AutoApprovalID == "" || copied.Session.AutoApprovalID != "" {
		t.Fatal("fork inherited automatic approval")
	}
	if len(copied.Works) != 1 || copied.Works[0].CanContinue {
		t.Fatal("fork inherited live child input capability", copied.Works)
	}
	stamp := copied.Session.ForkActivityAt
	if stamp == nil || stamp.Before(beforeCommit) || stamp.After(time.Now()) {
		t.Fatalf("fork activity must be dated by its commit: %v", stamp)
	}
	repeated, err := s.CommitHistory(fork.ID)
	if err != nil || repeated.Session.ForkActivityAt == nil || !repeated.Session.ForkActivityAt.Equal(*stamp) {
		t.Fatalf("retry changed fork activity: %v (%v)", repeated.Session.ForkActivityAt, err)
	}
	original, _ := s.Session(op.SessionID, 0, 100)
	if original.Session.ThreadID != "thread" || len(original.Items) != 1 {
		t.Fatal("fork changed original")
	}
	in.OperationID = "stale"
	in.Revision--
	if _, err = s.PrepareHistory(in); err == nil {
		t.Fatal("stale source accepted")
	}
	in.OperationID = "fork"
	in.Revision++
	in.TurnID = "other"
	if _, err = s.PrepareHistory(in); err == nil {
		t.Fatal("operation ID reused with another boundary")
	}
}

func TestUnconfirmedHistoryIntentFailsOnWorkerRestartWithoutChangingSource(t *testing.T) {
	s := open(t)
	w := workspace(t, s)
	op, _ := s.Accept(domain.Submission{OperationID: "source", WorkspaceID: w.ID, Text: "source"})
	s.SetOperation(op.ID, "confirmed", "")
	s.Apply(op.SessionID, domain.Event{Type: "item.upsert", Item: &domain.Item{ID: "input:source", TurnID: "t", Kind: "user", Text: "source", Status: "sent", Final: true}})
	s.Apply(op.SessionID, domain.Event{Type: "turn", Turn: &domain.Turn{ID: "t", Status: "completed"}})
	d, _ := s.Session(op.SessionID, 0, 100)
	d.Session.ThreadID = "original-thread"
	s.Apply(op.SessionID, domain.Event{Type: "session", Session: &d.Session})
	d, _ = s.Session(op.SessionID, 0, 100)
	in := domain.HistoryChange{OperationID: "unfinished-fork", SessionID: d.Session.ID, Revision: d.Session.Revision, TurnID: "t"}
	if _, err := s.PrepareHistory(in); err != nil {
		t.Fatal(err)
	}
	if err := s.Recover(); err != nil {
		t.Fatal(err)
	}
	intent, err := s.HistoryOperation(in.OperationID)
	if err != nil || intent.State != "failed" {
		t.Fatal("restart left intent permanently pending", intent, err)
	}
	after, _ := s.Session(d.Session.ID, 0, 100)
	if after.Session.ThreadID != d.Session.ThreadID || len(after.Items) != len(d.Items) {
		t.Fatal("intent recovery changed original")
	}
}

func TestExistingForkActivityIsRecoveredFromItsCopiedTurn(t *testing.T) {
	path := filepath.Join(t.TempDir(), "worker.sqlite")
	s, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	w := workspace(t, s)
	before, err := s.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })

	started := time.Date(2026, 12, 3, 11, 0, 0, 0, time.UTC)
	completed := started.Add(time.Minute)
	forked := started.Add(time.Hour)
	cases := []struct {
		id                 string
		start, end, stored *time.Time
		want               *time.Time
	}{
		{id: "completed", start: &started, end: &completed, want: &completed},
		{id: "started", start: &started, want: &started},
		{id: "undated"},
		{id: "modern", start: &started, end: &completed, stored: &forked, want: &forked},
	}
	for _, tc := range cases {
		session, err := json.Marshal(domain.Session{
			ID: tc.id, WorkspaceID: w.ID, ForkedFrom: "source", ForkedTurn: "boundary",
			ForkActivityAt: tc.stored,
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = db.Exec("INSERT INTO sessions VALUES(?,?)", tc.id, session); err != nil {
			t.Fatal(err)
		}
		turn, err := json.Marshal(domain.Turn{ID: "boundary", StartedAt: tc.start, CompletedAt: tc.end})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = db.Exec("INSERT INTO turns VALUES(?,?,?)", tc.id, "boundary", turn); err != nil {
			t.Fatal(err)
		}
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}

	s, err = store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	snapshot, err := s.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	stamps := make(map[string]*time.Time, len(snapshot.Sessions))
	for _, session := range snapshot.Sessions {
		stamps[session.ID] = session.ForkActivityAt
	}
	for _, tc := range cases {
		if got, ok := stamps[tc.id]; !ok || (got == nil) != (tc.want == nil) || (got != nil && !got.Equal(*tc.want)) {
			t.Errorf("fork %s activity = %v, want %v", tc.id, got, tc.want)
		}
	}
	events, err := s.Events(before.Sequence, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 {
		t.Fatalf("got %d resumed events, want two recovered forks", len(events))
	}
	wantEvents := map[string]time.Time{"completed": completed, "started": started}
	for _, e := range events {
		want, ok := wantEvents[e.SessionID]
		if !ok || e.Type != "session" || e.Session == nil || e.Session.ForkActivityAt == nil || !e.Session.ForkActivityAt.Equal(want) {
			t.Fatalf("unexpected resumed event for fork %q: %+v", e.SessionID, e)
		}
		delete(wantEvents, e.SessionID)
	}
}

func TestPortableForkHasIndependentHistoryBeforeFirstNativeSession(t *testing.T) {
	s := open(t)
	w := workspace(t, s)
	source, err := s.Accept(domain.Submission{OperationID: "portable-source", WorkspaceID: w.ID, Text: "question"})
	if err != nil {
		t.Fatal(err)
	}
	d, err := s.Session(source.SessionID, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	d.Session.ThreadID = "source-native"
	events := []domain.Event{
		{Type: "session", Session: &d.Session},
		{Type: "item.upsert", Item: &domain.Item{ID: "input:" + source.ID, TurnID: "first", Kind: "user", Text: "question", Status: "sent", Final: true}},
		{Type: "item.upsert", Item: &domain.Item{ID: "tool", TurnID: "first", Kind: "tool", Text: "tool output cannot be rerun", Final: true}},
		{Type: "item.upsert", Item: &domain.Item{ID: "reply", TurnID: "first", Kind: "assistant", Text: "answer", Final: true}},
		{Type: "turn", Turn: &domain.Turn{ID: "first", Status: "completed"}},
	}
	for _, event := range events {
		if _, err := s.Apply(source.SessionID, event); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.SetOperation(source.ID, "confirmed", ""); err != nil {
		t.Fatal(err)
	}
	d, _ = s.Session(source.SessionID, 0, 100)
	op, err := s.PrepareHistory(domain.HistoryChange{OperationID: "portable-fork", SessionID: source.SessionID, Revision: d.Session.Revision, TurnID: "first"})
	if err != nil {
		t.Fatal(err)
	}
	fork, err := s.CommitPortableFork(op.ID)
	if err != nil || fork.Session.ID == source.SessionID || fork.Session.ThreadID != "" || fork.Session.ForkActivityAt == nil {
		t.Fatalf("fork = %+v, %v", fork, err)
	}
	copied, _ := s.Session(fork.Session.ID, 0, 100)
	if len(copied.Items) != 3 || copied.Items[1].Kind != "tool" {
		t.Fatalf("display history = %+v", copied.Items)
	}
	if _, err := s.Enqueue(domain.Submission{OperationID: "queued-input", SessionID: fork.Session.ID, WorkspaceID: w.ID, Text: "queued context"}); err != nil {
		t.Fatal(err)
	}
	context, err := s.PortableForkContext(fork.Session.ID, "first-new-message")
	if err != nil || len(context.Entries) != 2 || context.Entries[0].Role != "user" || context.Entries[0].Text != "question" || context.Entries[1].Text != "answer" {
		t.Fatalf("fork model context = %+v, %v", context, err)
	}
	queue, err := s.Queue(fork.Session.ID)
	if err != nil {
		t.Fatal(err)
	}
	first, err := s.AcceptQueued(queue.Items[0].Input, queue.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetOperation(first.ID, "confirmed", ""); err != nil {
		t.Fatal(err)
	}
	context, err = s.PortableForkContext(fork.Session.ID, "later")
	if err != nil || len(context.Entries) != 0 {
		t.Fatalf("context was replayed on later input: %+v, %v", context, err)
	}
}

func TestSessionDetailReportsCompactedThroughAcrossHistoryPages(t *testing.T) {
	s := open(t)
	w := workspace(t, s)
	op1, err := s.Accept(domain.Submission{OperationID: "o1", WorkspaceID: w.ID, Text: "turn 1"})
	if err != nil {
		t.Fatal(err)
	}
	sid := op1.SessionID
	if err := s.SetOperation(op1.ID, "confirmed", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Apply(sid, domain.Event{Type: "item.upsert", Item: &domain.Item{ID: "input:" + op1.ID, TurnID: "t1", Kind: "user", Text: "turn 1", Status: "sent", Final: true}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Apply(sid, domain.Event{Type: "item.upsert", Item: &domain.Item{ID: "a1", TurnID: "t1", Kind: "assistant", Text: "r1", Final: true}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Apply(sid, domain.Event{Type: "turn", Turn: &domain.Turn{ID: "t1", Status: domain.ExecutionCompleted}}); err != nil {
		t.Fatal(err)
	}
	op2, err := s.Accept(domain.Submission{OperationID: "o2", WorkspaceID: w.ID, SessionID: sid, Text: "turn 2"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetOperation(op2.ID, "confirmed", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Apply(sid, domain.Event{Type: "item.upsert", Item: &domain.Item{ID: "input:" + op2.ID, TurnID: "t2", Kind: "user", Text: "turn 2", Status: "sent", Final: true}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Apply(sid, domain.Event{Type: "item.upsert", Item: &domain.Item{ID: "c2", TurnID: "t2", Kind: "activity", Presentation: "compaction", Status: "completed", Final: true}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Apply(sid, domain.Event{Type: "item.upsert", Item: &domain.Item{ID: "a2", TurnID: "t2", Kind: "assistant", Text: "r2", Final: true}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Apply(sid, domain.Event{Type: "turn", Turn: &domain.Turn{ID: "t2", Status: domain.ExecutionCompleted}}); err != nil {
		t.Fatal(err)
	}
	full, err := s.Session(sid, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	var t2Order int64
	for _, turn := range full.Turns {
		if turn.ID == "t2" {
			t2Order = turn.Order
		}
	}
	if full.CompactedThrough != t2Order || t2Order == 0 {
		t.Fatalf("full.CompactedThrough = %d, want %d", full.CompactedThrough, t2Order)
	}
	// Querying only the oldest item still reports the session-wide compaction order.
	older, err := s.SessionHistory(domain.HistoryQuery{SessionID: sid, Before: full.Items[len(full.Items)-2].Order, Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if older.CompactedThrough != t2Order {
		t.Fatalf("older page CompactedThrough = %d, want %d", older.CompactedThrough, t2Order)
	}
}
