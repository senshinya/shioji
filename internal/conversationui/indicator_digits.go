package conversationui

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const indicatorRollDuration = 240 * time.Millisecond

// IndicatorCount belongs to a tool group, outside the virtual row. Rebuilding
// a heading during a disclosure must neither skip nor restart a count change.
type IndicatorCount struct {
	current, previous string
	changed           time.Time
}

func (count *IndicatorCount) Observe(label string, now time.Time) {
	if count.current != label {
		count.previous, count.current = count.current, label
		count.changed = now
	}
}

func (count IndicatorCount) moving(now time.Time) bool {
	return count.previous != "" && now.Sub(count.changed) < indicatorRollDuration
}

// Render uses the ordinary label at rest, including its native hover styling.
func (count IndicatorCount) Render(style IndicatorNumberStyle, resting func()) {
	c := ui.Current()
	if !count.moving(c.Now()) || ui.Untrack(c.Preferences).ReduceMotion {
		resting()
		return
	}
	done := ui.NewSignal(false)
	cancel := c.After(count.changed.Add(indicatorRollDuration).Sub(c.Now()), func() { done.Set(true) })
	ui.OnCleanup(cancel)
	ui.DynamicOn(done.Get, func(finished bool) {
		if finished {
			resting()
			return
		}
		style.Label = count.current
		indicatorNumber(count, style)
	})
}

type numberInk struct {
	text   string
	glyphs []ui.Glyph
	width  float32
}

func shapeNumber(text string, font ui.Font) numberInk {
	g := ui.Shape(text, font)
	var w float32
	if len(g) > 0 {
		last := g[len(g)-1]
		w = last.X + last.Advance
	}
	return numberInk{text, g, w}
}

// Match from the right within each space-separated field. In "1 分 9 秒"
// becoming "1 分 10 秒" the minute must stay put, as must the tens in 12 → 13.
func numberMatches(old, next string) []int {
	a, b := []rune(old), []rune(next)
	matches := make([]int, len(b))
	i := len(a) - 1
	for j := len(b) - 1; j >= 0; j-- {
		matches[j] = -1
		if b[j] == ' ' {
			for i >= 0 && a[i] != ' ' {
				i--
			}
		} else if i >= 0 && a[i] == ' ' {
			continue
		}
		if i >= 0 {
			if a[i] == b[j] {
				matches[j] = i
			}
			i--
		}
	}
	return matches
}

type numberRoll struct {
	from, to numberInk
	start    time.Time
	// For each new glyph, the old position if retained. Only changed
	// glyphs roll. Retained glyphs follow horizontal width changes.
	retained []int
	outgoing []ui.Glyph
}

func newNumberRoll(from, to numberInk, start time.Time) numberRoll {
	r := numberRoll{from: from, to: to, start: start}
	if len(from.glyphs) == 0 {
		return r
	}
	matches := numberMatches(from.text, to.text)
	k := 0
	for _, g := range to.glyphs {
		idx := -1
		if old := matches[g.Cluster]; old >= 0 {
			for k < len(from.glyphs) && from.glyphs[k].Cluster < old {
				r.outgoing = append(r.outgoing, from.glyphs[k])
				k++
			}
			if k < len(from.glyphs) && from.glyphs[k].Cluster == old {
				idx = k
				k++
			}
		}
		r.retained = append(r.retained, idx)
	}
	r.outgoing = append(r.outgoing, from.glyphs[k:]...)
	return r
}

func (r *numberRoll) progress(now time.Time) float32 {
	if len(r.from.glyphs) == 0 {
		return 1
	}
	t := max(0, min(1, float32(now.Sub(r.start))/float32(indicatorRollDuration)))
	return t * t * (3 - 2*t)
}

// Make room before the incoming digits reach the baseline, and release
// space after the outgoing ones leave. Both runs track the trailing unit.
func (r *numberRoll) widthProgress(u float32) float32 {
	if r.to.width > r.from.width {
		return 1 - (1-u)*(1-u)*(1-u)
	}
	return u * u * u
}

func (r *numberRoll) paint(p *ui.Painter, box ui.Rect, style IndicatorNumberStyle) {
	x, y := box.X+style.Inset, box.Y+style.Metrics.Ascent
	draw := func(g []ui.Glyph, dx, dy, alpha float32) {
		if len(g) == 0 || alpha <= 0 {
			return
		}
		ink := style.Ink.Alpha(alpha)
		if style.Paint != nil {
			style.Paint(p, g, x+dx, y+dy, ink)
		} else {
			p.Glyphs(g, x+dx, y+dy, ink)
		}
	}
	u := r.progress(p.Now())
	if u >= 1 || p.ReduceMotion() {
		draw(r.to.glyphs, 0, 0, 1)
		return
	}
	p.AnimationFrameRate(60)
	travel := style.Font.Size
	w := r.widthProgress(u)
	delta := r.to.width - r.from.width
	p.Clip(box, 0, func() {
		draw(r.outgoing, min(0, delta)*w, -travel*u, 1-u)
		for i, old := range r.retained {
			g := r.to.glyphs[i : i+1]
			if old < 0 {
				draw(g, -max(0, delta)*(1-w), travel*(1-u), u)
			} else {
				draw(g, (r.from.glyphs[old].X-g[0].X)*(1-w), 0, 1)
			}
		}
	})
}

// Only changing digit counts need layout frames. Equal-width ticks animate
// entirely in the painter. The clock owns a single next-second timer.
func indicatorNumber(count IndicatorCount, style IndicatorNumberStyle) (ui.Element, float32, func(IndicatorCount)) {
	c := ui.Current()
	font := style.Font
	var roll numberRoll
	var box ui.Element
	reserved := float32(0)
	if style.ReservedText != "" {
		reserved = ui.ShapeText(style.ReservedText, fontStyleAttr(font), 0).Width
	}
	var width *ui.Signal[float32]
	updateWidth := func(now time.Time) bool {
		u := roll.progress(now)
		if reserved > 0 || ui.Untrack(c.Preferences).ReduceMotion || roll.from.width == roll.to.width {
			u = 1
		}
		w := roll.from.width + (roll.to.width-roll.from.width)*roll.widthProgress(u)
		if reserved > 0 {
			w = reserved
		}
		if width == nil {
			width = ui.NewSignal(w + style.Inset)
		} else {
			width.Set(w + style.Inset)
		}
		return u < 1
	}
	var loop *ui.FrameLoop
	ui.OnCleanup(func() {
		if loop != nil {
			loop.Stop()
		}
	})
	set := func(change IndicatorCount) {
		from := numberInk{}
		if change.moving(c.Now()) && !ui.Untrack(c.Preferences).ReduceMotion {
			from = roll.to
			if from.text != change.previous {
				from = shapeNumber(change.previous, font)
			}
		}
		roll = newNumberRoll(from, shapeNumber(change.current, font), change.changed)
		if updateWidth(c.Now()) {
			if loop == nil {
				loop = ui.OnFrame(func(f ui.Frame) bool { return updateWidth(f.Now) })
			} else {
				loop.Start()
			}
		}
	}
	set(count)
	metrics := style.Metrics
	el := ui.RichText(func() {
		ui.Box().Ref(&box).Style(s.Width(width), s.Height(metrics.Ascent+metrics.Descent), s.BaselineShift(-metrics.Descent)).Draw(func(p *ui.Painter, r ui.Rect) {
			if style.Place != nil {
				offset := style.Place()
				r.X += offset.X
				r.Y += offset.Y
			}
			roll.paint(p, r, style)
		})
	}).Style(fontStyleAttr(font), s.FixedLineHeight(metrics.LineHeight), s.TextColor(style.Ink), s.SingleLine(true), s.NoShrink(true))
	if style.Label != "" {
		el.Label(style.Label)
	}
	return el, max(reserved, roll.to.width) + style.Inset, func(change IndicatorCount) {
		set(change)
		box.Repaint()
	}
}
