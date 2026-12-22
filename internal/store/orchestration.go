package store

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"shioji/internal/domain"
)

func (s *Store) OrchestrationPolicy() (domain.OrchestrationPolicy, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.orchestrationPolicyLocked(s.db)
}

func (s *Store) orchestrationPolicyLocked(q interface{ QueryRow(string, ...any) *sql.Row }) (domain.OrchestrationPolicy, error) {
	p, err := load[domain.OrchestrationPolicy](q.QueryRow("SELECT body FROM orchestration_policy WHERE id=1"))
	if errors.Is(err, sql.ErrNoRows) {
		return domain.DefaultOrchestrationPolicy(), nil
	}
	if err != nil {
		return domain.OrchestrationPolicy{}, err
	}
	return p.Normalized(), nil
}

func (s *Store) SaveOrchestrationPolicy(in domain.OrchestrationPolicy) (domain.OrchestrationPolicy, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := in.Normalized()
	if err := next.Validate(); err != nil {
		return domain.OrchestrationPolicy{}, err
	}
	cur, err := s.orchestrationPolicyLocked(s.db)
	if err != nil {
		return domain.OrchestrationPolicy{}, err
	}
	if cur.Revision > 0 && in.Revision != 0 && in.Revision != cur.Revision {
		return domain.OrchestrationPolicy{}, errors.New("编排配置已变更，请刷新后重试")
	}
	next.Revision = cur.Revision + 1
	tx, err := s.db.Begin()
	if err != nil {
		return domain.OrchestrationPolicy{}, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec("INSERT OR REPLACE INTO orchestration_policy(id, body) VALUES(1, ?)", blob(next)); err != nil {
		return domain.OrchestrationPolicy{}, err
	}
	if _, err := journal(tx, domain.Event{Type: "orchestration.policy", OrchestrationPolicy: &next}); err != nil {
		return domain.OrchestrationPolicy{}, err
	}
	if err := s.commit(tx); err != nil {
		return domain.OrchestrationPolicy{}, err
	}
	return next, nil
}

// DelegationAdmissionResult carries validated depth, isolation, permission, and
// optional peer grant returned by CheckDelegationAdmission.
type DelegationAdmissionResult struct {
	Parent     domain.Session
	Depth      int
	RootID     string
	Permission string
	Isolation  string
	Remote     bool
	Peer       *domain.OrchestrationPeerGrant
	Policy     domain.OrchestrationPolicy
}

// CheckDelegationAdmission atomically validates MaxDepth, MaxFanout, single-hop
// cross-device peering, non-total heterogeneous permission subsumption, and
// ReadLease vs WriteLock shared-checkout safety.
func (s *Store) CheckDelegationAdmission(
	parentSessionID, targetDeviceID, targetWorkspaceID, requestedPermission, requestedIsolation, cwd string,
	targetSupportedPermissions []string,
) (DelegationAdmissionResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.checkDelegationAdmissionLocked(parentSessionID, targetDeviceID, targetWorkspaceID, requestedPermission, requestedIsolation, cwd, targetSupportedPermissions, "")
}

func (s *Store) checkDelegationAdmissionLocked(parentSessionID, targetDeviceID, targetWorkspaceID, requestedPermission, requestedIsolation, cwd string, targetSupportedPermissions []string, resuming string) (DelegationAdmissionResult, error) {
	var out DelegationAdmissionResult

	parent, err := load[domain.Session](s.db.QueryRow("SELECT body FROM sessions WHERE id=?", parentSessionID))
	if err != nil {
		return out, err
	}
	if parent.Archived {
		return out, errors.New("父会话已归档，不能派生子会话")
	}
	policy, err := s.orchestrationPolicyLocked(s.db)
	if err != nil {
		return out, err
	}
	out.Parent = parent
	out.Policy = policy

	parentDepth := 0
	rootID := parent.ID
	if parent.Lineage != nil {
		parentDepth = parent.Lineage.Depth
		if parent.Lineage.RootSessionID != "" {
			rootID = parent.Lineage.RootSessionID
		}
	}
	nextDepth := parentDepth + 1
	if nextDepth > policy.MaxDepth {
		return out, errors.New("nested_worker_depth_exceeded: 已达到编排嵌套深度上限")
	}
	out.Depth = nextDepth
	out.RootID = rootID

	var activeCount int
	if err := s.db.QueryRow(
		`SELECT COUNT(*) FROM delegated_children WHERE parent_session_id=? AND COALESCE(json_extract(body,'$.detached'),0)=0 AND COALESCE(json_extract(body,'$.remote'),0)=0 AND json_extract(body,'$.state') IN ('starting','running','waiting','approval','unknown')`,
		parentSessionID,
	).Scan(&activeCount); err != nil {
		return out, err
	}
	if activeCount >= policy.MaxFanout {
		return out, errors.New("orchestration_fanout_exceeded: 已达到单父会话最大并发子会话上限")
	}

	remote := targetDeviceID != "" && targetDeviceID != s.deviceID
	out.Remote = remote
	if remote {
		// Enforce single-hop ceiling: a child already spawned from a remote parent
		// cannot hop a second time to a third device (B -> C denied).
		if parent.Lineage != nil && parent.Lineage.RemoteParent != nil {
			return out, errors.New("remote_hop_denied: 远端派生的子会话禁止再次跨设备二跳委派")
		}
		var matched *domain.OrchestrationPeerGrant
		for i := range policy.Peers {
			p := policy.Peers[i]
			if p.DeviceID == targetDeviceID && p.Enabled {
				cp := p
				matched = &cp
				break
			}
		}
		if matched == nil {
			return out, errors.New("remote_hop_denied: 目标设备未在本机显式授予对等编排权限")
		}
		if len(matched.AllowedWorkspaces) > 0 && targetWorkspaceID != "" && !slices.Contains(matched.AllowedWorkspaces, targetWorkspaceID) {
			return out, errors.New("remote_hop_denied: 目标工作区不在对等编排白名单内")
		}
		out.Peer = matched
	}

	perm, err := domain.ValidateDelegatedPermission(parent.Config.Permission, requestedPermission, targetSupportedPermissions)
	if err != nil {
		return out, err
	}
	out.Permission = perm

	iso := strings.TrimSpace(strings.ToLower(requestedIsolation))
	permRank, _ := domain.PermissionRank(perm)
	if iso == "" {
		if permRank == 0 {
			iso = domain.IsolationShared
		} else {
			iso = domain.IsolationWorktree
		}
	}
	if iso != domain.IsolationWorktree && iso != domain.IsolationShared {
		return out, errors.New("无效的隔离模式，仅支持 worktree 或 shared")
	}
	out.Isolation = iso

	// ReadLease vs WriteLock on local shared checkouts:
	// Read-only shared children never conflict; write-capable shared children
	// reject if another active write-capable session already uses the same CWD.
	if !remote && iso == domain.IsolationShared && permRank > 0 && cwd != "" {
		var conflict bool
		if err := s.db.QueryRow(
			`SELECT EXISTS(SELECT 1 FROM sessions WHERE id<>? AND id<>? AND COALESCE(json_extract(body,'$.archived'),0)=0 AND json_extract(body,'$.context.cwd')=? AND json_extract(body,'$.status') IN ('starting','running') AND COALESCE(json_extract(body,'$.config.permission'),'default') NOT IN ('read-only','plan'))`,
			parentSessionID, resuming, cwd,
		).Scan(&conflict); err != nil {
			return out, err
		}
		if conflict {
			return out, errors.New("shared_checkout_conflict: 同目录已有活跃写入会话，请改用独立 worktree 隔离")
		}
	}

	return out, nil
}

func (s *Store) checkFollowupLocked(c domain.DelegatedChild, permission string) error {
	current, e := load[domain.DelegatedChild](s.db.QueryRow("SELECT body FROM delegated_children WHERE id=?", c.ID))
	if e != nil {
		return e
	}
	if current.TaskID != c.TaskID || current.Detached || current.CancelRequested || current.CircuitBroken || current.State == domain.DelegatedStateUnknown {
		return errors.New("续派目标已变化")
	}
	if current.Active() {
		return nil
	}
	session, e := load[domain.Session](s.db.QueryRow("SELECT body FROM sessions WHERE id=?", c.SessionID))
	if e != nil {
		return e
	}
	_, e = s.checkDelegationAdmissionLocked(c.ParentSessionID, c.DeviceID, c.WorkspaceID, permission, c.Isolation, session.Context.CWD, nil, session.ID)
	return e
}

func delegationDigest(in any) string {
	sum := sha256.Sum256(blob(in))
	return hex.EncodeToString(sum[:])
}

func (s *Store) LookupDelegationReceipt(operationID string, input any) (domain.DelegatedChild, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var zero domain.DelegatedChild
	if strings.TrimSpace(operationID) == "" {
		return zero, false, nil
	}
	var digest string
	var raw []byte
	err := s.db.QueryRow("SELECT digest, body FROM orchestration_operations WHERE id=?", operationID).Scan(&digest, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return zero, false, nil
	}
	if err != nil {
		return zero, false, err
	}
	if digest != delegationDigest(input) {
		return zero, false, errors.New("操作标识已被不同的编排请求使用")
	}
	var child domain.DelegatedChild
	if err := unmarshalJSON(raw, &child); err != nil {
		return zero, false, err
	}
	return child, true, nil
}

func (s *Store) SetSessionLineage(sessionID string, lineage domain.SessionLineage) (domain.Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return domain.Session{}, err
	}
	defer tx.Rollback()
	sess, err := load[domain.Session](tx.QueryRow("SELECT body FROM sessions WHERE id=?", sessionID))
	if err != nil {
		return domain.Session{}, err
	}
	cp := lineage
	sess.Lineage = &cp
	sess.Revision++
	if _, err := tx.Exec("UPDATE sessions SET body=? WHERE id=?", blob(sess), sessionID); err != nil {
		return domain.Session{}, err
	}
	if _, err := journal(tx, domain.Event{Type: "session", SessionID: sessionID, Session: &sess}); err != nil {
		return domain.Session{}, err
	}
	if err := s.commit(tx); err != nil {
		return domain.Session{}, err
	}
	return sess, nil
}

func (s *Store) SetSessionOrchestrationEnabled(sessionID string, enabled bool) (domain.Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return domain.Session{}, err
	}
	defer tx.Rollback()
	sess, err := load[domain.Session](tx.QueryRow("SELECT body FROM sessions WHERE id=?", sessionID))
	if err != nil {
		return domain.Session{}, err
	}
	if sess.OrchestrationEnabled == enabled {
		return sess, nil
	}
	sess.OrchestrationEnabled = enabled
	sess.Revision++
	if _, err := tx.Exec("UPDATE sessions SET body=? WHERE id=?", blob(sess), sessionID); err != nil {
		return domain.Session{}, err
	}
	if _, err := journal(tx, domain.Event{Type: "session", SessionID: sessionID, Session: &sess}); err != nil {
		return domain.Session{}, err
	}
	if err := s.commit(tx); err != nil {
		return domain.Session{}, err
	}
	return sess, nil
}

func (s *Store) UpsertDelegatedChild(child domain.DelegatedChild) (domain.DelegatedChild, error) {
	return s.saveDelegatedChild(child, false)
}

// StartDelegation publishes the child and replaces its previous watch atomically.
func (s *Store) StartDelegation(child domain.DelegatedChild) (domain.DelegatedChild, error) {
	return s.saveDelegatedChild(child, true)
}

func (s *Store) saveDelegatedChild(child domain.DelegatedChild, start bool) (domain.DelegatedChild, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return domain.DelegatedChild{}, err
	}
	defer tx.Rollback()
	var watch *domain.DelegationWatch
	if start {
		watch = &domain.DelegationWatch{}
	}
	saved, err := writeDelegatedChild(tx, child, watch)
	if err != nil {
		return domain.DelegatedChild{}, err
	}
	return saved, s.commit(tx)
}

func writeDelegatedChild(tx *sql.Tx, child domain.DelegatedChild, watch *domain.DelegationWatch) (domain.DelegatedChild, error) {
	start := watch != nil
	now := time.Now().UTC()
	if child.ID == "" {
		child.ID = domain.NewID()
	}
	if child.StartedAt.IsZero() {
		child.StartedAt = now
	}
	child.UpdatedAt = now
	if prev, err := load[domain.DelegatedChild](tx.QueryRow("SELECT body FROM delegated_children WHERE id=?", child.ID)); err == nil {
		if start && (prev.CancelRequested || prev.Detached || child.TaskID != "" && child.TaskID != prev.TaskID || prev.SessionID != child.SessionID || prev.ParentSessionID != child.ParentSessionID) {
			return domain.DelegatedChild{}, errors.New("委派归属已变化")
		}
		if !start && (prev.Detached || prev.State == domain.DelegatedStateStopped || prev.State == domain.DelegatedStateCompleted || prev.State == domain.DelegatedStateFailed || prev.State == domain.DelegatedStateCircuitBroken) {
			return prev, nil
		}
		if start && watch.Independent && prev.Active() {
			return child, errors.New("独立任务需要等待上一任务结束")
		}
		if start && watch.FollowupID != "" {
			watch.PreviousID = prev.TaskID
			watch.RestorePrevious = prev.Active()
		}
		child.Revision = prev.Revision + 1
	} else if !errors.Is(err, sql.ErrNoRows) {
		return domain.DelegatedChild{}, err
	} else {
		child.Revision = 1
	}
	if start {
		if watch.ID == "" {
			watch.ID = domain.NewID()
		}
		child.TaskID = watch.ID
	}
	if err := publishDelegatedChild(tx, child); err != nil {
		return domain.DelegatedChild{}, err
	}
	var err error
	if start {
		watch.ParentSessionID, watch.ParentTurnID = child.ParentSessionID, child.ParentTurnID
		watch.ChildSessionID, watch.ChildDeviceID, watch.Remote = child.SessionID, child.DeviceID, child.Remote
		_, err = startDelegationWatch(tx, *watch)
	} else {
		err = recordDelegationResult(tx, child)
	}
	if err != nil {
		return domain.DelegatedChild{}, err
	}
	return child, nil
}

func (s *Store) DelegatedChildren(parentSessionID string) ([]domain.DelegatedChild, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return rowsOf[domain.DelegatedChild](s.db, `SELECT CASE WHEN coalesce(json_extract(c.body,'$.remote'),0)=1 THEN c.body ELSE json_set(c.body,'$.pendingRequestCount',
 (SELECT count(*) FROM requests r WHERE r.session_id=c.child_session_id AND json_extract(r.body,'$.state') IN ('pending','submitting'))) END
 FROM delegated_children c WHERE parent_session_id=? ORDER BY rowid`, parentSessionID)
}

func (s *Store) DelegatedChildBySession(deviceID, childSessionID string) (domain.DelegatedChild, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if deviceID == "" {
		deviceID = s.deviceID
	}
	return load[domain.DelegatedChild](s.db.QueryRow(
		"SELECT body FROM delegated_children WHERE child_device_id=? AND child_session_id=? ORDER BY rowid DESC LIMIT 1",
		deviceID, childSessionID,
	))
}

func (s *Store) ActiveRemoteDelegatedChildren() ([]domain.DelegatedChild, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return rowsOf[domain.DelegatedChild](
		s.db,
		`SELECT body FROM delegated_children WHERE COALESCE(json_extract(body,'$.remote'),0)=1 AND COALESCE(json_extract(body,'$.detached'),0)=0 AND json_extract(body,'$.state') IN ('starting','running','waiting','approval','unknown') ORDER BY rowid`,
	)
}

func (s *Store) UpsertDelegationWatch(w domain.DelegationWatch) (domain.DelegationWatch, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return w, err
	}
	defer tx.Rollback()
	w, err = startDelegationWatch(tx, w)
	if err != nil {
		return w, err
	}
	return w, s.commit(tx)
}

func startDelegationWatch(tx *sql.Tx, w domain.DelegationWatch) (domain.DelegationWatch, error) {
	now := time.Now().UTC()
	if w.ID == "" {
		w.ID = domain.NewID()
	}
	if w.CreatedAt.IsZero() {
		w.CreatedAt = now
	}
	w.UpdatedAt = now
	if w.State == "" {
		w.State = "watching"
	}
	var err error
	if !w.Independent {
		if err = disposeDelegationTask(tx, w.ParentSessionID, w.ChildSessionID, w.PreviousID); err != nil {
			return w, err
		}
	}
	_, err = tx.Exec(
		"INSERT OR REPLACE INTO delegation_watches(id, parent_session_id, child_session_id, child_device_id, state, body) VALUES(?, ?, ?, ?, ?, ?)",
		w.ID, w.ParentSessionID, w.ChildSessionID, w.ChildDeviceID, w.State, blob(w),
	)
	if err != nil {
		return w, err
	}
	_, err = reconcileDelegationQueue(tx, w.ParentSessionID, false)
	return w, err
}

func (s *Store) ActiveWatchesForChild(childDeviceID, childSessionID string) ([]domain.DelegationWatch, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if childDeviceID == "" {
		childDeviceID = s.deviceID
	}
	return rowsOf[domain.DelegationWatch](
		s.db,
		"SELECT body FROM delegation_watches WHERE child_device_id=? AND child_session_id=? AND state IN ('watching','interim') ORDER BY rowid",
		childDeviceID, childSessionID,
	)
}

func (s *Store) ActiveWatchesForParent(parentSessionID string) ([]domain.DelegationWatch, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return rowsOf[domain.DelegationWatch](
		s.db,
		"SELECT body FROM delegation_watches WHERE parent_session_id=? AND state IN ('watching','interim') ORDER BY rowid",
		parentSessionID,
	)
}

// SettleDelegationWatches transitions active watches for the given child session
// IDs under parentSessionID into a terminal state ("settled" or "cancelled").
func (s *Store) SettleDelegationWatches(parentSessionID string, childSessionIDs []string, state string) error {
	if parentSessionID == "" || len(childSessionIDs) == 0 {
		return nil
	}
	if state == "" {
		state = "settled"
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, cid := range childSessionIDs {
		if cid == "" {
			continue
		}
		if state == "cancelled" {
			err = disposeDelegation(tx, parentSessionID, cid)
		} else {
			_, err = tx.Exec("UPDATE delegation_watches SET state=?, body=json_set(body,'$.state',?,'$.updatedAt',?) WHERE parent_session_id=? AND child_session_id=? AND state IN ('watching','interim')", state, state, time.Now().UTC().Format(time.RFC3339Nano), parentSessionID, cid)
		}
		if err != nil {
			return err
		}
	}
	if _, err = reconcileDelegationQueue(tx, parentSessionID, true); err != nil {
		return err
	}
	return s.commit(tx)
}

// InspectDelegatedChild reads the projection and its answer under the same
// lock. A concurrent follow-up cannot pair one revision with another turn.
func (s *Store) InspectDelegatedChild(q domain.OrchestrationInspectQuery) (domain.OrchestrationInspectResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out domain.OrchestrationInspectResult
	if q.ResultRef != "" {
		// A later dispatch may replace the live projection. Only the original
		// parent may read this snapshot, and only while its link still exists.
		snapshot, err := load[delegationSnapshot](s.db.QueryRow(`SELECT r.body FROM delegation_results r
            JOIN delegated_children c ON c.id=r.child_id
            WHERE r.ref=? AND c.parent_session_id=? AND c.child_session_id=? AND c.child_device_id=?
            AND coalesce(json_extract(c.body,'$.detached'),0)=0`, q.ResultRef, q.ParentSessionID, q.ChildSessionID, q.DeviceID))
		if errors.Is(err, sql.ErrNoRows) {
			return out, errors.New("子会话结果引用无效或已失效")
		}
		if err != nil {
			return out, err
		}
		child := snapshot.Child
		if child.ParentSessionID != q.ParentSessionID || child.DeviceID != q.DeviceID || child.SessionID != q.ChildSessionID {
			return out, errors.New("子会话结果引用不属于当前委派")
		}
		return inspectDetailPage(q, child, snapshot.Detail)
	}
	child, err := load[domain.DelegatedChild](s.db.QueryRow(`SELECT body FROM delegated_children
		WHERE parent_session_id=? AND child_session_id=? AND (?='' OR child_device_id=?) ORDER BY rowid DESC LIMIT 1`,
		q.ParentSessionID, q.ChildSessionID, q.DeviceID, q.DeviceID))
	if errors.Is(err, sql.ErrNoRows) {
		if q.Cursor != "" {
			return out, errors.New("续读的子会话已不可用")
		}
		return out, nil
	}
	if err != nil {
		return out, err
	}
	if child.Remote || child.Detached {
		if q.Activity {
			return out, errors.New("只能查看本机受管子会话的活动")
		}
		return inspectDetailPage(q, child, "")
	}
	watch, err := load[domain.DelegationWatch](s.db.QueryRow(`SELECT body FROM delegation_watches
    WHERE parent_session_id=? AND child_device_id=? AND child_session_id=? ORDER BY (id=?) DESC,rowid DESC LIMIT 1`, child.ParentSessionID, child.DeviceID, child.SessionID, child.TaskID))
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return out, err
	}
	progress, err := s.delegationProgress(child, watch, q.Activity)
	if err != nil {
		return out, err
	}
	child.PendingRequestCount = progress.PendingQuestions + progress.PendingApprovals
	if child.PendingRequestCount > 0 && child.Active() && !child.CancelRequested {
		child.State, child.Phase = domain.DelegatedStateApproval, "等待用户处理请求"
	}
	if watch.TurnID == "" && child.State == domain.DelegatedStateWaiting && progress.TurnStatus.Active() && progress.QueuedCount > 0 {
		child.State, child.Phase = domain.DelegatedStateRunning, "执行中"
	}
	if q.Activity {
		return domain.OrchestrationInspectResult{Children: []domain.DelegatedChild{child}, Progress: progress}, nil
	}
	turn := watch.TurnID
	var text string
	if turn != "" {
		text, err = assistantSummary(s.db, child.SessionID, turn, 0)
		if err != nil {
			return out, err
		}
	}
	out, err = inspectDetailPage(q, child, text)
	out.Progress = progress
	return out, err
}

// Limit the UTF-8 body, not its JSON encoding. Keep page metadata out of the
// text so concatenating pages preserves every byte, including whitespace.
func inspectDetailPage(q domain.OrchestrationInspectQuery, child domain.DelegatedChild, text string) (domain.OrchestrationInspectResult, error) {
	var out domain.OrchestrationInspectResult
	limit := min(q.MaxBytes, 65536)
	if limit <= 0 {
		limit = 8192
	}
	start := 0
	var version string
	if q.Cursor != "" || len(text) > limit {
		// A late item can replace the direct answer without a child revision.
		version = delegationDigest([]any{child.ParentSessionID, child.DeviceID, child.SessionID, child.ID, child.Revision, q.ResultRef, text})
	}
	if q.Cursor != "" {
		offset, token, ok := strings.Cut(q.Cursor, ".")
		n, err := strconv.Atoi(offset)
		if !ok || err != nil || token != version || n <= 0 || n >= len(text) || !utf8.RuneStart(text[n]) {
			return out, errors.New("结果已变化或续读位置无效，请从头读取")
		}
		start = n
	}
	end := start + min(limit, len(text)-start)
	for end < len(text) && !utf8.RuneStart(text[end]) {
		end--
	}
	if end < len(text) {
		if end == start {
			return out, errors.New("maxBytes 不足以读取下一个字符，请增大读取上限")
		}
		out.NextCursor = strconv.Itoa(end) + "." + version
		out.RemainingBytes = len(text) - end
	}
	out.Children = []domain.DelegatedChild{child}
	out.Detail = text[start:end]
	return out, nil
}

func assistantSummary(q interface{ QueryRow(string, ...any) *sql.Row }, sid, turn string, maxRunes int) (string, error) {
	var text string
	err := q.QueryRow(`WITH answers AS (
 SELECT json_extract(body,'$.text') AS answer,coalesce(json_extract(body,'$.phase'),'') AS phase,position
 FROM items WHERE session_id=? AND json_extract(body,'$.kind')='assistant' AND json_extract(body,'$.turnId')=?
 AND trim(json_extract(body,'$.text'))<>'' AND coalesce(json_extract(body,'$.status'),'')<>'superseded')
 SELECT coalesce((SELECT group_concat(answer,char(10)||char(10)) FROM (SELECT answer FROM answers WHERE phase='final_answer' ORDER BY position)),
 (SELECT answer FROM answers WHERE phase='' ORDER BY position DESC LIMIT 1),'')`, sid, turn).Scan(&text)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	text = strings.TrimSpace(text)
	if maxRunes > 0 && len(text) > maxRunes {
		if runes := []rune(text); len(runes) > maxRunes {
			return strings.TrimSpace(string(runes[:maxRunes])) + "…", nil
		}
	}
	return text, nil
}

func (s *Store) RecordDelegatedChildFailure(childDeviceID, childSessionID, reason string) (domain.DelegatedChild, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if childDeviceID == "" {
		childDeviceID = s.deviceID
	}
	child, err := load[domain.DelegatedChild](s.db.QueryRow(
		"SELECT body FROM delegated_children WHERE child_device_id=? AND child_session_id=? ORDER BY rowid DESC LIMIT 1",
		childDeviceID, childSessionID,
	))
	if err != nil {
		return domain.DelegatedChild{}, false, err
	}
	policy, err := s.orchestrationPolicyLocked(s.db)
	if err != nil {
		return domain.DelegatedChild{}, false, err
	}
	markDelegationFailed(&child, reason, policy.CircuitBreakerLimit)
	child.UpdatedAt = time.Now().UTC()
	child.Revision++
	tx, err := s.db.Begin()
	if err != nil {
		return domain.DelegatedChild{}, false, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec("UPDATE delegated_children SET body=? WHERE id=?", blob(child), child.ID); err != nil {
		return domain.DelegatedChild{}, false, err
	}
	if _, err := journal(tx, domain.Event{Type: "delegation.child", SessionID: child.ParentSessionID, DelegatedChild: &child}); err != nil {
		return domain.DelegatedChild{}, false, err
	}
	if err := recordDelegationResult(tx, child); err != nil {
		return domain.DelegatedChild{}, false, err
	}
	if err := s.commit(tx); err != nil {
		return domain.DelegatedChild{}, false, err
	}
	return child, child.CircuitBroken, nil
}

func (s *Store) ResetDelegatedChildBreaker(parentSessionID, childSessionID string, abandon bool) (domain.DelegatedChild, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	child, err := load[domain.DelegatedChild](s.db.QueryRow(
		"SELECT body FROM delegated_children WHERE parent_session_id=? AND child_session_id=? ORDER BY rowid DESC LIMIT 1",
		parentSessionID, childSessionID,
	))
	if err != nil {
		return domain.DelegatedChild{}, err
	}
	child.CircuitBroken = false
	child.ConsecutiveFailures = 0
	if abandon {
		child.State = domain.DelegatedStateStopped
		now := time.Now().UTC()
		child.CompletedAt = &now
		child.Phase = "已由用户标记放弃"
	} else {
		child.State = domain.DelegatedStateWaiting
		child.Phase = "熔断已重置，等待重试"
	}
	child.UpdatedAt = time.Now().UTC()
	child.Revision++
	tx, err := s.db.Begin()
	if err != nil {
		return domain.DelegatedChild{}, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec("UPDATE delegated_children SET body=? WHERE id=?", blob(child), child.ID); err != nil {
		return domain.DelegatedChild{}, err
	}
	if err := disposeDelegation(tx, parentSessionID, childSessionID); err != nil {
		return domain.DelegatedChild{}, err
	}
	if err := s.refreshDelegationParent(tx, parentSessionID); err != nil {
		return domain.DelegatedChild{}, err
	}
	if _, err := journal(tx, domain.Event{Type: "delegation.child", SessionID: child.ParentSessionID, DelegatedChild: &child}); err != nil {
		return domain.DelegatedChild{}, err
	}
	if err := s.commit(tx); err != nil {
		return domain.DelegatedChild{}, err
	}
	return child, nil
}

// DetachDelegatedSession permanently promotes a local delegated child into an
// independent top-level session on its owning device and cancels parent watches.
func (s *Store) DetachDelegatedSession(sessionID string, revision int64) (domain.Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return domain.Session{}, err
	}
	defer tx.Rollback()
	sess, err := load[domain.Session](tx.QueryRow("SELECT body FROM sessions WHERE id=?", sessionID))
	if err != nil {
		return domain.Session{}, err
	}
	if revision > 0 && sess.Revision != revision {
		return domain.Session{}, errors.New("会话已改变，请重新载入后再试")
	}
	if sess.Lineage == nil || !sess.Lineage.IsDelegated() {
		return sess, nil
	}
	prevParent := sess.Lineage.ParentSessionID
	if prevParent == "" && sess.Lineage.RemoteParent != nil {
		prevParent = sess.Lineage.RemoteParent.DeviceID + ":" + sess.Lineage.RemoteParent.SessionID
	}
	sess.Lineage = &domain.SessionLineage{
		Depth:        0,
		DetachedFrom: prevParent,
	}
	sess.Revision++
	if _, err := tx.Exec("UPDATE sessions SET body=? WHERE id=?", blob(sess), sessionID); err != nil {
		return domain.Session{}, err
	}
	if _, err := journal(tx, domain.Event{Type: "session", SessionID: sessionID, Session: &sess}); err != nil {
		return domain.Session{}, err
	}
	// Mark any local parent's delegated_children projection as detached and cancel watch.
	children, err := rowsOf[domain.DelegatedChild](tx, "SELECT body FROM delegated_children WHERE child_device_id=? AND child_session_id=?", s.deviceID, sessionID)
	if err != nil {
		return domain.Session{}, err
	}
	now := time.Now().UTC()
	for _, ch := range children {
		ch.Detached = true
		ch.UpdatedAt = now
		ch.Revision++
		if _, err := tx.Exec("UPDATE delegated_children SET body=? WHERE id=?", blob(ch), ch.ID); err != nil {
			return domain.Session{}, err
		}
		if _, err := journal(tx, domain.Event{Type: "delegation.child", SessionID: ch.ParentSessionID, DelegatedChild: &ch}); err != nil {
			return domain.Session{}, err
		}
	}
	if len(children) > 0 {
		if err := disposeDelegation(tx, prevParent, sessionID); err != nil {
			return domain.Session{}, err
		}
		if err := s.refreshDelegationParent(tx, prevParent); err != nil {
			return domain.Session{}, err
		}
	}
	if err := s.commit(tx); err != nil {
		return domain.Session{}, err
	}
	return sess, nil
}

// ActiveOrLatestTurnID returns the session's currently active non-compaction
// turn ID, falling back to its most recent turn ID if all turns have settled.
func (s *Store) ActiveOrLatestTurnID(sessionID string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var id string
	if err := s.db.QueryRow(
		`SELECT id FROM turns WHERE session_id=? AND COALESCE(json_extract(body,'$.presentation'),'')<>'compaction' AND json_extract(body,'$.status') IN ('starting','running') ORDER BY rowid DESC LIMIT 1`,
		sessionID,
	).Scan(&id); err == nil && id != "" {
		return id
	}
	if err := s.db.QueryRow(
		`SELECT id FROM turns WHERE session_id=? AND COALESCE(json_extract(body,'$.presentation'),'')<>'compaction' ORDER BY rowid DESC LIMIT 1`,
		sessionID,
	).Scan(&id); err == nil {
		return id
	}
	return ""
}

// AppendStructuredItem persists a worker-owned structured item (e.g.
// delegation_group or delegation_batch_report) without touching user drafts.
// Updating an existing item ID preserves its persisted position/Order and TurnID
// so in-place updates never corrupt transcript ordering or force re-layout.
func (s *Store) AppendStructuredItem(sessionID string, item domain.Item) (domain.Item, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return domain.Item{}, err
	}
	defer tx.Rollback()
	if item.ID == "" {
		item.ID = domain.NewID()
	}
	var pos int64
	var existingBody []byte
	err = tx.QueryRow("SELECT position, body FROM items WHERE session_id=? AND id=?", sessionID, item.ID).Scan(&pos, &existingBody)
	if errors.Is(err, sql.ErrNoRows) {
		var maxPos int64
		if err := tx.QueryRow("SELECT COALESCE(MAX(position), 0) FROM items WHERE session_id=?", sessionID).Scan(&maxPos); err != nil {
			return domain.Item{}, err
		}
		pos = maxPos + 1
	} else if err != nil {
		return domain.Item{}, err
	} else if item.TurnID == "" && len(existingBody) > 0 {
		var prev domain.Item
		if unmarshalJSON(existingBody, &prev) == nil && prev.TurnID != "" {
			item.TurnID = prev.TurnID
		}
	}
	item.Order = pos
	item.Final = true
	if _, err := tx.Exec("INSERT OR REPLACE INTO items(session_id, id, position, body) VALUES(?, ?, ?, ?)", sessionID, item.ID, item.Order, blob(item)); err != nil {
		return domain.Item{}, err
	}
	if _, err := journal(tx, domain.Event{Type: "item.upsert", SessionID: sessionID, ItemID: item.ID, Item: &item}); err != nil {
		return domain.Item{}, err
	}
	if err := s.commit(tx); err != nil {
		return domain.Item{}, err
	}
	return item, nil
}

func hasActiveDelegatedChildren(q interface{ QueryRow(string, ...any) *sql.Row }, parentSessionID string) (bool, error) {
	var busy bool
	err := q.QueryRow(
		`SELECT EXISTS(SELECT 1 FROM delegated_children WHERE parent_session_id=? AND COALESCE(json_extract(body,'$.detached'),0)=0 AND json_extract(body,'$.state') IN ('starting','running','waiting','approval'))`,
		parentSessionID,
	).Scan(&busy)
	return busy, err
}

func (s *Store) HasActiveDelegatedChildren(parentSessionID string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return hasActiveDelegatedChildren(s.db, parentSessionID)
}

func (s *Store) CanClearDelegation(c domain.DelegatedChild) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.canClearDelegationLocked(c)
}

func (s *Store) canClearDelegationLocked(c domain.DelegatedChild) (bool, error) {
	if c.Remote {
		return false, nil
	}
	session, err := load[domain.Session](s.db.QueryRow("SELECT body FROM sessions WHERE id=?", c.SessionID))
	if err != nil {
		return false, err
	}
	if session.Status.BlocksCheckout() || session.Status.NeedsRecovery() || session.Goal.Active() || session.ExecutionGuard != "" || !session.Lineage.IsDelegated() || session.Lineage.ParentSessionID != c.ParentSessionID {
		return false, nil
	}
	if busy, e := hasActiveWork(s.db, c.SessionID); e != nil || busy {
		return false, e
	}
	var ready bool
	err = s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM delegated_children c WHERE c.id=? AND json_extract(c.body,'$.revision')=? AND COALESCE(json_extract(c.body,'$.detached'),0)=0 AND json_extract(c.body,'$.state') IN ('completed','stopped')
 AND NOT EXISTS(SELECT 1 FROM operations o WHERE o.session_id=c.child_session_id AND o.state IN ('accepted','dispatched','indeterminate'))
 AND NOT EXISTS(SELECT 1 FROM requests r WHERE r.session_id=c.child_session_id AND json_extract(r.body,'$.state') IN ('pending','submitting'))
 AND NOT EXISTS(SELECT 1 FROM queues q WHERE q.session_id=c.child_session_id AND json_array_length(q.body,'$.items')>0)
 AND NOT EXISTS(SELECT 1 FROM delegation_watches w WHERE w.child_device_id=c.child_device_id AND w.child_session_id=c.child_session_id AND (w.state IN ('watching','interim') OR json_extract(w.body,'$.delivery') IN ('pending','claimed')))
 AND NOT EXISTS(SELECT 1 FROM delegated_children d WHERE d.parent_session_id=c.child_session_id AND COALESCE(json_extract(d.body,'$.detached'),0)=0 AND json_extract(d.body,'$.state') IN ('starting','running','waiting','approval','unknown')))`, c.ID, c.Revision).Scan(&ready)
	return ready, err
}

// Revalidate under the writer lock after any worktree operation. A new
// follow-up or detach must never be archived by a stale clear request.
func (s *Store) ClearFinishedDelegation(child domain.DelegatedChild) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	ready, err := s.canClearDelegationLocked(child)
	if err != nil {
		return err
	}
	if !ready {
		return errors.New("子任务未结算或状态已变化")
	}
	session, err := load[domain.Session](s.db.QueryRow("SELECT body FROM sessions WHERE id=?", child.SessionID))
	if err != nil {
		return err
	}
	if _, err = s.setSessionArchivedLocked(session.ID, session.Revision, true); err != nil {
		return err
	}
	return s.removeDelegatedChildLocked(child.ID)
}

func (s *Store) RemoveDelegatedChild(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.removeDelegatedChildLocked(id)
}
func (s *Store) removeDelegatedChildLocked(id string) error {
	ch, err := load[domain.DelegatedChild](s.db.QueryRow("SELECT body FROM delegated_children WHERE id=?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec("DELETE FROM delegation_results WHERE child_id=?", id); err != nil {
		return err
	}
	if _, err := tx.Exec("DELETE FROM delegated_children WHERE id=?", id); err != nil {
		return err
	}
	if err := disposeDelegation(tx, ch.ParentSessionID, ch.SessionID); err != nil {
		return err
	}
	if err := s.refreshDelegationParent(tx, ch.ParentSessionID); err != nil {
		return err
	}
	ch.Cleared = true
	ch.Revision++
	if _, err := journal(tx, domain.Event{Type: "delegation.child", SessionID: ch.ParentSessionID, DelegatedChild: &ch}); err != nil {
		return err
	}
	return s.commit(tx)
}

func unmarshalJSON(raw []byte, dst any) error {
	return json.Unmarshal(raw, dst)
}

// FollowupMessage is scoped to the recipient's own accepted history. A caller
// cannot select a different session, a future queue entry or a deleted input.
func (s *Store) FollowupMessage(session, ref string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var text string
	err := s.db.QueryRow(`SELECT json_extract(i.body,'$.text') FROM operations o
 JOIN items i ON i.session_id=o.session_id AND i.id='input:'||o.id
 WHERE o.session_id=? AND o.id=? AND o.state IN ('dispatched','confirmed')
 AND json_extract(i.body,'$.inputOrigin')=?`, session, ref, domain.InputFollowup).Scan(&text)
	if errors.Is(err, sql.ErrNoRows) {
		return "", errors.New("当前会话没有这条已交接消息")
	}
	return text, err
}

func publishDelegatedChild(tx *sql.Tx, child domain.DelegatedChild) error {
	if _, err := tx.Exec(
		"INSERT OR REPLACE INTO delegated_children(id, parent_session_id, child_session_id, child_device_id, body) VALUES(?, ?, ?, ?, ?)",
		child.ID, child.ParentSessionID, child.SessionID, child.DeviceID, blob(child),
	); err != nil {
		return err
	}
	if _, err := journal(tx, domain.Event{Type: "delegation.child", SessionID: child.ParentSessionID, DelegatedChild: &child}); err != nil {
		return err
	}
	return nil
}
