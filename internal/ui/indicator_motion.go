package ui

import (
	"time"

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
func (v *View) renderIndicatorHandoffLabel(c *n.Context, t *n.Theme, outLabel string, u float32, incomingLabel string, incoming func()) {
	font := n.Font{Family: t.Font, Size: transcriptCaptionSize, Weight: 400}
	outW := v.singleLineTextWidth(outLabel, font)
	inW := v.singleLineTextWidth(incomingLabel, font)
	v.renderIndicatorHandoffBox(c, t, outLabel, outW, inW, u, incoming)
}

// renderIndicatorHandoffBox crossfades outLabel into an arbitrary incoming
// single-line subtree of width inW using the unified cross-platform
// conversationui.IndicatorCrossfadeBox component.
func (v *View) renderIndicatorHandoffBox(c *n.Context, t *n.Theme, outLabel string, outW, inW, u float32, incoming func()) {
	conversationui.IndicatorCrossfadeBox(c, 20, outW, inW, u, incoming, func(outAlpha float32) {
		n.Text(c.Key("handoff-out"), outLabel).FontSize(transcriptCaptionSize).FixedLineHeight(20).TextColor(t.TextMuted).SingleLine().MinWidth(outW + 1).
			Absolute().Left(0).Top(0).Opacity(outAlpha)
	})
}

// animatedStatusLabelSlot renders a single-line status caption using the
// unified cross-platform conversationui.IndicatorAnimatedLabelSlot component.
func (v *View) animatedStatusLabelSlot(c *n.Context, t *n.Theme, boxKey, textKey, label string, textColor n.Color, animDuration time.Duration, handoffKey string, fh *indicatorHandoff, fhU float32) (settled bool) {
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
		v.renderIndicatorHandoffLabel(c, t, fromLabel, fhU, label, func() {
			n.Text(c.Key(textKey), label).FontSize(transcriptCaptionSize).FixedLineHeight(20).SingleLine().Shrink(0).TextColor(textColor)
		})
		return true
	}
	naturalW := v.singleLineTextWidth(label, font)
	return conversationui.IndicatorAnimatedLabelSlot(c.Key(boxKey), 20, label, naturalW, animDuration, false, func(_ n.Element, _ float32, _ bool, _ n.ElementTransition) {
		n.Text(c.Key(textKey), label).FontSize(transcriptCaptionSize).FixedLineHeight(20).SingleLine().Shrink(0).MinWidth(naturalW + 1).TextColor(textColor).
			ContentTransition(n.ContentTransition{Animation: animationPointer(c, animDuration)})
	})
}

// indicatorIconCrossfade renders a settled icon and live green dot in the same
// marker slot via the unified conversationui.IndicatorIconCrossfadeSlot.
func indicatorIconCrossfade(c *n.Context, settledIcon *n.SVG, label string, font n.Font, iconColor, dotColor n.Color, settledAlpha, liveWeight float32, pulse bool, phase time.Time, glideFn ...func(n.Rect) n.Transform) {
	var fn func(n.Rect) n.Transform
	if len(glideFn) > 0 {
		fn = glideFn[0]
	}
	conversationui.IndicatorIconCrossfadeSlot(
		c,
		transcriptGlyphSlot,
		20,
		6,
		settledAlpha,
		0,
		liveWeight,
		func(a float32) {
			transcriptSymbol(c.Key("summary-icon"), settledIcon, label, font, iconColor).Opacity(a)
		},
		nil,
		func(a float32) n.Element {
			return transcriptStatusDot(c.Key("dot"), label, font, dotColor, pulse, phase).Opacity(a)
		},
		fn,
	)
}

// smoothedIndicatorShimmer suspends the offscreen sweep shader immediately
// while layout/disclosure/glide is moving and ramps it back over 140ms from 0
// via the turn-level IndicatorShimmerGate (immune to first-mount AnimateTo jumps).
func (v *View) smoothedIndicatorShimmer(c *n.Context, line n.Element, started time.Time, highlight n.Color, weight float32, suspend bool) {
	if c.Preferences().ReduceMotion || weight <= 0 {
		return
	}
	gain, animating := v.indicatorState.Shimmer.Sample(c.Now(), suspend, c.Preferences().ReduceMotion)
	if animating {
		c.AnimationFrame()
	}
	effective := weight * gain
	if effective > 0.01 {
		shimmerToolStatus(c, line, started, highlight, effective)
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
func (v *View) indicatorGlideTransformFunc(originY, originScrollY, originX, u float32, includeX bool, closing ...*closingToolOffset) func(n.Rect) n.Transform {
	if originY <= 0 || u >= 1 || v.reduceMotion {
		return nil
	}
	list := v.lists[v.Model.SessionID]
	vp := v.historyViewport
	return func(r n.Rect) n.Transform {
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
					return n.Transform{}
				}
				offset.dx, offset.dy, offset.measured = dx, dy, true
			}
			// Remove the measured offset at the same rate as the tool body
			// shrinks. Retargeting against every moving footer makes the dot
			// overshoot the final footer before it settles.
			return n.Translation(offset.dx*offset.remaining, offset.dy*offset.remaining)
		}
		dx, dy, valid := conversationui.IndicatorGlideOffset(originY, originScrollY, scrollY, xOff, r.Y, vp.Y, vp.Y+vp.H, u)
		if !valid {
			return n.Transform{}
		}
		return n.Translation(dx, dy)
	}
}
