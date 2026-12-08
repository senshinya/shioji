package store

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"shioji/internal/domain"
	"shioji/internal/protocol"
)

// checkSessionIdleForMigrationLocked strictly rejects migration/export whenever
// a session is active, indeterminate, awaiting input, has queued/in-flight
// operations, or owns active background work/subagents.
func (s *Store) checkSessionIdleForMigrationLocked(session domain.Session) error {
	if session.Archived {
		return errors.New("请先恢复归档会话再迁移")
	}
	if !session.Status.CanSubmit() || session.Status == domain.ExecutionUnknown || session.ExecutionGuard != "" {
		return errors.New("会话正在执行或状态待核对，请等待空闲后再迁移")
	}
	var pendingRequests bool
	if err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM requests WHERE session_id=? AND json_extract(body,'$.state') IN ('pending','submitting'))`, session.ID).Scan(&pendingRequests); err != nil {
		return err
	}
	if pendingRequests {
		return errors.New("会话存在待处理的审批或提问，请先处理后再迁移")
	}
	var activeOps bool
	if err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM operations WHERE session_id=? AND state IN ('accepted','dispatched','indeterminate'))`, session.ID).Scan(&activeOps); err != nil {
		return err
	}
	if activeOps {
		return errors.New("会话存在进行中或待核对的操作，请等待完成后再迁移")
	}
	var activeWork bool
	if err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM works WHERE session_id=? AND COALESCE(json_extract(body,'$.retired'),0)=0 AND json_extract(body,'$.state') IN ('running','starting','waiting','unknown'))`, session.ID).Scan(&activeWork); err != nil {
		return err
	}
	if activeWork {
		return errors.New("会话存在运行中的子 Agent 或后台任务，请等待结束后再迁移")
	}
	return nil
}

// MigrateSessionWorkspace moves an idle session in-place to another workspace
// on the same device, preserving SessionID, title, turns, and transcript items.
// It updates LaunchContext to the target workspace's primary/additional folders,
// clears stale thread bindings when the working directory changes, and schedules
// retirement of any idle runtime generation bound to the previous workspace.
func (s *Store) MigrateSessionWorkspace(sessionID, targetWorkspaceID string, expectedRevision int64, targetContext domain.LaunchContext, generation string) (domain.Session, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var zero domain.Session
	session, err := load[domain.Session](s.db.QueryRow("SELECT body FROM sessions WHERE id=?", sessionID))
	if err != nil {
		return zero, "", err
	}
	if expectedRevision > 0 && session.Revision != expectedRevision {
		return zero, "", errors.New("会话已变化，请刷新后再试")
	}
	if session.WorkspaceID == targetWorkspaceID {
		return zero, "", errors.New("会话已位于目标工作区")
	}
	if err := s.checkSessionIdleForMigrationLocked(session); err != nil {
		return zero, "", err
	}
	sourceWS, err := load[domain.Workspace](s.db.QueryRow("SELECT body FROM workspaces WHERE id=?", session.WorkspaceID))
	if err != nil {
		return zero, "", err
	}
	targetWS, err := load[domain.Workspace](s.db.QueryRow("SELECT body FROM workspaces WHERE id=?", targetWorkspaceID))
	if err != nil {
		return zero, "", errors.New("目标工作区不存在")
	}
	if targetWS.Archived || targetWS.DeviceID != s.deviceID || len(targetWS.Folders) == 0 {
		return zero, "", errors.New("目标工作区已归档或缺少可用目录")
	}

	prevWorkspaceID := session.WorkspaceID
	prevCWD := session.Context.CWD
	if targetContext.DeviceID == "" {
		targetContext.DeviceID = s.deviceID
	}
	if targetContext.CWD == "" {
		targetContext.CWD = targetWS.Folders[0]
	}
	if len(targetContext.AdditionalDirectories) == 0 && len(targetWS.Folders) > 1 {
		targetContext.AdditionalDirectories = append([]string(nil), targetWS.Folders[1:]...)
	}

	session.WorkspaceID = targetWS.ID
	session.Context = targetContext
	session.GitBranch = targetContext.Branch
	session.GitHead = targetContext.Head
	session.ContextChanged = false
	if prevCWD != targetContext.CWD {
		session.ThreadID = ""
		session.PortableFork = true
	}
	session.Revision++

	tx, err := s.db.Begin()
	if err != nil {
		return zero, "", err
	}
	defer tx.Rollback()

	if prevCWD != targetContext.CWD {
		if _, err := tx.Exec(`UPDATE session_harness_bindings SET invalidated=1, updated_at=? WHERE session_id=?`,
			time.Now().UTC().Format(time.RFC3339Nano), session.ID); err != nil {
			return zero, "", err
		}
	}
	// Append a lightweight chronological system notice so users see when the workspace moved.
	var maxOrder int64
	if err := tx.QueryRow("SELECT COALESCE(MAX(position),0) FROM items WHERE session_id=?", session.ID).Scan(&maxOrder); err != nil {
		return zero, "", err
	}
	noticeTitle := fmt.Sprintf("工作区已迁移 · %s → %s", sourceWS.Name, targetWS.Name)
	notice := domain.Item{
		ID:           domain.NewID(),
		Kind:         "system",
		Presentation: "system_notice",
		Status:       "completed",
		Name:         "工作区已迁移",
		Text:         noticeTitle,
		Final:        true,
		Order:        maxOrder + 1,
		SystemNotice: &domain.SystemNotice{
			Category: "session_migration",
			Level:    "info",
			Title:    noticeTitle,
		},
	}
	if _, err := tx.Exec("INSERT INTO items VALUES(?,?,?,?)", session.ID, notice.ID, notice.Order, blob(notice)); err != nil {
		return zero, "", err
	}
	if _, err := tx.Exec("UPDATE sessions SET body=? WHERE id=?", blob(session), session.ID); err != nil {
		return zero, "", err
	}
	if generation != "" {
		if err := putRuntimeRetirement(tx, RuntimeRetirement{
			SessionID:  session.ID,
			Generation: generation,
			Revision:   session.Revision,
			Reason:     "migrate",
		}); err != nil {
			return zero, "", err
		}
	}
	if _, err := journal(tx, domain.Event{Type: "item.completed", SessionID: session.ID, Item: &notice}); err != nil {
		return zero, "", err
	}
	if _, err := journal(tx, domain.Event{Type: "session", SessionID: session.ID, Session: &session}); err != nil {
		return zero, "", err
	}
	if err := s.commit(tx); err != nil {
		return zero, "", err
	}
	return session, prevWorkspaceID, nil
}

// SessionReferencedAttachments returns all unique Attachment descriptors
// referenced by transcript items in the given session.
func (s *Store) SessionReferencedAttachments(sessionID string) ([]domain.Attachment, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	items, err := rowsOf[domain.Item](s.db, "SELECT body FROM items WHERE session_id=? ORDER BY position ASC", sessionID)
	if err != nil {
		return nil, err
	}
	return collectItemAttachments(items), nil
}

func collectItemAttachments(items []domain.Item) []domain.Attachment {
	seen := map[string]bool{}
	var out []domain.Attachment
	for _, it := range items {
		for _, a := range it.Attachments {
			if a.ID == "" || seen[a.ID] {
				continue
			}
			seen[a.ID] = true
			out = append(out, a)
		}
	}
	return out
}

// ExportSessionHandoff produces a self-contained portable handoff bundle for an
// idle session so a remote device's worker can import it into a workspace.
func (s *Store) ExportSessionHandoff(sessionID string) (protocol.SessionHandoffBundle, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var zero protocol.SessionHandoffBundle
	session, err := load[domain.Session](s.db.QueryRow("SELECT body FROM sessions WHERE id=?", sessionID))
	if err != nil {
		return zero, err
	}
	if err := s.checkSessionIdleForMigrationLocked(session); err != nil {
		return zero, err
	}
	ws, err := load[domain.Workspace](s.db.QueryRow("SELECT body FROM workspaces WHERE id=?", session.WorkspaceID))
	if err != nil {
		return zero, err
	}
	turns, err := rowsOf[domain.Turn](s.db, "SELECT body FROM turns WHERE session_id=? ORDER BY json_extract(body,'$.order') ASC", sessionID)
	if err != nil {
		return zero, err
	}
	items, err := rowsOf[domain.Item](s.db, "SELECT body FROM items WHERE session_id=? ORDER BY position ASC", sessionID)
	if err != nil {
		return zero, err
	}
	return protocol.SessionHandoffBundle{
		SourceDeviceID:      s.deviceID,
		SourceWorkspaceID:   ws.ID,
		SourceWorkspaceName: ws.Name,
		SourceSessionID:     session.ID,
		Session:             session,
		Turns:               turns,
		Items:               items,
		Attachments:         collectItemAttachments(items),
		ExportedAt:          time.Now().UTC(),
	}, nil
}

// ImportSessionHandoff creates a new independent session in targetWorkspaceID
// from a cross-device handoff bundle. It preserves transcript history and
// enables PortableFork first-turn full ContextHandoff on the target device.
func (s *Store) ImportSessionHandoff(targetWorkspaceID string, bundle protocol.SessionHandoffBundle, targetContext domain.LaunchContext, fallbackHarness, targetDeviceName string) (domain.Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var zero domain.Session
	targetWS, err := load[domain.Workspace](s.db.QueryRow("SELECT body FROM workspaces WHERE id=?", targetWorkspaceID))
	if err != nil {
		return zero, errors.New("目标工作区不存在")
	}
	if targetWS.Archived || targetWS.DeviceID != s.deviceID || len(targetWS.Folders) == 0 {
		return zero, errors.New("目标工作区已归档或缺少可用目录")
	}
	if len(bundle.Items) > 100000 || len(bundle.Turns) > 10000 || len(blob(bundle)) > 64<<20 {
		return zero, errors.New("会话交接包超过导入上限")
	}
	title := strings.TrimSpace(bundle.Session.Title)
	if title == "" {
		title = "迁移的会话"
	}
	if len(title) > 4096 {
		title = string([]rune(title)[:1000])
	}
	harnessID := strings.TrimSpace(bundle.Session.HarnessID)
	if harnessID == "" {
		harnessID = fallbackHarness
	}
	if harnessID == "" {
		return zero, errors.New("目标设备缺少可用的 Agent")
	}
	if targetContext.DeviceID == "" {
		targetContext.DeviceID = s.deviceID
	}
	if targetContext.CWD == "" {
		targetContext.CWD = targetWS.Folders[0]
	}
	if len(targetContext.AdditionalDirectories) == 0 && len(targetWS.Folders) > 1 {
		targetContext.AdditionalDirectories = append([]string(nil), targetWS.Folders[1:]...)
	}

	now := time.Now().UTC()
	session := domain.Session{
		ID:             domain.NewID(),
		WorkspaceID:    targetWS.ID,
		Title:          title,
		TitleOverride:  bundle.Session.TitleOverride,
		SourceTitle:    bundle.Session.SourceTitle,
		TitleRevision:  1,
		HarnessID:      harnessID,
		ThreadID:       "",
		PortableFork:   true,
		ForkedFrom:     bundle.SourceSessionID,
		ForkActivityAt: &now,
		Context:        targetContext,
		Config:         bundle.Session.Config,
		Status:         domain.ExecutionCompleted,
		GitBranch:      targetContext.Branch,
		GitHead:        targetContext.Head,
		Revision:       1,
	}

	tx, err := s.db.Begin()
	if err != nil {
		return zero, err
	}
	defer tx.Rollback()

	if _, err := tx.Exec("INSERT INTO sessions VALUES(?,?)", session.ID, blob(session)); err != nil {
		return zero, err
	}
	turns := map[string]bool{}
	for idx, turn := range bundle.Turns {
		if turn.ID == "" || turns[turn.ID] {
			continue
		}
		turns[turn.ID] = true
		turn.Order = int64(idx + 1)
		if turn.Status != "completed" && turn.Status != "failed" && turn.Status != "interrupted" {
			turn.Status = "completed"
		}
		if _, err := tx.Exec("INSERT INTO turns VALUES(?,?,?)", session.ID, turn.ID, blob(turn)); err != nil {
			return zero, err
		}
	}
	items := map[string]bool{}
	var maxOrder int64
	for idx, item := range bundle.Items {
		if item.ID == "" || items[item.ID] {
			item.ID = domain.NewID()
		}
		if item.TurnID != "" && !turns[item.TurnID] {
			item.TurnID = ""
		}
		items[item.ID] = true
		item.Final = true
		item.Order = int64(idx + 1)
		item.WorkID = ""
		item.Agents = nil
		if item.Kind == "request" {
			item.Kind = "tool"
			item.Status = "interrupted"
		}
		if item.Status == "running" || item.Status == "pending" || item.Status == "unknown" {
			item.Status = "interrupted"
		}
		if _, err := tx.Exec("INSERT INTO items VALUES(?,?,?,?)", session.ID, item.ID, item.Order, blob(item)); err != nil {
			return zero, err
		}
		maxOrder = item.Order
	}

	sourceEndpoint := formatHandoffEndpoint(bundle.SourceDeviceName, bundle.SourceWorkspaceName, bundle.SourceWorkspaceID)
	targetEndpoint := formatHandoffEndpoint(targetDeviceName, targetWS.Name, targetWS.ID)
	handoffTitle := fmt.Sprintf("跨设备会话已交接 · %s → %s", sourceEndpoint, targetEndpoint)
	notice := domain.Item{
		ID:           domain.NewID(),
		Kind:         "system",
		Presentation: "system_notice",
		Status:       "completed",
		Name:         "跨设备会话已交接",
		Text:         handoffTitle,
		Final:        true,
		Order:        maxOrder + 1,
		SystemNotice: &domain.SystemNotice{
			Category: "session_migration",
			Level:    "info",
			Title:    handoffTitle,
		},
	}
	if _, err := tx.Exec("INSERT INTO items VALUES(?,?,?,?)", session.ID, notice.ID, notice.Order, blob(notice)); err != nil {
		return zero, err
	}
	if _, err := journal(tx, domain.Event{Type: "session", SessionID: session.ID, Session: &session}); err != nil {
		return zero, err
	}
	if err := s.commit(tx); err != nil {
		return zero, err
	}
	return session, nil
}

func formatHandoffEndpoint(deviceName, workspaceName, workspaceID string) string {
	dev := strings.TrimSpace(deviceName)
	ws := strings.TrimSpace(workspaceName)
	if ws == "" {
		ws = strings.TrimSpace(workspaceID)
	}
	switch {
	case dev != "" && ws != "":
		return dev + " · " + ws
	case dev != "":
		return dev
	default:
		return ws
	}
}
