package ui

import (
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/transport"
)

func TestResolveDefaultTerminalBundleID(t *testing.T) {
	allInstalled := func(string) bool { return true }

	// User set iTerm2 as default terminal (com.apple.terminal.shell-script).
	got := resolveDefaultTerminalBundleID(func(uti string, role uint32) string {
		if uti == "com.apple.terminal.shell-script" && role == lsRolesShell {
			return "com.googlecode.iterm2"
		}
		return ""
	}, allInstalled)
	if got != "com.googlecode.iterm2" {
		t.Fatalf("got %q, want com.googlecode.iterm2", got)
	}

	// Shell role takes precedence over All role, and uninstalled handlers are skipped.
	got = resolveDefaultTerminalBundleID(func(uti string, role uint32) string {
		if uti == "com.apple.terminal.shell-script" && role == lsRolesShell {
			return "com.removed.terminal"
		}
		if uti == "public.unix-executable" && role == lsRolesShell {
			return "io.appmakes.otty"
		}
		return "com.apple.Terminal"
	}, func(id string) bool {
		return id != "com.removed.terminal"
	})
	if got != "io.appmakes.otty" {
		t.Fatalf("got %q, want io.appmakes.otty", got)
	}

	// Falls back to lsRolesAll when Shell role returns nothing.
	got = resolveDefaultTerminalBundleID(func(uti string, role uint32) string {
		if uti == "com.apple.terminal.shell-script" && role == lsRolesAll {
			return "dev.warp.Warp-Stable"
		}
		return ""
	}, allInstalled)
	if got != "dev.warp.Warp-Stable" {
		t.Fatalf("got %q, want dev.warp.Warp-Stable", got)
	}

	// Falls back to com.apple.Terminal when nothing is configured or installed.
	got = resolveDefaultTerminalBundleID(func(string, uint32) string {
		return "com.missing.app"
	}, func(string) bool { return false })
	if got != fallbackMacOSTerminalBundleID {
		t.Fatalf("got %q, want %q", got, fallbackMacOSTerminalBundleID)
	}
}

func TestLocalSystemTerminalCommandUsesResolvedDefaultTerminal(t *testing.T) {
	dir := t.TempDir()
	wantBundle := defaultLocalTerminalBundleID()
	if wantBundle == "" {
		t.Fatal("defaultLocalTerminalBundleID returned empty string")
	}
	t.Logf("resolved default terminal bundle ID: %s", wantBundle)
	name, args, err := localSystemTerminalCommand(dir)
	if err != nil {
		t.Fatalf("localSystemTerminalCommand(%q) error = %v", dir, err)
	}
	wantAbs, err := filepath.Abs(dir)
	if err != nil {
		t.Fatal(err)
	}
	if name != "/usr/bin/open" {
		t.Fatalf("command = %q, want /usr/bin/open", name)
	}
	wantArgs := []string{"-b", wantBundle, wantAbs}
	if !reflect.DeepEqual(args, wantArgs) {
		t.Fatalf("args = %v, want %v", args, wantArgs)
	}

	if _, _, err := localSystemTerminalCommand(filepath.Join(dir, "does-not-exist")); err == nil {
		t.Fatal("expected missing directory to return an error")
	}
}

func TestSidebarWorkspaceContextMenuOpensSystemTerminalForLocalWorkspace(t *testing.T) {
	localDir := t.TempDir()
	m := layoutModel()
	m.LocalDeviceID = "local-dev"
	m.ApplyDeviceUpdate("local", func(p *app.Model) {
		p.Connected = true
		p.WorkerMinor = 66
		p.ApplySnapshot(domain.Snapshot{
			DeviceID: "local-dev",
			Workspaces: []domain.Workspace{
				{ID: "w-local", DeviceID: "local-dev", Name: "LocalRepo", Folders: []string{localDir, filepath.Join(localDir, "extra")}},
			},
		})
	})
	m.WorkspaceID = "w-local"
	m.RefreshDevices()

	v := New(m, nil, "")
	opened := make(chan string, 1)
	v.localTerminalOpener = func(dir string) error {
		opened <- dir
		return nil
	}

	ui := n.NewTester(v.View, 1440, 900)
	if err := ui.RightClick("LocalRepo"); err != nil {
		t.Fatal(err)
	}
	if err := ui.ChooseMenuItem("打开终端"); err != nil {
		t.Fatal(err)
	}

	select {
	case got := <-opened:
		if got != localDir {
			t.Fatalf("local terminal opened %q, want %q", got, localDir)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for local terminal opener")
	}

	if v.remoteTerminal != nil {
		t.Fatal("local workspace should not open Shioji remote terminal")
	}
}

func TestSidebarWorkspaceContextMenuOpensShiojiTerminalForRemoteWorkspace(t *testing.T) {
	m := layoutModel()
	m.LocalDeviceID = "local-dev"
	m.Connections = []app.DeviceConnection{
		(app.DeviceConnection{
			ID:       "remote-1",
			Name:     "BuildBox",
			DeviceID: "dev-remote-1",
			SSH:      transport.SSH{Target: "alice@buildbox.local"},
		}).Normalized(),
	}
	m.ApplyDeviceUpdate("local", func(p *app.Model) {
		p.Connected = true
		p.WorkerMinor = 66
		p.ApplySnapshot(domain.Snapshot{DeviceID: "local-dev"})
	})
	m.ApplyDeviceUpdate("remote-1", func(p *app.Model) {
		p.Connected = true
		p.WorkerMinor = 66
		p.ApplySnapshot(domain.Snapshot{
			DeviceID: "dev-remote-1",
			Workspaces: []domain.Workspace{
				{ID: "w-remote", DeviceID: "dev-remote-1", Name: "RemoteRepo", Folders: []string{"/srv/remote/repo", "/srv/remote/docs"}},
			},
		})
	})
	m.WorkspaceID = "w-remote"
	m.RefreshDevices()

	v := New(m, nil, "")
	localCalled := make(chan string, 1)
	v.localTerminalOpener = func(dir string) error {
		localCalled <- dir
		return nil
	}
	rt := v.ensureRemoteTerminal()
	rt.noNativeWindow = true
	h := &remoteTerminalHarness{}
	rt.opener = func(params remoteTerminalOpenParams) (remoteTerminalBackend, app.RemoteTerminalRoute, error) {
		h.mu.Lock()
		h.calls = append(h.calls, params)
		b := &fakeRemoteTerminalBackend{}
		h.backends = append(h.backends, b)
		h.mu.Unlock()
		return b, app.RemoteTerminalRoute{
			ConnectionID: params.ConnectionID,
			DeviceID:     params.DeviceID,
			DeviceName:   params.DeviceName,
			RouteKind:    "直连 SSH",
			TargetLabel:  "alice@buildbox.local",
		}, nil
	}

	ui := n.NewTester(v.View, 1440, 900)
	if err := ui.RightClick("RemoteRepo"); err != nil {
		t.Fatal(err)
	}
	if err := ui.ChooseMenuItem("打开终端"); err != nil {
		t.Fatal(err)
	}

	waitForCondition(t, 2*time.Second, func() bool { return h.count() >= 1 })
	call := h.call(0)
	if call.ConnectionID != "remote-1" {
		t.Fatalf("ConnectionID = %q, want remote-1", call.ConnectionID)
	}
	if call.Workdir != "/srv/remote/repo" {
		t.Fatalf("Workdir = %q, want /srv/remote/repo", call.Workdir)
	}
	select {
	case dir := <-localCalled:
		t.Fatalf("remote workspace should not launch local system terminal (got %q)", dir)
	default:
	}
}

func TestWorkspaceTerminalDisabledForDisconnectedRemoteAndSurfacesLocalErrors(t *testing.T) {
	m := layoutModel()
	m.LocalDeviceID = "local-dev"
	m.Connections = []app.DeviceConnection{
		(app.DeviceConnection{
			ID:       "remote-1",
			Name:     "OfflineBox",
			DeviceID: "dev-remote-1",
			SSH:      transport.SSH{Target: "alice@offline.local"},
		}).Normalized(),
	}
	localWS := domain.Workspace{ID: "w-local", DeviceID: "local-dev", Name: "LocalRepo", Folders: []string{"/tmp"}}
	emptyLocalWS := domain.Workspace{ID: "w-empty", DeviceID: "local-dev", Name: "EmptyLocal"}
	remoteWS := domain.Workspace{ID: "w-remote", DeviceID: "dev-remote-1", Name: "RemoteRepo", Folders: []string{"/srv/remote/repo"}}
	m.ApplyDeviceUpdate("local", func(p *app.Model) {
		p.Connected = true
		p.WorkerMinor = 66
		p.ApplySnapshot(domain.Snapshot{
			DeviceID:   "local-dev",
			Workspaces: []domain.Workspace{localWS, emptyLocalWS},
		})
	})
	m.ApplyDeviceUpdate("remote-1", func(p *app.Model) {
		p.Connected = false
		p.WorkerMinor = 66
		p.ApplySnapshot(domain.Snapshot{
			DeviceID:   "dev-remote-1",
			Workspaces: []domain.Workspace{remoteWS},
		})
	})
	m.RefreshDevices()

	v := New(m, nil, "")
	if !v.canOpenWorkspaceTerminal(localWS) {
		t.Fatal("expected local workspace with folder to allow opening terminal")
	}
	if v.canOpenWorkspaceTerminal(emptyLocalWS) {
		t.Fatal("expected local workspace without folder to disable opening terminal")
	}
	if v.canOpenWorkspaceTerminal(remoteWS) {
		t.Fatal("expected disconnected remote workspace to disable opening terminal")
	}

	done := make(chan struct{})
	v.localTerminalOpener = func(string) error {
		defer close(done)
		return errors.New("terminal unavailable")
	}
	ui := n.NewTester(v.View, 1440, 900)
	if !v.openWorkspaceTerminal(localWS) {
		t.Fatal("expected openWorkspaceTerminal to start for local workspace")
	}
	<-done
	ui.Frame()
	if !strings.Contains(v.Model.Error, "terminal unavailable") {
		t.Fatalf("expected Model.Error to contain local terminal error, got %q", v.Model.Error)
	}
}
