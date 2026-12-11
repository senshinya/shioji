package ui

import (
	"fmt"
	"math"
	"strings"
	"time"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/conversationui"
	"shioji/internal/domain"
)

type transcriptRow struct {
	key           string
	item          domain.Item
	end           int // original event index; -1 for an expanded group heading
	group         string
	count         int
	toolParent    string
	toolTitle     bool
	toolTitleInfo *conversationui.ToolTitleInfo
	toolStatus    bool
	toolReveal    float32
	toolGap       bool
	opacity       float32
	footer        string
	footerAfter   string
	replyBefore   *replyBoundary
	preparing     string
	restarting    bool
	toolResult    string
}

type replyBoundary struct {
	inputID    string
	after      string
	start, end *time.Time
}

func acceptedReplyInput(item domain.Item) bool {
	return item.Kind == "user" && item.WorkID == "" && (item.Status == "sent" || item.Status == "")
}

// Keep arrival identity outside virtual rows: scrolling an existing call back
// into view must not replay its entrance. A new visit/hydration is a baseline.
type toolArrivalState struct {
	latestCommand     string
	commands          []string
	session           string
	epoch             string
	seen              map[string]bool
	nextSeen          map[string]bool
	nextContent       []int
	inToolSpan        []bool
	motions           map[string]*toolDisclosureMotion
	keepStatus        map[string]bool   // Newly arriving expanded groups that directly inherit the live footer slot.
	footerKeys        map[string]string // Restart waiting rows retain their native animation state.
	groupKeys         map[string]string // Tool groups merged from a leading reasoning summary keep its row key.
	reportKeys        map[string]string // Continuation rows merged from an arriving batch report keep its row key.
	morphs            map[string]*toolGroupMorph
	footerHandoffs    map[string]*indicatorHandoff // Same-slot live replacements crossfading in place via indicator_motion.go.
	standalone        map[string]standaloneReasoningSnapshot
	steerFooter       *steerFooterHandoff
	heldSteerTurn     string
	heldItems         map[string]bool
	toolStop          *toolStopMotion
	startingStatusKey string
}

type standaloneReasoningSnapshot struct {
	itemID           string
	label            string
	wasLive          bool
	wasOpen          bool
	openFraction     float32
	bodyReported     float32
	bodyNatural      float32
	collapseStarted  time.Time
	collapseDuration time.Duration
	capturedAt       time.Time
	hasBody          bool
	phase            time.Time
	started          *time.Time
	turnID           string
	settledIcon      *n.SVG
}

type toolGroupMorph struct {
	origin         standaloneReasoningSnapshot
	started        time.Time
	duration       time.Duration
	ease           func(float32) float32
	wasOpen        bool
	fromFraction   float32
	bodyNatural    float32
	closingY0      float32 // total collapsible height below (heading.Y + 24)
	closingV0      float32 // initial collapse velocity (<= 0, DIP/s) for C^1 continuation
	chevronStarted time.Time
	openIDs        map[string]bool
	keepStatus     bool
}

func (m *toolGroupMorph) elapsedFraction(now time.Time) float32 {
	if m == nil || m.duration <= 0 {
		return 1
	}
	elapsed := now.Sub(m.started)
	if elapsed <= 0 {
		return 0
	}
	if elapsed >= m.duration {
		return 1
	}
	return float32(elapsed) / float32(m.duration)
}

func (m *toolGroupMorph) progress(now time.Time, reduce bool) float32 {
	if m == nil || reduce || m.duration <= 0 {
		return 0
	}
	elapsed := now.Sub(m.started)
	if elapsed >= m.duration {
		return 0
	}
	t := min(1, max(0, float32(elapsed)/float32(m.duration)))
	ease := m.ease
	if ease == nil {
		ease = n.EaseInOut
	}
	return max(1e-4, 1-ease(t))
}

var macClosingMorphGeometry = conversationui.ClosingMorphGeometry{
	StatusBase:    24,
	HeadBase:      4,
	HeadExtra:     4,
	StatusTopMax:  8,
	StatusAndGaps: 36,
	BodyInset:     8,
}

func (m *toolGroupMorph) closingModel() conversationui.ToolClosingMorph {
	if m == nil {
		return conversationui.ToolClosingMorph{}
	}
	return conversationui.ToolClosingMorph{
		WasOpen:        m.wasOpen,
		BodyNatural:    m.bodyNatural,
		ClosingY0:      m.closingY0,
		ClosingV0:      m.closingV0,
		Started:        m.started,
		ChevronStarted: m.chevronStarted,
		Duration:       m.duration,
		Geom:           macClosingMorphGeometry,
	}
}

// closingY evaluates the unified C^1-continuous cubic Hermite height curve.
func (m *toolGroupMorph) closingY(now time.Time) float32 { return m.closingModel().ClosingY(now) }
func (m *toolGroupMorph) closingHeadingBottom(now time.Time) float32 {
	return m.closingModel().HeadingBottom(now)
}
func (m *toolGroupMorph) closingBodyProgress(now time.Time) float32 {
	return m.closingModel().BodyProgress(now)
}
func (m *toolGroupMorph) closingBodyOpacity(now time.Time) float32 {
	return m.closingModel().BodyOpacity(now)
}
func (m *toolGroupMorph) closingStatusTop(now time.Time) float32 {
	return m.closingModel().StatusTop(now)
}
func (m *toolGroupMorph) closingStatusReveal(now time.Time) float32 {
	return m.closingModel().StatusReveal(now)
}
func (m *toolGroupMorph) closingChevronAngle(now time.Time) float32 {
	return m.closingModel().ChevronAngle(now, toolDisclosureDuration)
}

func (v *View) closingStatusMorph(group string) bool {
	morph, p := v.activeToolGroupMorph(group)
	return morph != nil && morph.keepStatus && v.Model.ToolDisclosure(group).Closed() && p > 0
}

func (v *View) activeToolGroupMorph(group string) (*toolGroupMorph, float32) {
	if v.toolArrivals == nil {
		return nil, 0
	}
	m := v.toolArrivals.morphs[group]
	if m == nil {
		return nil, 0
	}
	p := m.progress(v.frameTime, v.reduceMotion)
	if p <= 0 {
		return nil, 0
	}
	return m, p
}

func (v *View) leadingReasoningMorphProgress(group, itemID string) float32 {
	m, p := v.activeToolGroupMorph(group)
	if m == nil || p <= 0 || !m.openIDs[itemID] {
		return 0
	}
	if m.wasOpen && v.Model.ToolDisclosure(group).Closed() {
		// While folding straight into a collapsed tool group, keep the
		// outgoing reasoning body at its original indent and omit the
		// timeline glyph rather than sliding right just before vanishing.
		return 1
	}
	return p
}

// An automatic compaction or hook can arrive before the adapter can confirm
// the continuation. Keep the marker at the start of its turn before grouping
// tools, matching mobileclient.ConversationItems without changing persisted order.
func withOrderedGoalContinuationItems(items []domain.Item) []domain.Item {
	var markers map[string]int
	for i, item := range items {
		if domain.ContinuationPresentation(item.Presentation) && item.TurnID != "" {
			if markers == nil {
				markers = make(map[string]int)
			}
			markers[item.TurnID] = i
		}
	}
	for i, item := range items {
		if len(markers) == 0 {
			return items
		}
		index, ok := markers[item.TurnID]
		if !ok {
			continue
		}
		if index == i {
			delete(markers, item.TurnID)
			continue
		}
		ordered := append(make([]domain.Item, 0, len(items)), items[:i]...)
		for _, entry := range items[i:] {
			if at, pending := markers[entry.TurnID]; pending {
				ordered = append(ordered, items[at])
				delete(markers, entry.TurnID)
			}
			if !domain.ContinuationPresentation(entry.Presentation) || entry.TurnID == "" {
				ordered = append(ordered, entry)
			}
		}
		return ordered
	}
	return items
}

// A turn receipt is its own stable row below a disclosure, so it follows the
// group's changing height rather than disappearing inside its clipped body.
func withTurnFooters(rows []transcriptRow, turns map[string]domain.Turn) []transcriptRow {
	type turnTail struct {
		index          int
		start          *time.Time
		after          string
		replied, input bool
	}
	tails := make(map[string]turnTail, len(turns))
	var boundaries map[int]*replyBoundary
	for i, row := range rows {
		item := row.item
		turn, ok := turns[item.TurnID]
		if !ok || item.TurnID == "" || row.end < 0 || turn.Presentation == "compaction" && turn.StopReason == "" {
			continue
		}
		tail, seen := tails[item.TurnID]
		if !seen {
			tail.start = turn.StartedAt
		}
		if acceptedReplyInput(item) {
			if tail.replied {
				if boundaries == nil {
					boundaries = make(map[int]*replyBoundary)
				}
				boundaries[tail.index] = &replyBoundary{inputID: item.ID, after: tail.after, start: tail.start, end: item.SentAt}
				tail.after = item.ID
			}
			if tail.input || tail.start == nil || item.SentAt != nil && item.SentAt.After(*tail.start) {
				tail.start = item.SentAt
			}
			tail.replied, tail.input = false, true
		} else if item.Kind == "assistant" && item.WorkID == "" && !domain.HistorySpacer(item) {
			tail.replied = true
		}
		tail.index = i
		tails[item.TurnID] = tail
	}
	footerCount := len(tails) + len(boundaries)
	if footerCount == 0 {
		return rows
	}
	// The projection reserves receipt slots. Insert backwards in that same
	// buffer instead of copying the entire expanded history every frame.
	length := len(rows)
	rows = append(rows, make([]transcriptRow, footerCount)...)
	to := len(rows) - 1
	// Late output from an earlier turn can follow the active turn's records.
	// Its result stays in history; the active status remains the final row.
	for id, tail := range tails {
		if turns[id].Status.Active() {
			rows[to] = transcriptRow{key: "turn-footer:" + id, footer: id, footerAfter: tail.after, end: -1, opacity: 1}
			to--
			delete(tails, id)
		}
	}
	for i := length - 1; i >= 0; i-- {
		row := rows[i]
		if tail, present := tails[row.item.TurnID]; present && tail.index == i {
			rows[to] = transcriptRow{key: "turn-footer:" + row.item.TurnID, footer: row.item.TurnID, footerAfter: tail.after, end: -1, opacity: 1}
			to--
		}
		if boundary := boundaries[i]; boundary != nil {
			rows[to] = transcriptRow{key: "reply-before:" + boundary.inputID, footer: row.item.TurnID, footerAfter: boundary.after, replyBefore: boundary, end: -1, opacity: 1}
			to--
		}
		rows[to] = row
		to--
	}
	return rows
}

// An active turn can be observed before CompleteInput attaches TurnID to the
// user input item (for example in deferred-receipt harnesses or when
// turn/started precedes turn/start's reply). At the latest window, keep that
// active turn's footer at the end of the transcript so reentry never drops the
// in-progress indicator before reply content arrives.
func withUnlinkedActiveTurnFooter(rows []transcriptRow, detail domain.SessionDetail) []transcriptRow {
	if detail.History != nil && detail.History.Newer {
		return rows
	}
	var active domain.Turn
	for i := len(detail.Turns) - 1; i >= 0; i-- {
		turn := detail.Turns[i]
		if turn.ID != "" && turn.Presentation != "compaction" && turn.Status.Active() {
			active = turn
			break
		}
	}
	if active.ID == "" {
		return rows
	}
	for _, row := range rows {
		if row.footer == active.ID && row.replyBefore == nil {
			return rows
		}
	}
	return append(rows, transcriptRow{key: "turn-footer:" + active.ID, footer: active.ID, end: -1, opacity: 1})
}

// Keep the extra turn-to-user clearance outside the tool body's reveal and
// outside the message's own bounds, which history navigation uses as anchors.
func withToolUserGaps(rows []transcriptRow) []transcriptRow {
	count := 0
	for i := 1; i < len(rows); i++ {
		if (rows[i-1].toolTitle || rows[i-1].toolParent != "") && rows[i].item.Kind == "user" {
			count++
		}
	}
	if count == 0 {
		return rows
	}
	length := len(rows)
	rows = append(rows, make([]transcriptRow, count)...)
	to, nextUser := len(rows)-1, ""
	for i := length - 1; i >= 0; i-- {
		row := rows[i]
		if (row.toolTitle || row.toolParent != "") && nextUser != "" {
			rows[to] = transcriptRow{key: "tool-user-gap:" + nextUser, toolGap: true, end: -1, opacity: 1}
			to--
		}
		rows[to] = row
		to--
		nextUser = ""
		if row.item.Kind == "user" {
			nextUser = row.key
		}
	}
	return rows
}

// Project groups into the outer virtual list so expanded tool history still
// unmounts normally. A same-turn user insertion preserves the preceding
// group's disclosure when it becomes a separate reading block.
func (v *View) transcriptRows(items []domain.Item, absorbedReports ...map[string]string) []transcriptRow {
	var absorbed map[string]string
	if len(absorbedReports) > 0 {
		absorbed = absorbedReports[0]
	} else {
		items, absorbed = conversationui.MergeDelegationBatchReports(withOrderedGoalContinuationItems(items))
	}
	receipts := requestReceipts(v.Model.Details[v.Model.SessionID].Requests)
	baseline := v.historyBaseline
	defer func() { v.historyBaseline = false }()
	v.toolsAnimating = false
	// Opening folds history except for the latest group still executing.
	// Consume this only after actual session history is available;
	// pending-request snapshots can create an empty detail before hydration.
	collapseHistory := v.Model.FoldToolHistory[v.Model.SessionID] && v.Model.Details[v.Model.SessionID].Session.ID != ""
	if collapseHistory {
		delete(v.Model.FoldToolHistory, v.Model.SessionID)
	}
	if v.toolArrivals == nil || v.toolArrivals.session != v.Model.SessionID || v.toolArrivals.epoch != v.Model.ConnectionEpoch || collapseHistory {
		v.toolArrivals = &toolArrivalState{session: v.Model.SessionID, epoch: v.Model.ConnectionEpoch, motions: map[string]*toolDisclosureMotion{}}
	}
	arrivals := v.toolArrivals
	commands := arrivals.commands[:0]
	commandsChanged := false
	for _, item := range items {
		receipts.recordResult(item)
		if commandItem(item) {
			if len(commands) >= len(arrivals.commands) || arrivals.commands[len(commands)] != item.ID {
				commandsChanged = true
			}
			commands = append(commands, item.ID)
		}
	}
	if commandsChanged || len(commands) != len(arrivals.commands) {
		v.syncCommandOutputs(commands, &arrivals.latestCommand, "")
	}
	arrivals.commands = commands
	for turn := range arrivals.footerKeys {
		present := false
		for _, current := range v.Model.Details[v.Model.SessionID].Turns {
			if current.ID == turn {
				present = true
				break
			}
		}
		if !present {
			delete(arrivals.footerKeys, turn)
		}
	}
	seen := arrivals.nextSeen
	if seen == nil {
		seen = make(map[string]bool, len(items)+len(v.Model.Details[v.Model.SessionID].Turns))
	} else {
		clear(seen)
	}
	var nextStandalone map[string]standaloneReasoningSnapshot
	arrival := func(key string) float32 {
		seen[key] = true
		if arrivals.seen != nil && !arrivals.seen[key] && !v.reduceMotion {
			if arrivals.motions[key] == nil {
				arrivals.motions[key] = &toolDisclosureMotion{to: 1, start: v.frameTime, duration: 200 * time.Millisecond}
			}
		}
		if motion := arrivals.motions[key]; motion != nil {
			progress, active := motion.sample(v.frameTime)
			if active && !v.reduceMotion {
				v.toolsAnimating = true
				return progress
			}
			delete(arrivals.motions, key)
		}
		return 1
	}
	defer func() {
		if arrivals.startingStatusKey != "" {
			seen[arrivals.startingStatusKey] = true
		}
		arrivals.nextSeen = arrivals.seen
		arrivals.seen = seen
		arrivals.standalone = nextStandalone
		for key := range arrivals.motions {
			if !seen[key] {
				delete(arrivals.motions, key)
			}
		}
		for key := range arrivals.keepStatus {
			if arrivals.motions[key] == nil {
				delete(arrivals.keepStatus, key)
			}
		}
		for key := range arrivals.groupKeys {
			if !seen[key] {
				delete(arrivals.groupKeys, key)
			}
		}
		for key := range arrivals.reportKeys {
			if !seen[key] {
				delete(arrivals.reportKeys, key)
			}
		}
		for key, morph := range arrivals.morphs {
			if !seen[key] || morph.progress(v.frameTime, v.reduceMotion) <= 0 {
				delete(arrivals.morphs, key)
			} else {
				v.toolsAnimating = true
			}
		}
		for key, fh := range arrivals.footerHandoffs {
			if !seen[key] || !fh.Active(v.frameTime, v.reduceMotion) {
				delete(arrivals.footerHandoffs, key)
			} else {
				v.toolsAnimating = true
			}
		}
	}()
	if cap(arrivals.nextContent) < len(items)+1 {
		arrivals.nextContent = make([]int, len(items)+1)
	}
	nextContent := arrivals.nextContent[:len(items)+1]
	nextContent[len(items)] = len(items)
	latestTool := -1
	spans := app.ToolSpans(items, v.Model.Details[v.Model.SessionID].History, domain.HistorySpacer)
	if cap(arrivals.inToolSpan) < len(items) {
		arrivals.inToolSpan = make([]bool, len(items))
	}
	inToolSpan := arrivals.inToolSpan[:len(items)]
	clear(inToolSpan)
	for start, span := range spans {
		for j := start; j < span.End; j++ {
			inToolSpan[j] = true
		}
	}
	for i := len(items) - 1; i >= 0; i-- {
		item := items[i]
		nextContent[i] = nextContent[i+1]
		if !inToolSpan[i] && !domain.HistorySpacer(item) {
			nextContent[i] = i
		}
		if latestTool < 0 && inToolSpan[i] && !domain.HistorySpacer(item) {
			latestTool = i
		}
	}
	endedTurns := map[string]bool{}
	activeTurn := ""
	var liveTurn domain.Turn
	for _, turn := range v.Model.Details[v.Model.SessionID].Turns {
		status := turn.Status
		if status.Active() && v.stoppingTurn(turn.ID) {
			status = domain.ExecutionInterrupted
		}
		switch status {
		case domain.ExecutionStarting, domain.ExecutionRunning:
			activeTurn = turn.ID
			liveTurn = turn
		case domain.ExecutionCompleted, domain.ExecutionFailed, domain.ExecutionInterrupted, domain.ExecutionAbandoned:
			endedTurns[turn.ID] = true
		}
	}
	liveReasoningID := ""
	liveCompactionID := ""
	var liveActivity runningActivity
	if v.Model.Connected && activeTurn != "" {
		liveActivity = v.runningActivity(liveTurn)
		if liveActivity.sending == "" && !liveActivity.waiting {
			if liveActivity.compaction != "" {
				liveCompactionID = liveActivity.compaction
			} else if liveActivity.reasoning != "" {
				liveReasoningID = liveActivity.reasoning
			}
		}
	}
	var prevLiveSlot *indicatorHandoff
	var prevSettledCompaction *indicatorHandoff
	if v.Model.Connected && activeTurn != "" && arrivals.seen != nil && liveActivity.sending == "" && !liveActivity.waiting {
		if v.runningProgress != nil && v.runningProgress.turn == activeTurn &&
			v.runningGroup == "" && v.runningReasoning == "" && arrivals.seen["turn-footer:"+activeTurn] {
			prevLiveSlot = conversationui.NewInPlaceHandoff(
				v.runningProgress.shownToolCaption(),
				v.runningElapsedStart(liveTurn),
				v.runningProgress.started,
				v.frameTime,
				indicatorHandoffDuration,
			)
		} else if v.runningReasoning != "" && v.activityTurn == activeTurn && liveReasoningID != v.runningReasoning && arrivals.standalone != nil {
			if prevSnap, ok := arrivals.standalone[v.runningReasoning]; ok && prevSnap.wasLive {
				vanished := true
				for _, it := range items {
					if it.ID == v.runningReasoning && !domain.HistorySpacer(it) {
						vanished = false
						break
					}
				}
				if vanished {
					prevLiveSlot = conversationui.NewInPlaceHandoff(
						prevSnap.label,
						prevSnap.started,
						prevSnap.phase,
						v.frameTime,
						indicatorHandoffDuration,
					)
				}
			}
		}
		if prevLiveSlot == nil && arrivals.standalone != nil {
			// Iterate items in deterministic transcript order (newest first)
			// instead of unordered map iteration over arrivals.standalone.
			for k := len(items) - 1; k >= 0; k-- {
				it := items[k]
				if !domain.ContextCompaction(it) || !it.Final || it.ID == liveCompactionID || it.ID == liveReasoningID {
					continue
				}
				prevSnap, ok := arrivals.standalone[it.ID]
				if !ok || !prevSnap.wasLive || prevSnap.turnID != activeTurn {
					continue
				}
				compKey := it.ID
				if mapped := v.contextRowKeys[v.Model.WorkKey(v.Model.SessionID, compKey)]; mapped != "" {
					compKey = mapped
				}
				originY := v.historyRowBounds[compKey].Y
				if originY <= 0 {
					originY = v.historyRowBounds[it.ID].Y
				}
				var glide *conversationui.IndicatorGlide
				if originY > 0 {
					glide = &conversationui.IndicatorGlide{
						FromKind:      conversationui.IndicatorOwnerCompaction,
						FromKey:       compKey,
						OriginY:       originY,
						OriginScrollY: v.historyScrollY,
						Started:       v.frameTime,
						Duration:      conversationui.IndicatorGlideDuration,
					}
				}
				prevSettledCompaction = conversationui.NewGlideHandoff(
					prevSnap.label,
					prevSnap.started,
					prevSnap.phase,
					v.frameTime,
					conversationui.IndicatorGlideDuration,
					glide,
				)
				break
			}
		}
	}
	recordIndicatorHandoff := func(targetKey string, snap *indicatorHandoff) {
		seen[targetKey] = true
		arrivals.seen[targetKey] = true
		delete(arrivals.motions, targetKey)
		if v.reduceMotion || snap == nil {
			return
		}
		if arrivals.footerHandoffs == nil {
			arrivals.footerHandoffs = map[string]*indicatorHandoff{}
		}
		arrivals.footerHandoffs[targetKey] = snap.Clone()
		v.toolsAnimating = true
	}
	// Each tool run adds a title, optional trailing summary and gap.
	// Subtract collapsed spans so collapsing a long tool group does not allocate
	// a huge backing slice for a handful of visible rows.
	rowCap := len(items) + 3*len(spans) + len(v.Model.Details[v.Model.SessionID].Turns)
	if !collapseHistory {
		for start, span := range spans {
			groupKey := "tool-group:" + v.Model.SessionID + "/" + span.ID
			if !v.Model.ToolDisclosure(groupKey).Closed() {
				continue
			}
			motionActive := false
			if motion := v.toolMotions[groupKey]; motion != nil {
				probe := *motion
				if v.reduceMotion {
					probe.duration = min(probe.duration, 60*time.Millisecond)
				}
				_, motionActive = probe.sample(v.frameTime)
			}
			if !motionActive {
				rowCap -= span.End - start
			}
		}
	}
	rows := make([]transcriptRow, 0, max(16, rowCap))
	for i := 0; i < len(items); {
		item := items[i]
		outgoingReasoning := v.outgoingSteerReasoning(item.ID) != nil
		liveEmptyReasoning := liveReasoningID != "" && item.ID == liveReasoningID && !inToolSpan[i] &&
			domain.ReasoningSummary(item) && !item.Final && item.WorkID == "" && item.TurnID == activeTurn &&
			nextContent[i+1] == len(items) && latestTool < i
		if domain.HistorySpacer(item) && !liveEmptyReasoning && !outgoingReasoning {
			if len(rows) > 0 {
				rows[len(rows)-1].end = i
			}
			i++
			continue
		}
		span, grouped := spans[i]
		if !grouped {
			progress := float32(1)
			if item.Kind == "user" {
				seen[item.ID] = true
			}
			if prevID := absorbed[item.ID]; prevID != "" && arrivals.seen != nil && arrivals.seen[prevID] && !arrivals.seen[item.ID] {
				arrivals.seen[item.ID] = true
				if arrivals.reportKeys == nil {
					arrivals.reportKeys = map[string]string{}
				}
				arrivals.reportKeys[item.ID] = prevID
				if motion := arrivals.motions[prevID]; motion != nil && arrivals.motions[item.ID] == nil {
					arrivals.motions[item.ID] = motion
					delete(arrivals.motions, prevID)
				}
				oldDiscKey := "delegation-report:" + v.Model.SessionID + "/" + prevID
				newDiscKey := "delegation-report:" + v.Model.SessionID + "/" + item.ID
				if collapsed, ok := v.Model.Collapsed[oldDiscKey]; ok {
					v.Model.Collapsed[newDiscKey] = collapsed
					delete(v.Model.Collapsed, oldDiscKey)
				}
			}
			liveStandaloneCompaction := domain.ContextCompaction(item) && !item.Final && item.WorkID == "" &&
				liveCompactionID == item.ID && item.TurnID == activeTurn && nextContent[i+1] == len(items) && latestTool < i
			if (liveEmptyReasoning || liveStandaloneCompaction) && prevLiveSlot != nil && !baseline && !collapseHistory && !arrivals.seen[item.ID] {
				recordIndicatorHandoff(item.ID, prevLiveSlot)
			} else if liveEmptyReasoning && prevSettledCompaction != nil && !baseline && !collapseHistory && !arrivals.seen[item.ID] {
				// Live compaction just settled above this newly starting empty reasoning;
				// glide the entire indicator smoothly down from the compaction row.
				recordIndicatorHandoff(item.ID, prevSettledCompaction)
			} else if item.Kind != "user" && item.Kind != "assistant" && item.Kind != "request" && item.Kind != "request_result" {
				progress = arrival(item.ID)
			}
			if domain.ReasoningSummary(item) {
				display := conversationui.ReasoningForDisplay(item)
				label := display.Name
				if label == "" {
					label = "思考摘要"
				}
				hasBody := activityHasBody(display)
				wasLive := liveEmptyReasoning
				if wasLive {
					label = "正在思考"
				}
				actKey := "activity:" + v.Model.SessionID + "/" + item.ID
				wasOpen := hasBody && !v.activityCollapsed(actKey)
				if liveReasoningID == item.ID && hasBody && item.TurnID == activeTurn && item.WorkID == "" {
					wasOpen = !v.reasoningStreamEntry(item.ID).collapsedByUser
				}
				snap := standaloneReasoningSnapshot{
					itemID:  item.ID,
					label:   label,
					wasLive: wasLive,
					wasOpen: wasOpen,
					hasBody: hasBody,
					turnID:  item.TurnID,
				}
				if prev, ok := arrivals.standalone[item.ID]; ok {
					snap.phase = prev.phase
					snap.started = prev.started
					snap.openFraction = prev.openFraction
					snap.bodyReported = prev.bodyReported
					snap.bodyNatural = prev.bodyNatural
					snap.collapseStarted = prev.collapseStarted
					snap.collapseDuration = prev.collapseDuration
					snap.capturedAt = prev.capturedAt
					if prev.wasOpen && snap.bodyReported > 0.5 {
						snap.wasOpen = true
					}
					if prev.wasLive == wasLive && prev.label != "" {
						snap.label = prev.label
					}
				}
				if nextStandalone == nil {
					nextStandalone = map[string]standaloneReasoningSnapshot{}
				}
				nextStandalone[item.ID] = snap
			} else if domain.ContextCompaction(item) {
				wasLive := !item.Final && item.WorkID == "" && liveCompactionID == item.ID
				label := v.compactionItemLabel(item, wasLive)
				settledIcon := transcriptCompactIcon
				if item.Status == "completed" {
					settledIcon = transcriptCheckIcon
				}
				snap := standaloneReasoningSnapshot{
					itemID:      item.ID,
					label:       label,
					wasLive:     wasLive,
					wasOpen:     false,
					hasBody:     false,
					turnID:      item.TurnID,
					settledIcon: settledIcon,
				}
				if prev, ok := arrivals.standalone[item.ID]; ok {
					snap.phase = prev.phase
					snap.started = prev.started
					if prev.wasLive == wasLive && prev.label != "" {
						snap.label = prev.label
					}
				}
				if nextStandalone == nil {
					nextStandalone = map[string]standaloneReasoningSnapshot{}
				}
				nextStandalone[item.ID] = snap
			}
			rows = append(rows, transcriptRow{key: item.ID, item: receipts.attach(item), end: i, opacity: progress})
			i++
			continue
		}
		end, count, loaded := span.End, span.Count, span.Loaded
		executing := span.Unfinished
		key := "tool-group:" + v.Model.SessionID + "/" + span.ID
		disclosure := v.Model.ToolDisclosure(key)
		following := nextContent[end]
		hasLaterContent := following < len(items)
		if baseline {
			if _, known := v.Model.Collapsed[key]; !known {
				disclosure = disclosure.OpenHistory()
				v.Model.SetToolDisclosure(key, disclosure)
			}
		}
		if collapseHistory {
			disclosure = disclosure.OpenHistory()
			if !v.Model.Preferences.CollapseLatestTools && v.Model.Connected && activeTurn != "" && item.TurnID == activeTurn && latestTool < end && executing && !hasLaterContent {
				disclosure = app.ToolOpenedBeforeProse
			}
			v.Model.SetToolDisclosure(key, disclosure)
			delete(v.toolMotions, key)
		}
		newBoundary := hasLaterContent && !disclosure.SawProse()
		if newBoundary {
			next := items[following]
			if next.Kind == "delegation_group" && (item.TurnID == "" || next.TurnID == item.TurnID) {
				// Dispatching orchestrated children during an active turn is part of
				// the same tool workflow; keep the open tool group calm instead of
				// abruptly collapsing the transcript mid-turn.
				newBoundary = false
			}
			if next.Kind == "delegation_batch_report" && activeTurn != "" && item.TurnID == activeTurn {
				// Coalesced reports arriving while the parent turn is still active
				// must not force-collapse its live tool group mid-turn.
				newBoundary = false
			}
			if item.TurnID != "" && next.TurnID == item.TurnID && next.Kind == "user" && !acceptedReplyInput(next) {
				// Wait for confirmation before recording a prose boundary so a
				// rejected dispatching steer cannot lock the open group.
				newBoundary = false
			}
		}
		if newBoundary {
			next := items[following]
			if !disclosure.Closed() && item.TurnID != "" && next.TurnID == item.TurnID && next.Kind == "user" {
				// Keep the open group and record the boundary so later output
				// cannot close it after the reader has moved past the insertion.
				disclosure = app.ToolOpenedAfterProse
			} else {
				// Only previously displayed content exits. Hydrated history
				// starts folded without briefly mounting all of its tools.
				_, visible := v.historyRowBounds[key]
				for j := i; !visible && j < end; j++ {
					_, visible = v.historyRowBounds[items[j].ID]
				}
				if visible && !disclosure.Closed() && !v.reduceMotion {
					v.animateToolGroup(key, 0, v.frameTime, toolDisclosureDuration)
				}
				disclosure = disclosure.ObserveProse()
			}
			v.Model.SetToolDisclosure(key, disclosure)
		}
		liveTail := activeTurn != "" && item.TurnID == activeTurn && latestTool < end && !hasLaterContent
		if arrivals.seen != nil && !arrivals.seen[key] && !baseline && !collapseHistory && len(arrivals.standalone) > 0 {
			var origin standaloneReasoningSnapshot
			foundOrigin := false
			if domain.ReasoningSummary(item) || domain.ContextCompaction(item) {
				origin, foundOrigin = arrivals.standalone[item.ID]
			}
			if !foundOrigin {
				for k := i - 1; k >= 0 && items[k].TurnID == item.TurnID && domain.HistorySpacer(items[k]); k-- {
					if domain.ReasoningSummary(items[k]) {
						if prev, ok := arrivals.standalone[items[k].ID]; ok {
							origin, foundOrigin = prev, true
							break
						}
					}
				}
			}
			if foundOrigin {
				if arrivals.groupKeys == nil {
					arrivals.groupKeys = map[string]string{}
				}
				arrivals.groupKeys[key] = origin.itemID
				arrivals.seen[key] = true
				delete(arrivals.motions, key)
				openIDs := map[string]bool{}
				if origin.wasOpen {
					openIDs[origin.itemID] = true
				}
				for j := i; j < end; j++ {
					if prev, ok := arrivals.standalone[items[j].ID]; ok && prev.wasOpen {
						openIDs[items[j].ID] = true
					}
				}
				willOpen := !disclosure.Closed()
				startFrac := origin.openFraction
				if origin.wasOpen && startFrac <= 0 {
					startFrac = 1
				}
				if !origin.wasOpen {
					startFrac = 0
				}
				keepStatus := liveTail && v.Model.Connected && !origin.wasLive
				if !v.reduceMotion {
					morphEase := n.EaseInOut
					morphDur := reasoningMorphDuration
					morphStart := v.frameTime
					closingY0 := float32(0)
					closingV0 := float32(0)
					chevronStart := v.frameTime
					if keepStatus && !willOpen {
						bodyH := float32(0)
						if origin.wasOpen {
							bodyH = origin.bodyReported
							if bodyH <= 0 && origin.bodyNatural > 0 {
								bodyH = origin.bodyNatural * startFrac
							}
						}
						closingY0 = bodyH + 28
						continuingCollapse := origin.wasOpen && !origin.collapseStarted.IsZero() && origin.collapseDuration > 0 &&
							origin.bodyNatural > 0 && origin.bodyReported > 0.5 && origin.bodyReported < origin.bodyNatural-0.5
						if continuingCollapse {
							// Standalone activityBodyDisclosure collapses on cubic EaseOut:
							//   h(s) = H*(1-s)^3  =>  h'(s) = -(3*H/D)*(h/H)^(2/3).
							// Anchor morphStart at origin.capturedAt (the previous vsync frame
							// where bodyReported was measured) so Y(t) advances across the
							// current frame with zero 1-frame freeze, matching both Y0 and V0
							// on one strictly-decelerating cubic Hermite curve (T = 2.6*Y0/|V0|).
							if !origin.capturedAt.IsZero() && origin.capturedAt.Before(v.frameTime) && v.frameTime.Sub(origin.capturedAt) <= 50*time.Millisecond {
								morphStart = origin.capturedAt
							}
							f := max(0, min(1, origin.bodyReported/origin.bodyNatural))
							v0 := -3 * origin.bodyNatural / float32(origin.collapseDuration.Seconds()) * float32(math.Pow(float64(f), 2.0/3.0))
							closingV0 = v0
							chevronStart = origin.collapseStarted
							if absV0 := -v0; absV0 > 1 {
								idealSec := 2.6 * float64(closingY0) / float64(absV0)
								morphDur = max(160*time.Millisecond, min(280*time.Millisecond, time.Duration(idealSec*float64(time.Second))))
							}
						} else if !origin.wasOpen {
							morphDur = 220 * time.Millisecond
						}
					} else if origin.wasOpen && willOpen && startFrac < 0.99 {
						morphEase = n.EaseOut
					}
					if arrivals.morphs == nil {
						arrivals.morphs = map[string]*toolGroupMorph{}
					}
					arrivals.morphs[key] = &toolGroupMorph{
						origin:         origin,
						started:        morphStart,
						duration:       morphDur,
						ease:           morphEase,
						wasOpen:        origin.wasOpen,
						fromFraction:   startFrac,
						bodyNatural:    origin.bodyNatural,
						closingY0:      closingY0,
						closingV0:      closingV0,
						chevronStarted: chevronStart,
						openIDs:        openIDs,
						keepStatus:     keepStatus,
					}
					v.toolsAnimating = true
					if v.toolMotions == nil {
						v.toolMotions = map[string]*toolDisclosureMotion{}
					}
					if !origin.wasOpen && willOpen {
						v.toolMotions[key] = &toolDisclosureMotion{from: 0, to: 1, start: morphStart, duration: morphDur}
						for _, call := range items[i:end] {
							if !domain.HistorySpacer(call) {
								arrivals.seen[call.ID] = true
								delete(arrivals.motions, call.ID)
							}
						}
					} else if origin.wasOpen && !willOpen {
						v.toolMotions[key] = &toolDisclosureMotion{from: 1, to: 0, start: morphStart, duration: morphDur, ease: morphEase}
						for _, call := range items[i:end] {
							if !domain.HistorySpacer(call) {
								arrivals.seen[call.ID] = true
								delete(arrivals.motions, call.ID)
							}
						}
					} else if origin.wasOpen && willOpen {
						for id := range openIDs {
							arrivals.seen[id] = true
							delete(arrivals.motions, id)
						}
						if startFrac < 0.99 {
							// Re-expand from the reasoning body's current visual height
							// rather than snapping to zero and restarting.
							arrivals.motions[origin.itemID] = &toolDisclosureMotion{from: startFrac, to: 1, start: v.frameTime, duration: morphDur, ease: n.EaseOut}
						}
					}
				}
			}
		}
		if liveTail && disclosure.Closed() && item.TurnID == activeTurn && !baseline && !collapseHistory && !arrivals.seen[key] {
			if prevLiveSlot != nil {
				recordIndicatorHandoff(key, prevLiveSlot)
			} else if prevSettledCompaction != nil {
				recordIndicatorHandoff(key, prevSettledCompaction)
			}
		}
		opacity, show := float32(1), !disclosure.Closed()
		if motion := v.toolMotions[key]; motion != nil {
			if v.reduceMotion {
				delete(v.toolMotions, key)
			} else {
				var active bool
				opacity, active = motion.sample(v.frameTime)
				if active {
					v.toolsAnimating, show = true, true
				} else {
					delete(v.toolMotions, key)
				}
			}
		}
		freshGroup := arrivals.seen != nil && !arrivals.seen[key] && !baseline && !collapseHistory && !v.reduceMotion
		heading := transcriptRow{key: key, item: item, end: end - 1, group: key, count: count, toolTitle: true, opacity: arrival(key)}
		for _, call := range items[i:end] {
			if domain.HistorySpacer(call) {
				continue
			}
			if !show {
				// Reopening an existing call uses only the group's reveal.
				seen[call.ID] = true
				delete(arrivals.motions, call.ID)
			}
		}
		// Only visible later content or a terminal turn seals a group. A
		// page containing only some of the calls cannot establish success.
		if (endedTurns[item.TurnID] || hasLaterContent) && loaded == count {
			heading.toolResult = toolGroupResult(items[i:end])
		}
		if show {
			heading.toolReveal = opacity
		}
		rows = append(rows, heading)
		morph, morphP := v.activeToolGroupMorph(key)
		closingMorph := morph != nil && morph.wasOpen && disclosure.Closed()
		statusMorph := morph != nil && morph.keepStatus && disclosure.Closed() && morphP > 0
		var disambiguated map[string]*conversationui.ToolTitleInfo
		if show {
			disambiguated = v.disambiguateToolTitles(key, items[i:end])
		}
		for j := i; show && j < end; j++ {
			if domain.HistorySpacer(items[j]) || (liveTail && liveCompactionID != "" && items[j].ID == liveCompactionID) {
				if !rows[len(rows)-1].toolTitle {
					rows[len(rows)-1].end = j
				}
				continue
			}
			if closingMorph && !morph.openIDs[items[j].ID] {
				seen[items[j].ID] = true
				continue
			}
			progress := min(opacity, arrival(items[j].ID))
			if closingMorph && morph.openIDs[items[j].ID] {
				progress = morph.closingBodyProgress(v.frameTime)
			}
			titleInfo := disambiguated[items[j].ID]
			rows = append(rows, transcriptRow{key: items[j].ID, item: items[j], end: j, toolParent: key, toolTitleInfo: titleInfo, opacity: progress})
		}
		// Keep the outgoing status slot in the same height reveal when
		// another item takes over. The status renderer checks the current owner.
		progress := v.runningProgress
		outgoing := v.runningGroup == key || progress != nil && progress.handoff != nil && progress.handoff.Group == key
		h := v.outgoingSteerTool(key)
		if (show || statusMorph) && v.Model.Connected && (liveTail || h != nil || outgoing && v.toolMotions[key] != nil) {
			statusOpacity := min(opacity, heading.opacity)
			if freshGroup && liveTail && !disclosure.Closed() {
				// Keep the visible footer's full height while the heading
				// and tool rows reveal above its new position.
				fromReplyFooter := progress != nil && progress.turn == item.TurnID && v.runningGroup == "" && v.runningReasoning == ""
				sh := v.steerFooterTransition()
				if fromReplyFooter || sh != nil && sh.toolOnly && sh.turn == item.TurnID {
					if arrivals.keepStatus == nil {
						arrivals.keepStatus = map[string]bool{}
					}
					arrivals.keepStatus[key] = true
				}
			}
			if arrivals.keepStatus[key] && !disclosure.Closed() {
				statusOpacity = 1
			}
			if morph != nil && morph.keepStatus {
				if !disclosure.Closed() {
					statusOpacity = 1
				} else if morphP > 0 {
					// Drive status reveal on the exact same unified Y(t) curve as
					// the reasoning body above it so the total height shrinks with
					// zero kink and the bottom green dot rides smoothly into the heading.
					statusOpacity = morph.closingStatusReveal(v.frameTime)
				}
			}
			rows = append(rows, transcriptRow{key: key + ":status", item: item, end: end - 1, count: count, toolParent: key, toolStatus: true, opacity: statusOpacity})
		}
		i = end
	}
	for _, turn := range v.Model.Details[v.Model.SessionID].Turns {
		key := "turn-footer:" + turn.ID
		// Restart's local waiting line already occupies this slot. Acceptance
		// replaces its identity, rather than introducing another visible element.
		if m := v.historyExit; m != nil && m.in.Restart && m.in.SessionID == v.Model.SessionID && m.phase != historyExiting {
			if _, old := m.turns[turn.ID]; !old {
				seen[key] = true
				delete(arrivals.motions, key)
				continue
			}
		}
		// When an empty live reasoning row settles without body text and vanishes,
		// hand its label directly to the footer so the text crossfades in place and
		// the elapsed clock glides smoothly instead of snapping.
		if turn.ID == activeTurn && v.runningReasoning != "" && v.activityTurn == activeTurn && liveReasoningID == "" && !v.reduceMotion && arrivals.standalone != nil {
			if prevSnap, ok := arrivals.standalone[v.runningReasoning]; ok && prevSnap.wasLive && prevSnap.label != "" {
				if _, stillStandalone := nextStandalone[v.runningReasoning]; !stillStandalone {
					if arrivals.footerHandoffs == nil {
						arrivals.footerHandoffs = map[string]*indicatorHandoff{}
					}
					arrivals.footerHandoffs[key] = conversationui.NewInPlaceHandoff(
						prevSnap.label,
						prevSnap.started,
						prevSnap.phase,
						v.frameTime,
						indicatorHandoffDuration,
					)
					v.toolsAnimating = true
				}
			}
		}
		arrival(key)
	}
	return rows
}

const (
	toolGlyphSlot          = transcriptGlyphSlot
	toolTimelineInset      = toolGlyphSlot
	toolTimelineGap        = 8
	toolSummaryGap         = 6
	toolDisclosureDuration = 160 * time.Millisecond
)

func toolGlyph(c *n.Context, icon *n.SVG, label string, font n.Font, color n.Color) n.Element {
	return transcriptMarkerSlot(c).Children(func() { transcriptSymbol(c, icon, label, font, color) })
}

func (v *View) toolGroupTitle(c *n.Context, t *n.Theme, row transcriptRow, index int) {
	label := fmt.Sprintf("%d 次工具调用", row.count)
	outcome := ""
	switch row.toolResult {
	case "completed":
		outcome = "已完成"
	case "ended":
		outcome = "调用结束"
	}

	opened := !v.Model.ToolDisclosure(row.group).Closed()
	morph, morphProgress := v.activeToolGroupMorph(row.group)
	suppressInline := morph != nil && morph.keepStatus && opened
	progress := v.runningProgress
	inline := float32(0)
	live := progress != nil && v.runningGroup == row.group
	var phase string
	var elapsed *time.Time
	var shimmerAt time.Time
	disclosing := row.toolReveal > 0 && row.toolReveal < 1
	originLive := morph != nil && morph.origin.wasLive
	ridingDisclose := live && disclosing && !suppressInline && (morph == nil || (originLive && opened))
	var steerH *steerFooterHandoff
	if live {
		if !suppressInline {
			if disclosing && morph == nil {
				// The trailing status row carries the entire live indicator
				// (dot + phase + clock) continuously during live expand/collapse.
				inline = 0
			} else {
				inline = 1 - row.toolReveal
			}
			if inline > 0 || (disclosing && morph == nil) {
				phase, elapsed, shimmerAt = progress.toolCaption(c), v.toolElapsed(row.item.TurnID), progress.started
			}
		}
	} else if h := v.steerFooterTransition(); h != nil && h.tool != nil && h.tool.group == row.group && h.tool.inline {
		steerH = h
		if h.toolOnly {
			// Reply footer glides the single green dot across the newly inserted
			// steer bubble from frame 0; vacate the folded heading's dot/caption
			// immediately so two green dots never coexist and p=0.5 has no gap.
			inline = 0
		} else {
			inline = 1 - h.fraction(c.Now())
		}
		phase, elapsed, shimmerAt = h.tool.label, h.tool.elapsed, h.tool.shimmerAt
	}
	stoppingExtent := float32(0)
	stopLabel := "正在停止"
	if motion := v.toolStopTransition(); motion != nil && motion.folded && motion.stop.toolGroup == row.group {
		stoppingExtent = max(0, 1-motion.fraction(c.Now())/.75)
		if v.pendingToolStop(v.Model.SessionID) == nil {
			stopLabel = "已停止"
		}
	}
	var fh *indicatorHandoff
	var fhU float32 = 1
	if live && !opened && morph == nil && !disclosing {
		fh, fhU = v.activeIndicatorHandoff(row.group)
	}
	statusHandoff := morph != nil && !originLive && !opened && morph.keepStatus && morphProgress > 0
	originLiveFoldedMorph := originLive && !opened && morphProgress > 0 && morph.origin.label != ""
	inlineFactor := 1 - morphProgress
	dotWeight := inline * inlineFactor
	if originLive {
		dotWeight += morphProgress
	}
	thinkingWeight := float32(0)
	if morph != nil && !originLive {
		thinkingWeight = morphProgress
	}
	if statusHandoff {
		// The riding bottom green dot glides smoothly all the way up into the
		// heading's icon slot via LayoutOnly + Translation(0, -(24-Y)), so the
		// heading's own green dot stays hidden until morph completes (0px jump).
		y := morph.closingY(v.frameTime)
		dotWeight = 0
		thinkingWeight = max(0, min(1, y/14))
		if live && phase == "" && progress != nil {
			phase, elapsed, shimmerAt = progress.toolCaption(c), v.toolElapsed(row.item.TurnID), progress.started
		}
	}
	terminalWeight := max(0, 1-dotWeight-thinkingWeight)
	if statusHandoff {
		terminalWeight = 0
	}
	if ridingDisclose {
		// The trailing status row glides the single green dot out of / into the
		// heading icon slot via LayoutOnly + Translation(0, -24*(1-reveal)).
		dotWeight = 0
		terminalWeight = min(1, max(0, (row.toolReveal-0.12)/0.28))
	}
	if fh != nil || originLiveFoldedMorph {
		dotWeight = 1
		terminalWeight = 0
		thinkingWeight = 0
	}
	titleShimmerAt := shimmerAt
	if fh != nil && !fh.VisualPhase.IsZero() {
		titleShimmerAt = fh.VisualPhase
	}
	if titleShimmerAt.IsZero() && originLive {
		titleShimmerAt = morph.origin.phase
	}
	description := outcome
	if live {
		description = "进行中"
		if outcome != "" {
			description += "，" + outcome
		}
	}
	button := n.ButtonBase(c.Key("activity-heading")).AlignSelf(n.Start).Height(20).Justify(n.Start).Label(label).Description(description).Expanded(opened)
	lastLive := n.Local(button, "tool-live-state", func() reasoningLiveState { return reasoningLiveState{} })
	liveFolded := live && !opened && !disclosing && !suppressInline
	if liveFolded && phase != "" {
		lastLive.caption = phase
		lastLive.started = elapsed
		lastLive.phase = titleShimmerAt
	}
	hasExternalExit := steerH != nil || stoppingExtent > 0
	liveTarget := float32(0)
	if liveFolded {
		liveTarget = 1
	}
	var exitWeight float32
	if opened || disclosing || hasExternalExit || c.Preferences().ReduceMotion {
		exitWeight = button.Jump("tool-live-exit", liveTarget)
	} else {
		exitWeight = button.AnimateTo("tool-live-exit", liveTarget, motionAnimation(c, 180*time.Millisecond))
	}
	exitingFoldedLive := !live && !opened && !disclosing && !hasExternalExit && morph == nil && exitWeight > 0 && lastLive.caption != ""
	if exitingFoldedLive {
		inline = exitWeight
		phase, elapsed, shimmerAt = lastLive.caption, lastLive.started, lastLive.phase
		titleShimmerAt = lastLive.phase
		handoffToProse := progress != nil && progress.handoff != nil && progress.handoff.Group == row.group
		if handoffToProse {
			// The footer glides the single green dot smoothly down from this
			// heading's icon slot; fade the settled cube icon in behind it.
			u := max(0, min(1, 1-exitWeight))
			dotWeight = 0
			terminalWeight = n.EaseOut(max(0, min(1, (u-0.10)/0.45)))
		} else {
			dotWeight = exitWeight
			terminalWeight = 1 - exitWeight
		}
	}
	color := textHoverColor(c, button, t.TextMuted)
	font := n.Font{Family: t.Font, Size: transcriptCaptionSize, Weight: 400}
	button.Children(func() {
		line := n.Row(c.Key("heading-line")).Height(20).AlignItems(n.Baseline)
		shimmerWeight := dotWeight
		if statusHandoff {
			shimmerWeight = max(shimmerWeight, max(0, min(1, (14-morph.closingY(v.frameTime))/14)))
		}
		if shimmerWeight > 0 && inline > 0 {
			line.Label("工具组运行状态")
		}
		fhGlideU := fh.GlideFraction(v.frameTime, c.Preferences().ReduceMotion)
		glidingIntoFold := fh != nil && fh.Glide != nil && fh.Glide.OriginY > 0 && fhGlideU < 1 && !c.Preferences().ReduceMotion
		var foldGlideFn func(n.Rect) n.Transform
		if glidingIntoFold {
			foldGlideFn = v.indicatorGlideTransformFunc(fh.Glide.OriginY, fh.Glide.OriginScrollY, 0, fhGlideU, false)
		}
		v.smoothedIndicatorShimmer(c, line, titleShimmerAt, t.Text, shimmerWeight, disclosing || statusHandoff || glidingIntoFold)
		line.Children(func() {
			conversationui.IndicatorIconCrossfadeSlot(
				c,
				transcriptGlyphSlot,
				20,
				toolSummaryGap,
				terminalWeight,
				thinkingWeight,
				dotWeight,
				func(a float32) {
					transcriptSymbol(c.Key("terminal"), transcriptToolGroupIcon, label, font, color).Opacity(a)
				},
				func(a float32) {
					originIcon := morph.origin.settledIcon
					if originIcon == nil {
						originIcon = activityIcon("reasoning")
					}
					transcriptSymbol(c.Key("summary-icon"), originIcon, label, font, color).Absolute().Left(0).Top(0).Opacity(a)
				},
				func(a float32) n.Element {
					return transcriptStatusDot(c.Key("dot"), label, font, t.Success, live || originLive, titleShimmerAt).Opacity(a)
				},
				foldGlideFn,
			)
			if originLiveFoldedMorph {
				u := morph.elapsedFraction(v.frameTime)
				if phase == "" && progress != nil {
					phase, elapsed = progress.toolCaption(c), v.toolElapsed(row.item.TurnID)
				}
				if phase == "" {
					phase = "进行中"
				}
				if elapsed == nil {
					elapsed = morph.origin.started
				}
				outW, _ := n.ShapeText(morph.origin.label, font, 0).Size()
				labelW, _ := n.ShapeText(label, font, 0).Size()
				phaseW, _ := n.ShapeText(phase, font, 0).Size()
				inW := labelW + toolSummaryGap + phaseW
				v.renderIndicatorHandoffBox(c, t, morph.origin.label, outW, inW, u, func() {
					n.Text(c.Key("heading-label"), label).FontSize(transcriptCaptionSize).FixedLineHeight(20).TextColor(color).SingleLine().Shrink(0)
					n.Text(c.Key("phase"), phase).MarginStart(toolSummaryGap).FontSize(transcriptCaptionSize).FixedLineHeight(20).TextColor(t.TextMuted).SingleLine().Shrink(0)
				})
				runningElapsed(c.Key("elapsed"), elapsed, t.TextMuted, true)
				chevronOpacity := n.EaseOut(max(0, min(1, (u-0.25)/0.75)))
				inlineSymbolWithAnimation(c.Key("chevron"), transcriptChevron, label, font, 14, color, n.Animation{}, -90).MarginStart(toolSummaryGap).Opacity(chevronOpacity)
				return
			}
			countAnimation := animationPointer(c, 180*time.Millisecond)
			if fh != nil {
				targetW := v.singleLineTextWidth(label, font)
				conversationui.IndicatorPrefixRevealBox(c, "heading-label-box", 20, targetW, toolSummaryGap, fhU, func(alpha, offsetX float32) {
					headingText := n.Text(c.Key("heading-label"), label).FontSize(transcriptCaptionSize).FixedLineHeight(20).TextColor(color).SingleLine().MinWidth(targetW).Opacity(alpha)
					if offsetX != 0 {
						headingText.Transform(n.Translation(offsetX, 0))
					}
				})
			} else if morphProgress > 0 && morph.origin.label != "" {
				originW := v.singleLineTextWidth(morph.origin.label, font)
				targetW := v.singleLineTextWidth(label, font)
				conversationui.IndicatorMorphTitleBox(
					c,
					"heading-label-box",
					20,
					originW,
					targetW,
					morphProgress,
					morph.elapsedFraction(v.frameTime),
					statusHandoff,
					func(outAlpha, inAlpha float32) {
						headingText := n.Text(c.Key("heading-label"), label).FontSize(transcriptCaptionSize).FixedLineHeight(20).TextColor(color).SingleLine().Opacity(inAlpha).MinWidth(max(originW, targetW))
						_ = headingText
						if outAlpha > 0 {
							n.Text(c.Key("heading-origin"), morph.origin.label).FontSize(transcriptCaptionSize).FixedLineHeight(20).TextColor(color).SingleLine().
								Absolute().Left(0).Top(0).Opacity(outAlpha)
						}
					},
					func(naturalW float32) {
						morphAnim := motionAnimation(c, morph.duration)
						if !c.Preferences().ReduceMotion {
							if morph.ease != nil {
								morphAnim.Ease = morph.ease
							} else {
								morphAnim.Ease = n.EaseInOut
							}
						}
						n.Text(c.Key("heading-label"), label).FontSize(transcriptCaptionSize).FixedLineHeight(20).TextColor(color).SingleLine().
							ContentTransition(n.ContentTransition{Animation: &morphAnim}).MinWidth(naturalW)
					},
				)
			} else {
				n.Column(c.Key("heading-label-box")).MinHeight(20).MinWidth(0).Shrink(0).Children(func() {
					if morphProgress > 0 {
						morphAnim := motionAnimation(c, morph.duration)
						if !c.Preferences().ReduceMotion {
							if morph.ease != nil {
								morphAnim.Ease = morph.ease
							} else {
								morphAnim.Ease = n.EaseInOut
							}
						}
						n.Text(c.Key("heading-label"), label).FontSize(transcriptCaptionSize).FixedLineHeight(20).TextColor(color).SingleLine().
							ContentTransition(n.ContentTransition{Animation: &morphAnim})
					} else {
						n.Text(c.Key("heading-label"), label).FontSize(transcriptCaptionSize).FixedLineHeight(20).TextColor(color).SingleLine().
							ContentTransition(n.ContentTransition{Numeric: true, Animation: countAnimation})
					}
				})
			}
			inlineExtent := inline * inlineFactor
			if statusHandoff {
				inlineExtent = max(0, min(1, (14-morph.closingY(v.frameTime))/14))
			}
			var discloseTailSpacer float32
			if exitingFoldedLive {
				// Crossfade the outgoing inline phase+clock cleanly into the
				// settled outcome ("已完成") via the unified IndicatorExitTailBox.
				u := max(0, min(1, 1-exitWeight))
				outW := v.singleLineTextWidth(phase, font) + toolSummaryGap
				if elapsed != nil && !elapsed.IsZero() {
					clockFont := n.Font{Family: c.Theme().Font, Size: transcriptCaptionSize, Weight: 400, Features: "tnum"}
					cw := v.singleLineTextWidth(elapsedActivityLabel(*elapsed, c.Now()), clockFont)
					outW += 6 + cw
				}
				inW := float32(0)
				if outcome != "" {
					inW = toolSummaryGap + v.singleLineTextWidth(outcome, font)
				}
				handoffToProse := progress != nil && progress.handoff != nil && progress.handoff.Group == row.group
				conversationui.IndicatorExitTailBox(
					c,
					"exit-tail-box",
					20,
					outW,
					inW,
					u,
					handoffToProse,
					func(_ float32) {
						n.Text(c.Key("out-phase"), phase).MarginStart(toolSummaryGap).FontSize(transcriptCaptionSize).FixedLineHeight(20).TextColor(t.TextMuted).SingleLine().Shrink(0)
						runningElapsed(c.Key("out-elapsed"), elapsed, t.TextMuted, true)
					},
					func(_ float32) {
						n.Text(c.Key("outcome"), outcome).FontSize(transcriptCaptionSize).FixedLineHeight(20).TextColor(t.TextMuted).MarginStart(toolSummaryGap).SingleLine().Shrink(0)
					},
				)
			} else {
				if outcome != "" {
					n.Text(c.Key("outcome"), outcome).FontSize(transcriptCaptionSize).FixedLineHeight(20).TextColor(t.TextMuted).MarginStart(toolSummaryGap).
						ContentTransition(n.ContentTransition{Numeric: true, Animation: countAnimation})
				}
				if ridingDisclose && morph == nil && phase != "" {
					// Smoothly glide the chevron left/right via MarginStart rather than
					// inserting a non-text Box child (which would shift AlignItems(Baseline)).
					tailW := v.singleLineTextWidth(phase, font) + toolSummaryGap
					if elapsed != nil && !elapsed.IsZero() {
						clockFont := n.Font{Family: c.Theme().Font, Size: transcriptCaptionSize, Weight: 400, Features: "tnum"}
						tailW += 6 + v.singleLineTextWidth(elapsedActivityLabel(*elapsed, c.Now()), clockFont)
					}
					discloseTailSpacer = tailW * (1 - row.toolReveal)
				} else if inlineExtent > 0 {
					if fh != nil {
						v.toolProgressCaptionHandoff(c.Key("inline"), t, phase, elapsed, fh, fhU, foldGlideFn)
					} else {
						v.toolProgressCaption(c.Key("inline"), t, phase, elapsed, inlineExtent, true)
					}
				}
			}
			if stoppingExtent > 0 {
				width := v.singleLineTextWidth(stopLabel, font)
				conversationui.IndicatorStopBadge(c, "stopping", 20, width+toolSummaryGap, stoppingExtent, func() {
					n.Text(c, stopLabel).MarginStart(toolSummaryGap).SingleLine().FixedLineHeight(20).FontSize(transcriptCaptionSize).TextColor(t.TextMuted)
				})
			}
			clockOpacity := float32(0)
			if originLive && inlineExtent == 0 && morphProgress > 0 && morph.origin.started != nil && !morph.origin.started.IsZero() {
				clockOpacity = max(0, (morphProgress-.45)/.55)
			}
			chevronOpacity := float32(1)
			if fh != nil {
				chevronOpacity = n.EaseOut(max(0, min(1, (fhU-0.25)/0.75)))
			} else if originLive && morphProgress > 0 {
				chevronOpacity = max(0, min(1, (.75-morphProgress)/.75))
			}
			angle := -90 * (1 - row.toolReveal)
			if statusHandoff {
				angle = morph.closingChevronAngle(v.frameTime)
			}
			if c.Preferences().ReduceMotion {
				angle = -90
				if opened {
					angle = 0
				}
			}
			if clockOpacity > 0 {
				trailing := n.Row(c.Key("trailing-slot")).Height(20).Shrink(0).AlignItems(n.Baseline)
				clockFont := n.Font{Family: c.Theme().Font, Size: transcriptCaptionSize, Weight: 400, Features: "tnum"}
				clockW, _ := n.ShapeText(elapsedActivityLabel(*morph.origin.started, c.Now()), clockFont, 0).Size()
				trailing.MinWidth(clockW + toolSummaryGap)
				trailing.Children(func() {
					inlineSymbolWithAnimation(c.Key("chevron"), transcriptChevron, label, font, 14, color, n.Animation{}, angle).MarginStart(toolSummaryGap).Opacity(chevronOpacity)
					clockSlot := n.Row(c.Key("elapsed-slot")).Absolute().Left(0).Top(0).Height(20).AlignItems(n.Baseline).Opacity(clockOpacity)
					clockSlot.Children(func() {
						runningElapsed(c.Key("elapsed"), morph.origin.started, t.TextMuted, true)
					})
				})
			} else {
				inlineSymbolWithAnimation(c.Key("chevron"), transcriptChevron, label, font, 14, color, n.Animation{}, angle).MarginStart(toolSummaryGap + discloseTailSpacer).Opacity(chevronOpacity)
			}
		})
	})
	if button.Clicked() {
		v.toggleToolGroup(c, row.group, index, button, live)
	}
}

func (v *View) toolGroupProgress(c *n.Context, t *n.Theme, row transcriptRow) {
	if h := v.outgoingSteerTool(row.toolParent); h != nil && row.toolParent != v.runningGroup {
		remaining := 1 - h.fraction(c.Now())
		// Reply footer glides the single live indicator across the steer bubble
		// from frame 0; preserve only the shrinking layout clearance so the
		// steered bubble destination Y stays stationary.
		n.Column(c).Height(24 * remaining).FillWidth().Clip()
		return
	}
	progress := v.runningProgress
	if progress == nil || v.runningGroup != row.toolParent {
		return
	}
	if h := v.steerFooterTransition(); h != nil && h.toolOnly && h.turn == row.item.TurnID {
		p := h.fraction(c.Now())
		glideFn := v.indicatorGlideTransformFunc(h.originY, h.originScrollY, h.originX, h.glideFraction(c.Now()), false)
		n.Column(c).Height(24 * p).FillWidth().Children(func() {
			wrap := n.Column(c).Absolute().Top(0).Left(0).Right(0)
			if glideFn != nil {
				wrap.TransformFunc(glideFn)
			}
			wrap.Children(func() {
				v.toolProgressLineWithShimmer(c, t, progress.toolCaption(c), v.toolElapsed(row.item.TurnID), progress.started, 1, false)
			})
		})
		return
	}
	if morph, p := v.activeToolGroupMorph(row.toolParent); morph != nil && p > 0 {
		if row.opacity <= 0 && morph.origin.wasLive {
			return
		}
		if morph.keepStatus && v.Model.ToolDisclosure(row.toolParent).Closed() {
			// Keep the green dot continuously visible and unclipped as it glides
			// all the way up into the heading icon slot (y_heading + Y -> y_heading).
			// Fade the bottom caption out across Y in [12, 24] so it clears before
			// entering the heading line.
			y := morph.closingY(v.frameTime)
			liftY := min(float32(0), y-24)
			captionOpacity := max(0, min(1, (y-12)/12))
			phase := progress.toolCaption(c)
			elapsed := v.toolElapsed(row.item.TurnID)
			line := n.Row(c).Height(20).AlignSelf(n.Start).AlignItems(n.Baseline).Label("工具组运行状态")
			if liftY < 0 {
				line.Transform(n.Translation(0, liftY))
			}
			font := n.Font{Family: t.Font, Size: transcriptCaptionSize, Weight: 400}
			line.Children(func() {
				transcriptStatusDot(c.Key("dot"), phase, font, t.Success, true, progress.started)
				if captionOpacity > 0 {
					n.Row(c.Key("caption-wrap")).Height(20).AlignItems(n.Baseline).Opacity(captionOpacity).Children(func() {
						v.toolProgressCaption(c.Key("caption"), t, phase, elapsed, 1, false)
					})
				}
			})
			return
		}
	}
	if row.opacity <= 0 {
		n.Column(c).Height(20)
		return
	}
	if row.opacity < 1 {
		phase := progress.toolCaption(c)
		elapsed := v.toolElapsed(row.item.TurnID)
		font := n.Font{Family: t.Font, Size: transcriptCaptionSize, Weight: 400}
		var originX float32
		if row.count > 0 {
			if morph, p := v.activeToolGroupMorph(row.toolParent); morph == nil || p <= 0 {
				originX = v.singleLineTextWidth(fmt.Sprintf("%d 次工具调用", row.count), font) + toolSummaryGap
			}
		}
		conversationui.IndicatorDiscloseRideLine(
			c,
			20,
			24,
			originX,
			row.opacity,
			0,
			"工具组运行状态",
			func(line n.Element) {
				v.smoothedIndicatorShimmer(c, line, progress.started, t.Text, 1, true)
			},
			func() n.Element {
				return transcriptStatusDot(c.Key("dot"), phase, font, t.Success, true, progress.started)
			},
			func() {
				v.toolProgressCaption(c.Key("caption"), t, phase, elapsed, 1, false)
			},
		)
		return
	}
	v.toolProgressLine(c, t, progress.toolCaption(c), v.toolElapsed(row.item.TurnID), progress.started, row.opacity)
}

func (v *View) toolElapsed(turnID string) *time.Time {
	for _, turn := range v.Model.Details[v.Model.SessionID].Turns {
		if turn.ID == turnID {
			return v.runningElapsedStart(turn)
		}
	}
	return nil
}

func (v *View) toolProgressLine(c *n.Context, t *n.Theme, phase string, elapsed *time.Time, shimmerAt time.Time, opacity float32) {
	v.toolProgressLineWithShimmer(c, t, phase, elapsed, shimmerAt, opacity, true)
}

func (v *View) toolProgressLineWithShimmer(c *n.Context, t *n.Theme, phase string, elapsed *time.Time, shimmerAt time.Time, opacity float32, withShimmer bool) {
	line := n.Row(c).Height(20).AlignSelf(n.Start).AlignItems(n.Baseline).Label("工具组运行状态")
	if withShimmer {
		v.smoothedIndicatorShimmer(c, line, shimmerAt, t.Text, opacity, false)
	} else if opacity < 1 {
		line.Opacity(opacity)
	}
	font := n.Font{Family: t.Font, Size: transcriptCaptionSize, Weight: 400}
	line.Children(func() {
		transcriptStatusDot(c.Key("dot"), phase, font, t.Success, true, shimmerAt)
		v.toolProgressCaption(c.Key("caption"), t, phase, elapsed, 1, false)
	})
}

func (p *runningProgress) shownToolCaption() string {
	if p.captionFilter.Current != "" {
		return p.captionFilter.Current
	}
	if p.label != "" {
		return p.label
	}
	return "进行中"
}

func (p *runningProgress) toolCaption(c *n.Context) string {
	phase := p.label
	if phase == "" {
		phase = "进行中"
	}
	return p.activityCaption(c, phase)
}

// toolProgressCaptionHandoff glides the unchanged phase + elapsed clock smoothly
// to the right as "N 次工具调用" slides out on its left, keeping the clock opaque.
func (v *View) toolProgressCaptionHandoff(c *n.Context, t *n.Theme, phase string, started *time.Time, fh *indicatorHandoff, u float32, glideFn ...func(n.Rect) n.Transform) {
	_, leadGap, _, _ := conversationui.IndicatorPrefixRevealCurves(0, toolSummaryGap, u)
	line := n.Row(c).AlignItems(n.Baseline).Height(20).Padding(0, 0, 0, leadGap)
	if len(glideFn) > 0 && glideFn[0] != nil {
		line.TransformFunc(glideFn[0])
	}
	line.Children(func() {
		fromLabel := fh.FromLabel()
		if fh != nil && fromLabel != "" && fromLabel != phase {
			v.renderIndicatorHandoffLabel(c, t, fromLabel, u, phase, func() {
				n.Text(c.Key("phase-text"), phase).FontSize(transcriptCaptionSize).FixedLineHeight(20).TextColor(t.TextMuted).SingleLine().Shrink(0)
			})
		} else {
			n.Text(c.Key("phase-text"), phase).FontSize(transcriptCaptionSize).FixedLineHeight(20).TextColor(t.TextMuted).SingleLine().Shrink(0)
		}
		runningElapsed(c.Key("elapsed"), started, t.TextMuted, true)
	})
}

func (v *View) toolProgressCaption(c *n.Context, t *n.Theme, phase string, started *time.Time, extent float32, clipped bool) {
	font := n.Font{Family: t.Font, Size: transcriptCaptionSize, Weight: 400}
	line := n.Row(c).AlignItems(n.Baseline).Height(20)
	line.Children(func() {
		phaseWidth := v.singleLineTextWidth(phase, font)
		var shownWidth float32
		conversationui.IndicatorAnimatedLabelSlot(c.Key("phase-slot"), 20, phase, phaseWidth+6, progressReclaimDuration, false, func(_ n.Element, shown float32, _ bool, _ n.ElementTransition) {
			shownWidth = shown
			n.Text(c.Key("phase"), phase).FontSize(transcriptCaptionSize).FixedLineHeight(20).TextColor(t.TextMuted).SingleLine().Shrink(0).Padding(0, 0, 0, 6).MinWidth(phaseWidth + 7).
				ContentTransition(n.ContentTransition{Animation: animationPointer(c, progressReclaimDuration)})
		})
		_, clockWidth := runningElapsed(c.Key("elapsed"), started, t.TextMuted, true)
		if clipped && extent < 1 {
			fade := max(0, (extent-.15)/.85)
			line.Width((shownWidth + clockWidth) * extent).Clip().Opacity(fade)
		}
	})
}

// toolRevealBottomInset matches the conversation dock's Bottom(8) offset so
// clamped reveals align the last exposed row above the composer surface.
const toolRevealBottomInset = 8

type pendingToolReveal struct {
	sessionID string
	group     string
	headingY  float32
	start     time.Time
	duration  time.Duration
}

func (v *View) toolRevealBudget(c *n.Context, list *n.ListState, heading n.Rect, clampedReveal bool) float32 {
	if list == nil {
		return 0
	}
	bounds := list.Bounds(c)
	if bounds.H <= 0 {
		return 0
	}
	visibleBottom := bounds.Y + bounds.H
	if v.composerBounds.H > 0 && v.composerBounds.Y > bounds.Y && v.composerBounds.Y < visibleBottom {
		visibleBottom = v.composerBounds.Y
	}
	if heading.H <= 0 {
		return max(120, visibleBottom-bounds.Y)
	}
	headingTop := heading.Y
	if clampedReveal {
		// Opening with a clamped reveal can lift the heading up to the top
		// safe inset; budget the post-glide visible height so newly uncovered
		// rows are not clipped during the 160ms animation.
		headingTop = min(headingTop, bounds.Y+transcriptStartInset)
	}
	// Cover the visible room below the heading plus a small buffer so trailing
	// rows glide smoothly behind the composer without dead frames.
	room := visibleBottom - (headingTop + heading.H + 8) + 12
	return min(bounds.H, max(120, room))
}

func (v *View) toggleToolGroup(c *n.Context, key string, index int, button n.Element, live bool) {
	if v.toolArrivals != nil {
		delete(v.toolArrivals.footerHandoffs, key)
	}
	to := float32(0)
	opening := v.Model.ToolDisclosure(key).Closed()
	if opening {
		to = 1
	}
	now := c.Now()
	baseDuration := motionAnimation(c, toolDisclosureDuration).Duration
	v.pendingToolReveal = nil
	var budget float32
	var fromEnd bool
	var clampedReveal bool
	var headingY float32
	if list := v.lists[v.Model.SessionID]; list != nil {
		if live && list.FollowingEnd() {
			// Live running groups keep bottom-follow active while expanding or
			// collapsing, keeping the reader pinned to live output above the composer.
			// Use FromEnd only when the transcript already overflows so short
			// conversations expand naturally downward from the stationary heading.
			budget = v.toolRevealBudget(c, list, n.Rect{}, false)
			fromEnd = conversationui.TranscriptScrollable(list)
		} else {
			headingY = button.Bounds().Y - list.Bounds(c).Y
			// Hold the clicked heading steady on the click frame (and strictly
			// on collapse). When opening, applyPendingToolReveal upgrades this
			// anchor to a clamped reveal once the child rows enter layout.
			list.KeepRowWithinContent(index, headingY)
			clampedReveal = opening
			budget = v.toolRevealBudget(c, list, button.Bounds(), clampedReveal)
		}
	}
	duration := v.animateToolGroupBudget(key, to, now, baseDuration, budget, fromEnd)
	if clampedReveal {
		v.pendingToolReveal = &pendingToolReveal{
			sessionID: v.Model.SessionID,
			group:     key,
			headingY:  headingY,
			start:     now,
			duration:  duration,
		}
	}
	v.Model.SetToolDisclosure(key, v.Model.ToolDisclosure(key).Toggle())
	c.AnimationFrame()
}

func (v *View) applyPendingToolReveal(c *n.Context, state *n.ListState, rows []transcriptRow) {
	pending := v.pendingToolReveal
	if pending == nil {
		return
	}
	v.pendingToolReveal = nil
	if state == nil || pending.sessionID != v.Model.SessionID || v.Model.ToolDisclosure(pending.group).Closed() {
		return
	}
	headingRow := -1
	for i, row := range rows {
		if row.toolTitle && row.group == pending.group {
			headingRow = i
			break
		}
	}
	if headingRow < 0 {
		return
	}
	firstChild := headingRow + 1
	endChild := firstChild
	for endChild < len(rows) && rows[endChild].toolParent == pending.group {
		endChild++
	}
	if endChild <= firstChild {
		return
	}
	// When the expanded group sits at the tail of the transcript with only its
	// turn footer (and optional separator gap) below it, include that trailing
	// footer in the reveal span so short tail groups land cleanly at the true
	// transcript end without clipping the footer or flashing "最新消息".
	revealEnd := endChild
	tail := endChild
	for tail < len(rows) && (rows[tail].toolGap || rows[tail].footer != "") {
		tail++
	}
	if tail == len(rows) {
		revealEnd = tail
	}
	remaining := pending.duration
	if !pending.start.IsZero() {
		remaining = max(0, pending.duration-max(0, c.Now().Sub(pending.start)))
	}
	if v.reduceMotion {
		remaining = 0
	}
	state.KeepRowRevealWithinContent(
		headingRow+1,
		pending.headingY,
		firstChild+1,
		revealEnd+1,
		transcriptStartInset,
		toolRevealBottomInset,
		n.Animation{Duration: remaining, Ease: toolDisclosureEase},
	)
}

func (v *View) animateToolGroup(key string, to float32, now time.Time, duration time.Duration) {
	v.animateToolGroupBudget(key, to, now, duration, 0, false)
}

func (v *View) animateToolGroupBudget(key string, to float32, now time.Time, duration time.Duration, maxHeight float32, fromEnd bool) time.Duration {
	from := 1 - to
	if motion := v.toolMotions[key]; motion != nil {
		from, _ = motion.position(now)
		// Preserve the active reveal budget when reversing mid-flight so the
		// visible height curve remains continuous without jumping.
		if motion.maxHeight > 0 {
			maxHeight = motion.maxHeight
		}
	}
	if v.toolMotions == nil {
		v.toolMotions = map[string]*toolDisclosureMotion{}
	}
	duration = time.Duration(float32(duration) * max(to-from, from-to))
	v.toolMotions[key] = &toolDisclosureMotion{from: from, to: to, start: now, duration: duration, maxHeight: maxHeight, fromEnd: fromEnd}
	return duration
}

var rightChevron = svg("M8 5l5 5-5 5")

// A tool receipt describes closed calls, never a guessed turn completion.
func toolGroupResult(items []domain.Item) string {
	result := "completed"
	for _, item := range items {
		if item.Kind != "tool" {
			continue
		}
		if !item.Final {
			return ""
		}
		if toolIssueLabel(item) != "" || item.Status != "completed" {
			result = "ended"
		}
	}
	return result
}

func (v *View) toolTimelineItem(c *n.Context, t *n.Theme, row transcriptRow, inset float32) {
	icon := activityIcon(row.item.Presentation)
	var info conversationui.ToolTitleInfo
	if row.toolTitleInfo != nil {
		info = *row.toolTitleInfo
	} else {
		info = conversationui.ParseToolTitle(row.item)
	}
	label := info.Full()
	font := n.Font{Family: t.Font, Size: transcriptCaptionSize, Weight: 400}
	if info.IconPresentation != "" {
		icon = activityIcon(info.IconPresentation)
	} else if commandItem(row.item) {
		icon = commandActivityIcon(toolCommandForTitle(row.item, info))
	}
	morphP := float32(0)
	if domain.ReasoningSummary(row.item) {
		body := conversationui.ReasoningSummaryText(row.item)
		if body == "" {
			return
		}
		icon = transcriptThinkingIcon
		label, _, _ = strings.Cut(body, "\n")
		entry := v.reasoningStreamEntry(row.item.ID)
		morphP = v.leadingReasoningMorphProgress(row.toolParent, row.item.ID)
		closingBody := morphP >= 0.99 && v.closingStatusMorph(row.toolParent)
		bodySlot := n.Column(c.Key("reasoning-body")).FillWidth()
		if morphP > 0 && !closingBody {
			const indentDelta = (toolTimelineInset + toolGlyphSlot + toolTimelineGap) - (transcriptGlyphSlot + 6)
			bodySlot.Transform(n.Translation(-indentDelta*morphP, 0))
		}
		bodyFontSize := font.Size
		if closingBody {
			// Match standalone reasoning's 12px body size while folding out so
			// line wrapping never reflows on the merge frame before vanishing.
			bodyFontSize = 12
		}
		bodySlot.Children(func() {
			v.reasoningMarkdown(c.Key("reasoning"), row.item.ID, row.item, body, bodyFontSize, 20, !row.item.Final, entry.fresh)
		})
	} else if domain.ContextCompaction(row.item) {
		live := !row.item.Final && row.item.WorkID == "" && v.currentCompaction() == row.item.ID
		label = v.compactionItemLabel(row.item, live)
		n.Text(c.Key("compaction"), label).Font(font.Family).FontSize(font.Size).FontWeight(font.Weight).FixedLineHeight(20).TextColor(t.TextMuted).SingleLine().Selectable().
			ContentTransition(n.ContentTransition{Animation: animationPointer(c, 180*time.Millisecond)})
	} else {
		v.itemWithTitle(c, t, row.item, row.toolTitleInfo)
	}
	// The rail starts below the 20 DIP glyph slot, so the icon paints flat
	// without an opaque mask or offscreen compositing layer during disclosure.
	glyph := toolGlyph(c, icon, label, font, t.TextMuted).Absolute().Left(inset).Top(0)
	if morphP > 0 {
		// Fade the timeline glyph in once the sliding text clears the icon slot.
		glyph.Opacity(max(0, (.55-morphP)/.55))
	}
}
