package conversationui

import (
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
	entrance := p.headerEntrance(item.ID)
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
		n.Row().Style(indicatorBaselineRow, s.MinWidth(0), s.Shrink(1), entrance).Children(func() {
			style.summarySlot(summary)
			chevron(angle)
		})
	})
}

// headerEntrance is consumed only once. History, remounts after scrolling and
// switches between display modes already have a settled summary.
func (p *ProcessState) headerEntrance(key string) s.Attr {
	if key != p.arrival {
		return s.Of()
	}
	p.arrival = ""
	c := n.Current()
	if c.Now().Sub(p.arrivedAt) >= ProcessDuration || n.Untrack(c.Preferences).ReduceMotion {
		return s.Of()
	}
	alpha := n.NewAnimated(0, n.Animation{Duration: ProcessDuration, Ease: n.EaseOut})
	alpha.Set(1)
	return n.LiveOpacity(alpha.Get)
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

// summarySlot uses the indicator's caption slot to crossfade changes and
// move the chevron. Its width includes the divider and both following gaps.
func (style ProcessLineStyle) summarySlot(read func() string) {
	font, lineHeight, ink, measure := style.Font, style.Height, style.Ink, style.Measure
	const gap = ActivityGap
	const divider = 1
	IndicatorAnimatedLabelSlot(lineHeight, func() (string, float32) {
		name := read()
		if name == "" {
			return "", 0
		}
		return name, divider + 2*gap + measure(name, font)
	}, ProcessDuration, true, func(r IndicatorLabelSlotRender) {
		if r.Label == "" {
			return
		}
		n.Row().Style(s.Align(s.Baseline), s.Gap(gap), s.Padding(0, gap, 0, 0), s.MinWidth(0), s.Shrink(1), r.Transition).Children(func() {
			n.Box().Style(s.Width(divider), s.NoShrink(true), s.Height(11), s.AlignSelf(s.Center), s.Background(s.Palette.Border))
			n.Text(r.Label).Style(s.FontSize(font.Size), s.FixedLineHeight(lineHeight), s.SingleLine(true), s.MinWidth(0), s.Shrink(1), s.Ellipsis("…"), s.TextColor(ink))
		})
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
