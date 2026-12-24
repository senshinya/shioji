package ui

import (
	"encoding/json"
	"fmt"
	"hash/fnv"
	"math"
	"time"

	"github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
)

// Runtime marks use the same native cap/ideographic baseline as their labels.
var deviceSceneWorkerIcon = svg("M3 3l7 7-7 7M12 17h5")
var deviceSceneAgentIcon = svg("M7 4 2 10l5 6M13 4l5 6-5 6")

type deviceSceneRoute struct {
	Route                       app.DeviceRoute
	Status                      app.DevicePathStatus
	Name, Phase, Network, Relay string
	Gateway, FirstHop           string
	Active, SSHReachable        bool
}
type deviceSceneProjection struct {
	Connection                                                  app.DeviceConnection
	Routes                                                      []deviceSceneRoute
	Title, WorkerStatus, AgentStatus                            string
	WorkerReady, WorkerUnavailable, AgentReady, AgentBusy, Busy bool
}
type deviceSceneUI struct {
	open         map[string]bool
	openSigs     map[string]*n.Signal[bool]
	pending      bool
	epoch, error string
	request      uint64
}

func (u *deviceSceneUI) routeOpen(id string) *n.Signal[bool] {
	if u.open == nil {
		u.open = map[string]bool{}
	}
	if u.openSigs == nil {
		u.openSigs = map[string]*n.Signal[bool]{}
	}
	sig := u.openSigs[id]
	if sig == nil {
		sig = n.NewSignal(u.open[id]).OwnedWrite()
		u.openSigs[id] = sig
	} else if sig.Peek() != u.open[id] {
		sig.Set(u.open[id])
	}
	return sig
}

func deviceSceneTiming(s app.DevicePathStatus, connected bool, now time.Time) string {
	t := s.Timing
	if t == nil || t.ObservedAt.IsZero() || t.ObservedAt.After(now) || math.IsNaN(t.Milliseconds) || math.IsInf(t.Milliseconds, 0) || t.Milliseconds < 0 {
		return "—"
	}
	value := fmt.Sprintf("%.0f ms", t.Milliseconds)
	live := connected || s.Phase == app.PathWorkerUnavailable
	if !live || now.Sub(t.ObservedAt) > 15*time.Second || s.Phase == app.PathUnavailable {
		return "上次 " + value
	}
	return value
}
func (v *View) deviceSceneProjection(key string, state *app.DeviceState, now time.Time) deviceSceneProjection {
	p := deviceSceneProjection{Title: "配置 Agent", WorkerStatus: "可用", AgentStatus: "待配置", WorkerReady: state.Connected}
	for _, h := range state.Readiness.Harnesses {
		if !h.Configured {
			continue
		}
		if h.State == domain.RuntimeReady {
			p.AgentReady = true
		}
		if h.State == domain.RuntimeRefreshing {
			p.AgentBusy = true
		}
		if p.AgentStatus == "待配置" {
			p.AgentStatus = "不可用"
		}
	}
	if len(state.Readiness.Harnesses) == 0 && state.Readiness.HarnessID != "" {
		p.AgentReady = state.Readiness.State == domain.RuntimeReady
		p.AgentBusy = state.Readiness.State == domain.RuntimeRefreshing
		p.AgentStatus = "不可用"
	}
	if state.Connected && readinessCheckPending(state.Readiness) {
		p.AgentBusy = true
	}
	if p.AgentReady {
		p.Title, p.AgentStatus = "设备已就绪", "已配置"
	} else if p.AgentBusy {
		p.Title, p.AgentStatus = "正在确认 Agent", "检测中"
		p.Busy = true
	} else if p.AgentStatus == "不可用" {
		p.Title = "Agent 不可用"
	}
	phase := connectionPhase(state.Connected, state.ConnectionPhase, state.Paths)
	if service := state.WorkerService; key == "local" && state.Connected && service != nil && service.Phase == app.WorkerWaiting && service.LocalProgress() != "" {
		p.Title = service.LocalProgress()
	} else if key == "local" && state.Connected && phase == app.ConnectionIdle && service != nil && service.OperationID != "" && service.Phase == app.WorkerUpdateFailed {
		p.Title = "更新未完成，当前版本可用"
	} else if service != nil && service.Phase == app.WorkerUpdating && phase != app.ConnectionUnavailable && phase != app.ConnectionSyncFailed {
		p.WorkerReady = false
		p.WorkerStatus = "更新中"
		p.Title = "执行服务正在更新"
		if key == "local" && service.LocalProgress() != "" {
			p.Title = service.LocalProgress()
			if service.OperationPhase == "observing" || service.OperationPhase == "applied" {
				p.WorkerStatus = "恢复中"
			}
		}
		p.Busy = true
		if !state.Connected {
			p.AgentReady, p.AgentBusy = false, false
			p.AgentStatus = "状态未知"
		}
	} else if phase == app.ConnectionWorkerUnavailable {
		p.Title = connectionPhaseLabel(phase)
		p.WorkerReady, p.WorkerUnavailable, p.AgentReady, p.AgentBusy, p.Busy = false, true, false, false, false
		p.WorkerStatus, p.AgentStatus = "未运行", "不可用"
	} else if phase == app.ConnectionSyncing && state.Connected {
		p.Title = connectionPhaseLabel(phase)
		p.WorkerReady, p.AgentReady, p.AgentBusy, p.Busy = true, false, true, true
		p.WorkerStatus, p.AgentStatus = "可用", "检测中"
	} else if phase == app.ConnectionSwitching || phase == app.ConnectionSyncing || phase == app.ConnectionSyncFailed || !state.Connected {
		p.Title = connectionPhaseLabel(phase)
		staticOffline := !state.Connected && state.ConnectionPhase == app.ConnectionIdle && phase == app.ConnectionOpening && v.Controller == nil
		if staticOffline {
			p.Title = "连接已断开"
		}
		transient := !staticOffline && isTransientConnectionPhase(phase)
		p.WorkerReady, p.AgentReady = false, false
		p.AgentBusy, p.Busy = transient, transient
		if transient {
			p.WorkerStatus, p.AgentStatus = "连接中", "检测中"
		} else {
			p.WorkerStatus, p.AgentStatus = "状态未知", "状态未知"
		}
	}
	for _, connection := range v.Model.Connections {
		if connection.ID == key {
			p.Connection = connection.Normalized()
			break
		}
	}
	for _, route := range p.Connection.Routes {
		status := app.DevicePathStatus{ID: route.ID, Phase: app.PathConnecting}
		for _, known := range state.Paths {
			if known.ID == route.ID {
				status = known
				break
			}
		}
		item := deviceSceneRoute{Route: route, Status: status, Name: "直连 SSH", Phase: pathPhaseLabel(status.Phase)}
		item.Active = state.Connected && status.Phase == app.PathActive
		item.SSHReachable = !state.Connected && status.Phase == app.PathWorkerUnavailable
		if !state.Connected && (status.Phase == app.PathActive || status.Phase == app.PathReady) {
			item.Phase = "未连接"
		}
		if route.SSH.RelayID != "" {
			item.Gateway = route.SSH.RelayName
			item.FirstHop = "—"
			item.Name = "经 " + route.SSH.RelayName
			item.Network = "中转设备 → SSH"
			for _, gateway := range v.Model.Connections {
				if gateway.DeviceID == route.SSH.RelayID {
					item.Name = "经 " + gateway.Name
					first := "SSH"
					if gateway.ActiveSSH().TailnetPeer != "" {
						first = "Tailnet"
					}
					item.FirstHop = first
					item.Gateway = gateway.Name
					item.Network = first + " → " + gateway.Name + " → SSH"
				}
			}
		}
		if route.SSH.TailnetPeer != "" {
			item.Name = "Tailnet SSH"
			peer := v.tailnetPathPeer(route.SSH.TailnetPeer)
			item.Network = "路径未知"
			if m := peer.Measurement; m != nil && !m.ObservedAt.IsZero() && !m.ObservedAt.After(now) {
				switch m.Path {
				case "direct":
					item.Network = "直连"
				case "derp":
					item.Network = "DERP"
					item.Relay = "DERP"
					if m.RegionName != "" {
						item.Network += " · " + m.RegionName
					}
					if m.Region != "" {
						item.Network += " (" + m.Region + ")"
					}
				case "peer-relay":
					item.Network = "Peer Relay"
					item.Relay = "Relay"
				}
				if !state.TransportReachable() || !peer.Online || now.Sub(m.ObservedAt) > 30*time.Second {
					item.Network = "上次 · " + item.Network
				}
			}
		}
		p.Routes = append(p.Routes, item)
	}
	// Several routes of one kind need their actual endpoint to remain distinct.
	for i := range p.Routes {
		count := 0
		for _, other := range p.Routes {
			if other.Name == p.Routes[i].Name {
				count++
			}
		}
		if count > 1 {
			address := devicePathAddress(p.Routes[i].Route.SSH, p.Routes[i].Status.Endpoint)
			if p.Routes[i].Network != "" {
				address += " · " + p.Routes[i].Network
			}
			p.Routes[i].Network = address
		}
	}
	return p
}

// Every position is in the same 600-DIP-wide design coordinate system. Both
// drawing and native hit/text elements consume these coordinates.
type deviceSceneRouteGeometry struct{ Lane, Caption, Network, HitTop, HitHeight float32 }

func deviceSceneGeometry(count int) (float32, []deviceSceneRouteGeometry) {
	height := float32(210 + max(0, count-2)*64)
	if count == 0 {
		return height, nil
	}
	if count == 1 {
		return height, []deviceSceneRouteGeometry{{deviceScenePortY, 86, 124, 74, 64}}
	}
	if count == 2 {
		return height, []deviceSceneRouteGeometry{{66, 48, 85, 34, 64}, {144, 166, 185, 132, 68}}
	}
	out := make([]deviceSceneRouteGeometry, count)
	for i := range out {
		lane := deviceScenePortY + (height-210)/2 + (float32(i)-float32(count-1)/2)*64
		out[i] = deviceSceneRouteGeometry{lane, lane - 18, lane + 18, lane - 31, 62}
	}
	return height, out
}

func (v *View) deviceRecheckAction(key string, state *app.DeviceState, ui *deviceSceneUI) {
	if service := state.WorkerService; key == "local" && service != nil && service.Phase == app.WorkerUpdating && service.LocalProgress() != "" && state.ConnectionPhase != app.ConnectionSyncFailed && state.ConnectionPhase != app.ConnectionUnavailable {
		return
	}
	action, label := "重新检测", "重新检测设备"
	if !state.Connected {
		action, label = "重新连接", "重新连接设备"
	}
	if ui.pending {
		action = "正在检测…"
	}
	deviceTabAction(action).Label(label).Disabled(v.Controller == nil || ui.pending).OnClick(func() {
		v.refreshDeviceScene(key, state, ui)
	})
}

func (v *View) deviceSceneRevision(key string, detail uint64, now time.Time) uint64 {
	h := fnv.New64a()
	writeUint64(h, detail)
	writeStr(h, string(v.deviceDefaultIcon(key)))
	for _, route := range v.deviceSceneProjection(key, v.deviceState(key), now).Routes {
		writeStr(h, route.Network)
		writeStr(h, route.Relay)
	}
	return h.Sum64()
}

func (v *View) deviceStatusScene(t *n.Theme, key string, state *app.DeviceState, ui *deviceSceneUI) {
	c := n.Current()
	projection := v.deviceSceneProjection(key, state, c.Now())
	root := n.Column().Style(style.Width(style.Fill)).Label("设备状态区域")
	if ui.pending {
		projection.Title = "正在检测设备"
		projection.Busy = true
	}
	icon := v.Model.DeviceIconChoice(key)
	if icon == app.DeviceIconAuto {
		icon = v.deviceDefaultIcon(key)
	}
	root.Children(func() {
		n.Row().Style(style.Width(style.Fill), style.Height(configurationRowHeight), style.Gap(8), style.Align(style.Center)).Children(func() {
			font := n.Font{Family: t.Font, Size: 14, Weight: 500}
			color := style.Palette.TextMuted
			if projection.WorkerReady && projection.AgentReady && !projection.Busy {
				color = style.Palette.Success
			} else if projection.WorkerUnavailable && !projection.Busy {
				color = style.Palette.Warning
			}
			statusDot(projection.Title, font, color, projection.Busy)
			n.Text(projection.Title).Style(style.FontSize(14), style.FontWeight(500), style.FixedLineHeight(configurationTextLine), style.NoShrink(true)).ContentTransition(n.ContentTransition{Animation: motionAnimation(160 * time.Millisecond)})
			if key != "local" {
				if id := projection.Connection.DeviceID; id != "" {
					n.Text("设备 ID").Style(style.MarginStart(8), style.FontSize(configurationValueSize), style.TextColor(style.Palette.TextMuted), style.NoShrink(true))
					n.Text(id).Style(style.FontSize(configurationValueSize), style.TextColor(style.Palette.TextMuted), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…")).Selectable().TooltipTruncated()
				}
				n.Spacer().Style(style.Grow(1))
				v.deviceAddPath(t, projection.Connection)
			}
		})
		height, lanes := deviceSceneGeometry(len(projection.Routes))
		frame := n.Column().Key("diagram").Style(
			style.Width(style.Fill),
			style.MaxWidth(deviceSceneMaxWidth),
			style.AlignSelf(style.Center),
			style.AspectRatio(600/height),
			style.Margin(8, 0, 0, 0),
		).Label("设备连接图")
		local := key == "local"
		var reduced bool
		n.Effect(func() {
			reduced = c.Preferences().ReduceMotion
			frame.Repaint()
		})
		frame.Draw(func(p *n.Painter, box n.Rect) {
			v.drawDeviceScene(p, box, p.Theme(), icon, projection, height, lanes, local, reduced)
		})
		frame.Children(func() {
			leftPct := float32(56)
			if local {
				leftPct = 27
			}
			n.Column().Style(
				style.Position(style.Absolute),
				style.Left(style.Percent(leftPct)),
				style.Top(style.Percent(0)),
				style.Width(style.Percent(44)),
				style.Height(style.Percent(100)),
			).IgnoreInput(true).Role(n.RoleImage).Label("目标设备:" + string(icon)).Description("执行服务：" + projection.WorkerStatus + "；Agent：" + projection.AgentStatus)
			extra := (height - 210) / 2
			if !local {
				deviceSceneText("当前 Mac", 0, 154+extra, 100, height, 11, style.Palette.TextMuted, "", style.Center)
				for index, item := range projection.Routes {
					r, g := item, lanes[index]
					openSig := ui.routeOpen(r.Route.ID)
					currentPath := func() app.DevicePathStatus {
						v.signals().deviceTimingRev.Get()
						for _, path := range v.deviceState(key).Paths {
							if path.ID == r.Route.ID {
								return path
							}
						}
						return app.DevicePathStatus{ID: r.Route.ID, Phase: app.PathConnecting}
					}
					n.Watch(func() time.Time {
						if t := currentPath().Timing; t != nil {
							return t.ObservedAt
						}
						return time.Time{}
					}, func(at, _ time.Time) {
						until := at.Add(15 * time.Second).Sub(c.Now())
						if until > 0 && until <= 15*time.Second {
							n.OnCleanup(c.After(until+time.Millisecond, func() { v.bump(v.signals().deviceTimingRev) }))
						}
					})
					latency := func() string { return deviceSceneTiming(currentPath(), v.deviceState(key).Connected, c.Now()) }
					row := n.Column().Key("route:"+r.Route.ID).Style(
						style.Position(style.Absolute),
						style.Left(style.Percent(18)),
						style.Top(style.Percent(g.HitTop/height*100)),
						style.Width(style.Percent(38)),
						style.Height(style.Percent(g.HitHeight/height*100)),
					).Label("连接路径:" + r.Route.ID)
					row.Children(func() {
						button := control(6).Style(style.Width(style.Fill), style.Height(style.Fill)).Label("展开连接路径:" + r.Route.ID).Description(func() string { return r.Name + " · " + latency() + " · " + r.Phase }).Tooltip(devicePathAddress(r.Route.SSH, r.Status.Endpoint) + "\n" + r.Network + "\n" + r.Status.Error)
						button.ContextMenu(func(menu *n.Menu) { v.devicePathMenu(menu, projection.Connection, r.Route, state) })
						button.OnClick(func() {
							next := !openSig.Peek()
							ui.open[r.Route.ID] = next
							openSig.Set(next)
						})
					})
					if r.Gateway != "" && len(projection.Routes) == 1 {
						deviceSceneText(r.FirstHop, 88, g.Caption, 94, height, 12, style.Palette.TextMuted, "第一段连接", style.Center)
						deviceSceneText("SSH", 261, g.Caption, 77, height, 12, style.Palette.TextMuted, "第二段连接", style.Center)
						deviceSceneText(r.Gateway, 134, 154+extra, 176, height, 11, style.Palette.TextMuted, "中转设备:"+r.Route.ID, style.Center)
						n.DynamicOn(latency, func(value string) {
							deviceSceneText("端到端 "+value, 122, 174+extra, 200, height, 11, style.Palette.TextMuted, "路径延迟:"+r.Route.ID, style.Center)
						})
						continue
					}
					deviceSceneRouteCaption(r, g, height, openSig, latency)
					if r.Route.SSH.RelayID != "" {
						deviceSceneText("中转", 201, g.Lane, 42, height, 10, style.Palette.TextMuted, "中转设备:"+r.Route.ID, style.Center)
					}
					if r.Relay != "" {
						deviceSceneText(r.Relay, 201, g.Lane, 42, height, 10, style.Palette.TextMuted, "中继节点:"+r.Route.ID, style.Center)
					}
					if r.Network != "" {
						deviceSceneText(r.Network, 110, g.Network, 222, height, 11, style.Palette.TextMuted, "网络路径:"+r.Route.ID, style.Center)
					}
					if r.Route.SSH.TailnetPeer != "" {
						n.Watch(func() time.Time {
							v.signals().tailnetRev.Get()
							if m := v.tailnetPathPeer(r.Route.SSH.TailnetPeer).Measurement; m != nil {
								return m.ObservedAt
							}
							return time.Time{}
						}, func(at, _ time.Time) {
							until := at.Add(30 * time.Second).Sub(c.Now())
							if until > 0 && until <= 30*time.Second {
								n.OnCleanup(c.After(until+time.Millisecond, func() { v.bump(v.signals().tailnetRev) }))
							}
						})
					}
				}
			}
			v.deviceSceneScreen(t, icon, projection, height, extra, local)
		})
		for _, item := range projection.Routes {
			r := item
			openSig := ui.routeOpen(r.Route.ID)
			details := n.Column().Key("details:"+r.Route.ID).Style(style.Width(style.Fill), style.MaxWidth(deviceSceneDetailsWidth), style.AlignSelf(style.Center), style.Overflow(style.Clip))
			animatedContentHeight(details, openSig.Get, 200*time.Millisecond, func() {
				n.Column().Style(style.Width(style.Fill), style.Padding(12, 0, 0, 0)).Children(func() {
					v.deviceScenePathDetails(t, projection.Connection, r.Route, r.Status, state, func() {
						ui.open[r.Route.ID] = false
						openSig.Set(false)
					})
				})
			})
		}
		if !state.Connected {
			for _, r := range projection.Routes {
				if r.Gateway != "" && r.Status.Error != "" {
					deviceMeta("中转访问", app.RelayMessage(r.Status.Error))
					break
				}
			}
		}
		if ui.error != "" {
			n.Column().Key("scene-error").Style(style.Width(style.Fill), style.Padding(8, 0, 0, 0)).Children(func() {
				configurationInlineError("", ui.error, "", nil)
			})
		}
	})
}

func (v *View) refreshDeviceScene(key string, state *app.DeviceState, ui *deviceSceneUI) {
	if !state.Connected {
		v.do(app.Job{ConnectionID: key, Method: "$reconnect"})
		return
	}
	ui.request++
	request, epoch := ui.request, state.ConnectionEpoch
	ui.pending = true
	ui.error = ""
	v.bump(v.signals().devicesRev)
	if !v.do(app.Job{ConnectionID: key, Method: "readiness", Apply: func(m *app.Model, body json.RawMessage, err error) {
		defer func() {
			v.bump(v.signals().devicesRev)
			v.Sync()
		}()
		current := m.DeviceStates[key]
		if current == nil || current.ConnectionEpoch != epoch || ui.request != request {
			return
		}
		ui.pending = false
		if err != nil {
			ui.error = "无法重新检测：" + err.Error()
			return
		}
		var ready domain.Readiness
		if json.Unmarshal(body, &ready) != nil {
			ui.error = "设备返回的运行状态无效"
			return
		}
		// Device-only readiness has no requested live session profiles. Keep the
		// latest owning-device profiles; the controller refreshes those separately.
		ready.Sessions = m.Readiness.Sessions
		m.Readiness = ready
	}}) {
		ui.pending = false
		ui.error = "设备操作繁忙，请重试"
		v.bump(v.signals().devicesRev)
	}
}

func deviceSceneText(text string, x, y, width, height, size float32, color style.Color, label string, align style.Alignment) {
	c := n.Current()
	box := n.Column().Style(
		style.Position(style.Absolute),
		style.Left(style.Percent(x/600*100)),
		style.Top(style.Percent(y/height*100)),
		style.Width(style.Percent(width/600*100)),
		style.Height(20),
		style.Margin(-10, 0, 0, 0),
	).IgnoreInput(true).Role(n.RoleNone)
	if label != "" {
		box.Label(label)
	}
	box.Children(func() {
		n.Text(text).Style(
			style.Width(style.Fill),
			style.FontSize(size),
			style.FixedLineHeight(20),
			style.TextAlign(align),
			style.TextColor(color),
			style.SingleLine(true),
			style.Y(func() float32 {
				return inlineCenterOffset(text, n.Font{Family: c.Theme().Font, Size: size, Weight: 400})
			}),
		)
	})
}

func deviceSceneRouteCaption(r deviceSceneRoute, g deviceSceneRouteGeometry, height float32, opened *n.Signal[bool], latency func() string) {
	c := n.Current()
	t := n.Untrack(c.Theme)
	font := n.Font{Family: t.Font, Size: 12, Weight: 400}
	color := style.Palette.TextMuted
	phaseColor := color
	if r.Active {
		color = style.Palette.Text
		phaseColor = style.Palette.Text
	} else if r.SSHReachable {
		color = style.Palette.Text
		phaseColor = style.Palette.Warning
	}
	n.Row().Style(
		style.Position(style.Absolute),
		style.Left(style.Percent(18)),
		style.Top(style.Percent(g.Caption/height*100)),
		style.Width(style.Percent(38)),
		style.Height(20),
		style.Gap(4),
		style.Justify(style.Center),
		style.Align(style.Baseline),
		style.Margin(-10, 0, 0, 0),
		style.Y(inlineCenterOffset(r.Name, font)),
	).IgnoreInput(true).Children(func() {
		n.Text(r.Name).Style(style.FontSize(12), style.FixedLineHeight(20), style.SingleLine(true), style.Shrink(1), style.MinWidth(0), style.TextColor(color)).Label("路径名称:" + r.Route.ID)
		n.Text(latency).Style(style.FontSize(12), style.FixedLineHeight(20), style.FontFeatures("tnum"), style.TextColor(color)).Label("路径延迟:" + r.Route.ID).ContentTransition(n.ContentTransition{Numeric: true, Animation: motionAnimation(160 * time.Millisecond)})
		n.Text(r.Phase).Style(style.FontSize(11), style.FixedLineHeight(20), style.TextColor(phaseColor)).Label("路径状态:" + r.Route.ID)
		inlineSymbolRotated(chevron, r.Name, font, 10, style.Palette.TextMuted, nonMotionAnimation(180*time.Millisecond), func() float32 {
			if opened.Get() {
				return 0
			}
			return -90
		})
	})
}

// The native screen content shares one font baseline with inlineSymbol. The
// artwork contains no text or check marks that could drift when it scales.
func (v *View) deviceSceneScreen(t *n.Theme, icon app.DeviceIcon, p deviceSceneProjection, height, extra float32, local bool) {
	c := n.Current()
	size := c.Size()
	shift := float32(0)
	if local {
		shift = -166
	}
	type field struct{ x, y, w float32 }
	worker, agent := field{409, 97, 139}, field{409, 124, 139}
	workerName, agentName := "shioji-worker", "Agent"
	mobile := false
	switch icon {
	case app.DeviceIconMonitor:
		worker.y, agent.y = 84, 111
	case app.DeviceIconServer:
		worker, agent = field{434, 28, 78}, field{434, 51, 78}
		workerName = "Worker"
	case app.DeviceIconPhone:
		worker, agent = field{446, 80, 56}, field{446, 119, 56}
		workerName = "Worker"
		mobile = true
	case app.DeviceIconTablet:
		worker, agent = field{405, 80, 134}, field{405, 119, 134}
		workerName = "Worker"
		mobile = true
	}
	if icon == app.DeviceIconLaptop || icon == app.DeviceIconMonitor {
		deviceSceneText("运行环境", 435+shift, iconHeaderY(icon)+extra, 110, height, 11, style.Palette.TextMuted, "", style.Start)
	}
	if mobile {
		label := "已连接"
		if p.WorkerUnavailable {
			label = "仅 SSH"
		} else if !p.WorkerReady {
			label = "状态未知"
		}
		if p.Busy {
			label = "正在确认"
		}
		y := float32(44)
		if icon == app.DeviceIconTablet {
			y = 51
		}
		deviceSceneText(label, 427+shift, y+extra, 78, height, 11, style.Palette.TextMuted, "", style.Center)
	}
	n.DynamicOn(func() bool {
		return icon == app.DeviceIconPhone && size.Get().Width < 700
	}, func(compact bool) {
		build := func(key string, f field, name, state string, ready, busy bool) {
			deviceSceneScreenRow(t, key, name, state, ready, busy, compact).Style(
				style.Position(style.Absolute),
				style.Left(style.Percent((f.x+shift)/600*100)),
				style.Top(style.Percent((f.y+extra)/height*100)),
				style.Width(style.Percent(f.w/600*100)),
				style.Margin(-10, 0, 0, 0),
			)
			if mobile {
				deviceSceneText(state, f.x+shift, f.y+18+extra, f.w, height, 10, style.Palette.TextMuted, "屏幕"+key+"状态", style.Start)
			}
		}
		build("Worker", worker, workerName, p.WorkerStatus, p.WorkerReady, p.Busy && !p.WorkerReady)
		build("Agent", agent, agentName, p.AgentStatus, p.AgentReady, p.AgentBusy)
	})
}
func deviceSceneScreenRow(t *n.Theme, key, name, state string, ready, busy bool, compact ...bool) n.Element {
	size, gap := float32(12), float32(4)
	if len(compact) > 0 && compact[0] {
		size, gap = 10, 2
	}
	font := n.Font{Family: t.Font, Size: size, Weight: 400}
	mark := deviceSceneAgentIcon
	if key == "Worker" {
		mark = deviceSceneWorkerIcon
	}
	return n.Row().Style(style.Height(20), style.Gap(gap), style.Align(style.Baseline), style.Y(inlineCenterOffset(name, font))).Children(func() {
		// Keep the text and readiness edge stable. The leading mark has its own
		// native slot, independent of illustration scale and label width.
		inlineSymbol(mark, name, font, size, style.Palette.TextMuted).Style(style.Position(style.Absolute), style.Right(style.Percent(100)), style.MarginEnd(gap)).Label("屏幕" + key + "图标")
		n.Text(name).Style(style.FontSize(size), style.FixedLineHeight(20), style.SingleLine(true), style.MinWidth(0), style.Grow(1)).TooltipTruncated().Label("屏幕" + key + "名称")
		if ready {
			inlineSymbol(check, name, font, size, style.Palette.TextMuted).Label("屏幕" + key + "就绪")
		} else if busy {
			serviceSpinner(name, font, style.Palette.TextMuted)
		} else if state == "未运行" {
			statusDotSize(name, font, style.Palette.Warning, 5, false).Tooltip(state).Label("屏幕" + key + "未运行")
		} else {
			n.Text("—").Style(style.FontSize(size), style.FixedLineHeight(20), style.TextColor(style.Palette.TextMuted)).Tooltip(state)
		}
	})
}

func iconHeaderY(icon app.DeviceIcon) float32 {
	if icon == app.DeviceIconMonitor {
		return 50
	}
	return 63
}

func deviceSceneInputX(icon app.DeviceIcon) float32 {
	switch icon {
	case app.DeviceIconPhone:
		return 418
	case app.DeviceIconTablet:
		return 367
	default:
		return 347
	}
}

func (v *View) drawDeviceScene(p *n.Painter, box n.Rect, t *n.Theme, icon app.DeviceIcon, state deviceSceneProjection, height float32, lanes []deviceSceneRouteGeometry, local bool, reduced bool) {
	scale := box.W / 600
	extra := (height - 210) / 2
	art := n.Rect{X: box.X, Y: box.Y + extra*scale, W: box.W, H: 210 * scale}
	theme := 0
	if t.Dark {
		theme = 1
	}
	if local {
		art.X -= 166 * scale
		p.Image(deviceSceneTarget(t, icon, false), art, n.Contain)
		return
	}
	p.Image(deviceSceneArtwork[theme]["controller"], art, n.Contain)
	now := p.Now()
	// Paint the selected/reachable route last, so shared trunks retain its full stroke.
	for _, foreground := range []bool{false, true} {
		for i, r := range state.Routes {
			if (r.Active || r.SSHReachable) != foreground {
				continue
			}
			centre, lane := deviceScenePortY+(height-210)/2, lanes[i].Lane
			x := func(value float32) float32 { return box.X + value*scale }
			y := func(value float32) float32 { return box.Y + value*scale }
			var path n.Path
			path.MoveTo(x(80), y(centre)).LineTo(x(98), y(centre))
			if lane < centre {
				path.QuadTo(x(110), y(centre), x(110), y(centre-12)).LineTo(x(110), y(lane+12)).QuadTo(x(110), y(lane), x(122), y(lane))
			} else if lane > centre {
				path.QuadTo(x(110), y(centre), x(110), y(centre+12)).LineTo(x(110), y(lane-12)).QuadTo(x(110), y(lane), x(122), y(lane))
			} else {
				path.LineTo(x(122), y(lane))
			}
			path.LineTo(x(320), y(lane))
			if lane < centre {
				path.QuadTo(x(332), y(lane), x(332), y(lane+12)).LineTo(x(332), y(centre-12)).QuadTo(x(332), y(centre), x(344), y(centre))
			} else if lane > centre {
				path.QuadTo(x(332), y(lane), x(332), y(lane-12)).LineTo(x(332), y(centre+12)).QuadTo(x(332), y(centre), x(344), y(centre))
			} else {
				path.LineTo(x(344), y(centre))
			}
			path.LineTo(x(deviceSceneInputX(icon)), y(centre))
			color, width := t.Border, float32(1)
			if r.Active {
				color, width = t.TextMuted, 1.4
			} else if r.SSHReachable {
				color, width = t.Warning, 1.4
			}
			if r.Status.Phase == app.PathUnavailable {
				path.Dash(0, 3*scale, 5*scale)
			}
			p.StrokePath(&path, width*scale, color)
			if !reduced && r.Active {
				// A restrained trailing packet travels Mac → device. It marks
				// the selected route, rather than inventing measured traffic.
				period := float32(360) * scale
				travel := float32(math.Mod(float64(now.UnixMilli())/1000, 3.2)/3.2) * period
				for _, signal := range []struct {
					offset, length float32
					color          style.Color
				}{
					{0, 24, t.TextMuted.Alpha(.22)},
					{12, 12, t.TextMuted.Mix(t.Text, .3).Alpha(.48)},
					{20, 4, t.Text.Alpha(.72)},
				} {
					length := signal.length * scale
					path.Dash(-travel-signal.offset*scale, length, period-length)
					p.StrokePath(&path, 1.9*scale, signal.color)
				}
				p.AnimationFrameRate(30)
			}
			if r.Gateway != "" && len(state.Routes) == 1 {
				// The laptop artwork uses the common 600×210 scene, centred at (466,106).
				const factor = float32(.27)
				p.Image(deviceSceneTarget(t, app.DeviceIconLaptop, false), n.Rect{X: x(222 - 466*factor), Y: y(lane - 106*factor), W: 600 * factor * scale, H: 210 * factor * scale}, n.Contain)
			} else if r.Relay != "" || r.Route.SSH.RelayID != "" {
				rect := n.Rect{X: x(201), Y: y(lane) - 10*scale, W: 42 * scale, H: 20 * scale}
				p.Fill(rect, t.Background, 4*scale)
				p.Border(rect, t.Border, .8*scale, 4*scale)
				// Text is a native child at this same lane, below.
			}
		}
	}
	// Hardware masks the incoming wire, including the filled input-port center.
	hasRoutes := len(state.Routes) > 0
	p.Image(deviceSceneTarget(t, icon, hasRoutes), art, n.Contain)
	if hasRoutes {
		r := n.Rect{X: box.X + 77*scale, Y: box.Y + (deviceScenePortY+(height-210)/2-3)*scale, W: 6 * scale, H: 6 * scale}
		p.Fill(r, t.Background, 3*scale)
		p.Border(r, t.TextMuted, scale, 3*scale)
	}
}
