package ui

import (
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
)

func (v *View) recoveryAttention(_ *n.Theme, content n.Element, readSnap func() recoveryViewSnap, bumpLocal func()) {
	c := n.Current()
	sig := v.signals()

	titleFn := func() string {
		if readSnap().detail.Session.Status == "abandoned" {
			return "原会话暂时无法恢复"
		}
		return "无法确认上次回复结果"
	}
	messageFn := func() string {
		snap := readSnap()
		msg := ""
		if snap.detail.Session.Status == "abandoned" {
			msg = "可以重试核对，或在新会话整理接续草稿。"
		}
		if !snap.connected {
			msg = "连接设备后继续核对上一轮。"
		}
		if snap.state.Confirm == "end" {
			msg = "请确认没有其他后台任务仍在修改此工作区。继续会结束旧轮记录，不会自动发送待发送消息。"
		}
		return msg
	}

	processingPanelSurface(content, nil).
		Style(s.Padding(processingPanelHeadingInset, processingPanelInset, processingPanelExpandedInset, processingPanelInset), s.Gap(8))

	content.Children(func() {
		n.Row().Style(s.Gap(processingPanelIconGap), s.Align(s.Baseline)).Children(func() {
			inlineSymbol(recoveryIcon, "无法确认上次回复结果", n.Font{Family: n.Untrack(c.Theme).Font, Size: 13, Weight: 500}, processingPanelIconSize, s.Palette.TextMuted)
			n.Text(titleFn).Style(s.FontSize(13), s.FontWeight(500), s.FixedLineHeight(processingPanelHeadingLine), s.Grow(1))
			n.Dynamic(func() {
				sig.feedbackRev.Get()
				v.feedbackStatusPager(c.Theme(), len(v.feedbackStatuses), v.feedbackSelection)
			})
		})

		n.Show(func() bool { return messageFn() != "" }, func() {
			n.Text(messageFn).
				ContentTransition(n.ContentTransition{Animation: motionAnimation(180 * time.Millisecond)}).
				Style(s.Width(s.Fill), s.PaddingStart(processingPanelTextInset), s.FontSize(12), s.FixedLineHeight(20), s.TextColor(s.Palette.TextMuted))
		})

		n.Show(func() bool { return readSnap().state.Details }, func() {
			n.Column().Key("recovery-details").
				Style(s.Width(s.Fill), s.PaddingStart(processingPanelTextInset), s.Gap(8), disclosureStyle(240*time.Millisecond)).
				Children(func() {
					n.Dynamic(func() {
						snap := readSnap()
						codeFont := v.Model.Preferences.CodeFont
						n.Text("执行设备 · "+v.Model.CurrentDeviceName()).Style(s.FontSize(11), s.FixedLineHeight(18), s.TextColor(s.Palette.TextMuted))
						tasks := snap.state.Result.Tasks
						if snap.info != nil && len(snap.info.Tasks) > 0 {
							tasks = snap.info.Tasks
						}
						for _, task := range tasks {
							if task.Command != "" {
								n.Text(task.Command).Style(s.Width(s.Fill), s.Font(codeFont), s.FontSize(11), s.FixedLineHeight(18), s.TextColor(s.Palette.TextMuted)).Selectable()
							}
						}
						if snap.info != nil && snap.info.Message != "" {
							n.Text(snap.info.Message).Style(s.Width(s.Fill), s.FontSize(12), s.FixedLineHeight(18), s.TextColor(s.Palette.TextMuted)).Selectable()
						}
						if snap.state.Result.Message != "" && (snap.info == nil || snap.info.Message != snap.state.Result.Message) {
							n.Text(snap.state.Result.Message).Style(s.Width(s.Fill), s.FontSize(12), s.FixedLineHeight(18), s.TextColor(s.Palette.TextMuted)).Selectable()
						}
					})
				})
		})

		n.Row().Style(s.Width(s.Fill), s.Wrap(true), s.PaddingStart(processingPanelTextInset), s.Gap(messageFooterGap), s.Align(s.Center)).Children(func() {
			primaryLabel := func() string {
				snap := readSnap()
				if snap.state.Confirm == "end" {
					return "确认任务已停止"
				}
				if snap.busy {
					return "正在核对…"
				}
				return "重新核对回复"
			}
			controlFeedback(n.Button(primaryLabel).Style(s.Radius(func() float32 { return c.Theme().Radius })), n.Untrack(c.Theme).Radius).
				Style(s.FontWeight(400), s.Justify(s.Start), s.BorderWidth(0), s.BorderColor(s.Transparent), s.Height(processingPanelActionHeight), s.FontSize(12), s.Padding(0, 10, 0, 10), s.Background(s.Palette.Border)).
				Disabled(func() bool { return readSnap().disabled }).
				OnClick(func() {
					snap := n.Untrack(readSnap)
					action := "check"
					if snap.state.Confirm == "end" {
						action = "end"
					}
					snap.state.Confirm = ""
					v.reconcileSession(snap.detail.Session, action, snap.state)
					bumpLocal()
				})

			n.Show(func() bool { return readSnap().state.Confirm != "" }, func() {
				ghost("取消").Style(s.Height(processingPanelActionHeight), s.Padding(0, 8, 0, 8), s.FontSize(12)).OnClick(func() {
					snap := n.Untrack(readSnap)
					snap.state.Confirm = ""
					bumpLocal()
					v.Sync()
				})
			}, func() {
				detailLabel := func() string {
					if readSnap().state.Details {
						return "收起详情"
					}
					return "查看详情"
				}
				controlFeedback(n.Button(detailLabel).Style(s.Radius(c.Theme().Radius)), c.Theme().Radius).
					Style(s.FontWeight(400), s.Justify(s.Start), s.Background(s.Transparent), s.BorderWidth(0), s.BorderColor(s.Transparent), s.Height(processingPanelActionHeight), s.Padding(0, 8, 0, 8), s.FontSize(12)).
					OnClick(func() {
						snap := n.Untrack(readSnap)
						snap.state.Details = !snap.state.Details
						bumpLocal()
						v.Sync()
					})

				n.Show(func() bool {
					snap := readSnap()
					return snap.info != nil && snap.info.CanEnd && !snap.info.NeedsStop || snap.state.Result.CanEnd
				}, func() {
					ghost("结束旧轮记录…").Style(s.Height(processingPanelActionHeight), s.Padding(0, 8, 0, 8), s.FontSize(12)).
						Disabled(func() bool { return readSnap().disabled }).
						OnClick(func() {
							snap := n.Untrack(readSnap)
							snap.state.Confirm = "end"
							bumpLocal()
							v.Sync()
						})
				})

				n.Show(func() bool { return readSnap().detail.Session.Status == "abandoned" }, func() {
					ghost("在新会话接续").Style(s.Height(processingPanelActionHeight), s.FontSize(12), s.Padding(0, 8, 0, 8)).
						Disabled(func() bool { return readSnap().busy }).
						OnClick(func() {
							snap := n.Untrack(readSnap)
							v.recoveryDraft(snap.detail.Session.ID)
						})
				})
			})
		})
	})
}
