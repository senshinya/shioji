//go:build ios || android

package main

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown"

	"shioji/internal/conversationui"
	"shioji/internal/domain"
	"shioji/internal/mobileclient"
)

func (a *mobileApp) transcriptMarkdown(parent *mygo.Window, source domain.Session, text string, size float32, mark *markdown.RangeDecoration, list *mobileTranscriptList) {
	if text == "" {
		return
	}
	a.drawTranscriptMarkdown(parent, source, size, mark, func(options *markdown.Options) {
		markdown.View(text, options).Selectable()
	}, &mobileEmbedLayout{list: list})
}

func (a *mobileApp) drawTranscriptMarkdown(parent *mygo.Window, source domain.Session, size float32, mark *markdown.RangeDecoration, draw func(*markdown.Options), heightOwner ...*mobileEmbedLayout) {
	c := ui.Current()
	frame := ui.Column().Key("transcript-markdown").Style(s.Width(s.Fill))
	options := &markdown.Options{
		WrapCode: true,
		DecorateRange: func() *markdown.RangeDecoration {
			return mark
		},
		TableExportCSV: func(csvText string) {
			c.WriteClipboard(csvText)
			c.AddToast(ui.Toast{ID: "csv-export", Title: "已复制 CSV 表格数据", Timeout: 1600 * time.Millisecond})
		},
		Theme: mobileMarkdownTheme(markdown.Theme{
			FontSize:     size * ui.Untrack(c.Preferences).TextScale,
			CodeFont:     a.codeFont(),
			BlockSpacing: transcriptItemGap / float32(bodyTextSize),
			ItemSpacing:  .15,
		}),
	}
	layout := &mobileEmbedLayout{}
	if len(heightOwner) > 0 {
		layout = heightOwner[0]
	}
	layout.owner = conversationui.CurrentContentHeight()
	a.bindMobileFileLinks(parent, source, "", options)
	a.bindMobileMarkdownImages(parent, source, "", options, layout)
	a.bindMobileDiagrams(frame, "", options, &layout.diagramDelta)
	frame.Children(func() { draw(options) })
}

func (a *mobileApp) contentParts(parent *mygo.Window, session domain.Session, parts []domain.ContentPart, lists ...*mobileTranscriptList) {
	var list *mobileTranscriptList
	if len(lists) > 0 {
		list = lists[0]
	}
	c := ui.Current()
	scale := ui.Untrack(c.Preferences).TextScale
	errBg := s.LightDark(lightColors.danger.Alpha(0.08), darkColors.danger.Alpha(0.08))
	errBorder := s.LightDark(lightColors.danger.Alpha(0.28), darkColors.danger.Alpha(0.28))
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
		result := ui.Column().Key(key).Style(s.Width(s.Fill), s.Gap(4))
		animateToolResultBlock(result)
		result.Children(func() {
			if part.Label != "" && !(part.Kind == "audio" && part.Attachment != nil) {
				label(part.Label, mobileToolTextSize, mobilePalette.secondary).Style(s.FixedLineHeight(18 * scale)).Selectable()
			}
			if part.Attachment != nil {
				item := *part.Attachment
				if imageAttachment(item) {
					a.transcriptImageAttachment(parent, session, item, false, list)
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
				mobileDetailRow(name, subtitle, action+name, fileCodeSymbol, open, nil)
				return
			}
			switch part.Kind {
			case "markdown":
				if part.Text != "" {
					a.drawTranscriptMarkdown(parent, session, captionTextSize, nil, func(options *markdown.Options) {
						markdown.View(part.Text, options).Selectable()
					}, &mobileEmbedLayout{list: list})
				}
			case "code":
				if part.Text != "" {
					a.codeViewportView("", part.Text, structuredCodeHeight, nil, nil, nil)
				}
			case "error":
				if part.Text != "" {
					ui.Column().Key("error-part").Style(s.Width(s.Fill), s.Padding(6, 9), s.Radius(8), s.Background(errBg), s.BorderWidth(1), s.BorderColor(errBorder)).Children(func() {
						label(part.Text, captionTextSize, mobilePalette.danger).Selectable()
					})
				}
			case "protected":
				msg := strings.TrimSpace(part.Text)
				if msg == "" {
					msg = "受保护内容（已隐藏）"
				}
				ui.Row().Key("protected-part").Style(s.Width(s.Fill), s.Gap(6), s.Padding(6, 9), s.Radius(8), s.Background(mobilePalette.inset), s.BorderWidth(1), s.BorderColor(mobilePalette.line), s.Align(s.Center)).Children(func() {
					ui.Icon(permissionSymbol).Key("icon").Style(s.Width(12), s.Height(12), s.TextColor(mobilePalette.secondary), s.NoShrink(true)).PassThrough(true)
					label(msg, captionTextSize, mobilePalette.secondary).Style(s.Grow(1), s.MinWidth(0))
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
					ui.Row().Key("resource-chip").Style(s.Width(s.Fill), s.Gap(6), s.Padding(5, 8), s.Radius(8), s.Background(mobilePalette.inset), s.BorderWidth(1), s.BorderColor(mobilePalette.line), s.Align(s.Center)).Children(func() {
						oneLine(kindLabel, mobileToolTextSize, mobilePalette.secondary).Style(s.FontWeight(500), s.NoShrink(true))
						oneLine(text, mobileToolTextSize, mobilePalette.ink).Style(s.Font(func() string {
							_ = a.signals().appearanceSig.Get()
							return a.codeFont()
						}), s.Grow(1), s.MinWidth(0)).Selectable()
						if extURL != "" {
							action("打开", func() { mobileOpenExternalURL(extURL) }).Style(s.MinHeight(28), s.Padding(2, 8))
						}
					})
				}
			default:
				if part.Text != "" {
					toolResultText(part.Text, nil)
				}
			}
		})
	}
}

func animateToolResultBlock(block ui.Element) {
	c := ui.Current()
	if ui.Untrack(c.Preferences).ReduceMotion {
		block.Style(
			s.Enter(s.Opacity(0)),
			s.Exit(s.Opacity(0)),
			ui.Animate(&ui.Transition{
				Animation: ui.Animation{Duration: 100 * time.Millisecond, Ease: ui.EaseOut},
				Opacity:   true,
			}),
		)
		return
	}
	block.Style(
		s.Enter(s.Opacity(0)),
		s.Exit(s.Opacity(0)),
		ui.Animate(&ui.Transition{
			Animation: ui.Animation{Duration: mobilePanelDuration, Ease: ui.EaseOut},
			Position:  true,
			Opacity:   true,
		}),
	)
}

func toolResultText(text string, mark *markdown.RangeDecoration) {
	c := ui.Current()
	scale := ui.Untrack(c.Preferences).TextScale
	ui.Column().Style(s.Width(s.Fill)).Children(func() {
		value := ui.Text(text).Style(
			s.Width(s.Fill),
			s.Wrap(true),
			s.FontSize(captionTextSize*scale),
			s.FixedLineHeight(20*scale),
			s.TextColor(mobilePalette.secondary),
		).Selectable().Label(text)
		decorateTranscriptText(value, text, mark, nil)
	})
}

func snapshotSize(size int64) string {
	if size < 1024 {
		return fmt.Sprintf("%d 字节", size)
	}
	return fmt.Sprintf("%.1f KB", float64(size)/1024)
}

func (a *mobileApp) transcriptUserBubble(parent *mygo.Window, session domain.Session, item domain.Item, runs []mobileclient.SentMessageRun, mark *markdown.RangeDecoration, motion *mobileSendScroll, morphing bool) {
	bubble := mobileUserBubble()
	if item.Kind == "user" && item.Status == "failed" {
		bubble.Style(
			s.BorderWidth(1),
			s.BorderColor(s.LightDark(lightColors.danger.Alpha(0.28), darkColors.danger.Alpha(0.28))),
			ui.LiveOpacity(0.78),
		)
	}
	switch {
	case a.asyncAnswers.Bubble(bubble, item, mobilePalette.inset, 18):
	case motion != nil && motion.bubbleActive(item.ID):
		motion.bubble(bubble, item.ID)
	case morphing:
		bubble.Style(mobileHistoryBubbleMotion)
	}
	bubble.Children(func() {
		if item.Kind == "command" {
			text := item.Name
			if text == "" {
				text = sentMessageText(runs)
			}
			label(text, float32(a.model.Preferences.ReplySize), mobilePalette.ink).Style(
				s.LineHeight(transcriptLeading),
				s.Font(func() string {
					_ = a.signals().appearanceSig.Get()
					return a.codeFont()
				}),
			).Selectable()
		} else {
			a.sentMessageBody(parent, session, runs, item.Text, mark)
		}
		for _, attachment := range item.Attachments {
			if parent == nil || attachment.InlineReference() {
				continue
			}
			if imageAttachment(attachment) {
				a.transcriptImageAttachment(parent, session, attachment, true, nil)
				continue
			}
			att := attachment
			action(att.Name, func() {
				a.openAttachment(parent, a.sessionByID(session.ID), att)
			})
		}
	})
}

func (a *mobileApp) codeResult(text string) {
	if text == "" {
		return
	}
	a.codeViewportView("", text, structuredCodeHeight, nil, nil, nil)
}

func (a *mobileApp) requestResult(parent *mygo.Window, session domain.Session, item domain.Item, progress float32, list *mobileTranscriptList) {
	ui.Column().Style(
		s.Gap(6),
		s.Padding(4, 0, 4, 10),
		s.Opacity(progress),
		s.Y(6*(1-progress)),
		s.BorderWidth(s.Pad(0, 0, 0, 1).Logical()),
		s.BorderColor(mobilePalette.line),
	).Label("回答结果").Children(func() {
		if len(item.Parts) == 0 && item.Text != "" {
			label(item.Text, captionTextSize, mobilePalette.secondary).Selectable()
		}
		a.contentParts(parent, session, item.Parts, list)
	})
}

type toolResultBodyKey string

type mobileReasoningLiveState struct {
	phase           time.Time
	caption         string
	started         *time.Time
	liveAnim        *ui.Animated
	settledIconAnim *ui.Animated
	settledHeadAnim *ui.Animated
	disposed        bool
	liveVal         float32
	settledIconVal  float32
	settledHeadVal  float32
}

type mobileReasoningState struct {
	presented       string
	partPresented   map[int]string
	wasLive         bool
	wasEmptyLive    bool
	collapsedByUser bool
	expandedByUser  bool
}

type mobileItemStateKey struct {
	app *mobileApp
	key string
}

var (
	mobileToolOpenStates   = map[mobileItemStateKey]*bool{}
	mobileReasoningStates  = map[mobileItemStateKey]*mobileReasoningState{}
	mobileReasoningLives   = map[mobileItemStateKey]*mobileReasoningLiveState{}
	mobileCommandOutputMap = map[mobileItemStateKey]*mobileCommandOutput{}
)

func (a *mobileApp) toolOpenStateFor(key string, initial bool) *bool {
	sk := mobileItemStateKey{app: a, key: key}
	if ptr := mobileToolOpenStates[sk]; ptr != nil {
		return ptr
	}
	if len(mobileToolOpenStates) > 512 {
		clear(mobileToolOpenStates)
	}
	v := initial
	mobileToolOpenStates[sk] = &v
	return &v
}

func (a *mobileApp) reasoningStateFor(key string) *mobileReasoningState {
	sk := mobileItemStateKey{app: a, key: key}
	if st := mobileReasoningStates[sk]; st != nil {
		return st
	}
	if len(mobileReasoningStates) > 256 {
		clear(mobileReasoningStates)
	}
	st := &mobileReasoningState{}
	mobileReasoningStates[sk] = st
	return st
}

func (a *mobileApp) reasoningLiveStateFor(key string, initialLive bool) *mobileReasoningLiveState {
	sk := mobileItemStateKey{app: a, key: key}
	anim := ui.Animation{Duration: mobileReasoningMorph, Ease: ui.EaseInOut}
	headAnim := ui.Animation{Duration: mobileReplyFade, Ease: ui.EaseOut}
	st := mobileReasoningLives[sk]
	if st == nil {
		if len(mobileReasoningLives) > 256 {
			clear(mobileReasoningLives)
		}
		lv, sv := float32(0), float32(1)
		if initialLive {
			lv, sv = 1, 0
		}
		st = &mobileReasoningLiveState{
			liveVal:        lv,
			settledIconVal: sv,
			settledHeadVal: sv,
		}
		mobileReasoningLives[sk] = st
	} else if st.liveAnim != nil {
		st.liveVal = st.liveAnim.Peek()
		st.settledIconVal = st.settledIconAnim.Peek()
		st.settledHeadVal = st.settledHeadAnim.Peek()
	}
	st.liveAnim = ui.NewAnimated(st.liveVal, anim)
	st.settledIconAnim = ui.NewAnimated(st.settledIconVal, anim)
	st.settledHeadAnim = ui.NewAnimated(st.settledHeadVal, headAnim)
	return st
}

func (a *mobileApp) commandOutputStateFor(key string) *mobileCommandOutput {
	sk := mobileItemStateKey{app: a, key: key}
	if st := mobileCommandOutputMap[sk]; st != nil {
		return st
	}
	if len(mobileCommandOutputMap) > 256 {
		clear(mobileCommandOutputMap)
	}
	st := &mobileCommandOutput{}
	mobileCommandOutputMap[sk] = st
	return st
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

func (a *mobileApp) reasoningMarkdownTheme(color s.Color, font ui.Font, lineHeight float32) *markdown.Theme {
	c := ui.Current()
	scale := ui.Untrack(c.Preferences).TextScale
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
	th := markdown.Theme{
		Font:         font.Family,
		FontSize:     size,
		CodeFont:     a.codeFont(),
		CodeSize:     codeSize,
		LineHeight:   lh,
		Text:         color,
		Muted:        color,
		Strong:       color,
		StrongWeight: 600,
		Code:         color,
		BlockSpacing: blockSpacing,
		ItemSpacing:  0.15,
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
	return mobileMarkdownTheme(th)
}

func (a *mobileApp) reasoningMarkdown(parent *mygo.Window, session domain.Session, presented *string, text string, live, fresh bool, color s.Color, font ui.Font, lineHeight float32, mark *markdown.RangeDecoration) ui.Element {
	c := ui.Current()
	frame := ui.Column().Key("reasoning-markdown").Style(s.AlignSelf(s.Stretch), s.MinWidth(0))
	options := &markdown.Options{
		WrapCode: true,
		DecorateRange: func() *markdown.RangeDecoration {
			return mark
		},
		Theme: a.reasoningMarkdownTheme(color, font, lineHeight),
	}
	a.bindMobileFileLinks(parent, session, "", options)
	a.bindMobileMarkdownImages(parent, session, "", options, &mobileEmbedLayout{owner: conversationui.CurrentContentHeight()})
	a.bindMobileDiagrams(frame, "", options, nil)

	reduceMotion := ui.Untrack(c.Preferences).ReduceMotion
	inherited := presented != nil && *presented != "" && strings.HasPrefix(text, *presented)
	streamThisFrame := false
	switch {
	case reduceMotion:
		options.Reveal = &markdown.Reveal{Unit: markdown.AtOnce, Fade: -1}
	case live:
		initialShown := 0
		if !fresh || inherited {
			if presented != nil && len(*presented) > 0 {
				initialShown = len(*presented)
			} else {
				initialShown = len(text)
			}
		}
		options.Reveal = &markdown.Reveal{Unit: markdown.ByCharacter, Fade: mobileReplyFade, Smooth: true, InitialShown: initialShown}
		streamThisFrame = true
	default:
		options.Reveal = &markdown.Reveal{Unit: markdown.AtOnce, Fade: -1}
	}
	frame.Children(func() {
		if streamThisFrame {
			markdown.Stream(text, !live, options).Key("md").Style(s.Width(s.Fill)).Selectable()
		} else {
			markdown.View(text, options).Key("md").Style(s.Width(s.Fill)).Selectable()
		}
	})
	if presented != nil {
		*presented = text
	}
	return frame
}

func (a *mobileApp) reasoningItem(parent *mygo.Window, session domain.Session, item domain.Item, open *bool, mark *markdown.RangeDecoration, live bool, phaseLabel string, started *time.Time, list *mobileTranscriptList, timeline *mobileToolTimeline, freshArg ...any) {
	c := ui.Current()
	item = conversationui.ReasoningForDisplay(item)
	p := palette()
	summaryName := item.Name
	if summaryName == "" {
		summaryName = "思考摘要"
	}
	font := mobileStatusFont(mobileToolTextSize)
	lineHeight := mobileStatusLineHeight(font)
	hasBody := item.Text != "" || len(item.Parts) != 0 || len(item.Files) != 0 || item.Truncated
	streaming := live && hasBody
	liveStatus := live && !hasBody
	fresh := false
	var liveCaptionFn func() string
	var itemLiveFn func() (domain.Item, bool)
	for _, arg := range freshArg {
		switch v := arg.(type) {
		case bool:
			fresh = v
		case func() string:
			liveCaptionFn = v
		case func() (domain.Item, bool):
			itemLiveFn = v
		}
	}
	stateKey := session.ID + ":" + item.ID
	if open == nil {
		open = a.toolOpenStateFor("tool:"+stateKey, false)
	}
	rs := a.reasoningStateFor(stateKey)
	presentConnected := a.presentationConnected()
	if liveStatus {
		rs.wasEmptyLive = true
	} else if streaming {
		if rs.wasEmptyLive && rs.presented == "" {
			fresh = true
		}
		rs.wasEmptyLive = false
		rs.wasLive = true
	} else if rs.wasLive && presentConnected {
		rs.wasEmptyLive = false
		rs.wasLive = false
		rs.collapsedByUser = false
		if !rs.expandedByUser {
			*open = false
		}
	}
	visible := hasBody && *open
	if streaming || (hasBody && rs.wasLive && !presentConnected && a.connectionPresentation().recovering()) {
		visible = !rs.collapsedByUser
	}
	heading := transcriptDisclosure(ui.ButtonBase().Key("disclosure")).Style(s.MinHeight(lineHeight), s.Align(s.Baseline))
	liveState := a.reasoningLiveStateFor(stateKey, liveStatus)
	var fh *mobileIndicatorHandoff
	var fhU float32 = 1
	if liveStatus && timeline != nil {
		fh, fhU = timeline.activeIndicatorHandoff(item.ID)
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
	settledIconTarget := float32(1)
	settledHeadTarget := float32(1)
	if liveStatus {
		settledIconTarget = 0
		settledHeadTarget = 0
	}
	reduce := ui.Untrack(c.Preferences).ReduceMotion
	if reduce {
		liveState.liveAnim.Jump(target)
		liveState.settledIconAnim.Jump(settledIconTarget)
		liveState.settledHeadAnim.Jump(settledHeadTarget)
	} else if liveStatus {
		if fh != nil {
			liveState.liveAnim.Jump(1)
		} else {
			liveState.liveAnim.Animate(1, morphAnim)
		}
		liveState.settledIconAnim.Jump(0)
		liveState.settledHeadAnim.Jump(0)
	} else if streaming || turnStillActive {
		// Both streaming reasoning and single-packet Final reasoning summaries
		// immediately hand the live green dot down to the footer below.
		liveState.liveAnim.Jump(0)
		liveState.settledIconAnim.Jump(1)
		liveState.settledHeadAnim.Animate(1, ui.Animation{Duration: mobileReplyFade, Ease: ui.EaseOut})
	} else {
		liveState.liveAnim.Animate(0, morphAnim)
		liveState.settledIconAnim.Jump(1 - liveState.liveAnim.Peek())
		liveState.settledHeadAnim.Jump(1)
	}
	liveProgress := liveState.liveAnim.Peek()
	settledIconAlpha := liveState.settledIconAnim.Peek()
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
	openSig := ui.NewSignal(visible)
	var curLiveMemo *ui.Memo[bool]
	var curTextMemo *ui.Memo[string]
	var curStatusMemo *ui.Memo[string]
	if itemLiveFn != nil && hasBody {
		curLiveMemo = ui.NewMemo(func() bool {
			_, l := itemLiveFn()
			return l
		})
		curTextMemo = ui.NewMemo(func() string {
			it, _ := itemLiveFn()
			return conversationui.ReasoningForDisplay(it).Text
		})
		curStatusMemo = ui.NewMemo(func() string {
			it, l := itemLiveFn()
			if l {
				return ""
			}
			return mobileReasoningStatus(conversationui.ReasoningForDisplay(it))
		})
		ui.Watch(curLiveMemo.Get, func(nowLive, wasLive bool) {
			if wasLive && !nowLive && a.presentationConnected() {
				rs.wasEmptyLive = false
				rs.wasLive = false
				rs.collapsedByUser = false
				if !rs.expandedByUser {
					*open = false
					openSig.Set(false)
				}
			}
		})
	}
	if hasBody && !liveStatus {
		valueFn := func() string {
			disclosure := "已折叠"
			if openSig.Get() {
				disclosure = "已展开"
			}
			if status == "" {
				return disclosure
			}
			return status + " · " + disclosure
		}
		heading.Role(ui.RoleButton).Label(summaryName).Value(valueFn).OnClick(func() {
			isStreaming := streaming
			if curLiveMemo != nil {
				isStreaming = curLiveMemo.Peek()
			}
			if isStreaming {
				rs.collapsedByUser = !rs.collapsedByUser
				rs.expandedByUser = !rs.collapsedByUser
				openSig.Set(!rs.collapsedByUser)
			} else {
				*open = !*open
				rs.expandedByUser = *open
				openSig.Set(*open)
			}
			a.bump(a.transcriptRev(session.ID))
		})
	} else {
		heading.Label(displayName)
	}
	glideU := fh.GlideFraction(c.Now(), reduce)
	glidingDown := fh != nil && fh.Glide != nil && fh.Glide.OriginY > 0 && glideU < 1 && liveStatus && !reduce
	var glideFn func(ui.Rect) s.Transform
	if glidingDown {
		glideFn = mobileIndicatorGlideTransformFunc(list, timeline, fh.Glide.OriginY, fh.Glide.OriginScrollY, 0, glideU, false, reduce)
	}
	heading.Children(func() {
		line := ui.Row().Key("line").Style(s.MinWidth(0), s.MinHeight(lineHeight), s.Shrink(1), s.Align(s.Baseline), s.Gap(mobileToolSummaryGap)).PassThrough(true)
		if streaming || turnStillActive {
			line.Style(ui.LiveOpacity(liveState.settledHeadAnim.Get))
		}
		var sweep *mobileToolSweep
		if liveProgress > 0 {
			sweep = mobileSmoothedToolSweep(line, timeline, liveState.phase, liveProgress, glidingDown)
		}
		line.Children(func() {
			mobileIndicatorIconCrossfade(toolThinkingSymbol, summaryName, font, settledIconAlpha, liveProgress, sweep, liveState.phase, glideFn)
			if liveStatus {
				metaRow := ui.Row().Key("reasoning-live-meta").Style(s.MinWidth(0), s.Shrink(1), s.Gap(mobileToolSummaryGap), s.Align(s.Baseline))
				if glidingDown && glideFn != nil {
					metaRow.TransformFunc(mobileIndicatorGlideTransformFunc(list, timeline, fh.Glide.OriginY, fh.Glide.OriginScrollY, fh.Glide.OriginX, glideU, true, reduce))
				}
				metaRow.Children(func() {
					fromLabel := fh.FromLabel()
					if fh != nil && fromLabel != "" && fromLabel != displayName && fhU < 1 {
						mobileIndicatorCrossfadeLabel(fromLabel, displayName, mobileToolTextSize, fhU, sweep)
					} else {
						if fh != nil && fromLabel == displayName {
							fh.ClearLabel()
							if fh.Glide == nil && timeline != nil {
								timeline.clearIndicatorHandoff(item.ID)
							}
						}
						ui.Column().Key("title-box").Style(s.MinWidth(0), s.Shrink(1)).Children(func() {
							if liveCaptionFn != nil {
								sweep.captionSizedReactive(func() string {
									if label := liveCaptionFn(); label != "" {
										return label
									}
									return "正在思考"
								}, mobileToolTextSize, ui.ContentTransition{Animation: morphAnim})
							} else {
								sweep.captionSized(displayName, mobileToolTextSize, ui.ContentTransition{Animation: morphAnim})
							}
						})
					}
					if liveState.started != nil && !liveState.started.IsZero() {
						ui.Row().Key("elapsed").Style(s.Align(s.Baseline)).Children(func() {
							mobileClock(*liveState.started, nil, font, sweep)
						})
					}
				})
			} else {
				ui.Column().Key("title-box").Style(s.MinWidth(0), s.Shrink(1)).Children(func() {
					sweep.captionSized(displayName, mobileToolTextSize, ui.ContentTransition{Animation: morphAnim})
				})
			}
			if !liveStatus {
				clockOpacity := float32(0)
				if liveProgress > 0 && liveState.started != nil && !liveState.started.IsZero() {
					clockOpacity = max(0, (liveProgress-.45)/.55)
				}
				if clockOpacity > 0 || status != "" || hasBody {
					trailing := ui.Row().Key("trailing-slot").Style(s.MinHeight(lineHeight), s.NoShrink(true), s.Align(s.Baseline))
					if clockOpacity > 0 {
						clockFont := font
						clockFont.Features = "tnum"
						clockWidth := ui.ShapeText(mobileElapsed(c.Now().Sub(*liveState.started).Milliseconds()), fontStyleAttr(clockFont), 0).Width
						trailing.Style(s.MinWidth(clockWidth + mobileToolSummaryGap))
					}
					trailing.Children(func() {
						if status != "" || hasBody {
							meta := ui.Row().Key("settled-meta").Style(s.Gap(mobileToolSummaryGap), s.NoShrink(true), s.Align(s.Baseline), ui.LiveOpacity(func() float32 {
								lp := liveState.liveAnim.Get()
								if lp > 0 {
									return max(0, min(1, (.75-lp)/.75))
								}
								return 1
							}))
							meta.Children(func() {
								if curStatusMemo != nil {
									ui.DynamicOn(curStatusMemo.Get, func(st string) {
										if st != "" {
											oneLine(st, mobileToolTextSize, mobilePalette.secondary).Style(s.Font(font.Family), s.NoShrink(true), s.FixedLineHeight(lineHeight)).
												ContentTransition(ui.ContentTransition{Animation: mobileTitleMotion})
										}
									})
								} else if status != "" {
									oneLine(status, mobileToolTextSize, mobilePalette.secondary).Style(s.Font(font.Family), s.NoShrink(true), s.FixedLineHeight(lineHeight)).
										ContentTransition(ui.ContentTransition{Animation: mobileTitleMotion})
								}
								if hasBody {
									angle := -90 * (1 - mobileToolReveal(heading, visible, mark != nil))
									paintMobileToolChevron(summaryName, font, angle, sweep)
								}
							})
						}
						if clockOpacity > 0 {
							ui.Row().Key("elapsed").Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Align(s.Baseline), ui.LiveOpacity(func() float32 {
								lp := liveState.liveAnim.Get()
								if lp > 0 && liveState.started != nil && !liveState.started.IsZero() {
									return max(0, (lp-.45)/.55)
								}
								return 0
							})).Children(func() {
								mobileClock(*liveState.started, nil, font, sweep)
							})
						}
					})
				}
			}
		})
	})
	bodyFont := font
	bodyLineHeight := lineHeight
	bodyFrame := ui.Column().Key("body").Style(s.Width(s.Fill), s.NoShrink(true), s.Overflow(s.Clip))
	bodyDur := mobileReasoningMorph
	if mark != nil {
		bodyDur = 0
	}
	bodyH := conversationui.AnimatedContentHeight(bodyFrame, openSig.Get, ui.Untrack(openSig.Get), bodyDur, func() {
		ui.Column().Key("stack").Style(
			s.AlignSelf(s.Stretch),
			s.MinWidth(0),
			s.Gap(7),
			s.Margin(0, 0, 0, mobileToolGlyphSlot/2),
			s.Padding(mobileToolRowGap, 0, 0, mobileToolGlyphSlot/2+6),
			s.BorderWidth(s.Pad(0, 0, 0, 1).Logical()),
			s.BorderColor(mobilePalette.line),
		).Children(func() {
			if curTextMemo != nil {
				ui.DynamicOn(curTextMemo.Get, func(txt string) {
					if txt == "" {
						return
					}
					isLive := ui.Untrack(curLiveMemo.Get)
					block := ui.Column().Key("tool-summary").Style(s.Width(s.Fill))
					animateToolResultBlock(block)
					block.Children(func() {
						a.reasoningMarkdown(parent, session, &rs.presented, txt, isLive, fresh, p.secondary, bodyFont, bodyLineHeight, mark)
					})
				})
			} else if item.Text != "" {
				block := ui.Column().Key("tool-summary").Style(s.Width(s.Fill))
				animateToolResultBlock(block)
				block.Children(func() {
					a.reasoningMarkdown(parent, session, &rs.presented, item.Text, live, fresh, p.secondary, bodyFont, bodyLineHeight, mark)
				})
			}
			type fileKey struct {
				path       string
				occurrence int
			}
			files := make(map[string]int, len(item.Files))
			for _, file := range item.Files {
				fk := fileKey{file.Path, files[file.Path]}
				files[file.Path]++
				block := ui.Column().Key(fk)
				animateToolResultBlock(block)
				block.Children(func() {
					a.transcriptFile(file, false)
				})
			}
			var nonTextParts []domain.ContentPart
			var presentedParts []string
			for i, part := range item.Parts {
				if part.Attachment == nil && (part.Kind == "" || part.Kind == "text") && part.Text != "" {
					if rs.partPresented == nil {
						rs.partPresented = make(map[int]string)
					}
					prev := rs.partPresented[i]
					block := ui.Column().Key(fmt.Sprintf("reasoning-part:%d", i)).Style(s.Width(s.Fill), s.Gap(3))
					animateToolResultBlock(block)
					block.Children(func() {
						if part.Label != "" {
							label(part.Label, captionTextSize, mobilePalette.secondary).Selectable()
						}
						a.reasoningMarkdown(parent, session, &prev, part.Text, live, fresh, p.secondary, bodyFont, bodyLineHeight, mark)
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
			a.contentParts(parent, session, nonTextParts)
			if item.Truncated {
				note := label("内容过长，已截断显示", captionTextSize, mobilePalette.secondary)
				animateToolResultBlock(note)
			}
		})
	})
	captureStandalone := func() {
		if timeline == nil {
			return
		}
		if snap, ok := timeline.standalone[item.ID]; ok {
			bodyReported, bodyNatural, collapseStarted, collapseDuration := bodyH.CollapseState()
			bodyFraction := float32(0)
			if bodyNatural > 0 {
				bodyFraction = min(1, max(0, bodyReported/bodyNatural))
			} else if ui.Untrack(openSig.Get) {
				bodyFraction = 1
			}
			snap.openFraction = bodyFraction
			snap.bodyReported = bodyReported
			snap.bodyNatural = bodyNatural
			snap.collapseStarted = collapseStarted
			snap.collapseDuration = collapseDuration
			snap.capturedAt = c.Now()
			snap.lineHeight = lineHeight
			snap.wasOpen = ui.Untrack(openSig.Get) || bodyReported > 0.5
			timeline.standalone[item.ID] = snap
		}
	}
	captureStandalone()
	bodyFrame.DrawOver(func(_ *ui.Painter, _ ui.Rect) {
		captureStandalone()
	})
	bodyH.OnDelta(func(delta float32) {
		captureStandalone()
		if delta != 0 && list != nil {
			list.ClearFollowAnimation()
		}
	})
}

func isMobileInlineWait(item domain.Item) bool {
	return item.Presentation == "wait" && item.Name != "Monitor"
}

func mobileToolStatus(item domain.Item, p colors) (string, s.Color, bool) {
	if nonExec := mobileNonExecutionLabel(item.NonExecutionKind); nonExec != "" {
		return nonExec, p.secondary, false
	}
	if item.Final && item.ExitCode != nil && *item.ExitCode != 0 {
		return fmt.Sprintf("退出码 %d", *item.ExitCode), p.danger, true
	}
	switch item.Status {
	case "", "completed":
		return "", s.Transparent, false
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
		return "", s.Transparent, false
	}
}

func (a *mobileApp) toolItem(parent *mygo.Window, session domain.Session, item domain.Item, open *bool, mark *markdown.RangeDecoration, grouped bool, list *mobileTranscriptList, anchors ...func()) ui.Element {
	return a.toolItemWithTitle(parent, session, item, nil, open, mark, grouped, list, anchors...)
}

func (a *mobileApp) toolItemWithTitle(parent *mygo.Window, session domain.Session, item domain.Item, titleInfo *conversationui.ToolTitleInfo, open *bool, mark *markdown.RangeDecoration, grouped bool, list *mobileTranscriptList, anchors ...func()) ui.Element {
	c := ui.Current()
	if item.SystemNotice != nil {
		row := ui.Column().Style(s.Width(s.Fill))
		row.Children(func() { a.mobileSystemNoticeItem(item) })
		return row
	}
	if item.AutoApprovalReview != nil {
		row := ui.Column().Style(s.Width(s.Fill))
		row.Children(func() { a.mobileAutoApprovalReviewCard(item) })
		return row
	}
	if item.PlanProposal != nil {
		row := ui.Column().Style(s.Width(s.Fill))
		row.Children(func() { a.mobileProposedPlanCard(parent, session, item, parent != nil, list) })
		return row
	}
	if item.McpApp != nil && item.Kind != "tool" {
		row := ui.Column().Style(s.Width(s.Fill))
		row.Children(func() { a.mobileMcpAppSurfaceCard(item) })
		return row
	}
	item = conversationui.ToolForDisplay(conversationui.ReasoningForDisplay(item))
	p := palette()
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
	font := mobileStatusFont(size)
	lineHeight := mobileStatusLineHeight(font)
	inlineWait := isMobileInlineWait(item)
	status, statusColor, issue := mobileToolStatus(item, mobilePalette)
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
	stateKey := session.ID + ":" + item.ID
	if open == nil {
		open = a.toolOpenStateFor("tool:"+stateKey, !item.Final && !a.model.Preferences.CollapseLatestTools)
	}
	compactWidth := c.Size().Peek().Width
	omitMeta := compactWidth > 0 && compactWidth < 430 && info.Target != ""
	twoTone := item.Kind == "tool" && !inlineWait
	verbColor := mobilePalette.secondary
	targetColor := mobilePalette.ink
	if grouped {
		targetColor = mobilePalette.secondary
	}
	if twoTone {
		verbColor = mobilePalette.toolVerb
		targetColor = mobilePalette.toolTarget
	}
	var disclosureProgress float32
	children := func() {
		if !grouped {
			mobileToolGlyph(symbol, name, font)
		}
		var spans []ui.Span
		singleColor := targetColor
		hasCodeFont := false
		if info.Verb != "" {
			vColor := verbColor
			if info.Target == "" {
				vColor = targetColor
			}
			singleColor = vColor
			spans = append(spans, ui.Span{Text: info.Verb, Style: s.TextColor(vColor)})
		}
		if info.Verb != "" && info.Target != "" {
			sep := info.Separator
			if sep == "" {
				sep = " "
			}
			spans = append(spans, ui.Span{Text: sep, Style: s.TextColor(verbColor)})
		}
		if info.Target != "" {
			singleColor = targetColor
			attr := s.TextColor(targetColor)
			if twoTone && info.CodeTarget {
				if cf := a.codeFont(); cf != "" {
					attr = s.Of(attr, s.Font(cf))
					hasCodeFont = true
				}
			}
			spans = append(spans, ui.Span{Text: info.Target, Style: attr})
		}
		if info.Meta != "" && !omitMeta {
			prefix := " · "
			if len(spans) == 0 {
				prefix = ""
				singleColor = verbColor
			}
			spans = append(spans, ui.Span{Text: prefix + info.Meta, Style: s.TextColor(verbColor)})
		}
		if len(spans) == 0 {
			singleColor = targetColor
			spans = []ui.Span{{Text: name, Style: s.TextColor(targetColor)}}
		}
		var title ui.Element
		fontSizeFn := func() float32 { return size * c.Preferences().TextScale }
		lineHeightFn := func() float32 { return max(20, 20*(size*c.Preferences().TextScale)/captionTextSize) }
		if len(spans) == 1 && !hasCodeFont {
			title = label(spans[0].Text, size, singleColor).Style(s.Font(font.Family), s.FixedLineHeight(lineHeightFn), s.MinWidth(0), s.Shrink(1))
		} else {
			title = ui.Spans(spans).Style(s.Font(font.Family), s.FontSize(fontSizeFn), s.FixedLineHeight(lineHeightFn), s.TextColor(targetColor), s.MinWidth(0), s.Shrink(1))
		}
		if duration != "" {
			title.Style(s.SingleLine(true), s.Ellipsis("…"))
			oneLine(duration, size, mobilePalette.secondary).Style(s.NoShrink(true), s.FixedLineHeight(lineHeight))
		} else if isCommand && info.Verb == "" && info.CodeTarget {
			title.Style(s.MaxLines(2), s.Ellipsis("…"))
		} else {
			title.Style(s.SingleLine(true), s.Ellipsis("…"))
		}
		if status != "" && !(grouped && isCommand && !issue) {
			statusFadeAt := a.recordMobileToolRowStatus(item.ID, status, c.Now())
			statusEl := oneLine(status, size, statusColor).Style(
				s.NoShrink(true),
				s.FixedLineHeight(lineHeight),
			).ContentTransition(ui.ContentTransition{Animation: mobileTitleMotion})
			if !statusFadeAt.IsZero() && !ui.Untrack(c.Preferences).ReduceMotion && c.Now().Sub(statusFadeAt) < mobileReplyFade {
				fadeAt := statusFadeAt
				alphaSig := ui.NewSignal(ui.EaseOut(max(0, float32(c.Now().Sub(fadeAt))/float32(mobileReplyFade))))
				statusEl.Style(s.Opacity(alphaSig.Get))
				ui.OnFrame(func(f ui.Frame) bool {
					p := float32(f.Now.Sub(fadeAt)) / float32(mobileReplyFade)
					if p >= 1 {
						alphaSig.Set(1)
						return false
					}
					alphaSig.Set(ui.EaseOut(max(0, p)))
					return true
				})
			}
		} else if item.ID != "" {
			a.recordMobileToolRowStatus(item.ID, "", c.Now())
		}
		if !inlineWait && item.Final && item.DurationMS != nil && *item.DurationMS > 0 {
			if dur := mobileFormatCompactDuration(*item.DurationMS); dur != "" {
				oneLine(dur, size, mobilePalette.secondary).Style(s.FontFeatures("tnum"), s.NoShrink(true), s.FixedLineHeight(lineHeight))
			}
		}
		if hasBody {
			if grouped {
				paintMobileToolChevron(name, font, -90*(1-disclosureProgress), nil)
			} else {
				transcriptSymbol(downSymbol, name, font, 12, mobilePalette.secondary).Style(s.Rotate(-90 * (1 - disclosureProgress)))
			}
		}
	}
	openSig := ui.NewSignal(*open)
	var heading ui.Element
	if hasBody {
		valueFn := func() string {
			disclosure := "已折叠"
			if openSig.Get() {
				disclosure = "已展开"
			}
			if status == "" {
				return disclosure
			}
			return status + " · " + disclosure
		}
		heading = ui.ButtonBase().Style(s.MinHeight(mobileTapSize()), s.AlignSelf(s.Start), s.Gap(6), s.Align(s.Baseline)).
			Role(ui.RoleButton).Label(name).Value(valueFn).OnClick(func() {
			if len(anchors) > 0 {
				anchors[0]()
			}
			*open = !*open
			openSig.Set(*open)
			if *open {
				a.previewCommandOpened(session.ID, item.ID)
			}
		})
	} else {
		heading = ui.Row().Style(s.MinHeight(28), s.Gap(6), s.Align(s.Baseline))
	}
	if hasBody {
		disclosureProgress = mobileToolReveal(heading, *open, mark != nil)
	}
	if grouped {
		heading.Style(
			s.MinHeight(lineHeight),
			s.AlignSelf(s.Stretch),
			s.MarginStart(mobileToolTextColumn),
			s.Align(s.Baseline),
			s.Justify(s.Start),
		)
		mobileToolGlyph(symbol, name, font).Style(s.Position(s.Absolute), s.Left(mobileToolTimelineInset), s.Top(0))
	}
	var command *mobileCommandOutput
	if isCommand {
		command = a.commandOutputStateFor("command-output:" + stateKey)
		if cmd != "" {
			heading.ContextMenu(func(menu *ui.Menu) {
				menu.Item("复制命令").OnClick(func() {
					copyTextWithFeedback("copy-command", cmd, "已复制命令")
				})
			})
		}
		if !hasBody || !*open {
			command.render(item, false, nil, name, a.codeFont())
		}
	}
	heading.Children(children)
	build := func() {
		scale := ui.Untrack(ui.Current().Preferences).TextScale
		block := ui.Column().Key("result").Style(s.Width(s.Fill), s.Gap(8))
		if grouped {
			block.Style(s.Padding(8, 0, 0, mobileToolTextColumn))
		} else if isCommand {
			block.Style(s.Padding(8, 0, 0, 0))
		} else {
			block.Style(
				s.Padding(4, 0, 8, 10),
				s.BorderWidth(s.Pad(0, 0, 0, 1).Logical()),
				s.BorderColor(mobilePalette.line),
			)
		}
		block.Children(func() {
			a.mobileToolMetadata(item)
			reasoning := domain.ReasoningSummary(item)
			bodyFont := mobileStatusFont(captionTextSize)
			bodyLineHeight := mobileStatusLineHeight(bodyFont)
			if command != nil {
				command.render(item, true, mark, name, a.codeFont())
			} else if text != "" {
				inner := ui.Column().Key("tool-summary").Style(s.Width(s.Fill))
				animateToolResultBlock(inner)
				if reasoning {
					inner.Children(func() {
						a.reasoningMarkdown(parent, session, nil, text, false, false, p.secondary, bodyFont, bodyLineHeight, mark)
					})
				} else {
					inner.Children(func() {
						toolResultText(text, mark)
					})
				}
			}
			type fileKey struct {
				path       string
				occurrence int
			}
			files := make(map[string]int, len(item.Files))
			for _, file := range item.Files {
				fk := fileKey{file.Path, files[file.Path]}
				files[file.Path]++
				inner := ui.Column().Key(fk)
				animateToolResultBlock(inner)
				inner.Children(func() {
					a.transcriptFile(file, inlineFile != "")
				})
			}
			if reasoning {
				var nonTextParts []domain.ContentPart
				for i, part := range parts {
					if part.Attachment == nil && (part.Kind == "" || part.Kind == "text") && part.Text != "" {
						inner := ui.Column().Key(fmt.Sprintf("reasoning-part:%d", i)).Style(s.Width(s.Fill), s.Gap(4))
						animateToolResultBlock(inner)
						inner.Children(func() {
							if part.Label != "" {
								label(part.Label, mobileToolTextSize, mobilePalette.secondary).Style(s.FixedLineHeight(18 * scale)).Selectable()
							}
							a.reasoningMarkdown(parent, session, nil, part.Text, false, false, p.secondary, bodyFont, bodyLineHeight, mark)
						})
					} else {
						nonTextParts = append(nonTextParts, part)
					}
				}
				a.contentParts(parent, session, nonTextParts)
			} else {
				a.contentParts(parent, session, parts)
			}
			if len(raw) != 0 {
				expandedSig := ui.NewSignal(false)
				ui.Column().Key("raw-tool-result").Style(s.Width(s.Fill)).Children(func() {
					const title = "查看原始结果"
					button := transcriptDisclosure(mobileButton(title, func() {
						expandedSig.Set(!expandedSig.Peek())
					})).Style(s.Align(s.Baseline), s.Gap(6)).Expanded(expandedSig.Get)
					if grouped {
						button.Style(s.MinHeight(lineHeight))
					}
					button.Children(func() {
						label(title, size, mobilePalette.secondary).Style(s.FixedLineHeight(lineHeight))
						ui.Dynamic(func() {
							progress := mobileToolReveal(button, expandedSig.Get(), mark != nil)
							paintMobileToolChevron(title, font, -90*(1-progress), nil)
						})
					})
					toolResultPanelReactive(expandedSig.Get, mark != nil, func() {
						a.contentParts(parent, session, raw)
					}, list)
				})
			}
			if item.Truncated {
				note := label("内容过长，已截断显示", size, mobilePalette.secondary)
				animateToolResultBlock(note)
			}
		})
	}
	visibleFn := func() bool { return hasBody && (openSig.Get() || mark != nil) }
	if grouped && hasBody {
		frame := ui.Column().Key(toolResultBodyKey(item.ID)).Style(s.Width(s.Fill), s.NoShrink(true), s.Overflow(s.Clip))
		h := conversationui.AnimatedContentHeight(frame, visibleFn, ui.Untrack(visibleFn), mobileToolDisclosureDuration, build)
		h.OnDelta(func(delta float32) {
			if delta != 0 && list != nil {
				list.ClearFollowAnimation()
			}
		})
		return heading
	}
	toolResultPanelReactive(visibleFn, mark != nil, build, list)
	return heading
}

// Resize the measured list content so the following rows move with it.
// The intrinsic stack stays at full width inside the growing clip.
func toolResultPanelReactive(visible func() bool, immediate bool, build func(), list *mobileTranscriptList) *conversationui.ContentHeight {
	frame := ui.Column().Style(s.Width(s.Fill), s.NoShrink(true), s.Overflow(s.Clip))
	dur := mobileToolDisclosureDuration
	if immediate {
		dur = 0
	}
	h := conversationui.AnimatedContentHeight(frame, visible, ui.Untrack(visible), dur, build)
	if list != nil {
		h.OnDelta(func(delta float32) {
			if delta != 0 {
				list.ClearFollowAnimation()
			}
		})
	}
	return h
}

func toolResultPanel(visible, immediate bool, _ *float32, build func(), _ ...float32) float32 {
	h := toolResultPanelReactive(func() bool { return visible }, immediate, build, nil)
	shown, _, _, _ := h.CollapseState()
	return shown
}

func (a *mobileApp) transcriptFile(file domain.FileChange, inlineName bool) {
	kind := map[string]string{"add": "新增", "delete": "删除", "update": "修改"}[file.Kind]
	if file.Destination != "" {
		kind = "移动"
	}
	section := ui.Column().Style(s.Gap(4))
	section.Children(func() {
		if !inlineName {
			ui.Row().Style(s.Gap(8), s.Align(s.Baseline)).Children(func() {
				label(file.Path, captionTextSize, mobilePalette.ink).Style(s.Font("monospace"), s.MinWidth(0), s.Grow(1)).Selectable()
				if kind != "" {
					label(kind, captionTextSize, mobilePalette.secondary).Style(s.NoShrink(true))
				}
			})
		}
		if file.Destination != "" {
			label(file.Destination, captionTextSize, mobilePalette.secondary).Style(s.Font("monospace")).Selectable()
		}
		a.transcriptPatch(file)
	})
}

func (a *mobileApp) transcriptPatch(file domain.FileChange) {
	c := ui.Current()
	if file.Patch == "" {
		return
	}
	section := ui.Column()
	section.Children(func() {
		diff := &editor.DiffState{Layout: editor.DiffUnified, Wrap: true, TextSelection: true}
		switch file.Kind {
		case "add":
			diff.Old, diff.New = editor.NewBuffer(""), editor.NewBuffer(file.Patch)
		case "delete":
			diff.Old, diff.New = editor.NewBuffer(file.Patch), editor.NewBuffer("")
		default:
			if patches, err := editor.ParsePatch(file.Patch); err == nil && len(patches) != 0 && len(patches[0].Hunks) != 0 {
				patches[0].OldName, patches[0].NewName = file.Path, file.Path
				diff.SetPatch(patches[0])
			}
		}
		if diff.Old == nil || diff.New == nil {
			a.codeResult(file.Patch)
			return
		}
		applyTheme := func() {
			p := palette()
			diff.Theme = editor.DefaultTheme(c.Theme())
			diff.Theme.Background, diff.Theme.Text = p.inset, p.ink
			diff.Theme.Added, diff.Theme.Deleted = p.active, p.diffRemoved
			diff.Theme.AddedBackground, diff.Theme.DeletedBackground = p.diffAddedFill, p.diffRemovedFill
			diff.Font = editor.Font{Family: a.codeFont(), Size: captionTextSize * c.Preferences().TextScale}
			diff.Refresh()
		}
		applyTheme()
		ui.Watch(a.signals().appearanceSig.Get, func(_, _ mobileAppearanceSnap) {
			applyTheme()
		})
		const maxCollapsedHeight = 200
		const maxExpandedHeight = 640
		_, deleted := diff.Stats()
		initialHeight := max(float32(24), float32(diff.New.LineCount()+deleted+1)*20)
		heightSig := ui.NewSignal(initialHeight)
		expandedSig := ui.NewSignal(false)
		measured := false
		targetHeight := func() float32 {
			limit := float32(maxCollapsedHeight)
			if expandedSig.Get() {
				limit = maxExpandedHeight
			}
			return min(limit, heightSig.Get())
		}
		heightAnim := ui.NewAnimated(min(float32(maxCollapsedHeight), initialHeight), ui.Animation{Duration: mobileReplyFade, Ease: ui.EaseOut})
		ui.Watch(targetHeight, func(next, _ float32) {
			if ui.Untrack(c.Preferences).ReduceMotion || !measured {
				heightAnim.Jump(next)
			} else {
				heightAnim.Animate(next, ui.Animation{Duration: mobileReplyFade, Ease: ui.EaseOut})
			}
		})
		patchContainer := ui.Column().Key("patch-diff-box").Style(
			s.Width(s.Fill),
			s.Overflow(s.Clip),
			s.Height(func() s.Length { return s.Px(heightAnim.Get()) }),
		)
		post := c.Post
		patchContainer.Children(func() {
			editor.DiffView(diff).Style(
				s.Width(s.Fill),
				s.Height(func() s.Length { return s.Px(heightAnim.Get()) }),
			).Label("文件补丁：" + file.Path).
				DrawOver(func(_ *ui.Painter, _ ui.Rect) {
					if measured {
						return
					}
					if m := diff.ContentHeight(); m > 0 {
						measured = true
						next := max(float32(24), m)
						if math.Abs(float64(next-heightSig.Peek())) > 2 {
							post(func() { heightSig.Set(next) })
						}
					}
				})
		})
		ui.Show(func() bool { return heightSig.Get() > maxCollapsedHeight+4 }, func() {
			ui.Dynamic(func() {
				toggle := "展开完整补丁"
				if expandedSig.Get() {
					toggle = "收起补丁"
				}
				action(toggle, func() {
					expandedSig.Set(!expandedSig.Peek())
				}).Style(s.AlignSelf(s.Start), s.Padding(0, 0, 0, 0))
			})
		})
	})
}

type mobileToolStatusMotionKey struct {
	app    *mobileApp
	itemID string
}

type mobileToolStatusMotionState struct {
	status string
	fadeAt time.Time
}

var mobileToolStatusMotions = map[mobileToolStatusMotionKey]*mobileToolStatusMotionState{}

func (a *mobileApp) recordMobileToolRowStatus(itemID, status string, now time.Time) time.Time {
	if itemID == "" {
		return time.Time{}
	}
	key := mobileToolStatusMotionKey{app: a, itemID: itemID}
	st := mobileToolStatusMotions[key]
	if st == nil {
		if len(mobileToolStatusMotions) > 4096 {
			clear(mobileToolStatusMotions)
		}
		mobileToolStatusMotions[key] = &mobileToolStatusMotionState{status: status}
		return time.Time{}
	}
	if st.status == "" && status != "" {
		st.status = status
		st.fadeAt = now
	} else if st.status != status {
		st.status = status
		st.fadeAt = time.Time{}
	}
	return st.fadeAt
}
