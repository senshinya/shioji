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
		if operationID != w.OperationID || w.TurnID != "" && w.TurnID != turnID {
			return nil
		}
		w.TurnID = turnID
		if err = saveDelegationWatch(tx, w); err != nil {
			return err
		}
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
		// Only a new running turn after the intermediate turn can take over.
		if !t.Status.Active() {
			return nil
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
		if child.State == domain.DelegatedStateRunning && child.Phase != "后台任务运行中" {
			return nil
		}
		child.State, child.Phase = domain.DelegatedStateRunning, "执行中"
		child.Latest = ""
	case domain.ExecutionCompleted, domain.ExecutionInterrupted, domain.ExecutionFailed:
		if t.Status == domain.ExecutionCompleted {
			busy, err := hasActiveWork(tx, sid)
			if err != nil {
				return err
			}
			if busy || w.Background {
				if w.Background {
					return nil
				}
				w.Background = true
				if err = saveDelegationWatch(tx, w); err != nil {
					return err
				}
				child.State, child.Phase = domain.DelegatedStateRunning, "后台任务运行中"
				_, err = writeDelegatedChild(tx, child, false, "")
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
			child.ConsecutiveFailures = 0
		}
	default:
		return nil
	}
	saved, err := writeDelegatedChild(tx, child, false, "")
	if err == nil && !saved.Active() && result != nil {
		*result = saved
	}
	return err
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
	if !c.Active() {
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
	c, err = writeDelegatedChild(tx, c, false, "")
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
	if _, err := writeDelegatedChild(tx, child, false, ""); err != nil {
		return err
	}
	_, err = reconcileDelegationQueue(tx, child.ParentSessionID, true)
	return err
}
