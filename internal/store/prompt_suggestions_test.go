package store_test

import (
	"path/filepath"
	"testing"

	"shioji/internal/domain"
	"shioji/internal/store"
)

func TestPromptSuggestionTurnFenceAndWithdrawal(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "worker.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	w := workspace(t, s)
	op, err := s.Accept(domain.Submission{OperationID: "input", WorkspaceID: w.ID, Text: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	done, err := s.Apply(op.SessionID, domain.Event{Type: "turn", Turn: &domain.Turn{ID: "t", Status: domain.ExecutionCompleted}})
	if err != nil {
		t.Fatal(err)
	}
	post := func(id, text string) domain.Event {
		t.Helper()
		e := domain.Event{Type: "prompt.suggestion", SuggestionTurnID: id, PromptSuggestion: text}
		out, err := s.Apply(op.SessionID, e)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if post("old", "stale").Sequence != 0 {
		t.Fatal("published stale suggestion")
	}
	e := post("t", "继续")
	if e.Sequence <= done.Sequence || post("t", "").Sequence <= e.Sequence {
		t.Fatal("missing suggestion or withdrawal")
	}
	session, err := s.SessionRecord(op.SessionID)
	if err != nil || session.Revision != done.Session.Revision {
		t.Fatal("advisory suggestion changed revision", err)
	}
}
