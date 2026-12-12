package ui

import (
	"slices"
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/domain"
)

type toolStopMotion struct {
	stop       *sessionStop
	started    time.Time
	folded     bool
	tickCancel func()
}

func (m *toolStopMotion) fraction(now time.Time) float32 {
	return footerHandoffFraction(m.started, now)
}

func (m *toolStopMotion) clearTick() {
	if m != nil && m.tickCancel != nil {
		m.tickCancel()
		m.tickCancel = nil
	}
}

func (v *View) syncToolStopMotion() {
	c := n.Current()
	m, arrivals := v.Model, v.toolArrivals
	if arrivals == nil || arrivals.session != m.SessionID || arrivals.epoch != m.ConnectionEpoch {
		return
	}
	if v.reduceMotion || !m.Connected || v.historyBaseline || m.FoldToolHistory[m.SessionID] {
		arrivals.toolStop.clearTick()
		arrivals.toolStop = nil
		return
	}
	pending := v.pendingToolStop(m.SessionID)
	sid := m.SessionID
	if motion := arrivals.toolStop; motion != nil {
		if motion.stop.problem == "" && motion.fraction(c.Now()) < 1 {
			interrupted := slices.ContainsFunc(m.Details[sid].Turns, func(turn domain.Turn) bool {
				return turn.ID == motion.stop.turn && turn.Status == domain.ExecutionInterrupted
			})
			if pending == motion.stop || interrupted {
				if motion.tickCancel == nil {
					remaining := max(time.Millisecond, steerFooterDuration-c.Now().Sub(motion.started))
					motion.tickCancel = c.After(remaining, func() {
						motion.tickCancel = nil
						v.bump(v.transcriptRev(sid))
					})
				}
				return
			}
		}
		motion.clearTick()
		arrivals.toolStop = nil
	}
	if pending != nil && pending.toolGroup != "" && v.runningGroup == pending.toolGroup && v.activityTurn == pending.turn {
		motion := &toolStopMotion{stop: pending, started: c.Now(), folded: m.ToolDisclosure(pending.toolGroup).Closed()}
		motion.tickCancel = c.After(steerFooterDuration, func() {
			motion.tickCancel = nil
			v.bump(v.transcriptRev(sid))
		})
		arrivals.toolStop = motion
	}
}

func (v *View) toolStopTransition() *toolStopMotion {
	if v.toolArrivals == nil {
		return nil
	}
	return v.toolArrivals.toolStop
}

func (v *View) toolStopFooter(t *n.Theme, turn domain.Turn) bool {
	c := n.Current()
	pending := v.pendingToolStop(v.Model.SessionID)
	isPending := pending != nil && pending.turn == turn.ID
	motion := v.toolStopTransition()
	if motion != nil && motion.stop.turn != turn.ID {
		motion = nil
	}
	if !isPending && (motion == nil || turn.Status != domain.ExecutionInterrupted) {
		return false
	}
	frame := n.Column().Key("interrupted-reply-footer").Label("回复信息").Style(s.Width(s.Fill), s.Overflow(s.Clip))
	initial := float32(1)
	if motion != nil && motion.folded {
		initial = motion.fraction(c.Now())
	}
	progressSig := n.NewSignal(initial)
	if motion != nil && motion.folded {
		if initial < 1 {
			n.OnFrame(func(f n.Frame) bool {
				p := motion.fraction(f.Now)
				progressSig.Set(p)
				return p < 1
			})
		}
		frame.Style(s.Height(func() s.Length { return s.Px(24 * progressSig.Get()) }))
	}
	opacityFn := func() float32 {
		if motion == nil || !motion.folded {
			return 1
		}
		return max(0, (progressSig.Get()-.25)/.75)
	}
	frame.Children(func() {
		n.Column().Key("natural-content").Style(s.Width(s.Fill), s.NoShrink(true)).Children(func() {
			if isPending {
				replyFooterRow("tool-stop").Style(s.Opacity(opacityFn)).Children(func() {
					n.Text("正在停止").Label("回复状态：正在停止").Style(s.FontSize(11), s.FixedLineHeight(20), s.TextColor(s.Palette.TextMuted))
				})
				return
			}
			replyFooterRow("interrupted").Style(s.Opacity(opacityFn)).Children(func() {
				v.replyFooterSummary(t, turn, nil, "已停止")
			})
		})
	})
	return true
}
