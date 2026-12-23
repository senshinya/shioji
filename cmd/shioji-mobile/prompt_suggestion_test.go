//go:build ios || android

package main

import (
	n "github.com/egoist/mygo/ui"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"shioji/internal/app"
	"shioji/internal/domain"
)

func TestMobilePromptSuggestionFillsDraftOnce(t *testing.T) {
	m := app.NewModel()
	m.Connected = true
	m.SessionID, m.WorkspaceID = "s", "w"
	sid := m.SessionID
	session := domain.Session{ID: sid, WorkspaceID: "w", ThreadID: "th", Status: domain.ExecutionCompleted, Completion: &domain.ReplyCompletion{TurnID: "t", HistoryRef: "th"}}
	m.Snapshot = domain.Snapshot{DeviceID: "dev", Workspaces: []domain.Workspace{{ID: "w", DeviceID: "dev"}}, Sessions: []domain.Session{session}}
	m.Details[sid] = domain.SessionDetail{Session: session, HistoryLoaded: true}
	w := &mygo.Window{}
	a := &mobileApp{mobileShared: newMobileShared(), model: m, controller: app.NewController(""), history: make(map[string]*mobileTranscriptList)}
	a.chat = w
	a.windows[w] = true
	a.stateWriter = app.NewStateWriter(filepath.Join(t.TempDir(), "state.json"))
	t.Cleanup(a.stateWriter.Close)
	ui := n.NewTester(func() { a.conversation(w, false) }, 390, 810)
	ui.SetWindowActive(false)
	a.refresh()
	ui.Frame()
	ui.Advance(time.Second)
	if err := m.ApplyEvent(domain.Event{Type: "prompt.suggestion", Sequence: 1, SessionID: sid, SuggestionTurnID: "t", PromptSuggestion: "补充回归测试"}); err != nil {
		t.Fatal(err)
	}
	a.refresh()
	ui.Advance(time.Second)
	if err := ui.Click("填入建议：补充回归测试"); err != nil {
		t.Fatal(err)
	}
	ui.Advance(time.Second)
	if m.Drafts[m.DraftKey()] != "补充回归测试" || m.PromptSuggestions[sid] != "" || m.HasPendingInput() {
		t.Fatal("tap must only fill the active draft", m.Drafts, m.PromptSuggestions)
	}
}
