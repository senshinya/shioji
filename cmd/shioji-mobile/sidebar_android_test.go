package main

import (
	"math"
	"testing"
	"time"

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
			tester.Advance(mobileTabDuration)
			var previous ui.Rect
			for _, title := range []string{"会话", "设备", "设置", "新建会话"} {
				box, ok := tester.Find(title)
				if !ok || box.W < 47.9 || box.H < 47.9 || box.X+0.001 < previous.X+previous.W || box.X+box.W > 280.001 {
					t.Fatalf("zoom %.2f, %s target %+v after %+v", zoom, title, box, previous)
				}
				// The 56 dp compose circle and the tabs inside the 4 dp
				// capsule inset share a centerline at every content zoom.
				if math.Abs(float64(box.Y+box.H/2-40)) > .5 {
					t.Fatalf("zoom %.2f, %s off center: %+v", zoom, title, box)
				}
				if title == "新建会话" {
					if math.Abs(float64(box.W-56)) > .5 || math.Abs(float64(box.H-56)) > .5 {
						t.Fatalf("zoom %.2f, compose circle %+v", zoom, box)
					}
				} else {
					want := float32(48)
					if title == selected {
						want += 2*14 + 6
					}
					if math.Abs(float64(box.H-48)) > .5 || math.Abs(float64(box.W-want)) > .5 {
						t.Fatalf("zoom %.2f, selected %s, unexpected target for %s: %+v", zoom, selected, title, box)
					}
				}
				previous = box
			}
		}
	}
}

func TestPadTabsMoveThroughIntermediateWidths(t *testing.T) {
	a := &mobileApp{mobileShared: newMobileShared(), model: app.NewModel()}
	a.preview, a.wide = true, true
	tester := ui.NewTester(a.padSidebarBar, 304, 140)
	tester.Frame()
	width := func() float32 {
		r, ok := tester.Find("设备")
		if !ok {
			t.Fatal("missing devices tab")
		}
		return r.W
	}
	before := width()
	a.signals().padRoute.Set(padRouteDevices)
	tester.Advance(64 * time.Millisecond)
	mid := width()
	tester.Advance(mobileTabDuration)
	after := width()
	if !(before < mid && mid < after) {
		t.Fatalf("tab jumped instead of moving: %g → %g → %g", before, mid, after)
	}
}

func TestAndroidLandscapePadDockFollowsInlineRoutes(t *testing.T) {
	a := &mobileApp{mobileShared: newMobileShared(), model: app.NewModel()}
	a.preview, a.wide, a.padLandscape = true, true, true
	tester := ui.NewTester(a.padSidebarBar, 280, 640)
	for _, zoom := range []float32{.84, mobileBaselineZoom, 1.68} {
		tester.SetZoom(zoom)
		tester.Frame()
		for _, selection := range []struct{ route, label string }{
			{padRouteSessions, "会话"}, {padRouteDevices, "设备"}, {padRouteSettings, "设置"}, {padRouteSessions, "会话"},
		} {
			a.signals().padRoute.Set(selection.route)
			tester.Advance(mobileTabDuration)
			for _, title := range []string{"会话", "设备", "设置"} {
				r, ok := tester.Find(title)
				width := float32(48)
				if title == selection.label {
					width += 34
				}
				if !ok || math.Abs(float64(r.W-width)) > .5 || math.Abs(float64(r.Y+r.H/2-596)) > .5 {
					t.Fatalf("%s selected: %s at %+v", selection.label, title, r)
				}
			}
		}
	}
}
