package worker

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"shioji/internal/domain"
	"shioji/internal/harness"
)

type delegationSteerHarness struct {
	orchHoldHarness
	sent        chan domain.Submission
	receipt     chan error
	beforeClaim chan string
}

func (a delegationSteerHarness) Start(ctx context.Context, opts harness.StartOptions) (harness.Runtime, error) {
	rt, err := a.orchHoldHarness.Start(ctx, opts)
	if err != nil {
		return nil, err
	}
	r := &delegationSteerRuntime{rt.(*orchHoldRuntime), a}
	if a.beforeClaim != nil {
		return &delayedDelegationSteer{r}, nil
	}
	return r, nil
}

type delayedDelegationSteer struct{ *delegationSteerRuntime }

func (r *delayedDelegationSteer) SubmitWithHandoff(ctx context.Context, s domain.Session, op string, in harness.TurnInput, claim func() error) (string, error) {
	if err := claim(); err != nil {
		return "", err
	}
	return r.Submit(ctx, s, op, in)
}

func (r *delayedDelegationSteer) SteerWithHandoff(ctx context.Context, s domain.Session, turn, op string, in harness.TurnInput, claim func() error) error {
	defer close(r.h.sent)
	r.h.beforeClaim <- op
	select {
	case <-r.h.receipt:
	case <-ctx.Done():
		return ctx.Err()
	}
	if err := claim(); err != nil {
		return err
	}
	return r.Steer(ctx, s, turn, op, in)
}

type delegationSteerRuntime struct {
	*orchHoldRuntime
	h delegationSteerHarness
}

func (r *delegationSteerRuntime) Readiness() domain.Readiness {
	ready := r.orchHoldRuntime.Readiness()
	ready.Capabilities.Steer = true
	return ready
}

func (r *delegationSteerRuntime) Steer(ctx context.Context, s domain.Session, turn, op string, in harness.TurnInput) error {
	if turn != "turn/parent" && turn != "turn/child" {
		return errors.New("wrong parent turn")
	}
	select {
	case r.h.sent <- domain.Submission{SessionID: s.ID, OperationID: op, Text: in.Text, Origin: in.Origin}:
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case err := <-r.h.receipt:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func TestLiveDelegationDelivery(t *testing.T) {
	for _, tc := range []struct {
		name  string
		err   error
		state domain.OperationState
	}{
		{"accepted", nil, domain.OperationConfirmed},
		{"archive before handoff", nil, domain.OperationRejected},
		{"declined", &harness.DeliveryError{Message: "turn ending"}, domain.OperationRejected},
		{"read before decline", &harness.DeliveryError{Message: "turn ending"}, domain.OperationRejected},
		{"stopped", &harness.DeliveryError{Message: "stopped"}, domain.OperationRejected},
		{"uncertain", &harness.DeliveryError{Message: "lost receipt", Uncertain: true}, domain.OperationIndeterminate},
		{"unclassified", errors.New("lost pipe"), domain.OperationIndeterminate},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := delegationSteerHarness{orchHoldHarness: orchHoldHarness{memoryHarness{id: "hold", hold: true}}, sent: make(chan domain.Submission, 2), receipt: make(chan error, 1)}
			if tc.name == "archive before handoff" {
				a.beforeClaim = make(chan string, 1)
			}
			s, w := memoryWorker(t, a)
			parent, err := s.submit(domain.Submission{OperationID: "parent", WorkspaceID: w.ID, HarnessID: "hold", Text: "review", Config: domain.RunConfig{Model: "hold-model", Permission: "default"}})
			if err != nil {
				t.Fatal(err)
			}
			awaitReceipt(t, s, parent.ID)
			child, err := s.orchestrationDelegate(t.Context(), domain.OrchestrationDelegateInput{ClientOperationID: "child", ParentSessionID: parent.SessionID, Title: "reviewer", HarnessID: "hold", Isolation: domain.IsolationShared, Permission: "read-only", Prompt: "inspect"})
			if err != nil {
				t.Fatal(err)
			}
			awaitReceipt(t, s, "child")
			emit := func(e domain.Event) {
				t.Helper()
				if err := s.onEvent(e); err != nil {
					t.Fatal(err)
				}
			}
			emit(domain.Event{SessionID: child.Child.SessionID, Type: "item.upsert", Item: &domain.Item{ID: "result", TurnID: "turn/child", Kind: "assistant", Text: "the review", Final: true}})
			emit(domain.Event{SessionID: child.Child.SessionID, Type: "turn", Turn: &domain.Turn{ID: "turn/child", Status: domain.ExecutionCompleted}})
			s.orchCoalescer.flush(parent.SessionID, 200, s.flushDelegationBatch)
			if a.beforeClaim != nil {
				select {
				case id := <-a.beforeClaim:
					setArchiveState(t, s, parent.SessionID, true)
					if op := awaitReceipt(t, s, id); op.State != tc.state {
						t.Fatal(op)
					}
					close(a.receipt)
					select {
					case msg, sent := <-a.sent:
						if sent {
							t.Fatal("archived result sent", msg)
						}
					case <-time.After(2 * time.Second):
						t.Fatal("late handoff did not finish")
					}
				case <-time.After(2 * time.Second):
					t.Fatal("Steer did not enter handoff")
				}
				return
			}
			var steered domain.Submission
			select {
			case steered = <-a.sent:
			case <-time.After(2 * time.Second):
				t.Fatal("completion left waiting behind the active parent turn")
			}
			if steered.SessionID != parent.SessionID || inspectWake(t, s, steered) != "the review" {
				t.Fatal(steered)
			}
			if tc.name == "read before decline" {
				got, err := s.orchestrationController().Inspect(t.Context(), parent.SessionID, domain.OrchestrationInspectQuery{ChildSessionID: child.Child.SessionID, DeviceID: child.Child.DeviceID})
				if err != nil || got.Detail != "the review" {
					t.Fatal(got, err)
				}
			}
			if tc.name == "stopped" {
				if _, err := s.orchestrationStop(t.Context(), domain.OrchestrationStopInput{ParentSessionID: parent.SessionID, ChildSessionID: child.Child.SessionID}); err != nil {
					t.Fatal(err)
				}
			}
			a.receipt <- tc.err
			if op := awaitReceipt(t, s, steered.OperationID); op.State != tc.state {
				t.Fatal(op)
			}
			q, err := s.store.Queue(parent.SessionID)
			if err != nil {
				t.Fatal(err)
			}
			switch tc.name {
			case "accepted":
				d, err := s.store.Session(parent.SessionID, 0, 30)
				if err != nil || len(q.Items) != 0 || len(d.Turns) != 1 {
					t.Fatal(err, q, d.Turns)
				}
				for _, it := range d.Items {
					if it.ID == "input:"+steered.OperationID && it.TurnID == "turn/parent" && domain.ContinuationMarker(it) && it.Status == "sent" {
						return
					}
				}
				t.Fatal("missing in-turn delivery marker")
			case "declined":
				if q.Paused || len(q.Items) != 1 || q.Items[0].State != "" || q.Items[0].Input.OperationID == steered.OperationID || q.Items[0].Input.Text != steered.Text {
					t.Fatal(q)
				}
				emit(domain.Event{SessionID: parent.SessionID, Type: "turn", Turn: &domain.Turn{ID: "turn/parent", Status: domain.ExecutionCompleted}})
				if op := awaitReceipt(t, s, q.Items[0].Input.OperationID); op.State != "confirmed" || op.Kind != "submit" {
					t.Fatal(op)
				}
				if len(a.sent) != 0 {
					t.Fatal("retried Steer")
				}
			case "stopped", "read before decline":
				if len(q.Items) != 0 || q.Paused {
					t.Fatal(q)
				}
			default:
				if !q.Paused || len(q.Items) != 1 || q.Items[0].State != domain.QueueItemUnknown || q.Items[0].Input.OperationID != steered.OperationID {
					t.Fatal(q)
				}
			}
		})
	}
}

func TestTeamSkillInstructsReplacementCancellation(t *testing.T) {
	s := &Server{config: Config{Directory: t.TempDir()}}
	s.ensureBuiltInTeamSkills()
	prompt, _ := s.expandTeamSkills("review", []domain.SkillReference{{ID: "shioji:team:committee"}}, nil)
	if !strings.Contains(prompt, "orch_stop") || !strings.Contains(prompt, "childSessionId") {
		t.Fatal("missing targeted cancellation guidance")
	}
}

func TestChildFollowupDelivery(t *testing.T) {
	for _, tc := range []struct {
		name     string
		receipt  error
		delivery string
	}{
		{"accepted", nil, "steered"},
		{"late receipt", nil, "steering"},
		{"declined", &harness.DeliveryError{Message: "turn ending"}, "queued"},
		{"unknown", errors.New("lost connection"), "indeterminate"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := delegationSteerHarness{orchHoldHarness: orchHoldHarness{memoryHarness{id: "hold", hold: true}}, sent: make(chan domain.Submission, 2), receipt: make(chan error, 1)}
			s, w := memoryWorker(t, a)
			parent, err := s.submit(domain.Submission{OperationID: "parent", WorkspaceID: w.ID, HarnessID: "hold", Text: "review", Config: domain.RunConfig{Model: "hold-model", Permission: "default"}})
			if err != nil {
				t.Fatal(err)
			}
			awaitReceipt(t, s, parent.ID)
			ctrl := s.orchestrationController()
			delegated, err := ctrl.Delegate(t.Context(), parent.SessionID, domain.OrchestrationDelegateInput{ClientOperationID: "child", Title: "reviewer", HarnessID: "hold", Isolation: domain.IsolationShared, Permission: "read-only", Prompt: "inspect"})
			if err != nil {
				t.Fatal(err)
			}
			awaitReceipt(t, s, "child")
			child := delegated.Child.SessionID
			if tc.delivery != "steering" {
				a.receipt <- tc.receipt
			}
			in := domain.OrchestrationSendInput{ChildSessionID: child, Mode: "steer", Text: "check again", ClientOperationID: "check"}
			got, err := ctrl.Send(t.Context(), parent.SessionID, in)
			if err != nil || !got.OK || got.Delivery != tc.delivery || got.OperationID != "check" {
				t.Fatal(got, err)
			}
			replayed, err := ctrl.Send(t.Context(), parent.SessionID, in)
			if err != nil || replayed != got {
				t.Fatal("duplicate send", replayed, got, err)
			}
			conflict := in
			conflict.Text = "other"
			if _, err := ctrl.Send(t.Context(), parent.SessionID, conflict); err == nil {
				t.Fatal("different payload accepted with the same key")
			}
			var sent domain.Submission
			select {
			case sent = <-a.sent:
				if sent.SessionID != child || sent.Origin != domain.InputFollowup || sent.Text != in.Text {
					t.Fatal(sent)
				}
			default:
				t.Fatal("no live steer")
			}
			if tc.delivery == "steering" {
				if err := s.onEvent(domain.Event{SessionID: child, Type: "turn", Turn: &domain.Turn{ID: "turn/child", Status: domain.ExecutionCompleted}}); err != nil {
					t.Fatal(err)
				}
				a.receipt <- nil
				awaitReceipt(t, s, sent.OperationID)
				updated, err := ctrl.Inspect(t.Context(), parent.SessionID, domain.OrchestrationInspectQuery{ChildSessionID: child, Activity: true})
				if err != nil || updated.Progress == nil || updated.Progress.Followup == nil || updated.Progress.Followup.Delivery != "steered" || len(updated.Children) != 1 || updated.Children[0].State != "completed" {
					t.Fatal(updated, err)
				}
				return
			}
			q, err := s.store.Queue(child)
			if err != nil {
				t.Fatal(err)
			}
			if tc.delivery == "indeterminate" {
				if !q.Paused || len(q.Items) != 1 || q.Items[0].State != domain.QueueItemUnknown {
					t.Fatal(q)
				}
				return
			}
			if tc.delivery == "steered" && (got.TurnID != "turn/child" || got.ReadStatus != "unknown" || len(q.Items) != 0) {
				t.Fatal(got, q)
			}
			if tc.delivery == "queued" && (got.TurnID != "" || got.ReadStatus != "notSent" || len(q.Items) != 1 || q.Paused || q.Items[0].Input.OperationID == sent.OperationID) {
				t.Fatal(got, q)
			}
			finish := func(turn string) {
				t.Helper()
				if err := s.onEvent(domain.Event{SessionID: child, Type: "turn", Turn: &domain.Turn{ID: turn, Status: domain.ExecutionCompleted}}); err != nil {
					t.Fatal(err)
				}
			}
			finish("turn/child")
			if tc.delivery == "queued" {
				next := q.Items[0].Input.OperationID
				awaitReceipt(t, s, next)
				finish("turn/" + next)
			}
			c, err := s.store.DelegatedChildBySession("", child)
			if err != nil || c.State != domain.DelegatedStateCompleted {
				t.Fatal(c, err)
			}
		})
	}
}
