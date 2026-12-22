//go:build ios || android

package main

import (
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"shioji/internal/conversationui"
	"shioji/internal/domain"
	"shioji/internal/mobileclient"
)

type replyHistoryScope struct {
	session, thread, connection string
	snapshot                    int64
	activation                  uint64
}

func (a replyHistoryScope) sameTranscript(b replyHistoryScope) bool {
	return a.session == b.session && a.connection == b.connection && a.snapshot == b.snapshot && a.activation == b.activation
}

func (a replyHistoryScope) sameSession(b replyHistoryScope) bool {
	return a.session != "" && a.session == b.session && a.activation == b.activation
}

func (a replyHistoryScope) sameSteerScope(b replyHistoryScope) bool {
	return a.session != "" && a.session == b.session && a.connection == b.connection && a.activation == b.activation
}

// Keep a high-water mark per visible history window. A virtualized row may be
// new to the view even when it was already present in the worker's history.
type replyTail struct {
	scope                replyHistoryScope
	frame, previousFrame time.Time
	order, previousOrder int64
	motion               mobileReplyMotion
	continuous           bool
	hadHeld              bool
	projection           *mobileTranscriptProjection
	nextReveal           time.Time
	arrivals             map[any]time.Time
	seen                 map[string]bool
	freshItems           map[string]bool
	restored             map[string]bool
	streams              map[string]*mobileReplyPresentation
	reasoningFresh       map[string]bool
	receipts             map[string]time.Time
	requests             map[string]bool
	tick                 *ui.Signal[uint64]
	frameRunning         bool
	afterCancel          func()
}

func (s *replyTail) ensureTick() *ui.Signal[uint64] {
	if s.tick == nil {
		s.tick = ui.NewSignal(uint64(0))
	}
	return s.tick
}

func (s *replyTail) wake() {
	if s != nil && s.tick != nil {
		s.tick.Update(func(v uint64) uint64 { return v + 1 })
	}
}

func (s *replyTail) scheduleWake(c *ui.Context, d time.Duration) {
	if d <= 0 {
		return
	}
	if s.afterCancel != nil {
		s.afterCancel()
	}
	s.afterCancel = c.After(d, func() {
		s.afterCancel = nil
		s.wake()
	})
}

func (s *replyTail) requestFrame() {
	if s == nil || s.frameRunning {
		return
	}
	s.frameRunning = true
	var done bool
	ui.OnFrame(func(_ ui.Frame) bool {
		done = true
		s.frameRunning = false
		s.wake()
		return false
	})
	ui.OnCleanup(func() {
		if !done {
			s.frameRunning = false
		}
	})
}

type mobileReplyMotion struct {
	stream, arrivals, recovering bool
	resume                       bool // an unfinished row may receive live deltas after history mounts
}

type mobileReplyPresentation struct {
	stream       replyStream
	turn         string
	drawnAt      time.Time
	questions    conversationui.InlineQuestions
	mounts       int
	continuation markdown.RevealContinuation
	revealAfter  time.Time
	catchupAt    time.Time
	revealing    bool
}

const mobileReceiptEntrance = 200 * time.Millisecond

func (a *mobileApp) restoreProcessText(sid string, s *replyTail, items []domain.Item) {
	for i := range items {
		item := &items[i]
		if domain.ReasoningSummary(*item) {
			if rs := mobileReasoningStates[mobileItemStateKey{app: a, key: sid + ":" + item.ID}]; rs != nil {
				rs.presented, rs.partPresented, rs.wasEmptyLive = "", nil, false
			}
		} else if item.Kind != "assistant" {
			continue
		}
		if s.restored == nil {
			s.restored = make(map[string]bool)
		}
		s.restored[item.ID] = true
		delete(s.arrivals, item.ID)
	}
}

func (s *replyTail) observe(now time.Time, scope replyHistoryScope, order int64, items []domain.Item, motion mobileReplyMotion, projection *mobileTranscriptProjection, held func(string) bool, turns ...map[string]domain.Turn) {
	restored := s.restored
	s.restored = nil
	continuous := motion.stream && s.motion.stream && s.scope.sameTranscript(scope)
	var turnMap map[string]domain.Turn
	if len(turns) > 0 {
		turnMap = turns[0]
	}
	// Preserve visible item identity across a transient disconnect or history
	// invalidation within the same session so overlapping reconnect catch-up can
	// reveal only newly caught-up suffixes and tail items without fading retained prose.
	if !motion.arrivals {
		clear(s.arrivals)
		clear(s.receipts)
	}
	if !motion.stream && motion.recovering && s.scope.sameSession(scope) && len(s.seen) > 0 {
		clear(s.arrivals)
		clear(s.freshItems)
		for _, entry := range s.streams {
			entry.stream.live = false
			entry.revealing = false
			entry.catchupAt = time.Time{}
		}
		s.previousFrame = s.frame
		s.continuous = false
		s.projection = projection
		s.nextReveal = time.Time{}
		s.scope, s.frame, s.motion = scope, now, motion
		return
	}
	catchup := false
	if !continuous && motion.stream && s.scope.sameSession(scope) && len(s.seen) > 0 {
		for _, item := range items {
			if item.ID != "" && s.seen[item.ID] {
				catchup = true
				break
			}
		}
	}
	revealActive := continuous || catchup
	if !revealActive || s.frame != now {
		s.previousFrame = s.frame
		s.previousOrder, s.continuous = s.order, revealActive
		clear(s.freshItems)
	}
	hasHeld := false
	if held != nil {
		for _, item := range items {
			if held(item.ID) {
				hasHeld = true
				break
			}
		}
	}
	// A new model revision builds a new projection, even when it updates a
	// journal item in place. Reuse the entries between those model updates.
	if !hasHeld && !s.hadHeld && projection != nil && projection == s.projection && motion == s.motion && s.scope.sameTranscript(scope) &&
		(s.nextReveal.IsZero() || now.Before(s.nextReveal)) {
		s.scope = scope
		s.frame = now
		return
	}
	if !revealActive {
		clear(s.streams)
		clear(s.reasoningFresh)
		clear(s.arrivals)
		clear(s.seen)
		clear(s.freshItems)
		clear(s.receipts)
		clear(s.requests)
	}
	s.projection = projection
	s.nextReveal = time.Time{}
	if s.streams == nil {
		s.streams = make(map[string]*mobileReplyPresentation)
		s.receipts = make(map[string]time.Time)
	}
	if s.reasoningFresh == nil {
		s.reasoningFresh = make(map[string]bool)
	}
	nextSeen := make(map[string]bool, len(items))
	known := make(map[string]bool)
	requests := make(map[string]bool, len(s.requests))
	var receiptTurn string
	var receiptUntil time.Time
	visibleOrder := int64(0)
	for _, item := range items {
		if held != nil && held(item.ID) {
			continue
		}
		animate := revealActive && !restored[item.ID]
		if item.ID != "" {
			if animate && !s.seen[item.ID] && (!catchup || item.Order > s.previousOrder) {
				if s.freshItems == nil {
					s.freshItems = make(map[string]bool)
				}
				s.freshItems[item.ID] = true
			}
			nextSeen[item.ID] = true
		}
		if item.Order > visibleOrder {
			visibleOrder = item.Order
		}
		if domain.ReasoningSummary(item) && item.ID != "" {
			if _, seen := s.reasoningFresh[item.ID]; !seen || restored[item.ID] {
				s.reasoningFresh[item.ID] = animate || conversationui.ReasoningSummaryText(item) == ""
			}
			continue
		}
		if item.Kind == "request" || item.Kind == "request_result" {
			hadReceipt, seen := s.requests[item.ID]
			inline := item.Kind == "request" && domain.RequestState(item.Status) == domain.RequestAnswered &&
				domain.HasInlineRequestReceipt(item.Presentation) && len(item.Parts) > 0
			if item.Kind == "request" {
				requests[item.ID] = inline
			}
			if motion.arrivals && revealActive && (inline || item.Kind == "request_result") && s.receipts[item.ID].IsZero() &&
				(item.Order > s.previousOrder || seen && !hadReceipt || s.freshItems[item.ID]) {
				s.receipts[item.ID] = now
			}
			if at := s.receipts[item.ID]; !at.IsZero() {
				receiptTurn = item.TurnID
				receiptUntil = at.Add(mobileReceiptEntrance)
			}
			known[item.ID] = true
			continue
		}
		if item.Kind != "assistant" || item.ID == "" {
			continue
		}
		known[item.ID] = true
		entry := s.streams[item.ID]
		fresh := animate && item.Order > s.previousOrder
		if entry == nil || entry.turn != item.TurnID {
			entry = &mobileReplyPresentation{turn: item.TurnID}
			if fresh && item.TurnID == receiptTurn && now.Before(receiptUntil) {
				entry.revealAfter = receiptUntil
			}
			if catchup && fresh && item.Final && item.Text != "" {
				entry.catchupAt = now
			}
			s.streams[item.ID] = entry
		}
		mounted := entry.mounts > 0 || !entry.drawnAt.IsZero() && (catchup || entry.drawnAt == s.frame || entry.drawnAt == s.previousFrame || entry.drawnAt == now)
		waiting := !entry.revealAfter.IsZero() && now.Before(entry.revealAfter)
		// While waiting to reveal the reply, receive deltas normally but don't
		// establish them as the already painted prefix.
		if waiting {
			entry.revealing = true
			if s.nextReveal.IsZero() || entry.revealAfter.Before(s.nextReveal) {
				s.nextReveal = entry.revealAfter
			}
			continue
		}
		deferred := !entry.revealAfter.IsZero()
		entry.revealAfter = time.Time{}
		itemContinuous := animate && (turnMap == nil || turnMap[item.TurnID].Status != domain.ExecutionInterrupted)
		entry.questions.Observe(len(item.Questions) > 0, itemContinuous && continuous && mounted && motion.arrivals)
		// For a newly caught-up already-final reply, keep full text mounted on frame 0
		// and fade it in instead of pacing characters.
		streamFresh := (fresh && !(catchup && item.Final)) || deferred
		// A virtual list can measure the new row on the next frame. Keep
		// its first chunk pending only during the original entrance.
		if entry.drawnAt.IsZero() && entry.stream.live && !s.arrivals[item.ID].IsZero() {
			streamFresh = true
		}
		// Open the entire first visible row, including its padding. The worker
		// may have sent an empty item earlier, without changing its order.
		if itemContinuous && motion.arrivals && s.motion.stream && s.scope.connection == scope.connection &&
			(streamFresh || s.seen[item.ID] || s.freshItems[item.ID]) &&
			len(item.Questions) == 0 && item.PlanProposal == nil && item.Text != "" && !domain.HistorySpacer(item) &&
			strings.TrimSpace(entry.stream.previous) == "" && s.arrivals[item.ID].IsZero() {
			if s.arrivals == nil {
				s.arrivals = make(map[any]time.Time)
			}
			s.arrivals[item.ID] = now
		}
		added := entry.stream.prepare(now, item, itemContinuous, mounted, streamFresh)
		entry.revealing = entry.stream.live && (added || entry.revealing)
	}
	for id := range s.streams {
		if !known[id] {
			delete(s.streams, id)
		}
	}
	for id := range s.receipts {
		if !known[id] {
			delete(s.receipts, id)
		}
	}
	s.requests = requests
	s.seen = nextSeen
	if hasHeld {
		order = min(order, visibleOrder)
	}
	s.hadHeld = hasHeld
	s.scope, s.frame, s.order, s.motion = scope, now, order, motion
}

func (s *replyTail) holdReceipt(turnID, replyID string) bool {
	if turnID == "" {
		// A legacy reply without a turn owns its own receipt. Another
		// unlinked reply can be streaming without changing this row.
		return s.streams[replyID].holdsReceipt(s, s.previousFrame)
	}
	for _, entry := range s.streams {
		if entry.turn == turnID && entry.holdsReceipt(s, s.previousFrame) {
			return true
		}
	}
	return false
}

func (entry *mobileReplyPresentation) holdsReceipt(tail *replyTail, previousFrame time.Time) bool {
	c := ui.Current()
	if entry == nil || !entry.revealing {
		return false
	}
	if wait := entry.revealAfter.Sub(c.Now()); wait > 0 {
		tail.scheduleWake(c, wait)
		return true
	}
	if entry.mounts > 0 || entry.drawnAt == c.Now() || !entry.drawnAt.IsZero() && entry.drawnAt == previousFrame || entry.stream.appendedAt == c.Now() {
		tail.requestFrame()
		return true
	}
	return false
}

func (s *replyTail) receiptProgress(id string) float32 {
	c := ui.Current()
	at := s.receipts[id]
	if at.IsZero() || ui.Untrack(c.Preferences).ReduceMotion {
		return 1
	}
	progress := min(1, float32(c.Now().Sub(at))/float32(mobileReceiptEntrance))
	if progress < 1 {
		s.requestFrame()
	}
	return ui.EaseOut(max(0, progress))
}

func mobileAppendListReveals(list *mobileTranscriptList, more ...ui.ListReveal) {
	if list == nil || len(more) == 0 {
		return
	}
	var cur []ui.ListReveal
	if list.reveals != nil {
		cur = slices.Clone(list.reveals.Peek())
	}
	list.SetReveals(append(cur, more...))
}

func (s *replyTail) draw(item domain.Item, options *markdown.Options, list *mobileTranscriptList, layout *mobileEmbedLayout, streamSig ...*mobileStreamItemSignals) {
	c := ui.Current()
	var stream replyStream
	catchupOpacity := float32(1)
	var catchupAt time.Time
	entry := s.streams[item.ID]
	if entry != nil {
		if c.Now().Before(entry.revealAfter) {
			s.scheduleWake(c, entry.revealAfter.Sub(c.Now()))
			return
		}
		// Rows first displayed after their update and rows remounted after
		// scrolling start at the received text, even without a model update.
		// Keep stream.live active for unfinished streams so subsequent deltas
		// still animate smoothly after a single dropped/missed frame.
		firstDelta := entry.drawnAt.IsZero() && (entry.stream.appendedAt == c.Now() || entry.stream.live && !s.arrivals[item.ID].IsZero())
		if entry.mounts == 0 && !firstDelta && entry.drawnAt != c.Now() && entry.drawnAt != s.previousFrame {
			entry.stream.initialShown = len(item.Text)
			entry.revealing = false
			if item.Final {
				entry.stream.live = false
			}
		}
		entry.drawnAt = c.Now()
		stream = entry.stream
		stream.continuation = &entry.continuation
		if !entry.catchupAt.IsZero() {
			if ui.Untrack(c.Preferences).ReduceMotion {
				entry.catchupAt = time.Time{}
			} else {
				progress := float32(c.Now().Sub(entry.catchupAt)) / float32(mobileReplyFade)
				if progress >= 1 {
					entry.catchupAt = time.Time{}
				} else {
					catchupAt = entry.catchupAt
					catchupOpacity = .25 + .75*ui.EaseOut(max(0, progress))
				}
			}
		}
	}
	frame := ui.Column().Key("reply-height").Style(style.Width(style.Fill), style.Overflow(style.Clip))
	if !catchupAt.IsZero() {
		opacitySig := ui.NewSignal(catchupOpacity)
		frame.Style(ui.LiveOpacity(opacitySig.Get))
		ui.OnFrame(func(f ui.Frame) bool {
			progress := float32(f.Now.Sub(catchupAt)) / float32(mobileReplyFade)
			if progress >= 1 {
				opacitySig.Set(1)
				if entry != nil {
					entry.catchupAt = time.Time{}
				}
				return false
			}
			opacitySig.Set(.25 + .75*ui.EaseOut(max(0, progress)))
			return true
		})
	}
	watchRevealed := func(md *markdown.ViewElement) {
		if entry == nil || md == nil {
			return
		}
		// Signal-driven Markdown can paint many frames between row builds.
		// Keep the receipt pending until its actual reveal and fade finish.
		entry.mounts++
		ui.OnCleanup(func() {
			entry.mounts--
			if entry.mounts == 0 {
				entry.continuation = markdown.RevealContinuation{}
			}
		})
		entry.revealing = !md.Revealed().Peek()
		ui.Watch(md.Revealed().Get, func(revealed, _ bool) {
			if entry.revealing != !revealed {
				entry.revealing = !revealed
				if revealed {
					s.wake()
				}
			}
		})
	}
	var sig *mobileStreamItemSignals
	if len(streamSig) > 0 {
		sig = streamSig[0]
	}
	// Unfinished rows mounted from history can receive deltas through sig
	// without rebuilding the row or updating the captured stream.
	allowStream := (s.motion.stream || s.motion.resume && sig != nil && !item.Final) && !ui.Untrack(c.Preferences).ReduceMotion
	live := allowStream && (stream.live || sig != nil && !item.Final)
	entering := live && list != nil && list.process.StreamingAnswer(&item) && !s.arrivals[item.ID].IsZero() && entry != nil && entry.mounts == 0
	ch := conversationui.StreamingReplyHeight(frame, func() bool { return live }, entering, func() {
		if layout != nil {
			// Markdown mounts its image blocks later, outside this builder.
			layout.owner = conversationui.CurrentContentHeight()
			layout.diagramDelta = 0
		}
		md := stream.draw(item, options, allowStream, sig)
		if md != nil {
			watchRevealed(md)
		} else if entry != nil && item.Text == "" {
			entry.revealing = false
		}
	})
	ch.OnDelta(func(delta float32) {
		if list != nil && list.el != nil && delta != 0 {
			list.el.ResetFollowBaseline()
		}
	})
	if list != nil && layout != nil && layout.diagramDelta != 0 {
		list.ClearFollowAnimation()
	}
}

func mobileRevealRowKey(displayRows []mobileTranscriptDisplayRow, displayIdx int, item domain.Item) any {
	if displayIdx >= 0 && displayIdx < len(displayRows) && displayRows[displayIdx].kind == mobileRowToolHeading {
		return displayRows[displayIdx].group.Key
	}
	if item.ID != "" {
		return item.ID
	}
	return displayIdx
}

// Subsequent Markdown deltas grow inside the mounted row. Only the arrival
// seeded above, catch-up replies and structured cards need a list reveal.
func (s *replyTail) revealAssistant(item domain.Item) bool {
	entry := s.streams[item.ID]
	return !s.arrivals[item.ID].IsZero() || entry != nil && !entry.catchupAt.IsZero() ||
		len(item.Questions) > 0 || item.Text == "" && len(item.Parts) > 0
}

func (s *replyTail) revealEvents(outReveals *[]ui.ListReveal, process *conversationui.ProcessState, rows []mobileclient.TranscriptRow, items []domain.Item,
	displayRows []mobileTranscriptDisplayRow, baseToDisplay []int, offset int, skip ...func(mobileclient.TranscriptRow) bool) map[any]float32 {
	c := ui.Current()
	if !s.motion.arrivals || ui.Untrack(c.Preferences).ReduceMotion {
		clear(s.arrivals)
		return nil
	}
	fresh := s.continuous && (s.order > s.previousOrder || len(s.freshItems) > 0)
	if !fresh && len(s.arrivals) == 0 {
		return nil
	}
	// If a reconnect or catch-up delivers a burst of >2 new rows in one frame,
	// let them settle in place without stacking simultaneous ListReveal accordions.
	burstFresh := false
	if fresh {
		freshCandidates := 0
		for index, row := range rows {
			if row.Footer != "" || (len(skip) > 0 && skip[0] != nil && skip[0](row)) {
				continue
			}
			item := items[row.First]
			switch item.Kind {
			case "command", "user":
				continue
			case "assistant":
				if !s.revealAssistant(item) {
					continue
				}
			}
			displayIdx := index
			if index < len(baseToDisplay) {
				displayIdx = baseToDisplay[index]
			}
			key := mobileRevealRowKey(displayRows, displayIdx, item)
			if _, entering := s.arrivals[key]; entering {
				continue
			}
			if item.Order > s.previousOrder || (item.ID != "" && s.freshItems[item.ID]) {
				freshCandidates++
				if freshCandidates > 2 {
					burstFresh = true
					break
				}
			}
		}
		if burstFresh {
			clear(s.freshItems)
		}
	}
	var rowProgress map[any]float32
	for index, row := range rows {
		if row.Footer != "" {
			continue
		}
		if len(skip) > 0 && skip[0] != nil && skip[0](row) {
			delete(s.freshItems, items[row.First].ID)
			continue
		}
		item := items[row.First]
		switch item.Kind {
		case "command":
			continue
		case "user":
			if s.arrivals[item.ID].IsZero() {
				continue // only remote insertions are seeded here
			}
		case "assistant":
			if !s.revealAssistant(item) {
				continue
			}
		}
		displayIdx := index
		if index < len(baseToDisplay) {
			displayIdx = baseToDisplay[index]
		}
		listIdx := displayIdx + offset
		key := mobileRevealRowKey(displayRows, displayIdx, item)
		start, entering := s.arrivals[key]
		if !entering {
			if burstFresh {
				continue
			}
			itemFresh := item.Order > s.previousOrder || (item.ID != "" && s.freshItems[item.ID])
			if !fresh || !itemFresh {
				continue
			}
			delete(s.freshItems, item.ID)
			start = c.Now()
			if item.Kind == "request_result" {
				start = s.receipts[item.ID]
				if start.IsZero() {
					continue
				}
			}
			if s.arrivals == nil {
				s.arrivals = make(map[any]time.Time)
			}
			s.arrivals[key] = start
		}
		duration := mobileReplyFade
		if item.Kind == "request" || item.Kind == "request_result" || item.SystemNotice != nil {
			duration = mobileReceiptEntrance
		}
		progress := float32(c.Now().Sub(start)) / float32(duration)
		if progress >= 1 {
			delete(s.arrivals, key)
			continue
		}
		p := ui.EaseOut(progress)
		if rowProgress == nil {
			rowProgress = make(map[any]float32)
		}
		rowProgress[key] = p
		if displayIdx >= 0 && displayIdx < len(displayRows) && displayRows[displayIdx].kind == mobileRowToolHeading {
			heading := displayRows[displayIdx]
			rowProgress[heading.group.Key] = p
			bodyEnd := displayIdx + 1
			for bodyEnd < len(displayRows) {
				d := displayRows[bodyEnd]
				if d.group.Key != heading.group.Key {
					break
				}
				if d.kind == mobileRowToolItem || (d.kind == mobileRowToolStatus && !heading.keepStatus) {
					bodyEnd++
					continue
				}
				break
			}
			if heading.keepStatus && bodyEnd > displayIdx+1 {
				// When the status already has its full height, reveal the heading
				// and tool body in parallel so the heading cannot consume the whole reveal.
				if outReveals != nil {
					*outReveals = append(*outReveals,
						ui.ListReveal{First: listIdx, End: listIdx + 1, Progress: p},
						ui.ListReveal{First: listIdx + 1, End: bodyEnd + offset, Progress: p},
					)
				}
			} else if outReveals != nil {
				*outReveals = append(*outReveals, ui.ListReveal{First: listIdx, End: bodyEnd + offset, Progress: p})
			}
		} else if outReveals != nil && !process.StreamingAnswer(&item) {
			*outReveals = append(*outReveals, ui.ListReveal{First: listIdx, End: listIdx + 1, Progress: p})
		}
		s.requestFrame()
	}
	for key, start := range s.arrivals {
		if c.Now().Sub(start) >= max(mobileReplyFade, mobileReceiptEntrance) {
			delete(s.arrivals, key)
		}
	}
	return rowProgress
}

// Markdown owns pacing, selection and the reveal buffer. Prepare the latest
// reply before layout so its completion row works in either build order.
type replyStream struct {
	continuation *markdown.RevealContinuation
	live         bool
	previous     string
	appendedAt   time.Time
	initialShown int
}

func (s *replyStream) prepare(now time.Time, item domain.Item, live, mounted, fresh bool) bool {
	changed := item.Text != s.previous
	switch {
	case !live:
		s.live = false
		s.initialShown = 0
	case !mounted:
		s.live = fresh
		s.initialShown = 0
	case changed:
		prefix := strings.HasPrefix(item.Text, s.previous)
		s.live = prefix
		if !prefix {
			s.initialShown = 0
		}
	}
	s.previous = item.Text
	if s.live && changed {
		s.appendedAt = now
		return item.Text != ""
	}
	return false
}

func (s replyStream) draw(item domain.Item, options *markdown.Options, allowStream bool, streamSig ...*mobileStreamItemSignals) *markdown.ViewElement {
	if item.Text == "" && (len(streamSig) == 0 || streamSig[0] == nil || streamSig[0].text.Peek() == "") {
		return nil
	}
	opts := cloneMobileMarkdownOptions(options)
	if allowStream {
		opts.Continuation = s.continuation
	}
	if s.live && allowStream {
		opts.Reveal = &markdown.Reveal{Unit: markdown.ByCharacter, Fade: mobileReplyFade, Smooth: true, InitialShown: s.initialShown}
	} else if allowStream && !item.Final && len(streamSig) > 0 && streamSig[0] != nil {
		// Unfinished assistant items keep streaming via signal without rebuilding the row:
		// show the initial prefix at once via InitialShown, then reveal appended deltas smoothly.
		opts.Reveal = &markdown.Reveal{Unit: markdown.ByCharacter, Fade: mobileReplyFade, Smooth: true, InitialShown: len(item.Text)}
	} else {
		opts.Reveal = &markdown.Reveal{Unit: markdown.AtOnce, Fade: -1}
	}
	if len(streamSig) > 0 && streamSig[0] != nil {
		sig := streamSig[0]
		// streamItemSigSeeded supplies the initial value. Later corrections
		// (including an empty or shorter final prefix) are authoritative.
		// As on Mac, give a complete first packet one streaming frame.
		// Markdown then drains the unseen suffix on its own reveal clock.
		done := sig.done.Get
		if allowStream && s.live && sig.done.Peek() && s.initialShown < len(item.Text) {
			hold := ui.NewSignal(true)
			ui.OnFrame(func(ui.Frame) bool {
				hold.Set(false)
				return false
			})
			done = func() bool { return !hold.Get() && sig.done.Get() }
		}
		md := markdown.Stream(sig.text, done, &opts)
		md.Key("text")
		return md
	}
	if s.live && (!item.Final || s.appendedAt == ui.Current().Now()) {
		md := markdown.Stream(item.Text, item.Final, &opts)
		md.Key("text")
		return md
	}
	md := markdown.View(item.Text, &opts)
	md.Key("text")
	return md
}

func cloneMobileMarkdownOptions(src *markdown.Options) markdown.Options {
	if src == nil {
		return markdown.Options{}
	}
	return markdown.Options{
		DecorateRange:      src.DecorateRange,
		Theme:              src.Theme,
		Extensions:         src.Extensions,
		PreserveLineBreaks: src.PreserveLineBreaks,
		OnLink:             src.OnLink,
		LinkMenu:           src.LinkMenu,
		Preview:            src.Preview,
		LinkIcon:           src.LinkIcon,
		LinkColor:          src.LinkColor,
		OnTask:             src.OnTask,
		Resolve:            src.Resolve,
		CodeLink:           src.CodeLink,
		Anchor:             src.Anchor,
		AnchorBlock:        src.AnchorBlock,
		LoadImage:          src.LoadImage,
		Image:              src.Image,
		CodeBlock:          src.CodeBlock,
		Code:               src.Code,
		WrapCode:           src.WrapCode,
		Math:               src.Math,
		InlineMath:         src.InlineMath,
		HTML:               src.HTML,
		Block:              src.Block,
		Reveal:             src.Reveal,
		OnRevealState:      src.OnRevealState,
		ShareSelection:     src.ShareSelection,
	}
}
