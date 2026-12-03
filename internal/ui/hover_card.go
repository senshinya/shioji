package ui

import (
	"time"

	n "github.com/egoist/mygo/ui"
)

type hoverCardState struct {
	Open, Dismissed bool
	LastInside      time.Time
	HoverSince      time.Time
	HoverBounds     n.Rect
}

func informationPopoverSurface(panel n.Element, t *n.Theme) n.Element {
	return panel.Padding(10).Radius(8).Background(raised(t)).Border(1, t.Border).
		Shadow(0, 5, 18, 0, n.RGBA(0, 0, 0, .14))
}

// hoverCard is interactive information, unlike a pass-through text hint.
// Hover never moves keyboard focus; crossing the gap keeps the card alive.
func hoverCard(c *n.Context, trigger n.Element, hoverDelay time.Duration, build func(n.Element)) n.Element {
	s := n.Local(trigger, "hover-card", func() hoverCardState { return hoverCardState{LastInside: c.Now()} })
	focused := trigger.FocusVisible()
	inside := trigger.Hovered() || focused
	now := c.Now()
	if c.MenuOpen() {
		s.Open = false
		s.Dismissed = true
	}
	if inside && !s.Dismissed {
		if s.Open || focused || hoverDelay == 0 {
			s.Open = true
			s.LastInside = now
		} else {
			// Scrolling can move the trigger while it is still under the pointer.
			bounds := trigger.Bounds()
			if s.HoverSince.IsZero() || s.HoverBounds != bounds {
				s.HoverSince = now
				s.HoverBounds = bounds
			}
			if wait := hoverDelay - now.Sub(s.HoverSince); wait > 0 {
				c.After(wait)
			} else {
				s.Open = true
				s.LastInside = now
			}
		}
	} else {
		s.HoverSince = time.Time{}
	}
	panel := n.PopoverBase(c, trigger, &s.Open, func(panel n.Element) { panel.Transition(popupMotion(c)); build(panel) })
	if panel.Valid() {
		if panel.Hovered() || panel.FocusWithin() {
			inside = true
			s.LastInside = now
		}
		if panel.Dismissed() {
			s.Dismissed = true
			s.HoverSince = time.Time{}
		}
	}
	if !inside {
		s.Dismissed = false
		if s.Open {
			wait := 180*time.Millisecond - now.Sub(s.LastInside)
			if wait <= 0 {
				s.Open = false
				c.AnimationFrame()
			} else {
				c.After(wait)
			}
		}
	}
	return panel
}
