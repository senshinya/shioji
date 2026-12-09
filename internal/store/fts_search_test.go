package store

import (
	"path/filepath"
	"testing"

	"shioji/internal/domain"
)

func TestSearchUsesFTS5TriggersAndSurvivesVacuumBackup(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "state.db")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	if !st.ftsReady.Load() {
		t.Fatal("expected SQLite FTS5 trigram index to be ready")
	}

	ws, err := st.CreateWorkspace("Repo", []string{dir})
	if err != nil {
		t.Fatal(err)
	}
	op, err := st.Accept(domain.Submission{
		OperationID: "op-1",
		WorkspaceID: ws.ID,
		Text:        "Discuss 性能优化 with foo.bar/baz\"*AND tokens",
		Config:      domain.RunConfig{Model: "m1"},
	}, domain.LaunchContext{DeviceID: st.DeviceID(), CWD: dir})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Apply(op.SessionID, domain.Event{
		Type: "item.upsert",
		Item: &domain.Item{
			ID:     "msg-1",
			Kind:   "assistant",
			Text:   "Applied 性能优化 for foo.bar/baz\"*AND query",
			TurnID: "turn-1",
		},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Apply(op.SessionID, domain.Event{
		Type: "item.upsert",
		Item: &domain.Item{
			ID:   "queued-1",
			Kind: "queued",
			Text: "secretQueuedOnlyToken",
		},
	}); err != nil {
		t.Fatal(err)
	}

	// 3+ rune CJK query via FTS5.
	res, err := st.Search("性能优化")
	if err != nil || len(res) != 1 || res[0].SessionID != op.SessionID {
		t.Fatalf("CJK FTS5 search failed: res=%+v err=%v", res, err)
	}
	// Special FTS5 characters and punctuation must be matched literally.
	res, err = st.Search(`foo.bar/baz"*AND`)
	if err != nil || len(res) != 1 || res[0].SessionID != op.SessionID {
		t.Fatalf("literal punctuation FTS5 search failed: res=%+v err=%v", res, err)
	}
	// Case-insensitive ASCII match.
	res, err = st.Search("DISCUSS")
	if err != nil || len(res) != 1 {
		t.Fatalf("case-insensitive FTS5 search failed: res=%+v err=%v", res, err)
	}
	// Short (<3 rune) query fallback still works.
	res, err = st.Search("性能")
	if err != nil || len(res) != 1 {
		t.Fatalf("short CJK fallback search failed: res=%+v err=%v", res, err)
	}
	// Queued items must remain excluded.
	res, err = st.Search("secretQueuedOnlyToken")
	if err != nil || len(res) != 0 {
		t.Fatalf("expected queued item to be excluded, got res=%+v err=%v", res, err)
	}

	// Update item text and confirm old text no longer matches while new text does.
	if _, err := st.Apply(op.SessionID, domain.Event{
		Type: "item.upsert",
		Item: &domain.Item{
			ID:     "msg-1",
			Kind:   "assistant",
			Text:   "ReplacedContentAlphaBeta",
			TurnID: "turn-1",
		},
	}); err != nil {
		t.Fatal(err)
	}
	res, err = st.Search("ReplacedContentAlpha")
	if err != nil || len(res) != 1 {
		t.Fatalf("updated FTS5 item not found: res=%+v err=%v", res, err)
	}

	// Backup via VACUUM INTO and verify FTS5 still searches and updates cleanly on restored DB.
	backupPath := filepath.Join(dir, "backup.db")
	if _, err := st.BackupWorker(backupPath); err != nil {
		t.Fatal(err)
	}
	restored, err := Open(backupPath)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()

	res, err = restored.Search("ReplacedContentAlpha")
	if err != nil || len(res) != 1 {
		t.Fatalf("restored FTS5 search failed: res=%+v err=%v", res, err)
	}
	if _, err := restored.Apply(op.SessionID, domain.Event{
		Type: "item.upsert",
		Item: &domain.Item{
			ID:     "msg-1",
			Kind:   "assistant",
			Text:   "PostVacuumUpdatedText",
			TurnID: "turn-1",
		},
	}); err != nil {
		t.Fatal(err)
	}
	res, err = restored.Search("ReplacedContentAlpha")
	if err != nil || len(res) != 0 {
		t.Fatalf("stale FTS5 entry survived post-VACUUM update: res=%+v err=%v", res, err)
	}
	res, err = restored.Search("PostVacuumUpdated")
	if err != nil || len(res) != 1 {
		t.Fatalf("post-VACUUM updated FTS5 entry missing: res=%+v err=%v", res, err)
	}
}

func TestSearchStreamingNonFinalItemsAndNulQuery(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(filepath.Join(dir, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	ws, err := st.CreateWorkspace("Repo", []string{dir})
	if err != nil {
		t.Fatal(err)
	}
	op, err := st.Accept(domain.Submission{
		OperationID: "op-stream",
		WorkspaceID: ws.ID,
		Text:        "start streaming",
		Config:      domain.RunConfig{Model: "m1"},
	}, domain.LaunchContext{DeviceID: st.DeviceID(), CWD: dir})
	if err != nil {
		t.Fatal(err)
	}

	// Non-final streaming assistant item bypasses FTS5 triggers on write,
	// yet must still be searchable via the non-final search path.
	if _, err := st.Apply(op.SessionID, domain.Event{
		Type: "item.upsert",
		Item: &domain.Item{
			ID:     "stream-1",
			Kind:   "assistant",
			Text:   "LiveStreamingUniqueTokenAlpha",
			Final:  false,
			TurnID: "turn-1",
		},
	}); err != nil {
		t.Fatal(err)
	}
	res, err := st.Search("LiveStreamingUniqueTokenAlpha")
	if err != nil || len(res) != 1 || res[0].SessionID != op.SessionID {
		t.Fatalf("expected non-final streaming item to be searchable, got res=%+v err=%v", res, err)
	}

	// Finalizing the item indexes it into FTS5 and remains searchable cleanly.
	if _, err := st.Apply(op.SessionID, domain.Event{
		Type: "item.upsert",
		Item: &domain.Item{
			ID:     "stream-1",
			Kind:   "assistant",
			Text:   "FinalizedUniqueTokenBeta",
			Final:  true,
			TurnID: "turn-1",
		},
	}); err != nil {
		t.Fatal(err)
	}
	res, err = st.Search("LiveStreamingUniqueTokenAlpha")
	if err != nil || len(res) != 0 {
		t.Fatalf("expected replaced streaming text to disappear, got res=%+v err=%v", res, err)
	}
	res, err = st.Search("FinalizedUniqueTokenBeta")
	if err != nil || len(res) != 1 {
		t.Fatalf("expected finalized item in FTS5, got res=%+v err=%v", res, err)
	}

	// Queries containing NUL bytes must not fail FTS5.
	if _, err := st.Search("abc\x00def"); err != nil {
		t.Fatalf("NUL-containing query failed: %v", err)
	}
}

func TestSearchExcludesToolReasoningActivityAndPlanProposalItems(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "state.db")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	ws, err := st.CreateWorkspace("Repo", []string{dir})
	if err != nil {
		t.Fatal(err)
	}
	op, err := st.Accept(domain.Submission{
		OperationID: "op-scope",
		WorkspaceID: ws.ID,
		Text:        "用户提问包含 正文关键词 和 词A",
		Config:      domain.RunConfig{Model: "m1"},
	}, domain.LaunchContext{DeviceID: st.DeviceID(), CWD: dir})
	if err != nil {
		t.Fatal(err)
	}
	excluded := []domain.Item{
		{ID: "tool-1", Kind: "tool", Name: "Read", Text: "工具调用独有词ToolOnlyXY 词T", Final: true, TurnID: "turn-1"},
		{ID: "tool-stream", Kind: "tool", Name: "Exec", Text: "流式工具词ToolStreamXY", Final: false, TurnID: "turn-1"},
		{ID: "reason-1", Kind: "reasoning", Presentation: "reasoning", Text: "思考内容独有词ReasonOnlyXY 词R", Final: true, TurnID: "turn-1"},
		{ID: "act-1", Kind: "activity", Presentation: "reasoning", Text: "活动思考词ActivityReasonXY", Final: true, TurnID: "turn-1"},
		{ID: "plan-1", Kind: "assistant", Text: "计划卡片词PlanCardOnlyXY", PlanProposal: &domain.PlanProposal{Title: "Plan", Steps: []string{"step"}}, Final: true, TurnID: "turn-1"},
		{ID: "hook-1", Kind: "assistant", Presentation: "hook-context", Text: "钩子上下文词HookContextXY", Final: true, TurnID: "turn-1"},
	}
	for _, item := range excluded {
		it := item
		if _, err := st.Apply(op.SessionID, domain.Event{Type: "item.upsert", Item: &it}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.Apply(op.SessionID, domain.Event{
		Type: "item.upsert",
		Item: &domain.Item{
			ID:     "reply-1",
			Kind:   "assistant",
			Text:   "助手正文包含 生态复审 结果与 词B",
			Final:  true,
			TurnID: "turn-1",
		},
	}); err != nil {
		t.Fatal(err)
	}

	// Both FTS5 (>= 3 runes) and short (< 3 runes) queries must ignore tool/reasoning/activity/plan/hook items.
	for _, q := range []string{"ToolOnlyXY", "词T", "ToolStreamXY", "ReasonOnlyXY", "词R", "ActivityReasonXY", "PlanCardOnlyXY", "HookContextXY"} {
		res, err := st.Search(q)
		if err != nil || len(res) != 0 {
			t.Fatalf("expected %q to be excluded from global search, got res=%+v err=%v", q, res, err)
		}
	}
	// User messages and assistant prose must still match (both FTS5 and short fallback).
	for _, tc := range []struct {
		query  string
		itemID string
	}{
		{"正文关键词", ""},
		{"词A", ""},
		{"生态复审", "reply-1"},
		{"词B", "reply-1"},
	} {
		res, err := st.Search(tc.query)
		if err != nil || len(res) != 1 || res[0].SessionID != op.SessionID {
			t.Fatalf("expected %q to match prose/user message, got res=%+v err=%v", tc.query, res, err)
		}
		if tc.itemID != "" && res[0].ItemID != tc.itemID {
			t.Fatalf("query %q matched item %q, want %q", tc.query, res[0].ItemID, tc.itemID)
		}
	}

	// Simulate an existing v2 FTS index containing stale tool/reasoning rows and
	// verify reopening rebuilds the index to v3 and drops non-prose entries.
	if _, err := st.db.Exec(`INSERT INTO items_fts_map(session_id, item_id) VALUES (?, ?)`, op.SessionID, "tool-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.Exec(`INSERT INTO items_fts(rowid, session_id, item_id, text) SELECT fts_id, session_id, item_id, '工具调用独有词ToolOnlyXY' FROM items_fts_map WHERE session_id = ? AND item_id = ?`, op.SessionID, "tool-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.Exec(`UPDATE items_fts_meta SET populated = 2 WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if res, err := reopened.Search("ToolOnlyXY"); err != nil || len(res) != 0 {
		t.Fatalf("reopened v3 FTS index retained stale tool entry: res=%+v err=%v", res, err)
	}
	if res, err := reopened.Search("生态复审"); err != nil || len(res) != 1 || res[0].ItemID != "reply-1" {
		t.Fatalf("reopened v3 FTS index lost assistant prose entry: res=%+v err=%v", res, err)
	}
}
