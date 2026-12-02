package conversationui

import (
	"slices"
	"time"

	n "github.com/egoist/mygo/ui"

	"shioji/internal/domain"
)

const (
	transcriptRefreshFadeDuration = 200 * time.Millisecond
	transcriptRefreshSwapDuration = 240 * time.Millisecond
	transcriptRefreshRiseOffset   = float32(14)
)

type transcriptSnapshotSignature struct {
	count      int
	firstID    string
	lastID     string
	lastOrder  int64
	lastLen    int
	lastParts  int
	lastStatus string
	lastFinal  bool
	turnCount  int
	lastTurn   string
	lastTurnSt domain.ExecutionState
}

func makeTranscriptSnapshotSignature(detail domain.SessionDetail, items []domain.Item) transcriptSnapshotSignature {
	sig := transcriptSnapshotSignature{
		count:     len(items),
		turnCount: len(detail.Turns),
	}
	if len(items) > 0 {
		first, last := items[0], items[len(items)-1]
		sig.firstID = first.ID
		sig.lastID = last.ID
		sig.lastOrder = last.Order
		sig.lastLen = len(last.Text)
		sig.lastParts = len(last.Parts)
		sig.lastStatus = last.Status
		sig.lastFinal = last.Final
	}
	if len(detail.Turns) > 0 {
		lastTurn := detail.Turns[len(detail.Turns)-1]
		sig.lastTurn = lastTurn.ID
		sig.lastTurnSt = lastTurn.Status
	}
	return sig
}

// TranscriptRefreshMotion bridges a full-page history replacement (for example
// after returning from background suspension and re-fetching an invalidated
// history window) with a single-owner entrance transition on the transcript
// container.
type TranscriptRefreshMotion struct {
	session     string
	thread      string
	invalidated bool
	signature   transcriptSnapshotSignature
	active      bool
	startAlpha  float32
	rise        float32
	duration    time.Duration
}

// Swapping reports whether the transcript is currently playing a full-window
// replacement rise, during which ListState.FollowAnimation should stay idle.
func (m *TranscriptRefreshMotion) Swapping() bool {
	return m.active && m.rise > 0
}

// Observe tracks invalidated -> fresh history transitions for sid and applies
// the active transition directly to frame.
func (m *TranscriptRefreshMotion) Observe(c *n.Context, frame n.Element, sid string, detail domain.SessionDetail, items []domain.Item, allow, emerging bool) {
	thread := detail.Session.ThreadID
	invalidated := detail.History != nil && detail.History.Invalidated
	sig := makeTranscriptSnapshotSignature(detail, items)
	if emerging || sid == "" || m.session != sid || m.thread != thread {
		*m = TranscriptRefreshMotion{
			session:     sid,
			thread:      thread,
			invalidated: invalidated,
			signature:   sig,
		}
		return
	}
	if m.invalidated && !invalidated && detail.HasLoadedHistory() && allow && sig != m.signature {
		prevLastID := m.signature.lastID
		overlaps := prevLastID != "" && slices.ContainsFunc(items, func(item domain.Item) bool {
			return item.ID == prevLastID
		})
		m.active = true
		if !overlaps {
			m.startAlpha = 0.15
			m.rise = transcriptRefreshRiseOffset
			m.duration = transcriptRefreshSwapDuration
		} else {
			m.startAlpha = 0.65
			m.rise = 0
			m.duration = transcriptRefreshFadeDuration
		}
		frame.Jump("transcript-refresh-progress", 0)
	}
	m.invalidated = invalidated
	m.signature = sig
	if m.active {
		if !allow {
			m.active = false
			m.rise = 0
			frame.Jump("transcript-refresh-progress", 1)
			return
		}
		progress := frame.AnimateTo("transcript-refresh-progress", 1, n.Animation{
			Duration: m.duration,
			Ease:     n.EaseOut,
		})
		frame.Opacity(m.startAlpha + (1-m.startAlpha)*progress)
		if m.rise > 0 {
			frame.Translate(0, m.rise*(1-progress))
		}
		if frame.Settled("transcript-refresh-progress") {
			m.active = false
			m.rise = 0
		}
	}
}

type deferredNoticeState struct {
	since time.Time
}

// DeferredNoticeVisible suppresses brief transient connection notices (such as
// quick reconnect/snapshot syncs when returning from background) for delay so
// the conversation layout does not jump, while showing persistent or error
// states immediately when deferring is false.
func DeferredNoticeVisible(c *n.Context, key string, active, deferring bool, delay time.Duration) bool {
	state := n.Local(c.Root(), key, func() deferredNoticeState { return deferredNoticeState{} })
	if !active {
		state.since = time.Time{}
		return false
	}
	if !deferring || delay <= 0 {
		state.since = time.Time{}
		return true
	}
	if state.since.IsZero() {
		state.since = c.Now()
	}
	elapsed := c.Now().Sub(state.since)
	if elapsed < delay {
		c.After(delay - elapsed)
		return false
	}
	return true
}
