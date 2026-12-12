package ui

import (
	"math"
	"slices"
	"time"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/conversationui"
	"shioji/internal/domain"
)

const historyShatterDuration = conversationui.HistoryShatterDuration
const historyCollapseDuration = conversationui.HistoryCollapseDuration
const historyForkFadeDuration = conversationui.HistoryForkFadeDuration

type historyRestartMotion struct {
	in              domain.HistoryChange
	started         time.Time
	runningShown    time.Time
	visualPhase     time.Time
	collapseStarted time.Time
	handoffStarted  time.Time
	epoch           string
	turns           map[string]bool
	phase           historyExitPhase
	targetSession   string
	targetThread    string
	anchorKey       string
	anchorY         *float32
	anchor          historyAnchorPhase
	item            domain.Item
	source          domain.SessionDetail
	tickCancel      func()
}

func (m *historyRestartMotion) clearTick() {
	if m != nil && m.tickCancel != nil {
		m.tickCancel()
		m.tickCancel = nil
	}
}

type historyExitPhase uint8

const (
	historyExiting historyExitPhase = iota
	// Keep the running footer in one laid-out frame before reclaiming space.
	historyShowingRunning
	historyCollapsing
	historyDispatched
	// The RPC succeeded; keep its preview until the watch supplies the input.
	historyConfirmed
)

// The target may hydrate before the source row has been pinned. Retain both
// orderings instead of assuming that navigation always supplies source first.
type historyAnchorPhase uint8

const (
	historyAnchorUnbound historyAnchorPhase = iota
	historyAnchorSource
	historyAnchorSourceBounded
	historyAnchorTarget
	historyAnchorBoth
)

func (m *historyRestartMotion) sourcePinned() bool {
	return m.anchor == historyAnchorSource || m.anchor == historyAnchorSourceBounded || m.anchor == historyAnchorBoth
}
func (m *historyRestartMotion) targetAnchored() bool {
	return m.anchor == historyAnchorTarget || m.anchor == historyAnchorBoth
}
func (m *historyRestartMotion) pinSource() {
	if m.targetAnchored() {
		m.anchor = historyAnchorBoth
	} else {
		m.anchor = historyAnchorSource
	}
}
func (m *historyRestartMotion) handOff() {
	if m.sourcePinned() {
		m.anchor = historyAnchorBoth
	} else {
		m.anchor = historyAnchorTarget
	}
}

func newHistoryRestartMotion(in domain.HistoryChange, d domain.SessionDetail, now time.Time, epoch string) *historyRestartMotion {
	m := &historyRestartMotion{in: in, started: now, epoch: epoch, turns: map[string]bool{}}
	if !in.Restart {
		m.source = d
		m.source.Items = slices.Clone(d.Items)
		m.source.Turns = slices.Clone(d.Turns)
		m.source.Requests = slices.Clone(d.Requests)
	}
	target := in.TurnID
	for _, item := range d.Items {
		if item.ID == in.ItemID {
			target = item.TurnID
			m.item = item
			break
		}
	}
	if target == "" && !in.Restart {
		var latest int64 = -1
		for _, turn := range d.Turns {
			if turn.Status == "completed" && turn.Order > latest {
				target, latest = turn.ID, turn.Order
			}
		}
	}
	var order int64
	for _, turn := range d.Turns {
		if turn.ID == target {
			order = turn.Order
			break
		}
	}
	for _, turn := range d.Turns {
		// Presence records the original turns; the value marks the exiting suffix.
		m.turns[turn.ID] = in.Restart && turn.Order >= order || !in.Restart && turn.Order > order
	}
	if in.Restart {
		m.targetSession = in.SessionID
		m.anchorKey = in.ItemID
	} else {
		m.anchorKey = "turn-footer:" + target
	}
	return m
}

func (v *View) beginHistoryMotion(in domain.HistoryChange) {
	now := v.frameTime
	if c := n.TryCurrent(); c != nil {
		now = c.Now()
	} else if c := v.uiContext(); c != nil {
		now = c.Now()
	}
	motion := newHistoryRestartMotion(in, v.Model.Details[in.SessionID], now, v.Model.ConnectionEpoch)
	if r, ok := v.historyRowBounds[motion.anchorKey]; ok && r.H > 0 {
		y := r.Y
		motion.anchorY = &y
	}
	v.historyExit = motion
	if v.reduceMotion {
		v.dispatchHistoryRestart()
	} else {
		v.syncHistoryExit()
	}
	v.bump(v.transcriptRev(in.SessionID), v.signals().overlayRev)
	v.Sync()
}

// The reset and its replacement submission are separate ordered events. Keep
// only the local revised bubble between them, never resurrect old replies.
func (v *View) historyBridgeRows(rows []transcriptRow) []transcriptRow {
	m := v.historyExit
	if m == nil || !m.in.Restart || m.phase < historyDispatched || v.Model.SessionID != m.in.SessionID {
		return rows
	}
	for _, row := range rows {
		if row.key == m.in.ItemID || row.key == "input:"+m.in.OperationID {
			return rows
		}
	}
	return append(rows, transcriptRow{key: m.in.ItemID, item: m.item, end: -1, opacity: 1})
}

// The local exit precedes worker acceptance and turn creation. Show the same
// running footer through that gap without manufacturing an authoritative turn.
func (v *View) historyRunningRows(rows []transcriptRow, turns map[string]domain.Turn) []transcriptRow {
	m := v.historyExit
	if m == nil || !m.in.Restart || v.Model.SessionID != m.in.SessionID || m.phase == historyExiting {
		return rows
	}
	key := "history-running:" + m.in.OperationID
	for _, row := range rows {
		if row.footer != "" && row.replyBefore == nil {
			if _, original := m.turns[row.footer]; !original {
				v.retainHistoryRunningFooter(m, turns[row.footer])
				return rows
			}
		}
	}
	for i, row := range rows {
		if row.key == m.in.ItemID || row.key == "input:"+m.in.OperationID {
			pending := transcriptRow{key: key, restarting: true, end: -1}
			return slices.Insert(rows, i+1, pending)
		}
	}
	return rows
}

// syncHistoryExit runs before transcript projection. Transfer identity there
// too, before it retires the local motion and ordinary arrival tracking resumes.
func (v *View) retainHistoryRunningFooter(m *historyRestartMotion, turn domain.Turn) {
	c := n.TryCurrent()
	if c == nil {
		c = v.uiContext()
	}
	if c == nil {
		return
	}
	arrivals := v.toolArrivals
	if arrivals == nil || arrivals.session != m.in.SessionID {
		return
	}
	if arrivals.footerKeys == nil {
		arrivals.footerKeys = map[string]string{}
	}
	key := "history-running:" + m.in.OperationID
	takingOver := arrivals.footerKeys[turn.ID] != key
	arrivals.footerKeys[turn.ID] = key
	arrivals.seen["turn-footer:"+turn.ID] = true
	delete(arrivals.motions, "turn-footer:"+turn.ID)
	if !takingOver || !turn.Status.Active() || m.visualPhase.IsZero() {
		return
	}
	// The worker owns elapsed time. Transfer the phase of the dot already
	// on screen to the new turn so later indicator hosts inherit it too.
	v.indicatorState.SyncTurn(v.Model.SessionID, v.Model.ConnectionEpoch, turn.ID, &m.visualPhase, c.Now())
	v.indicatorState.VisualPhase = m.visualPhase
	progress := v.progressFor(turn)
	origin := v.historyRowBounds[key]
	if !v.reduceMotion && origin.Y > 0 && slices.ContainsFunc(v.Model.Details[m.in.SessionID].Items, func(item domain.Item) bool {
		return item.TurnID == turn.ID && item.Kind == "assistant" && !domain.HistorySpacer(item)
	}) {
		progress.handoff = &progressHandoff{
			Turn: turn.ID, FadeAt: c.Now(), OriginY: origin.Y, OriginScrollY: v.historyScrollY,
			Label: "进行中", FromKind: conversationui.IndicatorOwnerTurnFooter,
		}
	}
}

func (v *View) anchorHistoryRows(state *transcriptList, rows []transcriptRow) {
	c := n.Current()
	m := v.historyExit
	if m == nil {
		return
	}
	sid := v.Model.SessionID
	target := m.anchorKey
	if m.in.Restart {
		target = "input:" + m.in.OperationID
	}
	for i, row := range rows {
		if sid == m.targetSession && row.key == target {
			if !m.targetAnchored() && m.anchorY != nil {
				if m.in.Restart {
					// This only replaces the local row's identity. Its position is
					// already settled; replaying a send glide from estimated prefix
					// heights makes it move away and back during confirmation.
					// Keep the sending anchor's eventual end-following behavior.
					rowIdx := i + 1
					anchorY := *m.anchorY
					state.AnchorRow(rowIdx, anchorY)
					// anchorHistoryRows runs before n.List refreshes its items slice,
					// so AnchorRow captures the outgoing row key ("user") instead of
					// "input:<op>". Re-apply on the next frame once the new items are
					// laid out if the anchor was dropped or drifted.
					targetKey := target
					if n.TryCurrent() != nil {
						var waited bool
						n.OnFrame(func(_ n.Frame) bool {
							if v.Model.SessionID != sid || state.el == nil {
								return false
							}
							rb, ok := v.historyRowBounds[targetKey]
							if !ok && !waited {
								waited = true
								return true
							}
							if !state.FollowingEnd() || (ok && rb.H > 0 && math.Abs(float64(rb.Y-anchorY)) > .5) {
								state.AnchorRow(rowIdx, anchorY)
							}
							return false
						})
					}
				} else {
					glide := n.Animation{Duration: 320 * time.Millisecond, Ease: composerDescentEase}
					if c.Preferences().ReduceMotion {
						glide = n.Animation{}
					}
					state.ScrollToEndFromRow(i+1, *m.anchorY, glide)
				}
			}
			m.handOff()
			return
		}
		if sid == m.in.SessionID && row.key == m.anchorKey {
			if !m.sourcePinned() {
				if m.anchorY != nil {
					if !m.in.Restart || v.reduceMotion {
						state.KeepRowWithinContent(i+1, *m.anchorY)
					} else {
						state.KeepRow(i+1, *m.anchorY)
					}
				}
				m.pinSource()
			} else if !m.targetAnchored() {
				// Keep the handoff aligned with the row's latest on-screen Y
				// after end clamping or user scrolling while the RPC is in flight.
				if bounds, ok := v.historyRowBounds[row.key]; ok && bounds.H > 0 {
					y := bounds.Y
					m.anchorY = &y
				}
			}
			if m.in.Restart && m.phase >= historyCollapsing && m.anchor == historyAnchorSource {
				if m.anchorY != nil {
					state.KeepRowWithinContent(i+1, *m.anchorY)
				}
				m.anchor = historyAnchorSourceBounded
			}
		}
	}
}

func forkRoundMarker(item domain.Item) bool {
	return item.Kind == "user" ||
		item.Kind == "activity" && (item.Presentation == domain.WorkContinuationPresentation || item.Presentation == domain.GoalContinuationPresentation)
}

func (v *View) seedHistoryFork(op domain.HistoryOperation) {
	m := v.persistenceModel()
	if known := m.Details[op.Session.ID]; len(known.Items) > 0 || len(known.Requests) > 0 || known.Plan != nil {
		return
	}
	source := m.Details[op.Source.ID]
	if motion := v.historyExit; motion != nil && motion.in.OperationID == op.ID {
		source = motion.source
	}
	if source.Session.ID != op.Source.ID || source.Session.ThreadID != op.Source.ThreadID || source.Session.Revision != op.Source.Revision {
		return
	}
	if !source.HasLoadedHistory() || source.HasMore || source.History != nil && source.History.Invalidated {
		return
	}
	detail := domain.SessionDetail{Session: op.Session, Queue: domain.QueueState{SessionID: op.Session.ID}, HasMore: source.HasMore}
	if source.CompactedThrough <= op.KeepOrder {
		detail.CompactedThrough = source.CompactedThrough
	}
	for _, current := range m.Snapshot.Sessions {
		if current.ID == op.Session.ID && current.Revision > op.Session.Revision {
			if current.ThreadID != op.Session.ThreadID {
				return
			}
			detail.Session = current
		}
	}
	kept := map[string]bool{}
	for _, turn := range source.Turns {
		if turn.Order <= op.KeepOrder {
			kept[turn.ID] = true
			detail.Turns = append(detail.Turns, turn)
		}
	}
	if op.TurnID != "" && !kept[op.TurnID] {
		return
	}
	hasTargetMarker := op.TurnID == ""
	for _, item := range source.Items {
		if kept[item.TurnID] {
			detail.Items = append(detail.Items, item)
			if item.TurnID == op.TurnID && forkRoundMarker(item) {
				hasTargetMarker = true
			}
		}
	}
	if len(detail.Items) == 0 {
		return
	}
	// A paged source window that omits earlier items can still seed the branch
	// seamlessly when it starts at a complete round boundary and includes the
	// forked turn's own start; a single truncated tail item waits for history.
	if source.History != nil && source.History.Older {
		if !forkRoundMarker(detail.Items[0]) || !hasTargetMarker {
			return
		}
	}
	// A worker-confirmed fork can display its verified prefix immediately.
	detail.HistoryLoaded = true
	if source.History != nil {
		first, last := detail.Items[0].Order, detail.Items[len(detail.Items)-1].Order
		h := &domain.HistoryWindow{First: first, Last: last, Older: source.History.Older, Newer: false}
		for _, g := range source.History.Groups {
			if g.First >= first && g.Last <= last {
				h.Groups = append(h.Groups, g)
			}
		}
		detail.History = h
	}
	for _, request := range source.Requests {
		if kept[request.TurnID] && !request.State.AwaitingResolution() {
			request.SessionID = op.Session.ID
			detail.Requests = append(detail.Requests, request)
		}
	}
	m.Details[op.Session.ID] = detail
}

func (v *View) syncHistoryExit() {
	c := n.TryCurrent()
	if c == nil {
		c = v.uiContext()
	}
	motion := v.historyExit
	if motion == nil || c == nil {
		return
	}
	if motion.phase >= historyDispatched {
		_, uncertain := v.persistenceModel().HistoryActions[motion.in.SessionID]
		if !uncertain && !v.Model.Connected && !v.historyBusy[motion.in.SessionID] && motion.phase < historyConfirmed {
			v.historyExit = nil
			return
		}
		if !motion.in.Restart && motion.targetThread != "" {
			current := v.persistenceModel().Details[motion.targetSession].Session.ThreadID
			if current != "" && current != motion.targetThread {
				v.historyExit = nil
				return
			}
		}
		detail := v.Model.Details[motion.in.SessionID]
		if motion.in.Restart {
			for _, op := range v.persistenceModel().Snapshot.Operations {
				if op.ID == motion.in.OperationID && (op.State == "indeterminate" || op.State == "rejected" || op.State == "abandoned") {
					v.historyExit = nil
					return
				}
			}
			for _, item := range detail.Items {
				if item.ID == "input:"+motion.in.OperationID && (item.Status == "unknown" || item.Status == "failed" || detail.Session.Status == "unknown" || detail.Session.Status == "failed" || detail.Session.Status == "abandoned") {
					v.historyExit = nil
					return
				}
			}
		}
		finished := !v.historyBusy[motion.in.SessionID]
		if motion.in.Restart {
			finished = v.persistenceModel().HistoryEdits[motion.in.SessionID].OperationID == ""
		} else if finished && motion.handoffStarted.IsZero() {
			motion.handoffStarted = c.Now()
		}
		if finished && motion.in.Restart && v.Model.SessionID == motion.in.SessionID {
			// Submission retires the edit before the harness supplies a turn.
			// The first real footer can belong to an assistant item before the
			// accepted user item receives its turn ID from the Submit receipt.
			finished = false
			for _, turn := range detail.Turns {
				if _, original := motion.turns[turn.ID]; original {
					continue
				}
				for _, item := range detail.Items {
					if item.TurnID == turn.ID && !domain.HistorySpacer(item) {
						v.retainHistoryRunningFooter(motion, turn)
						finished = true
						break
					}
				}
				if finished {
					break
				}
			}
		}
		if finished && (motion.targetAnchored() || !motion.in.Restart && c.Now().Sub(motion.handoffStarted) >= 5*time.Second || v.Model.SessionID != motion.in.SessionID && v.Model.SessionID != motion.targetSession) {
			v.historyExit = nil
		}
		return
	}
	if v.reduceMotion {
		v.dispatchHistoryRestart()
		return
	}
	sid := motion.in.SessionID
	scheduleTick := func(d time.Duration) {
		if motion.tickCancel != nil {
			return
		}
		if d < time.Millisecond {
			d = 16 * time.Millisecond
		}
		motion.tickCancel = c.After(d, func() {
			motion.tickCancel = nil
			v.syncHistoryExit()
			v.bump(v.transcriptRev(sid))
			v.Sync()
		})
	}
	if !motion.in.Restart {
		if rem := historyForkFadeDuration - c.Now().Sub(motion.started); rem <= 0 {
			motion.clearTick()
			v.dispatchHistoryRestart()
		} else {
			scheduleTick(rem)
		}
		return
	}
	switch motion.phase {
	case historyExiting:
		if c.Now().Sub(motion.started) >= historyShatterDuration {
			motion.phase, motion.runningShown = historyShowingRunning, c.Now()
		}
	case historyShowingRunning:
		if c.Now().After(motion.runningShown) {
			motion.phase, motion.collapseStarted = historyCollapsing, c.Now()
		}
	case historyCollapsing:
		if c.Now().Sub(motion.collapseStarted) >= historyCollapseDuration {
			motion.clearTick()
			v.dispatchHistoryRestart()
		}
	}
	if motion.phase < historyDispatched {
		scheduleTick(16 * time.Millisecond)
	}
}

func (v *View) dispatchHistoryRestart() {
	motion := v.historyExit
	if motion == nil || motion.phase >= historyDispatched {
		return
	}
	in, m := motion.in, v.persistenceModel()
	source := m.Details[in.SessionID].Session
	edit := m.HistoryEdits[in.SessionID]
	epoch := m.ConnectionEpoch
	if state := m.DeviceStates[m.WorkspaceConnection(source.WorkspaceID)]; state != nil {
		epoch = state.ConnectionEpoch
	}
	// No intent has been sent or persisted during the local exit. An external
	// change or lost connection restores the untouched history and edit draft.
	if epoch != motion.epoch || !v.historyReady(source) || source.Revision != in.Revision || in.Restart && edit.ItemID != in.ItemID {
		m.Error = "会话状态已变化，请确认后重新提交修改"
		v.historyExit = nil
		return
	}
	motion.phase = historyDispatched
	if in.Restart {
		edit.OperationID, edit.SubmittedText, edit.SubmittedReferences = in.OperationID, in.Text, in.References
		m.HistoryEdits[in.SessionID] = edit
	}
	v.historyCommand(in, false)
}

func (v *View) historySuffixRow(row transcriptRow) bool {
	m := v.historyExit
	if m == nil || m.in.SessionID != v.Model.SessionID || m.in.Restart && row.item.ID == m.in.ItemID {
		return false
	}
	if row.footer != "" {
		return m.turns[row.footer]
	}
	return m.turns[row.item.TurnID]
}

func (v *View) historySuffixPose(content n.Element, row transcriptRow) {
	c := n.Current()
	if !v.historySuffixRow(row) {
		return
	}
	motion := v.historyExit
	content.IgnoreInput(true)
	elapsed := c.Now().Sub(motion.started)
	if !motion.in.Restart {
		alpha := n.NewSignal(1 - n.EaseOut(max(0, min(float32(elapsed)/float32(historyForkFadeDuration), 1))))
		content.Style(n.LiveOpacity(alpha.Get))
		if elapsed < historyForkFadeDuration {
			n.OnFrame(func(f n.Frame) bool {
				p := min(float32(f.Now.Sub(motion.started))/float32(historyForkFadeDuration), 1)
				alpha.Set(1 - n.EaseOut(max(p, 0)))
				return p < 1
			})
		}
		return
	}
	if v.reduceMotion || elapsed >= historyShatterDuration {
		content.Style(n.LiveOpacity(float32(0)))
		return
	}
	progress := float32(elapsed) / float32(historyShatterDuration)
	if bounds, ok := v.historyRowBounds[row.key]; ok && bounds.W > 0 && bounds.H > 0 && !conversationui.HistoryShatterFits(bounds.W, bounds.H, 2) {
		alpha := n.NewSignal(1 - n.EaseOut(max(0, min(1, progress))))
		content.Style(n.LiveOpacity(alpha.Get))
		n.OnFrame(func(f n.Frame) bool {
			p := float32(f.Now.Sub(motion.started)) / float32(historyShatterDuration)
			alpha.Set(1 - n.EaseOut(max(0, min(1, p))))
			return p < 1
		})
	} else {
		seed := uint32(2166136261)
		for _, b := range row.key {
			seed = (seed ^ uint32(b)) * 16777619
		}
		content.Effect(historyShatter{progress: progress, seed: seed})
		n.OnFrame(func(f n.Frame) bool {
			p := float32(f.Now.Sub(motion.started)) / float32(historyShatterDuration)
			if p >= 1 {
				content.Effect(historyShatter{progress: 1, seed: seed})
				return false
			}
			content.Effect(historyShatter{progress: p, seed: seed})
			return true
		})
	}
}

func (v *View) historySuffixReveals(state *transcriptList, rows []transcriptRow) {
	c := n.Current()
	if v.historyExit == nil || !v.historyExit.in.Restart || v.historyExit.in.SessionID != v.Model.SessionID {
		return
	}
	if v.historyExit.phase < historyCollapsing && !v.reduceMotion {
		return
	}
	p := float32(c.Now().Sub(v.historyExit.collapseStarted)) / float32(historyCollapseDuration)
	if v.reduceMotion {
		p = 1
	}
	if p <= 0 {
		return
	}
	var reveals []n.ListReveal
	if state != nil && state.reveals != nil {
		reveals = append(reveals, state.reveals.Peek()...)
	}
	for i, row := range rows {
		if !v.historySuffixRow(row) {
			continue
		}
		if len(reveals) > 0 && reveals[len(reveals)-1].End == i+1 {
			reveals[len(reveals)-1].End = i + 2
		} else {
			reveals = append(reveals, n.ListReveal{First: i + 1, End: i + 2, Progress: 1 - composerDescentEase(min(p, 1))})
		}
	}
	if state != nil {
		state.SetReveals(reveals)
	}
}

// Retain the desktop effect's concrete adapter for its raster regression.
type historyShatter struct {
	progress float32
	seed     uint32
}

func (historyShatter) EffectMargin() n.Point { return (conversationui.Shatter{}).EffectMargin() }
func (fx historyShatter) PaintEffect(p *n.Painter, box n.Rect, content *n.Bitmap, inset n.Point) {
	(conversationui.Shatter{Progress: fx.progress, Seed: fx.seed}).PaintEffect(p, box, content, inset)
}
