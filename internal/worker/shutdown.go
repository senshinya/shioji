package worker

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"shioji/internal/managedexec"
	"shioji/internal/supervisor"
	"sync"
	"sync/atomic"
	"time"
)

func (s *Server) shutdown() error {
	s.drainMu.Lock()
	id := s.drainOperation
	s.drainMu.Unlock()
	trace := func(stage string) func(error) { return supervisor.Measure(s.config.Directory, id, stage) }
	deadline := time.Now().Add(7 * time.Second)
	work, cancel := context.WithDeadline(context.Background(), deadline.Add(-time.Second))
	defer cancel()
	closed := trace("connections")
	s.backgroundStopping.Store(true)
	s.orchCoalescer.stopAll()
	s.store.SuspendCompletionPublication()
	s.cancel()
	s.listener.Close()
	s.mu.Lock()
	for conn := range s.conns {
		conn.Close()
	}
	s.mu.Unlock()
	closed(nil)
	var result error
	var resultMu sync.Mutex
	var release sync.WaitGroup
	add := func(stage string, run func() error) {
		release.Add(1)
		go func() {
			defer release.Done()
			end := trace(stage)
			err := run()
			end(err)
			resultMu.Lock()
			result = errors.Join(result, err)
			resultMu.Unlock()
		}()
	}
	add("tools", func() error { s.closeToolAuthorizations(); return nil })
	add("sign-ins", func() error { s.closeSignIns(); return nil })
	add("titles", func() error { return s.retireAuxiliaryExecutions(work) })
	var generations atomic.Int64
	reads := s.executions.TicketReads()
	defer func() {
		supervisor.RecordCleanup(s.config.Directory, id, int(generations.Load()), s.executions.TicketReads()-reads)
	}()
	add("sessions", func() error { return s.retireRuntimesForShutdown(work, &generations) })
	add("producers", func() error { s.wg.Wait(); return nil })
	if s.health != nil {
		add("health", s.health.Close)
	}
	done := make(chan struct{})
	go func() { release.Wait(); close(done) }()
	select {
	case <-done:
		resultMu.Lock()
		failure := result
		resultMu.Unlock()
		failure = errors.Join(failure, s.store.RecordShutdownUnknown(work))
		end := trace("storage")
		closeErr := s.store.Close()
		end(closeErr)
		failure = errors.Join(failure, closeErr)
		end = trace("owner-release")
		ownerErr := s.owner.Close()
		end(ownerErr)
		return errors.Join(failure, ownerErr)
	case <-work.Done():
		trace("shutdown")(work.Err())
		record, stop := context.WithDeadline(context.Background(), deadline)
		defer stop()
		failure := s.store.RecordShutdownUnknown(record)
		// In-process callers retain the writer while producers are unsettled.
		// The CLI exits on this error; the supervisor requires an explicit drain.
		return errors.Join(work.Err(), failure)
	}
}

func (s *Server) retireAuxiliaryExecutions(ctx context.Context) error {
	directory := filepath.Join(s.config.Directory, "title-executions")
	entries, err := os.ReadDir(directory)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	manager, err := managedexec.New(directory, s.config.LauncherExecutable)
	if err != nil {
		return err
	}
	work, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var wait sync.WaitGroup
	var mu sync.Mutex
	var result error
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		wait.Add(1)
		go func(id string) {
			defer wait.Done()
			scope, e := manager.Existing(id)
			if e == nil && scope != nil {
				e = scope.Terminate(work, true)
			}
			mu.Lock()
			result = errors.Join(result, e)
			mu.Unlock()
		}(entry.Name())
	}
	wait.Wait()
	return result
}

// Capture and fence under admission; callbacks and native cleanup settle after
// releasing it, so their last messages can finish within the common deadline.
func (s *Server) retireRuntimesForShutdown(ctx context.Context, generations *atomic.Int64) error {
	s.drainMu.Lock()
	operation := s.drainOperation
	s.drainMu.Unlock()
	s.dispatchMu.Lock()
	ids := map[string]bool{}
	s.runtimeMu.RLock()
	for id := range s.runtimes {
		ids[id] = true
	}
	s.runtimeMu.RUnlock()
	entries, err := os.ReadDir(s.executions.Directory)
	if err != nil {
		s.dispatchMu.Unlock()
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() {
			ids[entry.Name()] = true
		}
	}
	generations.Store(int64(len(ids)))
	var tasks []func() error
	var result error
	for id := range ids {
		op, err := s.beginRuntimeRetirement(ctx, id, "shutdown", true)
		result = errors.Join(result, err)
		if op != nil {
			tasks = append(tasks, func() error { return waitRuntimeRetirement(ctx, op) })
		}
	}
	var catalogs []func() error
	for _, id := range s.adapterIDs() {
		if r := s.catalogRuntime(id); r != nil {
			catalogs = append(catalogs, func() error {
				err := r.Close(ctx)
				if err == nil {
					os.Remove(filepath.Join(s.catalogDirectory(id), "runtime-process.json"))
				}
				return err
			})
		}
	}
	pending, err := s.executions.Detached()
	result = errors.Join(result, err)
	for _, scope := range pending {
		s.retirementMu.Lock()
		retired := s.detachedRuntimes[scope.Generation]
		if retired == nil {
			retired = &detachedRuntime{scope: scope}
		}
		attempt := *retired
		s.retirementMu.Unlock()
		tasks = append(tasks, func() error {
			err := closeDetachedRuntime(ctx, &attempt)
			if err == nil {
				err = scope.ResolveDetached()
			}
			return err
		})
	}
	s.dispatchMu.Unlock()
	tasks = append(tasks, func() error {
		end := supervisor.Measure(s.config.Directory, operation, "catalogs")
		err := waitShutdownTasks(catalogs)
		end(err)
		return err
	})
	return errors.Join(result, waitShutdownTasks(tasks))
}
func waitShutdownTasks(tasks []func() error) error {
	var result error
	var group sync.WaitGroup
	var mu sync.Mutex
	for _, task := range tasks {
		group.Add(1)
		go func() { defer group.Done(); err := task(); mu.Lock(); result = errors.Join(result, err); mu.Unlock() }()
	}
	group.Wait()
	return result
}
