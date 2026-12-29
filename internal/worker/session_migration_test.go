package worker

import (
	"bytes"
	"os"
	"testing"

	"shioji/internal/attachments"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

func TestWorkerSessionMigrationSameDeviceAndCrossDevice(t *testing.T) {
	s1, ws1 := memoryWorker(t, memoryHarness{id: "alpha"})
	ws2, err := s1.store.CreateWorkspace("Target WS", []string{t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}

	// Exercise a full chunk followed by a one-byte tail.
	content := append(bytes.Repeat([]byte("x"), attachments.ChunkSize), '!')
	att, err := s1.attachments.SaveInlineReferenceForWorkspace(ws1.ID, domain.QuotedExcerptResource, "引用：note", "item:1", content)
	if err != nil {
		t.Fatal(err)
	}
	op, err := s1.store.Accept(domain.Submission{
		OperationID: domain.NewID(),
		WorkspaceID: ws1.ID,
		HarnessID:   "alpha",
		Text:        "Migrate me",
		Attachments: []domain.Attachment{att},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s1.store.CompleteInput(op.ID, domain.DeliveryOutcome(false, false), "", "t1"); err != nil {
		t.Fatal(err)
	}
	if _, err := s1.store.Apply(op.SessionID, domain.Event{
		Type:      "turn",
		SessionID: op.SessionID,
		Turn:      &domain.Turn{ID: "t1", Status: domain.ExecutionCompleted},
	}); err != nil {
		t.Fatal(err)
	}

	rec, err := s1.store.SessionRecord(op.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	migrated, err := s1.migrateSessionWorkspace(protocol.SessionMigrateRequest{
		SessionID:         op.SessionID,
		TargetWorkspaceID: ws2.ID,
		ExpectedRevision:  rec.Revision,
	})
	if err != nil {
		t.Fatalf("migrateSessionWorkspace failed: %v", err)
	}
	if migrated.ID != op.SessionID || migrated.WorkspaceID != ws2.ID {
		t.Fatalf("unexpected migrated session: %+v", migrated)
	}
	// Attachment must now exist in target workspace repository.
	dstPath, err := s1.attachments.Path(ws2.ID, att)
	if err != nil {
		t.Fatalf("expected attachment copied to ws2: %v", err)
	}
	if raw, err := os.ReadFile(dstPath); err != nil || !bytes.Equal(raw, content) {
		t.Fatalf("copied attachment mismatch: got %d bytes, want %d, err=%v", len(raw), len(content), err)
	}

	// Cross-device export -> import onto a second independent worker.
	bundle, err := s1.exportSessionHandoff(protocol.SessionExportRequest{SessionID: op.SessionID})
	if err != nil {
		t.Fatalf("exportSessionHandoff failed: %v", err)
	}
	if wantHost := localDeviceHostName(); wantHost != "" && bundle.SourceDeviceName != wantHost {
		t.Fatalf("expected exportSourceDeviceName=%q, got %q", wantHost, bundle.SourceDeviceName)
	}
	bundle.SourceDeviceName = "Mac Studio"
	s2, wsRemote := memoryWorker(t, memoryHarness{id: "alpha"})
	imported, err := s2.importSessionHandoff(protocol.SessionImportRequest{
		TargetWorkspaceID: wsRemote.ID,
		TargetDeviceName:  "MacBook Pro",
		Bundle:            bundle,
	})
	if err != nil {
		t.Fatalf("importSessionHandoff failed: %v", err)
	}
	if imported.WorkspaceID != wsRemote.ID || imported.ID == op.SessionID || !imported.PortableFork {
		t.Fatalf("unexpected cross-device imported session: %+v", imported)
	}
	detail, err := s2.store.Session(imported.ID, 0, 50)
	if err != nil {
		t.Fatal(err)
	}
	notice := detail.Items[len(detail.Items)-1]
	wantTitle := "跨设备会话已交接 · Mac Studio · Target WS → MacBook Pro · " + wsRemote.Name
	if notice.SystemNotice == nil || notice.SystemNotice.Title != wantTitle {
		t.Fatalf("expected handoff notice title %q, got %+v", wantTitle, notice.SystemNotice)
	}
}
