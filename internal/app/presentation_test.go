package app

import (
	"shioji/internal/domain"
	"testing"
)

func TestFollowupKeepsDraftAndRejectsDuplicates(t *testing.T) {
	m := model()
	s := domain.Session{ID: "s", WorkspaceID: "w", Status: domain.ExecutionCompleted}
	m.SessionID = s.ID
	m.Snapshot.Sessions = []domain.Session{s}
	m.Details[s.ID] = domain.SessionDetail{Session: s}
	key := m.DraftKey()
	m.Drafts[key] = "draft"
	text := "请根据以下选择继续分析：\n重试次数 3"
	if _, err := m.BeginFollowup("s", "unscoped"); err == nil {
		t.Fatal("raw text accepted")
	}
	in, err := m.BeginFollowup("s", text)
	if err != nil || in.Text != text || in.Continue || !m.SubmissionKeepsDraft(in.OperationID) || m.Drafts[key] != "draft" {
		t.Fatalf("independent submission failed %v %v", in, err)
	}
	if _, err = m.BeginFollowup("s", text); err == nil {
		t.Fatal("submitted twice")
	}
	m.ApplyOperation(domain.Operation{ID: in.OperationID, SessionID: "s", State: domain.OperationConfirmed})
	if m.Drafts[key] != "draft" {
		t.Fatal("receipt replaced normal draft")
	}
}
