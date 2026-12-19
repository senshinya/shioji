package worker

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"shioji/internal/domain"
	"shioji/internal/harness"
)

type modelProbeAdapter struct{ memoryHarness }

func (a modelProbeAdapter) Start(ctx context.Context, opts harness.StartOptions) (harness.Runtime, error) {
	rt, err := a.memoryHarness.Start(ctx, opts)
	if err != nil || !opts.CatalogOnly {
		return rt, err
	}
	return &modelProbeRuntime{memoryRuntime: rt.(*memoryRuntime), answers: make(chan modelAnswer, 1), started: make(chan bool, 5)}, nil
}

type modelAnswer struct {
	models []domain.Model
	err    error
}
type modelProbeRuntime struct {
	*memoryRuntime
	models  atomic.Pointer[[]domain.Model]
	started chan bool
	answers chan modelAnswer
}

func (*modelProbeRuntime) CanRefreshModels() bool { return true }
func (r *modelProbeRuntime) ProbeModels(ctx context.Context) (harness.ModelUpdate, error) {
	r.started <- true
	select {
	case a := <-r.answers:
		return harness.ModelUpdate{Models: a.models, Publish: func() { r.models.Store(&a.models) }}, a.err
	case <-ctx.Done():
		return harness.ModelUpdate{}, ctx.Err()
	}
}
func (r *modelProbeRuntime) Readiness() domain.Readiness {
	d := r.memoryRuntime.Readiness()
	if m := r.models.Load(); m != nil {
		d.Models = *m
		d.Harnesses[0].Models = *m
	}
	return d
}
func (r *modelProbeRuntime) Validate(c domain.RunConfig) error {
	if r.Readiness().ModelUnavailable(c.Model) {
		return errors.New("removed")
	}
	return nil
}
func waitForProbe(t *testing.T, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("probe did not complete")
	}
}

func TestModelRefreshSharedCatalog(t *testing.T) {
	s, _ := memoryWorker(t, modelProbeAdapter{memoryHarness{id: "demo"}})
	r := s.catalogRuntime("demo").(*modelProbeRuntime)
	now := time.Now()
	if done, _ := s.refreshModels("demo", modelOnDemand, now.Add(14*time.Minute)); done != nil {
		t.Fatal("fresh menu requested a probe")
	}
	if done, _ := s.refreshModels("demo", modelPeriodic, now.Add(59*time.Minute)); done != nil {
		t.Fatal("early timer")
	}
	done, err := s.refreshModels("demo", modelOnDemand, now.Add(16*time.Minute))
	if err != nil || done == nil {
		t.Fatal(err)
	}
	other, _ := s.refreshModels("demo", modelManual, now)
	if other != done {
		t.Fatal("duplicate manual request")
	}
	if _, release, err := s.borrowCatalog("demo"); err != nil {
		t.Fatal(err)
	} else {
		release()
	}
	r.answers <- modelAnswer{models: []domain.Model{{ID: "new"}}}
	waitForProbe(t, done)
	if len(r.started) != 1 || !s.runtimeReadiness().ModelUnavailable("demo-model") || validateAvailableConfiguration(r, domain.RunConfig{Model: "new"}) != nil {
		t.Fatal("catalog not updated together")
	}
	r.answers <- modelAnswer{err: &harness.ModelRateLimit{RetryAfter: 2 * time.Hour}}
	done, _ = s.refreshModels("demo", modelPeriodic, now.Add(61*time.Minute))
	waitForProbe(t, done)
	if d := s.runtimeReadiness(); d.State != domain.RuntimeReady || d.ModelUnavailable("new") || d.Harnesses[0].ModelRefresh == nil {
		t.Fatal("lost usable catalog")
	}
	if d, _ := s.refreshModels("demo", modelManual, time.Now()); d != nil {
		t.Fatal("bypassed retry-after")
	}
}

func TestModelRefreshEmptyAndAuth(t *testing.T) {
	s, _ := memoryWorker(t, modelProbeAdapter{memoryHarness{id: "demo"}})
	r := s.catalogRuntime("demo").(*modelProbeRuntime)
	for i := 0; i < 2; i++ {
		if i == 1 {
			s.runtimeMu.Lock()
			state := s.catalogStates["demo"]
			state.models.retry = time.Now().Add(-time.Second)
			s.catalogStates["demo"] = state
			s.runtimeMu.Unlock()
		}
		r.answers <- modelAnswer{}
		d, _ := s.refreshModels("demo", modelManual, time.Now().Add(time.Duration(i)*2*time.Minute))
		waitForProbe(t, d)
		if s.runtimeReadiness().ModelUnavailable("demo-model") != (i == 1) {
			t.Fatal("empty confirmation", i)
		}
	}
	r.answers <- modelAnswer{err: &harness.SetupError{Issue: domain.RuntimeAuthenticationExpired, Message: "expired"}}
	d, _ := s.refreshModels("demo", modelManual, time.Now())
	waitForProbe(t, d)
	if s.runtimeReadiness().State == domain.RuntimeReady {
		t.Fatal("authorization still valid")
	}
	if _, release, err := s.borrowCatalog("demo"); err == nil {
		release()
		t.Fatal("accepted expired profile")
	}
	if d, _ := s.refreshModels("demo", modelPeriodic, time.Now().Add(4*time.Hour)); d != nil {
		t.Fatal("polled expired credentials")
	}
}

func TestModelRefreshDiscardsReplacedCatalog(t *testing.T) {
	s, _ := memoryWorker(t, modelProbeAdapter{memoryHarness{id: "demo"}})
	r := s.catalogRuntime("demo").(*modelProbeRuntime)
	done, _ := s.refreshModels("demo", modelManual, time.Now())
	if _, err := s.recheckRuntime("demo"); err != nil {
		t.Fatal(err)
	}
	r.answers <- modelAnswer{models: []domain.Model{{ID: "stale"}}}
	waitForProbe(t, done)
	if r.models.Load() != nil || s.runtimeReadiness().ModelUnavailable("demo-model") {
		t.Fatal("obsolete result published")
	}
}

func TestModelRefreshReadinessHintAndBackoff(t *testing.T) {
	s, _ := memoryWorker(t, modelProbeAdapter{memoryHarness{id: "demo"}})
	r := s.catalogRuntime("demo").(*modelProbeRuntime)
	s.runtimeMu.Lock()
	state := s.catalogStates["demo"]
	state.models.last = time.Now().Add(-20 * time.Minute)
	s.catalogStates["demo"] = state
	s.runtimeMu.Unlock()
	for range 2 {
		out, err := s.handle("readiness", []byte(`{"refreshModels":"demo"}`))
		if err != nil || out.(domain.Readiness).ModelUnavailable("demo-model") {
			t.Fatal("readiness waited for probe", err)
		}
	}
	s.runtimeMu.RLock()
	done := s.catalogStates["demo"].models.flight
	s.runtimeMu.RUnlock()
	r.answers <- modelAnswer{err: errors.New("offline")}
	waitForProbe(t, done)
	if len(r.started) != 1 {
		t.Fatal("not deduplicated")
	}
	if d, _ := s.refreshModels("demo", modelOnDemand, time.Now()); d != nil {
		t.Fatal("menu bypassed failure backoff")
	}
	now := time.Now()
	var m modelRefreshState
	for _, minutes := range []int{1, 5, 15, 60, 60} {
		if m.accept(now, 0, errors.New("offline")) || m.retry.Sub(now) != time.Duration(minutes)*time.Minute {
			t.Fatal(m)
		}
	}
}

func TestModelRefreshDoesNotConfirmEmptyOnImmediateRetry(t *testing.T) {
	now := time.Now()
	var m modelRefreshState
	if m.accept(now, 0, nil) || m.accept(now.Add(time.Second), 0, nil) {
		t.Fatal("two rapid clicks removed every model")
	}
	if !m.accept(now.Add(time.Minute), 0, nil) {
		t.Fatal("empty was not confirmed")
	}
}

func TestModelRefreshFailureWhileCatalogIsBorrowed(t *testing.T) {
	s, _ := memoryWorker(t, modelProbeAdapter{memoryHarness{id: "demo"}})
	gate := s.catalogGate("demo")
	gate.RLock()
	defer gate.RUnlock()
	done := make(chan struct{})
	s.runtimeMu.Lock()
	st := s.catalogStates["demo"]
	st.models.flight = done
	s.catalogStates["demo"] = st
	s.runtimeMu.Unlock()
	ctx, cancel := context.WithCancel(s.ctx)
	cancel()
	s.finishModelRefresh(ctx, "demo", done, harness.ModelUpdate{}, &harness.ModelRateLimit{RetryAfter: time.Hour})
	f := s.runtimeReadiness().Harnesses[0].ModelRefresh
	if f == nil || f.RetryAt < time.Now().Add(59*time.Minute).Unix() {
		t.Fatal("lost retry-after while session held catalog")
	}
}
