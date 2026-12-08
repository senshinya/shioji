package store_test

import (
	"testing"

	"shioji/internal/domain"
)

func TestMigrateSessionWorkspaceSameDevicePreservesIDAndBlocksWhenBusy(t *testing.T) {
	st := open(t)
	ws1, err := st.CreateWorkspace("Workspace A", []string{t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	dirB := t.TempDir()
	dirBExtra := t.TempDir()
	ws2, err := st.CreateWorkspace("Workspace B", []string{dirB, dirBExtra})
	if err != nil {
		t.Fatal(err)
	}
	op, err := st.Accept(domain.Submission{
		OperationID: domain.NewID(),
		WorkspaceID: ws1.ID,
		HarnessID:   "codex",
		Text:        "Initial message before migration",
	})
	if err != nil {
		t.Fatal(err)
	}
	// While accepted operation is still in-flight, migration must be rejected.
	if _, _, err := st.MigrateSessionWorkspace(op.SessionID, ws2.ID, 0, domain.LaunchContext{
		DeviceID: st.DeviceID(),
		CWD:      dirB,
		Branch:   "main",
	}, ""); err == nil {
		t.Fatal("expected active/in-flight session migration to be blocked")
	}

	// Complete input & turn so the session becomes idle.
	if err := st.CompleteInput(op.ID, domain.DeliveryOutcome(false, false), "", "turn-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Apply(op.SessionID, domain.Event{
		Type:      "turn",
		SessionID: op.SessionID,
		Turn:      &domain.Turn{ID: "turn-1", Status: domain.ExecutionCompleted},
	}); err != nil {
		t.Fatal(err)
	}
	before, err := st.SessionRecord(op.SessionID)
	if err != nil {
		t.Fatal(err)
	}

	migrated, prevWS, err := st.MigrateSessionWorkspace(op.SessionID, ws2.ID, before.Revision, domain.LaunchContext{
		DeviceID:              st.DeviceID(),
		CWD:                   dirB,
		AdditionalDirectories: []string{dirBExtra},
		Branch:                "feature/migrate",
	}, "gen-1")
	if err != nil {
		t.Fatalf("expected idle session migration to succeed: %v", err)
	}
	if migrated.ID != op.SessionID {
		t.Fatalf("expected SessionID %q preserved, got %q", op.SessionID, migrated.ID)
	}
	if prevWS != ws1.ID || migrated.WorkspaceID != ws2.ID {
		t.Fatalf("expected workspace %q -> %q, got prev=%q new=%q", ws1.ID, ws2.ID, prevWS, migrated.WorkspaceID)
	}
	if migrated.Context.CWD != dirB || migrated.GitBranch != "feature/migrate" {
		t.Fatalf("unexpected launch context after migration: %+v branch=%q", migrated.Context, migrated.GitBranch)
	}
	if !migrated.PortableFork || migrated.ContextChanged || migrated.ThreadID != "" {
		t.Fatalf("expected PortableFork=true, ContextChanged=false, ThreadID='' after explicit workspace migration: %+v", migrated)
	}
	detail, err := st.Session(op.SessionID, 0, 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(detail.Items) < 2 {
		t.Fatalf("expected original message + migration system notice, got %d items", len(detail.Items))
	}
}

func TestExportAndImportSessionHandoffCrossDevice(t *testing.T) {
	src := open(t)
	dst := open(t)

	wsSrc, err := src.CreateWorkspace("shioji", []string{t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	dirDst := t.TempDir()
	wsDst, err := dst.CreateWorkspace("shioji", []string{dirDst})
	if err != nil {
		t.Fatal(err)
	}
	op, err := src.Accept(domain.Submission{
		OperationID: domain.NewID(),
		WorkspaceID: wsSrc.ID,
		HarnessID:   "codex",
		Text:        "Investigate slow TLS handshake",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := src.CompleteInput(op.ID, domain.DeliveryOutcome(false, false), "", "turn-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := src.Apply(op.SessionID, domain.Event{
		Type:      "item.upsert",
		SessionID: op.SessionID,
		Item:      &domain.Item{ID: "reply-1", TurnID: "turn-1", Kind: "assistant", Text: "Root cause is session ticket rotation.", Final: true},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := src.Apply(op.SessionID, domain.Event{
		Type:      "turn",
		SessionID: op.SessionID,
		Turn:      &domain.Turn{ID: "turn-1", Status: domain.ExecutionCompleted},
	}); err != nil {
		t.Fatal(err)
	}

	bundle, err := src.ExportSessionHandoff(op.SessionID)
	if err != nil {
		t.Fatalf("ExportSessionHandoff: %v", err)
	}
	if bundle.SourceDeviceID != src.DeviceID() || bundle.SourceSessionID != op.SessionID || len(bundle.Items) < 2 {
		t.Fatalf("unexpected exported bundle: %+v", bundle)
	}
	bundle.SourceDeviceName = "Mac Studio"

	imported, err := dst.ImportSessionHandoff(wsDst.ID, bundle, domain.LaunchContext{
		DeviceID: dst.DeviceID(),
		CWD:      dirDst,
		Branch:   "main",
	}, "codex", "MacBook Pro")
	if err != nil {
		t.Fatalf("ImportSessionHandoff: %v", err)
	}
	if imported.ID == "" || imported.ID == op.SessionID || imported.WorkspaceID != wsDst.ID || !imported.PortableFork || imported.ThreadID != "" {
		t.Fatalf("unexpected imported session: %+v", imported)
	}
	detail, err := dst.Session(imported.ID, 0, 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(detail.Items) < 3 {
		t.Fatalf("expected user + assistant + handoff notice items, got %d", len(detail.Items))
	}
	notice := detail.Items[len(detail.Items)-1]
	wantTitle := "跨设备会话已交接 · Mac Studio · shioji → MacBook Pro · shioji"
	if notice.SystemNotice == nil || notice.SystemNotice.Category != "session_migration" || notice.SystemNotice.Title != wantTitle {
		t.Fatalf("unexpected handoff notice: %+v (want title %q)", notice.SystemNotice, wantTitle)
	}
	if notice.Text != wantTitle {
		t.Fatalf("expected handoff notice Text %q, got %q", wantTitle, notice.Text)
	}

	// Fallback when device names are omitted keeps workspace names cleanly.
	bundle.SourceDeviceName = ""
	importedFallback, err := dst.ImportSessionHandoff(wsDst.ID, bundle, domain.LaunchContext{
		DeviceID: dst.DeviceID(),
		CWD:      dirDst,
	}, "codex", "")
	if err != nil {
		t.Fatalf("ImportSessionHandoff fallback: %v", err)
	}
	detailFallback, err := dst.Session(importedFallback.ID, 0, 50)
	if err != nil {
		t.Fatal(err)
	}
	fallbackNotice := detailFallback.Items[len(detailFallback.Items)-1]
	if fallbackNotice.SystemNotice == nil || fallbackNotice.SystemNotice.Title != "跨设备会话已交接 · shioji → shioji" {
		t.Fatalf("unexpected fallback handoff notice: %+v", fallbackNotice.SystemNotice)
	}
}
