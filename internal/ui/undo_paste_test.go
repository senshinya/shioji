package ui

import (
	"path/filepath"
	"shioji/internal/app"
	"shioji/internal/domain"
	"strings"
	"testing"
	"time"

	n "github.com/egoist/mygo/ui"
)

func TestIsLargeClipboardTextThresholds(t *testing.T) {
	if domain.IsLargeClipboardText("short text") {
		t.Fatal("short text should not trigger large paste")
	}
	if !domain.IsLargeClipboardText(strings.Repeat("a", domain.LargePasteByteLimit)) {
		t.Fatal("byte threshold should trigger large paste")
	}
	if !domain.IsLargeClipboardText(strings.Repeat("line\n", domain.LargePasteLineLimit)) {
		t.Fatal("line threshold should trigger large paste")
	}
}

func TestLargeClipboardPasteConvertsToAttachmentAndPlainBypassWorks(t *testing.T) {
	origFiles := clipboardReadFiles
	clipboardReadFiles = func() ([]string, error) { return nil, nil }
	defer func() { clipboardReadFiles = origFiles }()

	m := layoutModel()
	m.WorkerMinor = 68
	v := New(m, app.NewController(""), filepath.Join(t.TempDir(), "client.json"))
	defer v.Saver.Close()

	large := strings.Repeat("0123456789\n", 450)
	// Plain bypass returns false so richtext pastes inline.
	v.pastePlainOnce = true
	if v.pasteAttachments("session:s", large) {
		t.Fatal("plain bypass should let richtext paste inline")
	}
	if v.pastePlainOnce {
		t.Fatal("pastePlainOnce should be consumed")
	}

	// Normal paste of large text converts to attachment.
	if !v.pasteAttachments("session:s", large) {
		t.Fatal("large text paste should be intercepted and converted to attachment")
	}
	select {
	case update := <-v.Controller.Updates:
		update(m)
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for large paste attachment staging")
	}
	atts := m.Attachments["session:s"]
	if len(atts) != 1 || atts[0].Attachment.Name != "粘贴文本.txt" || atts[0].Attachment.Size != int64(len(large)) {
		t.Fatalf("expected staged 粘贴文本.txt attachment, got %+v", atts)
	}
}

func TestArchiveFocusContinuityAndUndoToast(t *testing.T) {
	m := layoutModel()
	m.Snapshot.Sessions = []domain.Session{
		{ID: "s1", WorkspaceID: "w", Title: "会话一"},
		{ID: "s2", WorkspaceID: "w", Title: "会话二"},
		{ID: "s3", WorkspaceID: "w", Title: "会话三"},
	}
	m.SessionID = "s2"
	m.WorkspaceID = "w"
	v := New(m, nil, "")
	v.lastVisibleSessions = []app.SessionLocation{
		{DeviceID: m.Snapshot.DeviceID, WorkspaceID: "w", SessionID: "s1"},
		{DeviceID: m.Snapshot.DeviceID, WorkspaceID: "w", SessionID: "s2"},
		{DeviceID: m.Snapshot.DeviceID, WorkspaceID: "w", SessionID: "s3"},
	}

	// Archiving middle session focuses next session (s3).
	v.selectAdjacentAfterArchive("s2")
	if m.SessionID != "s3" {
		t.Fatalf("expected focus to move to next session s3, got %q", m.SessionID)
	}

	// Archiving last session focuses previous session (s1 when s2 is archived).
	m.Snapshot.Sessions[1].Archived = true
	v.selectAdjacentAfterArchive("s3")
	if m.SessionID != "s1" {
		t.Fatalf("expected focus to fall back to previous session s1, got %q", m.SessionID)
	}

	// Archiving last remaining session returns to home (empty SessionID).
	m.Snapshot.Sessions[2].Archived = true
	v.selectAdjacentAfterArchive("s1")
	if m.SessionID != "" {
		t.Fatalf("expected focus to return to home when no sessions remain, got %q", m.SessionID)
	}

	// Undo toast renders and expires after 5s when not hovered.
	v.showUndoUnpin(domain.Session{ID: "s1", WorkspaceID: "w", Title: "会话一"}, app.SessionLocation{WorkspaceID: "w", SessionID: "s1"})
	ui := n.NewTester(v.View, 1200, 800)
	v.Sync()
	ui.Frame()
	if v.undoToast == nil {
		t.Fatal("expected undo toast active")
	}
	ui.Advance(6 * time.Second)
	if v.undoToast != nil {
		t.Fatal("expected undo toast to expire after 5 seconds")
	}
}
