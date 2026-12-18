package antigravity

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/protowire"

	"shioji/internal/domain"
	"shioji/internal/harness"
)

func TestPromptLogRequiresOwnInputAndFinalReply(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, nativeHistoryDirectory)
	if err = os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(dir, fixtureHistoryID+".db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec("CREATE TABLE steps(idx INTEGER PRIMARY KEY,step_type INTEGER,status INTEGER,step_format INTEGER,step_payload BLOB)"); err != nil {
		t.Fatal(err)
	}
	field := func(id protowire.Number, b []byte) []byte {
		return protowire.AppendBytes(protowire.AppendTag(nil, id, protowire.BytesType), b)
	}
	step := func(kind int, b []byte) {
		t.Helper()
		if _, err := db.Exec("INSERT INTO steps(step_type,status,step_format,step_payload) VALUES(?,3,0,?)", kind, b); err != nil {
			t.Fatal(err)
		}
	}
	var final *domain.Turn
	r := &runtime{skillProfile: root, session: domain.Session{ThreadID: fixtureHistoryID}, process: &rpc{}, options: harness.StartOptions{OnEvent: func(e domain.Event) error {
		if e.Turn != nil {
			final = e.Turn
		}
		return nil
	}}}
	user := field(19, field(2, []byte("steer")))
	reply := field(1, []byte("done"))
	step(14, user)
	step(17, []byte("QUOTA_EXHAUSTED"))
	mark := r.markPrompt([]contentBlock{{Type: "text", Text: "steer"}})
	if mark == nil {
		t.Fatal("missing boundary")
	}
	check := func(want domain.ExecutionState) {
		t.Helper()
		if got, msg := mark.outcome("done"); got != want {
			t.Fatalf("got %s %s, want %s", got, msg, want)
		}
	}
	check("")
	step(15, field(20, reply))
	check("")
	step(14, field(19, field(2, []byte("different"))))
	step(15, field(20, reply))
	check("")
	step(14, user)
	step(15, field(20, append(reply, field(7, []byte("call"))...)))
	check("")
	step(15, field(20, reply))
	check(domain.ExecutionCompleted)
	now := time.Now()
	prompt := &nativePrompt{id: 3, receipt: make(chan error, 1)}
	turn := &logicalTurn{turn: domain.Turn{ID: "turn", StartedAt: &now}, primary: make(chan error, 1), prompts: []*nativePrompt{prompt}, steered: true, latestPromptID: 3, log: mark, stream: &domain.Item{Kind: "assistant"}, tools: map[string]domain.Item{"pending": {}}}
	turn.streamBuf.WriteString("previous reply\n\ndone")
	r.active = turn
	r.process.pending.Store(prompt.id, true)
	if r.reconcilePrompt(turn) {
		t.Fatal("settled with unfinished tool")
	}
	turn.tools["pending"] = domain.Item{Presentation: "command", Final: true}
	if r.reconcilePrompt(turn) {
		t.Fatal("settled without a command exit")
	}
	delete(turn.tools, "pending")
	r.requests = map[string]nativeRequest{"pending": {}}
	if r.reconcilePrompt(turn) {
		t.Fatal("settled with approval pending")
	}
	delete(r.requests, "pending")
	if !r.reconcilePrompt(turn) || final == nil || final.Status != domain.ExecutionCompleted || r.active != nil {
		t.Fatalf("lost prompt did not settle: %+v", final)
	}
	if err := r.promptComplete(turn, prompt, packet{Error: &rpcError{Code: -32603}}); err != nil || final.Status != domain.ExecutionCompleted {
		t.Fatal("late reply changed settled turn")
	}
	step(17, []byte("QUOTA_EXHAUSTED private debug data"))
	prompt = &nativePrompt{id: 4}
	r.active = &logicalTurn{turn: domain.Turn{ID: "next", StartedAt: &now}, primary: make(chan error, 1), prompts: []*nativePrompt{prompt}, latestPromptID: 4, log: mark}
	if err := r.promptComplete(r.active, prompt, packet{Result: []byte(`{"stopReason":"end_turn"}`)}); err != nil || final.Status != domain.ExecutionFailed || final.Error != "Antigravity 额度已用尽" {
		t.Fatalf("error reported as success: %+v %v", final, err)
	}
}
