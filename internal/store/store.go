// Package store owns the device's durable SQLite state and journal.
package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	_ "modernc.org/sqlite"
	"shioji/internal/domain"
)

type Store struct {
	completionStopping   atomic.Bool
	compactedBefore      atomic.Int64
	journalWrites        atomic.Int64
	ftsReady             atomic.Bool
	bgStopOnce           sync.Once
	bgStop               chan struct{}
	bgWG                 sync.WaitGroup
	mu                   sync.Mutex
	db                   *sql.DB
	readDB               *sql.DB
	path                 string
	historyReader        historyQuerier
	deviceID, generation string
	changed              chan struct{}
}

func Open(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = f.Chmod(0600); err != nil {
		f.Close()
		return nil, err
	}
	f.Close()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	fail := func(err error) (*Store, error) { db.Close(); return nil, err }
	for _, p := range []string{"foreign_keys=ON", "journal_mode=WAL", "synchronous=FULL", "fullfsync=ON", "temp_store=MEMORY", "cache_size=-32000", "busy_timeout=3000"} {
		if _, err = db.Exec("PRAGMA " + p); err != nil {
			return fail(err)
		}
	}
	var version int
	if err = db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return fail(err)
	}
	if version > SchemaVersion {
		return fail(fmt.Errorf("database schema %d is newer than supported schema %d", version, SchemaVersion))
	}
	tx, err := db.Begin()
	if err != nil {
		return fail(err)
	}
	_, err = tx.Exec(`
 CREATE TABLE IF NOT EXISTS metadata (id INTEGER PRIMARY KEY CHECK(id=1), device_id TEXT NOT NULL, generation TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS workspaces (id TEXT PRIMARY KEY, body BLOB NOT NULL);
 CREATE TABLE IF NOT EXISTS sessions (id TEXT PRIMARY KEY, body BLOB NOT NULL);
 CREATE UNIQUE INDEX IF NOT EXISTS imported_conversation ON sessions(json_extract(body,'$.workspaceId'),json_extract(body,'$.harnessId'),json_extract(body,'$.origin.sourceRef')) WHERE json_extract(body,'$.origin.sourceRef') IS NOT NULL;
 CREATE TABLE IF NOT EXISTS operations (id TEXT PRIMARY KEY, session_id TEXT NOT NULL REFERENCES sessions(id), state TEXT NOT NULL, digest TEXT NOT NULL, error TEXT NOT NULL DEFAULT '');
 CREATE TABLE IF NOT EXISTS items (session_id TEXT NOT NULL REFERENCES sessions(id), id TEXT NOT NULL, position INTEGER NOT NULL, body BLOB NOT NULL, PRIMARY KEY(session_id,id));
 CREATE INDEX IF NOT EXISTS items_order ON items(session_id,position);
 CREATE INDEX IF NOT EXISTS items_completed_compactions ON items(session_id)
 WHERE json_extract(body,'$.kind')='activity' AND json_extract(body,'$.presentation')='compaction' AND json_extract(body,'$.status')='completed';
 CREATE INDEX IF NOT EXISTS items_history_find ON items(session_id,position)
 WHERE json_extract(body,'$.kind') IN ('user','assistant');
 CREATE INDEX IF NOT EXISTS items_history_round_starts ON items(session_id,position) WHERE ` + historyRoundMarkerSQL + `;
 CREATE INDEX IF NOT EXISTS items_recorded_input_date ON items(session_id,` + sessionInputEpoch + ` DESC,position DESC) WHERE ` + recordedSessionInput + `;
 CREATE TABLE IF NOT EXISTS requests (session_id TEXT NOT NULL REFERENCES sessions(id), id TEXT NOT NULL, body BLOB NOT NULL, PRIMARY KEY(session_id,id));
 CREATE TABLE IF NOT EXISTS turns (session_id TEXT NOT NULL REFERENCES sessions(id), id TEXT NOT NULL, body BLOB NOT NULL, PRIMARY KEY(session_id,id));
 CREATE TABLE IF NOT EXISTS journal (sequence INTEGER PRIMARY KEY AUTOINCREMENT, body BLOB NOT NULL);
 CREATE TABLE IF NOT EXISTS journal_meta (id INTEGER PRIMARY KEY CHECK(id=1), compacted_before INTEGER NOT NULL DEFAULT 0);
 CREATE INDEX IF NOT EXISTS journal_session ON journal(json_extract(body,'$.sessionId'));
 CREATE INDEX IF NOT EXISTS journal_session_object ON journal(json_extract(body,'$.session.id'));
 CREATE INDEX IF NOT EXISTS journal_operation_session ON journal(json_extract(body,'$.operation.sessionId'));
 CREATE INDEX IF NOT EXISTS journal_workspace ON journal(json_extract(body,'$.workspace.id'));
 CREATE TABLE IF NOT EXISTS queues (session_id TEXT PRIMARY KEY REFERENCES sessions(id), body BLOB NOT NULL);
 CREATE TABLE IF NOT EXISTS plans (session_id TEXT PRIMARY KEY REFERENCES sessions(id), body BLOB NOT NULL);
 CREATE TABLE IF NOT EXISTS history_operations (id TEXT PRIMARY KEY, body BLOB NOT NULL);
 CREATE TABLE IF NOT EXISTS owned_worktrees (path TEXT PRIMARY KEY, body BLOB NOT NULL);
 CREATE TABLE IF NOT EXISTS runtime_retirements (session_id TEXT NOT NULL, generation TEXT NOT NULL, revision INTEGER NOT NULL, reason TEXT NOT NULL, error TEXT NOT NULL DEFAULT '', PRIMARY KEY(session_id,generation,revision));
 CREATE TABLE IF NOT EXISTS worker_maintenance (id TEXT PRIMARY KEY, body BLOB NOT NULL);
 CREATE TABLE IF NOT EXISTS title_jobs (session_id TEXT PRIMARY KEY REFERENCES sessions(id), state TEXT NOT NULL, body BLOB NOT NULL);
 CREATE TABLE IF NOT EXISTS works (session_id TEXT NOT NULL REFERENCES sessions(id), id TEXT NOT NULL, body BLOB NOT NULL, PRIMARY KEY(session_id,id));
 CREATE INDEX IF NOT EXISTS works_history_roster ON works(session_id, ` + workRosterRankSQL + `);
 CREATE TABLE IF NOT EXISTS work_items (session_id TEXT NOT NULL, work_id TEXT NOT NULL, id TEXT NOT NULL, position INTEGER NOT NULL, revision INTEGER NOT NULL, body BLOB NOT NULL, PRIMARY KEY(session_id,work_id,id), FOREIGN KEY(session_id,work_id) REFERENCES works(session_id,id) ON DELETE CASCADE);
 CREATE INDEX IF NOT EXISTS work_items_order ON work_items(session_id,work_id,position);
 CREATE INDEX IF NOT EXISTS work_items_prompts ON work_items(session_id,work_id,position) WHERE json_extract(body,'$.kind')='user';
 CREATE TABLE IF NOT EXISTS work_inputs (id TEXT PRIMARY KEY, session_id TEXT NOT NULL REFERENCES sessions(id), work_id TEXT NOT NULL, body BLOB NOT NULL);
 CREATE TABLE IF NOT EXISTS archive_policy (id INTEGER PRIMARY KEY CHECK(id=1), body BLOB NOT NULL);
 CREATE TABLE IF NOT EXISTS deleted_operations (id TEXT PRIMARY KEY, session_id TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS submission_git_preparation (operation_id TEXT PRIMARY KEY, checkout TEXT NOT NULL, original_branch TEXT NOT NULL, branch TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS received_submissions (id TEXT PRIMARY KEY, digest TEXT NOT NULL, input BLOB, error TEXT NOT NULL DEFAULT '');
 CREATE TABLE IF NOT EXISTS deleted_sessions (id TEXT PRIMARY KEY, workspace_id TEXT NOT NULL, cleaned INTEGER NOT NULL DEFAULT 0);
 CREATE TABLE IF NOT EXISTS deleted_workspaces (id TEXT PRIMARY KEY, cleaned INTEGER NOT NULL DEFAULT 0);
 CREATE TABLE IF NOT EXISTS archive_resources (workspace_id TEXT NOT NULL, attachment_id TEXT NOT NULL, PRIMARY KEY(workspace_id,attachment_id));
 CREATE TABLE IF NOT EXISTS session_reloads (id TEXT PRIMARY KEY, session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE, body BLOB NOT NULL);
 CREATE TABLE IF NOT EXISTS hook_operations (id TEXT PRIMARY KEY, body BLOB NOT NULL);
 CREATE TABLE IF NOT EXISTS schedules (id TEXT PRIMARY KEY, workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE, body BLOB NOT NULL);
 CREATE TABLE IF NOT EXISTS schedule_runs (id TEXT PRIMARY KEY, schedule_id TEXT NOT NULL REFERENCES schedules(id) ON DELETE CASCADE, state TEXT NOT NULL, body BLOB NOT NULL, input BLOB);
 CREATE TABLE IF NOT EXISTS session_harness_bindings (session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE, harness_id TEXT NOT NULL, thread_id TEXT NOT NULL, last_synced_turn_order INTEGER NOT NULL DEFAULT 0, invalidated INTEGER NOT NULL DEFAULT 0, updated_at TEXT NOT NULL, PRIMARY KEY(session_id,harness_id));
 CREATE TABLE IF NOT EXISTS session_harness_switches (operation_id TEXT PRIMARY KEY REFERENCES operations(id) ON DELETE CASCADE, session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE, body BLOB NOT NULL);
 CREATE TABLE IF NOT EXISTS orchestration_policy (id INTEGER PRIMARY KEY CHECK(id=1), body BLOB NOT NULL);
 CREATE TABLE IF NOT EXISTS delegated_children (id TEXT PRIMARY KEY, parent_session_id TEXT NOT NULL, child_session_id TEXT NOT NULL, child_device_id TEXT NOT NULL, body BLOB NOT NULL);
 CREATE INDEX IF NOT EXISTS delegated_children_parent ON delegated_children(parent_session_id);
 CREATE INDEX IF NOT EXISTS delegated_children_child ON delegated_children(child_device_id, child_session_id);
 CREATE TABLE IF NOT EXISTS delegation_results (ref TEXT PRIMARY KEY, child_id TEXT NOT NULL, watch_id TEXT NOT NULL, turn_id TEXT NOT NULL, body BLOB NOT NULL);
 CREATE INDEX IF NOT EXISTS delegation_results_child ON delegation_results(child_id);
 CREATE TABLE IF NOT EXISTS delegation_watches (id TEXT PRIMARY KEY, parent_session_id TEXT NOT NULL, child_session_id TEXT NOT NULL, child_device_id TEXT NOT NULL, state TEXT NOT NULL, body BLOB NOT NULL);
 CREATE INDEX IF NOT EXISTS delegation_watches_parent ON delegation_watches(parent_session_id, state);
 CREATE INDEX IF NOT EXISTS delegation_watches_child ON delegation_watches(child_device_id, child_session_id, state);
 CREATE TABLE IF NOT EXISTS orchestration_operations (id TEXT PRIMARY KEY, parent_session_id TEXT NOT NULL, digest TEXT NOT NULL, body BLOB NOT NULL);
 CREATE INDEX IF NOT EXISTS schedule_run_history ON schedule_runs(schedule_id);
 CREATE UNIQUE INDEX IF NOT EXISTS schedule_one_waiting ON schedule_runs(schedule_id) WHERE state='queued';
 CREATE UNIQUE INDEX IF NOT EXISTS schedule_one_active ON schedule_runs(schedule_id) WHERE state IN ('starting','running','approval','unknown');
 CREATE INDEX IF NOT EXISTS operations_session_state ON operations(session_id,state);
 CREATE INDEX IF NOT EXISTS items_provisional_replies ON items(session_id,json_extract(body,'$.turnId')) WHERE json_extract(body,'$.kind')='assistant' AND COALESCE(json_extract(body,'$.final'),0)=0;
 CREATE INDEX IF NOT EXISTS work_inputs_unsettled_session ON work_inputs(session_id) WHERE json_extract(body,'$.state') IN ('accepted','dispatched','indeterminate') AND COALESCE(json_extract(body,'$.executionStopped'),0)=0;
 CREATE INDEX IF NOT EXISTS history_active_source ON history_operations(json_extract(body,'$.source.id')) WHERE json_extract(body,'$.state') IN ('prepared','forked');
 CREATE INDEX IF NOT EXISTS history_active_session ON history_operations(json_extract(body,'$.session.id')) WHERE json_extract(body,'$.state') IN ('prepared','forked');
 PRAGMA user_version=19;`)
	if err != nil {
		tx.Rollback()
		return fail(err)
	}
	if version < 6 {
		if _, err = tx.Exec(`WITH ranked AS(SELECT session_id,id,row_number() OVER(PARTITION BY session_id ORDER BY rowid) AS n FROM turns) UPDATE turns SET body=json_set(body,'$.order',(SELECT n FROM ranked WHERE ranked.session_id=turns.session_id AND ranked.id=turns.id))`); err != nil {
			tx.Rollback()
			return fail(err)
		}
	}
	if version < 10 {
		var present bool
		if err = tx.QueryRow("SELECT EXISTS(SELECT 1 FROM pragma_table_info('operations') WHERE name='kind')").Scan(&present); err != nil {
			tx.Rollback()
			return fail(err)
		}
		if !present {
			_, err = tx.Exec("ALTER TABLE operations ADD COLUMN kind TEXT NOT NULL DEFAULT ''")
		}
		if err != nil {
			tx.Rollback()
			return fail(err)
		}
	}
	_, err = tx.Exec("INSERT OR IGNORE INTO metadata VALUES(1,?,?)", domain.NewID(), domain.NewID())
	if err != nil {
		tx.Rollback()
		return fail(err)
	}
	// Legacy archives have no reliable age. Start a complete grace period once,
	// including when an older worker archived an item after a downgrade.
	now := time.Now().UTC().Format(time.RFC3339Nano)
	for _, table := range []string{"sessions", "workspaces"} {
		if _, err = tx.Exec("UPDATE "+table+" SET body=json_set(body,'$.archivedAt',?) WHERE json_extract(body,'$.archived')=1 AND json_extract(body,'$.archivedAt') IS NULL", now); err != nil {
			tx.Rollback()
			return fail(err)
		}
	}
	if _, err = tx.Exec(`INSERT OR IGNORE INTO archive_policy SELECT 1,json_object('deviceId',device_id,'days',30,'revision',1) FROM metadata WHERE id=1`); err != nil {
		tx.Rollback()
		return fail(err)
	}
	if _, err = tx.Exec(`INSERT OR IGNORE INTO journal_meta(id, compacted_before) VALUES(1, 0)`); err != nil {
		tx.Rollback()
		return fail(err)
	}
	if err = backfillForkActivityTimes(tx); err != nil {
		tx.Rollback()
		return fail(err)
	}
	if err = tx.Commit(); err != nil {
		return fail(err)
	}
	ftsReady, needFTSBackfill := ensureItemsFTS(db)
	readURI := url.URL{Scheme: "file", Path: path, RawQuery: "mode=ro&_pragma=busy_timeout(3000)&_pragma=query_only(ON)&_pragma=cache_size(-16000)&_pragma=temp_store(MEMORY)"}
	readDB, err := sql.Open("sqlite", readURI.String())
	if err != nil {
		return fail(err)
	}
	readDB.SetMaxOpenConns(4)
	readDB.SetMaxIdleConns(2)
	s := &Store{db: db, readDB: readDB, path: path, bgStop: make(chan struct{}), changed: make(chan struct{})}
	s.ftsReady.Store(ftsReady)
	if err = db.QueryRow("SELECT device_id,generation FROM metadata WHERE id=1").Scan(&s.deviceID, &s.generation); err != nil {
		readDB.Close()
		return fail(err)
	}
	var compacted int64
	if err = db.QueryRow("SELECT compacted_before FROM journal_meta WHERE id=1").Scan(&compacted); err == nil {
		s.compactedBefore.Store(compacted)
	}
	if needFTSBackfill {
		s.startFTSBackfill()
	}
	return s, nil
}
func (s *Store) Close() error {
	s.bgStopOnce.Do(func() {
		if s.bgStop != nil {
			close(s.bgStop)
		}
	})
	s.bgWG.Wait()
	var readErr error
	if s.readDB != nil {
		readErr = s.readDB.Close()
	}
	return errors.Join(readErr, s.db.Close())
}
func (s *Store) DeviceID() string { return s.deviceID }

func (s *Store) Generation() string { return s.generation }

const (
	journalCompactTrigger  = 16000
	journalCompactKeep     = 8000
	journalCompactStride   = 512
	journalCompactMaxBatch = 2000
)

func (s *Store) readConn() *sql.DB {
	if s.readDB != nil {
		return s.readDB
	}
	return s.db
}

func (s *Store) Item(sessionID, itemID string) (item domain.Item, err error) {
	defer func() { normalizeDelegationHistory(&item) }()
	if s.readDB != nil {
		return load[domain.Item](s.readDB.QueryRow("SELECT body FROM items WHERE session_id=? AND id=?", sessionID, itemID))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return load[domain.Item](s.db.QueryRow("SELECT body FROM items WHERE session_id=? AND id=?", sessionID, itemID))
}

// commit publishes a wake only after the journal and its projection are durable.
// Callers hold mu, so registering a waiter cannot miss a concurrent commit.
func (s *Store) commit(tx *sql.Tx) error {
	if err := tx.Commit(); err != nil {
		return err
	}
	close(s.changed)
	s.changed = make(chan struct{})
	if s.journalWrites.Add(1)%journalCompactStride == 0 {
		_ = s.compactJournalLocked(journalCompactTrigger, journalCompactKeep, journalCompactMaxBatch)
	}
	return nil
}

// CompactJournal removes old journal rows beyond keep while preserving at least
// one row so MAX(sequence) never regresses and recording the compacted floor so
// stale cursors cleanly fall back to a full snapshot.
func (s *Store) CompactJournal(keep int) (int64, error) {
	if keep < 1 {
		keep = 1
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	prev := s.compactedBefore.Load()
	if err := s.compactJournalLocked(keep, keep, 0); err != nil {
		return 0, err
	}
	return s.compactedBefore.Load() - prev, nil
}

func (s *Store) compactJournalLocked(trigger, keep, maxDelete int) error {
	if keep < 1 {
		keep = 1
	}
	if trigger < keep {
		trigger = keep
	}
	var count int
	if err := s.db.QueryRow("SELECT COUNT(*) FROM journal").Scan(&count); err != nil || count <= trigger {
		return err
	}
	offset := keep
	if maxDelete > 0 && count-keep > maxDelete {
		offset = count - maxDelete
	}
	var cutoff sql.NullInt64
	if err := s.db.QueryRow("SELECT sequence FROM journal ORDER BY sequence DESC LIMIT 1 OFFSET ?", offset).Scan(&cutoff); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return err
	}
	if !cutoff.Valid || cutoff.Int64 <= 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec("DELETE FROM journal WHERE sequence<=?", cutoff.Int64); err != nil {
		return err
	}
	if _, err = tx.Exec("UPDATE journal_meta SET compacted_before=MAX(compacted_before,?) WHERE id=1", cutoff.Int64); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	for {
		cur := s.compactedBefore.Load()
		if cutoff.Int64 <= cur || s.compactedBefore.CompareAndSwap(cur, cutoff.Int64) {
			break
		}
	}
	return nil
}

// WaitEvents waits for journal progress without holding the database connection.
// The journal cursor remains authoritative; the channel is only a wake-up hint.
func (s *Store) WaitEvents(ctx context.Context, after int64, generation string, wait time.Duration) error {
	timer := time.NewTimer(wait)
	defer timer.Stop()
	for {
		s.mu.Lock()
		changed := s.changed
		s.mu.Unlock()
		var sequence int64
		err := s.readConn().QueryRowContext(ctx, "SELECT COALESCE(MAX(sequence),0) FROM journal").Scan(&sequence)
		if err != nil {
			return err
		}
		compacted := s.compactedBefore.Load()
		if generation != s.generation || after < 0 || after > sequence || (compacted > 0 && after < compacted) {
			return errors.New("snapshot required: generation or cursor changed")
		}
		if sequence > after {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
			return nil
		case <-changed:
		}
	}
}
func blob(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}
func load[T any](row *sql.Row) (T, error) {
	var v T
	var b []byte
	if err := row.Scan(&b); err != nil {
		return v, err
	}
	err := json.Unmarshal(b, &v)
	return v, err
}
func rowsOf[T any](q interface {
	Query(string, ...any) (*sql.Rows, error)
}, query string, args ...any) ([]T, error) {
	rows, err := q.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []T{}
	for rows.Next() {
		var b []byte
		var v T
		if err = rows.Scan(&b); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(b, &v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
func journal(tx *sql.Tx, e domain.Event) (domain.Event, error) {
	encoded, err := json.Marshal(e)
	if err != nil {
		return e, err
	}
	// Leave room for page framing and source session metadata. Reject inside
	// the transaction so an unpageable event never blocks every later cursor.
	if len(encoded) > 512<<10 {
		return e, errors.New("event exceeds recoverable page budget")
	}
	r, err := tx.Exec("INSERT INTO journal(body) VALUES(?)", encoded)
	if err != nil {
		return e, err
	}
	e.Sequence, err = r.LastInsertId()
	return e, err
}
func (s *Store) CreateWorkspace(name string, folders []string) (domain.Workspace, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	w := domain.Workspace{ID: domain.NewID(), DeviceID: s.deviceID, Name: strings.TrimSpace(name), Folders: folders, Revision: 1}
	if w.Name == "" || len(folders) == 0 {
		return w, errors.New("workspace requires a name and primary directory")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return w, err
	}
	defer tx.Rollback()
	if _, err = tx.Exec("INSERT INTO workspaces VALUES(?,?)", w.ID, blob(w)); err != nil {
		return w, err
	}
	if _, err = journal(tx, domain.Event{Type: "workspace", Workspace: &w}); err != nil {
		return w, err
	}
	return w, s.commit(tx)
}
func (s *Store) UpdateWorkspace(w domain.Workspace) (domain.Workspace, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	old, err := load[domain.Workspace](s.db.QueryRow("SELECT body FROM workspaces WHERE id=?", w.ID))
	if err != nil {
		return w, err
	}
	if w.Revision != old.Revision {
		return w, errors.New("workspace revision conflict")
	}
	if w.Archived != old.Archived {
		return w, errors.New("use the archive action to change workspace archive state")
	}
	if w.Name == "" || len(w.Folders) == 0 || w.DeviceID != s.deviceID {
		return w, errors.New("invalid workspace")
	}
	// Preserve script trust hash across normal settings updates; trust changes
	// must go through the worker's verified worktree.trust RPC.
	if old.Worktree != nil && old.Worktree.TrustedScriptHash != "" {
		if w.Worktree == nil {
			w.Worktree = &domain.WorktreePolicy{TrustedScriptHash: old.Worktree.TrustedScriptHash}
		} else {
			w.Worktree.TrustedScriptHash = old.Worktree.TrustedScriptHash
		}
	} else if w.Worktree != nil {
		w.Worktree.TrustedScriptHash = ""
	}
	w.Revision++
	tx, err := s.db.Begin()
	if err != nil {
		return w, err
	}
	defer tx.Rollback()
	if _, err = tx.Exec("UPDATE workspaces SET body=? WHERE id=?", blob(w), w.ID); err != nil {
		return w, err
	}
	if _, err = journal(tx, domain.Event{Type: "workspace", Workspace: &w}); err != nil {
		return w, err
	}
	return w, s.commit(tx)
}
func operation(q interface{ QueryRow(string, ...any) *sql.Row }, id string) (domain.Operation, error) {
	var op domain.Operation
	var deletedSession string
	err := q.QueryRow("SELECT session_id FROM deleted_operations WHERE id=?", id).Scan(&deletedSession)
	if err == nil {
		if deletedSession == "" {
			message := "执行服务未接纳这次提交，原输入可重新提交"
			if detail, err := readSubmissionGit(q, id); err != nil {
				return op, err
			} else if detail != "" {
				message = detail
			}
			return domain.Operation{ID: id, State: domain.OperationRejected, Error: message}, nil
		}
		return domain.Operation{ID: id, SessionID: deletedSession, State: "rejected", Deleted: true, Error: "所属会话已彻底删除，不能重放此操作"}, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return op, err
	}
	err = q.QueryRow("SELECT id,session_id,state,digest,error,kind FROM operations WHERE id=?", id).Scan(&op.ID, &op.SessionID, &op.State, &op.Digest, &op.Error, &op.Kind)
	if errors.Is(err, sql.ErrNoRows) {
		return receivedSubmission(q, id)
	}
	return op, err
}
func (s *Store) Operation(id string) (domain.Operation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return operation(s.db, id)
}
func (s *Store) Accept(in domain.Submission, launch ...domain.LaunchContext) (domain.Operation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.acceptLocked(in, 0, false, "", false, nil, launch...)
}
func (s *Store) AcceptForHarness(in domain.Submission, harnessID string, launch domain.LaunchContext) (domain.Operation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.acceptLocked(in, 0, false, harnessID, false, nil, launch)
}

type DelegatedInput struct {
	Child         domain.DelegatedChild
	Independent   bool
	Command       *domain.OrchestrationDelegateInput
	ParentContext domain.LaunchContext
}

func (s *Store) AcceptDelegated(in domain.Submission, harnessID string, launch domain.LaunchContext, child domain.DelegatedChild) (domain.Operation, error) {
	return s.AcceptDelegation(in, harnessID, launch, DelegatedInput{Child: child})
}
func (s *Store) AcceptDelegation(in domain.Submission, harnessID string, launch domain.LaunchContext, child DelegatedInput) (domain.Operation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.acceptLockedWithSwitch(in, 0, false, harnessID, false, nil, [2]string{}, &child, launch)
}

func (s *Store) AcceptReceivedForHarness(in domain.Submission, harnessID string, launch domain.LaunchContext) (domain.Operation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	receipt, err := receivedSubmission(s.db, in.OperationID)
	if err != nil {
		return domain.Operation{}, err
	}
	if receipt.State != domain.OperationPreparing || receipt.Digest != submissionDigest(in) {
		return domain.Operation{}, ErrInputHandoffRevoked
	}
	return s.acceptLocked(in, 0, false, harnessID, true, nil, launch)
}

func submissionDigest(in domain.Submission) string {
	hash := sha256.Sum256(blob(in))
	return hex.EncodeToString(hash[:])
}

func (s *Store) acceptLocked(in domain.Submission, queueRevision int64, immediate bool, acceptedHarness string, received bool, managedGoal *domain.Goal, launch ...domain.LaunchContext) (domain.Operation, error) {
	return s.acceptLockedWithSwitch(in, queueRevision, immediate, acceptedHarness, received, managedGoal, [2]string{}, nil, launch...)
}

func (s *Store) acceptLockedWithSwitch(in domain.Submission, queueRevision int64, immediate bool, acceptedHarness string, received bool, managedGoal *domain.Goal, switchNames [2]string, delegation *DelegatedInput, launch ...domain.LaunchContext) (domain.Operation, error) {
	var none domain.Operation
	if in.ValidateContent() != nil || in.OperationID == "" {
		return none, errors.New("submission requires an operation ID and 1–131072 bytes of text")
	}
	digest := submissionDigest(in)
	existing, err := operation(s.db, in.OperationID)
	if err == nil {
		if existing.Digest != digest {
			return none, errors.New("operation ID already used with different input")
		}
		if !received || existing.State != domain.OperationPreparing {
			return existing, nil
		}
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return none, err
	}
	// The store writer lock spans revalidation and publication. Git preparation
	// may have released dispatchMu while another child consumed the last slot.
	if delegation != nil && in.Origin == domain.InputFollowup {
		if err = s.checkFollowupLocked(delegation.Child, in.Config.Permission); err != nil {
			return none, err
		}
	}
	if delegation != nil && delegation.Command != nil {
		c := delegation.Child
		adm, e := s.checkDelegationAdmissionLocked(c.ParentSessionID, c.DeviceID, c.WorkspaceID, c.Permission, c.Isolation, delegation.ParentContext.CWD, nil, "")
		if e != nil {
			return none, e
		}
		if adm.Parent.WorkspaceID != c.WorkspaceID || adm.Parent.ContextChanged || adm.Depth != c.Depth || adm.RootID != c.RootSessionID || !slices.Equal(adm.Parent.Context.AdditionalDirectories, delegation.ParentContext.AdditionalDirectories) || adm.Parent.Context.CWD != delegation.ParentContext.CWD {
			return none, errors.New("父会话执行上下文已改变")
		}
	}
	var queued, emptyQueue *domain.QueueState
	if queueRevision > 0 {
		q, e := s.queueLocked(in.SessionID)
		if e != nil {
			return none, e
		}
		index := 0
		if immediate {
			index = -1
			for i, item := range q.Items {
				if item.Input.OperationID == in.OperationID {
					index = i
					break
				}
			}
		}
		if q.Revision != queueRevision || (q.Paused && !immediate) || index < 0 || index >= len(q.Items) || q.Items[index].State != "" || string(blob(q.Items[index].Input)) != string(blob(in)) {
			return none, errors.New("queue changed or unavailable")
		}
		q.Items[index].State = "dispatching"
		q.Revision++
		queued = &q
	}
	w, err := load[domain.Workspace](s.db.QueryRow("SELECT body FROM workspaces WHERE id=?", in.WorkspaceID))
	if err != nil {
		return none, err
	}
	if w.Archived {
		return none, errors.New("restore the workspace before sending")
	}
	var session domain.Session
	var switchPlan *HarnessSwitchPlan
	if in.SessionID != "" {
		session, err = load[domain.Session](s.db.QueryRow("SELECT body FROM sessions WHERE id=?", in.SessionID))
		if err != nil {
			return none, err
		}
		if session.Archived {
			return none, errors.New("restore the session before sending")
		}
		if session.Origin != nil && session.Origin.ResumeRef == "" && session.ThreadID == "" {
			return none, errors.New("此导入历史仅可查看")
		}
		continuing := managedGoal != nil && session.Goal.Managed() && session.Goal.Active() &&
			*session.Goal == *managedGoal && managedGoal.ContinueFrom != "" &&
			in.OperationID == managedGoal.ContinuationID() && in.Config == session.Config && !session.ContextChanged &&
			session.ExecutionGuard == ""
		if session.WorkspaceID != in.WorkspaceID || !session.Status.CanSubmit() || (session.Goal.Active() || managedGoal != nil) && !continuing {
			return none, errors.New("session is unavailable for a new turn")
		}
		if (session.Origin != nil || session.PortableFork && session.ForkedFrom != "") &&
			session.ThreadID == "" && session.Context.Repository == "" && session.GitBranch == "" && session.GitHead == "" &&
			len(launch) > 0 && launch[0].Repository != "" {
			accepted := launch[0]
			if accepted.DeviceID != session.Context.DeviceID || accepted.CWD != session.Context.CWD || !slices.Equal(accepted.AdditionalDirectories, session.Context.AdditionalDirectories) {
				return none, errors.New("imported execution scope changed")
			}
			session.Context = accepted
			session.GitBranch, session.GitHead = accepted.Branch, accepted.Head
		}
		if queued != nil && in.HarnessID != "" && in.HarnessID != session.HarnessID && acceptedHarness != in.HarnessID {
			return none, errors.New("待发消息需要先交接到指定 Agent")
		}
		switchingHarness := acceptedHarness != "" && session.HarnessID != "" && acceptedHarness != session.HarnessID
		if switchingHarness {
			if in.GoalObjective != "" || in.QuestionReply != nil || in.Continue || continuing || session.Goal.Active() || session.ExecutionGuard != "" {
				return none, errors.New("当前状态不允许切换 Agent")
			}
			if busy, e := hasActiveWork(s.db, session.ID); e != nil {
				return none, e
			} else if busy {
				return none, errors.New("存在仍在运行的子 Agent 或后台任务，暂不能切换 Agent")
			}
			var hasPendingReq bool
			if err = s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM requests WHERE session_id=? AND json_extract(body,'$.state') IN ('pending','submitting'))`, session.ID).Scan(&hasPendingReq); err != nil {
				return none, err
			}
			if hasPendingReq {
				return none, errors.New("存在待处理的审批或提问，暂不能切换 Agent")
			}
		}
		if queued == nil {
			q, e := s.queueLocked(session.ID)
			if e != nil {
				return none, e
			}
			if switchingHarness && len(q.Items) > 0 {
				return none, errors.New("存在待发队列，请将消息加入队列")
			}
			if strings.HasPrefix(in.OperationID, domain.RecoveryContinuationPrefix) &&
				(!in.Continue || session.Status != domain.ExecutionInterrupted || session.ContextChanged || session.Config != in.Config ||
					session.Recovery == nil || session.Recovery.AutoContinueTurn == "" ||
					in.OperationID != domain.RecoveryContinuationID(session.ID, session.Recovery.AutoContinueTurn) || len(q.Items) > 0) {
				return none, errors.New("会话已接纳更新的输入，未自动续跑")
			}
			if q.Paused && len(q.Items) == 0 && !in.Continue {
				q.Paused = false
				q.Reason = ""
				q.Revision++
				emptyQueue = &q
			}
		}
		if continuing {
			goal := *session.Goal
			goal.ContinueFrom, goal.RunID = "", in.OperationID
			session.Goal = &goal
		}
		if switchingHarness {
			var maxOrder int64
			if err = s.db.QueryRow("SELECT COALESCE(MAX(json_extract(body,'$.order')),0) FROM turns WHERE session_id=?", session.ID).Scan(&maxOrder); err != nil {
				return none, err
			}
			prevFromBinding, hadPrevFrom, e := loadHarnessBinding(s.db, session.ID, session.HarnessID)
			if e != nil {
				return none, e
			}
			targetBinding, hadTarget, e := loadHarnessBinding(s.db, session.ID, acceptedHarness)
			if e != nil {
				return none, e
			}
			plan := &HarnessSwitchPlan{
				OperationID:             in.OperationID,
				SessionID:               session.ID,
				FromHarnessID:           session.HarnessID,
				FromHarnessName:         switchNames[0],
				ToHarnessID:             acceptedHarness,
				ToHarnessName:           switchNames[1],
				PrevThreadID:            session.ThreadID,
				PrevConfig:              session.Config,
				PrevUsageAfterTurnOrder: session.ContextUsageAfterTurnOrder,
				HadPrevFromBinding:      hadPrevFrom,
				PrevFromBinding:         prevFromBinding,
				MaxTurnOrder:            maxOrder,
				HandoffMode:             domain.HandoffModeFull,
			}
			if hadTarget && !targetBinding.Invalidated && targetBinding.ThreadID != "" {
				plan.TargetHadBinding = true
				plan.TargetThreadID = targetBinding.ThreadID
				plan.HandoffMode = domain.HandoffModeDelta
				plan.HandoffAfterOrder = targetBinding.LastSyncedTurnOrder
				session.ThreadID = targetBinding.ThreadID
			} else {
				session.ThreadID = ""
			}
			session.HarnessID = acceptedHarness
			session.ContextUsage = nil
			session.ContextUsageAfterTurnOrder = maxOrder
			switchPlan = plan
		} else if session.Config.Model != in.Config.Model {
			session.ContextUsage = nil
			if err = s.db.QueryRow("SELECT COALESCE(MAX(json_extract(body,'$.order')),0) FROM turns WHERE session_id=?", session.ID).Scan(&session.ContextUsageAfterTurnOrder); err != nil {
				return none, err
			}
		}
		if session.Config.Permission != in.Config.Permission || switchPlan != nil {
			session.AutoApprovalID = ""
		}
		session.Config = in.Config
		session.Recovery = nil
		session.Status = "starting"
		withdrawReplyCompletion(&session)
		session.Revision++
	} else {
		titleInput := in.Text
		if in.GoalObjective != "" {
			titleInput = in.GoalObjective
		}
		title := strings.SplitN(strings.TrimSpace(titleInput), "\n", 2)[0]
		if title == "" && len(in.Attachments) > 0 {
			title = in.Attachments[0].Name
		}
		if title == "" && len(in.Skills) > 0 {
			title = in.Skills[0].Name
		}
		if utf8.RuneCountInString(title) > 60 {
			title = string([]rune(title)[:60])
		}
		session = domain.Session{ID: domain.NewID(), WorkspaceID: w.ID, Title: title, HarnessID: in.HarnessID, Status: "starting", Revision: 1, Config: in.Config, Context: domain.LaunchContext{DeviceID: s.deviceID, CWD: w.Folders[0], AdditionalDirectories: append([]string(nil), w.Folders[1:]...)}}
	}
	if in.SessionID == "" && acceptedHarness != "" {
		session.HarnessID = acceptedHarness
	}
	if in.SessionID == "" && len(launch) > 0 {
		session.Context = launch[0]
		session.GitBranch = session.Context.Branch
		session.GitHead = session.Context.Head
	}
	if in.SessionID == "" && in.Lineage != nil {
		cp := *in.Lineage
		session.Lineage = &cp
	}
	if in.SessionID == "" && strings.TrimSpace(in.Title) != "" {
		session.Title = strings.TrimSpace(in.Title)
	}
	op := domain.Operation{ID: in.OperationID, SessionID: session.ID, State: "accepted", Digest: digest}
	op.Kind = ordinarySubmissionKind
	tx, err := s.db.Begin()
	if err != nil {
		return none, err
	}
	defer tx.Rollback()
	if _, err = tx.Exec("INSERT INTO sessions VALUES(?,?) ON CONFLICT(id) DO UPDATE SET body=excluded.body", session.ID, blob(session)); err != nil {
		return none, err
	}
	if in.SessionID == "" && !session.Lineage.IsDelegated() {
		prompt := in.Text
		if in.GoalObjective != "" {
			prompt = in.GoalObjective
		}
		job := TitleJob{Session: session, Prompt: prompt, InputID: "input:" + op.ID}
		if _, err = tx.Exec("INSERT INTO title_jobs VALUES(?,?,?)", session.ID, titlePending, blob(job)); err != nil {
			return none, err
		}
	}
	if _, err = tx.Exec("INSERT INTO operations(id,session_id,state,digest,kind) VALUES(?,?,?,?,?)", op.ID, op.SessionID, op.State, digest, op.Kind); err != nil {
		return none, err
	}
	if switchPlan != nil {
		if switchPlan.PrevThreadID != "" {
			if err = saveHarnessBinding(tx, domain.SessionHarnessBinding{
				SessionID:           session.ID,
				HarnessID:           switchPlan.FromHarnessID,
				ThreadID:            switchPlan.PrevThreadID,
				LastSyncedTurnOrder: switchPlan.MaxTurnOrder,
				Invalidated:         false,
				UpdatedAt:           time.Now().UTC(),
			}); err != nil {
				return none, err
			}
		}
		var nextPos int64
		if err = tx.QueryRow("SELECT COALESCE(MAX(position),0)+1 FROM items WHERE session_id=?", session.ID).Scan(&nextPos); err != nil {
			return none, err
		}
		switchPlan.NoticeOrder = nextPos
		if _, err = tx.Exec("INSERT INTO session_harness_switches(operation_id,session_id,body) VALUES(?,?,?)", op.ID, session.ID, blob(switchPlan)); err != nil {
			return none, err
		}
	}
	if _, err = tx.Exec("DELETE FROM submission_git_preparation WHERE operation_id=?", op.ID); err != nil {
		return none, err
	}
	if _, err = tx.Exec("DELETE FROM received_submissions WHERE id=?", op.ID); err != nil {
		return none, err
	}
	var item *domain.Item
	if queued == nil {
		now := time.Now()
		item = &domain.Item{InputOrigin: in.Origin, ID: "input:" + op.ID, Kind: "user", ReferencePositions: in.ReferencePositions, Skills: in.Skills, Attachments: in.Attachments, Text: in.Text, Final: true, Status: "dispatching", SentAt: &now}
		if err = verifyQuestionReply(tx, in); err != nil {
			return none, err
		}
		if managedGoal != nil {
			item.Presentation = domain.GoalContinuationPresentation
		} else if strings.HasPrefix(op.ID, domain.OrchestrationWakeupOperationPrefix) {
			setDelegationMarker(item, in.Title)
		}
		if in.QuestionReply != nil {
			item.ReplyTo = in.QuestionReply.QuestionID
		}
		if switchPlan != nil && switchPlan.NoticeOrder > 0 {
			if err = putItemAt(tx, session.ID, item, switchPlan.NoticeOrder+1); err != nil {
				return none, err
			}
		} else if err = putItem(tx, session.ID, item); err != nil {
			return none, err
		}
	}
	if _, err = journal(tx, domain.Event{Type: "submission", SessionID: session.ID, Session: &session, Operation: &op, Item: item}); err != nil {
		return none, err
	}
	if queued != nil {
		queuedInput := &domain.Item{InputOrigin: in.Origin, ID: "input:" + op.ID, Kind: "queued", ReferencePositions: in.ReferencePositions, Skills: in.Skills, Attachments: in.Attachments, Text: in.Text, Final: true}
		if switchPlan != nil {
			err = putItemAt(tx, session.ID, queuedInput, switchPlan.NoticeOrder+1)
		} else {
			err = putItem(tx, session.ID, queuedInput)
		}
		if err != nil {
			return none, err
		}
		if err = putQueue(tx, *queued); err != nil {
			return none, err
		}
	}
	if emptyQueue != nil {
		if err = putQueue(tx, *emptyQueue); err != nil {
			return none, err
		}
	}
	if delegation != nil {
		child := delegation.Child

		child.SessionID = session.ID
		child.Branch, child.WorktreePath = session.Context.Branch, session.Context.CWD
		watch := &domain.DelegationWatch{OperationID: op.ID, Independent: delegation.Independent}
		if in.Origin == domain.InputFollowup {
			watch.FollowupID = op.ID
		}
		saved, e := writeDelegatedChild(tx, child, watch)
		if e != nil {
			return none, e
		}
		if cmd := delegation.Command; cmd != nil && cmd.ClientOperationID != "" {
			if _, e = tx.Exec("INSERT INTO orchestration_operations(id,parent_session_id,digest,body) VALUES(?,?,?,?)", cmd.ClientOperationID, child.ParentSessionID, delegationDigest(*cmd), blob(saved)); e != nil {
				return none, e
			}
		}
	}
	return op, s.commit(tx)
}
func (s *Store) SetOperation(id string, state domain.OperationState, message string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	op, err := operation(s.db, id)
	if err != nil {
		return err
	}
	if op.State == "abandoned" && state != "abandoned" {
		return errors.New("执行实例已退休，原结果未确认")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = setOperation(tx, op, state, message); err != nil {
		return err
	}
	if state == domain.OperationConfirmed && (op.Kind == ordinarySubmissionKind || op.Kind == steerSubmissionKind) {
		if err = saveInputStatus(tx, op.SessionID, op.ID, "", "sent"); err != nil {
			return err
		}
	}
	return s.commit(tx)
}

func setOperation(tx *sql.Tx, op domain.Operation, state domain.OperationState, message string) error {
	op.State, op.Error = state, message
	var err error
	if op.Kind == "compact" {
		if err = settleContextAction(tx, &op); err != nil {
			return err
		}
		state, message = op.State, op.Error
	}
	if _, err = tx.Exec("UPDATE operations SET state=?,error=? WHERE id=?", state, message, op.ID); err != nil {
		return err
	}
	if state == "indeterminate" && op.Kind != "compact" {
		session, e := load[domain.Session](tx.QueryRow("SELECT body FROM sessions WHERE id=?", op.SessionID))
		if e != nil {
			return e
		}
		session.Status = "unknown"
		session.Error = "有消息的送达结果尚待核对"
		session.Recovery = nil
		session.Revision++
		if _, err = tx.Exec("UPDATE sessions SET body=? WHERE id=?", blob(session), session.ID); err != nil {
			return err
		}
		if _, err = journal(tx, domain.Event{Type: "session", SessionID: session.ID, Session: &session}); err != nil {
			return err
		}
	}
	if err = queueOutcome(tx, op); err != nil {
		return err
	}
	if _, err = journal(tx, domain.Event{Type: "operation", SessionID: op.SessionID, Operation: &op}); err != nil {
		return err
	}
	return nil
}

func putItem(tx *sql.Tx, sid string, item *domain.Item) error {
	var pos int64
	var body []byte
	var err error
	if item.Kind == "user" && item.SentAt == nil {
		err = tx.QueryRow("SELECT position,body FROM items WHERE session_id=? AND id=?", sid, item.ID).Scan(&pos, &body)
	} else {
		err = tx.QueryRow("SELECT position FROM items WHERE session_id=? AND id=?", sid, item.ID).Scan(&pos)
	}
	if errors.Is(err, sql.ErrNoRows) {
		if err = tx.QueryRow("SELECT COALESCE(MAX(position),0)+1 FROM items WHERE session_id=?", sid).Scan(&pos); err != nil {
			return err
		}
	} else if err != nil {
		return err
	} else if len(body) > 0 {
		var previous domain.Item
		if err := json.Unmarshal(body, &previous); err != nil {
			return err
		}
		item.SentAt = previous.SentAt
		if previous.Kind == "queued" && item.Kind == "user" {
			now := time.Now()
			item.SentAt = &now
		}
	}
	return putItemAt(tx, sid, item, pos)
}
func putItemAt(tx *sql.Tx, sid string, item *domain.Item, pos int64) error {
	item.Order = pos
	_, err := tx.Exec("INSERT INTO items VALUES(?,?,?,?) ON CONFLICT(session_id,id) DO UPDATE SET body=excluded.body", sid, item.ID, pos, blob(item))
	return err
}
func (s *Store) Apply(sid string, e domain.Event) (domain.Event, error) {
	ev, _, err := s.ApplyRuntimeEvent(sid, e)
	return ev, err
}

// Return a committed terminal child for the worker's quiet timer. The durable
// result and the ordinary event journal never depend on the timer.
func (s *Store) ApplyRuntimeEvent(sid string, e domain.Event) (domain.Event, domain.DelegatedChild, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var settled domain.DelegatedChild
	ev, err := s.applyWithDelegation(sid, e, &settled)
	return ev, settled, err
}

func (s *Store) applyLocked(sid string, e domain.Event) (domain.Event, error) {
	return s.applyWithDelegation(sid, e, nil)
}

func (s *Store) applyWithDelegation(sid string, e domain.Event, settled *domain.DelegatedChild) (domain.Event, error) {
	e.SessionID = sid
	tx, err := s.db.Begin()
	if err != nil {
		return e, err
	}
	defer tx.Rollback()
	session, err := load[domain.Session](tx.QueryRow("SELECT body FROM sessions WHERE id=?", sid))
	if err != nil {
		return e, err
	}
	switch e.Type {
	case "goal":
		if e.GoalSource == "" || e.GoalSource != session.ThreadID || equalGoal(session.Goal, e.Goal) {
			return e, nil
		}
		session.Goal = e.Goal
	case "context.usage":
		if e.ContextUsage == nil || e.ContextUsage.TurnID == "" || e.ContextUsage.UsedTokens != nil && *e.ContextUsage.UsedTokens < 0 || e.ContextUsage.LimitTokens != nil && *e.ContextUsage.LimitTokens <= 0 {
			return e, errors.New("invalid context usage")
		}
		newer := true
		if session.ContextUsageAfterTurnOrder > 0 {
			var order int64
			if err = tx.QueryRow("SELECT COALESCE((SELECT json_extract(body,'$.order') FROM turns WHERE session_id=? AND id=?),0)", sid, e.ContextUsage.TurnID).Scan(&order); err != nil {
				return e, err
			}
			newer = order > session.ContextUsageAfterTurnOrder
		}
		if previous := session.ContextUsage; previous != nil && previous.TurnID != e.ContextUsage.TurnID {
			var before, after int64
			if err = tx.QueryRow(`SELECT COALESCE((SELECT json_extract(body,'$.order') FROM turns WHERE session_id=? AND id=?),0), COALESCE((SELECT json_extract(body,'$.order') FROM turns WHERE session_id=? AND id=?),0)`, sid, previous.TurnID, sid, e.ContextUsage.TurnID).Scan(&before, &after); err != nil {
				return e, err
			}
			newer = newer && (before == 0 || after == 0 || after >= before)
		}
		if newer {
			session.ContextUsage = e.ContextUsage
		}
		e.ContextUsage = session.ContextUsage
	case "session.title":
		if strings.TrimSpace(e.Text) == "" {
			return e, errors.New("empty session title")
		}
		session.SourceTitle = e.Text
		if !session.TitleOverride {
			if session.Title != e.Text {
				session.TitleRevision++
			}
			session.Title = e.Text
		}
	case "plan", "plan.text":
		if e.Plan == nil || e.Plan.TurnID == "" {
			return e, errors.New("missing plan or turn identity")
		}
		previous, _ := load[domain.Plan](tx.QueryRow("SELECT body FROM plans WHERE session_id=?", sid))
		if e.Type == "plan.text" {
			if previous.TurnID != e.Plan.TurnID {
				previous = domain.Plan{TurnID: e.Plan.TurnID}
			}
			previous.Narrative = e.Text
			e.Plan = &previous
			e.Type, e.Text = "plan", ""
		} else if previous.TurnID == e.Plan.TurnID {
			e.Plan.Narrative = previous.Narrative
		}
		if _, err = tx.Exec("INSERT INTO plans VALUES(?,?) ON CONFLICT(session_id) DO UPDATE SET body=excluded.body", sid, blob(e.Plan)); err != nil {
			return e, err
		}
	case "session":
		if e.Session == nil || e.Session.ID != sid {
			return e, errors.New("invalid session event")
		}
		completion := session.Completion
		if session.ThreadID != e.Session.ThreadID {
			completion = nil
		}
		recovery := session.Recovery
		guard, guardedError := session.ExecutionGuard, session.Error
		revision := session.Revision
		title := session.Title
		branch, head, changed := session.GitBranch, session.GitHead, session.ContextChanged
		archived, override, sourceTitle, titleRevision := session.Archived, session.TitleOverride, session.SourceTitle, session.TitleRevision
		archivedAt := session.ArchivedAt
		lineage := session.Lineage
		backgroundCompact := session.BackgroundCompact
		autoApproval := session.AutoApprovalID
		orchestrationEnabled := session.OrchestrationEnabled
		goal := session.Goal
		if session.ThreadID != e.Session.ThreadID {
			goal = nil
		}
		contextUsage := session.ContextUsage
		contextAction := session.ContextAction
		contextUsageAfter := session.ContextUsageAfterTurnOrder
		if session.ThreadID != e.Session.ThreadID || session.Config.Model != e.Session.Config.Model {
			contextUsage = nil
		}
		session = *e.Session
		session.Lineage = lineage
		session.BackgroundCompact = backgroundCompact
		session.AutoApprovalID = autoApproval
		session.OrchestrationEnabled = orchestrationEnabled
		session.Completion = completion
		session.Goal = goal
		session.ContextAction = contextAction
		if a := session.ContextAction; a != nil && a.State.Active() && session.Status == "unknown" {
			a.State = "unknown"
			a.Error = "压缩结果尚未确认"
		}
		session.ContextUsage = contextUsage
		session.ContextUsageAfterTurnOrder = contextUsageAfter
		session.Recovery = recovery
		session.ExecutionGuard = guard
		if guard != "" {
			session.Status, session.Error = "unknown", guardedError
		}
		session.Title = title
		session.Archived, session.TitleOverride, session.SourceTitle = archived, override, sourceTitle
		session.ArchivedAt = archivedAt
		session.TitleRevision = titleRevision
		session.GitBranch, session.GitHead, session.ContextChanged = branch, head, changed
		if session.Revision < revision {
			session.Revision = revision
		}
	case "session.git":
		if e.Session == nil || e.Session.ID != sid {
			return e, errors.New("invalid Git context event")
		}
		if session.ContextChanged || e.Session.ContextChanged {
			q, err := readQueue(tx, sid)
			if err != nil {
				return e, err
			}
			if len(q.Items) > 0 && !q.Paused {
				if _, _, err = pauseQueue(tx, sid, "执行分支已改变"); err != nil {
					return e, err
				}
			}
		}
		session.GitBranch = e.Session.GitBranch
		session.GitHead = e.Session.GitHead
		session.ContextChanged = e.Session.ContextChanged
		e.Type = "session"
	case "work.upsert", "work.item":
		if err = applyWork(tx, sid, &e); err != nil {
			return e, err
		}
		if _, err = s.settleReplyCompletion(tx, &session, false); err != nil {
			return e, err
		}
	case "item.upsert":
		if e.Item == nil {
			return e, errors.New("missing item")
		}
		// A delayed delta/start cannot revive a stream that authoritative history
		// already discarded. A completed source item may still confirm it later.
		previous, readErr := load[domain.Item](tx.QueryRow("SELECT body FROM items WHERE session_id=? AND id=?", sid, e.Item.ID))
		if readErr != nil && !errors.Is(readErr, sql.ErrNoRows) {
			return e, readErr
		}
		if previous.Status == "superseded" && previous.Final && !e.Item.Final {
			return e, nil
		}
		normalizeDelegationHistory(e.Item)
		if session.Lineage.IsDelegated() {
			now := time.Now().UTC()
			e.Item.ObservedAt = &now
		}
		e.Item.ActivityOrder = previous.ActivityOrder
		if e.ActivityStart && !e.Item.Final && errors.Is(readErr, sql.ErrNoRows) {
			if err = tx.QueryRow("SELECT COALESCE(MAX(sequence),0)+1 FROM journal").Scan(&e.Item.ActivityOrder); err != nil {
				return e, err
			}
		}
		if e.Item.WorkID != "" {
			if e.Item.Kind != "request_result" {
				return e, errors.New("unsupported sourced item")
			}
			if err = requestWork(tx, session, domain.PendingRequest{WorkID: e.Item.WorkID, TurnID: e.Item.TurnID}); err != nil {
				return e, err
			}
		}
		if err = putItem(tx, sid, e.Item); err != nil {
			return e, err
		}
		if err = mirrorRequestWork(tx, sid, &e, *e.Item); err != nil {
			return e, err
		}
	case "item.delta":
		item, readErr := load[domain.Item](tx.QueryRow("SELECT body FROM items WHERE session_id=? AND id=?", sid, e.ItemID))
		if readErr != nil {
			return e, readErr
		}
		if item.Final {
			return e, nil
		}
		item.Text += e.Text
		if session.Lineage.IsDelegated() {
			now := time.Now().UTC()
			item.ObservedAt = &now
		}
		if clipped := domain.ClipDisplayText(item.Text, 160<<10); clipped != item.Text {
			item.Text, item.Truncated, item.Final = clipped, true, true
		}
		if err = putItem(tx, sid, &item); err != nil {
			return e, err
		}
		e.Item = &item
		e.Type = "item.upsert"
		e.Text = ""
	case "request.open", "request.resolve":
		if e.Request == nil {
			return e, errors.New("missing request")
		}
		request := *e.Request
		e.Request = &request
		if err = validateRequest(tx, session, &e); err != nil {
			return e, err
		}
		e.Request.SessionID = sid
		if _, err = tx.Exec("INSERT INTO requests VALUES(?,?,?) ON CONFLICT(session_id,id) DO UPDATE SET body=excluded.body", sid, e.Request.ID, blob(e.Request)); err != nil {
			return e, err
		}
		anchor := domain.Item{WorkID: e.Request.WorkID, ID: "request:" + e.Request.ID, TurnID: e.Request.TurnID, Kind: "request", Text: e.Request.Title, Status: string(e.Request.State), Final: e.Request.State != "pending"}
		if e.Type == "request.resolve" && e.AutomaticallyApproved && (e.Request.Kind == "approval" || e.Request.Kind == "permissions") && e.Request.State == domain.RequestResolved {
			anchor.Presentation = domain.AutomaticApprovalPresentation
		}
		if err = putItem(tx, sid, &anchor); err != nil {
			return e, err
		}
		e.Item = &anchor
		if err = mirrorRequestWork(tx, sid, &e, anchor); err != nil {
			return e, err
		}
	case "prompt.suggestion":
		// Suggestions are advisory. Never change the revision used for edits,
		// forks and retries. An empty update explicitly withdraws a suggestion.
		if !session.CanSuggest(e.SuggestionTurnID) {
			if e.SuggestionUsage == nil {
				return domain.Event{}, nil
			}
			e.PromptSuggestion = ""
		}
		e.PromptSuggestion = strings.TrimSpace(domain.ClipDisplayText(e.PromptSuggestion, 512))
		e, err = journal(tx, e)
		if err != nil {
			return e, err
		}
		return e, s.commit(tx)
	case "turn":
		if e.Turn == nil {
			return e, errors.New("missing turn")
		}
		previous, readErr := load[domain.Turn](tx.QueryRow("SELECT body FROM turns WHERE session_id=? AND id=?", sid, e.Turn.ID))
		if readErr != nil && !errors.Is(readErr, sql.ErrNoRows) {
			return e, readErr
		}
		if err = putTurn(tx, sid, e.Turn); err != nil {
			return e, err
		}
		e.TurnEnded = previous.Status.Active() && (e.Turn.Status == "completed" || e.Turn.Status == "failed") && e.Turn.Presentation != "compaction" && e.Turn.StopReason == ""
		settleManagedGoal(&session, e.Turn, e.GoalProgress)
		e.GoalProgress = nil
		if err = s.observeReplyCompletion(tx, &session, previous, *e.Turn); err != nil {
			return e, err
		}
		if session.ExecutionGuard == "" {
			session.Status = e.Turn.Status
			session.Recovery = nil
			session.Error = e.Turn.Error
		}
		var uncertain bool
		if err = tx.QueryRow("SELECT EXISTS(SELECT 1 FROM operations WHERE session_id=? AND state='indeterminate')", sid).Scan(&uncertain); err != nil {
			return e, err
		}
		if uncertain {
			session.Status = "unknown"
			session.Error = "有消息的送达结果尚待核对"
		}
	default:
		return e, fmt.Errorf("unknown domain event: %s", e.Type)
	}
	if err = observeContextAction(tx, &session, &e); err != nil {
		return e, err
	}
	session.Revision++
	if _, err = tx.Exec("UPDATE sessions SET body=? WHERE id=?", blob(session), sid); err != nil {
		return e, err
	}
	e.Session = &session
	e, err = journal(tx, e)
	if err != nil {
		return e, err
	}
	if session.Lineage.IsDelegated() && (e.Type == "request.open" || e.Type == "request.resolve") {
		if err = s.refreshDelegationAttention(tx, sid); err != nil {
			return e, err
		}
	}
	if e.Type == "turn" && e.Turn != nil && session.Lineage.IsDelegated() {
		if err = s.observeDelegation(tx, sid, "", e.Turn.ID, settled); err != nil {
			return e, err
		}
	}
	if session.Lineage.IsDelegated() && (e.Type == "turn" || e.Type == "work.upsert" || e.Type == "request.resolve" || e.Type == "session") {
		if err = s.confirmDelegationStop(tx, sid); err != nil {
			return e, err
		}
		if e.Type == "work.upsert" || e.Type == "request.resolve" {
			if err = s.recheckDelegation(tx, sid, settled); err != nil {
				return e, err
			}
		}
	}
	return e, s.commit(tx)
}
func (s *Store) Snapshot() (domain.Snapshot, error) {
	out := domain.Snapshot{DeviceID: s.deviceID, Generation: s.generation, ObservedAt: time.Now().UTC()}
	var q interface {
		Query(string, ...any) (*sql.Rows, error)
		QueryRow(string, ...any) *sql.Row
	}
	if s.readDB != nil {
		tx, err := s.readDB.BeginTx(context.Background(), &sql.TxOptions{ReadOnly: true})
		if err != nil {
			return out, err
		}
		defer tx.Rollback()
		q = tx
	} else {
		s.mu.Lock()
		defer s.mu.Unlock()
		q = s.db
	}
	var err error
	policy, err := load[domain.ArchivePolicy](q.QueryRow("SELECT body FROM archive_policy WHERE id=1"))
	if err != nil {
		return out, err
	}
	out.ArchivePolicy = &policy
	if err = q.QueryRow("SELECT COALESCE(MAX(sequence),0) FROM journal").Scan(&out.Sequence); err != nil {
		return out, err
	}
	if out.Workspaces, err = rowsOf[domain.Workspace](q, "SELECT body FROM workspaces ORDER BY rowid"); err != nil {
		return out, err
	}
	if out.Sessions, err = rowsOf[domain.Session](q, "SELECT body FROM sessions ORDER BY rowid"); err != nil {
		return out, err
	}
	if out.SessionInputTimes, err = snapshotSessionInputTimesFrom(q); err != nil {
		return out, err
	}
	if out.PendingRequests, err = rowsOf[domain.PendingRequest](q, "SELECT body FROM requests WHERE json_extract(body,'$.state') IN ('pending','submitting')"); err != nil {
		return out, err
	}
	rows, err := q.Query("SELECT id,session_id,state,error,kind FROM operations ORDER BY rowid DESC LIMIT 100")
	if err != nil {
		return out, err
	}
	defer rows.Close()
	out.Operations = []domain.Operation{}
	for rows.Next() {
		var o domain.Operation
		if err = rows.Scan(&o.ID, &o.SessionID, &o.State, &o.Error, &o.Kind); err != nil {
			return out, err
		}
		out.Operations = append(out.Operations, o)
	}
	return out, rows.Err()
}
func (s *Store) Session(id string, after int64, limit int) (domain.SessionDetail, error) {
	reader, close, err := s.historySnapshot()
	if err != nil {
		return domain.SessionDetail{}, err
	}
	defer close()
	return reader.sessionLocked(id, after, limit, nil)
}

// Reversing both sort keys lets SQLite traverse the priority index backwards
// to take the newest active entries first, then the newest terminal entries.
const workRosterRankSQL = `CASE WHEN json_extract(body,'$.state') IN('running','starting','waiting') THEN 1 ELSE 0 END`
const workRosterSQL = `SELECT body FROM works WHERE rowid IN (
	SELECT rowid FROM works WHERE session_id=? ORDER BY ` + workRosterRankSQL + ` DESC, rowid DESC LIMIT 129
) ORDER BY rowid`

func (s *Store) latestCompactionOrderLocked(sessionID string) (int64, error) {
	var turnOrder, itemOrder int64
	if err := s.historyQueries().QueryRow(`SELECT COALESCE(MAX(json_extract(body,'$.order')), 0) FROM turns WHERE session_id=? AND json_extract(body,'$.presentation')='compaction' AND json_extract(body,'$.status')='completed'`, sessionID).Scan(&turnOrder); err != nil {
		return 0, err
	}
	if err := s.historyQueries().QueryRow(`SELECT COALESCE(MAX(json_extract(t.body,'$.order')), 0) FROM items i JOIN turns t ON t.session_id=i.session_id AND t.id=json_extract(i.body,'$.turnId') WHERE i.session_id=? AND json_extract(i.body,'$.kind')='activity' AND json_extract(i.body,'$.presentation')='compaction' AND json_extract(i.body,'$.status')='completed'`, sessionID).Scan(&itemOrder); err != nil {
		return 0, err
	}
	return max(turnOrder, itemOrder), nil
}

func (s *Store) sessionLocked(id string, after int64, limit int, window *domain.HistoryQuery) (domain.SessionDetail, error) {
	out := domain.SessionDetail{}
	var err error
	if limit < 1 || limit > 100 {
		limit = 100
	}
	if out.Session, err = load[domain.Session](s.historyQueries().QueryRow("SELECT body FROM sessions WHERE id=?", id)); err != nil {
		return out, err
	}
	continuation := window != nil && window.WindowFirst > 0
	if !continuation {
		if out.Queue, err = s.queueLocked(id); err != nil {
			return out, err
		}
		plan, planErr := load[domain.Plan](s.historyQueries().QueryRow("SELECT body FROM plans WHERE session_id=?", id))
		if planErr != nil && !errors.Is(planErr, sql.ErrNoRows) {
			return out, planErr
		}
		if planErr == nil {
			out.Plan = &plan
		}
	}
	if window != nil && window.ThreadID != "" && window.ThreadID != out.Session.ThreadID {
		return out, errors.New("会话历史已改变，请重新加载")
	}
	// The client keeps the first chunk's roster throughout this read snapshot.
	if !continuation {
		if out.CompactedThrough, err = s.latestCompactionOrderLocked(id); err != nil {
			return out, err
		}
		if out.Works, err = rowsOf[domain.WorkActivity](s.historyQueries(), workRosterSQL, id); err != nil {
			return out, err
		}
		out.Works, out.WorksTruncated = domain.LimitWorkRoster(out.Works)
		if out.DelegatedChildren, err = rowsOf[domain.DelegatedChild](s.historyQueries(), "SELECT body FROM delegated_children WHERE parent_session_id=? ORDER BY rowid", id); err != nil {
			return out, err
		}
	}
	queryItems := "SELECT body FROM items WHERE session_id=? AND position>? AND json_extract(body,'$.kind')!='queued' ORDER BY position LIMIT ?"
	itemArgs := []any{id, after, limit + 1}
	backwards := false
	rounds := window != nil && window.Rounds > 0
	startsMidRound := rounds && window.WindowFirst == 0 && window.After > 0
	if rounds {
		q := *window
		q.WindowFirst, q.WindowLast, err = s.historyRoundRangeLocked(q)
		if err != nil {
			return out, err
		}
		window = &q
		queryItems = "SELECT body FROM items WHERE " + historyVisibleSQL + " AND position>=? AND position<=? AND position>? ORDER BY position"
		itemArgs = []any{id, q.WindowFirst, q.WindowLast, q.After}
		if q.TailFirst {
			end := q.WindowLast
			if continuation {
				end = q.Before - 1
			}
			queryItems = "SELECT body FROM items WHERE " + historyVisibleSQL + " AND position>=? AND position<=? ORDER BY position DESC"
			itemArgs = []any{id, q.WindowFirst, end}
			backwards = true
		}
	} else if window != nil {
		queryItems, itemArgs, backwards, err = s.historyItemsQueryLocked(*window, limit)
		if err != nil {
			return out, err
		}
	}
	if rounds {
		budget := 512 << 10
		if window.TailFirst && !continuation {
			budget = 128 << 10
		}
		out.Items, err = s.historyRoundChunkLocked(queryItems, itemArgs, budget)
	} else {
		out.Items, err = rowsOf[domain.Item](s.historyQueries(), queryItems, itemArgs...)
	}
	if err != nil {
		return out, err
	}
	if !rounds && len(out.Items) > limit {
		out.HasMore = true
		out.Items = out.Items[:limit]
	}
	if backwards {
		slices.Reverse(out.Items)
	}
	contextID := ""
	if window != nil && len(out.Items) > 0 && (!rounds || startsMidRound) {
		first := out.Items[0]
		position := first.Order
		boundary := historyPromptSQL
		if rounds {
			var err error
			position, _, err = s.historyRoundAt(id, first.Order)
			if err != nil {
				return out, err
			}
			if position > first.Order {
				position = 0 // The marker is already part of the current round.
			}
			boundary = historyRoundMarkerSQL
		}
		if position != 0 {
			context, e := load[domain.Item](s.historyQueries().QueryRow("SELECT body FROM items WHERE session_id=? AND position<=? AND "+boundary+" ORDER BY position DESC LIMIT 1", id, position))
			if e != nil && !errors.Is(e, sql.ErrNoRows) {
				return out, e
			}
			if e == nil && context.ID != first.ID {
				contextID = context.ID
				out.Items = append([]domain.Item{context}, out.Items...)
			}
		}
	}

	for i := range out.Items {
		normalizeDelegationHistory(&out.Items[i])
	}
	seenRequests := make(map[string]struct{})
	seenTurns := make(map[string]struct{})
	requestIDs := []string{}
	turnIDs := []string{}
	for _, item := range out.Items {
		if item.Kind == "request" {
			reqID := strings.TrimPrefix(item.ID, "request:")
			if _, ok := seenRequests[reqID]; !ok {
				seenRequests[reqID] = struct{}{}
				requestIDs = append(requestIDs, reqID)
			}
		}
		if item.TurnID != "" {
			if _, ok := seenTurns[item.TurnID]; !ok {
				seenTurns[item.TurnID] = struct{}{}
				turnIDs = append(turnIDs, item.TurnID)
			}
		}
	}
	queryIDs := func(table string, ids []string, active string) (string, []any) {
		if len(ids) == 0 {
			return "SELECT body FROM " + table + " WHERE session_id=? AND (" + active + ") ORDER BY rowid", []any{id}
		}
		slots := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
		args := make([]any, 0, len(ids)+2)
		args = append(args, id)
		for _, v := range ids {
			args = append(args, v)
		}
		args = append(args, id)
		return "SELECT body FROM " + table + " WHERE rowid IN (SELECT rowid FROM " + table +
			" WHERE session_id=? AND id IN (" + slots + ") UNION SELECT rowid FROM " + table +
			" WHERE session_id=? AND " + active + ") ORDER BY rowid", args
	}
	query, args := queryIDs("requests", requestIDs, "json_extract(body,'$.state') IN ('pending','submitting')")
	requests, err := rowsOf[domain.PendingRequest](s.historyQueries(), query, args...)
	if err != nil {
		return out, err
	}
	query, args = queryIDs("turns", turnIDs, "json_extract(body,'$.status')='running'")
	turns, err := rowsOf[domain.Turn](s.historyQueries(), query, args...)
	if err != nil {
		return out, err
	}
	for i := range out.Items {
		if itemMayExceedBudget(out.Items[i], 256<<10) && len(blob(out.Items[i])) > 256<<10 {
			out.Items[i].Text = strings.ToValidUTF8(out.Items[i].Text[:min(len(out.Items[i].Text), 128<<10)], "�") + "\n[Output too large for a history page; showing a bounded preview]"
			out.Items[i].Truncated = true
			if len(out.Items[i].Name) > 4<<10 {
				out.Items[i].Name = domain.ClipDisplayText(out.Items[i].Name, 4<<10)
			}
		}
	}
	for {
		requestSet := map[string]bool{}
		turnSet := map[string]bool{}
		for _, item := range out.Items {
			if item.Kind == "request" {
				requestSet[strings.TrimPrefix(item.ID, "request:")] = true
			}
			turnSet[item.TurnID] = true
		}
		out.Requests = nil
		out.Turns = nil
		for _, r := range requests {
			if requestSet[r.ID] || r.State.AwaitingResolution() {
				out.Requests = append(out.Requests, r)
			}
		}
		for _, t := range turns {
			if turnSet[t.ID] || t.Status == "running" {
				out.Turns = append(out.Turns, t)
			}
		}
		budget := 768 << 10
		if window != nil {
			budget -= 4096
		}
		encodedSize := len(blob(out))
		if encodedSize <= budget {
			break
		}
		if len(out.Items) <= 1 {
			return out, errors.New("session metadata exceeds history page budget")
		}
		if backwards && rounds {
			// Reverse chunks must remain contiguous, including user messages.
			out.Items = out.Items[1:]
		} else if backwards {
			at := 0
			if contextID != "" {
				at = 1
			}
			if out.Items[at].Kind == "user" {
				if contextID != "" {
					out.Items = out.Items[1:]
				}
				contextID = out.Items[0].ID
				at = 1
			}
			if len(out.Items) <= at+1 {
				return out, errors.New("session metadata exceeds history page budget")
			}
			out.Items = slices.Delete(out.Items, at, at+1)
		} else {
			drop := 1
			if excess := encodedSize - budget; len(out.Items) > 4 && excess > 0 {
				est := excess * len(out.Items) / (2 * encodedSize)
				if est > drop {
					drop = min(est, len(out.Items)-1)
				}
			}
			out.Items = out.Items[:len(out.Items)-drop]
		}
		out.HasMore = true
	}
	if window != nil {
		out.History, err = s.historyWindowLocked(id, out.Items, contextID)
		if err != nil {
			return out, err
		}
		if rounds && window.WindowFirst > 0 {
			out.History.WindowFirst, out.History.WindowLast = window.WindowFirst, window.WindowLast
			if err = s.historyQueries().QueryRow("SELECT EXISTS(SELECT 1 FROM items WHERE "+historyVisibleSQL+" AND position<?), EXISTS(SELECT 1 FROM items WHERE "+historyVisibleSQL+" AND position>?)", id, window.WindowFirst, id, window.WindowLast).Scan(&out.History.Older, &out.History.Newer); err != nil {
				return out, err
			}
		}
		out.HasMore = out.History.Older
		// Tool summaries are small, but still belong to the transport budget.
		if len(blob(out)) > 768<<10 {
			return out, errors.New("session metadata exceeds history page budget")
		}
	}

	err = s.historyQueries().QueryRow("SELECT COALESCE(MAX(sequence),0) FROM journal").Scan(&out.Sequence)
	return out, err
}
func (s *Store) JournalSequence() (int64, error) {
	if s.readDB != nil {
		var sequence int64
		err := s.readDB.QueryRow("SELECT COALESCE(MAX(sequence),0) FROM journal").Scan(&sequence)
		return sequence, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var sequence int64
	err := s.db.QueryRow("SELECT COALESCE(MAX(sequence),0) FROM journal").Scan(&sequence)
	return sequence, err
}

func (s *Store) Events(after int64, limit int) ([]domain.Event, error) {
	if limit < 1 || limit > 250 {
		limit = 100
	}
	if compacted := s.compactedBefore.Load(); compacted > 0 && after < compacted {
		return nil, errors.New("snapshot required: journal compacted")
	}
	var rows *sql.Rows
	var err error
	if s.readDB != nil {
		tx, txErr := s.readDB.BeginTx(context.Background(), &sql.TxOptions{ReadOnly: true})
		if txErr != nil {
			return nil, txErr
		}
		defer tx.Rollback()
		var compacted int64
		if scanErr := tx.QueryRow("SELECT compacted_before FROM journal_meta WHERE id=1").Scan(&compacted); scanErr == nil && compacted > 0 && after < compacted {
			return nil, errors.New("snapshot required: journal compacted")
		}
		rows, err = tx.Query("SELECT sequence,body FROM journal WHERE sequence>? ORDER BY sequence LIMIT ?", after, limit)
	} else {
		s.mu.Lock()
		defer s.mu.Unlock()
		rows, err = s.db.Query("SELECT sequence,body FROM journal WHERE sequence>? ORDER BY sequence LIMIT ?", after, limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.Event{}
	for rows.Next() {
		var e domain.Event
		var b []byte
		if err = rows.Scan(&e.Sequence, &b); err != nil {
			return nil, err
		}
		seq := e.Sequence
		if err = json.Unmarshal(b, &e); err != nil {
			return nil, err
		}
		if e.Item != nil {
			normalizeDelegationHistory(e.Item)
		}
		e.Sequence = seq
		out = append(out, e)
	}
	return out, rows.Err()
}

// Recover never dispatches saved input. An old dispatch may already have caused an external effect.
func (s *Store) Recover() error {
	if err := s.WithdrawCompletion(""); err != nil {
		return err
	}
	s.mu.Lock()
	_, reloadErr := s.db.Exec(`UPDATE session_reloads SET body=json_set(body,'$.state','failed','$.error','重新加载期间执行服务重启；未发送消息，可重新操作') WHERE json_extract(body,'$.state')='running'`)
	s.mu.Unlock()
	if reloadErr != nil {
		return reloadErr
	}
	// A title-only model request interrupted by worker death is not replayed.
	// Pending requests remain safe to start; a running one retains its fallback.
	s.mu.Lock()
	_, titleErr := s.db.Exec("UPDATE title_jobs SET state=? WHERE state=?", titleFailed, titleRunning)
	if titleErr == nil {
		_, titleErr = s.db.Exec(`UPDATE sessions SET body=json_remove(body,'$.titleGenerating') WHERE json_extract(body,'$.titleGenerating')=1 AND id NOT IN (SELECT session_id FROM title_jobs WHERE state=?)`, titlePending)
	}
	s.mu.Unlock()
	if titleErr != nil {
		return titleErr
	}
	s.mu.Lock()
	if _, err := s.db.Exec("UPDATE received_submissions SET input=NULL,error=? WHERE input IS NOT NULL", submissionPreparationRestartError); err != nil {
		s.mu.Unlock()
		return err
	}
	if _, err := s.db.Exec(`UPDATE history_operations SET body=json_set(body,'$.state','failed','$.error','操作在确认分叉前中断，原会话保持不变，可重新尝试') WHERE json_extract(body,'$.state')='prepared'`); err != nil {
		s.mu.Unlock()
		return err
	}
	rows, err := s.db.Query("SELECT id,kind,state FROM operations WHERE state IN ('accepted','dispatched')")
	if err != nil {
		s.mu.Unlock()
		return err
	}
	var pending []domain.Operation
	for rows.Next() {
		var op domain.Operation
		if err = rows.Scan(&op.ID, &op.Kind, &op.State); err != nil {
			break
		}
		pending = append(pending, op)
	}
	if err == nil {
		err = rows.Err()
	}
	rows.Close()
	s.mu.Unlock()
	if err != nil {
		return err
	}
	for _, op := range pending {
		if unhanded(op) {
			err = s.RejectUnhandedInput(op.ID, "执行服务在把消息交给 Agent 前重启，输入已保留")
		} else {
			err = s.SetOperation(op.ID, "indeterminate", "Worker restarted before external acceptance was confirmed")
		}
		if err != nil {
			return err
		}
	}
	if err := s.repairConfirmedInputItems(); err != nil {
		return err
	}
	snapshot, err := s.Snapshot()
	if err != nil {
		return err
	}
	for _, session := range snapshot.Sessions {
		if _, err = s.PauseQueue(session.ID, "worker restarted"); err != nil {
			return err
		}
		unsettled, e := s.HasUnsettledOperation(session.ID)
		if e != nil {
			return e
		}
		managedStepLost := session.Goal.Managed() && session.Goal.Active() && session.Goal.RunID != ""
		if session.Status.Active() || unsettled || managedStepLost {
			if managedStepLost {
				if err := s.BlockManagedGoal(session.ID, session.Goal.RunID); err != nil {
					return err
				}
			}
			if _, e = s.SetRecovery(session.ID, nil); e != nil {
				return e
			}
			detail, e := s.Session(session.ID, 0, 1)
			if e != nil {
				return e
			}
			for _, turn := range detail.Turns {
				if turn.Status == "running" {
					turn.Status = "unknown"
					turn.Error = "Previous execution needs reconciliation; input was not replayed"
					if _, err = s.Apply(session.ID, domain.Event{Type: "turn", Turn: &turn}); err != nil {
						return err
					}
				}
			}
			session.Status = "unknown"
			session.Error = "Previous execution needs reconciliation; input was not replayed"
			if _, err = s.Apply(session.ID, domain.Event{Type: "session", Session: &session}); err != nil {
				return err
			}
		}
	}
	for _, req := range snapshot.PendingRequests {
		req.State = "invalidated"
		req.Revision++
		if _, err = s.Apply(req.SessionID, domain.Event{Type: "request.resolve", Request: &req}); err != nil {
			return err
		}
	}
	return s.recoverDelegationDeliveries()
}

// IsLatestCompletedTurn deliberately selects the newest turn before checking
// its status. A stopped or failed turn supersedes earlier feedback as well.
func (s *Store) IsLatestCompletedTurn(sessionID, turnID string) bool {
	reader, close, err := s.historySnapshot()
	if err != nil {
		return false
	}
	defer close()
	turn, err := load[domain.Turn](reader.historyQueries().QueryRow("SELECT body FROM turns WHERE session_id=? ORDER BY json_extract(body,'$.order') DESC LIMIT 1", sessionID))
	return err == nil && turn.ID == turnID && turn.Status == domain.ExecutionCompleted
}
