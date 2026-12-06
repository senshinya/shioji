package store

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"shioji/internal/domain"
)

func TestCompactJournalRejectsStaleCursorAndPreservesRecentEvents(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	ws, err := s.CreateWorkspace("w", []string{t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	op, err := s.Accept(domain.Submission{OperationID: "compact-seed", WorkspaceID: ws.ID, Text: "hi", Config: domain.RunConfig{Model: "test"}})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 12; i++ {
		if _, err := s.Apply(op.SessionID, domain.Event{
			Type: "item.upsert",
			Item: &domain.Item{ID: "m1", TurnID: "t1", Kind: "assistant", Text: strings.Repeat("a", i+1)},
		}); err != nil {
			t.Fatal(err)
		}
	}
	beforeSeq, err := s.JournalSequence()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CompactJournal(3); err != nil {
		t.Fatal(err)
	}
	afterSeq, err := s.JournalSequence()
	if err != nil {
		t.Fatal(err)
	}
	if afterSeq != beforeSeq {
		t.Fatalf("MAX(sequence) regressed: before=%d after=%d", beforeSeq, afterSeq)
	}

	// Stale cursor before compacted cutoff must trigger snapshot fallback.
	if _, err := s.Events(1, 100); err == nil || !strings.HasPrefix(err.Error(), "snapshot required:") {
		t.Fatalf("expected snapshot required error for compacted cursor, got %v", err)
	}
	if err := s.WaitEvents(context.Background(), 1, s.Generation(), 50*time.Millisecond); err == nil || !strings.HasPrefix(err.Error(), "snapshot required:") {
		t.Fatalf("expected WaitEvents snapshot required error, got %v", err)
	}

	// Cursors at or above cutoff continue reading cleanly.
	events, err := s.Events(afterSeq-2, 100)
	if err != nil {
		t.Fatalf("recent cursor failed: %v", err)
	}
	if len(events) != 2 {
		t.Fatalf("expected 2 recent events, got %d", len(events))
	}
}
