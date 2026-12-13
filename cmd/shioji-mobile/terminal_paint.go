//go:build ios || android

package main

import (
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/terminalvt"
)

const terminalASCIIPrintable = " !\"#$%&'()*+,-./0123456789:;<=>?@ABCDEFGHIJKLMNOPQRSTUVWXYZ[\\]^_`abcdefghijklmnopqrstuvwxyz{|}~"

type terminalGlyphCacheKey struct {
	variant   uint8
	scaleBits uint32
	text      string
}

type mobileTerminalRenderer struct {
	family   string
	fontSize float32
	scale    float32

	fonts    [4]ui.Font
	cellW    float32
	cellH    float32
	baseline float32

	shaped     map[terminalGlyphCacheKey][]ui.Glyph
	shapedPrev map[terminalGlyphCacheKey][]ui.Glyph

	// Scratch buffers reused across frames on the main thread.
	runRunes  []rune
	runCols   []int
	runWidths []int
	placed    []ui.Glyph
}

func (tr *mobileTerminalRenderer) ensureMetrics(family string, fontSize, scale float32) {
	if scale <= 0 {
		scale = 1
	}
	if tr.family == family && tr.fontSize == fontSize && tr.scale == scale && tr.cellW > 0 && tr.cellH > 0 {
		return
	}
	tr.family = family
	tr.fontSize = fontSize
	tr.scale = scale
	tr.fonts = [4]ui.Font{
		{Family: family, Size: fontSize, Weight: 400},
		{Family: family, Size: fontSize, Weight: 700},
		{Family: family, Size: fontSize, Weight: 400, Italic: true},
		{Family: family, Size: fontSize, Weight: 700, Italic: true},
	}

	m := tr.fonts[0].Metrics()
	rawH := m.Ascent + m.Descent + m.LineGap
	if minH := fontSize * 1.28; rawH < minH {
		rawH = minH
	}
	tr.cellH = max(1/scale, float32(math.Round(float64(rawH*scale)))/scale)
	extra := tr.cellH - (m.Ascent + m.Descent)
	tr.baseline = float32(math.Round(float64((m.Ascent+extra/2)*scale))) / scale

	var maxAdv float32
	for _, g := range ui.Shape(terminalASCIIPrintable, tr.fonts[0]) {
		if g.Advance > maxAdv {
			maxAdv = g.Advance
		}
	}
	if maxAdv <= 0 {
		maxAdv = fontSize * 0.6
	}
	tr.cellW = max(1/scale, float32(math.Round(float64(maxAdv*scale)))/scale)
	tr.shaped = make(map[terminalGlyphCacheKey][]ui.Glyph, 128)
	tr.shapedPrev = nil
}

func (tr *mobileTerminalRenderer) shapeCached(text string, variant uint8, glyphScale float32) []ui.Glyph {
	if tr.shaped == nil {
		tr.shaped = make(map[terminalGlyphCacheKey][]ui.Glyph, 128)
	}
	key := terminalGlyphCacheKey{
		variant:   variant & 3,
		scaleBits: math.Float32bits(glyphScale),
		text:      text,
	}
	if g, ok := tr.shaped[key]; ok {
		return g
	}
	if g, ok := tr.shapedPrev[key]; ok {
		if len(tr.shaped) >= 1024 {
			tr.shapedPrev = tr.shaped
			tr.shaped = make(map[terminalGlyphCacheKey][]ui.Glyph, 128)
		}
		tr.shaped[key] = g
		return g
	}
	if len(tr.shaped) >= 1024 {
		tr.shapedPrev = tr.shaped
		tr.shaped = make(map[terminalGlyphCacheKey][]ui.Glyph, 128)
	}
	f := tr.fonts[variant&3]
	f.Size *= glyphScale
	g := ui.Shape(text, f)
	tr.shaped[key] = g
	return g
}

func resolveCellColors(st terminalvt.Style, dark bool) (fg, bg s.Color, hasBG bool) {
	fgR, fgG, fgB, _ := st.FG.ResolveRGB(dark, true)
	bgR, bgG, bgB, bgDefault := st.BG.ResolveRGB(dark, false)
	if st.Inverse {
		fgR, fgG, fgB, bgR, bgG, bgB = bgR, bgG, bgB, fgR, fgG, fgB
		bgDefault = false
	}
	fg = s.RGB(fgR, fgG, fgB)
	if st.Dim {
		fg = fg.Alpha(0.58)
	}
	bg = s.RGB(bgR, bgG, bgB)
	return fg, bg, !bgDefault
}

func styleVariant(st terminalvt.Style) uint8 {
	var v uint8
	if st.Bold {
		v |= 1
	}
	if st.Italic {
		v |= 2
	}
	return v
}

// paint draws the terminal cell grid directly via ui.Painter and returns the
// measured (cols, rows) capacity for the viewport rectangle r.
func (tr *mobileTerminalRenderer) paint(
	p *ui.Painter,
	r ui.Rect,
	snap terminalvt.Snapshot,
	family string,
	fontSize float32,
	padTop float32,
	dark bool,
	termBG s.Color,
	activeCursor bool,
	scrollOffset int,
	highlightedRow int,
) (int, int) {
	scale := p.Scale()
	tr.ensureMetrics(family, fontSize, scale)

	p.Fill(r, termBG, 0)

	const (
		padX      float32 = 10
		padBottom float32 = 6
	)
	availW := r.W - 2*padX
	availH := r.H - padTop - padBottom
	if availW < tr.cellW || availH < tr.cellH {
		return 0, 0
	}

	cols := max(20, min(200, int(math.Floor(float64(availW/tr.cellW)))))
	rows := max(6, min(100, int(math.Floor(float64(availH/tr.cellH)))))

	ox := float32(math.Round(float64((r.X+padX)*scale))) / scale
	oy := float32(math.Round(float64((r.Y+padTop)*scale))) / scale
	cw, ch, base := tr.cellW, tr.cellH, tr.baseline

	cursorColor := s.Hex("#252525")
	if dark {
		cursorColor = s.Hex("#e4e4e7")
	}
	lineThick := max(1/scale, float32(1))

	for y, row := range snap.VisibleRows {
		ry := oy + float32(y)*ch
		if ry >= r.Y+r.H {
			break
		}
		if y == highlightedRow {
			p.Fill(ui.Rect{X: ox, Y: ry, W: float32(cols) * cw, H: ch}, cursorColor.Alpha(.14), 2)
		}
		cells := row.Cells
		rowCols := min(len(cells), cols)

		// 1. Coalesced non-default cell background spans.
		var bgActive bool
		var bgStart, bgEnd int
		var bgColor s.Color
		flushBG := func() {
			if bgActive && bgEnd > bgStart {
				p.Fill(ui.Rect{
					X: ox + float32(bgStart)*cw,
					Y: ry,
					W: float32(bgEnd-bgStart) * cw,
					H: ch,
				}, bgColor, 0)
			}
			bgActive = false
		}
		for x := 0; x < rowCols; x++ {
			cell := cells[x]
			if cell.Width == 0 {
				continue
			}
			w := max(1, int(cell.Width))
			_, bg, hasBG := resolveCellColors(cell.Style, dark)
			if hasBG && bg != termBG {
				if bgActive && bgEnd == x && bgColor == bg {
					bgEnd = x + w
				} else {
					flushBG()
					bgActive, bgStart, bgEnd, bgColor = true, x, x+w, bg
				}
			} else {
				flushBG()
			}
		}
		flushBG()

		// 2. Cursor block or hollow focus outline.
		hasCursor := snap.CursorVisible && snap.CursorRow == y && snap.CursorCol >= 0 && snap.CursorCol < cols
		curSpan := 1
		if hasCursor {
			if snap.CursorCol < rowCols && cells[snap.CursorCol].Width == 2 {
				curSpan = 2
			}
			curRect := ui.Rect{
				X: ox + float32(snap.CursorCol)*cw,
				Y: ry,
				W: float32(curSpan) * cw,
				H: ch,
			}
			if activeCursor {
				p.Fill(curRect, cursorColor, 1.5)
			} else {
				p.Border(curRect, cursorColor.Alpha(0.72), 1.25, 1.5)
			}
		}

		// 3. Text runs placed strictly on cell column boundaries + decorations.
		tr.runRunes = tr.runRunes[:0]
		tr.runCols = tr.runCols[:0]
		tr.runWidths = tr.runWidths[:0]
		var runFG s.Color
		var runVariant uint8

		flushRun := func() {
			if len(tr.runRunes) == 0 {
				return
			}
			tr.drawCellRun(p, ox, ry, cw, ch, base, runFG, runVariant)
			tr.runRunes = tr.runRunes[:0]
			tr.runCols = tr.runCols[:0]
			tr.runWidths = tr.runWidths[:0]
		}

		for x := 0; x < rowCols; x++ {
			cell := cells[x]
			if cell.Width == 0 {
				continue
			}
			w := max(1, int(cell.Width))
			fg, _, _ := resolveCellColors(cell.Style, dark)
			if activeCursor && hasCursor && x >= snap.CursorCol && x < snap.CursorCol+curSpan {
				fg = termBG
			}
			if cell.Style.Underline {
				p.Fill(ui.Rect{
					X: ox + float32(x)*cw,
					Y: ry + base + max(1, ch*0.08),
					W: float32(w) * cw,
					H: lineThick,
				}, fg, 0)
			}
			if cell.Style.Strike {
				p.Fill(ui.Rect{
					X: ox + float32(x)*cw,
					Y: ry + ch*0.52,
					W: float32(w) * cw,
					H: lineThick,
				}, fg, 0)
			}
			cp := cell.Rune
			if cp == 0 || cp == ' ' {
				flushRun()
				continue
			}
			variant := styleVariant(cell.Style)
			if len(tr.runRunes) > 0 && (fg != runFG || variant != runVariant) {
				flushRun()
			}
			if len(tr.runRunes) == 0 {
				runFG, runVariant = fg, variant
			}
			tr.runRunes = append(tr.runRunes, cp)
			tr.runCols = append(tr.runCols, x)
			tr.runWidths = append(tr.runWidths, w)
		}
		flushRun()
	}

	// 4. Subtle scrollback position thumb on the right edge when scrolled up.
	if snap.ScrollbackLen > 0 && scrollOffset > 0 {
		totalLines := float32(snap.ScrollbackLen + max(snap.Rows, rows))
		visibleLines := float32(max(snap.Rows, rows))
		trackTop := oy
		trackH := max(float32(20), r.H-padTop-padBottom)
		thumbH := max(float32(24), trackH*(visibleLines/totalLines))
		if thumbH > trackH {
			thumbH = trackH
		}
		ratio := 1 - float32(scrollOffset)/float32(snap.ScrollbackLen)
		thumbY := trackTop + (trackH-thumbH)*ratio
		thumbColor := s.RGBA(0, 0, 0, 0.24)
		if dark {
			thumbColor = s.RGBA(255, 255, 255, 0.28)
		}
		p.Fill(ui.Rect{X: r.X + r.W - 5, Y: thumbY, W: 3, H: thumbH}, thumbColor, 1.5)
	}

	return cols, rows
}

func (tr *mobileTerminalRenderer) drawCellRun(
	p *ui.Painter,
	ox, ry, cw, ch, base float32,
	fg s.Color,
	variant uint8,
) {
	shaped := tr.shapeCached(string(tr.runRunes), variant, 1)
	if len(shaped) == 0 {
		return
	}
	mid := base - ch/2
	tr.placed = tr.placed[:0]
	var pendingDY float32
	flushPlaced := func() {
		if len(tr.placed) > 0 {
			p.Glyphs(tr.placed, ox, ry+base+pendingDY, fg)
			tr.placed = tr.placed[:0]
		}
	}

	nCols := len(tr.runCols)
	for i := 0; i < len(shaped); {
		first := max(0, min(shaped[i].Cluster, nCols-1))
		col := tr.runCols[first]
		last := first
		x0, x1 := shaped[i].X, shaped[i].X+shaped[i].Advance
		j := i
		for {
			g := shaped[j]
			last = max(last, min(g.Cluster+max(g.Runes, 1), nCols)-1)
			x0 = min(x0, g.X)
			x1 = max(x1, g.X+g.Advance)
			if j+1 >= len(shaped) || tr.runCols[max(0, min(shaped[j+1].Cluster, nCols-1))] != col {
				break
			}
			j++
		}

		span := 0
		for k := first; k <= last; k++ {
			span += tr.runWidths[k]
		}
		room := float32(max(span, 1)) * cw
		group := shaped[i : j+1]
		var dy float32

		// Scale down overly wide fallback / emoji glyphs so they stay within
		// their cell span and never collide with neighboring columns.
		if adv := x1 - x0; adv > 0 && room/adv < 0.95 {
			f := max(float32(0.5), room/adv)
			if small := tr.shapeCached(string(tr.runRunes[first:last+1]), variant, f); len(small) > 0 {
				group = small
				dy = -(1 - f) * mid
				x0, x1 = small[0].X, small[0].X+small[0].Advance
				for _, g := range small[1:] {
					x0 = min(x0, g.X)
					x1 = max(x1, g.X+g.Advance)
				}
			}
		}

		off := (room - (x1 - x0)) / 2
		if math.Abs(float64(off)) < 0.5/float64(tr.scale) {
			off = 0
		}
		cellX := float32(col) * cw
		if dy != pendingDY {
			flushPlaced()
			pendingDY = dy
		}
		for _, gl := range group {
			gl.X = cellX + off + (gl.X - x0)
			tr.placed = append(tr.placed, gl)
		}
		i = j + 1
	}
	flushPlaced()
}
