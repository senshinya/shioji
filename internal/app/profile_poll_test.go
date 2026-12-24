package app

import (
	"context"
	"encoding/json"
	"net"
	"shioji/internal/domain"
	"shioji/internal/protocol"
	"shioji/internal/transport"
	"sync/atomic"
	"testing"
	"time"
)

func TestLocalReadinessUsesLightweightPoll(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2600*time.Millisecond)
	defer cancel()
	c := NewController(t.TempDir())
	c.ExpectedDeviceID = "device"
	var checks atomic.Int32
	c.checkLocalRuntimeHost = func(context.Context, string, string) transport.RuntimeHostHealth {
		checks.Add(1)
		return transport.RuntimeHostHealth{}
	}
	queries := make(chan protocol.ReadinessQuery, 12)
	c.Dial = func(ctx context.Context) (net.Conn, error) {
		a, b := net.Pipe()
		go func() {
			defer b.Close()
			stop := context.AfterFunc(ctx, func() { b.Close() })
			defer stop()
			codec, _, err := protocol.Welcome(b, "device", domain.WorkerBuild{BuildID: "build", ReadinessHints: true})
			if err != nil {
				return
			}
			for {
				var f protocol.Frame
				if codec.Read(&f) != nil {
					return
				}
				switch f.Method {
				case "snapshot":
					result(codec, f, domain.Snapshot{DeviceID: "device", Generation: "g"})
				case "readiness":
					var q protocol.ReadinessQuery
					if json.Unmarshal(f.Body, &q) != nil {
						return
					}
					queries <- q
					result(codec, f, domain.Readiness{State: domain.RuntimeReady, Harnesses: []domain.HarnessInfo{{ID: "other", State: domain.RuntimeRefreshing}}})
				case "events.watch":
					<-ctx.Done()
					return
				case "device.health":
					result(codec, f, domain.DeviceHealth{})
				default:
					return
				}
			}
		}()
		return a, nil
	}
	done := make(chan struct{})
	go func() { c.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	for i := range 2 {
		select {
		case q := <-queries:
			if i == 1 && !q.StatusOnly {
				t.Error("poll can cause scans")
			}
		case <-ctx.Done():
			t.Fatal("no fast refresh while another profile loads", i)
		}
	}
	if got := checks.Load(); got != 1 {
		t.Fatalf("lightweight profile polling repeated host inspection %d times", got)
	}
}

func TestLocalCommandRepairResyncsReplacedWorker(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3200*time.Millisecond)
	defer cancel()
	c := NewController(t.TempDir())
	c.ExpectedDeviceID = "device"
	var replaced atomic.Bool
	c.Dial = func(ctx context.Context) (net.Conn, error) {
		a, b := net.Pipe()
		go func() {
			defer b.Close()
			stop := context.AfterFunc(ctx, func() { b.Close() })
			defer stop()
			build := "before"
			if replaced.Load() {
				build = "after"
			}
			codec, _, err := protocol.WelcomeWorker(b, "device", "same-journal", domain.WorkerBuild{BuildID: "same-build", WriterID: build, ReadinessHints: true})
			if err != nil {
				return
			}
			for {
				var f protocol.Frame
				if codec.Read(&f) != nil {
					return
				}
				switch f.Method {
				case "snapshot":
					result(codec, f, domain.Snapshot{DeviceID: "device", Generation: "same-journal"})
				case "readiness":
					if build == "before" && replaced.Swap(true) {
						return
					}
					state := domain.RuntimeReady
					if build == "before" {
						state = domain.RuntimeRefreshing
					}
					result(codec, f, domain.Readiness{State: state})
				case "events":
					result(codec, f, protocol.EventPage{Generation: "same-journal"})
				case "events.watch":
					<-ctx.Done()
					return
				case "device.health":
					result(codec, f, domain.DeviceHealth{})
				default:
					return
				}
			}
		}()
		return a, nil
	}
	done := make(chan struct{})
	go func() { c.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	m := NewModel()
	epoch := ""
	for {
		select {
		case update := <-c.Updates:
			update(m)
			if m.ConnectionEpoch != "" && epoch == "" {
				epoch = m.ConnectionEpoch
			}
			if m.Readiness.State == domain.RuntimeReady && m.Connected && m.ConnectionEpoch != "" && m.ConnectionEpoch != epoch {
				return
			}
		case <-ctx.Done():
			t.Fatal("repaired stream reused prior business epoch", m.Connected, m.Readiness.State)
		}
	}
}

func TestLocalCatalogPreviewPreservesOnlyMatchingChoices(t *testing.T) {
	p := domain.AgentProfile{ID: "one", HarnessID: "api", Executable: "first", Authorized: true}
	old := domain.Readiness{Harnesses: []domain.HarnessInfo{{ID: "one", Profile: &p, State: domain.RuntimeReady, Configured: true, Models: []domain.Model{{ID: "test"}}, Account: &domain.RuntimeAccount{Label: "private"}, Capabilities: domain.HarnessCapabilities{Steer: true}}}}
	for _, tc := range []struct {
		device, path string
		state        domain.ReadinessState
		want         bool
	}{
		{"A", "first", domain.RuntimeRefreshing, true}, {"B", "first", domain.RuntimeRefreshing, false}, {"A", "edited", domain.RuntimeRefreshing, false}, {"A", "first", domain.RuntimeUnavailable, false},
	} {
		next := p
		next.Executable = tc.path
		in := domain.Readiness{HarnessID: "one", State: tc.state, Harnesses: []domain.HarnessInfo{{ID: "one", Profile: &next, State: tc.state, Configured: true}}}
		out := localCatalogPreview("A", tc.device, old, in)
		h := out.Harnesses[0]
		if (len(h.Models) > 0) != tc.want || h.Account != nil || h.Capabilities.Steer || h.State == domain.RuntimeReady || len(in.Harnesses[0].Models) != 0 {
			t.Fatal(tc, h)
		}
	}
}

func TestProfileEventRefreshesBeforeFallback(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	c := NewController(t.TempDir())
	c.ExpectedDeviceID = "device"
	var ready atomic.Bool
	var eventAt atomic.Int64
	c.Dial = func(ctx context.Context) (net.Conn, error) {
		a, b := net.Pipe()
		go func() {
			defer b.Close()
			stop := context.AfterFunc(ctx, func() { b.Close() })
			defer stop()
			codec, _, e := protocol.WelcomeWorker(b, "device", "gen", domain.WorkerBuild{ReadinessHints: true, ReadinessEvents: true})
			if e != nil {
				return
			}
			for {
				var f protocol.Frame
				if codec.Read(&f) != nil {
					return
				}
				switch f.Method {
				case "snapshot":
					result(codec, f, domain.Snapshot{DeviceID: "device", Generation: "gen"})
				case "readiness":
					s := domain.RuntimeRefreshing
					if ready.Load() {
						s = domain.RuntimeReady
					}
					result(codec, f, domain.Readiness{State: s})
				case "events.watch":
					var q protocol.EventsQuery
					if json.Unmarshal(f.Body, &q) != nil || !q.WatchReadiness || q.AfterReadiness != 0 {
						<-ctx.Done()
						return
					}
					eventAt.Store(time.Now().UnixNano())
					ready.Store(true)
					result(codec, f, protocol.EventPage{Generation: "gen", ReadinessVersion: 1})
				case "device.health":
					result(codec, f, domain.DeviceHealth{})
				default:
					return
				}
			}
		}()
		return a, nil
	}
	done := make(chan struct{})
	go func() { c.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	m := NewModel()
	for {
		select {
		case fn := <-c.Updates:
			fn(m)
			if m.Readiness.State == domain.RuntimeReady {
				if time.Since(time.Unix(0, eventAt.Load())) > 200*time.Millisecond {
					t.Fatal("refresh waited for poll")
				}
				return
			}
		case <-ctx.Done():
			t.Fatal("profile never ready")
		}
	}
}
