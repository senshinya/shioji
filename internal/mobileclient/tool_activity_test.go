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
		})
	}
}
