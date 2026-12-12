package ui

import (
	"math"
	"testing"
	"time"

	"shioji/internal/domain"
)

func TestWorkContinuationUsesCompactSpacingAndPrecedesCompaction(t *testing.T) {
	v, tester := goalLayout(false, false)
	m := v.Model
	detail := m.Details[m.SessionID]
	detail.Turns = []domain.Turn{
		{ID: "first", Order: 1, Status: domain.ExecutionCompleted},
		{ID: "next", Order: 2, Status: domain.ExecutionCompleted, Presentation: domain.WorkContinuationPresentation},
	}
	detail.Items = []domain.Item{
		{ID: "first-reply", TurnID: "first", Kind: "assistant", Text: "已派发后台子代理。", Order: 1, Final: true},
		{ID: "compaction", TurnID: "next", Kind: "activity", Presentation: "compaction", Name: "上下文已压缩", Status: "completed", Order: 2, Final: true},
		{ID: "work-mark", TurnID: "next", Kind: "activity", Presentation: domain.WorkContinuationPresentation, Name: "全部子代理已完成，自动继续 · 审查设置与配置", Order: 3, Final: true},
		{ID: "next-tool", TurnID: "next", Kind: "tool", Name: "Write canvas.json", Text: "ok", Order: 4, Final: true},
		{ID: "next-reply", TurnID: "next", Kind: "assistant", Text: "已汇总全部审查报告。", Order: 5, Final: true},
	}
	m.Details[m.SessionID] = detail
	m.FoldToolHistory[m.SessionID] = true
	tester.SetScale(2)
	v.Sync()
	tester.Frame()
	tester.Advance(time.Second)

	mark, ok := tester.Find("全部子代理已完成，自动继续 · 审查设置与配置")
	row := v.historyRowBounds["work-mark"]
	footer, footerShown := tester.Find("回复信息")
	group, groupShown := tester.Find("1 次工具调用")
	if !ok || row.H == 0 || !footerShown || !groupShown {
		t.Fatalf("work continuation row missing from transcript: %v", tester.Texts())
	}
	if above := row.Y - footer.Y - footer.H; math.Abs(float64(above-8)) > 0.02 {
		t.Fatalf("wanted 8 DIP compact spacing after previous footer, got %g DIP", above)
	}
	if mark.Y+mark.H > group.Y {
		t.Fatalf("work continuation marker must appear above its tool group: mark=%v group=%v", mark, group)
	}
	if _, compactionShown := tester.Find("上下文已压缩"); compactionShown {
		t.Fatalf("folded tool group should absorb compaction below work continuation marker: %v", tester.Texts())
	}
}

func TestVisibleSessionWorksRetainsParentAndContinuationWorks(t *testing.T) {
	detail := domain.SessionDetail{
		Turns: []domain.Turn{
			{ID: "t1", Order: 1, Status: domain.ExecutionCompleted},
			{ID: "t2", Order: 2, Status: domain.ExecutionRunning, Presentation: domain.WorkContinuationPresentation},
		},
		Items: []domain.Item{
			{ID: "u1", TurnID: "t1", Kind: "user", Text: "启动子代理", Order: 1, Final: true},
			{ID: "src1", TurnID: "t1", Kind: "tool", Name: "Agent", Order: 2, Final: true},
			{ID: "r1", TurnID: "t1", Kind: "assistant", Text: "已派发", Order: 3, Final: true},
			{ID: "mark", TurnID: "t2", Kind: "activity", Presentation: domain.WorkContinuationPresentation, Name: "子代理已完成，自动继续", Order: 4, Final: true},
			{ID: "src2", TurnID: "t2", Kind: "tool", Name: "Agent", Order: 5, Final: true},
		},
	}
	all := []domain.WorkActivity{
		{ID: "w1", TurnID: "t1", Kind: "agent", SourceItemID: "src1", State: "completed"},
		{ID: "w2", TurnID: "t2", Kind: "agent", SourceItemID: "src2", State: "running"},
	}
	got := visibleSessionWorks(detail, all)
	if len(got) != 2 {
		t.Fatalf("expected both parent and continuation works to stay visible in scope, got %+v", got)
	}
}
