package ui

import (
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"shioji/internal/conversationui"
	"shioji/internal/domain"
)

func safeExternalURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != "" && u.User == nil
}

func formatCompactDurationMS(ms int64) string {
	if ms < 0 {
		return ""
	}
	if ms < 1000 {
		return fmt.Sprintf("%dms", ms)
	}
	if ms < 60_000 {
		return fmt.Sprintf("%.1fs", float64(ms)/1000)
	}
	s := ms / 1000
	return fmt.Sprintf("%d分%d秒", s/60, s%60)
}

func formatTokenDelta(before, after *int64) string {
	if before == nil && after == nil {
		return ""
	}
	if before != nil && after != nil {
		return fmt.Sprintf("%s → %s tokens", count(before), count(after))
	}
	if before != nil {
		return fmt.Sprintf("压缩前 %s tokens", count(before))
	}
	return fmt.Sprintf("压缩后 %s tokens", count(after))
}

func failureClassLabel(class string) string {
	switch class {
	case "auth_expired":
		return "登录凭据已过期"
	case "context_window_exceeded", "prompt_too_long":
		return "上下文长度超出限制"
	case "usage_limit", "billing_error", "blocking_limit":
		return "用量配额已耗尽"
	case "rate_limit", "rapid_refill_breaker":
		return "请求频率受限"
	case "overloaded":
		return "服务暂时过载"
	case "safety_verification":
		return "需要安全验证"
	case "network", "connection_failed":
		return "网络连接中断"
	case "budget_exhausted":
		return "预算上限已达"
	case "max_turns":
		return "已达最大执行轮次"
	case "model_error", "api_error":
		return "模型调用异常"
	case "image_error":
		return "图像输入异常"
	case "sandbox_error":
		return "沙箱执行异常"
	default:
		return "本轮执行失败"
	}
}

func nonExecutionLabel(kind string) string {
	switch kind {
	case "declined":
		return "已拒绝"
	case "rejected":
		return "已驳回"
	case "skipped":
		return "已跳过"
	case "cancelled":
		return "已取消"
	default:
		return ""
	}
}

func systemNoticeTone(level string, _ *n.Theme) (style.Color, *n.SVG) {
	switch level {
	case "error":
		return style.Palette.Danger, transcriptWarningIcon
	case "warning":
		return style.Palette.Warning, transcriptWarningIcon
	case "success":
		return style.Palette.Success, transcriptCheckIcon
	default:
		return style.Palette.TextMuted, transcriptContextIcon
	}
}

func isBoundarySystemNotice(category string) bool {
	switch category {
	case "compaction", "harness_switch", "model_rerouted", "session_migration":
		return true
	default:
		return false
	}
}

// systemNoticeItem renders a centered monochrome hairline divider for session
// or context boundaries (compaction, Agent switch, session migration/handoff,
// model reroute), and a compact left-aligned inline event row for non-boundary
// notices (MCP OAuth results, configuration/deprecation warnings).
func (v *View) systemNoticeItem(t *n.Theme, item domain.Item) {
	notice := item.SystemNotice
	if notice == nil {
		notice = &domain.SystemNotice{Title: item.Name, Detail: item.Text, Level: "info"}
	}
	title := strings.TrimSpace(notice.Title)
	if title == "" {
		title = strings.TrimSpace(item.Name)
	}
	if title == "" {
		title = "系统通知"
	}
	tone, icon := systemNoticeTone(notice.Level, t)
	switch notice.Category {
	case "compaction":
		icon = transcriptCompactIcon
	case "hook":
		icon = transcriptCommandIcon
	case "mcp_signin":
		icon = transcriptMCPIcon
	}
	font := n.Font{Family: t.Font, Size: transcriptCaptionSize, Weight: 400}
	root := n.Column().Key("system-notice:"+item.ID).Style(
		style.Width(style.Fill),
		style.Gap(4),
		fadeStyle(160*time.Millisecond),
	).Label(title)
	detail := strings.TrimSpace(notice.Detail)
	hasAction := notice.ActionURL != "" && safeExternalURL(notice.ActionURL)
	actionLabel := strings.TrimSpace(notice.ActionLabel)
	if actionLabel == "" {
		actionLabel = "查看详情"
	}
	actionURL := notice.ActionURL
	if !isBoundarySystemNotice(notice.Category) {
		root.Children(func() {
			n.Row().Style(style.Width(style.Fill), style.Gap(toolSummaryGap), style.Align(style.Baseline)).Children(func() {
				transcriptSymbol(icon, title, font, tone)
				n.Text(title).Style(style.MinWidth(0), style.Grow(1), style.FontSize(transcriptCaptionSize), style.FixedLineHeight(conversationui.ActivityLineHeight), style.TextColor(tone)).Selectable()
			})
			if detail != "" && detail != title {
				n.Row().Style(style.Width(style.Fill), style.Padding(0, 0, 0, transcriptGlyphSlot+toolSummaryGap)).Children(func() {
					n.Text(detail).Style(style.MinWidth(0), style.Grow(1), style.FontSize(transcriptCaptionSize), style.FixedLineHeight(conversationui.ActivityLineHeight), style.TextColor(style.Palette.TextMuted)).Selectable()
				})
			}
			if hasAction {
				n.Row().Style(style.Width(style.Fill), style.Padding(0, 0, 0, transcriptGlyphSlot+toolSummaryGap)).Children(func() {
					ghost(actionLabel, 6).Style(style.Height(24)).OnClick(func() {
						if err := mygo.Shell.OpenExternal(actionURL); err != nil {
							v.Model.Error = err.Error()
							v.bump(v.signals().bannerRev, v.signals().feedbackRev)
						}
					})
				})
			}
		})
		return
	}
	root.Children(func() {
		n.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
			n.Column().Style(style.Grow(1), style.MinWidth(16), style.Height(1), style.Background(style.Palette.Border))
			n.Row().Style(style.MinWidth(0), style.Shrink(1), style.Gap(6), style.Align(style.Baseline)).Children(func() {
				transcriptSymbol(icon, title, font, tone)
				n.Text(title).Style(style.MinWidth(0), style.Shrink(1), style.FontSize(transcriptCaptionSize), style.FixedLineHeight(conversationui.ActivityLineHeight), style.TextColor(tone), style.SingleLine(true), style.Ellipsis("…")).TooltipTruncated()
				if delta := formatTokenDelta(notice.BeforeTokens, notice.AfterTokens); delta != "" {
					n.Text("· "+delta).Style(style.NoShrink(true), style.FontFeatures("tnum"), style.FontSize(transcriptCaptionSize), style.FixedLineHeight(conversationui.ActivityLineHeight), style.TextColor(subtle(t)), style.SingleLine(true))
				}
				if notice.Trigger != "" {
					trigLabel := notice.Trigger
					switch trigLabel {
					case "auto":
						trigLabel = "自动"
					case "manual":
						trigLabel = "手动"
					}
					n.Text("("+trigLabel+")").Style(style.NoShrink(true), style.FontSize(transcriptCaptionSize), style.FixedLineHeight(conversationui.ActivityLineHeight), style.TextColor(subtle(t)), style.SingleLine(true))
				}
			})
			n.Column().Style(style.Grow(1), style.MinWidth(16), style.Height(1), style.Background(style.Palette.Border))
		})
		if detail != "" && detail != title {
			n.Row().Style(style.Width(style.Fill), style.Justify(style.Center)).Children(func() {
				n.Text(detail).Style(style.FontSize(transcriptCaptionSize), style.FixedLineHeight(conversationui.ActivityLineHeight), style.TextColor(style.Palette.TextMuted), style.MaxWidth(600)).Selectable()
			})
		}
		if hasAction {
			n.Row().Style(style.Width(style.Fill), style.Justify(style.Center)).Children(func() {
				ghost(actionLabel, 6).Style(style.Height(24)).OnClick(func() {
					if err := mygo.Shell.OpenExternal(actionURL); err != nil {
						v.Model.Error = err.Error()
						v.bump(v.signals().bannerRev, v.signals().feedbackRev)
					}
				})
			})
		}
	})
}

var (
	turnInterruptedIcon = newTranscriptIcon(conversationui.TurnInterruptedIconPath)
	turnStopWarningIcon = newTranscriptIcon(conversationui.TurnStopWarningIconPath)
)

func turnStopNotice(t *n.Theme, turn domain.Turn) {
	interrupted := turn.Status == domain.ExecutionInterrupted
	ink, icon := style.Palette.Warning, turnStopWarningIcon
	if interrupted {
		ink, icon = style.Palette.TextMuted, turnInterruptedIcon
	}
	font := n.Font{Family: t.Font, Size: 12, Weight: 400}
	row := n.Row().Style(style.Width(style.Fill), style.MinHeight(24), style.Gap(9), style.Align(style.Baseline))
	row.Children(func() {
		if interrupted {
			n.Column().Style(style.MinWidth(8), style.Grow(1), style.Height(1), style.AlignSelf(style.Center), style.Background(style.Palette.Border))
		}
		n.Row().Style(style.MinWidth(0), style.Shrink(1), style.Align(style.Baseline), style.Gap(6)).Children(func() {
			transcriptSymbol(icon, turn.StopReason, font, ink)
			if interrupted {
				n.Text(conversationui.TurnInterruptedLabel).Style(style.FontSize(font.Size), style.FontWeight(500), style.FixedLineHeight(20), style.TextColor(ink), style.SingleLine(true), style.NoShrink(true))
				n.Text("·").Style(style.FontSize(font.Size), style.FixedLineHeight(20), style.TextColor(subtle(t)), style.NoShrink(true))
			}
			n.Text(turn.StopReason).Style(style.FontSize(font.Size), style.FixedLineHeight(20), style.TextColor(ink), style.MinWidth(0), style.Shrink(1)).Selectable()
		})
		if interrupted {
			n.Column().Style(style.MinWidth(8), style.Grow(1), style.Height(1), style.AlignSelf(style.Center), style.Background(style.Palette.Border))
		}
	})
}

type retryCountdownAnchor struct {
	attempt     int
	maxAttempts int
	delayMS     int64
	reason      string
	deadline    time.Time
}

var retryDeadlineCache = map[string]retryCountdownAnchor{}

func resolveRetryDeadline(turnID string, retry *domain.TurnRetry, now time.Time) time.Time {
	anchor, ok := retryDeadlineCache[turnID]
	if !ok || anchor.deadline.IsZero() || anchor.attempt != retry.Attempt || anchor.maxAttempts != retry.MaxAttempts ||
		anchor.delayMS != retry.DelayMS || anchor.reason != retry.Reason {
		if len(retryDeadlineCache) > 64 {
			clear(retryDeadlineCache)
		}
		anchor = retryCountdownAnchor{
			attempt:     retry.Attempt,
			maxAttempts: retry.MaxAttempts,
			delayMS:     retry.DelayMS,
			reason:      retry.Reason,
			deadline:    now.Add(time.Duration(retry.DelayMS) * time.Millisecond),
		}
		retryDeadlineCache[turnID] = anchor
	}
	return anchor.deadline
}

// turnRetryBanner renders a compact live retry indicator above/inside the active
// turn footer while an automatic API retry is pending.
func (v *View) turnRetryBanner(t *n.Theme, turn domain.Turn) {
	c := n.Current()
	if turn.Retry == nil || !turn.Status.Active() {
		return
	}
	retry := turn.Retry
	prefix := "正在自动重试"
	if retry.Attempt > 0 && retry.MaxAttempts > 0 {
		prefix = fmt.Sprintf("第 %d/%d 次重试", retry.Attempt, retry.MaxAttempts)
	} else if retry.Attempt > 0 {
		prefix = fmt.Sprintf("第 %d 次重试", retry.Attempt)
	}
	font := n.Font{Family: t.Font, Size: transcriptCaptionSize, Weight: 400, Features: "tnum"}
	banner := n.Row().Key("turn-retry:"+turn.ID).Style(
		style.Width(style.Fill),
		style.Gap(8),
		style.Padding(6, 10),
		style.Background(style.Palette.Surface),
		style.BorderWidth(1),
		style.BorderColor(style.Palette.Border),
		style.Radius(requestRadius),
		style.Align(style.Baseline),
		fadeStyle(160*time.Millisecond),
	)
	var deadline time.Time
	hasCountdown := false
	if retry.RetryAt != nil && !retry.RetryAt.IsZero() {
		deadline = *retry.RetryAt
		hasCountdown = true
	} else if retry.DelayMS > 0 {
		deadline = resolveRetryDeadline(turn.ID, retry, c.Now())
		hasCountdown = true
	}
	label := prefix
	if hasCountdown {
		cd, _ := formatRetryCountdown(deadline.Sub(c.Now()))
		label += " · " + cd
	}
	banner.Label(label)
	banner.Children(func() {
		transcriptStatusDot(label, font, style.Palette.Warning, true)
		n.Row().Key("retry-status").Style(style.Align(style.Baseline), style.NoShrink(true)).Children(func() {
			textPrefix := prefix
			if hasCountdown {
				textPrefix += " · "
			}
			n.Text(textPrefix).Style(style.FontFeatures("tnum"), style.FontSize(transcriptCaptionSize), style.FixedLineHeight(18), style.TextColor(style.Palette.Text), style.SingleLine(true))
			if hasCountdown {
				liveClockText(font, 18, style.Palette.Text, false, "秒", func(now time.Time) (string, time.Duration) {
					return formatRetryCountdown(deadline.Sub(now))
				})
			}
		})
		if reason := strings.TrimSpace(retry.Reason); reason != "" {
			n.Text(reason).Style(style.FontSize(transcriptCaptionSize), style.FixedLineHeight(18), style.TextColor(style.Palette.TextMuted), style.MinWidth(0), style.Shrink(1), style.SingleLine(true), style.Ellipsis("…")).Tooltip(reason)
		}
	})
}

// turnFailureCard renders structured failure diagnostics when a turn fails with
// TurnFailure metadata (e.g. auth expired, context window exceeded, safety
// verification with external URL).
func (v *View) turnFailureCard(t *n.Theme, turn domain.Turn) {
	if turn.Failure == nil || turn.Status != domain.ExecutionFailed {
		return
	}
	f := turn.Failure
	title := failureClassLabel(f.Class)
	detail := strings.TrimSpace(f.Detail)
	if detail == "" {
		detail = strings.TrimSpace(turn.Error)
	}
	codeFont := func() string { return v.signals().appearanceSig.Get().CodeFont }
	font := n.Font{Family: t.Font, Size: 12, Weight: 500}
	card := n.Column().Key("turn-failure:"+turn.ID).Style(
		style.Width(style.Fill),
		style.Gap(6),
		style.Padding(10, 12),
		style.Background(raised(t)),
		style.BorderWidth(1),
		style.BorderColor(style.Palette.Danger.Alpha(.35)),
		style.Radius(requestRadius),
		fadeStyle(180*time.Millisecond),
	).Label(title)
	card.Children(func() {
		n.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Baseline)).Children(func() {
			transcriptStatusDot(title, font, style.Palette.Danger, false)
			n.Text(title).Style(style.FontSize(12), style.FontWeight(500), style.FixedLineHeight(18), style.TextColor(style.Palette.Danger))
			if f.Code != "" {
				n.Text(f.Code).Style(style.Font(codeFont), style.FontSize(transcriptCaptionSize), style.FixedLineHeight(18), style.Padding(0, 6), style.Background(style.Palette.Surface), style.Radius(4), style.TextColor(style.Palette.TextMuted))
			}
		})
		if detail != "" {
			n.Text(detail).Style(style.Width(style.Fill), style.FontSize(12), style.FixedLineHeight(18), style.TextColor(style.Palette.Text)).Selectable()
		}
		if f.VerificationURL != "" && safeExternalURL(f.VerificationURL) {
			verifyURL := f.VerificationURL
			n.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
				controlFeedback(n.PrimaryButton("前往验证").Key("verify-url").Style(style.Radius(requestRadius), style.Height(processingPanelActionHeight), style.FontSize(12)), requestRadius, true).OnClick(func() {
					if err := mygo.Shell.OpenExternal(verifyURL); err != nil {
						v.Model.Error = err.Error()
						v.bump(v.signals().bannerRev, v.signals().feedbackRev)
					}
				})
				n.Text(verifyURL).Style(style.Font(codeFont), style.FontSize(transcriptCaptionSize), style.FixedLineHeight(18), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1)).Selectable()
			})
		}
	})
}

// autoApprovalReviewCard renders a Guardian automatic approval review card with
// action summary, risk level, authorization scope, decision status, and
// collapsible rationale.
func (v *View) autoApprovalReviewCard(t *n.Theme, item domain.Item) {
	review := item.AutoApprovalReview
	if review == nil {
		review = &domain.AutoApprovalReview{Status: item.Status, Action: item.Name, Rationale: item.Text}
	}
	statusLabel, statusColor := "审查中", style.Palette.TextMuted
	switch strings.ToLower(review.Status) {
	case "approved", "allow", "allowed", "completed":
		statusLabel, statusColor = "自动放行", style.Palette.Success
	case "denied", "rejected", "declined", "blocked":
		statusLabel, statusColor = "已拦截", style.Palette.Danger
	case "aborted", "cancelled":
		statusLabel, statusColor = "已中止", style.Palette.Warning
	case "reviewing", "running", "in_progress":
		statusLabel, statusColor = "自动审查中", style.Palette.TextMuted
	}
	riskLabel, riskColor := "", style.Palette.TextMuted
	switch strings.ToLower(review.Risk) {
	case "high", "critical":
		riskLabel, riskColor = "高风险", style.Palette.Danger
	case "medium", "moderate":
		riskLabel, riskColor = "中风险", style.Palette.Warning
	case "low":
		riskLabel, riskColor = "低风险", style.Palette.Success
	}
	title := strings.TrimSpace(review.Action)
	if title == "" {
		title = strings.TrimSpace(item.Name)
	}
	if title == "" {
		title = "自动审批检查"
	}
	rationale := strings.TrimSpace(review.Rationale)
	if rationale == "" {
		rationale = strings.TrimSpace(item.Text)
	}
	key := "auto-approval:" + v.Model.SessionID + "/" + item.ID
	collapsedSig := n.NewSignal(v.activityCollapsed(key))
	font := n.Font{Family: t.Font, Size: 12, Weight: 500}
	card := n.Column().Key("auto-approval:"+item.ID).Style(
		style.Width(style.Fill),
		style.Gap(6),
		style.Padding(10, 12),
		style.Background(raised(t)),
		style.BorderWidth(1),
		style.BorderColor(style.Palette.Border),
		style.Radius(requestRadius),
		fadeStyle(180*time.Millisecond),
	).Label("自动审批：" + title)
	card.Children(func() {
		headerRow := n.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Baseline))
		headerRow.Children(func() {
			transcriptSymbol(transcriptShieldIcon, title, font, statusColor)
			n.Text(title).Style(style.FontSize(12), style.FontWeight(500), style.FixedLineHeight(18), style.TextColor(style.Palette.Text), style.MinWidth(0), style.Grow(1), style.SingleLine(true), style.Ellipsis("…")).TooltipTruncated()
			if riskLabel != "" {
				n.Text(riskLabel).Style(style.FontSize(transcriptCaptionSize), style.FixedLineHeight(18), style.Padding(0, 6), style.Background(style.Palette.Surface), style.Radius(4), style.TextColor(riskColor), style.NoShrink(true))
			}
			n.Text(statusLabel).Style(style.FontSize(transcriptCaptionSize), style.FixedLineHeight(18), style.TextColor(statusColor), style.NoShrink(true))
		})
		if auth := strings.TrimSpace(review.Authorization); auth != "" {
			n.Text("授权范围："+auth).Style(style.FontSize(transcriptCaptionSize), style.FixedLineHeight(18), style.TextColor(style.Palette.TextMuted)).Selectable()
		}
		if rationale != "" {
			toggleLabel := func() string {
				if collapsedSig.Get() {
					return "展开审查依据"
				}
				return "收起审查依据"
			}
			btn := n.ButtonBase().Key("toggle-rationale").Style(
				style.AlignSelf(style.Start),
				style.MinHeight(20),
				textHoverStyle(style.Palette.TextMuted),
			).Label("展开审查依据")
			btn.Children(func() {
				n.Row().Style(style.Gap(4), style.Align(style.Baseline)).Children(func() {
					n.Text(toggleLabel).Style(style.FontSize(transcriptCaptionSize), style.FixedLineHeight(18))
					inlineSymbolRotated(
						transcriptChevron,
						"展开审查依据",
						n.Font{Family: t.Font, Size: transcriptCaptionSize},
						13,
						style.Palette.TextMuted,
						motionAnimation(180*time.Millisecond),
						func() float32 {
							if collapsedSig.Get() {
								return -90
							}
							return 0
						},
					)
				})
			})
			btn.OnClick(func() {
				next := !collapsedSig.Peek()
				collapsedSig.Set(next)
				v.Model.SetCollapsed(key, next)
			})
			body := n.Column().Key("rationale-body").Style(style.Width(style.Fill), style.Overflow(style.Clip))
			v.transcriptContentHeight(body, func() bool { return !collapsedSig.Get() }, !collapsedSig.Peek(), 180*time.Millisecond, func() {
				n.Text(rationale).Style(style.Width(style.Fill), style.FontSize(12), style.FixedLineHeight(18), style.TextColor(style.Palette.TextMuted), style.Padding(4, 0, 0, 0)).Selectable()
			})
		}
	})
}

// proposedPlanCard renders an inline Proposed Plan Card from Item.PlanProposal
// with numbered steps, affected files, optional narrative, and direct Approve /
// Approve & Clear Context / Revise actions.
func (v *View) proposedPlanCard(t *n.Theme, item domain.Item) {
	plan := item.PlanProposal
	if plan == nil {
		return
	}
	title := strings.TrimSpace(plan.Title)
	if title == "" {
		title = strings.TrimSpace(item.Name)
	}
	if title == "" {
		title = "实施计划建议"
	}
	statusText, statusColor := "待确认", style.Palette.TextMuted
	switch plan.Status {
	case "approved":
		statusText, statusColor = "已批准", style.Palette.Success
	case "revised":
		statusText, statusColor = "已调整", style.Palette.TextMuted
	case "rejected", "declined":
		statusText, statusColor = "已取消", style.Palette.Warning
	}
	codeFont := func() string { return v.signals().appearanceSig.Get().CodeFont }
	font := n.Font{Family: t.Font, Size: 13, Weight: 500}
	card := n.Column().Key("plan-proposal:"+item.ID).Style(
		style.Width(style.Fill),
		style.Gap(8),
		style.Padding(12, 14),
		style.Background(raised(t)),
		style.BorderWidth(1),
		style.BorderColor(style.Palette.Border),
		style.Radius(requestRadius),
		fadeStyle(180*time.Millisecond),
	).Label(title)
	card.Children(func() {
		n.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Baseline)).Children(func() {
			transcriptSymbol(transcriptTasksIcon, title, font, style.Palette.Text)
			n.Text(title).Style(style.FontSize(13), style.FontWeight(500), style.FixedLineHeight(20), style.TextColor(style.Palette.Text), style.MinWidth(0), style.Grow(1))
			n.Text(statusText).Style(style.FontSize(transcriptCaptionSize), style.FixedLineHeight(18), style.Padding(0, 6), style.Background(style.Palette.Surface), style.Radius(4), style.TextColor(statusColor), style.NoShrink(true))
		})
		if len(plan.Steps) > 0 {
			n.Column().Style(style.Width(style.Fill), style.Gap(4)).Children(func() {
				for i, step := range plan.Steps {
					step = strings.TrimSpace(step)
					if step == "" {
						continue
					}
					n.Row().Key(fmt.Sprintf("step:%d", i)).Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Baseline)).Children(func() {
						n.Textf("%d.", i+1).Style(style.FontFeatures("tnum"), style.FontSize(12), style.FixedLineHeight(20), style.TextColor(style.Palette.TextMuted), style.NoShrink(true))
						n.Text(step).Style(style.FontSize(12), style.FixedLineHeight(20), style.TextColor(style.Palette.Text), style.MinWidth(0), style.Grow(1)).Selectable()
					})
				}
			})
		}
		if len(plan.Files) > 0 {
			n.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Gap(6)).Children(func() {
				for _, file := range plan.Files {
					if strings.TrimSpace(file) == "" {
						continue
					}
					n.Text(file).Style(style.Font(codeFont), style.FontSize(transcriptCaptionSize), style.FixedLineHeight(18), style.Padding(1, 6), style.Background(style.Palette.Surface), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Radius(4), style.TextColor(style.Palette.TextMuted)).Selectable()
				}
			})
		}
		if narrative := strings.TrimSpace(item.Text); narrative != "" {
			planMD := cloneMarkdownOptions(&v.activityMarkdown)
			planMD.Theme = v.md.Theme
			v.bindMarkdownLinks(&planMD)
			planMD.ShareSelection = true
			planMD.WrapCode = true
			planMD.Reveal = &markdown.Reveal{Unit: markdown.AtOnce, Fade: -1}
			markdown.View(narrative, &planMD).Key("plan-narrative").Style(style.Width(style.Fill), style.FontSize(12))
		}
		if plan.Status == "" || plan.Status == "pending" {
			canAct := v.Model.Connected && v.Controller != nil && !v.Model.Active()
			n.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Gap(messageFooterGap), style.Align(style.Center), style.Margin(2, 0, 0, 0)).Children(func() {
				controlFeedback(n.PrimaryButton("批准并开始执行").Key("approve-plan").Style(style.Radius(requestRadius), style.Height(processingPanelActionHeight), style.FontSize(12)).Disabled(!canAct), requestRadius, true).OnClick(func() {
					v.sendPlanReply("批准该计划，请按计划开始执行。")
				})
				ghost("批准并清空上下文", requestRadius).Style(style.Height(processingPanelActionHeight)).Disabled(!canAct).OnClick(func() {
					v.sendPlanReply("批准该计划，请先压缩或清空上下文后按计划开始执行。")
				})
				ghost("提出修改意见", requestRadius).Style(style.Height(processingPanelActionHeight)).OnClick(func() {
					key := v.Model.DraftKey()
					v.Model.Drafts[key] = "关于上述计划，请调整以下几点：\n"
					v.focusComposer = true
					v.bump(v.signals().composerRev)
				})
			})
		}
	})
}

func (v *View) sendPlanReply(text string) {
	key := v.Model.DraftKey()
	v.Model.Drafts[key] = text
	v.sendMessage(false)
}

// mcpAppSurfaceCard renders an interactive MCP App resource surface attached to
// an MCP tool call or standalone item.
func (v *View) mcpAppSurfaceCard(t *n.Theme, item domain.Item) {
	c := n.Current()
	appSurface := item.McpApp
	if appSurface == nil {
		return
	}
	header := strings.TrimSpace(appSurface.Server)
	if appSurface.Tool != "" {
		if header != "" {
			header += " · " + appSurface.Tool
		} else {
			header = appSurface.Tool
		}
	}
	if header == "" {
		header = "MCP 应用界面"
	}
	codeFont := func() string { return v.signals().appearanceSig.Get().CodeFont }
	font := n.Font{Family: t.Font, Size: 12, Weight: 500}
	card := n.Column().Key("mcp-app:"+item.ID).Style(
		style.Width(style.Fill),
		style.Gap(6),
		style.Padding(10, 12),
		style.Background(style.Palette.Surface),
		style.BorderWidth(1),
		style.BorderColor(style.Palette.Border),
		style.Radius(requestRadius),
		fadeStyle(180*time.Millisecond),
	).Label("MCP App: " + header)
	card.Children(func() {
		n.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Baseline)).Children(func() {
			transcriptSymbol(transcriptMCPIcon, header, font, style.Palette.TextMuted)
			n.Text(header).Style(style.FontSize(12), style.FontWeight(500), style.FixedLineHeight(18), style.TextColor(style.Palette.Text), style.MinWidth(0), style.Grow(1), style.SingleLine(true), style.Ellipsis("…"))
			n.Text("MCP App").Style(style.FontSize(transcriptCaptionSize), style.FixedLineHeight(18), style.Padding(0, 6), style.Background(raised(t)), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Radius(4), style.TextColor(style.Palette.TextMuted), style.NoShrink(true))
		})
		if summary := strings.TrimSpace(appSurface.Summary); summary != "" {
			n.Text(summary).Style(style.Width(style.Fill), style.FontSize(12), style.FixedLineHeight(18), style.TextColor(style.Palette.Text)).Selectable()
		}
		if uri := strings.TrimSpace(appSurface.ResourceURI); uri != "" {
			n.Text(uri).Style(style.Width(style.Fill), style.Font(codeFont), style.FontSize(transcriptCaptionSize), style.FixedLineHeight(18), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.Ellipsis("…")).Selectable().Tooltip(uri)
			n.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
				if safeExternalURL(uri) {
					controlFeedback(n.PrimaryButton("打开应用").Key("open-mcp-uri").Style(style.Radius(requestRadius), style.Height(processingPanelActionHeight), style.FontSize(12)), requestRadius, true).OnClick(func() {
						if err := mygo.Shell.OpenExternal(uri); err != nil {
							v.Model.Error = err.Error()
							v.bump(v.signals().bannerRev, v.signals().feedbackRev)
						}
					})
				}
				ghost("复制资源 URI", requestRadius).Style(style.Height(processingPanelActionHeight)).OnClick(func() {
					c.WriteClipboard(uri)
				})
			})
		}
	})
}

// richContentPart renders all ContentPart kinds (image, file, audio, resource,
// error, protected, code, markdown, text) uniformly for both tool outputs and
// assistant replies.
func (v *View) richContentPart(t *n.Theme, part domain.ContentPart, item domain.Item, index int, reasoning, liveReasoning, freshReasoning bool) float32 {
	c := n.Current()
	var heightDelta float32
	switch part.Kind {
	case "image":
		if part.Attachment != nil {
			return v.outputImage(t, *part.Attachment)
		}
		label := strings.TrimSpace(part.Label)
		if label == "" {
			label = strings.TrimSpace(part.Text)
		}
		if label == "" {
			label = "图片资源"
		}
		link := ""
		if safeExternalURL(part.Text) {
			link = strings.TrimSpace(part.Text)
		}
		v.inlineResourceChip(t, transcriptImageIcon, label, link, "")
		return 0
	case "file":
		if part.Attachment != nil {
			v.outputFile(t, *part.Attachment)
			return 0
		}
		label := strings.TrimSpace(part.Label)
		if label == "" {
			label = strings.TrimSpace(part.Text)
		}
		if label == "" {
			label = "文件"
		}
		link := ""
		if safeExternalURL(part.Text) {
			link = strings.TrimSpace(part.Text)
		}
		v.inlineResourceChip(t, transcriptFileReadIcon, label, link, "")
		return 0
	case "audio":
		if part.Attachment != nil {
			v.outputFile(t, *part.Attachment)
			return 0
		}
		label := strings.TrimSpace(part.Label)
		if label == "" {
			label = "音频片段"
		}
		link := ""
		if safeExternalURL(part.Text) {
			link = strings.TrimSpace(part.Text)
		}
		meta := ""
		if link == "" && strings.TrimSpace(part.Text) != "" && strings.TrimSpace(part.Text) != label {
			meta = strings.TrimSpace(part.Text)
		}
		v.inlineResourceChip(t, transcriptContextIcon, label, link, meta)
		return 0
	case "resource":
		label := strings.TrimSpace(part.Label)
		if label == "" {
			label = strings.TrimSpace(part.Text)
		}
		if label == "" {
			label = "外部资源"
		}
		link := ""
		if safeExternalURL(part.Text) {
			link = strings.TrimSpace(part.Text)
		} else if safeExternalURL(part.Label) {
			link = strings.TrimSpace(part.Label)
		}
		v.inlineResourceChip(t, transcriptWebIcon, label, link, "")
		if part.Text != "" && strings.TrimSpace(part.Text) != label && strings.TrimSpace(part.Text) != link {
			resultText(part.Text, style.Palette.TextMuted).Style(style.Width(style.Fill), style.FontSize(12), style.FixedLineHeight(20), style.TextColor(style.Palette.TextMuted)).Selectable()
		}
		return 0
	case "error":
		box := n.Column().Key("error-part").Style(style.Width(style.Fill), style.Gap(4), style.Padding(8, 10), style.Background(style.Palette.Danger.Alpha(.06)), style.BorderWidth(1), style.BorderColor(style.Palette.Danger.Alpha(.3)), style.Radius(6))
		box.Children(func() {
			if part.Label != "" {
				n.Text(part.Label).Style(style.FontSize(transcriptCaptionSize), style.FontWeight(500), style.FixedLineHeight(18), style.TextColor(style.Palette.Danger))
			}
			text := part.Text
			if text == "" {
				text = "发生错误"
			}
			n.Text(text).Style(style.Width(style.Fill), style.FontSize(12), style.FixedLineHeight(18), style.TextColor(style.Palette.Danger)).Selectable()
		})
		return 0
	case "protected":
		label := strings.TrimSpace(part.Label)
		if label == "" {
			label = strings.TrimSpace(part.Text)
		}
		if label == "" {
			label = "受保护内容（已加密或脱敏）"
		}
		font := n.Font{Family: t.Font, Size: transcriptCaptionSize, Weight: 400}
		n.Row().Key("protected-part").Style(style.Width(style.Fill), style.Gap(6), style.Padding(6, 10), style.Background(style.Palette.Surface), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Radius(6), style.Align(style.Baseline)).Children(func() {
			transcriptSymbol(transcriptShieldIcon, label, font, style.Palette.TextMuted)
			n.Text(label).Style(style.FontSize(transcriptCaptionSize), style.FixedLineHeight(18), style.TextColor(style.Palette.TextMuted))
		})
		return 0
	}

	if part.Label != "" {
		n.Text(part.Label).Key("label").Style(
			style.FontSize(transcriptCaptionSize),
			style.FixedLineHeight(18),
			style.TextColor(style.Palette.TextMuted),
			liftFadeStyle(160*time.Millisecond, 120*time.Millisecond, 4, 0),
		)
	}
	codeFont := func() string { return v.signals().appearanceSig.Get().CodeFont }
	switch part.Kind {
	case "code":
		n.ScrollView().Style(style.Width(style.Fill), style.MaxHeight(180)).Children(func() {
			resultText(part.Text, style.Palette.Text).Style(style.Width(style.Fill), style.Font(codeFont), style.FontSize(transcriptCaptionSize), style.FixedLineHeight(18), style.Padding(8, 10), style.Radius(6), style.Background(codeSurface(t))).Selectable()
		})
	case "markdown":
		partMD := cloneMarkdownOptions(&v.activityMarkdown)
		partMD.Theme = v.md.Theme
		v.bindMarkdownLinks(&partMD)
		partMD.ShareSelection = true
		partMD.WrapCode = true
		reduceMotion := n.Untrack(c.Preferences).ReduceMotion
		if reduceMotion {
			partMD.Reveal = &markdown.Reveal{Unit: markdown.AtOnce}
		} else {
			partMD.Reveal = &markdown.Reveal{Unit: markdown.ByCharacter, Fade: 180 * time.Millisecond, Smooth: true}
		}
		root := n.Column().Key("markdown").Style(style.Width(style.Fill))
		root.Children(func() {
			heightDelta += v.markdownHeightDelta(func() {
				markdown.View(part.Text, &partMD).Style(style.Width(style.Fill), style.FontSize(12))
			})
		})
	default:
		if reasoning {
			heightDelta += v.reasoningMarkdown(fmt.Sprintf("%s:part:%d", item.ID, index), domain.Item{}, part.Text, 12, 20, liveReasoning, freshReasoning)
		} else if part.Text != "" {
			resultText(part.Text, style.Palette.TextMuted).Style(style.Width(style.Fill), style.FontSize(12), style.FixedLineHeight(20), style.TextColor(style.Palette.TextMuted)).Selectable()
		}
	}
	return heightDelta
}

func (v *View) inlineResourceChip(t *n.Theme, icon *n.SVG, label, link, meta string) {
	font := n.Font{Family: t.Font, Size: transcriptCaptionSize, Weight: 400}
	clickable := safeExternalURL(link)
	var container n.Element
	if clickable {
		container = controlFeedback(n.ButtonBase().Key("resource-chip").Style(style.AlignSelf(style.Start), style.Padding(4, 8), style.Background(style.Palette.Surface), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Radius(6)).Label(label).Tooltip(link), 6)
	} else {
		container = n.Row().Key("resource-chip").Style(style.AlignSelf(style.Start), style.Padding(4, 8), style.Background(style.Palette.Surface), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Radius(6))
	}
	container.Children(func() {
		n.Row().Style(style.Gap(6), style.Align(style.Baseline)).Children(func() {
			transcriptSymbol(icon, label, font, style.Palette.TextMuted)
			n.Text(label).Style(style.FontSize(transcriptCaptionSize), style.FixedLineHeight(18), style.TextColor(style.Palette.Text), style.SingleLine(true), style.Ellipsis("…"), style.MaxWidth(420))
			if meta != "" {
				n.Text(meta).Style(style.FontSize(transcriptCaptionSize), style.FixedLineHeight(18), style.TextColor(subtle(t)), style.SingleLine(true))
			}
		})
	})
	if clickable {
		container.OnClick(func() {
			if err := mygo.Shell.OpenExternal(link); err != nil {
				v.Model.Error = err.Error()
				v.bump(v.signals().bannerRev, v.signals().feedbackRev)
			}
		})
	}
}
