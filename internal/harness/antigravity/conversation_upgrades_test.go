package antigravity

import (
	"testing"

	"shioji/internal/domain"
)

func TestAntigravityToolLocationsAndNonExecutionStates(t *testing.T) {
	r, _, events := callbackRuntime()
	r.active = &logicalTurn{
		turn:    domain.Turn{ID: "turn-loc"},
		primary: make(chan error, 1),
		tools:   map[string]domain.Item{},
	}

	sendCallback(t, r, "session/update", `{"sessionId":"native","update":{"sessionUpdate":"tool_call","toolCallId":"read-1","name":"view_file","title":"Read file","kind":"read","locations":[{"path":"/workspace/main.go","line":42}]}}`, "")
	sendCallback(t, r, "session/update", `{"sessionId":"native","update":{"sessionUpdate":"tool_call_update","toolCallId":"read-1","status":"declined","locations":[{"path":"/workspace/main.go","line":42}]}}`, "")

	if len(*events) < 2 {
		t.Fatalf("expected tool events, got %+v", *events)
	}
	last := (*events)[len(*events)-1].Item
	if last == nil {
		t.Fatalf("expected item on last event, got %+v", (*events)[len(*events)-1])
	}
	if last.Status != "declined" || last.NonExecutionKind != "declined" || !last.Final {
		t.Fatalf("expected declined non-execution state, got %+v", last)
	}
	if len(last.Locations) != 1 || last.Locations[0].Path != "/workspace/main.go" || last.Locations[0].Line != 42 {
		t.Fatalf("expected preserved tool locations, got %+v", last.Locations)
	}
}
