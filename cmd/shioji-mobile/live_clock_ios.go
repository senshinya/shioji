package main

import (
	"fmt"
	"math"
	"time"

	"github.com/egoist/mygo/ui"
)

// mobileLiveClock paints a locally advancing elapsed or countdown label on the
// GPU via mobileInlineText without rebuilding the enclosing view on every tick.
// Layout invalidates only when the shaped width actually changes.
func mobileLiveClock(
	c *ui.Context,
	font ui.Font,
	color ui.Color,
	alignRight bool,
	format func(now time.Time) (text string, next time.Duration),
) ui.Element {
	if font.Features == "" {
		font.Features = "tnum"
	}
	sample, _ := format(c.Now())
	layout := ui.ShapeText(sample, font, 0)
	width, _ := layout.Size()
	glyphs := ui.Shape(sample, font)
	value := sample
	invalidate := c.Services().Invalidate
	return mobileInlineText(c, sample, font, width, func(p *ui.Painter, r ui.Rect, rowBaseline float32) {
		now := p.Now()
		nextVal, nextWait := format(now)
		if nextVal != value {
			value = nextVal
			layout = ui.ShapeText(value, font, 0)
			glyphs = ui.Shape(value, font)
			if measured, _ := layout.Size(); math.Abs(float64(measured-width)) > .5 {
				invalidate()
			}
		}
		x := r.X
		if alignRight {
			actualW, _ := layout.Size()
			x = r.X + r.W - actualW
		}
		p.Glyphs(glyphs, x, rowBaseline, color)
		if nextWait > 0 {
			p.After(nextWait)
		}
	}).Shrink(0)
}

func mobileNextSecondTick(elapsed time.Duration) time.Duration {
	if elapsed < 0 {
		elapsed = 0
	}
	rem := time.Second - elapsed%time.Second
	if rem < time.Millisecond {
		rem = time.Millisecond
	}
	return rem
}

func mobileFormatRetryCountdown(rem time.Duration) (string, time.Duration) {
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

func mobileFormatSidebarElapsed(elapsed time.Duration) string {
	if elapsed < 0 {
		elapsed = 0
	}
	sec := int(elapsed.Seconds())
	if sec >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", sec/3600, (sec%3600)/60, sec%60)
	}
	return fmt.Sprintf("%02d:%02d", sec/60, sec%60)
}
