package worker

import (
	"context"
	"errors"
	"shioji/internal/domain"
	"shioji/internal/harness"
	"time"
)

func (state *catalogState) failed(err error, now time.Time) {
	state.phase = domain.RuntimeUnavailable
	state.queued = false
	state.retryAt = time.Time{}
	state.limitedUntil = time.Time{}
	var setup *harness.SetupError
	state.permanent = errors.As(err, &setup) && setup.Issue != "" && setup.Issue != domain.RuntimeUnavailableIssue
	if state.permanent || errors.Is(err, context.Canceled) {
		return
	}
	delays := [...]time.Duration{2 * time.Second, 5 * time.Second, 15 * time.Second, time.Minute}
	delay := delays[min(state.attempts, len(delays)-1)]
	state.attempts++
	var limit *harness.ModelRateLimit
	if errors.As(err, &limit) {
		state.limitedUntil = now.Add(limit.RetryAfter)
		delay = max(delay, limit.RetryAfter)
	}
	state.retryAt = now.Add(delay)
}

func (s *Server) scheduleRetry() {
	select {
	case s.probeWake <- struct{}{}:
	default:
	}
}

// One owner of the pending set. Finishing a probe releases a slot immediately;
// neither readiness polling nor the ten-second session recovery loop drives retries.
func (s *Server) catalogLoop() {
	defer s.wg.Done()
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	// Keep the normal two slots for startup and recovery. Only allow one
	// additional queued startup once the foreground choice is usable.
	done := make(chan string, cap(s.probeSlots)+1)
	extra := ""
	active := map[string]bool{}
	pending := map[string]time.Time{}
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		sweep := false
		select {
		case <-s.ctx.Done():
			return
		case <-tick.C:
			sweep = true
		case <-s.catalogWake:
			sweep = true
		case <-s.probeWake:
		case <-timer.C:
		case id := <-done:
			delete(active, id)
			if id == extra {
				extra = ""
			}
		}
		if s.updating.Load() || s.backgroundStopping.Load() || s.ctx.Err() != nil {
			continue
		}
		ids := s.adapterIDs()
		now := time.Now()
		wake := now.Add(5 * time.Second)
		for _, id := range ids {
			if !s.agentEnabled(id) || s.runtimeSettingError(id) != nil {
				delete(pending, id)
				continue
			}
			if active[id] {
				continue
			}
			s.runtimeMu.RLock()
			state := s.catalogStates[id]
			s.runtimeMu.RUnlock()
			if sweep {
				_, _ = s.refreshModels(id, modelPeriodic, now)
			}
			due := !state.retryAt.IsZero() && !state.retryAt.After(now)
			if !state.retryAt.IsZero() && !due && state.retryAt.Before(wake) {
				wake = state.retryAt
			}
			if (due || sweep) && !now.Before(state.limitedUntil) {
				if _, ok := pending[id]; !ok {
					pending[id] = now
				}
			}
		}
		timer.Reset(time.Until(wake))
		if len(pending) == 0 {
			continue
		}
		queue := map[string]bool{}
		if sessions, err := s.store.ReadyQueueSessions(); err == nil {
			for _, id := range sessions {
				if session, e := s.store.SessionRecord(id); e == nil {
					queue[session.HarnessID] = true
				}
			}
		}
		for len(active) <= cap(s.probeSlots) {
			s.runtimeMu.RLock()
			preferred := s.catalogPriority
			foregroundReady := preferred != "" && s.catalogStates[preferred].phase == domain.RuntimeReady
			s.runtimeMu.RUnlock()
			next, best := "", -1
			for _, id := range ids {
				since, ok := pending[id]
				if !ok || active[id] {
					continue
				}
				rank := 0
				switch {
				case now.Sub(since) > 20*time.Second:
					rank = 4
				case id == preferred:
					rank = 3
				case queue[id]:
					rank = 2
				case id == s.config.DefaultHarnessID:
					rank = 1
				}
				if rank > best {
					next, best = id, rank
				}
			}
			if next == "" {
				break
			}
			burst := extra == "" && len(active) == cap(s.probeSlots)
			if burst {
				s.runtimeMu.RLock()
				queued := s.catalogStates[next].queued
				s.runtimeMu.RUnlock()
				if !foregroundReady || !queued {
					break
				}
				extra = next
			}
			delete(pending, next)
			active[next] = true
			s.wg.Add(1)
			go func(id string) {
				defer s.wg.Done()
				defer func() { done <- id }()
				if !burst {
					select {
					case <-s.ctx.Done():
						return
					case s.probeSlots <- struct{}{}:
					}
					defer func() { <-s.probeSlots }()
				}
				s.checkCatalog(id)
			}(next)
		}
	}
}

func (s *Server) checkCatalog(id string) {
	if s.updating.Load() || s.backgroundStopping.Load() || s.ctx.Err() != nil {
		return
	}
	gate := s.catalogGate(id)
	if gate == nil || !gate.TryRLock() {
		s.deferBusyCatalog(id)
		return
	}
	s.runtimeMu.Lock()
	state := s.catalogStates[id]
	if state.queued {
		state.queued = false
		s.catalogStates[id] = state
	}
	s.runtimeMu.Unlock()
	r := s.catalogRuntime(id)
	// A periodic image check is read-only. Keep a confirmed catalog usable
	// until a changed image actually needs exclusive replacement.
	running, versioned := r.(harness.CatalogVersion)
	live := r != nil && !r.Stopped() && state.phase == domain.RuntimeReady
	if live && !versioned || time.Now().Before(state.limitedUntil) {
		gate.RUnlock()
		return
	}
	var version string
	var versionErr error
	if live {
		version, versionErr = running.CatalogVersion()
	}
	// Only the running catalog needs the read gate. Reading the installation
	// can involve a login shell. A concurrent edit or manual check wins via
	// the gate identity and revision checks below.
	gate.RUnlock()
	installed, err := s.catalogSourceVersion(id)
	if live && versionErr == nil && (errors.Is(err, context.DeadlineExceeded) || err == nil && installed == version) {
		return
	}
	if state.phase == domain.RuntimeUnavailable && state.revision == installed && (state.permanent || time.Now().Before(state.retryAt)) {
		return
	}
	if !gate.TryLock() {
		s.deferBusyCatalog(id)
		return
	}
	defer gate.Unlock()
	if gate != s.catalogGate(id) || !s.agentEnabled(id) || s.runtimeSettingError(id) != nil {
		return
	}
	s.runtimeMu.RLock()
	fresh := s.catalogStates[id]
	s.runtimeMu.RUnlock()
	if fresh.revisionNumber != state.revisionNumber || fresh.phase != state.phase {
		return
	}
	if err != nil {
		s.refreshInstallation(id, s.adapter(id))
		s.recordVersionFailure(id, installed, err)
		return
	}
	s.dispatchMu.Lock()
	err = s.markCatalogRefreshing(id, installed)
	s.dispatchMu.Unlock()
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(s.ctx, 20*time.Second)
	defer cancel()
	if _, err = s.startCatalog(ctx, id, false, installed, false); err == nil {
		s.recoveryRefresh.Add(1)
		s.wakeRecovery()
		s.wakeQueue()
	}
}

// A long-lived reader may still be using the catalog when a retry falls due.
// Keep a short wakeup without spinning on an already-expired timestamp.
func (s *Server) deferBusyCatalog(id string) {
	s.runtimeMu.Lock()
	defer s.runtimeMu.Unlock()
	state := s.catalogStates[id]
	if !state.retryAt.IsZero() && !time.Now().Before(state.retryAt) {
		state.retryAt = time.Now().Add(250 * time.Millisecond)
		s.catalogStates[id] = state
	}
}
func (s *Server) recordVersionFailure(id, version string, err error) {
	r := s.catalogRuntime(id)
	s.runtimeMu.Lock()
	state := s.catalogStates[id]
	if r != nil && !r.Stopped() {
		state.previous = r.Readiness()
	}
	state.revision = version
	state.failed(err, time.Now())
	s.catalogStates[id] = state
	s.catalogErrors[id] = err
	s.readinessChangedLocked()
	s.runtimeMu.Unlock()
	s.scheduleRetry()
}
