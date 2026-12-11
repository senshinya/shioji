package main

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown"

	"shioji/internal/conversationui"
	"shioji/internal/domain"
	"shioji/internal/mobileclient"
)

func (a *mobileApp) transcriptMarkdown(c *ui.Context, parent *mygo.Window, source domain.Session, text string, size float32, mark *markdown.RangeDecoration) {
	if text == "" {
		return
	}
	a.drawTranscriptMarkdown(c, parent, source, size, mark, func(body *ui.Context, options *markdown.Options) {
		markdown.View(body, text, options).Selectable()
	})
}

func (a *mobileApp) drawTranscriptMarkdown(c *ui.Context, parent *mygo.Window, source domain.Session, size float32, mark *markdown.RangeDecoration, draw func(*ui.Context, *markdown.Options), heightOwner ...*float32) {
	body := c.Key("transcript-markdown")
	frame := ui.Column(body).FillWidth()
	// Links are activated after Markdown has examined the current anchor.
	// Keep that navigation request with this document until the next draw.
	options := ui.Local(frame, "markdown-options", func() markdown.Options { return markdown.Options{} })
	options.WrapCode, options.DecorateRange = true, mark
	options.TableExportCSV = func(csvText string) {
		body.WriteClipboard(csvText)
		body.AddToast(ui.Toast{ID: "csv-export", Title: "已复制 CSV 表格数据", Timeout: 1600 * time.Millisecond})
	}
	options.Reveal, options.OnRevealState = nil, nil
	options.AnchorScroll = ui.ScrollIntoViewOptions{Block: ui.ScrollStart}
	if options.Theme == nil {
		options.Theme = &markdown.Theme{}
	}
	*options.Theme = markdown.Theme{
		FontSize:     size * c.Preferences().TextScale,
		CodeFont:     a.codeFont(),
		BlockSpacing: transcriptItemGap / float32(bodyTextSize),
		ItemSpacing:  .15,
	}
	var delta *float32
	if len(heightOwner) > 0 {
		delta = heightOwner[0]
	}
	a.bindMobileFileLinks(parent, source, "", options)
	a.bindMobileMarkdownImages(parent, source, "", options, delta)
	a.bindMobileDiagrams(body, c.Root(), "", options, delta)
	frame.Children(func() { draw(body, options) })
}

func (a *mobileApp) contentParts(c *ui.Context, parent *mygo.Window, session domain.Session, parts []domain.ContentPart) {
	p := palette(c)
	type partKey struct {
		kind, label, attachment string
		occurrence              int
	}
	occurrences := make(map[partKey]int, len(parts))
	for _, part := range parts {
		key := partKey{kind: part.Kind, label: part.Label}
		if part.Attachment != nil && part.Attachment.ID != "" {
			key.attachment, key.label = part.Attachment.ID, ""
		}
		occurrence := occurrences[key]
		occurrences[key]++
		key.occurrence = occurrence
		row := c.Key(key)
		result := ui.Column(row).FillWidth().Gap(4)
		animateToolResultBlock(c, result)
		result.Children(func() {
			if part.Label != "" && !(part.Kind == "audio" && part.Attachment != nil) {
				label(row, part.Label, mobileToolTextSize, p.secondary).FixedLineHeight(18 * c.Preferences().TextScale).Selectable()
			}
			if part.Attachment != nil {
				item := *part.Attachment
				if imageAttachment(item) {
					a.transcriptImageAttachment(row, parent, session, item, false)
					return
				}
				name := item.Name
				if name == "" {
					name = "附件"
				}
				var open func()
				subtitle := part.Text
				if parent != nil && session.ID != "" {
					if part.Kind == "file" {
						open = func() {
							a.openLinkedFile(parent, session, "", &mobileLinkedPreview{target: name, snapshot: &item})
						}
					} else {
						open = func() { a.attachmentPage(parent, session, item, false) }
					}
				}
				action := "预览 "
				if part.Kind == "file" || part.Kind == "audio" {
					subtitle = snapshotSize(item.Size)
				}
				if part.Kind == "audio" {
					action = "播放 "
				}
				mobileDetailRow(row, name, subtitle, action+name, fileCodeSymbol, open, nil)
				return
			}
			switch part.Kind {
			case "markdown":
				if part.Text != "" {
					stream := ui.Local(result, "markdown-result", func() replyStream {
						return replyStream{previous: part.Text}
					})
					item := domain.Item{Text: part.Text, Final: true}
					stream.prepare(c.Now(), item, !c.Preferences().ReduceMotion, true, false)
					a.drawTranscriptMarkdown(row, parent, session, captionTextSize, nil, func(body *ui.Context, options *markdown.Options) {
						stream.draw(body, item, options)
					})
				}
			case "code":
				if part.Text != "" {
					state := ui.Local(result, "code-result", func() mobileOutputText { return mobileOutputText{text: part.Text} })
					state.update(c, part.Text, true)
					a.codeViewportView(row, "", part.Text, structuredCodeHeight, state.spans(c, part.Text, p.ink), nil, nil)
				}
			case "error":
				if part.Text != "" {
					ui.Column(row.Key("error-part")).FillWidth().Padding(6, 9).Radius(8).
						Background(p.danger.Alpha(0.08)).Border(1, p.danger.Alpha(0.28)).Children(func() {
						label(row.Key("error-text"), part.Text, captionTextSize, p.danger).Selectable()
					})
				}
			case "protected":
				msg := strings.TrimSpace(part.Text)
				if msg == "" {
					msg = "受保护内容（已隐藏）"
				}
				ui.Row(row.Key("protected-part")).FillWidth().Gap(6).Padding(6, 9).Radius(8).
					Background(p.inset).Border(1, p.line).AlignItems(ui.Center).Children(func() {
					ui.Icon(row.Key("icon"), permissionSymbol).Size(12, 12).TextColor(p.secondary).Shrink(0).PassThrough()
					label(row.Key("text"), msg, captionTextSize, p.secondary).Grow(1).MinWidth(0)
				})
			case "resource", "image", "file", "audio":
				text := strings.TrimSpace(part.Text)
				if text == "" {
					text = strings.TrimSpace(part.Label)
				}
				if text != "" {
					extURL := mobileSafeExternalURL(text)
					kindLabel := map[string]string{
						"resource": "资源",
						"image":    "图片",
						"file":     "文件",
						"audio":    "音频",
					}[part.Kind]
					ui.Row(row.Key("resource-chip")).FillWidth().Gap(6).Padding(5, 8).Radius(8).
						Background(p.inset).Border(1, p.line).AlignItems(ui.Center).Children(func() {
						oneLine(row.Key("kind"), kindLabel, mobileToolTextSize, p.secondary).FontWeight(500).Shrink(0)
						oneLine(row.Key("value"), text, mobileToolTextSize, p.ink).Font(a.codeFont()).Grow(1).MinWidth(0).Selectable()
						if extURL != "" {
							action(row.Key("open"), "打开", func() { mobileOpenExternalURL(extURL) }).MinHeight(28).Padding(2, 8)
						}
					})
				}
			default:
				if part.Text != "" {
					toolResultText(row, part.Text, nil)
				}
			}
		})
	}
}

func animateToolResultBlock(c *ui.Context, block ui.Element) {
	if c.Preferences().ReduceMotion {
		block.Transition(ui.ElementTransition{Duration: 100 * time.Millisecond, Ease: ui.EaseOut,
			Enter: &ui.Motion{Opacity: 0}, Exit: &ui.Motion{Opacity: 0}})
		return
	}
	block.Transition(ui.ElementTransition{Duration: mobilePanelTransition.Duration, Position: true,
		Enter: &ui.Motion{Opacity: 0}, Exit: &ui.Motion{Opacity: 0}})
}

func toolResultText(c *ui.Context, text string, mark *markdown.RangeDecoration) {
	root := ui.Column(c).FillWidth()
	state := ui.Local(root, "result-text", func() mobileOutputText { return mobileOutputText{text: text} })
	state.update(c, text, true)
	root.Children(func() {
		scale := c.Preferences().TextScale
		color := palette(c).secondary
		spans := state.spans(c, text, color)
		if len(spans) == 0 {
			spans = []ui.Span{{Text: text}}
		}
		value := ui.RichText(c, spans...).FillWidth().Wrap().
			FontSize(captionTextSize * scale).FixedLineHeight(20 * scale).
			TextColor(color).Selectable().Label(text)
		decorateTranscriptText(c, value, text, mark, nil)
	})
}

func snapshotSize(size int64) string {
	if size < 1024 {
		return fmt.Sprintf("%d 字节", size)
	}
	return fmt.Sprintf("%.1f KB", float64(size)/1024)
}

func (a *mobileApp) transcriptUserBubble(c *ui.Context, parent *mygo.Window, session domain.Session, item domain.Item, runs []mobileclient.SentMessageRun, mark *markdown.RangeDecoration, motion *mobileSendScroll, morphing bool) {
	bubble := mobileUserBubble(c.Key("user-surface"))
	if item.Kind == "user" && item.Status == "failed" {
		bubble.Border(1, palette(c).danger.Alpha(0.28)).Opacity(0.78)
	}
	if motion != nil && motion.bubbleActive(item.ID) {
		motion.bubble(c, bubble, item.ID)
	} else if morphing {
		bubble.Transition(mobileHistoryBubbleMotion)
	} else {
		// Keep the shared user-surface transition record registered so entering
		// inline edit still morphs from this bubble, without stacking a 280ms
		// Position+Size ease on normal scroll, resize, or send/steer flight.
		bubble.Transition(ui.ElementTransition{Colors: true, Duration: -1})
	}
	bubble.Children(func() {
		if item.Kind == "command" {
			text := item.Name
			if text == "" {
				text = sentMessageText(runs)
			}
			label(c, text, float32(a.model.Preferences.ReplySize), palette(c).ink).LineHeight(transcriptLeading).Selectable().Font(a.codeFont())
		} else {
			a.sentMessageBody(c, parent, session, runs, item.Text, mark)
		}
		for _, attachment := range item.Attachments {
			if parent == nil || attachment.InlineReference() {
				continue
			}
			if imageAttachment(attachment) {
				a.transcriptImageAttachment(c.Key(attachment.ID), parent, session, attachment, true)
				continue
			}
			action(c.Key(attachment.ID), attachment.Name, func() {
				a.openAttachment(parent, a.sessionByID(session.ID), attachment)
			})
		}
	})
}

func (a *mobileApp) codeResult(c *ui.Context, text string) {
	if text == "" {
		return
	}
	a.codeViewportView(c, "", text, structuredCodeHeight, nil, nil, nil)
}

func (a *mobileApp) requestResult(c *ui.Context, parent *mygo.Window, session domain.Session, item domain.Item, progress float32) {
	p := palette(c)
	ui.Column(c).Gap(6).Padding(4, 0, 4, 10).Opacity(progress).Transform(ui.Translation(0, 6*(1-progress))).BorderStartWidth(1).BorderColor(p.line).Label("回答结果").Children(func() {
		if len(item.Parts) == 0 && item.Text != "" {
			label(c, item.Text, captionTextSize, p.secondary).Selectable()
		}
		a.contentParts(c, parent, session, item.Parts)
	})
}

type toolResultBodyKey string

type mobileReasoningLiveState struct {
	phase   time.Time
	caption string
	started *time.Time
}

type mobileReasoningState struct {
	presented       string
	partPresented   map[int]string
	wasLive         bool
	collapsedByUser bool
	expandedByUser  bool
}

type mobileReasoningMarkdownState struct {
	options   markdown.Options
	mounted   bool
	streaming bool
}

const mobileReasoningMorph = 260 * time.Millisecond

func mobileReasoningStatus(item domain.Item) string {
	if item.Status == "" || item.Status == "completed" || item.Status == "running" && !item.Final {
		return ""
	}
	return map[string]string{
		"starting": "正在启动", "running": "进行中",
		"failed": "调用失败", "declined": "已拒绝", "interrupted": "已中断",
		"stopped": "已停止", "unknown": "状态未知",
	}[item.Status]
}

func (a *mobileApp) reasoningMarkdownTheme(c *ui.Context, color ui.Color, font ui.Font, lineHeight float32) *markdown.Theme {
	scale := c.Preferences().TextScale
	if scale <= 0 {
		scale = 1
	}
	size := font.Size
	if size <= 0 {
		size = controlTextSize * scale
	}
	lh := lineHeight / size
	if lh <= 0 {
		lh = 1.45
	}
	codeSize := float32(11) * scale / size
	if codeSize > 1 || codeSize <= 0 {
		codeSize = 1
	}
	compact := size <= mobileToolTextSize*scale+0.5
	blockSpacing := float32(7) / size
	headingScale := [6]float32{1.15, 1.1, 1.05, 1, 1, 1}
	if compact {
		blockSpacing = float32(6) / size
		headingScale = [6]float32{1.08, 1.05, 1, 1, 1, 1}
	}
	th := &markdown.Theme{
		Font:          font.Family,
		FontSize:      size,
		CodeFont:      a.codeFont(),
		CodeSize:      codeSize,
		LineHeight:    lh,
		Text:          color,
		Muted:         color,
		Strong:        color,
		StrongWeight:  600,
		Code:          color,
		LinkWeight:    500,
		LinkUnderline: true,
		BlockSpacing:  blockSpacing,
		ItemSpacing:   0.15,
	}
	for i := range th.Headings {
		th.Headings[i] = markdown.HeadingStyle{
			Size:   headingScale[i],
			Weight: 600,
			Color:  color,
			Top:    0.55,
			Bottom: 0.25,
		}
	}
	th.Headings[0].Weight = 650
	return th
}

func (a *mobileApp) reasoningMarkdown(c *ui.Context, parent *mygo.Window, session domain.Session, presented *string, text string, live, fresh bool, color ui.Color, font ui.Font, lineHeight float32, mark *markdown.RangeDecoration) ui.Element {
	body := c.Key("reasoning-markdown")
	frame := ui.Column(body).AlignSelf(ui.Stretch).MinWidth(0)
	state := ui.Local(frame, "reasoning-md", func() mobileReasoningMarkdownState {
		return mobileReasoningMarkdownState{options: markdown.Options{WrapCode: true}}
	})
	options := &state.options
	options.WrapCode, options.DecorateRange = true, mark
	options.OnRevealState = nil
	options.AnchorScroll = ui.ScrollIntoViewOptions{Block: ui.ScrollStart}
	options.Theme = a.reasoningMarkdownTheme(c, color, font, lineHeight)
	a.bindMobileFileLinks(parent, session, "", options)
	a.bindMobileMarkdownImages(parent, session, "", options, nil)
	a.bindMobileDiagrams(body, c.Root(), "", options, nil)

	reduceMotion := c.Preferences().ReduceMotion
	inherited := !state.mounted && presented != nil && *presented != "" && strings.HasPrefix(text, *presented)
	streamThisFrame := false
	switch {
	case reduceMotion:
		options.Reveal = &markdown.Reveal{Unit: markdown.AtOnce, Fade: -1}
		state.streaming = false
	case live:
		if !state.mounted && (!fresh || inherited) {
			options.Reveal = &markdown.Reveal{Unit: markdown.AtOnce, Fade: -1}
		} else {
			options.Reveal = &markdown.Reveal{Unit: markdown.ByCharacter, Fade: mobileReplyFade, Smooth: true}
			streamThisFrame = true
		}
		state.streaming = true
	default:
		if state.streaming {
			options.Reveal = &markdown.Reveal{Unit: markdown.ByCharacter, Fade: mobileReplyFade, Smooth: true}
		} else {
			options.Reveal = &markdown.Reveal{Unit: markdown.AtOnce, Fade: -1}
		}
	}
	frame.Children(func() {
		var el ui.Element
		if streamThisFrame {
			el = markdown.Stream(body.Key("md"), text, options).FillWidth().Selectable()
		} else {
			el = markdown.View(body.Key("md"), text, options).FillWidth().Selectable()
		}
		if !live && markdown.Revealed(el) {
			state.streaming = false
		}
	})
	state.mounted = true
	if presented != nil {
		*presented = text
	}
	return frame
}

func (a *mobileApp) reasoningItem(c *ui.Context, parent *mygo.Window, session domain.Session, item domain.Item, open *bool, mark *markdown.RangeDecoration, live bool, phaseLabel string, started *time.Time, list *ui.ListState, timeline *mobileToolTimeline, freshArg ...bool) {
	item = conversationui.ReasoningForDisplay(item)
	p := palette(c)
	summaryName := item.Name
	if summaryName == "" {
		summaryName = "思考摘要"
	}
	font := mobileStatusFont(c, mobileToolTextSize)
	lineHeight := mobileStatusLineHeight(font)
	hasBody := item.Text != "" || len(item.Parts) != 0 || len(item.Files) != 0 || item.Truncated
	streaming := live && hasBody
	liveStatus := live && !hasBody
	fresh := false
	if len(freshArg) > 0 {
		fresh = freshArg[0]
	}
	if open == nil {
		open = ui.Local(c.Root(), "tool:"+session.ID+":"+item.ID, func() bool { return false })
	}
	rs := ui.Local(c.Root(), "reasoning-state:"+session.ID+":"+item.ID, func() mobileReasoningState { return mobileReasoningState{} })
	presentConnected := a.presentationConnected(c)
	if streaming {
		rs.wasLive = true
	} else if rs.wasLive && presentConnected {
		rs.wasLive = false
		rs.collapsedByUser = false
		if !rs.expandedByUser {
			*open = false
		}
	}
	visible := hasBody && *open
	if streaming || (hasBody && rs.wasLive && !presentConnected && a.connectionPresentation(c).recovering()) {
		visible = !rs.collapsedByUser
	}
	header := c.Key("disclosure")
	heading := transcriptDisclosure(ui.ButtonBase(header)).MinHeight(lineHeight).AlignItems(ui.Baseline)
	liveState := ui.Local(heading, "reasoning-live-state", func() mobileReasoningLiveState { return mobileReasoningLiveState{} })
	var fh *mobileIndicatorHandoff
	var fhU float32 = 1
	if liveStatus && timeline != nil {
		fh, fhU = timeline.activeIndicatorHandoff(c, item.ID)
	}
	if liveStatus {
		if timeline != nil && !timeline.indicatorState.VisualPhase.IsZero() && timeline.indicatorState.TurnID == item.TurnID {
			liveState.phase = timeline.indicatorState.VisualPhase
		} else if fh != nil && !fh.VisualPhase.IsZero() {
			liveState.phase = fh.VisualPhase
		} else if timeline != nil && !timeline.liveSweepStart.IsZero() {
			liveState.phase = timeline.liveSweepStart
		} else if started != nil && !started.IsZero() {
			liveState.phase = *started
		} else if liveState.phase.IsZero() {
			liveState.phase = c.Now()
		}
		liveState.caption = phaseLabel
		if liveState.caption == "" {
			liveState.caption = "正在思考"
		}
		liveState.started = started
	}
	turnStillActive := !liveStatus && hasBody && item.TurnID != "" && timeline != nil && timeline.activeTurn == item.TurnID && presentConnected
	target := float32(0)
	if liveStatus {
		target = 1
	}
	morphAnim := ui.Animation{Duration: mobileReasoningMorph, Ease: ui.EaseInOut}
	liveProgress := target
	settledIconAlpha := float32(1)
	settledHeadingAlpha := float32(1)
	if liveStatus {
		settledIconAlpha = 0
		settledHeadingAlpha = 0
	}
	if c.Preferences().ReduceMotion {
		heading.Jump("reasoning-live", target)
		heading.Jump("reasoning-settled-icon", settledIconAlpha)
		heading.Jump("reasoning-settled-heading", settledHeadingAlpha)
	} else if liveStatus {
		if fh != nil {
			liveProgress = heading.Jump("reasoning-live", 1)
		} else {
			liveProgress = heading.AnimateTo("reasoning-live", 1, morphAnim)
		}
		settledIconAlpha = heading.Jump("reasoning-settled-icon", 0)
		settledHeadingAlpha = heading.Jump("reasoning-settled-heading", 0)
	} else if streaming || turnStillActive {
		// Both streaming reasoning and single-packet Final reasoning summaries
		// immediately hand the live green dot down to the footer below.
		liveProgress = heading.Jump("reasoning-live", 0)
		settledIconAlpha = heading.Jump("reasoning-settled-icon", 1)
		settledHeadingAlpha = heading.AnimateTo("reasoning-settled-heading", 1, ui.Animation{Duration: mobileReplyFade, Ease: ui.EaseOut})
	} else {
		liveProgress = heading.AnimateTo("reasoning-live", 0, morphAnim)
		settledIconAlpha = heading.Jump("reasoning-settled-icon", 1-liveProgress)
		settledHeadingAlpha = heading.Jump("reasoning-settled-heading", 1)
	}
	displayName := summaryName
	if liveStatus {
		displayName = liveState.caption
	}
	if timeline != nil {
		if timeline.standalone == nil {
			timeline.standalone = make(map[string]mobileStandaloneReasoning)
		}
		timeline.standalone[item.ID] = mobileStandaloneReasoning{
			itemID:  item.ID,
			turnID:  item.TurnID,
			label:   displayName,
			wasLive: liveStatus,
			wasOpen: visible,
			hasBody: hasBody,
			phase:   liveState.phase,
			started: liveState.started,
		}
	}
	status := ""
	if !streaming {
		status = mobileReasoningStatus(item)
	}
	if hasBody && !liveStatus {
		disclosure := "已折叠"
		if visible {
			disclosure = "已展开"
		}
		value := disclosure
		if status != "" {
			value = status + " · " + disclosure
		}
		heading.Role(ui.RoleButton).Label(summaryName).Value(value).OnClick(func() {
			if streaming {
				rs.collapsedByUser = !rs.collapsedByUser
				if !rs.collapsedByUser {
					rs.expandedByUser = true
				} else {
					rs.expandedByUser = false
				}
			} else {
				*open = !*open
				rs.expandedByUser = *open
			}
		})
	} else {
		heading.Label(displayName)
	}
	glideU := fh.GlideFraction(c.Now(), c.Preferences().ReduceMotion)
	glidingDown := fh != nil && fh.Glide != nil && fh.Glide.OriginY > 0 && glideU < 1 && liveStatus && !c.Preferences().ReduceMotion
	var glideFn func(ui.Rect) ui.Transform
	if glidingDown {
		glideFn = mobileIndicatorGlideTransformFunc(list, timeline, fh.Glide.OriginY, fh.Glide.OriginScrollY, 0, glideU, false, c.Preferences().ReduceMotion)
	}
	heading.Children(func() {
		lineKey := header.Key("line")
		line := ui.Row(lineKey).MinWidth(0).MinHeight(lineHeight).Shrink(1).AlignItems(ui.Baseline).Gap(mobileToolSummaryGap).PassThrough()
		if (streaming || turnStillActive) && settledHeadingAlpha < 1 {
			line.Opacity(settledHeadingAlpha)
		}
		var sweep *mobileToolSweep
		if liveProgress > 0 {
			sweep = mobileSmoothedToolSweep(lineKey, line, timeline, liveState.phase, liveProgress, glidingDown)
		}
		line.Children(func() {
			mobileIndicatorIconCrossfade(lineKey, toolThinkingSymbol, summaryName, font, settledIconAlpha, liveProgress, sweep, liveState.phase, glideFn)
			if liveStatus {
				metaRow := ui.Row(lineKey.Key("reasoning-live-meta")).MinWidth(0).Shrink(1).Gap(mobileToolSummaryGap).AlignItems(ui.Baseline)
				if glidingDown && glideFn != nil {
					metaRow.TransformFunc(glideFn)
				}
				metaRow.Children(func() {
					fromLabel := fh.FromLabel()
					if fh != nil && fromLabel != "" && fromLabel != displayName && fhU < 1 {
						mobileIndicatorCrossfadeLabel(lineKey.Key("title"), fromLabel, displayName, mobileToolTextSize, fhU, sweep)
					} else {
						if fh != nil && fromLabel == displayName {
							fh.ClearLabel()
							if fh.Glide == nil && timeline != nil {
								timeline.clearIndicatorHandoff(item.ID)
							}
						}
						ui.Column(lineKey.Key("title-box")).MinWidth(0).Shrink(1).Children(func() {
							sweep.captionSized(lineKey.Key("title"), displayName, mobileToolTextSize, ui.ContentTransition{Animation: &morphAnim})
						})
					}
					if liveState.started != nil && !liveState.started.IsZero() {
						clockKey := lineKey.Key("elapsed")
						slot := ui.Row(clockKey).AlignItems(ui.Baseline)
						slot.Children(func() { mobileClock(clockKey, *liveState.started, nil, font, sweep) })
					}
				})
			} else {
				ui.Column(lineKey.Key("title-box")).MinWidth(0).Shrink(1).Children(func() {
					sweep.captionSized(lineKey.Key("title"), displayName, mobileToolTextSize, ui.ContentTransition{Animation: &morphAnim})
				})
			}
			if !liveStatus {
				clockOpacity := float32(0)
				if liveProgress > 0 && liveState.started != nil && !liveState.started.IsZero() {
					clockOpacity = max(0, (liveProgress-.45)/.55)
				}
				metaOpacity := float32(1)
				if liveProgress > 0 {
					metaOpacity = max(0, min(1, (.75-liveProgress)/.75))
				}
				if clockOpacity > 0 || status != "" || hasBody {
					trailing := ui.Row(lineKey.Key("trailing-slot")).MinHeight(lineHeight).Shrink(0).AlignItems(ui.Baseline)
					if clockOpacity > 0 {
						clockFont := font
						clockFont.Features = "tnum"
						clockWidth, _ := ui.ShapeText(mobileElapsed(c.Now().Sub(*liveState.started).Milliseconds()), clockFont, 0).Size()
						trailing.MinWidth(clockWidth + mobileToolSummaryGap)
					}
					trailing.Children(func() {
						if status != "" || hasBody {
							meta := ui.Row(lineKey.Key("settled-meta")).Gap(mobileToolSummaryGap).Shrink(0).AlignItems(ui.Baseline).Opacity(metaOpacity)
							meta.Children(func() {
								if status != "" {
									oneLine(lineKey.Key("tool-outcome"), status, mobileToolTextSize, p.secondary).Font(font.Family).Shrink(0).FixedLineHeight(lineHeight).
										ContentTransition(ui.ContentTransition{Animation: &mobileTitleMotion})
								}
								if hasBody {
									angle := -90 * (1 - mobileToolReveal(c, heading, visible, mark != nil))
									paintMobileToolChevron(lineKey.Key("chevron"), summaryName, font, angle, sweep)
								}
							})
						}
						if clockOpacity > 0 {
							clockKey := lineKey.Key("elapsed")
							slot := ui.Row(clockKey).Absolute().Left(0).Top(0).AlignItems(ui.Baseline).Opacity(clockOpacity)
							slot.Children(func() { mobileClock(clockKey, *liveState.started, nil, font, sweep) })
						}
					})
				}
			}
		})
	})
	bodyFont := font
	bodyLineHeight := lineHeight
	bodyKey := c.Key("body")
	bodyFrame := ui.Column(bodyKey).FillWidth().Shrink(0).Clip()
	bodyDur := mobileReasoningMorph
	if mark != nil {
		bodyDur = 0
	}
	if delta := conversationui.AnimatedContentHeight(bodyKey, bodyFrame, visible, visible, bodyDur, func() float32 {
		ui.Column(bodyKey.Key("stack")).AlignSelf(ui.Stretch).MinWidth(0).Gap(7).Margin(0, 0, 0, mobileToolGlyphSlot/2).Padding(mobileToolRowGap, 0, 0, mobileToolGlyphSlot/2+6).BorderStartWidth(1).BorderColor(p.line).Children(func() {
			if item.Text != "" {
				row := bodyKey.Key("tool-summary")
				block := ui.Column(row).FillWidth()
				animateToolResultBlock(bodyKey, block)
				block.Children(func() {
					a.reasoningMarkdown(row, parent, session, &rs.presented, item.Text, live, fresh, p.secondary, bodyFont, bodyLineHeight, mark)
				})
			}
			type fileKey struct {
				path       string
				occurrence int
			}
			files := make(map[string]int, len(item.Files))
			for _, file := range item.Files {
				row := bodyKey.Key(fileKey{file.Path, files[file.Path]})
				files[file.Path]++
				block := ui.Column(row)
				animateToolResultBlock(bodyKey, block)
				block.Children(func() { a.transcriptFile(row, file, false) })
			}
			var nonTextParts []domain.ContentPart
			var presentedParts []string
			for i, part := range item.Parts {
				if part.Attachment == nil && (part.Kind == "" || part.Kind == "text") && part.Text != "" {
					if rs.partPresented == nil {
						rs.partPresented = make(map[int]string)
					}
					prev := rs.partPresented[i]
					row := bodyKey.Key(fmt.Sprintf("reasoning-part:%d", i))
					block := ui.Column(row).FillWidth().Gap(3)
					animateToolResultBlock(bodyKey, block)
					block.Children(func() {
						if part.Label != "" {
							label(row, part.Label, captionTextSize, p.secondary).Selectable()
						}
						a.reasoningMarkdown(row, parent, session, &prev, part.Text, live, fresh, p.secondary, bodyFont, bodyLineHeight, mark)
					})
					rs.partPresented[i] = prev
					if trimmed := strings.TrimSpace(prev); trimmed != "" {
						presentedParts = append(presentedParts, trimmed)
					}
				} else {
					nonTextParts = append(nonTextParts, part)
				}
			}
			if item.Text == "" && len(presentedParts) > 0 {
				rs.presented = strings.Join(presentedParts, "\n\n")
			}
			a.contentParts(bodyKey, parent, session, nonTextParts)
			if item.Truncated {
				note := label(bodyKey.Key("tool-truncated"), "内容过长，已截断显示", captionTextSize, p.secondary)
				animateToolResultBlock(bodyKey, note)
			}
		})
		return 0
	}); delta != 0 && list != nil {
		list.FollowAnimation = nil
	}
	if timeline != nil {
		if snap, ok := timeline.standalone[item.ID]; ok {
			bodyReported, bodyNatural, collapseStarted, collapseDuration := conversationui.ContentHeightCollapseState(bodyFrame)
			bodyFraction := float32(0)
			if bodyNatural > 0 {
				bodyFraction = min(1, max(0, bodyReported/bodyNatural))
			} else if visible {
				bodyFraction = 1
			}
			snap.openFraction = bodyFraction
			snap.bodyReported = bodyReported
			snap.bodyNatural = bodyNatural
			snap.collapseStarted = collapseStarted
			snap.collapseDuration = collapseDuration
			snap.capturedAt = c.Now()
			snap.lineHeight = lineHeight
			snap.wasOpen = visible || bodyReported > 0.5
			timeline.standalone[item.ID] = snap
		}
	}
}

func isMobileInlineWait(item domain.Item) bool {
	return item.Presentation == "wait" && item.Name != "Monitor"
}

func mobileToolStatus(item domain.Item, p colors) (string, ui.Color, bool) {
	if nonExec := mobileNonExecutionLabel(item.NonExecutionKind); nonExec != "" {
		return nonExec, p.secondary, false
	}
	if item.Final && item.ExitCode != nil && *item.ExitCode != 0 {
		return fmt.Sprintf("退出码 %d", *item.ExitCode), p.danger, true
	}
	switch item.Status {
	case "", "completed":
		return "", ui.Color{}, false
	case "starting":
		return "正在启动", p.secondary, false
	case "running":
		return "进行中", p.secondary, false
	case "failed":
		return "调用失败", p.danger, true
	case "declined":
		return "已拒绝", p.warning, true
	case "interrupted":
		return "已中断", p.warning, true
	case "stopped":
		return "已停止", p.warning, true
	case "unknown":
		return "状态未知", p.secondary, false
	default:
		return "", ui.Color{}, false
	}
}

func (a *mobileApp) toolItem(c *ui.Context, parent *mygo.Window, session domain.Session, item domain.Item, open *bool, mark *markdown.RangeDecoration, grouped bool, list *ui.ListState, anchors ...func()) ui.Element {
	return a.toolItemWithTitle(c, parent, session, item, nil, open, mark, grouped, list, anchors...)
}

func (a *mobileApp) toolItemWithTitle(c *ui.Context, parent *mygo.Window, session domain.Session, item domain.Item, titleInfo *conversationui.ToolTitleInfo, open *bool, mark *markdown.RangeDecoration, grouped bool, list *ui.ListState, anchors ...func()) ui.Element {
	if item.SystemNotice != nil {
		row := ui.Column(c).FillWidth()
		row.Children(func() { a.mobileSystemNoticeItem(c, item) })
		return row
	}
	if item.AutoApprovalReview != nil {
		row := ui.Column(c).FillWidth()
		row.Children(func() { a.mobileAutoApprovalReviewCard(c, item) })
		return row
	}
	if item.PlanProposal != nil {
		row := ui.Column(c).FillWidth()
		row.Children(func() { a.mobileProposedPlanCard(c, parent, session, item, parent != nil) })
		return row
	}
	if item.McpApp != nil && item.Kind != "tool" {
		row := ui.Column(c).FillWidth()
		row.Children(func() { a.mobileMcpAppSurfaceCard(c, item) })
		return row
	}
	item = conversationui.ToolForDisplay(conversationui.ReasoningForDisplay(item))
	p := palette(c)
	var info conversationui.ToolTitleInfo
	if titleInfo != nil {
		info = *titleInfo
	} else {
		info = conversationui.ParseToolTitle(item)
	}
	name, inlineFile := info.Full(), info.InlinePath
	presentation := item.Presentation
	if domain.ReasoningSummary(item) {
		presentation = "reasoning"
	}
	if presentation == "reasoning" && name == "" {
		name = "思考摘要"
		info.Target = name
	}
	if name == "" {
		name = "工具活动"
		info.Target = name
	}
	isCommand := commandTool(item)
	cmd := conversationui.ToolCommand(item)
	symbol := mobileToolItemIconWithTitle(item, info)
	size := float32(captionTextSize)
	if grouped {
		size = mobileToolTextSize
	}
	font := mobileStatusFont(c, size)
	lineHeight := mobileStatusLineHeight(font)
	inlineWait := isMobileInlineWait(item)
	status, statusColor, issue := mobileToolStatus(item, p)
	duration := ""
	if inlineWait {
		for _, part := range item.Parts {
			if part.Kind == "text" && part.Label == "时长" && part.Text != "" {
				duration = part.Text
				break
			}
		}
	}
	text, parts, raw := conversationui.ToolResult(item)
	hasText := text != ""
	if isCommand {
		hasText = conversationui.CommandOutputText(item) != ""
	}
	hasBody := !inlineWait && (hasText || len(parts) != 0 || len(raw) != 0 || len(item.Files) != 0 ||
		item.Cwd != "" || len(item.Locations) != 0 || len(item.SearchResults) != 0 || item.UserFeedback != "" ||
		item.McpApp != nil || item.Truncated)
	if open == nil {
		open = ui.Local(c.Root(), "tool:"+session.ID+":"+item.ID, func() bool {
			return !item.Final && !a.model.Preferences.CollapseLatestTools
		})
	}
	compactWidth, _ := c.Size()
	omitMeta := compactWidth > 0 && compactWidth < 430 && info.Target != ""
	twoTone := item.Kind == "tool" && !inlineWait
	verbColor := p.secondary
	targetColor := p.ink
	if grouped {
		targetColor = p.secondary
	}
	if twoTone {
		verbColor = p.toolVerb
		targetColor = p.toolTarget
	}
	var disclosureProgress float32
	children := func() {
		if !grouped {
			mobileToolGlyph(c, symbol, name, font)
		}
		var spans []ui.Span
		if info.Verb != "" {
			vColor := verbColor
			if info.Target == "" {
				vColor = targetColor
			}
			spans = append(spans, ui.Span{Text: info.Verb, Color: vColor})
		}
		if info.Verb != "" && info.Target != "" {
			sep := info.Separator
			if sep == "" {
				sep = " "
			}
			spans = append(spans, ui.Span{Text: sep, Color: verbColor})
		}
		if info.Target != "" {
			targetSpan := ui.Span{Text: info.Target, Color: targetColor}
			if twoTone && info.CodeTarget {
				if cf := a.codeFont(); cf != "" {
					targetSpan.Font = cf
				}
			}
			spans = append(spans, targetSpan)
		}
		if info.Meta != "" && !omitMeta {
			prefix := " · "
			if len(spans) == 0 {
				prefix = ""
			}
			spans = append(spans, ui.Span{Text: prefix + info.Meta, Color: verbColor})
		}
		if len(spans) == 0 {
			spans = []ui.Span{{Text: name, Color: targetColor}}
		}
		var title ui.Element
		if len(spans) == 1 && spans[0].Font == "" {
			title = label(c, spans[0].Text, size, spans[0].Color).Font(font.Family).FixedLineHeight(lineHeight).MinWidth(0).Shrink(1)
		} else {
			title = ui.RichText(c, spans...).Font(font.Family).FontSize(font.Size).FixedLineHeight(lineHeight).TextColor(targetColor).MinWidth(0).Shrink(1)
		}
		if duration != "" {
			title.SingleLine().Ellipsis("…")
			oneLine(c, duration, size, p.secondary).Shrink(0).FixedLineHeight(lineHeight)
		} else if isCommand && info.Verb == "" && info.CodeTarget {
			title.MaxLines(2).Ellipsis("…")
		} else {
			title.SingleLine().Ellipsis("…")
		}
		if status != "" && !(grouped && isCommand && !issue) {
			oneLine(c.Key("tool-outcome"), status, size, statusColor).Shrink(0).FixedLineHeight(lineHeight).
				Transition(mobileFeedbackFade(mobileReplyFade)).
				ContentTransition(ui.ContentTransition{Animation: &mobileTitleMotion})
		}
		if !inlineWait && item.Final && item.DurationMS != nil && *item.DurationMS > 0 {
			if dur := mobileFormatCompactDuration(*item.DurationMS); dur != "" {
				oneLine(c.Key("tool-duration"), dur, size, p.secondary).FontFeatures("tnum").Shrink(0).FixedLineHeight(lineHeight)
			}
		}
		if hasBody {
			if grouped {
				paintMobileToolChevron(c.Key("chevron"), name, font, -90*(1-disclosureProgress), nil)
			} else {
				transcriptSymbol(c.Key("chevron"), downSymbol, name, font, 12, p.secondary).Transform(ui.Rotation(-90 * (1 - disclosureProgress)))
			}
		}
	}
	var heading ui.Element
	if hasBody {
		value := status
		disclosure := "已折叠"
		if *open {
			disclosure = "已展开"
		}
		if value == "" {
			value = disclosure
		} else {
			value += " · " + disclosure
		}
		heading = ui.ButtonBase(c).MinHeight(mobileTapSize(c)).AlignSelf(ui.Start).Gap(6).AlignItems(ui.Baseline).
			Role(ui.RoleButton).Label(name).Value(value).OnClick(func() {
			if len(anchors) > 0 {
				anchors[0]()
			}
			*open = !*open
			if *open {
				a.previewCommandOpened(session.ID, item.ID)
			}
		})
	} else {
		heading = ui.Row(c).MinHeight(28).Gap(6).AlignItems(ui.Baseline)
	}
	if hasBody {
		disclosureProgress = mobileToolReveal(c, heading, *open, mark != nil)
	}
	if grouped {
		heading.MinHeight(lineHeight).AlignSelf(ui.Stretch).MarginStart(mobileToolTextColumn).AlignItems(ui.Baseline).Justify(ui.Start)
		mobileToolGlyph(c.Key("timeline-icon"), symbol, name, font).Absolute().Left(mobileToolTimelineInset).Top(0)
	}
	var command *mobileCommandOutput
	if isCommand {
		command = ui.Local(heading, "command-output", func() mobileCommandOutput { return mobileCommandOutput{} })
		if cmd != "" {
			heading.ContextMenu(func(menu *ui.Menu) {
				if menu.Item("复制命令").Chosen() {
					copyTextWithFeedback(c, "copy-command", cmd, "已复制命令")
				}
			})
		}
		if !hasBody || !*open {
			command.render(c, item, false, nil, name, a.codeFont())
		}
	}
	heading.Children(children)
	visible := hasBody && *open
	var rawHeightDelta float32
	build := func(c *ui.Context) {
		rawHeightDelta = 0
		block := ui.Column(c).FillWidth().Gap(8)
		if grouped {
			block.Padding(8, 0, 0, mobileToolTextColumn)
		} else if isCommand {
			block.Padding(8, 0, 0, 0)
		} else {
			block.Padding(4, 0, 8, 10).BorderStartWidth(1).BorderColor(p.line)
		}
		block.Children(func() {
			a.mobileToolMetadata(c, item)
			reasoning := domain.ReasoningSummary(item)
			bodyFont := mobileStatusFont(c, captionTextSize)
			bodyLineHeight := mobileStatusLineHeight(bodyFont)
			if command != nil {
				command.render(c.Key("command-output"), item, true, mark, name, a.codeFont())
			} else if text != "" {
				row := c.Key("tool-summary")
				block := ui.Column(row).FillWidth()
				animateToolResultBlock(c, block)
				if reasoning {
					block.Children(func() {
						a.reasoningMarkdown(row, parent, session, nil, text, false, false, p.secondary, bodyFont, bodyLineHeight, mark)
					})
				} else {
					block.Children(func() { toolResultText(row, text, mark) })
				}
			}
			type fileKey struct {
				path       string
				occurrence int
			}
			files := make(map[string]int, len(item.Files))
			for _, file := range item.Files {
				row := c.Key(fileKey{file.Path, files[file.Path]})
				files[file.Path]++
				block := ui.Column(row)
				animateToolResultBlock(c, block)
				block.Children(func() { a.transcriptFile(row, file, inlineFile != "") })
			}
			if reasoning {
				var nonTextParts []domain.ContentPart
				for i, part := range parts {
					if part.Attachment == nil && (part.Kind == "" || part.Kind == "text") && part.Text != "" {
						row := c.Key(fmt.Sprintf("reasoning-part:%d", i))
						block := ui.Column(row).FillWidth().Gap(4)
						animateToolResultBlock(c, block)
						block.Children(func() {
							if part.Label != "" {
								label(row, part.Label, mobileToolTextSize, p.secondary).FixedLineHeight(18 * c.Preferences().TextScale).Selectable()
							}
							a.reasoningMarkdown(row, parent, session, nil, part.Text, false, false, p.secondary, bodyFont, bodyLineHeight, mark)
						})
					} else {
						nonTextParts = append(nonTextParts, part)
					}
				}
				a.contentParts(c, parent, session, nonTextParts)
			} else {
				a.contentParts(c, parent, session, parts)
			}
			if len(raw) != 0 {
				rawContext := c.Key("raw-tool-result")
				rawPanel := ui.Column(rawContext).FillWidth()
				expanded := ui.Local(rawPanel, "expanded", func() bool { return false })
				rawPanel.Children(func() {
					const title = "查看原始结果"
					button := transcriptDisclosure(mobileButton(rawContext.Key("disclosure"), title, func() {
						*expanded = !*expanded
					})).AlignItems(ui.Baseline).Gap(6).Expanded(*expanded)
					if grouped {
						button.MinHeight(lineHeight)
					}
					progress := mobileToolReveal(rawContext, button, *expanded, mark != nil)
					button.Children(func() {
						label(rawContext, title, size, p.secondary).FixedLineHeight(lineHeight)
						paintMobileToolChevron(rawContext.Key("chevron"), title, font, -90*(1-progress), nil)
					})
					rawHeightDelta = toolResultPanel(rawContext.Key("body"), *expanded, mark != nil, nil, func(body *ui.Context) {
						a.contentParts(body, parent, session, raw)
					})
				})
			}
			if item.Truncated {
				note := label(c.Key("tool-truncated"), "内容过长，已截断显示", size, p.secondary)
				animateToolResultBlock(c, note)
			}
		})
	}
	body := c.Key(toolResultBodyKey(item.ID))
	if grouped && hasBody {
		frame := ui.Column(body).FillWidth().Shrink(0).Clip()
		if delta := conversationui.AnimatedContentHeight(body, frame, visible, visible, mobileToolDisclosureDuration, func() float32 {
			build(body.Key("result"))
			return rawHeightDelta
		}); delta != 0 && list != nil {
			list.FollowAnimation = nil
		}
		return heading
	}
	if delta := toolResultPanel(body, visible, mark != nil, nil, build); delta != 0 && list != nil {
		list.FollowAnimation = nil
	}
	return heading
}

// Resize the measured list content so the following rows move with it.
// The intrinsic stack stays at full width inside the growing clip.
func toolResultPanel(c *ui.Context, visible, immediate bool, progress *float32, build func(*ui.Context), viewport ...float32) float32 {
	frame := ui.Column(c).FillWidth().Shrink(0).Clip()
	type measurement struct {
		width, height float32
		baseline      bool
		probing       bool
	}
	size := ui.Local(frame, "tool-result-panel", func() measurement { return measurement{baseline: visible} })
	previous := ui.Local(frame, "reported-height", func() float32 { return -1 })
	target := float32(0)
	if visible || progress != nil {
		target = size.height
	}
	shown := target
	if immediate || c.Preferences().ReduceMotion || progress != nil && *progress < 1 {
		frame.Jump("height", target)
	} else {
		shown = frame.AnimateTo("height", target, ui.Animation{Duration: mobileToolDisclosureDuration})
	}
	if progress != nil {
		if len(viewport) > 0 && viewport[0] > 0 && *progress < 1 {
			shown = min(shown, viewport[0])
		}
		shown *= *progress
	}
	// While fully open the group takes the real height of its animated
	// children. The parent only owns clipping during group disclosure.
	naturalFlow := progress != nil && visible && *progress >= 1
	if !naturalFlow && (!visible || size.height > 0 || !size.baseline) {
		frame.Height(shown)
	}
	if !visible && shown <= 0 {
		size.probing = false
		delta := float32(0)
		if *previous > 0 {
			delta = -*previous
		}
		*previous = 0
		return delta
	}
	frame.Children(func() {
		body := c.Key("measured")
		content := ui.Column(body).FillWidth().Shrink(0).Disabled(!visible).DimDisabled(false)
		if !naturalFlow && (size.height > 0 || !size.baseline) {
			content.Absolute().Left(0).Right(0).Top(0)
		}
		invalidate := c.Services().Invalidate
		measure := func(r ui.Rect) {
			if r.H <= 0 || r.W <= 0 {
				return
			}
			size.probing = false
			resized := size.width != 0 && math.Abs(float64(size.width-r.W)) > .5
			if resized || size.height == 0 && size.baseline {
				frame.Jump("height", r.H)
			}
			if resized || math.Abs(float64(size.height-r.H)) > .5 {
				size.width, size.height = r.W, r.H
				invalidate()
			}
		}
		content.DrawOver(func(_ *ui.Painter, r ui.Rect) { measure(r) })
		content.Children(func() { build(body) })
		if size.height == 0 && !size.baseline {
			// A zero-height clip has layout bounds before it starts painting.
			// Probe at most one frame when empty so zero-height content does not spin.
			measure(content.LayoutBounds())
			if size.height > 0 {
				size.probing = false
				c.AnimationFrame()
			} else if !size.probing {
				size.probing = true
				c.AnimationFrame()
			} else {
				size.probing = false
			}
		} else {
			size.probing = false
		}
	})
	delta := float32(0)
	if size.height > 0 {
		if *previous >= 0 {
			delta = shown - *previous
		}
		*previous = shown
	}
	return delta
}

func (a *mobileApp) transcriptFile(c *ui.Context, file domain.FileChange, inlineName bool) {
	p := palette(c)
	kind := map[string]string{"add": "新增", "delete": "删除", "update": "修改"}[file.Kind]
	if file.Destination != "" {
		kind = "移动"
	}
	section := ui.Column(c).Gap(4)
	section.Children(func() {
		if !inlineName {
			ui.Row(c).Gap(8).AlignItems(ui.Baseline).Children(func() {
				label(c, file.Path, captionTextSize, p.ink).Font("monospace").MinWidth(0).Grow(1).Selectable()
				if kind != "" {
					label(c, kind, captionTextSize, p.secondary).Shrink(0)
				}
			})
		}
		if file.Destination != "" {
			label(c, file.Destination, captionTextSize, p.secondary).Font("monospace").Selectable()
		}
		a.transcriptPatch(c.Key("file-patch"), file)
	})
}

func (a *mobileApp) transcriptPatch(c *ui.Context, file domain.FileChange) {
	if file.Patch == "" {
		return
	}
	p := palette(c)
	section := ui.Column(c)
	section.Children(func() {
		type patchView struct {
			source, kind string
			diff         editor.DiffState
			height       float32
			measured     bool
			expanded     bool
		}
		patch := ui.Local(section, "patch", func() patchView { return patchView{} })
		if patch.source != file.Patch || patch.kind != file.Kind {
			patch.source, patch.kind = file.Patch, file.Kind
			patch.diff = editor.DiffState{Layout: editor.DiffUnified, Wrap: true, TextSelection: true}
			patch.height, patch.measured, patch.expanded = 0, false, false
			switch file.Kind {
			case "add":
				patch.diff.Old, patch.diff.New = editor.NewBuffer(""), editor.NewBuffer(file.Patch)
			case "delete":
				patch.diff.Old, patch.diff.New = editor.NewBuffer(file.Patch), editor.NewBuffer("")
			default:
				if patches, err := editor.ParsePatch(file.Patch); err == nil && len(patches) != 0 && len(patches[0].Hunks) != 0 {
					patches[0].OldName, patches[0].NewName = file.Path, file.Path
					patch.diff.SetPatch(patches[0])
				}
			}
		}
		diff := &patch.diff
		if diff.Old == nil || diff.New == nil {
			a.codeResult(c, file.Patch)
			return
		}
		diff.Theme = editor.DefaultTheme(c.Theme())
		diff.Theme.Background, diff.Theme.Text = p.inset, p.ink
		diff.Theme.Added, diff.Theme.Deleted = p.active, p.diffRemoved
		diff.Theme.AddedBackground, diff.Theme.DeletedBackground = p.diffAddedFill, p.diffRemovedFill
		diff.Font = ui.Font{Family: a.codeFont(), Size: captionTextSize * c.Preferences().TextScale}
		const maxCollapsedHeight = 200
		const maxExpandedHeight = 640
		if patch.height == 0 {
			_, deleted := diff.Stats()
			patch.height = max(24, float32(diff.New.LineCount()+deleted+1)*20)
		}
		limit := float32(maxCollapsedHeight)
		if patch.expanded {
			limit = maxExpandedHeight
		}
		targetHeight := min(limit, patch.height)
		patchContainer := ui.Column(c.Key("patch-diff-box")).FillWidth().Clip()
		var displayHeight float32
		if c.Preferences().ReduceMotion || !patch.measured {
			displayHeight = patchContainer.Jump("patch-height", targetHeight)
		} else {
			displayHeight = patchContainer.AnimateTo("patch-height", targetHeight, ui.Animation{Duration: mobileReplyFade, Ease: ui.EaseOut})
		}
		invalidate := c.Services().Invalidate
		patchContainer.Height(displayHeight).Children(func() {
			editor.DiffView(c, diff).FillWidth().Height(displayHeight).Label("文件补丁：" + file.Path).
				DrawOver(func(_ *ui.Painter, _ ui.Rect) {
					if patch.measured {
						return
					}
					if measured := diff.ContentHeight(); measured > 0 {
						patch.measured = true
						next := max(24, measured)
						if math.Abs(float64(next-patch.height)) > 2 {
							patch.height = next
							invalidate()
						}
					}
				})
		})
		if patch.height > maxCollapsedHeight+4 {
			toggle := "展开完整补丁"
			if patch.expanded {
				toggle = "收起补丁"
			}
			action(c.Key("toggle-patch"), toggle, func() {
				patch.expanded = !patch.expanded
				invalidate()
			}).AlignSelf(ui.Start).PaddingX(0)
		}
	})
}
