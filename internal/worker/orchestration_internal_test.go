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

type orchHoldHarness struct{ memoryHarness }

func (a orchHoldHarness) Start(ctx context.Context, options harness.StartOptions) (harness.Runtime, error) {
	rt, err := a.memoryHarness.Start(ctx, options)
	if err != nil {
		return nil, err
	}
	return &orchHoldRuntime{memoryRuntime: rt.(*memoryRuntime)}, nil
}

type orchHoldRuntime struct{ *memoryRuntime }

func (r *orchHoldRuntime) Readiness() domain.Readiness {
	ready := r.memoryRuntime.Readiness()
	perms := []string{"read-only", "default"}
	ready.Permissions = perms
	for i := range ready.Harnesses {
		ready.Harnesses[i].Permissions = perms
	}
	return ready
}

func (r *orchHoldRuntime) Validate(c domain.RunConfig) error {
	if c.Model != r.adapter.id+"-model" || (c.Permission != "default" && c.Permission != "read-only") {
		return errors.New("unsupported hold configuration")
	}
	return nil
}

func TestWorkerOrchestrationInterimBackgroundWorkDoesNotSpamWakeupAndSyncsRunning(t *testing.T) {
	s, w := memoryWorker(t, orchHoldHarness{memoryHarness: memoryHarness{id: "hold", hold: true}})
	pol, err := s.store.OrchestrationPolicy()
	if err != nil {
		t.Fatalf("policy: %v", err)
	}
	pol.CoalesceQuietMS = 200
	pol.CoalesceMaxMS = 600
	if _, err := s.store.SaveOrchestrationPolicy(pol); err != nil {
		t.Fatalf("save policy: %v", err)
	}

	// Start parent turn (stays running because hold=true).
	parentOp, err := s.submit(domain.Submission{
		OperationID: "op-parent-busy",
		WorkspaceID: w.ID,
		HarnessID:   "hold",
		Text:        "review branch",
		Config:      domain.RunConfig{Model: "hold-model", Permission: "default"},
	})
	if err != nil {
		t.Fatalf("submit parent: %v", err)
	}
	awaitReceipt(t, s, parentOp.ID)
	parentID := parentOp.SessionID

	// Delegate a child session (also stays running).
	res, err := s.orchestrationDelegate(context.Background(), domain.OrchestrationDelegateInput{
		ClientOperationID: "op-del-bg",
		ParentSessionID:   parentID,
		Title:             "Gemini 独立审查",
		HarnessID:         "hold",
		Isolation:         domain.IsolationShared,
		Permission:        "read-only",
		Prompt:            "inspect changes",
	})
	if err != nil {
		t.Fatalf("delegate child: %v", err)
	}
	childID := res.Child.SessionID
	var childDetail domain.SessionDetail
	turnDeadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(turnDeadline) {
		childDetail, err = s.store.Session(childID, 0, 20)
		if err == nil && len(childDetail.Turns) > 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err != nil || len(childDetail.Turns) == 0 {
		t.Fatalf("load child session: %v turns=%d", err, len(childDetail.Turns))
	}
	childTurn1 := childDetail.Turns[0].ID

	// Child spawns a background subagent, then finishes its intermediate turn.
	if err := s.onEvent(domain.Event{
		SessionID: childID,
		Type:      "work.upsert",
		Work: &domain.WorkActivity{
			ID:        "bg-subagent-1",
			Kind:      "agent",
			TurnID:    childTurn1,
			OriginRef: childDetail.Session.ThreadID,
			Title:     "Audit 3.4",
			State:     "running",
		},
	}); err != nil {
		t.Fatalf("upsert child work: %v", err)
	}
	if err := s.onEvent(domain.Event{
		SessionID: childID,
		Type:      "turn",
		Turn:      &domain.Turn{ID: childTurn1, Status: domain.ExecutionCompleted},
	}); err != nil {
		t.Fatalf("complete intermediate child turn: %v", err)
	}

	// Wait past the coalescer window: parent must NOT receive any wakeup or spurious batch report.
	time.Sleep(350 * time.Millisecond)
	q, err := s.store.Queue(parentID)
	if err != nil {
		t.Fatalf("parent queue: %v", err)
	}
	if len(q.Items) != 0 {
		t.Fatalf("expected 0 queued parent wakeups during child background work, got %d: %+v", len(q.Items), q.Items)
	}
	parentDetail, err := s.store.Session(parentID, 0, 50)
	if err != nil {
		t.Fatalf("parent detail: %v", err)
	}
	for _, it := range parentDetail.Items {
		if it.Kind == "delegation_batch_report" {
			t.Fatalf("expected no delegation_batch_report for intermediate background-work turn, got %+v", it)
		}
	}
	ch, err := s.store.DelegatedChildBySession(s.store.DeviceID(), childID)
	if err != nil {
		t.Fatalf("load child projection: %v", err)
	}
	if ch.State != domain.DelegatedStateRunning || ch.Phase != "后台任务运行中" {
		t.Fatalf("expected child projection running/后台任务运行中, got state=%q phase=%q", ch.State, ch.Phase)
	}

	// Informational orch_report(kind="progress") appends a report card with State="interim"
	// but must NOT wake/enqueue the parent.
	if err := s.orchestrationReport(domain.OrchestrationReportInput{
		SessionID: childID,
		Kind:      "progress",
		Summary:   "已完成 3/4 模块审查",
	}); err != nil {
		t.Fatalf("progress report: %v", err)
	}
	time.Sleep(350 * time.Millisecond)
	q, _ = s.store.Queue(parentID)
	if len(q.Items) != 0 {
		t.Fatalf("expected progress report not to queue parent wakeup, got %+v", q.Items)
	}

	// Explicit orch_report(kind="blocked") DOES wake/enqueue the parent, and repeated
	// blocked reports coalesce into a SINGLE queued orch-wakeup item.
	for _, msg := range []string{"缺少权限配置", "仍需确认配置"} {
		if err := s.orchestrationReport(domain.OrchestrationReportInput{
			SessionID: childID,
			Kind:      "blocked",
			Summary:   msg,
		}); err != nil {
			t.Fatalf("blocked report: %v", err)
		}
		time.Sleep(350 * time.Millisecond)
	}
	q, _ = s.store.Queue(parentID)
	if len(q.Items) != 1 {
		t.Fatalf("expected repeated blocked wakeups to coalesce into 1 queued item, got %d: %+v", len(q.Items), q.Items)
	}
	if !strings.HasPrefix(q.Items[0].ID, "orch-wakeup-") || !strings.HasPrefix(q.Items[0].Input.OperationID, "orch-wakeup-") {
		t.Fatalf("expected coalesced orch-wakeup prefix preserved, got id=%q op=%q", q.Items[0].ID, q.Items[0].Input.OperationID)
	}
	if !strings.Contains(q.Items[0].Input.Text, "仍需确认配置") {
		t.Fatalf("expected latest blocked summary in coalesced wakeup, got %q", q.Items[0].Input.Text)
	}

	// Child is currently in DelegatedStateWaiting (after blocked report). Starting a new
	// running turn must sync the projected state back to DelegatedStateRunning.
	if err := s.onEvent(domain.Event{
		SessionID: childID,
		Type:      "turn",
		Turn:      &domain.Turn{ID: "turn-resumed", Status: domain.ExecutionRunning},
	}); err != nil {
		t.Fatalf("start resumed child turn: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		ch, err = s.store.DelegatedChildBySession(s.store.DeviceID(), childID)
		if err == nil && ch.State == domain.DelegatedStateRunning && ch.Phase == "执行中" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if ch.State != domain.DelegatedStateRunning || ch.Phase != "执行中" {
		t.Fatalf("expected child state synced back to running/执行中, got state=%q phase=%q", ch.State, ch.Phase)
	}
}
