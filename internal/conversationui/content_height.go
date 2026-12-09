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

type contentHeightPhase int

const (
	// contentHeightAnimated: height animation channel owns clipped layout height.
	contentHeightAnimated contentHeightPhase = iota
	// contentHeightNaturalFlow: visible non-animated content lays out in normal flow.
	contentHeightNaturalFlow
	// contentHeightProbing: zero-height animated container probing one frame for content.
	contentHeightProbing
)

type contentHeightBaseline int

const (
	baselineUnset contentHeightBaseline = iota
	baselineFromZero
	baselineFromNatural
)

type contentHeightState struct {
	phase            contentHeightPhase
	natural          float32
	baseline         contentHeightBaseline
	childOffset      float32
	reported         float32
	lastWidth        float32
	buildSeq         uint64
	paintedSeq       uint64
	wasVisible       bool
	collapseStart    time.Time
	collapseDuration time.Duration
}

func contentHeightLocal(frame n.Element) *contentHeightState {
	return n.Local(frame, "content-height", func() contentHeightState {
		return contentHeightState{
			phase:     contentHeightAnimated,
			reported:  -1,
			lastWidth: -1,
		}
	})
}

// ContentHeightPending reports whether frame is currently mid-transition under
// AnimatedContentHeight and has not yet caught up to its measured natural height.
func ContentHeightPending(frame n.Element) bool {
	s := contentHeightLocal(frame)
	if s.phase == contentHeightNaturalFlow {
		return false
	}
	if s.natural <= 0 || s.reported < 0 {
		return false
	}
	return !frame.Settled("height") || math.Abs(float64(s.natural-s.reported)) > .5
}

// ContentHeightCollapseState reports frame's current visible height, natural
// height, and active collapse timeline (if currently collapsing from visible).
func ContentHeightCollapseState(frame n.Element) (reported, natural float32, started time.Time, duration time.Duration) {
	s := contentHeightLocal(frame)
	if s.phase == contentHeightNaturalFlow {
		return s.natural, s.natural, time.Time{}, 0
	}
	return max(0, s.reported), s.natural, s.collapseStart, s.collapseDuration
}

// SyncAnimatedContentHeight primes AnimatedContentHeight's tracked height when
// an external handoff directly drives frame height on the same element.
func SyncAnimatedContentHeight(frame n.Element, height, naturalHeight float32) {
	s := contentHeightLocal(frame)
	s.phase = contentHeightAnimated
	s.natural = naturalHeight
	s.reported = height
	s.childOffset = 0
	s.lastWidth = -1
	s.paintedSeq = s.buildSeq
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
	s := contentHeightLocal(frame)
	if s.baseline == baselineUnset {
		if initiallyVisible {
			s.baseline = baselineFromNatural
		} else {
			s.baseline = baselineFromZero
		}
	}
	fromNatural := s.baseline == baselineFromNatural
	wasFlowing := s.phase == contentHeightNaturalFlow
	wasCulled := s.buildSeq > 0 && s.paintedSeq < s.buildSeq
	s.buildSeq++
	seq := s.buildSeq
	// If the previous frame laid out in natural flow, sync the live height
	// before starting any height transition (such as collapsing to zero).
	if wasFlowing {
		if lb := frame.LayoutBounds(); lb.H > 0 {
			s.natural = lb.H
			s.lastWidth = lb.W
			frame.Jump("height", lb.H)
			s.reported = lb.H
		}
	}
	// Visible non-animated content (such as settled replies, scrollable live
	// replies owned by ListState.FollowAnimation, or Reduce Motion) stays in
	// normal flow so container width changes and streaming lines reflow on the
	// same layout pass without 1-frame clipping, blank gaps, or culled-DrawOver deadlocks.
	if visible && (animation == nil || c.Preferences().ReduceMotion) {
		s.phase = contentHeightNaturalFlow
		s.wasVisible = true
		s.collapseStart = time.Time{}
		s.collapseDuration = 0
		s.childOffset = 0
		n.Inert(frame, false)
		childDelta := float32(0)
		frame.Children(func() {
			content := n.Column(c.Key("natural-content")).FillWidth().Shrink(0)
			content.DrawOver(func(_ *n.Painter, r n.Rect) {
				s.natural = r.H
				s.lastWidth = r.W
				s.paintedSeq = seq
			})
			content.Children(func() { childDelta = build() })
			if lb := content.LayoutBounds(); lb.H > 0 {
				s.natural = lb.H
				s.lastWidth = lb.W
				frame.Jump("height", lb.H)
			}
		})
		if s.natural > 0 {
			s.reported = s.natural
		}
		return childDelta
	}
	wasProbing := s.phase == contentHeightProbing
	s.phase = contentHeightAnimated
	// Fold accumulated child deltas back into the channel only once the parent's
	// own height ease is idle or collapsing, so child height animations never
	// interrupt an in-flight parent transition.
	if s.childOffset != 0 && (!visible || frame.Settled("height")) {
		s.natural = max(0, s.natural+s.childOffset)
		if s.reported >= 0 {
			frame.Jump("height", s.reported)
		}
		s.childOffset = 0
	}
	target := float32(0)
	if visible {
		target = s.natural
		s.wasVisible = true
		s.collapseStart = time.Time{}
		s.collapseDuration = 0
	} else if s.wasVisible {
		s.wasVisible = false
		if animation != nil && animation.Duration > 0 && !c.Preferences().ReduceMotion && s.natural > 0 {
			s.collapseStart = c.Now()
			s.collapseDuration = animation.Duration
		} else {
			s.collapseStart = time.Time{}
			s.collapseDuration = 0
		}
	}
	var baseShown float32
	if animation == nil {
		baseShown = frame.Jump("height", target)
	} else {
		baseShown = frame.AnimateTo("height", target, *animation)
	}
	shown := max(0, baseShown+s.childOffset)
	if !visible || s.natural > 0 || s.childOffset > 0 || !fromNatural {
		frame.Height(shown)
	}
	n.Inert(frame, !visible)
	if !visible && shown == 0 {
		s.phase = contentHeightAnimated
		frame.Height(0)
		return 0
	}
	frame.Children(func() {
		content := n.Column(c.Key("natural-content")).FillWidth().Shrink(0)
		if !visible || s.natural > 0 || s.childOffset > 0 || !fromNatural {
			content.Absolute().Left(0).Right(0).Top(0)
		}
		invalidate := c.Services().Invalidate
		content.DrawOver(func(_ *n.Painter, r n.Rect) {
			s.paintedSeq = seq
			if !visible {
				return
			}
			base := max(0, r.H-s.childOffset)
			widthChanged := s.lastWidth > 0 && math.Abs(float64(r.W-s.lastWidth)) > .5
			s.lastWidth = r.W
			if frame.Valid() && math.Abs(float64(s.natural-base)) > .5 {
				if (s.natural == 0 && fromNatural) || widthChanged {
					frame.Jump("height", base)
				}
				s.natural = base
				s.phase = contentHeightAnimated
				invalidate()
			}
		})
		delta := float32(0)
		content.Children(func() { delta = build() })
		// If width changed or content grew while culled outside the viewport,
		// DrawOver did not run. Recover from LayoutBounds so offscreen/resized
		// rows never stay frozen at a stale height.
		if visible && (s.natural > 0 || s.childOffset > 0) {
			if lb := content.LayoutBounds(); lb.W > 0 {
				base := max(0, lb.H-s.childOffset)
				widthChanged := s.lastWidth > 0 && math.Abs(float64(lb.W-s.lastWidth)) > .5
				if (widthChanged || wasCulled) && math.Abs(float64(s.natural-base)) > .5 {
					s.lastWidth = lb.W
					s.natural = base
					baseShown = frame.Jump("height", base)
					shown = max(0, baseShown+s.childOffset)
					frame.Height(shown)
					s.phase = contentHeightAnimated
					c.AnimationFrame()
				}
			}
		}
		// A child such as a loaded image already animates its actual height.
		// Track its delta as an offset instead of calling Jump on the parent
		// channel, which would cancel and restart any in-flight parent ease.
		if visible && (s.natural > 0 || s.childOffset > 0) && delta != 0 {
			s.childOffset += delta
			shown = max(0, baseShown+s.childOffset)
			frame.Height(shown)
		}
		// A zero-height closed clip does not paint its children, but layout still
		// measures them. Probe at most one frame when empty so zero-height content
		// does not spin at display refresh rate, while later content still opens.
		if s.natural == 0 && s.childOffset == 0 && visible && !fromNatural {
			if height := content.LayoutBounds().H; height > 0 {
				s.natural = height
				s.phase = contentHeightAnimated
				if animation != nil {
					baseShown = frame.AnimateTo("height", height, *animation)
					shown = max(0, baseShown+s.childOffset)
					frame.Height(shown)
				}
				c.AnimationFrame()
			} else if !wasProbing {
				s.phase = contentHeightProbing
				c.AnimationFrame()
			} else {
				s.phase = contentHeightAnimated
			}
		} else {
			s.phase = contentHeightAnimated
		}
	})
	delta := float32(0)
	if s.natural > 0 || s.childOffset > 0 {
		if s.reported >= 0 {
			delta = shown - s.reported
		}
		s.reported = shown
	}
	return delta
}
