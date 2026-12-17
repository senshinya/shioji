package ui

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

func buildReferenceAuditFixture(now time.Time) (*app.Model, *View) {
	m := app.NewModel()
	m.FirstRun = false
	m.Connected = true
	m.WorkerMinor = protocol.WorkspaceFilesMinor + 10
	m.LocalDeviceID = "dev-local"
	m.LocalDeviceName = "当前 Mac"
	m.Connections = []app.DeviceConnection{
		{ID: "studio", Name: "Mac Studio", DeviceID: "studio"},
	}

	repoDir, _ := filepath.Abs(filepath.Join("..", ".."))
	wsMain := domain.Workspace{
		ID:       "ws-shioji",
		DeviceID: "dev-local",
		Name:     "shioji",
		Folders:  []string{repoDir},
	}
	wsMobile := domain.Workspace{
		ID:       "ws-mobile",
		DeviceID: "studio",
		Name:     "shioji-mobile",
		Folders:  []string{"/Users/shinya/src/shioji-mobile"},
	}

	tStart1 := now.Add(-147 * time.Second)
	tStart2 := now.Add(-48 * time.Second)
	tDoneUnread := now.Add(-8 * time.Minute)
	tDoneAGY := now.Add(-18 * time.Minute)
	tRead := now.Add(-2 * time.Hour)
	tYesterday := now.Add(-26 * time.Hour)

	sessions := []domain.Session{
		{ID: "s-needs-1", WorkspaceID: wsMain.ID, Title: "审批权限回调核对", HarnessID: "claude", Status: domain.ExecutionRunning},
		{ID: "s-needs-2", WorkspaceID: wsMain.ID, Title: "DeepSeek 成本压测", HarnessID: "deepseek", Status: domain.ExecutionRunning},
		{ID: "s-needs-3", WorkspaceID: wsMobile.ID, Title: "AGY 键盘避让检查", HarnessID: "antigravity", Status: domain.ExecutionRunning},
		{ID: "s-needs-4", WorkspaceID: wsMobile.ID, Title: "签名证书过期提醒", HarnessID: "codex", Status: domain.ExecutionRunning},
		{ID: "s-work-1", WorkspaceID: wsMain.ID, Title: "MyGo 列表虚拟化回归", HarnessID: "claude", Status: domain.ExecutionRunning},
		{ID: "s-work-2", WorkspaceID: wsMain.ID, Title: "Codex app-server 升级", HarnessID: "codex", Status: domain.ExecutionRunning},
		{ID: "s-unread-claude", WorkspaceID: wsMain.ID, Title: "图片超出宽度修复", HarnessID: "claude", Status: domain.ExecutionCompleted, ContextUsage: &domain.ContextUsage{UsedTokens: new(int64(97420)), LimitTokens: new(int64(200000))}},
		{ID: "s-unread-agy", WorkspaceID: wsMain.ID, Title: "AGY 附件同步校验", HarnessID: "antigravity", Status: domain.ExecutionCompleted},
		{ID: "s-failed-ds", WorkspaceID: wsMain.ID, Title: "DeepSeek 分块超时排查", HarnessID: "deepseek", Status: domain.ExecutionFailed},
		{ID: "s-read-codex", WorkspaceID: wsMobile.ID, Title: "历史修改散沙退场优化", HarnessID: "codex", Status: domain.ExecutionCompleted},
	}

	m.Snapshot = domain.Snapshot{
		DeviceID:   "dev-local",
		Workspaces: []domain.Workspace{wsMain, wsMobile},
		Sessions:   sessions,
		SessionInputTimes: map[string]time.Time{
			"s-needs-1":       now.Add(-2 * time.Minute),
			"s-needs-2":       now.Add(-4 * time.Minute),
			"s-needs-3":       now.Add(-9 * time.Minute),
			"s-needs-4":       now.Add(-15 * time.Minute),
			"s-work-1":        tStart1,
			"s-work-2":        tStart2,
			"s-unread-claude": tDoneUnread,
			"s-unread-agy":    tDoneAGY,
			"s-failed-ds":     tRead,
			"s-read-codex":    tYesterday,
		},
	}

	m.Readiness = domain.Readiness{
		State:     domain.RuntimeReady,
		HarnessID: "claude",
		Harnesses: []domain.HarnessInfo{
			{ID: "claude", Name: "Claude", Icon: "claude", State: domain.RuntimeReady},
			{ID: "codex", Name: "Codex", Icon: "openai", State: domain.RuntimeReady},
			{ID: "deepseek", Name: "DeepSeek", Icon: "deepseek", State: domain.RuntimeReady},
			{ID: "antigravity", Name: "Antigravity", Icon: "antigravity", State: domain.RuntimeReady},
		},
		Models: []domain.Model{{ID: "claude-opus-5-5", Name: "Opus 5.5"}},
	}

	m.WorkspaceID = wsMain.ID
	m.SessionID = "s-unread-claude"
	m.SetSessionMuted("s-work-1", true)
	m.SetSessionMuted("s-needs-1", true)

	// Mark two completed sessions as unread for colored->gray visual verification.
	m.CompletedReplies = map[string]app.CompletedReply{
		"s-unread-claude": {TurnID: "turn-1", Unread: true},
		"s-unread-agy":    {TurnID: "turn-agy", Unread: true},
	}

	for _, id := range []string{"s-needs-1", "s-needs-2", "s-needs-3", "s-needs-4"} {
		m.Details[id] = domain.SessionDetail{
			Session:  sessions[0],
			Requests: []domain.PendingRequest{{ID: "req-" + id, SessionID: id, State: "pending"}},
		}
	}
	m.Details["s-work-1"] = domain.SessionDetail{
		Session: sessions[4],
		Turns:   []domain.Turn{{ID: "tw1", Status: domain.ExecutionRunning, StartedAt: &tStart1}},
	}
	m.Details["s-work-2"] = domain.SessionDetail{
		Session: sessions[5],
		Turns:   []domain.Turn{{ID: "tw2", Status: domain.ExecutionRunning, StartedAt: &tStart2}},
	}

	replyMD := "已完成多设备 Worker 延迟与渲染核对，结果如下：\n\n" +
		"| 执行设备 | 活跃路径 | 端到端 RTT | 断线恢复 |\n" +
		"| --- | --- | --- | --- |\n" +
		"| 本机 Mac | Local Unix Socket | < 1 ms | 即时 |\n" +
		"| Mac Studio | Tailnet Direct | 14 ms | 380 ms |\n" +
		"| Mac mini | DERP (Tokyo) | 62 ms | 910 ms |\n\n" +
		"```go\nfunc formatContextCompact(used int64) string {\n\tif used >= 1000 {\n\t\treturn fmt.Sprintf(\"%dk\", used/1000)\n\t}\n\treturn strconv.FormatInt(used, 10)\n}\n```"

	completedAt := tDoneUnread
	durMS := int64(79000)
	inTok, outTok, cacheTok := int64(18400), int64(2100), int64(14200)
	m.Details["s-unread-claude"] = domain.SessionDetail{
		Session: sessions[6],
		Turns: []domain.Turn{{
			ID:                "turn-1",
			Status:            domain.ExecutionCompleted,
			CompletedAt:       &completedAt,
			DurationMS:        &durMS,
			InputTokens:       &inTok,
			OutputTokens:      &outTok,
			CachedInputTokens: &cacheTok,
		}},
		Items: []domain.Item{
			{ID: "u1", TurnID: "turn-1", Kind: "user", SentAt: &tDoneUnread, Text: "帮我核对一下多设备连接延迟，并列出精简上下文计数逻辑。", Order: 1, Final: true},
			{ID: "a1", TurnID: "turn-1", Kind: "assistant", Text: replyMD, Order: 2, Final: true},
		},
		Plan: &domain.Plan{
			Steps: []domain.PlanStep{
				{Text: "约束聊天列内图片最大宽度", Status: "completed"},
				{Text: "验证亮暗主题与悬浮图标轨过渡", Status: "in_progress"},
				{Text: "导出原生实拍截图至画板 Verify 页", Status: "pending"},
			},
		},
	}

	gitKey := "session:s-unread-claude"
	m.GitStatuses[gitKey] = domain.GitStatus{
		Applicable: true,
		Branch:     "desktop-native-mygo",
		Head:       "ca6b7212",
		Branches:   []string{"desktop-native-mygo", "main", "feat/sidebar-rail"},
	}

	v := New(m, nil, "")
	a1, d1 := 280, 0
	a2, d2 := 210, 0
	a3, d3 := 142, 68
	v.changesFor("s-unread-claude").Files = []domain.ChangedFile{
		{Path: "internal/ui/inspector_rail.go", Added: &a1, Removed: &d1, Kind: "added"},
		{Path: "internal/ui/nav_history.go", Added: &a2, Removed: &d2, Kind: "added"},
		{Path: "internal/ui/navigation.go", Added: &a3, Removed: &d3, Kind: "modified"},
	}
	v.changesFor("s-unread-claude").load = changesLoaded
	return m, v
}

func saveReferenceAuditPNG(t *testing.T, tester *n.Tester, name string) {
	t.Helper()
	dir := filepath.Join("..", "..", ".artideck", "artifacts", "artboard", "ui-reference-audit", "pages", "verify")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, tester.Image()); err != nil {
		t.Fatal(err)
	}
}

// macViewWithTrafficLights wraps v.View with macOS AppKit's exact traffic-light
// geometry at WindowTrafficLightPosition() ({X: 16, Y: 16}, diameter 12, pitch 20)
// for headless macOS verification screenshots.
func macViewWithTrafficLights(v *View) func() {
	return func() {
		n.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			v.View()
			pos := WindowTrafficLightPosition()
			lights := []struct {
				fill, stroke s.Color
			}{
				{s.Hex("#FF5F57"), s.Hex("#E0443E")},
				{s.Hex("#FEBC2E"), s.Hex("#DEA123")},
				{s.Hex("#28C840"), s.Hex("#1AAB29")},
			}
			// TODO(mygo 1.0): .Left(float32(pos.X)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Left(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Top(float32(pos.Y)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Top(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			n.Box().Key("macos-traffic-lights").Style(s.Position(s.Absolute), s.Left(float32(pos.X)), s.Top(float32(pos.Y)), s.Width(52), s.Height(12)).PassThrough(true).Draw(func(p *n.Painter, r n.Rect) {
				for i, l := range lights {
					cx := r.X + float32(i)*20 + 6
					cy := r.Y + 6
					var circle n.Path
					circle.Circle(cx, cy, 6)
					p.FillPath(&circle, l.fill)
					p.StrokePath(&circle, 0.5, l.stroke)
				}
			})
		})
	}
}

func TestUIReferenceAuditFeaturesAndVerifyScreenshots(t *testing.T) {
	now := time.Now()
	save := os.Getenv("SHIOJI_SAVE_VERIFY") == "1"

	// 1. Dark & Light full workspace: flush left sidebar, 4 native-colored harnesses,
	//    pinned Needs/Working + N more, borderless top bar, single branch picker,
	//    inline 97k context meter, Markdown tables without a toolbar, icon-only code buttons, and collapsed floating capsule rail.
	for _, dark := range []bool{true, false} {
		m, v := buildReferenceAuditFixture(now)
		if dark {
			m.Preferences.Appearance = "dark"
		} else {
			m.Preferences.Appearance = "light"
		}
		tester := n.NewTester(macViewWithTrafficLights(v), 1280, 800)
		tester.SetDark(dark)
		tester.SetScale(2)
		tester.Advance(600 * time.Millisecond)

		if !tester.HasText("检查器悬浮入口") {
			t.Fatalf("dark=%v: expected collapsed floating capsule rail", dark)
		}
		if !tester.HasText("desktop-native-mygo") {
			t.Fatalf("dark=%v: expected top-bar branch picker", dark)
		}
		if !tester.HasText("97k") {
			t.Fatalf("dark=%v: expected inline 97k context meter readout", dark)
		}
		if !tester.HasText("展开其余 2 项") {
			t.Fatalf("dark=%v: expected Needs You >3 N more fold button", dark)
		}
		if !tester.HasText("端到端 RTT") || tester.HasText("复制表格") || tester.HasText("导出 CSV") {
			t.Fatalf("dark=%v: expected Markdown table without a toolbar", dark)
		}
		// Verify descending last-active order inside 进行中 (00:48 above 02:27) and 今天 (open completed above failed).
		assertAbove := func(higher, lower string) {
			r1, ok1 := tester.Find(higher)
			r2, ok2 := tester.Find(lower)
			if !ok1 || !ok2 {
				t.Fatalf("dark=%v: missing row for order check: %q(%v) vs %q(%v)", dark, higher, ok1, lower, ok2)
			}
			if r1.Y >= r2.Y {
				t.Fatalf("dark=%v: expected %q (Y=%.1f) above %q (Y=%.1f)", dark, higher, r1.Y, lower, r2.Y)
			}
		}
		assertAbove("Codex app-server 升级", "MyGo 列表虚拟化回归")
		assertAbove("图片超出宽度修复", "DeepSeek 分块超时排查")
		if save {
			suffix := "light"
			if dark {
				suffix = "dark"
			}
			saveReferenceAuditPNG(t, tester, "mac-overview-floating-rail-"+suffix+".png")
		}
	}

	// 2. Left sidebar collapsed (Cmd+\) + resized wide (320px) + navigation history (< >)
	{
		m, v := buildReferenceAuditFixture(now)
		m.Preferences.Appearance = "dark"
		tester := n.NewTester(macViewWithTrafficLights(v), 1280, 800)
		tester.SetDark(true)
		tester.SetScale(2)
		v.Sync()
		tester.Advance(400 * time.Millisecond)

		// Navigate to another session to verify history stack + back/forward.
		v.navigateSession("s-unread-agy", "ws-shioji")
		tester.Advance(300 * time.Millisecond)
		if !v.canNavigateBack() {
			t.Fatal("expected back navigation to become enabled after switching sessions")
		}
		if !v.navigateHistory(-1) || m.SessionID != "s-unread-claude" {
			t.Fatalf("back navigation failed: session=%s", m.SessionID)
		}
		if !v.canNavigateForward() || !v.navigateHistory(1) || m.SessionID != "s-unread-agy" {
			t.Fatalf("forward navigation failed: session=%s", m.SessionID)
		}
		// Return to primary session and collapse left sidebar.
		v.navigateHistory(-1)
		v.toggleSidebarCollapsed()
		tester.Frame()
		tester.Advance(400 * time.Millisecond)
		if !m.SidebarCollapsed || !tester.HasText("展开侧栏") {
			t.Fatal("expected collapsed sidebar with expand button in top bar")
		}
		if save {
			saveReferenceAuditPNG(t, tester, "mac-sidebar-collapsed-dark.png")
		}

		// Expand and widen left sidebar to 320px (persisted drag width).
		v.toggleSidebarCollapsed()
		m.SidebarWidth = 320
		v.Sync()
		tester.Frame()
		tester.Advance(400 * time.Millisecond)
		if save {
			saveReferenceAuditPNG(t, tester, "mac-sidebar-resized-wide-dark.png")
		}
	}

	// 3. Choreographed morph: Floating Capsule Rail -> Mid-transition -> Expanded Unified Inspector
	//    (no upper/lower split, drag-reordered tab order persisted, widen toggle, embedded terminal tab).
	{
		m, v := buildReferenceAuditFixture(now)
		m.Preferences.Appearance = "dark"
		// Reorder tabs: move terminal right after changes to prove custom icon order persists.
		m.InspectorLayout = app.ReorderUnifiedInspectorView(
			[]string{"changes", "files", "tasks", "agents", "background", "terminal"},
			"changes", "terminal", "files", false,
		)
		tester := n.NewTester(macViewWithTrafficLights(v), 1280, 800)
		tester.SetDark(true)
		tester.SetScale(2)
		v.Sync()
		tester.Advance(400 * time.Millisecond)

		// Trigger opening inspector and capture mid-morph frame at 90ms.
		m.Inspectors["s-unread-claude"] = true
		v.Sync()
		tester.Frame()
		tester.Advance(90 * time.Millisecond)
		if save {
			saveReferenceAuditPNG(t, tester, "mac-rail-to-inspector-morph-mid.png")
		}

		// Settle expanded unified inspector (Changes view, single unified group).
		tester.Advance(400 * time.Millisecond)
		if !tester.HasText("更改侧栏") || !tester.HasText("临时放大宽度") {
			t.Fatal("expected expanded unified right inspector with widen button")
		}
		if save {
			saveReferenceAuditPNG(t, tester, "mac-inspector-unified-changes-dark.png")
		}

		// Switch to Embedded Terminal tab + widen mode + open 2 real local PTY tabs.
		v.selectUnifiedInspectorTab("s-unread-claude", "terminal")
		v.inspectorWide = true
		termPanel := v.embeddedTerminalFor("s-unread-claude")
		v.openEmbeddedTerminalTab(termPanel)
		v.openEmbeddedTerminalTab(termPanel)
		// Wait briefly for Ghostty PTY shell prompt to render real output.
		time.Sleep(700 * time.Millisecond)
		v.Sync()
		tester.Frame()
		tester.Advance(400 * time.Millisecond)
		if !tester.HasText("新建终端标签") {
			t.Fatal("expected embedded terminal tab to render")
		}
		if tester.HasText("终端局部字号缩放") {
			t.Fatal("embedded terminal should not render persistent floating zoom pill")
		}
		if save {
			saveReferenceAuditPNG(t, tester, "mac-inspector-terminal-wide-dark.png")
		}
		// Clean up spawned PTY tabs.
		termPanel.mu.Lock()
		var tabIDs []string
		for _, tb := range termPanel.tabs {
			tabIDs = append(tabIDs, tb.id)
		}
		termPanel.mu.Unlock()
		for _, tid := range tabIDs {
			v.closeEmbeddedTerminalTab(termPanel, tid)
		}
	}

	// 4. Quota panel + Profile/Agent icon color & optical-size parity check.
	if save {
		m, v := buildReferenceAuditFixture(now)
		m.Preferences.Appearance = "dark"
		m.DeviceStates["local"] = &app.DeviceState{
			Connected:   true,
			WorkerMinor: protocol.QuotaMinor + 10,
			Snapshot:    m.Snapshot,
			Readiness: domain.Readiness{
				State:     domain.RuntimeReady,
				HarnessID: "claude",
				Harnesses: []domain.HarnessInfo{
					{ID: "claude", Name: "Claude", Icon: "claude", State: domain.RuntimeReady, Configured: true, Account: &domain.RuntimeAccount{Mode: "claude", State: "authenticated"}},
					{ID: "codex", Name: "Codex", Icon: "openai", State: domain.RuntimeReady, Configured: true, Account: &domain.RuntimeAccount{Mode: "chatgpt", State: "authenticated"}},
					{ID: "deepseek", Name: "DeepSeek", Icon: "deepseek", State: domain.RuntimeReady, Configured: true},
					{ID: "antigravity", Name: "Antigravity", Icon: "antigravity", State: domain.RuntimeReady, Configured: true},
				},
			},
		}
		m.QuotaPanel.Targets = []app.QuotaTarget{
			{ConnectionID: "local", ProfileID: "claude"},
			{ConnectionID: "local", ProfileID: "codex"},
			{ConnectionID: "local", ProfileID: "deepseek"},
			{ConnectionID: "local", ProfileID: "antigravity"},
		}
		m.QuotaPanel.ActiveTab = "all"
		v.selectQuick("quota")
		tester := n.NewTester(macViewWithTrafficLights(v), 1280, 800)
		tester.SetDark(true)
		tester.SetScale(2)
		v.Sync()
		tester.Advance(500 * time.Millisecond)
		saveReferenceAuditPNG(t, tester, "mac-quota-panel-colored-dark.png")

		// Device Agents / Profile list view with all 4 native-colored Harness icons.
		v.quickUI().selected = ""
		v.devices = true
		v.deviceSelected = "local"
		v.deviceTab = "agents"
		v.Sync()
		tester.Frame()
		tester.Advance(500 * time.Millisecond)
		saveReferenceAuditPNG(t, tester, "mac-device-profiles-colored-dark.png")
	}
}

func TestMacSidebarTopbarAlignsWithConversationAndInspector(t *testing.T) {
	m, v := buildReferenceAuditFixture(time.Now())
	m.Inspectors[m.SessionID] = true
	tester := n.NewTester(macViewWithTrafficLights(v), 1280, 800)
	tester.SetScale(2)
	v.Sync()
	tester.Advance(600 * time.Millisecond)

	mustFind := func(label string) n.Rect {
		t.Helper()
		r, ok := tester.Find(label)
		if !ok {
			t.Fatalf("missing %q", label)
		}
		return r
	}

	collapse := mustFind("收起侧栏")
	search := mustFind("搜索")
	newSess := mustFind("新建会话")
	scope := mustFind("筛选范围：全部设备")
	sched := mustFind("定时任务")
	archive := mustFind("归档")
	if _, ok := tester.Find("创建工作区"); ok {
		t.Fatal("sidebar should no longer render 创建工作区 plus button")
	}
	branch := mustFind("desktop-native-mygo")
	inspTab := mustFind("更改")

	// All three top bars (left sidebar, conversation toolbar, right inspector) and traffic lights share centerY=22 DIP.
	pos := WindowTrafficLightPosition()
	trafficCenterY := float32(pos.Y) + 6
	for name, centerY := range map[string]float32{
		"traffic-lights": trafficCenterY,
		"sidebar-top":    collapse.Y + collapse.H/2,
		"branch-picker":  branch.Y + branch.H/2,
		"inspector-tab":  inspTab.Y + inspTab.H/2,
	} {
		if centerY < 21.5 || centerY > 22.5 {
			t.Fatalf("%s centerY = %.1f, want 22.0", name, centerY)
		}
	}

	// Row 1, Row 2, session pills, and bottom quick footer all share identical
	// left (8 DIP) and right (8 DIP inside the 1px sidebar border) outer margins.
	if newSess.X != archive.X || newSess.X+newSess.W != archive.X+archive.W {
		t.Fatalf("new-session %+v does not align with archive %+v", newSess, archive)
	}
	if search.X != sched.X || search.X+search.W != sched.X+sched.W {
		t.Fatalf("search %+v does not align with schedules %+v", search, sched)
	}
	sessionRow := mustFind("审批权限回调核对")
	footerDevices := mustFind("设备")
	footerSettings := mustFind("设置")
	sidebarRightInner := navigationSidebarWidth(1280) - 1
	wantRight := sidebarRightInner - sidebarTrailingInset
	for name, rect := range map[string]n.Rect{
		"scope":       scope,
		"session-row": sessionRow,
		"footer-left": footerDevices,
	} {
		if rect.X != sidebarLeadingInset {
			t.Fatalf("%s left edge = %.1f, want %d", name, rect.X, sidebarLeadingInset)
		}
	}
	for name, rect := range map[string]n.Rect{
		"new-session":    newSess,
		"archive":        archive,
		"session-row":    sessionRow,
		"footer-setting": footerSettings,
	} {
		if rect.X+rect.W != wantRight {
			t.Fatalf("%s right edge = %.1f, want %.1f (symmetric with left=%d)", name, rect.X+rect.W, wantRight, sidebarLeadingInset)
		}
	}

	// Row 2 scope button aligns its left edge with the list column (8 DIP) and matches toolbarActionSize height.
	if scope.X != sidebarLeadingInset || scope.H != toolbarActionSize {
		t.Fatalf("scope button bounds = %+v, want X=%d H=%d", scope, sidebarLeadingInset, toolbarActionSize)
	}

	// Left sidebar top bar must be draggable across its empty top/middle/side regions (not only the inner button row).
	for _, pt := range [][2]float32{
		{40, 4},    // top strip above traffic lights
		{174, 4},   // top strip above buttons
		{174, 22},  // spacer gap between nav-forward and search
		{72, 22},   // gap between green traffic light and sidebar-collapse
		{4, 22},    // leading edge of nav-top
		{248, 22},  // trailing edge of nav-top (clear of 4px resize splitter)
		{1140, 22}, // right inspector header empty region
	} {
		checkWindowDrag(t, tester, pt[0], pt[1], 1)
	}

	// Collapsing the inspector shows the floating rail with identical top and right margins (mainWindowTopInset = 8 DIP).
	m.Inspectors[m.SessionID] = false
	v.Sync()
	tester.Frame()
	tester.Advance(600 * time.Millisecond)
	rail := mustFind("检查器悬浮入口")
	if rail.Y != mainWindowTopInset || 1280-(rail.X+rail.W) != mainWindowTopInset {
		t.Fatalf("floating rail margins mismatch: bounds=%+v want top=right=%d", rail, mainWindowTopInset)
	}

	// Opening the in-conversation find bar clears the floating rail so its close button is fully unobstructed.
	v.openConversationFind()
	tester.Frame()
	tester.Advance(400 * time.Millisecond)
	findBar := mustFind("会话内查找")
	findClose := mustFind("关闭会话查找")
	if findBar.X+findBar.W >= rail.X-4 || findClose.X+findClose.W >= rail.X-4 {
		t.Fatalf("conversation find bar occluded by floating rail: findBar=%+v findClose=%+v rail=%+v", findBar, findClose, rail)
	}
	v.closeConversationFind()
	tester.Frame()
	tester.Advance(300 * time.Millisecond)

	// Collapsing the sidebar keeps the conversation topbar buttons on the exact same Y=8..36 (centerY=22) line.
	if err := tester.Click("收起侧栏"); err != nil {
		t.Fatal(err)
	}
	tester.Advance(600 * time.Millisecond)
	expand := mustFind("展开侧栏")
	if expand.Y != mainWindowTopInset || expand.Y+expand.H/2 != 22 {
		t.Fatalf("collapsed sidebar expand button bounds = %+v, want Y=%d centerY=22", expand, mainWindowTopInset)
	}
}

func TestUnifiedInspectorTabDragDoesNotFlickerSelectionOrBody(t *testing.T) {
	m, v := buildReferenceAuditFixture(time.Now())
	m.Inspectors[m.SessionID] = true
	tester := n.NewTester(v.View, 1280, 800)
	tester.SetScale(2)
	v.Sync()
	tester.Advance(500 * time.Millisecond)

	mustFind := func(label string) n.Rect {
		t.Helper()
		r, ok := tester.Find(label)
		if !ok {
			t.Fatalf("missing %q", label)
		}
		return r
	}

	changesTab := mustFind("更改")
	tasksTab := mustFind("Todo")
	initialBody, ok := tester.Find("internal/ui/inspector_rail.go")
	if !ok {
		t.Fatalf("missing initial changes body item: %v", tester.Texts())
	}

	// 1. Drag selected tab ("changes") across "files" and "tasks" and verify
	//    neither Selected nor the body content flickers/slides during drag.
	startX, startY := changesTab.X+changesTab.W/2, changesTab.Y+changesTab.H/2
	endX := tasksTab.X + tasksTab.W/2 + 6
	tester.Press(n.Point{X: startX, Y: startY}, 0)
	for step := 1; step <= 12; step++ {
		x := startX + (endX-startX)*float32(step)/12
		tester.MoveTo(n.Point{X: x, Y: startY})
		tester.Advance(16 * time.Millisecond)
		_, sel := v.unifiedInspectorViews(m.SessionID)
		if sel != "changes" {
			t.Fatalf("step %d: selected view flickered to %q while dragging changes tab", step, sel)
		}
		bodyRect, ok := tester.Find("internal/ui/inspector_rail.go")
		if !ok {
			t.Fatalf("step %d: changes body disappeared during tab drag", step)
		}
		if bodyRect.X != initialBody.X {
			t.Fatalf("step %d: changes body slid horizontally during tab drag: before=%.1f now=%.1f", step, initialBody.X, bodyRect.X)
		}
	}
	tester.Release(n.Point{X: endX, Y: startY})
	tester.Advance(300 * time.Millisecond)

	views, sel := v.unifiedInspectorViews(m.SessionID)
	if sel != "changes" {
		t.Fatalf("after drop: selected = %q, want changes", sel)
	}
	if views[0] == "changes" {
		t.Fatalf("after drop: changes tab did not reorder: %v", views)
	}

	// 2. Drag a non-selected tab ("tasks") past the selected tab ("changes")
	//    and verify selection and body still never flicker.
	tasksTab = mustFind("Todo")
	firstTab := mustFind(unifiedInspectorName(views[0]))
	startX, startY = tasksTab.X+tasksTab.W/2, tasksTab.Y+tasksTab.H/2
	endX = firstTab.X + 4
	tester.Press(n.Point{X: startX, Y: startY}, 0)
	for step := 1; step <= 10; step++ {
		x := startX + (endX-startX)*float32(step)/10
		tester.MoveTo(n.Point{X: x, Y: startY})
		tester.Advance(16 * time.Millisecond)
		_, curSel := v.unifiedInspectorViews(m.SessionID)
		if curSel != "changes" {
			t.Fatalf("non-selected drag step %d: selected flickered to %q", step, curSel)
		}
	}
	tester.Release(n.Point{X: endX, Y: startY})
	tester.Advance(300 * time.Millisecond)

	// 3. Ordinary click still switches tabs cleanly.
	if err := tester.Click("Todo"); err != nil {
		t.Fatal(err)
	}
	tester.Advance(400 * time.Millisecond)
	_, sel = v.unifiedInspectorViews(m.SessionID)
	if sel != "tasks" {
		t.Fatalf("clicking Todo tab selected %q, want tasks", sel)
	}
}
