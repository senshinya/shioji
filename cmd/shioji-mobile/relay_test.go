//go:build ios || android

package main

import (
	"github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/mobileclient"
	"testing"
	"time"
)

func TestRelayMobileDevice(t *testing.T) {
	a := &mobileApp{mobileShared: newMobileShared(), model: app.NewModel()}
	a.preview = true
	a.endpoint = mobileclient.Endpoint{Address: "mbp.test:22", DeviceID: "box", RelayID: "mac", RelayName: "MBP at Work", TargetName: "Devbox", TailnetPeerID: "peer"}
	a.savedDevices.Devices = []savedMobileDevice{{Endpoint: a.endpoint, Name: "Devbox"}}
	a.model.Connected = true
	a.model.DevicePaths = []app.DevicePathStatus{{ID: a.endpoint.RouteID(), Phase: app.PathActive, Timing: &app.DeviceTiming{Milliseconds: 38, ObservedAt: time.Now()}}}
	a.Sync()
	for _, width := range []float32{390, 760} {
		tester := ui.NewTester(func() { a.drawDeviceDetailBody(nil) }, width, 1000)
		tester.Frame()
		if !tester.HasText("经 MBP at Work") || !tester.HasText("38 ms") || tester.HasText("远程终端") || tester.HasText("mbp.test") {
			t.Error(tester.Texts())
		}
		for _, leg := range []string{"本机到中转设备", "中转设备到目标设备"} {
			if err := tester.Click(leg); err != nil {
				t.Fatal(err)
			}
			tester.Frame()
			if !tester.HasText("连接方式") {
				t.Fatal(tester.Texts())
			}
		}
		tester.Close()
	}
}
