package ui

import "github.com/egoist/mygo/internal/platform"

func (f *fingers) touchBackPolicyEvent(ev platform.SurfaceEvent) bool {
	policy := f.touchBackPolicy(float32(ev.X), float32(ev.Y))
	if ev.BackPolicy != nil {
		*ev.BackPolicy = policy
	}
	return policy != platform.TouchBackAllow
}

// touchBackPolicy reports how strongly a touch at content point x, y claims
// horizontal gestures against the system's interactive back-navigation gesture.
// It inspects current layout and touch state without mutating anything.
func (f *fingers) touchBackPolicy(x, y float32) int {
	// Active or targeted text selection handles always claim the gesture,
	// even when a handle sits near the left edge of the screen.
	if f.tx.held != handleNone || f.handleAt(x, y) != handleNone {
		return platform.TouchBackClaimAll
	}
	// An active long-press or drag already owns the finger.
	if f.t.down && (f.t.longPressed || f.e.gesture != nil) {
		return platform.TouchBackClaimAll
	}
	e := f.e
	policy := platform.TouchBackAllow
	for id := e.deepHit(Point{x, y}); id != 0; id = e.n(id).parent {
		n := e.n(id)
		if n.kind == kindGroup || n.flags&flagDisabled != 0 {
			continue
		}
		// Editable text inputs own horizontal drags for selection/caret editing.
		if n.flags&flagTextInput != 0 {
			return platform.TouchBackClaimAll
		}
		xe := e.ext[id]
		if xe != nil {
			// Horizontal draggables and sliders own horizontal drags.
			if xe.touch != nil && xe.touch.drags&panX != 0 {
				return platform.TouchBackClaimAll
			}
			if xe.onPointer != nil && (xe.touch == nil || xe.touch.drags == 0) && !f.isReadOnlySelectableNode(id, xe) && n.w >= n.h {
				return platform.TouchBackClaimAll
			}
			// Horizontally scrollable content (e.g. markdown tables, code blocks):
			// once scrolled away from the leading edge (or overscrolling/flinging),
			// dragging back left-to-right must scroll the container rather than pop
			// the navigation stack, even from the left edge. At scrollX == 0, still
			// claim non-edge horizontal drags so full-screen content pop (iOS 26+)
			// does not steal table gestures while preserving standard left-edge back.
			if _, h := f.scrollsAlong(id); h {
				overX := float32(0)
				if o := f.overOf(id); o != nil {
					overX = o.raw[0]
				}
				flingingX := f.fl.on && f.fl.target == id && f.fl.vx != 0
				if xe.scrollX > 0.5 || overX != 0 || flingingX {
					return platform.TouchBackClaimAll
				}
				if policy < platform.TouchBackClaimContent {
					policy = platform.TouchBackClaimContent
				}
			}
		}
	}
	if policy < platform.TouchBackWatch && f.longPressTarget(x, y) != 0 {
		return platform.TouchBackWatch
	}
	return policy
}
