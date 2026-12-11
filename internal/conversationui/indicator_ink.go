package conversationui

import (
	"fmt"
	"math"
	"time"

	"github.com/egoist/mygo/ui"
)

type IndicatorMetrics struct {
	Ascent, Descent, LineHeight float32
}

// IndicatorDot draws the native baseline-aligned marker and owns its pulse
// clock using IndicatorBreathingAlpha. Callers may supply optional place/tint
// hooks and a background-frame guard (e.g. iOS mobileAppBackgrounded).
func IndicatorDot(
	c *ui.Context,
	font ui.Font,
	metrics IndicatorMetrics,
	slot, size, center float32,
	ink ui.Color,
	pulse bool,
	phase time.Time,
	place func(ui.Rect) ui.Rect,
	tint func(*ui.Painter, ui.Rect, ui.Color) ui.Color,
	skipFrameRate ...func() bool,
) ui.Element {
	dot := ui.RichText(c, ui.Span{Text: "\uFFFC", ObjectWidth: slot, ObjectHeight: metrics.Ascent, ObjectDescent: metrics.Descent}).
		Font(font.Family).FontSize(font.Size).FontWeight(font.Weight).FixedLineHeight(metrics.LineHeight).
		SingleLine().Role(ui.RoleNone).Shrink(0)
	if phase.IsZero() {
		phase = *ui.Local(dot, "indicator-phase", c.Now)
	}
	pulse = pulse && !c.Preferences().ReduceMotion
	var skipRate func() bool
	if len(skipFrameRate) > 0 {
		skipRate = skipFrameRate[0]
	}
	return dot.DrawObjects(func(p *ui.Painter, _ int, bounds ui.Rect) {
		r := ui.Rect{X: bounds.X + (slot-size)/2, Y: bounds.Y + metrics.Ascent + center - size/2, W: size, H: size}
		if place != nil {
			r = place(r)
		}
		color := ink
		if tint != nil {
			color = tint(p, r, color)
		}
		if pulse {
			color = color.Alpha(IndicatorBreathingAlpha(p.Now(), phase, true, false))
			if skipRate == nil || !skipRate() {
				p.AnimationFrameRate(30)
			}
		}
		p.Fill(r, color, size/2)
	})
}

func IndicatorElapsedLabel(elapsed time.Duration) string {
	seconds := int64(max(0, elapsed) / time.Second)
	if seconds < 60 {
		return fmt.Sprintf("%d 秒", seconds)
	}
	return fmt.Sprintf("%d 分 %d 秒", seconds/60, seconds%60)
}

type IndicatorClockStyle struct {
	Font                ui.Font
	Metrics             IndicatorMetrics
	Ink                 ui.Color
	Label, ReservedText string
	Inset               float32
	Place               func() ui.Point
	Paint               func(*ui.Painter, []ui.Glyph, float32, float32, ui.Color)
}

// IndicatorClock shapes on second boundaries and only invalidates layout
// when the measured width changes. Its clock stays independent of the label
// crossfade and can use the same placement as the marker during a glide.
func IndicatorClock(c *ui.Context, start time.Time, finish *time.Time, style IndicatorClockStyle) (ui.Element, float32) {
	elapsedAt := func(now time.Time) time.Duration {
		if finish != nil && !finish.IsZero() {
			return max(0, finish.Sub(start))
		}
		return max(0, now.Sub(start))
	}
	font := style.Font
	font.Features = "tnum"
	label := IndicatorElapsedLabel(elapsedAt(c.Now()))
	widthLabel := label
	if style.ReservedText != "" {
		widthLabel = style.ReservedText
	}
	width, _ := ui.ShapeText(widthLabel, font, 0).Size()
	width += style.Inset
	layout := ui.ShapeText(label, font, 0)
	var glyphs []ui.Glyph
	if style.Paint != nil {
		glyphs = ui.Shape(label, font)
	}
	metrics := style.Metrics
	el := ui.RichText(c, ui.Span{Text: "\uFFFC", ObjectWidth: width, ObjectHeight: metrics.Ascent, ObjectDescent: metrics.Descent}).
		Font(font.Family).FontSize(font.Size).FontFeatures("tnum").FixedLineHeight(metrics.LineHeight).
		TextColor(style.Ink).Label(style.Label).SingleLine().Shrink(0)
	invalidate := c.Services().Invalidate
	el.DrawObjects(func(p *ui.Painter, _ int, r ui.Rect) {
		elapsed := elapsedAt(p.Now())
		if next := IndicatorElapsedLabel(elapsed); next != label {
			label, layout = next, ui.ShapeText(next, font, 0)
			if style.Paint != nil {
				glyphs = ui.Shape(next, font)
			}
			if style.ReservedText == "" {
				if measured, _ := layout.Size(); math.Abs(float64(measured+style.Inset-width)) > .5 {
					invalidate()
				}
			}
		}
		if style.Place != nil {
			offset := style.Place()
			r.X += offset.X
			r.Y += offset.Y
		}
		if style.Paint == nil {
			p.TextLayout(layout, r.X+style.Inset, r.Y+metrics.Ascent-layout.Lines()[0].Ascent, style.Ink)
		} else {
			style.Paint(p, glyphs, r.X+style.Inset, r.Y+metrics.Ascent, style.Ink)
		}
		if finish == nil || finish.IsZero() {
			p.After(time.Second - elapsed%time.Second)
		}
	})
	return el, width
}
