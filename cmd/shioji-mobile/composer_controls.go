//go:build ios || android

package main

import (
	"slices"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/conversationui"
	"shioji/internal/domain"
	"shioji/internal/mobileclient"
)

func drawComposerActionMorph(p *ui.Painter, r ui.Rect, ink s.Color, progress float32) {
	// Both glyphs share the same 24-point center and stroke.
	scale := r.W / 24
	mix := func(from, to float32) float32 { return from + (to-from)*progress }
	y := func(from, to float32) float32 { return r.Y + scale*mix(from, to) }
	var path ui.Path
	for _, side := range [...]float32{-1, 1} {
		x := func(from, to float32) float32 { return r.X + scale*(12+side*mix(from, to)) }
		// The two top corners fold into the arrowhead.
		path.MoveTo(x(9, 9), y(12, 12)).
			LineTo(x(9, 6), y(5, 9)).
			QuadTo(x(9, 5), y(3, 8), x(7, 4), y(3, 7)).
			LineTo(x(0, 0), y(3, 3))
		// The lower edges meet at the shaft.
		path.MoveTo(x(9, 0), y(12, 3)).
			LineTo(x(9, 0), y(19, 16)).
			QuadTo(x(9, 0), y(21, 18), x(7, 0), y(21, 19)).
			LineTo(x(0, 0), y(21, 21))
	}
	p.StrokePath(&path, 2*scale, ink)
}

// Composer menus open into the conversation, clear of the software keyboard.
func (a *mobileApp) composerRuntimeStatus(parent *mygo.Window, editor *mobileDraftEditor, state domain.ReadinessState, active bool) {
	title, ink := "当前 Agent 尚未就绪", mobilePalette.warning
	if active {
		title = "下一轮 Agent 尚未就绪"
	}
	refreshing := state == domain.RuntimeRefreshing
	if refreshing {
		title, ink = "正在刷新运行配置…", mobilePalette.secondary
	}
	mobileInlinePanel().Style(s.Padding(0, panelInset, 0, panelInset), s.NoShrink(true)).Children(func() {
		row := ui.Row().Style(s.MinHeight(mobileTapSize()), s.Align(s.Center))
		if !refreshing {
			row.Style(s.Wrap(true))
		}
		row.Children(func() {
			label(title, captionTextSize, ink).Style(s.Grow(1)).Role(ui.RoleStatus)
			if !refreshing {
				if a.model.Connected {
					action("配置 Agent", func() {
						if !editor.current(a, parent) {
							return
						}
						targetID := ""
						if detail, ok := a.model.Details[editor.target.session]; ok && detail.Session.HarnessID != "" {
							targetID = a.model.SessionHarnessID(detail.Session)
						}
						if targetID == "" {
							targetID = a.model.HarnessID()
						}
						if idx := slices.IndexFunc(a.model.Readiness.Harnesses, func(h domain.HarnessInfo) bool { return h.ID == targetID }); idx >= 0 {
							a.openAgentSettings(parent, a.model.Readiness.Harnesses[idx])
							return
						}
						a.openRemoteAgents(parent)
					}).Key("configure-agent").Style(s.Padding(0, 4, 0, 4))
				}
				action("设备详情", func() {
					if editor.current(a, parent) {
						a.openDevice(parent)
					}
				}).Key("device-detail").Style(s.Padding(0, 6, 0, 6))
			}
		})
	})
}

type runControlsKey struct {
	editor                    *mobileDraftEditor
	target                    mobileDraftTarget
	model                     *app.Model
	epoch, thread, grant      string
	config                    domain.RunConfig
	modelName                 string
	unavailable, changing     bool
	editingQueue              bool
	canChooseAgent, hasModels bool
}

type runControlsState struct {
	runControlsKey
	choices []domain.OptionChoice
}

func (state runControlsState) equal(next runControlsState) bool {
	return state.runControlsKey == next.runControlsKey && slices.Equal(state.choices, next.choices)
}

func selectedRunModel(ready domain.Readiness, id string) domain.Model {
	for _, model := range ready.Models {
		if model.ID == id {
			return model
		}
	}
	return domain.Model{}
}

func (a *mobileApp) runControlsState(editor *mobileDraftEditor, session domain.Session, config domain.RunConfig) runControlsState {
	ready := editor.readiness()
	m, target := a.model, editor.target
	name := config.Model
	if selected := selectedRunModel(ready, config.Model); selected.ID != "" {
		name = mobileModelName(selected)
	}
	return runControlsState{
		runControlsKey: runControlsKey{
			editor: editor, target: target, model: m,
			epoch: m.ConnectionEpoch, thread: session.ThreadID, grant: session.AutoApprovalID,
			config: config, modelName: name,
			unavailable:    ready.ModelUnavailable(config.Model),
			changing:       m.PermissionChangePending(target.session),
			editingQueue:   m.ActiveQueueEdit(target.session).ID != "",
			canChooseAgent: m.CanSwitchSessionHarness(target.session),
			hasModels:      len(ready.Models) > 0,
		},
		choices: slices.Clone(ready.PermissionChoices),
	}
}

func (a *mobileApp) runControls(parent *mygo.Window, state runControlsState, home, right bool) {
	c := ui.Current()
	editor, m, target := state.editor, state.model, state.target
	config, unavailable := state.config, state.unavailable
	current := func() bool {
		return editor.target == target && editor.current(a, parent) && m.ConnectionEpoch == state.epoch
	}
	setConfig := func(next domain.RunConfig) {
		if current() {
			m.SetConfig(target.key, next)
			if m.Error == domain.ModelUnavailableMessage {
				m.Error = ""
			}
			a.save()
			a.refresh()
		}
	}

	modelName := state.modelName
	name := modelName
	if name == "" {
		name = "运行配置"
	}
	detail := ""
	if effort := config.Effort; effort != "" {
		detail = composerEffortName(effort)
	}

	var revoke func()
	if job, enabled := m.DisableAutoApprovalJob(target.session); enabled {
		revoke = func() {
			if current() && a.controller != nil {
				a.controller.Do(job)
			}
		}
	}
	editingQueue := state.editingQueue
	composerPermissionControl(state.choices, config, right, state.changing, editingQueue, revoke, func(permission string) {
		if current() {
			m.SelectPermission(target.key, editor.readiness(), config, permission, func(job app.Job) bool {
				return a.controller != nil && a.controller.Do(job)
			})
			a.save()
			a.refresh()
		}
	})
	ui.Spacer().PassThrough(true)
	title := "运行配置"
	if right {
		title = "右侧运行配置"
	}
	scale := float32(1)
	if c != nil {
		scale = ui.Untrack(func() float32 { return c.Preferences().TextScale })
	}
	font := ui.Font{Size: controlTextSize * scale, Weight: 400}
	padX := float32(5)
	if home {
		padX = 0
	}
	modelControl := mobileButton(title, nil).Key("run-config:"+target.key).Style(
		s.Align(s.Center),
		s.Justify(s.End),
		s.Padding(0, padX, 0, padX),
		s.Margin(0, mobileclient.ComposerModelSendGap, 0, 0),
		s.Gap(6),
		s.MaxWidth(max(mobileTapSize(), 160)),
		s.Shrink(1),
	)
	inkColor := mobilePalette.ink
	if unavailable {
		inkColor = mobilePalette.diffRemoved
	}
	modelControl.Children(func() {
		if home {
			alignedSymbol(terminalSymbol, name, font, inlineIconSize, mobilePalette.ink)
		}
		oneLine(name, controlTextSize, inkColor).Style(
			s.Shrink(1),
			ui.Animate(&ui.Transition{Colors: true, Animation: ui.Animation{Duration: mobilePanelDuration, Ease: ui.EaseOut}}),
		).PassThrough(true)
		alignedSymbol(downSymbol, name, font, 10, mobilePalette.secondary)
		if detail != "" && !home {
			oneLine(detail, captionTextSize, mobilePalette.secondary).Style(s.Margin(0, 0, 0, 3), s.Shrink(1)).PassThrough(true)
		}
		if config.Plan {
			ui.Icon(planSymbol).Key("plan").Style(s.Width(12), s.Height(12), s.NoShrink(true), s.TextColor(mobilePalette.secondary)).PassThrough(true)
		}
		if config.Fast {
			ui.Icon(fastSymbol).Key("fast").Style(s.Width(12), s.Height(12), s.NoShrink(true), s.TextColor(mobilePalette.secondary)).PassThrough(true)
		}
	})
	if unavailable {
		modelControl.Description(domain.ModelUnavailableMessage).Tooltip(domain.ModelUnavailableMessage)
	}
	if config.Plan {
		modelName += " · Plan"
	}
	if config.Fast {
		modelName += " · Fast"
	}
	modelControl.Value(modelName).KeepFocus().Disabled(editingQueue).Menu(func(menu *ui.Menu) {
		if !current() {
			return
		}
		ready := editor.readiness()
		selected := selectedRunModel(ready, config.Model)
		allAgents := m.Readiness.Harnesses
		if m.Connected && a.controller != nil && !a.preview && ready.HarnessID != "" {
			job := app.ModelRefreshJob("", ready.HarnessID)
			job.ConnectionEpoch = m.ConnectionEpoch
			a.controller.Do(job)
		}
		if len(allAgents) > 1 {
			agentName := ready.HarnessID
			for _, info := range allAgents {
				if info.ID == target.harness && info.Name != "" {
					agentName = info.Name
					break
				}
			}
			if m.CanSwitchSessionHarness(target.session) {
				// Keep the choices inside the popover on compact screens.
				menu.Item("Agent").Disabled(true)
				locked := m.HasPendingInputForSession(target.session) || editor.pending()
				for _, info := range m.SwitchableHarnesses(target.session) {
					info := info
					label := info.Name
					if label == "" {
						label = info.ID
					}
					menu.Item(label).Checked(info.ID == target.harness).Disabled(locked).OnClick(func() {
						if !current() || editor.pending() {
							return
						}
						editor.Publish(m, target.key)
						if err := m.SelectSessionHarness(target.session, info.ID); err != nil {
							m.Error = err.Error()
						} else if info.ID != target.harness {
							// Preserve the native document and discard queries for the previous Agent.
							if right {
								editor.target = a.parallelDraftTarget()
							} else {
								editor.target = a.draftTarget()
							}
							editor.query, editor.dismissed = mobileclient.ReferenceQuery{}, mobileclient.ReferenceQuery{}
							editor.search, editor.insertion, editor.choices = nil, nil, nil
						}
						a.save()
						a.refresh()
					})
				}
			} else {
				menu.Item("Agent").Trailing(agentName).Disabled(true)
			}
			menu.Separator()
		}
		if unavailable {
			menu.Item(domain.ModelUnavailableMessage).Disabled(true)
			menu.Separator()
		}
		models := m.ModelsForMenu(target.device, ready.HarnessID, ready.Models)
		if len(models) == 0 {
			menu.Item("没有显示的模型").Disabled(true)
		}
		for _, model := range models {
			model := model
			menu.Item(mobileModelName(model)).Checked(model.ID == config.Model).
				Disabled(ready.State != domain.RuntimeReady).OnClick(func() {
				if !current() {
					return
				}
				catalog := editor.readiness()
				index := slices.IndexFunc(catalog.Models, func(candidate domain.Model) bool { return candidate.ID == model.ID })
				if catalog.State == domain.RuntimeReady && index >= 0 {
					next := config
					next.Model, next.Effort = model.ID, catalog.Models[index].DefaultEffort
					setConfig(next)
				}
			})
		}
		if len(selected.Efforts) > 0 {
			menu.Separator()
			menu.Submenu("推理强度", func(menu *ui.Menu) {
				if selected.DefaultEffort == "" {
					menuChoice(menu, "默认", config.Effort == "", func() {
						next := config
						next.Effort = ""
						setConfig(next)
					})
				}
				for _, effort := range selected.Efforts {
					effort := effort
					menuChoice(menu, composerEffortName(effort), effort == config.Effort, func() {
						next := config
						next.Effort = effort
						setConfig(next)
					})
				}
			})
		}
		if selected.Fast {
			menuChoice(menu, "Fast", config.Fast, func() {
				next := config
				next.Fast = !next.Fast
				setConfig(next)
			})
		}
		if ready.Plan {
			planItem := menu.Item("Plan").Checked(config.Plan)
			if config.Plan {
				planItem.Subtitle("开启后先规划方案，再次点按可退出 Plan 模式")
			} else {
				planItem.Subtitle("先制定计划，确认后再执行改动")
			}
			planItem.OnClick(func() {
				next := config
				next.Plan = !next.Plan
				setConfig(next)
			})
		}
	}).Disabled(!state.hasModels && !state.canChooseAgent && !unavailable)
}

func composerEffortName(effort string) string {
	switch effort {
	case "low":
		return "低"
	case "medium":
		return "中"
	case "high":
		return "高"
	case "xhigh":
		return "极高"
	default:
		return effort
	}
}

func composerPermissionControl(choices []domain.OptionChoice, config domain.RunConfig, right, changing, editingQueue bool, revoke func(), choose func(string)) {
	name := "权限"
	for _, choice := range choices {
		if config.Permission == choice.ID {
			name = choice.Name
			break
		}
	}
	if revoke != nil {
		name = conversationui.SessionAllowLabel
	}
	title := "权限"
	if right {
		title = "右侧权限"
	}
	control := mobileButton(title, nil).Style(s.MaxWidth(84), s.Shrink(1), s.Gap(3), s.Align(s.Center), s.Justify(s.Center))
	control.Children(func() {
		if changing {
			ui.Spinner().Style(s.Width(inlineIconSize), s.Height(inlineIconSize), s.NoShrink(true), s.TextColor(mobilePalette.secondary)).PassThrough(true)
		} else {
			ui.Icon(permissionSymbol).Style(s.Width(inlineIconSize), s.Height(inlineIconSize), s.NoShrink(true), s.TextColor(mobilePalette.secondary)).PassThrough(true)
		}
		oneLine(name, captionTextSize, mobilePalette.secondary).Style(s.MinWidth(0), s.Shrink(1)).PassThrough(true)
	})
	control.Value(name).KeepFocus().Disabled(len(choices) == 0 && revoke == nil || changing || editingQueue)
	if revoke != nil {
		open := ui.NewSignal(false)
		control.OnClick(func() { open.Set(!open.Peek()) })
		ui.Popover(control, open, func(panel ui.Element) {
			popoverMotion := s.Of(
				s.Enter(s.Scale(.94), s.Opacity(0), s.Y(4)),
				s.Exit(s.Scale(.96), s.Opacity(0), s.Y(4)),
				ui.Animate(&ui.Transition{
					Animation:    ui.Animation{Duration: 150 * time.Millisecond, Ease: ui.EaseOut},
					ExitDuration: 110 * time.Millisecond,
					ExitEase:     ui.EaseOut,
					Pose:         true,
					Opacity:      true,
					Flip:         true,
				}),
			)
			panel.Style(s.Width(264), s.MaxWidth(s.Percent(100)), s.Padding(6), s.Gap(6), s.Background(mobilePalette.canvas), popoverMotion)
			if len(choices) > 0 {
				ui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(264)).Children(func() {
					ui.Column().Style(s.Width(s.Fill)).Children(func() {
						for _, choice := range choices {
							mobileChoiceRowKind(choice.Name, choice.Description, func() bool { return config.Permission == choice.ID }, false, func() {
								open.Set(false)
								choose(choice.ID)
							}).KeepFocus()
						}
					})
				})
			}
			secondaryAction("恢复逐次询问", func() {
				open.Set(false)
				revoke()
			}).Style(s.Width(s.Fill), s.Radius(8)).KeepFocus()
		}, ui.Placement{Side: ui.SideTop, Align: s.Start})
		return
	}
	control.Menu(func(menu *ui.Menu) {
		for _, choice := range choices {
			choice := choice
			menu.Item(choice.Name).Subtitle(choice.Description).Checked(config.Permission == choice.ID).OnClick(func() {
				choose(choice.ID)
			})
		}
	})
}
