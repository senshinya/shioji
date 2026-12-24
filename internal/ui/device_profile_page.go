package ui

import (
	"fmt"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

func deviceProfileRow(label string, build func()) {
	configurationFormRow(label, configurationProfileForm, build)
}

func deviceProfileValue(value string) {
	n.Text(value).Style(s.Width(s.Fill), s.Padding(0, configurationFieldInset, 0, configurationFieldInset), s.FontSize(configurationValueSize), s.FixedLineHeight(configurationTextLine), s.SingleLine(true)).TooltipTruncated()
}

func (v *View) deviceProfilePage(t *n.Theme, key, device string, state *app.DeviceState, e *deviceAgentEditor, p *deviceProfileEditor) {
	c := n.Current()
	size := c.Size()
	profileRev := n.NewSignal(uint64(0))
	bumpProfile := func() {
		profileRev.Set(profileRev.Peek() + 1)
		v.bump(v.signals().devicesRev)
	}
	pageKey := "profile-page:" + key + ":" + p.info.ID
	nameSig := v.stringSignal(pageKey+":name", &p.draft.Name)

	title := "新增 Profile"
	if p.info.ID != "" && p.draft.Mode != domain.AgentProfileSystem {
		title = p.info.Name
		if p.editing {
			title = "编辑 Profile"
		}
	}
	isBusy := func() bool {
		v.signals().devicesRev.Get()
		profileRev.Get()
		op := v.agentSignIn(key, p.info.ID)
		models := p.info.Profile != nil && p.info.Profile.Authorized
		repair := p.info.CanRepairRuntime()
		active := (!models || repair) && op != nil && op.status.Phase.Active()
		return p.working || active
	}
	leaveDisabledFn := func() bool {
		return isBusy() && v.deviceState(key).Connected
	}

	n.Column().Key("profile-heading").Style(
		s.Width(s.Fill),
		s.PaddingTop(func() float32 {
			if size.Get().Width < 900 {
				return mainWindowTopInset
			}
			return mainPageTopInset
		}),
		s.PaddingRight(configurationInset),
		s.PaddingBottom(0),
		s.PaddingLeft(configurationInset),
	).DragWindow().Children(func() {
		back := configurationBackAction("Profile", "返回 Profile 列表").Style(
			s.MarginStart(func() float32 {
				if size.Get().Width < 900 {
					return 60
				}
				return -4
			}),
		).Disabled(leaveDisabledFn)
		back.OnClick(func() {
			v.returnFromDeviceProfile(e, p)
			v.bump(v.signals().devicesRev)
			v.Sync()
		})
		n.Text(title).Style(s.Padding(8, 0, 0, 0), s.FontSize(configurationTitleSize), s.FontWeight(500), s.FixedLineHeight(configurationTitleLine), s.SingleLine(true)).TooltipTruncated()
		n.Text(device).Style(s.FontSize(configurationValueSize), s.TextColor(s.Palette.TextMuted), s.FixedLineHeight(configurationTextLine), s.SingleLine(true)).TooltipTruncated()
	})

	if p.editing {
		v.customProfileEditPage(key, e, p, nameSig)
		return
	}
	n.ScrollView().Key("profile-scroll").Style(s.Width(s.Fill), s.Grow(1)).Children(func() {
		n.Column().Style(s.Width(s.Fill), s.Padding(configurationSubpageHeaderGap, configurationInset, configurationSectionGap, configurationInset)).Children(func() {
			// Only changes to this editor or its own authorization can replace inputs.
			type formState struct {
				revision, modelRequest                          uint64
				connected, loading, working, locked             bool
				models, confirm, probing, loadingModels, repair bool
				minor                                           int
				harness, infoID, problem, modelError            string
				probeError, probeID, infoError                  string
				mode                                            domain.AgentProfileMode
				probe                                           *domain.HarnessInfo
				status                                          domain.SignInStatus
				progress                                        domain.RuntimeSetupProgress
			}
			n.DynamicOn(func() formState {
				v.signals().devicesRev.Get()
				curState := v.deviceState(key)
				v.syncDeviceProfileSetup(curState, e, p)
				snap := formState{
					revision: profileRev.Get(), connected: curState.Connected, minor: curState.WorkerMinor, loading: e.loading,
					harness: p.draft.HarnessID, mode: p.draft.Mode, working: p.working,
					locked: p.info.ID != "" || !p.working && p.request.ID != "", models: p.info.Profile != nil && p.info.Profile.Authorized,
					infoID: p.info.ID, infoError: p.info.Error, repair: p.info.CanRepairRuntime(), confirm: p.confirmDelete,
					problem: p.error, modelRequest: p.modelRequest, loadingModels: p.loadingModels, modelError: p.modelError,
					probing: p.systemProbing, probe: p.systemProbe, probeID: p.systemProbeID, probeError: p.systemProbeError,
				}
				if op := v.agentSignIn(key, p.info.ID); op != nil {
					snap.status = op.status
					if op.status.Setup != nil {
						snap.progress = *op.status.Setup
						snap.status.Setup = nil
					}
				}
				return snap
			}, func(snap formState) {
				curTheme := n.Untrack(c.Theme)
				curState := v.deviceState(key)
				op := v.agentSignIn(key, p.info.ID)
				api := p.draft.Mode == domain.AgentProfileAPI
				models := p.info.Profile != nil && p.info.Profile.Authorized
				repair := p.info.CanRepairRuntime()
				active := (!models || repair) && op != nil && op.status.Phase.Active()
				waiting := active && !api && op.status.Phase == domain.SignInWaiting
				disabled := !curState.Connected || e.loading || v.Controller == nil
				busy := p.working || active
				leaveDisabled := busy && curState.Connected

				cannotSubmit := disabled || p.working || p.loadingModels || active && (!waiting || op.status.Challenge.URL == "")
				triggerSubmit := func() {
					if cannotSubmit {
						return
					}
					if p.draft.Mode == domain.AgentProfileSystem && p.info.ID == "" && p.systemProbeError != "" {
						p.systemProbeID = ""
						v.probeDeviceSystemProfile(key, curState, p, p.draft.HarnessID)
						bumpProfile()
						return
					}
					if waiting {
						if err := openSignInLink(op.status.Challenge.URL); err != nil {
							p.error = "无法打开授权页，请重试"
							bumpProfile()
						}
						return
					}
					v.submitDeviceProfile(key, curState, e, p)
					bumpProfile()
				}

				n.Column().Key("profile-form").Style(s.Width(s.Fill)).Label("Profile 配置").Children(func() {
					agents := deviceProfileProvidersFor(e, curState.WorkerMinor)
					index := slices.IndexFunc(agents, func(info domain.HarnessInfo) bool { return info.ID == profileChoice(p.draft.HarnessID) })
					agent := domain.HarnessInfo{Name: p.draft.HarnessID}
					if index >= 0 {
						agent = agents[index]
					} else if source := slices.IndexFunc(e.catalog, func(info domain.HarnessInfo) bool { return info.ID == p.draft.HarnessID }); source >= 0 {
						agent = e.catalog[source]
					}
					locked := snap.locked
					keyOnly := agent.Installation != nil && agent.Installation.APIKeyOnly && p.draft.Mode != domain.AgentProfileSystem
					custom := domain.IsCustomAgent(p.draft.HarnessID)
					systemMode := p.draft.Mode == domain.AgentProfileSystem

					deviceProfileRow("Agent", func() {
						if locked {
							if agent.Name == "" {
								agent.Name = "不可用"
							}
							n.Row().Style(s.Width(s.Fill), s.Padding(0, configurationFieldInset, 0, configurationFieldInset), s.Gap(6), s.Align(s.Center)).Children(func() {
								renderColoredHarnessIcon(curTheme, agent.Icon, 18)
								n.Text(agent.Name).Style(s.FontSize(configurationValueSize), s.FixedLineHeight(20), s.TextColor(s.Palette.Text), s.Grow(1), s.MinWidth(0), s.SingleLine(true)).TooltipTruncated()
							})
							return
						}
						name := agent.Name
						if index < 0 {
							name = "选择 Agent"
						}
						trigger := configurationChoiceField("选择 Agent", name, disabled || busy)
						choices := make([]menuChoice, 0, len(agents))
						for _, candidate := range agents {
							cand := candidate
							choices = append(choices, menuChoice{id: cand.ID, name: cand.Name, icon: harnessIcon(domain.HarnessDescriptor{Icon: cand.Icon}), checked: cand.ID == p.agentChoice, choose: func() {
								p.agentChoice = cand.ID
								p.selectAgent(cand)
								nameSig.Set(p.draft.Name)
								bumpProfile()
							}})
						}
						v.choiceMenu(curTheme, "profile-agent:"+key, trigger, choices)
					})
					if !locked && index < 0 {
						v.profileSignInStatus(curTheme, p, op, disabled, curState.Connected)
						return
					}
					if !keyOnly {
						if !systemMode {
							deviceProfileRow("名称", func() {
								if locked {
									deviceProfileValue(p.draft.Name)
									return
								}
								var field *n.TextInputElement
								field = configurationTextField(nameSig).
									Placeholder("例如 " + agent.Name + " 工作").
									OnSubmit(func() {
										if !field.Composing() {
											triggerSubmit()
										}
									})
								field.Label("Profile 名称").Disabled(disabled || busy)
							})
						}
						if custom {
							deviceProfileRow("图标", func() {
								v.profileIconPicker(curTheme, key, p.draft.Icon, disabled || busy || locked, func(icon string) {
									if v.deviceProfile == p && p.info.ID == "" && p.request.ID == "" {
										p.draft.Icon = icon
										bumpProfile()
									}
								})
							})
							deviceProfileRow("API 类型", func() {
								if locked {
									deviceProfileValue(customAPILabel(p.draft.HarnessID))
									return
								}
								apiKindSig := n.NewSignal(p.draft.HarnessID)
								n.Watch(apiKindSig.Get, func(next, prev string) {
									if next == prev || next == p.draft.HarnessID {
										return
									}
									if p.apiDrafts == nil {
										p.apiDrafts = map[string]runtimeOptionDraft{}
										p.executableDrafts = map[string]string{}
									}
									p.apiDrafts[p.draft.HarnessID] = p.auth
									p.executableDrafts[p.draft.HarnessID] = p.draft.Executable
									p.draft.Executable = p.executableDrafts[next]
									p.draft.HarnessID, p.auth = next, p.apiDrafts[next]
									p.models, p.hiddenModels = nil, nil
									p.modelRequest++
									p.loadingModels, p.modelError, p.error = false, "", ""
									bumpProfile()
								})
								configurationTabs(apiKindSig, []configurationTabItem{
									{ID: domain.AgentResponses, Label: "Responses API"}, {ID: domain.AgentAnthropic, Label: "Anthropic API"},
								}, configurationSegmented, disabled || busy)
							})
						} else {
							deviceProfileRow("接入方式", func() {
								if locked || len(agent.ProfileModes) <= 1 {
									deviceProfileValue(profileModeLabel(p.draft.Mode))
									return
								}
								var options []configurationTabItem
								for _, mode := range agent.ProfileModes {
									options = append(options, configurationTabItem{ID: string(mode), Label: profileModeLabel(mode)})
								}
								modeSig := n.NewSignal(string(p.draft.Mode))
								n.Watch(modeSig.Get, func(nextStr, prev string) {
									next := domain.AgentProfileMode(nextStr)
									if next == p.draft.Mode {
										return
									}
									p.auth = runtimeOptionDraft{}
									p.draft.Mode, p.error = next, ""
									bumpProfile()
								})
								configurationTabs(modeSig, options, configurationSegmented, disabled || busy)
							})
						}
					} else if len(agent.ProfileModes) > 1 && !locked {
						deviceProfileRow("接入方式", func() {
							var options []configurationTabItem
							for _, mode := range agent.ProfileModes {
								options = append(options, configurationTabItem{ID: string(mode), Label: profileModeLabel(mode)})
							}
							modeSig := n.NewSignal(string(p.draft.Mode))
							n.Watch(modeSig.Get, func(nextStr, prev string) {
								next := domain.AgentProfileMode(nextStr)
								if next == p.draft.Mode {
									return
								}
								p.auth = runtimeOptionDraft{}
								p.draft.Mode, p.error = next, ""
								bumpProfile()
							})
							configurationTabs(modeSig, options, configurationSegmented, disabled || busy)
						})
					}
					api = p.draft.Mode == domain.AgentProfileAPI
					systemMode = p.draft.Mode == domain.AgentProfileSystem
					keyOnly = agent.Installation != nil && agent.Installation.APIKeyOnly && !systemMode
					if systemMode && !locked && curState.Connected {
						v.probeDeviceSystemProfile(key, curState, p, p.draft.HarnessID)
						cannotSubmit = cannotSubmit || p.systemProbing
					}
					managed := custom || p.autoInstallRuntime(e)
					runtimeRow := managed || systemMode
					missing := p.needsRuntime(e)
					needsInstall := managed && missing
					var executable *n.Signal[string]
					if custom && curState.WorkerMinor >= protocol.ProfileEditMinor && p.info.ID == "" {
						executable = v.profileExecutableSignal(p)
					}
					explicit := func() bool { return executable != nil && strings.TrimSpace(executable.Get()) != "" }
					if !models || repair {
						n.Column().Key("profile-access:" + p.draft.HarnessID).Style(s.Width(s.Fill)).Children(func() {
							modeIndex := slices.Index(agent.ProfileModes, p.draft.Mode)
							if modeIndex < 0 {
								modeIndex = 0
								if api {
									modeIndex = 1
								}
							}
							modeID := string(p.draft.Mode)
							if custom {
								modeID = p.draft.HarnessID
								modeIndex = 1
								if modeID == domain.AgentResponses {
									modeIndex = 0
								}
							}
							configurationTabPanel(func() (string, int) { return modeID, modeIndex }, configurationPanelFit, func(string) {
								if !repair && api {
									if custom {
										if executable != nil {
											v.profileExecutableField(e, p, executable, disabled || busy || locked, bumpProfile)
										} else if p.info.ID == "" {
											deviceProfileRow("可执行文件", func() { deviceProfileValue("更新执行服务后可指定路径") })
										}
										v.customProfileFields(curTheme, curState, e, p, disabled || busy, triggerSubmit, bumpProfile)
									} else if keyOnly {
										v.agentAPIKeyField("profile-auth:"+key, deviceProfileRow, &p.auth, disabled || busy, true, triggerSubmit)
									} else {
										v.agentAPIFields("profile-auth:"+key, deviceProfileRow, &p.auth, disabled || busy, triggerSubmit)
									}
								} else if !repair && !systemMode {
									authAgent := agent
									if p.info.ID != "" {
										authAgent = p.info
									}
									v.profileAuthorizationMethod(curTheme, key, p, authAgent, disabled || busy)
									if !runtimeRow && !busy && p.info.ID == "" && len(profileSignInMethods(agent)) != 0 {
										configurationFormControlBlock(configurationProfileForm, func() {
											n.Text("将在浏览器中打开授权页。").Style(s.Padding(4, configurationFieldInset, 0, configurationFieldInset), s.FontSize(configurationValueSize), s.FixedLineHeight(configurationTextLine), s.TextColor(s.Palette.TextMuted))
										})
									}
								}
								if runtimeRow {
									runtimeAgent := agent
									if custom {
										runtimeAgent.Name = customRuntimeName(p.draft.HarnessID)
										for _, provider := range e.catalog {
											if provider.ID == p.draft.HarnessID {
												runtimeAgent.Icon = provider.Icon
												break
											}
										}
									}
									n.DynamicOn(explicit, func(chosen bool) {
										if chosen && !busy {
											hint := "创建时在 " + device + " 验证所选文件。"
											if missing && p.draft.HarnessID == domain.AgentAnthropic {
												hint = "验证所选文件，并按需安装 Claude Code 依赖。"
											}
											deviceProfileRow("运行环境", func() { deviceProfileValue(hint) })
										} else {
											profileRuntimeRow(curTheme, p, runtimeAgent, device, op, missing, curState.Connected)
										}
									})
								}
								v.profileSignInStatus(curTheme, p, op, disabled, curState.Connected)
							}, false)
						})
					} else {
						v.profileSignInStatus(curTheme, p, op, disabled, curState.Connected)
					}
					label := deviceProfileAction(p, op)
					if repair {
						label = "安装运行环境"
						if active {
							label = "正在安装…"
						}
					}
					installAction := needsInstall && !busy && !models && !repair && !(systemMode && p.systemProbing)
					if installAction {
						label = "安装并登录"
						if api {
							label = "安装并连接"
						}
						if op != nil && op.status.Phase == domain.SignInFailed {
							label = "重试安装"
						}
						if systemMode && p.systemProbe != nil && p.systemProbe.Installation != nil && p.systemProbe.Installation.CanRepair && p.info.ID == "" {
							label = "安装运行环境"
						}
					}
					if active && !waiting && p.installRequested && (op.status.Setup == nil || op.status.Setup.Phase == "downloading") {
						label = "正在安装…"
					}
					if systemMode && p.systemProbing {
						label = "正在检测…"
					}
					if systemMode && !locked && p.systemProbeError != "" {
						label = "重新检测"
						installAction = false
					}
					if keyOnly && label == "创建并连接" {
						label = "连接"
					}
					n.Row().Key("actions").Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center), s.Padding(16, 0, 0, 0)).Children(func() {
						if p.info.ID != "" && p.info.Profile != nil && p.request.ID == "" && curState.WorkerMinor >= protocol.ProfileDeleteMinor {
							if p.confirmDelete {
								configurationAction("确认删除").Style(s.MarginStart(-configurationHoverInset), s.TextColor(s.Palette.Danger)).Label("确认删除 Profile").Disabled(disabled || busy).OnClick(func() {
									v.deleteDeviceProfile(key, curState, e, p.info, p)
								})
								configurationAction("保留").Disabled(busy).OnClick(func() {
									p.confirmDelete = false
									bumpProfile()
								})
							} else {
								configurationAction("删除此 Profile").Style(s.MarginStart(-configurationHoverInset), s.TextColor(s.Palette.Danger)).Disabled(disabled || busy).OnClick(func() {
									p.confirmDelete = true
									bumpProfile()
								})
							}
						}
						n.Spacer().Style(s.Grow(1))
						if p.info.ID == "" && p.request.ID != "" && !busy {
							configurationAction("重新填写").OnClick(func() {
								p.request = domain.AgentProfile{}
								p.error = ""
								bumpProfile()
							})
						}
						cancel := "取消"
						cancelDisabled := leaveDisabled
						cancelingAuth := (waiting || active && (domain.IsCustomAgent(p.draft.HarnessID) || repair || p.installRequested || op.status.Setup != nil)) && curState.Connected
						if cancelingAuth {
							cancel, cancelDisabled = "取消授权", disabled
							if repair || p.installRequested && !waiting {
								cancel = "取消安装"
							} else if api {
								cancel = "取消连接"
							}
						} else if p.info.ID != "" {
							cancel = "稍后设置"
						}
						cannotCancel := func() bool {
							v.signals().devicesRev.Get()
							return cancelDisabled || cancelingAuth && op.pending
						}
						doCancel := func() {
							if cannotCancel() {
								return
							}
							if cancelingAuth {
								v.sendSignIn(op, "cancel", nil)
							} else {
								v.returnFromDeviceProfile(e, p)
								v.bump(v.signals().devicesRev)
								v.Sync()
							}
						}
						configurationAction(cancel).Disabled(cannotCancel).OnClick(doCancel)
						n.Shortcut(0, n.KeyEscape, doCancel)

						fill, ink := s.Palette.Text, s.Palette.Background
						if cannotSubmit {
							fill, ink = s.Palette.SurfacePressed, s.Palette.TextMuted
						}
						n.DynamicOn(explicit, func(chosen bool) {
							label, installAction := label, installAction
							if chosen && installAction && p.draft.HarnessID == domain.AgentResponses {
								label, installAction = "创建并连接", false
							}
							primary := controlFeedback(n.ButtonBase().Key("primary"), configurationFieldRadius, true).
								Style(s.Height(configurationControlHeight), s.Padding(0, 12, 0, 12), s.Radius(configurationFieldRadius), s.Background(fill), s.TextColor(ink), s.FontSize(configurationValueSize)).Label(label).Disabled(cannotSubmit)
							primary.Children(func() {
								if installAction {
									inlineIconText(profileDownloadIcon, label, n.Font{Family: curTheme.Font, Size: configurationValueSize, Weight: 500}, 14, 6, ink)
								} else {
									n.Text(label).Style(s.FontSize(configurationValueSize), s.FontWeight(500))
								}
							})
							primary.OnClick(triggerSubmit)
						})
					})
				})
			})
		})
	})
}

func customAPILabel(id string) string {
	if id == domain.AgentAnthropic {
		return "Anthropic API"
	}
	return "Responses API"
}

func (v *View) profileAuthorizationMethod(t *n.Theme, key string, p *deviceProfileEditor, agent domain.HarnessInfo, disabled bool) {
	methods := profileSignInMethods(agent)
	method := agentSignInMethod(key, &deviceAgentEditor{signInMethod: p.method}, methods)
	deviceProfileRow("授权方式", func() {
		if len(methods) <= 1 {
			label := "不可用"
			if method != "" {
				label = signInMethodLabel(method)
			}
			deviceProfileValue(label)
			return
		}
		trigger := configurationChoiceField("选择授权方式", signInMethodLabel(method), disabled)
		var choices []menuChoice
		for _, item := range methods {
			item := item
			choices = append(choices, menuChoice{id: string(item), name: signInMethodLabel(item), checked: method == item, choose: func() {
				p.method = item
				p.error = ""
				v.bump(v.signals().devicesRev)
			}})
		}
		v.choiceMenu(t, "profile-method:"+key, trigger, choices)
	})
}

var profileDownloadIcon = svg("M10 3v10M6 9l4 4 4-4M3 13v3a1 1 0 0 0 1 1h12a1 1 0 0 0 1-1v-3")

func profileRuntimeRow(t *n.Theme, p *deviceProfileEditor, agent domain.HarnessInfo, device string, op *agentSignInUI, missing, connected bool) {
	name, icon := agent.Name, agent.Icon
	system := p.draft.Mode == domain.AgentProfileSystem
	probe := agent
	if system && p.systemProbe != nil {
		probe = *p.systemProbe
	}
	label, hint := "已安装", "将在浏览器中打开授权页。"
	color := s.Palette.Success
	progress := -1.0
	if p.draft.Mode == domain.AgentProfileAPI {
		hint = "将使用此运行环境验证 API 连接。"
	}
	if system {
		hint = "将使用 " + device + " 的系统配置登录。"
	}
	if missing {
		color = s.Palette.TextMuted
		label = "未安装"
		hint = "安装到 " + device + " 的 Shioji 目录。\n"
		switch p.draft.Mode {
		case domain.AgentProfileSystem:
			hint += "登录时沿用系统配置。"
		case domain.AgentProfileAPI:
			hint += "安装后验证 API 连接。"
		default:
			hint += "使用独立的账号配置。"
		}
	}
	switch {
	case !connected:
		label, hint, color = "待检测", "设备未连接。", s.Palette.TextMuted
	case system && p.systemProbing:
		label, hint, color = "正在检测…", "正在检查系统配置。", s.Palette.TextMuted
	case system && p.systemProbeError != "":
		label, hint, color = "检测失败", p.systemProbeError, s.Palette.Danger
	case op != nil && op.status.Phase == domain.SignInWaiting:
		label, hint, color = "已安装", "请在浏览器中完成授权。", s.Palette.Success
		if op.status.Challenge.ManualCode {
			hint = "在浏览器完成授权后，请粘贴授权码。"
		}
		if p.draft.Mode == domain.AgentProfileAPI {
			hint = "正在验证 API 连接…"
		}
	case op != nil && op.status.Phase == domain.SignInStarting:
		setup := op.status.Setup
		if setup != nil && setup.Phase == "verifying" {
			label, color = "已安装", s.Palette.Success
			hint = "正在检查运行环境…"
			if p.draft.Mode == domain.AgentProfileAPI {
				hint = "正在验证 API 连接…"
			}
		} else if p.installRequested || setup != nil && setup.Phase == "downloading" {
			label, hint, color = "正在安装…", "正在准备运行环境…", s.Palette.TextMuted
			if setup != nil && setup.Phase == "downloading" {
				hint = "正在下载到 " + device + "…"
				if setup.Total > 0 {
					progress = min(1, float64(setup.Downloaded)/float64(setup.Total))
					label = fmt.Sprintf("%.0f%%", progress*100)
					if progress == 1 {
						hint = "正在校验安装文件…"
					}
				}
			}
		}
	case op != nil && p.installRequested && missing && op.status.Phase == domain.SignInFailed:
		label, hint, color = "安装失败", op.status.Message, s.Palette.Danger
		if p.auth.apiCredential != "" {
			hint = strings.ReplaceAll(hint, p.auth.apiCredential, "••••")
		}
		if hint == "" {
			hint = "请检查设备网络后重试。"
		}
	case op != nil && p.installRequested && missing && op.status.Phase == domain.SignInCanceled:
		label, hint = "已取消", "已停止安装，填写的内容已保留。"
	case system && !missing && (probe.State == domain.RuntimeReady || accountAuthenticated(probe.Account)):
		label, hint = "已登录", "已检测到本机系统配置"
	case system && missing && (probe.Installation == nil || !probe.Installation.AutoInstall):
		hint = "请在所属设备检查运行环境。"
	case system && missing && probe.Installation != nil && probe.Installation.CanRepair:
		label, hint = "缺少依赖", "安装到 "+device+" 的 Shioji 目录，保留已登录的账号。"
	}
	configurationFormRow("运行环境", configurationProfileForm, func() {
		n.Column().Label("运行环境状态").Style(s.Width(s.Fill), s.MinHeight(82), s.Padding(10, 12), s.Radius(8), s.Background(s.Palette.Surface), s.Gap(6)).Children(func() {
			n.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Baseline)).Children(func() {
				inlineIconText(harnessIcon(domain.HarnessDescriptor{Icon: icon}), name, n.Font{Family: t.Font, Size: 13, Weight: 500}, 16, 7, s.Palette.Text)
				n.Spacer().Style(s.Grow(1))
				if progress < 0 {
					statusDotSize(label, n.Font{Family: t.Font, Size: 12}, color, 6, false)
				}
				n.Text(label).Style(s.FontSize(12), s.FixedLineHeight(20), s.TextColor(s.Palette.TextMuted))
			})
			if progress >= 0 {
				n.ProgressBar(progress).Style(s.Width(s.Fill), s.Height(4))
			}
			n.Text(hint).Style(s.Width(s.Fill), s.FontSize(12), s.FixedLineHeight(18), s.TextColor(s.Palette.TextMuted))
			if system && !missing && accountAuthenticated(probe.Account) {
				meta := probe.Account.Identity
				if meta == "" {
					meta = probe.Account.Label
				}
				if probe.Account.Subscription != "" {
					meta = strings.Trim(meta+" · "+probe.Account.Subscription, " ·")
				}
				if meta != "" {
					n.Text(meta).Style(s.FontSize(12), s.FixedLineHeight(18), s.SingleLine(true)).TooltipTruncated()
				}
			}
		})
	}, true)
}

func deviceProfileAction(p *deviceProfileEditor, op *agentSignInUI) string {
	if p.draft.Mode == domain.AgentProfileSystem && p.info.ID == "" {
		if p.working {
			return "正在添加…"
		}
		if p.systemProbe != nil && p.systemProbe.State != domain.RuntimeReady && !accountAuthenticated(p.systemProbe.Account) {
			return "添加并登录"
		}
		return "添加系统配置"
	}
	models := p.info.Profile != nil && p.info.Profile.Authorized
	if p.working {
		if models {
			return "正在读取模型…"
		}
		return "正在创建…"
	}
	if models {
		return "重试读取模型"
	}
	api := p.draft.Mode == domain.AgentProfileAPI
	if op != nil && op.status.Phase.Active() {
		if api {
			return "正在连接…"
		}
		if op.status.Phase == domain.SignInWaiting {
			return "打开授权页"
		}
		if op.status.Setup != nil && op.status.Setup.Phase == "downloading" {
			return "正在安装…"
		}
		return "正在准备…"
	}
	if p.info.ID != "" {
		if api {
			return "重试连接"
		}
		return "继续授权"
	}
	if api {
		return "创建并连接"
	}
	return "创建并登录"
}

func (v *View) profileSignInStatus(t *n.Theme, p *deviceProfileEditor, op *agentSignInUI, disabled, connected bool) {
	c := n.Current()
	message := p.error
	hint := ""
	isDanger := true
	switch {
	case message != "":
	case !connected:
		message = "设备未连接，恢复后可继续。"
		isDanger = false
	case p.info.Profile != nil && p.info.Profile.Authorized && !p.info.CanRepairRuntime():
		if !p.working {
			message = p.info.Error
			if message == "" {
				message = "模型目录暂不可用"
			}
			hint = "Profile 已接入，可重试读取模型。"
		}
	case op != nil && p.installRequested && p.info.Installation != nil && p.info.Installation.Issue == domain.RuntimeMissing && (op.status.Phase == domain.SignInFailed || op.status.Phase == domain.SignInCanceled):
	case op != nil:
		message = op.status.Message
		switch op.status.Phase {
		case domain.SignInCanceled:
			if message == "" {
				message = "已取消授权"
			}
			isDanger = false
		case domain.SignInWaiting:
			isDanger = false
			if p.draft.Mode == domain.AgentProfileAccount && message == "" && (p.info.Installation == nil || !p.info.Installation.AutoInstall) {
				message = "等待账号授权"
				hint = "在浏览器中完成授权后，回到 Shioji。"
			}
		case domain.SignInStarting:
			isDanger = false
		}
	}
	if p.auth.apiCredential != "" {
		message = strings.ReplaceAll(message, p.auth.apiCredential, "••••")
	}
	if hint == "" && message != "" && isDanger && p.info.Profile != nil && !p.info.Profile.Authorized {
		hint = "Profile 已创建，可重试或稍后从 Profile 列表继续。"
	}
	if message != "" {
		configurationFormControlBlock(configurationProfileForm, func() {
			n.Column().Style(s.Width(s.Fill), s.Padding(10, 0, 0, 0)).Children(func() {
				if isDanger {
					configurationInlineError("", message, hint, nil)
					return
				}
				n.Text(message).Style(s.Width(s.Fill), s.Padding(0, configurationFieldInset, 0, configurationFieldInset), s.FontSize(configurationValueSize), s.FixedLineHeight(configurationTextLine), s.TextColor(s.Palette.TextMuted))
				if hint != "" {
					n.Text(hint).Style(s.Width(s.Fill), s.Padding(0, configurationFieldInset, 0, configurationFieldInset), s.FontSize(configurationValueSize), s.FixedLineHeight(configurationTextLine), s.TextColor(s.Palette.TextMuted))
				}
			})
		})
	}
	if op != nil && op.status.Phase == domain.SignInWaiting {
		if p.info.Profile != nil && p.info.Profile.Authorized {
			return
		}
		challenge := op.status.Challenge
		if challenge.Code != "" || challenge.ManualCode {
			configurationFormControlBlock(configurationProfileForm, func() {
				if challenge.Code != "" {
					n.Row().Key("profile-auth-code").Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center), s.Padding(8, 0, 0, 0)).Children(func() {
						n.Text(challenge.Code).Style(s.Grow(1), s.Padding(0, configurationFieldInset, 0, configurationFieldInset), s.Font(func() string { return v.signals().appearanceSig.Get().CodeFont }), s.FontSize(13)).Selectable()
						configurationAction("复制验证码").Disabled(disabled).OnClick(func() {
							c.WriteClipboard(challenge.Code)
						})
					})
				}
				v.agentManualAuthorization(op, disabled)
			})
		}
	}
}
