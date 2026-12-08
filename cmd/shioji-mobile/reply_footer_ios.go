package main

import (
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"shioji/internal/conversationui"
	"shioji/internal/domain"
	"shioji/internal/mobileclient"
)

func (a *mobileApp) replyFooter(c *ui.Context, parent *mygo.Window, sid string, turn domain.Turn,
	receipt mobileclient.ReplyReceipt, historyActions bool, status string, previewTail bool) {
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

	var row ui.Element
	if c.Preferences().TextScale >= 1.35 {
		row = ui.Column(c).FillWidth().AlignItems(ui.Start).Gap(4)
	} else {
		row = ui.Row(c).FillWidth().Wrap().GapX(8).AlignItems(ui.Center)
	}
	anchor := ui.Local(row, "fork-anchor", func() ui.Rect { return ui.Rect{} })
	row.DrawOver(func(_ *ui.Painter, r ui.Rect) { *anchor = r }).Children(func() {
		p := palette(c)
		ink := p.secondary
		switch turn.Status {
		case domain.ExecutionFailed:
			ink = p.danger
		case domain.ExecutionUnknown, domain.ExecutionAbandoned:
			ink = p.warning
		}
		ui.Row(c.Key("metadata")).Grow(1).Gap(6).Wrap().AlignItems(ui.Baseline).Children(func() {
			if status != "" {
				label(c.Key("status"), status, captionTextSize, ink).PassThrough()
				oneLine(c.Key("separator"), "·", captionTextSize, p.secondary).AccessHidden(true).PassThrough()
			}
			oneLine(c.Key("duration"), elapsed, captionTextSize, p.secondary).Shrink(0).FontFeatures("tnum").
				Label("用时 " + elapsed).PassThrough()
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
		copy := copyFooterAction(copyTitle, copyText)
		copy.disabled = copyText == ""
		detail := a.model.Details[sid]
		forkReason := detail.ForkTurnRestriction(turn, a.model.SessionReadiness(session).Capabilities)
		fork := footerAction{title: "从这里分叉", icon: forkSymbol,
			disabled: intermediate || !historyActions || parent == nil || forkReason != "" || !a.forkAvailable(session),
			click: func() {
				var y *float32
				if list := a.history[sid]; list != nil && anchor.H > 0 {
					value := anchor.Y - list.Bounds(c).Y
					y = &value
				}
				a.confirmFork(parent, session, turn.ID, y)
			},
		}
		if intermediate {
			fork.title = "轮次中途无法分叉"
		}
		target := mobileTapSize(c)
		ui.Row(c.Key("actions")).Shrink(0).Children(func() {
			footerActionButton(c.Key("copy"), target, target, copy)
			footerActionButton(c.Key("fork"), target, target, fork)
			footerActionButton(c.Key("more"), target, target,
				footerAction{title: "更多回执操作", icon: moreSymbol, disabled: parent == nil}).
				KeepFocus().Menu(func(menu *ui.Menu) {
				if menu.Item("引用此回复").Disabled(copyText == "" || quoteItem == "" || !historyActions).Chosen() &&
					a.visibleLinkSource(parent, session) {
					a.stageReplyQuote(parent, sid, quoteItem, copyText)
				}
				if menu.Item("本轮详情").Chosen() {
					message := replyReceiptDetails(turn, status, elapsed, intermediate)
					go mygo.Dialog.Message(mygo.MessageOptions{Parent: parent, Title: "本轮详情", Message: message, Buttons: []string{"好"}})
				}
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
