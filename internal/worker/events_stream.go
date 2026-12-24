package worker

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"shioji/internal/perf"
	"strings"
	"time"

	"shioji/internal/domain"
	"shioji/internal/protocol"
)

type itemCoalesceKey struct {
	sessionID string
	itemID    string
	workID    string
}

func isCoalesceableItemUpsert(e domain.Event) (itemCoalesceKey, bool) {
	if e.Type != "item.upsert" || e.Item == nil {
		return itemCoalesceKey{}, false
	}
	if e.Item.Kind == "user" || e.Item.Kind == "request" || e.Item.WorkID != "" {
		return itemCoalesceKey{}, false
	}
	if e.Workspace != nil || e.Session != nil || e.Operation != nil || e.Request != nil ||
		e.Turn != nil || e.Plan != nil || e.Queue != nil || e.Work != nil || e.WorkItem != nil ||
		e.Goal != nil || e.Deletion != nil || e.ArchivePolicy != nil || e.ContextUsage != nil ||
		e.HistoryTurnOrder != nil || e.Quota != nil || e.PromptSuggestion != "" ||
		e.DelegatedChild != nil || e.OrchestrationPolicy != nil {
		return itemCoalesceKey{}, false
	}
	return itemCoalesceKey{sessionID: e.SessionID, itemID: e.Item.ID}, true
}

func isCoalesceableWorkItem(e domain.Event) (itemCoalesceKey, bool) {
	if e.Type != "work.item" || e.WorkItem == nil || e.WorkID == "" {
		return itemCoalesceKey{}, false
	}
	if e.Workspace != nil || e.Session != nil || e.Operation != nil || e.Request != nil ||
		e.Turn != nil || e.Plan != nil || e.Queue != nil || e.Work != nil || e.Item != nil ||
		e.Goal != nil || e.Deletion != nil || e.ArchivePolicy != nil || e.ContextUsage != nil ||
		e.HistoryTurnOrder != nil || e.Quota != nil || e.PromptSuggestion != "" ||
		e.DelegatedChild != nil || e.OrchestrationPolicy != nil {
		return itemCoalesceKey{}, false
	}
	return itemCoalesceKey{sessionID: e.SessionID, workID: e.WorkID, itemID: e.WorkItem.ID}, true
}

// coalesceEvents drops superseded intermediate item.upsert / work.item snapshots
// for the same item within a single page, preserving strict sequence order,
// barrier boundaries (such as history.reset), and the final event sequence.
func coalesceEvents(events []domain.Event, head int64) []domain.Event {
	if len(events) <= 1 {
		out := make([]domain.Event, 0, len(events))
		for _, e := range events {
			if e.Sequence > head {
				break
			}
			out = append(out, e)
		}
		return out
	}
	kept := make([]bool, len(events))
	lastIdx := make(map[itemCoalesceKey]int, 8)
	limit := 0
	for i, e := range events {
		if e.Sequence > head {
			break
		}
		limit = i + 1
		kept[i] = true

		if key, ok := isCoalesceableItemUpsert(e); ok {
			if prev, exists := lastIdx[key]; exists {
				kept[prev] = false
			}
			lastIdx[key] = i
			continue
		}
		if key, ok := isCoalesceableWorkItem(e); ok {
			if prev, exists := lastIdx[key]; exists {
				kept[prev] = false
			}
			lastIdx[key] = i
			continue
		}
		// Preserve requests, resets, usage, terminal and other ordered boundaries.
		clear(lastIdx)
	}
	out := make([]domain.Event, 0, limit)
	for i := 0; i < limit; i++ {
		if kept[i] {
			out = append(out, events[i])
		}
	}
	return out
}

func (s *Server) buildEventPage(after, afterQuota int64, generation string, allowCoalesce bool) (EventPage, error) {
	head, err := s.store.JournalSequence()
	if err != nil {
		return EventPage{}, err
	}
	fetchLimit := 100
	if allowCoalesce {
		// Fetch a deeper window so coalesced token bursts pack cleanly into
		// a single page instead of forcing extra catch-up round trips.
		fetchLimit = 250
	}
	events, err := s.store.Events(after, fetchLimit)
	if err != nil {
		return EventPage{}, err
	}
	limit := 0
	for _, e := range events {
		if e.Sequence > head {
			break
		}
		limit++
	}
	raw := events[:limit]
	quotaVersion, quotaUpdates := s.quotaUpdatesAfter(afterQuota)
	page := EventPage{Generation: generation, Sequence: head, QuotaVersion: quotaVersion, QuotaUpdates: quotaUpdates}

	selected := raw
	if allowCoalesce && len(raw) > 1 {
		contiguous := raw[0].Sequence == after+1
		for i := 1; contiguous && i < len(raw); i++ {
			if raw[i].Sequence != raw[i-1].Sequence+1 {
				contiguous = false
			}
		}
		if contiguous {
			coalesced := coalesceEvents(raw, head)
			if len(coalesced) < len(raw) {
				selected = coalesced
				page.Coalesced = true
				page.FromSequence = after
			}
		}
	}

	size := 0
	for _, e := range selected {
		b, _ := json.Marshal(e)
		if size+len(b) > 768<<10 && len(page.Events) > 0 {
			break
		}
		size += len(b)
		page.Events = append(page.Events, e)
	}
	if perf.Enabled && len(raw) > 0 {
		before, _ := json.Marshal(raw)
		after, _ := json.Marshal(selected)
		perf.Counts("stream.events", int64(len(raw)), int64(len(selected)))
		perf.Counts("stream.bytes", int64(len(before)), int64(len(after)))
	}
	return page, nil
}

func (s *Server) waitForActivity(ctx context.Context, q EventsQuery, wait time.Duration) error {
	waitCtx := ctx
	var cancelWait context.CancelFunc
	var stopQuotaWatch func()
	if wait > 0 {
		wake, already := s.quotaWatchChannel(q.AfterQuota)
		var ready <-chan struct{}
		if q.WatchReadiness && !already {
			ready, already = s.readinessWatch(q.AfterReadiness)
		}
		if already {
			wait = 0
		} else if wake != nil {
			waitCtx, cancelWait = context.WithCancel(ctx)
			done := make(chan struct{})
			go func() {
				select {
				case <-ready:
					cancelWait()
				case <-wake:
					cancelWait()
				case <-done:
				}
			}()
			stopQuotaWatch = func() {
				close(done)
				cancelWait()
			}
		}
	}
	waitErr := s.store.WaitEvents(waitCtx, q.After, q.Generation, wait)
	if stopQuotaWatch != nil {
		stopQuotaWatch()
	}
	if waitErr != nil && !(errors.Is(waitErr, context.Canceled) && ctx.Err() == nil) {
		return waitErr
	}
	return nil
}

// serveEventStream upgrades an authenticated connection into a continuous
// server-push event stream, eliminating per-batch client request RTTs while
// retaining cursor semantics and periodic keepalive heartbeats.
func (s *Server) serveEventStream(conn net.Conn, codec *protocol.Codec, f protocol.Frame) {
	q, err := decode[EventsQuery](f.Body)
	result := protocol.Frame{Type: "result", ID: f.ID, Epoch: f.Epoch, DeviceID: s.store.DeviceID()}
	if err != nil {
		result.Error = err.Error()
	}
	conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	if codec.Write(result) != nil || err != nil {
		return
	}
	conn.SetDeadline(time.Time{})

	streamCtx, cancelStream := context.WithCancel(s.ctx)
	defer cancelStream()

	streamConn := codec.UnwrapConn(conn)
	// Detect client disconnect immediately by draining/watching the read side.
	go func() {
		var tmp [1]byte
		_, _ = streamConn.Read(tmp[:])
		cancelStream()
	}()

	wait := time.Duration(max(1_000, min(q.WaitMS, 15_000))) * time.Millisecond
	after := q.After
	afterQuota := q.AfterQuota
	generation := q.Generation

	for streamCtx.Err() == nil {
		q.After, q.AfterQuota = after, afterQuota
		if waitErr := s.waitForActivity(streamCtx, q, wait); waitErr != nil {
			if streamCtx.Err() != nil {
				return
			}
			errFrame := protocol.Frame{Type: "event", Epoch: f.Epoch, DeviceID: s.store.DeviceID(), Error: waitErr.Error()}
			conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			_ = codec.Write(errFrame)
			return
		}
		if streamCtx.Err() != nil {
			return
		}
		// Coalesce rapid bursts for one native display frame (~12 ms).
		timer := time.NewTimer(12 * time.Millisecond)
		select {
		case <-streamCtx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		page, pageErr := s.buildEventPage(after, afterQuota, generation, q.Coalesce)
		if pageErr != nil {
			errFrame := protocol.Frame{Type: "event", Epoch: f.Epoch, DeviceID: s.store.DeviceID(), Error: pageErr.Error()}
			conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			_ = codec.Write(errFrame)
			return
		}
		if q.WatchReadiness {
			page.ReadinessVersion = s.readinessVersion()
			q.AfterReadiness = page.ReadinessVersion
		}
		body, mErr := json.Marshal(page)
		if mErr != nil {
			return
		}
		conn.SetWriteDeadline(time.Now().Add(15 * time.Second))
		if err := codec.Write(protocol.Frame{
			Type:     "event",
			Epoch:    f.Epoch,
			DeviceID: s.store.DeviceID(),
			Body:     body,
		}); err != nil {
			if strings.Contains(err.Error(), "frame exceeds limit") {
				errFrame := protocol.Frame{Type: "event", Epoch: f.Epoch, DeviceID: s.store.DeviceID(), Error: err.Error()}
				conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
				_ = codec.Write(errFrame)
			}
			return
		}
		if len(page.Events) > 0 {
			after = page.Events[len(page.Events)-1].Sequence
		}
		if page.QuotaVersion > afterQuota {
			afterQuota = page.QuotaVersion
		}
	}
}
