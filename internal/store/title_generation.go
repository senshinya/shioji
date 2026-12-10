package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"shioji/internal/domain"
	"strings"
	"unicode/utf8"
)

// TitleJob captures an immutable input and the title revision at acceptance.
type TitleJob struct {
	Session    domain.Session
	Prompt     string
	InputID    string
	Regenerate bool `json:"regenerate,omitempty"`
}

type titleJobState string

const (
	titlePending   titleJobState = "pending"
	titleRunning   titleJobState = "running"
	titleCompleted titleJobState = "completed"
	titleFailed    titleJobState = "failed"
)

func (s *Store) ClaimTitleGeneration() (TitleJob, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	job, err := load[TitleJob](s.db.QueryRow(`SELECT body FROM title_jobs j WHERE state=? AND NOT EXISTS(
 SELECT 1 FROM worker_maintenance m,json_each(m.body,'$.targets') t
 WHERE json_extract(m.body,'$.phase') IN ('stopping','needsForce','waitingIdle','updating')
 AND json_extract(t.value,'$.target.sessionId')=j.session_id) ORDER BY rowid LIMIT 1`, titlePending))
	if err != nil {
		return job, err
	}
	_, err = s.db.Exec("UPDATE title_jobs SET state=? WHERE session_id=? AND state=?", titleRunning, job.Session.ID, titlePending)
	return job, err
}

// FinishTitleGeneration changes metadata only. The captured input and revision
// prevent a late answer from renaming a revised conversation or a user title.
func (s *Store) FinishTitleGeneration(job TitleJob, title string, failure ...string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	title = strings.TrimSpace(title)
	if !utf8.ValidString(title) || utf8.RuneCountInString(title) > 80 || strings.ContainsAny(title, "\n\r\x00") {
		title = ""
	}
	errMsg := ""
	if len(failure) > 0 {
		errMsg = strings.TrimSpace(failure[0])
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var state titleJobState
	if err = tx.QueryRow("SELECT state FROM title_jobs WHERE session_id=?", job.Session.ID).Scan(&state); err != nil {
		return err
	}
	if state != titleRunning {
		return nil
	}
	current, err := load[TitleJob](tx.QueryRow("SELECT body FROM title_jobs WHERE session_id=?", job.Session.ID))
	if err != nil {
		return err
	}
	if current.InputID != job.InputID || current.Session.TitleRevision != job.Session.TitleRevision {
		return nil
	}
	state = titleCompleted
	if title == "" {
		state = titleFailed
	}
	if _, err = tx.Exec("UPDATE title_jobs SET state=? WHERE session_id=?", state, job.Session.ID); err != nil {
		return err
	}
	session, err := load[domain.Session](tx.QueryRow("SELECT body FROM sessions WHERE id=?", job.Session.ID))
	if err != nil {
		return err
	}
	item, inputErr := load[domain.Item](tx.QueryRow("SELECT body FROM items WHERE session_id=? AND id=?", session.ID, job.InputID))
	if inputErr != nil && !errors.Is(inputErr, sql.ErrNoRows) {
		return inputErr
	}
	sameRevision := session.TitleRevision == job.Session.TitleRevision
	canApply := title != "" && sameRevision && inputErr == nil
	if !job.Regenerate {
		canApply = canApply && item.Text == job.Prompt && !session.TitleOverride && session.SourceTitle == ""
	}
	if canApply {
		session.Title, session.SourceTitle = title, title
		session.TitleOverride = false
		session.TitleGenerating = false
		session.TitleError = ""
		session.TitleRevision++
		if _, err = tx.Exec("UPDATE sessions SET body=? WHERE id=?", blob(session), session.ID); err != nil {
			return err
		}
		if _, err = journal(tx, domain.Event{Type: "session.title", SessionID: session.ID, Session: &session, Text: title}); err != nil {
			return err
		}
	} else if job.Regenerate && sameRevision {
		session.TitleGenerating = false
		if errMsg == "" {
			errMsg = "未能生成新的会话标题，请稍后重试"
		}
		session.TitleError = errMsg
		session.TitleRevision++
		if _, err = tx.Exec("UPDATE sessions SET body=? WHERE id=?", blob(session), session.ID); err != nil {
			return err
		}
		if _, err = journal(tx, domain.Event{Type: "session.updated", SessionID: session.ID, Session: &session}); err != nil {
			return err
		}
	}
	return s.commit(tx)
}

// QueueTitleRegeneration schedules an asynchronous AI title regeneration for an
// existing non-archived session without erasing its current title while pending.
func (s *Store) QueueTitleRegeneration(sessionID string, revision int64) (domain.Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return domain.Session{}, err
	}
	defer tx.Rollback()
	session, err := load[domain.Session](tx.QueryRow("SELECT body FROM sessions WHERE id=?", sessionID))
	if err != nil {
		return domain.Session{}, err
	}
	if session.Archived {
		return domain.Session{}, errors.New("已归档会话不能重新生成标题")
	}
	workspace, err := load[domain.Workspace](tx.QueryRow("SELECT body FROM workspaces WHERE id=?", session.WorkspaceID))
	if err != nil {
		return domain.Session{}, err
	}
	if workspace.Archived {
		return domain.Session{}, errors.New("已归档工作区中的会话不能重新生成标题")
	}
	if revision != 0 && session.TitleRevision != revision {
		return domain.Session{}, errors.New("会话名称已更新，请刷新后重试")
	}
	rows, err := tx.Query("SELECT body FROM items WHERE session_id=? ORDER BY rowid ASC", sessionID)
	if err != nil {
		return domain.Session{}, err
	}
	var sourceItem domain.Item
	var userTexts []string
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			rows.Close()
			return domain.Session{}, err
		}
		var it domain.Item
		if err := json.Unmarshal(raw, &it); err != nil {
			continue
		}
		if it.Kind == "user" && strings.TrimSpace(it.Text) != "" {
			if len(userTexts) == 0 {
				sourceItem = it
			}
			userTexts = append(userTexts, strings.TrimSpace(it.Text))
		}
	}
	rows.Close()
	if len(userTexts) == 0 {
		return domain.Session{}, errors.New("当前会话暂无可用于生成标题的对话内容")
	}
	prompt := buildRegenerationPrompt(userTexts)
	session.TitleGenerating = true
	session.TitleError = ""
	session.TitleRevision++
	if _, err = tx.Exec("UPDATE sessions SET body=? WHERE id=?", blob(session), session.ID); err != nil {
		return domain.Session{}, err
	}
	job := TitleJob{
		Session:    session,
		Prompt:     prompt,
		InputID:    sourceItem.ID,
		Regenerate: true,
	}
	if _, err = tx.Exec(`INSERT INTO title_jobs(session_id,state,body) VALUES(?,?,?)
		ON CONFLICT(session_id) DO UPDATE SET state=excluded.state, body=excluded.body`,
		session.ID, titlePending, blob(job)); err != nil {
		return domain.Session{}, err
	}
	if _, err = journal(tx, domain.Event{Type: "session.updated", SessionID: session.ID, Session: &session}); err != nil {
		return domain.Session{}, err
	}
	return session, s.commit(tx)
}

func buildRegenerationPrompt(userTexts []string) string {
	if len(userTexts) == 1 {
		return userTexts[0]
	}
	const maxRunes = 3500
	// Always keep the opening message and fill remaining budget with the most
	// recent user messages so multi-turn sessions reflect what the work became.
	first := userTexts[0]
	rest := userTexts[1:]
	var tail []string
	used := utf8.RuneCountInString(first)
	for i := len(rest) - 1; i >= 0; i-- {
		t := rest[i]
		n := utf8.RuneCountInString(t) + 1
		if used+n > maxRunes {
			if len(tail) == 0 {
				avail := maxRunes - used - 1
				if avail > 20 {
					r := []rune(t)
					tail = append(tail, string(r[:avail]))
				}
			}
			break
		}
		tail = append(tail, t)
		used += n
	}
	parts := make([]string, 0, 1+len(tail))
	parts = append(parts, first)
	for i := len(tail) - 1; i >= 0; i-- {
		parts = append(parts, tail[i])
	}
	return strings.Join(parts, "\n")
}
