package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"shioji/internal/domain"
	"strings"
	"unicode/utf8"
)

const (
	ftsPopulatedVersion    = 3
	ftsSyncBackfillLimit   = 500
	ftsBackfillBatchSize   = 200
	searchableItemKindCond = `COALESCE(json_extract(body,'$.kind'),'') IN ('user','assistant') AND json_extract(body,'$.planProposal') IS NULL AND COALESCE(json_extract(body,'$.presentation'),'') != 'hook-context'`
	ftsIndexableItemCond   = searchableItemKindCond + ` AND COALESCE(json_extract(body,'$.text'),'') != '' AND (COALESCE(json_extract(body,'$.final'),0) = 1 OR COALESCE(json_extract(body,'$.kind'),'') = 'user')`
	ftsNonFinalItemCond    = `COALESCE(json_extract(body,'$.kind'),'') = 'assistant' AND json_extract(body,'$.planProposal') IS NULL AND COALESCE(json_extract(body,'$.presentation'),'') != 'hook-context' AND COALESCE(json_extract(body,'$.final'),0) = 0 AND COALESCE(json_extract(body,'$.text'),'') != ''`
)

func ensureItemsFTS(db *sql.DB) (ready bool, needBackfill bool) {
	tx, err := db.Begin()
	if err != nil {
		return false, false
	}
	const ftsDDL = `
CREATE TABLE IF NOT EXISTS items_fts_map (
	fts_id INTEGER PRIMARY KEY AUTOINCREMENT,
	session_id TEXT NOT NULL,
	item_id TEXT NOT NULL,
	UNIQUE(session_id, item_id)
);
CREATE TABLE IF NOT EXISTS items_fts_meta (
	id INTEGER PRIMARY KEY CHECK(id=1),
	populated INTEGER NOT NULL DEFAULT 0
);
CREATE VIRTUAL TABLE IF NOT EXISTS items_fts USING fts5(
	session_id UNINDEXED,
	item_id UNINDEXED,
	text,
	tokenize='trigram'
);
DROP INDEX IF EXISTS items_nonfinal_search;
CREATE INDEX IF NOT EXISTS items_nonfinal_search_v3 ON items(session_id, id) WHERE ` + ftsNonFinalItemCond + `;
DROP TRIGGER IF EXISTS items_fts_ai;
DROP TRIGGER IF EXISTS items_fts_ad;
DROP TRIGGER IF EXISTS items_fts_au;
CREATE TRIGGER items_fts_ai AFTER INSERT ON items
WHEN COALESCE(json_extract(NEW.body,'$.kind'),'') IN ('user','assistant')
 AND json_extract(NEW.body,'$.planProposal') IS NULL
 AND COALESCE(json_extract(NEW.body,'$.presentation'),'') != 'hook-context'
 AND COALESCE(json_extract(NEW.body,'$.text'),'') != ''
 AND (COALESCE(json_extract(NEW.body,'$.final'),0) = 1 OR COALESCE(json_extract(NEW.body,'$.kind'),'') = 'user')
BEGIN
	DELETE FROM items_fts WHERE rowid = (SELECT fts_id FROM items_fts_map WHERE session_id = NEW.session_id AND item_id = NEW.id);
	INSERT INTO items_fts_map(session_id, item_id)
	SELECT NEW.session_id, NEW.id
	WHERE NOT EXISTS(SELECT 1 FROM items_fts_map WHERE session_id = NEW.session_id AND item_id = NEW.id);
	INSERT INTO items_fts(rowid, session_id, item_id, text)
	SELECT fts_id, NEW.session_id, NEW.id, json_extract(NEW.body,'$.text')
	FROM items_fts_map WHERE session_id = NEW.session_id AND item_id = NEW.id;
END;
CREATE TRIGGER items_fts_ad AFTER DELETE ON items
BEGIN
	DELETE FROM items_fts WHERE rowid = (SELECT fts_id FROM items_fts_map WHERE session_id = OLD.session_id AND item_id = OLD.id);
	DELETE FROM items_fts_map WHERE session_id = OLD.session_id AND item_id = OLD.id;
END;
CREATE TRIGGER items_fts_au AFTER UPDATE ON items
WHEN (COALESCE(json_extract(NEW.body,'$.kind'),'') IN ('user','assistant')
   OR COALESCE(json_extract(OLD.body,'$.kind'),'') IN ('user','assistant'))
 AND (COALESCE(json_extract(NEW.body,'$.final'),0) = 1 OR COALESCE(json_extract(NEW.body,'$.kind'),'') = 'user'
   OR COALESCE(json_extract(OLD.body,'$.final'),0) = 1 OR COALESCE(json_extract(OLD.body,'$.kind'),'') = 'user')
 AND (COALESCE(json_extract(OLD.body,'$.kind'),'') != COALESCE(json_extract(NEW.body,'$.kind'),'')
   OR COALESCE(json_extract(OLD.body,'$.final'),0) != COALESCE(json_extract(NEW.body,'$.final'),0)
   OR COALESCE(json_extract(OLD.body,'$.text'),'') != COALESCE(json_extract(NEW.body,'$.text'),'')
   OR (json_extract(OLD.body,'$.planProposal') IS NULL) != (json_extract(NEW.body,'$.planProposal') IS NULL)
   OR COALESCE(json_extract(OLD.body,'$.presentation'),'') != COALESCE(json_extract(NEW.body,'$.presentation'),''))
BEGIN
	DELETE FROM items_fts WHERE rowid = (SELECT fts_id FROM items_fts_map WHERE session_id = OLD.session_id AND item_id = OLD.id);
	INSERT INTO items_fts_map(session_id, item_id)
	SELECT NEW.session_id, NEW.id
	WHERE COALESCE(json_extract(NEW.body,'$.kind'),'') IN ('user','assistant')
	  AND json_extract(NEW.body,'$.planProposal') IS NULL
	  AND COALESCE(json_extract(NEW.body,'$.presentation'),'') != 'hook-context'
	  AND COALESCE(json_extract(NEW.body,'$.text'),'') != ''
	  AND (COALESCE(json_extract(NEW.body,'$.final'),0) = 1 OR COALESCE(json_extract(NEW.body,'$.kind'),'') = 'user')
	  AND NOT EXISTS(SELECT 1 FROM items_fts_map WHERE session_id = NEW.session_id AND item_id = NEW.id);
	INSERT INTO items_fts(rowid, session_id, item_id, text)
	SELECT fts_id, NEW.session_id, NEW.id, json_extract(NEW.body,'$.text')
	FROM items_fts_map
	WHERE session_id = NEW.session_id AND item_id = NEW.id
	  AND COALESCE(json_extract(NEW.body,'$.kind'),'') IN ('user','assistant')
	  AND json_extract(NEW.body,'$.planProposal') IS NULL
	  AND COALESCE(json_extract(NEW.body,'$.presentation'),'') != 'hook-context'
	  AND COALESCE(json_extract(NEW.body,'$.text'),'') != ''
	  AND (COALESCE(json_extract(NEW.body,'$.final'),0) = 1 OR COALESCE(json_extract(NEW.body,'$.kind'),'') = 'user');
	DELETE FROM items_fts_map
	WHERE session_id = NEW.session_id AND item_id = NEW.id
	  AND (COALESCE(json_extract(NEW.body,'$.kind'),'') NOT IN ('user','assistant')
	    OR json_extract(NEW.body,'$.planProposal') IS NOT NULL
	    OR COALESCE(json_extract(NEW.body,'$.presentation'),'') = 'hook-context'
	    OR COALESCE(json_extract(NEW.body,'$.text'),'') = ''
	    OR (COALESCE(json_extract(NEW.body,'$.final'),0) != 1 AND COALESCE(json_extract(NEW.body,'$.kind'),'') != 'user'));
END;
INSERT OR IGNORE INTO items_fts_meta(id, populated) VALUES(1, 0);`
	if _, err = tx.Exec(ftsDDL); err != nil {
		tx.Rollback()
		return false, false
	}
	var populated int
	if err = tx.QueryRow("SELECT populated FROM items_fts_meta WHERE id=1").Scan(&populated); err != nil {
		tx.Rollback()
		return false, false
	}
	if populated >= ftsPopulatedVersion {
		if err = tx.Commit(); err != nil {
			return false, false
		}
		return true, false
	}
	var totalItems int
	if err = tx.QueryRow("SELECT COUNT(*) FROM items WHERE " + ftsIndexableItemCond).Scan(&totalItems); err != nil {
		tx.Rollback()
		return false, false
	}
	if totalItems <= ftsSyncBackfillLimit {
		const backfillSQL = `
DELETE FROM items_fts;
DELETE FROM items_fts_map;
INSERT INTO items_fts_map(session_id, item_id)
SELECT session_id, id FROM items
WHERE ` + ftsIndexableItemCond + `;
INSERT INTO items_fts(rowid, session_id, item_id, text)
SELECT m.fts_id, i.session_id, i.id, json_extract(i.body,'$.text')
FROM items i
JOIN items_fts_map m ON m.session_id = i.session_id AND m.item_id = i.id;
UPDATE items_fts_meta SET populated = ? WHERE id = 1;`
		if _, err = tx.Exec(backfillSQL, ftsPopulatedVersion); err != nil {
			tx.Rollback()
			return false, false
		}
		if err = tx.Commit(); err != nil {
			return false, false
		}
		return true, false
	}
	if _, err = tx.Exec(`DELETE FROM items_fts; DELETE FROM items_fts_map; UPDATE items_fts_meta SET populated = 0 WHERE id = 1;`); err != nil {
		tx.Rollback()
		return false, false
	}
	if err = tx.Commit(); err != nil {
		return false, false
	}
	return false, true
}

func (s *Store) startFTSBackfill() {
	s.bgWG.Add(1)
	go func() {
		defer s.bgWG.Done()
		var lastRowID int64
		for {
			select {
			case <-s.bgStop:
				return
			default:
			}
			done, nextRowID, err := s.backfillFTSBatch(lastRowID)
			if err != nil {
				return
			}
			lastRowID = nextRowID
			if done {
				s.ftsReady.Store(true)
				return
			}
		}
	}()
}

func (s *Store) backfillFTSBatch(afterRowID int64) (done bool, nextRowID int64, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	select {
	case <-s.bgStop:
		return false, afterRowID, context.Canceled
	default:
	}
	tx, err := s.db.Begin()
	if err != nil {
		return false, afterRowID, err
	}
	defer tx.Rollback()
	rows, err := tx.Query(`SELECT rowid, session_id, id, json_extract(body,'$.text') FROM items WHERE rowid > ? AND `+ftsIndexableItemCond+` ORDER BY rowid LIMIT ?`, afterRowID, ftsBackfillBatchSize)
	if err != nil {
		return false, afterRowID, err
	}
	type batchRow struct {
		rowid     int64
		sessionID string
		itemID    string
		text      string
	}
	var batch []batchRow
	for rows.Next() {
		var r batchRow
		if err = rows.Scan(&r.rowid, &r.sessionID, &r.itemID, &r.text); err != nil {
			rows.Close()
			return false, afterRowID, err
		}
		batch = append(batch, r)
	}
	if err = rows.Close(); err != nil {
		return false, afterRowID, err
	}
	if err = rows.Err(); err != nil {
		return false, afterRowID, err
	}
	for _, r := range batch {
		if _, err = tx.Exec(`DELETE FROM items_fts WHERE rowid = (SELECT fts_id FROM items_fts_map WHERE session_id = ? AND item_id = ?)`, r.sessionID, r.itemID); err != nil {
			return false, afterRowID, err
		}
		if _, err = tx.Exec(`INSERT INTO items_fts_map(session_id, item_id) SELECT ?, ? WHERE NOT EXISTS(SELECT 1 FROM items_fts_map WHERE session_id = ? AND item_id = ?)`, r.sessionID, r.itemID, r.sessionID, r.itemID); err != nil {
			return false, afterRowID, err
		}
		if _, err = tx.Exec(`INSERT INTO items_fts(rowid, session_id, item_id, text) SELECT fts_id, ?, ?, ? FROM items_fts_map WHERE session_id = ? AND item_id = ?`, r.sessionID, r.itemID, r.text, r.sessionID, r.itemID); err != nil {
			return false, afterRowID, err
		}
		nextRowID = r.rowid
	}
	if len(batch) < ftsBackfillBatchSize {
		if _, err = tx.Exec(`UPDATE items_fts_meta SET populated = ? WHERE id = 1`, ftsPopulatedVersion); err != nil {
			return false, afterRowID, err
		}
		done = true
	}
	if err = tx.Commit(); err != nil {
		return false, afterRowID, err
	}
	return done, nextRowID, nil
}

func fts5LiteralPhrase(query string) string {
	return `"` + strings.ReplaceAll(query, `"`, `""`) + `"`
}

func (s *Store) Search(query string) ([]domain.SearchResult, error) {
	if !utf8.ValidString(query) || len(query) > 256 {
		return nil, errors.New("search query exceeds 256 bytes")
	}
	query = strings.TrimSpace(query)
	var rows *sql.Rows
	var err error
	const searchableItemAliasCond = `COALESCE(json_extract(i.body,'$.kind'),'') IN ('user','assistant') AND json_extract(i.body,'$.planProposal') IS NULL AND COALESCE(json_extract(i.body,'$.presentation'),'') != 'hook-context'`
	const searchSQL = `SELECT id, json_extract(body,'$.workspaceId'), json_extract(body,'$.title'), COALESCE((SELECT json_object('id',i.id,'kind',json_extract(i.body,'$.kind'),'text',json_extract(i.body,'$.text')) FROM items i WHERE i.session_id=sessions.id AND ` + searchableItemAliasCond + ` AND ?!='' AND instr(lower(json_extract(i.body,'$.text')),lower(?))>0 ORDER BY position LIMIT 1),''), COALESCE(json_extract(body,'$.archived'),0) OR COALESCE((SELECT json_extract(w.body,'$.archived') FROM workspaces w WHERE w.id=json_extract(sessions.body,'$.workspaceId')),0) FROM sessions WHERE ?='' OR instr(lower(json_extract(body,'$.title')),lower(?))>0 OR EXISTS(SELECT 1 FROM items i WHERE i.session_id=sessions.id AND ` + searchableItemAliasCond + ` AND instr(lower(json_extract(i.body,'$.text')),lower(?))>0) ORDER BY rowid DESC LIMIT 50`
	const searchFTSSQL = `WITH matched_items AS MATERIALIZED (SELECT session_id, item_id FROM items_fts WHERE items_fts MATCH ? UNION SELECT session_id, id FROM items WHERE ` + ftsNonFinalItemCond + ` AND instr(lower(json_extract(body,'$.text')),lower(?))>0) SELECT id, json_extract(body,'$.workspaceId'), json_extract(body,'$.title'), COALESCE((SELECT json_object('id',i.id,'kind',json_extract(i.body,'$.kind'),'text',json_extract(i.body,'$.text')) FROM items i WHERE i.session_id=sessions.id AND i.id IN (SELECT item_id FROM matched_items WHERE session_id=sessions.id) AND ` + searchableItemAliasCond + ` AND instr(lower(json_extract(i.body,'$.text')),lower(?))>0 ORDER BY i.position LIMIT 1),''), COALESCE(json_extract(body,'$.archived'),0) OR COALESCE((SELECT json_extract(w.body,'$.archived') FROM workspaces w WHERE w.id=json_extract(sessions.body,'$.workspaceId')),0) FROM sessions WHERE instr(lower(json_extract(body,'$.title')),lower(?))>0 OR EXISTS(SELECT 1 FROM items i WHERE i.session_id=sessions.id AND i.id IN (SELECT item_id FROM matched_items WHERE session_id=sessions.id) AND ` + searchableItemAliasCond + ` AND instr(lower(json_extract(i.body,'$.text')),lower(?))>0) ORDER BY rowid DESC LIMIT 50`
	useFTS := s.ftsReady.Load() && utf8.RuneCountInString(query) >= 3 && !strings.ContainsRune(query, 0)
	runQuery := func(q func(string, ...any) (*sql.Rows, error)) (*sql.Rows, error) {
		if useFTS {
			return q(searchFTSSQL, fts5LiteralPhrase(query), query, query, query, query)
		}
		return q(searchSQL, query, query, query, query, query)
	}
	if s.readDB != nil {
		tx, txErr := s.readDB.BeginTx(context.Background(), &sql.TxOptions{ReadOnly: true})
		if txErr != nil {
			return nil, txErr
		}
		defer tx.Rollback()
		rows, err = runQuery(tx.Query)
	} else {
		s.mu.Lock()
		defer s.mu.Unlock()
		rows, err = runQuery(s.db.Query)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.SearchResult{}
	for rows.Next() {
		var r domain.SearchResult
		var source string
		if err = rows.Scan(&r.SessionID, &r.WorkspaceID, &r.Title, &source, &r.Archived); err != nil {
			return nil, err
		}
		if source != "" {
			var item domain.Item
			if err = json.Unmarshal([]byte(source), &item); err != nil {
				return nil, err
			}
			if startByte, endByte := domain.FindLiteral(item.Text, query, 0); startByte >= 0 {
				r.ItemID, r.MatchStart, r.MatchEnd = item.ID, startByte, endByte
				text := []rune(item.Text)
				start := max(0, utf8.RuneCountInString(item.Text[:startByte])-24)
				end := min(len(text), start+158)
				r.Snippet = strings.Join(strings.Fields(string(text[start:end])), " ")
				if start > 0 {
					r.Snippet = "…" + r.Snippet
				}
				if end < len(text) {
					r.Snippet += "…"
				}
			}
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
func (s *Store) HasUnsettledOperation(session string) (bool, error) {
	const sqlQuery = `SELECT EXISTS(SELECT 1 FROM operations WHERE session_id=? AND state IN ('accepted','dispatched','indeterminate'))`
	var found bool
	if s.readDB != nil {
		err := s.readDB.QueryRow(sqlQuery, session).Scan(&found)
		return found, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	err := s.db.QueryRow(sqlQuery, session).Scan(&found)
	return found, err
}
