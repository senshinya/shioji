package antigravity

import (
	"encoding/json"
	"testing"
	"time"

	"shioji/internal/domain"
)

func TestPromptSuggestionBeforeAndAfterSettlement(t *testing.T) {
	now := time.Now()
	turn := &logicalTurn{turn: domain.Turn{ID: "t", StartedAt: &now}, outcome: domain.ExecutionCompleted}
	r := runtime{active: turn, session: domain.Session{ID: "s", ThreadID: "thread"}}
	var events []domain.Event
	r.options.OnEvent = func(e domain.Event) error { events = append(events, e); return nil }
	send := func(id, list string) {
		t.Helper()
		if err := r.handle(packet{Method: "session/update", Params: json.RawMessage(`{"sessionId":"` + id + `","update":{"sessionUpdate":"prompt_suggestions_update","suggestions":` + list + `}}`)}); err != nil {
			t.Fatal(err)
		}
	}
	const choices = `[{"prompt":[{"type":"image"}]},{"prompt":[{"type":"text","text":"运行"},{"type":"text","text":"测试"}]}]`
	send("thread", choices)
	if len(events) != 0 {
		t.Fatal("published before terminal event")
	}
	if err := r.finishIfSettled(turn); err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 || events[0].Type != "turn" || events[1].SuggestionTurnID != "t" || events[1].PromptSuggestion != "运行测试" {
		t.Fatalf("missing buffered suggestion: %+v", events)
	}
	send("other", choices)
	send("thread", "[]")
	if len(events) != 3 || events[2].Type != "prompt.suggestion" || events[2].PromptSuggestion != "" {
		t.Fatal("wrong session or missed withdrawal", events)
	}
}
