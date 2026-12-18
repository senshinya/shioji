package ui

import (
	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
	"slices"
	"time"
)

var backgroundWorkIcon = svg("M4 3 9.5 9.5 4 16M11 15.5h6.5")

func inspectorWorkName(kind string) string {
	switch kind {
	case "files":
		return "文件"
	case "agents":
		return "子 Agent"
	case "background":
		return "后台任务"
	case "tasks":
		return "Todo"
	}
	return "更改"
}
func inspectorWorkIcon(kind string) *n.SVG {
	switch kind {
	case "files":
		return filesTreeIcon
	case "agents":
		return agentActivityIcon
	case "background":
		return backgroundWorkIcon
	case "tasks":
		return tasksIcon
	}
	return changesIcon
}
func workDockGroups(layout app.InspectorLayout, prior, hasTasks bool) []app.InspectorGroup {
	if len(layout.Groups) > 0 {
		return app.CloneInspectorGroups(layout.Groups)
	}
	if layout.Joined {
		first := layout.First
		if first == "" {
			first = "changes"
		}
		other := otherInspectorView(first)
		selected := layout.Selected
		if selected == "" {
			selected = first
		}
		return []app.InspectorGroup{{Views: []string{first, other, "agents", "background"}, Selected: selected}}
	}
	top, bottom := "agents", "background"
	if prior || layout.First != "" || layout.Selected != "" {
		top = "changes"
		if hasTasks {
			bottom = "tasks"
		}
	}
	groups := []app.InspectorGroup{{Views: []string{"changes", "agents"}, Selected: top}, {Views: []string{"tasks", "background"}, Selected: bottom}}
	if layout.First == "tasks" {
		groups[0], groups[1] = groups[1], groups[0]
	}
	return groups
}

type visibleWorkGroup struct {
	index    int
	views    []string
	selected string
}

func visibleWorkGroups(groups []app.InspectorGroup, hasTasks bool) []visibleWorkGroup {
	out := []visibleWorkGroup{}
	for i, g := range groups {
		visible := []string{}
		for _, kind := range g.Views {
			if kind != "tasks" || hasTasks {
				visible = append(visible, kind)
			}
		}
		if len(visible) == 0 {
			continue
		}
		selected := g.Selected
		if !slices.Contains(visible, selected) {
			selected = visible[0]
		}
		out = append(out, visibleWorkGroup{i, visible, selected})
	}
	return out
}
func (v *View) workInspector(t *n.Theme, drawer bool, width, limit float32, state *changesState, works []domain.WorkActivity, prior bool) {
	c := n.Current()
	id := v.Model.SessionID
	if state.WorkGroups == nil {
		plan := v.Model.Details[id].Plan
		hasTasks := plan != nil && (len(plan.Steps) > 0 || plan.Narrative != "")
		state.WorkGroups = workDockGroups(v.Model.InspectorLayout, prior, hasTasks)
	}
	v.requestChanges(false)
	v.scheduleInspectorChangesPoll(c)

	sizeReader := c.Size()
	splitDragValid := n.NewSignal(false)
	splitDragOver := n.NewSignal(false)
	closingGroup := n.NewSignalFunc(visibleWorkGroup{}, func(a, b visibleWorkGroup) bool {
		return a.index == b.index && a.selected == b.selected && slices.Equal(a.views, b.views)
	})

	computeWork := func() (plan *domain.Plan, curWorks []domain.WorkActivity, groups []app.InspectorGroup, visible []visibleWorkGroup, split bool, bottomHeight, splitLimit, newSplitHeight float32) {
		detail := v.Model.Details[id]
		plan = detail.Plan
		curWorks = visibleSessionWorks(detail, domain.SessionWorks(detail))
		hasTasks := plan != nil && (len(plan.Steps) > 0 || plan.Narrative != "")
		groups = state.WorkGroups
		if len(v.Model.InspectorLayout.Groups) > 0 {
			groups = v.Model.InspectorLayout.Groups
		}
		groups = app.CloneInspectorGroups(groups)
		if v.Model.WorkerMinor >= protocol.WorkspaceFilesMinor && v.Model.WorkspaceID != "" {
			hasFiles := false
			for _, g := range groups {
				if slices.Contains(g.Views, "files") {
					hasFiles = true
					break
				}
			}
			if !hasFiles && len(groups) > 0 {
				groups[0].Views = append(groups[0].Views, "files")
			}
		}
		visible = visibleWorkGroups(groups, hasTasks)
		split = len(visible) > 1
		height := sizeReader.Get().Height
		if height <= 0 {
			height = 600
		}
		bottomHeight = v.Model.InspectorSplitHeight
		if bottomHeight == 0 {
			bottomHeight = height / 2
		}
		splitLimit = max(float32(120), height-240)
		bottomHeight = min(max(bottomHeight, 120), splitLimit)
		newSplitHeight = min(max(height/2, 120), splitLimit)
		return
	}

	applyGroups := func(next []app.InspectorGroup) {
		v.Model.InspectorLayout.Groups = next
		state.WorkGroups = app.CloneInspectorGroups(next)
		v.Sync()
		v.bumpChanges(state)
	}

	panel := n.Column().Key("changes-inspector:"+id).Style(
		s.Width(func() s.Length {
			v.signals().inspectorRev.Get()
			w := v.Model.InspectorWidth
			if w <= 0 {
				w = width
			}
			return s.Px(min(max(w, inspectorMinWidth), min(limit, inspectorMaxWidth)))
		}),
		s.NoShrink(true), s.Height(s.Fill), s.Overflow(s.Clip), s.Background(s.Palette.Background),
	).Label("更改侧栏")
	if drawer {
		panel.Style(
			s.Position(s.Absolute), s.Right(0), s.Top(0), s.Bottom(0),
			s.Shadow(s.BoxShadow{X: -4, Y: 0, Blur: 14, Spread: 0, Color: s.RGBA(0, 0, 0, .12)}),
		)
		if !v.splitRoot().resizingInspector {
			panel.Style(drawerMotionStyle())
		}
	}

	panel.OnDragOver(func(d inspectorTabDrag, over bool) {
		splitDragValid.Set(over && d.session == id)
		if !over {
			splitDragOver.Set(false)
		}
	}).OnDragMove(func(d inspectorTabDrag, at n.Point) {
		if d.session != id {
			splitDragOver.Set(false)
			return
		}
		b := panel.Bounds()
		height := sizeReader.Get().Height
		splitDragOver.Set(at.Y-b.Y > height*.6)
	}).OnDrop(func(d inspectorTabDrag, at n.Point) {
		splitDragValid.Set(false)
		splitDragOver.Set(false)
		if d.session != id {
			return
		}
		_, _, groups, _, split, _, _, newSplitHeight := computeWork()
		if split {
			return
		}
		b := panel.Bounds()
		height := sizeReader.Get().Height
		if at.Y-b.Y > height*.6 {
			v.Model.InspectorSplitHeight = newSplitHeight
			applyGroups(app.SplitInspectorView(groups, d.kind))
		}
	})

	extent := n.AnimateTo(func() float32 {
		v.signals().inspectorRev.Get()
		_, _, _, _, split, _, _, _ := computeWork()
		if split {
			return 1
		}
		return 0
	}, motionAnimation(200*time.Millisecond))

	type closingWorkState struct {
		set   bool
		group visibleWorkGroup
	}
	n.WatchFunc(func() closingWorkState {
		v.signals().inspectorRev.Get()
		_, _, _, visible, split, _, _, _ := computeWork()
		if split && len(visible) > 1 {
			return closingWorkState{set: true, group: visible[1]}
		}
		if extent.Get() <= .01 {
			return closingWorkState{set: true}
		}
		return closingWorkState{}
	}, func(st, _ closingWorkState) {
		if st.set {
			closingGroup.Set(st.group)
		}
	}, func(a, b closingWorkState) bool {
		return a.set == b.set && a.group.index == b.group.index && a.group.selected == b.group.selected && slices.Equal(a.group.views, b.group.views)
	})

	panel.Children(func() {
		n.Dynamic(func() {
			v.signals().inspectorRev.Get()
			plan, curWorks, groups, visible, _, _, _, _ := computeWork()
			if len(visible) == 0 {
				return
			}
			curWidth := width
			if v.Model.InspectorWidth > 0 {
				curWidth = min(max(v.Model.InspectorWidth, inspectorMinWidth), min(limit, inspectorMaxWidth))
			}
			v.workInspectorPane(c.Theme(), state, plan, curWorks, "top", visible[0], groups, 48, curWidth, applyGroups)
		})

		bottom := n.Column().Key("inspector-bottom").Style(
			s.Width(s.Fill),
			s.Height(func() s.Length {
				v.signals().inspectorRev.Get()
				_, _, _, _, _, bottomHeight, _, _ := computeWork()
				return s.Px(bottomHeight * extent.Get())
			}),
			s.NoShrink(true), s.Overflow(s.Clip),
		).IgnoreInput(func() bool {
			v.signals().inspectorRev.Get()
			_, _, _, _, split, _, _, _ := computeWork()
			return !split
		})
		showClosing := n.NewMemo(func() bool {
			return extent.Get() > .01
		})
		isSplit := func() bool {
			v.signals().inspectorRev.Get()
			_, _, _, _, split, _, _, _ := computeWork()
			return split
		}
		bottom.Children(func() {
			n.Dynamic(func() {
				v.signals().inspectorRev.Get()
				plan, curWorks, groups, visible, split, _, _, _ := computeWork()
				curWidth := width
				if v.Model.InspectorWidth > 0 {
					curWidth = min(max(v.Model.InspectorWidth, inspectorMinWidth), min(limit, inspectorMaxWidth))
				}
				if !split {
					cg := closingGroup.Get()
					if showClosing.Get() && len(cg.views) > 0 {
						if len(visible) == 0 || cg.selected != visible[0].selected {
							v.workInspectorPane(c.Theme(), state, plan, curWorks, "bottom", cg, groups, 36, curWidth, nil)
						}
						n.Column().Style(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Top(0), s.Height(1), s.Background(s.Palette.Border)).PassThrough(true)
					}
					return
				}
				if len(visible) < 2 {
					return
				}
				v.workInspectorPane(c.Theme(), state, plan, curWorks, "bottom", visible[1], groups, 36, curWidth, applyGroups)
				n.Column().Style(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Top(0), s.Height(1), s.Background(s.Palette.Border)).PassThrough(true)
			})
			n.Show(isSplit, func() {
				grip := n.Column().Key("task-panel-resize").Style(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Top(0), s.Height(6), s.Cursor(s.CursorResizeNS)).Focusable().Role(n.RoleSplitter).Label("调整侧栏分区高度")
				var dragging bool
				var startY, startH float32
				grip.OnPointer(func(ev n.PointerEvent) {
					_, _, _, _, _, curBottomH, splitLimit, _ := computeWork()
					switch ev.Kind {
					case n.PointerPress:
						if ev.Button == 0 {
							dragging = true
							startY = ev.Window.Y
							startH = curBottomH
						}
					case n.PointerMove:
						if dragging {
							delta := startY - ev.Window.Y
							v.Model.InspectorSplitHeight = min(max(startH+delta, 120), splitLimit)
							v.bump(v.signals().inspectorRev)
						}
					case n.PointerRelease, n.PointerCancel:
						dragging = false
					}
				}).OnShortcut(0, n.KeyUp, func() {
					_, _, _, _, _, curBottomH, splitLimit, _ := computeWork()
					v.Model.InspectorSplitHeight = min(max(curBottomH+10, 120), splitLimit)
					v.bump(v.signals().inspectorRev)
				}).OnShortcut(0, n.KeyDown, func() {
					_, _, _, _, _, curBottomH, splitLimit, _ := computeWork()
					v.Model.InspectorSplitHeight = min(max(curBottomH-10, 120), splitLimit)
					v.bump(v.signals().inspectorRev)
				})
			})
		})

		n.Row().Key("inspector-actions").Style(s.Position(s.Absolute), s.Right(12), s.Top(mainWindowTopInset), s.Height(28), s.Gap(6), s.Align(s.Center), s.Background(s.Palette.Background)).Children(func() {
			iconButton(refreshIcon, "刷新更改").Disabled(func() bool {
				v.signals().inspectorRev.Get()
				return !v.Model.Connected
			}).OnClick(func() {
				v.refreshChanges()
				v.refreshSelectedWork()
				v.Sync()
			})
			iconButton(closeIcon, "关闭更改侧栏").OnClick(func() {
				v.Model.Inspectors[id] = false
				v.Sync()
			})
		})

		n.Show(func() bool {
			v.signals().inspectorRev.Get()
			_, _, _, _, split, _, _, _ := computeWork()
			return !split && splitDragValid.Get() && splitDragOver.Get()
		}, func() {
			n.Column().Key("inspector-split-preview").Style(
				s.Position(s.Absolute), s.Left(6), s.Right(6), s.Bottom(6),
				s.Height(func() s.Length {
					_, _, _, _, _, _, _, newSplitHeight := computeWork()
					return s.Px(max(0, newSplitHeight-12))
				}),
				s.Radius(6),
				s.Background(colorInspectorDropFill), s.BorderWidth(1), s.BorderColor(colorInspectorDropBorder),
				fadeStyle(100*time.Millisecond),
			).PassThrough(true).Label("下方分屏预览")
		})

		n.Column().Style(s.Width(1), s.Position(s.Absolute), s.Left(0), s.Top(0), s.Bottom(0), s.Background(s.Palette.Border)).PassThrough(true)
		grip := n.Column().Key("inspector-resize").Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Bottom(0), s.Width(6), s.Cursor(s.CursorResizeEW)).Focusable().Role(n.RoleSplitter).Label("调整右侧栏宽度")
		var dragStartX, dragStartW float32
		grip.OnPointer(func(ev n.PointerEvent) {
			switch ev.Kind {
			case n.PointerPress:
				if ev.Button == 0 {
					v.splitRoot().resizingInspector = true
					dragStartX = ev.Window.X
					dragStartW = v.Model.InspectorWidth
					if dragStartW <= 0 {
						dragStartW = width
					}
					v.bump(v.signals().inspectorRev)
				}
			case n.PointerMove:
				if v.splitRoot().resizingInspector {
					delta := dragStartX - ev.Window.X
					v.Model.InspectorWidth = min(max(dragStartW+delta, inspectorMinWidth), min(limit, inspectorMaxWidth))
					v.bump(v.signals().inspectorRev)
				}
			case n.PointerRelease, n.PointerCancel:
				if v.splitRoot().resizingInspector {
					v.splitRoot().resizingInspector = false
					v.bump(v.signals().inspectorRev)
				}
			}
		}).OnShortcut(0, n.KeyLeft, func() {
			cur := v.Model.InspectorWidth
			if cur <= 0 {
				cur = width
			}
			v.Model.InspectorWidth = min(max(cur+10, inspectorMinWidth), min(limit, inspectorMaxWidth))
			v.bump(v.signals().inspectorRev)
		}).OnShortcut(0, n.KeyRight, func() {
			cur := v.Model.InspectorWidth
			if cur <= 0 {
				cur = width
			}
			v.Model.InspectorWidth = min(max(cur-10, inspectorMinWidth), min(limit, inspectorMaxWidth))
			v.bump(v.signals().inspectorRev)
		})
	})
}

func (v *View) workInspectorPane(t *n.Theme, state *changesState, plan *domain.Plan, works []domain.WorkActivity, slot string, g visibleWorkGroup, groups []app.InspectorGroup, headerHeight, width float32, onUpdate func([]app.InspectorGroup)) {
	c := n.Current()
	sessionID := v.Model.SessionID
	pane := n.Column().Key("inspector-pane:"+slot).Style(s.Width(s.Fill), s.Height(s.Fill), s.Grow(1), s.Overflow(s.Clip), s.Background(s.Palette.Background))
	switch g.selected {
	case "files":
		pane.Label("文件浏览面板")
	case "agents":
		pane.Label("子 Agent 面板")
	case "background":
		pane.Label("后台任务面板")
	case "tasks":
		pane.Label("Todo 面板")
	default:
		pane.Label("文件更改区域")
	}

	dragState := n.NewSignal(inspectorTabDragState{})
	draggingKind := n.NewSignal("")
	ghostPos := n.NewSignal(n.Point{})

	computeDisplay := func() (displayViews []string, mergePreview bool, dropSlot int) {
		st := dragState.Get()
		displayViews = g.views
		dropSlot = -1
		if st.over {
			rel := st.x - 12
			if slices.Contains(g.views, st.kind) {
				if len(g.views) > 1 {
					displayViews = inspectorTabReorder(g.views, st.kind, inspectorTabInsertIndex(rel, len(g.views), true))
				}
			} else {
				mergePreview = true
				dropSlot = inspectorTabInsertIndex(rel, len(g.views), false)
			}
		}
		return
	}

	pane.Children(func() {
		header := n.Row().Key("work-group-header").Style(s.Width(s.Fill), s.Height(headerHeight), s.NoShrink(true), s.Padding(0, 12), s.Gap(2), s.Align(s.Center))
		header.OnDragOver(func(d inspectorTabDrag, over bool) {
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
			b := header.Bounds()
			dragState.Set(inspectorTabDragState{over: true, kind: d.kind, x: at.X - b.X, y: at.Y - b.Y})
			ghostPos.Set(n.Point{X: at.X - inspectorTabSize/2, Y: at.Y - inspectorTabSize/2})
		}).OnDrop(func(d inspectorTabDrag, at n.Point) {
			dragState.Set(inspectorTabDragState{})
			if d.session != sessionID || onUpdate == nil {
				return
			}
			b := header.Bounds()
			rel := at.X - b.X - 12
			if slices.Contains(g.views, d.kind) {
				if len(g.views) > 1 {
					slotIdx := inspectorTabInsertIndex(rel, len(g.views), true)
					reordered := inspectorTabReorder(g.views, d.kind, slotIdx)
					if !slices.Equal(reordered, g.views) {
						onUpdate(app.MoveInspectorViewBefore(groups, d.kind, g.index, inspectorTabBefore(g.views, d.kind, slotIdx), false))
					}
				}
			} else {
				slotIdx := inspectorTabInsertIndex(rel, len(g.views), false)
				onUpdate(app.MoveInspectorViewBefore(groups, d.kind, g.index, inspectorTabBefore(g.views, d.kind, slotIdx), true))
			}
		})

		selectedSig := n.NewSignal(max(0, slices.Index(g.views, g.selected)))
		n.Watch(selectedSig.Get, func(idx, _ int) {
			displayViews, _, _ := computeDisplay()
			if idx >= 0 && idx < len(displayViews) && displayViews[idx] != g.selected && onUpdate != nil {
				next := app.CloneInspectorGroups(groups)
				next[g.index].Selected = displayViews[idx]
				onUpdate(next)
			}
		})

		header.Children(func() {
			tabs := n.TabsBase(selectedSig)
			tabs.List.Key("work-tabs").Style(s.Gap(2)).Children(func() {
				n.Dynamic(func() {
					displayViews, _, dropSlot := computeDisplay()
					for i, kind := range displayViews {
						kind := kind
						if dropSlot == i {
							n.Column().Key("work-drop-slot").Style(
								s.Width(inspectorTabSize), s.Height(inspectorTabSize), s.Radius(6),
								s.Background(colorInspectorDropFill), s.BorderWidth(1), s.BorderColor(colorInspectorDropBorder),
								fadeStyle(100*time.Millisecond),
							).IgnoreInput(true).PassThrough(true)
						}
						button := controlFeedback(tabs.Tab().Key("inspector-tab:"+kind), 6).Style(
							s.Width(inspectorTabSize), s.Height(inspectorTabSize),
							s.Align(s.Center), s.Justify(s.Center), s.Radius(6), s.Cursor(s.CursorDefault),
							s.TextColor(s.Palette.TextMuted),
							n.Animate(&n.Transition{Animation: motionAnimation(160 * time.Millisecond), Position: true, Colors: true}),
							s.Dynamic(func() s.Attr {
								if draggingKind.Get() == kind {
									return s.Of(s.Opacity(.22), s.Cursor(s.CursorGrabbing))
								}
								if kind == g.selected {
									return s.Of(s.Background(s.Palette.SurfacePressed), s.TextColor(s.Palette.Text))
								}
								return s.Of()
							}),
						).Label(inspectorWorkName(kind)).Tooltip(inspectorWorkName(kind)).Drag(inspectorTabDrag{sessionID, kind}).OnDragging(func(active bool) {
							if active {
								draggingKind.Set(kind)
							} else if draggingKind.Peek() == kind {
								draggingKind.Set("")
							}
						})
						v.restoreInspectorTabFocus(button, kind)
						button.ContextMenu(func(menu *n.Menu) {
							switch len(visibleWorkGroups(groups, plan != nil && (len(plan.Steps) > 0 || plan.Narrative != ""))) {
							case 1:
								if len(g.views) > 1 {
									menu.Item("拆分到下方").OnClick(func() {
										height := c.Size().Get().Height
										v.Model.InspectorSplitHeight = min(max(height/2, 120), max(120, height-240))
										v.inspectorFocus = inspectorTabDrag{sessionID, kind}
										if onUpdate != nil {
											onUpdate(app.SplitInspectorView(groups, kind))
										}
									})
								}
							case 2:
								menu.Item("移到另一标签组").OnClick(func() {
									v.inspectorFocus = inspectorTabDrag{sessionID, kind}
									if onUpdate != nil {
										onUpdate(app.MoveInspectorView(groups, kind, 1-g.index))
									}
								})
								menu.Item("合并到同一标签组").OnClick(func() {
									views := append(slices.Clone(groups[0].Views), groups[1].Views...)
									v.inspectorFocus = inspectorTabDrag{sessionID, kind}
									if onUpdate != nil {
										onUpdate([]app.InspectorGroup{{Views: views, Selected: kind}})
									}
								})
							}
						})
						button.Children(func() {
							n.Icon(inspectorWorkIcon(kind)).Style(s.Width(16), s.Height(16))
						})
					}
					if dropSlot == len(displayViews) {
						n.Column().Key("work-drop-slot").Style(
							s.Width(inspectorTabSize), s.Height(inspectorTabSize), s.Radius(6),
							s.Background(colorInspectorDropFill), s.BorderWidth(1), s.BorderColor(colorInspectorDropBorder),
							fadeStyle(100*time.Millisecond),
						).IgnoreInput(true).PassThrough(true)
					}
				})
			})
			n.Text(inspectorWorkName(g.selected)).Style(s.FontSize(12), s.FixedLineHeight(20), s.TextColor(s.Palette.TextMuted), s.MarginStart(6), s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))
			if slot == "top" {
				n.Spacer().Style(s.Width(68), s.Grow(0), s.NoShrink(true))
			}
		})

		n.DynamicOn(draggingKind.Get, func(dk string) {
			if dk == "" {
				return
			}
			scale := float32(1.04)
			if n.Untrack(c.Preferences).ReduceMotion {
				scale = 1
			}
			n.Overlay(func() {
				n.Column().Key("work-tab-ghost:"+dk).Style(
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
					n.Icon(inspectorWorkIcon(dk)).Style(s.Width(16), s.Height(16), s.TextColor(s.Palette.Text))
				})
			})
		})

		n.Show(func() bool {
			_, mergePreview, _ := computeDisplay()
			return mergePreview
		}, func() {
			n.Column().Key("work-merge-preview").Style(
				s.Position(s.Absolute), s.Left(10), s.Top((headerHeight-32)/2),
				s.Width(float32(len(g.views)*inspectorTabPitch+inspectorTabPitch)), s.Height(32), s.Radius(7),
				s.Background(colorInspectorDropFill), s.BorderWidth(1), s.BorderColor(colorInspectorDropBorder),
				fadeStyle(100*time.Millisecond),
			).PassThrough(true).Label("合并标签预览")
		})

		configurationTabPanel(func() (string, int) {
			return g.selected, max(0, slices.Index(g.views, g.selected))
		}, configurationPanelFill, func(kind string) {
			switch kind {
			case "agents", "background":
				v.sessionWorkBody(t, kind, works, width)
			default:
				v.inspectorPane(t, state, plan, "body-"+slot, kind, nil, false, 0, width, nil)
			}
		}, false)
	})
}
