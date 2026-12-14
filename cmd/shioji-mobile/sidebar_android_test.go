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

func TestLandscapePadTabMotion(t *testing.T) {
	for _, pane := range []string{"sidebar", "detail"} {
		t.Run(pane, func(t *testing.T) {
			a := &mobileApp{mobileShared: newMobileShared(), model: app.NewModel()}
			a.preview, a.wide, a.padLandscape = true, true, true
			a.padSelectedDeviceID = padDeviceTailnet
			a.Sync()
			view, label := a.landscapeSidebar, "设备"
			if pane == "detail" {
				view, label = a.padDetailView, "切换侧栏"
			}
			tt := ui.NewTester(view, 320, 640)
			defer tt.Close()
			tt.Advance(mobileTabDuration)
			a.signals().padRoute.Set(padRouteDevices)
			tt.Advance(64 * time.Millisecond)
			mid, visible := tt.Find(label)
			tt.Advance(mobileTabDuration)
			end, ok := tt.Find(label)
			if !visible || !ok {
				t.Fatalf("missing %s: %v", label, tt.Texts())
			}
			if pane == "sidebar" && !(mid.X > end.X && mid.X < 320) {
				t.Fatalf("sidebar should slide in: %+v → %+v", mid, end)
			}
			if pane == "detail" && mid.X != end.X {
				t.Fatalf("detail header moved: %+v → %+v", mid, end)
			}
		})
	}
}

func TestLandscapePadIdleSessionShowsHarnessIcon(t *testing.T) {
	a := &mobileApp{mobileShared: newMobileShared(), model: app.NewModel()}
	a.wide, a.padLandscape = true, true
	tt := ui.NewTester(func() {
		a.sessionRow(ui.NewStore(sessionListItem{
			key: "example", title: "检查会话", wide: true,
			marker: sessionListMarker{token: "openai"},
		}), func() {})
	}, 280, 60)
	defer tt.Close()
	tt.Advance(mobileTabDuration)
	img := tt.Image()
	// The 20 DIP marker slot starts after the 10 DIP row inset.
	ink := 0
	for y := 14; y < 34; y++ {
		for x := 10; x < 30; x++ {
			if img.RGBAAt(x, y) != img.RGBAAt(8, y) {
				ink++
			}
		}
	}
	if ink < 40 {
		t.Fatalf("missing idle session icon: %d ink pixels", ink)
	}
}

func TestLandscapePadSidebarReversalAndReducedMotion(t *testing.T) {
	a := &mobileApp{mobileShared: newMobileShared(), model: app.NewModel()}
	a.preview, a.wide, a.padLandscape = true, true, true
	a.Sync()
	tt := ui.NewTester(a.landscapeSidebar, 280, 640)
	defer tt.Close()
	tt.Advance(mobileTabDuration)
	route := a.signals().padRoute
	start, ok := tt.Find("搜索会话")
	if !ok {
		t.Fatal("missing session search")
	}
	route.Set(padRouteSettings)
	tt.Advance(64 * time.Millisecond)
	mid, ok := tt.Find("搜索会话")
	if !ok || mid.X >= start.X || tt.HasText("搜索设备") {
		t.Fatalf("direct jump to settings should slide sessions out and skip devices: %+v %v", mid, tt.Texts())
	}
	route.Set(padRouteSessions)
	tt.Render()
	if r, ok := tt.Find("搜索会话"); !ok || math.Abs(float64(r.X-mid.X)) > 1 {
		t.Fatalf("reversal jumped: %+v → %+v", mid, r)
	}
	tt.Advance(mobileTabDuration)
	if r, ok := tt.Find("搜索会话"); !ok || r.X != start.X || tt.HasText("搜索设置") {
		t.Fatalf("session list didn't return: %+v %v", r, tt.Texts())
	}
	tt.SetReduceMotion(true)
	route.Set(padRouteDevices)
	tt.Frame()
	if !tt.HasText("搜索设备") || tt.HasText("搜索会话") {
		t.Fatalf("reduced motion should swap immediately: %v", tt.Texts())
	}
}
