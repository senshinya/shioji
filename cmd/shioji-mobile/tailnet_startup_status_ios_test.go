package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/style"

	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/mobileclient"
	"shioji/internal/protocol"
	"shioji/internal/tailnet"
)

func testMobilePalette() colors {
	return lightColors
}

func TestTailnetDeviceRowPresentationStages(t *testing.T) {
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	p := testMobilePalette()
	root := newTestPoolApp(t)

	tnEndpoint := mobileclient.Endpoint{
		DeviceID:      "studio",
		Address:       "100.64.0.10:22",
		User:          "alice",
		TailnetPeerID: "peer-studio",
	}
	tnSaved := savedMobileDevice{Slot: "studio", Name: "Studio 主机", Endpoint: tnEndpoint}
	root.savedDevices.Devices = append(root.savedDevices.Devices, tnSaved)

	// Attach pooled device in initial ConnectionOpening state.
	dev := &mobileApp{
		mobileShared: root.mobileShared,
		owner:        root,
		endpoint:     tnEndpoint,
		model:        app.NewModel(),
	}
	dev.model.Snapshot.DeviceID = "studio"
	dev.model.ConnectionPhase = app.ConnectionOpening
	root.poolDevices["studio"] = dev

	// Stage 0: cold launch, Tailnet is Starting with persisted last-known measurement.
	root.tailnetStatus = tailnet.Snapshot{State: "Starting"}
	root.tailnetLastPeers = []tailnet.Peer{{
		ID:      "peer-studio",
		Address: "100.64.0.10",
		Online:  true,
		Measurement: &tailnet.Measurement{
			Path:         "direct",
			Milliseconds: 24,
			ObservedAt:   now.Add(-5 * time.Minute),
		},
	}}
	_, subtitle, status, ink := root.deviceRowPresentation(tnSaved, p, now)
	if status != "等待网络" || ink != p.secondary {
		t.Fatalf("Starting state = (%q, %v), want (等待网络, secondary)", status, ink)
	}
	if subtitle != "Tailnet · 上次 24 ms" {
		t.Fatalf("Starting subtitle = %q, want %q", subtitle, "Tailnet · 上次 24 ms")
	}

	// Stage 1: Tailnet reaches Running, peer is Online in NetMap, SSH still connecting.
	root.tailnetStatus = tailnet.Snapshot{
		State: "Running",
		Peers: []tailnet.Peer{{ID: "peer-studio", Address: "100.64.0.10", Online: true}},
	}
	_, _, status, ink = root.deviceRowPresentation(tnSaved, p, now)
	if status != "正在连接" || ink != p.secondary {
		t.Fatalf("Running+PeerOnline+Opening = (%q, %v), want (正在连接, secondary)", status, ink)
	}

	// Stage 2: SSH/Worker connects -> 在线 with live latency.
	dev.model.Connected = true
	dev.model.ConnectionPhase = app.ConnectionIdle
	root.tailnetStatus.Peers[0].Measurement = &tailnet.Measurement{
		Path:         "direct",
		Milliseconds: 22,
		ObservedAt:   now.Add(-2 * time.Second),
	}
	_, subtitle, status, ink = root.deviceRowPresentation(tnSaved, p, now)
	if status != "在线" || ink != p.active {
		t.Fatalf("Connected state = (%q, %v), want (在线, active)", status, ink)
	}
	if subtitle != "Tailnet · 22 ms" {
		t.Fatalf("Connected subtitle = %q, want %q", subtitle, "Tailnet · 22 ms")
	}

	// Stage 3: Tailnet peer goes offline in NetMap -> immediate 离线 verdict.
	dev.model.Connected = false
	dev.model.ConnectionPhase = app.ConnectionOpening
	root.tailnetStatus = tailnet.Snapshot{
		State: "Running",
		Peers: []tailnet.Peer{{ID: "peer-studio", Address: "100.64.0.10", Online: false}},
	}
	_, subtitle, status, ink = root.deviceRowPresentation(tnSaved, p, now)
	if status != "离线" || ink != p.secondary {
		t.Fatalf("PeerOffline state = (%q, %v), want (离线, secondary)", status, ink)
	}
	if subtitle != "Tailnet · 节点离线" {
		t.Fatalf("PeerOffline subtitle = %q, want %q", subtitle, "Tailnet · 节点离线")
	}

	// Stage 4: Tailnet peer is Online, but SSH/Worker handshake failed -> 离线.
	root.tailnetStatus = tailnet.Snapshot{
		State: "Running",
		Peers: []tailnet.Peer{{ID: "peer-studio", Address: "100.64.0.10", Online: true}},
	}
	dev.model.ConnectionPhase = app.ConnectionUnavailable
	_, _, status, _ = root.deviceRowPresentation(tnSaved, p, now)
	if status != "离线" {
		t.Fatalf("Handshake failed status = %q, want 离线", status)
	}

	// Stage 5: Local Tailnet paused -> 网络已暂停 with warning tint.
	root.tailnetStatus = tailnet.Snapshot{State: "Stopped"}
	_, _, status, ink = root.deviceRowPresentation(tnSaved, p, now)
	if status != "网络已暂停" || ink != p.warning {
		t.Fatalf("Stopped state = (%q, %v), want (网络已暂停, warning)", status, ink)
	}
}

func TestDualRouteDevicePrefersDirectSSHAndRespectsTailnetStarting(t *testing.T) {
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	p := testMobilePalette()
	root := newTestPoolApp(t)

	directEP := mobileclient.Endpoint{DeviceID: "mac", Address: "192.168.1.20:22", User: "alice"}
	tnEP := mobileclient.Endpoint{DeviceID: "mac", Address: "100.64.0.20:22", User: "alice", TailnetPeerID: "peer-mac"}
	saved := savedMobileDevice{Slot: "mac", Name: "MacBook Pro", Endpoint: directEP, Routes: []mobileclient.Endpoint{directEP, tnEP}}
	dev := attachTestPoolDevice(root, "mac", "MacBook Pro", true)
	dev.endpoint = directEP

	root.tailnetStatus = tailnet.Snapshot{State: "Starting"}
	_, _, status, ink := root.deviceRowPresentation(saved, p, now)
	if status != "在线" || ink != p.active {
		t.Fatalf("connected dual-route device = (%q, %v), want (在线, active)", status, ink)
	}

	// Direct SSH unavailable while Tailnet is starting -> 等待网络.
	dev.model.Connected = false
	dev.model.ConnectionPhase = app.ConnectionOpening
	_, _, status, _ = root.deviceRowPresentation(saved, p, now)
	if status != "等待网络" {
		t.Fatalf("dual-route waiting on Tailnet = %q, want 等待网络", status)
	}

	// Direct SSH unavailable and Tailnet paused -> 离线 (not 网络已暂停 because direct route exists).
	root.tailnetStatus = tailnet.Snapshot{State: "Stopped"}
	dev.model.ConnectionPhase = app.ConnectionUnavailable
	_, _, status, _ = root.deviceRowPresentation(saved, p, now)
	if status != "离线" {
		t.Fatalf("dual-route with paused Tailnet = %q, want 离线", status)
	}
}

func TestTailnetRowStatusLabels(t *testing.T) {
	p := testMobilePalette()
	root := newTestPoolApp(t)
	cases := []struct {
		state string
		want  string
		ink   style.Color
	}{
		{"Starting", "连接中", p.secondary},
		{"Running", "已连接", p.active},
		{"Stopped", "已暂停", p.warning},
		{"NeedsLogin", "需登录", p.warning},
		{"NeedsMachineAuth", "需登录", p.warning},
		{"NotStarted", "未加入", p.secondary},
	}
	for _, tc := range cases {
		root.tailnetStatus = tailnet.Snapshot{State: tc.state}
		got, ink := root.tailnetRowStatus(p)
		if got != tc.want || ink != tc.ink {
			t.Errorf("state %q -> (%q, %v), want (%q, %v)", tc.state, got, ink, tc.want, tc.ink)
		}
	}
}

func TestApplySessionCatalogResultPreservesCheckedAtOnTailnetStartingAndPaused(t *testing.T) {
	root := newTestPoolApp(t)
	root.sessionCatalogs = make(map[string]mobileclient.DeviceCatalog)
	device := savedMobileDevice{
		Slot: "overflow",
		Endpoint: mobileclient.Endpoint{
			DeviceID:      "overflow",
			Address:       "100.64.0.99:22",
			TailnetPeerID: "peer-overflow",
		},
	}

	// ErrTailnetStarting (including wrapped) must NOT stamp CheckedAt.
	root.applySessionCatalogResult(device, mobileclient.DeviceCatalog{}, fmt.Errorf("Tailnet 网络尚未连接：%w", tailnet.ErrTailnetStarting))
	if !root.sessionCatalogs["overflow"].CheckedAt.IsZero() {
		t.Fatal("ErrTailnetStarting stamped CheckedAt and falsely marked device offline")
	}

	// ErrTailnetPaused must NOT stamp CheckedAt.
	root.applySessionCatalogResult(device, mobileclient.DeviceCatalog{}, tailnet.ErrTailnetPaused)
	if !root.sessionCatalogs["overflow"].CheckedAt.IsZero() {
		t.Fatal("ErrTailnetPaused stamped CheckedAt")
	}

	// ErrTailnetPeerOffline IS an authoritative offline verdict and MUST stamp CheckedAt.
	root.applySessionCatalogResult(device, mobileclient.DeviceCatalog{}, tailnet.ErrTailnetPeerOffline)
	if root.sessionCatalogs["overflow"].CheckedAt.IsZero() {
		t.Fatal("ErrTailnetPeerOffline did not stamp CheckedAt")
	}

	// Generic dial failure MUST stamp CheckedAt.
	delete(root.sessionCatalogs, "overflow")
	root.applySessionCatalogResult(device, mobileclient.DeviceCatalog{}, errors.New("connection refused"))
	if root.sessionCatalogs["overflow"].CheckedAt.IsZero() {
		t.Fatal("connection error did not stamp CheckedAt")
	}

	// Right after a long background resume, a transient Tailnet dial error must NOT
	// immediately stamp CheckedAt as offline, and should pull catalogNextRefresh closer.
	delete(root.sessionCatalogs, "overflow")
	root.backgroundResyncAt = time.Now()
	root.catalogNextRefresh = time.Now().Add(sessionCatalogInterval)
	root.applySessionCatalogResult(device, mobileclient.DeviceCatalog{}, errors.New("i/o timeout"))
	if !root.sessionCatalogs["overflow"].CheckedAt.IsZero() {
		t.Fatal("transient post-resume Tailnet error falsely stamped CheckedAt")
	}
	if time.Until(root.catalogNextRefresh) > backgroundCatalogGrace+time.Second {
		t.Fatalf("expected catalogNextRefresh pulled within grace retry window, got %v", time.Until(root.catalogNextRefresh))
	}

	// Authoritative ErrTailnetPeerOffline MUST still stamp CheckedAt even within post-resume grace.
	root.applySessionCatalogResult(device, mobileclient.DeviceCatalog{}, tailnet.ErrTailnetPeerOffline)
	if root.sessionCatalogs["overflow"].CheckedAt.IsZero() {
		t.Fatal("ErrTailnetPeerOffline did not stamp CheckedAt during post-resume grace")
	}
}

func TestTailnetLastPeersPersistenceAndMerge(t *testing.T) {
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	root := newTestPoolApp(t)
	measured := []tailnet.Peer{{
		ID:      "peer-a",
		Address: "100.64.0.2",
		Online:  true,
		Measurement: &tailnet.Measurement{
			Path:         "direct",
			Milliseconds: 18,
			ObservedAt:   now,
		},
	}}

	root.applyTailnetSnapshot(tailnet.Snapshot{State: "Running", Peers: measured})
	if _, err := os.Stat(root.tailnetLastPeersPath()); err != nil {
		t.Fatalf("tailnet-last-peers.json not persisted: %v", err)
	}

	// Reload in a fresh app instance (simulating cold launch).
	reloaded := newTestPoolApp(t)
	reloaded.rootDirectory = root.rootDirectory
	reloaded.loadTailnetLastPeers()
	if len(reloaded.tailnetLastPeers) != 1 || reloaded.tailnetLastPeers[0].Measurement == nil || reloaded.tailnetLastPeers[0].Measurement.Milliseconds != 18 {
		t.Fatalf("reloaded tailnetLastPeers = %+v, want 18ms measurement", reloaded.tailnetLastPeers)
	}

	// Initial Running NetMap arrives without PingDisco measurements yet -> preserves prior measurement for same address.
	reloaded.applyTailnetSnapshot(tailnet.Snapshot{
		State: "Running",
		Peers: []tailnet.Peer{{ID: "peer-a", Address: "100.64.0.2", Online: true}},
	})
	if len(reloaded.tailnetLastPeers) != 1 || reloaded.tailnetLastPeers[0].Measurement == nil || reloaded.tailnetLastPeers[0].Measurement.Milliseconds != 18 {
		t.Fatalf("initial Running snapshot dropped prior measurement: %+v", reloaded.tailnetLastPeers)
	}

	// Peer IP changes -> prior measurement MUST be dropped.
	reloaded.applyTailnetSnapshot(tailnet.Snapshot{
		State: "Running",
		Peers: []tailnet.Peer{{ID: "peer-a", Address: "100.64.0.9", Online: true}},
	})
	if len(reloaded.tailnetLastPeers) != 1 || reloaded.tailnetLastPeers[0].Measurement != nil {
		t.Fatalf("address change retained stale measurement: %+v", reloaded.tailnetLastPeers)
	}

	// NotStarted clears persisted last peers.
	reloaded.applyTailnetSnapshot(tailnet.Snapshot{State: "NotStarted"})
	if len(reloaded.tailnetLastPeers) != 0 {
		t.Fatalf("NotStarted did not clear tailnetLastPeers: %+v", reloaded.tailnetLastPeers)
	}
	if _, err := os.Stat(reloaded.tailnetLastPeersPath()); !os.IsNotExist(err) {
		t.Fatalf("NotStarted did not remove tailnet-last-peers.json: %v", err)
	}
}

func TestTailnetPeerOnlineDeltaDetection(t *testing.T) {
	prev := []tailnet.Peer{{ID: "a", Online: false}, {ID: "b", Online: true}}
	next := []tailnet.Peer{{ID: "a", Online: true}, {ID: "b", Online: true}}
	if !tailnetPeersCameOnline(prev, next) {
		t.Fatal("expected peer a offline->online to trigger cameOnline")
	}
	if tailnetPeersWentOffline(prev, next) {
		t.Fatal("unexpected wentOffline")
	}

	next2 := []tailnet.Peer{{ID: "a", Online: true}, {ID: "b", Online: false}}
	if tailnetPeersCameOnline(next, next2) {
		t.Fatal("unexpected cameOnline")
	}
	if !tailnetPeersWentOffline(next, next2) {
		t.Fatal("expected peer b online->offline to trigger wentOffline")
	}
}

func TestTailnetStartupSnapshotsDoNotBounceOnlineDevice(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	p := testMobilePalette()
	root := newTestPoolApp(t)

	tnEndpoint := mobileclient.Endpoint{
		DeviceID:      "studio",
		Address:       "100.64.0.10:22",
		User:          "alice",
		TailnetPeerID: "peer-studio",
	}
	tnSaved := savedMobileDevice{Slot: "studio", Name: "Studio 主机", Endpoint: tnEndpoint}
	root.savedDevices.Devices = append(root.savedDevices.Devices, tnSaved)

	dialing, admit := make(chan struct{}), make(chan struct{})
	var dials, snapshots atomic.Int32
	ctrl := app.NewController(t.TempDir())
	ctrl.ExpectedDeviceID = "studio"
	ctrl.Dial = func(call context.Context) (net.Conn, error) {
		if dials.Add(1) == 1 {
			close(dialing)
			select {
			case <-admit:
			case <-call.Done():
				return nil, call.Err()
			}
		}
		client, server := net.Pipe()
		go func() {
			defer server.Close()
			stop := context.AfterFunc(ctx, func() { server.Close() })
			defer stop()
			codec, _, err := protocol.WelcomeWorker(server, "studio", "gen-1", domain.WorkerBuild{})
			if err != nil {
				return
			}
			for {
				var f protocol.Frame
				if codec.Read(&f) != nil {
					return
				}
				body := []byte(`{}`)
				switch f.Method {
				case "snapshot":
					snapshots.Add(1)
					body = []byte(`{"deviceId":"studio","generation":"gen-1","sequence":1}`)
				case "readiness":
					body = []byte(`{"state":"ready"}`)
				case "events.watch":
					<-ctx.Done()
					return
				}
				if codec.Write(protocol.Frame{Type: "result", ID: f.ID, DeviceID: f.DeviceID, Epoch: f.Epoch, Body: body}) != nil {
					return
				}
			}
		}()
		return client, nil
	}

	dev := &mobileApp{
		mobileShared: root.mobileShared,
		owner:        root,
		endpoint:     tnEndpoint,
		model:        app.NewModel(),
		controller:   ctrl,
	}
	dev.model.Snapshot.DeviceID = "studio"
	dev.model.ConnectionPhase = app.ConnectionOpening
	root.poolDevices["studio"] = dev
	go ctrl.Run(ctx)

	// Stage 0: Starting -> 等待网络.
	root.applyTailnetSnapshot(tailnet.Snapshot{State: "Starting"})
	if _, _, status, _ := root.deviceRowPresentation(tnSaved, p, now); status != "等待网络" {
		t.Fatalf("Starting status = %q, want 等待网络", status)
	}

	select {
	case <-dialing:
	case <-ctx.Done():
		t.Fatal("controller did not start dialing")
	}

	// Stage 1: Tailnet reaches Running, followed by multiple peers coming online
	// and foreground activation while the initial dial is still in flight.
	root.applyTailnetSnapshot(tailnet.Snapshot{
		State: "Running",
		Peers: []tailnet.Peer{{ID: "peer-studio", Address: "100.64.0.10", Online: true}},
	})
	if _, _, status, _ := root.deviceRowPresentation(tnSaved, p, now); status != "正在连接" {
		t.Fatalf("Running+Opening status = %q, want 正在连接", status)
	}
	root.applyTailnetSnapshot(tailnet.Snapshot{
		State: "Running",
		Peers: []tailnet.Peer{
			{ID: "peer-studio", Address: "100.64.0.10", Online: true},
			{ID: "peer-other-1", Address: "100.64.0.11", Online: true},
		},
	})
	root.applyTailnetSnapshot(tailnet.Snapshot{
		State: "Running",
		Peers: []tailnet.Peer{
			{ID: "peer-studio", Address: "100.64.0.10", Online: true},
			{ID: "peer-other-1", Address: "100.64.0.11", Online: true},
			{ID: "peer-other-2", Address: "100.64.0.12", Online: true},
		},
	})
	root.retryDisconnectedPoolDevices()

	// Complete dial and verify the row transitions monotonically to 在线 without
	// bouncing back to 正在连接.
	close(admit)
	var transitions []string
	recordStatus := func() {
		_, _, s, _ := root.deviceRowPresentation(tnSaved, p, now)
		if len(transitions) == 0 || transitions[len(transitions)-1] != s {
			transitions = append(transitions, s)
		}
	}
	recordStatus()

	for !dev.model.Connected || dev.model.ConnectionPhase != app.ConnectionIdle {
		select {
		case u := <-ctrl.Updates:
			u(dev.model)
			recordStatus()
		case <-ctx.Done():
			t.Fatalf("device did not reach idle online state; connected=%v phase=%v error=%q transitions=%v",
				dev.model.Connected, dev.model.ConnectionPhase, dev.model.ConnectionError, transitions)
		}
	}

	settle := time.NewTimer(350 * time.Millisecond)
	defer settle.Stop()
	for {
		select {
		case u := <-ctrl.Updates:
			u(dev.model)
			recordStatus()
		case <-settle.C:
			if len(transitions) != 2 || transitions[0] != "正在连接" || transitions[1] != "在线" {
				t.Fatalf("unexpected status transitions after Tailnet Running: %v (want [正在连接 在线])", transitions)
			}
			if got := snapshots.Load(); got != 1 {
				t.Fatalf("expected 1 snapshot (no reconnect bounce), got %d", got)
			}
			return
		}
	}
}

func TestDisconnectedPoolDeviceIgnoresStaleCatalogFresh(t *testing.T) {
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	p := testMobilePalette()
	root := newTestPoolApp(t)
	root.sessionCatalogs = make(map[string]mobileclient.DeviceCatalog)

	tnEndpoint := mobileclient.Endpoint{
		DeviceID:      "studio",
		Address:       "100.64.0.10:22",
		User:          "alice",
		TailnetPeerID: "peer-studio",
	}
	tnSaved := savedMobileDevice{Slot: "studio", Name: "Studio 主机", Endpoint: tnEndpoint}
	root.savedDevices.Devices = append(root.savedDevices.Devices, tnSaved)

	// Seed a fresh sessionCatalogs entry from 10s ago.
	root.sessionCatalogs["studio"] = mobileclient.DeviceCatalog{
		RequestedAt: now.Add(-10 * time.Second),
		CheckedAt:   now.Add(-10 * time.Second),
	}
	root.tailnetStatus = tailnet.Snapshot{
		State: "Running",
		Peers: []tailnet.Peer{{ID: "peer-studio", Address: "100.64.0.10", Online: true}},
	}

	// Pooled device disconnected and reconnecting (ConnectionOpening) must NOT
	// display 在线 based on stale sessionCatalogs freshness.
	dev := attachTestPoolDevice(root, "studio", "Studio 主机", false)
	dev.endpoint = tnEndpoint
	dev.model.ConnectionPhase = app.ConnectionOpening
	_, _, status, ink := root.deviceRowPresentation(tnSaved, p, now)
	if status != "正在连接" || ink != p.secondary {
		t.Fatalf("reconnecting pooled device with fresh catalog = (%q, %v), want (正在连接, secondary)", status, ink)
	}

	// Overflow device (not in pool) with fresh catalog must still yield to
	// authoritative Tailnet peer offline or paused states.
	delete(root.poolDevices, "studio")
	root.tailnetStatus = tailnet.Snapshot{
		State: "Running",
		Peers: []tailnet.Peer{{ID: "peer-studio", Address: "100.64.0.10", Online: false}},
	}
	_, _, status, _ = root.deviceRowPresentation(tnSaved, p, now)
	if status != "离线" {
		t.Fatalf("offline overflow peer with fresh catalog = %q, want 离线", status)
	}
	root.tailnetStatus = tailnet.Snapshot{State: "Stopped"}
	_, _, status, ink = root.deviceRowPresentation(tnSaved, p, now)
	if status != "网络已暂停" || ink != p.warning {
		t.Fatalf("paused overflow peer with fresh catalog = (%q, %v), want (网络已暂停, warning)", status, ink)
	}
}

func TestEmptySessionListConnectionStatusAggregatesDevicesAndTailnet(t *testing.T) {
	root := newTestPoolApp(t)
	root.sessionCatalogs = make(map[string]mobileclient.DeviceCatalog)

	lanEP := mobileclient.Endpoint{DeviceID: "lan", Address: "192.168.1.10:22", User: "alice"}
	tnEP := mobileclient.Endpoint{DeviceID: "tn", Address: "100.64.0.10:22", User: "alice", TailnetPeerID: "peer-tn"}
	lanSaved := savedMobileDevice{Slot: "lan", Name: "LAN", Endpoint: lanEP}
	tnSaved := savedMobileDevice{Slot: "tn", Name: "TN", Endpoint: tnEP}
	tnDev := attachTestPoolDevice(root, "tn", "TN", false)
	root.savedDevices.Devices = []savedMobileDevice{tnSaved}
	tnDev.endpoint = tnEP
	tnDev.model.ConnectionPhase = app.ConnectionOpening
	root.focusedDeviceID = "tn"

	// Tailnet starting -> 等待网络 instead of generic 正在连接.
	root.tailnetStatus = tailnet.Snapshot{State: "Starting"}
	if got := root.emptySessionListConnectionStatus(); got != "等待网络" {
		t.Fatalf("Tailnet starting empty list status = %q, want 等待网络", got)
	}

	// Tailnet paused -> 网络已暂停.
	root.tailnetStatus = tailnet.Snapshot{State: "Stopped"}
	if got := root.emptySessionListConnectionStatus(); got != "网络已暂停" {
		t.Fatalf("Tailnet stopped empty list status = %q, want 网络已暂停", got)
	}

	// Multi-device: focused LAN device is offline, while Tailnet device is waiting on network -> 等待网络.
	lanDev := attachTestPoolDevice(root, "lan", "LAN", false)
	root.savedDevices.Devices = []savedMobileDevice{lanSaved, tnSaved}
	lanDev.endpoint = lanEP
	lanDev.model.ConnectionPhase = app.ConnectionUnavailable
	root.focusedDeviceID = "lan"
	root.tailnetStatus = tailnet.Snapshot{State: "Starting"}
	if got := root.emptySessionListConnectionStatus(); got != "等待网络" {
		t.Fatalf("multi-device offline+waitingNetwork status = %q, want 等待网络", got)
	}

	// Multi-device: focused LAN device connected with 0 sessions, second device still connecting -> 正在连接.
	lanDev.model.Connected = true
	lanDev.model.ConnectionPhase = app.ConnectionIdle
	root.tailnetStatus = tailnet.Snapshot{
		State: "Running",
		Peers: []tailnet.Peer{{ID: "peer-tn", Address: "100.64.0.10", Online: true}},
	}
	if got := root.emptySessionListConnectionStatus(); got != "正在连接" {
		t.Fatalf("multi-device connected+connecting status = %q, want 正在连接", got)
	}

	// Filtered to the offline LAN device -> scoped to LAN only.
	lanDev.model.Connected = false
	lanDev.model.ConnectionPhase = app.ConnectionUnavailable
	root.filter = mobileclient.WorkspaceLocation{DeviceID: "lan", WorkspaceID: "w1"}
	if got := root.emptySessionListConnectionStatus(); got != "连接不可用" {
		t.Fatalf("scoped offline device status = %q, want 连接不可用", got)
	}
}

func TestHandleForegroundResumeResetsTailnetAndProtectsColdLaunch(t *testing.T) {
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)

	// 1. Cold launch (backgroundedAt is zero) must NOT reset Tailnet or set backgroundResyncAt.
	root := newTestPoolApp(t)
	node := tailnet.NewOutboundNode(t.TempDir(), nil)
	root.tailnetNode = node
	root.tailnetStatus = tailnet.Snapshot{State: "Running"}
	root.handleForegroundResume(now)
	if !root.backgroundResyncAt.IsZero() {
		t.Fatal("cold launch unexpectedly set backgroundResyncAt")
	}

	// 2. Brief background (< 10s) when Tailnet is Stopped/NotStarted must NOT
	// set backgroundResyncAt or disturb direct-SSH-only connections.
	root.tailnetStatus = tailnet.Snapshot{State: "Stopped"}
	root.backgroundedAt = now.Add(-3 * time.Second)
	root.handleForegroundResume(now)
	if !root.backgroundResyncAt.IsZero() {
		t.Fatal("brief background with paused Tailnet unexpectedly triggered resync")
	}
	if !root.backgroundedAt.IsZero() {
		t.Fatal("handleForegroundResume did not clear backgroundedAt")
	}

	// 3. Brief background (< 10s) with active Tailnet must reset Tailnet and
	// resync Tailnet-active pool devices without disturbing connected direct SSH devices.
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	root = newTestPoolApp(t)
	root.tailnetNode = tailnet.NewOutboundNode(t.TempDir(), nil)
	root.tailnetStatus = tailnet.Snapshot{State: "Running"}

	directEP := mobileclient.Endpoint{DeviceID: "lan", Address: "192.168.1.10:22", User: "alice"}
	tnEP := mobileclient.Endpoint{DeviceID: "studio", Address: "100.64.0.10:22", User: "alice", TailnetPeerID: "peer-studio"}
	root.savedDevices.Devices = []savedMobileDevice{
		{Slot: "lan", Name: "LAN", Endpoint: directEP},
		{Slot: "studio", Name: "Studio", Endpoint: tnEP},
	}

	var directDials, tnDials atomic.Int32
	startConnectedDev := func(ep mobileclient.Endpoint, dials *atomic.Int32) *mobileApp {
		ctrl := app.NewController(t.TempDir())
		ctrl.ExpectedDeviceID = ep.DeviceID
		ctrl.Dial = func(call context.Context) (net.Conn, error) {
			dials.Add(1)
			client, server := net.Pipe()
			go func() {
				defer server.Close()
				stop := context.AfterFunc(ctx, func() { server.Close() })
				defer stop()
				codec, _, err := protocol.WelcomeWorker(server, ep.DeviceID, "gen-1", domain.WorkerBuild{})
				if err != nil {
					return
				}
				for {
					var f protocol.Frame
					if codec.Read(&f) != nil {
						return
					}
					body := []byte(`{}`)
					switch f.Method {
					case "snapshot":
						body = []byte(fmt.Sprintf(`{"deviceId":%q,"generation":"gen-1","sequence":1}`, ep.DeviceID))
					case "readiness":
						body = []byte(`{"state":"ready"}`)
					case "events.watch":
						<-ctx.Done()
						return
					}
					if codec.Write(protocol.Frame{Type: "result", ID: f.ID, DeviceID: f.DeviceID, Epoch: f.Epoch, Body: body}) != nil {
						return
					}
				}
			}()
			return client, nil
		}
		dev := &mobileApp{
			mobileShared: root.mobileShared,
			owner:        root,
			endpoint:     ep,
			model:        app.NewModel(),
			controller:   ctrl,
		}
		dev.model.Snapshot.DeviceID = ep.DeviceID
		root.poolDevices[ep.DeviceID] = dev
		go ctrl.Run(ctx)
		for !dev.model.Connected {
			select {
			case u := <-ctrl.Updates:
				u(dev.model)
			case <-ctx.Done():
				t.Fatalf("device %s did not connect", ep.DeviceID)
			}
		}
		return dev
	}

	directDev := startConnectedDev(directEP, &directDials)
	tnDev := startConnectedDev(tnEP, &tnDials)
	directBefore := directDials.Load()
	tnBefore := tnDials.Load()

	// Brief 3s background resume: Tailnet device reconnects, direct SSH stays untouched.
	root.backgroundedAt = now.Add(-3 * time.Second)
	root.handleForegroundResume(now)
	if root.backgroundResyncAt.IsZero() {
		t.Fatal("brief background with active Tailnet did not set backgroundResyncAt")
	}

	waitForDial := func(dev *mobileApp, counter *atomic.Int32, wantMin int32) {
		deadline := time.Now().Add(2 * time.Second)
		for counter.Load() < wantMin {
			select {
			case u := <-dev.controller.Updates:
				u(dev.model)
			case <-time.After(15 * time.Millisecond):
				if time.Now().After(deadline) {
					t.Fatalf("device %s dials = %d, want >= %d", dev.endpoint.DeviceID, counter.Load(), wantMin)
				}
			}
		}
	}
	waitForDial(tnDev, &tnDials, tnBefore+1)
	if got := directDials.Load(); got != directBefore {
		t.Fatalf("brief background disturbed direct SSH device (dials %d -> %d)", directBefore, got)
	}

	// Long 15s background resume: BOTH direct SSH and Tailnet devices resync.
	directBefore = directDials.Load()
	tnBefore = tnDials.Load()
	root.backgroundedAt = now.Add(-15 * time.Second)
	root.handleForegroundResume(now)
	waitForDial(directDev, &directDials, directBefore+1)
	waitForDial(tnDev, &tnDials, tnBefore+1)
}
