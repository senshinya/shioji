package antigravity

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"shioji/internal/domain"
)

func TestNativeChildrenFollowReportsAndSubsequentInstructions(t *testing.T) {
	profile, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	parent, id, peer, other := domain.NewID(), domain.NewID(), domain.NewID(), domain.NewID()
	put := func(session, dir, key string, value any) {
		t.Helper()
		path := filepath.Join(profile, "antigravity-cli", "brain", session, ".system_generated", dir)
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
		data, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(path, key+".json"), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	message := func(to, from, origin, tool, call, content string, sec int64) {
		put(to, "messages", domain.NewID(), map[string]any{
			"recipient": to, "sender": from, "content": content, "timestamp": time.Unix(sec, 0).UTC(),
			"sourceMetadata": map[string]any{"conversationId": origin, "rootConversationId": parent,
				"tool": map[string]any{"conversationId": from, "toolCall": map[string]string{"name": tool, "id": call}}},
		})
	}
	for _, child := range []string{id, peer, other} {
		put(parent, "subagents", child, map[string]any{"conversationId": child, "state": "SUBAGENT_STATE_ALIVE", "subagentDescriptor": map[string]string{"role": "审查"}})
		call := "launch"
		if child == other {
			call = "different-turn"
		}
		message(child, parent, parent, "invoke_subagent", call, "fixture", 1)
	}
	r := &runtime{session: domain.Session{ID: "session", ThreadID: parent}, skillProfile: profile}
	r.children.launches = map[string]childLaunch{"launch": {turn: "turn", item: "item"}}
	events := 0
	r.options.OnEvent = func(e domain.Event) error {
		if e.Type != "work.upsert" || e.Work.OriginRef != parent || e.Work.SourceItemID != "item" || e.Work.TurnID != "turn" || e.Work.CanStop || e.Work.CanSteer {
			t.Fatalf("wrong work: %+v", e.Work)
		}
		events++
		return nil
	}
	check := func(state string) domain.WorkActivity {
		t.Helper()
		if err := r.publishChildren(observeChildren(profile, parent, nil, map[string]bool{"call:launch": true})); err != nil {
			t.Fatal(err)
		}
		got := r.children.works[id]
		if len(r.children.works) != 2 || got.State != state || got.Title != "审查" || got.Brief != "fixture" {
			t.Fatalf("expected %s, got %+v", state, r.children.works)
		}
		return got
	}
	initial := check("running")
	check("running")
	if events != 2 {
		t.Fatal("duplicate updates")
	}
	clear(r.children.launches)
	message(parent, "system", id, "", "", "Subagent "+id+" has gone idle. This was the subagent's most recent response: done", 2)
	completed := check("completed")
	if completed.ID != initial.ID || completed.Latest != "done" || completed.DurationMS == nil || *completed.DurationMS != 1000 || !r.children.works[peer].Active() {
		t.Fatalf("wrong completion: %+v", completed)
	}
	if err := os.RemoveAll(filepath.Join(profile, "antigravity-cli", "brain", parent, ".system_generated", "messages")); err != nil {
		t.Fatal(err)
	}
	check("completed")
	message(id, parent, parent, "send_message", "followup", "next", 4)
	message(parent, id, id, "", "", "out of order", 3)
	if w := check("running"); w.CompletedAt != nil || w.ID != initial.ID || w.Latest != "" {
		t.Fatal("stale report won")
	}
	message(parent, "system", peer, "", "", "[Notice] stopped due to server restart", 5)
	check("running")
	message(parent, "system", "", "", "", "[Notice] stopped due to user force cancellation", 6)
	check("stopped")
	message(id, parent, parent, "send_message", "again", "retry", 7)
	put(parent, "swarm", "members", map[string]any{"members": map[string]any{"worker": map[string]string{"conversation_id": id, "wake_mode": "mentions"}}})
	check("waiting")
	put(parent, "swarm", "members", map[string]any{"members": map[string]any{"worker": map[string]string{"conversation_id": id, "wake_mode": "working"}}})
	check("running")
	put(parent, "subagents", id, map[string]string{"conversationId": id, "state": "SUBAGENT_STATE_KILLED"})
	check("stopped")
	if got := observeChildren(profile, "../"+parent, nil, map[string]bool{"call:launch": true}); len(got) != 0 {
		t.Fatal("cross-session path accepted")
	}
	if err := os.RemoveAll(filepath.Join(profile, "antigravity-cli", "brain", id)); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(peer, filepath.Join(profile, "antigravity-cli", "brain", id)); err != nil {
		t.Fatal(err)
	}
	for _, obs := range observeChildren(profile, parent, nil, map[string]bool{"call:launch": true}) {
		if obs.id == id {
			t.Fatal("followed linked child")
		}
	}
}

func TestMissingChildEvidenceBecomesUnknown(t *testing.T) {
	r := runtime{}
	r.children.works = map[string]domain.WorkActivity{"child": {ID: "work", State: "running"}}
	for i := 0; i < 5; i++ {
		if err := r.publishChildren(nil); err != nil {
			t.Fatal(err)
		}
		if i < 4 && !r.children.works["child"].Active() {
			t.Fatal("transient missing record released work")
		}
	}
	if w := r.children.works["child"]; w.State != "unknown" || w.CompletedAt != nil {
		t.Fatalf("lost evidence: %+v", w)
	}
}
