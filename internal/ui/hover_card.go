package ui

import (
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
)

var informationPopoverSurfaceStyle = s.Of(
	s.Padding(10),
	s.Radius(8),
	s.Background(colorRaised),
	s.BorderWidth(1),
	s.BorderColor(s.Palette.Border),
	s.Shadow(s.BoxShadow{X: 0, Y: 5, Blur: 18, Spread: 0, Color: s.RGBA(0, 0, 0, .14)}),
)

func informationPopoverSurface(panel n.Element, _ *n.Theme) n.Element {
	return panel.Style(informationPopoverSurfaceStyle)
}

var openInteractivePopups = n.NewSignal(0)

// trackPopupOpen keeps openInteractivePopups synchronized with an interactive
// popover or dialog's open signal so hover cards suppress themselves while any
// interactive popup is open.
func trackPopupOpen(open *n.Signal[bool]) {
	if open == nil {
		return
	}
	counted := false
	setCounted := func(on bool) {
		if on == counted {
			return
		}
		counted = on
		if on {
			openInteractivePopups.Set(openInteractivePopups.Peek() + 1)
		} else {
			openInteractivePopups.Set(max(0, openInteractivePopups.Peek()-1))
		}
	}
	setCounted(open.Peek())
	n.Watch(open.Get, func(on, _ bool) {
		setCounted(on)
	})
	n.OnCleanup(func() {
		setCounted(false)
	})
}

func beginPopupFrame() {}

func notePopupOpen() {}

func anyPopupOpen() bool {
	if c := n.Current(); c != nil && c.MenuOpen() {
		return true
	}
	return openInteractivePopups.Get() > 0
}

type hoverCardInput struct {
	triggerHovered bool
	triggerFocused bool
	panelHovered   bool
	panelFocused   bool
	popupOpen      bool
}

// hoverCard is interactive information, unlike a pass-through text hint.
// Hover never moves keyboard focus; crossing the gap keeps the card alive.
func hoverCard(trigger n.Element, hoverDelay time.Duration, build func(n.Element)) {
	c := n.Current()
	open := n.NewSignal(false)
	triggerHovered := n.NewSignal(false)
	panelHovered := n.NewSignal(false)
	panelFocusWithin := n.NewSignal(false)

	var dismissed bool
	var openCancel, closeCancel func()
	stopOpen := func() {
		if openCancel != nil {
			openCancel()
			openCancel = nil
		}
	}
	stopClose := func() {
		if closeCancel != nil {
			closeCancel()
			closeCancel = nil
		}
	}
	n.OnCleanup(func() {
		stopOpen()
		stopClose()
	})

	trigger.OnHover(func(in bool) {
		triggerHovered.Set(in)
	})

	// Detect explicit dismissal (Escape or outside click) while pointer remains inside.
	n.Watch(open.Get, func(on, was bool) {
		if was && !on && (triggerHovered.Peek() || trigger.FocusVisible()) {
			dismissed = true
			stopOpen()
		}
	})

	n.Watch(func() hoverCardInput {
		return hoverCardInput{
			triggerHovered: triggerHovered.Get(),
			triggerFocused: trigger.FocusVisible(),
			panelHovered:   panelHovered.Get(),
			panelFocused:   panelFocusWithin.Get(),
			popupOpen:      anyPopupOpen(),
		}
	}, func(in, _ hoverCardInput) {
		if in.popupOpen {
			stopOpen()
			stopClose()
			dismissed = true
			open.Set(false)
			return
		}
		inside := in.triggerHovered || in.triggerFocused || in.panelHovered || in.panelFocused
		if inside && !dismissed {
			stopClose()
			if open.Peek() || in.triggerFocused || hoverDelay <= 0 {
				stopOpen()
				open.Set(true)
			} else if openCancel == nil {
				bounds := trigger.Bounds()
				openCancel = c.After(hoverDelay, func() {
					openCancel = nil
					if dismissed || anyPopupOpen() {
						return
					}
					if !triggerHovered.Peek() && !trigger.FocusVisible() {
						return
					}
					// Scrolling can move the trigger while it is still under the pointer.
					if trigger.Bounds() != bounds {
						return
					}
					open.Set(true)
				})
			}
			return
		}
		if !inside {
			dismissed = false
			stopOpen()
			if open.Peek() && closeCancel == nil {
				closeCancel = c.After(180*time.Millisecond, func() {
					closeCancel = nil
					if !triggerHovered.Peek() && !trigger.FocusVisible() && !panelHovered.Peek() && !panelFocusWithin.Peek() {
						open.Set(false)
					}
				})
			}
		}
	})

	n.PopoverBase(trigger, open, func(panel n.Element) {
		panel.Style(popupMotionStyle())
		panel.OnHover(func(in bool) {
			panelHovered.Set(in)
		})
		n.Watch(panel.FocusWithin, func(in, _ bool) {
			panelFocusWithin.Set(in)
		})
		n.OnCleanup(func() {
			panelHovered.Set(false)
			panelFocusWithin.Set(false)
		})
		build(panel)
	})
}
