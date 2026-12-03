package app

import (
	"context"
	"encoding/json"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"shioji/internal/domain"
	"shioji/internal/protocol"
	"shioji/internal/transport"
)

// SSH processes live until their dial context is canceled. A Unix socket dial
// alone does not expose premature cancellation of the authenticated transport.
func TestHistoryReadKeepsTransportAliveAfterHandshake(t *testing.T) {
	for _, routed := range []bool{false, true} {
		for _, method := range []string{"session.history", "session.outline", "session.matches"} {
			t.Run(method+map[bool]string{false: "/direct", true: "/routed"}[routed], func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				c := NewController("")
				dial := func(lifetime context.Context) (net.Conn, error) {
					client, server := net.Pipe()
					stop := context.AfterFunc(lifetime, func() { client.Close() })
					go func() {
						defer stop()
						defer server.Close()
						codec, _, err := protocol.Welcome(server, "device")
						if err != nil {
							return
						}
						var f protocol.Frame
						if codec.Read(&f) != nil {
							return
						}
						if lifetime.Err() != nil {
							return
						}
						switch f.Method {
						case "session.history":
							result(codec, f, domain.SessionDetail{Session: domain.Session{ID: "s"}, History: &domain.HistoryWindow{}, Items: []domain.Item{{ID: "old", Kind: "user", Text: "history"}}})
						case "session.outline":
							result(codec, f, domain.HistoryOutline{SessionID: "s", Prompts: []domain.HistoryPrompt{{ID: "old", Text: "history"}}})
						case "session.matches":
							result(codec, f, domain.HistoryMatches{SessionID: "s", Query: "history"})
						}
					}()
					return client, nil
				}
				c.Dial = dial
				if routed {
					c.paths = newDevicePaths(DeviceConnection{Routes: []DeviceRoute{{ID: "route", SSH: transport.SSH{Target: "host"}}}, ActiveRouteID: "route"}, func(ctx context.Context, _ transport.SSH) (net.Conn, error) { return dial(ctx) })
				}
				var body json.RawMessage
				var readErr error
				var input any = domain.HistoryQuery{SessionID: "s", Rounds: 20}
				if method == "session.matches" {
					input = domain.HistorySearchQuery{SessionID: "s", Query: "history"}
				}
				c.startHistoryRead(ctx, &protocol.Client{Epoch: "epoch", DeviceID: "device", Minor: 37}, Job{
					epoch: "epoch", Method: method, Input: input,
					Apply: func(_ *Model, b json.RawMessage, err error) { body, readErr = b, err },
				})
				select {
				case update := <-c.Updates:
					update(NewModel())
				case <-time.After(3 * time.Second):
					t.Fatal("history read did not finish")
				}
				if readErr != nil {
					t.Fatalf("transport died after handshake: %v", readErr)
				}
				var got struct {
					SessionID string         `json:"sessionId"`
					Session   domain.Session `json:"session"`
				}
				if err := json.Unmarshal(body, &got); err != nil || got.SessionID != "s" && got.Session.ID != "s" {
					t.Fatalf("missing history receipt: %s (%v)", body, err)
				}
			})
		}
	}
}

func TestHistoryReadCancellationClosesTransport(t *testing.T) {
	for _, duringHandshake := range []bool{false, true} {
		t.Run(map[bool]string{false: "request", true: "handshake"}[duringHandshake], func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			readCtx, cancelRead := context.WithCancel(ctx)
			defer cancelRead()
			started, disconnected := make(chan struct{}), make(chan struct{})
			c := NewController("")
			c.Dial = func(lifetime context.Context) (net.Conn, error) {
				client, server := net.Pipe()
				stop := context.AfterFunc(lifetime, func() { client.Close() })
				go func() {
					defer stop()
					defer server.Close()
					defer close(disconnected)
					if duringHandshake {
						close(started)
					} else {
						codec, _, err := protocol.Welcome(server, "device")
						if err != nil {
							return
						}
						var frame protocol.Frame
						if codec.Read(&frame) != nil {
							return
						}
						close(started)
					}
					// Wait for the real connection to close, not just its context.
					var b [1]byte
					for {
						if _, err := server.Read(b[:]); err != nil {
							return
						}
					}
				}()
				return client, nil
			}
			c.startHistoryRead(ctx, &protocol.Client{Epoch: "epoch", DeviceID: "device", Minor: 37}, Job{epoch: "epoch", Context: readCtx, Method: "session.outline"})
			select {
			case <-started:
			case <-time.After(3 * time.Second):
				t.Fatal("history request never started")
			}
			cancelRead()
			select {
			case <-disconnected:
			case <-time.After(time.Second):
				t.Fatal("abandoned history request left its transport open")
			}
		})
	}
}

func TestHistoryReadReusesPooledConnectionAndRecoversFromStalePeer(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var dials atomic.Int32
	var serverConns chan net.Conn = make(chan net.Conn, 4)
	c := NewController("")
	c.Dial = func(lifetime context.Context) (net.Conn, error) {
		dials.Add(1)
		client, server := net.Pipe()
		serverConns <- server
		stop := context.AfterFunc(lifetime, func() { client.Close() })
		go func() {
			defer stop()
			defer server.Close()
			codec, _, err := protocol.Welcome(server, "device")
			if err != nil {
				return
			}
			for {
				var f protocol.Frame
				if codec.Read(&f) != nil {
					return
				}
				result(codec, f, domain.SessionDetail{
					Session: domain.Session{ID: "s"},
					History: &domain.HistoryWindow{First: 1, Last: 1},
					Items:   []domain.Item{{ID: "i1", Kind: "user", Text: "hello"}},
				})
			}
		}()
		return client, nil
	}
	defer c.historyPool.closeAll()

	runRead := func() {
		t.Helper()
		var readErr error
		c.startHistoryRead(ctx, &protocol.Client{Epoch: "epoch", DeviceID: "device", Minor: 37}, Job{
			epoch: "epoch", Method: "session.history", Input: domain.HistoryQuery{SessionID: "s", Rounds: 3},
			Apply: func(_ *Model, _ json.RawMessage, err error) { readErr = err },
		})
		select {
		case update := <-c.Updates:
			update(NewModel())
		case <-time.After(3 * time.Second):
			t.Fatal("history read timed out")
		}
		if readErr != nil {
			t.Fatalf("unexpected history read error: %v", readErr)
		}
	}

	// First two reads should share a single dialed history connection.
	runRead()
	runRead()
	if got := dials.Load(); got != 1 {
		t.Fatalf("expected 1 dial across 2 sequential history reads, got %d", got)
	}

	// Close the idle peer on the server side; the next read must recover transparently.
	firstServer := <-serverConns
	_ = firstServer.Close()
	runRead()
	if got := dials.Load(); got != 2 {
		t.Fatalf("expected transparent redial after stale pooled peer closed, got %d dials", got)
	}
}

func TestHistoryReadDialTimeoutCancelsStalledDial(t *testing.T) {
	prevDialTimeout := historyDialTimeout
	prevRetryDelay := historyRetryDelay
	historyDialTimeout = 120 * time.Millisecond
	historyRetryDelay = 10 * time.Millisecond
	defer func() {
		historyDialTimeout = prevDialTimeout
		historyRetryDelay = prevRetryDelay
	}()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var canceledCount atomic.Int32
	c := NewController("")
	c.Dial = func(lifetime context.Context) (net.Conn, error) {
		<-lifetime.Done()
		canceledCount.Add(1)
		return nil, lifetime.Err()
	}

	var readErr error
	started := time.Now()
	c.startHistoryRead(ctx, &protocol.Client{Epoch: "epoch", DeviceID: "device", Minor: 37}, Job{
		epoch: "epoch", Method: "session.history", Input: domain.HistoryQuery{SessionID: "s", Rounds: 3},
		Apply: func(_ *Model, _ json.RawMessage, err error) { readErr = err },
	})

	select {
	case update := <-c.Updates:
		update(NewModel())
	case <-time.After(1500 * time.Millisecond):
		t.Fatal("stalled dial was not canceled by dial timeout")
	}
	if readErr == nil {
		t.Fatal("expected timeout error from stalled dial")
	}
	if canceledCount.Load() == 0 {
		t.Fatal("dial context was never canceled on timeout")
	}
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Fatalf("timeout took too long: %v", elapsed)
	}
}

func TestHistoryReadRetriesTransientFailureAndFallsBackToHealthyRoute(t *testing.T) {
	prevRetryDelay := historyRetryDelay
	historyRetryDelay = 10 * time.Millisecond
	defer func() { historyRetryDelay = prevRetryDelay }()

	t.Run("transient fresh dial error retries once and succeeds", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		var dials atomic.Int32
		c := NewController("")
		c.Dial = func(lifetime context.Context) (net.Conn, error) {
			if dials.Add(1) == 1 {
				return nil, net.ErrClosed
			}
			client, server := net.Pipe()
			stop := context.AfterFunc(lifetime, func() { client.Close() })
			go func() {
				defer stop()
				defer server.Close()
				codec, _, err := protocol.Welcome(server, "device")
				if err != nil {
					return
				}
				for {
					var f protocol.Frame
					if codec.Read(&f) != nil {
						return
					}
					result(codec, f, domain.SessionDetail{
						Session: domain.Session{ID: "s"},
						History: &domain.HistoryWindow{First: 1, Last: 1},
						Items:   []domain.Item{{ID: "i1", Kind: "user", Text: "ok"}},
					})
				}
			}()
			return client, nil
		}
		defer c.historyPool.closeAll()

		var readErr error
		c.startHistoryRead(ctx, &protocol.Client{Epoch: "epoch", DeviceID: "device", Minor: 37}, Job{
			epoch: "epoch", Method: "session.history", Input: domain.HistoryQuery{SessionID: "s", Rounds: 3},
			Apply: func(_ *Model, _ json.RawMessage, err error) { readErr = err },
		})
		select {
		case update := <-c.Updates:
			update(NewModel())
		case <-time.After(3 * time.Second):
			t.Fatal("history read timed out")
		}
		if readErr != nil {
			t.Fatalf("expected transient dial failure to recover on retry, got: %v", readErr)
		}
		if got := dials.Load(); got != 2 {
			t.Fatalf("expected 2 dials (1 failure + 1 retry), got %d", got)
		}
	})

	t.Run("falls back from failing active route to healthy backup route", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		var directDials, backupDials atomic.Int32
		c := NewController("")
		c.paths = newDevicePaths(DeviceConnection{
			ActiveRouteID: "direct",
			Routes: []DeviceRoute{
				{ID: "direct", SSH: transport.SSH{Target: "direct"}},
				{ID: "tailnet", SSH: transport.SSH{Target: "tailnet"}},
			},
		}, func(lifetime context.Context, s transport.SSH) (net.Conn, error) {
			if s.Target == "direct" {
				directDials.Add(1)
				return nil, net.ErrClosed
			}
			backupDials.Add(1)
			client, server := net.Pipe()
			stop := context.AfterFunc(lifetime, func() { client.Close() })
			go func() {
				defer stop()
				defer server.Close()
				codec, _, err := protocol.Welcome(server, "device")
				if err != nil {
					return
				}
				for {
					var f protocol.Frame
					if codec.Read(&f) != nil {
						return
					}
					result(codec, f, domain.SessionDetail{
						Session: domain.Session{ID: "s"},
						History: &domain.HistoryWindow{First: 1, Last: 1},
						Items:   []domain.Item{{ID: "i1", Kind: "user", Text: "via-backup"}},
					})
				}
			}()
			return client, nil
		})
		// Mark both routes healthy initially; direct then fails on dial.
		now := time.Now()
		c.paths.record("direct", 5*time.Millisecond, now, nil)
		c.paths.record("tailnet", 30*time.Millisecond, now, nil)
		defer c.historyPool.closeAll()

		var readErr error
		c.startHistoryRead(ctx, &protocol.Client{Epoch: "epoch", DeviceID: "device", Minor: 37}, Job{
			epoch: "epoch", Method: "session.history", Input: domain.HistoryQuery{SessionID: "s", Rounds: 3},
			Apply: func(_ *Model, _ json.RawMessage, err error) { readErr = err },
		})
		select {
		case update := <-c.Updates:
			update(NewModel())
		case <-time.After(3 * time.Second):
			t.Fatal("history read timed out")
		}
		if readErr != nil {
			t.Fatalf("expected fallback to healthy backup route, got: %v", readErr)
		}
		if backupDials.Load() != 1 {
			t.Fatalf("expected backup route to be dialed once, direct=%d backup=%d", directDials.Load(), backupDials.Load())
		}
	})
}
