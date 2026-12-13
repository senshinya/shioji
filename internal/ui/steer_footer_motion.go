package ui

import (
	"slices"
	"strings"
	"time"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/conversationui"
	"shioji/internal/domain"
)

const steerFooterDuration = conversationui.IndicatorSteerDuration

type steerFooterHandoff struct {
	input, turn   string
	started       time.Time
	tool          *steerToolStatus
	reasoning     *steerToolStatus
	toolOnly      bool
	originY       float32
	originScrollY float32
	originX       float32
	tickCancel    func()
}

func (h *steerFooterHandoff) clearTick() {
	if h != nil && h.tickCancel != nil {
		h.tickCancel()
		h.tickCancel = nil
	}
}

type steerToolStatus struct {
	group, label string
	shimmerAt    time.Time
	elapsed      *time.Time
	inline       bool
}

func (h *steerFooterHandoff) fraction(now time.Time) float32 {
	return n.EaseOut(h.glideFraction(now))
}

// Sample the same handoff clock even if a virtual row mounts mid-flight.
func (h *steerFooterHandoff) bindFraction() func() float32 {
	p := n.NewSignal(h.fraction(n.Current().Now()))
	if p.Peek() < 1 {
		n.OnFrame(func(f n.Frame) bool {
			u := h.fraction(f.Now)
			p.Set(u)
			return u < 1
		})
	}
	return p.Get
}

func (h *steerFooterHandoff) startAt(now time.Time) {
	if h != nil && h.started.IsZero() {
		h.started = now
	}
}

// The post-layout glide applies its own easing; send it linear time.
func (h *steerFooterHandoff) glideFraction(now time.Time) float32 {
	if h == nil || h.started.IsZero() {
		return 0
	}
	return min(1, max(0, float32(now.Sub(h.started))/float32(steerFooterDuration)))
}

func (h *steerFooterHandoff) outgoingOpacity(now time.Time) float32 {
	return conversationui.SteerOutgoingOpacity(h.fraction(now), h.toolOnly)
}

func (h *steerFooterHandoff) incomingOpacity(now time.Time) float32 {
	return conversationui.SteerIncomingOpacity(h.fraction(now), h.toolOnly)
}

func footerHandoffFraction(started, now time.Time) float32 {
	return conversationui.SteerTransitionFraction(started, now, false)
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

func (v *View) outgoingSteerReasoning(itemID string) *steerFooterHandoff {
	if h := v.steerFooterTransition(); h != nil && h.reasoning != nil && h.reasoning.group == itemID {
		return h
	}
	return nil
}

func (v *View) itemHeldBySteer(id string) bool {
	return v.toolArrivals != nil && v.toolArrivals.heldItems[id]
}

func recordHeldItems(arrivals *toolArrivalState, held []domain.Item) {
	if len(held) == 0 {
		arrivals.heldItems = nil
		return
	}
	if arrivals.heldItems == nil {
		arrivals.heldItems = make(map[string]bool, len(held))
	} else {
		clear(arrivals.heldItems)
	}
	for _, item := range held {
		arrivals.heldItems[item.ID] = true
	}
}

// Keep an insertion after a reply out of the transcript until its reply
// boundary is available. The worker's items remain authoritative.
func (v *View) holdSteerMessage(detail domain.SessionDetail) ([]domain.Item, *domain.Item) {
	c := n.Current()
	items := detail.Items
	m, arrivals := v.Model, v.toolArrivals
	if arrivals == nil {
		return items, nil
	}
	arrivals.heldSteerTurn = ""
	arrivals.heldItems = nil
	if v.historyBaseline || m.FoldToolHistory[m.SessionID] || !m.Connected ||
		arrivals.session != m.SessionID || arrivals.epoch != m.ConnectionEpoch || detail.History != nil && detail.History.Newer {
		arrivals.steerFooter.clearTick()
		arrivals.steerFooter = nil
		return items, nil
	}
	sid := m.SessionID
	scheduleHandoff := func(h *steerFooterHandoff) {
		if h == nil || h.tickCancel != nil {
			return
		}
		remaining := steerFooterDuration + 16*time.Millisecond
		if !h.started.IsZero() {
			remaining = max(time.Millisecond, steerFooterDuration-c.Now().Sub(h.started))
		}
		h.tickCancel = c.After(remaining, func() {
			h.tickCancel = nil
			v.bump(v.transcriptRev(sid))
		})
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
				scheduleHandoff(handoff)
				return items, nil
			}
		}
		if !handoff.toolOnly && at >= 0 && turnActive && acceptedReplyInput(items[at]) && !v.stoppingTurn(handoff.turn) {
			if !v.reduceMotion && handoff.fraction(c.Now()) < 1 {
				scheduleHandoff(handoff)
				recordHeldItems(arrivals, items[at:])
				return items[:at], &items[at]
			}
			if !v.reduceMotion && v.motionForInput(handoff.input) == nil && v.sent == nil {
				// An insertion sent from another client has no composer origin.
				v.sent = &sentMessageMotion{input: handoff.input, origin: m.SessionID, session: m.SessionID,
					epoch: m.ConversationGeneration(), queued: true, focused: true}
			}
			if motion := v.motionForInput(handoff.input); motion != nil {
				motion.afterToolFooter = true
			}
		}
		handoff.clearTick()
		arrivals.steerFooter = nil
		return items, nil
	}

	progress := v.runningProgress
	if progress == nil || progress.turn == "" {
		return items, nil
	}
	toolOwnsProgress := v.runningGroup != "" && v.activityTurn == progress.turn
	reasoningOwnsProgress := !toolOwnsProgress && v.runningReasoning != "" && v.activityTurn == progress.turn
	delegatedProgress := toolOwnsProgress || reasoningOwnsProgress
	if !delegatedProgress && v.historyRowBounds["turn-footer:"+progress.turn].H <= 0 {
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
		if (replied || delegatedProgress) && !arrivals.seen[item.ID] {
			pending := item.Status == "dispatching" && detail.Session.Status.Active() && !m.UncertainSubmissions[strings.TrimPrefix(item.ID, "input:")]
			if acceptedReplyInput(item) || pending && !replied && delegatedProgress {
				if v.reduceMotion || v.stoppingTurn(progress.turn) {
					return items, nil
				}
				started := c.Now()
				if !replied {
					started = time.Time{}
				}
				handoff := &steerFooterHandoff{input: item.ID, turn: progress.turn, started: started, toolOnly: !replied}
				arrivals.steerFooter = handoff
				scheduleHandoff(handoff)
				if toolOwnsProgress {
					// The outgoing caption keeps its original phase and clock.
					inline := v.Model.ToolDisclosure(v.runningGroup).Closed()
					handoff.tool = &steerToolStatus{
						group: v.runningGroup, label: progress.shownToolCaption(),
						shimmerAt: progress.started, elapsed: progress.elapsed,
						inline: inline,
					}
					if handoff.toolOnly {
						originKey := v.runningGroup + ":status"
						if inline {
							originKey = v.runningGroup
						}
						if r, ok := v.historyRowBounds[originKey]; ok && r.Y > 0 {
							handoff.originY = r.Y
							handoff.originScrollY = v.historyScrollY
						}
						return items, nil
					}
				} else if reasoningOwnsProgress {
					handoff.reasoning = &steerToolStatus{
						group: v.runningReasoning, label: "正在思考",
						shimmerAt: progress.started, elapsed: progress.elapsed,
					}
					if handoff.toolOnly {
						if r, ok := v.historyRowBounds[v.runningReasoning]; ok && r.Y > 0 {
							handoff.originY = r.Y
							handoff.originScrollY = v.historyScrollY
						}
						return items, nil
					}
				}
				recordHeldItems(arrivals, items[i:])
				return items[:i], &items[i]
			}
			if pending && replied {
				arrivals.heldSteerTurn = progress.turn
				recordHeldItems(arrivals, items[i:])
				return items[:i], nil
			}
		}
		if acceptedReplyInput(item) {
			replied = false
		}
	}
	return items, nil
}
