package claudecode

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"shioji/internal/domain"
	"shioji/internal/harness"
)

func TestConvertClaudeUsageResponseToQuotaSnapshot(t *testing.T) {
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	raw := json.RawMessage(`{
		"rate_limits_available": true,
		"rate_limits": {
			"five_hour": {"utilization": 42.5, "resets_at": "2026-12-03T15:00:00Z"},
			"seven_day": {"utilization": 81, "resets_at": "2026-12-10T00:00:00Z"},
			"model_scoped": [
				{"display_name": "Sonnet", "utilization": 30, "resets_at": "2026-12-10T00:00:00Z"}
			],
			"spend": {
				"enabled": true,
				"used": {"amount_minor": 1250, "currency": "USD", "exponent": 2},
				"limit": {"amount_minor": 5000, "currency": "USD", "exponent": 2}
			}
		}
	}`)

	snap, scopedName, err := convertClaudeUsageResponse(domain.AgentClaude, raw, "Claude Max", domain.QuotaSourcePoll, now)
	if err != nil {
		t.Fatalf("convertClaudeUsageResponse: %v", err)
	}
	if snap.Kind != domain.QuotaKindClaude || snap.PlanType != "Claude Max" {
		t.Fatalf("unexpected header: kind=%q plan=%q", snap.Kind, snap.PlanType)
	}
	if len(snap.Windows) != 2 {
		t.Fatalf("want 2 windows (5h, 7d), got %d: %+v", len(snap.Windows), snap.Windows)
	}
	if snap.Windows[0].ID != "five_hour" || *snap.Windows[0].UsedPercent != 42.5 || *snap.Windows[0].WindowMinutes != 300 {
		t.Fatalf("unexpected 5h window: %+v", snap.Windows[0])
	}
	if snap.Windows[1].ID != "seven_day" || *snap.Windows[1].UsedPercent != 81 || *snap.Windows[1].WindowMinutes != 10080 {
		t.Fatalf("unexpected 7d window: %+v", snap.Windows[1])
	}
	if len(snap.Groups) != 1 || snap.Groups[0].Name != "Sonnet" || scopedName != "Sonnet" {
		t.Fatalf("unexpected scoped groups: %+v, scopedName=%q", snap.Groups, scopedName)
	}
	if snap.SpendLimit == nil || snap.SpendLimit.RemainingPercent == nil || *snap.SpendLimit.RemainingPercent != 75 {
		t.Fatalf("unexpected spend limit: %+v", snap.SpendLimit)
	}
}

func TestConvertClaudeUsageResponseUnsupportedWhenUnavailable(t *testing.T) {
	raw := json.RawMessage(`{"rate_limits_available": false, "rate_limits": null}`)
	_, _, err := convertClaudeUsageResponse(domain.AgentClaude, raw, "", domain.QuotaSourcePoll, time.Now().UTC())
	var qe *harness.QuotaError
	if err == nil || !errorsAsQuota(err, &qe) || !qe.Unsupported {
		t.Fatalf("expected unsupported QuotaError, got %v", err)
	}
}

func TestApplyClaudeRateLimitStreamEventScalesZeroToOneAndDropsUnnamedOverage(t *testing.T) {
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	base := &domain.QuotaSnapshot{
		HarnessID: domain.AgentClaude,
		Kind:      domain.QuotaKindClaude,
		PlanType:  "Claude Pro",
	}

	// Unnamed seven_day_overage_included must be dropped before probe names it.
	if _, ok := applyClaudeRateLimitEvent(base, claudeRateLimitPayload{
		RateLimitType: "seven_day_overage_included",
		Utilization:   float64Ptr(0.6),
		ResetsAt:      now.Add(24 * time.Hour).Unix(),
	}, "", now); ok {
		t.Fatal("unnamed seven_day_overage_included should be dropped")
	}

	// five_hour stream utilization (0..1) scales to 0..100.
	updated, ok := applyClaudeRateLimitEvent(base, claudeRateLimitPayload{
		RateLimitType: "five_hour",
		Utilization:   float64Ptr(0.55),
		ResetsAt:      now.Add(2 * time.Hour).Unix(),
	}, "Sonnet", now)
	if !ok || len(updated.Windows) != 1 || *updated.Windows[0].UsedPercent != 55 {
		t.Fatalf("expected 55%% five_hour window, got ok=%v snap=%+v", ok, updated)
	}

	// Named seven_day_overage_included maps to scoped group "Sonnet".
	updated2, ok := applyClaudeRateLimitEvent(&updated, claudeRateLimitPayload{
		RateLimitType: "seven_day_overage_included",
		Utilization:   float64Ptr(0.4),
		ResetsAt:      now.Add(48 * time.Hour).Unix(),
	}, "Sonnet", now)
	if !ok || len(updated2.Groups) != 1 || updated2.Groups[0].Name != "Sonnet" || *updated2.Groups[0].Windows[0].UsedPercent != 40 {
		t.Fatalf("expected 40%% Sonnet group, got ok=%v snap=%+v", ok, updated2)
	}
}

func TestAdapterQuotaProviderPollsUsageOnlyAndRejectsUnauthenticated(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node.js required")
	}
	state := t.TempDir()
	stageManagedClaudeSDK(t, state, node, `
export function query() {
  return {
    async initializationResult() {
      return { account: { email: "q@example.com", subscriptionType: "pro", tokenSource: "oauth", apiProvider: "firstParty" } };
    },
    async usage_EXPERIMENTAL_MAY_CHANGE_DO_NOT_RELY_ON_THIS_API_YET(opts) {
      if (!opts || opts.skipBehaviors !== true) throw new Error("must skipBehaviors");
      return {
        rate_limits_available: true,
        rate_limits: { five_hour: { utilization: 18, resets_at: "2026-12-03T16:00:00Z" } },
      };
    },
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
  printf '{"loggedIn":true,"authMethod":"claude.ai","apiProvider":"firstParty","email":"q@example.com","subscriptionType":"pro"}\n'
  exit 0
fi
exit 1
`
	if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	adapter := NewAccountAdapter(state)
	adapter.Executable = bin
	qp, ok := any(adapter).(harness.QuotaProvider)
	if !ok {
		t.Fatal("claudecode.Adapter must implement harness.QuotaProvider")
	}
	snap, err := qp.Quota(context.Background(), nil)
	if err != nil {
		t.Fatalf("Quota: %v", err)
	}
	if snap.Kind != domain.QuotaKindClaude || len(snap.Windows) != 1 || *snap.Windows[0].UsedPercent != 18 {
		t.Fatalf("unexpected quota snapshot: %+v", snap)
	}
}

func TestActiveRuntimeReadQuotaReusesBridge(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node.js required")
	}
	state := t.TempDir()
	stageManagedClaudeSDK(t, state, node, `
export function query() {
  return {
    async initializationResult() {
      return { commands: [] };
    },
    async usage_EXPERIMENTAL_MAY_CHANGE_DO_NOT_RELY_ON_THIS_API_YET(opts) {
      if (!opts || opts.skipBehaviors !== true) throw new Error("must skipBehaviors");
      return {
        rate_limits_available: true,
        rate_limits: {
          five_hour: { utilization: 64, resets_at: "2026-12-03T18:00:00Z" },
          seven_day: { utilization: 22, resets_at: "2026-12-10T00:00:00Z" },
        },
      };
    },
    async *[Symbol.asyncIterator]() {
      await new Promise(() => {});
    },
    close() {},
  };
}
`)
	cwd := t.TempDir()
	r := &runtime{
		subscription: true,
		ready: domain.Readiness{
			HarnessID:   domain.AgentClaude,
			State:       domain.RuntimeReady,
			Account:     &domain.RuntimeAccount{Mode: "account", State: "authenticated", Subscription: "Claude Ultra"},
			Models:      []domain.Model{{ID: "claude-opus-4-6"}},
			Permissions: []string{permissionDefault},
		},
		binary:    "/usr/bin/true",
		node:      filepath.Join(state, "agent-runtimes", "claude-sdk-node", "22.23.5", "node-v22.23.5-darwin-arm64", "bin", "node"),
		sdk:       filepath.Join(state, "agent-runtimes", "claude-agent-sdk", "0.3.312", "package", "sdk.mjs"),
		env:       []string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME")},
		home:      filepath.Join(state, "claude-system"),
		done:      make(chan struct{}),
		approvals: map[string]approval{},
	}
	if err := os.MkdirAll(r.home, 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	sess := domain.Session{
		ID:      "sess-quota",
		Context: domain.LaunchContext{CWD: cwd},
		Config:  domain.RunConfig{Model: "claude-opus-4-6", Permission: permissionDefault},
	}
	if _, err := r.Create(ctx, sess); err != nil {
		t.Fatalf("Create: %v", err)
	}
	defer r.Close(context.Background())

	snap, err := r.ReadQuota(ctx)
	if err != nil {
		t.Fatalf("ReadQuota: %v", err)
	}
	if snap.Kind != domain.QuotaKindClaude || snap.PlanType != "Claude Ultra" || len(snap.Windows) != 2 || *snap.Windows[0].UsedPercent != 64 {
		t.Fatalf("unexpected active bridge quota: %+v", snap)
	}
}

func float64Ptr(v float64) *float64 { return &v }

func errorsAsQuota(err error, target **harness.QuotaError) bool {
	if qe, ok := err.(*harness.QuotaError); ok {
		*target = qe
		return true
	}
	return false
}
