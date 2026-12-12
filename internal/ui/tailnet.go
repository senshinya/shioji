package ui

import (
	_ "embed"
	"fmt"
	"github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"math"
	"net/url"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/tailnet"
	"shioji/internal/transport"
	"strings"
	"time"
)

// Official nine-dot service mark; provenance lives with the approved design.
//
//go:embed assets/tailscale-mark.svg
var tailscaleMarkSVG []byte
var tailscaleMark = n.MustParseSVG(tailscaleMarkSVG)

type tailnetUI struct {
	canceledID                         string
	hostname, query, selected, lastURL string
	joinID                             string
	joining, autoOpen                  bool
	peer, refreshID                    string
	refreshUntil                       time.Time
	logout                             bool
	toggle                             *tailnetToggle
	toggleError                        string
}

type tailnetToggle struct {
	id, kind string
	on       bool
	until    time.Time
}

func (v *View) networkUI() *tailnetUI {
	if v.tailnet == nil {
		v.tailnet = &tailnetUI{hostname: "shioji-mac"}
	}
	return v.tailnet
}
func (v *View) tailnetAction(kind string) {
	u := v.networkUI()
	if v.Controller == nil || u.toggle != nil {
		return
	}
	if kind == "join" {
		v.sshError = ""
		u.joining = true
		u.autoOpen = true
		u.lastURL = ""
		u.joinID = domain.NewID()
	}
	if kind == "cancel" || kind == "pause" || kind == "logout" {
		u.canceledID = u.joinID
		u.joining = false
		u.autoOpen = false
		u.lastURL = ""
	}
	id := domain.NewID()
	if kind == "join" {
		id = u.joinID
	}
	if !v.Controller.Do(app.Job{Method: "$tailnet", Input: tailnet.Action{Kind: kind, Hostname: strings.TrimSpace(u.hostname), ID: id}}) {
		if kind == "join" {
			u.joining, u.autoOpen = false, false
		}
		if kind == "join" {
			v.sshError = "网络操作繁忙，请重试"
		} else {
			u.toggleError = "网络操作繁忙，请重试"
		}
		return
	}
	u.toggleError = ""
	now := migrationNow()
	switch kind {
	case "pause", "resume":
		timeout := 20 * time.Second
		if kind == "resume" {
			timeout = 45 * time.Second
		}
		u.toggle = &tailnetToggle{id: id, kind: kind, on: v.Model.Tailnet.State != "Stopped", until: now.Add(timeout)}
	case "incoming-on", "incoming-off":
		u.toggle = &tailnetToggle{id: id, kind: kind, on: v.Model.Tailnet.InboundEnabled, until: now.Add(20 * time.Second)}
	}
	v.bump(v.signals().tailnetRev, v.signals().devicesRev, v.signals().welcomeRev)
	v.Sync()
}
func (v *View) beginTailnet() {
	v.saveWelcomeSSHInput()
	v.cancelSSHCheck()
	v.sshCheck = sshEditing
	v.sshError = ""
	v.sshTailnetPeer = ""
	f := v.setupFlow()
	f.key = ""
	f.route = welcomeRouteTailnet
	u := v.networkUI()
	if v.Model.Tailnet.Authorizing && v.Model.Tailnet.OperationID != u.canceledID {
		u.joining = true
		u.joinID = v.Model.Tailnet.OperationID
	}
	if v.Model.Tailnet.State == "Running" && !u.joining {
		v.welcomeStep(welcomeTailnetPeers, 1)
	} else {
		v.welcomeStep(welcomeTailnetJoin, 1)
	}
}
func (v *View) syncTailnet() {
	u := v.tailnet
	if u == nil {
		return
	}
	s := v.Model.Tailnet
	if p := u.toggle; p != nil {
		switch {
		case s.OperationID == p.id && (p.kind != "resume" || s.State != "Starting" || s.Error != ""):
			u.toggle = nil
		case !migrationNow().Before(p.until):
			u.toggle = nil
			u.toggleError = "网络操作结果待核对"
		}
	}
	if u.autoOpen && u.authorizationURL(s) != "" && s.AuthURL != u.lastURL {
		if uri, err := url.Parse(s.AuthURL); err == nil && uri.Scheme == "https" && uri.Hostname() != "" && uri.User == nil {
			u.lastURL = s.AuthURL
			if err = openAuthorizationURL(u.authorizationURL(s)); err != nil {
				v.sshError = "无法打开授权页面，请重新打开浏览器"
			}
		}
	}
	if s.Error != "" && !s.Authorizing && (!u.joining || s.OperationID == u.joinID) {
		u.joining = false
	}
	if s.State == "Running" && (!u.joining || s.OperationID == u.joinID && !s.Authorizing) {
		u.autoOpen = false
		wasJoining := u.joining
		u.joining = false
		if v.welcome != nil && v.welcome.step == welcomeTailnetJoin && wasJoining {
			v.welcomeStep(welcomeTailnetPeers, 1)
		}
	}
}
func (v *View) setupSSH(port int) transport.SSH {
	s := transport.SSH{Target: strings.TrimSpace(v.sshTarget), Port: port, TailnetPeer: v.sshTailnetPeer}
	if v.Controller != nil && s.TailnetPeer != "" {
		if routed, err := v.Controller.TailnetSSH(s); err == nil {
			s = routed
		}
	}
	return s
}
func tailnetValue(label, text string) {
	c := n.Current()
	setupRow(label, func() {
		n.Row().Style(style.Width(style.Fill), style.Height(28), style.Align(style.Center)).Children(func() {
			n.Text(text).Style(
				style.FontSize(12),
				style.FixedLineHeight(20),
				style.SingleLine(true),
				style.Ellipsis("…"),
				style.Y(inlineCenterOffset(text, n.Font{Family: n.Untrack(c.Theme).Font, Size: 12, Weight: 400})),
			).TooltipTruncated()
		})
	})
}
func (v *View) tailnetJoinBody(t *n.Theme) {
	u := v.networkUI()
	s := v.Model.Tailnet
	pending := u.pending(s)
	hostSig := v.stringSignal("tailnet-hostname", &u.hostname)
	tailnetValue("网络服务", "Tailscale")
	setupRow("Tailnet 名称", func() {
		setupField("Tailnet 节点名称", hostSig, "shioji-mac", pending).OnChange(func() {
			v.sshError = ""
			v.bump(v.signals().tailnetRev, v.signals().welcomeRev)
		})
	})
	n.Row().Key("授权方式").Style(style.Width(style.Fill), style.MinHeight(configurationRowHeight), style.Padding(6, 0, 6, 0), style.Gap(configurationSectionGap), style.Align(style.Baseline)).Children(func() {
		n.Text("授权方式").Style(style.FontSize(configurationLabelSize), style.FixedLineHeight(configurationTextLine), style.MinWidth(104), style.Grow(1))
		n.Row().Key("authorization-status").Style(style.Width(320), style.MinWidth(0), style.Shrink(1), style.Gap(8), style.Align(style.Baseline)).Children(func() {
			label := "浏览器授权"
			if pending {
				label = "正在连接网络"
				if u.authorizationURL(s) != "" {
					label = "等待浏览器授权"
				}
				if s.State == "NeedsMachineAuth" {
					label = "等待网络管理员批准"
				}
				serviceSpinner(label, n.Font{Family: t.Font, Size: 12, Weight: 400}, style.Palette.TextMuted)
			}
			n.Text(label).Key("caption").Style(style.FontSize(12), style.FixedLineHeight(20), style.TextColor(style.Palette.TextMuted)).ContentTransition(n.ContentTransition{Animation: motionAnimation(160 * time.Millisecond)})
		})
	})
	v.welcomeErrorDynamic(func() string {
		_ = v.signals().tailnetRev.Get()
		_ = v.signals().welcomeRev.Get()
		if errText := v.Model.Tailnet.Error; errText != "" {
			return errText
		}
		return v.sshError
	})
}
func (v *View) tailnetJoinPage(t *n.Theme) {
	v.tailnetHeading(t, "连接 Tailnet", !v.Model.FirstRun)
	v.tailnetJoinBody(t)
	u := v.networkUI()
	waiting := u.pending(v.Model.Tailnet)
	label := "加入网络"
	if waiting {
		label = "重新打开浏览器"
	}
	back := "返回"
	canReturnToPeers := !v.Model.FirstRun && v.Model.Tailnet.State == "Running"
	if waiting {
		back = "取消授权"
	} else if !v.Model.FirstRun && !canReturnToPeers {
		back = "取消"
	}
	v.welcomeFooter(back, label, v.Controller == nil || strings.TrimSpace(u.hostname) == "" || waiting && u.authorizationURL(v.Model.Tailnet) == "", func() {
		if waiting {
			v.tailnetAction("cancel")
		} else if v.Model.FirstRun {
			v.welcomeStep(welcomeDevice, -1)
		} else if canReturnToPeers {
			v.welcomeStep(welcomeTailnetPeers, -1)
		} else {
			v.dismissDeviceSetup()
			v.Sync()
		}
	}, func() {
		if waiting {
			if err := openAuthorizationURL(u.authorizationURL(v.Model.Tailnet)); err != nil {
				v.sshError = "无法打开授权页面"
				v.bump(v.signals().tailnetRev, v.signals().welcomeRev)
			}
		} else {
			v.tailnetAction("join")
		}
	})
}
func (v *View) tailnetPeerPage(t *n.Theme) {
	c := n.Current()
	u := v.networkUI()
	s := v.Model.Tailnet
	if u.refreshID == s.OperationID || s.State != "Running" || s.Error != "" || !c.Now().Before(u.refreshUntil) {
		u.refreshID = ""
	}
	refreshing := u.refreshID != "" && u.refreshID != s.OperationID && c.Now().Before(u.refreshUntil) && s.State == "Running" && s.Error == ""
	if refreshing {
		cancel := c.After(u.refreshUntil.Sub(c.Now()), func() {
			v.bump(v.signals().tailnetRev, v.signals().welcomeRev)
		})
		n.OnCleanup(cancel)
	}
	querySig := v.stringSignal("tailnet-peer-query", &u.query)
	selectedSig := v.stringSignal("tailnet-peer-selected", &u.selected)

	v.tailnetHeading(t, "选择网络设备", !v.Model.FirstRun)
	n.Row().Style(style.Width(style.Fill), style.Height(28), style.Gap(6), style.Align(style.Center), style.Margin(0, 0, 12, 0)).Children(func() {
		inlineIconText(tailscaleMark, s.Network, n.Font{Family: t.Font, Size: 12, Weight: 400}, 14, 8, style.Palette.TextMuted)
		n.Spacer().Style(style.Grow(1))
		refreshBtn := control().Style(style.Width(28), style.Height(28)).Label("刷新 Tailnet 设备").Tooltip("刷新设备列表").Disabled(v.Controller == nil || s.State != "Running" || refreshing)
		refreshBtn.Children(func() {
			if refreshing {
				serviceSpinner("刷新", n.Font{Family: t.Font, Size: 12, Weight: 400}, style.Palette.TextMuted)
			} else {
				n.Icon(refreshIcon).Style(style.Width(15), style.Height(15), style.TextColor(style.Palette.TextMuted))
			}
		})
		refreshBtn.OnClick(func() {
			id := domain.NewID()
			if v.Controller.Do(app.Job{Method: "$tailnet", Input: tailnet.Action{Kind: "refresh", ID: id}}) {
				u.refreshID, u.refreshUntil = id, c.Now().Add(10*time.Second)
				v.bump(v.signals().tailnetRev, v.signals().welcomeRev)
			}
		})
		configurationAction("更换网络").Style(style.MarginEnd(-8)).OnClick(func() {
			v.welcomeStep(welcomeTailnetJoin, -1)
		})
	})
	n.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
		ed := textField(querySig).Placeholder("搜索设备名称或地址")
		ed.Style(style.Grow(1), style.MinWidth(0), style.Height(32), style.Padding(6, 10), style.FontSize(12)).Label("搜索 Tailnet 设备")
		n.Show(func() bool { return strings.TrimSpace(querySig.Get()) != "" }, func() {
			iconButton(closeIcon, "清除搜索").Tooltip("清除搜索").OnClick(func() {
				u.query = ""
				querySig.Set("")
			})
		})
	})
	n.ScrollView().Key("peers").Style(style.Width(v.setupFlow().width+16), style.Margin(12, -8, 0, -8), style.Padding(0, 8, 0, 8), style.MaxHeight(240)).Label("Tailnet 设备列表").Children(func() {
		n.DynamicOn(func() struct {
			q   string
			sel string
			rev uint64
		} {
			return struct {
				q   string
				sel string
				rev uint64
			}{q: querySig.Get(), sel: selectedSig.Get(), rev: v.signals().tailnetRev.Get()}
		}, func(snap struct {
			q   string
			sel string
			rev uint64
		}) {
			theme := n.Untrack(c.Theme)
			curS := v.Model.Tailnet
			q := strings.ToLower(strings.TrimSpace(snap.q))
			count := 0
			for _, p := range curS.Peers {
				p := p
				name := v.tailnetPeerName(p)
				if q != "" && !strings.Contains(strings.ToLower(name+" "+p.Name+" "+p.DNSName+" "+p.Address), q) {
					continue
				}
				count++
				supported := p.OS == "macOS"
				isSelected := snap.sel == p.ID
				rowAttrs := []style.Attr{style.Width(v.setupFlow().width + 16), style.Margin(0, -8, 0, -8), style.Height(56), style.Padding(8)}
				if isSelected {
					rowAttrs = append(rowAttrs, style.Background(style.Palette.SurfacePressed))
				}
				row := control(6).Key(p.ID).Style(rowAttrs...).Label("选择 Tailnet 设备：" + name).Disabled(!p.Online || !supported)
				row.Children(func() {
					n.Row().Style(style.Width(style.Fill), style.Gap(10), style.Align(style.Baseline)).Children(func() {
						inlineSymbol(v.tailnetPeerGlyph(p), name, n.Font{Family: theme.Font, Size: 13, Weight: 400}, 16, style.Palette.TextMuted)
						n.Column().Style(style.Grow(1), style.MinWidth(0)).Children(func() {
							n.Text(name).Style(style.FontSize(13), style.FixedLineHeight(20), style.SingleLine(true))
							n.Text(p.Address).Style(style.FontSize(12), style.FixedLineHeight(18), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
						})
						status := "在线"
						if !p.Online {
							status = "离线"
						}
						if !supported {
							status = "不支持的系统"
						}
						n.Text(status).Style(style.FontSize(11), style.FixedLineHeight(20), style.TextColor(style.Palette.TextMuted))
						checkOp := float32(0)
						if isSelected {
							checkOp = 1
						}
						inlineSymbol(check, status, n.Font{Family: theme.Font, Size: 11, Weight: 400}, 14, style.Palette.TextMuted).Style(style.Opacity(checkOp))
					})
				})
				row.OnClick(func() {
					u.selected = p.ID
					selectedSig.Set(p.ID)
				})
			}
			if count == 0 {
				n.Text("没有匹配的设备").Style(style.Padding(20, 0, 20, 0), style.FontSize(12), style.TextColor(style.Palette.TextMuted))
			}
		})
	})
	v.welcomeErrorDynamic(func() string {
		_ = v.signals().tailnetRev.Get()
		_ = v.signals().welcomeRev.Get()
		if errText := v.Model.Tailnet.Error; errText != "" {
			return errText
		}
		return v.sshError
	})
	back := "返回"
	next := "连接设备"
	if v.Model.FirstRun {
		next = "继续"
	} else {
		back = "取消"
	}
	n.DynamicOn(func() struct {
		sel string
		rev uint64
	} {
		return struct {
			sel string
			rev uint64
		}{sel: selectedSig.Get(), rev: v.signals().tailnetRev.Get()}
	}, func(snap struct {
		sel string
		rev uint64
	}) {
		curS := v.Model.Tailnet
		var chosen *tailnet.Peer
		for _, p := range curS.Peers {
			if p.ID == snap.sel && p.Online && p.OS == "macOS" {
				cp := p
				chosen = &cp
			}
		}
		v.welcomeFooter(back, next, chosen == nil || curS.State != "Running", func() {
			if v.Model.FirstRun {
				v.welcomeStep(welcomeDevice, -1)
			} else {
				v.dismissDeviceSetup()
				v.Sync()
			}
		}, func() {
			if chosen == nil {
				return
			}
			v.saveWelcomeSSHInput()
			v.sshTailnetPeer = chosen.ID
			f := v.setupFlow()
			draft, ok := f.tailnetSSH[chosen.ID]
			if !ok {
				draft = welcomeSSHInput{target: chosen.Address, name: v.tailnetPeerName(*chosen)}
			}
			f.icon = draft.icon
			v.sshTarget, v.sshName, v.sshPort, f.sshOptions = draft.target, draft.name, draft.port, draft.options
			v.sshError = ""
			v.sshCheck = sshEditing
			v.welcomeStep(welcomeSSH, 1)
		})
	})
}
func (v *View) tailnetPage(t *n.Theme) {
	c := n.Current()
	size := c.Size()
	u := v.networkUI()
	n.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		header := n.Column().Style(
			style.Width(style.Fill),
			style.MinHeight(func() style.Length {
				if size.Get().Width < 900 {
					return style.Px(88)
				}
				return style.Px(64)
			}),
			style.PaddingTop(func() float32 {
				if size.Get().Width < 900 {
					return mainWindowTopInset
				}
				return mainPageTopInset
			}),
			style.PaddingRight(configurationInset),
			style.PaddingBottom(func() float32 {
				if size.Get().Width < 900 {
					return 6
				}
				return 8
			}),
			style.PaddingLeft(configurationInset),
		).DragWindow()
		header.Children(func() {
			n.Show(func() bool { return size.Get().Width < 900 }, func() {
				configurationAction("返回设备列表").Style(style.AlignSelf(style.Start), style.MarginStart(64)).OnClick(func() {
					v.deviceList = true
					v.boolSignal("device-list", &v.deviceList).Set(true)
					v.bump(v.signals().devicesRev)
				})
			})
			n.Row().Style(style.Width(style.Fill), style.Height(28), style.Gap(8), style.Align(style.Baseline)).Children(func() {
				n.Text("Tailnet").Style(style.FontSize(configurationTitleSize), style.FixedLineHeight(configurationTitleLine), style.Grow(1))
				n.DynamicOn(func() uint64 {
					return v.signals().tailnetRev.Get() + v.signals().devicesRev.Get()
				}, func(uint64) {
					s := v.Model.Tailnet
					joining := s.State == "NotStarted" || s.State == "NeedsLogin" || s.State == "" || u.joining
					if !joining {
						trigger := iconButton(moreActionsIcon, "Tailnet 网络操作")
						v.choiceMenu(n.Untrack(c.Theme), "tailnet-actions", trigger.Disabled(u.toggle != nil), []menuChoice{{id: "logout", name: "退出网络…", choose: func() {
							u.logout = true
							v.boolSignal("tailnet-logout", &u.logout).Set(true)
							v.bump(v.signals().tailnetRev)
						}}})
					}
				})
			})
		})
		n.ScrollView().Style(style.Width(style.Fill), style.Grow(1), style.Padding(12, configurationInset, 24, configurationInset)).Children(func() {
			content := n.Column().Style(style.Width(style.Fill)).Label("Tailnet 管理内容")
			content.Children(func() {
				n.DynamicOn(func() uint64 {
					return v.signals().tailnetRev.Get() + v.signals().devicesRev.Get()
				}, func(uint64) {
					theme := n.Untrack(c.Theme)
					s := v.Model.Tailnet
					joining := s.State == "NotStarted" || s.State == "NeedsLogin" || s.State == "" || u.joining
					if p := u.toggle; p != nil {
						if delay := p.until.Sub(c.Now()); delay > 0 {
							cancel := c.After(delay, func() {
								v.syncTailnet()
								v.bump(v.signals().tailnetRev)
							})
							n.OnCleanup(cancel)
						}
					}
					if joining {
						n.Column().Style(style.Width(560), style.MaxWidth(560), style.AlignSelf(style.Center)).Label("Tailnet 连接表单").Children(func() {
							n.Row().Style(style.Width(style.Fill), style.MinHeight(28), style.Gap(12), style.Align(style.Baseline), style.Margin(0, 0, 28, 0)).Children(func() {
								inlineSymbol(tailscaleMark, "连接 Tailnet", n.Font{Family: theme.Font, Size: 16, Weight: 500}, 28, style.Palette.TextMuted)
								n.Text("连接 Tailnet").Style(style.FontSize(16), style.FontWeight(500), style.FixedLineHeight(24))
							})
							v.tailnetJoinBody(theme)
							label := "加入网络"
							waiting := u.pending(s)
							if waiting {
								label = "重新打开浏览器"
							}
							hostSig := v.stringSignal("tailnet-hostname", &u.hostname)
							n.Row().Style(style.Width(style.Fill), style.Gap(8), style.Justify(style.End), style.Margin(configurationSectionGap, 0, 0, 0)).Children(func() {
								if waiting {
									configurationAction("取消授权").OnClick(func() {
										v.tailnetAction("cancel")
									})
								}
								n.PrimaryButton(label).Style(style.Height(configurationControlHeight), style.Padding(0, 12, 0, 12), style.Radius(6), style.FontSize(configurationValueSize)).Disabled(func() bool {
									return v.Controller == nil || strings.TrimSpace(hostSig.Get()) == "" || waiting && u.authorizationURL(s) == ""
								}).OnClick(func() {
									if waiting {
										if err := openAuthorizationURL(u.authorizationURL(s)); err != nil {
											v.sshError = "无法打开授权页面"
											v.bump(v.signals().tailnetRev)
										}
									} else {
										v.tailnetAction("join")
									}
								})
							})
						})
						return
					}
					n.Row().Key("node").Style(style.Width(style.Fill), style.MinHeight(48), style.Gap(14), style.Align(style.Start)).Children(func() {
						n.Icon(tailscaleMark).Style(style.Width(28), style.Height(28), style.TextColor(style.Palette.TextMuted))
						n.Column().Style(style.Grow(1), style.MinWidth(0)).Children(func() {
							n.Row().Style(style.Width(style.Fill), style.Height(28), style.Gap(14), style.Align(style.Center)).Children(func() {
								font := n.Font{Family: theme.Font, Size: 16, Weight: 500}
								name := v.Model.LocalName()
								n.Text(name).Style(style.Grow(1), style.MinWidth(0), style.FontSize(16), style.FontWeight(500), style.FixedLineHeight(24), style.SingleLine(true), style.Ellipsis("…"), style.Y(inlineCenterOffset(name, font))).TooltipTruncated()
								v.tailnetConnectionStatus(theme, s)
								on := s.State != "Stopped"
								if p := u.toggle; p != nil && (p.kind == "resume" || p.kind == "pause") {
									on = p.on
								}
								swSig := n.NewSignal(on)
								confirmedConfigurationSwitch(swSig, func() bool { return on }).Label("Tailnet 连接开关").Disabled(v.Controller == nil || u.toggle != nil).OnChange(func() {
									if swSig.Peek() {
										v.tailnetAction("resume")
									} else {
										v.tailnetAction("pause")
									}
								})
							})
							n.Text(s.Network).Style(style.FontSize(12), style.FixedLineHeight(20), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.Ellipsis("…")).TooltipTruncated()
						})
					})
					n.Column().Style(style.Width(style.Fill), style.Margin(22, 0, 0, 0)).Children(func() {
						deviceMeta("Tailnet 名称", s.Hostname)
						deviceConfigRow("Tailnet 地址", func() {
							n.Row().Style(style.Width(style.Fill), style.Gap(7), style.Justify(style.End), style.Align(style.Center)).Children(func() {
								address := s.Address
								if address == "" {
									address = "尚未分配"
								}
								n.Text(address).Style(style.FontSize(12), style.FixedLineHeight(20), style.Y(inlineCenterOffset(address, n.Font{Family: theme.Font, Size: 12, Weight: 400}))).Selectable()
								tailnetCopyButton(s.Address, "复制本机 Tailnet 地址")
							})
						})
						deviceConfigRow("入站转发", func() {
							on := s.InboundEnabled
							n.Row().Style(style.Width(style.Fill), style.Justify(style.End)).Children(func() {
								if p := u.toggle; p != nil && (p.kind == "incoming-on" || p.kind == "incoming-off") {
									on = p.on
									label := "正在开启入站转发"
									if p.kind == "incoming-off" {
										label = "正在关闭入站转发"
									}
									n.Text(label).Key("inbound-pending").Style(style.FontSize(11), style.FixedLineHeight(20), style.TextColor(style.Palette.TextMuted))
								}
								inSig := n.NewSignal(on)
								confirmedConfigurationSwitch(inSig, func() bool { return on }).Label("入站转发开关").Tooltip("转发到本机相同 TCP 端口").Disabled(v.Controller == nil || u.toggle != nil).OnChange(func() {
									if inSig.Peek() {
										v.tailnetAction("incoming-on")
									} else {
										v.tailnetAction("incoming-off")
									}
								})
							})
						})
					})
					message := s.Error
					if u.toggleError != "" {
						message = u.toggleError
					}
					v.welcomeError(message)
					if s.HostMigrationRequired {
						n.Column().Key("host-migration").Style(style.Width(style.Fill), style.Gap(6), style.Margin(12, 0, 0, 0)).Children(func() {
							n.Text("网络服务仍在旧版宿主中运行，请完成一次性迁移以统一应用权限，迁移后后续升级不再重复弹窗。").Style(style.FontSize(12), style.FixedLineHeight(18), style.TextColor(style.Palette.TextMuted))
							configurationAction("迁移网络服务").Style(style.MarginStart(-8), fadeStyle(160*time.Millisecond)).Disabled(v.Controller == nil || s.State == "Starting" || u.toggle != nil).OnClick(func() {
								v.tailnetAction("resume")
							})
						})
					}
					if s.State != "Running" && s.State != "Stopped" {
						configurationAction("重新连接").Style(style.MarginStart(-8), fadeStyle(160*time.Millisecond)).Disabled(v.Controller == nil || s.State == "Starting" || u.toggle != nil).OnClick(func() {
							v.tailnetAction("resume")
						})
					}
					v.tailnetNetworkPeers(theme, s)
				})
			})
		})
	})
	v.tailnetLogoutDialog(t)
}

func tailnetCopyButton(value, label string) {
	c := n.Current()
	copied := n.NewSignal(false)
	var cancel func()
	n.OnCleanup(func() {
		if cancel != nil {
			cancel()
		}
	})
	button := control().Style(style.Width(28), style.Height(28)).Label(label).Disabled(value == "").Tooltip(func() string {
		if copied.Get() {
			return "已复制"
		}
		return label
	})
	button.OnClick(func() {
		c.WriteClipboard(value)
		copied.Set(true)
		if cancel != nil {
			cancel()
		}
		cancel = c.After(2*time.Second, func() {
			copied.Set(false)
		})
	})
	button.Children(func() {
		n.Icon(func() *n.SVG {
			if copied.Get() {
				return check
			}
			return copyReplyIcon
		}).Style(style.Width(16), style.Height(16), style.TextColor(style.Palette.TextMuted), fadeStyle(120*time.Millisecond)).Label(func() string {
			if copied.Get() {
				return "已复制"
			}
			return label
		})
	})
}

func (v *View) tailnetConnectionStatus(t *n.Theme, s tailnet.Snapshot) {
	label := tailnetStatus(s)
	spinning := s.State == "Starting" || s.State == "NeedsMachineAuth"
	if p := v.networkUI().toggle; p != nil {
		switch p.kind {
		case "resume":
			label, spinning = "正在连接", true
		case "pause":
			label, spinning = "正在暂停", true
		}
	}
	font := n.Font{Family: t.Font, Size: 12, Weight: 400}
	n.Row().Style(style.Gap(7), style.Align(style.Baseline), style.Y(inlineCenterOffset(label, font))).Children(func() {
		if spinning {
			serviceSpinner(label, font, style.Palette.TextMuted)
		} else {
			statusDot(label, font, tailnetStatusColor(t, s), false)
		}
		n.Text(label).Key("caption").Style(style.FontSize(12), style.FixedLineHeight(20), style.TextColor(style.Palette.TextMuted)).ContentTransition(n.ContentTransition{Animation: motionAnimation(160 * time.Millisecond)})
	})
}

func tailnetStatusColor(_ *n.Theme, s tailnet.Snapshot) style.Color {
	if s.State == "Running" {
		return style.Palette.Success
	}
	if s.Error != "" {
		return style.Palette.Danger
	}
	return style.Palette.TextMuted
}

func (v *View) tailnetLogoutDialog(t *n.Theme) {
	u := v.networkUI()
	openSig := v.boolSignal("tailnet-logout", &u.logout)
	compactDialog(t, openSig, 360, func(panel n.Element) {
		panel.Children(func() {
			compactDialogContent("退出 Tailnet？", func() {
				n.Text("退出后，这台 Mac 将断开 Tailnet。直连 SSH 不受影响。").Style(style.Width(style.Fill), style.FontSize(12), style.FixedLineHeight(20), style.TextColor(style.Palette.TextMuted))
			}, func() {
				n.Spacer().Style(style.Grow(1))
				configurationAction("取消").Label("取消退出网络").OnClick(func() {
					u.logout = false
					openSig.Set(false)
				})
				compactDialogPrimary("退出网络").Label("确认退出网络").Disabled(v.Controller == nil).OnClick(func() {
					u.logout = false
					openSig.Set(false)
					v.tailnetAction("logout")
				})
			})
		})
	})
}

func (v *View) tailnetNetworkPeers(t *n.Theme, s tailnet.Snapshot) {
	c := n.Current()
	u := v.networkUI()
	if u.refreshID == s.OperationID || s.State != "Running" || s.Error != "" || !c.Now().Before(u.refreshUntil) {
		u.refreshID = ""
	}
	refreshing := u.refreshID != "" && u.refreshID != s.OperationID && c.Now().Before(u.refreshUntil) && s.State == "Running" && s.Error == ""
	if refreshing {
		cancel := c.After(u.refreshUntil.Sub(c.Now()), func() {
			v.bump(v.signals().tailnetRev)
		})
		n.OnCleanup(cancel)
	}
	expandedPeer := v.stringSignal("tailnet-expanded-peer", &u.peer)
	n.Column().Style(style.Width(style.Fill), style.Margin(24, 0, 0, 0)).Children(func() {
		deviceDivider()
		n.Row().Style(style.Width(style.Fill), style.Height(32), style.Gap(8), style.Align(style.Center), style.Margin(12, 0, 8, 0)).Children(func() {
			n.Row().Style(style.Grow(1), style.Gap(6), style.Align(style.Baseline), style.Y(inlineCenterOffset("网络设备", n.Font{Family: t.Font, Size: 14, Weight: 500}))).Children(func() {
				n.Text("网络设备").Style(style.FontSize(14), style.FontWeight(500), style.FixedLineHeight(20))
				if s.State == "Running" || len(s.Peers) > 0 {
					n.Text(fmt.Sprint(len(s.Peers))).Style(style.FontSize(12), style.FixedLineHeight(20), style.TextColor(style.Palette.TextMuted)).ContentTransition(n.ContentTransition{Animation: motionAnimation(160 * time.Millisecond)})
				}
			})
			button := control().Style(style.Width(28), style.Height(28)).Label("刷新网络设备").Tooltip("刷新网络设备").Disabled(v.Controller == nil || s.State != "Running" || refreshing || u.toggle != nil)
			button.Children(func() {
				if refreshing {
					serviceSpinner("刷新", n.Font{Family: t.Font, Size: 12, Weight: 400}, style.Palette.TextMuted)
				} else {
					n.Icon(refreshIcon).Style(style.Width(16), style.Height(16), style.TextColor(style.Palette.TextMuted))
				}
			})
			button.OnClick(func() {
				id := domain.NewID()
				if v.Controller.Do(app.Job{Method: "$tailnet", Input: tailnet.Action{Kind: "refresh", ID: id}}) {
					u.refreshID, u.refreshUntil = id, c.Now().Add(10*time.Second)
					v.bump(v.signals().tailnetRev)
				}
			})
		})
		if s.State == "Stopped" || s.State == "Starting" || len(s.Peers) == 0 {
			label := "没有可见的网络设备"
			if s.State == "Stopped" {
				label = "连接网络后显示设备"
			} else if s.State == "Starting" {
				label = "正在获取网络设备"
			}
			n.Text(label).Style(style.FontSize(12), style.FixedLineHeight(20), style.TextColor(style.Palette.TextMuted), style.Padding(18, 0, 18, 0), fadeStyle(160*time.Millisecond))
			return
		}
		for _, p := range s.Peers {
			p := p
			name := v.tailnetPeerName(p)
			if s.State != "Running" {
				p.Online = false
			}
			n.Column().Key(p.ID).Style(style.Width(style.Fill), fadeStyle(160*time.Millisecond)).Children(func() {
				row := configurationRowControl(6).Style(style.MinHeight(52), style.Padding(6, 0, 6, 0)).Label("查看 Tailnet 设备：" + name)
				row.Children(func() {
					n.Row().Style(style.Width(style.Fill), style.Gap(10), style.Align(style.Baseline)).Children(func() {
						font := n.Font{Family: t.Font, Size: 13, Weight: 400}
						inlineSymbol(v.tailnetPeerGlyph(p), name, font, 16, style.Palette.TextMuted)
						n.Column().Style(style.Grow(1), style.MinWidth(0)).Children(func() {
							n.Text(name).Style(style.FontSize(13), style.FixedLineHeight(20), style.SingleLine(true), style.Ellipsis("…")).TooltipTruncated()
							n.Text(p.Address).Style(style.FontSize(12), style.FixedLineHeight(20), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
						})
						label, color := "离线", style.Palette.TextMuted
						if p.Online {
							label, color = "在线", style.Palette.Success
						}
						if s.State != "Running" {
							label = "状态未知"
						}
						n.Row().Style(style.Gap(7), style.Align(style.Baseline)).Children(func() {
							statusDot(label, n.Font{Family: t.Font, Size: 12, Weight: 400}, color, false)
							n.Text(label).Style(style.FontSize(12), style.FixedLineHeight(20), style.TextColor(style.Palette.TextMuted))
							n.Text("· "+tailnetLatency(p, c.Now())).Style(style.FontSize(12), style.FixedLineHeight(20), style.TextColor(style.Palette.TextMuted))
						})
						animation := motionAnimation(260 * time.Millisecond)
						if n.Untrack(c.Preferences).ReduceMotion {
							animation.Duration = 0
						}
						inlineSymbolRotated(chevron, name, font, 14, style.Palette.TextMuted, animation, func() float32 {
							if expandedPeer.Get() == p.ID {
								return 0
							}
							return -90
						}).Style(style.MarginStart(12))
					})
				})
				row.OnClick(func() {
					if expandedPeer.Peek() == p.ID {
						u.peer = ""
						expandedPeer.Set("")
					} else {
						u.peer = p.ID
						expandedPeer.Set(p.ID)
					}
				})
				frame := n.Column().Key("detail").Style(style.Width(style.Fill), style.Overflow(style.Clip))
				animatedContentHeight(frame, func() bool { return expandedPeer.Get() == p.ID }, 260*time.Millisecond, func() {
					n.Column().Style(style.Width(style.Fill), style.Padding(0, 0, 12, 26)).Children(func() {
						tailnetPeerDetail("Tailnet 地址", func() {
							n.Row().Style(style.Gap(7), style.Align(style.Center)).Children(func() {
								n.Text(p.Address).Style(style.FontSize(12), style.FixedLineHeight(20), style.Y(inlineCenterOffset(p.Address, n.Font{Family: t.Font, Size: 12, Weight: 400}))).Selectable()
								tailnetCopyButton(p.Address, "复制 Tailnet 设备地址："+p.Name)
							})
						})
						for _, meta := range [][2]string{{"Tailnet 名称", p.Name}, {"连接路径", tailnetPathLabel(p, c.Now())}, {"往返延迟", tailnetLatency(p, c.Now())}, {"系统", p.OS}} {
							meta := meta
							tailnetPeerDetail(meta[0], func() {
								n.Text(meta[1]).Style(style.FontSize(12), style.FixedLineHeight(20), style.Y(inlineCenterOffset(meta[1], n.Font{Family: t.Font, Size: 12, Weight: 400}))).Selectable()
							})
						}
						if s.State == "Running" && p.Online && strings.EqualFold(p.OS, "macOS") && !v.tailnetPeerManaged(p.ID) {
							n.Row().Style(style.Width(style.Fill), style.Padding(6, 0, 0, 0)).Children(func() {
								configurationAction("添加到设备").Label("将 " + name + " 添加到设备").Style(style.MarginStart(-8)).OnClick(func() {
									v.dismissDeviceSetup()
									v.sshTarget = p.Address
									v.sshName = name
									v.sshTailnetPeer = p.ID
									v.sshCheck = sshEditing
									v.welcome = &welcomeFlow{step: welcomeSSH}
									v.bump(v.signals().devicesRev, v.signals().welcomeRev, v.signals().overlayRev)
									v.Sync()
								})
							})
						}
					})
				})
				deviceDivider()
			})
		}
	})
}

func (v *View) tailnetPeerManaged(peerID string) bool {
	if peerID == "" {
		return false
	}
	for _, connection := range v.Model.Connections {
		for _, route := range connection.Normalized().Routes {
			if route.SSH.TailnetPeer == peerID {
				return true
			}
		}
	}
	return false
}

func tailnetPeerDetail(label string, value func()) {
	c := n.Current()
	n.Row().Key(label).Style(style.Width(style.Fill), style.MinHeight(28), style.Gap(16), style.Align(style.Center)).Children(func() {
		n.Text(label).Style(style.Width(94), style.FontSize(12), style.FixedLineHeight(20), style.TextColor(style.Palette.TextMuted), style.Y(inlineCenterOffset(label, n.Font{Family: n.Untrack(c.Theme).Font, Size: 12, Weight: 400})))
		value()
	})
}

func tailnetPathLabel(p tailnet.Peer, now time.Time) string {
	path := "尚未确认"
	if m := p.Measurement; m != nil && !m.ObservedAt.IsZero() && !m.ObservedAt.After(now) {
		switch m.Path {
		case "direct":
			path = "直接连接"
		case "derp":
			path = "DERP 中继 · " + m.RegionName + " (" + m.Region + ")"
		case "peer-relay":
			path = "设备中继"
		}
		if !p.Online || now.Sub(m.ObservedAt) > 30*time.Second {
			path = "上次 · " + path
		}
	}
	return path
}

func tailnetStatus(s tailnet.Snapshot) string {
	switch s.State {
	case "Running":
		return "已连接"
	case "NeedsLogin":
		return "等待授权"
	case "NeedsMachineAuth":
		return "等待网络管理员批准"
	case "Stopped":
		return "已暂停"
	case "Starting":
		return "正在连接"
	case "Offline":
		if s.Error != "" {
			return "连接失败"
		}
		return "已断开"
	default:
		return "尚未加入"
	}
}
func tailnetLatency(p tailnet.Peer, now time.Time) string {
	m := p.Measurement
	if m == nil || m.ObservedAt.IsZero() || m.ObservedAt.After(now) || math.IsNaN(m.Milliseconds) || math.IsInf(m.Milliseconds, 0) || m.Milliseconds < 0 {
		return "尚未测量"
	}
	prefix := ""
	if !p.Online || now.Sub(m.ObservedAt) > 30*time.Second {
		prefix = "上次 "
	}
	return prefix + fmt.Sprintf("%.1f ms", m.Milliseconds)
}
func (v *View) connectionPeer(key string) (tailnet.Peer, bool) {
	for _, connection := range v.Model.Connections {
		if connection.ID != key {
			continue
		}
		ssh := connection.ActiveSSH()
		if state := v.deviceState(key); state != nil {
			matched := false
			for _, p := range state.Paths {
				if p.Phase == app.PathActive {
					for _, r := range connection.Normalized().Routes {
						if r.ID == p.ID {
							ssh = r.SSH
							matched = true
							break
						}
					}
					break
				}
			}
			if !matched && state.WorkerUnavailable() {
				for _, p := range state.Paths {
					if p.Phase == app.PathWorkerUnavailable {
						for _, r := range connection.Normalized().Routes {
							if r.ID == p.ID {
								ssh = r.SSH
								break
							}
						}
						break
					}
				}
			}
		}
		if ssh.TailnetPeer != "" {
			return v.tailnetPathPeer(ssh.TailnetPeer), true
		}
		return tailnet.Peer{}, false
	}
	return tailnet.Peer{}, false
}

func (v *View) tailnetPathPeer(id string) tailnet.Peer {
	for _, p := range v.Model.Tailnet.Peers {
		if p.ID == id {
			if v.Model.Tailnet.State != "Running" {
				p.Online = false
			}
			return p
		}
	}
	return tailnet.Peer{ID: id}
}

func (v *View) setupWorkerSSH(port int, info transport.WorkerInfo) transport.SSH {
	s := v.setupSSH(port)
	s.Worker = info.Worker
	s.StateDirectory = info.Directory
	return s
}
func setupWorkerSSHPointer(s transport.SSH) *transport.SSH { return &s }

func (v *View) tailnetPathDetails(peerID string) {
	c := n.Current()
	if peerID != "" {
		p := v.tailnetPathPeer(peerID)
		if p.Name != "" {
			deviceMeta("Tailnet 名称", p.Name)
		}
		deviceMeta("往返延迟", tailnetLatency(p, c.Now()))
		deviceMeta("连接路径", tailnetPathLabel(p, c.Now()))
	}

}

func (u *tailnetUI) authorizationURL(s tailnet.Snapshot) string {
	if !u.joining || !s.Authorizing || s.OperationID != u.joinID || s.OperationID == u.canceledID {
		return ""
	}
	return s.AuthURL
}

func (u *tailnetUI) pending(s tailnet.Snapshot) bool {
	return u.joining && (s.OperationID != u.joinID || s.Error == "" || s.Authorizing) && !(s.OperationID == u.joinID && s.State == "Running" && !s.Authorizing)
}

func (v *View) tailnetHeading(t *n.Theme, title string, compact bool) {
	size, line := float32(14), float32(20)
	if !compact {
		size, line = 20, 28
	}
	n.Row().Style(style.Width(style.Fill), style.MinHeight(line), style.Align(style.Baseline), style.Margin(0, 0, 12, 0)).Children(func() {
		n.Text(title).Style(style.FontSize(size), style.FontWeight(400), style.FixedLineHeight(line))
	})
}
