package main

import (
	"fmt"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/mobileclient"
)

func newSessionListTestApp(t testing.TB, count int) (*mobileApp, *mobileApp) {
	t.Helper()
	root := newTestPoolApp(t)
	dev := attachTestPoolDevice(root, "dev-a", "Mac A", true)
	root.focusedDeviceID = "dev-a"
	ws := domain.Workspace{ID: "ws-1", DeviceID: "dev-a", Name: "Shioji", Revision: 1}
	base := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	sessions := make([]domain.Session, 0, count)
	inputTimes := make(map[string]time.Time, count)
	for i := 1; i <= count; i++ {
		id := fmt.Sprintf("s-%d", i)
		sessions = append(sessions, domain.Session{
			ID:          id,
			WorkspaceID: ws.ID,
			Title:       fmt.Sprintf("会话 %d", i),
			Revision:    1,
			Status:      domain.ExecutionIdle,
			Context:     domain.LaunchContext{DeviceID: "dev-a"},
		})
		inputTimes[id] = base.Add(-time.Duration(i) * time.Minute)
	}
	dev.model.Snapshot.Workspaces = []domain.Workspace{ws}
	dev.model.Snapshot.Sessions = sessions
	dev.model.Snapshot.SessionInputTimes = inputTimes
	return root, dev
}

func TestSessionListStatusOverlayDoesNotShiftOrRemountRows(t *testing.T) {
	root, _ := newSessionListTestApp(t, 12)
	tester := ui.NewTester(func() {
		root.homeView()
	}, 390, 500)
	tester.Advance(time.Second)

	initial, ok := tester.Find("会话 5")
	if !ok {
		t.Fatal("missing initial session row before scrolling")
	}

	// Scroll down so resetting the scroll node ID would visibly snap back to top.
	tester.Scroll(ui.Point{X: 195, Y: 250}, 0, 120)
	tester.Advance(time.Second)

	before, ok := tester.Find("会话 5")
	if !ok {
		t.Fatal("missing visible session row before status change")
	}
	if before.Y >= initial.Y-20 {
		t.Fatalf("expected scroll to move session row upward: initial.Y=%g before.Y=%g", initial.Y, before.Y)
	}

	root.sessionListNotice = "正在连接所属设备…"
	root.Sync()
	tester.Frame()
	tester.Advance(250 * time.Millisecond)

	if _, ok := tester.Find("正在连接所属设备…"); !ok {
		t.Fatal("expected immediate sessionListNotice overlay to be visible")
	}
	during, ok := tester.Find("会话 5")
	if !ok {
		t.Fatal("missing session row while status overlay is visible")
	}
	if delta := math.Abs(float64(during.Y - before.Y)); delta > 0.5 {
		t.Fatalf("status overlay shifted or remounted session list: before.Y=%g during.Y=%g", before.Y, during.Y)
	}

	root.sessionListNotice = ""
	root.Sync()
	tester.Frame()
	tester.Advance(250 * time.Millisecond)

	after, ok := tester.Find("会话 5")
	if !ok {
		t.Fatal("missing session row after clearing status")
	}
	if delta := math.Abs(float64(after.Y - before.Y)); delta > 0.5 {
		t.Fatalf("clearing status shifted or remounted session list: before.Y=%g after.Y=%g", before.Y, after.Y)
	}
}

func TestSessionListArchiveBusyGracePeriodSuppressesBriefFlash(t *testing.T) {
	root, _ := newSessionListTestApp(t, 3)
	tester := ui.NewTester(func() {
		root.homeView()
	}, 390, 600)
	tester.Advance(time.Second)

	before, ok := tester.Find("会话 1")
	if !ok {
		t.Fatal("missing initial session row")
	}

	// Brief archive RPC (< 250ms) must not flash a busy banner.
	root.sessionArchiveRequest.busy = true
	root.Sync()
	tester.Frame()
	tester.Advance(100 * time.Millisecond)
	if _, ok := tester.Find("正在更新会话归档…"); ok {
		t.Fatal("brief archive request flashed busy status within grace period")
	}

	root.sessionArchiveRequest.busy = false
	root.Sync()
	tester.Frame()
	tester.Advance(300 * time.Millisecond)
	if _, ok := tester.Find("正在更新会话归档…"); ok {
		t.Fatal("stale busy status appeared after archive request finished")
	}

	// Slow archive RPC (>= 250ms) shows busy status in overlay without shifting rows.
	root.sessionArchiveRequest.busy = true
	root.Sync()
	tester.Frame()
	tester.Advance(sessionListBusyDelay + 20*time.Millisecond)
	if _, ok := tester.Find("正在更新会话归档…"); !ok {
		t.Fatal("expected busy status after grace period elapsed")
	}
	during, ok := tester.Find("会话 1")
	if !ok {
		t.Fatal("missing session row while busy status is visible")
	}
	if delta := math.Abs(float64(during.Y - before.Y)); delta > 0.5 {
		t.Fatalf("busy status shifted session row: before.Y=%g during.Y=%g", before.Y, during.Y)
	}

	// Errors must still appear immediately without waiting for the busy grace period.
	root.sessionArchiveRequest.busy = false
	root.sessionArchiveRequest.err = "归档失败，请重试"
	root.Sync()
	tester.Frame()
	if _, ok := tester.Find("归档失败，请重试"); !ok {
		t.Fatal("expected archive error status immediately without grace delay")
	}
}

func TestSessionListArchiveRowExitAnimatesSmoothlyWhileBusyToggles(t *testing.T) {
	root, dev := newSessionListTestApp(t, 3)
	tester := ui.NewTester(func() {
		root.homeView()
	}, 390, 600)
	tester.Advance(time.Second)

	before, ok := tester.Find("会话 2")
	if !ok {
		t.Fatal("missing second session row")
	}

	// Start archive RPC, let it cross the busy grace period so status overlay appears,
	// then finish by applying the archive receipt and clearing busy.
	root.sessionArchiveRequest.busy = true
	tester.Frame()
	tester.Advance(sessionListBusyDelay + 20*time.Millisecond)

	archived := dev.model.Snapshot.Sessions[0]
	archived.Archived = true
	archived.Revision++
	dev.applySessionArchiveResult(archived)
	root.sessionArchiveRequest.busy = false

	tester.Frame()
	tester.Advance(60 * time.Millisecond)
	mid, ok := tester.Find("会话 2")
	if !ok {
		t.Fatal("missing second session row mid-transition")
	}

	tester.Advance(time.Second)
	end, ok := tester.Find("会话 2")
	if !ok {
		t.Fatal("missing second session row after transition settled")
	}

	if end.Y >= before.Y-20 {
		t.Fatalf("second row did not move up after archiving first row: before.Y=%g end.Y=%g", before.Y, end.Y)
	}
	if mid.Y <= end.Y+2 || mid.Y >= before.Y-2 {
		t.Fatalf("second row snapped instead of easing smoothly when busy toggled: before.Y=%g mid.Y=%g end.Y=%g", before.Y, mid.Y, end.Y)
	}
}

func TestApplyArchiveResultsUpdateSnapshotMonotonically(t *testing.T) {
	root, dev := newSessionListTestApp(t, 2)
	root.filter = mobileclient.WorkspaceLocation{DeviceID: "dev-a", WorkspaceID: "ws-1"}

	// Stale session revision must not overwrite current revision.
	dev.model.Snapshot.Sessions[0].Revision = 5
	staleSession := dev.model.Snapshot.Sessions[0]
	staleSession.Archived = true
	staleSession.Revision = 4
	dev.applySessionArchiveResult(staleSession)
	if dev.model.Snapshot.Sessions[0].Archived {
		t.Fatal("stale session archive receipt overwrote newer snapshot revision")
	}

	// Newer session revision applies immediately.
	nextSession := dev.model.Snapshot.Sessions[0]
	nextSession.Archived = true
	nextSession.Revision = 6
	dev.applySessionArchiveResult(nextSession)
	if !dev.model.Snapshot.Sessions[0].Archived || dev.model.Snapshot.Sessions[0].Revision != 6 {
		t.Fatalf("newer session archive receipt not applied: %+v", dev.model.Snapshot.Sessions[0])
	}

	// Stale workspace revision must not overwrite current revision.
	dev.model.Snapshot.Workspaces[0].Revision = 3
	staleWorkspace := dev.model.Snapshot.Workspaces[0]
	staleWorkspace.Archived = true
	staleWorkspace.Revision = 2
	dev.applyWorkspaceArchiveResult(staleWorkspace)
	if dev.model.Snapshot.Workspaces[0].Archived {
		t.Fatal("stale workspace archive receipt overwrote newer snapshot revision")
	}

	// Newer workspace archive receipt updates snapshot and leaves archived workspace filter scope.
	nextWorkspace := dev.model.Snapshot.Workspaces[0]
	nextWorkspace.Archived = true
	nextWorkspace.Revision = 4
	dev.applyWorkspaceArchiveResult(nextWorkspace)
	if !dev.model.Snapshot.Workspaces[0].Archived || dev.model.Snapshot.Workspaces[0].Revision != 4 {
		t.Fatalf("newer workspace archive receipt not applied: %+v", dev.model.Snapshot.Workspaces[0])
	}
	if root.filter != (mobileclient.WorkspaceLocation{}) {
		t.Fatalf("archiving filtered workspace did not reset browse scope: got %+v", root.filter)
	}
}

func TestSessionListRowsSortEveryGroupByUpdatedAtDescending(t *testing.T) {
	root, dev := newSessionListTestApp(t, 0)
	ws := domain.Workspace{ID: "ws-1", DeviceID: "dev-a", Name: "Shioji", Revision: 1}
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	other := domain.Workspace{ID: "ws-2", DeviceID: "dev-a", Name: "Atlas", Revision: 1}
	dev.model.Snapshot.Workspaces = []domain.Workspace{ws, other}
	dev.model.Snapshot.Sessions = []domain.Session{
		{ID: "pin-1", WorkspaceID: ws.ID, Title: "置顶 1", Revision: 1, Status: domain.ExecutionIdle, Context: domain.LaunchContext{DeviceID: "dev-a"}},
		{ID: "pin-2", WorkspaceID: ws.ID, Title: "置顶 2", Revision: 1, Status: domain.ExecutionIdle, Context: domain.LaunchContext{DeviceID: "dev-a"}},
		{ID: "idle-old", WorkspaceID: ws.ID, Title: "旧空闲", Revision: 1, Status: domain.ExecutionIdle, Context: domain.LaunchContext{DeviceID: "dev-a"}},
		{ID: "idle-comp", WorkspaceID: other.ID, Title: "刚完成更新", Revision: 1, Status: domain.ExecutionIdle, Completion: &domain.ReplyCompletion{CompletedAt: now.Add(-5 * time.Minute)}, Context: domain.LaunchContext{DeviceID: "dev-a"}},
		{ID: "idle-zero", WorkspaceID: ws.ID, Title: "无时间", Revision: 1, Status: domain.ExecutionIdle, Context: domain.LaunchContext{DeviceID: "dev-a"}},
		{ID: "run-old", WorkspaceID: ws.ID, Title: "旧运行", Revision: 1, Status: domain.ExecutionRunning, Context: domain.LaunchContext{DeviceID: "dev-a"}},
		{ID: "run-new", WorkspaceID: other.ID, Title: "新运行", Revision: 1, Status: domain.ExecutionRunning, Context: domain.LaunchContext{DeviceID: "dev-a"}},
	}
	dev.model.Snapshot.SessionInputTimes = map[string]time.Time{
		"pin-1":     now.Add(-60 * time.Minute),
		"pin-2":     now.Add(-1 * time.Minute),
		"idle-old":  now.Add(-20 * time.Minute),
		"idle-comp": now.Add(-30 * time.Minute),
		"run-old":   now.Add(-40 * time.Minute),
		"run-new":   now.Add(-10 * time.Minute),
	}
	root.sessionPins = []app.SessionLocation{
		{DeviceID: "dev-a", WorkspaceID: ws.ID, SessionID: "pin-1"},
		{DeviceID: "dev-a", WorkspaceID: ws.ID, SessionID: "pin-2"},
	}

	rowIDs := func(rows []mobileSessionRow) []string {
		ids := make([]string, len(rows))
		for i, row := range rows {
			ids[i] = row.session.ID
		}
		return ids
	}

	catalogs := root.browseCatalogs()
	// Sessions from both workspaces share status and date sections. Pins keep their manual order.
	groups, _ := root.sessionListRows(catalogs, now, false)
	if len(groups) != 6 {
		t.Fatalf("got %d sections across two workspaces, want 6", len(groups))
	}
	if got := rowIDs(groups[0].rows); !slices.Equal(got, []string{"pin-1", "pin-2"}) {
		t.Fatalf("pinned order = %v, want [pin-1 pin-2]", got)
	}
	if got := rowIDs(groups[2].rows); !slices.Equal(got, []string{"run-new", "run-old"}) {
		t.Fatalf("running order = %v, want [run-new run-old]", got)
	}
	if got := rowIDs(groups[3].rows); !slices.Equal(got, []string{"idle-comp", "idle-old"}) {
		t.Fatalf("today order = %v, want [idle-comp idle-old]", got)
	}
	if got := rowIDs(groups[5].rows); !slices.Equal(got, []string{"idle-zero"}) {
		t.Fatalf("earlier order = %v, want [idle-zero]", got)
	}

	// Flat search list sorts all sessions by updatedAt desc.
	flatGroups, _ := root.sessionListRows(catalogs, now, true)
	if got := rowIDs(flatGroups[0].rows); !slices.Equal(got, []string{"pin-2", "idle-comp", "run-new", "idle-old", "run-old", "pin-1", "idle-zero"}) {
		t.Fatalf("flat order = %v, want [pin-2 idle-comp run-new idle-old run-old pin-1 idle-zero]", got)
	}
}

func TestSessionListForkGroupsByItsOwnActivity(t *testing.T) {
	root, dev := newSessionListTestApp(t, 0)
	ws := domain.Workspace{ID: "ws-1", DeviceID: "dev-a", Name: "Shioji"}
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.Local)
	forkedAt := now.Add(-time.Minute)
	dev.model.Snapshot.Workspaces = []domain.Workspace{ws}
	dev.model.Snapshot.Sessions = []domain.Session{
		{ID: "fork", WorkspaceID: ws.ID, ForkedFrom: "source", ForkActivityAt: &forkedAt},
		{ID: "undated", WorkspaceID: ws.ID},
	}

	catalogs := root.browseCatalogs()
	groups, _ := root.sessionListRows(catalogs, now, false)
	if rows := groups[3].rows; len(rows) != 1 || rows[0].session.ID != "fork" {
		t.Fatalf("today should contain the fork before loading its history: %+v", rows)
	}
	if rows := groups[5].rows; len(rows) != 1 || rows[0].session.ID != "undated" {
		t.Fatalf("earlier should contain only the undated session: %+v", rows)
	}
}

func TestSessionListStatusChangeAnimatesSessionRows(t *testing.T) {
	root, dev := newSessionListTestApp(t, 0)
	ws1 := domain.Workspace{ID: "ws-1", DeviceID: "dev-a", Name: "Alpha", Revision: 1}
	ws2 := domain.Workspace{ID: "ws-2", DeviceID: "dev-a", Name: "Beta", Revision: 1}
	now := time.Now().In(time.Local)
	today := app.StartOfDay(now)
	dev.model.Snapshot.Workspaces = []domain.Workspace{ws1, ws2}
	dev.model.Snapshot.Sessions = []domain.Session{
		{ID: "s-idle-1", WorkspaceID: ws1.ID, Title: "旧任务 A", Revision: 1, Status: domain.ExecutionIdle, Context: domain.LaunchContext{DeviceID: "dev-a"}},
		{ID: "s-idle-2", WorkspaceID: ws1.ID, Title: "旧任务 B", Revision: 1, Status: domain.ExecutionIdle, Context: domain.LaunchContext{DeviceID: "dev-a"}},
		{ID: "s-run", WorkspaceID: ws2.ID, Title: "进行中会话", Revision: 1, Status: domain.ExecutionRunning, Context: domain.LaunchContext{DeviceID: "dev-a"}},
	}
	dev.model.Snapshot.SessionInputTimes = map[string]time.Time{
		"s-idle-1": today.AddDate(0, 0, -2).Add(10 * time.Hour),
		"s-idle-2": today.AddDate(0, 0, -1).Add(10 * time.Hour),
		"s-run":    today.Add(9 * time.Hour),
	}

	tester := ui.NewTester(func() {
		root.homeView()
	}, 390, 700)
	tester.Advance(time.Second)

	assertStatusMove := func(label string, next domain.ExecutionState, title string) {
		t.Helper()
		before, ok := tester.Find(title)
		if !ok {
			t.Fatalf("%s: missing %q before switch", label, title)
		}
		dev.model.Snapshot.Sessions[2].Status = next
		root.Sync()
		tester.Frame()
		tester.Advance(80 * time.Millisecond)
		mid, ok := tester.Find(title)
		if !ok {
			t.Fatalf("%s: missing %q mid-transition", label, title)
		}
		tester.Advance(time.Second)
		end, ok := tester.Find(title)
		if !ok {
			t.Fatalf("%s: missing %q after settling", label, title)
		}
		if math.Abs(float64(end.Y-before.Y)) < 20 {
			t.Fatalf("%s: expected %q to move materially: before.Y=%g end.Y=%g", label, title, before.Y, end.Y)
		}
		lo, hi := min(before.Y, end.Y), max(before.Y, end.Y)
		if !(mid.Y > lo+1 && mid.Y < hi-1) {
			t.Fatalf("%s: %q snapped instead of animating between groups: before.Y=%g mid.Y=%g end.Y=%g", label, title, before.Y, mid.Y, end.Y)
		}
	}

	// Move s-run below s-idle-2 by setting an earlier input time so running->earlier moves materially.
	dev.model.Snapshot.SessionInputTimes["s-run"] = today.AddDate(0, 0, -3).Add(9 * time.Hour)
	assertStatusMove("running->earlier", domain.ExecutionIdle, "进行中会话")
	assertStatusMove("earlier->running", domain.ExecutionRunning, "进行中会话")

	// ReduceMotion: section transition settles immediately without intermediate drift.
	tester.SetPreferences(ui.Preferences{ReduceMotion: true})
	beforeReduced, _ := tester.Find("进行中会话")
	dev.model.Snapshot.Sessions[2].Status = domain.ExecutionIdle
	root.Sync()
	tester.Frame()
	firstFrame, ok := tester.Find("进行中会话")
	if !ok {
		t.Fatal("missing session row on reduced-motion status switch")
	}
	tester.Advance(time.Second)
	settledReduced, _ := tester.Find("进行中会话")
	if math.Abs(float64(settledReduced.Y-beforeReduced.Y)) < 20 {
		t.Fatalf("expected reduced-motion status switch to move row: before.Y=%g settled.Y=%g", beforeReduced.Y, settledReduced.Y)
	}
	if math.Abs(float64(firstFrame.Y-settledReduced.Y)) > 0.5 {
		t.Fatalf("reduced-motion status switch did not settle on frame 1: first.Y=%g settled.Y=%g", firstFrame.Y, settledReduced.Y)
	}
}

func TestSessionListScopeFiltersByDeviceNotWorkspace(t *testing.T) {
	root := newTestPoolApp(t)
	// Selecting a device invalidates the home window even when this test has no UIKit host.
	root.home = &mygo.Window{}
	devA := attachTestPoolDevice(root, "dev-a", "MBA at Home", true)
	devB := attachTestPoolDevice(root, "dev-b", "MBP at Work", true)
	root.savedDevices.Devices[0].Icon = app.DeviceIconLaptop
	root.savedDevices.Devices[1].Icon = app.DeviceIconMonitor
	root.focusedDeviceID = "dev-a"

	now := time.Date(2026, 12, 3, 20, 0, 0, 0, time.UTC)
	devA.model.Snapshot.Workspaces = []domain.Workspace{
		{ID: "ws-a1", DeviceID: "dev-a", Name: "shioji", Revision: 1},
		{ID: "ws-a2", DeviceID: "dev-a", Name: "typora", Revision: 1},
	}
	devA.model.Snapshot.Sessions = []domain.Session{
		{ID: "sa1", WorkspaceID: "ws-a1", Title: "Home A1", Status: domain.ExecutionIdle, Context: domain.LaunchContext{DeviceID: "dev-a"}},
		{ID: "sa2", WorkspaceID: "ws-a2", Title: "Home A2", Status: domain.ExecutionRunning, Context: domain.LaunchContext{DeviceID: "dev-a"}},
	}
	devB.model.Snapshot.Workspaces = []domain.Workspace{
		{ID: "ws-b1", DeviceID: "dev-b", Name: "shioji", Revision: 1},
		{ID: "ws-b2", DeviceID: "dev-b", Name: "cage", Revision: 1},
	}
	devB.model.Snapshot.Sessions = []domain.Session{
		{ID: "sb1", WorkspaceID: "ws-b1", Title: "Work B1", Status: domain.ExecutionIdle, Context: domain.LaunchContext{DeviceID: "dev-b"}},
		{ID: "sb2", WorkspaceID: "ws-b2", Title: "Work B2", Status: domain.ExecutionIdle, Context: domain.LaunchContext{DeviceID: "dev-b"}},
	}
	root.sessionPins = []app.SessionLocation{
		{DeviceID: "dev-a", WorkspaceID: "ws-a1", SessionID: "sa1"},
		{DeviceID: "dev-b", WorkspaceID: "ws-b1", SessionID: "sb1"},
	}

	catalogs := root.browseCatalogs()
	devices := root.sessionDeviceChoices(catalogs)
	if len(devices) != 2 || devices[0].deviceID != "dev-a" || devices[0].name != "MBA at Home" || devices[0].icon != app.DeviceIconLaptop ||
		devices[1].deviceID != "dev-b" || devices[1].name != "MBP at Work" || devices[1].icon != app.DeviceIconMonitor {
		t.Fatalf("sessionDeviceChoices = %+v", devices)
	}

	// Select device B as scope: shows all workspaces/sessions on dev-b, hides dev-a.
	rev := root.signals().sessionsRev
	before := rev.Peek()
	root.selectListScope(mobileclient.WorkspaceLocation{DeviceID: "dev-b"})
	if rev.Peek() == before {
		t.Fatal("device selection did not refresh the session list")
	}
	if cmds := root.workspaceListCommands(root.filter); len(cmds) != 0 {
		t.Fatalf("device-only scope unexpectedly produced workspace commands: %+v", cmds)
	}

	groups, count := root.sessionListRows(catalogs, now, false)
	if count != 2 {
		t.Fatalf("dev-b session count = %d, want 2", count)
	}
	if len(groups[0].rows) != 1 || groups[0].rows[0].session.ID != "sb1" || groups[0].rows[0].address != "" {
		t.Fatalf("dev-b pinned rows = %+v", groups[0].rows)
	}
	var nonEmpty []mobileSessionGroup
	for _, g := range groups[1:] {
		if len(g.rows) > 0 {
			nonEmpty = append(nonEmpty, g)
		}
	}
	if len(nonEmpty) != 1 || nonEmpty[0].key != "time:earlier" || nonEmpty[0].rows[0].session.ID != "sb2" || nonEmpty[0].rows[0].address != "" {
		t.Fatalf("dev-b scoped groups = %+v", nonEmpty)
	}

	// Inline search "device" filter keeps only hits on the selected device.
	root.inlineSearchScope = "device"
	hits := []mobileclient.DeviceSearchHit{
		{DeviceID: "dev-a", WorkspaceID: "ws-a1", SessionID: "sa1"},
		{DeviceID: "dev-b", WorkspaceID: "ws-b1", SessionID: "sb1"},
		{DeviceID: "dev-b", WorkspaceID: "ws-b2", SessionID: "sb2"},
	}
	filteredHits := root.filterInlineSearchHits(hits)
	if len(filteredHits) != 2 || filteredHits[0].SessionID != "sb1" || filteredHits[1].SessionID != "sb2" {
		t.Fatalf("device-scoped inline search hits = %+v", filteredHits)
	}
}

func TestSessionListDeviceFilterMenuAllDevicesIconAndSeparator(t *testing.T) {
	if mobileMenuIcon(layersSymbol) == nil {
		t.Fatal("expected non-nil menu icon for layersSymbol")
	}

	root := newTestPoolApp(t)
	root.home = &mygo.Window{}
	attachTestPoolDevice(root, "dev-a", "Studio Display Mac", true)
	attachTestPoolDevice(root, "dev-b", "MacBook Pro", true)
	root.savedDevices.Devices[0].Icon = app.DeviceIconMonitor
	root.savedDevices.Devices[1].Icon = app.DeviceIconLaptop

	devices := root.sessionDeviceChoices(root.browseCatalogs())
	tester := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			root.sessionListToolbar(devices, root.filter.DeviceID == "")
		})
	}, 390, 120)
	tester.Frame()

	btn, ok := tester.AccessByRole(ui.RoleMenuButton, "切换会话范围")
	if !ok {
		t.Fatalf("expected RoleMenuButton 切换会话范围, got texts=%v", tester.Texts())
	}
	tester.ClickAt(ui.Point{X: btn.Bounds.X + btn.Bounds.W/2, Y: btn.Bounds.Y + btn.Bounds.H/2})
	tester.Frame()

	want := []string{"全部设备", "-", "Studio Display Mac", "MacBook Pro"}
	if got := tester.Menu(); !slices.Equal(got, want) {
		t.Fatalf("device filter menu = %v, want %v", got, want)
	}

	if err := tester.ChooseMenuItem("MacBook Pro"); err != nil {
		t.Fatalf("choose device item: %v", err)
	}
	if root.filter.DeviceID != "dev-b" {
		t.Fatalf("filter.DeviceID = %q, want %q", root.filter.DeviceID, "dev-b")
	}

	tester.ClickAt(ui.Point{X: btn.Bounds.X + btn.Bounds.W/2, Y: btn.Bounds.Y + btn.Bounds.H/2})
	tester.Frame()
	if err := tester.ChooseMenuItem("全部设备"); err != nil {
		t.Fatalf("choose all devices item: %v", err)
	}
	if root.filter != (mobileclient.WorkspaceLocation{}) {
		t.Fatalf("filter after selecting 全部设备 = %+v, want empty", root.filter)
	}
}

func TestContextMenuPublishDoesNotStarveOnRepeatedFrames(t *testing.T) {
	var m mobileContextMenu
	defer m.cancelPending()
	viewport := ui.Rect{X: 0, Y: 0, W: 390, H: 800}

	makeFrame := func(rows ...contextMenuRow) contextMenuFrame {
		return contextMenuFrame{rows: rows, zoom: 1}
	}

	// Initial publish with two sessions.
	m.publish(nil, nil, makeFrame(
		contextMenuRow{Key: "s1", Rect: [4]float32{0, 100, 390, 50}, Preview: true},
		contextMenuRow{Key: "s2", Rect: [4]float32{0, 150, 390, 50}, Preview: true},
	), viewport)
	if m.sequence != 1 || len(m.lastRows) != 2 {
		t.Fatalf("initial publish: seq=%d rows=%d, want seq=1 rows=2", m.sequence, len(m.lastRows))
	}

	// Frame 1 after archiving s1: structural change publishes immediately with pre-collapse rect.
	m.publish(nil, nil, makeFrame(
		contextMenuRow{Key: "s2", Rect: [4]float32{0, 150, 390, 50}, Preview: true},
	), viewport)
	if m.sequence != 2 || len(m.lastRows) != 1 || m.lastRows[0].Rect[1] != 150 {
		t.Fatalf("post-archive frame 1: seq=%d lastRows=%+v", m.sequence, m.lastRows)
	}

	// Row s2 slides up to y=100; first rect-only update arms one throttle timer.
	m.publish(nil, nil, makeFrame(
		contextMenuRow{Key: "s2", Rect: [4]float32{0, 125, 390, 50}, Preview: true},
	), viewport)
	if m.debounceTimer == nil {
		t.Fatal("expected pending throttle timer after rect shift")
	}
	firstTimer, firstToken := m.debounceTimer, m.pendingToken

	// Subsequent frames (e.g. 33ms periodic rebuilds while undo toast is visible) must update
	// pendingRows in place without resetting or starving the existing timer.
	for i := 0; i < 6; i++ {
		m.publish(nil, nil, makeFrame(
			contextMenuRow{Key: "s2", Rect: [4]float32{0, 100, 390, 50}, Preview: true},
		), viewport)
		if m.debounceTimer != firstTimer || m.pendingToken != firstToken {
			t.Fatalf("frame %d reset throttle timer (starvation regression): timerSame=%v token=%d want=%d",
				i, m.debounceTimer == firstTimer, m.pendingToken, firstToken)
		}
	}
	if len(m.pendingRows) != 1 || m.pendingRows[0].Rect[1] != 100 {
		t.Fatalf("pendingRows did not capture latest settled rect: %+v", m.pendingRows)
	}

	// Flushing the armed token commits the settled rect and clears the timer.
	m.flushPending(nil, nil, firstToken)
	if m.sequence != 3 || len(m.lastRows) != 1 || m.lastRows[0].Rect[1] != 100 || m.debounceTimer != nil {
		t.Fatalf("after flush: seq=%d lastRows=%+v timer=%v", m.sequence, m.lastRows, m.debounceTimer)
	}

	// Stale token after cancelPending must be ignored.
	m.publish(nil, nil, makeFrame(
		contextMenuRow{Key: "s2", Rect: [4]float32{0, 80, 390, 50}, Preview: true},
	), viewport)
	staleToken := m.pendingToken
	m.cancelPending()
	m.flushPending(nil, nil, staleToken)
	if m.sequence != 3 || m.lastRows[0].Rect[1] != 100 {
		t.Fatalf("stale flush mutated state after cancelPending: seq=%d lastRows=%+v", m.sequence, m.lastRows)
	}
}

func TestArchiveUndoToastRepaintsWithoutRebuildingSessionList(t *testing.T) {
	root, dev := newSessionListTestApp(t, 3)
	builds := 0
	tester := ui.NewTester(func() {
		builds++
		root.homeView()
	}, 390, 600)
	tester.Advance(time.Second)

	archived := dev.model.Snapshot.Sessions[0]
	archived.Archived = true
	archived.Revision++
	dev.applySessionArchiveResult(archived)
	if root.undoToast == nil {
		t.Fatal("expected archive undo toast to be shown")
	}
	// Align expiry with tester's virtual clock after initial Advance.
	root.undoToast.expiresAt = tester.Now().Add(mobileUndoToastDuration)

	tester.Frame()
	// Let row exit (240ms) and toast enter (200ms) transitions finish.
	tester.Advance(400 * time.Millisecond)
	if _, ok := tester.Find("撤销归档"); !ok {
		t.Fatal("expected undo toast button while visible")
	}

	// While the countdown bar animates for the next second, the session list view must
	// not undergo 30fps full rebuilds (which previously starved context menu updates).
	buildsAfterSettle := builds
	tester.Advance(time.Second)
	if delta := builds - buildsAfterSettle; delta > 2 {
		t.Fatalf("archive undo toast caused %d full session-list rebuilds in 1s (want <= 2)", delta)
	}

	// Toast still expires cleanly after mobileUndoToastDuration.
	tester.Advance(mobileUndoToastDuration)
	if root.undoToast != nil {
		t.Fatal("expected archive undo toast to expire after duration")
	}
}

func TestSessionListThresholdPreservesReadingPosition(t *testing.T) {
	root, dev := newSessionListTestApp(t, sessionVirtualThreshold+1)
	sessions := dev.model.Snapshot.Sessions
	dev.model.Snapshot.Sessions = sessions[:sessionVirtualThreshold]
	tt := ui.NewTester(root.homeView, 390, 800)
	defer tt.Close()
	tt.Advance(time.Second)
	first, _ := tt.Find("会话 1")
	second, _ := tt.Find("会话 2")
	tt.Scroll(ui.Point{X: 195, Y: 300}, 0, 256*(second.Y-first.Y))
	tt.Advance(time.Second)
	before, ok := tt.Find("会话 260")
	if !ok || before.Y < 0 || before.Y > 800 {
		t.Fatal("fixture did not scroll to the middle", before)
	}
	dev.model.Snapshot.Sessions = sessions
	root.Sync()
	tt.Advance(time.Second)
	if after, ok := tt.Find("会话 260"); !ok || math.Abs(float64(before.Y-after.Y)) > 1 {
		t.Fatalf("crossing the threshold moved the visible row: %v -> %v", before, after)
	}
	tt.Scroll(ui.Point{X: 195, Y: 300}, 0, -30000)
	tt.Advance(time.Second)
	if _, ok := tt.Find("会话 1"); !ok {
		t.Fatal("missing first session after returning to the top")
	}
	if _, mounted := tt.Find("会话 260"); mounted {
		t.Fatal("offscreen session still mounted after returning to the top")
	}
}

func TestLongSessionListReordersWithoutScrolling(t *testing.T) {
	root, dev := newSessionListTestApp(t, 2000)
	tt := ui.NewTester(root.homeView, 390, 800)
	defer tt.Close()
	tt.Advance(time.Second)
	first, _ := tt.Find("会话 1")
	before, _ := tt.Find("会话 4")
	dev.model.Snapshot.Sessions[3].Status = domain.ExecutionRunning
	root.Sync()
	tt.Frame()
	tt.Advance(64 * time.Millisecond)
	mid, ok := tt.Find("会话 4")
	if !ok || mid.Y >= before.Y || mid.Y <= first.Y {
		t.Fatalf("row did not glide to the running group: %v -> %v", before, mid)
	}
	tt.Advance(time.Second)
	if after, ok := tt.Find("会话 4"); !ok || math.Abs(float64(after.Y-first.Y)) > 1 {
		t.Fatalf("list scrolled with the old first session: %v -> %v", first, after)
	}
}

func TestLongSessionListScrollPaintsVisibleRows(t *testing.T) {
	root, _ := newSessionListTestApp(t, 2000)
	tt := ui.NewTester(root.homeView, 390, 800)
	defer tt.Close()
	tt.Advance(time.Second)
	before := tt.Stats()
	tt.Scroll(ui.Point{X: 195, Y: 300}, 0, 112)
	if _, ok := tt.Find("会话 5"); !ok {
		t.Fatal("lost visible session after scroll")
	}
	if painted := tt.Stats().Painted - before.Painted; painted > 1500 {
		t.Fatalf("scroll painted %d nodes for a single viewport", painted)
	}
}

func BenchmarkSessionListScroll(b *testing.B) {
	for _, count := range []int{100, 500} {
		b.Run(fmt.Sprint(count), func(b *testing.B) {
			root, _ := newSessionListTestApp(b, count)
			tt := ui.NewTester(root.homeView, 390, 800)
			b.Cleanup(tt.Close)
			tt.Advance(time.Second)
			point := ui.Point{X: 195, Y: 300}
			tt.Scroll(point, 0, 112)
			before := tt.Stats()
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				dy := float32(28.25)
				if i/80%2 == 1 {
					dy = -dy
				}
				tt.Scroll(point, 0, dy)
			}
			b.StopTimer()
			after := tt.Stats()
			b.ReportMetric(float64(after.Made-before.Made)/float64(b.N), "nodes/op")
			b.ReportMetric(float64(after.Painted-before.Painted)/float64(b.N), "painted/op")
		})
	}
}

func TestSessionListScrollDuringRefresh(t *testing.T) {
	root, _ := newSessionListTestApp(t, 100)
	tt := ui.NewTester(root.homeView, 390, 600)
	t.Cleanup(tt.Close)
	tt.Advance(time.Second)
	point := ui.Point{X: 195, Y: 320}
	tt.Scroll(point, 0, 200)
	before, ok := tt.Find("会话 9")
	if !ok {
		t.Fatal("missing session before scroll")
	}
	root.bump(root.signals().sessionsRev)
	tt.Frame()
	tt.Scroll(point, 0, 48)
	after, ok := tt.Find("会话 9")
	if !ok || math.Abs(float64(after.Y-before.Y+48)) > 1 {
		t.Fatalf("refresh interfered with scroll: before=%+v after=%+v", before, after)
	}
}

func TestSessionListStickyHeaderCoversScrollingText(t *testing.T) {
	for _, count := range []int{100, 2000} {
		root, dev := newSessionListTestApp(t, count)
		for i := range dev.model.Snapshot.Sessions {
			dev.model.Snapshot.Sessions[i].Status = domain.ExecutionRunning
		}
		tt := ui.NewTester(root.homeView, 390, 500)
		t.Cleanup(tt.Close)
		tt.Advance(time.Second)
		search, ok := tt.Find("搜索会话")
		row, found := tt.Find("会话 4")
		if !ok || !found {
			t.Fatal("missing toolbar or session row")
		}
		// Move the title across the seam between the toolbar and pinned header.
		top := search.Y + search.H
		wantGap := float32(2)
		if isTablet() {
			wantGap = 6
		}
		if header, ok := tt.Find("进行中"); !ok || header.Y != top+wantGap {
			t.Fatalf("%d sessions: header=%v, toolbar bottom=%g, want gap=%g", count, header, top, wantGap)
		}
		before := tt.Image()
		tt.Scroll(ui.Point{X: 195, Y: 250}, 0, row.Y+16-top)
		after := tt.Image()
		for y := int(top); y < int(top)+10; y++ {
			for x := 20; x < 370; x++ {
				if before.RGBAAt(x, y) != after.RGBAAt(x, y) {
					t.Fatalf("%d sessions: content leaked above header at (%d,%d)", count, x, y)
				}
			}
		}
	}
}

func TestSessionListMenuFollowsScrollAndFold(t *testing.T) {
	for _, count := range []int{100, 2000} {
		t.Run(fmt.Sprint(count), func(t *testing.T) { checkSessionMenu(t, count) })
	}
}

func checkSessionMenu(t *testing.T, count int) {
	root, _ := newSessionListTestApp(t, count)
	var layout sessionListLayout
	var menu contextMenuFrame
	tt := ui.NewTester(func() {
		layout.zoom = 1
		groups, _ := root.sessionListRows(root.browseCatalogs(), ui.Current().Now(), true)
		group := groups[0]
		group.key, group.title = "test", "工作区"
		root.sessionScroll(&layout, count > sessionVirtualThreshold, func() []mobileSessionGroup { return []mobileSessionGroup{group} }).
			Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(0, 16)).DrawOver(func(_ *ui.Painter, r ui.Rect) { menu = layout.visibleMenu(r) })
	}, 390, 500)
	t.Cleanup(tt.Close)
	tt.Advance(time.Second)
	for _, delta := range []float32{0, 240, 48, 1234.5, -500, -5000} {
		tt.Scroll(ui.Point{X: 195, Y: 250}, 0, delta)
		if header, ok := tt.Find("工作区"); !ok || math.Abs(float64(header.Y)) > 0.5 || header.H != 48 {
			t.Fatalf("sticky header lost at delta %g: %v", delta, header)
		}
		if len(menu.rows) == 0 || len(menu.rows) > 13 {
			t.Fatalf("got %d rows at delta %g", len(menu.rows), delta)
		}
		for _, row := range menu.rows {
			target := menu.targets[row.Key]
			box, ok := tt.Find(target.session.Title)
			if !ok || math.Abs(float64(row.Rect[1]-box.Y)) > 1 || !row.Preview || row.Node == "" || len(row.Commands) == 0 {
				t.Fatalf("wrong menu for %s: got %v want %v", row.Key, row.Rect, box)
			}
		}
	}
	if err := tt.Click("工作区"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if len(menu.rows) != 0 {
		t.Fatal("folded rows kept menu targets", len(menu.rows))
	}
	if err := tt.Click("工作区"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if len(menu.rows) == 0 {
		t.Fatal("reopened rows lost menu targets")
	}
}

func TestSessionListDirectSendAndRejection(t *testing.T) {
	root, dev := newSessionListTestApp(t, 2)
	m := dev.model
	m.WorkspaceID, m.SessionID = "ws-1", "s-2"
	m.Readiness = domain.Readiness{State: "ready", Permissions: []string{"default"}, Models: []domain.Model{{ID: "default", Default: true}}}
	m.Drafts[m.DraftKey()] = "hello"
	before := root.hashMobileSessions()
	in, err := m.BeginSubmission()
	if err != nil {
		t.Fatal(err)
	}
	groups, _ := root.sessionListRows(root.browseCatalogs(), time.Now(), false)
	running := groups[2].rows
	if root.hashMobileSessions() == before || len(running) != 1 || running[0].session.ID != m.SessionID {
		t.Fatal("send did not move the selected session into the running group")
	}
	item, target := root.sessionListItem(running[0])
	if !item.marker.active || item.trailing.since.IsZero() || target.session.Status != domain.ExecutionIdle {
		t.Fatal("expected a running indicator and timer with unchanged session actions")
	}
	m.Reject(in, "failed")
	groups, _ = root.sessionListRows(root.browseCatalogs(), time.Now(), false)
	if len(groups[2].rows) != 0 || root.hashMobileSessions() != before {
		t.Fatal("rejection did not restore the previous list state")
	}
}
