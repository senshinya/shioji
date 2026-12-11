package ui

import (
	"math"
	"time"

	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

func (v *View) ViewMenu() *mygo.MenuItem {
	zoom := func(steps int) func(*mygo.MenuItem, *mygo.Window) {
		return func(_ *mygo.MenuItem, window *mygo.Window) {
			if window != nil && window == v.nativeWindow {
				v.keyboardInterfaceZoom(steps)
				v.Sync()
			}
		}
	}
	// AppKit handles the View menu's key equivalents before the window.
	return &mygo.MenuItem{Role: mygo.RoleViewMenu, Submenu: []*mygo.MenuItem{
		{Role: mygo.RoleResetZoom, Click: zoom(0)},
		{Role: mygo.RoleZoomIn, Click: zoom(1)},
		{Role: mygo.RoleZoomOut, Click: zoom(-1)},
		mygo.Separator(),
		{Role: mygo.RoleToggleFullScreen},
	}}
}

// syncInterfaceZoom registers zoom shortcuts, reactive zoom/toast effects, and
// window-wide capture-phase scroll routing once when the root view mounts.
func (v *View) syncInterfaceZoom() {
	c := n.Current()
	sig := v.signals()

	n.Shortcut(n.Cmd, n.Key0, func() {
		v.keyboardInterfaceZoom(0)
		v.Sync()
	})
	n.Shortcut(n.Cmd, n.KeyEqual, func() {
		v.keyboardInterfaceZoom(1)
		v.Sync()
	})
	n.Shortcut(n.Cmd|n.Shift, n.KeyEqual, func() {
		v.keyboardInterfaceZoom(1)
		v.Sync()
	})
	n.Shortcut(n.Cmd, n.KeyMinus, func() {
		v.keyboardInterfaceZoom(-1)
		v.Sync()
	})

	n.Effect(func() {
		z := sig.appearanceSig.Get().InterfaceZoom
		if z <= 0 {
			z = 1
		}
		c.SetZoom(z)
	})

	n.Watch(sig.zoomToastSig.Get, func(msg, _ string) {
		if msg != "" {
			c.AddToast(n.Toast{ID: "interface-zoom", Title: msg, Timeout: 1500 * time.Millisecond})
			sig.zoomToastSig.Set("")
		}
	})

	c.OnScroll(func(ev n.ScrollEvent) bool {
		if ev.Precise {
			// Events use the last drawn frame's coordinates, even when
			// earlier callbacks have already changed the requested zoom.
			zoom := v.Model.Preferences.InterfaceZoom
			if zoom <= 0 {
				zoom = 1
			}
			ev.DY *= zoom
		}
		if fn := sig.imagePreviewScroll; fn != nil && fn(ev) {
			return true
		}
		if fn := sig.artideckScrollOwner; fn != nil && fn(ev) {
			return true
		}
		return v.interfaceScroll(ev)
	})
}

func (v *View) keyboardInterfaceZoom(steps int) {
	if steps == 0 {
		v.Model.Preferences.InterfaceZoom = 1
		v.interfaceZoomToast = true
		return
	}
	v.setInterfaceZoom(v.Model.Preferences.InterfaceZoom + float32(steps)*.05)
}

func (v *View) interfaceScroll(ev n.ScrollEvent) bool {
	if ev.Mods != n.Cmd || ev.DY == 0 {
		return false
	}
	// Consume inertia without letting it zoom after the fingers have lifted.
	if !ev.Momentum {
		v.setInterfaceZoom(v.Model.Preferences.InterfaceZoom * float32(math.Exp(float64(-ev.DY)*.0025)))
		v.Sync()
	}
	return true
}

func (v *View) setInterfaceZoom(zoom float32) {
	zoom = min(1.5, max(.75, zoom))
	if zoom != v.Model.Preferences.InterfaceZoom {
		v.Model.Preferences.InterfaceZoom = zoom
		v.interfaceZoomToast = true
	}
}
