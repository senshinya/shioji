package ui

import (
	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"reflect"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
	"slices"
	"strconv"
	"strings"
	"time"
)

var modelEye = svg("M2 10c4-7 12-7 16 0-4 7-12 7-16 0zM12 10a2 2 0 1 1-4 0 2 2 0 0 1 4 0")

type runtimeOptionDraft struct {
	pluginID                                       string
	apiEndpoint, apiCredential, apiModel           string
	arguments, directory, instructions, titleModel string
	environment                                    []runtimeEnvironmentDraft
	nextID                                         int
	advanced, login                                bool
	copiedUntil                                    time.Time
	apiReveal                                      bool
}

type runtimeEnvironmentDraft struct {
	domain.EnvironmentVariable
	id            int
	reveal, added bool
	removed       time.Time
}

func newRuntimeOptionDraft(o domain.RuntimeOptions) runtimeOptionDraft {
	args := []string{}
	for _, arg := range o.Arguments {
		if strings.ContainsAny(arg, " \t\"'\\") {
			arg = strconv.Quote(arg)
		}
		args = append(args, arg)
	}
	d := runtimeOptionDraft{arguments: strings.Join(args, " "), directory: o.Directory, instructions: o.Instructions, titleModel: o.TitleModel}
	for _, entry := range o.Environment {
		d.nextID++
		d.environment = append(d.environment, runtimeEnvironmentDraft{EnvironmentVariable: entry, id: d.nextID})
	}
	return d
}

func (d runtimeOptionDraft) options() (domain.RuntimeOptions, error) {
	args, err := app.ParseRuntimeArguments(d.arguments)
	environment := []domain.EnvironmentVariable{}
	for _, entry := range d.environment {
		if entry.removed.IsZero() {
			environment = append(environment, entry.EnvironmentVariable)
		}
	}
	return domain.RuntimeOptions{Arguments: args, Directory: d.directory, Instructions: d.instructions, TitleModel: d.titleModel, Environment: environment}, err
}
func deviceConfigRow(label string, content func()) {
	configurationFormRow(label, configurationDeviceForm, content)
}
func deviceConfigTitle(title string) {
	configurationSectionTitle(title).Style(s.Padding(0, 0, 8, 0))
}
func (e *deviceAgentEditor) edit(info domain.HarnessInfo) {
	e.openID = info.ID
	e.pageID = info.ID
	e.path = e.paths[info.ID]
	e.draft = newRuntimeOptionDraft(e.options[info.ID])
	e.effortDrafts, e.effortModel, e.effortError = nil, "", ""
	e.contextWindowDrafts, e.contextWindowError = nil, ""
	e.draft.login = info.Profile != nil && info.Profile.Mode == domain.AgentProfileAPI || info.CanRepairRuntime()
	e.deletingProfileID = ""
	e.error = ""
}
func (v *View) agentConfigurationContent(t *n.Theme, key string, connected bool, e *deviceAgentEditor, info domain.HarnessInfo, onboarding bool, save func()) {
	info = v.signInProfileInfo(key, e, info)
	install := info.Installation
	row := deviceConfigRow
	if e.setup {
		row = setupRow
	}
	minor := v.deviceState(key).WorkerMinor
	if e.setup {
		minor = e.workerMinor
	}
	background := s.Palette.Surface
	if e.setup {
		background = s.Palette.Background
	}
	sectionInset := float32(0)
	disabled := e.readOnly || e.busy || e.loading || !connected
	fieldKey := "agent-cfg:" + key + ":" + info.ID
	n.Column().Style(s.Width(s.Fill), s.Gap(0)).Children(func() {
		if e.tab == "常规" || e.tab == "" {
			initial := slices.Contains(v.agentSignInMethods(key, info), domain.SignInAPI)
			loginSig := v.boolSignal(fieldKey+":login", &e.draft.login)
			topRowAttrs := []s.Attr{s.Width(s.Fill)}
			if !e.setup {
				topRowAttrs = append(topRowAttrs, s.Padding(0, configurationHoverInset))
			}
			n.Column().Style(topRowAttrs...).Children(func() {
				if info.Profile != nil && domain.IsCustomAgent(info.Profile.HarnessID) {
					row("图标", func() {
						v.profileIconPicker(t, info.ID, info.Icon, disabled, func(icon string) {
							if e.pageID == info.ID && v.deviceSelected == key {
								v.saveDeviceProfileIcon(key, e, info, icon)
							}
						})
					})
				}
				if initial && info.Profile != nil {
					row("接入方式", func() {
						n.Text("自定义 API").Style(s.FontSize(configurationValueSize), s.Padding(0, configurationFieldInset, 0, configurationFieldInset))
					})
				} else if initial {
					row("接入方式", func() { v.agentConnectionMode(t, key, e, info, disabled) })
				} else {
					row("账号", func() {
						label, status := "登录状态未报告", ""
						if account := info.Account; account != nil {
							label = account.Label
							if accountAuthenticated(account) {
								status = account.Subscription
							}
						}
						if install != nil && (install.Issue == domain.RuntimeSignInRequired || install.Issue == domain.RuntimeAuthenticationExpired) {
							if info.Account == nil || info.Account.Mode != "api" {
								label = runtimeSetupLabel(info, connected)
							}
						}
						showDetails := info.Account != nil && (info.Account.Mode == "api" || info.Profile != nil && accountAuthenticated(info.Account))
						canOpen := install != nil && (showDetails || info.CanRepairRuntime() || len(install.SignInCommand) != 0 || len(install.SignInMethods) != 0)
						if info.Account != nil && info.Account.State == "notRequired" && info.Account.Mode != "api" {
							canOpen = false
						}
						trigger := control(5).Style(s.Width(s.Fill), s.Height(28), s.Padding(0, 8, 0, 8), s.Radius(5)).Label("管理账号").Disabled(!canOpen).Children(func() {
							n.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Baseline)).Children(func() {
								n.Text(label).Style(s.FontSize(12), s.FixedLineHeight(20), s.SingleLine(true), s.Shrink(1)).ContentTransition(n.ContentTransition{Animation: motionAnimation(160 * time.Millisecond)})
								if status != "" {
									size := float32(11)
									if e.setup {
										size = 12
									}
									n.Text(status).Style(s.SingleLine(true), s.MaxWidth(120), s.FontSize(size), s.FixedLineHeight(20), s.TextColor(s.Palette.TextMuted)).ContentTransition(n.ContentTransition{Animation: motionAnimation(160 * time.Millisecond)}).TooltipTruncated()
								}
								n.Spacer().Style(s.Grow(1))
								inlineSymbolRotated(chevron, label, n.Font{Family: t.Font, Size: 12, Weight: 400}, 12, s.Palette.TextMuted, nonMotionAnimation(180*time.Millisecond), func() float32 {
									if loginSig.Get() {
										return 0
									}
									return -90
								})
							})
						})
						trigger.OnClick(func() {
							next := !loginSig.Peek()
							e.draft.login = next
							loginSig.Set(next)
						})
					})
				}
			})

			configurationTabPanel(func() (string, int) {
				v.signals().devicesRev.Get()
				if agentSignInMethod(key, e, v.agentSignInMethods(key, info)) == domain.SignInAPI {
					return "api", 1
				}
				return "account", 0
			}, configurationPanelFit, func(mode string) {
				bodyAttrs := []s.Attr{s.Width(s.Fill)}
				if !e.setup {
					bodyAttrs = append(bodyAttrs, s.Padding(0, configurationHoverInset))
				}
				n.Column().Style(bodyAttrs...).Children(func() {
					frame := n.Column().Key("login").Style(s.Width(s.Fill), s.Overflow(s.Clip))
					animatedContentHeight(frame, func() bool {
						return initial || loginSig.Get()
					}, configurationTabDuration, func() {
						if info.Account != nil && info.Account.Mode == "api" || mode == "api" {
							v.agentAuthentication(t, key, e, info, disabled)
						} else {
							authLabel := ""
							if initial {
								authLabel = "授权方式"
							}
							row(authLabel, func() {
								top, bottom := float32(4), float32(8)
								if e.setup {
									top, bottom = 0, 0
								}
								n.Column().Style(s.Width(s.Fill), s.Padding(top, 0, bottom, 0)).Children(func() {
									v.agentAuthentication(t, key, e, info, disabled)
								})
							})
						}
					})

					row("可执行文件", func() {
						placeholder := "自动检测"
						if install != nil && install.Executable != "" {
							placeholder = install.Executable
						}
						if info.Profile != nil {
							if domain.IsCustomAgent(info.Profile.HarnessID) && !e.setup {
								if info.Profile.Executable != "" {
									placeholder = info.Profile.Executable
								}
								n.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(4)).Children(func() {
									n.Text(placeholder).Style(s.Grow(1), s.MinWidth(0), s.FontSize(configurationValueSize), s.Padding(0, configurationFieldInset), s.SingleLine(true), s.Ellipsis("…")).TooltipTruncated().Selectable()
									if minor >= protocol.ProfileEditMinor {
										configurationAction("编辑 Profile").Disabled(disabled).OnClick(func() { v.openCustomProfileEdit(key, e, info.ID) })
									} else {
										configurationAction("更新执行服务后可编辑").OnClick(func() { v.showProfileUpdate(e) })
									}
								})
								return
							}
							n.Text(placeholder).Style(s.FontSize(configurationValueSize), s.Padding(0, configurationFieldInset, 0, configurationFieldInset), s.SingleLine(true)).TooltipTruncated().Selectable()
							return
						}
						pathSig := v.stringSignal(fieldKey+":path", &e.path)
						field := configurationTextField(pathSig).Placeholder(placeholder)
						fieldAttrs := []s.Attr{}
						if e.setup {
							fieldAttrs = append(fieldAttrs, s.Padding(4, 8), s.Background(s.Palette.Background))
						}
						field.Style(fieldAttrs...).Label(info.Name + " 可执行文件").Tooltip("留空时在所属设备自动检测").Disabled(disabled)
					})
					if install != nil {
						guidance := n.Column().Key("login-guidance").Style(s.Width(s.Fill), s.Overflow(s.Clip))
						inlineSignIn := (install.Issue == domain.RuntimeSignInRequired || install.Issue == domain.RuntimeAuthenticationExpired) && len(install.SignInMethods) > 0 && minor >= 19
						animatedContentHeight(guidance, func() bool {
							return install.Issue != "" && !loginSig.Get() && !inlineSignIn
						}, 240*time.Millisecond, func() {
							n.Column().Style(s.Width(s.Fill), s.Padding(8, 0, 8, 0)).Children(func() {
								v.agentGuidance(key, info)
							})
						})
					}
					if canDeleteDeviceProfile(info, minor) && !e.setup {
						deletingSig := v.stringSignal(fieldKey+":deleting", &e.deletingProfileID)
						n.Column().Key("profile-delete-section").Style(s.Width(s.Fill), s.BorderColor(s.Palette.Border), s.BorderWidth(.5, 0, 0, 0), s.Margin(16, 0, 0, 0), s.Padding(12, 0, 0, 0)).Children(func() {
							n.Row().Style(s.Width(s.Fill), s.MinHeight(configurationControlHeight), s.Gap(8), s.Align(s.Center)).Children(func() {
								n.Show(func() bool { return deletingSig.Get() == info.ID }, func() {
									label := "确认删除「" + info.Name + "」？"
									n.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
										n.Text(label).Style(s.FontSize(configurationLabelSize), s.FixedLineHeight(configurationTextLine), s.SingleLine(true), s.Ellipsis("…"))
										if info.Profile == nil {
											n.Text("仅从 Shioji 移除，不会删除本机原生配置与登录态。").Style(s.FontSize(12), s.FixedLineHeight(18), s.TextColor(s.Palette.TextMuted))
										}
									})
									configurationAction("取消").Disabled(e.busy).OnClick(func() {
										e.deletingProfileID = ""
										deletingSig.Set("")
									})
									configurationAction("确认删除").Style(s.MarginEnd(-configurationHoverInset), s.TextColor(s.Palette.Danger)).Label("确认删除 Profile").Disabled(disabled).OnClick(func() {
										v.deleteDeviceProfile(key, v.deviceState(key), e, info, nil)
									})
								}, func() {
									configurationAction("删除此 Profile").Style(s.MarginStart(-configurationHoverInset), s.TextColor(s.Palette.Danger)).Disabled(disabled).OnClick(func() {
										e.deletingProfileID = info.ID
										deletingSig.Set(info.ID)
									})
								})
							})
						})
					}
				})
			}).Label("Agent 接入内容")
		}
		if e.tab == "模型" {
			modelPane := n.Column().Key("model-configuration").Style(s.Width(s.Fill), s.Overflow(s.Clip))
			animatedContentHeight(modelPane, func() bool { return true }, 180*time.Millisecond, func() {
				type modelForm struct {
					info                                domain.HarnessInfo
					selected, effortError, contextError string
					busy, loading                       bool
				}
				form := n.NewMemoFunc(func() modelForm {
					v.signals().devicesRev.Get()
					v.signals().welcomeRev.Get()
					curInfo := info
					for _, candidate := range e.catalog {
						if candidate.ID == info.ID {
							curInfo = candidate
							break
						}
					}
					return modelForm{info: v.signInProfileInfo(key, e, curInfo), selected: e.effortModel, effortError: e.effortError, contextError: e.contextWindowError, busy: e.busy, loading: e.loading}
				}, func(a, b modelForm) bool { return reflect.DeepEqual(a, b) })
				n.Dynamic(func() {
					curInfo := form.Get().info
					curInstall := curInfo.Installation
					if len(curInfo.Models) > 0 || !e.setup {
						modelBoxAttrs := []s.Attr{s.Width(s.Fill), s.Padding(sectionInset, 0, 0, 0)}
						if !e.setup {
							modelBoxAttrs = append(modelBoxAttrs, s.Padding(sectionInset, configurationHoverInset, 0, configurationHoverInset))
						}
						n.Column().Style(modelBoxAttrs...).Children(func() {
							if !e.setup {
								v.deviceModelList(t, key, func() domain.HarnessInfo { return curInfo }, e)
								if len(curInfo.Models) > 0 {
									v.deviceProfileEfforts(t, key, e, curInfo, disabled, minor)
								} else {
									caption := curInfo.Error
									if caption == "" {
										caption = "暂无可用模型"
									}
									n.Text(caption).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
								}
							}
							if e.setup {
								deviceID := v.Model.ConnectionDeviceID(key)
								if key == "" {
									deviceID = v.sshSetup.Info.DeviceID
								}
								v.deviceModels(t, key, curInfo, deviceID)
							}
							if curInstall != nil && curInstall.OptionsSupported.TitleModel && minor >= 18 {
								titleFieldAttrs := []s.Attr{s.Width(s.Fill), s.Margin(12, 0, 0, 0)}
								if !e.setup {
									titleFieldAttrs = append(titleFieldAttrs, s.Padding(8, 0, 0, 0), s.BorderWidth(.5, 0, 0, 0), s.BorderColor(s.Palette.Border))
								}
								n.Column().Key("title-model-field").Style(titleFieldAttrs...).Children(func() {
									row("标题生成", func() {
										titleModelSig := v.stringSignal(fieldKey+":title-model", &e.draft.titleModel)
										trigger := configurationChoiceFieldDyn("标题生成", func() string {
											cur := titleModelSig.Get()
											for _, model := range curInfo.Models {
												if model.ID == cur {
													return modelName(model)
												}
											}
											if cur != "" {
												return cur
											}
											return "自动"
										}, func() bool { return disabled || curInfo.State != domain.RuntimeReady })
										choices := []menuChoice{{id: "", name: "自动", choose: func() {
											e.draft.titleModel = ""
											titleModelSig.Set("")
										}}}
										for _, model := range curInfo.Models {
											model := model
											choices = append(choices, menuChoice{id: model.ID, name: modelName(model), choose: func() {
												e.draft.titleModel = model.ID
												titleModelSig.Set(model.ID)
											}})
										}
										v.choiceMenu(t, "title-model:"+key+":"+curInfo.ID, trigger, choices)
									})
								})
							}
						})
					}
					if e.setup && len(curInfo.Models) == 0 {
						row("模型", func() {
							n.Row().Style(s.Width(s.Fill), s.MinHeight(28), s.Align(s.Baseline), s.Gap(8)).Children(func() {
								caption := curInfo.Error
								if caption == "" {
									caption = "尚未读取模型"
								}
								if e.loading {
									caption = "正在读取模型"
									serviceSpinner(caption, n.Font{Family: t.Font, Size: 12, Weight: 400}, s.Palette.TextMuted)
								}
								n.Text(caption).Style(s.FontSize(12), s.FixedLineHeight(20), s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.TextColor(s.Palette.TextMuted)).TooltipTruncated()
								configurationAction("重试").Label("重新读取模型").Disabled(disabled).OnClick(func() {
									v.recheckWelcomeAgent(key, curInfo.ID)
								})
							})
						})
					}
				})
			})
		}
		if info.Capabilities.ToolServices && minor >= 22 && !e.setup && e.tab == "MCP" {
			n.Column().Key("tool-service-section").Style(s.Width(s.Fill), s.Padding(sectionInset, 0, 0, 0)).Children(func() { v.agentToolServices(t, key, e, info, disabled) })
		}
		supported := domain.RuntimeOptionSupport{}
		if install != nil {
			supported = install.OptionsSupported
		}
		if e.tab == "高级" && minor >= 18 && (supported.Arguments || supported.Directory || supported.Environment || supported.Instructions) {
			advBoxAttrs := []s.Attr{s.Width(s.Fill), s.Padding(sectionInset, 0, 0, 0)}
			if !e.setup {
				advBoxAttrs = append(advBoxAttrs, s.Padding(sectionInset, configurationHoverInset, 0, configurationHoverInset))
			}
			n.Column().Style(advBoxAttrs...).Children(func() {
				body := n.Column().Key("advanced-body").Style(s.Width(s.Fill), s.Overflow(s.Clip))
				animatedContentHeight(body, func() bool { return true }, 240*time.Millisecond, func() {
					n.Column().Style(s.Width(s.Fill)).Children(func() {
						if supported.Arguments {
							row("启动参数", func() {
								label := "启动参数"
								if e.setup {
									label = "启动参数输入"
								}
								argsSig := v.stringSignal(fieldKey+":args", &e.draft.arguments)
								field := configurationTextField(argsSig).Placeholder("默认")
								var extra []s.Attr
								if e.setup {
									extra = append(extra, s.Padding(4, 8), s.Background(s.Palette.Background))
								}
								field.Style(extra...).Label(label).Disabled(disabled)
							})
						}
						if supported.Directory {
							row("配置目录", func() {
								dirSig := v.stringSignal(fieldKey+":dir", &e.draft.directory)
								field := configurationTextField(dirSig).Placeholder("默认")
								var extra []s.Attr
								if e.setup {
									extra = append(extra, s.Padding(4, 8), s.Background(s.Palette.Background))
								}
								field.Style(extra...).Label("配置目录").Disabled(disabled)
							})
						}
						if supported.Environment {
							formStyle := configurationDeviceForm
							if e.setup {
								formStyle = configurationSetupForm
							}
							configurationFormRow("环境变量", formStyle, func() { v.runtimeEnvironmentFields(t, fieldKey, e, disabled) }, true)
						}
						if supported.Instructions {
							formStyle := configurationDeviceForm
							if e.setup {
								formStyle = configurationSetupForm
							}
							configurationFormRow("自定义提示词", formStyle, func() {
								instSig := v.stringSignal(fieldKey+":instructions", &e.draft.instructions)
								ed := configurationTextArea(instSig).Placeholder("可选的默认提示词")
								ed.Style(s.Background(background)).Label("自定义提示词").Disabled(disabled)
							}, true)
						}
					})
				})
			})
		}
	})
}
func runtimeOptionsEqual(a, b domain.RuntimeOptions) bool {
	if a.Directory != b.Directory || a.Instructions != b.Instructions || a.TitleModel != b.TitleModel || len(a.Arguments) != len(b.Arguments) || len(a.Environment) != len(b.Environment) {
		return false
	}
	for i := range a.Arguments {
		if a.Arguments[i] != b.Arguments[i] {
			return false
		}
	}
	for i := range a.Environment {
		if a.Environment[i] != b.Environment[i] {
			return false
		}
	}
	return true
}

func (v *View) runtimeEnvironmentFields(t *n.Theme, fieldKey string, e *deviceAgentEditor, disabled bool) {
	c := n.Current()
	background := s.Palette.Surface
	if e.setup {
		background = s.Palette.Background
	}
	envRev := n.NewSignal(uint64(0))
	n.Column().Style(s.Width(s.Fill)).Children(func() {
		n.Row().Style(s.Width(s.Fill), s.Justify(s.End)).Children(func() {
			configurationAction("添加变量").Style(s.MarginEnd(-configurationHoverInset)).Disabled(disabled).OnClick(func() {
				e.draft.nextID++
				e.draft.environment = append(e.draft.environment, runtimeEnvironmentDraft{id: e.draft.nextID, added: true})
				envRev.Set(envRev.Peek() + 1)
				v.bump(v.signals().devicesRev)
			})
		})
		n.For(func() []int {
			_ = envRev.Get()
			now := c.Now()
			ids := make([]int, 0, len(e.draft.environment))
			for i := range e.draft.environment {
				entry := &e.draft.environment[i]
				if !entry.removed.IsZero() && now.Sub(entry.removed) > 240*time.Millisecond {
					continue
				}
				ids = append(ids, entry.id)
			}
			return ids
		}, func(id int) int { return id }, func(entryID int) {
			var entry *runtimeEnvironmentDraft
			for i := range e.draft.environment {
				if e.draft.environment[i].id == entryID {
					entry = &e.draft.environment[i]
					break
				}
			}
			if entry == nil {
				return
			}
			openSig := n.NewSignal(entry.removed.IsZero() && !entry.added)
			if entry.added {
				entry.added = false
				c.Post(func() {
					if entry.removed.IsZero() {
						openSig.Set(true)
					}
				})
			}
			revealSig := v.boolSignal(fieldKey+":env-reveal:"+strconv.Itoa(entry.id), &entry.reveal)
			nameSig := v.stringSignal(fieldKey+":env-name:"+strconv.Itoa(entry.id), &entry.Name)
			valSig := v.stringSignal(fieldKey+":env-val:"+strconv.Itoa(entry.id), &entry.Value)
			frame := n.Column().Key(entry.id).Style(s.Width(s.Fill), s.Overflow(s.Clip))
			animatedContentHeight(frame, openSig.Get, 180*time.Millisecond, func() {
				n.Row().Style(s.Width(s.Fill), s.Height(36), s.Gap(4), s.Align(s.Center)).Children(func() {
					nameEd := configurationTextField(nameSig).Placeholder("变量名")
					nameEd.Style(s.MinWidth(0), s.Grow(1), s.Background(background)).Label("环境变量名").Disabled(disabled)
					valEd := configurationTextField(valSig).Placeholder("值").Password(func() bool { return !revealSig.Get() })
					valEd.Style(s.MinWidth(0), s.Grow(1), s.Background(background)).Label("环境变量值").Disabled(disabled)
					iconButton(modelEye, "显示环境变量值").Style(s.Width(configurationControlHeight), s.Height(configurationControlHeight)).Disabled(disabled).OnClick(func() {
						next := !revealSig.Peek()
						entry.reveal = next
						revealSig.Set(next)
					})
					iconButton(closeIcon, "删除环境变量").Style(s.Width(configurationControlHeight), s.Height(configurationControlHeight), s.MarginEnd(-6)).Disabled(disabled).OnClick(func() {
						entry.removed = c.Now()
						openSig.Set(false)
						v.bump(v.signals().devicesRev)
						cancel := c.After(240*time.Millisecond, func() {
							envRev.Set(envRev.Peek() + 1)
						})
						n.OnCleanup(cancel)
					})
				})
			})
		})
	})
}

func (v *View) agentConfiguration(t *n.Theme, key string, connected bool, e *deviceAgentEditor, info domain.HarnessInfo, onboarding bool, save func()) {
	c := n.Current()
	if e.setup {
		v.agentConfigurationContent(t, key, connected, e, info, onboarding, save)
		return
	}
	n.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Grow(1)).Children(func() {
		tabs := []configurationTabItem{{ID: "常规", Label: "常规"}, {ID: "模型", Label: "模型"}}
		if info.Capabilities.SkillManagement && v.deviceState(key).WorkerMinor >= 25 {
			tabs = append(tabs, configurationTabItem{ID: "Skills", Label: "Skills"})
		}
		if info.Capabilities.ToolServices && v.deviceState(key).WorkerMinor >= 22 {
			tabs = append(tabs, configurationTabItem{ID: "MCP", Label: "MCP"})
		}
		if info.Capabilities.HookManagement && v.deviceState(key).WorkerMinor >= 46 {
			tabs = append(tabs, configurationTabItem{ID: "Hooks", Label: "Hooks"})
		}
		if info.Installation != nil {
			support := info.Installation.OptionsSupported
			if support.Arguments || support.Directory || support.Environment || support.Instructions {
				tabs = append(tabs, configurationTabItem{ID: "高级", Label: "高级"})
			}
		}
		if e.tab == "" || !slices.ContainsFunc(tabs, func(i configurationTabItem) bool { return i.ID == e.tab }) {
			e.tab = "常规"
		}
		tabSig := v.stringSignal("agent-tab:"+key+":"+info.ID, &e.tab)
		n.Column().Style(s.Width(s.Fill), s.Padding(0, configurationHoverInset, 0, configurationHoverInset)).Children(func() {
			configurationTabs(tabSig, tabs, configurationUnderline, e.busy)
		})
		n.Column().Key("agent-page").Style(s.Width(s.Fill), s.Height(s.Fill), s.Grow(1), s.Padding(12, 0, 0, 0)).Children(func() {
			configurationTabPanel(func() (string, int) {
				tab := tabSig.Get()
				if tab == "" {
					tab = "常规"
				}
				return tab, configurationTabIndex(tabs, tab)
			}, configurationPanelFill, func(tab string) {
				e.tab = tab
				if tab == "模型" && connected && info.Configured {
					v.do(app.ModelRefreshJob(key, info.ID))
				}
				theme := n.Untrack(c.Theme)
				if tab == "Hooks" {
					n.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Grow(1), s.Padding(0, configurationHoverInset, 0, configurationHoverInset)).Children(func() {
						v.agentHooks(theme, key, e, info)
					})
					return
				}
				if tab == "Skills" {
					n.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Grow(1), s.Padding(0, configurationHoverInset, 0, configurationHoverInset)).Children(func() {
						v.agentSkills(theme, key, e, info)
					})
					return
				}
				if tab == "MCP" {
					v.agentToolServices(theme, key, e, info, e.readOnly || e.busy || e.loading || !connected)
					return
				}
				n.ScrollView().Key("configuration-scroll:"+tab).Style(s.Width(s.Fill), s.Height(s.Fill), s.Grow(1)).Children(func() {
					v.agentConfigurationContent(theme, key, connected, e, info, onboarding, save)
				})
			}, false)
			n.Column().Style(s.Width(s.Fill), s.Padding(0, configurationHoverInset, 0, configurationHoverInset)).Children(func() {
				v.agentConfigurationActions(t, key, connected, e, info, onboarding, save)
			})
		})
	})
}
func (v *View) agentConfigurationActions(t *n.Theme, key string, connected bool, e *deviceAgentEditor, info domain.HarnessInfo, onboarding bool, save func()) {
	install := info.Installation
	minor := v.deviceState(key).WorkerMinor
	busy := func() bool { v.signals().devicesRev.Get(); return e.busy }
	disabled := func() bool { return busy() || e.readOnly || e.loading || !connected }
	if e.setup {
		return
	}
	fieldKey := "agent-cfg:" + key + ":" + info.ID
	pathSig := v.stringSignal(fieldKey+":path", &e.path)
	argsSig := v.stringSignal(fieldKey+":args", &e.draft.arguments)
	dirSig := v.stringSignal(fieldKey+":dir", &e.draft.directory)
	instSig := v.stringSignal(fieldKey+":instructions", &e.draft.instructions)
	titleModelSig := v.stringSignal(fieldKey+":title-model", &e.draft.titleModel)
	isChanged := func() bool {
		v.signals().devicesRev.Get()
		path := pathSig.Get()
		_ = argsSig.Get()
		_ = dirSig.Get()
		_ = instSig.Get()
		_ = titleModelSig.Get()
		if path != e.paths[info.ID] {
			return true
		}
		options, err := e.draft.options()
		saved := e.options[info.ID]
		return err != nil || !runtimeOptionsEqual(options, saved)
	}
	actions := n.Column().Key("save-actions").Style(s.Width(s.Fill), s.Overflow(s.Clip))
	animatedContentHeight(actions, isChanged, 180*time.Millisecond, func() {
		n.Row().Style(s.Width(s.Fill), s.Height(36), s.Justify(s.End), s.Gap(6)).Children(func() {
			configurationAction("取消").Disabled(busy).OnClick(func() {
				advanced, login := e.draft.advanced, e.draft.login
				e.edit(info)
				e.draft.advanced, e.draft.login = advanced, login
				pathSig.Set(e.path)
				argsSig.Set(e.draft.arguments)
				dirSig.Set(e.draft.directory)
				instSig.Set(e.draft.instructions)
				titleModelSig.Set(e.draft.titleModel)
				v.bump(v.signals().devicesRev)
			})
			configurationAction("保存").Label("保存 " + info.Name + " 路径").Disabled(disabled).OnClick(func() {
				options, err := e.draft.options()
				if err != nil {
					e.error = err.Error()
					v.bump(v.signals().devicesRev)
					return
				}
				if !onboarding && (minor >= protocol.AgentProfileMinor || !info.Configured || info.Profile != nil) {
					input := protocol.RuntimeConfiguration{HarnessID: info.ID, Executable: strings.TrimSpace(e.path)}
					if e.optionSupport[info.ID] {
						input.Options = &options
					}
					v.saveAgentRuntimeSettings(key, e, input)
					return
				}
				e.paths[info.ID] = e.path
				if install != nil && minor >= 18 {
					e.options[info.ID] = options
				}
				if onboarding {
					e.openID = ""
				} else {
					save()
				}
				v.bump(v.signals().devicesRev)
			})
		})
	})
}
