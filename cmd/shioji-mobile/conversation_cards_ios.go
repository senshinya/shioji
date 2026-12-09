package main

import (
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/conversationui"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

func mobileSafeExternalURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	switch strings.ToLower(parsed.Scheme) {
	case "http", "https":
		if parsed.Host == "" {
			return ""
		}
		return raw
	default:
		return ""
	}
}

func mobileOpenExternalURL(raw string) {
	target := mobileSafeExternalURL(raw)
	if target == "" {
		return
	}
	go func() {
		_ = mygo.Shell.OpenExternal(target)
	}()
}

func mobileFormatCompactDuration(ms int64) string {
	if ms <= 0 {
		return ""
	}
	if ms < 1000 {
		return fmt.Sprintf("%dms", ms)
	}
	if ms < 60_000 {
		secs := float64(ms) / 1000.0
		if secs < 10 {
			return fmt.Sprintf("%.1fs", secs)
		}
		return fmt.Sprintf("%.0fs", secs)
	}
	mins := ms / 60_000
	secs := (ms % 60_000) / 1000
	if secs == 0 {
		return fmt.Sprintf("%dm", mins)
	}
	return fmt.Sprintf("%dm%ds", mins, secs)
}

func mobileFormatTokenDelta(before, after *int64) string {
	if before == nil && after == nil {
		return ""
	}
	fmtK := func(n int64) string {
		if n >= 10000 {
			return fmt.Sprintf("%.0fK", float64(n)/1000.0)
		}
		if n >= 1000 {
			return fmt.Sprintf("%.1fK", float64(n)/1000.0)
		}
		return fmt.Sprint(n)
	}
	if before != nil && after != nil {
		return fmt.Sprintf("%s → %s", fmtK(*before), fmtK(*after))
	}
	if after != nil {
		return fmtK(*after)
	}
	return fmtK(*before)
}

func mobileFailureClassLabel(class string) string {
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

func mobileNonExecutionLabel(kind string) string {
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

func mobileSystemNoticeTone(level string, p colors) ui.Color {
	switch level {
	case "error":
		return p.danger
	case "warning":
		return p.warning
	default:
		return p.secondary
	}
}

func mobileIsBoundarySystemNotice(category string) bool {
	switch category {
	case "compaction", "harness_switch", "model_rerouted", "session_migration":
		return true
	default:
		return false
	}
}

func (a *mobileApp) mobileSystemNoticeItem(c *ui.Context, item domain.Item) {
	notice := item.SystemNotice
	if notice == nil {
		return
	}
	p := palette(c)
	tone := mobileSystemNoticeTone(notice.Level, p)
	title := strings.TrimSpace(notice.Title)
	if title == "" {
		title = strings.TrimSpace(item.Name)
	}
	if title == "" {
		title = "系统通知"
	}
	delta := mobileFormatTokenDelta(notice.BeforeTokens, notice.AfterTokens)
	trigger := ""
	switch notice.Trigger {
	case "auto":
		trigger = "自动"
	case "manual":
		trigger = "手动"
	}
	actionURL := mobileSafeExternalURL(notice.ActionURL)
	actionLabel := strings.TrimSpace(notice.ActionLabel)
	if actionLabel == "" {
		actionLabel = "打开链接"
	}
	symbol := infoSymbol
	switch notice.Category {
	case "hook":
		symbol = terminalSymbol
	case "mcp_signin":
		symbol = keySymbol
	}
	boundary := mobileIsBoundarySystemNotice(notice.Category)
	fade := mobileFeedbackFade(160 * time.Millisecond)
	if c.Preferences().ReduceMotion {
		fade = ui.ElementTransition{}
	}
	font := ui.Font{Family: c.Theme().Font, Size: mobileToolTextSize * c.Preferences().TextScale, Weight: 500}

	ui.Column(c.Key("system-notice:"+item.ID)).FillWidth().Gap(4).Padding(6, 0).Transition(fade).Label(title).Children(func() {
		if boundary {
			lineHeight := mobileStatusLineHeight(font)
			ui.Row(c.Key("header")).FillWidth().MinHeight(lineHeight).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Column(c.Key("rule-left")).Grow(1).MinWidth(16).Height(1).Background(p.line)
				ui.Row(c.Key("content")).MinWidth(0).Shrink(1).Gap(6).AlignItems(ui.Baseline).Children(func() {
					transcriptSymbol(c.Key("icon"), symbol, title, font, 12, tone)
					oneLine(c.Key("title"), title, mobileToolTextSize, tone).FontWeight(500).FixedLineHeight(lineHeight).MinWidth(0).Shrink(1)
					if delta != "" {
						oneLine(c.Key("delta"), delta, mobileToolTextSize, p.secondary).FontFeatures("tnum").FixedLineHeight(lineHeight).Shrink(0)
					}
					if trigger != "" {
						oneLine(c.Key("trigger"), trigger, mobileToolTextSize, p.secondary).FixedLineHeight(lineHeight).Shrink(0)
					}
				})
				ui.Column(c.Key("rule-right")).Grow(1).MinWidth(16).Height(1).Background(p.line)
			})
		} else {
			ui.Row(c.Key("header")).FillWidth().Gap(6).AlignItems(ui.Start).Children(func() {
				alignedSymbol(c.Key("icon"), symbol, title, font, 14, tone)
				label(c.Key("title"), title, mobileToolTextSize, tone).FontWeight(500).MinWidth(0).Grow(1).Selectable()
			})
		}
		detail := strings.TrimSpace(notice.Detail)
		if detail == "" && item.Text != "" && item.Text != title {
			detail = strings.TrimSpace(item.Text)
		}
		if detail != "" {
			if boundary {
				ui.Row(c.Key("detail-row")).FillWidth().Justify(ui.Center).Children(func() {
					label(c.Key("detail"), detail, captionTextSize, p.secondary).TextAlign(ui.Center).Selectable()
				})
			} else {
				label(c.Key("detail"), detail, captionTextSize, p.secondary).Padding(0, 0, 0, 22).Selectable()
			}
		}
		if actionURL != "" {
			actionRow := ui.Row(c.Key("action-row")).FillWidth().AlignItems(ui.Center)
			if boundary {
				actionRow.Padding(2, 0, 0, 0).Justify(ui.Center)
			} else {
				actionRow.Padding(2, 0, 0, 22)
			}
			actionRow.Children(func() {
				action(c.Key("open-url"), actionLabel, func() { mobileOpenExternalURL(actionURL) }).
					MinHeight(34).Padding(4, 10).Radius(8).Background(p.inset)
			})
		}
	})
}

var (
	turnInterruptedSymbol = mobileToolTimelineSymbol(conversationui.TurnInterruptedIconPath)
	turnStopWarningSymbol = mobileToolTimelineSymbol(conversationui.TurnStopWarningIconPath)
)

func mobileTurnStopNotice(c *ui.Context, turn domain.Turn) {
	p := palette(c)
	interrupted := turn.Status == domain.ExecutionInterrupted
	ink, icon := p.warning, turnStopWarningSymbol
	if interrupted {
		ink, icon = p.secondary, turnInterruptedSymbol
	}
	font := mobileStatusFont(c, captionTextSize)
	lineHeight := mobileStatusLineHeight(font)
	ui.Row(c).FillWidth().MinHeight(lineHeight).Gap(7).AlignItems(ui.Baseline).Children(func() {
		if interrupted {
			ui.Column(c).MinWidth(8).Grow(1).Height(1).AlignSelf(ui.Center).Background(p.line)
		}
		ui.Row(c).MinWidth(0).Shrink(1).Gap(6).AlignItems(ui.Baseline).Children(func() {
			transcriptSymbol(c, icon, turn.StopReason, font, 14, ink)
			if interrupted {
				oneLine(c, conversationui.TurnInterruptedLabel, captionTextSize, ink).Shrink(0)
				oneLine(c, "·", captionTextSize, ink).Shrink(0)
			}
			label(c, turn.StopReason, captionTextSize, ink).FixedLineHeight(lineHeight).MinWidth(0).Shrink(1).Selectable()
		})
		if interrupted {
			ui.Column(c).MinWidth(8).Grow(1).Height(1).AlignSelf(ui.Center).Background(p.line)
		}
	})
}

type mobileRetryCountdownAnchor struct {
	attempt     int
	maxAttempts int
	delayMS     int64
	reason      string
	deadline    time.Time
}

func mobileTurnRetryBanner(c *ui.Context, retry *domain.TurnRetry) {
	if retry == nil {
		return
	}
	p := palette(c)
	prefix := fmt.Sprintf("第 %d 次重试", max(1, retry.Attempt))
	if retry.MaxAttempts > 0 {
		prefix = fmt.Sprintf("第 %d/%d 次重试", max(1, retry.Attempt), retry.MaxAttempts)
	}
	banner := ui.Row(c.Key("turn-retry")).FillWidth().Gap(6).Padding(6, 10).Radius(panelRadius).
		Background(p.panel).Border(1, p.line).AlignItems(ui.Center).Transition(mobilePanelTransition)
	var deadline time.Time
	hasCountdown := false
	if retry.RetryAt != nil && !retry.RetryAt.IsZero() {
		deadline = *retry.RetryAt
		hasCountdown = true
	} else if retry.DelayMS > 0 {
		anchor := ui.Local(banner, "retry-deadline", func() mobileRetryCountdownAnchor { return mobileRetryCountdownAnchor{} })
		if anchor.deadline.IsZero() || anchor.attempt != retry.Attempt || anchor.maxAttempts != retry.MaxAttempts ||
			anchor.delayMS != retry.DelayMS || anchor.reason != retry.Reason {
			*anchor = mobileRetryCountdownAnchor{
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
	reason := strings.TrimSpace(retry.Reason)
	banner.Children(func() {
		ui.Icon(c.Key("icon"), refreshSymbol).Size(12, 12).TextColor(p.warning).Shrink(0).PassThrough()
		ui.Row(c.Key("summary")).Grow(1).MinWidth(0).AlignItems(ui.Baseline).Wrap().Children(func() {
			textPrefix := prefix
			if hasCountdown {
				textPrefix += " · "
			}
			label(c.Key("prefix"), textPrefix, captionTextSize, p.warning).FontFeatures("tnum").Shrink(0)
			if hasCountdown {
				mobileLiveClock(c.Key("countdown"), mobileStatusFont(c, captionTextSize), p.warning, false, func(now time.Time) (string, time.Duration) {
					return mobileFormatRetryCountdown(deadline.Sub(now))
				})
			}
			if reason != "" {
				label(c.Key("reason"), " · "+reason, captionTextSize, p.warning).Grow(1).MinWidth(0)
			}
		})
	})
}

func mobileTurnFailureCard(c *ui.Context, failure *domain.TurnFailure) {
	if failure == nil {
		return
	}
	p := palette(c)
	tone := p.danger
	switch failure.Class {
	case "usage_limit", "billing_error", "blocking_limit", "rate_limit", "rapid_refill_breaker", "overloaded", "safety_verification", "budget_exhausted", "max_turns":
		tone = p.warning
	}
	verifyURL := mobileSafeExternalURL(failure.VerificationURL)
	ui.Column(c.Key("turn-failure")).FillWidth().Gap(6).Padding(panelInset).Radius(panelRadius).
		Background(p.panel).Border(1, tone.Alpha(0.28)).Transition(mobilePanelTransition).Children(func() {
		ui.Row(c.Key("header")).FillWidth().Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
			ui.Icon(c.Key("icon"), infoSymbol).Size(14, 14).TextColor(tone).Shrink(0).PassThrough()
			oneLine(c.Key("title"), mobileFailureClassLabel(failure.Class), controlTextSize-1, tone).FontWeight(600).Shrink(1)
			if code := strings.TrimSpace(failure.Code); code != "" {
				ui.Row(c.Key("code")).Padding(2, 6).Radius(6).Background(p.inset).Children(func() {
					oneLine(c.Key("code-text"), code, mobileToolTextSize, p.secondary).Font("Menlo")
				})
			}
		})
		if detail := strings.TrimSpace(failure.Detail); detail != "" {
			label(c.Key("detail"), detail, captionTextSize, p.secondary).Selectable()
		}
		if verifyURL != "" {
			ui.Row(c.Key("verify-row")).AlignItems(ui.Center).Children(func() {
				filledAction(c.Key("verify-link"), "前往验证", p.ink, p.canvas, func() {
					mobileOpenExternalURL(verifyURL)
				}).MinHeight(36).Padding(6, 12).Radius(8)
			})
		}
	})
}

func (a *mobileApp) mobileAutoApprovalReviewCard(c *ui.Context, item domain.Item) {
	review := item.AutoApprovalReview
	if review == nil {
		return
	}
	p := palette(c)
	expanded := ui.Local(c.Root(), "auto-review:"+item.ID, func() bool { return false })

	statusLabel, statusColor := "自动审查中", p.secondary
	switch review.Status {
	case "approved":
		statusLabel, statusColor = "自动放行", p.active
	case "blocked":
		statusLabel, statusColor = "已拦截", p.warning
	case "aborted":
		statusLabel, statusColor = "已中止", p.secondary
	case "failed":
		statusLabel, statusColor = "审查失败", p.danger
	}
	riskLabel, riskColor := "", p.secondary
	switch review.Risk {
	case "low":
		riskLabel, riskColor = "低风险", p.active
	case "medium":
		riskLabel, riskColor = "中风险", p.warning
	case "high":
		riskLabel, riskColor = "高风险", p.danger
	}
	rationale := strings.TrimSpace(review.Rationale)
	if rationale == "" && item.Text != "" && item.Text != review.Action {
		rationale = strings.TrimSpace(item.Text)
	}
	title := strings.TrimSpace(review.Action)
	if title == "" {
		title = strings.TrimSpace(item.Name)
	}
	if title == "" {
		title = "自动审批审查"
	}

	ui.Column(c.Key("auto-approval-review")).FillWidth().Gap(6).Padding(panelInset).Radius(panelRadius).
		Background(p.panel).Border(1, p.line).Transition(mobilePanelTransition).Children(func() {
		ui.Row(c.Key("header")).FillWidth().Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
			ui.Icon(c.Key("shield"), permissionSymbol).Size(14, 14).TextColor(statusColor).Shrink(0).PassThrough()
			oneLine(c.Key("title"), title, captionTextSize, p.ink).FontWeight(500).Grow(1).MinWidth(0)
			if riskLabel != "" {
				ui.Row(c.Key("risk")).Padding(2, 6).Radius(6).Background(p.inset).Children(func() {
					oneLine(c.Key("risk-text"), riskLabel, mobileToolTextSize, riskColor).FontWeight(500)
				})
			}
			ui.Row(c.Key("decision")).Padding(2, 6).Radius(6).Background(p.inset).Children(func() {
				oneLine(c.Key("decision-text"), statusLabel, mobileToolTextSize, statusColor).FontWeight(600)
			})
		})
		if auth := strings.TrimSpace(review.Authorization); auth != "" {
			label(c.Key("auth"), "范围："+auth, mobileToolTextSize, p.secondary).Selectable()
		}
		if rationale != "" {
			chevron := rightSymbol
			if *expanded {
				chevron = downSymbol
			}
			font := mobileStatusFont(c, mobileToolTextSize)
			mobileButton(c.Key("toggle-rationale"), "查看审查依据", func() { *expanded = !*expanded }).
				MinHeight(34).AlignSelf(ui.Start).AlignItems(ui.Center).Gap(4).KeepFocus().Children(func() {
				oneLine(c.Key("label"), "审查依据", mobileToolTextSize, p.secondary)
				transcriptSymbol(c.Key("chevron"), chevron, "审查依据", font, 11, p.secondary)
			})
			mobileDisclosureBody(c.Key("rationale-body"), *expanded, func(body *ui.Context) {
				label(body.Key("rationale"), rationale, captionTextSize, p.secondary).Padding(2, 0, 0, 0).Selectable()
			})
		}
	})
}

func (a *mobileApp) mobileSendPlanReply(session domain.Session, message string) {
	if a.controller == nil || !a.model.Connected || session.ID == "" {
		return
	}
	m := a.model
	if !session.Status.CanSubmit() || m.HasPendingInputForSession(session.ID) {
		return
	}
	key := "session:" + session.ID
	prevDraft := m.Drafts[key]
	m.Drafts[key] = message
	in, method, turn, err := m.BeginMessageInSession(session.ID, false)
	if err != nil {
		m.Drafts[key] = prevDraft
		m.Error = err.Error()
		a.refresh()
		return
	}
	var input any = in
	if method == "session.steer" {
		input = protocol.SteerInput{Input: in, TurnID: turn}
	}
	a.deliverInput(in, method, input, "计划指令未发送")
}

func (a *mobileApp) mobileProposedPlanCard(c *ui.Context, parent *mygo.Window, session domain.Session, item domain.Item, interactive bool) {
	plan := item.PlanProposal
	if plan == nil {
		return
	}
	p := palette(c)
	title := strings.TrimSpace(plan.Title)
	if title == "" {
		title = "实现计划"
	}
	statusText := ""
	statusColor := p.secondary
	switch plan.Status {
	case "approved":
		statusText, statusColor = "已批准", p.active
	case "approved_clear_context":
		statusText, statusColor = "已批准（清空上下文）", p.active
	case "revised":
		statusText, statusColor = "已要求修改", p.warning
	}

	ui.Column(c.Key("proposed-plan")).FillWidth().Gap(8).Padding(panelInset+2).Radius(panelRadius).
		Background(p.panel).Border(1, p.line).Transition(mobilePanelTransition).Children(func() {
		ui.Row(c.Key("header")).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Icon(c.Key("icon"), planSymbol).Size(15, 15).TextColor(p.ink).Shrink(0).PassThrough()
			oneLine(c.Key("title"), title, controlTextSize, p.ink).FontWeight(600).Grow(1).MinWidth(0)
			if statusText != "" {
				ui.Row(c.Key("status")).Padding(2, 7).Radius(6).Background(p.inset).Children(func() {
					oneLine(c.Key("status-text"), statusText, mobileToolTextSize, statusColor).FontWeight(600)
				})
			}
		})
		if len(plan.Steps) > 0 {
			ui.Column(c.Key("steps")).FillWidth().Gap(5).Children(func() {
				for i, step := range plan.Steps {
					ui.Row(c.Key(fmt.Sprintf("step:%d", i))).FillWidth().Gap(6).AlignItems(ui.Baseline).Children(func() {
						oneLine(c.Key("num"), fmt.Sprintf("%d.", i+1), captionTextSize, p.secondary).FontFeatures("tnum").Shrink(0)
						label(c.Key("text"), step, captionTextSize, p.ink).Grow(1).MinWidth(0).Selectable()
					})
				}
			})
		}
		if len(plan.Files) > 0 {
			ui.Row(c.Key("files")).FillWidth().Wrap().Gap(5).Children(func() {
				for i, file := range plan.Files {
					ui.Row(c.Key(fmt.Sprintf("file:%d", i))).Padding(3, 7).Radius(6).Background(p.inset).Children(func() {
						oneLine(c.Key("path"), filepath.Base(file), mobileToolTextSize, p.secondary).Font(a.codeFont())
					})
				}
			})
		}
		if text := strings.TrimSpace(item.Text); text != "" && text != title {
			a.transcriptMarkdown(c.Key("narrative"), parent, session, text, captionTextSize, nil)
		}
		canAct := interactive && item.Final && (plan.Status == "" || plan.Status == "pending") &&
			session.Status.CanSubmit() && !session.Archived && !session.ReadOnlyHistory()
		if canAct {
			connected := a.model.Connected
			ui.Row(c.Key("plan-actions")).FillWidth().Wrap().Gap(6).Padding(4, 0, 0, 0).BorderWidth(1, 0, 0, 0).BorderColor(p.line).Children(func() {
				primaryAction(c.Key("approve"), "批准执行", func() {
					a.mobileSendPlanReply(session, "批准计划，请开始执行。")
				}).Grow(1).MinWidth(110).Radius(8).KeepFocus().Disabled(!connected)
				filledAction(c.Key("approve-clear"), "清空上下文并执行", p.canvas, p.ink, func() {
					a.mobileSendPlanReply(session, "批准计划，请清空上下文后开始执行。")
				}).Padding(8, 10).Radius(8).KeepFocus().Disabled(!connected)
				filledAction(c.Key("revise"), "提出修改", p.canvas, p.ink, func() {
					key := "session:" + session.ID
					a.model.Drafts[key] = "请修改计划："
					a.save()
					a.refresh()
				}).Padding(8, 10).Radius(8).KeepFocus()
			})
		}
	})
}

func (a *mobileApp) mobileMcpAppSurfaceCard(c *ui.Context, item domain.Item) {
	appSurface := item.McpApp
	if appSurface == nil {
		return
	}
	p := palette(c)
	title := strings.TrimSpace(appSurface.Tool)
	if title == "" {
		title = strings.TrimSpace(item.Name)
	}
	if title == "" {
		title = "MCP 应用"
	}
	uri := strings.TrimSpace(appSurface.ResourceURI)
	extURL := mobileSafeExternalURL(uri)

	ui.Column(c.Key("mcp-app")).FillWidth().Gap(6).Padding(panelInset).Radius(panelRadius).
		Background(p.panel).Border(1, p.line).Transition(mobilePanelTransition).Children(func() {
		ui.Row(c.Key("header")).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Icon(c.Key("icon"), layersSymbol).Size(14, 14).TextColor(p.secondary).Shrink(0).PassThrough()
			oneLine(c.Key("title"), title, captionTextSize, p.ink).FontWeight(600).Grow(1).MinWidth(0)
			if server := strings.TrimSpace(appSurface.Server); server != "" {
				ui.Row(c.Key("server")).Padding(2, 6).Radius(6).Background(p.inset).Children(func() {
					oneLine(c.Key("server-text"), server, mobileToolTextSize, p.secondary)
				})
			}
		})
		if summary := strings.TrimSpace(appSurface.Summary); summary != "" {
			label(c.Key("summary"), summary, captionTextSize, p.secondary).Selectable()
		}
		if uri != "" {
			label(c.Key("uri"), uri, mobileToolTextSize, p.secondary).Font(a.codeFont()).Selectable()
			ui.Row(c.Key("actions")).Gap(6).AlignItems(ui.Center).Children(func() {
				if extURL != "" {
					filledAction(c.Key("open"), "外部打开", p.ink, p.canvas, func() {
						mobileOpenExternalURL(extURL)
					}).MinHeight(34).Padding(4, 10).Radius(8)
				}
				filledAction(c.Key("copy"), "复制 URI", p.canvas, p.ink, func() {
					copyTextWithFeedback(c, "mcp-uri-copied", uri, "已复制资源 URI")
				}).MinHeight(34).Padding(4, 10).Radius(8)
			})
		}
	})
}

func (a *mobileApp) mobileToolMetadata(c *ui.Context, item domain.Item) {
	p := palette(c)
	if cwd := strings.TrimSpace(item.Cwd); cwd != "" {
		ui.Row(c.Key("tool-cwd")).FillWidth().Gap(5).AlignItems(ui.Center).Children(func() {
			ui.Icon(c.Key("cwd-icon"), folderSymbol).Size(12, 12).TextColor(p.secondary).Shrink(0).PassThrough()
			oneLine(c.Key("cwd-text"), cwd, mobileToolTextSize, p.secondary).Font(a.codeFont()).Shrink(1).Selectable()
		})
	}
	if len(item.Locations) > 0 {
		ui.Row(c.Key("tool-locations")).FillWidth().Wrap().Gap(5).Children(func() {
			for i, loc := range item.Locations {
				locLabel := filepath.Base(loc.Path)
				if locLabel == "" || locLabel == "." {
					locLabel = loc.Path
				}
				if loc.Line > 0 {
					locLabel = fmt.Sprintf("%s:%d", locLabel, loc.Line)
				}
				ui.Row(c.Key(fmt.Sprintf("loc:%d", i))).Padding(2, 6).Radius(6).Background(p.inset).Children(func() {
					oneLine(c.Key("text"), locLabel, mobileToolTextSize, p.secondary).Font(a.codeFont())
				})
			}
		})
	}
	if len(item.SearchResults) > 0 {
		ui.Column(c.Key("tool-search-results")).FillWidth().Gap(5).Children(func() {
			for i, res := range item.SearchResults {
				row := c.Key(fmt.Sprintf("search:%d", i))
				extURL := mobileSafeExternalURL(res.URL)
				title := strings.TrimSpace(res.Title)
				if title == "" {
					title = res.Path
					if title == "" {
						title = res.URL
					}
				}
				ui.Column(row).FillWidth().Gap(2).Padding(6, 8).Radius(8).Background(p.panel).Border(1, p.line).Children(func() {
					if extURL != "" {
						mobileButton(row.Key("open"), title, func() { mobileOpenExternalURL(extURL) }).
							MinHeight(28).FillWidth().AlignItems(ui.Center).Justify(ui.Start).Gap(5).Children(func() {
							ui.Icon(row.Key("link"), linkSymbol).Size(11, 11).TextColor(p.secondary).Shrink(0).PassThrough()
							oneLine(row.Key("title"), title, captionTextSize, p.ink).FontWeight(500).Shrink(1)
						})
					} else {
						oneLine(row.Key("title"), title, captionTextSize, p.ink).FontWeight(500).Selectable()
					}
					if res.Path != "" {
						loc := res.Path
						if res.Line > 0 {
							loc = fmt.Sprintf("%s:%d", res.Path, res.Line)
						}
						oneLine(row.Key("path"), loc, mobileToolTextSize, p.secondary).Font(a.codeFont()).Selectable()
					}
					if snippet := strings.TrimSpace(res.Snippet); snippet != "" {
						label(row.Key("snippet"), snippet, mobileToolTextSize, p.secondary).MaxLines(3).Ellipsis("…").Selectable()
					}
				})
			}
		})
	}
	if item.McpApp != nil {
		a.mobileMcpAppSurfaceCard(c.Key("tool-mcp-app"), item)
	}
	if feedback := strings.TrimSpace(item.UserFeedback); feedback != "" {
		ui.Column(c.Key("tool-user-feedback")).FillWidth().Gap(2).Padding(6, 8).Radius(8).Background(p.inset).Children(func() {
			oneLine(c.Key("label"), "用户说明", mobileToolTextSize, p.secondary).FontWeight(500)
			label(c.Key("text"), feedback, captionTextSize, p.ink).Selectable()
		})
	}
}

func mobileAssistantQuestionPreamble(item domain.Item) string {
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

type mobileContextUsageSnapshot struct {
	initialized  bool
	contextLabel string
	contextRatio float32
	quotaLabel   string
	quotaColor   ui.Color
}

func (a *mobileApp) mobileContextUsageStrip(c *ui.Context, session domain.Session) {
	p := palette(c)
	var contextLabel string
	var contextRatio float32
	hasContext := false
	if usage := session.ContextUsage; usage != nil && usage.UsedTokens != nil && *usage.UsedTokens > 0 {
		hasContext = true
		used := *usage.UsedTokens
		if usage.LimitTokens != nil && *usage.LimitTokens > 0 {
			limit := *usage.LimitTokens
			ratio := float32(used) / float32(limit)
			contextRatio = max(0, min(1, ratio))
			contextLabel = fmt.Sprintf("上下文 %.0f%% · %s / %s", contextRatio*100, mobileFormatCompactTokens(used), mobileFormatCompactTokens(limit))
		} else {
			contextLabel = "上下文 " + mobileFormatCompactTokens(used)
		}
	}

	var quotaLabel string
	var quotaColor ui.Color = p.secondary
	if harnessID := session.HarnessID; harnessID != "" && a.model != nil {
		target := app.QuotaTarget{ConnectionID: a.model.ActiveConnection, ProfileID: harnessID}.Normalized()
		st := a.model.QuotaState(target)
		if (st == nil || st.Snapshot == nil) && a.endpoint.DeviceID != "" {
			st = a.model.QuotaState(app.QuotaTarget{ConnectionID: a.endpoint.DeviceID, ProfileID: harnessID}.Normalized())
		}
		if st != nil && st.Snapshot != nil {
			if win, _, ok := app.SnapshotTightestWindow(*st.Snapshot); ok {
				if rem, ok := win.EffectiveRemainingPercent(); ok {
					quotaLabel = fmt.Sprintf("%s 剩余 %.0f%%", win.DisplayLabel(), rem)
					if rem <= 10 {
						quotaColor = p.danger
					} else if rem <= 25 {
						quotaColor = p.warning
					}
				}
			}
		}
	}

	hasQuota := quotaLabel != ""
	hasAny := hasContext || hasQuota
	_, lineHeight := c.MeasureText(0, ui.Span{
		Text: "上下文 0%",
		Font: c.Theme().Font,
		Size: mobileToolTextSize * c.Preferences().TextScale,
	})
	stripHeight := lineHeight + 4
	row := ui.Row(c.Key("context-quota-strip:" + session.ID)).FillWidth().
		Gap(8).AlignItems(ui.Center).Shrink(0).PassThrough()
	retained := ui.Local(row, "snapshot", func() mobileContextUsageSnapshot { return mobileContextUsageSnapshot{} })
	firstMount := !retained.initialized
	retained.initialized = true
	contextEntering := retained.contextLabel == "" && hasContext
	if hasContext {
		retained.contextLabel = contextLabel
		retained.contextRatio = contextRatio
	}
	if hasQuota {
		retained.quotaLabel = quotaLabel
		retained.quotaColor = quotaColor
	}

	reduced := c.Preferences().ReduceMotion
	fadeAnim := ui.Animation{Duration: mobileReplyFade, Ease: ui.EaseOut}
	presenceTarget := float32(0)
	if hasAny {
		presenceTarget = 1
	}
	ctxTarget := float32(0)
	if hasContext {
		ctxTarget = 1
	}
	quotaTarget := float32(0)
	if hasQuota {
		quotaTarget = 1
	}
	presence, ctxAlpha, quotaAlpha := presenceTarget, ctxTarget, quotaTarget
	if firstMount || reduced {
		row.Jump("presence", presenceTarget)
		row.Jump("context-alpha", ctxTarget)
		row.Jump("quota-alpha", quotaTarget)
	} else {
		presence = row.AnimateTo("presence", presenceTarget, fadeAnim)
		ctxAlpha = row.AnimateTo("context-alpha", ctxTarget, fadeAnim)
		quotaAlpha = row.AnimateTo("quota-alpha", quotaTarget, fadeAnim)
	}
	if !hasContext && ctxAlpha == 0 {
		retained.contextLabel = ""
		retained.contextRatio = 0
	}
	if !hasQuota && quotaAlpha == 0 {
		retained.quotaLabel = ""
	}
	if !hasAny && presence == 0 {
		row.Height(0).Hidden(true)
		return
	}
	if presence < 1 {
		row.Clip().Height(stripHeight*presence).Padding(2*presence, 6).
			Margin(0, 0, -composerPanelGap*(1-presence))
	} else {
		row.Height(stripHeight).Padding(2, 6)
	}

	snap := *retained
	row.Children(func() {
		if snap.contextLabel != "" && ctxAlpha > 0 {
			ctxGroup := ui.Row(c.Key("context-group")).AlignItems(ui.Center).Shrink(1).MinWidth(0).PassThrough()
			if ctxAlpha < 1 {
				ctxGroup.Opacity(ctxAlpha)
			}
			ctxGroup.Children(func() {
				barTarget := float32(0)
				if snap.contextRatio > 0 {
					barTarget = 1
				}
				barScale := barTarget
				if firstMount || contextEntering || reduced {
					ctxGroup.Jump("context-bar-presence", barTarget)
				} else {
					barScale = ctxGroup.AnimateTo("context-bar-presence", barTarget, ui.Animation{Duration: 200 * time.Millisecond, Ease: ui.EaseOut})
				}
				if barScale > 0.01 {
					ratio := snap.contextRatio
					if firstMount || contextEntering || reduced {
						ctxGroup.Jump("context-ratio", ratio)
					} else {
						ratio = ctxGroup.AnimateTo("context-ratio", ratio, ui.Animation{Duration: 240 * time.Millisecond, Ease: ui.EaseOut})
					}
					barColor := p.secondary
					if snap.contextRatio >= 0.88 {
						barColor = p.danger
					} else if snap.contextRatio >= 0.72 {
						barColor = p.warning
					}
					trackW := 32 * barScale
					ui.Column(c.Key("bar-track")).Width(trackW).Height(3).Margin(0, 8*barScale, 0, 0).Radius(2).Background(p.line).Opacity(barScale).Clip().Shrink(0).PassThrough().Children(func() {
						ui.Column(c.Key("bar-fill")).Width(max(2, trackW*ratio)).Height(3).Radius(2).Background(barColor).PassThrough()
					})
				}
				oneLine(c.Key("context-label"), snap.contextLabel, mobileToolTextSize, p.secondary).FontFeatures("tnum").Shrink(1).PassThrough()
			})
		}
		ui.Spacer(c.Key("spacer")).PassThrough()
		if snap.quotaLabel != "" && quotaAlpha > 0 {
			quotaGroup := ui.Row(c.Key("quota-group")).AlignItems(ui.Center).Shrink(0).PassThrough()
			if quotaAlpha < 1 {
				quotaGroup.Opacity(quotaAlpha)
			}
			quotaGroup.Children(func() {
				oneLine(c.Key("quota-label"), snap.quotaLabel, mobileToolTextSize, snap.quotaColor).FontFeatures("tnum").Shrink(0).PassThrough()
			})
		}
	})
}

func mobileFormatCompactTokens(n int64) string {
	if n >= 1_000_000 {
		return fmt.Sprintf("%.1fM", float64(n)/1_000_000.0)
	}
	if n >= 10_000 {
		return fmt.Sprintf("%.0fK", float64(n)/1000.0)
	}
	if n >= 1_000 {
		return fmt.Sprintf("%.1fK", float64(n)/1000.0)
	}
	return fmt.Sprint(n)
}

func mobileFormatResetTime(t *time.Time) string {
	if t == nil || t.IsZero() {
		return ""
	}
	return t.Local().Format("15:04")
}
