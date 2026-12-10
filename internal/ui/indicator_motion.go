package ui

import (
	"math"
	"time"

	n "github.com/egoist/mygo/ui"
)

const indicatorHandoffDuration = 200 * time.Millisecond

// indicatorHandoff carries the outgoing indicator's visual snapshot across a
// same-slot row ownership change (for example turn-footer -> folded tool group,
// empty live reasoning, or standalone live compaction, and back). Keeping it
// centralized ensures every live indicator transition preserves a stationary
// green dot, continuous breathing phase, in-place label crossfade, and a
// continuously opaque gliding elapsed clock.
type indicatorHandoff struct {
	label       string
	started     *time.Time
	phase       time.Time
	at          time.Time
	duration    time.Duration
	glideDeltaY float32 // non-zero when the new live row opens directly below the just-settled indicator
}

func (h *indicatorHandoff) fraction(now time.Time, reduce bool) float32 {
	if h == nil || reduce || h.duration <= 0 {
		return 1
	}
	elapsed := now.Sub(h.at)
	if elapsed <= 0 {
		return 0
	}
	if elapsed >= h.duration {
		return 1
	}
	return float32(elapsed) / float32(h.duration)
}

func (v *View) activeIndicatorHandoff(key string) (*indicatorHandoff, float32) {
	if v.toolArrivals == nil || v.reduceMotion {
		return nil, 1
	}
	h := v.toolArrivals.footerHandoffs[key]
	if h == nil {
		return nil, 1
	}
	u := h.fraction(v.frameTime, v.reduceMotion)
	if u >= 1 {
		return nil, 1
	}
	return h, u
}

func (v *View) clearIndicatorHandoff(key string) {
	if v.toolArrivals != nil {
		delete(v.toolArrivals.footerHandoffs, key)
	}
}

// indicatorCrossfadeWidth interpolates between an outgoing width and an
// incoming width so an adjacent elapsed clock glides immediately on growth
// and waits for the outgoing text to fade before reclaiming space on shrink.
func indicatorCrossfadeWidth(outW, inW, u float32) float32 {
	if inW >= outW {
		return outW + (inW-outW)*n.EaseOut(u)
	}
	shrinkU := max(0, min(1, (u-0.35)/0.65))
	return outW + (inW-outW)*n.EaseOut(shrinkU)
}

// renderIndicatorHandoffLabel crossfades an outgoing status label into the
// incoming label inside a smoothly animated width box so any adjacent elapsed
// clock stays opaque and glides smoothly to its new x position.
func (v *View) renderIndicatorHandoffLabel(c *n.Context, t *n.Theme, outLabel string, u float32, incomingLabel string, incoming func()) {
	font := n.Font{Family: t.Font, Size: transcriptCaptionSize, Weight: 400}
	outW, _ := n.ShapeText(outLabel, font, 0).Size()
	inW, _ := n.ShapeText(incomingLabel, font, 0).Size()
	v.renderIndicatorHandoffBox(c, t, outLabel, outW, inW, u, incoming)
}

// renderIndicatorHandoffBox crossfades outLabel into an arbitrary incoming
// single-line subtree of width inW while smoothly interpolating width outW -> inW.
func (v *View) renderIndicatorHandoffBox(c *n.Context, t *n.Theme, outLabel string, outW, inW, u float32, incoming func()) {
	width := indicatorCrossfadeWidth(outW, inW, u)
	outAlpha := max(0, 1-u/0.45)
	inAlpha := n.EaseOut(max(0, min(1, (u-0.15)/0.75)))
	box := n.Column(c.Key("handoff-label-box")).Height(20).Width(width).Shrink(0).Clip()
	box.Children(func() {
		inRow := n.Row(c.Key("handoff-in")).Height(20).MinWidth(inW + 1).AlignItems(n.Baseline).Opacity(inAlpha)
		inRow.Children(incoming)
		if outAlpha > 0 {
			n.Text(c.Key("handoff-out"), outLabel).FontSize(transcriptCaptionSize).FixedLineHeight(20).TextColor(t.TextMuted).SingleLine().MinWidth(outW + 1).
				Absolute().Left(0).Top(0).Opacity(outAlpha)
		}
	})
}

// animatedStatusLabelSlot renders a single-line status caption whose width
// animates smoothly on both cross-row handoffs (fh != nil) and same-element
// text changes (via ContentTransition), guaranteeing that an adjacent elapsed
// clock glides smoothly without ellipsis truncation or fade flicker.
func (v *View) animatedStatusLabelSlot(c *n.Context, t *n.Theme, boxKey, textKey, label string, textColor n.Color, animDuration time.Duration, handoffKey string, fh *indicatorHandoff, fhU float32) (settled bool) {
	if fh != nil && (fh.label == "" || fh.label == label) {
		v.clearIndicatorHandoff(handoffKey)
		fh = nil
	}
	font := n.Font{Family: t.Font, Size: transcriptCaptionSize, Weight: 400}
	if fh != nil {
		v.renderIndicatorHandoffLabel(c, t, fh.label, fhU, label, func() {
			n.Text(c.Key(textKey), label).FontSize(transcriptCaptionSize).FixedLineHeight(20).SingleLine().Shrink(0).TextColor(textColor)
		})
		return true
	}
	naturalW, _ := n.ShapeText(label, font, 0).Size()
	caption := n.Column(c.Key(boxKey)).Height(20).Shrink(0).Clip()
	extent := n.Local(caption, "label-extent", func() progressLabelExtent {
		return progressLabelExtent{target: naturalW, shown: naturalW}
	})
	if extent.target != naturalW {
		extent.target = naturalW
		extent.release = time.Time{}
		if naturalW < extent.shown {
			extent.release = c.Now().Add(animDuration)
		}
	}
	width := naturalW
	shown := width
	if c.Preferences().ReduceMotion {
		caption.Jump("label-width", width)
	} else {
		if c.Now().Before(extent.release) {
			width = max(width, extent.shown)
			c.AnimationFrame()
		}
		shown = caption.AnimateTo("label-width", width, motionAnimation(c, animDuration))
	}
	extent.shown = shown
	caption.Width(shown).Children(func() {
		n.Text(c.Key(textKey), label).FontSize(transcriptCaptionSize).FixedLineHeight(20).SingleLine().Shrink(0).MinWidth(naturalW + 1).TextColor(textColor).
			ContentTransition(n.ContentTransition{Animation: animationPointer(c, animDuration)})
	})
	return math.Abs(float64(shown-extent.target)) < .5
}

// indicatorIconCrossfade renders a settled icon and live green dot in the same
// marker slot with explicit opacities (allowing the settled icon to fade in
// smoothly behind a downward-gliding green dot as well as in-place crossfades).
func indicatorIconCrossfade(c *n.Context, settledIcon *n.SVG, label string, font n.Font, iconColor, dotColor n.Color, settledAlpha, liveWeight float32, pulse bool, phase time.Time, dotOffsetY ...float32) {
	transcriptMarkerSlot(c.Key("icon")).MarginEnd(6).Children(func() {
		transcriptSymbol(c.Key("summary-icon"), settledIcon, label, font, iconColor).Opacity(settledAlpha)
		if liveWeight > 0 {
			dot := transcriptStatusDot(c.Key("dot"), label, font, dotColor, pulse, phase).Absolute().Left(0).Top(0).Opacity(liveWeight)
			if len(dotOffsetY) > 0 && dotOffsetY[0] != 0 {
				dot.Transform(n.Translation(0, dotOffsetY[0]))
			}
		}
	})
}

// smoothedToolShimmer suspends the offscreen sweep shader immediately while
// layout/disclosure is moving (avoiding offscreen texture reallocations) and
// ramps it smoothly back in once settled so the green dot never flashes on the
// final frame.
func smoothedToolShimmer(c *n.Context, line n.Element, started time.Time, highlight n.Color, weight float32, suspend bool) {
	if c.Preferences().ReduceMotion || weight <= 0 {
		line.Jump("shimmer-gain", 0)
		return
	}
	target := weight
	if suspend {
		target = 0
	}
	var gain float32
	if suspend {
		gain = line.Jump("shimmer-gain", 0)
	} else {
		gain = line.AnimateTo("shimmer-gain", target, motionAnimation(c, 140*time.Millisecond))
	}
	if gain > 0.01 {
		shimmerToolStatus(c, line, started, highlight, gain)
	}
}
