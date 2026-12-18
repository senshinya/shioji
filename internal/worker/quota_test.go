package worker

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"shioji/internal/domain"
	"shioji/internal/harness"
	"shioji/internal/managedexec"
	"shioji/internal/protocol"
)

type quotaTestAdapter struct {
	configurableMemory
	id     string
	calls  *atomic.Int32
	gate   chan struct{}
	snapFn func() (domain.QuotaSnapshot, error)
}

type quotaTestRuntime struct {
	*memoryRuntime
	calls atomic.Int32
	snap  domain.QuotaSnapshot
	err   error
}

func (r *quotaTestRuntime) ReadQuota(context.Context) (domain.QuotaSnapshot, error) {
	r.calls.Add(1)
	if r.err != nil {
		return domain.QuotaSnapshot{}, r.err
	}
	return r.snap, nil
}

func (a quotaTestAdapter) Descriptor() domain.HarnessDescriptor {
	return domain.HarnessDescriptor{ID: a.id, Name: a.id}
}

func (a quotaTestAdapter) Check(context.Context) (domain.Readiness, error) {
	return domain.Readiness{
		State: "ready",
		Harnesses: []domain.HarnessInfo{
			{ID: a.id, Name: a.id, State: "ready"},
		},
	}, nil
}

func (a quotaTestAdapter) Quota(ctx context.Context, _ *managedexec.Scope) (domain.QuotaSnapshot, error) {
	a.calls.Add(1)
	if a.gate != nil {
		select {
		case <-a.gate:
		case <-ctx.Done():
			return domain.QuotaSnapshot{}, ctx.Err()
		}
	}
	return a.snapFn()
}

func startQuotaTestWorker(t *testing.T, adapters ...harness.Adapter) (*Server, *protocol.Client) {
	t.Helper()
	dir, err := os.MkdirTemp("", "wq-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	srv, err := New(context.Background(), Config{
		Directory: dir,
		Harnesses: adapters,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close() })
	go srv.Serve()
	conn, err := net.Dial("unix", filepath.Join(dir, "worker.sock"))
	if err != nil {
		t.Fatal(err)
	}
	client, err := protocol.Connect(context.Background(), conn, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close() })
	return srv, client
}

func TestWorkerQuotaRechecksAuthUnavailableSession(t *testing.T) {
	const id = domain.QuotaKindCodex
	authErr := &harness.QuotaError{Message: "登录已失效", AuthUnavailable: true}
	netErr := &harness.QuotaError{Message: "网络暂不可用"}
	for _, tc := range []struct {
		name           string
		activeErr      error
		probeErr       error
		wantProbeCalls int32
	}{
		{name: "fresh credentials work", activeErr: authErr, wantProbeCalls: 1},
		{name: "fresh credentials also rejected", activeErr: authErr, probeErr: authErr, wantProbeCalls: 1},
		{name: "non-auth error does not spawn fresh probe", activeErr: netErr, wantProbeCalls: 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			remaining := 95.0
			s, client := startQuotaTestWorker(t, quotaTestAdapter{
				id: id, calls: &calls,
				snapFn: func() (domain.QuotaSnapshot, error) {
					if tc.probeErr != nil {
						return domain.QuotaSnapshot{}, tc.probeErr
					}
					return domain.QuotaSnapshot{
						Kind: id, Windows: []domain.QuotaWindow{{ID: "primary", RemainingPercent: &remaining}},
					}, nil
				},
			})
			active := &quotaTestRuntime{
				memoryRuntime: &memoryRuntime{adapter: memoryHarness{id: id}, done: make(chan struct{})},
				err:           tc.activeErr,
			}
			s.runtimeMu.Lock()
			s.runtimes["active"] = active
			s.runtimeMu.Unlock()

			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			var result protocol.QuotaResult
			if err := client.Call(ctx, "runtime.quota", protocol.QuotaQuery{HarnessID: id, Force: true}, &result); err != nil {
				t.Fatal(err)
			}
			if calls.Load() != tc.wantProbeCalls || active.Stopped() {
				t.Fatalf("fresh probe calls = %d (want %d), session stopped = %v", calls.Load(), tc.wantProbeCalls, active.Stopped())
			}
			if tc.wantProbeCalls == 0 {
				if result.AuthUnavailable || result.Error != tc.activeErr.Error() || result.Snapshot != nil {
					t.Fatalf("expected non-auth failure, got %+v", result)
				}
				return
			}
			if tc.probeErr != nil {
				if !result.AuthUnavailable || result.Error != tc.probeErr.Error() || result.Snapshot != nil {
					t.Fatalf("expected confirmed authentication failure, got %+v", result)
				}
				return
			}
			snap := result.Snapshot
			if result.Error != "" || snap == nil || snap.HarnessID != id || len(snap.Windows) != 1 ||
				snap.Windows[0].RemainingPercent == nil || *snap.Windows[0].RemainingPercent != 95 {
				t.Fatalf("expected fresh quota, got %+v", result)
			}
		})
	}
}

func TestWorkerQuotaPrefersCurrentCatalogAndHealthyActiveSession(t *testing.T) {
	const id = domain.QuotaKindCodex
	authErr := &harness.QuotaError{Message: "登录已失效", AuthUnavailable: true}
	rem90 := 90.0
	healthySnap := domain.QuotaSnapshot{
		Kind:    id,
		Windows: []domain.QuotaWindow{{ID: "primary", RemainingPercent: &rem90}},
	}

	t.Run("skips superseded catalog session", func(t *testing.T) {
		var probeCalls atomic.Int32
		s, client := startQuotaTestWorker(t, quotaTestAdapter{
			id: id, calls: &probeCalls,
			snapFn: func() (domain.QuotaSnapshot, error) { return healthySnap, nil },
		})
		oldCatalog := &memoryRuntime{adapter: memoryHarness{id: id}, done: make(chan struct{})}
		stale := &quotaTestRuntime{
			memoryRuntime: &memoryRuntime{adapter: memoryHarness{id: id}, done: make(chan struct{})},
			err:           authErr,
		}
		current := &quotaTestRuntime{
			memoryRuntime: &memoryRuntime{adapter: memoryHarness{id: id}, done: make(chan struct{})},
			snap:          healthySnap,
		}
		s.runtimeMu.Lock()
		s.runtimes["old"] = stale
		s.runtimeCatalogs["old"] = oldCatalog
		s.runtimes["current"] = current
		s.runtimeCatalogs["current"] = s.runtime
		s.runtimeMu.Unlock()

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		var result protocol.QuotaResult
		if err := client.Call(ctx, "runtime.quota", protocol.QuotaQuery{HarnessID: id, Force: true}, &result); err != nil {
			t.Fatal(err)
		}
		if stale.calls.Load() != 0 {
			t.Fatalf("superseded session should not be queried, got %d calls", stale.calls.Load())
		}
		if current.calls.Load() != 1 || probeCalls.Load() != 0 {
			t.Fatalf("current calls = %d, probe calls = %d", current.calls.Load(), probeCalls.Load())
		}
		if result.Error != "" || result.Snapshot == nil || *result.Snapshot.Windows[0].RemainingPercent != 90 {
			t.Fatalf("unexpected quota result: %+v", result)
		}
	})

	t.Run("falls back to sibling healthy active session without spawning probe", func(t *testing.T) {
		var probeCalls atomic.Int32
		s, client := startQuotaTestWorker(t, quotaTestAdapter{
			id: id, calls: &probeCalls,
			snapFn: func() (domain.QuotaSnapshot, error) { return healthySnap, nil },
		})
		stale := &quotaTestRuntime{
			memoryRuntime: &memoryRuntime{adapter: memoryHarness{id: id}, done: make(chan struct{})},
			err:           authErr,
		}
		healthy := &quotaTestRuntime{
			memoryRuntime: &memoryRuntime{adapter: memoryHarness{id: id}, done: make(chan struct{})},
			snap:          healthySnap,
		}
		s.runtimeMu.Lock()
		s.runtimes["stale"] = stale
		s.runtimeCatalogs["stale"] = s.runtime
		s.runtimes["healthy"] = healthy
		s.runtimeCatalogs["healthy"] = s.runtime
		s.runtimeMu.Unlock()

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		var result protocol.QuotaResult
		if err := client.Call(ctx, "runtime.quota", protocol.QuotaQuery{HarnessID: id, Force: true}, &result); err != nil {
			t.Fatal(err)
		}
		if probeCalls.Load() != 0 {
			t.Fatalf("expected sibling active session to satisfy quota without fresh probe, got %d probes", probeCalls.Load())
		}
		if result.Error != "" || result.Snapshot == nil || *result.Snapshot.Windows[0].RemainingPercent != 90 {
			t.Fatalf("unexpected quota result: %+v", result)
		}
	})
}

func TestWorkerQuotaCacheForceSingleFlightAndPushWake(t *testing.T) {
	var calls atomic.Int32
	rem80 := 80.0
	gate := make(chan struct{})
	adapter := quotaTestAdapter{
		id:    domain.QuotaKindCodex,
		calls: &calls,
		gate:  gate,
		snapFn: func() (domain.QuotaSnapshot, error) {
			return domain.QuotaSnapshot{
				HarnessID: domain.QuotaKindCodex,
				Kind:      domain.QuotaKindCodex,
				Source:    domain.QuotaSourcePoll,
				FetchedAt: time.Now().UTC(),
				Windows:   []domain.QuotaWindow{{ID: "primary", RemainingPercent: &rem80}},
			}, nil
		},
	}

	srv, client := startQuotaTestWorker(t, adapter)

	// 1. Single-flight deduplication: 3 concurrent calls hit provider only once.
	var wg sync.WaitGroup
	results := make([]protocol.QuotaResult, 3)
	for i := range 3 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := client.Call(ctx, "runtime.quota", protocol.QuotaQuery{HarnessID: domain.QuotaKindCodex}, &results[idx]); err != nil {
				t.Errorf("call %d failed: %v", idx, err)
			}
		}(i)
	}
	deadline := time.Now().Add(2 * time.Second)
	for calls.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	close(gate)
	wg.Wait()
	if got := calls.Load(); got != 1 {
		t.Fatalf("single-flight failed: provider called %d times, want 1", got)
	}
	for i, res := range results {
		if res.Snapshot == nil || *res.Snapshot.Windows[0].RemainingPercent != 80 {
			t.Fatalf("result %d unexpected: %+v", i, res)
		}
	}

	// 2. Subsequent call within 15s TTL hits cache (no extra provider call).
	var cached protocol.QuotaResult
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := client.Call(ctx, "runtime.quota", protocol.QuotaQuery{HarnessID: domain.QuotaKindCodex}, &cached); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 1 {
		t.Fatalf("cache miss within TTL: calls=%d", calls.Load())
	}

	// 3. Force=true bypasses 15s cache TTL.
	var forced protocol.QuotaResult
	if err := client.Call(ctx, "runtime.quota", protocol.QuotaQuery{HarnessID: domain.QuotaKindCodex, Force: true}, &forced); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 2 {
		t.Fatalf("Force=true did not bypass cache: calls=%d", calls.Load())
	}

	snap0, err := srv.store.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	// 4. Real-time push wakes parked events.watch and delivers QuotaUpdates without SQLite bloat.
	watchDone := make(chan protocol.EventPage, 1)
	watchErr := make(chan error, 1)
	go func() {
		var page protocol.EventPage
		wctx, wcancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer wcancel()
		err := client.Call(wctx, "events.watch", protocol.EventsQuery{
			After:      snap0.Sequence,
			AfterQuota: forced.Snapshot.Version,
			Generation: snap0.Generation,
			WaitMS:     4000,
		}, &page)
		if err != nil {
			watchErr <- err
			return
		}
		watchDone <- page
	}()
	time.Sleep(50 * time.Millisecond)
	rem42 := 42.0
	_ = srv.onHarnessEvent(domain.QuotaKindCodex, "session-1", domain.Event{
		Type: "quota.updated",
		Quota: &domain.QuotaSnapshot{
			HarnessID: domain.QuotaKindCodex,
			Kind:      domain.QuotaKindCodex,
			Windows:   []domain.QuotaWindow{{ID: "primary", RemainingPercent: &rem42}},
		},
	})
	select {
	case err := <-watchErr:
		t.Fatalf("events.watch failed: %v", err)
	case page := <-watchDone:
		if page.QuotaVersion <= forced.Snapshot.Version || len(page.QuotaUpdates) != 1 {
			t.Fatalf("push wake missing quota updates: %+v", page)
		}
		if *page.QuotaUpdates[0].Windows[0].RemainingPercent != 42 || page.QuotaUpdates[0].Source != domain.QuotaSourcePush {
			t.Fatalf("unexpected pushed snapshot: %+v", page.QuotaUpdates[0])
		}
		if len(page.Events) != 0 {
			t.Fatalf("quota push should not bloat SQLite event journal: %+v", page.Events)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("events.watch did not wake on quota push")
	}
}

func TestWorkerQuotaSeparatesAntigravityAccounts(t *testing.T) {
	var calls atomic.Int32
	adapter := func(id string) quotaTestAdapter {
		return quotaTestAdapter{id: id, calls: &calls, snapFn: func() (domain.QuotaSnapshot, error) {
			return domain.QuotaSnapshot{HarnessID: id, Kind: domain.QuotaKindAntigravity, Groups: []domain.QuotaWindowGroup{{Name: id}}}, nil
		}}
	}
	srv, client := startQuotaTestWorker(t, adapter("antigravity"), adapter("work"), adapter("personal"))
	srv.runtimeMu.Lock()
	srv.agentProfiles = map[string]domain.AgentProfile{}
	for _, id := range []string{"work", "personal"} {
		srv.agentProfiles[id] = domain.AgentProfile{ID: id, HarnessID: domain.QuotaKindAntigravity, Mode: domain.AgentProfileAccount}
	}
	srv.runtimeMu.Unlock()
	for _, id := range []string{"work", "personal", "antigravity", "personal", "work"} {
		var result protocol.QuotaResult
		if err := client.Call(t.Context(), "runtime.quota", protocol.QuotaQuery{HarnessID: id}, &result); err != nil {
			t.Fatal(err)
		}
		if s := result.Snapshot; s == nil || s.HarnessID != id || len(s.Groups) != 1 || s.Groups[0].Name != id {
			t.Fatalf("%s: %+v", id, result)
		}
	}
	if calls.Load() != 3 {
		t.Fatalf("unexpected profile cache misses: %d", calls.Load())
	}
}
