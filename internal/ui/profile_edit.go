package ui

import (
	"encoding/json"
	"path"
	"slices"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

var openExecutableDialog = mygo.Dialog.Open

func (v *View) profileExecutableSignal(p *deviceProfileEditor) *n.Signal[string] {
	return v.stringSignal("profile-executable:"+p.key+":"+p.info.ID+":"+p.draft.HarnessID, &p.draft.Executable)
}

func (v *View) profileExecutableField(e *deviceAgentEditor, p *deviceProfileEditor, sig *n.Signal[string], disabled bool, bump func()) {
	id := p.draft.HarnessID
	placeholder := "自动检测 " + customRuntimeName(id)
	if p.draft.Executable == "" {
		if install := p.runtimeInfo(e); install != nil && install.Executable != "" {
			placeholder = install.Executable
		}
	}
	deviceProfileRow("可执行文件", func() {
		n.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(4)).Children(func() {
			configurationTextField(sig).Placeholder(placeholder).Style(s.Grow(1), s.MinWidth(0)).Label("Profile 可执行文件").Tooltip("留空时在所属设备自动检测").Disabled(disabled)
			iconButton(workspaceIcon, "选择可执行文件").Disabled(disabled).OnClick(func() {
				state := v.deviceState(p.key)
				epoch := state.ConnectionEpoch
				valid := func() bool {
					return v.deviceProfile == p && v.devices && v.deviceSelected == p.key && v.deviceTab == "agents" && p.draft.HarnessID == id && !p.working && v.deviceState(p.key).ConnectionEpoch == epoch && v.signInDevice(p.key) == p.device
				}
				current := strings.TrimSpace(sig.Peek())
				apply := func(paths []string) {
					if valid() && len(paths) == 1 {
						p.draft.Executable = paths[0]
						sig.Set(paths[0])
					}
				}
				if p.key == "local" {
					paths, err := openExecutableDialog(mygo.OpenDialogOptions{Parent: v.nativeWindow, Title: "选择可执行文件", DefaultPath: current})
					if err != nil && valid() {
						p.error = err.Error()
						bump()
						return
					}
					apply(paths)
					return
				}
				picker := &directoryPicker{key: p.key, device: p.device, epoch: epoch, title: "选择可执行文件", executables: true, valid: valid, apply: apply}
				start := ""
				if path.IsAbs(current) {
					start = path.Dir(current)
					picker.selected = current
				}
				v.directoryPicker = picker
				v.readDirectory(picker, start, 0, 0)
			})
		})
	})
}

func (v *View) openCustomProfileEdit(key string, e *deviceAgentEditor, id string) {
	for _, info := range e.catalog {
		if info.ID == id && info.Profile != nil && domain.IsCustomAgent(info.Profile.HarnessID) {
			v.openDeviceProfile(key, &info)
			v.deviceProfile.editing = true
			v.bump(v.signals().devicesRev)
			v.Sync()
			return
		}
	}
}

func (v *View) customProfileEditPage(key string, e *deviceAgentEditor, p *deviceProfileEditor, name *n.Signal[string]) {
	prefix := "profile-edit:" + key + ":" + p.info.ID
	notes := v.stringSignal(prefix+":notes", &p.draft.UsageNotes)
	prompt := v.stringSignal(prefix+":prompt", &p.draft.SystemPrompt)
	bump := func() { v.bump(v.signals().devicesRev) }
	n.ScrollView().Style(s.Width(s.Fill), s.Grow(1)).Children(func() {
		n.Column().Style(s.Width(s.Fill), s.Padding(configurationSubpageHeaderGap, configurationInset, configurationSectionGap, configurationInset)).Children(func() {
			n.DynamicOn(func() bool {
				v.signals().devicesRev.Get()
				state := v.deviceState(key)
				return p.working || !state.Connected || state.WorkerMinor < protocol.ProfileEditMinor || e.loading
			}, func(disabled bool) {
				deviceProfileRow("名称", func() { configurationTextField(name).Label("Profile 名称").Disabled(disabled) })
				deviceProfileRow("API 类型", func() {
					deviceProfileValue(customAPILabel(p.draft.HarnessID) + " · " + customRuntimeName(p.draft.HarnessID))
				})
				v.profileExecutableField(e, p, v.profileExecutableSignal(p), disabled, bump)
				deviceProfileRow("适用场景", func() {
					configurationTextField(notes).Placeholder("例如，审查代码和测试").Label("适用场景说明").Disabled(disabled)
				})
				configurationFormRow("编排系统提示词", configurationProfileForm, func() {
					configurationTextArea(prompt).Placeholder("用于多 Agent 编排").Label("编排系统提示词").Disabled(disabled)
				}, true)
				n.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8), s.PaddingTop(16)).Children(func() {
					configurationAction("取消").Disabled(p.working).OnClick(func() { v.returnFromDeviceProfile(e, p); bump(); v.Sync() })
					configurationAction("保存").Label("保存 Profile").Disabled(disabled).OnClick(func() { v.saveCustomProfile(key, e, p) })
				})
			})
			n.DynamicOn(func() string { v.signals().devicesRev.Get(); return p.error }, func(msg string) {
				if msg != "" {
					configurationInlineError("", msg, "", nil)
				}
			})
		})
	})
}

func (v *View) saveCustomProfile(key string, e *deviceAgentEditor, p *deviceProfileEditor) {
	state := v.deviceState(key)
	if !state.Connected || p.working || state.WorkerMinor < protocol.ProfileEditMinor || v.deviceProfile != p {
		return
	}
	in := protocol.ProfileEditInput{ID: p.info.ID, Previous: *p.info.Profile, Name: strings.TrimSpace(p.draft.Name), Executable: strings.TrimSpace(p.draft.Executable), SystemPrompt: strings.TrimSpace(p.draft.SystemPrompt), UsageNotes: strings.TrimSpace(p.draft.UsageNotes)}
	epoch := state.ConnectionEpoch
	p.working, p.error = true, ""
	if !v.do(app.Job{ConnectionID: key, Method: "runtime.profile.edit", Input: in, Apply: func(m *app.Model, data json.RawMessage, err error) {
		defer func() { v.bump(v.signals().devicesRev); v.Sync() }()
		p.working = false
		current := m.DeviceStates[key]
		if current == nil || current.ConnectionEpoch != epoch || m.ConnectionDeviceID(key) != p.device {
			p.error = "连接已变化，请重新打开 Profile 核对保存结果"
			return
		}
		if err != nil {
			p.error = err.Error()
			return
		}
		var result protocol.AgentSetupResult
		if json.Unmarshal(data, &result) != nil || !result.Ready || !slices.ContainsFunc(result.Catalog, func(h domain.HarnessInfo) bool {
			return h.ID == in.ID && h.Profile != nil && h.Profile.Name == in.Name && h.Profile.Executable == in.Executable && h.Profile.UsageNotes == in.UsageNotes && h.Profile.SystemPrompt == in.SystemPrompt
		}) {
			p.error = "设备未确认 Profile 修改，请重新读取"
			return
		}
		e.applyDeviceProfileCatalog(m, current, result)
		if v.deviceProfile == p {
			v.returnFromDeviceProfile(e, p)
		}
	}}) {
		p.working = false
		p.error = "设备操作繁忙，请重试"
	}
	v.bump(v.signals().devicesRev)
}
