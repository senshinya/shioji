package ui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	n "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"shioji/internal/app"
	"shioji/internal/conversationui"
	"shioji/internal/domain"
)

// This is presentation state for the visible session, never persisted history.
// Native Markdown owns the reveal clock and buffered tail; this only separates
// live additions from opening/recovering history and remounting virtual rows.
type replyStream struct {
	text         string
	phase        replyPhase
	changedAt    time.Time
	revealAfter  time.Time
	recoveredAt  time.Time
	revealing    bool
	stopping     bool
	seen         uint64
	presentedLen int
	seenCards    map[string]bool
}

// A replacement can arrive before the row's first mount. Retain that fact
// separately from history so a later prefix update preserves the old behavior.
type replyPhase uint8

const (
	replyHistorical replyPhase = iota
	replyFresh
	replyLive
	replyReplacedFresh
)

func replyPhaseFor(live, fresh bool) replyPhase {
	if live {
		if fresh {
			return replyFresh
		}
		return replyLive
	}
	if fresh {
		return replyReplacedFresh
	}
	return replyHistorical
}
func (s *replyStream) live() bool          { return s.phase == replyFresh || s.phase == replyLive }
func (s *replyStream) fresh() bool         { return s.phase == replyFresh || s.phase == replyReplacedFresh }
func (s *replyStream) mount()              { s.phase = replyPhaseFor(s.live(), false) }
func (s *replyStream) replace(prefix bool) { s.phase = replyPhaseFor(prefix, s.fresh()) }
func (s *replyStream) claimCardEntrance(slotKey string) bool {
	if s == nil || !s.live() {
		return false
	}
	if s.seenCards == nil {
		s.seenCards = map[string]bool{}
	}
	if s.seenCards[slotKey] {
		return false
	}
	s.seenCards[slotKey] = true
	return true
}

type reasoningStreamEntry struct {
	fresh           bool
	wasLive         bool
	collapsedByUser bool
	presented       string
}

func (v *View) reasoningStreamEntry(key string) *reasoningStreamEntry {
	if v.reasoningStreams == nil {
		v.reasoningStreams = make(map[string]*reasoningStreamEntry)
	}
	entry := v.reasoningStreams[key]
	if entry == nil {
		entry = &reasoningStreamEntry{}
		v.reasoningStreams[key] = entry
	}
	return entry
}

const (
	receiptEntranceDuration = 200 * time.Millisecond
	recoveredReplyFade      = 180 * time.Millisecond
)

type replyHistorySource struct {
	device, session, thread string
}

func (v *View) syncReplyStreams(detail domain.SessionDetail) {
	m := v.Model
	v.replyFrame++
	source := replyHistorySource{m.Snapshot.DeviceID, m.SessionID, historySessionSource(m, m.SessionID, detail)}
	sourceChanged := v.replySource != source
	opening := m.FoldToolHistory[m.SessionID] && detail.Session.ID != ""
	reconnected := v.replyEpoch != m.ConnectionEpoch
	if sourceChanged || opening || v.reduceMotion {
		v.replyCatchupAfter = 0
	} else if (reconnected || !m.Connected) && v.replyCatchupAfter == 0 {
		v.replyCatchupAfter = v.replyLatestOrder
	}
	// The connection can settle before its history page returns. Keep the
	// previous tail until we can tell which completed replies were recovered.
	var catchupAfter int64
	read := m.HistoryReads[m.SessionID]
	if v.replyCatchupAfter > 0 && m.Connected && m.ConnectionPhase == app.ConnectionIdle &&
		detail.HasLoadedHistory() && (detail.History == nil || !detail.History.Invalidated) && (read == nil || !read.Pending) {
		if slices.ContainsFunc(detail.Items, func(item domain.Item) bool {
			return item.Order > 0 && item.Order <= v.replyCatchupAfter &&
				(detail.History == nil || item.Order >= detail.History.First)
		}) {
			catchupAfter = v.replyCatchupAfter
		}
		v.replyCatchupAfter = 0
	}
	reset := v.replyStreams == nil || sourceChanged || reconnected || opening
	if reset {
		v.replySource, v.replyEpoch = source, m.ConnectionEpoch
		v.replyStreams = make(map[string]*replyStream)
		v.reasoningStreams = make(map[string]*reasoningStreamEntry)
		v.activityPatches = nil
		v.replyLatestOrder = 0
	}
	for id, stream := range v.replyStreams {
		if v.itemHeldBySteer(id) && !v.reduceMotion {
			// Keep held post-steer replies ready to reveal when the steer handoff releases them.
			if stream.fresh() && stream.live() {
				stream.changedAt = v.frameTime
			}
			continue
		}
		// An unmounted virtual row has no animation to wait for.
		if stream.seen+1 != v.replyFrame || v.reduceMotion {
			stream.revealing = false
		}
	}
	previousOrder := v.replyLatestOrder
	var receiptUntil time.Time
	var interrupted map[string]bool
	for _, turn := range detail.Turns {
		if turn.Status == domain.ExecutionInterrupted {
			if interrupted == nil {
				interrupted = make(map[string]bool)
			}
			interrupted[turn.ID] = true
		}
	}
	for _, item := range detail.Items {
		v.replyLatestOrder = max(v.replyLatestOrder, item.Order)
		if domain.ReasoningSummary(item) {
			if _, known := v.reasoningStreams[item.ID]; !known {
				empty := conversationui.ReasoningSummaryText(item) == ""
				v.reasoningStreams[item.ID] = &reasoningStreamEntry{fresh: !reset || empty}
			}
			continue
		}
		if item.Kind != "assistant" && item.Kind != "request" && item.Kind != "request_result" {
			continue
		}
		stream := v.replyStreams[item.ID]
		stopping := v.stoppingTurn(item.TurnID)
		if stopping || interrupted[item.TurnID] || stream != nil && stream.stopping {
			if stream == nil {
				stream = &replyStream{}
				v.replyStreams[item.ID] = stream
			}
			// Apply buffered and late output without starting a new reveal on
			// an interrupted reply. A rejected stop can stream subsequent data.
			stream.text, stream.phase, stream.revealing = item.Text, replyHistorical, false
			stream.revealAfter = time.Time{}
			stream.stopping = stopping
			continue
		}
		if stream == nil {
			recovered := catchupAfter > 0 && item.Order > catchupAfter && item.Kind == "assistant" && item.Final && item.Text != ""
			live := !reset && !recovered
			if item.Kind == "request_result" && ((item.Order > 0 && item.Order <= previousOrder) || (catchupAfter > 0 && item.Order > catchupAfter)) {
				live = false
			}
			stream = &replyStream{text: item.Text, phase: replyPhaseFor(live, live), changedAt: v.frameTime, revealing: live && !v.reduceMotion && item.Text != ""}
			if recovered {
				stream.recoveredAt = v.frameTime
			}
			if item.Kind == "assistant" && live && v.frameTime.Before(receiptUntil) {
				stream.revealAfter = receiptUntil
			}
			v.replyStreams[item.ID] = stream
		} else if stream.text != item.Text {
			stream.replace(strings.HasPrefix(item.Text, stream.text))
			stream.text, stream.changedAt = item.Text, v.frameTime
			stream.revealing = stream.live() && !v.reduceMotion && item.Text != ""
		}
		if item.Kind == "request_result" && stream.live() {
			receiptUntil = stream.changedAt.Add(receiptEntranceDuration)
		}
	}
}

type replyMountKey struct{}

// Source titles share Markdown's reveal clock, but remain literal metadata.
func (v *View) requestSourceLabel(c *n.Context, t *n.Theme, label string, stream *replyStream) {
	root := n.Column(c.Key("source-label")).MinHeight(20)
	options := n.Local(root, "markdown", func() markdown.Options { return markdown.Options{ShareSelection: true} })
	options.Theme = &markdown.Theme{Font: "system-ui", FontSize: transcriptCaptionSize, LineHeight: 20.0 / transcriptCaptionSize, Text: t.TextMuted}
	options.Reveal = &markdown.Reveal{Unit: markdown.ByCharacter, Fade: 180 * time.Millisecond, Smooth: true}
	fresh := stream != nil && stream.live() && stream.fresh()
	if v.reduceMotion || stream == nil || !stream.live() {
		options.Reveal = &markdown.Reveal{Unit: markdown.AtOnce, Fade: -1}
	}
	options.OnRevealState = nil
	if stream != nil {
		stream.mount()
		stream.seen = v.replyFrame
		options.OnRevealState = func(active bool) {
			if stream.revealing != active {
				stream.revealing = active
				c.AnimationFrame()
			}
		}
	}
	var literal strings.Builder
	for _, ch := range label {
		if strings.ContainsRune("\\`*_{}[]()#+-.!<>|~&", ch) {
			literal.WriteByte('\\')
		}
		literal.WriteRune(ch)
	}
	root.Children(func() {
		if fresh {
			markdown.Stream(c.Key("text"), literal.String(), options)
		} else {
			markdown.View(c.Key("text"), literal.String(), options)
		}
	})
}

func assistantQuestionPreamble(item domain.Item) string {
	text := strings.TrimSpace(item.Text)
	if text == "" || len(item.Questions) == 0 {
		return text
	}
	qText := strings.TrimSpace(item.Questions[0].Text)
	if qText != "" {
		if idx := strings.Index(text, qText); idx >= 0 {
			return strings.TrimSpace(text[:idx])
		}
	}
	return text
}

func (v *View) assistantReply(c *n.Context, item domain.Item) {
	if item.PlanProposal != nil {
		v.proposedPlanCard(c, c.Theme(), item)
		return
	}
	if len(item.Questions) > 0 && assistantQuestionPreamble(item) == "" && len(item.Parts) == 0 && len(item.Attachments) == 0 {
		v.asyncQuestionMessage(c, c.Theme(), item)
		return
	}
	t := c.Theme()
	root := n.Column(c.Key(item.ID)).FillWidth().Clip()
	v.observeQuoteSelection(root, item, "reply")
	stream := v.replyStreams[item.ID]
	// Receive all deltas normally, but let the preceding receipt finish its
	// entrance before mounting Markdown and starting its own reveal clock.
	if stream != nil && stream.live() && !v.reduceMotion && c.Now().Before(stream.revealAfter) {
		stream.seen, stream.revealing = v.replyFrame, true
		c.After(stream.revealAfter.Sub(c.Now()))
		return
	}
	initialized := n.Local(root, replyMountKey{}, func() bool { return false })
	streaming := false
	initialShown := 0
	if stream != nil {
		// The final payload can append text too. Feed that frame through Stream
		// before View takes over and lets Markdown drain the buffered tail.
		streaming = stream.live() && (!item.Final || stream.changedAt.Equal(v.frameTime) || stream.fresh() && !stream.revealAfter.IsZero())
		if !*initialized && !stream.fresh() && streaming {
			// Remounting an already-live virtualized row keeps markdown.Stream
			// from Frame 1 with its already-shown prefix seeded, avoiding a
			// View->Stream swap and block alpha flash on Frame 2.
			initialShown = stream.presentedLen
			if initialShown <= 0 {
				initialShown = len(item.Text)
			}
		}
		stream.mount()
		if len(item.Text) > stream.presentedLen {
			stream.presentedLen = len(item.Text)
		}
	}
	*initialized = true
	v.md.OnRevealState = nil
	if stream != nil {
		stream.seen = v.replyFrame
		v.md.OnRevealState = func(active bool) {
			if stream.revealing != active {
				stream.revealing = active
				c.AnimationFrame()
			}
		}
	}
	v.md.Reveal = &markdown.Reveal{Unit: markdown.ByCharacter, Fade: 180 * time.Millisecond, Smooth: true, InitialShown: initialShown}
	if v.reduceMotion || stream == nil || !stream.live() {
		v.md.Reveal = &markdown.Reveal{Unit: markdown.AtOnce, Fade: -1}
	}
	opacity := float32(1)
	if stream != nil && !stream.recoveredAt.IsZero() {
		elapsed := c.Now().Sub(stream.recoveredAt)
		if v.reduceMotion || elapsed >= recoveredReplyFade {
			stream.recoveredAt = time.Time{}
		} else {
			opacity = .25 + .75*n.EaseOut(max(0, float32(elapsed)/float32(recoveredReplyFade)))
			c.AnimationFrame()
		}
	}
	list := v.lists[v.Model.SessionID]
	scrollable := conversationui.TranscriptScrollable(list)
	var heightAnimation *n.Animation
	if stream != nil && stream.live() && (!scrollable || conversationui.ContentHeightPending(root)) {
		// Before the transcript overflows its viewport, ListState.FollowAnimation
		// cannot glide rows below a growing reply (such as the live progress row).
		// Use a velocity-preserving spring rather than EaseOut; once scrollable,
		// keep any active height spring converging smoothly before handing off
		// to natural flow so buffered height never snaps in a single frame.
		heightAnimation = &conversationFollowAnimation
	}
	detail := v.Model.Details[v.Model.SessionID]
	text := item.Text
	if len(item.Questions) > 0 {
		text = assistantQuestionPreamble(item)
	}
	if !v.loadingBlocksComposer() {
		harnessKind := v.Model.Readiness.HarnessKind(detail.Session.HarnessID)
		body, regional := conversationui.SplitRegionalAccessWarning(item)
		if !regional {
			body, _, _ = conversationui.SplitAntigravityQuotaWarning(harnessKind, item)
		}
		if body != item.Text {
			if _, warning := conversationui.ComposerWarning(detail, v.Model.UsageLimitForSession(v.Model.SessionID, c.Now()), harnessKind); item.ID == warning {
				text = body
			}
		}
	}
	v.md.DecorateRange = v.findDecorationFor(item, text, t.Dark)
	var childDelta float32
	heightDelta := conversationui.AnimatedContentHeightWith(c, root, true, true, heightAnimation, func() float32 {
		var extraDelta float32
		mdDelta := v.markdownHeightDelta(func() {
			blocks, trailingLinks, hasInPlaceArtideck := v.splitArtideckReplyBlocks(v.Model.SessionID, text, item.Final)
			renderSingleMD := !hasInPlaceArtideck && (text != "" || (text == item.Text && len(item.Parts) == 0 && len(item.Attachments) == 0 && len(item.Questions) == 0))
			if hasInPlaceArtideck || renderSingleMD {
				// Keep the same container ("reply-blocks") and stable segment keys ("body:<offset>")
				// from the very first frame so promoting a standalone Artideck link never remounts
				// preceding prose.
				n.Column(c.Key("reply-blocks")).FillWidth().Gap(artideckReplyCardGap).Children(func() {
					if hasInPlaceArtideck {
						for bi, blk := range blocks {
							if blk.Link != nil {
								slotKey := item.ID + ":" + app.ArtideckLinkKey(*blk.Link)
								v.artideckCardSlot(c, t, v.Model.SessionID, slotKey, *blk.Link, stream.claimCardEntrance(slotKey))
								continue
							}
							segMD := v.md
							segMD.DecorateRange = v.findDecorationFor(item, blk.Markdown, t.Dark)
							if segMD.Reveal != nil && initialShown > 0 {
								rel := min(max(0, initialShown-blk.StartOffset), len(blk.Markdown))
								rev := *segMD.Reveal
								rev.InitialShown = rel
								segMD.Reveal = &rev
							}
							segKey := fmt.Sprintf("body:%d", blk.StartOffset)
							isLastBlock := bi == len(blocks)-1
							if streaming && isLastBlock {
								markdown.Stream(c.Key(segKey), blk.Markdown, &segMD).FillWidth().FontSize(float32(v.Model.Preferences.ReplySize))
							} else {
								markdown.View(c.Key(segKey), blk.Markdown, &segMD).FillWidth().FontSize(float32(v.Model.Preferences.ReplySize)).Opacity(opacity)
							}
						}
						return
					}
					if streaming {
						markdown.Stream(c.Key("body:0"), text, &v.md).FillWidth().FontSize(float32(v.Model.Preferences.ReplySize))
					} else {
						markdown.View(c.Key("body:0"), text, &v.md).FillWidth().FontSize(float32(v.Model.Preferences.ReplySize)).Opacity(opacity)
					}
				})
			} else if v.md.OnRevealState != nil {
				v.md.OnRevealState(false)
			}
			if len(item.Parts) > 0 {
				n.Column(c.Key("assistant-parts")).FillWidth().Gap(6).Padding(6, 0, 0, 0).Children(func() {
					for i, part := range item.Parts {
						extraDelta += v.richContentPart(c.Key(resultPartKey(part, i)), t, part, item, i, false, false, false)
					}
				})
			}
			if len(item.Attachments) > 0 {
				n.Column(c.Key("assistant-attachments")).FillWidth().Gap(6).Padding(6, 0, 0, 0).Children(func() {
					for _, att := range item.Attachments {
						if strings.HasPrefix(att.MIME, "image/") {
							extraDelta += v.outputImage(c.Key("att:"+att.ID), t, att)
						} else {
							v.outputFile(c.Key("att:"+att.ID), t, att)
						}
					}
				})
			}
			if item.Truncated {
				n.Text(c.Key("truncated"), "内容过长，已截断显示").Padding(4, 0, 0, 0).FontSize(transcriptCaptionSize).FixedLineHeight(18).TextColor(t.TextMuted)
			}
			if len(item.Questions) > 0 {
				n.Column(c.Key("assistant-questions")).FillWidth().Padding(8, 0, 0, 0).Children(func() {
					v.asyncQuestionMessage(c, t, item)
				})
			}
			if len(trailingLinks) > 0 {
				v.artideckTrailingCards(c, t, v.Model.SessionID, item.ID, trailingLinks, stream)
			}
		})
		childDelta = mdDelta + extraDelta
		return childDelta
	})
	// Only embedded media (images/Mermaid) or a still-converging post-overflow
	// height spring suppress adding new ListState.FollowAnimation lag on top
	// of the already-animated row height.
	if list != nil && (childDelta != 0 || (scrollable && heightAnimation != nil && heightDelta != 0)) {
		list.FollowAnimation = nil
	}
}

// Markdown embeds may already animate their real height. Pass their current
// movement through the enclosing reply/tool clip on the same frame.
func (v *View) markdownHeightDelta(build func()) float32 {
	if v.mermaid != nil {
		v.mermaid.heightDelta = 0
	}
	if v.markdownImages != nil {
		v.markdownImages.heightDelta = 0
	}
	build()
	delta := float32(0)
	if v.markdownImages != nil {
		delta += v.markdownImages.heightDelta
	}
	if v.mermaid != nil {
		delta += v.mermaid.heightDelta
	}
	return delta
}

func (v *View) visibleOutputAnimating() bool {
	if v.devices || v.reduceMotion || v.replySource.session != v.Model.SessionID {
		return false
	}
	for _, stream := range v.replyStreams {
		if stream.revealing {
			return true
		}
	}
	return false
}
