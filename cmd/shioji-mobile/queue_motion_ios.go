package main

import (
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"shioji/internal/domain"
)

const mobileQueueArrivalDuration = 360 * time.Millisecond

type mobileQueueArrival struct {
	operation string
	source    ui.Rect
	started   time.Time
}

type mobileQueueSource struct {
	bounds ui.Rect
	left   time.Time
	turn   string
}

type mobileQueueMotion struct {
	epoch     string
	arrivals  []*mobileQueueArrival
	display   domain.QueueState
	sources   map[string]mobileQueueSource
	consumed  string
	following bool
}

const queueSourceLifetime = 5 * time.Second

func (m *mobileQueueMotion) enqueue(operation string, source ui.Rect) {
	if operation == "" {
		return
	}
	for _, a := range m.arrivals {
		if a.operation == operation {
			a.source = source
			return
		}
	}
	m.arrivals = append(m.arrivals, &mobileQueueArrival{
		operation: operation,
		source:    source,
	})
}

func (m *mobileQueueMotion) arrivalFor(operation string) *mobileQueueArrival {
	for _, a := range m.arrivals {
		if a.operation == operation {
			return a
		}
	}
	return nil
}

func (m *mobileQueueMotion) syncArrivals(c *ui.Context, q domain.QueueState) bool {
	if len(m.arrivals) == 0 {
		return false
	}
	now := c.Now()
	reduce := c.Preferences().ReduceMotion
	active := false
	m.arrivals = slices.DeleteFunc(m.arrivals, func(a *mobileQueueArrival) bool {
		if a == nil || a.operation == "" {
			return true
		}
		present := slices.ContainsFunc(q.Items, func(item domain.QueueItem) bool {
			return item.Input.OperationID == a.operation
		})
		if !present {
			// Keep awaiting while not yet started only briefly; once started and gone, drop it.
			return !a.started.IsZero()
		}
		if reduce {
			return true
		}
		if a.started.IsZero() {
			a.started = now
		}
		if now.Sub(a.started) >= mobileQueueArrivalDuration {
			return true
		}
		active = true
		c.AnimationFrame()
		return false
	})
	return active
}

func (a *mobileQueueArrival) progress(c *ui.Context) float32 {
	if a == nil || a.started.IsZero() || c.Preferences().ReduceMotion {
		return 1
	}
	elapsed := c.Now().Sub(a.started)
	if elapsed >= mobileQueueArrivalDuration {
		return 1
	}
	p := max(float32(elapsed)/float32(mobileQueueArrivalDuration), 0)
	c.AnimationFrame()
	return mobileSendEase(p)
}

func (m *mobileQueueMotion) remember(item domain.QueueItem, bounds ui.Rect) {
	if item.Input.OperationID == "" || bounds.W <= 0 {
		return
	}
	if m.sources == nil {
		m.sources = make(map[string]mobileQueueSource)
	}
	source := m.sources[item.Input.OperationID]
	source.bounds, source.left = bounds, time.Time{}
	m.sources[item.Input.OperationID] = source
}

func (m *mobileQueueMotion) observe(c *ui.Context, queue domain.QueueState, items []domain.Item, epoch string, send *mobileSendScroll, animate bool) {
	if m.epoch != epoch {
		m.epoch, m.sources, m.consumed, m.arrivals = epoch, nil, "", nil
	}
	m.following = animate
	if m.consumed != "" && !slices.ContainsFunc(queue.Items, func(item domain.QueueItem) bool {
		return item.Input.OperationID == m.consumed
	}) {
		m.consumed = ""
	}
	for operation, source := range m.sources {
		if slices.ContainsFunc(queue.Items, func(item domain.QueueItem) bool { return item.Input.OperationID == operation }) {
			continue
		}
		if source.left.IsZero() {
			source.left = c.Now()
			m.sources[operation] = source
		} else if c.Now().Sub(source.left) >= queueSourceLifetime {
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
				m.consumed = operation
			}
		}
	}
}

func (m *mobileQueueMotion) steerDeparture(c *ui.Context, send *mobileSendScroll, active bool) (remaining float32, lifting, ok bool) {
	if len(m.display.Items) != 1 || c.Preferences().ReduceMotion {
		return 0, false, false
	}
	operation := m.display.Items[0].Input.OperationID
	if motion := send.motionFor("input:" + operation); motion != nil && motion.steer && motion.queued && (motion.started || m.following) {
		return 1 - motion.progress, motion.started, true
	}
	if source := m.sources[operation]; m.following && active && source.turn != "" && !source.left.IsZero() {
		// The queue update can also arrive first. Keep the panel in place
		// while the confirmed input is still on its way to the transcript.
		c.After(queueSourceLifetime - c.Now().Sub(source.left))
		return 1, false, true
	}
	return 0, false, false
}
