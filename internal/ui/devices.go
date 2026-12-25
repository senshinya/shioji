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
	"github.com/egoist/mygo/style"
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

var workspaceIcon = svg("M2 4h6l2 2h8v10H2z")

func (v *View) deviceState(key string) *app.DeviceState {
	if state := v.Model.DeviceStates[key]; state != nil {
		return state
	}
	if key == "local" && len(v.Model.DeviceStates) == 0 {
		return &app.DeviceState{Connected: v.Model.Connected, Readiness: v.Model.Readiness, Snapshot: v.Model.Snapshot, ConnectionEpoch: v.Model.ConnectionEpoch, ConnectionPhase: v.Model.ConnectionPhase, Paths: v.Model.DevicePaths, WorkerService: v.Model.WorkerService}
	}
	return &app.DeviceState{}
}
func (v *View) openDeviceList() {
	v.skillReturn = nil
	v.deviceSearch = ""
	v.deviceSelected = "local"
	v.deviceTab = "settings"
	v.deviceList = true
	v.devices = true
}

func (v *View) deviceView(t *n.Theme) {
	c := n.Current()
	size := c.Size()
	m := v.Model
	if v.deviceSelected == "" {
		v.deviceSelected = "local"
	}
	searchSig := v.stringSignal("device-search", &v.deviceSearch)
	listOpenSig := v.boolSignal("device-list", &v.deviceList)
	selectedSig := v.stringSignal("device-selected", &v.deviceSelected)
	deviceSidebarBg := style.LightDark(style.Palette.Surface, style.Hex("#1c1c1c"))

	renderCollection := func(narrow bool) {
		colWidth := style.Px(232)
		colGrow := float32(0)
		if narrow {
			colWidth = style.Fill
			colGrow = 1
		}
		n.Column().Key("device-collection").Style(
			style.Width(colWidth),
			style.Grow(colGrow),
			style.Height(style.Fill),
			style.Padding(mainWindowTopInset, 8, 8, 8),
		).Label("设备列表").Children(func() {
			n.Column().Style(
				style.Width(style.Fill),
				style.Height(style.Fill),
				style.Radius(14),
				style.Background(deviceSidebarBg),
				style.BorderWidth(1),
				style.BorderColor(style.Palette.Border),
				style.Gap(sidebarHeaderGap),
				style.Padding(sidebarHeaderTopInset, 8, 8, 8),
			).Children(func() {
				n.Row().Style(style.Width(style.Fill), style.Height(sidebarTitlebarHeight)).DragWindow()
				navButton(deviceBackIcon, "返回会话", style.Palette.TextMuted).OnClick(func() {
					v.devices = false
					v.Sync()
				})
				n.Row().Style(style.Width(style.Fill), style.Padding(8, 4), style.Gap(4), style.Align(style.Center)).Children(func() {
					ed := textField(searchSig).Placeholder("搜索设备")
					ed.Style(style.MinWidth(0), style.Grow(1), style.Height(28), style.FontSize(12), style.Background(style.Palette.Background)).Label("搜索设备")
					add := iconButton(plus, "添加设备")
					v.choiceMenu(t, "add-device", add, []menuChoice{{id: "ssh", name: "通过 SSH", icon: commandTerminalIcon, choose: func() {
						v.dismissDeviceSetup()
						v.sshCheck = v.sshCheck.show()
						v.bump(v.signals().devicesRev, v.signals().overlayRev, v.signals().welcomeRev)
						v.Sync()
					}}, {id: "tailnet", name: "通过 Tailnet", icon: tailscaleMark, choose: func() {
						v.dismissDeviceSetup()
						v.beginTailnet()
						v.bump(v.signals().devicesRev, v.signals().tailnetRev, v.signals().overlayRev)
						v.Sync()
					}}, v.relayChoice("")})
				})
				n.ScrollView().Style(style.Width(style.Fill), style.Grow(1)).Children(func() {
					type deviceRow struct {
						key, name string
						glyph     *n.SVG
						selected  bool
						theme     *n.Theme
					}
					n.For(func() []deviceRow {
						v.signals().devicesRev.Get()
						v.signals().tailnetRev.Get()
						q := strings.ToLower(strings.TrimSpace(searchSig.Get()))
						current, theme := selectedSig.Get(), c.Theme()
						var rows []deviceRow
						add := func(key, name, address string) {
							if q == "" || strings.Contains(strings.ToLower(name+" "+address), q) {
								rows = append(rows, deviceRow{key, name, v.deviceGlyph(key), key == current, theme})
							}
						}
						add("local", m.LocalName(), "")
						for _, conn := range m.Connections {
							add(conn.ID, conn.Name, conn.ActiveSSH().Target)
						}
						return rows
					}, func(item deviceRow) string { return item.key }, func(item deviceRow) {
						key, name, isSelected, theme := item.key, item.name, item.selected, item.theme
						btnAttrs := []style.Attr{style.Width(style.Fill), style.Height(52), style.Padding(6, 10), style.Radius(7)}
						if isSelected {
							btnAttrs = append(btnAttrs, style.Background(style.Palette.SurfacePressed))
						}
						btn := control(6).Key(key).Style(btnAttrs...).Label("选择设备：" + name)
						btn.Children(func() {
							n.Row().Style(style.Width(style.Fill), style.Gap(10), style.Align(style.Baseline)).Children(func() {
								inlineSymbol(item.glyph, name, n.Font{Family: theme.Font, Size: 13, Weight: 400}, 16, style.Palette.TextMuted)
								n.Column().Style(style.Grow(1)).Children(func() {
									weight := style.Weight(400)
									if isSelected {
										weight = 500
									}
									n.Text(name).Style(style.FontSize(13), style.FontWeight(weight), style.FixedLineHeight(20), style.SingleLine(true)).TooltipTruncated()
									n.Row().Style(style.Gap(5), style.Align(style.Baseline)).Children(func() {
										v.deviceRowStatus(c, theme, key)
									})
								})
							})
						})
						btn.OnClick(func() {
							if v.deviceSelected == key {
								v.deviceTab = ""
							}
							v.deviceSelected = key
							v.deviceList = false
							selectedSig.Set(key)
							listOpenSig.Set(false)
							v.bump(v.signals().devicesRev)
							v.Sync()
						})
					})
				})
				deviceDivider()
				type tailnetRow struct {
					selected, starting bool
					color              style.Color
					theme              *n.Theme
				}
				n.DynamicOn(func() tailnetRow {
					v.signals().tailnetRev.Get()
					theme := c.Theme()
					return tailnetRow{selectedSig.Get() == "tailnet", m.Tailnet.State == "Starting", tailnetStatusColor(theme, m.Tailnet), theme}
				}, func(snap tailnetRow) {
					theme := snap.theme
					btnAttrs := []style.Attr{style.Width(style.Fill), style.Height(32), style.Padding(0, 10, 0, 10), style.Radius(7)}
					if snap.selected {
						btnAttrs = append(btnAttrs, style.Background(style.Palette.SurfacePressed))
					}
					tailnetColor, tailnetWeight := style.Palette.TextMuted, 400
					if snap.selected {
						tailnetColor, tailnetWeight = style.Palette.Text, 500
					}

					control(6).Style(btnAttrs...).Label("Tailnet").Children(func() {
						n.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Baseline)).Children(func() {
							inlineIconText(tailscaleMark, "Tailnet", n.Font{Family: theme.Font, Size: 12, Weight: tailnetWeight}, 14, 8, tailnetColor).Style(style.Grow(1))
							statusDot("Tailnet", n.Font{Family: theme.Font, Size: 12, Weight: tailnetWeight}, snap.color, snap.starting)
						})
					}).OnClick(func() {
						v.deviceSelected = "tailnet"
						v.deviceList = false
						selectedSig.Set("tailnet")
						listOpenSig.Set(false)
						v.bump(v.signals().devicesRev, v.signals().tailnetRev)
						v.Sync()
					})
				})
			})
		})
	}
	renderDetail := func() {
		n.Column().Key("device-pane").Style(style.Width(style.Fill), style.Height(style.Fill), style.Grow(1)).Children(func() {
			n.DynamicOn(func() string {
				v.signals().devicesRev.Get()
				sel := selectedSig.Get()
				if sel == "" {
					sel = "local"
				}
				return sel
			}, func(sel string) {
				v.deviceDetail(n.Untrack(c.Theme), sel)
			})
		})
	}

	n.Row().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		n.DynamicOn(func() bool { return size.Get().Width < 900 }, func(narrow bool) {
			if !narrow {
				renderCollection(false)
				renderDetail()
				return
			}
			detailOpen := func() bool { return !listOpenSig.Get() }
			n.Box().Key("device-narrow-panel").Style(
				style.Width(style.Fill),
				style.Height(style.Fill),
				style.Overflow(style.Clip),
			).Children(func() {
				n.Column().Style(
					style.Width(style.Fill),
					style.Height(style.Fill),
					style.Background(style.Palette.Background),
				).IgnoreInput(detailOpen).AccessHidden(detailOpen).Children(func() {
					renderCollection(true)
				})
				n.Show(detailOpen, func() {
					slideX := float32(0)
					if !n.Untrack(c.Preferences).ReduceMotion {
						slideX = max(size.Peek().Width, 320)
					}
					n.Column().Key("device-narrow-detail").Style(
						style.Position(style.Absolute),
						style.Top(0),
						style.Left(0),
						style.Width(style.Fill),
						style.Height(style.Fill),
						style.Background(style.Palette.Background),
						style.Enter(style.X(slideX)),
						style.Exit(style.X(slideX)),
						n.Animate(&n.Transition{
							Pose:      true,
							Animation: motionAnimation(240 * time.Millisecond),
						}),
					).Children(func() {
						renderDetail()
					})
				})
			})
		})
	})
}

func (v *View) deviceRowStatus(c *n.Context, theme *n.Theme, key string) {
	type rowStatus struct {
		connected, unavailable, tailnet bool
		progress                        string
	}
	n.DynamicOn(func() rowStatus {
		v.signals().devicesRev.Get()
		v.signals().tailnetRev.Get()
		state := v.deviceState(key)
		_, tailnet := v.connectionPeer(key)
		progress := ""
		if key == "local" && state.WorkerService != nil && (state.Connected || state.WorkerService.Phase == app.WorkerUpdating) && state.ConnectionPhase != app.ConnectionSyncFailed && state.ConnectionPhase != app.ConnectionUnavailable {
			progress = state.WorkerService.LocalProgress()
		}
		return rowStatus{state.Connected, state.WorkerUnavailable() && progress == "", tailnet, progress}
	}, func(status rowStatus) {
		label := func() string {
			if key == "local" {
				if status.progress != "" {
					return status.progress
				}
				if status.unavailable {
					return "这台 Mac · 服务未就绪"
				}
				return "这台 Mac"
			}
			transportName := "直连 SSH"
			for _, d := range v.Model.Connections {
				if d.ID == key && d.ActiveSSH().RelayID != "" {
					transportName = "经 " + d.ActiveSSH().RelayName
				}
			}
			if status.tailnet {
				transportName = "Tailnet"
			}
			if status.unavailable {
				return transportName + " · 仅 SSH"
			}
			v.signals().deviceTimingRev.Get()
			v.signals().devicesRev.Get()
			return transportName + " · " + deviceLatency(v.deviceState(key), c.Now())
		}
		color := style.Palette.TextMuted
		if status.connected {
			color = style.Palette.Success
		} else if status.unavailable {
			color = style.Palette.Warning
		}
		statusDot(n.Untrack(label), n.Font{Family: theme.Font, Size: 11, Weight: 400}, color, false)
		n.Text(label).Style(style.FontSize(11), style.FontFeatures("tnum"), style.FixedLineHeight(16), style.SingleLine(true), style.TextColor(style.Palette.TextMuted))
	})
}

func (v *View) deviceDialogs(t *n.Theme) {
	c := n.Current()
	size := c.Size()
	dialog := func(open *n.Signal[bool], key string, body func()) {
		panelWidth := float32(420)
		if key == "ssh-setup-dialog" {
			panelWidth = 520
		}
		compactDialog(t, open, panelWidth, func(panel n.Element) {
			panel.Key(key).Style(style.Gap(12)).Children(body)
		})
	}

	v.relayDialog(t)
	sshOpenSig := v.dialogOpenSignal("ssh-setup-dialog")
	n.Watch(func() bool {
		v.signals().devicesRev.Get()
		v.signals().overlayRev.Get()
		v.signals().welcomeRev.Get()
		return !v.Model.FirstRun && v.sshCheck.open()
	}, func(want, _ bool) {
		if sshOpenSig.Peek() != want {
			sshOpenSig.Set(want)
		}
	})
	n.Watch(sshOpenSig.Get, func(open, prev bool) {
		if !open && prev && !v.Model.FirstRun && v.sshCheck.open() {
			v.dismissDeviceSetup()
			v.bump(v.signals().devicesRev, v.signals().overlayRev, v.signals().welcomeRev)
			v.Sync()
		}
	})
	dialog(sshOpenSig, "ssh-setup-dialog", func() {
		n.DynamicOn(func() struct {
			open     bool
			expected string
			theme    *n.Theme
		} {
			v.signals().devicesRev.Get()
			v.signals().welcomeRev.Get()
			return struct {
				open     bool
				expected string
				theme    *n.Theme
			}{
				open:     !v.Model.FirstRun && v.sshCheck.open(),
				expected: v.sshExpectedDevice,
				theme:    c.Theme(),
			}
		}, func(snap struct {
			open     bool
			expected string
			theme    *n.Theme
		}) {
			if snap.open {
				v.sshDeviceForm(snap.theme)
			}
		})
	})

	remoteOpenSig := v.boolSignal("remote-workspace-open", &v.remoteWorkspaceOpen)
	remotePathSig := v.stringSignal("remote-workspace-path", &v.remoteWorkspacePath)
	remoteNameSig := v.stringSignal("remote-workspace-name", &v.remoteWorkspaceName)
	dialog(remoteOpenSig, "remote-workspace-dialog", func() {
		n.DynamicOn(func() struct {
			conn  string
			rev   uint64
			theme *n.Theme
		} {
			return struct {
				conn  string
				rev   uint64
				theme *n.Theme
			}{conn: v.remoteWorkspaceConnection, rev: v.signals().devicesRev.Get(), theme: c.Theme()}
		}, func(snap struct {
			conn  string
			rev   uint64
			theme *n.Theme
		}) {
			theme := snap.theme
			n.Column().Style(style.Width(style.Fill), style.Gap(2)).Children(func() {
				n.Text("新建工作区").Style(style.FontSize(14), style.FontWeight(500), style.FixedLineHeight(22))
				name := v.Model.DeviceName(v.Model.ConnectionDeviceID(v.remoteWorkspaceConnection))
				n.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Baseline)).Children(func() {
					inlineIconText(v.deviceGlyph(v.remoteWorkspaceConnection), name, n.Font{Family: theme.Font, Size: 12, Weight: 400}, 13, 6, style.Palette.TextMuted)
				})
			})
		})
		busyFn := func() bool {
			v.signals().overlayRev.Get()
			v.signals().devicesRev.Get()
			return v.remoteWorkspaceBusy
		}
		n.ScrollView().Key("workspace-fields").Style(
			style.Width(style.Fill),
			style.MaxHeight(func() style.Length { return style.Px(max(0, size.Get().Height-140)) }),
		).Children(func() {
			n.Column().Style(style.Width(style.Fill), style.Gap(12)).Children(func() {
				n.Column().Style(style.Width(style.Fill), style.Gap(4)).Children(func() {
					n.Text("主目录").Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
					n.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
						ed := configurationTextField(remotePathSig).Placeholder("该设备上的绝对路径")
						ed.Style(style.MinWidth(0), style.Grow(1), style.Height(32), style.FontSize(13)).Label("远程主目录").Disabled(busyFn)
						choose := iconButton(workspaceIcon, "选择主目录").Style(style.MarginEnd(-6)).Disabled(busyFn)
						choose.OnClick(func() {
							v.chooseRemoteWorkspaceDirectory(false)
						})
					})
				})
				n.Column().Style(style.Width(style.Fill), style.Gap(4)).Children(func() {
					n.Text("名称").Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
					ed := configurationTextField(remoteNameSig).Placeholder("使用目录名称")
					ed.Style(style.Height(32), style.FontSize(13)).Label("工作区名称").Disabled(busyFn)
				})
				n.Row().Style(style.Width(style.Fill), style.Align(style.Center)).Children(func() {
					n.Text("附加目录").Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.Grow(1))
					iconButton(plus, "添加文件夹").Tooltip("添加文件夹").Style(style.MarginEnd(-6)).Disabled(busyFn).OnClick(func() {
						v.chooseRemoteWorkspaceDirectory(true)
					})
				})
				n.DynamicOn(func() struct {
					extra string
					err   string
					busy  bool
				} {
					v.signals().overlayRev.Get()
					v.signals().devicesRev.Get()
					return struct {
						extra string
						err   string
						busy  bool
					}{extra: v.remoteWorkspaceExtra, err: v.remoteWorkspaceError, busy: v.remoteWorkspaceBusy}
				}, func(snap struct {
					extra string
					err   string
					busy  bool
				}) {
					for _, raw := range strings.Split(snap.extra, "\n") {
						folder := strings.TrimSpace(raw)
						if folder == "" {
							continue
						}
						n.Row().Key("extra:"+folder).Style(style.Width(style.Fill), style.MinHeight(32), style.Gap(8), style.Align(style.Center), disclosureStyle(180*time.Millisecond)).Children(func() {
							n.Text(folder).Style(style.SingleLine(true), style.Grow(1), style.FontSize(12)).TooltipTruncated()
							iconButton(closeIcon, "移除附加目录："+folder).Style(style.MarginEnd(-6)).Disabled(snap.busy).OnClick(func() {
								remaining := []string{}
								for _, old := range strings.Split(v.remoteWorkspaceExtra, "\n") {
									if strings.TrimSpace(old) != folder {
										remaining = append(remaining, old)
									}
								}
								v.remoteWorkspaceExtra = strings.Join(remaining, "\n")
								v.bump(v.signals().overlayRev)
							})
						})
					}
					if snap.err != "" {
						n.Column().Key("remote-workspace-error").Style(style.Width(style.Fill), style.Padding(8, 0, 0, 0)).Children(func() {
							configurationInlineError("", snap.err, "", nil)
						})
					}
				})
			})
		})
		n.Row().Style(style.Width(style.Fill), style.Gap(8), style.Justify(style.End)).Children(func() {
			ghost("取消").Disabled(busyFn).OnClick(func() {
				v.remoteWorkspaceOpen = false
				remoteOpenSig.Set(false)
				v.bump(v.signals().overlayRev)
				v.Sync()
			})
			n.PrimaryButton("创建").Label("创建远程工作区").Style(style.Height(28), style.Radius(6), style.FontSize(13)).Disabled(func() bool {
				return busyFn() || strings.TrimSpace(remotePathSig.Get()) == ""
			}).OnClick(func() {
				v.submitRemoteWorkspace()
			})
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
		defer func() {
			v.bump(v.signals().devicesRev, v.signals().overlayRev, v.signals().welcomeRev)
			v.Sync()
		}()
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
	v.Sync()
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
			v.remoteWorkspaceError = "请填写目标设备上的绝对路径"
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
		defer func() {
			v.bump(v.signals().devicesRev, v.signals().overlayRev, v.signals().sidebarRev)
			v.Sync()
		}()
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
				v.pathNotice = devicePathNotice{text: "已创建工作区「" + w.Name + "」", at: migrationNow()}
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
