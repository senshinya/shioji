//go:build ios || android

package main

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"shioji/internal/conversationui"
	"shioji/internal/domain"
)

func mobileProcessLineStyle() conversationui.ProcessLineStyle {
	font := mobileStatusFont(mobileToolTextSize)
	return conversationui.ProcessLineStyle{Font: font, Height: mobileStatusLineHeight(font), Ink: mobilePalette.secondary, Canvas: mobilePalette.canvas, Measure: mobileSingleLineTextWidth, Outgoing: drawOutgoingReplyStatus}
}

func (a *mobileApp) processHeader(sid string, list *mobileTranscriptList, timeline *mobileToolTimeline, index int, item domain.Item, completed bool, phase time.Time, read func() mobileProgressStatus, summary func() string) {
	c := ui.Current()
	open := item.Status == "open"
	label := "展开过程"
	if open {
		label = "收起过程"
	}
	button := ui.ButtonBase().KeepFocus().Label(label).Style(s.AlignSelf(s.Start), s.MaxWidth(s.Fill), s.MinHeight(24), s.Justify(s.Center))
	button.Children(func() {
		style := mobileProcessLineStyle()
		var live func(*conversationui.ReplyHandoff)
		if status := ui.Untrack(read); (item.Status == "live" || list.process.Flying(item.ID)) && status.caption != "" && status.caption != waitingForRequest {
			live = func(handoff *conversationui.ReplyHandoff) {
				ui.Row().Style(s.Align(s.Baseline)).DrawOver(func(_ *ui.Painter, r ui.Rect) {
					if current := ui.Untrack(read); r.H > 0 && current.live {
						handoff.Observe(c.Now(), item.TurnID, current.caption, current.started, nil, phase)
					}
				}).Children(func() {
					mobileTranscriptProgressWithGlide(list, timeline, status, phase, conversationui.ProcessHeader, nil, 1, 0, 0, 0, "", 1, read)
				})
			}
		}
		list.process.HeaderLine(item, completed, style, summary, live, func(angle func() float32) {
			chevron := mobileToolChevron(item.Text, style.Font, angle, nil)
			ui.Effect(func() { angle(); chevron.Repaint() })
		})
	})
	button.OnClick(func() {
		follow := item.ID == list.process.LatestHeader && list.FollowingEnd()
		if list.el != nil && !follow {
			list.el.KeepDisclosure(item.ID, index, button.Bounds().Y-list.el.Bounds().Y, !open, conversationui.ProcessDuration)
		}
		list.process.ToggleHeader(item.ID, c.Now(), ui.Untrack(c.Preferences).ReduceMotion, follow && conversationui.TranscriptScrollable(list.ScrollState()), button.Bounds().Y+(button.Bounds().H-mobileProcessLineStyle().Height)/2)
		a.bump(a.transcriptRev(sid))
	})
}
