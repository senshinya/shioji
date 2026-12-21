package ui

import (
	"math"
	"slices"
	"time"

	"github.com/egoist/mygo/internal/reactive"
	"github.com/egoist/mygo/style"
)

// A virtual container makes only the rows in its view, and a few beyond
// its edges (overscan): of a million rows, a few dozen are nodes. It lays
// them out itself (flagVirtual), as the engine's flex layout would lay out
// a column of them, but from where it is scrolled to rather than from its
// first row, and places them in its own box rather than in a content box
// that scrolls: its offset among millions of rows is a float64, which a
// float32 offset of the engine's could not tell apart by the DIP.
//
// It keeps its place by a row, its anchor, and how far the anchor's top
// is above its view's, rather than by an offset into its content: rows
// above may change height as they are measured, and rows may come and go,
// while those in view stay where they are. Scrolling moves the anchor and
// marks the container dirtyWindow, which neither lays out nor marks
// anything else: the layout pass then places the rows in view again,
// makes those coming into it and drops those leaving it. A row is made
// once while it shows, keyed: when the items change, the rows of the keys
// that stay are kept.

// virtualLayout is what lays out the children of a flagVirtual node.
type virtualLayout interface {
	// contentSize returns the size of what the container holds, known or
	// estimated, without measuring its rows.
	contentSize() (w, h float32)
	// layout places the rows in view in the node's box, as laid out,
	// making and dropping rows; full says the node itself laid out anew.
	layout(full bool)
	// reveal scrolls to show the part of the content at y, h high, in the
	// node's box.
	reveal(y, h float32)
	// bar returns where the view is in the content, how high the content
	// is, and how high the view, for the scroll bar.
	bar() (off, content, view float64)
	// Resolve pending changes to the reading anchor before a scroll.
	syncBeforeScroll()
}

// virtualOverscan is how many rows a virtual container makes beyond each
// edge of its view, for Tab to reach and assistive technology to read.
const virtualOverscan = 2

// virtualMaxRows bounds the rows a virtual container makes, against a
// view as high as all its rows, in a parent that does not bound it.
const virtualMaxRows = 4096

// vrow is a row a virtual container made.
type vrow[T any, K comparable] struct {
	v    *virtual[T, K]
	key  K
	item T
	i    int
	// of is how many rows there were as the row was placed (placed):
	// assistive technology reads it with its index.
	of    int
	node  nodeID
	owner *reactive.Owner
	// idx is the row's index for those reading it, made as one does.
	idx *reactive.Signal[int]
	// pass is the layout that last placed it, made the generation of the
	// items it was made or kept from.
	pass, made uint32
	// at is where it was last placed in the view, as of the generation
	// seen, for MoveAnimation.
	at   float32
	seen uint32
	// moved is the layout that placed it first after the items changed,
	// and slid how far from its place it showed then; fresh is the layout
	// that placed it first, for MoveAnimation.
	moved, fresh uint32
	slid         float32
	// revealOff is the leading clip offset currently applied to the row's
	// direct children by a FromEnd ListReveal.
	revealOff float32
}

// An anchor's mode also owns its initialization boundary. A released anchor
// cannot retain sent-message semantics or a half-initialized reading glide.
type listAnchorMode uint8

const (
	listAnchorNone listAnchorMode = iota
	listAnchorFixed
	listAnchorUntilEnd
	listAnchorReadingPending
	listAnchorReading
	listAnchorRevealPending
	listAnchorReveal
	listAnchorSendingPending
	listAnchorSending
	listAnchorEndPending
	listAnchorEnd
)

func (r *vrow[T, K]) index() int {
	if r.idx == nil {
		r.idx = reactive.NewSignal(r.i)
	}
	return r.idx.Get()
}

func (r *vrow[T, K]) selected() bool {
	if r.v.selected == nil {
		return false
	}
	return r.v.selected(r.key)
}

func (r *vrow[T, K]) element() Element {
	return Element{c: r.v.c, id: r.node, gen: r.v.e.n(r.node).gen}
}

// virtual is a virtual container of rows of items of type T keyed by K.
type virtual[T any, K comparable] struct {
	e  *engine
	c  *Context
	id nodeID
	// owner is the component's, which the rows' owners are made under.
	owner *reactive.Owner
	// wasEmpty is whether it had no rows as the children given it
	// besides them were last laid out (arrangeListExtras).
	wasEmpty bool

	// n is how many rows there are, at returns the item of one and keyOf
	// its key; same reports whether two items show the same, nil when the
	// row of an item is made anew whenever the items change.
	n     int
	at    func(i int) T
	keyOf func(T) K
	same  func(a, b T) bool
	// gen counts the changes of the items.
	gen uint32
	// mount makes the content of a row in its node.
	mount func(r *vrow[T, K])
	// placed, when set, is told of a row's index, as it is made and when
	// it changes, for what assistive technology reads of it.
	placed func(r *vrow[T, K])
	// sized, when set, is told of the width of the view before the rows
	// are placed, as GridView fits its columns to it.
	sized func(w float32)
	// selected reports whether the row of a key is chosen, following it.
	selected func(K) bool
	// move, when set, glides rows to their places as the items change
	// (ListElement.MoveAnimation).
	move *Animation
	// rowStyle is the base style of a row's node, and role its role.
	rowStyle uint32
	role     AccessRole

	// fixed is every row's height, 0 for rows measured; hs holds the
	// heights measured. spaced, when set, is fixed at the default
	// Spacing, which fixed follows the theme's from (a Table's rows).
	fixed    float32
	spaced   float32
	hs       rowHeights
	overscan int

	// The place: the anchor row, of anchorKey when keyed, and how far its
	// top is above the view's.
	anchor int
	off    float64
	// upLeft is wheel-up travel the last walk could not measure past
	// the mount cap, applied again next layout.
	upLeft    float64
	anchorKey K
	keyed     bool
	// keepOffset keeps the anchor row's index, rather than its item, as
	// the items change (ListElement.KeepOffset).
	keepOffset bool
	// want is a row to show, at align (0 for as little scrolling as
	// shows it), -1 for none.
	want      int
	wantAlign style.Alignment
	// wantPart, when set, shows the part of row want from wantY down,
	// wantH high, rather than the row (reveal).
	wantPart     bool
	wantEnd      bool
	wantY, wantH float32
	// wantFrames counts re-aims of a capped walk: while estimates stood
	// in for measured rows, the want stays pending for the next layout.
	wantFrames int
	// walkCapped says a walk up in this layout estimated rows past the
	// cap of rows it makes (measuredHeight), and rewalk that one in the
	// layout before did: this one re-aims it.
	walkCapped, rewalk bool
	// stale says the items changed since the rows were placed, and
	// entering that the rows being placed are so, which come in with
	// their Enter (rowsEnter), unlike rows scrolled into view.
	stale, entering bool

	// follow keeps the end in view as rows come or grow while the view
	// shows it (FollowEnd); following says it shows it, as the last
	// layout left it, and userMoved that the user or the app scrolled
	// since. glide makes it glide there (FollowAnimation): lagFrom is how
	// far below their places the rows showed at glideAt (above them
	// below 0), going to 0 over glideFor, and ends the end as the last
	// layout left it. Each layout of a frame starts from the glide and
	// the end as the frame before left them (frameAt, the Was fields).
	// endsFrom is the first of the rows at the end followEnd measured.
	// atEndSig tells whether the view shows the end, made as one asks
	// (AtEnd), and atEndDue that it waits to hear of a change once the
	// frame laid out.
	follow, following, userMoved bool
	followPaused                 bool
	followThreshold, followPull  float32
	followPullAt                 time.Time
	disclosure                   *disclosureAnchor
	gliding, atEndDue            bool
	glide                        *Animation
	followLag                    track
	followLagWas                 track
	ends, endsWas                followMark[K]
	endsFrom                     int
	frameAt                      time.Time
	atEndSig                     *reactive.Signal[bool]
	followingEndSig              *reactive.Signal[bool]
	followingEndDue              bool
	// Transcript motion engine: pinned/reading/reveal/sent/end anchor modes,
	// structural skip-anchor predicate, sibling EndOverlay, and ListReveal ranges.
	anchorMode        listAnchorMode
	pinRow            int
	pinKey            K
	pinKeyed          bool
	pinY              float64
	pinTarget         float64
	pinAnimation      Animation
	pinGlide          track
	pinWithinContent  bool
	pinStartRow       int
	pinEndBase        int
	pinEndTop         float64
	pinRevealFirst    int
	pinRevealEnd      int
	pinRevealTop      float32
	pinRevealBottom   float32
	skipAnchor        func(row int) bool
	endOverlay        Element
	endOverlayH       float32
	endOverlayRelease float32
	reveals           []ListReveal
	extraBottom       float64
	wroteY            float64
	// keep, when set, returns the rows made and kept whether they are in
	// view or not (Keep).
	keep func() []int
	// hold, when set, names a point of a row the view keeps where it is
	// as rows above it change height (HoldRow), and held is where the
	// last layout left it.
	hold func() (int, float32, bool)
	held *heldPoint[K]
	// header reports whether row i heads a section (Header): the header
	// of the section at the top stays there, stuck, while its rows
	// scroll under it, until the next header pushes it away.
	header func(i int) bool
	stuck  *vrow[T, K]
	// side is what scrolls sideways (sideScroll), made by RowWidth.
	side *sideScroll
	// laidRow, when set, is told of a row placed and laid out in the view,
	// as a table pins its frozen cells; dropped of a row that went.
	laidRow func(r *vrow[T, K])
	dropped func(r *vrow[T, K])
	// swept, when set, is told once a layout dropped the rows that went,
	// as GridView drops then the cells no row took.
	swept func()
	// end calls EndReached as the user's scrolling brings the rows in
	// view near the end.
	end *endReach
	// cursor, when set, returns the row the keys move from, which has
	// assistive technology's focus while the view has the keyboard's.
	cursor func() (int, bool)
	// choose, when set, chooses row i as assistive technology focusing
	// it does, and reports whether it did.
	choose func(i int) bool

	// whileShown, when set, reports whether row i is made only while it
	// shows inside the clips around the view, or nearly
	// (ListElement.MadeWhileShown); shownH holds such rows' heights by
	// key, as they were last made, for while they are not. cover, which
	// coverFor sets as the rows are placed, is the part of the view whose
	// such rows are made, from the top of its content.
	whileShown func(i int) bool
	shownH     map[K]float32
	shownSum   float64
	shownCount int
	coverFor   func(top float32)
	cover      [2]float64

	rows  map[K]*vrow[T, K]
	order []*vrow[T, K]
	pass  uint32
	// What the last layout found: the rows in view, the size of the view,
	// the gap between rows, the height of the content, and whether the
	// view shows the end.
	first, last int
	w, h, gap   float32
	content     float64
	atEnd       bool
	laid        bool
	// land is a ScrollTo's glide to row landRow, of landKey, at
	// landAlign: where the glide ends, the row lands as the heights then
	// known put it, following its item as the items change on the way.
	land           *track
	landRow        int
	landKey        K
	landAlign      style.Alignment
	landPart       bool
	landY, landH   float32
}

func (v *virtual[T, K]) anchored() bool { return v.anchorMode != listAnchorNone }
func (v *virtual[T, K]) sentAnchor() bool {
	return v.anchorMode == listAnchorSendingPending || v.anchorMode == listAnchorSending
}
func (v *virtual[T, K]) revealAnchor() bool {
	return v.anchorMode == listAnchorRevealPending || v.anchorMode == listAnchorReveal
}
func (v *virtual[T, K]) endAnchor() bool {
	return v.anchorMode == listAnchorEndPending || v.anchorMode == listAnchorEnd
}
func (v *virtual[T, K]) animatedAnchor() bool {
	return v.sentAnchor() || v.endAnchor() || v.revealAnchor() ||
		v.anchorMode == listAnchorReadingPending || v.anchorMode == listAnchorReading
}
func (v *virtual[T, K]) anchorPending() bool {
	return v.anchorMode == listAnchorReadingPending || v.anchorMode == listAnchorRevealPending ||
		v.anchorMode == listAnchorSendingPending || v.anchorMode == listAnchorEndPending
}
func (v *virtual[T, K]) beginAnchor() {
	switch v.anchorMode {
	case listAnchorReadingPending:
		v.anchorMode = listAnchorReading
	case listAnchorRevealPending:
		v.anchorMode = listAnchorReveal
	case listAnchorSendingPending:
		v.anchorMode = listAnchorSending
	case listAnchorEndPending:
		v.anchorMode = listAnchorEnd
	}
}
func (v *virtual[T, K]) isFollowingEnd() bool {
	return v.follow && (!v.laid || v.following || v.sentAnchor() || v.endAnchor() ||
		v.disclosure != nil && v.anchored() && v.atEnd)
}
func (v *virtual[T, K]) syncFollowingEndNow() {
	if v.followingEndSig != nil {
		if top == &outside && v.e != nil {
			v.e.handle(func() { v.followingEndSig.Set(v.isFollowingEnd()) })
		} else {
			v.followingEndSig.Set(v.isFollowingEnd())
		}
	}
}
func (v *virtual[T, K]) followLagActive() bool {
	return v.followLag.moving || v.followLag.pending || math.Abs(v.followLag.value[0]) > 0.01
}

// newVirtual makes a virtual container in c, of no rows yet.
func newVirtual[T any, K comparable](c *Context, keyOf func(T) K, style style.Attr) (*virtual[T, K], Element) {
	el := c.add(kindBox).baseStyle(style)
	e := c.e
	v := &virtual[T, K]{
		e: e, c: c, id: el.id, owner: reactive.CurrentOwner(), keyOf: keyOf,
		rows: map[K]*vrow[T, K]{}, want: -1, overscan: virtualOverscan, role: RoleListItem,
	}
	v.hs.def = float64(lineHeight(e) + 8)
	e.n(el.id).flags |= flagVirtual
	x := e.x(el.id)
	x.virt = v
	x.onScroll = v.scroll
	reactive.OnCleanup(func() {
		for _, r := range v.rows {
			r.owner.Dispose()
		}
	})
	return v, el
}

// activeNode returns the node of the row the keys move from, if made.
func (v *virtual[T, K]) activeNode() nodeID {
	if v.cursor == nil {
		return 0
	}
	i, ok := v.cursor()
	if !ok || i >= v.n {
		return 0
	}
	if r := v.rows[v.keyOf(v.at(i))]; r != nil && r.pass == v.pass {
		return r.node
	}
	return 0
}

// choosesRows reports whether focusing a row chooses it (focusRow).
func (v *virtual[T, K]) choosesRows() bool { return v.choose != nil }

// focusRow chooses the row of node id, as assistive technology focusing
// it does.
func (v *virtual[T, K]) focusRow(id nodeID) bool {
	if v.choose == nil {
		return false
	}
	for _, r := range v.rows {
		if r.node == id && r.pass == v.pass {
			return v.choose(r.i)
		}
	}
	return false
}

// setItems shows n rows, whose items at gives.
func (v *virtual[T, K]) setItems(n int) {
	v.count(n)
	v.e.mark(v.id, dirtyWindow|dirtyPaint|dirtyAccess)
}

// count makes it n rows, to be placed as they are next.
func (v *virtual[T, K]) count(n int) {
	v.n = n
	v.gen++
	v.stale = true
	if v.wantEnd && n > 0 {
		v.want, v.wantAlign, v.wantPart = n-1, style.End, false
	}
}

// naturalTotal returns the height of the rows alone, excluding EndOverlay and
// temporary reading space.
func (v *virtual[T, K]) naturalTotal() float64 {
	if v.n == 0 {
		return 0
	}
	if v.fixed > 0 {
		return float64(v.n)*float64(v.fixed+v.gap) - float64(v.gap)
	}
	v.hs.n = v.n
	return v.hs.top(v.n, float64(v.gap)) - float64(v.gap)
}

// total returns the height of the content, including EndOverlay and any
// temporary reading space.
func (v *virtual[T, K]) total() float64 {
	return v.naturalTotal() + float64(v.endOverlayH) + v.extraBottom
}

func (v *virtual[T, K]) readingSpace() float32 { return float32(v.extraBottom) }

// top returns where row i starts in the content (accounting for reveals).
func (v *virtual[T, K]) top(i int) float64 {
	if v.fixed > 0 {
		return float64(i) * float64(v.fixed+v.gap)
	}
	v.hs.n = v.n
	return v.hs.top(i, float64(v.gap))
}

// naturalTop returns where row i starts without reveals.
func (v *virtual[T, K]) naturalTop(i int) float64 {
	if v.fixed > 0 {
		return float64(i) * float64(v.fixed+v.gap)
	}
	v.hs.n = v.n
	return v.hs.naturalTop(i, float64(v.gap))
}

// height returns the visible height of row i, known or estimated (accounting for reveals).
func (v *virtual[T, K]) height(i int) float64 {
	if v.fixed > 0 {
		return float64(v.fixed)
	}
	return v.hs.height(i)
}

// naturalHeight returns the unclipped height of row i, known or estimated.
func (v *virtual[T, K]) naturalHeight(i int) float64 {
	if v.fixed > 0 {
		return float64(v.fixed)
	}
	return v.hs.naturalHeight(i)
}

// step returns the allocated vertical advance of row i, including gap.
func (v *virtual[T, K]) step(i int) float64 {
	if v.fixed > 0 {
		return float64(v.fixed) + float64(v.gap)
	}
	return v.hs.step(i, float64(v.gap))
}

// nextVisible skips hidden reveal rows in direction (+1 or -1).
func (v *virtual[T, K]) nextVisible(i, direction int) int {
	if v.fixed > 0 || len(v.hs.reveals) == 0 || i < 0 || i >= v.n {
		return i
	}
	return v.hs.nextVisible(i, direction)
}

// rowAt returns the row at y in the content.
func (v *virtual[T, K]) rowAt(y float64) int {
	if v.n == 0 {
		return 0
	}
	if v.fixed > 0 {
		return max(0, min(int(y/float64(v.fixed+v.gap)), v.n-1))
	}
	v.hs.n = v.n
	return max(0, min(v.hs.rowAt(y, float64(v.gap)), v.n-1))
}

func (v *virtual[T, K]) contentSize() (float32, float32) {
	return 0, float32(v.total())
}

func (v *virtual[T, K]) bar() (float64, float64, float64) {
	return max(0, v.top(v.anchor)+v.off), v.total(), float64(v.h)
}

// moveTo puts the top of the view at y in the content.
func (v *virtual[T, K]) moveTo(y float64) {
	y = max(y, 0)
	v.anchor = v.rowAt(y)
	v.off = max(y-v.top(v.anchor), 0)
	v.keyed = false
}

// rowPlace returns the row at the top of the view and how far into it
// the view starts, which a ScrollState keeps.
func (v *virtual[T, K]) rowPlace() (int, float64) { return v.anchor, v.off }

// setRowPlace shows row i at the top of the view, off DIPs into it.
func (v *virtual[T, K]) setRowPlace(i int, off float64) {
	v.anchorMode = listAnchorNone
	v.extraBottom = 0
	v.anchor, v.off, v.keyed = max(i, 0), max(off, 0), false
	v.upLeft = 0
	v.dropRetained()
	v.e.stopWheel(v.id) // the app takes over from the wheel
	v.syncFollowingEndNow()
	v.e.mark(v.id, dirtyWindow|dirtyPaint|dirtyAccess)
}

func (v *virtual[T, K]) syncBeforeScroll() {
	if v.stale {
		// The items changed since the rows were placed, as older messages
		// load in the frame the user scrolls. Find the anchor's item first.
		v.sync()
	}
}

// A wheel has no portable gesture boundary. Touch pans supply an explicit
// start. Count input once, before wheel interpolation and elastic overscroll.
type followGesture interface {
	followDelta(dy float32, wheel bool) float32
}

func (v *virtual[T, K]) followDelta(dy float32, wheel bool) float32 {
	if v.followThreshold <= 0 {
		return dy
	}
	now := v.e.clock()
	if wheel && now.Sub(v.followPullAt) > 170*time.Millisecond {
		v.followPull = 0
	}
	if dy >= 0 || v.userMoved || !v.isFollowingEnd() {
		v.followPull = 0
		return dy
	}
	// Reading space under a newly sent row isn't scrollable history.
	if v.total()-v.extraBottom <= float64(v.h)+.5 || v.top(v.anchor)+v.off <= 0 {
		v.followPull = 0
		return 0
	}
	v.followPullAt = now
	v.followPull += dy
	if -v.followPull < v.followThreshold {
		return 0
	}
	dy, v.followPull = v.followPull, 0
	return dy
}

// scrollBy moves the view by dy, as far as the content goes as known.
func (v *virtual[T, K]) scrollBy(dy float64) bool {
	if dy != 0 && v.anchorMode == listAnchorEnd && !v.pinWithinContent {
		// Keep settling while a gesture is still inside the temporary tail.
		// Releasing it here would jump the viewport to the real end.
		curOff := max(0, v.top(v.anchor)+v.off)
		end := max(0, curOff+v.pinY-v.pinGlide.target[0])
		if curOff+dy > end {
			return true
		}
	}
	if dy > 0 && v.endAnchor() {
		// Scrolled toward the end an animated end-glide is already heading to.
		if v.anchorMode == listAnchorEnd {
			v.pinGlide.advance(v.e.now)
			v.pinGlide.value[0] = max(v.pinGlide.target[0], v.pinGlide.value[0]-dy)
			if v.pinGlide.value[0] <= v.pinGlide.target[0]+0.5 {
				v.pinGlide.jump([]float64{v.pinGlide.target[0]}, v.e.now)
			} else if v.pinGlide.curve && v.pinGlide.moving && v.pinGlide.duration > 0 {
				tt := min(1, max(0, v.e.now.Sub(v.pinGlide.start).Seconds()/v.pinGlide.duration.Seconds()))
				p := float64(v.pinGlide.ease(float32(tt)))
				if p >= 1-1e-4 {
					v.pinGlide.jump([]float64{v.pinGlide.target[0]}, v.e.now)
				} else {
					v.pinGlide.from[0] = (v.pinGlide.value[0] - v.pinGlide.target[0]*p) / (1 - p)
				}
			}
			v.pinY = v.pinGlide.value[0]
		}
		v.e.mark(v.id, dirtyWindow|dirtyPaint|dirtyAccess)
		return true
	}
	if dy > 0 && v.following && v.followLagActive() {
		// Toward the end of a glide to it: consume lag and follow on.
		v.followLag.advance(v.e.now)
		if v.followLag.value[0] > 0.5 {
			v.followLag.value[0] = max(0, v.followLag.value[0]-dy)
			if v.followLag.value[0] <= 0.5 {
				v.followLag = track{}
			}
			v.frameAt = time.Time{}
			v.e.mark(v.id, dirtyWindow|dirtyPaint|dirtyAccess)
			return true
		}
	}
	v.off -= v.upLeft
	v.upLeft = 0
	if v.land == nil {
		v.dropRetained()
	}
	if v.n == 0 || dy == 0 {
		return false
	}
	v.syncBeforeScroll()
	curOff := v.top(v.anchor) + v.off
	if dy < 0 && curOff <= 0 && !v.anchored() {
		return false
	}
	if dy > 0 && v.atEnd && !v.anchored() {
		return false
	}
	if v.anchored() {
		v.disclosure = nil
		if v.sentAnchor() {
			v.followPaused = true
		}
		v.anchorMode = listAnchorNone
		v.extraBottom = 0
		v.syncFollowingEndNow()
	}
	if dy < 0 && curOff <= 0 {
		v.userMoved = true
		v.e.mark(v.id, dirtyWindow|dirtyPaint|dirtyAccess)
		return false
	}
	if dy > 0 && v.atEnd {
		if v.followPaused {
			v.followPaused = false
		}
		v.userMoved = true
		v.e.mark(v.id, dirtyWindow|dirtyPaint|dirtyAccess)
		return false
	}
	topMax := max(0, v.total()-float64(v.h))
	if v.followPaused && topMax > 0 && curOff+dy >= topMax-0.5 && dy > 0 {
		v.followPaused = false
	}
	if dy > float64(v.h)*4 || -dy > float64(v.h)*4 {
		// Far: from the offsets known and estimated. To the end as
		// estimated or past it, as End does, the last row shows at the
		// bottom, measured as the rows are placed.
		if to := curOff + dy; dy > 0 && to >= topMax-0.5 {
			v.want, v.wantAlign, v.wantPart, v.wantFrames = v.n-1, style.End, false, 0
		} else {
			v.moveTo(to)
		}
	} else {
		// Near: row by row from the anchor, so that rows measured since
		// they were estimated do not move the view.
		v.off += dy
		for v.anchor < v.n-1 && v.off >= v.step(v.anchor) {
			next := v.nextVisible(v.anchor+1, 1)
			if next >= v.n {
				break
			}
			v.off -= v.top(next) - v.top(v.anchor)
			v.anchor = next
		}
		if v.anchor == 0 {
			v.off = max(v.off, 0)
		}
		// Up past the anchor, v.off is left below 0: the rows placed
		// next measure the rows above as they come to them, which may be
		// far from their estimate.
		v.keyed = false
	}
	v.userMoved = true
	v.e.mark(v.id, dirtyWindow|dirtyPaint|dirtyAccess)
	return true
}

// scroll is the container's wheel: it scrolls, and reports whether it
// could, so that what is around it scrolls at its ends.
func (v *virtual[T, K]) scroll(dx, dy float32) bool {
	// The wheel, a finger or the keys take over from a ScrollTo on its
	// way, which scrolls it in frames through scrollFor, and from the
	// notches of a wheel on their way (wheelBy).
	v.e.stopScroll(v.id)
	v.e.stopWheel(v.id)
	v.dropRetained()
	if v.side != nil {
		if v.e.mods&Shift != 0 && dx == 0 {
			// Shift turns the wheel sideways.
			dx, dy = dy, 0
		}
		if dx != 0 && v.side.scrollBy(v, dx) {
			v.noteUser()
			return true
		}
	}
	if v.scrollBy(float64(dy)) {
		v.noteUser()
		return true
	}
	return false
}

// notch returns how far a notch of the wheel of dx, dy scrolls the rows,
// as scroll would take it: sideways where they can go, else down, and
// 0, 0 where they cannot move, so that what is around them scrolls.
func (v *virtual[T, K]) notch(dx, dy float32) (float32, float32) {
	if v.side != nil {
		if v.e.mods&Shift != 0 && dx == 0 {
			// Shift turns the wheel sideways.
			dx, dy = dy, 0
		}
		if dx != 0 {
			w, rtl := v.sideView()
			sx := dx
			if rtl {
				sx = -sx
			}
			if to := max(min(v.side.sx+sx, v.side.room(w)), 0); to != v.side.sx {
				return dx, 0
			}
		}
	}
	switch {
	case dy == 0, v.n == 0:
		return 0, 0
	case dy > 0 && (!v.atEnd || v.endAnchor() || v.following && v.followLagActive()),
		dy < 0 && (v.top(v.anchor)+v.off > 0 || v.anchored()):
		return 0, dy
	}
	return 0, 0
}

// wheelAt returns where the rows are scrolled, sideways as the wheel
// turns (wheelBy) and down, for the notches of a wheel on their way.
func (v *virtual[T, K]) wheelAt() (float32, float32) {
	var x float32
	if v.side != nil {
		x = v.side.sx
		if _, rtl := v.sideView(); rtl {
			x = -x
		}
	}
	off, _, _ := v.bar()
	return x, float32(off)
}

// wheelBy scrolls the rows by dx, dy of the notches of a wheel on their
// way, as scroll does, and reports whether they moved.
func (v *virtual[T, K]) wheelBy(dx, dy float32) bool {
	v.dropRetained()
	moved := false
	if dx != 0 && v.side != nil {
		moved = v.side.scrollBy(v, dx)
	}
	if dy != 0 && v.scrollBy(float64(dy)) {
		moved = true
	}
	if moved {
		v.noteUser()
	}
	return moved
}

// scrollFor scrolls the rows dy down for a ScrollTo on its way, which is not
// the user's scrolling.
func (v *virtual[T, K]) scrollFor(dy float32) {
	v.scrollBy(float64(dy))
}

func (v *virtual[T, K]) reveal(y, h float32) {
	switch {
	case y < 0:
		v.scrollBy(float64(y))
	case y+h > v.h:
		v.scrollBy(float64(min(y+h-v.h, y)))
	}
}

// glideTo scrolls to row i at align, as show does, gliding there as a
// says: to where the heights known put it, the row landing where its own
// put it as the glide ends.
func (v *virtual[T, K]) glideTo(i int, align style.Alignment, a []Animation) {
	e := v.e
	v.anchorMode = listAnchorNone
	v.extraBottom = 0
	v.syncFollowingEndNow()
	if len(a) == 0 || e.reduceMotion || e.instant || !v.laid || i < 0 || i >= v.n {
		v.show(i, align)
		return
	}
	off, total, view := v.bar()
	effView := max(0, view-float64(v.endOverlayH))
	top, h := v.top(i), v.height(i)
	var y float64
	switch align {
	case style.Start:
		y = top
	case style.End:
		y = top + h - effView
	case style.Center:
		y = top + h/2 - effView/2
	default:
		switch {
		case top < off:
			y = top
		case top+h > off+effView:
			y = min(top+h-effView, top)
		default:
			return
		}
	}
	y = max(0, min(y, total-view))
	e.scrollTo(v.id, 0, float32(y), a)
	if m := e.ext[v.id].motion; m != nil && m.tracks[propScroll] != nil {
		v.land, v.landRow, v.landKey, v.landAlign, v.landPart = m.tracks[propScroll], i, v.keyOf(v.at(i)), align, false
	}
}

// glideReveal glides to reveal the [ry, ry+rh] vertical slice of row i.
func (v *virtual[T, K]) glideReveal(i int, ry, rh float32, a []Animation) {
	e := v.e
	off, total, view := v.bar()
	effView := max(0, view-float64(v.endOverlayH))
	top := v.top(i)
	lo, hi := top+float64(ry), top+float64(ry+rh)
	var y float64
	switch {
	case lo < off:
		y = lo
	case hi > off+effView:
		y = min(hi-effView, lo)
	default:
		return
	}
	y = max(0, min(y, max(total-view, 0)))
	e.scrollTo(v.id, 0, float32(y), a)
	if m := e.ext[v.id].motion; m != nil && m.tracks[propScroll] != nil {
		v.land, v.landRow, v.landKey, v.landPart, v.landY, v.landH = m.tracks[propScroll], i, v.keyOf(v.at(i)), true, ry, rh
	}
}

// landed shows the row a glide went to once it ends there, not when
// the wheel or another scroll stopped it on its way.
func (v *virtual[T, K]) landed() {
	if m := v.e.ext[v.id].motion; m != nil && m.tracks[propScroll] == v.land {
		return
	}
	if !v.land.moving && !v.land.pending && v.landRow < v.n {
		if v.landPart {
			v.want, v.wantPart, v.wantY, v.wantH, v.wantFrames = v.landRow, true, v.landY, v.landH, 0
		} else {
			v.want, v.wantAlign, v.wantPart, v.wantFrames = v.landRow, v.landAlign, false, 0
		}
	}
	v.land = nil
}

// show scrolls to row i at align when the rows are next placed: Start
// shows it at the top, End at the bottom, Center in the middle, and 0 as
// little scrolling as shows it.
func (v *virtual[T, K]) show(i int, align style.Alignment) {
	v.anchorMode = listAnchorNone
	v.extraBottom = 0
	v.takeOver()
	v.want, v.wantAlign, v.wantPart, v.wantEnd, v.wantFrames = i, align, false, false, 0
	v.syncFollowingEndNow()
	v.e.mark(v.id, dirtyWindow|dirtyPaint|dirtyAccess)
}

func (v *virtual[T, K]) keepRow(row int, y float32) {
	v.disclosure = nil
	v.followPull = 0
	v.anchorMode = listAnchorFixed
	v.pinRow, v.pinY = row, float64(y)
	v.pinKeyed = false
	v.pinWithinContent = false
	v.pinGlide = track{}
	v.followPaused = false
	if row >= 0 && row < v.n {
		v.pinKey, v.pinKeyed = v.keyOf(v.at(row)), true
	}
	v.following = false
	v.followLag = track{}
	v.ends.seen = false
	v.endsWas.seen = false
	v.want, v.wantPart, v.wantEnd = -1, false, false
	v.takeOver()
	v.syncFollowingEndNow()
	v.e.mark(v.id, dirtyWindow|dirtyPaint|dirtyAccess)
}

func (v *virtual[T, K]) keepRowWithinContent(row int, y float32) {
	v.keepRow(row, y)
	v.pinWithinContent = true
}

func (v *virtual[T, K]) keepRowRevealWithinContent(row int, y float32, first, end int, topInset, bottomInset float32, anim Animation) {
	// The reveal replaces the temporary click anchor for the same heading.
	disclosure := v.disclosure
	v.keepRowWithinContent(row, y)
	v.disclosure = disclosure
	v.syncFollowingEndNow()
	if first >= end {
		return
	}
	v.anchorMode = listAnchorRevealPending
	v.pinTarget = float64(y)
	v.pinAnimation = anim
	v.pinRevealFirst, v.pinRevealEnd = first, end
	v.pinRevealTop, v.pinRevealBottom = max(0, topInset), max(0, bottomInset)
	v.syncFollowingEndNow()
}

func (v *virtual[T, K]) anchorRow(row int, y float32, anim []Animation) {
	v.keepRow(row, y)
	v.anchorMode, v.pinTarget = listAnchorSending, float64(y)
	v.pinGlide = track{n: 1}
	v.pinGlide.value[0], v.pinGlide.target[0] = float64(y), float64(y)
	if len(anim) > 0 {
		v.anchorMode, v.pinAnimation = listAnchorSendingPending, anim[0]
	}
	v.syncFollowingEndNow()
}

func (v *virtual[T, K]) scrollToRow(row int, y float32, anim Animation) {
	v.keepRow(row, y)
	v.anchorMode, v.pinTarget, v.pinAnimation = listAnchorReadingPending, float64(y), anim
	v.syncFollowingEndNow()
}

func (v *virtual[T, K]) scrollToRowWithinContent(row int, y float32, anim Animation) {
	v.scrollToRow(row, y, anim)
	v.pinWithinContent = true
}

func (v *virtual[T, K]) releaseRow() {
	if v.anchorMode == listAnchorNone {
		return
	}
	v.anchorMode = listAnchorNone
	v.extraBottom = 0
	v.syncFollowingEndNow()
	v.e.mark(v.id, dirtyWindow|dirtyPaint|dirtyAccess)
}

func (v *virtual[T, K]) scrollToEnd(anim []Animation) {
	v.followPull = 0
	v.disclosure = nil
	if len(anim) > 0 {
		v.keepRow(max(0, v.n-1), 0)
		v.pinKeyed = false
		v.pinWithinContent = true
		v.pinStartRow = -1
		v.anchorMode, v.pinAnimation = listAnchorEndPending, anim[0]
		v.syncFollowingEndNow()
		return
	}
	v.anchorMode = listAnchorNone
	v.extraBottom = 0
	v.followPaused = false
	v.following = v.follow
	v.followLag = track{}
	v.ends.seen = false
	v.endsWas.seen = false
	v.syncFollowingEndNow()
	if v.n > 0 {
		v.show(v.n-1, style.End)
	}
	v.wantEnd = true
}

func (v *virtual[T, K]) scrollToEndFromRow(row int, y float32, anim Animation) {
	if anim.Duration <= 0 {
		v.scrollToEnd(nil)
		return
	}
	v.scrollToEnd([]Animation{anim})
	v.want, v.wantPart, v.wantEnd = -1, false, false
	v.pinStartRow, v.pinY, v.pinWithinContent = row, float64(y), false
}

// takeOver stops the notches of a wheel and a ScrollTo on their way, as
// the app or the keys scroll at once, as setting scrollTop stops a smooth
// scroll.
func (v *virtual[T, K]) takeOver() {
	v.e.stopWheel(v.id)
	v.e.stopScroll(v.id)
	v.land = nil
	v.dropRetained()
	v.off -= v.upLeft
	v.upLeft = 0
}

// dropRetained drops a want kept past its first layout, as a capped walk
// up re-aims it (wantFrames): the user's or the app's scrolling takes
// over from the re-aims. A want not yet placed is the app's, which the
// next layout places as before.
func (v *virtual[T, K]) dropRetained() {
	if v.wantFrames > 0 {
		v.want, v.wantPart, v.wantFrames = -1, false, 0
	}
}

// row returns the row of index i, made if it is not, and kept in this
// layout; nil for a second row of a key, which shows nothing.
func (v *virtual[T, K]) row(i int) *vrow[T, K] {
	it := v.at(i)
	k := v.keyOf(it)
	r := v.rows[k]
	if r != nil && r.pass == v.pass && r.i != i {
		return nil // keys must be unique: the first wins
	}
	if r != nil && r.made != v.gen && (v.same == nil || !v.same(r.item, it)) {
		// Its item changed under its key: the row is made anew.
		v.drop(r)
		r = nil
	}
	// kept from items before: what placed tells may have changed with
	// them, as where a tree's item is among its siblings.
	kept := false
	if r == nil {
		r = v.make(i, k, it)
	} else {
		kept = r.made != v.gen
	}
	r.item, r.made = it, v.gen
	if r.i != i || r.of != v.n || kept && v.placed != nil {
		if r.i != i && r.idx != nil {
			r.idx.Set(i)
		}
		r.i, r.of = i, v.n
		if v.placed != nil {
			v.placed(r)
		}
	}
	r.pass = v.pass
	return r
}

// rowsEnter reports whether the rows made now come in with their Enter:
// rows of items that came, not rows scrolled into view.
func (v *virtual[T, K]) rowsEnter() bool { return v.entering }

// make makes the row of item it, index i.
func (v *virtual[T, K]) make(i int, k K, it T) *vrow[T, K] {
	e := v.e
	id := e.alloc(kindBox)
	// In the list before its style, which tells by its parent whether
	// it comes in (s.Enter).
	e.link(v.id, id, 0)
	e.setBase(id, v.rowStyle)
	r := &vrow[T, K]{v: v, key: k, item: it, i: i, of: v.n, node: id, made: v.gen}
	run := func() { r.owner = reactive.NewRoot() }
	if v.owner != nil {
		// Under the component's owner, for the depth that orders effects.
		v.owner.Run(run)
	} else {
		run()
	}
	x := e.x(id)
	x.owner = r.owner
	x.role = v.role
	e.setNodeKey(id, k)
	r.owner.Run(func() { v.c.in(id, 0, func() { v.mount(r) }) })
	if v.placed != nil {
		v.placed(r)
	}
	e.mark(id, e.n(id).dirty)
	v.rows[k] = r
	return r
}

// isRow reports whether c is one of the rows the list made, rather than
// a child given it besides.
func (v *virtual[T, K]) isRow(c nodeID) bool {
	k, ok := v.e.nodeKey(c).(K)
	if !ok {
		return false
	}
	r := v.rows[k]
	return r != nil && r.node == c
}

// empty reports whether the list has no rows to show.
func (v *virtual[T, K]) empty() bool { return v.n == 0 && len(v.rows) == 0 }

func (v *virtual[T, K]) laidEmpty() bool       { return v.wasEmpty }
func (v *virtual[T, K]) setLaidEmpty(was bool) { v.wasEmpty = was }

// drop takes a row away, and disposes what it made.
func (v *virtual[T, K]) drop(r *vrow[T, K]) {
	e := v.e
	if v.rows[r.key] == r {
		delete(v.rows, r.key)
	}
	if e.n(r.node).gen == 0 || e.n(r.node).flags&flagRemoved != 0 {
		return
	}
	if v.dropped != nil {
		v.dropped(r)
	}
	e.detach(r.node)
	e.retire(r.node)
	e.mark(v.id, dirtyPaint|dirtyAccess)
}

// size returns the height row r takes at the view's width: part of it
// as the row collapses (s.Collapse).
func (v *virtual[T, K]) size(r *vrow[T, K]) float32 {
	h := v.full(r)
	if f := v.e.collapsed(r.node); f < 1 {
		h *= f
	}
	if v.fixed == 0 {
		v.hs.setKeyE(r.i, h, r.key, v.gen, v.rowWidth())
	}
	if v.whileShown != nil && v.whileShown(r.i) {
		old, ok := v.shownH[r.key]
		if ok {
			v.shownSum -= float64(old)
		} else {
			v.shownCount++
		}
		v.shownH[r.key] = h
		v.shownSum += float64(h)
	}
	return h
}

// outOfCover reports whether row i, at y in the view (its top, or its
// bottom going up, dir -1), is one made only while it shows and is out of
// the part of the view whose such rows are made (cover), and the height
// it takes: as high as it was last made, or as the rows not measured.
func (v *virtual[T, K]) outOfCover(i int, y float64, dir int) (float64, bool) {
	if v.whileShown == nil || !v.whileShown(i) {
		return 0, false
	}
	k := v.keyOf(v.at(i))
	if r := v.rows[k]; r != nil && r.i == i && (r.pass == v.pass || v.holdsFocus(r)) {
		// Made in this layout, to be measured, it is placed; holding the
		// focus, it is kept.
		return 0, false
	}
	// Its height as last made, or as the rows like it made were, which
	// the heights the list forgets as the items change keep.
	h, set := v.height(i), true
	if known, ok := v.shownH[k]; ok {
		h = float64(known)
	} else if v.shownCount > 0 {
		h = v.shownSum / float64(v.shownCount)
	} else {
		set = false
	}
	if set && v.fixed == 0 {
		v.hs.setKey(i, float32(h), k)
	}
	top := y
	if dir < 0 {
		top = y - h
	}
	if top+h >= v.cover[0] && top <= v.cover[1] {
		return 0, false
	}
	return h, true
}

// full returns the height row r is laid out at: its height at the width
// put lays it out at, whatever its content's widths, which are not
// measured, as a row's text growing would lay it out at its widest and
// narrowest too.
func (v *virtual[T, K]) full(r *vrow[T, K]) float32 {
	if v.fixed > 0 {
		return v.fixed
	}
	return v.e.heightAt(r.node, v.rowWidth(), inf)
}

// put places row r at y in the view, h high.
func (v *virtual[T, K]) put(r *vrow[T, K], x0, y0 float32, y float64, h float32) {
	at := y0 + float32(y)
	if v.move != nil && v.e.motion != nil {
		switch {
		case r.seen == 0:
			// Made now: it may come in with the rows beside it (glideIn).
			r.moved, r.slid, r.fresh = 0, 0, v.pass
		case r.seen != v.gen:
			// The items changed: it glides from where it showed, through
			// the places this layout puts it at.
			r.moved, r.slid = v.pass, 0
		}
		if r.moved == v.pass && r.seen != 0 && r.at != at {
			d := r.at - at
			v.e.motion.slide(v.e, r.node, 0, d, *v.move)
			r.slid += d
		}
	}
	r.at, r.seen = at, v.gen
	v.e.place(r.node, x0, at)
	if f := v.e.collapsed(r.node); f < 1 {
		// Collapsing: laid out at its height, taking h of it.
		v.e.arrange(r.node, v.rowWidth(), v.full(r))
		v.e.collapseBox(r.node, false, h)
	} else {
		v.e.arrange(r.node, v.rowWidth(), h)
	}
	if v.laidRow != nil {
		v.laidRow(r)
	}
}

// putRow places row r at y in the view with natural height h, applying any
// active ListReveal clipping and leading content offset without accumulating
// child offsets across relayouts.
func (v *virtual[T, K]) putRow(r *vrow[T, K], x0, y0 float32, y float64, natural float32) {
	if r.revealOff != 0 {
		for c := v.e.n(r.node).first; c != 0; c = v.e.n(c).next {
			v.e.n(c).y += r.revealOff
		}
		r.revealOff = 0
	}
	if len(v.hs.reveals) == 0 {
		if x := v.e.ext[r.node]; x != nil && x.revealClip {
			x.revealClip = false
			v.e.mark(r.node, dirtyPaint)
		}
		v.put(r, x0, y0, y, natural)
		return
	}
	visible := float32(v.height(r.i))
	offset := float32(v.hs.revealOffset(r.i))
	clips := visible < natural && v.hs.revealClips(r.i)
	v.put(r, x0, y0, y, natural)
	if offset > 0 {
		for c := v.e.n(r.node).first; c != 0; c = v.e.n(c).next {
			v.e.n(c).y -= offset
		}
		r.revealOff = offset
	}
	if visible < natural {
		v.e.n(r.node).h = visible
	}
	if clips {
		x := v.e.x(r.node)
		if !x.revealClip {
			x.revealClip = true
			v.e.mark(r.node, dirtyPaint)
		}
	} else if x := v.e.ext[r.node]; x != nil && x.revealClip {
		x.revealClip = false
		v.e.mark(r.node, dirtyPaint)
	}
}

// glideIn gives the rows made as the items changed, beyond those that
// glide, the glide of the nearest of them: rows coming in above the view
// come down with the rows it showed, rather than show over them. Rows
// made between them show at their places, as the rows around open their
// gap. v.order holds the rows placed, in order.
func (v *virtual[T, K]) glideIn() {
	lo, hi := -1, -1
	for k, r := range v.order {
		if r.moved == v.pass {
			if lo < 0 {
				lo = k
			}
			hi = k
		}
	}
	if lo < 0 {
		return
	}
	for k, r := range v.order {
		var d float32
		switch {
		case r.fresh != v.pass:
			continue
		case k < lo:
			d = v.order[lo].slid
		case k > hi:
			d = v.order[hi].slid
		}
		if d != 0 {
			v.e.motion.slide(v.e, r.node, 0, d, *v.move)
			r.slid = d
		}
	}
}

// rowWidth returns how wide the rows are: the view's, or wider (RowWidth).
func (v *virtual[T, K]) rowWidth() float32 {
	if v.side != nil {
		return max(v.w, v.side.rowW)
	}
	return v.w
}

// holdsFocus reports whether the focus is in row r, or the pointer
// presses it (as a drag choosing rows does), which is then kept while it
// scrolls away.
func (v *virtual[T, K]) holdsFocus(r *vrow[T, K]) bool {
	e := v.e
	if e.virtualText != nil && e.virtualText.releaseFocusRow(v.id, r.node) {
		return false
	}
	for _, at := range [2]nodeID{e.focused, e.pressed} {
		for id := at; id != 0; id = e.n(id).parent {
			if id == r.node {
				return true
			}
			if id == v.id {
				break
			}
		}
	}
	return false
}

// sync follows a change of the items: the anchor stays on its item.
func (v *virtual[T, K]) sync() {
	v.stale = false
	// Where the view was, as the heights known put it, for a scroll on its
	// way to go on from where the anchor goes.
	was := v.top(v.anchor) + v.off
	moved := 0
	if v.keyed && !v.keepOffset && v.n > 0 {
		// Near where it was: rows came or went above, as older messages
		// load. Sorted far away, the view stays where it was.
		if i, ok := v.find(v.anchorKey, v.anchor, false); ok {
			moved = i - v.anchor
			if v.anchorMode == listAnchorEnd {
				v.pinEndBase = max(0, v.pinEndBase+moved)
			}
			v.anchor = i
		}
	}
	if v.fixed == 0 {
		if moved != 0 {
			v.hs.resize(max(v.n, v.hs.n))
			v.hs.shift(moved)
		}
		v.hs.resize(v.n)
		v.hs.pruneKeys(func(i int) any { return v.keyOf(v.at(i)) })
	} else {
		v.hs.resize(v.n)
	}
	if len(v.shownH) > 2*v.n+64 {
		// The heights of rows whose items went.
		live := make(map[K]float32, v.n)
		v.shownSum, v.shownCount = 0, 0
		for i := range v.n {
			k := v.keyOf(v.at(i))
			if h, ok := v.shownH[k]; ok {
				live[k] = h
				v.shownSum += float64(h)
				v.shownCount++
			}
		}
		v.shownH = live
	}
	if v.anchored() {
		if v.endAnchor() {
			v.pinRow = max(0, v.n-1)
		} else if v.pinKeyed && v.n > 0 {
			row, ok := v.find(v.pinKey, v.pinRow, false)
			if !ok {
				v.anchorMode = listAnchorNone
				v.extraBottom = 0
			} else {
				if shift := row - v.pinRow; shift != 0 && v.revealAnchor() {
					v.pinRevealFirst += shift
					v.pinRevealEnd += shift
				}
				v.pinRow = row
			}
		}
	}
	if v.land != nil {
		// A ScrollTo on its way lands on its item, wherever it went.
		if i, ok := v.find(v.landKey, v.landRow, true); ok {
			v.landRow = i
		}
	}
	if m := v.e.ext[v.id].motion; m != nil && m.tracks[propScroll] != nil {
		// A ScrollTo on its way goes on from where the anchor went with
		// its item, by as far as the rows that came or went above it, not
		// back to the offset it had.
		m.tracks[propScroll].shift(1, v.top(v.anchor)+v.off-was)
	}
	// A row holding the focus finds its item again, wherever it went; the
	// others are found by their keys as the rows in view are placed.
	for _, r := range v.rows {
		if r.i >= 0 && r.i < v.n && v.keyOf(v.at(r.i)) == r.key || !v.holdsFocus(r) {
			continue
		}
		if i, ok := v.find(r.key, r.i, true); ok {
			r.i = i
		} else {
			r.i = -1
		}
	}
}

// current returns the index of row r's item among the items as they are
// now, which may have changed since the rows were placed, as a click comes
// between the app's change and the next frame; false if it went.
func (v *virtual[T, K]) current(r *vrow[T, K]) (int, bool) {
	if r.i >= 0 && r.i < v.n && v.keyOf(v.at(r.i)) == r.key {
		return r.i, true
	}
	return v.find(r.key, r.i, true)
}

// find returns the index of the item of key k, looking near i first, and
// then among all with all.
func (v *virtual[T, K]) find(k K, i int, all bool) (int, bool) {
	return findKey(v.n, func(j int) K { return v.keyOf(v.at(j)) }, k, i, all)
}

// findKey returns the index among n of the item of key k, by keyAt,
// looking near i first, and then among all with all.
func findKey[K comparable](n int, keyAt func(int) K, k K, i int, all bool) (int, bool) {
	const near = 10000
	for d := 0; d <= near; d++ {
		if j := i + d; j >= 0 && j < n && keyAt(j) == k {
			return j, true
		}
		if j := i - d; d > 0 && j >= 0 && j < n && keyAt(j) == k {
			return j, true
		}
	}
	if all {
		for j := range n {
			if keyAt(j) == k {
				return j, true
			}
		}
	}
	return 0, false
}

func (v *virtual[T, K]) measureEndOverlay(listW float32) float32 {
	if v.endOverlay.id == 0 || !v.e.alive(v.endOverlay.id, v.endOverlay.gen) {
		return 0
	}
	en := v.e.n(v.endOverlay.id)
	if en.flags&(flagHidden|flagRemoved|flagExiting) != 0 {
		return 0
	}
	oh := v.e.heightAt(v.endOverlay.id, listW, inf)
	if v.e.motion != nil {
		_, oh = v.e.motion.sized(v.e, v.endOverlay.id, listW, oh)
	}
	if f := v.e.collapsed(v.endOverlay.id); f < 1 {
		oh *= f
	}
	return max(oh, 0)
}

// layout places the rows in view.
func (v *virtual[T, K]) layout(full bool) {
	e := v.e
	n := e.n(v.id)
	st := e.style(v.id)
	l, t, r, b := st.edges()
	var under float32
	if xe := e.ext[v.id]; xe != nil {
		under = xe.under
	}
	safeH := max(n.h-under, 0)
	w, h := max(n.w-l-r, 0), max(safeH-t-b, 0)
	if w != v.w && v.sized != nil {
		v.sized(w)
	}
	before := v.content
	v.w, v.h, v.gap = w, h, st.Gap
	if v.spaced > 0 {
		v.fixed = v.spaced * e.spacingOf(v.id)
	}
	v.endOverlayH = v.measureEndOverlay(n.w)
	v.hs.reveals, v.hs.gap = v.reveals, float64(v.gap)
	saved := e.windowing
	e.windowing = v.id
	defer func() { e.windowing = saved }()
	x0 := l
	if v.side != nil {
		x0 -= v.side.left(v.w, e.rtlAt(v.id))
	}
	v.pass++
	v.rewalk, v.walkCapped = v.walkCapped, false
	if v.stale {
		// Rows placed before: the rows made now are of items that came.
		v.entering = v.laid
		defer func() { v.entering = false }()
		v.sync()
	}
	v.hs.n = v.n
	if v.n == 0 {
		v.anchor, v.off = 0, 0
	} else {
		v.anchor = max(0, min(v.anchor, v.n-1))
	}
	// Scrolled up past the anchor: the rows above, measured as they come,
	// so that the rows in view move by as much as the wheel did.
	v.off -= v.upLeft
	v.upLeft = 0
	capped := false
	if !v.anchored() {
		mounts := 0
		for v.off < 0 && v.anchor > 0 {
			if mounts >= virtualMaxRows {
				// Past the cap the walk stops and re-aims next layout:
				// estimates would misland the wheel travel.
				capped = true
				break
			}
			prev := v.nextVisible(v.anchor-1, -1)
			if prev < 0 {
				break
			}
			oldAnchor := v.anchor
			v.anchor = prev
			mounts++
			if row := v.row(v.anchor); row != nil {
				v.size(row)
			}
			if len(v.hs.reveals) > 0 {
				v.off += v.top(oldAnchor) - v.top(v.anchor)
			} else {
				v.off += v.height(v.anchor) + float64(v.gap)
			}
		}
		if capped && v.off < 0 {
			v.upLeft = -v.off // re-aim next layout instead of discarding it
			v.e.schedule(0, func() { v.e.mark(v.id, dirtyWindow) })
		}
		v.off = max(v.off, 0)
	}
	H := float64(h)
	paintH := float64(max(n.h-t-b, 0))
	gap := float64(v.gap)
	padTop := float64(t)
	padBottom := float64(b) + float64(v.endOverlayH)
	boxH := float64(safeH)
	effH := max(0, H-float64(v.endOverlayH))
	// Pre-measure reveal ranges up to their active height cap once per row key.
	var premeasured []*vrow[T, K]
	if v.fixed == 0 && len(v.hs.reveals) > 0 && v.n > 0 {
		for _, reveal := range v.hs.reveals {
			first := max(0, min(reveal.First, v.n))
			end := max(first, min(reveal.End, v.n))
			limit := H
			if reveal.MaxHeight > 0 && reveal.Progress < 1 && float64(reveal.MaxHeight) < limit {
				limit = float64(reveal.MaxHeight)
			}
			skipCached := !reveal.LayoutOnly && (reveal.MaxHeight > 0 || reveal.Progress > 0)
			measured := 0.0
			startIdx, stopIdx, dir := first, end, 1
			if reveal.FromEnd {
				startIdx, stopIdx, dir = end-1, first-1, -1
			}
			for i := startIdx; i != stopIdx && measured < limit; i += dir {
				if !skipCached || !v.hs.knownFor(i, v.keyOf(v.at(i))) {
					if row := v.row(i); row != nil {
						v.size(row)
						if reveal.MaxHeight == 0 {
							premeasured = append(premeasured, row)
						}
					} else {
						break
					}
				}
				measured += v.naturalHeight(i) + gap
			}
		}
	}
	if v.held != nil && !v.anchored() {
		v.keepHeld()
	}
	// lead is where Justify or an unbounded anchor puts rows that start below
	// the top of the view.
	lead := 0.0
	// pinned says the view glides to its end, the bottom of the last row
	// showing at bottomAt.
	pinned, bottomAt := false, 0.0
	anchorLayout := false
	if v.anchored() && v.n > 0 {
		anchorLayout = true
		if v.endAnchor() {
			v.pinRow = max(0, v.n-1)
		}
		a := max(0, min(v.pinRow, v.n-1))
		if v.anchorMode == listAnchorEndPending && v.fixed == 0 && v.laid {
			// Measure newly appended tail rows before capturing the start
			// offset so an unmeasured tall tail row does not underestimate
			// from and cause the end glide to dip downward on frame 1.
			fromTail := max(0, a-8)
			for i := fromTail; i <= a; i++ {
				if !v.hs.knownFor(i, v.keyOf(v.at(i))) {
					if row := v.row(i); row != nil {
						v.size(row)
					}
				}
			}
		}
		if row := v.row(a); row != nil {
			v.size(row)
		}
		startRow := -1
		if v.anchorMode == listAnchorEndPending && v.pinStartRow >= 0 {
			startRow = min(v.pinStartRow, v.n-1)
			if row := v.row(startRow); row != nil {
				v.size(row)
			}
			if v.fixed == 0 {
				// Measure rows covering the viewport above startRow and down to a
				// so estimated heights do not put scrollOff < 0 on a fresh list.
				acc := 0.0
				for i := startRow - 1; i >= 0 && acc < v.pinY+padTop; i-- {
					if !v.hs.knownFor(i, v.keyOf(v.at(i))) {
						if row := v.row(i); row != nil {
							v.size(row)
						}
					}
					acc += v.height(i) + gap
				}
				for i := startRow + 1; i < a; i++ {
					if !v.hs.knownFor(i, v.keyOf(v.at(i))) {
						if row := v.row(i); row != nil {
							v.size(row)
						}
					}
				}
			}
		}
		if v.animatedAnchor() {
			if v.endAnchor() {
				release := float64(min(max(v.endOverlayRelease, 0), v.endOverlayH))
				v.pinTarget = boxH - padBottom - v.height(a) + release
			} else if v.anchorMode == listAnchorRevealPending {
				minTop := max(padTop, float64(v.pinRevealTop))
				visibleBottom := boxH - padBottom - float64(v.pinRevealBottom)
				limit := max(0, visibleBottom-minTop)
				first := max(a+1, min(v.pinRevealFirst, v.n))
				end := max(first, min(v.pinRevealEnd, v.n))
				lastMeasured := a
				for i := first; i < end; i++ {
					if v.fixed == 0 && !v.hs.knownFor(i, v.keyOf(v.at(i))) {
						if row := v.row(i); row != nil {
							v.size(row)
						} else {
							break
						}
					}
					lastMeasured = i
					if v.naturalTop(i)+v.naturalHeight(i)-v.naturalTop(a) >= limit {
						break
					}
				}
				groupHeight := v.naturalTop(lastMeasured) + v.naturalHeight(lastMeasured) - v.naturalTop(a)
				hiddenBelow := max(0, v.pinY+groupHeight-visibleBottom)
				roomAbove := max(0, v.pinY-minTop)
				delta := min(hiddenBelow, roomAbove)
				v.pinTarget = v.pinY - delta
			}
			target := min(v.pinTarget, padTop+v.top(a))
			if v.revealAnchor() || v.sentAnchor() {
				// Clicked and newly sent rows have an explicit reading position.
				// Measuring a short prefix must not pull them up on the next pass.
				target = v.pinTarget
			}
			if v.anchorPending() {
				from := padTop + v.top(a) - v.wroteY
				if v.revealAnchor() {
					from = v.pinY
				} else if startRow >= 0 {
					from = v.top(a) - v.top(startRow) + v.pinY
				} else if v.endAnchor() && !v.keepOffset && v.laid {
					// Measuring the new tail can change every estimated prefix
					// height. Carry the visible row's place into that coordinate
					// system instead of replaying the old absolute scroll offset.
					from = padTop + v.top(a) - v.top(v.anchor) - v.off
				}
				if v.sentAnchor() {
					from = min(max(from, target-boxH), target+boxH)
				}
				v.pinGlide = track{n: 1, at: e.now}
				v.pinGlide.value[0], v.pinGlide.target[0] = from, from
				if e.reduceMotion || e.instant || v.revealAnchor() && (math.Abs(from-target) <= 0.5 || v.pinAnimation.Duration <= 0) {
					v.pinGlide.value[0], v.pinGlide.target[0] = target, target
				} else {
					v.pinGlide.to([]float64{target}, v.pinAnimation, e.now)
				}
				v.beginAnchor()
			} else if v.endAnchor() {
				// Content appended during the glide moves the last row. Keep
				// the current viewport still on this frame while preserving the
				// original glide deadline so fast output cannot restart the
				// curve forever or trap the list behind its own bottom.
				v.pinGlide.advance(e.now)
				// Measure growth relative to the same visible row on both
				// passes. Resizing a footer also changes the average height
				// of every unmeasured row above the viewport.
				delta := padTop + v.top(a) - v.top(v.pinEndBase) - v.pinEndTop
				if math.Abs(delta) > 0.5 || math.Abs(target-v.pinGlide.target[0]) > 0.5 {
					if !v.pinGlide.moving && !v.pinGlide.pending {
						v.pinGlide.jump([]float64{target}, e.now)
					} else if v.pinGlide.pending {
						v.pinGlide.value[0] += delta
						v.pinGlide.pendingTo[0] = target
					} else if v.pinGlide.curve && v.pinGlide.duration > 0 {
						v.pinGlide.value[0] += delta
						tt := min(1, max(0, e.now.Sub(v.pinGlide.start).Seconds()/v.pinGlide.duration.Seconds()))
						p := float64(v.pinGlide.ease(float32(tt)))
						if p >= 1-1e-4 {
							v.pinGlide.jump([]float64{target}, e.now)
						} else {
							v.pinGlide.target[0] = target
							v.pinGlide.from[0] = (v.pinGlide.value[0] - target*p) / (1 - p)
						}
					} else {
						v.pinGlide.value[0] += delta
						var to [maxChannels]float64
						to[0] = target
						v.pinGlide.retarget(to, v.pinAnimation)
					}
				}
			}
			if v.endAnchor() {
				v.pinEndBase = v.anchor
				v.pinEndTop = padTop + v.top(a) - v.top(v.pinEndBase)
			}
			if e.reduceMotion || e.instant {
				v.pinGlide.jump([]float64{target}, e.now)
			}
			v.pinGlide.advance(e.now)
			v.pinY = v.pinGlide.value[0]
			if v.pinGlide.moving || v.pinGlide.pending {
				v.gliding = true
			}
			if v.revealAnchor() && !v.pinGlide.moving && !v.pinGlide.pending {
				v.anchorMode = listAnchorFixed
			}
			if v.endAnchor() && !v.pinGlide.moving && !v.pinGlide.pending {
				v.anchorMode, v.following = listAnchorNone, v.follow
			}
			// Natural content, excluding the temporary reading space, has
			// reached the viewport bottom. Resume ordinary bottom following.
			if v.sentAnchor() && !v.pinGlide.moving && !v.pinGlide.pending &&
				padTop+padBottom+v.naturalTotal() >= max(0, padTop+v.top(a)-target)+boxH {
				v.anchorMode, v.following = listAnchorNone, v.follow
				a = v.n - 1
				if row := v.row(a); row != nil {
					v.size(row)
				}
				v.pinY = boxH - padBottom - v.height(a)
			}
		}
		ya := v.pinY - padTop
		if v.animatedAnchor() && !v.sentAnchor() && !v.revealAnchor() {
			// Keep only the viewport along a reading/end glide mounted, even
			// when its destination is many screens away.
			scrollOff := v.top(a) - ya
			if scrollOff >= 0 {
				a = v.rowAt(scrollOff)
				ya = v.top(a) - scrollOff
			} else {
				a = 0
				ya = -scrollOff
			}
			if row := v.row(a); row != nil {
				v.size(row)
			}
		}
		// Walk upward from (a, ya) to find the top row covering the viewport.
		yLo := ya
		lo := a
		for yLo > 0 && lo > 0 {
			prev := v.nextVisible(lo-1, -1)
			if prev < 0 {
				break
			}
			if row := v.row(prev); row != nil {
				v.size(row)
			}
			if len(v.hs.reveals) > 0 {
				yLo -= v.top(lo) - v.top(prev)
			} else {
				yLo -= v.height(prev) + gap
			}
			lo = prev
		}
		bounded := !v.anchored() || v.pinWithinContent
		if yLo > 0 {
			if bounded {
				v.anchor, v.off = lo, 0
			} else {
				v.anchor, v.off = lo, 0
				lead = yLo
			}
		} else {
			v.anchor, v.off = lo, -yLo
		}
		v.want, v.wantPart, v.wantEnd, v.wantFrames = -1, false, false, 0
	} else {
		if v.follow {
			if lag := v.followEnd(st.Justify); lag != 0 {
				pinned = true
				nat := v.naturalTotal()
				C := nat + float64(v.endOverlayH)
				bottomAt = followPlace(st.Justify, C, H) + lag + nat
			}
		}
		if v.land != nil {
			v.landed()
		}
		if v.want >= 0 && v.want < v.n {
			if v.wantPart {
				capped = v.showPart(v.want, v.wantY, v.wantH, t)
			} else {
				capped = v.scrollTo(v.want, v.wantAlign, l, t)
			}
			if capped && v.wantFrames < v.n/virtualMaxRows+16 {
				// Estimates stood in for measured rows: re-aim next
				// layout while the frontier of measured rows grows
				// toward the target. The timer marks the list dirty at
				// the next frame, so the re-aim does not spend this
				// frame's mount budget again.
				v.wantFrames++
				v.e.schedule(0, func() { v.e.mark(v.id, dirtyWindow) })
			} else {
				v.want, v.wantPart, v.wantEnd, v.wantFrames = -1, false, false, 0
			}
		} else {
			v.want, v.wantPart, v.wantEnd, v.wantFrames = -1, false, false, 0
		}
	}
	v.pass++
	if v.coverFor != nil {
		v.coverFor(t)
	}
	bounded := !anchorLayout || !v.anchored() || v.pinWithinContent
	// Down from the anchor, to fill the view and the rows beyond it.
	var end int
	for range 4 {
		if pinned {
			lead = v.placeFromEnd(x0, t, bottomAt)
			break
		}
		startI := v.anchor
		if v.n > 0 {
			if nv := v.nextVisible(startI, 1); nv >= 0 {
				startI = nv
			}
		}
		y := lead - v.off
		if startI < v.n && startI != v.anchor && len(v.hs.reveals) > 0 {
			y += v.top(startI) - v.top(v.anchor)
		}
		i := startI
		below := 0
		// tail is how far above its place the last row gliding shows
		// (MoveAnimation): the rows below it, which come up with it,
		// are made to cover the view.
		tail := 0.0
		v.first = startI
		v.last = startI
		lastVis := -1
		lastBottom := y
		for ; i < v.n && i-startI < virtualMaxRows; i++ {
			if len(v.hs.reveals) > 0 {
				next := v.nextVisible(i, 1)
				if next >= v.n {
					i = v.n
					break
				}
				if next != i {
					if lastVis >= 0 {
						y = lastBottom + (v.top(next) - v.top(lastVis) - v.height(lastVis))
					} else {
						y += v.top(next) - v.top(i)
					}
					i = next
				}
			}
			if y >= paintH {
				if below >= v.overscan && y+tail >= paintH {
					break
				}
				below++
			} else if y < H {
				v.last = i + 1
			}
			if hOut, out := v.outOfCover(i, y, 1); out {
				y += hOut + gap
				lastVis = i
				lastBottom = y - gap
				continue
			}
			row := v.row(i)
			if row == nil {
				continue
			}
			rh := v.size(row)
			v.putRow(row, x0, t, y, rh)
			if row.moved == v.pass {
				tail = min(float64(row.slid), 0)
			}
			visH := float64(rh)
			if len(v.hs.reveals) > 0 {
				visH = v.height(i)
			}
			lastVis = i
			lastBottom = y + visH
			if len(v.hs.reveals) > 0 {
				y += v.step(i)
			} else {
				y += float64(rh) + gap
			}
		}
		end = i
		atEndOfRows := end >= v.n || v.nextVisible(end, 1) >= v.n
		atStartOfRows := startI == 0 || v.nextVisible(startI-1, -1) < 0
		bottom := y - gap
		if lastVis >= 0 {
			bottom = lastBottom
		}
		if bounded && atEndOfRows && below == 0 && bottom < effH-0.01 && (!atStartOfRows || v.off > 0) {
			// The end is above the bottom of the view: back to show it at
			// the bottom, measuring the rows above as they come.
			v.off -= effH - bottom
			mounts := 0
			capped = false
			for v.off < 0 && v.anchor > 0 {
				prev := v.nextVisible(v.anchor-1, -1)
				if prev < 0 {
					break
				}
				oldAnchor := v.anchor
				v.anchor = prev
				h, est := v.measuredHeight(v.anchor, &mounts)
				capped = capped || est
				if len(v.hs.reveals) > 0 {
					v.off += v.top(oldAnchor) - v.top(v.anchor)
				} else {
					v.off += h + gap
				}
			}
			if capped {
				v.e.schedule(0, func() { v.e.mark(v.id, dirtyWindow) })
			}
			v.off = max(v.off, 0)
			continue
		}
		if bounded && lead == 0 && atEndOfRows && below == 0 && atStartOfRows && v.off <= 0 && bottom < effH-0.01 {
			// The rows fit: Justify puts them at the bottom, as a chat's
			// first messages, or in the middle.
			switch st.Justify {
			case style.End:
				lead = effH - bottom
			case style.Center:
				lead = (effH - bottom) / 2
			}
			if lead > 0 {
				continue
			}
		}
		v.atEnd = atEndOfRows && bottom <= effH+0.01
		break
	}
	// Above the anchor, beyond the top of the view.
	y := lead - v.off
	if !pinned {
		if v.first >= v.n && v.n > 0 {
			v.first = v.anchor
		}
	}
	if !pinned {
		prev := v.anchor
		for k := 0; k < v.overscan && prev > 0; k++ {
			next := v.nextVisible(prev-1, -1)
			if next < 0 {
				break
			}
			if hOut, out := v.outOfCover(next, y, -1); out {
				y -= hOut + gap
				prev = next
				continue
			}
			row := v.row(next)
			if row == nil {
				prev = next
				continue
			}
			rh := v.size(row)
			if len(v.hs.reveals) > 0 {
				y -= v.top(prev) - v.top(next)
			} else {
				y -= float64(rh) + gap
			}
			v.putRow(row, x0, t, y, rh)
			prev = next
		}
	}
	v.stuck = nil
	if v.header != nil && v.n > 0 {
		v.stick(x0, t)
	}
	if v.keep != nil {
		// The rows kept made out of view (Keep), where they would be.
		for _, i := range v.keep() {
			if i < 0 || i >= v.n {
				continue
			}
			if r := v.rows[v.keyOf(v.at(i))]; r != nil && r.pass == v.pass {
				continue
			}
			if row := v.row(i); row != nil {
				rh := v.size(row)
				v.putRow(row, x0, t, lead+v.top(i)-v.top(v.anchor)-v.off, rh)
			}
		}
	}
	for _, row := range premeasured {
		if row.pass == v.pass || row.i < 0 || row.i >= v.n {
			continue
		}
		row.pass = v.pass
		rh := v.size(row)
		v.putRow(row, x0, t, lead+v.top(row.i)-v.top(v.anchor)-v.off, rh)
	}
	// The rows not placed go, but for one holding the focus, kept where it
	// would be.
	v.order = v.order[:0]
	for _, row := range v.rows {
		switch {
		case row.pass == v.pass:
		case row.i >= 0 && row.i < v.n && v.holdsFocus(row):
			row.pass = v.pass
			rh := v.size(row)
			v.putRow(row, x0, t, lead+v.top(row.i)-v.top(v.anchor)-v.off, rh)
		default:
			v.drop(row)
			continue
		}
		v.order = append(v.order, row)
	}
	if v.swept != nil {
		v.swept()
	}
	if e.virtualText != nil {
		e.virtualText.restore(v.id)
	}
	// In the order of their items, for Tab and assistive technology.
	slices.SortFunc(v.order, func(a, b *vrow[T, K]) int { return a.i - b.i })
	if v.move != nil && e.motion != nil {
		v.glideIn()
	}
	var next nodeID
	if v.stuck != nil {
		// The header stuck at the top paints over the rows scrolling
		// under it, and takes the pointer there: it goes last.
		if id := v.stuck.node; e.n(v.id).last != id {
			e.detach(id)
			e.link(v.id, id, 0)
			e.mark(v.id, dirtyPaint|dirtyAccess)
		}
		next = v.stuck.node
	}
	for i := len(v.order) - 1; i >= 0; i-- {
		if v.order[i] == v.stuck {
			continue
		}
		id := v.order[i].node
		if e.n(id).next != next {
			e.detach(id)
			e.link(v.id, id, next)
			e.mark(v.id, dirtyPaint|dirtyAccess)
		}
		next = id
	}
	if !bounded {
		scroll := max(0, v.top(v.anchor)+v.off-lead)
		nat := v.naturalTotal() + float64(v.endOverlayH)
		v.extraBottom = max(0, scroll+H-nat)
	} else {
		v.extraBottom = 0
	}
	if v.n > 0 {
		if v.skipAnchor != nil {
			for _, row := range v.order {
				if row.i >= v.first && row.i < v.last && !v.skipAnchor(row.i) {
					v.anchor = row.i
					v.off = float64(t - row.at)
					break
				}
			}
		}
		v.anchorKey, v.keyed = v.keyOf(v.at(v.anchor)), true
	}
	if v.hold != nil {
		v.noteHeld(t)
	}
	v.wroteY = max(0, v.top(v.anchor)+v.off-lead)
	v.content = v.total()
	v.laid = true
	if v.anchorMode == listAnchorUntilEnd && v.atEnd {
		v.anchorMode = listAnchorNone
	}
	if d := v.disclosure; d != nil && d.settled && v.anchored() {
		if v.atEnd {
			v.anchorMode = listAnchorNone
			v.disclosure = nil
		} else if !d.opening {
			// Output arrived while the disclosure was open. Finish the collapse
			// in place before gliding to the newly measured tail.
			d.settled = false
			e.beforeLayout = append(e.beforeLayout, func() {
				if v.disclosure == d && v.anchored() {
					v.scrollToEnd([]Animation{Smooth})
				}
			})
		}
	}
	if v.follow && (v.userMoved || !v.followLagActive()) {
		// Scrolled away from the end, it stops following it; back to it,
		// it follows again.
		v.following = v.atEnd && !v.anchored() && !v.followPaused
		if v.userMoved {
			v.followLag = track{}
		}
	}
	v.userMoved = false
	if v.side != nil {
		v.side.follow(e, v.w, e.rtlAt(v.id))
	}
	if v.end != nil {
		v.end.check(e, v.first, v.last-1, v.n)
	}
	if v.atEndSig != nil && !v.atEndDue && v.atEndSig.Peek() != v.atEnd {
		// The view hears of it once the frame laid out, and lays out
		// what it changes in the same frame: not in the middle of laying
		// out, as the elements around stand half placed.
		v.atEndDue = true
		e.beforeLayout = append(e.beforeLayout, func() {
			v.atEndDue = false
			v.atEndSig.Set(v.atEnd)
		})
		e.wake()
	}
	if fe := v.isFollowingEnd(); v.followingEndSig != nil && !v.followingEndDue && v.followingEndSig.Peek() != fe {
		v.followingEndDue = true
		e.beforeLayout = append(e.beforeLayout, func() {
			v.followingEndDue = false
			v.followingEndSig.Set(v.isFollowingEnd())
		})
		e.wake()
	}
	n = e.n(v.id)
	n.dirty &^= dirtyWindow
	if v.gliding {
		// Gliding to the end or an anchor: the rows are placed again in the
		// next frame, which repaintAgain marks dirtyWindow at frame start.
		v.gliding = false
		e.again = append(e.again, movingRef{v.id, n.gen})
	}
	// A container as high as its rows lays out again when they change
	// height: measured within the room it had, as a flex container
	// measures it before it measures it at the height it gives it.
	if v.content != before && n.hpass != 0 {
		_, t, _, b := st.edges()
		// Only where its box may change: one taller than it was and is
		// both times, shrunk to the room it has, stays as it is.
		want := float32(v.content) + t + b
		if _, fixed := st.Height.Resolve(inf); !fixed && want != n.hh && (want <= safeH || n.hh <= safeH) {
			e.mark(v.id, dirtyLayout)
		}
	}
}

// followEnd shows the end as the rows are placed, while the view
// follows it, and returns how far below their places the rows show,
// gliding there (glide): as much as the content that changed moved the
// rows that stay, they show where they were, and go on to their places.
// What changed is what is below the first visible row, whose height
// it measures: rows that came and rows that grew or shrank.
func (v *virtual[T, K]) followEnd(justify style.Alignment) float64 {
	if !v.following || v.followPaused || v.anchored() || v.userMoved || v.want >= 0 || v.n == 0 {
		v.followLag = track{}
		v.ends.seen = false
		v.endsWas.seen = false
		return 0
	}
	v.want, v.wantAlign, v.wantPart, v.wantFrames = v.n-1, style.End, false, 0
	e := v.e
	if e.reduceMotion || e.instant {
		v.followLag = track{}
		v.ends.seen = false
		v.endsWas.seen = false
		return 0
	}
	if v.glide == nil {
		// Disarming FollowAnimation suppresses accumulating new lag, while
		// letting any in-flight lag finish gliding rather than snapping.
		if !v.followLagActive() {
			v.followLag = track{}
			v.ends.seen = false
			v.endsWas.seen = false
			return 0
		}
		if !e.now.Equal(v.frameAt) {
			if v.followLag.at.IsZero() {
				v.followLag.at = e.now
			}
			v.followLag.advance(e.now)
			v.frameAt, v.endsWas, v.followLagWas = e.now, v.ends, v.followLag
		} else {
			v.followLag = v.followLagWas
		}
		v.pass++
		H := float64(v.h)
		acc := 0.0
		lo := v.n - 1
		v.endsFrom = v.n
		for i := v.n - 1; i >= 0 && acc < H && v.n-i <= virtualMaxRows; i-- {
			i = v.nextVisible(i, -1)
			if i < 0 {
				break
			}
			lo = i
			if r := v.row(i); r != nil {
				v.size(r)
				acc += v.step(i)
			}
			v.endsFrom = i
		}
		C := v.naturalTotal() + float64(v.endOverlayH)
		hugs := math.Abs(H-C) < 0.5
		v.ends = followMark[K]{seen: true, key: v.keyOf(v.at(lo)), row: lo, below: C - v.top(lo), height: H, overlay: v.endOverlayH, width: v.w, hugs: hugs}
		if v.followLag.moving || v.followLag.pending {
			v.gliding = true
		}
		lag := v.followLag.value[0]
		if math.Abs(lag) <= 0.01 {
			if !v.followLag.moving && !v.followLag.pending {
				v.followLag = track{}
			}
			return 0
		}
		v.want = -1
		return lag
	}
	if !e.now.Equal(v.frameAt) {
		if v.followLag.at.IsZero() {
			v.followLag.n = 1
			v.followLag.at = e.now
		}
		v.followLag.advance(e.now)
		v.frameAt, v.endsWas, v.followLagWas = e.now, v.ends, v.followLag
	} else {
		v.followLag = v.followLagWas
	}
	p := v.endsWas
	prev, ok := 0, false
	if p.seen {
		prev, ok = v.find(p.key, p.row, false)
	}
	// The rows at the end, measured: as high as the view, and down from
	// the row tracked by the previous layout. A pass of their own, so that a
	// row the last layout placed at another index is not taken for a second
	// row of its key.
	v.pass++
	H := float64(v.h)
	acc := 0.0
	lo := v.n - 1
	v.endsFrom = v.n
	for i := v.n - 1; i >= 0 && (acc < H || ok && i >= prev) && v.n-i <= virtualMaxRows; i-- {
		i = v.nextVisible(i, -1)
		if i < 0 {
			break
		}
		if acc < H {
			lo = i
			v.endsFrom = i
		}
		if r := v.row(i); r != nil {
			v.size(r)
			acc += v.step(i)
		}
	}
	C := v.naturalTotal() + float64(v.endOverlayH)
	hugs := math.Abs(H-C) < 0.5
	// Mounting a row above can disarm FollowAnimation when the row animates
	// its own height. Drain any existing lag without adding this growth.
	if glide := v.glide; glide != nil && p.seen && p.width == v.w && ok {
		// Track growth below the visible keyed row, excluding EndOverlay delta
		// so animated overlays move followed content synchronously.
		d := C - v.top(prev) - p.below - float64(v.endOverlayH-p.overlay)
		if math.Abs(d) < 0.5 {
			d = 0
		}
		// A list as high as its content follows it, in this layout or
		// the next: the rows keep their places in it. Another moves
		// its rows itself as its height changes (a window resized, a
		// composer below grew), and the glide only takes what the
		// content moved them in the list as it is.
		dh, dc := H-p.height, C-p.height
		follows := p.hugs && (dh > 0.5 && dh <= dc+0.5 || dh < -0.5 && dh >= dc-0.5)
		was := H
		if follows {
			was = p.height
		}
		if m := followPlace(justify, C-d, was) - followPlace(justify, C, H); math.Abs(m) > 0.5 {
			visibleH := max(0, H-float64(v.endOverlayH))
			maxLag := min(H, max(96.0, visibleH*0.25))
			v.followLag.n = 1
			v.followLag.at = e.now
			v.followLag.value[0] = max(min(v.followLag.value[0]+m, maxLag), -maxLag)
			v.followLag.retarget([maxChannels]float64{}, *glide)
		}
		hugs = hugs || p.hugs && (d != 0 || follows)
	}
	v.ends = followMark[K]{seen: true, key: v.keyOf(v.at(lo)), row: lo, below: C - v.top(lo), height: H, overlay: v.endOverlayH, width: v.w, hugs: hugs}
	if v.followLag.moving || v.followLag.pending {
		v.gliding = true
	}
	lag := v.followLag.value[0]
	if math.Abs(lag) <= 0.01 {
		if !v.followLag.moving && !v.followLag.pending {
			v.followLag = track{}
		}
		return 0
	}
	v.want, v.wantFrames = -1, 0
	return lag
}

// followMark is the end of a list following it, as a layout left it: the
// key of the first visible row, at index row, how high the content is from its
// top down, how high the view is, how tall the EndOverlay is, how wide, and
// whether the list is as high as its content.
type followMark[K comparable] struct {
	seen          bool
	key           K
	row           int
	below, height float64
	overlay       float32
	width         float32
	hugs          bool
}

// followPlace returns where the content of a list following its end
// starts below the top of a view of height H, when the content is C
// high: the end at the bottom of rows that overflow it, and where justify
// puts rows that fit it.
func followPlace(justify style.Alignment, C, H float64) float64 {
	switch {
	case C > H || justify == style.End:
		return H - C
	case justify == style.Center:
		return (H - C) / 2
	}
	return 0
}

// placeFromEnd places the rows up from the last, whose bottom shows at
// bottom in the view, as a list gliding to its end does, measuring them
// as it comes to them; it returns where the first row shows, when it
// starts below the top of the view.
func (v *virtual[T, K]) placeFromEnd(x0, t float32, bottom float64) float64 {
	H, gap := float64(v.h), float64(v.gap)
	y := bottom
	v.first, v.last = v.n-1, v.n
	v.anchor, v.off = v.n-1, 0
	at := 0.0
	above := 0
	prevVis := -1
	for i := v.n - 1; i >= 0 && v.n-i <= virtualMaxRows; i-- {
		if len(v.hs.reveals) > 0 {
			next := v.nextVisible(i, -1)
			if next < 0 {
				break
			}
			i = next
		}
		if y <= 0 {
			// Above the view: the overscan, and the rows followEnd
			// measured, which would be made again in the next frame.
			if above >= v.overscan && i < v.endsFrom {
				break
			}
			above++
		}
		row := v.row(i)
		if row == nil {
			continue
		}
		rh := v.size(row)
		visH := float64(rh)
		if len(v.hs.reveals) > 0 {
			visH = v.height(i)
		}
		if prevVis >= 0 && len(v.hs.reveals) > 0 {
			y -= v.top(prevVis) - v.top(i) - visH
		}
		y -= visH
		v.putRow(row, x0, t, y, rh)
		if y >= H {
			v.last = i
		}
		if y+visH > 0 || prevVis < 0 {
			v.first, v.anchor, at = i, i, y
		}
		prevVis = i
		if len(v.hs.reveals) == 0 {
			y -= gap
		}
	}
	v.atEnd = true
	v.off = max(-at, 0)
	return max(at, 0)
}

// stick pins the header of the section at the top of the view there,
// pushed up by the next header as it comes: its row is made if it is not.
func (v *virtual[T, K]) stick(l, t float32) {
	const far = 1000
	h := -1
	for i := v.anchor; i >= 0 && v.anchor-i <= far; i-- {
		if v.header(i) {
			h = i
			break
		}
	}
	if h < 0 {
		return
	}
	r := v.row(h)
	if r == nil {
		return
	}
	rh := v.size(r)
	y := max(float32(v.top(h)-v.top(v.anchor)-v.off), 0)
	// The next header pushes it up as it comes to the top.
	for i := h + 1; i < v.n && i <= v.last+v.overscan; i++ {
		if !v.header(i) {
			continue
		}
		if next := v.rows[v.keyOf(v.at(i))]; next != nil && next.pass == v.pass {
			y = min(y, v.e.n(next.node).y-t-rh)
		}
		break
	}
	v.put(r, l, t, float64(y), rh)
	v.stuck = r
}

// measuredHeight is row j's height for a walk upward: measured from
// its row, made if it is not while the walk has made fewer than
// virtualMaxRows, and estimated past that, from the heights known near
// it. Past the cap, a bulk of zero-height rows would otherwise make O(n)
// rows in one frame to learn heights the estimate already states. The
// bool reports an estimate stood in, which re-aims the walk in the next
// layout (rewalk): there the heights recorded under the current epoch
// (items generation and row width) count as measured, so that the rows
// measured go on from those of the layout before. A row that grew by a
// signal while it was not made keeps its recorded height in those
// re-aims, until the rows placed measure it again.
func (v *virtual[T, K]) measuredHeight(j int, mounts *int) (float64, bool) {
	if v.fixed > 0 {
		return float64(v.fixed), false
	}
	it := v.at(j)
	if r := v.rows[v.keyOf(it)]; r == nil || r.i != j || r.made != v.gen && (v.same == nil || !v.same(r.item, it)) {
		// row would make it.
		if v.rewalk {
			if h, ok := v.hs.knownHeight(j, v.gen, v.rowWidth()); ok {
				return h, false
			}
		}
		if *mounts >= virtualMaxRows {
			v.walkCapped = true
			return v.hs.localEstimate(j), true
		}
		*mounts++
	}
	if row := v.row(j); row != nil {
		return float64(v.size(row)), false
	}
	return 0, false
}

// showPart scrolls when the rows are next placed to show the part of row
// i from y down, h high, as little as shows it: a caret in a row taller
// than the view. It reports whether estimates stood in for measured rows.
func (v *virtual[T, K]) showPart(i int, y, h, t float32) bool {
	H := max(0, float64(v.h)-float64(v.endOverlayH))
	gap := float64(v.gap)
	top := v.top(i) - v.top(v.anchor) - v.off
	if row := v.rows[v.keyOf(v.at(i))]; row != nil && row.pass != 0 && v.fixed == 0 {
		top = float64(v.e.n(row.node).y - t)
	}
	a, b := top+float64(y), top+float64(y+h)
	capped := false
	switch {
	case a < 0 && y >= 0:
		v.anchor, v.off = i, float64(y)
	case a < 0:
		// A part starting above the row's top: the rows above show down
		// to it, measured as they come.
		acc, j := float64(-y), i
		mounts := 0
		for acc > 0 && j > 0 {
			j--
			h, est := v.measuredHeight(j, &mounts)
			capped = capped || est
			acc -= h + gap
		}
		v.anchor, v.off = j, max(-acc, 0)
	case b > H:
		// Its bottom at the view's, the rows above measured as they come.
		acc := float64(y + h)
		j := i
		mounts := 0
		for acc < H && j > 0 {
			j--
			h, est := v.measuredHeight(j, &mounts)
			capped = capped || est
			acc += h + gap
		}
		v.anchor, v.off = j, max(acc-H, 0)
	default:
		return capped
	}
	v.keyed = false
	return capped
}

// scrollTo moves the anchor to show row i at align.
func (v *virtual[T, K]) scrollTo(i int, align style.Alignment, l, t float32) bool {
	H := max(0, float64(v.h)-float64(v.endOverlayH))
	gap := float64(v.gap)
	// The height of row i and those above it, measured, up to past
	// what the view takes.
	mounts := 0
	capped := false
	measure := func(j int) float64 {
		h, est := v.measuredHeight(j, &mounts)
		capped = capped || est
		if len(v.hs.reveals) > 0 {
			return v.height(j)
		}
		return h
	}
	// pad is the header of row i's section, pinned at the top of the view
	// while it shows the row (Header): the row shows below it.
	pad := 0.0
	if v.header != nil && !v.header(i) {
		for h := i - 1; h >= 0 && i-h <= 1000; h-- {
			if v.header(h) {
				pad = measure(h)
				break
			}
		}
	}
	if align == 0 {
		// As little as shows it.
		y := v.top(i) - v.top(v.anchor) - v.off
		if row := v.rows[v.keyOf(v.at(i))]; row != nil && row.pass != 0 && v.fixed == 0 {
			y = float64(v.e.n(row.node).y - t)
		}
		hi := measure(i)
		switch {
		case y < pad || v.off >= 0 && (i < v.anchor || i == v.anchor && v.off > 0):
			align = style.Start
		case y+hi > H:
			align = style.End
		default:
			return capped
		}
	}
	switch align {
	case style.Start:
		// pad above it, the rows above measured as they come.
		acc, j := pad, i
		for acc > 0 && j > 0 {
			prev := v.nextVisible(j-1, -1)
			if prev < 0 {
				break
			}
			mh := measure(prev)
			if len(v.hs.reveals) > 0 {
				acc -= v.top(j) - v.top(prev)
			} else {
				acc -= mh + gap
			}
			j = prev
		}
		v.anchor, v.off = j, max(-acc, 0)
	case style.End, style.Center:
		j := i
		if len(v.hs.reveals) > 0 {
			if nv := v.nextVisible(j, -1); nv >= 0 {
				j = nv
			}
		}
		room := H
		acc := measure(j)
		if align == style.Center {
			room = (H + acc) / 2
		}
		for acc < room && j > 0 {
			prev := v.nextVisible(j-1, -1)
			if prev < 0 {
				break
			}
			mh := measure(prev)
			if len(v.hs.reveals) > 0 {
				acc += v.top(j) - v.top(prev)
			} else {
				acc += mh + gap
			}
			j = prev
		}
		v.anchor, v.off = j, max(acc-room, 0)
	}
	v.keyed = false
	return capped
}

// choice is what a collection's user chooses among its items, by key:
// one (Select) or several (SelectMany), and the item the keys move from.
// It is the rows' of a List or a Table, the items' of a GridView.
type choice[K comparable] struct {
	e *engine
	// owner is the collection's element, whose OnChange runs as the user
	// changes what is chosen; dirty says a change waits for it (notify).
	owner nodeID
	dirty bool
	// count returns how many items there are, key the key of one, and gen
	// the generation of the items, which changes as they do.
	count func() int
	key   func(i int) K
	gen   func() uint32
	// label returns the text of an item, for typing its first letters;
	// nil for none. noTypeAhead leaves letters to the text they type, as
	// a table typing into its cells does (TypeToEdit).
	label       func(i int) string
	noTypeAhead bool
	// show scrolls to item i; activate does what Enter or a double click
	// does to it, when set.
	show     func(i int)
	activate func(i int)
	// step returns where key moves from item i, n for nowhere, -1 when the
	// key does not move.
	step func(i int, k Key) int

	// sel is the item chosen, or where the keys move from, given by the
	// app or the choice's own; set the items chosen with SelectMany.
	sel    *reactive.Signal[K]
	appSel bool
	set    *reactive.Set[K]
	// selector tells each row whether it is chosen, waking two when the
	// choice moves.
	selector *reactive.Selector[K]
	// at is where sel's key was last found, ok whether it is among the
	// items.
	at    int
	atKey K
	ok    bool
	// missed is the key last looked for and not among the items of
	// generation missGen, as an app's key for none chosen: it is not
	// looked for again until the key or the items change.
	missed  K
	missGen uint32
	miss    bool
	// pivot is the item Shift chooses from, of key pivotKey, which it
	// follows; span how far it last chose.
	pivot, span int
	pivotKey    K
	pivoted     bool
	// keepOnMenu leaves the items chosen as they are for a right-click
	// (MenuKeepsSelection).
	keepOnMenu bool
	// typed is what was typed to choose an item, as of when.
	typed   string
	typedAt int64
}

// chosen reports whether the item of key k is chosen, following it.
func (ch *choice[K]) chosen(k K) bool {
	if ch.set != nil {
		return ch.set.Has(k)
	}
	if ch.selector != nil {
		return ch.selector.Is(k)
	}
	return false
}

// cursor returns the index of the item the keys move from.
func (ch *choice[K]) cursor() (int, bool) {
	if ch.sel == nil {
		return 0, false
	}
	n := ch.count()
	k := ch.sel.Peek()
	if ch.ok && k == ch.atKey && ch.at < n && ch.key(ch.at) == k {
		return ch.at, true
	}
	if !ch.appSel && !ch.ok {
		return 0, false
	}
	if ch.miss && k == ch.missed && ch.gen != nil && ch.gen() == ch.missGen {
		ch.ok = false
		return ch.at, false
	}
	// Look for it, near where it was first.
	from := max(0, min(ch.at, n-1))
	ch.ok = false
	for d := 0; d < n; d++ {
		if j := from + d; j < n && ch.key(j) == k {
			ch.at, ch.atKey, ch.ok = j, k, true
			break
		}
		if j := from - d; d > 0 && j >= 0 && ch.key(j) == k {
			ch.at, ch.atKey, ch.ok = j, k, true
			break
		}
		if from+d >= n && from-d < 0 {
			break
		}
	}
	ch.miss = !ch.ok && ch.gen != nil
	if ch.miss {
		ch.missed, ch.missGen = k, ch.gen()
	}
	return ch.at, ch.ok
}

// lead makes item i the one the keys move from, and with pivot the one
// Shift chooses from, and shows it.
func (ch *choice[K]) lead(i int, pivot bool) {
	k := ch.key(i)
	ch.at, ch.atKey, ch.ok = i, k, true
	if ch.sel != nil {
		if ch.set == nil && ch.sel.Peek() != k {
			// The choice, not only where the keys move from.
			ch.dirty = true
		}
		ch.sel.Set(k)
	}
	if pivot {
		ch.setPivot(i)
	}
	if ch.show != nil {
		ch.show(i)
	}
	ch.notify()
}

// notify runs the collection's OnChange once the user changed what is
// chosen.
func (ch *choice[K]) notify() {
	if ch.dirty {
		ch.dirty = false
		ch.e.userChanged(ch.owner)
	}
}

// setPivot makes item i the one Shift chooses from.
func (ch *choice[K]) setPivot(i int) {
	ch.pivot, ch.pivotKey, ch.pivoted, ch.span = i, ch.key(i), true, 0
}

// pivotAt returns where the item Shift chooses from is now, looking for
// its key near where it was when the items changed, or -1 when it is no
// longer there.
func (ch *choice[K]) pivotAt() int {
	n, p := ch.count(), ch.pivot
	if !ch.pivoted || p < 0 || p < n && ch.key(p) == ch.pivotKey {
		return p
	}
	if n == 0 {
		ch.pivot = -1
		return -1
	}
	from := min(p, n-1)
	for d := 0; from-d >= 0 || from+d < n; d++ {
		if j := from + d; j < n && ch.key(j) == ch.pivotKey {
			ch.pivot = j
			return j
		}
		if j := from - d; d > 0 && j >= 0 && ch.key(j) == ch.pivotKey {
			ch.pivot = j
			return j
		}
	}
	ch.pivot = -1
	return -1
}

// choose makes item i the choice, alone.
func (ch *choice[K]) choose(i int) {
	if s := ch.set; s != nil {
		k := ch.key(i)
		if s.PeekLen() != 1 || !s.PeekHas(k) {
			reactive.Batch(func() {
				s.Clear()
				s.Add(k)
			})
			ch.dirty = true
		}
	}
	ch.lead(i, true)
}

// toggle adds item i to the choice or takes it out.
func (ch *choice[K]) toggle(i int) {
	ch.set.Toggle(ch.key(i))
	ch.dirty = true
	ch.lead(i, true)
}

// extend chooses the items from the pivot to i, as Shift does: on macOS
// in place of those it last chose, elsewhere in place of all others
// unless keep.
func (ch *choice[K]) extend(i int, keep bool) {
	n, s := ch.count(), ch.set
	p := ch.pivotAt()
	if p < 0 || p >= n {
		ch.choose(i)
		return
	}
	lo, hi := min(p, i), max(p, i)
	reactive.Batch(func() {
		switch {
		case macKeys:
			last := max(0, min(p+ch.span, n-1))
			for j := min(p, last); j <= max(p, last); j++ {
				if (j < lo || j > hi) && s.Set(ch.key(j), false) {
					ch.dirty = true
				}
			}
		case !keep:
			in := 0
			for j := lo; j <= hi; j++ {
				if s.PeekHas(ch.key(j)) {
					in++
				}
			}
			if s.PeekLen() > in {
				s.Clear()
				ch.dirty = true
			}
		}
		for j := lo; j <= hi; j++ {
			if s.Set(ch.key(j), true) {
				ch.dirty = true
			}
		}
	})
	ch.span = i - p
	ch.lead(i, false)
}

// all chooses every item.
func (ch *choice[K]) all() {
	n := ch.count()
	keys := make([]K, n)
	same := ch.set.PeekLen() == n
	for j := range n {
		keys[j] = ch.key(j)
		same = same && ch.set.PeekHas(keys[j])
	}
	ch.set.Replace(keys...)
	ch.dirty = ch.dirty || !same
	ch.notify()
}

// menuPress chooses item i, alone, as a right-click opening a context
// menu on it does when several may be chosen and it is not among them,
// for the menu to act on it: Finder's and Explorer's way. Choosing one
// (Select alone), a right-click chooses nothing.
func (ch *choice[K]) menuPress(i int) {
	if ch.set == nil || ch.keepOnMenu || i < 0 || i >= ch.count() || ch.set.PeekHas(ch.key(i)) {
		return
	}
	ch.choose(i)
}

// click chooses item i as a click with mods does.
func (ch *choice[K]) click(i int, mods Modifiers) {
	switch {
	case ch.sel == nil && ch.set == nil:
	case ch.set == nil:
		ch.choose(i)
	case mods&Shift != 0:
		ch.extend(i, mods&Cmd != 0)
	case mods&Cmd != 0:
		ch.toggle(i)
	default:
		ch.choose(i)
	}
}

// key moves the choice with the keys, and reports whether it took k.
func (ch *choice[K]) keyDown(k KeyEvent) bool {
	if ch.sel == nil && ch.set == nil && ch.activate == nil {
		return false
	}
	n := ch.count()
	if n == 0 {
		return false
	}
	multi := ch.set != nil
	cur, in := ch.cursor()
	switch {
	case k.Key == KeyEnter && k.Mods == 0:
		if in && ch.activate != nil {
			ch.activate(cur)
			return true
		}
		return false
	case k.Key == KeyA && k.Mods == Cmd && multi:
		ch.all()
		return true
	case k.Key == KeySpace && k.Mods == Ctrl && multi && !macKeys:
		if in {
			ch.toggle(cur)
		}
		return true
	}
	if ch.sel == nil {
		return false
	}
	const (
		move = iota + 1
		extend
		cursor
	)
	how := 0
	switch {
	case k.Mods == 0:
		how = move
	case k.Mods == Shift && multi:
		how = extend
	case k.Mods == Ctrl && multi && !macKeys:
		how = cursor
	}
	if how != 0 {
		from := cur
		if !in {
			from = -1
		}
		// Right to left, a grid's next item is to the left.
		to := ch.step(from, ch.e.lineKey(ch.e.focused, k.Key))
		if to == -1 {
			if how == move {
				return ch.typeAhead(k, cur, in)
			}
			return false
		}
		switch {
		case to < 0 || to >= n:
			// Nowhere further: the choice shows again, if it scrolled away.
			if in && ch.show != nil {
				ch.show(cur)
			}
		case how == move:
			ch.choose(to)
		case how == extend:
			ch.extend(to, false)
		default:
			ch.lead(to, false)
		}
		return true
	}
	return ch.typeAhead(k, cur, in)
}

// typeAhead chooses the item whose label starts with the letters typed.
func (ch *choice[K]) typeAhead(k KeyEvent, cur int, in bool) bool {
	r := keyRune(k.Key)
	if k.Key == KeySpace {
		r = ' '
	}
	if ch.label == nil || ch.noTypeAhead || r == 0 || k.Mods&^Shift != 0 || ch.e.shortcutTakes(k) {
		return false
	}
	now := ch.e.clock().UnixMilli()
	if now-ch.typedAt > 1000 {
		ch.typed = ""
	}
	// A space goes on what was typed, but starts nothing.
	if r == ' ' && ch.typed == "" {
		return false
	}
	ch.typedAt = now
	ch.typed += string(r)
	if j := ch.find(ch.typed, cur, in); j >= 0 {
		ch.choose(j)
	}
	return true
}

// find returns the item whose label starts with text, from the one the
// keys move from on, or -1: the same letter again goes to the next item
// starting with it.
func (ch *choice[K]) find(text string, cur int, in bool) int {
	n := ch.count()
	from := 0
	if in {
		from = cur
	}
	if allSame(text) {
		text = text[:1]
		if in {
			from = cur + 1
		}
	}
	for d := range n {
		i := (from + d) % n
		if l := ch.label(i); len(l) >= len(text) && equalFold(l[:len(text)], text) {
			return i
		}
	}
	return -1
}

func allSame(s string) bool {
	for i := 1; i < len(s); i++ {
		if s[i] != s[0] {
			return false
		}
	}
	return true
}

func equalFold(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range len(a) {
		x, y := a[i], b[i]
		if 'A' <= x && x <= 'Z' {
			x += 'a' - 'A'
		}
		if 'A' <= y && y <= 'Z' {
			y += 'a' - 'A'
		}
		if x != y {
			return false
		}
	}
	return true
}

// stepList is how the keys move through the rows of a list: page says
// where a page from row i is.
func stepList(n func() int, page func(i, d int) int) func(i int, k Key) int {
	return func(i int, k Key) int {
		count := n()
		switch k {
		case KeyDown:
			if i < 0 {
				return 0
			}
			return i + 1
		case KeyUp:
			if i < 0 {
				return 0
			}
			return i - 1
		case KeyHome:
			return 0
		case KeyEnd:
			return count - 1
		case KeyPageDown, KeyPageUp:
			if macKeys {
				return -1
			}
			d := 1
			if k == KeyPageUp {
				d = -1
			}
			if i < 0 {
				return 0
			}
			return page(i, d)
		}
		return -1
	}
}

// page returns the row a page from row i (down for d 1, up for -1): the
// last row in view, or a page further from there.
func (v *virtual[T, K]) page(i, d int) int {
	if v.n == 0 {
		return 0
	}
	switch {
	case d > 0 && i >= v.first && i < v.last-1:
		return v.last - 1
	case d < 0 && i > v.first && i < v.last:
		return v.first
	}
	return v.rowAt(max(0, v.top(i)+float64(d)*float64(v.h)))
}

// pageKeys scrolls a list a page, as Page Up and Page Down do on macOS,
// where they leave the choice where it is.
func (v *virtual[T, K]) pageKeys(k KeyEvent) bool {
	if !macKeys || k.Mods != 0 {
		return false
	}
	switch k.Key {
	case KeyPageDown:
		v.scrollBy(float64(v.h))
	case KeyPageUp:
		v.scrollBy(-float64(v.h))
	default:
		return false
	}
	v.noteUser()
	return true
}

// chosenStyles are the styles of a row or cell: not chosen, chosen in a
// collection without the focus, and chosen in one with it.
type chosenStyles [3]uint32

// bindChosen shows on node id whether the item of key k is chosen, in
// the accent while the collection has the focus and in gray otherwise:
// one binding, which reads the focus only while the item is chosen.
func bindChosen[K comparable](e *engine, id nodeID, k K, chosen func(K) bool, focus *Signal[bool], styles *chosenStyles) {
	reactive.Bind(func() uint8 {
		if !chosen(k) {
			return 0
		}
		if focus.Get() {
			return 2
		}
		return 1
	}, func(s uint8) {
		n := e.n(id)
		if n.flags&flagRemoved != 0 {
			return
		}
		e.setBase(id, styles[s])
		e.setState(id, stateChecked, s > 0)
		x := e.x(id)
		x.states |= accessSelectable
		if s > 0 {
			x.states |= accessSelected
		} else {
			x.states &^= accessSelected
		}
		e.mark(id, dirtyAccess)
	})
}

// rowOfNode returns the mounted row containing target, or nil.
func (v *virtual[T, K]) rowOfNode(target nodeID) *vrow[T, K] {
	e := v.e
	for c := target; c != 0; c = e.n(c).parent {
		if e.n(c).parent == v.id {
			for _, r := range v.order {
				if r.node == c {
					return r
				}
			}
			if v.stuck != nil && v.stuck.node == c {
				return v.stuck
			}
			return nil
		}
	}
	return nil
}

// heldPoint is where a layout left the point a list holds (HoldRow): y
// DIPs below the top of the view, in the row of key, the view's anchor
// then of anchorKey, off above it.
type heldPoint[K comparable] struct {
	key, anchorKey K
	y, off         float64
}

// noteHeld notes where the point held is, as laid out, if it is in view.
func (v *virtual[T, K]) noteHeld(t float32) {
	v.held = nil
	i, y, ok := v.hold()
	if !ok || i < 0 || i >= v.n {
		return
	}
	k := v.keyOf(v.at(i))
	r := v.rows[k]
	if r == nil || r.i != i || r.pass != v.pass {
		return
	}
	at := float64(r.at-t) + float64(y)
	if at < 0 || at >= float64(v.h) {
		return
	}
	v.held = &heldPoint[K]{key: k, anchorKey: v.anchorKey, y: at, off: v.off}
}

// keepHeld puts the view's anchor where the point held stays where the
// last layout left it, with the rows above it as they now measure: unless
// the view scrolled since, the point is another's, or the view is at the
// top, which stays.
func (v *virtual[T, K]) keepHeld() {
	h := v.held
	if v.n == 0 || v.anchor == 0 && v.off <= 0 || v.off != h.off || v.keyOf(v.at(v.anchor)) != h.anchorKey {
		return
	}
	i, _, ok := v.hold()
	if !ok || i < 0 || i >= v.n || v.keyOf(v.at(i)) != h.key {
		return
	}
	row := v.row(i)
	if row == nil {
		return
	}
	v.size(row)
	_, y, _ := v.hold()
	gap := float64(v.gap)
	v.anchor, v.off = i, float64(y)-h.y
	mounts := 0
	capped := false
	for v.off < 0 && v.anchor > 0 {
		v.anchor--
		h, est := v.measuredHeight(v.anchor, &mounts)
		capped = capped || est
		v.off += h + gap
	}
	if capped {
		v.e.schedule(0, func() { v.e.mark(v.id, dirtyWindow) })
	}
	v.off = max(v.off, 0)
}
