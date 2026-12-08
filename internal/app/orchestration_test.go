package app

import (
	"testing"
	"time"

	"shioji/internal/domain"
)

func TestAppOrchestrationZeroProxyAndDeduplicatedAggregation(t *testing.T) {
	m := NewModel()
	m.Connected = true
	m.ActiveConnection = "local"
	m.Snapshot.DeviceID = "mac-studio"

	remoteChild := domain.DelegatedChild{
		ID:                  "ch-rem",
		ParentSessionID:     "ses-parent",
		DeviceID:            "mac-mini",
		DeviceName:          "Mac mini",
		Remote:              true,
		SessionID:           "ses-mini-1",
		Title:               "前端 E2E 快照",
		State:               domain.DelegatedStateApproval,
		PendingRequestCount: 1,
	}
	m.Details["ses-parent"] = domain.SessionDetail{
		Session:           domain.Session{ID: "ses-parent"},
		DelegatedChildren: []domain.DelegatedChild{remoteChild},
	}

	// 1. Unconnected client CANNOT detach or send to remote child (zero-proxy guard)
	if _, err := m.DetachDelegatedSessionJob(remoteChild, 1, nil); err == nil {
		t.Fatal("expected zero-proxy guard error when client is not connected to mac-mini")
	}
	if _, err := m.SendDelegatedChildJob(remoteChild, "steer", "hi", nil); err == nil {
		t.Fatal("expected zero-proxy send guard when client is not connected to mac-mini")
	}

	// Unconnected aggregation surfaces read-only unconnected awareness entry
	reqs := m.AggregatedPendingRequests("ses-parent")
	if len(reqs) != 1 || reqs[0].Connected || reqs[0].Request.Kind != "remote_unconnected_approval" {
		t.Fatalf("expected 1 unconnected awareness request, got %+v", reqs)
	}

	// 2. Once client explicitly connects to mac-mini, authoritative request routes directly
	m.DeviceStates["conn-mini"] = &DeviceState{
		Connected: true,
		Snapshot: domain.Snapshot{
			DeviceID: "mac-mini",
			PendingRequests: []domain.PendingRequest{{
				ID:        "req-882",
				SessionID: "ses-mini-1",
				Kind:      "command_approval",
				Title:     "pnpm test:e2e",
				State:     domain.RequestPending,
			}},
		},
	}
	reqs = m.AggregatedPendingRequests("ses-parent")
	if len(reqs) != 1 || !reqs[0].Connected || reqs[0].TargetConnectionID != "conn-mini" || reqs[0].Request.ID != "req-882" {
		t.Fatalf("expected direct-connected authoritative request, got %+v", reqs)
	}
	if job, err := m.DetachDelegatedSessionJob(remoteChild, 1, nil); err != nil || job.ConnectionID != "conn-mini" {
		t.Fatalf("expected detach routed directly to conn-mini, got job=%+v err=%v", job, err)
	}
}

func TestClearFinishedDelegatedChildrenRemovesArchivedAndCachedRows(t *testing.T) {
	m := NewModel()
	m.Snapshot.DeviceID = "mac-studio"
	m.ActiveConnection = "local"
	m.Connected = true
	m.Snapshot.Sessions = []domain.Session{
		{ID: "ses-parent", WorkspaceID: "ws-1", Title: "Parent"},
		{
			ID:          "ses-c1",
			WorkspaceID: "ws-1",
			Title:       "Child 1",
			Status:      domain.ExecutionCompleted,
			Lineage:     &domain.SessionLineage{ParentSessionID: "ses-parent", RootSessionID: "ses-parent", Depth: 1},
		},
	}
	m.Details["ses-parent"] = domain.SessionDetail{
		Session: m.Snapshot.Sessions[0],
		DelegatedChildren: []domain.DelegatedChild{{
			ID:              "ch-1",
			ParentSessionID: "ses-parent",
			DeviceID:        "mac-studio",
			SessionID:       "ses-c1",
			Title:           "Child 1",
			State:           domain.DelegatedStateCompleted,
		}},
	}
	if got := m.DelegatedChildren("ses-parent"); len(got) != 1 {
		t.Fatalf("expected 1 child before clear, got %d", len(got))
	}
	job := m.ClearFinishedDelegatedChildrenJob("local", "ses-parent", nil)
	job.Apply(m, []byte(`{"cleared":["ses-c1"],"message":"已清理 1 个已完成子会话"}`), nil)
	if got := m.DelegatedChildren("ses-parent"); len(got) != 0 {
		t.Fatalf("expected 0 children after clear (archived child must not be re-synthesized), got %+v", got)
	}
}

func TestDelegatedChildSuppressesCompletionNotificationsAndUnreadBadge(t *testing.T) {
	m := NewModel()
	m.Snapshot.DeviceID = "mac-studio"
	m.Snapshot.Generation = "gen-1"
	m.Preferences.Notifications.Enabled = true
	m.Preferences.Notifications.Completed = true
	m.Preferences.Notifications.Failed = true
	m.Preferences.Notifications.Attention = true

	child := domain.Session{
		ID:          "ses-c1",
		WorkspaceID: "ws-1",
		Title:       "Committee-Gemini",
		ThreadID:    "thr-c1",
		Status:      domain.ExecutionCompleted,
		Revision:    2,
		Lineage:     &domain.SessionLineage{ParentSessionID: "ses-parent", RootSessionID: "ses-parent", Depth: 1},
		Completion:  &domain.ReplyCompletion{ID: "comp-1", HistoryRef: "thr-c1", TurnID: "t-1", Unread: true, CompletedAt: m.startedAt.Add(time.Second)},
	}
	m.Snapshot.Sessions = []domain.Session{
		{ID: "ses-parent", WorkspaceID: "ws-1", Title: "Parent"},
		child,
	}

	// Completion event on delegated child must NOT produce a notification or unread badge.
	if err := m.ApplyEvent(domain.Event{
		Sequence:  1,
		Type:      "turn",
		SessionID: child.ID,
		Session:   &child,
		Turn:      &domain.Turn{ID: "t-1", Status: domain.ExecutionCompleted},
	}); err != nil {
		t.Fatalf("apply child completion: %v", err)
	}
	if len(m.Notifications) != 0 {
		t.Fatalf("expected 0 notifications for delegated child completion, got %+v", m.Notifications)
	}
	if m.HasCompletedReply(child.ID) {
		t.Fatal("delegated child must not mark HasCompletedReply unread")
	}

	// Explicit approval request on delegated child SHOULD still notify the human.
	if err := m.ApplyEvent(domain.Event{
		Sequence:  2,
		Type:      "request.open",
		SessionID: child.ID,
		Request:   &domain.PendingRequest{ID: "req-1", SessionID: child.ID, Kind: "command_approval", State: domain.RequestPending, Revision: 1},
	}); err != nil {
		t.Fatalf("apply child approval request: %v", err)
	}
	if len(m.Notifications) != 1 || m.Notifications[0].Kind != "attention" {
		t.Fatalf("expected 1 attention notification for child approval request, got %+v", m.Notifications)
	}
}
