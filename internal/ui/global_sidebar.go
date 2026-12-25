package ui

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/portforward"
	"shioji/internal/tailnet"
)

// The outline dock symbols share 2…18 ink extents in a 20-unit viewBox
// and the common 1.5 stroke.
var quickDeviceIcon = svg("M2 2h16v12H2zM6 18h8M10 14v4")
var quickForwardIcon = svg("M2 6h16m-4-4 4 4-4 4M18 14H2m4-4-4 4 4 4")
var quickExternalIcon = svg("M5 15 14 6M7 6h7v7")
var quickPlus = svg("M10 5v10M5 10h10")
var quickRefresh = svg("M14.2 7.25a5.2 5.2 0 1 0 1 4M14.2 4.25v3h-3")

const (
	quickFooterHeight       float32 = 34
	quickHeadingControlSize float32 = toolbarActionSize
	quickHeadingInset       float32 = 2
	quickHeadingHeight              = quickHeadingControlSize + 2*quickHeadingInset
	quickPanelBorderWidth   float32 = 1
	quickPanelHeaderHeight          = quickPanelBorderWidth + quickHeadingHeight
)

type quickDeviceItem struct {
	key          string
	name         string
	method       string
	latency      string
	availability quickRowAvailability
	reachable    bool
}

type quickSidebar struct {
	selected, last, focus      string
	reset, menuOpen, menuEvent bool
	selectedSig                *n.Signal[string]
	quotaPickerSig             *n.Signal[bool]
	devices                    *n.ListElement[quickDeviceItem, string]
	peers                      *n.ListElement[tailnet.Peer, string]
	ports                      *n.ListElement[portforward.Mapping, string]
	quotaPickerOpen            bool
	quotaHeight                float32
	quotaTabs                  *n.ScrollState
	quotaScroll                *n.ScrollState
	quotaPickerList            *n.ScrollState
	quotaLastTab               string
	quotaTimer                 *time.Timer
	quotaTimerAt               time.Time
}

func (v *View) quickUI() *quickSidebar {
	if v.globalSidebar == nil {
		v.globalSidebar = &quickSidebar{
			last:            "devices",
			selectedSig:     n.NewSignal(""),
			quotaPickerSig:  n.NewSignal(false),
			quotaTabs:       n.NewScrollState(),
			quotaScroll:     n.NewScrollState(),
			quotaPickerList: n.NewScrollState(),
		}
	}
	s := v.globalSidebar
	if s.selectedSig == nil {
		s.selectedSig = n.NewSignal(s.selected)
	}
	if s.quotaPickerSig == nil {
		s.quotaPickerSig = n.NewSignal(s.quotaPickerOpen)
	}
	if s.quotaTabs == nil {
		s.quotaTabs = n.NewScrollState()
	}
	if s.quotaScroll == nil {
		s.quotaScroll = n.NewScrollState()
	}
	if s.quotaPickerList == nil {
		s.quotaPickerList = n.NewScrollState()
	}
	return s
}

func (v *View) syncQuickSidebarSignals() {
	if v.globalSidebar == nil {
		return
	}
	s := v.quickUI()
	if s.selectedSig.Peek() != s.selected {
		s.selectedSig.Set(s.selected)
	}
	if s.quotaPickerSig.Peek() != s.quotaPickerOpen {
		s.quotaPickerSig.Set(s.quotaPickerOpen)
	}
}

func (v *View) selectQuick(kind string) {
	s := v.quickUI()
	if s.selected == kind {
		s.selected = ""
		if kind == "quota" {
			s.quotaPickerOpen = false
			v.stopQuotaTimers()
		}
		s.selectedSig.Set("")
		s.quotaPickerSig.Set(false)
		v.Sync()
		return
	}
	if s.selected == "quota" && kind != "quota" {
		s.quotaPickerOpen = false
		v.stopQuotaTimers()
	}
	s.reset = s.selected == ""
	s.selected, s.last = kind, kind
	s.selectedSig.Set(kind)
	s.quotaPickerSig.Set(s.quotaPickerOpen)
	v.Sync()
}

func quickIndex(kind string) int {
	switch kind {
	case "tailnet":
		return 1
	case "ports":
		return 2
	case "quota":
		return 3
	}
	return 0
}

func (v *View) quickFooter(_ *n.Theme) {
	c := n.Current()
	sig := v.signals()
	s := v.quickUI()
	const targetSize = 28

	n.Row().Key("global-footer").
		Style(
			style.Height(quickFooterHeight),
			style.NoShrink(true),
			style.Width(style.Fill),
			style.Padding(2, sidebarTrailingInset, 2, sidebarLeadingInset),
			style.Gap(4),
			style.Align(style.Center),
			style.BorderColor(style.Palette.Border),
			style.BorderWidth(1, 0, 0, 0),
		).
		Label("全局快捷栏").
		Children(func() {
			items := []struct {
				kind, label string
				icon        *n.SVG
			}{
				{"devices", "设备", quickDeviceIcon},
				{"tailnet", "Tailnet", tailscaleMark},
				{"ports", "端口转发", quickForwardIcon},
				{"quota", "额度", quickQuotaIcon},
			}
			for _, it := range items {
				item := it
				isSelected := func() bool { return s.selectedSig.Get() == item.kind }
				hovered := n.NewSignal(false)

				button := control().Key("quick-btn:"+item.kind).
					Style(
						style.Width(targetSize),
						style.Height(targetSize),
						style.Background(func() style.Color {
							if isSelected() {
								return style.Palette.SurfacePressed
							}
							return style.Transparent
						}),
						style.TextColor(func() style.Color {
							if isSelected() {
								return style.Palette.Text
							}
							return style.Palette.TextMuted
						}),
					).
					Label(item.label).
					Selected(isSelected).
					OnHover(func(in bool) { hovered.Set(in) }).
					OnClick(func() {
						v.selectQuick(item.kind)
					})

				n.Watch(s.selectedSig.Get, func(sel, _ string) {
					if sel == "" && s.focus == item.kind && button.Valid() {
						button.Focus()
						s.focus = ""
					}
				})

				button.Children(func() {
					n.Icon(item.icon).Style(style.Width(16), style.Height(16)).Label(item.label + "图标").Role(n.RoleNone)
					if item.kind == "quota" {
						n.Show(func() bool {
							sig.quotaRev.Get()
							return !isSelected() && v.persistenceModel().OverallQuotaSeverity() != app.QuotaSeverityNone
						}, func() {
							n.Box().Key("quota-alert-dot").Style(
								style.Position(style.Absolute),
								style.Top(4),
								style.Right(4),
								style.Width(5),
								style.Height(5),
								style.Radius(3),
								style.Background(func() style.Color {
									sig.quotaRev.Get()
									return quotaSeverityColor(c.Theme(), v.persistenceModel().OverallQuotaSeverity())
								}),
							).PassThrough(true).Role(n.RoleNone)
						})
					}
				})

				n.Show(func() bool {
					return !isSelected() && (hovered.Get() || button.FocusVisible())
				}, func() {
					n.AttachTo(button, n.Placement{Side: n.SideTop, Align: style.Start, Offset: 8}, func(panel n.Element) {
						panel.Key("hint:" + item.kind).Style(
							liftFadeStyle(180*time.Millisecond, 120*time.Millisecond, 4, 4),
						).PassThrough(true).Role(n.RoleTooltip).Children(func() {
							n.Text(item.label).Style(
								style.FontSize(12),
								style.FixedLineHeight(18),
								style.Padding(4, 8),
								style.Radius(5),
								style.Background(colorRaised),
								style.BorderWidth(1),
								style.BorderColor(style.Palette.Border),
							)
						})
					})
				})
			}

			n.Spacer().Style(style.Grow(1))
			iconButton(settingsIcon, "设置").OnClick(func() {
				if v.OpenSettings != nil {
					v.OpenSettings()
				}
			})
		})
}

func (v *View) quickPanelHeight(kind string) float32 {
	switch kind {
	case "devices":
		return quickPanelHeaderHeight + 44*float32(1+len(v.Model.Connections))
	case "tailnet":
		if v.Model.Tailnet.State != "Running" {
			return quickPanelHeaderHeight + 56
		}
		return quickPanelHeaderHeight + 72 + max(32, 44*float32(len(v.Model.Tailnet.Peers)))
	case "ports":
		return quickPanelHeaderHeight + max(32, 44*float32(len(v.persistenceModel().PortForwards)))
	case "quota":
		if height := v.quickUI().quotaHeight; height > 0 {
			return height
		}
		return 128
	}
	return 0
}

func (v *View) quickPanel(t *n.Theme, color style.Color, available func() float32) {
	c := n.Current()
	sig := v.signals()
	s := v.quickUI()

	n.Effect(func() {
		sig.quotaRev.Get()
		s.selectedSig.Get()
		v.syncQuotaScheduler()
	})

	animation := motionAnimation(260 * time.Millisecond)
	targetHeightFn := func() float32 {
		s.selectedSig.Get()
		s.quotaPickerSig.Get()
		sig.devicesRev.Get()
		sig.tailnetRev.Get()
		sig.quotaRev.Get()
		maxCap := float32(360)
		if s.last == "quota" && !s.quotaPickerOpen {
			maxCap = quickQuotaMaxHeight
		}
		return min(v.quickPanelHeight(s.last), min(maxCap, max(0, available()-quickFooterHeight-40)))
	}
	heightAnim := n.AnimateTo(targetHeightFn, animation)
	indexAnim := n.AnimateTo(func() float32 {
		s.selectedSig.Get()
		return float32(quickIndex(s.last))
	}, animation)

	revealAnimOpt := animation
	if n.Untrack(c.Preferences).ReduceMotion {
		revealAnimOpt = nonMotionAnimation(100 * time.Millisecond)
	}
	revealAnim := n.AnimateTo(func() float32 {
		if s.selectedSig.Get() != "" {
			return 1
		}
		return 0
	}, revealAnimOpt)

	n.Watch(s.selectedSig.Get, func(sel, was string) {
		if sel != "" && (was == "" || s.reset || c.Preferences().ReduceMotion) {
			heightAnim.Jump(n.Untrack(targetHeightFn))
			indexAnim.Jump(float32(quickIndex(s.last)))
			s.reset = false
		}
	})

	host := n.Column().Key("global-quick-panel").
		Style(
			style.Position(style.Absolute),
			style.Left(0),
			style.Right(0),
			style.Bottom(quickFooterHeight),
			style.Height(func() style.Length { return style.Px(heightAnim.Get()) }),
			style.Overflow(style.Clip),
		).
		Label("全局快捷面板").
		IgnoreInput(func() bool { return s.selectedSig.Get() == "" }).
		AccessHidden(func() bool { return s.selectedSig.Get() == "" })

	hostSize := host.Size()
	host.Children(func() {
		n.Show(func() bool { return revealAnim.Get() > 0 }, func() {
			sheet := n.Column().Style(
				style.Width(style.Fill),
				style.Height(style.Fill),
				style.Background(color),
				overlayHitArea,
				style.BorderColor(style.Palette.Border),
				style.BorderWidth(quickPanelBorderWidth, 0, 0, 0),
				n.LiveOpacity(func() float32 {
					if c.Preferences().ReduceMotion {
						return revealAnim.Get()
					}
					return 1
				}),
				n.LivePose(func() style.Transform {
					if c.Preferences().ReduceMotion {
						return style.Transform{}
					}
					return style.Transform{Y: heightAnim.Get() * (1 - revealAnim.Get())}
				}),
			)
			sheet.Children(func() {
				kinds := []string{"devices", "tailnet", "ports", "quota"}
				for i, k := range kinds {
					idx := float32(i)
					kind := k
					pane := n.Column().Key(kind).
						Style(
							style.Position(style.Absolute),
							style.Left(func() style.Length {
								w := hostSize.Get().Width
								return style.Offset((idx - indexAnim.Get()) * w)
							}),
							style.Top(0),
							style.Bottom(0),
							style.Width(func() style.Length { return style.Px(hostSize.Get().Width) }),
							style.MinHeight(0),
							style.Overflow(style.Clip),
						).
						IgnoreInput(func() bool { return s.selectedSig.Get() != kind }).
						AccessHidden(func() bool { return s.selectedSig.Get() != kind })

					pane.Children(func() {
						v.quickHeading(t, kind)
						switch kind {
						case "devices":
							v.quickDevices(t)
						case "tailnet":
							v.quickTailnet(t)
						case "ports":
							n.Dynamic(func() {
								sig.devicesRev.Get()
								v.quickPorts(c.Theme())
							})
						case "quota":
							n.Dynamic(func() {
								sig.quotaRev.Get()
								s.quotaPickerSig.Get()
								v.quickQuota(c.Theme())
							})
						}
					})
				}
			})
		})
	})
}

func (v *View) quickHeading(t *n.Theme, kind string) {
	c := n.Current()
	sig := v.signals()
	s := v.quickUI()

	title := "设备"
	if kind == "tailnet" {
		title = "Tailnet"
	}
	if kind == "ports" {
		title = "端口转发"
	}
	if kind == "quota" {
		title = "额度"
	}

	n.Row().Style(style.Height(quickHeadingHeight), style.NoShrink(true), style.Width(style.Fill), style.Padding(quickHeadingInset, sidebarTrailingInset, quickHeadingInset, 12), style.Gap(2), style.Align(style.Baseline)).Children(func() {
		font := n.Font{Family: n.Untrack(c.Theme).Font, Size: 13, Weight: 500}
		n.Text(title).Style(style.FontSize(13), style.FontWeight(500), style.FixedLineHeight(quickHeadingControlSize)).Label(title + " 概览标题")
		if kind == "devices" || kind == "tailnet" {
			label := "打开设备页"
			if kind == "tailnet" {
				label = "打开 Tailnet 配置"
			}
			quickHeadingAction(t, quickExternalIcon, label, title, font).OnClick(func() {
				v.closeSchedulePage()
				s.selected = ""
				s.selectedSig.Set("")
				v.openDeviceList()
				if kind == "tailnet" {
					v.deviceSelected = "tailnet"
					v.deviceList = false
				}
				v.Sync()
			})
		}
		n.Spacer().Style(style.Grow(1))
		if kind == "ports" {
			quickHeadingAction(t, quickPlus, "创建端口转发", title, font).OnClick(func() {
				v.beginPortForward()
				v.Sync()
			})
		}
		if kind == "quota" {
			n.Show(func() bool { return !s.quotaPickerSig.Get() }, func() {
				n.Dynamic(func() {
					sig.quotaRev.Get()
					if loading, latest := v.quickQuotaHeadingStatusInfo(); loading {
						n.Text("刷新中…").Style(style.FontSize(11), style.FixedLineHeight(quickHeadingControlSize), style.TextColor(style.Palette.TextMuted), style.Padding(0, 4), style.NoShrink(true))
					} else if !latest.IsZero() {
						statusFont := n.Font{Family: c.Theme().Font, Size: 11, Weight: 400, Features: "tnum"}
						liveClockText(statusFont, quickHeadingControlSize, style.Palette.TextMuted, true, "前", func(now time.Time) (string, time.Duration) {
							d := max(time.Duration(0), now.Sub(latest))
							return formatRelativeAgo(d), nextRelativeAgoBoundary(d)
						}).Style(style.Padding(0, 4))
					}
				})
			})
			pickLabel := func() string {
				if s.quotaPickerSig.Get() {
					return "完成选择"
				}
				return "管理展示的 Profile"
			}
			pickBtn := quickHeadingAction(t, quickQuotaPickIcon, "管理展示的 Profile", title, font).
				Label(pickLabel).
				Tooltip(pickLabel).
				Style(
					style.Radius(6),
					style.Background(func() style.Color {
						if s.quotaPickerSig.Get() {
							return style.Palette.SurfacePressed
						}
						return style.Transparent
					}),
				)
			pickBtn.OnClick(func() {
				s.quotaPickerOpen = !s.quotaPickerOpen
				s.quotaPickerSig.Set(s.quotaPickerOpen)
				v.Sync()
			})
			quickHeadingAction(t, quickRefresh, "刷新额度", title, font).
				Disabled(func() bool {
					sig.quotaRev.Get()
					return len(v.quotaRefreshableTargets()) == 0
				}).
				OnClick(func() {
					v.refreshAllQuotas(true, c.Now())
					v.Sync()
				})
		}
		quickHeadingAction(t, disclosureDown, "收起"+title+"面板", title, font).OnClick(func() {
			s.selected = ""
			s.focus = kind
			if kind == "quota" {
				s.quotaPickerOpen = false
				s.quotaPickerSig.Set(false)
				v.stopQuotaTimers()
			}
			s.selectedSig.Set("")
			v.Sync()
		})
	})
}

func quickHeadingAction(_ *n.Theme, icon *n.SVG, label, title string, font n.Font) n.Element {
	// Keep the compact paths on the title's baseline within a full hit target.
	return control().Style(style.Width(quickHeadingControlSize), style.Height(quickHeadingControlSize)).Label(label).Tooltip(label).Children(func() {
		inlineSymbol(icon, title, font, toolbarIconSize, style.Palette.TextMuted).Style(style.FixedLineHeight(quickHeadingControlSize))
	})
}

type quickRowAvailability uint8

const (
	quickRowOffline quickRowAvailability = iota
	quickRowOnline
	quickRowWorkerUnavailable
)

func quickRow(t *n.Theme, label, name, secondary, value string, online bool) {
	status := quickRowOffline
	if online {
		status = quickRowOnline
	}
	quickRowWithAction(t, label, name, secondary, value, status, nil)
}

func quickRowWithAction(_ *n.Theme, label, name, secondary, value string, availability quickRowAvailability, trailing func()) {
	c := n.Current()
	font := n.Font{Family: c.Theme().Font, Size: 12, Weight: 400}
	color := style.Palette.TextMuted
	state := "离线"
	switch availability {
	case quickRowOnline:
		color = style.Palette.Success
		state = "在线"
	case quickRowWorkerUnavailable:
		color = style.Palette.Warning
		state = "仅 SSH"
	}
	endInset := float32(12)
	if trailing != nil {
		endInset = sidebarTrailingInset
	}
	n.Row().Style(style.Height(44), style.Width(style.Fill), style.Padding(4, endInset, 4, 12), style.Gap(6), style.Align(style.Start)).Label(label + "，" + state).Tooltip(state).Children(func() {
		n.Column().Style(style.MinWidth(0), style.Grow(1)).Children(func() {
			n.Row().Style(style.Height(18), style.Width(style.Fill), style.Gap(8), style.Align(style.Baseline)).Children(func() {
				statusDotSize(name, font, color, 4, false).Style(style.FixedLineHeight(18)).Label("连接状态点").Role(n.RoleNone)
				n.Text(name).Style(style.FontSize(12), style.FixedLineHeight(18), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Grow(1)).TooltipTruncated()
				n.Text(strings.ReplaceAll(value, " ms", "\u00A0ms")).Style(style.FontSize(11), style.FontFeatures("tnum"), style.FixedLineHeight(18), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.NoShrink(true))
			})
			n.Text(secondary).Style(style.FontSize(11), style.FixedLineHeight(16), style.PaddingStart(12), style.Width(style.Fill), style.SingleLine(true), style.Ellipsis("…"), style.TextColor(style.Palette.TextMuted)).TooltipTruncated()
		})
		if trailing != nil {
			// Keep the whole target clear of the secondary line's tooltip.
			n.Row().Style(style.Height(18), style.NoShrink(true), style.Align(style.Center)).Children(trailing)
		}
	})
}

func (v *View) quickDevices(t *n.Theme) {
	c := n.Current()
	sig := v.signals()
	s := v.quickUI()

	itemsFn := func() []quickDeviceItem {
		sig.devicesRev.Get()
		sig.deviceTimingRev.Get()
		m := v.Model
		now := c.Now()
		items := make([]quickDeviceItem, 0, 1+len(m.Connections))
		for i := 0; i <= len(m.Connections); i++ {
			key, name, method := "local", m.LocalName(), "本机"
			state := m.DeviceStates[key]
			if i > 0 {
				conn := m.Connections[i-1]
				key, name = conn.ID, conn.Name
				state = m.DeviceStates[key]
				route := conn.ActiveSSH()
				if state != nil {
					matched := false
					for _, p := range state.Paths {
						if p.Phase == app.PathActive {
							for _, r := range conn.Normalized().Routes {
								if r.ID == p.ID {
									route = r.SSH
									matched = true
								}
							}
						}
					}
					if !matched && state.WorkerUnavailable() {
						for _, p := range state.Paths {
							if p.Phase == app.PathWorkerUnavailable {
								for _, r := range conn.Normalized().Routes {
									if r.ID == p.ID {
										route = r.SSH
										break
									}
								}
								break
							}
						}
					}
				}
				method = "SSH"
				if route.TailnetPeer != "" {
					method = "Tailnet"
				}
			}
			availability := quickRowOffline
			if state != nil && key == "local" && state.WorkerService.LocalProgress() != "" && (state.Connected || state.WorkerService.Phase == app.WorkerUpdating) && state.ConnectionPhase != app.ConnectionSyncFailed && state.ConnectionPhase != app.ConnectionUnavailable {
				method = "本机 · " + state.WorkerService.LocalProgress()
				if state.Connected {
					availability = quickRowOnline
				}
			} else if state != nil && state.Connected {
				availability = quickRowOnline
			} else if state != nil && state.WorkerUnavailable() {
				availability = quickRowWorkerUnavailable
				if key == "local" {
					method = "本机 · 服务未就绪"
				} else {
					method += " · 仅 SSH"
				}
			}
			reachable := state != nil && state.TransportReachable()
			latency := "—"
			if key != "local" && reachable {
				latency = quickDeviceLatency(state, now)
			}
			items = append(items, quickDeviceItem{
				key:          key,
				name:         name,
				method:       method,
				latency:      latency,
				availability: availability,
				reachable:    reachable,
			})
		}
		return items
	}

	s.devices = n.List(itemsFn, func(it quickDeviceItem) string { return it.key }, func(it quickDeviceItem, _ n.ListRow) {
		var trailing func()
		if it.key != "local" && it.reachable {
			connID := it.key
			deviceName := it.name
			trailing = func() {
				btn := control().Key("ssh-term:"+connID).
					Style(style.Width(toolbarActionSize), style.Height(toolbarActionSize), style.Radius(6), style.NoShrink(true), style.TextColor(style.Palette.TextMuted)).
					Label("打开 SSH 终端：" + deviceName).
					Tooltip("打开 SSH 终端")
				btn.Children(func() {
					n.Icon(terminalIcon).Style(style.Width(toolbarIconSize), style.Height(toolbarIconSize)).Role(n.RoleNone)
				})
				btn.OnClick(func() {
					v.openRemoteTerminal(connID, "")
					v.Sync()
				})
			}
		}
		quickRowWithAction(t, "设备概览："+it.name, it.name, it.method, it.latency, it.availability, trailing)
	}).Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0)).Label("设备概览列表")
	s.devices.Key("device-list")
}

func quickDeviceLatency(s *app.DeviceState, now time.Time) string {
	if s == nil || !s.TransportReachable() {
		return "—"
	}
	sample := s.Timing
	found := false
	for _, p := range s.Paths {
		if p.Phase == app.PathActive && s.Connected {
			sample = p.Timing
			found = true
			break
		}
	}
	if !found && s.WorkerUnavailable() {
		for _, p := range s.Paths {
			if p.Phase == app.PathWorkerUnavailable && p.Timing != nil {
				sample = p.Timing
				break
			}
		}
	}
	if sample == nil || sample.Milliseconds <= 0 || sample.ObservedAt.IsZero() || sample.ObservedAt.After(now) || now.Sub(sample.ObservedAt) > 30*time.Second {
		return "—"
	}
	return fmt.Sprintf("%g ms", math.Round(sample.Milliseconds*10)/10)
}

func quickPeerLatency(p tailnet.Peer, now time.Time) string {
	m := p.Measurement
	if !p.Online || m == nil || m.Milliseconds <= 0 || m.ObservedAt.IsZero() || m.ObservedAt.After(now) || now.Sub(m.ObservedAt) > 30*time.Second {
		return "—"
	}
	return fmt.Sprintf("%g ms", math.Round(m.Milliseconds*10)/10)
}

func (v *View) quickTailnet(t *n.Theme) {
	c := n.Current()
	sig := v.signals()

	n.Dynamic(func() {
		sig.tailnetRev.Get()
		s := v.Model.Tailnet
		name, detail := s.Hostname, s.Address
		online := s.State == "Running"
		if name == "" {
			name = "尚无节点"
		}
		if !online {
			switch {
			case s.Error != "":
				detail = "Tailnet 连接失败"
			case s.Authorizing || s.State == "NeedsLogin":
				detail = "等待浏览器授权"
			case s.State == "NeedsMachineAuth":
				detail = "等待网络管理员批准"
			case s.State == "Stopped":
				detail = "Tailnet 已暂停"
			case s.Hostname == "":
				detail = "未加入 Tailnet"
			default:
				detail = "未连接 Tailnet"
			}
		}
		quickRow(t, "Tailnet 本机节点", name, detail, "本机", online)
	})

	isOnline := func() bool {
		sig.tailnetRev.Get()
		return v.Model.Tailnet.State == "Running"
	}

	n.Show(isOnline, func() {
		n.Text("对端").Style(style.FontSize(11), style.FixedLineHeight(16), style.TextColor(style.Palette.TextMuted), style.Padding(4, 12), style.Height(24), style.NoShrink(true))
		peersFn := func() []tailnet.Peer {
			sig.tailnetRev.Get()
			return v.Model.Tailnet.Peers
		}
		n.Show(func() bool { return len(peersFn()) == 0 }, func() {
			n.Text("没有可见对端").Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted), style.Padding(6, 12), style.Height(32))
		}, func() {
			v.quickUI().peers = n.List(peersFn, func(p tailnet.Peer) string { return p.ID }, func(p tailnet.Peer, _ n.ListRow) {
				name := p.Name
				if name == "" {
					name = p.Address
				}
				quickRow(t, "Tailnet 对端："+name, name, p.Address, quickPeerLatency(p, c.Now()), p.Online)
			}).Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0)).Label("Tailnet 对端列表")
			v.quickUI().peers.Key("peer-list")
		})
	})
}
