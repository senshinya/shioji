package markdown

import (
	"cmp"
	"slices"
	"sort"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
)

// RangeDecoration decorates the visible glyphs of source bytes [Start, End).
// Draw receives window-space text boxes; it may paint or observe their geometry.
// Locate, when set, receives the first matched glyph box after layout even when
// the matched block is clipped outside the viewport.
type RangeDecoration struct {
	Start, End int
	Draw       func(*ui.Painter, ui.Rect)
	Locate     func(ui.Rect)
}

type decoratedMatch struct {
	el         ui.Element
	row        *blockRow
	block      int
	line       int
	start, end int
}

// decoratedSpan returns the rune range [start, end) of noted element id that
// overlaps h, or false if the element does not overlap h.
func (st *viewState) decoratedSpan(id uint64, h *RangeDecoration) (start, end int, ok bool) {
	if h == nil || h.Start >= h.End || st.doc == nil {
		return 0, 0, false
	}
	inf, found := st.elem(id)
	if !found {
		return 0, 0, false
	}
	b := st.doc.Block(inf.block)
	if h.End <= b.Start || h.Start >= b.End {
		return 0, 0, false
	}
	var runes int
	if inf.line == -1 {
		runes = inf.row.para.runes
	} else if n := st.elems[id]; n.chunk != nil {
		runes = spanRunes(n.chunk.baseSpans)
	} else if inf.row.text != nil {
		runes = utf8.RuneCountInString(inf.row.text.Peek())
	}
	if runes == 0 {
		return 0, 0, false
	}
	start = sort.Search(runes, func(i int) bool { return st.srcAt(inf, i+1, true) > h.Start })
	end = sort.Search(runes, func(i int) bool { return st.srcAt(inf, i, false) >= h.End })
	if start >= end {
		return 0, 0, false
	}
	return start, end, true
}

// findDecoratedMatches returns all currently active text elements overlapping h,
// ordered by document block and line.
func (st *viewState) findDecoratedMatches(h *RangeDecoration) []decoratedMatch {
	if h == nil || h.Start >= h.End || len(st.elems) == 0 {
		return nil
	}
	var matches []decoratedMatch
	for id, n := range st.elems {
		start, end, ok := st.decoratedSpan(id, h)
		if !ok {
			continue
		}
		inf, _ := st.elem(id)
		matches = append(matches, decoratedMatch{
			el:    n.el,
			row:   inf.row,
			block: inf.block,
			line:  inf.line,
			start: start,
			end:   end,
		})
	}
	slices.SortFunc(matches, func(a, b decoratedMatch) int {
		if c := cmp.Compare(a.block, b.block); c != 0 {
			return c
		}
		return cmp.Compare(a.line, b.line)
	})
	return matches
}

// applyDecoration updates the active RangeDecoration and repaints affected text
// elements without rebuilding the markdown view.
func (st *viewState) applyDecoration(h *RangeDecoration) {
	for _, el := range st.decElems {
		if el.Valid() {
			el.Repaint()
		}
	}
	st.decElems = st.decElems[:0]
	st.dec = h
	if h == nil || h.Start >= h.End {
		clear(st.decScrolled)
		return
	}
	matches := st.findDecoratedMatches(h)
	for _, m := range matches {
		st.decElems = append(st.decElems, m.el)
		if m.el.Valid() {
			m.el.Repaint()
		}
	}
	if st.decRoot.Valid() {
		st.decRoot.Repaint()
	}
}

// locateDecoration runs after layout (from root.DrawOver) to auto-scroll wide
// tables horizontally to the matched cell and invoke RangeDecoration.Locate.
func (st *viewState) locateDecoration() {
	h := st.dec
	if h == nil || h.Start >= h.End {
		return
	}
	matches := st.findDecoratedMatches(h)
	for _, m := range matches {
		rects := m.el.TextRangeRects(m.start, m.end)
		if len(rects) == 0 {
			continue
		}
		r := rects[0]
		if m.row != nil && m.row.key.kind == parser.TableCell {
			key := [2]int{h.Start, h.End}
			if ts := st.tableStateOf(m.block); ts != nil {
				if st.decScrolled == nil {
					st.decScrolled = map[*tableState][2]int{}
				}
				if st.decScrolled[ts] != key {
					st.decScrolled[ts] = key
					elBox := m.el.LayoutBounds()
					local := ui.Rect{
						X: r.X - elBox.X - 8,
						Y: r.Y - elBox.Y,
						W: r.W + 16,
						H: r.H,
					}
					m.el.Reveal(local)
				}
			}
		}
		if h.Locate != nil {
			h.Locate(r)
		}
		return
	}
}

// tableStateOf returns the tableState of the enclosing Table block for block i, or nil.
func (st *viewState) tableStateOf(i int) *tableState {
	d := st.doc
	for p := i; p > 0; p = d.Block(p).Parent {
		if d.Block(p).Kind == parser.Table {
			r := st.rowOfBlock(st.root, p)
			if r == nil {
				r = st.rowOfBlock(st.footnotes, p)
			}
			if r != nil {
				return r.tab
			}
			return nil
		}
	}
	return nil
}

func spanRunes(spans []ui.Span) int {
	n := 0
	for _, span := range spans {
		n += utf8.RuneCountInString(span.Text)
	}
	return n
}
