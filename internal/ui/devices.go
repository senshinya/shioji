package ui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

// A closed setup never retains the presentation of its canceled check.
// Request identities keep late receipts from changing a reopened setup.
type sshCheckPhase uint8

const (
	sshClosed sshCheckPhase = iota
	sshEditing
	sshChecking
	sshSelecting
	sshSaving
	sshAwaitingTrust
	sshNeedsKey
	sshConfiguring
	sshLegacyUpgrade
	sshMigrating
	sshPreparing
)

func (s sshCheckPhase) open() bool {
	return s == sshEditing || s == sshChecking || s == sshSelecting || s == sshSaving || s == sshAwaitingTrust || s == sshNeedsKey || s == sshConfiguring || s == sshLegacyUpgrade || s == sshMigrating || s == sshPreparing
}
func (s sshCheckPhase) busy() bool {
	return s == sshChecking || s == sshSaving
}
func (s sshCheckPhase) show() sshCheckPhase {
	if s.busy() {
		return sshChecking
	}
	return sshEditing
}
func (s sshCheckPhase) begin() sshCheckPhase {
	if s.open() {
		return sshChecking
	}
	return sshClosed
}
func (s sshCheckPhase) finish() sshCheckPhase {
	if s == sshSaving {
		return sshSelecting
	}
	if s.open() {
		return sshEditing
	}
	return sshClosed
}
func (s sshCheckPhase) close() sshCheckPhase {
	return sshClosed
}

var deviceBackIcon = svg("M12 5l-5 5 5 5")

var workspaceIcon = svg("M2 5h6l2 2h8v10H2z")

func (v *View) deviceState(key string) *app.DeviceState {
	if state := v.Model.DeviceStates[key]; state != nil {
		return state
	}
	if key == "local" && len(v.Model.DeviceStates) == 0 {
		return &app.DeviceState{Connected: v.Model.Connected, Readiness: v.Model.Readiness, Snapshot: v.Model.Snapshot, ConnectionEpoch: v.Model.ConnectionEpoch, ConnectionPhase: v.Model.ConnectionPhase, Paths: v.Model.DevicePaths, WorkerService: v.Model.WorkerService}
	}
	return &app.DeviceState{}
}
func (v *View) deviceView(c *n.Context, t *n.Theme) {
	m := v.Model
	width, _ := c.Size()
	narrow := width < 900
	if v.deviceSelected == "" {
		v.deviceSelected = m.ConnectionID()
	}
	n.Row(c).Fill().Children(func() {
		if !narrow || v.deviceList {
			collection := n.Column(c.Key("device-collection")).Width(232).FillHeight().Padding(mainWindowTopInset, 8, 8).Label("设备列表")
			if narrow {
				collection.FillWidth().Grow(1)
			}
			collection.Children(func() {
				surface := t.Surface
				if t.Dark {
					surface = n.Hex("#1c1c1c")
				}
				n.Column(c).Fill().Radius(14).Padding(sidebarHeaderTopInset, 8, 8).Background(surface).Border(1, t.Border).Gap(sidebarHeaderGap).Children(func() {
					n.Row(c).FillWidth().Height(sidebarTitlebarHeight).DragWindow()
					if navButton(c, deviceBackIcon, "返回会话", t.TextMuted).Clicked() {
						v.devices = false
					}
					n.Row(c).FillWidth().Padding(8, 4).Gap(4).AlignItems(n.Center).Children(func() {
						textField(c.Key("device-search"), &v.deviceSearch).MinWidth(0).Grow(1).Height(28).FontSize(12).Label("搜索设备").Placeholder("搜索设备").Background(t.Background)
						add := iconButton(c, plus, "添加设备")
						v.choiceMenu(c, t, "add-device", add, []menuChoice{{id: "ssh", name: "通过 SSH", icon: commandTerminalIcon, choose: func() {
							v.dismissDeviceSetup()
							v.sshCheck = v.sshCheck.show()
						}}, {id: "tailnet", name: "通过 Tailnet", icon: tailscaleMark, choose: func() { v.dismissDeviceSetup(); v.beginTailnet() }}})
					})
					n.Scroll(c).FillWidth().Grow(1).Children(func() {
						row := func(key, name, address string) {
							if q := strings.ToLower(strings.TrimSpace(v.deviceSearch)); q != "" && !strings.Contains(strings.ToLower(name+" "+address), q) {
								return
							}
							state := v.deviceState(key)
							btn := control(c.Key("device:"+key), 6).FillWidth().Height(52).Padding(6, 10).Radius(7).Label("选择设备：" + name)
							if key == v.deviceSelected {
								btn.Background(t.SurfacePressed)
							}
							btn.Children(func() {
								n.Row(c).FillWidth().Gap(10).AlignItems(n.Baseline).Children(func() {
									inlineSymbol(c, v.deviceGlyph(key), name, n.Font{Family: t.Font, Size: 13, Weight: 400}, 16, t.TextMuted)
									n.Column(c).Grow(1).Children(func() {
										weight := 400
										if key == v.deviceSelected {
											weight = 500
										}
										n.Text(c, name).FontSize(13).FontWeight(weight).FixedLineHeight(20).SingleLine().TooltipWhenTruncated(name)
										n.Row(c).Gap(5).AlignItems(n.Baseline).Children(func() {
											label := "这台 Mac"
											if key == "local" && state.WorkerUnavailable() {
												label = "这台 Mac · 服务未就绪"
											} else if key != "local" {
												transportName := "直连 SSH"
												if _, ok := v.connectionPeer(key); ok {
													transportName = "Tailnet"
												}
												if state.WorkerUnavailable() {
													label = transportName + " · 仅 SSH"
												} else {
													label = transportName + " · " + deviceLatency(state, c.Now())
												}
											}
											color := t.TextMuted
											if state.Connected {
												color = t.Success
											} else if state.WorkerUnavailable() {
												color = t.Warning
											}
											statusDot(c, label, n.Font{Family: t.Font, Size: 11, Weight: 400}, color, false)
											n.Text(c, label).FontSize(11).FixedLineHeight(16).TextColor(t.TextMuted)
										})
									})
								})
							})
							if btn.Clicked() {
								if v.deviceSelected == key {
									v.deviceTab = ""
								}
								v.deviceSelected = key
								v.deviceList = false
							}
						}
						row("local", m.LocalName(), "")
						for _, connection := range m.Connections {
							row(connection.ID, connection.Name, connection.ActiveSSH().Target)
						}
					})
					deviceDivider(c)
					tailnetBtn := control(c, 6).FillWidth().Height(32).PaddingX(10).Radius(7).Label("Tailnet")
					tailnetSelected := v.deviceSelected == "tailnet"
					if tailnetSelected {
						tailnetBtn.Background(t.SurfacePressed)
					}
					tailnetColor, tailnetWeight := t.TextMuted, 400
					if tailnetSelected {
						tailnetColor, tailnetWeight = t.Text, 500
					}
					tailnetDot := t.TextMuted
					if m.Tailnet.State == "Running" {
						tailnetDot = t.Success
						if m.Tailnet.HostMigrationRequired {
							tailnetDot = t.Warning
						}
					} else if m.Tailnet.Error != "" {
						tailnetDot = t.Danger
					}
					if tailnetBtn.Children(func() {
						n.Row(c).FillWidth().Gap(8).AlignItems(n.Baseline).Children(func() {
							inlineIconText(c, tailscaleMark, "Tailnet", n.Font{Family: t.Font, Size: 12, Weight: tailnetWeight}, 14, 8, tailnetColor).Grow(1)
							statusDot(c, "Tailnet", n.Font{Family: t.Font, Size: 12, Weight: tailnetWeight}, tailnetDot, m.Tailnet.State == "Starting")
						})
					}).Clicked() {
						v.deviceSelected = "tailnet"
						v.deviceList = false
					}
				})
			})
		}
		if !narrow || !v.deviceList {
			n.Column(c.Key("device-pane")).FillHeight().Grow(1).Children(func() {
				v.deviceDetail(c.Key("device-detail:"+v.deviceSelected), t, v.deviceSelected)
			})
		}
	})
}

func (v *View) deviceDialogs(c *n.Context, t *n.Theme) {
	dialog := func(open *bool, key string, body func()) n.Element {
		panelWidth := float32(420)
		if key == "ssh-setup-dialog" {
			panelWidth = 520
		}
		return compactDialog(c.Key(key), t, open, panelWidth, func(panel n.Element) {
			panel.Gap(12).Children(body)
		})
	}

	if !v.Model.FirstRun {
		open := v.sshCheck.open()
		panel := dialog(&open, "ssh-setup-dialog", func() { v.sshDeviceForm(c.Key("ssh-setup"), t) })
		if panel.Dismissed() || !open && v.sshCheck.open() {
			v.dismissDeviceSetup()
		}
	}
	dialog(&v.remoteWorkspaceOpen, "remote-workspace-dialog", func() {
		n.Column(c).FillWidth().Gap(2).Children(func() {
			n.Text(c, "新建工作区").FontSize(14).FontWeight(500).FixedLineHeight(22)
			name := v.Model.DeviceName(v.Model.ConnectionDeviceID(v.remoteWorkspaceConnection))
			n.Row(c).FillWidth().Gap(6).AlignItems(n.Baseline).Children(func() {
				inlineIconText(c, v.deviceGlyph(v.remoteWorkspaceConnection), name, n.Font{Family: t.Font, Size: 12, Weight: 400}, 13, 6, t.TextMuted)
			})
		})
		_, height := c.Size()
		n.Scroll(c.Key("workspace-fields")).FillWidth().MaxHeight(max(0, height-140)).Children(func() {
			n.Column(c).FillWidth().Gap(12).Children(func() {
				n.Column(c).FillWidth().Gap(4).Children(func() {
					n.Text(c, "主目录").FontSize(12).TextColor(t.TextMuted)
					n.Row(c).FillWidth().Gap(8).AlignItems(n.Center).Children(func() {
						configurationTextField(c.Key("remote-main"), &v.remoteWorkspacePath).MinWidth(0).Grow(1).Height(32).FontSize(13).Label("远程主目录").Placeholder("该 Mac 上的绝对路径").Disabled(v.remoteWorkspaceBusy)
						choose := iconButton(c, workspaceIcon, "选择主目录").MarginEnd(-6).Disabled(v.remoteWorkspaceBusy)
						if choose.Clicked() {
							v.chooseRemoteWorkspaceDirectory(false)
						}
					})
				})
				n.Column(c).FillWidth().Gap(4).Children(func() {
					n.Text(c, "名称").FontSize(12).TextColor(t.TextMuted)
					configurationTextField(c.Key("remote-name"), &v.remoteWorkspaceName).Height(32).FontSize(13).Label("工作区名称").Placeholder("使用目录名称").Disabled(v.remoteWorkspaceBusy)
				})
				n.Row(c).FillWidth().AlignItems(n.Center).Children(func() {
					n.Text(c, "附加目录").FontSize(12).TextColor(t.TextMuted).Grow(1)
					if iconButton(c, plus, "添加文件夹").Tooltip("添加文件夹").MarginEnd(-6).Disabled(v.remoteWorkspaceBusy).Clicked() {
						v.chooseRemoteWorkspaceDirectory(true)
					}
				})
				for _, folder := range strings.Split(v.remoteWorkspaceExtra, "\n") {
					folder = strings.TrimSpace(folder)
					if folder == "" {
						continue
					}
					n.Row(c.Key("extra:" + folder)).FillWidth().MinHeight(32).Gap(8).AlignItems(n.Center).Transition(disclosureMotion(c, 180*time.Millisecond)).Children(func() {
						n.Text(c, folder).SingleLine().Grow(1).FontSize(12).TooltipWhenTruncated(folder)
						if iconButton(c, closeIcon, "移除附加目录："+folder).MarginEnd(-6).Disabled(v.remoteWorkspaceBusy).Clicked() {
							remaining := []string{}
							for _, old := range strings.Split(v.remoteWorkspaceExtra, "\n") {
								if strings.TrimSpace(old) != folder {
									remaining = append(remaining, old)
								}
							}
							v.remoteWorkspaceExtra = strings.Join(remaining, "\n")
						}
					})
				}
				if v.remoteWorkspaceError != "" {
					n.Column(c.Key("remote-workspace-error")).FillWidth().Padding(8, 0, 0).Children(func() {
						configurationInlineError(c, "", v.remoteWorkspaceError, "", nil)
					})
				}
			})
		})
		n.Row(c).FillWidth().Gap(8).Justify(n.End).Children(func() {
			if ghost(c, "取消").Disabled(v.remoteWorkspaceBusy).Clicked() {
				v.remoteWorkspaceOpen = false
			}
			if n.PrimaryButton(c, "创建").Label("创建远程工作区").Height(28).Radius(6).FontSize(13).Disabled(v.remoteWorkspaceBusy || strings.TrimSpace(v.remoteWorkspacePath) == "").Clicked() {
				v.submitRemoteWorkspace()
			}
		})
	})
}

// Dismissing the add-device flow discards its drafts. Internal back navigation
// only cancels the connection attempt so the current flow can restore its input.
func (v *View) dismissDeviceSetup() {
	if f := v.workspaceCreation; f != nil {
		f.adding = false
	}
	v.cancelSSHCheck()
	v.sshTarget, v.sshName, v.sshPort, v.sshError = "", "", "", ""
	v.sshTailnetPeer, v.sshExpectedDevice = "", ""
	v.sshSetup = app.DeviceSetupCheck{}
	v.sshAgents = nil
	v.welcome = nil
	if v.tailnet != nil {
		v.tailnet.selected, v.tailnet.query = "", ""
	}
}
func (v *View) cancelSSHCheck() {
	v.Model.ServicePreparationDeviceID = ""
	if p := v.currentServicePreparation(); p != nil && (p.Phase == app.ServiceStaging || p.Phase == app.ServiceReadyToUpdate || p.Phase == app.ServiceWaiting || p.Phase == app.ServiceFailed) {
		delete(v.Model.ServicePreparations, p.Info.DeviceID)
		if v.Saver != nil {
			v.queueState()
		}
	}

	v.sshHostKey = nil
	v.retireSSHSetupTerminal()
	busy := v.sshCheck.busy()
	if v.sshCheck == sshSaving && v.sshAgents != nil {
		v.sshAgents.busy = false
	}
	v.sshCheck = v.sshCheck.close()
	v.sshRequest = ""
	if busy && v.Controller != nil {
		v.Controller.Do(app.Job{Method: "$device.cancel"})
	}
}
func (v *View) checkSSHDevice() {
	port := 0
	if text := strings.TrimSpace(v.sshPort); text != "" {
		n, err := strconv.Atoi(text)
		if err != nil || n < 1 || n > 65535 {
			v.sshError = "请输入有效的 SSH 端口"
			return
		}
		port = n
	}
	ssh := v.setupSSH(port)
	if err := ssh.Validate(); err != nil {
		v.sshError = err.Error()
		return
	}
	if existing := v.currentServicePreparation(); existing != nil && existing.Phase != app.ServiceFailed {
		if existing.Phase == app.ServiceInterrupted {
			existing.Phase = app.ServiceObserving
		}
		v.acceptServicePreparation(existing)
		return
	}
	trust := v.sshHostKey
	v.sshHostKey = nil
	request := domain.NewID()
	v.sshRequest = request
	v.sshCheck = v.sshCheck.begin()
	v.sshError = ""
	name := strings.TrimSpace(v.sshName)
	if name == "" {
		name = ssh.Target
	}
	if !v.Controller.Do(app.Job{Method: "$device.check", Input: app.CheckSSHDevice{Name: name, SSH: ssh, Trust: trust}, Apply: func(m *app.Model, b json.RawMessage, err error) {
		if v.sshRequest != request {
			return
		}
		v.sshCheck = v.sshCheck.finish()
		if !v.sshCheck.open() {
			return
		}
		if err != nil {
			if errors.Is(err, context.DeadlineExceeded) {
				v.sshError = "连接超时（10 秒），请检查地址后重试"
			} else {
				v.sshError = err.Error()
			}
			return
		}
		var result app.DeviceSetupCheck
		if err = json.Unmarshal(b, &result); err != nil {
			v.sshError = err.Error()
			return
		}
		if result.HostKey != nil {
			v.sshHostKey = result.HostKey
			v.sshCheck = sshAwaitingTrust
			return
		}
		if result.NeedsKey {
			v.sshCheck = sshNeedsKey
			if trust != nil {
				v.startSSHKeySetup()
			}
			return
		}
		if result.Info.DeviceID == m.LocalDeviceID {
			v.sshError = "这个地址连接的是这台 Mac"
			return
		}
		if existing := m.ServicePreparations[result.Info.DeviceID]; existing != nil && existing.Phase != app.ServiceFailed {
			if result.Preparation == nil && existing.ReadyAt(result.Info) {
				delete(m.ServicePreparations, result.Info.DeviceID)
				if m.ServicePreparationDeviceID == result.Info.DeviceID {
					m.ServicePreparationDeviceID = ""
				}
				if v.Saver != nil {
					v.queueState()
				}
			} else {
				existing.SSH = ssh
				existing.Name = name
				if existing.Phase == app.ServiceInterrupted {
					existing.Phase = app.ServiceObserving
				}
				v.acceptServicePreparation(existing)
				return
			}
		}
		v.sshSetup = result
		if result.Preparation != nil {
			v.acceptServicePreparation(result.Preparation)
			return
		}
		if result.Info.Legacy != nil || result.Info.Migration != nil {
			v.acceptSSHMigration(result.Info)
			return
		}
		if flow := v.setupMigration(); flow != nil && flow.target.Status != nil && flow.target.Status.Phase == domain.MigrationCompleted {
			delete(m.WorkerMigrations, result.Info.DeviceID)
			delete(v.workerMigrations, result.Info.DeviceID)
		}
		v.finishSSHSetup(result)

	}}) {
		v.sshCheck = v.sshCheck.finish()
		v.sshError = "操作繁忙，请重试"
	}
}

func (v *View) finishSSHSetup(result app.DeviceSetupCheck) {
	if v.mergeKnownDevice(result) {
		return
	}
	v.sshAgents = agentEditor(result.Catalog)
	v.sshCheck = sshSelecting
	if f := v.welcome; f != nil && f.key == "" {
		if v.Model.FirstRun && result.Info.DeviceID != "" {
			if f.remoteAgents == nil {
				f.remoteAgents = map[string]*deviceAgentEditor{}
			}
			if previous := f.remoteAgents[result.Info.DeviceID]; previous != nil {
				carryWelcomeAgentSelections(v.sshAgents, previous)
			}
			f.remoteAgents[result.Info.DeviceID] = v.sshAgents
		}
		f.agents = v.sshAgents
		f.agents.workerMinor = result.Info.Minor
		v.welcomeStep(welcomeAgents, 1)
	}
}

func (v *View) beginWorkspace(key string) {
	if v.Controller == nil {
		return
	}
	f := v.workspaceCreationUI()
	if f.targetDevice != "" {
		f.drafts[f.targetDevice] = workspaceCreateDraft{v.remoteWorkspaceName, v.remoteWorkspacePath, v.remoteWorkspaceExtra}
	}
	f.targetDevice, f.targetEpoch = v.Model.ConnectionDeviceID(key), v.deviceState(key).ConnectionEpoch
	draft := f.drafts[f.targetDevice]
	v.remoteWorkspaceName, v.remoteWorkspacePath, v.remoteWorkspaceExtra = draft.name, draft.path, draft.extra
	v.remoteWorkspaceConnection, v.remoteWorkspaceRequest = key, domain.NewID()
	v.remoteWorkspaceBusy, v.remoteWorkspaceError = false, ""
	v.remoteWorkspaceOpen = key != "local"
	f.localPending = key == "local"
	if key != "local" {
		return
	}
	paths, err := openWorkspaceDirectoryDialog(mygo.OpenDialogOptions{Parent: v.nativeWindow, Title: "选择工作区目录", Directory: true, Multiple: true})
	if err != nil {
		f.localPending = false
		v.Model.Error = err.Error()
		return
	}
	if len(paths) == 0 {
		f.localPending = false
		return
	}
	if f.targetDevice != v.Model.ConnectionDeviceID(key) || f.targetEpoch != v.deviceState(key).ConnectionEpoch {
		f.localPending = false
		v.Model.Error = "设备连接已改变，请重新选择工作区目录"
		return
	}
	v.createWorkspaceOn(key, protocol.WorkspaceInput{Name: path.Base(paths[0]), Folders: paths})
}
func (v *View) submitRemoteWorkspace() {
	if v.remoteWorkspaceBusy {
		return
	}
	if f := v.workspaceCreation; f != nil && (v.Model.ConnectionDeviceID(v.remoteWorkspaceConnection) != f.targetDevice || v.deviceState(v.remoteWorkspaceConnection).ConnectionEpoch != f.targetEpoch) {
		v.remoteWorkspaceError = "设备连接已改变，请重新打开创建工作区"
		return
	}
	folders := []string{strings.TrimSpace(v.remoteWorkspacePath)}
	for _, line := range strings.Split(v.remoteWorkspaceExtra, "\n") {
		if folder := strings.TrimSpace(line); folder != "" {
			folders = append(folders, folder)
		}
	}
	for _, folder := range folders {
		if !path.IsAbs(folder) {
			v.remoteWorkspaceError = "请填写目标 Mac 上的绝对路径"
			return
		}
	}
	name := strings.TrimSpace(v.remoteWorkspaceName)
	if name == "" {
		name = path.Base(folders[0])
	}
	v.remoteWorkspaceBusy = true
	v.createWorkspaceOn(v.remoteWorkspaceConnection, protocol.WorkspaceInput{Name: name, Folders: folders})
}
func (v *View) createWorkspaceOn(key string, input protocol.WorkspaceInput) {
	request := v.remoteWorkspaceRequest
	device, epoch := v.Model.ConnectionDeviceID(key), v.deviceState(key).ConnectionEpoch
	if !v.do(app.Job{ConnectionID: key, Method: "workspace.create", Input: input, Apply: func(m *app.Model, b json.RawMessage, err error) {
		current := v.remoteWorkspaceRequest == request && (v.remoteWorkspaceOpen && v.remoteWorkspaceConnection == key || key == "local" && v.workspaceCreation != nil && v.workspaceCreation.localPending)
		if m.ConnectionDeviceID(key) != device || v.deviceState(key).ConnectionEpoch != epoch {
			if current {
				v.remoteWorkspaceBusy = false
				v.remoteWorkspaceError = "设备连接已改变，请重新打开创建工作区"
				if key == "local" {
					v.workspaceCreation.localPending = false
					m.Error = v.remoteWorkspaceError
				}
			}
			return
		}
		if current {
			v.remoteWorkspaceBusy = false
		}
		if err != nil {
			if !current {
				return
			}
			v.remoteWorkspaceError = err.Error()
			m.Error = err.Error()
			return
		}
		var w domain.Workspace
		if err = json.Unmarshal(b, &w); err != nil {
			if current {
				v.remoteWorkspaceError = "设备返回的工作区无效"
				m.Error = fmt.Sprint(err)
			}
			return
		}
		if w.ID == "" || w.DeviceID != device {
			if current {
				v.remoteWorkspaceError = "设备返回的工作区无效"
			}
			return
		}
		if state := m.DeviceStates[key]; state != nil {
			found := false
			for i, old := range state.Snapshot.Workspaces {
				if old.ID == w.ID {
					state.Snapshot.Workspaces[i] = w
					found = true
					break
				}
			}
			if !found {
				state.Snapshot.Workspaces = append(state.Snapshot.Workspaces, w)
			}
		}
		if current {
			if v.workspaceCreation != nil {
				delete(v.workspaceCreation.drafts, device)
				v.workspaceCreation.targetDevice, v.workspaceCreation.localPending = "", false
			}
			v.remoteWorkspaceOpen = false
			m.RefreshDevices()
			if v.devices {
				v.createdWorkspaceID, v.createdWorkspaceName, v.createdWorkspaceKey = w.ID, w.Name, key
				v.pathNotice = devicePathNotice{text: "已创建工作区「" + w.Name + "」", at: v.frameTime}
			} else {
				m.WorkspaceID = w.ID
				m.ActiveConnection = key
				v.home()
				v.focusComposer = true
			}
		}
	}}) {
		v.remoteWorkspaceBusy = false
		v.remoteWorkspaceError = "操作繁忙，请重试"
	}
}

func deviceLatency(state *app.DeviceState, now time.Time) string {
	if len(state.Paths) > 0 {
		for _, s := range state.Paths {
			if s.Phase == app.PathActive && state.Connected {
				return pathTiming(s, now)
			}
		}
		if state.WorkerUnavailable() {
			for _, s := range state.Paths {
				if s.Phase == app.PathWorkerUnavailable {
					return pathTiming(s, now)
				}
			}
		}
		return "—"
	}
	if !state.TransportReachable() {
		return "—"
	}
	if state.Timing == nil || now.Sub(state.Timing.ObservedAt) > 30*time.Second {
		return "待测"
	}
	return fmt.Sprintf("%.1f ms", state.Timing.Milliseconds)
}
