//go:build ios || android

package main

import (
	"context"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/mobileclient"
	"shioji/internal/protocol"
)

func (a *mobileApp) openRelay(parent *mygo.Window, expected string, picker *draftWorkspacePicker) {
	root := a.splitRoot()
	type gateway struct {
		name string
		ep   mobileclient.Endpoint
	}
	var gateways []gateway
	for _, saved := range root.savedDevices.Devices {
		id := saved.Endpoint.DeviceID
		if id == "" || id == expected {
			continue
		}
		ep := saved.Endpoint
		if dev := root.poolDevice(id); dev != nil {
			ep = dev.activeEndpoint()
		}
		if ep.RelayID != "" {
			for _, other := range saved.Endpoints() {
				if other.RelayID == "" {
					ep = other
					break
				}
			}
		}
		if ep.RelayID == "" && ep.DeviceID == id && ep.Validate() == nil {
			gateways = append(gateways, gateway{mobileDeviceName(saved.Name, ep.Address), ep})
		}
	}
	var w *mygo.Window
	selected := ui.NewSignal(gateway{})
	target := ui.NewSignal(protocol.RelayTarget{})
	var targets []protocol.RelayTarget
	message := ui.NewSignal("")
	loading, busy := ui.NewSignal(false), ui.NewSignal(false)
	life, stop := context.WithCancel(context.Background())
	var pending context.CancelFunc
	serial := 0
	signer, err := root.identity()
	pool, route := root.sshPool, root.routeDial()
	load := func(g gateway) {
		if busy.Peek() {
			return
		}
		if pending != nil {
			pending()
		}
		serial++
		token := serial
		selected.Set(g)
		target.Set(protocol.RelayTarget{})
		targets = nil
		loading.Set(true)
		message.Set("")
		ctx, cancel := context.WithTimeout(life, 16*time.Second)
		pending = cancel
		go func() {
			defer cancel()
			list, err := pool.RelayTargets(ctx, g.ep, signer, route)
			a.post(func() {
				if life.Err() != nil || token != serial {
					return
				}
				loading.Set(false)
				if err != nil {
					message.Set(friendlyMobileError(err.Error()))
					return
				}
				for _, t := range list {
					if t.DeviceID != "" && t.DeviceID != g.ep.DeviceID && (expected == "" || t.DeviceID == expected) {
						targets = append(targets, t)
					}
				}
				if len(targets) == 0 {
					message.Set("请在中转设备上开启访问")
					return
				}
				target.Set(targets[0])
			})
		}()
	}
	submit := func() {
		g, t := selected.Peek(), target.Peek()
		if busy.Peek() || t.DeviceID == "" {
			return
		}
		busy.Set(true)
		message.Set("")
		ctx, cancel := context.WithTimeout(life, 20*time.Second)
		go func() {
			defer cancel()
			ep, err := pool.CheckRelay(ctx, g.ep, g.name, t, signer, route)
			a.post(func() {
				if life.Err() != nil || !a.pageCurrent(w) || picker != nil && !picker.current() {
					return
				}
				busy.Set(false)
				if err != nil {
					message.Set(friendlyMobileError(err.Error()))
					return
				}
				reason := acquirePage
				if picker != nil {
					reason = acquireBackground
				}
				dev, err := root.connectVerifiedDevice(ep, reason)
				if err != nil {
					message.Set(err.Error())
					return
				}
				root.refreshSessionCatalogs()
				root.refresh()
				if picker != nil {
					dev.workspaceForm(w, domain.Workspace{}, "常规", nil, picker)
					return
				}
				root.resetDeviceNavigation(func(err error) {
					if err == nil && !dev.closed && dev.endpoint.DeviceID == ep.DeviceID {
						dev.openDevice(root.devices)
					}
				})
			})
		}()
	}
	body := func() {
		mobilePageWithFooter(func() {
			ui.Dynamic(func() {
				g, t := selected.Get(), target.Get()
				from, to := g.name, t.Name
				if from == "" {
					from = "暂无可用设备"
				}
				if loading.Get() {
					to = "正在加载…"
				} else if to == "" {
					to = "暂无可用设备"
				}
				formChoice("中转设备", from, func(m *ui.Menu) {
					for _, other := range gateways {
						menuChoice(m, other.name, other.ep.DeviceID == g.ep.DeviceID, func() { load(other) })
					}
				}).Style(s.MinHeight(49)).IgnoreInput(busy.Get)
				formChoice("目标设备", to, func(m *ui.Menu) {
					for _, other := range targets {
						menuChoice(m, other.Name, other.DeviceID == t.DeviceID, func() { target.Set(other); message.Set("") })
					}
				}).Style(s.MinHeight(49)).IgnoreInput(busy.Get)
				if msg := message.Get(); msg != "" {
					mobileMessage(msg)
				}
			})
		}, func() {
			ui.Dynamic(func() {
				if busy.Get() {
					mobileMessage("正在连接…")
				} else if target.Get().DeviceID != "" {
					primaryAction("添加", submit)
				} else if !loading.Get() && selected.Get().ep.DeviceID != "" {
					primaryAction("重新检测", func() { load(selected.Peek()) })
				}
			})
		})
	}
	w = a.page("通过已有设备添加", func() {
		a.capturePost()
		if picker != nil {
			picker.header("通过已有设备添加", nil)
		}
		body()
	})
	w.OnClosed(stop)
	if picker != nil {
		picker.present(w)
	} else {
		a.pushNative(parent, w)
	}
	if err != nil {
		message.Set("无法读取设备身份")
	} else if len(gateways) == 0 {
		message.Set("请先连接中转设备")
	} else {
		load(gateways[0])
	}
}

func (a *mobileApp) relayScene(ep mobileclient.Endpoint) {
	first := "SSH"
	if ep.TailnetPeerID != "" {
		first = "Tailnet"
	}
	node := func(icon app.DeviceIcon, name string) {
		_, glyph := mobileDeviceIcon(icon)
		ui.Column().Style(s.Align(s.Center), s.Gap(6), s.Grow(1), s.Basis(0), s.MinWidth(0)).Children(func() {
			ui.Icon(glyph).Style(s.Width(30), s.Height(30), s.TextColor(mobilePalette.secondary))
			oneLine(name, 12, mobilePalette.secondary).Style(s.MaxWidth(s.Fill))
		})
	}
	c := ui.Current()
	expanded := ui.NewSignal(0)
	leg := func(number int, title, name string) {
		ui.ButtonBase().Label(title).Style(s.Width(54), s.MinHeight(mobileTapSize), s.Justify(s.Center), s.Align(s.Center)).OnClick(func() {
			if expanded.Peek() == number {
				expanded.Set(0)
			} else {
				expanded.Set(number)
			}
		}).Children(func() {
			ui.Column().Style(s.Width(54), s.Align(s.Center), s.Gap(5)).Children(func() {
				oneLine(name, 11, mobilePalette.secondary)
				ui.Row().Style(s.Width(s.Fill), s.Height(1), s.Background(mobilePalette.secondary))
			})
		})
	}
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Padding(16, 0)).Label("设备连接图").Children(func() {
		node(app.DeviceIconPhone, "本机")
		leg(1, "本机到中转设备", first)
		node(app.DeviceIconLaptop, ep.RelayName)
		leg(2, "中转设备到目标设备", "SSH")
		node(app.DeviceIconServer, a.deviceName())
	})
	ui.DynamicOn(expanded.Get, func(part int) {
		switch part {
		case 1:
			devicePathRow("连接", "本机 → "+ep.RelayName)
			devicePathRow("连接方式", first)
			if via := a.poolDevice(ep.RelayID); via != nil {
				ui.DynamicOn(func() string {
					via.signals().timingRev.Get()
					live := via.activeEndpoint()
					if live.RelayID != "" || live.User != ep.User || live.Address != ep.Address || live.TailnetPeerID != ep.TailnetPeerID {
						return ""
					}
					return via.deviceRouteDisplay(live, via.activeDeviceTiming(live.RouteID()), via.model.Connected, c.Now()).latency
				}, func(value string) {
					if value != "" {
						devicePathRow("到中转设备", value)
					}
				})
			}
		case 2:
			devicePathRow("连接", ep.RelayName+" → "+a.deviceName())
			devicePathRow("登录设备", ep.RelayName)
			devicePathRow("连接方式", "SSH")
		}
	})
}
