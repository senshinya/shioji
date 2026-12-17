//go:build ios || android

package main

import (
	"math"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"shioji/internal/conversationui"
)

type mobileToolSweep struct {
	row              ui.Element
	started          time.Time
	highlight, green style.Color
	strength         float32
}

var (
	mobileSweepMask = style.RGB(255, 255, 255)
	// Only the running indicators use the desktop clock and dot colors.
	mobileIndicatorTime      = style.LightDark(style.Hex("#666666"), style.Hex("#ababab"))
	mobileIndicatorGreen     = style.LightDark(style.Hex("#138a43"), style.Hex("#32d769"))
	mobileIndicatorHighlight = style.LightDark(style.Hex("#1c1c1c"), style.Hex("#e9e9e9"))
)

// Tint the native text's alpha mask so line wrapping, ellipsis and baseline
// remain under native layout. iOS uses tinted bitmap slices for this effect.
type mobileTextSweepEffect struct {
	started         time.Time
	rest, highlight style.Color
}

func (mobileTextSweepEffect) EffectMargin() ui.Point { return ui.Point{} }

func (s mobileTextSweepEffect) PaintEffect(p *ui.Painter, box ui.Rect, content *ui.Bitmap, inset ui.Point) {
	if !mobileAppBackgrounded.Load() {
		p.AnimationFrameRate(60)
	}
	if box.W <= 0 || box.H <= 0 {
		return
	}
	w, h := content.Size()
	if w <= 0 || h <= 0 {
		return
	}
	scale := p.Scale()
	originX, originY := box.X-inset.X/scale, box.Y-inset.Y/scale
	center, width := mobileSweepBand(box.W, p.Now().Sub(s.started))
	left := max(0, min(w, int(inset.X+(center-width)*scale)))
	right := max(left, min(w, int(math.Ceil(float64(inset.X+(center+width)*scale)))))
	draw := func(first, end int, tint style.Color) {
		if first == end {
			return
		}
		p.ImageRegion(content,
			ui.Rect{X: float32(first), W: float32(end - first), H: float32(h)},
			ui.Rect{X: originX + float32(first)/scale, Y: originY, W: float32(end-first) / scale, H: float32(h) / scale},
			ui.ImageOptions{Tint: tint})
	}
	draw(0, left, s.rest)
	step := max(1, int(3*scale))
	for first := left; first < right; first += step {
		end := min(first+step, right)
		mid := (float32(first+end)/2 - inset.X) / scale
		draw(first, end, mobileSweepColor(s.rest, s.highlight, center, width, mid))
	}
	draw(right, w, s.rest)
}

// The caller paints affected text white to supply the mask's alpha.
func mobileTextSweep(target ui.Element, phase ...time.Time) bool {
	c := ui.Current()
	if ui.Untrack(c.Preferences).ReduceMotion {
		return false
	}
	started := c.Now()
	if len(phase) != 0 && !phase[0].IsZero() {
		started = phase[0]
	}
	p := palette()
	target.Effect(mobileTextSweepEffect{started: started, rest: p.secondary, highlight: p.ink})
	return true
}

func mobileShimmeredText(text ui.Element, phase ...time.Time) {
	if mobileTextSweep(text, phase...) {
		text.Style(style.TextColor(mobileSweepMask))
	}
}

func newMobileToolSweep(row ui.Element, started time.Time) *mobileToolSweep {
	c := ui.Current()
	if ui.Untrack(c.Preferences).ReduceMotion {
		return nil
	}
	green := style.LightDark(style.RGB(1, 107, 59), style.RGB(114, 255, 165))
	return &mobileToolSweep{row: row, started: started, highlight: mobileIndicatorHighlight, green: green, strength: 1}
}

// Use the same continuous band as the Mac status row. Paint the shaped
// glyphs directly so the iOS renderer does not need an offscreen effect layer.
func (s *mobileToolSweep) band(p *ui.Painter) (center, width float32) {
	if !s.row.Valid() {
		return 0, 0
	}
	if !mobileAppBackgrounded.Load() {
		p.AnimationFrameRate(60)
	}
	row := s.row.LayoutBounds()
	if row.W <= 0 {
		return 0, 0
	}
	center, width = mobileSweepBand(row.W, p.Now().Sub(s.started))
	return row.X + center, width
}

func mobileSweepBand(rowWidth float32, elapsed time.Duration) (center, width float32) {
	width = max(22, rowWidth*0.23)
	progress := float32(math.Mod(elapsed.Seconds()/2.2, 1))
	return progress*(rowWidth+2*width) - width, width
}

func mobileSweepColor(ink, highlight style.Color, center, width, x float32) style.Color {
	strength := max(0, 1-float32(math.Abs(float64(x-center)))/width)
	strength = strength * strength * (3 - 2*strength)
	return ink.Mix(highlight, strength)
}

func (s *mobileToolSweep) color(p *ui.Painter, r ui.Rect, ink style.Color) style.Color {
	if s == nil || s.strength <= 0 {
		return ink
	}
	center, width := s.band(p)
	if width <= 0 {
		return ink
	}
	// Mix concrete colors. Each distinct LightDark mix otherwise uses a
	// palette slot, then falls back to light colors when the table fills.
	ink = p.Theme().Resolve(ink)
	highlight := s.highlight
	if int(ink.G) > int(max(ink.R, ink.B))+20 {
		highlight = s.green
	}
	highlight = p.Theme().Resolve(highlight)
	return ink.Mix(mobileSweepColor(ink, highlight, center, width, r.X+r.W/2), s.strength)
}

func (s *mobileToolSweep) text(p *ui.Painter, glyphs []ui.Glyph, x, baseline float32, ink style.Color) {
	if s == nil || s.strength <= 0 {
		p.Glyphs(glyphs, x, baseline, ink)
		return
	}
	center, width := s.band(p)
	if width <= 0 {
		p.Glyphs(glyphs, x, baseline, ink)
		return
	}
	// Keep contiguous dim glyphs together and shade the moving band per
	// glyph. Shaping and font fallback are still shared with layout.
	ink = p.Theme().Resolve(ink)
	highlight := p.Theme().Resolve(s.highlight).Alpha(float32(ink.A) / 255)
	start := 0
	for i, glyph := range glyphs {
		mid := x + glyph.X + glyph.Advance/2
		if mid <= center-width || mid >= center+width {
			continue
		}
		p.Glyphs(glyphs[start:i], x, baseline, ink)
		p.Glyphs(glyphs[i:i+1], x, baseline, ink.Mix(mobileSweepColor(ink, highlight, center, width, mid), s.strength))
		start = i + 1
	}
	p.Glyphs(glyphs[start:], x, baseline, ink)
}

func mobileStatusFont(size float32) ui.Font {
	c := ui.Current()
	return ui.Font{Family: ui.Untrack(c.Theme).Font, Size: size * ui.Untrack(c.Preferences).TextScale}
}

func mobileStatusLineHeight(font ui.Font) float32 {
	const line = conversationui.ActivityLineHeight
	return max(line, line*font.Size/captionTextSize)
}

// Place measured ink on the row's actual text baseline, including CJK fallback
// and tabular digits. Centering two independent text boxes can shift the clock.
func mobileInlineText(label string, font ui.Font, width float32, paint func(*ui.Painter, ui.Rect, float32)) ui.Element {
	metrics := ui.ShapeText("国", fontStyleAttr(font), 0).Lines[0]
	return ui.RichText(func() {
		ui.Box().Style(
			style.Width(width),
			style.Height(metrics.Ascent+metrics.Descent),
			style.BaselineShift(-metrics.Descent),
		).Draw(func(p *ui.Painter, r ui.Rect) {
			paint(p, r, r.Y+metrics.Ascent)
		})
	}).Style(
		fontStyleAttr(font),
		style.FixedLineHeight(mobileStatusLineHeight(font)),
		// The entire caption is one inline box. Let its slot clip the
		// reveal instead of replacing the whole box with an ellipsis.
		style.NoWrap(true),
	).Role(ui.RoleText).Label(label)
}

func (s *mobileToolSweep) caption(title string, transition ui.ContentTransition) {
	s.captionSized(title, captionTextSize, transition)
}

// Cross-fade two full-width titles inside a caller-clipped morph box so the
// heading never inserts an ellipsis or flips element types mid-morph.
func (s *mobileToolSweep) captionMorph(origin, target string, size, morphP float32) {
	s.captionCrossDissolve(origin, target, size, morphP, 1-morphP)
}

func (s *mobileToolSweep) captionCrossDissolve(origin, target string, size, outAlpha, inAlpha float32) {
	ink := mobilePalette.secondary
	font := mobileStatusFont(size)
	targetW := mobileSingleLineTextWidth(target, font)
	targetGlyphs := ui.Shape(target, font)
	mobileInlineText(target, font, targetW, func(p *ui.Painter, r ui.Rect, baseline float32) {
		s.text(p, targetGlyphs, r.X, baseline, ink)
	}).Key("target").Style(style.Opacity(inAlpha))
	if origin != "" && outAlpha > 0 {
		originW := mobileSingleLineTextWidth(origin, font)
		originGlyphs := ui.Shape(origin, font)
		mobileInlineText(origin, font, originW, func(p *ui.Painter, r ui.Rect, baseline float32) {
			s.text(p, originGlyphs, r.X, baseline, ink)
		}).Key("origin").Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Opacity(outAlpha))
	}
}

func (s *mobileToolSweep) captionSized(title string, size float32, transition ui.ContentTransition) func() bool {
	return s.captionSizedReactive(func() string { return title }, size, transition)
}

func (s *mobileToolSweep) captionSizedReactive(titleFn func() string, size float32, transition ui.ContentTransition) func() bool {
	c := ui.Current()
	ink := mobilePalette.secondary
	font := mobileStatusFont(size)
	animDur := mobileReplyFade
	if transition.Animation.Duration > 0 {
		animDur = transition.Animation.Duration
	}
	reduce := ui.Untrack(c.Preferences).ReduceMotion
	_, settled := conversationui.IndicatorAnimatedLabelSlot(mobileStatusLineHeight(font), func() (string, float32) {
		title := titleFn()
		return title, mobileSingleLineTextWidth(title, font)
	}, animDur, true, func(slot conversationui.IndicatorLabelSlotRender) {
		text := []rune(slot.Label)
		glyphs := ui.Shape(slot.Label, font)
		available := slot.NaturalWidth
		inline := mobileInlineText(slot.Label, font, slot.NaturalWidth, func(p *ui.Painter, r ui.Rect, baseline float32) {
			// Let slot clip reveal width growth cleanly without shrinking into
			// mid-animation ellipsis truncation. Only elide when an outer container
			// constrains slot below its animated extent.
			space := slot.NaturalWidth
			if slot.Slot.Valid() {
				if slotW := slot.Slot.LayoutBounds().W; slotW > 0 && slotW < slot.ShownWidth()-.5 {
					space = slotW
				}
			}
			if space != available {
				available = space
				display := slot.Label
				if slot.NaturalWidth > space+.5 {
					lo, hi := 0, len(text)
					for lo < hi {
						mid := (lo + hi + 1) / 2
						measured := mobileSingleLineTextWidth(string(text[:mid])+"…", font)
						if measured <= space+.5 {
							lo = mid
						} else {
							hi = mid - 1
						}
					}
					display = string(text[:lo]) + "…"
				}
				glyphs = ui.Shape(display, font)
			}
			s.text(p, glyphs, r.X, baseline, ink)
		}).Style(style.NoShrink(true))
		if !reduce {
			inline.Style(slot.Transition)
		}
	})
	return settled
}
