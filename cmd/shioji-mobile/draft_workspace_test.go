//go:build ios || android

package main

import (
	"testing"

	"github.com/egoist/mygo"

	"shioji/internal/app"
	"shioji/internal/domain"
)

func TestDraftWorkspaceReceipt(t *testing.T) {
	a := &mobileApp{mobileShared: newMobileShared(), model: app.NewModel()}
	a.preview = true
	a.draftPage = &mygo.Window{}
	a.windows[a.draftPage] = true
	a.draftOwner = a
	a.endpoint.DeviceID = "source"
	a.model.Snapshot.DeviceID = "source"
	a.model.WorkspaceID = "before"
	a.model.Drafts["home"] = "original prompt"
	a.model.GitDrafts["before"] = domain.GitChoice{Branch: "feature", NewWorktree: true}
	other := &mobileApp{mobileShared: a.mobileShared, owner: a, model: app.NewModel()}
	other.endpoint.DeviceID = "other"
	other.model.Snapshot.DeviceID = "other"
	other.model.Drafts["home"] = "other prompt"
	a.poolDevices["source"] = a
	a.poolDevices["other"] = other
	a.focusedDeviceID = "source"
	picker := a.draftPicker(a.draftPage, nil)
	ws := domain.Workspace{ID: "created", DeviceID: "other", Name: "Project", Folders: []string{"/srv/project"}}
	if err := picker.created(a, ws); err == nil {
		t.Fatal("accepted another device's receipt")
	}
	for _, invalidate := range []func(*draftWorkspacePicker){
		func(p *draftWorkspacePicker) { p.dismissed = true },
		func(p *draftWorkspacePicker) { p.parent = &mygo.Window{} },
		func(p *draftWorkspacePicker) { p.workspace = "stale" },
	} {
		stale := *picker
		invalidate(&stale)
		if err := stale.created(other, ws); err != nil {
			t.Fatal(err)
		}
		if a.draftOwner != a || a.model.WorkspaceID != "before" || other.model.WorkspaceID != "" {
			t.Fatal("stale creation changed draft selection")
		}
	}
	if err := picker.created(other, ws); err != nil {
		t.Fatal(err)
	}
	if a.draftOwner != other || other.model.WorkspaceID != ws.ID || other.workspace(ws.ID).DeviceID != "other" {
		t.Fatal("did not select acknowledged workspace on owner")
	}
	if a.model.Drafts["home"] != "original prompt" || other.model.Drafts["home"] != "other prompt" || !a.model.GitDrafts["before"].NewWorktree || other.model.GitDrafts[ws.ID].NewWorktree {
		t.Fatal("draft or branch state leaked between devices")
	}
	if a.focusedDeviceID != "source" || a.model.SessionID != "" || other.model.SessionID != "" {
		t.Fatal("workspace creation opened a session or changed list focus")
	}
}
