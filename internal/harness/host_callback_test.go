package harness

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestHostCallbackConfigDeliveryAndRetirement(t *testing.T) {
	var received []IncomingMessage
	var replyErr error
	b, err := StartHostCallback(HostCallbackConfig{
		AgentName:  "Claude Code",
		SessionKey: "sess-1234",
		OpPrefix:   "claude-callback:",
		Identity:   func() (string, string) { return "sess-1234", "thread-abcd" },
		OnMessage: func(_ context.Context, msg IncomingMessage) error {
			if replyErr != nil {
				return replyErr
			}
			received = append(received, msg)
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()

	// Private permissions on dir (0700), hosts.json (0600), token (0600), and no raw token in hosts.json.
	dirInfo, err := os.Stat(filepath.Dir(b.HostsFile()))
	if err != nil || dirInfo.Mode().Perm() != 0o700 {
		t.Fatalf("callback dir perms = %v err=%v, want 0700", dirInfo, err)
	}
	hostsRaw, err := os.ReadFile(b.HostsFile())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(hostsRaw), b.Token()) {
		t.Fatal("hosts.json must not embed the bearer token")
	}
	var hostsDoc struct {
		Hosts map[string]struct {
			Env       string   `json:"env"`
			Agent     string   `json:"agent"`
			Command   []string `json:"command"`
			TimeoutMs int      `json:"timeoutMs"`
		} `json:"hosts"`
	}
	if err := json.Unmarshal(hostsRaw, &hostsDoc); err != nil {
		t.Fatal(err)
	}
	entry, ok := hostsDoc.Hosts["shioji"]
	if !ok || entry.Env != callbackEnvSession || entry.Agent != "Claude Code" || len(entry.Command) < 2 || entry.Command[1] != "callback-deliver" {
		t.Fatalf("unexpected hosts.json entry: %+v", entry)
	}

	// AppendHostCallbackEnv strips stale parent values and appends owned ones.
	env := AppendHostCallbackEnv([]string{
		"PATH=/usr/bin",
		"RYUGI_HOSTS_CONFIG=/tmp/stale.json",
		"SHIOJI_CALLBACK_SESSION=stale",
		"SHIOJI_CALLBACK_URL=http://127.0.0.1:1/message",
		"SHIOJI_CALLBACK_TOKEN=stale",
	}, b)
	gotEnv := map[string]string{}
	for _, e := range env {
		if k, v, ok := strings.Cut(e, "="); ok {
			gotEnv[k] = v
		}
	}
	if gotEnv[callbackEnvHosts] != b.HostsFile() || gotEnv[callbackEnvSession] != "sess-1234" || gotEnv[callbackEnvURL] != b.URL() || gotEnv[callbackEnvToken] != b.Token() {
		t.Fatalf("AppendHostCallbackEnv mismatch: %+v", gotEnv)
	}

	// Simulate Artideck cmd.rs delivery payload via runCallbackDeliver.
	payload := `{"protocol":1,"host":"shioji","session":"sess-1234","project":"/tmp/repo","artifact":"artboard/demo","type":"comments","wakeMessage":"Review comments changed on artboard/demo.","event":{"id":"evt-42"}}`
	var out bytes.Buffer
	code, err := runCallbackDeliver([]string{"--url", b.URL(), "--token-file", b.TokenFile()}, strings.NewReader(payload), &out)
	if err != nil || code != 0 || !strings.Contains(out.String(), `"queued"`) {
		t.Fatalf("delivery failed: code=%d err=%v out=%q", code, err, out.String())
	}
	// Redelivering the same event produces the same OperationID for idempotent queueing.
	out.Reset()
	code, err = runCallbackDeliver([]string{"--url", b.URL(), "--token-file", b.TokenFile()}, strings.NewReader(payload), &out)
	if err != nil || code != 0 {
		t.Fatalf("redelivery failed: code=%d err=%v", code, err)
	}
	if len(received) != 2 || received[0].OperationID != received[1].OperationID || received[0].SessionID != "sess-1234" || received[0].SourceRef != "thread-abcd" || received[0].Text != "Review comments changed on artboard/demo." {
		t.Fatalf("unexpected received messages: %+v", received)
	}

	// Transient error -> HTTP 409 -> exit 1 + status "retry".
	replyErr = errors.New("queue temporarily busy")
	out.Reset()
	code, _ = runCallbackDeliver([]string{"--url", b.URL(), "--token-file", b.TokenFile()}, strings.NewReader(payload), &out)
	if code != 1 || !strings.Contains(out.String(), `"retry"`) {
		t.Fatalf("expected retry on transient error, got code=%d out=%q", code, out.String())
	}

	// Retired session error -> HTTP 410 -> exit 10 + status "unsubscribe".
	replyErr = errors.New("callback execution owner has retired")
	out.Reset()
	code, _ = runCallbackDeliver([]string{"--url", b.URL(), "--token-file", b.TokenFile()}, strings.NewReader(payload), &out)
	if code != CallbackUnsubscribeExitCode || !strings.Contains(out.String(), `"unsubscribe"`) {
		t.Fatalf("expected unsubscribe on retired error, got code=%d out=%q", code, out.String())
	}

	// Closing the bridge removes temp files and subsequent delivery unsubscribes cleanly.
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(b.HostsFile()); !os.IsNotExist(err) {
		t.Fatalf("expected hosts.json removed after Close, err=%v", err)
	}
	out.Reset()
	code, _ = runCallbackDeliver([]string{"--url", b.URL(), "--token-file", b.TokenFile()}, strings.NewReader(payload), &out)
	if code != CallbackUnsubscribeExitCode || !strings.Contains(out.String(), `"unsubscribe"`) {
		t.Fatalf("expected unsubscribe after Close, got code=%d out=%q", code, out.String())
	}
}

func TestHostCallbackRecognizedByInstalledArtideckHook(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip("no home dir")
	}
	matches, _ := filepath.Glob(filepath.Join(home, ".artideck", "hook", "*", "adeck-hook"))
	if len(matches) == 0 {
		t.Skip("adeck-hook not installed on this machine")
	}
	hookBin := matches[len(matches)-1]
	projectDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(projectDir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}

	for _, agentName := range []string{"Claude Code", "Antigravity"} {
		t.Run(agentName, func(t *testing.T) {
			sessionID := "11111111-2222-4333-8444-555555555555"
			b, err := StartHostCallback(HostCallbackConfig{
				AgentName:  agentName,
				SessionKey: sessionID,
				OpPrefix:   "test-callback:",
				Identity:   func() (string, string) { return sessionID, "thread-1" },
				OnMessage:  func(context.Context, IncomingMessage) error { return nil },
				Command:    []string{"/usr/bin/true"},
			})
			if err != nil {
				t.Fatal(err)
			}
			defer b.Close()

			cmd := exec.Command(hookBin, "launch-prepare", "--", "comment", "reply", "--project-dir", projectDir, "--artifact", "artboard/demo")
			cmd.Dir = projectDir
			cmd.Env = AppendHostCallbackEnv(os.Environ(), b)
			// Strip any outer session markers so only our custom host matches.
			clean := make([]string, 0, len(cmd.Env))
			for _, e := range cmd.Env {
				k, _, _ := strings.Cut(e, "=")
				switch k {
				case "CODEX_THREAD_ID", "CODEX_SESSION_ID", "CLAUDE_CODE_SESSION_ID", "PI_SESSION_ID", "ANTIGRAVITY_CONVERSATION_ID":
					continue
				}
				clean = append(clean, e)
			}
			cmd.Env = clean
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("adeck-hook launch-prepare failed: %v\n%s", err, string(out))
			}
			var sub struct {
				Host     string `json:"host"`
				Session  string `json:"session"`
				Agent    string `json:"agent"`
				Artifact string `json:"artifact"`
			}
			if err := json.Unmarshal(bytes.TrimSpace(out), &sub); err != nil {
				t.Fatalf("invalid subscription JSON from adeck-hook: %v\nraw=%s", err, string(out))
			}
			if sub.Host != "shioji" || sub.Session != sessionID || sub.Agent != agentName || sub.Artifact != "artboard/demo" {
				t.Fatalf("adeck-hook did not match Shioji custom host: %+v", sub)
			}
		})
	}
}
