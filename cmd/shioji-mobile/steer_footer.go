//go:build ios || android

package main

import (
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"shioji/internal/conversationui"
	"shioji/internal/domain"
	"shioji/internal/mobileclient"
)

type steerToolStatus struct {
	groupKey      string
	phase         string
	started       *time.Time
	originY       float32
	originScrollY float32
}

type steerFooterHandoff struct {
	scope               replyHistoryScope
	runningTurn, after  string
	runningDelegated    bool
	runningTool         *steerToolStatus
	runningReasoning    *steerToolStatus
	insertion, released string
	insertionTurn       string
	localInput          string
	localInsertion      bool
	toolOnly            bool
	tool                *steerToolStatus
	reasoning           *steerToolStatus
	started             time.Time
	seen                map[string]bool
	heldItems           map[string]bool
	holdingDispatch     bool
	tickCancel          func()
	onTick              func()
}

func (s *steerFooterHandoff) clearTick() {
	if s != nil && s.tickCancel != nil {
		s.tickCancel()
		s.tickCancel = nil
	}
}

func (s *steerFooterHandoff) active(now time.Time) bool {
	return s != nil && s.insertion != "" && now.Sub(s.started) < mobileReplyFade
}

func (s *steerFooterHandoff) holding(now time.Time) bool {
	return s != nil && (s.holdingDispatch || (s.active(now) && !s.toolOnly))
}

func (s *steerFooterHandoff) progress() float32 {
	c := ui.Current()
	if s == nil || !s.active(c.Now()) {
		return 1
	}
	return conversationui.SteerTransitionFraction(s.started, c.Now(), ui.Untrack(c.Preferences).ReduceMotion)
}

func (s *steerFooterHandoff) outgoingOpacity() float32 {
	c := ui.Current()
	if s == nil || !s.active(c.Now()) {
		return 0
	}
	return conversationui.SteerOutgoingOpacity(s.progress(), s.toolOnly)
}

func (s *steerFooterHandoff) incomingOpacity() float32 {
	c := ui.Current()
	if s == nil || !s.active(c.Now()) {
		return 1
	}
	return conversationui.SteerIncomingOpacity(s.progress(), s.toolOnly)
}

func (s *steerFooterHandoff) itemHeld(id string) bool {
	return s != nil && s.heldItems[id]
}

func (s *steerFooterHandoff) recordHeldRows(rows []mobileclient.TranscriptRow, items []domain.Item) {
	if len(rows) == 0 {
		return
	}
	if s.heldItems == nil {
		s.heldItems = make(map[string]bool)
	}
	for _, row := range rows {
		if row.Footer != "" {
			continue
		}
		for idx := row.First; idx < row.End && idx < len(items); idx++ {
			if id := items[idx].ID; id != "" {
				s.heldItems[id] = true
			}
		}
	}
}

func (s *steerFooterHandoff) recordSeen(rows []mobileclient.TranscriptRow, items []domain.Item) {
	if s.seen == nil {
		s.seen = make(map[string]bool)
	}
	for _, row := range rows {
		if row.Footer != "" {
			continue
		}
		for idx := row.First; idx < row.End && idx < len(items); idx++ {
			if items[idx].Kind == "user" && items[idx].ID != "" {
				s.seen[items[idx].ID] = true
			}
		}
	}
}

func (s *steerFooterHandoff) project(scope replyHistoryScope, rows []mobileclient.TranscriptRow, items []domain.Item, uncertain map[string]bool, enabled bool, onHandoff func(insertionID string), localInput string) []mobileclient.TranscriptRow {
	c := ui.Current()
	if !enabled || ui.Untrack(c.Preferences).ReduceMotion || !s.scope.sameSteerScope(scope) {
		s.clearTick()
		onTick := s.onTick
		*s = steerFooterHandoff{scope: scope, onTick: onTick}
		s.recordSeen(rows, items)
		return rows
	}
	s.scope = scope
	if localInput != "" {
		s.localInput = localInput
	}
	localInput = s.localInput
	s.holdingDispatch = false
	clear(s.heldItems)
	if s.insertion != "" && c.Now().Sub(s.started) >= mobileReplyFade {
		s.released, s.insertion = s.insertion, ""
		s.localInsertion = false
		s.insertionTurn = ""
		s.toolOnly, s.tool, s.reasoning = false, nil, nil
		s.recordSeen(rows, items)
		return rows
	}
	if s.insertion == "" && s.runningTurn != "" {
		turn, after, delegated := s.runningTurn, s.after, s.runningDelegated
		tool, reasoning := s.runningTool, s.runningReasoning
		s.runningTurn, s.after, s.runningDelegated = "", "", false
		s.runningTool, s.runningReasoning = nil, nil
		for _, row := range rows {
			if row.Footer == turn && row.Receipt.AfterInput == after && row.Receipt.BeforeInput != "" && row.Receipt.BeforeInput != s.released &&
				(!delegated || len(row.Receipt.Reply) != 0) {
				s.insertion, s.started = row.Receipt.BeforeInput, c.Now()
				s.localInsertion = s.insertion == localInput
				s.insertionTurn = turn
				// Keep any active delegated tool/reasoning status so it fades out
				// smoothly alongside the intermediate prose receipt instead of snapping off.
				s.toolOnly, s.tool, s.reasoning = false, tool, reasoning
				if onHandoff != nil {
					onHandoff(s.insertion)
				}
				break
			}
		}
		if s.insertion == "" && delegated {
			// Tool-only or empty-reasoning steers have no prose summary boundary;
			// hand off when an accepted same-turn user input arrives, and hold a
			// local dispatching input until confirmed or rejected.
			for i, row := range slices.Backward(rows) {
				if row.Footer != "" {
					continue
				}
				item := items[row.First]
				if item.TurnID != turn {
					break
				}
				if item.ID == after {
					break
				}
				if item.Kind == "user" && item.WorkID == "" && (!s.seen[item.ID] || item.ID == localInput) {
					if (item.Status == "" || item.Status == "sent") && item.ID != s.released {
						s.insertion, s.started = item.ID, c.Now()
						s.insertionTurn = turn
						s.toolOnly, s.tool, s.reasoning = true, tool, reasoning
						break
					}
					if item.ID != localInput && item.Status == "dispatching" && !uncertain[strings.TrimPrefix(item.ID, "input:")] {
						s.runningTurn, s.after, s.runningDelegated = turn, after, true
						s.runningTool, s.runningReasoning = tool, reasoning
						s.holdingDispatch = true
						s.recordHeldRows(rows[i:], items)
						var kept []mobileclient.TranscriptRow
						if last := rows[len(rows)-1]; last.Footer == turn && last.Receipt.BeforeInput == "" {
							kept = append(rows[:i:i], last)
						} else {
							kept = rows[:i:i]
						}
						s.recordSeen(kept, items)
						return kept
					}
				}
			}
		}
		if s.insertion == "" && len(rows) != 0 {
			live := rows[len(rows)-1]
			if live.Footer == turn && live.Receipt.BeforeInput == "" && live.Receipt.AfterInput == after && len(live.Receipt.Reply) != 0 {
				// A local dispatch can be journaled before the harness accepts
				// it. Keep it out of the transition until that result is known.
				for i, row := range slices.Backward(rows[:len(rows)-1]) {
					if row.Footer == "" && items[row.First].TurnID == turn {
						item := items[row.First]
						if item.ID != localInput && item.Kind == "user" && item.Status == "dispatching" && !uncertain[strings.TrimPrefix(item.ID, "input:")] {
							s.runningTurn, s.after = turn, after
							s.holdingDispatch = true
							s.recordHeldRows(rows[i:len(rows)-1], items)
							kept := append(rows[:i:i], live)
							s.recordSeen(kept, items)
							return kept
						}
						break
					}
				}
			}
		}
	}
	if s.insertion != "" {
		cut := slices.IndexFunc(rows, func(row mobileclient.TranscriptRow) bool {
			return row.Footer == "" && items[row.First].ID == s.insertion
		})
		if cut >= 0 {
			if s.onTick != nil && s.tickCancel == nil {
				remaining := mobileReplyFade - c.Now().Sub(s.started)
				if remaining > 0 {
					wake := s.onTick
					// A plain reply fades through its retained transition. Only
					// delegated status rows sample a changing height or glide.
					if s.toolOnly || s.tool != nil || s.reasoning != nil {
						remaining = min(remaining, 16*time.Millisecond)
					}
					s.tickCancel = c.After(remaining, func() {
						s.tickCancel = nil
						wake()
					})
				}
			}
			if s.toolOnly {
				// Tool-only and empty-reasoning handoffs fade the old status out
				// and the new footer in while the steered message mounts directly.
				s.recordSeen(rows, items)
				return rows
			}
			// Keep local input already on screen while the old progress turns into
			// its summary. Hold new output until the handoff finishes.
			if onHandoff != nil {
				onHandoff(s.insertion)
			}
			if s.localInsertion {
				cut++
			}
			s.recordHeldRows(rows[cut:], items)
			kept := rows[:cut]
			s.recordSeen(kept, items)
			return kept
		}
		s.insertion, s.insertionTurn = "", ""
		s.localInsertion = false
		s.toolOnly, s.tool, s.reasoning = false, nil, nil
	}
	s.recordSeen(rows, items)
	return rows
}

func (s *steerFooterHandoff) observeRunning(row mobileclient.TranscriptRow) {
	s.runningTurn, s.after, s.runningDelegated = row.Footer, row.Receipt.AfterInput, false
	s.runningTool, s.runningReasoning = nil, nil
}

func (s *steerFooterHandoff) observeDelegated(turn, after string, tool, reasoning *steerToolStatus) {
	s.runningTurn, s.after, s.runningDelegated = turn, after, true
	s.runningTool, s.runningReasoning = tool, reasoning
}
