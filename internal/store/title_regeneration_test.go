package store_test

import (
	"shioji/internal/domain"
	"strings"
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

	// Failure preserves old title, clears TitleGenerating, and records TitleError.
	d, _ := s.Session(op.SessionID, 0, 50)
	updated, err := s.QueueTitleRegeneration(op.SessionID, d.Session.TitleRevision)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Title != "初始标题" || !updated.TitleGenerating || updated.TitleError != "" {
		t.Fatalf("expected existing title preserved with TitleGenerating=true, got %+v", updated)
	}
	regenJob, err := s.ClaimTitleGeneration()
	if err != nil {
		t.Fatal(err)
	}
	if !regenJob.Regenerate {
		t.Fatal("expected Regenerate=true on claimed title job")
	}
	if err := s.FinishTitleGeneration(regenJob, "", "模型响应超时"); err != nil {
		t.Fatal(err)
	}
	d, _ = s.Session(op.SessionID, 0, 50)
	if d.Session.Title != "初始标题" || d.Session.TitleGenerating || d.Session.TitleError != "模型响应超时" {
		t.Fatalf("expected old title kept with TitleError on failure, got %+v", d.Session)
	}

	// Multi-turn regeneration includes later user prompts and replaces manual rename.
	if _, err := s.Apply(op.SessionID, domain.Event{Type: "item.upsert", Item: &domain.Item{ID: "u-later", Kind: "user", Text: "修复 macOS 指示器交接动画并抽离公共组件", Status: "sent", Final: true}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RenameSession(op.SessionID, "手动标题", d.Session.TitleRevision, false); err != nil {
		t.Fatal(err)
	}
	d, _ = s.Session(op.SessionID, 0, 50)
	if d.Session.TitleError != "" {
		t.Fatalf("manual rename should clear TitleError, got %q", d.Session.TitleError)
	}
	if _, err := s.QueueTitleRegeneration(op.SessionID, d.Session.TitleRevision); err != nil {
		t.Fatal(err)
	}
	regenJob2, err := s.ClaimTitleGeneration()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(regenJob2.Prompt, "修复 macOS 指示器交接动画") {
		t.Fatalf("multi-turn regeneration prompt omitted later user turn: %q", regenJob2.Prompt)
	}
	if err := s.FinishTitleGeneration(regenJob2, "LSM-Tree 键值引擎实现"); err != nil {
		t.Fatal(err)
	}
	d, _ = s.Session(op.SessionID, 0, 50)
	if d.Session.Title != "LSM-Tree 键值引擎实现" || d.Session.TitleOverride || d.Session.TitleGenerating || d.Session.TitleError != "" {
		t.Fatalf("expected regenerated title applied and state cleared, got %+v", d.Session)
	}
}
