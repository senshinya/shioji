package ui

import (
	"fmt"
	"strings"
	"time"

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

func (v *View) projectChildWorkRows(c *n.Context, w domain.WorkActivity, u *workDetailUI, entries []domain.WorkItem, history *domain.HistoryWindow, receipts requestReceiptIndex, liveWork bool) ([]childTranscriptRow, map[string]string, string) {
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
	if u.toolSeen == nil {
		u.toolSeen = map[string]bool{}
	}
	if u.toolMotions == nil {
		u.toolMotions = map[string]*toolDisclosureMotion{}
	}
	now := c.Now()
	reduce := c.Preferences().ReduceMotion
	rows := make([]childTranscriptRow, 0, len(raw)+2*len(spans)+1)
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
		if !u.toolSeen[groupKey] {
			u.toolSeen[groupKey] = true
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
				show = true
				c.AnimationFrame()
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

func (v *View) childLiveProgressLine(c *n.Context, t *n.Theme, w domain.WorkActivity, row childTranscriptRow) {
	phase := v.childLivePhase(w)
	shimmerAt := c.Now()
	if w.StartedAt != nil && !w.StartedAt.IsZero() {
		shimmerAt = *w.StartedAt
	}
	if row.toolStatus && row.opacity <= 0 {
		n.Column(c).Height(20)
		return
	}
	if row.toolStatus && row.opacity < 1 {
		font := n.Font{Family: t.Font, Size: transcriptCaptionSize, Weight: 400}
		originX := float32(0)
		if row.count > 0 {
			originX = v.singleLineTextWidth(fmt.Sprintf("%d 次工具调用", row.count), font) + toolSummaryGap
		}
		conversationui.IndicatorDiscloseRideLine(
			c,
			20,
			24,
			originX,
			row.opacity,
			0,
			"工具组运行状态",
			nil,
			func() n.Element {
				return transcriptStatusDot(c.Key("dot"), phase, font, t.Success, true, shimmerAt)
			},
			func() {
				v.toolProgressCaption(c.Key("caption"), t, phase, w.StartedAt, 1, false)
			},
		)
		return
	}
	v.toolProgressLine(c, t, phase, w.StartedAt, shimmerAt, row.opacity)
}

func (v *View) childToolGroupTitle(c *n.Context, t *n.Theme, w domain.WorkActivity, u *workDetailUI, row childTranscriptRow, listRow int) {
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
	button := n.ButtonBase(c.Key("activity-heading")).AlignSelf(n.Start).Height(20).Justify(n.Start).Label(label).Description(description).Expanded(opened)
	color := textHoverColor(c, button, t.TextMuted)
	font := n.Font{Family: t.Font, Size: transcriptCaptionSize, Weight: 400}
	button.Children(func() {
		line := n.Row(c.Key("heading-line")).Height(20).AlignItems(n.Baseline)
		if dotWeight > 0 {
			line.Label("工具组运行状态")
		}
		v.smoothedIndicatorShimmer(c, line, shimmerAt, t.Text, dotWeight, disclosing)
		line.Children(func() {
			conversationui.IndicatorIconCrossfadeSlot(
				c,
				transcriptGlyphSlot,
				20,
				toolSummaryGap,
				terminalWeight,
				0,
				dotWeight,
				func(a float32) {
					transcriptSymbol(c.Key("terminal"), transcriptToolGroupIcon, label, font, color).Opacity(a)
				},
				nil,
				func(a float32) n.Element {
					return transcriptStatusDot(c.Key("dot"), label, font, t.Success, true, shimmerAt).Opacity(a)
				},
				nil,
			)
			countAnimation := animationPointer(c, 180*time.Millisecond)
			n.Text(c.Key("heading-label"), label).FontSize(transcriptCaptionSize).FixedLineHeight(20).TextColor(color).SingleLine().
				ContentTransition(n.ContentTransition{Numeric: true, Animation: countAnimation})
			if outcome != "" {
				n.Text(c.Key("outcome"), outcome).FontSize(transcriptCaptionSize).FixedLineHeight(20).TextColor(t.TextMuted).MarginStart(toolSummaryGap).
					ContentTransition(n.ContentTransition{Numeric: true, Animation: countAnimation})
			}
			var discloseTailSpacer float32
			if ridingDisclose && phase != "" {
				tailW := v.singleLineTextWidth(phase, font) + toolSummaryGap
				if w.StartedAt != nil && !w.StartedAt.IsZero() {
					clockFont := n.Font{Family: c.Theme().Font, Size: transcriptCaptionSize, Weight: 400, Features: "tnum"}
					tailW += 6 + v.singleLineTextWidth(elapsedActivityLabel(*w.StartedAt, c.Now()), clockFont)
				}
				discloseTailSpacer = tailW * (1 - row.toolReveal)
			} else if inline > 0 {
				v.toolProgressCaption(c.Key("inline"), t, phase, w.StartedAt, inline, true)
			}
			angle := -90 * (1 - row.toolReveal)
			if c.Preferences().ReduceMotion {
				angle = -90
				if opened {
					angle = 0
				}
			}
			inlineSymbolWithAnimation(c.Key("chevron"), transcriptChevron, label, font, 14, color, n.Animation{}, angle).MarginStart(toolSummaryGap + discloseTailSpacer)
		})
	})
	if button.Clicked() {
		to := float32(0)
		if !opened {
			to = 1
		}
		if !(row.liveGroup && u.list.FollowingEnd()) {
			u.list.KeepRowWithinContent(listRow, button.Bounds().Y-u.list.Bounds(c).Y)
		}
		v.animateChildToolGroup(u, row.group, to, c.Now())
		v.Model.SetToolDisclosure(row.group, v.Model.ToolDisclosure(row.group).Toggle())
		c.AnimationFrame()
	}
}

func (v *View) childToolTimelineItem(c *n.Context, t *n.Theme, w domain.WorkActivity, row childTranscriptRow) {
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
		v.reasoningMarkdown(c.Key("reasoning"), w.ID+"\x00"+item.ID, item, body, font.Size, 20, !item.Final, false)
	} else if domain.ContextCompaction(item) {
		label = v.compactionItemLabel(item, !item.Final)
		n.Text(c.Key("compaction"), label).Font(font.Family).FontSize(font.Size).FontWeight(font.Weight).FixedLineHeight(20).TextColor(t.TextMuted).SingleLine().Selectable().
			ContentTransition(n.ContentTransition{Animation: animationPointer(c, 180*time.Millisecond)})
	} else if commandItem(item) {
		v.childCommandItem(c, t, w.ID, item, row.toolTitleInfo)
	} else {
		scoped := item
		scoped.ID = w.ID + "\x00" + item.ID
		v.activityItemWithTitle(c, t, scoped, row.toolTitleInfo, false)
	}
	toolGlyph(c, icon, label, font, t.TextMuted).Absolute().Left(toolTimelineInset).Top(0)
}

func (v *View) childCommandItem(c *n.Context, t *n.Theme, workID string, item domain.Item, titleInfo *conversationui.ToolTitleInfo) {
	item.Presentation = "command"
	item = conversationui.ToolForDisplay(item)
	n.Column(c.Key("command-content")).FillWidth().Children(func() {
		key := v.commandOutputKey(item.ID, workID)
		display := conversationui.CommandOutputTextFor(item, titleInfo)
		hasBody := commandHasBodyText(item, display)
		heading := v.activityHeading(c, t, item, v.Model.Collapsed[key], hasBody, titleInfo)
		if heading.Clicked() && hasBody {
			v.Model.Collapsed[key] = !v.Model.Collapsed[key]
		}
		v.commandOutputForWork(c, t, item, heading, workID, display, hasBody)
	})
}

func (v *View) childWorkEntry(c *n.Context, t *n.Theme, w domain.WorkActivity, u *workDetailUI, item domain.Item, width float32, receipts requestReceiptIndex, replyFooters map[string]string, lastReplyID string) {
	if domain.HookNotice(item) {
		return
	}
	if item.SystemNotice != nil && item.Presentation != "compaction" {
		v.systemNoticeItem(c, t, item)
		return
	}
	if item.AutoApprovalReview != nil {
		v.autoApprovalReviewCard(c, t, item)
		return
	}
	if item.PlanProposal != nil {
		v.proposedPlanCard(c, t, item)
		return
	}
	if item.McpApp != nil && item.Kind != "tool" {
		v.mcpAppSurfaceCard(c, t, item)
		return
	}
	stream := u.streams[item.ID]
	if item.Kind == "assistant" && stream != nil && stream.live() && !c.Preferences().ReduceMotion && c.Now().Before(stream.revealAfter) {
		c.After(stream.revealAfter.Sub(c.Now()))
		return
	}
	block := n.Column(c.Key("work-item:" + item.ID)).FillWidth().Gap(8)
	block.Children(func() {
		switch item.Kind {
		case "assistant":
			if len(item.Questions) > 0 && assistantQuestionPreamble(item) == "" && len(item.Parts) == 0 && len(item.Attachments) == 0 {
				v.asyncQuestionMessage(c, t, item)
				return
			}
			text := item.Text
			if len(item.Questions) > 0 {
				text = assistantQuestionPreamble(item)
			}
			initialized := n.Local(n.Column(c.Key("mount")), "seeded", func() bool { return false })
			streaming := stream != nil && stream.live() && (!item.Final || stream.changedAt.Equal(c.Now()) || stream.fresh())
			if !*initialized && (stream == nil || !stream.fresh()) {
				streaming = false
			}
			*initialized = true
			if stream != nil {
				stream.mount()
			}
			if c.Preferences().ReduceMotion || stream == nil || !stream.live() {
				u.markdown.Reveal = &markdown.Reveal{Unit: markdown.AtOnce, Fade: -1}
			} else {
				u.markdown.Reveal = &markdown.Reveal{Unit: markdown.ByCharacter, Fade: 180 * time.Millisecond, Smooth: true}
			}
			if text != "" || (text == item.Text && len(item.Parts) == 0 && len(item.Attachments) == 0 && len(item.Questions) == 0) {
				if streaming {
					markdown.Stream(c.Key("body"), text, &u.markdown).FillWidth().FontSize(12)
				} else {
					markdown.View(c.Key("body"), text, &u.markdown).FillWidth().FontSize(12)
				}
			}
			if len(item.Parts) > 0 {
				n.Column(c.Key("assistant-parts")).FillWidth().Gap(6).Padding(4, 0, 0, 0).Children(func() {
					for i, part := range item.Parts {
						v.richContentPart(c.Key(resultPartKey(part, i)), t, part, item, i, false, false, false)
					}
				})
			}
			if len(item.Attachments) > 0 {
				n.Column(c.Key("assistant-attachments")).FillWidth().Gap(6).Padding(4, 0, 0, 0).Children(func() {
					for _, att := range item.Attachments {
						if strings.HasPrefix(att.MIME, "image/") {
							v.outputImage(c.Key("att:"+att.ID), t, att)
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
				n.Column(c.Key("assistant-questions")).FillWidth().Padding(6, 0, 0, 0).Children(func() {
					v.asyncQuestionMessage(c, t, item)
				})
			}
			if copyText := replyFooters[item.ID]; copyText != "" && (item.ID != lastReplyID || !w.Active()) {
				v.childReplyFooter(c, t, w, item.ID, copyText, item.ID == lastReplyID)
			}
		case "user", "command":
			v.childUserMessage(c, t, item, width, u, true)
		case "request":
			v.requestSource(c, t, receipts.attach(item), true, stream)
		case "request_result":
			v.requestResultWithStream(c, t, item, stream, false)
		case "tool":
			if commandItem(item) {
				v.childCommandItem(c, t, w.ID, item, nil)
			} else {
				scoped := item
				scoped.ID = w.ID + "\x00" + item.ID
				v.activityItem(c, t, scoped, false)
			}
		case "activity", "reasoning":
			scoped := item
			scoped.ID = w.ID + "\x00" + item.ID
			v.activityItem(c, t, scoped, false)
		default:
			if item.Text != "" {
				n.Text(c, item.Text).TextColor(t.TextMuted).FontSize(12).Selectable()
			}
		}
	})
}

func (v *View) childUserMessage(c *n.Context, t *n.Theme, item domain.Item, width float32, u *workDetailUI, showFooter bool) {
	maxBubbleWidth := max(float32(120), width-24)
	row := n.Column(c.Key("child-user:" + item.ID)).FillWidth().AlignItems(n.End).Gap(4)
	row.Children(func() {
		_, _, goal := goalTagRange(item.Text)
		rich := item.Kind == "command" || goal || len(item.Skills) > 0 || len(item.Attachments) > 0 || strings.Contains(item.Text, "http://") || strings.Contains(item.Text, "https://")
		var bubble n.Element
		if !rich {
			bubble = n.Text(c.Key("user-surface:"+item.ID), item.Text).AlignSelf(n.End).MaxWidth(maxBubbleWidth).FontSize(12).FixedLineHeight(20).Padding(8, 12).Radius(14).Background(userBubble(t)).Selectable()
		} else {
			bubble = n.Column(c.Key("user-surface:"+item.ID)).AlignSelf(n.End).MaxWidth(maxBubbleWidth).Padding(8, 12).Gap(6).Background(userBubble(t)).Radius(14).Children(func() {
				v.sentQuoteCards(c, t, item)
				if item.Kind == "command" {
					v.commandTagBody(c, item)
				} else if goal || len(item.Skills) > 0 || hasInlineFiles(item.Attachments) {
					v.messageReferenceBody(c, t, item)
				} else if item.Text != "" {
					text := n.RichText(c).FontSize(12).FixedLineHeight(20).Selectable()
					text.Children(func() { v.userMessageLinks(c, item.Text) })
				}
				v.historyAttachments(c, t, item)
			})
		}
		if item.Kind == "user" && item.Status == "failed" {
			bubble.Border(1, t.Danger.Alpha(0.28)).Opacity(0.78)
		}
		if u != nil {
			u.input.messagePose(c, bubble, item.ID)
		}
		if showFooter {
			v.childUserMessageActions(c, t, item)
		}
	})
}

func (v *View) childUserMessageActions(c *n.Context, t *n.Theme, item domain.Item) {
	n.Row(c.Key("child-user-actions:" + item.ID)).Gap(messageFooterGap).Height(20).AlignItems(n.Center).Unselectable().Label("用户消息操作").Children(func() {
		font := n.Font{Family: t.Font, Size: 11, Weight: 400}
		if item.Status == "dispatching" {
			n.Text(c, "正在发送").FontSize(11).FixedLineHeight(20).TextColor(t.TextMuted)
		} else if item.Status == "failed" {
			n.Text(c, "未送达").FontSize(11).FixedLineHeight(20).TextColor(t.Danger)
		}
		copyBtn := n.ButtonBase(c.Key("copy")).Size(messageFooterActionWidth, 20).Justify(n.Start).Label("复制消息").Tooltip("复制消息")
		until := n.Local(copyBtn, "copied-until", func() time.Time { return time.Time{} })
		if copyBtn.Clicked() {
			c.WriteClipboard(v.messageCopyText(item))
			*until = c.Now().Add(2 * time.Second)
		}
		glyph, label := footerCopyIcon, "复制消息"
		if c.Now().Before(*until) {
			glyph, label = footerCheckIcon, "已复制"
			c.After(until.Sub(c.Now()))
		}
		color := textHoverColor(c, copyBtn, t.TextMuted)
		copyBtn.Tooltip(label).Children(func() {
			inlineSymbol(c.Key(label), glyph, "消息", font, 14, color).Label(label).Transition(fadeMotion(c, 120*time.Millisecond))
		})
		if item.SentAt != nil && !item.SentAt.IsZero() {
			local := item.SentAt.Local()
			stamp, exact := local.Format("15:04"), local.Format("2006-01-02 15:04:05")
			n.Text(c.Key("sent-at"), stamp).FontSize(11).FontFeatures("tnum").FixedLineHeight(20).TextColor(t.TextMuted).Label("发送时间：" + stamp).Tooltip(exact)
		}
	})
}

func (v *View) childReplyFooter(c *n.Context, t *n.Theme, w domain.WorkActivity, itemID, copyText string, finalReply bool) {
	n.Row(c.Key("child-reply-footer:" + itemID)).FillWidth().Height(24).Gap(messageFooterGap).AlignItems(n.Center).Unselectable().Label("回复信息").Children(func() {
		font := n.Font{Family: t.Font, Size: 11, Weight: 400}
		copyBtn := n.ButtonBase(c.Key("copy")).Size(messageFooterActionWidth, 24).Justify(n.Start).Label("复制回复").Tooltip("复制回复")
		until := n.Local(copyBtn, "copied-until", func() time.Time { return time.Time{} })
		if copyBtn.Clicked() {
			c.WriteClipboard(copyText)
			*until = c.Now().Add(2 * time.Second)
		}
		glyph, label := footerCopyIcon, "复制回复"
		if c.Now().Before(*until) {
			glyph, label = footerCheckIcon, "已复制"
			c.After(until.Sub(c.Now()))
		}
		color := textHoverColor(c, copyBtn, t.TextMuted)
		copyBtn.Tooltip(label).Children(func() {
			inlineSymbol(c.Key(label), glyph, "回复", font, 14, color).Label(label).Transition(fadeMotion(c, 120*time.Millisecond))
		})
		if finalReply && !w.Active() && (w.State == "completed" || w.State == "stopped" || w.State == "failed") {
			n.Row(c.Key("outcome")).Gap(5).AlignItems(n.Baseline).Children(func() {
				statusLabel := workStateLabel(w)
				if w.State == "completed" {
					transcriptSymbol(c, transcriptCheckIcon, statusLabel, font, t.Success)
				} else if w.State == "failed" {
					transcriptStatusDot(c, statusLabel, font, t.Danger, false)
				} else {
					transcriptStatusDot(c, statusLabel, font, t.TextMuted, false)
				}
				n.Text(c, statusLabel).FontSize(11).FixedLineHeight(20).TextColor(t.TextMuted)
				if duration := workDuration(w, c.Now()); duration != "" {
					n.Text(c, duration).FontSize(11).FontFeatures("tnum").FixedLineHeight(20).TextColor(subtle(t))
				}
			})
		}
	})
}

func (v *View) childReturnToLatest(c *n.Context, t *n.Theme, w domain.WorkActivity, u *workDetailUI, liveWork bool, animation n.Animation) {
	motion := fadeMotion(c, 160*time.Millisecond)
	if !c.Preferences().ReduceMotion {
		motion.Enter.Y, motion.Exit.Y = 4, 4
	}
	n.Column(c.Key("child-return-to-latest-slot")).Absolute().Left(0).Right(0).Bottom(8).AlignItems(n.Center).PassThrough().Children(func() {
		button := control(c.Key("child-return-to-latest"), 14).KeepFocus().Height(28).PaddingX(10).Clip().Radius(14).
			Background(raised(t)).Border(1, t.Border.Alpha(.65)).
			Label("跟随最新输出").Tooltip("回到最新输出").Transition(motion)
		color := textHoverColor(c, button, t.TextMuted)
		button.Children(func() {
			if !liveWork {
				font := n.Font{Family: t.Font, Size: 12, Weight: 400}
				inlineIconText(c.Key("latest-idle"), latestIcon, "最新输出", font, 14, 5, color).Shrink(0)
				return
			}
			font := n.Font{Family: t.Font, Size: 11, Weight: 400}
			label := v.childLivePhase(w)
			line := n.Row(c.Key("latest-activity")).Height(20).Shrink(0).AlignItems(n.Baseline).Label("最新运行状态")
			phase := c.Now()
			if w.StartedAt != nil && !w.StartedAt.IsZero() {
				phase = *w.StartedAt
			}
			shimmerToolStatus(c, line, phase, t.Text, 1)
			line.Children(func() {
				statusDot(c, label, font, t.Success, true, phase).Width(12)
				n.Text(c.Key("label"), label).FontSize(11).FixedLineHeight(20).SingleLine().Shrink(0).TextColor(color)
				inlineSymbol(c, latestIcon, label, font, 14, color).MarginStart(6).Shrink(0)
			})
		})
		if button.Clicked() {
			u.following = true
			u.target = -1
			u.list.ScrollToEnd(animation)
		}
	})
}
