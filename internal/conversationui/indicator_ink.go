package conversationui

import (
	"fmt"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type IndicatorMetrics struct {
	Ascent, Descent, LineHeight float32
}

func fontStyleAttr(font ui.Font) s.Attr {
	var attrs [5]s.Attr
	n := 0
	if font.Family != "" {
		attrs[n] = s.Font(font.Family)
		n++
	}
	if font.Size > 0 {
		attrs[n] = s.FontSize(font.Size)
		n++
	}
	if font.Weight > 0 {
		attrs[n] = s.FontWeight(font.Weight)
		n++
	}
	if font.Italic {
		attrs[n] = s.Italic(true)
		n++
	}
	if font.Features != "" {
		attrs[n] = s.FontFeatures(font.Features)
		n++
	}
	return s.Of(attrs[:n]...)
}

// IndicatorDot draws the native baseline-aligned marker and owns its pulse
// clock using IndicatorBreathingAlpha. Callers may supply optional place/tint
// hooks and a background-frame guard (e.g. iOS mobileAppBackgrounded).
func IndicatorDot(
	font ui.Font,
	metrics IndicatorMetrics,
	slot, size, center float32,
	ink s.Color,
	pulse bool,
	phase time.Time,
	place func(ui.Rect) ui.Rect,
	tint func(*ui.Painter, ui.Rect, s.Color) s.Color,
	skipFrameRate ...func() bool,
) ui.Element {
	if phase.IsZero() {
		phase = ui.Current().Now()
	}
	var skipRate func() bool
	if len(skipFrameRate) > 0 {
		skipRate = skipFrameRate[0]
	}
	return ui.RichText(func() {
		ui.Box().Style(
			s.Width(slot),
			s.Height(metrics.Ascent+metrics.Descent),
			s.BaselineShift(-metrics.Descent),
		).Draw(func(p *ui.Painter, bounds ui.Rect) {
			r := ui.Rect{X: bounds.X + (slot-size)/2, Y: bounds.Y + metrics.Ascent + center - size/2, W: size, H: size}
			if place != nil {
				r = place(r)
			}
			color := ink
			if tint != nil {
				color = tint(p, r, color)
			}
			if pulse && !p.ReduceMotion() {
				color = color.Alpha(IndicatorBreathingAlpha(p.Now(), phase, true, false))
				if skipRate == nil || !skipRate() {
					p.AnimationFrameRate(30)
				}
			}
			p.Fill(r, color, size/2)
		})
	}).Style(
		fontStyleAttr(font),
		s.FixedLineHeight(metrics.LineHeight),
		s.SingleLine(true),
		s.NoShrink(true),
	).Role(ui.RoleNone)
}

func IndicatorElapsedLabel(elapsed time.Duration) string {
	seconds := int64(max(0, elapsed) / time.Second)
	if seconds < 60 {
		return fmt.Sprintf("%d 秒", seconds)
	}
	return fmt.Sprintf("%d 分 %d 秒", seconds/60, seconds%60)
}

type IndicatorNumberStyle struct {
	Font                ui.Font
	Metrics             IndicatorMetrics
	Ink                 s.Color
	Label, ReservedText string
	Inset               float32
	Place               func() ui.Point
	Paint               func(*ui.Painter, []ui.Glyph, float32, float32, s.Color)
}

// IndicatorClock shapes on second boundaries and only updates layout width
// when the measured width changes. Its clock stays independent of the label
// crossfade and can use the same placement as the marker during a glide.
func IndicatorClock(start time.Time, finish *time.Time, style IndicatorNumberStyle) (ui.Element, float32) {
	c := ui.Current()
	style.Font.Features = "tnum"
	if finish != nil && !finish.IsZero() {
		el, width, _ := indicatorNumber(IndicatorCount{current: IndicatorElapsedLabel(finish.Sub(start))}, style)
		return el, width
	}
	// Anchor the roll to the worker's second boundary so a new owner can
	// pick up a tick mid-flight instead of jumping to the final glyph.
	at := func(now time.Time) IndicatorCount {
		elapsed := max(0, now.Sub(start))
		boundary := start.Add(elapsed.Truncate(time.Second))
		count := IndicatorCount{current: IndicatorElapsedLabel(elapsed), changed: boundary}
		if elapsed >= time.Second && now.Sub(boundary) < indicatorRollDuration {
			count.previous = IndicatorElapsedLabel(elapsed - time.Second)
		}
		return count
	}
	el, width, update := indicatorNumber(at(c.Now()), style)
	var cancel func()
	var schedule func()
	schedule = func() {
		wait := time.Second - max(0, c.Now().Sub(start))%time.Second
		cancel = c.After(wait, func() {
			update(at(c.Now()))
			schedule()
		})
	}
	schedule()
	ui.OnCleanup(func() { cancel() })
	return el, width
}
