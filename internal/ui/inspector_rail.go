package ui

import (
	"math"
	"slices"
	"time"

	s "github.com/egoist/mygo/style"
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
	railCollapseIcon   = svg("M14.75 4v12M3.75 10h7.5M8.25 6.5 11.75 10 8.25 13.5")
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

func (v *View) inspectorTabDot(t *n.Theme, id, kind string) (s.Color, bool, bool) {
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
	return s.Color{}, false, false
}

func renderTabStatusDot(key string, color s.Color, breathing bool) {
	c := n.Current()
	dot := n.Box().Key(key).Style(s.Position(s.Absolute), s.Top(4), s.Right(4), s.Width(5), s.Height(5)).PassThrough(true).Role(n.RoleNone)
	started := c.Now()
	reduce := n.Untrack(c.Preferences).ReduceMotion
	n.Effect(func() {
		reduce = c.Preferences().ReduceMotion
		dot.Repaint()
	})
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

var (
	colorFloatingRailSurface = s.LightDark(s.Hex("#ffffff").Alpha(.96), s.Hex("#1c1c20").Alpha(.92))
	colorFloatingRailBorder  = s.LightDark(s.Hex("#e3e3e3").Alpha(.85), s.Hex("#343434").Alpha(.85))
)

// floatingInspectorRail renders the collapsed top-right vertical capsule rail.
// During the open/close transition (0.01 < openProgress < 0.99), the capsule
// shell smoothly dissolves while inspectorMorphOverlay flies each icon smoothly
// between its vertical rail slot and its horizontal inspector header slot.
func (v *View) floatingInspectorRail(openProgressFn, panelWidthFn, conversationWidthFn func() float32) {
	c := n.Current()
	id := v.Model.SessionID
	if id == "" || v.devices || v.workspaceEditor != nil || v.parent != nil {
		return
	}

	reduceFn := func() bool { return c.Preferences().ReduceMotion }
	morphingFn := func() bool {
		openProgress := openProgressFn()
		return !reduceFn() && openProgress > 0 && openProgress < 1
	}
	shellVisFn := func() float32 {
		openProgress := openProgressFn()
		if openProgress > 0 {
			return max(0, 1-openProgress*2.2)
		}
		return 1
	}

	hideProgress := n.AnimateTo(func() float32 {
		v.signals().inspectorRev.Get()
		// On very narrow windows where the composer reaches the right margin, auto-tuck
		// the capsule rail to its compact edge handle so it never occludes right-edge buttons.
		if v.Model.InspectorRailHidden || conversationWidthFn() < 640 {
			return 1
		}
		return 0
	}, motionAnimation(200*time.Millisecond))

	railShadowFn := func() s.BoxShadow {
		if c.Theme().Dark {
			return s.BoxShadow{X: 0, Y: 3, Blur: 8, Spread: 0, Color: s.RGBA(0, 0, 0, .24)}
		}
		return s.BoxShadow{X: 0, Y: 2, Blur: 8, Spread: 0, Color: s.RGBA(0, 0, 0, .065)}
	}
	radiusFn := func() float32 {
		return 19 - 7*min(1, openProgressFn()*2)
	}

	n.Show(func() bool {
		return shellVisFn()*(1-hideProgress.Get()) > 0.01
	}, func() {
		rail := n.Column().Key("inspector-floating-rail").Style(
			overlayHitArea,
			s.Position(s.Absolute), s.Top(floatingRailEdgeInset), s.Right(floatingRailEdgeInset),
			s.Width(floatingRailWidth), s.Padding(6, 5), s.Gap(3), s.Align(s.Center),
			s.Radius(radiusFn), s.Background(colorFloatingRailSurface),
			s.BorderWidth(1), s.BorderColor(colorFloatingRailBorder),
			s.Shadow(railShadowFn),
			s.Opacity(func() float32 { return shellVisFn() * (1 - hideProgress.Get()) }),
			s.X(func() float32 {
				if reduceFn() {
					return 0
				}
				return 60 * hideProgress.Get()
			}),
		).IgnoreInput(func() bool {
			return shellVisFn()*(1-hideProgress.Get()) < 0.5 || morphingFn()
		}).Label("检查器悬浮入口")
		rail.Children(func() {
			n.Dynamic(func() {
				v.signals().inspectorRev.Get()
				v.signals().artideckRev.Get()
				curTheme := c.Theme()
				views, _ := v.unifiedInspectorViews(id)
				for _, kind := range views {
					kind := kind
					label := unifiedInspectorName(kind)
					dotColor, hasDot, breathing := v.inspectorTabDot(curTheme, id, kind)
					btn := control(14).Key("rail-btn:"+kind).Style(
						s.Width(28), s.Height(28), s.Radius(14), s.TextColor(s.Palette.TextMuted),
						s.Opacity(func() float32 {
							if morphingFn() {
								return 0
							}
							return 1
						}),
					).Label(label).Tooltip(label)
					btn.Children(func() {
						n.Icon(unifiedInspectorIcon(kind)).Style(s.Width(16), s.Height(16)).Role(n.RoleNone)
						if hasDot {
							renderTabStatusDot("rail-dot:"+kind, dotColor, breathing)
						}
					})
					btn.OnClick(func() {
						v.selectUnifiedInspectorTab(id, kind)
						v.Model.Inspectors[id] = true
						if kind == "terminal" {
							v.ensureEmbeddedTerminalOpen(id)
						} else if kind == "artideck" {
							v.refreshArtideckLibrary(id)
						}
						v.Sync()
					})
				}
			})
			n.Column().Style(s.Width(16), s.Height(1), s.Background(s.Palette.Border), s.Margin(2, 0, 2, 0))
			hideBtn := control(14).Key("rail-hide").Style(s.Width(28), s.Height(28), s.Radius(14), s.TextColor(s.Palette.TextMuted)).Label("收起悬浮轨").Tooltip("收起悬浮轨")
			hideBtn.Children(func() {
				n.Icon(railCollapseIcon).Style(s.Width(16), s.Height(16)).Role(n.RoleNone)
			})
			hideBtn.OnClick(func() {
				v.Model.InspectorRailHidden = true
				v.Sync()
			})
		})
	})

	// Subtle edge restore handle when the floating rail is manually hidden and inspector is closed.
	n.Show(func() bool {
		return shellVisFn()*hideProgress.Get() > 0.01
	}, func() {
		edge := control(7).Key("rail-restore-edge").Style(
			s.Position(s.Absolute), s.Right(0), s.Top(160), s.Width(16), s.Height(46), s.Radius(7),
			s.Background(colorFloatingRailSurface), s.BorderWidth(1), s.BorderColor(s.Palette.Border),
			s.Opacity(func() float32 { return shellVisFn() * hideProgress.Get() }),
			s.TextColor(s.Palette.TextMuted),
			s.X(func() float32 {
				if reduceFn() {
					return 0
				}
				return 16 * (1 - shellVisFn()*hideProgress.Get())
			}),
		).IgnoreInput(func() bool {
			return shellVisFn()*hideProgress.Get() < 0.5
		}).Label("显示检查器悬浮轨").Tooltip("显示检查器悬浮轨")
		edge.Children(func() {
			n.Icon(railExpandEdgeIcon).Style(s.Width(toolbarIconSize), s.Height(toolbarIconSize)).Role(n.RoleNone)
		})
		edge.OnClick(func() {
			v.Model.InspectorRailHidden = false
			v.Sync()
		})
	})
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
func (v *View) inspectorMorphOverlay(t *n.Theme, openProgressFn, windowWidthFn, panelWidthFn func() float32) {
	c := n.Current()
	if n.Untrack(c.Preferences).ReduceMotion || v.Model.InspectorRailHidden {
		return
	}
	id := v.Model.SessionID
	if id == "" || v.devices || v.workspaceEditor != nil || v.parent != nil {
		return
	}
	views, selectedKind := v.unifiedInspectorViews(id)

	layer := n.Box().Key("inspector-morph-overlay").Style(
		s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0),
	).PassThrough(true).Role(n.RoleNone)
	layer.Children(func() {
		for idx, kind := range views {
			idx := idx
			kind := kind
			selected := kind == selectedKind
			dotColor, hasDot, breathing := v.inspectorTabDot(t, id, kind)
			ink := s.Palette.TextMuted
			if selected {
				ink = s.Palette.Text
			}
			chip := n.Box().Key("morph-icon:"+kind).Style(
				s.Position(s.Absolute),
				s.Left(func() s.Length {
					p := openProgressFn()
					arc := float32(math.Sin(math.Pi * float64(p)))
					windowWidth := windowWidthFn()
					panelWidth := panelWidthFn()
					leftPad, tabGap, _ := unifiedInspectorHeaderMetrics(panelWidth, len(views))
					tabPitch := inspectorTabSize + tabGap
					startX := windowWidth - float32(mainWindowTopInset) - 38 + 5
					endX := windowWidth - panelWidth + leftPad + float32(idx)*tabPitch
					return s.Offset(startX + (endX-startX)*p - arc*float32(idx)*2.5)
				}),
				s.Top(func() s.Length {
					p := openProgressFn()
					arc := float32(math.Sin(math.Pi * float64(p)))
					startY := float32(mainWindowTopInset) + 6 + float32(idx)*31
					endY := float32(mainWindowTopInset)
					return s.Offset(startY + (endY-startY)*p - arc*6)
				}),
				s.Width(inspectorTabSize), s.Height(inspectorTabSize),
				s.Radius(func() float32 { return 14 - 8*openProgressFn() }),
				s.Align(s.Center), s.Justify(s.Center),
			).PassThrough(true).Role(n.RoleNone)
			if selected {
				chip.Style(s.Background(func() s.Color { return c.Theme().SurfacePressed.Alpha(openProgressFn()) }))
			}
			chip.Children(func() {
				n.Icon(unifiedInspectorIcon(kind)).Style(s.Width(16), s.Height(16), s.TextColor(ink)).Role(n.RoleNone)
				if hasDot {
					renderTabStatusDot("morph-dot:"+kind, dotColor, breathing)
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
	v.signals().inspectorTab.Set(kind)
}

// unifiedInspector renders the single-group right sidebar (no upper/lower split),
// preserving smooth drag-to-reorder icon tabs, active dots, temporary widen toggle,
// and embedded workspace/remote terminal.
func (v *View) unifiedInspector(t *n.Theme, drawer bool, widthFn, limitFn, availableFn, openProgressFn func() float32) {
	c := n.Current()
	id := v.Model.SessionID
	state := v.changesFor(id)
	state.DockSeen = true

	_, initialSelected := v.unifiedInspectorViews(id)
	if initialSelected == "changes" || len(state.Files) == 0 {
		v.requestChanges(false)
	}
	v.scheduleInspectorChangesPoll(c)

	panel := n.Column().Key("unified-inspector:"+id).Style(
		s.Width(func() s.Length { return s.Px(widthFn()) }), s.NoShrink(true), s.Height(s.Fill), s.Overflow(s.Clip), s.Background(s.Palette.Background),
	).Label("更改侧栏")
	if drawer {
		panel.Style(
			overlayHitArea,
			s.Position(s.Absolute), s.Right(0), s.Top(0), s.Bottom(0),
			s.Dynamic(func() s.Attr {
				if widthFn() < availableFn()-1 {
					return s.Shadow(s.BoxShadow{X: -4, Y: 0, Blur: 14, Spread: 0, Color: s.RGBA(0, 0, 0, .12)})
				}
				return s.Of()
			}),
		)
		if !v.splitRoot().resizingInspector {
			panel.Style(drawerMotionStyle())
		}
	}

	morphingFn := func() bool {
		openProgress := openProgressFn()
		return !drawer && !c.Preferences().ReduceMotion && !v.Model.InspectorRailHidden && openProgress > 0 && openProgress < 1
	}
	contentOpacityFn := func() float32 {
		openProgress := openProgressFn()
		if !drawer && openProgress < 1 && !c.Preferences().ReduceMotion {
			return min(1, max(0, (openProgress-0.25)/0.75))
		}
		return 1
	}

	dragState := n.NewSignal(inspectorTabDragState{})
	draggingKind := n.NewSignal("")
	ghostPos := n.NewSignal(n.Point{})

	applyLayout := func(layout app.InspectorLayout) {
		v.Model.InspectorLayout = layout
		v.Sync()
	}

	panel.Children(func() {
		// Unified icon-tab header bar aligned to exact mainWindowTopInset (8 DIP) matching
		// the conversation toolbar top inset so buttons across both columns sit on the same line.
		header := n.Row().Key("unified-insp-header").Style(
			s.Width(s.Fill), s.Height(40),
			s.Dynamic(func() s.Attr {
				v.signals().inspectorRev.Get()
				views, _ := v.unifiedInspectorViews(id)
				leftPad, _, _ := unifiedInspectorHeaderMetrics(widthFn(), len(views))
				return s.Padding(mainWindowTopInset, 12, 4, leftPad)
			}),
			s.Gap(0), s.Align(s.Center),
		).DragWindow()

		header.OnDragOver(func(d inspectorTabDrag, over bool) {
			if d.session != id {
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
			if d.session != id {
				return
			}
			b := header.Bounds()
			dragState.Set(inspectorTabDragState{over: true, kind: d.kind, x: at.X - b.X, y: at.Y - b.Y})
			ghostPos.Set(n.Point{X: at.X - inspectorTabSize/2, Y: at.Y - inspectorTabSize/2})
		}).OnDrop(func(d inspectorTabDrag, at n.Point) {
			dragState.Set(inspectorTabDragState{})
			if d.session != id {
				return
			}
			views, selectedKind := v.unifiedInspectorViews(id)
			if !slices.Contains(views, d.kind) || len(views) <= 1 {
				return
			}
			leftPad, _, _ := unifiedInspectorHeaderMetrics(n.Untrack(widthFn), len(views))
			b := header.Bounds()
			idx := inspectorTabInsertIndex(at.X-b.X-leftPad, len(views), true)
			before := inspectorTabBefore(views, d.kind, idx)
			applyLayout(app.ReorderUnifiedInspectorView(views, selectedKind, d.kind, before, false))
		})

		header.Children(func() {
			n.Dynamic(func() {
				v.signals().inspectorRev.Get()
				v.signals().inspectorTab.Get()
				curTheme := c.Theme()
				views, selectedKind := v.unifiedInspectorViews(id)
				stageOpen := v.artideckStageOpen(id)
				leftPad, _, _ := unifiedInspectorHeaderMetrics(n.Untrack(widthFn), len(views))

				st := dragState.Get()
				displayViews := views
				if st.over && slices.Contains(views, st.kind) && len(views) > 1 {
					displayViews = inspectorTabReorder(views, st.kind, inspectorTabInsertIndex(st.x-leftPad, len(views), true))
				}

				selectedIdxSig := n.NewSignal(max(0, slices.Index(displayViews, selectedKind)))
				n.Watch(selectedIdxSig.Get, func(idx, _ int) {
					if idx >= 0 && idx < len(displayViews) && displayViews[idx] != selectedKind {
						nextKind := displayViews[idx]
						if stageOpen && nextKind != "artideck" {
							v.splitRoot().inspectorWide = false
						}
						if nextKind == "terminal" {
							v.ensureEmbeddedTerminalOpen(id)
						} else if nextKind == "artideck" {
							v.refreshArtideckLibrary(id)
						}
						applyLayout(app.InspectorLayout{
							Groups:   []app.InspectorGroup{{Views: views, Selected: nextKind}},
							Joined:   true,
							Selected: nextKind,
						})
					}
				})

				tabs := n.TabsBase(selectedIdxSig)
				tabs.List.Key("unified-tabs").Style(
					s.Gap(func() float32 {
						_, tabGap, _ := unifiedInspectorHeaderMetrics(widthFn(), len(views))
						return tabGap
					}), s.Shrink(0), s.Align(s.Center),
					s.Opacity(func() float32 {
						if morphingFn() {
							return 0
						}
						return 1
					}),
				).Label("检查器标签").Children(func() {
					for _, kind := range displayViews {
						kind := kind
						label := unifiedInspectorName(kind)
						dotColor, hasDot, breathing := v.inspectorTabDot(curTheme, id, kind)
						btn := controlFeedback(tabs.Tab().Key("unified-tab:"+kind), 6).Style(
							s.Width(inspectorTabSize), s.Height(inspectorTabSize),
							s.Align(s.Center), s.Justify(s.Center), s.Radius(6),
							s.TextColor(s.Palette.TextMuted),
							n.Animate(&n.Transition{Animation: motionAnimation(160 * time.Millisecond), Position: true, Colors: true}),
							s.Dynamic(func() s.Attr {
								if draggingKind.Get() == kind {
									return s.Of(s.Opacity(.22), s.Cursor(s.CursorGrabbing))
								}
								if kind == selectedKind {
									return s.Of(s.Background(s.Palette.SurfacePressed), s.TextColor(s.Palette.Text))
								}
								return s.Of()
							}),
						).Label(label).Tooltip(label).Drag(inspectorTabDrag{id, kind}).OnDragging(func(active bool) {
							if active {
								draggingKind.Set(kind)
							} else if draggingKind.Peek() == kind {
								draggingKind.Set("")
							}
						})
						v.restoreInspectorTabFocus(btn, kind)
						btn.ContextMenu(func(menu *n.Menu) {
							idx := slices.Index(views, kind)
							menu.Item("左移一位").Disabled(idx <= 0).OnClick(func() {
								applyLayout(app.ReorderUnifiedInspectorView(views, selectedKind, kind, views[idx-1], false))
							})
							menu.Item("右移一位").Disabled(idx < 0 || idx >= len(views)-1).OnClick(func() {
								before := ""
								if idx+2 < len(views) {
									before = views[idx+2]
								}
								applyLayout(app.ReorderUnifiedInspectorView(views, selectedKind, kind, before, false))
							})
						})
						btn.Children(func() {
							n.Icon(unifiedInspectorIcon(kind)).Style(s.Width(16), s.Height(16)).Role(n.RoleNone)
							if hasDot {
								renderTabStatusDot("utab-dot:"+kind, dotColor, breathing)
							}
						})
					}
				})
			})

			n.DynamicOn(draggingKind.Get, func(ghostKind string) {
				if ghostKind == "" {
					return
				}
				scale := float32(1.05)
				if n.Untrack(c.Preferences).ReduceMotion {
					scale = 1
				}
				n.Overlay(func() {
					n.Column().Key("unified-tab-ghost:"+ghostKind).Style(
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
						n.Icon(unifiedInspectorIcon(ghostKind)).Style(s.Width(16), s.Height(16), s.TextColor(s.Palette.Text))
					})
				})
			})

			n.Spacer().Style(s.Grow(1))
			n.Row().Key("insp-header-actions").Style(
				s.Dynamic(func() s.Attr {
					v.signals().inspectorRev.Get()
					views, _ := v.unifiedInspectorViews(id)
					_, _, actionGap := unifiedInspectorHeaderMetrics(widthFn(), len(views))
					return s.Gap(actionGap)
				}),
				s.NoShrink(true), s.Align(s.Center), s.Opacity(contentOpacityFn),
			).Children(func() {
				n.Show(func() bool {
					v.signals().inspectorTab.Get()
					v.signals().inspectorRev.Get()
					_, sel := v.unifiedInspectorViews(id)
					return sel == "changes" || sel == "files"
				}, func() {
					iconButton(refreshIcon, "刷新更改").Key("insp-refresh").Label(func() string {
						v.signals().inspectorTab.Get()
						_, sel := v.unifiedInspectorViews(id)
						if sel == "files" {
							return "刷新文件树"
						}
						return "刷新更改"
					}).Tooltip(func() string {
						v.signals().inspectorTab.Get()
						_, sel := v.unifiedInspectorViews(id)
						if sel == "files" {
							return "刷新文件树"
						}
						return "刷新更改"
					}).Disabled(func() bool {
						v.signals().inspectorRev.Get()
						return !v.Model.Connected
					}).OnClick(func() {
						_, sel := v.unifiedInspectorViews(id)
						if sel == "files" {
							fb := state.filesBrowser()
							clear(fb.Dirs)
							v.loadWorkspaceFilesDir(state, "", true)
						}
						v.refreshChanges()
						v.Sync()
					})
				})
				widenLabel := func() string {
					v.signals().inspectorRev.Get()
					if v.splitRoot().inspectorWide {
						return "恢复默认宽度"
					}
					if v.artideckStageOpen(id) {
						return "占满会话区"
					}
					return "临时放大宽度"
				}
				widenBtn := iconButton(inspectorWidenIcon, "临时放大宽度").Key("insp-widen").Label(widenLabel).Tooltip(widenLabel)
				widenBtn.Style(s.Dynamic(func() s.Attr {
					v.signals().inspectorRev.Get()
					if v.splitRoot().inspectorWide {
						return s.Of(s.Background(s.Palette.SurfacePressed), s.TextColor(s.Palette.Text))
					}
					return s.Of()
				}))
				widenBtn.OnClick(func() {
					v.splitRoot().inspectorWide = !v.splitRoot().inspectorWide
					v.Sync()
				})
				iconButton(closeIcon, "关闭更改侧栏").Key("insp-close").OnClick(func() {
					v.Model.Inspectors[id] = false
					v.splitRoot().inspectorWide = false
					v.Sync()
				})
			})
		})

		// Unified single-group body with smooth horizontal slide between views.
		bodyWrap := n.Column().Key("unified-insp-body").Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Opacity(contentOpacityFn))
		bodyWrap.Children(func() {
			n.Show(func() bool {
				v.signals().inspectorOpen.Get()
				v.signals().inspectorRev.Get()
				return v.Model.Inspectors[id]
			}, func() {
				configurationTabPanel(func() (string, int) {
					v.signals().inspectorTab.Get()
					v.signals().inspectorRev.Get()
					views, selectedKind := v.unifiedInspectorViews(id)
					return selectedKind, max(0, slices.Index(views, selectedKind))
				}, configurationPanelFill, func(selectedKind string) {
					switch selectedKind {
					case "agents", "background":
						n.DynamicOn(c.Theme, func(curTheme *n.Theme) {
							v.sessionWorkBody(curTheme, selectedKind, nil, n.Untrack(widthFn))
						})
					case "terminal":
						n.DynamicOn(c.Theme, func(curTheme *n.Theme) {
							v.embeddedTerminalBody(curTheme, id)
						})
					case "artideck":
						n.DynamicOn(c.Theme, func(curTheme *n.Theme) {
							v.artideckInspectorBody(curTheme, id)
						})
					default:
						n.DynamicOn(c.Theme, func(curTheme *n.Theme) {
							detail := v.Model.Details[id]
							v.inspectorPane(curTheme, state, detail.Plan, "body-unified", selectedKind, nil, false, 0, n.Untrack(widthFn), nil)
						})
					}
				}, false)
			})
		})

		// Left border + draggable resize splitter.
		n.Column().Style(s.Width(1), s.Position(s.Absolute), s.Left(0), s.Top(0), s.Bottom(0), s.Background(s.Palette.Border)).PassThrough(true)
		grip := n.Column().Key("inspector-resize").Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Bottom(0), s.Width(6), s.Cursor(s.CursorResizeEW)).Focusable().Role(n.RoleSplitter).Label("调整右侧栏宽度")
		var dragStartX, dragStartW float32
		applyResize := func(newW float32) {
			v.splitRoot().inspectorWide = false
			limit := n.Untrack(limitFn)
			available := n.Untrack(availableFn)
			if v.artideckStageOpen(id) {
				stageMinW := artideckStageMinWidth(available, limit)
				v.artideckStageFor(id).stageWidth = min(max(newW, stageMinW), limit)
				v.bump(v.signals().artideckRev, v.signals().inspectorRev)
			} else {
				v.Model.InspectorWidth = min(max(newW, inspectorMinWidth), min(limit, inspectorMaxWidth))
				v.bump(v.signals().inspectorRev)
			}
			v.Sync()
		}
		grip.OnPointer(func(ev n.PointerEvent) {
			switch ev.Kind {
			case n.PointerPress:
				if ev.Button == 0 {
					v.splitRoot().resizingInspector = true
					dragStartX = ev.Window.X
					dragStartW = n.Untrack(widthFn)
					v.bump(v.signals().inspectorRev)
				}
			case n.PointerMove:
				if v.splitRoot().resizingInspector {
					applyResize(dragStartW + (dragStartX - ev.Window.X))
				}
			case n.PointerRelease, n.PointerCancel:
				if v.splitRoot().resizingInspector {
					v.splitRoot().resizingInspector = false
					v.bump(v.signals().inspectorRev)
				}
			}
		}).OnShortcut(0, n.KeyLeft, func() {
			applyResize(n.Untrack(widthFn) + 10)
		}).OnShortcut(0, n.KeyRight, func() {
			applyResize(n.Untrack(widthFn) - 10)
		})
	})
}
