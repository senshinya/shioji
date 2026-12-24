package worker

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"shioji/internal/domain"
	"shioji/internal/harness"
)

type switchTestAdapter struct {
	id             string
	name           string
	acceptsHandoff bool

	mu               sync.Mutex
	failStart        bool
	failResume       bool
	historyInUse     bool
	threadSeq        int
	createdThreads   []string
	resumedThreads   []string
	receivedHandoffs []*domain.ContextHandoff
	historyReaders   []domain.HistoryReader
	closedCount      atomic.Int32
}

func (a *switchTestAdapter) Descriptor() domain.HarnessDescriptor {
	return domain.HarnessDescriptor{ID: a.id, Name: a.name}
}

func (a *switchTestAdapter) Start(ctx context.Context, opts harness.StartOptions) (harness.Runtime, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !opts.CatalogOnly {
		a.mu.Lock()
		fail := a.failStart
		if opts.HistoryReader != nil {
			a.historyReaders = append(a.historyReaders, opts.HistoryReader)
		}
		a.mu.Unlock()
		if fail {
			return nil, errors.New("simulated target runtime start failure")
		}
	}
	return &switchTestRuntime{adapter: a, options: opts, done: make(chan struct{})}, nil
}

type switchTestRuntime struct {
	adapter *switchTestAdapter
	options harness.StartOptions
	done    chan struct{}
	once    sync.Once
}

func (r *switchTestRuntime) Readiness() domain.Readiness {
	caps := domain.HarnessCapabilities{
		Interrupt:      true,
		Recovery:       true,
		Resume:         true,
		AcceptsHandoff: r.adapter.acceptsHandoff,
	}
	models := []domain.Model{{ID: r.adapter.id + "-model", Default: true}}
	perms := []string{"default"}
	return domain.Readiness{
		State:        domain.RuntimeReady,
		HarnessID:    r.adapter.id,
		Models:       models,
		Permissions:  perms,
		Capabilities: caps,
		Harnesses: []domain.HarnessInfo{{
			ID:           r.adapter.id,
			Name:         r.adapter.name,
			State:        domain.RuntimeReady,
			Models:       models,
			Permissions:  perms,
			Capabilities: caps,
		}},
	}
}

func (r *switchTestRuntime) Validate(c domain.RunConfig) error {
	if c.Model != r.adapter.id+"-model" || c.Permission != "default" {
		return fmt.Errorf("invalid config for %s: %+v", r.adapter.id, c)
	}
	return nil
}

func (r *switchTestRuntime) Create(_ context.Context, _ domain.Session) (string, error) {
	r.adapter.mu.Lock()
	defer r.adapter.mu.Unlock()
	r.adapter.threadSeq++
	id := fmt.Sprintf("thr-%s-%d", r.adapter.id, r.adapter.threadSeq)
	r.adapter.createdThreads = append(r.adapter.createdThreads, id)
	return id, nil
}

func (r *switchTestRuntime) Resume(_ context.Context, s domain.Session) error {
	r.adapter.mu.Lock()
	fail := r.adapter.failResume
	busy := r.adapter.historyInUse
	r.adapter.resumedThreads = append(r.adapter.resumedThreads, s.ThreadID)
	r.adapter.mu.Unlock()
	if busy {
		return &harness.DeliveryError{Message: "saved conversation in use", HistoryInUse: true}
	}
	if fail {
		return errors.New("saved thread pruned externally")
	}
	return nil
}

func (r *switchTestRuntime) Submit(_ context.Context, s domain.Session, op string, input harness.TurnInput) (string, error) {
	r.adapter.mu.Lock()
	if input.Handoff != nil {
		cp := *input.Handoff
		r.adapter.receivedHandoffs = append(r.adapter.receivedHandoffs, &cp)
	} else {
		r.adapter.receivedHandoffs = append(r.adapter.receivedHandoffs, nil)
	}
	r.adapter.mu.Unlock()

	turn := "turn-" + r.adapter.id + "-" + op
	if err := r.options.OnEvent(domain.Event{SessionID: s.ID, Type: "turn", Turn: &domain.Turn{ID: turn, Status: domain.ExecutionRunning}}); err != nil {
		return "", err
	}
	if err := r.options.OnEvent(domain.Event{SessionID: s.ID, Type: "item.upsert", Item: &domain.Item{
		ID: "reply-" + op, TurnID: turn, Kind: "assistant", Text: "reply from " + r.adapter.id + " for " + input.Text, Final: true,
	}}); err != nil {
		return "", err
	}
	if err := r.options.OnEvent(domain.Event{SessionID: s.ID, Type: "turn", Turn: &domain.Turn{ID: turn, Status: domain.ExecutionCompleted}}); err != nil {
		return "", err
	}
	return turn, nil
}

func (r *switchTestRuntime) Steer(context.Context, domain.Session, string, string, harness.TurnInput) error {
	return harness.Unsupported("steer")
}
func (r *switchTestRuntime) Respond(domain.Answer) error { return harness.Unsupported("answer") }
func (r *switchTestRuntime) Interrupt(context.Context, domain.Session, string) error {
	return nil
}
func (r *switchTestRuntime) Inspect(context.Context, domain.Session) (domain.RecoveryHistory, error) {
	return domain.RecoveryHistory{Available: true, State: domain.SourceIdle, Inputs: map[string]string{}}, nil
}
func (r *switchTestRuntime) Observes(domain.Session) bool { return !r.Stopped() }
func (r *switchTestRuntime) PrepareHistory(context.Context, domain.Session, harness.HistoryBoundary) (string, error) {
	return "", harness.Unsupported("history")
}
func (r *switchTestRuntime) ActivateHistory(context.Context, domain.Session, string, func() error) error {
	return harness.Unsupported("history")
}
func (r *switchTestRuntime) ExecutionReady() bool  { return !r.Stopped() }
func (r *switchTestRuntime) ManagedCoverage() bool { return false }
func (r *switchTestRuntime) Done() <-chan struct{} { return r.done }
func (r *switchTestRuntime) Stopped() bool {
	select {
	case <-r.done:
		return true
	default:
		return false
	}
}
func (r *switchTestRuntime) Close(context.Context) error {
	r.once.Do(func() {
		close(r.done)
		if !r.options.CatalogOnly {
			r.adapter.closedCount.Add(1)
		}
	})
	return nil
}

func waitSwitchSessionStatus(t *testing.T, s *Server, sid string, want domain.ExecutionState) domain.SessionDetail {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if detail, err := s.store.Session(sid, 0, 100); err == nil && detail.Session.Status == want {
			return detail
		}
		time.Sleep(15 * time.Millisecond)
	}
	detail, _ := s.store.Session(sid, 0, 100)
	t.Fatalf("timed out waiting for session %s status %q, got %q (error=%q)", sid, want, detail.Session.Status, detail.Session.Error)
	return detail
}

func TestWorkerMidSessionHarnessSwitchLifecycle(t *testing.T) {
	alpha := &switchTestAdapter{id: "alpha", name: "Alpha", acceptsHandoff: true}
	beta := &switchTestAdapter{id: "beta", name: "Beta", acceptsHandoff: true}
	gamma := &switchTestAdapter{id: "gamma", name: "Gamma", acceptsHandoff: false}

	srv, ws := memoryWorker(t, alpha, beta, gamma)

	// Turn 1 on Alpha
	op1, err := srv.submit(domain.Submission{
		OperationID: "op-1", WorkspaceID: ws.ID, HarnessID: "alpha", Text: "investigate token bug",
		Config: domain.RunConfig{Model: "alpha-model", Permission: "default"},
	})
	if err != nil {
		t.Fatal(err)
	}
	awaitReceipt(t, srv, op1.ID)
	sid := op1.SessionID
	d1 := waitSwitchSessionStatus(t, srv, sid, domain.ExecutionCompleted)
	if d1.Session.HarnessID != "alpha" || d1.Session.ThreadID != "thr-alpha-1" {
		t.Fatalf("unexpected after turn 1: %+v", d1.Session)
	}

	// Attempting to switch to Gamma (AcceptsHandoff=false) must fail cleanly without mutating session.
	if _, err := srv.submit(domain.Submission{
		OperationID: "op-gamma", WorkspaceID: ws.ID, SessionID: sid, HarnessID: "gamma", Text: "try gamma",
		Config: domain.RunConfig{Model: "gamma-model", Permission: "default"},
	}); err == nil {
		t.Fatal("expected error switching to harness without AcceptsHandoff")
	}

	// Turn 2: Switch Alpha -> Beta (first time => full handoff + HistoryReader attached)
	op2, err := srv.submit(domain.Submission{
		OperationID: "op-2", WorkspaceID: ws.ID, SessionID: sid, HarnessID: "beta", Text: "implement patch",
		Config: domain.RunConfig{Model: "beta-model", Permission: "default"},
	})
	if err != nil {
		t.Fatal(err)
	}
	awaitReceipt(t, srv, op2.ID)
	d2 := waitSwitchSessionStatus(t, srv, sid, domain.ExecutionCompleted)
	if d2.Session.HarnessID != "beta" || d2.Session.ThreadID != "thr-beta-1" {
		t.Fatalf("unexpected after switch to beta: %+v", d2.Session)
	}
	beta.mu.Lock()
	if len(beta.receivedHandoffs) != 1 || beta.receivedHandoffs[0] == nil || beta.receivedHandoffs[0].Mode != domain.HandoffModeFull {
		t.Fatalf("expected full handoff to beta, got %+v", beta.receivedHandoffs)
	}
	if len(beta.historyReaders) == 0 {
		t.Fatal("expected HistoryReader to be passed to beta runtime on switch")
	}
	reader := beta.historyReaders[0]
	beta.mu.Unlock()
	turns, err := reader.ListTurns(domain.SessionHistoryListQuery{Limit: 10})
	if err != nil || len(turns) < 1 || turns[0].HarnessID != "alpha" {
		t.Fatalf("expected HistoryReader to expose alpha turn 1, got %+v err=%v", turns, err)
	}
	noticeIdx, input2Idx := -1, -1
	for idx, it := range d2.Items {
		if it.ID == "switch:op-2" && it.SystemNotice != nil && it.SystemNotice.Category == "harness_switch" {
			noticeIdx = idx
		}
		if it.ID == "input:op-2" {
			input2Idx = idx
		}
	}
	if noticeIdx < 0 || input2Idx < 0 || noticeIdx >= input2Idx {
		t.Fatalf("expected harness_switch SystemNotice before input:op-2, got noticeIdx=%d input2Idx=%d", noticeIdx, input2Idx)
	}

	// Turn 3: Switch back Beta -> Alpha (reuses thr-alpha-1 + delta handoff)
	op3, err := srv.submit(domain.Submission{
		OperationID: "op-3", WorkspaceID: ws.ID, SessionID: sid, HarnessID: "alpha", Text: "review patch",
		Config: domain.RunConfig{Model: "alpha-model", Permission: "default"},
	})
	if err != nil {
		t.Fatal(err)
	}
	awaitReceipt(t, srv, op3.ID)
	d3 := waitSwitchSessionStatus(t, srv, sid, domain.ExecutionCompleted)
	if d3.Session.HarnessID != "alpha" || d3.Session.ThreadID != "thr-alpha-1" {
		t.Fatalf("expected resumed thr-alpha-1, got %+v", d3.Session)
	}
	alpha.mu.Lock()
	if len(alpha.resumedThreads) != 1 || alpha.resumedThreads[0] != "thr-alpha-1" {
		t.Fatalf("expected alpha Resume(thr-alpha-1), got %+v", alpha.resumedThreads)
	}
	if len(alpha.receivedHandoffs) != 2 || alpha.receivedHandoffs[1] == nil || alpha.receivedHandoffs[1].Mode != domain.HandoffModeDelta {
		t.Fatalf("expected delta handoff back to alpha, got %+v", alpha.receivedHandoffs)
	}
	alpha.mu.Unlock()

	// Contention does not invalidate a saved target or authorize a new one.
	beta.mu.Lock()
	beta.historyInUse = true
	beta.mu.Unlock()
	busy, err := srv.submit(domain.Submission{
		OperationID: "op-busy", WorkspaceID: ws.ID, SessionID: sid, HarnessID: "beta", Text: "held by another writer",
		Config: domain.RunConfig{Model: "beta-model", Permission: "default"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if receipt := awaitReceipt(t, srv, busy.ID); receipt.State != domain.OperationRejected || receipt.Error != "saved conversation in use" {
		t.Fatalf("expected original rejection without replacement: %+v", receipt)
	}
	previous := waitSwitchSessionStatus(t, srv, sid, domain.ExecutionFailed)
	if previous.Session.HarnessID != "alpha" || previous.Session.ThreadID != "thr-alpha-1" {
		t.Fatal("busy target replaced current binding")
	}

	// Turn 4: Switch Alpha -> Beta with simulated Resume failure -> must fall back to Create(thr-beta-2) + full handoff!
	beta.mu.Lock()
	beta.historyInUse = false
	beta.failResume = true
	beta.mu.Unlock()
	op4, err := srv.submit(domain.Submission{
		OperationID: "op-4", WorkspaceID: ws.ID, SessionID: sid, HarnessID: "beta", Text: "add docs",
		Config: domain.RunConfig{Model: "beta-model", Permission: "default"},
	})
	if err != nil {
		t.Fatal(err)
	}
	awaitReceipt(t, srv, op4.ID)
	d4 := waitSwitchSessionStatus(t, srv, sid, domain.ExecutionCompleted)
	if d4.Session.HarnessID != "beta" || d4.Session.ThreadID != "thr-beta-2" {
		t.Fatalf("expected fallback Create thr-beta-2, got %+v", d4.Session)
	}
	beta.mu.Lock()
	if len(beta.resumedThreads) != 2 || beta.resumedThreads[1] != "thr-beta-1" {
		t.Fatalf("contention discarded saved binding: %v", beta.resumedThreads)
	}
	if len(beta.receivedHandoffs) != 2 || beta.receivedHandoffs[1] == nil || beta.receivedHandoffs[1].Mode != domain.HandoffModeFull {
		t.Fatalf("expected fallback full handoff on resume failure, got %+v", beta.receivedHandoffs)
	}
	beta.mu.Unlock()

	// Turn 5: Switch Beta -> Alpha with simulated Start failure -> must roll back cleanly to Beta (thr-beta-2)!
	alpha.mu.Lock()
	alpha.failStart = true
	alpha.mu.Unlock()
	op5, err := srv.submit(domain.Submission{
		OperationID: "op-5", WorkspaceID: ws.ID, SessionID: sid, HarnessID: "alpha", Text: "should fail and rollback",
		Config: domain.RunConfig{Model: "alpha-model", Permission: "default"},
	})
	if err != nil {
		t.Fatal(err)
	}
	awaitReceipt(t, srv, op5.ID)
	d5 := waitSwitchSessionStatus(t, srv, sid, domain.ExecutionFailed)
	if d5.Session.HarnessID != "beta" || d5.Session.ThreadID != "thr-beta-2" {
		t.Fatalf("expected rollback to beta/thr-beta-2 after start failure, got %+v", d5.Session)
	}
}
