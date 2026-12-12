package ui

import (
	"runtime"
	"time"

	"github.com/egoist/mygo/internal/platform"
	"github.com/egoist/mygo/internal/text"
	"github.com/egoist/mygo/style"
)

// A finger edits text as phones have it: a word chosen by holding it,
// handles at the selection's ends that drag them, with the system's
// magnifier, and the system's menu of what to do with it. The handles
// draw over everything, and take the fingers near them before what is
// under them. All of it is the fingers' (touch.go): apps without touch
// link none of it.

// handleReach is how far from a handle, in DIPs, a finger takes it, and
// caretHandleFor how long Android's caret handle shows after the caret
// moved.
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

// touchText is the handles of the focused text input or read-only text selection.
type touchText struct {
	// id is the input or text that fingers last placed the selection or caret
	// of, 0 for none, and gen its generation.
	id  nodeID
	gen uint32
	// caretAt is when the caret handle started showing: keys typed hide
	// it.
	caretAt time.Time
	// held is the handle a finger holds.
	held int
	// grabDY is the vertical offset from the initial touch point to the
	// dragged handle's line center, in content DIPs.
	grabDY float64
	// menu says the system's edit menu shows, which menuFocus had the
	// focus as it came: it goes as a finger lands, keys type, or the
	// focus leaves what it was for, as Android's TextView has it.
	menu      bool
	menuFocus nodeID
	// tapFocus had the focus as the finger last went down, with the
	// selection tapSel and the edit menu showing or not (tapMenu).
	// tapTextTarget is the text input node actually under the finger at down.
	tapFocus      nodeID
	tapTextTarget nodeID
	tapSel        platform.TextRange
	tapMenu       bool
}

// touchSurfaceHost is the side of a host whose surface is a touch
// screen's.
type touchSurfaceHost interface{ touchSurface() platform.TouchSurface }

func (h *windowHost) touchSurface() platform.TouchSurface {
	s, _ := h.conn.Surface.(platform.TouchSurface)
	return s
}

// touchSurface calls fn with the window's touch surface, where it has
// one.
func (f *fingers) touchSurface(fn func(platform.TouchSurface)) {
	if h, ok := f.e.host.(touchSurfaceHost); ok {
		if s := h.touchSurface(); s != nil {
			fn(s)
		}
	}
}

// textClient returns the input method's client of the focused text
// input, nil without one or for a password, whose selection shows no
// handles.
func (f *fingers) textClient() platform.TextInputClient {
	ed := f.e.editor()
	if ed == nil {
		return nil
	}
	if a, ok := ed.inputState().Client.(*clientEditor); ok {
		return contentClient{a}
	}
	return nil
}

// contentClient is the client of a text input in the content's DIPs,
// where fingers and the handles are, rather than the window's.
type contentClient struct{ *clientEditor }

func (c contentClient) BoundsForRange(r platform.TextRange) (platform.RectF, platform.TextRange, bool) {
	return c.bounds(r)
}

func (c contentClient) IndexForPoint(x, y float64) (int, bool) { return c.index(x, y) }

func (f *fingers) readOnlySelection(id nodeID) (sc *selScope, tn *textNode, a, b textPoint, selected bool) {
	e := f.e
	if id == 0 || int(id) >= len(e.nodes) || e.n(id).flags&flagRemoved != 0 {
		return nil, nil, textPoint{}, textPoint{}, false
	}
	sc = e.scopeOfText(id)
	if sc == nil {
		if x := e.ext[id]; x != nil {
			if s := x.scoped(); s != nil && s.made && !s.off {
				sc = s
			}
		}
	}
	if sc != nil {
		if !e.showsScope(sc.id) {
			return nil, nil, textPoint{}, textPoint{}, false
		}
		a, b, selected = sc.bounds()
		return sc, nil, a, b, selected
	}
	if x := e.ext[id]; x != nil {
		if tn, ok := x.widget.(*textNode); ok && tn.selectable && e.showsSelection(id) {
			lo, hi := min(tn.anchor, tn.caret), max(tn.anchor, tn.caret)
			return nil, tn, textPoint{id, lo}, textPoint{id, hi}, lo != hi
		}
	}
	return nil, nil, textPoint{}, textPoint{}, false
}

func (f *fingers) readOnlyHandleRect(p textPoint, affinity text.Affinity) (platform.RectF, bool) {
	e := f.e
	if p.id == 0 || int(p.id) >= len(e.nodes) || e.n(p.id).flags&flagRemoved != 0 || !e.n(p.id).laid {
		return platform.RectF{}, false
	}
	r := e.absRect(p.id)
	l, top, rr, _ := e.style(p.id).edges()
	lay := e.shape(p.id, max(r.W-l-rr, 0))
	if lay == nil {
		return platform.RectF{}, false
	}
	cx, cy, ch := lay.CaretAt(text.CaretPosition{Index: p.at, Affinity: affinity})
	hr := Rect{r.X + l + cx, r.Y + top + cy, 1, ch}
	clip := e.clipOf(p.id)
	if clip.W <= 0 || clip.H <= 0 || hr.Y+hr.H < clip.Y-1 || hr.Y > clip.Y+clip.H+1 {
		return platform.RectF{}, false
	}
	return platform.RectF{X: float64(hr.X), Y: float64(hr.Y), W: float64(hr.W), H: float64(hr.H)}, true
}

// handles returns the client (nil for read-only selectable text) and the
// selection or caret endpoints in content DIPs. Either endpoint may have H==0
// when scrolled offscreen while the other remains visible.
func (f *fingers) handles() (c platform.TextInputClient, start, end platform.RectF, collapsed, ok bool) {
	e, t := f.e, &f.tx
	if t.id == 0 || t.id != e.focused || e.n(t.id).gen != t.gen || e.n(t.id).flags&flagRemoved != 0 {
		return nil, start, end, false, false
	}
	c = f.textClient()
	if c == nil {
		_, _, a, b, selected := f.readOnlySelection(t.id)
		if !selected {
			return nil, start, end, false, false
		}
		var startOK, endOK bool
		start, startOK = f.readOnlyHandleRect(a, text.Downstream)
		end, endOK = f.readOnlyHandleRect(b, text.Upstream)
		return nil, start, end, false, startOK || endOK
	}
	sel := c.Selection().Range
	start, _, startOK := c.BoundsForRange(platform.TextRange{Start: sel.Start, End: sel.Start})
	end, _, endOK := c.BoundsForRange(platform.TextRange{Start: sel.End, End: sel.End})
	if !startOK {
		start = platform.RectF{}
	}
	if !endOK {
		end = platform.RectF{}
	}
	if !startOK && !endOK {
		return nil, start, end, false, false
	}
	// Hidden as what holds the text scrolled it away.
	r := e.absRect(t.id)
	if startOK && (start.Y+start.H < float64(r.Y)-1 || start.Y > float64(r.Y+r.H)+1) {
		start = platform.RectF{}
		startOK = false
	}
	if endOK && (end.Y+end.H < float64(r.Y)-1 || end.Y > float64(r.Y+r.H)+1) {
		end = platform.RectF{}
		endOK = false
	}
	if !startOK && !endOK {
		return nil, start, end, false, false
	}
	return c, start, end, sel.Start == sel.End, true
}

// caretHandle reports whether a caret, with nothing selected, has a
// handle: Android's do, for a while after it moved; iOS has none.
func (f *fingers) caretHandle() bool {
	t := &f.tx
	return overscrollKind == overscrollStretch && !t.caretAt.IsZero() && f.now().Sub(t.caretAt) < caretHandleFor
}

// paintTop draws the selection's handles over what the window shows,
// and takes the edit menu away once what it was for has the focus no
// more.
func (f *fingers) paintTop(p *Painter) {
	t := &f.tx
	if t.menu && (f.e.focused != t.menuFocus || t.id == 0 || f.e.n(t.id).flags&flagRemoved != 0) {
		f.hideEditMenu()
	}
	_, a, b, collapsed, ok := f.handles()
	if !ok {
		return
	}
	color := f.e.theme.Accent
	if collapsed {
		if b.H > 0 && (f.caretHandle() || t.held == handleCaret) {
			drawTeardrop(p, float32(b.X), float32(b.Y+b.H), color, 0)
		}
		return
	}
	if overscrollKind != overscrollStretch {
		// iOS's: a bar along the line, with a knob at its outer end.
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

// drawTeardrop draws Android's text handle with its point at x, y:
// straight down from the point (lean 0), or leaning to a side.
func drawTeardrop(p *Painter, x, y float32, c style.Color, lean float32) {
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
func (f *fingers) handleAt(x, y float32) int {
	_, a, b, collapsed, ok := f.handles()
	if !ok {
		return handleNone
	}
	distance := func(px, py float64) float64 {
		dx, dy := float64(x)-px, float64(y)-py
		return dx*dx + dy*dy
	}
	const reachSquared = handleReach * handleReach
	if collapsed {
		if b.H > 0 && f.caretHandle() && distance(b.X, b.Y+b.H+9) < reachSquared {
			return handleCaret
		}
		return handleNone
	}
	cupertino := runtime.GOOS == "ios" || overscrollKind != overscrollStretch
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
func (f *fingers) startHandleDrag(h int, x, y float32) {
	f.tx.held = h
	f.tx.grabDY = -12
	_, a, b, collapsed, ok := f.handles()
	if !ok {
		return
	}
	target := b
	if !collapsed && h == handleStart {
		target = a
	}
	if target.H > 0 {
		f.tx.grabDY = (target.Y + target.H/2) - float64(y)
	}
}

// dragHandle moves the selection's end a finger holds to under it, with
// the system's magnifier over the finger.
func (f *fingers) dragHandle(x, y float32) {
	t := &f.tx
	e := f.e
	if t.id == 0 || t.id != e.focused {
		return
	}
	c, _, _, _, ok := f.handles()
	if !ok {
		return
	}
	if c == nil {
		f.dragReadOnlyHandle(x, y)
		return
	}
	sel := c.Selection().Range
	i, found := c.IndexForPoint(float64(x), float64(y)+t.grabDY)
	if !found {
		return
	}
	to := sel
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
	if s, ok := c.(platform.TextSelectionSetter); ok && to != sel {
		e.handle(func() { s.SetTextSelection(to) })
		f.haptic("selection")
	}
	// The system's magnifier is in the window's DIPs, which a zoom scales.
	at := e.windowPoint(Point{x, y + float32(t.grabDY)})
	f.touchSurface(func(s platform.TouchSurface) { s.ShowMagnifier(float64(at.X), float64(at.Y)) })
	t.caretAt = f.now()
	e.mark(e.root, dirtyPaint)
	e.wake()
}

func (f *fingers) dragReadOnlyHandle(x, y float32) {
	e, t := f.e, &f.tx
	sc, tn, from, to, selected := f.readOnlySelection(t.id)
	if !selected {
		return
	}
	yTarget := y + float32(t.grabDY)
	if sc != nil {
		pt := sc.textAt(Point{x, yTarget})
		if pt.id == 0 {
			return
		}
		changed := false
		if t.held == handleStart && sc.compare(pt, to) < 0 {
			if pt != from {
				from = pt
				changed = true
			}
		} else if t.held == handleEnd && sc.compare(pt, from) > 0 {
			if pt != to {
				to = pt
				changed = true
			}
		}
		if changed {
			sc.anchor, sc.caret = from, to
			sc.sync()
			f.haptic("selection")
		}
	} else if tn != nil {
		r := e.absRect(tn.id)
		l, top, rr, _ := e.style(tn.id).edges()
		lay := e.shape(tn.id, max(r.W-l-rr, 0))
		if lay == nil {
			return
		}
		p := e.unpose(tn.id, Point{x, yTarget})
		idx := e.ownRune(tn.id, lay.IndexAt(p.X-(r.X+l), p.Y-(r.Y+top)))
		lo, hi := from.at, to.at
		changed := false
		if t.held == handleStart && idx < hi && idx != lo {
			lo, changed = idx, true
		} else if t.held == handleEnd && idx > lo && idx != hi {
			hi, changed = idx, true
		}
		if changed {
			tn.anchor, tn.caret = lo, hi
			e.mark(tn.id, dirtyPaint)
			f.haptic("selection")
		}
	}
	at := e.windowPoint(Point{x, yTarget})
	f.touchSurface(func(s platform.TouchSurface) { s.ShowMagnifier(float64(at.X), float64(at.Y)) })
	e.mark(e.root, dirtyPaint)
	e.wake()
}

// releaseHandle lets go of the handle a finger held: the magnifier goes,
// and the edit menu shows over the selection.
func (f *fingers) releaseHandle() {
	f.tx.held = handleNone
	f.tx.grabDY = 0
	f.touchSurface(func(s platform.TouchSurface) { s.HideMagnifier() })
	f.showEditMenu()
	f.e.mark(f.e.root, dirtyPaint)
	f.e.wake()
}

// showEditMenu shows the system's menu of editing commands over the
// selection of the input with the focus.
func (f *fingers) showEditMenu() {
	e := f.e
	var actions []string
	for _, name := range [...]string{"cut", "copy", "paste", "selectAll"} {
		if e.command(name, false) {
			actions = append(actions, name)
		}
	}
	if len(actions) == 0 || e.focused == 0 {
		return
	}
	var x, y float64
	if _, a, b, _, ok := f.handles(); ok {
		switch {
		case a.H <= 0:
			x, y = b.X, b.Y
		case b.H <= 0:
			x, y = a.X, a.Y
		default:
			x, y = (a.X+b.X)/2, a.Y
		}
	} else {
		r := e.absRect(e.focused)
		x, y = float64(r.X+r.W/2), float64(r.Y)
	}
	// The system's menu is in the window's DIPs, which a zoom scales.
	at := f.e.windowPoint(Point{float32(x), float32(y)})
	f.touchSurface(func(s platform.TouchSurface) {
		s.ShowEditMenu(float64(at.X), float64(at.Y), actions)
		f.tx.menu, f.tx.menuFocus = true, e.focused
	})
}

// hideEditMenu takes the system's edit menu away, where it shows.
func (f *fingers) hideEditMenu() {
	if !f.tx.menu {
		return
	}
	f.tx.menu = false
	f.touchSurface(func(s platform.TouchSurface) { s.HideEditMenu() })
}

// textDown notes what has the focus as a finger lands, with its
// selection, and takes the edit menu away, as a finger landing does.
func (f *fingers) textDown(x, y float32) {
	e, t := f.e, &f.tx
	t.tapFocus, t.tapTextTarget, t.tapMenu, t.tapSel = e.focused, 0, t.menu, platform.TextRange{}
	if e.focused != 0 && e.n(e.focused).flags&flagTextInput != 0 {
		if c := f.textClient(); c != nil {
			t.tapSel = c.Selection().Range
		}
	}
	for id := e.deepHit(Point{x, y}); id != 0; id = e.n(id).parent {
		if e.n(id).flags&flagTextInput != 0 {
			t.tapTextTarget = id
			break
		}
	}
	f.hideEditMenu()
}

// textTapped follows a finger's tap, once the window took it: on a text
// input, which it placed the caret of, the caret's handle shows, and
// tapped again on the caret (or with a non-empty selection), the menu of
// what can be done there, unless it showed as the finger landed.
func (f *fingers) textTapped() {
	e, t := f.e, &f.tx
	id := e.focused
	if id == 0 || e.n(id).flags&flagTextInput == 0 {
		return
	}
	// Controls with KeepFocus leave e.focused on the text input even though
	// the finger tapped another control; do not trigger the text edit menu.
	if t.tapTextTarget != id {
		return
	}
	c := f.textClient()
	if c == nil {
		return
	}
	t.id, t.gen = id, e.n(id).gen
	t.caretAt = f.now()
	sel := c.Selection().Range
	if !t.tapMenu && (sel.Start != sel.End || id == t.tapFocus && sel == t.tapSel) {
		f.showEditMenu()
	}
	e.mark(e.root, dirtyPaint)
	if overscrollKind == overscrollStretch {
		// The caret's handle goes after a while.
		e.schedule(caretHandleFor, func() { e.mark(e.root, dirtyPaint); e.wake() })
	}
	e.wake()
}

// wordChosen follows a long press choosing a word of the input or selectable
// text id: its handles show, and the edit menu.
func (f *fingers) wordChosen(id nodeID) {
	e, t := f.e, &f.tx
	if id == 0 || e.focused != id {
		return
	}
	t.id, t.gen = id, e.n(id).gen
	t.caretAt = f.now()
	f.showEditMenu()
	e.mark(e.root, dirtyPaint)
}

// selectsWord reports whether id is a text that can be selected, alone
// (Selectable) or in a Selectable container, whose word a finger held on
// it chooses.
func (e *engine) selectsWord(id nodeID) bool {
	if e.n(id).kind != kindText {
		return false
	}
	if tn, ok := e.ext[id].widgetOf().(*textNode); ok && tn.selectable {
		return true
	}
	return e.scopeOfText(id) != nil
}

// typed hides the caret's handle and the edit menu as keys type, or a
// command edits: what they point at moved.
func (f *fingers) typed() {
	if f.tx.id == 0 && !f.tx.menu {
		return
	}
	f.tx.caretAt = time.Time{}
	f.hideEditMenu()
	f.e.mark(f.e.root, dirtyPaint)
}
