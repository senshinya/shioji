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

type deferredNoticeState struct {
	phase deferredNoticePhase
	since time.Time
}

// DeferredNoticeVisible suppresses brief transient connection notices (such as
// quick reconnect/snapshot syncs when returning from background) for delay so
// the conversation layout does not jump, while showing persistent or error
// states immediately when deferring is false.
func DeferredNoticeVisible(c *n.Context, key string, active, deferring bool, delay time.Duration) bool {
	state := n.Local(c.Root(), key, func() deferredNoticeState { return deferredNoticeState{} })
	if !active {
		state.phase = deferredNoticeIdle
		state.since = time.Time{}
		return false
	}
	if !deferring || delay <= 0 {
		state.phase = deferredNoticeVisible
		state.since = time.Time{}
		return true
	}
	if state.phase == deferredNoticeVisible {
		return true
	}
	if state.phase != deferredNoticeWaiting || state.since.IsZero() {
		state.phase = deferredNoticeWaiting
		state.since = c.Now()
	}
	elapsed := c.Now().Sub(state.since)
	if elapsed < delay {
		c.After(delay - elapsed)
		return false
	}
	state.phase = deferredNoticeVisible
	return true
}
