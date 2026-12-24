package ui

import (
	"encoding/json"
	"github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
	"slices"
	"strings"
	"time"
)

type deviceAgentEditor struct {
	signInMethod            domain.SignInMethod
	setup                   bool
	tab                     string
	workerMinor             int
	options                 map[string]domain.RuntimeOptions
	optionSupport           map[string]bool
	draft                   runtimeOptionDraft
	effortDrafts            map[string]*app.ProfileEffortDraft
	effortModel             string
	effortError             string
	contextWindowDrafts     map[string]*app.ProfileContextWindowDraft
	contextWindowError      string
	profileAnchor           string
	deletingProfileID       string
	revealProfile           bool
	focusProfileEntry       bool
	epoch                   string
	catalog                 []domain.HarnessInfo
	paths                   map[string]string
	openID                  string
	pageID                  string
	path                    string
	loading, busy, readOnly bool
	error                   string
}

func agentEditor(catalog []domain.HarnessInfo) *deviceAgentEditor {
	e := &deviceAgentEditor{catalog: append([]domain.HarnessInfo(nil), catalog...), paths: map[string]string{}, options: map[string]domain.RuntimeOptions{}, optionSupport: map[string]bool{}}
	for _, info := range catalog {
		if info.Installation != nil {
			e.paths[info.ID] = info.Installation.Override
			e.options[info.ID] = info.Installation.Options
			support := info.Installation.OptionsSupported
			e.optionSupport[info.ID] = support.Arguments || support.Directory || support.Environment || support.Instructions || support.TitleModel
		}
	}
	return e
}
func (e *deviceAgentEditor) input() protocol.DeviceAgents {
	in := protocol.DeviceAgents{Agents: []protocol.RuntimeConfiguration{}}
	for _, info := range e.catalog {
		if info.Configured && info.Profile == nil && !info.IsCustomProfileProvider() {
			entry := protocol.RuntimeConfiguration{HarnessID: info.ID, Executable: e.paths[info.ID]}
			if e.optionSupport[info.ID] {
				options := e.options[info.ID]
				entry.Options = &options
			}
			in.Agents = append(in.Agents, entry)
		}
	}
	return in
}
func (v *View) deviceAgents(t *n.Theme, key string, state *app.DeviceState, e **deviceAgentEditor) {
	scope := n.Column().Style(style.Width(style.Fill))
	v.syncDeviceAgents(key, state, e)
	editor := *e
	scope.Children(func() {
		n.Column().Style(style.Width(style.Fill), style.Gap(4)).Children(func() {
			if state.WorkerMinor >= protocol.AgentProfileMinor {
				v.deviceProfileRows(t, key, state.Connected, editor)
				return
			}
			v.agentRows(t, key, state.Connected, editor, false, func() { v.saveDeviceAgents(key, state, editor) })
			if !slices.ContainsFunc(editor.catalog, func(info domain.HarnessInfo) bool { return !info.IsCustomProfileProvider() }) {
				label := "暂无 Agent"
				if editor.loading {
					label = "正在检测…"
				}
				n.Text(label).Style(style.FontSize(configurationValueSize), style.FixedLineHeight(configurationTextLine), style.TextColor(style.Palette.TextMuted), style.Padding((configurationRowHeight-configurationTextLine)/2, 0, (configurationRowHeight-configurationTextLine)/2, 0))
			}
			if state.WorkerMinor < 16 && state.Connected {
				n.Text("更新执行服务后可管理 Agent").Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted))
			} else if state.Connected && state.WorkerMinor >= 16 && state.WorkerMinor < protocol.AgentProfileMinor {
				n.Text("更新此设备的执行服务后，可按 Profile 管理多套 Agent 账号与 API 配置。").Style(style.FontSize(11), style.FixedLineHeight(18), style.TextColor(style.Palette.TextMuted), style.Margin(8, 0, 0, 0))
			}
		})
	})
}

func hasDeviceSystemProfile(info domain.HarnessInfo, workerMinor int) bool {
	if workerMinor >= protocol.SystemProfileLifecycleMinor {
		return info.HasExplicitSystemProfile()
	}
	return info.HasSystemProfile()
}

func canDeleteDeviceProfile(info domain.HarnessInfo, workerMinor int) bool {
	if info.Profile != nil {
		return workerMinor >= protocol.ProfileDeleteMinor
	}
	return info.HasExplicitSystemProfile() && workerMinor >= protocol.SystemProfileLifecycleMinor
}

func (v *View) showProfileUpdate(e *deviceAgentEditor) {
	e.pageID = ""
	v.stringSignal("device-tab", &v.deviceTab).Set("settings")
	v.bump(v.signals().devicesRev)
	v.Sync()
}

func (v *View) deviceProfileRows(t *n.Theme, key string, connected bool, e *deviceAgentEditor) {
	c := n.Current()
	font := n.Font{Family: t.Font, Size: 14, Weight: 500}
	workerMinor := v.deviceState(key).WorkerMinor
	e.workerMinor = workerMinor
	count := 0
	for _, info := range e.catalog {
		info := info
		if info.Profile == nil && !hasDeviceSystemProfile(info, workerMinor) {
			continue
		}
		count++
		name := info.Name
		detail := runtimeSetupLabel(info, connected)
		if profile := info.Profile; profile != nil {
			provider := profile.HarnessID
			for _, agent := range e.catalog {
				if agent.ID == provider {
					provider = agent.Name
					break
				}
			}
			mode := profileModeLabel(profile.Mode)
			if info.Installation != nil && info.Installation.APIKeyOnly {
				mode = "API Key"
			}
			detail = provider + " · " + mode
			if domain.IsCustomAgent(profile.HarnessID) {
				detail = customAPILabel(profile.HarnessID) + " · " + customRuntimeName(profile.HarnessID)
			}
			if profileModelsPending(info) {
				detail += " · 模型待确认"
			} else if !profile.Authorized || info.State != domain.RuntimeReady || !connected {
				detail += " · " + runtimeSetupLabel(info, connected)
			}
		}
		if e.deletingProfileID == info.ID && canDeleteDeviceProfile(info, workerMinor) {
			confirmHint := "将移除此 Profile 的隔离配置目录，历史会话保留。"
			if info.Profile == nil {
				confirmHint = "仅从 Shioji 移除，不会删除本机原生配置与登录态。"
			}
			n.Shortcut(0, n.KeyEscape, func() {
				if !e.busy && e.deletingProfileID == info.ID {
					e.deletingProfileID = ""
					v.bump(v.signals().devicesRev)
				}
			})
			n.Row().Key("delete-"+info.ID).Style(style.Width(style.Fill), style.Height(56), style.Padding(0, configurationHoverInset, 0, configurationHoverInset), style.Gap(8), style.Align(style.Center)).Children(func() {
				n.Row().Style(style.Grow(1), style.MinWidth(0), style.Gap(8), style.Align(style.Center)).Children(func() {
					if strings.HasPrefix(info.Icon, domain.ProfilePNGPrefix) {
						profileIconView(info.Icon, 22, style.Palette.TextMuted)
					} else {
						renderColoredHarnessIcon(t, info.Icon, 22)
					}
					n.Column().Style(style.Grow(1), style.MinWidth(0)).Children(func() {
						n.Text("确认删除「"+name+"」？").Style(style.FontSize(font.Size), style.FontWeight(style.Weight(font.Weight)), style.FixedLineHeight(20), style.SingleLine(true), style.Ellipsis("…"))
						n.Text(confirmHint).Style(style.FontSize(12), style.FixedLineHeight(16), style.SingleLine(true), style.Ellipsis("…"), style.TextColor(style.Palette.TextMuted)).TooltipTruncated()
					})
				})
				configurationAction("取消").Disabled(e.busy).OnClick(func() {
					e.deletingProfileID = ""
					v.bump(v.signals().devicesRev)
				})
				configurationAction("确认删除").Style(style.MarginEnd(-configurationHoverInset), style.TextColor(style.Palette.Danger)).Label("确认删除 Profile").Disabled(!connected || e.busy).OnClick(func() {
					v.deleteDeviceProfile(key, v.deviceState(key), e, info, nil)
				})
			})
			deviceDivider()
			continue
		}
		button := control(6).Key("profile:"+info.ID).Style(style.Width(style.Fill), style.Height(56), style.Padding(0, configurationHoverInset, 0, configurationHoverInset), style.Gap(8), style.Align(style.Center)).Label("打开 " + name + " 配置")
		button.Children(func() {
			n.Row().Style(style.Grow(1), style.MinWidth(0), style.Gap(8), style.Align(style.Center)).Children(func() {
				if strings.HasPrefix(info.Icon, domain.ProfilePNGPrefix) {
					profileIconView(info.Icon, 22, style.Palette.TextMuted)
				} else {
					renderColoredHarnessIcon(t, info.Icon, 22)
				}
				n.Column().Style(style.Grow(1), style.MinWidth(0)).Children(func() {
					n.Row().Style(style.Gap(6), style.Align(style.Baseline)).Children(func() {
						n.Text(name).Style(style.FontSize(font.Size), style.FontWeight(style.Weight(font.Weight)), style.FixedLineHeight(20), style.SingleLine(true), style.MinWidth(0), style.Shrink(1)).TooltipTruncated()
						systemProfileBadge(info)
					})
					n.Text(detail).Style(style.FontSize(12), style.FixedLineHeight(16), style.SingleLine(true), style.TextColor(style.Palette.TextMuted)).TooltipTruncated()
				})
			})
			n.Row().Style(style.Width(toolbarActionSize), style.Height(toolbarActionSize), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
				n.Icon(disclosureRight).Style(style.Width(profileChevronSize), style.Height(profileChevronSize), style.TextColor(style.Palette.TextMuted))
			})
		})
		if e.profileAnchor == info.ID && e.revealProfile {
			e.revealProfile = false
			button.AutoFocus()
			c.Post(func() {
				button.ScrollIntoView(n.ScrollIntoViewOptions{})
			})
		}
		button.ContextMenu(func(menu *n.Menu) {
			if info.Profile != nil && domain.IsCustomAgent(info.Profile.HarnessID) && workerMinor >= protocol.ProfileEditMinor {
				menu.Item("编辑 Profile").Disabled(!connected || e.busy).OnClick(func() { v.openCustomProfileEdit(key, e, info.ID) })
			}
			if !canDeleteDeviceProfile(info, workerMinor) {
				menu.Item("删除 Profile 需更新执行服务…").OnClick(func() { v.showProfileUpdate(e) })
				return
			}
			menu.Item("删除 Profile").Disabled(!connected || e.busy).OnClick(func() {
				e.profileAnchor = ""
				e.deletingProfileID = info.ID
				v.bump(v.signals().devicesRev)
			})
		})
		button.OnClick(func() {
			e.profileAnchor = ""
			e.deletingProfileID = ""
			if v.canContinueDeviceProfile(key, info) {
				v.openDeviceProfile(key, &info)
			} else {
				if e.openID != info.ID {
					e.edit(info)
				}
				e.pageID = info.ID
			}
			v.bump(v.signals().devicesRev)
			v.Sync()
		})
		deviceDivider()
	}
	if count == 0 {
		deviceProfileEmpty(t, connected, e)
		return
	}
	if e.error != "" {
		n.Column().Key("profiles-error").Style(style.Width(style.Fill), style.Padding(8, configurationHoverInset, 0, configurationHoverInset)).Children(func() {
			configurationInlineError("", e.error, "", nil)
		})
	}
}

func deviceProfileEmpty(t *n.Theme, connected bool, e *deviceAgentEditor) {
	title, hint := "还没有 Profile", "为这台设备添加系统配置、账号授权或自定义 API。"
	switch {
	case !connected:
		title, hint = "设备未连接", "连接后查看这台设备的 Profile。"
	case e.loading:
		title, hint = "正在读取 Profile…", ""
	case e.error != "":
		title, hint = "无法读取 Profile", e.error
	case len(deviceProfileProviders(e)) == 0:
		hint = "在这台设备安装支持的 Agent 后，前往设备设置重新检测。"
	}
	n.Column().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(4), style.Padding(configurationSubpageHeaderGap, configurationHoverInset, configurationSectionGap, configurationHoverInset)).
		Children(func() {
			n.Icon(toolLockIcon).Style(style.Width(28), style.Height(28), style.TextColor(style.Palette.TextMuted), style.Margin(0, 0, 4, 0)).IgnoreInput(true).Role(n.RoleNone)
			n.Text(title).Style(style.FontSize(configurationSectionSize), style.FontWeight(500), style.FixedLineHeight(configurationTextLine))
			if hint != "" {
				n.Text(hint).Style(style.Width(style.Fill), style.MaxWidth(360), style.FontSize(configurationLabelSize), style.FixedLineHeight(configurationTextLine), style.TextAlign(style.Center), style.TextColor(style.Palette.TextMuted))
			}
		})
}

func (v *View) syncDeviceAgents(key string, state *app.DeviceState, e **deviceAgentEditor) {
	if state.Connected && state.ConnectionEpoch != (*e).epoch {
		editor := agentEditor(state.Readiness.Harnesses)
		editor.epoch = state.ConnectionEpoch
		*e = editor
		editor.readOnly = state.WorkerMinor < 16
		if state.WorkerMinor < 16 {
			for i := range editor.catalog {
				editor.catalog[i].Configured = true
			}
		} else {
			v.loadDeviceAgents(key, state, editor)
		}
	}
	if !(*e).busy && !(*e).loading && state.ConnectionEpoch == (*e).epoch {
		authoritative := map[string]domain.HarnessInfo{}
		for _, info := range state.Readiness.Harnesses {
			authoritative[info.ID] = info
		}
		for i := range (*e).catalog {
			old := &(*e).catalog[i]
			if next, ok := authoritative[old.ID]; ok {
				delete(authoritative, old.ID)
				next.Configured = true
				if (*e).openID == old.ID && old.ModelRefresh != nil && next.ModelRefresh == nil && (*e).error == old.ModelRefresh.Message {
					(*e).error = ""
				}
				*old = next
				if (*e).openID != next.ID && next.Installation != nil {
					(*e).paths[next.ID] = next.Installation.Override
					(*e).options[next.ID] = next.Installation.Options
				}
			} else if state.WorkerMinor >= 16 {
				old.Configured = false
			}
		}
		for _, info := range state.Readiness.Harnesses {
			if _, added := authoritative[info.ID]; added {
				(*e).refresh([]domain.HarnessInfo{info})
			}
		}
	}

}

func (v *View) loadDeviceAgents(key string, state *app.DeviceState, e *deviceAgentEditor) {
	e.loading = true
	if !v.do(app.Job{ConnectionID: key, Method: "runtime.catalog", Apply: func(m *app.Model, b json.RawMessage, err error) {
		defer func() {
			v.bump(v.signals().devicesRev)
			v.Sync()
		}()
		e.loading = false
		current := m.DeviceStates[key]
		if current == nil || current.ConnectionEpoch != e.epoch {
			return
		}
		if err != nil {
			e.error = err.Error()
			return
		}
		var catalog domain.Readiness
		if err = json.Unmarshal(b, &catalog); err != nil {
			e.error = "设备返回的 Agent 列表无效"
			return
		}
		next := agentEditor(catalog.Harnesses)
		e.catalog, e.paths, e.options, e.optionSupport = next.catalog, next.paths, next.options, next.optionSupport
	}}) {
		e.loading = false
		e.error = "设备操作繁忙，请重试"
		v.bump(v.signals().devicesRev)
	}
}

func (v *View) deviceAgentPage(t *n.Theme, key, deviceName string, state *app.DeviceState, e *deviceAgentEditor, info domain.HarnessInfo) {
	c := n.Current()
	size := c.Size()
	header := n.Column().Key("agent-header").Style(
		style.Width(style.Fill),
		style.Height(func() style.Length {
			if size.Get().Width < 900 {
				return style.Px(88)
			}
			return style.Px(104)
		}),
		style.PaddingTop(func() float32 {
			if size.Get().Width < 900 {
				return mainWindowTopInset
			}
			return mainPageTopInset
		}),
		style.PaddingRight(configurationInset),
		style.PaddingBottom(12),
		style.PaddingLeft(configurationInset),
	).DragWindow()
	header.Children(func() {
		n.Column().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
			backName, backLabel := deviceName, "返回 Agent 列表"
			if v.skillReturn != nil && v.skillReturn.editor == e {
				backName = v.skillReturn.workspace.Workspace.Name
				backLabel = v.skillReturn.backLabel()
				if v.skillReturn.workspace.HookSession.ID != "" {
					backName = "会话 Hooks"
				}
			}
			back := control(5).Style(
				style.Height(28),
				style.MaxWidth(400),
				style.AlignSelf(style.Start),
				style.Justify(style.Start),
				style.Padding(0, 4, 0, 4),
				style.MarginStart(func() float32 {
					if size.Get().Width < 900 {
						return 60
					}
					return -4
				}),
			).Label(backLabel).Description(backName).Disabled(func() bool {
				v.signals().devicesRev.Get()
				return e.busy
			})
			back.Children(func() {
				inlineIconText(deviceBackIcon, backName, n.Font{Family: t.Font, Size: configurationValueSize, Weight: 400}, 12, 4, style.Palette.TextMuted).Style(style.Shrink(1)).TooltipTruncated()
			})
			back.OnClick(func() {
				if v.skillReturn != nil && v.skillReturn.editor == e {
					v.returnSkillWorkspace()
				} else {
					e.pageID = ""
				}
				v.bump(v.signals().devicesRev)
				v.Sync()
			})
			n.Row().Style(style.Width(style.Fill), style.Height(32), style.Gap(16), style.Align(style.Baseline)).Children(func() {
				n.Row().Style(style.Grow(1), style.MinWidth(0), style.Gap(8), style.Align(style.Center)).Children(func() {
					if strings.HasPrefix(info.Icon, domain.ProfilePNGPrefix) {
						profileIconView(info.Icon, 22, style.Palette.Text)
					} else {
						renderColoredHarnessIcon(t, info.Icon, 22)
					}
					n.Text(info.Name).Style(style.FontSize(configurationTitleSize), style.FixedLineHeight(configurationTitleLine), style.SingleLine(true), style.MinWidth(0), style.Shrink(1)).TooltipTruncated()
					systemProfileBadge(info)
				})
				statusFn := func() string {
					v.signals().devicesRev.Get()
					curState := v.deviceState(key)
					curInfo := info
					for _, candidate := range e.catalog {
						if candidate.ID == info.ID {
							curInfo = candidate
							break
						}
					}
					return runtimeSetupLabel(curInfo, curState.Connected)
				}
				status := n.Untrack(statusFn)
				titleCenter := inlineFontMetrics(info.Name, n.Font{Family: t.Font, Size: configurationTitleSize, Weight: 400}).center
				statusCenter := inlineFontMetrics(status, n.Font{Family: t.Font, Size: 12, Weight: 400}).center
				n.Text(statusFn).Style(style.FontSize(12), style.FixedLineHeight(20), style.SingleLine(true), style.TextColor(style.Palette.TextMuted), style.Y(statusCenter-titleCenter)).ContentTransition(n.ContentTransition{Animation: motionAnimation(160 * time.Millisecond)})
			})
		})
	})
	n.Column().Key("agent-content").Style(style.Width(style.Fill), style.Height(style.Fill), style.Grow(1), style.Padding(0, configurationInset-configurationHoverInset, configurationSectionGap, configurationInset-configurationHoverInset)).Children(func() {
		n.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Grow(1)).Children(func() {
			v.agentConfiguration(t, key, state.Connected, e, info, false, func() { v.saveDeviceAgents(key, state, e) })
			frame := n.Column().Key("agent-error").Style(style.Width(style.Fill), style.Padding(0, configurationHoverInset, 0, configurationHoverInset), style.Overflow(style.Clip))
			message := n.NewSignal(e.error)
			n.Watch(func() string {
				v.signals().devicesRev.Get()
				return e.error
			}, func(msg, _ string) {
				if msg != "" {
					message.Set(msg)
				}
			})
			animatedContentHeight(frame, func() bool {
				v.signals().devicesRev.Get()
				return e.error != ""
			}, 180*time.Millisecond, func() {
				n.DynamicOn(message.Get, func(msg string) {
					if msg != "" {
						n.Column().Style(style.Width(style.Fill), style.Padding(10, 0, 0, 0)).Children(func() {
							configurationInlineError("", msg, "", nil)
						})
					}
				})
			})
		})
	})
}

func (v *View) saveDeviceAgents(key string, state *app.DeviceState, e *deviceAgentEditor) {
	e.busy = true
	e.error = ""
	v.bump(v.signals().devicesRev)
	if !v.do(app.Job{ConnectionID: key, Method: "runtime.agents", Input: e.input(), Apply: func(m *app.Model, b json.RawMessage, err error) {
		defer func() {
			v.bump(v.signals().devicesRev)
			v.Sync()
		}()
		e.busy = false
		current := m.DeviceStates[key]
		if current == nil || current.ConnectionEpoch != e.epoch {
			return
		}
		if err != nil {
			e.error = err.Error()
			v.loadDeviceAgents(key, current, e)
			return
		}
		var result protocol.AgentSetupResult
		if err = json.Unmarshal(b, &result); err != nil {
			e.error = "设备返回的配置结果无效"
			return
		}
		if !result.Ready {
			e.error = result.Error
			for _, info := range result.Catalog {
				for i := range e.catalog {
					if e.catalog[i].ID == info.ID {
						e.catalog[i].Installation = info.Installation
						e.catalog[i].State = info.State
						e.catalog[i].Configured = info.Configured
					}
				}
			}
			return
		}
		next := agentEditor(result.Catalog)
		e.catalog, e.paths, e.options, e.optionSupport = next.catalog, next.paths, next.options, next.optionSupport
		current.Readiness = result.Readiness
		m.RefreshDevices()
	}}) {
		e.busy = false
		e.error = "设备操作繁忙，请重试"
		v.bump(v.signals().devicesRev)
	}
}
func (v *View) agentRows(t *n.Theme, key string, connected bool, e *deviceAgentEditor, onboarding bool, save func()) {
	c := n.Current()
	for i := range e.catalog {
		info := &e.catalog[i]
		if info.IsCustomProfileProvider() {
			continue
		}
		infoVal := *info
		n.Column().Key(info.ID).Style(style.Width(style.Fill)).Children(func() {
			headerAttrs := []style.Attr{style.Width(style.Fill), style.Height(56), style.Padding(0, 8, 0, 8), style.Gap(8), style.Align(style.Center), style.Radius(6)}
			anchored := info.ID == e.profileAnchor
			if anchored {
				headerAttrs = append(headerAttrs, style.Background(style.Palette.SurfacePressed))
			}
			header := n.Row().Style(headerAttrs...)
			controlFeedback(header, 6)
			header.Children(func() {
				toggle := func() {
					e.profileAnchor = ""
					if !onboarding && v.canContinueDeviceProfile(key, *info) {
						v.openDeviceProfile(key, info)
						v.bump(v.signals().devicesRev)
						v.Sync()
						return
					}
					if e.openID != info.ID {
						e.edit(*info)
					}
					e.pageID = info.ID
					v.bump(v.signals().devicesRev, v.signals().welcomeRev)
					v.Sync()
				}
				button := n.ButtonBase().Style(style.Background(style.Transparent), style.Grow(1), style.Height(56), style.Padding(10, 0)).Label("配置 " + info.Name + " 路径").Disabled(info.Installation == nil).Children(func() {
					n.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
						renderColoredHarnessIcon(t, info.Icon, 22)
						n.Column().Style(style.Grow(1), style.MinWidth(0)).Children(func() {
							n.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Baseline)).Children(func() {
								n.Text(info.Name).Style(style.FontSize(14), style.FontWeight(500), style.FixedLineHeight(20), style.SingleLine(true), style.MinWidth(0), style.Shrink(1)).TooltipTruncated()
								systemProfileBadge(*info)
							})
							label := runtimeSetupLabel(*info, connected)
							if key == "local" && !connected {
								label = "状态待核对"
							}
							if connected && info.Profile != nil {
								if profileModelsPending(*info) {
									label = "模型待确认"
								} else if info.Profile.Mode == domain.AgentProfileAPI && label == "需要登录" {
									label = "待连接"
								}
							}
							if !info.Configured {
								label = "未启用"
							}
							if onboarding && info.State == "" {
								label = "自动检测"
							}
							n.Text(label).Style(style.FontSize(12), style.FixedLineHeight(16), style.TextColor(style.Palette.TextMuted)).ContentTransition(n.ContentTransition{Animation: motionAnimation(160 * time.Millisecond)})
						})
					})
				})
				if anchored && e.revealProfile {
					e.revealProfile = false
					button.AutoFocus()
					c.Post(func() {
						button.ScrollIntoView(n.ScrollIntoViewOptions{})
					})
				}
				button.OnClick(func() {
					toggle()
				})
				enabledSig := n.NewSignal(info.Configured)
				configurationSwitch(enabledSig).Label("启用 " + infoVal.Name).Disabled(e.readOnly || !connected || e.busy || e.loading || v.Controller == nil).OnChange(func() {
					enabled := enabledSig.Peek()
					if info.Profile == nil {
						info.Configured = enabled
					}
					if !onboarding {
						if info.Profile != nil {
							v.setDeviceProfileEnabled(key, e, info.ID, enabled)
						} else {
							save()
						}
					} else {
						v.bump(v.signals().welcomeRev, v.signals().devicesRev)
					}
				})
				arrow := n.ButtonBase().Style(style.Width(28), style.Height(28), style.Align(style.Center), style.Justify(style.Center)).Label("打开 " + info.Name + " 配置").Disabled(info.Installation == nil).Children(func() {
					n.Icon(disclosureRight).Style(style.Width(16), style.Height(16), style.TextColor(style.Palette.TextMuted))
				})
				arrow.OnClick(func() {
					toggle()
				})
			})
			deviceDivider()
		})
	}

	frame := n.Column().Key("error").Style(style.Width(style.Fill), style.Overflow(style.Clip))
	message := n.NewSignal(e.error)
	n.Watch(func() string {
		v.signals().devicesRev.Get()
		v.signals().welcomeRev.Get()
		return e.error
	}, func(msg, _ string) {
		if msg != "" {
			message.Set(msg)
		}
	})
	animatedContentHeight(frame, func() bool {
		v.signals().devicesRev.Get()
		v.signals().welcomeRev.Get()
		return e.error != ""
	}, 180*time.Millisecond, func() {
		n.DynamicOn(message.Get, func(msg string) {
			if msg != "" {
				n.Text(msg).Style(style.Width(style.Fill), style.FontSize(12), style.FixedLineHeight(18), style.TextColor(style.Palette.TextMuted)).ContentTransition(n.ContentTransition{Animation: motionAnimation(160 * time.Millisecond)})
			}
		})
	})
}

func (v *View) saveAgentRuntimeSettings(key string, e *deviceAgentEditor, in protocol.RuntimeConfiguration) {
	e.busy = true
	e.error = ""
	v.bump(v.signals().devicesRev)
	id := in.HarnessID
	if !v.do(app.Job{ConnectionID: key, Method: "runtime.configure", Input: in, Apply: func(m *app.Model, b json.RawMessage, err error) {
		defer func() {
			v.bump(v.signals().devicesRev)
			v.Sync()
		}()
		e.busy = false
		current := m.DeviceStates[key]
		if current == nil || current.ConnectionEpoch != e.epoch {
			return
		}
		if err != nil {
			e.error = err.Error()
			return
		}
		var ready domain.Readiness
		if json.Unmarshal(b, &ready) != nil || ready.Harnesses == nil && ready.State == "" {
			e.error = "设备返回的配置结果无效"
			return
		}
		ready.Sessions = current.Readiness.Sessions
		current.Readiness = ready
		m.RefreshDevices()
		e.paths[id] = in.Executable
		if in.Options != nil {
			e.options[id] = *in.Options
		}
		if e.openID == id && strings.TrimSpace(e.path) == in.Executable {
			e.path = in.Executable
			v.stringSignal("agent-cfg:"+key+":"+id+":path", &e.path).Set(e.path)
		}
		if !slices.ContainsFunc(ready.Harnesses, func(info domain.HarnessInfo) bool { return info.ID == id }) {
			v.loadDeviceAgents(key, current, e)
		}
	}}) {
		e.busy = false
		e.error = "设备操作繁忙，请重试"
		v.bump(v.signals().devicesRev)
	}
}

// Refresh public metadata/capabilities without replacing the user's unsaved configuration.
func (e *deviceAgentEditor) refresh(catalog []domain.HarnessInfo) {
	for _, info := range catalog {
		found := false
		for i, old := range e.catalog {
			if old.ID == info.ID {
				info.Configured = old.Configured
				e.catalog[i] = info
				found = true
				break
			}
		}
		if !found {
			e.catalog = append(e.catalog, info)
			if info.Installation != nil {
				e.paths[info.ID] = info.Installation.Override
				e.options[info.ID] = info.Installation.Options
			}
		}
		if info.Installation != nil {
			s := info.Installation.OptionsSupported
			e.optionSupport[info.ID] = s.Arguments || s.Directory || s.Environment || s.Instructions || s.TitleModel
		}
	}
}
