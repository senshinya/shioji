package ui

import (
	s "github.com/egoist/mygo/style"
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
		button.AutoFocus()
		v.inspectorFocus = inspectorTabDrag{}
	}
}

type inspectorTabDragState struct {
	over bool
	kind string
	x, y float32
}

func (v *View) inspectorTabs(t *n.Theme, kinds []string, kind string, centerY float32, onDrop func(app.InspectorLayout), mergeSlot *n.Signal[bool]) {
	c := n.Current()
	sessionID := v.Model.SessionID
	top := centerY - inspectorTabSize/2
	dragState := n.NewSignal(inspectorTabDragState{})
	draggingKind := n.NewSignal("")
	ghostPos := n.NewSignal(n.Point{})

	computeDisplay := func() (displayKinds []string, mergePreview bool, dropSlot int) {
		st := dragState.Get()
		displayKinds = kinds
		dropSlot = -1
		if st.over {
			if slices.Contains(kinds, st.kind) {
				if len(kinds) > 1 {
					displayKinds = inspectorTabReorder(kinds, st.kind, inspectorTabInsertIndex(st.x, len(kinds), true))
				}
			} else if len(kinds) == 1 {
				mergePreview = true
				dropSlot = inspectorTabInsertIndex(st.x, len(kinds), false)
			}
		}
		return
	}

	initSelected := max(0, slices.Index(kinds, kind))
	selectedSig := n.NewSignal(initSelected)
	tabs := n.TabsBase(selectedSig)
	tabs.List.Key("inspector-tabs")

	n.Watch(func() bool {
		_, mergePreview, _ := computeDisplay()
		return mergePreview
	}, func(mergePreview, _ bool) {
		if mergeSlot != nil && mergeSlot.Peek() != mergePreview {
			mergeSlot.Set(mergePreview)
		}
	})

	n.Watch(selectedSig.Get, func(idx, _ int) {
		displayKinds, _, _ := computeDisplay()
		if len(displayKinds) > 1 && idx >= 0 && idx < len(displayKinds) && displayKinds[idx] != kind {
			v.Model.InspectorLayout.Selected = displayKinds[idx]
			v.Sync()
		}
	})

	tabs.List.Style(
		s.Position(s.Absolute), s.Left(12), s.Top(top),
		s.Width(float32(len(kinds)*inspectorTabPitch+inspectorTabSize)), s.Height(inspectorTabSize),
		s.Gap(2),
	).OnDragOver(func(d inspectorTabDrag, over bool) {
		if d.session != sessionID {
			return
		}
		if !over {
			dragState.Set(inspectorTabDragState{})
			return
		}
		cur := dragState.Peek()
		cur.over = true
		cur.kind = d.kind
		dragState.Set(cur)
	}).OnDragMove(func(d inspectorTabDrag, at n.Point) {
		if d.session != sessionID {
			return
		}
		b := tabs.List.Bounds()
		dragState.Set(inspectorTabDragState{over: true, kind: d.kind, x: at.X - b.X, y: at.Y - b.Y})
		ghostPos.Set(n.Point{X: at.X - inspectorTabSize/2, Y: at.Y - inspectorTabSize/2})
	}).OnDrop(func(d inspectorTabDrag, at n.Point) {
		dragState.Set(inspectorTabDragState{})
		if d.session != sessionID || onDrop == nil {
			return
		}
		b := tabs.List.Bounds()
		x := at.X - b.X
		if slices.Contains(kinds, d.kind) {
			if len(kinds) > 1 {
				reordered := inspectorTabReorder(kinds, d.kind, inspectorTabInsertIndex(x, len(kinds), true))
				if !slices.Equal(reordered, kinds) {
					onDrop(app.InspectorLayout{Joined: true, First: reordered[0], Selected: kind})
				}
			}
		} else if len(kinds) == 1 {
			slot := inspectorTabInsertIndex(x, len(kinds), false)
			first := kind
			if slot == 0 {
				first = d.kind
			}
			onDrop(app.InspectorLayout{Joined: true, First: first, Selected: d.kind})
		}
	}).Children(func() {
		n.Dynamic(func() {
			displayKinds, _, dropSlot := computeDisplay()
			for i, k := range displayKinds {
				k := k
				if dropSlot == i {
					n.Column().Key("inspector-drop-slot").Style(
						s.Width(inspectorTabSize), s.Height(inspectorTabSize), s.Radius(6),
						s.Background(colorInspectorDropFill), s.BorderWidth(1), s.BorderColor(colorInspectorDropBorder),
						fadeStyle(100*time.Millisecond),
					).IgnoreInput(true).PassThrough(true)
				}
				label, icon := "文件更改", changesIcon
				if k == "tasks" {
					label, icon = "Todo", tasksIcon
				} else if k == "files" {
					label, icon = "文件", filesTreeIcon
				}
				button := controlFeedback(tabs.Tab().Key("inspector-tab:"+k), 6).Style(
					s.Width(inspectorTabSize), s.Height(inspectorTabSize),
					s.Align(s.Center), s.Justify(s.Center), s.Radius(6),
					s.TextColor(s.Palette.TextMuted), s.Cursor(s.CursorDefault),
					n.Animate(&n.Transition{Animation: motionAnimation(160 * time.Millisecond), Position: true, Colors: true}),
					s.Dynamic(func() s.Attr {
						if draggingKind.Get() == k {
							return s.Of(s.Opacity(.22), s.Cursor(s.CursorGrabbing))
						}
						if len(displayKinds) > 1 && k == kind {
							return s.Of(s.Background(s.Palette.SurfacePressed), s.TextColor(s.Palette.Text))
						}
						return s.Of()
					}),
				).Label(label).Tooltip(label + " · 拖动以调整分区").Drag(inspectorTabDrag{sessionID, k}).OnDragging(func(active bool) {
					if active {
						draggingKind.Set(k)
					} else if draggingKind.Peek() == k {
						draggingKind.Set("")
					}
				})
				v.restoreInspectorTabFocus(button, k)
				button.ContextMenu(func(menu *n.Menu) {
					if len(kinds) == 1 {
						first := v.Model.InspectorLayout.First
						if first == "" {
							first = "changes"
						}
						menu.Item("合并到同一标签组").OnClick(func() {
							v.inspectorFocus = inspectorTabDrag{sessionID, k}
							if onDrop != nil {
								onDrop(app.InspectorLayout{Joined: true, First: first, Selected: k})
							}
						})
						move, next := "移到上方", k
						if k == first {
							move, next = "移到下方", otherInspectorView(k)
						}
						menu.Item(move).OnClick(func() {
							v.inspectorFocus = inspectorTabDrag{sessionID, k}
							if onDrop != nil {
								onDrop(app.InspectorLayout{First: next, Selected: k})
							}
						})
					} else {
						menu.Item("拆分到下方").OnClick(func() {
							height := c.Size().Get().Height
							v.Model.InspectorSplitHeight = min(max(height/2, 120), max(120, height-240))
							v.inspectorFocus = inspectorTabDrag{sessionID, k}
							if onDrop != nil {
								onDrop(app.InspectorLayout{First: otherInspectorView(k), Selected: k})
							}
						})
					}
				})
				button.Children(func() { n.Icon(icon).Style(s.Width(16), s.Height(16)) })
			}
			if dropSlot == len(displayKinds) {
				n.Column().Key("inspector-drop-slot").Style(
					s.Width(inspectorTabSize), s.Height(inspectorTabSize), s.Radius(6),
					s.Background(colorInspectorDropFill), s.BorderWidth(1), s.BorderColor(colorInspectorDropBorder),
					fadeStyle(100*time.Millisecond),
				).IgnoreInput(true).PassThrough(true)
			}
		})
	})

	n.DynamicOn(draggingKind.Get, func(dk string) {
		if dk == "" {
			return
		}
		icon := changesIcon
		if dk == "tasks" {
			icon = tasksIcon
		} else if dk == "files" {
			icon = filesTreeIcon
		}
		scale := float32(1.04)
		if n.Untrack(c.Preferences).ReduceMotion {
			scale = 1
		}
		n.Overlay(func() {
			n.Column().Key("inspector-tab-ghost:"+dk).Style(
				s.Position(s.Absolute),
				s.Left(func() s.Length { return s.Px(ghostPos.Get().X) }),
				s.Top(func() s.Length { return s.Px(ghostPos.Get().Y) }),
				s.Width(inspectorTabSize), s.Height(inspectorTabSize),
				s.Align(s.Center), s.Justify(s.Center), s.Radius(6),
				s.Background(colorRaised), s.BorderWidth(1), s.BorderColor(s.Palette.Border),
				s.Shadow(s.BoxShadow{X: 0, Y: 6, Blur: 16, Spread: 0, Color: s.RGBA(0, 0, 0, .18)}),
				s.Scale(scale),
				fadeStyle(100*time.Millisecond),
			).IgnoreInput(true).PassThrough(true).Children(func() {
				n.Icon(icon).Style(s.Width(16), s.Height(16), s.TextColor(s.Palette.Text))
			})
		})
	})

	n.Show(func() bool {
		_, mergePreview, _ := computeDisplay()
		return mergePreview
	}, func() {
		n.Column().Key("inspector-merge-preview").Style(
			s.Position(s.Absolute), s.Left(10), s.Top(top-2), s.Width(62), s.Height(32), s.Radius(7),
			s.Background(colorInspectorDropFill), s.BorderWidth(1), s.BorderColor(colorInspectorDropBorder),
			fadeStyle(100*time.Millisecond),
		).PassThrough(true).Label("合并标签预览")
	})
}
