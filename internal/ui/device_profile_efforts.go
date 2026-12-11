package ui

import (
	"encoding/json"
	"errors"
	"slices"
	"strconv"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

var contextWindowPresets = []int64{128_000, 200_000, 1_000_000}

func (v *View) deviceProfileEfforts(t *n.Theme, key string, e *deviceAgentEditor, info domain.HarnessInfo, disabled bool, minor int) {
	if minor < protocol.ProfileEffortsMinor || info.Profile == nil || !info.Profile.Authorized || !info.Profile.SupportsEffortOverrides() {
		return
	}
	index := slices.IndexFunc(info.Models, func(model domain.Model) bool { return model.ID == e.effortModel })
	if index < 0 {
		index = max(0, slices.IndexFunc(info.Models, func(model domain.Model) bool { return model.Default }))
	}
	model := info.Models[index]
	disabled = disabled || info.State != domain.RuntimeReady || v.Controller == nil
	if e.effortDrafts == nil {
		e.effortDrafts = make(map[string]*app.ProfileEffortDraft)
	}
	draft := e.effortDrafts[model.ID]
	if draft == nil {
		draft = &app.ProfileEffortDraft{}
		e.effortDrafts[model.ID] = draft
	}
	draft.Sync(info, model)
	effortSig := v.stringSignal("profile-effort:"+key+":"+info.ID+":"+model.ID, &draft.Text)
	n.Column().Style(s.Width(s.Fill), s.BorderColor(s.Palette.Border), s.BorderWidth(.5, 0, 0, 0), s.Margin(12, 0, 0, 0), s.Padding(8, 0, 0, 0)).Children(func() {
		if len(info.Models) > 1 {
			deviceConfigRow("配置模型", func() {
				trigger := configurationChoiceField("选择配置模型", modelName(model), disabled)
				choices := make([]menuChoice, 0, len(info.Models))
				for _, entry := range info.Models {
					entry := entry
					choices = append(choices, menuChoice{id: entry.ID, name: modelName(entry), checked: entry.ID == model.ID, choose: func() {
						e.effortModel, e.effortError, e.contextWindowError = entry.ID, "", ""
						v.bump(v.signals().devicesRev)
					}})
				}
				v.choiceMenu(t, "profile-effort-model:"+key+":"+info.ID, trigger, choices)
			})
		}
		deviceConfigRow("推理档位", func() {
			n.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
				var field *n.TextInputElement
				field = configurationTextField(effortSig).
					Placeholder("用逗号分隔").
					OnSubmit(func() {
						if !disabled && !field.Composing() && draft.Changed() {
							v.saveProfileEffort(key, e, draft.Input(info.ID, model.ID, false))
						}
					})
				field.Style(s.Grow(1), s.MinWidth(0)).Label("推理档位").Disabled(disabled)
				configurationAction("保存").Label("保存推理档位").Disabled(func() bool {
					_ = effortSig.Get()
					return disabled || draft.Manual() && !draft.Changed()
				}).OnClick(func() {
					if !disabled {
						v.saveProfileEffort(key, e, draft.Input(info.ID, model.ID, false))
					}
				})
			})
		})
		deviceConfigRow("", func() {
			n.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
				mode := "自动"
				if draft.Manual() {
					mode = "手工配置"
				}
				n.Text(mode).Style(s.Padding(0, configurationFieldInset, 0, configurationFieldInset), s.TextColor(s.Palette.TextMuted), s.FontSize(configurationValueSize), s.Grow(1))
				n.Show(func() bool {
					_ = effortSig.Get()
					return draft.Changed()
				}, func() {
					configurationAction("撤销").Label("撤销推理档位修改").Disabled(disabled).OnClick(func() {
						*draft = app.ProfileEffortDraft{}
						draft.Sync(info, model)
						effortSig.Set(draft.Text)
						e.effortError = ""
						v.bump(v.signals().devicesRev)
					})
				})
				if draft.Manual() {
					configurationAction("恢复自动").Disabled(disabled).OnClick(func() {
						v.saveProfileEffort(key, e, draft.Input(info.ID, model.ID, true))
					})
				}
			})
		})
		if e.effortError != "" {
			configurationFormControlBlock(configurationDeviceForm, func() {
				configurationFieldError(e.effortError)
			})
		}
		if minor >= protocol.ProfileContextWindowMinor && info.Profile.SupportsContextWindowOverrides() {
			v.deviceProfileContextWindow(t, key, e, info, model, disabled)
		}
	})
}

func (v *View) deviceProfileContextWindow(t *n.Theme, key string, e *deviceAgentEditor, info domain.HarnessInfo, model domain.Model, disabled bool) {
	if e.contextWindowDrafts == nil {
		e.contextWindowDrafts = make(map[string]*app.ProfileContextWindowDraft)
	}
	draft := e.contextWindowDrafts[model.ID]
	if draft == nil {
		draft = &app.ProfileContextWindowDraft{}
		e.contextWindowDrafts[model.ID] = draft
	}
	draft.Sync(info, model)
	ctxSig := v.stringSignal("profile-ctxwin:"+key+":"+info.ID+":"+model.ID, &draft.Text)
	submit := func() {
		in, err := draft.Input(info.ID, model.ID, false)
		if err != nil {
			e.contextWindowError = err.Error()
			v.bump(v.signals().devicesRev)
			return
		}
		v.saveProfileContextWindow(key, e, in)
	}
	n.Column().Style(s.Width(s.Fill), s.Margin(4, 0, 0, 0)).Children(func() {
		deviceConfigRow("上下文窗口", func() {
			n.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
				var field *n.TextInputElement
				field = configurationTextField(ctxSig).
					Placeholder("如 200000 或 1M（留空为自动）").
					OnSubmit(func() {
						if !disabled && !field.Composing() && draft.Changed() {
							submit()
						}
					})
				field.Style(s.Grow(1), s.MinWidth(0)).Label("上下文窗口").Disabled(disabled)
				configurationAction("保存").Label("保存上下文窗口").Disabled(func() bool {
					_ = ctxSig.Get()
					return disabled || !draft.Changed()
				}).OnClick(func() {
					if !disabled {
						submit()
					}
				})
			})
		})
		configurationFormControlBlock(configurationDeviceForm, func() {
			n.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center), s.Padding(2, 0, 4, 0)).Children(func() {
				for _, preset := range contextWindowPresets {
					preset := preset
					label := domain.FormatContextWindow(preset)
					activeFn := func() bool {
						parsed, parsedErr := domain.ParseContextWindow(ctxSig.Get())
						return parsedErr == nil && parsed == preset
					}
					configurationAction(label).Label("设为 " + label).Disabled(disabled).Style(
						s.When(activeFn, s.Of(s.Background(s.Palette.Text.Alpha(.08)), s.TextColor(s.Palette.Text))),
					).OnClick(func() {
						if !disabled {
							draft.Text = strconv.FormatInt(preset, 10)
							ctxSig.Set(draft.Text)
							e.contextWindowError = ""
							v.bump(v.signals().devicesRev)
						}
					})
				}
			})
		})
		configurationFormControlBlock(configurationDeviceForm, func() {
			n.Row().Style(s.Width(s.Fill), s.MinHeight(configurationRowHeight), s.Gap(6), s.Align(s.Center)).Children(func() {
				mode := "自动"
				if draft.Manual() {
					mode = "手工配置 · " + domain.FormatContextWindow(model.ContextWindow)
				} else if label := domain.FormatContextWindow(model.ContextWindow); label != "" {
					mode = "自动 · 网关 " + label
				}
				n.Text(mode).Style(s.Padding(0, configurationFieldInset, 0, configurationFieldInset), s.TextColor(s.Palette.TextMuted), s.FontSize(configurationValueSize), s.Grow(1))
				n.Show(func() bool {
					_ = ctxSig.Get()
					return draft.Changed()
				}, func() {
					configurationAction("撤销").Label("撤销上下文窗口修改").Disabled(disabled).OnClick(func() {
						*draft = app.ProfileContextWindowDraft{}
						draft.Sync(info, model)
						ctxSig.Set(draft.Text)
						e.contextWindowError = ""
						v.bump(v.signals().devicesRev)
					})
				})
				if draft.Manual() {
					configurationAction("恢复自动").Label("恢复上下文窗口为自动").Disabled(disabled).OnClick(func() {
						in, _ := draft.Input(info.ID, model.ID, true)
						v.saveProfileContextWindow(key, e, in)
					})
				}
			})
		})
		if e.contextWindowError != "" {
			configurationFormControlBlock(configurationDeviceForm, func() {
				configurationFieldError(e.contextWindowError)
			})
		}
	})
}

func (v *View) saveProfileContextWindow(key string, e *deviceAgentEditor, in protocol.ProfileContextWindowInput) {
	state := v.deviceState(key)
	epoch, device := state.ConnectionEpoch, v.Model.ConnectionDeviceID(key)
	e.busy, e.contextWindowError = true, ""
	v.bump(v.signals().devicesRev)
	if !v.do(app.Job{ConnectionID: key, Method: "runtime.profile.context_window", Input: in, Apply: func(m *app.Model, raw json.RawMessage, err error) {
		defer func() {
			v.bump(v.signals().devicesRev)
			v.Sync()
		}()
		e.busy = false
		state := m.DeviceStates[key]
		if state == nil || state.ConnectionEpoch != epoch || m.ConnectionDeviceID(key) != device {
			if e.openID == in.ID {
				e.contextWindowError = "连接已变化，请刷新模型以确认保存结果"
			}
			return
		}
		var out protocol.AgentSetupResult
		if err == nil {
			err = json.Unmarshal(raw, &out)
		}
		if err == nil && !out.Ready {
			err = errors.New(out.Error)
		}
		if err != nil {
			if e.openID == in.ID {
				e.contextWindowError = err.Error()
			}
			return
		}
		if e.openID == in.ID {
			delete(e.contextWindowDrafts, in.Model)
		}
		e.applyDeviceProfileCatalog(m, state, out)
	}}) {
		e.busy, e.contextWindowError = false, "设备操作繁忙，请重试"
		v.bump(v.signals().devicesRev)
	}
}

func (v *View) saveProfileEffort(key string, e *deviceAgentEditor, in protocol.ProfileEffortInput) {
	state := v.deviceState(key)
	epoch, device := state.ConnectionEpoch, v.Model.ConnectionDeviceID(key)
	e.busy, e.effortError = true, ""
	v.bump(v.signals().devicesRev)
	if !v.do(app.Job{ConnectionID: key, Method: "runtime.profile.effort", Input: in, Apply: func(m *app.Model, raw json.RawMessage, err error) {
		defer func() {
			v.bump(v.signals().devicesRev)
			v.Sync()
		}()
		e.busy = false
		state := m.DeviceStates[key]
		if state == nil || state.ConnectionEpoch != epoch || m.ConnectionDeviceID(key) != device {
			if e.openID == in.ID {
				e.effortError = "连接已变化，请刷新模型以确认保存结果"
			}
			return
		}
		var out protocol.AgentSetupResult
		if err == nil {
			err = json.Unmarshal(raw, &out)
		}
		if err == nil && !out.Ready {
			err = errors.New(out.Error)
		}
		if err != nil {
			if e.openID == in.ID {
				e.effortError = err.Error()
			}
			return
		}
		if e.openID == in.ID {
			delete(e.effortDrafts, in.Model)
		}
		e.applyDeviceProfileCatalog(m, state, out)
	}}) {
		e.busy, e.effortError = false, "设备操作繁忙，请重试"
		v.bump(v.signals().devicesRev)
	}
}
