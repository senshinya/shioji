package app

import (
	"context"
	"errors"
	"net"
	"shioji/internal/domain"
	"shioji/internal/protocol"
	"shioji/internal/tailnet"
	"shioji/internal/transport"
	"sync/atomic"
	"testing"
	"time"
)

func TestDevicePathsReportEachSSHLoginEvenWhenOffline(t *testing.T) {
	c := DeviceConnection{DeviceID: "worker", SSH: transport.SSH{Target: "alice@192.0.2.10", Port: 2222}, OtherSSH: []transport.SSH{{Target: "bob@100.64.0.10", Port: 2200, TailnetPeer: "peer"}}}.Normalized()
	p := newDevicePaths(c, func(context.Context, transport.SSH) (net.Conn, error) { return nil, net.ErrClosed })
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); p.run(ctx) }()
	defer func() { cancel(); <-done }()
	deadline := time.Now().Add(2 * time.Second)
	for {
		states := p.states(time.Now())
		if states[0].Endpoint != nil && states[1].Endpoint != nil {
			if states[0].Endpoint.User != "alice" || states[0].Endpoint.Port != 2222 || states[1].Endpoint.User != "bob" || states[1].Endpoint.Port != 2200 {
				t.Fatal("login metadata crossed routes", states)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("offline routes lost configured login metadata", states)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestDevicePathsProbeIdentityAndCancellation(t *testing.T) {
	p := testDevicePaths()
	var live atomic.Int32
	p.open = func(ctx context.Context, s transport.SSH) (net.Conn, error) {
		client, server := net.Pipe()
		live.Add(1)
		go func() {
			defer live.Add(-1)
			defer server.Close()
			identity := "worker"
			if s.Target == "mesh" {
				identity = "wrong-worker"
			}
			codec, epoch, err := protocol.Welcome(server, identity)
			if err != nil {
				return
			}
			for {
				var frame protocol.Frame
				if codec.Read(&frame) != nil {
					return
				}
				body := []byte(`{"deviceId":"worker"}`)
				if frame.Method != "device.ping" {
					t.Errorf("probe invoked business method %s", frame.Method)
					return
				}
				if codec.Write(protocol.Frame{Type: "result", ID: frame.ID, DeviceID: identity, Epoch: epoch, Body: body}) != nil {
					return
				}
			}
		}()
		return client, nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { p.run(ctx); close(done) }()
	deadline := time.Now().Add(2 * time.Second)
	for {
		s := p.states(time.Now())
		if s[0].Timing != nil && s[1].Phase == PathUnavailable {
			break
		}
		if time.Now().After(deadline) {
			cancel()
			t.Fatal("probe accepted wrong identity or never completed", s)
		}
		time.Sleep(time.Millisecond)
	}
	if p.preferred(time.Now()) != p.config.Routes[0].ID {
		t.Fatal("foreign worker selected")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("probe channels did not close")
	}
	deadline = time.Now().Add(time.Second)
	for live.Load() != 0 {
		if time.Now().After(deadline) {
			t.Fatal("probe transport leaked")
		}
		time.Sleep(time.Millisecond)
	}
}

func testDevicePaths() *devicePaths {
	c := DeviceConnection{DeviceID: "worker", SSH: transport.SSH{Target: "lan", Worker: "/worker"}, OtherSSH: []transport.SSH{{Target: "mesh", Worker: "/worker"}}}.Normalized()
	return newDevicePaths(c, nil)
}

func TestDevicePathSelectionRejectsJitterAndStaleSamples(t *testing.T) {
	p := testDevicePaths()
	a, b := p.config.Routes[0].ID, p.config.Routes[1].ID
	start := time.Unix(100, 0)
	for i := 0; i < 5; i++ {
		now := start.Add(time.Duration(i) * time.Second)
		p.record(a, 10*time.Millisecond, now, nil)
		p.record(b, 9*time.Millisecond, now, nil)
		if p.preferred(now) != a {
			t.Fatal("insignificant jitter changed route")
		}
	}
	for i := 0; i < 5; i++ {
		now := start.Add(time.Duration(i+5) * time.Second)
		p.record(a, 40*time.Millisecond, now, nil)
		p.record(b, 8*time.Millisecond, now, nil)
		p.preferred(now)
	}
	now := start.Add(10 * time.Second)
	p.record(a, 40*time.Millisecond, now, nil)
	p.record(b, 8*time.Millisecond, now, nil)
	if p.preferred(now) != b {
		t.Fatal("consistently faster route was not selected")
	}
	p.activate(b, now)
	for i := 0; i < 6; i++ {
		at := now.Add(time.Duration(i+1) * time.Second)
		p.record(a, time.Millisecond, at, nil)
		p.record(b, 30*time.Millisecond, at, nil)
		if p.preferred(at) != b {
			t.Fatal("cooldown did not prevent oscillation")
		}
	}
	p.record(b, 0, now.Add(7*time.Second), errors.New("link lost"))
	if p.preferred(now.Add(7*time.Second)) != a {
		t.Fatal("failed current route did not bypass cooldown")
	}
	p.activate(a, now.Add(7*time.Second))
	for _, s := range p.states(now.Add(time.Minute)) {
		if s.Timing != nil {
			t.Fatal("stale latency displayed as current")
		}
	}
}

func TestDevicePathNeedsNewObservationsBeforeSwitch(t *testing.T) {
	p := testDevicePaths()
	a, b := p.config.Routes[0].ID, p.config.Routes[1].ID
	now := time.Unix(100, 0)
	for i := 0; i < 3; i++ {
		p.record(a, 40*time.Millisecond, now, nil)
		p.record(b, 5*time.Millisecond, now, nil)
	}
	for i := 0; i < 20; i++ {
		if p.preferred(now) != a {
			t.Fatal("UI ticks counted as independent observations")
		}
	}
}

func TestDevicePathRemovingActiveWaitsForHandoff(t *testing.T) {
	p := testDevicePaths()
	a, b := p.config.Routes[0], p.config.Routes[1]
	p.record(a.ID, time.Millisecond, time.Now(), nil)
	p.record(b.ID, 4*time.Millisecond, time.Now(), nil)
	config := p.config
	config.Routes = []DeviceRoute{b}
	p.configure(config)
	if p.active() != a.ID {
		t.Fatal("removing a route silently changed the business transport")
	}
	if _, ok := p.ssh(a.ID); !ok {
		t.Fatal("old route unavailable before admitted handoff")
	}
	if p.preferred(time.Now()) != b.ID {
		t.Fatal("removed route still wins routing")
	}
	p.activate(b.ID, time.Now())
	if _, ok := p.ssh(a.ID); ok {
		t.Fatal("retired route retained after handoff")
	}
}

func TestAuthenticatedPathRemovalKeepsCurrentTransportUntilReadyHandoff(t *testing.T) {
	c := NewAuthenticatedDeviceController(t.TempDir(), "worker", "lan", []AuthenticatedDevicePath{
		{ID: "lan"}, {ID: "mesh"},
	})
	p := c.paths
	now := time.Now()
	p.record("lan", time.Millisecond, now, nil)
	var saved []string
	save := func(replacement string) error {
		saved = append(saved, replacement)
		return nil
	}
	if err := c.RemoveAuthenticatedDevicePath("lan", save); err == nil || len(saved) != 0 {
		t.Fatal("an unchecked backup allowed the active route to be removed")
	}
	p.record("mesh", time.Millisecond, now.Add(-16*time.Second), nil)
	if err := c.RemoveAuthenticatedDevicePath("lan", save); err == nil || len(saved) != 0 {
		t.Fatal("a stale backup observation allowed the active route to be removed")
	}
	p.record("mesh", time.Millisecond, now, nil)
	p.preparing("mesh")
	if err := c.RemoveAuthenticatedDevicePath("mesh", save); err == nil || len(saved) != 0 {
		t.Fatal("removed the route preparing for admission")
	}
	p.preparing("")
	saveErr := errors.New("registry write failed")
	if err := c.RemoveAuthenticatedDevicePath("lan", func(string) error { return saveErr }); !errors.Is(err, saveErr) ||
		len(p.config.Routes) != 2 || p.active() != "lan" {
		t.Fatal("the runtime changed despite a registry write failure", err)
	}
	if err := c.RemoveAuthenticatedDevicePath("lan", save); err != nil || len(saved) != 1 || saved[0] != "mesh" {
		t.Fatalf("did not remove the active route with a ready backup: %v %v", err, saved)
	}
	if p.active() != "lan" || p.preferred(now) != "mesh" || p.authenticated["lan"].ID != "lan" {
		t.Fatal("business transport retired before handoff, or the removed route could still win")
	}
	p.activate("mesh", now)
	if _, ok := p.authenticated["lan"]; ok {
		t.Fatal("removed transport remained after the replacement was admitted")
	}
	if err := c.RemoveAuthenticatedDevicePath("mesh", save); err == nil {
		t.Fatal("removed the last route")
	}
}

func TestDevicePathsKeepProbeTransportBeyondSampleTimeout(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	p := testDevicePaths()
	closed := make(chan struct{}, 4)
	p.open = func(openCtx context.Context, s transport.SSH) (net.Conn, error) {
		conn := handoffPipe(ctx, s.Target)
		context.AfterFunc(openCtx, func() { conn.Close(); closed <- struct{}{} })
		return conn, nil
	}
	done := make(chan struct{})
	go func() { p.run(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	deadline := time.Now().Add(time.Second)
	for {
		ready := 0
		for _, s := range p.states(time.Now()) {
			if s.Timing != nil {
				ready++
			}
		}
		if ready == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("probes did not connect")
		}
		time.Sleep(time.Millisecond)
	}
	select {
	case <-closed:
		t.Fatal("successful sample cancelled persistent probe connection")
	case <-time.After(100 * time.Millisecond):
	}
}

func TestDevicePathPerformanceSwitchNeedsTwentyMillisecondGain(t *testing.T) {
	for _, test := range []struct {
		name             string
		current, standby time.Duration
		switches         bool
	}{
		{name: "nineteen-milliseconds", current: 40 * time.Millisecond, standby: 21 * time.Millisecond},
		{name: "twenty-milliseconds", current: 40 * time.Millisecond, standby: 20 * time.Millisecond, switches: true},
		{name: "relative-gain-still-required", current: 100 * time.Millisecond, standby: 80 * time.Millisecond},
	} {
		t.Run(test.name, func(t *testing.T) {
			p := testDevicePaths()
			active, standby := p.config.Routes[0].ID, p.config.Routes[1].ID
			now := time.Unix(100, 0)
			selected := ""
			for i := 0; i < 6; i++ {
				at := now.Add(time.Duration(i) * time.Second)
				p.record(active, test.current, at, nil)
				p.record(standby, test.standby, at, nil)
				selected = p.preferred(at)
			}
			want := active
			if test.switches {
				want = standby
			}
			if selected != want {
				t.Fatal("unexpected route for sustained latency gain", selected, want)
			}
		})
	}
}

func TestDevicePathFailureBypassesTwentyMillisecondGainAndCooldown(t *testing.T) {
	p := testDevicePaths()
	active, standby := p.config.Routes[0].ID, p.config.Routes[1].ID
	now := time.Unix(100, 0)
	p.record(active, 5*time.Millisecond, now, nil)
	p.record(standby, 6*time.Millisecond, now, nil)
	p.switchedAt = now
	p.record(active, 0, now, errors.New("connection lost"))
	if got := p.preferred(now); got != standby {
		t.Fatal("real failure waited for latency gain or cooldown", got)
	}
}

func TestDevicePathsTailnetStartingStaysConnectingAndWakesImmediately(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var ready atomic.Bool
	var attempts atomic.Int32
	c := NewAuthenticatedDeviceController(t.TempDir(), "worker", "tailnet", []AuthenticatedDevicePath{
		{
			ID: "tailnet",
			Dial: func(context.Context) (net.Conn, error) {
				attempts.Add(1)
				if !ready.Load() {
					return nil, tailnet.ErrTailnetStarting
				}
				return handoffPipe(ctx, "worker"), nil
			},
		},
	})
	done := make(chan struct{})
	go func() { c.paths.run(ctx); close(done) }()
	defer func() { cancel(); <-done }()

	deadline := time.Now().Add(time.Second)
	for attempts.Load() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("probe did not attempt initial dial")
		}
		time.Sleep(time.Millisecond)
	}
	// Give probe loop a brief moment to record ErrTailnetStarting.
	time.Sleep(20 * time.Millisecond)
	states := c.paths.states(time.Now())
	if len(states) != 1 || states[0].Phase != PathConnecting {
		t.Fatalf("Tailnet starting marked route unavailable: %+v", states)
	}

	// Now simulate Tailnet reaching Running and waking routes immediately.
	ready.Store(true)
	started := time.Now()
	c.WakeRoutes()
	deadline = time.Now().Add(time.Second)
	for {
		states = c.paths.states(time.Now())
		if len(states) == 1 && (states[0].Phase == PathActive || states[0].Phase == PathReady) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("WakeRoutes did not break backoff promptly: %+v", states)
		}
		time.Sleep(5 * time.Millisecond)
	}
	if elapsed := time.Since(started); elapsed > 800*time.Millisecond {
		t.Fatalf("WakeRoutes took too long: %v", elapsed)
	}
}

func TestDevicePathsWakeRecoversStaleProbeClientQuickly(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var dials atomic.Int32
	firstPingDone := make(chan struct{})
	freezeFirst := make(chan struct{})
	c := NewAuthenticatedDeviceController(t.TempDir(), "worker", "tailnet", []AuthenticatedDevicePath{
		{
			ID: "tailnet",
			Dial: func(context.Context) (net.Conn, error) {
				n := dials.Add(1)
				if n > 1 {
					return handoffPipe(ctx, "worker"), nil
				}
				client, server := net.Pipe()
				go func() {
					defer server.Close()
					stop := context.AfterFunc(ctx, func() { server.Close() })
					defer stop()
					codec, _, err := protocol.WelcomeWorker(server, "worker", "gen-1", domain.WorkerBuild{})
					if err != nil {
						return
					}
					pings := 0
					for {
						var f protocol.Frame
						if codec.Read(&f) != nil {
							return
						}
						pings++
						if pings == 1 {
							result(codec, f, map[string]string{"deviceId": "worker"})
							close(firstPingDone)
							continue
						}
						// Simulate a half-open TCP socket after mobile suspension:
						// never reply until the client closes the stale stream.
						<-freezeFirst
						return
					}
				}()
				return client, nil
			},
		},
	})
	done := make(chan struct{})
	go func() { c.paths.run(ctx); close(done) }()
	defer func() {
		close(freezeFirst)
		cancel()
		<-done
	}()

	select {
	case <-firstPingDone:
	case <-time.After(2 * time.Second):
		t.Fatal("initial probe ping did not complete")
	}
	// Let the probe settle into its sleep timer before waking.
	time.Sleep(30 * time.Millisecond)

	started := time.Now()
	c.WakeRoutes()
	deadline := time.Now().Add(4 * time.Second)
	for dials.Load() < 2 {
		if time.Now().After(deadline) {
			t.Fatalf("stale probe client took too long to replace after WakeRoutes (dials=%d)", dials.Load())
		}
		time.Sleep(20 * time.Millisecond)
	}
	if elapsed := time.Since(started); elapsed >= 4*time.Second {
		t.Fatalf("stale probe recovery took %v, expected fast wake timeout (< 4s)", elapsed)
	}
}

func TestDevicePathsProbeAbortsStalledDialOnAttemptTimeout(t *testing.T) {
	prevAttempt := probeAttemptTimeout
	probeAttemptTimeout = 120 * time.Millisecond
	defer func() { probeAttemptTimeout = prevAttempt }()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var dials atomic.Int32
	firstCancelled := make(chan struct{})
	c := NewAuthenticatedDeviceController(t.TempDir(), "worker", "lan", []AuthenticatedDevicePath{
		{
			ID: "lan",
			Dial: func(dialCtx context.Context) (net.Conn, error) {
				if dials.Add(1) == 1 {
					<-dialCtx.Done()
					close(firstCancelled)
					return nil, dialCtx.Err()
				}
				return handoffPipe(ctx, "worker"), nil
			},
		},
	})
	done := make(chan struct{})
	go func() { c.paths.run(ctx); close(done) }()
	defer func() { cancel(); <-done }()

	started := time.Now()
	select {
	case <-firstCancelled:
	case <-time.After(time.Second):
		t.Fatal("stalled dial was not cancelled when probeAttemptTimeout expired")
	}
	if elapsed := time.Since(started); elapsed > 600*time.Millisecond {
		t.Fatalf("stalled dial took too long to abort: %v", elapsed)
	}

	c.WakeRoutes()
	deadline := time.Now().Add(2 * time.Second)
	for {
		states := c.paths.states(time.Now())
		if len(states) == 1 && (states[0].Phase == PathReady || states[0].Phase == PathActive) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("probe did not recover on subsequent attempt: %+v", states)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestDevicePathsDialTailnetStartingPreservesConnectingAndAvoidsUnavailable(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var dialErr atomic.Pointer[error]
	starting := error(tailnet.ErrTailnetStarting)
	dialErr.Store(&starting)

	c := NewAuthenticatedDeviceController(t.TempDir(), "worker", "tailnet", []AuthenticatedDevicePath{
		{
			ID: "tailnet",
			Dial: func(context.Context) (net.Conn, error) {
				if errp := dialErr.Load(); errp != nil && *errp != nil {
					return nil, *errp
				}
				return handoffPipe(ctx, "worker"), nil
			},
		},
	})

	// Seed a recent pre-suspend healthy sample so dial() attempts the active
	// route immediately after foreground resume.
	now := time.Now()
	c.paths.record("tailnet", 10*time.Millisecond, now, nil)
	if _, err := c.paths.dial(ctx); !errors.Is(err, tailnet.ErrTailnetStarting) {
		t.Fatalf("dial error = %v, want ErrTailnetStarting", err)
	}
	states := c.paths.states(time.Now())
	if len(states) != 1 || states[0].Phase != PathConnecting {
		t.Fatalf("Tailnet starting dial marked route unavailable: %+v", states)
	}

	// Next dial sees no healthy sample yet and waits cleanly instead of failing.
	if _, err := c.paths.dial(ctx); !errors.Is(err, errDevicePathsWaiting) {
		t.Fatalf("second dial error = %v, want errDevicePathsWaiting", err)
	}

	// Paused Tailnet is a real unavailable state and must still mark PathUnavailable.
	c.paths.record("tailnet", 10*time.Millisecond, time.Now(), nil)
	paused := error(tailnet.ErrTailnetPaused)
	dialErr.Store(&paused)
	if _, err := c.paths.dial(ctx); !errors.Is(err, tailnet.ErrTailnetPaused) {
		t.Fatalf("paused dial error = %v, want ErrTailnetPaused", err)
	}
	states = c.paths.states(time.Now())
	if len(states) != 1 || states[0].Phase != PathUnavailable {
		t.Fatalf("Tailnet paused dial phase = %+v, want PathUnavailable", states)
	}
}

func TestControllerDialTailnetStartingDoesNotPublishUnavailable(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var attempts atomic.Int32
	c := NewController(t.TempDir())
	c.ExpectedDeviceID = "worker"
	c.Dial = func(context.Context) (net.Conn, error) {
		attempts.Add(1)
		return nil, tailnet.ErrTailnetStarting
	}
	m := NewModel()
	done := make(chan struct{})
	go func() { defer close(done); c.Run(ctx) }()
	defer func() { cancel(); <-done }()

	deadline := time.Now().Add(3 * time.Second)
	for attempts.Load() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("controller did not attempt dial")
		}
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)
	for {
		select {
		case update := <-c.Updates:
			update(m)
		default:
			goto drained
		}
	}
drained:
	if m.ConnectionPhase == ConnectionUnavailable {
		t.Fatalf("ErrTailnetStarting falsely marked ConnectionUnavailable (error=%q)", m.ConnectionError)
	}
	if m.ConnectionError != "" {
		t.Fatalf("ErrTailnetStarting set ConnectionError = %q, want empty", m.ConnectionError)
	}
}
