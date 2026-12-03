package app

import (
	"context"
	"errors"
	"fmt"
	"net"
	"testing"
	"time"

	"shioji/internal/portforward"
	"shioji/internal/transport"
)

func TestDevicePathsWorkerUnavailableSelectionAndReplacement(t *testing.T) {
	cfg := DeviceConnection{
		ID:            "studio",
		DeviceID:      "dev-studio",
		ActiveRouteID: "lan",
		Routes: []DeviceRoute{
			{ID: "lan", SSH: transport.SSH{Target: "dev@192.168.1.10"}},
			{ID: "tailnet", SSH: transport.SSH{Target: "dev@100.88.0.10", TailnetPeer: "peer-1"}},
		},
	}
	p := newDevicePaths(cfg, nil)
	now := time.Now()
	p.record("lan", 0, now, errors.New("connection refused"))
	p.record("tailnet", 18*time.Millisecond, now, fmt.Errorf("%w: worker not running", transport.ErrWorkerUnavailable))

	states := p.states(now)
	if !pathsWorkerUnavailable(states) {
		t.Fatalf("expected pathsWorkerUnavailable=true, states=%+v", states)
	}
	if states[0].Phase != PathUnavailable {
		t.Fatalf("lan phase = %s, want unavailable", states[0].Phase)
	}
	if states[1].Phase != PathWorkerUnavailable || states[1].Timing == nil || states[1].Timing.Milliseconds <= 0 {
		t.Fatalf("tailnet state = %+v, want worker_unavailable with timing", states[1])
	}

	id, ssh, ok := p.preferredTransportRoute(now)
	if !ok || id != "tailnet" || ssh.Target != "dev@100.88.0.10" {
		t.Fatalf("preferredTransportRoute = (%q, %+v, %v), want tailnet", id, ssh, ok)
	}

	p.mu.Lock()
	rep, err := p.removalReplacementLocked("lan")
	p.mu.Unlock()
	if err != nil || rep != "tailnet" {
		t.Fatalf("removalReplacementLocked(lan) = (%q, %v), want tailnet", rep, err)
	}
}

func TestControllerEntersWorkerUnavailableWithoutMarkingConnected(t *testing.T) {
	c := NewController(t.TempDir())
	c.ExpectedDeviceID = "dev-studio"
	c.Dial = func(context.Context) (net.Conn, error) {
		return nil, fmt.Errorf("%w: shioji-worker exited", transport.ErrWorkerUnavailable)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go c.Run(ctx)

	var m Model
	deadline := time.After(5 * time.Second)
	for {
		select {
		case u := <-c.Updates:
			u(&m)
			if m.ConnectionPhase == ConnectionWorkerUnavailable {
				if m.Connected {
					t.Fatal("Model.Connected must remain false during ConnectionWorkerUnavailable")
				}
				if !m.WorkerUnavailable() || !m.DeviceTransportReachable(m.ConnectionID()) {
					t.Fatalf("expected WorkerUnavailable && TransportReachable, got phase=%v connected=%v", m.ConnectionPhase, m.Connected)
				}
				return
			}
		case <-deadline:
			t.Fatalf("timed out waiting for ConnectionWorkerUnavailable; last phase=%v err=%q", m.ConnectionPhase, m.ConnectionError)
		}
	}
}

func TestPortForwardFallsBackToSSHDialTCPWhenWorkerUnavailable(t *testing.T) {
	dialCalled := false
	serverConn, clientConn := net.Pipe()
	defer serverConn.Close()
	defer clientConn.Close()

	c := NewAuthenticatedDeviceController(t.TempDir(), "dev-studio", "tailnet", []AuthenticatedDevicePath{
		{
			ID: "tailnet",
			Dial: func(context.Context) (net.Conn, error) {
				return nil, fmt.Errorf("%w: worker down", transport.ErrWorkerUnavailable)
			},
			DialTCP: func(_ context.Context, host string, port int) (net.Conn, error) {
				dialCalled = true
				if host != "127.0.0.1" || port != 3000 {
					return nil, fmt.Errorf("unexpected target %s:%d", host, port)
				}
				return clientConn, nil
			},
		},
	})
	now := time.Now()
	c.paths.record("tailnet", 14*time.Millisecond, now, fmt.Errorf("%w: worker down", transport.ErrWorkerUnavailable))

	conn, err := c.dialPortForwardTCP(context.Background(), context.Background(), "dev-studio", portforward.Target{Host: "127.0.0.1", Port: 3000})
	if err != nil {
		t.Fatalf("dialPortForwardTCP failed: %v", err)
	}
	if !dialCalled || conn != clientConn {
		t.Fatalf("expected SSH DialTCP fallback, dialCalled=%v", dialCalled)
	}

	// Verify it does NOT fall back when route is truly network-unavailable.
	dialCalled = false
	c.paths.record("tailnet", 0, time.Now(), errors.New("network unreachable"))
	if _, err := c.dialPortForwardTCP(context.Background(), context.Background(), "dev-studio", portforward.Target{Host: "127.0.0.1", Port: 3000}); err == nil {
		t.Fatal("expected error when route is PathUnavailable")
	}
	if dialCalled {
		t.Fatal("must not call SSH DialTCP fallback when all routes are PathUnavailable")
	}
}
