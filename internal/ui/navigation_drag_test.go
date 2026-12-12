package ui

import (
	"fmt"
	"reflect"
	"shioji/internal/app"
	"shioji/internal/domain"
	"testing"
	"time"

	n "github.com/egoist/mygo/ui"
)

func TestWorkspaceDragPreviewSettlesWhilePointerIsStationary(t *testing.T) {
	// Flat sidebar has no workspace tree rows; verify pinned session drag preview
	// remains stationary without oscillation when the pointer holds steady.
	m := navigationFixture()
	m.ObserveNavigation()
	m.SetSessionPinned(app.SessionLocation{DeviceID: "A", WorkspaceID: "w", SessionID: "s"}, true)
	m.SetSessionPinned(app.SessionLocation{DeviceID: "A", WorkspaceID: "w", SessionID: "other"}, true)
	v := New(m, nil, "")
	ui := n.NewTester(v.View, 1280, 800)
	ui.Advance(time.Second)
	before := m.Navigation.Clone()
	from, ok1 := ui.Find("Other session")
	to, ok2 := ui.Find("Layout")
	if !ok1 || !ok2 {
		t.Fatal("missing pinned sessions", ok1, ok2)
	}
	ui.Press(n.Point{X: from.X + 60, Y: from.Y + 14}, 0)
	ui.MoveTo(n.Point{X: to.X + 60, Y: to.Y + 4})
	ui.Advance(300 * time.Millisecond)
	if v.navigationDrag == nil || v.navigationDrag.phase != navigationMoving {
		t.Fatal("drag did not stay active")
	}
	settled := v.navigationDrag.preview.Clone()
	for frame := 0; frame < 60; frame++ {
		ui.Advance(16 * time.Millisecond)
		if !reflect.DeepEqual(settled, v.navigationDrag.preview) {
			t.Fatalf("stationary pointer changed preview at frame %d", frame)
		}
	}
	if !reflect.DeepEqual(before, m.Navigation) {
		t.Fatal("preview was persisted while held")
	}
	ui.Release(n.Point{X: to.X + 60, Y: to.Y + 4})
	ui.Advance(300 * time.Millisecond)
	if !reflect.DeepEqual(settled, m.Navigation) {
		t.Fatal("drop did not commit the settled preview", settled, m.Navigation)
	}
}

func TestNavigationDragUsesVisibleInsertionAfterLongListScroll(t *testing.T) {
	m := navigationFixture()
	for i := 0; i < 500; i++ {
		id := fmt.Sprint("history-", i)
		m.Snapshot.Sessions = append(m.Snapshot.Sessions, domain.Session{ID: id, WorkspaceID: "w", Title: fmt.Sprint("History ", i), Status: "completed"})
		m.Navigation.Pinned = append(m.Navigation.Pinned, app.SessionLocation{DeviceID: "A", WorkspaceID: "w", SessionID: id})
	}
	v := New(m, nil, "")
	ui := n.NewTester(v.View, 1280, 800)
	ui.Advance(time.Second)
	list, _ := ui.Find("工作区与会话")
	ui.Scroll(n.Point{X: list.X + 70, Y: list.Y + list.H/2}, 0, 100000)
	ui.Advance(100 * time.Millisecond)
	if _, ok := ui.Find("Remote running"); !ok {
		t.Fatal("did not scroll to list end")
	}
	from, ok := ui.Find("History 499")
	if !ok {
		t.Fatal("last pinned row not rendered")
	}
	to, ok := ui.Find("History 498")
	if !ok {
		t.Fatal("target pinned row not rendered")
	}
	ui.Press(n.Point{X: from.X + 60, Y: from.Y + 14}, 0)
	ui.MoveTo(n.Point{X: to.X + 60, Y: to.Y + 2})
	ui.Advance(80 * time.Millisecond)
	ui.Release(n.Point{X: to.X + 60, Y: to.Y + 2})
	ui.Advance(300 * time.Millisecond)
	got := m.NavigationPins()
	tail := got[len(got)-2:]
	if tail[0].ID != "history-499" || tail[1].ID != "history-498" {
		t.Fatal("virtual scroll moved before the wrong row", tail[0].ID, tail[1].ID)
	}
}

func TestNavigationDragMakesRoomAndOnlyDropCommits(t *testing.T) {
	m := navigationFixture()
	m.ObserveNavigation()
	m.SetSessionPinned(app.SessionLocation{DeviceID: "A", WorkspaceID: "w", SessionID: "s"}, true)
	m.SetSessionPinned(app.SessionLocation{DeviceID: "A", WorkspaceID: "w", SessionID: "other"}, true)
	v := New(m, nil, "")
	ui := n.NewTester(v.View, 1280, 800)
	ui.Advance(time.Second)
	before := m.Navigation.Clone()
	first, _ := ui.Find("Layout")
	last, _ := ui.Find("Other session")
	ui.Press(n.Point{X: last.X + 60, Y: last.Y + last.H/2}, 0)
	ui.MoveTo(n.Point{X: first.X + 60, Y: first.Y + 2})
	ui.Advance(65 * time.Millisecond)
	if !reflect.DeepEqual(before, m.Navigation) {
		t.Fatal("preview was persisted before release")
	}
	mid, _ := ui.Find("Layout")
	if mid.Y <= first.Y+.5 {
		t.Fatal("sibling did not make room", first, mid)
	}
	ui.Release(n.Point{X: first.X + 60, Y: first.Y + 2})
	ui.Advance(300 * time.Millisecond)
	if got := m.NavigationPins(); got[0].ID != "other" {
		t.Fatal("drop did not apply order", got)
	}
	if m.SessionID != "s" || m.Drafts["session:s"] != "ordinary draft" {
		t.Fatal("drag navigated or changed draft")
	}
}
func TestNavigationDragPinsGloballyAndUnpinsOnlyIntoOwningWorkspace(t *testing.T) {
	m := navigationFixture()
	m.ObserveNavigation()
	m.SetSessionPinned(app.SessionLocation{DeviceID: "A", WorkspaceID: "w", SessionID: "s"}, true)
	v := New(m, nil, "")
	ui := n.NewTester(v.View, 1280, 800)
	ui.Advance(time.Second)
	remote, _ := ui.Find("Remote running")
	heading, _ := ui.Find("置顶")
	ui.Press(n.Point{X: remote.X + 60, Y: remote.Y + remote.H/2}, 0)
	ui.MoveTo(n.Point{X: heading.X + 60, Y: heading.Y + 3})
	ui.Advance(220 * time.Millisecond)
	if len(m.Navigation.Pinned) != 1 {
		t.Fatal("pin preview changed model")
	}
	ui.Release(n.Point{X: heading.X + 60, Y: heading.Y + 3})
	ui.Advance(300 * time.Millisecond)
	if len(m.Navigation.Pinned) != 2 || m.Navigation.Pinned[0].DeviceID != "B" {
		t.Fatal("cross-device pin drop failed", m.Navigation.Pinned)
	}
	if err := ui.RightClick("Remote running"); err != nil {
		t.Fatal(err)
	}
	if err := ui.Click("取消置顶"); err != nil {
		t.Fatal(err)
	}
	ui.Advance(300 * time.Millisecond)
	if len(m.Navigation.Pinned) != 1 || len(m.NavigationSessions(m.Snapshot.Workspaces[1])) != 1 {
		t.Fatal("unpin did not restore owner", m.Navigation)
	}
	if m.Snapshot.Sessions[2].WorkspaceID != "remote" {
		t.Fatal("drag changed execution ownership")
	}
}
func TestNavigationDragCancelsOutsideEscapeForeignAndCatalogChange(t *testing.T) {
	for _, kind := range []string{"escape", "outside", "foreign", "catalog"} {
		t.Run(kind, func(t *testing.T) {
			m := navigationFixture()
			v := New(m, nil, "")
			ui := n.NewTester(v.View, 1280, 800)
			ui.Advance(time.Second)
			before := m.Navigation.Clone()
			row, _ := ui.Find("Other session")
			target, _ := ui.Find("工作区")
			ui.Press(n.Point{X: row.X + 60, Y: row.Y + 14}, 0)
			ui.MoveTo(n.Point{X: target.X + 40, Y: target.Y + 4})
			ui.Advance(50 * time.Millisecond)
			x, y := target.X+40, target.Y+4
			switch kind {
			case "escape":
				ui.Key(0, n.KeyEscape)
			case "outside":
				x, y = 900, 600
				ui.MoveTo(n.Point{X: x, Y: y})
			case "foreign":
				r, _ := ui.Find("Remote workspace")
				x, y = r.X+50, r.Y+7
				ui.MoveTo(n.Point{X: x, Y: y})
			case "catalog":
				m.Snapshot.Workspaces[0].DeviceID = "replacement"
				v.Sync()
				ui.Frame()
			}
			ui.Release(n.Point{X: x, Y: y})
			ui.Advance(300 * time.Millisecond)
			if kind == "catalog" {
				if len(m.Navigation.Pinned) != 0 {
					t.Fatal("stale identity became pinned")
				}
			} else if !reflect.DeepEqual(before, m.Navigation) {
				t.Fatal("canceled drag saved preview", kind, m.Navigation)
			}
		})
	}
}
func TestEmptyGlobalPinDropAndWorkspaceDragPreservePinOrder(t *testing.T) {
	m := navigationFixture()
	v := New(m, nil, "")
	ui := n.NewTester(v.View, 1280, 800)
	ui.Advance(time.Second)
	if ui.HasText("置顶") {
		t.Fatal("empty section consumes space")
	}
	row, _ := ui.Find("Remote running")
	target, _ := ui.Find("筛选范围：全部设备")
	ui.Press(n.Point{X: row.X + 60, Y: row.Y + 14}, 0)
	ui.MoveTo(n.Point{X: target.X + 40, Y: target.Y + 5})
	ui.Advance(70 * time.Millisecond)
	ui.Release(n.Point{X: target.X + 40, Y: target.Y + 5})
	ui.Advance(300 * time.Millisecond)
	if len(m.Navigation.Pinned) != 1 {
		t.Fatal("first global drop failed")
	}
	if m.SessionID != "s" {
		t.Fatal("pin drag opened another session")
	}
}

// New events may change status while held; that must not be mistaken for a new drag.
func TestNavigationDragAllowsActivityUpdateWithoutChangingAcceptedContext(t *testing.T) {
	m := navigationFixture()
	m.ObserveNavigation()
	m.SetSessionPinned(app.SessionLocation{DeviceID: "A", WorkspaceID: "w", SessionID: "s"}, true)
	m.SetSessionPinned(app.SessionLocation{DeviceID: "A", WorkspaceID: "w", SessionID: "other"}, true)
	v := New(m, nil, "")
	ui := n.NewTester(v.View, 1280, 800)
	ui.Advance(time.Second)
	first, _ := ui.Find("Layout")
	row, _ := ui.Find("Other session")
	ui.Press(n.Point{X: row.X + 60, Y: row.Y + 14}, 0)
	ui.MoveTo(n.Point{X: first.X + 60, Y: first.Y + 2})
	m.Snapshot.Sessions[0].Status = domain.ExecutionState("running")
	v.Sync()
	ui.Frame()
	ui.Release(n.Point{X: first.X + 60, Y: first.Y + 2})
	ui.Advance(300 * time.Millisecond)
	if got := m.NavigationPins(); got[0].ID != "other" || got[1].Status != "running" {
		t.Fatal("activity canceled order or reverted runtime", got)
	}
}

func TestNavigationDragReducedMotionSettlesWithoutResidualShift(t *testing.T) {
	m := navigationFixture()
	m.ObserveNavigation()
	m.SetSessionPinned(app.SessionLocation{DeviceID: "A", WorkspaceID: "w", SessionID: "s"}, true)
	m.SetSessionPinned(app.SessionLocation{DeviceID: "A", WorkspaceID: "w", SessionID: "other"}, true)
	m.Preferences.ReduceMotion = true
	v := New(m, nil, "")
	ui := n.NewTester(v.View, 1280, 800)
	ui.SetPreferences(n.Preferences{ReduceMotion: true})
	v.Sync()
	ui.Advance(time.Second)
	first, _ := ui.Find("Layout")
	source, _ := ui.Find("Other session")
	ui.Press(n.Point{X: source.X + 60, Y: source.Y + 14}, 0)
	ui.MoveTo(n.Point{X: first.X + 60, Y: first.Y + 2})
	ui.Advance(time.Millisecond)
	ui.Release(n.Point{X: first.X + 60, Y: first.Y + 2})
	ui.Frame()
	a, _ := ui.Find("Other session")
	b, _ := ui.Find("Layout")
	if a.Y >= b.Y || len(v.navigationGeometry.offsets) != 0 {
		t.Fatal("reduced motion left displaced rows", a, b)
	}
}
