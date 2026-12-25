package ui

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/transport"
)

type fakeRemoteTerminalBackend struct {
	mu           sync.Mutex
	fonts        []terminal.Font
	searchQuery  string
	searchNext   int
	searchPrev   int
	searchEnded  int
	clearCalls   int
	closed       atomic.Bool
	closeCalls   atomic.Int32
	searchStatus terminal.SearchStatus
	label        string
}

func (f *fakeRemoteTerminalBackend) View(label string, _ bool) n.Element {
	f.mu.Lock()
	f.label = label
	f.mu.Unlock()
	return n.Box().Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0)).Label(label)
}
func (f *fakeRemoteTerminalBackend) SetFont(font terminal.Font) {
	f.mu.Lock()
	f.fonts = append(f.fonts, font)
	f.mu.Unlock()
}
func (f *fakeRemoteTerminalBackend) Search(text string) {
	f.mu.Lock()
	f.searchQuery = text
	f.mu.Unlock()
}
func (f *fakeRemoteTerminalBackend) SearchNext() {
	f.mu.Lock()
	f.searchNext++
	f.mu.Unlock()
}
func (f *fakeRemoteTerminalBackend) SearchPrevious() {
	f.mu.Lock()
	f.searchPrev++
	f.mu.Unlock()
}
func (f *fakeRemoteTerminalBackend) EndSearch() {
	f.mu.Lock()
	f.searchEnded++
	f.mu.Unlock()
}
func (f *fakeRemoteTerminalBackend) SearchStatus() terminal.SearchStatus {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.searchStatus
}
func (f *fakeRemoteTerminalBackend) ClearScreen() bool {
	f.mu.Lock()
	f.clearCalls++
	f.mu.Unlock()
	return true
}
func (f *fakeRemoteTerminalBackend) Close() error {
	f.closed.Store(true)
	f.closeCalls.Add(1)
	return nil
}

type remoteTerminalHarness struct {
	mu       sync.Mutex
	calls    []remoteTerminalOpenParams
	backends []*fakeRemoteTerminalBackend
}

func (h *remoteTerminalHarness) count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.calls)
}

func (h *remoteTerminalHarness) call(i int) remoteTerminalOpenParams {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.calls[i]
}

func (h *remoteTerminalHarness) backend(i int) *fakeRemoteTerminalBackend {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.backends[i]
}

func remoteTerminalTestView() (*View, *remoteTerminalHarness) {
	m := deviceUIModel()
	m.Connections = []app.DeviceConnection{
		(app.DeviceConnection{
			ID:       "air",
			Name:     "MacBook Air",
			DeviceID: "B",
			Home:     "/Users/shinya",
			SSH:      transport.SSH{Target: "shinya@192.168.1.20", Port: 2222, Worker: "/usr/local/bin/shioji-worker"},
		}).Normalized(),
		(app.DeviceConnection{
			ID:       "offline-box",
			Name:     "离线机器",
			DeviceID: "C",
			SSH:      transport.SSH{Target: "shinya@192.168.1.30", Worker: "/usr/local/bin/shioji-worker"},
		}).Normalized(),
	}
	m.ApplyDeviceUpdate("air", func(p *app.Model) {
		p.Connected = true
		p.ConnectionEpoch = "b"
		p.Readiness = domain.Readiness{State: "ready"}
		p.ApplySnapshot(domain.Snapshot{
			DeviceID:   "B",
			Generation: "b",
			Workspaces: []domain.Workspace{{
				ID:       "ws-air",
				DeviceID: "B",
				Name:     "Shioji Remote",
				Folders:  []string{"/Users/shinya/work/shioji"},
			}},
		})
	})
	m.DeviceStates["offline-box"] = &app.DeviceState{Connected: false}
	m.WorkspaceID = "ws-air"
	m.Connected = true
	m.RefreshDevices()

	v := New(m, nil, "")
	h := &remoteTerminalHarness{}
	rt := v.ensureRemoteTerminal()
	rt.noNativeWindow = true
	rt.opener = func(params remoteTerminalOpenParams) (remoteTerminalBackend, app.RemoteTerminalRoute, error) {
		b := &fakeRemoteTerminalBackend{}
		h.mu.Lock()
		h.calls = append(h.calls, params)
		h.backends = append(h.backends, b)
		h.mu.Unlock()
		return b, app.RemoteTerminalRoute{
			ConnectionID: params.ConnectionID,
			DeviceID:     params.DeviceID,
			DeviceName:   params.DeviceName,
			RouteKind:    "直连 SSH",
			TargetLabel:  "shinya@192.168.1.20",
		}, nil
	}
	return v, h
}

func waitForCondition(t *testing.T, timeout time.Duration, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("timed out waiting for condition")
}

func TestRemoteTerminalEntryPointsInDeviceDetailsPopoverAndQuickSidebar(t *testing.T) {
	v, h := remoteTerminalTestView()

	// 1. Device Details entry point: absent for local device, enabled for connected remote device.
	v.devices = true
	v.deviceSelected = "local"
	ui := n.NewTester(v.View, 1240, 820)
	if _, ok := ui.Find("打开 SSH 终端"); ok {
		t.Fatal("local device details must not show remote SSH terminal action")
	}

	v.deviceSelected = "air"
	v.Sync()
	ui.Frame()
	if err := ui.Click("打开 SSH 终端"); err != nil {
		t.Fatalf("remote device details missing SSH terminal button: %v", err)
	}
	waitForCondition(t, time.Second, func() bool { return h.count() == 1 })
	if p := h.call(0); p.ConnectionID != "air" || p.Workdir != "" {
		t.Fatalf("unexpected open params from device details: %+v", p)
	}

	// 2. Toolbar Device Health Popover: auto-passes active remote workspace directory.
	v.devices = false
	v.Sync()
	ui.Frame()
	if err := ui.Click("当前设备"); err != nil {
		t.Fatalf("toolbar device health trigger missing: %v", err)
	}
	ui.Advance(time.Second)
	if err := ui.Click("打开 SSH 终端"); err != nil {
		t.Fatalf("device popover missing SSH terminal action: %v", err)
	}
	waitForCondition(t, time.Second, func() bool { return h.count() == 2 })
	if p := h.call(1); p.ConnectionID != "air" || p.Workdir != "/Users/shinya/work/shioji" {
		t.Fatalf("expected popover open to pass active remote workspace dir, got %+v", p)
	}

	// 3. Global Sidebar quick Devices panel: only online remote device gets quick terminal icon.
	if err := ui.Click("设备"); err != nil {
		t.Fatalf("global sidebar devices launcher missing: %v", err)
	}
	ui.Advance(time.Second)
	if _, ok := ui.Find("打开 SSH 终端：离线机器"); ok {
		t.Fatal("offline remote device must not show quick SSH terminal button")
	}
	if err := ui.Click("打开 SSH 终端：MacBook Air"); err != nil {
		t.Fatalf("quick devices panel missing SSH terminal button: %v", err)
	}
	waitForCondition(t, time.Second, func() bool { return h.count() == 3 })
	if p := h.call(2); p.ConnectionID != "air" {
		t.Fatalf("unexpected quick sidebar open params: %+v", p)
	}

	// Main view CloseTransient closes all open terminal backends.
	v.CloseTransient()
	if v.remoteTerminal != nil {
		t.Fatal("CloseTransient should clear remoteTerminal reference")
	}
	for i := range 3 {
		if !h.backend(i).closed.Load() {
			t.Fatalf("backend %d was not closed by CloseTransient", i)
		}
	}
}

func TestRemoteTerminalWindowTabsShortcutsFindDisconnectAndCleanup(t *testing.T) {
	v, h := remoteTerminalTestView()
	rt := v.ensureRemoteTerminal()

	if !rt.Open("air", "/Users/shinya/work/shioji") {
		t.Fatal("expected first tab to open")
	}
	waitForCondition(t, time.Second, func() bool {
		tab := rt.activeTab()
		if tab == nil {
			return false
		}
		b, phase, _, _, _, _, _, _ := tab.snapshot()
		return b != nil && phase == remoteTermRunning
	})

	win := n.NewTester(rt.View, 960, 620)
	win.Frame()

	// Open second tab via Cmd+T routed through terminal OnKey callback.
	if !h.call(0).OnKey(n.Cmd, n.KeyT) {
		t.Fatal("Cmd+T should open a new tab on current device")
	}
	waitForCondition(t, time.Second, func() bool {
		rt.mu.Lock()
		nTabs := len(rt.tabs)
		rt.mu.Unlock()
		return nTabs == 2 && h.count() == 2
	})
	win.Frame()

	// Switch back to tab 1 via Cmd+1, then ClearScreen via Cmd+K.
	if !h.call(1).OnKey(n.Cmd, n.Key1) {
		t.Fatal("Cmd+1 should select first tab")
	}
	firstID := rt.activeTab().id
	if !h.call(0).OnKey(n.Cmd, n.KeyK) {
		t.Fatal("Cmd+K should clear screen")
	}
	b0 := h.backend(0)
	b0.mu.Lock()
	clears := b0.clearCalls
	b0.mu.Unlock()
	if clears != 1 {
		t.Fatalf("expected ClearScreen call on first backend, got %d", clears)
	}

	// Open Find bar via Cmd+F, drive search status update, click Next/Prev, then close.
	if !h.call(0).OnKey(n.Cmd, n.KeyF) {
		t.Fatal("Cmd+F should open find bar")
	}
	win.Frame()
	if _, ok := win.Find("终端查找栏"); !ok {
		t.Fatal("expected inline find bar after Cmd+F")
	}
	rt.mu.Lock()
	rt.findQuery = "error"
	rt.mu.Unlock()
	h.call(0).OnSearch(terminal.SearchStatus{Total: 3, Selected: 1})
	win.Frame()
	if !win.HasText("1 / 3") {
		t.Fatalf("expected match count '1 / 3', got texts: %v", win.Texts())
	}
	if err := win.Click("下一个匹配"); err != nil {
		t.Fatalf("find-next click failed: %v", err)
	}
	if err := win.Click("上一个匹配"); err != nil {
		t.Fatalf("find-prev click failed: %v", err)
	}
	b0.mu.Lock()
	sNext, sPrev := b0.searchNext, b0.searchPrev
	b0.mu.Unlock()
	if sNext != 1 || sPrev != 1 {
		t.Fatalf("expected search next/prev calls, got next=%d prev=%d", sNext, sPrev)
	}
	if err := win.Click("关闭查找"); err != nil {
		t.Fatalf("find-close click failed: %v", err)
	}
	win.Frame()
	if _, ok := win.Find("终端查找栏"); ok {
		t.Fatal("find bar should close")
	}

	// Simulate SSH exit: banner appears while terminal view stays mounted for scrollback copy.
	h.call(0).OnExit(255)
	win.Frame()
	if _, ok := win.Find("终端断线横幅"); !ok {
		t.Fatal("expected disconnected banner on SSH exit")
	}
	if _, ok := win.Find("远程 SSH 终端：MacBook Air · shioji"); !ok {
		t.Fatal("terminal canvas should remain mounted on disconnect to preserve scrollback")
	}

	// Reconnect closes old backend and opens a fresh one.
	if err := win.Click("重新连接"); err != nil {
		t.Fatalf("reconnect button click failed: %v", err)
	}
	waitForCondition(t, time.Second, func() bool { return h.count() == 3 })
	if !h.backend(0).closed.Load() {
		t.Fatal("reconnecting must close previous backend")
	}
	if rt.activeTab().id != firstID {
		t.Fatal("reconnecting must keep same tab active")
	}

	// Closing tab via Cmd+W closes its backend cleanly.
	if !h.call(2).OnKey(n.Cmd, n.KeyW) {
		t.Fatal("Cmd+W should close active tab")
	}
	if !h.backend(2).closed.Load() {
		t.Fatal("closing tab must close its backend")
	}
	rt.Close()
	if !h.backend(1).closed.Load() {
		t.Fatal("closing window must close all remaining backends")
	}
}

func TestRemoteTerminalLateOpenAfterCloseAndErrorBannerActions(t *testing.T) {
	v, _ := remoteTerminalTestView()
	rt := v.ensureRemoteTerminal()

	// 1. Late opener result after tab closes must immediately close the leaked backend.
	release := make(chan struct{})
	lateBackend := &fakeRemoteTerminalBackend{}
	rt.opener = func(params remoteTerminalOpenParams) (remoteTerminalBackend, app.RemoteTerminalRoute, error) {
		<-release
		return lateBackend, app.RemoteTerminalRoute{RouteKind: "Tailnet"}, nil
	}
	if !rt.Open("air", "") {
		t.Fatal("expected tab to open")
	}
	tabID := rt.activeTab().id
	rt.CloseTab(tabID)
	close(release)
	waitForCondition(t, time.Second, func() bool { return lateBackend.closed.Load() })

	// 2. Connection error shows failed banner with Device Details and Retry buttons.
	var attempts atomic.Int32
	rt.opener = func(params remoteTerminalOpenParams) (remoteTerminalBackend, app.RemoteTerminalRoute, error) {
		if attempts.Add(1) == 1 {
			return nil, app.RemoteTerminalRoute{RouteKind: "Tailnet", TargetLabel: "shinya@100.88.0.102"}, errors.New("主机密钥校验失败")
		}
		return &fakeRemoteTerminalBackend{}, app.RemoteTerminalRoute{RouteKind: "Tailnet", TargetLabel: "shinya@100.88.0.102"}, nil
	}
	if !rt.Open("air", "") {
		t.Fatal("expected tab to open for error test")
	}
	waitForCondition(t, time.Second, func() bool {
		_, phase, _, _, _, _, _, _ := rt.activeTab().snapshot()
		return phase == remoteTermFailed
	})
	win := n.NewTester(rt.View, 960, 620)
	win.Frame()
	if _, ok := win.Find("终端连接失败横幅"); !ok || !win.HasText("主机密钥校验失败") {
		t.Fatalf("expected failed banner with error text, got: %v", win.Texts())
	}
	if err := win.Click("设备详情"); err != nil {
		t.Fatalf("device details action missing on failed banner: %v", err)
	}
	if !v.devices || v.deviceSelected != "air" {
		t.Fatalf("expected main view to reveal device details for 'air', got devices=%v selected=%q", v.devices, v.deviceSelected)
	}
	if err := win.Click("重试"); err != nil {
		t.Fatalf("retry action missing on failed banner: %v", err)
	}
	waitForCondition(t, time.Second, func() bool {
		_, phase, _, _, _, _, _, _ := rt.activeTab().snapshot()
		return phase == remoteTermRunning
	})
	rt.Close()
}

func TestRemoteTerminalOpenLinkForwardsLocalhostAndSkipsExternal(t *testing.T) {
	v, h := remoteTerminalTestView()
	ctrl := app.NewDeviceController("", "A", v.Model.Connections, "", nil)
	v.Controller = ctrl
	rt := v.ensureRemoteTerminal()

	if !rt.Open("air", "") {
		t.Fatal("expected tab to open")
	}
	waitForCondition(t, time.Second, func() bool { return h.count() == 1 })

	if h.call(0).OpenLink("https://example.com/docs") {
		t.Fatal("external URL should return false so default handler opens it")
	}
	if !h.call(0).OpenLink("http://localhost:3000/dashboard") {
		t.Fatal("localhost URL on remote device should be intercepted for Shioji port forwarding")
	}
	rt.Close()
}

func TestRemoteTerminalTitlebarAlignmentAndFullscreenInsets(t *testing.T) {
	p := remoteTerminalTrafficLightPosition()
	if p == nil || p.X != 14 || p.Y != 13 {
		t.Fatalf("unexpected remote terminal traffic light position: %+v", p)
	}

	v, h := remoteTerminalTestView()
	rt := v.ensureRemoteTerminal()
	if !rt.Open("air", "") {
		t.Fatal("expected tab to open")
	}
	waitForCondition(t, time.Second, func() bool { return h.count() == 1 })

	win := n.NewTester(rt.View, 960, 620)
	// Windowed macOS state: 16pt traffic light frame at (14, 13) yields TitleBar{Height: 42, Left: 68, Bottom: 29}.
	win.SetTitleBar(n.TitleBar{Height: 42, Left: 68, Bottom: 29})
	win.Frame()

	barRect, ok := win.Find("终端顶栏")
	if !ok {
		t.Fatal("terminal titlebar missing")
	}
	if barRect.H != 42 {
		t.Fatalf("expected titlebar height 42, got %.1f", barRect.H)
	}
	tabRect, ok := win.Find("终端标签：MacBook Air")
	if !ok {
		t.Fatal("active terminal tab missing")
	}
	findRect, ok := win.Find("查找终端输出")
	if !ok {
		t.Fatal("find action button missing")
	}
	if tabRect.X < 68+12 {
		t.Fatalf("tab should clear traffic lights by >=12pt, got tab.X=%.1f", tabRect.X)
	}
	trafficCenterY := float32(42) / 2
	tabCenterY := tabRect.Y + tabRect.H/2
	findCenterY := findRect.Y + findRect.H/2
	if diff := tabCenterY - trafficCenterY; diff < -1 || diff > 1 {
		t.Fatalf("tab vertical center %.1f misaligned with traffic light center %.1f", tabCenterY, trafficCenterY)
	}
	if diff := findCenterY - tabCenterY; diff < -0.5 || diff > 0.5 {
		t.Fatalf("right action vertical center %.1f misaligned with tab center %.1f", findCenterY, tabCenterY)
	}

	// Fullscreen state: native controls hide (zero TitleBar), tab collapses cleanly to left edge padding.
	win.SetTitleBar(n.TitleBar{})
	win.Frame()
	fsTabRect, ok := win.Find("终端标签：MacBook Air")
	if !ok {
		t.Fatal("active terminal tab missing in fullscreen")
	}
	if fsTabRect.X != 12 {
		t.Fatalf("expected fullscreen tab.X=12 without stranded traffic-light gap, got %.1f", fsTabRect.X)
	}
	rt.Close()
}

func TestRemoteTerminalToolbarButtonsShowSingleTooltipOnHover(t *testing.T) {
	v, h := remoteTerminalTestView()
	rt := v.ensureRemoteTerminal()
	if !rt.Open("air", "") {
		t.Fatal("expected tab to open")
	}
	waitForCondition(t, time.Second, func() bool { return h.count() == 1 })

	win := n.NewTester(rt.View, 960, 620)
	win.Frame()

	for _, tc := range []struct {
		button  string
		tooltip string
	}{
		{button: "新建远程终端标签", tooltip: "新建标签 (⌘T)"},
		{button: "查找终端输出", tooltip: "查找 (⌘F)"},
		{button: "重新连接终端", tooltip: "重新连接"},
		{button: "清屏", tooltip: "清屏 (⌘K)"},
	} {
		rect, ok := win.Find(tc.button)
		if !ok {
			t.Fatalf("missing toolbar button %q", tc.button)
		}
		win.MoveTo(n.Point{X: rect.X + rect.W/2, Y: rect.Y + rect.H/2})
		win.Advance(800 * time.Millisecond)

		var tips []n.AccessInfo
		for _, node := range win.AccessAll() {
			if node.Role == n.RoleTooltip {
				tips = append(tips, node)
			}
		}
		if len(tips) != 1 {
			t.Fatalf("hovering %q produced %d tooltip overlays, want 1: %+v", tc.button, len(tips), tips)
		}
		if tips[0].Name != tc.tooltip && !win.HasText(tc.tooltip) {
			t.Fatalf("hovering %q showed tooltip %q (texts=%v), want %q", tc.button, tips[0].Name, win.Texts(), tc.tooltip)
		}
	}
	rt.Close()
}

func TestRemoteTerminalFontAndSizeSettingsApplyLiveToOpenTabs(t *testing.T) {
	v, h := remoteTerminalTestView()
	v.Model.Preferences.CodeFont = "Menlo"
	v.Model.Preferences.TerminalFont = ""
	v.Model.Preferences.TerminalFontSize = 15

	rt := v.ensureRemoteTerminal()
	if !rt.Open("air", "") {
		t.Fatal("expected tab to open")
	}
	waitForCondition(t, time.Second, func() bool { return h.count() == 1 })
	if got := h.call(0); got.Font != "Menlo" || got.FontSize != 15 {
		t.Fatalf("expected initial terminal params Font=Menlo FontSize=15, got Font=%q FontSize=%v", got.Font, got.FontSize)
	}

	s := NewSettings(v)
	s.fonts = []n.FontFamily{
		{Name: "Menlo", Monospaced: true},
		{Name: "Maple Mono NF CN", Monospaced: true},
		{Name: "JetBrainsMono Nerd Font", Monospaced: false},
		{Name: "Helvetica", Monospaced: false},
	}
	s.fontResults = make(chan []n.FontFamily)

	settingsUI := n.NewTester(s.View, 968, 920)
	v.Sync()
	settingsUI.Frame()

	// Pick custom Nerd Font in Settings -> 外观 -> 终端字体.
	if err := settingsUI.Click("设置终端字体"); err != nil {
		t.Fatalf("terminal font picker missing: %v", err)
	}
	settingsUI.Advance(150 * time.Millisecond)
	if !settingsUI.HasText("JetBrainsMono Nerd Font") {
		t.Fatalf("expected Nerd Font candidate even without monospace trait, texts: %v", settingsUI.Texts())
	}
	if err := settingsUI.Click("Maple Mono NF CN"); err != nil {
		t.Fatalf("failed to select Maple Mono NF CN: %v", err)
	}
	settingsUI.Advance(150 * time.Millisecond)

	// Pick custom terminal font size in Settings -> 外观 -> 终端字号.
	if err := settingsUI.Click("设置终端字号"); err != nil {
		t.Fatalf("terminal font size picker missing: %v", err)
	}
	settingsUI.Advance(150 * time.Millisecond)
	if err := settingsUI.Click("16 px"); err != nil {
		t.Fatalf("failed to select 16 px terminal font size: %v", err)
	}
	settingsUI.Advance(150 * time.Millisecond)

	if v.Model.Preferences.TerminalFont != "Maple Mono NF CN" || v.Model.Preferences.TerminalFontSize != 16 {
		t.Fatalf("unexpected terminal preferences: font=%q size=%d", v.Model.Preferences.TerminalFont, v.Model.Preferences.TerminalFontSize)
	}

	b := h.backend(0)
	b.mu.Lock()
	fonts := append([]terminal.Font(nil), b.fonts...)
	b.mu.Unlock()
	if len(fonts) == 0 {
		t.Fatal("expected live SetFont call on open terminal tab")
	}
	last := fonts[len(fonts)-1]
	if last.Family != "Maple Mono NF CN, monospace" || last.Size != 16 {
		t.Fatalf("unexpected live terminal font update: %+v", last)
	}

	// Verify Settings search indexes both terminal font and terminal font size.
	settingsUI.Click("搜索设置")
	settingsUI.Type("终端")
	settingsUI.Advance(200 * time.Millisecond)
	if !settingsUI.HasText("外观 · 终端字体") || !settingsUI.HasText("外观 · 终端字号") {
		t.Fatalf("expected terminal font settings in search results, got: %v", settingsUI.Texts())
	}
	rt.Close()
}

func TestEmbeddedTerminalFollowsTerminalFontSizeSettingsWithoutZoomPill(t *testing.T) {
	m, v := buildReferenceAuditFixture(time.Now())
	m.Preferences.CodeFont = "Menlo"
	m.Preferences.TerminalFont = ""
	m.Preferences.TerminalFontSize = 15
	m.Inspectors[m.SessionID] = true
	v.selectUnifiedInspectorTab(m.SessionID, "terminal")

	activeBackend := &fakeRemoteTerminalBackend{}
	inactiveBackend := &fakeRemoteTerminalBackend{}
	panel := v.embeddedTerminalFor(m.SessionID)
	panel.opened = true
	panel.activeID = "et-1"
	panel.tabs = []*embeddedTerminalTab{
		{id: "et-1", index: 1, title: "zsh · shioji", phase: remoteTermRunning, backend: activeBackend},
		{id: "et-2", index: 2, title: "zsh · shioji #2", phase: remoteTermRunning, backend: inactiveBackend},
	}

	tester := n.NewTester(v.View, 1280, 800)
	v.Sync()
	tester.Frame()
	tester.Advance(400 * time.Millisecond)

	if !tester.HasText("新建终端标签") {
		t.Fatalf("expected embedded terminal view to render, texts: %v", tester.Texts())
	}
	for _, forbidden := range []string{"终端局部字号缩放", "缩小终端字号", "放大终端字号", "重置终端字号"} {
		if tester.HasText(forbidden) {
			t.Fatalf("embedded terminal must not render persistent zoom control %q", forbidden)
		}
	}

	activeBackend.mu.Lock()
	if len(activeBackend.fonts) == 0 {
		activeBackend.mu.Unlock()
		t.Fatal("expected embedded terminal to apply configured terminal font and size")
	}
	initial := activeBackend.fonts[len(activeBackend.fonts)-1]
	activeBackend.mu.Unlock()
	if initial.Family != "Menlo, monospace" || initial.Size != 15 {
		t.Fatalf("unexpected initial embedded terminal font: %+v", initial)
	}

	s := NewSettings(v)
	s.fonts = []n.FontFamily{
		{Name: "Menlo", Monospaced: true},
		{Name: "Maple Mono NF CN", Monospaced: true},
	}
	s.fontResults = make(chan []n.FontFamily)
	settingsUI := n.NewTester(s.View, 968, 920)
	settingsUI.Frame()

	if err := settingsUI.Click("设置终端字号"); err != nil {
		t.Fatalf("terminal font size picker missing: %v", err)
	}
	settingsUI.Advance(150 * time.Millisecond)
	if err := settingsUI.Click("18 px"); err != nil {
		t.Fatalf("failed to select 18 px terminal font size: %v", err)
	}
	settingsUI.Advance(150 * time.Millisecond)

	for name, b := range map[string]*fakeRemoteTerminalBackend{"active": activeBackend, "inactive": inactiveBackend} {
		b.mu.Lock()
		if len(b.fonts) == 0 {
			b.mu.Unlock()
			t.Fatalf("expected %s embedded terminal tab to receive live font size update", name)
		}
		got := b.fonts[len(b.fonts)-1]
		b.mu.Unlock()
		if got.Family != "Menlo, monospace" || got.Size != 18 {
			t.Fatalf("unexpected %s embedded terminal font after settings change: %+v", name, got)
		}
	}
}

func TestEmbeddedLocalTerminalOpensSynchronouslyOnceLibraryPreloaded(t *testing.T) {
	if err := terminal.Load(); err != nil {
		t.Skipf("libghostty-vt unavailable in test environment: %v", err)
	}
	terminalLibraryReady.Store(true)

	m, v := buildReferenceAuditFixture(time.Now())
	panel := v.embeddedTerminalFor(m.SessionID)
	v.openEmbeddedTerminalTab(panel)

	panel.mu.Lock()
	if len(panel.tabs) != 1 {
		panel.mu.Unlock()
		t.Fatalf("expected 1 tab, got %d", len(panel.tabs))
	}
	tab := panel.tabs[0]
	panel.mu.Unlock()
	defer v.closeEmbeddedTerminalTab(panel, tab.id)

	backend, phase, _, errText, _ := tab.snapshot()
	if phase != remoteTermRunning || backend == nil {
		t.Fatalf("expected synchronous running backend once library is preloaded, got phase=%v backend=%v err=%q", phase, backend, errText)
	}
}

func TestRemoteTerminalReopenClearsFind(t *testing.T) {
	v, h := remoteTerminalTestView()
	w := v.ensureRemoteTerminal()
	open := func(id string) {
		t.Helper()
		if !w.Open(id, "") {
			t.Fatalf("cannot open terminal on %s", id)
		}
		tab := w.activeTab()
		waitForCondition(t, time.Second, func() bool {
			b, _, _, _, _, _, _, _ := tab.snapshot()
			return b != nil
		})
	}
	open("air")
	win := n.NewTester(w.View, 960, 620)
	w.openFind()
	win.Frame()
	if _, found := win.Find("终端查找栏"); !found {
		t.Fatal("missing find before close")
	}
	w.mu.Lock()
	w.findQuery = "old-search"
	w.mu.Unlock()
	w.postSync()
	win.Frame()
	first := h.backend(0)
	first.mu.Lock()
	query := first.searchQuery
	first.mu.Unlock()
	win.Close()
	w.closeAllTabs()
	if query != "old-search" {
		t.Fatal("first terminal never applied the query")
	}
	v.Model.DeviceStates["offline-box"].Connected = true
	open("offline-box")
	win = n.NewTester(w.View, 960, 620)
	defer win.Close()
	defer w.Close()
	win.Frame()
	b := h.backend(1)
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, found := win.Find("终端查找栏"); found || b.searchQuery != "" {
		t.Fatalf("new terminal showed search bar=%t previous query applied=%q", found, b.searchQuery)
	}
}
