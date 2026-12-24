package store

import (
	"path/filepath"
	"shioji/internal/domain"
	"strings"
	"testing"
)

func TestHistoryPartialIndexes(t *testing.T) {
	s, e := Open(filepath.Join(t.TempDir(), "db"))
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	for name, query := range map[string]string{
		"items_completed_compactions": "SELECT id FROM items WHERE session_id='s' AND json_extract(body,'$.kind')='activity' AND json_extract(body,'$.presentation')='compaction' AND json_extract(body,'$.status')='completed'",
		"items_history_find":          "SELECT id,position,body FROM items WHERE session_id='s' AND position>0 AND json_extract(body,'$.kind') IN ('user','assistant') ORDER BY position",
	} {
		var a, b, c int
		var plan string
		if e = s.db.QueryRow("EXPLAIN QUERY PLAN "+query).Scan(&a, &b, &c, &plan); e != nil || !strings.Contains(plan, name) {
			t.Errorf("want %s, got %s: %v", name, plan, e)
		}
	}
}

func TestSessionExecutionRetainsGuardsWithoutHistory(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	w, err := s.CreateWorkspace("test", []string{t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	op, err := s.Accept(domain.Submission{OperationID: "input", WorkspaceID: w.ID, Text: "text", Config: domain.RunConfig{Model: "test"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range []domain.Event{{Type: "turn", Turn: &domain.Turn{ID: "t", Status: "running"}}, {Type: "request.open", Request: &domain.PendingRequest{ID: "req", TurnID: "t", Kind: "questions", State: domain.RequestPending}}} {
		if _, err = s.Apply(op.SessionID, e); err != nil {
			t.Fatal(err)
		}
	}
	d, err := s.SessionExecution(op.SessionID)
	if err != nil || d.Session.ID != op.SessionID || len(d.Requests) != 1 || len(d.Turns) != 1 || len(d.Items) != 0 {
		t.Fatal("execution guards", err)
	}
}
