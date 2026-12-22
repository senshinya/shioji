package claudecode

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"shioji/internal/domain"
	"shioji/internal/harness"
)

func TestSubscriptionRuntimeValidatesMultiModelAndSkipsLoopbackProxy(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node.js required")
	}
	state := t.TempDir()
	envOut := filepath.Join(t.TempDir(), "runtime-env.json")
	sdkBody := `
import fs from "node:fs";
export function query({ options }) {
  fs.writeFileSync(` + "`" + envOut + "`" + `, JSON.stringify({
    ANTHROPIC_API_KEY: process.env.ANTHROPIC_API_KEY || "",
    ANTHROPIC_BASE_URL: process.env.ANTHROPIC_BASE_URL || "",
    CLAUDE_CONFIG_DIR: process.env.CLAUDE_CONFIG_DIR || "",
    CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC: process.env.CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC || "",
    model: options.model || "",
  }));
  return {
    async initializationResult() {
      return { commands: [] };
    },
    async *[Symbol.asyncIterator]() {},
    close() {},
  };
}
`
	stageManagedClaudeSDK(t, state, node, sdkBody)
	cwd := t.TempDir()
	r := &runtime{
		subscription: true,
		ready: domain.Readiness{
			HarnessID:   domain.AgentClaude,
			State:       domain.RuntimeReady,
			Models:      []domain.Model{{ID: "claude-opus-4-6", Efforts: []string{"low", "high"}, Fast: true}, {ID: "claude-sonnet-4-6", Efforts: []string{"low"}}},
			Permissions: []string{permissionDefault},
		},
		binary:    "/usr/bin/true",
		node:      filepath.Join(state, "agent-runtimes", "claude-sdk-node", "22.23.5", "node-v22.23.5-darwin-arm64", "bin", "node"),
		sdk:       filepath.Join(state, "agent-runtimes", "claude-agent-sdk", "0.3.321", "package", "sdk.mjs"),
		env:       []string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME"), "ANTHROPIC_API_KEY=leak", "ANTHROPIC_BASE_URL=http://leak"},
		home:      filepath.Join(state, "claude-system"),
		done:      make(chan struct{}),
		approvals: map[string]approval{},
	}
	if err := os.MkdirAll(r.home, 0700); err != nil {
		t.Fatal(err)
	}
	if err := r.Validate(domain.RunConfig{Model: "claude-opus-4-6", Effort: "high", Fast: true}); err != nil {
		t.Fatalf("Validate valid subscription model failed: %v", err)
	}
	if err := r.Validate(domain.RunConfig{Model: "claude-sonnet-4-6", Fast: true}); err == nil {
		t.Fatal("Validate should reject fast=true on model without fast support")
	}
	if err := r.Validate(domain.RunConfig{Model: "unknown-model"}); err == nil {
		t.Fatal("Validate should reject unknown model")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	sess := domain.Session{
		ID:      "sess-1",
		Context: domain.LaunchContext{CWD: cwd},
		Config:  domain.RunConfig{Model: "claude-opus-4-6", Permission: permissionDefault},
	}
	if _, err := r.Create(ctx, sess); err != nil {
		t.Fatalf("Create subscription runtime: %v", err)
	}
	defer r.Close(context.Background())

	if r.stopProxy != nil {
		t.Fatal("subscription runtime must not start API loopback proxy")
	}
	raw, err := os.ReadFile(envOut)
	if err != nil {
		t.Fatalf("read captured env: %v", err)
	}
	var got map[string]string
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got["ANTHROPIC_API_KEY"] != "" || got["ANTHROPIC_BASE_URL"] != "" {
		t.Fatalf("API env leaked into subscription runtime: %+v", got)
	}
	if got["CLAUDE_CONFIG_DIR"] != "" {
		t.Fatalf("system default subscription must not force CLAUDE_CONFIG_DIR: %+v", got)
	}
	if got["CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC"] != "" {
		t.Fatalf("subscription runtime must not set CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC: %+v", got)
	}
	if got["model"] != "claude-opus-4-6" {
		t.Fatalf("expected model=claude-opus-4-6, got %q", got["model"])
	}
}

func TestAPIProfileRuntimeExportsDefaultModelAliases(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node.js required")
	}
	state := t.TempDir()
	envOut := filepath.Join(t.TempDir(), "api-runtime-env.json")
	sdkBody := `
import fs from "node:fs";
export function query({ options }) {
  fs.writeFileSync(` + "`" + envOut + "`" + `, JSON.stringify({
    ANTHROPIC_DEFAULT_OPUS_MODEL: process.env.ANTHROPIC_DEFAULT_OPUS_MODEL || "",
    ANTHROPIC_DEFAULT_SONNET_MODEL: process.env.ANTHROPIC_DEFAULT_SONNET_MODEL || "",
    ANTHROPIC_DEFAULT_HAIKU_MODEL: process.env.ANTHROPIC_DEFAULT_HAIKU_MODEL || "",
    ANTHROPIC_SMALL_FAST_MODEL: process.env.ANTHROPIC_SMALL_FAST_MODEL || "",
    CLAUDE_CODE_SUBAGENT_MODEL: process.env.CLAUDE_CODE_SUBAGENT_MODEL || "",
    model: options.model || "",
  }));
  return {
    async initializationResult() {
      return { commands: [] };
    },
    async *[Symbol.asyncIterator]() {},
    close() {},
  };
}
`
	stageManagedClaudeSDK(t, state, node, sdkBody)
	cwd := t.TempDir()
	home := filepath.Join(state, "profile-home")
	if err := os.MkdirAll(home, 0700); err != nil {
		t.Fatal(err)
	}
	r := &runtime{
		subscription: false,
		config: configuration{
			Endpoint: "https://gateway.example/v1",
			Model:    "default-model",
			Key:      "sk-test",
		},
		ready: domain.Readiness{
			HarnessID:   "profile-gemini",
			State:       domain.RuntimeReady,
			Models:      []domain.Model{{ID: "default-model", Default: true}, {ID: "gemini-4-neon"}},
			Permissions: []string{permissionDefault},
		},
		binary:    "/usr/bin/true",
		node:      filepath.Join(state, "agent-runtimes", "claude-sdk-node", "22.23.5", "node-v22.23.5-darwin-arm64", "bin", "node"),
		sdk:       filepath.Join(state, "agent-runtimes", "claude-agent-sdk", "0.3.321", "package", "sdk.mjs"),
		env:       []string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME")},
		home:      home,
		done:      make(chan struct{}),
		approvals: map[string]approval{},
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	sess := domain.Session{
		ID:      "sess-api-1",
		Context: domain.LaunchContext{CWD: cwd},
		Config:  domain.RunConfig{Model: "gemini-4-neon", Permission: permissionDefault},
	}
	if _, err := r.Create(ctx, sess); err != nil {
		t.Fatalf("Create API profile runtime: %v", err)
	}
	defer r.Close(context.Background())

	raw, err := os.ReadFile(envOut)
	if err != nil {
		t.Fatalf("read captured env: %v", err)
	}
	var got map[string]string
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if !r.NeedsConfigReload(domain.RunConfig{Model: "default-model"}) {
		t.Fatal("switching aliases must replace the idle process")
	}
	for _, key := range []string{
		"model",
		"ANTHROPIC_DEFAULT_OPUS_MODEL",
		"ANTHROPIC_DEFAULT_SONNET_MODEL",
		"ANTHROPIC_DEFAULT_HAIKU_MODEL",
		"ANTHROPIC_SMALL_FAST_MODEL",
		"CLAUDE_CODE_SUBAGENT_MODEL",
	} {
		if got[key] != "gemini-4-neon" {
			t.Fatalf("expected %s=gemini-4-neon, got %q (all=%+v)", key, got[key], got)
		}
	}
}

func TestSubscriptionAuthFailureDistinguishes403AndEmitsQuotaPush(t *testing.T) {
	var events []domain.Event
	now := time.Now().UTC()
	r := &runtime{
		subscription: true,
		ready: domain.Readiness{
			HarnessID: domain.AgentClaude,
			Account:   &domain.RuntimeAccount{Mode: "account", State: "authenticated", Subscription: "Claude Pro"},
		},
		session: domain.Session{ID: "sess-auth", ThreadID: "thread-auth"},
		opts: harness.StartOptions{OnEvent: func(e domain.Event) error {
			events = append(events, e)
			return nil
		}},
		done: make(chan struct{}),
	}
	r.turn = &activeTurn{turn: domain.Turn{ID: "t1", StartedAt: &now}, items: map[string]domain.Item{}}

	// Stream rate_limit_event emits quota.updated
	if err := r.processFrame(frame{
		Type: "rate_limit_event",
		RateLimit: claudeRateLimitPayload{
			Status:        "allowed",
			RateLimitType: "five_hour",
			Utilization:   float64Ptr(0.32),
			ResetsAt:      now.Add(time.Hour).Unix(),
		},
	}); err != nil {
		t.Fatalf("processFrame(rate_limit_event): %v", err)
	}
	var gotQuota bool
	for _, e := range events {
		if e.Type == "quota.updated" && e.Quota != nil && len(e.Quota.Windows) == 1 && *e.Quota.Windows[0].UsedPercent == 32 {
			gotQuota = true
		}
	}
	if !gotQuota {
		t.Fatalf("expected quota.updated event with 32%% five_hour, got %+v", events)
	}

	// Non-403 authentication_failed sets Failure.Class="auth" and Code="authentication_failed"
	r.turn.errorCode = "authentication_failed"
	if err := r.processFrame(frame{Type: "result", Subtype: "error", IsError: true, ResultText: "OAuth token expired"}); err != nil {
		t.Fatalf("processFrame(result): %v", err)
	}
	lastTurn := events[len(events)-1].Turn
	if lastTurn == nil || lastTurn.Failure == nil || lastTurn.Failure.Class != "auth" || lastTurn.Failure.Code != "authentication_failed" {
		t.Fatalf("expected auth failure with code authentication_failed, got %+v", lastTurn)
	}

	// 403 authentication_failed preserves original permission text and sets Code="403"
	r.turn = &activeTurn{turn: domain.Turn{ID: "t2", StartedAt: &now}, items: map[string]domain.Item{}, errorCode: "authentication_failed"}
	if err := r.processFrame(frame{Type: "result", Subtype: "error", IsError: true, APIErrorStatus: 403, ResultText: "Organization policy forbids this model"}); err != nil {
		t.Fatalf("processFrame(403): %v", err)
	}
	turn403 := events[len(events)-1].Turn
	if turn403 == nil || turn403.Failure == nil || turn403.Failure.Code != "403" || !strings.Contains(turn403.Error, "Organization policy forbids this model") {
		t.Fatalf("expected 403 failure to preserve message, got %+v", turn403)
	}
}

func TestSystemDefaultConversationImportFiltersInternalForksAndStagesOutsideExternalHome(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node.js required")
	}
	stateDir := t.TempDir()
	externalHome := t.TempDir()
	cwd := t.TempDir()
	canonicalCWD, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		t.Fatal(err)
	}
	internalForkID := "11111111-1111-4111-8111-111111111111"
	externalID := "22222222-2222-4222-8222-222222222222"

	// Record internalForkID in stateDir/shioji-history as a Shioji-owned fork.
	if err := os.MkdirAll(filepath.Join(stateDir, "shioji-history"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stateDir, "shioji-history", internalForkID+".json"), []byte(`{"Source":"`+externalID+`"}`), 0600); err != nil {
		t.Fatal(err)
	}

	sdk := filepath.Join(t.TempDir(), "sdk.mjs")
	if err := os.WriteFile(sdk, []byte(`
export async function listSessions({ dir }) {
  return [
    { sessionId: "`+internalForkID+`", summary: "Shioji internal fork", cwd: dir, lastModified: 2000 },
    { sessionId: "`+externalID+`", summary: "Real CLI session", cwd: dir, lastModified: 1000 },
  ];
}
`), 0600); err != nil {
		t.Fatal(err)
	}

	r := &runtime{
		subscription: true,
		ready:        domain.Readiness{HarnessID: domain.AgentClaude},
		home:         stateDir,
		configDir:    "", // system default
		externalHome: externalHome,
		node:         node,
		sdk:          sdk,
	}
	cat, err := r.Conversations(context.Background(), []string{canonicalCWD}, "")
	if err != nil {
		t.Fatalf("Conversations: %v", err)
	}
	if len(cat.Items) != 1 || cat.Items[0].SourceRef != externalID {
		t.Fatalf("expected only external session %s (filtering internal fork %s), got %+v", externalID, internalForkID, cat.Items)
	}
}
