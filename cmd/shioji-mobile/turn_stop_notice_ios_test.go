package main

import (
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/domain"
)

func TestMobileCompactionShowsOnlyAuthoritativeHookStop(t *testing.T) {
	const reason = "PreCompact · 项目 Hook：请先保存检查点。"
	for _, tc := range []struct {
		name   string
		width  int
		status domain.ExecutionState
		stop   bool
	}{
		{"iPhone interrupted", 390, domain.ExecutionInterrupted, true},
		{"iPad completed with stop", 834, domain.ExecutionCompleted, true},
		{"ordinary compaction", 390, domain.ExecutionCompleted, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const sid = "hook-stop"
			m := app.NewModel()
			m.SessionID, m.Connected = sid, true
			s := domain.Session{ID: sid, WorkspaceID: "work", ThreadID: "thread", Status: tc.status,
				ContextAction: &domain.ContextAction{OperationID: "compact", TurnID: "turn", SourceRef: "thread", State: tc.status}}
			turn := domain.Turn{ID: "turn", Status: tc.status, Presentation: "compaction"}
			items := []domain.Item{
				{ID: "context-command:compact", TurnID: "turn", Kind: "command", Presentation: "compact", Name: "压缩上下文", Order: 1, Final: true},
				{ID: "legacy-hook", TurnID: "turn", Kind: "activity", Name: "Hook · Hook", Order: 2, Final: true,
					SystemNotice: &domain.SystemNotice{Category: "hook", Title: "Hook · Hook"}},
				{ID: "hook-context", TurnID: "turn", Kind: "activity", Presentation: "hook-context", Name: "已补充工作区上下文", Order: 3, Final: true},
			}
			if tc.stop {
				turn.StopReason = reason
				s.ContextAction.State = domain.ExecutionInterrupted
			} else {
				items = append(items, domain.Item{ID: "compact-result", TurnID: turn.ID, Kind: "activity",
					Presentation: "compaction", Name: "上下文已压缩", Status: "completed", Order: 4, Final: true})
			}
			m.Snapshot = domain.Snapshot{DeviceID: "device", Sessions: []domain.Session{s}}
			m.Details[sid] = domain.SessionDetail{Session: s, Sequence: 1, Turns: []domain.Turn{turn},
				History: &domain.HistoryWindow{First: 1, Last: int64(len(items))}, Items: items}
			// TODO(mygo 1.0): ui.ListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
			a := &mobileApp{mobileShared: newMobileShared(), model: m, history: make(map[string]*mobileTranscriptList)}
			tester := ui.NewTester(func() {
				ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
					a.renderTranscript(nil, s, m.Details[sid], true, nil, nil, nil, ui.Element{}, firstSubmissionView{})
				})
			}, float32(tc.width), 640)
			tester.Advance(time.Second)
			if tester.HasText("Hook · Hook") || tester.HasText("已补充工作区上下文") || tester.HasText(reason) != tc.stop ||
				tester.HasText("已中断") != (tc.status == domain.ExecutionInterrupted) ||
				tester.HasText("上下文已压缩") == tc.stop || tester.HasText("上下文压缩已停止") {
				t.Fatalf("wrong mobile conversation outcome: %v", tester.Texts())
			}
		})
	}
}
