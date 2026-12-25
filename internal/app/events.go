package app

import (
	"context"
	"net"
	"time"

	"shioji/internal/protocol"
)

type eventResult struct {
	readinessChanged bool
	page             protocol.EventPage
	err              error
}

// Event observation has its own authenticated connection so a parked watch
// never holds the command client's lock. Cursors, not wake notifications,
// carry delivery across bursts, slow readers and reconnects.
func (c *Controller) observeEvents(ctx context.Context, device, generation string, after int64) (<-chan eventResult, context.CancelFunc) {
	ctx, cancel := context.WithCancel(ctx)
	results := make(chan eventResult, 1)
	dial := c.dial
	if c.paths != nil {
		id := c.paths.active()
		dial = func(ctx context.Context) (net.Conn, error) { return c.paths.dialRoute(ctx, id) }
	}
	c.networkWG.Add(1)
	go func() {
		defer c.networkWG.Done()
		send := func(result eventResult) bool {
			select {
			case results <- result:
				return true
			case <-ctx.Done():
				return false
			}
		}
		attempt, done := context.WithTimeout(ctx, c.adaptiveHandshakeTimeout())
		conn, err := dialWorkerTransport(ctx, attempt, dial)
		if err != nil {
			done()
			send(eventResult{err: err})
			return
		}
		defer conn.Close()
		stop := context.AfterFunc(ctx, func() { conn.Close() })
		defer stop()
		client, err := protocol.Connect(attempt, conn, device)
		done()
		if err != nil {
			send(eventResult{err: err})
			return
		}
		var afterQuota int64
		watch := c.Directory != "" && c.paths == nil && c.configuredSSH() == nil && client.Worker != nil && client.Worker.ReadinessEvents
		var revision uint64
		deliver := func(page protocol.EventPage, err error) bool {
			changed := watch && page.ReadinessVersion > revision
			if changed {
				revision = page.ReadinessVersion
			}
			return send(eventResult{page: page, err: err, readinessChanged: changed})
		}
		if client.EventStreamVersion >= protocol.EventStreamVersion {
			openCtx, openDone := context.WithTimeout(ctx, max(15*time.Second, c.adaptiveHandshakeTimeout()))
			stream, sErr := client.OpenEventStream(openCtx, protocol.EventsQuery{WatchReadiness: watch, AfterReadiness: revision, After: after, AfterQuota: afterQuota, Generation: generation, WaitMS: 15_000, Coalesce: true})
			openDone()
			if sErr != nil {
				send(eventResult{err: sErr})
				return
			}
			for ctx.Err() == nil {
				readCtx, readDone := context.WithTimeout(ctx, c.adaptiveEventReadTimeout())
				page, nextErr := stream.Next(readCtx)
				readDone()
				if !deliver(page, nextErr) || nextErr != nil {
					return
				}
			}
			return
		}
		for ctx.Err() == nil {
			var page protocol.EventPage
			callCtx, done := context.WithTimeout(ctx, 20*time.Second)
			err = client.Call(callCtx, "events.watch", protocol.EventsQuery{WatchReadiness: watch, AfterReadiness: revision, After: after, AfterQuota: afterQuota, Generation: generation, WaitMS: 15_000}, &page)
			done()
			if !deliver(page, err) || err != nil {
				return
			}
			if len(page.Events) > 0 {
				after = page.Events[len(page.Events)-1].Sequence
			}
			if page.QuotaVersion > afterQuota {
				afterQuota = page.QuotaVersion
			}
		}
	}()
	return results, cancel
}
