package ui

import (
	"reflect"
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
)

type navigationDragPhase uint8

const (
	navigationArmed navigationDragPhase = iota
	navigationMoving
	navigationCanceled
)

type navigationDragValue struct {
	kind navigationRowKind
	ref  app.SessionLocation
}

type navigationDrop struct {
	valid, pinned, restore bool
	before                 app.SessionLocation
}

type navigationDragOverlaySnap struct {
	moving      bool
	label       string
	action      string
	kind        navigationRowKind
	x, y        float32
	listBox     n.Rect
	showPinDrop bool
}

type navigationDragState struct {
	source          navigationDragValue
	label           string
	phase           navigationDragPhase
	basis, preview  app.NavigationPreferences
	pressed, active bool
	target          navigationDrop
	action          string
	x, y            float32
	overlay         *n.Signal[navigationDragOverlaySnap]
}

func (v *View) navigationPreview() *app.Model {
	m := v.Model
	m.ObserveNavigation()
	if d := v.navigationDrag; d != nil {
		if !reflect.DeepEqual(m.Navigation, d.basis) {
			d.phase = navigationCanceled
		}
		if d.phase == navigationMoving {
			cp := *m
			cp.Navigation = d.preview
			return &cp
		}
	}
	return m
}

func (v *View) publishNavigationDragOverlay(listBox n.Rect, rows []navigationRow) {
	d := v.navigationDrag
	if d == nil || d.overlay == nil {
		return
	}
	showPinDrop := false
	if d.phase == navigationMoving && d.source.kind == navigationSession && len(v.Model.NavigationPins()) == 0 {
		scrollY := float32(0)
		if v.navigationScroll != nil {
			scrollY = v.navigationScroll.Y()
		}
		if scrollY < .5 {
			hasPreviewPin := false
			for _, r := range rows {
				if r.kind == navigationSession && r.pinned {
					hasPreviewPin = true
					break
				}
			}
			showPinDrop = !hasPreviewPin
		}
	}
	d.overlay.Set(navigationDragOverlaySnap{
		moving:      d.phase == navigationMoving,
		label:       d.label,
		action:      d.action,
		kind:        d.source.kind,
		x:           d.x,
		y:           d.y,
		listBox:     listBox,
		showPinDrop: showPinDrop,
	})
}

func (v *View) navigationDragSource(row n.Element, r navigationRow) {
	if r.session.Archived || r.workspace.Archived {
		return
	}
	payload := navigationDragValue{r.kind, r.ref}
	dragging := n.NewSignal(false)

	row.Drag(payload).Style(
		s.Cursor(func() s.CursorShape {
			if dragging.Get() {
				return s.CursorGrabbing
			}
			return s.CursorPointer
		}),
		n.LiveOpacity(func() float32 {
			if dragging.Get() {
				return .22
			}
			return 1
		}),
		s.Dynamic(func() s.Attr {
			if !dragging.Get() {
				return s.Of()
			}
			return s.Of(s.Background(s.Palette.Text.Alpha(.04)), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Radius(6))
		}),
	)

	ensureDrag := func() *navigationDragState {
		if v.navigationDrag == nil {
			label := r.session.Title
			if r.kind == navigationWorkspace {
				label = r.workspace.Name
			}
			v.navigationDrag = &navigationDragState{
				source:  payload,
				label:   label,
				basis:   v.Model.Navigation.Clone(),
				preview: v.Model.Navigation.Clone(),
				overlay: v.navigationDragOverlaySig(),
			}
		}
		return v.navigationDrag
	}

	row.OnPress(func(down bool) {
		if down {
			d := ensureDrag()
			if d.source == payload {
				d.pressed = true
			}
			return
		}
		if d := v.navigationDrag; d != nil && d.source == payload {
			d.pressed = false
			if !d.active {
				v.clearNavigationDrag()
			}
		}
	})

	row.OnDragging(func(moving bool) {
		dragging.Set(moving)
		if moving {
			d := ensureDrag()
			if d.source == payload {
				d.active = true
				if d.phase == navigationArmed {
					d.phase = navigationMoving
					v.bump(v.signals().sidebarRev)
				}
			}
			return
		}
		if d := v.navigationDrag; d != nil && d.source == payload {
			d.active = false
			// MyGo runs source.OnDragging(false) inside dragger.end() right before
			// target.OnDrop(). Defer cleanup via v.post so OnDrop still sees the
			// active drag state, while Escape/outside cancels clean up next tick.
			ended := d
			v.post(func() {
				if v.navigationDrag == ended && !ended.active {
					ended.phase = navigationCanceled
					v.clearNavigationDrag()
				}
			})
		}
	})
}

func (v *View) navigationDragOverlaySig() *n.Signal[navigationDragOverlaySnap] {
	if v.navigationDrag != nil && v.navigationDrag.overlay != nil {
		return v.navigationDrag.overlay
	}
	return n.NewSignal(navigationDragOverlaySnap{})
}

func (v *View) clearNavigationDrag() {
	if v.navigationDrag != nil {
		if v.navigationDrag.overlay != nil {
			v.navigationDrag.overlay.Set(navigationDragOverlaySnap{})
		}
		v.navigationDrag = nil
		v.bump(v.signals().sidebarRev)
	}
}

// Use committed row boxes, not the virtual list's estimated content offset.
// Unmeasured offscreen rows may have different estimates after a long scroll.
func (v *View) navigationDropAt(rows []navigationRow, d *navigationDragState, y float32) navigationDrop {
	at := -1
	var box n.Rect
	startIdx, endIdx := 0, len(rows)
	if v.navList != nil {
		first, last := v.navList.Visible()
		if first >= 0 && last > first && last <= len(rows) {
			startIdx, endIdx = first, last
		}
	}
	for i := startIdx; i < endIdx; i++ {
		r := rows[i]
		b := v.navigationGeometry.mounted[r.key()].Bounds()
		if b.H > 0 && y >= b.Y && y < b.Y+navigationRowHeight(r) {
			at, box = i, b
			break
		}
	}
	if at < 0 {
		return navigationDrop{}
	}
	r := rows[at]
	if d.source.kind == navigationWorkspace {
		if r.kind != navigationWorkspace && (r.kind != navigationSession || r.pinned) {
			return navigationDrop{}
		}
		owner := app.SessionLocation{DeviceID: r.workspace.DeviceID, WorkspaceID: r.workspace.ID}
		if owner == d.source.ref && d.target.valid {
			return d.target
		}
		before := owner
		if r.kind == navigationSession || y > box.Y+15 {
			before = app.SessionLocation{}
			for _, next := range rows[at+1:] {
				// The preview already contains the moving group. Inserting
				// before itself would restore the basis order on the next
				// frame and repeatedly reverse the make-room animation.
				if next.kind == navigationWorkspace && next.ref != d.source.ref {
					before = next.ref
					break
				}
			}
		}
		return navigationDrop{valid: true, before: before}
	}
	if r.kind == navigationSession && r.ref == d.source.ref && d.target.valid {
		return d.target
	}
	pinned := r.kind == navigationPinnedHeading || r.kind == navigationSession && r.pinned
	if r.kind == navigationWorkspaceHeading {
		if len(v.Model.NavigationPins()) > 0 || y >= box.Y+28 {
			return navigationDrop{}
		}
		pinned = true
	}
	if !pinned {
		if !v.Model.SessionPinned(d.source.ref) {
			return navigationDrop{}
		}
		if v.navigationGrouping() == app.NavigationGroupWorkspace {
			if (r.kind == navigationWorkspace || r.kind == navigationSession && !r.pinned) &&
				r.workspace.DeviceID == d.source.ref.DeviceID && r.workspace.ID == d.source.ref.WorkspaceID {
				return navigationDrop{valid: true, restore: true}
			}
			return navigationDrop{}
		}
		if r.kind == navigationGroup || r.kind == navigationEmpty || r.kind == navigationSession && !r.pinned {
			return navigationDrop{valid: true, restore: true}
		}
		return navigationDrop{}
	}
	before := app.SessionLocation{}
	start := at
	if r.kind != navigationSession || y >= box.Y+navigationRowHeight(r)/2 {
		start++
	}
	for _, next := range rows[start:] {
		if next.kind == navigationWorkspaceHeading || next.kind == navigationWorkspace || next.kind == navigationGroup {
			break
		}
		if next.kind == navigationSession && next.pinned && next.ref != d.source.ref {
			before = next.ref
			break
		}
	}
	return navigationDrop{valid: true, pinned: true, before: before}
}

func (d navigationDrop) apply(m *app.Model, source navigationDragValue) error {
	if source.kind == navigationWorkspace {
		return m.MoveNavigationWorkspace(source.ref.DeviceID, source.ref.WorkspaceID, d.before.DeviceID, d.before.WorkspaceID)
	}
	if d.restore {
		return m.SetSessionPinned(source.ref, false)
	}
	return m.MoveNavigationSession(source.ref, d.before, d.pinned)
}

func (v *View) navigationListGestures(list n.Element, rowsFn func() []navigationRow) {
	c := n.Current()
	overlaySig := n.NewSignal(navigationDragOverlaySnap{})
	size := c.Size()

	updateMove := func(payload navigationDragValue, at n.Point, over bool) {
		d := v.navigationDrag
		if d == nil || d.source != payload {
			return
		}
		d.overlay = overlaySig
		d.x, d.y = at.X, at.Y
		rows := v.navigationRows()
		box := list.Bounds()
		if d.phase == navigationMoving {
			target := navigationDrop{}
			if over {
				target = v.navigationDropAt(rows, d, at.Y)
			}
			d.target = target
			d.action = ""
			if !d.target.valid {
				if d.source.kind == navigationSession && !v.Model.SessionPinned(d.source.ref) {
					d.action = "拖到置顶区固定"
				} else if v.navigationGrouping() == app.NavigationGroupWorkspace {
					d.action = "保留在原工作区"
				}
			}
			if d.target.valid {
				candidate := *v.Model
				candidate.Navigation = d.basis.Clone()
				if err := d.target.apply(&candidate, d.source); err != nil {
					d.target.valid = false
					d.action = "排列已变化"
				} else {
					if !reflect.DeepEqual(candidate.Navigation, d.preview) {
						d.preview = candidate.Navigation
						v.bump(v.signals().sidebarRev)
					}
					if d.source.kind == navigationSession && d.target.pinned != v.Model.SessionPinned(d.source.ref) {
						if d.target.pinned {
							d.action = "置顶"
						} else {
							d.action = "取消置顶"
						}
					}
				}
			}
		}
		v.publishNavigationDragOverlay(box, rows)
	}

	list.OnDragOver(func(payload navigationDragValue, over bool) {
		d := v.navigationDrag
		if d == nil || d.source != payload {
			return
		}
		d.overlay = overlaySig
		if !over {
			updateMove(payload, n.Point{X: d.x, Y: d.y}, false)
		}
	})

	list.OnDragMove(func(payload navigationDragValue, at n.Point) {
		updateMove(payload, at, true)
	})

	list.OnDrop(func(payload navigationDragValue, at n.Point) {
		d := v.navigationDrag
		if d == nil || d.source != payload {
			return
		}
		updateMove(payload, at, true)
		if d.phase == navigationMoving && d.target.valid {
			target, source := d.target, d.source
			v.navigationChange(func(m *app.Model) error { return target.apply(m, source) })
		}
		overlaySig.Set(navigationDragOverlaySnap{})
		v.navigationDrag = nil
		v.bump(v.signals().sidebarRev)
		v.Sync()
	})

	list.OnDragMissed(func(_ n.Point) {
		overlaySig.Set(navigationDragOverlaySnap{})
		v.clearNavigationDrag()
	})

	// Empty pin drop target
	n.Show(func() bool {
		snap := overlaySig.Get()
		return snap.moving && snap.showPinDrop
	}, func() {
		n.Overlay(func() {
			n.Row().Key("navigation-empty-pin-target").Style(
				s.Position(s.Absolute),
				s.Left(func() s.Length { return s.Offset(overlaySig.Get().listBox.X) }),
				s.Top(func() s.Length { return s.Offset(overlaySig.Get().listBox.Y) }),
				s.Width(func() s.Length { return s.Px(overlaySig.Get().listBox.W) }),
				s.Height(28),
				s.Padding(0, 8, 0, 8),
				s.Gap(6),
				s.Align(s.Baseline),
				s.Radius(6),
				s.Background(s.Palette.Surface),
				s.BorderWidth(1),
				s.BorderColor(s.Palette.Border),
				fadeStyle(120*time.Millisecond),
			).PassThrough(true).Label("拖到这里置顶").Children(func() {
				inlineIconText(navigationPinIcon, "拖到这里置顶", n.Font{Family: n.Untrack(c.Theme).Font, Size: 11}, 12, 6, s.Palette.TextMuted)
			})
		})
	})

	// Floating drag ghost chip
	n.Show(func() bool {
		snap := overlaySig.Get()
		return snap.moving && snap.label != ""
	}, func() {
		n.Overlay(func() {
			scale := float32(1.02)
			if n.Untrack(c.Preferences).ReduceMotion {
				scale = 1
			}
			ghostW := func() float32 {
				return min(max(overlaySig.Get().listBox.W-8, 120), 224)
			}
			ghost := n.Row().Key("navigation-drag-ghost-chip").Style(
				s.Position(s.Absolute),
				s.Left(func() s.Length {
					snap := overlaySig.Get()
					w := ghostW()
					return s.Offset(max(8, min(snap.x-w/2, size.Get().Width-w-8)))
				}),
				s.Top(func() s.Length {
					snap := overlaySig.Get()
					return s.Offset(max(8, min(snap.y-15, size.Get().Height-38)))
				}),
				s.Width(func() s.Length { return s.Px(ghostW()) }),
				s.Height(30),
				s.Padding(0, 10),
				s.Gap(6),
				s.Align(s.Center),
				s.Radius(7),
				s.Background(colorRaised),
				s.BorderWidth(1),
				s.BorderColor(s.Palette.Border),
				s.Shadow(s.BoxShadow{X: 0, Y: 8, Blur: 22, Spread: 0, Color: s.RGBA(0, 0, 0, .18)}),
				s.Scale(scale),
				fadeStyle(100*time.Millisecond),
			).IgnoreInput(true).PassThrough(true)
			ghost.Children(func() {
				n.Show(func() bool { return overlaySig.Get().kind == navigationWorkspace }, func() {
					n.Icon(workspaceIcon).Style(s.Width(14), s.Height(14), s.TextColor(s.Palette.TextMuted), s.NoShrink(true))
				})
				n.Text(func() string { return overlaySig.Get().label }).Style(
					s.FontSize(12),
					s.FontWeight(500),
					s.FixedLineHeight(18),
					s.TextColor(s.Palette.Text),
					s.SingleLine(true),
					s.Ellipsis("…"),
					s.Grow(1),
					s.MinWidth(0),
				)
			})
		})
	})

	// Floating drag action caption
	n.Show(func() bool {
		snap := overlaySig.Get()
		return snap.moving && snap.action != ""
	}, func() {
		n.Overlay(func() {
			n.Column().Key("navigation-drag-action").Style(
				s.Position(s.Absolute),
				s.Left(func() s.Length { return s.Offset(min(overlaySig.Get().x+12, size.Get().Width-140)) }),
				s.Top(func() s.Length { return s.Offset(min(overlaySig.Get().y+20, size.Get().Height-32)) }),
				s.Padding(3, 7),
				s.Radius(5),
				s.Background(s.Palette.Surface),
				s.BorderWidth(1),
				s.BorderColor(s.Palette.Border),
				fadeStyle(120*time.Millisecond),
			).IgnoreInput(true).PassThrough(true).Children(func() {
				n.Text(func() string { return overlaySig.Get().action }).Style(s.FontSize(11), s.FixedLineHeight(18), s.TextColor(s.Palette.TextMuted))
			})
		})
	})
}
