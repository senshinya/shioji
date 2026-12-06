package ui

import (
	"encoding/json"
	"errors"
	"slices"
	"strconv"

	n "github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

var contextWindowPresets = []int64{128_000, 200_000, 1_000_000}

func (v *View) deviceProfileEfforts(c *n.Context, t *n.Theme, key string, e *deviceAgentEditor, info domain.HarnessInfo, disabled bool, minor int) {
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
	n.Column(c).FillWidth().Margin(12, 0, 0).Padding(8, 0, 0).BorderWidth(.5, 0, 0, 0).BorderColor(t.Border).Children(func() {
		if len(info.Models) > 1 {
			deviceConfigRow(c, "配置模型", func() {
				trigger := configurationChoiceField(c, "选择配置模型", modelName(model), disabled)
				choices := make([]menuChoice, 0, len(info.Models))
				for _, entry := range info.Models {
					choices = append(choices, menuChoice{id: entry.ID, name: modelName(entry), checked: entry.ID == model.ID, choose: func() {
						e.effortModel, e.effortError, e.contextWindowError = entry.ID, "", ""
					}})
				}
				v.choiceMenu(c, t, "profile-effort-model:"+key+":"+info.ID, trigger, choices)
			})
		}
		deviceConfigRow(c, "推理档位", func() {
			n.Row(c).FillWidth().Gap(6).AlignItems(n.Center).Children(func() {
				field := configurationTextField(c.Key(model.ID), &draft.Text).Grow(1).MinWidth(0).Label("推理档位").
					Placeholder("用逗号分隔").Disabled(disabled)
				save := configurationAction(c.Key("save"), "保存").Label("保存推理档位").Disabled(disabled || draft.Manual() && !draft.Changed())
				if !disabled && (save.Clicked() || field.Submitted() && !field.Composing() && draft.Changed()) {
					v.saveProfileEffort(key, e, draft.Input(info.ID, model.ID, false))
				}
			})
		})
		deviceConfigRow(c, "", func() {
			n.Row(c).FillWidth().Gap(6).AlignItems(n.Center).Children(func() {
				mode := "自动"
				if draft.Manual() {
					mode = "手工配置"
				}
				n.Text(c, mode).PaddingX(configurationFieldInset).TextColor(t.TextMuted).FontSize(configurationValueSize).Grow(1)
				if draft.Changed() && configurationAction(c.Key("discard"), "撤销").Label("撤销推理档位修改").Disabled(disabled).Clicked() {
					*draft = app.ProfileEffortDraft{}
					e.effortError = ""
				}
				if draft.Manual() && configurationAction(c.Key("automatic"), "恢复自动").Disabled(disabled).Clicked() {
					v.saveProfileEffort(key, e, draft.Input(info.ID, model.ID, true))
				}
			})
		})
		if e.effortError != "" {
			configurationFormControlBlock(c.Key("effort-error"), configurationProfileForm, func() {
				configurationFieldError(c, e.effortError)
			})
		}
		if minor >= protocol.ProfileContextWindowMinor && info.Profile.SupportsContextWindowOverrides() {
			v.deviceProfileContextWindow(c.Key("context-window"), t, key, e, info, model, disabled)
		}
	})
}

func (v *View) deviceProfileContextWindow(c *n.Context, t *n.Theme, key string, e *deviceAgentEditor, info domain.HarnessInfo, model domain.Model, disabled bool) {
	if e.contextWindowDrafts == nil {
		e.contextWindowDrafts = make(map[string]*app.ProfileContextWindowDraft)
	}
	draft := e.contextWindowDrafts[model.ID]
	if draft == nil {
		draft = &app.ProfileContextWindowDraft{}
		e.contextWindowDrafts[model.ID] = draft
	}
	draft.Sync(info, model)
	submit := func() {
		in, err := draft.Input(info.ID, model.ID, false)
		if err != nil {
			e.contextWindowError = err.Error()
			return
		}
		v.saveProfileContextWindow(key, e, in)
	}
	n.Column(c).FillWidth().Margin(4, 0, 0).Children(func() {
		deviceConfigRow(c, "上下文窗口", func() {
			n.Row(c).FillWidth().Gap(6).AlignItems(n.Center).Children(func() {
				field := configurationTextField(c.Key(model.ID), &draft.Text).Grow(1).MinWidth(0).Label("上下文窗口").
					Placeholder("如 200000 或 1M（留空为自动）").Disabled(disabled)
				save := configurationAction(c.Key("save"), "保存").Label("保存上下文窗口").Disabled(disabled || !draft.Changed())
				if !disabled && (save.Clicked() || field.Submitted() && !field.Composing() && draft.Changed()) {
					submit()
				}
			})
		})
		configurationFormControlBlock(c.Key("presets"), configurationDeviceForm, func() {
			n.Row(c).FillWidth().Gap(6).Padding(2, 0, 4).AlignItems(n.Center).Children(func() {
				parsed, parsedErr := domain.ParseContextWindow(draft.Text)
				for _, preset := range contextWindowPresets {
					label := domain.FormatContextWindow(preset)
					btn := configurationAction(c.Key("preset:"+label), label).Label("设为 " + label).Disabled(disabled)
					if parsedErr == nil && parsed == preset {
						btn.Background(t.Text.Alpha(.08)).TextColor(t.Text)
					}
					if !disabled && btn.Clicked() {
						draft.Text = strconv.FormatInt(preset, 10)
						e.contextWindowError = ""
					}
				}
			})
		})
		configurationFormControlBlock(c.Key("status"), configurationDeviceForm, func() {
			n.Row(c).FillWidth().MinHeight(configurationRowHeight).Gap(6).AlignItems(n.Center).Children(func() {
				mode := "自动"
				if draft.Manual() {
					mode = "手工配置 · " + domain.FormatContextWindow(model.ContextWindow)
				} else if label := domain.FormatContextWindow(model.ContextWindow); label != "" {
					mode = "自动 · 网关 " + label
				}
				n.Text(c, mode).PaddingX(configurationFieldInset).TextColor(t.TextMuted).FontSize(configurationValueSize).Grow(1)
				if draft.Changed() && configurationAction(c.Key("discard"), "撤销").Label("撤销上下文窗口修改").Disabled(disabled).Clicked() {
					*draft = app.ProfileContextWindowDraft{}
					e.contextWindowError = ""
				}
				if draft.Manual() && configurationAction(c.Key("automatic"), "恢复自动").Label("恢复上下文窗口为自动").Disabled(disabled).Clicked() {
					in, _ := draft.Input(info.ID, model.ID, true)
					v.saveProfileContextWindow(key, e, in)
				}
			})
		})
		if e.contextWindowError != "" {
			configurationFormControlBlock(c.Key("ctx-error"), configurationDeviceForm, func() {
				configurationFieldError(c, e.contextWindowError)
			})
		}
	})
}

func (v *View) saveProfileContextWindow(key string, e *deviceAgentEditor, in protocol.ProfileContextWindowInput) {
	state := v.deviceState(key)
	epoch, device := state.ConnectionEpoch, v.Model.ConnectionDeviceID(key)
	e.busy, e.contextWindowError = true, ""
	if !v.do(app.Job{ConnectionID: key, Method: "runtime.profile.context_window", Input: in, Apply: func(m *app.Model, raw json.RawMessage, err error) {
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
	}
}

func (v *View) saveProfileEffort(key string, e *deviceAgentEditor, in protocol.ProfileEffortInput) {
	state := v.deviceState(key)
	epoch, device := state.ConnectionEpoch, v.Model.ConnectionDeviceID(key)
	e.busy, e.effortError = true, ""
	if !v.do(app.Job{ConnectionID: key, Method: "runtime.profile.effort", Input: in, Apply: func(m *app.Model, raw json.RawMessage, err error) {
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
	}
}
