package ui

import (
	"fmt"
	"github.com/egoist/mygo"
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

func toolRowStatus(item domain.Item, t *n.Theme) (string, n.Color) {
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
		return "", n.Color{}
	case "starting":
		if item.Presentation == "command" {
			return "", n.Color{}
		}
		return "正在启动", subtle(t)
	case "running":
		if item.Presentation == "command" {
			return "", n.Color{}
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

func (v *View) activityItem(c *n.Context, t *n.Theme, item domain.Item, transcriptAnchor ...bool) {
	v.activityItemWithTitle(c, t, item, nil, transcriptAnchor...)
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

func (v *View) activityItemWithTitle(c *n.Context, t *n.Theme, item domain.Item, titleInfo *conversationui.ToolTitleInfo, transcriptAnchor ...bool) {
	if domain.ContinuationPresentation(item.Presentation) {
		if item.DelegationReport != nil && len(item.DelegationReport.Events) > 0 {
			v.delegationReportDisclosure(c, t, item, true, transcriptAnchor...)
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
		n.Row(c).Gap(5).AlignItems(n.Baseline).Children(func() {
			transcriptSymbol(c, icon, label, font, t.TextMuted)
			n.Text(c, label).FontSize(font.Size).FixedLineHeight(20).SingleLine().TextColor(t.TextMuted)
		})
		return
	}
	if item.Presentation == "compaction" {
		v.contextCompactionItem(c, t, item, transcriptAnchor...)
		return
	}
	if item.SystemNotice != nil || item.Presentation == "system_notice" {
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
	if item.DelegationGroup != nil {
		v.delegationGroupCard(c, t, item)
		return
	}
	if item.DelegationReport != nil {
		v.delegationReportDisclosure(c, t, item, domain.ContinuationMarker(item), transcriptAnchor...)
		return
	}
	if item.Kind == "activity" && item.Presentation == "agents" {
		label := strings.TrimSpace(item.Name + " " + strings.TrimPrefix(item.Text, "代理"))
		font := n.Font{Family: t.Font, Size: transcriptCaptionSize, Weight: 400}
		n.Row(c.Key("agent-event")).FillWidth().Gap(6).AlignItems(n.Baseline).Children(func() {
			transcriptSymbol(c, transcriptAgentIcon, label, font, t.TextMuted)
			n.Text(c, label).FontSize(transcriptCaptionSize).FixedLineHeight(20).TextColor(t.TextMuted).Selectable().
				ContentTransition(n.ContentTransition{Animation: animationPointer(c, 180*time.Millisecond)})
		})
		return
	}
	item = conversationui.ReasoningForDisplay(item)
	key := "activity:" + v.Model.SessionID + "/" + item.ID
	inlineWait := isInlineWaitItem(item)
	hasBody := !inlineWait && activityHasBody(item)
	if domain.ReasoningSummary(item) {
		v.reasoningActivityItem(c, t, item, key, hasBody, transcriptAnchor...)
		return
	}
	collapsed := !inlineWait && v.activityCollapsed(key)
	button := v.activityHeading(c, t, item, collapsed, hasBody, titleInfo)
	if button.Clicked() && hasBody {
		if list := v.lists[v.Model.SessionID]; list != nil && (len(transcriptAnchor) == 0 || transcriptAnchor[0]) {
			list.KeepRowWithinContent(v.currentTranscriptRow, button.Bounds().Y-list.Bounds(c).Y)
		}
		collapsed = !collapsed
		v.Model.Collapsed[key] = collapsed
	}
	if inlineWait {
		return
	}
	v.activityBodyDisclosure(c, t, item, key, hasBody && !collapsed, false, false, transcriptAnchor...)
}

func (v *View) activityHeading(c *n.Context, t *n.Theme, item domain.Item, collapsed bool, hasBody bool, titleInfo ...*conversationui.ToolTitleInfo) n.Element {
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
	heading := c.Key("activity-heading")
	var button n.Element
	if hasBody {
		button = n.ButtonBase(heading).Expanded(!collapsed)
	} else {
		button = n.Row(heading)
	}
	twoTone := item.Kind == "tool" && !inlineWait
	var verbColor, targetColor n.Color
	if twoTone {
		verbColor = namedTextHoverColor(c, button, "tool-verb-hover", toolVerbColor(t))
		targetColor = namedTextHoverColor(c, button, "tool-target-hover", toolTargetColor(t))
	} else {
		verbColor = textHoverColor(c, button, t.TextMuted)
		targetColor = verbColor
	}
	button.AlignSelf(n.Start).MinHeight(20).Justify(n.Start)
	accessibleLabel := label
	if command && cmd != "" && info.Verb == "" && info.CodeTarget {
		accessibleLabel = cmd
	}
	if hasBody || command {
		button.Label(accessibleLabel)
	}
	if command {
		button.ContextMenu(commandCopyMenu(c, cmd))
	}
	tooltipText := info.Tooltip
	if tooltipText == "" {
		tooltipText = label
	}
	hasDistinctTooltip := info.Tooltip != "" && info.Tooltip != label && !(command && info.Verb == "" && info.CodeTarget && info.Tooltip == cmd)
	if hasDistinctTooltip {
		button.Tooltip(info.Tooltip)
	}
	button.Children(func() {
		n.Row(c).Gap(6).AlignItems(n.Baseline).Children(func() {
			font := n.Font{Family: c.Theme().Font, Size: transcriptCaptionSize, Weight: 400}
			metadataMotion := resultBlockMotion(c)
			if item.Kind == "activity" {
				transcriptSymbol(c, activityIcon(item.Presentation), label, font, verbColor)
			}
			var spanBuf [4]n.Span
			spans := spanBuf[:0]
			if info.Verb != "" {
				vColor := verbColor
				if info.Target == "" {
					vColor = targetColor
				}
				spans = append(spans, n.Span{Text: info.Verb, Color: vColor})
			}
			if info.Verb != "" && info.Target != "" {
				sep := info.Separator
				if sep == "" {
					sep = " "
				}
				spans = append(spans, n.Span{Text: sep, Color: verbColor})
			}
			if info.Target != "" {
				targetSpan := n.Span{Text: info.Target, Color: targetColor}
				if twoTone && info.CodeTarget && v.Model.Preferences.CodeFont != "" {
					targetSpan.Font = v.Model.Preferences.CodeFont
				}
				spans = append(spans, targetSpan)
			}
			if info.Meta != "" {
				prefix := " · "
				if len(spans) == 0 {
					prefix = ""
				}
				spans = append(spans, n.Span{Text: prefix + info.Meta, Color: verbColor})
			}
			if len(spans) == 0 {
				spans = []n.Span{{Text: label, Color: targetColor}}
			}
			var title n.Element
			if len(spans) == 1 {
				title = n.Text(c, spans[0].Text).ContentTransition(n.ContentTransition{Animation: animationPointer(c, 180*time.Millisecond)}).FontSize(transcriptCaptionSize).FixedLineHeight(20).TextColor(spans[0].Color).MinWidth(0)
				if spans[0].Font != "" {
					title.Font(spans[0].Font)
				}
			} else {
				title = n.RichText(c, spans...).ContentTransition(n.ContentTransition{Morph: true, Animation: animationPointer(c, 180*time.Millisecond)}).FontSize(transcriptCaptionSize).FixedLineHeight(20).TextColor(targetColor).MinWidth(0)
			}
			if command && info.Verb == "" && info.CodeTarget {
				title.MaxLines(2).Ellipsis("…")
			} else {
				title.SingleLine().Ellipsis("…")
			}
			if duration != "" {
				n.Text(c.Key("wait-duration"), duration).SingleLine().Shrink(0).FontSize(transcriptCaptionSize).FixedLineHeight(20).TextColor(verbColor)
			} else if item.Final && item.DurationMS != nil && *item.DurationMS > 0 {
				n.Text(c.Key("tool-duration"), formatCompactDurationMS(*item.DurationMS)).SingleLine().Shrink(0).FontFeatures("tnum").FontSize(transcriptCaptionSize).FixedLineHeight(20).TextColor(subtle(t))
			}
			if !hasDistinctTooltip {
				title.TooltipWhenTruncated(tooltipText)
			}
			if status, statusColor := toolRowStatus(item, t); status != "" {
				animation := motionAnimation(c, 160*time.Millisecond)
				n.Text(c.Key("activity-status"), status).SingleLine().Shrink(0).FontSize(font.Size).FixedLineHeight(20).TextColor(statusColor).
					ContentTransition(n.ContentTransition{Animation: &animation}).Transition(metadataMotion)
			}
			if hasBody {
				angle := float32(0)
				if collapsed {
					angle = -90
				}
				inlineSymbol(c.Key("activity-chevron"), transcriptChevron, label, font, 14, verbColor, angle).Shrink(0).Transition(metadataMotion)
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

const reasoningMorphDuration = 260 * time.Millisecond

func (v *View) reasoningActivityItem(c *n.Context, t *n.Theme, item domain.Item, key string, hasBody bool, transcriptAnchor ...bool) {
	if h := v.outgoingSteerReasoning(item.ID); h != nil && !hasBody && v.runningReasoning != item.ID {
		remaining := 1 - h.fraction(c.Now())
		opacity := remaining
		if h.toolOnly {
			// Reply footer glides the single live indicator across the steer
			// bubble from frame 0; keep only the shrinking layout clearance.
			opacity = 0
		}
		n.Column(c).Height(24 * remaining).FillWidth().Clip().Children(func() {
			if opacity > 0 {
				n.Column(c).Absolute().Top(0).Left(0).Right(0).Opacity(opacity).Children(func() {
					v.toolProgressLine(c, t, h.reasoning.label, h.reasoning.elapsed, h.reasoning.shimmerAt, opacity)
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
	button := n.ButtonBase(c.Key("activity-heading")).AlignSelf(n.Start).MinHeight(20).Justify(n.Start)
	liveState := n.Local(button, "reasoning-live-state", func() reasoningLiveState { return reasoningLiveState{} })
	var fh *indicatorHandoff
	var fhU float32 = 1
	if liveStatus {
		fh, fhU = v.activeIndicatorHandoff(item.ID)
		caption, phase := "正在思考", c.Now()
		if p := v.runningProgress; p != nil && p.turn == item.TurnID {
			caption = p.activityCaption(c, "正在思考")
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
	morphAnim := motionAnimation(c, reasoningMorphDuration)
	if !c.Preferences().ReduceMotion {
		morphAnim.Ease = n.EaseInOut
	}
	liveProgress := target
	settledIconAlpha := float32(1)
	settledHeadingAlpha := float32(1)
	if liveStatus {
		settledIconAlpha = 0
		settledHeadingAlpha = 0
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
		button.Jump("reasoning-live", target)
		button.Jump("reasoning-settled-icon", settledIconAlpha)
		button.Jump("reasoning-settled-heading", settledHeadingAlpha)
	} else if liveStatus {
		liveProgress = button.AnimateTo("reasoning-live", 1, morphAnim)
		settledIconAlpha = button.Jump("reasoning-settled-icon", 0)
		settledHeadingAlpha = button.Jump("reasoning-settled-heading", 0)
	} else if streaming || turnStillActive {
		// The entire live indicator glides down into the footer below (for both
		// streaming reasoning and single-packet Final reasoning summaries); vacate
		// this row's live dot immediately so two green dots never coexist.
		liveProgress = button.Jump("reasoning-live", 0)
		settledIconAlpha = button.Jump("reasoning-settled-icon", 1)
		settledHeadingAlpha = button.AnimateTo("reasoning-settled-heading", 1, motionAnimation(c, 180*time.Millisecond))
	} else {
		liveProgress = button.AnimateTo("reasoning-live", 0, morphAnim)
		settledIconAlpha = button.Jump("reasoning-settled-icon", 1-liveProgress)
		settledHeadingAlpha = button.Jump("reasoning-settled-heading", 1)
	}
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
	color := t.TextMuted
	if !liveStatus && hasBody {
		color = textHoverColor(c, button, t.TextMuted)
	}
	glideU := fh.GlideFraction(v.frameTime, c.Preferences().ReduceMotion)
	glidingDown := fh != nil && fh.Glide != nil && fh.Glide.OriginY > 0 && glideU < 1 && liveStatus && !c.Preferences().ReduceMotion
	var glideFn func(n.Rect) n.Transform
	if glidingDown {
		glideFn = v.indicatorGlideTransformFunc(fh.Glide.OriginY, fh.Glide.OriginScrollY, 0, glideU, false)
	}
	button.Children(func() {
		line := n.Row(c.Key("heading-line")).Height(20).AlignItems(n.Baseline)
		if (streaming || turnStillActive) && settledHeadingAlpha < 1 {
			line.Opacity(settledHeadingAlpha)
		}
		v.smoothedIndicatorShimmer(c, line, liveState.phase, t.Text, liveProgress, glidingDown)
		line.Children(func() {
			font := n.Font{Family: c.Theme().Font, Size: transcriptCaptionSize, Weight: 400}
			indicatorIconCrossfade(c, activityIcon("reasoning"), summaryLabel, font, color, t.Success, settledIconAlpha, liveProgress, liveStatus, liveState.phase, glideFn)
			titleAnim := morphAnim
			if liveStatus {
				metaRow := n.Row(c.Key("reasoning-live-meta")).Height(20).AlignItems(n.Baseline)
				if glidingDown && glideFn != nil {
					metaRow.TransformFunc(glideFn)
				}
				metaRow.Children(func() {
					v.animatedStatusLabelSlot(c, t, "heading-label-box", "heading-label", displayLabel, color, 180*time.Millisecond, item.ID, fh, fhU)
					if liveState.started != nil && !liveState.started.IsZero() {
						clockSlot := n.Row(c.Key("elapsed-slot")).Height(20).AlignItems(n.Baseline)
						clockSlot.Children(func() {
							runningElapsed(c.Key("elapsed"), liveState.started, t.TextMuted, true)
						})
					}
				})
			} else {
				n.Column(c.Key("heading-label-box")).MinHeight(20).MinWidth(0).Shrink(1).Children(func() {
					n.Text(c.Key("heading-label"), displayLabel).
						ContentTransition(n.ContentTransition{Animation: &titleAnim}).
						FontSize(transcriptCaptionSize).FixedLineHeight(20).TextColor(color).
						MinWidth(0).MaxLines(2).Ellipsis("…").TooltipWhenTruncated(summaryLabel)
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
					trailing := n.Row(c.Key("trailing-slot")).Height(20).Shrink(0).AlignItems(n.Baseline)
					if clockOpacity > 0 {
						clockFont := n.Font{Family: c.Theme().Font, Size: transcriptCaptionSize, Weight: 400, Features: "tnum"}
						clockW, _ := n.ShapeText(elapsedActivityLabel(*liveState.started, c.Now()), clockFont, 0).Size()
						trailing.MinWidth(clockW + 6)
					}
					trailing.Children(func() {
						if status != "" || hasBody {
							meta := n.Row(c.Key("settled-meta")).MarginStart(6).Gap(6).Shrink(0).AlignItems(n.Baseline).Opacity(metaOpacity)
							meta.Children(func() {
								if status != "" {
									animation := motionAnimation(c, 160*time.Millisecond)
									n.Text(c.Key("activity-status"), status).SingleLine().Shrink(0).FontSize(font.Size).FixedLineHeight(20).TextColor(t.TextMuted).
										ContentTransition(n.ContentTransition{Animation: &animation})
								}
								if hasBody {
									angle := float32(0)
									if !open {
										angle = -90
									}
									inlineSymbol(c.Key("activity-chevron"), transcriptChevron, summaryLabel, font, 14, color, angle).Shrink(0)
								}
							})
						}
						if clockOpacity > 0 {
							clockSlot := n.Row(c.Key("elapsed-slot")).Absolute().Left(0).Top(0).Height(20).AlignItems(n.Baseline).Opacity(clockOpacity)
							clockSlot.Children(func() {
								runningElapsed(c.Key("elapsed"), liveState.started, t.TextMuted, true)
							})
						}
					})
				}
			}
		})
	})
	if button.Clicked() && !liveStatus && hasBody {
		if list := v.lists[v.Model.SessionID]; list != nil && (len(transcriptAnchor) == 0 || transcriptAnchor[0]) {
			list.KeepRowWithinContent(v.currentTranscriptRow, button.Bounds().Y-list.Bounds(c).Y)
		}
		if streaming {
			entry.collapsedByUser = !entry.collapsedByUser
			open = !entry.collapsedByUser
		} else {
			next := !v.activityCollapsed(key)
			v.Model.Collapsed[key] = next
			open = !next
		}
	}
	bodyReported, bodyNatural, collapseStarted, collapseDuration := v.activityBodyDisclosure(c, t, item, key, open, streaming, entry.fresh, transcriptAnchor...)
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

func (v *View) activityBodyDisclosure(c *n.Context, t *n.Theme, item domain.Item, key string, open, liveReasoning, freshReasoning bool, transcriptAnchor ...bool) (reported, natural float32, started time.Time, duration time.Duration) {
	// Keep the measured stack in layout while it closes. Element exit
	// snapshots alone do not reserve height for the transcript that follows.
	frame := n.Column(c.Key("activity-body")).FillWidth().Clip().Margin(-8, 0, 0, 0)
	retained := n.Local(frame, "item", func() domain.Item { return item })
	if open {
		*retained = item
	}
	build := func() float32 {
		return v.activityResultContents(c, t, *retained, key, liveReasoning, freshReasoning)
	}
	if len(transcriptAnchor) > 0 && !transcriptAnchor[0] {
		// Child work details have their own scroll container. Their height
		// changes must not reset the main conversation's follow animation.
		animatedContentHeight(c, frame, open, 180*time.Millisecond, build)
	} else {
		baseline := open && !(liveReasoning && freshReasoning)
		if liveReasoning && open {
			list := v.lists[v.Model.SessionID]
			var animation *n.Animation
			if !conversationui.TranscriptScrollable(list) {
				animation = &conversationFollowAnimation
			}
			var childDelta float32
			heightDelta := conversationui.AnimatedContentHeightWith(c, frame, open, baseline, animation, func() float32 {
				childDelta = build()
				return childDelta
			})
			if (heightDelta != 0 || childDelta != 0 || conversationui.ContentHeightPending(frame)) && list != nil {
				list.FollowAnimation = nil
			}
		} else {
			dur := 180 * time.Millisecond
			if domain.ReasoningSummary(item) {
				dur = reasoningMorphDuration
			}
			v.transcriptContentHeight(c, frame, open, baseline, dur, build)
		}
	}
	return conversationui.ContentHeightCollapseState(frame)
}

func (v *View) activityResultContents(c *n.Context, t *n.Theme, item domain.Item, key string, liveReasoning, freshReasoning bool) float32 {
	reasoning := domain.ReasoningSummary(item)
	_, inlineFile := conversationui.ToolTitle(item)
	text, parts, raw := conversationui.ToolResult(item)
	innerHeightDelta := float32(0)
	stack := n.Column(c.Key("result-stack")).FillWidth().Gap(8)
	if reasoning {
		stack.Padding(8, 0, 0, transcriptGlyphSlot+6).Draw(func(p *n.Painter, r n.Rect) {
			if h := r.H - 10; h > 0 {
				p.Fill(n.Rect{X: r.X + transcriptGlyphSlot/2 - .5, Y: r.Y + 8, W: 1, H: h}, t.Border, 0)
			}
		})
	} else {
		stack.Padding(8, 0, 0, 0)
	}
	stack.Children(func() {
		if item.Cwd != "" {
			n.Row(c.Key("tool-cwd")).FillWidth().Gap(6).AlignItems(n.Baseline).Transition(resultBlockMotion(c)).Children(func() {
				n.Text(c, "工作目录").FontSize(transcriptCaptionSize).FixedLineHeight(18).TextColor(subtle(t)).Shrink(0)
				n.Text(c, item.Cwd).Font(v.Model.Preferences.CodeFont).FontSize(transcriptCaptionSize).FixedLineHeight(18).TextColor(t.TextMuted).MinWidth(0).Grow(1).SingleLine().Ellipsis("…").Selectable().Tooltip(item.Cwd)
			})
		}
		if len(item.Locations) > 0 {
			n.Row(c.Key("tool-locations")).FillWidth().Wrap().Gap(6).Transition(resultBlockMotion(c)).Children(func() {
				for idx, loc := range item.Locations {
					locText := loc.Path
					if loc.Line > 0 {
						locText = fmt.Sprintf("%s:%d", loc.Path, loc.Line)
					}
					if locText == "" {
						continue
					}
					n.Text(c.Key(fmt.Sprintf("loc:%d", idx)), locText).Font(v.Model.Preferences.CodeFont).FontSize(transcriptCaptionSize).FixedLineHeight(18).
						Padding(1, 6).Background(t.Surface).Border(1, t.Border).Radius(4).TextColor(t.TextMuted).Selectable()
				}
			})
		}
		if len(item.SearchResults) > 0 {
			n.Column(c.Key("search-results")).FillWidth().Gap(6).Transition(resultBlockMotion(c)).Children(func() {
				for idx, res := range item.SearchResults {
					res := res
					entry := n.Column(c.Key(fmt.Sprintf("sr:%d", idx))).FillWidth().Gap(2).Padding(6, 8).
						Background(t.Surface).Border(1, t.Border).Radius(6)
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
								btn := n.ButtonBase(c.Key("sr-link")).AlignSelf(n.Start).Label(headline).Tooltip(res.URL)
								ink := textHoverColor(c, btn, t.Text)
								btn.Children(func() {
									n.Text(c, headline).FontSize(12).FontWeight(500).FixedLineHeight(18).TextColor(ink).SingleLine().Ellipsis("…")
								})
								if btn.Clicked() {
									if err := mygo.Shell.OpenExternal(res.URL); err != nil {
										v.Model.Error = err.Error()
									}
								}
							} else {
								n.Text(c, headline).FontSize(12).FontWeight(500).FixedLineHeight(18).TextColor(t.Text).SingleLine().Ellipsis("…").Selectable()
							}
						}
						if res.URL != "" && res.URL != headline {
							n.Text(c, res.URL).Font(v.Model.Preferences.CodeFont).FontSize(transcriptCaptionSize).FixedLineHeight(16).TextColor(subtle(t)).SingleLine().Ellipsis("…").Selectable()
						}
						if res.Snippet != "" {
							n.Text(c, res.Snippet).FillWidth().FontSize(transcriptCaptionSize).FixedLineHeight(18).TextColor(t.TextMuted).MaxLines(3).Ellipsis("…").Selectable()
						}
					})
				}
			})
		}
		if text != "" {
			if reasoning {
				innerHeightDelta += v.reasoningMarkdown(c.Key("summary"), item.ID, item, text, 12, 20, liveReasoning, freshReasoning)
			} else {
				resultText(c.Key("summary"), text, t.TextMuted, func(el n.Element) { v.decoratePlainFindText(c, el, item, text, nil) }).
					Transition(resultBlockMotion(c)).FontSize(12).FixedLineHeight(20).TextColor(t.TextMuted).Selectable()
			}
		}
		for _, file := range item.Files {
			n.Column(c.Key("file:" + file.Path)).FillWidth().Gap(6).Transition(resultBlockMotion(c)).Children(func() {
				if inlineFile == "" {
					n.Row(c).FillWidth().Gap(8).AlignItems(n.Baseline).Children(func() {
						n.Text(c, file.Path).FontSize(11).FixedLineHeight(20).Grow(1).Selectable()
						kind := map[string]string{"add": "新增", "delete": "删除", "update": "修改"}[file.Kind]
						if file.Destination != "" {
							kind = "移动"
						}
						n.Text(c, kind).FontSize(11).TextColor(t.TextMuted)
					})
				}
				if file.Destination != "" {
					n.Text(c.Key("destination"), "→ "+file.Destination).Transition(resultBlockMotion(c)).FontSize(11).FixedLineHeight(20).TextColor(t.TextMuted)
				}
				if file.Patch != "" {
					v.activityDiff(c, t, key+"/"+file.Path, file)
				}
			})
		}
		occurrences := map[string]int{}
		for i, part := range parts {
			identity := resultPartKey(part, i)
			occurrence := occurrences[identity]
			occurrences[identity]++
			block := n.Column(c.Key(fmt.Sprintf("%s:%d", identity, occurrence))).FillWidth().Gap(4).Transition(resultBlockMotion(c))
			block.Children(func() {
				innerHeightDelta += v.richContentPart(c, t, part, item, i, reasoning, liveReasoning, freshReasoning)
			})
		}
		if item.McpApp != nil {
			v.mcpAppSurfaceCard(c, t, item)
		}
		if item.UserFeedback != "" {
			n.Row(c.Key("user-feedback")).FillWidth().Gap(6).Padding(6, 10).Background(t.Surface).Border(1, t.Border).Radius(6).AlignItems(n.Baseline).Transition(resultBlockMotion(c)).Children(func() {
				n.Text(c, "用户反馈").FontSize(transcriptCaptionSize).FixedLineHeight(18).TextColor(subtle(t)).Shrink(0)
				n.Text(c, item.UserFeedback).FontSize(12).FixedLineHeight(18).TextColor(t.TextMuted).MinWidth(0).Grow(1).Selectable()
			})
		}
		if len(raw) != 0 {
			root := c.Key("raw-tool-result")
			details := domain.Item{ID: item.ID + ":raw", Name: "查看原始结果", Parts: raw, Final: item.Final}
			rawKey := key + "/raw"
			collapsed := v.activityCollapsed(rawKey)
			n.Column(root).FillWidth().Gap(8).Children(func() {
				if v.activityHeading(root, t, details, collapsed, true).Clicked() {
					collapsed = !collapsed
					v.Model.Collapsed[rawKey] = collapsed
				}
				open := !collapsed
				frame := n.Column(root.Key("body")).FillWidth().Clip()
				innerHeightDelta += conversationui.AnimatedContentHeight(root, frame, open, open, 180*time.Millisecond, func() float32 {
					return v.activityResultContents(root, t, details, rawKey, false, false)
				})
			})
		}
		for _, agent := range item.Agents {
			n.Column(c.Key("agent:" + agent.ID)).FillWidth().Gap(4).Transition(resultBlockMotion(c)).Children(func() {
				n.Row(c).FillWidth().Gap(8).AlignItems(n.Baseline).Children(func() {
					font := n.Font{Family: c.Theme().Font, Size: transcriptCaptionSize, Weight: 400}
					transcriptStatusDot(c, agent.ID, font, t.TextMuted, false)
					n.Text(c, agent.ID).FontSize(transcriptCaptionSize).FixedLineHeight(20).Grow(1)
					n.Text(c.Key("status"), activityStatus(agent.Status)).FontSize(transcriptCaptionSize).FixedLineHeight(20).TextColor(t.TextMuted).ContentTransition(n.ContentTransition{Animation: animationPointer(c, 180*time.Millisecond)})
				})
				if agent.Message != "" {
					n.Text(c.Key("message"), agent.Message).Transition(resultBlockMotion(c)).ContentTransition(n.ContentTransition{Animation: animationPointer(c, 180*time.Millisecond)}).FontSize(12).FixedLineHeight(20).TextColor(t.TextMuted).PaddingX(transcriptGlyphSlot + 8)
				}
			})
		}
		if item.Truncated {
			n.Text(c.Key("truncated"), "内容过长，已截断显示").Transition(resultBlockMotion(c)).FontSize(11).TextColor(t.TextMuted)
		}
	})
	return innerHeightDelta
}

type reasoningMarkdownState struct {
	options   markdown.Options
	mounted   bool
	streaming bool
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

func (v *View) reasoningMarkdown(c *n.Context, streamKey string, item domain.Item, text string, fontSize, lineHeight float32, live, fresh bool) float32 {
	root := n.Column(c).FillWidth()
	state := n.Local(root, "reasoning-md", func() reasoningMarkdownState {
		return reasoningMarkdownState{options: markdown.Options{ShareSelection: true, WrapCode: true}}
	})
	entry := v.reasoningStreamEntry(streamKey)
	t := c.Theme()
	state.options.Theme = v.reasoningMarkdownTheme(t, fontSize, lineHeight)
	v.bindMarkdownLinks(c, &state.options)
	state.options.DecorateRange = nil
	if item.ID != "" && text != "" {
		state.options.DecorateRange = v.findDecorationFor(item, text, t.Dark)
	}
	reduceMotion := c.Preferences().ReduceMotion
	inherited := !state.mounted && entry.presented != "" && strings.HasPrefix(text, entry.presented)
	streamThisFrame := false
	switch {
	case reduceMotion:
		state.options.Reveal = &markdown.Reveal{Unit: markdown.AtOnce, Fade: -1}
		state.streaming = false
	case live:
		initialShown := 0
		if !state.mounted && (!fresh || inherited) {
			initialShown = len(entry.presented)
			if initialShown <= 0 {
				initialShown = len(text)
			}
		}
		state.options.Reveal = &markdown.Reveal{Unit: markdown.ByCharacter, Fade: 180 * time.Millisecond, Smooth: true, InitialShown: initialShown}
		streamThisFrame = true
		state.streaming = true
	default:
		if state.streaming {
			state.options.Reveal = &markdown.Reveal{Unit: markdown.ByCharacter, Fade: 180 * time.Millisecond, Smooth: true}
		} else {
			state.options.Reveal = &markdown.Reveal{Unit: markdown.AtOnce, Fade: -1}
		}
	}
	var delta float32
	root.Children(func() {
		delta = v.markdownHeightDelta(func() {
			var el n.Element
			if streamThisFrame {
				el = markdown.Stream(c.Key("md"), text, &state.options).FillWidth()
			} else {
				el = markdown.View(c.Key("md"), text, &state.options).FillWidth()
			}
			if !live && markdown.Revealed(el) {
				state.streaming = false
			}
		})
	})
	state.mounted = true
	entry.presented = text
	return delta
}

// Fade received suffixes in place. Earlier bytes keep their original ink;
// do not crossfade a whole tool result every time another delta arrives.
type resultTextState struct {
	text    string
	appends []commandOutputAppend
}

func resultText(c *n.Context, text string, color n.Color, decorate ...func(n.Element)) n.Element {
	root := n.Column(c).FillWidth()
	state := n.Local(root, "appends", func() resultTextState { return resultTextState{text: text} })
	if text != state.text {
		if strings.HasPrefix(text, state.text) && !c.Preferences().ReduceMotion {
			state.appends = append(state.appends, commandOutputAppend{len(state.text), len(text), c.Now()})
		} else {
			state.appends = nil
		}
		state.text = text
	}
	spans := []n.Span{}
	from := 0
	active := state.appends[:0]
	for _, addition := range state.appends {
		progress := min(1, float32(c.Now().Sub(addition.at))/float32(180*time.Millisecond))
		if progress >= 1 || c.Preferences().ReduceMotion {
			continue
		}
		active = append(active, addition)
		if from < addition.start {
			spans = append(spans, n.Span{Text: text[from:addition.start]})
		}
		spans = append(spans, n.Span{Text: text[addition.start:addition.end], Color: color.Alpha(n.EaseOut(max(0, progress)))})
		from = addition.end
		c.AnimationFrame()
	}
	state.appends = active
	if from < len(text) {
		spans = append(spans, n.Span{Text: text[from:]})
	}
	root.Children(func() {
		e := n.RichText(c, spans...).FillWidth().TextColor(color)
		for _, apply := range decorate {
			apply(e)
		}
		if len(active) == 0 {
			e.ContentTransition(n.ContentTransition{Animation: animationPointer(c, 180*time.Millisecond)})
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

func resultBlockMotion(c *n.Context) n.ElementTransition {
	motion := fadeMotion(c, 180*time.Millisecond)
	motion.Position = !c.Preferences().ReduceMotion
	return motion
}

func (v *View) activityDiff(c *n.Context, t *n.Theme, key string, file domain.FileChange) {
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
		n.Scroll(c.Key(key)).FillWidth().MaxHeight(220).Label("文件补丁：" + file.Path).Children(func() {
			n.Text(c, file.Patch).FillWidth().Font(v.Model.Preferences.CodeFont).FontSize(11).FixedLineHeight(20).Padding(8, 10).Background(codeSurface(t)).Selectable()
		})
		return
	}
	added, deleted, addFill, delFill := gitColors(t)
	state.State.Font = n.Font{Family: "Menlo", Size: 11, Weight: 400, Antialiased: true}
	state.State.LineHeight = 20.0 / 11
	state.State.Indicators = editor.DiffClassic
	state.State.Theme = &editor.Theme{Background: codeSurface(t), Text: t.Text, LineNumber: subtle(t), Added: added, Deleted: deleted, AddedBackground: addFill, DeletedBackground: delFill}
	if state.Height == 0 {
		_, removedLines := state.State.Stats()
		state.Height = min(float32(220), float32(state.State.New.LineCount()+removedLines)*20+float32(state.Headers)*32)
	}
	// Let the native viewer account for wraps and headers after layout. Keep
	// its bounded viewport and internal scrolling for large changes.
	invalidate := c.Services().Invalidate
	editor.DiffView(c.Key(key), &state.State).Transition(resultBlockMotion(c)).FillWidth().Height(state.Height).Label("文件补丁：" + file.Path).DrawOver(func(_ *n.Painter, _ n.Rect) {
		if measured := state.State.ContentHeight(); measured > 0 {
			height := min(float32(220), max(float32(20), measured))
			if math.Abs(float64(height-state.Height)) > .5 {
				state.Height = height
				invalidate()
			}
		}
	})
}
