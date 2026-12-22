package store

import (
	"encoding/json"
	"strings"
	"testing"

	"shioji/internal/domain"
)

func reviewParent(t *testing.T) (*Store, domain.Session) {
	t.Helper()
	s, _, p := openOrchestrationTestStore(t)
	if err := s.SetOperation("op-parent-1", "confirmed", ""); err != nil {
		t.Fatal(err)
	}
	p.Status = domain.ExecutionCompleted
	if _, err := s.Apply(p.ID, domain.Event{Type: "session", Session: &p}); err != nil {
		t.Fatal(err)
	}
	return s, p
}

func reviewResult(t *testing.T, s *Store, p domain.Session, id, turn, result string) domain.DelegatedChild {
	t.Helper()
	c, err := s.StartDelegation(domain.DelegatedChild{ID: id, SessionID: id, ParentSessionID: p.ID, ParentTurnID: turn, DeviceID: s.DeviceID(), Title: id, State: domain.DelegatedStateRunning})
	if err != nil {
		t.Fatal(err)
	}
	c.State, c.Latest = domain.DelegatedStateCompleted, result
	c, err = s.UpsertDelegatedChild(c)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func reviewQueue(t *testing.T, s *Store, p domain.Session, n int) domain.QueueState {
	t.Helper()
	q, err := s.Queue(p.ID)
	if err != nil || len(q.Items) != n {
		t.Fatalf("want %d queue entries, got %+v err=%v", n, q, err)
	}
	return q
}

func wakeResults(t *testing.T, s *Store, in domain.Submission) string {
	t.Helper()
	if in.Origin != domain.InputAutomation {
		t.Fatal("wrong wake origin", in.Origin)
	}
	var results []string
	for _, line := range strings.Split(in.Text, "\n") {
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var q domain.OrchestrationInspectQuery
		if json.Unmarshal([]byte(line), &q) != nil || q.ResultRef == "" || q.DeviceID == "" || q.ChildSessionID == "" {
			t.Fatal("bad result reference", line)
		}
		q.ParentSessionID = in.SessionID
		got, err := s.InspectDelegatedChild(q)
		if err != nil || len(got.Children) != 1 {
			t.Fatal(got, err)
		}
		results = append(results, got.Detail)
		q.ParentSessionID = "another parent"
		if _, err := s.InspectDelegatedChild(q); err == nil {
			t.Fatal("cross-parent read")
		}
		q.ParentSessionID = in.SessionID
		q.DeviceID = "another device"
		if _, err := s.InspectDelegatedChild(q); err == nil {
			t.Fatal("cross-device read")
		}
	}
	if len(results) == 0 {
		t.Fatal("missing wake references", in)
	}
	return strings.Join(results, "\n")
}

func TestDelegationRecoveryAndDispatch(t *testing.T) {
	s, p := reviewParent(t)
	a := reviewResult(t, s, p, "child-a", "round", "summary A")
	b := reviewResult(t, s, p, "child-b", "round", "summary B")
	if err := s.AcknowledgeDelegationResult(a); err != nil {
		t.Fatal(err)
	}
	// Reopen before the in-memory quiet timer fires.
	path := s.path
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err = s.Recover(); err != nil {
		t.Fatal(err)
	}
	q := reviewQueue(t, s, p, 1)
	if q.Paused || strings.Contains(q.Items[0].Input.Text, a.SessionID) || !strings.Contains(q.Items[0].Input.Text, b.SessionID) {
		t.Fatal(q)
	}
	if err = s.Recover(); err != nil {
		t.Fatal(err)
	}
	q2 := reviewQueue(t, s, p, 1)
	if q.Items[0].Input.OperationID != q2.Items[0].Input.OperationID {
		t.Fatal("recovery changed receipt")
	}
	op, err := s.AcceptQueued(q2.Items[0].Input, q2.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.AcknowledgeDelegationResult(b); err != nil {
		t.Fatal(err)
	}
	if reviewQueue(t, s, p, 1).Items[0].State != domain.QueueItemDispatching {
		t.Fatal("late ACK revoked reservation")
	}
	if err = s.CompleteInput(op.ID, domain.DeliveryOutcome(false, false), "", "turn-auto"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.FlushDelegationResults(p.ID); err != nil {
		t.Fatal(err)
	}
	reviewQueue(t, s, p, 0)
	d, err := s.Session(p.ID, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	it := d.Items[len(d.Items)-1]
	if !domain.ContinuationMarker(it) || it.SentAt != nil || it.TurnID != "turn-auto" || it.Status != "sent" {
		t.Fatalf("incorrect queued marker %+v", it)
	}
	var delivery string
	if err = s.db.QueryRow("SELECT json_extract(body,'$.delivery') FROM delegation_watches WHERE child_session_id=?", b.SessionID).Scan(&delivery); err != nil || delivery != "delivered" {
		t.Fatal(delivery, err)
	}
}

func TestDelegationRevisionAndScope(t *testing.T) {
	s, p := reviewParent(t)
	first := reviewResult(t, s, p, "child", "one", "stale result")
	if _, err := s.FlushDelegationResults(p.ID); err != nil {
		t.Fatal(err)
	}
	stale := reviewQueue(t, s, p, 1)
	second := reviewResult(t, s, p, "child", "two", "current result")
	if err := s.AcknowledgeDelegationResult(first); err != nil {
		t.Fatal(err)
	}
	if _, err := s.FlushDelegationResults(p.ID); err != nil {
		t.Fatal(err)
	}
	q := reviewQueue(t, s, p, 1)
	if wakeResults(t, s, stale.Items[0].Input) != "stale result" || wakeResults(t, s, q.Items[0].Input) != "current result" || strings.Contains(q.Items[0].Input.Text, "current result") {
		t.Fatal(q)
	}
	if _, err := s.AcceptQueued(stale.Items[0].Input, stale.Revision); err == nil {
		t.Fatal("stale dispatch accepted")
	}
	other := reviewResult(t, s, p, "other", "three", "separate")
	if _, err := s.FlushDelegationResults(p.ID); err != nil {
		t.Fatal(err)
	}
	q = reviewQueue(t, s, p, 2)
	if wakeResults(t, s, q.Items[0].Input) != "current result" || wakeResults(t, s, q.Items[1].Input) != "separate" {
		t.Fatal(q)
	}
	if err := s.AcknowledgeDelegationResult(second); err != nil {
		t.Fatal(err)
	}
	if err := s.SettleDelegationWatches(p.ID, []string{other.SessionID}, "cancelled"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.FlushDelegationResults(p.ID); err != nil {
		t.Fatal(err)
	}
	reviewQueue(t, s, p, 0)
}

func TestDelegationUnknownAndUserQueueStayPaused(t *testing.T) {
	for _, uncertain := range []bool{false, true} {
		s, p := reviewParent(t)
		child := reviewResult(t, s, p, "child", "one", "summary")
		if _, err := s.FlushDelegationResults(p.ID); err != nil {
			t.Fatal(err)
		}
		q := reviewQueue(t, s, p, 1)
		if uncertain {
			op, err := s.AcceptQueued(q.Items[0].Input, q.Revision)
			if err != nil {
				t.Fatal(err)
			}
			if err = s.BeginInputHandoff(op.ID); err != nil {
				t.Fatal(err)
			}
		} else if _, err := s.Enqueue(domain.Submission{OperationID: "user", Text: "mine", SessionID: p.ID, WorkspaceID: p.WorkspaceID}); err != nil {
			t.Fatal(err)
		}
		if err := s.Recover(); err != nil {
			t.Fatal(err)
		}
		if err := s.AcknowledgeDelegationResult(child); err != nil {
			t.Fatal(err)
		}
		q = reviewQueue(t, s, p, 1)
		if !q.Paused || uncertain && q.Items[0].State != domain.QueueItemUnknown || !uncertain && q.Items[0].ID != "user" {
			t.Fatal(q)
		}
	}
}

func TestDelegationLegacyHistoryIsReadOnly(t *testing.T) {
	s, p := reviewParent(t)
	id := "input:orch-wakeup-legacy"
	it := domain.Item{Kind: "user", ID: id, Text: "legacy", Order: 2, Status: "sent", Final: true}
	if _, err := s.db.Exec("INSERT INTO items(session_id,id,position,body) VALUES(?,?,?,?)", p.ID, id, 2, blob(it)); err != nil {
		t.Fatal(err)
	}
	h, err := s.Session(p.ID, 0, 10)
	if err != nil || len(h.Items) != 2 || !domain.ContinuationMarker(h.Items[1]) {
		t.Fatal(h.Items, err)
	}
	out, err := s.HistoryOutline(domain.HistoryQuery{SessionID: p.ID})
	if err != nil || len(out.Prompts) != 1 {
		t.Fatal(out, err)
	}
	original, err := load[domain.Item](s.db.QueryRow("SELECT body FROM items WHERE id=?", id))
	if err != nil || original.Kind != "user" {
		t.Fatal("history rewritten", err)
	}
}

func TestDelegationConcurrentACKAndDispatch(t *testing.T) {
	s, p := reviewParent(t)
	child := reviewResult(t, s, p, "review", "round", "final result")
	if _, err := s.FlushDelegationResults(p.ID); err != nil {
		t.Fatal(err)
	}
	q := reviewQueue(t, s, p, 1)
	start := make(chan struct{})
	ack, claim := make(chan error, 1), make(chan error, 1)
	go func() { <-start; ack <- s.AcknowledgeDelegationResult(child) }()
	go func() { <-start; _, err := s.AcceptQueued(q.Items[0].Input, q.Revision); claim <- err }()
	close(start)
	if err := <-ack; err != nil {
		t.Fatal(err)
	}
	claimErr := <-claim
	if _, err := s.FlushDelegationResults(p.ID); err != nil {
		t.Fatal(err)
	}
	if claimErr == nil {
		next := reviewQueue(t, s, p, 1)
		if next.Items[0].State != domain.QueueItemDispatching || next.Items[0].Input.OperationID != q.Items[0].Input.OperationID {
			t.Fatal(next)
		}
	} else {
		reviewQueue(t, s, p, 0)
		if !strings.Contains(claimErr.Error(), "queue changed") {
			t.Fatal(claimErr)
		}
	}
}

func TestDelegationQueueCapacityAndStop(t *testing.T) {
	s, p := reviewParent(t)
	for range 32 {
		if _, err := s.Enqueue(domain.Submission{SessionID: p.ID, WorkspaceID: p.WorkspaceID, OperationID: domain.NewID(), Text: "user"}); err != nil {
			t.Fatal(err)
		}
	}
	reviewResult(t, s, p, "review", "one", "result")
	if _, err := s.FlushDelegationResults(p.ID); err != nil {
		t.Fatal(err)
	}
	q := reviewQueue(t, s, p, 32)
	next, err := s.RemoveQueue(p.ID, q.Items[0].ID, q.Revision)
	if err != nil || len(next.Items) != 32 || !domain.IsOrchestrationWakeupQueueItem(next.Items[31]) || next.Items[0].ID != q.Items[1].ID {
		t.Fatalf("pending wake not appended, err=%v", err)
	}
	late, err := s.StartDelegation(domain.DelegatedChild{ID: "late", SessionID: "late", ParentSessionID: p.ID, ParentTurnID: "two", DeviceID: s.DeviceID(), State: domain.DelegatedStateRunning})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.PauseQueue(p.ID, "stopped"); err != nil {
		t.Fatal(err)
	}
	late.State = domain.DelegatedStateCompleted
	late.Latest = "late result"
	if _, err = s.UpsertDelegatedChild(late); err != nil {
		t.Fatal(err)
	}
	if _, err = s.FlushDelegationResults(p.ID); err != nil {
		t.Fatal(err)
	}
	if !reviewQueue(t, s, p, 31).Paused {
		t.Fatal("user queue resumed")
	}
}

func TestDelegationArchiveDoesNotReviveWake(t *testing.T) {
	s, p := reviewParent(t)
	reviewResult(t, s, p, "child", "one", "result")
	if _, err := s.FlushDelegationResults(p.ID); err != nil {
		t.Fatal(err)
	}
	reviewQueue(t, s, p, 1)
	parent, err := s.SessionRecord(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, archived := range []bool{true, false} {
		parent, err = s.SetSessionArchived(p.ID, parent.Revision, archived)
		if err != nil {
			t.Fatal(err)
		}
	}
	if _, err = s.FlushDelegationResults(p.ID); err != nil {
		t.Fatal(err)
	}
	reviewQueue(t, s, p, 0)
}

func TestInternalWakeNeverRetriesWithUserQueue(t *testing.T) {
	for _, scenario := range []string{"stop", "abandon", "reject", "legacy"} {
		t.Run(scenario, func(t *testing.T) {
			s, p := reviewParent(t)
			if scenario == "legacy" {
				if _, err := s.Enqueue(domain.Submission{OperationID: "orch-wakeup-legacy", SessionID: p.ID, WorkspaceID: p.WorkspaceID, Text: "old batch"}); err != nil {
					t.Fatal(err)
				}
			} else {
				reviewResult(t, s, p, "review", "turn", "internal")
				if _, err := s.FlushDelegationResults(p.ID); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := s.Enqueue(domain.Submission{OperationID: "mine", SessionID: p.ID, WorkspaceID: p.WorkspaceID, Text: "my message"}); err != nil {
				t.Fatal(err)
			}
			q := reviewQueue(t, s, p, 2)
			id := q.Items[0].Input.OperationID
			if scenario != "legacy" {
				if _, err := s.AcceptQueued(q.Items[0].Input, q.Revision); err != nil {
					t.Fatal(err)
				}
			}
			switch scenario {
			case "stop":
				if ids, err := s.CancelPreparedInputs(p.ID, id); err != nil || len(ids) != 1 {
					t.Fatal(ids, err)
				}
			case "abandon":
				if err := s.BeginInputHandoff(id); err != nil {
					t.Fatal(err)
				}
				if err := s.Recover(); err != nil {
					t.Fatal(err)
				}
				q = reviewQueue(t, s, p, 2)
				if _, err := s.ContinueQueue(p.ID, q.Revision); err == nil {
					t.Fatal("unknown released")
				}
				session, err := s.SessionRecord(p.ID)
				if err != nil {
					t.Fatal(err)
				}
				if _, err = s.Reconcile(p.ID, session.Revision, domain.RecoveryHistory{State: "idle"}, true); err != nil {
					t.Fatal(err)
				}
			case "reject":
				if err := s.RejectUnhandedInput(id, "failed"); err != nil {
					t.Fatal(err)
				}
			case "legacy":
				if err := s.Recover(); err != nil {
					t.Fatal(err)
				}
			}
			q, err := s.Queue(p.ID)
			if err != nil || !q.Paused {
				t.Fatal(q, err)
			}
			q, err = s.ContinueQueue(p.ID, q.Revision)
			if err != nil || len(q.Items) != 1 || q.Items[0].ID != "mine" || q.Items[0].Input.Text != "my message" || q.Paused {
				t.Fatalf("unexpected continued queue: %+v %v", q, err)
			}
			if err = s.Recover(); err != nil {
				t.Fatal(err)
			}
			reviewQueue(t, s, p, 1)
			if scenario != "legacy" {
				op, err := s.Operation(id)
				if err != nil || scenario == "abandon" && op.State != domain.OperationAbandoned {
					t.Fatal(op, err)
				}
				var delivery string
				if err = s.db.QueryRow("SELECT json_extract(body,'$.delivery') FROM delegation_watches WHERE child_session_id='review'").Scan(&delivery); err != nil || delivery != "disposed" {
					t.Fatal(delivery, err)
				}
			}
		})
	}
}

func delegatedInput(t *testing.T, s *Store, p domain.Session) domain.Operation {
	t.Helper()
	sub := domain.Submission{OperationID: "child-in", WorkspaceID: p.WorkspaceID, HarnessID: p.HarnessID, Text: "review", Config: p.Config, Lineage: &domain.SessionLineage{ParentSessionID: p.ID, RootSessionID: p.ID, Depth: 1}}
	op, err := s.AcceptDelegated(sub, p.HarnessID, p.Context, domain.DelegatedChild{ID: "link", ParentSessionID: p.ID, ParentTurnID: "parent-turn", DeviceID: s.DeviceID(), State: domain.DelegatedStateRunning})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.BeginInputHandoff(op.ID); err != nil {
		t.Fatal(err)
	}
	return op
}

func TestDelegationReceiptAndTerminalOrdering(t *testing.T) {
	for _, order := range []string{"receipt-first", "terminal-first", "recover-receipt", "recover-turn"} {
		t.Run(order, func(t *testing.T) {
			s, p := reviewParent(t)
			op := delegatedInput(t, s, p)
			turn := domain.Turn{ID: "real-turn", Status: domain.ExecutionCompleted}
			receipt := func() {
				if err := s.CompleteInput(op.ID, domain.DeliveryOutcome(false, false), "", turn.ID); err != nil {
					t.Fatal(err)
				}
			}
			finish := func() {
				if _, err := s.Apply(op.SessionID, domain.Event{Type: "turn", Turn: &turn}); err != nil {
					t.Fatal(err)
				}
			}
			item := domain.Item{ID: "reply", TurnID: turn.ID, Kind: "assistant", Text: "only this answer", Final: true}
			if _, err := s.Apply(op.SessionID, domain.Event{Type: "item.upsert", Item: &item}); err != nil {
				t.Fatal(err)
			}
			switch order {
			case "receipt-first":
				receipt()
				finish()
			case "terminal-first":
				finish()
				receipt()
			case "recover-receipt", "recover-turn":
				if order == "recover-receipt" {
					finish()
				} else {
					receipt()
					if _, err := s.Apply(op.SessionID, domain.Event{Type: "turn", Turn: &domain.Turn{ID: turn.ID, Status: domain.ExecutionRunning}}); err != nil {
						t.Fatal(err)
					}
				}
				if err := s.Recover(); err != nil {
					t.Fatal(err)
				}
				reviewQueue(t, s, p, 0)
				sess, err := s.SessionRecord(op.SessionID)
				if err != nil {
					t.Fatal(err)
				}
				_, err = s.Reconcile(op.SessionID, sess.Revision, domain.RecoveryHistory{State: "idle", Available: true, Turns: []domain.Turn{turn}, Inputs: map[string]string{"input:" + op.ID: turn.ID}, Items: []domain.Item{item}}, false)
				if err != nil {
					t.Fatal(err)
				}
			}
			child, err := s.DelegatedChildBySession("", op.SessionID)
			if err != nil || child.State != domain.DelegatedStateCompleted || child.Latest != item.Text {
				t.Fatal("missing durable settlement", child, err)
			}
			finish() // terminal replay must not claim this result twice
			if err := s.Recover(); err != nil {
				t.Fatal(err)
			}
			q := reviewQueue(t, s, p, 1)
			if q.Paused || wakeResults(t, s, q.Items[0].Input) != item.Text || strings.Contains(q.Items[0].Input.Text, item.Text) {
				t.Fatal(q)
			}
			if err := s.AcknowledgeDelegationResult(child); err != nil {
				t.Fatal(err)
			}
			reviewQueue(t, s, p, 0)
		})
	}
}

func TestDelegationTwoFollowupsBeforeFirstTurn(t *testing.T) {
	s, p := reviewParent(t)
	op := delegatedInput(t, s, p)
	for _, id := range []string{"second", "third"} {
		child, err := s.DelegatedChildBySession("", op.SessionID)
		if err != nil {
			t.Fatal(err)
		}
		child.State = domain.DelegatedStateWaiting
		_, err = s.EnqueueWithDelegation(domain.Submission{OperationID: id, SessionID: op.SessionID, WorkspaceID: p.WorkspaceID, Text: id}, &child)
		if err != nil {
			t.Fatal(err)
		}
	}
	for i, turn := range []string{"A", "B", "C"} {
		if i > 0 {
			q, err := s.Queue(op.SessionID)
			if err != nil || len(q.Items) == 0 {
				t.Fatal(q, err)
			}
			op, err = s.AcceptQueued(q.Items[0].Input, q.Revision)
			if err != nil {
				t.Fatal(err)
			}
		}
		if _, err := s.Apply(op.SessionID, domain.Event{Type: "item.upsert", Item: &domain.Item{ID: "reply-" + turn, TurnID: turn, Kind: "assistant", Text: "result-" + turn, Final: true}}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Apply(op.SessionID, domain.Event{Type: "turn", Turn: &domain.Turn{ID: turn, Status: domain.ExecutionCompleted}}); err != nil {
			t.Fatal(err)
		}
		if err := s.CompleteInput(op.ID, domain.DeliveryOutcome(false, false), "", turn); err != nil {
			t.Fatal(err)
		}
		if _, err := s.FlushDelegationResults(p.ID); err != nil {
			t.Fatal(err)
		}
		if i < 2 {
			reviewQueue(t, s, p, 0)
			got, err := s.InspectDelegatedChild(domain.OrchestrationInspectQuery{ParentSessionID: p.ID, ChildSessionID: op.SessionID})
			if err != nil || got.Detail != "" || len(got.Children) != 1 {
				t.Fatal("stale summary", got, err)
			}
		}
	}
	q := reviewQueue(t, s, p, 1)
	if wakeResults(t, s, q.Items[0].Input) != "result-C" {
		t.Fatal(q)
	}
}

func TestDelegationRejectedBeforeTurnDoesNotBlockSiblings(t *testing.T) {
	s, p := reviewParent(t)
	op := delegatedInput(t, s, p)
	reviewResult(t, s, p, "sibling", "parent-turn", "sibling result")
	if err := s.CompleteInput(op.ID, domain.DeliveryOutcome(true, false), "rejected", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.FlushDelegationResults(p.ID); err != nil {
		t.Fatal(err)
	}
	child, err := s.DelegatedChildBySession("", op.SessionID)
	if err != nil || child.State != domain.DelegatedStateFailed {
		t.Fatal(child, err)
	}
	q := reviewQueue(t, s, p, 1)
	if results := wakeResults(t, s, q.Items[0].Input); !strings.Contains(results, "sibling result") || !strings.Contains(results, "rejected") {
		t.Fatal(q)
	}
}

func TestDelegationSnapshotSurvivesLateOutputAndExpiresWithLink(t *testing.T) {
	s, p := reviewParent(t)
	op := delegatedInput(t, s, p)
	turn := domain.Turn{ID: "result-turn", Status: domain.ExecutionCompleted}
	answer := strings.Repeat("test ", 200) + "end of answer"
	item := domain.Item{ID: "item", TurnID: turn.ID, Kind: "assistant", Text: answer, Final: true}
	if _, err := s.Apply(op.SessionID, domain.Event{Type: "item.upsert", Item: &item}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Apply(op.SessionID, domain.Event{Type: "turn", Turn: &turn}); err != nil {
		t.Fatal(err)
	}
	if err := s.CompleteInput(op.ID, domain.DeliveryOutcome(false, false), "", turn.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.FlushDelegationResults(p.ID); err != nil {
		t.Fatal(err)
	}
	in := reviewQueue(t, s, p, 1).Items[0].Input
	item.ID, item.Text = "late", "replacement"
	if _, err := s.Apply(op.SessionID, domain.Event{Type: "item.upsert", Item: &item}); err != nil {
		t.Fatal(err)
	}
	if got := wakeResults(t, s, in); got != answer || strings.Contains(in.Text, "test ") {
		t.Fatal("late update changed snapshot or answer leaked into prompt")
	}
	var q domain.OrchestrationInspectQuery
	if err := json.Unmarshal([]byte(in.Text[strings.Index(in.Text, "{"):]), &q); err != nil {
		t.Fatal(err)
	}
	q.ParentSessionID = p.ID
	child, err := s.DelegatedChildBySession("", op.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.RemoveDelegatedChild(child.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = s.InspectDelegatedChild(q); err == nil {
		t.Fatal("removed result still accessible")
	}
}

func TestDeletingParentRemovesDelegationSnapshots(t *testing.T) {
	s, p := reviewParent(t)
	reviewResult(t, s, p, "child", "round", "private answer")
	if _, err := s.FlushDelegationResults(p.ID); err != nil {
		t.Fatal(err)
	}
	in := reviewQueue(t, s, p, 1).Items[0].Input
	if wakeResults(t, s, in) != "private answer" {
		t.Fatal("missing snapshot")
	}
	current, err := s.SessionRecord(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	archived, err := s.SetSessionArchived(p.ID, current.Revision, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.DeleteArchivedSession(p.ID, archived.Revision); err != nil {
		t.Fatal(err)
	}
	var count int
	if err = s.db.QueryRow("SELECT count(*) FROM delegation_results").Scan(&count); err != nil || count != 0 {
		t.Fatalf("%d snapshots after deletion: %v", count, err)
	}
}

func TestDelegationACKRefillsFullQueue(t *testing.T) {
	s, p := reviewParent(t)
	for range 31 {
		if _, err := s.Enqueue(domain.Submission{SessionID: p.ID, WorkspaceID: p.WorkspaceID, OperationID: domain.NewID(), Text: "user"}); err != nil {
			t.Fatal(err)
		}
	}
	a := reviewResult(t, s, p, "childA", "one", "A")
	reviewResult(t, s, p, "childB", "two", "B")
	if _, err := s.FlushDelegationResults(p.ID); err != nil {
		t.Fatal(err)
	}
	before := reviewQueue(t, s, p, 32)
	if wakeResults(t, s, before.Items[31].Input) != "A" {
		t.Fatal("A should occupy the last slot")
	}
	if err := s.AcknowledgeDelegationResult(a); err != nil {
		t.Fatal(err)
	}
	after, err := s.Queue(p.ID)
	if err != nil || len(after.Items) != 32 {
		t.Fatalf("ACK left %d items, expected immediate refill: %v", len(after.Items), err)
	}
	if wakeResults(t, s, after.Items[31].Input) != "B" || after.Items[31].ID == before.Items[31].ID {
		t.Fatal("B must have its own delivery")
	}
	for i := range 31 {
		if after.Items[i].ID != before.Items[i].ID {
			t.Fatal("reordered user input", i)
		}
	}
	if err := s.AcknowledgeDelegationResult(a); err != nil {
		t.Fatal(err)
	}
	if changed, err := s.FlushDelegationResults(p.ID); err != nil || changed {
		t.Fatal("duplicate delivery", err)
	}
	if reviewQueue(t, s, p, 32).Revision != after.Revision {
		t.Fatal("replayed ACK changed queue")
	}
}

func TestDelegationDetailPages(t *testing.T) {
	for _, answer := range []string{
		strings.Repeat("验", 4000) + "末尾结论",
		strings.Repeat("a", 65535) + "🌊\n\t中文 \"quote\" 结束",
	} {
		s, p := reviewParent(t)
		op := delegatedInput(t, s, p)
		turn := domain.Turn{ID: "result-turn", Status: domain.ExecutionCompleted}
		item := domain.Item{ID: "reply", TurnID: turn.ID, Kind: "assistant", Text: answer, Final: true}
		if _, err := s.Apply(op.SessionID, domain.Event{Type: "item.upsert", Item: &item}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Apply(op.SessionID, domain.Event{Type: "turn", Turn: &turn}); err != nil {
			t.Fatal(err)
		}
		if err := s.CompleteInput(op.ID, domain.DeliveryOutcome(false, false), "", turn.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := s.FlushDelegationResults(p.ID); err != nil {
			t.Fatal(err)
		}
		in := reviewQueue(t, s, p, 1).Items[0].Input
		var ref domain.OrchestrationInspectQuery
		if err := json.Unmarshal([]byte(in.Text[strings.Index(in.Text, "{"):]), &ref); err != nil {
			t.Fatal(err)
		}
		ref.ParentSessionID = p.ID
		first := 8190
		if len(answer) > 65536 {
			ref.MaxBytes = 100000
			first = 65535
		}
		direct := ref
		direct.ResultRef = ""
		for _, q := range []domain.OrchestrationInspectQuery{direct, ref} {
			page, err := s.InspectDelegatedChild(q)
			if err != nil || page.NextCursor == "" || page.Detail != answer[:first] || page.RemainingBytes != len(answer)-first {
				t.Fatalf("snapshot=%t first=%d remaining=%d err=%v", q.ResultRef != "", len(page.Detail), page.RemainingBytes, err)
			}
			q.Cursor = page.NextCursor
			last, err := s.InspectDelegatedChild(q)
			if err != nil || last.NextCursor != "" || last.RemainingBytes != 0 || page.Detail+last.Detail != answer {
				t.Fatal("second page lost or duplicated content", err)
			}
			if q.ResultRef != "" {
				ref = q
			} else {
				direct = q
			}
		}
		item.ID, item.Text = "late", "replacement"
		if _, err := s.Apply(op.SessionID, domain.Event{Type: "item.upsert", Item: &item}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.InspectDelegatedChild(direct); err == nil {
			t.Fatal("stale live cursor accepted")
		}
		if page, err := s.InspectDelegatedChild(ref); err != nil || page.Detail != answer[first:] {
			t.Fatal("late update changed snapshot page", err)
		}
		ref.Cursor = direct.Cursor
		if _, err := s.InspectDelegatedChild(ref); err == nil {
			t.Fatal("cursor crossed result sources")
		}
	}
}

func TestInspectDetailPageRuneBoundaries(t *testing.T) {
	child := domain.DelegatedChild{ID: "a", Revision: 1}
	q := domain.OrchestrationInspectQuery{MaxBytes: 3}
	const text = "中🌊 "
	first, err := inspectDetailPage(q, child, text)
	if err != nil || first.Detail != "中" || first.RemainingBytes != 5 {
		t.Fatal(first, err)
	}
	q.Cursor = first.NextCursor
	if _, err = inspectDetailPage(q, child, text); err == nil {
		t.Fatal("limit cannot fit next rune")
	}
	q.MaxBytes = 4
	next, err := inspectDetailPage(q, child, text)
	if err != nil || next.Detail != "🌊" || next.RemainingBytes != 1 {
		t.Fatal(next, err)
	}
	q.Cursor = next.NextCursor
	last, err := inspectDetailPage(q, child, text)
	if err != nil || last.Detail != " " || last.NextCursor != "" {
		t.Fatal(last, err)
	}
	child.Revision++
	if _, err = inspectDetailPage(q, child, text); err == nil {
		t.Fatal("stale revision accepted")
	}
}

func TestDelegationRecoveryRetiresUnconfirmedRemoteMirror(t *testing.T) {
	s, p := reviewParent(t)
	remote, err := s.StartDelegation(domain.DelegatedChild{ID: "mirror", SessionID: "remote-sid", ParentSessionID: p.ID, ParentTurnID: "turn", DeviceID: "peer", Remote: true, State: domain.DelegatedStateStarting})
	if err != nil {
		t.Fatal(err)
	}
	reviewResult(t, s, p, "local", "turn", "local answer")
	if err = s.Recover(); err != nil {
		t.Fatal(err)
	}
	c, err := s.DelegatedChildBySession(remote.DeviceID, remote.SessionID)
	if err != nil || c.State != domain.DelegatedStateUnknown || c.LastConfirmedAt != nil {
		t.Fatal(c, err)
	}
	q := reviewQueue(t, s, p, 1)
	if got := wakeResults(t, s, q.Items[0].Input); got != "local answer" {
		t.Fatal(got)
	}
}
