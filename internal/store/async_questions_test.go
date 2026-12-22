package store

import (
	"testing"

	"shioji/internal/domain"
)

func TestAsyncMessageHistoryRestoresOnlyMatchingItems(t *testing.T) {
	s, _, session := archiveFixture(t)
	if _, err := s.db.Exec("UPDATE sessions SET body=json_set(body, '$.threadId', ?) WHERE id=?", "thread", session.ID); err != nil {
		t.Fatal(err)
	}
	detail, err := s.Session(session.ID, 0, 1)
	if err != nil {
		t.Fatal(err)
	}
	session = detail.Session
	old := domain.Item{ID: "question", TurnID: "turn", Kind: "assistant", Text: "When?\n- Now", Final: true}
	if _, err := s.Apply(session.ID, domain.Event{Type: "item.upsert", Item: &old}); err != nil {
		t.Fatal(err)
	}
	source := old
	source.Questions = []domain.Question{{ID: "opaque", Text: "When?", Options: []domain.Option{{Label: "Now"}}}}
	missing := source
	missing.ID = "removed-by-history-replacement"
	notice := domain.Item{ID: "notice", TurnID: "turn", Kind: "assistant", Text: "Checking", Phase: "final_answer", Final: true}
	answer := domain.Item{ID: "answer", TurnID: "turn", Kind: "assistant", Text: "Done", Phase: "final_answer", Final: true}
	for _, item := range []domain.Item{notice, answer} {
		if _, err := s.Apply(session.ID, domain.Event{Type: "item.upsert", Item: &item}); err != nil {
			t.Fatal(err)
		}
	}
	notice.Phase = "commentary"
	changed := answer
	changed.Phase, changed.Text = "commentary", "Different"
	history := domain.RecoveryHistory{Available: true, Items: []domain.Item{source, missing, notice, changed, answer}}
	stale := session
	stale.ThreadID = "old-thread"
	if err := s.RestoreTranscriptMessages(stale, history); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Question(session.ID, source.ID, "opaque"); err == nil {
		t.Fatal("outdated thread changed the transcript")
	}
	if got, err := s.Item(session.ID, notice.ID); err != nil || got.Phase != "final_answer" {
		t.Fatalf("stale thread changed the phase: %+v %v", got, err)
	}
	if err := s.RestoreTranscriptMessages(session, history); err != nil {
		t.Fatal(err)
	}
	if q, err := s.Question(session.ID, source.ID, "opaque"); err != nil || q.Text != "When?" {
		t.Fatalf("old question was not restored: %+v %v", q, err)
	}
	if _, err := s.Question(session.ID, missing.ID, "opaque"); err == nil {
		t.Fatal("historical hydration resurrected a deleted message")
	}
	for _, want := range []domain.Item{notice, answer} {
		got, err := s.Item(session.ID, want.ID)
		if err != nil || got.Phase != want.Phase || got.Text != want.Text || !got.Final {
			t.Fatalf("unexpected message after reload: %+v %v", got, err)
		}
	}
	before, err := s.JournalSequence()
	if err != nil {
		t.Fatal(err)
	}
	if err := s.RestoreTranscriptMessages(session, history); err != nil {
		t.Fatal(err)
	}
	if after, err := s.JournalSequence(); err != nil || after != before {
		t.Fatalf("repeated reload published more events: %d -> %d, %v", before, after, err)
	}
}
