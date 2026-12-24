package worker

import (
	"context"
	"errors"
	"time"

	"shioji/internal/domain"
	"shioji/internal/harness"
)

type modelRefreshReason int

const (
	modelPeriodic modelRefreshReason = iota
	modelOnDemand
	modelManual
)

// Protected by runtimeMu and reset whenever the catalog owner is replaced.
type modelRefreshState struct {
	last, retry, limitedUntil time.Time
	attempts                  int
	empty, authFailed         bool
	failure                   *domain.ModelRefreshFailure
	flight                    chan struct{}
}

func (m modelRefreshState) due(reason modelRefreshReason, now time.Time) bool {
	if now.Before(m.limitedUntil) {
		return false
	}
	if reason == modelManual {
		return !m.empty || !now.Before(m.retry)
	}
	if m.authFailed {
		return false
	}
	if !m.retry.IsZero() {
		return !now.Before(m.retry)
	}
	if reason == modelOnDemand {
		return now.Sub(m.last) >= 15*time.Minute
	}
	return now.Sub(m.last) >= time.Hour
}

// A nil channel on a manual request delegates to the existing full check
// for unsupported adapters and catalogs that need initial setup or repair.
func (s *Server) refreshModels(id string, reason modelRefreshReason, now time.Time) (<-chan struct{}, error) {
	if !s.agentEnabled(id) || s.ctx.Err() != nil || s.updateAdmission() != nil {
		return nil, nil
	}
	s.runtimeMu.Lock()
	defer s.runtimeMu.Unlock()
	if profile, ok := s.agentProfiles[id]; ok && (!profile.Authorized || profile.Disabled) {
		return nil, nil
	}
	state := s.catalogStates[id]
	r := s.catalogs[id]
	source, ok := r.(harness.ModelCatalog)
	if state.phase != domain.RuntimeReady || !ok || !source.CanRefreshModels() || r.Stopped() {
		return nil, nil
	}
	if state.models.flight != nil {
		return state.models.flight, nil
	}
	if !state.models.due(reason, now) {
		if reason == modelManual {
			return nil, errors.New(state.models.failure.Message + "，请稍后重试")
		}
		return nil, nil
	}
	if s.modelRefreshes >= 2 {
		if reason == modelManual {
			return nil, errors.New("正在刷新其他模型列表，请稍后重试")
		}
		if reason == modelOnDemand {
			state.models.retry = now
			s.catalogStates[id] = state
		}
		return nil, nil
	}
	done := make(chan struct{})
	state.models.flight = done
	s.catalogStates[id] = state
	s.modelRefreshes++
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer func() {
			s.runtimeMu.Lock()
			s.modelRefreshes--
			if current := s.catalogStates[id]; current.models.flight == done {
				current.models.flight = nil
				s.catalogStates[id] = current
			}
			close(done)
			s.runtimeMu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(s.ctx, 20*time.Second)
		defer cancel()
		result, err := source.ProbeModels(ctx)
		if err == nil {
			version, e := s.catalogSourceVersion(id)
			// Configuration saves can start a catalog without a prior revision.
			// Compare the actual runtime image, just as the installation loop does.
			running := state.revision
			if current, ok := r.(harness.CatalogVersion); ok && e == nil {
				running, e = current.CatalogVersion()
			}
			if e != nil || version != running {
				err = errors.New("运行环境已变化，请重新检测")
			}
		}
		s.finishModelRefresh(ctx, id, done, result, err)
	}()
	return done, nil
}

// Readers hold the gate across operations that can temporarily release
// dispatchMu. Never wait for a reader while holding dispatchMu.
func (s *Server) finishModelRefresh(ctx context.Context, id string, done chan struct{}, result harness.ModelUpdate, err error) {
	gate := s.catalogGate(id)
	if gate == nil {
		return
	}
	for {
		s.dispatchMu.Lock()
		if err != nil {
			break
		}
		if gate.TryLock() {
			defer gate.Unlock()
			break
		}
		s.dispatchMu.Unlock()
		select {
		case <-ctx.Done():
			err = errors.New("等待提交模型列表超时")
		case <-time.After(50 * time.Millisecond):
		}
	}
	defer s.dispatchMu.Unlock()
	if !s.agentEnabled(id) || s.ctx.Err() != nil || s.updateAdmission() != nil {
		return
	}
	s.runtimeMu.Lock()
	defer s.runtimeMu.Unlock()
	state := s.catalogStates[id]
	if state.models.flight != done || state.phase != domain.RuntimeReady {
		return
	}
	if p, ok := s.agentProfiles[id]; ok && !p.Authorized {
		return
	}
	if ctx.Err() != nil && err == nil {
		err = errors.New("读取模型列表超时")
	}
	now := time.Now()
	if state.models.accept(now, len(result.Models), err) {
		result.Publish()
		state.previous = s.catalogs[id].Readiness()
		s.wakeQueue()
	}
	s.catalogStates[id] = state
	s.readinessChangedLocked()
}

func (m *modelRefreshState) accept(now time.Time, count int, err error) bool {
	if err == nil && count == 0 && m.empty && now.Before(m.retry) {
		return false
	}
	if err == nil && count == 0 && !m.empty {
		m.empty = true
		m.attempts = 0
		err = errors.New("模型列表为空，等待再次确认")
	} else {
		m.empty = false
	}
	if err == nil {
		*m = modelRefreshState{last: now, flight: m.flight}
		return true
	}
	delays := [...]time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute, time.Hour}
	m.retry = now.Add(delays[min(m.attempts, len(delays)-1)])
	m.attempts++
	var limit *harness.ModelRateLimit
	if errors.As(err, &limit) {
		m.limitedUntil = now.Add(limit.RetryAfter)
		if m.retry.Before(m.limitedUntil) {
			m.retry = m.limitedUntil
		}
	}
	failure := &domain.ModelRefreshFailure{Message: err.Error(), RetryAt: m.retry.Unix()}
	if !m.last.IsZero() {
		failure.LastSuccess = m.last.Unix()
	}
	var setup *harness.SetupError
	if errors.As(err, &setup) && (setup.Issue == domain.RuntimeAuthenticationExpired || setup.Issue == domain.RuntimeSignInRequired) {
		m.authFailed = true
	}
	if m.authFailed {
		failure.RetryAt = 0
	}
	m.failure = failure
	return false
}
