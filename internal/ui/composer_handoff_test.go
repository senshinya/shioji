package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
)

func TestSessionPermissionMenuAfterHomeSend(t *testing.T) {
	v, ui, job := sendFixture(t, true, func(m *app.Model) {
		m.Readiness.Permissions = []string{"read-only", "default", "auto-approve", "yolo"}
	})
	ui.Advance(time.Second)
	for _, label := range []string{"权限", "运行配置"} {
		button, ok := ui.Find(label)
		if !ok {
			t.Fatal("missing composer control", label)
		}
		ui.ClickAt(button.Center())
		ui.Advance(400 * time.Millisecond)
		if ui.HasText("菜单选项") || ui.HasText("运行配置菜单") {
			t.Fatal("opened a configuration menu before the worker assigned a session", label)
		}
	}
	id := acceptSend(t, v, job, true)
	ui.Advance(time.Second)
	click := func(label string) {
		t.Helper()
		if err := ui.Click(label); err != nil {
			t.Fatal(err, ui.Texts())
		}
		ui.Advance(400 * time.Millisecond)
	}
	click("权限")
	click("自动批准")
	if !ui.HasExactText("自动批准") {
		t.Error("composer still shows the old permission")
	}
	click("权限")
	saveNativeSkillImage(t, ui, "permission.png")
	if !ui.Checked("自动批准") || ui.Checked("只读") || ui.Checked("默认权限") {
		t.Errorf("reopened menu did not retain the selection: %+v", v.Model.Config())
	}
	ui.Key(0, n.KeyEscape)
	ui.Advance(400 * time.Millisecond)

	m := v.Model
	session := m.Details[id].Session
	session.Status = domain.ExecutionCompleted
	session.Revision++
	if err := m.ApplyEvent(domain.Event{Sequence: m.Sequence + 1, SessionID: id, Session: &session}); err != nil {
		t.Fatal(err)
	}
	v.Sync()
	ui.Advance(time.Second)
	in := sendFromFixture(t, v, ui).Input.(domain.Submission)
	if in.SessionID != id || in.Config.Permission != "auto-approve" {
		t.Fatalf("next turn used the wrong configuration: %+v", in)
	}
}

func TestRunMenuAfterHomeSend(t *testing.T) {
	v, ui, job := sendFixture(t, true, func(m *app.Model) {
		m.Readiness.Models = append(m.Readiness.Models, domain.Model{ID: "other", Name: "Other model"})
	})
	acceptSend(t, v, job, true)
	ui.Advance(time.Second)
	for _, label := range []string{"运行配置", "模型", "Other model"} {
		if err := ui.Click(label); err != nil {
			t.Fatal(err, ui.Texts())
		}
		ui.Advance(400 * time.Millisecond)
	}
	if got := v.Model.Config().Model; got != "other" {
		t.Fatalf("new session retained the previous model %q", got)
	}
}

func TestDraftAttachmentsAfterHomeSend(t *testing.T) {
	v, ui, job := sendFixture(t, true)
	acceptSend(t, v, job, true)
	ui.Advance(time.Second)
	m := v.Model
	key := m.DraftKey()
	v.rememberQuoteExcerpt("quote", "quoted text")
	m.Attachments[key] = []app.DraftAttachment{
		{Ready: true, WorkspaceID: m.WorkspaceID, Attachment: domain.Attachment{ID: "quote", Kind: domain.QuotedExcerptResource, SourcePath: "item:one", Name: "quote.txt"}},
		{Ready: true, WorkspaceID: m.WorkspaceID, Attachment: domain.Attachment{ID: "file", Name: "example.txt"}},
		{WorkspaceID: m.WorkspaceID, Attachment: domain.Attachment{ID: "remote", Name: "remote.bin", Kind: domain.PathAttachmentResource}},
	}
	v.Sync()
	ui.Advance(time.Second)
	for _, label := range []string{"引用回复片段", "example.txt", "远程附件上传"} {
		if !ui.HasText(label) {
			t.Error("new draft is missing", label)
		}
	}
}

func TestSuggestionsAfterHomeSend(t *testing.T) {
	v, ui, job := sendFixture(t, true)
	id := acceptSend(t, v, job, true)
	ui.Advance(time.Second)
	m := v.Model
	session := m.Details[id].Session
	session.Status = domain.ExecutionCompleted
	session.Revision++
	if err := m.ApplyEvent(domain.Event{Sequence: m.Sequence + 1, SessionID: id, Session: &session}); err != nil {
		t.Fatal(err)
	}
	m.PromptSuggestions = map[string]string{id: "follow up"}
	v.Sync()
	ui.Advance(time.Second)
	if err := ui.Click("按 Tab 采纳建议"); err != nil {
		t.Fatal(err)
	}
	if got := m.Drafts[m.DraftKey()]; got != "follow up" {
		t.Fatalf("suggestion went to wrong draft: %q", got)
	}
}

func TestSlashMenuAfterHomeSend(t *testing.T) {
	v, ui, job := sendFixture(t, true)
	acceptSend(t, v, job, true)
	v.Model.WorkerMinor = 11
	v.Sync()
	ui.Advance(time.Second)
	if err := ui.Click("消息输入"); err != nil {
		t.Fatal(err)
	}
	ui.Type("/bt")
	ui.Advance(time.Second)
	if !ui.HasText("/btw") {
		t.Fatal("slash menu did not follow new draft", ui.Texts())
	}
}

func TestRetryNoticeAfterHomeSend(t *testing.T) {
	v, ui, job := sendFixture(t, true)
	id := acceptSend(t, v, job, true)
	ui.Advance(time.Second)
	m := v.Model
	detail := m.Details[id]
	detail.Session.HarnessID = "antigravity"
	detail.Turns = []domain.Turn{{ID: "failure", Order: 1, Status: domain.ExecutionCompleted}}
	detail.Items = append(detail.Items, domain.Item{ID: "region", TurnID: "failure", Kind: "assistant", Final: true, Text: "\n⚠ FAILED_PRECONDITION (code 400): User location is not supported for the API use.\n"})
	m.Details[id] = detail
	v.Sync()
	ui.Advance(time.Second)
	if !ui.HasText("当前地区不支持使用此 API") {
		t.Fatal("missing notice in the new session")
	}
}

func TestFileDropAndPasteAfterHomeSend(t *testing.T) {
	v, ui, job := sendFixture(t, true)
	acceptSend(t, v, job, true)
	dir := t.TempDir()
	v.StatePath = filepath.Join(dir, "client.json")
	v.Model.WorkerMinor = 6
	v.Sync()
	ui.Advance(time.Second)
	path := filepath.Join(dir, "dropped.txt")
	if err := os.WriteFile(path, []byte("hello"), 0600); err != nil {
		t.Fatal(err)
	}
	box, _ := ui.Find("消息输入")
	if !ui.DropFiles(box.Center(), path) {
		t.Fatal("drop was not accepted")
	}
	key := v.Model.DraftKey()
	if !v.preparingAttachments(key) && len(v.Model.Attachments[key]) == 0 {
		t.Error("drop missed the session draft")
	}
	orig := clipboardReadFiles
	clipboardReadFiles = func() ([]string, error) { return nil, nil }
	defer func() { clipboardReadFiles = orig }()
	if err := ui.Click("消息输入"); err != nil {
		t.Fatal(err)
	}
	ui.SetClipboard(strings.Repeat("line\n", domain.LargePasteLineLimit))
	ui.Key(n.Cmd, n.KeyV)
	waitNative(t, ui, func() bool {
		v.Sync()
		for _, n := range v.attachmentPreparing {
			if n > 0 {
				return false
			}
		}
		return true
	})
	if got := len(v.Model.Attachments[key]); got != 2 {
		t.Fatalf("session has %d attachments after drop and paste", got)
	}
}

func TestLivePromptSuggestionKeyboard(t *testing.T) {
	for _, key := range []n.Key{n.KeyEscape, n.KeyTab} {
		v, ui, job := sendFixture(t, true)
		id := acceptSend(t, v, job, true)
		ui.Advance(time.Second)
		m := v.Model
		session := m.Details[id].Session
		session.Status = domain.ExecutionCompleted
		ui.SetWindowActive(false)
		session.Completion = &domain.ReplyCompletion{TurnID: "turn"}
		session.Revision++
		for _, e := range []domain.Event{
			{Type: "item.upsert", Item: &domain.Item{ID: "reply", TurnID: "turn", Kind: "assistant", Text: "A tree rotation changes which node is the parent while preserving the in-order sequence.", Final: true}},
			{Type: "turn", Session: &session, Turn: &domain.Turn{ID: "turn", Status: domain.ExecutionCompleted}},
			{Type: "prompt.suggestion", SuggestionTurnID: "turn", PromptSuggestion: "再举个例子说明一下"},
		} {
			if e.Type == "prompt.suggestion" {
				v.Sync()
				ui.Advance(time.Second)
			}
			e.SessionID = id
			e.Sequence = m.Sequence + 1
			if err := m.ApplyEvent(e); err != nil {
				t.Fatal(err)
			}
		}
		v.Sync()
		ui.Advance(time.Second)
		saveNativeSkillImage(t, ui, "prompt-composer.png")
		// Inspect the end of the prediction, past the shorter default
		// placeholder and away from the caret and the Tab badge.
		line := v.inputBounds
		line.X += 66
		line.W = 12
		line.H = 22
		if _, _, ok := testInkHorizontalMargins(ui.Image(), line, 1); !ok {
			t.Fatalf("prediction has no visible ink after send: %+v", line)
		}
		if m.PromptSuggestions[id] == "" {
			t.Fatal("live event missing")
		}
		ui.SetWindowActive(true)
		if err := ui.Click("消息输入"); err != nil {
			t.Fatal(err)
		}
		ui.Key(0, key)
		ui.Advance(time.Second)
		want := ""
		if key == n.KeyTab {
			want = "再举个例子说明一下"
			saveNativeSkillImage(t, ui, "prompt-accepted.png")
		}
		if m.PromptSuggestions[id] != "" || m.Drafts[m.DraftKey()] != want || m.HasPendingInput() {
			t.Fatalf("key %v left suggestion %q draft %q", key, m.PromptSuggestions[id], m.Drafts[m.DraftKey()])
		}
	}
}

func TestPromptSuggestionSetting(t *testing.T) {
	m := layoutModel()
	m.PromptSuggestions = map[string]string{"s": "继续"}
	s := NewSettings(New(m, nil, ""))
	s.selectPage("conversation")
	ui := n.NewTester(s.View, 968, 756)
	ui.Advance(time.Second)
	if m.Preferences.DisablePromptSuggestions {
		t.Fatal("must default on")
	}
	saveNativeSkillImage(t, ui, "prompt-preferences.png")
	if err := ui.Click("输入预测开关"); err != nil {
		t.Fatal(err)
	}
	if !m.Preferences.DisablePromptSuggestions || len(m.PromptSuggestions) != 0 {
		t.Fatal("opt out did not clear suggestions")
	}
}
