package worker

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"shioji/internal/domain"
	"shioji/internal/harness"
)

func inspectWake(t *testing.T, s *Server, in domain.Submission) string {
	t.Helper()
	if in.Origin != domain.InputAutomation {
		t.Fatal("wake lost automation origin")
	}
	var results []string
	for _, line := range strings.Split(in.Text, "\n") {
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var q domain.OrchestrationInspectQuery
		if json.Unmarshal([]byte(line), &q) != nil || q.ResultRef == "" {
			t.Fatal(line)
		}
		q.ParentSessionID = in.SessionID
		got, err := s.orchestrationInspect(q)
		if err != nil || len(got.Children) != 1 {
			t.Fatal(got, err)
		}
		if got.Detail != "" && strings.Contains(in.Text, got.Detail) {
			t.Fatal("child output in wake-up prompt")
		}
		results = append(results, got.Detail)
	}
	if len(results) == 0 {
		t.Fatal("no result reference", in)
	}
	return strings.Join(results, "\n")
}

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
	if !strings.Contains(inspectWake(t, s, q.Items[0].Input), "仍需确认配置") {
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

func TestDelegationResultAcknowledgement(t *testing.T) {
	s, w := memoryWorker(t, orchHoldHarness{memoryHarness: memoryHarness{id: "hold", hold: true}})
	op, err := s.submit(domain.Submission{OperationID: "parent-review", WorkspaceID: w.ID, HarnessID: "hold", Text: "review", Config: domain.RunConfig{Model: "hold-model", Permission: "default"}})
	if err != nil {
		t.Fatal(err)
	}
	awaitReceipt(t, s, op.ID)
	parent := op.SessionID
	controller := workerOrchestrationController{s: s}
	delegate := func(name string) string {
		t.Helper()
		res, err := s.orchestrationDelegate(context.Background(), domain.OrchestrationDelegateInput{
			ClientOperationID: name, ParentSessionID: parent, Title: name, HarnessID: "hold",
			Isolation: domain.IsolationShared, Permission: "read-only", Prompt: "review",
		})
		if err != nil {
			t.Fatal(err)
		}
		awaitReceipt(t, s, name)
		return res.Child.SessionID
	}
	a, b := delegate("one"), delegate("two")
	inspect := func(id string) {
		t.Helper()
		if _, err := controller.Inspect(context.Background(), parent, domain.OrchestrationInspectQuery{ChildSessionID: id}); err != nil {
			t.Fatal(err)
		}
	}
	report := func(id, text string) {
		t.Helper()
		turn := s.store.ActiveOrLatestTurnID(id)
		if err := s.onEvent(domain.Event{SessionID: id, Type: "item.upsert", Item: &domain.Item{ID: "reply/" + id, Kind: "assistant", TurnID: turn, Text: text, Final: true}}); err != nil {
			t.Fatal(err)
		}
		if err := s.onEvent(domain.Event{SessionID: id, Type: "turn", Turn: &domain.Turn{ID: turn, Status: domain.ExecutionCompleted}}); err != nil {
			t.Fatal(err)
		}
	}
	flush := func() {
		s.orchCoalescer.flush(parent, 200, s.flushDelegationBatch)
	}
	queue := func(n int) domain.QueueState {
		t.Helper()
		q, err := s.store.Queue(parent)
		for deadline := time.Now().Add(time.Second); err == nil && len(q.Items) != n && time.Now().Before(deadline); {
			time.Sleep(time.Millisecond)
			q, err = s.store.Queue(parent)
		}
		if err != nil || len(q.Items) != n {
			t.Fatalf("expected %d queued items, got %+v: %v", n, q, err)
		}
		if n > 0 && (q.Items[0].ID != "user" || q.Items[0].Input.Text != "mine") {
			t.Fatal("changed user queue")
		}
		return q
	}
	if _, err := s.enqueue(domain.Submission{OperationID: "user", SessionID: parent, WorkspaceID: w.ID, HarnessID: "hold", Text: "mine", Config: domain.RunConfig{Model: "hold-model", Permission: "default"}}); err != nil {
		t.Fatal(err)
	}
	if err := s.orchestrationReport(domain.OrchestrationReportInput{SessionID: a, Kind: "completed", Summary: "not proof"}); err != nil {
		t.Fatal(err)
	}
	child, err := s.store.DelegatedChildBySession("", a)
	if err != nil || !child.Active() {
		t.Fatal("report settled a live child", child, err)
	}
	inspect(a) // Running.
	report(a, "FIRST")
	flush()
	queue(1)
	report(b, "SECOND")
	flush()
	inspect("") // Listing, and UI detail reads, must not consume.
	if _, err := s.orchestrationInspect(domain.OrchestrationInspectQuery{ParentSessionID: parent, ChildSessionID: a}); err != nil {
		t.Fatal(err)
	}
	before := queue(2)
	if text := inspectWake(t, s, before.Items[1].Input); !strings.Contains(text, "FIRST") || !strings.Contains(text, "SECOND") {
		t.Fatal(text)
	}
	query := domain.OrchestrationInspectQuery{ChildSessionID: a, Cursor: "invalid", MaxBytes: 3}
	if _, err := controller.Inspect(t.Context(), parent, query); err == nil || queue(2).Revision != before.Revision {
		t.Fatal("invalid cursor consumed the result")
	}
	query.Cursor = ""
	firstPage, err := controller.Inspect(t.Context(), parent, query)
	if err != nil || firstPage.Detail != "FIR" || firstPage.NextCursor == "" || firstPage.RemainingBytes != 2 {
		t.Fatal(firstPage, err)
	}
	partial := queue(2)
	if text := inspectWake(t, s, partial.Items[1].Input); !strings.Contains(text, "FIRST") || !strings.Contains(text, "SECOND") {
		t.Fatalf("incomplete read consumed wake: %s", text)
	}
	query.Cursor = firstPage.NextCursor
	lastPage, err := controller.Inspect(t.Context(), parent, query)
	if err != nil || lastPage.Detail != "ST" || lastPage.NextCursor != "" || lastPage.RemainingBytes != 0 {
		t.Fatal(lastPage, err)
	}
	partial = queue(2)
	if text := inspectWake(t, s, partial.Items[1].Input); strings.Contains(text, "FIRST") || !strings.Contains(text, "SECOND") {
		t.Fatal(text)
	}
	inspect(a)
	if queue(2).Revision != partial.Revision {
		t.Fatal("repeated ACK rewrote queue")
	}
	inspect(b)
	queue(1)
	c := delegate("three")
	report(c, "THIRD")
	inspect(c) // Before the quiet timer fires.
	flush()
	queue(1)
	empty := delegate("empty")
	report(empty, "")
	flush()
	queue(2)
	inspect(empty)
	queue(1)
	d := delegate("four")
	report(d, "FOURTH")
	flush()
	if text := inspectWake(t, s, queue(2).Items[1].Input); strings.Contains(text, "FIRST") || strings.Contains(text, "THIRD") || !strings.Contains(text, "FOURTH") {
		t.Fatal(text)
	}
	if _, err := s.orchestrationStop(context.Background(), domain.OrchestrationStopInput{ParentSessionID: parent, Cascade: true}); err != nil {
		t.Fatal(err)
	}
	queue(2) // Cascading cancels active work only. Keep the completed report.
	if _, err := s.orchestrationStop(t.Context(), domain.OrchestrationStopInput{ParentSessionID: parent, ChildSessionID: d}); err != nil {
		t.Fatal(err)
	}
	queue(1)
}

func TestDelegationQueuedFollowupIgnoresPreviousTurn(t *testing.T) {
	s, w := memoryWorker(t, orchHoldHarness{memoryHarness: memoryHarness{id: "hold", hold: true}})
	op, err := s.submit(domain.Submission{OperationID: "parent", WorkspaceID: w.ID, HarnessID: "hold", Text: "review", Config: domain.RunConfig{Model: "hold-model", Permission: "default"}})
	if err != nil {
		t.Fatal(err)
	}
	awaitReceipt(t, s, op.ID)
	parent := op.SessionID
	res, err := s.orchestrationDelegate(context.Background(), domain.OrchestrationDelegateInput{
		ClientOperationID: "initial", ParentSessionID: parent, Title: "reviewer", HarnessID: "hold",
		Isolation: domain.IsolationShared, Permission: "read-only", Prompt: "original",
	})
	if err != nil {
		t.Fatal(err)
	}
	awaitReceipt(t, s, "initial")
	child := res.Child.SessionID
	// A worker without live Steer queues the follow-up while the first
	// review keeps producing tools and no assistant message.
	sent, err := s.orchestrationSend(t.Context(), domain.OrchestrationSendInput{ParentSessionID: parent, ChildSessionID: child, ClientOperationID: "followup", Mode: "steer", Text: "re-check"})
	if err != nil || sent.Delivery != "queued" || sent.ReadStatus != "notSent" {
		t.Fatal(sent, err)
	}
	ctrl := s.orchestrationController()
	for _, item := range []domain.Item{
		{ID: "a", Kind: "tool", Name: "Read", Text: "private input", Status: "completed", Final: true},
		{ID: "b", Kind: "tool", Presentation: "command", Name: "private command", Status: "running"},
		{ID: "c", Kind: "reasoning", Text: "private reasoning", Status: "running"},
	} {
		item.TurnID = "turn/initial"
		if err := s.onEvent(domain.Event{SessionID: child, Type: "item.upsert", Item: &item}); err != nil {
			t.Fatal(err)
		}
	}
	activity := domain.OrchestrationInspectQuery{ChildSessionID: child, Activity: true}
	got, err := ctrl.Inspect(t.Context(), parent, activity)
	if err != nil || len(got.Children) != 1 || got.Children[0].State != domain.DelegatedStateRunning || got.Detail != "" {
		t.Fatal(got, err)
	}
	p := got.Progress
	if p == nil || p.TurnID != "turn/initial" || p.TurnStatus != "running" || p.QueuedCount != 1 || p.Followup == nil || *p.Followup != sent {
		t.Fatalf("execution and queue: %+v", p)
	}
	if p.ToolCount != 2 || p.RunningTools != 1 || p.LastActivityAt == nil ||
		len(p.RecentTools) != 2 || p.RecentTools[0].Name != "command" || p.RecentTools[1].Name != "Read" {
		t.Fatalf("progress: %+v", p)
	}
	if body, _ := json.Marshal(got); strings.Contains(string(body), "private ") {
		t.Fatalf("activity exposed content: %s", body)
	}
	if other, err := ctrl.Inspect(t.Context(), "another-parent", activity); err == nil && other.Progress != nil {
		t.Fatal(other)
	}
	list, err := ctrl.Inspect(t.Context(), parent, domain.OrchestrationInspectQuery{})
	if err != nil || len(list.Children) != 1 || list.Children[0].State != "running" {
		t.Fatal(list, err)
	}
	if _, err := ctrl.Inspect(t.Context(), parent, domain.OrchestrationInspectQuery{ChildSessionID: child, ResultRef: "x", Activity: true}); err == nil {
		t.Fatal("activity can't acknowledge a snapshot")
	}
	q, err := s.store.Queue(child)
	if err != nil || len(q.Items) != 1 {
		t.Fatal(q, err)
	}
	complete := func(id, text string) {
		t.Helper()
		turnID := "turn/" + id
		if err := s.onEvent(domain.Event{SessionID: child, Type: "item.upsert", Item: &domain.Item{ID: "reply/" + id, TurnID: turnID, Kind: "assistant", Text: text, Final: true}}); err != nil {
			t.Fatal(err)
		}
		if err := s.onEvent(domain.Event{SessionID: child, Type: "turn", Turn: &domain.Turn{ID: turnID, Status: domain.ExecutionCompleted}}); err != nil {
			t.Fatal(err)
		}
		s.orchCoalescer.flush(parent, 200, s.flushDelegationBatch)
	}
	if err = s.orchestrationReport(domain.OrchestrationReportInput{SessionID: child, Kind: "completed", Summary: "stale explicit report"}); err != nil {
		t.Fatal(err)
	}
	s.orchCoalescer.flush(parent, 200, s.flushDelegationBatch)
	if pq, err := s.store.Queue(parent); err != nil || len(pq.Items) != 0 {
		t.Fatal("old report consumed queued attempt", pq, err)
	}
	complete("initial", "old result")
	if pq, err := s.store.Queue(parent); err != nil || len(pq.Items) != 0 {
		t.Fatal("previous turn consumed follow-up", pq, err)
	}
	if q.Items[0].Input.Origin != domain.InputFollowup {
		t.Fatal("follow-up lost agent origin")
	}
	second := q.Items[0].Input.OperationID
	awaitReceipt(t, s, second)
	ref := domain.OrchestrationInspectQuery{MessageRef: second, ParentSessionID: child}
	if got, err := ctrl.Inspect(t.Context(), child, ref); err != nil || got.Detail != "re-check" {
		t.Fatalf("message lookup: %+v %v", got, err)
	}
	if _, err := ctrl.Inspect(t.Context(), parent, ref); err == nil {
		t.Fatal("reference escaped destination")
	}
	if _, err := ctrl.Inspect(t.Context(), child, domain.OrchestrationInspectQuery{MessageRef: "initial"}); err == nil {
		t.Fatal("initial instruction became a followup")
	}
	if detail, err := s.orchestrationInspect(domain.OrchestrationInspectQuery{ParentSessionID: parent, ChildSessionID: child}); err != nil || detail.Detail != "" {
		t.Fatalf("follow-up exposed old result: %+v err=%v", detail, err)
	}
	complete(second, "new result")
	got, err = ctrl.Inspect(t.Context(), parent, activity)
	if err != nil || got.Detail != "" || got.Progress == nil || got.Progress.ToolCount != 0 || got.Progress.QueuedCount != 0 || got.Progress.TurnID != "turn/"+second {
		t.Fatal(got, err)
	}
	pq, err := s.store.Queue(parent)
	if err != nil || len(pq.Items) != 1 || !strings.Contains(inspectWake(t, s, pq.Items[0].Input), "new result") || strings.Contains(inspectWake(t, s, pq.Items[0].Input), "old result") {
		t.Fatal(pq, err)
	}
}

// Three previously inspected results overlapped the same timer as four new
// reviews. Reading the second batch after it queued must not start a third turn.
func TestDelegationInspectedBatchesDoNotResumeParent(t *testing.T) {
	s, w := memoryWorker(t, orchHoldHarness{memoryHarness: memoryHarness{id: "hold", hold: true}})
	ctx := context.Background()
	agent := workerOrchestrationController{s: s}
	var parent string
	finish := func(sid, id string) {
		t.Helper()
		if err := s.onEvent(domain.Event{SessionID: sid, Type: "turn", Turn: &domain.Turn{ID: "turn/" + id, Status: domain.ExecutionCompleted}}); err != nil {
			t.Fatal(err)
		}
	}
	inspect := func(id string) {
		t.Helper()
		res, err := agent.Inspect(ctx, parent, domain.OrchestrationInspectQuery{ChildSessionID: id})
		if err != nil || len(res.Children) != 1 || res.Children[0].Active() || res.Detail == "" {
			t.Fatal(res, err)
		}
	}
	for _, round := range []struct {
		name  string
		names []string
	}{{"prior", []string{"old-a", "old-b", "old-c"}}, {"current", []string{"new-a", "new-b", "new-c", "new-d"}}} {
		op, err := s.submit(domain.Submission{OperationID: round.name, SessionID: parent, WorkspaceID: w.ID, HarnessID: "hold", Text: "review", Config: domain.RunConfig{Model: "hold-model", Permission: "default"}})
		if err != nil {
			t.Fatal(err)
		}
		parent = op.SessionID
		awaitReceipt(t, s, op.ID)
		var ids []string
		for _, name := range round.names {
			res, err := s.orchestrationDelegate(ctx, domain.OrchestrationDelegateInput{ClientOperationID: name, ParentSessionID: parent, Title: name, HarnessID: "hold", Isolation: domain.IsolationShared, Permission: "read-only", Prompt: "review"})
			if err != nil {
				t.Fatal(err)
			}
			id := res.Child.SessionID
			ids = append(ids, id)
			awaitReceipt(t, s, name)
			if err = s.onEvent(domain.Event{SessionID: id, Type: "item.upsert", Item: &domain.Item{ID: "reply", TurnID: "turn/" + name, Kind: "assistant", Text: "answer " + name, Final: true}}); err != nil {
				t.Fatal(err)
			}
			finish(id, name)
		}
		if round.name == "current" {
			s.orchCoalescer.flush(parent, 200, s.flushDelegationBatch)
			q, err := s.store.Queue(parent)
			if err != nil || len(q.Items) != 1 || strings.Contains(inspectWake(t, s, q.Items[0].Input), "old-") || strings.Count(inspectWake(t, s, q.Items[0].Input), "answer new-") != 4 {
				t.Fatal(q, err)
			}
		}
		for _, id := range ids {
			inspect(id)
		}
		q, err := s.store.Queue(parent)
		if err != nil || len(q.Items) != 0 {
			t.Fatal(q, err)
		}
		finish(parent, round.name)
	}
	s.orchCoalescer.flush(parent, 200, s.flushDelegationBatch)
	d, err := s.store.Session(parent, 0, 200)
	if err != nil || len(d.Turns) != 2 || len(d.Queue.Items) > 0 {
		t.Fatal(err, d.Turns, d.Queue)
	}
	counts := map[string]int{}
	for _, item := range d.Items {
		if item.DelegationReport == nil {
			continue
		}
		for _, ev := range item.DelegationReport.Events {
			if item.TurnID == "" || ev.ParentTurnID != item.TurnID {
				t.Fatal("mixed report", item)
			}
			counts[item.TurnID]++
		}
	}
	if counts["turn/prior"] != 3 || counts["turn/current"] != 4 {
		t.Fatal(counts)
	}
}
