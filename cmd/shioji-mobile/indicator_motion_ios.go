package main

import (
	"math"
	"time"

	"github.com/egoist/mygo/ui"
	"shioji/internal/conversationui"
)

const mobileIndicatorHandoffDuration = conversationui.IndicatorHandoffDuration

// mobileIndicatorHandoff aliases the unified cross-platform conversationui.IndicatorHandoff.
type mobileIndicatorHandoff = conversationui.IndicatorHandoff

func (t *mobileToolTimeline) activeIndicatorHandoff(c *ui.Context, key any) (*mobileIndicatorHandoff, float32) {
	if t == nil || t.handoffs == nil || c.Preferences().ReduceMotion {
		return nil, 1
	}
	h := t.handoffs[key]
	if h == nil || !h.Active(c.Now(), c.Preferences().ReduceMotion) {
		delete(t.handoffs, key)
		return nil, 1
	}
	c.AnimationFrame()
	return h, h.LabelFraction(c.Now(), c.Preferences().ReduceMotion)
}

func (t *mobileToolTimeline) recordIndicatorHandoff(key any, snap *mobileIndicatorHandoff) {
	if t == nil || snap == nil {
		return
	}
	if t.handoffs == nil {
		t.handoffs = make(map[any]*mobileIndicatorHandoff)
	}
	t.handoffs[key] = snap.Clone()
}

func (t *mobileToolTimeline) clearIndicatorHandoff(key any) {
	if t != nil && t.handoffs != nil {
		delete(t.handoffs, key)
	}
}

type mobileTextWidthKey struct {
	font ui.Font
	text string
}

var mobileLabelWidthCache = make(map[mobileTextWidthKey]float32, 32)

func mobileSingleLineTextWidth(text string, font ui.Font) float32 {
	if text == "" {
		return 0
	}
	key := mobileTextWidthKey{font: font, text: text}
	if w, ok := mobileLabelWidthCache[key]; ok {
		return w
	}
	w, _ := ui.ShapeText(text, font, 0).Size()
	if len(mobileLabelWidthCache) >= 128 {
		clear(mobileLabelWidthCache)
	}
	mobileLabelWidthCache[key] = w
	return w
}

// mobileFitPhaseLabel implements the L1 -> L2 -> L3 narrow-screen phase policy:
//   - L1: keep full phase label when it fits inside maxWidth
//   - L2: switch to lossless compact Chinese label (e.g. "正在执行命令" -> "执行中")
//   - L3: only if even the compact label overflows extreme Dynamic Type widths,
//     return the compact label and let the container cap its final width cleanly.
func mobileFitPhaseLabel(label string, font ui.Font, maxWidth float32) string {
	if maxWidth <= 0 || label == "" {
		return label
	}
	if mobileSingleLineTextWidth(label, font) <= maxWidth {
		return label
	}
	short := conversationui.ShortPhaseLabel(label)
	if short != "" {
		return short
	}
	return label
}

// mobileSmoothedToolSweep suspends iOS's zero-offscreen per-glyph sweep during
// active motion/disclosure/glide and ramps it smoothly back over 140ms from 0
// using the shared turn-level IndicatorShimmerGate.
func mobileSmoothedToolSweep(c *ui.Context, row ui.Element, timeline *mobileToolTimeline, phase time.Time, weight float32, suspend bool) *mobileToolSweep {
	if c.Preferences().ReduceMotion || weight <= 0 {
		return nil
	}
	gain := float32(1)
	if timeline != nil {
		var animating bool
		gain, animating = timeline.indicatorState.Shimmer.Sample(c.Now(), suspend, c.Preferences().ReduceMotion)
		if animating {
			c.AnimationFrame()
		}
	} else if suspend {
		gain = 0
	}
	effective := weight * gain
	if effective <= 0.01 {
		return nil
	}
	sweep := newMobileToolSweep(c, row, phase)
	if sweep != nil {
		sweep.strength = effective
	}
	return sweep
}

// mobileIndicatorGlideTransformFunc returns a post-layout TransformFunc that
// glides an iOS indicator element from its previously painted row position to
// its exact Frame 0 laid-out position in list content coordinates.
func mobileIndicatorGlideTransformFunc(list *ui.ListState, timeline *mobileToolTimeline, originY, originScrollY, originX, u float32, includeX, reduceMotion bool) func(ui.Rect) ui.Transform {
	if originY <= 0 || u >= 1 || reduceMotion {
		return nil
	}
	var vp ui.Rect
	if timeline != nil {
		vp = timeline.viewport
	}
	return func(r ui.Rect) ui.Transform {
		scrollY := originScrollY
		if list != nil {
			scrollY, _ = list.ScrollEdges()
		} else if timeline != nil {
			scrollY = timeline.scrollY
		}
		xOff := float32(0)
		if includeX {
			xOff = originX
		}
		dx, dy, valid := conversationui.IndicatorGlideOffset(originY, originScrollY, scrollY, xOff, r.Y, vp.Y, vp.Y+vp.H, u)
		if !valid {
			return ui.Transform{}
		}
		return ui.Translation(dx, dy)
	}
}

// mobileIndicatorCrossfadeBox delegates to the unified cross-platform
// conversationui.IndicatorCrossfadeBox with iOS per-glyph sweep text rendering.
func mobileIndicatorCrossfadeBox(c *ui.Context, outLabel string, outW, inW, u float32, size float32, sweep *mobileToolSweep, incoming func()) {
	font := mobileStatusFont(c, size)
	lineHeight := mobileStatusLineHeight(font)
	ink := palette(c).secondary
	conversationui.IndicatorCrossfadeBox(c, lineHeight, outW, inW, u, incoming, func(outAlpha float32) {
		if outLabel == "" {
			return
		}
		outGlyphs := ui.Shape(outLabel, font)
		mobileInlineText(c.Key("handoff-out"), outLabel, font, outW, func(p *ui.Painter, r ui.Rect, baseline float32) {
			sweep.text(p, outGlyphs, r.X, baseline, ink)
		}).Absolute().Left(0).Top(0).Opacity(outAlpha)
	})
}

func mobileIndicatorCrossfadeLabel(c *ui.Context, outLabel, inLabel string, size, u float32, sweep *mobileToolSweep) {
	font := mobileStatusFont(c, size)
	outW := mobileSingleLineTextWidth(outLabel, font)
	inW := mobileSingleLineTextWidth(inLabel, font)
	ink := palette(c).secondary
	inGlyphs := ui.Shape(inLabel, font)
	mobileIndicatorCrossfadeBox(c, outLabel, outW, inW, u, size, sweep, func() {
		mobileInlineText(c.Key("in-text"), inLabel, font, inW, func(p *ui.Painter, r ui.Rect, baseline float32) {
			sweep.text(p, inGlyphs, r.X, baseline, ink)
		})
	})
}

func mobileIndicatorIconCrossfade(c *ui.Context, settledIcon *ui.SVG, label string, font ui.Font, settledAlpha, liveWeight float32, sweep *mobileToolSweep, visualPhase time.Time, glideFn func(ui.Rect) ui.Transform) {
	lineHeight := mobileStatusLineHeight(font)
	conversationui.IndicatorIconCrossfadeSlot(
		c,
		mobileToolGlyphSlot,
		lineHeight,
		0,
		settledAlpha,
		0,
		liveWeight,
		func(a float32) {
			mobileToolGlyph(c.Key("summary-icon"), settledIcon, label, font).Opacity(a)
		},
		nil,
		func(a float32) ui.Element {
			return mobileToolStatusDotAt(c.Key("dot"), label, font, sweep, visualPhase).Opacity(a)
		},
		glideFn,
	)
}

func mobileBreathingInkAt(p *ui.Painter, ink ui.Color, pulse bool, visualPhase time.Time) ui.Color {
	if !pulse {
		return ink
	}
	alpha := conversationui.IndicatorBreathingAlpha(p.Now(), visualPhase, pulse, false)
	if !mobileAppBackgrounded.Load() {
		p.AnimationFrameRate(30)
	}
	return ink.Alpha(alpha)
}

func mobileToolStatusDotAt(c *ui.Context, title string, font ui.Font, sweep *mobileToolSweep, visualPhase time.Time) ui.Element {
	const size = 6
	phase := visualPhase
	if phase.IsZero() && sweep != nil && !sweep.started.IsZero() {
		phase = sweep.started
	}
	if phase.IsZero() {
		phase = mobileBreathingEpoch
	}
	m := inlineGlyphReference(title, font)
	return conversationui.IndicatorDot(
		c,
		font,
		conversationui.IndicatorMetrics{Ascent: m.ascent, Descent: m.descent, LineHeight: mobileStatusLineHeight(font)},
		transcriptGlyphSlot,
		size,
		m.center,
		palette(c).active,
		true,
		phase,
		nil,
		sweep.color,
		mobileAppBackgrounded.Load,
	).PassThrough()
}

func mobileToolOutcomeLabel(outcome string) string {
	switch outcome {
	case "completed":
		return "已完成"
	case "ended":
		return "调用结束"
	default:
		return ""
	}
}

func mobileStatusCaptionSettled(shown, target float32) bool {
	return math.Abs(float64(shown-target)) < .5
}
