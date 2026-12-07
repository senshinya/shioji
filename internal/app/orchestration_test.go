package app

import (
	"testing"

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
