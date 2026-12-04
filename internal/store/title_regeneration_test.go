package store_test

import (
	"shioji/internal/domain"
	"testing"
)

func TestQueueTitleRegenerationReplacesExistingTitleAndPreservesOnFailure(t *testing.T) {
	s := open(t)
	w := workspace(t, s)
	op, err := s.Accept(domain.Submission{OperationID: "regen-1", WorkspaceID: w.ID, Text: "实现一个基于 LSM-Tree 的键值引擎"})
	if err != nil {
		t.Fatal(err)
	}
	firstJob, err := s.ClaimTitleGeneration()
	if err != nil {
		t.Fatal(err)
	}
	if err := s.FinishTitleGeneration(firstJob, "初始标题"); err != nil {
		t.Fatal(err)
	}

	// Failure preserves old title.
	d, _ := s.Session(op.SessionID, 0, 50)
	updated, err := s.QueueTitleRegeneration(op.SessionID, d.Session.TitleRevision)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Title != "初始标题" {
		t.Fatalf("expected existing title preserved while regenerating, got %q", updated.Title)
	}
	regenJob, err := s.ClaimTitleGeneration()
	if err != nil {
		t.Fatal(err)
	}
	if !regenJob.Regenerate {
		t.Fatal("expected Regenerate=true on claimed title job")
	}
	if err := s.FinishTitleGeneration(regenJob, ""); err != nil {
		t.Fatal(err)
	}
	d, _ = s.Session(op.SessionID, 0, 50)
	if d.Session.Title != "初始标题" {
		t.Fatalf("expected old title kept on failure, got %q", d.Session.Title)
	}

	// Success replaces existing title (even after manual rename).
	if _, err := s.RenameSession(op.SessionID, "手动标题", d.Session.TitleRevision, false); err != nil {
		t.Fatal(err)
	}
	d, _ = s.Session(op.SessionID, 0, 50)
	if _, err := s.QueueTitleRegeneration(op.SessionID, d.Session.TitleRevision); err != nil {
		t.Fatal(err)
	}
	regenJob2, err := s.ClaimTitleGeneration()
	if err != nil {
		t.Fatal(err)
	}
	if err := s.FinishTitleGeneration(regenJob2, "LSM-Tree 键值引擎实现"); err != nil {
		t.Fatal(err)
	}
	d, _ = s.Session(op.SessionID, 0, 50)
	if d.Session.Title != "LSM-Tree 键值引擎实现" || d.Session.TitleOverride {
		t.Fatalf("expected regenerated title applied and override cleared, got %+v", d.Session)
	}
}
