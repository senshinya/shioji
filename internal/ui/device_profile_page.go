package ui

import (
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
	if p.info.ID != "" {
		title = p.info.Name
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

	n.ScrollView().Key("profile-scroll").Style(s.Width(s.Fill), s.Grow(1)).Children(func() {
		n.Column().Style(s.Width(s.Fill), s.Padding(configurationSubpageHeaderGap, configurationInset, configurationSectionGap, configurationInset)).Children(func() {
			n.DynamicOn(func() struct {
				rev     uint64
				pRev    uint64
				harness string
				mode    domain.AgentProfileMode
				locked  bool
				models  bool
				infoID  string
				confirm bool
			} {
				rev := v.signals().devicesRev.Get()
				pRev := profileRev.Get()
				curState := v.deviceState(key)
				v.syncDeviceProfileSetup(curState, e, p)
				return struct {
					rev     uint64
					pRev    uint64
					harness string
					mode    domain.AgentProfileMode
					locked  bool
					models  bool
					infoID  string
					confirm bool
				}{
					rev:     rev,
					pRev:    pRev,
					harness: p.draft.HarnessID,
					mode:    p.draft.Mode,
					locked:  p.info.ID != "" || !p.working && p.request.ID != "",
					models:  p.info.Profile != nil && p.info.Profile.Authorized,
					infoID:  p.info.ID,
					confirm: p.confirmDelete,
				}
			}, func(snap struct {
				rev     uint64
				pRev    uint64
				harness string
				mode    domain.AgentProfileMode
				locked  bool
				models  bool
				infoID  string
				confirm bool
			}) {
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

				cannotSubmit := disabled || p.working || active && (!waiting || op.status.Challenge.URL == "")
				triggerSubmit := func() {
					if cannotSubmit {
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
									}
									p.apiDrafts[p.draft.HarnessID] = p.auth
									p.draft.HarnessID, p.auth = next, p.apiDrafts[next]
									p.modelRequest++
									p.loadingModels, p.modelError, p.error = false, "", ""
									bumpProfile()
								})
								configurationTabs(apiKindSig, []configurationTabItem{
									{ID: domain.AgentResponses, Label: "Responses API"}, {ID: domain.AgentAnthropic, Label: "Anthropic API"},
								}, configurationSegmented, disabled || busy)
							})
						} else {
							if !systemMode {
								n.Box().Key("access-gap").Style(s.Height(configurationSubpageHeaderGap), s.NoShrink(true))
							}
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
					}
					if !models {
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
								if systemMode {
									v.profileSystemDetectionStatus(curTheme, p, agent, curState.Connected)
								} else if api {
									if custom {
										v.customProfileFields(curTheme, curState, e, p, disabled || busy, triggerSubmit)
									} else if keyOnly {
										v.agentAPIKeyField("profile-auth:"+key, deviceProfileRow, &p.auth, disabled || busy, true, triggerSubmit)
									} else {
										v.agentAPIFields("profile-auth:"+key, deviceProfileRow, &p.auth, disabled || busy, triggerSubmit)
									}
								} else {
									if p.info.ID != "" {
										agent = p.info
									}
									v.profileAuthorizationMethod(curTheme, key, p, agent, disabled || busy)
									if !busy && p.info.ID == "" && len(profileSignInMethods(agent)) != 0 {
										configurationFormControlBlock(configurationProfileForm, func() {
											n.Text("将在浏览器中打开授权页。").Style(s.Padding(4, configurationFieldInset, 0, configurationFieldInset), s.FontSize(configurationValueSize), s.FixedLineHeight(configurationTextLine), s.TextColor(s.Palette.TextMuted))
										})
									}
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
					if domain.IsCustomAgent(p.draft.HarnessID) && !busy && !models && p.needsRuntime(e) {
						label = "安装并连接"
					}
					if !api && !systemMode && !busy && !models && p.autoInstallRuntime(e) && p.needsRuntime(e) {
						label = "安装并登录"
					}
					if keyOnly && label == "创建并连接" {
						label = "连接"
					}
					n.Row().Key("actions").Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center), s.Padding(16, 0, 0, 0)).Children(func() {
						if p.info.ID != "" && p.info.Profile != nil && curState.WorkerMinor >= protocol.ProfileDeleteMinor {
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
							cancel, cancelDisabled = "取消授权", disabled || op.pending
							if repair || p.installRequested && !waiting {
								cancel = "取消安装"
							} else if api {
								cancel = "取消连接"
							}
						} else if p.info.ID != "" {
							cancel = "稍后设置"
						}
						doCancel := func() {
							if cancelDisabled {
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
						configurationAction(cancel).Disabled(cancelDisabled).OnClick(doCancel)
						n.Shortcut(0, n.KeyEscape, doCancel)

						fill, ink := s.Palette.Text, s.Palette.Background
						if cannotSubmit {
							fill, ink = s.Palette.SurfacePressed, s.Palette.TextMuted
						}
						primary := controlFeedback(n.ButtonBase().Key("primary"), configurationFieldRadius, true).
							Style(s.Height(configurationControlHeight), s.Padding(0, 12, 0, 12), s.Radius(configurationFieldRadius), s.Background(fill), s.TextColor(ink), s.FontSize(configurationValueSize)).Label(label).Disabled(cannotSubmit)
						primary.Children(func() { n.Text(label).Style(s.FontSize(configurationValueSize), s.FontWeight(500)) })
						primary.OnClick(triggerSubmit)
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

func (v *View) profileSystemDetectionStatus(t *n.Theme, p *deviceProfileEditor, agent domain.HarnessInfo, connected bool) {
	configurationFormControlBlock(configurationProfileForm, func() {
		n.Column().Style(s.Width(s.Fill), s.Padding(10, 12), s.Radius(8), s.Background(s.Palette.Surface), s.Gap(4), s.Margin(8, 0, 0, 0)).Children(func() {
			if !connected {
				n.Text("设备未连接，连接后可检测本机系统配置。").Style(s.FontSize(12), s.FixedLineHeight(18), s.TextColor(s.Palette.TextMuted))
				return
			}
			if p.systemProbing {
				n.Text("正在检测本机系统配置…").Style(s.FontSize(12), s.FixedLineHeight(18), s.TextColor(s.Palette.TextMuted))
				return
			}
			if p.systemProbeError != "" {
				n.Text("未能检测本机系统配置："+p.systemProbeError).Style(s.FontSize(12), s.FixedLineHeight(18), s.TextColor(s.Palette.TextMuted))
				return
			}
			probe := agent
			if p.systemProbe != nil {
				probe = *p.systemProbe
			}
			ready := probe.State == domain.RuntimeReady || accountAuthenticated(probe.Account)
			heading := "已检测到本机系统配置"
			dotColor := s.Palette.Success
			if !ready {
				dotColor = s.Palette.TextMuted
				if probe.Installation != nil && probe.Installation.Issue == domain.RuntimeMissing {
					heading = "尚未安装运行环境"
				} else {
					heading = "检测到本机 CLI，尚未登录"
				}
			}
			headingFont := n.Font{Family: t.Font, Size: 13, Weight: 500}
			n.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Baseline)).Children(func() {
				statusDotSize(heading, headingFont, dotColor, 6, false)
				n.Text(heading).Style(s.FontSize(headingFont.Size), s.FontWeight(s.Weight(headingFont.Weight)), s.FixedLineHeight(18), s.Grow(1), s.MinWidth(0))
				systemProfileBadge(domain.HarnessInfo{ID: agent.ID})
			})
			var meta []string
			if probe.Account != nil {
				if probe.Account.Identity != "" {
					meta = append(meta, probe.Account.Identity)
				} else if probe.Account.Label != "" {
					meta = append(meta, probe.Account.Label)
				}
				if probe.Account.Subscription != "" {
					meta = append(meta, probe.Account.Subscription)
				}
			}
			if len(meta) > 0 {
				n.Text(strings.Join(meta, " · ")).Style(s.FontSize(12), s.FixedLineHeight(18), s.TextColor(s.Palette.Text))
			}
			hint := "直接使用本机原生目录与账号，无需填写名称；添加后可随时移除，且不会删除本机原生配置。"
			if !ready {
				hint = "添加后将打开常规配置页完成登录或运行环境准备，不会改动本机已有其他 Profile。"
			}
			n.Text(hint).Style(s.FontSize(12), s.FixedLineHeight(18), s.TextColor(s.Palette.TextMuted))
		})
	})
}

func deviceProfileAction(p *deviceProfileEditor, op *agentSignInUI) string {
	if p.draft.Mode == domain.AgentProfileSystem {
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
			if p.draft.Mode == domain.AgentProfileAccount && message == "" {
				message = "等待账号授权"
				hint = "在浏览器中完成授权后，回到 Shioji。"
			}
		case domain.SignInStarting:
			isDanger = false
			if message == "" && (domain.IsCustomAgent(p.draft.HarnessID) || op.status.Setup != nil || p.installRequested) {
				message = "正在准备运行环境"
				if setup := op.status.Setup; setup != nil {
					switch setup.Phase {
					case "downloading":
						name := customRuntimeName(p.draft.HarnessID)
						if p.draft.HarnessID == domain.AgentClaude {
							name = "Claude Code"
						}
						message = "正在下载 " + name
					case "verifying":
						if p.draft.Mode == domain.AgentProfileAPI {
							message = "正在验证 API 连接"
						} else {
							message = "正在验证运行环境"
						}
					}
				}
			}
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
	if op != nil && op.status.Phase.Active() && op.status.Setup != nil && op.status.Setup.Phase == "downloading" && op.status.Setup.Total > 0 {
		setup := op.status.Setup
		configurationFormControlBlock(configurationProfileForm, func() {
			n.ProgressBar(float64(setup.Downloaded)/float64(setup.Total)).Style(s.Width(s.Fill), s.Height(4), s.Margin(8, 0))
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
