//go:build ios || android

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

type mobileRuntimeVariable struct {
	id         int
	name       string
	previous   string
	value      *string
	needsValue bool
}

type mobileAgentSettingsDraft struct {
	base      protocol.RuntimeSettings
	options   domain.RuntimeOptions
	path      string
	arguments string
	variables []*mobileRuntimeVariable
	nextID    int
	stale     bool
	saved     bool
}

func (d *mobileAgentSettingsDraft) accept(settings protocol.RuntimeSettings) {
	*d = mobileAgentSettingsDraft{base: settings, path: settings.Override, options: settings.Options,
		arguments: app.FormatRuntimeArguments(settings.Options.Arguments)}
	for _, name := range settings.Environment {
		d.nextID++
		d.variables = append(d.variables, &mobileRuntimeVariable{id: d.nextID, name: name, previous: name})
	}
}

func (d *mobileAgentSettingsDraft) changed() bool {
	if strings.TrimSpace(d.path) != d.base.Override || d.arguments != app.FormatRuntimeArguments(d.base.Options.Arguments) ||
		d.options.Directory != d.base.Options.Directory || d.options.Instructions != d.base.Options.Instructions ||
		d.options.TitleModel != d.base.Options.TitleModel || len(d.variables) != len(d.base.Environment) {
		return true
	}
	for i, v := range d.variables {
		if v.name != d.base.Environment[i] || v.previous != d.base.Environment[i] || v.value != nil || v.needsValue {
			return true
		}
	}
	return false
}

func (d *mobileAgentSettingsDraft) clearPrivateValues() {
	for _, v := range d.variables {
		if v.value != nil {
			v.value = nil
			v.needsValue = true
		}
	}
}

func (d *mobileAgentSettingsDraft) input(harnessID string) (protocol.RuntimeSettingsChange, error) {
	options := d.options
	if d.base.Support.Arguments {
		args, err := app.ParseRuntimeArguments(d.arguments)
		if err != nil {
			return protocol.RuntimeSettingsChange{}, err
		}
		options.Arguments = args
	}
	in := protocol.RuntimeSettingsChange{HarnessID: harnessID, Revision: d.base.Revision, Executable: strings.TrimSpace(d.path), Options: options}
	for _, v := range d.variables {
		if v.needsValue {
			return protocol.RuntimeSettingsChange{}, fmt.Errorf("请重新填写 %s 的值", v.name)
		}
		in.Environment = append(in.Environment, protocol.RuntimeVariableChange{Name: v.name, PreviousName: v.previous, Value: v.value})
	}
	return in, nil
}

func (d *mobileAgentSettingsDraft) titleModel(models []domain.Model, disabled bool) {
	value := "自动"
	if d.options.TitleModel != "" {
		value = d.options.TitleModel
		for _, model := range models {
			if model.ID == d.options.TitleModel && model.Name != "" {
				value = model.Name
			}
		}
	}
	formChoice("标题生成", value, func(menu *ui.Menu) {
		menuChoice(menu, "自动", d.options.TitleModel == "", func() { d.options.TitleModel = "" })
		for _, model := range models {
			name := model.Name
			if name == "" {
				name = model.ID
			}
			menuChoice(menu, name, d.options.TitleModel == model.ID, func() { d.options.TitleModel = model.ID })
		}
	}).Disabled(disabled)
}

func (a *mobileApp) runtimeSettingsFields(w *mygo.Window, harnessID string, d *mobileAgentSettingsDraft, disabled bool, changed func()) {
	supported := d.base.Support
	if supported.Arguments {
		argsSig := a.stringSignal("runtime-args:"+harnessID, &d.arguments)
		formField("启动参数", "默认", argsSig).Disabled(disabled)
	}
	if supported.Directory {
		dirSig := a.stringSignal("runtime-dir:"+harnessID, &d.options.Directory)
		formField("配置目录", "默认", dirSig).Disabled(disabled)
	}
	if supported.Instructions {
		mobileGroupHeading("自定义提示词")
		instSig := a.stringSignal("runtime-instructions:"+harnessID, &d.options.Instructions)
		mobileTextArea(instSig, "自定义提示词输入").Placeholder("可选的默认提示词").Style(s.MinHeight(96)).Disabled(disabled)
	}
	if supported.Environment {
		ui.Row().Key("environment-heading").Style(s.Margin(17, 0, 0, 0), s.Align(s.Center)).Children(func() {
			ui.Column().Style(s.Grow(1)).Children(func() { mobileSection("环境变量") })
			action("添加变量", func() { a.openRuntimeVariable(w, harnessID, d, nil, changed) }).Style(s.Padding(0, 0, 0, 0)).Disabled(disabled)
		})
		for _, variable := range d.variables {
			status := "已保存"
			if variable.needsValue {
				status = "请重新填写值"
			} else if variable.value != nil || variable.previous != variable.name {
				status = "待保存"
			}
			rowDivider(mobileDetailRow(variable.name, "", variable.name, nil,
				func() { a.openRuntimeVariable(w, harnessID, d, variable, changed) }, func() {
					oneLine(status, captionTextSize, mobilePalette.secondary).PassThrough(true)
				}), mobilePalette.line).Key(fmt.Sprintf("env-%d", variable.id)).Disabled(disabled)
		}
	}
}

func (a *mobileApp) openRuntimeVariable(parent *mygo.Window, harnessID string, draft *mobileAgentSettingsDraft, target *mobileRuntimeVariable, changed func()) {
	if !a.pageCurrent(parent) {
		return
	}
	var edit mobileRuntimeVariable
	if target != nil {
		edit = *target
	}
	value, revealed := "", ""
	editingValue, showValue := edit.value != nil, false
	if editingValue {
		value = *edit.value
	}
	req := mobileRequest{}
	nameSig := ui.NewSignal(edit.name)
	valueSig := ui.NewSignal(value)
	showValueSig := ui.NewSignal(showValue)
	editingValueSig := ui.NewSignal(editingValue)
	var w *mygo.Window
	complete := func() {
		name := strings.TrimSpace(nameSig.Peek())
		if name == "" {
			req.err = "请填写变量名"
			req.bump()
			return
		}
		if slices.ContainsFunc(draft.variables, func(other *mobileRuntimeVariable) bool { return other != target && other.name == name }) {
			req.err = "环境变量名称重复"
			req.bump()
			return
		}
		edit.name = name
		if editingValue || target == nil {
			next := value
			edit.value, edit.needsValue = &next, false
		}
		if target == nil {
			draft.nextID++
			edit.id = draft.nextID
			draft.variables = append(draft.variables, &edit)
		} else {
			*target = edit
		}
		changed()
		w.Pop()
	}
	w = a.page("环境变量", func() {
		ui.Watch(nameSig.Get, func(next, _ string) { edit.name = next })
		mobilePageBody(func() {
			formField("变量名", "", nameSig).Disabled(func() bool { req.signal().Get(); return req.busy })
			formRow("变量值", func() {
				field := formInput("变量值", "", valueSig)
				field.Placeholder(func() string {
					if !editingValueSig.Get() && target != nil {
						if edit.needsValue {
							return "请重新填写值"
						}
						return "保留已保存的值"
					}
					return "可留空"
				}).Password(func() bool {
					return !showValueSig.Get()
				}).OnChange(func() {
					value = valueSig.Peek()
					revealed = ""
					if !editingValue {
						editingValue = true
						editingValueSig.Set(true)
					}
				}).Disabled(func() bool {
					_ = req.signal().Get()
					return req.busy
				})
			})
			ui.Dynamic(func() {
				_ = req.signal().Get()
				curShow := showValueSig.Get()
				curEditing := editingValueSig.Get()
				ui.Row().Style(s.Wrap(true), s.Gap(4)).Children(func() {
					title := "显示变量值"
					if curShow {
						title = "隐藏变量值"
					}
					action(title, func() {
						if showValue || editingValue || edit.previous == "" {
							showValue = !showValue
							revealed = ""
							valueSig.Set(value)
							showValueSig.Set(showValue)
							return
						}
						input := protocol.RuntimeSettingsQuery{HarnessID: harnessID, Revision: draft.base.Revision, Name: edit.previous}
						a.pageJob(w, &req, "runtime.settings.environment", input, decodePage(func(result protocol.RuntimePrivateValue) error {
							revealed, showValue = result.Value, true
							valueSig.Set(revealed)
							showValueSig.Set(true)
							return nil
						}))
					}).Disabled(req.busy || !curShow && !curEditing && edit.previous != "" && !a.model.Connected)
					if target != nil {
						action("清空变量值", func() {
							value, revealed, editingValue, showValue = "", "", true, false
							valueSig.Set("")
							editingValueSig.Set(true)
							showValueSig.Set(false)
						}).Disabled(req.busy)
						action("删除变量", func() {
							draft.variables = slices.DeleteFunc(draft.variables, func(other *mobileRuntimeVariable) bool { return other == target })
							changed()
							w.Pop()
						}).Disabled(req.busy)
					}
				})
			})
			req.status()
		})
	})
	w.OnClosed(func() { value, revealed = "", "" })
	a.pushWithCommit(parent, w, "完成", func() {
		if !req.busy && a.pageCurrent(w) {
			complete()
		}
	})
}

func (a *mobileApp) saveRuntimeSettings(w *mygo.Window, req *mobileRequest, harnessID string, draft *mobileAgentSettingsDraft, accepted func(protocol.RuntimeSettings)) {
	in, err := draft.input(harnessID)
	if err != nil {
		req.err = err.Error()
		req.bump()
		return
	}
	epoch := a.model.ConnectionEpoch
	a.runPageJobResult(nil, w, req, "runtime.settings.change", in, nil, func(raw json.RawMessage, err error) error {
		if a.model.ConnectionEpoch != epoch {
			return nil
		}
		var remote *protocol.RemoteError
		if errors.As(err, &remote) && remote.Code == "runtimeSettingsChanged" {
			draft.stale = true
		}
		if err != nil {
			return err
		}
		var next protocol.RuntimeSettings
		if err = json.Unmarshal(raw, &next); err != nil {
			return err
		}
		if next.Revision == "" {
			return fmt.Errorf("设备未返回保存后的运行设置")
		}
		accepted(next)
		draft.saved = true
		return nil
	})
}

func redactRuntimeEnvironment(info domain.HarnessInfo) domain.HarnessInfo {
	if info.Installation != nil && len(info.Installation.Options.Environment) > 0 {
		install := *info.Installation
		install.Options.Environment = nil
		info.Installation = &install
	}
	return info
}

func redactRuntimeReadiness(ready domain.Readiness) domain.Readiness {
	for _, info := range ready.Harnesses {
		if info.Installation != nil && len(info.Installation.Options.Environment) > 0 {
			ready.Harnesses = slices.Clone(ready.Harnesses)
			for i, agent := range ready.Harnesses {
				ready.Harnesses[i] = redactRuntimeEnvironment(agent)
			}
			break
		}
	}
	for _, info := range ready.Sessions {
		if info.Installation != nil && len(info.Installation.Options.Environment) > 0 {
			ready.Sessions = maps.Clone(ready.Sessions)
			for sid, agent := range ready.Sessions {
				ready.Sessions[sid] = redactRuntimeEnvironment(agent)
			}
			break
		}
	}
	return ready
}
