package ui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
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
	turn         string
	continuation markdown.RevealContinuation
	phase        replyPhase
	changedAt    time.Time
	revealAfter  time.Time
	recoveredAt  time.Time
	revealing    bool
	stopping     bool
	questions    conversationui.InlineQuestions
	mounts       int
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

// Only a mounted reveal can delay sidebar completion. A virtual row may
// disappear before it settles, and either pane can own the last reveal.
func (v *View) watchReplyReveal(stream *replyStream, settled func() bool) {
	if stream == nil {
		return
	}
	sid := v.Model.SessionID
	root := v.splitRoot()
	publish := func() {
		root.sessionRowSig(sid).animating.Set(root.sessionOutputAnimating(sid))
	}

	// DynamicOn builds the replacement before disposing the old row.
	stream.mounts++
	n.OnCleanup(func() {
		stream.mounts--
		if stream.mounts == 0 {
			stream.continuation = markdown.RevealContinuation{}
			if stream.revealing {
				stream.revealing = false
				publish()
			}
		}
	})
	first := true
	n.Watch(settled, func(done, _ bool) {
		wasRevealing := stream.revealing
		stream.revealing = !done
		if wasRevealing || !done {
			publish()
		}
		if done && !first {
			v.bump(v.transcriptRev(sid))
		}
		first = false
	})
}

func (s *replyStream) claimCardEntrance(slotKey string) bool {
	if s == nil {
		return false
	}
	if s.seenCards == nil {
		s.seenCards = map[string]bool{}
	}
	if s.seenCards[slotKey] {
		return false
	}
	s.seenCards[slotKey] = true
	return s.live()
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
	device, session, thread, generation string
}

func (v *View) restoreProcessText(items []domain.Item) {
	for i := range items {
		item := &items[i]
		if domain.ReasoningSummary(*item) {
			entry := v.reasoningStreamEntry(item.ID)
			entry.presented = conversationui.ReasoningSummaryText(*item)
			entry.fresh = entry.presented == ""
			continue
		}
		s := v.replyStreams[item.ID]
		if s == nil || s.mounts != 0 {
			continue
		}
		s.phase, s.revealing = replyHistorical, false
		s.presentedLen = len(s.text)
		s.revealAfter, s.recoveredAt = time.Time{}, time.Time{}
	}
}

func (v *View) syncReplyStreams(detail domain.SessionDetail) {
	m := v.Model
	v.replyFrame++
	source := replyHistorySource{m.Snapshot.DeviceID, m.SessionID, historySessionSource(m, m.SessionID, detail), m.Snapshot.Generation}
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
	prior := v.replyStreams
	reset := v.replyStreams == nil || sourceChanged || reconnected || opening || v.historyBaseline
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
		if v.reduceMotion {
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
		// A transport epoch can change twice during a single reveal. Only
		// continue a mounted reply on the same worker, thread and turn.
		if reset && !sourceChanged && !opening && !v.reduceMotion && item.TurnID != "" {
			if old := prior[item.ID]; old != nil && old.turn == item.TurnID && old.mounts > 0 &&
				old.revealing && strings.HasPrefix(item.Text, old.text) {
				stream = old
				v.replyStreams[item.ID] = old
			}
		}
		// The mounted Markdown view keeps its reveal policy across Final.
		// Keep late text instant after the local Stop receipt is retired.
		stopping := v.stoppingTurn(item.TurnID) || interrupted[item.TurnID]
		if stopping || stream != nil && stream.stopping {
			if stream == nil {
				stream = &replyStream{}
				v.replyStreams[item.ID] = stream
			}
			// Apply buffered and late output without starting a new reveal on
			// an interrupted reply. A rejected stop can stream subsequent data.
			stream.text, stream.phase, stream.revealing = item.Text, replyHistorical, false
			stream.revealAfter = time.Time{}
			stream.continuation = markdown.RevealContinuation{}
			stream.stopping = stopping
			continue
		}
		if stream == nil {
			recovered := catchupAfter > 0 && item.Order > catchupAfter && item.Kind == "assistant" && item.Final && item.Text != ""
			live := !reset && !recovered && !(item.Final && item.Order > 0 && item.Order < previousOrder)
			if item.Kind == "request_result" && ((item.Order > 0 && item.Order <= previousOrder) || (catchupAfter > 0 && item.Order > catchupAfter)) {
				live = false
			}
			stream = &replyStream{text: item.Text, turn: item.TurnID, phase: replyPhaseFor(live, live), changedAt: v.frameTime, revealing: live && !v.reduceMotion && item.Text != ""}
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
			if stream.mounts == 0 {
				stream.revealing = stream.live() && !v.reduceMotion && item.Text != ""
			}
		}
		if item.Kind == "assistant" {
			stream.questions.Observe(len(item.Questions) > 0, !reset && !v.reduceMotion && m.Connected && (stream.mounts > 0 || stream.fresh()))
		}
		if item.Kind == "request_result" && stream.live() {
			receiptUntil = stream.changedAt.Add(receiptEntranceDuration)
		}
	}
}

type replyMountKey struct{}

// Source titles share Markdown's reveal clock, but remain literal metadata.
func (v *View) requestSourceLabel(t *n.Theme, label string, stream *replyStream) {
	root := n.Column().Key("source-label").Style(style.MinHeight(20))
	options := markdown.Options{
		ShareSelection: true,
		Theme:          &markdown.Theme{Font: "system-ui", FontSize: transcriptCaptionSize, LineHeight: 20.0 / transcriptCaptionSize, Text: t.TextMuted},
		Reveal:         &markdown.Reveal{Unit: markdown.ByCharacter, Fade: 180 * time.Millisecond, Smooth: true},
	}
	fresh := stream != nil && stream.live() && stream.fresh()
	if v.reduceMotion || stream == nil || !stream.live() {
		options.Reveal = &markdown.Reveal{Unit: markdown.AtOnce, Fade: -1}
	}
	if stream != nil {
		stream.mount()
	}
	var literal strings.Builder
	for _, ch := range label {
		if strings.ContainsRune("\\`*_{}[]()#+-.!<>|~&", ch) {
			literal.WriteByte('\\')
		}
		literal.WriteRune(ch)
	}
	root.Children(func() {
		var md *markdown.ViewElement
		if fresh {
			md = markdown.Stream(literal.String(), false, &options)
		} else {
			md = markdown.View(literal.String(), &options)
		}
		md.Key("text")
		v.watchReplyReveal(stream, md.Revealed().Get)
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

func (v *View) assistantReply(item domain.Item) {
	c := n.Current()
	t := n.Untrack(c.Theme)
	if item.PlanProposal != nil {
		v.proposedPlanCard(t, item)
		return
	}
	if len(item.Questions) > 0 && assistantQuestionPreamble(item) == "" && len(item.Parts) == 0 && len(item.Attachments) == 0 {
		v.asyncQuestionMessage(t, item)
		return
	}
	sid := v.Model.SessionID
	root := n.Column().Key(item.ID).Style(style.Width(style.Fill), style.Overflow(style.Clip))
	stream := v.replyStreams[item.ID]
	// Receive all deltas normally, but let the preceding receipt finish its
	// entrance before mounting Markdown and starting its own reveal clock.
	if stream != nil && stream.live() && !v.reduceMotion && c.Now().Before(stream.revealAfter) {
		readySig := n.NewSignal(false)
		v.watchReplyReveal(stream, readySig.Get)
		cancel := c.After(stream.revealAfter.Sub(c.Now()), func() { readySig.Set(true) })
		n.OnCleanup(cancel)
		root.Children(func() {
			n.Show(readySig.Get, func() {
				cur := item
				for _, cand := range v.Model.Details[sid].Items {
					if cand.ID == item.ID {
						cur = cand
						break
					}
				}
				v.assistantReply(cur)
			})
		})
		return
	}
	initialShown := 0
	live := false
	// A completed row remounted by the virtual list has no incoming
	// deltas. Let it contribute its full layout to the reader's anchor.
	canGrow := !item.Final || (stream != nil && stream.fresh())
	if stream != nil {
		live = stream.live()
		if !live {
			initialShown = len(item.Text)
		} else if !stream.fresh() {
			// Remounting an already-live virtualized row keeps markdown.Stream
			// with its already-shown prefix seeded, avoiding a block alpha flash.
			initialShown = stream.presentedLen
			if initialShown <= 0 {
				initialShown = len(item.Text)
			}
		}
		stream.mount()
	}
	opts := cloneMarkdownOptions(&v.md)
	opts.Reveal = &markdown.Reveal{Unit: markdown.ByCharacter, Fade: 180 * time.Millisecond, Smooth: true, InitialShown: initialShown}
	if v.reduceMotion || stream == nil || stream.stopping || (!live && item.Final) {
		opts.Reveal = &markdown.Reveal{Unit: markdown.AtOnce, Fade: -1}
	}
	initOpacity := float32(1)
	var recoveredAt time.Time
	if stream != nil && !stream.recoveredAt.IsZero() {
		elapsed := c.Now().Sub(stream.recoveredAt)
		if v.reduceMotion || elapsed >= recoveredReplyFade {
			stream.recoveredAt = time.Time{}
		} else {
			initOpacity = .25 + .75*n.EaseOut(max(0, float32(elapsed)/float32(recoveredReplyFade)))
			recoveredAt = stream.recoveredAt
		}
	}
	opacitySig := n.NewSignal(initOpacity)
	if !recoveredAt.IsZero() {
		n.OnFrame(func(f n.Frame) bool {
			el := f.Now.Sub(recoveredAt)
			if el >= recoveredReplyFade {
				stream.recoveredAt = time.Time{}
				opacitySig.Set(1)
				return false
			}
			opacitySig.Set(.25 + .75*n.EaseOut(max(0, float32(el)/float32(recoveredReplyFade))))
			return true
		})
	}
	list := v.lists[sid]
	detail := v.Model.Details[sid]
	text := item.Text
	if len(item.Questions) > 0 {
		text = assistantQuestionPreamble(item)
	}
	if !n.Untrack(v.loadingBlocksComposer) {
		harnessKind := v.Model.Readiness.HarnessKind(detail.Session.HarnessID)
		body, regional := conversationui.SplitRegionalAccessWarning(item)
		if !regional {
			body, _, _ = conversationui.SplitAntigravityQuotaWarning(harnessKind, item)
		}
		if body != item.Text {
			if _, warning := conversationui.ComposerWarning(detail, v.Model.UsageLimitForSession(sid, c.Now()), harnessKind); item.ID == warning {
				text = body
			}
		}
	}
	streamSig := v.streamItemSig(streamItemKey(sid, item.ID))
	useLiveSig := text == item.Text
	if useLiveSig && ((streamSig.text.Peek() != item.Text && item.Text != "") || streamSig.done.Peek() != item.Final) {
		type streamState struct {
			text string
			done bool
		}
		target := streamState{text: item.Text, done: item.Final}
		n.Watch(func() streamState { return target }, func(next, _ streamState) {
			if streamSig.text.Peek() != next.text && next.text != "" {
				streamSig.text.Set(next.text)
			}
			if streamSig.done.Peek() != next.done {
				streamSig.done.Set(next.done)
			}
		})
	}
	opts.DecorateRange = func() *markdown.RangeDecoration {
		_ = v.signals().findRev.Get()
		cur := text
		if useLiveSig {
			cur = streamSig.text.Peek()
		}
		return v.findDecorationFor(item, cur, c.Theme().Dark)
	}
	isLive := func() bool {
		if useLiveSig {
			_ = streamSig.text.Get()
			_ = streamSig.done.Get()
		}
		return canGrow && stream != nil && stream.live()
	}
	replySizeFn := func() float32 { return float32(v.signals().appearanceSig.Get().ReplySize) }
	var childDelta float32
	entering := live && list != nil && list.process.StreamingAnswer(&item) && v.toolArrivals.motions[item.ID] != nil && stream.mounts == 0
	ch := conversationui.StreamingReplyHeight(root, isLive, entering, func() {
		if v.markdownImages != nil {
			v.bindMarkdownImageCard(&opts, detail.Session)
		}
		var extraDelta float32
		mdDelta := v.markdownHeightDelta(func() {
			blocks, trailingLinks, hasInPlaceArtideck := v.splitArtideckReplyBlocks(sid, text, item.Final)
			renderSingleMD := !hasInPlaceArtideck && (text != "" || (text == item.Text && len(item.Parts) == 0 && len(item.Attachments) == 0 && len(item.Questions) == 0))
			if hasInPlaceArtideck || renderSingleMD {
				// Keep the same container ("reply-blocks") and stable segment keys ("body:<offset>")
				// from the very first frame so promoting a standalone Artideck link never remounts
				// preceding prose.
				n.Column().Key("reply-blocks").Style(style.Width(style.Fill), style.Gap(artideckReplyCardGap)).Children(func() {
					if hasInPlaceArtideck {
						if stream != nil {
							stream.presentedLen = len(item.Text)
						}
						for bi, blk := range blocks {
							if blk.Link != nil {
								slotKey := item.ID + ":" + app.ArtideckLinkKey(*blk.Link)
								v.artideckCardSlot(t, sid, slotKey, *blk.Link, stream.claimCardEntrance(slotKey))
								continue
							}
							segMD := cloneMarkdownOptions(&opts)
							blkText := blk.Markdown
							if text == item.Text {
								v.bindInteractive(&segMD, detail, item, blk.StartOffset, func() (string, bool) { return blkText, item.Final })
							}
							segMD.DecorateRange = func() *markdown.RangeDecoration {
								_ = v.signals().findRev.Get()
								return v.findDecorationFor(item, blkText, c.Theme().Dark)
							}
							if segMD.Reveal != nil && initialShown > 0 {
								rel := min(max(0, initialShown-blk.StartOffset), len(blkText))
								rev := *segMD.Reveal
								rev.InitialShown = rel
								segMD.Reveal = &rev
							}
							segKey := fmt.Sprintf("body:%d", blk.StartOffset)
							isLastBlock := bi == len(blocks)-1
							var md *markdown.ViewElement
							if isLastBlock {
								md = markdown.Stream(blkText, item.Final, &segMD)
								v.watchReplyReveal(stream, md.Revealed().Get)
							} else {
								md = markdown.View(blkText, &segMD)
							}
							md.Key(segKey).Style(style.Width(style.Fill), style.FontSize(replySizeFn), style.Opacity(opacitySig.Get))
						}
						return
					}
					if useLiveSig {
						v.bindInteractive(&opts, detail, item, 0, func() (string, bool) { return streamSig.text.Get(), streamSig.done.Get() })
					}
					// Deltas bypass the row builder. Resume at the actual Markdown
					// cursor, even when a following tool replaces the row mid-reveal.
					if stream != nil {
						if !stream.stopping && !v.reduceMotion {
							opts.Continuation = &stream.continuation
						}
						opts.OnRevealProgress = func(shown int) { stream.presentedLen = shown }
					}
					var md *markdown.ViewElement
					if useLiveSig {
						// A final payload needs one streaming frame only when it
						// still has unseen text to reveal.
						doneSource := func() bool { return streamSig.done.Get() }
						if live && !v.reduceMotion && streamSig.done.Peek() && initialShown < len(item.Text) {
							holdDone := n.NewSignal(true)
							n.OnFrame(func(_ n.Frame) bool {
								holdDone.Set(false)
								return false
							})
							doneSource = func() bool {
								if holdDone.Get() {
									return false
								}
								return streamSig.done.Get()
							}
						}
						md = markdown.Stream(streamSig.text, doneSource, &opts)
					} else {
						md = markdown.Stream(text, item.Final, &opts)
					}
					md.Key("body:0").Style(style.Width(style.Fill), style.FontSize(replySizeFn), style.Opacity(opacitySig.Get))
					v.watchReplyReveal(stream, md.Revealed().Get)
				})
			}
			if len(item.Parts) > 0 {
				n.Column().Key("assistant-parts").Style(style.Width(style.Fill), style.Gap(6), style.Padding(6, 0, 0, 0)).Children(func() {
					for i, part := range item.Parts {
						extraDelta += v.richContentPart(t, part, item, i, false, false, false)
					}
				})
			}
			if len(item.Attachments) > 0 {
				n.Column().Key("assistant-attachments").Style(style.Width(style.Fill), style.Gap(6), style.Padding(6, 0, 0, 0)).Children(func() {
					for _, att := range item.Attachments {
						if strings.HasPrefix(att.MIME, "image/") {
							extraDelta += v.outputImage(t, att)
						} else {
							v.outputFile(t, att)
						}
					}
				})
			}
			if item.Truncated {
				n.Text("内容过长，已截断显示").Key("truncated").Style(style.Padding(4, 0, 0, 0), style.FontSize(transcriptCaptionSize), style.FixedLineHeight(18), style.TextColor(style.Palette.TextMuted))
			}
			if len(item.Questions) > 0 {
				n.Column().Key("assistant-questions").Style(style.Width(style.Fill), style.Padding(8, 0, 0, 0)).Children(func() {
					v.asyncQuestionMessage(t, item)
				})
			}
			if len(trailingLinks) > 0 {
				v.artideckTrailingCards(t, sid, item.ID, trailingLinks, stream)
			}
		})
		childDelta = mdDelta + extraDelta
	})
	ch.OnDelta(func(delta float32) {
		// This movement is already animated. Rebase this layout only so the
		// next streamed text can still glide without another transcript sync.
		if list != nil && list.el != nil && delta != 0 {
			list.el.ResetFollowBaseline()
		}
	})
	// A live reply can gain a card, attachment, or notice on remount.
	// Let its layout own that first height change (including spacing).
	// Existing follow lag still drains, but don't add a second glide.
	hasExtras := len(item.Questions) > 0 || len(item.Parts) > 0 || len(item.Attachments) > 0 || item.Truncated
	if list != nil && (childDelta != 0 || live && hasExtras) {
		list.ClearFollowAnimation()
	}
}

// Markdown embeds may already animate their real height. Pass their current
// movement through the enclosing reply/tool clip on the same frame.
func (v *View) markdownHeightDelta(build func()) float32 {
	if v.mermaid != nil {
		v.mermaid.heightDelta = 0
	}
	build()
	if v.mermaid != nil {
		return v.mermaid.heightDelta
	}
	return 0
}

func (v *View) visibleOutputAnimating() bool {
	if v.devices || v.reduceMotion || v.replySource.session != v.Model.SessionID {
		return false
	}
	for _, stream := range v.replyStreams {
		if stream.mounts > 0 && stream.revealing {
			return true
		}
	}
	return false
}

func cloneMarkdownOptions(src *markdown.Options) markdown.Options {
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
		OnRevealProgress:   src.OnRevealProgress,
		ShareSelection:     src.ShareSelection,
	}
}
