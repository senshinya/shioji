package conversationui

import (
	"testing"

	"shioji/internal/domain"
)

func TestMergeDelegationBatchReports(t *testing.T) {
	rep := &domain.DelegationBatchReport{
		CoalesceWindowMS: 2000,
		Events: []domain.DelegationReportEntry{
			{ChildSessionID: "c1", Title: "审查认证", State: domain.DelegatedStateCompleted},
			{ChildSessionID: "c2", Title: "回归测试", State: domain.DelegatedStateCompleted},
		},
	}
	items := []domain.Item{
		{ID: "u1", Kind: "user", Text: "go"},
		{ID: "rep-1", Kind: "delegation_batch_report", DelegationReport: rep},
		{ID: "spacer", Kind: "assistant", Text: ""},
		{ID: "input:orch-wakeup-1", Kind: "activity", Presentation: domain.WorkContinuationPresentation, Name: "全部受管子会话已完成，自动继续"},
		{ID: "a1", Kind: "assistant", Text: "汇总如下"},
	}

	merged, absorbed := MergeDelegationBatchReports(items)
	if len(merged) != 4 {
		t.Fatalf("expected 4 items after merging report into wakeup, got %d: %+v", len(merged), merged)
	}
	if absorbed["input:orch-wakeup-1"] != "rep-1" {
		t.Fatalf("expected absorbed[input:orch-wakeup-1]=rep-1, got %+v", absorbed)
	}
	if merged[2].ID != "input:orch-wakeup-1" || merged[2].DelegationReport == nil || len(merged[2].DelegationReport.Events) != 2 {
		t.Fatalf("expected continuation item to carry merged report, got %+v", merged[2])
	}
}

func TestMergeDelegationBatchReportsPreservesStandaloneInterim(t *testing.T) {
	rep := &domain.DelegationBatchReport{
		CoalesceWindowMS: 2000,
		Events:           []domain.DelegationReportEntry{{ChildSessionID: "c1", Title: "审查认证", State: domain.DelegatedStateCompleted}},
	}
	items := []domain.Item{
		{ID: "u1", Kind: "user", Text: "go"},
		{ID: "rep-interim", Kind: "delegation_batch_report", DelegationReport: rep},
	}
	merged, absorbed := MergeDelegationBatchReports(items)
	if len(merged) != 2 || absorbed != nil {
		t.Fatalf("expected standalone report untouched, got len=%d absorbed=%+v", len(merged), absorbed)
	}
}

func TestFormatDelegationReportSummary(t *testing.T) {
	allDone := FormatDelegationReportSummary(&domain.DelegationBatchReport{
		Events: []domain.DelegationReportEntry{
			{Title: "A", State: domain.DelegatedStateCompleted},
			{Title: "B", State: domain.DelegatedStateCompleted},
		},
	}, true, "")
	if got := allDone.FullText(); got != "2 个子会话已完成，自动继续" || allDone.Issue != "" {
		t.Fatalf("unexpected allDone summary: %+v", allDone)
	}

	singleDone := FormatDelegationReportSummary(&domain.DelegationBatchReport{
		Events: []domain.DelegationReportEntry{
			{Title: "实现 JWT 刷新", State: domain.DelegatedStateCompleted},
		},
	}, true, "")
	if got := singleDone.FullText(); got != "受管子会话已完成，自动继续 · 实现 JWT 刷新" {
		t.Fatalf("unexpected singleDone summary: %+v", singleDone)
	}

	withFail := FormatDelegationReportSummary(&domain.DelegationBatchReport{
		Events: []domain.DelegationReportEntry{
			{Title: "A", State: domain.DelegatedStateCompleted},
			{Title: "B", State: domain.DelegatedStateFailed},
		},
	}, true, "")
	if withFail.FullText() != "2 个子会话回报（1 项失败），自动继续" || withFail.Issue != "1 项失败" || withFail.IssueTone != "danger" {
		t.Fatalf("unexpected withFail summary: %+v", withFail)
	}

	standaloneSingle := FormatDelegationReportSummary(&domain.DelegationBatchReport{
		Events: []domain.DelegationReportEntry{
			{Title: "实现 JWT 刷新", State: domain.DelegatedStateCompleted},
		},
	}, false, "")
	if standaloneSingle.FullText() != "子会话已完成 · 实现 JWT 刷新" {
		t.Fatalf("unexpected standaloneSingle summary: %+v", standaloneSingle)
	}
}
