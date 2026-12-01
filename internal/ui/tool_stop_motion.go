package ui

import (
	"slices"
	"time"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/domain"
)

type toolStopMotion struct {
	stop    *sessionStop
	started time.Time
	folded  bool
}

func (m *toolStopMotion) fraction(now time.Time) float32 {
	return footerHandoffFraction(m.started, now)
}

func (v *View) syncToolStopMotion(c *n.Context) {
	m, arrivals := v.Model, v.toolArrivals
	if arrivals == nil || arrivals.session != m.SessionID || arrivals.epoch != m.ConnectionEpoch {
		return
	}
	if v.reduceMotion || !m.Connected || v.historyBaseline || m.FoldToolHistory[m.SessionID] {
		arrivals.toolStop = nil
		return
	}
	pending := v.pendingToolStop(m.SessionID)
	if motion := arrivals.toolStop; motion != nil {
		if motion.stop.problem == "" && motion.fraction(c.Now()) < 1 {
			interrupted := slices.ContainsFunc(m.Details[m.SessionID].Turns, func(turn domain.Turn) bool {
				return turn.ID == motion.stop.turn && turn.Status == domain.ExecutionInterrupted
			})
			if pending == motion.stop || interrupted {
				c.AnimationFrame()
				return
			}
		}
		arrivals.toolStop = nil
	}
	if pending != nil && pending.toolGroup != "" && v.runningGroup == pending.toolGroup && v.activityTurn == pending.turn {
		arrivals.toolStop = &toolStopMotion{stop: pending, started: c.Now(), folded: m.ToolDisclosure(pending.toolGroup).Closed()}
		c.AnimationFrame()
	}
}

func (v *View) toolStopTransition() *toolStopMotion {
	if v.toolArrivals == nil {
		return nil
	}
	return v.toolArrivals.toolStop
}

func (v *View) toolStopFooter(c *n.Context, t *n.Theme, turn domain.Turn) bool {
	pending := v.pendingToolStop(v.Model.SessionID)
	isPending := pending != nil && pending.turn == turn.ID
	motion := v.toolStopTransition()
	if motion != nil && motion.stop.turn != turn.ID {
		motion = nil
	}
	if !isPending && (motion == nil || turn.Status != domain.ExecutionInterrupted) {
		return false
	}
	frame := n.Column(c.Key("interrupted-reply-footer")).Label("回复信息").FillWidth().Clip()
	opacity := float32(1)
	if motion != nil && motion.folded {
		p := motion.fraction(c.Now())
		frame.Height(24 * p)
		opacity = max(0, (p-.25)/.75)
	}
	frame.Children(func() {
		n.Column(c.Key("natural-content")).FillWidth().Shrink(0).Children(func() {
			if isPending {
				replyFooterRow(c, "tool-stop").Opacity(opacity).Children(func() {
					n.Text(c, "正在停止").Label("回复状态：正在停止").FontSize(11).FixedLineHeight(20).TextColor(t.TextMuted)
				})
				return
			}
			replyFooterRow(c, "interrupted").Opacity(opacity).Children(func() {
				v.replyFooterSummary(c, t, turn, nil, "已停止")
			})
		})
	})
	return true
}
