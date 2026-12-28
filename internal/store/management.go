package store

import (
	"database/sql"
	"errors"
	"shioji/internal/domain"
	"strings"
	"time"
	"unicode/utf8"
)

func (s *Store) Workspace(id string) (domain.Workspace, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return load[domain.Workspace](s.db.QueryRow("SELECT body FROM workspaces WHERE id=?", id))
}

// SessionRecord reads ownership/configuration without materializing transcript,
// work roster, requests or queue data needed only by a conversation view.
func (s *Store) SessionRecord(id string) (domain.Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return load[domain.Session](s.db.QueryRow("SELECT body FROM sessions WHERE id=?", id))
}

// SessionRecords returns session metadata without the operation, request
// and input history queries of a full device snapshot.
func (s *Store) SessionRecords() ([]domain.Session, error) {
	const query = "SELECT body FROM sessions ORDER BY rowid"
	if s.readDB != nil {
		return rowsOf[domain.Session](s.readDB, query)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return rowsOf[domain.Session](s.db, query)
}

func (s *Store) SetSessionPermission(id, thread, previous, permission string, leavePlan bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	session, err := load[domain.Session](s.db.QueryRow("SELECT body FROM sessions WHERE id=?", id))
	if err != nil {
		return err
	}
	if session.ThreadID != thread || session.Config.Permission != previous {
		return errors.New("会话权限已变化，请重新选择")
	}
	workspace, err := load[domain.Workspace](s.db.QueryRow("SELECT body FROM workspaces WHERE id=?", session.WorkspaceID))
	if err != nil {
		return err
	}
	if session.Archived || workspace.Archived || session.ExecutionGuard != "" || session.Status == domain.ExecutionUnknown {
		return errors.New("当前会话无法更改权限")
	}
	session.AutoApprovalID = ""
	session.Config.Permission = permission
	if leavePlan {
		session.Config.Plan = false
	}
	session.Revision++
	_, err = s.saveSessionMetadataLocked(session)
	return err
}

func (s *Store) RenameSession(id, title string, revision int64, useSource bool) (domain.Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	session, err := load[domain.Session](s.db.QueryRow("SELECT body FROM sessions WHERE id=?", id))
	if err != nil {
		return session, err
	}
	if session.TitleRevision != revision {
		return session, errors.New("会话已改变，请重新载入后再试")
	}
	if useSource {
		if session.SourceTitle == "" {
			return session, errors.New("Agent 尚未提供会话名称")
		}
		title = session.SourceTitle
	}
	title = strings.TrimSpace(strings.NewReplacer("\r", " ", "\n", " ").Replace(title))
	if !utf8.ValidString(title) || title == "" || len(title) > 4096 {
		return session, errors.New("请输入有效的会话名称（最多 4096 字节）")
	}
	session.Title, session.TitleOverride = title, !useSource
	session.TitleGenerating = false
	session.TitleError = ""
	session.TitleRevision++
	session.Revision++
	return s.saveSessionMetadataLocked(session)
}
func (s *Store) saveSessionMetadataLocked(session domain.Session, retirements ...RuntimeRetirement) (domain.Session, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return session, err
	}
	defer tx.Rollback()
	if _, err = tx.Exec("UPDATE sessions SET body=? WHERE id=?", blob(session), session.ID); err != nil {
		return session, err
	}
	for _, retirement := range retirements {
		if retirement.Reason == "archive" {
			if err = pauseArchiveQueue(tx, retirement.SessionID); err != nil {
				return session, err
			}
		}
		if err = putRuntimeRetirement(tx, retirement); err != nil {
			return session, err
		}
	}
	if _, err = journal(tx, domain.Event{Type: "session", SessionID: session.ID, Session: &session}); err != nil {
		return session, err
	}
	return session, s.commit(tx)
}

func (s *Store) SetSessionArchived(id string, revision int64, archived bool, generation ...string) (domain.Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.setSessionArchivedLocked(id, revision, archived, generation...)
}
func (s *Store) setSessionArchivedLocked(id string, revision int64, archived bool, generation ...string) (domain.Session, error) {
	session, err := load[domain.Session](s.db.QueryRow("SELECT body FROM sessions WHERE id=?", id))
	if err != nil {
		return session, err
	}
	if session.Revision != revision {
		return session, errors.New("会话已改变，请重新载入后再试")
	}
	if session.Archived == archived {
		return session, nil
	}
	if !archived {
		w, e := load[domain.Workspace](s.db.QueryRow("SELECT body FROM workspaces WHERE id=?", session.WorkspaceID))
		if e != nil {
			return session, e
		}
		if w.Archived {
			return session, errors.New("请先恢复所属工作区")
		}
	}
	session.Archived = archived
	session.ArchivedAt = nil
	if archived {
		now := time.Now().UTC()
		session.ArchivedAt = &now
		withdrawReplyCompletion(&session)
		if session.Recovery != nil {
			session.Recovery.AutoContinueTurn = ""
		}
	}
	session.Revision++
	if archived {
		gen := ""
		if len(generation) > 0 {
			gen = generation[0]
		}
		return s.saveSessionMetadataLocked(session, RuntimeRetirement{SessionID: id, Generation: gen, Revision: session.Revision, Reason: "archive"})
	}
	return s.saveSessionMetadataLocked(session)
}
func (s *Store) SetWorkspaceArchived(id string, revision int64, archived bool, generations ...map[string]string) (domain.Workspace, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	w, err := load[domain.Workspace](s.db.QueryRow("SELECT body FROM workspaces WHERE id=?", id))
	if err != nil {
		return w, err
	}
	if w.Revision != revision {
		return w, errors.New("工作区已改变，请重新载入后再试")
	}
	if w.Archived == archived {
		return w, nil
	}
	var sessions []domain.Session
	if archived {
		var e error
		sessions, e = rowsOf[domain.Session](s.db, "SELECT body FROM sessions WHERE json_extract(body,'$.workspaceId')=?", id)
		if e != nil {
			return w, e
		}
	}
	w.Archived = archived
	w.ArchivedAt = nil
	if archived {
		now := time.Now().UTC()
		w.ArchivedAt = &now
	}
	w.Revision++
	tx, err := s.db.Begin()
	if err != nil {
		return w, err
	}
	defer tx.Rollback()
	if _, err = tx.Exec("UPDATE workspaces SET body=? WHERE id=?", blob(w), id); err != nil {
		return w, err
	}
	if archived {
		for _, session := range sessions {
			waitingCompletion := session.Completion != nil && session.Completion.Pending
			waitingContinuation := session.Recovery != nil && session.Recovery.AutoContinueTurn != ""
			if waitingCompletion {
				withdrawReplyCompletion(&session)
			}
			if waitingContinuation {
				session.Recovery.AutoContinueTurn = ""
			}
			if waitingCompletion || waitingContinuation {
				if err = saveCompletionSession(tx, &session); err != nil {
					return w, err
				}
			}
			gen := ""
			if len(generations) > 0 {
				gen = generations[0][session.ID]
			}
			if err = pauseArchiveQueue(tx, session.ID); err != nil {
				return w, err
			}
			if err = putRuntimeRetirement(tx, RuntimeRetirement{SessionID: session.ID, Generation: gen, Revision: w.Revision, Reason: "archive"}); err != nil {
				return w, err
			}
		}
	}
	if _, err = journal(tx, domain.Event{Type: "workspace", Workspace: &w}); err != nil {
		return w, err
	}
	return w, s.commit(tx)
}

func pauseArchiveQueue(tx *sql.Tx, id string) error {
	q, err := load[domain.QueueState](tx.QueryRow("SELECT body FROM queues WHERE session_id=?", id))
	if errors.Is(err, sql.ErrNoRows) {
		q, err = domain.QueueState{SessionID: id}, nil
	}
	if err != nil {
		return err
	}
	// Archive and BeginInputHandoff share the store transaction boundary.
	// Withdraw only live results that have not reached the runtime.
	var revoked []domain.Operation
	for i, item := range q.Items {
		if item.State != domain.QueueItemDispatching || !domain.IsOrchestrationWakeupQueueItem(item) {
			continue
		}
		op, err := operation(tx, item.Input.OperationID)
		if err != nil {
			return err
		}
		if op.State == domain.OperationAccepted && domain.IsDelegationSteer(op) {
			q.Items[i].State = domain.QueueItemWaiting
			revoked = append(revoked, op)
		}
	}
	before := len(q.Items)
	if err = stopDelegationDelivery(tx, &q); err != nil {
		return err
	}
	if q.Paused && before == len(q.Items) {
		return nil
	}
	q.Paused, q.Reason = true, "archived"
	q.Revision++
	if err = putQueue(tx, q); err != nil {
		return err
	}
	for _, op := range revoked {
		if err = setOperation(tx, op, domain.OperationRejected, "会话已归档，汇报未发送"); err != nil {
			return err
		}
	}
	return nil
}

// SessionExecution reads the admission guards together under the writer lock.
// It never materializes transcript bodies, plans, or resolved requests.
func (s *Store) SessionExecution(id string) (d domain.SessionDetail, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d.Session, err = load[domain.Session](s.db.QueryRow("SELECT body FROM sessions WHERE id=?", id))
	if err != nil {
		return
	}
	d.Requests, err = rowsOf[domain.PendingRequest](s.db, "SELECT body FROM requests WHERE session_id=? AND json_extract(body,'$.state') IN ('pending','submitting') ORDER BY rowid", id)
	if err != nil {
		return
	}
	d.Turns, err = rowsOf[domain.Turn](s.db, "SELECT body FROM turns WHERE session_id=? AND json_extract(body,'$.status') IN ('starting','running') ORDER BY rowid", id)
	return
}

// SessionResume pairs the authoritative session with the same bounded roster
// used to restore work after the harness reconnects.
func (s *Store) SessionResume(id string) (d domain.SessionDetail, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d.Session, err = load[domain.Session](s.db.QueryRow("SELECT body FROM sessions WHERE id=?", id))
	if err != nil {
		return
	}
	d.Works, err = rowsOf[domain.WorkActivity](s.db, workRosterSQL, id)
	d.Works, d.WorksTruncated = domain.LimitWorkRoster(d.Works)
	return
}
