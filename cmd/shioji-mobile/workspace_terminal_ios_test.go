package main

import (
	"testing"

	"shioji/internal/domain"
	"shioji/internal/mobileclient"
)

func TestWorkspaceListCommandsIncludeOpenTerminal(t *testing.T) {
	root := newTestPoolApp(t)
	dev := attachTestPoolDevice(root, "dev-a", "Mac Studio", true)
	dev.model.Snapshot.Workspaces = []domain.Workspace{
		{
			ID:       "ws-1",
			DeviceID: "dev-a",
			Name:     "Shioji",
			Folders:  []string{"/Users/alice/work/shioji", "/Users/alice/work/docs"},
		},
	}
	root.sessionCatalogs = map[string]mobileclient.DeviceCatalog{
		"dev-a": {Snapshot: dev.model.Snapshot},
	}

	commands := root.workspaceListCommands(mobileclient.WorkspaceLocation{
		DeviceID:    "dev-a",
		WorkspaceID: "ws-1",
	})
	var found *contextMenuCommand
	for i := range commands {
		if commands[i].ID == workspaceTerminalAction {
			found = &commands[i]
			break
		}
	}
	if found == nil {
		t.Fatalf("expected %q command in workspaceListCommands, got %+v", workspaceTerminalAction, commands)
	}
	if found.Title != "打开终端" || found.Symbol != "terminal" {
		t.Fatalf("unexpected terminal command metadata: %+v", *found)
	}
	if found.Disabled {
		t.Fatal("expected workspace terminal command to be enabled")
	}
	if got := workspacePrimaryFolder(dev.model.Snapshot.Workspaces[0]); got != "/Users/alice/work/shioji" {
		t.Fatalf("workspacePrimaryFolder = %q, want /Users/alice/work/shioji", got)
	}
}

func TestMobileTerminalNavHeaderDisplaysWorkspaceWorkdir(t *testing.T) {
	s := &mobileTerminalSession{
		device:  "Mac Studio",
		workdir: "/Users/alice/work/shioji/",
		route:   "Tailnet",
	}

	compact := s.navHeader(mobileTerminalConnected, "Worker PTY", "")
	if compact.title != "Mac Studio · shioji" {
		t.Fatalf("compact title = %q, want %q", compact.title, "Mac Studio · shioji")
	}
	if compact.subtitle != "Tailnet" {
		t.Fatalf("compact subtitle = %q, want Tailnet", compact.subtitle)
	}

	s.showTitleDetail = true
	detail := s.navHeader(mobileTerminalConnected, "Worker PTY", "")
	if detail.title != "/Users/alice/work/shioji/" {
		t.Fatalf("detail title without OSC = %q, want workdir", detail.title)
	}
	if detail.subtitle != "Tailnet · Worker PTY" {
		t.Fatalf("detail subtitle = %q, want %q", detail.subtitle, "Tailnet · Worker PTY")
	}

	withOSC := s.navHeader(mobileTerminalConnected, "Worker PTY", "zsh — shioji")
	if withOSC.title != "zsh — shioji" {
		t.Fatalf("detail title with OSC = %q, want %q", withOSC.title, "zsh — shioji")
	}
}
