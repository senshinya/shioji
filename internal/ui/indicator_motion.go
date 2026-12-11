package ui

import (
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/conversationui"
)

const indicatorHandoffDuration = conversationui.IndicatorHandoffDuration

// indicatorHandoff aliases the unified cross-platform conversationui.IndicatorHandoff.
type indicatorHandoff = conversationui.IndicatorHandoff

func (v *View) activeIndicatorHandoff(key string) (*indicatorHandoff, float32) {
	if v.toolArrivals == nil || v.reduceMotion {
		return nil, 1
	}
	h := v.toolArrivals.footerHandoffs[key]
	if h == nil || !h.Active(v.frameTime, v.reduceMotion) {
		return nil, 1
	}
	return h, h.LabelFraction(v.frameTime, v.reduceMotion)
}

func (v *View) clearIndicatorHandoff(key string) {
	if v.toolArrivals != nil {
		delete(v.toolArrivals.footerHandoffs, key)
	}
}

func indicatorCrossfadeWidth(outW, inW, u float32) float32 {
	return conversationui.IndicatorCrossfadeWidth(outW, inW, u)
}

// renderIndicatorHandoffLabel crossfades an outgoing status label into the
// incoming label inside a non-clipping animated width box so any adjacent
// elapsed clock stays opaque and glides smoothly to its new x position.
func (v *View) renderIndicatorHandoffLabel(t *n.Theme, outLabel string, u float32, incomingLabel string, incoming func()) {
	font := n.Font{Family: t.Font, Size: transcriptCaptionSize, Weight: 400}
	outW := v.singleLineTextWidth(outLabel, font)
	inW := v.singleLineTextWidth(incomingLabel, font)
	v.renderIndicatorHandoffBox(t, outLabel, outW, inW, u, incoming)
}

// renderIndicatorHandoffBox crossfades outLabel into an arbitrary incoming
// single-line subtree of width inW using the unified cross-platform
// conversationui.IndicatorCrossfadeBox component.
func (v *View) renderIndicatorHandoffBox(_ *n.Theme, outLabel string, outW, inW, u float32, incoming func()) {
	conversationui.IndicatorCrossfadeBox(20, outW, inW, func() float32 { return u }, incoming, func(outAlpha func() float32) {
		n.Text(outLabel).Key("handoff-out").Style(
			s.FontSize(transcriptCaptionSize),
			s.FixedLineHeight(20),
			s.TextColor(s.Palette.TextMuted),
			s.SingleLine(true),
			s.MinWidth(outW+1),
			s.Position(s.Absolute),
			s.Left(0),
			s.Top(0),
			s.Opacity(outAlpha),
		)
	})
}

// animatedStatusLabelSlot renders a single-line status caption using the
// unified cross-platform conversationui.IndicatorAnimatedLabelSlot component.
func (v *View) animatedStatusLabelSlot(t *n.Theme, boxKey, textKey, label string, textColor s.Color, animDuration time.Duration, handoffKey string, fh *indicatorHandoff, fhU float32) (settled bool) {
	fromLabel := fh.FromLabel()
	hasLabelHandoff := fh != nil && fromLabel != "" && fromLabel != label && fhU < 1
	if fh != nil && fromLabel == label {
		// Clear only the label crossfade; preserve any active spatial glide!
		fh.ClearLabel()
		if fh.Glide == nil && handoffKey != "" {
			v.clearIndicatorHandoff(handoffKey)
		}
	}
	font := n.Font{Family: t.Font, Size: transcriptCaptionSize, Weight: 400}
	if hasLabelHandoff {
		v.renderIndicatorHandoffLabel(t, fromLabel, fhU, label, func() {
			n.Text(label).Key(textKey).Style(s.FontSize(transcriptCaptionSize), s.FixedLineHeight(20), s.SingleLine(true), s.NoShrink(true), s.TextColor(textColor))
		})
		return true
	}
	naturalW := v.singleLineTextWidth(label, font)
	slot, settledFn := conversationui.IndicatorAnimatedLabelSlot(20, func() (string, float32) {
		return label, naturalW
	}, animDuration, false, func(r conversationui.IndicatorLabelSlotRender) {
		n.Text(r.Label).Key(textKey).Style(
			s.FontSize(transcriptCaptionSize),
			s.FixedLineHeight(20),
			s.SingleLine(true),
			s.NoShrink(true),
			s.MinWidth(r.NaturalWidth+1),
			s.TextColor(textColor),
		).ContentTransition(n.ContentTransition{Animation: motionAnimation(animDuration)})
	})
	slot.Key(boxKey)
	return settledFn()
}

// indicatorIconCrossfade renders a settled icon and live green dot in the same
// marker slot via the unified conversationui.IndicatorIconCrossfadeSlot.
func indicatorIconCrossfade(settledIcon *n.SVG, label string, font n.Font, iconColor, dotColor s.Color, settledAlpha, liveWeight float32, pulse bool, phase time.Time, glideFn ...func(n.Rect) s.Transform) {
	var fn func(n.Rect) s.Transform
	if len(glideFn) > 0 {
		fn = glideFn[0]
	}
	conversationui.IndicatorIconCrossfadeSlot(
		transcriptGlyphSlot,
		20,
		6,
		func() float32 { return settledAlpha },
		nil,
		func() float32 { return liveWeight },
		func(a func() float32) {
			transcriptSymbol(settledIcon, label, font, iconColor).Style(s.Opacity(a))
		},
		nil,
		func(a func() float32) n.Element {
			return transcriptStatusDot(label, font, dotColor, pulse, phase).Style(s.Opacity(a))
		},
		fn,
	)
}

// smoothedIndicatorShimmer suspends the offscreen sweep shader immediately
// while layout/disclosure/glide is moving and ramps it back over 140ms from 0
// via the turn-level IndicatorShimmerGate (immune to first-mount AnimateTo jumps).
func (v *View) smoothedIndicatorShimmer(line n.Element, started time.Time, highlight s.Color, weight float32, suspend bool) {
	c := n.Current()
	if c.Preferences().ReduceMotion || weight <= 0 {
		return
	}
	apply := func(now time.Time) bool {
		gain, animating := v.indicatorState.Shimmer.Sample(now, suspend, c.Preferences().ReduceMotion)
		effective := weight * gain
		if effective > 0.01 {
			shimmerToolStatus(line, started, highlight, effective)
		} else {
			line.Effect(nil)
		}
		return animating
	}
	if apply(c.Now()) {
		n.OnFrame(func(f n.Frame) bool {
			return apply(f.Now)
		})
	}
}

type closingToolIndicator struct {
	motion        *toolDisclosureMotion
	dot, metadata closingToolOffset
}

type closingToolOffset struct {
	dx, dy, remaining float32
	measured          bool
}

// indicatorGlideTransformFunc returns a post-layout TransformFunc that glides
// an indicator element from (originX, originY @ originScrollY) to its exact
// Frame 0 laid-out position with zero 1-frame lag and zero hardcoded clamps.
func (v *View) indicatorGlideTransformFunc(originY, originScrollY, originX, u float32, includeX bool, closing ...*closingToolOffset) func(n.Rect) s.Transform {
	if originY <= 0 || u >= 1 || v.reduceMotion {
		return nil
	}
	list := v.lists[v.Model.SessionID]
	vp := v.historyViewport
	return func(r n.Rect) s.Transform {
		scrollY := v.historyScrollY
		if list != nil {
			scrollY, _ = list.ScrollEdges()
		}
		xOff := float32(0)
		if includeX {
			xOff = originX
		}
		if len(closing) != 0 {
			offset := closing[0]
			if !offset.measured {
				dx, dy, valid := conversationui.IndicatorGlideOffset(originY, originScrollY, scrollY, xOff, r.Y, vp.Y, vp.Y+vp.H, 0)
				if !valid {
					return s.Transform{}
				}
				offset.dx, offset.dy, offset.measured = dx, dy, true
			}
			// Remove the measured offset at the same rate as the tool body
			// shrinks. Retargeting against every moving footer makes the dot
			// overshoot the final footer before it settles.
			return s.Transform{X: offset.dx * offset.remaining, Y: offset.dy * offset.remaining}
		}
		dx, dy, valid := conversationui.IndicatorGlideOffset(originY, originScrollY, scrollY, xOff, r.Y, vp.Y, vp.Y+vp.H, u)
		if !valid {
			return s.Transform{}
		}
		return s.Transform{X: dx, Y: dy}
	}
}
