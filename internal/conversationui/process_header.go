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
	Canvas   s.Color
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
		if (item.Status == "live" || p.Flying(item.ID)) && status != nil {
			// A turn may have several summaries separated by user input.
			live := func() {
				n.Row().Style(indicatorBaselineRow, s.NoShrink(true)).DrawOver(func(_ *n.Painter, r n.Rect) {
					if r.H <= 0 {
						return
					}
					p.paintedHeader, p.paintedWidth = item.ID, r.W
					// The tool count travels with the indicator, but never occupies
					// space in the heading. Measure both on the same painted frame.
					if p.Flying(item.ID) {
						m := p.motion
						if label := m.flight.prefix.Peek(); label != "" {
							v := m.position(m.progress.Peek())
							sw, gap, _, _ := IndicatorPrefixRevealCurves(style.Measure(label, style.Font), ActivityGap, v)
							p.paintedWidth -= sw + gap
						}
					}
				}).Children(func() { status(&p.completion) })
			}
			if p.Flying(item.ID) {
				p.disclosureStatus(style, live, chevron)
			} else {
				live()
			}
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

// ExpandedIndicator records the painted origin before closing. While opening,
// reserve the real destination without painting a second dot inside ListReveal.
func (p *ProcessState) ExpandedIndicator(line n.Element, top float32, key, prefix string) {
	if p.LiveHeader == "" || p.Live != "" {
		return
	}
	if p.Flying(p.LiveHeader) {
		m := p.motion
		m.flight.destination = func() float32 { return line.LayoutBounds().Y + top }
		m.flight.prefix.Set(prefix)
		p.expandedOwner = key
		u := m.clock()
		line.Style(s.Invisible(func() bool { return u() < 1 }))
	}
	line.Draw(func(_ *n.Painter, _ n.Rect) {
		p.expandedY, p.expandedOwner, p.expandedPrefix = line.Bounds().Y+top, key, prefix
	})
}

// A standalone compacting or thinking row can also own the turn.
func (p *ProcessState) StandaloneIndicator(line n.Element, top float32, key string, owner IndicatorOwner) {
	if p.RetiringIndicator(key) {
		line.Style(s.Invisible(true))
	} else if owner.Key == key && (owner.Kind == IndicatorOwnerCompaction || owner.Kind == IndicatorOwnerEmptyReasoning) {
		p.ExpandedIndicator(line, top, key, "")
	}
}

// ToolPrefix slides only the additional tool count between the dot and the
// caption. The elapsed clock stays attached to the unchanged caption.
func (p *ProcessState) ToolPrefix(style ProcessLineStyle) {
	m := p.motion
	if !p.Flying(p.LiveHeader) {
		return
	}
	clock := m.clock()
	n.DynamicOn(m.flight.prefix.Get, func(prefix string) {
		if prefix == "" {
			return
		}
		w := style.Measure(prefix, style.Font)
		box, gap := IndicatorPrefixRevealBox("process-prefix", style.Height, w, ActivityGap, func() float32 {
			return m.position(clock())
		}, func(alpha, x func() float32) {
			n.Text(prefix).Style(style.summaryText(), s.MinWidth(w+1), s.Opacity(alpha), s.X(x))
		})
		box.Style(s.MarginEnd(func() float32 { return gap() - ActivityGap }))
	})
}

func (p *ProcessState) disclosureStatus(style ProcessLineStyle, live func(), chevron func(func() float32)) {
	const title = "收起过程"
	m := p.motion
	f := m.flight
	clock := m.clock()
	titleWidth := style.Measure(title, style.Font)
	// Reserve the heading independently of the moving line. Its Size reader
	// would be zero on mount and one frame behind during a prefix reveal.
	curves := n.NewMemo(func() crossfadeCurves {
		v := m.position(clock())
		// As the indicator clears the heading, bring in the title with
		// the chevron. Reversing the disclosure retraces the same curve.
		width := p.paintedWidth + (titleWidth-p.paintedWidth)*smoothstep(.25, 1, v)
		return crossfadeCurves{width: width, inAlpha: IndicatorChevronOpacity(v)}
	})
	slot := n.Column().Style(s.NoShrink(true), s.Height(style.Height),
		s.Width(func() s.Length { return s.Px(curves.Get().width) }))
	slot.Children(func() {
		line := n.Row().Style(indicatorBaselineRow, s.NoShrink(true), s.AlignSelf(s.Start))
		line.TransformFunc(func(r n.Rect) s.Transform {
			u := n.Untrack(clock)
			// The heading moves with the list. Measure the pre-click separation
			// once, so the list's own reveal isn't counted as a second scroll.
			origin, target := f.originY, f.headerY
			if m.to == 1 {
				if f.destination == nil {
					return s.Transform{}
				}
				target = f.destination()
				if target <= 0 || !m.fromEnd && f.prefix.Peek() != "" && f.edge.Valid() {
					// Follow the visible edge until the last tool row is laid out.
					head, edge := f.header.LayoutBounds(), f.edge.LayoutBounds()
					if edge.Y <= 0 {
						return s.Transform{}
					}
					inset := head.Y + head.H - r.Y
					trailing := style.Height + ActivityDetailGap/2
					dy := edge.Y - r.Y - inset + (inset-trailing)*m.position(u)
					p.expandedPrefix = f.prefix.Peek()
					p.expandedY = r.Y + dy
					return s.Transform{Y: dy}
				}
				origin = r.Y
				if m.fromEnd || m.from > 0 {
					origin = f.originY
				}
			}
			_, dy, _ := IndicatorGlideOffset(origin, 0, 0, 0, target, 0, 0, u)
			if m.to == 1 {
				dy += target - r.Y
			}

			p.expandedY, p.expandedPrefix = r.Y+dy, m.flight.prefix.Peek()
			return s.Transform{Y: dy}
		})
		// Keep crossing text behind the moving baseline, without covering
		// the summary still sitting on the heading.
		line.Draw(func(painter *n.Painter, r n.Rect) {
			box, head := line.Bounds(), f.header.Bounds()
			top := max(slot.Bounds().Y+style.Height-box.Y, -ActivityGap/2)
			if top < r.H {
				width := max(r.W, head.W-2*(box.X-head.X))
				bottom := r.H + ActivityGap/2
				if f.edge.Valid() {
					// Even a trailing reveal can outlast bottom scrolling as the
					// body shrinks. Cover its actual edge, including one device
					// pixel for the independently snapped fill and list clip.
					bottom = max(bottom, f.edge.LayoutBounds().Y-box.Y+1/painter.Scale())
				}
				painter.Fill(n.Rect{X: r.X, Y: r.Y + top, W: width, H: bottom - top}, style.Canvas, 0)
			}
		})
		n.Watch(clock, func(_, _ float32) { line.Repaint() })
		line.Children(func() {
			live()
			n.Show(func() bool { return f.prefix.Get() != "" }, func() {
				n.Row().Style(indicatorBaselineRow, s.MarginStart(ActivityGap),
					s.MarginEnd(-ActivityGap-ActivityChevronSize),
					n.LiveOpacity(func() float32 { return IndicatorChevronOpacity(m.position(clock())) }),
				).Children(func() { chevron(func() float32 { return -90 }) })
			})
		})
		n.Show(func() bool { return curves.Get().inAlpha > 0 }, func() {
			n.Text(title).Style(style.summaryText(), indicatorAbsoluteTL, n.LiveOpacity(func() float32 { return curves.Get().inAlpha })).AccessHidden(true)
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
		clock := m.clock()
		return func() float32 { return 90 * (m.position(clock()) - 1) }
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
