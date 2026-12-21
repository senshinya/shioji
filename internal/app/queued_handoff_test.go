package app

import (
	"testing"

	"shioji/internal/domain"
	"shioji/internal/protocol"
)

func TestQueuedHarnessDraftIsIndependentOfLiveTurn(t *testing.T) {
	m := harnessModel()
	m.WorkerMinor = protocol.QueuedHarnessSwitchMinor
	m.Readiness.Harnesses[0].Capabilities.Interrupt = true
	m.Readiness.Harnesses[1].Capabilities = domain.HarnessCapabilities{AcceptsHandoff: true, Steer: true}
	s := domain.Session{ID: "s", WorkspaceID: "w", HarnessID: "alpha", Status: domain.ExecutionRunning, Config: domain.RunConfig{Model: "a", Permission: "limited"}}
	m.SessionID = s.ID
	m.Snapshot.Sessions = []domain.Session{s}
	m.Details[s.ID] = domain.SessionDetail{Session: s, Turns: []domain.Turn{{ID: "live", Status: domain.ExecutionRunning}}}
	m.Drafts[m.DraftKey()] = "review"
	if err := m.SelectHarness("beta"); err != nil {
		t.Fatal(err)
	}
	if !m.RunReadiness().Capabilities.Interrupt || m.RunReadiness().Capabilities.Steer || !m.LiveSessionReadiness(s).Capabilities.Steer {
		t.Fatal("draft overrode live controls")
	}
	if _, _, _, err := m.BeginMessage(true); err == nil {
		t.Fatal("steered a different Agent")
	}
	review, method, _, err := m.BeginMessage(false)
	if err != nil || method != "turn.enqueue" || review.HarnessID != "beta" || review.Config.Model != "b" || review.Config.Permission != "ask" {
		t.Fatal("wrong target", review, method, err)
	}
	m.ApplyOperation(domain.Operation{ID: review.OperationID, SessionID: s.ID, State: domain.OperationConfirmed})
	m.SetQueue(domain.QueueState{SessionID: s.ID, Revision: 1, Items: []domain.QueueItem{{ID: "review", Input: review}}})
	if err := m.SelectHarness("alpha"); err != nil {
		t.Fatal(err)
	}
	m.Drafts[m.DraftKey()] = "fix"
	if err := m.EditQueued("review"); err != nil {
		t.Fatal(err)
	}
	if m.HarnessID() != "beta" || m.Config() != review.Config || m.CanSwitchHarness() {
		t.Fatal("edit lost target or allowed retargeting")
	}
	m.CancelQueueEdit(s.ID)
	if m.CanSteerQueued(s.ID, review) {
		t.Fatal("cannot steer a queued handoff")
	}
	// The earlier handoff starts before the next prompt has been sent.
	next := s
	next.Revision++
	next.HarnessID, next.Config = review.HarnessID, review.Config
	if err := m.ApplyEvent(domain.Event{Sequence: m.Sequence + 1, SessionID: s.ID, Session: &next}); err != nil {
		t.Fatal(err)
	}
	fix, method, _, err := m.BeginMessage(false)
	if err != nil || method != "turn.enqueue" || fix.HarnessID != "alpha" || fix.Config.Model != "a" || fix.Text != "fix" || m.Queue().Items[0].Input.HarnessID != "beta" {
		t.Fatal("earlier queue item or new draft changed", fix, method, err)
	}
	if !m.CanSteerQueued(s.ID, review) || m.CanSteerQueued(s.ID, fix) {
		t.Fatal("wrong queued steer eligibility")
	}
}

func TestQueuedHarnessWaitsForActiveWorkAndPendingRequests(t *testing.T) {
	m := harnessModel()
	m.WorkerMinor = protocol.QueuedHarnessSwitchMinor
	m.Readiness.Harnesses[1].Capabilities.AcceptsHandoff = true
	s := domain.Session{ID: "s", WorkspaceID: "w", HarnessID: "alpha", Status: domain.ExecutionCompleted}
	m.SessionID = s.ID
	m.Snapshot.Sessions = []domain.Session{s}
	m.Drafts[m.DraftKey()] = "review"
	if err := m.SelectHarness("beta"); err != nil {
		t.Fatal(err)
	}
	m.Details[s.ID] = domain.SessionDetail{Session: s, Works: []domain.WorkActivity{{State: "running"}}}
	if !m.ShouldQueueMessage() {
		t.Fatal("did not wait for work")
	}
	m.Details[s.ID] = domain.SessionDetail{Session: s, Requests: []domain.PendingRequest{{State: domain.RequestPending}}}
	if !m.ShouldQueueMessage() {
		t.Fatal("did not wait for request")
	}
	m.Details[s.ID] = domain.SessionDetail{Session: s}
	if m.ShouldQueueMessage() {
		t.Fatal("idle switch should submit immediately")
	}
}
