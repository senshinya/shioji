package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"shioji/internal/domain"
)

// Caller holds the store lock and has checked ownership. The watched input can
// still be queued, so take execution activity from the actual child turn.
func (s *Store) delegationProgress(child domain.DelegatedChild, watch domain.DelegationWatch, activity bool) (*domain.DelegationProgress, error) {
	q, err := readQueue(s.db, child.SessionID)
	if err != nil {
		return nil, err
	}
	p := &domain.DelegationProgress{QueuePaused: q.Paused, WorkState: "working"}
	p.PendingChildren, err = pendingDelegatedChildren(s.db, child.SessionID)
	if err != nil {
		return nil, err
	}
	err = s.db.QueryRow(`SELECT count(*) FILTER (WHERE json_extract(body,'$.kind') IN ('questions','form')),count(*) FILTER (WHERE json_extract(body,'$.kind') NOT IN ('questions','form')) FROM requests WHERE session_id=? AND json_extract(body,'$.state') IN ('pending','submitting')`, child.SessionID).Scan(&p.PendingQuestions, &p.PendingApprovals)
	if err != nil {
		return nil, err
	}
	switch {
	case child.CancelRequested:
		p.WorkState = "cancel_requested"
	case child.State == domain.DelegatedStateUnknown:
		p.WorkState = "unknown"
	case !child.Active():
		p.WorkState = "ended"
		if child.State == domain.DelegatedStateCompleted {
			p.WorkState = "result_available"
		}
	case p.PendingQuestions+p.PendingApprovals > 0:
		p.WorkState = "waiting_for_user"
	case watch.Background && p.PendingChildren > 0:
		p.WorkState = "waiting_for_children"
	case watch.Background:
		p.WorkState = "waiting_for_background"
	}
	if watch.FollowupID != "" {
		p.Followup, err = s.followupReceipt(watch)
		if err != nil {
			return nil, err
		}
	}
	for _, item := range q.Items {
		if item.State == domain.QueueItemWaiting {
			p.QueuedCount++
		}
	}
	t, err := load[domain.Turn](s.db.QueryRow(`SELECT body FROM turns WHERE session_id=?
 AND COALESCE(json_extract(body,'$.presentation'),'')<>'compaction'
 ORDER BY json_extract(body,'$.status') IN ('starting','running') DESC, json_extract(body,'$.order') DESC, rowid DESC LIMIT 1`, child.SessionID))
	if errors.Is(err, sql.ErrNoRows) {
		return p, nil
	}
	if err != nil {
		return nil, err
	}
	p.TurnID, p.TurnStatus, p.LastActivityAt = t.ID, t.Status, t.StartedAt
	if t.CompletedAt != nil {
		p.LastActivityAt = t.CompletedAt
	}
	// Do not project tool arguments, command lines, output or reasoning into the parent.
	rows, err := s.db.Query(`SELECT json_extract(body,'$.kind'),coalesce(json_extract(body,'$.status'),''),
 coalesce(json_extract(body,'$.observedAt'),''), CASE WHEN json_extract(body,'$.presentation')='command'
 THEN 'command' WHEN json_extract(body,'$.kind')='tool' THEN coalesce(substr(json_extract(body,'$.name'),1,80),'') ELSE '' END
 FROM items WHERE session_id=? AND json_extract(body,'$.turnId')=? AND json_extract(body,'$.kind') IN ('tool','assistant','activity','reasoning')
 ORDER BY position DESC`, child.SessionID, t.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var kind, status, stamp, name string
		if err = rows.Scan(&kind, &status, &stamp, &name); err != nil {
			return nil, err
		}
		var observed *time.Time
		if stamp != "" {
			at, err := time.Parse(time.RFC3339Nano, stamp)
			if err != nil {
				return nil, err
			}
			observed = &at
			if p.LastActivityAt == nil || at.After(*p.LastActivityAt) {
				p.LastActivityAt = observed
			}
		}
		if kind != "tool" {
			continue
		}
		p.ToolCount++
		if t.Status.Active() && status == "running" {
			p.RunningTools++
		}
		if activity && len(p.RecentTools) < 10 {
			if name == "" || strings.ContainsAny(name, "\r\n\t") {
				name = "tool"
			}
			p.RecentTools = append(p.RecentTools, domain.DelegationToolActivity{Name: name, Status: status, ObservedAt: observed})
		}
	}
	return p, rows.Err()
}

// Register before reading to avoid missing a terminal event. A timeout never
// consumes a result, alters wake policy, or interrupts the child.
func (s *Store) WaitDelegatedChild(ctx context.Context, q domain.OrchestrationInspectQuery) (domain.OrchestrationInspectResult, error) {
	timer := time.NewTimer(time.Duration(q.WaitMS) * time.Millisecond)
	defer timer.Stop()
	var task string
	for {
		s.mu.Lock()
		changed := s.changed
		s.mu.Unlock()
		r, e := s.InspectDelegatedChild(q)
		if e != nil || len(r.Children) != 1 {
			return r, e
		}
		c := r.Children[0]
		if task != "" && task != c.TaskID {
			return domain.OrchestrationInspectResult{}, errors.New("等待的委派已经替换，请重新查看")
		}
		task = c.TaskID
		if !c.Active() || c.Remote || c.CancelRequested || c.PendingRequestCount > 0 || c.State == domain.DelegatedStateWaiting && (r.Progress == nil || r.Progress.QueuedCount == 0) {
			return r, nil
		}
		select {
		case <-ctx.Done():
			return domain.OrchestrationInspectResult{}, ctx.Err()
		case <-timer.C:
			r.WaitTimedOut = true
			return r, nil
		case <-changed:
		}
	}
}

// Requests are owned by the executing session. Tell the parent that a user
// action is required without forwarding questions, capabilities or answers.
func (s *Store) refreshDelegationAttention(tx *sql.Tx, sid string) error {
	c, err := load[domain.DelegatedChild](tx.QueryRow(`SELECT c.body FROM delegated_children c JOIN delegation_watches w ON c.parent_session_id=w.parent_session_id AND c.child_device_id=w.child_device_id AND c.child_session_id=w.child_session_id WHERE w.child_device_id=? AND w.child_session_id=? AND w.state IN ('watching','interim')`, s.deviceID, sid))
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if !c.Active() || c.Detached || c.CancelRequested {
		return nil
	}
	var count int
	if err = tx.QueryRow(`SELECT count(*) FROM requests WHERE session_id=? AND json_extract(body,'$.state') IN ('pending','submitting') AND coalesce(json_extract(body,'$.autoApproving'),0)=0`, sid).Scan(&count); err != nil {
		return err
	}
	if count == c.PendingRequestCount {
		return nil
	}
	c.PendingRequestCount = count
	if count > 0 {
		c.State, c.Phase = domain.DelegatedStateApproval, "等待用户处理请求"
		c.Latest = "子会话有待处理的提问或审批，请等待用户处理。"
	} else {
		c.State, c.Phase, c.Latest = domain.DelegatedStateRunning, "执行中", ""
	}
	if _, err = writeDelegatedChild(tx, c, nil); err != nil {
		return err
	}
	_, err = reconcileDelegationQueue(tx, c.ParentSessionID, true)
	return err
}
