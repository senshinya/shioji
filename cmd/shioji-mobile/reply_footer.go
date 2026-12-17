//go:build ios || android

package main

import (
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/conversationui"
	"shioji/internal/domain"
	"shioji/internal/mobileclient"
)

const (
	receiptStackScale = 1.35
	receiptStackGap   = 4
)

// A completed reply has a full touch target beside the caption, or below it
// for large text. Reserve the same space before the actions appear.
func liveReceiptInsets(textScale float32) (above, below float32) {
	target := mobileTapSize()
	if textScale >= receiptStackScale {
		return 0, target + receiptStackGap
	}
	line := mobileStatusLineHeight(mobileStatusFont(mobileToolTextSize))
	extra := max(0, target-line) / 2
	return extra, extra
}

func drawOutgoingReplyStatus(caption, elapsed string, dotAlpha float32) {
	font := mobileStatusFont(mobileToolTextSize)
	transcriptStatusDot(caption, font, mobileIndicatorGreen.Alpha(dotAlpha), false)
	line := s.FixedLineHeight(mobileStatusLineHeight(font))
	oneLine(caption, mobileToolTextSize, mobilePalette.secondary).Style(line)
	if elapsed != "" {
		oneLine(elapsed, mobileToolTextSize, mobileIndicatorTime).Style(line, s.FontFeatures("tnum"))
	}
}

func (a *mobileApp) replyFooter(parent *mygo.Window, sid string, turn domain.Turn,
	receipt mobileclient.ReplyReceipt, historyActions bool, status string, previewTail bool) {
	c := ui.Current()
	session := a.sessionByID(sid)
	intermediate := receipt.BeforeInput != ""
	if intermediate {
		turn.CompletedAt, turn.DurationMS = receipt.CompletedAt, receipt.DurationMS
		status = "已介入"
	}
	if status == "" && turn.StopReason == "" {
		// Imported replies can have content but no owning turn or terminal state.
		status = "回复"
	}
	elapsed := "—"
	if turn.DurationMS != nil {
		elapsed = strings.ReplaceAll(mobileElapsed(*turn.DurationMS), " ", "")
	}

	ui.DynamicOn(func() float32 {
		return c.Preferences().TextScale
	}, func(scale float32) {
		var row ui.Element
		if scale >= receiptStackScale {
			row = ui.Column().Style(s.Width(s.Fill), s.Align(s.Start), s.Gap(receiptStackGap))
		} else {
			row = ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.GapX(8), s.Align(s.Center))
		}
		var anchor ui.Rect
		row.DrawOver(func(_ *ui.Painter, r ui.Rect) { anchor = r }).Children(func() {
			ink := mobilePalette.secondary
			switch turn.Status {
			case domain.ExecutionFailed:
				ink = mobilePalette.danger
			case domain.ExecutionUnknown, domain.ExecutionAbandoned:
				ink = mobilePalette.warning
			}
			font := mobileStatusFont(mobileToolTextSize)
			line := s.Of(s.Font(font.Family), s.FixedLineHeight(mobileStatusLineHeight(font)))
			ui.Row().Key("metadata").Style(s.Grow(1), s.Gap(mobileToolSummaryGap), s.Wrap(true), s.Align(s.Baseline)).Children(func() {
				if status != "" {
					if !intermediate && turn.Status == domain.ExecutionCompleted {
						mobileToolGlyph(toolCheckSymbol, status, font)
					}
					label(status, mobileToolTextSize, ink).Style(line).Key("status").PassThrough(true)
					oneLine("·", mobileToolTextSize, mobilePalette.secondary).Style(line).Key("dot").AccessHidden(true).PassThrough(true)
				}
				oneLine(elapsed, mobileToolTextSize, mobilePalette.secondary).Style(line).Key("elapsed").Style(s.NoShrink(true), s.FontFeatures("tnum")).
					Label("用时 " + elapsed).PassThrough(true)
			})
			if previewTail {
				return
			}

			copyText := strings.Join(receipt.Reply, "\n\n")
			copyTitle := "复制回复"
			quoteItem := receipt.ReplyItem
			if toolText := strings.Join(receipt.ToolOutput, "\n\n"); copyText == "" && toolText != "" {
				copyTitle, copyText = "复制工具输出", toolText
				quoteItem = receipt.ToolItem
			}
			if copyText == "" {
				copyTitle = "没有可复制的回复"
			}
			copyAct := copyFooterAction(copyTitle, copyText)
			copyAct.disabled = copyText == ""
			detail := a.model.Details[sid]
			forkReason := detail.ForkTurnRestriction(turn, a.model.SessionReadiness(session).Capabilities)
			fork := footerAction{title: "从这里分叉", icon: forkSymbol,
				disabled: intermediate || !historyActions || parent == nil || forkReason != "" || !a.forkAvailable(session),
				click: func() {
					var y *float32
					if list := a.history[sid]; list != nil && list.el != nil && anchor.H > 0 {
						value := anchor.Y - list.el.LayoutBounds().Y
						y = &value
					}
					a.confirmFork(parent, session, turn.ID, y)
				},
			}
			if intermediate {
				fork.title = "轮次中途无法分叉"
			}
			target := mobileTapSize()
			ui.Row().Key("actions").Style(s.NoShrink(true)).Children(func() {
				footerActionButton(target, target, copyAct).Key("copy")
				footerActionButton(target, target, fork).Key("fork")
				footerActionButton(target, target,
					footerAction{title: "更多回执操作", icon: moreSymbol, disabled: parent == nil}).Key("more").
					KeepFocus().Menu(func(menu *ui.Menu) {
					menu.Item("引用此回复").Disabled(copyText == "" || quoteItem == "" || !historyActions).OnClick(func() {
						if a.visibleLinkSource(parent, session) {
							a.stageReplyQuote(parent, sid, quoteItem, copyText)
						}
					})
					menu.Item("本轮详情").OnClick(func() {
						message := replyReceiptDetails(turn, status, elapsed, intermediate)
						go mygo.Dialog.Message(mygo.MessageOptions{Parent: parent, Title: "本轮详情", Message: message, Buttons: []string{"好"}})
					})
				})
			})
		})
	})
}

func replyReceiptDetails(turn domain.Turn, status, elapsed string, intermediate bool) string {
	if status == "" && turn.Status == domain.ExecutionInterrupted {
		status = "已停止"
	}
	if status == "" {
		status = "未知"
	}
	finished := "未知"
	if turn.CompletedAt != nil && !turn.CompletedAt.IsZero() {
		finished = turn.CompletedAt.Local().Format("2006-01-02 15:04:05")
	}
	if turn.DurationMS == nil {
		elapsed = "未知"
	}
	lines := []string{"状态 " + status, "结束时间 " + finished, "用时 " + elapsed}
	if reason := strings.TrimSpace(turn.StopReason); reason != "" {
		lines = append(lines, "停止原因 "+reason)
	}
	if turn.Status == domain.ExecutionFailed {
		reason := strings.TrimSpace(turn.Error)
		if turn.Failure != nil {
			if detail := strings.TrimSpace(turn.Failure.Detail); detail != "" {
				reason = detail
			} else if reason == "" {
				reason = mobileFailureClassLabel(turn.Failure.Class)
			}
		}
		if reason != "" {
			lines = append(lines, "失败原因 "+reason)
		}
	}
	if turn.UsageLimit != nil {
		if reset := mobileFormatResetTime(turn.UsageLimit.ResetAt); reset != "" {
			lines = append(lines, "用量重置 "+reset)
		}
	}
	if !intermediate {
		if conversationui.HasTurnUsage(turn) {
			lines = append(lines, "", conversationui.FormatTurnUsageDialogMessage(turn))
		} else {
			lines = append(lines, "用量 未知")
		}
	}
	return strings.Join(lines, "\n")
}
