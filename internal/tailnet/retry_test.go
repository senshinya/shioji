package tailnet

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"tailscale.com/client/local"
	"tailscale.com/tsnet"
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

type fakeLocalTransport struct{}

func (fakeLocalTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if strings.Contains(req.URL.Path, "watch-ipn-bus") {
		<-req.Context().Done()
		return nil, req.Context().Err()
	}
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(`{"BackendState":"Running"}`)),
	}, nil
}

func TestResetNetworkMarksResettingImmediatelyAndRebuildsServer(t *testing.T) {
	dir := t.TempDir()
	if err := writeIntent(dir, nodeIntent{Mode: "connected", Hostname: "ios-test"}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "identity"), []byte("placeholder"), 0600); err != nil {
		t.Fatal(err)
	}

	// Synchronous DialPeer gating: before Node.Run drains the reset action,
	// ResetNetwork must make DialPeer return ErrTailnetStarting rather than
	// letting callers dial a dying server or stamp offline.
	syncNode := NewOutboundNode(dir, nil)
	syncNode.server = &tsnet.Server{}
	syncNode.status = Snapshot{
		State: "Running",
		Peers: []Peer{{ID: "mac", Address: "100.64.0.2", Online: true}},
	}
	if !syncNode.ResetNetwork() {
		t.Fatal("ResetNetwork did not enqueue reset")
	}
	if _, err := syncNode.DialPeer(context.Background(), "mac", "100.64.0.2:22"); !errors.Is(err, ErrTailnetStarting) {
		t.Fatalf("DialPeer while resetting = %v, want ErrTailnetStarting", err)
	}

	// Staging login must never be marked resetting.
	stagingNode := NewOutboundNode(dir, nil)
	stagingNode.server = &tsnet.Server{}
	stagingNode.setStaging(true)
	stagingNode.status = Snapshot{State: "NeedsLogin", Authorizing: true}
	if !stagingNode.ResetNetwork() {
		t.Fatal("ResetNetwork did not enqueue")
	}
	stagingNode.mu.Lock()
	stagingResetting := stagingNode.resetting
	stagingNode.mu.Unlock()
	if stagingResetting {
		t.Fatal("ResetNetwork marked staging login node as resetting")
	}

	// Full Run lifecycle: ResetNetwork publishes Starting, rebuilds the server
	// once, and coalesces a rapid duplicate reset within resetMinInterval.
	var calls atomic.Int32
	firstDone := make(chan struct{})
	secondDone := make(chan struct{})
	var statesMu sync.Mutex
	var states []string

	n := NewOutboundNode(dir, func() ([]byte, error) { return make([]byte, 32), nil })
	n.startOverride = func(hostname string, staging bool) (*local.Client, error) {
		switch calls.Add(1) {
		case 1:
			close(firstDone)
		case 2:
			close(secondDone)
		}
		return &local.Client{Transport: fakeLocalTransport{}}, nil
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		n.Run(ctx, func(s Snapshot) {
			statesMu.Lock()
			states = append(states, s.State)
			statesMu.Unlock()
		})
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

	// Wait until the initial Running snapshot is published before triggering reset.
	deadline := time.Now().Add(2 * time.Second)
	for n.Snapshot().State != "Running" {
		if time.Now().After(deadline) {
			t.Fatalf("node never reached Running, state=%q", n.Snapshot().State)
		}
		time.Sleep(10 * time.Millisecond)
	}

	if !n.ResetNetwork() {
		t.Fatal("ResetNetwork failed to enqueue")
	}
	select {
	case <-secondDone:
	case <-time.After(2 * time.Second):
		t.Fatal("ResetNetwork did not rebuild server")
	}

	// A second ResetNetwork immediately afterward must be coalesced.
	n.ResetNetwork()
	time.Sleep(150 * time.Millisecond)
	if got := calls.Load(); got != 2 {
		t.Fatalf("duplicate ResetNetwork rebuilt server (%d starts, want 2)", got)
	}

	statesMu.Lock()
	sawRestartStarting := false
	seenRunning := false
	for _, st := range states {
		if st == "Running" {
			seenRunning = true
		} else if seenRunning && st == "Starting" {
			sawRestartStarting = true
			break
		}
	}
	statesMu.Unlock()
	if !sawRestartStarting {
		t.Fatalf("expected Starting snapshot during server rebuild, states=%v", states)
	}
}

func TestResetNetworkRespectsPausedAndPermanentUserActionError(t *testing.T) {
	// Paused mode must never start on ResetNetwork.
	pausedDir := t.TempDir()
	if err := writeIntent(pausedDir, nodeIntent{Mode: "paused", Hostname: "ios-test"}); err != nil {
		t.Fatal(err)
	}
	var pausedCalls atomic.Int32
	paused := NewOutboundNode(pausedDir, func() ([]byte, error) { return make([]byte, 32), nil })
	paused.startOverride = func(hostname string, staging bool) (*local.Client, error) {
		pausedCalls.Add(1)
		return &local.Client{Transport: fakeLocalTransport{}}, nil
	}
	pctx, pcancel := context.WithCancel(context.Background())
	pdone := make(chan struct{})
	go func() {
		defer close(pdone)
		paused.Run(pctx, func(Snapshot) {})
	}()
	paused.ResetNetwork()
	time.Sleep(150 * time.Millisecond)
	pcancel()
	<-pdone
	if got := pausedCalls.Load(); got != 0 {
		t.Fatalf("ResetNetwork started a paused node (%d calls)", got)
	}

	// Permanent ErrUserAction must not retry on ResetNetwork.
	errDir := t.TempDir()
	if err := writeIntent(errDir, nodeIntent{Mode: "connected", Hostname: "ios-test"}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(errDir, "identity"), []byte("placeholder"), 0600); err != nil {
		t.Fatal(err)
	}
	var errCalls atomic.Int32
	firstDone := make(chan struct{})
	n := NewOutboundNode(errDir, func() ([]byte, error) { return make([]byte, 32), nil })
	n.startOverride = func(hostname string, staging bool) (*local.Client, error) {
		if errCalls.Add(1) == 1 {
			close(firstDone)
		}
		return nil, ErrUserAction
	}
	ectx, ecancel := context.WithCancel(context.Background())
	edone := make(chan struct{})
	go func() {
		defer close(edone)
		n.Run(ectx, func(Snapshot) {})
	}()
	defer func() {
		ecancel()
		<-edone
	}()
	select {
	case <-firstDone:
	case <-time.After(2 * time.Second):
		t.Fatal("initial start did not run")
	}
	n.ResetNetwork()
	time.Sleep(150 * time.Millisecond)
	if got := errCalls.Load(); got != 1 {
		t.Fatalf("ResetNetwork retried permanent ErrUserAction (%d calls)", got)
	}
}

func TestWakeEscalatesToRestartWhenHealthReportsDeadReceiveLoop(t *testing.T) {
	dir := t.TempDir()
	if err := writeIntent(dir, nodeIntent{Mode: "connected", Hostname: "ios-test"}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "identity"), []byte("placeholder"), 0600); err != nil {
		t.Fatal(err)
	}

	var calls atomic.Int32
	var broken atomic.Bool
	firstDone := make(chan struct{})
	secondDone := make(chan struct{})
	n := NewOutboundNode(dir, func() ([]byte, error) { return make([]byte, 32), nil })
	n.healthRestartOverride = func() bool { return broken.Load() }
	n.startOverride = func(hostname string, staging bool) (*local.Client, error) {
		switch calls.Add(1) {
		case 1:
			close(firstDone)
		case 2:
			close(secondDone)
		}
		return &local.Client{Transport: fakeLocalTransport{}}, nil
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

	// Healthy node: WakeNetwork should not restart the server.
	n.WakeNetwork()
	time.Sleep(120 * time.Millisecond)
	if got := calls.Load(); got != 1 {
		t.Fatalf("healthy WakeNetwork unexpectedly restarted server (%d calls)", got)
	}

	// Broken receive loop: WakeNetwork must escalate to restartServer.
	broken.Store(true)
	n.WakeNetwork()
	select {
	case <-secondDone:
	case <-time.After(2 * time.Second):
		t.Fatal("WakeNetwork did not restart server when magicsock receive loop failed")
	}

	// Cooldown must prevent immediate restart loops if warning persists.
	n.WakeNetwork()
	time.Sleep(120 * time.Millisecond)
	if got := calls.Load(); got != 2 {
		t.Fatalf("health restart ignored cooldown (%d calls, want 2)", got)
	}
}
