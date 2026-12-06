package store

import (
	"database/sql"
	"encoding/json"
	"time"

	"shioji/internal/domain"
)

const sessionInputDate = "json_extract(body,'$.sentAt')"
const sessionInputEpoch = "unixepoch(" + sessionInputDate + ",'subsec')"
const recordedSessionInput = historyPromptSQL + " AND " + sessionInputEpoch + " IS NOT NULL"
const latestSessionInputDate = `(SELECT ` + sessionInputDate + ` FROM items
	WHERE session_id=s.id AND ` + recordedSessionInput + `
	ORDER BY ` + sessionInputEpoch + ` DESC,position DESC LIMIT 1)`

// Legacy forks lack a creation date. Use the copied turn's recorded time and
// journal the metadata so already-synced clients can resume from their cursors.
func backfillForkActivityTimes(tx *sql.Tx) error {
	rows, err := tx.Query(`WITH boundaries AS (
		SELECT s.id, json_extract(t.body,'$.completedAt') AS completed, json_extract(t.body,'$.startedAt') AS started
		FROM sessions s JOIN turns t ON t.session_id=s.id AND t.id=json_extract(s.body,'$.forkedTurn')
		WHERE json_extract(s.body,'$.forkActivityAt') IS NULL AND json_extract(s.body,'$.forkedFrom')<>''
	), legacy AS (
		SELECT id, CASE WHEN unixepoch(completed,'subsec') IS NOT NULL THEN completed
			WHEN unixepoch(started,'subsec') IS NOT NULL THEN started END AS stamp FROM boundaries
	)
	UPDATE sessions SET body=json_set(body,'$.forkActivityAt',legacy.stamp)
	FROM legacy WHERE sessions.id=legacy.id AND legacy.stamp IS NOT NULL RETURNING body`)
	if err != nil {
		return err
	}
	defer rows.Close()
	var sessions []domain.Session
	for rows.Next() {
		var raw []byte
		var session domain.Session
		if err = rows.Scan(&raw); err != nil {
			return err
		}
		if err = json.Unmarshal(raw, &session); err != nil {
			return err
		}
		sessions = append(sessions, session)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	for _, session := range sessions {
		if _, err = journal(tx, domain.Event{Type: "session", SessionID: session.ID, Session: &session}); err != nil {
			return err
		}
	}
	return nil
}

// The session catalog includes dates from existing history, without reading
// message bodies or changing their journal positions.
func snapshotSessionInputTimesFrom(q interface {
	Query(string, ...any) (*sql.Rows, error)
}) (map[string]time.Time, error) {
	rows, err := q.Query("SELECT s.id, " + latestSessionInputDate + " FROM sessions AS s")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	dates := make(map[string]time.Time)
	for rows.Next() {
		var id string
		var stamp sql.NullString
		if err := rows.Scan(&id, &stamp); err != nil {
			return nil, err
		}
		if stamp.Valid {
			if value, err := time.Parse(time.RFC3339Nano, stamp.String); err == nil {
				dates[id] = value.UTC()
			}
		}
	}
	return dates, rows.Err()
}
