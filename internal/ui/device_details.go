package ui

import (
	"encoding/json"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
	"strconv"
	"strings"
	"time"
)

func deviceDivider(c *n.Context) { n.Column(c).FillWidth().Height(1).Background(c.Theme().Border) }

func deviceTabAction(c *n.Context, label string) n.Element {
	return control(c, configurationFieldRadius).Shrink(0).
		Height(configurationControlHeight).PaddingX(configurationHoverInset).
		MarginEnd(deviceTabActionTrailingInset - configurationHoverInset).AlignItems(n.Center).Justify(n.Center).
		Label(label).Children(func() {
		n.Text(c, label).FontSize(configurationLabelSize).FixedLineHeight(configurationTextLine).SingleLine()
	})
}

func deviceHeading(c *n.Context, label string, action func()) {
	n.Row(c).FillWidth().Height(configurationSectionHeader).AlignItems(n.Start).Children(func() {
		configurationSectionTitle(c, label).Label(label).Grow(1)
		if action != nil {
			action()
		}
	})
}
func deviceMeta(c *n.Context, label, value string) {
	deviceConfigRow(c, label, func() {
		n.Text(c, value).FillWidth().FontSize(12).FixedLineHeight(20).TextAlign(n.End).Selectable().ContentTransition(n.ContentTransition{Animation: animationPointer(c, 160*time.Millisecond)})
	})
}

func deviceDisclosure(c *n.Context, label string, open *bool, body func()) {
	trigger := configurationRowControl(c.Key("toggle"), 6).Justify(n.Start).Height(configurationRowHeight).Label(label).Children(func() {
		n.Row(c).FillWidth().Height(20).Gap(8).AlignItems(n.Baseline).Children(func() {
			n.Text(c, label).FontSize(configurationLabelSize).FixedLineHeight(configurationTextLine).TextColor(c.Theme().TextMuted).Grow(1)
			angle := float32(-90)
			if *open {
				angle = 0
			}
			inlineSymbol(c, chevron, label, n.Font{Family: c.Theme().Font, Size: configurationLabelSize, Weight: 400}, 12, c.Theme().TextMuted, angle)
		})
	})
	if trigger.Clicked() {
		*open = !*open
	}
	frame := n.Column(c.Key("body")).FillWidth().Clip()
	animatedContentHeight(c, frame, *open, 200*time.Millisecond, func() float32 {
		n.Column(c).FillWidth().Children(body)
		return 0
	})
}

type deviceNameEditor struct {
	open, focus, pending bool
	name, error          string
}

func (v *View) deviceDetail(c *n.Context, t *n.Theme, key string) {
	v.syncDeviceProfile()
	if key == "tailnet" {
		v.tailnetPage(c, t)
		return
	}
	if v.deviceTab == "" {
		v.deviceTab = "settings"
	}
	m := v.Model
	name, address, deviceID := m.LocalName(), "", m.LocalDeviceID
	for _, connection := range m.Connections {
		if connection.ID == key {
			ssh := connection.ActiveSSH()
			name, address, deviceID = connection.Name, ssh.Target, connection.DeviceID
			if at := strings.LastIndex(address, "@"); at >= 0 {
				address = address[at+1:]
			}
		}
	}
	state := v.deviceState(key)
	scope := n.Column(c).FillWidth().FillHeight().Grow(1)
	scene := n.Local(scope, "device-scene", func() deviceSceneUI { return deviceSceneUI{open: map[string]bool{}, epoch: state.ConnectionEpoch} })
	if scene.epoch != state.ConnectionEpoch {
		scene.epoch = state.ConnectionEpoch
		scene.pending = false
		scene.request++
		scene.error = ""
	}
	agentState := n.Local(scope, "agent-editor", func() *deviceAgentEditor { return agentEditor(state.Readiness.Harnesses) })
	v.syncDeviceAgents(key, state, agentState)
	if v.deviceTab != "agents" {
		(*agentState).pageID = ""
	}
	rename := n.Local(scope, "name-editor", func() deviceNameEditor { return deviceNameEditor{} })
	if rename.pending && v.Saver != nil {
		saved, err := v.Saver.Result()
		if err != nil {
			rename.error = "无法保存设备名称：" + err.Error()
			rename.open = true
			rename.pending = false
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
					if strings.HasPrefix(m.Error, "无法保存草稿：") {
						m.Error = ""
					}
				}
			}
		}
	}

	scope.Children(func() {
		page, depth := "device", 0
		var selected *domain.HarnessInfo
		profile := v.deviceProfile
		if profile != nil {
			v.syncDeviceProfileSetup(state, *agentState, profile)
			profile = v.deviceProfile
		}
		for i := range (*agentState).catalog {
			if (*agentState).catalog[i].ID == (*agentState).pageID {
				selected = &(*agentState).catalog[i]
				page, depth = "agent:"+selected.ID, 1
				break
			}
		}
		if profile != nil {
			page, depth = "profile-setup", 1
		}

		configurationTabPanel(c.Key("device-navigation"), page, depth, configurationPanelFill, func() {
			if profile != nil {
				v.deviceProfilePage(c, t, key, name, state, *agentState, profile)
				return
			}
			if selected != nil {
				v.deviceAgentPage(c, t, key, name, state, *agentState, *selected)
				return
			}
			width, _ := c.Size()
			header := n.Column(c).FillWidth().MinHeight(76).Gap(2).Padding(mainPageTopInset, configurationInset, 6).DragWindow()
			if width < 900 {
				header.MinHeight(88).Padding(mainWindowTopInset, configurationInset, 6)
			}
			header.Children(func() {
				if width < 900 {
					if configurationAction(c, "返回设备列表").AlignSelf(n.Start).MarginStart(64).Clicked() {
						v.deviceList = true
					}
				}
				n.Row(c).FillWidth().Height(28).Gap(12).AlignItems(n.Baseline).Children(func() {
					v.deviceIconPicker(c, t, "detail:"+key, "设备图标", name, n.Font{Family: t.Font, Size: configurationTitleSize, Weight: 400}, m.DeviceIconChoice(key), v.deviceDefaultIcon(key), func(icon app.DeviceIcon) {
						if err := m.SetDeviceIcon(key, icon); err != nil {
							rename.error = err.Error()
						}
					}).MarginStart(-configurationHoverInset)
					n.Row(c).Grow(1).Gap(4).AlignItems(n.Baseline).Children(func() {
						if rename.open {
							input := textField(c.Key("name"), &rename.name).Padding(0, configurationFieldInset).Radius(configurationFieldRadius).Grow(1).MaxWidth(360).Height(28).FixedLineHeight(configurationTitleLine).FontSize(configurationTitleSize).FontWeight(400).Label("设备显示名称").Transition(fadeMotion(c, 140*time.Millisecond))
							if rename.focus {
								input.Focus()
								rename.focus = false
							}
							save := iconButton(c, check, "保存设备名称").AlignSelf(n.Center).Clicked() || input.Submitted() && !input.Composing()
							cancel := iconButton(c, closeIcon, "取消修改设备名称").AlignSelf(n.Center).Clicked() || input.Shortcut(0, n.KeyEscape)
							if cancel {
								rename.open = false
								rename.error = ""
							}
							if save {
								if err := m.RenameDevice(key, rename.name); err != nil {
									rename.error = err.Error()
								} else {
									rename.open = false
									rename.error = ""
									rename.name = m.DeviceName(deviceID)
									rename.pending = v.Saver != nil
									if v.Saver != nil {
										if data, err := m.EncodeState(); err == nil {
											v.Saver.Queue(data)
										}
									}
									if strings.HasPrefix(m.Error, "无法保存草稿：") {
										m.Error = ""
									}
								}
							}
						} else {
							n.Text(c, name).SingleLine().Shrink(1).FontSize(configurationTitleSize).FontWeight(400).FixedLineHeight(configurationTitleLine).TooltipWhenTruncated(name).ContentTransition(n.ContentTransition{Animation: animationPointer(c, 160*time.Millisecond)})
							if iconButton(c, queueEditIcon, "修改设备名称").AlignSelf(n.Center).Clicked() {
								rename.open = true
								rename.name = name
								rename.error = ""
								rename.focus = true
							}
						}
					})
					if key != "local" {
						reachable := state.TransportReachable()
						tip := "在独立窗口打开远程 SSH 终端"
						if !reachable {
							tip = "设备可达后可打开 SSH 终端"
						}
						openTerm := control(c.Key("open-remote-terminal")).Height(26).Padding(0, 10).Radius(6).Gap(6).Border(1, t.Border).Background(t.Surface).Label("打开 SSH 终端").Tooltip(tip).Disabled(!reachable).AlignSelf(n.Center)
						openTerm.Children(func() {
							color := t.Text
							if !reachable {
								color = t.TextMuted
							}
							inlineIconText(c, terminalIcon, "打开 SSH 终端", n.Font{Family: t.Font, Size: 12, Weight: 400}, 14, 6, color)
						})
						if openTerm.Clicked() {
							v.openRemoteTerminal(key, "")
						}
					}
				})
				if key == "local" {
					n.Text(c, "这台 Mac · Apple Silicon").FontSize(12).FixedLineHeight(18).TextColor(t.TextMuted)
				}
				if key != "local" {
					n.Text(c, address).FontSize(12).FixedLineHeight(18).TextColor(t.TextMuted)
				}
				errorFrame := n.Column(c.Key("rename-error")).FillWidth().Clip()
				errorText := rename.error
				if errorText == "" && strings.HasPrefix(m.Error, "无法保存草稿：") {
					errorText = m.Error
				}
				retained := n.Local(errorFrame, "text", func() string { return errorText })
				if errorText != "" {
					*retained = errorText
				}
				animatedContentHeight(c, errorFrame, errorText != "", 180*time.Millisecond, func() float32 {
					configurationFieldError(c, *retained).Transition(fadeMotion(c, 140*time.Millisecond))
					return 0
				})
			})
			tabs := []configurationTabItem{{ID: "settings", Label: "设备设置"}, {ID: "agents", Label: "Agent"}, {ID: "workspaces", Label: "工作区"}}
			if state.WorkerMinor >= protocol.AgentProfileMinor {
				tabs[1].Label = "Profile"
			}
			if state.WorkerMinor >= protocol.OrchestrationMinor {
				tabs = append(tabs, configurationTabItem{ID: "team-skills", Label: "Team Skills"})
			}
			if state.WorkerMinor >= protocol.ArtideckMinor {
				tabs = append(tabs, configurationTabItem{ID: "artideck", Label: "Artideck"})
			}
			if v.deviceTab == "team-skills" && state.WorkerMinor < protocol.OrchestrationMinor {
				v.deviceTab = "settings"
			}
			if v.deviceTab == "artideck" && state.WorkerMinor < protocol.ArtideckMinor {
				v.deviceTab = "settings"
			}
			n.Column(c).FillWidth().PaddingX(configurationInset).Children(func() {
				n.Row(c).FillWidth().Height(configurationTabHeight).Gap(8).AlignItems(n.Center).BorderWidth(0, 0, 1, 0).BorderColor(t.Border).Children(func() {
					n.Column(c).MinWidth(0).Grow(1).Shrink(1).Children(func() {
						v.deviceTab = configurationTabs(c, v.deviceTab, tabs, configurationUnderline, false)
					})
					switch v.deviceTab {
					case "agents":
						v.deviceProfileEntry(c.Key("new-profile"), key, state, *agentState)
					case "workspaces":
						if deviceTabAction(c.Key("new-workspace"), "新建工作区").Disabled(!state.Connected || v.Controller == nil).Clicked() {
							v.beginWorkspace(key)
						}
					case "team-skills":
						if deviceTabAction(c.Key("new-team-skill"), "新建剧本").Disabled(!state.Connected || v.Controller == nil).Clicked() {
							v.beginNewDeviceTeamSkill(key)
						}
					case "artideck":
						v.deviceArtideckTabAction(c, key, state)
					case "settings":
						v.deviceRecheckAction(c.Key("recheck-device"), key, state, scene)
					}
				})
			})
			configurationTabPanel(c.Key("device-tab-panel"), v.deviceTab, configurationTabIndex(tabs, v.deviceTab), configurationPanelFill, func() {
				if v.deviceTab == "team-skills" {
					n.Column(c.Key("device-body:team-skills")).FillWidth().FillHeight().Grow(1).Padding(deviceTabContentInset+8, configurationInset, configurationSectionGap).Children(func() {
						v.deviceTeamSkills(c.Key("team-skills:"+key), t, key)
					})
					return
				}
				n.Scroll(c.Key("device-body:" + v.deviceTab)).FillWidth().Grow(1).Children(func() {
					n.Column(c).FillWidth().Padding(deviceTabContentInset, configurationInset, configurationSectionGap).AlignItems(n.Start).Children(func() {
						modelErrOpen := m.Error != "" && m.Error != state.Error && !strings.HasPrefix(m.Error, "无法保存草稿：")
						modelErrHost := n.Column(c.Key("model-error-host")).FillWidth().Clip()
						modelErrText := n.Local(modelErrHost, "text", func() string { return "" })
						if modelErrOpen {
							*modelErrText = m.Error
						}
						animatedContentHeight(c, modelErrHost, modelErrOpen, 180*time.Millisecond, func() float32 {
							if *modelErrText != "" {
								n.Column(c).FillWidth().Padding(0, 0, configurationSectionGap).Children(func() {
									configurationInlineError(c.Key("model-error"), "", *modelErrText, "", nil)
								})
							}
							return 0
						})
						deviceErrOpen := state.Error != "" && v.migrationForConnection(key) == nil
						deviceErrHost := n.Column(c.Key("device-error-host")).FillWidth().Clip()
						deviceErrText := n.Local(deviceErrHost, "text", func() string { return "" })
						if deviceErrOpen {
							*deviceErrText = state.Error
						}
						animatedContentHeight(c, deviceErrHost, deviceErrOpen, 180*time.Millisecond, func() float32 {
							if *deviceErrText != "" {
								n.Column(c).FillWidth().Padding(0, 0, configurationSectionGap).Children(func() {
									configurationInlineError(c.Key("device-error"), "", *deviceErrText, "", nil)
								})
							}
							return 0
						})
						n.Column(c).FillWidth().Gap(configurationSectionGap).Children(func() {
							if v.deviceTab == "agents" {
								v.deviceAgents(c.Key("agents:"+key), t, key, state, agentState)
								return
							}
							if v.deviceTab == "artideck" {
								v.deviceArtideck(c.Key("artideck:"+key), t, key, state)
								return
							}

							if v.deviceTab == "workspaces" {
								v.deviceWorkspaces(c.Key("workspaces:"+key), t, key, deviceID)
							} else {
								n.Column(c).FillWidth().Gap(deviceSceneContentGap).Children(func() {
									v.deviceStatusScene(c.Key("scene:"+key), t, key, state, scene)
									n.Column(c).FillWidth().Gap(0).Label("设备执行服务区域").Children(func() {
										deviceHeading(c, "执行服务", nil)
										v.deviceWorker(c.Key("worker:"+key), t, key, state)
									})
								})
								v.deviceStorage(c.Key("storage:"+key), t, key, state)
							}
						})
					})
				})
			})
		}, false)
	})
}

func (v *View) deviceWorkspaces(c *n.Context, t *n.Theme, key, deviceID string) {
	m := v.Model
	n.Column(c).FillWidth().Gap(0).Label("设备工作区区域").Children(func() {
		if v.createdWorkspaceID != "" && v.createdWorkspaceKey == key {
			n.Row(c.Key("created-workspace-banner")).FillWidth().MinHeight(configurationRowHeight).Padding(6, 12).Margin(0, 0, 8).Radius(8).Background(t.Surface).Border(1, t.Border).Gap(8).AlignItems(n.Center).Children(func() {
				inlineSymbol(c, check, v.createdWorkspaceName, n.Font{Family: t.Font, Size: 12, Weight: 400}, 13, t.Success)
				n.Text(c, "已创建工作区「"+v.createdWorkspaceName+"」").FontSize(12).FixedLineHeight(20).Grow(1).SingleLine().TooltipWhenTruncated(v.createdWorkspaceName)
				if configurationAction(c.Key("open-created"), "打开会话").Label("打开新建工作区").Clicked() {
					m.WorkspaceID = v.createdWorkspaceID
					m.SessionID = ""
					m.ActiveConnection = key
					v.createdWorkspaceID, v.createdWorkspaceName, v.createdWorkspaceKey = "", "", ""
					v.home()
					v.focusComposer = true
				}
				if iconButton(c.Key("dismiss-created"), closeIcon, "关闭新建工作区提示").MarginEnd(-6).Clicked() {
					v.createdWorkspaceID, v.createdWorkspaceName, v.createdWorkspaceKey = "", "", ""
				}
			})
		}
		count := 0
		for _, w := range m.Snapshot.Workspaces {
			if w.DeviceID != deviceID && !(key == "local" && w.DeviceID == "") {
				continue
			}
			count++
			entry := configurationRowControl(c.Key(w.ID), 6).Height(configurationRowHeight).Label("打开工作区：" + w.Name).ContextMenu(func(menu *n.Menu) { v.workspaceMenu(menu, w) }).Children(func() {
				n.Row(c).FillWidth().Gap(10).AlignItems(n.Baseline).Children(func() {

					n.Text(c, w.Name).SingleLine().FontSize(configurationLabelSize).FixedLineHeight(configurationTextLine).Grow(1)
					label := strconv.Itoa(len(w.Folders)) + " 个目录"
					n.Text(c, label).FontSize(11).FixedLineHeight(18).TextColor(t.TextMuted)
					inlineSymbol(c, disclosureRight, label, n.Font{Family: t.Font, Size: 11, Weight: 400}, 12, t.TextMuted)
				})
			})

			if entry.Clicked() {
				m.WorkspaceID = w.ID
				m.ActiveConnection = key
				v.home()
			}
		}
		if count == 0 {
			n.Row(c).FillWidth().Height(configurationRowHeight).AlignItems(n.Center).Children(func() {
				n.Text(c, "暂无工作区").FontSize(configurationValueSize).FixedLineHeight(configurationTextLine).TextColor(t.TextMuted)
			})
		}
	})
}

func (v *View) deviceWorker(c *n.Context, t *n.Theme, key string, state *app.DeviceState) {
	service := state.WorkerService
	flow := v.migrationForConnection(key)
	label := "服务未运行"
	if key != "local" {
		label = "未连接"
	}
	if state.WorkerUnavailable() {
		label = "未运行"
	}
	if state.Connected {
		label = "已就绪"
	}
	if service != nil && (state.Connected || service.Phase == app.WorkerUpdating || service.Phase == app.WorkerUpdateFailed || service.Phase == app.WorkerUpdateUnconfirmed) {
		label = service.Label()
	}
	action := "检查更新"
	method := "$worker.check"
	disabled := v.Controller == nil || !state.Connected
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
				disabled = v.Controller == nil || !state.Connected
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
	if !state.Connected && (service == nil || service.Phase != app.WorkerUpdating && service.Phase != app.WorkerWaiting) {
		action, method, disabled = "检查服务", "$worker.migration.inspect", v.Controller == nil
	}
	if !state.Connected && service != nil && service.OperationID != "" && service.Phase == app.WorkerUpdateFailed {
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
	}
	n.Row(c).FillWidth().Height(40).Gap(8).AlignItems(n.Center).Children(func() {
		n.Row(c).Gap(8).AlignItems(n.Baseline).Children(func() {
			n.Text(c, "Shioji worker").FontSize(configurationLabelSize).FixedLineHeight(20).TextColor(t.Text).SingleLine()
			n.Text(c, label).FontSize(12).FixedLineHeight(20).SingleLine().TextColor(t.TextMuted).ContentTransition(n.ContentTransition{Animation: animationPointer(c, 160*time.Millisecond)})
		})
		n.Spacer(c).Grow(1)
		showImmediate := service != nil && service.Phase == app.WorkerWaiting && service.OperationID != "" && !service.RequiresSchemaMigration()
		primaryBtn := configurationAction(c, action).Label(func() string {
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
			primaryBtn.MarginEnd(-8)
		}
		if primaryBtn.Clicked() {
			if flow != nil {
				v.performMigrationAction(flow)

			} else if method == "$worker.migration.inspect" {
				v.beginNormalMigration(key)
			} else if method == "$worker.update" {
				v.requestWorkerUpdate(key, state)
			} else {
				v.do(app.Job{ConnectionID: key, Method: method})
			}
		}
		if showImmediate {
			if configurationAction(c, "立即更新…").MarginEnd(-8).Label("立即更新执行服务").Disabled(disabled).Clicked() {
				v.beginWorkerUpdateConfirmation(key, state, false)
			}
		}

	})

	v.workerUpgradeConfirmation(c, t, key, state)
	v.backgroundSwitch(c.Key("background"), t, key, state)
	owner := n.Column(c).FillWidth()
	open := n.Local(owner, "service-details", func() bool { return false })
	owner.Children(func() {
		deviceDisclosure(c.Key("service"), "服务详情", open, func() {
			if service != nil {
				if state.Connected {
					deviceMeta(c, "构建", app.WorkerBuildLabel(service.Build))
				} else if service.Build != nil {
					deviceMeta(c, "上次连接的构建", app.WorkerBuildLabel(service.Build))
				}
				if service.Available != nil && service.Phase != app.WorkerCurrent {
					deviceMeta(c, "可用构建", app.WorkerBuildLabel(service.Available))
				}
				if state.Connected && service.Build != nil {
					managed := "独立运行"
					if service.Build.Managed {
						managed = "由系统托管"
					}
					deviceMeta(c, "当前进程", managed)
				}
				if state.Connected && service.Background != nil && (service.Background.State == "unavailable" || service.Background.State == "unsupported") {
					deviceMeta(c, "后台服务", "不可用")
					if service.Background.Message != "" {
						n.Text(c, service.Background.Message).FillWidth().FontSize(11).FixedLineHeight(18).TextColor(t.TextMuted)
					}
				}
			}
		})
	})
	message := ""
	if service != nil {
		message = service.Message
	}
	if flow != nil {
		message = migrationMessage(flow)
	}
	frame := n.Column(c.Key("worker-message")).FillWidth().Clip().Label("执行服务版本详情")
	retained := n.Local(frame, "message", func() string { return message })
	if message != "" {
		*retained = message
	}
	animatedContentHeight(c, frame, message != "", 180*time.Millisecond, func() float32 {
		n.Text(c, *retained).FillWidth().FontSize(11).FixedLineHeight(18).TextColor(t.TextMuted).ContentTransition(n.ContentTransition{Animation: animationPointer(c, 160*time.Millisecond)})
		return 0
	})
}
