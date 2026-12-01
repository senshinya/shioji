package main

import (
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"shioji/internal/domain"
	"shioji/internal/mobileclient"
)

func newSessionListTestApp(t *testing.T, count int) (*mobileApp, *mobileApp) {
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
	tester := ui.NewTester(func(c *ui.Context) {
		root.homeView(c)
	}, 390, 500)
	tester.Advance(time.Second)

	initial, ok := tester.Find("会话 5")
	if !ok {
		t.Fatal("missing initial session row before scrolling")
	}

	// Scroll down so resetting the scroll node ID would visibly snap back to top.
	tester.Scroll(195, 250, 0, 120)
	tester.Advance(time.Second)

	before, ok := tester.Find("会话 5")
	if !ok {
		t.Fatal("missing visible session row before status change")
	}
	if before.Y >= initial.Y-20 {
		t.Fatalf("expected scroll to move session row upward: initial.Y=%g before.Y=%g", initial.Y, before.Y)
	}

	root.sessionListNotice = "正在连接所属设备…"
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
	tester := ui.NewTester(func(c *ui.Context) {
		root.homeView(c)
	}, 390, 600)
	tester.Advance(time.Second)

	before, ok := tester.Find("会话 1")
	if !ok {
		t.Fatal("missing initial session row")
	}

	// Brief archive RPC (< 250ms) must not flash a busy banner.
	root.sessionArchiveRequest.busy = true
	tester.Frame()
	tester.Advance(100 * time.Millisecond)
	if _, ok := tester.Find("正在更新会话归档…"); ok {
		t.Fatal("brief archive request flashed busy status within grace period")
	}

	root.sessionArchiveRequest.busy = false
	tester.Frame()
	tester.Advance(300 * time.Millisecond)
	if _, ok := tester.Find("正在更新会话归档…"); ok {
		t.Fatal("stale busy status appeared after archive request finished")
	}

	// Slow archive RPC (>= 250ms) shows busy status in overlay without shifting rows.
	root.sessionArchiveRequest.busy = true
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
	tester.Frame()
	if _, ok := tester.Find("归档失败，请重试"); !ok {
		t.Fatal("expected archive error status immediately without grace delay")
	}
}

func TestSessionListArchiveRowExitAnimatesSmoothlyWhileBusyToggles(t *testing.T) {
	root, dev := newSessionListTestApp(t, 3)
	tester := ui.NewTester(func(c *ui.Context) {
		root.homeView(c)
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
