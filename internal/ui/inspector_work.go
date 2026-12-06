package ui

import (
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
	"slices"
	"time"
)

var backgroundWorkIcon = svg("M3 4l5 6-5 6M11 16h6")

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
func (v *View) workInspector(c *n.Context, t *n.Theme, drawer bool, width, limit float32, state *changesState, works []domain.WorkActivity, prior bool) {
	id := v.Model.SessionID
	plan := v.Model.Details[id].Plan
	hasTasks := plan != nil && (len(plan.Steps) > 0 || plan.Narrative != "")
	if state.WorkGroups == nil {
		state.WorkGroups = workDockGroups(v.Model.InspectorLayout, prior, hasTasks)
	}
	groups := state.WorkGroups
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
	visible := visibleWorkGroups(groups, hasTasks)
	split := len(visible) > 1
	_, height := c.Size()
	bottomHeight := v.Model.InspectorSplitHeight
	if bottomHeight == 0 {
		bottomHeight = height / 2
	}
	splitLimit := max(float32(120), height-240)
	bottomHeight = min(max(bottomHeight, 120), splitLimit)
	v.requestChanges(false)
	c.After(3 * time.Second)
	panel := n.Column(c.Key("changes-inspector:" + id)).Width(width).Shrink(0).FillHeight().Clip().Background(t.Background).Label("更改侧栏")
	if drawer {
		panel.Absolute().Right(0).Top(0).Bottom(0).Shadow(-4, 0, 14, 0, n.RGBA(0, 0, 0, .12))
		if !v.splitRoot().resizingInspector {
			panel.Transition(drawerMotion(c))
		}
	}
	var next []app.InspectorGroup
	panel.Children(func() {
		v.workInspectorPane(c, t, state, plan, works, "top", visible[0], groups, 48, width, &next)
		bottom := n.Column(c.Key("inspector-bottom")).FillWidth().Shrink(0).Clip()
		target := float32(0)
		if split {
			target = 1
		}
		extent := bottom.AnimateTo("split-presence", target, motionAnimation(c, 200*time.Millisecond))
		bottom.Height(bottomHeight * extent)
		n.Inert(bottom, !split)
		closingGroup := n.Local(bottom, "closing-work-group", func() visibleWorkGroup { return visibleWorkGroup{} })
		if split {
			*closingGroup = visible[1]
		} else if extent <= .01 {
			*closingGroup = visibleWorkGroup{}
		}
		bottom.Children(func() {
			if !split {
				if extent > .01 && len(closingGroup.views) > 0 {
					// Only keep the closing pane live when its active view is not
					// already mounted in the top pane (which shares ListState).
					if closingGroup.selected != visible[0].selected {
						var ignored []app.InspectorGroup
						v.workInspectorPane(c, t, state, plan, works, "bottom", *closingGroup, groups, 36, width, &ignored)
					}
					n.Column(c).Absolute().Left(0).Right(0).Top(0).Height(1).Background(t.Border).PassThrough()
				}
				return
			}
			v.workInspectorPane(c, t, state, plan, works, "bottom", visible[1], groups, 36, width, &next)
			n.Column(c).Absolute().Left(0).Right(0).Top(0).Height(1).Background(t.Border).PassThrough()
			grip := n.Column(c.Key("task-panel-resize")).Absolute().Left(0).Right(0).Top(0).Height(6).Cursor(n.CursorResizeNS).Focusable().Role(n.RoleSplitter).Label("调整侧栏分区高度")
			_, dy, held := grip.Dragged()
			change := float32(0)
			if held {
				change = -dy
			}
			if grip.Shortcut(0, n.KeyUp) {
				change = 10
			}
			if grip.Shortcut(0, n.KeyDown) {
				change = -10
			}
			if change != 0 {
				v.Model.InspectorSplitHeight = min(max(bottomHeight+change, 120), splitLimit)
				c.AnimationFrame()
			}
		})
		n.Row(c.Key("inspector-actions")).Absolute().Right(12).Top(mainWindowTopInset).Height(28).Gap(6).AlignItems(n.Center).Background(t.Background).Children(func() {
			if iconButton(c, refreshIcon, "刷新更改").Disabled(!v.Model.Connected).Clicked() {
				v.refreshChanges()
				v.refreshSelectedWork()
			}
			if iconButton(c, closeIcon, "关闭更改侧栏").Clicked() {
				v.Model.Inspectors[id] = false
			}
		})
		if !split {
			dragged, over := n.DragOver[inspectorTabDrag](panel)
			dropped, released := n.Drop[inspectorTabDrag](panel)
			_, y, inside := panel.PointerPosition()
			valid := over && dragged.session == id
			zone := inside && y > height*.6
			newSplitHeight := min(max(height/2, 120), splitLimit)
			if valid && zone {
				n.Column(c.Key("inspector-split-preview")).Absolute().Left(6).Right(6).Bottom(6).Height(max(0, newSplitHeight-12)).Radius(6).Background(t.Text.Alpha(.07)).Border(1, t.TextMuted.Alpha(.4)).PassThrough().Label("下方分屏预览").Transition(n.ElementTransition{Colors: true, Duration: motionAnimation(c, 100*time.Millisecond).Duration, Enter: &n.Motion{Opacity: 0}, Exit: &n.Motion{Opacity: 0}})
			}
			if released && zone && dropped.session == id {
				next = app.SplitInspectorView(groups, dropped.kind)
				v.Model.InspectorSplitHeight = newSplitHeight
			}
		}
		n.Column(c).Width(1).Absolute().Left(0).Top(0).Bottom(0).Background(t.Border).PassThrough()
		grip := n.Column(c.Key("inspector-resize")).Absolute().Left(0).Top(0).Bottom(0).Width(6).Cursor(n.CursorResizeEW).Focusable().Role(n.RoleSplitter).Label("调整右侧栏宽度")
		dx, _, held := grip.Dragged()
		v.splitRoot().resizingInspector = held
		change := float32(0)
		if held {
			change = -dx
		}
		if grip.Shortcut(0, n.KeyLeft) {
			change = 10
		}
		if grip.Shortcut(0, n.KeyRight) {
			change = -10
		}
		if change != 0 {
			v.Model.InspectorWidth = min(max(width+change, inspectorMinWidth), min(limit, inspectorMaxWidth))
			c.AnimationFrame()
		}
	})
	if next != nil {
		v.Model.InspectorLayout.Groups = next
		state.WorkGroups = app.CloneInspectorGroups(next)
		c.AnimationFrame()
	}
}
func (v *View) workInspectorPane(c *n.Context, t *n.Theme, state *changesState, plan *domain.Plan, works []domain.WorkActivity, slot string, g visibleWorkGroup, groups []app.InspectorGroup, headerHeight, width float32, next *[]app.InspectorGroup) {
	pane := n.Column(c.Key("inspector-pane:" + slot)).FillWidth().FillHeight().Grow(1).Clip().Background(t.Background)
	pane.Transition(n.ElementTransition{Colors: true, Duration: motionAnimation(c, 200*time.Millisecond).Duration, Enter: &n.Motion{Opacity: 1}, Exit: &n.Motion{Opacity: 1}})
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
	pane.Children(func() {
		header := n.Row(c.Key("work-group-header")).FillWidth().Height(headerHeight).Shrink(0).Padding(0, 12).Gap(2).AlignItems(n.Center)
		dragged, over := n.DragOver[inspectorTabDrag](header)
		dropped, released := n.Drop[inspectorTabDrag](header)
		displayViews := g.views
		mergePreview := false
		dropSlot := -1
		if over && dragged.session == v.Model.SessionID {
			x, _, _ := header.PointerPosition()
			rel := x - 12
			if slices.Contains(g.views, dragged.kind) {
				if len(g.views) > 1 {
					displayViews = inspectorTabReorder(g.views, dragged.kind, inspectorTabInsertIndex(rel, len(g.views), true))
				}
			} else {
				mergePreview = true
				dropSlot = inspectorTabInsertIndex(rel, len(g.views), false)
			}
		}
		if released && dropped.session == v.Model.SessionID {
			x, _, _ := header.PointerPosition()
			rel := x - 12
			if slices.Contains(g.views, dropped.kind) {
				if len(g.views) > 1 {
					slot := inspectorTabInsertIndex(rel, len(g.views), true)
					reordered := inspectorTabReorder(g.views, dropped.kind, slot)
					displayViews = reordered
					if !slices.Equal(reordered, g.views) {
						*next = app.MoveInspectorViewBefore(groups, dropped.kind, g.index, inspectorTabBefore(g.views, dropped.kind, slot), false)
					}
				}
			} else {
				slot := inspectorTabInsertIndex(rel, len(g.views), false)
				dropSlot = slot
				*next = app.MoveInspectorViewBefore(groups, dropped.kind, g.index, inspectorTabBefore(g.views, dropped.kind, slot), true)
			}
		}
		header.Children(func() {
			selected := slices.Index(displayViews, g.selected)
			tabs := n.TabsBase(c.Key("work-tabs"), &selected, len(displayViews))
			var dragGhost struct {
				active bool
				kind   string
				x, y   float32
			}
			tabs.List.Gap(2).Children(func() {
				for i, kind := range displayViews {
					if dropSlot == i {
						n.Column(c.Key("work-drop-slot")).Size(inspectorTabSize, inspectorTabSize).Radius(6).Background(t.Text.Alpha(.06)).Border(1, t.TextMuted.Alpha(.45)).IgnoreInput(true).PassThrough().Transition(fadeMotion(c, 100*time.Millisecond))
					}
					c.Key("inspector-tab:" + kind)
					button := controlFeedback(c, tabs.Tab(i), 6).Size(inspectorTabSize, inspectorTabSize).AlignItems(n.Center).Justify(n.Center).Radius(6).Label(inspectorWorkName(kind)).Tooltip(inspectorWorkName(kind)).Cursor(n.CursorDefault).Drag(inspectorTabDrag{v.Model.SessionID, kind})
					v.restoreInspectorTabFocus(button, kind)
					button.ContextMenu(func(menu *n.Menu) {
						switch len(visibleWorkGroups(groups, plan != nil && (len(plan.Steps) > 0 || plan.Narrative != ""))) {
						case 1:
							if len(g.views) > 1 && menu.Item("拆分到下方").Chosen() {
								*next = app.SplitInspectorView(groups, kind)
								_, height := c.Size()
								v.Model.InspectorSplitHeight = min(max(height/2, 120), max(120, height-240))
								v.inspectorFocus = inspectorTabDrag{v.Model.SessionID, kind}
							}
						case 2:
							if menu.Item("移到另一标签组").Chosen() {
								*next = app.MoveInspectorView(groups, kind, 1-g.index)
								v.inspectorFocus = inspectorTabDrag{v.Model.SessionID, kind}
							}
							if menu.Item("合并到同一标签组").Chosen() {
								views := append(slices.Clone(groups[0].Views), groups[1].Views...)
								*next = []app.InspectorGroup{{Views: views, Selected: kind}}
								v.inspectorFocus = inspectorTabDrag{v.Model.SessionID, kind}
							}
						}
					})
					button.Transition(n.ElementTransition{Position: true, Colors: true, Duration: motionAnimation(c, 160*time.Millisecond).Duration, Ease: n.EaseOut})
					ink := t.TextMuted
					if kind == g.selected {
						button.Background(t.SurfacePressed)
						ink = t.Text
					}
					if button.Dragging() {
						button.Opacity(.22).Cursor(n.CursorGrabbing)
						px, py, _ := button.PointerPosition()
						bb := button.Bounds()
						dragGhost.active = true
						dragGhost.kind = kind
						dragGhost.x = bb.X + px - inspectorTabSize/2
						dragGhost.y = bb.Y + py - inspectorTabSize/2
					}
					button.Children(func() { n.Icon(c, inspectorWorkIcon(kind)).Size(16, 16).TextColor(ink) })
				}
				if dropSlot == len(displayViews) {
					n.Column(c.Key("work-drop-slot")).Size(inspectorTabSize, inspectorTabSize).Radius(6).Background(t.Text.Alpha(.06)).Border(1, t.TextMuted.Alpha(.45)).IgnoreInput(true).PassThrough().Transition(fadeMotion(c, 100*time.Millisecond))
				}
			})
			if dragGhost.active {
				scale := float32(1.04)
				if c.Preferences().ReduceMotion {
					scale = 1
				}
				ghostKind := dragGhost.kind
				n.Overlay(c.Key("work-tab-ghost:"+ghostKind), func() {
					n.Column(c.Key("ghost-chip")).Absolute().Left(dragGhost.x).Top(dragGhost.y).
						Size(inspectorTabSize, inspectorTabSize).AlignItems(n.Center).Justify(n.Center).
						Radius(6).Background(raised(t)).Border(1, t.Border).Shadow(0, 6, 16, 0, n.RGBA(0, 0, 0, .18)).
						Transform(n.Scaling(scale, scale)).IgnoreInput(true).PassThrough().Transition(fadeMotion(c, 100*time.Millisecond)).
						Children(func() { n.Icon(c, inspectorWorkIcon(ghostKind)).Size(16, 16).TextColor(t.Text) })
				})
			}
			n.Text(c, inspectorWorkName(g.selected)).FontSize(12).FixedLineHeight(20).TextColor(t.TextMuted).MarginStart(6).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
			if slot == "top" {
				n.Spacer(c).Width(68).Grow(0).Shrink(0)
			}
			if selected >= 0 && displayViews[selected] != g.selected {
				*next = app.CloneInspectorGroups(groups)
				(*next)[g.index].Selected = displayViews[selected]
			}
		})
		if mergePreview {
			n.Column(c.Key("work-merge-preview")).Absolute().Left(10).Top((headerHeight-32)/2).Width(float32(len(g.views)*inspectorTabPitch+inspectorTabPitch)).Height(32).Radius(7).Background(t.Text.Alpha(.07)).Border(1, t.TextMuted.Alpha(.4)).PassThrough().Label("合并标签预览").Transition(n.ElementTransition{Colors: true, Duration: motionAnimation(c, 100*time.Millisecond).Duration, Enter: &n.Motion{Opacity: 0}, Exit: &n.Motion{Opacity: 0}})
		}
		index := slices.Index(g.views, g.selected)
		configurationTabPanel(c.Key("work-group-content"), g.selected, index, configurationPanelFill, func() {
			switch g.selected {
			case "agents", "background":
				v.sessionWorkBody(c, t, g.selected, works, width)
			default:
				var unused *app.InspectorLayout
				v.inspectorPane(c, t, state, plan, "body-"+slot, g.selected, nil, false, 0, width, &unused)
			}
		}, false)
	})
}
