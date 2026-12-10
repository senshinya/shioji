package main

import (
	"time"

	"github.com/egoist/mygo/ui"

	"shioji/internal/conversationui"
)

type mobileIndicatorSnapshot struct {
	dot    ui.Point
	label  string
	prefix float32
	valid  bool
}

// One track belongs to the current turn. Keep the last painted origin so a
// virtualized row can take over even when the previous row was removed.
type mobileIndicatorMotion struct {
	turn, owner string
	painted     mobileIndicatorSnapshot
	handoff     *conversationui.IndicatorHandoff
}

func (m *mobileIndicatorMotion) selectOwner(c *ui.Context, turn, owner string, animate bool) {
	if turn == "" || owner == "" || m.turn != turn || !animate || c.Preferences().ReduceMotion {
		*m = mobileIndicatorMotion{turn: turn, owner: owner}
		return
	}
	if m.owner != owner {
		m.handoff = nil
		if m.painted.valid {
			m.handoff = &conversationui.IndicatorHandoff{
				Label: m.painted.label, Origin: m.painted.dot, Prefix: m.painted.prefix,
				At: c.Now(), Duration: conversationui.IndicatorHandoffDuration,
			}
		}
		m.painted, m.owner = mobileIndicatorSnapshot{}, owner
	}
	if m.handoff != nil {
		if m.handoff.Fraction(c.Now(), false) >= 1 {
			m.handoff = nil
		} else {
			c.AnimationFrame()
		}
	}
}

type mobileIndicatorFrame struct {
	track              *mobileIndicatorMotion
	owner              string
	label              string
	prefix             float32
	from               mobileIndicatorSnapshot
	u, geometryU       float32
	now, startedAt     time.Time
	delta              ui.Point
	disclosure         float32
	disclosureFromEnd  bool
	headingY, lineY    float32
	headingKnown       bool
	riding             bool
	interpolatedPrefix bool
}

func (m *mobileIndicatorMotion) frame(c *ui.Context, owner, label string, prefix float32) *mobileIndicatorFrame {
	if m == nil || m.owner != owner {
		return nil
	}
	f := &mobileIndicatorFrame{track: m, owner: owner, label: label, prefix: prefix, u: 1, geometryU: 1, now: c.Now()}
	if h := m.handoff; h != nil {
		f.u = h.Fraction(c.Now(), false)
		f.startedAt = h.At
		f.from = mobileIndicatorSnapshot{label: h.Label, dot: h.Origin, prefix: h.Prefix, valid: true}
	}
	return f
}

func (f *mobileIndicatorFrame) paintDot(bounds ui.Rect) ui.Rect {
	if f == nil {
		return bounds
	}
	lift := float32(0)
	if f.headingKnown {
		lift = conversationui.IndicatorDisclosureLift(f.lineY-f.headingY, f.disclosure, f.disclosureFromEnd)
	}
	target := ui.Point{X: bounds.X, Y: bounds.Y + lift}
	f.geometryU = f.u
	if f.u < 1 && (f.from.dot.Y-target.Y > 1 || target.Y-f.from.dot.Y > 1) {
		f.geometryU = conversationui.IndicatorFraction(f.now, f.startedAt, conversationui.IndicatorGlideDuration, false)
	}
	f.delta = conversationui.IndicatorGlideOffset(f.from.dot, target, f.geometryU)
	f.delta.Y += lift
	bounds.X += f.delta.X
	bounds.Y += f.delta.Y
	if f.track != nil && f.track.owner == f.owner {
		label := f.label
		if f.u < .35 && f.from.label != "" {
			label = f.from.label
		}
		f.track.painted = mobileIndicatorSnapshot{dot: ui.Point{X: bounds.X, Y: bounds.Y}, label: label, prefix: f.prefix + f.prefixShift(), valid: true}
	}
	return bounds
}

func (f *mobileIndicatorFrame) prefixShift() float32 {
	if f.interpolatedPrefix {
		return 0
	}
	return (f.from.prefix - f.prefix) * (1 - ui.EaseOut(f.geometryU))
}

func (f *mobileIndicatorFrame) suspended() bool {
	return f != nil && f.u < 1
}

func mobileIndicatorSweep(c *ui.Context, row ui.Element, started time.Time, weight float32, moving bool) *mobileToolSweep {
	gain := conversationui.IndicatorSweepGain(c, row, weight, moving)
	if gain <= 0 {
		return nil
	}
	sweep := newMobileToolSweep(c, row, started)
	sweep.strength = gain
	return sweep
}

func mobileIndicatorCaption(c *ui.Context, label string, sweep *mobileToolSweep, f *mobileIndicatorFrame) bool {
	font := mobileStatusFont(c, mobileToolTextSize)
	origin := ""
	if f != nil {
		origin = f.from.label
	}
	return conversationui.StatusCaption(c, label, origin, font, mobileStatusLineHeight(font), mobileToolSummaryGap, func(text *ui.Context, value string, width float32) ui.Element {
		ink := palette(text).secondary
		glyphs := ui.Shape(value, font)
		return mobileInlineText(text, value, font, width, func(p *ui.Painter, r ui.Rect, baseline float32) {
			sweep.text(p, glyphs, r.X, baseline, ink)
		})
	})
}

func mobileIndicatorDot(c *ui.Context, title string, font ui.Font, phase time.Time, sweep *mobileToolSweep, f *mobileIndicatorFrame) ui.Element {
	m := inlineGlyphReference(title, font)
	return conversationui.IndicatorDot(c, font, conversationui.IndicatorMetrics{Ascent: m.ascent, Descent: m.descent, LineHeight: mobileStatusLineHeight(font)},
		transcriptGlyphSlot, 6, m.center, palette(c).active, true, phase, f.paintDot, sweep.color).PassThrough()
}

// During a handoff the clock and caption use the same translated baseline as
// the dot. The clock's natural width and opacity stay independent of the label.
func mobileIndicatorTextSweep(sweep *mobileToolSweep, f *mobileIndicatorFrame) *mobileToolSweep {
	if f == nil || !f.suspended() && !f.riding {
		return sweep
	}
	return &mobileToolSweep{indicator: f}
}

func mobileIndicatorExtent(c *ui.Context, label string, started *time.Time, font ui.Font) float32 {
	width, _ := ui.ShapeText(label, font, 0).Size()
	if started != nil && !started.IsZero() {
		font.Features = "tnum"
		clockWidth, _ := ui.ShapeText(conversationui.IndicatorElapsedLabel(c.Now().Sub(*started)), font, 0).Size()
		width += mobileToolSummaryGap + clockWidth
	}
	return width
}
