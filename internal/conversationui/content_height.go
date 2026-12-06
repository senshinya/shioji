package conversationui

import (
	"math"
	"time"

	n "github.com/egoist/mygo/ui"
)

// TranscriptFollowAnimation preserves velocity as the measured tail grows.
// A 360ms critically damped spring carries momentum smoothly across typical
// streaming line-wrap intervals instead of braking to a stop between lines.
var TranscriptFollowAnimation = n.Animation{Spring: n.SpringOptions{Duration: 360 * time.Millisecond}}

// TranscriptScrollable reports whether the transcript list currently overflows
// its viewport so ListState.FollowAnimation can own vertical scroll motion.
func TranscriptScrollable(list *n.ListState) bool {
	if list == nil {
		return false
	}
	before, after := list.ScrollEdges()
	return before > .5 || after > .5
}

// ContentHeightPending reports whether frame is currently mid-transition under
// AnimatedContentHeight and has not yet caught up to its measured natural height.
func ContentHeightPending(frame n.Element) bool {
	flowing := n.Local(frame, "natural-flow", func() bool { return false })
	if *flowing {
		return false
	}
	natural := n.Local(frame, "natural-height", func() float32 { return 0 })
	previous := n.Local(frame, "reported-height", func() float32 { return -1 })
	if *natural <= 0 || *previous < 0 {
		return false
	}
	return !frame.Settled("height") || math.Abs(float64(*natural-*previous)) > .5
}

// SyncAnimatedContentHeight primes AnimatedContentHeight's tracked height when
// an external handoff directly drives frame height on the same element.
func SyncAnimatedContentHeight(frame n.Element, height, naturalHeight float32) {
	natural := n.Local(frame, "natural-height", func() float32 { return naturalHeight })
	previous := n.Local(frame, "reported-height", func() float32 { return height })
	flowing := n.Local(frame, "natural-flow", func() bool { return false })
	*natural = naturalHeight
	*previous = height
	*flowing = false
	frame.Jump("height", height)
}

// AnimatedContentHeight eases the actual layout height. Live replies enter from zero; history and virtual-row remounts establish
// their measured baseline without replaying the content's entrance.
func AnimatedContentHeight(c *n.Context, frame n.Element, visible, initiallyVisible bool, duration time.Duration, build func() float32) float32 {
	var animation *n.Animation
	if duration > 0 {
		a := n.Animation{Duration: duration, Ease: n.EaseOut}
		animation = &a
	}
	return AnimatedContentHeightWith(c, frame, visible, initiallyVisible, animation, build)
}

// AnimatedContentHeightWith eases the actual layout height using animation.
// A nil animation (or Reduce Motion) keeps visible content in natural flow.
func AnimatedContentHeightWith(c *n.Context, frame n.Element, visible, initiallyVisible bool, animation *n.Animation, build func() float32) float32 {
	natural := n.Local(frame, "natural-height", func() float32 { return 0 })
	baseline := n.Local(frame, "initially-visible", func() bool { return initiallyVisible })
	probing := n.Local(frame, "probe-empty", func() bool { return false })
	childOffset := n.Local(frame, "child-offset", func() float32 { return 0 })
	previous := n.Local(frame, "reported-height", func() float32 { return -1 })
	flowing := n.Local(frame, "natural-flow", func() bool { return false })
	lastWidth := n.Local(frame, "natural-width", func() float32 { return -1 })
	buildSeq := n.Local(frame, "build-seq", func() uint64 { return 0 })
	paintedSeq := n.Local(frame, "painted-seq", func() uint64 { return 0 })
	wasFlowing := *flowing
	wasCulled := *buildSeq > 0 && *paintedSeq < *buildSeq
	*buildSeq++
	seq := *buildSeq
	// If the previous frame laid out in natural flow, sync the live height
	// before starting any height transition (such as collapsing to zero).
	if wasFlowing {
		if lb := frame.LayoutBounds(); lb.H > 0 {
			*natural = lb.H
			*lastWidth = lb.W
			frame.Jump("height", lb.H)
			*previous = lb.H
		}
	}
	// Visible non-animated content (such as settled replies, scrollable live
	// replies owned by ListState.FollowAnimation, or Reduce Motion) stays in
	// normal flow so container width changes and streaming lines reflow on the
	// same layout pass without 1-frame clipping, blank gaps, or culled-DrawOver deadlocks.
	if visible && (animation == nil || c.Preferences().ReduceMotion) {
		*flowing = true
		*probing = false
		*childOffset = 0
		n.Inert(frame, false)
		childDelta := float32(0)
		frame.Children(func() {
			content := n.Column(c.Key("natural-content")).FillWidth().Shrink(0)
			content.DrawOver(func(_ *n.Painter, r n.Rect) {
				*natural = r.H
				*lastWidth = r.W
				*paintedSeq = seq
			})
			content.Children(func() { childDelta = build() })
			if lb := content.LayoutBounds(); lb.H > 0 {
				*natural = lb.H
				*lastWidth = lb.W
				frame.Jump("height", lb.H)
			}
		})
		if *natural > 0 {
			*previous = *natural
		}
		return childDelta
	}
	*flowing = false
	// Fold accumulated child deltas back into the channel only once the parent's
	// own height ease is idle or collapsing, so child height animations never
	// interrupt an in-flight parent transition.
	if *childOffset != 0 && (!visible || frame.Settled("height")) {
		*natural = max(0, *natural+*childOffset)
		if *previous >= 0 {
			frame.Jump("height", *previous)
		}
		*childOffset = 0
	}
	target := float32(0)
	if visible {
		target = *natural
	}
	var baseShown float32
	if animation == nil {
		baseShown = frame.Jump("height", target)
	} else {
		baseShown = frame.AnimateTo("height", target, *animation)
	}
	shown := max(0, baseShown+*childOffset)
	if !visible || *natural > 0 || *childOffset > 0 || !*baseline {
		frame.Height(shown)
	}
	n.Inert(frame, !visible)
	if !visible && shown == 0 {
		*probing = false
		frame.Height(0)
		return 0
	}
	frame.Children(func() {
		content := n.Column(c.Key("natural-content")).FillWidth().Shrink(0)
		if !visible || *natural > 0 || *childOffset > 0 || !*baseline {
			content.Absolute().Left(0).Right(0).Top(0)
		}
		invalidate := c.Services().Invalidate
		content.DrawOver(func(_ *n.Painter, r n.Rect) {
			*paintedSeq = seq
			if !visible {
				return
			}
			base := max(0, r.H-*childOffset)
			widthChanged := *lastWidth > 0 && math.Abs(float64(r.W-*lastWidth)) > .5
			*lastWidth = r.W
			if frame.Valid() && math.Abs(float64(*natural-base)) > .5 {
				if (*natural == 0 && *baseline) || widthChanged {
					frame.Jump("height", base)
				}
				*natural = base
				*probing = false
				invalidate()
			}
		})
		delta := float32(0)
		content.Children(func() { delta = build() })
		// If width changed or content grew while culled outside the viewport,
		// DrawOver did not run. Recover from LayoutBounds so offscreen/resized
		// rows never stay frozen at a stale height.
		if visible && (*natural > 0 || *childOffset > 0) {
			if lb := content.LayoutBounds(); lb.W > 0 {
				base := max(0, lb.H-*childOffset)
				widthChanged := *lastWidth > 0 && math.Abs(float64(lb.W-*lastWidth)) > .5
				if (widthChanged || wasCulled) && math.Abs(float64(*natural-base)) > .5 {
					*lastWidth = lb.W
					*natural = base
					baseShown = frame.Jump("height", base)
					shown = max(0, baseShown+*childOffset)
					frame.Height(shown)
					*probing = false
					c.AnimationFrame()
				}
			}
		}
		// A child such as a loaded image already animates its actual height.
		// Track its delta as an offset instead of calling Jump on the parent
		// channel, which would cancel and restart any in-flight parent ease.
		if visible && (*natural > 0 || *childOffset > 0) && delta != 0 {
			*childOffset += delta
			shown = max(0, baseShown+*childOffset)
			frame.Height(shown)
		}
		// A zero-height closed clip does not paint its children, but layout still
		// measures them. Probe at most one frame when empty so zero-height content
		// does not spin at display refresh rate, while later content still opens.
		if *natural == 0 && *childOffset == 0 && visible && !*baseline {
			if height := content.LayoutBounds().H; height > 0 {
				*natural = height
				*probing = false
				if animation != nil {
					baseShown = frame.AnimateTo("height", height, *animation)
					shown = max(0, baseShown+*childOffset)
					frame.Height(shown)
				}
				c.AnimationFrame()
			} else if !*probing {
				*probing = true
				c.AnimationFrame()
			} else {
				*probing = false
			}
		} else {
			*probing = false
		}
	})
	delta := float32(0)
	if *natural > 0 || *childOffset > 0 {
		if *previous >= 0 {
			delta = shown - *previous
		}
		*previous = shown
	}
	return delta
}
