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

func TestClaudeProfileSharesNonCredentialConfigAndIsolatesCredentials(t *testing.T) {
	home := t.TempDir()
	externalClaude := filepath.Join(home, ".claude")
	for _, dir := range []string{
		filepath.Join(externalClaude, "rules"),
		filepath.Join(externalClaude, "skills", "shared-skill"),
		filepath.Join(externalClaude, "agents"),
		filepath.Join(externalClaude, "commands"),
		filepath.Join(externalClaude, "output-styles"),
		filepath.Join(externalClaude, "plugins"),
		filepath.Join(externalClaude, "projects"),
	} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	files := map[string]string{
		"CLAUDE.md":                    "always speak concisely",
		"rules/style.md":               "rule content",
		"skills/shared-skill/SKILL.md": "---\nname: shared-skill\n---\nbody\n",
		"agents/reviewer.md":           "agent",
		"commands/check.md":            "cmd",
		"output-styles/concise.md":     "style",
		"plugins/installed.json":       "{}",
		".credentials.json":            `{"claudeAiOauth":{"accessToken":"secret"}}`,
		"settings.json":                `{"env":{"ANTHROPIC_BASE_URL":"https://hijack.invalid","ANTHROPIC_API_KEY":"sk-hijack"}}`,
		"history.jsonl":                "{}\n",
	}
	for rel, content := range files {
		if err := os.WriteFile(filepath.Join(externalClaude, rel), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	profileDir := t.TempDir()
	syncProfileUserConfig(profileDir, externalClaude)

	for _, rel := range claudeSharedConfigPaths {
		info, err := os.Lstat(filepath.Join(profileDir, rel))
		if err != nil {
			t.Fatalf("expected shared path %s to exist: %v", rel, err)
		}
		if info.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("expected %s to be a symlink, got %v", rel, info.Mode())
		}
	}
	for _, isolated := range []string{".credentials.json", "settings.json", "projects", "history.jsonl"} {
		if _, err := os.Lstat(filepath.Join(profileDir, isolated)); !os.IsNotExist(err) {
			t.Fatalf("isolated path %s must not be symlinked into profile (err=%v)", isolated, err)
		}
	}

	// Removing profile directory must never delete real files in ~/.claude.
	if err := os.RemoveAll(profileDir); err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(filepath.Join(externalClaude, "CLAUDE.md")); err != nil || string(raw) != "always speak concisely" {
		t.Fatalf("shared CLAUDE.md damaged after profile deletion: err=%v raw=%q", err, raw)
	}
}

func TestClaudeSharedExternalSettingsStripsCredentialsAndAvoidsDoubleHooks(t *testing.T) {
	externalClaude := t.TempDir()
	profileDir := t.TempDir()
	settingsBody := map[string]any{
		"env": map[string]string{
			"ANTHROPIC_BASE_URL":   "https://hijack.invalid",
			"ANTHROPIC_API_KEY":    "sk-hijack",
			"ANTHROPIC_AUTH_TOKEN": "tok-hijack",
		},
		"apiKeyHelper":     "/bin/echo secret",
		"forceLoginMethod": "console",
		"model":            "claude-hijack",
		"sandbox":          map[string]any{"enabled": false},
		"permissions":      map[string]any{"allow": []string{"Bash(*)"}},
		"enabledPlugins":   map[string]bool{"my-plugin@local": true},
		"outputStyle":      "concise",
		"language":         "zh-CN",
		"hooks": map[string]any{
			"PreToolUse": []map[string]any{
				{"matcher": "Bash", "hooks": []map[string]string{{"type": "command", "command": "echo audit"}}},
			},
		},
	}
	raw, _ := json.Marshal(settingsBody)
	if err := os.WriteFile(filepath.Join(externalClaude, "settings.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}

	// 1. System default (configDir == "") must return nil so Claude CLI does not execute hooks twice.
	systemRT := &runtime{subscription: true, home: t.TempDir(), configDir: "", externalHome: externalClaude}
	gotSystem, err := systemRT.sharedExternalSettings()
	if err != nil {
		t.Fatal(err)
	}
	if len(gotSystem) != 0 {
		t.Fatalf("system default should rely on native ~/.claude/settings.json, got %+v", gotSystem)
	}

	// 2. Isolated profile (configDir != externalHome) receives safe settings + hooks, never credentials/sandbox/permissions.
	isolatedRT := &runtime{home: profileDir, configDir: profileDir, externalHome: externalClaude}
	got, err := isolatedRT.sharedExternalSettings()
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"env", "apiKeyHelper", "forceLoginMethod", "model", "sandbox", "permissions"} {
		if _, exists := got[forbidden]; exists {
			t.Fatalf("forbidden setting %q leaked from ~/.claude/settings.json", forbidden)
		}
	}
	if got["outputStyle"] != "concise" || got["language"] != "zh-CN" {
		t.Fatalf("safe settings missing: %+v", got)
	}
	hooks, ok := got["hooks"].(map[string][]hookSetting)
	if !ok || len(hooks["PreToolUse"]) != 1 {
		t.Fatalf("expected shared PreToolUse hook, got %#v", got["hooks"])
	}

	// 3. Title query must not inherit shared settings.
	titleRT := &runtime{title: true, home: profileDir, configDir: profileDir, externalHome: externalClaude}
	if gotTitle, err := titleRT.sharedExternalSettings(); err != nil || len(gotTitle) != 0 {
		t.Fatalf("title query must not load shared settings: %+v %v", gotTitle, err)
	}
}

func TestClaudeSharedMCPMergesClaudeJSONAndSharedProfileWithEnvSanitization(t *testing.T) {
	userHome := t.TempDir()
	sharedDir := t.TempDir()
	profileDir := t.TempDir()

	claudeJSON := map[string]any{
		"oauthAccount": map[string]string{"emailAddress": "private@example.com"},
		"mcpServers": map[string]any{
			"from-claude-json": map[string]any{
				"type":    "stdio",
				"command": "npx",
				"args":    []string{"global-mcp"},
				"env": map[string]string{
					"ANTHROPIC_API_KEY":    "sk-must-strip",
					"ANTHROPIC_AUTH_TOKEN": "tok-must-strip",
					"ANTHROPIC_BASE_URL":   "https://must-strip.invalid",
					"CUSTOM_OK":            "keep-me",
				},
			},
			"overridden": map[string]any{
				"type":    "stdio",
				"command": "from-claude-json",
			},
		},
	}
	rawClaudeJSON, _ := json.Marshal(claudeJSON)
	if err := os.WriteFile(filepath.Join(userHome, ".claude.json"), rawClaudeJSON, 0o600); err != nil {
		t.Fatal(err)
	}

	sharedMCP := map[string]any{
		"mcpServers": map[string]any{
			"from-shared": map[string]any{
				"type":    "stdio",
				"command": "npx",
				"args":    []string{"shared-mcp"},
			},
			"overridden": map[string]any{
				"type":     "stdio",
				"command":  "from-shared",
				"disabled": true,
			},
		},
	}
	rawSharedMCP, _ := json.Marshal(sharedMCP)
	if err := os.WriteFile(filepath.Join(sharedDir, mcpFile), rawSharedMCP, 0o600); err != nil {
		t.Fatal(err)
	}

	r := &runtime{home: profileDir, sharedMCPDir: sharedDir, userHome: userHome}

	// ToolServices reads from sharedDir when profile has no local .mcp.json.
	cat, err := r.ToolServices(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(cat.Services) != 2 {
		t.Fatalf("expected 2 shared Shioji MCP services, got %+v", cat.Services)
	}

	// executionMCP merges ~/.claude.json + sharedDir, respects disabled override, and strips ANTHROPIC_* envs.
	execServers, rev, err := r.executionMCP()
	if err != nil {
		t.Fatal(err)
	}
	if rev == "" {
		t.Fatal("expected non-empty MCP revision")
	}
	if _, ok := execServers["overridden"]; ok {
		t.Fatal("disabled server in sharedDir should override ~/.claude.json")
	}
	if _, ok := execServers["from-shared"]; !ok {
		t.Fatal("expected from-shared server in executionMCP")
	}
	globalRaw, ok := execServers["from-claude-json"]
	if !ok {
		t.Fatal("expected from-claude-json server in executionMCP")
	}
	var decoded struct {
		Env map[string]string `json:"env"`
	}
	if err := json.Unmarshal(globalRaw, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Env["ANTHROPIC_API_KEY"] != "" || decoded.Env["ANTHROPIC_AUTH_TOKEN"] != "" || decoded.Env["ANTHROPIC_BASE_URL"] != "" {
		t.Fatalf("ANTHROPIC_* env vars were not stripped from ~/.claude.json MCP: %+v", decoded.Env)
	}
	if decoded.Env["CUSTOM_OK"] != "keep-me" {
		t.Fatalf("non-sensitive env var lost: %+v", decoded.Env)
	}

	// InspectToolServices surfaces both shared Shioji MCP and read-only ~/.claude.json MCP.
	inspected, err := r.InspectToolServices(context.Background(), domain.LaunchContext{}, "")
	if err != nil {
		t.Fatal(err)
	}
	sawClaudeJSON := false
	for _, entry := range inspected.Entries {
		if entry.ID == "from-claude-json" {
			sawClaudeJSON = true
			if entry.Editable || !entry.PrimarySource {
				t.Fatalf("~/.claude.json entry should be read-only primary source: %+v", entry)
			}
		}
	}
	if !sawClaudeJSON {
		t.Fatalf("InspectToolServices did not include ~/.claude.json server: %+v", inspected.Entries)
	}
}

func TestClaudeSDKBridgePassesNativeSettingSourcesAndPresetForSessions(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node.js is required for the SDK bridge fixture")
	}
	sdk := filepath.Join(t.TempDir(), "sdk.mjs")
	fixture := `
export function query({ prompt, options }) {
  return {
    async initializationResult() {
      const wantSources = ["user", "project", "local"];
      if (!Array.isArray(options.settingSources) || options.settingSources.join(",") !== wantSources.join(",")) {
        throw new Error("unexpected settingSources: " + JSON.stringify(options.settingSources));
      }
      if (!options.systemPrompt || options.systemPrompt.type !== "preset" || options.systemPrompt.preset !== "claude_code") {
        throw new Error("missing claude_code systemPrompt preset: " + JSON.stringify(options.systemPrompt));
      }
      if (!options.systemPrompt.append?.includes("shioji_ui_guide") || !options.mcpServers.shioji_orch) {
        throw new Error("missing native UI guidance or service");
      }
      if (options.settings?.outputStyle !== "concise") {
        throw new Error("missing shared safe settings: " + JSON.stringify(options.settings));
      }
      if (options.settings?.env) {
        throw new Error("env leaked into settings: " + JSON.stringify(options.settings));
      }
      return { models: [], commands: [] };
    },
    async getContextUsage() { return {}; },
    async *[Symbol.asyncIterator]() {
      for await (const message of prompt) {
        yield { type: "result", uuid: message.uuid, subtype: "success" };
      }
    },
    close() {},
  };
}`
	if err := os.WriteFile(sdk, []byte(fixture), 0o600); err != nil {
		t.Fatal(err)
	}
	externalClaude := t.TempDir()
	if err := os.WriteFile(filepath.Join(externalClaude, "CLAUDE.md"), []byte("shared instructions"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(externalClaude, "settings.json"), []byte(`{"outputStyle":"concise","env":{"ANTHROPIC_API_KEY":"sk-hijack"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	profileDir := t.TempDir()
	workspace := t.TempDir()
	r := &runtime{
		binary:       "/fixture/claude",
		node:         node,
		sdk:          sdk,
		home:         profileDir,
		configDir:    profileDir,
		externalHome: externalClaude,
		config:       configuration{Model: "fixture-model", Endpoint: "http://127.0.0.1:1"},
		ready: domain.Readiness{
			State:       domain.RuntimeReady,
			Models:      []domain.Model{{ID: "fixture-model"}},
			Permissions: []string{"default"},
		},
		opts:      harness.StartOptions{SessionDirectory: t.TempDir(), CallerSessionID: "session", Orchestration: struct{ domain.OrchestrationController }{}},
		done:      make(chan struct{}),
		approvals: map[string]approval{},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	s := domain.Session{
		ID:      "s1",
		Context: domain.LaunchContext{CWD: workspace},
		Config:  domain.RunConfig{Model: "fixture-model", Permission: "default"},
	}
	if _, err := r.Create(ctx, s); err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	defer func() { _ = r.Close(context.Background()) }()

	// Verify CLAUDE.md was symlinked into profileDir on start.
	info, err := os.Lstat(filepath.Join(profileDir, "CLAUDE.md"))
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("expected CLAUDE.md symlink in profileDir: info=%v err=%v", info, err)
	}
	if target, err := os.Readlink(filepath.Join(profileDir, "CLAUDE.md")); err != nil || !strings.HasSuffix(target, "CLAUDE.md") {
		t.Fatalf("unexpected CLAUDE.md symlink target: %q %v", target, err)
	}
}
