package worker

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"shioji/internal/domain"
	"shioji/internal/harness"
	"shioji/internal/protocol"
	"shioji/internal/supervisor"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type startupProbe struct {
	memoryHarness
	checks, starts atomic.Int32
	fail           error
	block          chan struct{}
	order          chan string
}

func (a *startupProbe) CatalogVersion() (string, error) { a.checks.Add(1); return "fixed", nil }
func (a *startupProbe) Start(ctx context.Context, opt harness.StartOptions) (harness.Runtime, error) {
	n := a.starts.Add(1)
	if a.order != nil {
		a.order <- a.id
	}
	if a.block != nil {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-a.block:
		}
	}
	if n == 1 && a.fail != nil {
		return nil, a.fail
	}
	return a.memoryHarness.Start(ctx, opt)
}
func pausedWorker(t *testing.T, adapters ...harness.Adapter) *Server {
	dir, err := os.MkdirTemp("", "sh-paused-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	s, err := New(t.Context(), Config{Directory: dir, Harnesses: adapters, StartPaused: true, ServiceInstance: "current", ServiceOperation: "upgrade"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	if err = supervisor.SaveDrainIntent(dir, supervisor.DrainIntent{ID: "upgrade", DeviceID: s.store.DeviceID(), Instance: "old", BuildID: "old"}); err != nil {
		t.Fatal(err)
	}
	return s
}
func resumeProbe(t *testing.T, s *Server) {
	if err := s.ResumeService(supervisor.Control{Instance: "current", OperationID: "upgrade"}); err != nil {
		t.Fatal(err)
	}
}
func TestPausedCandidateDefersProbe(t *testing.T) {
	a := &startupProbe{memoryHarness: memoryHarness{id: "alpha"}}
	s := pausedWorker(t, a)
	if a.checks.Load() != 0 || a.starts.Load() != 0 {
		t.Fatal("probe ran before resume")
	}
	resumeProbe(t, s)
	until := time.Now().Add(time.Second)
	for s.runtimeReadiness().State != domain.RuntimeReady && time.Now().Before(until) {
		time.Sleep(time.Millisecond)
	}
	if a.starts.Load() != 1 {
		t.Fatal("catalog did not start once", a.starts.Load())
	}
	time.Sleep(30 * time.Millisecond)
	before := a.checks.Load()
	for range 10 {
		if _, err := s.handle("readiness", []byte(`{"statusOnly":true}`)); err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(100 * time.Millisecond)
	if a.checks.Load() != before {
		t.Fatal("status polling triggered version checks")
	}
}
func TestLateProfilePriority(t *testing.T) {
	var adapters []harness.Adapter
	order := make(chan string, 10)
	block := make(chan struct{}, 2)
	for _, id := range []string{"a", "b", "c", "d"} {
		a := &startupProbe{memoryHarness: memoryHarness{id: id}, order: order}
		if id == "a" || id == "b" {
			a.block = block
		}
		adapters = append(adapters, a)
	}
	s := pausedWorker(t, adapters...)
	resumeProbe(t, s)
	next := func() string {
		select {
		case id := <-order:
			return id
		case <-time.After(time.Second):
			t.Fatal("missing probe")
			return ""
		}
	}
	next()
	next()
	if _, err := s.handle("readiness", []byte(`{"priorityHarness":"d","statusOnly":true}`)); err != nil {
		t.Fatal(err)
	}
	block <- struct{}{}
	if id := next(); id != "d" {
		t.Fatalf("next probe = %s, want d", id)
	}
	block <- struct{}{}
}
func TestIndependentProfileRetry(t *testing.T) {
	a := &startupProbe{memoryHarness: memoryHarness{id: "alpha"}, fail: errors.New("connection reset")}
	b := &startupProbe{memoryHarness: memoryHarness{id: "beta"}, fail: &harness.SetupError{Issue: domain.RuntimeAuthenticationExpired, Message: "login"}}
	s := pausedWorker(t, a, b)
	resumeProbe(t, s)
	until := time.Now().Add(3700 * time.Millisecond)
	for a.starts.Load() < 2 && time.Now().Before(until) {
		time.Sleep(10 * time.Millisecond)
	}
	if a.starts.Load() != 2 || b.starts.Load() != 1 {
		t.Fatal("transient and auth attempts", a.starts.Load(), b.starts.Load())
	}
}

type versionBarrier struct {
	changingCatalog
	blocked          atomic.Bool
	entered, release chan struct{}
}

func (a *versionBarrier) CatalogVersion() (string, error) {
	if a.blocked.Load() {
		select {
		case a.entered <- struct{}{}:
		default:
		}
		<-a.release
	}
	return a.changingCatalog.CatalogVersion()
}

func TestInstalledVersionProbeKeepsConfirmedCatalogBorrowable(t *testing.T) {
	a := &versionBarrier{entered: make(chan struct{}, 1), release: make(chan struct{})}
	s, _ := memoryWorker(t, a)
	a.blocked.Store(true)
	defer close(a.release)
	s.wakeCatalog()
	select {
	case <-a.entered:
	case <-time.After(time.Second):
		t.Fatal("version check missing")
	}
	_, release, err := s.borrowCatalog("changing")
	if err != nil {
		t.Fatal("healthy profile blocked during background check", err)
	}
	release()
}
func TestManualProfileCheckSharesAdmission(t *testing.T) {
	block := make(chan struct{})
	order := make(chan string, 10)
	a := &startupProbe{memoryHarness: memoryHarness{id: "a"}, block: block, order: order}
	b := &startupProbe{memoryHarness: memoryHarness{id: "b"}, block: block, order: order}
	c := &startupProbe{memoryHarness: memoryHarness{id: "c"}, order: order}
	s := pausedWorker(t, a, b, c)
	resumeProbe(t, s)
	defer close(block)
	for range 2 {
		select {
		case <-order:
		case <-time.After(time.Second):
			t.Fatal("missing probe")
		}
	}
	go func() { _, _ = s.recheckRuntime("c") }()
	select {
	case id := <-order:
		t.Fatal("third concurrent probe", id)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestUnsupportedProfileDoesNotBlockCandidate(t *testing.T) {
	dir, err := os.MkdirTemp("", "sh-paused-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	id := domain.NewID()
	data, _ := json.Marshal([]domain.AgentProfile{{ID: id, HarnessID: "missing", Name: "unsupported", Mode: domain.AgentProfileAccount}})
	if err = os.WriteFile(dir+"/"+agentProfilesFile, data, 0600); err != nil {
		t.Fatal(err)
	}
	s, err := New(t.Context(), Config{Directory: dir, Harnesses: []harness.Adapter{memoryHarness{id: "healthy"}}, StartPaused: true})
	if err != nil {
		t.Fatal("profile blocked worker", err)
	}
	defer s.Close()
	bad, found := s.runtimeReadiness().ForHarness(id)
	if !found || bad.State != domain.RuntimeUnavailable || bad.Error == "" {
		t.Fatal("missing isolated error", bad)
	}
	original, _ := os.ReadFile(dir + "/" + agentProfilesFile)
	if string(data) != string(original) {
		t.Fatal("invalid entry overwritten")
	}
}
func TestHealthyProfilesAfterResume(t *testing.T) {
	var adapters []harness.Adapter
	for _, id := range []string{"a", "b", "c", "d"} {
		adapters = append(adapters, &startupProbe{memoryHarness: memoryHarness{id: id}})
	}
	s := pausedWorker(t, adapters...)
	start := time.Now()
	resumeProbe(t, s)
	until := start.Add(4 * time.Second)
	for time.Now().Before(until) {
		ready := s.runtimeReadiness()
		count := 0
		for _, h := range ready.Harnesses {
			if h.State == domain.RuntimeReady {
				count++
			}
		}
		data, _ := os.ReadFile(s.Directory() + "/supervisor/timings/upgrade.jsonl")
		if count == 4 && strings.Count(string(data), "profile-ready") == 4 {
			t.Log("four healthy", time.Since(start))
			return
		}
		time.Sleep(time.Millisecond)
	}
	data, _ := os.ReadFile(s.Directory() + "/supervisor/timings/upgrade.jsonl")
	t.Fatal("missing readiness or first-ready times", string(data))
}

func TestRecoverySharesProfileAdmission(t *testing.T) {
	block := make(chan struct{})
	order := make(chan string, 10)
	a := &startupProbe{memoryHarness: memoryHarness{id: "a"}, block: block, order: order}
	b := &startupProbe{memoryHarness: memoryHarness{id: "b"}, block: block, order: order}
	c := &startupProbe{memoryHarness: memoryHarness{id: "c"}, order: order}
	s := pausedWorker(t, a, b, c)
	resumeProbe(t, s)
	defer close(block)
	for range 2 {
		select {
		case <-order:
		case <-time.After(time.Second):
			t.Fatal("missing probe")
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if _, err := s.openCatalog(ctx, "c", false); err == nil || c.starts.Load() != 0 {
		t.Fatal("recovery bypassed scheduler", err)
	}
}

func TestProbeBackoffAndRateLimit(t *testing.T) {
	now := time.Now()
	state := catalogState{}
	for _, seconds := range []int{2, 5, 15, 60, 60} {
		state.failed(context.DeadlineExceeded, now)
		if state.retryAt.Sub(now) != time.Duration(seconds)*time.Second {
			t.Fatal(state.retryAt)
		}
		now = state.retryAt
	}
	state.failed(&harness.ModelRateLimit{RetryAfter: 3 * time.Minute}, now)
	if state.retryAt.Sub(now) != 3*time.Minute {
		t.Fatal("rate limit ignored")
	}
	state.failed(&harness.SetupError{Issue: domain.RuntimeAuthenticationExpired}, now)
	if !state.retryAt.IsZero() {
		t.Fatal("authentication failure retried")
	}
}

func TestProfileWatchWakesAndReplaysWithoutJournalEvents(t *testing.T) {
	a := &startupProbe{memoryHarness: memoryHarness{id: "a"}, block: make(chan struct{})}
	s := pausedWorker(t, a)
	resumeProbe(t, s)
	until := time.Now().Add(time.Second)
	for a.starts.Load() == 0 && time.Now().Before(until) {
		time.Sleep(time.Millisecond)
	}
	snap, e := s.store.Snapshot()
	if e != nil {
		t.Fatal(e)
	}
	query := EventsQuery{After: snap.Sequence, Generation: snap.Generation, WaitMS: 1500, WatchReadiness: true, AfterReadiness: s.readinessVersion()}
	raw, _ := json.Marshal(query)
	done := make(chan EventPage, 1)
	go func() {
		v, e := s.handle("events.watch", raw)
		if e == nil {
			done <- v.(EventPage)
		}
	}()
	time.Sleep(35 * time.Millisecond)
	close(a.block)
	select {
	case page := <-done:
		if len(page.Events) != 0 || page.ReadinessVersion <= query.AfterReadiness {
			t.Fatal("no revision", page)
		}
	case <-time.After(400 * time.Millisecond):
		t.Fatal("no readiness notification")
	}
	start := time.Now()
	if _, e := s.handle("events.watch", raw); e != nil || time.Since(start) > 300*time.Millisecond {
		t.Fatal("late subscriber missed notification", e)
	}
}

func TestSelectedReadyReleasesBackgroundSlot(t *testing.T) {
	block := make(chan struct{})
	order := make(chan string, 8)
	var adapters []harness.Adapter
	for _, id := range []string{"a", "b", "c", "d"} {
		a := &startupProbe{memoryHarness: memoryHarness{id: id}, order: order}
		if id != "d" {
			a.block = block
		}
		adapters = append(adapters, a)
	}
	s := pausedWorker(t, adapters...)
	defer close(block)
	_, _ = s.handle("readiness", []byte(`{"priorityHarness":"d","statusOnly":true}`))
	resumeProbe(t, s)
	for range 4 {
		select {
		case <-order:
		case <-time.After(500 * time.Millisecond):
			t.Fatal("idle slots after selected catalog ready")
		}
	}
}

func TestDeleteDuringProbeCannotBlockWorkerDispatch(t *testing.T) {
	s, _ := memoryWorker(t, profileTestHarness{memoryHarness{id: "codex"}})
	id := domain.NewID()
	input, _ := json.Marshal(domain.AgentProfile{ID: id, HarnessID: "codex", Name: "Work", Mode: domain.AgentProfileAccount})
	if _, err := s.handle("runtime.profile.create", input); err != nil {
		t.Fatal(err)
	}
	gate := s.catalogGate(id)
	gate.Lock()
	defer gate.Unlock()
	done := make(chan error, 1)
	go func() { _, err := s.deleteAgentProfile(protocol.ProfileDeleteInput{ID: id}); done <- err }()
	select {
	case err := <-done:
		if !errors.Is(err, errCatalogRefreshing) {
			t.Fatal("expected a busy profile", err)
		}
	case <-time.After(300 * time.Millisecond):
		t.Fatal("profile removal waits behind probe while holding dispatch")
	}
}

type blockedImageCheck struct {
	changingCatalog
	armed            atomic.Bool
	entered, release chan struct{}
}

func (a *blockedImageCheck) CatalogVersion() (string, error) {
	if a.armed.Swap(false) {
		close(a.entered)
		<-a.release
		return "old", nil
	}
	return a.changingCatalog.CatalogVersion()
}

func TestManualProfileCheckDuringBackgroundVersionRead(t *testing.T) {
	a := &blockedImageCheck{entered: make(chan struct{}), release: make(chan struct{})}
	s, _ := memoryWorker(t, a)
	a.armed.Store(true)
	s.wakeCatalog()
	select {
	case <-a.entered:
	case <-time.After(time.Second):
		close(a.release)
		t.Fatal("background check did not begin")
	}
	_, err := s.recheckRuntime("changing")
	close(a.release)
	if err != nil {
		t.Fatal("read-only installation check blocked manual refresh", err)
	}
}
