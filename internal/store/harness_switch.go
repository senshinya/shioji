package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"shioji/internal/domain"
)

// HarnessSwitchPlan is the durable plan persisted alongside a cross-harness
// submission so dispatch can decide Resume+delta vs Create+full, and roll back
// cleanly if launch fails before native transport delivery.
type HarnessSwitchPlan struct {
	OperationID             string                        `json:"operationId"`
	SessionID               string                        `json:"sessionId"`
	FromHarnessID           string                        `json:"fromHarnessId"`
	FromHarnessName         string                        `json:"fromHarnessName,omitempty"`
	ToHarnessID             string                        `json:"toHarnessId"`
	ToHarnessName           string                        `json:"toHarnessName,omitempty"`
	PrevThreadID            string                        `json:"prevThreadId,omitempty"`
	PrevConfig              domain.RunConfig              `json:"prevConfig"`
	PrevUsageAfterTurnOrder int64                         `json:"prevUsageAfterTurnOrder,omitempty"`
	HadPrevFromBinding      bool                          `json:"hadPrevFromBinding,omitempty"`
	PrevFromBinding         domain.SessionHarnessBinding  `json:"prevFromBinding,omitempty"`
	TargetHadBinding        bool                          `json:"targetHadBinding,omitempty"`
	TargetThreadID          string                        `json:"targetThreadId,omitempty"`
	HandoffMode             string                        `json:"handoffMode"` // "full" | "delta"
	HandoffAfterOrder       int64                         `json:"handoffAfterOrder,omitempty"`
	MaxTurnOrder            int64                         `json:"maxTurnOrder,omitempty"`
	NoticeOrder             int64                         `json:"noticeOrder,omitempty"`
	AppliedNotice           bool                          `json:"appliedNotice,omitempty"`
}

func (s *Store) AcceptForHarnessSwitch(in domain.Submission, harnessID, fromHarnessName, toHarnessName string, launch domain.LaunchContext) (domain.Operation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.acceptLockedWithSwitch(in, 0, false, harnessID, false, nil, [2]string{fromHarnessName, toHarnessName}, nil, launch)
}

// AcceptQueuedHarnessSwitch claims the exact queued input and records the
// reversible handoff in the same transaction.
func (s *Store) AcceptQueuedHarnessSwitch(in domain.Submission, revision int64, immediate bool, fromName, toName string, launch domain.LaunchContext) (domain.Operation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.acceptLockedWithSwitch(in, revision, immediate, in.HarnessID, false, nil, [2]string{fromName, toName}, nil, launch)
}

func (s *Store) SessionHarnessBinding(sessionID, harnessID string) (domain.SessionHarnessBinding, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return loadHarnessBinding(s.db, sessionID, harnessID)
}

func (s *Store) SessionHarnessBindings(sessionID string) ([]domain.SessionHarnessBinding, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query(`SELECT session_id, harness_id, thread_id, last_synced_turn_order, invalidated, updated_at
		FROM session_harness_bindings WHERE session_id=? ORDER BY updated_at DESC`, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.SessionHarnessBinding
	for rows.Next() {
		var b domain.SessionHarnessBinding
		var inv int
		var updated string
		if err := rows.Scan(&b.SessionID, &b.HarnessID, &b.ThreadID, &b.LastSyncedTurnOrder, &inv, &updated); err != nil {
			return nil, err
		}
		b.Invalidated = inv != 0
		b.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updated)
		out = append(out, b)
	}
	return out, rows.Err()
}

func (s *Store) PendingHarnessSwitch(operationID string) (HarnessSwitchPlan, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return loadHarnessSwitch(s.db, operationID)
}

// UpsertHarnessBinding records or refreshes a harness's native thread binding.
func (s *Store) UpsertHarnessBinding(b domain.SessionHarnessBinding) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if b.UpdatedAt.IsZero() {
		b.UpdatedAt = time.Now().UTC()
	}
	return saveHarnessBinding(s.db, b)
}

// MarkHarnessBindingInvalidated marks a harness binding unusable (for example
// after Resume fails and dispatch falls back to Create + full handoff).
func (s *Store) MarkHarnessBindingInvalidated(sessionID, harnessID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`UPDATE session_harness_bindings SET invalidated=1, updated_at=? WHERE session_id=? AND harness_id=?`,
		time.Now().UTC().Format(time.RFC3339Nano), sessionID, harnessID)
	return err
}

func loadHarnessBinding(q interface{ QueryRow(string, ...any) *sql.Row }, sessionID, harnessID string) (domain.SessionHarnessBinding, bool, error) {
	var b domain.SessionHarnessBinding
	var inv int
	var updated string
	err := q.QueryRow(`SELECT session_id, harness_id, thread_id, last_synced_turn_order, invalidated, updated_at
		FROM session_harness_bindings WHERE session_id=? AND harness_id=?`, sessionID, harnessID).
		Scan(&b.SessionID, &b.HarnessID, &b.ThreadID, &b.LastSyncedTurnOrder, &inv, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return b, false, nil
	}
	if err != nil {
		return b, false, err
	}
	b.Invalidated = inv != 0
	b.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updated)
	return b, true, nil
}

func saveHarnessBinding(exec interface {
	Exec(string, ...any) (sql.Result, error)
}, b domain.SessionHarnessBinding) error {
	inv := 0
	if b.Invalidated {
		inv = 1
	}
	ts := b.UpdatedAt
	if ts.IsZero() {
		ts = time.Now().UTC()
	}
	_, err := exec.Exec(`INSERT INTO session_harness_bindings(session_id,harness_id,thread_id,last_synced_turn_order,invalidated,updated_at)
		VALUES(?,?,?,?,?,?)
		ON CONFLICT(session_id,harness_id) DO UPDATE SET
			thread_id=excluded.thread_id,
			last_synced_turn_order=excluded.last_synced_turn_order,
			invalidated=excluded.invalidated,
			updated_at=excluded.updated_at`,
		b.SessionID, b.HarnessID, b.ThreadID, b.LastSyncedTurnOrder, inv, ts.UTC().Format(time.RFC3339Nano))
	return err
}

func loadHarnessSwitch(q interface{ QueryRow(string, ...any) *sql.Row }, operationID string) (HarnessSwitchPlan, bool, error) {
	var raw []byte
	var plan HarnessSwitchPlan
	err := q.QueryRow("SELECT body FROM session_harness_switches WHERE operation_id=?", operationID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return plan, false, nil
	}
	if err != nil {
		return plan, false, err
	}
	if err := json.Unmarshal(raw, &plan); err != nil {
		return plan, false, err
	}
	return plan, true, nil
}

func invalidateHarnessBindingsAfter(tx *sql.Tx, sessionID string, keepOrder int64) error {
	_, err := tx.Exec(`UPDATE session_harness_bindings SET invalidated=1, updated_at=?
		WHERE session_id=? AND last_synced_turn_order>?`,
		time.Now().UTC().Format(time.RFC3339Nano), sessionID, keepOrder)
	return err
}

func prefixHasOtherHarness(q interface{ QueryRow(string, ...any) *sql.Row }, sessionID string, keepOrder int64, currentHarness string) (bool, error) {
	var has bool
	err := q.QueryRow(`SELECT EXISTS(SELECT 1 FROM turns
		WHERE session_id=? AND json_extract(body,'$.order')<=?
		AND COALESCE(json_extract(body,'$.harnessId'),'') NOT IN ('', ?))`,
		sessionID, keepOrder, currentHarness).Scan(&has)
	return has, err
}

func (s *Store) PrefixHasOtherHarness(sessionID string, keepOrder int64, currentHarness string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return prefixHasOtherHarness(s.db, sessionID, keepOrder, currentHarness)
}

// rollbackHarnessSwitch restores session harness, thread, config and bindings
// when a cross-harness submission is definitively rejected before remote start.
func rollbackHarnessSwitch(tx *sql.Tx, opID string, session *domain.Session) error {
	plan, ok, err := loadHarnessSwitch(tx, opID)
	if err != nil || !ok {
		return err
	}
	session.HarnessID = plan.FromHarnessID
	session.ThreadID = plan.PrevThreadID
	session.Config = plan.PrevConfig
	session.ContextUsageAfterTurnOrder = plan.PrevUsageAfterTurnOrder
	if plan.HadPrevFromBinding {
		if err := saveHarnessBinding(tx, plan.PrevFromBinding); err != nil {
			return err
		}
	} else {
		if _, err := tx.Exec("DELETE FROM session_harness_bindings WHERE session_id=? AND harness_id=?", plan.SessionID, plan.FromHarnessID); err != nil {
			return err
		}
	}
	_, err = tx.Exec("DELETE FROM session_harness_switches WHERE operation_id=?", opID)
	return err
}

// finalizeHarnessSwitch commits the target harness binding and appends a quiet
// system notice row to the transcript once the target harness confirms the turn.
func finalizeHarnessSwitch(tx *sql.Tx, opID, turnID string, session domain.Session) error {
	plan, ok, err := loadHarnessSwitch(tx, opID)
	if err != nil || !ok {
		return err
	}
	if session.ThreadID != "" {
		var maxOrder int64
		if err := tx.QueryRow("SELECT COALESCE(MAX(json_extract(body,'$.order')),0) FROM turns WHERE session_id=?", session.ID).Scan(&maxOrder); err != nil {
			return err
		}
		if maxOrder < plan.MaxTurnOrder {
			maxOrder = plan.MaxTurnOrder
		}
		if err := saveHarnessBinding(tx, domain.SessionHarnessBinding{
			SessionID:           session.ID,
			HarnessID:           plan.ToHarnessID,
			ThreadID:            session.ThreadID,
			LastSyncedTurnOrder: maxOrder,
			Invalidated:         false,
			UpdatedAt:           time.Now().UTC(),
		}); err != nil {
			return err
		}
	}
	if !plan.AppliedNotice {
		fromLabel := plan.FromHarnessName
		if fromLabel == "" {
			fromLabel = plan.FromHarnessID
		}
		toLabel := plan.ToHarnessName
		if toLabel == "" {
			toLabel = plan.ToHarnessID
		}
		title := fmt.Sprintf("已切换 Agent · %s → %s", fromLabel, toLabel)
		notice := &domain.Item{
			ID:           "switch:" + opID,
			TurnID:       turnID,
			Kind:         "system",
			Presentation: "system_notice",
			Name:         "已切换 Agent",
			Text:         title,
			Final:        true,
			SystemNotice: &domain.SystemNotice{
				Category: "harness_switch",
				Level:    "info",
				Title:    title,
			},
		}
		if plan.NoticeOrder > 0 {
			if err := putItemAt(tx, session.ID, notice, plan.NoticeOrder); err != nil {
				return err
			}
		} else if err := putItem(tx, session.ID, notice); err != nil {
			return err
		}
		if _, err := journal(tx, domain.Event{Type: "item.upsert", SessionID: session.ID, Item: notice}); err != nil {
			return err
		}
	}
	_, err = tx.Exec("DELETE FROM session_harness_switches WHERE operation_id=?", opID)
	return err
}

// ContextHandoff builds a bounded, provider-neutral ContextHandoff for either a
// cross-harness switch operation (full or delta) or a portable fork's first
// turn. When forceFull is true (e.g., Resume fell back to Create), all prior
// turns up to MaxTurnOrder are included regardless of the saved delta marker.
func (s *Store) ContextHandoff(sessionID, operationID string, forceFull, historyTools bool) (domain.ContextHandoff, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var handoff domain.ContextHandoff
	plan, hasSwitch, err := loadHarnessSwitch(s.db, operationID)
	if err != nil {
		return handoff, err
	}
	if hasSwitch {
		mode := plan.HandoffMode
		afterOrder := plan.HandoffAfterOrder
		if forceFull || mode == "" {
			mode = domain.HandoffModeFull
			afterOrder = 0
		}
		handoff.Mode = mode
		handoff.FromHarnessID = plan.FromHarnessID
		handoff.FromHarness = plan.FromHarnessName
		handoff.ToHarnessID = plan.ToHarnessID
		handoff.MaxTurnOrder = plan.MaxTurnOrder
		handoff.HistoryTools = historyTools
		return s.buildHandoffLocked(sessionID, afterOrder, plan.MaxTurnOrder, handoff)
	}
	// Fallback: check portable fork first-turn semantics.
	session, err := load[domain.Session](s.db.QueryRow("SELECT body FROM sessions WHERE id=?", sessionID))
	if err != nil || !session.PortableFork {
		return handoff, err
	}
	var seeded bool
	err = s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM operations
		WHERE session_id=? AND id!=? AND state IN ('dispatched','confirmed','indeterminate','abandoned')
		AND kind=?)`, sessionID, operationID, ordinarySubmissionKind).Scan(&seeded)
	if err != nil || seeded {
		return handoff, err
	}
	var forkOrder int64
	if err := s.db.QueryRow("SELECT COALESCE(json_extract(body,'$.order'),0) FROM turns WHERE session_id=? AND id=?", sessionID, session.ForkedTurn).Scan(&forkOrder); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return handoff, err
	}
	if forkOrder == 0 {
		if err := s.db.QueryRow("SELECT COALESCE(MAX(json_extract(body,'$.order')),0) FROM turns WHERE session_id=?", sessionID).Scan(&forkOrder); err != nil {
			return handoff, err
		}
	}
	handoff.Mode = domain.HandoffModeFull
	handoff.ToHarnessID = session.HarnessID
	handoff.MaxTurnOrder = forkOrder
	handoff.HistoryTools = historyTools
	return s.buildHandoffLocked(sessionID, 0, forkOrder, handoff)
}

func (s *Store) buildHandoffLocked(sessionID string, afterOrder, maxOrder int64, handoff domain.ContextHandoff) (domain.ContextHandoff, error) {
	if maxOrder <= afterOrder {
		return handoff, nil
	}
	const (
		maxEntries      = 40
		maxTotalBytes   = 48 << 10
		maxEntryBytes   = 6 << 10
		maxToolsPerTurn = 6
		maxChangedFiles = 32
	)
	type turnRow struct {
		id        string
		order     int64
		harnessID string
	}
	tRows, err := s.db.Query(`SELECT id, COALESCE(json_extract(body,'$.order'),0), COALESCE(json_extract(body,'$.harnessId'),'')
		FROM turns WHERE session_id=? AND COALESCE(json_extract(body,'$.order'),0)>? AND COALESCE(json_extract(body,'$.order'),0)<=?
		ORDER BY COALESCE(json_extract(body,'$.order'),0) DESC`, sessionID, afterOrder, maxOrder)
	if err != nil {
		return handoff, err
	}
	var turns []turnRow
	for tRows.Next() {
		var tr turnRow
		if err := tRows.Scan(&tr.id, &tr.order, &tr.harnessID); err != nil {
			tRows.Close()
			return handoff, err
		}
		turns = append(turns, tr)
	}
	tRows.Close()
	if err := tRows.Err(); err != nil {
		return handoff, err
	}
	if len(turns) == 0 {
		return handoff, nil
	}

	remaining := maxTotalBytes
	changedSet := map[string]struct{}{}
	var changedFiles []string
	var entries []domain.HandoffEntry
	includedTurns := 0

	for _, tr := range turns {
		if len(entries) >= maxEntries || remaining <= 0 {
			break
		}
		iRows, err := s.db.Query(`SELECT body FROM items WHERE session_id=? AND json_extract(body,'$.turnId')=? ORDER BY position ASC`, sessionID, tr.id)
		if err != nil {
			return handoff, err
		}
		var userTexts []string
		var assistantTexts []string
		var toolSummaries []string
		for iRows.Next() {
			var raw []byte
			if err := iRows.Scan(&raw); err != nil {
				iRows.Close()
				return handoff, err
			}
			var item domain.Item
			if json.Unmarshal(raw, &item) != nil {
				continue
			}
			for _, f := range item.Files {
				if f.Path != "" {
					if _, exists := changedSet[f.Path]; !exists && len(changedFiles) < maxChangedFiles {
						changedSet[f.Path] = struct{}{}
						changedFiles = append(changedFiles, f.Path)
					}
				}
			}
			switch item.Kind {
			case "user":
				if txt := strings.TrimSpace(item.Text); txt != "" {
					userTexts = append(userTexts, txt)
				}
			case "assistant":
				if txt := strings.TrimSpace(item.Text); txt != "" {
					assistantTexts = append(assistantTexts, txt)
				}
			case "tool":
				if len(toolSummaries) < maxToolsPerTurn {
					summary := summarizeToolItem(item)
					if summary != "" {
						toolSummaries = append(toolSummaries, summary)
					}
				}
			}
		}
		iRows.Close()
		if err := iRows.Err(); err != nil {
			return handoff, err
		}
		var turnEntries []domain.HandoffEntry
		if len(userTexts) > 0 {
			text := strings.Join(userTexts, "\n")
			clipped := domain.ClipDisplayText(text, min(remaining, maxEntryBytes))
			remaining -= len(clipped)
			turnEntries = append(turnEntries, domain.HandoffEntry{
				TurnOrder: tr.order,
				HarnessID: tr.harnessID,
				Role:      "user",
				Text:      clipped,
			})
		}
		if (len(assistantTexts) > 0 || len(toolSummaries) > 0) && remaining > 0 {
			text := strings.Join(assistantTexts, "\n")
			clipped := domain.ClipDisplayText(text, min(remaining, maxEntryBytes))
			remaining -= len(clipped)
			for _, ts := range toolSummaries {
				remaining -= len(ts) + 2
			}
			turnEntries = append(turnEntries, domain.HandoffEntry{
				TurnOrder: tr.order,
				HarnessID: tr.harnessID,
				Role:      "assistant",
				Text:      clipped,
				Tools:     toolSummaries,
			})
		}
		if len(turnEntries) > 0 {
			// Reverse turnEntries before appending because we reverse the full
			// entries slice at the end (turns are scanned newest-to-oldest).
			slices.Reverse(turnEntries)
			entries = append(entries, turnEntries...)
			includedTurns++
		}
	}
	if len(turns) > includedTurns {
		handoff.OmittedTurns = len(turns) - includedTurns
	}
	slices.Reverse(entries)
	handoff.Entries = entries
	handoff.ChangedFiles = changedFiles

	if plan, err := load[domain.Plan](s.db.QueryRow("SELECT body FROM plans WHERE session_id=?", sessionID)); err == nil && len(plan.Steps) > 0 {
		handoff.LatestPlan = &plan
	}
	return handoff, nil
}

func summarizeToolItem(item domain.Item) string {
	name := strings.TrimSpace(item.Name)
	if name == "" {
		name = "tool"
	}
	var detail string
	if len(item.Files) > 0 {
		paths := make([]string, 0, min(len(item.Files), 3))
		for _, f := range item.Files {
			if f.Path != "" {
				paths = append(paths, f.Path)
				if len(paths) == 3 {
					break
				}
			}
		}
		detail = strings.Join(paths, ", ")
	}
	if detail == "" {
		detail = strings.TrimSpace(firstLine(item.Text))
	}
	detail = domain.ClipDisplayText(detail, 120)
	var b strings.Builder
	b.WriteString(name)
	if detail != "" {
		b.WriteString(": ")
		b.WriteString(detail)
	}
	if item.Status != "" && item.Status != "completed" && item.Status != "done" {
		b.WriteString(" (")
		b.WriteString(item.Status)
		b.WriteByte(')')
	}
	return b.String()
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if idx := strings.IndexByte(s, '\n'); idx >= 0 {
		return s[:idx]
	}
	return s
}

// HistoryReader returns a read-only, session-scoped history query handle backed
// by readDB so adapters can serve history tool calls without contending on s.mu.
func (s *Store) HistoryReader(sessionID string, maxTurnOrder int64) domain.HistoryReader {
	db := s.readDB
	if db == nil {
		db = s.db
	}
	return &storeHistoryReader{db: db, sessionID: sessionID, maxTurnOrder: maxTurnOrder}
}

type storeHistoryReader struct {
	db           *sql.DB
	sessionID    string
	maxTurnOrder int64
}

func (r *storeHistoryReader) effectiveMax(reqMax int64) int64 {
	if r.maxTurnOrder > 0 && (reqMax <= 0 || reqMax > r.maxTurnOrder) {
		return r.maxTurnOrder
	}
	return reqMax
}

func (r *storeHistoryReader) ListTurns(q domain.SessionHistoryListQuery) ([]domain.SessionHistoryTurnSummary, error) {
	limit := q.Limit
	if limit <= 0 {
		limit = 30
	}
	if limit > 100 {
		limit = 100
	}
	maxOrder := r.effectiveMax(q.MaxTurnOrder)
	var rows *sql.Rows
	var err error
	if maxOrder > 0 {
		rows, err = r.db.Query(`SELECT id, body FROM turns
			WHERE session_id=? AND COALESCE(json_extract(body,'$.order'),0)>? AND COALESCE(json_extract(body,'$.order'),0)<=?
			ORDER BY COALESCE(json_extract(body,'$.order'),0) ASC LIMIT ?`,
			r.sessionID, q.AfterOrder, maxOrder, limit)
	} else {
		rows, err = r.db.Query(`SELECT id, body FROM turns
			WHERE session_id=? AND COALESCE(json_extract(body,'$.order'),0)>?
			ORDER BY COALESCE(json_extract(body,'$.order'),0) ASC LIMIT ?`,
			r.sessionID, q.AfterOrder, limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.SessionHistoryTurnSummary
	for rows.Next() {
		var turnID string
		var raw []byte
		if err := rows.Scan(&turnID, &raw); err != nil {
			return nil, err
		}
		var turn domain.Turn
		if json.Unmarshal(raw, &turn) != nil {
			continue
		}
		summary := domain.SessionHistoryTurnSummary{
			Order:     turn.Order,
			TurnID:    turn.ID,
			HarnessID: turn.HarnessID,
			Status:    turn.Status,
		}
		iRows, err := r.db.Query(`SELECT body FROM items WHERE session_id=? AND json_extract(body,'$.turnId')=? ORDER BY position ASC`, r.sessionID, turn.ID)
		if err != nil {
			return nil, err
		}
		for iRows.Next() {
			var iraw []byte
			if iRows.Scan(&iraw) != nil {
				continue
			}
			var item domain.Item
			if json.Unmarshal(iraw, &item) != nil {
				continue
			}
			summary.ItemCount++
			switch item.Kind {
			case "user":
				if summary.UserPreview == "" && strings.TrimSpace(item.Text) != "" {
					summary.UserPreview = domain.ClipDisplayText(strings.TrimSpace(item.Text), 200)
				}
			case "assistant":
				if strings.TrimSpace(item.Text) != "" {
					summary.AssistantPreview = domain.ClipDisplayText(strings.TrimSpace(item.Text), 200)
				}
			case "tool":
				summary.ToolCount++
			}
		}
		iRows.Close()
		out = append(out, summary)
	}
	return out, rows.Err()
}

func (r *storeHistoryReader) SearchHistory(q domain.SessionHistorySearchQuery) ([]domain.SessionHistorySearchHit, error) {
	needle := strings.TrimSpace(q.Query)
	if needle == "" {
		return nil, nil
	}
	lowerNeedle := strings.ToLower(needle)
	limit := q.Limit
	if limit <= 0 {
		limit = 15
	}
	if limit > 30 {
		limit = 30
	}
	maxOrder := r.effectiveMax(q.MaxTurnOrder)
	var rows *sql.Rows
	var err error
	if maxOrder > 0 {
		rows, err = r.db.Query(`SELECT COALESCE(json_extract(t.body,'$.order'),0), t.id, COALESCE(json_extract(t.body,'$.harnessId'),''), i.body
			FROM items i JOIN turns t ON t.session_id=i.session_id AND t.id=json_extract(i.body,'$.turnId')
			WHERE i.session_id=? AND COALESCE(json_extract(t.body,'$.order'),0)<=?
			ORDER BY COALESCE(json_extract(t.body,'$.order'),0) DESC, i.position DESC`, r.sessionID, maxOrder)
	} else {
		rows, err = r.db.Query(`SELECT COALESCE(json_extract(t.body,'$.order'),0), t.id, COALESCE(json_extract(t.body,'$.harnessId'),''), i.body
			FROM items i JOIN turns t ON t.session_id=i.session_id AND t.id=json_extract(i.body,'$.turnId')
			WHERE i.session_id=?
			ORDER BY COALESCE(json_extract(t.body,'$.order'),0) DESC, i.position DESC`, r.sessionID)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var hits []domain.SessionHistorySearchHit
	for rows.Next() {
		if len(hits) >= limit {
			break
		}
		var order int64
		var turnID, harnessID string
		var raw []byte
		if err := rows.Scan(&order, &turnID, &harnessID, &raw); err != nil {
			return nil, err
		}
		var item domain.Item
		if json.Unmarshal(raw, &item) != nil {
			continue
		}
		haystack := item.Text
		idx := strings.Index(strings.ToLower(haystack), lowerNeedle)
		if idx < 0 && item.Name != "" {
			if strings.Contains(strings.ToLower(item.Name), lowerNeedle) {
				idx = 0
				if haystack == "" {
					haystack = item.Name
				}
			}
		}
		if idx < 0 {
			continue
		}
		snippet := extractSnippet(haystack, idx, len(needle), 240)
		hits = append(hits, domain.SessionHistorySearchHit{
			TurnOrder: order,
			TurnID:    turnID,
			HarnessID: harnessID,
			Kind:      item.Kind,
			ItemID:    item.ID,
			Name:      item.Name,
			Snippet:   snippet,
		})
	}
	return hits, rows.Err()
}

func (r *storeHistoryReader) ReadTurn(q domain.SessionHistoryReadQuery) (domain.SessionHistoryTurnDetail, error) {
	var detail domain.SessionHistoryTurnDetail
	if q.TurnOrder <= 0 {
		return detail, errors.New("turnOrder must be positive")
	}
	maxOrder := r.effectiveMax(q.MaxTurnOrder)
	if maxOrder > 0 && q.TurnOrder > maxOrder {
		return detail, errors.New("requested turn is outside the readable history range")
	}
	var rawTurn []byte
	err := r.db.QueryRow(`SELECT body FROM turns WHERE session_id=? AND COALESCE(json_extract(body,'$.order'),0)=?`,
		r.sessionID, q.TurnOrder).Scan(&rawTurn)
	if errors.Is(err, sql.ErrNoRows) {
		return detail, errors.New("turn not found")
	}
	if err != nil {
		return detail, err
	}
	var turn domain.Turn
	if err := json.Unmarshal(rawTurn, &turn); err != nil {
		return detail, err
	}
	detail.Order = turn.Order
	detail.TurnID = turn.ID
	detail.HarnessID = turn.HarnessID
	detail.Status = turn.Status

	maxBytes := q.MaxBytes
	if maxBytes <= 0 || maxBytes > 16<<10 {
		maxBytes = 16 << 10
	}
	if maxBytes < 1024 {
		maxBytes = 1024
	}
	remaining := maxBytes

	rows, err := r.db.Query(`SELECT body FROM items WHERE session_id=? AND json_extract(body,'$.turnId')=? ORDER BY position ASC`,
		r.sessionID, turn.ID)
	if err != nil {
		return detail, err
	}
	defer rows.Close()
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return detail, err
		}
		var item domain.Item
		if json.Unmarshal(raw, &item) != nil {
			continue
		}
		if remaining <= 0 {
			detail.Truncated = true
			break
		}
		entry := domain.SessionHistoryItemDetail{
			ID:     item.ID,
			Kind:   item.Kind,
			Name:   item.Name,
			Status: item.Status,
		}
		for _, f := range item.Files {
			if f.Path != "" {
				entry.Files = append(entry.Files, f.Path)
			}
		}
		if item.Kind == "tool" && !q.IncludeToolOutput {
			if entry.Summary == "" {
				entry.Summary = summarizeToolItem(item)
			}
		} else if item.Text != "" {
			clipped := domain.ClipDisplayText(item.Text, remaining)
			if clipped != item.Text {
				detail.Truncated = true
			}
			entry.Text = clipped
		}
		remaining -= len(entry.Text) + len(entry.Summary) + len(entry.Name) + 32
		detail.Items = append(detail.Items, entry)
	}
	return detail, rows.Err()
}

func extractSnippet(text string, matchByte, matchLen, maxLen int) string {
	if len(text) <= maxLen {
		return strings.TrimSpace(text)
	}
	start := matchByte - maxLen/3
	if start < 0 {
		start = 0
	}
	// Avoid splitting UTF-8 rune boundaries.
	for start > 0 && (text[start]&0xc0) == 0x80 {
		start--
	}
	end := start + maxLen
	if end > len(text) {
		end = len(text)
	}
	for end < len(text) && (text[end]&0xc0) == 0x80 {
		end++
	}
	var b strings.Builder
	if start > 0 {
		b.WriteString("…")
	}
	b.WriteString(strings.TrimSpace(text[start:end]))
	if end < len(text) {
		b.WriteString("…")
	}
	return b.String()
}
