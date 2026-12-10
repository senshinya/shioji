package claudecode

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"shioji/internal/domain"
	"shioji/internal/harness"
)

func TestClaudeRuntimeExposesHostCallbackAndCleansUpOnClose(t *testing.T) {
	dir := t.TempDir()
	envOut := filepath.Join(dir, "env.json")
	fakeNode := filepath.Join(dir, "fake-node")
	script := `#!/bin/sh
cat <<EOF > ` + envOut + `
{
  "url": "$SHIOJI_CALLBACK_URL",
  "token": "$SHIOJI_CALLBACK_TOKEN",
  "session": "$SHIOJI_CALLBACK_SESSION",
  "hosts": "$RYUGI_HOSTS_CONFIG"
}
EOF
read line
printf '{"type":"ready","session_id":"11111111-2222-4333-8444-555555555555"}\n'
while read line; do :; done
`
	if err := os.WriteFile(fakeNode, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	fakeBinary := filepath.Join(dir, "claude")
	if err := os.WriteFile(fakeBinary, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	fakeSDK := filepath.Join(dir, "sdk.mjs")
	if err := os.WriteFile(fakeSDK, []byte("export {};\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	got := make(chan harness.IncomingMessage, 4)
	r := &runtime{
		opts: harness.StartOptions{
			CallerSessionID: "sess-claude-1",
			OnMessage: func(_ context.Context, msg harness.IncomingMessage) error {
				got <- msg
				return nil
			},
		},
		subscription: true,
		ready: domain.Readiness{
			HarnessID:   domain.AgentClaude,
			State:       domain.RuntimeReady,
			Models:      []domain.Model{{ID: "claude-sonnet-4-6", Default: true}},
			Permissions: []string{"default", "read-only"},
		},
		binary:    fakeBinary,
		home:      dir,
		configDir: dir,
		node:      fakeNode,
		sdk:       fakeSDK,
		env:       os.Environ(),
		done:      make(chan struct{}),
		approvals: map[string]approval{},
		work:      map[string]domain.WorkActivity{},
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	sess := domain.Session{
		ID:      "sess-claude-1",
		Context: domain.LaunchContext{CWD: dir},
		Config:  domain.RunConfig{Model: "claude-sonnet-4-6", Permission: "default"},
	}
	threadID, err := r.Create(ctx, sess)
	if err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	defer r.Close(context.Background())

	var captured struct {
		URL     string `json:"url"`
		Token   string `json:"token"`
		Session string `json:"session"`
		Hosts   string `json:"hosts"`
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if raw, readErr := os.ReadFile(envOut); readErr == nil && len(raw) > 0 {
			if json.Unmarshal(raw, &captured) == nil && captured.Hosts != "" {
				break
			}
		}
		time.Sleep(15 * time.Millisecond)
	}
	if captured.Session != "sess-claude-1" || captured.Hosts == "" {
		t.Fatalf("missing callback environment in Claude runtime: %+v", captured)
	}
	if captured.URL != "" || captured.Token != "" {
		t.Fatalf("Claude runtime must not export raw SHIOJI_CALLBACK_URL/TOKEN in subprocess env: %+v", captured)
	}
	if _, err := os.Stat(captured.Hosts); err != nil {
		t.Fatalf("RYUGI_HOSTS_CONFIG missing on disk: %v", err)
	}

	// Read callback URL and token from the runtime's owned bridge (same as callback-deliver does via --url/--token-file).
	cbURL := r.callback.URL()
	cbToken := r.callback.Token()
	req, err := http.NewRequest(http.MethodPost, cbURL, bytes.NewReader([]byte(`{"id":"evt-1","text":"Artideck comment wakeup","session":"sess-claude-1"}`)))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+cbToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("callback HTTP status = %d, want 202", resp.StatusCode)
	}
	select {
	case msg := <-got:
		if msg.SessionID != "sess-claude-1" || msg.SourceRef != threadID || msg.Text != "Artideck comment wakeup" {
			t.Fatalf("unexpected callback message: %+v", msg)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for Claude Code OnMessage callback")
	}

	if err := r.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(captured.Hosts); !os.IsNotExist(err) {
		t.Fatalf("RYUGI_HOSTS_CONFIG was not cleaned up after Close: %v", err)
	}
}
