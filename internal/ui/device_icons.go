package ui

import (
	"shioji/internal/app"
	"shioji/internal/tailnet"
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
)

var laptopDeviceIcon = svg("M4.2 2.75h11.6a1.2 1.2 0 0 1 1.2 1.2v9.3H3v-9.3a1.2 1.2 0 0 1 1.2-1.2ZM1.5 13.75h17l-1.2 2a1 1 0 0 1-.9.5H3.6a1 1 0 0 1-.9-.5Z")
var tabletDeviceIcon = svg("M3.35 3.25h13.3a1.6 1.6 0 0 1 1.6 1.6v10.3a1.6 1.6 0 0 1-1.6 1.6H3.35a1.6 1.6 0 0 1-1.6-1.6V4.85a1.6 1.6 0 0 1 1.6-1.6ZM3.75 9.8v.4")
var phoneDeviceIcon = svg("M8 2.75h4a2 2 0 0 1 2 2v10.5a2 2 0 0 1-2 2H8a2 2 0 0 1-2-2V4.75a2 2 0 0 1 2-2ZM8.5 4.75h3M8.5 15.25h3")
var serverDeviceIcon = svg("M3 3h14v6H3zM3 11h14v6H3zM6 6h.1M6 14h.1")

func deviceGlyph(icon app.DeviceIcon) *n.SVG {
	switch icon {
	case app.DeviceIconLaptop:
		return laptopDeviceIcon
	case app.DeviceIconTablet:
		return tabletDeviceIcon
	case app.DeviceIconPhone:
		return phoneDeviceIcon
	case app.DeviceIconServer:
		return serverDeviceIcon
	default:
		return monitor
	}
}

func (v *View) peerDevice(p tailnet.Peer) (app.DeviceConnection, bool) {
	for _, connection := range v.Model.Connections {
		for _, route := range connection.Normalized().Routes {
			if route.SSH.TailnetPeer == p.ID && p.ID != "" {
				return connection, true
			}
		}
	}
	return app.DeviceConnection{}, false
}

func (v *View) tailnetPeerName(p tailnet.Peer) string {
	if connection, ok := v.peerDevice(p); ok && connection.Name != "" {
		return connection.Name
	}
	return p.Name
}

func (v *View) tailnetPeerGlyph(p tailnet.Peer) *n.SVG {
	if connection, ok := v.peerDevice(p); ok && connection.Icon != app.DeviceIconAuto {
		return deviceGlyph(connection.Icon)
	}
	return deviceGlyph(app.DefaultDeviceIcon(p.OS))
}

func (v *View) deviceDefaultIcon(key string) app.DeviceIcon {
	if key == "" && v.sshTailnetPeer != "" {
		return app.DefaultDeviceIcon(v.tailnetPathPeer(v.sshTailnetPeer).OS)
	}
	for _, connection := range v.Model.Connections {
		if connection.ID == key {
			for _, route := range connection.Normalized().Routes {
				if route.SSH.TailnetPeer != "" {
					return app.DefaultDeviceIcon(v.tailnetPathPeer(route.SSH.TailnetPeer).OS)
				}
			}
		}
	}
	return app.DeviceIconMonitor
}

func (v *View) deviceGlyph(key string) *n.SVG {
	icon := v.Model.DeviceIconChoice(key)
	if icon == app.DeviceIconAuto {
		icon = v.deviceDefaultIcon(key)
	}
	return deviceGlyph(icon)
}

func (v *View) deviceIconPicker(t *n.Theme, key, label, reference string, font n.Font, selected, automatic app.DeviceIcon, choose func(app.DeviceIcon)) n.Element {
	icon := selected
	if icon == app.DeviceIconAuto {
		icon = automatic
	}
	trigger := control().Style(s.Width(28), s.Height(28)).Label(label).Children(func() {
		inlineSymbol(deviceGlyph(icon), reference, font, 16, s.Palette.TextMuted).Style(fadeStyle(120 * time.Millisecond))
	})
	menuKey := "device-icon:" + key
	openSig := v.menuOpenSignal(menuKey)
	trigger.OnClick(func() {
		openSig.Set(!openSig.Peek())
	})
	popover(trigger, openSig, func(panel n.Element) {
		panel.Style(
			s.Padding(4),
			s.Radius(9),
			s.Background(colorRaised),
			s.BorderWidth(1),
			s.BorderColor(s.Palette.Border),
			s.Shadow(s.BoxShadow{Y: 5, Blur: 18, Color: s.RGBA(0, 0, 0, .14)}),
		).Children(func() {
			n.Row().Style(s.Gap(4)).FocusGroup(n.Horizontal).Children(func() {
				for _, item := range []struct {
					kind app.DeviceIcon
					name string
				}{{app.DeviceIconMonitor, "显示器"}, {app.DeviceIconLaptop, "笔记本"}, {app.DeviceIconTablet, "平板"}, {app.DeviceIconPhone, "手机"}, {app.DeviceIconServer, "服务器"}} {
					item := item
					button := control().Style(s.Width(28), s.Height(28), s.Radius(5)).Label(item.name)
					if item.kind == icon {
						button.Style(s.Background(colorMenuSelection)).AutoFocus()
					}
					button.Children(func() {
						n.Icon(deviceGlyph(item.kind)).Style(s.Width(16), s.Height(16), s.TextColor(s.Palette.TextMuted))
					})
					button.OnClick(func() {
						choose(item.kind)
						openSig.Set(false)
						trigger.Focus()
						v.Sync()
					})
				}
			})
		})
	})
	return trigger
}

func (v *View) welcomeDeviceIcon(t *n.Theme, key, label string, showName bool) {
	f := v.setupFlow()
	selected, known := f.icon, key == "local"
	for _, connection := range v.Model.Connections {
		if connection.ID == key {
			known = true
		}
	}
	if known {
		selected = v.Model.DeviceIconChoice(key)
	}
	name := v.welcomeDeviceName(key)
	n.Row().Style(s.Gap(4), s.Align(s.Baseline)).Children(func() {
		v.deviceIconPicker(t, "welcome:"+label+":"+key, label, name, n.Font{Family: t.Font, Size: 12, Weight: 400}, selected, v.deviceDefaultIcon(key), func(icon app.DeviceIcon) {
			if known {
				if err := v.Model.SetDeviceIcon(key, icon); err != nil {
					f.error = err.Error()
				}
			} else {
				f.icon = icon
			}
			v.bump(v.signals().welcomeRev, v.signals().devicesRev)
			v.Sync()
		})
		if showName {
			n.Text(name).Style(s.FontSize(12), s.FixedLineHeight(20), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Ellipsis("…"), s.MaxWidth(240)).TooltipTruncated()
		}
	})
}
