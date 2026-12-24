package worker

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"shioji/internal/domain"
	"strings"
	"testing"
)

func TestTailHistoryCursorFencedBySnapshot(t *testing.T) {
	dir, err := os.MkdirTemp("", "tail-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	s, err := New(context.Background(), Config{Directory: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	w, err := s.store.CreateWorkspace("tail", []string{t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	op, err := s.store.Accept(domain.Submission{OperationID: "tail", WorkspaceID: w.ID, Text: "hello", Config: domain.RunConfig{Model: "test"}})
	if err != nil {
		t.Fatal(err)
	}
	for i := range 30 {
		if _, err = s.store.Apply(op.SessionID, domain.Event{Type: "item.upsert", Item: &domain.Item{ID: fmt.Sprint(i), Kind: "assistant", Text: strings.Repeat("x", 32000), Final: true}}); err != nil {
			t.Fatal(err)
		}
	}
	var h connectionHistory
	defer h.close()
	q := domain.HistoryQuery{SessionID: op.SessionID, Rounds: 10, TailFirst: true}
	read := func() domain.SessionDetail {
		b, _ := json.Marshal(q)
		a, e := h.handle(s, "session.history", b)
		if e != nil {
			t.Fatal(e)
		}
		return a.(domain.SessionDetail)
	}
	d := read()
	if d.History.First <= 1 || d.History.Last != 31 || h.snapshot == nil {
		t.Fatal(d.History)
	}
	q.WindowFirst, q.WindowLast, q.ThreadID = d.History.WindowFirst, d.History.WindowLast, d.Session.ThreadID
	if _, err = s.store.Apply(op.SessionID, domain.Event{Type: "item.upsert", Item: &domain.Item{ID: "new", Kind: "user", Text: "new", Final: true}}); err != nil {
		t.Fatal(err)
	}
	for d.History.First > 1 {
		q.Before = d.History.First
		next := read()
		if next.History.Last != q.Before-1 || next.Sequence != d.Sequence {
			t.Fatal(next.History)
		}
		d = next
	}
	if h.snapshot != nil {
		t.Fatal("snapshot not released")
	}
}
