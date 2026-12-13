package main

import (
	"bytes"
	"context"
	"encoding/json"
	"image/png"
	"net"
	"os"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"
	"tailscale.com/net/netmon"
)

var androidTablet atomic.Bool

func isTablet() bool      { return androidTablet.Load() }
func supportsSplit() bool { return true }
func mobileHostname() string {
	if isTablet() {
		return "shioji-android-pad"
	}
	return "shioji-android"
}

func previewArgument() string {
	// The Android host only accepts mygo.env in debuggable builds.
	return os.Getenv("SHIOJI_PREVIEW")
}

func readMobileThumbnail(path string) (*ui.Bitmap, error) {
	var data []byte
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := uikit.Call(ctx, "thumbnail", map[string]string{"path": path}, &data); err != nil {
		return nil, err
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	return ui.NewBitmap(img), nil
}

type androidNetwork struct {
	Sequence       uint64
	Route, Gateway string
	Interfaces     []struct {
		Name       string
		Index, MTU int
		Addresses  []string
	}
}

var networkSnapshot atomic.Pointer[androidNetwork]

func androidInterfaces() ([]netmon.Interface, error) {
	var result []netmon.Interface
	if s := networkSnapshot.Load(); s != nil {
		for _, i := range s.Interfaces {
			iface := netmon.Interface{Interface: &net.Interface{Name: i.Name, Index: i.Index, MTU: i.MTU, Flags: net.FlagUp | net.FlagRunning | net.FlagMulticast}}
			for _, cidr := range i.Addresses {
				ip, prefix, err := net.ParseCIDR(cidr)
				if err == nil {
					prefix.IP = ip
					iface.AltAddrs = append(iface.AltAddrs, prefix)
				}
			}
			if len(iface.AltAddrs) > 0 {
				result = append(result, iface)
			}
		}
	}
	if len(result) > 0 {
		return result, nil
	}
	// UDP connect picks a source address without sending a packet.
	for index, endpoint := range []string{"192.0.2.1:53", "[2001:db8::1]:53"} {
		conn, err := net.Dial("udp", endpoint)
		if err != nil {
			continue
		}
		ip := conn.LocalAddr().(*net.UDPAddr).IP
		conn.Close()
		bits := 128
		if ip.To4() != nil {
			bits = 32
		}
		result = append(result, netmon.Interface{Interface: &net.Interface{Index: index + 1, Name: []string{"default4", "default6"}[index], Flags: net.FlagUp | net.FlagRunning}, AltAddrs: []net.Addr{&net.IPNet{IP: ip, Mask: net.CIDRMask(bits, bits)}}})
	}
	return result, nil
}

func preparePlatform(a *mobileApp) {
	uikit.On("windowClass", func(raw []byte) {
		var width int
		if json.Unmarshal(raw, &width) == nil {
			androidTablet.Store(width >= 600)
		}
	})
	if a.preview {
		return
	}
	netmon.RegisterInterfaceGetter(androidInterfaces)
	uikit.On("networkSnapshot", func(raw []byte) {
		var s androidNetwork
		if json.Unmarshal(raw, &s) != nil {
			return
		}
		if prev := networkSnapshot.Load(); prev != nil && prev.Sequence >= s.Sequence {
			return
		}
		networkSnapshot.Store(&s)
		netmon.UpdateLastKnownDefaultRouteInterface(s.Route)
		netmon.UpdateLastKnownDefaultGateway(s.Gateway)
		if node := a.tailnetNode; node != nil {
			if mobileAppBackgrounded.Load() {
				a.networkPathDirty = true
				return
			}
			go node.WakeNetwork()
		}
	})
	a.callUIKit("watchNetwork", nil, nil)
}

func mobileDeviceLabel() string {
	if isTablet() {
		return "Shioji Android Pad"
	}
	return "Shioji Android"
}

// Send template icons once. Scrolling updates carry only the symbol key.
func addPlatformIcons(args map[string]any) {
	icons := map[string]*ui.SVG{
		"square.and.pencil": composeSymbol, "terminal": terminalSymbol, "gearshape": gearSymbol,
		"square.and.arrow.down": downloadSymbol, "arrow.uturn.backward": undoSymbol,
		"archivebox": mobileSymbol(`<rect x="3" y="3" width="18" height="5" rx="1"/><path d="M5 8v12h14V8M10 12h4"/>`),
		"pin":        mobileSymbol(`<path d="m15 3 6 6-4 1-4 5-1 4-7-7 4-1 5-4zM8 16l-5 5"/>`),
		"pin.slash":  mobileSymbol(`<path d="M3 3l18 18M14 7l1-4 6 6-4 1M8 12l-3 1 6 6 1-3M8 16l-5 5"/>`),
		"bell.slash": bellOffSymbol, "bell": mobileSymbol(`<path d="M5 16h14l-2-4V9a5 5 0 0 0-10 0v3zM10 19a2 2 0 0 0 4 0"/>`),
		"trash": trashSymbol, "arrow.up.circle": sendSymbol, "pencil": pencilSymbol, "arrow.up": upSymbol,
		"arrow.down": downSymbol, "checkmark.circle": checkSymbol, "minus.circle": mobileSymbol(`<circle cx="12" cy="12" r="9"/><path d="M8 12h8"/>`),
		"rectangle.split.2x1": panelSymbol, "ellipsis.circle": moreSymbol,
	}
	png := make(map[string][]byte, len(icons))
	for name, icon := range icons {
		png[name] = toolbarImage(icon)
	}
	args["icons"] = png
}
