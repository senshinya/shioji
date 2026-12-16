package mobileclient

import (
	"testing"

	"shioji/internal/domain"
)

func TestHiddenThinkingOwnsOnlyItsTailToolGroup(t *testing.T) {
	for _, tc := range []struct {
		name     string
		order    int64
		between  []domain.Item
		wantLive bool
	}{
		{"result only", 0, nil, true},
		{"earlier start", 1, nil, true},
		{"late receipt", 1, []domain.Item{{ID: "receipt", Kind: "request_result", Final: true}}, true},
		{"visible reply", 1, []domain.Item{{ID: "reply", TurnID: "t", Kind: "assistant", Text: "新的回复", Final: true}}, false},
		{"accepted input", 1, []domain.Item{{ID: "next", TurnID: "t", Kind: "user", Text: "再检查", Status: "sent"}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := domain.SessionDetail{Turns: []domain.Turn{{ID: "t", Status: domain.ExecutionRunning}}, Items: []domain.Item{
				{ID: "first", TurnID: "t", Kind: "tool", Final: true},
				{ID: "prose", TurnID: "t", Kind: "assistant", Text: "正在检查。", ActivityOrder: 3, Final: true},
				{ID: "late", TurnID: "t", Kind: "tool", ActivityOrder: tc.order, Final: true},
			}}
			var timeline ToolTimeline
			groups := func() map[int]ToolGroup {
				items := ConversationItems(d)
				return timeline.Groups(items, TranscriptRows(items, d.Turns, true, nil), d, true, true)
			}
			if groups()[2].Live {
				t.Fatal("a delayed result took the live status from prose")
			}
			d.Items = append(d.Items, tc.between...)
			d.Items = append(d.Items, domain.Item{ID: "thinking", Kind: "activity", Presentation: "reasoning", TurnID: "t", ActivityOrder: 4})
			got := groups()
			if got[0].Live || got[2].Live != tc.wantLive || got[2].Open || got[2].Count != 1 {
				t.Fatalf("unexpected groups after hidden thinking: %+v", got)
			}
			d.Items[len(d.Items)-1].Final = true
			if got := groups(); got[0].Live || got[2].Live != tc.wantLive {
				t.Fatalf("finishing without a summary moved progress: %+v", got)
			}
			d.Items = append(d.Items, domain.Item{ID: "empty", Kind: "assistant", TurnID: "t", ActivityOrder: 5})
			for _, final := range []bool{false, true} {
				d.Items[len(d.Items)-1].Final = final
				if got := groups(); got[0].Live || got[2].Live != tc.wantLive {
					t.Fatalf("empty reply (final=%v) moved progress: %+v", final, got)
				}
			}
			d.Items = append(d.Items, domain.Item{ID: "body", Kind: "assistant", TurnID: "t", Text: "有结果了", ActivityOrder: 6})
			if got := groups(); got[0].Live || got[2].Live {
				t.Fatalf("visible reply did not take over: %+v", got)
			}
		})
	}
}

func TestHiddenThinkingKeepsGroupLiveWhenLastCallMovesToBackground(t *testing.T) {
	d := domain.SessionDetail{
		Turns: []domain.Turn{{ID: "t", Status: domain.ExecutionRunning}},
		Items: []domain.Item{
			{ID: "reply", TurnID: "t", Order: 1, ActivityOrder: 1, Kind: "assistant", Text: "正在检查。", Final: true},
			{ID: "first", TurnID: "t", Order: 2, ActivityOrder: 2, Kind: "tool", Final: true},
			{ID: "last", TurnID: "t", Order: 3, ActivityOrder: 3, Kind: "tool"},
			{ID: "thinking", TurnID: "t", Order: 4, ActivityOrder: 4, Kind: "activity", Presentation: "reasoning"},
		},
		History: &domain.HistoryWindow{First: 1, Last: 4, Groups: []domain.HistoryToolGroup{
			{ID: "first", TurnID: "t", First: 2, Last: 4, Count: 2},
		}},
	}
	var timeline ToolTimeline
	group := func() ToolGroup {
		items := ConversationItems(d)
		rows := TranscriptRows(items, d.Turns, true, d.History)
		return timeline.Groups(items, rows, d, true, true)[1]
	}
	before := group()
	d.Works = []domain.WorkActivity{{ID: "task", Kind: "background", SourceItemID: "last"}}
	for _, final := range []bool{false, true} {
		d.Items[3].Final = final
		if got := group(); !got.Live || got.Open || got.Count != 2 || got.Key != before.Key {
			t.Errorf("background handoff moved progress (thinking final=%v): %+v", final, got)
		}
	}
}

func TestHiddenThinkingDoesNotAttachToLaterResult(t *testing.T) {
	d := domain.SessionDetail{
		Turns: []domain.Turn{{ID: "t", Status: domain.ExecutionRunning}},
		Items: []domain.Item{
			{ID: "reply", TurnID: "t", Order: 1, ActivityOrder: 2, Kind: "assistant", Text: "正在检查。", Final: true},
			{ID: "thinking", TurnID: "t", Order: 2, ActivityOrder: 3, Kind: "activity", Presentation: "reasoning"},
			{ID: "late", TurnID: "t", Order: 3, ActivityOrder: 1, Kind: "tool", Final: true},
		},
	}
	var timeline ToolTimeline
	items := ConversationItems(d)
	rows := TranscriptRows(items, d.Turns, true, nil)
	if got := timeline.Groups(items, rows, d, true, true)[1]; got.Live {
		t.Fatal("a delayed tool result took progress from earlier hidden thinking")
	}
}
