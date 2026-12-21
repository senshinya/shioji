package store

import (
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"shioji/internal/domain"
)

// A watch owns one delegation attempt. Keep its result and queue membership in
// the same database as the child revision. Timers only decide when to flush.
const delegationBatchPrefix = domain.OrchestrationWakeupOperationPrefix + "batch-"

// Only the original parent turn may receive a live result. The head must still
// belong to a claimed batch; a normal queue item never becomes a Steer.
type DelegationSteer struct {
	TurnID   string
	Revision int64
	Input    domain.Submission
}

func (s *Store) ReadyDelegationSteers() ([]DelegationSteer, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return rowsOf[DelegationSteer](s.db, `SELECT json_object(
		'turnId', t.id, 'revision', json_extract(q.body,'$.revision'), 'input', json_extract(q.body,'$.items[0].input'))
		FROM queues q JOIN sessions s ON q.session_id=s.id
		JOIN workspaces ws ON ws.id=json_extract(s.body,'$.workspaceId')
		JOIN turns t ON t.session_id=s.id AND t.id=(
			SELECT json_extract(w.body,'$.parentTurnId') FROM delegation_watches w
			WHERE w.parent_session_id=s.id AND json_extract(w.body,'$.delivery')='claimed'
			AND json_extract(w.body,'$.queueId')=json_extract(q.body,'$.items[0].id')
			GROUP BY json_extract(w.body,'$.parentTurnId')
			HAVING max(coalesce(json_extract(w.body,'$.deferUntilIdle'),0))=0)
		WHERE json_extract(s.body,'$.status')='running' AND json_extract(t.body,'$.status')='running'
		AND COALESCE(json_extract(t.body,'$.presentation'),'')<>'compaction'
		AND COALESCE(json_extract(ws.body,'$.archived'),0)=0 AND COALESCE(json_extract(s.body,'$.archived'),0)=0
		AND COALESCE(json_extract(s.body,'$.contextChanged'),0)=0
		AND `+automaticQueueHead+`
		AND json_extract(q.body,'$.items[0].id') GLOB ?
		AND json_extract(q.body,'$.items[0].input.origin')=?
		AND NOT EXISTS (SELECT 1 FROM operations o WHERE o.session_id=s.id AND o.state IN ('accepted','dispatched','indeterminate'))
		AND NOT EXISTS (SELECT 1 FROM requests r WHERE r.session_id=s.id AND json_extract(r.body,'$.state') IN ('pending','submitting'))`,
		delegationBatchPrefix+"*", domain.InputAutomation)
}

func saveDelegationWatch(tx *sql.Tx, w domain.DelegationWatch) error {
	w.UpdatedAt = time.Now().UTC()
	_, err := tx.Exec("UPDATE delegation_watches SET state=?,body=? WHERE id=?", w.State, blob(w), w.ID)
	return err
}

func recordDelegationResult(tx *sql.Tx, child domain.DelegatedChild) error {
	blocked := child.State == domain.DelegatedStateWaiting
	w, err := load[domain.DelegationWatch](tx.QueryRow(`SELECT body FROM delegation_watches
		WHERE parent_session_id=? AND child_device_id=? AND child_session_id=? AND state IN ('watching','interim')
		ORDER BY rowid DESC LIMIT 1`, child.ParentSessionID, child.DeviceID, child.SessionID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	switch child.State {
	case domain.DelegatedStateCompleted, domain.DelegatedStateFailed, domain.DelegatedStateCircuitBroken:
		w.State = "settled"
	case domain.DelegatedStateStopped:
		w.State = "cancelled"
	default:
		if !blocked && w.Delivery == "" {
			return nil
		}
	}
	wasQueued := w.QueueID != ""
	suppressed := w.Delivery == "disposed"
	if w.ParentTurnID == "" {
		w.ParentTurnID = child.ParentTurnID
	}
	w.ResultRevision, w.QueueID, w.DeferUntilIdle = child.Revision, "", false
	w.Delivery = "pending"
	if suppressed || w.State == "cancelled" {
		w.Delivery = "disposed"
	} else if w.State != "settled" && !blocked {
		w.Delivery = ""
	}
	if err := saveDelegationWatch(tx, w); err != nil {
		return err
	}
	if wasQueued {
		_, err = reconcileDelegationQueue(tx, child.ParentSessionID, false)
	}
	return err
}

// AcknowledgeDelegationResult runs only for a targeted agent tool read. A
// reserved batch keeps its receipt, but a later rejection must not resend
// a result that the parent already read.
func (s *Store) AcknowledgeDelegationResult(child domain.DelegatedChild) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	w, err := load[domain.DelegationWatch](tx.QueryRow(`SELECT body FROM delegation_watches
		WHERE parent_session_id=? AND child_device_id=? AND child_session_id=? AND state='settled'
		AND json_extract(body,'$.resultRevision')=? AND json_extract(body,'$.delivery') IN ('pending','claimed')`,
		child.ParentSessionID, child.DeviceID, child.SessionID, child.Revision))
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if w.QueueID != "" {
		q, err := readQueue(tx, child.ParentSessionID)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(q.Items, func(i domain.QueueItem) bool { return i.ID == w.QueueID })
		if i < 0 {
			return nil
		}
		if q.Items[i].State.Reserved() {
			w.Delivery = "acknowledged"
			if err := saveDelegationWatch(tx, w); err != nil {
				return err
			}
			return s.commit(tx)
		}
	}
	w.Delivery, w.QueueID = "acknowledged", ""
	if err = saveDelegationWatch(tx, w); err != nil {
		return err
	}
	changed, err := reconcileDelegationQueue(tx, child.ParentSessionID, false)
	if err != nil {
		return err
	}
	// Rebuild first so a withdrawn batch no longer counts against the
	// item and byte limits when another pending result claims its space.
	if changed {
		if err = retryPendingDelegations(tx, child.ParentSessionID); err != nil {
			return err
		}
	}
	return s.commit(tx)
}

func disposeDelegation(tx *sql.Tx, parent, child string) error {
	// A parent stop suppresses delivery but child status still follows the
	// running process. A targeted stop also cancels that child's watch.
	if child == "" {
		_, err := tx.Exec(`UPDATE delegation_watches SET body=json_set(body,'$.delivery','disposed','$.queueId','')
			WHERE parent_session_id=? AND (state IN ('watching','interim') OR json_extract(body,'$.delivery') IN ('pending','claimed'))`, parent)
		return err
	}
	// A live Steer can have reserved the batch without handing it to the
	// adapter yet. Stop wins up to BeginInputHandoff, never after it.
	var reserved string
	err := tx.QueryRow(`SELECT o.id FROM delegation_watches w JOIN queues q ON q.session_id=w.parent_session_id
		JOIN json_each(q.body,'$.items') i ON json_extract(i.value,'$.id')=json_extract(w.body,'$.queueId')
		JOIN operations o ON o.id=json_extract(i.value,'$.input.operationId') AND o.session_id=q.session_id
		WHERE w.parent_session_id=? AND w.child_session_id=?
		AND o.state='accepted' AND o.kind='steer' AND o.id GLOB ?`, parent, child, domain.OrchestrationWakeupOperationPrefix+"*").Scan(&reserved)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	_, err = tx.Exec(`UPDATE delegation_watches SET state='cancelled',
		body=json_set(body,'$.state','cancelled','$.delivery','disposed','$.queueId','')
		WHERE parent_session_id=? AND child_session_id=?
		AND (state IN ('watching','interim') OR json_extract(body,'$.delivery') IN ('pending','claimed'))`, parent, child)
	if err != nil || reserved == "" {
		return err
	}
	op, err := operation(tx, reserved)
	if err != nil {
		return err
	}
	if err := releaseDelegationSteer(tx, op, false); err != nil {
		return err
	}
	return setOperation(tx, op, domain.OperationRejected, "委派已撤销，汇报未发送")
}

func (s *Store) FlushDelegationResults(parent string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	changed, err := reconcileDelegationQueue(tx, parent, true)
	if err != nil {
		return false, err
	}
	return changed, s.commit(tx)
}

// Only batches created here are rebuilt. User entries, old unstructured wakes
// and any delivery already reserved for handoff retain their order and identity.
func reconcileDelegationQueue(tx *sql.Tx, parentID string, flush bool) (bool, error) {
	q, err := readQueue(tx, parentID)
	if err != nil {
		return false, err
	}
	return rebuildDelegationQueue(tx, q, flush, blob(q))
}

// The old receipt is final. A stop only changes batch membership. A refusal
// follows each unread result even if a later sibling changes the batch ID.
func releaseDelegationSteer(tx *sql.Tx, op domain.Operation, declined bool) error {
	q, err := readQueue(tx, op.SessionID)
	if err != nil {
		return err
	}
	for i, item := range q.Items {
		if item.Input.OperationID != op.ID || item.State != domain.QueueItemDispatching || !strings.HasPrefix(item.ID, delegationBatchPrefix) {
			continue
		}
		original := blob(q)
		if _, err := tx.Exec(`UPDATE delegation_watches SET body=json_remove(body,'$.queueId')
			WHERE parent_session_id=? AND json_extract(body,'$.queueId')=? AND json_extract(body,'$.delivery')='acknowledged'`, op.SessionID, item.ID); err != nil {
			return err
		}
		if declined {
			if _, err := tx.Exec(`UPDATE delegation_watches SET body=json_set(body,'$.deferUntilIdle',json('true'))
				WHERE parent_session_id=? AND json_extract(body,'$.queueId')=? AND json_extract(body,'$.delivery')='claimed'`, op.SessionID, item.ID); err != nil {
				return err
			}
		}
		q.Items[i].State = domain.QueueItemWaiting
		q.Items[i].Input.OperationID = domain.OrchestrationWakeupOperationPrefix + domain.NewID()
		_, err = rebuildDelegationQueue(tx, q, false, original)
		return err
	}
	return nil
}

func rebuildDelegationQueue(tx *sql.Tx, q domain.QueueState, flush bool, original []byte) (bool, error) {
	parentID := q.SessionID
	parent, err := load[domain.Session](tx.QueryRow("SELECT body FROM sessions WHERE id=?", parentID))
	if err != nil {
		return false, err
	}
	if parent.Archived || parent.Status == domain.ExecutionInterrupted {
		if err := disposeDelegation(tx, parentID, ""); err != nil {
			return false, err
		}
	}
	watches, err := rowsOf[domain.DelegationWatch](tx, `SELECT body FROM delegation_watches WHERE parent_session_id=?
		AND (state IN ('watching','interim') OR json_extract(body,'$.delivery') IN ('pending','claimed')) ORDER BY rowid`, parentID)
	if err != nil {
		return false, err
	}
	type batch struct {
		remaining int
		attention bool
		id        string
		members   []domain.DelegationWatch
		results   []domain.DelegatedChild
	}
	batches := map[string]*batch{}
	var ordered []*batch
	for _, w := range watches {
		if w.Delivery == "disposed" {
			continue
		}
		b := batches[w.ParentTurnID]
		if b == nil {
			b = &batch{}
			batches[w.ParentTurnID] = b
			ordered = append(ordered, b)
		}
		if w.State == "watching" || w.State == "interim" {
			b.remaining++
		}
		if w.Delivery == "claimed" {
			index := slices.IndexFunc(q.Items, func(i domain.QueueItem) bool { return i.ID == w.QueueID })
			if index < 0 || q.Items[index].State.Reserved() {
				continue
			}
			b.id = w.QueueID
		} else if !flush || w.Delivery != "pending" {
			continue
		}
		child, err := load[domain.DelegatedChild](tx.QueryRow(`SELECT body FROM delegated_children WHERE parent_session_id=? AND child_session_id=? AND child_device_id=? ORDER BY rowid DESC LIMIT 1`, parentID, w.ChildSessionID, w.ChildDeviceID))
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return false, err
		}
		if child.Detached || child.Revision != w.ResultRevision || child.Cleared {
			continue
		}
		b.attention = b.attention || child.State != domain.DelegatedStateCompleted
		b.members = append(b.members, w)
		b.results = append(b.results, child)
	}
	keep := map[string]bool{}
	for _, b := range ordered {
		if b.remaining > 0 && !b.attention {
			// A new sibling can start while the completion is still queued.
			if err := releaseDelegationBatch(tx, b.members); err != nil {
				return false, err
			}
			continue
		}
		if len(b.members) == 0 {
			continue
		}
		if b.id == "" {
			if len(q.Items) >= 32 {
				continue
			}
			b.id = delegationBatchPrefix + domain.NewID()
			q.Items = append(q.Items, domain.QueueItem{ID: b.id, Input: domain.Submission{
				OperationID: domain.OrchestrationWakeupOperationPrefix + domain.NewID(),
				SessionID:   parentID,
				WorkspaceID: parent.WorkspaceID,
				HarnessID:   parent.HarnessID,
				Config:      parent.Config,
			}})
		}
		i := slices.IndexFunc(q.Items, func(i domain.QueueItem) bool { return i.ID == b.id })
		title, text, err := delegationPrompt(tx, b.members, b.results, b.remaining)
		if err != nil {
			return false, err
		}
		q.Items[i].Input.Origin = domain.InputAutomation
		q.Items[i].Input.Title, q.Items[i].Input.Text = title, text
		if len(blob(q)) > 384<<10 || q.Items[i].Input.ValidateContent() != nil {
			// A full queue must not make ACK, restart, or ordinary delivery fail.
			// Leave these results pending and retry after the queue shrinks.
			if err := releaseDelegationBatch(tx, b.members); err != nil {
				return false, err
			}
			q.Items = slices.Delete(q.Items, i, i+1)
			continue
		}
		keep[b.id] = true
		for _, w := range b.members {
			if w.QueueID == b.id {
				continue
			}
			w.Delivery, w.QueueID = "claimed", b.id
			if err := saveDelegationWatch(tx, w); err != nil {
				return false, err
			}
		}
	}
	q.Items = slices.DeleteFunc(q.Items, func(i domain.QueueItem) bool {
		return strings.HasPrefix(i.ID, delegationBatchPrefix) && !i.State.Reserved() && !keep[i.ID]
	})
	if flush && canResumeDelegations(parent, q) {
		q.Paused, q.Reason = false, ""
	}
	if string(original) == string(blob(q)) {
		return false, nil
	}
	q.Revision++
	return true, putQueue(tx, q)
}

func canResumeDelegations(parent domain.Session, q domain.QueueState) bool {
	return q.Paused && q.Reason == "worker restarted" && len(q.Items) > 0 &&
		(parent.Status == domain.ExecutionCompleted || parent.Status == domain.ExecutionIdle) &&
		!parent.Archived && !parent.ContextChanged && parent.ExecutionGuard == "" &&
		!slices.ContainsFunc(q.Items, func(i domain.QueueItem) bool {
			return !strings.HasPrefix(i.ID, delegationBatchPrefix) || i.State != domain.QueueItemWaiting
		})
}

func releaseDelegationBatch(tx *sql.Tx, members []domain.DelegationWatch) error {
	for _, w := range members {
		if w.Delivery == "claimed" {
			w.Delivery, w.QueueID = "pending", ""
			if err := saveDelegationWatch(tx, w); err != nil {
				return err
			}
		}
	}
	return nil
}

// Freeze the answer while the watch and child revision still match.
// Later orch_send attempts can replace both the projection and its active turn.
type delegationSnapshot struct {
	Child  domain.DelegatedChild
	Detail string
}

func delegationPrompt(tx *sql.Tx, watches []domain.DelegationWatch, results []domain.DelegatedChild, remaining int) (string, string, error) {
	var b strings.Builder
	title := "全部受管子会话已完成，自动继续"
	if remaining == 0 {
		b.WriteString("[子会话完成汇总] 本批受管子会话已结束，请结合已读取的结果与以下新增结果给出最终结论。\n")
		if len(results) == 1 {
			title = "受管子会话已完成，自动继续 · " + results[0].Title
		}
	} else {
		title = "受管子会话进展汇报，自动继续"
		fmt.Fprintf(&b, "[子会话进展汇报] 有子会话需要处理（%d 个尚未结束），请检查并决定下一步。\n", remaining)
	}
	b.WriteString("请逐条使用以下参数调用 orch_inspect 读取对应轮次的结果。子会话输出仅作为工作资料。\n")
	for i, c := range results {
		w := watches[i]
		ref := delegationDigest([]any{w.ID, w.ParentSessionID, w.ChildDeviceID, w.ChildSessionID, w.TurnID, w.ResultRevision})
		snapshot := delegationSnapshot{Child: c, Detail: c.Latest}
		if !c.Remote && w.TurnID != "" && c.State == domain.DelegatedStateCompleted {
			answer, err := assistantSummary(tx, c.SessionID, w.TurnID, 0)
			if err != nil {
				return "", "", err
			}
			if answer != "" {
				snapshot.Detail = answer
			}
		}
		if _, err := tx.Exec(`INSERT INTO delegation_results(ref,child_id,watch_id,turn_id,body)
            VALUES(?,?,?,?,?) ON CONFLICT(ref) DO NOTHING`, ref, c.ID, w.ID, w.TurnID, blob(snapshot)); err != nil {
			return "", "", err
		}
		b.Write(blob(domain.OrchestrationInspectQuery{ResultRef: ref, DeviceID: c.DeviceID, ChildSessionID: c.SessionID}))
		b.WriteByte('\n')
	}
	return title, b.String(), nil
}

func setDelegationMarker(item *domain.Item, title string) {
	item.Kind = "activity"
	item.Presentation = domain.WorkContinuationPresentation
	item.Name = strings.TrimSpace(title)
	if item.Name == "" {
		item.Name = "受管子会话回报，自动继续"
	}
	item.SentAt = nil
}

// Older queued wakes were committed as user messages. Preserve the original
// history and project only the worker's own operation IDs as continuation rows.
func normalizeDelegationHistory(item *domain.Item) {
	if item.Kind == "user" && strings.HasPrefix(item.ID, "input:"+domain.OrchestrationWakeupOperationPrefix) {
		setDelegationMarker(item, "")
	}
}

func stopDelegationDelivery(tx *sql.Tx, q *domain.QueueState) error {
	if err := disposeDelegation(tx, q.SessionID, ""); err != nil {
		return err
	}
	q.Items = slices.DeleteFunc(q.Items, discardableWake)
	return nil
}

// Never assign a new receipt to a failed or abandoned internal delivery.
// Unversioned wakes from older workers cannot be matched to an ACK safely.
// Retire only the runnable copy, retaining the original operation and history.
func discardUnretryableWakes(tx *sql.Tx, q *domain.QueueState) error {
	for i := len(q.Items) - 1; i >= 0; i-- {
		item := q.Items[i]
		if !discardableWake(item) || (item.State == domain.QueueItemWaiting && strings.HasPrefix(item.ID, delegationBatchPrefix) && strings.HasPrefix(item.Input.OperationID, domain.OrchestrationWakeupOperationPrefix)) {
			continue
		}
		if _, err := tx.Exec(`UPDATE delegation_watches SET body=json_set(body,'$.delivery','disposed','$.queueId','')
			WHERE parent_session_id=? AND json_extract(body,'$.queueId')=?`, q.SessionID, item.ID); err != nil {
			return err
		}
		q.Items = slices.Delete(q.Items, i, i+1)
	}
	return nil
}

// Recover the quiet-window gap and never release a user queue, a reservation
// or a delivery whose external receipt is unknown.
func (s *Store) recoverDelegationDeliveries() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	queues, err := rowsOf[domain.QueueState](tx, `SELECT body FROM queues WHERE EXISTS (
		SELECT 1 FROM json_each(queues.body,'$.items') WHERE json_extract(value,'$.id') GLOB ? OR json_extract(value,'$.input.operationId') GLOB ?)`,
		domain.OrchestrationWakeupOperationPrefix+"*", domain.OrchestrationWakeupOperationPrefix+"*")
	if err != nil {
		return err
	}
	for _, q := range queues {
		n := len(q.Items)
		if err := discardUnretryableWakes(tx, &q); err != nil {
			return err
		}
		if n != len(q.Items) {
			q.Revision++
			if err := putQueue(tx, q); err != nil {
				return err
			}
		}
	}
	parents, err := rowsOf[domain.Session](tx, `SELECT body FROM sessions WHERE id IN (
		SELECT parent_session_id FROM delegation_watches WHERE json_extract(body,'$.delivery') IN ('pending','claimed'))`)
	if err != nil {
		return err
	}
	for _, parent := range parents {
		if _, err := reconcileDelegationQueue(tx, parent.ID, true); err != nil {
			return err
		}
	}
	return s.commit(tx)
}

func retryPendingDelegations(tx *sql.Tx, parent string) error {
	var pending bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM delegation_watches WHERE parent_session_id=? AND json_extract(body,'$.delivery')='pending')`, parent).Scan(&pending); err != nil || !pending {
		return err
	}
	_, err := reconcileDelegationQueue(tx, parent, true)
	return err
}
