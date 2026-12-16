//go:build ios || android

package main

import (
	"errors"
	"net"
	"slices"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/mobileclient"
)

var mobileDeviceIcons = []struct {
	id   app.DeviceIcon
	name string
	icon *ui.SVG
}{
	{app.DeviceIconAuto, "自动", deviceSymbol},
	{app.DeviceIconMonitor, "显示器", deviceSymbol},
	{app.DeviceIconLaptop, "笔记本", mobileSymbol(`<rect x="4" y="4" width="16" height="12" rx="2"/><path d="m4 16-2 4h20l-2-4M10 17h4"/>`)},
	{app.DeviceIconTablet, "平板", mobileSymbol(`<rect x="2" y="5" width="20" height="14" rx="2"/><path d="M6 11v2"/>`)},
	{app.DeviceIconPhone, "手机", mobileSymbol(`<rect x="7" y="2" width="10" height="20" rx="2"/><path d="M11 5h2m-2 14h2"/>`)},
	{app.DeviceIconServer, "服务器", serverSymbol},
}

func mobileDeviceIcon(icon app.DeviceIcon) (string, *ui.SVG) {
	for _, choice := range mobileDeviceIcons {
		if choice.id == icon {
			return choice.name, choice.icon
		}
	}
	return mobileDeviceIcons[0].name, mobileDeviceIcons[0].icon
}

func (a *mobileApp) deviceLabel(id, address string) string {
	return mobileDeviceName(a.splitRoot().savedDevice(id).Name, address)
}

func mobileDeviceName(name, address string) string {
	if name != "" {
		return name
	}
	host := deviceHost(mobileclient.Endpoint{Address: address})
	if ip, _, _ := strings.Cut(strings.Trim(host, "[]"), "%"); host == "" || net.ParseIP(ip) != nil {
		return "Mac"
	}
	return host
}

var mobileSymbolMenuIcons = map[*ui.SVG]*mygo.MenuIcon{}

func mobileMenuIcon(glyph *ui.SVG) *mygo.MenuIcon {
	if glyph == nil {
		return nil
	}
	if icon := mobileSymbolMenuIcons[glyph]; icon != nil {
		return icon
	}
	icon, _ := mygo.NewMenuIcon(nativeIconImage(glyph, 16), true)
	mobileSymbolMenuIcons[glyph] = icon
	return icon
}

func mobileDeviceMenuIcon(kind app.DeviceIcon) *mygo.MenuIcon {
	_, glyph := mobileDeviceIcon(kind)
	return mobileMenuIcon(glyph)
}
func (a *mobileApp) openDeviceAppearance(parent *mygo.Window, deviceID string) {
	root := a.splitRoot()
	entry := root.savedDevice(deviceID)
	if entry.Endpoint.DeviceID != deviceID || deviceID == "" {
		return
	}
	nameSig := ui.NewSignal(entry.Name)
	icon := entry.Icon
	if !icon.Valid() {
		icon = app.DeviceIconAuto
	}
	iconSig := ui.NewSignal(icon)
	messageSig := ui.NewSignal("")
	var w *mygo.Window
	var input *ui.TextInputElement
	save := func() {
		if (input != nil && input.Composing()) || a.endpoint.DeviceID != deviceID || !a.pageCurrent(parent) || !a.pageCurrent(w) {
			return
		}
		if err := root.saveDeviceAppearance(deviceID, nameSig.Get(), iconSig.Get()); err != nil {
			messageSig.Set("无法保存设备外观 · " + err.Error())
			return
		}
		parent.SetTitle(a.deviceName())
		root.updateChatHeader()
		root.refresh()
		w.Pop()
	}
	w = a.page("编辑设备", func() {
		mobilePageBody(func() {
			formRow("显示名称", func() {
				input = formInput("设备显示名称", deviceHost(entry.Endpoint), nameSig).CommitOnBlur()
			}).Key("device-appearance-name")
			formRow("设备图标", func() {
				ui.Dynamic(func() {
					currentIcon := iconSig.Get()
					iconName, glyph := mobileDeviceIcon(currentIcon)
					iconAction(iconName, "设备图标", glyph, inlineIconSize, pickerSymbol, pickerIconSize, bodyTextSize, 400, nil).
						Style(s.Padding(0, 0, 0, 0), s.MaxWidth(s.Percent(62))).Value(iconName).Menu(func(m *ui.Menu) {
						for _, choice := range mobileDeviceIcons {
							choiceID := choice.id
							m.Item(choice.name).Icon(mobileDeviceMenuIcon(choiceID)).Checked(choiceID == currentIcon).OnClick(func() {
								iconSig.Set(choiceID)
							})
						}
					})
				})
			}).Key("device-appearance-icon")
			ui.Show(func() bool { return messageSig.Get() != "" }, func() {
				labelDyn(messageSig.Get, captionTextSize, mobilePalette.warning).Role(ui.RoleStatus).Style(s.Padding(6, 0, 0))
			})
			ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(10), s.Padding(16, 0, 0)).Children(func() {
				secondaryAction("取消", w.Pop).Style(s.MinWidth(80)).Key("device-appearance-cancel")
				primaryAction("确认", save).Style(s.MinWidth(80)).Key("device-appearance-confirm")
			})
		})
	})
	a.pushNative(parent, w)
}

func (a *mobileApp) saveDeviceAppearance(deviceID, name string, icon app.DeviceIcon) error {
	next := a.savedDevices
	for i, device := range next.Devices {
		if device.Endpoint.DeviceID != deviceID {
			continue
		}
		updated, err := device.WithAppearance(name, icon)
		if err != nil {
			return err
		}
		if updated.Name == device.Name && updated.Icon == device.Icon {
			return nil
		}
		next.Devices = slices.Clone(next.Devices)
		next.Devices[i] = updated
		if a.preview {
			a.savedDevices = next
			return nil
		}
		return a.saveDeviceRegistry(next)
	}
	return errors.New("该设备已移除")
}
