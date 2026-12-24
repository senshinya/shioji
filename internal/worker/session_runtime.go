package worker

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"shioji/internal/domain"
	"shioji/internal/harness"
	"shioji/internal/perf"
	"shioji/internal/store"
	"strings"
	"time"
)

// All callers that create/replace a session runtime hold dispatchMu. The catalog
// adapter never starts/resumes an execution thread.
func (s *Server) sessionRuntime(ctx context.Context, id string) (harness.Runtime, error) {
	return s.openSessionRuntime(ctx, id, nil)
}

func (s *Server) openSessionRuntime(ctx context.Context, id string, startup *sessionStartup) (harness.Runtime, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// Callers settle archive retirements before acquiring their session gate.
	// Never recursively wait for that gate if an archive arrives during setup.
	pendingRetirements, err := s.store.PendingRuntimeRetirements()
	if err != nil {
		return nil, err
	}
	for _, pending := range pendingRetirements {
		if pending.SessionID == id {
			return nil, errors.New("会话正在归档，输入未发送")
		}
	}
	if err := s.sessionMaintenanceAdmission(id); err != nil {
		return nil, err
	}
	if err := s.updateAdmission(); err != nil {
		return nil, err
	}
	d, err := s.store.SessionExecution(id)
	if err != nil {
		return nil, err
	}
	if d.Session.Archived {
		return nil, errors.New("会话已归档，输入未发送")
	}
	workspace, err := s.store.Workspace(d.Session.WorkspaceID)
	if err != nil {
		return nil, err
	}
	if workspace.Archived {
		return nil, errors.New("工作区已归档，输入未发送")
	}
	adapter := s.adapter(d.Session.HarnessID)
	if adapter == nil {
		return nil, errors.New("session harness unavailable")
	}
	if r := s.currentRuntime(id); r != nil && r.ExecutionReady() {
		s.runtimeMu.RLock()
		currentHarness := s.runtimeHarnesses[id]
		s.runtimeMu.RUnlock()
		harnessChanged := currentHarness != "" && currentHarness != d.Session.HarnessID
		permissionRestart := false
		if !harnessChanged {
			if live, ok := r.(harness.LivePermissionRuntime); ok {
				permissionRestart = live.PermissionRequiresRestart(d.Session.Config)
			}
		}
		replace := harnessChanged || permissionRestart
		// An idle process may predate a newly discovered model even when the
		// executable did not change. Keep the same guards as an installation update.
		if !harnessChanged && startup != nil && r.Readiness().ModelUnavailable(d.Session.Config.Model) {
			replace = true
		}
		if !harnessChanged {
			if reload, ok := r.(harness.ConfigReloadRuntime); ok {
				replace = replace || reload.NeedsConfigReload(d.Session.Config)
			}
			if pending, ok := r.(harness.PendingRuntime); ok {
				replace = replace || pending.PendingOperations() != 0
			}
		}
		source, tracked := adapter.(harness.CatalogVersion)
		running, captured := r.(harness.CatalogVersion)
		if !harnessChanged && tracked && captured {
			transition := s.sessionTransitions[id]
			s.dispatchMu.Unlock()
			installed, e := source.CatalogVersion()
			version, versionErr := running.CatalogVersion()
			s.dispatchMu.Lock()
			if e != nil {
				return nil, e
			}
			if versionErr != nil {
				return nil, versionErr
			}
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if err := s.updateAdmission(); err != nil {
				return nil, err
			}
			current := s.currentRuntime(id)
			if current == nil || current.Done() != r.Done() || current.Stopped() || s.sessionTransitions[id] != transition {
				return nil, errSessionTransitionRetired
			}
			latest, err := s.store.SessionRecord(id)
			if err != nil {
				return nil, err
			}
			workspace, err := s.store.Workspace(latest.WorkspaceID)
			if err != nil {
				return nil, err
			}
			if latest.Archived || workspace.Archived || latest.ThreadID != d.Session.ThreadID {
				return nil, errSessionTransitionRetired
			}
			if startup != nil {
				op, err := s.store.Operation(startup.operationID)
				if err != nil {
					return nil, err
				}
				if op.State != domain.OperationAccepted {
					return nil, errRuntimeStartCancelled
				}
			}
			replace = replace || installed != version
		}
		if !replace {
			return r, nil
		}
		busy, e := s.store.HasActiveWork(id)
		if e != nil {
			return nil, e
		}
		if busy || d.Session.Goal.Active() {
			if harnessChanged {
				return nil, errors.New("当前会话仍在运行，暂不可切换 Agent")
			}
			if permissionRestart {
				return nil, errPermissionRuntimeBusy
			}
			return r, nil
		}
		// A new accepted turn may adopt the new installation, but live turns and
		// pending forms retain the process that owns their protocol lifecycle.
		for _, turn := range d.Turns {
			if turn.Status.Active() {
				if harnessChanged {
					return nil, errors.New("当前会话仍在运行，暂不可切换 Agent")
				}
				if permissionRestart {
					return nil, errPermissionRuntimeBusy
				}
				return r, nil
			}
		}
		for _, request := range d.Requests {
			if request.State.AwaitingResolution() {
				if harnessChanged {
					return nil, errors.New("当前会话有待处理的请求，暂不可切换 Agent")
				}
				if permissionRestart {
					return nil, errPermissionRuntimeBusy
				}
				return r, nil
			}
		}
	}

	if err := s.runtimeSettingError(d.Session.HarnessID); err != nil {
		return nil, err
	}
	// Ordinary turn initialization owns the same revocable gate as maintenance.
	// Healthy runtimes return above; only asynchronous setup needs this owner.
	owner := s.sessionTransitions[id]
	if owner == nil {
		release, err := s.beginSessionTransition(ctx, id)
		if err != nil {
			return nil, err
		}
		defer release()
		owner = s.sessionTransitions[id]
		ctx = owner.ctx
	}
	if startup != nil {
		owner.startupInput = startup.operationID
		defer func() { owner.startupInput = "" }()
	}
	queueCtx, cancelQueue := context.WithTimeout(ctx, 2*time.Minute)
	releaseSlot, err := s.acquireColdStart(queueCtx)
	cancelQueue()
	if err != nil {
		if ctx.Err() != nil && startup != nil && s.ctx.Err() == nil {
			return nil, errRuntimeStartCancelled
		}
		return nil, err
	}
	retained := false
	defer func() {
		if !retained {
			releaseSlot()
		}
	}()
	if !owner.active() || s.sessionTransitions[id] != owner || ctx.Err() != nil {
		return nil, errRuntimeStartCancelled
	}
	if err = s.updateAdmission(); err != nil {
		return nil, err
	}
	if startup != nil {
		current, e := s.store.Operation(startup.operationID)
		if e != nil {
			return nil, e
		}
		if current.State != domain.OperationAccepted {
			return nil, errRuntimeStartCancelled
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	dir := s.sessionRuntimeDirectory(id)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	previous := s.currentRuntime(id)
	previousScope, err := s.executions.Existing(id)
	if err != nil {
		return nil, err
	}
	cleanupErr := s.cleanSessionRuntime(ctx, id)
	// Cleanup releases dispatchMu. Its cancellation is never authority to
	// detach whatever now occupies this ID or begin another generation.
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !owner.active() || s.sessionTransitions[id] != owner {
		return nil, errRuntimeStartCancelled
	}
	if err := s.updateAdmission(); err != nil {
		return nil, err
	}
	current := s.currentRuntime(id)
	if (previous == nil) != (current == nil) || previous != nil && previous.Done() != current.Done() {
		return nil, errRuntimeStartCancelled
	}
	currentScope, err := s.executions.Existing(id)
	if err != nil {
		return nil, err
	}
	if (previousScope == nil) != (currentScope == nil) || previousScope != nil && previousScope.Generation != currentScope.Generation {
		return nil, errRuntimeStartCancelled
	}
	if cleanupErr != nil {
		if detach := s.detachRuntimeInstance(id, cleanupErr, false); detach != nil {
			return nil, errors.Join(cleanupErr, detach)
		}
	}
	// Close drains callbacks already admitted before retirement. An unexpected
	// loss during that drain must be reconciled before a new generation exists.
	latest, err := s.store.SessionRecord(id)
	if err != nil {
		return nil, err
	}
	if latest.Archived {
		return nil, errors.New("会话已归档，输入未发送")
	}
	workspace, err = s.store.Workspace(latest.WorkspaceID)
	if err != nil {
		return nil, err
	}
	if workspace.Archived {
		return nil, errors.New("工作区已归档，输入未发送")
	}
	if latest.ExecutionGuard != "" {
		return nil, errors.New("执行状态发生变化，正在重新核对；本次输入未发送")
	}
	if err := recordSessionProcess(dir, id, 0); err != nil {
		return nil, err
	}
	scope, err := s.executions.Begin(id)
	if err != nil {
		return nil, err
	}
	if err = scope.Bind("worker", os.Getpid()); err != nil {
		return nil, err
	}
	accepting := &runtimeEventGate{done: make(chan struct{})}
	accepting.Store(true)
	s.runtimeMu.Lock()
	s.runtimeEvents[id] = accepting
	s.runtimeCatalogs[id] = s.catalogs[d.Session.HarnessID]
	if d.Session.HarnessID == s.config.DefaultHarnessID {
		s.runtimeCatalogs[id] = s.runtime
	}
	s.runtimeMu.Unlock()
	startCtx, startCancel := context.WithCancel(ctx)
	pending := &runtimeStart{cancel: startCancel, gate: accepting, scope: scope}
	s.runtimeMu.Lock()
	if s.runtimeStarts == nil {
		s.runtimeStarts = map[string]*runtimeStart{}
	}
	s.runtimeStarts[id] = pending
	s.runtimeMu.Unlock()
	s.dispatchMu.Unlock()
	started := make(chan runtimeStartResult, 1)
	var initial *domain.RunConfig
	if startup != nil && latest.ThreadID == "" && latest.Origin == nil {
		initial = &latest.Config
	}
	var historyReader domain.HistoryReader
	if bindings, bErr := s.store.SessionHarnessBindings(id); (bErr == nil && len(bindings) > 0) || latest.PortableFork {
		historyReader = s.store.HistoryReader(id, 0)
	}
	orchCtrl := s.orchestrationController()
	go func() {
		startedAt := time.Now()
		r, err := adapter.Start(startCtx, harness.StartOptions{Scope: scope, InitialConfig: initial, SessionDirectory: dir, PluginTools: s.pluginTools(latest), HistoryReader: historyReader, Orchestration: orchCtrl, CallerSessionID: id, ImportResource: func(image harness.OutputResource) (domain.Attachment, error) {
			return s.importOutputResource(d.Session.HarnessID, id, image)
		}, OnMessage: func(ctx context.Context, input harness.IncomingMessage) error {
			if !accepting.Load() {
				return errors.New("旧运行环境已退休，消息未接纳")
			}
			return s.receiveHarnessMessage(ctx, d.Session.HarnessID, id, scope.Generation, input)
		}, OnEvent: func(e domain.Event) error {
			accepting.mu.RLock()
			defer accepting.mu.RUnlock()
			if !accepting.Load() {
				return nil
			}
			if perf.Enabled && e.SessionID == id {
				if e.Type == "item.upsert" && e.Item != nil && e.Item.Kind == "assistant" && e.Item.WorkID == "" && e.Item.Text != "" || e.Type == "item.delta" && e.Text != "" && e.WorkID == "" {
					if at := accepting.firstOutput.Swap(nil); at != nil {
						perf.Since("turn.first_output", *at, nil)
					}
				} else if e.Type == "turn" && e.Turn != nil && !e.Turn.Status.Active() {
					accepting.firstOutput.Store(nil)
				}
			}
			if err := s.onHarnessEvent(d.Session.HarnessID, id, e); err != nil {
				return err
			}
			if e.Type != "session.title" {
				accepting.activity.Add(1)
			}
			return nil
		}, OnStart: func(pid int) error {
			accepting.mu.RLock()
			defer accepting.mu.RUnlock()
			if !accepting.Load() {
				return errRuntimeStartCancelled
			}
			return recordSessionProcess(dir, id, pid)
		}, OnLost: func() error {
			accepting.mu.RLock()
			defer accepting.mu.RUnlock()
			if !accepting.Load() {
				return nil
			}
			if s.runtimeRetiring(id) {
				return s.store.InterruptCompletion(id)
			}
			if err := s.store.InterruptCompletion(id); err != nil {
				s.cancel()
				return err
			}
			if err := s.guardManagedExecution(id); err != nil {
				s.cancel()
				return err
			}
			s.wakeRecovery()
			return nil
		}})
		perf.Since("runtime.launch", startedAt, err)
		started <- runtimeStartResult{runtime: r, err: err}
	}()
	var r harness.Runtime
	creationPending := false
	select {
	case result := <-started:
		r, err = result.runtime, result.err
	case <-startCtx.Done():
		err, creationPending = startCtx.Err(), true
	}
	s.dispatchMu.Lock()
	s.runtimeMu.Lock()
	if s.runtimeStarts[id] == pending {
		delete(s.runtimeStarts, id)
	}
	s.runtimeMu.Unlock()
	admissionErr := s.updateAdmission()
	cancelled := pending.cancelled.Load() || startCtx.Err() != nil || !owner.active() || s.sessionTransitions[id] != owner || admissionErr != nil
	startCancel()
	if cancelled {
		accepting.deactivate()
		fenceErr := scope.Fence()
		go func() {
			cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			_ = scope.Terminate(cleanup, true)
			cancel()
			if creationPending {
				late := <-started
				r = late.runtime
			}
			if r != nil {
				cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				_ = r.Close(cleanup)
			}
		}()
		if pending.cancelled.Load() {
			return nil, errors.Join(errRuntimeStartCancelled, fenceErr)
		}
		if admissionErr != nil {
			return nil, errors.Join(admissionErr, fenceErr)
		}
		if err == nil {
			err = errRuntimeStartCancelled
		}
		return nil, errors.Join(err, fenceErr)
	}
	if err != nil {
		return nil, errors.Join(err, s.cleanManagedExecutionOutsideDispatch(ctx, id))
	}

	s.runtimeMu.Lock()
	s.runtimes[id] = r
	s.runtimeHarnesses[id] = d.Session.HarnessID
	s.runtimeMu.Unlock()
	s.mu.Lock()
	delete(s.bound, id)
	s.mu.Unlock()
	s.watchRuntime(r, id)
	if startup != nil {
		startup.release = releaseSlot
		retained = true
	}
	return r, nil
}
func (s *Server) sessionRuntimeDirectory(id string) string {
	return filepath.Join(s.config.Directory, "runtimes", id)
}
func (s *Server) failRuntimeLaunch(op domain.Operation, cause error) {
	defer s.wakeQueue()
	deleted, err := s.store.SessionDeleted(op.SessionID)
	if err != nil {
		s.cancel()
		return
	}
	if deleted {
		return
	}
	if scope, err := s.executions.Existing(op.SessionID); err != nil || scope != nil && scope.VerifyStopped() != nil {
		if scope != nil {
			if e := s.store.GuardExecution(op.SessionID, scope.Generation); e != nil {
				s.cancel()
				return
			}
		}
		defer s.wakeRecovery()
	}
	if strings.HasPrefix(op.ID, domain.GoalContinuationPrefix) {
		if err := s.store.BlockManagedGoal(op.SessionID, op.ID); err != nil {
			s.cancel()
			return
		}
	}
	if err := s.store.RejectUnhandedInput(op.ID, cause.Error()); err != nil {
		if !errors.Is(err, store.ErrInputHandoffRevoked) {
			s.cancel()
		}
		return
	}
	d, err := s.store.SessionRecord(op.SessionID)
	if err != nil {
		s.cancel()
		return
	}
	if d.ExecutionGuard != "" {
		d.Status = domain.ExecutionUnknown
		d.Error = cause.Error()
		if _, err = s.store.Apply(op.SessionID, domain.Event{Type: "session", Session: &d}); err != nil {
			s.cancel()
			return
		}
	}

}

// Restart only our own session roots, never the legacy shared runtime or another
// worker's processes. Unknown launch records intentionally require attention.
func (s *Server) cleanSessionRuntime(ctx context.Context, id string) error {
	if scope, err := s.executions.Existing(id); err != nil {
		return err
	} else if scope != nil {
		return s.cleanManagedExecutionOutsideDispatch(ctx, id)
	}
	dir := s.sessionRuntimeDirectory(id)
	raw, err := os.ReadFile(filepath.Join(dir, "runtime-process.json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var record processRecord
	if json.Unmarshal(raw, &record) != nil || record.Session != id || record.Starting || record.PID <= 1 {
		return errors.New("会话进程归属记录尚未确认")
	}
	if err = stopPreviousProcess(ctx, dir); err != nil {
		return err
	}
	// Retain the original identity as stopped-execution evidence until the next
	// accepted launch replaces it. A worker restart must not erase that proof.
	return writeProcessRecord(dir, record)
}
