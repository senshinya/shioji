package ui

import (
	"strings"
	"testing"

	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

func TestBtwCommandOpensDrawerAndCarriesConclusionToComposer(t *testing.T) {
	v := &View{Model: app.NewModel()}
	v.Model.WorkspaceID = "ws-1"
	v.Model.SessionID = "sess-1"
	v.Model.Details["sess-1"] = domain.SessionDetail{
		Session: domain.Session{ID: "sess-1", WorkspaceID: "ws-1", Revision: 7},
	}
	key := v.Model.DraftKey()
	v.Model.Drafts[key] = "/btw 这个锁会阻塞主对话吗？"

	if !v.tryBtwCommand() {
		t.Fatal("expected /btw command to be intercepted")
	}
	if v.Model.Drafts[key] != "" {
		t.Fatalf("expected main composer cleared after /btw intercept, got %q", v.Model.Drafts[key])
	}
	st := v.sideChats["sess-1"]
	if st == nil || !st.Open || st.SnapshotRevision != 7 || len(st.Entries) != 1 {
		t.Fatalf("expected side-chat drawer open with pending entry, got %+v", st)
	}

	v.finishSideChatEntry("sess-1", st.Entries[0].ID, protocol.SideChatAskResult{
		Answer:   "不会，旁路追问使用独立只读进程作用域。",
		Revision: 7,
	}, nil)
	if st.Busy || st.Entries[0].Pending || st.Entries[0].Answer == "" {
		t.Fatalf("expected side-chat entry resolved, got %+v", st.Entries[0])
	}

	// Bring conclusion back to main composer.
	v.bringSideChatToComposer(st.Entries[0])
	if !strings.Contains(v.Model.Drafts[key], "旁路追问结论") || !strings.Contains(v.Model.Drafts[key], "不会，旁路追问使用独立只读进程作用域。") {
		t.Fatalf("expected conclusion carried into main draft, got %q", v.Model.Drafts[key])
	}
}

func TestSessionMigrationIdleGuardBlocksBusySession(t *testing.T) {
	v := &View{Model: app.NewModel(), Controller: &app.Controller{}}
	v.Model.Connected = true
	v.Model.LocalDeviceID = "dev-1"
	v.Model.DeviceStates["local"] = &app.DeviceState{
		Connected:   true,
		WorkerMinor: protocol.SessionMigrationMinor,
	}
	v.Model.Snapshot.Workspaces = []domain.Workspace{
		{ID: "ws-1", DeviceID: "dev-1", Name: "WS 1", Folders: []string{"/tmp/ws-1"}},
	}

	busy := domain.Session{ID: "s-busy", WorkspaceID: "ws-1", Status: domain.ExecutionRunning}
	if v.canMigrateSession(busy) {
		t.Fatal("expected running session to be ineligible for migration")
	}

	idle := domain.Session{ID: "s-idle", WorkspaceID: "ws-1", Status: domain.ExecutionCompleted}
	v.Model.Details["s-idle"] = domain.SessionDetail{
		Session:  idle,
		Requests: []domain.PendingRequest{{ID: "req-1", State: "pending"}},
	}
	if v.canMigrateSession(idle) {
		t.Fatal("expected session with pending request to be ineligible for migration")
	}

	v.Model.Details["s-idle"] = domain.SessionDetail{
		Session: idle,
		Works:   []domain.WorkActivity{{ID: "work-1", State: "running"}},
	}
	if v.canMigrateSession(idle) {
		t.Fatal("expected session with active background work to be ineligible for migration")
	}

	v.Model.Details["s-idle"] = domain.SessionDetail{Session: idle}
	if !v.canMigrateSession(idle) {
		t.Fatal("expected idle session without pending requests/work to be eligible for migration")
	}
}
