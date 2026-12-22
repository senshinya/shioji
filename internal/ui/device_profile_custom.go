package ui

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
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
	deviceProfileRow("默认模型", func() {
		n.Row().Style(s.Width(s.Fill), s.Gap(4), s.Align(s.Center)).Children(func() {
			var field *n.TextInputElement
			field = configurationTextField(modelSig).
				Placeholder("自动选择，或输入模型 ID").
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
			trigger.OnClick(func() { v.loadProfileModels(state, p) })
		})
	})
	n.Dynamic(func() {
		if len(p.models) == 0 || endpointSig.Get() != p.modelEndpoint || credSig.Get() != p.modelCredential {
			return
		}
		v.profileModelChoices(t, p, modelSig, disabled)
	})
	if p.modelError != "" && p.modelEndpoint == p.auth.apiEndpoint && p.modelCredential == p.auth.apiCredential {
		configurationFormControlBlock(configurationProfileForm, func() {
			n.Column().Style(s.Width(s.Fill), s.Padding(0, 0, 6, 0)).Children(func() {
				configurationFieldError(p.modelError)
			})
		})
	}
}

func (p *deviceProfileEditor) modelChoices() app.ProfileModelChoices {
	if p.auth.apiEndpoint != p.modelEndpoint || p.auth.apiCredential != p.modelCredential {
		return app.ProfileModelChoices{}
	}
	return app.ProfileModelChoices{Models: p.models, Hidden: p.hiddenModels}
}

func (v *View) profileModelChoices(t *n.Theme, p *deviceProfileEditor, modelSig *n.Signal[string], disabled bool) {
	rev := n.NewSignal(0)
	n.Watch(modelSig.Get, func(next, _ string) {
		choices := p.modelChoices()
		if id := strings.TrimSpace(next); slices.Contains(choices.Hidden, id) {
			choices.SetVisible(id, true)
			p.hiddenModels = choices.Hidden
			rev.Set(rev.Peek() + 1)
		}
	})
	selected := func() string {
		rev.Get()
		return p.modelChoices().DefaultID(strings.TrimSpace(modelSig.Get()))
	}
	deviceProfileRow("模型菜单", func() {
		n.Row().Style(s.Width(s.Fill), s.Padding(0, configurationFieldInset), s.Align(s.Center)).Children(func() {
			n.Dynamic(func() {
				rev.Get()
				n.Text(fmt.Sprintf("已选 %d / %d", len(p.models)-len(p.hiddenModels), len(p.models))).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
			})
			n.Box().Style(s.Grow(1))
			configurationAction("全选").Disabled(func() bool { rev.Get(); return disabled || len(p.hiddenModels) == 0 }).OnClick(func() {
				p.hiddenModels = nil
				rev.Set(rev.Peek() + 1)
			})
		})
	})
	configurationFormControlBlock(configurationProfileForm, func() {
		n.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(132)).Children(func() {
			n.Column().Style(s.Width(s.Fill)).Children(func() {
				for _, m := range p.models {
					n.Row().Key(m.ID).Style(s.Width(s.Fill), s.Height(32), s.Gap(8), s.Padding(0, configurationFieldInset), s.Align(s.Center)).Children(func() {
						checked := n.NewSignal(!slices.Contains(p.hiddenModels, m.ID))
						n.Watch(func() bool { rev.Get(); return !slices.Contains(p.hiddenModels, m.ID) }, func(next, prev bool) { checked.Set(next) })
						configurationCheckbox(checked, "", n.Font{Family: t.Font, Size: 13}, modelName(m)).Label("显示 " + m.ID).Disabled(func() bool {
							rev.Get()
							return disabled || checked.Get() && len(p.models)-len(p.hiddenModels) == 1
						}).OnChange(func() {
							choices := p.modelChoices()
							choices.SetVisible(m.ID, checked.Peek())
							p.hiddenModels = choices.Hidden
							if !checked.Peek() && strings.TrimSpace(modelSig.Peek()) == m.ID {
								p.auth.apiModel = ""
								modelSig.Set("")
							}
							rev.Set(rev.Peek() + 1)
						})
						control(compactMenuRowRadius).Style(s.Grow(1), s.MinWidth(0), s.Height(28)).Label(m.ID).Tooltip("设为默认模型 · " + m.ID).Disabled(disabled).OnClick(func() {
							choices := p.modelChoices()
							choices.SetVisible(m.ID, true)
							p.hiddenModels = choices.Hidden
							p.auth.apiModel = m.ID
							modelSig.Set(m.ID)
							rev.Set(rev.Peek() + 1)
						}).Children(func() {
							n.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
								n.Text(modelName(m)).Style(s.Grow(1), s.MinWidth(0), s.FontSize(13), s.SingleLine(true), s.TextColor(func() s.Color {
									if checked.Get() {
										return s.Palette.Text
									}
									return s.Palette.TextMuted
								})).TooltipTruncated()
								if ctx := domain.FormatContextWindow(m.ContextWindow); ctx != "" {
									n.Text(ctx).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
								}
								n.Dynamic(func() {
									if selected() == m.ID {
										n.Text("默认").Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
									}
								})
							})
						})
					})
				}
			})
		})
	})
}

func (v *View) loadProfileModels(state *app.DeviceState, p *deviceProfileEditor) {
	p.modelRequest++
	request, epoch := p.modelRequest, state.ConnectionEpoch
	id := p.draft.HarnessID
	endpoint, key := p.auth.apiEndpoint, p.auth.apiCredential
	if endpoint != p.modelEndpoint || key != p.modelCredential {
		p.models, p.hiddenModels = nil, nil
	}
	p.modelEndpoint, p.modelCredential = endpoint, key
	p.loadingModels, p.modelError = true, ""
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
			var models []domain.Model
			err = json.Unmarshal(body, &models)
			if err == nil {
				choices := p.modelChoices()
				choices.Refresh(models)
				p.models, p.hiddenModels = choices.Models, choices.Hidden
			}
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
