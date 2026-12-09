package ui

import (
	"fmt"
	"math"
	"time"

	n "github.com/egoist/mygo/ui"
)

// liveClockText paints a locally advancing elapsed or countdown label on the GPU
// without rebuilding the enclosing View on every tick. It triggers a layout
// invalidation only when the shaped width actually changes (e.g. "59 秒" -> "1 分 0 秒").
func liveClockText(
	c *n.Context,
	font n.Font,
	lineHeight float32,
	color n.Color,
	alignRight bool,
	sampleGlyph string,
	format func(now time.Time) (text string, next time.Duration),
) n.Element {
	if font.Features == "" {
		font.Features = "tnum"
	}
	sample, _ := format(c.Now())
	width, _ := n.ShapeText(sample, font, 0).Size()
	if sampleGlyph == "" {
		sampleGlyph = "秒"
	}
	m := inlineFontMetrics(sampleGlyph, font)
	clock := n.RichText(c, n.Span{Text: "￼", ObjectWidth: width, ObjectHeight: m.ascent, ObjectDescent: m.descent}).
		Font(font.Family).FontSize(font.Size).FontWeight(font.Weight).FontFeatures(font.Features).
		FixedLineHeight(lineHeight).TextColor(color).Height(lineHeight).Shrink(0).SingleLine().Label(sample)
	invalidate := c.Services().Invalidate
	var text string
	var layout *n.TextLayout
	clock.DrawObjects(func(p *n.Painter, _ int, r n.Rect) {
		now := p.Now()
		value, next := format(now)
		if value != text || layout == nil {
			layout = n.ShapeText(value, font, 0)
			text = value
			if actual, _ := layout.Size(); math.Abs(float64(actual-width)) > .5 {
				invalidate()
			}
		}
		if layout != nil && len(layout.Lines()) > 0 {
			x := r.X
			if alignRight {
				actualW, _ := layout.Size()
				x = r.X + r.W - actualW
			}
			p.TextLayout(layout, x, r.Y+m.ascent-layout.Lines()[0].Ascent, color)
		}
		if next > 0 {
			p.After(next)
		}
	})
	return clock
}

func nextSecondTick(elapsed time.Duration) time.Duration {
	if elapsed < 0 {
		elapsed = 0
	}
	rem := time.Second - elapsed%time.Second
	if rem < time.Millisecond {
		rem = time.Millisecond
	}
	return rem
}

func formatRetryCountdown(rem time.Duration) (string, time.Duration) {
	if rem <= 0 {
		return "即将重试", 0
	}
	totalSecs := int64(math.Ceil(rem.Seconds()))
	nextThreshold := time.Duration(totalSecs-1) * time.Second
	wait := rem - nextThreshold + time.Millisecond
	if wait < time.Millisecond {
		wait = time.Millisecond
	}
	if totalSecs < 60 {
		return fmt.Sprintf("%ds 后", totalSecs), wait
	}
	return fmt.Sprintf("%d分%02d秒 后", totalSecs/60, totalSecs%60), wait
}

func nextCountdownBoundary(rem time.Duration) time.Duration {
	if rem <= 0 {
		return 0
	}
	totalSecs := int64(math.Ceil(rem.Seconds()))
	var nextThreshold time.Duration
	switch {
	case totalSecs < 60:
		nextThreshold = time.Duration(totalSecs-1) * time.Second
	case totalSecs < 24*3600:
		mins := totalSecs / 60
		nextThreshold = time.Duration(mins*60-1) * time.Second
	default:
		hours := totalSecs / 3600
		nextThreshold = time.Duration(hours*3600-1) * time.Second
	}
	wait := rem - nextThreshold + time.Millisecond
	if wait < time.Millisecond {
		wait = time.Millisecond
	}
	return wait
}

func nextRelativeAgoBoundary(elapsed time.Duration) time.Duration {
	if elapsed < 0 {
		elapsed = 0
	}
	switch {
	case elapsed < 30*time.Second:
		return 30*time.Second - elapsed + time.Millisecond
	case elapsed < time.Hour:
		return time.Minute - elapsed%time.Minute + time.Millisecond
	case elapsed < 24*time.Hour:
		return time.Hour - elapsed%time.Hour + time.Millisecond
	default:
		return 24*time.Hour - elapsed%(24*time.Hour) + time.Millisecond
	}
}
