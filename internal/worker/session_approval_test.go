package worker

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"shioji/internal/domain"
	"shioji/internal/harness"
	"shioji/internal/protocol"
)

type approvalRuntime struct {
	harness.Runtime
	answers chan domain.Answer
}

func (r *approvalRuntime) Respond(a domain.Answer) error {
	r.answers <- a
	if a.RequestID == "uncertain" {
		return &harness.DeliveryError{Uncertain: true, Message: "unknown"}
	}
	if a.RequestID == "failed" || a.RequestID == "failed-auto" {
		return errors.New("not written")
	}
	return nil
}

func TestAlwaysAllowSessionScopeAndRevocation(t *testing.T) {
	s, w := memoryWorker(t, memoryHarness{id: "alpha", hold: true})
	start := func(id string) domain.Session {
		t.Helper()
		op, err := s.submit(domain.Submission{OperationID: id, WorkspaceID: w.ID, Text: "start", Config: domain.RunConfig{Model: "alpha-model", Permission: "limited"}})
		if err != nil {
			t.Fatal(err)
		}
		awaitReceipt(t, s, id)
		session, err := s.store.SessionRecord(op.SessionID)
		if err != nil {
			t.Fatal(err)
		}
		return session
	}
	session, other := start("primary"), start("other")
	id := session.ID
	rt := &approvalRuntime{Runtime: s.currentRuntime(id), answers: make(chan domain.Answer, 16)}
	s.runtimeMu.Lock()
	s.runtimes[id] = rt
	s.runtimeMu.Unlock()
	open := func(sid, key, kind, once string) domain.PendingRequest {
		t.Helper()
		r := domain.PendingRequest{ID: key, SessionID: sid, TurnID: "turn/primary", Kind: kind, State: domain.RequestPending, Revision: 2,
			AllowOnce: once, Choices: []domain.RequestChoice{{ID: "deny", Restriction: true}, {ID: "once"}, {ID: "read"}}}
		if err := s.onHarnessEvent("alpha", sid, domain.Event{Type: "request.open", SessionID: sid, Request: &r}); err != nil {
			t.Fatal(err)
		}
		return r
	}
	reply := func(r domain.PendingRequest, decision string) error {
		return s.respondRequest(AnswerInput{SessionID: id, Answer: domain.Answer{RequestID: r.ID, Revision: r.Revision, Decision: decision}})
	}
	grant := func() string {
		t.Helper()
		got, err := s.store.SessionRecord(id)
		if err != nil || got.Config != session.Config {
			t.Fatalf("approval changed underlying permission mode: %+v %v", got, err)
		}
		return got.AutoApprovalID
	}
	want := func(key, decision string) domain.Answer {
		t.Helper()
		select {
		case a := <-rt.answers:
			if a.RequestID != key || a.Decision != decision || a.SuggestionID != "" || a.Revision != 2 {
				t.Fatalf("unexpected answer %+v, wanted %s %s", a, key, decision)
			}
			return a
		case <-time.After(3 * time.Second):
			t.Fatalf("missing answer %s", key)
			return domain.Answer{}
		}
	}
	checkPending := func(sid, key string) {
		t.Helper()
		for end := time.Now().Add(3 * time.Second); time.Now().Before(end); {
			d, err := s.store.Session(sid, 0, 50)
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range d.Requests {
				if r.ID == key && r.State == domain.RequestPending && !r.AutoApproving {
					return
				}
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatalf("%s did not stay visible", key)
	}
	r := open(id, "failed", "approval", "once")
	if err := reply(r, r.AlwaysAllowDecision()); err == nil || grant() != "" {
		t.Fatal("failed first reply enabled auto-approval")
	}
	want("failed", "once")
	r.State = domain.RequestInvalidated
	if err := s.onEvent(domain.Event{Type: "request.resolve", SessionID: id, Request: &r}); err != nil {
		t.Fatal(err)
	}
	r = open(id, "first", "approval", "once")
	stale := r
	stale.Revision--
	if err := reply(stale, stale.AlwaysAllowDecision()); err == nil || grant() != "" {
		t.Fatal("stale approval was accepted")
	}
	open(id, "parallel", "approval", "once")
	open(id, "question", "questions", "")
	if err := reply(r, r.AlwaysAllowDecision()); err != nil {
		t.Fatal(err)
	}
	want("first", "once")
	want("parallel", "once")
	token := grant()
	if token == "" {
		t.Fatal("missing session grant")
	}
	open(id, "different", "permissions", "turn")
	if a := want("different", "turn"); !slices.Equal(a.Answers["permissions"], []string{"once", "read"}) {
		t.Fatalf("expected all grantable permissions, got %+v", a)
	}
	open(id, "rule-only", "approval", "")
	open(other.ID, "independent", "approval", "once")
	checkPending(other.ID, "independent")
	checkPending(id, "question")
	checkPending(id, "rule-only")
	open(id, "failed-auto", "approval", "once")
	want("failed-auto", "once")
	checkPending(id, "failed-auto")
	open(id, "uncertain", "approval", "once")
	want("uncertain", "once")
	for end := time.Now().Add(3 * time.Second); ; {
		d, err := s.store.Session(id, 0, 50)
		if err != nil {
			t.Fatal(err)
		}
		if slices.ContainsFunc(d.Requests, func(r domain.PendingRequest) bool {
			return r.ID == "uncertain" && !r.AutoApproving && r.State == domain.RequestSubmitting && r.Notice != ""
		}) {
			break
		}
		if time.Now().After(end) {
			t.Fatal("uncertain reply was hidden or made retryable")
		}
		time.Sleep(5 * time.Millisecond)
	}
	revoke := func(token string) error {
		b, _ := json.Marshal(protocol.DisableAutoApprovalInput{SessionID: id, ThreadID: session.ThreadID, GrantID: token})
		_, err := s.handle("session.autoApproval.disable", b)
		return err
	}
	if err := revoke("obsolete"); err == nil || grant() != token {
		t.Fatal("stale menu revoked a grant")
	}
	if err := revoke(token); err != nil || grant() != "" {
		t.Fatal("could not restore prompts", err)
	}
	open(id, "after", "approval", "once")
	checkPending(id, "after")
	if len(rt.answers) != 0 {
		t.Fatal("unexpected automatic answer")
	}
}

type approvalStopRuntime struct {
	harness.Runtime
	actions chan string
	hold    chan struct{}
}

func (r *approvalStopRuntime) Respond(a domain.Answer) error {
	r.actions <- "reply:" + a.Decision
	if r.hold != nil {
		<-r.hold
	}
	return nil
}

func (r *approvalStopRuntime) Interrupt(_ context.Context, _ domain.Session, turn string) error {
	r.actions <- "interrupt:" + turn
	return nil
}

func (r *approvalStopRuntime) StopWork(_ context.Context, _ domain.Session, work string) error {
	r.actions <- "child:" + work
	return nil
}

func TestDenyAndStopTargetsOnlyRequestOwner(t *testing.T) {
	for _, tc := range []struct {
		name, decision, want string
		native, child        bool
	}{
		{"deny", "deny", "reply:deny", false, false},
		{"native", "stop", "reply:stop", true, false},
		{"interrupt", "stop", "interrupt:turn/primary", false, false},
		{"child", "stop", "child:child", false, true},
		{"native child", "stop", "reply:stop", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, w := memoryWorker(t, memoryHarness{id: "alpha", hold: true})
			op, err := s.submit(domain.Submission{OperationID: "primary", WorkspaceID: w.ID, Text: "start", Config: domain.RunConfig{Model: "alpha-model", Permission: "limited"}})
			if err != nil {
				t.Fatal(err)
			}
			awaitReceipt(t, s, op.ID)
			id := op.SessionID
			rt := &approvalStopRuntime{Runtime: s.currentRuntime(id), actions: make(chan string, 4)}
			s.runtimeMu.Lock()
			s.runtimes[id] = rt
			s.runtimeMu.Unlock()
			req := domain.PendingRequest{ID: "approval", SessionID: id, TurnID: "turn/primary", Revision: 2, Kind: "approval", State: domain.RequestPending, AllowOnce: "once", DenyAndStop: "stop", Choices: []domain.RequestChoice{{ID: "once"}, {ID: "deny", Restriction: true}}}
			if tc.native {
				req.Choices = append(req.Choices, domain.RequestChoice{ID: "stop"})
			}
			if tc.child {
				req.WorkID = "child"
				work := domain.WorkActivity{ID: req.WorkID, Kind: "agent", TurnID: req.TurnID, State: "running", CanStop: true}
				if _, err = s.store.Apply(id, domain.Event{Type: "work.upsert", Work: &work}); err != nil {
					t.Fatal(err)
				}
			}
			if _, err = s.store.Apply(id, domain.Event{Type: "request.open", Request: &req}); err != nil {
				t.Fatal(err)
			}
			reply := func(rev int64, decision string) error {
				return s.respondRequest(AnswerInput{SessionID: id, Answer: domain.Answer{RequestID: req.ID, Revision: rev, Decision: decision}})
			}
			if err := reply(1, "stop"); err == nil {
				t.Fatal("accepted stale stop")
			}
			if tc.decision == "deny" {
				rt.hold = make(chan struct{})
				finished := make(chan error, 1)
				go func() { finished <- reply(2, "deny") }()
				select {
				case got := <-rt.actions:
					if got != tc.want {
						t.Errorf("got %q, want %q", got, tc.want)
					}
				case <-time.After(2 * time.Second):
					close(rt.hold)
					t.Fatal("denial not delivered")
				}
				err := reply(2, "stop")
				close(rt.hold)
				if err == nil || <-finished != nil || len(rt.actions) != 0 {
					t.Fatal("stop raced an in-flight denial")
				}
				return
			}
			if err := reply(2, tc.decision); err != nil {
				t.Fatal(err)
			}
			select {
			case got := <-rt.actions:
				if got != tc.want {
					t.Fatalf("got %q, want %q", got, tc.want)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("decision not delivered")
			}
			if tc.decision == "stop" && reply(2, "once") == nil {
				t.Fatal("approval accepted after stop")
			}
			if len(rt.actions) != 0 {
				t.Fatal("more than one action delivered")
			}
			session, err := s.store.SessionRecord(id)
			if err != nil || session.AutoApprovalID != "" {
				t.Fatal("unexpected grant", err)
			}
		})
	}
}
