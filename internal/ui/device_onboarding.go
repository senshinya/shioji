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

func (v *View) sshDeviceForm(t *n.Theme) {
	c := n.Current()
	size := c.Size()
	f := v.setupFlow()
	sz := size.Peek()
	f.width = min(488, max(0, sz.Width-2*(compactDialogWindowInset+configurationDialogInset)))
	if f.step == welcomeDevice {
		f.step = welcomeSSH
		f.key = ""
		f.route = welcomeRouteSSH
	}
	addingPath := v.sshExpectedDevice != ""
	title := "添加设备"
	if addingPath {
		title = "新增连接路径"
		if name := v.Model.DeviceName(v.sshExpectedDevice); name != "" {
			title = "新增连接路径 · " + name
		}
	}
	n.Column().Style(s.Width(s.Fill)).Children(func() {
		n.Row().Style(s.Width(s.Fill), s.Height(configurationTitleLine), s.Align(s.Center), s.Margin(0, 0, configurationHeadingGap, 0)).Children(func() {
			n.Text(title).Style(s.FontSize(14), s.FontWeight(400), s.FixedLineHeight(configurationTitleLine), s.Grow(1), s.SingleLine(true), s.Ellipsis("…"))
			if !addingPath {
				v.welcomeDeviceIcon(t, f.key, "添加设备图标", false)
			}
			iconButton(closeIcon, "取消添加设备").OnClick(func() {
				v.dismissDeviceSetup()
				v.Sync()
			})
		})
		n.ScrollView().Key("ssh-body").Style(
			s.Width(func() s.Length {
				w := min(488, max(0, size.Get().Width-2*(compactDialogWindowInset+configurationDialogInset)))
				f.width = w
				return s.Px(w + 16)
			}),
			s.Margin(0, -8, 0, -8),
			s.Padding(0, 8, 0, 8),
			s.MaxHeight(func() s.Length { return s.Px(max(160, size.Get().Height-144)) }),
		).Label("SSH 设置内容").Children(func() {
			if addingPath {
				n.Row().Style(s.Width(s.Fill), s.Height(20), s.Align(s.Baseline), s.Margin(0, 0, 20, 0)).Children(func() {
					n.Text("为已有设备新增连接路径，完成后不会重新配置 Agent").Style(s.FontSize(12), s.FixedLineHeight(20), s.TextColor(s.Palette.TextMuted))
				})
			} else {
				v.welcomeSteps(t, f, true)
			}
			v.welcomeStage(t, f, true)
		})
	})
}
func (v *View) completeSSHDevice() {
	if v.sshAgents == nil {
		return
	}
	if v.sshAgents.openID != "" {
		v.sshAgents.paths[v.sshAgents.openID] = v.sshAgents.path
	}
	input := v.sshAgents.input()
	if len(input.Agents) == 0 {
		v.sshError = "请至少选择一个 Agent"
		v.bump(v.signals().devicesRev, v.signals().welcomeRev)
		v.Sync()
		return
	}
	info := v.sshSetup.Info
	ssh := v.setupSSH(0)
	ssh.Worker = info.Worker
	ssh.StateDirectory = info.Directory
	// Preserve the already validated port from the first check.
	ssh.Port, _ = strconv.Atoi(strings.TrimSpace(v.sshPort))
	request := domain.NewID()
	v.sshRequest = request
	v.sshCheck = sshSaving
	v.sshError = ""
	v.sshAgents.busy = true
	v.bump(v.signals().devicesRev, v.signals().welcomeRev)
	v.Sync()
	if !v.Controller.Do(app.Job{Method: "$device.complete", Input: app.CompleteSSHDevice{SSH: ssh, DeviceID: info.DeviceID, Agents: input}, Apply: func(m *app.Model, b json.RawMessage, err error) {
		defer func() {
			v.bump(v.signals().devicesRev, v.signals().welcomeRev)
			v.Sync()
		}()
		if v.sshRequest != request {
			return
		}
		v.sshCheck = v.sshCheck.finish()
		if v.sshAgents != nil {
			v.sshAgents.busy = false
		}
		if !v.sshCheck.open() {
			return
		}
		if err != nil {
			v.sshError = err.Error()
			return
		}
		var result protocol.AgentSetupResult
		if err = json.Unmarshal(b, &result); err != nil {
			v.sshError = "设备返回的配置结果无效"
			return
		}
		if !result.Ready {
			v.sshError = result.Error
			v.sshAgents.refresh(result.Catalog)
			return
		}
		name := strings.TrimSpace(v.sshName)
		if name == "" {
			name = ssh.Target
		}
		v.saveDeviceConnection(newDeviceConnection(name, info, ssh), false)
	}}) {
		v.sshCheck = sshSelecting
		v.sshAgents.busy = false
		v.sshError = "设备操作繁忙，请重试"
		v.bump(v.signals().devicesRev, v.signals().welcomeRev)
		v.Sync()
	}
}
