package ui

import (
	"encoding/json"
	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
	"strconv"
	"strings"
)

func (v *View) welcomeAgentOptions(t *n.Theme, f *welcomeFlow, add bool) {
	c := n.Current()
	size := c.Size()
	e := f.agents
	if e == nil {
		return
	}
	var info domain.HarnessInfo
	for _, candidate := range e.catalog {
		if candidate.ID == e.openID {
			info = candidate
			break
		}
	}
	if info.ID == "" {
		return
	}
	if add {
		n.Row().Key("agent-context").Style(s.Width(s.Fill), s.Height(28), s.Align(s.Baseline), s.Gap(16), s.Margin(0, 0, 12, 0)).Children(func() {
			n.Text(info.Name).Style(s.FontSize(14), s.FontWeight(500), s.FixedLineHeight(20), s.Grow(1))
			v.welcomeDeviceIcon(t, f.key, "设备图标", true)
		})
	} else {
		n.Row().Style(s.Width(s.Fill), s.MinHeight(configurationTitleLine), s.Gap(8), s.Align(s.Baseline), s.Margin(0, 0, 12, 0)).Children(func() {
			iconButton(deviceBackIcon, "返回 Agent 列表").Style(s.AlignSelf(s.Center), s.MarginStart(-6)).Tooltip("暂存草稿并返回列表").Disabled(func() bool {
				_ = v.signals().welcomeRev.Get()
				return e.busy
			}).OnClick(func() {
				v.keepWelcomeAgentDraft(e, info.ID)
				e.openID = ""
				v.welcomeStep(welcomeAgents, -1)
			})
			n.Text(info.Name).Style(s.FontSize(configurationTitleSize), s.FixedLineHeight(configurationTitleLine), s.Grow(1))
			n.Show(func() bool {
				_ = v.signals().welcomeRev.Get()
				_, hasDraft := f.agentDrafts[v.welcomeAgentDraftKey(info.ID)]
				return hasDraft
			}, func() {
				n.Text("未保存草稿").Style(s.FontSize(11), s.FixedLineHeight(20), s.TextColor(s.Palette.TextMuted))
			})
			v.welcomeDeviceIcon(t, f.key, "设备图标", true)
		})
	}
	tabs := []configurationTabItem{{ID: "常规", Label: "常规"}, {ID: "模型", Label: "模型"}}
	support := domain.RuntimeOptionSupport{}
	if info.Installation != nil {
		support = info.Installation.OptionsSupported
	}
	if support.Arguments || support.Directory || support.Environment || support.Instructions {
		tabs = append(tabs, configurationTabItem{ID: "高级", Label: "高级"})
	}
	tabSig := v.stringSignal("welcome-agent-tab:"+f.key+":"+info.ID, &e.tab)
	n.Column().Style(s.Width(s.Fill), s.Margin(0, 0, 12, 0)).Children(func() {
		configurationTabs(tabSig, tabs, configurationUnderline, false)
	})
	e.setup = true
	e.workerMinor = v.deviceState(f.key).WorkerMinor
	if f.key == "" {
		e.workerMinor = v.sshSetup.Info.Minor
	}
	maxHeightFn := func() float32 {
		height := size.Get().Height
		top := max(float32(112), min(height/2-208, 256))
		// Reserve the steps, heading, tabs, footer and bottom window inset.
		available := height - top - 40 - 48 - 48 - 56 - 24
		if add {
			// The SSH dialog also owns a title row and 24 DIP outer insets.
			available = height - 48 - 48 - 48 - 40 - 40 - 48 - 56
		}
		return max(float32(96), available)
	}
	// Let the error's actual animated height shrink the body in the same layout pass.
	configurationTabPanel(func() (string, int) {
		tab := tabSig.Get()
		return tab, configurationTabIndex(tabs, tab)
	}, configurationPanelFit, func(tab string) {
		n.Column().Key("configuration-region").Style(s.Width(s.Fill), s.MaxHeight(maxHeightFn)).Children(func() {
			n.ScrollView().Key("agent-configuration-scroll:"+tab).Style(
				s.Width(func() float32 {
					_ = size.Get()
					return f.width + 16
				}),
				s.Margin(0, -8, 0, -8),
				s.Padding(0, 8, 0, 8),
				s.MinHeight(0),
				s.Shrink(1),
			).Label("Agent 配置内容").Children(func() {
				connected := f.key != "" && v.deviceState(f.key).Connected || v.sshCheck == sshSelecting || v.sshCheck == sshSaving
				v.agentConfiguration(t, f.key, connected, e, info, true, func() {})
			})
			n.ScrollView().Key("agent-configuration-error").Style(s.Width(s.Fill), s.MaxHeight(104), s.NoShrink(true)).Children(func() {
				v.welcomeErrorDynamic(func() string {
					_ = v.signals().welcomeRev.Get()
					_ = v.signals().devicesRev.Get()
					return e.error
				})
			})
		})
	}, false)
	n.DynamicOn(func() any {
		return [2]uint64{v.signals().welcomeRev.Get(), v.signals().devicesRev.Get()}
	}, func(_ any) {
		v.welcomeFooter("取消", "保存", e.busy, func() {
			delete(f.agentDrafts, v.welcomeAgentDraftKey(info.ID))
			e.edit(info)
			e.openID = ""
			v.welcomeStep(welcomeAgents, -1)
		}, func() {
			options, err := e.draft.options()
			if err != nil {
				e.error = err.Error()
				v.bump(v.signals().welcomeRev)
				return
			}
			e.paths[info.ID] = strings.TrimSpace(e.path)
			if e.workerMinor >= 18 {
				e.options[info.ID] = options
			}
			delete(f.agentDrafts, v.welcomeAgentDraftKey(info.ID))
			e.openID = ""
			v.welcomeStep(welcomeAgents, -1)
		})
	})
}

func (v *View) recheckWelcomeAgent(key, id string) {
	f := v.welcome
	if v.Controller == nil || f == nil || f.agents == nil || f.agents.loading || f.agents.busy {
		return
	}
	if key != "" && !v.deviceState(key).Connected {
		return
	}
	e := f.agents
	e.loading = true
	e.error = ""
	v.bump(v.signals().welcomeRev, v.signals().devicesRev)
	job := app.Job{ConnectionID: key, Method: "runtime.check", Input: protocol.RuntimeConfiguration{HarnessID: id}}
	epoch := v.deviceState(key).ConnectionEpoch
	job.ConnectionEpoch = epoch
	if key == "" {
		port, _ := strconv.Atoi(strings.TrimSpace(v.sshPort))
		job = app.Job{Method: "$device.check", Input: app.CheckSSHDevice{Name: v.sshName, SSH: v.setupWorkerSSH(port, v.sshSetup.Info)}}
	}
	job.Apply = func(m *app.Model, b json.RawMessage, err error) {
		e.loading = false
		if v.welcome != f || f.agents != e || f.key != key || key != "" && v.deviceState(key).ConnectionEpoch != epoch {
			v.bump(v.signals().welcomeRev, v.signals().devicesRev)
			return
		}
		if err != nil {
			e.error = err.Error()
			v.bump(v.signals().welcomeRev, v.signals().devicesRev)
			return
		}
		var catalog []domain.HarnessInfo
		if key == "" {
			var result app.DeviceSetupCheck
			if json.Unmarshal(b, &result) != nil || result.Info.DeviceID != v.sshSetup.Info.DeviceID {
				e.error = "设备身份或检测结果已改变"
				v.bump(v.signals().welcomeRev, v.signals().devicesRev)
				return
			}
			catalog = result.Catalog
		} else {
			var ready domain.Readiness
			if json.Unmarshal(b, &ready) != nil {
				e.error = "设备返回的 Agent 状态无效"
				v.bump(v.signals().welcomeRev, v.signals().devicesRev)
				return
			}
			v.deviceState(key).Readiness = ready
			catalog = ready.Harnesses
			m.RefreshDevices()
		}
		e.refresh(catalog)
		v.bump(v.signals().welcomeRev, v.signals().devicesRev)
		v.Sync()
	}
	if !v.Controller.Do(job) {
		e.loading = false
		e.error = "设备操作繁忙，请重试"
		v.bump(v.signals().welcomeRev, v.signals().devicesRev)
	}
}
