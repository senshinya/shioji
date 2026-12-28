//go:build ios || android

package main

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/domain"
)

func mobileSuggestionFixture(t *testing.T) (*mobileApp, *n.Tester) {
	t.Helper()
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
	t.Cleanup(ui.Close)
	ui.SetWindowActive(false)
	a.refresh()
	ui.Frame()
	ui.Advance(time.Second)
	initial, ok := ui.Find("消息")
	if !ok {
		t.Fatal("missing composer")
	}
	if err := m.ApplyEvent(domain.Event{Type: "prompt.suggestion", Sequence: 1, SessionID: sid, SuggestionTurnID: "t", PromptSuggestion: "补充回归测试"}); err != nil {
		t.Fatal(err)
	}
	a.refresh()
	ui.Advance(time.Second)
	if field, ok := ui.Find("消息"); !ok || field != initial {
		t.Fatalf("suggestion moved the editor: %v -> %v", initial, field)
	}
	ui.SetWindowActive(true)
	return a, ui
}

func TestMobilePromptSuggestionFillsDraftOnce(t *testing.T) {
	a, ui := mobileSuggestionFixture(t)
	m, sid := a.model, a.model.SessionID
	if err := ui.Click("填入建议：补充回归测试"); err != nil {
		t.Fatal(err)
	}
	ui.Advance(time.Second)
	if m.Drafts[m.DraftKey()] != "补充回归测试" || m.PromptSuggestions[sid] != "" || m.HasPendingInput() {
		t.Fatal("tap must only fill the active draft", m.Drafts, m.PromptSuggestions)
	}
}

func TestMobilePromptSuggestionSpace(t *testing.T) {
	a, ui := mobileSuggestionFixture(t)
	m, key := a.model, a.model.DraftKey()
	if !ui.HasText("空格") || m.Drafts[key] != "" {
		t.Fatal("prediction should only be a placeholder")
	}
	if err := ui.Focus("消息"); err != nil {
		t.Fatal(err)
	}
	ui.Advance(time.Second)
	// Hardware keyboards send keydown and then the same text commit as software keyboards.
	ui.Key(0, n.KeySpace)
	ui.Type(" ")
	if m.Drafts[key] != "补充回归测试" || m.HasPendingInput() || ui.HasText("空格") || m.PromptSuggestions["s"] != "" {
		t.Fatalf("space must accept exactly once without sending: %q", m.Drafts[key])
	}
	ui.Type(" 继续")
	if m.Drafts[key] != "补充回归测试 继续" {
		t.Fatalf("typing did not continue at the end: %q", m.Drafts[key])
	}
}

func TestMobilePromptSuggestionComposition(t *testing.T) {
	a, ui := mobileSuggestionFixture(t)
	if err := ui.Focus("消息"); err != nil {
		t.Fatal(err)
	}
	ui.Compose("ni", 2)
	ui.Key(0, n.KeySpace)
	if ui.HasText("空格") || a.model.Drafts[a.model.DraftKey()] != "" {
		t.Fatal("prediction interfered with marked text")
	}
	ui.Type("你")
	ui.Type(" ")
	if got := a.model.Drafts[a.model.DraftKey()]; got != "你 " {
		t.Fatalf("expected a literal space after IME commit, got %q", got)
	}
}

func TestMobilePromptSuggestionDisabled(t *testing.T) {
	a, ui := mobileSuggestionFixture(t)
	if err := ui.Focus("消息"); err != nil {
		t.Fatal(err)
	}
	a.model.Preferences.DisablePromptSuggestions = true
	a.refresh()
	ui.Frame()
	ui.Type(" ")
	if ui.HasText("空格") || a.model.Drafts[a.model.DraftKey()] != " " {
		t.Fatal("disabled prediction consumed space")
	}
}

func TestMobilePromptSuggestionSoftSpaceUndo(t *testing.T) {
	a, ui := mobileSuggestionFixture(t)
	if err := ui.Focus("消息"); err != nil {
		t.Fatal(err)
	}
	m, key := a.model, a.model.DraftKey()
	const long = "补上网络断开后重新连接的回归测试，并记录 iPhone 和 iPad 上的结果。"
	m.PromptSuggestions["s"] = long
	a.refresh()
	ui.Frame()
	ui.Type(" ")
	if m.Drafts[key] != long || !ui.Focused("消息") {
		t.Fatalf("soft space did not fill the whole draft and keep focus: %q", m.Drafts[key])
	}
	if !ui.Command("undo") || m.Drafts[key] != "" || ui.HasText("空格") {
		t.Fatalf("undo should leave an empty draft without a space or prediction: %q", m.Drafts[key])
	}
}

func TestMobilePromptSuggestionIgnoresStaleEditor(t *testing.T) {
	a, ui := mobileSuggestionFixture(t)
	m := a.model
	if err := ui.Focus("消息"); err != nil {
		t.Fatal(err)
	}
	m.SessionID = "next"
	m.Drafts[m.DraftKey()] = "已有草稿"
	ui.Type(" ")
	if m.Drafts["session:s"] != "" || m.Drafts[m.DraftKey()] != "已有草稿" || m.PromptSuggestions["s"] == "" {
		t.Fatal("departing editor consumed a suggestion or changed drafts")
	}
}
