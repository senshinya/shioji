package ui

import (
	"context"
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

type relayForm struct {
	gateways          []app.DeviceConnection
	gateway           app.DeviceConnection
	targets           []protocol.RelayTarget
	target            protocol.RelayTarget
	expected, message string
	loading, checking bool
	serial            int
	cancel            context.CancelFunc
}

func (v *View) relayChoice(expected string) menuChoice {
	return menuChoice{id: "relay", name: "通过已有设备", icon: laptopDeviceIcon, choose: func() {
		v.dismissDeviceSetup()
		f := &relayForm{expected: expected}
		for _, d := range v.Model.Connections {
			if _, ok := d.DirectSSH(); ok && d.DeviceID != "" && d.DeviceID != expected && v.deviceState(d.ID).Connected {
				f.gateways = append(f.gateways, d)
			}
		}
		v.relayForm = f
		v.dialogOpenSignal("relay-add").Set(true)
		if len(f.gateways) > 0 && v.Controller != nil {
			v.selectRelay(f, f.gateways[0])
		} else {
			f.message = "暂无已连接的中转设备"
		}
		v.bump(v.signals().overlayRev)
	}}
}
func (v *View) selectRelay(f *relayForm, d app.DeviceConnection) {
	if f.cancel != nil {
		f.cancel()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	f.cancel = cancel
	f.serial++
	serial := f.serial
	f.gateway, f.targets, f.target, f.loading, f.message = d, nil, protocol.RelayTarget{}, true, ""
	v.bump(v.signals().overlayRev)
	ctrl, local := v.Controller, v.Model.LocalDeviceID
	go func() {
		defer cancel()
		targets, err := ctrl.RelayTargets(ctx, d.DeviceID)
		v.post(func() {
			if v.relayForm != f || f.gateway.DeviceID != d.DeviceID || serial != f.serial {
				return
			}
			f.loading = false
			for _, t := range targets {
				if t.DeviceID != "" && t.DeviceID != local && t.DeviceID != d.DeviceID && (f.expected == "" || t.DeviceID == f.expected) {
					f.targets = append(f.targets, t)
				}
			}
			if err != nil {
				f.message = err.Error()
			} else if len(f.targets) > 0 {
				f.target = f.targets[0]
			} else {
				f.message = "请在中转设备上开启访问"
			}
			v.bump(v.signals().overlayRev)
		})
	}()
}
func (v *View) addRelay(f *relayForm) {
	if f.target.DeviceID == "" || f.checking || v.deviceConnectionSave != nil {
		return
	}
	f.checking = true
	f.message = ""
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	f.cancel = cancel
	v.bump(v.signals().overlayRev)
	ctrl, d, t := v.Controller, f.gateway, f.target
	go func() {
		defer cancel()
		connection, err := ctrl.CheckRelay(ctx, d.DeviceID, d.Name, t)
		v.post(func() {
			if v.relayForm != f {
				return
			}
			f.checking = false
			if err != nil {
				f.message = err.Error()
				v.bump(v.signals().overlayRev)
				return
			}
			v.dialogOpenSignal("relay-add").Set(false)
			v.sshRequest = domain.NewID()
			v.saveDeviceConnection(connection, false)
		})
	}()
}
func (v *View) relayDialog(t *n.Theme) {
	open := v.dialogOpenSignal("relay-add")
	n.Watch(open.Get, func(on, prev bool) {
		if !on && prev && v.relayForm != nil {
			if v.relayForm.cancel != nil {
				v.relayForm.cancel()
			}
			v.relayForm = nil
		}
	})
	compactDialog(t, open, 420, func(panel n.Element) {
		panel.Key("relay-add").Style(s.Gap(12)).Children(func() {
			n.Text("通过已有设备添加").Style(s.FontSize(14), s.FontWeight(500))
			n.DynamicOn(v.signals().overlayRev.Get, func(uint64) {
				f := v.relayForm
				if f == nil {
					return
				}
				row := func(title, value string, choices []menuChoice) {
					n.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Height(configurationRowHeight)).Children(func() {
						n.Text(title).Style(s.FontSize(13), s.Grow(1))
						if value == "" {
							value = "选择设备"
						}
						field := configurationChoiceField(title, value, len(choices) == 0 || f.checking).Style(s.Width(240))
						v.choiceMenu(t, "relay-"+title, field, choices)
					})
				}
				var gateways, targets []menuChoice
				for _, d := range f.gateways {
					gateways = append(gateways, menuChoice{id: d.ID, name: d.Name, checked: d.ID == f.gateway.ID, choose: func() { v.selectRelay(f, d) }})
				}
				for _, target := range f.targets {
					targets = append(targets, menuChoice{id: target.DeviceID, name: target.Name, checked: target.DeviceID == f.target.DeviceID, choose: func() { f.target = target; f.message = ""; v.bump(v.signals().overlayRev) }})
				}
				row("中转设备", f.gateway.Name, gateways)
				name := f.target.Name
				if f.loading {
					name = "正在加载…"
				}
				row("目标设备", name, targets)
				if f.message != "" {
					configurationFieldError(f.message)
				}
				n.Row().Style(s.Width(s.Fill), s.Gap(8), s.Justify(s.End)).Children(func() {
					if !f.loading && !f.checking && f.target.DeviceID == "" && f.gateway.DeviceID != "" {
						ghost("重新检测").OnClick(func() { v.selectRelay(f, f.gateway) })
					}
					ghost("取消").OnClick(func() { open.Set(false) })
					label := "添加"
					if f.checking {
						label = "连接中…"
					}
					n.PrimaryButton(label).Style(s.Height(28), s.Radius(6), s.FontSize(13)).Disabled(f.checking || f.target.DeviceID == "").OnClick(func() { v.addRelay(f) })
				})
			})
		})
	})
}
func (v *View) relayAccess(key string) {
	n.DynamicOn(func() string {
		v.signals().devicesRev.Get()
		for _, d := range v.Model.Connections {
			if d.ID == key {
				if _, ok := d.DirectSSH(); ok {
					if d.RelayOwner != "" && d.RelayOwner == v.Model.LocalDeviceID {
						return "on"
					}
					return "off"
				}
			}
		}
		return ""
	}, func(status string) {
		if status == "" {
			return
		}
		n.Column().Style(s.Width(s.Fill)).Children(func() {
			deviceHeading("中转访问", nil)
			n.Row().Style(s.Width(s.Fill), s.Height(configurationRowHeight), s.Align(s.Center)).Children(func() {
				const title = "允许其他设备通过本机访问"
				n.Text(title).Style(s.FontSize(13), s.Grow(1))
				on := n.NewSignal(status == "on")
				configurationSwitch(on).Label(title).Tooltip("仅限本机已验证的设备").Disabled(v.Controller == nil || v.Model.LocalDeviceID == "").OnChange(func() {
					if v.deviceConnectionSave != nil {
						on.Set(status == "on")
						return
					}
					for _, d := range v.Model.Connections {
						if d.ID == key {
							d.RelayOwner = ""
							if on.Peek() {
								d.RelayOwner = v.Model.LocalDeviceID
							}
							v.saveDeviceConnection(d, true)
							v.bump(v.signals().devicesRev)
							return
						}
					}
				})
			})
		})
	})
}
