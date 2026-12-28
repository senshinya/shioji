package ui

import (
	"testing"
	"time"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/domain"
)

func TestComposerSkillLookupStartsOnTriggerAndReusesSameContext(t *testing.T) {
	v, ui := referenceComposer(t)
	feedbackClick(t, ui, "消息输入")
	ui.Type("/rev")
	ui.Frame()
	if state := v.fileMention; state == nil || state.phase == mentionWaiting {
		t.Error("Skill discovery still waiting for a typing pause")
	}
	waitNative(t, ui, func() bool { return ui.HasText("review-tree") })
	ui.Key(0, n.KeyEscape)
	for range len("/rev") {
		ui.Key(0, n.KeyBackspace)
	}
	ui.Type("/review-tree")
	ui.Frame()
	if state := v.fileMention; state == nil || len(state.skills) != 1 || state.skills[0].Name != "review-tree" {
		t.Fatal("reopening the same catalog waits for another device read")
	}
	ui.Key(0, n.KeyEnter)
	waitNative(t, ui, func() bool { return len(v.Model.DraftSkills["home"]) == 1 })
	if !ui.Focused("消息输入") || len(v.Model.Pending) != 0 {
		t.Fatal("Skill selection moved focus or sent the draft")
	}
}

func TestComposerFileResultsNarrowOnInput(t *testing.T) {
	v, ui := referenceComposer(t)
	feedbackClick(t, ui, "消息输入")
	ui.Type("@rot")
	waitNative(t, ui, func() bool { return ui.HasText("rotate_test.go") })
	ui.Type("ate_t")
	ui.Frame()
	if state := v.fileMention; state == nil || len(state.results.Files) != 1 || state.results.Files[0].Path != "rotate_test.go" {
		t.Fatal("narrowing the query still depends on another worker round trip")
	}
	ui.Key(0, n.KeyEnter)
	waitNative(t, ui, func() bool { return len(v.Model.Attachments["home"]) == 1 })
	if name := v.Model.Attachments["home"][0].Attachment.Name; name != "rotate_test.go" {
		t.Fatal(name)
	}
}

func TestComposerSessionCandidatesDoNotWaitForFilesOrCrossDevices(t *testing.T) {
	v, ui := referenceComposer(t)
	m := v.Model
	m.Snapshot.Workspaces = append(m.Snapshot.Workspaces, domain.Workspace{ID: "foreign", DeviceID: "another-device"}, domain.Workspace{ID: "archived", DeviceID: m.LocalDeviceID, Archived: true})
	m.Snapshot.Sessions = []domain.Session{
		{ID: "match", WorkspaceID: m.WorkspaceID, Title: "查找本机"},
		{ID: "other", WorkspaceID: "foreign", Title: "查找另一台设备"},
		{ID: "archive", WorkspaceID: "archived", Title: "查找归档"},
		{ID: "hidden", WorkspaceID: m.WorkspaceID, Title: "查找隐藏", Archived: true},
	}
	feedbackClick(t, ui, "消息输入")
	ui.Type("@查找")
	ui.Frame()
	state := v.fileMention
	if state == nil || len(state.sessions) != 1 || state.sessions[0].SessionID != "match" {
		t.Fatal("expected only current device matches in the input frame")
	}
	ui.Key(0, n.KeyEscape)
	ui.Advance(time.Second)
	if v.fileMention != nil && v.fileMention.phase != mentionDismissed {
		t.Fatal("late file results reopened the menu")
	}
}

func TestComposerKeepsKeyboardSessionChoiceWhenFilesArrive(t *testing.T) {
	v, ui := referenceComposer(t)
	m := v.Model
	m.Snapshot.Sessions = []domain.Session{
		{ID: "one", WorkspaceID: m.WorkspaceID, Title: "rotate first"},
		{ID: "two", WorkspaceID: m.WorkspaceID, Title: "rotate second"},
	}
	feedbackClick(t, ui, "消息输入")
	ui.Type("@rot")
	ui.Key(0, n.KeyDown)
	state := v.fileMention
	if state == nil || state.selected != 1 || len(state.results.Files) != 0 || len(state.sessions) != 2 {
		t.Fatal("expected two session candidates while the file search is pending")
	}
	selected := state.sessions[1].SessionID
	waitNative(t, ui, func() bool { return len(state.results.Files) == 2 })
	index := state.selected - len(state.results.Files)
	if index < 0 || index >= len(state.sessions) || state.sessions[index].SessionID != selected {
		t.Fatal("file response moved the keyboard highlight to a different reference")
	}
}
