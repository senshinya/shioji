//go:build ios || android

package main

import (
	"fmt"
	"net/url"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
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

func mobileSystemNoticeTone(level string, p colors) s.Color {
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

func (a *mobileApp) mobileSystemNoticeItem(item domain.Item) {
	c := ui.Current()
	notice := item.SystemNotice
	if notice == nil {
		return
	}
	tone := mobileSystemNoticeTone(notice.Level, mobilePalette)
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
	prefs := ui.Untrack(c.Preferences)
	font := ui.Font{Family: ui.Untrack(c.Theme).Font, Size: mobileToolTextSize * prefs.TextScale, Weight: 500}

	col := ui.Column().Key("system-notice:"+item.ID).Style(s.Width(s.Fill), s.Gap(transcriptItemGap)).Label(title)
	if !prefs.ReduceMotion {
		col.Style(mobileFeedbackFade(160 * time.Millisecond))
	}
	col.Children(func() {
		lineHeight := mobileStatusLineHeight(font)
		if boundary {
			ui.Row().Key("header").Style(s.Width(s.Fill), s.MinHeight(lineHeight), s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Column().Key("rule-left").Style(s.Grow(1), s.MinWidth(16), s.Height(1), s.Background(mobilePalette.line))
				ui.Row().Key("content").Style(s.MinWidth(0), s.Shrink(1), s.Gap(6), s.Align(s.Baseline)).Children(func() {
					transcriptSymbol(symbol, title, font, mobileToolIconSlot, tone)
					oneLine(title, mobileToolTextSize, tone).Style(s.FontWeight(500), s.FixedLineHeight(lineHeight), s.MinWidth(0), s.Shrink(1))
					if delta != "" {
						oneLine(delta, mobileToolTextSize, mobilePalette.secondary).Style(s.FontFeatures("tnum"), s.FixedLineHeight(lineHeight), s.NoShrink(true))
					}
					if trigger != "" {
						oneLine(trigger, mobileToolTextSize, mobilePalette.secondary).Style(s.FixedLineHeight(lineHeight), s.NoShrink(true))
					}
				})
				ui.Column().Key("rule-right").Style(s.Grow(1), s.MinWidth(16), s.Height(1), s.Background(mobilePalette.line))
			})
		} else {
			ui.Row().Key("header").Style(s.Width(s.Fill), s.Gap(mobileToolSummaryGap), s.Align(s.Baseline)).Children(func() {
				transcriptSymbol(symbol, title, font, mobileToolIconSlot, tone)
				label(title, mobileToolTextSize, tone).Style(s.FontWeight(500), s.FixedLineHeight(lineHeight), s.MinWidth(0), s.Grow(1)).Selectable()
			})
		}
		detail := strings.TrimSpace(notice.Detail)
		if detail == "" && item.Text != "" && item.Text != title {
			detail = strings.TrimSpace(item.Text)
		}
		if detail != "" {
			if boundary {
				ui.Row().Key("detail-row").Style(s.Width(s.Fill), s.Justify(s.Center)).Children(func() {
					label(detail, mobileToolTextSize, mobilePalette.secondary).Style(s.FixedLineHeight(lineHeight), s.TextAlign(s.Center)).Selectable()
				})
			} else {
				label(detail, mobileToolTextSize, mobilePalette.secondary).Style(s.FixedLineHeight(lineHeight), s.Padding(0, 0, 0, transcriptGlyphSlot+mobileToolSummaryGap)).Selectable()
			}
		}
		if actionURL != "" {
			actionRow := ui.Row().Key("action-row").Style(s.Width(s.Fill), s.Align(s.Center))
			if boundary {
				actionRow.Style(s.Padding(2, 0, 0, 0), s.Justify(s.Center))
			} else {
				actionRow.Style(s.Padding(2, 0, 0, transcriptGlyphSlot+mobileToolSummaryGap))
			}
			actionRow.Children(func() {
				action(actionLabel, func() { mobileOpenExternalURL(actionURL) }).
					Style(s.MinHeight(34), s.Padding(4, 10), s.Radius(8), s.Background(mobilePalette.inset))
			})
		}
	})
}

var (
	turnInterruptedSymbol = mobileToolTimelineSymbol(conversationui.TurnInterruptedIconPath)
	turnStopWarningSymbol = mobileToolTimelineSymbol(conversationui.TurnStopWarningIconPath)
	failureDangerBorder   = s.LightDark(lightColors.danger.Alpha(0.28), darkColors.danger.Alpha(0.28))
	failureWarningBorder  = s.LightDark(lightColors.warning.Alpha(0.28), darkColors.warning.Alpha(0.28))
)

func mobileTurnStopNotice(turn domain.Turn) {
	interrupted := turn.Status == domain.ExecutionInterrupted
	ink, icon := mobilePalette.warning, turnStopWarningSymbol
	if interrupted {
		ink, icon = mobilePalette.secondary, turnInterruptedSymbol
	}
	font := mobileStatusFont(captionTextSize)
	lineHeight := mobileStatusLineHeight(font)
	ui.Row().Style(s.Width(s.Fill), s.MinHeight(lineHeight), s.Gap(7), s.Align(s.Baseline)).Children(func() {
		if interrupted {
			ui.Column().Style(s.MinWidth(8), s.Grow(1), s.Height(1), s.AlignSelf(s.Center), s.Background(mobilePalette.line))
		}
		ui.Row().Style(s.MinWidth(0), s.Shrink(1), s.Gap(6), s.Align(s.Baseline)).Children(func() {
			transcriptSymbol(icon, turn.StopReason, font, 14, ink)
			if interrupted {
				oneLine(conversationui.TurnInterruptedLabel, captionTextSize, ink).Style(s.NoShrink(true))
				oneLine("·", captionTextSize, ink).Style(s.NoShrink(true))
			}
			label(turn.StopReason, captionTextSize, ink).Style(s.FixedLineHeight(lineHeight), s.MinWidth(0), s.Shrink(1)).Selectable()
		})
		if interrupted {
			ui.Column().Style(s.MinWidth(8), s.Grow(1), s.Height(1), s.AlignSelf(s.Center), s.Background(mobilePalette.line))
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

var mobileRetryAnchors = map[string]mobileRetryCountdownAnchor{}

func mobileTurnRetryBanner(retry *domain.TurnRetry) {
	c := ui.Current()
	if retry == nil {
		return
	}
	prefix := fmt.Sprintf("第 %d 次重试", max(1, retry.Attempt))
	if retry.MaxAttempts > 0 {
		prefix = fmt.Sprintf("第 %d/%d 次重试", max(1, retry.Attempt), retry.MaxAttempts)
	}
	banner := ui.Row().Key("turn-retry").Style(
		s.Width(s.Fill),
		s.Gap(6),
		s.Padding(6, 10),
		s.Radius(panelRadius),
		s.Background(mobilePalette.panel),
		s.BorderWidth(1),
		s.BorderColor(mobilePalette.line),
		s.Align(s.Center),
		mobilePanelStyle,
	)
	var deadline time.Time
	hasCountdown := false
	if retry.RetryAt != nil && !retry.RetryAt.IsZero() {
		deadline = *retry.RetryAt
		hasCountdown = true
	} else if retry.DelayMS > 0 {
		anchorKey := fmt.Sprintf("%d:%d:%d:%s", retry.Attempt, retry.MaxAttempts, retry.DelayMS, retry.Reason)
		anchor, ok := mobileRetryAnchors[anchorKey]
		if !ok || anchor.deadline.IsZero() {
			if len(mobileRetryAnchors) > 32 {
				clear(mobileRetryAnchors)
			}
			anchor = mobileRetryCountdownAnchor{
				attempt:     retry.Attempt,
				maxAttempts: retry.MaxAttempts,
				delayMS:     retry.DelayMS,
				reason:      retry.Reason,
				deadline:    c.Now().Add(time.Duration(retry.DelayMS) * time.Millisecond),
			}
			mobileRetryAnchors[anchorKey] = anchor
		}
		deadline = anchor.deadline
		hasCountdown = true
	}
	reason := strings.TrimSpace(retry.Reason)
	banner.Children(func() {
		ui.Icon(refreshSymbol).Key("icon").Style(s.Width(12), s.Height(12), s.TextColor(mobilePalette.warning), s.NoShrink(true)).PassThrough(true)
		ui.Row().Key("summary").Style(s.Grow(1), s.MinWidth(0), s.Align(s.Baseline), s.Wrap(true)).Children(func() {
			textPrefix := prefix
			if hasCountdown {
				textPrefix += " · "
			}
			label(textPrefix, captionTextSize, mobilePalette.warning).Style(s.FontFeatures("tnum"), s.NoShrink(true))
			if hasCountdown {
				mobileLiveClock(mobileStatusFont(captionTextSize), mobilePalette.warning, false, func(now time.Time) (string, time.Duration) {
					return mobileFormatRetryCountdown(deadline.Sub(now))
				})
			}
			if reason != "" {
				label(" · "+reason, captionTextSize, mobilePalette.warning).Style(s.Grow(1), s.MinWidth(0))
			}
		})
	})
}

func mobileTurnFailureCard(failure *domain.TurnFailure) {
	if failure == nil {
		return
	}
	tone := mobilePalette.danger
	borderTone := failureDangerBorder
	switch failure.Class {
	case "usage_limit", "billing_error", "blocking_limit", "rate_limit", "rapid_refill_breaker", "overloaded", "safety_verification", "budget_exhausted", "max_turns":
		tone = mobilePalette.warning
		borderTone = failureWarningBorder
	}
	verifyURL := mobileSafeExternalURL(failure.VerificationURL)
	ui.Column().Key("turn-failure").Style(
		s.Width(s.Fill),
		s.Gap(6),
		s.Padding(panelInset),
		s.Radius(panelRadius),
		s.Background(mobilePalette.panel),
		s.BorderWidth(1),
		s.BorderColor(borderTone),
		mobilePanelStyle,
	).Children(func() {
		ui.Row().Key("header").Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center), s.Wrap(true)).Children(func() {
			ui.Icon(infoSymbol).Key("icon").Style(s.Width(14), s.Height(14), s.TextColor(tone), s.NoShrink(true)).PassThrough(true)
			oneLine(mobileFailureClassLabel(failure.Class), captionTextSize, tone).Style(s.FontWeight(500), s.Shrink(1))
			if code := strings.TrimSpace(failure.Code); code != "" {
				ui.Row().Key("code").Style(s.Padding(2, 6), s.Radius(6), s.Background(mobilePalette.inset)).Children(func() {
					oneLine(code, mobileToolTextSize, mobilePalette.secondary).Style(s.Font("Menlo"))
				})
			}
		})
		if detail := strings.TrimSpace(failure.Detail); detail != "" {
			label(detail, captionTextSize, mobilePalette.secondary).Selectable()
		}
		if verifyURL != "" {
			ui.Row().Key("verify-row").Style(s.Align(s.Center)).Children(func() {
				filledAction("前往验证", mobilePalette.ink, mobilePalette.canvas, func() {
					mobileOpenExternalURL(verifyURL)
				}).Style(s.MinHeight(36), s.Padding(6, 12), s.Radius(8))
			})
		}
	})
}

var mobileAutoReviewExpanded = map[string]*ui.Signal[bool]{}

func mobileAutoReviewSignal(id string) *ui.Signal[bool] {
	sig := mobileAutoReviewExpanded[id]
	if sig == nil {
		if len(mobileAutoReviewExpanded) > 256 {
			clear(mobileAutoReviewExpanded)
		}
		sig = ui.NewSignal(false)
		mobileAutoReviewExpanded[id] = sig
	}
	return sig
}

func (a *mobileApp) mobileAutoApprovalReviewCard(item domain.Item) {
	review := item.AutoApprovalReview
	if review == nil {
		return
	}
	expandedSig := mobileAutoReviewSignal(item.ID)

	statusLabel, statusColor := "自动审查中", mobilePalette.secondary
	switch review.Status {
	case "approved":
		statusLabel, statusColor = "自动放行", mobilePalette.active
	case "blocked":
		statusLabel, statusColor = "已拦截", mobilePalette.warning
	case "aborted":
		statusLabel, statusColor = "已中止", mobilePalette.secondary
	case "failed":
		statusLabel, statusColor = "审查失败", mobilePalette.danger
	}
	riskLabel, riskColor := "", mobilePalette.secondary
	switch review.Risk {
	case "low":
		riskLabel, riskColor = "低风险", mobilePalette.active
	case "medium":
		riskLabel, riskColor = "中风险", mobilePalette.warning
	case "high":
		riskLabel, riskColor = "高风险", mobilePalette.danger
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

	ui.Column().Key("auto-approval-review").Style(
		s.Width(s.Fill),
		s.Gap(6),
		s.Padding(panelInset),
		s.Radius(panelRadius),
		s.Background(mobilePalette.panel),
		s.BorderWidth(1),
		s.BorderColor(mobilePalette.line),
		mobilePanelStyle,
	).Children(func() {
		ui.Row().Key("header").Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center), s.Wrap(true)).Children(func() {
			ui.Icon(permissionSymbol).Key("shield").Style(s.Width(14), s.Height(14), s.TextColor(statusColor), s.NoShrink(true)).PassThrough(true)
			oneLine(title, captionTextSize, mobilePalette.ink).Style(s.FontWeight(500), s.Grow(1), s.MinWidth(0))
			if riskLabel != "" {
				ui.Row().Key("risk").Style(s.Padding(2, 6), s.Radius(6), s.Background(mobilePalette.inset)).Children(func() {
					oneLine(riskLabel, mobileToolTextSize, riskColor).Style(s.FontWeight(500))
				})
			}
			ui.Row().Key("decision").Style(s.Padding(2, 6), s.Radius(6), s.Background(mobilePalette.inset)).Children(func() {
				oneLine(statusLabel, mobileToolTextSize, statusColor).Style(s.FontWeight(600))
			})
		})
		if auth := strings.TrimSpace(review.Authorization); auth != "" {
			label("范围："+auth, mobileToolTextSize, mobilePalette.secondary).Selectable()
		}
		if rationale != "" {
			font := mobileStatusFont(mobileToolTextSize)
			mobileButton("查看审查依据", func() { expandedSig.Set(!expandedSig.Peek()) }).
				Style(s.MinHeight(34), s.AlignSelf(s.Start), s.Align(s.Center), s.Gap(4)).KeepFocus().Children(func() {
				oneLine("审查依据", mobileToolTextSize, mobilePalette.secondary)
				ui.Dynamic(func() {
					chevron := rightSymbol
					if expandedSig.Get() {
						chevron = downSymbol
					}
					transcriptSymbol(chevron, "审查依据", font, 11, mobilePalette.secondary)
				})
			})
			mobileDisclosureBody(expandedSig.Get, func() {
				label(rationale, captionTextSize, mobilePalette.secondary).Style(s.Padding(2, 0, 0, 0)).Selectable()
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

func (a *mobileApp) mobileProposedPlanCard(parent *mygo.Window, session domain.Session, item domain.Item, interactive bool, list *mobileTranscriptList) {
	plan := item.PlanProposal
	if plan == nil {
		return
	}
	title := strings.TrimSpace(plan.Title)
	if title == "" {
		title = "实现计划"
	}
	statusText := ""
	statusColor := mobilePalette.secondary
	switch plan.Status {
	case "approved":
		statusText, statusColor = "已批准", mobilePalette.active
	case "approved_clear_context":
		statusText, statusColor = "已批准（清空上下文）", mobilePalette.active
	case "revised":
		statusText, statusColor = "已要求修改", mobilePalette.warning
	}

	ui.Column().Key("proposed-plan").Style(
		s.Width(s.Fill),
		s.Gap(8),
		s.Padding(panelInset+2),
		s.Radius(panelRadius),
		s.Background(mobilePalette.panel),
		s.BorderWidth(1),
		s.BorderColor(mobilePalette.line),
		mobilePanelStyle,
	).Children(func() {
		ui.Row().Key("header").Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
			ui.Icon(planSymbol).Key("icon").Style(s.Width(15), s.Height(15), s.TextColor(mobilePalette.ink), s.NoShrink(true)).PassThrough(true)
			oneLine(title, controlTextSize, mobilePalette.ink).Style(s.FontWeight(600), s.Grow(1), s.MinWidth(0))
			if statusText != "" {
				ui.Row().Key("status").Style(s.Padding(2, 7), s.Radius(6), s.Background(mobilePalette.inset)).Children(func() {
					oneLine(statusText, mobileToolTextSize, statusColor).Style(s.FontWeight(600))
				})
			}
		})
		if len(plan.Steps) > 0 {
			ui.Column().Key("steps").Style(s.Width(s.Fill), s.Gap(transcriptItemGap)).Children(func() {
				for i, step := range plan.Steps {
					ui.Row().Key(fmt.Sprintf("step:%d", i)).Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Baseline)).Children(func() {
						oneLine(fmt.Sprintf("%d.", i+1), captionTextSize, mobilePalette.secondary).Style(s.FontFeatures("tnum"), s.NoShrink(true))
						label(step, captionTextSize, mobilePalette.ink).Style(s.Grow(1), s.MinWidth(0)).Selectable()
					})
				}
			})
		}
		if len(plan.Files) > 0 {
			ui.Row().Key("files").Style(s.Width(s.Fill), s.Wrap(true), s.Gap(panelContentGap)).Children(func() {
				for i, file := range plan.Files {
					ui.Row().Key(fmt.Sprintf("file:%d", i)).Style(s.Padding(3, 7), s.Radius(6), s.Background(mobilePalette.inset)).Children(func() {
						oneLine(filepath.Base(file), mobileToolTextSize, mobilePalette.secondary).Style(s.Font(a.codeFont()))
					})
				}
			})
		}
		if text := strings.TrimSpace(item.Text); text != "" && text != title {
			a.transcriptMarkdown(parent, session, text, captionTextSize, nil, list)
		}
		canAct := interactive && item.Final && (plan.Status == "" || plan.Status == "pending") &&
			session.Status.CanSubmit() && !session.Archived && !session.ReadOnlyHistory()
		if canAct {
			connected := a.model.Connected
			actions := ui.Row().Key("plan-actions").Style(s.Width(s.Fill), s.Wrap(true), s.Gap(6), s.Padding(4, 0, 0, 0))
			if runtime.GOOS == "android" {
				actions.Style(s.BorderColor(mobilePalette.line), s.BorderWidth(1, 0, 0, 0))
			}
			actions.Children(func() {
				// Wrap the two secondary actions together before splitting them
				// into separate rows at larger text sizes.
				const buttonWidth = 128
				button := s.Of(s.Basis(mobileScaledSize(buttonWidth)), s.Grow(1), s.MinWidth(mobileTapSize), s.Padding(8, 10), s.Radius(8))
				primaryAction("批准执行", func() {
					a.mobileSendPlanReply(session, "批准计划，请开始执行。")
				}).Style(button).KeepFocus().Disabled(!connected)
				ui.Row().Key("plan-secondary-actions").Style(s.Basis(mobileScaledSize(2*buttonWidth+6)), s.Grow(2), s.MinWidth(0), s.Wrap(true), s.Gap(6)).Children(func() {
					filledAction("清空上下文并执行", mobilePalette.canvas, mobilePalette.ink, func() {
						a.mobileSendPlanReply(session, "批准计划，请清空上下文后开始执行。")
					}).Style(button).KeepFocus().Disabled(!connected)
					filledAction("提出修改", mobilePalette.canvas, mobilePalette.ink, func() {
						key := "session:" + session.ID
						a.model.Drafts[key] = "请修改计划："
						a.save()
						a.refresh()
					}).Style(button).KeepFocus()
				})
			})
		}
	})
}

func (a *mobileApp) mobileMcpAppSurfaceCard(item domain.Item) {
	appSurface := item.McpApp
	if appSurface == nil {
		return
	}
	title := strings.TrimSpace(appSurface.Tool)
	if title == "" {
		title = strings.TrimSpace(item.Name)
	}
	if title == "" {
		title = "MCP 应用"
	}
	uri := strings.TrimSpace(appSurface.ResourceURI)
	extURL := mobileSafeExternalURL(uri)

	ui.Column().Key("mcp-app").Style(
		s.Width(s.Fill),
		s.Gap(6),
		s.Padding(panelInset),
		s.Radius(panelRadius),
		s.Background(mobilePalette.panel),
		s.BorderWidth(1),
		s.BorderColor(mobilePalette.line),
		mobilePanelStyle,
	).Children(func() {
		ui.Row().Key("header").Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
			ui.Icon(layersSymbol).Key("icon").Style(s.Width(14), s.Height(14), s.TextColor(mobilePalette.secondary), s.NoShrink(true)).PassThrough(true)
			oneLine(title, captionTextSize, mobilePalette.ink).Style(s.FontWeight(500), s.Grow(1), s.MinWidth(0))
			if server := strings.TrimSpace(appSurface.Server); server != "" {
				ui.Row().Key("server").Style(s.Padding(2, 6), s.Radius(6), s.Background(mobilePalette.inset)).Children(func() {
					oneLine(server, mobileToolTextSize, mobilePalette.secondary)
				})
			}
		})
		if summary := strings.TrimSpace(appSurface.Summary); summary != "" {
			label(summary, captionTextSize, mobilePalette.secondary).Selectable()
		}
		if uri != "" {
			label(uri, mobileToolTextSize, mobilePalette.secondary).Style(s.Font(a.codeFont())).Selectable()
			ui.Row().Key("actions").Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				if extURL != "" {
					filledAction("外部打开", mobilePalette.ink, mobilePalette.canvas, func() {
						mobileOpenExternalURL(extURL)
					}).Style(s.MinHeight(34), s.Padding(4, 10), s.Radius(8))
				}
				filledAction("复制 URI", mobilePalette.canvas, mobilePalette.ink, func() {
					copyTextWithFeedback("mcp-uri-copied", uri, "已复制资源 URI")
				}).Style(s.MinHeight(34), s.Padding(4, 10), s.Radius(8))
			})
		}
	})
}

func (a *mobileApp) mobileToolMetadata(item domain.Item) {
	if cwd := strings.TrimSpace(item.Cwd); cwd != "" {
		ui.Row().Key("tool-cwd").Style(s.Width(s.Fill), s.Gap(5), s.Align(s.Center)).Children(func() {
			ui.Icon(folderSymbol).Key("cwd-icon").Style(s.Width(12), s.Height(12), s.TextColor(mobilePalette.secondary), s.NoShrink(true)).PassThrough(true)
			oneLine(cwd, mobileToolTextSize, mobilePalette.secondary).Style(s.Font(a.codeFont()), s.Shrink(1)).Selectable()
		})
	}
	if len(item.Locations) > 0 {
		ui.Row().Key("tool-locations").Style(s.Width(s.Fill), s.Wrap(true), s.Gap(panelContentGap)).Children(func() {
			for i, loc := range item.Locations {
				locLabel := filepath.Base(loc.Path)
				if locLabel == "" || locLabel == "." {
					locLabel = loc.Path
				}
				if loc.Line > 0 {
					locLabel = fmt.Sprintf("%s:%d", locLabel, loc.Line)
				}
				ui.Row().Key(fmt.Sprintf("loc:%d", i)).Style(s.Padding(2, 6), s.Radius(6), s.Background(mobilePalette.inset)).Children(func() {
					oneLine(locLabel, mobileToolTextSize, mobilePalette.secondary).Style(s.Font(a.codeFont()))
				})
			}
		})
	}
	if len(item.SearchResults) > 0 {
		ui.Column().Key("tool-search-results").Style(s.Width(s.Fill), s.Gap(panelContentGap)).Children(func() {
			for i, res := range item.SearchResults {
				extURL := mobileSafeExternalURL(res.URL)
				title := strings.TrimSpace(res.Title)
				if title == "" {
					title = res.Path
					if title == "" {
						title = res.URL
					}
				}
				ui.Column().Key(fmt.Sprintf("search:%d", i)).Style(
					s.Width(s.Fill),
					s.Gap(2),
					s.Padding(6, 8),
					s.Radius(8),
					s.Background(mobilePalette.panel),
					s.BorderWidth(1),
					s.BorderColor(mobilePalette.line),
				).Children(func() {
					if extURL != "" {
						mobileButton(title, func() { mobileOpenExternalURL(extURL) }).
							Style(s.MinHeight(28), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Start), s.Gap(5)).Children(func() {
							ui.Icon(linkSymbol).Key("link").Style(s.Width(11), s.Height(11), s.TextColor(mobilePalette.secondary), s.NoShrink(true)).PassThrough(true)
							oneLine(title, captionTextSize, mobilePalette.ink).Style(s.FontWeight(500), s.Shrink(1))
						})
					} else {
						oneLine(title, captionTextSize, mobilePalette.ink).Style(s.FontWeight(500)).Selectable()
					}
					if res.Path != "" {
						loc := res.Path
						if res.Line > 0 {
							loc = fmt.Sprintf("%s:%d", res.Path, res.Line)
						}
						oneLine(loc, mobileToolTextSize, mobilePalette.secondary).Style(s.Font(a.codeFont())).Selectable()
					}
					if snippet := strings.TrimSpace(res.Snippet); snippet != "" {
						label(snippet, mobileToolTextSize, mobilePalette.secondary).Style(s.MaxLines(3), s.Ellipsis("…")).Selectable()
					}
				})
			}
		})
	}
	if item.McpApp != nil {
		a.mobileMcpAppSurfaceCard(item)
	}
	if feedback := strings.TrimSpace(item.UserFeedback); feedback != "" {
		ui.Column().Key("tool-user-feedback").Style(s.Width(s.Fill), s.Gap(2), s.Padding(6, 8), s.Radius(8), s.Background(mobilePalette.inset)).Children(func() {
			oneLine("用户说明", mobileToolTextSize, mobilePalette.secondary).Style(s.FontWeight(500))
			label(feedback, captionTextSize, mobilePalette.ink).Selectable()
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
	hasContext   bool
	hasQuota     bool
	contextLabel string
	contextRatio float32
	quotaLabel   string
	quotaColor   s.Color
}

func (a *mobileApp) mobileContextUsageStrip(session domain.Session) {
	a.mobileContextUsageStripReactive(func() domain.Session { return session })
}

func (a *mobileApp) mobileContextUsageStripReactive(sessionFn func() domain.Session) {
	a.contextUsageStrip(nil, sessionFn, nil)
}

func (a *mobileApp) contextUsageStrip(parent *mygo.Window, sessionFn func() domain.Session, editor *mobileDraftEditor) {
	c := ui.Current()
	sig := a.signals()
	fadeAnim := ui.Animation{Duration: mobileReplyFade, Ease: ui.EaseOut}
	barAnim := ui.Animation{Duration: 200 * time.Millisecond, Ease: ui.EaseOut}
	ratioAnimCfg := ui.Animation{Duration: 240 * time.Millisecond, Ease: ui.EaseOut}

	presenceAnim := ui.NewAnimated(0, fadeAnim)
	ctxAlphaAnim := ui.NewAnimated(0, fadeAnim)
	quotaAlphaAnim := ui.NewAnimated(0, fadeAnim)
	barScaleAnim := ui.NewAnimated(0, barAnim)
	ratioAnim := ui.NewAnimated(0, ratioAnimCfg)

	compute := func() (string, mobileContextUsageSnapshot) {
		sig.detailRev.Get()
		sig.composerRev.Get()
		sig.devicesRev.Get()
		session := sessionFn()
		var snap mobileContextUsageSnapshot
		if usage := session.ContextUsage; usage != nil && usage.UsedTokens != nil && *usage.UsedTokens > 0 {
			snap.hasContext = true
			used := *usage.UsedTokens
			if usage.LimitTokens != nil && *usage.LimitTokens > 0 {
				limit := *usage.LimitTokens
				ratio := float32(used) / float32(limit)
				snap.contextRatio = max(0, min(1, ratio))
				snap.contextLabel = fmt.Sprintf("上下文 %.0f%% · %s / %s", snap.contextRatio*100, mobileFormatCompactTokens(used), mobileFormatCompactTokens(limit))
			} else {
				snap.contextLabel = "上下文 " + mobileFormatCompactTokens(used)
			}
		}
		snap.quotaColor = mobilePalette.secondary
		if harnessID := session.HarnessID; harnessID != "" && a.model != nil {
			target := app.QuotaTarget{ConnectionID: a.model.ActiveConnection, ProfileID: harnessID}.Normalized()
			st := a.model.QuotaState(target)
			if (st == nil || st.Snapshot == nil) && a.endpoint.DeviceID != "" {
				st = a.model.QuotaState(app.QuotaTarget{ConnectionID: a.endpoint.DeviceID, ProfileID: harnessID}.Normalized())
			}
			if st != nil && st.Snapshot != nil {
				if win, _, ok := app.SnapshotTightestWindow(*st.Snapshot); ok {
					if rem, ok := win.EffectiveRemainingPercent(); ok {
						snap.hasQuota = true
						snap.quotaLabel = fmt.Sprintf("%s 剩余 %.0f%%", win.DisplayLabel(), rem)
						if rem <= 10 {
							snap.quotaColor = mobilePalette.danger
						} else if rem <= 25 {
							snap.quotaColor = mobilePalette.warning
						}
					}
				}
			}
		}
		return session.ID, snap
	}

	type usageInput struct {
		sid  string
		snap mobileContextUsageSnapshot
	}
	initVal := ui.Untrack(func() usageInput {
		sid, snap := compute()
		return usageInput{sid: sid, snap: snap}
	})
	initSid, initSnap := initVal.sid, initVal.snap
	initHasAny := initSnap.hasContext || initSnap.hasQuota
	initMerged := initSnap
	initMerged.initialized = true
	if initHasAny {
		presenceAnim.Jump(1)
	} else {
		presenceAnim.Jump(0)
	}
	if initSnap.hasContext {
		ctxAlphaAnim.Jump(1)
	} else {
		ctxAlphaAnim.Jump(0)
		initMerged.contextLabel = ""
		initMerged.contextRatio = 0
	}
	if initSnap.hasQuota {
		quotaAlphaAnim.Jump(1)
	} else {
		quotaAlphaAnim.Jump(0)
		initMerged.quotaLabel = ""
	}
	if initMerged.contextRatio > 0 {
		barScaleAnim.Jump(1)
	} else {
		barScaleAnim.Jump(0)
	}
	ratioAnim.Jump(initMerged.contextRatio)

	retainedSig := ui.NewSignal(initMerged)
	hasAnySig := ui.NewSignal(initHasAny)
	hasContextSig := ui.NewSignal(initSnap.hasContext)
	hasQuotaSig := ui.NewSignal(initSnap.hasQuota)
	sidSig := ui.NewSignal(initSid)

	ui.WatchFunc(func() usageInput {
		sid, next := compute()
		return usageInput{sid: sid, snap: next}
	}, func(cur, _ usageInput) {
		sid, next := cur.sid, cur.snap
		sidSig.Set(sid)
		hasAny := next.hasContext || next.hasQuota
		hasAnySig.Set(hasAny)
		hasContextSig.Set(next.hasContext)
		hasQuotaSig.Set(next.hasQuota)

		prev := retainedSig.Peek()
		contextEntering := prev.contextLabel == "" && next.hasContext
		merged := prev
		merged.initialized = true
		merged.hasContext = next.hasContext
		merged.hasQuota = next.hasQuota
		if next.hasContext {
			merged.contextLabel = next.contextLabel
			merged.contextRatio = next.contextRatio
		}
		if next.hasQuota {
			merged.quotaLabel = next.quotaLabel
			merged.quotaColor = next.quotaColor
		}

		reduced := ui.Untrack(c.Preferences).ReduceMotion
		presenceTarget := float32(0)
		if hasAny {
			presenceTarget = 1
		}
		ctxTarget := float32(0)
		if next.hasContext {
			ctxTarget = 1
		}
		quotaTarget := float32(0)
		if next.hasQuota {
			quotaTarget = 1
		}
		if reduced {
			presenceAnim.Jump(presenceTarget)
			ctxAlphaAnim.Jump(ctxTarget)
			quotaAlphaAnim.Jump(quotaTarget)
		} else {
			presenceAnim.Animate(presenceTarget, fadeAnim)
			ctxAlphaAnim.Animate(ctxTarget, fadeAnim)
			quotaAlphaAnim.Animate(quotaTarget, fadeAnim)
		}
		if !next.hasContext && ctxAlphaAnim.Peek() == 0 {
			merged.contextLabel = ""
			merged.contextRatio = 0
		}
		if !next.hasQuota && quotaAlphaAnim.Peek() == 0 {
			merged.quotaLabel = ""
		}
		barTarget := float32(0)
		if merged.contextRatio > 0 {
			barTarget = 1
		}
		if contextEntering || reduced {
			barScaleAnim.Jump(barTarget)
			ratioAnim.Jump(merged.contextRatio)
		} else {
			barScaleAnim.Animate(barTarget, barAnim)
			ratioAnim.Animate(merged.contextRatio, ratioAnimCfg)
		}
		retainedSig.Set(merged)
	}, nil)

	ui.Show(func() bool {
		return hasAnySig.Get() || presenceAnim.Get() > 0
	}, func() {
		row := ui.Row().Key("context-quota-strip:"+sidSig.Peek()).Style(
			s.Width(s.Fill),
			s.Gap(8),
			s.Align(s.Center),
			s.NoShrink(true),
			s.Dynamic(func() s.Attr {
				prefs := c.Preferences()
				lineHeight := ui.ShapeText("上下文 0%", s.Of(s.Font(ui.Untrack(c.Theme).Font), s.FontSize(mobileToolTextSize*prefs.TextScale)), 0).Height
				stripHeight := lineHeight + 4
				presence := presenceAnim.Get()
				if presence < 1 {
					return s.Of(
						s.Overflow(s.Clip),
						s.Height(stripHeight*presence),
						s.Padding(2*presence, 6),
						s.Margin(0, 0, -composerPanelGap*(1-presence), 0),
					)
				}
				return s.Of(
					s.Height(stripHeight),
					s.Padding(2, 6),
				)
			}),
		).PassThrough(parent == nil)

		row.Children(func() {
			ui.Show(func() bool {
				return (hasContextSig.Get() || ctxAlphaAnim.Get() > 0) && retainedSig.Get().contextLabel != ""
			}, func() {
				ctxGroup := ui.Row().Key("context-group").Style(
					s.Align(s.Center),
					s.Shrink(1),
					s.MinWidth(0),
					s.Opacity(ctxAlphaAnim.Get),
				).PassThrough(true)
				if parent != nil {
					ctxGroup.PassThrough(false).Role(ui.RoleButton).Label("上下文用量").OnClick(func() { a.openContextUsage(parent, sessionFn().ID, editor) })
				}
				ctxGroup.Children(func() {
					ui.Show(func() bool {
						return retainedSig.Get().contextRatio > 0 || barScaleAnim.Get() > 0.01
					}, func() {
						ui.Column().Key("bar-track").Style(
							s.Height(3),
							s.Radius(2),
							s.Background(mobilePalette.line),
							s.Overflow(s.Clip),
							s.NoShrink(true),
							s.Dynamic(func() s.Attr {
								barScale := barScaleAnim.Get()
								return s.Of(
									s.Width(32*barScale),
									s.Margin(0, 8*barScale, 0, 0),
									s.Opacity(barScale),
								)
							}),
						).PassThrough(true).Children(func() {
							ui.Column().Key("bar-fill").Style(
								s.Width(func() s.Length {
									trackW := 32 * barScaleAnim.Get()
									return s.Px(max(2, trackW*ratioAnim.Get()))
								}),
								s.Height(3),
								s.Radius(2),
								s.Background(func() s.Color {
									ratio := retainedSig.Get().contextRatio
									if ratio >= 0.88 {
										return mobilePalette.danger
									}
									if ratio >= 0.72 {
										return mobilePalette.warning
									}
									return mobilePalette.secondary
								}),
							).PassThrough(true)
						})
					})
					ui.Text(func() string { return retainedSig.Get().contextLabel }).Style(
						s.FontSize(func() float32 { return mobileToolTextSize * c.Preferences().TextScale }),
						s.TextColor(mobilePalette.secondary),
						s.MaxLines(1),
						s.FontFeatures("tnum"),
						s.Shrink(1),
					).PassThrough(true)
				})
			})
			ui.Spacer().Key("spacer").PassThrough(true)
			ui.Show(func() bool {
				return (hasQuotaSig.Get() || quotaAlphaAnim.Get() > 0) && retainedSig.Get().quotaLabel != ""
			}, func() {
				group := ui.Row().Key("quota-group").Style(
					s.Align(s.Center),
					s.NoShrink(true),
					s.Opacity(quotaAlphaAnim.Get),
				).PassThrough(parent == nil)
				if parent != nil {
					group.Role(ui.RoleButton).Label("额度").OnClick(func() { a.openQuotas(parent) })
				}
				group.Children(func() {
					ui.Text(func() string { return retainedSig.Get().quotaLabel }).Style(
						s.FontSize(func() float32 { return mobileToolTextSize * c.Preferences().TextScale }),
						s.TextColor(func() s.Color { return retainedSig.Get().quotaColor }),
						s.MaxLines(1),
						s.FontFeatures("tnum"),
						s.NoShrink(true),
					).PassThrough(true)
				})
			})
		})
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
