package claudecode

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"shioji/internal/domain"
	"shioji/internal/harness"
	"shioji/internal/harness/modelapi"
)

func TestClaudeApplyCapabilitiesAndContextWindowReload(t *testing.T) {
	home := t.TempDir()
	ready := domain.Readiness{
		Models: []domain.Model{{ID: "gemini-4-neon", Name: "gemini-4-neon", Default: true}},
	}
	ready = applyCapabilities(ready, configuration{Model: "gemini-4-neon"}, modelapi.AnthropicCapabilities{
		ContextWindow: 1_048_576,
	}, sdkCapabilities{})
	if ready.Models[0].ContextWindow != 1_048_576 {
		t.Fatalf("applyCapabilities ContextWindow = %d, want 1048576", ready.Models[0].ContextWindow)
	}

	r := &runtime{
		home:   home,
		config: configuration{Model: "gemini-4-neon"},
		ready:  ready,
	}
	// Before process start, NeedsConfigReload is always false.
	if r.NeedsConfigReload(domain.RunConfig{Model: "gemini-4-neon"}) {
		t.Fatal("unstarted runtime should not request reload")
	}

	// Simulate launched process with gateway-detected 1,048,576 context window.
	r.process = &exec.Cmd{}
	r.launchedContextWindow = 1_048_576
	if r.NeedsConfigReload(domain.RunConfig{Model: "gemini-4-neon"}) {
		t.Fatal("matching context window should not trigger reload")
	}

	// Writing a manual override must trigger idle-boundary reload.
	path := filepath.Join(home, harness.ProfileContextWindowsFile)
	if err := os.WriteFile(path, []byte(`{"gemini-4-neon":200000}`), 0600); err != nil {
		t.Fatal(err)
	}
	if r.effectiveContextWindow("gemini-4-neon") != 200_000 {
		t.Fatalf("manual override effectiveContextWindow = %d, want 200000", r.effectiveContextWindow("gemini-4-neon"))
	}
	if !r.NeedsConfigReload(domain.RunConfig{Model: "gemini-4-neon"}) {
		t.Fatal("expected NeedsConfigReload after manual context window override")
	}

	// Clearing the override restores 1,048,576 and matches launched value again.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if r.NeedsConfigReload(domain.RunConfig{Model: "gemini-4-neon"}) {
		t.Fatal("restored automatic value should match launched context window")
	}
}

func TestClaudeRuntimeStartInjectsMaxContextTokensEnv(t *testing.T) {
	home := t.TempDir()
	workspace := t.TempDir()
	envOut := filepath.Join(t.TempDir(), "env.json")

	// Minimal fake node binary that dumps CLAUDE_CODE_MAX_CONTEXT_TOKENS, emits ready, and exits on EOF.
	fakeNode := filepath.Join(t.TempDir(), "fake-node")
	script := "#!/bin/sh\n" +
		`printf '{"maxContext":"%s"}\n' "$CLAUDE_CODE_MAX_CONTEXT_TOKENS" > ` + envOut + "\n" +
		`printf '{"type":"ready"}\n'` + "\n" +
		"cat >/dev/null\n"
	if err := os.WriteFile(fakeNode, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}

	r := &runtime{
		home: home,
		node: fakeNode,
		sdk:  "/unused",
		env:  []string{"PATH=/usr/bin:/bin", "HOME=" + t.TempDir()},
		config: configuration{
			Endpoint: "https://gw.example.internal/anthropic",
			Key:      "sk-test",
			Model:    "gemini-4-neon",
		},
		ready: domain.Readiness{
			State: domain.RuntimeReady,
			Models: []domain.Model{
				{ID: "gemini-4-neon", Name: "gemini-4-neon", Default: true, ContextWindow: 1_048_576},
			},
		},
		done:           make(chan struct{}),
		approvals:      map[string]approval{},
		work:           map[string]domain.WorkActivity{},
		workRunIDs:     map[string]string{},
		foregroundWork: map[string]foregroundWorkInfo{},
		workCalls:      map[string]string{},
		workPlan:       map[string]bool{},
		workPermission: map[string]string{},
		workTools:      map[string]map[string]domain.Item{},
		workOutputs:    map[string]*backgroundOutput{},
		workReplies:    map[string]chan bool{},
		settledWork:    map[string]settledWorkInfo{},
		usageReplies:   map[string]chan json.RawMessage{},
	}

	session := domain.Session{
		ID:       "sess-1",
		ThreadID: "thread-1",
		Context:  domain.LaunchContext{CWD: workspace},
		Config:   domain.RunConfig{Model: "gemini-4-neon", Permission: permissionDefault},
	}
	if err := r.start(context.Background(), session, false); err != nil {
		t.Fatalf("start failed: %v", err)
	}
	_ = r.Close(context.Background())

	raw, err := os.ReadFile(envOut)
	if err != nil {
		t.Fatalf("fake node did not write env file: %v", err)
	}
	var captured struct {
		MaxContext string `json:"maxContext"`
	}
	if err := json.Unmarshal(raw, &captured); err != nil {
		t.Fatalf("unmarshal captured env %q: %v", string(raw), err)
	}
	if captured.MaxContext != "1048576" {
		t.Fatalf("CLAUDE_CODE_MAX_CONTEXT_TOKENS = %q, want 1048576", captured.MaxContext)
	}
	if r.launchedContextWindow != 1_048_576 {
		t.Fatalf("launchedContextWindow = %d, want 1048576", r.launchedContextWindow)
	}
}
