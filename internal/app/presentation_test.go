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

func TestPresentationFeedbackScope(t *testing.T) {
	m := model()
	m.ConnectionEpoch = "1"
	m.Snapshot.DeviceID = "device"
	item := domain.Item{Kind: "assistant", ID: "i", TurnID: "old", Final: true, Text: "prefix\n```shioji-ui v1\ninvalid\n```"}
	d := domain.SessionDetail{Items: []domain.Item{item}, Turns: []domain.Turn{{ID: "old", Status: domain.ExecutionCompleted}}}
	m.Details["s"] = d
	m.ReportPresentation("s", "i", "old", "mismatch", 7, domain.PresentationSyntax)
	if m.presentationFeedback("s") != nil {
		t.Fatal("stale segment")
	}
	m.ReportPresentation("s", "i", "old", item.Text[7:], 7, domain.PresentationSyntax)
	if report := m.presentationFeedback("s"); report == nil || report.Issue != domain.PresentationSyntax || report.ItemID != "i" || len(report.Revision) != 64 {
		t.Fatal(report)
	}
	m.Snapshot.DeviceID = "another"
	if m.presentationFeedback("s") != nil {
		t.Fatal("device leak")
	}
	m.Snapshot.DeviceID = "device"
	m.ConnectionEpoch = "2"
	if m.presentationFeedback("s") != nil {
		t.Fatal("epoch leak")
	}
	m.ConnectionEpoch = "1"
	d.Turns = append(d.Turns, domain.Turn{ID: "next", Status: domain.ExecutionCompleted})
	m.Details["s"] = d
	if m.presentationFeedback("s") != nil {
		t.Fatal("turn leak")
	}
}
