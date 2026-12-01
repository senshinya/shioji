package ui

import (
	"slices"
	"strings"
	"time"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/domain"
)

const steerFooterDuration = 180 * time.Millisecond

type steerFooterHandoff struct {
	input, turn string
	started     time.Time
	tool        *steerToolStatus
	toolOnly    bool
}

type steerToolStatus struct {
	group, label string
	shimmerAt    time.Time
	elapsed      *time.Time
	inline       bool
}

func (h *steerFooterHandoff) fraction(now time.Time) float32 {
	return footerHandoffFraction(h.started, now)
}

func footerHandoffFraction(started, now time.Time) float32 {
	return n.EaseOut(min(1, max(0, float32(now.Sub(started))/float32(steerFooterDuration))))
}

func (v *View) steerFooterTransition() *steerFooterHandoff {
	if v.toolArrivals == nil {
		return nil
	}
	return v.toolArrivals.steerFooter
}

func (v *View) outgoingSteerTool(group string) *steerFooterHandoff {
	if h := v.steerFooterTransition(); h != nil && h.tool != nil && h.toolOnly && !h.tool.inline && h.tool.group == group {
		return h
	}
	return nil
}

// Keep an insertion after a reply out of the transcript until its reply
// boundary is available. The worker's items remain authoritative.
func (v *View) holdSteerMessage(c *n.Context, detail domain.SessionDetail) ([]domain.Item, *domain.Item) {
	items := detail.Items
	m, arrivals := v.Model, v.toolArrivals
	if arrivals == nil {
		return items, nil
	}
	arrivals.heldSteerTurn = ""
	if v.historyBaseline || m.FoldToolHistory[m.SessionID] || !m.Connected ||
		arrivals.session != m.SessionID || arrivals.epoch != m.ConnectionEpoch || detail.History != nil && detail.History.Newer {
		arrivals.steerFooter = nil
		return items, nil
	}
	if handoff := arrivals.steerFooter; handoff != nil {
		at := slices.IndexFunc(items, func(item domain.Item) bool { return item.ID == handoff.input })
		turnActive := slices.ContainsFunc(detail.Turns, func(turn domain.Turn) bool {
			return turn.ID == handoff.turn && turn.Status.Active()
		})
		if handoff.toolOnly && at >= 0 && turnActive && !v.reduceMotion && handoff.fraction(c.Now()) < 1 && !v.stoppingTurn(handoff.turn) {
			item := items[at]
			pending := item.Status == "dispatching" && detail.Session.Status.Active() && !m.UncertainSubmissions[strings.TrimPrefix(item.ID, "input:")]
			if acceptedReplyInput(item) || pending {
				c.AnimationFrame()
				return items, nil
			}
		}
		if !handoff.toolOnly && at >= 0 && turnActive && acceptedReplyInput(items[at]) && !v.stoppingTurn(handoff.turn) {
			if !v.reduceMotion && handoff.fraction(c.Now()) < 1 {
				c.AnimationFrame()
				return items[:at], &items[at]
			}
			if !v.reduceMotion && v.sent == nil {
				// An insertion sent from another client has no composer origin.
				v.sent = &sentMessageMotion{input: handoff.input, origin: m.SessionID, session: m.SessionID,
					epoch: m.ConversationGeneration(), queued: true, focused: true}
			}
			if v.sent != nil && v.sent.input == handoff.input && handoff.tool != nil {
				v.sent.afterToolFooter = true
			}
		}
		arrivals.steerFooter = nil
		return items, nil
	}

	progress := v.runningProgress
	if progress == nil || progress.turn == "" {
		return items, nil
	}
	toolOwnsProgress := v.runningGroup != "" && v.activityTurn == progress.turn
	if !toolOwnsProgress && v.historyRowBounds["turn-footer:"+progress.turn].H <= 0 {
		return items, nil
	}
	replied := false
	for i, item := range items {
		if item.TurnID != progress.turn || item.WorkID != "" {
			continue
		}
		if item.Kind == "assistant" && !domain.HistorySpacer(item) {
			replied = true
			continue
		}
		if item.Kind != "user" {
			continue
		}
		if (replied || toolOwnsProgress) && !arrivals.seen[item.ID] {
			pending := item.Status == "dispatching" && detail.Session.Status.Active() && !m.UncertainSubmissions[strings.TrimPrefix(item.ID, "input:")]
			if acceptedReplyInput(item) || pending && !replied && toolOwnsProgress {
				if v.reduceMotion || v.stoppingTurn(progress.turn) {
					return items, nil
				}
				handoff := &steerFooterHandoff{input: item.ID, turn: progress.turn, started: c.Now(), toolOnly: !replied}
				arrivals.steerFooter = handoff
				c.AnimationFrame()
				if toolOwnsProgress {
					// The outgoing caption keeps its original phase and clock.
					handoff.tool = &steerToolStatus{
						group: v.runningGroup, label: progress.shownToolCaption(),
						shimmerAt: progress.started, elapsed: progress.elapsed,
						inline: v.Model.ToolDisclosure(v.runningGroup).Closed(),
					}
					if handoff.toolOnly {
						return items, nil
					}
				}
				return items[:i], &items[i]
			}
			if pending && replied {
				arrivals.heldSteerTurn = progress.turn
				return items[:i], nil
			}
		}
		if acceptedReplyInput(item) {
			replied = false
		}
	}
	return items, nil
}
