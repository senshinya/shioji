package ui

import (
	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
)

// transcriptListItem is the stable keyed entry passed to data-driven ui.List
// for a conversation transcript.
type transcriptListItem struct {
	key string
	idx int
}

// transcriptList bridges a mounted virtualized transcript *n.ListElement and
// its *n.ScrollState so streaming, history, queue, find, and content motion
// modules share one retained handle.
type transcriptList struct {
	el                *n.ListElement[transcriptListItem, string]
	scroll            *n.ScrollState
	followAnim        *n.Animation
	endOverlayRelease *n.Signal[float64]
	reveals           *n.Signal[[]n.ListReveal]
	pendingScrollEnd  bool
	pendingScrollAnim []n.Animation
}

func newTranscriptList() *transcriptList {
	return &transcriptList{
		scroll:            n.NewScrollState(),
		endOverlayRelease: n.NewSignal(float64(0)),
		reveals:           n.NewSignalFunc([]n.ListReveal(nil), nil),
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
		l.reveals = n.NewSignalFunc([]n.ListReveal(nil), nil)
	}
	el.TrackScroll(l.scroll)
	el.EndOverlayRelease(l.endOverlayRelease)
	el.Reveals(l.reveals)
	if l.followAnim != nil {
		el.FollowAnimation(*l.followAnim)
	}
	if l.pendingScrollEnd {
		el.ScrollToEnd(l.pendingScrollAnim...)
		l.pendingScrollEnd = false
		l.pendingScrollAnim = nil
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

func (l *transcriptList) ScrollToStart(row int) {
	if l != nil && l.el != nil {
		l.el.ScrollTo(row, s.Start)
	}
}

func (l *transcriptList) KeepRow(row int, y float32) {
	if l != nil && l.el != nil {
		l.el.KeepRow(row, y)
	}
}

func (l *transcriptList) KeepRowWithinContent(row int, y float32) {
	if l != nil && l.el != nil {
		l.el.KeepRowWithinContent(row, y)
	}
}

func (l *transcriptList) KeepRowRevealWithinContent(row int, y float32, first, end int, topInset, bottomInset float32, anim n.Animation) {
	if l != nil && l.el != nil {
		l.el.KeepRowRevealWithinContent(row, y, first, end, topInset, bottomInset, anim)
	}
}

func (l *transcriptList) AnchorRow(row int, y float32, anim ...n.Animation) {
	if l != nil && l.el != nil {
		l.el.AnchorRow(row, y, anim...)
	}
}

func (l *transcriptList) ScrollToRow(row int, y float32, anim n.Animation) {
	if l != nil && l.el != nil {
		l.el.ScrollToRow(row, y, anim)
	}
}

func (l *transcriptList) ScrollToRowWithinContent(row int, y float32, anim n.Animation) {
	if l != nil && l.el != nil {
		l.el.ScrollToRowWithinContent(row, y, anim)
	}
}

func (l *transcriptList) ReleaseRow() {
	if l != nil && l.el != nil {
		l.el.ReleaseRow()
	}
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
}

func (l *transcriptList) ScrollToEndFromRow(row int, y float32, anim n.Animation) {
	if l != nil && l.el != nil {
		l.el.ScrollToEndFromRow(row, y, anim)
	}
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
		l.endOverlayRelease = n.NewSignal(float64(px))
	} else {
		l.endOverlayRelease.Set(float64(px))
	}
}

func (l *transcriptList) SetReveals(reveals []n.ListReveal) {
	if l == nil {
		return
	}
	cp := append([]n.ListReveal(nil), reveals...)
	if l.reveals == nil {
		l.reveals = n.NewSignalFunc(cp, nil)
	} else {
		l.reveals.Set(cp)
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
