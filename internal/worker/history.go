package worker

import (
	"context"
	"database/sql"
	"errors"
	"shioji/internal/domain"
	"shioji/internal/harness"
	"shioji/internal/store"
	"strings"
	"time"
)

func (s *Server) changeHistory(in domain.HistoryChange) (domain.HistoryOperation, error) {
	if in.SessionID == "" {
		return domain.HistoryOperation{}, errors.New("缺少会话标识")
	}
	s.dispatchMu.Lock()
	defer s.dispatchMu.Unlock()
	// Completed receipts do not depend on whether a catalog is refreshing.
	if saved, e := s.store.HistoryOperation(in.OperationID); e == nil && saved.State == "complete" && saved.Input.Equal(in) {
		return saved, nil
	}
	if err := s.cleanRuntimeRetirements(in.SessionID); err != nil {
		return domain.HistoryOperation{}, err
	}
	transition, err := s.beginSessionTransition(s.ctx, in.SessionID)
	if err != nil {
		return domain.HistoryOperation{}, err
	}
	defer transition()
	owner := s.sessionTransitions[in.SessionID]
	releasePreparation := s.reservePreparation(in.SessionID)
	defer releasePreparation()
	if in.Restart {
		if err := s.admitMemoryPressure(in.SessionID); err != nil {
			return domain.HistoryOperation{}, err
		}
	}
	if err := s.sessionMaintenanceAdmission(in.SessionID); err != nil {
		return domain.HistoryOperation{}, err
	}
	runtime, release, err := s.borrowInputRuntime(domain.Submission{SessionID: in.SessionID})
	if err != nil {
		return domain.HistoryOperation{}, err
	}
	defer release()
	replacement := in.Restart && runtime.Readiness().Capabilities.PortableRestart
	portable := !in.Restart && runtime.Readiness().Capabilities.PortableFork
	usePortableFor := func(op domain.HistoryOperation) (bool, error) {
		if portable {
			return true, nil
		}
		if in.Restart || !runtime.Readiness().Capabilities.AcceptsHandoff {
			return false, nil
		}
		return s.store.PrefixHasOtherHarness(op.Source.ID, op.KeepOrder, op.Source.HarnessID)
	}
	var op domain.HistoryOperation
	owner.abandon = func() error {
		if op.ID == "" {
			return nil
		}
		return s.store.FailHistory(op.ID, errSessionTransitionRetired)
	}
	existing, err := s.store.HistoryOperation(in.OperationID)
	if err == nil {
		if !existing.Input.Equal(in) {
			return op, errors.New("操作标识已被其他输入使用")
		}
		if existing.State == "complete" {
			return existing, nil
		}
		if p, e := usePortableFor(existing); e != nil {
			return op, e
		} else if p {
			portable = true
		}
		if !(existing.State == "forked" && !replacement || existing.State == "prepared" && (portable || replacement)) {
			return existing, store.HistoryPending(existing)
		}
		op = existing
	} else {
		if !errors.Is(err, sql.ErrNoRows) {
			return op, err
		}
		e := s.historyPreflight(in)
		if e != nil {
			return op, e
		}
		if !owner.active() {
			return op, errSessionTransitionRetired
		}
		op, e = s.store.PrepareHistory(in)
		if e != nil {
			return op, e
		}
		if in.Restart {
			if _, e = s.attachmentInputsOutsideDispatch(op.Submission); e != nil {
				s.store.FailHistory(op.ID, e)
				return op, e
			}
		}
		if p, e := usePortableFor(op); e != nil {
			s.store.FailHistory(op.ID, e)
			return op, e
		} else if p {
			portable = true
		}
		if portable {
			return s.store.CommitPortableFork(op.ID)
		}
		if !replacement {
			itemIDs, e := s.store.TurnItemIDs(op.Source.ID, op.TurnID)
			if e != nil {
				s.store.FailHistory(op.ID, e)
				return op, e
			}
			ctx, cancel := context.WithTimeout(owner.ctx, 20*time.Second)
			s.dispatchMu.Unlock()
			thread, e := runtime.PrepareHistory(ctx, op.Source, harness.HistoryBoundary{TurnID: op.TurnID, ItemIDs: itemIDs, Restart: in.Restart})
			s.dispatchMu.Lock()
			cancel()
			if !owner.active() {
				return op, errSessionTransitionRetired
			}
			if thread != "" {
				if saveErr := s.store.SetHistoryThread(op.ID, thread); saveErr != nil {
					return op, saveErr
				}
				op.ThreadID, op.State = thread, "forked"
			}
			if e != nil {
				if thread == "" {
					s.store.FailHistory(op.ID, e)
				}
				return op, e
			}
		}
	}
	if err = s.historyPreflight(in); err != nil {
		return op, err
	}
	if portable {
		return s.store.CommitPortableFork(op.ID)
	}
	if in.Restart {
		if _, err = s.attachmentInputsOutsideDispatch(op.Submission); err != nil {
			return op, err
		}
	}
	if !replacement {
		itemIDs, err := s.store.TurnItemIDs(op.Source.ID, op.TurnID)
		if err != nil {
			return op, err
		}
		releaseCtx, cancelRelease := context.WithTimeout(owner.ctx, 15*time.Second)
		s.dispatchMu.Unlock()
		_, releaseErr := runtime.PrepareHistory(releaseCtx, op.Source, harness.HistoryBoundary{TurnID: op.TurnID, ItemIDs: itemIDs, Restart: in.Restart, PreparedRef: op.ThreadID})
		s.dispatchMu.Lock()
		cancelRelease()
		if !owner.active() {
			return op, errSessionTransitionRetired
		}
		if releaseErr != nil {
			return op, releaseErr
		}
		if err = s.historyPreflight(in); err != nil {
			return op, err
		}
		if !in.Restart {
			return s.store.CommitHistory(op.ID)
		}
	}
	if err = s.admitMemoryPressure(in.SessionID); err != nil {
		return op, err
	}
	ctx, cancel := context.WithTimeout(owner.ctx, 20*time.Second)
	runtime, err = s.sessionRuntime(ctx, op.Source.ID)
	cancel()
	if !owner.active() {
		return op, errSessionTransitionRetired
	}
	if err != nil {
		return op, err
	}
	// The final runtime startup releases dispatch. Revalidate the complete
	// preflight again before this operation can replace durable history.
	if err = s.historyPreflight(in); err != nil {
		return op, err
	}
	if !owner.active() || s.currentRuntime(op.Source.ID) == nil || s.currentRuntime(op.Source.ID).Done() != runtime.Done() {
		return op, errSessionTransitionRetired
	}
	if !runtime.Readiness().Capabilities.Restart {
		return op, harness.Unsupported("restart")
	}
	if err = runtime.Validate(op.Submission.Config); err != nil {
		return op, err
	}
	var prefix *domain.ForkContext
	if replacement {
		if !runtime.Readiness().Capabilities.PortableRestart {
			return op, harness.Unsupported("portable-restart")
		}
		source := op.Source
		source.Config = op.Submission.Config
		prep, stop := context.WithTimeout(owner.ctx, 20*time.Second)
		s.dispatchMu.Unlock()
		thread, e := runtime.PrepareHistory(prep, source, harness.HistoryBoundary{TurnID: op.TurnID, Restart: true})
		s.dispatchMu.Lock()
		stop()
		if !owner.active() {
			return op, errSessionTransitionRetired
		}
		if e != nil {
			return op, e
		}
		if err = s.historyPreflight(in); err != nil {
			return op, err
		}
		if _, err = s.attachmentInputsOutsideDispatch(op.Submission); err != nil {
			return op, err
		}
		if live := s.currentRuntime(op.Source.ID); !owner.active() || live == nil || live.Done() != runtime.Done() {
			return op, errSessionTransitionRetired
		}
		kept, e := s.store.RestartContext(op)
		if e != nil {
			return op, e
		}
		if len(kept.Entries) > 0 || kept.Omitted {
			prefix = &kept
		}
		op.ThreadID = thread
	}
	activationCtx, cancelActivation := context.WithTimeout(owner.ctx, 20*time.Second)
	err = runtime.ActivateHistory(activationCtx, op.Source, op.ThreadID, func() error {
		if err := s.updateAdmission(); err != nil {
			return err
		}
		var e error
		if replacement {
			op, e = s.store.CommitReplacement(op.ID, op.ThreadID)
		} else {
			op, e = s.store.CommitHistory(op.ID)
		}
		return e
	})
	cancelActivation()
	if err != nil {
		return op, err
	}
	select {
	case s.titleWake <- struct{}{}:
	default:
	}
	s.mu.Lock()
	delete(s.bound, op.Session.ID)
	s.mu.Unlock()
	accepted, err := s.store.Operation(op.ID)
	if err != nil {
		return op, err
	}
	// Commit has already accepted exactly one ordinary input. Existing dispatch
	// owns all uncertainty handling; retrying this history operation never replays.
	releaseDispatch := s.reserveDispatch(accepted)
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer releaseDispatch()
		s.dispatchWithStartup(op.Submission, accepted, runtime, nil, prefix)
	}()
	return op, nil
}

func (s *Server) historyPreflight(in domain.HistoryChange) error {
	if err := s.updateAdmission(); err != nil {
		return err
	}
	d, err := s.store.Session(in.SessionID, 0, 1)
	if err != nil {
		return err
	}
	if d.Session.Revision != in.Revision {
		return errors.New("会话已改变，请重新载入后再试")
	}
	runtime, runtimeErr := s.inputRuntime(domain.Submission{SessionID: in.SessionID})
	if runtimeErr != nil || runtime == nil || s.ctx.Err() != nil {
		return errors.New("执行服务未就绪")
	}
	caps := runtime.Readiness().Capabilities
	if in.Restart && !caps.Restart {
		return harness.Unsupported("restart")
	}
	if !in.Restart && !caps.Fork {
		return harness.Unsupported("fork")
	}
	paths := append([]string{d.Session.Context.CWD}, d.Session.Context.AdditionalDirectories...)
	if err := s.restoreOwnedWorktrees(paths); err != nil {
		return err
	}
	valid, err := s.validateFoldersOutsideDispatch(paths)
	if err != nil {
		return err
	}
	if strings.Join(paths, "\x00") != strings.Join(valid, "\x00") {
		return errors.New("执行目录身份已改变")
	}
	if _, err = s.prepareGitLocked(domain.Submission{SessionID: d.Session.ID, WorkspaceID: d.Session.WorkspaceID, Config: d.Session.Config}, d.Session.Context); err != nil {
		return err
	}
	if err := s.updateAdmission(); err != nil {
		return err
	}
	if owner := s.sessionTransitions[in.SessionID]; owner != nil && !owner.active() {
		return errSessionTransitionRetired
	}
	if in.Restart {
		target, release, e := s.borrowCatalog(d.Session.HarnessID)
		if e != nil {
			return e
		}
		defer release()
		if !target.Readiness().Capabilities.Restart {
			return harness.Unsupported("restart")
		}
		return validateAvailableConfiguration(target, in.Config)
	}
	return nil
}
