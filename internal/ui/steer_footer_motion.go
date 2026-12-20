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
	input, turn                 string
	started                     time.Time
	toolGroup, reasoning, label string
	processHeader               string
	inline                      bool
	direct                      bool // Glide to the footer without delaying the bubble.
	keepProgress                bool
	originY                     float32
	originScrollY               float32
	originX                     float32
	tickCancel                  func()
}

func (h *steerFooterHandoff) clearTick() {
	if h != nil && h.tickCancel != nil {
		h.tickCancel()
		h.tickCancel = nil
	}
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

// The direct glide starts on its first painted frame. A reply summary
// already has an acceptance time and its own scheduled release.
func (v *View) bindSteerGlide(h *steerFooterHandoff) *n.Signal[float32] {
	sid := v.Model.SessionID
	u := n.NewSignal(h.glideFraction(n.Current().Now()))
	n.OnFrame(func(f n.Frame) bool {
		h.startAt(f.Now)
		u.Set(h.glideFraction(f.Now))
		if u.Peek() < 1 {
			return true
		}
		if h.direct {
			v.bump(v.transcriptRev(sid))
		}
		return false
	})
	return u
}

func (h *steerFooterHandoff) startAt(now time.Time) {
	if h != nil && h.started.IsZero() {
		h.started = now
	}
}

// The post-layout glide applies its own easing; send it linear time.
func (h *steerFooterHandoff) glideFraction(now time.Time) float32 {
	if h == nil {
		return 0
	}
	return conversationui.SteerGlideFraction(h.started, now)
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
	if h := v.steerFooterTransition(); h != nil && h.direct && !h.inline && h.toolGroup == group {
		return h
	}
	return nil
}

func (v *View) outgoingSteerReasoning(itemID string) *steerFooterHandoff {
	if h := v.steerFooterTransition(); h != nil && h.direct && h.reasoning == itemID {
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
	// An insertion sent from another client has no composer origin.
	beginRemote := func(input string) {
		if v.sent == nil && v.motionForInput(input) == nil {
			v.sent = &sentMessageMotion{input: input, origin: sid, session: sid, epoch: m.ConversationGeneration(), queued: true, focused: true}
		}
	}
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
		if handoff.direct && at >= 0 && turnActive && !v.reduceMotion && handoff.fraction(c.Now()) < 1 && !v.stoppingTurn(handoff.turn) {
			item := items[at]
			pending := item.Status == "dispatching" && detail.Session.Status.Active() && !m.UncertainSubmissions[strings.TrimPrefix(item.ID, "input:")]
			if acceptedReplyInput(item) || pending {
				scheduleHandoff(handoff)
				return items, nil
			}
		}
		if !handoff.direct && at >= 0 && turnActive && acceptedReplyInput(items[at]) && !v.stoppingTurn(handoff.turn) {
			if !v.reduceMotion && handoff.fraction(c.Now()) < 1 {
				scheduleHandoff(handoff)
				recordHeldItems(arrivals, items[at:])
				return items[:at], &items[at]
			}
			if !v.reduceMotion {
				beginRemote(handoff.input)
			}
			if motion := v.motionForInput(handoff.input); motion != nil {
				motion.afterToolFooter = true
				if handoff.keepProgress {
					motion.opensProgressSpace = !v.reduceMotion
				} else if r := v.historyRowBounds["reply-before:"+handoff.input]; r.Y > 0 {
					motion.footerOriginY = r.Y + steerSummaryHeight
				}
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
	reasoningOwnsProgress := v.runningReasoning != "" && v.activityTurn == progress.turn && v.indicatorState.PrevOwner.Kind == conversationui.IndicatorOwnerEmptyReasoning
	delegatedProgress := toolOwnsProgress || reasoningOwnsProgress
	origin := "turn-footer:" + progress.turn
	var processHeader string
	if list := v.lists[sid]; list != nil && list.process.Live == progress.turn {
		processHeader = list.process.LiveHeader
		origin = processHeader
	}
	if !delegatedProgress && v.historyRowBounds[origin].H <= 0 {
		return items, nil
	}
	replied, hasInput := false, false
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
		// The first authoritative input can arrive after the turn starts.
		// Only animate an additional input or an explicit local steer.
		localSteer := v.sent != nil && v.sent.steer && v.sent.input == item.ID
		// An inline answer already has a surface flying into this row.
		// Move the indicator directly with it, without holding the answer.
		answer := item.ReplyTo != ""
		if !arrivals.seen[item.ID] && (replied || delegatedProgress || hasInput || localSteer) {
			pending := item.Status == "dispatching" && detail.Session.Status.Active() && !m.UncertainSubmissions[strings.TrimPrefix(item.ID, "input:")]
			if acceptedReplyInput(item) || pending && (!replied || answer) {
				if v.reduceMotion || v.stoppingTurn(progress.turn) {
					return items, nil
				}
				list := v.lists[sid]
				before, after := list.ScrollEdges()
				atBottom := list.FollowingEnd() && before > .5 && after < .5
				if localSteer && !v.sent.queued && atBottom {
					// A standalone status already occupies its final slot.
					// Reveal above it without unmounting or gliding it.
					if !replied && !delegatedProgress {
						v.sent.opensProgressSpace = true
						return items, nil
					}
					// During a tool handoff, a separate end scroll would chase
					// changing heights until its deadline and snap to the tail.
					if toolOwnsProgress {
						v.sent.opensProgressSpace = true
					}
				}
				started := c.Now()
				if !replied {
					started = time.Time{}
				}
				handoff := &steerFooterHandoff{
					input: item.ID, turn: progress.turn, started: started, direct: !replied || answer,
					label: progress.shownToolCaption(), originScrollY: v.historyScrollY, processHeader: processHeader,
				}
				originKey := origin
				if toolOwnsProgress {
					handoff.toolGroup = v.runningGroup
					handoff.inline = m.ToolDisclosure(v.runningGroup).Closed()
					originKey = v.runningGroup + ":status"
					if handoff.inline {
						originKey = v.runningGroup
						if state := arrivals.liveStates[originKey]; state != nil {
							handoff.originX = state.captionOffset
						}
					}
				} else if reasoningOwnsProgress {
					handoff.reasoning = v.runningReasoning
					handoff.label = "正在思考"
					originKey = v.runningReasoning
				}
				handoff.originY = v.historyRowBounds[originKey].Y
				handoff.keepProgress = replied && !delegatedProgress && atBottom
				arrivals.steerFooter = handoff
				scheduleHandoff(handoff)
				if handoff.direct {
					if !answer && acceptedReplyInput(item) {
						beginRemote(item.ID)
					}
					return items, nil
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
			replied, hasInput = false, true
		}
	}
	return items, nil
}
