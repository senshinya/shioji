package ui

import (
	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/conversationui"
	"shioji/internal/domain"
)

func (v *View) hasProcessSummary(turn string) bool {
	list := v.lists[v.Model.SessionID]
	return list != nil && list.process.HasSummary(turn)
}

func (v *View) processLineStyle(t *n.Theme) conversationui.ProcessLineStyle {
	return conversationui.ProcessLineStyle{
		Font: n.Font{Family: t.Font, Size: transcriptCaptionSize, Weight: 400}, Height: 20, Ink: s.Palette.TextMuted, Canvas: s.Palette.Background, Measure: v.singleLineTextWidth,
		Outgoing: func(caption, elapsed string, alpha float32) { outgoingReplyStatus(t, caption, elapsed, alpha) },
	}
}

func (v *View) processHeader(t *n.Theme, list *transcriptList, row int, item domain.Item, completed bool, read func() (domain.Turn, string)) {
	c := n.Current()
	open := item.Status == "open"
	label := "展开过程"
	if open {
		label = "收起过程"
	}
	style := v.processLineStyle(t)
	button := n.ButtonBase().Label(label).KeepFocus().Style(s.AlignSelf(s.Start), s.MaxWidth(s.Fill), s.Height(24), s.Justify(s.Center), textHoverStyle(s.Palette.TextMuted))
	if item.Status == "live" || list.process.Flying(item.ID) {
		// Match the top-aligned 20 DIP content in the ordinary 24 DIP footer.
		button.Style(s.Align(s.Start))
	} else if h := v.steerFooterTransition(); h != nil && h.direct && h.processHeader == item.ID {
		u := h.bindFraction()
		button.Style(n.LiveOpacity(u))
	}
	button.Children(func() {
		list.process.HeaderLine(item, completed, style, func() string {
			_, name := read()
			return name
		}, func(handoff *conversationui.ReplyHandoff) {
			v.liveReplyIndicator(t, handoff, func() (domain.Turn, string) {
				turn, _ := read()
				return turn, ""
			}, "", &list.process)
		}, func(angle func() float32) {
			inlineSymbolRotated(transcriptChevron, item.Text, style.Font, conversationui.ActivityChevronSize, s.Palette.TextMuted, n.Animation{}, angle)
		})
	})
	button.OnClick(func() {
		follow := item.ID == list.process.LatestHeader && list.FollowingEnd()
		if list.el != nil && !follow {
			list.el.KeepDisclosure(item.ID, row, button.Bounds().Y-list.el.Bounds().Y, !open, conversationui.ProcessDuration)
		}
		list.process.ToggleHeader(item.ID, c.Now(), v.reduceMotion, follow && conversationui.TranscriptScrollable(list.ScrollState()), button.Bounds().Y)
		v.bump(v.transcriptRev(v.Model.SessionID))
	})
}
