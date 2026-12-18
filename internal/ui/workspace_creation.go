package ui

import (
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
)

type workspaceCreateDraft struct{ name, path, extra string }

// This state belongs to the workspace creation flow, not to the visible session.
// Reconnection itself remains owned by the independent device controller.
type workspaceCreation struct {
	open, subview, adding, localPending   bool
	waiting, device, error, previousError string
	started                               time.Time
	targetDevice, targetEpoch             string
	drafts                                map[string]workspaceCreateDraft
	timerCancel                           func()
}

func (v *View) workspaceCreationUI() *workspaceCreation {
	if v.workspaceCreation == nil {
		v.workspaceCreation = &workspaceCreation{drafts: map[string]workspaceCreateDraft{}}
	}
	return v.workspaceCreation
}

func (v *View) createWorkspace() {
	f := v.workspaceCreationUI()
	f.open, f.subview, f.waiting, f.error = true, true, "", ""
	f.localPending = false
	v.remoteWorkspaceRequest = domain.NewID()
	v.bump(v.signals().overlayRev, v.signals().devicesRev)
	v.Sync()
}

func (v *View) startAddDeviceForWorkspace() {
	f := v.workspaceCreationUI()
	v.dismissDeviceSetup()
	f.open, f.subview, f.waiting, f.error, f.adding = false, false, "", "", true
	if v.menuOpen != nil {
		v.menuOpen["home-workspace"] = false
	}
	v.sshCheck = sshEditing
	v.bump(v.signals().overlayRev, v.signals().devicesRev)
	v.Sync()
}

func (v *View) workspaceCreationChoices() []app.DeviceConnection {
	choices := []app.DeviceConnection{{ID: "local", Name: v.Model.LocalName(), DeviceID: v.Model.LocalDeviceID}}
	seen := map[string]bool{v.Model.LocalDeviceID: true}
	for _, connection := range v.Model.Connections {
		if connection.DeviceID != "" && seen[connection.DeviceID] {
			continue
		}
		seen[connection.DeviceID] = true
		choices = append(choices, connection)
	}
	return choices
}

func (v *View) selectWorkspaceDevice(key string) {
	f := v.workspaceCreationUI()
	f.waiting, f.error = "", ""
	if v.deviceState(key).Connected {
		f.open, f.subview = false, false
		if v.menuOpen != nil {
			v.menuOpen["home-workspace"] = false
		}
		v.beginWorkspace(key)
		return
	}
	f.open, f.subview = true, true
	f.waiting, f.device = key, v.Model.ConnectionDeviceID(key)
	f.previousError = v.deviceState(key).Error
	f.started = migrationNow()
	if v.Controller == nil || !v.Controller.Do(app.Job{ConnectionID: key, Method: "$reconnect"}) {
		f.error = "设备操作繁忙，请重试"
	}
	v.bump(v.signals().overlayRev, v.signals().devicesRev)
	v.Sync()
}

func (v *View) syncWorkspaceCreation() {
	f := v.workspaceCreation
	if f == nil || !f.open || f.waiting == "" || f.error != "" {
		if f != nil && f.timerCancel != nil {
			f.timerCancel()
			f.timerCancel = nil
		}
		return
	}
	state := v.deviceState(f.waiting)
	if v.Model.ConnectionDeviceID(f.waiting) != f.device {
		f.error = "设备已改变，请重新选择"
		v.bump(v.signals().overlayRev, v.signals().devicesRev)
		return
	}
	if state.Connected {
		key := f.waiting
		f.waiting, f.open, f.subview = "", false, false
		if v.menuOpen != nil {
			v.menuOpen["home-workspace"] = false
		}
		v.beginWorkspace(key)
		v.bump(v.signals().overlayRev, v.signals().devicesRev)
		return
	}
	if state.Error != "" && state.Error != f.previousError || migrationNow().Sub(f.started) >= 10*time.Second {
		f.error = state.Error
		if f.error == "" {
			f.error = "连接超时，请检查设备是否在线"
		}
		v.bump(v.signals().overlayRev, v.signals().devicesRev)
		return
	}
	if c := n.TryCurrent(); c != nil && f.timerCancel == nil {
		f.timerCancel = c.After(100*time.Millisecond, func() {
			f.timerCancel = nil
			v.syncWorkspaceCreation()
			v.bump(v.signals().overlayRev, v.signals().devicesRev)
			v.Sync()
		})
	}
}

func (v *View) workspaceCreationDeviceRows(t *n.Theme, height func() float32, includeAdd bool, onClose func()) {
	f := v.workspaceCreationUI()
	n.DynamicOn(func() any {
		return [2]uint64{v.signals().overlayRev.Get(), v.signals().devicesRev.Get()}
	}, func(_ any) {
		v.syncWorkspaceCreation()
		n.ScrollView().Style(
			s.Width(s.Fill),
			s.MaxHeight(func() float32 { return min(float32(300), height()-180) }),
		).Label("创建工作区设备列表").Children(func() {
			n.Column().Style(s.Width(s.Fill)).FocusGroup(n.Vertical).Children(func() {
				choices := v.workspaceCreationChoices()
				focus := v.Model.ConnectionID()
				found := false
				for _, choice := range choices {
					if choice.ID == focus {
						found = true
					}
				}
				if !found {
					focus = "local"
				}
				for _, choice := range choices {
					choice := choice
					key := choice.ID
					row := n.ButtonBase().Key(key).Role(n.RoleMenuItem).Style(
						s.Width(s.Fill),
						s.Height(compactMenuRowHeight),
						s.Padding(0, compactMenuRowInset, 0, compactMenuRowInset),
						s.Radius(compactMenuRowRadius),
						s.Background(colorRaised),
						s.Hover(s.Background(colorMenuSelection)),
						s.FocusVisible(s.Background(colorMenuSelection)),
						n.Animate(&n.Transition{Colors: true, Animation: motionAnimation(120 * time.Millisecond)}),
					).Label("在 " + choice.Name + " 新建工作区").Disabled(v.Controller == nil)
					if key == focus {
						row.AutoFocus()
					}
					row.Children(func() {
						n.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Baseline)).Children(func() {
							inlineSymbol(v.deviceGlyph(key), choice.Name, n.Font{Family: t.Font, Size: compactMenuFontSize, Weight: 400}, compactMenuIconSize, s.Palette.TextMuted)
							n.Text(choice.Name).Style(s.FontSize(compactMenuFontSize), s.FixedLineHeight(18), s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…")).TooltipTruncated()
							status := "未连接"
							if v.deviceState(key).Connected {
								status = "已连接"
								if key == "local" {
									status = "本机"
								}
							}
							n.Text(status).Style(s.FontSize(11), s.FixedLineHeight(18), s.TextColor(s.Palette.TextMuted), s.NoShrink(true))
						})
					})
					row.OnClick(func() {
						v.selectWorkspaceDevice(key)
						if !f.open && onClose != nil {
							onClose()
						}
					})
				}
				if includeAdd {
					deviceDivider()
					add := n.ButtonBase().Key("add").Role(n.RoleMenuItem).Style(
						s.Width(s.Fill),
						s.Height(compactMenuRowHeight),
						s.Padding(0, compactMenuRowInset, 0, compactMenuRowInset),
						s.Radius(compactMenuRowRadius),
						s.Hover(s.Background(colorMenuSelection)),
						s.FocusVisible(s.Background(colorMenuSelection)),
					).Label("添加设备").Disabled(v.Controller == nil)
					add.Children(func() {
						n.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Baseline)).Children(func() {
							inlineIconText(quickDeviceIcon, "添加设备", n.Font{Family: t.Font, Size: compactMenuFontSize, Weight: 400}, compactMenuIconSize, 8, s.Palette.Text)
						})
					})
					add.OnClick(func() {
						v.startAddDeviceForWorkspace()
						if onClose != nil {
							onClose()
						}
					})
				}
			})
		})
		if f.waiting != "" {
			deviceDivider()
			n.Column().Style(s.Width(s.Fill), s.Padding(4, 7), s.Gap(4)).Children(func() {
				text, color := "正在连接设备…", s.Palette.TextMuted
				if f.error != "" {
					text, color = f.error, s.Palette.Danger
				}
				n.Text(text).Style(s.FontSize(11), s.FixedLineHeight(18), s.Width(s.Fill), s.TextColor(color))
				if f.error != "" {
					ghost("重试").Style(s.Height(24), s.FontSize(11), s.AlignSelf(s.End)).Label("重试连接工作区设备").OnClick(func() {
						v.selectWorkspaceDevice(f.waiting)
					})
				}
			})
		}
	})
}

// Home workspace picker combines workspace switching with workspace creation and
// device onboarding at the bottom of the same compact menu.
func (v *View) homeWorkspaceMenu(t *n.Theme, trigger n.Element, choices []menuChoice) {
	c := n.Current()
	size := c.Size()
	f := v.workspaceCreationUI()
	openSig := v.menuOpenSignal("home-workspace")
	n.Watch(func() bool {
		_ = v.signals().overlayRev.Get()
		return f.open
	}, func(want, _ bool) {
		if want {
			f.subview = true
			if !openSig.Peek() {
				openSig.Set(true)
			}
		}
	})
	n.Watch(openSig.Get, func(on, was bool) {
		if was && !on {
			f.open, f.subview, f.waiting, f.error = false, false, "", ""
			v.bump(v.signals().overlayRev)
		}
	})
	trigger.OnClick(func() {
		if openSig.Peek() {
			f.open, f.subview, f.waiting, f.error = false, false, "", ""
			openSig.Set(false)
		} else {
			f.open, f.subview, f.waiting, f.error = false, false, "", ""
			openSig.Set(true)
		}
		v.bump(v.signals().overlayRev)
	})
	popover(trigger, openSig, func(panel n.Element) {
		heightFn := func() float32 { return size.Get().Height }
		compactMenuSurface(panel, t).Role(n.RoleMenu).Label("工作区菜单").Style(s.Width(compactChoiceWidth)).Children(func() {
			configurationTabPanel(func() (string, int) {
				_ = v.signals().overlayRev.Get()
				_ = v.signals().devicesRev.Get()
				multiDevice := len(v.workspaceCreationChoices()) > 1
				if f.subview && (multiDevice || f.waiting != "") {
					return "devices", 1
				}
				return "main", 0
			}, configurationPanelFit, func(pageKey string) {
				if pageKey == "devices" {
					n.Row().Style(s.Width(s.Fill), s.Height(compactMenuRowHeight), s.Padding(0, compactMenuRowInset, 0, compactMenuRowInset), s.Gap(4), s.Align(s.Center)).Children(func() {
						back := control(compactMenuRowRadius).Key("back").Style(s.Width(22), s.Height(22), s.MarginStart(-4)).Label("返回工作区列表").Children(func() {
							n.Icon(chevron).Style(s.Width(toolbarIconSize), s.Height(toolbarIconSize), s.TextColor(s.Palette.TextMuted), s.Rotate(90)).Role(n.RoleNone)
						})
						back.OnClick(func() {
							f.subview, f.open, f.waiting, f.error = false, false, "", ""
							v.bump(v.signals().overlayRev)
						})
						n.Text("新建工作区到").Style(s.FontSize(12), s.FontWeight(500), s.FixedLineHeight(18), s.TextColor(s.Palette.TextMuted))
					})
					v.workspaceCreationDeviceRows(t, heightFn, false, func() {
						openSig.Set(false)
					})
					return
				}
				multiDevice := len(v.workspaceCreationChoices()) > 1
				n.Column().Style(s.Width(s.Fill)).FocusGroup(n.Vertical).Children(func() {
					n.ScrollView().Style(
						s.Width(s.Fill),
						s.MaxHeight(func() float32 { return min(float32(300), heightFn()-140) }),
					).Label("菜单选项").Children(func() {
						n.Column().Style(s.Width(s.Fill)).Children(func() {
							first := true
							for _, choice := range choices {
								choice := choice
								row := n.ButtonBase().Key(choice.id).Role(n.RoleMenuItemRadio).Checked(choice.checked).Style(
									s.Width(s.Fill),
									s.MinHeight(compactMenuRowHeight),
									s.Padding(0, compactMenuRowInset, 0, compactMenuRowInset),
									s.Radius(compactMenuRowRadius),
									s.Background(colorRaised),
									s.When(!choice.disabled, s.Hover(s.Background(colorMenuSelection)), s.FocusVisible(s.Background(colorMenuSelection))),
									n.Animate(&n.Transition{Colors: true, Animation: motionAnimation(120 * time.Millisecond)}),
								).Label(choice.name).Disabled(choice.disabled)
								if first && !choice.disabled {
									row.AutoFocus()
									first = false
								}
								row.Children(func() {
									n.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Baseline)).Children(func() {
										compactMenuChoiceText(t, choice.name, choice.detail)
										opacity := float32(0)
										if choice.checked {
											opacity = 1
										}
										inlineSymbol(check, choice.name, n.Font{Family: t.Font, Size: compactMenuFontSize, Weight: 400}, 12, s.Palette.Text).Style(s.Opacity(opacity))
									})
								})
								row.OnClick(func() {
									if choice.choose != nil {
										choice.choose()
									}
									openSig.Set(false)
									trigger.Focus()
								})
							}
						})
					})
					deviceDivider()
					font := n.Font{Family: t.Font, Size: compactMenuFontSize, Weight: 400}
					newWs := n.ButtonBase().Key("new-workspace").Role(n.RoleMenuItem).Style(
						s.Width(s.Fill),
						s.Height(compactMenuRowHeight),
						s.Padding(0, compactMenuRowInset, 0, compactMenuRowInset),
						s.Radius(compactMenuRowRadius),
						s.Background(colorRaised),
						s.When(v.Controller != nil, s.Hover(s.Background(colorMenuSelection)), s.FocusVisible(s.Background(colorMenuSelection))),
						n.Animate(&n.Transition{Colors: true, Animation: motionAnimation(120 * time.Millisecond)}),
					).Label("新建工作区").Disabled(v.Controller == nil)
					newWs.Children(func() {
						n.Row().Style(s.Width(s.Fill), s.Gap(7), s.Align(s.Baseline)).Children(func() {
							inlineSymbol(plus, "新建工作区", font, compactMenuIconSize, s.Palette.Text)
							n.Text("新建工作区").Style(s.FontSize(compactMenuFontSize), s.FixedLineHeight(18), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
							if multiDevice {
								inlineSymbol(chevron, "新建工作区", font, 12, s.Palette.TextMuted, -90).Style(s.NoShrink(true))
							}
						})
					})
					newWs.OnClick(func() {
						if len(v.workspaceCreationChoices()) > 1 {
							v.createWorkspace()
						} else {
							openSig.Set(false)
							v.remoteWorkspaceRequest = domain.NewID()
							v.selectWorkspaceDevice("local")
						}
					})

					addDev := n.ButtonBase().Key("add-device").Role(n.RoleMenuItem).Style(
						s.Width(s.Fill),
						s.Height(compactMenuRowHeight),
						s.Padding(0, compactMenuRowInset, 0, compactMenuRowInset),
						s.Radius(compactMenuRowRadius),
						s.Background(colorRaised),
						s.When(v.Controller != nil, s.Hover(s.Background(colorMenuSelection)), s.FocusVisible(s.Background(colorMenuSelection))),
						n.Animate(&n.Transition{Colors: true, Animation: motionAnimation(120 * time.Millisecond)}),
					).Label("添加设备").Disabled(v.Controller == nil)
					addDev.Children(func() {
						n.Row().Style(s.Width(s.Fill), s.Gap(7), s.Align(s.Baseline)).Children(func() {
							inlineSymbol(quickDeviceIcon, "添加设备", font, compactMenuIconSize, s.Palette.Text)
							n.Text("添加设备").Style(s.FontSize(compactMenuFontSize), s.FixedLineHeight(18), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
						})
					})
					addDev.OnClick(func() {
						openSig.Set(false)
						v.startAddDeviceForWorkspace()
					})
				})
			}, false)
		})
	})
}

// Anchors the device-selection popover directly to the Home empty-state primary
// button now that the sidebar no longer hosts a '+' creation trigger.
func (v *View) workspaceCreationMenu(t *n.Theme, trigger n.Element) {
	c := n.Current()
	size := c.Size()
	f := v.workspaceCreationUI()
	openSig := v.boolSignal("workspace-creation-menu-open", &f.open)
	n.Watch(openSig.Get, func(on, was bool) {
		if was && !on {
			f.subview, f.waiting, f.error = false, "", ""
			v.bump(v.signals().overlayRev)
		}
	})
	trigger.OnClick(func() {
		multiDevice := len(v.workspaceCreationChoices()) > 1
		if !multiDevice && !f.open {
			v.remoteWorkspaceRequest = domain.NewID()
			v.selectWorkspaceDevice("local")
		} else if f.open {
			f.open, f.subview, f.waiting, f.error = false, false, "", ""
			openSig.Set(false)
			v.bump(v.signals().overlayRev)
		} else {
			v.createWorkspace()
			openSig.Set(true)
		}
	})
	popover(trigger, openSig, func(panel n.Element) {
		heightFn := func() float32 { return size.Get().Height }
		compactMenuSurface(panel, t).Role(n.RoleMenu).Label("新建工作区设备菜单").Style(s.Width(236)).Children(func() {
			n.Text("新建工作区到").Style(s.FontSize(11), s.FixedLineHeight(26), s.TextColor(s.Palette.TextMuted), s.Padding(0, 7, 0, 7))
			v.workspaceCreationDeviceRows(t, heightFn, false, func() {
				openSig.Set(false)
			})
		})
	})
}

// Called only after the explicit, validated device onboarding was saved.
func (v *View) continueWorkspaceAfterDeviceSave(connection app.DeviceConnection) {
	f := v.workspaceCreation
	if f == nil || !f.adding {
		return
	}
	f.adding, f.open, f.subview = false, true, true
	f.waiting, f.device = connection.ID, connection.DeviceID
	f.error, f.previousError = "", v.deviceState(connection.ID).Error
	f.started = migrationNow()
	v.bump(v.signals().overlayRev, v.signals().devicesRev)
	v.Sync()
}
