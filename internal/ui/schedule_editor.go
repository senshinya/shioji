package ui

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

var schedulePromptSurface = s.LightDark(s.Palette.Background, s.Palette.Surface)

type scheduleDraft struct {
	task         domain.Schedule
	baseRule     domain.ScheduleRule
	interval     string
	contextEpoch string
	hours        bool
	git          domain.GitStatus
	runMenu      runMenuPhase
}

func (v *View) newSchedule(g *schedulePageState) {
	draft := &scheduleDraft{task: domain.Schedule{ID: domain.NewID(), Enabled: true,
		Rule: domain.ScheduleRule{Kind: "weekly", Time: "09:00", Days: []time.Weekday{1, 2, 3, 4, 5}}}, interval: "1", hours: true}
	g.draft, g.message, g.form = draft, "", n.NewScrollState()
	for _, w := range v.Model.Snapshot.Workspaces {
		if !w.Archived && scheduleRoute(v.Model, w.DeviceID).key != "" {
			v.scheduleDraftWorkspace(g, draft, w)
			break
		}
	}
	v.bump(v.signals().schedulesRev)
}

func (v *View) editSchedule(g *schedulePageState, task domain.Schedule) {
	draft := &scheduleDraft{task: task, baseRule: task.Rule, interval: "1", hours: true}
	draft.task.Rule.Days = slices.Clone(task.Rule.Days)
	if task.Rule.Minutes > 0 {
		draft.hours = task.Rule.Minutes%60 == 0
		minutes := task.Rule.Minutes
		if draft.hours {
			minutes /= 60
		}
		draft.interval = strconv.Itoa(minutes)
	}
	g.draft, g.message, g.form = draft, "", n.NewScrollState()
	v.loadScheduleEditorContext(g, draft)
	v.bump(v.signals().schedulesRev)
}

func (v *View) scheduleDraftWorkspace(g *schedulePageState, draft *scheduleDraft, w domain.Workspace) {
	draft.task.WorkspaceID, draft.task.DeviceID, draft.task.Zone = w.ID, w.DeviceID, ""
	draft.contextEpoch = ""
	draft.task.Git, draft.git = domain.GitChoice{}, domain.GitStatus{}
	draft.task.HarnessID = ""
	ready := v.scheduleReadiness(draft.task)
	draft.task.HarnessID = ready.HarnessID
	draft.task.Config = scheduleDefaultConfig(ready)
	v.loadScheduleEditorContext(g, draft)
	v.bump(v.signals().schedulesRev)
}

func (v *View) loadScheduleEditorContext(g *schedulePageState, draft *scheduleDraft) {
	source := scheduleRoute(v.Model, draft.task.DeviceID)
	if !source.online || source.epoch == draft.contextEpoch {
		return
	}
	draft.contextEpoch = source.epoch
	w := draft.task.WorkspaceID
	current := func(m *app.Model) bool {
		return g.draft == draft && draft.task.WorkspaceID == w && scheduleRoute(m, source.device).epoch == source.epoch
	}
	v.do(app.Job{ConnectionID: source.key, Method: "schedule.zone", Apply: func(m *app.Model, body json.RawMessage, err error) {
		if err == nil && current(m) {
			var zone string
			if json.Unmarshal(body, &zone) == nil {
				draft.task.Zone = zone
				v.bump(v.signals().schedulesRev)
			}
		}
	}})
	v.do(app.Job{ConnectionID: source.key, Method: "git.status", Input: protocol.GitQuery{WorkspaceID: w}, Apply: func(m *app.Model, body json.RawMessage, err error) {
		if err == nil && current(m) {
			var status domain.GitStatus
			if json.Unmarshal(body, &status) == nil {
				draft.git = status
				v.bump(v.signals().schedulesRev)
			}
		}
	}})
}

func (v *View) scheduleReadiness(task domain.Schedule) domain.Readiness {
	if source := scheduleRoute(v.Model, task.DeviceID); source.key != "" {
		if state := v.Model.DeviceStates[source.key]; state != nil {
			ready, _ := state.Readiness.ForHarness(task.HarnessID)
			return ready
		}
		if source.key == "local" && v.Model.Snapshot.DeviceID == task.DeviceID {
			ready, _ := v.Model.Readiness.ForHarness(task.HarnessID)
			return ready
		}
	}
	return domain.Readiness{}
}

func scheduleDefaultConfig(ready domain.Readiness) domain.RunConfig {
	config := domain.RunConfig{Permission: "default"}
	for _, model := range ready.Models {
		if config.Model == "" || model.Default {
			config.Model, config.Effort = model.ID, model.DefaultEffort
		}
		if model.Default {
			break
		}
	}
	if !slices.Contains(ready.Permissions, config.Permission) && len(ready.Permissions) > 0 {
		config.Permission = ready.Permissions[0]
	}
	return config
}

func schedulePermission(id string, ready domain.Readiness) string {
	for _, choice := range ready.PermissionChoices {
		if choice.ID == id && choice.Name != "" {
			return choice.Name
		}
	}
	switch id {
	case "", "default":
		return "默认权限"
	case "read-only":
		return "只读"
	}
	return id
}

func (v *View) scheduleEditor(t *n.Theme, g *schedulePageState, inset float32) {
	c := n.Current()
	draft := g.draft
	if draft == nil {
		return
	}
	v.loadScheduleEditorContext(g, draft)
	n.Effect(func() {
		v.signals().schedulesRev.Get()
		v.signals().devicesRev.Get()
		if g.draft == draft {
			v.loadScheduleEditorContext(g, draft)
		}
	})
	title := "新建定时任务"
	if draft.task.Revision != 0 {
		title = "编辑定时任务"
	}
	_, formScroll := g.scrollStates()
	busyFn := func() bool {
		v.signals().schedulesRev.Get()
		return g.busy
	}
	n.Column().Key("schedule-editor").Style(s.Height(s.Fill), s.Grow(1), s.MinWidth(0), s.Align(s.Center)).Children(func() {
		n.Column().Style(s.Width(s.Fill), s.MaxWidth(scheduleEditorWidth+2*inset), s.Grow(1), s.MinHeight(0), s.Padding(0, inset, 16, inset)).Children(func() {
			scheduleTitle(title, func() {
				iconButton(conversationBackIcon, "返回任务列表").Disabled(busyFn).Style(s.MarginStart(-scheduleEditorBackInset)).OnClick(func() {
					g.draft, g.message = nil, ""
					g.refreshAt = time.Time{}
					v.bump(v.signals().schedulesRev)
				})
			}, nil)
			n.ScrollView().Key("schedule-editor-scroll").Style(s.Width(s.Fill), s.Shrink(1), s.MinHeight(0)).TrackScroll(formScroll).Label("定时任务设置").Children(func() {
				n.Column().Style(s.Width(s.Fill), s.Padding(16, 0, 16, 0), s.Gap(scheduleEditorRowGap)).Children(func() {
					scheduleFormRow("任务名称", func() {
						nameSig := v.stringSignal("schedule-name:"+draft.task.ID, &draft.task.Name)
						configurationTextField(nameSig).Placeholder("例如，工作日提交摘要").Label("输入任务名称").Disabled(busyFn)
					})
					scheduleFormRow("工作区", func() {
						v.scheduleWorkspaceControl(t, g, draft)
					}).Style(s.Align(s.Center))
					v.scheduleRuleEditor(t, g, draft)
					nextMemo := n.NewMemo(func() string {
						v.signals().schedulesRev.Get()
						return scheduleNextRuns(draft, c.Now())
					})
					n.Show(func() bool { return nextMemo.Get() != "" }, func() {
						scheduleFormRow("运行预览", func() {
							n.Text(nextMemo).Style(s.PaddingStart(configurationFieldInset), s.FontSize(configurationValueSize), s.FixedLineHeight(configurationTextLine), s.MinWidth(0), s.TextColor(s.Palette.TextMuted))
						}).Style(s.Align(s.Center))
					})
					n.Column().Key("schedule-instructions").Style(s.Width(s.Fill), s.Margin(8, 0, 0, 0), s.Gap(6)).Children(func() {
						configurationSectionTitle("任务指令").Style(s.FixedLineHeight(configurationTextLine))
						v.schedulePrompt(t, g, draft)
					})
				})
			})
			n.Show(func() bool {
				v.signals().schedulesRev.Get()
				return g.message != ""
			}, func() {
				n.Text(func() string {
					v.signals().schedulesRev.Get()
					return g.message
				}).Style(s.FontSize(12), s.TextColor(s.Palette.Danger))
			})
			n.Row().Key("schedule-editor-footer").Style(s.Width(s.Fill), s.Height(44), s.NoShrink(true), s.Gap(8), s.Align(s.Center)).Children(func() {
				n.Spacer().Style(s.Grow(1))
				configurationAction("取消").Disabled(busyFn).OnClick(func() {
					g.draft, g.message, g.refreshAt = nil, "", time.Time{}
					v.bump(v.signals().schedulesRev)
				})
				compactDialogPrimary("保存任务").Disabled(func() bool {
					v.signals().schedulesRev.Get()
					v.signals().devicesRev.Get()
					return !scheduleRoute(v.Model, draft.task.DeviceID).online || g.busy
				}).OnClick(func() {
					source := scheduleRoute(v.Model, draft.task.DeviceID)
					task := draft.task
					task.Rule = draft.rule()
					if strings.TrimSpace(task.Name) == "" || strings.TrimSpace(task.Text) == "" || !task.Rule.Valid() || task.Config.Model == "" {
						g.message = "请填写任务名称、有效的触发时间和提示词，并选择模型"
						v.bump(v.signals().schedulesRev)
						return
					}
					v.saveSchedule(g, source, task, true)
				})
			})
		})
	})
}

func scheduleFormRow(label string, build func()) n.Element {
	return n.Row().Key(label).Style(s.Width(s.Fill), s.Gap(scheduleEditorDetailGap), s.Align(s.Start)).Children(func() {
		n.Text(label).Style(s.Width(scheduleEditorLabelWidth), s.Height(configurationControlHeight), s.NoShrink(true), s.Padding(4, 0, 4, 0), s.FontSize(configurationLabelSize), s.FixedLineHeight(configurationTextLine))
		n.Column().Style(s.Grow(1), s.MinWidth(0)).Children(build)
	})
}

func (v *View) scheduleWorkspaceControl(t *n.Theme, g *schedulePageState, draft *scheduleDraft) {
	n.DynamicOn(func() [2]uint64 {
		return [2]uint64{v.signals().schedulesRev.Get(), v.signals().devicesRev.Get()}
	}, func(_ [2]uint64) {
		w, _ := scheduleWorkspace(v.Model, draft.task.WorkspaceID)
		label := w.Name
		if label == "" {
			label = "选择工作区"
		}
		deviceLabel := func(id string) string {
			name := v.Model.DeviceName(id)
			if !scheduleRoute(v.Model, id).online {
				name += " · 离线"
			}
			return name
		}
		device := ""
		if draft.task.DeviceID != "" {
			device = deviceLabel(draft.task.DeviceID)
		}
		editing := draft.task.Revision != 0
		var trigger n.Element
		if editing {
			trigger = n.Row().Tooltip(label).Style(s.Width(s.Fill), s.Height(configurationControlHeight), s.Padding(0, configurationFieldInset, 0, configurationFieldInset))
		} else {
			summary := label
			if device != "" {
				summary += " · " + device
			}
			trigger = control(configurationFieldRadius).Key("schedule-workspace-trigger").Style(s.Width(s.Fill), s.Height(configurationControlHeight), s.Radius(configurationFieldRadius), s.MaxWidth(compactChoiceWidth), s.Padding(0, compactMenuInset+compactMenuRowInset, 0, compactMenuInset+compactMenuRowInset), s.Background(s.Palette.Background), s.BorderWidth(1), s.BorderColor(s.Palette.Border)).Label("选择工作区").Description(summary).Tooltip(summary).Disabled(g.busy)
		}
		trigger.Children(func() {
			n.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Baseline)).Children(func() {
				compactMenuChoiceText(t, label, device)
				if !editing {
					inlineSymbol(chevron, label, n.Font{Family: t.Font, Size: compactMenuFontSize, Weight: 400}, 12, s.Palette.TextMuted)
				}
			})
		})
		if editing {
			return
		}
		var choices []menuChoice
		for _, workspace := range v.Model.Snapshot.Workspaces {
			workspace := workspace
			if workspace.Archived || scheduleRoute(v.Model, workspace.DeviceID).key == "" {
				continue
			}
			choices = append(choices, menuChoice{id: workspace.ID, name: workspace.Name, detail: deviceLabel(workspace.DeviceID),
				checked: workspace.ID == w.ID, choose: func() { v.scheduleDraftWorkspace(g, draft, workspace) }})
		}
		v.choiceMenu(t, "schedule-workspace", trigger, choices)
	})
}

func scheduleNextRuns(draft *scheduleDraft, now time.Time) string {
	if draft.task.Zone == "" {
		return ""
	}
	loc, err := time.LoadLocation(draft.task.Zone)
	if err != nil {
		return ""
	}
	rule := draft.rule()
	next := rule.Next(now, loc)
	if draft.task.Enabled && draft.task.Revision != 0 && draft.baseRule.Equal(rule) {
		next = draft.task.NextAt
	}
	if next.IsZero() {
		return ""
	}
	label := next.In(loc).Format("01/02 15:04")
	if following := rule.Next(next, loc); !following.IsZero() {
		label += "、" + following.In(loc).Format("01/02 15:04")
	}
	return label + " · " + loc.String()
}

func (draft *scheduleDraft) rule() domain.ScheduleRule {
	rule := domain.ScheduleRule{Kind: draft.task.Rule.Kind}
	switch rule.Kind {
	case "interval":
		rule.Minutes, _ = strconv.Atoi(draft.interval)
		if draft.hours && rule.Minutes <= 720 {
			rule.Minutes *= 60
		} else if draft.hours {
			rule.Minutes = 0
		}
	case "once":
		rule.Date, rule.Time = draft.task.Rule.Date, draft.task.Rule.Time
	case "weekly":
		rule.Days = slices.Clone(draft.task.Rule.Days)
		slices.Sort(rule.Days)
		rule.Time = draft.task.Rule.Time
	default:
		rule.Time = draft.task.Rule.Time
	}
	return rule
}

func (v *View) scheduleRuleEditor(t *n.Theme, g *schedulePageState, draft *scheduleDraft) {
	busyFn := func() bool {
		v.signals().schedulesRev.Get()
		return g.busy
	}
	kindSig := n.NewSignal(draft.task.Rule.Kind)
	scheduleFormRow("触发时间", func() {
		n.Column().Style(s.Width(s.Fill), s.Gap(scheduleEditorDetailGap), s.Align(s.Start)).Children(func() {
			n.Row().Style(s.Width(s.Fill), s.Gap(scheduleEditorDetailGap), s.Align(s.Center)).Children(func() {
				kinds := []struct{ id, label string }{{"once", "一次"}, {"daily", "每天"}, {"weekly", "每周"}, {"interval", "固定间隔"}}
				v.choiceMenuDyn(t, "schedule-rule", configurationChoiceFieldDyn("频率", func() string {
					k := kindSig.Get()
					for _, kind := range kinds {
						if k == kind.id {
							return kind.label
						}
					}
					return "选择频率"
				}, busyFn).Style(s.Width(96)), func() []menuChoice {
					k := kindSig.Get()
					choices := make([]menuChoice, 0, len(kinds))
					for _, kind := range kinds {
						kind := kind
						choices = append(choices, menuChoice{id: kind.id, name: kind.label, checked: k == kind.id, choose: func() {
							draft.task.Rule.Kind = kind.id
							kindSig.Set(kind.id)
							v.bump(v.signals().schedulesRev)
						}})
					}
					return choices
				})
				n.DynamicOn(kindSig.Get, func(kind string) {
					if kind == "interval" {
						intervalSig := v.stringSignal("schedule-interval:"+draft.task.ID, &draft.interval)
						configurationTextField(intervalSig).OnChange(func() {
							v.bump(v.signals().schedulesRev)
						}).Style(s.Width(64)).Label("间隔数值").Disabled(busyFn)
						v.choiceMenuDyn(t, "schedule-unit", configurationChoiceFieldDyn("间隔单位", func() string {
							v.signals().schedulesRev.Get()
							if draft.hours {
								return "小时"
							}
							return "分钟"
						}, busyFn).Style(s.Width(76)), func() []menuChoice {
							v.signals().schedulesRev.Get()
							return []menuChoice{
								{id: "hours", name: "小时", checked: draft.hours, choose: func() { draft.hours = true; v.bump(v.signals().schedulesRev) }},
								{id: "minutes", name: "分钟", checked: !draft.hours, choose: func() { draft.hours = false; v.bump(v.signals().schedulesRev) }},
							}
						})
						return
					}
					if kind == "once" {
						dateSig := v.stringSignal("schedule-date:"+draft.task.ID, &draft.task.Rule.Date)
						configurationTextField(dateSig).Placeholder("YYYY-MM-DD").OnChange(func() {
							v.bump(v.signals().schedulesRev)
						}).Style(s.Width(112)).Label("执行日期").Disabled(busyFn)
					}
					timeSig := v.stringSignal("schedule-time:"+draft.task.ID, &draft.task.Rule.Time)
					configurationTextField(timeSig).Placeholder("HH:mm").OnChange(func() {
						v.bump(v.signals().schedulesRev)
					}).Style(s.Width(68)).Label("执行时间").Disabled(busyFn)
				})
			})
			n.Show(func() bool { return kindSig.Get() == "weekly" }, func() {
				n.Row().Key("weekdays").Style(s.Gap(2), s.Padding(2), s.Radius(7), s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border), disclosureStyle(160*time.Millisecond)).Children(func() {
					colorAnim := nonMotionAnimation(140 * time.Millisecond)
					for i, name := range []string{"一", "二", "三", "四", "五", "六", "日"} {
						i, name := i, name
						day := time.Weekday((i + 1) % 7)
						isSelected := func() bool {
							v.signals().schedulesRev.Get()
							return slices.Contains(draft.task.Rule.Days, day)
						}
						bgAnim := n.AnimateColorTo(func() s.Color {
							if isSelected() {
								return s.Palette.Background
							}
							return s.Transparent
						}, colorAnim)
						borderAnim := n.AnimateColorTo(func() s.Color {
							if isSelected() {
								return s.Palette.Border
							}
							return s.Transparent
						}, colorAnim)
						inkAnim := n.AnimateColorTo(func() s.Color {
							if isSelected() {
								return s.Palette.Text
							}
							return s.Palette.TextMuted
						}, colorAnim)
						button := control(4).Key("day-"+name).Style(
							s.Width(28),
							s.Height(28),
							s.Radius(4),
							s.BorderWidth(1),
							s.Background(bgAnim.Get),
							s.BorderColor(borderAnim.Get),
						).Role(n.RoleToggleButton).Checked(isSelected).Label("周" + name).Disabled(busyFn)
						button.Children(func() {
							n.Text(name).Style(s.FontSize(configurationValueSize), s.TextColor(inkAnim.Get))
						})
						button.OnClick(func() {
							if slices.Contains(draft.task.Rule.Days, day) {
								draft.task.Rule.Days = slices.DeleteFunc(draft.task.Rule.Days, func(d time.Weekday) bool { return d == day })
							} else {
								draft.task.Rule.Days = append(draft.task.Rule.Days, day)
							}
							v.bump(v.signals().schedulesRev)
						})
					}
				})
			})
		})
	})
}

func (v *View) schedulePrompt(t *n.Theme, g *schedulePageState, draft *scheduleDraft) {
	busyFn := func() bool {
		v.signals().schedulesRev.Get()
		return g.busy
	}
	fieldFeedback(n.Column().Key("schedule-prompt").Style(s.Width(s.Fill), s.Padding(8), s.Gap(4), s.Radius(16), s.Background(schedulePromptSurface))).Children(func() {
		n.Show(func() bool {
			v.signals().schedulesRev.Get()
			return draft.git.Applicable || draft.task.Git.Branch != "" || draft.task.Git.NewWorktree
		}, func() {
			n.Row().Key("schedule-git").Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
				n.Show(func() bool {
					v.signals().schedulesRev.Get()
					return draft.git.Applicable || draft.task.Git.Branch != ""
				}, func() {
					trigger := scheduleComposerControlDyn(t, "分支", func() string {
						v.signals().schedulesRev.Get()
						if draft.task.Git.Branch == "" {
							return "当前分支"
						}
						return draft.task.Git.Branch
					}, branchIcon, busyFn).Style(s.MaxWidth(230))
					v.choiceMenuDyn(t, "schedule-branch", trigger, func() []menuChoice {
						v.signals().schedulesRev.Get()
						choices := []menuChoice{{id: "current", name: "当前分支", checked: draft.task.Git.Branch == "", choose: func() {
							draft.task.Git.Branch = ""
							v.bump(v.signals().schedulesRev)
						}}}
						for _, branch := range draft.git.Branches {
							branch := branch
							choices = append(choices, menuChoice{id: branch, name: branch, checked: branch == draft.task.Git.Branch, choose: func() {
								draft.task.Git.Branch = branch
								v.bump(v.signals().schedulesRev)
							}})
						}
						return choices
					})
				})
				n.Show(func() bool {
					v.signals().schedulesRev.Get()
					return draft.git.Applicable || draft.task.Git.NewWorktree
				}, func() {
					wtSig := v.boolSignal("schedule-worktree:"+draft.task.ID, &draft.task.Git.NewWorktree)
					configurationCheckbox(wtSig, "新建 worktree", n.Font{Family: t.Font, Size: configurationValueSize, Weight: 400}).Disabled(busyFn)
				})
			})
		})
		textSig := v.stringSignal("schedule-text:"+draft.task.ID, &draft.task.Text)
		configurationTextArea(textSig).Lines(4, 10).Placeholder("描述每次运行时要执行的任务…").Style(s.FontSize(14), s.FixedLineHeight(22), s.Padding(4, 8), s.Background(s.Transparent), s.BorderWidth(0), s.BorderColor(s.Transparent), s.PlaceholderColor(colorSubtle)).Label("每次运行的提示词").Disabled(busyFn)
		n.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
			v.scheduleRunOptions(t, g, draft)
		})
	})
}

func scheduleComposerControl(t *n.Theme, action, value string, icon *n.SVG, disabled bool) n.Element {
	return scheduleComposerControlDyn(t, action, func() string { return value }, icon, func() bool { return disabled })
}

func scheduleComposerControlDyn(t *n.Theme, action string, value func() string, icon *n.SVG, disabled func() bool) n.Element {
	font := n.Font{Family: t.Font, Size: configurationValueSize, Weight: 400}
	return control().Style(s.Height(configurationControlHeight), s.MinWidth(0), s.Padding(0, 8, 0, 8), s.Radius(6)).
		Label(action).Description(value).Tooltip(value).Disabled(disabled).Children(func() {
		n.Row().Style(s.Gap(5), s.MinWidth(0), s.Align(s.Baseline)).Children(func() {
			inlineSymbol(icon, n.Untrack(value), font, 14, s.Palette.TextMuted).Style(s.NoShrink(true))
			n.Text(value).Style(s.FontSize(font.Size), s.FixedLineHeight(configurationTextLine), s.MinWidth(0), s.Shrink(1), s.SingleLine(true), s.Ellipsis("…"), s.TextColor(s.Palette.TextMuted))
			inlineSymbol(chevron, n.Untrack(value), font, 12, s.Palette.TextMuted).Style(s.NoShrink(true))
		})
	})
}

func (v *View) scheduleRunOptions(t *n.Theme, g *schedulePageState, draft *scheduleDraft) {
	c := n.Current()
	size := c.Size()
	permTrigger := scheduleComposerControlDyn(t, "权限", func() string {
		v.signals().schedulesRev.Get()
		v.signals().devicesRev.Get()
		ready := v.scheduleReadiness(draft.task)
		return schedulePermission(draft.task.Config.Permission, ready)
	}, shieldIcon, func() bool {
		v.signals().schedulesRev.Get()
		v.signals().devicesRev.Get()
		ready := v.scheduleReadiness(draft.task)
		return g.busy || len(ready.Permissions) == 0
	}).Key("schedule-permission-trigger").Style(s.MaxWidth(156))
	v.choiceMenuDyn(t, "schedule-permission", permTrigger, func() []menuChoice {
		v.signals().schedulesRev.Get()
		v.signals().devicesRev.Get()
		ready := v.scheduleReadiness(draft.task)
		var permissions []menuChoice
		for _, id := range ready.Permissions {
			id := id
			permissions = append(permissions, menuChoice{id: id, name: schedulePermission(id, ready), checked: id == draft.task.Config.Permission,
				choose: func() {
					draft.task.Config.Permission = id
					v.bump(v.signals().schedulesRev)
				}})
		}
		return permissions
	})
	n.Spacer().Style(s.Grow(1))

	openSig := v.menuOpenSignal("schedule-run-menu")
	phaseSig := n.NewSignal(draft.runMenu)
	n.Watch(openSig.Get, func(on, _ bool) {
		if !on {
			draft.runMenu = runMenuClosed
			phaseSig.Set(runMenuClosed)
		}
	})

	computeRunState := func() (descriptor domain.HarnessDescriptor, modelLabel, summary string, agents, models, efforts []menuChoice) {
		ready := v.scheduleReadiness(draft.task)
		if len(ready.Harnesses) > 1 {
			for _, agent := range ready.Harnesses {
				agent := agent
				agents = append(agents, menuChoice{id: agent.ID, name: agent.Name, checked: agent.ID == draft.task.HarnessID,
					disabled: agent.State != domain.RuntimeReady, choose: func() {
						draft.task.HarnessID = agent.ID
						draft.task.Config = scheduleDefaultConfig(v.scheduleReadiness(draft.task))
						v.bump(v.signals().schedulesRev)
					}})
			}
		}
		modelLabel = draft.task.Config.Model
		if modelLabel == "" {
			modelLabel = "选择模型"
		}
		for _, model := range ready.Models {
			model := model
			name := model.Name
			if name == "" {
				name = model.ID
			}
			active := model.ID == draft.task.Config.Model
			if active {
				modelLabel = name
				for _, effort := range model.Efforts {
					effort := effort
					efforts = append(efforts, menuChoice{id: effort, name: effort, checked: effort == draft.task.Config.Effort,
						choose: func() {
							draft.task.Config.Effort = effort
							v.bump(v.signals().schedulesRev)
						}})
				}
			}
			models = append(models, menuChoice{id: model.ID, name: name, checked: active, choose: func() {
				draft.task.Config.Model, draft.task.Config.Effort = model.ID, model.DefaultEffort
				v.bump(v.signals().schedulesRev)
			}})
		}
		descriptor = ready.Descriptor()
		summary = modelLabel
		if draft.task.Config.Effort != "" {
			summary += " · " + draft.task.Config.Effort
		}
		return
	}

	initDesc, _, _, _, _, _ := computeRunState()
	trigger := scheduleComposerControlDyn(t, "运行配置", func() string {
		v.signals().schedulesRev.Get()
		v.signals().devicesRev.Get()
		_, _, summary, _, _, _ := computeRunState()
		return summary
	}, harnessIcon(initDesc), func() bool {
		v.signals().schedulesRev.Get()
		v.signals().devicesRev.Get()
		_, _, _, agents, models, _ := computeRunState()
		return g.busy || len(models) == 0 && len(agents) == 0
	}).Key("schedule-run-trigger").Style(s.MaxWidth(300))

	trigger.OnClick(func() {
		next := !openSig.Peek()
		openSig.Set(next)
		if next {
			draft.runMenu = runMenuMain
			phaseSig.Set(runMenuMain)
		} else {
			draft.runMenu = runMenuClosed
			phaseSig.Set(runMenuClosed)
		}
	})

	popover(trigger, openSig, func(panel n.Element) {
		compactMenuSurface(panel, t).Key("schedule-run-popover").Style(s.Width(240), s.Padding(4)).Label("定时任务运行配置").Role(n.RoleMenu).Children(func() {
			selectedPhase := func() (string, int) {
				phase := phaseSig.Get()
				depth := 1
				if phase == runMenuMain {
					depth = 0
				}
				return strconv.Itoa(int(phase)), depth
			}
			configurationTabPanel(selectedPhase, configurationPanelFit, func(_ string) {
				n.DynamicOn(func() [3]uint64 {
					return [3]uint64{v.signals().schedulesRev.Get(), v.signals().devicesRev.Get(), uint64(phaseSig.Get())}
				}, func(_ [3]uint64) {
					descriptor, modelLabel, _, agents, models, efforts := computeRunState()
					phase := phaseSig.Peek()
					if phase == runMenuMain {
						if len(agents) > 0 {
							settingRow("Agent", descriptor.Name+" ›").AutoFocus().OnClick(func() {
								draft.runMenu = runMenuHarnesses
								phaseSig.Set(runMenuHarnesses)
							})
						}
						model := settingRow("模型", modelLabel+" ›").Disabled(len(models) == 0)
						if len(agents) == 0 {
							model.AutoFocus()
						}
						model.OnClick(func() {
							draft.runMenu = runMenuModels
							phaseSig.Set(runMenuModels)
						})
						if len(efforts) > 0 {
							settingRow("推理强度", draft.task.Config.Effort+" ›").OnClick(func() {
								draft.runMenu = runMenuEfforts
								phaseSig.Set(runMenuEfforts)
							})
						}
						return
					}
					options := models
					switch phase {
					case runMenuHarnesses:
						options = agents
					case runMenuEfforts:
						options = efforts
					}
					ghost("‹  返回").Style(s.Width(s.Fill)).OnClick(func() {
						draft.runMenu = runMenuMain
						phaseSig.Set(runMenuMain)
					})
					n.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(func() s.Length { return s.Px(min(300, max(0, size.Get().Height-76))) })).Children(func() {
						n.Column().Style(s.Width(s.Fill)).FocusGroup(n.Vertical).Children(func() {
							focusNext := true
							for _, option := range options {
								option := option
								row := settingRow(option.name, "").Key("opt:" + option.id).Role(n.RoleMenuItemRadio).
									Checked(option.checked).Disabled(option.disabled).TooltipTruncated()
								if option.checked {
									row.Style(s.Background(colorMenuSelection))
								}
								if focusNext && !option.disabled {
									row.AutoFocus()
									focusNext = false
								}
								row.OnClick(func() {
									option.choose()
									draft.runMenu = runMenuMain
									phaseSig.Set(runMenuMain)
								})
							}
						})
					})
				})
			}, false).Key("schedule-run-panel")
		})
	}, n.Placement{Side: n.SideTop, Align: s.End})
}

func (v *View) saveSchedule(g *schedulePageState, source scheduleConnection, input domain.Schedule, edited bool) {
	v.scheduleCommand(g, source, "schedule.save", input, func(body json.RawMessage) {
		saved, err := decodeSchedule(body, input)
		if err != nil {
			g.message = err.Error()
			return
		}
		cache := g.sources[source.key]
		if cache == nil {
			cache = &scheduleSource{device: source.device, epoch: source.epoch}
			g.sources[source.key] = cache
		}
		row := saved
		row.Text = ""
		i := slices.IndexFunc(cache.tasks, func(task domain.Schedule) bool { return task.ID == saved.ID })
		if i < 0 {
			cache.tasks = append(cache.tasks, row)
		} else {
			row.Latest = cache.tasks[i].Latest
			cache.tasks[i] = row
		}
		if edited {
			g.draft = nil
			g.pick(scheduleIdentity(saved))
		} else if g.detail.Schedule.ID == saved.ID {
			g.detail.Schedule = saved
		}
	})
}
