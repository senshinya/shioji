package ui

import (
	"runtime"
	"time"

	"github.com/egoist/mygo/internal/platform"
	"github.com/egoist/mygo/internal/text"
)

// A finger edits text as phones have it: a word chosen by holding it, handles
// at the selection's ends that drag them, with the system's magnifier, and the
// system's menu of what to do with it. The handles draw over everything, and
// take the fingers near them before what is under them.

// handleReach is how far from a handle, in DIPs, a finger takes it, and
// caretHandleFor how long Android's caret handle shows after the caret moved.
const (
	handleReach    = 24
	caretHandleFor = 4 * time.Second
)

// Which handle a finger holds.
const (
	handleNone = iota
	handleStart
	handleEnd
	handleCaret
)

// touchText is the handles of the focused text input.
type touchText struct {
	// id is the input that fingers last placed the selection or caret of, 0
	// for none: keys hide its handles.
	id uint64
	// caretAt is when the caret handle started showing.
	caretAt time.Time
	// held is the handle a finger holds.
	held int
	// grabDY is the vertical offset from the initial touch point to the
	// dragged handle's line center, in window DIPs.
	grabDY float64
	// menu is whether the system's edit menu shows, which menuFocus had
	// the focus as it came: it goes as a finger lands, keys type, or the
	// focus leaves what it was for, as Android's TextView has it.
	menu      bool
	menuFocus uint64
}

// handles returns the selection or caret endpoints in window coordinates.
func (rt *engine) handles() (start, end platform.RectF, collapsed, ok bool) {
	t := &rt.touchText
	if t.id == 0 || t.id != rt.focused {
		return start, end, false, false
	}
	s := rt.states[t.id]
	if s == nil || s.editor != nil && s.editor.password {
		return start, end, false, false
	}
	if s.textAdapter == nil {
		a, b, selected := rt.readOnlyTouchSelection(s)
		if !selected {
			return start, end, false, false
		}
		start, ok = rt.readOnlyHandleRect(a, text.Downstream)
		end, endOK := rt.readOnlyHandleRect(b, text.Upstream)
		return start, end, false, ok || endOK
	}
	if s.textClient == nil {
		return start, end, false, false
	}
	a := s.textAdapter
	sel := a.Selection().Range
	start, _, startOK := a.BoundsForRange(platform.TextRange{Start: sel.Start, End: sel.Start})
	end, _, endOK := a.BoundsForRange(platform.TextRange{Start: sel.End, End: sel.End})
	if !startOK {
		start = platform.RectF{}
	}
	if !endOK {
		end = platform.RectF{}
	}
	if !startOK && !endOK {
		return start, end, false, false
	}
	// Hidden as what holds the text scrolled it away.
	r := transformRect(s.world, Rect{s.x, s.y, s.w, s.h})
	w := rt.toWindow(platform.RectF{X: float64(r.X), Y: float64(r.Y), W: float64(r.W), H: float64(r.H)})
	if startOK && (start.Y+start.H < w.Y-1 || start.Y > w.Y+w.H+1) {
		start = platform.RectF{}
		startOK = false
	}
	if endOK && (end.Y+end.H < w.Y-1 || end.Y > w.Y+w.H+1) {
		end = platform.RectF{}
		endOK = false
	}
	if !startOK && !endOK {
		return start, end, false, false
	}
	return start, end, sel.Start == sel.End, true
}

func (rt *engine) readOnlyTouchSelection(s *state) (textPoint, textPoint, bool) {
	if s.flags&flagSelectable == 0 || s.editor == nil || !s.editor.readOnly || !rt.textSelectionVisible(s) {
		return textPoint{}, textPoint{}, false
	}
	if s.textScope != 0 {
		return rt.textSelectionBounds()
	}
	a, b := s.editor.anchor, s.editor.caret
	return textPoint{s.id, min(a, b)}, textPoint{s.id, max(a, b)}, a != b
}

func (rt *engine) readOnlyHandleRect(p textPoint, affinity text.Affinity) (platform.RectF, bool) {
	s := rt.states[p.id]
	if s == nil || s.editor == nil || s.vw <= 0 || s.vh <= 0 || !s.editor.laidOut() {
		return platform.RectF{}, false
	}
	ed := s.editor
	x, y, h := ed.layout.CaretAt(text.CaretPosition{Index: p.at, Affinity: affinity})
	r := transformRect(s.world, Rect{s.x + ed.originX + x, s.y + ed.originY + y, 1, h})
	if r.Y+r.H < s.vy || r.Y > s.vy+s.vh {
		return platform.RectF{}, false
	}
	return rt.toWindow(platform.RectF{X: float64(r.X), Y: float64(r.Y), W: float64(r.W), H: float64(r.H)}), true
}

// caretHandles reports whether a caret, with nothing selected, has a handle:
// Android's do, for a while after it moved; iOS has none.
func (rt *engine) caretHandle(now time.Time) bool {
	t := &rt.touchText
	return overscrollKind == overscrollStretch && !t.caretAt.IsZero() && now.Sub(t.caretAt) < caretHandleFor
}

// paintHandles draws the selection's handles over what the window shows.
func (rt *engine) paintHandles(p *Painter) {
	a, b, collapsed, ok := rt.handles()
	if !ok {
		return
	}
	// The painter applies content zoom. The same endpoints stay in window
	// coordinates for the system edit menu and finger hit testing.
	z := float64(rt.zoomFactor())
	for _, r := range []*platform.RectF{&a, &b} {
		r.X, r.Y, r.H = r.X/z, r.Y/z, r.H/z
	}
	color := p.Theme().Accent
	cupertino := runtime.GOOS == "ios" || overscrollKind == overscrollBounce
	if collapsed {
		if rt.caretHandle(p.Now()) || rt.touchText.held == handleCaret {
			drawTeardrop(p, float32(b.X), float32(b.Y+b.H), color, 0)
			p.After(time.Second)
		}
		return
	}
	if cupertino {
		// A bar along the line, with a knob at its outer end.
		bar := func(r platform.RectF, top bool) {
			if r.H <= 0 {
				return
			}
			x, y0, y1 := float32(r.X), float32(r.Y), float32(r.Y+r.H)
			p.Fill(Rect{x - 1, y0, 2, y1 - y0}, color, 1)
			cy := y1 + 4
			if top {
				cy = y0 - 4
			}
			p.Fill(Rect{x - 5, cy - 5, 10, 10}, color, 5)
		}
		bar(a, true)
		bar(b, false)
		return
	}
	// Android's teardrops under the line, leaning out of the selection.
	if a.H > 0 {
		drawTeardrop(p, float32(a.X), float32(a.Y+a.H), color, -1)
	}
	if b.H > 0 {
		drawTeardrop(p, float32(b.X), float32(b.Y+b.H), color, 1)
	}
}

// drawTeardrop draws Android's text handle with its point at x, y: straight
// down from the point (lean 0), or leaning to a side.
func drawTeardrop(p *Painter, x, y float32, c Color, lean float32) {
	const r = 9
	cx, cy := x+lean*r, y+r
	p.Fill(Rect{cx - r, cy - r + 2, 2 * r, 2 * r}, c, r)
	var path Path
	if lean == 0 {
		path.MoveTo(x, y).LineTo(x+r*0.8, y+r*0.6).LineTo(x-r*0.8, y+r*0.6).Close()
	} else {
		path.MoveTo(x, y).LineTo(x+lean*r*1.6, y+2).LineTo(x, y+r*1.4).Close()
	}
	p.FillPath(&path, c)
}

// handleAt returns the handle a finger going down at x, y takes.
func (rt *engine) handleAt(x, y float32) int {
	a, b, collapsed, ok := rt.handles()
	if !ok {
		return handleNone
	}
	wx, wy := rt.windowPoint(x, y)
	distance := func(px, py float64) float64 {
		dx, dy := wx-px, wy-py
		return dx*dx + dy*dy
	}
	const reachSquared = handleReach * handleReach
	if collapsed {
		if b.H > 0 && rt.caretHandle(rt.now()) && distance(b.X, b.Y+b.H+9) < reachSquared {
			return handleCaret
		}
		return handleNone
	}
	cupertino := runtime.GOOS == "ios" || overscrollKind == overscrollBounce
	// Adjacent handles can overlap, especially for a single ideograph.
	from, to := float64(reachSquared), float64(reachSquared)
	if a.H > 0 {
		if cupertino {
			from = min(distance(a.X, a.Y-4), distance(a.X, a.Y), distance(a.X, a.Y+a.H/2))
		} else {
			from = min(distance(a.X-9, a.Y+a.H+9), distance(a.X, a.Y+a.H))
		}
	}
	if b.H > 0 {
		if cupertino {
			to = min(distance(b.X, b.Y+b.H+4), distance(b.X, b.Y+b.H), distance(b.X, b.Y+b.H/2))
		} else {
			to = min(distance(b.X+9, b.Y+b.H+9), distance(b.X, b.Y+b.H))
		}
	}
	if to < reachSquared && to <= from {
		return handleEnd
	}
	if from < reachSquared {
		return handleStart
	}
	return handleNone
}

// startHandleDrag records which handle a finger grabbed and preserves its
// vertical offset from that handle's line center so dragging either top or
// bottom Cupertino knobs stays aligned with the line under the handle.
func (rt *engine) startHandleDrag(h int, x, y float32) {
	rt.touchText.held = h
	rt.touchText.grabDY = -12
	a, b, collapsed, ok := rt.handles()
	if !ok {
		return
	}
	_, wy := rt.windowPoint(x, y)
	target := b
	if !collapsed && h == handleStart {
		target = a
	}
	if target.H > 0 {
		rt.touchText.grabDY = (target.Y + target.H/2) - wy
	}
}

// dragHandle moves the selection's end a finger holds to under it.
func (rt *engine) dragHandle(x, y float32) {
	t := &rt.touchText
	s := rt.states[t.id]
	if s == nil || rt.focused != s.id {
		return
	}
	if s.textAdapter == nil {
		rt.dragReadOnlyHandle(s, x, y)
		return
	}
	if _, _, _, ok := rt.handles(); !ok {
		return
	}
	a := s.textAdapter
	sel := a.Selection().Range
	wx, wy := rt.windowPoint(x, y)
	i, found := a.IndexForPoint(wx, wy+t.grabDY)
	if !found {
		return
	}
	to := platform.TextRange{Start: sel.Start, End: sel.End}
	switch t.held {
	case handleCaret:
		to = platform.TextRange{Start: i, End: i}
	case handleStart:
		if i < sel.End {
			to.Start = i
		}
	case handleEnd:
		if i > sel.Start {
			to.End = i
		}
	}
	if to != sel {
		a.SetTextSelection(to)
		rt.haptic("selection")
	}
	rt.touchSurface(func(s platform.TouchSurface) { s.ShowMagnifier(wx, wy+t.grabDY) })
	t.caretAt = rt.now()
	rt.requestFrame()
}

func (rt *engine) dragReadOnlyHandle(s *state, x, y float32) {
	from, to, selected := rt.readOnlyTouchSelection(s)
	if !selected {
		return
	}
	yTarget := y + float32(rt.touchText.grabDY)/rt.zoomFactor()
	var point textPoint
	if s.textScope != 0 {
		point = rt.textSelectionAt(s.textScope, x, yTarget)
	} else {
		point = textHit(s, x, yTarget)
	}
	if point.id == 0 {
		return
	}
	if rt.touchText.held == handleStart && rt.compareTextPoints(point, to) < 0 {
		from = point
	} else if rt.touchText.held == handleEnd && rt.compareTextPoints(point, from) > 0 {
		to = point
	}
	if s.textScope != 0 {
		rt.selection.anchor, rt.selection.caret = from, to
	} else {
		s.editor.anchor, s.editor.caret = from.at, to.at
	}
	rt.requestFrame()
}

// windowPoint returns the content's x, y in the window.
func (rt *engine) windowPoint(x, y float32) (float64, float64) {
	r := rt.toWindow(platform.RectF{X: float64(x), Y: float64(y)})
	return r.X, r.Y
}

// touchSurface calls fn with the window's touch surface, where it has one.
func (rt *engine) touchSurface(fn func(platform.TouchSurface)) {
	if h, ok := rt.host.(interface{ touchSurface() platform.TouchSurface }); ok {
		if s := h.touchSurface(); s != nil {
			fn(s)
		}
	}
}

// touchSurfaceOf returns the window's touch surface, nil without one.
func (rt *engine) touchSurfaceOf() platform.TouchSurface {
	if h, ok := rt.host.(interface{ touchSurface() platform.TouchSurface }); ok {
		return h.touchSurface()
	}
	return nil
}

// showEditMenu shows the system's menu of editing commands over the
// selection of the input with the focus.
func (rt *engine) showEditMenu(s *state) {
	var actions []string
	for _, name := range [...]string{"cut", "copy", "paste", "selectAll"} {
		if rt.commandEnabled(name) {
			actions = append(actions, name)
		}
	}
	if len(actions) == 0 {
		return
	}
	var x, y float64
	if a, b, _, ok := rt.handles(); ok {
		switch {
		case a.H <= 0:
			x, y = b.X, b.Y
		case b.H <= 0:
			x, y = a.X, a.Y
		default:
			x, y = (a.X+b.X)/2, a.Y
		}
	} else {
		r := transformRect(s.world, Rect{s.x, s.y, s.w, s.h})
		w := rt.toWindow(platform.RectF{X: float64(r.X + r.W/2), Y: float64(r.Y)})
		x, y = w.X, w.Y
	}
	rt.touchSurface(func(ts platform.TouchSurface) {
		ts.ShowEditMenu(x, y, actions)
		rt.touchText.menu, rt.touchText.menuFocus = true, rt.focused
	})
}

// hideEditMenu takes the system's edit menu away, where it shows.
func (rt *engine) hideEditMenu() {
	if !rt.touchText.menu {
		return
	}
	rt.touchText.menu = false
	rt.touchSurface(func(ts platform.TouchSurface) { ts.HideEditMenu() })
}

// editMenuLeft hides the system's edit menu once what it was for has the
// focus no more, or the frame built it no more, as a dialog holding it
// closed (#2249).
func (rt *engine) editMenuLeft() {
	t := &rt.touchText
	if !t.menu {
		return
	}
	if s := rt.states[t.id]; s == nil || s.seen != rt.frame || s.pass != rt.pass || rt.focused != t.menuFocus {
		rt.hideEditMenu()
	}
}

// textTapped notes a finger's tap on the text input s, which it placed the
// caret of: tapped again on the caret, the menu shows what can be done there,
// unless it showed as the finger landed, which the tap hides, as on phones.
func (rt *engine) textTapped(s *state, focused, menu bool, sel platform.TextRange) {
	t := &rt.touchText
	t.id = s.id
	t.caretAt = rt.now()
	if s.textAdapter == nil {
		return
	}
	cur := s.textAdapter.Selection().Range
	if !menu && (cur.Start != cur.End || focused && cur == sel) {
		rt.showEditMenu(s)
	}
}

// textKeyed hides the handles and the edit menu as keys type: what they
// point at moved.
func (rt *engine) textKeyed() {
	rt.touchText.caretAt = time.Time{}
	rt.hideEditMenu()
}

// revealFocus scrolls the input with the focus into view, as the keyboard
// covers part of the window.
func (rt *engine) revealFocus() {
	if s := rt.states[rt.focused]; s != nil && s.textClient != nil {
		rt.reveal(rt.focused)
	}
}
