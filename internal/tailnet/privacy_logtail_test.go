//go:build !ts_omit_logtail

package tailnet

import (
	"context"
	"io"
	"tailscale.com/logtail"
	"testing"
)

func TestProductionLoggerDropsAuthorizationBeforeBuffering(t *testing.T) {
	configurePrivacy()
	buf := logtail.NewMemoryBuffer(8)
	logger := logtail.NewLogger(logtail.Config{Buffer: buf, Stderr: io.Discard}, func(string, ...any) {})
	defer func() { ctx, cancel := context.WithCancel(context.Background()); cancel(); logger.Shutdown(ctx) }()
	logger.Logf("auth https://login.example/invalid-secret")
	if raw, _ := buf.TryReadLine(); len(raw) != 0 {
		t.Fatal("production logger buffered authorization", string(raw))
	}
}
