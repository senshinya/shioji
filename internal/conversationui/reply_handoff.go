package conversationui

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const ReplyHandoffDuration = 180 * time.Millisecond

// ReplyHandoff belongs to one mounted transcript. Keep only the last painted
// status, not its running clock, subscriptions or hit targets.
type ReplyHandoff struct {
	turn, caption string
	elapsed       time.Duration
	painted       time.Time
	dotAlpha      float32
}

func (h *ReplyHandoff) Observe(now time.Time, turn, caption string, started, finished *time.Time, phase time.Time) {
	*h = ReplyHandoff{turn: turn, caption: caption, painted: now, dotAlpha: IndicatorBreathingAlpha(now, phase, true, false)}
	h.elapsed = -1
	if started != nil && !started.IsZero() {
		if finished != nil {
			now = *finished
		}
		h.elapsed = max(0, now.Sub(*started))
	}
}

func (h *ReplyHandoff) take(turn string) (ReplyHandoff, string, bool) {
	if turn == "" || h.turn != turn {
		return ReplyHandoff{}, "", false
	}
	last := *h
	*h = ReplyHandoff{}
	c := ui.Current()
	if c.Now().Sub(last.painted) > time.Second || ui.Untrack(c.Preferences).ReduceMotion {
		return ReplyHandoff{}, "", false
	}
	elapsed := ""
	if last.elapsed >= 0 {
		elapsed = IndicatorElapsedLabel(last.elapsed)
	}
	return last, elapsed, true
}

// Crossfade paints the outgoing line out of flow and returns the matching
// opacity for the receipt. Both sides are driven by one animation.
// An offscreen completion or a later history mount has no live line to replace.
func (h *ReplyHandoff) Crossfade(turn string, left, top float32, draw func(caption, elapsed string, dotAlpha float32)) s.Attr {
	last, elapsed, ok := h.take(turn)
	if !ok {
		return s.Of()
	}
	progress := ui.NewAnimated(0, ui.Animation{Duration: ReplyHandoffDuration, Ease: ui.EaseInOut})
	progress.Set(1)
	ui.Show(func() bool { return !progress.Settled() }, func() {
		ui.Row().Key("outgoing-indicator").Style(s.Position(s.Absolute), s.Left(left), s.Top(top),
			s.Align(s.Baseline), s.Gap(ActivityGap), ui.LiveOpacity(func() float32 { return 1 - progress.Get() })).
			IgnoreInput(true).AccessHidden(true).Children(func() { draw(last.caption, elapsed, last.dotAlpha) })
	})
	return ui.LiveOpacity(progress.Get)
}
