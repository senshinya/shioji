package claudecode

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"shioji/internal/domain"
	"shioji/internal/harness"
)

func TestClaudeBackgroundCommandFollowsNativeOutput(t *testing.T) {
	const thread = "11111111-1111-4111-8111-111111111111"
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	tasks := filepath.Join(dir, fmt.Sprintf("claude-%d", os.Getuid()), "-example-project", thread, "tasks")
	if err := os.MkdirAll(tasks, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(tasks, "job123.output")
	write := func(s string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
	}
	db, sid := sdkTestStore(t)
	output := make(chan domain.Event, 8)
	r := runtime{turn: sdkTestTurn("turn"), session: domain.Session{ID: sid, ThreadID: thread}, done: make(chan struct{}),
		opts: harness.StartOptions{OnEvent: func(e domain.Event) error {
			if _, err := db.Apply(sid, e); err != nil {
				return err
			}
			if e.WorkItem != nil {
				output <- e
			}
			return nil
		}}}
	t.Cleanup(func() { close(r.done) })
	if _, err := db.Apply(sid, domain.Event{Type: "turn", Turn: &r.turn.turn}); err != nil {
		t.Fatal(err)
	}
	result, err := json.Marshal("Command running in background with ID: job123. Output is being written to: " + path + ". You will be notified when it completes. To check interim output, use Read on that file path.")
	if err != nil {
		t.Fatal(err)
	}
	feedSDK(t, &r,
		`{"type":"assistant","message":{"id":"message","content":[{"type":"tool_use","id":"call","name":"Bash","input":{"command":"example","run_in_background":true}}]}}`,
		`{"type":"system","subtype":"task_started","task_id":"job123","tool_use_id":"call","run_id":"run-1","task_type":"local_bash","is_backgrounded":true,"description":"Example"}`,
		fmt.Sprintf(`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"call","content":%s}]},"tool_use_result":{"backgroundTaskId":"job123"}}`, result))

	expectOutput := func(want string, final bool) domain.Event {
		t.Helper()
		select {
		case e := <-output:
			if e.WorkItem.Text != want || e.WorkItem.Final != final {
				t.Fatalf("want output %q, final %v, got %+v", want, final, e.WorkItem)
			}
			return e
		case <-time.After(3 * time.Second):
			t.Fatalf("background task never published %q", want)
			return domain.Event{}
		}
	}
	write("starting\n")
	first := expectOutput("starting\n", false)
	write("starting\n进行中\n")
	expectOutput("starting\n进行中\n", false)
	func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		write("starting\n进行中\nfinished")
		feedSDKLocked(t, &r, `{"type":"system","subtype":"task_notification","task_id":"job123","run_id":"run-1","status":"completed","summary":"Done"}`)
	}()
	expectOutput("starting\n进行中\nfinished", true)

	detail, err := db.Work(sid, first.WorkID)
	if err != nil {
		t.Fatal(err)
	}
	if detail.Work.State != "completed" || len(detail.Items) != 1 || detail.Items[0].Item.Text != "starting\n进行中\nfinished" {
		t.Fatalf("reopening the card should return exactly one final output, got %+v", detail)
	}
}

func TestClaudeBackgroundOutputIsBoundToTaskAndSession(t *testing.T) {
	const thread = "11111111-1111-4111-8111-111111111111"
	const other = "22222222-2222-4222-8222-222222222222"
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	root := filepath.Join(dir, fmt.Sprintf("claude-%d", os.Getuid()), "-example-project")
	foreign := filepath.Join(root, other, "tasks", "job123.output")
	path := filepath.Join(root, thread, "tasks", "job123.output")
	for _, parent := range []string{filepath.Dir(foreign), filepath.Dir(path)} {
		if err := os.MkdirAll(parent, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(foreign, []byte("another session"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(foreign, path); err != nil {
		t.Fatal(err)
	}
	if nativeBackgroundOutputPath(foreign, thread, "job123") != "" {
		t.Fatal("accepted the output path of a different session")
	}
	if nativeBackgroundOutputPath(path, thread, "other-job") != "" {
		t.Fatal("accepted the output path of a different task")
	}
	valid := nativeBackgroundOutputPath(path, thread, "job123")
	if valid == "" {
		t.Fatal("rejected the task's own output path")
	}
	if f, err := openBackgroundOutput(valid); err == nil {
		f.Close()
		t.Fatal("followed a task output symlink into another session")
	}
}
