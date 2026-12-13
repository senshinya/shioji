//go:build ios || android

package main

import (
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/domain"
)

const mobileQueueArrivalDuration = 360 * time.Millisecond

type mobileQueueArrival struct {
	operation              string
	input                  domain.Submission
	source                 ui.Rect
	started                time.Time
	provisional, confirmed bool
}

type mobileQueueSource struct {
	bounds ui.Rect
	left   time.Time
	turn   string
}

type mobileQueueMotion struct {
	epoch               string
	arrivals            []*mobileQueueArrival
	display             domain.QueueState
	sources             map[string]mobileQueueSource
	consumed            string
	consumedRevision    int64
	following           bool
	composerHeightUntil time.Time
	editID              string
	manual              *mobileQueuedSend
	revSig              *ui.Signal[uint64]
	ctx                 *ui.Context
	departureTimerStop  func()
}

func (m *mobileQueueMotion) rev() *ui.Signal[uint64] {
	if m.revSig == nil {
		m.revSig = ui.NewSignal(uint64(0))
	}
	if c := ui.TryCurrent(); c != nil {
		m.ctx = c
	}
	return m.revSig
}

func (m *mobileQueueMotion) bump() {
	if m.revSig == nil {
		return
	}
	run := func() {
		m.revSig.Set(m.revSig.Peek() + 1)
	}
	if m.ctx != nil && ui.TryCurrent() == nil {
		m.ctx.Batch(run)
		return
	}
	run()
}

type mobileQueuedSend struct {
	item       domain.Item
	generation string
}

func (m *mobileQueueMotion) beginManual(item domain.QueueItem, revision int64, turn, generation string, send *mobileSendScroll) *mobileQueuedSend {
	op := item.Input.OperationID
	if op == "" {
		return nil
	}
	message := queueItemMessage(item.Input)
	now := time.Now()
	message.ID, message.TurnID, message.Status, message.Final, message.SentAt = "input:"+op, turn, "dispatching", true, &now
	source := m.sources[op]
	delete(m.sources, op)
	m.consumed, m.consumedRevision = op, revision
	m.manual = &mobileQueuedSend{item: message, generation: generation}
	send.begin(op, generation, source.bounds, turn != "", true)
	m.bump()
	return m.manual
}

func (m *mobileQueueMotion) manualInput(generation string, items []domain.Item) *domain.Item {
	if m.manual == nil {
		return nil
	}
	if m.manual.generation != generation || slices.ContainsFunc(items, func(item domain.Item) bool {
		return item.ID == m.manual.item.ID && item.Kind == "user"
	}) {
		m.manual = nil
		return nil
	}
	return &m.manual.item
}

const queueSourceLifetime = 15 * time.Second

func (m *mobileQueueMotion) enqueue(operation string, source ui.Rect) {
	if operation == "" {
		return
	}
	for _, a := range m.arrivals {
		if a.operation == operation {
			a.source = source
			m.bump()
			return
		}
	}
	m.arrivals = append(m.arrivals, &mobileQueueArrival{
		operation: operation,
		source:    source,
	})
	m.bump()
}

func (m *mobileQueueMotion) enqueueSubmission(in domain.Submission, source ui.Rect) *mobileQueueArrival {
	if in.OperationID == "" {
		return nil
	}
	for _, a := range m.arrivals {
		if a.operation == in.OperationID {
			a.input = in
			a.source = source
			a.provisional = true
			m.bump()
			return a
		}
	}
	a := &mobileQueueArrival{
		operation:   in.OperationID,
		input:       in,
		source:      source,
		provisional: true,
	}
	m.arrivals = append(m.arrivals, a)
	m.bump()
	return a
}

func (a *mobileQueueArrival) matches(item domain.QueueItem) bool {
	if a == nil || a.operation == "" {
		return false
	}
	return item.ID == a.operation || item.Input.OperationID == a.operation
}

func (m *mobileQueueMotion) arrivalFor(operation string) *mobileQueueArrival {
	for _, a := range m.arrivals {
		if a.operation == operation {
			return a
		}
	}
	return nil
}

func (m *mobileQueueMotion) arrivalForItem(item domain.QueueItem) *mobileQueueArrival {
	for _, a := range m.arrivals {
		if a.matches(item) {
			return a
		}
	}
	return nil
}

func (m *mobileQueueMotion) projectQueue(sid string, q domain.QueueState) domain.QueueState {
	if sid == "" {
		return q
	}
	cloned := false
	if m.consumed != "" && slices.ContainsFunc(q.Items, func(item domain.QueueItem) bool {
		return item.Input.OperationID == m.consumed
	}) {
		q.Items = slices.DeleteFunc(slices.Clone(q.Items), func(item domain.QueueItem) bool {
			return item.Input.OperationID == m.consumed
		})
		cloned = true
	}
	for _, a := range m.arrivals {
		if a == nil || !a.provisional || a.operation == "" || a.operation == m.consumed {
			continue
		}
		if slices.ContainsFunc(q.Items, a.matches) {
			continue
		}
		if !cloned {
			q.Items = slices.Clone(q.Items)
			q.SessionID = sid
			cloned = true
		}
		q.Items = append(q.Items, domain.QueueItem{ID: a.operation, Input: a.input})
	}
	return q
}

func (m *mobileQueueMotion) syncArrivals(model *app.Model, q domain.QueueState) bool {
	c := ui.Current()
	if len(m.arrivals) == 0 {
		return false
	}
	now := time.Now()
	reduce := false
	if c != nil {
		now = c.Now()
		reduce = ui.Untrack(func() bool { return c.Preferences().ReduceMotion })
	}
	active := false
	m.arrivals = slices.DeleteFunc(m.arrivals, func(a *mobileQueueArrival) bool {
		if a == nil || a.operation == "" {
			return true
		}
		hasRow := slices.ContainsFunc(q.Items, a.matches)
		var pending, uncertain, streamReceipt bool
		if model != nil {
			_, pending = model.Pending[a.operation]
			uncertain = model.UncertainSubmissions[a.operation]
			streamReceipt = model.Resolved[a.operation] && slices.ContainsFunc(model.Snapshot.Operations, func(op domain.Operation) bool {
				return op.ID == a.operation && op.State == domain.OperationConfirmed
			})
		}
		if hasRow {
			a.provisional = false
		} else if a.provisional {
			// The event stream delivers the queue write before its receipt. If
			// both arrive with a removal, never bring the departed row back.
			if streamReceipt || !a.confirmed && (!pending || uncertain) {
				return true
			}
		} else {
			// Keep awaiting while not yet started only briefly; once started and gone, drop it.
			return !a.started.IsZero()
		}
		if reduce {
			a.started = now.Add(-mobileQueueArrivalDuration)
		} else if a.started.IsZero() {
			// Input callbacks can run after a long idle. Start on the first drawn frame.
			a.started = now
			m.composerHeightUntil = now.Add(mobileQueueArrivalDuration)
		}
		if !a.provisional && now.Sub(a.started) >= mobileQueueArrivalDuration {
			return true
		}
		if !reduce && now.Sub(a.started) < mobileQueueArrivalDuration {
			active = true
		}
		return false
	})
	return active
}

func (a *mobileQueueArrival) progress() float32 {
	c := ui.Current()
	if a == nil || a.started.IsZero() {
		return 1
	}
	now := time.Now()
	if c != nil {
		if ui.Untrack(func() bool { return c.Preferences().ReduceMotion }) {
			return 1
		}
		now = c.Now()
	}
	elapsed := now.Sub(a.started)
	if elapsed >= mobileQueueArrivalDuration {
		return 1
	}
	p := max(float32(elapsed)/float32(mobileQueueArrivalDuration), 0)
	return mobileComposerMotionEase(p)
}

func (m *mobileQueueMotion) remember(item domain.QueueItem, turn string, bounds ui.Rect) {
	if item.Input.OperationID == "" || item.Input.OperationID == m.consumed || bounds.W <= 0 {
		return
	}
	if m.sources == nil {
		m.sources = make(map[string]mobileQueueSource)
	}
	source := m.sources[item.Input.OperationID]
	source.bounds, source.turn, source.left = bounds, turn, time.Time{}
	m.sources[item.Input.OperationID] = source
}

func (m *mobileQueueMotion) observe(queue domain.QueueState, items []domain.Item, epoch string, send *mobileSendScroll, animate bool) {
	c := ui.Current()
	now := time.Now()
	if c != nil {
		now = c.Now()
	}
	if m.epoch != epoch {
		m.epoch, m.sources, m.consumed, m.arrivals = epoch, nil, "", nil
	}
	m.following = animate
	if m.consumed != "" {
		index := slices.IndexFunc(queue.Items, func(item domain.QueueItem) bool {
			return item.Input.OperationID == m.consumed
		})
		if index < 0 {
			m.consumed = ""
		} else if state := queue.Items[index].State; queue.Revision > m.consumedRevision &&
			(state == domain.QueueItemFailed || state == domain.QueueItemUnknown) {
			if sentID := "input:" + m.consumed; m.manual != nil && m.manual.item.ID == sentID {
				m.manual = nil
			}
			if send.operation == m.consumed {
				send.finishCurrent()
			}
			m.consumed = ""
		}
	}

	for operation, source := range m.sources {
		if slices.ContainsFunc(queue.Items, func(item domain.QueueItem) bool { return item.Input.OperationID == operation }) {
			continue
		}
		if source.left.IsZero() {
			source.left = now
			m.sources[operation] = source
		} else if now.Sub(source.left) >= queueSourceLifetime {
			delete(m.sources, operation)
		}
	}
	if len(m.sources) == 0 {
		return
	}
	for _, item := range items {
		operation, input := strings.CutPrefix(item.ID, "input:")
		if !input || item.Kind != "user" || item.Status != "sent" {
			continue
		}
		source, previous := m.sources[operation]
		if !previous {
			continue
		}
		delete(m.sources, operation)
		if animate && (send.operation == "" || send.started) {
			steer := source.turn != "" && source.turn == item.TurnID
			send.begin(operation, epoch, source.bounds, steer, true)
			if steer && len(queue.Items) == 1 && queue.Items[0].Input.OperationID == operation {
				// A sent item can reach the transcript before its queue update.
				m.consumed, m.consumedRevision = operation, queue.Revision
			}
		}
	}
}

func (m *mobileQueueMotion) departure(send *mobileSendScroll, active bool) (remaining float32, lifting, ok bool) {
	c := ui.Current()
	reduce := false
	now := time.Now()
	if c != nil {
		reduce = ui.Untrack(func() bool { return c.Preferences().ReduceMotion })
		now = c.Now()
	}
	if len(m.display.Items) != 1 || reduce {
		return 0, false, false
	}
	operation := m.display.Items[0].Input.OperationID
	if motion := send.motionFor("input:" + operation); motion != nil && motion.queued &&
		motion.source.W > 0 && (motion.started || m.following) {
		return 1 - motion.progress, motion.started, true
	}
	if source := m.sources[operation]; m.following && active && source.turn != "" && !source.left.IsZero() {
		// The queue update can also arrive first. Keep the panel in place
		// while the confirmed input is still on its way to the transcript.
		if rem := queueSourceLifetime - now.Sub(source.left); rem > 0 {
			if c != nil && m.departureTimerStop == nil {
				m.departureTimerStop = c.After(rem, func() {
					m.departureTimerStop = nil
					m.bump()
				})
			}
			return 1, false, true
		}
	}
	return 0, false, false
}
