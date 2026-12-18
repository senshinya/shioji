package antigravity

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"shioji/internal/domain"
)

func TestChildHistorySteps(t *testing.T) {
	o := childObservation{brief: "task", state: "completed"}
	o.parseHistory([]byte(`{"step_index":0,"type":"SYSTEM_MESSAGE","content":"header<SYSTEM_MESSAGE>\n[Message] sender=p priority=HIGH content=task\n</SYSTEM_MESSAGE>"}
{"step_index":1,"type":"PLANNER_RESPONSE","model":"gemini","thinking":"summary","tool_calls":[{"name":"view_file","args":{"path":"a"}},{"name":"run_command"}]}
{"step_index":2,"type":"CHECKPOINT"}
{"step_index":3,"type":"GENERIC","status":"DONE","content":"Created At: 1\nCompleted At: 2\nfile body"}
{"step_index":4,"type":"GENERIC","status":"FAILED","error":"denied"}
{"step_index":5,"type":"PLANNER_RESPONSE","content":"done"}
{"step_index":6,"type":"SYSTEM_MESSAGE","content":"[Message] sender=system priority=HIGH content=internal"}
{"step_index":7,"type":"USER_INPUT","content":"<USER_REQUEST>next</USER_REQUEST>hidden"}
{"step_index":8,"type":"PLANNER_RESPONSE","tool_calls":[{"name":"read_file"}]}
{"step_index":9,"type":"SYSTEM_MESSAGE","content":"[Message] sender=p priority=HIGH content=follow up"}
{"step_index":10,"type":"GENERIC","content":"not a result for step 8"}
{"step_index":11,"type":"ERROR_MESSAGE","error":"oops"}
{"step_index":12,"type":"PLANNER_RESPONSE","content":"partial`))
	a := o.items
	if o.model != "gemini" || len(a) != 8 || !domain.ReasoningSummary(a[0]) || a[0].Text != "summary" ||
		a[1].Presentation != "file-read" || len(a[1].Parts) != 2 || a[1].Parts[1].Text != "file body" ||
		a[2].Status != "failed" || a[2].Parts[0].Text != "denied" || a[3].Text != "done" || a[4].Text != "next" ||
		a[5].Status != "unknown" || len(a[5].Parts) > 0 || a[6].Text != "follow up" || a[7].Text != "oops" {
		t.Fatalf("unexpected history %+v", a)
	}
}

func TestNestedChildHistoryOwnershipAndUpserts(t *testing.T) {
	profile, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root, child, nested, other := domain.NewID(), domain.NewID(), domain.NewID(), domain.NewID()
	dir := func(id string) string {
		return filepath.Join(profile, "antigravity-cli", "brain", id, ".system_generated")
	}
	put := func(id, name, value string) {
		path := filepath.Join(dir(id), name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	launch := func(owner, id, thread string) {
		put(owner, "subagents/"+id+".json", `{"conversationId":"`+id+`","state":"SUBAGENT_STATE_ALIVE"}`)
		put(id, "messages/"+domain.NewID()+".json", `{"recipient":"`+id+`","sender":"`+owner+`","timestamp":"`+time.Now().UTC().Format(time.RFC3339)+`","sourceMetadata":{"rootConversationId":"`+thread+`","conversationId":"`+owner+`","tool":{"toolCall":{"name":"invoke_subagent","id":"launch"}}}}`)
	}
	launch(root, child, root)
	launch(child, nested, root)
	launch(child, other, domain.NewID())
	const log = "logs/transcript.jsonl"
	put(nested, log, `{"step_index":1,"type":"PLANNER_RESPONSE","status":"RUNNING","content":"part"}`)
	put(other, log, `{"step_index":1,"type":"PLANNER_RESPONSE","content":"foreign"}`)
	if err := os.MkdirAll(filepath.Join(dir(child), "logs"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir(other), log), filepath.Join(dir(child), log)); err != nil {
		t.Fatal(err)
	}
	r := &runtime{session: domain.Session{ID: "s", ThreadID: root}}
	r.children.launches = map[string]childLaunch{"launch": {turn: "turn", item: "origin"}}
	var items []domain.Item
	r.options.OnEvent = func(e domain.Event) error {
		if e.Type == "work.item" {
			if e.WorkID != r.children.works[nested].ID || e.WorkItem.TurnID != "turn" || strings.Contains(e.WorkItem.Text, "foreign") {
				t.Fatalf("unowned event %+v", e)
			}
			items = append(items, *e.WorkItem)
		}
		return nil
	}
	scan := func() {
		t.Helper()
		obs := observeChildren(profile, root, nil, map[string]bool{"call:launch": true})
		if err := r.publishChildren(obs); err != nil {
			t.Fatal(err)
		}
	}
	scan()
	scan()
	w := r.children.works[nested]
	if len(r.children.works) != 2 || w.ParentID == "" || w.ParentID != r.children.works[child].ID || w.SourceItemID != "origin" || len(items) != 1 || items[0].Final {
		t.Fatal(r.children.works, items)
	}
	put(nested, log, `{"step_index":1,"type":"PLANNER_RESPONSE","status":"DONE","content":"complete"}`)
	scan()
	if len(items) != 2 || items[0].ID != items[1].ID || items[1].Text != "complete" || !items[1].Final {
		t.Fatal(items)
	}
}
