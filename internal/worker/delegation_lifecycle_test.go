package worker

import (
	"shioji/internal/domain"
	"shioji/internal/protocol"
	"strings"
	"testing"
	"time"
)

func lifecycleSetup(t *testing.T) (*Server, string) {
	t.Helper()
	s, w := memoryWorker(t, orchHoldHarness{memoryHarness{id: "hold", hold: true}})
	op, err := s.submit(domain.Submission{OperationID: "parent", WorkspaceID: w.ID, HarnessID: "hold", Text: "review", Config: domain.RunConfig{Model: "hold-model", Permission: "default"}})
	if err != nil {
		t.Fatal(err)
	}
	awaitReceipt(t, s, op.ID)
	return s, op.SessionID
}
func lifecycleIn(parent, id string) domain.OrchestrationDelegateInput {
	return domain.OrchestrationDelegateInput{ClientOperationID: id, ParentSessionID: parent, Title: id, HarnessID: "hold", Isolation: "shared", Permission: "read-only", Prompt: "inspect"}
}
func lifecycleChild(t *testing.T, s *Server, parent, id string) string {
	t.Helper()
	r, e := s.orchestrationDelegate(t.Context(), lifecycleIn(parent, id))
	if e != nil {
		t.Fatal(e)
	}
	if op := awaitReceipt(t, s, id); op.State != "confirmed" {
		t.Fatal(op)
	}
	return r.Child.SessionID
}
func lifecycleFinish(t *testing.T, s *Server, sid, id string, answers ...string) {
	t.Helper()
	for n, a := range answers {
		phase := "final_answer"
		if strings.HasPrefix(a, "note") {
			phase = "commentary"
		}
		if e := s.onEvent(domain.Event{Type: "item.upsert", SessionID: sid, Item: &domain.Item{ID: id + string(rune('a'+n)), TurnID: "turn/" + id, Kind: "assistant", Text: a, Phase: phase, Final: true}}); e != nil {
			t.Fatal(e)
		}
	}
	if e := s.onEvent(domain.Event{Type: "turn", SessionID: sid, Turn: &domain.Turn{ID: "turn/" + id, Status: "completed"}}); e != nil {
		t.Fatal(e)
	}
}
func TestDelegationLifecycleRemote(t *testing.T) {
	s, p := lifecycleSetup(t)
	pol, _ := s.store.OrchestrationPolicy()
	pol.Peers = []domain.OrchestrationPeerGrant{{DeviceID: "sim", Name: "sim", Address: "127.0.0.1:0", Transport: "ssh", Enabled: true, AllowedWorkspaces: []string{"sim-ws"}}}
	if _, e := s.store.SaveOrchestrationPolicy(pol); e != nil {
		t.Fatal(e)
	}
	devs, _ := s.orchestrationDevices()
	in := lifecycleIn(p, "remote")
	in.DeviceID = "sim"
	in.WorkspaceID = "sim-ws"
	r, e := s.orchestrationDelegate(t.Context(), in)
	if e == nil || devs[1].Reachable || r.Child.SessionID != "" {
		t.Fatal(r, e, devs)
	}
	local := lifecycleChild(t, s, p, "local")
	lifecycleFinish(t, s, local, "local", "done")
	s.orchCoalescer.flush(p, 200, s.flushDelegationBatch)
	q, _ := s.store.Queue(p)
	if len(q.Items) != 1 {
		t.Fatal(q)
	}
}
func TestDelegationLifecycleNested(t *testing.T) {
	s, p := lifecycleSetup(t)
	c := lifecycleChild(t, s, p, "child")
	g := lifecycleChild(t, s, c, "grandchild")
	lifecycleFinish(t, s, c, "child", "note:waiting for grandchild")
	s.orchCoalescer.flush(p, 200, s.flushDelegationBatch)
	gc, _ := s.store.SessionRecord(g)
	ch, _ := s.store.DelegatedChildBySession("", c)
	q, _ := s.store.Queue(p)
	if gc.Status != "running" || !ch.Active() || len(q.Items) != 0 {
		t.Fatal(ch, gc, q)
	}
	info, e := s.orchestrationInspect(domain.OrchestrationInspectQuery{ParentSessionID: p, ChildSessionID: c, Activity: true})
	if e != nil || info.Progress.WorkState != "waiting_for_children" {
		t.Fatal(info, e)
	}
	lifecycleFinish(t, s, g, "grandchild", "subreport")
	s.orchCoalescer.flush(c, 200, s.flushDelegationBatch)
	if _, e = s.orchestrationController().Inspect(t.Context(), c, domain.OrchestrationInspectQuery{ChildSessionID: g}); e != nil {
		t.Fatal(e)
	}
	if e = s.onEvent(domain.Event{SessionID: c, Type: "turn", Turn: &domain.Turn{ID: "turn/synthesis", Status: "running"}}); e != nil {
		t.Fatal(e)
	}
	lifecycleFinish(t, s, c, "synthesis", "final")
	s.orchCoalescer.flush(p, 200, s.flushDelegationBatch)
	q, _ = s.store.Queue(p)
	if len(q.Items) != 1 || inspectWake(t, s, q.Items[0].Input) != "final" {
		t.Fatal(q)
	}
}
func TestDelegationLifecycleRemove(t *testing.T) {
	s, p := lifecycleSetup(t)
	c := lifecycleChild(t, s, p, "child")
	_, e := s.orchestrationSend(t.Context(), domain.OrchestrationSendInput{ParentSessionID: p, ChildSessionID: c, ClientOperationID: "next", Mode: "queue", Text: "extra"})
	if e != nil {
		t.Fatal(e)
	}
	q, _ := s.store.Queue(c)
	if _, e = s.store.RemoveQueue(c, "next", q.Revision); e != nil {
		t.Fatal(e)
	}
	lifecycleFinish(t, s, c, "child", "reviewed")
	s.orchCoalescer.flush(p, 200, s.flushDelegationBatch)
	d, e := s.orchestrationInspect(domain.OrchestrationInspectQuery{ParentSessionID: p, ChildSessionID: c})
	if e != nil {
		t.Fatal(e)
	}
	w, _ := s.store.ActiveWatchesForParent(p)
	pq, _ := s.store.Queue(p)
	if d.Children[0].State != "completed" || d.Progress.QueuedCount != 0 || len(w) != 0 || len(pq.Items) != 1 || d.Detail != "reviewed" {
		t.Fatal(d, w, pq)
	}
}
func TestDelegationLifecycleFanout(t *testing.T) {
	s, p := lifecycleSetup(t)
	pol, _ := s.store.OrchestrationPolicy()
	pol.MaxFanout = 1
	if _, e := s.store.SaveOrchestrationPolicy(pol); e != nil {
		t.Fatal(e)
	}
	s.dispatchMu.Lock()
	done := make(chan error, 2)
	for _, id := range []string{"child1", "child2"} {
		go func() { _, e := s.orchestrationDelegate(t.Context(), lifecycleIn(p, id)); done <- e }()
	}
	time.Sleep(300 * time.Millisecond)
	s.dispatchMu.Unlock()
	a, b := <-done, <-done
	if (a == nil) == (b == nil) {
		t.Fatal(a, b)
	}
	cs, _ := s.store.DelegatedChildren(p)
	if len(cs) != 1 {
		t.Fatal(cs)
	}
	for _, c := range cs {
		awaitReceipt(t, s, c.Title)
	}
}
func TestDelegationLifecycleStop(t *testing.T) {
	s, p := lifecycleSetup(t)
	c := lifecycleChild(t, s, p, "child")
	r, e := s.orchestrationStop(t.Context(), domain.OrchestrationStopInput{ParentSessionID: p, ChildSessionID: c})
	d, _ := s.store.SessionRecord(c)
	ch, _ := s.store.DelegatedChildBySession("", c)
	if e != nil || len(r.Stopped) != 0 || len(r.CancelRequested) != 1 || !ch.CancelRequested || !d.Status.Active() {
		t.Fatal(e, r, ch, d)
	}
	if e = s.onEvent(domain.Event{SessionID: c, Type: "turn", Turn: &domain.Turn{ID: "turn/child", Status: domain.ExecutionInterrupted}}); e != nil {
		t.Fatal(e)
	}
	ch, _ = s.store.DelegatedChildBySession("", c)
	if ch.State != "stopped" || ch.CancelRequested {
		t.Fatal(ch)
	}
}
func TestDelegationLifecycleResult(t *testing.T) {
	s, p := lifecycleSetup(t)
	c := lifecycleChild(t, s, p, "child")
	lifecycleFinish(t, s, c, "child", "section A", "section B")
	s.orchCoalescer.flush(p, 200, s.flushDelegationBatch)
	q, _ := s.store.Queue(p)
	if len(q.Items) == 0 {
		t.Fatal("no parent wake")
	}
	if got := inspectWake(t, s, q.Items[0].Input); got != "section A\n\nsection B" {
		t.Fatal(got)
	}
}
func TestDelegationLifecycleBranch(t *testing.T) {
	s, w, dir := gitTestServer(t)
	p := gitTestSession(t, s, w, "main", "completed")
	gitTestRun(t, dir, "switch", "-c", "topic")
	gitTestRun(t, dir, "commit", "--allow-empty", "-m", "topic")
	gitTestRun(t, dir, "switch", "other")
	before := gitTestRun(t, dir, "rev-parse", "main")
	_, e := s.store.UpsertDelegatedChild(domain.DelegatedChild{ID: "test", DeviceID: s.store.DeviceID(), ParentSessionID: p, WorkspaceID: w.ID, SessionID: "fixture", State: "completed", Isolation: "worktree", Branch: "topic"})
	if e != nil {
		t.Fatal(e)
	}
	res, e := s.orchestrationWorktreeMerge(domain.OrchestrationWorktreeActionInput{ParentSessionID: p, ChildSessionID: "fixture", TargetBranch: "main"})
	if e == nil || before != gitTestRun(t, dir, "rev-parse", "main") || before != gitTestRun(t, dir, "rev-parse", "other") {
		t.Fatal(res, e)
	}
}
func TestDelegationLifecycleActivity(t *testing.T) {
	s, p := lifecycleSetup(t)
	c := lifecycleChild(t, s, p, "child")
	emit := func(e domain.Event) {
		t.Helper()
		e.SessionID = c
		if err := s.onEvent(e); err != nil {
			t.Fatal(err)
		}
	}
	inspect := func() domain.OrchestrationInspectResult {
		r, e := s.orchestrationInspect(domain.OrchestrationInspectQuery{ParentSessionID: p, ChildSessionID: c, Activity: true})
		if e != nil {
			t.Fatal(e)
		}
		return r
	}
	emit(domain.Event{Type: "item.upsert", Item: &domain.Item{ID: "answer", Kind: "assistant", Status: "running", TurnID: "turn/child"}})
	one := inspect()
	time.Sleep(30 * time.Millisecond)
	emit(domain.Event{Type: "item.delta", ItemID: "answer", Text: "working"})
	two := inspect()
	emit(domain.Event{Type: "request.open", Request: &domain.PendingRequest{ID: "request", SessionID: c, TurnID: "turn/child", State: "pending", Kind: "approval", Title: "Check"}})
	three := inspect()
	detail, e := s.store.Session(c, 0, 20)
	if e != nil {
		t.Fatal(e)
	}
	if !two.Progress.LastActivityAt.After(*one.Progress.LastActivityAt) || len(detail.Requests) != 1 || three.Children[0].PendingRequestCount != 1 || three.Progress.PendingApprovals != 1 || three.Progress.WorkState != "waiting_for_user" {
		t.Fatal(one, two, three)
	}
	parent, e := s.store.Queue(p)
	if e != nil || len(parent.Items) != 1 {
		t.Fatal(parent, e)
	}
	emit(domain.Event{Type: "request.resolve", Request: &domain.PendingRequest{ID: "request", SessionID: c, TurnID: "turn/child", State: domain.RequestResolved, Kind: "approval", Title: "Check"}})
	parent, e = s.store.Queue(p)
	if e != nil || len(parent.Items) != 0 || inspect().Children[0].PendingRequestCount != 0 {
		t.Fatal(parent, e)
	}
}
func TestDelegationLifecycleBackground(t *testing.T) {
	s, p := lifecycleSetup(t)
	c := lifecycleChild(t, s, p, "child")
	sess, _ := s.store.SessionRecord(c)
	work := func(state string) {
		if e := s.onEvent(domain.Event{SessionID: c, Type: "work.upsert", Work: &domain.WorkActivity{ID: "bg", TurnID: "turn/child", OriginRef: sess.ThreadID, Kind: "agent", State: state}}); e != nil {
			t.Fatal(e)
		}
	}
	work("running")
	lifecycleFinish(t, s, c, "child", "done")
	work("completed")
	s.orchCoalescer.flush(p, 200, s.flushDelegationBatch)
	w, _ := s.store.ActiveWatchesForParent(p)
	busy, _ := s.store.HasActiveWork(c)
	ch, _ := s.store.DelegatedChildBySession("", c)
	pq, _ := s.store.Queue(p)
	if busy || ch.State != "completed" || len(w) != 0 || len(pq.Items) != 1 {
		t.Fatal(ch, w, pq)
	}
}
func TestDelegationLifecycleLostWake(t *testing.T) {
	s, p := lifecycleSetup(t)
	c := lifecycleChild(t, s, p, "child")
	lifecycleFinish(t, s, c, "child", "answer A")
	s.orchCoalescer.flush(p, 200, s.flushDelegationBatch)
	q, _ := s.store.Queue(p)
	_, e := s.orchestrationSend(t.Context(), domain.OrchestrationSendInput{ParentSessionID: p, ChildSessionID: c, ClientOperationID: "next", Mode: "task", Text: "second task"})
	if e != nil {
		t.Fatal(e)
	}
	q2, _ := s.store.Queue(p)
	if len(q.Items) != 1 || len(q2.Items) != 1 || inspectWake(t, s, q2.Items[0].Input) != "answer A" {
		t.Fatal(q, q2)
	}
	awaitReceipt(t, s, "next")
	lifecycleFinish(t, s, c, "next", "answer B")
	s.orchCoalescer.flush(p, 200, s.flushDelegationBatch)
	both, _ := s.store.Queue(p)
	if len(both.Items) != 1 || inspectWake(t, s, both.Items[0].Input) != "answer A\nanswer B" {
		t.Fatal(both)
	}
}

func TestDelegationLifecycleCheckout(t *testing.T) {
	s, w := memoryWorker(t, orchHoldHarness{memoryHarness{id: "hold", hold: true}})
	dir := w.Folders[0]
	gitTestRun(t, dir, "init", "-b", "main")
	gitTestRun(t, dir, "config", "user.name", "Test")
	gitTestRun(t, dir, "config", "user.email", "test@example.invalid")
	gitTestRun(t, dir, "commit", "--allow-empty", "-m", "initial")
	gitTestRun(t, dir, "branch", "other")
	op, e := s.submit(domain.Submission{OperationID: "parent", WorkspaceID: w.ID, HarnessID: "hold", Text: "review", Config: domain.RunConfig{Model: "hold-model", Permission: "default"}})
	if e != nil {
		t.Fatal(e)
	}
	awaitReceipt(t, s, "parent")
	in := lifecycleIn(op.SessionID, "child")
	in.Isolation = "worktree"
	in.Permission = "default"
	r, e := s.orchestrationDelegate(t.Context(), in)
	if e != nil {
		t.Fatal(e)
	}
	awaitReceipt(t, s, "child")
	if r.Child.WorktreePath == "" || r.Child.WorktreePath == dir {
		t.Fatal("missing worktree")
	}
	gitTestRun(t, r.Child.WorktreePath, "commit", "--allow-empty", "-m", "child change")
	g := lifecycleChild(t, s, r.Child.SessionID, "grandchild")
	gc, _ := s.store.SessionRecord(g)
	if gc.Context.CWD != r.Child.WorktreePath || gitTestRun(t, gc.Context.CWD, "rev-parse", "HEAD") != gitTestRun(t, r.Child.WorktreePath, "rev-parse", "HEAD") {
		t.Fatal(gc.Context)
	}
	lifecycleFinish(t, s, g, "grandchild", "lifecycle")
	if _, e = s.orchestrationController().Inspect(t.Context(), r.Child.SessionID, domain.OrchestrationInspectQuery{ChildSessionID: g}); e != nil {
		t.Fatal(e)
	}
	lifecycleFinish(t, s, r.Child.SessionID, "child", "done")
	if _, e = s.orchestrationController().Inspect(t.Context(), op.SessionID, domain.OrchestrationInspectQuery{ChildSessionID: r.Child.SessionID}); e != nil {
		t.Fatal(e)
	}
	lifecycleFinish(t, s, op.SessionID, "parent", "done")
	before := gitTestRun(t, dir, "rev-parse", "main")
	gitTestRun(t, dir, "switch", "other")
	res, e := s.orchestrationWorktreeMerge(domain.OrchestrationWorktreeActionInput{ParentSessionID: op.SessionID, ChildSessionID: r.Child.SessionID, TargetBranch: "main"})
	if e == nil || before != gitTestRun(t, dir, "rev-parse", "main") || before != gitTestRun(t, dir, "rev-parse", "other") {
		t.Fatal(res, e)
	}
	gitTestRun(t, dir, "switch", "main")
	if _, e = s.gitStatus(protocol.GitQuery{WorkspaceID: w.ID, SessionID: op.SessionID}); e != nil {
		t.Fatal(e)
	}
	inMerge := domain.OrchestrationWorktreeActionInput{ParentSessionID: op.SessionID, ChildSessionID: r.Child.SessionID, TargetBranch: "main"}
	if res, e = s.orchestrationWorktreeMerge(inMerge); e != nil || res.Commit != strings.TrimSpace(gitTestRun(t, dir, "rev-parse", "main")) || res.TargetBranch != "main" {
		pp, _ := s.store.SessionRecord(op.SessionID)
		cc, _ := s.store.SessionRecord(r.Child.SessionID)
		t.Fatal(res, e, pp.ContextChanged, cc.ContextChanged, pp.Context, cc.Context, cc.Lineage)
	}
	if res, e = s.orchestrationWorktreeDiscard(inMerge); e != nil || !res.Cleaned {
		t.Fatal(res, e)
	}
}
func TestDelegationLifecyclePagedResult(t *testing.T) {
	s, p := lifecycleSetup(t)
	c := lifecycleChild(t, s, p, "child")
	lifecycleFinish(t, s, c, "child", strings.Repeat("a", 10000))
	s.orchCoalescer.flush(p, 200, s.flushDelegationBatch)
	q, _ := s.store.Queue(p)
	res, e := s.orchestrationController().Inspect(t.Context(), p, domain.OrchestrationInspectQuery{ChildSessionID: c, MaxBytes: 10})
	if e != nil {
		t.Fatal(e)
	}
	q2, _ := s.store.Queue(p)
	cleared, err := s.orchestrationClearFinished(domain.OrchestrationClearFinishedInput{ParentSessionID: p})
	if err != nil || len(cleared.Cleared) != 0 || len(cleared.Skipped) != 1 {
		t.Fatal("unread report cleared", cleared, err)
	}
	if len(res.Detail) != 10 || res.RemainingBytes != 9990 || len(q.Items) != 1 || len(q2.Items) != 1 {
		t.Fatal(res, q, q2)
	}
}

func TestDelegationLifecycleWait(t *testing.T) {
	s, p := lifecycleSetup(t)
	c := lifecycleChild(t, s, p, "child")
	q := domain.OrchestrationInspectQuery{ChildSessionID: c, WaitMS: 30}
	r, e := s.orchestrationController().Inspect(t.Context(), p, q)
	if e != nil || !r.WaitTimedOut || len(r.Children) != 1 || !r.Children[0].Active() {
		t.Fatal(r, e)
	}
	lifecycleFinish(t, s, c, "child", "finished")
	s.orchCoalescer.flush(p, 200, s.flushDelegationBatch)
	queued, _ := s.store.Queue(p)
	if len(queued.Items) != 1 {
		t.Fatal(queued)
	}
	r, e = s.orchestrationController().Inspect(t.Context(), p, q)
	if e != nil || r.WaitTimedOut || r.Detail != "finished" {
		t.Fatal(r, e)
	}
}

func TestDelegationLifecycleGuardAndReplay(t *testing.T) {
	s, p := lifecycleSetup(t)
	in := lifecycleIn(p, "review")
	c := lifecycleChild(t, s, p, "review")
	r, e := s.orchestrationDelegate(t.Context(), in)
	if e != nil || !r.Idempotent || r.Child.SessionID != c || r.Child.TaskID == "" {
		t.Fatal(r, e)
	}
	in.Prompt = "changed"
	if _, e = s.orchestrationDelegate(t.Context(), in); e == nil {
		t.Fatal("conflicting command accepted")
	}
	old := r.Child.TaskID
	sent, e := s.orchestrationSend(t.Context(), domain.OrchestrationSendInput{ParentSessionID: p, ChildSessionID: c, TaskID: old, Mode: "queue", ClientOperationID: "next", Text: "follow up"})
	if e != nil || sent.TaskID == old || sent.TaskID == "" {
		t.Fatal(sent, e)
	}
	if _, e = s.orchestrationStop(t.Context(), domain.OrchestrationStopInput{ParentSessionID: p, ChildSessionID: c, TaskID: old}); e == nil {
		t.Fatal("stale stop")
	}
	if _, e = s.orchestrationStop(t.Context(), domain.OrchestrationStopInput{ParentSessionID: p, ChildSessionID: c, TaskID: sent.TaskID}); e != nil {
		t.Fatal(e)
	}
	q, e := s.store.Queue(c)
	if e != nil || len(q.Items) != 0 {
		t.Fatal(q, e)
	}
}
func TestDelegationLifecycleRemoveAfterTurn(t *testing.T) {
	s, p := lifecycleSetup(t)
	c := lifecycleChild(t, s, p, "child")
	for _, id := range []string{"next", "last"} {
		if _, e := s.orchestrationSend(t.Context(), domain.OrchestrationSendInput{ParentSessionID: p, ChildSessionID: c, Mode: "queue", ClientOperationID: id, Text: id}); e != nil {
			t.Fatal(e)
		}
	}
	lifecycleFinish(t, s, c, "child", "original")
	for _, id := range []string{"next", "last"} {
		q, e := s.store.Queue(c)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = s.store.RemoveQueue(c, id, q.Revision); e != nil {
			t.Fatal(e)
		}
	}
	q, e := s.store.Queue(p)
	if e != nil || len(q.Items) != 1 || inspectWake(t, s, q.Items[0].Input) != "original" {
		t.Fatal(q, e)
	}
	if e = s.store.Recover(); e != nil {
		t.Fatal(e)
	}
	q, e = s.store.Queue(p)
	if e != nil || len(q.Items) != 1 {
		t.Fatal(q, e)
	}
}

func TestDelegationLifecycleEditedQueueIsHumanInput(t *testing.T) {
	s, p := lifecycleSetup(t)
	c := lifecycleChild(t, s, p, "child")
	in := domain.OrchestrationSendInput{ParentSessionID: p, ChildSessionID: c, Mode: "queue", ClientOperationID: "next", Text: "agent message"}
	if _, err := s.orchestrationSend(t.Context(), in); err != nil {
		t.Fatal(err)
	}
	q, err := s.store.Queue(c)
	if err != nil || len(q.Items) != 1 {
		t.Fatal(q, err)
	}
	next, err := s.store.EditQueue(c, "next", q.Revision, "human message")
	if err != nil || len(next.Items) != 1 || next.Items[0].Input.OperationID == q.Items[0].Input.OperationID || next.Items[0].Input.Origin == domain.InputFollowup {
		t.Fatal(next, err)
	}
	replay, err := s.orchestrationSend(t.Context(), in)
	if err != nil || replay.Delivery != "rejected" {
		t.Fatal(replay, err)
	}
	lifecycleFinish(t, s, c, "child", "original answer")
	s.orchCoalescer.flush(p, 200, s.flushDelegationBatch)
	parent, err := s.store.Queue(p)
	if err != nil || len(parent.Items) != 1 || inspectWake(t, s, parent.Items[0].Input) != "original answer" {
		t.Fatal(parent, err)
	}
}

func TestDelegationStopWaitingParentDisposesNestedWake(t *testing.T) {
	s, root := lifecycleSetup(t)
	c := lifecycleChild(t, s, root, "child")
	g := lifecycleChild(t, s, c, "grandchild")
	lifecycleFinish(t, s, c, "child", "note waiting")
	lifecycleFinish(t, s, g, "grandchild", "done")
	s.orchCoalescer.flush(c, 200, s.flushDelegationBatch)
	q, e := s.store.Queue(c)
	if e != nil || len(q.Items) != 1 {
		t.Fatal(q, e)
	}
	if _, e = s.orchestrationStop(t.Context(), domain.OrchestrationStopInput{ParentSessionID: root, ChildSessionID: c}); e != nil {
		t.Fatal(e)
	}
	q, e = s.store.Queue(c)
	if e != nil || !q.Paused || len(q.Items) != 0 {
		t.Fatal(q, e)
	}
	if e = s.store.Recover(); e != nil {
		t.Fatal(e)
	}
	q, e = s.store.Queue(c)
	if e != nil || len(q.Items) != 0 {
		t.Fatal(q, e)
	}
}

func TestDelegationReviewStopBeforeRuntime(t *testing.T) {
	s, p := lifecycleSetup(t)
	parent, err := s.store.SessionRecord(p)
	if err != nil {
		t.Fatal(err)
	}
	sub := domain.Submission{OperationID: "early", WorkspaceID: parent.WorkspaceID, HarnessID: parent.HarnessID, Text: "review", Config: parent.Config, Lineage: &domain.SessionLineage{ParentSessionID: p, RootSessionID: p, Depth: 1}}
	op, err := s.store.AcceptDelegated(sub, parent.HarnessID, parent.Context, domain.DelegatedChild{ID: "early-link", ParentSessionID: p, DeviceID: s.store.DeviceID(), State: domain.DelegatedStateRunning})
	if err != nil {
		t.Fatal(err)
	}
	res, err := s.orchestrationStop(t.Context(), domain.OrchestrationStopInput{ParentSessionID: p, ChildSessionID: op.SessionID})
	if err != nil || len(res.Stopped) != 1 || len(res.Unconfirmed) != 0 {
		t.Fatal(res, err)
	}
	if err = s.store.BeginInputHandoff(op.ID); err == nil {
		t.Fatal("cancelled startup was handed to runtime")
	}
	child, err := s.store.DelegatedChildBySession("", op.SessionID)
	if err != nil || child.CancelRequested || child.State != "stopped" {
		t.Fatal(child, err)
	}
}

func TestDelegationReviewDetachReleasesSibling(t *testing.T) {
	s, p := lifecycleSetup(t)
	a := lifecycleChild(t, s, p, "a")
	b := lifecycleChild(t, s, p, "b")
	lifecycleFinish(t, s, a, "a", "kept")
	s.orchCoalescer.flush(p, 200, s.flushDelegationBatch)
	if q, _ := s.store.Queue(p); len(q.Items) != 0 {
		t.Fatal(q)
	}
	session, err := s.store.SessionRecord(b)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.store.DetachDelegatedSession(b, session.Revision); err != nil {
		t.Fatal(err)
	}
	q, err := s.store.Queue(p)
	if err != nil || len(q.Items) != 1 || inspectWake(t, s, q.Items[0].Input) != "kept" {
		t.Fatal(q, err)
	}
	if _, err = s.store.RemoveQueue(p, q.Items[0].ID, q.Revision); err == nil {
		t.Fatal("removed a claimed result without settling it")
	}
}
func TestDelegationReviewFollowupAdmission(t *testing.T) {
	for _, scenario := range []string{"shared-write", "queued-capacity", "acknowledged"} {
		t.Run(scenario, func(t *testing.T) {
			s, p := lifecycleSetup(t)
			in := lifecycleIn(p, "child")
			if scenario == "shared-write" {
				in.Permission = "default"
			}
			r, err := s.orchestrationDelegate(t.Context(), in)
			if err != nil {
				t.Fatal(err)
			}
			c := r.Child.SessionID
			awaitReceipt(t, s, "child")
			lifecycleFinish(t, s, c, "child", "old")
			if _, err = s.orchestrationController().Inspect(t.Context(), p, domain.OrchestrationInspectQuery{ChildSessionID: c}); err != nil {
				t.Fatal(err)
			}
			if scenario != "shared-write" {
				if err = s.onEvent(domain.Event{Type: "turn", SessionID: c, Turn: &domain.Turn{ID: "human", Status: domain.ExecutionRunning}}); err != nil {
					t.Fatal(err)
				}
			}
			if scenario == "queued-capacity" {
				pol, _ := s.store.OrchestrationPolicy()
				pol.MaxFanout = 1
				if _, err = s.store.SaveOrchestrationPolicy(pol); err != nil {
					t.Fatal(err)
				}
			}
			if scenario != "acknowledged" {
				in.ClientOperationID = "second"
				if _, err = s.orchestrationDelegate(t.Context(), in); err != nil {
					t.Fatal(err)
				}
				awaitReceipt(t, s, "second")
			}
			_, err = s.orchestrationSend(t.Context(), domain.OrchestrationSendInput{ParentSessionID: p, ChildSessionID: c, Mode: "queue", ClientOperationID: "follow", Text: "new"})
			if scenario == "shared-write" {
				if err == nil || !strings.Contains(err.Error(), "shared_checkout_conflict") {
					t.Fatal(err)
				}
			} else if scenario == "queued-capacity" {
				if err == nil || !strings.Contains(err.Error(), "fanout_exceeded") {
					t.Fatal(err)
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				q, _ := s.store.Queue(c)
				if _, err = s.store.RemoveQueue(c, "follow", q.Revision); err != nil {
					t.Fatal(err)
				}
				s.orchCoalescer.flush(p, 200, s.flushDelegationBatch)
				if q, _ = s.store.Queue(p); len(q.Items) != 0 {
					t.Fatal("previous result delivered twice", q)
				}
			}
		})
	}
}
func TestDelegationReviewStopWaitsForDescendant(t *testing.T) {
	s, p := lifecycleSetup(t)
	c := lifecycleChild(t, s, p, "child")
	g := lifecycleChild(t, s, c, "grandchild")
	lifecycleFinish(t, s, c, "child", "note waiting")
	if _, err := s.orchestrationStop(t.Context(), domain.OrchestrationStopInput{ParentSessionID: p, ChildSessionID: c}); err != nil {
		t.Fatal(err)
	}
	ch, err := s.store.DelegatedChildBySession("", c)
	if err != nil || !ch.CancelRequested || !ch.Active() {
		t.Fatal(ch, err)
	}
	lifecycleFinish(t, s, g, "grandchild", "done")
	ch, err = s.store.DelegatedChildBySession("", c)
	if err != nil || ch.CancelRequested || ch.Active() {
		t.Fatal(ch, err)
	}
}
func TestDelegationReviewUnhandedSteer(t *testing.T) {
	s, p := lifecycleSetup(t)
	c := lifecycleChild(t, s, p, "child")
	if _, err := s.orchestrationSend(t.Context(), domain.OrchestrationSendInput{ParentSessionID: p, ChildSessionID: c, ClientOperationID: "next", Text: "follow", Mode: "queue"}); err != nil {
		t.Fatal(err)
	}
	q, err := s.store.Queue(c)
	if err != nil || len(q.Items) != 1 {
		t.Fatal(err, q)
	}
	op, err := s.store.AcceptQueuedSteer(q.Items[0].Input, "turn/child", q.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.store.RejectUnhandedInput(op.ID, "runtime retired"); err != nil {
		t.Fatal(err)
	}
	q, err = s.store.Queue(c)
	if err != nil || len(q.Items) != 1 || q.Items[0].State != domain.QueueItemWaiting || q.Items[0].Input.OperationID == op.ID {
		t.Fatal(q, err)
	}
	ch, err := s.store.DelegatedChildBySession("", c)
	if err != nil || !ch.Active() || ch.ConsecutiveFailures != 0 {
		t.Fatal(ch, err)
	}
}

func TestDelegationReviewFastContinuation(t *testing.T) {
	s, p := lifecycleSetup(t)
	c := lifecycleChild(t, s, p, "child")
	g := lifecycleChild(t, s, c, "grandchild")
	lifecycleFinish(t, s, c, "child", "note waiting")
	lifecycleFinish(t, s, g, "grandchild", "done")
	s.orchCoalescer.flush(c, 200, s.flushDelegationBatch)
	q, e := s.store.Queue(c)
	if e != nil || len(q.Items) != 1 {
		t.Fatal(q, e)
	}
	op, e := s.store.AcceptQueued(q.Items[0].Input, q.Revision)
	if e != nil {
		t.Fatal(e)
	}
	if e = s.store.BeginInputHandoff(op.ID); e != nil {
		t.Fatal(e)
	}
	if e = s.store.CompleteInput(op.ID, domain.DeliveryOutcome(false, false), "", "turn/fast"); e != nil {
		t.Fatal(e)
	}
	session, _ := s.store.SessionRecord(c)
	if e = s.onEvent(domain.Event{Type: "work.upsert", SessionID: c, Work: &domain.WorkActivity{ID: "old", TurnID: "turn/child", Kind: "agent", OriginRef: session.ThreadID, State: "completed"}}); e != nil {
		t.Fatal(e)
	}
	ch, err := s.store.DelegatedChildBySession("", c)
	if err != nil || !ch.Active() {
		t.Fatal("stale turn finished early", ch, err)
	}
	lifecycleFinish(t, s, c, "fast", "new report")
	s.orchCoalescer.flush(p, 200, s.flushDelegationBatch)
	q, e = s.store.Queue(p)
	if e != nil || len(q.Items) != 1 || inspectWake(t, s, q.Items[0].Input) != "new report" {
		t.Fatal(q, e)
	}
}
