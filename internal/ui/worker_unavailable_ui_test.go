package ui

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/tailnet"
	"shioji/internal/transport"
)

func workerUnavailableDeviceView() *View {
	v := readyDeviceSceneView()
	now := time.Now()
	s := v.Model.DeviceStates["air"]
	s.Connected = false
	s.ConnectionPhase = app.ConnectionWorkerUnavailable
	s.ConnectionError = ""
	s.Timing = &app.DeviceTiming{Milliseconds: 14, ObservedAt: now}
	s.Paths = []app.DevicePathStatus{
		{ID: s.Paths[0].ID, Phase: app.PathWorkerUnavailable, Timing: &app.DeviceTiming{Milliseconds: 14, ObservedAt: now}},
		{ID: s.Paths[1].ID, Phase: app.PathUnavailable},
	}
	s.WorkerService = &app.WorkerService{
		Background: &domain.BackgroundService{State: "notRegistered"},
	}
	v.Model.WorkspaceID = ""
	v.Model.SessionID = ""
	v.Model.ActiveConnection = "air"
	v.Model.Connected = false
	v.Model.ConnectionPhase = app.ConnectionWorkerUnavailable
	v.Model.ConnectionTiming = s.Timing
	v.Model.DevicePaths = s.Paths
	v.Model.DeviceHealth = &domain.DeviceHealth{
		DeviceID:   "air",
		ObservedAt: now.Add(-2 * time.Minute),
	}
	v.Model.Tailnet = tailnet.Snapshot{
		State: "Running",
		Peers: []tailnet.Peer{{
			ID:     "peer",
			Online: true,
			Measurement: &tailnet.Measurement{
				Path:         "direct",
				Milliseconds: 14,
				ObservedAt:   now,
			},
		}},
	}
	return v
}

func TestWorkerUnavailableFeedbackAndTerminalUnlock(t *testing.T) {
	v := workerUnavailableDeviceView()

	if got := v.currentConnectionPhase(); got != app.ConnectionWorkerUnavailable {
		t.Fatalf("currentConnectionPhase() = %v, want ConnectionWorkerUnavailable", got)
	}
	if got := connectionPhaseLabel(app.ConnectionWorkerUnavailable); got != "服务未就绪" {
		t.Fatalf("connectionPhaseLabel = %q, want 服务未就绪", got)
	}
	if got := v.connectionBlocker(); got != "MacBook Air 执行服务未就绪" {
		t.Fatalf("connectionBlocker = %q", got)
	}
	if got := v.connectionRecoveryAction().label; got != "检查服务" {
		t.Fatalf("connectionRecoveryAction.label = %q, want 检查服务", got)
	}
	if !v.canOpenRemoteTerminal("air") {
		t.Fatal("expected remote terminal unlocked when worker is unavailable")
	}
	if got := v.connectedRemoteConnections(); len(got) != 1 || got[0].ID != "air" {
		t.Fatalf("connectedRemoteConnections = %#v, want [air]", got)
	}
	if got := pathPhaseLabel(app.PathWorkerUnavailable); got != "仅 SSH" {
		t.Fatalf("pathPhaseLabel = %q, want 仅 SSH", got)
	}
	conn := v.Model.Connections[0].Normalized()
	s := v.Model.DeviceStates["air"]
	if !v.canRemoveDevicePath(conn, conn.Routes[1], s) {
		t.Fatal("expected unavailable path removable when PathWorkerUnavailable route remains")
	}
	if v.canRemoveDevicePath(conn, conn.Routes[0], s) {
		t.Fatal("expected last SSH-reachable path not removable")
	}
	if got := deviceLatency(s, time.Now()); got != "14 ms" {
		t.Fatalf("deviceLatency = %q, want 14 ms", got)
	}
	if got := quickDeviceLatency(s, time.Now()); got != "14 ms" {
		t.Fatalf("quickDeviceLatency = %q, want 14 ms", got)
	}

	// Offline state must still keep terminal locked.
	s.ConnectionPhase = app.ConnectionUnavailable
	s.Paths[0].Phase = app.PathUnavailable
	v.Model.ConnectionPhase = app.ConnectionUnavailable
	v.Model.DevicePaths = s.Paths
	if v.canOpenRemoteTerminal("air") {
		t.Fatal("expected remote terminal locked when device is offline")
	}
}

func TestWorkerUnavailableDeviceSceneAndDetails(t *testing.T) {
	v := workerUnavailableDeviceView()
	ui := n.NewTester(v.View, 1240, 1000)
	ui.Advance(time.Second)

	if !ui.HasText("仅 SSH") {
		t.Fatalf("expected 仅 SSH badge/status on scene and route, texts=%v", ui.Texts())
	}
	if _, ok := ui.Find("屏幕Worker未运行"); !ok {
		t.Fatalf("expected amber 屏幕Worker未运行 indicator on scene screen, texts=%v", ui.Texts())
	}
	if !ui.HasText("未运行") {
		t.Fatalf("expected Shioji worker 未运行 on device details, texts=%v", ui.Texts())
	}
	if ui.HasText("连接不可用") {
		t.Fatalf("did not expect 连接不可用 when SSH is reachable, texts=%v", ui.Texts())
	}
	if _, ok := ui.Find("打开 SSH 终端"); !ok {
		t.Fatalf("expected 打开 SSH 终端 action on device details")
	}
	if _, ok := ui.Find("登录后启动服务开关"); !ok {
		t.Fatalf("expected 登录后启动服务开关 unlocked when worker is unavailable")
	}
}

func TestWorkerUnavailableConversationBlockerStrip(t *testing.T) {
	v := workerUnavailableDeviceView()
	v.devices = false
	deviceID := v.Model.Connections[0].DeviceID
	v.Model.LocalDeviceID = "local-mac"
	v.Model.Snapshot = domain.Snapshot{
		DeviceID:   deviceID,
		Workspaces: []domain.Workspace{{ID: "ws1", DeviceID: deviceID, Name: "shioji", Folders: []string{"/tmp/shioji"}}},
		Sessions:   []domain.Session{{ID: "s1", WorkspaceID: "ws1", Title: "Demo"}},
	}
	v.Model.DeviceStates["air"].Snapshot = v.Model.Snapshot
	v.Model.Details = map[string]domain.SessionDetail{
		"s1": {
			Session:       domain.Session{ID: "s1", WorkspaceID: "ws1", Title: "Demo"},
			HistoryLoaded: true,
			Items:         []domain.Item{{ID: "i1", Kind: "user", Text: "hello"}},
		},
	}
	v.Model.WorkspaceID = "ws1"
	v.Model.SessionID = "s1"

	ui := n.NewTester(v.View, 1240, 900)
	v.Sync()
	ui.Advance(time.Second)

	if !ui.HasText("MacBook Air 执行服务未就绪") {
		t.Fatalf("expected worker-unavailable blocker title, texts=%v", ui.Texts())
	}
	if _, ok := ui.Find("打开终端"); !ok {
		t.Fatalf("expected 打开终端 button in worker-unavailable blocker strip, texts=%v", ui.Texts())
	}
	if _, ok := ui.Find("检查服务"); !ok {
		t.Fatalf("expected 检查服务 button in worker-unavailable blocker strip, texts=%v", ui.Texts())
	}
}

func TestWorkerUnavailableSessionLoadingOverlayOffersTerminal(t *testing.T) {
	v := workerUnavailableDeviceView()
	v.devices = false
	deviceID := v.Model.Connections[0].DeviceID
	v.Model.LocalDeviceID = "local-mac"
	v.Model.Snapshot = domain.Snapshot{
		DeviceID:   deviceID,
		Workspaces: []domain.Workspace{{ID: "ws1", DeviceID: deviceID, Name: "shioji", Folders: []string{"/tmp/shioji"}}},
		Sessions:   []domain.Session{{ID: "s1", WorkspaceID: "ws1", Title: "Demo"}},
	}
	v.Model.DeviceStates["air"].Snapshot = v.Model.Snapshot
	v.Model.WorkspaceID = "ws1"
	v.Model.SessionID = "s1"

	ui := n.NewTester(v.View, 1240, 900)
	v.Sync()
	ui.Advance(time.Second)

	if !ui.HasText("MacBook Air 执行服务未就绪") {
		t.Fatalf("expected worker-unavailable loading overlay title, texts=%v", ui.Texts())
	}
	if _, ok := ui.Find("打开终端"); !ok {
		t.Fatalf("expected 打开终端 button in loading overlay, texts=%v", ui.Texts())
	}
	if _, ok := ui.Find("检查服务"); !ok {
		t.Fatalf("expected 检查服务 button in loading overlay, texts=%v", ui.Texts())
	}
}

func workerUnavailableVerifyFixture(now time.Time) *View {
	v := readyDeviceSceneView()
	air := v.Model.Connections[0].Normalized()
	// Make Tailnet route (index 1) SSH-reachable (PathWorkerUnavailable, 14 ms)
	// and direct LAN route (index 0) unavailable so Tailnet · 仅 SSH + 14 ms shows cleanly.
	mini := app.DeviceConnection{
		ID:       "mini",
		DeviceID: "C",
		Name:     "Mac mini",
		SSH:      transport.SSH{Target: "shinya@192.168.7.204", Worker: "/worker"},
	}.Normalized()
	v.Model.Connections = []app.DeviceConnection{air, mini}
	v.Model.LocalDeviceID = "A"
	v.Model.LocalDeviceName = "这台 Mac"

	if local := v.Model.DeviceStates["local"]; local != nil {
		local.Connected = true
		local.ConnectionPhase = app.ConnectionIdle
	}

	s := v.Model.DeviceStates["air"]
	s.Connected = false
	s.ConnectionPhase = app.ConnectionWorkerUnavailable
	s.ConnectionError = ""
	s.Timing = &app.DeviceTiming{Milliseconds: 14, ObservedAt: now}
	s.Paths = []app.DevicePathStatus{
		{ID: air.Routes[0].ID, Phase: app.PathUnavailable},
		{ID: air.Routes[1].ID, Phase: app.PathWorkerUnavailable, Timing: &app.DeviceTiming{Milliseconds: 14, ObservedAt: now}},
	}
	s.WorkerService = &app.WorkerService{
		Background: &domain.BackgroundService{State: "notRegistered"},
	}
	v.Model.DeviceStates["mini"] = &app.DeviceState{
		Connected:       false,
		ConnectionPhase: app.ConnectionUnavailable,
		Paths:           []app.DevicePathStatus{{ID: mini.Routes[0].ID, Phase: app.PathUnavailable}},
	}

	histAt := now.Add(-2 * time.Minute)
	var samples []domain.DeviceLoad
	cpuVals := []float64{18, 24, 31, 27, 42, 36, 22, 19}
	for i, cpu := range cpuVals {
		vCPU := cpu
		samples = append(samples, domain.DeviceLoad{
			At:  histAt.Add(-time.Duration(len(cpuVals)-1-i) * 4 * time.Second),
			CPU: &vCPU,
			Memory: &domain.DeviceMemory{
				UsedBytes:  uint64(9+i%3) * (1 << 30),
				TotalBytes: 16 << 30,
			},
		})
	}
	health := &domain.DeviceHealth{
		DeviceID:   air.DeviceID,
		ObservedAt: histAt,
		Samples:    samples,
		KeepAwake:  domain.KeepAwakeState{Available: true, Enabled: false},
	}
	s.Health = health

	snap := domain.Snapshot{
		DeviceID: air.DeviceID,
		Workspaces: []domain.Workspace{
			{ID: "ws-local", DeviceID: "A", Name: "shioji-macos", Folders: []string{"/Users/shinya/shioji"}},
			{ID: "ws-air", DeviceID: air.DeviceID, Name: "shioji-worker", Folders: []string{"/Users/shinya/shioji"}},
		},
		Sessions: []domain.Session{
			{ID: "s-local", WorkspaceID: "ws-local", Title: "修复构建脚本"},
			{ID: "s-air-1", WorkspaceID: "ws-air", Title: "排查远程 Worker 自启动状态"},
			{ID: "s-air-2", WorkspaceID: "ws-air", Title: "整理端口转发日志"},
		},
	}
	s.Snapshot = snap
	v.Model.Snapshot = snap
	v.Model.Details = map[string]domain.SessionDetail{
		"s-air-1": {
			Session:       snap.Sessions[1],
			HistoryLoaded: true,
			Items: []domain.Item{
				{ID: "u1", Kind: "user", Text: "检查一下 MacBook Air 上的 shioji-worker 服务为什么重启后没有起来。"},
				{ID: "a1", Kind: "assistant", Text: "上次检查确认 LaunchAgent 尚未注册；设备重启后 SSH 与 Tailnet 仍可达，但 shioji-worker 进程未启动。", Final: true},
			},
		},
	}
	v.Model.ActiveConnection = "air"
	v.Model.Connected = false
	v.Model.ConnectionPhase = app.ConnectionWorkerUnavailable
	v.Model.ConnectionTiming = s.Timing
	v.Model.DevicePaths = s.Paths
	v.Model.DeviceHealth = health
	v.Model.Tailnet = tailnet.Snapshot{
		State: "Running",
		Peers: []tailnet.Peer{{
			ID:     "peer",
			Name:   "macbook-air",
			Online: true,
			Measurement: &tailnet.Measurement{
				Path:         "direct",
				Milliseconds: 14,
				ObservedAt:   now,
			},
		}},
	}
	return v
}

func saveVerifyPNG(t *testing.T, dir, name string, ui *n.Tester) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, ui.Image()); err != nil {
		t.Fatal(err)
	}
}

func TestWorkerUnavailableVerificationScreenshots(t *testing.T) {
	dir := os.Getenv("SHIOJI_CAPTURE_VERIFY_DIR")
	if dir == "" {
		t.Skip("set SHIOJI_CAPTURE_VERIFY_DIR to capture verification screenshots")
	}
	now := time.Now()
	const scale = 2

	for _, dark := range []bool{false, true} {
		themeTag := "light"
		if dark {
			themeTag = "dark"
		}

		// 1. Device details & scene (left-connected amber SSH, right-disconnected worker)
		v := workerUnavailableVerifyFixture(now)
		v.devices = true
		v.deviceSelected = "air"
		v.deviceTab = "settings"
		ui := n.NewTester(v.View, 1280, 800)
		ui.SetDark(dark)
		ui.SetScale(scale)
		ui.SetPreferences(n.Preferences{ReduceMotion: true})
		v.Sync()
		ui.Frame()
		ui.Advance(time.Second)
		saveVerifyPNG(t, dir, "device-details-"+themeTag+".png", ui)

		// 2. Main workspace with quick devices panel + compact dual-action blocker strip
		v2 := workerUnavailableVerifyFixture(now)
		v2.devices = false
		v2.Model.WorkspaceID = "ws-air"
		v2.Model.SessionID = "s-air-1"
		v2.selectQuick("devices")
		ui2 := n.NewTester(v2.View, 1280, 800)
		ui2.SetDark(dark)
		ui2.SetScale(scale)
		ui2.SetPreferences(n.Preferences{ReduceMotion: true})
		ui2.Frame()
		ui2.Advance(time.Second)
		saveVerifyPNG(t, dir, "workspace-quick-"+themeTag+".png", ui2)

		// 3. Top toolbar device health popover open (light mode)
		if !dark {
			v3 := workerUnavailableVerifyFixture(now)
			v3.devices = false
			v3.Model.WorkspaceID = "ws-air"
			v3.Model.SessionID = "s-air-1"
			ui3 := n.NewTester(v3.View, 1280, 800)
			ui3.SetDark(false)
			ui3.SetScale(scale)
			ui3.SetPreferences(n.Preferences{ReduceMotion: true})
			ui3.Frame()
			ui3.Advance(time.Second)
			if err := ui3.Click("当前设备"); err != nil {
				t.Fatalf("click 当前设备: %v", err)
			}
			ui3.Advance(time.Second)
			saveVerifyPNG(t, dir, "workspace-popover-light.png", ui3)
		}

		// 4. Uncached session loading overlay (dual actions: 打开终端 + 检查服务)
		v4 := workerUnavailableVerifyFixture(now)
		v4.devices = false
		v4.Model.WorkspaceID = "ws-air"
		v4.Model.SessionID = "s-air-2"
		ui4 := n.NewTester(v4.View, 1280, 800)
		ui4.SetDark(dark)
		ui4.SetScale(scale)
		ui4.SetPreferences(n.Preferences{ReduceMotion: true})
		ui4.Frame()
		ui4.Advance(time.Second)
		saveVerifyPNG(t, dir, "session-loading-"+themeTag+".png", ui4)
	}
}
