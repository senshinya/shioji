package ui

import (
	"math"
	"slices"
	"time"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

const (
	inspectorMorphDuration = 200 * time.Millisecond
)

var (
	// Aligned to Shioji's 16px slot / 20x20 viewBox / 1.5 stroke weight.
	inspectorWidenIcon = svg("M12.5 4H16v3.5M7.5 16H4v-3.5M16 4l-4.5 4.5M4 16l4.5-4.5")
	railCollapseIcon   = svg("M15.5 4v12M4.5 10h7.5M9 6.5 12.5 10 9 13.5")
	railExpandEdgeIcon = svg("M12.5 5 7.5 10l5 5")
)

func unifiedInspectorIcon(kind string) *n.SVG {
	switch kind {
	case "terminal":
		return embeddedTerminalTabIcon
	case "artideck":
		return artideckTabIcon
	}
	return inspectorWorkIcon(kind)
}

func unifiedInspectorName(kind string) string {
	switch kind {
	case "terminal":
		return "终端"
	case "artideck":
		return "Artideck"
	}
	return inspectorWorkName(kind)
}

func (v *View) unifiedInspectorViews(id string) ([]string, string) {
	detail := v.Model.Details[id]
	plan := detail.Plan
	hasTasks := plan != nil && (len(plan.Steps) > 0 || plan.Narrative != "")
	hasFiles := v.Model.WorkerMinor >= protocol.WorkspaceFilesMinor && v.Model.WorkspaceID != ""
	hasWork := len(domain.SessionWorks(detail)) > 0 || len(v.Model.DelegatedChildren(id)) > 0
	hasArtideck := v.hasArtideckCapability(id)

	var defaults []string
	if hasWork && len(v.Model.InspectorLayout.Groups) == 0 && v.Model.InspectorLayout.Selected == "" {
		defaults = []string{"agents", "background", "changes"}
		if hasFiles {
			defaults = append(defaults, "files")
		}
		if hasTasks {
			defaults = append(defaults, "tasks")
		}
		defaults = append(defaults, "terminal")
		if hasArtideck {
			defaults = append(defaults, "artideck")
		}
	} else {
		defaults = []string{"changes"}
		if hasFiles {
			defaults = append(defaults, "files")
		}
		if hasTasks {
			defaults = append(defaults, "tasks")
		}
		defaults = append(defaults, "agents", "background", "terminal")
		if hasArtideck {
			defaults = append(defaults, "artideck")
		}
	}

	ordered, selected := app.FlattenInspectorOrder(v.Model.InspectorLayout, defaults)
	// Filter optional views that aren't applicable to this session unless explicitly selected.
	visible := make([]string, 0, len(ordered))
	for _, k := range ordered {
		if k == "files" && !hasFiles {
			continue
		}
		if k == "tasks" && !hasTasks && k != selected {
			continue
		}
		if k == "artideck" && !hasArtideck && k != selected {
			continue
		}
		visible = append(visible, k)
	}
	if len(visible) == 0 {
		visible = []string{"changes"}
	}
	if !slices.Contains(visible, selected) {
		selected = visible[0]
	}
	return visible, selected
}

func (v *View) inspectorTabDot(t *n.Theme, id, kind string) (n.Color, bool, bool) {
	detail := v.Model.Details[id]
	state := v.changesFor(id)
	switch kind {
	case "changes":
		if len(state.Files) > 0 {
			return t.TextMuted.Alpha(.85), true, false
		}
	case "tasks":
		if v.hasActivePlanStep(detail) {
			return t.Success, true, true
		}
	case "agents":
		for _, child := range v.Model.DelegatedChildren(id) {
			if child.State == "running" || child.State == "starting" || child.State == "waiting" {
				return t.Success, true, true
			}
		}
		for _, w := range domain.SessionWorks(detail) {
			if w.Kind == "agent" && w.Active() {
				return t.Success, true, true
			}
		}
	case "background":
		for _, w := range domain.SessionWorks(detail) {
			if w.Kind == "background" && w.Active() {
				return t.Warning, true, true
			}
		}
	case "terminal":
		if v.hasRunningEmbeddedTerminal(id) {
			return t.Success, true, true
		}
	case "artideck":
		if c, ok := v.hasArtideckPendingBadge(id); ok {
			return c, true, false
		}
	}
	return n.Color{}, false, false
}

func renderTabStatusDot(c *n.Context, key string, color n.Color, breathing bool) {
	dot := n.Box(c.Key(key)).Absolute().Top(4).Right(4).Size(5, 5).PassThrough().Role(n.RoleNone)
	started := *n.Local(dot, "breath", func() time.Time { return c.Now() })
	reduce := c.Preferences().ReduceMotion
	dot.Draw(func(p *n.Painter, r n.Rect) {
		fill := color
		if breathing && !reduce {
			phase := math.Mod(p.Now().Sub(started).Seconds(), 2.2) / 2.2
			alpha := float32(0.45 + 0.55*0.5*(1+math.Cos(2*math.Pi*phase)))
			fill = color.Alpha(alpha)
			p.AnimationFrameRate(30)
		}
		p.Fill(r, fill, r.H/2)
	})
}

const (
	floatingRailWidth     float32 = 38
	floatingRailEdgeInset float32 = mainWindowTopInset
	// Reserve 8 DIP edge margin + 38 DIP rail width + 11 DIP breathing gap = 57 DIP.
	floatingRailClearance float32 = floatingRailEdgeInset + floatingRailWidth + 11
)

func (v *View) floatingInspectorRailVisible(conversationWidth float32) bool {
	m := v.Model
	return m.SessionID != "" && !v.devices && v.workspaceEditor == nil && v.parent == nil &&
		!m.Inspectors[m.SessionID] && !m.InspectorRailHidden && conversationWidth >= 640
}

// floatingInspectorRail renders the collapsed top-right vertical capsule rail.
// During the open/close transition (0.01 < openProgress < 0.99), the capsule
// shell smoothly dissolves while inspectorMorphOverlay flies each icon smoothly
// between its vertical rail slot and its horizontal inspector header slot.
func (v *View) floatingInspectorRail(c *n.Context, t *n.Theme, openProgress float32, panelWidth, conversationWidth float32) {
	id := v.Model.SessionID
	if id == "" || v.devices || v.workspaceEditor != nil || v.parent != nil {
		return
	}
	views, _ := v.unifiedInspectorViews(id)
	// On very narrow windows where the composer reaches the right margin, auto-tuck
	// the capsule rail to its compact edge handle so it never occludes right-edge buttons.
	hidden := v.Model.InspectorRailHidden || conversationWidth < 640

	reduce := c.Preferences().ReduceMotion
	morphing := !reduce && openProgress > 0.01 && openProgress < 0.99
	shellVis := float32(1)
	if openProgress > 0 {
		shellVis = max(0, 1-openProgress*2.2)
	}
	hideTarget := float32(0)
	if hidden {
		hideTarget = 1
	}

	railSurface := t.Background.Alpha(.96)
	railShadow := n.RGBA(0, 0, 0, .065)
	shadowY, shadowBlur := float32(2), float32(8)
	if t.Dark {
		railSurface = n.Hex("#1c1c20").Alpha(.92)
		railShadow = n.RGBA(0, 0, 0, .24)
		shadowY, shadowBlur = 3, 8
	}

	railHost := n.Box(c.Key("inspector-floating-rail-host")).Absolute().Top(floatingRailEdgeInset).Right(floatingRailEdgeInset).Size(floatingRailWidth, 0).PassThrough()
	hideProgress := railHost.AnimateTo("rail-hidden", hideTarget, motionAnimation(c, 200*time.Millisecond))

	railAlpha := shellVis * (1 - hideProgress)
	if railAlpha > 0.01 {
		shiftX := 60 * hideProgress
		if reduce {
			shiftX = 0
		}
		radius := 19 - 7*min(1, openProgress*2)
		rail := n.Column(c.Key("inspector-floating-rail")).
			Absolute().Top(floatingRailEdgeInset).Right(floatingRailEdgeInset).Width(floatingRailWidth).
			Padding(6, 5).Gap(3).AlignItems(n.Center).
			Radius(radius).Background(railSurface).Border(1, t.Border.Alpha(.85)).
			Shadow(0, shadowY, shadowBlur, 0, railShadow).
			Opacity(railAlpha).
			Transform(n.Translation(shiftX, 0)).
			Label("检查器悬浮入口")
		n.Inert(rail, railAlpha < 0.5 || morphing)
		rail.Children(func() {
			for _, kind := range views {
				kind := kind
				label := unifiedInspectorName(kind)
				dotColor, hasDot, breathing := v.inspectorTabDot(t, id, kind)
				btn := control(c.Key("rail-btn:"+kind), 14).Size(28, 28).Radius(14).Label(label).Tooltip(label).TextColor(t.TextMuted)
				if morphing {
					// Shared morph overlay takes ownership of the flying icons during transition.
					btn.Opacity(0)
				}
				btn.Children(func() {
					n.Icon(c, unifiedInspectorIcon(kind)).Size(16, 16).Role(n.RoleNone)
					if hasDot {
						renderTabStatusDot(c, "rail-dot:"+kind, dotColor, breathing)
					}
				})
				if btn.Clicked() {
					v.selectUnifiedInspectorTab(id, kind)
					v.Model.Inspectors[id] = true
					if kind == "terminal" {
						v.ensureEmbeddedTerminalOpen(id)
					} else if kind == "artideck" {
						v.refreshArtideckLibrary(id)
					}
				}
			}
			n.Column(c).Size(16, 1).Background(t.Border).MarginY(2)
			hideBtn := control(c.Key("rail-hide-btn"), 14).Size(28, 28).Radius(14).Label("收起悬浮轨").Tooltip("收起悬浮轨").TextColor(t.TextMuted)
			hideBtn.Children(func() {
				n.Icon(c, railCollapseIcon).Size(16, 16).Role(n.RoleNone)
			})
			if hideBtn.Clicked() {
				v.Model.InspectorRailHidden = true
			}
		})
	}

	// Subtle edge restore handle when the floating rail is manually hidden and inspector is closed.
	restoreAlpha := shellVis * hideProgress
	if restoreAlpha > 0.01 {
		edgeShift := 16 * (1 - restoreAlpha)
		if reduce {
			edgeShift = 0
		}
		edge := control(c.Key("rail-edge-restore"), 7).Absolute().Right(0).Top(160).Size(16, 46).
			Radius(7).Background(railSurface).Border(1, t.Border).
			Opacity(restoreAlpha).Transform(n.Translation(edgeShift, 0)).
			Label("显示检查器悬浮轨").Tooltip("显示检查器悬浮轨").TextColor(t.TextMuted)
		n.Inert(edge, restoreAlpha < 0.5)
		edge.Children(func() {
			n.Icon(c, railExpandEdgeIcon).Size(12, 12).Role(n.RoleNone)
		})
		if edge.Clicked() {
			v.Model.InspectorRailHidden = false
		}
	}
}

func unifiedInspectorHeaderMetrics(panelWidth float32, tabCount int) (leftPad, tabGap, actionGap float32) {
	// Standard spacious rhythm: 10px left + N*(28+2)-2 + 12px gap + 3*28+8 + 12px right.
	const rightPad = float32(12)
	const minGroupSep = float32(12)
	standardTabs := float32(tabCount*inspectorTabSize + max(0, tabCount-1)*2)
	standardActions := float32(3*toolbarActionSize + 2*4)
	if panelWidth >= 10+standardTabs+minGroupSep+standardActions+rightPad {
		return 10, 2, 4
	}
	return 8, 0, 0
}

// inspectorMorphOverlay renders the shared-element flying icons connecting the
// vertical floating capsule rail (openProgress=0) directly to the horizontal
// inspector header tab strip (openProgress=1) with zero jump at either endpoint.
func (v *View) inspectorMorphOverlay(c *n.Context, t *n.Theme, openProgress, windowWidth, panelWidth float32) {
	if c.Preferences().ReduceMotion || openProgress <= 0.01 || openProgress >= 0.99 || v.Model.InspectorRailHidden {
		return
	}
	id := v.Model.SessionID
	if id == "" || v.devices || v.workspaceEditor != nil || v.parent != nil {
		return
	}
	views, selectedKind := v.unifiedInspectorViews(id)
	// Smooth cubic ease on top of the linear-to-eased progress for crisp arc choreography.
	p := openProgress
	// Exact start (vertical capsule rail) and end (horizontal inspector header) coordinates.
	leftPad, tabGap, _ := unifiedInspectorHeaderMetrics(panelWidth, len(views))
	tabPitch := inspectorTabSize + tabGap
	startX := windowWidth - float32(mainWindowTopInset) - 38 + 5 // right: mainWindowTopInset (8), railW: 38, innerPadX: 5
	startBaseY := float32(mainWindowTopInset) + 6
	endBaseX := windowWidth - panelWidth + leftPad
	endY := float32(mainWindowTopInset)

	layer := n.Box(c.Key("inspector-morph-overlay")).Absolute().Left(0).Top(0).Right(0).Bottom(0).PassThrough().Role(n.RoleNone)
	layer.Children(func() {
		arc := float32(math.Sin(math.Pi * float64(p)))
		for i, kind := range views {
			kind := kind
			x0 := startX
			y0 := startBaseY + float32(i)*31
			x1 := endBaseX + float32(i)*tabPitch
			y1 := endY

			// Stagger horizontal/vertical travel subtly by index so the vertical
			// stack fans out gracefully into the horizontal tab strip.
			x := x0 + (x1-x0)*p - arc*float32(i)*2.5
			y := y0 + (y1-y0)*p - arc*6

			selected := kind == selectedKind
			dotColor, hasDot, breathing := v.inspectorTabDot(t, id, kind)
			radius := 14 - 8*p // 14 (circle in capsule) -> 6 (rounded square tab)
			ink := t.TextMuted
			if selected {
				ink = t.Text
			}
			chip := n.Box(c.Key("morph-icon:"+kind)).Absolute().Left(x).Top(y).Size(inspectorTabSize, inspectorTabSize).
				Radius(radius).AlignItems(n.Center).Justify(n.Center).PassThrough().Role(n.RoleNone)
			if selected {
				chip.Background(t.SurfacePressed.Alpha(p))
			}
			chip.Children(func() {
				n.Icon(c, unifiedInspectorIcon(kind)).Size(16, 16).TextColor(ink).Role(n.RoleNone)
				if hasDot {
					renderTabStatusDot(c, "morph-dot:"+kind, dotColor, breathing)
				}
			})
		}
	})
}

func (v *View) selectUnifiedInspectorTab(id, kind string) {
	views, _ := v.unifiedInspectorViews(id)
	v.Model.InspectorLayout = app.InspectorLayout{
		Groups:   []app.InspectorGroup{{Views: views, Selected: kind}},
		Joined:   true,
		Selected: kind,
	}
}

// unifiedInspector renders the single-group right sidebar (no upper/lower split),
// preserving smooth drag-to-reorder icon tabs, active dots, temporary widen toggle,
// and embedded workspace/remote terminal.
func (v *View) unifiedInspector(c *n.Context, t *n.Theme, drawer bool, width, limit, available float32, openProgress float32) {
	id := v.Model.SessionID
	state := v.changesFor(id)
	detail := v.Model.Details[id]
	plan := detail.Plan
	works := visibleSessionWorks(detail, domain.SessionWorks(detail))
	state.DockSeen = true

	views, selectedKind := v.unifiedInspectorViews(id)
	stageOpen := v.artideckStageOpen(id)
	if selectedKind == "changes" || len(state.Files) == 0 {
		v.requestChanges(false)
		c.After(3 * time.Second)
	}

	panel := n.Column(c.Key("unified-inspector:" + id)).Width(width).Shrink(0).FillHeight().Clip().Background(t.Background).Label("更改侧栏")
	if drawer {
		panel.Width(width).Absolute().Right(0).Top(0).Bottom(0)
		if width < available-1 {
			panel.Shadow(-4, 0, 14, 0, n.RGBA(0, 0, 0, .12))
		}
		if !v.splitRoot().resizingInspector {
			panel.Transition(drawerMotion(c))
		}
	}

	morphing := !drawer && !c.Preferences().ReduceMotion && !v.Model.InspectorRailHidden && openProgress > 0.01 && openProgress < 0.99
	contentOpacity := float32(1)
	if !drawer && openProgress < 1 && !c.Preferences().ReduceMotion {
		contentOpacity = min(1, max(0, (openProgress-0.25)/0.75))
	}

	var nextLayout *app.InspectorLayout
	panel.Children(func() {
		// Unified icon-tab header bar aligned to exact mainWindowTopInset (8 DIP) matching
		// the conversation toolbar top inset so buttons across both columns sit on the same line.
		leftPad, tabGap, actionGap := unifiedInspectorHeaderMetrics(width, len(views))
		header := n.Row(c.Key("unified-insp-header")).FillWidth().Height(40).
			Padding(mainWindowTopInset, 12, 4, leftPad).Gap(0).AlignItems(n.Center).DragWindow()
		dragged, over := n.DragOver[inspectorTabDrag](header)
		dropped, released := n.Drop[inspectorTabDrag](header)
		displayViews := views
		reordering := over && dragged.session == id && slices.Contains(views, dragged.kind) && len(views) > 1
		if reordering {
			x, _, _ := header.PointerPosition()
			displayViews = inspectorTabReorder(views, dragged.kind, inspectorTabInsertIndex(x-leftPad, len(views), true))
		}
		if released && dropped.session == id && slices.Contains(views, dropped.kind) && len(views) > 1 {
			x, _, _ := header.PointerPosition()
			idx := inspectorTabInsertIndex(x-leftPad, len(views), true)
			displayViews = inspectorTabReorder(views, dropped.kind, idx)
			before := inspectorTabBefore(views, dropped.kind, idx)
			layout := app.ReorderUnifiedInspectorView(views, selectedKind, dropped.kind, before, false)
			nextLayout = &layout
		}
		header.Children(func() {
			selectedIdx := max(0, slices.Index(displayViews, selectedKind))
			initialSelectedIdx := selectedIdx
			tabs := n.TabsBase(c.Key("unified-tabs"), &selectedIdx, len(displayViews))

			var dragGhost struct {
				active bool
				kind   string
				x, y   float32
			}
			tabs.List.Gap(tabGap).Shrink(0).AlignItems(n.Center).Label("检查器标签").Children(func() {
				if morphing {
					tabs.List.Opacity(0)
				}
				for i, kind := range displayViews {
					kind := kind
					label := unifiedInspectorName(kind)
					dotColor, hasDot, breathing := v.inspectorTabDot(t, id, kind)
					c.Key("unified-tab:" + kind)
					btn := controlFeedback(c, tabs.Tab(i).Size(inspectorTabSize, inspectorTabSize).AlignItems(n.Center).Justify(n.Center).Radius(6).
						Label(label).Tooltip(label), 6).
						Drag(inspectorTabDrag{id, kind}).
						Transition(n.ElementTransition{Position: true, Colors: true, Duration: motionAnimation(c, 160*time.Millisecond).Duration, Ease: n.EaseOut})
					v.restoreInspectorTabFocus(btn, kind)
					ink := t.TextMuted
					if kind == selectedKind {
						btn.Background(t.SurfacePressed)
						ink = t.Text
					}
					btn.ContextMenu(func(menu *n.Menu) {
						idx := slices.Index(views, kind)
						if menu.Item("左移一位").Disabled(idx <= 0).Chosen() {
							layout := app.ReorderUnifiedInspectorView(views, selectedKind, kind, views[idx-1], false)
							nextLayout = &layout
						}
						if menu.Item("右移一位").Disabled(idx < 0 || idx >= len(views)-1).Chosen() {
							before := ""
							if idx+2 < len(views) {
								before = views[idx+2]
							}
							layout := app.ReorderUnifiedInspectorView(views, selectedKind, kind, before, false)
							nextLayout = &layout
						}
					})
					if btn.Dragging() {
						btn.Opacity(.22).Cursor(n.CursorGrabbing)
						hx, hy, _ := header.PointerPosition()
						hb := header.Bounds()
						dragGhost.active = true
						dragGhost.kind = kind
						dragGhost.x = hb.X + hx - inspectorTabSize/2
						dragGhost.y = hb.Y + hy - inspectorTabSize/2
					}
					btn.Children(func() {
						n.Icon(c, unifiedInspectorIcon(kind)).Size(16, 16).TextColor(ink).Role(n.RoleNone)
						if hasDot {
							renderTabStatusDot(c, "utab-dot:"+kind, dotColor, breathing)
						}
					})
				}
			})
			if dragGhost.active {
				scale := float32(1.05)
				if c.Preferences().ReduceMotion {
					scale = 1
				}
				ghostKind := dragGhost.kind
				n.Overlay(c.Key("unified-tab-ghost:"+ghostKind), func() {
					n.Column(c.Key("ghost-chip")).Absolute().Left(dragGhost.x).Top(dragGhost.y).
						Size(inspectorTabSize, inspectorTabSize).AlignItems(n.Center).Justify(n.Center).
						Radius(6).Background(raised(t)).Border(1, t.Border).Shadow(0, 6, 16, 0, n.RGBA(0, 0, 0, .18)).
						Transform(n.Scaling(scale, scale)).IgnoreInput(true).PassThrough().
						Transition(fadeMotion(c, 100*time.Millisecond)).
						Children(func() { n.Icon(c, unifiedInspectorIcon(ghostKind)).Size(16, 16).TextColor(t.Text) })
				})
			}
			if !reordering && !released && selectedIdx != initialSelectedIdx && selectedIdx >= 0 && selectedIdx < len(displayViews) && displayViews[selectedIdx] != selectedKind {
				layout := app.InspectorLayout{
					Groups:   []app.InspectorGroup{{Views: views, Selected: displayViews[selectedIdx]}},
					Joined:   true,
					Selected: displayViews[selectedIdx],
				}
				nextLayout = &layout
				if stageOpen && displayViews[selectedIdx] != "artideck" {
					v.splitRoot().inspectorWide = false
				}
				if displayViews[selectedIdx] == "terminal" {
					v.ensureEmbeddedTerminalOpen(id)
				}
			}
			n.Spacer(c).Grow(1)
			n.Row(c.Key("insp-header-actions")).Gap(actionGap).Shrink(0).AlignItems(n.Center).Opacity(contentOpacity).Children(func() {
				if selectedKind == "changes" || selectedKind == "files" {
					refreshLabel := "刷新更改"
					if selectedKind == "files" {
						refreshLabel = "刷新文件树"
					}
					if iconButton(c.Key("insp-refresh"), refreshIcon, refreshLabel).Disabled(!v.Model.Connected).Clicked() {
						if selectedKind == "files" {
							fb := state.filesBrowser()
							clear(fb.Dirs)
							v.loadWorkspaceFilesDir(state, "", true)
						}
						v.refreshChanges()
					}
				}
				widenLabel := "临时放大宽度"
				if stageOpen {
					widenLabel = "占满会话区"
				}
				if v.splitRoot().inspectorWide {
					widenLabel = "恢复默认宽度"
				}
				widenBtn := iconButton(c.Key("insp-widen"), inspectorWidenIcon, widenLabel)
				if v.splitRoot().inspectorWide {
					widenBtn.Background(t.SurfacePressed).TextColor(t.Text)
				}
				if widenBtn.Clicked() {
					v.splitRoot().inspectorWide = !v.splitRoot().inspectorWide
				}
				if iconButton(c.Key("insp-close"), closeIcon, "关闭更改侧栏").Clicked() {
					v.Model.Inspectors[id] = false
					v.splitRoot().inspectorWide = false
				}
			})
		})

		// Unified single-group body with smooth horizontal slide between views.
		bodyWrap := n.Column(c.Key("unified-insp-body")).FillWidth().Grow(1).MinHeight(0).Opacity(contentOpacity)
		bodyWrap.Children(func() {
			if !v.Model.Inspectors[id] {
				return
			}
			index := max(0, slices.Index(views, selectedKind))
			configurationTabPanel(c.Key("unified-tab-panel"), selectedKind, index, configurationPanelFill, func() {
				switch selectedKind {
				case "agents", "background":
					v.sessionWorkBody(c, t, selectedKind, works, width)
				case "terminal":
					v.embeddedTerminalBody(c, t, id)
				case "artideck":
					v.artideckInspectorBody(c, t, id)
				default:
					var unused *app.InspectorLayout
					v.inspectorPane(c, t, state, plan, "body-unified", selectedKind, nil, false, 0, width, &unused)
				}
			}, false)
		})

		// Left border + draggable resize splitter.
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
			v.splitRoot().inspectorWide = false
			if stageOpen {
				stageMinW := artideckStageMinWidth(available, limit)
				v.artideckStageFor().stageWidth = min(max(width+change, stageMinW), limit)
			} else {
				v.Model.InspectorWidth = min(max(width+change, inspectorMinWidth), min(limit, inspectorMaxWidth))
			}
			c.AnimationFrame()
		}
	})

	if nextLayout != nil {
		v.Model.InspectorLayout = *nextLayout
		c.AnimationFrame()
	}
}
