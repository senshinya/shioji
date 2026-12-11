package store

import (
	"path/filepath"
	"strings"
	"testing"

	"shioji/internal/domain"
)

func openOrchestrationTestStore(t *testing.T) (*Store, domain.Workspace, domain.Session) {
	t.Helper()
	st, err := Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	ws, err := st.CreateWorkspace("shioji-server", []string{"/tmp/repo"})
	if err != nil {
		t.Fatalf("create workspace: %v", err)
	}
	sub := domain.Submission{
		OperationID: "op-parent-1",
		WorkspaceID: ws.ID,
		HarnessID:   "claude",
		Text:        "hello",
		Config:      domain.RunConfig{Model: "opus", Permission: "default"},
	}
	op, err := st.AcceptForHarness(sub, "claude", domain.LaunchContext{DeviceID: st.DeviceID(), CWD: "/tmp/repo"})
	if err != nil {
		t.Fatalf("accept submission: %v", err)
	}
	sess, err := st.SessionRecord(op.SessionID)
	if err != nil {
		t.Fatalf("session record: %v", err)
	}
	return st, ws, sess
}

func TestOrchestrationPolicyAndAdmissionGuards(t *testing.T) {
	st, ws, parent := openOrchestrationTestStore(t)

	// Default policy: MaxDepth=2, MaxFanout=6, Circuit=3
	pol, err := st.OrchestrationPolicy()
	if err != nil || pol.MaxDepth != 2 || pol.MaxFanout != 6 || pol.CircuitBreakerLimit != 3 {
		t.Fatalf("unexpected default policy: %+v err=%v", pol, err)
	}

	// Non-total permission check: Antigravity without read-only rejects read-only child
	if _, err := st.CheckDelegationAdmission(parent.ID, "", ws.ID, "yolo", "worktree", "/tmp/repo", []string{"default", "yolo"}); err == nil || !strings.Contains(err.Error(), "permission_escalation_denied") {
		t.Fatalf("expected escalation denial, got %v", err)
	}

	// Unpaired remote device rejected
	if _, err := st.CheckDelegationAdmission(parent.ID, "mac-mini", "shioji-web", "default", "worktree", "/tmp/repo", []string{"default"}); err == nil || !strings.Contains(err.Error(), "remote_hop_denied") {
		t.Fatalf("expected remote_hop_denied for unpaired device, got %v", err)
	}

	// Save peer grant -> single-hop remote allowed for whitelisted workspace
	pol.Peers = []domain.OrchestrationPeerGrant{{
		DeviceID:          "mac-mini",
		Name:              "Mac mini",
		Transport:         "tailnet",
		AllowedWorkspaces: []string{"shioji-web"},
		Enabled:           true,
	}}
	saved, err := st.SaveOrchestrationPolicy(pol)
	if err != nil || saved.Revision != 1 {
		t.Fatalf("save policy: %v rev=%d", err, saved.Revision)
	}
	adm, err := st.CheckDelegationAdmission(parent.ID, "mac-mini", "shioji-web", "default", "worktree", "/tmp/repo", []string{"default"})
	if err != nil || !adm.Remote || adm.Depth != 1 {
		t.Fatalf("expected paired remote admission, got %+v err=%v", adm, err)
	}

	// Second hop from a remotely-parented child MUST be rejected (B -> C denied)
	if _, err := st.SetSessionLineage(parent.ID, domain.SessionLineage{
		Depth:        1,
		RemoteParent: &domain.RemoteSessionRef{DeviceID: "mac-studio", SessionID: "ses_root"},
	}); err != nil {
		t.Fatalf("set lineage: %v", err)
	}
	if _, err := st.CheckDelegationAdmission(parent.ID, "mac-mini", "shioji-web", "default", "worktree", "/tmp/repo", []string{"default"}); err == nil || !strings.Contains(err.Error(), "remote_hop_denied") {
		t.Fatalf("expected second-hop denial, got %v", err)
	}
}

func TestOrchestrationBreakerDetachAndRuntimeIdleDecoupling(t *testing.T) {
	st, ws, parent := openOrchestrationTestStore(t)

	// Mark parent completed/idle so we verify RuntimeGCIdle is NOT blocked by active delegated children.
	if _, err := st.Apply(parent.ID, domain.Event{Type: "turn", Turn: &domain.Turn{ID: "t1", Status: domain.ExecutionRunning}}); err != nil {
		t.Fatalf("turn started: %v", err)
	}
	if _, err := st.Apply(parent.ID, domain.Event{Type: "turn", Turn: &domain.Turn{ID: "t1", Status: domain.ExecutionCompleted}}); err != nil {
		t.Fatalf("turn completed: %v", err)
	}
	if err := st.SetOperation("op-parent-1", domain.OperationConfirmed, ""); err != nil {
		t.Fatalf("confirm op: %v", err)
	}

	// Create child session
	childSub := domain.Submission{
		OperationID: "op-child-1",
		WorkspaceID: ws.ID,
		HarnessID:   "codex",
		Text:        "implement auth",
		Config:      domain.RunConfig{Model: "gpt-5.4", Permission: "default"},
	}
	childOp, err := st.AcceptForHarness(childSub, "codex", domain.LaunchContext{DeviceID: st.DeviceID(), CWD: "/tmp/wt-c1"})
	if err != nil {
		t.Fatalf("accept child: %v", err)
	}
	childSess, err := st.SessionRecord(childOp.SessionID)
	if err != nil {
		t.Fatalf("child session record: %v", err)
	}
	if _, err := st.SetSessionLineage(childSess.ID, domain.SessionLineage{ParentSessionID: parent.ID, RootSessionID: parent.ID, Depth: 1}); err != nil {
		t.Fatalf("set child lineage: %v", err)
	}
	if _, err := st.UpsertDelegatedChild(domain.DelegatedChild{
		ParentSessionID: parent.ID,
		RootSessionID:   parent.ID,
		Depth:           1,
		DeviceID:        st.DeviceID(),
		WorkspaceID:     ws.ID,
		SessionID:       childSess.ID,
		Title:           "JWT Refresh",
		HarnessID:       "codex",
		Isolation:       domain.IsolationWorktree,
		Permission:      "default",
		State:           domain.DelegatedStateRunning,
	}); err != nil {
		t.Fatalf("upsert child: %v", err)
	}
	if _, err := st.UpsertDelegationWatch(domain.DelegationWatch{
		ParentSessionID: parent.ID,
		ChildSessionID:  childSess.ID,
		ChildDeviceID:   st.DeviceID(),
	}); err != nil {
		t.Fatalf("upsert watch: %v", err)
	}

	// Critical invariant: parent OS process stays reclaimable via RuntimeGCIdle while child runs!
	idle, err := st.RuntimeGCIdle(parent.ID)
	if err != nil || !idle.Idle {
		t.Fatalf("expected parent RuntimeGCIdle=true while delegated child runs, got %+v err=%v", idle, err)
	}

	// Circuit breaker trips on 3rd failure
	for i := 1; i <= 3; i++ {
		ch, tripped, err := st.RecordDelegatedChildFailure(st.DeviceID(), childSess.ID, "build failed")
		if err != nil {
			t.Fatalf("record failure %d: %v", i, err)
		}
		if i < 3 && tripped {
			t.Fatalf("should not trip at failure %d", i)
		}
		if i == 3 && (!tripped || !ch.CircuitBroken || ch.State != domain.DelegatedStateCircuitBroken) {
			t.Fatalf("expected circuit_broken at failure 3, got %+v tripped=%v", ch, tripped)
		}
	}

	// Reset breaker
	reset, err := st.ResetDelegatedChildBreaker(parent.ID, childSess.ID, false)
	if err != nil || reset.CircuitBroken || reset.ConsecutiveFailures != 0 {
		t.Fatalf("reset breaker failed: %+v err=%v", reset, err)
	}

	// Human Detach clears lineage and cancels watches
	detached, err := st.DetachDelegatedSession(childSess.ID, 0)
	if err != nil {
		t.Fatalf("detach: %v", err)
	}
	if detached.Lineage.IsDelegated() || detached.Lineage.DetachedFrom != parent.ID {
		t.Fatalf("unexpected detached lineage: %+v", detached.Lineage)
	}
	watches, err := st.ActiveWatchesForParent(parent.ID)
	if err != nil || len(watches) != 0 {
		t.Fatalf("expected 0 active watches after detach, got %d err=%v", len(watches), err)
	}
}

func TestEnqueueCoalescesUnreservedOrchWakeupsAndPreservesPrefix(t *testing.T) {
	st, ws, parent := openOrchestrationTestStore(t)

	// User queues a regular message first.
	if _, err := st.Enqueue(domain.Submission{
		OperationID: "user-q-1",
		WorkspaceID: ws.ID,
		SessionID:   parent.ID,
		HarnessID:   parent.HarnessID,
		Text:        "user follow-up",
		Config:      parent.Config,
	}); err != nil {
		t.Fatalf("enqueue user item: %v", err)
	}

	// Repeated orchestration wakeups coalesce in place without duplicating or touching user items.
	if _, err := st.Enqueue(domain.Submission{
		OperationID: "orch-wakeup-first",
		WorkspaceID: ws.ID,
		SessionID:   parent.ID,
		HarnessID:   parent.HarnessID,
		Title:       "受管子会话进展汇报，自动继续",
		Text:        "[子会话进展汇报] first",
		Config:      parent.Config,
	}); err != nil {
		t.Fatalf("enqueue first wakeup: %v", err)
	}
	if _, err := st.Enqueue(domain.Submission{
		OperationID: "orch-wakeup-second",
		WorkspaceID: ws.ID,
		SessionID:   parent.ID,
		HarnessID:   parent.HarnessID,
		Title:       "全部受管子会话已完成，自动继续",
		Text:        "[子会话完成汇总] final",
		Config:      parent.Config,
	}); err != nil {
		t.Fatalf("enqueue second wakeup: %v", err)
	}

	q, err := st.Queue(parent.ID)
	if err != nil {
		t.Fatalf("read queue: %v", err)
	}
	if len(q.Items) != 2 {
		t.Fatalf("expected 2 queued items (1 user + 1 coalesced wakeup), got %d: %+v", len(q.Items), q.Items)
	}
	if q.Items[0].ID != "user-q-1" || q.Items[0].Input.Text != "user follow-up" {
		t.Fatalf("expected user item preserved first, got %+v", q.Items[0])
	}
	if q.Items[1].ID != "orch-wakeup-second" || q.Items[1].Input.Text != "[子会话完成汇总] final" {
		t.Fatalf("expected latest coalesced wakeup second, got %+v", q.Items[1])
	}
	if !strings.HasPrefix(q.Items[1].Input.OperationID, "orch-wakeup-") {
		t.Fatalf("expected queued wakeup dispatch OperationID to preserve orch-wakeup- prefix, got %q", q.Items[1].Input.OperationID)
	}
}

func TestApplySessionEventPreservesLineageAndOrchestrationEnabled(t *testing.T) {
	st, ws, parent := openOrchestrationTestStore(t)
	if _, err := st.SetSessionOrchestrationEnabled(parent.ID, true); err != nil {
		t.Fatalf("enable orchestration: %v", err)
	}
	op, err := st.Accept(domain.Submission{
		OperationID: "child-op-lineage",
		WorkspaceID: ws.ID,
		HarnessID:   "codex",
		Title:       "Delegated child",
		Lineage: &domain.SessionLineage{
			ParentSessionID: parent.ID,
			RootSessionID:   parent.ID,
			Depth:           1,
		},
		Text:   "run subtask",
		Config: domain.RunConfig{Model: "gpt-5", Permission: "read-only"},
	})
	if err != nil {
		t.Fatalf("accept delegated child: %v", err)
	}
	if _, err := st.SetSessionOrchestrationEnabled(op.SessionID, true); err != nil {
		t.Fatalf("enable child orchestration: %v", err)
	}

	// A runtime session event that omits Lineage and OrchestrationEnabled must not strip them.
	stripped := domain.Session{
		ID:          op.SessionID,
		WorkspaceID: ws.ID,
		HarnessID:   "codex",
		Status:      domain.ExecutionRunning,
		Config:      domain.RunConfig{Model: "gpt-5", Permission: "read-only"},
	}
	if _, err := st.Apply(op.SessionID, domain.Event{Type: "session", Session: &stripped}); err != nil {
		t.Fatalf("apply session event: %v", err)
	}
	got, err := st.SessionRecord(op.SessionID)
	if err != nil {
		t.Fatalf("read session record: %v", err)
	}
	if got.Lineage == nil || !got.Lineage.IsDelegated() || got.Lineage.ParentSessionID != parent.ID {
		t.Fatalf("session event stripped delegated lineage: %+v", got.Lineage)
	}
	if !got.OrchestrationEnabled {
		t.Fatalf("session event stripped OrchestrationEnabled")
	}
}

