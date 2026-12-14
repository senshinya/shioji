//go:build ios || android

package main

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/mobileclient"
)

func TestMobileResumeKeepsConnectionNoticeMounted(t *testing.T) {
	session := domain.Session{ID: "s", WorkspaceID: "w"}
	m := app.NewModel()
	m.Connected, m.SessionID = true, session.ID
	m.Snapshot = domain.Snapshot{DeviceID: "dev", Sessions: []domain.Session{session}}
	a := &mobileApp{
		mobileShared: newMobileShared(),
		model:        m,
		controller:   app.NewController(t.TempDir()),
		endpoint:     mobileclient.Endpoint{DeviceID: "dev", Address: "100.64.0.1:22", TailnetPeerID: "peer"},
	}
	a.savedDevices.Devices = []savedMobileDevice{{Slot: "dev", Endpoint: a.endpoint}}
	tester := ui.NewTester(func() {
		a.conversationTopOverlay(nil, session, domain.SessionDetail{}, nil, false, true, true)
	}, 390, 844)
	defer tester.Close()
	a.backgroundResyncAt = tester.Now()
	a.connectionRecoveryUntil = tester.Now().Add(sessionCatalogTimeout)
	a.tailnetStatus.State = "Starting"
	m.Connected, m.ConnectionPhase = false, app.ConnectionReconnecting
	a.Sync()
	tester.Frame()
	tester.Advance(backgroundCatalogGrace - 100*time.Millisecond)
	if len(tester.Texts()) != 0 {
		t.Fatalf("notice appeared during resume grace: %v", tester.Texts())
	}
	tester.Advance(350 * time.Millisecond)

	const tailnet = "正在连接 Tailnet"
	var spinner uint64
	check := func(title string) {
		t.Helper()
		if !tester.HasText(title) || tester.HasText("内置 Tailnet 就绪后自动连接") != (title == tailnet) {
			t.Fatalf("expected coherent notice for %q, got %v", title, tester.Texts())
		}
		var id uint64
		for _, node := range tester.Access().Nodes {
			if node.Role == ui.RoleProgress {
				if id != 0 {
					t.Fatal("overlapping progress indicators")
				}
				id = node.ID
			}
		}
		if id == 0 || spinner != 0 && id != spinner {
			t.Fatalf("recovery spinner changed from %d to %d: %v", spinner, id, tester.Texts())
		}
		spinner = id
	}
	check(tailnet)
	sig := a.signals()
	for _, rev := range []*ui.Signal[uint64]{a.transcriptRev(session.ID), sig.overlayRev, sig.devicesRev, sig.detailRev} {
		a.bump(rev)
		tester.Frame()
		check(tailnet)
	}
	// A transient peer update must not remove the subtitle ahead of the held title.
	a.tailnetStatus.State = "Running"
	a.Sync()
	tester.Frame()
	check(tailnet)
	tester.Advance(mobileclient.ReconnectMinDwell)
	check("正在重连")
	m.Connected, m.ConnectionPhase = true, app.ConnectionSyncing
	a.Sync()
	tester.Frame()
	tester.Advance(mobileclient.ReconnectMinDwell)
	check("正在同步会话")
	m.ConnectionPhase = app.ConnectionIdle
	a.Sync()
	tester.Frame()
	tester.Advance(mobilePanelDuration + time.Second)
	if len(tester.Texts()) != 0 {
		t.Fatalf("notice survived recovery: %v", tester.Texts())
	}
}
