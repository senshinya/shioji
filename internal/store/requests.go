package store

import (
	"database/sql"
	"errors"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

// A request can refer only to work already accepted by this session and source
// execution context. Terminal request history remains readable after a stop.
func requestWork(q interface{ QueryRow(string, ...any) *sql.Row }, s domain.Session, r domain.PendingRequest) error {
	if r.WorkID == "" {
		return nil
	}
	w, err := load[domain.WorkActivity](q.QueryRow("SELECT body FROM works WHERE session_id=? AND id=?", s.ID, r.WorkID))
	if err != nil {
		return errors.New("请求来源不属于此会话")
	}
	if w.Kind != "agent" || w.TurnID != r.TurnID || w.OriginRef != "" && w.OriginRef != s.ThreadID {
		return errors.New("请求的执行来源已变化")
	}
	if r.State.AwaitingResolution() && (w.State == "stopped" || w.State == "failed" || w.State == "unknown") {
		return errors.New("请求来源已不可用")
	}
	return nil
}
func validateRequest(tx *sql.Tx, s domain.Session, e *domain.Event) error {
	r := e.Request
	r.AutoApproving = false
	if r.ID == "" || r.SessionID != "" && r.SessionID != s.ID {
		return errors.New("请求不属于此会话")
	}
	if err := requestWork(tx, s, *r); err != nil {
		return err
	}
	old, err := load[domain.PendingRequest](tx.QueryRow("SELECT body FROM requests WHERE session_id=? AND id=?", s.ID, r.ID))
	if errors.Is(err, sql.ErrNoRows) {
		// Claim only a new permission request. A failed delivery that returns
		// to pending must remain visible and must never trigger a retry loop.
		if e.Type == "request.open" && r.State == domain.RequestPending && s.AutoApprovalID != "" && s.ExecutionGuard == "" && !s.Archived && r.AlwaysAllowDecision() != "" {
			r.State, r.AutoApproving = domain.RequestSubmitting, true
		}
		return nil
	}
	if err != nil {
		return err
	}
	if old.WorkID != r.WorkID || old.TurnID != r.TurnID || old.ItemID != r.ItemID || old.Kind != r.Kind {
		return errors.New("请求来源不能更改")
	}
	if old.Revision > r.Revision || !old.State.AwaitingResolution() && r.State.AwaitingResolution() {
		return errors.New("请求状态已过期")
	}
	if old.AutoApproving {
		if e.Type == "request.resolve" {
			e.AutomaticallyApproved = true
		} else if r.State == domain.RequestSubmitting && r.AllowOnce != "" {
			r.AutoApproving = true
		}
	}
	return nil
}
func mirrorRequestWork(tx *sql.Tx, sid string, e *domain.Event, item domain.Item) error {
	if item.WorkID == "" {
		return nil
	}
	child := item
	observation := domain.Event{Type: "work.item", WorkID: item.WorkID, WorkItem: &child}
	if err := applyWork(tx, sid, &observation); err != nil {
		return err
	}
	e.WorkID, e.WorkItem = item.WorkID, &child
	return nil
}

// ValidateAnswer is checked at the serialized worker dispatch boundary. The
// adapter still validates its actual choices and native runtime request token.
func (s *Store) ValidateAnswer(sid string, a domain.Answer, automatic bool) (domain.Session, domain.PendingRequest, error) {
	var r domain.PendingRequest
	s.mu.Lock()
	defer s.mu.Unlock()
	session, err := load[domain.Session](s.db.QueryRow("SELECT body FROM sessions WHERE id=?", sid))
	if err != nil {
		return session, r, err
	}
	if session.ExecutionGuard != "" {
		return session, r, errors.New("执行状态尚待核对，暂不能提交回答")
	}
	r, err = load[domain.PendingRequest](s.db.QueryRow("SELECT body FROM requests WHERE session_id=? AND id=?", sid, a.RequestID))
	if err != nil {
		return session, r, errors.New("请求不属于此会话")
	}
	claimed := automatic && r.AutoApproving && r.State == domain.RequestSubmitting
	if r.Revision != a.Revision || (r.State != domain.RequestPending && !claimed) {
		return session, r, errors.New("请求已提交或已失效")
	}
	return session, r, requestWork(s.db, session, r)
}

// EnableAutoApproval snapshots concurrent prompts under the same lock as the
// grant. Later prompts are claimed by validateRequest on first publication.
func (s *Store) EnableAutoApproval(expected domain.Session, answered string) (string, []domain.PendingRequest, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	session, err := load[domain.Session](s.db.QueryRow("SELECT body FROM sessions WHERE id=?", expected.ID))
	if err != nil {
		return "", nil, err
	}
	if session.ThreadID != expected.ThreadID || session.HarnessID != expected.HarnessID || session.Config.Permission != expected.Config.Permission ||
		session.AutoApprovalID != "" || session.ExecutionGuard != "" || session.Archived {
		return "", nil, errors.New("会话权限已变化，请重新选择")
	}
	requests, err := rowsOf[domain.PendingRequest](s.db, "SELECT body FROM requests WHERE session_id=? AND id<>? AND json_extract(body,'$.state')='pending'", session.ID, answered)
	if err != nil {
		return "", nil, err
	}
	session.AutoApprovalID = domain.NewID()
	session.Revision++
	_, err = s.saveSessionMetadataLocked(session)
	return session.AutoApprovalID, requests, err
}

func (s *Store) DisableAutoApproval(in protocol.DisableAutoApprovalInput) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	session, err := load[domain.Session](s.db.QueryRow("SELECT body FROM sessions WHERE id=?", in.SessionID))
	if err != nil {
		return err
	}
	if in.GrantID == "" || session.AutoApprovalID != in.GrantID || session.ThreadID != in.ThreadID {
		return errors.New("会话权限已变化，请重新选择")
	}
	session.AutoApprovalID = ""
	session.Revision++
	_, err = s.saveSessionMetadataLocked(session)
	return err
}

func (s *Store) RestoreAutoApprovalPrompt(id, request string, revision int64, uncertain bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, err := load[domain.PendingRequest](s.db.QueryRow("SELECT body FROM requests WHERE session_id=? AND id=?", id, request))
	if err != nil || r.Revision != revision || !r.AutoApproving {
		return err
	}
	r.AllowOnce = ""
	if uncertain {
		r.Notice = "自动审批的送达结果尚待确认，不会自动重试。"
	} else {
		r.State = domain.RequestPending
		r.Notice = "自动审批未送达，请手动处理。"
	}
	_, err = s.applyLocked(id, domain.Event{Type: "request.open", Request: &r})
	return err
}
