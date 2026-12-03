package claudecode

import (
	"context"
	"errors"
	"time"

	"shioji/internal/domain"
	"shioji/internal/harness"
)

type steerInput struct {
	operation string
	receipt   chan error
}

func (t *activeTurn) ownsFrame(in frame) bool {
	if in.Type == "command_lifecycle" {
		if in.CommandUUID == "" {
			return false
		}
		_, pending := t.pendingSteer[in.CommandUUID]
		return in.CommandUUID == t.uuid || pending || t.acceptedSteer[in.CommandUUID] != ""
	}
	if in.Type == "input_refused" || in.Type == "interrupt_applied" {
		return in.UUID != "" && in.UUID == t.uuid
	}
	if t.workContinuation && in.Origin.Kind == "task-notification" {
		return in.Type != "user"
	}
	return in.matchesInput(func(id string) bool {
		_, pending := t.pendingSteer[id]
		return id != "" && (id == t.uuid || pending || t.acceptedSteer[id] != "")
	})
}

func (in frame) matchesInput(owns func(string) bool) bool {
	// Some older CLI builds omit prompt IDs. Preserve the single-turn
	// fallback for unstamped output, but never use a conflicting stamp.
	if len(in.UserMessageUUIDs) > 0 {
		for _, id := range in.UserMessageUUIDs {
			if owns(id) {
				return true
			}
		}
		return false
	}
	if in.UserMessageUUID != "" {
		return owns(in.UserMessageUUID)
	}
	return in.Origin.Kind == "" || in.Origin.Kind == "human"
}

func (r *runtime) Steer(ctx context.Context, s domain.Session, turn, id string, input harness.TurnInput) error {
	return r.SteerWithHandoff(ctx, s, turn, id, input, nil)
}

func (r *runtime) SteerWithHandoff(ctx context.Context, s domain.Session, turnID, operationID string, input harness.TurnInput, claim func() error) error {
	receipt, err := r.SteerDeferred(ctx, s, turnID, operationID, input, claim)
	if err != nil {
		return err
	}
	select {
	case err := <-receipt:
		return err
	case <-ctx.Done():
		return deliveryUnknown()
	}
}

func (r *runtime) steerTarget(s domain.Session, id string) (*activeTurn, error) {
	t := r.turn
	if r.closing || r.Stopped() || r.session.ID != s.ID || r.session.ThreadID != s.ThreadID {
		return nil, &harness.DeliveryError{Message: "Claude Code 会话已变化，追加输入未发送"}
	}
	if t == nil || t.turn.ID != id {
		return nil, &harness.DeliveryError{Message: "Claude Code 当前轮次已经结束"}
	}
	if t.stopping || t.interrupted {
		return nil, &harness.DeliveryError{Message: "当前轮次已停止，追加输入未执行"}
	}
	if t.heldResult != nil {
		return nil, &harness.DeliveryError{Message: "Claude Code 当前轮次正在收尾，追加输入未发送"}
	}
	if t.turn.Presentation != "" && t.turn.Presentation != domain.WorkContinuationPresentation {
		return nil, &harness.DeliveryError{Message: "Claude Code 当前轮次不支持追加输入"}
	}
	return t, nil
}

func (r *runtime) SteerDeferred(ctx context.Context, s domain.Session, turnID, operationID string, input harness.TurnInput, claim func() error) (<-chan error, error) {
	if operationID == "" {
		return nil, errors.New("追加输入缺少稳定操作标识")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if input.Goal != nil {
		return nil, harness.Unsupported("steer-goal")
	}
	prepared, err := r.prepareInput(ctx, s, input)
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	target, targetErr := r.steerTarget(s, turnID)
	r.mu.Unlock()
	if target == nil {
		return nil, targetErr
	}
	if claim != nil {
		if err := claim(); err != nil {
			return nil, err
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	t, targetErr := r.steerTarget(s, turnID)
	if t != target {
		if targetErr == nil {
			targetErr = &harness.DeliveryError{Message: "Claude Code 当前轮次已经结束"}
		}
		return nil, targetErr
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	id := nativeInputID(s.ThreadID, operationID)
	if t.pendingSteer == nil {
		t.pendingSteer, t.acceptedSteer = make(map[string]steerInput), make(map[string]string)
	}
	if _, pending := t.pendingSteer[id]; pending || t.acceptedSteer[id] != "" {
		return nil, errors.New("已登记此追加输入")
	}
	message := map[string]any{"type": "steer", "thread": s.ThreadID, "uuid": id, "turn": t.uuid, "content": prepared.Blocks}
	addSkillCommand(message, prepared)
	data, err := encodeFrame(message)
	if err != nil {
		return nil, &harness.DeliveryError{Message: err.Error()}
	}
	receipt := make(chan error, 1)
	t.pendingSteer[id] = steerInput{operation: operationID, receipt: receipt}
	if err := r.writeFrame(data); err != nil {
		delete(t.pendingSteer, id)
		if r.input != nil {
			_ = r.input.Close()
		}
		return nil, deliveryUnknown()
	}
	return receipt, nil
}

func (r *runtime) observeSteers(t *activeTurn, in frame) error {
	if len(t.pendingSteer) == 0 {
		return nil
	}
	switch in.Type {
	case "command_lifecycle":
		switch in.State {
		case "started":
			r.confirmSteer(t, in.CommandUUID)
		case "cancelled", "discarded", "refused":
			r.rejectSteer(t, in.CommandUUID, in.State, in.Reason)
		}
	case "user":
		if in.IsReplay {
			r.confirmSteer(t, in.UUID)
		}
	default:
		r.confirmSteer(t, in.UserMessageUUID)
		for _, id := range in.UserMessageUUIDs {
			r.confirmSteer(t, id)
		}
	}
	if t.heldResult != nil && len(t.pendingSteer) == 0 {
		result := t.heldResult
		t.heldResult = nil
		return r.processFrame(*result)
	}
	return nil
}

func (r *runtime) confirmSteer(t *activeTurn, id string) {
	pending, ok := t.pendingSteer[id]
	if !ok {
		return
	}
	delete(t.pendingSteer, id)
	t.acceptedSteer[id] = pending.operation
	if t.heldResult != nil {
		accumulateUsage(&t.segmentUsage, t.heldResult.Usage)
		t.heldResult = nil
	}
	received := t.turn
	received.Status = domain.ExecutionUnknown
	r.recordReceipt(pending.operation, received)
	pending.receipt <- nil
}

func (*runtime) rejectSteer(t *activeTurn, id, state, reason string) {
	if pending, ok := t.pendingSteer[id]; ok {
		delete(t.pendingSteer, id)
		pending.receipt <- &harness.DeliveryError{Message: steerRejectionMessage(t, state, reason)}
	}
}

func steerRejectionMessage(t *activeTurn, state, reason string) string {
	switch reason {
	case "turn_ended":
		return "Claude Code 当前轮次已经结束"
	case "turn_settling":
		return "Claude Code 当前轮次正在收尾，追加输入未发送"
	case "turn_changed":
		return "Claude Code 当前轮次已变化，追加输入未发送"
	case "thread_changed":
		return "Claude Code 会话已变化，追加输入未发送"
	case "skill_not_loaded":
		return claudeFailure("skill_not_loaded")
	case "interrupted":
		return "当前轮次已停止，追加输入未执行"
	}
	if t != nil && (t.stopping || t.interrupted) {
		return "当前轮次已停止，追加输入未执行"
	}
	if t != nil && t.heldResult != nil {
		return "Claude Code 当前轮次已经结束，追加输入未执行"
	}
	switch state {
	case "cancelled":
		return "Claude Code 已取消这条追加输入"
	case "discarded":
		return "Claude Code 丢弃了这条追加输入"
	default:
		return "Claude Code 拒绝了这条追加输入"
	}
}

func (*runtime) finishSteers(t *activeTurn) {
	for id, pending := range t.pendingSteer {
		pending.receipt <- deliveryUnknown()
		delete(t.pendingSteer, id)
	}
}

func (r *runtime) watchSteerDisposition(t *activeTurn, held *frame) {
	time.AfterFunc(5*time.Second, func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.turn == t && t.heldResult == held && len(t.pendingSteer) > 0 && !r.closing && !r.Stopped() {
			// A missing disposition leaves delivery unknown. Retire this
			// private query so unread input cannot execute after settlement.
			_ = r.input.Close()
		}
	})
}

func accumulateUsage(total **inputUsage, add *inputUsage) {
	if add == nil {
		return
	}
	if *total == nil {
		*total = &inputUsage{}
	}
	if add.Input > 0 {
		(*total).Input += add.Input
	}
	if add.Output > 0 {
		(*total).Output += add.Output
	}
	if add.CacheRead > 0 {
		(*total).CacheRead += add.CacheRead
	}
	if add.CacheWrite > 0 {
		(*total).CacheWrite += add.CacheWrite
	}
}

var _ harness.InputHandoffRuntime = (*runtime)(nil)
