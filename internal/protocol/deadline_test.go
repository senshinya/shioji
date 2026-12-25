package protocol

import (
	"context"
	"net"
	"testing"
	"testing/synctest"
	"time"
)

type delayedCancelConn struct {
	net.Conn
	started chan struct{}
}

func (c *delayedCancelConn) SetDeadline(d time.Time) error {
	if !d.IsZero() && !d.After(time.Now()) {
		close(c.started)
		// Simulate a cancellation callback descheduled just before the write.
		time.Sleep(time.Second)
	}
	return c.Conn.SetDeadline(d)
}

func TestCancellationCannotExpireNextRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, b := net.Pipe()
		defer a.Close()
		defer b.Close()
		conn := &delayedCancelConn{a, make(chan struct{})}
		ctx, cancel := context.WithCancel(t.Context())
		reset := deadline(ctx, conn)
		cancel()
		<-conn.started
		reset()

		// Reuse the same connection after the first request completed.
		defer deadline(t.Context(), conn)()
		time.Sleep(2 * time.Second)
		go b.Write([]byte{42})
		var data [1]byte
		if _, err := conn.Read(data[:]); err != nil || data[0] != 42 {
			t.Fatalf("previous cancellation interrupted a new read: %v", err)
		}
	})
}
