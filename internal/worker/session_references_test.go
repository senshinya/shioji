package worker

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"shioji/internal/domain"
	"shioji/internal/protocol"
)

func TestSessionReferencesScopedToSameDeviceAndImmutableSnapshot(t *testing.T) {
	s, ws := memoryWorker(t, memoryHarness{id: "alpha"})
	op, err := s.store.Accept(domain.Submission{
		OperationID: domain.NewID(),
		WorkspaceID: ws.ID,
		HarnessID:   "alpha",
		Text:        "Please simplify JWT parsing in auth/verify.go.",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.store.RenameSession(op.SessionID, "Refactor Auth Middleware", 0, false); err != nil {
		t.Fatal(err)
	}

	// Search finds same-device session and respects exclusion.
	res, err := s.searchSessionReferences(protocol.SessionReferenceSearchQuery{
		WorkspaceID: ws.ID,
		Query:       "auth",
	})
	if err != nil || len(res.Sessions) != 1 || res.Sessions[0].SessionID != op.SessionID {
		t.Fatalf("expected 1 matching session, got %+v err=%v", res, err)
	}
	excluded, err := s.searchSessionReferences(protocol.SessionReferenceSearchQuery{
		WorkspaceID:      ws.ID,
		ExcludeSessionID: op.SessionID,
		Query:            "auth",
	})
	if err != nil || len(excluded.Sessions) != 0 {
		t.Fatalf("expected excluded session to be omitted, got %+v err=%v", excluded, err)
	}

	// Snapshot creates an immutable SessionReferenceResource attachment.
	att, err := s.snapshotSessionReference(protocol.SessionReferenceSnapshotQuery{
		WorkspaceID:     ws.ID,
		TargetSessionID: op.SessionID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if att.Kind != domain.SessionReferenceResource || att.SourcePath != "session:"+op.SessionID {
		t.Fatalf("unexpected session ref attachment: %+v", att)
	}
	path, err := s.attachments.Path(ws.ID, att)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	body := string(data)
	if !strings.Contains(body, "Refactor Auth Middleware") || !strings.Contains(body, "auth/verify.go") {
		t.Fatalf("snapshot missing expected summary content: %q", body)
	}

	// Unknown (e.g. foreign device) session ID is rejected.
	if _, err := s.snapshotSessionReference(protocol.SessionReferenceSnapshotQuery{
		WorkspaceID:     ws.ID,
		TargetSessionID: domain.NewID(),
	}); err == nil {
		t.Fatal("expected unknown/foreign session reference to be rejected")
	}
}

func TestSessionReferenceReadsLatestMessagesBeyondFirstPage(t *testing.T) {
	s, ws := memoryWorker(t, memoryHarness{id: "alpha"})
	op, err := s.store.Accept(domain.Submission{OperationID: domain.NewID(), WorkspaceID: ws.ID, HarnessID: "alpha", Text: "Start"})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 115; i++ {
		text := fmt.Sprintf("answer-%03d", i)
		item := domain.Item{ID: text, Kind: "assistant", Text: text, Final: true}
		if _, err := s.store.Apply(op.SessionID, domain.Event{Type: "item.upsert", Item: &item}); err != nil {
			t.Fatal(err)
		}
	}
	att, err := s.snapshotSessionReference(protocol.SessionReferenceSnapshotQuery{WorkspaceID: ws.ID, TargetSessionID: op.SessionID})
	if err != nil {
		t.Fatal(err)
	}
	path, err := s.attachments.Path(ws.ID, att)
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(body)
	start, end := strings.Index(text, "answer-103"), strings.Index(text, "answer-114")
	if start < 0 || end <= start || strings.Count(text, "[assistant]") != 12 {
		t.Fatalf("expected the last 12 messages in order, got %s", text)
	}
}
