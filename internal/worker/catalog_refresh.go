package worker

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"shioji/internal/domain"
	"shioji/internal/harness"
	"shioji/internal/supervisor"
)

// A catalog is either ready, refreshing, or unavailable. Its last confirmed
// choices remain visible while replacement starts; they cannot accept new work.
type catalogState struct {
	models                   modelRefreshState
	phase                    domain.ReadinessState
	previous                 domain.Readiness
	revision                 string
	retryAt, limitedUntil    time.Time
	revisionNumber           uint64
	attempts, startupOrdinal int
	queued, permanent        bool
}

func (s *Server) catalogSourceVersion(id string) (string, error) {
	if err := s.runtimeSettingError(id); err != nil {
		return "", err
	}
	if source, ok := s.adapter(id).(harness.CatalogVersion); ok {
		return source.CatalogVersion()
	}
	return "", nil
}
func (s *Server) catalogFailure(id string) error {
	s.runtimeMu.RLock()
	defer s.runtimeMu.RUnlock()
	if err := s.catalogErrors[id]; err != nil {
		return err
	}
	return errors.New("运行环境暂不可用")
}

var errCatalogRefreshing = errors.New("正在刷新模型和能力列表，草稿已保留")

// Caller holds dispatchMu. Native discovery runs only after this short phase
// transition. Recovery can be inside an existing maintenance read admission,
// so catalog preparation must not recursively acquire that RWMutex.
func (s *Server) markCatalogRefreshing(id, revision string) error {
	if err := s.updateAdmission(); err != nil {
		return err
	}
	previous := s.catalogRuntime(id)
	s.runtimeMu.Lock()
	defer s.runtimeMu.Unlock()
	state := s.catalogStates[id]
	if previous != nil && !previous.Stopped() {
		state.previous = previous.Readiness()
	}
	if state.revision != revision {
		state.attempts = 0
	}
	state.revisionNumber++
	state.queued = false
	state.phase = domain.RuntimeRefreshing
	state.revision = revision
	s.catalogStates[id] = state
	s.catalogErrors[id] = errCatalogRefreshing
	s.readinessChangedLocked()
	return nil
}

// Caller holds the catalog's write gate, has claimed its refreshing phase, and
// does not hold dispatchMu while waiting on native processes.
func (s *Server) startCatalog(ctx context.Context, id string, stop bool, revision string, refresh bool) (next harness.Runtime, err error) {
	previous := s.catalogRuntime(id)

	defer s.scheduleRetry()
	var firstReady int
	defer func() {
		if firstReady != 0 && s.config.ServiceOperation != "" {
			supervisor.RecordProfileReady(s.Directory(), s.config.ServiceOperation, firstReady)
		}
	}()
	defer func() {
		s.runtimeMu.Lock()
		defer s.runtimeMu.Unlock()
		state := s.catalogStates[id]
		if err != nil {
			state.failed(err, time.Now())
		} else {
			firstReady, state.startupOrdinal = state.startupOrdinal, 0
			state.phase = domain.RuntimeReady
			state.attempts = 0
			state.limitedUntil = time.Time{}
			state.permanent = false
			state.retryAt = time.Time{}
			state.previous = next.Readiness()
			last := time.Now()
			if source, ok := next.(interface{ InitialModelRead() time.Time }); ok {
				last = source.InitialModelRead()
			}
			state.models = modelRefreshState{last: last}
		}
		s.catalogStates[id] = state
		s.catalogErrors[id] = err
		s.readinessChangedLocked()
	}()
	if err = s.runtimeSettingError(id); err != nil {
		return nil, err
	}
	if err = s.updateAdmission(); err != nil {
		return nil, err
	}
	if previous != nil {
		if err = previous.Close(ctx); err != nil {
			return nil, err
		}
		os.Remove(filepath.Join(s.catalogDirectory(id), "runtime-process.json"))
	}
	a := s.adapter(id)
	if a == nil {
		return nil, errors.New("harness unavailable")
	}
	s.refreshInstallation(id, a)
	dir := s.catalogDirectory(id)
	if err = os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	provider, ok := a.(harness.InProcessCatalog)
	inProcess := ok && provider.CatalogInProcess()
	if stop && !inProcess {
		if err = stopPreviousProcess(ctx, dir); err != nil {
			return nil, err
		}
	}
	// Only dedicated catalog directories can be distinguished from legacy
	// session ownership records in the worker root.
	if err = checkProcessRecord(dir, inProcess && id != s.rootCatalogID); err != nil {
		return nil, err
	}
	if !inProcess {
		if err = recordProcess(dir, 0); err != nil {
			return nil, err
		}
	}

	next, err = a.Start(ctx, harness.StartOptions{CatalogOnly: true, CatalogDirectory: dir, RefreshCatalog: refresh, ImportResource: func(image harness.OutputResource) (domain.Attachment, error) {
		return s.importOutputResource(id, "", image)
	}, OnEvent: func(e domain.Event) error { return s.onHarnessEvent(id, "", e) }, OnStart: func(pid int) error { return recordProcess(dir, pid) }})
	if err != nil {
		if next != nil {
			// A failed probe can still own cleanup. Retain its exact controller so
			// retries and shutdown cannot lose the process handles.
			s.dispatchMu.Lock()
			s.runtimeMu.Lock()
			s.catalogs[id] = next
			if id == s.config.DefaultHarnessID {
				s.runtime = next
			}
			s.runtimeMu.Unlock()
			s.dispatchMu.Unlock()
		} else {
			os.Remove(filepath.Join(dir, "runtime-process.json"))
		}
		return next, err
	}
	s.dispatchMu.Lock()
	err = ctx.Err()
	if err == nil {
		err = s.updateAdmission()
	}
	s.runtimeMu.Lock()
	s.catalogs[id] = next
	if id == s.config.DefaultHarnessID {
		s.runtime = next
	}
	s.runtimeMu.Unlock()
	s.dispatchMu.Unlock()
	if err != nil {
		// Keep the exact controller published for shutdown/retry if cleanup fails.
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		closeErr := next.Close(cleanup)
		cancel()
		if closeErr == nil {
			os.Remove(filepath.Join(dir, "runtime-process.json"))
		}
		return next, errors.Join(err, closeErr)
	}
	s.watchRuntime(next)
	return next, nil
}

// Settings callers capture and mark under dispatch, then keep only the
// per-harness catalog gate while native startup/cleanup is in progress.
func (s *Server) startCatalogOutsideDispatch(ctx context.Context, id string, stop bool, revision string, refresh bool) (harness.Runtime, error) {
	s.dispatchMu.Unlock()
	defer s.dispatchMu.Lock()
	return s.startCatalog(ctx, id, stop, revision, refresh)
}
func (s *Server) borrowCatalog(id string) (harness.Runtime, func(), error) {
	if s.plugins != nil {
		if p, ok := s.agentProfile(id); ok {
			if e := s.plugins.ProviderError(p.PluginID); e != nil {
				return nil, nil, e
			}
		}
	}
	gate := s.catalogGate(id)
	if gate == nil || !gate.TryRLock() {
		return nil, nil, errCatalogRefreshing
	}
	r := s.catalogRuntime(id)
	s.runtimeMu.RLock()
	state := s.catalogStates[id]
	s.runtimeMu.RUnlock()
	if !s.agentEnabled(id) {
		gate.RUnlock()
		return nil, nil, errors.New("Agent 未启用")
	}
	if state.models.authFailed {
		gate.RUnlock()
		return nil, nil, errors.New(state.models.failure.Message)
	}
	if state.phase == domain.RuntimeRefreshing {
		gate.RUnlock()
		return nil, nil, errCatalogRefreshing
	}
	if r == nil || r.Stopped() || state.phase == domain.RuntimeUnavailable || s.ctx.Err() != nil {
		gate.RUnlock()
		return nil, nil, s.catalogFailure(id)
	}
	return r, gate.RUnlock, nil
}
func (s *Server) borrowInputRuntime(in domain.Submission) (harness.Runtime, func(), error) {
	id, switching, _, err := s.submissionHarness(in, true)
	if err != nil {
		return nil, nil, err
	}
	if in.SessionID != "" && !switching {
		s.runtimeMu.RLock()
		own, owner := s.runtimes[in.SessionID], s.runtimeHarnesses[in.SessionID]
		s.runtimeMu.RUnlock()
		if own != nil && !own.Stopped() && (owner == "" || owner == id) {
			return own, func() {}, nil
		}
	}
	return s.borrowCatalog(id)
}
func (s *Server) wakeCatalog() {
	select {
	case s.catalogWake <- struct{}{}:
	default:
	}
}
func validateAvailableConfiguration(runtime harness.Runtime, config domain.RunConfig) error {
	for _, model := range runtime.Readiness().Models {
		if model.ID == config.Model {
			return runtime.Validate(config)
		}
	}
	return errors.New(domain.ModelUnavailableMessage)
}
