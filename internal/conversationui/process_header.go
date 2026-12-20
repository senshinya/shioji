package conversationui

import (
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/domain"
)

type ProcessLineStyle struct {
	Font     n.Font
	Height   float32
	Ink      s.Color
	Measure  func(string, n.Font) float32
	Outgoing func(caption, elapsed string, alpha float32)
}

// HeaderLine leaves the running indicator in place. Only the new suffix
// enters when a process row takes over the ordinary reply footer.
func (p *ProcessState) HeaderLine(item domain.Item, completed bool, style ProcessLineStyle, summary func() string, status func(*ReplyHandoff), chevron func(func() float32)) {
	block := p.blocks[item.ID]
	arrival := processHandoff(block.arrivedAt)
	entrance := n.LiveOpacity(func() float32 { return IndicatorChevronOpacity(arrival()) })
	angle := p.chevronAngle(item.ID, item.Status == "open")
	n.Row().Style(indicatorBaselineRow, s.Gap(ActivityGap), s.MinWidth(0)).Children(func() {
		if item.Status == "live" && status != nil {
			// A turn may have several summaries separated by user input.
			n.Row().Style(indicatorBaselineRow, s.NoShrink(true)).DrawOver(func(_ *n.Painter, r n.Rect) {
				if r.H > 0 {
					p.paintedHeader, p.paintedWidth = item.ID, r.W
				}
			}).Children(func() { status(&p.completion) })
		} else {
			p.processTitle(item, completed, entrance, style)
		}
		n.Row().Style(indicatorBaselineRow, s.MinWidth(0), s.Shrink(1)).Children(func() {
			n.DynamicOn(summary, func(string) {
				style.summarySlot(p.blocks[item.ID].summary)
			})
			n.Row().Style(indicatorBaselineRow, s.NoShrink(true), entrance).Children(func() { chevron(angle) })
		})
	})
}

// ClosingLine decorates the returning footer for one indicator handoff.
func (p *ProcessState) ClosingLine(turn string, style ProcessLineStyle, status, chevron func()) bool {
	exit := p.exit
	if exit == nil || exit.turn != turn || n.Current().Now().Sub(exit.start) >= IndicatorHandoffDuration {
		return false
	}
	u := processHandoff(exit.start)
	width := float32(ActivityChevronSize)
	if exit.summary != nil && exit.summary.name != "" {
		width += 1 + 2*ActivityGap + style.Measure(exit.summary.name, style.Font)
	}
	n.Row().Style(indicatorBaselineRow, s.Gap(ActivityGap), s.MinWidth(0)).Children(func() {
		n.Row().Style(indicatorBaselineRow, s.NoShrink(true)).Children(status)
		n.Show(func() bool { return u() < 1 }, func() {
			IndicatorExitTailBox("process-exit", style.Height, width, 0, u, false, func(func() float32) {
				style.summarySlot(exit.summary)
				chevron()
			}, nil).Style(s.NoShrink(false), s.MinWidth(0), s.Shrink(1)).IgnoreInput(true).AccessHidden(true)
		})
	})
	return true
}

// Keep the original handoff clock across virtual row remounts.
func processHandoff(start time.Time) func() float32 {
	h := IndicatorHandoff{Label: &IndicatorLabelCrossfade{Started: start, Duration: IndicatorHandoffDuration}}
	if !h.Active(n.Current().Now(), false) {
		return func() float32 { return 1 }
	}
	u, _ := h.ProgressSignals()
	return u
}

// The disclosure glyph follows the same progress as the body, including
// reversals before a previous disclosure has settled.
func (p *ProcessState) chevronAngle(key string, open bool) func() float32 {
	if m := p.motion; m != nil && m.key == key && m.receipt == "" {
		if m.angle == nil {
			u, _ := m.sample(n.Current().Now())
			m.angle = n.NewSignal(90 * (u - 1))
		}
		return m.angle.Get
	}
	if open {
		return func() float32 { return 0 }
	}
	return func() float32 { return -90 }
}

func (style ProcessLineStyle) summarySlot(summary *processSummary) {
	if summary == nil {
		return
	}
	visible := summary.name != ""
	u := processHandoff(summary.visibilityChanged)
	n.Show(func() bool { return visible || u() < 1 }, func() {
		// Keep the separator fixed while individual categories come and go.
		divider := n.NewMemo(func() prefixRevealCurves {
			w, gap, _, alpha := IndicatorPrefixRevealCurves(1, ActivityGap, u())
			if !visible {
				w, gap, alpha = 1-w, ActivityGap-gap, 1-alpha
			}
			return prefixRevealCurves{slotW: w, leadGap: gap, alpha: alpha}
		})
		n.Box().Style(s.Width(func() s.Length { return s.Px(divider.Get().slotW) }), s.NoShrink(true), s.Height(11), s.AlignSelf(s.Center), s.Background(s.Palette.Border),
			s.MarginEnd(func() float32 { return divider.Get().leadGap }), n.LiveOpacity(func() float32 { return divider.Get().alpha }))
		// A settled summary is one native line. Narrow windows get a
		// single trailing ellipsis instead of truncating every category.
		resting := func() {
			if visible {
				n.Text(summary.name).Style(style.summaryText(), s.MarginEnd(ActivityGap), s.MinWidth(0), s.Shrink(1), s.Ellipsis("…"))
			}
		}
		c := n.Current()
		remaining := summary.settleAt.Sub(c.Now())
		if remaining <= 0 || n.Untrack(c.Preferences).ReduceMotion {
			resting()
			return
		}
		done := n.NewSignal(false)
		n.OnCleanup(c.After(remaining, func() { done.Set(true) }))
		n.DynamicOn(done.Get, func(settled bool) {
			if settled {
				resting()
				return
			}
			n.Row().Label(summary.name).Style(indicatorBaselineRow, s.MinWidth(0), s.Shrink(1), s.Overflow(s.ClipX)).Children(func() {
				// Match the exact advance of the spaces in the settled line.
				// Rounding each gap separately shifts the last count and arrow.
				gap := shapeNumber(processStatSeparator, style.Font).width
				var pending *processStat
				for i := range summary.groups {
					g := &summary.groups[i]
					if g.count.current == "" && (g.count.previous == "" || c.Now().Sub(g.count.changed) >= IndicatorHandoffDuration) {
						continue
					}
					if pending != nil {
						style.summaryGroup(*pending, gap)
					}
					pending = g
				}
				if pending != nil {
					style.summaryGroup(*pending, ActivityGap)
				}
			})
		})
	})
}

func (style ProcessLineStyle) summaryText() s.Attr {
	return s.Of(fontStyleAttr(style.Font), s.FixedLineHeight(style.Height), s.SingleLine(true), s.TextColor(style.Ink))
}

func (style ProcessLineStyle) summaryGroup(group processStat, gap float32) {
	count := group.count
	label, start := count.current, group.appeared
	leaving := label == ""
	if leaving {
		label, start = count.previous, count.changed
	}
	content := func() {
		n.Row().Style(indicatorBaselineRow, s.NoShrink(true), s.Padding(0, gap, 0, 0)).Children(func() {
			resting := func() { n.Text(label).Style(style.summaryText(), s.NoShrink(true)) }
			if leaving || !count.moving(n.Current().Now()) {
				resting()
				return
			}
			m := n.ShapeText("国", fontStyleAttr(style.Font), 0).Lines[0]
			count.Render(IndicatorNumberStyle{Font: style.Font, Ink: style.Ink, Metrics: IndicatorMetrics{Ascent: m.Ascent, Descent: m.Descent, LineHeight: style.Height}}, resting)
		})
	}
	if !leaving && n.Current().Now().Sub(start) >= IndicatorHandoffDuration {
		content()
		return
	}
	u := processHandoff(start)
	w := style.Measure(label, style.Font) + gap
	if leaving {
		IndicatorExitTailBox(label, style.Height, w, 0, u, false, func(func() float32) { content() }, nil).IgnoreInput(true).AccessHidden(true)
		return
	}
	IndicatorPrefixRevealBox(label, style.Height, w, 0, u, func(alpha, x func() float32) {
		n.Row().Style(indicatorBaselineRow, s.MinWidth(w), s.Opacity(alpha), s.X(x)).Children(content)
	})
}

func (p *ProcessState) processTitle(item domain.Item, completed bool, entrance s.Attr, style ProcessLineStyle) {
	font, height, ink := style.Font, style.Height, style.Ink
	title := func() {
		n.Text(item.Text).Style(entrance, s.FontSize(font.Size), s.FixedLineHeight(height), s.SingleLine(true), s.NoShrink(true), s.TextColor(ink))
	}
	if p.paintedHeader != item.ID {
		title()
		return
	}
	p.paintedHeader = ""
	h, elapsed, ok := p.completion.take(item.TurnID)
	if !completed || !ok {
		title()
		return
	}
	u := n.NewAnimated(0, n.Animation{Duration: ReplyHandoffDuration, Ease: n.Linear})
	u.Set(1)
	IndicatorCrossfadeBox(height, p.paintedWidth, style.Measure(item.Text, font), u.Get, title, func(alpha func() float32) {
		n.Row().Style(indicatorAbsoluteTL, indicatorBaselineRow, s.Gap(ActivityGap), n.LiveOpacity(alpha)).
			IgnoreInput(true).AccessHidden(true).Children(func() { style.Outgoing(h.caption, elapsed, h.dotAlpha) })
	})
}
