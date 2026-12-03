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
	forkedAt := today.Add(16 * time.Hour)
	m.Snapshot.Sessions = append(m.Snapshot.Sessions, domain.Session{
		ID: "t-fork", WorkspaceID: "w", Title: "Forked today", Status: domain.ExecutionIdle,
		ForkedFrom: "source", ForkActivityAt: &forkedAt,
	})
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
		"Forked today",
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

func TestSidebarStatusGroupingAnimatesSessionMoves(t *testing.T) {
	for _, reduced := range []bool{false, true} {
		t.Run(fmt.Sprintf("reduced=%v", reduced), func(t *testing.T) {
			m := layoutModel()
			m.Snapshot.Workspaces = []domain.Workspace{{ID: "w", DeviceID: "A", Name: "Example"}}
			m.Snapshot.Sessions = []domain.Session{
				{ID: "s-a", WorkspaceID: "w", Title: "Alpha idle", Status: domain.ExecutionIdle},
				{ID: "s-b", WorkspaceID: "w", Title: "Beta idle", Status: domain.ExecutionIdle},
				{ID: "s-c", WorkspaceID: "w", Title: "Gamma task", Status: domain.ExecutionIdle},
			}
			m.WorkspaceID = "w"
			m.SessionID = "s-a"
			m.Preferences.ReduceMotion = reduced
			if err := m.SetNavigationGrouping(app.NavigationGroupStatus); err != nil {
				t.Fatal(err)
			}
			v := New(m, nil, "")
			ui := n.NewTester(v.View, 1280, 800)
			ui.SetPreferences(n.Preferences{ReduceMotion: reduced})
			ui.Advance(time.Second)

			before, ok := ui.Find("Gamma task")
			if !ok {
				t.Fatal("missing initial Gamma task row")
			}
			firstBefore, ok := ui.Find("Alpha idle")
			if !ok {
				t.Fatal("missing initial Alpha idle row")
			}

			// Move Gamma from 最近 into newly appearing 进行中.
			m.Snapshot.Sessions[2].Status = domain.ExecutionRunning
			ui.Frame()
			frame0, ok := ui.Find("Gamma task")
			if !ok {
				t.Fatal("Gamma task vanished on frame 0 when moving into a newly appearing status group")
			}
			if !reduced {
				if math.Abs(float64(frame0.Y-before.Y)) > 0.5 {
					t.Fatalf("frame 0 jumped from %g to %g", before.Y, frame0.Y)
				}
				if math.Abs(float64(frame0.H-before.H)) > 0.5 {
					t.Fatalf("frame 0 squashed row height from %g to %g", before.H, frame0.H)
				}
			}

			ui.Advance(65 * time.Millisecond)
			ui.Frame()
			middle, ok := ui.Find("Gamma task")
			if !ok {
				t.Fatal("Gamma task missing mid-animation")
			}
			if !reduced {
				if !(middle.Y < before.Y-1 && middle.Y > firstBefore.Y+1) {
					t.Fatalf("status transition did not animate smoothly: before=%g middle=%g targetTop=%g", before.Y, middle.Y, firstBefore.Y)
				}
				if math.Abs(float64(middle.H-before.H)) > 0.5 {
					t.Fatalf("mid-animation squashed row height from %g to %g", before.H, middle.H)
				}
			} else if math.Abs(float64(middle.Y-firstBefore.Y)) > 0.5 {
				t.Fatalf("reduce motion did not land immediately at %g, got %g", firstBefore.Y, middle.Y)
			}

			// Mid-animation retarget: move Gamma from 进行中 into newly appearing 待我处理.
			req := domain.PendingRequest{ID: "req-gamma", SessionID: "s-c", Kind: "approval", Title: "Allow", State: domain.RequestPending}
			m.Snapshot.PendingRequests = []domain.PendingRequest{req}
			m.Details["s-c"] = domain.SessionDetail{Session: m.Snapshot.Sessions[2], Requests: []domain.PendingRequest{req}}
			ui.Frame()
			retargeted, ok := ui.Find("Gamma task")
			if !ok {
				t.Fatal("Gamma task vanished on mid-animation retarget into 待我处理")
			}
			if !reduced && math.Abs(float64(retargeted.Y-middle.Y)) > 1.5 {
				t.Fatalf("retarget jumped from %g to %g", middle.Y, retargeted.Y)
			}

			ui.Advance(time.Second)
			settled, ok := ui.Find("Gamma task")
			if !ok {
				t.Fatal("Gamma task missing after settling in 待我处理")
			}
			attentionHeader, ok := ui.Find("分组：待我处理")
			if !ok {
				t.Fatal("missing 分组：待我处理 header")
			}
			recentHeader, ok := ui.Find("分组：最近")
			if !ok {
				t.Fatal("missing 分组：最近 header")
			}
			if _, stillRunning := ui.Find("分组：进行中"); stillRunning {
				t.Fatal("empty 分组：进行中 header did not collapse away")
			}
			if !(attentionHeader.Y < settled.Y && settled.Y < recentHeader.Y) {
				t.Fatalf("unexpected settled order: attention=%g gamma=%g recent=%g", attentionHeader.Y, settled.Y, recentHeader.Y)
			}

			// Move Gamma from 待我处理 into existing 最近 (clearing pending & marking completed+read).
			m.Snapshot.PendingRequests = nil
			m.Details["s-c"] = domain.SessionDetail{Session: m.Snapshot.Sessions[2]}
			m.Snapshot.Sessions[2].Status = domain.ExecutionCompleted
			ui.Frame()
			ui.Advance(65 * time.Millisecond)
			ui.Frame()
			backMid, ok := ui.Find("Gamma task")
			if !ok {
				t.Fatal("Gamma task missing while moving back to 最近")
			}
			if !reduced && !(backMid.Y > settled.Y+1 && backMid.Y < before.Y-1) {
				t.Fatalf("return to 最近 did not animate smoothly: from=%g mid=%g target=%g", settled.Y, backMid.Y, before.Y)
			}
			ui.Advance(time.Second)
			backEnd, ok := ui.Find("Gamma task")
			if !ok {
				t.Fatal("Gamma task missing after returning to 最近")
			}
			if math.Abs(float64(backEnd.Y-before.Y)) > 0.5 {
				t.Fatalf("Gamma task did not settle back at %g, got %g", before.Y, backEnd.Y)
			}
		})
	}
}

func TestSidebarTimeGroupingAnimatesSessionMoves(t *testing.T) {
	for _, reduced := range []bool{false, true} {
		t.Run(fmt.Sprintf("reduced=%v", reduced), func(t *testing.T) {
			m := layoutModel()
			m.Snapshot.Workspaces = []domain.Workspace{{ID: "w", DeviceID: "A", Name: "Example"}}
			m.Snapshot.Sessions = []domain.Session{
				{ID: "s-y1", WorkspaceID: "w", Title: "Yesterday one", Status: domain.ExecutionIdle},
				{ID: "s-y2", WorkspaceID: "w", Title: "Yesterday two", Status: domain.ExecutionIdle},
				{ID: "s-e1", WorkspaceID: "w", Title: "Earlier task", Status: domain.ExecutionIdle},
			}
			m.WorkspaceID = "w"
			m.SessionID = "s-y1"
			m.Preferences.ReduceMotion = reduced
			if err := m.SetNavigationGrouping(app.NavigationGroupTime); err != nil {
				t.Fatal(err)
			}
			v := New(m, nil, "")
			ui := n.NewTester(v.View, 1280, 800)
			ui.SetPreferences(n.Preferences{ReduceMotion: reduced})
			ui.Frame()
			now := v.frameTime.In(time.Local)
			today := app.StartOfDay(now)
			m.Snapshot.SessionInputTimes = map[string]time.Time{
				"s-y1": today.AddDate(0, 0, -1).Add(18 * time.Hour),
				"s-y2": today.AddDate(0, 0, -1).Add(10 * time.Hour),
				"s-e1": today.AddDate(0, 0, -5).Add(9 * time.Hour),
			}
			ui.Advance(time.Second)

			if _, hasToday := ui.Find("分组：今天"); hasToday {
				t.Fatal("今天 should initially be hidden")
			}
			before, ok := ui.Find("Earlier task")
			if !ok {
				t.Fatal("missing initial Earlier task row")
			}
			topBefore, ok := ui.Find("Yesterday one")
			if !ok {
				t.Fatal("missing initial Yesterday one row")
			}

			// New user message promotes Earlier task from 更早 into newly appearing 今天.
			sentAt := v.frameTime.In(time.Local)
			if err := m.ApplyEvent(domain.Event{
				Sequence:  m.Sequence + 1,
				Type:      "submission",
				SessionID: "s-e1",
				Item:      &domain.Item{ID: "msg-1", Kind: "user", SentAt: &sentAt},
			}); err != nil {
				t.Fatal(err)
			}
			ui.Frame()
			frame0, ok := ui.Find("Earlier task")
			if !ok {
				t.Fatal("Earlier task vanished on frame 0 when moving into newly appearing 今天")
			}
			if !reduced {
				if math.Abs(float64(frame0.Y-before.Y)) > 0.5 {
					t.Fatalf("frame 0 jumped from %g to %g", before.Y, frame0.Y)
				}
				if math.Abs(float64(frame0.H-before.H)) > 0.5 {
					t.Fatalf("frame 0 squashed row height from %g to %g", before.H, frame0.H)
				}
			}

			ui.Advance(65 * time.Millisecond)
			ui.Frame()
			middle, ok := ui.Find("Earlier task")
			if !ok {
				t.Fatal("Earlier task missing mid-animation")
			}
			if !reduced {
				if !(middle.Y < before.Y-1 && middle.Y > topBefore.Y+1) {
					t.Fatalf("time transition did not animate smoothly: before=%g middle=%g targetTop=%g", before.Y, middle.Y, topBefore.Y)
				}
				if math.Abs(float64(middle.H-before.H)) > 0.5 {
					t.Fatalf("mid-animation squashed row height from %g to %g", before.H, middle.H)
				}
			} else if math.Abs(float64(middle.Y-topBefore.Y)) > 0.5 {
				t.Fatalf("reduce motion did not land immediately at %g, got %g", topBefore.Y, middle.Y)
			}

			// Mid-animation retarget: a newer message on Yesterday two moves it above Earlier task inside 今天.
			sentAt2 := sentAt.Add(time.Second)
			if err := m.ApplyEvent(domain.Event{
				Sequence:  m.Sequence + 1,
				Type:      "submission",
				SessionID: "s-y2",
				Item:      &domain.Item{ID: "msg-2", Kind: "user", SentAt: &sentAt2},
			}); err != nil {
				t.Fatal(err)
			}
			ui.Frame()
			retargeted, ok := ui.Find("Earlier task")
			if !ok {
				t.Fatal("Earlier task missing after retarget")
			}
			if !reduced && math.Abs(float64(retargeted.Y-middle.Y)) > 1.5 {
				t.Fatalf("retarget jumped from %g to %g", middle.Y, retargeted.Y)
			}

			ui.Advance(time.Second)
			todayHeader, ok := ui.Find("分组：今天")
			if !ok {
				t.Fatal("missing 分组：今天 header")
			}
			y2Final, ok := ui.Find("Yesterday two")
			if !ok {
				t.Fatal("missing Yesterday two")
			}
			e1Final, ok := ui.Find("Earlier task")
			if !ok {
				t.Fatal("missing Earlier task")
			}
			yesterdayHeader, ok := ui.Find("分组：昨天")
			if !ok {
				t.Fatal("missing 分组：昨天 header")
			}
			if _, stillEarlier := ui.Find("分组：更早"); stillEarlier {
				t.Fatal("empty 分组：更早 header did not collapse away")
			}
			if !(todayHeader.Y < y2Final.Y && y2Final.Y < e1Final.Y && e1Final.Y < yesterdayHeader.Y) {
				t.Fatalf("unexpected settled order: today=%g y2=%g e1=%g yesterday=%g", todayHeader.Y, y2Final.Y, e1Final.Y, yesterdayHeader.Y)
			}

			// Reorder within existing 今天 group.
			sentAt3 := sentAt.Add(2 * time.Second)
			if err := m.ApplyEvent(domain.Event{
				Sequence:  m.Sequence + 1,
				Type:      "submission",
				SessionID: "s-e1",
				Item:      &domain.Item{ID: "msg-3", Kind: "user", SentAt: &sentAt3},
			}); err != nil {
				t.Fatal(err)
			}
			ui.Frame()
			ui.Advance(65 * time.Millisecond)
			ui.Frame()
			withinMid, ok := ui.Find("Earlier task")
			if !ok {
				t.Fatal("Earlier task missing during within-group reorder")
			}
			if !reduced && !(withinMid.Y < e1Final.Y-1 && withinMid.Y > y2Final.Y+1) {
				t.Fatalf("within-group reorder did not animate smoothly: from=%g mid=%g target=%g", e1Final.Y, withinMid.Y, y2Final.Y)
			}
			ui.Advance(time.Second)
			e1Top, _ := ui.Find("Earlier task")
			y2Second, _ := ui.Find("Yesterday two")
			if !(e1Top.Y < y2Second.Y) {
				t.Fatalf("within-group reorder settled in wrong order: e1=%g y2=%g", e1Top.Y, y2Second.Y)
			}
		})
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

func TestSidebarAllGroupingModesSortByUpdateTimeDescending(t *testing.T) {
	assertVerticalOrder := func(t *testing.T, ui *n.Tester, labels []string) {
		t.Helper()
		var prevY float32 = -1
		for _, label := range labels {
			box, ok := ui.Find(label)
			if !ok {
				t.Fatalf("missing sidebar element %q; texts=%v", label, ui.Texts())
			}
			if box.Y <= prevY {
				t.Fatalf("element %q at Y=%g not below previous Y=%g", label, box.Y, prevY)
			}
			prevY = box.Y
		}
	}

	t.Run("workspace", func(t *testing.T) {
		m := layoutModel()
		m.LocalDeviceID = "A"
		m.Snapshot.DeviceID = "A"
		m.Snapshot.Workspaces = []domain.Workspace{
			{ID: "w1", DeviceID: "A", Name: "Workspace One"},
			{ID: "w2", DeviceID: "A", Name: "Workspace Two"},
		}
		base := time.Date(2026, 12, 2, 10, 0, 0, 0, time.Local)
		m.Snapshot.Sessions = []domain.Session{
			{ID: "w1-zero", WorkspaceID: "w1", Title: "W1 Zero", Status: domain.ExecutionIdle},
			{ID: "w1-old", WorkspaceID: "w1", Title: "W1 Old", Status: domain.ExecutionCompleted},
			{ID: "w1-completed", WorkspaceID: "w1", Title: "W1 Completed Newest", Status: domain.ExecutionCompleted, Completion: &domain.ReplyCompletion{CompletedAt: base.Add(30 * time.Minute)}},
			{ID: "w1-mid", WorkspaceID: "w1", Title: "W1 Mid", Status: domain.ExecutionRunning},
			{ID: "w2-old", WorkspaceID: "w2", Title: "W2 Old", Status: domain.ExecutionIdle},
			{ID: "w2-new", WorkspaceID: "w2", Title: "W2 New", Status: domain.ExecutionIdle},
		}
		m.Snapshot.SessionInputTimes = map[string]time.Time{
			"w1-old":       base.Add(5 * time.Minute),
			"w1-completed": base.Add(2 * time.Minute),
			"w1-mid":       base.Add(15 * time.Minute),
			"w2-old":       base.Add(1 * time.Minute),
			"w2-new":       base.Add(25 * time.Minute),
		}
		m.WorkspaceID = "w1"
		m.SessionID = "w1-old"
		v := New(m, nil, "")
		ui := n.NewTester(v.View, 1280, 900)
		ui.Advance(time.Second)

		assertVerticalOrder(t, ui, []string{
			"Workspace One",
			"W1 Completed Newest",
			"W1 Mid",
			"W1 Old",
			"W1 Zero",
			"Workspace Two",
			"W2 New",
			"W2 Old",
		})
	})

	t.Run("status", func(t *testing.T) {
		m := layoutModel()
		m.LocalDeviceID = "A"
		m.Snapshot.DeviceID = "A"
		m.Snapshot.Workspaces = []domain.Workspace{
			{ID: "w1", DeviceID: "A", Name: "Workspace One"},
			{ID: "w2", DeviceID: "B", Name: "Workspace Two"},
		}
		base := time.Date(2026, 12, 2, 10, 0, 0, 0, time.Local)
		m.Snapshot.Sessions = []domain.Session{
			// 待我处理
			{ID: "att-old", WorkspaceID: "w1", Title: "Att Old", Status: domain.ExecutionRunning},
			{ID: "att-new", WorkspaceID: "w2", Title: "Att New", Status: domain.ExecutionRunning},
			// 进行中
			{ID: "run-old", WorkspaceID: "w1", Title: "Run Old", Status: domain.ExecutionRunning},
			{ID: "run-new", WorkspaceID: "w2", Title: "Run New", Status: domain.ExecutionRunning},
			// 刚完成
			{ID: "cmp-old", WorkspaceID: "w1", Title: "Cmp Old", Status: domain.ExecutionCompleted, Completion: &domain.ReplyCompletion{CompletedAt: base.Add(10 * time.Minute)}},
			{ID: "cmp-new", WorkspaceID: "w2", Title: "Cmp New", Status: domain.ExecutionCompleted, Completion: &domain.ReplyCompletion{CompletedAt: base.Add(40 * time.Minute)}},
			// 最近
			{ID: "rec-zero", WorkspaceID: "w1", Title: "Rec Zero", Status: domain.ExecutionIdle},
			{ID: "rec-old", WorkspaceID: "w1", Title: "Rec Old", Status: domain.ExecutionIdle},
			{ID: "rec-completed", WorkspaceID: "w2", Title: "Rec Completed Newest", Status: domain.ExecutionCompleted, Completion: &domain.ReplyCompletion{CompletedAt: base.Add(50 * time.Minute)}},
			{ID: "rec-mid", WorkspaceID: "w2", Title: "Rec Mid", Status: domain.ExecutionIdle},
		}
		for _, id := range []string{"att-old", "att-new"} {
			req := domain.PendingRequest{ID: "req-" + id, SessionID: id, Kind: "approval", Title: "Allow", State: domain.RequestPending}
			m.Snapshot.PendingRequests = append(m.Snapshot.PendingRequests, req)
			m.Details[id] = domain.SessionDetail{Requests: []domain.PendingRequest{req}}
		}
		m.CompletedReplies = map[string]app.CompletedReply{
			"cmp-old": {Unread: true},
			"cmp-new": {Unread: true},
		}
		m.Snapshot.SessionInputTimes = map[string]time.Time{
			"att-old":       base.Add(1 * time.Minute),
			"att-new":       base.Add(20 * time.Minute),
			"run-old":       base.Add(2 * time.Minute),
			"run-new":       base.Add(25 * time.Minute),
			"cmp-old":       base.Add(5 * time.Minute),
			"cmp-new":       base.Add(1 * time.Minute),
			"rec-old":       base.Add(3 * time.Minute),
			"rec-completed": base.Add(1 * time.Minute),
			"rec-mid":       base.Add(15 * time.Minute),
		}
		if err := m.SetNavigationGrouping(app.NavigationGroupStatus); err != nil {
			t.Fatal(err)
		}
		m.WorkspaceID = "w1"
		m.SessionID = "rec-old"
		v := New(m, nil, "")
		ui := n.NewTester(v.View, 1280, 1000)
		ui.Advance(time.Second)

		assertVerticalOrder(t, ui, []string{
			"分组：待我处理",
			"Att New",
			"Att Old",
			"分组：进行中",
			"Run New",
			"Run Old",
			"分组：刚完成",
			"Cmp New",
			"Cmp Old",
			"分组：最近",
			"Rec Completed Newest",
			"Rec Mid",
			"Rec Old",
			"Rec Zero",
		})
	})

	t.Run("time-uses-completion-when-newer", func(t *testing.T) {
		m := layoutModel()
		m.LocalDeviceID = "A"
		m.Snapshot.DeviceID = "A"
		m.Snapshot.Workspaces = []domain.Workspace{{ID: "w", DeviceID: "A", Name: "Example"}}
		m.Snapshot.Sessions = []domain.Session{
			{ID: "input-today", WorkspaceID: "w", Title: "Input Today", Status: domain.ExecutionRunning},
			{ID: "completed-today", WorkspaceID: "w", Title: "Completed Today", Status: domain.ExecutionCompleted},
		}
		if err := m.SetNavigationGrouping(app.NavigationGroupTime); err != nil {
			t.Fatal(err)
		}
		v := New(m, nil, "")
		ui := n.NewTester(v.View, 1280, 800)
		ui.Frame()
		today := app.StartOfDay(v.frameTime.In(time.Local))
		m.Snapshot.Sessions[1].Completion = &domain.ReplyCompletion{CompletedAt: today.Add(11*time.Hour + 30*time.Minute)}
		m.Snapshot.SessionInputTimes = map[string]time.Time{
			"input-today":     today.Add(10*time.Hour + 15*time.Minute),
			"completed-today": today.AddDate(0, 0, -1).Add(23 * time.Hour),
		}
		ui.Frame()
		ui.Advance(time.Second)

		assertVerticalOrder(t, ui, []string{
			"分组：今天",
			"Completed Today",
			"Input Today",
		})
		if !ui.HasText("11:30") || !ui.HasText("10:15") {
			t.Fatalf("missing updated time labels: %v", ui.Texts())
		}
	})
}

func TestSidebarWorkspaceModeDisablesManualSessionReorder(t *testing.T) {
	m := navigationFixture()
	base := time.Date(2026, 12, 2, 10, 0, 0, 0, time.Local)
	m.Snapshot.SessionInputTimes = map[string]time.Time{
		"s":              base.Add(20 * time.Minute),
		"other":          base.Add(10 * time.Minute),
		"remote-session": base.Add(30 * time.Minute),
	}
	v := New(m, nil, "")
	ui := n.NewTester(v.View, 1280, 800)
	ui.Advance(time.Second)

	// Non-pinned session context menu in workspace mode hides manual reorder.
	if err := ui.RightClick("Other session"); err != nil {
		t.Fatal(err)
	}
	if ui.HasText("上移一位") || ui.HasText("下移一位") {
		t.Fatal("non-pinned session in workspace mode should not offer manual reorder")
	}
	ui.Key(0, n.KeyEscape)
	ui.Advance(time.Second)

	// Alt+Up on a non-pinned session does not reorder it.
	if err := ui.Click("Other session"); err != nil {
		t.Fatal(err)
	}
	ui.Key(n.Alt, n.KeyUp)
	ui.Advance(300 * time.Millisecond)
	first, _ := ui.Find("Layout")
	second, _ := ui.Find("Other session")
	if first.Y >= second.Y {
		t.Fatalf("Alt+Up unexpectedly reordered non-pinned session: first=%v second=%v", first, second)
	}

	// Dragging a non-pinned session onto its sibling is rejected with pin hint.
	ui.Press(second.X+60, second.Y+second.H/2)
	ui.Move(first.X+60, first.Y+2)
	ui.Advance(100 * time.Millisecond)
	if !ui.HasText("拖到置顶区固定") {
		t.Fatalf("expected pin drag hint in workspace mode, got %v", ui.Texts())
	}
	ui.Release(first.X+60, first.Y+2)
	ui.Advance(300 * time.Millisecond)
	firstAfter, _ := ui.Find("Layout")
	secondAfter, _ := ui.Find("Other session")
	if firstAfter.Y >= secondAfter.Y {
		t.Fatalf("within-workspace drag unexpectedly reordered sessions: first=%v second=%v", firstAfter, secondAfter)
	}
}

func TestSidebarStatusGroupingAnimatesWithinBucketUpdateTimeSort(t *testing.T) {
	m := layoutModel()
	m.Snapshot.Workspaces = []domain.Workspace{{ID: "w", DeviceID: "A", Name: "Example"}}
	base := time.Date(2026, 12, 2, 10, 0, 0, 0, time.Local)
	m.Snapshot.Sessions = []domain.Session{
		{ID: "s-1", WorkspaceID: "w", Title: "Alpha idle", Status: domain.ExecutionIdle},
		{ID: "s-2", WorkspaceID: "w", Title: "Beta idle", Status: domain.ExecutionIdle},
		{ID: "s-3", WorkspaceID: "w", Title: "Gamma idle", Status: domain.ExecutionIdle},
	}
	m.Snapshot.SessionInputTimes = map[string]time.Time{
		"s-1": base.Add(30 * time.Minute),
		"s-2": base.Add(20 * time.Minute),
		"s-3": base.Add(10 * time.Minute),
	}
	if err := m.SetNavigationGrouping(app.NavigationGroupStatus); err != nil {
		t.Fatal(err)
	}
	v := New(m, nil, "")
	ui := n.NewTester(v.View, 1280, 800)
	ui.Advance(time.Second)

	topBefore, _ := ui.Find("Alpha idle")
	before, _ := ui.Find("Gamma idle")
	if before.Y <= topBefore.Y {
		t.Fatalf("initial order wrong: alpha=%v gamma=%v", topBefore, before)
	}

	sentAt := base.Add(40 * time.Minute)
	if err := m.ApplyEvent(domain.Event{
		Sequence:  m.Sequence + 1,
		Type:      "submission",
		SessionID: "s-3",
		Item:      &domain.Item{ID: "msg-gamma", Kind: "user", SentAt: &sentAt},
	}); err != nil {
		t.Fatal(err)
	}
	ui.Frame()
	ui.Advance(65 * time.Millisecond)
	ui.Frame()
	mid, _ := ui.Find("Gamma idle")
	if !(mid.Y < before.Y-1 && mid.Y > topBefore.Y+1) {
		t.Fatalf("within-bucket update-time promotion did not animate smoothly: before=%g mid=%g target=%g", before.Y, mid.Y, topBefore.Y)
	}
	ui.Advance(time.Second)
	gammaFinal, _ := ui.Find("Gamma idle")
	alphaFinal, _ := ui.Find("Alpha idle")
	if gammaFinal.Y >= alphaFinal.Y {
		t.Fatalf("gamma did not settle above alpha: gamma=%v alpha=%v", gammaFinal, alphaFinal)
	}
}

func TestSidebarGroupingSwitchAnimatesSessionsBetweenGroups(t *testing.T) {
	now := time.Now().In(time.Local)
	m := groupingFixture(now)
	m.Navigation.Pinned = []app.SessionLocation{
		{DeviceID: "B", WorkspaceID: "remote", SessionID: "s-pinned"},
	}
	v := New(m, nil, "")
	ui := n.NewTester(v.View, 1280, 800)
	ui.Advance(time.Second)

	switchTo := func(item string) {
		t.Helper()
		if err := ui.Click("工作区菜单"); err != nil {
			t.Fatal(err)
		}
		if err := ui.ChooseMenuItem(item); err != nil {
			t.Fatal(err)
		}
	}

	assertMovesSmoothly := func(label, menuItem, movingTitle, pinnedTitle string) {
		t.Helper()
		before, ok := ui.Find(movingTitle)
		if !ok {
			t.Fatalf("%s: missing %q before switch", label, movingTitle)
		}
		pinnedBefore, ok := ui.Find(pinnedTitle)
		if !ok {
			t.Fatalf("%s: missing pinned %q before switch", label, pinnedTitle)
		}

		switchTo(menuItem)
		ui.Frame()
		if v.navigationGeometry.groupingFadeAt.IsZero() {
			t.Fatalf("%s: expected new group headers to start fading in", label)
		}
		ui.Advance(80 * time.Millisecond)
		ui.Frame()
		mid, ok := ui.Find(movingTitle)
		if !ok {
			t.Fatalf("%s: missing %q mid-animation", label, movingTitle)
		}
		pinnedMid, ok := ui.Find(pinnedTitle)
		if !ok {
			t.Fatalf("%s: missing pinned %q mid-animation", label, pinnedTitle)
		}

		ui.Advance(time.Second)
		end, ok := ui.Find(movingTitle)
		if !ok {
			t.Fatalf("%s: missing %q after settling", label, movingTitle)
		}
		pinnedEnd, ok := ui.Find(pinnedTitle)
		if !ok {
			t.Fatalf("%s: missing pinned %q after settling", label, pinnedTitle)
		}

		if math.Abs(float64(end.Y-before.Y)) < 20 {
			t.Fatalf("%s: expected %q to move materially: before=%g end=%g", label, movingTitle, before.Y, end.Y)
		}
		lo, hi := min(before.Y, end.Y), max(before.Y, end.Y)
		if !(mid.Y > lo+1 && mid.Y < hi-1) {
			t.Fatalf("%s: %q did not ease smoothly between groups: before=%g mid=%g end=%g", label, movingTitle, before.Y, mid.Y, end.Y)
		}
		if math.Abs(float64(pinnedMid.Y-pinnedBefore.Y)) > 0.5 || math.Abs(float64(pinnedEnd.Y-pinnedBefore.Y)) > 0.5 {
			t.Fatalf("%s: pinned session drifted during grouping switch: before=%g mid=%g end=%g", label, pinnedBefore.Y, pinnedMid.Y, pinnedEnd.Y)
		}
		if !v.navigationGeometry.groupingFadeAt.IsZero() {
			t.Fatalf("%s: group header fade did not clear after settling", label)
		}
	}

	// Workspace -> Status: "Remote running" moves up from second workspace into "进行中"
	assertMovesSmoothly("workspace->status", "按状态分组", "Remote running", "Pinned task")
	// Status -> Time: "Remote running" moves across groups from "进行中" into "今天"
	assertMovesSmoothly("status->time", "按时间分组", "Remote running", "Pinned task")
	// Time -> Workspace: "Remote running" returns down into second workspace
	assertMovesSmoothly("time->workspace", "按工作区分组", "Remote running", "Pinned task")

	// Rapid mid-flight retargeting: Workspace -> Status, then mid-flight -> Time.
	startPos, _ := ui.Find("Remote running")
	switchTo("按状态分组")
	ui.Frame()
	ui.Advance(80 * time.Millisecond)
	ui.Frame()
	flightPos, _ := ui.Find("Remote running")

	switchTo("按时间分组")
	ui.Frame()
	retargetedStart, _ := ui.Find("Remote running")
	// On the retarget frame itself, the row should start from its mid-flight position rather than snapping.
	if math.Abs(float64(retargetedStart.Y-flightPos.Y)) > 4 {
		t.Fatalf("retarget snapped instead of continuing from mid-flight: start=%g flight=%g retarget=%g", startPos.Y, flightPos.Y, retargetedStart.Y)
	}
	ui.Advance(time.Second)
	finalPos, _ := ui.Find("Remote running")
	if math.Abs(float64(finalPos.Y-retargetedStart.Y)) < 20 {
		t.Fatalf("expected retargeted grouping switch to move into final time group: retarget=%g final=%g", retargetedStart.Y, finalPos.Y)
	}
}

func TestSidebarGroupingSwitchCollapsedWorkspaceAndReduceMotion(t *testing.T) {
	now := time.Now().In(time.Local)
	m := groupingFixture(now)
	v := New(m, nil, "")
	v.collapsedWorkspaces["remote"] = true
	ui := n.NewTester(v.View, 1280, 800)
	ui.Advance(time.Second)

	if _, ok := ui.Find("Remote running"); ok {
		t.Fatal("expected collapsed workspace session to be hidden before switch")
	}

	v.setNavigationGrouping(app.NavigationGroupStatus)
	ui.Frame()
	// Hidden session had no previous top coordinate, so it must not receive a fly-in offset.
	hiddenKey := navigationKey{
		kind: navigationSession,
		ref:  app.SessionLocation{DeviceID: "B", WorkspaceID: "remote", SessionID: "s-running"},
	}
	if off, ok := v.navigationGeometry.offsets[hiddenKey]; ok {
		t.Fatalf("hidden collapsed session should not receive stale move offset: %+v", off)
	}
	ui.Advance(time.Second)

	// ReduceMotion: switching grouping settles immediately with zero offsets and no fade.
	ui.SetPreferences(n.Preferences{ReduceMotion: true})
	v.setNavigationGrouping(app.NavigationGroupWorkspace)
	ui.Frame()
	if len(v.navigationGeometry.offsets) != 0 {
		t.Fatalf("ReduceMotion should not schedule move offsets: %+v", v.navigationGeometry.offsets)
	}
	if !v.navigationGeometry.groupingFadeAt.IsZero() {
		t.Fatal("ReduceMotion should not schedule group header fade")
	}
}
