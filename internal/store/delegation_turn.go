package store

import (
	"database/sql"
	"errors"
	"strings"
	"time"

	"shioji/internal/domain"
)

// A turn may finish before Submit returns its receipt. Whichever write comes
// second joins the two facts and settles the watch in the same transaction.
// A queue's enqueue receipt is never evidence of an actual turn.
func (s *Store) observeDelegation(tx *sql.Tx, sid, operationID, turnID string, result *domain.DelegatedChild) error {
	if turnID == "" {
		return nil
	}
	w, err := load[domain.DelegationWatch](tx.QueryRow(`SELECT body FROM delegation_watches
		WHERE child_device_id=? AND child_session_id=? AND state IN ('watching','interim')
		ORDER BY rowid DESC LIMIT 1`, s.deviceID, sid))
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if operationID != "" {
		if w.Background && strings.HasPrefix(operationID, domain.OrchestrationWakeupOperationPrefix) && turnID != w.TurnID {
			// The receipt can follow a fast terminal event. Bind the continuation
			// before re-evaluating the old, already completed turn.
			w.OperationID, w.TurnID, w.Background = operationID, turnID, false
		}
		if operationID != w.OperationID || w.TurnID != "" && w.TurnID != turnID {
			return nil
		}
		w.TurnID = turnID
		if err = saveDelegationWatch(tx, w); err != nil {
			return err
		}
	}
	if w.TurnID == "" && w.OperationID != "" {
		// A queued successor owns the result. Follow execution of earlier
		// turns without ever attributing their output to that successor.
		return updateQueuedExecution(tx, w)
	}
	if w.TurnID == "" || w.TurnID != turnID && !w.Background {
		return nil
	}
	t, err := load[domain.Turn](tx.QueryRow("SELECT body FROM turns WHERE session_id=? AND id=?", sid, turnID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if t.Presentation == "compaction" {
		return nil
	}
	if w.TurnID != turnID {
		// A harness may resume its own background work without a new input.
		// A fast continuation can arrive with only its terminal event.
		if !t.Status.Active() {
			var handingOff bool
			if err = tx.QueryRow("SELECT EXISTS(SELECT 1 FROM operations WHERE session_id=? AND state IN ('accepted','dispatched','indeterminate'))", sid).Scan(&handingOff); err != nil || handingOff {
				return err
			}
		}
		prev, err := load[domain.Turn](tx.QueryRow("SELECT body FROM turns WHERE session_id=? AND id=?", sid, w.TurnID))
		if err != nil {
			return err
		}
		if t.Order <= prev.Order {
			return nil
		}
		w.TurnID, w.Background = turnID, false
		if err = saveDelegationWatch(tx, w); err != nil {
			return err
		}
	}
	child, err := load[domain.DelegatedChild](tx.QueryRow(`SELECT body FROM delegated_children WHERE parent_session_id=? AND child_device_id=? AND child_session_id=? ORDER BY rowid DESC LIMIT 1`, w.ParentSessionID, w.ChildDeviceID, sid))
	if err != nil {
		return err
	}
	if child.Detached || !child.Active() {
		return nil
	}
	now := time.Now().UTC()
	child.LastConfirmedAt = &now
	switch t.Status {
	case domain.ExecutionStarting, domain.ExecutionRunning:
		if child.PendingRequestCount > 0 || child.State == domain.DelegatedStateRunning && child.Phase != "后台任务运行中" && child.Phase != "等待下级任务与汇报" {
			return nil
		}
		child.State, child.Phase = domain.DelegatedStateRunning, "执行中"
		child.Latest = ""
	case domain.ExecutionCompleted, domain.ExecutionInterrupted, domain.ExecutionFailed:
		if t.Status == domain.ExecutionCompleted {
			if w.Background {
				var newer bool
				if err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM sessions WHERE id=? AND json_extract(body,'$.status') IN ('starting','running','unknown'))
 OR EXISTS(SELECT 1 FROM operations WHERE session_id=? AND state IN ('accepted','dispatched','indeterminate'))
 OR EXISTS(SELECT 1 FROM turns WHERE session_id=? AND coalesce(json_extract(body,'$.presentation'),'')<>'compaction' AND json_extract(body,'$.order')>?)`, sid, sid, sid, t.Order).Scan(&newer); err != nil || newer {
					return err
				}
			}
			busy, err := hasActiveWork(tx, sid)
			if err != nil {
				return err
			}
			pending, err := pendingDelegatedChildren(tx, sid)
			if err != nil {
				return err
			}
			var requests bool
			if err = tx.QueryRow("SELECT EXISTS(SELECT 1 FROM requests WHERE session_id=? AND json_extract(body,'$.state') IN ('pending','submitting'))", sid).Scan(&requests); err != nil {
				return err
			}
			if busy || pending > 0 || requests {
				if w.Background {
					return nil
				}
				w.Background = true
				if err = saveDelegationWatch(tx, w); err != nil {
					return err
				}
				child.State, child.Phase = domain.DelegatedStateRunning, "后台任务运行中"
				if pending > 0 {
					child.Phase = "等待下级任务与汇报"
				}
				if requests {
					child.Phase = "等待处理请求"
					if child.PendingRequestCount > 0 {
						child.State = domain.DelegatedStateApproval
					}
				}
				_, err = writeDelegatedChild(tx, child, nil)
				return err
			}
		}
		child.CompletedAt = &now
		child.Latest = strings.TrimSpace(t.Error)
		if child.Latest == "" && t.Status != domain.ExecutionInterrupted {
			child.Latest, err = assistantSummary(tx, sid, t.ID, 600)
			if err != nil {
				return err
			}
		}
		switch t.Status {
		case domain.ExecutionFailed:
			policy, err := s.orchestrationPolicyLocked(tx)
			if err != nil {
				return err
			}
			markDelegationFailed(&child, child.Latest, policy.CircuitBreakerLimit)
		case domain.ExecutionInterrupted:
			child.State, child.Phase = domain.DelegatedStateStopped, "已停止"
		default:
			child.State, child.Phase = domain.DelegatedStateCompleted, "已完成"
			if child.Latest == "" {
				child.Phase = "已结束，未提供最终报告"
			}
			child.ConsecutiveFailures = 0
		}
	default:
		return nil
	}
	saved, err := writeDelegatedChild(tx, child, nil)
	if err == nil && !saved.Active() {
		if result != nil {
			*result = saved
		}
		if w.Delivery == "disposed" || saved.State == domain.DelegatedStateStopped {
			return s.refreshDelegationParent(tx, saved.ParentSessionID)
		}
	}
	return err
}

// Include the time between a descendant publishing its answer and the
// parent receiving it. A queued wake still belongs to this subtree.
func pendingDelegatedChildren(q interface{ QueryRow(string, ...any) *sql.Row }, sid string) (int, error) {
	var n int
	err := q.QueryRow(`SELECT (SELECT count(*) FROM delegated_children WHERE parent_session_id=? AND json_extract(body,'$.cancelRequested')=1 AND coalesce(json_extract(body,'$.detached'),0)=0) + count(*) FROM delegation_watches WHERE parent_session_id=? AND coalesce(json_extract(body,'$.remote'),0)=0
 AND (state IN ('watching','interim') OR json_extract(body,'$.delivery') IN ('pending','claimed'))`, sid, sid).Scan(&n)
	return n, err
}

func (s *Store) recheckDelegation(tx *sql.Tx, sid string, settled *domain.DelegatedChild) error {
	var turn string
	err := tx.QueryRow(`SELECT json_extract(body,'$.turnId') FROM delegation_watches WHERE child_device_id=? AND child_session_id=? AND state IN ('watching','interim') AND json_extract(body,'$.background')=1 AND json_extract(body,'$.turnId')<>''`, s.deviceID, sid).Scan(&turn)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return s.observeDelegation(tx, sid, "", turn, settled)
}

// A removed or cancelled descendant may release both an ordinary sibling
// batch and its own parent’s completion. No further turn event is guaranteed.
func (s *Store) refreshDelegationParent(tx *sql.Tx, sid string) error {
	if _, err := reconcileDelegationQueue(tx, sid, true); err != nil {
		return err
	}
	if err := s.confirmDelegationStop(tx, sid); err != nil {
		return err
	}
	var done domain.DelegatedChild
	if err := s.recheckDelegation(tx, sid, &done); err != nil {
		return err
	}
	if done.ID != "" {
		_, err := reconcileDelegationQueue(tx, done.ParentSessionID, true)
		return err
	}
	return nil
}

func markDelegationFailed(child *domain.DelegatedChild, reason string, limit int) {
	child.Latest, child.Phase = reason, reason
	child.ConsecutiveFailures++
	child.CircuitBroken = child.ConsecutiveFailures >= limit
	child.State = domain.DelegatedStateFailed
	if child.CircuitBroken {
		child.State = domain.DelegatedStateCircuitBroken
	}
}

// Tool reports do not carry a trustworthy turn ID. They can provide progress
// for a bound attempt, but cannot finish it or claim a queued successor.
func (s *Store) RecordDelegationProgress(sid, summary string, blocked bool) (domain.DelegatedChild, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var none domain.DelegatedChild
	tx, err := s.db.Begin()
	if err != nil {
		return none, err
	}
	defer tx.Rollback()
	c, err := load[domain.DelegatedChild](tx.QueryRow(`SELECT body FROM delegated_children WHERE child_device_id=? AND child_session_id=? ORDER BY rowid DESC LIMIT 1`, s.deviceID, sid))
	if err != nil {
		return none, err
	}
	if !c.Active() || c.CancelRequested {
		return none, nil
	}
	var bound bool
	if err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM delegation_watches WHERE parent_session_id=? AND child_device_id=? AND child_session_id=? AND state IN ('watching','interim') AND json_extract(body,'$.turnId')<>'')`, c.ParentSessionID, s.deviceID, sid).Scan(&bound); err != nil {
		return none, err
	}
	if !bound {
		return none, nil
	}
	now := time.Now().UTC()
	c.LastConfirmedAt = &now
	c.Latest, c.Phase = summary, summary
	c.State = domain.DelegatedStateRunning
	if blocked {
		c.State = domain.DelegatedStateWaiting
	}
	c, err = writeDelegatedChild(tx, c, nil)
	if err != nil {
		return none, err
	}
	return c, s.commit(tx)
}

// Reconciliation restores turns and input receipts directly, without replaying
// live events. Require proof of the exact submitted input before waking anyone.
func (s *Store) reconcileDelegatedTurn(tx *sql.Tx, sid string, found map[string]bool) error {
	var opID, turnID string
	err := tx.QueryRow(`SELECT o.id,COALESCE(json_extract(w.body,'$.turnId'),json_extract(i.body,'$.turnId'),'')
		FROM delegation_watches w JOIN operations o ON o.id=json_extract(w.body,'$.operationId') AND o.session_id=w.child_session_id
		LEFT JOIN items i ON i.session_id=o.session_id AND i.id='input:'||o.id
		WHERE w.child_device_id=? AND w.child_session_id=? AND w.state IN ('watching','interim') AND o.state='confirmed'`, s.deviceID, sid).Scan(&opID, &turnID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if !found[turnID] {
		return nil
	}
	var child domain.DelegatedChild
	if err = s.observeDelegation(tx, sid, opID, turnID, &child); err != nil {
		return err
	}
	if child.ID != "" {
		_, err = reconcileDelegationQueue(tx, child.ParentSessionID, true)
	}
	return err
}

// A definite rejection has no turn to observe. An indeterminate handoff must
// stay open for reconciliation instead of fabricating a failure or retry.
func (s *Store) rejectDelegation(tx *sql.Tx, op domain.Operation, reason string, stopped bool) error {
	child, err := load[domain.DelegatedChild](tx.QueryRow(`SELECT c.body FROM delegation_watches w
		JOIN delegated_children c ON c.parent_session_id=w.parent_session_id AND c.child_device_id=w.child_device_id AND c.child_session_id=w.child_session_id
		WHERE w.child_device_id=? AND w.child_session_id=? AND w.state IN ('watching','interim')
		AND json_extract(w.body,'$.operationId')=?`, s.deviceID, op.SessionID, op.ID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	child.CompletedAt, child.LastConfirmedAt = &now, &now
	if stopped {
		child.State, child.Phase = domain.DelegatedStateStopped, "已停止"
	} else {
		policy, err := s.orchestrationPolicyLocked(tx)
		if err != nil {
			return err
		}
		markDelegationFailed(&child, reason, policy.CircuitBreakerLimit)
	}
	if _, err := writeDelegatedChild(tx, child, nil); err != nil {
		return err
	}
	return s.refreshDelegationParent(tx, child.ParentSessionID)
}

// An explicit refusal releases the queued follow-up for ordinary dispatch.
// Keep the rejected receipt immutable; a later turn must own a fresh ID.
func releaseFollowupSteer(tx *sql.Tx, op domain.Operation) error {
	q, err := readQueue(tx, op.SessionID)
	if err != nil {
		return err
	}
	for i, item := range q.Items {
		if item.Input.Origin != domain.InputFollowup || item.Input.OperationID != op.ID || item.State != domain.QueueItemDispatching {
			continue
		}
		var stopped bool
		if err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM delegated_children WHERE child_session_id=? AND json_extract(body,'$.cancelRequested')=1)`, op.SessionID).Scan(&stopped); err != nil {
			return err
		}
		if stopped {
			q.Items = append(q.Items[:i], q.Items[i+1:]...)
			q.Revision++
			return putQueue(tx, q)
		}
		next := domain.NewID()
		_, err = tx.Exec(`UPDATE delegation_watches SET body=json_set(body,'$.operationId',?)
    WHERE child_session_id=? AND state IN ('watching','interim') AND json_extract(body,'$.operationId')=?`, next, op.SessionID, op.ID)
		if err != nil {
			return err
		}
		q.Items[i].Input.OperationID = next
		q.Items[i].State = domain.QueueItemWaiting
		q.Revision++
		return putQueue(tx, q)
	}
	return nil
}

func updateQueuedExecution(tx *sql.Tx, w domain.DelegationWatch) error {
	child, err := load[domain.DelegatedChild](tx.QueryRow(`SELECT c.body FROM delegated_children c
 JOIN queues q ON q.session_id=c.child_session_id, json_each(q.body,'$.items') i
 WHERE c.parent_session_id=? AND c.child_device_id=? AND c.child_session_id=? AND json_extract(i.value,'$.input.operationId')=?`, w.ParentSessionID, w.ChildDeviceID, w.ChildSessionID, w.OperationID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if !child.Active() {
		return nil
	}
	var active bool
	if err = tx.QueryRow(`SELECT json_extract(body,'$.status') IN ('running','starting') FROM sessions WHERE id=?`, w.ChildSessionID).Scan(&active); err != nil {
		return err
	}
	state, phase := domain.DelegatedStateWaiting, "已排队等待继续执行"
	if active {
		state, phase = domain.DelegatedStateRunning, "执行中"
	}
	if state == child.State && phase == child.Phase {
		return nil
	}
	child.State, child.Phase = state, phase
	child.UpdatedAt = time.Now().UTC()
	child.Revision++
	// Waiting in the queue is not a blocked report and must not wake the parent.
	return publishDelegatedChild(tx, child)
}

// A queued replacement is provisional until dispatch. Removing it restores
// the most recent predecessor that still has an operation or a queue slot.
func (s *Store) restoreRemovedFollowup(tx *sql.Tx, q domain.QueueState, before []domain.QueueItem) error {
	queued := map[string]bool{}
	for _, item := range q.Items {
		queued[item.Input.OperationID] = true
	}
	for _, item := range before {
		if queued[item.Input.OperationID] || item.Input.Origin != domain.InputFollowup {
			continue
		}
		w, err := load[domain.DelegationWatch](tx.QueryRow(`SELECT body FROM delegation_watches WHERE child_device_id=? AND child_session_id=? AND state IN ('watching','interim') AND json_extract(body,'$.operationId')=?`, s.deviceID, q.SessionID, item.Input.OperationID))
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		c, err := load[domain.DelegatedChild](tx.QueryRow("SELECT body FROM delegated_children WHERE child_device_id=? AND child_session_id=? AND parent_session_id=?", s.deviceID, q.SessionID, w.ParentSessionID))
		if err != nil {
			return err
		}
		w.State, w.Delivery = "cancelled", "disposed"
		if err = saveDelegationWatch(tx, w); err != nil {
			return err
		}
		for w.PreviousID != "" && w.RestorePrevious {
			w, err = load[domain.DelegationWatch](tx.QueryRow("SELECT body FROM delegation_watches WHERE id=? AND child_session_id=? AND parent_session_id=?", w.PreviousID, c.SessionID, c.ParentSessionID))
			if err != nil {
				return err
			}
			if w.State == "settled" || w.Delivery == "delivered" || w.Delivery == "acknowledged" {
				break
			}
			op, e := operation(tx, w.OperationID)
			if errors.Is(e, sql.ErrNoRows) && !queued[w.OperationID] {
				continue
			}
			if e != nil && !errors.Is(e, sql.ErrNoRows) {
				return e
			}
			if op.State == domain.OperationRejected {
				continue
			}
			w.State, w.Delivery, w.QueueID = "watching", "", ""
			if w.TurnID == "" && op.State == domain.OperationConfirmed {
				if err = tx.QueryRow("SELECT coalesce(json_extract(body,'$.turnId'),'') FROM items WHERE session_id=? AND id=?", c.SessionID, "input:"+op.ID).Scan(&w.TurnID); err != nil {
					if errors.Is(err, sql.ErrNoRows) {
						break
					}
					return err
				}
			}
			if err = saveDelegationWatch(tx, w); err != nil {
				return err
			}
			c.TaskID, c.ParentTurnID = w.ID, w.ParentTurnID
			c.Revision++
			c.UpdatedAt = time.Now().UTC()
			c.State, c.Phase = domain.DelegatedStateRunning, "执行中"
			if err = publishDelegatedChild(tx, c); err != nil {
				return err
			}
			if w.TurnID == "" {
				return updateQueuedExecution(tx, w)
			}
			if err = s.observeDelegation(tx, c.SessionID, "", w.TurnID, nil); err != nil {
				return err
			}
			_, err = reconcileDelegationQueue(tx, c.ParentSessionID, true)
			return err
		}
		// Legacy watches do not have a predecessor pointer. Never assign an
		// unrelated turn to the removed input.
		c.State, c.Phase = domain.DelegatedStateUnknown, "续派已撤销，原任务需核对"
		if !w.RestorePrevious && w.PreviousID != "" {
			c.State, c.Phase = domain.DelegatedStateStopped, "未发送的续派已撤销"
		}
		c.Revision++
		if err = publishDelegatedChild(tx, c); err != nil {
			return err
		}
		_, err = reconcileDelegationQueue(tx, c.ParentSessionID, true)
		return err
	}
	return nil
}
