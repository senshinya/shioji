package antigravity

import (
	"bytes"
	"encoding/json"
	"shioji/internal/domain"
	"testing"
)

type childControlWriter struct{ bytes.Buffer }

func (*childControlWriter) Close() error { return nil }

func TestIndependentControlNeverTargetsParentOrUnboundChild(t *testing.T) {
	var pipe childControlWriter
	s := domain.Session{ID: "local", ThreadID: "parent"}
	w := domain.WorkActivity{ID: "child", Reference: "native-child", OriginRef: s.ThreadID, CanStop: true, CanSteer: true}
	r := runtime{session: s, process: &rpc{in: &pipe, done: make(chan struct{})}, children: childMonitor{works: map[string]domain.WorkActivity{w.Reference: w}}}
	if err := r.StopWork(t.Context(), s, w.ID); err == nil {
		t.Fatal("stopped unbound child")
	}
	r.children.runs = map[string]*childRun{w.Reference: {}}
	if err := r.StopWork(t.Context(), domain.Session{ID: s.ID, ThreadID: "replaced"}, w.ID); err == nil {
		t.Fatal("stale parent")
	}
	if err := r.SendWork(t.Context(), s, domain.WorkInput{SessionID: s.ID, WorkID: w.ID, Mode: "steer", Text: "/goal x"}); err == nil {
		t.Fatal("injected a privileged command")
	}
	if pipe.Len() != 0 {
		t.Fatal("unexpected ACP write")
	}
	for range 2 {
		if err := r.StopWork(t.Context(), s, w.ID); err != nil {
			t.Fatal(err)
		}
	}
	var msg struct {
		Method string
		Params struct{ SessionID string }
	}
	if err := json.Unmarshal(pipe.Bytes(), &msg); err != nil || msg.Method != "session/cancel" || msg.Params.SessionID != w.Reference {
		t.Fatal(msg, err)
	}
}
