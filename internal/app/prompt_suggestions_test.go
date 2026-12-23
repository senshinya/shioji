package app

import (
	"encoding/json"
	"testing"

	"shioji/internal/domain"
)

func TestPromptSuggestionsRespectTurnAndSettings(t *testing.T) {
	m := model()
	m.Snapshot.Sessions = []domain.Session{{ID: "s", WorkspaceID: "w", Status: domain.ExecutionCompleted, Completion: &domain.ReplyCompletion{TurnID: "t"}}}
	send := func(id string) {
		t.Helper()
		e := domain.Event{Type: "prompt.suggestion", SessionID: "s", SuggestionTurnID: id, PromptSuggestion: "继续", Sequence: m.Sequence + 1}
		if err := m.ApplyEvent(e); err != nil {
			t.Fatal(err)
		}
	}
	send("old")
	if m.PromptSuggestions["s"] != "" {
		t.Fatal("stale turn suggested")
	}
	send("t")
	if m.PromptSuggestions["s"] != "继续" {
		t.Fatal("current turn missing")
	}
	if err := m.ApplyEvent(domain.Event{Type: "history.reset", SessionID: "s", Sequence: m.Sequence + 1}); err != nil {
		t.Fatal(err)
	}
	if m.PromptSuggestions["s"] != "" {
		t.Fatal("suggestion survived reset")
	}
	if err := json.Unmarshal([]byte(`{"disablePromptSuggestions":true}`), &m.Preferences); err != nil {
		t.Fatal(err)
	}
	send("t")
	if m.PromptSuggestions["s"] != "" {
		t.Fatal("disabled suggestion")
	}

}

func TestPromptSuggestionRequestIsOptInOnWire(t *testing.T) {
	for _, disabled := range []bool{false, true} {
		m := model()
		m.Preferences.DisablePromptSuggestions = disabled
		m.Drafts["home"] = "hello"
		in, err := m.BeginSubmission()
		if err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(in)
		var flags struct{ RequestPromptSuggestion bool }
		if err := json.Unmarshal(b, &flags); err != nil || flags.RequestPromptSuggestion == disabled {
			t.Fatalf("suggestion request did not reflect disabled=%v", disabled)
		}
	}
}
