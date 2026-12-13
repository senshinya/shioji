//go:build ios || android

package main

import (
	"fmt"
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// mobileLiveClock renders a locally advancing elapsed or countdown label via a
// dedicated signal and c.After timer, updating only this Text node on each tick
// without waking or rebuilding any enclosing view.
func mobileLiveClock(
	font ui.Font,
	color s.Color,
	alignRight bool,
	format func(now time.Time) (text string, next time.Duration),
) ui.Element {
	c := ui.Current()
	if font.Features == "" {
		font.Features = "tnum"
	}
	initial, next := format(c.Now())
	textSig := ui.NewSignal(initial)

	var cancel func()
	stop := func() {
		if cancel != nil {
			cancel()
			cancel = nil
		}
	}
	var schedule func(time.Duration)
	schedule = func(wait time.Duration) {
		if wait <= 0 {
			return
		}
		cancel = c.After(wait, func() {
			cancel = nil
			val, nextWait := format(c.Now())
			textSig.Set(val)
			schedule(nextWait)
		})
	}
	schedule(next)
	ui.OnCleanup(stop)

	align := s.Start
	if alignRight {
		align = s.End
	}
	lineHeight := mobileStatusLineHeight(font)
	return ui.Text(textSig).Style(
		fontStyleAttr(font),
		s.FixedLineHeight(lineHeight),
		s.TextColor(color),
		s.Height(lineHeight),
		s.NoShrink(true),
		s.SingleLine(true),
		s.TextAlign(align),
	).Label(textSig)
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
