package ui

import (
	"fmt"
	"math"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/conversationui"
	"shioji/internal/domain"
)

type transcriptRow struct {
	key           string
	item          domain.Item
	end           int // inclusive index in the projected items, including trailing spacers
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

func (r *transcriptRow) liveProcess() bool {
	return r.item.Kind == conversationui.ProcessHeader && r.item.Status == "live"
}

func tailToolGroup(rows []transcriptRow, turnID string) string {
	if len(rows) == 0 || rows[len(rows)-1].item.TurnID != turnID {
		return ""
	}
	row := rows[len(rows)-1]
	if row.toolTitle {
		return row.group
	}
	return row.toolParent
}

type replyBoundary struct {
	inputID    string
	pending    bool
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
	liveStates        map[string]*toolGroupLiveState
}

type toolGroupLiveState struct {
	captionOffset float32
	count         conversationui.IndicatorCount
	handedOff     bool
	live          reasoningLiveState
	exitAnim      persistentAnim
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
	bodyCH           *conversationui.ContentHeight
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
	return conversationui.OrderContinuationItems(items)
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
	for i := range rows {
		row := &rows[i]
		item := &row.item
		turn, ok := turns[item.TurnID]
		if !ok || item.TurnID == "" || row.end < 0 || turn.Presentation == "compaction" && turn.StopReason == "" {
			continue
		}
		tail, seen := tails[item.TurnID]
		if !seen {
			tail.start = turn.StartedAt
		}
		if item.Kind == "user" && item.ReplyTo != "" && item.Status == "dispatching" && tail.replied {
			// Reserve the receipt's layout without treating a pending answer
			// as an accepted input or restarting the elapsed clock.
			if boundaries == nil {
				boundaries = make(map[int]*replyBoundary)
			}
			boundaries[tail.index] = &replyBoundary{inputID: item.ID, after: tail.after, pending: true}
			tail.after = item.ID
		} else if acceptedReplyInput(*item) {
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
		} else if item.Kind == conversationui.ProcessHeader || item.Kind == "assistant" && item.WorkID == "" && !domain.HistorySpacer(*item) {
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
	for i := length - 1; i >= 0 && i < to; i-- {
		// Once all remaining footers are inserted the prefix is already
		// in place, including the common case of one trailing footer.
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
	spacer := domain.HistorySpacer
	var processTurn string
	for i := range items {
		item := &items[i]
		// Process projection already removed receipts attached to requests.
		// A receipt left on this page needs its own row until its anchor loads.
		if item.Kind == conversationui.ProcessHeader {
			processTurn = item.TurnID
		} else if item.Kind == "request_result" && processTurn != "" && item.TurnID == processTurn {
			spacer = conversationui.ProcessHistorySpacer
		}
		if item.Kind == "request_result" {
			receipts.recordResult(*item)
		}
		if commandItem(*item) {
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
	var proseAfterCollapse string
	arrival := func(key string) float32 {
		seen[key] = true
		if !baseline && arrivals.seen != nil && !arrivals.seen[key] && !v.reduceMotion {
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
		// A process fold or history refresh can remove the heading before
		// its final frame. No row remains to sample and retire that motion.
		for key := range v.toolMotions {
			if !seen[key] {
				delete(v.toolMotions, key)
			}
		}
		for key, motion := range arrivals.motions {
			// Rows can change presentation without changing identity. An
			// arrival no longer sampled by its row must still expire.
			if !seen[key] || v.reduceMotion || v.frameTime.Sub(motion.start) >= motion.duration {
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
		for key := range arrivals.liveStates {
			if !seen[key] {
				delete(arrivals.liveStates, key)
			}
		}
	}()
	if cap(arrivals.nextContent) < len(items)+1 {
		arrivals.nextContent = make([]int, len(items)+1)
	}
	nextContent := arrivals.nextContent[:len(items)+1]
	nextContent[len(items)] = len(items)
	latestTool := -1
	spans := app.ToolSpans(items, v.Model.Details[v.Model.SessionID].History, spacer)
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
		nextContent[i] = nextContent[i+1]
		if !inToolSpan[i] && !spacer(items[i]) {
			nextContent[i] = i
		}
		if latestTool < 0 && inToolSpan[i] && !spacer(items[i]) {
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
	// The worker can deliver prose and the next activity in one snapshot.
	// Capture the painted owner before syncRunningGroup assigns its successor.
	var prevLiveSlot *indicatorHandoff
	prevOwner := v.indicatorState.PrevOwner
	if v.Model.Connected && activeTurn != "" && arrivals.seen != nil && liveActivity.sending == "" && !liveActivity.waiting &&
		v.indicatorState.TurnID == activeTurn && !v.reduceMotion && !baseline && !collapseHistory {
		key := prevOwner.Key
		label := ""
		var originX float32
		switch prevOwner.Kind {
		case conversationui.IndicatorOwnerTurnFooter:
			if p := v.runningProgress; p != nil && p.turn == activeTurn && arrivals.seen[key] {
				label = p.shownToolCaption()
			}
		case conversationui.IndicatorOwnerExpandedTool, conversationui.IndicatorOwnerFoldedTool:
			if p := v.runningProgress; p != nil && p.turn == activeTurn && key == v.runningGroup {
				label = p.shownToolCaption()
				if prevOwner.Kind == conversationui.IndicatorOwnerExpandedTool {
					key += ":status"
				} else if st := arrivals.liveStates[key]; st != nil {
					originX = st.captionOffset
				}
			}
		case conversationui.IndicatorOwnerCompaction:
			label = "正在压缩上下文"
		case conversationui.IndicatorOwnerEmptyReasoning:
			if prev, ok := arrivals.standalone[key]; ok && prev.wasLive {
				label = prev.label
			}
		}
		if label != "" {
			prevLiveSlot = conversationui.RowHandoff(prevOwner, v.historyRowBounds[key].Y, v.historyScrollY,
				label, v.runningElapsedStart(liveTurn), v.indicatorState.VisualPhase, v.frameTime)
			if prevLiveSlot.Glide != nil {
				prevLiveSlot.Glide.OriginX = originX
			}
		}
	}
	var rows []transcriptRow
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
		if st := arrivals.liveStates[prevOwner.Key]; st != nil && prevOwner.Key != targetKey {
			st.handedOff = true
		}
		handoff := snap.Clone()
		// A direct footer replacement inherits its slot. The list may revise
		// its scroll estimate without moving any visible rows. Only glide from
		// the footer when new content arrived ahead of the replacement too.
		if prevOwner.Kind == conversationui.IndicatorOwnerTurnFooter && (len(rows) == 0 || arrivals.seen[rows[len(rows)-1].key]) {
			handoff.ClearGlide()
		}
		arrivals.footerHandoffs[targetKey] = handoff
		v.toolsAnimating = true
	}
	// Each tool run adds a title, optional trailing summary and gap.
	// Subtract collapsed spans so collapsing a long tool group does not allocate
	// a huge backing slice for a handful of visible rows.
	rowCap := len(items) + len(spans) + len(v.Model.Details[v.Model.SessionID].Turns) + 1
	if !collapseHistory {
		for start, span := range spans {
			if span.End < len(items) && items[span.End].Kind == "user" {
				rowCap++
			}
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
	rows = make([]transcriptRow, 0, max(16, rowCap))
	list := v.lists[v.Model.SessionID]
	var revealingProcess bool
	for i := 0; i < len(items); {
		item := items[i]
		if item.Kind == conversationui.ProcessHeader {
			revealingProcess = list != nil && list.process.RevealingBody(item.ID)
		} else if revealingProcess && !list.process.InProcess(&item) {
			revealingProcess = false
		}
		if revealingProcess && arrivals.seen != nil {
			arrivals.seen[item.ID] = true
			delete(arrivals.motions, item.ID)
		}
		// A reply summary replaces the empty thinking slot in place.
		if h := arrivals.steerFooter; h != nil && !h.direct && h.reasoning == item.ID && spacer(item) {
			i++
			continue
		}
		outgoingReasoning := v.outgoingSteerReasoning(item.ID) != nil
		// A hidden receipt with no turn or an older turn can end a source
		// span without putting anything below the current tool group.
		liveEmptyReasoning := liveReasoningID != "" && item.ID == liveReasoningID && !inToolSpan[i] &&
			domain.ReasoningSummary(item) && !item.Final && item.WorkID == "" && item.TurnID == activeTurn &&
			nextContent[i+1] == len(items) && latestTool < i && tailToolGroup(rows, activeTurn) == ""
		if spacer(item) && !liveEmptyReasoning && !outgoingReasoning {
			if len(rows) > 0 {
				rows[len(rows)-1].end = i
			}
			i++
			continue
		}
		span, grouped := spans[i]
		if !grouped {
			progress := float32(1)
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
					v.Model.SetCollapsed(newDiscKey, collapsed)
					v.Model.ForgetCollapsed(oldDiscKey)
				}
			}
			liveStandaloneCompaction := domain.ContextCompaction(item) && !item.Final && item.WorkID == "" &&
				liveCompactionID == item.ID && item.TurnID == activeTurn && nextContent[i+1] == len(items) && latestTool < i
			if (liveEmptyReasoning || liveStandaloneCompaction) && prevLiveSlot != nil && !baseline && !collapseHistory && !arrivals.seen[item.ID] {
				recordIndicatorHandoff(item.ID, prevLiveSlot)
			} else if item.Kind == "assistant" {
				// A live first line needs a layout reveal as well as Markdown's
				// ink reveal. Keep old rows visible on remount and history refresh.
				stream := v.replyStreams[item.ID]
				if stream != nil && stream.live() && !baseline && !collapseHistory &&
					item.Text != "" && len(item.Questions) == 0 && item.PlanProposal == nil {
					if item.ID == proseAfterCollapse && !arrivals.seen[item.ID] && arrivals.motions[item.ID] == nil {
						// Replace the height of the closing group at the same rate,
						// even when the next tool arrives alongside the prose.
						arrivals.motions[item.ID] = &toolDisclosureMotion{
							to: 1, start: v.frameTime, duration: toolDisclosureDuration,
							ease: func(t float32) float32 { return 1 - toolDisclosureEase(1-t) },
						}
					}
					// A preceding receipt delays mounting Markdown. Let its
					// timer start this arrival when the text becomes visible.
					if !v.frameTime.Before(stream.revealAfter) {
						progress = arrival(item.ID)
					}
				} else {
					seen[item.ID] = true
					// Stop, a question or a plan now owns the same reply row.
					delete(arrivals.motions, item.ID)
				}
			} else if item.Kind == "user" || item.Kind == conversationui.ProcessHeader {
				// The header takes over an existing indicator. Only the
				// process body should animate its height and opacity.
				seen[item.ID] = true
			} else if item.Kind != "request" && item.Kind != "request_result" {
				progress = arrival(item.ID)
			}
			if domain.ReasoningSummary(item) {
				display := conversationui.ReasoningForDisplay(item)
				label := display.Name
				if label == "" {
					label = "思考摘要"
				}
				hasBody := activityHasBody(display)
				wasLive := liveEmptyReasoning && !hasBody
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
					snap.bodyCH = prev.bodyCH
					if prev.bodyCH != nil {
						snap.bodyReported, snap.bodyNatural, snap.collapseStarted, snap.collapseDuration = prev.bodyCH.CollapseState()
						if snap.bodyNatural > 0 {
							snap.openFraction = min(1, max(0, snap.bodyReported/snap.bodyNatural))
						} else if snap.wasOpen {
							snap.openFraction = 1
						}
						snap.capturedAt = v.frameTime
					} else {
						snap.openFraction = prev.openFraction
						snap.bodyReported = prev.bodyReported
						snap.bodyNatural = prev.bodyNatural
						snap.collapseStarted = prev.collapseStarted
						snap.collapseDuration = prev.collapseDuration
						snap.capturedAt = prev.capturedAt
					}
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
					if next.Kind == "assistant" && v.toolMotions[key].from == 1 {
						proseAfterCollapse = next.ID
					}
				}
				disclosure = disclosure.ObserveProse()
			}
			v.Model.SetToolDisclosure(key, disclosure)
		}
		liveTail := activeTurn != "" && item.TurnID == activeTurn && latestTool < end && !hasLaterContent
		// The process reveal already moves every group in this segment.
		// Replaying their arrivals would leave hundreds of separate reveal
		// ranges when the shorter process animation ends.
		if revealingProcess && arrivals.seen != nil {
			arrivals.seen[key] = true
			delete(arrivals.motions, key)
			if !disclosure.Closed() {
				for j := i; j < end; j++ {
					arrivals.seen[items[j].ID] = true
					delete(arrivals.motions, items[j].ID)
				}
			}
		}
		if arrivals.seen != nil && !arrivals.seen[key] && !baseline && !collapseHistory && len(arrivals.standalone) > 0 {
			var origin standaloneReasoningSnapshot
			foundOrigin := false
			if domain.ReasoningSummary(item) || domain.ContextCompaction(item) {
				origin, foundOrigin = arrivals.standalone[item.ID]
			}
			if !foundOrigin {
				for k := i - 1; k >= 0 && items[k].TurnID == item.TurnID && spacer(items[k]); k-- {
					if domain.ReasoningSummary(items[k]) {
						if prev, ok := arrivals.standalone[items[k].ID]; ok {
							origin, foundOrigin = prev, true
							break
						}
					}
				}
			}
			if foundOrigin {
				if origin.wasLive && liveTail && prevLiveSlot != nil {
					if !disclosure.Closed() {
						recordIndicatorHandoff(key+":status", prevLiveSlot)
					} else {
						recordIndicatorHandoff(key, prevLiveSlot)
					}
				}
				if origin.bodyCH != nil {
					origin.bodyReported, origin.bodyNatural, origin.collapseStarted, origin.collapseDuration = origin.bodyCH.CollapseState()
					if origin.bodyNatural > 0 {
						origin.openFraction = min(1, max(0, origin.bodyReported/origin.bodyNatural))
					} else if origin.wasOpen {
						origin.openFraction = 1
					}
					origin.wasOpen = origin.wasOpen || origin.bodyReported > 0.5
					origin.capturedAt = v.frameTime
				}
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
				if !v.reduceMotion && !(origin.wasLive && !willOpen && arrivals.footerHandoffs[key] != nil) {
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
							if !spacer(call) {
								arrivals.seen[call.ID] = true
								delete(arrivals.motions, call.ID)
							}
						}
					} else if origin.wasOpen && !willOpen {
						v.toolMotions[key] = &toolDisclosureMotion{from: 1, to: 0, start: morphStart, duration: morphDur, ease: morphEase}
						for _, call := range items[i:end] {
							if !spacer(call) {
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
		if liveTail && item.TurnID == activeTurn && prevLiveSlot != nil && prevOwner.Key != key && !arrivals.seen[key] {
			if disclosure.Closed() {
				recordIndicatorHandoff(key, prevLiveSlot)
			} else {
				// Keep the heading and detail reveals. Only the status is
				// already visible and must not share their entrance opacity.
				recordIndicatorHandoff(key+":status", prevLiveSlot)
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
		if !show {
			for j := i; j < end; j++ {
				call := &items[j]
				if spacer(*call) {
					continue
				}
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
		if show && conversationui.NeedsGroupTitles(items[i:end]) {
			disambiguated = v.disambiguateToolTitles(key, items[i:end])
		}
		for j := i; show && j < end; j++ {
			if spacer(items[j]) || (liveTail && liveCompactionID != "" && items[j].ID == liveCompactionID) {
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
			seen[key+":status"] = true
			if arrivals.footerHandoffs[key+":status"] != nil || (morph != nil && morph.origin.wasLive && !disclosure.Closed()) {
				statusOpacity = 1
			}
			if freshGroup && liveTail && !disclosure.Closed() {
				// Keep the visible footer's full height while the heading
				// and tool rows reveal above its new position.
				fromReplyFooter := progress != nil && progress.turn == item.TurnID && v.runningGroup == "" && v.runningReasoning == ""
				sh := v.steerFooterTransition()
				if fromReplyFooter || arrivals.footerHandoffs[key+":status"] != nil || sh != nil && sh.direct && sh.turn == item.TurnID {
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
	toolTimelineGap        = conversationui.ActivityDetailGap
	toolSummaryGap         = conversationui.ActivityGap
	toolDisclosureDuration = 160 * time.Millisecond
)

func toolGlyph(icon *n.SVG, label string, font n.Font, color s.Color) n.Element {
	return transcriptMarkerSlot().Children(func() { transcriptSymbol(icon, label, font, color) })
}

func toolCountLabel(count conversationui.IndicatorCount, label string, font n.Font) {
	m := inlineFontMetrics(label, font)
	count.Render(conversationui.IndicatorNumberStyle{
		Font: font, Metrics: conversationui.IndicatorMetrics{Ascent: m.ascent, Descent: m.descent, LineHeight: 20},
		Ink: s.Palette.TextMuted,
	}, func() {
		n.Text(label).Key("heading-label").Style(s.FontSize(font.Size), s.FixedLineHeight(20), s.SingleLine(true))
	})
}

func (v *View) toolGroupTitle(t *n.Theme, row transcriptRow, index int) {
	c := n.Current()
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
				phase, elapsed, shimmerAt = progress.toolCaption(), v.toolElapsed(row.item.TurnID), progress.started
			}
		}
	} else if h := v.steerFooterTransition(); h != nil && h.inline && h.toolGroup == row.group {
		// Both destinations take the entire live line from the folded title.
		steerH = h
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
	if live && !opened && (morph == nil || originLive) && !disclosing {
		fh, _ = v.activeIndicatorHandoff(row.group)
	}
	fhLabelU, fhGlideU := v.handoffProgressSignals(fh)
	statusHandoff := morph != nil && !originLive && !opened && morph.keepStatus && morphProgress > 0
	originLiveFoldedMorph := fh == nil && originLive && !opened && morphProgress > 0 && morph.origin.label != ""
	inlineFactor := 1 - morphProgress
	if fh != nil {
		inlineFactor = 1
	}
	dotWeight := inline * inlineFactor
	if opened && originLive && live {
		inline = 0
		dotWeight = 0
		originLive = false
	} else if originLive {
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
			phase, elapsed, shimmerAt = progress.toolCaption(), v.toolElapsed(row.item.TurnID), progress.started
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
	button := n.ButtonBase().Key("activity-heading").Style(
		s.AlignSelf(s.Start),
		s.Height(20),
		s.Justify(s.Start),
		textHoverStyle(s.Palette.TextMuted),
	).Label(label).Description(description).Expanded(opened)
	var liveState *toolGroupLiveState
	if v.toolArrivals != nil {
		if v.toolArrivals.liveStates == nil {
			v.toolArrivals.liveStates = map[string]*toolGroupLiveState{}
		}
		liveState = v.toolArrivals.liveStates[row.group]
		if liveState == nil {
			liveState = &toolGroupLiveState{}
			v.toolArrivals.liveStates[row.group] = liveState
		}
	} else {
		liveState = &toolGroupLiveState{}
	}
	liveState.count.Observe(label, c.Now())
	lastLive := &liveState.live
	font := n.Font{Family: t.Font, Size: transcriptCaptionSize, Weight: 400}
	liveFolded := live && !opened && !disclosing && !suppressInline
	if liveFolded && phase != "" {
		liveState.handedOff = false
		liveState.captionOffset = v.singleLineTextWidth(label, font) + toolSummaryGap
		lastLive.caption = phase
		lastLive.started = elapsed
		lastLive.phase = titleShimmerAt
	}
	list := v.lists[v.Model.SessionID]
	hasExternalExit := steerH != nil || stoppingExtent > 0 || list != nil && list.process.Live != ""
	liveTarget := float32(0)
	if liveFolded {
		liveTarget = 1
	}
	now := c.Now()
	reduceMotion := n.Untrack(c.Preferences).ReduceMotion
	if !liveState.exitAnim.inited {
		liveState.exitAnim = newPersistentAnim(liveTarget)
	}
	if opened || disclosing || hasExternalExit || reduceMotion {
		liveState.exitAnim.jump(liveTarget, now)
	} else {
		liveState.exitAnim.animate(liveTarget, now, motionAnimation(180*time.Millisecond), reduceMotion)
	}
	exitAnim := liveState.exitAnim.bind(c, reduceMotion)
	exitWeight := exitAnim.Peek()
	exitingFoldedLive := !live && !opened && !disclosing && !hasExternalExit && morph == nil && exitWeight > 0 && lastLive.caption != ""
	handoffToProse := false
	if exitingFoldedLive {
		inline = exitWeight
		phase, elapsed, shimmerAt = lastLive.caption, lastLive.started, lastLive.phase
		titleShimmerAt = lastLive.phase
		// A second owner can arrive before the old title finishes settling.
		// Remounting the title must not bring the departed dot back.
		if progress != nil && progress.handoff != nil && progress.handoff.Group == row.group {
			liveState.handedOff = true
			lastLive.caption = progress.handoff.Label
			phase = lastLive.caption
		}
		handoffToProse = liveState.handedOff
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
	terminalWeightFn := func() float32 {
		if exitingFoldedLive {
			w := exitAnim.Get()
			if handoffToProse {
				u := max(0, min(1, 1-w))
				return n.EaseOut(max(0, min(1, (u-0.10)/0.45)))
			}
			return 1 - w
		}
		return terminalWeight
	}
	dotWeightFn := func() float32 {
		if exitingFoldedLive {
			if handoffToProse {
				return 0
			}
			return exitAnim.Get()
		}
		return dotWeight
	}
	iconColor := s.Palette.TextMuted
	button.Children(func() {
		line := n.Row().Key("heading-line").Style(s.Height(conversationui.ActivityLineHeight), s.Align(s.Baseline))
		if liveFolded && list != nil {
			list.process.ExpandedIndicator(line, 0, row.group, label)
		} else if list != nil && list.process.RetiringIndicator(row.group) {
			line.Style(s.Invisible(true))
		}
		shimmerWeight := dotWeight
		if statusHandoff {
			shimmerWeight = max(shimmerWeight, max(0, min(1, (14-morph.closingY(v.frameTime))/14)))
		}
		if shimmerWeight > 0 && inline > 0 {
			line.Label("工具组运行状态")
		}
		glidingIntoFold := fh != nil && fh.Glide != nil && fh.Glide.OriginY > 0 && n.Untrack(fhGlideU) < 1 && !reduceMotion
		var foldGlideFn func(n.Rect) s.Transform
		if glidingIntoFold {
			foldGlideFn = v.rowGlideTransform(fh.Glide, fhGlideU)
			n.Watch(fhGlideU, func(_, _ float32) {
				if line.Valid() {
					line.Repaint()
				}
			})
		}
		n.Watch(func() bool { return disclosing || statusHandoff || glidingIntoFold && fhGlideU() < 1 }, func(moving, _ bool) {
			v.smoothedIndicatorShimmer(line, titleShimmerAt, shimmerWeight, moving)
		})
		line.Children(func() {
			conversationui.IndicatorIconCrossfadeSlot(
				transcriptGlyphSlot,
				20,
				toolSummaryGap,
				terminalWeightFn,
				func() float32 { return thinkingWeight },
				dotWeightFn,
				func(a func() float32) {
					transcriptSymbol(transcriptToolGroupIcon, label, font, iconColor).Style(s.Opacity(a))
				},
				func(a func() float32) {
					originIcon := morph.origin.settledIcon
					if originIcon == nil {
						originIcon = activityIcon("reasoning")
					}
					transcriptSymbol(originIcon, label, font, iconColor).Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Opacity(a))
				},
				func(a func() float32) n.Element {
					dot := transcriptStatusDot(label, font, s.Palette.Success, live || originLive, titleShimmerAt).Style(s.Opacity(a))
					if glidingIntoFold {
						n.Watch(fhGlideU, func(_, _ float32) { dot.Repaint() })
					}
					return dot
				},
				foldGlideFn,
			)
			if originLiveFoldedMorph {
				m := morph
				uInit := m.elapsedFraction(c.Now())
				if reduceMotion {
					uInit = 1
				}
				uSig := n.NewSignal(uInit)
				if uInit < 1 && !reduceMotion {
					n.OnFrame(func(f n.Frame) bool {
						if n.Untrack(c.Preferences).ReduceMotion {
							uSig.Set(1)
							return false
						}
						u := m.elapsedFraction(f.Now)
						uSig.Set(u)
						return u < 1
					})
				}
				if phase == "" && progress != nil {
					phase, elapsed = progress.toolCaption(), v.toolElapsed(row.item.TurnID)
				}
				if phase == "" {
					phase = "进行中"
				}
				if elapsed == nil {
					elapsed = morph.origin.started
				}
				outW := v.singleLineTextWidth(morph.origin.label, font)
				labelW := v.singleLineTextWidth(label, font)
				phaseW := v.singleLineTextWidth(phase, font)
				inW := labelW + toolSummaryGap + phaseW
				v.renderIndicatorHandoffBox(t, morph.origin.label, outW, inW, uSig.Get, func() {
					n.Text(label).Key("heading-label").Style(s.FontSize(transcriptCaptionSize), s.FixedLineHeight(20), s.SingleLine(true), s.NoShrink(true))
					n.Text(phase).Key("phase").Style(s.MarginStart(toolSummaryGap), s.FontSize(transcriptCaptionSize), s.FixedLineHeight(20), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.NoShrink(true))
				})
				runningElapsed(elapsed, true)
				inlineSymbolWithAnimation(transcriptChevron, label, font, conversationui.ActivityChevronSize, iconColor, n.Animation{}, -90).Style(
					s.MarginStart(toolSummaryGap),
					s.Opacity(func() float32 { return conversationui.IndicatorChevronOpacity(uSig.Get()) }),
				)
				return
			}
			countAnimation := motionAnimation(180 * time.Millisecond)
			if fh != nil {
				targetW := v.singleLineTextWidth(label, font)
				conversationui.IndicatorPrefixRevealBox("heading-label-box", 20, targetW, toolSummaryGap, fhLabelU, func(alpha, offsetX func() float32) {
					n.Text(label).Key("heading-label").Style(
						s.FontSize(transcriptCaptionSize),
						s.FixedLineHeight(20),
						s.SingleLine(true),
						s.MinWidth(targetW),
						s.Opacity(alpha),
						s.X(offsetX),
					)
				})
			} else if morphProgress > 0 && morph.origin.label != "" {
				originW := v.singleLineTextWidth(morph.origin.label, font)
				targetW := v.singleLineTextWidth(label, font)
				conversationui.IndicatorMorphTitleBox(
					"heading-label-box",
					20,
					originW,
					targetW,
					func() float32 { return morphProgress },
					func() float32 { return morph.elapsedFraction(v.frameTime) },
					statusHandoff,
					func(outAlpha, inAlpha func() float32) {
						n.Text(label).Key("heading-label").Style(s.FontSize(transcriptCaptionSize), s.FixedLineHeight(20), s.SingleLine(true), s.Opacity(inAlpha), s.MinWidth(max(originW, targetW)))
						n.Show(func() bool { return outAlpha() > 0 }, func() {
							n.Text(morph.origin.label).Key("heading-origin").Style(s.FontSize(transcriptCaptionSize), s.FixedLineHeight(20), s.SingleLine(true), s.Position(s.Absolute), s.Left(0), s.Top(0), s.Opacity(outAlpha))
						})
					},
					func(naturalW float32) {
						morphAnim := motionAnimation(morph.duration)
						if !c.Preferences().ReduceMotion {
							if morph.ease != nil {
								morphAnim.Ease = morph.ease
							} else {
								morphAnim.Ease = n.EaseInOut
							}
						}
						n.Text(label).Key("heading-label").Style(s.FontSize(transcriptCaptionSize), s.FixedLineHeight(20), s.SingleLine(true), s.MinWidth(naturalW)).ContentTransition(n.ContentTransition{Animation: morphAnim})
					},
				)
			} else {
				n.Column().Key("heading-label-box").Style(s.MinHeight(20), s.MinWidth(0), s.NoShrink(true)).Children(func() {
					if morphProgress > 0 {
						morphAnim := motionAnimation(morph.duration)
						if !reduceMotion {
							if morph.ease != nil {
								morphAnim.Ease = morph.ease
							} else {
								morphAnim.Ease = n.EaseInOut
							}
						}
						n.Text(label).Key("heading-label").Style(s.FontSize(transcriptCaptionSize), s.FixedLineHeight(20), s.SingleLine(true)).
							ContentTransition(n.ContentTransition{Animation: morphAnim})
					} else {
						toolCountLabel(liveState.count, label, font)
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
				outW := v.singleLineTextWidth(phase, font) + toolSummaryGap
				if elapsed != nil && !elapsed.IsZero() {
					clockFont := n.Font{Family: t.Font, Size: transcriptCaptionSize, Weight: 400, Features: "tnum"}
					cw := v.singleLineTextWidth(elapsedActivityLabel(*elapsed, c.Now()), clockFont)
					outW += 6 + cw
				}
				inW := float32(0)
				if outcome != "" {
					inW = toolSummaryGap + v.singleLineTextWidth(outcome, font)
				}
				conversationui.IndicatorExitTailBox(
					"exit-tail-box",
					20,
					outW,
					inW,
					func() float32 { return max(0, min(1, 1-exitAnim.Get())) },
					handoffToProse,
					func(_ func() float32) {
						n.Text(phase).Key("out-phase").Style(s.MarginStart(toolSummaryGap), s.FontSize(transcriptCaptionSize), s.FixedLineHeight(20), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.NoShrink(true))
						if !handoffToProse {
							runningElapsed(elapsed, true)
						}
					},
					func(_ func() float32) {
						n.Text(outcome).Key("outcome").Style(s.FontSize(transcriptCaptionSize), s.FixedLineHeight(20), s.TextColor(s.Palette.TextMuted), s.MarginStart(toolSummaryGap), s.SingleLine(true), s.NoShrink(true))
					},
				)
			} else {
				if outcome != "" {
					n.Text(outcome).Key("outcome").Style(s.FontSize(transcriptCaptionSize), s.FixedLineHeight(20), s.TextColor(s.Palette.TextMuted), s.MarginStart(toolSummaryGap)).
						ContentTransition(n.ContentTransition{Numeric: true, Animation: countAnimation})
				}
				if ridingDisclose && morph == nil && phase != "" {
					// Smoothly glide the chevron left/right via MarginStart rather than
					// inserting a non-text Box child (which would shift AlignItems(Baseline)).
					tailW := v.singleLineTextWidth(phase, font) + toolSummaryGap
					if elapsed != nil && !elapsed.IsZero() {
						clockFont := n.Font{Family: t.Font, Size: transcriptCaptionSize, Weight: 400, Features: "tnum"}
						tailW += 6 + v.singleLineTextWidth(elapsedActivityLabel(*elapsed, c.Now()), clockFont)
					}
					discloseTailSpacer = tailW * (1 - row.toolReveal)
				} else if inlineExtent > 0 {
					if fh != nil {
						v.toolProgressCaptionHandoff(t, phase, elapsed, fh, fhLabelU, progress, foldGlideFn)
					} else {
						v.toolProgressCaptionReactive(t, phase, progress, elapsed, inlineExtent, true)
					}
				}
			}
			if stoppingExtent > 0 {
				width := v.singleLineTextWidth(stopLabel, font)
				conversationui.IndicatorStopBadge("stopping", 20, width+toolSummaryGap, func() float32 { return stoppingExtent }, func() {
					n.Text(stopLabel).Style(s.MarginStart(toolSummaryGap), s.SingleLine(true), s.FixedLineHeight(20), s.FontSize(transcriptCaptionSize), s.TextColor(s.Palette.TextMuted))
				})
			}
			clockOpacity := float32(0)
			if fh == nil && originLive && inlineExtent == 0 && morphProgress > 0 && morph.origin.started != nil && !morph.origin.started.IsZero() {
				clockOpacity = max(0, (morphProgress-.45)/.55)
			}
			chevronOpacityFn := func() float32 { return 1 }
			if fh != nil {
				chevronOpacityFn = func() float32 { return conversationui.IndicatorChevronOpacity(fhLabelU()) }
			} else if originLive && morphProgress > 0 {
				v := max(0, min(1, (.75-morphProgress)/.75))
				chevronOpacityFn = func() float32 { return v }
			}
			angle := -90 * (1 - row.toolReveal)
			if statusHandoff {
				angle = morph.closingChevronAngle(v.frameTime)
			}
			if reduceMotion {
				angle = -90
				if opened {
					angle = 0
				}
			}
			if clockOpacity > 0 {
				clockFont := n.Font{Family: t.Font, Size: transcriptCaptionSize, Weight: 400, Features: "tnum"}
				clockW := v.singleLineTextWidth(elapsedActivityLabel(*morph.origin.started, c.Now()), clockFont)
				trailing := n.Row().Key("trailing-slot").Style(s.Height(20), s.NoShrink(true), s.Align(s.Baseline), s.MinWidth(clockW+toolSummaryGap))
				trailing.Children(func() {
					inlineSymbolWithAnimation(transcriptChevron, label, font, conversationui.ActivityChevronSize, iconColor, n.Animation{}, angle).Style(s.MarginStart(toolSummaryGap), s.Opacity(chevronOpacityFn))
					clockSlot := n.Row().Key("elapsed-slot").Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Height(20), s.Align(s.Baseline), s.Opacity(clockOpacity))
					clockSlot.Children(func() {
						runningElapsed(morph.origin.started, true)
					})
				})
			} else {
				inlineSymbolWithAnimation(transcriptChevron, label, font, conversationui.ActivityChevronSize, iconColor, n.Animation{}, angle).Style(s.MarginStart(toolSummaryGap+discloseTailSpacer), s.Opacity(chevronOpacityFn))
			}
		})
	})
	button.OnClick(func() {
		v.toggleToolGroup(row.group, index, button, live, row.count)
	})
}

func (v *View) toolGroupProgress(t *n.Theme, row transcriptRow) {
	c := n.Current()
	if h := v.outgoingSteerTool(row.toolParent); h != nil && row.toolParent != v.runningGroup {
		pSig := n.NewSignal(h.fraction(c.Now()))
		if pSig.Peek() < 1 {
			n.OnFrame(func(f n.Frame) bool {
				p := h.fraction(f.Now)
				pSig.Set(p)
				return p < 1
			})
		}
		// Reply footer glides the single live indicator across the steer bubble
		// from frame 0; preserve only the shrinking layout clearance so the
		// steered bubble destination Y stays stationary.
		n.Column().Style(
			s.Height(func() s.Length { return s.Px(24 * (1 - pSig.Get())) }),
			s.Width(s.Fill),
			s.Overflow(s.Clip),
		)
		return
	}
	progress := v.runningProgress
	if progress == nil || v.runningGroup != row.toolParent {
		return
	}
	if h := v.steerFooterTransition(); h != nil && h.direct && h.turn == row.item.TurnID {
		pSig := n.NewSignal(h.fraction(c.Now()))
		glideSig := n.NewSignal(h.glideFraction(c.Now()))
		if pSig.Peek() < 1 || glideSig.Peek() < 1 {
			n.OnFrame(func(f n.Frame) bool {
				p := h.fraction(f.Now)
				g := h.glideFraction(f.Now)
				pSig.Set(p)
				glideSig.Set(g)
				return p < 1 || g < 1
			})
		}
		n.Column().Style(
			s.Height(func() s.Length { return s.Px(24 * pSig.Get()) }),
			s.Width(s.Fill),
		).Children(func() {
			wrap := n.Column().Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0))
			wrap.TransformFunc(func(r n.Rect) s.Transform {
				if fn := v.indicatorGlideTransformFunc(h.originY, h.originScrollY, h.originX, glideSig.Get(), false); fn != nil {
					return fn(r)
				}
				return s.Transform{}
			})
			wrap.Children(func() {
				v.toolProgressLineWithShimmer(t, progress.toolCaption(), v.toolElapsed(row.item.TurnID), progress.started, 1, false, nil)
			})
		})
		return
	}
	if fh, _ := v.activeIndicatorHandoff(row.key); fh != nil && fh.Glide != nil {
		labelU, glideU := v.handoffProgressSignals(fh)
		line := n.Row().Style(s.Height(20), s.AlignSelf(s.Start), s.Align(s.Baseline)).Label("工具组运行状态")
		v.bindIndicatorGlide(line, fh.Glide, glideU)
		n.Watch(func() bool { return glideU() < 1 }, func(moving, _ bool) {
			v.smoothedIndicatorShimmer(line, progress.started, 1, moving)
		})
		line.Children(func() {
			phase := progress.toolCaption()
			font := n.Font{Family: t.Font, Size: transcriptCaptionSize, Weight: 400}
			transcriptStatusDot(phase, font, s.Palette.Success, true, progress.started)
			v.toolProgressCaptionHandoff(t, phase, v.toolElapsed(row.item.TurnID), fh, labelU, progress, nil)
		})
		return
	}
	if morph, p := v.activeToolGroupMorph(row.toolParent); morph != nil && p > 0 {
		if morph.origin.wasLive && !v.Model.ToolDisclosure(row.toolParent).Closed() {
			v.toolProgressLineWithShimmer(t, progress.toolCaption(), v.toolElapsed(row.item.TurnID), progress.started, 1, false, progress)
			return
		}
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
			phase := progress.toolCaption()
			elapsed := v.toolElapsed(row.item.TurnID)
			line := n.Row().Style(s.Height(20), s.AlignSelf(s.Start), s.Align(s.Baseline)).Label("工具组运行状态")
			if liftY < 0 {
				line.Style(s.Y(liftY))
			}
			font := n.Font{Family: t.Font, Size: transcriptCaptionSize, Weight: 400}
			line.Children(func() {
				transcriptStatusDot(phase, font, s.Palette.Success, true, progress.started)
				if captionOpacity > 0 {
					n.Row().Key("caption-wrap").Style(s.Height(20), s.Align(s.Baseline), s.Opacity(captionOpacity)).Children(func() {
						v.toolProgressCaption(t, phase, elapsed, 1, false)
					})
				}
			})
			return
		}
	}
	if row.opacity <= 0 {
		n.Column().Style(s.Height(20))
		return
	}
	if row.opacity < 1 {
		phase := progress.toolCaption()
		elapsed := v.toolElapsed(row.item.TurnID)
		font := n.Font{Family: t.Font, Size: transcriptCaptionSize, Weight: 400}
		var originX float32
		if row.count > 0 {
			if morph, p := v.activeToolGroupMorph(row.toolParent); morph == nil || p <= 0 {
				originX = v.singleLineTextWidth(fmt.Sprintf("%d 次工具调用", row.count), font) + toolSummaryGap
			}
		}
		conversationui.IndicatorDiscloseRideLine(
			20,
			24,
			originX,
			func() float32 { return row.opacity },
			0,
			"工具组运行状态",
			func(line n.Element) {
				v.smoothedIndicatorShimmer(line, progress.started, 1, true)
			},
			func() n.Element {
				return transcriptStatusDot(phase, font, s.Palette.Success, true, progress.started)
			},
			func() {
				v.toolProgressCaption(t, phase, elapsed, 1, false)
			},
		)
		return
	}
	v.toolProgressLineWithShimmer(t, progress.toolCaption(), v.toolElapsed(row.item.TurnID), progress.started, row.opacity, true, progress)
}

func (v *View) toolElapsed(turnID string) *time.Time {
	for _, turn := range v.Model.Details[v.Model.SessionID].Turns {
		if turn.ID == turnID {
			return v.runningElapsedStart(turn)
		}
	}
	return nil
}

func (v *View) toolProgressLine(t *n.Theme, phase string, elapsed *time.Time, shimmerAt time.Time, opacity float32) {
	v.toolProgressLineWithShimmer(t, phase, elapsed, shimmerAt, opacity, true, nil)
}

func (v *View) toolProgressLineWithShimmer(t *n.Theme, phase string, elapsed *time.Time, shimmerAt time.Time, opacity float32, withShimmer bool, progress *runningProgress) {
	line := n.Row().Style(s.Height(20), s.AlignSelf(s.Start), s.Align(s.Baseline)).Label("工具组运行状态")
	if withShimmer {
		v.smoothedIndicatorShimmer(line, shimmerAt, opacity, false)
	} else if opacity < 1 {
		line.Style(s.Opacity(opacity))
	}
	font := n.Font{Family: t.Font, Size: transcriptCaptionSize, Weight: 400}
	line.Children(func() {
		transcriptStatusDot(phase, font, s.Palette.Success, true, shimmerAt)
		v.toolProgressCaptionReactive(t, phase, progress, elapsed, 1, false)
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

func (p *runningProgress) toolCaption() string {
	phase := p.label
	if phase == "" {
		phase = "进行中"
	}
	return p.activityCaption(phase)
}

// toolProgressCaptionHandoff glides the unchanged phase + elapsed clock smoothly
// to the right as "N 次工具调用" slides out on its left, keeping the clock opaque.
func (v *View) toolProgressCaptionHandoff(t *n.Theme, phase string, started *time.Time, fh *indicatorHandoff, u func() float32, progress *runningProgress, glideFn func(n.Rect) s.Transform) {
	line := n.Row().Style(s.Align(s.Baseline), s.Height(20), s.MarginStart(func() float32 {
		gap := float32(toolSummaryGap)
		if glideFn != nil || fh.Glide == nil {
			_, gap, _, _ = conversationui.IndicatorPrefixRevealCurves(0, toolSummaryGap, u())
		}
		if fh.Glide != nil && fh.Glide.OriginX > 0 {
			gap += fh.Glide.OriginX * (1 - n.EaseInOut(u()))
		}
		return gap - toolSummaryGap
	}))
	if glideFn != nil {
		line.TransformFunc(glideFn)
		n.Watch(u, func(_, _ float32) { line.Repaint() })
	}
	line.Children(func() {
		// The prefix reveal lasts slightly longer than the caption debounce.
		// Keep an unchanged label reactive while the prefix is still moving.
		from := fh.FromLabel()
		n.DynamicOn(func() bool { return from != "" && from != phase && u() < 1 }, func(crossfade bool) {
			if !crossfade {
				v.toolProgressCaptionReactive(t, phase, progress, started, 1, false)
				return
			}
			n.Row().Style(s.Align(s.Baseline), s.MarginStart(toolSummaryGap)).Children(func() {
				v.toolPhaseTransition(n.Font{Family: t.Font, Size: transcriptCaptionSize, Weight: 400}, from, phase, u, true)
				runningElapsed(started, true)
			})
		})
	})
}

func (v *View) toolProgressCaption(t *n.Theme, phase string, started *time.Time, extent float32, clipped bool) {
	v.toolProgressCaptionReactive(t, phase, nil, started, extent, clipped)
}

func (v *View) toolProgressCaptionReactive(t *n.Theme, phase string, progress *runningProgress, started *time.Time, extent float32, clipped bool) {
	v.capturePost()
	font := n.Font{Family: t.Font, Size: transcriptCaptionSize, Weight: 400}
	line := n.Row().Style(s.Align(s.Baseline), s.Height(20))
	line.Children(func() {
		readPhase := func() string {
			if progress == nil {
				return phase
			}
			_ = progress.ensureCaptionRev().Get()
			return progress.toolCaption()
		}
		var last string
		n.Row().Key("phase-slot").Style(s.Align(s.Baseline), s.MarginStart(toolSummaryGap), s.NoShrink(true)).Children(func() {
			n.DynamicOn(readPhase, func(label string) {
				from := last
				last = label
				settled := func() {
					n.Text(label).Key("phase").Style(fontStyleAttr(font), s.FixedLineHeight(20), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.NoShrink(true))
				}
				// First mount, including after a row handoff, is already visible.
				if from == "" || v.reduceMotion {
					settled()
					return
				}
				u := n.NewAnimated(0, n.Animation{Duration: progressReclaimDuration, Ease: n.Linear})
				u.Set(1)
				n.DynamicOn(func() bool { return u.Get() >= 1 }, func(done bool) {
					if done {
						settled()
						return
					}
					v.toolPhaseTransition(font, from, label, u.Get, false)
				})
			})
		})
		_, clockWidth := runningElapsed(started, true)
		if clipped && extent < 1 {
			fade := max(0, (extent-.15)/.85)
			shown := v.singleLineTextWidth(last, font) + toolSummaryGap
			line.Style(s.Width((shown+clockWidth)*extent), s.Overflow(s.Clip), s.Opacity(fade))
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

func (v *View) toolRevealBudget(list *transcriptList, heading n.Rect, clampedReveal bool) float32 {
	if list == nil || list.el == nil {
		return 0
	}
	bounds := list.el.Bounds()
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

func (v *View) toggleToolGroup(key string, index int, button n.Element, live bool, count int) {
	c := n.Current()
	if v.toolArrivals != nil {
		delete(v.toolArrivals.footerHandoffs, key)
	}
	to := float32(0)
	opening := v.Model.ToolDisclosure(key).Closed()
	if opening {
		to = 1
	}
	now := c.Now()
	baseDuration := motionAnimation(toolDisclosureDuration).Duration
	v.pendingToolReveal = nil
	var budget float32
	var fromEnd, scrolling bool
	var clampedReveal bool
	var headingY float32
	if list := v.lists[v.Model.SessionID]; list != nil && list.el != nil {
		// Only short live groups fit with both the heading and status visible.
		budget = v.toolRevealBudget(list, n.Rect{}, false)
		if live && list.FollowingEnd() && (!opening || float32(count+2)*(20+toolTimelineGap) <= budget) {
			// Live running groups keep bottom-follow active while expanding or
			// collapsing, keeping the reader pinned to live output above the composer.
			// Use FromEnd only when the transcript already overflows so short
			// conversations expand naturally downward from the stationary heading.
			fromEnd = conversationui.TranscriptScrollable(list.ScrollState())
		} else {
			headingY = button.Bounds().Y - list.el.Bounds().Y
			// Hold the clicked heading steady on the click frame (and strictly
			// on collapse). When opening, applyPendingToolReveal upgrades this
			// anchor to a clamped reveal once the child rows enter layout.
			list.el.KeepDisclosure(key, index, headingY, opening, baseDuration)
			scrolling = conversationui.TranscriptScrollable(list.ScrollState())
			clampedReveal = opening
			budget = v.toolRevealBudget(list, button.Bounds(), clampedReveal)
		}
	}
	duration := v.animateToolGroupBudget(key, to, now, baseDuration, budget, fromEnd, scrolling)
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
	// Only this pane changed. A full Sync would scan every loaded session
	// on the click frame and schedule another transcript invalidation.
	v.bump(v.transcriptRev(v.Model.SessionID))
	v.queueStateFrame()
}

func (v *View) applyPendingToolReveal(state *transcriptList, rows []transcriptRow) {
	c := n.Current()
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
	ease := toolDisclosureEase
	if motion := v.toolMotions[pending.group]; motion != nil && motion.scrolling {
		// A reversal starts partway along the curve. Map only the remaining
		// interval to the list glide so the heading keeps pace with its body.
		from, _ := motion.position(c.Now())
		start := toolScrollEase(from)
		if start < 1 {
			ease = func(t float32) float32 {
				return (toolScrollEase(from+(1-from)*t) - start) / (1 - start)
			}
		}
	}
	state.KeepRowRevealWithinContent(
		headingRow+1,
		pending.headingY,
		firstChild+1,
		revealEnd+1,
		transcriptStartInset,
		toolRevealBottomInset,
		n.Animation{Duration: remaining, Ease: ease},
	)
}

func (v *View) animateToolGroup(key string, to float32, now time.Time, duration time.Duration) {
	v.animateToolGroupBudget(key, to, now, duration, 0, false, false)
}

func (v *View) animateToolGroupBudget(key string, to float32, now time.Time, duration time.Duration, maxHeight float32, fromEnd, scrolling bool) time.Duration {
	from := 1 - to
	if motion := v.toolMotions[key]; motion != nil {
		from, _ = motion.position(now)
		// Preserve the active reveal budget when reversing mid-flight so the
		// visible height curve remains continuous without jumping.
		if motion.maxHeight > 0 {
			maxHeight = motion.maxHeight
			scrolling = motion.scrolling
		}
	}
	if v.toolMotions == nil {
		v.toolMotions = map[string]*toolDisclosureMotion{}
	}
	duration = time.Duration(float32(duration) * max(to-from, from-to))
	v.toolMotions[key] = &toolDisclosureMotion{from: from, to: to, start: now, duration: duration, maxHeight: maxHeight, fromEnd: fromEnd, scrolling: scrolling}
	return duration
}

var rightChevron = svg("M8 5l5 5-5 5")

// A tool receipt describes closed calls, never a guessed turn completion.
func toolGroupResult(items []domain.Item) string {
	result := "completed"
	for i := range items {
		item := &items[i]
		if item.Kind != "tool" {
			continue
		}
		if !item.Final {
			return ""
		}
		if item.Status != "completed" || item.ExitCode != nil && *item.ExitCode != 0 {
			result = "ended"
		}
	}
	return result
}

func (v *View) toolTimelineItem(t *n.Theme, row transcriptRow, inset float32) {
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
		bodySlot := n.Column().Key("reasoning-body").Style(s.Width(s.Fill))
		if morphP > 0 && !closingBody {
			const indentDelta = (toolTimelineInset + toolGlyphSlot + toolTimelineGap) - (transcriptGlyphSlot + 6)
			bodySlot.Style(s.X(-indentDelta * morphP))
		}
		bodyFontSize := font.Size
		if closingBody {
			// Match standalone reasoning's 12px body size while folding out so
			// line wrapping never reflows on the merge frame before vanishing.
			bodyFontSize = 12
		}
		bodySlot.Children(func() {
			v.reasoningMarkdown(row.item.ID, row.item, body, bodyFontSize, 20, !row.item.Final, entry.fresh)
		})
	} else if domain.ContextCompaction(row.item) {
		live := !row.item.Final && row.item.WorkID == "" && v.currentCompaction() == row.item.ID
		label = v.compactionItemLabel(row.item, live)
		n.Text(label).Key("compaction").Style(
			s.Font(font.Family),
			s.FontSize(font.Size),
			s.FontWeight(s.Weight(font.Weight)),
			s.FixedLineHeight(20),
			s.TextColor(s.Palette.TextMuted),
			s.SingleLine(true),
		).Selectable().ContentTransition(n.ContentTransition{Animation: motionAnimation(180 * time.Millisecond)})
	} else {
		v.itemWithTitle(t, row.item, &info)
	}
	// The rail starts below the 20 DIP glyph slot, so the icon paints flat
	// without an opaque mask or offscreen compositing layer during disclosure.
	glyph := toolGlyph(icon, label, font, s.Palette.TextMuted).Style(s.Position(s.Absolute), s.Left(inset), s.Top(0))
	if morphP > 0 {
		// Fade the timeline glyph in once the sliding text clears the icon slot.
		glyph.Style(s.Opacity(max(0, (.55-morphP)/.55)))
	}
}
