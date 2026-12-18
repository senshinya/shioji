package worker

import (
	"context"
	"errors"
	"time"

	"shioji/internal/domain"
	"shioji/internal/harness"
)

type nativeRuntimeResult struct {
	received bool
	err      error
}

// Caller holds dispatchMu. The captured runtime owns this native wait, not the
// device admission lock. A retired gate releases the caller even if the native
// implementation has not returned; its buffered result cannot publish state.
func (s *Server) runtimeCallOutsideDispatch(ctx context.Context, id string, r harness.Runtime, call func() (bool, error)) (bool, error) {
	s.runtimeMu.RLock()
	gate := s.runtimeEvents[id]
	s.runtimeMu.RUnlock()
	var retired <-chan struct{}
	if gate != nil {
		retired = gate.doneChan()
	}
	result := make(chan nativeRuntimeResult, 1)
	s.dispatchMu.Unlock()
	go func() {
		if err := ctx.Err(); err != nil {
			result <- nativeRuntimeResult{err: err}
			return
		}
		if r.Stopped() || gate != nil && !gate.Load() {
			result <- nativeRuntimeResult{err: errRuntimeRetired}
			return
		}
		received, err := call()
		result <- nativeRuntimeResult{received, err}
	}()
	var out nativeRuntimeResult
	select {
	case out = <-result:
	case <-ctx.Done():
		out.err = &harness.DeliveryError{Uncertain: true, Message: "原生操作尚未确认，不会自动重发：" + ctx.Err().Error()}
	case <-r.Done():
		out.err = &harness.DeliveryError{Uncertain: true, Message: "原运行环境已结束，操作结果尚未确认"}
	case <-retired:
		out.err = &harness.DeliveryError{Uncertain: true, Message: "原运行环境已退休，操作结果尚未确认"}
	}
	s.dispatchMu.Lock()
	return out.received, out.err
}
func (s *Server) capturedRuntimeCurrent(id string, r harness.Runtime, source string) bool {
	current := s.currentRuntime(id)
	if current == nil || current.Done() != r.Done() || current.Stopped() {
		return false
	}
	session, err := s.store.SessionRecord(id)
	return err == nil && session.ThreadID == source && r.Observes(session)
}
func (s *Server) respondRequest(in AnswerInput) error {
	return s.deliverAnswer(in, "")
}

func (s *Server) autoApproveRequest(id, grant string, request domain.PendingRequest) {
	in := AnswerInput{SessionID: id, Answer: domain.Answer{RequestID: request.ID, Revision: request.Revision}}
	if err := s.deliverAnswer(in, grant); err != nil && request.AutoApproving {
		// Restore the prompt on failure. The runtime still fences uncertain
		// delivery and duplicate responses by its native token and revision.
		_ = s.store.RestoreAutoApprovalPrompt(id, request.ID, request.Revision, harness.IsUncertain(err))
	}
}

func (s *Server) deliverAnswer(in AnswerInput, grant string) error {
	s.dispatchMu.Lock()
	defer s.dispatchMu.Unlock()
	if err := s.updateAdmission(); err != nil {
		return err
	}
	r := s.currentRuntime(in.SessionID)
	if r == nil || r.Readiness().State != "ready" {
		return workNotSent(harness.Unsupported("request-response"))
	}
	session, request, err := s.store.ValidateAnswer(in.SessionID, in.Answer, grant != "")
	if err != nil {
		return err
	}
	always := request.AlwaysAllowDecision()
	enable := always != "" && in.Answer.Decision == always
	if grant != "" || enable {
		if always == "" || session.Archived || (grant != "" && session.AutoApprovalID != grant) {
			return errors.New("本会话的自动审批权限已变化")
		}
		once := request.AllowOnceAnswer()
		once.Feedback = in.Answer.Feedback
		if enable && request.Kind == "permissions" {
			if len(in.Answer.Answers["permissions"]) == 0 {
				return errors.New("请选择本次允许的权限")
			}
			once.Answers = in.Answer.Answers
		}
		in.Answer = once
	}
	if !r.Observes(session) {
		return workNotSent(errRuntimeRetired)
	}
	// A second client must not race a normal reply against a stop while
	// runtimeCallOutsideDispatch has released dispatchMu.
	key := [2]string{in.SessionID, request.ID}
	if s.answering[key] {
		return errors.New("请求正在提交")
	}
	if s.answering == nil {
		s.answering = make(map[[2]string]bool)
	}
	s.answering[key] = true
	defer delete(s.answering, key)

	stopChild := false
	deliver := func(context.Context) error { return r.Respond(in.Answer) }
	if request.DenyAndStop != "" && in.Answer.Decision == request.DenyAndStop {
		if grant != "" || request.Kind != "approval" && request.Kind != "permissions" {
			return harness.Unsupported("deny-and-stop")
		}
		if request.WorkID == "" {
			if request.TurnID == "" {
				return errors.New("请求没有可停止的回复")
			}
			return s.stopActiveTurnLocked(session.ID, request.TurnID, "", r, &request)
		}
		// A child approval carries its parent's TurnID. Interrupting that
		// turn would stop unrelated work, so only address the child itself.
		if !request.HasNativeStop() {
			controller, ok := r.(harness.WorkController)
			if !ok {
				return harness.Unsupported("independent-work-stop")
			}
			work, err := s.store.Work(session.ID, request.WorkID)
			if err != nil {
				return err
			}
			if !work.Work.Active() || !work.Work.CanStop {
				return errors.New("请求所属的子任务已结束或不可停止")
			}
			deliver = func(ctx context.Context) error { return controller.StopWork(ctx, session, request.WorkID) }
		}
		if err := s.markRequestStopping(session.ID, request); err != nil {
			return err
		}
		stopChild = true
	}
	ctx, cancel := context.WithTimeout(s.ctx, 10*time.Second)
	defer cancel()
	_, err = s.runtimeCallOutsideDispatch(ctx, in.SessionID, r, func() (bool, error) { return false, deliver(ctx) })
	if !s.capturedRuntimeCurrent(in.SessionID, r, session.ThreadID) {
		return &harness.DeliveryError{Uncertain: true, Message: "请求的原运行环境已退休，回答结果尚未确认"}
	}
	if stopChild && err != nil && !harness.IsUncertain(err) {
		// validateRequest rejects a late restore after resolution or revision change.
		_, restoreErr := s.store.Apply(session.ID, domain.Event{Type: "request.open", Request: &request})
		return errors.Join(err, restoreErr)
	}
	if err != nil || !enable || session.AutoApprovalID != "" {
		return err
	}
	// Grant only after the native one-time reply was accepted. A parallel
	// prompt can arrive while the dispatch lock is released.
	grant, pending, err := s.store.EnableAutoApproval(session, request.ID)
	if err != nil {
		return errors.New("本次审批已提交，未开启自动审批：" + err.Error())
	}
	for _, p := range pending {
		if p.AlwaysAllowDecision() != "" {
			go s.autoApproveRequest(session.ID, grant, p)
		}
	}
	return nil
}
