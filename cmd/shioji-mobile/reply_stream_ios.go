package main

import (
	"strings"
	"time"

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
	streams              map[string]*mobileReplyPresentation
	reasoningFresh       map[string]bool
	receipts             map[string]time.Time
	requests             map[string]bool
}

type mobileReplyMotion struct {
	stream, arrivals, recovering bool
}

type mobileReplyPresentation struct {
	stream      replyStream
	turn        string
	drawnAt     time.Time
	revealAfter time.Time
	catchupAt   time.Time
	revealing   bool
}

const mobileReceiptEntrance = 200 * time.Millisecond

func (s *replyTail) observe(now time.Time, scope replyHistoryScope, order int64, items []domain.Item, motion mobileReplyMotion, projection *mobileTranscriptProjection, held func(string) bool, turns ...map[string]domain.Turn) {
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
		if item.ID != "" {
			if revealActive && !s.seen[item.ID] && (!catchup || item.Order > s.previousOrder) {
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
			if _, seen := s.reasoningFresh[item.ID]; !seen {
				s.reasoningFresh[item.ID] = revealActive || conversationui.ReasoningSummaryText(item) == ""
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
		fresh := revealActive && item.Order > s.previousOrder
		if entry == nil {
			entry = &mobileReplyPresentation{turn: item.TurnID}
			if fresh && item.TurnID == receiptTurn && now.Before(receiptUntil) {
				entry.revealAfter = receiptUntil
			}
			if catchup && fresh && item.Final && item.Text != "" {
				entry.catchupAt = now
			}
			s.streams[item.ID] = entry
		}
		mounted := !entry.drawnAt.IsZero() && (catchup || entry.drawnAt == s.frame || entry.drawnAt == s.previousFrame || entry.drawnAt == now)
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
		itemContinuous := revealActive && (turnMap == nil || turnMap[item.TurnID].Status != domain.ExecutionInterrupted)
		// For a newly caught-up already-final reply, keep full text mounted on frame 0
		// and fade it in instead of pacing characters.
		streamFresh := (fresh && !(catchup && item.Final)) || deferred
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

func (s *replyTail) holdReceipt(c *ui.Context, turnID, replyID string) bool {
	if turnID == "" {
		// A legacy reply without a turn owns its own receipt. Another
		// unlinked reply can be streaming without changing this row.
		return s.streams[replyID].holdsReceipt(c, s.previousFrame)
	}
	for _, entry := range s.streams {
		if entry.turn == turnID && entry.holdsReceipt(c, s.previousFrame) {
			return true
		}
	}
	return false
}

func (entry *mobileReplyPresentation) holdsReceipt(c *ui.Context, previousFrame time.Time) bool {
	if entry == nil || !entry.revealing {
		return false
	}
	if wait := entry.revealAfter.Sub(c.Now()); wait > 0 {
		c.After(wait)
		return true
	}
	if entry.drawnAt == c.Now() || !entry.drawnAt.IsZero() && entry.drawnAt == previousFrame || entry.stream.appendedAt == c.Now() {
		c.AnimationFrame()
		return true
	}
	return false
}

func (s *replyTail) receiptProgress(c *ui.Context, id string) float32 {
	at := s.receipts[id]
	if at.IsZero() || c.Preferences().ReduceMotion {
		return 1
	}
	progress := min(1, float32(c.Now().Sub(at))/float32(mobileReceiptEntrance))
	if progress < 1 {
		c.AnimationFrame()
	}
	return ui.EaseOut(max(0, progress))
}

func (s *replyTail) draw(c *ui.Context, item domain.Item, options *markdown.Options, list *ui.ListState, embedDelta *float32) {
	var stream replyStream
	catchupOpacity := float32(1)
	if entry := s.streams[item.ID]; entry != nil {
		if c.Now().Before(entry.revealAfter) {
			c.After(entry.revealAfter.Sub(c.Now()))
			return
		}
		// Rows first displayed after their update and rows remounted after
		// scrolling start at the received text, even without a model update.
		// Keep stream.live active for unfinished streams so subsequent deltas
		// still animate smoothly after a single dropped/missed frame.
		firstDelta := entry.drawnAt.IsZero() && entry.stream.appendedAt == c.Now()
		if !firstDelta && entry.drawnAt != c.Now() && entry.drawnAt != s.previousFrame {
			entry.stream.initialShown = len(item.Text)
			entry.revealing = false
			if item.Final {
				entry.stream.live = false
			}
		}
		entry.drawnAt = c.Now()
		stream = entry.stream
		if !entry.catchupAt.IsZero() {
			if c.Preferences().ReduceMotion {
				entry.catchupAt = time.Time{}
			} else {
				progress := float32(c.Now().Sub(entry.catchupAt)) / float32(mobileReplyFade)
				if progress >= 1 {
					entry.catchupAt = time.Time{}
				} else {
					catchupOpacity = .25 + .75*ui.EaseOut(max(0, progress))
					c.AnimationFrame()
				}
			}
		}
		options.OnRevealState = func(active bool) {
			if entry.revealing != active {
				entry.revealing = active
				c.AnimationFrame()
			}
		}
	}
	measured := c.Key("reply-height")
	frame := ui.Column(measured).FillWidth().Clip()
	if catchupOpacity < 1 {
		frame.Opacity(catchupOpacity)
	}
	scrollable := conversationui.TranscriptScrollable(list)
	var heightAnimation *ui.Animation
	if stream.live && (!scrollable || conversationui.ContentHeightPending(frame)) {
		heightAnimation = &conversationui.TranscriptFollowAnimation
	}
	var childDelta float32
	heightDelta := conversationui.AnimatedContentHeightWith(measured, frame, true, true, heightAnimation, func() float32 {
		*embedDelta = 0
		stream.draw(measured.Key("text"), item, options)
		if item.Text == "" && options.OnRevealState != nil {
			options.OnRevealState(false)
		}
		childDelta = *embedDelta
		return childDelta
	})
	if list != nil && (childDelta != 0 || (scrollable && heightAnimation != nil && heightDelta != 0)) {
		list.FollowAnimation = nil
	}
}

// New event rows get real space as they enter. Replies grow inside their own
// measured clip, and accepted local inputs use the composer handoff.
func (s *replyTail) revealEvents(c *ui.Context, state *ui.ListState, rows []mobileclient.TranscriptRow, items []domain.Item,
	displayRows []mobileTranscriptDisplayRow, baseToDisplay []int, offset int, skip ...func(mobileclient.TranscriptRow) bool) map[any]float32 {
	if !s.motion.arrivals || c.Preferences().ReduceMotion {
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
				entry := s.streams[item.ID]
				catchupFinal := entry != nil && !entry.catchupAt.IsZero()
				if !catchupFinal && len(item.Questions) == 0 && (item.Text != "" || len(item.Parts) == 0) {
					continue
				}
			}
			displayIdx := index
			if index < len(baseToDisplay) {
				displayIdx = baseToDisplay[index]
			}
			key := state.Key(displayIdx + offset)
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
		case "command", "user":
			// The send transition owns user bubbles, including receipt handoff.
			continue
		case "assistant":
			entry := s.streams[item.ID]
			catchupFinal := entry != nil && !entry.catchupAt.IsZero()
			if !catchupFinal && len(item.Questions) == 0 && (item.Text != "" || len(item.Parts) == 0) {
				continue // prose already animates its measured content height
			}
		}
		displayIdx := index
		if index < len(baseToDisplay) {
			displayIdx = baseToDisplay[index]
		}
		listIdx := displayIdx + offset
		key := state.Key(listIdx)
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
				state.Reveals = append(state.Reveals,
					ui.ListReveal{First: listIdx, End: listIdx + 1, Progress: p},
					ui.ListReveal{First: listIdx + 1, End: bodyEnd + offset, Progress: p},
				)
			} else {
				state.Reveals = append(state.Reveals, ui.ListReveal{First: listIdx, End: bodyEnd + offset, Progress: p})
			}
		} else {
			state.Reveals = append(state.Reveals, ui.ListReveal{First: listIdx, End: listIdx + 1, Progress: p})
		}
		c.AnimationFrame()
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

func (s replyStream) draw(c *ui.Context, item domain.Item, options *markdown.Options) {
	if item.Text == "" {
		return
	}
	if !s.live {
		options.Reveal = &markdown.Reveal{Unit: markdown.AtOnce, Fade: -1}
	} else {
		options.Reveal = &markdown.Reveal{Unit: markdown.ByCharacter, Fade: mobileReplyFade, Smooth: true, InitialShown: s.initialShown}
	}
	if s.live && (!item.Final || s.appendedAt == c.Now()) {
		markdown.Stream(c, item.Text, options)
	} else {
		markdown.View(c, item.Text, options)
	}
}
