package app

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"testing"
	"testing/synctest"
	"time"

	"shioji/internal/protocol"
)

func TestReconnectCancelsStalledTransportDial(t *testing.T) {
	for _, flow := range []string{"command repair", "path handoff", "event watch", "archive deletion"} {
		t.Run(flow, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				// The controller remains alive well beyond the dial budget.
				ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
				defer cancel()
				stalled := func(lifetime context.Context) (net.Conn, error) {
					<-lifetime.Done()
					return nil, lifetime.Err()
				}
				route := AuthenticatedDevicePath{ID: "mesh", Dial: stalled}
				c := NewAuthenticatedDeviceController("", "worker", "mesh", []AuthenticatedDevicePath{route})
				var err error
				start := time.Now()
				switch flow {
				case "command repair":
					_, err = connectWorkerGenerationWithTimeout(ctx, stalled, "worker", "gen", time.Second)
				case "path handoff":
					_, _, _, _, err = c.preparePath(ctx, "mesh", "gen", 0, protocol.ReadinessQuery{})
				case "archive deletion":
					c.startArchiveDelete(ctx, &protocol.Client{DeviceID: "worker", Epoch: "current"}, Job{
						epoch: "current", Method: "session.delete",
						Apply: func(_ *Model, _ json.RawMessage, e error) { err = e },
					})
					select {
					case update := <-c.Updates:
						update(NewModel())
					case <-time.After(11 * time.Second):
						t.Fatal("archive connection exceeded its 10s dial budget")
					}
				case "event watch":
					events, stop := c.observeEvents(ctx, "worker", "gen", 0)
					defer stop()
					select {
					case result := <-events:
						err = result.err
					case <-ctx.Done():
						t.Fatal("watch never reported a dial failure")
					}
				}
				if ctx.Err() != nil || !errors.Is(err, context.DeadlineExceeded) {
					t.Fatalf("dial returned %v after %v, controller error %v", err, time.Since(start), ctx.Err())
				}
			})
		})
	}
}
