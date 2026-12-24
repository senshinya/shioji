package codex

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"shioji/internal/domain"
	"shioji/internal/harness"
	"shioji/internal/harness/codex/wire"
	"shioji/internal/testutil"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

func TestRealAppServerRunsTwoThreadsAndSurvivesClientContextCancellation(t *testing.T) {
	binary, err := exec.LookPath("codex")
	if err != nil {
		t.Skip("pinned Codex not installed")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/v1/models" {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"data":[{"id":"fixture-model"}]}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "event: response.created\ndata: {\"type\":\"response.created\",\"response\":{\"id\":\"r\"}}\n\nevent: response.output_item.done\ndata: {\"type\":\"response.output_item.done\",\"item\":{\"type\":\"message\",\"id\":\"message\",\"role\":\"assistant\",\"content\":[{\"type\":\"output_text\",\"text\":\"SHIOJI_RUNTIME_OK\"}]}}\n\nevent: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"r\",\"usage\":{\"input_tokens\":4,\"output_tokens\":2,\"total_tokens\":6}}}\n\n")
	}))
	defer server.Close()
	home := t.TempDir()
	config := fmt.Sprintf("model=\"fixture-model\"\nmodel_provider=\"fixture\"\n[model_providers.fixture]\nname=\"Fixture\"\nbase_url=\"%s/v1\"\nwire_api=\"responses\"\nrequires_openai_auth=false\nsupports_websockets=false\n", server.URL)
	// Match NewProvider: this protocol test needs no marketplace clone. An
	// unrelated plugin bootstrap can otherwise outlive Close and race TempDir.
	config += "[features]\nplugins=false\n"
	if err = os.WriteFile(filepath.Join(home, "config.toml"), []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	completed := map[string]bool{}
	items := map[string]string{}
	events := make(chan struct{}, 100)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	startCtx, cancelStart := context.WithCancel(ctx)
	defer cancelStart()
	runtime, err := Start(startCtx, Options{Executable: binary, Home: home, OnEvent: func(e domain.Event) error {
		mu.Lock()
		defer mu.Unlock()
		if e.Turn != nil && e.Turn.Status == "completed" {
			completed[e.SessionID] = true
		}
		if e.Item != nil && e.Item.Kind == "assistant" && e.Item.Final {
			items[e.SessionID] = e.Item.Text
		}
		select {
		case events <- struct{}{}:
		default:
		}
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()
	if len(runtime.Readiness().Models) == 0 {
		t.Fatal("no catalog")
	}
	cancelStart() // Closing the caller's startup context must not own the process lifetime.
	for _, id := range []string{"a", "b"} {
		session := domain.Session{ID: id, Context: domain.LaunchContext{CWD: t.TempDir()}, Config: domain.RunConfig{Model: runtime.Readiness().Models[0].ID, Permission: "read-only"}}
		thread, err := runtime.Create(ctx, session)
		if err != nil {
			t.Fatal(err)
		}
		session.ThreadID = thread
		if _, err = runtime.Submit(ctx, session, "input-"+id, "test "+id); err != nil {
			t.Fatal(err)
		}
	}
	for {
		mu.Lock()
		done := len(completed) == 2
		if done && (!strings.Contains(items["a"], "SHIOJI_RUNTIME_OK") || !strings.Contains(items["b"], "SHIOJI_RUNTIME_OK")) {
			t.Errorf("cross-thread results: %+v", items)
		}
		mu.Unlock()
		if done {
			break
		}
		select {
		case <-events:
		case <-ctx.Done():
			t.Fatal("two sessions did not finish")
		}
	}
}
func TestIncompatibleExecutableNeverReportsReady(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err := Start(ctx, Options{Executable: "/usr/bin/false"})
	if err == nil {
		t.Fatal("incompatible executable reported ready")
	}
}

func TestTurningPlanOffChangesActualNextTurnToDefaultMode(t *testing.T) {
	p := testutil.NewProvider(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	completed := make(chan string, 4)
	r, err := Start(ctx, Options{Home: p.Home, OnEvent: func(e domain.Event) error {
		if e.Turn != nil && e.Turn.Status == "completed" {
			completed <- e.Turn.ID
		}
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	session := domain.Session{ID: "plan-session", Context: domain.LaunchContext{CWD: t.TempDir()}, Config: domain.RunConfig{Model: r.Readiness().Models[0].ID, Permission: "read-only", Plan: true}}
	session.ThreadID, err = r.Create(ctx, session)
	if err != nil {
		t.Fatal(err)
	}
	for _, plan := range []bool{true, false} {
		session.Config.Plan = plan
		id, err := r.Submit(ctx, session, domain.NewID(), "mode test")
		if err != nil {
			t.Fatal(err)
		}
		select {
		case got := <-completed:
			if got != id {
				t.Fatal("wrong turn completed")
			}
		case <-ctx.Done():
			t.Fatal("turn timed out")
		}
	}
	inputs := p.Inputs()
	if len(inputs) != 2 || !strings.Contains(inputs[0], "Plan Mode") || !strings.Contains(inputs[1], "# Collaboration Mode: Default") {
		t.Fatal("turning Plan off did not produce explicit Default collaboration instructions")
	}
}

func TestRejectedThreadCallPreservesSafeSourceMessage(t *testing.T) {
	const reason = "no rollout found for thread id abc-123"
	const prefix = "Codex rejected thread/resume (code -32600)"
	for _, tc := range []struct {
		name, method, message, want string
	}{
		{"missing history", "thread/resume", reason, prefix + ": " + reason},
		{"empty", "thread/resume", "   ", prefix},
		{"fork", "thread/fork", "source turn not found", "Codex rejected thread/fork (code -32600): source turn not found"},
		{"turn", "turn/start", "thread not loaded", "Codex rejected turn/start (code -32600): thread not loaded"},
		{"bearer", "thread/resume", "invalid Bearer example-token", prefix + ": invalid Bearer [已隐藏]"},
		{"key", "thread/resume", "invalid sk-proj-example0123456789", prefix + ": invalid [已隐藏]"},
		{"credentials", "thread/resume", "failed at https://name:pass@example.test/path?token=value\nAuthorization: Bearer hidden\napi_key=private", prefix + ": failed at https://example.test\nAuthorization: [已隐藏]\napi_key=[已隐藏]"},
		{"login", "account/login/start", "do not expose login details", "Codex rejected account/login/start (code -32600)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &Runtime{pending: map[string]chan wire.Message{}, done: make(chan struct{})}
			r.stdin = workInputWriter{write: func(data []byte) (int, error) {
				var req wire.Message
				if err := json.Unmarshal(data, &req); err != nil {
					return 0, err
				}
				r.deliverResponse(wire.Message{ID: req.ID, Error: &wire.RPCError{Code: -32600, Message: tc.message}})
				return len(data), nil
			}}
			err := r.call(t.Context(), tc.method, nil, nil)
			if !harness.IsRejected(err) || err.Error() != tc.want {
				t.Fatalf("got %v, want explicit rejection %q", err, tc.want)
			}
		})
	}
}

func TestResumeRetriesOnlyContentionOnTheRequestedThread(t *testing.T) {
	const busy = "thread abc already has an active writer"
	for _, tc := range []struct {
		name, reason string
		code         int
		secondReply  string
		timeout      time.Duration
		wantCalls    int
	}{
		{"handoff", busy, -32600, "success", 10 * time.Second, 2},
		{"still owned", busy, -32600, "", 10 * time.Second, 5},
		{"caller deadline", busy, -32600, "", 50 * time.Millisecond, 1},
		{"retry timeout", busy, -32600, "timeout", time.Second, 2},
		{"missing", "no rollout found for thread id abc", -32600, "", 10 * time.Second, 1},
		{"unrelated thread", "thread other already has an active writer", -32600, "", 10 * time.Second, 1},
		{"different code", busy, -32603, "", 10 * time.Second, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), tc.timeout)
				defer cancel()
				r := &Runtime{
					done: make(chan struct{}), pending: map[string]chan wire.Message{}, normalizer: NewNormalizer(),
					ready: domain.Readiness{State: "ready", Permissions: []string{"read-only"}, Models: []domain.Model{{ID: "model"}}},
				}
				calls := 0
				r.stdin = workInputWriter{write: func(b []byte) (int, error) {
					var req wire.Message
					var params nativeCallActivity
					if json.Unmarshal(b, &req) != nil || req.Method != "thread/resume" || json.Unmarshal(req.Params, &params) != nil || params.ThreadID != "abc" {
						t.Fatal("unexpected request while resuming", req.Method)
					}
					calls++
					reply := wire.Message{ID: req.ID}
					if tc.secondReply == "timeout" && calls > 1 {
						return len(b), nil
					}
					if tc.secondReply == "success" && calls > 1 {
						reply.Result = json.RawMessage(`{"thread":{"id":"abc"},"cwd":"/work"}`)
					} else {
						reply.Error = &wire.RPCError{Code: tc.code, Message: tc.reason}
					}
					r.deliverResponse(reply)
					return len(b), nil
				}}
				started := time.Now()
				err := r.Resume(ctx, domain.Session{ID: "s", ThreadID: "abc", Context: domain.LaunchContext{CWD: "/work"}, Config: domain.RunConfig{Model: "model", Permission: "read-only"}})
				if calls != tc.wantCalls || calls > 1 && time.Since(started) == 0 {
					t.Fatalf("resume called %d times in %s: %v", calls, time.Since(started), err)
				}
				switch tc.secondReply {
				case "success":
					if err != nil {
						t.Fatal(err)
					}
				case "timeout":
					if !harness.IsUncertain(err) || !strings.Contains(err.Error(), busy) || !strings.Contains(err.Error(), "timed out") {
						t.Fatalf("lost first rejection or timeout: %v", err)
					}
				default:
					if !harness.IsRejected(err) || !strings.Contains(err.Error(), tc.reason) {
						t.Fatalf("lost explicit rejection: %v", err)
					}
				}
			})
		})
	}
}
