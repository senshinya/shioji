package ui

// TextRangeRects returns the window-space rectangles of a Text or RichText
// range, in rune offsets. Read it while drawing or after layout. It does not
// change text selection or focus; wrapped and bidi ranges may have several boxes.
func (el Element) TextRangeRects(start, end int) []Rect {
	id := el.node()
	if id == 0 || start >= end {
		return nil
	}
	e := el.c.e
	n := e.n(id)
	if n.kind != kindText || !n.laid {
		return nil
	}
	r := e.absRect(id)
	l, t, rr, _ := e.style(id).edges()
	tl := e.shape(id, max(r.W-l-rr, 0))
	if tl == nil {
		return nil
	}
	boxes := tl.SelectionVisual(start, end, false)
	if len(boxes) == 0 {
		return nil
	}
	result := make([]Rect, 0, len(boxes))
	for _, box := range boxes {
		result = append(result, Rect{X: r.X + l + box.X, Y: r.Y + t + box.Y, W: box.W, H: box.H})
	}
	return result
}
