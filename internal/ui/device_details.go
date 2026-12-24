package ui

import (
	"encoding/json"
	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/protocol"
	"strconv"
	"strings"
	"time"
)

func deviceDivider() {
	n.Column().Style(s.Width(s.Fill), s.Height(1), s.Background(s.Palette.Border))
}

func deviceTabAction(label string) n.Element {
	return control(configurationFieldRadius).Style(s.NoShrink(true), s.Height(configurationControlHeight), s.Padding(0, configurationHoverInset, 0, configurationHoverInset), s.MarginEnd(deviceTabActionTrailingInset-configurationHoverInset), s.Align(s.Center), s.Justify(s.Center)).
		Label(label).Children(func() {
		n.Text(label).Style(s.FontSize(configurationLabelSize), s.FixedLineHeight(configurationTextLine), s.SingleLine(true))
	})
}

func deviceHeading(label string, action func()) {
	n.Row().Style(s.Width(s.Fill), s.Height(configurationSectionHeader), s.Align(s.Center)).Children(func() {
		configurationSectionTitle(label).Label(label).Style(s.Grow(1))
		if action != nil {
			action()
		}
	})
}

// Settings with a consequence or scope note share one control column.
func deviceSettingRow(title, hint, status string, control func()) {
	n.Row().Key(title).Style(s.Width(s.Fill), s.MinHeight(configurationRowHeight), s.Align(s.Center), s.Gap(12), s.Padding(6, 0)).Children(func() {
		n.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
			n.Text(title).Style(s.FontSize(configurationLabelSize), s.FixedLineHeight(configurationTextLine))
			for _, line := range []string{hint, status} {
				if line != "" {
					n.Text(line).Style(s.Width(s.Fill), s.FontSize(11), s.FixedLineHeight(18), s.TextColor(s.Palette.TextMuted))
				}
			}
		})
		control()
	})
}

func deviceInfoRow(label, note string, value func()) {
	n.Row().Key(label).Style(s.Width(s.Fill), s.MinHeight(deviceInfoRowHeight), s.Gap(12), s.Align(s.Center)).Children(func() {
		n.Row().Style(s.Grow(1), s.NoShrink(true), s.Gap(8), s.Align(s.Baseline)).Children(func() {
			n.Text(label).Style(s.FontSize(configurationLabelSize), s.FixedLineHeight(configurationTextLine))
			if note != "" {
				n.Text(note).Style(s.FontSize(11), s.FixedLineHeight(18), s.TextColor(s.Palette.TextMuted))
			}
		})
		value()
	})
}

func deviceInfo(label, value string) {
	deviceInfoRow(label, "", func() {
		n.Text(value).Style(s.MinWidth(0), s.FontSize(configurationValueSize), s.FixedLineHeight(configurationTextLine), s.TextAlign(s.End), s.TextColor(s.Palette.TextMuted)).Selectable().ContentTransition(n.ContentTransition{Animation: motionAnimation(160 * time.Millisecond)})
	})
}

func deviceMeta(label, value string) {
	deviceConfigRow(label, func() {
		n.Text(value).Style(s.Width(s.Fill), s.FontSize(12), s.FixedLineHeight(20), s.TextAlign(s.End)).Selectable().ContentTransition(n.ContentTransition{Animation: motionAnimation(160 * time.Millisecond)})
	})
}

func deviceDisclosure(label string, open *bool, body func()) {
	c := n.Current()
	initial := false
	if open != nil {
		initial = *open
	}
	openSig := n.NewSignal(initial)
	trigger := configurationRowControl(6).Style(s.Justify(s.Start), s.Height(configurationRowHeight)).Label(label).Children(func() {
		n.Row().Style(s.Width(s.Fill), s.Height(20), s.Gap(8), s.Align(s.Baseline)).Children(func() {
			n.Text(label).Style(s.FontSize(configurationLabelSize), s.FixedLineHeight(configurationTextLine), s.TextColor(s.Palette.TextMuted), s.Grow(1))
			inlineSymbolRotated(chevron, label, n.Font{Family: n.Untrack(c.Theme).Font, Size: configurationLabelSize, Weight: 400}, 12, s.Palette.TextMuted, nonMotionAnimation(180*time.Millisecond), func() float32 {
				if openSig.Get() {
					return 0
				}
				return -90
			})
		})
	})
	trigger.OnClick(func() {
		next := !openSig.Peek()
		if open != nil {
			*open = next
		}
		openSig.Set(next)
	})
	frame := n.Column().Key("body").Style(s.Width(s.Fill), s.Overflow(s.Clip))
	animatedContentHeight(frame, openSig.Get, 200*time.Millisecond, func() {
		n.Column().Style(s.Width(s.Fill)).Children(body)
	})
}

type deviceNameEditor struct {
	open, focus, pending bool
	name, error          string
}

func (v *View) deviceDetail(t *n.Theme, key string) {
	c := n.Current()
	size := c.Size()
	v.syncDeviceProfile()
	if key == "tailnet" {
		v.tailnetPage(t)
		return
	}
	if v.deviceTab == "" {
		v.deviceTab = "settings"
	}
	m := v.Model
	resolveDevice := func() (name, address, deviceID string, state *app.DeviceState) {
		name, address, deviceID = m.LocalName(), "", m.LocalDeviceID
		for _, connection := range m.Connections {
			if connection.ID == key {
				ssh := connection.ActiveSSH()
				name, address, deviceID = connection.Name, ssh.Target, connection.DeviceID
				if ssh.RelayID != "" {
					address = "经 " + ssh.RelayName
				}
				if at := strings.LastIndex(address, "@"); at >= 0 {
					address = address[at+1:]
				}
			}
		}
		return name, address, deviceID, v.deviceState(key)
	}
	_, _, _, initialState := resolveDevice()
	scene := &deviceSceneUI{open: map[string]bool{}, epoch: initialState.ConnectionEpoch}
	agentState := agentEditor(initialState.Readiness.Harnesses)
	agentStatePtr := &agentState
	rename := &deviceNameEditor{}
	renameOpenSig := n.NewSignal(false)
	renameNameSig := n.NewSignal("")
	renameErrSig := n.NewSignal("")
	deviceTabSig := v.stringSignal("device-tab", &v.deviceTab)

	reconcile := func() (name, address, deviceID string, state *app.DeviceState) {
		v.syncDeviceProfile()
		name, address, deviceID, state = resolveDevice()
		if scene.epoch != state.ConnectionEpoch {
			scene.epoch = state.ConnectionEpoch
			scene.pending = false
			scene.request++
			scene.error = ""
		}
		v.syncDeviceAgents(key, state, agentStatePtr)
		if v.deviceTab != "agents" {
			(*agentStatePtr).pageID = ""
		}
		if rename.pending && v.Saver != nil {
			saved, err := v.Saver.Result()
			if err != nil {
				rename.error = "无法保存设备名称：" + err.Error()
				rename.open = true
				rename.pending = false
				renameOpenSig.Set(true)
				renameErrSig.Set(rename.error)
			} else {
				var disk struct {
					LocalDeviceName string                 `json:"localDeviceName"`
					Connections     []app.DeviceConnection `json:"connections"`
				}
				if json.Unmarshal(saved, &disk) == nil {
					persisted := disk.LocalDeviceName
					for _, connection := range disk.Connections {
						if connection.ID == key {
							persisted = connection.Name
						}
					}
					if persisted == rename.name {
						rename.pending = false
						rename.error = ""
						renameErrSig.Set("")
						if strings.HasPrefix(m.Error, "无法保存草稿：") {
							m.Error = ""
						}
					}
				}
			}
		}
		return name, address, deviceID, state
	}
	reconcile()
	detailRev := n.NewMemo(func() uint64 { return v.deviceDetailRevision(key) })

	scope := n.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Grow(1))
	scope.Children(func() {
		configurationTabPanel(func() (string, int) {
			v.signals().devicesRev.Get()
			tab := deviceTabSig.Get()
			_, _, _, state := reconcile()
			profile := v.deviceProfile
			if profile != nil {
				v.syncDeviceProfileSetup(state, *agentStatePtr, profile)
				profile = v.deviceProfile
			}
			if profile != nil {
				return "profile-setup", 1
			}
			for i := range (*agentStatePtr).catalog {
				if (*agentStatePtr).catalog[i].ID == (*agentStatePtr).pageID {
					return "agent:" + (*agentStatePtr).catalog[i].ID, 1
				}
			}
			if tab == "plugins" && state.WorkerMinor >= protocol.PluginMinor {
				if page := v.pluginsFor(key).page.Get(); page != "list" {
					return "plugin:" + page, pluginPageDepth(page)
				}
			}
			return "device", 0
		}, configurationPanelFill, func(page string) {
			var name, address, deviceID string
			var state *app.DeviceState
			n.Untrack(func() bool {
				name, address, deviceID, state = resolveDevice()
				return true
			})
			theme := n.Untrack(c.Theme)
			if subpage, ok := strings.CutPrefix(page, "plugin:"); ok {
				v.pluginPage(key, name, subpage)
				return
			}
			if page == "profile-setup" {
				if profile := v.deviceProfile; profile != nil {
					v.deviceProfilePage(theme, key, name, state, *agentStatePtr, profile)
				}
				return
			}
			if strings.HasPrefix(page, "agent:") {
				agentID := strings.TrimPrefix(page, "agent:")
				for i := range (*agentStatePtr).catalog {
					if (*agentStatePtr).catalog[i].ID == agentID {
						v.deviceAgentPage(theme, key, name, state, *agentStatePtr, (*agentStatePtr).catalog[i])
						return
					}
				}
				return
			}

			header := n.Column().Style(
				s.Width(s.Fill),
				s.MinHeight(func() s.Length {
					if size.Get().Width < 900 {
						return s.Px(88)
					}
					return s.Px(76)
				}),
				s.Gap(2),
				s.PaddingTop(func() float32 {
					if size.Get().Width < 900 {
						return mainWindowTopInset
					}
					return mainPageTopInset
				}),
				s.PaddingRight(configurationInset),
				s.PaddingBottom(6),
				s.PaddingLeft(configurationInset),
			).DragWindow()
			header.Children(func() {
				n.Show(func() bool { return size.Get().Width < 900 }, func() {
					configurationAction("返回设备列表").Style(s.AlignSelf(s.Start), s.MarginStart(64)).OnClick(func() {
						v.deviceList = true
						v.boolSignal("device-list", &v.deviceList).Set(true)
						v.bump(v.signals().devicesRev)
					})
				})
				n.Row().Style(s.Width(s.Fill), s.Height(28), s.Gap(12), s.Align(s.Baseline)).Children(func() {
					n.DynamicOn(func() struct {
						rev  uint64
						name string
					} {
						rev := detailRev.Get()
						curName, _, _, _ := resolveDevice()
						return struct {
							rev  uint64
							name string
						}{rev: rev, name: curName}
					}, func(snap struct {
						rev  uint64
						name string
					}) {
						curTheme := n.Untrack(c.Theme)
						v.deviceIconPicker(curTheme, "detail:"+key, "设备图标", snap.name, n.Font{Family: curTheme.Font, Size: configurationTitleSize, Weight: 400}, m.DeviceIconChoice(key), v.deviceDefaultIcon(key), func(icon app.DeviceIcon) {
							if err := m.SetDeviceIcon(key, icon); err != nil {
								rename.error = err.Error()
								renameErrSig.Set(rename.error)
							}
							v.bump(v.signals().devicesRev)
						}).Style(s.MarginStart(-configurationHoverInset))
					})
					n.Row().Style(s.Grow(1), s.Gap(4), s.Align(s.Baseline)).Children(func() {
						n.Show(renameOpenSig.Get, func() {
							saveName := func() {
								rename.name = renameNameSig.Peek()
								if err := m.RenameDevice(key, rename.name); err != nil {
									rename.error = err.Error()
									renameErrSig.Set(rename.error)
									return
								}
								rename.open = false
								rename.error = ""
								rename.name = m.DeviceName(deviceID)
								rename.pending = v.Saver != nil
								renameOpenSig.Set(false)
								renameErrSig.Set("")
								if v.Saver != nil {
									if data, err := m.EncodeState(); err == nil {
										v.Saver.QueueEncoded(data)
									}
								}
								if strings.HasPrefix(m.Error, "无法保存草稿：") {
									m.Error = ""
								}
								v.bump(v.signals().devicesRev, v.signals().sidebarRev, v.signals().headerRev)
								v.Sync()
							}
							cancelName := func() {
								rename.open = false
								rename.error = ""
								renameOpenSig.Set(false)
								renameErrSig.Set("")
							}
							var input *n.TextInputElement
							input = textField(renameNameSig).OnSubmit(func() {
								if !input.Composing() {
									saveName()
								}
							})
							input.Style(
								s.Padding(0, configurationFieldInset),
								s.Radius(configurationFieldRadius),
								s.Grow(1),
								s.MaxWidth(360),
								s.Height(28),
								s.FixedLineHeight(configurationTitleLine),
								s.FontSize(configurationTitleSize),
								s.FontWeight(400),
								fadeStyle(140*time.Millisecond),
							).Label("设备显示名称").AutoFocus().OnShortcut(0, n.KeyEscape, cancelName)
							iconButton(check, "保存设备名称").Style(s.AlignSelf(s.Center)).OnClick(saveName)
							iconButton(closeIcon, "取消修改设备名称").Style(s.AlignSelf(s.Center)).OnClick(cancelName)
						}, func() {
							n.Text(func() string {
								v.signals().devicesRev.Get()
								curName, _, _, _ := resolveDevice()
								return curName
							}).Style(s.SingleLine(true), s.Shrink(1), s.FontSize(configurationTitleSize), s.FontWeight(400), s.FixedLineHeight(configurationTitleLine)).TooltipTruncated().ContentTransition(n.ContentTransition{Animation: motionAnimation(160 * time.Millisecond)})
							iconButton(editIcon, "修改设备名称").Style(s.AlignSelf(s.Center)).OnClick(func() {
								curName, _, _, _ := resolveDevice()
								rename.open = true
								rename.name = curName
								rename.error = ""
								rename.focus = true
								renameNameSig.Set(curName)
								renameErrSig.Set("")
								renameOpenSig.Set(true)
							})
						})
					})
					if key != "local" {
						n.DynamicOn(func() bool {
							v.signals().devicesRev.Get()
							for _, d := range m.Connections {
								if d.ID == key && d.ActiveSSH().RelayID != "" {
									return false
								}
							}
							return v.deviceState(key).TransportReachable()
						}, func(reachable bool) {
							tip := "在独立窗口打开远程 SSH 终端"
							if !reachable {
								tip = "设备可达后可打开 SSH 终端"
							}
							openTerm := control().Style(s.Height(26), s.Padding(0, 10), s.Radius(6), s.Gap(6), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Background(s.Palette.Surface), s.AlignSelf(s.Center)).Label("打开 SSH 终端").Tooltip(tip).Disabled(!reachable)
							openTerm.Children(func() {
								color := s.Palette.Text
								if !reachable {
									color = s.Palette.TextMuted
								}
								inlineIconText(terminalIcon, "打开 SSH 终端", n.Font{Family: n.Untrack(c.Theme).Font, Size: 12, Weight: 400}, 14, 6, color)
							})
							openTerm.OnClick(func() {
								v.openRemoteTerminal(key, "")
							})
						})
					}
				})
				if key == "local" {
					n.Text("这台 Mac · Apple Silicon").Style(s.FontSize(12), s.FixedLineHeight(18), s.TextColor(s.Palette.TextMuted))
				}
				if key != "local" {
					n.Text(address).Style(s.FontSize(12), s.FixedLineHeight(18), s.TextColor(s.Palette.TextMuted))
				}
				errorFrame := n.Column().Key("rename-error").Style(s.Width(s.Fill), s.Overflow(s.Clip))
				retainedRenameErr := n.NewSignal("")
				readRenameErr := func() string {
					v.signals().devicesRev.Get()
					errText := renameErrSig.Get()
					if errText == "" && strings.HasPrefix(m.Error, "无法保存草稿：") {
						errText = m.Error
					}
					return errText
				}
				n.Watch(readRenameErr, func(errText, _ string) {
					if errText != "" {
						retainedRenameErr.Set(errText)
					}
				})
				animatedContentHeight(errorFrame, func() bool {
					return readRenameErr() != ""
				}, 180*time.Millisecond, func() {
					n.DynamicOn(retainedRenameErr.Get, func(msg string) {
						if msg != "" {
							configurationFieldError(msg).Style(fadeStyle(140 * time.Millisecond))
						}
					})
				})
			})

			buildTabs := func(minor int) []configurationTabItem {
				tabs := []configurationTabItem{{ID: "settings", Label: "设备设置"}, {ID: "agents", Label: "Agent"}, {ID: "workspaces", Label: "工作区"}}
				if minor >= protocol.AgentProfileMinor {
					tabs[1].Label = "Profile"
				}
				if minor >= protocol.OrchestrationMinor {
					tabs = append(tabs, configurationTabItem{ID: "team-skills", Label: "Team Skills"})
				}
				if minor >= protocol.ArtideckMinor {
					tabs = append(tabs, configurationTabItem{ID: "artideck", Label: "Artideck"})
				}
				if minor >= protocol.PluginMinor {
					tabs = append(tabs, configurationTabItem{ID: "plugins", Label: "插件"})
				}
				return tabs
			}

			n.Column().Style(s.Width(s.Fill), s.Padding(0, configurationInset, 0, configurationInset)).Children(func() {
				n.Row().Style(s.Width(s.Fill), s.Height(configurationTabHeight), s.Gap(8), s.Align(s.Center), s.BorderColor(s.Palette.Border), s.BorderWidth(0, 0, 1, 0)).Children(func() {
					n.Column().Style(s.MinWidth(0), s.Grow(1), s.Shrink(1)).Children(func() {
						n.DynamicOn(func() int {
							v.signals().devicesRev.Get()
							minor := v.deviceState(key).WorkerMinor
							if v.deviceTab == "team-skills" && minor < protocol.OrchestrationMinor {
								v.deviceTab = "settings"
								deviceTabSig.Set("settings")
							}
							if v.deviceTab == "artideck" && minor < protocol.ArtideckMinor || v.deviceTab == "plugins" && minor < protocol.PluginMinor {
								v.deviceTab = "settings"
								deviceTabSig.Set("settings")
							}
							// Bucket minor by tab-relevant thresholds so tabs only rebuild when tab set changes.
							bucket := 0
							if minor >= protocol.AgentProfileMinor {
								bucket |= 1
							}
							if minor >= protocol.OrchestrationMinor {
								bucket |= 2
							}
							if minor >= protocol.ArtideckMinor {
								bucket |= 4
							}
							if minor >= protocol.PluginMinor {
								bucket |= 8
							}
							return bucket
						}, func(int) {
							tabs := buildTabs(v.deviceState(key).WorkerMinor)
							configurationTabs(deviceTabSig, tabs, configurationUnderline, false)
						})
					})
					n.DynamicOn(func() struct {
						tab string
						rev uint64
					} {
						return struct {
							tab string
							rev uint64
						}{tab: deviceTabSig.Get(), rev: detailRev.Get()}
					}, func(snap struct {
						tab string
						rev uint64
					}) {
						curState := v.deviceState(key)
						switch snap.tab {
						case "plugins":
							v.pluginTabAction(key)
						case "agents":
							v.deviceProfileEntry(key, curState, *agentStatePtr)
						case "workspaces":
							deviceTabAction("新建工作区").Disabled(!curState.Connected || v.Controller == nil).OnClick(func() {
								v.beginWorkspace(key)
							})
						case "team-skills":
							deviceTabAction("新建剧本").Disabled(!curState.Connected || v.Controller == nil).OnClick(func() {
								v.beginNewDeviceTeamSkill(key)
							})
						case "artideck":
							v.deviceArtideckTabAction(key, curState)
						case "settings":
							v.deviceRecheckAction(key, curState, scene)
						}
					})
				})
			})
			configurationTabPanel(func() (string, int) {
				tab := deviceTabSig.Get()
				if tab == "" {
					tab = "settings"
				}
				tabs := buildTabs(v.deviceState(key).WorkerMinor)
				return tab, configurationTabIndex(tabs, tab)
			}, configurationPanelFill, func(tab string) {
				if tab == "team-skills" || tab == "plugins" {
					n.Column().Key("device-body:"+tab).Style(s.Width(s.Fill), s.Height(s.Fill), s.Grow(1), s.Padding(deviceTabContentInset+8, configurationInset, configurationSectionGap, configurationInset)).Children(func() {
						if tab == "plugins" {
							v.devicePlugins(key)
						} else {
							v.deviceTeamSkills(n.Untrack(c.Theme), key)
						}
					})
					return
				}
				n.ScrollView().Key("device-body:"+tab).Style(s.Width(s.Fill), s.Grow(1)).Children(func() {
					n.Column().Style(s.Width(s.Fill), s.Align(s.Start), s.Padding(deviceTabContentInset, configurationInset, configurationSectionGap, configurationInset)).Children(func() {
						modelErrHost := n.Column().Key("model-error-host").Style(s.Width(s.Fill), s.Overflow(s.Clip))
						modelErrText := n.NewSignal("")
						currentModelErr := func() string {
							v.signals().devicesRev.Get()
							curState := v.deviceState(key)
							if m.Error != "" && m.Error != curState.Error && !strings.HasPrefix(m.Error, "无法保存草稿：") {
								return m.Error
							}
							return ""
						}
						n.Watch(currentModelErr, func(msg, _ string) {
							if msg != "" {
								modelErrText.Set(msg)
							}
						})
						animatedContentHeight(modelErrHost, func() bool { return currentModelErr() != "" }, 180*time.Millisecond, func() {
							n.DynamicOn(modelErrText.Get, func(msg string) {
								if msg != "" {
									n.Column().Style(s.Width(s.Fill), s.Padding(0, 0, configurationSectionGap, 0)).Children(func() {
										configurationInlineError("", msg, "", nil)
									})
								}
							})
						})

						deviceErrHost := n.Column().Key("device-error-host").Style(s.Width(s.Fill), s.Overflow(s.Clip))
						deviceErrText := n.NewSignal("")
						currentDeviceErr := func() string {
							v.signals().devicesRev.Get()
							curState := v.deviceState(key)
							if curState.Error != "" && v.migrationForConnection(key) == nil {
								return curState.Error
							}
							return ""
						}
						n.Watch(currentDeviceErr, func(msg, _ string) {
							if msg != "" {
								deviceErrText.Set(msg)
							}
						})
						animatedContentHeight(deviceErrHost, func() bool { return currentDeviceErr() != "" }, 180*time.Millisecond, func() {
							n.DynamicOn(deviceErrText.Get, func(msg string) {
								if msg != "" {
									n.Column().Style(s.Width(s.Fill), s.Padding(0, 0, configurationSectionGap, 0)).Children(func() {
										configurationInlineError("", msg, "", nil)
									})
								}
							})
						})

						n.Column().Style(s.Width(s.Fill), s.Gap(configurationSectionGap)).Children(func() {
							switch tab {
							case "agents":
								n.DynamicOn(detailRev.Get, func(uint64) {
									curTheme := n.Untrack(c.Theme)
									_, _, _, curState := reconcile()
									v.deviceAgents(curTheme, key, curState, agentStatePtr)
								})
							case "artideck":
								n.DynamicOn(func() uint64 {
									return detailRev.Get() + v.signals().artideckRev.Get()
								}, func(uint64) {
									curTheme := n.Untrack(c.Theme)
									_, _, _, curState := reconcile()
									v.deviceArtideck(curTheme, key, curState)
								})
							case "workspaces":
								n.DynamicOn(func() uint64 {
									return detailRev.Get() + v.signals().sidebarRev.Get()
								}, func(uint64) {
									curTheme := n.Untrack(c.Theme)
									_, _, curDeviceID, _ := reconcile()
									v.deviceWorkspaces(curTheme, key, curDeviceID)
								})
							default:
								curTheme := n.Untrack(c.Theme)
								_, _, _, curState := reconcile()
								n.DynamicOn(func() uint64 {
									v.signals().tailnetRev.Get()
									return v.deviceSceneRevision(key, detailRev.Get(), c.Now())
								}, func(uint64) {
									_, _, _, liveState := reconcile()
									v.deviceStatusScene(n.Untrack(c.Theme), key, liveState, scene)
								})
								v.deviceGeneral(curTheme, key, curState, detailRev.Get)
								n.Column().Style(s.Width(s.Fill), s.Gap(0)).Label("设备执行服务区域").Children(func() {
									deviceHeading("执行服务", nil)
									v.deviceWorker(curTheme, key, curState, detailRev.Get)
								})
								n.DynamicOn(detailRev.Get, func(uint64) {
									_, _, _, liveState := reconcile()
									v.deviceStorage(n.Untrack(c.Theme), key, liveState)
								})
							}
						})
					})
				})
			})
		}, false)
	})
}

func (v *View) deviceWorkspaces(t *n.Theme, key, deviceID string) {
	m := v.Model
	n.Column().Style(s.Width(s.Fill), s.Gap(0)).Label("设备工作区区域").Children(func() {
		if v.createdWorkspaceID != "" && v.createdWorkspaceKey == key {
			n.Row().Key("created-workspace-banner").Style(
				s.Width(s.Fill),
				s.MinHeight(configurationRowHeight),
				s.Padding(6, 12),
				s.Radius(8),
				s.Background(s.Palette.Surface),
				s.BorderWidth(1),
				s.BorderColor(s.Palette.Border),
				s.Gap(8),
				s.Align(s.Center),
				s.Margin(0, 0, 8, 0),
			).Children(func() {
				label := "已创建工作区「" + v.createdWorkspaceName + "」"
				inlineSymbol(check, label, n.Font{Family: t.Font, Size: 12, Weight: 400}, statusIconSize, s.Palette.Success)
				n.Text(label).Style(s.FontSize(12), s.FixedLineHeight(20), s.Grow(1), s.SingleLine(true)).TooltipTruncated()
				configurationAction("打开会话").Label("打开新建工作区").OnClick(func() {
					m.WorkspaceID = v.createdWorkspaceID
					m.SessionID = ""
					m.ActiveConnection = key
					v.createdWorkspaceID, v.createdWorkspaceName, v.createdWorkspaceKey = "", "", ""
					v.home()
					v.focusComposer = true
					v.Sync()
				})
				iconButton(closeIcon, "关闭新建工作区提示").Style(s.MarginEnd(-6)).OnClick(func() {
					v.createdWorkspaceID, v.createdWorkspaceName, v.createdWorkspaceKey = "", "", ""
					v.bump(v.signals().devicesRev)
				})
			})
		}
		count := 0
		for _, w := range m.Snapshot.Workspaces {
			w := w
			if w.DeviceID != deviceID && !(key == "local" && w.DeviceID == "") {
				continue
			}
			count++
			entry := configurationRowControl(6).Key(w.ID).Style(s.Height(configurationRowHeight)).Label("打开工作区：" + w.Name).ContextMenu(func(menu *n.Menu) { v.workspaceMenu(menu, w) }).Children(func() {
				n.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Baseline)).Children(func() {
					n.Text(w.Name).Style(s.SingleLine(true), s.FontSize(configurationLabelSize), s.FixedLineHeight(configurationTextLine), s.Grow(1))
					label := strconv.Itoa(len(w.Folders)) + " 个目录"
					n.Text(label).Style(s.FontSize(11), s.FixedLineHeight(18), s.TextColor(s.Palette.TextMuted))
					inlineSymbol(disclosureRight, label, n.Font{Family: t.Font, Size: 11, Weight: 400}, 12, s.Palette.TextMuted)
				})
			})
			entry.OnClick(func() {
				m.WorkspaceID = w.ID
				m.ActiveConnection = key
				v.home()
				v.Sync()
			})
		}
		if count == 0 {
			n.Row().Style(s.Width(s.Fill), s.Height(configurationRowHeight), s.Align(s.Center)).Children(func() {
				n.Text("暂无工作区").Style(s.FontSize(configurationValueSize), s.FixedLineHeight(configurationTextLine), s.TextColor(s.Palette.TextMuted))
			})
		}
	})
}

func (v *View) deviceGeneral(t *n.Theme, key string, state *app.DeviceState, revision func() uint64) {
	n.Column().Style(s.Width(s.Fill)).Label("设备常规区域").Children(func() {
		deviceHeading("常规", nil)
		if key != "local" {
			n.DynamicOn(revision, func(uint64) {
				if d, ok := v.remoteConnection(key); ok {
					if _, direct := d.DirectSSH(); direct {
						v.relayAccess(d)
					}
				}
			})
		}
		n.DynamicOn(func() bool {
			revision()
			d, ok := v.remoteConnection(key)
			return ok && d.ActiveSSH().RelayID != ""
		}, func(relayed bool) {
			if !relayed {
				v.backgroundSwitch(t, key, state)
			}
		})
		v.deviceArchiveRetention(t, key)
	})
}

func (v *View) deviceWorker(t *n.Theme, key string, state *app.DeviceState, revision func() uint64) {
	resolveState := func() *app.DeviceState {
		if live := v.Model.DeviceStates[key]; live != nil {
			return live
		}
		return state
	}
	n.DynamicOn(revision, func(uint64) {
		curState := resolveState()
		if d, ok := v.remoteConnection(key); ok && d.ActiveSSH().RelayID != "" {
			label := "未连接"
			if curState.Connected {
				label = "已就绪"
			}
			deviceInfo("Shioji worker", label)
			return
		}
		service := curState.WorkerService
		flow := v.migrationForConnection(key)
		label := "服务未运行"
		if key != "local" {
			label = "未连接"
		}
		if curState.WorkerUnavailable() {
			label = "未运行"
		}
		if curState.Connected {
			label = "已就绪"
		}
		if service != nil && (curState.Connected || service.Phase == app.WorkerUpdating || service.Phase == app.WorkerUpdateFailed || service.Phase == app.WorkerUpdateUnconfirmed) {
			label = service.Label()
		}
		action := "检查更新"
		method := "$worker.check"
		disabled := v.Controller == nil || !curState.Connected
		if service != nil {
			switch service.Phase {
			case app.WorkerAvailable, app.WorkerUpdateFailed:
				action = "更新"
				method = "$worker.update"
			case app.WorkerWaiting:
				action = "等待空闲"
				disabled = true
				if service.OperationID != "" {
					action = "取消更新"
					method = "$worker.update.cancel"
					disabled = v.Controller == nil || !curState.Connected
				}
			case app.WorkerUpdating:
				action = service.Label()
				if service.OperationPhase == "migrating" {
					action = "正在迁移数据库"
				}
				disabled = true
			case app.WorkerLegacy:
				disabled = true
			}
		}
		if !curState.Connected && (service == nil || service.Phase != app.WorkerUpdating && service.Phase != app.WorkerWaiting) {
			action, method, disabled = "检查服务", "$worker.migration.inspect", v.Controller == nil
		}
		if !curState.Connected && service != nil && service.OperationID != "" && service.Phase == app.WorkerUpdateFailed {
			action = "重试更新"
			method = "$worker.update"
			disabled = v.Controller == nil
		}
		if flow != nil {
			label = migrationCaption(flow)
			action, disabled = migrationAction(flow)
			disabled = disabled || v.Controller == nil
		} else if service != nil && service.Legacy != nil {
			label = "需要更新设备服务"
			action, disabled = "准备更新", v.Controller == nil
			method = "$worker.migration.inspect"
		}
		if service != nil && service.Phase == app.WorkerUpdating && flow == nil {
			label = ""
			if key == "local" && service.LocalProgress() != "" && service.WaitSeconds >= 10 {
				label = service.LocalProgress()
				action, method, disabled = "检查服务", "$worker.check", v.Controller == nil
			}
		}
		n.Row().Style(s.Width(s.Fill), s.Height(configurationRowHeight), s.Gap(8), s.Align(s.Center)).Children(func() {
			n.Row().Style(s.Gap(8), s.Align(s.Baseline)).Children(func() {
				n.Text("Shioji worker").Style(s.FontSize(configurationLabelSize), s.FixedLineHeight(20), s.TextColor(s.Palette.Text), s.SingleLine(true))
				n.Text(label).Style(s.FontSize(12), s.FixedLineHeight(20), s.SingleLine(true), s.TextColor(s.Palette.TextMuted)).ContentTransition(n.ContentTransition{Animation: motionAnimation(160 * time.Millisecond)})
			})
			n.Spacer().Style(s.Grow(1))
			showImmediate := service != nil && service.Phase == app.WorkerWaiting && service.OperationID != "" && !service.RequiresSchemaMigration()
			primaryBtn := configurationAction(action).Label(func() string {
				if flow != nil {
					return action
				}
				if method == "$worker.migration.inspect" {
					if service != nil && service.Legacy != nil {
						return "准备更新执行服务"
					}
					return "检查设备服务"
				}
				if method == "$worker.update.cancel" {
					return "取消执行服务更新"
				}
				if method == "$worker.update" {
					return "更新执行服务"
				}
				return "检查执行服务更新"
			}()).Disabled(disabled)
			if !showImmediate {
				primaryBtn.Style(s.MarginEnd(-8))
			}
			primaryBtn.OnClick(func() {
				if flow != nil {
					v.performMigrationAction(flow)
				} else if method == "$worker.migration.inspect" {
					v.beginNormalMigration(key)
				} else if method == "$worker.update" {
					v.requestWorkerUpdate(key, curState)
				} else {
					v.do(app.Job{ConnectionID: key, Method: method})
				}
			})
			if showImmediate {
				configurationAction("立即更新…").Style(s.MarginEnd(-8)).Label("立即更新执行服务").Disabled(disabled).OnClick(func() {
					v.beginWorkerUpdateConfirmation(key, curState, false)
				})
			}
		})
	})

	n.DynamicOn(func() [2]uint64 {
		return [2]uint64{v.signals().overlayRev.Get(), revision()}
	}, func(_ [2]uint64) {
		v.workerUpgradeConfirmation(t, key, resolveState())
	})
	n.DynamicOn(revision, func(uint64) {
		curState := resolveState()
		service := curState.WorkerService
		if service == nil {
			return
		}
		if curState.Connected {
			deviceInfo("当前构建", app.WorkerBuildLabel(service.Build))
		} else if service.Build != nil {
			deviceInfo("上次连接的构建", app.WorkerBuildLabel(service.Build))
		}
		if service.Available != nil && service.Phase != app.WorkerCurrent {
			deviceInfo("可用构建", app.WorkerBuildLabel(service.Available))
		}
		if curState.Connected && service.Build != nil {
			managed := "独立运行"
			if service.Build.Managed {
				managed = "由系统托管"
			}
			deviceInfo("当前进程", managed)
		}
		if curState.Connected && service.Background != nil && (service.Background.State == "unavailable" || service.Background.State == "unsupported") {
			deviceInfo("后台服务", "不可用")
			if service.Background.Message != "" {
				n.Text(service.Background.Message).Style(s.Width(s.Fill), s.FontSize(11), s.FixedLineHeight(18), s.TextColor(s.Palette.TextMuted))
			}
		}
	})
	readMessage := func() string {
		v.signals().devicesRev.Get()
		curState := resolveState()
		message := ""
		if curState.WorkerService != nil {
			message = curState.WorkerService.Message
			if service := curState.WorkerService; key == "local" && service.LocalProgress() != "" {
				message = service.LocalProgress()
				if service.WaitSeconds >= 10 {
					if service.Phase == app.WorkerUpdating {
						message = "已等待 " + strconv.Itoa(service.WaitSeconds) + " 秒"
					} else {
						message += "，已等待 " + strconv.Itoa(service.WaitSeconds) + " 秒"
					}
				}
			}
		}
		if flow := v.migrationForConnection(key); flow != nil {
			message = migrationMessage(flow)
		}
		return message
	}
	retainedMsg := n.NewSignal(n.Untrack(readMessage))
	n.Watch(readMessage, func(msg, _ string) {
		if msg != "" {
			retainedMsg.Set(msg)
		}
	})
	frame := n.Column().Key("worker-message").Style(s.Width(s.Fill), s.Overflow(s.Clip)).Label("执行服务版本详情")
	animatedContentHeight(frame, func() bool { return readMessage() != "" }, 180*time.Millisecond, func() {
		n.Text(retainedMsg).Style(s.Width(s.Fill), s.FontSize(11), s.FixedLineHeight(18), s.TextColor(s.Palette.TextMuted)).ContentTransition(n.ContentTransition{Animation: motionAnimation(160 * time.Millisecond)})
	})
}
