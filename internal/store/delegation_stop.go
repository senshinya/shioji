package store

import (
	"database/sql"
	"errors"
	"slices"
	"time"

	"shioji/internal/domain"
)

// Withdraw deliveries as a group. Cancellation remains durable even if the
// adapter cannot yet confirm interruption or the worker exits before the ACK.
func (s *Store) RequestDelegationStop(in domain.OrchestrationStopInput) ([]domain.DelegatedChild, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	children, err := rowsOf[domain.DelegatedChild](tx, `SELECT body FROM delegated_children WHERE parent_session_id=? AND (?='' OR child_session_id=?) AND (?='' OR child_device_id=?) AND COALESCE(json_extract(body,'$.detached'),0)=0`, in.ParentSessionID, in.ChildSessionID, in.ChildSessionID, in.DeviceID, in.DeviceID)
	if err != nil {
		return nil, err
	}
	if in.ChildSessionID != "" && len(children) != 1 {
		return nil, errors.New("无法确认停止目标的设备与父会话")
	}
	if in.TaskID != "" && (in.ChildSessionID == "" || len(children) != 1 || children[0].TaskID != in.TaskID) {
		return nil, errors.New("任务已替换，无法停止原任务")
	}
	for i, c := range children {
		if in.ChildSessionID == "" && !c.Active() {
			continue
		}
		if err = disposeDelegationTask(tx, c.ParentSessionID, c.SessionID, c.TaskID); err != nil {
			return nil, err
		}
		if c.Remote || !c.Active() {
			continue
		}
		q, e := readQueue(tx, c.SessionID)
		if e != nil {
			return nil, e
		}
		n := len(q.Items)
		// An idle intermediate turn can still have a queued child wake. Freeze
		// it in the same transaction, before dispatch can claim it.
		if err = stopDelegationDelivery(tx, &q); err != nil {
			return nil, err
		}
		q.Items = slices.DeleteFunc(q.Items, func(item domain.QueueItem) bool {
			return item.Input.Origin == domain.InputFollowup && !item.State.Reserved()
		})
		if len(q.Items) != n || !q.Paused || q.Reason != "stopped" {
			q.Paused, q.Reason = true, "stopped"
			q.Revision++
			if err = putQueue(tx, q); err != nil {
				return nil, err
			}
		}
		c.CancelRequested = true
		c.Phase = "已请求停止，等待确认"
		c.Revision++
		c.UpdatedAt = time.Now().UTC()
		if err = publishDelegatedChild(tx, c); err != nil {
			return nil, err
		}
		children[i] = c
		if err = s.confirmDelegationStop(tx, c.SessionID); err != nil {
			return nil, err
		}
	}
	if err = s.refreshDelegationParent(tx, in.ParentSessionID); err != nil {
		return nil, err
	}
	return children, s.commit(tx)
}

// A stop request is not proof the checkout is free. Terminal session events,
// operation receipts and background work can arrive in any order.
func (s *Store) confirmDelegationStop(tx *sql.Tx, sid string) error {
	c, err := load[domain.DelegatedChild](tx.QueryRow(`SELECT body FROM delegated_children WHERE child_session_id=? AND json_extract(body,'$.cancelRequested')=1 AND coalesce(json_extract(body,'$.detached'),0)=0`, sid))
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	session, err := load[domain.Session](tx.QueryRow("SELECT body FROM sessions WHERE id=?", sid))
	if err != nil {
		return err
	}
	if session.Status.BlocksCheckout() || session.ExecutionGuard != "" || session.Goal.Active() || session.Completion != nil && session.Completion.Pending {
		return nil
	}
	var busy bool
	err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM operations WHERE session_id=? AND state IN ('accepted','dispatched','indeterminate'))
 OR EXISTS(SELECT 1 FROM requests WHERE session_id=? AND json_extract(body,'$.state') IN ('pending','submitting'))
 OR EXISTS(SELECT 1 FROM turns WHERE session_id=? AND json_extract(body,'$.status') IN ('starting','running'))`, sid, sid, sid).Scan(&busy)
	if err != nil || busy {
		return err
	}
	if active, e := hasActiveWork(tx, sid); e != nil || active {
		return e
	}
	if pending, e := pendingDelegatedChildren(tx, sid); e != nil || pending > 0 {
		return e
	}
	switch session.Status {
	case domain.ExecutionInterrupted, domain.ExecutionIdle:
		c.State, c.Phase = domain.DelegatedStateStopped, "已停止"
	case domain.ExecutionCompleted:
		c.State, c.Phase = domain.DelegatedStateCompleted, "停止时轮次已完成"
	case domain.ExecutionFailed:
		c.State, c.Phase = domain.DelegatedStateFailed, "停止时轮次已失败"
	default:
		return nil
	}
	now := time.Now().UTC()
	c.CancelRequested = false
	c.CompletedAt, c.LastConfirmedAt, c.UpdatedAt = &now, &now, now
	c.Revision++
	if err = publishDelegatedChild(tx, c); err != nil {
		return err
	}
	return s.refreshDelegationParent(tx, c.ParentSessionID)
}
