//go:build ios || android

package main

import (
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"sync"

	mygo "github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
	"shioji/internal/ui/assets"
)

const mobileCustomProfile = "custom-profile"

func mobileProfileModeLabel(mode domain.AgentProfileMode) string {
	switch mode {
	case domain.AgentProfileSystem:
		return "系统配置"
	case domain.AgentProfileAPI:
		return "自定义 API"
	default:
		return "账号授权"
	}
}

func mobileHasSystemProfile(info domain.HarnessInfo, workerMinor int) bool {
	if workerMinor >= protocol.SystemProfileLifecycleMinor {
		return info.HasExplicitSystemProfile()
	}
	return info.HasSystemProfile()
}

func mobileCanDeleteProfile(info domain.HarnessInfo, workerMinor int) bool {
	if info.Profile != nil {
		return workerMinor >= protocol.ProfileDeleteMinor
	}
	return info.HasExplicitSystemProfile() && workerMinor >= protocol.SystemProfileLifecycleMinor
}

func mobileDeviceProviders(catalog []domain.HarnessInfo, workerMinor int) []domain.HarnessInfo {
	var providers []domain.HarnessInfo
	for _, info := range catalog {
		install := info.Installation
		if install == nil {
			continue
		}
		if info.IsCustomProfileProvider() {
			if len(info.ProfileModes) != 0 {
				providers = append(providers, info)
			}
			continue
		}
		if info.Profile != nil || (install.Issue == domain.RuntimeMissing && !install.AutoInstall) || install.Issue == domain.RuntimeIncompatible {
			continue
		}
		var modes []domain.AgentProfileMode
		if workerMinor >= protocol.SystemProfileLifecycleMinor && !info.SystemProfile {
			modes = append(modes, domain.AgentProfileSystem)
		}
		modes = append(modes, info.ProfileModes...)
		if len(modes) != 0 {
			info.ProfileModes = modes
			providers = append(providers, info)
		}
	}
	return providers
}

func mobileCustomAPILabel(id string) string {
	if id == domain.AgentAnthropic {
		return "Anthropic API"
	}
	return "Responses API"
}

var mobileProfileMenuIcons = sync.OnceValue(func() map[string]*mygo.MenuIcon {
	icons := make(map[string]*mygo.MenuIcon, len(assets.ProfileIconChoices))
	for _, choice := range assets.ProfileIconChoices {
		icons[choice.ID], _ = mygo.NewMenuIconSVG(mobileHarnessSymbol(choice.ID), true)
	}
	return icons
})

func mobileProfileIcon(icon string, disabled bool, choose func(string)) {
	ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
		if picture := app.AgentProfileIconImage(icon); picture != nil {
			ui.Image(ui.NewBitmap(picture)).Fit(ui.Contain).Style(s.Width(20), s.Height(20)).PassThrough(true)
		} else {
			renderMobileColoredHarnessIcon(icon, 20)
		}
		iconAction("选择图标", "选择图标", nil, 0, pickerSymbol, pickerIconSize, bodyTextSize, 400, nil).
			Style(s.Padding(0, 0, 0, 0)).Disabled(disabled).Menu(func(menu *ui.Menu) {
			icons := mobileProfileMenuIcons()
			for _, choice := range assets.ProfileIconChoices {
				menu.Item(choice.Name).Icon(icons[choice.ID]).Checked(choice.ID == icon).OnClick(func() {
					choose(choice.ID)
				})
			}
		})
	})
}

func profileFormChoice(title, value string, items func(*ui.Menu)) ui.Element {
	return plainFormRow(title, func() {
		formChoiceControl(title, value, items)
	})
}

func profileFormInput(title, placeholder string, value *ui.Signal[string]) *ui.TextInputElement {
	el := formInput(title, placeholder, value)
	el.Style(s.Padding(0, 8, 0, 8), s.Radius(5), s.Background(mobilePalette.inset))
	return el
}

// The devices signal is shared by the whole pool. An editor only follows
// its own connection and the authorization attempt for its current profile.
type agentFormState struct {
	connected, opening bool
	epoch, message     string
	minor              int
	status             domain.SignInStatus
	progress           domain.RuntimeSetupProgress
}

func (a *mobileApp) agentFormState(id string) agentFormState {
	a.signals().devicesRev.Get()
	a.signals().signInRev.Get()
	state := agentFormState{connected: a.model.Connected, epoch: a.model.ConnectionEpoch, minor: a.model.WorkerMinor}
	if attempt := a.agentSignIns[id]; attempt != nil {
		state.status = attempt.status
		if attempt.status.Setup != nil {
			state.progress = *attempt.status.Setup
			state.status.Setup = nil
		}
		state.message, state.opening = attempt.message, attempt.opening
	}
	return state
}

func (a *mobileApp) openCreateAgentProfile(parent *mygo.Window, providers []domain.HarnessInfo, apply func(protocol.AgentSetupResult), initial ...domain.HarnessInfo) {
	title, draw := a.agentProfileForm(providers, apply, initial...)
	var w *mygo.Window
	w = a.page(title, func() { draw(w) })
	a.pushNative(parent, w)
}

func (a *mobileApp) agentProfileForm(providers []domain.HarnessInfo, apply func(protocol.AgentSetupResult), initial ...domain.HarnessInfo) (string, func(*mygo.Window)) {
	request := mobileRequest{}
	modelRequest := mobileRequest{}
	customProviders := map[string]domain.HarnessInfo{}
	var choices []domain.HarnessInfo
	for _, provider := range providers {
		if provider.IsCustomProfileProvider() {
			customProviders[provider.ID] = provider
		} else if len(provider.ProfileModes) > 0 && provider.Installation != nil && (provider.Installation.Issue != domain.RuntimeMissing || provider.Installation.AutoInstall) && provider.Installation.Issue != domain.RuntimeIncompatible {
			choices = append(choices, provider)
		}
	}
	if len(customProviders) > 0 {
		choices = append(choices, domain.HarnessInfo{ID: mobileCustomProfile, Name: "自定义", Icon: "profile-sliders", ProfileModes: []domain.AgentProfileMode{domain.AgentProfileAPI}})
	}
	var provider domain.HarnessInfo
	var mode domain.AgentProfileMode
	var name, credential, icon, selectedAPI, completedRepairID string
	var sent domain.AgentProfile
	var saved domain.HarnessInfo
	pageTitle := "新增 Profile"
	if len(initial) > 0 && initial[0].Profile != nil && domain.IsCustomAgent(initial[0].Profile.HarnessID) {
		saved = initial[0]
		sent = *saved.Profile
		for _, choice := range choices {
			if choice.ID == mobileCustomProfile {
				provider = choice
				break
			}
		}
		if provider.ID == "" {
			provider = domain.HarnessInfo{ID: mobileCustomProfile, Name: "自定义"}
		}
		mode, name, icon, selectedAPI = sent.Mode, sent.Name, sent.Icon, sent.HarnessID
		pageTitle = sent.Name
		if previous := a.agentSignIns[saved.ID]; previous != nil && previous.status.Phase == domain.SignInCompleted {
			completedRepairID = previous.status.ID
		}
	}
	drafts := map[string]*domain.APIConfiguration{}
	apiDraft := func(id string) *domain.APIConfiguration {
		if drafts[id] == nil {
			drafts[id] = &domain.APIConfiguration{}
		}
		return drafts[id]
	}
	plugins := a.loadPlugins()
	var selection app.ProfileModelChoices
	modelEndpoint, modelKey, modelAPI := "", "", ""
	modelChoices := func(api *domain.APIConfiguration) app.ProfileModelChoices {
		if modelAPI != selectedAPI || api.Endpoint != modelEndpoint || api.Credential != modelKey {
			return app.ProfileModelChoices{}
		}
		return selection
	}
	probeRequest := mobileRequest{}
	probedID := ""
	var probedInfo *domain.HarnessInfo
	formRev := ui.NewSignal(uint64(0))
	bumpForm := func() { formRev.Set(formRev.Peek() + 1) }
	paths := map[string]*ui.Signal[string]{}
	nameSig := ui.NewSignal(name)
	credSig := ui.NewSignal(credential)
	return pageTitle, func(w *mygo.Window) {
		ui.Watch(nameSig.Get, func(next, _ string) { name = next })
		ui.Watch(credSig.Get, func(next, _ string) { credential = next })
		device := ui.NewMemo(func() agentFormState {
			formRev.Get()
			return a.agentFormState(saved.ID)
		})
		ui.Dynamic(func() {
			device.Get()
			_ = formRev.Get()
			_ = request.signal().Get()
			_ = modelRequest.signal().Get()
			_ = probeRequest.signal().Get()
			custom := provider.ID == mobileCustomProfile
			systemMode := !custom && mode == domain.AgentProfileSystem
			keyOnly := !systemMode && provider.Installation != nil && provider.Installation.APIKeyOnly
			repair := saved.CanRepairRuntime()
			attempt := a.agentSignIns[saved.ID]
			authBusy := custom && attempt != nil && attempt.status.Phase.Active()
			if custom && drafts != nil && attempt != nil && attempt.status.Phase == domain.SignInCompleted && attempt.status.Profile != nil &&
				attempt.status.Profile.Profile != nil && attempt.status.Profile.Profile.Authorized && (!repair || completedRepairID != attempt.status.ID) {
				if !repair && saved.ID != "" {
					current := apiDraft(selectedAPI)
					choices := modelChoices(current)
					if len(choices.Models) > 0 {
						a.model.ApplyProfileModelChoices(a.model.Snapshot.DeviceID, saved.ID, choices, choices.DefaultID(strings.TrimSpace(current.Model)))
						a.save()
					}
				}
				drafts = nil
				mygo.RunOnMain(func() {
					if a.pageCurrent(w) {
						w.Pop()
					}
				})
				return
			}
			if drafts == nil {
				return
			}
			busy := request.busy || authBusy
			locked := busy || saved.ID != ""
			if systemMode && !locked && provider.ID != "" && probedID != provider.ID && a.model.Connected && a.model.WorkerMinor >= protocol.SystemProfileLifecycleMinor {
				targetID := provider.ID
				probedID = targetID
				probedInfo = nil
				probeRequest.err = ""
				a.pageJob(w, &probeRequest, "runtime.profile.probe_system", protocol.SystemProfileInput{HarnessID: targetID}, decodePage(func(info domain.HarnessInfo) error {
					if probedID == targetID {
						copied := info
						probedInfo = &copied
						bumpForm()
					}
					return nil
				}))
			}
			api := apiDraft(selectedAPI)
			apiEndpointSig := a.stringSignal("profile-api-endpoint:"+selectedAPI, &api.Endpoint)
			apiCredSig := a.stringSignal("profile-api-cred:"+selectedAPI, &api.Credential)
			apiModelSig := a.stringSignal("profile-api-model:"+selectedAPI, &api.Model)
			ui.Watch(apiModelSig.Get, func(next, _ string) {
				if id := strings.TrimSpace(next); slices.Contains(modelChoices(api).Hidden, id) {
					selection.SetVisible(id, true)
					bumpForm()
				}
			})
			executable := paths[selectedAPI]
			if executable == nil {
				executable = ui.NewSignal("")
				paths[selectedAPI] = executable
			}
			installation := customProviders[selectedAPI].Installation
			if saved.Installation != nil {
				installation = saved.Installation
			}
			if installation != nil && attempt != nil && attempt.status.Setup != nil && attempt.status.Setup.Phase == "verifying" {
				next := *installation
				next.Issue = domain.RuntimeSignInRequired
				installation = &next
				saved.Installation = installation
			}
			missing := custom && (installation == nil || installation.Issue == domain.RuntimeMissing || installation.Issue == domain.RuntimeIncompatible)
			mobilePageWithFooter(func() {
				value := provider.Name
				if value == "" {
					value = "选择 Agent"
				}
				profileFormChoice("Agent", value, func(menu *ui.Menu) {
					for _, item := range choices {
						menuChoice(menu, item.Name, item.ID == provider.ID, func() {
							provider = item
							mode, name, credential = item.ProfileModes[0], "", ""
							nameSig.Set("")
							credSig.Set("")
							selectedAPI, icon = domain.AgentResponses, assets.DefaultProfileIcon
							if _, ok := customProviders[selectedAPI]; !ok {
								selectedAPI = domain.AgentAnthropic
							}
							drafts = map[string]*domain.APIConfiguration{}
							selection = app.ProfileModelChoices{}
							modelRequest.err = ""
							probedID = ""
							probedInfo = nil
							probeRequest.err = ""
							bumpForm()
						})
					}
				}).Disabled(locked)
				if provider.ID == "" {
					return
				}
				if !custom && len(provider.ProfileModes) > 1 {
					profileFormChoice("接入方式", mobileProfileModeLabel(mode), func(menu *ui.Menu) {
						for _, choice := range provider.ProfileModes {
							menuChoice(menu, mobileProfileModeLabel(choice), choice == mode, func() { mode = choice; bumpForm() })
						}
					}).Disabled(locked)
				}
				systemMode = !custom && mode == domain.AgentProfileSystem
				keyOnly = !systemMode && provider.Installation != nil && provider.Installation.APIKeyOnly
				if systemMode {
					if probeRequest.busy {
						mobileMessage("正在检测目标设备上的系统配置…")
					} else if probeRequest.err != "" {
						mobileMessage("未能检测系统配置：" + probeRequest.err)
					} else {
						detected := provider
						if probedInfo != nil {
							detected = *probedInfo
						}
						ready := detected.State == domain.RuntimeReady ||
							detected.Account != nil && (detected.Account.Mode == "api" || detected.Account.State == "authenticated" || detected.Account.State == "configured")
						summary := "已检测到目标设备系统配置"
						if !ready {
							if detected.Installation != nil && detected.Installation.Issue == domain.RuntimeMissing {
								summary = "目标设备尚未安装运行环境"
							} else {
								summary = "检测到目标设备原生 CLI，尚未登录"
							}
						}
						if detected.Account != nil {
							var detail []string
							if detected.Account.Identity != "" {
								detail = append(detail, detected.Account.Identity)
							} else if detected.Account.Label != "" {
								detail = append(detail, detected.Account.Label)
							}
							if detected.Account.Subscription != "" {
								detail = append(detail, detected.Account.Subscription)
							}
							if len(detail) > 0 {
								summary += " · " + strings.Join(detail, " · ")
							}
						}
						mobileMessage(summary)
						mobileMessage("直接使用目标设备上的原生配置与账号，无需填写名称；添加后可随时移除，且不会删除目标设备原生目录。")
					}
					return
				}
				if keyOnly {
					plainFormRow("API Key", func() {
						profileFormInput("API Key", "输入 API Key", credSig).
							Password(true).Autocorrect(false).Capitalize(ui.CapitalizeNone).Disabled(busy)
					})
					return
				}
				plainFormRow("名称", func() {
					profileFormInput("名称", "Profile 名称", nameSig).Disabled(locked)
				})
				if custom {
					plainFormRow("图标", func() {
						mobileProfileIcon(icon, locked, func(next string) {
							if saved.ID == "" {
								icon = next
								bumpForm()
							}
						})
					})
				}
				if !custom {
					if len(provider.ProfileModes) == 1 {
						ui.Box().Key("connection-gap").Style(s.Height(8), s.NoShrink(true))
						profileFormChoice("接入方式", mobileProfileModeLabel(mode), func(menu *ui.Menu) {}).Disabled(true)
					}
					return
				}
				profileFormChoice("API 类型", mobileCustomAPILabel(selectedAPI), func(menu *ui.Menu) {
					for _, id := range []string{domain.AgentResponses, domain.AgentAnthropic} {
						if _, ok := customProviders[id]; ok {
							menuChoice(menu, mobileCustomAPILabel(id), id == selectedAPI, func() { selectedAPI = id; selection = app.ProfileModelChoices{}; modelRequest.err = ""; bumpForm() })
						}
					}
				}).Disabled(locked)
				if saved.ID == "" && a.model.WorkerMinor >= protocol.ProfileEditMinor {
					a.profileExecutableRow(w, executable, locked)
				} else if saved.ID != "" && saved.Profile != nil && a.model.WorkerMinor >= protocol.ProfileEditMinor {
					mobileRow("编辑 Profile", "", "", nil, func() {
						a.editCustomProfile(w, saved, func(out protocol.AgentSetupResult) {
							for _, info := range out.Catalog {
								if info.ID == saved.ID {
									saved = info
									nameSig.Set(info.Name)
									sent = *info.Profile
								}
							}
							apply(out)
							bumpForm()
						})
					}).Disabled(busy)
				}
				if repair {
					plainFormRow("运行环境", func() { oneLine("Claude Code · 未安装", bodyTextSize, mobilePalette.secondary) })
					return
				}
				if selectedAPI == domain.AgentResponses && plugins != nil {
					ui.DynamicOn(plugins.rev.Get, func(uint64) {
						options := plugins.providers()
						if len(options) == 0 && api.PluginID == "" {
							return
						}
						options = append([]domain.PluginAction{{Name: "手动输入"}}, options...)
						label := api.PluginID + "（不可用）"
						for _, o := range options {
							if api.PluginID == o.ID {
								label = o.Name
							}
						}
						profileFormChoice("来源", label, func(menu *ui.Menu) {
							for _, o := range options {
								menuChoice(menu, o.Name, api.PluginID == o.ID, func() {
									if api.PluginID != o.ID {
										api.PluginID = o.ID
										api.Model = ""
										apiModelSig.Set("")
										selection = app.ProfileModelChoices{}
										modelRequest.err = ""
										bumpForm()
									}
								})
							}
						}).Disabled(busy || modelRequest.busy)
					})
				}
				if api.PluginID == "" {
					placeholder := "https://api.example.com/v1"
					if selectedAPI == domain.AgentAnthropic {
						placeholder = "https://api.anthropic.com"
					}
					plainFormRow("API 地址", func() {
						profileFormInput("API 地址", placeholder, apiEndpointSig).Autocorrect(false).Capitalize(ui.CapitalizeNone).Disabled(busy)
					})
					plainFormRow("API Key", func() {
						profileFormInput("API Key", "输入 API Key", apiCredSig).Password(true).Autocorrect(false).Capitalize(ui.CapitalizeNone).Disabled(busy)
					})
				}
				plainFormRow("默认模型", func() {
					profileFormInput("模型 ID", "自动选择，或输入模型 ID", apiModelSig).Disabled(busy)
				})
				ui.Dynamic(func() {
					ep, cr := apiEndpointSig.Get(), apiCredSig.Get()
					if len(selection.Models) > 0 && selectedAPI == modelAPI && ep == modelEndpoint && cr == modelKey {
						selected := selection.DefaultID(strings.TrimSpace(apiModelSig.Get()))
						profileFormChoice("选择默认模型", selected, func(menu *ui.Menu) {
							for _, model := range selection.Models {
								title := model.ID
								if ctxLabel := domain.FormatContextWindow(model.ContextWindow); ctxLabel != "" {
									title += " · " + ctxLabel
								}
								menuChoice(menu, title, model.ID == selected, func() {
									selection.SetVisible(model.ID, true)
									api.Model = model.ID
									apiModelSig.Set(model.ID)
									bumpForm()
								})
							}
						}).Disabled(busy)
						profileFormChoice("模型菜单", fmt.Sprintf("已选 %d / %d", len(selection.Models)-len(selection.Hidden), len(selection.Models)), func(menu *ui.Menu) {
							menu.Item("全选").OnClick(func() { selection.Hidden = nil; bumpForm() })
							for _, model := range selection.Models {
								visible := !slices.Contains(selection.Hidden, model.ID)
								menuChoice(menu, model.ID, visible, func() {
									selection.SetVisible(model.ID, !visible)
									if slices.Contains(selection.Hidden, model.ID) && strings.TrimSpace(api.Model) == model.ID {
										api.Model = ""
										apiModelSig.Set("")
									}
									bumpForm()
								})
							}
						}).Disabled(busy)
					}
					action("获取模型", func() {
						id, endpoint, key, plugin := selectedAPI, api.Endpoint, api.Credential, api.PluginID
						input := protocol.ProfileModelInput{HarnessID: id, API: mobilePluginAPI(*api)}
						a.pageJob(w, &modelRequest, "runtime.profile.models", input, decodePage(func(out []domain.Model) error {
							if id != selectedAPI || drafts[id] != api || api.Endpoint != endpoint || api.Credential != key || api.PluginID != plugin {
								return nil
							}
							if len(out) == 0 {
								return errors.New("未获取到模型，可手动输入模型 ID")
							}
							selection = modelChoices(api)
							selection.Refresh(out)
							modelAPI, modelEndpoint, modelKey = id, endpoint, key
							bumpForm()
							return nil
						}))
					}).Style(s.AlignSelf(s.End)).Disabled(busy || modelRequest.busy || !a.model.Connected || api.PluginID == "" && (strings.TrimSpace(ep) == "" || strings.TrimSpace(cr) == ""))
				})
				modelRequest.status()
				engine := "Codex"
				if selectedAPI == domain.AgentAnthropic {
					engine = "Claude Code"
				}
				status := "已就绪"
				if missing {
					status = "未安装"
				}
				plainFormRow("运行环境", func() { oneLine(engine+" · "+status, bodyTextSize, mobilePalette.secondary) })
			}, func() {
				request.status()
				if provider.ID == "" {
					return
				}
				caption := "创建"
				if systemMode {
					caption = "添加系统配置"
					if probedInfo != nil && probedInfo.State != domain.RuntimeReady &&
						!(probedInfo.Account != nil && (probedInfo.Account.Mode == "api" || probedInfo.Account.State == "authenticated" || probedInfo.Account.State == "configured")) {
						caption = "添加并登录"
					}
				}
				if keyOnly || custom {
					caption = "创建并连接"
				}
				if !custom && !systemMode && !keyOnly && provider.Installation != nil && provider.Installation.AutoInstall && provider.Installation.Issue == domain.RuntimeMissing {
					caption = "安装并登录"
				}
				if missing && (saved.Profile == nil || saved.Profile.Executable == "") {
					caption = "安装并连接"
				}
				if custom && saved.ID != "" && !missing {
					caption = "重试连接"
				}
				if repair {
					caption = "安装运行环境"
				}
				if authBusy {
					message := "正在准备运行环境"
					if setup := attempt.status.Setup; setup != nil {
						if setup.Phase == "verifying" {
							message = "正在验证 API 连接"
						}
						if setup.Phase == "downloading" && setup.Total > 0 {
							message = "正在下载运行环境"
							ui.ProgressBar(float64(setup.Downloaded) / float64(setup.Total)).Style(s.Width(s.Fill))
						}
					}
					mobileMessage(message)
					action("取消", func() {
						a.sendAgentSignIn(attempt, "cancel", protocol.SignInInput{ID: attempt.status.ID, HarnessID: saved.ID})
					}).Disabled(func() bool { a.signals().signInRev.Get(); return attempt.pending })
				} else if custom && attempt != nil {
					errMsg := attempt.message
					if errMsg == "" {
						errMsg = attempt.status.Message
					}
					if errMsg != "" {
						label(friendlyMobileError(errMsg), captionTextSize, mobilePalette.warning).Role(ui.RoleStatus).Style(s.Padding(4, 0))
					}
				}
				if custom && saved.ID != "" && !authBusy && !repair && a.model.WorkerMinor >= protocol.RuntimeAgentSelectionMinor {
					action("停用此 Profile", func() {
						disabled := false
						a.pageJob(w, &request, "runtime.agent.selection", protocol.RuntimeAgentSelection{HarnessID: saved.ID, Enabled: &disabled},
							decodePage(func(result protocol.AgentSetupResult) error {
								if !result.Ready {
									if result.Error != "" {
										return errors.New(friendlyMobileError(result.Error))
									}
									return errors.New("设备未确认停用此 Profile")
								}
								apply(result)
								w.Pop()
								return nil
							}))
					}).Style(s.AlignSelf(s.Start)).Disabled(busy || !a.model.Connected)
				}
				submit := func() {
					if systemMode {
						targetID := provider.ID
						a.pageJob(w, &request, "runtime.profile.add_system", protocol.SystemProfileInput{HarnessID: targetID}, decodePage(func(result protocol.AgentSetupResult) error {
							index := slices.IndexFunc(result.Catalog, func(info domain.HarnessInfo) bool {
								return info.ID == targetID && info.HasExplicitSystemProfile()
							})
							if !result.Ready || index < 0 {
								return errors.New("设备未确认已添加的系统配置")
							}
							apply(result)
							w.Pop()
							return nil
						}))
						return
					}
					if repair {
						if !a.startAgentSignIn(saved, domain.SignInAPI, &domain.APIConfiguration{InstallRuntime: true}) {
							request.err = "未能开始安装，请重试"
							request.bump()
						}
						return
					}
					connect := func(info domain.HarnessInfo) error {
						configuration := domain.APIConfiguration{Credential: credential}
						if custom {
							configuration = mobilePluginAPI(*api)
							configuration.Model = modelChoices(api).DefaultID(strings.TrimSpace(api.Model))
							configuration.InstallRuntime = missing && (info.Profile == nil || info.Profile.Executable == "")
						}
						if !a.startAgentSignIn(info, domain.SignInAPI, &configuration) {
							return errors.New("未能发起 API 连接，请重试")
						}
						return nil
					}
					if custom && saved.ID != "" {
						if err := connect(saved); err != nil {
							request.err = err.Error()
							request.bump()
						}
						return
					}
					input := domain.AgentProfile{ID: sent.ID, Name: strings.TrimSpace(name), HarnessID: provider.ID, Mode: mode}
					if keyOnly {
						input.Name = provider.Name
					}
					if custom {
						input.HarnessID, input.Icon = selectedAPI, icon
						if a.model.WorkerMinor >= protocol.ProfileEditMinor {
							input.Executable = strings.TrimSpace(executable.Peek())
						}
					}
					if input.ID == "" || input != sent {
						input.ID = domain.NewID()
					}
					sent = input
					a.pageJob(w, &request, "runtime.profile.create", input, decodePage(func(result protocol.AgentSetupResult) error {
						index := slices.IndexFunc(result.Catalog, func(info domain.HarnessInfo) bool { return info.ID == input.ID && info.Profile != nil })
						if !result.Ready || index < 0 {
							return errors.New("设备未确认新建的 Profile")
						}
						apply(result)
						newProfile := result.Catalog[index]
						if custom {
							saved = newProfile
							bumpForm()
							return connect(newProfile)
						}
						if keyOnly && !newProfile.Profile.Authorized {
							if err := connect(newProfile); err != nil {
								return err
							}
							credential = ""
							credSig.Set("")
						}
						w.Pop()
						return nil
					}))
				}
				ui.DynamicOn(func() bool { return custom && saved.ID == "" && strings.TrimSpace(executable.Get()) != "" }, func(explicit bool) {
					title := caption
					if explicit {
						title = "创建并连接"
					}
					primaryAction(title, submit).Disabled(func() bool {
						return busy || !a.model.Connected || (!systemMode && (keyOnly && strings.TrimSpace(credSig.Get()) == "" ||
							!keyOnly && strings.TrimSpace(nameSig.Get()) == "" || custom && !repair &&
							(api.PluginID == "" && (strings.TrimSpace(apiEndpointSig.Get()) == "" || strings.TrimSpace(apiCredSig.Get()) == "") || modelRequest.busy)))
					})
				})
			})
		})
	}
}

func (a *mobileApp) profileExecutableRow(w *mygo.Window, value *ui.Signal[string], disabled bool) {
	plainFormRow("可执行文件", func() {
		profileFormInput("Profile 可执行文件", "留空自动检测", value).Autocorrect(false).Capitalize(ui.CapitalizeNone).Disabled(disabled)
		iconButton("选择可执行文件", folderSymbol, inlineIconSize, func() {
			initial := ""
			if file := strings.TrimSpace(value.Peek()); path.IsAbs(file) {
				initial = path.Dir(file)
			}
			a.openDevicePicker(w, initial, true, func(next string) { value.Set(next) })
		}).Disabled(disabled)
	})
}

func profileEditConfirmed(in protocol.ProfileEditInput, out protocol.AgentSetupResult) bool {
	return out.Ready && slices.ContainsFunc(out.Catalog, func(h domain.HarnessInfo) bool {
		p := h.Profile
		return h.ID == in.ID && p != nil && p.HarnessID == in.Previous.HarnessID && p.Name == in.Name && p.Executable == in.Executable && p.SystemPrompt == in.SystemPrompt && p.UsageNotes == in.UsageNotes
	})
}

func (a *mobileApp) editCustomProfile(parent *mygo.Window, info domain.HarnessInfo, apply func(protocol.AgentSetupResult)) {
	if info.Profile == nil || !domain.IsCustomAgent(info.Profile.HarnessID) || a.model.WorkerMinor < protocol.ProfileEditMinor {
		return
	}
	previous := *info.Profile
	name, pathSig, notes, prompt := ui.NewSignal(previous.Name), ui.NewSignal(previous.Executable), ui.NewSignal(previous.UsageNotes), ui.NewSignal(previous.SystemPrompt)
	m, epoch := a.model, a.model.ConnectionEpoch
	var req mobileRequest
	var w *mygo.Window
	w = a.page("编辑 Profile", func() {
		online := ui.NewMemo(func() bool {
			a.signals().devicesRev.Get()
			return a.model == m && m.Connected && m.ConnectionEpoch == epoch
		})
		ui.Dynamic(func() {
			req.signal().Get()
			stale := a.model != m || m.ConnectionEpoch != epoch
			blocked := !online.Get() || req.busy || stale
			mobilePageWithFooter(func() {
				mobilePageContext(a.deviceName() + " · " + mobileCustomAPILabel(previous.HarnessID))
				plainFormRow("名称", func() { profileFormInput("名称", "Profile 名称", name).Disabled(blocked) })
				a.profileExecutableRow(w, pathSig, blocked)
				mobileSection("适用场景")
				mobileTextField(notes, "适用场景", "例如，审查代码和测试").Disabled(blocked)
				mobileGroupHeading("编排系统提示词")
				mobileTextArea(prompt, "编排系统提示词").Style(s.Width(s.Fill), s.Height(200)).Disabled(blocked)
				if stale {
					mobileMessage("连接已变化，请重新打开 Profile")
				}
				req.status()
			}, func() {
				primaryAction("保存", func() {
					if a.model != m || m.ConnectionEpoch != epoch {
						req.err = "连接已变化，请重新打开 Profile"
						req.bump()
						return
					}
					in := protocol.ProfileEditInput{ID: info.ID, Previous: previous, Name: strings.TrimSpace(name.Peek()), Executable: strings.TrimSpace(pathSig.Peek()), UsageNotes: strings.TrimSpace(notes.Peek()), SystemPrompt: strings.TrimSpace(prompt.Peek())}
					a.pageJob(w, &req, "runtime.profile.edit", in, decodePage(func(out protocol.AgentSetupResult) error {
						if m.ConnectionEpoch != epoch || !a.pageCurrent(parent) || !profileEditConfirmed(in, out) {
							return errors.New("设备未确认 Profile 修改，请重新读取")
						}
						out.Readiness.Sessions = m.Readiness.Sessions
						m.Readiness = redactRuntimeReadiness(out.Readiness)
						apply(out)
						w.Pop()
						return nil
					}))
				}).Style(s.Width(s.Fill)).Disabled(func() bool { return blocked || strings.TrimSpace(name.Get()) == "" })
			})
		})
	})
	a.pushNative(parent, w)
}
