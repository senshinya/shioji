package tailnet

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"tailscale.com/client/local"
)

func TestInvalidIdentityNeedsUserActionRatherThanRepeatedStartup(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "identity"), []byte("damaged encrypted identity"), 0600); err != nil {
		t.Fatal(err)
	}
	n := New(dir, func() ([]byte, error) { return make([]byte, 32), nil })
	_, err := n.start("retained", false)
	if !errors.Is(err, ErrUserAction) {
		t.Fatal("damaged identity classified as retryable", err)
	}
}

func TestStartupRetryBacksOffAndStopsForUserAction(t *testing.T) {
	var retry startupRetry
	now := time.Unix(100, 0)
	retry.fail(errors.New("temporary startup failure"), now)
	if retry.due(now) || !retry.due(now.Add(2*time.Second)) {
		t.Fatal("first failure busy loops or never retries")
	}
	retry.fail(errors.New("temporary startup failure"), now.Add(2*time.Second))
	if retry.due(now.Add(3*time.Second)) || !retry.due(now.Add(5*time.Second)) {
		t.Fatal("repeated failure did not back off")
	}
	retry.fail(ErrUserAction, now.Add(5*time.Second))
	if retry.due(now.Add(time.Hour)) {
		t.Fatal("credential failure automatically retried")
	}
	retry.fail(errors.New("temporary startup failure"), now.Add(time.Hour))
	if !retry.pending() {
		t.Fatal("pending retry reported false")
	}
	retry.clear()
	if retry.pending() || retry.due(now.Add(2*time.Hour)) {
		t.Fatal("pause did not cancel pending retry")
	}
}

func TestWakeRetriesPendingStartupBackoffImmediately(t *testing.T) {
	dir := t.TempDir()
	if err := writeIntent(dir, nodeIntent{Mode: "connected", Hostname: "ios-test"}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "identity"), []byte("placeholder"), 0600); err != nil {
		t.Fatal(err)
	}

	var calls atomic.Int32
	firstDone := make(chan struct{})
	secondDone := make(chan struct{})
	n := NewOutboundNode(dir, func() ([]byte, error) { return make([]byte, 32), nil })
	n.startOverride = func(hostname string, staging bool) (*local.Client, error) {
		switch calls.Add(1) {
		case 1:
			close(firstDone)
			return nil, errors.New("network unreachable")
		case 2:
			close(secondDone)
			return nil, errors.New("still offline")
		default:
			return nil, errors.New("still offline")
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		n.Run(ctx, func(Snapshot) {})
	}()
	defer func() {
		cancel()
		<-done
	}()

	select {
	case <-firstDone:
	case <-time.After(2 * time.Second):
		t.Fatal("initial start did not run")
	}

	// Trigger WakeNetwork immediately — it must bypass startupRetry backoff
	// and attempt start right away instead of waiting for ticker/backoff.
	started := time.Now()
	n.WakeNetwork()
	select {
	case <-secondDone:
		if elapsed := time.Since(started); elapsed > 500*time.Millisecond {
			t.Fatalf("WakeNetwork waited %v instead of retrying immediately", elapsed)
		}
	case <-time.After(800 * time.Millisecond):
		t.Fatal("WakeNetwork did not retry pending startup backoff immediately")
	}
}

func TestWakeDoesNotRetryPermanentUserActionError(t *testing.T) {
	dir := t.TempDir()
	if err := writeIntent(dir, nodeIntent{Mode: "connected", Hostname: "ios-test"}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "identity"), []byte("placeholder"), 0600); err != nil {
		t.Fatal(err)
	}

	var calls atomic.Int32
	firstDone := make(chan struct{})
	n := NewOutboundNode(dir, func() ([]byte, error) { return make([]byte, 32), nil })
	n.startOverride = func(hostname string, staging bool) (*local.Client, error) {
		if calls.Add(1) == 1 {
			close(firstDone)
		}
		return nil, ErrUserAction
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		n.Run(ctx, func(Snapshot) {})
	}()
	defer func() {
		cancel()
		<-done
	}()

	select {
	case <-firstDone:
	case <-time.After(2 * time.Second):
		t.Fatal("initial start did not run")
	}

	n.WakeNetwork()
	time.Sleep(150 * time.Millisecond)
	if got := calls.Load(); got != 1 {
		t.Fatalf("WakeNetwork retried permanent ErrUserAction (%d calls)", got)
	}
}
