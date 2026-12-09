package ui

import (
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/egoist/mygo"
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

func systemNoticeTone(level string, t *n.Theme) (n.Color, *n.SVG) {
	switch level {
	case "error":
		return t.Danger, transcriptWarningIcon
	case "warning":
		return t.Warning, transcriptWarningIcon
	case "success":
		return t.Success, transcriptCheckIcon
	default:
		return t.TextMuted, transcriptContextIcon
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
func (v *View) systemNoticeItem(c *n.Context, t *n.Theme, item domain.Item) {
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
	root := n.Column(c.Key("system-notice:" + item.ID)).FillWidth().Gap(4).PaddingY(2).
		Transition(fadeMotion(c, 160*time.Millisecond)).Label(title)
	detail := strings.TrimSpace(notice.Detail)
	hasAction := notice.ActionURL != "" && safeExternalURL(notice.ActionURL)
	actionLabel := strings.TrimSpace(notice.ActionLabel)
	if actionLabel == "" {
		actionLabel = "查看详情"
	}
	if !isBoundarySystemNotice(notice.Category) {
		root.Children(func() {
			n.Row(c).FillWidth().Gap(6).AlignItems(n.Start).Children(func() {
				transcriptSymbol(c, icon, title, font, tone)
				n.Text(c, title).MinWidth(0).Grow(1).FontSize(transcriptCaptionSize).FixedLineHeight(18).TextColor(tone).Selectable()
			})
			if detail != "" && detail != title {
				n.Row(c).FillWidth().Padding(0, 0, 0, 22).Children(func() {
					n.Text(c, detail).MinWidth(0).Grow(1).FontSize(transcriptCaptionSize).FixedLineHeight(18).TextColor(t.TextMuted).Selectable()
				})
			}
			if hasAction {
				n.Row(c).FillWidth().Padding(0, 0, 0, 22).Children(func() {
					if ghost(c.Key("notice-action"), actionLabel, 6).Height(24).Clicked() {
						if err := mygo.Shell.OpenExternal(notice.ActionURL); err != nil {
							v.Model.Error = err.Error()
						}
					}
				})
			}
		})
		return
	}
	root.Children(func() {
		n.Row(c).FillWidth().Gap(8).AlignItems(n.Center).Children(func() {
			n.Column(c).Grow(1).MinWidth(16).Height(1).Background(t.Border)
			n.Row(c).MinWidth(0).Shrink(1).Gap(6).AlignItems(n.Baseline).Children(func() {
				transcriptSymbol(c, icon, title, font, tone)
				n.Text(c, title).MinWidth(0).Shrink(1).FontSize(transcriptCaptionSize).FixedLineHeight(18).TextColor(tone).SingleLine().Ellipsis("…").TooltipWhenTruncated(title)
				if delta := formatTokenDelta(notice.BeforeTokens, notice.AfterTokens); delta != "" {
					n.Text(c, "· "+delta).Shrink(0).FontFeatures("tnum").FontSize(transcriptCaptionSize).FixedLineHeight(18).TextColor(subtle(t)).SingleLine()
				}
				if notice.Trigger != "" {
					trigLabel := notice.Trigger
					switch trigLabel {
					case "auto":
						trigLabel = "自动"
					case "manual":
						trigLabel = "手动"
					}
					n.Text(c, "("+trigLabel+")").Shrink(0).FontSize(transcriptCaptionSize).FixedLineHeight(18).TextColor(subtle(t)).SingleLine()
				}
			})
			n.Column(c).Grow(1).MinWidth(16).Height(1).Background(t.Border)
		})
		if detail != "" && detail != title {
			n.Row(c).FillWidth().Justify(n.Center).Children(func() {
				n.Text(c, detail).FontSize(transcriptCaptionSize).FixedLineHeight(18).TextColor(t.TextMuted).Selectable().MaxWidth(600)
			})
		}
		if hasAction {
			n.Row(c).FillWidth().Justify(n.Center).Children(func() {
				if ghost(c.Key("notice-action"), actionLabel, 6).Height(24).Clicked() {
					if err := mygo.Shell.OpenExternal(notice.ActionURL); err != nil {
						v.Model.Error = err.Error()
					}
				}
			})
		}
	})
}

var (
	turnInterruptedIcon = newTranscriptIcon(conversationui.TurnInterruptedIconPath)
	turnStopWarningIcon = newTranscriptIcon(conversationui.TurnStopWarningIconPath)
)

func turnStopNotice(c *n.Context, t *n.Theme, turn domain.Turn) {
	interrupted := turn.Status == domain.ExecutionInterrupted
	ink, icon := t.Warning, turnStopWarningIcon
	if interrupted {
		ink, icon = t.TextMuted, turnInterruptedIcon
	}
	font := n.Font{Family: t.Font, Size: 12, Weight: 400}
	row := n.Row(c).FillWidth().MinHeight(24).Gap(9).AlignItems(n.Baseline)
	row.Children(func() {
		if interrupted {
			n.Column(c).MinWidth(8).Grow(1).Height(1).AlignSelf(n.Center).Background(t.Border)
		}
		n.Row(c).MinWidth(0).Shrink(1).AlignItems(n.Baseline).Gap(6).Children(func() {
			transcriptSymbol(c, icon, turn.StopReason, font, ink)
			if interrupted {
				n.Text(c, conversationui.TurnInterruptedLabel).FontSize(font.Size).FontWeight(500).FixedLineHeight(20).TextColor(ink).SingleLine().Shrink(0)
				n.Text(c, "·").FontSize(font.Size).FixedLineHeight(20).TextColor(subtle(t)).Shrink(0)
			}
			n.Text(c, turn.StopReason).FontSize(font.Size).FixedLineHeight(20).TextColor(ink).MinWidth(0).Shrink(1).Selectable()
		})
		if interrupted {
			n.Column(c).MinWidth(8).Grow(1).Height(1).AlignSelf(n.Center).Background(t.Border)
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

// turnRetryBanner renders a compact live retry indicator above/inside the active
// turn footer while an automatic API retry is pending.
func (v *View) turnRetryBanner(c *n.Context, t *n.Theme, turn domain.Turn) {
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
	banner := n.Row(c.Key("turn-retry:"+turn.ID)).FillWidth().Gap(8).Padding(6, 10).
		Background(t.Surface).Border(1, t.Border).Radius(requestRadius).AlignItems(n.Baseline).
		Transition(fadeMotion(c, 160*time.Millisecond))
	var deadline time.Time
	hasCountdown := false
	if retry.RetryAt != nil && !retry.RetryAt.IsZero() {
		deadline = *retry.RetryAt
		hasCountdown = true
	} else if retry.DelayMS > 0 {
		anchor := n.Local(banner, "retry-deadline", func() retryCountdownAnchor { return retryCountdownAnchor{} })
		if anchor.deadline.IsZero() || anchor.attempt != retry.Attempt || anchor.maxAttempts != retry.MaxAttempts ||
			anchor.delayMS != retry.DelayMS || anchor.reason != retry.Reason {
			*anchor = retryCountdownAnchor{
				attempt:     retry.Attempt,
				maxAttempts: retry.MaxAttempts,
				delayMS:     retry.DelayMS,
				reason:      retry.Reason,
				deadline:    c.Now().Add(time.Duration(retry.DelayMS) * time.Millisecond),
			}
		}
		deadline = anchor.deadline
		hasCountdown = true
	}
	label := prefix
	if hasCountdown {
		cd, _ := formatRetryCountdown(deadline.Sub(c.Now()))
		label += " · " + cd
	}
	banner.Label(label)
	banner.Children(func() {
		transcriptStatusDot(c, label, font, t.Warning, true)
		n.Row(c.Key("retry-status")).AlignItems(n.Baseline).Shrink(0).Children(func() {
			textPrefix := prefix
			if hasCountdown {
				textPrefix += " · "
			}
			n.Text(c, textPrefix).FontFeatures("tnum").FontSize(transcriptCaptionSize).FixedLineHeight(18).TextColor(t.Text).SingleLine()
			if hasCountdown {
				liveClockText(c.Key("retry-countdown"), font, 18, t.Text, false, "秒", func(now time.Time) (string, time.Duration) {
					return formatRetryCountdown(deadline.Sub(now))
				})
			}
		})
		if reason := strings.TrimSpace(retry.Reason); reason != "" {
			n.Text(c, reason).FontSize(transcriptCaptionSize).FixedLineHeight(18).TextColor(t.TextMuted).MinWidth(0).Shrink(1).SingleLine().Ellipsis("…").Tooltip(reason)
		}
	})
}

// turnFailureCard renders structured failure diagnostics when a turn fails with
// TurnFailure metadata (e.g. auth expired, context window exceeded, safety
// verification with external URL).
func (v *View) turnFailureCard(c *n.Context, t *n.Theme, turn domain.Turn) {
	if turn.Failure == nil || turn.Status != domain.ExecutionFailed {
		return
	}
	f := turn.Failure
	title := failureClassLabel(f.Class)
	detail := strings.TrimSpace(f.Detail)
	if detail == "" {
		detail = strings.TrimSpace(turn.Error)
	}
	font := n.Font{Family: t.Font, Size: 12, Weight: 500}
	card := n.Column(c.Key("turn-failure:"+turn.ID)).FillWidth().Gap(6).Padding(10, 12).
		Background(raised(t)).Border(1, t.Danger.Alpha(.35)).Radius(requestRadius).
		Transition(fadeMotion(c, 180*time.Millisecond)).Label(title)
	card.Children(func() {
		n.Row(c).FillWidth().Gap(6).AlignItems(n.Baseline).Children(func() {
			transcriptStatusDot(c, title, font, t.Danger, false)
			n.Text(c, title).FontSize(12).FontWeight(500).FixedLineHeight(18).TextColor(t.Danger)
			if f.Code != "" {
				n.Text(c, f.Code).Font(v.Model.Preferences.CodeFont).FontSize(transcriptCaptionSize).FixedLineHeight(18).
					Padding(0, 6).Background(t.Surface).Radius(4).TextColor(t.TextMuted)
			}
		})
		if detail != "" {
			n.Text(c, detail).FillWidth().FontSize(12).FixedLineHeight(18).TextColor(t.Text).Selectable()
		}
		if f.VerificationURL != "" && safeExternalURL(f.VerificationURL) {
			n.Row(c).FillWidth().Gap(8).AlignItems(n.Center).Children(func() {
				if controlFeedback(c, n.PrimaryButton(c.Key("verify-url"), "前往验证").Radius(requestRadius).Height(processingPanelActionHeight).FontSize(12), requestRadius, true).Clicked() {
					if err := mygo.Shell.OpenExternal(f.VerificationURL); err != nil {
						v.Model.Error = err.Error()
					}
				}
				n.Text(c, f.VerificationURL).Font(v.Model.Preferences.CodeFont).FontSize(transcriptCaptionSize).FixedLineHeight(18).TextColor(t.TextMuted).SingleLine().Ellipsis("…").MinWidth(0).Shrink(1).Selectable()
			})
		}
	})
}

// autoApprovalReviewCard renders a Guardian automatic approval review card with
// action summary, risk level, authorization scope, decision status, and
// collapsible rationale.
func (v *View) autoApprovalReviewCard(c *n.Context, t *n.Theme, item domain.Item) {
	review := item.AutoApprovalReview
	if review == nil {
		review = &domain.AutoApprovalReview{Status: item.Status, Action: item.Name, Rationale: item.Text}
	}
	statusLabel, statusColor := "审查中", t.TextMuted
	switch strings.ToLower(review.Status) {
	case "approved", "allow", "allowed", "completed":
		statusLabel, statusColor = "自动放行", t.Success
	case "denied", "rejected", "declined", "blocked":
		statusLabel, statusColor = "已拦截", t.Danger
	case "aborted", "cancelled":
		statusLabel, statusColor = "已中止", t.Warning
	case "reviewing", "running", "in_progress":
		statusLabel, statusColor = "自动审查中", t.TextMuted
	}
	riskLabel, riskColor := "", t.TextMuted
	switch strings.ToLower(review.Risk) {
	case "high", "critical":
		riskLabel, riskColor = "高风险", t.Danger
	case "medium", "moderate":
		riskLabel, riskColor = "中风险", t.Warning
	case "low":
		riskLabel, riskColor = "低风险", t.Success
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
	collapsed := v.activityCollapsed(key)
	font := n.Font{Family: t.Font, Size: 12, Weight: 500}
	card := n.Column(c.Key("auto-approval:"+item.ID)).FillWidth().Gap(6).Padding(10, 12).
		Background(raised(t)).Border(1, t.Border).Radius(requestRadius).
		Transition(fadeMotion(c, 180*time.Millisecond)).Label("自动审批：" + title)
	card.Children(func() {
		headerRow := n.Row(c).FillWidth().Gap(8).AlignItems(n.Baseline)
		headerRow.Children(func() {
			transcriptSymbol(c, transcriptShieldIcon, title, font, statusColor)
			n.Text(c, title).FontSize(12).FontWeight(500).FixedLineHeight(18).TextColor(t.Text).MinWidth(0).Grow(1).SingleLine().Ellipsis("…").TooltipWhenTruncated(title)
			if riskLabel != "" {
				n.Text(c, riskLabel).FontSize(transcriptCaptionSize).FixedLineHeight(18).Padding(0, 6).Background(t.Surface).Radius(4).TextColor(riskColor).Shrink(0)
			}
			n.Text(c, statusLabel).FontSize(transcriptCaptionSize).FixedLineHeight(18).TextColor(statusColor).Shrink(0)
		})
		if auth := strings.TrimSpace(review.Authorization); auth != "" {
			n.Text(c, "授权范围："+auth).FontSize(transcriptCaptionSize).FixedLineHeight(18).TextColor(t.TextMuted).Selectable()
		}
		if rationale != "" {
			toggleLabel := "展开审查依据"
			if !collapsed {
				toggleLabel = "收起审查依据"
			}
			btn := n.ButtonBase(c.Key("toggle-rationale")).AlignSelf(n.Start).MinHeight(20).Label(toggleLabel)
			btnColor := textHoverColor(c, btn, t.TextMuted)
			btn.Children(func() {
				n.Row(c).Gap(4).AlignItems(n.Baseline).Children(func() {
					n.Text(c, toggleLabel).FontSize(transcriptCaptionSize).FixedLineHeight(18).TextColor(btnColor)
					angle := float32(0)
					if collapsed {
						angle = -90
					}
					inlineSymbol(c.Key("chevron"), transcriptChevron, toggleLabel, n.Font{Family: t.Font, Size: transcriptCaptionSize}, 13, btnColor, angle)
				})
			})
			if btn.Clicked() {
				collapsed = !collapsed
				v.Model.Collapsed[key] = collapsed
			}
			body := n.Column(c.Key("rationale-body")).FillWidth().Clip()
			v.transcriptContentHeight(c, body, !collapsed, !collapsed, 180*time.Millisecond, func() float32 {
				n.Text(c, rationale).FillWidth().FontSize(12).FixedLineHeight(18).TextColor(t.TextMuted).Padding(4, 0, 0, 0).Selectable()
				return 0
			})
		}
	})
}

// proposedPlanCard renders an inline Proposed Plan Card from Item.PlanProposal
// with numbered steps, affected files, optional narrative, and direct Approve /
// Approve & Clear Context / Revise actions.
func (v *View) proposedPlanCard(c *n.Context, t *n.Theme, item domain.Item) {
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
	statusText, statusColor := "待确认", t.TextMuted
	switch plan.Status {
	case "approved":
		statusText, statusColor = "已批准", t.Success
	case "revised":
		statusText, statusColor = "已调整", t.TextMuted
	case "rejected", "declined":
		statusText, statusColor = "已取消", t.Warning
	}
	font := n.Font{Family: t.Font, Size: 13, Weight: 500}
	card := n.Column(c.Key("plan-proposal:"+item.ID)).FillWidth().Gap(8).Padding(12, 14).
		Background(raised(t)).Border(1, t.Border).Radius(requestRadius).
		Transition(fadeMotion(c, 180*time.Millisecond)).Label(title)
	v.observeQuoteSelection(card, item, "plan")
	card.Children(func() {
		n.Row(c).FillWidth().Gap(8).AlignItems(n.Baseline).Children(func() {
			transcriptSymbol(c, transcriptTasksIcon, title, font, t.Text)
			n.Text(c, title).FontSize(13).FontWeight(500).FixedLineHeight(20).TextColor(t.Text).MinWidth(0).Grow(1)
			n.Text(c, statusText).FontSize(transcriptCaptionSize).FixedLineHeight(18).Padding(0, 6).Background(t.Surface).Radius(4).TextColor(statusColor).Shrink(0)
		})
		if len(plan.Steps) > 0 {
			n.Column(c).FillWidth().Gap(4).Children(func() {
				for i, step := range plan.Steps {
					step = strings.TrimSpace(step)
					if step == "" {
						continue
					}
					n.Row(c.Key(fmt.Sprintf("step:%d", i))).FillWidth().Gap(6).AlignItems(n.Baseline).Children(func() {
						n.Text(c, fmt.Sprintf("%d.", i+1)).FontFeatures("tnum").FontSize(12).FixedLineHeight(20).TextColor(t.TextMuted).Shrink(0)
						n.Text(c, step).FontSize(12).FixedLineHeight(20).TextColor(t.Text).MinWidth(0).Grow(1).Selectable()
					})
				}
			})
		}
		if len(plan.Files) > 0 {
			n.Row(c).FillWidth().Wrap().Gap(6).Children(func() {
				for _, file := range plan.Files {
					if strings.TrimSpace(file) == "" {
						continue
					}
					n.Text(c, file).Font(v.Model.Preferences.CodeFont).FontSize(transcriptCaptionSize).FixedLineHeight(18).
						Padding(1, 6).Background(t.Surface).Border(1, t.Border).Radius(4).TextColor(t.TextMuted).Selectable()
				}
			})
		}
		if narrative := strings.TrimSpace(item.Text); narrative != "" {
			v.activityMarkdown.Theme = v.md.Theme
			v.bindMarkdownLinks(c, &v.activityMarkdown)
			v.activityMarkdown.ShareSelection = true
			v.activityMarkdown.WrapCode = true
			v.activityMarkdown.Reveal = &markdown.Reveal{Unit: markdown.AtOnce, Fade: -1}
			markdown.View(c.Key("plan-narrative"), narrative, &v.activityMarkdown).FillWidth().FontSize(12)
		}
		if plan.Status == "" || plan.Status == "pending" {
			canAct := v.Model.Connected && v.Controller != nil && !v.Model.Active()
			n.Row(c).FillWidth().Wrap().Gap(messageFooterGap).Margin(2, 0, 0).AlignItems(n.Center).Children(func() {
				if controlFeedback(c, n.PrimaryButton(c.Key("approve-plan"), "批准并开始执行").Radius(requestRadius).Height(processingPanelActionHeight).FontSize(12).Disabled(!canAct), requestRadius, true).Clicked() {
					v.sendPlanReply("批准该计划，请按计划开始执行。")
				}
				if ghost(c.Key("approve-plan-clear"), "批准并清空上下文", requestRadius).Height(processingPanelActionHeight).Disabled(!canAct).Clicked() {
					v.sendPlanReply("批准该计划，请先压缩或清空上下文后按计划开始执行。")
				}
				if ghost(c.Key("revise-plan"), "提出修改意见", requestRadius).Height(processingPanelActionHeight).Clicked() {
					key := v.Model.DraftKey()
					v.Model.Drafts[key] = "关于上述计划，请调整以下几点：\n"
					v.focusComposer = true
				}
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
func (v *View) mcpAppSurfaceCard(c *n.Context, t *n.Theme, item domain.Item) {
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
	font := n.Font{Family: t.Font, Size: 12, Weight: 500}
	card := n.Column(c.Key("mcp-app:"+item.ID)).FillWidth().Gap(6).Padding(10, 12).
		Background(t.Surface).Border(1, t.Border).Radius(requestRadius).
		Transition(fadeMotion(c, 180*time.Millisecond)).Label("MCP App: " + header)
	card.Children(func() {
		n.Row(c).FillWidth().Gap(6).AlignItems(n.Baseline).Children(func() {
			transcriptSymbol(c, transcriptMCPIcon, header, font, t.TextMuted)
			n.Text(c, header).FontSize(12).FontWeight(500).FixedLineHeight(18).TextColor(t.Text).MinWidth(0).Grow(1).SingleLine().Ellipsis("…")
			n.Text(c, "MCP App").FontSize(transcriptCaptionSize).FixedLineHeight(18).Padding(0, 6).Background(raised(t)).Border(1, t.Border).Radius(4).TextColor(t.TextMuted).Shrink(0)
		})
		if summary := strings.TrimSpace(appSurface.Summary); summary != "" {
			n.Text(c, summary).FillWidth().FontSize(12).FixedLineHeight(18).TextColor(t.Text).Selectable()
		}
		if uri := strings.TrimSpace(appSurface.ResourceURI); uri != "" {
			n.Text(c, uri).FillWidth().Font(v.Model.Preferences.CodeFont).FontSize(transcriptCaptionSize).FixedLineHeight(18).TextColor(t.TextMuted).SingleLine().Ellipsis("…").Selectable().Tooltip(uri)
			n.Row(c).FillWidth().Gap(8).AlignItems(n.Center).Children(func() {
				if safeExternalURL(uri) {
					if controlFeedback(c, n.PrimaryButton(c.Key("open-mcp-uri"), "打开应用").Radius(requestRadius).Height(processingPanelActionHeight).FontSize(12), requestRadius, true).Clicked() {
						if err := mygo.Shell.OpenExternal(uri); err != nil {
							v.Model.Error = err.Error()
						}
					}
				}
				if ghost(c.Key("copy-mcp-uri"), "复制资源 URI", requestRadius).Height(processingPanelActionHeight).Clicked() {
					c.WriteClipboard(uri)
				}
			})
		}
	})
}

// richContentPart renders all ContentPart kinds (image, file, audio, resource,
// error, protected, code, markdown, text) uniformly for both tool outputs and
// assistant replies.
func (v *View) richContentPart(c *n.Context, t *n.Theme, part domain.ContentPart, item domain.Item, index int, reasoning, liveReasoning, freshReasoning bool) float32 {
	var heightDelta float32
	switch part.Kind {
	case "image":
		if part.Attachment != nil {
			return v.outputImage(c, t, *part.Attachment)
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
		v.inlineResourceChip(c, t, transcriptImageIcon, label, link, "")
		return 0
	case "file":
		if part.Attachment != nil {
			v.outputFile(c, t, *part.Attachment)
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
		v.inlineResourceChip(c, t, transcriptFileReadIcon, label, link, "")
		return 0
	case "audio":
		if part.Attachment != nil {
			v.outputFile(c, t, *part.Attachment)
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
		v.inlineResourceChip(c, t, transcriptContextIcon, label, link, meta)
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
		v.inlineResourceChip(c, t, transcriptWebIcon, label, link, "")
		if part.Text != "" && strings.TrimSpace(part.Text) != label && strings.TrimSpace(part.Text) != link {
			resultText(c.Key("resource-text"), part.Text, t.TextMuted).FillWidth().FontSize(12).FixedLineHeight(20).TextColor(t.TextMuted).Selectable()
		}
		return 0
	case "error":
		box := n.Column(c.Key("error-part")).FillWidth().Gap(4).Padding(8, 10).
			Background(t.Danger.Alpha(.06)).Border(1, t.Danger.Alpha(.3)).Radius(6)
		box.Children(func() {
			if part.Label != "" {
				n.Text(c, part.Label).FontSize(transcriptCaptionSize).FontWeight(500).FixedLineHeight(18).TextColor(t.Danger)
			}
			text := part.Text
			if text == "" {
				text = "发生错误"
			}
			n.Text(c, text).FillWidth().FontSize(12).FixedLineHeight(18).TextColor(t.Danger).Selectable()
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
		n.Row(c.Key("protected-part")).FillWidth().Gap(6).Padding(6, 10).
			Background(t.Surface).Border(1, t.Border).Radius(6).AlignItems(n.Baseline).Children(func() {
			transcriptSymbol(c, transcriptShieldIcon, label, font, t.TextMuted)
			n.Text(c, label).FontSize(transcriptCaptionSize).FixedLineHeight(18).TextColor(t.TextMuted)
		})
		return 0
	}

	if part.Label != "" {
		n.Text(c.Key("label"), part.Label).Transition(resultBlockMotion(c)).FontSize(transcriptCaptionSize).FixedLineHeight(18).TextColor(t.TextMuted)
	}
	switch part.Kind {
	case "code":
		n.Scroll(c).FillWidth().MaxHeight(180).Children(func() {
			resultText(c.Key("code-text"), part.Text, t.Text).FillWidth().Font(v.Model.Preferences.CodeFont).FontSize(transcriptCaptionSize).FixedLineHeight(18).Padding(8, 10).Radius(6).Background(codeSurface(t)).Selectable()
		})
	case "markdown":
		v.activityMarkdown.Theme = v.md.Theme
		v.bindMarkdownLinks(c, &v.activityMarkdown)
		v.activityMarkdown.ShareSelection = true
		v.activityMarkdown.WrapCode = true
		if c.Preferences().ReduceMotion {
			v.activityMarkdown.Reveal = &markdown.Reveal{Unit: markdown.AtOnce}
		} else {
			v.activityMarkdown.Reveal = &markdown.Reveal{Unit: markdown.ByCharacter, Fade: 180 * time.Millisecond, Smooth: true}
		}
		root := n.Column(c.Key("markdown")).FillWidth()
		mounted := n.Local(root, "mounted", func() bool { return false })
		root.Children(func() {
			heightDelta += v.markdownHeightDelta(func() {
				if *mounted && !item.Final && !c.Preferences().ReduceMotion {
					markdown.Stream(c, part.Text, &v.activityMarkdown).FillWidth().FontSize(12)
				} else {
					markdown.View(c, part.Text, &v.activityMarkdown).FillWidth().FontSize(12)
				}
			})
		})
		*mounted = true
	default:
		if reasoning {
			heightDelta += v.reasoningMarkdown(c.Key("part-text"), fmt.Sprintf("%s:part:%d", item.ID, index), domain.Item{}, part.Text, 12, 20, liveReasoning, freshReasoning)
		} else if part.Text != "" {
			resultText(c.Key("part-text"), part.Text, t.TextMuted).FillWidth().FontSize(12).FixedLineHeight(20).TextColor(t.TextMuted).Selectable()
		}
	}
	return heightDelta
}

func (v *View) inlineResourceChip(c *n.Context, t *n.Theme, icon *n.SVG, label, link, meta string) {
	font := n.Font{Family: t.Font, Size: transcriptCaptionSize, Weight: 400}
	clickable := safeExternalURL(link)
	var container n.Element
	if clickable {
		container = controlFeedback(c, n.ButtonBase(c.Key("resource-chip")).AlignSelf(n.Start).Padding(4, 8).Background(t.Surface).Border(1, t.Border).Radius(6).Label(label).Tooltip(link), 6)
	} else {
		container = n.Row(c.Key("resource-chip")).AlignSelf(n.Start).Padding(4, 8).Background(t.Surface).Border(1, t.Border).Radius(6)
	}
	container.Children(func() {
		n.Row(c).Gap(6).AlignItems(n.Baseline).Children(func() {
			transcriptSymbol(c, icon, label, font, t.TextMuted)
			n.Text(c, label).FontSize(transcriptCaptionSize).FixedLineHeight(18).TextColor(t.Text).SingleLine().Ellipsis("…").MaxWidth(420)
			if meta != "" {
				n.Text(c, meta).FontSize(transcriptCaptionSize).FixedLineHeight(18).TextColor(subtle(t)).SingleLine()
			}
		})
	})
	if clickable && container.Clicked() {
		if err := mygo.Shell.OpenExternal(link); err != nil {
			v.Model.Error = err.Error()
		}
	}
}
