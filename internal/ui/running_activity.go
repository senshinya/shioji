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

// This is a projection of the current normalized turn, not another execution
// lifecycle. No phase is inferred from a tool name, source ID or elapsed time.
type runningActivity struct {
	label           string
	sending         string
	item            string
	index           int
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
	var latest *domain.Item
	for i := len(items) - 1; i >= 0; i-- {
		item := items[i]
		if item.TurnID != turn.ID || item.WorkID != "" {
			continue
		}
		eligible := item.Kind == "tool" || item.Kind == "assistant" && !(item.Final && domain.HistorySpacer(item)) && (item.ActivityOrder > 0 || strings.TrimSpace(item.Text) != "") || item.Kind == "activity" && item.Presentation == "compaction" || domain.ReasoningSummary(item)
		if eligible && (latest == nil || item.ActivityOrder > latest.ActivityOrder) {
			latest = &items[i]
			a.index = i
		}
	}
	// ActivityOrder records starts, never output delivery. Older workers/history
	// without this metadata retain their stable display-order fallback.
	if latest != nil {
		item := *latest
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
	start := turn.StartedAt
	items := v.Model.Details[v.Model.SessionID].Items
	for i := len(items) - 1; i >= 0; i-- {
		item := items[i]
		if item.TurnID != turn.ID || !acceptedReplyInput(item) || item.SentAt == nil || item.SentAt.IsZero() {
			continue
		}
		if start == nil || item.SentAt.After(*start) {
			start = item.SentAt
		}
		break
	}
	return start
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
	started              time.Time
	handoff              *progressHandoff
	handoffCollapse      *toolDisclosureMotion
	captionFilter        conversationui.ActivityCaptionFilter
}

const (
	progressFadeDuration    = 140 * time.Millisecond
	progressReclaimDuration = conversationui.IndicatorReclaimDuration
	activityCaptionDelay    = conversationui.IndicatorCaptionDelay
	activityCaptionRest     = conversationui.IndicatorCaptionRest
)

// Filter short phases via the shared cross-platform ActivityCaptionFilter.
func (p *runningProgress) activityCaption(c *n.Context, label string) string {
	if p.captionFilter.Current == "" {
		p.captionFilter.Current = "进行中"
	}
	shown, wait := p.captionFilter.Update(c.Now(), "", label, c.Preferences().ReduceMotion)
	if wait > 0 {
		c.After(wait)
	}
	return shown
}

// progressHandoff aliases the unified cross-platform ToolToProseHandoff.
type progressHandoff = conversationui.ToolToProseHandoff

func (v *View) progressFor(c *n.Context, turn domain.Turn) *runningProgress {
	v.indicatorState.SyncTurn(v.Model.SessionID, v.Model.ConnectionEpoch, turn.ID, turn.StartedAt, c.Now())
	p := v.runningProgress
	if p == nil || p.session != v.Model.SessionID || p.epoch != v.Model.ConnectionEpoch || p.turn != turn.ID {
		p = &runningProgress{
			session: v.Model.SessionID,
			epoch:   v.Model.ConnectionEpoch,
			turn:    turn.ID,
			started: v.indicatorState.VisualPhase,
		}
		v.runningProgress = p
	} else {
		p.started = v.indicatorState.VisualPhase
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
func (v *View) syncRunningGroup(c *n.Context, rows []transcriptRow, detail domain.SessionDetail) {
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
	if activity.sending != "" {
		v.progressFor(c, turn)
		v.indicatorState.PrevOwner = conversationui.IndicatorOwner{Kind: conversationui.IndicatorOwnerTurnFooter, Key: "turn-footer:" + turn.ID}
		return
	}
	if h := v.steerFooterTransition(); h != nil && (h.tool != nil || h.reasoning != nil) && !h.toolOnly && h.turn == turn.ID {
		v.progressFor(c, turn)
		v.indicatorState.PrevOwner = conversationui.IndicatorOwner{Kind: conversationui.IndicatorOwnerTurnFooter, Key: "turn-footer:" + turn.ID}
		return
	}
	row := rows[len(rows)-1]
	group := row.group
	if group == "" {
		group = row.toolParent
	}
	if row.item.TurnID != turn.ID || activity.item == "" {
		group = ""
	}
	if group != "" {
		ordered := withOrderedGoalContinuationItems(detail.Items)
		// The tail group's source span includes invisible records. They can
		// update the phase without creating a separate progress row.
		for first, item := range ordered {
			if item.ID == row.item.ID {
				if activity.index < first || activity.index > row.end {
					group = ""
				}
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
	p := v.progressFor(c, turn)
	if p != oldProgress {
		previousGroup, previousTurn = "", ""
	}
	reasoning := ""
	if group == "" && activity.reasoning != "" && row.toolParent == "" && row.group == "" && row.item.ID == activity.reasoning && row.item.TurnID == turn.ID {
		reasoning = row.item.ID
	}
	if group != previousGroup || row.item.Kind == "assistant" && row.item.ID == activity.item {
		// Visible prose and changes of progress owner use their own handoff.
		p.captionFilter.ClearHold()
	}
	if group != "" {
		p.handoff = nil
		p.label = activity.label
		p.elapsed = activity.started
		// Keep the thinking caption between calls until another activity
		// takes over the unbroken tool group.
		if activity.hiddenReasoning {
			p.label = "正在思考"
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
			c.AnimationFrame()
		} else {
			p.handoff = nil
		}
	}
}

func elapsedActivityLabel(started, now time.Time) string {
	return conversationui.IndicatorElapsedLabel(now.Sub(started))
}

// Same-width ticks only repaint the clock on the next worker-relative second.
// A compact clock refreshes layout only when its text width actually changes
// (for example when seconds become minutes); shaping is cached between ticks.
// Compact tool titles expose the natural width to their owning handoff, so
// width removal has a single animation owner instead of another local clock.
func runningElapsed(c *n.Context, started *time.Time, color n.Color, compact bool) (n.Element, float32) {
	if started == nil || started.IsZero() {
		return n.Element{}, 0
	}
	font := n.Font{Family: c.Theme().Font, Size: transcriptCaptionSize, Weight: 400, Features: "tnum"}
	m := inlineFontMetrics("秒", font)
	style := conversationui.IndicatorClockStyle{
		Font:         font,
		Metrics:      conversationui.IndicatorMetrics{Ascent: m.ascent, Descent: m.descent, LineHeight: 20},
		Ink:          color,
		Label:        "运行时长",
		ReservedText: "9999 分 59 秒",
	}
	if compact {
		style.ReservedText = ""
		style.Inset = 6
	}
	clock, width := conversationui.IndicatorClock(c, *started, nil, style)
	if compact {
		clock.Height(20).Clip()
	}
	return clock, width
}

func (v *View) runningStatus(c *n.Context, t *n.Theme, turn domain.Turn, immediate ...bool) {
	a := v.runningActivity(turn)
	if a.waiting && a.sending == "" {
		return
	}
	p := v.progressFor(c, turn)
	v.progressStatus(c, t, a, p, immediate...)
}

func (v *View) runningStatusGlide(c *n.Context, t *n.Theme, turn domain.Turn, u, originY, originScrollY, originX float32, fromLabel string, closing *toolDisclosureMotion) {
	a := v.runningActivity(turn)
	if a.waiting && a.sending == "" {
		return
	}
	p := v.progressFor(c, turn)
	v.progressStatusWithGlide(c, t, a, p, true, u, originY, originScrollY, originX, fromLabel, closing)
}

func (v *View) progressStatus(c *n.Context, t *n.Theme, a runningActivity, p *runningProgress, immediate ...bool) {
	skipEntrance := len(immediate) > 0 && immediate[0]
	v.progressStatusWithGlide(c, t, a, p, skipEntrance, 1, 0, 0, 0, "", nil)
}

func (v *View) progressStatusWithGlide(c *n.Context, t *n.Theme, a runningActivity, p *runningProgress, skipEntrance bool, glideU, originY, originScrollY, originX float32, glideFromLabel string, closing *toolDisclosureMotion) {
	if a.sending != "" {
		a.label = a.sending
	} else if p != nil {
		a.label = p.activityCaption(c, a.label)
	}
	row := n.Row(c.Key("running-status")).Gap(6).AlignItems(n.Baseline)
	if !skipEntrance && (p == nil || p.handoff == nil) {
		row.Transition(fadeMotion(c, 120*time.Millisecond))
	}
	// Keep shimmer/breathing phase anchored to the turn's single authoritative
	// VisualPhase (or local preparation start before the turn arrives).
	preparation := n.Local(row, "preparation-start", func() time.Time { return time.Time{} })
	phase := c.Now()
	if p == nil && preparation.IsZero() {
		*preparation = phase
	}
	if p != nil {
		phase = p.started
	}
	if !v.indicatorState.VisualPhase.IsZero() && p != nil && v.indicatorState.TurnID == p.turn {
		phase = v.indicatorState.VisualPhase
	}
	if p == nil && !preparation.IsZero() {
		phase = *preparation
	}
	running := a.sending == "" && (p != nil || a.label == "进行中")
	color := t.TextMuted
	if running {
		color = t.Success
	}
	color = row.AnimateColor("status-color", color, motionAnimation(c, 180*time.Millisecond))
	gliding := glideU < 1 && originY > 0 && !c.Preferences().ReduceMotion
	dotGlideFn := func(r n.Rect) n.Transform { return n.Transform{} }
	metaGlideFn := func(r n.Rect) n.Transform { return n.Transform{} }
	if gliding {
		dotGlideFn = v.indicatorGlideTransformFunc(originY, originScrollY, 0, glideU, false)
		metaGlideFn = v.indicatorGlideTransformFunc(originY, originScrollY, originX, glideU, true)
		if closing != nil {
			offsets := n.Local(row, "closing-tool-indicator", func() closingToolIndicator { return closingToolIndicator{} })
			if offsets.motion != closing {
				*offsets = closingToolIndicator{motion: closing}
			}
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
	v.smoothedIndicatorShimmer(c, row, phase, t.Text, 1, gliding)
	row.Children(func() {
		dot := transcriptStatusDot(c.Key("dot"), a.label, n.Font{Family: t.Font, Size: transcriptCaptionSize, Weight: 400}, color, running, phase)
		if gliding && dotGlideFn != nil {
			// Glide the single green dot smoothly from the outgoing indicator's
			// exact painted position into this footer row's Frame 0 laid-out slot.
			dot.TransformFunc(dotGlideFn)
		}
		// One sweep crosses the green dot, transitioning caption, and elapsed time.
		metadata := n.Row(c.Key("activity-metadata")).Gap(6).AlignItems(n.Baseline)
		if gliding && metaGlideFn != nil {
			// Move the entire indicator (caption + clock) together from its
			// exact painted position while crossfading the text during the glide.
			metadata.TransformFunc(metaGlideFn)
		}
		metadata.Children(func() {
			var fh *indicatorHandoff
			var fhU float32 = 1
			handoffKey := ""
			if gliding && glideFromLabel != "" && glideFromLabel != a.label {
				fh = conversationui.NewInPlaceHandoff(glideFromLabel, a.started, phase, c.Now(), conversationui.IndicatorGlideDuration)
				fhU = glideU
			} else if p != nil && a.sending == "" {
				handoffKey = "turn-footer:" + p.turn
				fh, fhU = v.activeIndicatorHandoff(handoffKey)
			}
			settledWidth := v.animatedStatusLabelSlot(c, t, "activity-caption", "activity-label", a.label, t.TextMuted, 180*time.Millisecond, handoffKey, fh, fhU)
			clock, _ := runningElapsed(c.Key("elapsed"), a.started, t.TextMuted, false)
			if clock.Valid() {
				// A newly available clock enters at the settled caption, rather
				// than flashing beside the outgoing long preparation label first.
				// Once visible, phase changes keep moving the existing clock.
				visible := n.Local(row, "clock-visible", func() bool { return false })
				if settledWidth || fh != nil || skipEntrance || gliding {
					*visible = true
				}
				alpha := float32(0)
				if *visible {
					alpha = 1
				}
				if fh != nil || skipEntrance || gliding {
					clock.Opacity(clock.Jump("entrance", alpha))
				} else {
					clock.Opacity(clock.AnimateTo("entrance", alpha, motionAnimation(c, 120*time.Millisecond)))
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
	w, _ := n.ShapeText(text, font, 0).Size()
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
		font := n.Font{Family: prefs.InterfaceFont, Size: size, Weight: 400, LineHeight: lineHeight / size}
		line := n.ShapeText("国", font, 0).Lines()[0]
		return line.Baseline + font.InkBounds("国").Y
	}
	bodySize := float32(prefs.ReplySize)
	gap := 8 + max(0, float32(math.Round(float64(inkTop(bodySize, bodySize*24/14)-inkTop(11, 20)))))
	v.bodyGapCache = bodyMetadataGapCache{valid: true, font: prefs.InterfaceFont, replySize: prefs.ReplySize, gap: gap}
	return gap
}
