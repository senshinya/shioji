package store

import (
	"errors"
	"testing"

	"shioji/internal/domain"
)

func TestDelegationSteerOnlyTargetsOriginatingTurnAndQueueHead(t *testing.T) {
	s, p := reviewParent(t)
	if _, err := s.Apply(p.ID, domain.Event{Type: "turn", Turn: &domain.Turn{ID: "now", Status: domain.ExecutionRunning}}); err != nil {
		t.Fatal(err)
	}
	check := func(want int) {
		t.Helper()
		ready, err := s.ReadyDelegationSteers()
		if err != nil || len(ready) != want || want == 1 && ready[0].TurnID != "now" {
			t.Fatal(ready, err)
		}
	}
	flush := func() {
		t.Helper()
		if _, err := s.FlushDelegationResults(p.ID); err != nil {
			t.Fatal(err)
		}
	}
	old := reviewResult(t, s, p, "earlier-child", "earlier", "old response")
	flush()
	check(0)
	if err := s.AcknowledgeDelegationResult(old); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Enqueue(domain.Submission{SessionID: p.ID, WorkspaceID: p.WorkspaceID, OperationID: "user", Text: "my input"}); err != nil {
		t.Fatal(err)
	}
	current := reviewResult(t, s, p, "current-child", "now", "current response")
	flush()
	check(0)
	q := reviewQueue(t, s, p, 2)
	if _, err := s.RemoveQueue(p.ID, "user", q.Revision); err != nil {
		t.Fatal(err)
	}
	check(1)
	if _, err := s.PauseQueue(p.ID, "paused"); err != nil {
		t.Fatal(err)
	}
	check(0)
	if err := s.AcknowledgeDelegationResult(current); err != nil {
		t.Fatal(err)
	}
	reviewQueue(t, s, p, 0)
}

func TestDelegationStopRevokesUnhandedSteerAndPreservesSibling(t *testing.T) {
	s, p := reviewParent(t)
	if _, err := s.Apply(p.ID, domain.Event{Type: "turn", Turn: &domain.Turn{ID: "review", Status: domain.ExecutionRunning}}); err != nil {
		t.Fatal(err)
	}
	a := reviewResult(t, s, p, "a", "review", "first")
	b := reviewResult(t, s, p, "b", "review", "second")
	if _, err := s.FlushDelegationResults(p.ID); err != nil {
		t.Fatal(err)
	}
	q := reviewQueue(t, s, p, 1)
	op, err := s.AcceptQueuedSteer(q.Items[0].Input, "review", q.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.SettleDelegationWatches(p.ID, []string{a.SessionID}, "cancelled"); err != nil {
		t.Fatal(err)
	}
	if err = s.BeginInputHandoff(op.ID); !errors.Is(err, ErrInputHandoffRevoked) {
		t.Fatalf("stopped result escaped to the adapter: %v", err)
	}
	q = reviewQueue(t, s, p, 1)
	if q.Paused || q.Items[0].State != "" || wakeResults(t, s, q.Items[0].Input) != "second" {
		t.Fatal(q)
	}
	if ready, err := s.ReadyDelegationSteers(); err != nil || len(ready) != 1 || ready[0].Input.OperationID == op.ID {
		t.Fatal("sibling should still be eligible for live delivery", ready, err)
	}
	if err = s.AcknowledgeDelegationResult(b); err != nil {
		t.Fatal(err)
	}
	reviewQueue(t, s, p, 0)
}

func reserveReviewSteer(t *testing.T, behindUser bool) (*Store, domain.Session, domain.DelegatedChild, domain.Operation) {
	t.Helper()
	s, p := reviewParent(t)
	if _, err := s.Apply(p.ID, domain.Event{Type: "turn", Turn: &domain.Turn{ID: "review", Status: domain.ExecutionRunning}}); err != nil {
		t.Fatal(err)
	}
	n := 1
	if behindUser {
		if _, err := s.Enqueue(domain.Submission{SessionID: p.ID, WorkspaceID: p.WorkspaceID, OperationID: "user", Text: "user message"}); err != nil {
			t.Fatal(err)
		}
		n++
	}
	a := reviewResult(t, s, p, "a", "review", "first")
	if _, err := s.FlushDelegationResults(p.ID); err != nil {
		t.Fatal(err)
	}
	q := reviewQueue(t, s, p, n)
	op, err := s.AcceptQueuedSteer(q.Items[n-1].Input, "review", q.Revision)
	if err != nil {
		t.Fatal(err)
	}
	return s, p, a, op
}

func TestDelegationSteerAcknowledgedDuringDispatch(t *testing.T) {
	for _, phase := range []string{"reserved", "handed"} {
		t.Run(phase, func(t *testing.T) {
			s, p, a, op := reserveReviewSteer(t, false)
			if phase == "handed" {
				if err := s.BeginInputHandoff(op.ID); err != nil {
					t.Fatal(err)
				}
			}
			if err := s.AcknowledgeDelegationResult(a); err != nil {
				t.Fatal(err)
			}
			if q := reviewQueue(t, s, p, 1); q.Items[0].State != domain.QueueItemDispatching || q.Items[0].Input.OperationID != op.ID {
				t.Fatal(q)
			}
			if err := s.CompleteInput(op.ID, domain.DeliveryOutcome(true, false), "turn ended", "review"); err != nil {
				t.Fatal(err)
			}
			reviewQueue(t, s, p, 0)
		})
	}
}

func TestDelegationSteerFallback(t *testing.T) {
	for _, reason := range []string{"runtime retired", "restart", "sibling before decline", "sibling after decline"} {
		t.Run(reason, func(t *testing.T) {
			s, p, _, op := reserveReviewSteer(t, false)
			sibling := func() {
				t.Helper()
				reviewResult(t, s, p, "b", "review", "second")
				if _, err := s.FlushDelegationResults(p.ID); err != nil {
					t.Fatal(err)
				}
			}
			want := "first"
			var err error
			switch reason {
			case "runtime retired":
				err = s.RejectUnhandedInput(op.ID, reason)
			case "restart":
				err = s.Recover()
			default:
				if err = s.BeginInputHandoff(op.ID); err != nil {
					t.Fatal(err)
				}
				if reason == "sibling before decline" {
					sibling()
				}
				err = s.CompleteInput(op.ID, domain.DeliveryOutcome(true, false), "turn ended", "review")
				if reason == "sibling after decline" {
					sibling()
				}
				want += "\nsecond"
			}
			if err != nil {
				t.Fatal(err)
			}
			if receipt, err := s.Operation(op.ID); err != nil || receipt.State != domain.OperationRejected {
				t.Fatal(receipt, err)
			}
			q := reviewQueue(t, s, p, 1)
			if q.Paused != (reason == "restart") || q.Items[0].Input.OperationID == op.ID || q.Items[0].State != domain.QueueItemWaiting || wakeResults(t, s, q.Items[0].Input) != want {
				t.Fatal(q)
			}
			if ready, err := s.ReadyDelegationSteers(); err != nil || len(ready) != 0 {
				t.Fatal("retried rejected Steer", ready, err)
			}
		})
	}
}

func TestDelegationSteerWithdrawalBeforeHandoff(t *testing.T) {
	for _, reason := range []string{"stop child", "archive session", "archive workspace"} {
		t.Run(reason, func(t *testing.T) {
			s, p, a, op := reserveReviewSteer(t, true)
			var err error
			switch reason {
			case "stop child":
				err = s.SettleDelegationWatches(p.ID, []string{a.SessionID}, "cancelled")
			case "archive session":
				current, e := s.SessionRecord(p.ID)
				if e != nil {
					t.Fatal(e)
				}
				_, err = s.SetSessionArchived(p.ID, current.Revision, true)
			case "archive workspace":
				w, e := s.Workspace(p.WorkspaceID)
				if e != nil {
					t.Fatal(e)
				}
				_, err = s.SetWorkspaceArchived(w.ID, w.Revision, true)
			}
			if err != nil {
				t.Fatal(err)
			}
			if err = s.BeginInputHandoff(op.ID); !errors.Is(err, ErrInputHandoffRevoked) {
				t.Fatalf("withdrawn Steer reached adapter: %v", err)
			}
			if q := reviewQueue(t, s, p, 1); q.Items[0].ID != "user" || q.Paused != (reason != "stop child") {
				t.Fatal(q)
			}
		})
	}
}

func TestDelegationSteerRestartWaitsForParentProof(t *testing.T) {
	for _, user := range []bool{false, true} {
		s, p, _, _ := reserveReviewSteer(t, user)
		if err := s.Recover(); err != nil {
			t.Fatal(err)
		}
		if err := s.GuardExecution(p.ID, "old"); err != nil {
			t.Fatal(err)
		}
		current, err := s.SessionRecord(p.ID)
		if err != nil || current.ExecutionGuard != "old" {
			t.Fatal(current.ExecutionGuard, err)
		}
		if ready, err := s.ReadyQueueSessions(); err != nil || len(ready) != 0 {
			t.Fatal(ready, err)
		}
		source := domain.RecoveryHistory{Available: true, State: domain.SourceIdle, StoppedGeneration: "old", Turns: []domain.Turn{{ID: "review", Status: domain.ExecutionCompleted}}}
		if _, err := s.ReconcileDisconnected(p.ID, current.Revision, source, true, ""); err != nil {
			t.Fatal(err)
		}
		q, err := s.Queue(p.ID)
		if err != nil || q.Paused != user {
			t.Fatalf("user=%v queue=%+v err=%v", user, q, err)
		}
		ready, err := s.ReadyQueueSessions()
		if err != nil || user && len(ready) != 0 || !user && (len(ready) != 1 || ready[0] != p.ID) {
			t.Fatal(ready, err)
		}
	}
}

func TestDelegationArchivePreservesHandedReceipt(t *testing.T) {
	s, p, _, op := reserveReviewSteer(t, false)
	if err := s.BeginInputHandoff(op.ID); err != nil {
		t.Fatal(err)
	}
	current, err := s.SessionRecord(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.SetSessionArchived(p.ID, current.Revision, true); err != nil {
		t.Fatal(err)
	}
	if receipt, err := s.Operation(op.ID); err != nil || receipt.State != domain.OperationDispatched {
		t.Fatal(receipt, err)
	}
	if err = s.CompleteInput(op.ID, domain.DeliveryOutcome(true, false), "declined", "review"); err != nil {
		t.Fatal(err)
	}
	if q := reviewQueue(t, s, p, 0); !q.Paused {
		t.Fatal(q)
	}
}
