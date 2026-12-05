package ui

import (
	"reflect"
	"shioji/internal/app"
	"time"

	n "github.com/egoist/mygo/ui"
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
type navigationDragState struct {
	source          navigationDragValue
	label           string
	phase           navigationDragPhase
	basis, preview  app.NavigationPreferences
	pressed, active bool
	target          navigationDrop
	action          string
	x, y            float32
}

func (v *View) navigationPreview() *app.Model {
	m := v.Model
	m.ObserveNavigation()
	if d := v.navigationDrag; d != nil {
		d.pressed, d.active = false, false
		if !reflect.DeepEqual(m.Navigation, d.basis) {
			d.phase = navigationCanceled
		}
		if d.phase == navigationMoving {
			copy := *m
			copy.Navigation = d.preview
			return &copy
		}
	}
	return m
}
func (v *View) navigationDragSource(c *n.Context, row n.Element, r navigationRow) bool {
	if r.session.Archived || r.workspace.Archived {
		return false
	}
	payload := navigationDragValue{r.kind, r.ref}
	row.Drag(payload).Cursor(n.CursorPointer)
	pressed, moving := row.Pressed(), row.Dragging()
	if v.navigationDrag == nil && (pressed || moving) {
		label := r.session.Title
		if r.kind == navigationWorkspace {
			label = r.workspace.Name
		}
		v.navigationDrag = &navigationDragState{source: payload, label: label, basis: v.Model.Navigation.Clone(), preview: v.Model.Navigation.Clone()}
	}
	if d := v.navigationDrag; d != nil && d.source == payload {
		d.pressed = d.pressed || pressed
		d.active = d.active || moving
		if moving && d.phase == navigationArmed {
			d.phase = navigationMoving
			c.AnimationFrame()
		}
	}
	if moving {
		row.Opacity(.22).Cursor(n.CursorGrabbing).Background(c.Theme().Text.Alpha(.04)).Border(1, c.Theme().Border).Radius(6)
	}
	return moving
}

// Use committed row boxes, not the virtual list's estimated content offset.
// Unmeasured offscreen rows may have different estimates after a long scroll.
func (v *View) navigationDropAt(rows []navigationRow, d *navigationDragState, y float32) navigationDrop {
	at := -1
	var box n.Rect
	for i, r := range rows {
		b := v.navigationGeometry.bounds[r.key()]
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
func (v *View) navigationListGestures(c *n.Context, list n.Element, rows []navigationRow) {
	dropped, released := n.Drop[navigationDragValue](list)
	x, y, over := list.PointerPosition()
	d := v.navigationDrag
	if d == nil {
		return
	}
	box := list.Bounds()
	d.x, d.y = box.X+x, box.Y+y
	if d.phase == navigationMoving {
		target := navigationDrop{}
		if over {
			target = v.navigationDropAt(rows, d, box.Y+y)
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
					c.AnimationFrame()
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
	if released && dropped == d.source {
		if d.phase == navigationMoving && d.target.valid {
			target, source := d.target, d.source
			v.navigationChange(func(m *app.Model) error { return target.apply(m, source) })
		}
		v.navigationDrag = nil
		c.AnimationFrame()
		return
	}
	if d.phase == navigationMoving && !d.active {
		d.phase = navigationCanceled
		c.AnimationFrame()
	}
	if !d.pressed && !d.active {
		v.navigationDrag = nil
		c.AnimationFrame()
		return
	}
	if d.phase != navigationMoving {
		return
	}
	if d.source.kind == navigationSession && len(v.Model.NavigationPins()) == 0 && v.navigationScroll.Y < .5 {
		hasPreviewPin := false
		for _, r := range rows {
			hasPreviewPin = hasPreviewPin || r.kind == navigationSession && r.pinned
		}
		if !hasPreviewPin {
			n.Overlay(c, func() {
				n.Row(c.Key("navigation-empty-pin-target")).Absolute().Left(box.X).Top(box.Y).Width(box.W).Height(28).PaddingX(8).Gap(6).AlignItems(n.Baseline).Radius(6).Background(c.Theme().Surface).Border(1, c.Theme().Border).PassThrough().Label("拖到这里置顶").Transition(fadeMotion(c, 120*time.Millisecond)).Children(func() {
					inlineIconText(c, navigationPinIcon, "拖到这里置顶", n.Font{Family: c.Theme().Font, Size: 11}, 12, 6, c.Theme().TextMuted)
				})
			})
		}
	}
	if d.label != "" {
		t := c.Theme()
		ghostLabel := d.label
		ghostW := min(max(box.W-8, 120), 224)
		_, height := c.Size()
		ghostX := max(8, min(d.x-ghostW/2, v.viewportWidth-ghostW-8))
		ghostY := max(8, min(d.y-15, height-38))
		scale := float32(1.02)
		if c.Preferences().ReduceMotion {
			scale = 1
		}
		n.Overlay(c.Key("navigation-drag-ghost"), func() {
			ghost := n.Row(c.Key("navigation-drag-ghost-chip")).Absolute().Left(ghostX).Top(ghostY).Width(ghostW).Height(30).Padding(0, 10).Gap(6).AlignItems(n.Center).
				Radius(7).Background(raised(t)).Border(1, t.Border).Shadow(0, 8, 22, 0, n.RGBA(0, 0, 0, .18)).
				Transform(n.Scaling(scale, scale)).IgnoreInput(true).PassThrough().Transition(fadeMotion(c, 100*time.Millisecond))
			ghost.Children(func() {
				if d.source.kind == navigationWorkspace {
					n.Icon(c, workspaceIcon).Size(14, 14).TextColor(t.TextMuted).Shrink(0)
				}
				n.Text(c, ghostLabel).FontSize(12).FontWeight(500).FixedLineHeight(18).TextColor(t.Text).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
			})
		})
	}
	if d.action != "" {
		label := d.action
		_, height := c.Size()
		n.Overlay(c, func() {
			n.Column(c.Key("navigation-drag-action")).Absolute().Left(min(d.x+12, v.viewportWidth-140)).Top(min(d.y+20, height-32)).Padding(3, 7).Radius(5).Background(c.Theme().Surface).Border(1, c.Theme().Border).IgnoreInput(true).PassThrough().Transition(fadeMotion(c, 120*time.Millisecond)).Children(func() { n.Text(c, label).FontSize(11).FixedLineHeight(18).TextColor(c.Theme().TextMuted) })
		})
	}
}
