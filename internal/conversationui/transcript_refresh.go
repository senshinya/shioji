package conversationui

import (
	"time"

	n "github.com/egoist/mygo/ui"
)

type deferredNoticePhase int

const (
	deferredNoticeIdle deferredNoticePhase = iota
	deferredNoticeWaiting
	deferredNoticeVisible
)

type deferredNoticeInput struct {
	active    bool
	deferring bool
	delay     time.Duration
}

// DeferredNotice suppresses brief transient connection notices (such as quick
// reconnect/snapshot syncs when returning from background) for delay so the
// conversation layout does not jump, while showing persistent or error states
// immediately when deferring is false.
type DeferredNotice struct {
	visible *n.Signal[bool]
}

// NewDeferredNotice creates a reactive deferred-notice controller bound to the
// current component lifecycle. source is tracked reactively; Visible() returns
// a reactive boolean suitable for ui.Show, memos, or style bindings.
func NewDeferredNotice(source func() (active, deferring bool, delay time.Duration)) *DeferredNotice {
	c := n.Current()
	visible := n.NewSignal(false)
	phase := deferredNoticeIdle
	var since time.Time
	var cancelTimer func()

	clearTimer := func() {
		if cancelTimer != nil {
			cancelTimer()
			cancelTimer = nil
		}
	}
	n.OnCleanup(clearTimer)

	n.Watch(func() deferredNoticeInput {
		active, deferring, delay := source()
		return deferredNoticeInput{active: active, deferring: deferring, delay: delay}
	}, func(in, _ deferredNoticeInput) {
		if !in.active {
			clearTimer()
			phase = deferredNoticeIdle
			since = time.Time{}
			visible.Set(false)
			return
		}
		if !in.deferring || in.delay <= 0 {
			clearTimer()
			phase = deferredNoticeVisible
			since = time.Time{}
			visible.Set(true)
			return
		}
		if phase == deferredNoticeVisible {
			visible.Set(true)
			return
		}
		now := c.Now()
		if phase != deferredNoticeWaiting || since.IsZero() {
			phase = deferredNoticeWaiting
			since = now
		}
		remaining := in.delay - now.Sub(since)
		if remaining <= 0 {
			clearTimer()
			phase = deferredNoticeVisible
			visible.Set(true)
			return
		}
		clearTimer()
		visible.Set(false)
		cancelTimer = c.After(remaining, func() {
			cancelTimer = nil
			if phase == deferredNoticeWaiting {
				phase = deferredNoticeVisible
				visible.Set(true)
			}
		})
	})

	return &DeferredNotice{visible: visible}
}

// Visible reports reactively whether the notice should be shown.
func (d *DeferredNotice) Visible() bool {
	if d == nil || d.visible == nil {
		return false
	}
	return d.visible.Get()
}

// Peek reports whether the notice is currently shown without subscribing.
func (d *DeferredNotice) Peek() bool {
	if d == nil || d.visible == nil {
		return false
	}
	return d.visible.Peek()
}
