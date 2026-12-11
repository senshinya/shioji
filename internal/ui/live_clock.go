package ui

import (
	"fmt"
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
)

// liveClockText renders a locally advancing elapsed or countdown label via a
// dedicated signal and c.After timer, updating only this Text node on each tick
// without waking or rebuilding any enclosing view.
func liveClockText(
	font n.Font,
	lineHeight float32,
	color s.Color,
	alignRight bool,
	_ string,
	format func(now time.Time) (text string, next time.Duration),
) n.Element {
	c := n.Current()
	if font.Features == "" {
		font.Features = "tnum"
	}
	initial, next := format(c.Now())
	textSig := n.NewSignal(initial)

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
	n.OnCleanup(stop)

	align := s.Start
	if alignRight {
		align = s.End
	}
	return n.Text(textSig).Style(
		fontStyleAttr(font),
		s.FixedLineHeight(lineHeight),
		s.TextColor(color),
		s.Height(lineHeight),
		s.NoShrink(true),
		s.SingleLine(true),
		s.TextAlign(align),
	).Label(textSig)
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
