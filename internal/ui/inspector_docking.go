package ui

import (
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"slices"
	"time"
)

type inspectorTabDrag struct{ session, kind string }

const (
	inspectorTabSize  = 28
	inspectorTabPitch = 30
)

func otherInspectorView(kind string) string {
	if kind == "tasks" {
		return "changes"
	}
	return "tasks"
}

func inspectorTabInsertIndex(rel float32, count int, sameGroup bool) int {
	if count <= 0 {
		return 0
	}
	if sameGroup {
		if rel < 0 {
			return 0
		}
		return min(int(rel/inspectorTabPitch), count-1)
	}
	if rel < inspectorTabSize/2 {
		return 0
	}
	return min(1+int((rel-inspectorTabSize/2)/inspectorTabPitch), count)
}

func inspectorTabReorder(views []string, kind string, index int) []string {
	out := make([]string, 0, len(views))
	for _, k := range views {
		if k != kind {
			out = append(out, k)
		}
	}
	index = max(0, min(index, len(out)))
	return slices.Insert(out, index, kind)
}

func inspectorTabBefore(views []string, kind string, index int) string {
	remaining := make([]string, 0, len(views))
	for _, k := range views {
		if k != kind {
			remaining = append(remaining, k)
		}
	}
	if index >= 0 && index < len(remaining) {
		return remaining[index]
	}
	return ""
}

func (v *View) restoreInspectorTabFocus(button n.Element, kind string) {
	if v.inspectorFocus == (inspectorTabDrag{v.Model.SessionID, kind}) {
		button.Focus()
		v.inspectorFocus = inspectorTabDrag{}
	}
}

func (v *View) inspectorTabs(c *n.Context, t *n.Theme, kinds []string, kind string, centerY float32, drop **app.InspectorLayout, mergeSlot *bool) {
	selected := 0
	tabs := n.TabsBase(c.Key("inspector-tabs"), &selected, len(kinds))
	top := centerY - inspectorTabSize/2
	dragged, over := n.DragOver[inspectorTabDrag](tabs.List)
	dropped, released := n.Drop[inspectorTabDrag](tabs.List)
	displayKinds := kinds
	mergePreview := false
	dropSlot := -1
	if over && dragged.session == v.Model.SessionID {
		x, _, _ := tabs.List.PointerPosition()
		if slices.Contains(kinds, dragged.kind) {
			if len(kinds) > 1 {
				displayKinds = inspectorTabReorder(kinds, dragged.kind, inspectorTabInsertIndex(x, len(kinds), true))
			}
		} else if len(kinds) == 1 {
			mergePreview = true
			dropSlot = inspectorTabInsertIndex(x, len(kinds), false)
		}
	}
	if released && dropped.session == v.Model.SessionID {
		x, _, _ := tabs.List.PointerPosition()
		if slices.Contains(kinds, dropped.kind) {
			if len(kinds) > 1 {
				reordered := inspectorTabReorder(kinds, dropped.kind, inspectorTabInsertIndex(x, len(kinds), true))
				displayKinds = reordered
				if !slices.Equal(reordered, kinds) {
					next := app.InspectorLayout{Joined: true, First: reordered[0], Selected: kind}
					*drop = &next
				}
			}
		} else if len(kinds) == 1 {
			slot := inspectorTabInsertIndex(x, len(kinds), false)
			dropSlot = slot
			first := kind
			if slot == 0 {
				first = dropped.kind
			}
			next := app.InspectorLayout{Joined: true, First: first, Selected: dropped.kind}
			*drop = &next
		}
	}
	for i, k := range displayKinds {
		if k == kind {
			selected = i
		}
	}
	var dragGhost struct {
		active bool
		key    string
		icon   *n.SVG
		x, y   float32
	}
	tabs.List.Absolute().Left(12).Top(top).Width(float32(len(kinds)*inspectorTabPitch + inspectorTabSize)).Height(inspectorTabSize).Gap(2).Children(func() {
		for i, k := range displayKinds {
			if dropSlot == i {
				n.Column(c.Key("inspector-drop-slot")).Size(inspectorTabSize, inspectorTabSize).Radius(6).Background(t.Text.Alpha(.06)).Border(1, t.TextMuted.Alpha(.45)).IgnoreInput(true).PassThrough().Transition(fadeMotion(c, 100*time.Millisecond))
			}
			label, icon := "文件更改", changesIcon
			if k == "tasks" {
				label, icon = "Todo", tasksIcon
			} else if k == "files" {
				label, icon = "文件", filesTreeIcon
			}
			c.Key("inspector-tab:" + k)
			button := controlFeedback(c, tabs.Tab(i), 6).Size(inspectorTabSize, inspectorTabSize).AlignItems(n.Center).Justify(n.Center).Radius(6).Label(label).Tooltip(label + " · 拖动以调整分区").TextColor(t.TextMuted).Cursor(n.CursorDefault).Drag(inspectorTabDrag{v.Model.SessionID, k})
			v.restoreInspectorTabFocus(button, k)
			button.ContextMenu(func(menu *n.Menu) {
				if len(kinds) == 1 {
					first := v.Model.InspectorLayout.First
					if first == "" {
						first = "changes"
					}
					if menu.Item("合并到同一标签组").Chosen() {
						*drop = &app.InspectorLayout{Joined: true, First: first, Selected: k}
						v.inspectorFocus = inspectorTabDrag{v.Model.SessionID, k}
					}
					move, next := "移到上方", k
					if k == first {
						move, next = "移到下方", otherInspectorView(k)
					}
					if menu.Item(move).Chosen() {
						*drop = &app.InspectorLayout{First: next, Selected: k}
						v.inspectorFocus = inspectorTabDrag{v.Model.SessionID, k}
					}
				} else if menu.Item("拆分到下方").Chosen() {
					_, height := c.Size()
					v.Model.InspectorSplitHeight = min(max(height/2, 120), max(120, height-240))
					*drop = &app.InspectorLayout{First: otherInspectorView(k), Selected: k}
					v.inspectorFocus = inspectorTabDrag{v.Model.SessionID, k}
				}
			})
			button.Transition(n.ElementTransition{Position: true, Colors: true, Duration: motionAnimation(c, 160*time.Millisecond).Duration, Ease: n.EaseOut})
			if len(displayKinds) > 1 && selected == i {
				button.Background(t.SurfacePressed).TextColor(t.Text)
			}
			if button.Dragging() {
				button.Opacity(.22).Cursor(n.CursorGrabbing)
				px, py, _ := button.PointerPosition()
				bb := button.Bounds()
				dragGhost.active = true
				dragGhost.key = k
				dragGhost.icon = icon
				dragGhost.x = bb.X + px - inspectorTabSize/2
				dragGhost.y = bb.Y + py - inspectorTabSize/2
			}
			button.Children(func() { n.Icon(c, icon).Size(16, 16) })
		}
		if dropSlot == len(displayKinds) {
			n.Column(c.Key("inspector-drop-slot")).Size(inspectorTabSize, inspectorTabSize).Radius(6).Background(t.Text.Alpha(.06)).Border(1, t.TextMuted.Alpha(.45)).IgnoreInput(true).PassThrough().Transition(fadeMotion(c, 100*time.Millisecond))
		}
	})
	if dragGhost.active {
		scale := float32(1.04)
		if c.Preferences().ReduceMotion {
			scale = 1
		}
		n.Overlay(c.Key("inspector-tab-ghost:"+dragGhost.key), func() {
			n.Column(c.Key("ghost-chip")).Absolute().Left(dragGhost.x).Top(dragGhost.y).
				Size(inspectorTabSize, inspectorTabSize).AlignItems(n.Center).Justify(n.Center).
				Radius(6).Background(raised(t)).Border(1, t.Border).Shadow(0, 6, 16, 0, n.RGBA(0, 0, 0, .18)).
				Transform(n.Scaling(scale, scale)).IgnoreInput(true).PassThrough().Transition(fadeMotion(c, 100*time.Millisecond)).
				Children(func() { n.Icon(c, dragGhost.icon).Size(16, 16).TextColor(t.Text) })
		})
	}
	if len(displayKinds) > 1 && displayKinds[selected] != kind {
		v.Model.InspectorLayout.Selected = displayKinds[selected]
		c.AnimationFrame()
	}
	if mergeSlot != nil && *mergeSlot != mergePreview {
		*mergeSlot = mergePreview
		c.AnimationFrame()
	}
	if mergePreview {
		n.Column(c.Key("inspector-merge-preview")).Absolute().Left(10).Top(top-2).Width(62).Height(32).Radius(7).Background(t.Text.Alpha(.07)).Border(1, t.TextMuted.Alpha(.4)).PassThrough().Label("合并标签预览").Transition(n.ElementTransition{Colors: true, Duration: motionAnimation(c, 100*time.Millisecond).Duration, Enter: &n.Motion{Opacity: 0}, Exit: &n.Motion{Opacity: 0}})
	}
}
