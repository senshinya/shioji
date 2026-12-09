package ui

import (
	"time"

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
}

func (v *View) startAddDeviceForWorkspace() {
	f := v.workspaceCreationUI()
	v.dismissDeviceSetup()
	f.open, f.subview, f.waiting, f.error, f.adding = false, false, "", "", true
	if v.menuOpen != nil {
		v.menuOpen["home-workspace"] = false
	}
	v.sshCheck = sshEditing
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
	f.started = v.frameTime
	if v.Controller == nil || !v.Controller.Do(app.Job{ConnectionID: key, Method: "$reconnect"}) {
		f.error = "设备操作繁忙，请重试"
	}
}

func (v *View) syncWorkspaceCreation(c *n.Context) {
	f := v.workspaceCreation
	if f == nil || !f.open || f.waiting == "" || f.error != "" {
		return
	}
	state := v.deviceState(f.waiting)
	if v.Model.ConnectionDeviceID(f.waiting) != f.device {
		f.error = "设备已改变，请重新选择"
		return
	}
	if state.Connected {
		key := f.waiting
		f.waiting, f.open, f.subview = "", false, false
		if v.menuOpen != nil {
			v.menuOpen["home-workspace"] = false
		}
		v.beginWorkspace(key)
		return
	}
	if state.Error != "" && state.Error != f.previousError || c.Now().Sub(f.started) >= 10*time.Second {
		f.error = state.Error
		if f.error == "" {
			f.error = "连接超时，请检查设备是否在线"
		}
		return
	}
	c.After(100 * time.Millisecond)
}

func (v *View) workspaceCreationDeviceRows(c *n.Context, t *n.Theme, height float32, includeAdd bool) (closed bool) {
	f := v.workspaceCreationUI()
	n.Scroll(c).FillWidth().MaxHeight(min(300, height-180)).Label("创建工作区设备列表").Children(func() {
		n.Column(c).FillWidth().FocusGroup(n.Vertical).Children(func() {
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
				key := choice.ID
				row := n.ButtonBase(c.Key(key)).Role(n.RoleMenuItem).FillWidth().Height(compactMenuRowHeight).PaddingX(compactMenuRowInset).Radius(compactMenuRowRadius).Label("在 " + choice.Name + " 新建工作区").Disabled(v.Controller == nil)
				background := raised(t)
				if row.FocusVisible() || row.Hovered() {
					background = menuSelectionSurface(t)
				}
				row.Background(row.AnimateColor("menu-selection", background, motionAnimation(c, 120*time.Millisecond)))
				if key == focus {
					row.AutoFocus()
				}
				row.Children(func() {
					n.Row(c).FillWidth().Gap(8).AlignItems(n.Baseline).Children(func() {
						inlineSymbol(c, v.deviceGlyph(key), choice.Name, n.Font{Family: t.Font, Size: compactMenuFontSize, Weight: 400}, compactMenuIconSize, t.TextMuted)
						n.Text(c, choice.Name).FontSize(compactMenuFontSize).FixedLineHeight(18).Grow(1).MinWidth(0).SingleLine().Ellipsis("…").TooltipWhenTruncated(choice.Name)
						status := "未连接"
						if v.deviceState(key).Connected {
							status = "已连接"
							if key == "local" {
								status = "本机"
							}
						}
						n.Text(c, status).FontSize(11).FixedLineHeight(18).TextColor(t.TextMuted).Shrink(0)
					})
				})
				if row.Clicked() {
					v.selectWorkspaceDevice(key)
					if !f.open {
						closed = true
					}
				}
			}
			if includeAdd {
				deviceDivider(c)
				add := n.ButtonBase(c.Key("add")).Role(n.RoleMenuItem).FillWidth().Height(compactMenuRowHeight).PaddingX(compactMenuRowInset).Radius(compactMenuRowRadius).Label("添加设备").Disabled(v.Controller == nil)
				if add.Hovered() || add.FocusVisible() {
					add.Background(menuSelectionSurface(t))
				}
				add.Children(func() {
					n.Row(c).FillWidth().Gap(8).AlignItems(n.Baseline).Children(func() {
						inlineIconText(c, quickDeviceIcon, "添加设备", n.Font{Family: t.Font, Size: compactMenuFontSize, Weight: 400}, compactMenuIconSize, 8, t.Text)
					})
				})
				if add.Clicked() {
					v.startAddDeviceForWorkspace()
					closed = true
				}
			}
		})
	})
	if f.waiting != "" {
		deviceDivider(c)
		n.Column(c).FillWidth().Padding(4, 7).Gap(4).Children(func() {
			text, color := "正在连接设备…", t.TextMuted
			if f.error != "" {
				text, color = f.error, t.Danger
			}
			n.Text(c, text).FontSize(11).FixedLineHeight(18).FillWidth().TextColor(color)
			if f.error != "" && ghost(c, "重试").Height(24).FontSize(11).AlignSelf(n.End).Label("重试连接工作区设备").Clicked() {
				v.selectWorkspaceDevice(f.waiting)
			}
		})
	}
	return closed
}

// Home workspace picker combines workspace switching with workspace creation and
// device onboarding at the bottom of the same compact menu.
func (v *View) homeWorkspaceMenu(c *n.Context, t *n.Theme, trigger n.Element, choices []menuChoice) {
	if v.menuOpen == nil {
		v.menuOpen = map[string]bool{}
	}
	f := v.workspaceCreationUI()
	deviceChoices := v.workspaceCreationChoices()
	multiDevice := len(deviceChoices) > 1
	open := v.menuOpen["home-workspace"] || f.open
	if f.open {
		f.subview = true
	}
	if trigger.Clicked() {
		if open {
			open = false
			f.open, f.subview, f.waiting, f.error = false, false, "", ""
		} else {
			open = true
			f.open, f.subview, f.waiting, f.error = false, false, "", ""
		}
	}
	popover(c.Key("choices:home-workspace"), trigger, &open, func(panel n.Element) {
		_, height := c.Size()
		pageKey, pageIndex := "main", 0
		if f.subview && (multiDevice || f.waiting != "") {
			pageKey, pageIndex = "devices", 1
		}
		compactMenuSurface(panel, t).Role(n.RoleMenu).Label("工作区菜单").Width(compactChoiceWidth).Children(func() {
			configurationTabPanel(c.Key("home-workspace-pages"), pageKey, pageIndex, configurationPanelFit, func() {
				if pageIndex == 1 {
					n.Row(c).FillWidth().Height(compactMenuRowHeight).PaddingX(compactMenuRowInset).Gap(4).AlignItems(n.Center).Children(func() {
						back := control(c.Key("back"), compactMenuRowRadius).Size(22, 22).MarginStart(-4).Label("返回工作区列表").Children(func() {
							n.Icon(c, chevron).Size(12, 12).TextColor(t.TextMuted).Transform(n.Rotation(90)).Role(n.RoleNone)
						})
						if back.Clicked() {
							f.subview, f.open, f.waiting, f.error = false, false, "", ""
						}
						n.Text(c, "新建工作区到").FontSize(12).FontWeight(500).FixedLineHeight(18).TextColor(t.TextMuted)
					})
					if v.workspaceCreationDeviceRows(c, t, height, false) {
						open = false
					}
					return
				}
				n.Column(c).FillWidth().FocusGroup(n.Vertical).Children(func() {
					n.Scroll(c).FillWidth().MaxHeight(min(300, height-140)).Label("菜单选项").Children(func() {
						n.Column(c).FillWidth().Children(func() {
							first := true
							for _, choice := range choices {
								row := n.ButtonBase(c.Key(choice.id)).Role(n.RoleMenuItemRadio).Checked(choice.checked).FillWidth().
									MinHeight(compactMenuRowHeight).PaddingX(compactMenuRowInset).Radius(compactMenuRowRadius).
									Label(choice.name).Disabled(choice.disabled)
								background := raised(t)
								if !choice.disabled && (row.FocusVisible() || row.Hovered()) {
									background = menuSelectionSurface(t)
								}
								row.Background(row.AnimateColor("menu-selection", background, motionAnimation(c, 120*time.Millisecond)))
								if first && !choice.disabled {
									row.AutoFocus()
									first = false
								}
								row.Children(func() {
									n.Row(c).FillWidth().Gap(6).AlignItems(n.Baseline).Children(func() {
										compactMenuChoiceText(c, t, choice.name, choice.detail)
										inlineSymbol(c, check, choice.name, n.Font{Family: t.Font, Size: compactMenuFontSize, Weight: 400}, 12, t.Text).Opacity(func() float32 {
											if choice.checked {
												return 1
											}
											return 0
										}())
									})
								})
								if row.Clicked() {
									if choice.choose != nil {
										choice.choose()
									}
									open = false
									trigger.Focus()
								}
							}
						})
					})
					deviceDivider(c)
					font := n.Font{Family: t.Font, Size: compactMenuFontSize, Weight: 400}
					newWs := n.ButtonBase(c.Key("new-workspace")).Role(n.RoleMenuItem).FillWidth().Height(compactMenuRowHeight).PaddingX(compactMenuRowInset).Radius(compactMenuRowRadius).Label("新建工作区").Disabled(v.Controller == nil)
					newWsBg := raised(t)
					if v.Controller != nil && (newWs.Hovered() || newWs.FocusVisible()) {
						newWsBg = menuSelectionSurface(t)
					}
					newWs.Background(newWs.AnimateColor("menu-selection", newWsBg, motionAnimation(c, 120*time.Millisecond)))
					newWs.Children(func() {
						n.Row(c).FillWidth().Gap(7).AlignItems(n.Baseline).Children(func() {
							inlineSymbol(c, plus, "新建工作区", font, compactMenuIconSize, t.Text)
							n.Text(c, "新建工作区").FontSize(compactMenuFontSize).FixedLineHeight(18).Grow(1).MinWidth(0).SingleLine()
							if multiDevice {
								inlineSymbol(c, chevron, "新建工作区", font, 12, t.TextMuted, -90).Shrink(0)
							}
						})
					})
					if newWs.Clicked() {
						if multiDevice {
							v.createWorkspace()
						} else {
							open = false
							v.remoteWorkspaceRequest = domain.NewID()
							v.selectWorkspaceDevice("local")
						}
					}

					addDev := n.ButtonBase(c.Key("add-device")).Role(n.RoleMenuItem).FillWidth().Height(compactMenuRowHeight).PaddingX(compactMenuRowInset).Radius(compactMenuRowRadius).Label("添加设备").Disabled(v.Controller == nil)
					addDevBg := raised(t)
					if v.Controller != nil && (addDev.Hovered() || addDev.FocusVisible()) {
						addDevBg = menuSelectionSurface(t)
					}
					addDev.Background(addDev.AnimateColor("menu-selection", addDevBg, motionAnimation(c, 120*time.Millisecond)))
					addDev.Children(func() {
						n.Row(c).FillWidth().Gap(7).AlignItems(n.Baseline).Children(func() {
							inlineSymbol(c, quickDeviceIcon, "添加设备", font, compactMenuIconSize, t.Text)
							n.Text(c, "添加设备").FontSize(compactMenuFontSize).FixedLineHeight(18).Grow(1).MinWidth(0).SingleLine()
						})
					})
					if addDev.Clicked() {
						open = false
						v.startAddDeviceForWorkspace()
					}
				})
			})
		})
	})
	if !open {
		f.open, f.subview, f.waiting, f.error = false, false, "", ""
	}
	v.menuOpen["home-workspace"] = open
}

// Anchors the device-selection popover directly to the Home empty-state primary
// button now that the sidebar no longer hosts a '+' creation trigger.
func (v *View) workspaceCreationMenu(c *n.Context, t *n.Theme, trigger n.Element) {
	f := v.workspaceCreationUI()
	multiDevice := len(v.workspaceCreationChoices()) > 1
	if trigger.Clicked() {
		if !multiDevice && !f.open {
			v.remoteWorkspaceRequest = domain.NewID()
			v.selectWorkspaceDevice("local")
		} else if f.open {
			f.open, f.subview, f.waiting, f.error = false, false, "", ""
		} else {
			v.createWorkspace()
		}
	}
	popover(c.Key("workspace-create-devices"), trigger, &f.open, func(panel n.Element) {
		_, height := c.Size()
		compactMenuSurface(panel, t).Role(n.RoleMenu).Label("新建工作区设备菜单").Width(236).Children(func() {
			n.Text(c, "新建工作区到").FontSize(11).FixedLineHeight(26).TextColor(t.TextMuted).PaddingX(7)
			v.workspaceCreationDeviceRows(c, t, height, false)
		})
	})
	if !f.open {
		f.subview, f.waiting, f.error = false, "", ""
	}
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
	f.started = v.frameTime
}
