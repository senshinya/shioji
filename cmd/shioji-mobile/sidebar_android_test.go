package main

import (
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
)

func TestAndroidPadSidebarTabTargets(t *testing.T) {
	for _, zoom := range []float32{.84, mobileBaselineZoom, 1.68} {
		a := &mobileApp{mobileShared: newMobileShared(), model: app.NewModel()}
		a.preview, a.wide = true, true
		tester := ui.NewTester(func() { ui.Dynamic(a.padSidebarBar) }, 280, 140)
		tester.SetZoom(zoom)
		sig := a.signals()
		for _, selected := range []string{"会话", "设备", "设置", "设备"} {
			switch selected {
			case "设备":
				a.padSettingsPage = nil
				sig.padRoute.Set(padRouteDevices)
			case "设置":
				a.padSettingsPage = &mygo.Window{}
			}
			sig.padLayoutRev.Set(sig.padLayoutRev.Peek() + 1)
			tester.Frame()
			var previous ui.Rect
			for _, title := range []string{"会话", "设备", "设置", "新建会话"} {
				box, ok := tester.Find(title)
				if !ok || box.W < 47.9 || box.H < 47.9 || box.X < previous.X+previous.W || box.X+box.W > 280 {
					t.Fatalf("zoom %.2f, %s target %+v after %+v", zoom, title, box, previous)
				}
				if title != "新建会话" && (box.W > 70) != (title == selected) {
					t.Fatalf("zoom %.2f, selected %s, unexpected width for %s: %.1f", zoom, selected, title, box.W)
				}
				previous = box
			}
		}
	}
}
