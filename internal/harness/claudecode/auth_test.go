package claudecode

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"shioji/internal/domain"
	"shioji/internal/harness"
	"shioji/internal/harness/managedagent"
)

func TestClaudeDualRoleDescriptorsAndProfiles(t *testing.T) {
	state := t.TempDir()
	sub := NewAccountAdapter(state)
	desc := sub.Descriptor()
	if desc.ID != domain.AgentClaude || desc.Name != "Claude Code" || desc.Icon != "claude" || desc.ProfileOnly {
		t.Fatalf("unexpected account descriptor: %+v", desc)
	}
	if !slices.Equal(sub.ProfileModes(), []domain.AgentProfileMode{domain.AgentProfileAccount}) {
		t.Fatalf("unexpected account profile modes: %v", sub.ProfileModes())
	}
	if _, err := sub.WithAgentProfile("p1", "Work", filepath.Join(state, "p1"), domain.AgentProfileAPI); err == nil {
		t.Fatal("account adapter must reject API profile mode")
	}
	profile, err := sub.WithAgentProfile("p1", "Work", filepath.Join(state, "p1"), domain.AgentProfileAccount)
	if err != nil {
		t.Fatalf("WithAgentProfile(account): %v", err)
	}
	if got := profile.Descriptor(); got.ID != "p1" || got.Name != "Work" || got.Icon != "claude" {
		t.Fatalf("unexpected profile descriptor: %+v", got)
	}

	api := NewAPIAdapter(state)
	apiDesc := api.Descriptor()
	if apiDesc.ID != domain.AgentAnthropic || !apiDesc.ProfileOnly {
		t.Fatalf("unexpected API descriptor: %+v", apiDesc)
	}
	if !slices.Equal(api.ProfileModes(), []domain.AgentProfileMode{domain.AgentProfileAPI}) {
		t.Fatalf("unexpected API profile modes: %v", api.ProfileModes())
	}
	apiProfile, err := api.WithAgentProfile("p2", "API", filepath.Join(state, "p2"), domain.AgentProfileAPI)
	if err != nil {
		t.Fatal(err)
	}
	for _, adapter := range []harness.Adapter{sub, profile, apiProfile} {
		if catalog, ok := adapter.(harness.InProcessCatalog); !ok || !catalog.CatalogInProcess() {
			t.Errorf("%s should use an in-process catalog", adapter.Descriptor().ID)
		}
	}
}

func TestScrubSubscriptionEnvIsolatesConflictsAndPreservesHome(t *testing.T) {
	base := []string{
		"HOME=/Users/tester",
		"PATH=/usr/bin:/bin",
		"LANG=en_US.UTF-8",
		"GOPROXY=https://proxy.golang.org",
		"ANTHROPIC_API_KEY=sk-ant-leaked",
		"ANTHROPIC_AUTH_TOKEN=tok-leaked",
		"ANTHROPIC_BASE_URL=https://gateway.example",
		"ANTHROPIC_MODEL=custom-model",
		"CLAUDE_CODE_USE_BEDROCK=1",
		"CLAUDE_CODE_USE_VERTEX=1",
		"CLAUDE_CODE_OAUTH_TOKEN=oauth-leaked",
		"CLAUDECODE=1",
		"CLAUDE_CODE_SESSION_ID=host-sess",
		"CLAUDE_CODE_MESSAGING_SOCKET=/tmp/sock",
		"CLAUDE_EFFORT=high",
		"CLAUDE_PID=12345",
		"CLAUDE_CONFIG_DIR=/tmp/inherited-dir",
		"ELECTRON_RUN_AS_NODE=1",
		"FORCE_COLOR=1",
		"NODE_OPTIONS=--inspect",
	}

	sysEnv := buildSubscriptionEnv(base, "", true)
	sysMap := envSliceToMap(sysEnv)
	if sysMap["HOME"] != "/Users/tester" {
		t.Fatalf("HOME was mutated: %q", sysMap["HOME"])
	}
	if sysMap["GOPROXY"] != "https://proxy.golang.org" || sysMap["LANG"] != "en_US.UTF-8" {
		t.Fatalf("ordinary env vars dropped: %+v", sysMap)
	}
	for _, forbidden := range []string{
		"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_BASE_URL", "ANTHROPIC_MODEL",
		"CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX", "CLAUDE_CODE_OAUTH_TOKEN",
		"CLAUDECODE", "CLAUDE_CODE_SESSION_ID", "CLAUDE_CODE_MESSAGING_SOCKET",
		"CLAUDE_EFFORT", "CLAUDE_PID", "CLAUDE_CONFIG_DIR", "ELECTRON_RUN_AS_NODE",
		"FORCE_COLOR", "NODE_OPTIONS", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC",
	} {
		if _, exists := sysMap[forbidden]; exists {
			t.Fatalf("forbidden env %s leaked into system subscription env", forbidden)
		}
	}
	if sysMap["DISABLE_AUTOUPDATER"] != "1" {
		t.Fatalf("expected DISABLE_AUTOUPDATER=1, got %q", sysMap["DISABLE_AUTOUPDATER"])
	}

	profileDir := "/Users/tester/Library/Application Support/Shioji/worker/agent-profiles/abc"
	profEnv := buildSubscriptionEnv(base, profileDir, false)
	profMap := envSliceToMap(profEnv)
	if profMap["HOME"] != "/Users/tester" {
		t.Fatalf("HOME must stay intact for Keychain access, got %q", profMap["HOME"])
	}
	if profMap["CLAUDE_CONFIG_DIR"] != profileDir {
		t.Fatalf("CLAUDE_CONFIG_DIR = %q, want literal %q", profMap["CLAUDE_CONFIG_DIR"], profileDir)
	}
}

func TestParseAndClassifyCLIAuthStatus(t *testing.T) {
	cases := []struct {
		name             string
		raw              string
		sdkAccount       *sdkAccountInfo
		wantAuth         bool
		wantMode         string
		wantSubscription string
		wantIdentity     string
	}{
		{
			name:             "max 20x maps to Claude Ultra and survives SDK merge",
			raw:              `{"loggedIn":true,"authMethod":"claude.ai","apiProvider":"firstParty","email":"alice@example.com","subscriptionType":"max","planTier":"max_20x"}`,
			sdkAccount:       &sdkAccountInfo{Email: "alice@example.com", SubscriptionType: "max", TokenSource: "oauth", APIProvider: "firstParty"},
			wantAuth:         true,
			wantMode:         "account",
			wantSubscription: "Claude Ultra",
			wantIdentity:     "alice@example.com",
		},
		{
			name:             "max 5x maps to Claude Max",
			raw:              `{"loggedIn":true,"authMethod":"claude.ai","apiProvider":"firstParty","email":"bob@example.com","subscriptionType":"max","planTier":"max_5x"}`,
			wantAuth:         true,
			wantMode:         "account",
			wantSubscription: "Claude Max",
			wantIdentity:     "bob@example.com",
		},
		{
			name:             "sdk claude_pro_subscription normalizes cleanly",
			raw:              `{"loggedIn":true,"authMethod":"claude.ai","apiProvider":"firstParty","email":"pro@example.com","subscriptionType":"claude_pro_subscription"}`,
			wantAuth:         true,
			wantMode:         "account",
			wantSubscription: "Claude Pro",
			wantIdentity:     "pro@example.com",
		},
		{
			name:     "logged out json",
			raw:      `{"loggedIn":false,"authMethod":"none","apiProvider":"firstParty"}`,
			wantAuth: false,
		},
		{
			name:     "apiKeyHelper outranks subscription and disables subscription mode",
			raw:      `{"loggedIn":true,"authMethod":"claude.ai","apiProvider":"firstParty","apiKeySource":"apiKeyHelper","subscriptionType":"max"}`,
			wantAuth: true,
			wantMode: "api",
		},
		{
			name:     "third party bedrock backend is not subscription mode",
			raw:      `{"loggedIn":false,"authMethod":"none","apiProvider":"bedrock"}`,
			wantAuth: true,
			wantMode: "api",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cliStatus, ok := parseCLIAuthStatus([]byte(tc.raw))
			if !ok {
				t.Fatalf("parseCLIAuthStatus failed for %s", tc.raw)
			}
			account, authenticated := resolveSubscriptionAccount(&cliStatus, tc.sdkAccount)
			if authenticated != tc.wantAuth {
				t.Fatalf("authenticated = %v, want %v (account=%+v)", authenticated, tc.wantAuth, account)
			}
			if !tc.wantAuth {
				return
			}
			if account.Mode != tc.wantMode {
				t.Fatalf("account.Mode = %q, want %q", account.Mode, tc.wantMode)
			}
			if tc.wantSubscription != "" && account.Subscription != tc.wantSubscription {
				t.Fatalf("account.Subscription = %q, want %q", account.Subscription, tc.wantSubscription)
			}
			if tc.wantIdentity != "" && account.Identity != tc.wantIdentity {
				t.Fatalf("account.Identity = %q, want %q", account.Identity, tc.wantIdentity)
			}
		})
	}
}

func TestProbeCLIAuthStatusParsesExitOneLoggedOutJSON(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "claude")
	script := `#!/bin/sh
if [ "$1" = "auth" ] && [ "$2" = "status" ]; then
  printf '{"loggedIn":false,"authMethod":"none","apiProvider":"firstParty"}\n'
  exit 1
fi
exit 2
`
	if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	status, known, err := probeCLIAuthStatus(context.Background(), bin, buildSubscriptionEnv(os.Environ(), "", false))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !known {
		t.Fatal("expected logged-out exit-1 JSON to be recognized as known")
	}
	if status.LoggedIn {
		t.Fatalf("expected LoggedIn=false, got %+v", status)
	}
}

func TestSubscriptionAdapterProbeAndMultiModelCatalog(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node.js is required for SDK probe fixture")
	}
	state := t.TempDir()
	binDir := t.TempDir()
	bin := filepath.Join(binDir, "claude")
	cliScript := `#!/bin/sh
if [ "$1" = "--help" ]; then
  printf '%s\n' '--restricted --permission-prompts --replay-user-messages'
  exit 0
fi
if [ "$1" = "auth" ] && [ "$2" = "status" ]; then
  printf '{"loggedIn":true,"authMethod":"claude.ai","apiProvider":"firstParty","email":"dev@example.com","subscriptionType":"max","planTier":"max_20x"}\n'
  exit 0
fi
exit 1
`
	if err := os.WriteFile(bin, []byte(cliScript), 0700); err != nil {
		t.Fatal(err)
	}

	sdkBody := `
export function query({ options }) {
  if (process.env.ANTHROPIC_API_KEY || process.env.ANTHROPIC_BASE_URL) {
    throw new Error("leaked api env");
  }
  if (!options.settings || options.settings.disableAllHooks !== true) {
    throw new Error("probe must disable hooks");
  }
  return {
    async initializationResult() {
      return {
        account: {
          email: "dev@example.com",
          subscriptionType: "max",
          tokenSource: "oauth",
          apiProvider: "firstParty",
        },
        models: [
          { value: "claude-opus-4-6", displayName: "Claude Opus 4.6", supportsEffort: true, supportedEffortLevels: ["low", "medium", "high", "max"], supportsFastMode: true },
          { value: "claude-sonnet-4-6", displayName: "Claude Sonnet 4.6", supportsEffort: true, supportedEffortLevels: ["low", "medium", "high"], supportsFastMode: false },
        ],
      };
    },
    async supportedModels() {
      return [
        { value: "claude-opus-4-6", displayName: "Claude Opus 4.6", supportsEffort: true, supportedEffortLevels: ["low", "medium", "high", "max"], supportsFastMode: true },
        { value: "claude-sonnet-4-6", displayName: "Claude Sonnet 4.6", supportsEffort: true, supportedEffortLevels: ["low", "medium", "high"], supportsFastMode: false },
      ];
    },
    async setPermissionMode() {},
    async usage_EXPERIMENTAL_MAY_CHANGE_DO_NOT_RELY_ON_THIS_API_YET() {
      return {
        rate_limits_available: true,
        rate_limits: { five_hour: { utilization: 25, resets_at: "2026-12-03T15:00:00Z" } },
      };
    },
    close() {},
  };
}
`
	stageManagedClaudeSDK(t, state, node, sdkBody)

	adapter := NewAccountAdapter(state)
	adapter.Executable = bin
	inst := adapter.Installation()
	if !inst.AutoInstall || !inst.NoReSignIn || !slices.Contains(inst.SignInMethods, domain.SignInBrowser) {
		t.Fatalf("unexpected installation flags: %+v", inst)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	rt, err := adapter.Start(ctx, harness.StartOptions{CatalogOnly: true, RefreshCatalog: true})
	if err != nil {
		t.Fatalf("Start(CatalogOnly): %v", err)
	}
	defer rt.Close(context.Background())

	ready := rt.Readiness()
	if ready.HarnessID != domain.AgentClaude || ready.State != domain.RuntimeReady {
		t.Fatalf("unexpected readiness: %+v", ready)
	}
	if ready.Account == nil || ready.Account.Mode != "account" || ready.Account.Identity != "dev@example.com" || ready.Account.Subscription != "Claude Ultra" {
		t.Fatalf("unexpected account: %+v", ready.Account)
	}
	if len(ready.Models) != 2 || ready.Models[0].ID != "claude-opus-4-6" || !ready.Models[0].Fast {
		t.Fatalf("unexpected model catalog: %+v", ready.Models)
	}
	if !ready.Capabilities.ConversationImport {
		t.Fatal("expected ConversationImport=true")
	}
}

func TestSubscriptionInstallationMarksCanRepairWhenLoggedInWithoutSDK(t *testing.T) {
	state := t.TempDir()
	bin := filepath.Join(t.TempDir(), "claude")
	script := `#!/bin/sh
if [ "$1" = "--help" ]; then
  printf '%s\n' '--restricted --permission-prompts --replay-user-messages'
  exit 0
fi
if [ "$1" = "auth" ] && [ "$2" = "status" ]; then
  printf '{"loggedIn":true,"authMethod":"claude.ai","apiProvider":"firstParty","email":"dev@example.com","subscriptionType":"pro"}\n'
  exit 0
fi
exit 1
`
	if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	adapter := NewAccountAdapter(state)
	adapter.Executable = bin
	inst := adapter.Installation()
	if inst.Issue != domain.RuntimeMissing || !inst.CanRepair || !inst.AutoInstall {
		t.Fatalf("expected RuntimeMissing + CanRepair + AutoInstall when CLI logged in without SDK, got %+v", inst)
	}

	_, err := adapter.Start(context.Background(), harness.StartOptions{CatalogOnly: true})
	var setup *harness.SetupError
	if err == nil || !errorsAsSetup(err, &setup) {
		t.Fatalf("expected SetupError, got %v", err)
	}
	if setup.Issue != domain.RuntimeMissing || setup.Account == nil || setup.Account.Identity != "dev@example.com" {
		t.Fatalf("expected SetupError preserving authenticated account + RuntimeMissing, got %+v", setup)
	}
}

func TestLocalRealClaudeAuthStatusCharacterization(t *testing.T) {
	bin, err := exec.LookPath("claude")
	if err != nil {
		t.Skip("real claude CLI not installed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	status, known, err := probeCLIAuthStatus(ctx, bin, buildSubscriptionEnv(os.Environ(), "", false))
	if err != nil {
		t.Fatalf("real claude auth status --json error: %v", err)
	}
	if !known {
		t.Fatal("expected real claude auth status --json to return parseable JSON")
	}
	raw, _ := json.Marshal(status)
	if !strings.Contains(string(raw), "loggedIn") {
		t.Fatalf("unexpected marshaled status: %s", raw)
	}
}

func stageManagedClaudeSDK(t *testing.T, state, node, sdkBody string) {
	t.Helper()
	nodeDir := filepath.Join(state, "agent-runtimes", "claude-sdk-node", "22.23.5")
	nodeTarget := filepath.Join(nodeDir, "node-v22.23.5-darwin-arm64", "bin", "node")
	if err := os.MkdirAll(filepath.Dir(nodeTarget), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(nodeTarget, []byte("#!/bin/sh\nexec \""+node+"\" \"$@\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nodeDir, ".verified"), []byte("e7131995759b61a0170b646010d2ad35a5d37b4cb0d471f3e8317eac6f742f3d"), 0600); err != nil {
		t.Fatal(err)
	}
	sdkDir := filepath.Join(state, "agent-runtimes", "claude-agent-sdk", "0.3.321")
	sdkTarget := filepath.Join(sdkDir, "package", "sdk.mjs")
	if err := os.MkdirAll(filepath.Dir(sdkTarget), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sdkTarget, []byte(sdkBody), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sdkDir, ".verified"), []byte("c8685dc9fbe245f90189e14acd5a3b74773e2027bdaff95b95b729fbb53ef6f5"), 0600); err != nil {
		t.Fatal(err)
	}
	if managedagent.ClaudeNode.Find(state) == "" || managedagent.ClaudeSDK.Find(state) == "" {
		t.Fatal("failed to stage managed node/sdk fixture")
	}
}

func envSliceToMap(env []string) map[string]string {
	out := make(map[string]string, len(env))
	for _, entry := range env {
		if k, v, ok := strings.Cut(entry, "="); ok {
			out[k] = v
		}
	}
	return out
}

func errorsAsSetup(err error, target **harness.SetupError) bool {
	if se, ok := err.(*harness.SetupError); ok {
		*target = se
		return true
	}
	return false
}
