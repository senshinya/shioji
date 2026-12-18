package claudecode

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"shioji/internal/domain"
	"shioji/internal/harness"
)

func TestResumeChecksTheSelectedClaudeProfile(t *testing.T) {
	s := domain.Session{ID: "local", ThreadID: domain.NewID()}
	r := runtime{configDir: t.TempDir(), externalHome: t.TempDir()}
	put := func(dir, body string) {
		path := filepath.Join(dir, "projects", "fixture")
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(path, s.ThreadID+".jsonl"), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	put(r.externalHome, `{"type":"user"}`)
	if err := r.Resume(t.Context(), s); err == nil || !strings.Contains(err.Error(), "没有可恢复") {
		t.Fatalf("missing target transcript: %v", err)
	}
	put(r.configDir, `{"type":"summary"}`)
	if err := r.checkTranscript(t.Context(), s); err == nil {
		t.Fatal("metadata only")
	}
	put(r.configDir, "{\"type\":\"summary\"}\n{\"type\":\"assistant\"}\n")
	if err := r.checkTranscript(t.Context(), s); err != nil {
		t.Fatal(err)
	}
}

func TestSessionWritesLostAfterResult(t *testing.T) {
	var events []domain.Event
	r := runtime{session: domain.Session{ID: "s", ThreadID: "native"}, lastResult: completedResult{turnID: "finished"}, opts: harness.StartOptions{OnEvent: func(e domain.Event) error { events = append(events, e); return nil }}}
	feedSDK(t, &r,
		`{"type":"system","subtype":"session_writes_lost","session_id":"native","lost":["transcript"],"transcript_session_ids":["earlier"]}`,
		`{"type":"system","subtype":"session_writes_lost","session_id":"other","lost":["global_config"]}`,
		`{"type":"system","subtype":"session_writes_lost","session_id":"native","isReplay":true,"lost":["global_config"]}`,
		`{"type":"system","subtype":"session_writes_lost","session_id":"native","uuid":"lost","error_code":"EDQUOT","lost":["transcript","global_config"],"transcript_session_ids":["native"]}`)
	if len(events) != 1 || events[0].Type != "item.upsert" || events[0].Item.TurnID != "finished" || events[0].Item.SystemNotice.Level != "warning" || !strings.Contains(events[0].Item.SystemNotice.Detail, "配额") {
		t.Fatal(events)
	}
}
