package ui

import (
	"fmt"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown"
	"math"
	"shioji/internal/conversationui"
	"shioji/internal/domain"
	"strings"
	"time"
)

type activityPatch struct {
	Source, Kind string
	Headers      int
	Raw          bool
	Height       float32
	State        editor.DiffState
}

const agentActivityIconPath = conversationui.AgentsIconPath

var agentActivityIcon = svg(agentActivityIconPath)

func activityIcon(kind string) *n.SVG {
	switch kind {
	case "command":
		return transcriptCommandIcon
	case "file-read", "files":
		return transcriptFileReadIcon
	case "file-edit":
		return transcriptFileEditIcon
	case "search":
		return transcriptSearchIcon
	case "web":
		return transcriptWebIcon
	case "mcp":
		return transcriptMCPIcon
	case "image":
		return transcriptImageIcon
	case "wait":
		return transcriptWaitIcon
	case "agents":
		return transcriptAgentIcon
	case "review":
		return transcriptReviewIcon
	case "reasoning":
		return transcriptThinkingIcon
	case "skill":
		return transcriptSkillIcon
	case "tasks":
		return transcriptTasksIcon
	case "context":
		return transcriptContextIcon
	case "compaction":
		return transcriptCompactIcon
	case domain.GoalContinuationPresentation:
		return transcriptGoalIcon
	case domain.WorkContinuationPresentation:
		return transcriptAgentIcon
	case domain.AutomaticApprovalPresentation:
		return transcriptShieldIcon
	default:
		return transcriptWrenchIcon
	}
}
func activityStatus(status string) string {
	switch status {
	case "running":
		return "进行中"
	case "starting":
		return "正在启动"
	case "stopped":
		return "已停止"
	case "unknown":
		return "状态未知"
	case "failed":
		return "失败"
	case "declined":
		return "已拒绝"
	case "completed":
		return "已完成"
	case "interrupted":
		return "已中断"
	}
	return status
}

func activityHasBody(item domain.Item) bool {
	return item.Text != "" || len(item.Parts) > 0 || len(item.Files) > 0 || len(item.Agents) > 0 ||
		len(item.Locations) > 0 || item.Cwd != "" || len(item.SearchResults) > 0 ||
		item.UserFeedback != "" || item.McpApp != nil
}

// Exit codes describe the call, not the outcome of the agent's whole turn.
func toolIssueLabel(item domain.Item) string {
	if !item.Final {
		return ""
	}
	if item.ExitCode != nil && *item.ExitCode != 0 {
		return fmt.Sprintf("退出码 %d", *item.ExitCode)
	}
	switch item.Status {
	case "failed":
		return "调用失败"
	case "declined":
		return "已拒绝"
	case "interrupted":
		return "已中断"
	}
	return ""
}

func isInlineWaitItem(item domain.Item) bool {
	return item.Presentation == "wait" && item.Name != "Monitor"
}

func toolRowStatus(item domain.Item, t *n.Theme) (string, s.Color) {
	if label := nonExecutionLabel(item.NonExecutionKind); label != "" {
		if item.NonExecutionKind == "declined" || item.NonExecutionKind == "rejected" {
			return label, t.Warning
		}
		return label, t.TextMuted
	}
	if item.Final {
		if item.ExitCode != nil && *item.ExitCode != 0 {
			return fmt.Sprintf("退出码 %d", *item.ExitCode), t.Danger
		}
		switch item.Status {
		case "failed":
			return "调用失败", t.Danger
		case "declined":
			return "已拒绝", t.Warning
		case "interrupted":
			return "已中断", t.Warning
		case "stopped":
			return "已停止", t.Warning
		}
	}
	switch item.Status {
	case "", "completed":
		return "", s.Color{}
	case "starting":
		if item.Presentation == "command" {
			return "", s.Color{}
		}
		return "正在启动", subtle(t)
	case "running":
		if item.Presentation == "command" {
			return "", s.Color{}
		}
		return "进行中", t.TextMuted
	case "failed":
		return "调用失败", t.Danger
	case "declined":
		return "已拒绝", t.Warning
	case "interrupted":
		return "已中断", t.Warning
	case "stopped":
		return "已停止", t.Warning
	case "unknown":
		return "状态未知", subtle(t)
	default:
		return activityStatus(item.Status), subtle(t)
	}
}

func (v *View) activityItem(t *n.Theme, item domain.Item, transcriptAnchor ...bool) {
	v.activityItemWithTitle(t, item, nil, transcriptAnchor...)
}

// activityCollapsed reports whether an activity/tool disclosure is collapsed.
// Unseen activity items default to collapsed without mutating Model.Collapsed
// during scrolling, avoiding state persistence churn and state.json bloat.
func (v *View) activityCollapsed(key string) bool {
	if collapsed, ok := v.Model.Collapsed[key]; ok {
		return collapsed
	}
	return true
}

func (v *View) activityItemWithTitle(t *n.Theme, item domain.Item, titleInfo *conversationui.ToolTitleInfo, transcriptAnchor ...bool) {
	if domain.ContinuationPresentation(item.Presentation) {
		if item.DelegationReport != nil && len(item.DelegationReport.Events) > 0 {
			v.delegationReportDisclosure(t, item, true, transcriptAnchor...)
			return
		}
		icon := transcriptGoalIcon
		label := item.Name
		if item.Presentation == domain.WorkContinuationPresentation {
			icon = transcriptAgentIcon
			if label == "" {
				label = "后台任务已完成，自动继续"
			}
		}
		font := n.Font{Family: t.Font, Size: transcriptCaptionSize, Weight: 400}
		n.Row().Style(s.Gap(5), s.Align(s.Baseline)).Children(func() {
			transcriptSymbol(icon, label, font, t.TextMuted)
			n.Text(label).Style(s.FontSize(font.Size), s.FixedLineHeight(20), s.SingleLine(true), s.TextColor(s.Palette.TextMuted))
		})
		return
	}
	if item.Presentation == "compaction" {
		v.contextCompactionItem(t, item, transcriptAnchor...)
		return
	}
	if item.SystemNotice != nil || item.Presentation == "system_notice" {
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
	if item.DelegationGroup != nil {
		v.delegationGroupCard(t, item)
		return
	}
	if item.DelegationReport != nil {
		v.delegationReportDisclosure(t, item, domain.ContinuationMarker(item), transcriptAnchor...)
		return
	}
	if item.Kind == "activity" && item.Presentation == "agents" {
		label := strings.TrimSpace(item.Name + " " + strings.TrimPrefix(item.Text, "代理"))
		font := n.Font{Family: t.Font, Size: transcriptCaptionSize, Weight: 400}
		n.Row().Key("agent-event").Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Baseline)).Children(func() {
			transcriptSymbol(transcriptAgentIcon, label, font, t.TextMuted)
			n.Text(label).Style(s.FontSize(transcriptCaptionSize), s.FixedLineHeight(20), s.TextColor(s.Palette.TextMuted)).Selectable().
				ContentTransition(n.ContentTransition{Animation: motionAnimation(180 * time.Millisecond)})
		})
		return
	}
	item = conversationui.ReasoningForDisplay(item)
	key := "activity:" + v.Model.SessionID + "/" + item.ID
	inlineWait := isInlineWaitItem(item)
	hasBody := !inlineWait && activityHasBody(item)
	if domain.ReasoningSummary(item) {
		v.reasoningActivityItem(t, item, key, hasBody, transcriptAnchor...)
		return
	}
	collapsed := !inlineWait && v.activityCollapsed(key)
	button := v.activityHeading(t, item, collapsed, hasBody, titleInfo)
	if hasBody {
		rowIdx := v.currentTranscriptRow
		anchor := len(transcriptAnchor) == 0 || transcriptAnchor[0]
		sid := v.Model.SessionID
		button.OnClick(func() {
			if list := v.lists[sid]; list != nil && list.el != nil && anchor {
				list.KeepRowWithinContent(rowIdx, button.Bounds().Y-list.el.Bounds().Y)
			}
			v.Model.Collapsed[key] = !v.activityCollapsed(key)
			v.bump(v.transcriptRev(sid))
		})
	}
	if inlineWait {
		return
	}
	v.activityBodyDisclosure(t, item, key, hasBody && !collapsed, false, false, transcriptAnchor...)
}

func (v *View) activityHeading(t *n.Theme, item domain.Item, collapsed bool, hasBody bool, titleInfo ...*conversationui.ToolTitleInfo) n.Element {
	c := n.Current()
	duration := ""
	inlineWait := isInlineWaitItem(item)
	if inlineWait {
		for _, part := range item.Parts {
			if part.Kind == "text" && part.Label == "时长" {
				duration = part.Text
				break
			}
		}
	}
	var info conversationui.ToolTitleInfo
	if len(titleInfo) > 0 && titleInfo[0] != nil {
		info = *titleInfo[0]
	} else {
		info = conversationui.ParseToolTitle(item)
	}
	label := info.Full()
	if label == "" {
		label = "工具活动"
		info.Target = label
	}
	command := item.Presentation == "command"
	cmd := toolCommandForTitle(item, info)
	var button n.Element
	if hasBody {
		button = n.ButtonBase().Key("activity-heading").Expanded(!collapsed)
	} else {
		button = n.Row().Key("activity-heading")
	}
	twoTone := item.Kind == "tool" && !inlineWait
	verbColor := s.Palette.TextMuted
	targetColor := s.Palette.TextMuted
	if twoTone {
		verbColor = colorToolVerb
		targetColor = colorToolTarget
	}
	button.Style(s.AlignSelf(s.Start), s.MinHeight(20), s.Justify(s.Start))
	accessibleLabel := label
	if command && cmd != "" && info.Verb == "" && info.CodeTarget {
		accessibleLabel = cmd
	}
	if hasBody || command {
		button.Label(accessibleLabel)
	}
	if command {
		button.ContextMenu(commandCopyMenu(cmd))
	}
	hasDistinctTooltip := info.Tooltip != "" && info.Tooltip != label && !(command && info.Verb == "" && info.CodeTarget && info.Tooltip == cmd)
	if hasDistinctTooltip {
		button.Tooltip(info.Tooltip)
	}
	button.Children(func() {
		n.Row().Style(s.Gap(6), s.Align(s.Baseline)).Children(func() {
			font := n.Font{Family: c.Theme().Font, Size: transcriptCaptionSize, Weight: 400}
			metadataMotion := resultBlockMotion()
			if item.Kind == "activity" {
				transcriptSymbol(activityIcon(item.Presentation), label, font, verbColor)
			}
			var spanBuf [4]n.Span
			spans := spanBuf[:0]
			var singleColor s.Color
			var singleFont string
			if info.Verb != "" {
				vColor := verbColor
				if info.Target == "" {
					vColor = targetColor
				}
				singleColor = vColor
				spans = append(spans, n.Span{Text: info.Verb, Style: s.TextColor(vColor)})
			}
			if info.Verb != "" && info.Target != "" {
				sep := info.Separator
				if sep == "" {
					sep = " "
				}
				spans = append(spans, n.Span{Text: sep, Style: s.TextColor(verbColor)})
			}
			if info.Target != "" {
				targetStyle := s.TextColor(targetColor)
				if twoTone && info.CodeTarget && v.Model.Preferences.CodeFont != "" {
					targetStyle = s.Of(targetStyle, s.Font(v.Model.Preferences.CodeFont))
					singleFont = v.Model.Preferences.CodeFont
				}
				if len(spans) == 0 {
					singleColor = targetColor
				}
				spans = append(spans, n.Span{Text: info.Target, Style: targetStyle})
			}
			if info.Meta != "" {
				prefix := " · "
				if len(spans) == 0 {
					prefix = ""
					singleColor = verbColor
				}
				spans = append(spans, n.Span{Text: prefix + info.Meta, Style: s.TextColor(verbColor)})
			}
			if len(spans) == 0 {
				singleColor = targetColor
				spans = []n.Span{{Text: label, Style: s.TextColor(targetColor)}}
			}
			var title n.Element
			if len(spans) == 1 {
				titleStyle := s.Of(s.FontSize(transcriptCaptionSize), s.FixedLineHeight(20), textHoverStyle(singleColor), s.MinWidth(0))
				if singleFont != "" {
					titleStyle = s.Of(titleStyle, s.Font(singleFont))
				}
				title = n.Text(spans[0].Text).ContentTransition(n.ContentTransition{Animation: motionAnimation(180 * time.Millisecond)}).Style(titleStyle)
			} else {
				title = n.Spans(spans).ContentTransition(n.ContentTransition{Morph: true, Animation: motionAnimation(180 * time.Millisecond)}).Style(s.FontSize(transcriptCaptionSize), s.FixedLineHeight(20), s.TextColor(targetColor), s.MinWidth(0))
			}
			if command && info.Verb == "" && info.CodeTarget {
				title.Style(s.MaxLines(2), s.Ellipsis("…"))
			} else {
				title.Style(s.SingleLine(true), s.Ellipsis("…"))
			}
			if duration != "" {
				n.Text(duration).Key("wait-duration").Style(s.SingleLine(true), s.NoShrink(true), s.FontSize(transcriptCaptionSize), s.FixedLineHeight(20), s.TextColor(verbColor))
			} else if item.Final && item.DurationMS != nil && *item.DurationMS > 0 {
				n.Text(formatCompactDurationMS(*item.DurationMS)).Key("tool-duration").Style(s.SingleLine(true), s.NoShrink(true), s.FontFeatures("tnum"), s.FontSize(transcriptCaptionSize), s.FixedLineHeight(20), s.TextColor(colorSubtle))
			}
			if !hasDistinctTooltip {
				title.TooltipTruncated()
			}
			if status, statusColor := toolRowStatus(item, t); status != "" {
				animation := motionAnimation(160 * time.Millisecond)
				n.Text(status).Key("activity-status").Style(s.SingleLine(true), s.NoShrink(true), s.FontSize(font.Size), s.FixedLineHeight(20), s.TextColor(statusColor), metadataMotion).
					ContentTransition(n.ContentTransition{Animation: animation})
			}
			if hasBody {
				angle := float32(0)
				if collapsed {
					angle = -90
				}
				inlineSymbol(transcriptChevron, label, font, 14, verbColor, angle).Style(s.NoShrink(true), metadataMotion)
			}
		})
	})
	return button
}

type reasoningLiveState struct {
	phase   time.Time
	caption string
	started *time.Time
}

type reasoningItemAnimState struct {
	liveState          reasoningLiveState
	liveAnim           *n.Animated
	settledIconAnim    *n.Animated
	settledHeadingAnim *n.Animated
}

type reasoningItemStateKey struct {
	view *View
	id   string
}

var reasoningItemStates = map[reasoningItemStateKey]*reasoningItemAnimState{}

func (v *View) reasoningItemStateFor(id string, initialLive bool) *reasoningItemAnimState {
	sk := reasoningItemStateKey{view: v, id: id}
	if st := reasoningItemStates[sk]; st != nil {
		return st
	}
	if len(reasoningItemStates) > 128 {
		clear(reasoningItemStates)
	}
	lv, sv := float32(0), float32(1)
	if initialLive {
		lv, sv = 1, 0
	}
	st := &reasoningItemAnimState{
		liveAnim:           n.NewAnimated(lv, motionAnimation(reasoningMorphDuration)),
		settledIconAnim:    n.NewAnimated(sv, motionAnimation(reasoningMorphDuration)),
		settledHeadingAnim: n.NewAnimated(sv, motionAnimation(180*time.Millisecond)),
	}
	reasoningItemStates[sk] = st
	return st
}

const reasoningMorphDuration = 260 * time.Millisecond

func (v *View) reasoningActivityItem(t *n.Theme, item domain.Item, key string, hasBody bool, transcriptAnchor ...bool) {
	c := n.Current()
	if h := v.outgoingSteerReasoning(item.ID); h != nil && !hasBody && v.runningReasoning != item.ID {
		remSig := n.NewSignal(1 - h.fraction(c.Now()))
		if remSig.Peek() > 0 {
			n.OnFrame(func(f n.Frame) bool {
				r := 1 - h.fraction(f.Now)
				remSig.Set(r)
				return r > 0
			})
		}
		n.Column().Style(
			s.Height(func() s.Length { return s.Px(24 * remSig.Get()) }),
			s.Width(s.Fill),
			s.Overflow(s.Clip),
		).Children(func() {
			if !h.toolOnly {
				n.Show(func() bool { return remSig.Get() > 0 }, func() {
					n.Column().Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Opacity(remSig.Get)).Children(func() {
						v.toolProgressLine(t, h.reasoning.label, h.reasoning.elapsed, h.reasoning.shimmerAt, remSig.Peek())
					})
				})
			}
		})
		return
	}
	live := v.runningReasoning == item.ID && v.activityTurn == item.TurnID && item.WorkID == ""
	streaming := live && hasBody
	liveStatus := live && !hasBody
	entry := v.reasoningStreamEntry(item.ID)
	if streaming {
		entry.wasLive = true
	} else if entry.wasLive {
		entry.wasLive = false
		entry.collapsedByUser = false
		if collapsed, ok := v.Model.Collapsed[key]; ok && !collapsed {
			v.Model.Collapsed[key] = true
		}
	}
	open := hasBody && !v.activityCollapsed(key)
	if streaming {
		open = !entry.collapsedByUser
	}
	summaryLabel := item.Name
	if summaryLabel == "" {
		summaryLabel = "思考摘要"
	}
	button := n.ButtonBase().Key("activity-heading").Style(s.AlignSelf(s.Start), s.MinHeight(20), s.Justify(s.Start))
	st := v.reasoningItemStateFor(item.ID, liveStatus)
	liveState := &st.liveState
	var fh *indicatorHandoff
	var fhU float32 = 1
	if liveStatus {
		fh, fhU = v.activeIndicatorHandoff(item.ID)
		caption, phase := "正在思考", c.Now()
		if p := v.runningProgress; p != nil && p.turn == item.TurnID {
			caption = p.activityCaption("正在思考")
			phase = p.started
		}
		if fh != nil && !fh.VisualPhase.IsZero() {
			phase = fh.VisualPhase
		}
		liveState.caption = caption
		liveState.phase = phase
		liveState.started = v.toolElapsed(item.TurnID)
	}
	target := float32(0)
	if liveStatus {
		target = 1
	}
	morphAnim := motionAnimation(reasoningMorphDuration)
	if !c.Preferences().ReduceMotion {
		morphAnim.Ease = n.EaseInOut
	}
	settledIconTarget := float32(1)
	settledHeadingTarget := float32(1)
	if liveStatus {
		settledIconTarget = 0
		settledHeadingTarget = 0
	}
	turnStillActive := false
	if !liveStatus && hasBody && item.TurnID != "" && v.Model.Connected {
		for _, turn := range v.Model.Details[v.Model.SessionID].Turns {
			if turn.ID == item.TurnID && turn.Status.Active() && !v.stoppingTurn(turn.ID) {
				turnStillActive = true
				break
			}
		}
	}
	if c.Preferences().ReduceMotion {
		st.liveAnim.Jump(target)
		st.settledIconAnim.Jump(settledIconTarget)
		st.settledHeadingAnim.Jump(settledHeadingTarget)
	} else if liveStatus {
		st.liveAnim.Animate(1, morphAnim)
		st.settledIconAnim.Jump(0)
		st.settledHeadingAnim.Jump(0)
	} else if streaming || turnStillActive {
		// The entire live indicator glides down into the footer below (for both
		// streaming reasoning and single-packet Final reasoning summaries); vacate
		// this row's live dot immediately so two green dots never coexist.
		st.liveAnim.Jump(0)
		st.settledIconAnim.Jump(1)
		st.settledHeadingAnim.Animate(1, motionAnimation(180*time.Millisecond))
	} else {
		st.liveAnim.Animate(0, morphAnim)
		st.settledIconAnim.Jump(1 - st.liveAnim.Peek())
		st.settledHeadingAnim.Jump(1)
	}
	liveProgress := st.liveAnim.Peek()
	settledIconAlpha := st.settledIconAnim.Peek()
	displayLabel := summaryLabel
	if liveStatus {
		displayLabel = liveState.caption
		if displayLabel == "" {
			displayLabel = "正在思考"
		}
	}
	button.Label(displayLabel)
	if (len(transcriptAnchor) == 0 || transcriptAnchor[0]) && v.toolArrivals != nil {
		if v.toolArrivals.standalone == nil {
			v.toolArrivals.standalone = map[string]standaloneReasoningSnapshot{}
		}
		v.toolArrivals.standalone[item.ID] = standaloneReasoningSnapshot{
			itemID:  item.ID,
			label:   displayLabel,
			wasLive: liveStatus,
			wasOpen: open,
			hasBody: hasBody,
			phase:   liveState.phase,
			started: liveState.started,
			turnID:  item.TurnID,
		}
	}
	color := s.Palette.TextMuted
	glideU := fh.GlideFraction(v.frameTime, c.Preferences().ReduceMotion)
	glidingDown := fh != nil && fh.Glide != nil && fh.Glide.OriginY > 0 && glideU < 1 && liveStatus && !c.Preferences().ReduceMotion
	var glideFn func(n.Rect) s.Transform
	if glidingDown {
		glideFn = v.indicatorGlideTransformFunc(fh.Glide.OriginY, fh.Glide.OriginScrollY, 0, glideU, false)
	}
	button.Children(func() {
		line := n.Row().Key("heading-line").Style(s.Height(20), s.Align(s.Baseline))
		if streaming || turnStillActive {
			line.Style(n.LiveOpacity(st.settledHeadingAnim.Get))
		}
		v.smoothedIndicatorShimmer(line, liveState.phase, t.Text, liveProgress, glidingDown)
		line.Children(func() {
			font := n.Font{Family: c.Theme().Font, Size: transcriptCaptionSize, Weight: 400}
			indicatorIconCrossfade(activityIcon("reasoning"), summaryLabel, font, color, t.Success, settledIconAlpha, liveProgress, liveStatus, liveState.phase, glideFn)
			titleAnim := morphAnim
			if liveStatus {
				metaRow := n.Row().Key("reasoning-live-meta").Style(s.Height(20), s.Align(s.Baseline))
				if glidingDown && glideFn != nil {
					metaRow.TransformFunc(glideFn)
				}
				metaRow.Children(func() {
					v.animatedStatusLabelSlot(t, "heading-label-box", "heading-label", displayLabel, color, 180*time.Millisecond, item.ID, fh, fhU)
					if liveState.started != nil && !liveState.started.IsZero() {
						clockSlot := n.Row().Key("elapsed-slot").Style(s.Height(20), s.Align(s.Baseline))
						clockSlot.Children(func() {
							runningElapsed(liveState.started, t.TextMuted, true)
						})
					}
				})
			} else {
				n.Column().Key("heading-label-box").Style(s.MinHeight(20), s.MinWidth(0), s.Shrink(1)).Children(func() {
					labelStyle := s.Of(s.FontSize(transcriptCaptionSize), s.FixedLineHeight(20), s.MinWidth(0), s.MaxLines(2), s.Ellipsis("…"))
					if hasBody {
						labelStyle = s.Of(labelStyle, textHoverStyle(s.Palette.TextMuted))
					} else {
						labelStyle = s.Of(labelStyle, s.TextColor(s.Palette.TextMuted))
					}
					n.Text(displayLabel).Key("heading-label").
						ContentTransition(n.ContentTransition{Animation: titleAnim}).
						Style(labelStyle).TooltipTruncated()
				})
			}
			if !liveStatus {
				status := ""
				if !streaming && item.Status != "" && item.Status != "completed" && !(item.Status == "running" && !item.Final) {
					status = activityStatus(item.Status)
					if issue := toolIssueLabel(item); issue != "" {
						status = issue
					}
				}
				clockOpacity := float32(0)
				if liveProgress > 0 && liveState.started != nil && !liveState.started.IsZero() {
					clockOpacity = max(0, (liveProgress-.45)/.55)
				}
				metaOpacity := float32(1)
				if liveProgress > 0 {
					metaOpacity = max(0, min(1, (.75-liveProgress)/.75))
				}
				if clockOpacity > 0 || status != "" || hasBody {
					trailing := n.Row().Key("trailing-slot").Style(s.Height(20), s.NoShrink(true), s.Align(s.Baseline))
					if clockOpacity > 0 {
						clockFont := n.Font{Family: c.Theme().Font, Size: transcriptCaptionSize, Weight: 400, Features: "tnum"}
						clockW := n.ShapeText(elapsedActivityLabel(*liveState.started, c.Now()), fontStyleAttr(clockFont), 0).Width
						trailing.Style(s.MinWidth(clockW + 6))
					}
					trailing.Children(func() {
						if status != "" || hasBody {
							meta := n.Row().Key("settled-meta").Style(s.MarginStart(6), s.Gap(6), s.NoShrink(true), s.Align(s.Baseline), s.Opacity(metaOpacity))
							meta.Children(func() {
								if status != "" {
									animation := motionAnimation(160 * time.Millisecond)
									n.Text(status).Key("activity-status").Style(s.SingleLine(true), s.NoShrink(true), s.FontSize(font.Size), s.FixedLineHeight(20), s.TextColor(s.Palette.TextMuted)).
										ContentTransition(n.ContentTransition{Animation: animation})
								}
								if hasBody {
									angle := float32(0)
									if !open {
										angle = -90
									}
									inlineSymbol(transcriptChevron, summaryLabel, font, 14, color, angle).Style(s.NoShrink(true))
								}
							})
						}
						if clockOpacity > 0 {
							clockSlot := n.Row().Key("elapsed-slot").Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Height(20), s.Align(s.Baseline), s.Opacity(clockOpacity))
							clockSlot.Children(func() {
								runningElapsed(liveState.started, t.TextMuted, true)
							})
						}
					})
				}
			}
		})
	})
	if !liveStatus && hasBody {
		rowIdx := v.currentTranscriptRow
		anchor := len(transcriptAnchor) == 0 || transcriptAnchor[0]
		sid := v.Model.SessionID
		button.OnClick(func() {
			if list := v.lists[sid]; list != nil && list.el != nil && anchor {
				list.KeepRowWithinContent(rowIdx, button.Bounds().Y-list.el.Bounds().Y)
			}
			if streaming {
				entry.collapsedByUser = !entry.collapsedByUser
			} else {
				v.Model.Collapsed[key] = !v.activityCollapsed(key)
			}
			v.bump(v.transcriptRev(sid))
		})
	}
	bodyReported, bodyNatural, collapseStarted, collapseDuration := v.activityBodyDisclosure(t, item, key, open, streaming, entry.fresh, transcriptAnchor...)
	if (len(transcriptAnchor) == 0 || transcriptAnchor[0]) && v.toolArrivals != nil {
		if snap, ok := v.toolArrivals.standalone[item.ID]; ok {
			bodyFraction := float32(0)
			if bodyNatural > 0 {
				bodyFraction = min(1, max(0, bodyReported/bodyNatural))
			} else if open {
				bodyFraction = 1
			}
			snap.openFraction = bodyFraction
			snap.bodyReported = bodyReported
			snap.bodyNatural = bodyNatural
			snap.collapseStarted = collapseStarted
			snap.collapseDuration = collapseDuration
			snap.capturedAt = c.Now()
			snap.wasOpen = open || bodyReported > 0.5
			v.toolArrivals.standalone[item.ID] = snap
		}
	}
}

func (v *View) activityBodyDisclosure(t *n.Theme, item domain.Item, key string, open, liveReasoning, freshReasoning bool, transcriptAnchor ...bool) (reported, natural float32, started time.Time, duration time.Duration) {
	// Keep the measured stack in layout while it closes. Element exit
	// snapshots alone do not reserve height for the transcript that follows.
	frame := n.Column().Key("activity-body").Style(s.Width(s.Fill), s.Overflow(s.Clip), s.Margin(-8, 0, 0, 0))
	retained := item
	build := func() {
		v.activityResultContents(t, retained, key, liveReasoning, freshReasoning)
	}
	var ch *conversationui.ContentHeight
	if len(transcriptAnchor) > 0 && !transcriptAnchor[0] {
		// Child work details have their own scroll container. Their height
		// changes must not reset the main conversation's follow animation.
		ch = animatedContentHeight(frame, func() bool { return open }, 180*time.Millisecond, build)
	} else {
		baseline := open && !(liveReasoning && freshReasoning)
		if liveReasoning && open {
			list := v.lists[v.Model.SessionID]
			animFn := func() *n.Animation {
				if !conversationui.TranscriptScrollable(list.ScrollState()) {
					return &conversationFollowAnimation
				}
				return nil
			}
			ch = conversationui.AnimatedContentHeightWith(frame, func() bool { return open }, baseline, animFn, build)
			ch.OnDelta(func(delta float32) {
				if delta != 0 && list != nil {
					list.ClearFollowAnimation()
				}
			})
		} else {
			dur := 180 * time.Millisecond
			if domain.ReasoningSummary(item) {
				dur = reasoningMorphDuration
			}
			ch = v.transcriptContentHeight(frame, func() bool { return open }, baseline, dur, build)
		}
	}
	return ch.CollapseState()
}

func (v *View) activityResultContents(t *n.Theme, item domain.Item, key string, liveReasoning, freshReasoning bool) {
	c := n.Current()
	reasoning := domain.ReasoningSummary(item)
	_, inlineFile := conversationui.ToolTitle(item)
	text, parts, raw := conversationui.ToolResult(item)
	stack := n.Column().Key("result-stack").Style(s.Width(s.Fill), s.Gap(8))
	if reasoning {
		stack.Style(s.Padding(8, 0, 0, transcriptGlyphSlot+6)).Draw(func(p *n.Painter, r n.Rect) {
			if h := r.H - 10; h > 0 {
				p.Fill(n.Rect{X: r.X + transcriptGlyphSlot/2 - .5, Y: r.Y + 8, W: 1, H: h}, c.Theme().Border, 0)
			}
		})
	} else {
		stack.Style(s.Padding(8, 0, 0, 0))
	}
	codeFontFn := func() string { return v.signals().appearanceSig.Get().CodeFont }
	stack.Children(func() {
		if item.Cwd != "" {
			n.Row().Key("tool-cwd").Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Baseline), resultBlockMotion()).Children(func() {
				n.Text("工作目录").Style(s.FontSize(transcriptCaptionSize), s.FixedLineHeight(18), s.TextColor(colorSubtle), s.NoShrink(true))
				n.Text(item.Cwd).Style(s.Font(codeFontFn), s.FontSize(transcriptCaptionSize), s.FixedLineHeight(18), s.TextColor(s.Palette.TextMuted), s.MinWidth(0), s.Grow(1), s.SingleLine(true), s.Ellipsis("…")).Selectable().Tooltip(item.Cwd)
			})
		}
		if len(item.Locations) > 0 {
			n.Row().Key("tool-locations").Style(s.Width(s.Fill), s.Wrap(true), s.Gap(6), resultBlockMotion()).Children(func() {
				for idx, loc := range item.Locations {
					locText := loc.Path
					if loc.Line > 0 {
						locText = fmt.Sprintf("%s:%d", loc.Path, loc.Line)
					}
					if locText == "" {
						continue
					}
					n.Text(locText).Key(fmt.Sprintf("loc:%d", idx)).Style(s.Font(codeFontFn), s.FontSize(transcriptCaptionSize), s.FixedLineHeight(18), s.Padding(1, 6), s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Radius(4), s.TextColor(s.Palette.TextMuted)).Selectable()
				}
			})
		}
		if len(item.SearchResults) > 0 {
			n.Column().Key("search-results").Style(s.Width(s.Fill), s.Gap(6), resultBlockMotion()).Children(func() {
				for idx, res := range item.SearchResults {
					res := res
					entry := n.Column().Key(fmt.Sprintf("sr:%d", idx)).Style(s.Width(s.Fill), s.Gap(2), s.Padding(6, 8), s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Radius(6))
					entry.Children(func() {
						headline := strings.TrimSpace(res.Title)
						if headline == "" {
							headline = strings.TrimSpace(res.Path)
						}
						if headline == "" {
							headline = strings.TrimSpace(res.URL)
						}
						if res.Path != "" && res.Line > 0 && headline == res.Path {
							headline = fmt.Sprintf("%s:%d", res.Path, res.Line)
						}
						if headline != "" {
							if safeExternalURL(res.URL) {
								btn := n.ButtonBase().Key("sr-link").Style(s.AlignSelf(s.Start)).Label(headline).Tooltip(res.URL)
								btn.Children(func() {
									n.Text(headline).Style(s.FontSize(12), s.FontWeight(500), s.FixedLineHeight(18), textHoverStyle(s.Palette.Text), s.SingleLine(true), s.Ellipsis("…"))
								})
								btn.OnClick(func() {
									if err := mygo.Shell.OpenExternal(res.URL); err != nil {
										v.Model.Error = err.Error()
										v.Sync()
									}
								})
							} else {
								n.Text(headline).Style(s.FontSize(12), s.FontWeight(500), s.FixedLineHeight(18), s.TextColor(s.Palette.Text), s.SingleLine(true), s.Ellipsis("…")).Selectable()
							}
						}
						if res.URL != "" && res.URL != headline {
							n.Text(res.URL).Style(s.Font(codeFontFn), s.FontSize(transcriptCaptionSize), s.FixedLineHeight(16), s.TextColor(colorSubtle), s.SingleLine(true), s.Ellipsis("…")).Selectable()
						}
						if res.Snippet != "" {
							n.Text(res.Snippet).Style(s.Width(s.Fill), s.FontSize(transcriptCaptionSize), s.FixedLineHeight(18), s.TextColor(s.Palette.TextMuted), s.MaxLines(3), s.Ellipsis("…")).Selectable()
						}
					})
				}
			})
		}
		if text != "" {
			if reasoning {
				v.reasoningMarkdown(item.ID, item, text, 12, 20, liveReasoning, freshReasoning)
			} else {
				resultText(text, s.Palette.TextMuted, func(el n.Element) { v.decoratePlainFindText(el, item, text, nil) }).
					Style(s.FontSize(12), s.FixedLineHeight(20), s.TextColor(s.Palette.TextMuted), resultBlockMotion()).Selectable()
			}
		}
		for _, file := range item.Files {
			n.Column().Key("file:"+file.Path).Style(s.Width(s.Fill), s.Gap(6), resultBlockMotion()).Children(func() {
				if inlineFile == "" {
					n.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Baseline)).Children(func() {
						n.Text(file.Path).Style(s.FontSize(11), s.FixedLineHeight(20), s.Grow(1)).Selectable()
						kind := map[string]string{"add": "新增", "delete": "删除", "update": "修改"}[file.Kind]
						if file.Destination != "" {
							kind = "移动"
						}
						n.Text(kind).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
					})
				}
				if file.Destination != "" {
					n.Text("→ "+file.Destination).Key("destination").Style(s.FontSize(11), s.FixedLineHeight(20), s.TextColor(s.Palette.TextMuted), resultBlockMotion())
				}
				if file.Patch != "" {
					v.activityDiff(t, key+"/"+file.Path, file)
				}
			})
		}
		occurrences := map[string]int{}
		for i, part := range parts {
			identity := resultPartKey(part, i)
			occurrence := occurrences[identity]
			occurrences[identity]++
			block := n.Column().Key(fmt.Sprintf("%s:%d", identity, occurrence)).Style(s.Width(s.Fill), s.Gap(4), resultBlockMotion())
			block.Children(func() {
				v.richContentPart(t, part, item, i, reasoning, liveReasoning, freshReasoning)
			})
		}
		if item.McpApp != nil {
			v.mcpAppSurfaceCard(t, item)
		}
		if item.UserFeedback != "" {
			n.Row().Key("user-feedback").Style(s.Width(s.Fill), s.Gap(6), s.Padding(6, 10), s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Radius(6), s.Align(s.Baseline), resultBlockMotion()).Children(func() {
				n.Text("用户反馈").Style(s.FontSize(transcriptCaptionSize), s.FixedLineHeight(18), s.TextColor(colorSubtle), s.NoShrink(true))
				n.Text(item.UserFeedback).Style(s.FontSize(12), s.FixedLineHeight(18), s.TextColor(s.Palette.TextMuted), s.MinWidth(0), s.Grow(1)).Selectable()
			})
		}
		if len(raw) != 0 {
			details := domain.Item{ID: item.ID + ":raw", Name: "查看原始结果", Parts: raw, Final: item.Final}
			rawKey := key + "/raw"
			collapsedSig := n.NewSignal(v.activityCollapsed(rawKey))
			n.Column().Key("raw-tool-result").Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
				v.activityHeading(t, details, collapsedSig.Peek(), true).OnClick(func() {
					next := !collapsedSig.Peek()
					v.Model.Collapsed[rawKey] = next
					collapsedSig.Set(next)
				})
				frame := n.Column().Key("body").Style(s.Width(s.Fill), s.Overflow(s.Clip))
				conversationui.AnimatedContentHeight(frame, func() bool { return !collapsedSig.Get() }, !collapsedSig.Peek(), 180*time.Millisecond, func() {
					v.activityResultContents(t, details, rawKey, false, false)
				})
			})
		}
		for _, agent := range item.Agents {
			n.Column().Key("agent:"+agent.ID).Style(s.Width(s.Fill), s.Gap(4), resultBlockMotion()).Children(func() {
				n.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Baseline)).Children(func() {
					font := n.Font{Family: c.Theme().Font, Size: transcriptCaptionSize, Weight: 400}
					transcriptStatusDot(agent.ID, font, t.TextMuted, false)
					n.Text(agent.ID).Style(s.FontSize(transcriptCaptionSize), s.FixedLineHeight(20), s.Grow(1))
					n.Text(activityStatus(agent.Status)).Key("status").Style(s.FontSize(transcriptCaptionSize), s.FixedLineHeight(20), s.TextColor(s.Palette.TextMuted)).ContentTransition(n.ContentTransition{Animation: motionAnimation(180 * time.Millisecond)})
				})
				if agent.Message != "" {
					n.Text(agent.Message).Key("message").ContentTransition(n.ContentTransition{Animation: motionAnimation(180 * time.Millisecond)}).Style(s.FontSize(12), s.FixedLineHeight(20), s.TextColor(s.Palette.TextMuted), s.Padding(0, transcriptGlyphSlot+8, 0, transcriptGlyphSlot+8), resultBlockMotion())
				}
			})
		}
		if item.Truncated {
			n.Text("内容过长，已截断显示").Key("truncated").Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), resultBlockMotion())
		}
	})
}

func (v *View) reasoningMarkdownTheme(t *n.Theme, fontSize, lineHeight float32) *markdown.Theme {
	codeSize := float32(11) / fontSize
	if fontSize <= 11 {
		codeSize = 1
	}
	blockSpacing := float32(8) / fontSize
	if fontSize <= 11 {
		blockSpacing = float32(6) / fontSize
	}
	headingScale := [6]float32{1.15, 1.1, 1.05, 1, 1, 1}
	if fontSize <= 11 {
		headingScale = [6]float32{1.08, 1.05, 1, 1, 1, 1}
	}
	th := &markdown.Theme{
		Font:          t.Font,
		FontSize:      fontSize,
		CodeFont:      v.Model.Preferences.CodeFont,
		CodeSize:      codeSize,
		LineHeight:    lineHeight / fontSize,
		Text:          t.TextMuted,
		Muted:         t.TextMuted,
		Strong:        t.TextMuted,
		StrongWeight:  600,
		Code:          t.TextMuted,
		LinkWeight:    500,
		LinkUnderline: true,
		BlockSpacing:  blockSpacing,
		ItemSpacing:   2 / fontSize,
	}
	for i := range th.Headings {
		th.Headings[i] = markdown.HeadingStyle{
			Size:   headingScale[i],
			Weight: 600,
			Color:  t.TextMuted,
			Top:    0.55,
			Bottom: 0.25,
		}
	}
	th.Headings[0].Weight = 650
	return th
}

func (v *View) reasoningMarkdown(streamKey string, item domain.Item, text string, fontSize, lineHeight float32, live, fresh bool) float32 {
	c := n.Current()
	root := n.Column().Style(s.Width(s.Fill))
	entry := v.reasoningStreamEntry(streamKey)
	t := c.Theme()
	opts := markdown.Options{
		ShareSelection: true,
		WrapCode:       true,
		Theme:          v.reasoningMarkdownTheme(t, fontSize, lineHeight),
	}
	v.bindMarkdownLinks(&opts)
	sid := v.Model.SessionID
	useLiveSig := item.ID != "" && item.WorkID == "" && text == conversationui.ReasoningSummaryText(item)
	var streamSig *streamItemSignals
	if useLiveSig {
		streamSig = v.streamItemSig(streamItemKey(sid, item.ID))
		if streamSig.text.Peek() != text && text != "" {
			streamSig.text.Set(text)
		}
		if streamSig.done.Peek() != !live {
			streamSig.done.Set(!live)
		}
	}
	if item.ID != "" && text != "" {
		opts.DecorateRange = func() *markdown.RangeDecoration {
			_ = v.signals().findRev.Get()
			cur := text
			if useLiveSig && streamSig != nil {
				cur = streamSig.text.Peek()
			}
			return v.findDecorationFor(item, cur, c.Theme().Dark)
		}
	}
	reduceMotion := c.Preferences().ReduceMotion
	inherited := entry.presented != "" && strings.HasPrefix(text, entry.presented)
	if reduceMotion || !live {
		opts.Reveal = &markdown.Reveal{Unit: markdown.AtOnce, Fade: -1}
	} else {
		initialShown := 0
		if !fresh || inherited {
			initialShown = len(entry.presented)
			if initialShown <= 0 {
				initialShown = len(text)
			}
		}
		opts.Reveal = &markdown.Reveal{Unit: markdown.ByCharacter, Fade: 180 * time.Millisecond, Smooth: true, InitialShown: initialShown}
	}
	var delta float32
	root.Children(func() {
		delta = v.markdownHeightDelta(func() {
			var md *markdown.ViewElement
			if useLiveSig && streamSig != nil {
				md = markdown.Stream(streamSig.text, streamSig.done, &opts)
			} else if live {
				md = markdown.Stream(text, false, &opts)
			} else {
				md = markdown.View(text, &opts)
			}
			md.Key("md").Style(s.Width(s.Fill))
		})
	})
	entry.presented = text
	return delta
}

// Fade received suffixes in place. Earlier bytes keep their original ink;
// do not crossfade a whole tool result every time another delta arrives.
func resultText(text string, color s.Color, decorate ...func(n.Element)) n.Element {
	root := n.Column().Style(s.Width(s.Fill))
	root.Children(func() {
		e := n.Text(text).Style(s.Width(s.Fill), s.TextColor(color)).
			ContentTransition(n.ContentTransition{Animation: motionAnimation(180 * time.Millisecond)})
		for _, apply := range decorate {
			apply(e)
		}
	})
	return root
}

// Resource identity survives an authoritative result replacing/reordering parts.
// Plain segments have no source ID; their position within the item is stable.
func resultPartKey(part domain.ContentPart, index int) string {
	if part.Attachment != nil {
		return "part:" + part.Kind + ":" + part.Attachment.ID
	}
	return fmt.Sprintf("part:%s:%d", part.Kind, index)
}

func resultBlockMotion() s.Attr {
	c := n.Current()
	if c.Preferences().ReduceMotion {
		return fadeStyle(180 * time.Millisecond)
	}
	return s.Of(
		s.Enter(s.Opacity(0)),
		s.Exit(s.Opacity(0)),
		n.Animate(&n.Transition{Animation: motionAnimation(180 * time.Millisecond), Opacity: true, Position: true}),
	)
}

func (v *View) activityDiff(t *n.Theme, key string, file domain.FileChange) {
	if v.activityPatches == nil {
		v.activityPatches = map[string]*activityPatch{}
	}
	state := v.activityPatches[key]
	if state == nil || state.Source != file.Patch || state.Kind != file.Kind {
		state = &activityPatch{Source: file.Patch, Kind: file.Kind, State: editor.DiffState{Layout: editor.DiffUnified, Wrap: true}}
		// Added/deleted files carry their full contents; only updates are patches.
		switch file.Kind {
		case "add":
			state.State.Old, state.State.New = editor.NewBuffer(""), editor.NewBuffer(file.Patch)
		case "delete":
			state.State.Old, state.State.New = editor.NewBuffer(file.Patch), editor.NewBuffer("")
		default:
			if files, err := editor.ParsePatch(file.Patch); err == nil && len(files) > 0 && len(files[0].Hunks) > 0 {
				state.State.SetPatch(files[0])
				state.Headers = len(files[0].Hunks)
			} else {
				state.Raw = true
			}
		}
		v.activityPatches[key] = state
	}
	if state.Raw {
		n.ScrollView().Key(key).Style(s.Width(s.Fill), s.MaxHeight(220)).Label("文件补丁：" + file.Path).Children(func() {
			n.Text(file.Patch).Style(s.Width(s.Fill), s.Font(func() string { return v.signals().appearanceSig.Get().CodeFont }), s.FontSize(11), s.FixedLineHeight(20), s.Padding(8, 10), s.Background(colorCodeSurface)).Selectable()
		})
		return
	}
	added, deleted, addFill, delFill := gitColors(t)
	state.State.Font = editor.Font{Family: "Menlo", Size: 11, Weight: 400}
	state.State.LineHeight = 20.0 / 11
	state.State.Indicators = editor.DiffClassic
	state.State.Theme = &editor.Theme{Background: codeSurface(t), Text: t.Text, LineNumber: subtle(t), Added: added, Deleted: deleted, AddedBackground: addFill, DeletedBackground: delFill}
	state.State.Refresh()
	if state.Height == 0 {
		_, removedLines := state.State.Stats()
		state.Height = min(float32(220), float32(state.State.New.LineCount()+removedLines)*20+float32(state.Headers)*32)
	}
	heightSig := n.NewSignal(state.Height)
	// Let the native viewer account for wraps and headers after layout. Keep
	// its bounded viewport and internal scrolling for large changes.
	editor.DiffView(&state.State).Key(key).Style(
		s.Width(s.Fill),
		s.Height(func() s.Length { return s.Px(heightSig.Get()) }),
		resultBlockMotion(),
	).Label("文件补丁：" + file.Path).DrawOver(func(_ *n.Painter, _ n.Rect) {
		if measured := state.State.ContentHeight(); measured > 0 {
			height := min(float32(220), max(float32(20), measured))
			if math.Abs(float64(height-state.Height)) > .5 {
				state.Height = height
				heightSig.Set(height)
			}
		}
	})
}
