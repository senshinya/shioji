//go:build ios || android

package main

import (
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"shioji/internal/conversationui"
)

// mobileTranscriptItem is the stable keyed entry passed to data-driven ui.List
// for a mobile conversation transcript.
type mobileTranscriptItem struct {
	key string
	idx int
}

// mobileTranscriptList bridges a mounted virtualized transcript *ui.ListElement
// and its *ui.ScrollState so streaming, history, queue, find, and content motion
// modules share one retained handle.
type mobileTranscriptList struct {
	process                conversationui.ProcessState
	el                     *ui.ListElement[mobileTranscriptItem, string]
	scroll                 *ui.ScrollState
	followAnim             *ui.Animation
	endOverlayRelease      *ui.Signal[float64]
	queueOverlayRelease    float32
	composerOverlayRelease float32
	reveals                *ui.Signal[[]ui.ListReveal]
	rowKey                 func(int) any
	pendingScrollEnd       bool
	pendingScrollAnim      []ui.Animation
	pendingActions         []func(*ui.ListElement[mobileTranscriptItem, string])
}

func newMobileTranscriptList() *mobileTranscriptList {
	return &mobileTranscriptList{
		scroll:            ui.NewScrollState(),
		endOverlayRelease: ui.NewSignal(float64(0)).OwnedWrite(),
		reveals:           ui.NewSignalFunc([]ui.ListReveal(nil), slices.Equal).OwnedWrite(),
	}
}

func (l *mobileTranscriptList) attach(el *ui.ListElement[mobileTranscriptItem, string]) {
	l.el = el
	if l.scroll == nil {
		l.scroll = ui.NewScrollState()
	}
	if l.endOverlayRelease == nil {
		l.endOverlayRelease = ui.NewSignal(float64(0)).OwnedWrite()
	}
	if l.reveals == nil {
		l.reveals = ui.NewSignalFunc([]ui.ListReveal(nil), slices.Equal).OwnedWrite()
	}
	el.FollowEndThreshold(conversationui.TranscriptFollowThreshold)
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
	if len(l.pendingActions) > 0 {
		actions := l.pendingActions
		l.pendingActions = nil
		for _, fn := range actions {
			fn(el)
		}
	}
}

func (l *mobileTranscriptList) runOrQueue(fn func(*ui.ListElement[mobileTranscriptItem, string])) {
	if l == nil {
		return
	}
	if l.el != nil {
		fn(l.el)
		return
	}
	l.pendingActions = append(l.pendingActions, fn)
}

func (l *mobileTranscriptList) ScrollState() *ui.ScrollState {
	if l == nil {
		return nil
	}
	if l.scroll == nil {
		l.scroll = ui.NewScrollState()
	}
	return l.scroll
}

func (l *mobileTranscriptList) FollowingEnd() bool {
	if l == nil || l.el == nil {
		return true
	}
	return l.el.FollowingEnd()
}

func (l *mobileTranscriptList) AtEnd() bool {
	if l == nil || l.el == nil {
		return true
	}
	return l.el.AtEnd()
}

func (l *mobileTranscriptList) ScrollEdges() (before, after float32) {
	if l == nil || l.scroll == nil {
		return 0, 0
	}
	y := l.scroll.Y()
	return y, max(0, l.scroll.MaxY()-y)
}

func (l *mobileTranscriptList) ScrollIntoView(row int) {
	if l != nil && l.el != nil {
		l.el.ScrollTo(row, 0)
	}
}

func (l *mobileTranscriptList) ScrollTo(row int, align ...s.Alignment) {
	if l != nil && l.el != nil {
		var a s.Alignment
		if len(align) > 0 {
			a = align[0]
		}
		l.el.ScrollTo(row, a)
	}
}

func (l *mobileTranscriptList) ScrollToStart(row int) {
	if l != nil && l.el != nil {
		l.el.ScrollTo(row, s.Start)
	}
}

func (l *mobileTranscriptList) Visible() (int, int) {
	if l == nil || l.el == nil {
		return 0, 0
	}
	return l.el.Visible()
}

func (l *mobileTranscriptList) KeepRow(row int, y float32) {
	l.runOrQueue(func(el *ui.ListElement[mobileTranscriptItem, string]) { el.KeepRow(row, y) })
}

func (l *mobileTranscriptList) keepDisclosure(key string, row int, y float32, opening bool) {
	l.runOrQueue(func(el *ui.ListElement[mobileTranscriptItem, string]) {
		el.KeepDisclosure(key, row, y, opening, mobileToolDisclosureDuration)
	})
}

func (l *mobileTranscriptList) KeepRowWithinContent(row int, y float32) {
	l.runOrQueue(func(el *ui.ListElement[mobileTranscriptItem, string]) { el.KeepRowWithinContent(row, y) })
}

func (l *mobileTranscriptList) KeepRowRevealWithinContent(row int, y float32, first, end int, topInset, bottomInset float32, anim ui.Animation) {
	l.runOrQueue(func(el *ui.ListElement[mobileTranscriptItem, string]) {
		el.KeepRowRevealWithinContent(row, y, first, end, topInset, bottomInset, anim)
	})
}

func (l *mobileTranscriptList) AnchorRow(row int, y float32, anim ...ui.Animation) {
	a := append([]ui.Animation(nil), anim...)
	l.runOrQueue(func(el *ui.ListElement[mobileTranscriptItem, string]) { el.AnchorRow(row, y, a...) })
}

func (l *mobileTranscriptList) ScrollToRow(row int, y float32, anim ui.Animation) {
	l.runOrQueue(func(el *ui.ListElement[mobileTranscriptItem, string]) { el.ScrollToRow(row, y, anim) })
}

func (l *mobileTranscriptList) ScrollToRowWithinContent(row int, y float32, anim ui.Animation) {
	l.runOrQueue(func(el *ui.ListElement[mobileTranscriptItem, string]) { el.ScrollToRowWithinContent(row, y, anim) })
}

func (l *mobileTranscriptList) ReleaseRow() {
	l.runOrQueue(func(el *ui.ListElement[mobileTranscriptItem, string]) { el.ReleaseRow() })
}

func (l *mobileTranscriptList) ScrollToEnd(anim ...ui.Animation) {
	if l == nil {
		return
	}
	if l.el != nil {
		l.el.ScrollToEnd(anim...)
		return
	}
	l.pendingScrollEnd = true
	l.pendingScrollAnim = append([]ui.Animation(nil), anim...)
}

func (l *mobileTranscriptList) ScrollToEndFromRow(row int, y float32, anim ui.Animation) {
	l.runOrQueue(func(el *ui.ListElement[mobileTranscriptItem, string]) { el.ScrollToEndFromRow(row, y, anim) })
}

func (l *mobileTranscriptList) SetFollowAnimation(a *ui.Animation) {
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

func (l *mobileTranscriptList) ClearFollowAnimation() {
	l.SetFollowAnimation(nil)
}

func (l *mobileTranscriptList) SetEndOverlay(el ui.Element) {
	if l != nil && l.el != nil {
		l.el.EndOverlay(el)
	}
}

func (l *mobileTranscriptList) SetEndOverlayRelease(px float32) {
	if l == nil {
		return
	}
	l.queueOverlayRelease = px
	l.composerOverlayRelease = 0
	if l.endOverlayRelease != nil {
		l.endOverlayRelease.Set(float64(px))
	}
}

func (l *mobileTranscriptList) SetQueueOverlayRelease(px float32) {
	if l == nil {
		return
	}
	l.queueOverlayRelease = px
	if l.endOverlayRelease != nil {
		l.endOverlayRelease.Set(float64(l.queueOverlayRelease + l.composerOverlayRelease))
	}
}

func (l *mobileTranscriptList) SetComposerOverlayRelease(px float32) {
	if l == nil {
		return
	}
	l.composerOverlayRelease = px
	if l.endOverlayRelease != nil {
		l.endOverlayRelease.Set(float64(l.queueOverlayRelease + l.composerOverlayRelease))
	}
}

func (l *mobileTranscriptList) SetReveals(reveals []ui.ListReveal) {
	if l == nil {
		return
	}
	cp := append([]ui.ListReveal(nil), reveals...)
	if l.reveals == nil {
		l.reveals = ui.NewSignalFunc(cp, slices.Equal).OwnedWrite()
	} else {
		l.reveals.Set(cp)
	}
}

func (l *mobileTranscriptList) Reveals() []ui.ListReveal {
	if l == nil || l.reveals == nil {
		return nil
	}
	return l.reveals.Peek()
}

func (l *mobileTranscriptList) FollowAnimation() *ui.Animation {
	if l == nil {
		return nil
	}
	return l.followAnim
}

func (l *mobileTranscriptList) EndOverlayRelease() float32 {
	if l == nil || l.endOverlayRelease == nil {
		return 0
	}
	return float32(l.endOverlayRelease.Peek())
}

func (l *mobileTranscriptList) SetRowKey(fn func(int) any) {
	if l != nil {
		l.rowKey = fn
	}
}

func (l *mobileTranscriptList) Key(index int) any {
	if l == nil || l.rowKey == nil {
		return nil
	}
	return l.rowKey(index)
}

func (l *mobileTranscriptList) JumpToTop() {
	if l != nil && l.scroll != nil {
		l.scroll.ScrollTo(0, 0)
	}
}

func (a *mobileApp) transcriptListFor(sessionID string) *mobileTranscriptList {
	if a.history == nil {
		a.history = map[string]*mobileTranscriptList{}
	}
	l := a.history[sessionID]
	if l == nil {
		l = newMobileTranscriptList()
		a.history[sessionID] = l
	}
	return l
}
