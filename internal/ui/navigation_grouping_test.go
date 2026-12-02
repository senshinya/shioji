package ui

import (
	"fmt"
	"math"
	"path/filepath"
	"shioji/internal/app"
	"shioji/internal/domain"
	"testing"
	"time"

	n "github.com/egoist/mygo/ui"
)

func groupingFixture(now time.Time) *app.Model {
	m := layoutModel()
	m.LocalDeviceID = "A"
	m.LocalDeviceName = "这台 Mac"
	m.Snapshot.DeviceID = "A"
	m.Snapshot.Workspaces = []domain.Workspace{
		{ID: "w", DeviceID: "A", Name: "Example"},
		{ID: "remote", DeviceID: "B", Name: "Remote workspace"},
	}
	m.Connections = []app.DeviceConnection{{ID: "air", DeviceID: "B", Name: "MacBook Air"}}
	m.Snapshot.Sessions = []domain.Session{
		{ID: "s-attention", WorkspaceID: "w", Title: "Needs approval", Status: domain.ExecutionRunning},
		{ID: "s-running", WorkspaceID: "remote", Title: "Remote running", Status: domain.ExecutionRunning},
		{ID: "s-complete", WorkspaceID: "w", Title: "Fresh reply", Status: domain.ExecutionCompleted},
		{ID: "s-recent", WorkspaceID: "w", Title: "Older idle", Status: domain.ExecutionIdle},
		{ID: "s-pinned", WorkspaceID: "remote", Title: "Pinned task", Status: domain.ExecutionRunning},
	}
	req := domain.PendingRequest{ID: "req-1", SessionID: "s-attention", Kind: "approval", Title: "Allow command", State: domain.RequestPending}
	m.Snapshot.PendingRequests = []domain.PendingRequest{req}
	m.Details["s-attention"] = domain.SessionDetail{
		Session:  m.Snapshot.Sessions[0],
		Requests: []domain.PendingRequest{req},
	}
	m.CompletedReplies = map[string]app.CompletedReply{
		"s-complete": {Unread: true},
	}
	today := app.StartOfDay(now)
	m.Snapshot.SessionInputTimes = map[string]time.Time{
		"s-attention": today.Add(9*time.Hour + 15*time.Minute),
		"s-running":   today.Add(11*time.Hour + 40*time.Minute),
		"s-complete":  today.AddDate(0, 0, -1).Add(19*time.Hour + 5*time.Minute),
		"s-recent":    today.AddDate(0, 0, -10).Add(8 * time.Hour),
		"s-pinned":    today.Add(12 * time.Hour),
	}
	m.WorkspaceID = "w"
	m.SessionID = "s-recent"
	m.Drafts["home"], m.Drafts["session:s-recent"] = "home draft", "recent draft"
	return m
}

func TestSidebarGroupingModeSwitchingAndPersistence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "client.json")
	m := groupingFixture(time.Now().In(time.Local))
	v := New(m, nil, path)
	ui := n.NewTester(v.View, 1280, 800)
	ui.Advance(time.Second)

	if _, ok := ui.Find("工作区"); !ok {
		t.Fatal("default heading should be 工作区")
	}
	if _, ok := ui.Find("分组方式"); ok {
		t.Fatal("grouping switch should reuse 工作区菜单 instead of rendering a separate button")
	}
	if err := ui.Click("工作区菜单"); err != nil {
		t.Fatal(err)
	}
	if err := ui.ChooseMenuItem("按状态分组"); err != nil {
		t.Fatal(err)
	}
	ui.Advance(time.Second)
	if _, ok := ui.Find("按状态"); !ok {
		t.Fatal("heading did not switch to 按状态")
	}
	if m.Navigation.EffectiveGrouping() != app.NavigationGroupStatus {
		t.Fatalf("grouping = %q, want status", m.Navigation.EffectiveGrouping())
	}
	if m.SessionID != "s-recent" || m.Drafts["home"] != "home draft" || m.Drafts["session:s-recent"] != "recent draft" {
		t.Fatal("switching grouping changed active selection or drafts")
	}

	restored := app.NewModel()
	if err := restored.Load(path); err != nil {
		t.Fatal(err)
	}
	if restored.Navigation.EffectiveGrouping() != app.NavigationGroupStatus {
		t.Fatalf("persisted grouping = %q, want status", restored.Navigation.EffectiveGrouping())
	}

	if err := ui.Click("工作区菜单"); err != nil {
		t.Fatal(err)
	}
	if err := ui.ChooseMenuItem("按时间分组"); err != nil {
		t.Fatal(err)
	}
	ui.Advance(time.Second)
	if _, ok := ui.Find("按时间"); !ok {
		t.Fatal("heading did not switch to 按时间")
	}
	if err := ui.Click("工作区菜单"); err != nil {
		t.Fatal(err)
	}
	if err := ui.ChooseMenuItem("按工作区分组"); err != nil {
		t.Fatal(err)
	}
	ui.Advance(time.Second)
	if _, ok := ui.Find("工作区"); !ok {
		t.Fatal("heading did not return to 工作区")
	}
	if _, ok := ui.Find("Example"); !ok {
		t.Fatal("workspace rows did not return")
	}
}

func TestSidebarStatusGroupingBucketsPinsCollapseAndAttentionReveal(t *testing.T) {
	m := groupingFixture(time.Now().In(time.Local))
	if err := m.SetSessionPinned(app.SessionLocation{DeviceID: "B", WorkspaceID: "remote", SessionID: "s-pinned"}, true); err != nil {
		t.Fatal(err)
	}
	if err := m.SetNavigationGrouping(app.NavigationGroupStatus); err != nil {
		t.Fatal(err)
	}
	v := New(m, nil, "")
	ui := n.NewTester(v.View, 1280, 800)
	ui.Advance(time.Second)

	order := []string{
		"置顶",
		"Pinned task",
		"按状态",
		"分组：待我处理",
		"Needs approval",
		"分组：进行中",
		"Remote running",
		"分组：刚完成",
		"Fresh reply",
		"分组：最近",
		"Older idle",
	}
	var prevY float32 = -1
	for _, label := range order {
		box, ok := ui.Find(label)
		if !ok {
			t.Fatalf("missing status sidebar element %q; texts=%v", label, ui.Texts())
		}
		if box.Y <= prevY {
			t.Fatalf("element %q at Y=%g not below previous Y=%g", label, box.Y, prevY)
		}
		prevY = box.Y
	}
	// Pinned session must not be duplicated in status groups.
	pinnedCount := 0
	for _, text := range ui.Texts() {
		if text == "Pinned task" {
			pinnedCount++
		}
	}
	if pinnedCount != 2 {
		t.Fatalf("pinned session duplicated, count=%d", pinnedCount)
	}
	// Multi-device subtitles appear on non-pinned status rows.
	if !ui.HasText("Example · 这台 Mac") || !ui.HasText("Remote workspace · MacBook Air") {
		t.Fatalf("missing workspace/device subtitle in status view: %v", ui.Texts())
	}

	// Non-pinned context menu hides manual reorder; pinned keeps it.
	if err := ui.RightClick("Remote running"); err != nil {
		t.Fatal(err)
	}
	if ui.HasText("上移一位") || ui.HasText("下移一位") {
		t.Fatal("non-pinned session in status mode should not offer manual reorder")
	}
	if err := ui.RightClick("Pinned task"); err != nil {
		t.Fatal(err)
	}
	if !ui.HasText("上移一位") || !ui.HasText("下移一位") {
		t.Fatal("pinned session should retain manual reorder in status mode")
	}
	ui.Move(0, 0)
	ui.Key(0, n.KeyEscape)
	ui.Advance(time.Second)

	// Collapse 待我处理 group -> hides session and shows pending badge.
	if err := ui.Click("分组：待我处理"); err != nil {
		t.Fatal(err)
	}
	ui.Advance(time.Second)
	if _, ok := ui.Find("Needs approval"); ok {
		t.Fatal("collapsed status group did not hide its session")
	}
	if _, ok := ui.Find("分组待处理：status:attention"); !ok {
		t.Fatal("collapsed status group missing pending badge")
	}

	// Clicking top 待我处理 nav action expands the collapsed group and reveals the session.
	if err := ui.Click("待我处理"); err != nil {
		t.Fatal(err)
	}
	ui.Advance(time.Second)
	if m.SessionID != "s-attention" {
		t.Fatalf("nextAttention selected %q, want s-attention", m.SessionID)
	}
	if _, ok := ui.Find("Needs approval"); !ok {
		t.Fatal("nextAttention did not expand collapsed status group")
	}
}

func TestSidebarTimeGroupingBucketsSortingDateLabelsAndMidnightRollover(t *testing.T) {
	m := groupingFixture(time.Now().In(time.Local))
	m.Connections = nil
	m.Snapshot.Workspaces = m.Snapshot.Workspaces[:1]
	m.Snapshot.Sessions = []domain.Session{
		{ID: "t-early", WorkspaceID: "w", Title: "Today early", Status: domain.ExecutionIdle},
		{ID: "t-late", WorkspaceID: "w", Title: "Today late", Status: domain.ExecutionCompleted},
		{ID: "y-one", WorkspaceID: "w", Title: "Yesterday item", Status: domain.ExecutionCompleted},
		{ID: "e-same-year", WorkspaceID: "w", Title: "Earlier item", Status: domain.ExecutionIdle},
		{ID: "e-last-year", WorkspaceID: "w", Title: "Last year item", Status: domain.ExecutionIdle},
		{ID: "u-none", WorkspaceID: "w", Title: "Unknown time item", Status: domain.ExecutionIdle},
	}
	m.Snapshot.PendingRequests = nil
	if err := m.SetNavigationGrouping(app.NavigationGroupTime); err != nil {
		t.Fatal(err)
	}
	v := New(m, nil, "")
	ui := n.NewTester(v.View, 1280, 900)
	ui.Frame()

	now := v.frameTime.In(time.Local)
	today := app.StartOfDay(now)
	sameYearEarlier := today.AddDate(0, 0, -5).Add(10*time.Hour + 20*time.Minute)
	if sameYearEarlier.Year() != now.Year() {
		// On Jan 1-5, pick Jan 1 of previous year for both and verify year formatting separately.
		sameYearEarlier = today.AddDate(0, 0, -2)
	}
	lastYear := time.Date(now.Year()-1, time.November, 3, 14, 0, 0, 0, time.Local)
	m.Snapshot.SessionInputTimes = map[string]time.Time{
		"t-early":     today.Add(9*time.Hour + 5*time.Minute),
		"t-late":      today.Add(15*time.Hour + 30*time.Minute),
		"y-one":       today.AddDate(0, 0, -1).Add(21*time.Hour + 45*time.Minute),
		"e-same-year": sameYearEarlier,
		"e-last-year": lastYear,
	}
	ui.Frame()
	ui.Advance(time.Second)

	order := []string{
		"按时间",
		"分组：今天",
		"Today late",
		"Today early",
		"分组：昨天",
		"Yesterday item",
		"分组：更早",
		"Earlier item",
		"Last year item",
		"分组：时间未知",
		"Unknown time item",
	}
	var prevY float32 = -1
	for _, label := range order {
		box, ok := ui.Find(label)
		if !ok {
			t.Fatalf("missing time sidebar element %q; texts=%v", label, ui.Texts())
		}
		if box.Y <= prevY {
			t.Fatalf("element %q at Y=%g not below previous Y=%g", label, box.Y, prevY)
		}
		prevY = box.Y
	}
	// Single-device subtitle shows workspace name without " · " device separator.
	if !ui.HasText("Example") || ui.HasText("Example · 这台 Mac") {
		t.Fatalf("unexpected single-device subtitle: %v", ui.Texts())
	}
	// Verify date labels.
	wantLastYearLabel := lastYear.Format("2006年1月2日")
	for _, label := range []string{"15:30", "09:05", "21:45", wantLastYearLabel} {
		if !ui.HasText(label) {
			t.Fatalf("missing date label %q in %v", label, ui.Texts())
		}
	}
	if sameYearEarlier.Year() == now.Year() && !ui.HasText(sameYearEarlier.Format("1月2日")) {
		t.Fatalf("missing same-year earlier label %q", sameYearEarlier.Format("1月2日"))
	}

	// Advance past midnight -> Today items roll over to 昨天, Yesterday rolls over to 更早.
	untilMidnight := today.AddDate(0, 0, 1).Sub(now) + time.Minute
	ui.Advance(untilMidnight)
	ui.Advance(time.Second)
	if _, ok := ui.Find("分组：今天"); ok {
		t.Fatal("今天 group should disappear after midnight rollover")
	}
	yesterdayGroup, ok := ui.Find("分组：昨天")
	if !ok {
		t.Fatal("missing 昨天 group after midnight rollover")
	}
	earlierGroup, ok := ui.Find("分组：更早")
	if !ok {
		t.Fatal("missing 更早 group after midnight rollover")
	}
	lateBox, _ := ui.Find("Today late")
	oldYesterdayBox, _ := ui.Find("Yesterday item")
	if !(yesterdayGroup.Y < lateBox.Y && lateBox.Y < earlierGroup.Y && earlierGroup.Y < oldYesterdayBox.Y) {
		t.Fatalf("midnight rollover did not rebucket sessions: yesterday=%g late=%g earlier=%g oldYesterday=%g",
			yesterdayGroup.Y, lateBox.Y, earlierGroup.Y, oldYesterdayBox.Y)
	}
}

func TestSidebarGroupingDragPinAndUnpin(t *testing.T) {
	m := groupingFixture(time.Now().In(time.Local))
	if err := m.SetNavigationGrouping(app.NavigationGroupStatus); err != nil {
		t.Fatal(err)
	}
	v := New(m, nil, "")
	ui := n.NewTester(v.View, 1280, 800)
	ui.Advance(time.Second)

	// Dragging non-pinned session onto another non-pinned session is rejected cleanly.
	src, _ := ui.Find("Older idle")
	dst, _ := ui.Find("Remote running")
	ui.Press(src.X+40, src.Y+src.H/2)
	ui.Move(dst.X+40, dst.Y+dst.H/2)
	ui.Advance(100 * time.Millisecond)
	if !ui.HasText("拖到置顶区固定") {
		t.Fatalf("expected invalid non-pinned drag hint in status mode, got %v", ui.Texts())
	}
	ui.Release(dst.X+40, dst.Y+dst.H/2)
	ui.Advance(time.Second)
	if len(m.Navigation.Pinned) != 0 {
		t.Fatalf("invalid drop unexpectedly pinned session: %v", m.Navigation.Pinned)
	}

	// Dragging non-pinned session onto the empty pin drop target pins it.
	src, _ = ui.Find("Remote running")
	heading, _ := ui.Find("按状态")
	ui.Press(src.X+40, src.Y+src.H/2)
	ui.Move(heading.X+40, heading.Y+8)
	ui.Advance(100 * time.Millisecond)
	if !ui.HasText("置顶") {
		t.Fatalf("expected 置顶 action hint, got %v", ui.Texts())
	}
	ui.Release(heading.X+40, heading.Y+8)
	ui.Advance(time.Second)
	if !m.SessionPinned(app.SessionLocation{DeviceID: "B", WorkspaceID: "remote", SessionID: "s-running"}) {
		t.Fatal("dragging to empty pin target did not pin session")
	}

	// Dragging the pinned session down onto a status group unpins it.
	pinned, _ := ui.Find("Remote running")
	group, _ := ui.Find("分组：最近")
	ui.Press(pinned.X+40, pinned.Y+pinned.H/2)
	ui.Move(group.X+40, group.Y+group.H/2)
	ui.Advance(100 * time.Millisecond)
	if !ui.HasText("取消置顶") {
		t.Fatalf("expected 取消置顶 action hint, got %v", ui.Texts())
	}
	ui.Release(group.X+40, group.Y+group.H/2)
	ui.Advance(time.Second)
	if m.SessionPinned(app.SessionLocation{DeviceID: "B", WorkspaceID: "remote", SessionID: "s-running"}) {
		t.Fatal("dragging pinned session onto status group did not unpin it")
	}
}

func TestSidebarGroupingEmptyState(t *testing.T) {
	m := layoutModel()
	m.Snapshot.Sessions = nil
	for _, mode := range []app.NavigationGrouping{app.NavigationGroupStatus, app.NavigationGroupTime} {
		if err := m.SetNavigationGrouping(mode); err != nil {
			t.Fatal(err)
		}
		v := New(m, nil, "")
		ui := n.NewTester(v.View, 1280, 800)
		ui.Advance(time.Second)
		if !ui.HasText("暂无会话") {
			t.Fatalf("mode %q missing empty state row: %v", mode, ui.Texts())
		}
	}
}

func TestSidebarGroupingVisualAlignmentAndScreenshots(t *testing.T) {
	for _, mode := range []app.NavigationGrouping{app.NavigationGroupWorkspace, app.NavigationGroupStatus, app.NavigationGroupTime} {
		for _, dark := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/dark=%t", mode, dark), func(t *testing.T) {
				m := groupingFixture(time.Now().In(time.Local))
				if err := m.SetSessionPinned(app.SessionLocation{DeviceID: "B", WorkspaceID: "remote", SessionID: "s-pinned"}, true); err != nil {
					t.Fatal(err)
				}
				if err := m.SetNavigationGrouping(mode); err != nil {
					t.Fatal(err)
				}
				width := 1280
				if dark {
					width = 940
				}
				v := New(m, nil, "")
				ui := n.NewTester(v.View, width, 800)
				ui.SetDark(dark)
				const scale = 2
				ui.SetScale(scale)
				ui.SetPreferences(n.Preferences{ReduceMotion: true})
				ui.Frame()
				now := v.frameTime.In(time.Local)
				today := app.StartOfDay(now)
				m.Snapshot.SessionInputTimes = map[string]time.Time{
					"s-attention": today.Add(9*time.Hour + 15*time.Minute),
					"s-running":   today.Add(11*time.Hour + 40*time.Minute),
					"s-complete":  today.AddDate(0, 0, -1).Add(19*time.Hour + 5*time.Minute),
					"s-recent":    today.AddDate(0, 0, -10).Add(8 * time.Hour),
					"s-pinned":    today.Add(12 * time.Hour),
				}
				ui.Frame()
				ui.Advance(time.Second)
				saveNativeSkillImage(t, ui, fmt.Sprintf("sidebar-grouping-%s-dark-%t.png", mode, dark))
				if mode == app.NavigationGroupWorkspace {
					if !dark {
						if err := ui.Click("工作区菜单"); err != nil {
							t.Fatal(err)
						}
						ui.Advance(time.Second)
						saveNativeSkillImage(t, ui, "sidebar-grouping-menu-open-dark-false.png")
					}
					return
				}

				frame := ui.Image()
				background := frame.RGBAAt(12*scale, 400*scale)
				ink := func(box n.Rect) (float64, float64) {
					bounds := sidebarInkBounds(t, frame, box, scale, background)
					return float64(bounds.Min.X) / scale, float64(bounds.Max.X) / scale
				}
				near := func(label string, got, want float64) {
					t.Helper()
					if math.Abs(got-want) > 1 {
						t.Errorf("%s at %g, want %g", label, got, want)
					}
				}

				headingLabel := "按状态"
				groupLabel := "分组：待我处理"
				if mode == app.NavigationGroupTime {
					headingLabel = "按时间"
					groupLabel = "分组：今天"
				}
				heading, ok := ui.Find(headingLabel)
				if !ok {
					t.Fatalf("missing heading %q", headingLabel)
				}
				pinnedHeading, ok := ui.Find("置顶")
				if !ok {
					t.Fatal("missing 置顶 heading")
				}
				groupBox, ok := ui.Find(groupLabel)
				if !ok {
					t.Fatalf("missing group %q", groupLabel)
				}
				headingLeft, _ := ink(heading)
				pinnedLeft, _ := ink(pinnedHeading)
				arrowLeft, _ := ink(n.Rect{X: groupBox.X, Y: groupBox.Y, W: 20, H: groupBox.H})
				near("heading vs pinned left edge", headingLeft, pinnedLeft)
				near("heading vs group disclosure left edge", headingLeft, arrowLeft)

				// Session title and workspace subtitle share visible left edge.
				sessionBox, ok := ui.Find("Needs approval")
				if !ok {
					t.Fatal("missing Needs approval row")
				}
				titleLeft, _ := ink(n.Rect{X: sessionBox.X + 34, Y: sessionBox.Y + 4, W: 90, H: 20})
				subtitleLeft, _ := ink(n.Rect{X: sessionBox.X + 34, Y: sessionBox.Y + 24, W: 90, H: 16})
				near("session title vs subtitle left edge", titleLeft, subtitleLeft)

				// Hovering a two-line row in time mode must not shift title vertically or horizontally.
				if mode == app.NavigationGroupTime {
					// Use a descender-free title ("Older idle") to measure cap-height alignment accurately.
					hoverBox, ok := ui.Find("Older idle")
					if !ok {
						t.Fatal("missing Older idle row")
					}
					rowBG := frame.RGBAAt(int((hoverBox.X+4)*scale), int((hoverBox.Y+hoverBox.H/2)*scale))
					titleInkBefore := sidebarInkBounds(t, frame, n.Rect{X: hoverBox.X + 34, Y: hoverBox.Y + 4, W: 90, H: 20}, scale, rowBG)
					ui.Move(hoverBox.X+80, hoverBox.Y+14)
					ui.Advance(time.Second)
					saveNativeSkillImage(t, ui, fmt.Sprintf("sidebar-grouping-%s-hover-dark-%t.png", mode, dark))
					hoverFrame := ui.Image()
					hoverBG := hoverFrame.RGBAAt(int((hoverBox.X+4)*scale), int((hoverBox.Y+hoverBox.H/2)*scale))
					titleInkAfter := sidebarInkBounds(t, hoverFrame, n.Rect{X: hoverBox.X + 34, Y: hoverBox.Y + 4, W: 90, H: 20}, scale, hoverBG)
					if math.Abs(float64(titleInkAfter.Min.X-titleInkBefore.Min.X))/scale > 0.5 {
						t.Errorf("hover shifted title horizontally: before=%d after=%d", titleInkBefore.Min.X, titleInkAfter.Min.X)
					}
					if math.Abs(float64(titleInkAfter.Min.Y-titleInkBefore.Min.Y))/scale > 0.5 {
						t.Errorf("hover shifted title vertically: before=%d after=%d", titleInkBefore.Min.Y, titleInkAfter.Min.Y)
					}
					// Action button icon aligns vertically with Line 1 title, not Line 2.
					actionInk := sidebarInkBounds(t, hoverFrame, n.Rect{X: hoverBox.X + hoverBox.W - 26, Y: hoverBox.Y + 2, W: 20, H: 24}, scale, hoverBG)
					titleCenterY := float64(titleInkAfter.Min.Y+titleInkAfter.Max.Y) / (2 * scale)
					actionCenterY := float64(actionInk.Min.Y+actionInk.Max.Y) / (2 * scale)
					near("hover action vertical center vs line 1 title", actionCenterY, titleCenterY)
				}
			})
		}
	}
}
