package ui

import (
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/conversationui"
	"shioji/internal/domain"
)

func (v *View) turnUsageSummary(t *n.Theme, turn domain.Turn, animateNumeric, grow bool) {
	v.turnUsageSummaryReactive(t, func() domain.Turn { return turn }, animateNumeric, grow)
}

func (v *View) turnUsageSummaryReactive(t *n.Theme, turnFn func() domain.Turn, animateNumeric, grow bool) {
	initTurn := n.Untrack(turnFn)
	slot := n.Column().Style(s.MinHeight(24), s.Justify(s.Center), s.Align(s.Start)).Label("本轮用量")
	if grow {
		// Late usage reports must not add a line above established messages.
		slot.Style(s.Basis(0), s.Grow(1), s.MinWidth(0))
	}
	slot.Children(func() {
		// Keep one stable tree shape across missing -> reported usage transitions so
		// ContentTransition can crossfade late usage reports in place.
		trigger := n.Row().Key("usage-trigger:"+initTurn.ID).Style(
			s.MinWidth(0), s.Height(22), s.Padding(0, 5, 0, 5), s.MarginStart(-5), s.Radius(5), s.Align(s.Center),
			s.Dynamic(func() s.Attr {
				if !conversationui.HasTurnUsage(turnFn()) {
					return s.Of()
				}
				return s.Of(
					s.Hover(s.Background(s.Palette.SurfaceHover)),
					s.FocusVisible(s.Background(s.Palette.SurfaceHover)),
					n.Animate(&n.Transition{Animation: motionAnimation(120 * time.Millisecond), Colors: true}),
				)
			}),
		)
		trigger.Children(func() {
			field := n.Text(func() string { return conversationui.TurnUsageSummary(turnFn()) }).Style(
				s.FontFeatures("tnum"), s.FontSize(11), s.FixedLineHeight(20), s.SingleLine(true), s.Ellipsis("…"),
				s.TextColor(s.Palette.TextMuted),
			)
			if animateNumeric {
				field.ContentTransition(n.ContentTransition{Animation: motionAnimation(180 * time.Millisecond)})
			}
		})
		n.Show(func() bool { return conversationui.HasTurnUsage(turnFn()) }, func() {
			cur := n.Untrack(turnFn)
			details := conversationui.BuildTurnUsageDetails(cur)
			hoverCard(trigger, 400*time.Millisecond, func(panel n.Element) {
				informationPopoverSurface(panel, t).
					Style(s.Margin(6, 0, 6, 0), s.Width(248)).Label("本轮用量详情").Children(func() {
					turnUsagePopoverBody(t, details)
				})
			})
		})
	})
}

func turnUsagePopoverBody(_ *n.Theme, details conversationui.TurnUsageDetails) {
	n.Column().Style(s.Width(s.Fill), s.Gap(0)).Children(func() {
		n.Row().Style(s.Width(s.Fill), s.Align(s.Baseline), s.Margin(0, 0, 8, 0)).Children(func() {
			n.Text("本轮用量").Style(s.FontSize(13), s.FixedLineHeight(20))
			n.Spacer().Style(s.Grow(1))
			if details.Cost != "" {
				n.Text(details.Cost).Style(s.FontSize(11), s.FontWeight(500), s.FontFeatures("tnum"), s.FixedLineHeight(20), s.TextColor(s.Palette.Text))
			}
		})

		for i, g := range details.Groups {
			group := n.Column().Key(g.Label).Style(s.Width(s.Fill), s.Gap(2))
			if i > 0 {
				group.Style(s.Margin(8, 0, 0, 0))
			}
			group.Children(func() {
				n.Row().Style(s.Width(s.Fill), s.Height(19), s.Align(s.Baseline)).Children(func() {
					n.Text(g.Label).Style(s.FontSize(11), s.FontWeight(500), s.FixedLineHeight(19), s.TextColor(s.Palette.Text))
					n.Spacer().Style(s.Grow(1))
					n.Text(g.Value).Style(s.FontSize(11), s.FontFeatures("tnum"), s.FixedLineHeight(19), s.TextColor(s.Palette.Text))
				})
				if len(g.Children) > 0 {
					n.Row().Style(s.Width(s.Fill), s.Margin(2, 0, 0, 4)).Children(func() {
						n.Column().Style(s.Width(1), s.AlignSelf(s.Stretch), s.Background(s.Palette.Border))
						n.Column().Style(s.Grow(1), s.MinWidth(0), s.PaddingStart(10), s.Gap(1)).Children(func() {
							for _, sub := range g.Children {
								n.Row().Key(sub.Label).Style(s.Width(s.Fill), s.Height(18), s.Align(s.Baseline)).Children(func() {
									n.Text(sub.Label).Style(s.FontSize(11), s.FixedLineHeight(18), s.TextColor(s.Palette.TextMuted))
									n.Spacer().Style(s.Grow(1))
									n.Text(sub.Value).Style(s.FontSize(11), s.FontFeatures("tnum"), s.FixedLineHeight(18), s.TextColor(s.Palette.TextMuted))
									if sub.Percent != "" {
										n.Text(sub.Percent).Style(s.FontSize(10), s.FontFeatures("tnum"), s.FixedLineHeight(18), s.TextColor(s.Palette.TextMuted.Alpha(.72)), s.Width(30), s.TextAlign(s.End), s.MarginStart(4))
									}
								})
							}
						})
					})
				}
			})
		}

		if details.Total != "" || details.Model != "" {
			n.Column().Style(s.Width(s.Fill), s.Height(1), s.Background(s.Palette.Border), s.Margin(8, 0, 8, 0))
			n.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Baseline)).Children(func() {
				if details.Total != "" {
					n.Text(details.Total).Style(s.FontSize(10.5), s.FontFeatures("tnum"), s.FixedLineHeight(16), s.TextColor(s.Palette.TextMuted.Alpha(.78)))
				}
				n.Spacer().Style(s.Grow(1))
				if details.Model != "" {
					n.Text(details.Model).Style(s.FontSize(10.5), s.FixedLineHeight(16), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0))
				}
			})
		}
	})
}
