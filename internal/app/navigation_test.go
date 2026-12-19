package app

import (
	"path/filepath"
	"reflect"
	"shioji/internal/domain"
	"testing"
	"time"
)

func TestNewForkIsGroupedByItsOwnActivityWithoutLoadingHistory(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	forkedAt := now.Add(-time.Minute)
	fork := domain.Session{ID: "fork", ForkedFrom: "source", ForkActivityAt: &forkedAt}
	m := NewModel()
	if err := m.ApplyEvent(domain.Event{Sequence: 1, Type: "session", SessionID: fork.ID, Session: &fork}); err != nil {
		t.Fatal(err)
	}
	if len(m.Snapshot.Sessions) != 1 {
		t.Fatal("fork did not arrive in the session catalog")
	}
	if got := InputDay(m.SessionUpdatedAt(m.Snapshot.Sessions[0]), now); got != SessionInputToday {
		t.Fatalf("new fork belongs to %v, want today", got)
	}
	if got := SessionUpdatedAt(fork, map[string]time.Time{fork.ID: now}); !got.Equal(now) {
		t.Fatalf("later input activity = %v, want %v", got, now)
	}
}

func navigationModel() *Model {
	m := NewModel()
	m.Snapshot.Workspaces = []domain.Workspace{{ID: "wa", DeviceID: "A", Name: "Tree"}, {ID: "wb", DeviceID: "B", Name: "Shioji"}}
	m.Snapshot.Sessions = []domain.Session{{ID: "a1", WorkspaceID: "wa"}, {ID: "a2", WorkspaceID: "wa"}, {ID: "a3", WorkspaceID: "wa"}, {ID: "b1", WorkspaceID: "wb"}, {ID: "b2", WorkspaceID: "wb"}}
	m.Drafts["home"], m.Drafts["session:a1"] = "home draft", "session draft"
	m.SessionID, m.WorkspaceID = "a1", "wa"
	m.ObserveNavigation()
	return m
}
func sessionIDs(sessions []domain.Session) []string {
	ids := []string{}
	for _, s := range sessions {
		ids = append(ids, s.ID)
	}
	return ids
}

func TestUserSubmissionPromotesOnlyItsWorkspaceWithoutLoadingHistory(t *testing.T) {
	m := navigationModel()
	pin := SessionLocation{DeviceID: "B", WorkspaceID: "wb", SessionID: "b1"}
	m.SetSessionPinned(pin, true)
	event := domain.Event{Sequence: 1, Type: "submission", SessionID: "a3", Item: &domain.Item{ID: "new-message", Kind: "user", Text: "new question"}}
	if err := m.ApplyEvent(event); err != nil {
		t.Fatal(err)
	}
	if got := sessionIDs(m.NavigationSessions(m.Snapshot.Workspaces[0])); !reflect.DeepEqual(got, []string{"a3", "a1", "a2"}) {
		t.Fatal("new user message did not promote its session", got)
	}
	if got := sessionIDs(m.NavigationPins()); !reflect.DeepEqual(got, []string{"b1"}) || m.NavigationWorkspaces()[0].ID != "wa" {
		t.Fatal("new message changed pins or workspace order", got)
	}
	if m.SessionID != "a1" || m.Drafts["session:a1"] != "session draft" || m.Drafts["home"] != "home draft" {
		t.Fatal("promotion changed selection or drafts")
	}
	// A manual move remains until the next genuinely new user submission.
	m.MoveNavigationSession(SessionLocation{"A", "wa", "a1"}, SessionLocation{"A", "wa", "a3"}, false)
	before := m.Navigation.Clone()
	m.ApplyEvent(event) // Replayed sequence.
	for _, item := range []domain.Item{{ID: "new-message", Kind: "user", Status: "sent"}, {ID: "reply", Kind: "assistant"}} {
		if err := m.ApplyEvent(domain.Event{Sequence: m.Sequence + 1, Type: "item.upsert", SessionID: "a3", Item: &item}); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.ApplyEvent(domain.Event{Sequence: m.Sequence + 1, Type: "submission", SessionID: "a3", Operation: &domain.Operation{ID: "waiting-input", SessionID: "a3", State: "accepted"}}); err != nil {
		t.Fatal(err)
	}
	if err := m.ApplyEvent(domain.Event{Sequence: m.Sequence + 1, Type: "queue", SessionID: "a3", Queue: &domain.QueueState{SessionID: "a3", Revision: 1, Items: []domain.QueueItem{{ID: "waiting-input"}}}}); err != nil {
		t.Fatal(err)
	}
	m.ApplySnapshot(m.Snapshot)
	m.Details["a3"] = domain.SessionDetail{Items: []domain.Item{*event.Item}}
	m.ObserveNavigation()
	if !reflect.DeepEqual(before, m.Navigation) {
		t.Fatal("reply, replay or history hydration reordered sessions")
	}
	path := filepath.Join(t.TempDir(), "client.json")
	if err := m.Save(path); err != nil {
		t.Fatal(err)
	}
	restored := NewModel()
	if err := restored.Load(path); err != nil || !reflect.DeepEqual(restored.Navigation, m.Navigation) {
		t.Fatal("promoted order was not persisted", err)
	}
}

func TestBackgroundDeviceUserSubmissionPromotesItsOwnSession(t *testing.T) {
	m := NewModel()
	m.Connections = []DeviceConnection{{ID: "air", DeviceID: "B"}}
	for _, device := range []string{"A", "B"} {
		key := "local"
		if device == "B" {
			key = "air"
		}
		m.ApplyDeviceUpdate(key, func(p *Model) {
			p.ApplySnapshot(domain.Snapshot{DeviceID: device, Generation: device, Workspaces: []domain.Workspace{{ID: "w" + device, DeviceID: device}}, Sessions: []domain.Session{{ID: device + "1", WorkspaceID: "w" + device}, {ID: device + "2", WorkspaceID: "w" + device}}})
		})
	}
	m.WorkspaceID, m.SessionID = "wA", "A1"
	m.ObserveNavigation()
	m.ApplyDeviceUpdate("air", func(p *Model) {
		if err := p.ApplyEvent(domain.Event{Sequence: 1, Type: "submission", SessionID: "B2", Item: &domain.Item{ID: "remote-input", Kind: "user"}}); err != nil {
			t.Fatal(err)
		}
	})
	if got := sessionIDs(m.NavigationSessions(m.Snapshot.Workspaces[1])); !reflect.DeepEqual(got, []string{"B2", "B1"}) {
		t.Fatal("background device promotion was lost at the projection boundary", got)
	}
	if m.SessionID != "A1" || m.WorkspaceID != "wA" {
		t.Fatal("background promotion navigated away from the current conversation")
	}
}

func TestUserSubmissionKeepsGlobalPinOrderAndPromotesTheUnpinnedPosition(t *testing.T) {
	m := navigationModel()
	ref := SessionLocation{"A", "wa", "a3"}
	m.SetSessionPinned(SessionLocation{"B", "wb", "b1"}, true)
	m.SetSessionPinned(ref, true)
	pins := m.Navigation.Clone().Pinned
	if err := m.ApplyEvent(domain.Event{Sequence: 1, Type: "submission", SessionID: "a3", Item: &domain.Item{ID: "pinned-input", Kind: "user"}}); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(pins, m.Navigation.Pinned) {
		t.Fatal("user activity reordered or removed global pins")
	}
	m.SetSessionPinned(ref, false)
	if got := sessionIDs(m.NavigationSessions(m.Snapshot.Workspaces[0])); !reflect.DeepEqual(got, []string{"a3", "a1", "a2"}) {
		t.Fatal("unpin lost the latest user-message position", got)
	}
}
func TestGlobalPinsMixDevicesAndUnpinRestoresOrdinaryPosition(t *testing.T) {
	m := navigationModel()
	a := SessionLocation{DeviceID: "A", WorkspaceID: "wa", SessionID: "a2"}
	b := SessionLocation{DeviceID: "B", WorkspaceID: "wb", SessionID: "b1"}
	for _, ref := range []SessionLocation{a, b} {
		if err := m.SetSessionPinned(ref, true); err != nil {
			t.Fatal(err)
		}
	}
	if got := sessionIDs(m.NavigationPins()); !reflect.DeepEqual(got, []string{"a2", "b1"}) {
		t.Fatal("global order", got)
	}
	if got := sessionIDs(m.NavigationSessions(m.Snapshot.Workspaces[0])); !reflect.DeepEqual(got, []string{"a1", "a3"}) {
		t.Fatal("pin duplicated in workspace", got)
	}
	if err := m.SetSessionPinned(a, false); err != nil {
		t.Fatal(err)
	}
	if got := sessionIDs(m.NavigationSessions(m.Snapshot.Workspaces[0])); !reflect.DeepEqual(got, []string{"a1", "a2", "a3"}) {
		t.Fatal("ordinary position lost", got)
	}
	if m.SessionID != "a1" || m.Drafts["home"] != "home draft" || m.Drafts["session:a1"] != "session draft" {
		t.Fatal("navigation changed active work")
	}
}
func TestNavigationMovesCannotChangeWorkspaceAndNewArrivalPrecedesManualOrder(t *testing.T) {
	m := navigationModel()
	a := SessionLocation{DeviceID: "A", WorkspaceID: "wa", SessionID: "a3"}
	if err := m.MoveNavigationSession(a, SessionLocation{DeviceID: "A", WorkspaceID: "wa", SessionID: "a1"}, false); err != nil {
		t.Fatal(err)
	}
	before := m.Navigation.Clone()
	if err := m.MoveNavigationSession(a, SessionLocation{DeviceID: "B", WorkspaceID: "wb", SessionID: "b1"}, false); err == nil {
		t.Fatal("cross-workspace drop accepted")
	}
	if !reflect.DeepEqual(before, m.Navigation) {
		t.Fatal("invalid drop changed layout")
	}
	if err := m.MoveNavigationSession(a, SessionLocation{DeviceID: "B", WorkspaceID: "wb"}, false); err == nil {
		t.Fatal("empty foreign workspace accepted the drop")
	}
	m.Snapshot.Sessions = append(m.Snapshot.Sessions, domain.Session{ID: "new", WorkspaceID: "wa"})
	m.ObserveNavigation()
	if got := sessionIDs(m.NavigationSessions(m.Snapshot.Workspaces[0])); !reflect.DeepEqual(got, []string{"new", "a3", "a1", "a2"}) {
		t.Fatal("arrival destroyed manual order", got)
	}
	m.Snapshot.Sessions[0].Status = "running"
	m.Snapshot.Sessions[0].Title = "Updated title"
	m.ObserveNavigation()
	if got := sessionIDs(m.NavigationSessions(m.Snapshot.Workspaces[0])); !reflect.DeepEqual(got, []string{"new", "a3", "a1", "a2"}) {
		t.Fatal("activity reordered navigation", got)
	}
}
func TestNavigationPreferencesSurviveRestartOfflineAndIdentityMismatch(t *testing.T) {
	m := navigationModel()
	b := SessionLocation{DeviceID: "B", WorkspaceID: "wb", SessionID: "b1"}
	if err := m.SetSessionPinned(b, true); err != nil {
		t.Fatal(err)
	}
	if err := m.MoveNavigationWorkspace("B", "wb", "A", "wa"); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "client.json")
	if err := m.Save(path); err != nil {
		t.Fatal(err)
	}
	restored := NewModel()
	if err := restored.Load(path); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(m.Navigation, restored.Navigation) {
		t.Fatal("layout not persisted", restored.Navigation)
	}
	restored.Snapshot.Workspaces = m.Snapshot.Workspaces[:1]
	restored.Snapshot.Sessions = m.Snapshot.Sessions[:3]
	restored.ObserveNavigation()
	if len(restored.Navigation.Pinned) != 1 {
		t.Fatal("missing device cleared pin")
	}
	restored.Snapshot = m.Snapshot
	restored.ObserveNavigation()
	if pins := sessionIDs(restored.NavigationPins()); !reflect.DeepEqual(pins, []string{"b1"}) {
		t.Fatal("offline pin did not return", pins)
	}
	if got := restored.NavigationWorkspaces(); got[0].ID != "wb" {
		t.Fatal("workspace order not restored", got)
	}
	restored.Snapshot.Workspaces[1].DeviceID = "replacement"
	if len(restored.NavigationPins()) != 0 {
		t.Fatal("pin crossed device identity")
	}
	if err := restored.SetSessionPinned(b, false); err == nil {
		t.Fatal("stale identity changed replacement")
	}
}

func TestNavigationGroupingPersistenceAndValidation(t *testing.T) {
	m := navigationModel()
	if got := m.Navigation.EffectiveGrouping(); got != NavigationGroupWorkspace {
		t.Fatalf("default grouping = %q, want %q", got, NavigationGroupWorkspace)
	}
	if err := m.SetNavigationGrouping("bogus"); err == nil {
		t.Fatal("accepted invalid grouping mode")
	}
	if m.Navigation.Grouping != "" {
		t.Fatalf("invalid grouping mutated state: %q", m.Navigation.Grouping)
	}
	path := filepath.Join(t.TempDir(), "client.json")
	for _, mode := range []NavigationGrouping{NavigationGroupStatus, NavigationGroupTime} {
		if err := m.SetNavigationGrouping(mode); err != nil {
			t.Fatal(err)
		}
		if err := m.Save(path); err != nil {
			t.Fatal(err)
		}
		restored := NewModel()
		if err := restored.Load(path); err != nil {
			t.Fatal(err)
		}
		if got := restored.Navigation.EffectiveGrouping(); got != mode {
			t.Fatalf("restored grouping = %q, want %q", got, mode)
		}
		if cloned := restored.Navigation.Clone(); cloned.Grouping != mode {
			t.Fatalf("cloned grouping = %q, want %q", cloned.Grouping, mode)
		}
	}
	if err := m.SetNavigationGrouping(NavigationGroupWorkspace); err != nil {
		t.Fatal(err)
	}
	if m.Navigation.Grouping != "" {
		t.Fatalf("workspace grouping should normalize to empty string, got %q", m.Navigation.Grouping)
	}
	unknown := NavigationPreferences{Grouping: "future-mode"}
	if got := unknown.EffectiveGrouping(); got != NavigationGroupWorkspace {
		t.Fatalf("unknown grouping fallback = %q, want %q", got, NavigationGroupWorkspace)
	}
}

func TestMultiDeviceRefreshMergesSessionInputTimes(t *testing.T) {
	m := NewModel()
	m.Connections = []DeviceConnection{{ID: "air", DeviceID: "B", Name: "MacBook Air"}}
	localTime := time.Date(2026, 12, 2, 10, 30, 0, 0, time.Local)
	remoteTime := time.Date(2026, 12, 1, 18, 45, 0, 0, time.Local)
	m.ApplyDeviceUpdate("local", func(p *Model) {
		p.ApplySnapshot(domain.Snapshot{
			DeviceID:          "A",
			Generation:        "gA",
			Workspaces:        []domain.Workspace{{ID: "wA", DeviceID: "A", Name: "Local"}},
			Sessions:          []domain.Session{{ID: "sA", WorkspaceID: "wA", Title: "Local session"}},
			SessionInputTimes: map[string]time.Time{"sA": localTime},
		})
	})
	m.ApplyDeviceUpdate("air", func(p *Model) {
		p.ApplySnapshot(domain.Snapshot{
			DeviceID:          "B",
			Generation:        "gB",
			Workspaces:        []domain.Workspace{{ID: "wB", DeviceID: "B", Name: "Remote"}},
			Sessions:          []domain.Session{{ID: "sB", WorkspaceID: "wB", Title: "Remote session"}},
			SessionInputTimes: map[string]time.Time{"sB": remoteTime},
		})
	})
	if got := m.Snapshot.SessionInputTimes["sA"]; !got.Equal(localTime) {
		t.Fatalf("local input time = %v, want %v", got, localTime)
	}
	if got := m.Snapshot.SessionInputTimes["sB"]; !got.Equal(remoteTime) {
		t.Fatalf("remote input time = %v, want %v", got, remoteTime)
	}
}

func TestInputDayBoundaries(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)
	now := time.Date(2026, 12, 2, 14, 0, 0, 0, loc)
	start := StartOfDay(now)
	if !start.Equal(time.Date(2026, 12, 2, 0, 0, 0, 0, loc)) {
		t.Fatalf("StartOfDay = %v", start)
	}
	cases := []struct {
		name  string
		stamp time.Time
		want  SessionInputDay
	}{
		{"zero", time.Time{}, SessionInputUnknown},
		{"today-start", start, SessionInputToday},
		{"today-future-skew", now.Add(time.Hour), SessionInputToday},
		{"yesterday-late", start.Add(-time.Second), SessionInputYesterday},
		{"yesterday-start", start.AddDate(0, 0, -1), SessionInputYesterday},
		{"earlier", start.AddDate(0, 0, -1).Add(-time.Second), SessionInputEarlier},
	}
	for _, tc := range cases {
		if got := InputDay(tc.stamp, now); got != tc.want {
			t.Errorf("%s: InputDay = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestNavigationSessionsSortDescendingByUpdateTime(t *testing.T) {
	m := NewModel()
	base := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	m.Snapshot.Workspaces = []domain.Workspace{{ID: "wa", DeviceID: "A", Name: "Tree"}}
	m.Snapshot.Sessions = []domain.Session{
		{ID: "zero-1", WorkspaceID: "wa"},
		{ID: "input-old", WorkspaceID: "wa"},
		{ID: "completed-newest", WorkspaceID: "wa", Completion: &domain.ReplyCompletion{CompletedAt: base.Add(30 * time.Minute)}},
		{ID: "input-newer", WorkspaceID: "wa", Completion: &domain.ReplyCompletion{CompletedAt: base.Add(10 * time.Minute)}},
		{ID: "zero-2", WorkspaceID: "wa"},
	}
	m.Snapshot.SessionInputTimes = map[string]time.Time{
		"input-old":        base.Add(5 * time.Minute),
		"completed-newest": base.Add(1 * time.Minute),
		"input-newer":      base.Add(20 * time.Minute),
	}
	m.ObserveNavigation()
	want := []string{"completed-newest", "input-newer", "input-old", "zero-1", "zero-2"}
	if got := sessionIDs(m.NavigationSessions(m.Snapshot.Workspaces[0])); !reflect.DeepEqual(got, want) {
		t.Fatalf("NavigationSessions = %v, want %v", got, want)
	}
	// Ties preserve existing stable order.
	m.Snapshot.SessionInputTimes["input-old"] = base.Add(20 * time.Minute)
	wantTie := []string{"completed-newest", "input-old", "input-newer", "zero-1", "zero-2"}
	if got := sessionIDs(m.NavigationSessions(m.Snapshot.Workspaces[0])); !reflect.DeepEqual(got, wantTie) {
		t.Fatalf("NavigationSessions tie order = %v, want %v", got, wantTie)
	}
}

func TestSendingSinceFollowsSessionAcrossReceiptAndJournal(t *testing.T) {
	m := model()
	s := domain.Session{ID: "s", WorkspaceID: "w", Status: domain.ExecutionCompleted}
	m.Snapshot.Sessions = []domain.Session{s}
	m.Drafts["session:s"] = "send from another pane"
	in, method, _, err := m.BeginMessageInSession(s.ID, false)
	if err != nil || method != "session.submit" {
		t.Fatal(method, err)
	}
	start := m.SendingSince(s)
	if start.IsZero() || m.SessionID != "" || !m.SendingSince(domain.Session{ID: "other", WorkspaceID: "w"}).IsZero() {
		t.Fatal("pending send did not stay with the submitting session")
	}
	for _, state := range []domain.OperationState{domain.OperationAccepted, domain.OperationConfirmed} {
		m.ApplyOperation(domain.Operation{ID: in.OperationID, SessionID: s.ID, State: state})
		m.ApplySnapshot(m.Snapshot)
		if !m.SendingSince(s).Equal(start) {
			t.Fatalf("%s receipt and older snapshot interrupted the pending marker", state)
		}
	}
	for _, status := range []domain.ExecutionState{domain.ExecutionStarting, domain.ExecutionCompleted} {
		s.Status = status
		s.Revision++
		if err := m.ApplyEvent(domain.Event{Sequence: s.Revision, SessionID: s.ID, Session: &s}); err != nil {
			t.Fatal(err)
		}
		if !m.SendingSince(s).IsZero() {
			t.Fatalf("pending marker persisted after worker reported %s", status)
		}
	}
}

func TestSendingSinceReconcilesUncertaintyAndFastCompletion(t *testing.T) {
	m := model()
	s := domain.Session{ID: "s", WorkspaceID: "w", Status: domain.ExecutionAbandoned}
	m.Snapshot.Sessions = []domain.Session{s}
	m.SessionID = s.ID
	m.Drafts[m.DraftKey()] = "retry"
	in, err := m.BeginSubmission()
	if err != nil || m.SendingSince(s).IsZero() {
		t.Fatal("missing pending retry", err)
	}
	op := domain.Operation{ID: in.OperationID, SessionID: s.ID, State: domain.OperationIndeterminate}
	m.ApplyOperation(op)
	if !m.SendingSince(s).IsZero() || !m.HasPendingInput() {
		t.Fatal("uncertain delivery must hide activity but retain the pending input")
	}
	op.State = domain.OperationAccepted
	m.ApplyOperation(op)
	if m.SendingSince(s).IsZero() {
		t.Fatal("acceptance did not restore activity")
	}
	op.State = domain.OperationConfirmed
	s.Status = domain.ExecutionCompleted
	snapshot := m.Snapshot
	snapshot.Operations = []domain.Operation{op}
	snapshot.Sessions = []domain.Session{s}
	m.ApplySnapshot(snapshot)
	if !m.SendingSince(s).IsZero() {
		t.Fatal("finished while disconnected but still showing activity")
	}
	m.Drafts[m.DraftKey()] = "again"
	next, err := m.BeginSubmission()
	if err != nil {
		t.Fatal(err)
	}
	m.ApplySnapshot(snapshot)
	if m.SendingSince(s).IsZero() {
		t.Fatal("older receipt cleared newer activity")
	}
	m.Reject(next, "failed")
	if !m.SendingSince(s).IsZero() {
		t.Fatal("failed retry still showing activity")
	}
}

func TestQueuedMessageDoesNotShowSendingActivity(t *testing.T) {
	m := queueModel()
	s := m.Snapshot.Sessions[0]
	s.Status = domain.ExecutionIdle
	m.Snapshot.Sessions[0] = s
	m.Drafts[m.DraftKey()] = "next"
	_, method, _, err := m.BeginMessage(false)
	if err != nil || method != "turn.enqueue" || !m.SendingSince(s).IsZero() {
		t.Fatal(method, err, "queued input must not start the sidebar timer")
	}
}
