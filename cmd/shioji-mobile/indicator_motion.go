//go:build ios || android

package main

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"shioji/internal/conversationui"
)

const mobileIndicatorHandoffDuration = conversationui.IndicatorHandoffDuration

// mobileIndicatorHandoff aliases the unified cross-platform conversationui.IndicatorHandoff.
type mobileIndicatorHandoff = conversationui.IndicatorHandoff

func (t *mobileToolTimeline) activeIndicatorHandoff(key any) (*mobileIndicatorHandoff, float32) {
	c := ui.Current()
	reduced := ui.Untrack(c.Preferences).ReduceMotion
	if t == nil || t.handoffs == nil || reduced {
		return nil, 1
	}
	h := t.handoffs[key]
	if h == nil || !h.Active(c.Now(), reduced) {
		delete(t.handoffs, key)
		return nil, 1
	}
	return h, h.LabelFraction(c.Now(), reduced)
}

// Schedule on the transcript, since a caption update can replace the row
// (and cancel its frame callback) before the next display refresh.
func (t *mobileToolTimeline) advanceIndicatorHandoffs(now time.Time, reduce bool) {
	for key, h := range t.handoffs {
		if !h.Active(now, reduce) {
			delete(t.handoffs, key)
			continue
		}
		t.requestFrame()
	}
	if t.phaseFade != nil {
		if t.phaseFade.Fraction(now, reduce) < 1 {
			t.requestFrame()
		} else {
			t.phaseFade = nil
		}
	}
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
	w := ui.ShapeText(text, fontStyleAttr(font), 0).Width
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
func mobileSmoothedToolSweep(row ui.Element, timeline *mobileToolTimeline, phase time.Time, weight float32, suspend bool) *mobileToolSweep {
	c := ui.Current()
	if c.Preferences().ReduceMotion || weight <= 0 {
		return nil
	}
	gain := float32(1)
	animating := false
	if timeline != nil {
		gain, animating = timeline.indicatorState.Shimmer.Sample(c.Now(), suspend, c.Preferences().ReduceMotion)
	} else if suspend {
		gain = 0
	}
	sweep := newMobileToolSweep(row, phase)
	if sweep == nil {
		return nil
	}
	sweep.strength = weight * gain
	if animating && timeline != nil {
		ui.OnFrame(func(f ui.Frame) bool {
			g, more := timeline.indicatorState.Shimmer.Sample(f.Now, suspend, c.Preferences().ReduceMotion)
			sweep.strength = weight * g
			if row.Valid() {
				row.Repaint()
			}
			return more
		})
	}
	if sweep.strength <= 0.01 && !animating {
		return nil
	}
	return sweep
}

// mobileIndicatorGlideTransformFunc returns a post-layout TransformFunc that
// glides an iOS indicator element from its previously painted row position to
// its exact Frame 0 laid-out position in list content coordinates.
func mobileIndicatorGlideTransformFunc(list *mobileTranscriptList, timeline *mobileToolTimeline, originY, originScrollY, originX, u float32, includeX, reduceMotion bool) func(ui.Rect) s.Transform {
	if originY <= 0 || u >= 1 || reduceMotion {
		return nil
	}
	var vp ui.Rect
	if timeline != nil {
		vp = timeline.viewport
	}
	var remaining float32
	capture := false
	if timeline != nil && timeline.handoff != nil {
		if m := timeline.closingProseGroup(); m != nil {
			capture = true
			remaining, _ = m.sample(ui.Current().Now())
		} else if h := timeline.handoff; h.FromFold && h.OriginY == originY {
			capture = true
			remaining = h.SlotExtent(ui.Current().Now())
		}
	}
	return func(r ui.Rect) s.Transform {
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
		// The destination already moves with the outgoing group. Remove
		// the first measured offset at the same rate as that group closes.
		if capture {
			if timeline.pinnedProse {
				return s.Transform{X: xOff * remaining}
			}
			if timeline.proseOffset == nil {
				_, dy, ok := conversationui.IndicatorGlideOffset(originY, originScrollY, scrollY, 0, r.Y, vp.Y, vp.Y+vp.H, 0)
				if !ok {
					return s.Transform{}
				}
				timeline.proseOffset = &dy
			}
			return s.Transform{X: xOff * remaining, Y: *timeline.proseOffset * remaining}
		}
		dx, dy, valid := conversationui.IndicatorGlideOffset(originY, originScrollY, scrollY, xOff, r.Y, vp.Y, vp.Y+vp.H, u)
		if !valid {
			return s.Transform{}
		}
		return s.Transform{X: dx, Y: dy}
	}
}

// mobileIndicatorCrossfadeBox delegates to the unified cross-platform
// conversationui.IndicatorCrossfadeBox with iOS per-glyph sweep text rendering.
func mobileIndicatorCrossfadeBox(outLabel string, outW, inW, u float32, size float32, sweep *mobileToolSweep, incoming func()) {
	font := mobileStatusFont(size)
	lineHeight := mobileStatusLineHeight(font)
	ink := mobilePalette.secondary
	conversationui.IndicatorCrossfadeBox(lineHeight, outW, inW, func() float32 { return u }, incoming, func(outAlpha func() float32) {
		if outLabel == "" {
			return
		}
		outGlyphs := ui.Shape(outLabel, font)
		mobileInlineText(outLabel, font, outW, func(p *ui.Painter, r ui.Rect, baseline float32) {
			sweep.text(p, outGlyphs, r.X, baseline, ink)
		}).Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Opacity(outAlpha))
	})
}

// Keep a single accessible label while the two suffixes share the same origin.
func mobileToolPhaseTransition(from, to string, font ui.Font, u float32, sweep *mobileToolSweep, revealingGroup bool) {
	phase := conversationui.NewToolPhaseTransition(from, to, font, mobileSingleLineTextWidth)
	phase.RevealingGroup = revealingGroup
	ink := mobilePalette.secondary
	mobileInlineText(to, font, phase.Width(u), func(p *ui.Painter, r ui.Rect, baseline float32) {
		phase.Draw(p, r.X, baseline, u, ink, sweep.text)
	})
}

func mobileIndicatorCrossfadeLabel(outLabel, inLabel string, size, u float32, sweep *mobileToolSweep) {
	font := mobileStatusFont(size)
	outW := mobileSingleLineTextWidth(outLabel, font)
	inW := mobileSingleLineTextWidth(inLabel, font)
	ink := mobilePalette.secondary
	inGlyphs := ui.Shape(inLabel, font)
	mobileIndicatorCrossfadeBox(outLabel, outW, inW, u, size, sweep, func() {
		mobileInlineText(inLabel, font, inW, func(p *ui.Painter, r ui.Rect, baseline float32) {
			sweep.text(p, inGlyphs, r.X, baseline, ink)
		})
	})
}

func mobileIndicatorIconCrossfade(settledIcon *ui.SVG, label string, font ui.Font, settledAlpha, liveWeight float32, sweep *mobileToolSweep, visualPhase time.Time, glideFn func(ui.Rect) s.Transform) {
	lineHeight := mobileStatusLineHeight(font)
	conversationui.IndicatorIconCrossfadeSlot(
		mobileToolGlyphSlot,
		lineHeight,
		0,
		func() float32 { return settledAlpha },
		nil,
		func() float32 { return liveWeight },
		func(a func() float32) {
			mobileToolGlyph(settledIcon, label, font).Style(s.Opacity(a))
		},
		nil,
		func(a func() float32) ui.Element {
			return mobileToolStatusDotAt(label, font, sweep, visualPhase).Style(s.Opacity(a))
		},
		glideFn,
	)
}

func mobileBreathingInkAt(p *ui.Painter, ink s.Color, pulse bool, visualPhase time.Time) s.Color {
	if !pulse {
		return ink
	}
	alpha := conversationui.IndicatorBreathingAlpha(p.Now(), visualPhase, pulse, false)
	if !mobileAppBackgrounded.Load() {
		p.AnimationFrameRate(30)
	}
	return ink.Alpha(alpha)
}

func mobileToolStatusDotAt(title string, font ui.Font, sweep *mobileToolSweep, visualPhase time.Time) ui.Element {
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
		font,
		conversationui.IndicatorMetrics{Ascent: m.ascent, Descent: m.descent, LineHeight: mobileStatusLineHeight(font)},
		transcriptGlyphSlot,
		size,
		m.center,
		mobileIndicatorGreen,
		true,
		phase,
		nil,
		sweep.color,
		mobileAppBackgrounded.Load,
	).PassThrough(true)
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
