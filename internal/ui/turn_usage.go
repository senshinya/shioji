package ui

import (
	"time"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/conversationui"
	"shioji/internal/domain"
)

func (v *View) turnUsageSummary(c *n.Context, t *n.Theme, turn domain.Turn, animateNumeric, grow bool) {
	summary := conversationui.TurnUsageSummary(turn)
	slot := n.Column(c).MinHeight(24).Justify(n.Center).AlignItems(n.Start).Label("本轮用量")
	if grow {
		// Late usage reports must not add a line above established messages.
		slot.Basis(0).Grow(1).MinWidth(0)
	}
	hasUsage := conversationui.HasTurnUsage(turn)
	slot.Children(func() {
		// Keep one stable tree shape across missing -> reported usage transitions so
		// ContentTransition can crossfade late usage reports in place.
		trigger := n.Row(c.Key("usage-trigger:" + turn.ID)).MinWidth(0).Height(22).PaddingX(5).MarginStart(-5).Radius(5).AlignItems(n.Center)
		ink := t.TextMuted
		bg := n.Transparent
		if hasUsage {
			if trigger.Hovered() || trigger.FocusVisible() {
				bg = t.SurfaceHover
			}
			ink = textHoverColor(c, trigger, t.TextMuted)
			trigger.Background(bg).Transition(n.ElementTransition{Colors: true, Duration: motionAnimation(c, 120*time.Millisecond).Duration})
		}
		trigger.Children(func() {
			field := n.Text(c, summary).FontFeatures("tnum").FontSize(11).FixedLineHeight(20).TextColor(ink).SingleLine().Ellipsis("…")
			if animateNumeric {
				field.ContentTransition(n.ContentTransition{Numeric: true, Animation: animationPointer(c, 180*time.Millisecond)})
			}
		})
		if hasUsage {
			details := conversationui.BuildTurnUsageDetails(turn)
			hoverCard(c.Key("usage-details:"+turn.ID), trigger, 400*time.Millisecond, func(panel n.Element) {
				informationPopoverSurface(panel, t).AttachTo(trigger, n.AnchorTopStart, n.AnchorBottomStart).
					Margin(6, 0, 6, 0).Label("本轮用量详情").Width(248).Children(func() {
					turnUsagePopoverBody(c, t, details)
				})
			})
		}
	})
}

func turnUsagePopoverBody(c *n.Context, t *n.Theme, details conversationui.TurnUsageDetails) {
	n.Column(c).FillWidth().Gap(0).Children(func() {
		n.Row(c).FillWidth().AlignItems(n.Baseline).Margin(0, 0, 8, 0).Children(func() {
			n.Text(c, "本轮用量").FontSize(13).FixedLineHeight(20)
			n.Spacer(c).Grow(1)
			if details.Cost != "" {
				n.Text(c, details.Cost).FontSize(11).FontWeight(500).FontFeatures("tnum").FixedLineHeight(20).TextColor(t.Text)
			}
		})

		for i, g := range details.Groups {
			group := n.Column(c.Key(g.Label)).FillWidth().Gap(2)
			if i > 0 {
				group.Margin(8, 0, 0, 0)
			}
			group.Children(func() {
				n.Row(c).FillWidth().Height(19).AlignItems(n.Baseline).Children(func() {
					n.Text(c, g.Label).FontSize(11).FontWeight(500).FixedLineHeight(19).TextColor(t.Text)
					n.Spacer(c).Grow(1)
					n.Text(c, g.Value).FontSize(11).FontFeatures("tnum").FixedLineHeight(19).TextColor(t.Text)
				})
				if len(g.Children) > 0 {
					n.Row(c).FillWidth().Margin(2, 0, 0, 4).Children(func() {
						n.Column(c).Width(1).AlignSelf(n.Stretch).Background(t.Border)
						n.Column(c).Grow(1).MinWidth(0).PaddingStart(10).Gap(1).Children(func() {
							for _, sub := range g.Children {
								n.Row(c.Key(sub.Label)).FillWidth().Height(18).AlignItems(n.Baseline).Children(func() {
									n.Text(c, sub.Label).FontSize(11).FixedLineHeight(18).TextColor(t.TextMuted)
									n.Spacer(c).Grow(1)
									n.Text(c, sub.Value).FontSize(11).FontFeatures("tnum").FixedLineHeight(18).TextColor(t.TextMuted)
									if sub.Percent != "" {
										n.Text(c, sub.Percent).FontSize(10).FontFeatures("tnum").FixedLineHeight(18).
											TextColor(t.TextMuted.Alpha(.72)).Width(30).TextAlign(n.End).MarginStart(4)
									}
								})
							}
						})
					})
				}
			})
		}

		if details.Total != "" || details.Model != "" {
			n.Column(c).FillWidth().Height(1).Background(t.Border).MarginY(8)
			n.Row(c).FillWidth().Gap(8).AlignItems(n.Baseline).Children(func() {
				if details.Total != "" {
					n.Text(c, details.Total).FontSize(10.5).FontFeatures("tnum").FixedLineHeight(16).TextColor(t.TextMuted.Alpha(.78))
				}
				n.Spacer(c).Grow(1)
				if details.Model != "" {
					n.Text(c, details.Model).FontSize(10.5).FixedLineHeight(16).TextColor(t.TextMuted).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
				}
			})
		}
	})
}
