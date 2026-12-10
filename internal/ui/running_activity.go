package ui

import (
	"fmt"
	"math"
	"strings"
	"time"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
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
	caption              string
	pendingCaption       string
	captionSince         time.Time
	captionUntil         time.Time
}

const (
	progressFadeDuration    = 140 * time.Millisecond
	progressReclaimDuration = 180 * time.Millisecond
	activityCaptionDelay    = 180 * time.Millisecond
	activityCaptionRest     = 500 * time.Millisecond
)

// Filter short phases in both motion modes so brief activity cannot flash a
// caption. Once shown, give it time to finish entering before changing phases.
// Keep the timing on the turn so all progress surfaces share it.
func (p *runningProgress) activityCaption(c *n.Context, label string) string {
	transient := label == "正在执行命令" || label == "正在执行工具" || label == "正在思考"
	if p.caption == "" {
		p.caption = "进行中"
	}
	if p.caption == label {
		p.pendingCaption = ""
		return label
	}
	now := c.Now()
	if !transient {
		p.pendingCaption = ""
	} else if p.pendingCaption != label {
		p.pendingCaption, p.captionSince = label, now
	}
	wait := p.captionUntil
	if transient {
		if until := p.captionSince.Add(activityCaptionDelay); until.After(wait) {
			wait = until
		}
	}
	if now.Before(wait) {
		c.After(wait.Sub(now))
		return p.caption
	}
	p.caption, p.pendingCaption = label, ""
	if transient {
		p.captionUntil = now.Add(motionAnimation(c, progressReclaimDuration).Duration + activityCaptionRest)
	}
	return label
}

type progressHandoff struct {
	group     string
	fadeAt    time.Time
	originY   float32
	originX   float32
	fromLabel string
	fromFold  bool
}

func (p *runningProgress) handoffFraction(now time.Time) float32 {
	if p.handoff == nil {
		return 0
	}
	return min(1, max(0, float32(now.Sub(p.handoff.fadeAt))/float32(progressFadeDuration)))
}

// Width reclamation continues the handoff's absolute timeline. It must not
// start a fresh per-element animation when the faded indicator unmounts.
func (p *runningProgress) handoffSlotExtent(now time.Time) float32 {
	if p.handoff == nil {
		return 1
	}
	t := float32(now.Sub(p.handoff.fadeAt.Add(progressFadeDuration))) / float32(progressReclaimDuration)
	return 1 - n.EaseOut(min(1, max(0, t)))
}

func (v *View) progressFor(c *n.Context, turn domain.Turn) *runningProgress {
	p := v.runningProgress
	if p == nil || p.session != v.Model.SessionID || p.epoch != v.Model.ConnectionEpoch || p.turn != turn.ID {
		started := c.Now()
		if turn.StartedAt != nil && !turn.StartedAt.IsZero() {
			started = *turn.StartedAt
		}
		p = &runningProgress{session: v.Model.SessionID, epoch: v.Model.ConnectionEpoch, turn: turn.ID, started: started}
		v.runningProgress = p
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
		return
	}
	if activity.sending != "" {
		v.progressFor(c, turn)
		return
	}
	if h := v.steerFooterTransition(); h != nil && (h.tool != nil || h.reasoning != nil) && !h.toolOnly && h.turn == turn.ID {
		v.progressFor(c, turn)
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
		p.captionUntil = time.Time{}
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
		return
	}
	if reasoning != "" {
		p.handoff = nil
		v.runningReasoning, v.activityTurn = reasoning, turn.ID
	}
	if p.handoff == nil && previousGroup != "" && previousTurn == turn.ID && row.item.Kind == "assistant" {
		fadeAt := c.Now()
		if motion := v.toolMotions[previousGroup]; motion != nil {
			fadeAt = motion.start.Add(motion.duration)
		}
		// The outgoing group keeps the words it actually presented. The new
		// footer can resolve its own phase without retargeting that snapshot.
		if p.caption != "" {
			p.label = p.caption
		}
		p.pendingCaption = ""
		fromFold := v.toolMotions[previousGroup] == nil
		var originY, originX float32
		if fromFold {
			if r, ok := v.historyRowBounds[previousGroup]; ok {
				originY = r.Y
			}
			for _, r := range rows {
				if r.toolTitle && r.group == previousGroup {
					font := n.Font{Family: c.Theme().Font, Size: transcriptCaptionSize, Weight: 400}
					w, _ := n.ShapeText(fmt.Sprintf("%d 次工具调用", r.count), font, 0).Size()
					originX = w + toolSummaryGap
					break
				}
			}
		}
		p.handoff = &progressHandoff{group: previousGroup, fadeAt: fadeAt, originY: originY, originX: originX, fromLabel: p.label, fromFold: fromFold}
	}
	if p.handoff != nil {
		if c.Preferences().ReduceMotion {
			p.handoff.fadeAt = c.Now().Add(-progressFadeDuration - progressReclaimDuration)
		}
		if c.Now().Before(p.handoff.fadeAt.Add(progressFadeDuration + progressReclaimDuration)) {
			c.AnimationFrame()
		} else {
			p.handoff = nil
		}
	}
}

func elapsedActivityLabel(started, now time.Time) string {
	seconds := int64(max(time.Duration(0), now.Sub(started)) / time.Second)
	if seconds < 60 {
		return fmt.Sprintf("%d 秒", seconds)
	}
	return fmt.Sprintf("%d 分 %d 秒", seconds/60, seconds%60)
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
	since := *started
	font := n.Font{Family: c.Theme().Font, Size: transcriptCaptionSize, Weight: 400, Features: "tnum"}
	m := inlineFontMetrics("秒", font)
	width, _ := n.ShapeText("9999 分 59 秒", font, 0).Size()
	inset := float32(0)
	if compact {
		width, _ = n.ShapeText(elapsedActivityLabel(since, c.Now()), font, 0).Size()
		inset = 6
		width += inset
	}
	clock := n.RichText(c, n.Span{Text: "\uFFFC", ObjectWidth: width, ObjectHeight: m.ascent, ObjectDescent: m.descent}).Font(font.Family).FontSize(transcriptCaptionSize).FontFeatures("tnum").FixedLineHeight(20).TextColor(color).Label("运行时长")
	if compact {
		clock.Height(20).Shrink(0).SingleLine().Clip()
	}
	invalidate := c.Services().Invalidate
	var text string
	var layout *n.TextLayout
	clock.DrawObjects(func(p *n.Painter, _ int, r n.Rect) {
		now := p.Now()
		value := elapsedActivityLabel(since, now)
		if value != text {
			layout = n.ShapeText(value, font, 0)
			text = value
			if compact {
				actual, _ := layout.Size()
				if math.Abs(float64(actual+inset-width)) > .5 {
					invalidate()
				}
			}
		}
		p.TextLayout(layout, r.X+inset, r.Y+m.ascent-layout.Lines()[0].Ascent, color)
		elapsed := max(time.Duration(0), now.Sub(since))
		p.After(time.Second - elapsed%time.Second)
	})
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

func (v *View) runningStatusGlide(c *n.Context, t *n.Theme, turn domain.Turn, u, deltaX, deltaY float32, fromLabel string) {
	a := v.runningActivity(turn)
	if a.waiting && a.sending == "" {
		return
	}
	p := v.progressFor(c, turn)
	v.progressStatusWithGlide(c, t, a, p, true, u, deltaX, deltaY, fromLabel)
}

type progressLabelExtent struct {
	target, shown float32
	release       time.Time
}

func (v *View) progressStatus(c *n.Context, t *n.Theme, a runningActivity, p *runningProgress, immediate ...bool) {
	skipEntrance := len(immediate) > 0 && immediate[0]
	v.progressStatusWithGlide(c, t, a, p, skipEntrance, 1, 0, 0, "")
}

func (v *View) progressStatusWithGlide(c *n.Context, t *n.Theme, a runningActivity, p *runningProgress, skipEntrance bool, glideU, glideDeltaX, glideDeltaY float32, glideFromLabel string) {
	if a.sending != "" {
		a.label = a.sending
	} else if p != nil {
		a.label = p.activityCaption(c, a.label)
	}
	row := n.Row(c.Key("running-status")).Gap(6).AlignItems(n.Baseline)
	if !skipEntrance && (p == nil || p.handoff == nil) {
		row.Transition(fadeMotion(c, 120*time.Millisecond))
	}
	// Keep shimmer phase through the local receipt → authoritative turn
	// handoff. Elapsed time still comes only from the worker's timestamps.
	preparation := n.Local(row, "preparation-start", func() time.Time { return time.Time{} })
	phase := c.Now()
	if p == nil && preparation.IsZero() {
		*preparation = phase
	}
	if p != nil {
		phase = p.started
	}
	if !preparation.IsZero() {
		phase = *preparation
	}
	running := a.sending == "" && (p != nil || a.label == "进行中")
	color := t.TextMuted
	if running {
		color = t.Success
	}
	color = row.AnimateColor("status-color", color, motionAnimation(c, 180*time.Millisecond))
	gliding := glideU < 1 && (glideDeltaY > 0 || glideDeltaX > 0) && !c.Preferences().ReduceMotion
	row.Children(func() {
		e := n.EaseOut(glideU)
		dot := transcriptStatusDot(c.Key("dot"), a.label, n.Font{Family: t.Font, Size: transcriptCaptionSize, Weight: 400}, color, running, phase)
		if gliding {
			// Glide the single green dot smoothly from the outgoing indicator's
			// icon slot into this footer row's icon slot.
			dot.Transform(n.Translation(0, -glideDeltaY*(1-e)))
		}
		// One sweep crosses both the transitioning caption and the elapsed time.
		metadata := n.Row(c.Key("activity-metadata")).Gap(6).AlignItems(n.Baseline)
		if gliding {
			// Move the entire indicator (caption + clock) together from its
			// original position while crossfading the text during the glide.
			metadata.Transform(n.Translation(glideDeltaX*(1-e), -glideDeltaY*(1-e)))
		} else {
			shimmer(c, metadata, t.TextMuted, t.Text, phase)
		}
		metadata.Children(func() {
			var fh *indicatorHandoff
			var fhU float32 = 1
			handoffKey := ""
			if gliding && glideFromLabel != "" && glideFromLabel != a.label {
				fh = &indicatorHandoff{label: glideFromLabel}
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
