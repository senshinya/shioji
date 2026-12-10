package ui

import (
	"time"

	n "github.com/egoist/mygo/ui"

	"shioji/internal/conversationui"
)

const indicatorHandoffDuration = conversationui.IndicatorHandoffDuration

type indicatorHandoff = conversationui.IndicatorHandoff

func (v *View) activeIndicatorHandoff(key string) (*indicatorHandoff, float32) {
	if v.toolArrivals == nil || v.reduceMotion {
		return nil, 1
	}
	h := v.toolArrivals.footerHandoffs[key]
	if h == nil {
		return nil, 1
	}
	u := h.Fraction(v.frameTime, v.reduceMotion)
	if u >= 1 {
		return nil, 1
	}
	return h, u
}

// renderIndicatorHandoffBox crossfades outLabel into an arbitrary incoming
// single-line subtree of width inW while smoothly interpolating width outW -> inW.
func (v *View) renderIndicatorHandoffBox(c *n.Context, t *n.Theme, outLabel string, outW, inW, u float32, incoming func()) {
	pose := conversationui.IndicatorCaptionAt(outW, inW, u)
	box := n.Column(c.Key("handoff-label-box")).Height(20).Width(pose.Width).Shrink(0).Clip()
	box.Children(func() {
		inRow := n.Row(c.Key("handoff-in")).Height(20).MinWidth(inW + 1).AlignItems(n.Baseline).Opacity(pose.IncomingOpacity)
		inRow.Children(incoming)
		if pose.OutgoingOpacity > 0 {
			n.Text(c.Key("handoff-out"), outLabel).FontSize(transcriptCaptionSize).FixedLineHeight(20).TextColor(t.TextMuted).SingleLine().MinWidth(outW + 1).
				Absolute().Left(0).Top(0).Opacity(pose.OutgoingOpacity)
		}
	})
}

// animatedStatusLabelSlot renders a single-line status caption whose width
// animates smoothly on both cross-row handoffs (fh != nil) and same-element
// text changes, guaranteeing that an adjacent elapsed
// clock glides smoothly without ellipsis truncation or fade flicker.
func (v *View) animatedStatusLabelSlot(c *n.Context, t *n.Theme, boxKey, label string, textColor n.Color, fh *indicatorHandoff) bool {
	origin := ""
	if fh != nil {
		origin = fh.Label
	}
	font := n.Font{Family: t.Font, Size: transcriptCaptionSize, Weight: 400}
	return conversationui.StatusCaption(c.Key(boxKey), label, origin, font, 20, 6, func(text *n.Context, value string, width float32) n.Element {
		return n.Text(text, value).FontSize(transcriptCaptionSize).FixedLineHeight(20).
			SingleLine().Shrink(0).MinWidth(width + 1).TextColor(textColor)
	})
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
	conversationui.IndicatorSweep(c, line, started, highlight, weight, suspend)
}
