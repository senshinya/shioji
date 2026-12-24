package ui

import (
	"encoding/json"
	"fmt"
	"shioji/internal/app"
	"shioji/internal/domain"
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
)

var deviceDetailsArrow = svg("M3 10h14M12 5l5 5-5 5")
var coffeeIcon = svg("M3 7h11v6a4 4 0 0 1-4 4H7a4 4 0 0 1-4-4zM14 7h1a3 3 0 0 1 0 6h-1M6 2v2M10 2v2M14 2v2")

type devicePowerUI struct {
	epoch      string
	pending    *domain.KeepAwakeInput
	checking   bool
	checkAfter time.Time
	error      string
}

func (v *View) powerUI() *devicePowerUI {
	root := v.splitRoot()
	key := v.Model.ConnectionID()
	if root.devicePower == nil {
		root.devicePower = map[string]*devicePowerUI{}
	}
	state := root.devicePower[key]
	epoch := v.Model.ConnectionEpoch
	if state == nil || state.epoch != epoch {
		state = &devicePowerUI{epoch: epoch}
		root.devicePower[key] = state
	}
	if state.checking && v.Model.DeviceHealth != nil && v.Model.DeviceHealth.ObservedAt.After(state.checkAfter) {
		state.checking = false
	}
	if pending, health := state.pending, v.Model.DeviceHealth; pending != nil && health != nil &&
		health.KeepAwake.Available && health.KeepAwake.Revision > pending.Revision && health.KeepAwake.Enabled == pending.Enabled {
		state.pending = nil
	}
	return state
}
func deviceHealthFresh(m *app.Model, now time.Time) bool {
	h := m.DeviceHealth
	return m.Connected && m.WorkerMinor >= 38 && h != nil && !h.ObservedAt.IsZero() && !h.ObservedAt.After(now) && now.Sub(h.ObservedAt) < 8*time.Second
}
func (v *View) changeKeepAwake(enabled bool) {
	m := v.Model
	u := v.powerUI()
	if !deviceHealthFresh(m, time.Now()) || u.pending != nil || u.checking || !m.DeviceHealth.KeepAwake.Available {
		return
	}
	key, epoch := m.ConnectionID(), m.ConnectionEpoch
	input := domain.KeepAwakeInput{Enabled: enabled, Revision: m.DeviceHealth.KeepAwake.Revision}
	u.pending, u.error = &input, ""
	v.bump(v.signals().deviceHealthRev)
	if !v.do(app.Job{ConnectionID: key, Method: "device.keepAwake", Input: input, Apply: func(model *app.Model, body json.RawMessage, err error) {
		defer func() {
			v.bump(v.signals().deviceHealthRev)
			v.Sync()
		}()
		currentEpoch := model.ConnectionEpoch
		if state := model.DeviceStates[key]; state != nil {
			currentEpoch = state.ConnectionEpoch
		}
		if currentEpoch != epoch || u.pending != &input {
			return
		}
		u.pending = nil
		if err != nil {
			u.error = err.Error()
			u.checking = true
			u.checkAfter = time.Now()
			return
		}
		var report domain.DeviceHealth
		if err = json.Unmarshal(body, &report); err != nil {
			u.error = "无法读取保持唤醒回执"
			u.checking = true
			u.checkAfter = time.Now()
			return
		}
		expected := model.KnownDeviceID
		if state := model.DeviceStates[key]; state != nil {
			expected = state.Snapshot.DeviceID
		}
		if expected != "" && report.DeviceID != expected {
			u.error = "设备身份已改变，请重新连接"
			u.checking = true
			u.checkAfter = time.Now()
			return
		}
		if len(model.DeviceStates) > 0 {
			model.ApplyDeviceUpdate(key, func(p *app.Model) { p.SetDeviceHealth(report, time.Now()) })
		} else {
			model.SetDeviceHealth(report, time.Now())
		}
	}}) {
		u.pending = nil
		u.error = "设备操作队列繁忙，请重试"
		v.bump(v.signals().deviceHealthRev)
	}
}
func (v *View) currentDeviceControl(t *n.Theme) {
	c := n.Current()
	m := v.Model
	sig := v.signals()

	type deviceTarget struct {
		key   string
		linux bool
	}
	n.DynamicOn(func() deviceTarget {
		sig.activeDeviceID.Get()
		sig.devicesRev.Get()
		return deviceTarget{m.ConnectionID(), m.WorkerService != nil && m.WorkerService.Build != nil && m.WorkerService.Build.OS == "linux"}
	}, func(target deviceTarget) {
		key, linux := target.key, target.linux
		var cancelStale func()
		var scheduleStale func()
		scheduleStale = func() {
			if cancelStale != nil {
				cancelStale()
				cancelStale = nil
			}
			if !deviceHealthFresh(m, c.Now()) {
				return
			}
			curH := m.DeviceHealth
			if curH == nil {
				return
			}
			delay := curH.ObservedAt.Add(8 * time.Second).Sub(c.Now())
			if delay <= 0 {
				v.bump(sig.deviceHealthRev)
				return
			}
			cancelStale = c.After(delay, func() {
				cancelStale = nil
				if !deviceHealthFresh(m, c.Now()) {
					v.bump(sig.deviceHealthRev)
					return
				}
				scheduleStale()
			})
		}
		scheduleStale()
		n.Watch(func() uint64 { return sig.deviceHealthRev.Get() }, func(_, _ uint64) {
			scheduleStale()
		})
		n.OnCleanup(func() {
			if cancelStale != nil {
				cancelStale()
				cancelStale = nil
			}
		})

		deviceStatusFn := func() (string, string, app.ConnectionPhase, bool) {
			name := m.CurrentDeviceName()
			presentationConnected := v.currentPresentationConnected()
			phase := v.currentConnectionPhase()
			if presentationConnected && !m.Connected {
				phase = app.ConnectionIdle
			}
			status := connectionPhaseLabel(phase)
			if v.agentCheckPending() {
				status = "正在检查 Agent"
			}
			if progress := v.localHandoff(); progress != "" {
				status = progress
				phase = app.ConnectionSyncing
				presentationConnected = false
			}
			return name, status, phase, presentationConnected
		}

		device := control().Key("current-device:"+key).Style(
			s.Height(toolbarActionSize), s.MaxWidth(200), s.MinWidth(0), s.Shrink(1), s.Padding(0, 6, 0, 6), s.Radius(6),
		).Label("当前设备").Tooltip(func() string {
			sig.devicesRev.Get()
			sig.headerRev.Get()
			return m.CurrentDeviceName()
		}).Description(func() string {
			sig.devicesRev.Get()
			sig.headerRev.Get()
			_, status, _, _ := deviceStatusFn()
			return status
		})
		device.Children(func() {
			n.Dynamic(func() {
				sig.devicesRev.Get()
				sig.headerRev.Get()
				theme := c.Theme()
				name, status, phase, presentationConnected := deviceStatusFn()
				n.Row().Style(s.Gap(6), s.Align(s.Baseline)).Children(func() {
					color := s.Palette.TextMuted
					if presentationConnected && phase == app.ConnectionIdle {
						color = s.Palette.Success
					} else if phase == app.ConnectionWorkerUnavailable {
						color = s.Palette.Warning
					}
					font := n.Font{Family: theme.Font, Size: 11, Weight: 400}
					statusDotSize(name, font, color, 4, false).Label("设备连接指示")
					inlineIconText(v.deviceGlyph(key), name, font, 14, 6, s.Palette.TextMuted).Style(s.MinWidth(0), s.Shrink(1), s.Ellipsis("…"))
					if status != "" && (v.connectionBlocker() == "" || phase == app.ConnectionWorkerUnavailable) {
						n.Text(status).Style(s.SingleLine(true), s.NoShrink(true), s.FontSize(11), s.FixedLineHeight(20), s.TextColor(s.Palette.TextMuted))
					}
					inlineSymbol(chevron, name, font, 12, s.Palette.TextMuted)
				})
			})
		})
		open := v.menuOpenSignal("device-panel:" + key)
		trackPopupOpen(open)
		device.OnClick(func() {
			open.Set(!open.Peek())
		})

		keepAwakeState := func() (known, on, pending, checking bool) {
			u := v.powerUI()
			h := m.DeviceHealth
			fresh := deviceHealthFresh(m, c.Now())
			known = fresh && !u.checking && h != nil && h.KeepAwake.Available
			on = known && h.KeepAwake.Enabled
			pending = u.pending != nil
			if pending {
				on = !u.pending.Enabled
			}
			checking = u.checking
			return known, on, pending, checking
		}
		if !linux {
			quick := control().Key("keep-awake:"+key).Style(
				s.Width(toolbarActionSize), s.Height(toolbarActionSize), s.Radius(6), s.TextColor(s.Palette.TextMuted),
				s.Dynamic(func() s.Attr {
					sig.deviceHealthRev.Get()
					_, on, _, _ := keepAwakeState()
					if on {
						return s.Background(s.Palette.SurfacePressed)
					}
					return s.Of()
				}),
			).Label("保持设备唤醒").Tooltip(func() string {
				sig.deviceHealthRev.Get()
				_, _, pending, _ := keepAwakeState()
				if pending {
					return "正在更新保持唤醒"
				}
				return "保持设备唤醒"
			}).Description(func() string {
				sig.deviceHealthRev.Get()
				_, _, pending, _ := keepAwakeState()
				if pending {
					return "正在更新保持唤醒"
				}
				return ""
			}).Disabled(func() bool {
				sig.deviceHealthRev.Get()
				known, _, pending, checking := keepAwakeState()
				return v.Controller == nil || !known || pending || checking
			})
			quick.Children(func() {
				n.DynamicOn(func() bool {
					sig.deviceHealthRev.Get()
					_, _, pending, _ := keepAwakeState()
					return pending
				}, func(pending bool) {
					if pending {
						serviceSpinner("正在更新", n.Font{Family: n.Untrack(c.Theme).Font, Size: 11}, s.Palette.TextMuted)
					} else {
						n.Icon(coffeeIcon).Key("coffee").Style(s.Width(16), s.Height(16))
					}
				})
			})
			quick.Draw(func(p *n.Painter, r n.Rect) {
				_, on, _, _ := keepAwakeState()
				if on {
					p.Fill(n.Rect{X: r.X + r.W/2 - 2, Y: r.Y + r.H - 4, W: 4, H: 2}, p.Theme().TextMuted, 1)
				}
			})
			n.Watch(func() uint64 { return sig.deviceHealthRev.Get() }, func(_, _ uint64) {
				quick.Repaint()
			})
			quick.OnClick(func() {
				_, on, _, _ := keepAwakeState()
				v.changeKeepAwake(!on)
			})
		}
		n.PopoverBase(device, open, func(panel n.Element) {
			informationPopoverSurface(panel, n.Untrack(c.Theme)).Key("device-panel:"+key).
				Style(s.Width(292), popupMotionStyle()).Label("当前设备状态").Children(func() {
				n.Column().Style(s.Width(s.Fill), s.Gap(0)).Children(func() {
					n.DynamicOn(func() uint64 {
						return sig.deviceHealthRev.Get() + sig.deviceTimingRev.Get() + sig.devicesRev.Get() + sig.headerRev.Get() + sig.tailnetRev.Get()
					}, func(uint64) {
						theme := n.Untrack(c.Theme)
						curKey := m.ConnectionID()
						curName := m.CurrentDeviceName()
						curPhase := v.currentConnectionPhase()
						if v.currentPresentationConnected() && !m.Connected {
							curPhase = app.ConnectionIdle
						}
						curU := v.powerUI()
						curH := m.DeviceHealth
						curFresh := deviceHealthFresh(m, c.Now())
						curKnown := curFresh && !curU.checking && curH.KeepAwake.Available
						curOn := curKnown && curH.KeepAwake.Enabled
						curPending := curU.pending != nil
						if curPending {
							curOn = !curU.pending.Enabled
						}
						curErr := curU.error
						if curErr == "" && curH != nil {
							curErr = curH.KeepAwake.Error
						}
						n.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
							n.Text(curName).Style(s.FontSize(13), s.FixedLineHeight(20), s.Width(s.Fill), s.SingleLine(true), s.Ellipsis("…"))

							n.Row().Style(s.Width(s.Fill), s.Gap(16)).Children(func() {
								v.deviceLoadChart(theme, "CPU", false, curFresh)
								v.deviceLoadChart(theme, "内存", true, curFresh)
							})
							if !curFresh && curH != nil {
								label := "历史数据"
								if curPhase == app.ConnectionWorkerUnavailable {
									label = "服务未就绪 · 历史数据"
								} else if !m.Connected {
									label = "离线 · 历史数据"
								}
								n.Text(label).Style(s.FontSize(11), s.FixedLineHeight(18), s.TextColor(s.Palette.TextMuted))
							}
							n.Column().Style(s.Width(s.Fill), s.Gap(0)).Children(func() {
								if curKey != "local" {
									n.Column().Style(s.Width(s.Fill), s.Gap(0)).Children(func() {
										transportLive := m.Connected || curPhase == app.ConnectionWorkerUnavailable
										if peer, ok := v.connectionPeer(curKey); ok {
											peer.Online = peer.Online && transportLive
											connection := "Tailnet"
											if latency := tailnetLatency(peer, c.Now()); latency != "尚未测量" {
												connection += " · " + latency
											}
											deviceHealthRow(theme, "连接", connection)
											deviceHealthRow(theme, "连接方式", tailnetPathLabel(peer, c.Now()))
										} else {
											deviceHealthRow(theme, "连接", "直接 SSH")
											deviceHealthRow(theme, "往返延迟", deviceLatency(&app.DeviceState{Connected: m.Connected, ConnectionPhase: curPhase, Timing: m.ConnectionTiming, Paths: m.DevicePaths}, c.Now()))
										}
									})
								}

								if linux {
									return
								}
								n.Row().Style(s.Width(s.Fill), s.Height(28), s.Gap(6), s.Align(s.Center)).Children(func() {
									font := n.Font{Family: theme.Font, Size: 12, Weight: 400}
									inlineIconText(coffeeIcon, "保持唤醒", font, 14, 6, s.Palette.TextMuted).Style(s.Y(inlineCenterOffset("保持唤醒", font)))
									n.Spacer().Style(s.Grow(1))
									if curPending {
										n.Text("正在更新").Key("power-pending").Style(s.FontSize(11), s.FixedLineHeight(18), s.TextColor(s.Palette.TextMuted))
									} else if !curKnown || curU.checking {
										n.Text("未知").Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
									}
									swSig := n.NewSignal(curOn)
									confirmedConfigurationSwitch(swSig, func() bool { return curOn }).Label("保持唤醒开关").Disabled(v.Controller == nil || !curKnown || curPending || curU.checking).OnChange(func() {
										v.changeKeepAwake(swSig.Peek())
									})
								})
								if curErr != "" {
									n.Text(curErr).Style(s.FontSize(11), s.FixedLineHeight(18), s.Width(s.Fill), s.TextColor(s.Palette.Danger)).Label("保持唤醒错误")
								}
							})
						})
					})
					n.Column().Style(s.Width(s.Fill), s.Gap(0)).Children(func() {
						v.deviceWorkerUpdateAction(n.Untrack(c.Theme), key, open)
						n.DynamicOn(func() struct {
							key       string
							reachable bool
						} {
							_ = v.signals().devicesRev.Get()
							_ = v.signals().headerRev.Get()
							curKey := m.ConnectionID()
							curPhase := v.currentConnectionPhase()
							if v.currentPresentationConnected() && !m.Connected {
								curPhase = app.ConnectionIdle
							}
							return struct {
								key       string
								reachable bool
							}{key: curKey, reachable: m.Connected || curPhase == app.ConnectionWorkerUnavailable}
						}, func(snap struct {
							key       string
							reachable bool
						}) {
							theme := n.Untrack(c.Theme)
							curKey := snap.key
							action := devicePopoverAction().Label("设备详情").Children(func() {
								font := n.Font{Family: theme.Font, Size: 12, Weight: 400}
								inlineIconText(v.deviceGlyph(curKey), "设备详情", font, 14, 6, s.Palette.TextMuted)
								n.Spacer().Style(s.Grow(1))
								inlineSymbol(deviceDetailsArrow, "设备详情", font, 14, s.Palette.TextMuted)
							})
							action.OnClick(func() {
								open.Set(false)
								v.deviceSelected = curKey
								v.deviceList = false
								v.devices = true
								v.bump(v.signals().devicesRev)
								v.Sync()
							})
							if curKey != "local" {
								tip := "在独立窗口打开远程 SSH 终端"
								if !snap.reachable {
									tip = "设备可达后可打开 SSH 终端"
								}
								termAction := devicePopoverAction().Label("打开 SSH 终端").Tooltip(tip).Disabled(!snap.reachable).Children(func() {
									font := n.Font{Family: theme.Font, Size: 12, Weight: 400}
									inlineIconText(terminalIcon, "打开 SSH 终端", font, 14, 6, s.Palette.TextMuted)
									n.Spacer().Style(s.Grow(1))
									inlineSymbol(deviceDetailsArrow, "打开 SSH 终端", font, 14, s.Palette.TextMuted)
								})
								termAction.OnClick(func() {
									open.Set(false)
									v.openRemoteTerminal(curKey, v.currentRemoteWorkdir(curKey))
								})
							}
						})
					})
				})
			})
		}, n.Placement{Side: n.SideBottom, Align: s.End, Offset: 6})

		n.DynamicOn(func() [2]uint64 {
			return [2]uint64{sig.overlayRev.Get(), sig.devicesRev.Get()}
		}, func(_ [2]uint64) {
			v.workerUpgradeConfirmation(n.Untrack(c.Theme), key, v.deviceState(key))
		})
	})
}
func deviceHealthRow(t *n.Theme, label, value string) {
	font := n.Font{Family: t.Font, Size: 12, Weight: 400}
	n.Row().Style(s.Width(s.Fill), s.Height(28), s.Gap(8), s.Align(s.Center)).Children(func() {
		n.Text(label).Style(s.FontSize(12), s.FixedLineHeight(20), s.TextColor(s.Palette.TextMuted), s.Y(inlineCenterOffset(label, font)))
		n.Text(value).Style(s.Grow(1), s.MinWidth(0), s.FontSize(12), s.FixedLineHeight(20), s.TextAlign(s.End), s.FontFeatures("tnum"), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Ellipsis("…"), s.Y(inlineCenterOffset(value, font))).Label("设备" + label + "值")
	})
}

func (v *View) deviceLoadChart(t *n.Theme, label string, memory, fresh bool) {
	c := n.Current()
	h := v.Model.DeviceHealth
	now := c.Now()
	var samples []domain.DeviceLoad
	if h != nil {
		samples = h.Samples
		if !fresh {
			now = h.ObservedAt
		}
	}
	value := "—"
	if len(samples) > 0 && fresh {
		sample := samples[len(samples)-1]
		if now.Sub(sample.At) >= 0 && now.Sub(sample.At) < 8*time.Second {
			last := app.DeviceLoadPercent(sample, memory)
			if last != nil {
				value = fmt.Sprintf("%.0f%%", *last)
			}
		}
	}
	lines := app.DeviceLoadSegments(samples, now, memory)
	n.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
		n.Row().Style(s.Width(s.Fill), s.Align(s.Baseline)).Children(func() {
			n.Text(label).Style(s.FontSize(12), s.FixedLineHeight(24), s.TextColor(s.Palette.TextMuted))
			n.Spacer().Style(s.Grow(1))
			n.Text(value).Style(s.FontSize(16), s.FixedLineHeight(24), s.FontFeatures("tnum")).Label(label + " 当前负载")
		})
		n.Column().Style(s.Width(s.Fill), s.Height(54)).Label(label + " 负载折线图").Draw(func(p *n.Painter, r n.Rect) {
			theme := p.Theme()
			for _, fraction := range []float32{0, .5, 1} {
				y := r.Y + 2 + (r.H-4)*fraction
				p.Line(r.X, y, r.X+r.W, y, .5, theme.Border)
			}
			color := theme.TextMuted
			if !fresh {
				color = color.Alpha(.45)
			}
			for _, line := range lines {
				var path n.Path
				for i, point := range line {
					x, y := r.X+2+point.X*(r.W-4), r.Y+2+point.Y*(r.H-4)
					if i == 0 {
						path.MoveTo(x, y)
					} else {
						path.LineTo(x, y)
					}
				}
				if len(line) > 1 {
					p.StrokePath(&path, 1.25, color)
				}
			}
			if len(lines) > 0 {
				line := lines[len(lines)-1]
				end := line[len(line)-1]
				var dot n.Path
				dot.Circle(r.X+2+end.X*(r.W-4), r.Y+2+end.Y*(r.H-4), 1.75)
				p.FillPath(&dot, color)
			}
		})
	})
}
