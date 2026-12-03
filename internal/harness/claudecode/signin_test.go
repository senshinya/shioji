package claudecode

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"shioji/internal/domain"
	"shioji/internal/harness"
)

func TestSubscriptionSignInManualCodeFlowAndIsolation(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node.js is required for SDK fixture")
	}
	state := t.TempDir()
	profileHome := filepath.Join(state, "agent-profiles", "prof-1")
	if err := os.MkdirAll(profileHome, 0700); err != nil {
		t.Fatal(err)
	}
	stageManagedClaudeSDK(t, state, node, `
export function query() {
  return {
    async initializationResult() {
      return {
        account: { email: "sub@example.com", subscriptionType: "max", tokenSource: "oauth", apiProvider: "firstParty" },
        models: [{ value: "claude-sonnet-4-6", displayName: "Claude Sonnet 4.6", supportsEffort: true, supportedEffortLevels: ["low", "medium", "high"] }],
      };
    },
    async supportedModels() {
      return [{ value: "claude-sonnet-4-6", displayName: "Claude Sonnet 4.6", supportsEffort: true, supportedEffortLevels: ["low", "medium", "high"] }];
    },
    async setPermissionMode() {},
    close() {},
  };
}
`)

	marker := filepath.Join(t.TempDir(), "logged-in")
	capturedEnv := filepath.Join(t.TempDir(), "captured-env")
	capturedCode := filepath.Join(t.TempDir(), "captured-code")
	bin := filepath.Join(t.TempDir(), "claude")
	script := `#!/bin/sh
if [ "$1" = "--help" ]; then
  printf '%s\n' '--restricted --permission-prompts --replay-user-messages'
  exit 0
fi
if [ "$1" = "auth" ] && [ "$2" = "status" ]; then
  if [ -f "` + marker + `" ]; then
    printf '{"loggedIn":true,"authMethod":"claude.ai","apiProvider":"firstParty","email":"sub@example.com","subscriptionType":"max","planTier":"max_5x"}\n'
    exit 0
  fi
  printf '{"loggedIn":false,"authMethod":"none","apiProvider":"firstParty"}\n'
  exit 1
fi
if [ "$1" = "auth" ] && [ "$2" = "login" ] && [ "$3" = "--claudeai" ]; then
  printf 'CLAUDE_CONFIG_DIR=%s\nHOME=%s\nBROWSER=%s\nANTHROPIC_API_KEY=%s\n' "$CLAUDE_CONFIG_DIR" "$HOME" "$BROWSER" "$ANTHROPIC_API_KEY" > "` + capturedEnv + `"
  printf '\033[36mIf the browser did not open, visit: https://claude.com/cai/oauth/authorize?code=true&state=abc123.\033[0m\n'
  printf 'Paste code here if prompted > '
  read -r line
  printf '%s' "$line" > "` + capturedCode + `"
  touch "` + marker + `"
  exit 0
fi
exit 2
`
	if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}

	t.Setenv("ANTHROPIC_API_KEY", "sk-ant-should-not-leak")
	base := NewAccountAdapter(state)
	base.Executable = bin
	profAdapter, err := base.WithAgentProfile("prof-1", "Claude Work", profileHome, domain.AgentProfileAccount)
	if err != nil {
		t.Fatal(err)
	}
	authProvider, ok := profAdapter.(harness.SignInProgressProvider)
	if !ok {
		t.Fatal("claudecode account adapter must implement SignInProgressProvider")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	signIn, challenge, err := authProvider.BeginSignInWithProgress(ctx, domain.SignInBrowser, nil)
	if err != nil {
		t.Fatalf("BeginSignInWithProgress: %v", err)
	}
	if !challenge.ManualCode || challenge.Callback != nil {
		t.Fatalf("expected ManualCode=true with nil Callback, got %+v", challenge)
	}
	if challenge.URL != "https://claude.com/cai/oauth/authorize?code=true&state=abc123" {
		t.Fatalf("unexpected challenge URL: %q", challenge.URL)
	}

	receiver, ok := signIn.(harness.SignInCodeReceiver)
	if !ok {
		t.Fatal("Claude SignIn must implement SignInCodeReceiver")
	}
	if err := receiver.SubmitCode(ctx, "auth-code#abc123"); err != nil {
		t.Fatalf("SubmitCode: %v", err)
	}
	ready, err := signIn.Wait(ctx)
	if err != nil {
		t.Fatalf("Wait: %v", err)
	}
	if ready.Account == nil || ready.Account.Identity != "sub@example.com" || ready.Account.Subscription != "Claude Max" {
		t.Fatalf("unexpected readiness account: %+v", ready.Account)
	}
	gotCode, _ := os.ReadFile(capturedCode)
	if string(gotCode) != "auth-code#abc123" {
		t.Fatalf("captured stdin code = %q, want auth-code#abc123", string(gotCode))
	}
	gotEnv, _ := os.ReadFile(capturedEnv)
	envText := string(gotEnv)
	if !strings.Contains(envText, "CLAUDE_CONFIG_DIR="+profileHome) {
		t.Fatalf("missing literal CLAUDE_CONFIG_DIR in login env:\n%s", envText)
	}
	if !strings.Contains(envText, "BROWSER=/usr/bin/true") {
		t.Fatalf("missing BROWSER=/usr/bin/true in login env:\n%s", envText)
	}
	if strings.Contains(envText, "sk-ant-should-not-leak") {
		t.Fatalf("ANTHROPIC_API_KEY leaked into login env:\n%s", envText)
	}
}

func TestSubscriptionSignInRejectsAlreadyAuthenticated(t *testing.T) {
	state := t.TempDir()
	bin := filepath.Join(t.TempDir(), "claude")
	script := `#!/bin/sh
if [ "$1" = "--help" ]; then
  printf '%s\n' '--restricted --permission-prompts --replay-user-messages'
  exit 0
fi
if [ "$1" = "auth" ] && [ "$2" = "status" ]; then
  printf '{"loggedIn":true,"authMethod":"claude.ai","apiProvider":"firstParty","email":"already@example.com","subscriptionType":"pro"}\n'
  exit 0
fi
exit 1
`
	if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	adapter := NewAccountAdapter(state)
	adapter.Executable = bin
	if _, _, err := adapter.BeginSignIn(context.Background(), domain.SignInBrowser); err == nil {
		t.Fatal("expected already-authenticated account to reject re-sign-in")
	}
}

func TestSubscriptionSignInIgnoresUntrustedURLAndCancelsCleanly(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node.js required")
	}
	state := t.TempDir()
	stageManagedClaudeSDK(t, state, node, `export function query() { return { async initializationResult() { return {}; }, close() {} }; }`)

	bin := filepath.Join(t.TempDir(), "claude")
	script := `#!/bin/sh
if [ "$1" = "--help" ]; then
  printf '%s\n' '--restricted --permission-prompts --replay-user-messages'
  exit 0
fi
if [ "$1" = "auth" ] && [ "$2" = "status" ]; then
  printf '{"loggedIn":false,"authMethod":"none","apiProvider":"firstParty"}\n'
  exit 1
fi
if [ "$1" = "auth" ] && [ "$2" = "login" ]; then
  printf 'Ignore this: https://evil.example/oauth/authorize?code=true\n'
  printf 'Real: https://claude.ai/oauth/authorize?code=true&state=xyz\n'
  sleep 30
  exit 0
fi
exit 1
`
	if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	adapter := NewAccountAdapter(state)
	adapter.Executable = bin
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	signIn, challenge, err := adapter.BeginSignIn(ctx, domain.SignInBrowser)
	if err != nil {
		t.Fatalf("BeginSignIn: %v", err)
	}
	if challenge.URL != "https://claude.ai/oauth/authorize?code=true&state=xyz" {
		t.Fatalf("untrusted URL leaked or wrong match: %q", challenge.URL)
	}
	cancelCtx, cancelDone := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancelDone()
	if err := signIn.Cancel(cancelCtx); err != nil {
		t.Fatalf("Cancel: %v", err)
	}
}

func TestSubscriptionRepairRuntimeWithoutSettingsAPIFile(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node.js required")
	}
	state := t.TempDir()
	stageManagedClaudeSDK(t, state, node, `
export function query() {
  return {
    async initializationResult() {
      return {
        account: { email: "repair@example.com", subscriptionType: "pro", tokenSource: "oauth", apiProvider: "firstParty" },
        models: [{ value: "claude-sonnet-4-6", displayName: "Claude Sonnet 4.6" }],
      };
    },
    async supportedModels() {
      return [{ value: "claude-sonnet-4-6", displayName: "Claude Sonnet 4.6" }];
    },
    async setPermissionMode() {},
    close() {},
  };
}
`)
	bin := filepath.Join(t.TempDir(), "claude")
	script := `#!/bin/sh
if [ "$1" = "--help" ]; then
  printf '%s\n' '--restricted --permission-prompts --replay-user-messages'
  exit 0
fi
if [ "$1" = "auth" ] && [ "$2" = "status" ]; then
  printf '{"loggedIn":true,"authMethod":"claude.ai","apiProvider":"firstParty","email":"repair@example.com","subscriptionType":"pro"}\n'
  exit 0
fi
exit 1
`
	if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	adapter := NewAccountAdapter(state)
	adapter.Executable = bin
	ready, err := adapter.RepairAPIRuntime(context.Background(), nil)
	if err != nil {
		t.Fatalf("RepairAPIRuntime(subscription): %v", err)
	}
	if ready.Account == nil || ready.Account.Identity != "repair@example.com" || len(ready.Models) != 1 {
		t.Fatalf("unexpected repaired readiness: %+v", ready)
	}
}
