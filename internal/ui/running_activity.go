package ui

import (
	"fmt"
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/conversationui"
	"shioji/internal/domain"
)

// This is a projection of the current normalized turn, not another execution
// lifecycle. No phase is inferred from a tool name, source ID or elapsed time.
type runningActivity struct {
	label           string
	sending         string
	item            string
	tool            bool
	hiddenReasoning bool
	waiting         bool
	compaction      string
	reasoning       string
	started         *time.Time
}

func (v *View) runningActivity(turn domain.Turn) runningActivity {
	a := runningActivity{label: "进行中", sending: v.activeSendLabel(turn), started: v.runningElapsedStart(turn)}
	if turn.Status == domain.ExecutionStarting {
		a.label = "正在准备"
	}
	d := v.Model.Details[v.Model.SessionID]
	for _, r := range d.Requests {
		if r.WorkID != "" || r.TurnID != "" && r.TurnID != turn.ID || !r.State.AwaitingResolution() {
			continue
		}
		// Existing request sources and the dock already describe what is
		// pending; a second waiting line would repeat the same information.
		a.waiting = true
		return a
	}
	items := withOrderedGoalContinuationItems(d.Items)
	if i := app.LatestTurnActivityIndex(items, turn.ID, false); i >= 0 {
		item := items[i]
		a.item = item.ID
		switch item.Kind {
		case "assistant":
			if !item.Final {
				a.label = "正在回复"
			}
			return a
		case "tool":
			if !item.Final {
				a.tool = true
				if item.Presentation == "command" || item.Presentation == "" {
					a.label = "正在执行命令"
				} else {
					a.label = "正在执行工具"
				}
			}
			return a
		case "activity", "reasoning":
			if item.Presentation == "compaction" {
				if !item.Final {
					a.label = "正在压缩上下文"
					a.compaction = item.ID
				}
				return a
			}
			if domain.ReasoningSummary(item) {
				a.hiddenReasoning = domain.HistorySpacer(item)
				if !item.Final {
					a.label = "正在思考"
					a.reasoning = item.ID
				}
				return a
			}
		}
	}
	return a
}

func (v *View) activeSendLabel(turn domain.Turn) string {
	if arrivals := v.toolArrivals; arrivals != nil && arrivals.heldSteerTurn != "" && arrivals.heldSteerTurn == turn.ID {
		return ""
	}
	if h := v.steerFooterTransition(); h != nil && h.turn == turn.ID {
		// A direct queue send carries its pending caption with the bubble.
		// A delayed handoff still belongs to the preceding reply.
		if h.direct && turn.Status.Active() && v.Model.Connected {
			if _, preview := v.latestQueuedSendPreview(turn.ID); preview != nil && "input:"+preview.in.OperationID == h.input {
				return preview.pendingLabel()
			}
		}
		return ""
	}
	if label := v.steerProgressLabel(turn); label != "" {
		return label
	}
	if turn.ID != "" && turn.Status.Active() && v.Model.Connected {
		if _, preview := v.latestQueuedSendPreview(turn.ID); preview != nil {
			return preview.pendingLabel()
		}
	}
	return ""
}

// A same-turn insertion starts a new visible elapsed interval. Worker-owned
// timestamps keep it stable across clients and history reloads; the original
// turn start and totals remain intact.
func (v *View) runningElapsedStart(turn domain.Turn) *time.Time {
	return conversationui.RunningElapsedStart(turn, v.Model.Details[v.Model.SessionID].Items)
}

func (v *View) activeConversationTurn() (domain.Turn, bool) {
	turns := v.Model.Details[v.Model.SessionID].Turns
	for i := len(turns) - 1; i >= 0; i-- {
		if turns[i].Status.Active() && !v.stoppingTurn(turns[i].ID) {
			return turns[i], true
		}
	}
	return domain.Turn{}, false
}

// This visual clock preserves progress animation phase across insertions.
// Elapsed labels independently use the latest accepted input's timestamp.
type runningProgress struct {
	elapsed              *time.Time
	session, epoch, turn string
	label                string
	tailItem             string
	lastSyncedLabel      string
	started              time.Time
	handoff              *progressHandoff
	handoffCollapse      *toolDisclosureMotion
	captionFilter        conversationui.ActivityCaptionFilter
	captionRev           *n.Signal[uint64]
	ctx                  *n.Context
	captionWake          func()
	captionCancel        func()
	handoffCancel        func()
}

func (p *runningProgress) ensureCaptionRev() *n.Signal[uint64] {
	if p.captionRev == nil {
		p.captionRev = n.NewSignal(uint64(0))
	}
	return p.captionRev
}

const (
	progressFadeDuration    = 140 * time.Millisecond
	progressReclaimDuration = conversationui.IndicatorReclaimDuration
	activityCaptionDelay    = conversationui.IndicatorCaptionDelay
	activityCaptionRest     = conversationui.IndicatorCaptionRest
)

// Filter short phases via the shared cross-platform ActivityCaptionFilter.
func (p *runningProgress) activityCaption(label string) string {
	return p.activityCaptionWithWake(label, p.captionWake)
}

func (p *runningProgress) activityCaptionWithWake(label string, wake func()) string {
	c := n.TryCurrent()
	if c != nil {
		p.ctx = c
	} else {
		c = p.ctx
	}
	rev := p.ensureCaptionRev()
	if p.captionFilter.Current == "" {
		p.captionFilter.Current = "进行中"
	}
	now := time.Now()
	reduce := false
	if c != nil {
		now = c.Now()
		reduce = n.Untrack(c.Preferences).ReduceMotion
	}
	shown, wait := p.captionFilter.Update(now, "", label, reduce)
	if p.captionCancel != nil {
		p.captionCancel()
		p.captionCancel = nil
	}
	if wait > 0 && c != nil {
		p.captionCancel = c.After(wait, func() {
			p.captionCancel = nil
			rev.Set(rev.Peek() + 1)
			if wake != nil {
				wake()
			}
		})
	}
	return shown
}

// progressHandoff aliases the unified cross-platform ToolToProseHandoff.
type progressHandoff = conversationui.ToolToProseHandoff

func (v *View) progressFor(turn domain.Turn) *runningProgress {
	c := n.Current()
	v.indicatorState.SyncTurn(v.Model.SessionID, v.Model.ConnectionEpoch, turn.ID, turn.StartedAt, c.Now())
	p := v.runningProgress
	if p == nil || p.session != v.Model.SessionID || p.epoch != v.Model.ConnectionEpoch || p.turn != turn.ID {
		sid := v.Model.SessionID
		p = &runningProgress{
			session:     sid,
			epoch:       v.Model.ConnectionEpoch,
			turn:        turn.ID,
			started:     v.indicatorState.VisualPhase,
			captionRev:  n.NewSignal(uint64(0)),
			captionWake: func() { v.bump(v.transcriptRev(sid)) },
		}
		v.runningProgress = p
	} else {
		p.started = v.indicatorState.VisualPhase
		if p.captionWake == nil {
			sid := v.Model.SessionID
			p.captionWake = func() { v.bump(v.transcriptRev(sid)) }
		}
	}
	return p
}

func (v *View) compactionInToolSpan(detail domain.SessionDetail, compactionID string) bool {
	if compactionID == "" {
		return false
	}
	ordered := withOrderedGoalContinuationItems(detail.Items)
	spans := app.ToolSpans(ordered, detail.History, domain.HistorySpacer)
	for start, span := range spans {
		for i := start; i < span.End; i++ {
			if ordered[i].ID == compactionID {
				return true
			}
		}
	}
	return false
}

// The live bottom tool group owns progress in both disclosure states. On first
// prose, use the actual disclosure deadline (no delay for an already folded
// group), then continue crossfade and slot reclamation on the same timeline.
func (v *View) syncRunningGroup(rows []transcriptRow, detail domain.SessionDetail) {
	c := n.Current()
	previousGroup, previousTurn := v.runningGroup, v.activityTurn
	v.runningGroup, v.runningReasoning, v.activityTurn = "", "", ""
	if !v.Model.Connected || len(rows) == 0 {
		v.runningProgress = nil
		return
	}
	var turn domain.Turn
	for i := len(detail.Turns) - 1; i >= 0; i-- {
		if detail.Turns[i].Status.Active() {
			turn = detail.Turns[i]
			break
		}
	}
	activity := v.runningActivity(turn)
	if turn.ID == "" || v.stoppingTurn(turn.ID) || activity.sending == "" && activity.waiting {
		v.runningProgress = nil
		if turn.ID == "" || v.stoppingTurn(turn.ID) {
			v.indicatorState.PrevOwner = conversationui.IndicatorOwner{}
		}
		return
	}
	// Keep the turn's single authoritative visual phase alive across compaction,
	// waiting, and host handoffs.
	v.indicatorState.SyncTurn(v.Model.SessionID, v.Model.ConnectionEpoch, turn.ID, turn.StartedAt, c.Now())
	prevOwner := v.indicatorState.PrevOwner
	if list := v.lists[v.Model.SessionID]; list != nil && list.process.Live == turn.ID {
		// The retiring tool rows must yield their dot before the first frame
		// painted by the process header.
		progress := v.progressFor(turn)
		progress.handoff = nil
		progress.label = activity.label
		v.indicatorState.PrevOwner = conversationui.IndicatorOwner{}
		return
	}
	if activity.sending != "" {
		v.progressFor(turn)
		v.indicatorState.PrevOwner = conversationui.IndicatorOwner{Kind: conversationui.IndicatorOwnerTurnFooter, Key: "turn-footer:" + turn.ID}
		return
	}
	if h := v.steerFooterTransition(); h != nil && !h.direct && h.turn == turn.ID {
		v.progressFor(turn)
		v.indicatorState.PrevOwner = conversationui.IndicatorOwner{Kind: conversationui.IndicatorOwnerTurnFooter, Key: "turn-footer:" + turn.ID}
		return
	}
	row := rows[len(rows)-1]
	group := ""
	if tail := tailToolGroup(rows, turn.ID); tail != "" && activity.item != "" {
		// Earlier reports may have been folded into continuation rows. Look
		// up the activity by ID in the projected span, including hidden items.
		for i := row.end; i >= 0; i-- {
			id := detail.Items[i].ID
			if id == activity.item {
				group = tail
				break
			}
			if id == row.item.ID {
				break
			}
		}
	}
	if group == "" && activity.compaction != "" && !v.compactionInToolSpan(detail, activity.compaction) {
		v.runningProgress = nil
		compKey := activity.compaction
		if mapped := v.contextRowKeys[v.Model.WorkKey(v.Model.SessionID, compKey)]; mapped != "" {
			compKey = mapped
		}
		v.indicatorState.PrevOwner = conversationui.IndicatorOwner{Kind: conversationui.IndicatorOwnerCompaction, Key: compKey}
		return
	}
	oldProgress := v.runningProgress
	p := v.progressFor(turn)
	if p != oldProgress {
		previousGroup, previousTurn = "", ""
	}
	reasoning := ""
	if group == "" && activity.reasoning != "" && row.toolParent == "" && row.group == "" && row.item.ID == activity.reasoning && row.item.TurnID == turn.ID {
		reasoning = row.item.ID
	}
	// The first visible prose replaces an invisible stream placeholder.
	// Keep the old footer as the origin only for that insertion, never for
	// later text deltas or a newly mounted history.
	if row.opacity >= 1 && p == oldProgress && p.handoff == nil && conversationui.FirstVisibleReply(prevOwner, p.tailItem, row.item, turn.ID) &&
		!v.reduceMotion && v.steerFooterTransition() == nil {
		if origin := v.historyRowBounds[prevOwner.Key]; origin.Y > 0 {
			p.handoff = &progressHandoff{
				Turn: turn.ID, FadeAt: c.Now(), OriginY: origin.Y, OriginScrollY: v.historyScrollY,
				Label: p.shownToolCaption(), FromKind: prevOwner.Kind,
			}
			p.handoffCollapse = nil
		}
	}
	p.tailItem = row.item.ID
	if group != previousGroup || row.item.Kind == "assistant" && row.item.ID == activity.item {
		// Visible prose and changes of progress owner use their own handoff.
		p.captionFilter.ClearHold()
	}
	if group != "" {
		p.handoff = nil
		p.label = activity.label
		if prevOwner.Kind == conversationui.IndicatorOwnerCompaction {
			// The handoff itself fades the outgoing compaction caption.
			p.captionFilter.Current = activity.label
		}
		p.elapsed = activity.started
		// Keep the thinking caption between calls until another activity
		// takes over the unbroken tool group.
		if activity.hiddenReasoning {
			p.label = "正在思考"
		}
		if p.label != p.lastSyncedLabel {
			p.lastSyncedLabel = p.label
			rev := p.ensureCaptionRev()
			rev.Set(rev.Peek() + 1)
		}
		v.runningGroup, v.activityTurn = group, turn.ID
		ownerKind := conversationui.IndicatorOwnerExpandedTool
		if v.Model.ToolDisclosure(group).Closed() && v.toolMotions[group] == nil {
			ownerKind = conversationui.IndicatorOwnerFoldedTool
		}
		v.indicatorState.PrevOwner = conversationui.IndicatorOwner{Kind: ownerKind, Key: group}
		return
	}
	if reasoning != "" {
		p.handoff = nil
		v.runningReasoning, v.activityTurn = reasoning, turn.ID
		if activity.hiddenReasoning {
			v.indicatorState.PrevOwner = conversationui.IndicatorOwner{Kind: conversationui.IndicatorOwnerEmptyReasoning, Key: reasoning}
		} else {
			v.indicatorState.PrevOwner = conversationui.IndicatorOwner{Kind: conversationui.IndicatorOwnerTurnFooter, Key: "turn-footer:" + turn.ID}
		}
	} else {
		v.indicatorState.PrevOwner = conversationui.IndicatorOwner{Kind: conversationui.IndicatorOwnerTurnFooter, Key: "turn-footer:" + turn.ID}
	}
	if p.handoff == nil && previousGroup != "" && previousTurn == turn.ID &&
		(row.item.Kind == "assistant" || row.item.Kind == "delegation_group" || row.item.Kind == "delegation_batch_report") {
		fadeAt := c.Now()
		// The outgoing group keeps the words it actually presented. The new
		// footer can resolve its own phase without retargeting that snapshot.
		if p.captionFilter.Current != "" {
			p.label = p.captionFilter.Current
		}
		p.captionFilter.Candidate = ""
		fromKind := prevOwner.Kind
		if fromKind != conversationui.IndicatorOwnerFoldedTool && fromKind != conversationui.IndicatorOwnerExpandedTool {
			if v.toolMotions[previousGroup] == nil {
				fromKind = conversationui.IndicatorOwnerFoldedTool
			} else {
				fromKind = conversationui.IndicatorOwnerExpandedTool
			}
		}
		fromFold := fromKind == conversationui.IndicatorOwnerFoldedTool
		var originY, originX float32
		originScrollY := v.historyScrollY
		if fromFold {
			if r, ok := v.historyRowBounds[previousGroup]; ok {
				originY = r.Y
			}
			for _, r := range rows {
				if r.toolTitle && r.group == previousGroup {
					font := n.Font{Family: c.Theme().Font, Size: transcriptCaptionSize, Weight: 400}
					originX = v.singleLineTextWidth(fmt.Sprintf("%d 次工具调用", r.count), font) + toolSummaryGap
					break
				}
			}
		} else {
			// Expanded tool group -> first prose: glide continuously from the
			// outgoing trailing status row's painted Y down to the prose footer.
			if r, ok := v.historyRowBounds[previousGroup+":status"]; ok && r.Y > 0 {
				originY = r.Y
			} else if r, ok := v.historyRowBounds[previousGroup]; ok && r.Y > 0 {
				originY = r.Y
			}
		}
		p.handoff = &progressHandoff{
			Group:         previousGroup,
			Turn:          turn.ID,
			FadeAt:        fadeAt,
			OriginY:       originY,
			OriginScrollY: originScrollY,
			OriginX:       originX,
			Label:         p.label,
			FromFold:      fromFold,
			FromKind:      fromKind,
		}
		p.handoffCollapse = nil
		if !fromFold {
			p.handoffCollapse = v.toolMotions[previousGroup]
		}
	}
	if p.handoff != nil {
		if p.handoff.Active(c.Now(), c.Preferences().ReduceMotion) {
			if p.handoffCancel == nil {
				sid := v.Model.SessionID
				p.handoffCancel = c.After(16*time.Millisecond, func() {
					p.handoffCancel = nil
					v.bump(v.transcriptRev(sid))
				})
			}
		} else {
			if p.handoffCancel != nil {
				p.handoffCancel()
				p.handoffCancel = nil
			}
			p.handoff = nil
		}
	}
}

func elapsedActivityLabel(started, now time.Time) string {
	return conversationui.IndicatorElapsedLabel(now.Sub(started))
}

func runningDotColor(running bool) s.Color {
	if running {
		return s.Palette.Success
	}
	return s.Palette.TextMuted
}

const reservedElapsedText = "9999 分 59 秒"

// Same-width ticks only repaint the clock on the next worker-relative second.
// A compact clock refreshes layout only when its text width actually changes
// (for example when seconds become minutes); shaping is cached between ticks.
// Compact tool titles expose the natural width to their owning handoff, so
// width removal has a single animation owner instead of another local clock.
func runningElapsed(started *time.Time, compact bool) (n.Element, float32) {
	if compact {
		return elapsedClock(started, "", 6)
	}
	return elapsedClock(started, reservedElapsedText, 0)
}

func elapsedClock(started *time.Time, reservedText string, inset float32) (n.Element, float32) {
	c := n.Current()
	if started == nil || started.IsZero() {
		return n.Element{}, 0
	}
	font := n.Font{Family: n.Untrack(c.Theme).Font, Size: transcriptCaptionSize, Weight: 400, Features: "tnum"}
	m := inlineFontMetrics("秒", font)
	style := conversationui.IndicatorNumberStyle{
		Font:         font,
		Metrics:      conversationui.IndicatorMetrics{Ascent: m.ascent, Descent: m.descent, LineHeight: 20},
		Ink:          s.Palette.TextMuted,
		Label:        "运行时长",
		ReservedText: reservedText,
		Inset:        inset,
	}
	clock, width := conversationui.IndicatorClock(*started, nil, style)
	if reservedText == "" {
		clock.Style(s.Height(20), s.Overflow(s.Clip))
	}
	return clock, width
}

func (v *View) runningStatus(t *n.Theme, turn domain.Turn, immediate ...bool) {
	a := v.runningActivity(turn)
	if a.waiting && a.sending == "" {
		return
	}
	p := v.progressFor(turn)
	v.progressStatus(t, a, p, immediate...)
}

func (v *View) runningStatusGlide(t *n.Theme, turn domain.Turn, u, originY, originScrollY, originX float32, fromLabel string, closing *toolDisclosureMotion) {
	a := v.runningActivity(turn)
	if a.waiting && a.sending == "" {
		return
	}
	p := v.progressFor(turn)
	v.progressStatusWithGlide(t, a, p, true, u, originY, originScrollY, originX, fromLabel, closing)
}

func (v *View) runningStatusGlideReactive(t *n.Theme, turn domain.Turn, glideU *n.Signal[float32], originY, originScrollY, originX float32, fromLabel string, closing *toolDisclosureMotion) {
	a := v.runningActivity(turn)
	if a.waiting && a.sending == "" {
		return
	}
	p := v.progressFor(turn)
	v.renderProgressStatusWithReactiveGlide(t, a, p, true, glideU, originY, originScrollY, originX, fromLabel, closing)
}

func (v *View) progressStatus(t *n.Theme, a runningActivity, p *runningProgress, immediate ...bool) {
	skipEntrance := len(immediate) > 0 && immediate[0]
	v.progressStatusWithGlide(t, a, p, skipEntrance, 1, 0, 0, 0, "", nil)
}

type footerDelegationState struct {
	wasDelegated       bool
	delegatedOwner     string
	glideStart         time.Time
	glideOriginY       float32
	glideOriginScrollY float32
	glideFromLabel     string
}

func (v *View) footerDelegationStateFor(turnID string) *footerDelegationState {
	if v.footerDelegation == nil {
		v.footerDelegation = map[string]*footerDelegationState{}
	}
	st := v.footerDelegation[turnID]
	if st == nil {
		st = &footerDelegationState{}
		v.footerDelegation[turnID] = st
	}
	return st
}

// isLiveOrdinaryFooter reports whether a transcript row is an in-place live
// preparing or active running status row that should stay mounted across label
// transitions (正在发送 -> 正在准备会话 -> 进行中 -> 正在思考 -> 正在执行命令)
// so IndicatorAnimatedLabelSlot and ContentTransition animate without remounts.
func (v *View) isLiveOrdinaryFooter(entry transcriptRow, turns map[string]domain.Turn) bool {
	if entry.replyBefore != nil {
		return false
	}
	if entry.restarting {
		return true
	}
	if entry.preparing != "" {
		return true
	}
	if entry.footer == "" || entry.replyBefore != nil {
		return false
	}
	turn := turns[entry.footer]
	if !turn.Status.Active() || turn.StopReason != "" || turn.Retry != nil || v.stoppingTurn(turn.ID) {
		return false
	}
	if !v.currentPresentationConnected() {
		return false
	}
	if h := v.steerFooterTransition(); h != nil && h.direct && h.turn == turn.ID {
		return false
	}
	if p := v.runningProgress; p != nil && p.turn == turn.ID && p.handoff != nil {
		return false
	}
	if fh, _ := v.activeIndicatorHandoff("turn-footer:" + turn.ID); fh != nil {
		return false
	}
	if st := v.footerDelegation[turn.ID]; st != nil && (st.delegatedOwner != "" || !st.glideStart.IsZero()) {
		return false
	}
	activity := v.runningActivity(turn)
	standaloneCompaction := activity.compaction != "" && !v.compactionInToolSpan(v.Model.Details[v.Model.SessionID], activity.compaction)
	liveEmptyReasoning := v.runningReasoning != "" && activity.hiddenReasoning && v.activityTurn == turn.ID
	delegated := activity.sending == "" && ((v.runningGroup != "" && v.activityTurn == turn.ID) || liveEmptyReasoning || standaloneCompaction)
	waiting := activity.sending == "" && activity.waiting
	return !delegated && !waiting
}

func outgoingReplyStatus(t *n.Theme, caption, elapsed string, dotAlpha float32) {
	font := n.Font{Family: t.Font, Size: transcriptCaptionSize, Weight: 400}
	transcriptStatusDot(caption, font, runningDotColor(true).Alpha(dotAlpha), false)
	line := s.Of(s.FontSize(transcriptCaptionSize), s.FixedLineHeight(conversationui.ActivityLineHeight), s.TextColor(s.Palette.TextMuted))
	n.Text(caption).Style(line)
	if elapsed != "" {
		n.Text(elapsed).Style(line, s.FontFeatures("tnum"))
	}
}

func (v *View) liveReplyFooter(t *n.Theme, completion *conversationui.ReplyHandoff, readRow func() (domain.Turn, string)) {
	frame := n.Column().Key("reply-footer").Label("回复信息").Style(s.Width(s.Fill), s.MinHeight(0), s.Overflow(s.Clip))
	v.transcriptContentHeight(frame, func() bool { return true }, true, 180*time.Millisecond, func() {
		row := replyFooterRow("running")
		row.Children(func() {
			if list := v.lists[v.Model.SessionID]; list != nil {
				turn := n.Untrack(func() domain.Turn { turn, _ := readRow(); return turn })
				style := v.processLineStyle(t)
				if list.process.ClosingLine(turn.ID, style, func() { v.liveReplyIndicator(t, completion, readRow, "", nil) }, func() {
					inlineSymbolWithAnimation(transcriptChevron, "进行中", style.Font, conversationui.ActivityChevronSize, s.Palette.TextMuted, n.Animation{}, -90)
				}) {
					return
				}
			}
			v.liveReplyIndicator(t, completion, readRow, reservedElapsedText, nil)
		})
	})
}

// Both the footer and process header keep this indicator mounted as the
// activity changes. The header lets its summary follow the clock's natural width.
func (v *View) liveReplyIndicator(t *n.Theme, completion *conversationui.ReplyHandoff, readRow func() (domain.Turn, string), reservedClock string, header *conversationui.ProcessState) {
	c := n.Current()
	font := n.Font{Family: t.Font, Size: transcriptCaptionSize, Weight: 400}

	type liveSnap struct {
		label   string
		running bool
		started *time.Time
		phase   time.Time
	}

	readSnap := func() liveSnap {
		turn, preparing := readRow()
		if preparing != "" {
			phase := c.Now()
			if !v.indicatorState.VisualPhase.IsZero() {
				phase = v.indicatorState.VisualPhase
			}
			if motion := v.historyExit; motion != nil && motion.in.Restart && motion.in.SessionID == v.Model.SessionID && !motion.visualPhase.IsZero() {
				phase = motion.visualPhase
			}
			return liveSnap{
				label:   preparing,
				running: preparing == "进行中",
				phase:   phase,
			}
		}
		a := v.runningActivity(turn)
		p := v.progressFor(turn)
		p.ensureCaptionRev().Get()
		label := a.label
		if a.sending != "" {
			label = a.sending
		} else if p != nil {
			label = p.activityCaption(label)
		}
		phase := c.Now()
		if p != nil {
			phase = p.started
		}
		if !v.indicatorState.VisualPhase.IsZero() && p != nil && v.indicatorState.TurnID == p.turn {
			phase = v.indicatorState.VisualPhase
		}
		return liveSnap{
			label: label,
			// A slow steer receipt changes the caption, not the active turn.
			running: turn.Status.Active(),
			started: a.started,
			phase:   phase,
		}
	}

	initSnap := n.Untrack(readSnap)
	statusRow := n.Row().Key("running-status").Style(s.Gap(6), s.Align(s.Baseline))
	moving := header != nil && header.Flying(header.LiveHeader)
	if header == nil {
		if l := v.lists[v.Model.SessionID]; l != nil {
			l.process.ExpandedIndicator(statusRow, 0, "", "")
		}
	}
	v.smoothedIndicatorShimmer(statusRow, initSnap.phase, 1, moving)
	statusRow.Children(func() {
		n.DynamicOn(func() bool { return readSnap().running }, func(isRunning bool) {
			sn := n.Untrack(readSnap)
			transcriptStatusDot(sn.label, font, runningDotColor(isRunning), isRunning, sn.phase)
		})
		metadata := n.Row().Key("activity-metadata").Style(s.Gap(6), s.Align(s.Baseline))
		metadata.Children(func() {
			if moving {
				header.ToolPrefix(v.processLineStyle(t))
			}
			animDuration := 180 * time.Millisecond
			curTarget := n.NewMemo(func() struct {
				label string
				width float32
			} {
				lbl := readSnap().label
				return struct {
					label string
					width float32
				}{label: lbl, width: v.singleLineTextWidth(lbl, font)}
			})
			if completion != nil {
				metadata.DrawOver(func(_ *n.Painter, r n.Rect) {
					turn, _ := readRow()
					if turn.ID != "" && r.H > 0 && turn.Status.Active() {
						completion.Observe(c.Now(), turn.ID, curTarget.Peek().label, initSnap.started, nil, initSnap.phase)
					}
				})
			}
			initTarget := curTarget.Peek()
			anim := motionAnimation(animDuration)
			widthAnim := n.NewAnimated(initTarget.width, anim)
			lastW := initTarget.width
			var cancelShrink func()
			clearShrink := func() {
				if cancelShrink != nil {
					cancelShrink()
					cancelShrink = nil
				}
			}
			n.OnCleanup(clearShrink)
			n.Watch(curTarget.Get, func(next, _ struct {
				label string
				width float32
			}) {
				if next.width == lastW {
					return
				}
				lastW = next.width
				clearShrink()
				curAnim := motionAnimation(animDuration)
				if c.Preferences().ReduceMotion || curAnim.Duration <= 0 {
					widthAnim.Jump(next.width)
					return
				}
				if next.width < widthAnim.Peek() {
					target := next.width
					cancelShrink = c.After(animDuration, func() {
						cancelShrink = nil
						widthAnim.Animate(target, curAnim)
					})
					return
				}
				widthAnim.Animate(next.width, curAnim)
			})
			settledFn := func() bool {
				return math.Abs(float64(widthAnim.Get()-curTarget.Get().width)) < .5
			}
			n.Column().Key("activity-caption").Style(
				s.Height(20),
				s.NoShrink(true),
				s.Overflow(s.Clip),
				s.Width(func() s.Length { return s.Px(widthAnim.Get()) }),
			).Children(func() {
				n.Text(func() string { return curTarget.Get().label }).Key("activity-label").Style(
					s.FontSize(transcriptCaptionSize),
					s.FixedLineHeight(20),
					s.SingleLine(true),
					s.NoShrink(true),
					s.MinWidth(func() s.Length { return s.Px(widthAnim.Get() + 1) }),
					s.TextColor(s.Palette.TextMuted),
				).ContentTransition(n.ContentTransition{Animation: motionAnimation(animDuration)})
			})
			n.DynamicOn(func() int64 {
				st := readSnap().started
				if st == nil || st.IsZero() {
					return 0
				}
				return st.UnixNano()
			}, func(ns int64) {
				if ns == 0 {
					return
				}
				started := time.Unix(0, ns)
				clock, _ := elapsedClock(&started, reservedClock, 0)
				// Only a newly introduced clock waits for the preparation
				// caption to make room. An existing clock rides every resize.
				if clock.Valid() && initSnap.started == nil && !n.Untrack(c.Preferences).ReduceMotion {
					fadeAnim := n.NewAnimated(float32(0), motionAnimation(120*time.Millisecond))
					n.Effect(func() {
						if settledFn() {
							fadeAnim.Animate(1, motionAnimation(120*time.Millisecond))
						}
					})
					clock.Style(n.LiveOpacity(fadeAnim.Get))
				}
			})
		})
	})
}

func (v *View) progressStatusWithGlide(t *n.Theme, a runningActivity, p *runningProgress, skipEntrance bool, glideU, originY, originScrollY, originX float32, glideFromLabel string, closing *toolDisclosureMotion) {
	if p != nil && glideU >= 1 {
		if fh, _ := v.activeIndicatorHandoff("turn-footer:" + p.turn); fh == nil {
			v.renderReactiveProgressStatus(t, a, p, skipEntrance)
			return
		}
	}
	v.renderProgressStatusWithGlide(t, a, p, skipEntrance, glideU, originY, originScrollY, originX, glideFromLabel, closing)
}

func (v *View) renderReactiveProgressStatus(t *n.Theme, a runningActivity, p *runningProgress, skipEntrance bool) {
	v.capturePost()
	font := n.Font{Family: t.Font, Size: transcriptCaptionSize, Weight: 400}
	captionRev := p.ensureCaptionRev()
	phase := p.started
	if !v.indicatorState.VisualPhase.IsZero() && v.indicatorState.TurnID == p.turn {
		phase = v.indicatorState.VisualPhase
	}
	running := a.sending == ""
	row := n.Row().Key("running-status").Style(s.Gap(6), s.Align(s.Baseline))
	if !skipEntrance && p.handoff == nil {
		row.Style(fadeStyle(120 * time.Millisecond))
	}
	v.smoothedIndicatorShimmer(row, phase, 1, false)
	row.Children(func() {
		readLabel := func() string {
			_ = captionRev.Get()
			if a.sending != "" {
				return a.sending
			}
			lbl := a.label
			if p.label != "" {
				lbl = p.label
			}
			return p.activityCaptionWithWake(lbl, p.captionWake)
		}
		initLabel := n.Untrack(readLabel)
		transcriptStatusDot(initLabel, font, runningDotColor(running), running, phase)
		metadata := n.Row().Key("activity-metadata").Style(s.Gap(6), s.Align(s.Baseline))
		metadata.Children(func() {
			slot, _ := conversationui.IndicatorAnimatedLabelSlot(20, func() (string, float32) {
				lbl := readLabel()
				return lbl, v.singleLineTextWidth(lbl, font)
			}, 180*time.Millisecond, false, func(r conversationui.IndicatorLabelSlotRender) {
				n.Text(r.Label).Key("activity-label").Style(
					s.FontSize(transcriptCaptionSize),
					s.FixedLineHeight(20),
					s.TextColor(s.Palette.TextMuted),
					s.SingleLine(true),
					s.NoShrink(true),
					s.MinWidth(r.NaturalWidth+1),
					r.Transition,
				)
			})
			slot.Key("activity-caption")
			clock, _ := runningElapsed(a.started, false)
			if clock.Valid() && !skipEntrance {
				clock.Style(fadeStyle(120 * time.Millisecond))
			}
		})
	})
}

func (v *View) renderProgressStatusWithReactiveGlide(t *n.Theme, a runningActivity, p *runningProgress, skipEntrance bool, glideU *n.Signal[float32], originY, originScrollY, originX float32, glideFromLabel string, closing *toolDisclosureMotion) {
	c := n.Current()
	sid := v.Model.SessionID
	if a.sending != "" {
		a.label = a.sending
	} else if p != nil {
		a.label = p.activityCaptionWithWake(a.label, func() {
			v.bump(v.transcriptRev(sid))
		})
	}
	row := n.Row().Key("running-status").Style(s.Gap(6), s.Align(s.Baseline))
	phase := c.Now()
	if p != nil {
		phase = p.started
	}
	if !v.indicatorState.VisualPhase.IsZero() && p != nil && v.indicatorState.TurnID == p.turn {
		phase = v.indicatorState.VisualPhase
	}
	running := a.sending == "" && (p != nil || a.label == "进行中")
	// Both the incoming reply and the tool group change real height. Measure
	// the initial displacement once instead of chasing the moving footer.
	var offsets closingToolIndicator
	fromFold := p != nil && p.handoff != nil && p.handoff.FromFold
	transform := func(offset *closingToolOffset, x float32, includeX bool) func(n.Rect) s.Transform {
		return func(r n.Rect) s.Transform {
			u := glideU.Peek()
			if u >= 1 || originY <= 0 || v.reduceMotion {
				return s.Transform{}
			}
			var fn func(n.Rect) s.Transform
			if closing != nil || fromFold {
				offset.remaining = 1 - n.EaseOut(u)
				if closing != nil {
					height, _ := closing.sample(c.Now())
					start, _ := closing.sample(closing.start)
					if start > 0 {
						offset.remaining = height / start
					}
				}
				fn = v.indicatorGlideTransformFunc(originY, originScrollY, x, u, includeX, offset)
			} else {
				fn = v.indicatorGlideTransformFunc(originY, originScrollY, x, u, includeX)
			}
			if fn != nil {
				return fn(r)
			}
			return s.Transform{}
		}
	}
	dotTransform := transform(&offsets.dot, 0, false)
	metaTransform := transform(&offsets.metadata, originX, true)
	v.smoothedIndicatorShimmer(row, phase, 1, glideU.Peek() < 1)
	var dotEl, metaEl n.Element
	row.Children(func() {
		dotEl = transcriptStatusDot(a.label, n.Font{Family: t.Font, Size: transcriptCaptionSize, Weight: 400}, runningDotColor(running), running, phase)
		dotEl.TransformFunc(dotTransform)
		metaEl = n.Row().Key("activity-metadata").Style(s.Gap(6), s.Align(s.Baseline))
		metaEl.TransformFunc(metaTransform)
		metaEl.Children(func() {
			if glideFromLabel != "" && glideFromLabel != a.label {
				fh := conversationui.NewInPlaceHandoff(glideFromLabel, a.started, phase, c.Now(), conversationui.IndicatorGlideDuration)
				v.animatedStatusLabelSlot(t, "activity-caption", "activity-label", a.label, s.Palette.TextMuted, 180*time.Millisecond, "", fh, glideU.Get)
			} else {
				v.animatedStatusLabelSlot(t, "activity-caption", "activity-label", a.label, s.Palette.TextMuted, 180*time.Millisecond, "", nil, nil)
			}
			runningElapsed(a.started, false)
		})
	})
	n.Watch(glideU.Get, func(_, _ float32) {
		if dotEl.Valid() {
			dotEl.Repaint()
		}
		if metaEl.Valid() {
			metaEl.Repaint()
		}
		if row.Valid() {
			row.Repaint()
		}
	})
}

func (v *View) renderProgressStatusWithGlide(t *n.Theme, a runningActivity, p *runningProgress, skipEntrance bool, glideU, originY, originScrollY, originX float32, glideFromLabel string, closing *toolDisclosureMotion) {
	c := n.Current()
	sid := v.Model.SessionID
	if a.sending != "" {
		a.label = a.sending
	} else if p != nil {
		a.label = p.activityCaptionWithWake(a.label, func() {
			v.bump(v.transcriptRev(sid))
		})
	}
	row := n.Row().Key("running-status").Style(s.Gap(6), s.Align(s.Baseline))
	if !skipEntrance && (p == nil || p.handoff == nil) {
		row.Style(fadeStyle(120 * time.Millisecond))
	}
	// Keep shimmer/breathing phase anchored to the turn's single authoritative
	// VisualPhase (or local preparation start before the turn arrives).
	phase := c.Now()
	if p != nil {
		phase = p.started
	}
	if !v.indicatorState.VisualPhase.IsZero() && p != nil && v.indicatorState.TurnID == p.turn {
		phase = v.indicatorState.VisualPhase
	}
	running := a.sending == "" && (p != nil || a.label == "进行中")
	gliding := glideU < 1 && originY > 0 && !n.Untrack(c.Preferences).ReduceMotion
	var dotGlideFn func(n.Rect) s.Transform
	var metaGlideFn func(n.Rect) s.Transform
	if gliding {
		dotGlideFn = v.indicatorGlideTransformFunc(originY, originScrollY, 0, glideU, false)
		metaGlideFn = v.indicatorGlideTransformFunc(originY, originScrollY, originX, glideU, true)
		if closing != nil {
			offsets := &closingToolIndicator{motion: closing}
			startHeight, _ := closing.sample(closing.start)
			height, _ := closing.sample(c.Now())
			remaining := float32(0)
			if startHeight > 0 {
				remaining = height / startHeight
			}
			offsets.dot.remaining, offsets.metadata.remaining = remaining, remaining
			dotGlideFn = v.indicatorGlideTransformFunc(originY, originScrollY, 0, glideU, false, &offsets.dot)
			metaGlideFn = v.indicatorGlideTransformFunc(originY, originScrollY, originX, glideU, true, &offsets.metadata)
		}
	}
	// Sweep the entire row that contains the green dot (AGENTS.md), matching
	// tool groups, reasoning, compaction, and iOS.
	v.smoothedIndicatorShimmer(row, phase, 1, gliding)
	row.Children(func() {
		dot := transcriptStatusDot(a.label, n.Font{Family: t.Font, Size: transcriptCaptionSize, Weight: 400}, runningDotColor(running), running, phase)
		if gliding && dotGlideFn != nil {
			// Glide the single green dot smoothly from the outgoing indicator's
			// exact painted position into this footer row's Frame 0 laid-out slot.
			dot.TransformFunc(dotGlideFn)
		}
		// One sweep crosses the green dot, transitioning caption, and elapsed time.
		metadata := n.Row().Key("activity-metadata").Style(s.Gap(6), s.Align(s.Baseline))
		if gliding && metaGlideFn != nil {
			// Move the entire indicator (caption + clock) together from its
			// exact painted position while crossfading the text during the glide.
			metadata.TransformFunc(metaGlideFn)
		}
		metadata.Children(func() {
			var fh *indicatorHandoff
			var fhU func() float32
			handoffKey := ""
			if gliding && glideFromLabel != "" && glideFromLabel != a.label {
				fh = conversationui.NewInPlaceHandoff(glideFromLabel, a.started, phase, c.Now(), conversationui.IndicatorGlideDuration)
				u := glideU
				fhU = func() float32 { return u }
			} else if p != nil && a.sending == "" {
				handoffKey = "turn-footer:" + p.turn
				fh, _ = v.activeIndicatorHandoff(handoffKey)
				fhU, _ = v.handoffProgressSignals(fh)
			}
			settledWidth := v.animatedStatusLabelSlot(t, "activity-caption", "activity-label", a.label, s.Palette.TextMuted, 180*time.Millisecond, handoffKey, fh, fhU)
			clock, _ := runningElapsed(a.started, false)
			if clock.Valid() {
				// A newly available clock enters at the settled caption, rather
				// than flashing beside the outgoing long preparation label first.
				// Once visible, phase changes keep moving the existing clock.
				visible := settledWidth || fh != nil || skipEntrance || gliding
				if !visible {
					clock.Style(n.LiveOpacity(float32(0)))
				} else if fh == nil && !skipEntrance && !gliding {
					clock.Style(fadeStyle(120 * time.Millisecond))
				}
			}
		})
	})
}

type bodyMetadataGapCache struct {
	valid     bool
	font      string
	replySize int
	gap       float32
}

type textWidthKey struct {
	font n.Font
	text string
}

func (v *View) singleLineTextWidth(text string, font n.Font) float32 {
	key := textWidthKey{font: font, text: text}
	if w, ok := v.labelWidthCache[key]; ok {
		return w
	}
	w := n.ShapeText(text, fontStyleAttr(font), 0).Width
	if v.labelWidthCache == nil || len(v.labelWidthCache) >= 64 {
		v.labelWidthCache = make(map[textWidthKey]float32, 8)
	}
	v.labelWidthCache[key] = w
	return w
}

// Both are nominally separated by 8 DIP. Smaller metadata has less leading
// above its glyphs, so compensate using the same stable Chinese reference as
// inline typography, including the actual font fallback and configured size.
func (v *View) bodyMetadataGap() float32 {
	prefs := v.Model.Preferences
	if v.bodyGapCache.valid && v.bodyGapCache.font == prefs.InterfaceFont && v.bodyGapCache.replySize == prefs.ReplySize {
		return v.bodyGapCache.gap
	}
	inkTop := func(size, lineHeight float32) float32 {
		font := n.Font{Family: prefs.InterfaceFont, Size: size, Weight: 400}
		line := n.ShapeText("国", s.Of(fontStyleAttr(font), s.LineHeight(lineHeight/size)), 0).Lines[0]
		return line.Baseline + font.InkBounds("国").Y
	}
	theme := replyTheme(prefs)
	bodySize := theme.FontSize
	blockGap := float32(math.Round(float64(theme.BlockSpacing * bodySize)))
	gap := blockGap + max(0, float32(math.Round(float64(inkTop(bodySize, bodySize*theme.LineHeight)-inkTop(11, 20)))))
	v.bodyGapCache = bodyMetadataGapCache{valid: true, font: prefs.InterfaceFont, replySize: prefs.ReplySize, gap: gap}
	return gap
}
