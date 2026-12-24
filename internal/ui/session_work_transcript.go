package ui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"shioji/internal/app"
	"shioji/internal/conversationui"
	"shioji/internal/domain"
)

type childTranscriptRow struct {
	key           string
	item          domain.Item
	group         string
	count         int
	toolParent    string
	toolTitle     bool
	toolTitleInfo *conversationui.ToolTitleInfo
	toolStatus    bool
	liveStatus    bool
	liveGroup     bool
	toolReveal    float32
	opacity       float32
	toolResult    string
}

func childWorkReplyFooters(items []domain.Item) (map[string]string, string) {
	footers := make(map[string]string)
	var turn, lastID, overallLastID string
	var parts []string
	finish := func() {
		if lastID != "" {
			footers[lastID] = strings.Join(parts, "\n\n")
			overallLastID = lastID
		}
		lastID = ""
		parts = parts[:0]
	}
	for _, item := range items {
		if item.Kind == "user" || item.Kind == "command" || turn != "" && item.TurnID != "" && turn != item.TurnID {
			finish()
		}
		if item.TurnID != "" {
			turn = item.TurnID
		}
		if item.Kind == "assistant" && item.Final && strings.TrimSpace(item.Text) != "" && !domain.HistorySpacer(item) {
			lastID = item.ID
			parts = append(parts, item.Text)
		}
	}
	finish()
	return footers, overallLastID
}

func (v *View) projectChildWorkRows(w domain.WorkActivity, u *workDetailUI, entries []domain.WorkItem, history *domain.HistoryWindow, receipts requestReceiptIndex, liveWork bool) ([]childTranscriptRow, map[string]string, string) {
	c := n.Current()
	raw := make([]domain.Item, len(entries))
	for i, entry := range entries {
		raw[i] = entry.Item
	}
	replyFooters, lastReplyID := childWorkReplyFooters(raw)
	spans := app.ToolSpans(raw, history, domain.HistorySpacer)
	inToolSpan := make([]bool, len(raw))
	for start, span := range spans {
		for j := start; j < span.End; j++ {
			inToolSpan[j] = true
		}
	}
	nextContent := make([]int, len(raw)+1)
	nextContent[len(raw)] = len(raw)
	latestTool := -1
	for i := len(raw) - 1; i >= 0; i-- {
		nextContent[i] = nextContent[i+1]
		if !inToolSpan[i] && !domain.HistorySpacer(raw[i]) {
			nextContent[i] = i
		}
		if latestTool < 0 && inToolSpan[i] && !domain.HistorySpacer(raw[i]) {
			latestTool = i
		}
	}
	if u.toolCounts == nil {
		u.toolCounts = map[string]*conversationui.IndicatorCount{}
	}
	if u.toolMotions == nil {
		u.toolMotions = map[string]*toolDisclosureMotion{}
	}
	now := c.Now()
	reduce := n.Untrack(c.Preferences).ReduceMotion
	rows := make([]childTranscriptRow, 0, len(raw)+2*len(spans)+1)
	activeGroups := 0
	delegatedLive := false
	for i := 0; i < len(raw); {
		item := raw[i]
		if domain.HistorySpacer(item) {
			i++
			continue
		}
		span, grouped := spans[i]
		if !grouped {
			rows = append(rows, childTranscriptRow{
				key:     "item:" + item.ID,
				item:    receipts.attach(item),
				opacity: 1,
			})
			i++
			continue
		}
		end, count, loaded := span.End, span.Count, span.Loaded
		groupKey := "tool-group:" + v.Model.SessionID + "/" + w.ID + "/" + span.ID
		following := nextContent[end]
		hasLaterContent := following < len(raw)
		liveTail := liveWork && latestTool < end && !hasLaterContent
		disclosure := v.Model.ToolDisclosure(groupKey)
		if u.toolCounts[groupKey] == nil {
			u.toolCounts[groupKey] = &conversationui.IndicatorCount{}
			if _, known := v.Model.Collapsed[groupKey]; !known {
				disclosure = disclosure.OpenHistory()
				if !v.Model.Preferences.CollapseLatestTools && liveTail && span.Unfinished {
					disclosure = app.ToolOpenedBeforeProse
				}
				v.Model.SetToolDisclosure(groupKey, disclosure)
			}
		}
		if hasLaterContent && !disclosure.SawProse() {
			if !disclosure.Closed() && !reduce {
				v.animateChildToolGroup(u, groupKey, 0, now)
			}
			disclosure = disclosure.ObserveProse()
			v.Model.SetToolDisclosure(groupKey, disclosure)
		}
		opacity, show := float32(1), !disclosure.Closed()
		if motion := u.toolMotions[groupKey]; motion != nil {
			if reduce {
				motion.duration = min(motion.duration, 60*time.Millisecond)
			}
			var active bool
			opacity, active = motion.sample(now)
			if active {
				activeGroups++
				show = true
			} else {
				delete(u.toolMotions, groupKey)
			}
		}
		heading := childTranscriptRow{
			key:       groupKey,
			item:      item,
			group:     groupKey,
			count:     count,
			toolTitle: true,
			liveGroup: liveTail,
			opacity:   1,
		}
		if (!w.Active() || hasLaterContent) && loaded == count {
			heading.toolResult = toolGroupResult(raw[i:end])
		}
		if show {
			heading.toolReveal = opacity
		}
		if liveTail {
			delegatedLive = true
		}
		rows = append(rows, heading)
		if show {
			disambiguated := v.disambiguateToolTitles(groupKey, raw[i:end])
			for j := i; j < end; j++ {
				if domain.HistorySpacer(raw[j]) {
					continue
				}
				rows = append(rows, childTranscriptRow{
					key:           "tool-item:" + raw[j].ID,
					item:          raw[j],
					toolParent:    groupKey,
					toolTitleInfo: disambiguated[raw[j].ID],
					opacity:       opacity,
				})
			}
			if liveTail {
				rows = append(rows, childTranscriptRow{
					key:        groupKey + ":status",
					item:       item,
					count:      count,
					toolParent: groupKey,
					toolStatus: true,
					opacity:    opacity,
				})
			}
		}
		i = end
	}
	// A page refresh can remove or re-key an animating group. Its heading
	// can no longer sample the last frame and stop the panel's frame loop.
	if activeGroups != len(u.toolMotions) {
		for key := range u.toolMotions {
			if !slices.ContainsFunc(rows, func(row childTranscriptRow) bool { return row.group == key }) {
				delete(u.toolMotions, key)
			}
		}
	}
	if liveWork && !delegatedLive && len(raw) > 0 {
		rows = append(rows, childTranscriptRow{
			key:        "work-live-status:" + w.ID,
			liveStatus: true,
			opacity:    1,
		})
	}
	return rows, replyFooters, lastReplyID
}

func (v *View) animateChildToolGroup(u *workDetailUI, key string, to float32, now time.Time) {
	from := 1 - to
	if motion := u.toolMotions[key]; motion != nil {
		from, _ = motion.position(now)
	}
	duration := time.Duration(float32(toolDisclosureDuration) * max(to-from, from-to))
	u.toolMotions[key] = &toolDisclosureMotion{from: from, to: to, start: now, duration: duration}
}

func (v *View) childLivePhase(w domain.WorkActivity) string {
	if w.Phase != "" {
		return w.Phase
	}
	return workStateLabel(w)
}

func (v *View) childLiveProgressLine(t *n.Theme, w domain.WorkActivity, row childTranscriptRow) {
	c := n.Current()
	phase := v.childLivePhase(w)
	shimmerAt := c.Now()
	if w.StartedAt != nil && !w.StartedAt.IsZero() {
		shimmerAt = *w.StartedAt
	}
	if row.toolStatus && row.opacity <= 0 {
		n.Column().Style(s.Height(20))
		return
	}
	if row.toolStatus && row.opacity < 1 {
		font := n.Font{Family: t.Font, Size: transcriptCaptionSize, Weight: 400}
		originX := float32(0)
		if row.count > 0 {
			originX = v.singleLineTextWidth(fmt.Sprintf("%d 次工具调用", row.count), font) + toolSummaryGap
		}
		conversationui.IndicatorDiscloseRideLine(
			20,
			24,
			originX,
			func() float32 { return row.opacity },
			0,
			"工具组运行状态",
			nil,
			func() n.Element {
				return transcriptStatusDot(phase, font, s.Palette.Success, true, shimmerAt)
			},
			func() {
				v.toolProgressCaption(t, phase, w.StartedAt, 1, false)
			},
		)
		return
	}
	v.toolProgressLine(t, phase, w.StartedAt, shimmerAt, row.opacity)
}

func (v *View) childToolGroupTitle(t *n.Theme, w domain.WorkActivity, u *workDetailUI, row childTranscriptRow, listRow int) {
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
	disclosing := row.toolReveal > 0 && row.toolReveal < 1
	ridingDisclose := row.liveGroup && disclosing
	inline := float32(0)
	if row.liveGroup && !ridingDisclose {
		inline = 1 - row.toolReveal
	}
	dotWeight := inline
	terminalWeight := max(0, 1-dotWeight)
	if ridingDisclose {
		dotWeight = 0
		terminalWeight = min(1, max(0, (row.toolReveal-0.12)/0.28))
	}
	shimmerAt := c.Now()
	if w.StartedAt != nil && !w.StartedAt.IsZero() {
		shimmerAt = *w.StartedAt
	}
	phase := v.childLivePhase(w)
	description := outcome
	if row.liveGroup {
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
	iconColor := s.Palette.TextMuted
	font := n.Font{Family: t.Font, Size: transcriptCaptionSize, Weight: 400}
	button.Children(func() {
		line := n.Row().Key("heading-line").Style(s.Height(20), s.Align(s.Baseline))
		if dotWeight > 0 {
			line.Label("工具组运行状态")
		}
		v.smoothedIndicatorShimmer(line, shimmerAt, dotWeight, disclosing)
		line.Children(func() {
			conversationui.IndicatorIconCrossfadeSlot(
				transcriptGlyphSlot,
				20,
				toolSummaryGap,
				func() float32 { return terminalWeight },
				nil,
				func() float32 { return dotWeight },
				func(a func() float32) {
					transcriptSymbol(transcriptToolGroupIcon, label, font, iconColor).Style(s.Opacity(a))
				},
				nil,
				func(a func() float32) n.Element {
					return transcriptStatusDot(label, font, s.Palette.Success, true, shimmerAt).Style(s.Opacity(a))
				},
				nil,
			)
			countAnimation := motionAnimation(180 * time.Millisecond)
			count := u.toolCounts[row.group]
			count.Observe(label, c.Now())
			toolCountLabel(*count, label, font)
			if outcome != "" {
				n.Text(outcome).Key("outcome").Style(s.FontSize(transcriptCaptionSize), s.FixedLineHeight(20), s.TextColor(s.Palette.TextMuted), s.MarginStart(toolSummaryGap)).
					ContentTransition(n.ContentTransition{Numeric: true, Animation: countAnimation})
			}
			var discloseTailSpacer float32
			if ridingDisclose && phase != "" {
				tailW := v.singleLineTextWidth(phase, font) + toolSummaryGap
				if w.StartedAt != nil && !w.StartedAt.IsZero() {
					clockFont := n.Font{Family: t.Font, Size: transcriptCaptionSize, Weight: 400, Features: "tnum"}
					tailW += 6 + v.singleLineTextWidth(elapsedActivityLabel(*w.StartedAt, c.Now()), clockFont)
				}
				discloseTailSpacer = tailW * (1 - row.toolReveal)
			} else if inline > 0 {
				v.toolProgressCaption(t, phase, w.StartedAt, inline, true)
			}
			angle := -90 * (1 - row.toolReveal)
			if n.Untrack(c.Preferences).ReduceMotion {
				angle = -90
				if opened {
					angle = 0
				}
			}
			inlineSymbolWithAnimation(transcriptChevron, label, font, conversationui.ActivityChevronSize, iconColor, n.Animation{}, angle).Style(s.MarginStart(toolSummaryGap + discloseTailSpacer))
		})
	})
	button.OnClick(func() {
		to := float32(0)
		if !opened {
			to = 1
		}
		list := u.ensureList()
		if list.el != nil && !(row.liveGroup && list.FollowingEnd() && (opened || float32(row.count+2)*(20+toolTimelineGap) <= list.el.Bounds().H)) {
			list.el.KeepDisclosure(row.group, listRow, button.Bounds().Y-list.el.Bounds().Y, !opened, toolDisclosureDuration)
		}
		v.animateChildToolGroup(u, row.group, to, c.Now())
		v.Model.SetToolDisclosure(row.group, v.Model.ToolDisclosure(row.group).Toggle())
		v.Sync()
		v.bump(v.signals().orchestrationRev)
	})
}

func (v *View) childToolTimelineItem(t *n.Theme, w domain.WorkActivity, row childTranscriptRow) {
	item := row.item
	icon := activityIcon(item.Presentation)
	var info conversationui.ToolTitleInfo
	if row.toolTitleInfo != nil {
		info = *row.toolTitleInfo
	} else {
		info = conversationui.ParseToolTitle(item)
	}
	label := info.Full()
	font := n.Font{Family: t.Font, Size: transcriptCaptionSize, Weight: 400}
	if info.IconPresentation != "" {
		icon = activityIcon(info.IconPresentation)
	} else if commandItem(item) {
		icon = commandActivityIcon(toolCommandForTitle(item, info))
	}
	if domain.ReasoningSummary(item) {
		body := conversationui.ReasoningSummaryText(item)
		if body == "" {
			return
		}
		icon = transcriptThinkingIcon
		label, _, _ = strings.Cut(body, "\n")
		v.reasoningMarkdown(w.ID+"\x00"+item.ID, item, body, font.Size, 20, !item.Final, false)
	} else if domain.ContextCompaction(item) {
		label = v.compactionItemLabel(item, !item.Final)
		n.Text(label).Key("compaction").Style(s.Font(font.Family), s.FontSize(font.Size), s.FontWeight(s.Weight(font.Weight)), s.FixedLineHeight(20), s.TextColor(s.Palette.TextMuted), s.SingleLine(true)).Selectable().
			ContentTransition(n.ContentTransition{Animation: motionAnimation(180 * time.Millisecond)})
	} else if commandItem(item) {
		v.childCommandItem(t, w.ID, item, row.toolTitleInfo)
	} else {
		scoped := item
		scoped.ID = w.ID + "\x00" + item.ID
		v.activityItemWithTitle(t, scoped, row.toolTitleInfo, false)
	}
	toolGlyph(icon, label, font, s.Palette.TextMuted).Style(s.Position(s.Absolute), s.Left(toolTimelineInset), s.Top(0))
}

func (v *View) childCommandItem(t *n.Theme, workID string, item domain.Item, titleInfo *conversationui.ToolTitleInfo) {
	item.Presentation = "command"
	item = conversationui.ToolForDisplay(item)
	n.Column().Key("command-content").Style(s.Width(s.Fill)).Children(func() {
		key := v.commandOutputKey(item.ID, workID)
		display := conversationui.CommandOutputTextFor(item, titleInfo)
		hasBody := commandHasBodyText(item, display)
		openSig := v.disclosureOpenSig(key, hasBody && v.commandOpen(key))
		heading := v.activityHeadingReactive(t, item, openSig, hasBody, titleInfo)
		if hasBody {
			heading.OnClick(func() {
				v.Model.SetCollapsed(key, v.commandOpen(key))
				v.setDisclosureOpen(key, hasBody && v.commandOpen(key))
				v.Sync()
			})
		}
		v.commandOutputForWork(t, item, heading, workID, display, hasBody)
	})
}

func (v *View) childWorkEntry(t *n.Theme, w domain.WorkActivity, u *workDetailUI, item domain.Item, width float32, receipts requestReceiptIndex, replyFooters map[string]string, lastReplyID string) {
	c := n.Current()
	if domain.HookNotice(item) {
		return
	}
	if item.SystemNotice != nil && item.Presentation != "compaction" {
		v.systemNoticeItem(t, item)
		return
	}
	if item.AutoApprovalReview != nil {
		v.autoApprovalReviewCard(t, item)
		return
	}
	if item.PlanProposal != nil {
		v.proposedPlanCard(t, item)
		return
	}
	if item.McpApp != nil && item.Kind != "tool" {
		v.mcpAppSurfaceCard(t, item)
		return
	}
	stream := u.streams[item.ID]
	if item.Kind == "assistant" && stream != nil && stream.live() && !n.Untrack(c.Preferences).ReduceMotion && c.Now().Before(stream.revealAfter) {
		cancel := c.After(stream.revealAfter.Sub(c.Now()), func() {
			v.bump(v.signals().orchestrationRev)
		})
		n.OnCleanup(cancel)
		return
	}
	block := n.Column().Key("work-item:"+item.ID).Style(s.Width(s.Fill), s.Gap(8))
	block.Children(func() {
		switch item.Kind {
		case "assistant":
			if len(item.Questions) > 0 && assistantQuestionPreamble(item) == "" && len(item.Parts) == 0 && len(item.Attachments) == 0 {
				v.asyncQuestionMessage(t, item)
				return
			}
			text := item.Text
			if len(item.Questions) > 0 {
				text = assistantQuestionPreamble(item)
			}
			if u.mountedStreams == nil {
				u.mountedStreams = map[string]bool{}
			}
			initialized := u.mountedStreams[item.ID]
			useStream := stream != nil && stream.live() && (!item.Final || stream.changedAt.Equal(c.Now()) || stream.fresh() || u.streamSigs[item.ID] != nil)
			if !initialized && (stream == nil || !stream.fresh()) {
				useStream = false
			}
			u.mountedStreams[item.ID] = true
			if stream != nil {
				stream.mount()
			}
			opts := cloneMarkdownOptions(&u.markdown)
			if n.Untrack(c.Preferences).ReduceMotion || stream == nil || !stream.live() {
				opts.Reveal = &markdown.Reveal{Unit: markdown.AtOnce, Fade: -1}
			} else {
				opts.Reveal = &markdown.Reveal{Unit: markdown.ByCharacter, Fade: 180 * time.Millisecond, Smooth: true}
			}
			if text != "" || (text == item.Text && len(item.Parts) == 0 && len(item.Attachments) == 0 && len(item.Questions) == 0) {
				if useStream {
					sig := u.streamSig(item.ID, text, item.Final)
					markdown.Stream(sig.text, sig.done, &opts).Key("body").Style(s.Width(s.Fill), s.FontSize(childMessageFontSize))
				} else {
					markdown.View(text, &opts).Key("body").Style(s.Width(s.Fill), s.FontSize(childMessageFontSize))
				}
			}
			if len(item.Parts) > 0 {
				n.Column().Key("assistant-parts").Style(s.Width(s.Fill), s.Gap(6), s.Padding(4, 0, 0, 0)).Children(func() {
					for i, part := range item.Parts {
						v.richContentPart(t, part, item, i, false, false, false)
					}
				})
			}
			if len(item.Attachments) > 0 {
				n.Column().Key("assistant-attachments").Style(s.Width(s.Fill), s.Gap(6), s.Padding(4, 0, 0, 0)).Children(func() {
					for _, att := range item.Attachments {
						if strings.HasPrefix(att.MIME, "image/") {
							v.outputImage(t, att)
						} else {
							v.outputFile(t, att)
						}
					}
				})
			}
			if item.Truncated {
				n.Text("内容过长，已截断显示").Key("truncated").Style(s.Padding(4, 0, 0, 0), s.FontSize(transcriptCaptionSize), s.FixedLineHeight(18), s.TextColor(s.Palette.TextMuted))
			}
			if len(item.Questions) > 0 {
				n.Column().Key("assistant-questions").Style(s.Width(s.Fill), s.Padding(6, 0, 0, 0)).Children(func() {
					v.asyncQuestionMessage(t, item)
				})
			}
			if copyText := replyFooters[item.ID]; copyText != "" && (item.ID != lastReplyID || !w.Active()) {
				v.childReplyFooter(t, w, item.ID, copyText, item.ID == lastReplyID)
			}
		case "user", "command":
			v.childUserMessage(t, item, width, u, true)
		case "request":
			v.requestSource(t, receipts.attach(item), true, stream)
		case "request_result":
			v.requestResultWithStream(t, item, stream, false)
		case "tool":
			if commandItem(item) {
				v.childCommandItem(t, w.ID, item, nil)
			} else {
				scoped := item
				scoped.ID = w.ID + "\x00" + item.ID
				v.activityItem(t, scoped, false)
			}
		case "activity", "reasoning":
			scoped := item
			scoped.ID = w.ID + "\x00" + item.ID
			v.activityItem(t, scoped, false)
		default:
			if item.Text != "" {
				n.Text(item.Text).Style(s.TextColor(s.Palette.TextMuted), s.FontSize(12)).Selectable()
			}
		}
	})
}

// The narrow inspector uses compact body text for both sides of a message,
// including messages containing links, commands and inline references.
const (
	childMessageFontSize = 12.0
	childMessageLeading  = 20.0
)

func (v *View) childUserMessage(t *n.Theme, item domain.Item, width float32, u *workDetailUI, showFooter bool) {
	maxBubbleWidth := max(float32(120), width-24)
	row := n.Column().Key("child-user:"+item.ID).Style(s.Width(s.Fill), s.Align(s.End), s.Gap(4))
	row.Children(func() {
		_, _, goal := goalTagRange(item.Text)
		rich := item.Kind == "command" || goal || len(item.Skills) > 0 || len(item.Attachments) > 0 || strings.Contains(item.Text, "http://") || strings.Contains(item.Text, "https://")
		var bubble n.Element
		if !rich {
			bubble = n.Text(item.Text).Key("user-surface:"+item.ID).Style(s.AlignSelf(s.End), s.MaxWidth(maxBubbleWidth), s.FontSize(childMessageFontSize), s.FixedLineHeight(childMessageLeading), s.Padding(8, 12), s.Radius(14), s.Background(userBubble(t))).Selectable()
		} else {
			bubble = n.Column().Key("user-surface:"+item.ID).Style(s.AlignSelf(s.End), s.MaxWidth(maxBubbleWidth), s.Padding(8, 12), s.Gap(6), s.Background(userBubble(t)), s.Radius(14)).Children(func() {
				v.sentQuoteCards(t, item)
				if item.Kind == "command" {
					v.commandTagBody(item, childMessageFontSize, childMessageLeading)
				} else if goal || len(item.Skills) > 0 || hasInlineFiles(item.Attachments) {
					v.messageReferenceBody(t, item, childMessageFontSize, childMessageLeading)
				} else if item.Text != "" {
					text := n.RichText(func() {}).Style(s.FontSize(childMessageFontSize), s.FixedLineHeight(childMessageLeading)).Selectable()
					text.Children(func() { v.userMessageLinks(item.Text) })
				}
				v.historyAttachments(t, item)
			})
		}
		if item.Kind == "user" && item.Status == "failed" {
			bubble.Style(s.BorderWidth(1), s.BorderColor(s.Palette.Danger.Alpha(0.28)), s.Opacity(0.78))
		}
		if u != nil {
			u.input.messagePose(bubble, item.ID)
		}
		if showFooter {
			v.childUserMessageActions(t, item)
		}
	})
}

func (v *View) childUserMessageActions(t *n.Theme, item domain.Item) {
	c := n.Current()
	n.Row().Key("child-user-actions:"+item.ID).Style(s.Gap(messageFooterGap), s.Height(20), s.Align(s.Center)).Unselectable().Label("用户消息操作").Children(func() {
		font := n.Font{Family: t.Font, Size: 11, Weight: 400}
		if item.Status == "dispatching" {
			n.Text("正在发送").Style(s.FontSize(11), s.FixedLineHeight(20), s.TextColor(s.Palette.TextMuted))
		} else if item.Status == "failed" {
			n.Text("未送达").Style(s.FontSize(11), s.FixedLineHeight(20), s.TextColor(s.Palette.Danger))
		}
		copied := n.NewSignal(false)
		var cancelReset func()
		n.OnCleanup(func() {
			if cancelReset != nil {
				cancelReset()
			}
		})
		copyBtn := n.ButtonBase().Key("copy").Style(
			s.Width(messageFooterActionWidth),
			s.Height(20),
			s.Justify(s.Start),
			textHoverStyle(s.Palette.TextMuted),
		).Label("复制消息").Tooltip(func() string {
			if copied.Get() {
				return "已复制"
			}
			return "复制消息"
		})
		copyBtn.OnClick(func() {
			c.WriteClipboard(v.messageCopyText(item))
			copied.Set(true)
			if cancelReset != nil {
				cancelReset()
			}
			cancelReset = c.After(2*time.Second, func() {
				cancelReset = nil
				copied.Set(false)
			})
		})
		copyBtn.Children(func() {
			n.DynamicOn(copied.Get, func(done bool) {
				glyph, label := footerCopyIcon, "复制消息"
				if done {
					glyph, label = footerCheckIcon, "已复制"
				}
				inlineSymbol(glyph, "消息", font, 14, s.Palette.TextMuted).Key(label).Label(label).Style(fadeStyle(120 * time.Millisecond))
			})
		})
		if item.SentAt != nil && !item.SentAt.IsZero() {
			local := item.SentAt.Local()
			stamp, exact := local.Format("15:04"), local.Format("2006-01-02 15:04:05")
			n.Text(stamp).Key("sent-at").Style(s.FontSize(11), s.FontFeatures("tnum"), s.FixedLineHeight(20), s.TextColor(s.Palette.TextMuted)).Label("发送时间：" + stamp).Tooltip(exact)
		}
	})
}

func (v *View) childReplyFooter(t *n.Theme, w domain.WorkActivity, itemID, copyText string, finalReply bool) {
	c := n.Current()
	n.Row().Key("child-reply-footer:"+itemID).Style(s.Width(s.Fill), s.Height(24), s.Gap(messageFooterGap), s.Align(s.Center)).Unselectable().Label("回复信息").Children(func() {
		font := n.Font{Family: t.Font, Size: 11, Weight: 400}
		copied := n.NewSignal(false)
		var cancelReset func()
		n.OnCleanup(func() {
			if cancelReset != nil {
				cancelReset()
			}
		})
		copyBtn := n.ButtonBase().Key("copy").Style(
			s.Width(messageFooterActionWidth),
			s.Height(24),
			s.Justify(s.Start),
			textHoverStyle(s.Palette.TextMuted),
		).Label("复制回复").Tooltip(func() string {
			if copied.Get() {
				return "已复制"
			}
			return "复制回复"
		})
		copyBtn.OnClick(func() {
			c.WriteClipboard(copyText)
			copied.Set(true)
			if cancelReset != nil {
				cancelReset()
			}
			cancelReset = c.After(2*time.Second, func() {
				cancelReset = nil
				copied.Set(false)
			})
		})
		copyBtn.Children(func() {
			n.DynamicOn(copied.Get, func(done bool) {
				glyph, label := footerCopyIcon, "复制回复"
				if done {
					glyph, label = footerCheckIcon, "已复制"
				}
				inlineSymbol(glyph, "回复", font, 14, s.Palette.TextMuted).Key(label).Label(label).Style(fadeStyle(120 * time.Millisecond))
			})
		})
		if finalReply && !w.Active() && (w.State == "completed" || w.State == "stopped" || w.State == "failed") {
			n.Row().Key("outcome").Style(s.Gap(toolSummaryGap), s.Align(s.Baseline)).Children(func() {
				statusLabel := workStateLabel(w)
				if w.State == "completed" {
					transcriptSymbol(transcriptCheckIcon, statusLabel, font, s.Palette.Success)
				} else if w.State == "failed" {
					transcriptStatusDot(statusLabel, font, s.Palette.Danger, false)
				} else {
					transcriptStatusDot(statusLabel, font, s.Palette.TextMuted, false)
				}
				n.Text(statusLabel).Style(s.FontSize(11), s.FixedLineHeight(20), s.TextColor(s.Palette.TextMuted))
				if duration := workDuration(w, c.Now()); duration != "" {
					n.Text(duration).Style(s.FontSize(11), s.FontFeatures("tnum"), s.FixedLineHeight(20), s.TextColor(subtle(t)))
				}
			})
		}
	})
}

func (v *View) childReturnToLatest(t *n.Theme, w domain.WorkActivity, u *workDetailUI, liveWork bool, animation n.Animation) {
	c := n.Current()
	motionAttr := fadeStyle(160 * time.Millisecond)
	if !n.Untrack(c.Preferences).ReduceMotion {
		motionAttr = liftFadeStyle(160*time.Millisecond, 160*time.Millisecond, 4, 4)
	}
	n.Column().Key("child-return-to-latest-slot").Style(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Bottom(8), s.Align(s.Center)).PassThrough(true).Children(func() {
		button := control(14).Key("return-to-latest").KeepFocus().Style(
			s.Height(28),
			s.Padding(0, 10, 0, 10),
			s.Overflow(s.Clip),
			s.Radius(14),
			s.Background(raised(t)),
			s.BorderWidth(1),
			s.BorderColor(s.Palette.Border.Alpha(.65)),
			textHoverStyle(s.Palette.TextMuted),
			motionAttr,
		).Label("跟随最新输出").Tooltip("回到最新输出")
		button.Children(func() {
			if !liveWork {
				font := n.Font{Family: t.Font, Size: 12, Weight: 400}
				inlineIconText(latestIcon, "最新输出", font, 14, 5, s.Palette.TextMuted).Style(s.NoShrink(true))
				return
			}
			font := n.Font{Family: t.Font, Size: 11, Weight: 400}
			label := v.childLivePhase(w)
			line := n.Row().Key("latest-activity").Style(s.Height(20), s.NoShrink(true), s.Align(s.Baseline)).Label("最新运行状态")
			phase := c.Now()
			if w.StartedAt != nil && !w.StartedAt.IsZero() {
				phase = *w.StartedAt
			}
			shimmerToolStatus(line, phase, s.Palette.Text, 1)
			line.Children(func() {
				statusDot(label, font, s.Palette.Success, true, phase).Style(s.Width(12))
				n.Text(label).Key("label").Style(s.FontSize(11), s.FixedLineHeight(20), s.SingleLine(true), s.NoShrink(true))
				inlineSymbol(latestIcon, label, font, 14, s.Palette.TextMuted).Style(s.MarginStart(6), s.NoShrink(true))
			})
		})
		button.OnClick(func() {
			u.following = true
			u.target = -1
			u.ensureList().ScrollToEnd(animation)
			v.bump(v.signals().orchestrationRev)
		})
	})
}
