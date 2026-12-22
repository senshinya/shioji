package ui

import (
	"encoding/json"
	"errors"
	"strings"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
	"shioji/internal/ui/assets"
)

const customProfileChoice = "custom-profile"

func profileChoice(id string) string {
	if domain.IsCustomAgent(id) {
		return customProfileChoice
	}
	return id
}

func customRuntimeName(id string) string {
	if id == domain.AgentAnthropic {
		return "Claude Code"
	}
	return "Codex"
}

func (p *deviceProfileEditor) runtimeInfo(e *deviceAgentEditor) *domain.RuntimeInstallation {
	if p.info.Installation != nil {
		return p.info.Installation
	}
	if p.draft.Mode == domain.AgentProfileSystem && p.systemProbe != nil && p.systemProbe.Installation != nil {
		return p.systemProbe.Installation
	}
	for _, info := range e.catalog {
		if info.ID == p.draft.HarnessID {
			return info.Installation
		}
	}
	return nil
}

func (p *deviceProfileEditor) needsRuntime(e *deviceAgentEditor) bool {
	install := p.runtimeInfo(e)
	return install == nil || install.Issue == domain.RuntimeMissing || install.Issue == domain.RuntimeIncompatible
}

func (p *deviceProfileEditor) autoInstallRuntime(e *deviceAgentEditor) bool {
	install := p.runtimeInfo(e)
	return install != nil && install.AutoInstall
}

func (v *View) customProfileFields(t *n.Theme, state *app.DeviceState, e *deviceAgentEditor, p *deviceProfileEditor, disabled bool, onSubmit func(), bump func()) {
	fieldPrefix := "profile-auth:" + p.key + ":" + p.draft.HarnessID
	endpointSig := v.stringSignal(fieldPrefix+":endpoint", &p.auth.apiEndpoint)
	credSig := v.stringSignal(fieldPrefix+":cred", &p.auth.apiCredential)
	modelSig := v.stringSignal(fieldPrefix+":model", &p.auth.apiModel)
	menuKey := "profile-api-models:" + p.key
	openSig := v.menuOpenSignal(menuKey)

	if p.draft.HarnessID == domain.AgentResponses {
		v.pluginProfileSource(t, p, disabled, bump)
	}
	if p.auth.pluginID == "" {
		deviceProfileRow("API 地址", func() {
			placeholder := "https://api.example.com/v1"
			if p.draft.HarnessID == domain.AgentAnthropic {
				placeholder = "https://api.anthropic.com"
			}
			var field *n.TextInputElement
			field = setupField("输入 API 地址", endpointSig, placeholder, disabled).OnSubmit(func() {
				if !field.Composing() && onSubmit != nil {
					onSubmit()
				}
			})
		})
		v.agentAPIKeyField(fieldPrefix, deviceProfileRow, &p.auth, disabled, true, onSubmit)
	}
	deviceProfileRow("模型 ID", func() {
		n.Row().Style(s.Width(s.Fill), s.Gap(4), s.Align(s.Center)).Children(func() {
			var field *n.TextInputElement
			field = configurationTextField(modelSig).
				Placeholder("输入模型 ID").
				OnSubmit(func() {
					if !field.Composing() && onSubmit != nil {
						onSubmit()
					}
				})
			field.Style(s.Grow(1), s.MinWidth(0)).Label("模型 ID").Disabled(disabled)
			label := "获取模型"
			if p.loadingModels {
				label = "读取中…"
			}
			trigger := configurationAction(label).
				Disabled(func() bool {
					return disabled || p.loadingModels || p.auth.pluginID == "" && (strings.TrimSpace(endpointSig.Get()) == "" || strings.TrimSpace(credSig.Get()) == "")
				})
			trigger.OnClick(func() {
				if openSig.Peek() {
					openSig.Set(false)
				} else {
					v.loadProfileModels(state, p)
				}
			})
			n.Watch(func() [2]string {
				return [2]string{endpointSig.Get(), credSig.Get()}
			}, func(vals, _ [2]string) {
				if p.modelEndpoint != vals[0] || p.modelCredential != vals[1] {
					if openSig.Peek() {
						openSig.Set(false)
					}
				}
			})
			popover(trigger, openSig, func(panel n.Element) {
				compactMenuSurface(panel, t).Style(s.Width(280)).Role(n.RoleMenu).Children(func() {
					n.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(280)).Children(func() {
						n.Column().Style(s.Width(s.Fill)).FocusGroup(n.Vertical).Children(func() {
							for i, model := range p.models {
								model := model
								row := control(compactMenuRowRadius).Key(model.ID).Style(s.Width(s.Fill), s.MinHeight(compactMenuRowHeight), s.Padding(0, compactMenuRowInset, 0, compactMenuRowInset)).Label(model.ID).Role(n.RoleMenuItemRadio).Checked(func() bool { return modelSig.Get() == model.ID })
								if i == 0 {
									row.AutoFocus()
								}
								row.Children(func() {
									n.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Baseline)).Children(func() {
										detail := model.ID
										if model.Name == model.ID {
											detail = ""
										}
										if ctxLabel := domain.FormatContextWindow(model.ContextWindow); ctxLabel != "" {
											if detail == "" {
												detail = ctxLabel
											} else {
												detail += " · " + ctxLabel
											}
										}
										compactMenuChoiceText(t, model.Name, detail)
									})
								})
								row.OnClick(func() {
									p.auth.apiModel = model.ID
									modelSig.Set(model.ID)
									openSig.Set(false)
									field.Focus()
								})
							}
						})
					})
				})
			})
		})
	})
	if p.modelError != "" && p.modelEndpoint == p.auth.apiEndpoint && p.modelCredential == p.auth.apiCredential {
		configurationFormControlBlock(configurationProfileForm, func() {
			n.Column().Style(s.Width(s.Fill), s.Padding(0, 0, 6, 0)).Children(func() {
				configurationFieldError(p.modelError)
			})
		})
	}
}

func (v *View) loadProfileModels(state *app.DeviceState, p *deviceProfileEditor) {
	p.modelRequest++
	request, epoch := p.modelRequest, state.ConnectionEpoch
	id := p.draft.HarnessID
	endpoint, key := p.auth.apiEndpoint, p.auth.apiCredential
	p.modelEndpoint, p.modelCredential = endpoint, key
	p.loadingModels, p.modelError = true, ""
	p.models = nil
	v.bump(v.signals().devicesRev)
	in := protocol.ProfileModelInput{HarnessID: id, API: *p.profileAPI()}
	if !v.do(app.Job{ConnectionID: p.key, Method: "runtime.profile.models", Input: in, Apply: func(m *app.Model, body json.RawMessage, err error) {
		defer func() {
			v.bump(v.signals().devicesRev)
			v.Sync()
		}()
		if p.modelRequest != request || v.deviceProfile != p {
			return
		}
		p.loadingModels = false
		current := m.DeviceStates[p.key]
		if current == nil || epoch != current.ConnectionEpoch || p.draft.HarnessID != id || p.auth.pluginID != in.API.PluginID || p.auth.apiEndpoint != endpoint || p.auth.apiCredential != key {
			return
		}
		if err == nil {
			err = json.Unmarshal(body, &p.models)
		}
		if err != nil || len(p.models) == 0 {
			p.modelError = "无法读取模型列表，可直接输入模型 ID。"
			if err != nil {
				var remote *protocol.RemoteError
				if errors.As(err, &remote) {
					p.modelError = remote.Message
				}
			}
			return
		}
		v.menuOpenSignal("profile-api-models:" + p.key).Set(true)
	}}) {
		p.loadingModels = false
		p.modelError = "设备操作繁忙，可直接输入模型 ID。"
		v.bump(v.signals().devicesRev)
	}
}

func (v *View) profileIconPicker(t *n.Theme, key, selected string, disabled bool, choose func(string)) {
	menuKey := "profile-icon:" + key
	openSig := v.menuOpenSignal(menuKey)
	n.Row().Style(s.Width(s.Fill), s.Gap(8), s.Padding(0, configurationFieldInset, 0, configurationFieldInset), s.Align(s.Center)).Children(func() {
		profileIconView(selected, 16, s.Palette.TextMuted)
		trigger := configurationAction("选择图标").Disabled(disabled)
		trigger.OnClick(func() {
			openSig.Set(!openSig.Peek())
		})
		popover(trigger, openSig, func(panel n.Element) {
			compactMenuSurface(panel, t).Style(s.Padding(4), s.Width(128)).Role(n.RoleMenu).Children(func() {
				n.Row().Style(s.Gap(2)).FocusGroup(n.Horizontal).Children(func() {
					for _, item := range assets.ProfileIconChoices {
						item := item
						checked := selected == item.ID
						btnAttrs := []s.Attr{s.Width(28), s.Height(28)}
						if checked {
							btnAttrs = append(btnAttrs, s.Background(colorMenuSelection))
						}
						button := control(5).Key(item.ID).Style(btnAttrs...).Label(item.Name).Tooltip(item.Name).
							Role(n.RoleMenuItemRadio).Checked(checked)
						if checked {
							button.AutoFocus()
						}
						button.Children(func() {
							size := float32(16)
							// The Anthropic artwork fills its viewBox. The other marks have inset ink.
							if item.ID == "claude" {
								size = 11
							}
							profileIconView(item.ID, size, s.Palette.TextMuted)
						})
						button.OnClick(func() {
							choose(item.ID)
							openSig.Set(false)
							trigger.Focus()
						})
					}
				})
			})
		})
	})
}

func profileIconView(value string, size float32, color s.Color) n.Element {
	c := n.Current()
	if picture := app.AgentProfileIconImage(value); picture != nil {
		return n.Image(n.NewBitmap(picture)).Fit(n.Contain).Style(s.Width(size), s.Height(size))
	}
	theme := n.Untrack(c.Theme)
	if _, branded := assets.HarnessBrandColor(value, theme.Dark); branded || value == "antigravity" {
		return renderColoredHarnessIcon(theme, value, size)
	}
	return n.Icon(harnessIcon(domain.HarnessDescriptor{Icon: value})).Style(s.Width(size), s.Height(size), s.TextColor(color))
}

func (v *View) saveDeviceProfileIcon(key string, e *deviceAgentEditor, info domain.HarnessInfo, icon string) {
	current := v.Model.DeviceStates[key]
	if current == nil || info.Profile == nil || e.busy || !current.Connected {
		return
	}
	epoch := current.ConnectionEpoch
	e.busy, e.error = true, ""
	v.bump(v.signals().devicesRev)
	in := protocol.ProfileIconInput{ID: info.ID, Previous: info.Profile.Icon, Icon: icon}
	if !v.do(app.Job{ConnectionID: key, Method: "runtime.profile.icon", Input: in, Apply: func(m *app.Model, raw json.RawMessage, err error) {
		defer func() {
			v.bump(v.signals().devicesRev)
			v.Sync()
		}()
		e.busy = false
		state := m.DeviceStates[key]
		if state == nil || state.ConnectionEpoch != epoch {
			return
		}
		var out protocol.AgentSetupResult
		if err == nil {
			err = json.Unmarshal(raw, &out)
		}
		if err != nil {
			e.error = err.Error()
			return
		}
		if !out.Ready {
			e.error = out.Error
			return
		}
		e.applyDeviceProfileCatalog(m, state, out)
	}}) {
		e.busy, e.error = false, "设备操作繁忙，请重试"
		v.bump(v.signals().devicesRev)
	}
}
