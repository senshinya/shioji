package ui

import (
	"testing"

	"github.com/egoist/mygo/internal/platform"
	"github.com/egoist/mygo/style"
)

func TestWindowScrollCapturePrecedesChildHandlersAndExpires(t *testing.T) {
	capture := NewSignal(true)
	children := 0
	tt := NewTester(func() {
		Show(capture.Get, func() {
			Current().OnScroll(func(ev ScrollEvent) bool { return ev.Mods == Cmd })
		})
		Box().Style(style.Width(style.Fill), style.Height(style.Fill)).OnScroll(func(ev ScrollEvent) bool {
			children++
			return true
		})
	}, 400, 300)
	scroll := func(mods Modifiers) {
		tt.e.event(platform.SurfaceEvent{Kind: platform.PointerScroll, X: 100, Y: 100, DY: 40, Mods: platform.Modifiers(mods)})
	}
	scroll(Cmd)
	if children != 0 {
		t.Fatal("captured zoom gesture reached the child scroller")
	}
	scroll(0)
	if children != 1 {
		t.Fatal("ordinary scrolling was swallowed")
	}
	capture.Set(false)
	tt.Frame()
	scroll(Cmd)
	if children != 2 {
		t.Fatal("removed window handler still intercepts events")
	}
}
