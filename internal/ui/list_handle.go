package ui

import (
	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/conversationui"
)

// transcriptListItem is the stable keyed entry passed to data-driven ui.List
// for a conversation transcript.
type transcriptListItem struct {
	key string
	idx int
}

type transcriptReveals struct {
	items []n.ListReveal
}

func (r *transcriptReveals) Get() []n.ListReveal {
	if r == nil {
		return nil
	}
	return r.items
}

func (r *transcriptReveals) Peek() []n.ListReveal {
	if r == nil {
		return nil
	}
	return r.items
}

// transcriptList bridges a mounted virtualized transcript *n.ListElement and
// its *n.ScrollState so streaming, history, queue, find, and content motion
// modules share one retained handle.
type transcriptList struct {
	preview           *app.HistoryRead
	previewInset      float32
	process           conversationui.ProcessState
	el                *n.ListElement[transcriptListItem, string]
	scroll            *n.ScrollState
	followAnim        *n.Animation
	endOverlayRelease *n.Signal[float64]
	reveals           *transcriptReveals
	pendingScrollEnd  bool
	pendingScrollAnim []n.Animation
	pendingEndFrom    *pendingEndFromRow
	pendingAnchor     *pendingRowAnchor
}

type pendingEndFromRow struct {
	row  int
	y    float32
	anim n.Animation
}

type pendingRowAnchor struct {
	kind uint8 // 1=keep, 2=keepWithin, 3=anchor, 4=scrollToRow, 5=scrollToRowWithin
	row  int
	y    float32
	anim []n.Animation
}

func newTranscriptList() *transcriptList {
	return &transcriptList{
		scroll:            n.NewScrollState(),
		endOverlayRelease: n.NewSignal(float64(0)),
		reveals:           &transcriptReveals{},
	}
}

func (l *transcriptList) attach(el *n.ListElement[transcriptListItem, string]) {
	l.el = el
	if l.scroll == nil {
		l.scroll = n.NewScrollState()
	}
	if l.endOverlayRelease == nil {
		l.endOverlayRelease = n.NewSignal(float64(0))
	}
	if l.reveals == nil {
		l.reveals = &transcriptReveals{}
	}
	el.FollowEndThreshold(conversationui.TranscriptFollowThreshold)
	el.TrackScroll(l.scroll)
	el.EndOverlayRelease(l.endOverlayRelease)
	el.Reveals(l.reveals.Peek())
	if l.followAnim != nil {
		el.FollowAnimation(*l.followAnim)
	}
	if l.pendingScrollEnd {
		el.ScrollToEnd(l.pendingScrollAnim...)
		l.pendingScrollEnd = false
		l.pendingScrollAnim = nil
	}
	if p := l.pendingEndFrom; p != nil {
		el.ScrollToEndFromRow(p.row, p.y, p.anim)
		l.pendingEndFrom = nil
	}
	if p := l.pendingAnchor; p != nil {
		switch p.kind {
		case 1:
			el.KeepRow(p.row, p.y)
		case 2:
			el.KeepRowWithinContent(p.row, p.y)
		case 3:
			el.AnchorRow(p.row, p.y, p.anim...)
		case 4:
			if len(p.anim) > 0 {
				el.ScrollToRow(p.row, p.y, p.anim[0])
			}
		case 5:
			if len(p.anim) > 0 {
				el.ScrollToRowWithinContent(p.row, p.y, p.anim[0])
			}
		}
		l.pendingAnchor = nil
	}
}

func (l *transcriptList) ScrollState() *n.ScrollState {
	if l == nil {
		return nil
	}
	if l.scroll == nil {
		l.scroll = n.NewScrollState()
	}
	return l.scroll
}

func (l *transcriptList) FollowingEnd() bool {
	if l == nil || l.el == nil {
		return true
	}
	return l.el.FollowingEnd()
}

func (l *transcriptList) AtEnd() bool {
	if l == nil || l.el == nil {
		return true
	}
	return l.el.AtEnd()
}

func (l *transcriptList) ScrollEdges() (before, after float32) {
	if l == nil || l.scroll == nil {
		return 0, 0
	}
	y := l.scroll.Y()
	return y, max(0, l.scroll.MaxY()-y)
}

func (l *transcriptList) ScrollIntoView(row int) {
	if l != nil && l.el != nil {
		l.el.ScrollTo(row, 0)
	}
}

func (l *transcriptList) ScrollTo(row int, align ...s.Alignment) {
	if l != nil && l.el != nil {
		var a s.Alignment
		if len(align) > 0 {
			a = align[0]
		}
		l.el.ScrollTo(row, a)
	}
}

func (l *transcriptList) Visible() (int, int) {
	if l == nil || l.el == nil {
		return 0, 0
	}
	return l.el.Visible()
}

func (l *transcriptList) ScrollToStart(row int) {
	if l != nil && l.el != nil {
		l.el.ScrollTo(row, s.Start)
	}
}

func (l *transcriptList) KeepRow(row int, y float32) {
	if l == nil {
		return
	}
	if l.el != nil {
		l.el.KeepRow(row, y)
		return
	}
	l.pendingAnchor = &pendingRowAnchor{kind: 1, row: row, y: y}
	l.pendingEndFrom, l.pendingScrollEnd = nil, false
}

func (l *transcriptList) KeepRowWithinContent(row int, y float32) {
	if l == nil {
		return
	}
	if l.el != nil {
		l.el.KeepRowWithinContent(row, y)
		return
	}
	l.pendingAnchor = &pendingRowAnchor{kind: 2, row: row, y: y}
	l.pendingEndFrom, l.pendingScrollEnd = nil, false
}

func (l *transcriptList) KeepRowRevealWithinContent(row int, y float32, first, end int, topInset, bottomInset float32, anim n.Animation) {
	if l != nil && l.el != nil {
		l.el.KeepRowRevealWithinContent(row, y, first, end, topInset, bottomInset, anim)
	}
}

func (l *transcriptList) AnchorRow(row int, y float32, anim ...n.Animation) {
	if l == nil {
		return
	}
	if l.el != nil {
		l.el.AnchorRow(row, y, anim...)
		return
	}
	l.pendingAnchor = &pendingRowAnchor{kind: 3, row: row, y: y, anim: append([]n.Animation(nil), anim...)}
	l.pendingEndFrom, l.pendingScrollEnd = nil, false
}

func (l *transcriptList) ScrollToRow(row int, y float32, anim n.Animation) {
	if l == nil {
		return
	}
	if l.el != nil {
		l.el.ScrollToRow(row, y, anim)
		return
	}
	l.pendingAnchor = &pendingRowAnchor{kind: 4, row: row, y: y, anim: []n.Animation{anim}}
	l.pendingEndFrom, l.pendingScrollEnd = nil, false
}

func (l *transcriptList) ScrollToRowWithinContent(row int, y float32, anim n.Animation) {
	if l == nil {
		return
	}
	if l.el != nil {
		l.el.ScrollToRowWithinContent(row, y, anim)
		return
	}
	l.pendingAnchor = &pendingRowAnchor{kind: 5, row: row, y: y, anim: []n.Animation{anim}}
	l.pendingEndFrom, l.pendingScrollEnd = nil, false
}

func (l *transcriptList) ReleaseRow() {
	if l == nil {
		return
	}
	if l.el != nil {
		l.el.ReleaseRow()
		return
	}
	l.pendingAnchor = nil
}

func (l *transcriptList) ScrollToEnd(anim ...n.Animation) {
	if l == nil {
		return
	}
	if l.el != nil {
		l.el.ScrollToEnd(anim...)
		return
	}
	l.pendingScrollEnd = true
	l.pendingScrollAnim = append([]n.Animation(nil), anim...)
	l.pendingEndFrom, l.pendingAnchor = nil, nil
}

func (l *transcriptList) ScrollToEndFromRow(row int, y float32, anim n.Animation) {
	if l == nil {
		return
	}
	if l.el != nil {
		l.el.ScrollToEndFromRow(row, y, anim)
		return
	}
	l.pendingEndFrom = &pendingEndFromRow{row: row, y: y, anim: anim}
	l.pendingScrollEnd, l.pendingAnchor = false, nil
}

func (l *transcriptList) SetFollowAnimation(a *n.Animation) {
	if l == nil {
		return
	}
	l.followAnim = a
	if l.el != nil {
		if a == nil {
			l.el.FollowAnimation()
		} else {
			l.el.FollowAnimation(*a)
		}
	}
}

func (l *transcriptList) ClearFollowAnimation() {
	l.SetFollowAnimation(nil)
}

func (l *transcriptList) SetEndOverlay(el n.Element) {
	if l != nil && l.el != nil {
		l.el.EndOverlay(el)
	}
}

func (l *transcriptList) SetEndOverlayRelease(px float32) {
	if l == nil {
		return
	}
	if l.endOverlayRelease == nil {
		l.endOverlayRelease = n.NewSignal(float64(px)).OwnedWrite()
	} else if l.endOverlayRelease.Peek() != float64(px) {
		l.endOverlayRelease.Set(float64(px))
	}
}

func (l *transcriptList) SetReveals(reveals []n.ListReveal) {
	if l == nil {
		return
	}
	cp := append([]n.ListReveal(nil), reveals...)
	if l.reveals == nil {
		l.reveals = &transcriptReveals{}
	}
	l.reveals.items = cp
	if l.el != nil {
		l.el.Reveals(cp)
	}
}

func (l *transcriptList) JumpToTop() {
	if l != nil && l.scroll != nil {
		l.scroll.ScrollTo(0, 0)
	}
}

func (v *View) transcriptListFor(sessionID string) *transcriptList {
	if v.lists == nil {
		v.lists = map[string]*transcriptList{}
	}
	l := v.lists[sessionID]
	if l == nil {
		l = newTranscriptList()
		v.lists[sessionID] = l
	}
	return l
}
