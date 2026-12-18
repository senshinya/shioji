package antigravity

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"shioji/internal/domain"
	"shioji/internal/harness"
	"shioji/internal/systemexec"
)

func TestAntigravityProfileUsesTheSameFileAuthScopeForACPAndSignIn(t *testing.T) {
	t.Setenv("AGY_CLI_FORCE_FILE_TOKEN_STORAGE", "0")
	t.Setenv("AGY_CLI_DISABLE_AUTO_UPDATE", "false")
	t.Setenv("GEMINI_API_KEY", "synthetic-other-account")
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", "/another-account")
	provider, ok := any(Adapter{}).(harness.AgentProfileProvider)
	if !ok {
		t.Fatal("Antigravity does not support isolated profiles")
	}
	dir := t.TempDir()
	instance, err := provider.WithAgentProfile("example", "Test", dir, domain.AgentProfileAccount)
	if err != nil {
		t.Fatal(err)
	}
	a := instance.(Adapter)
	env, err := a.environment(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{
		"AGY_CLI_FORCE_FILE_TOKEN_STORAGE": "1", "AGY_CLI_DISABLE_AUTO_UPDATE": "true",
		"GEMINI_HOME": dir, "AGY_ACP_FORCE_FILE_STORAGE": "1", "SSH_CONNECTION": "127.0.0.1 0 127.0.0.1 0",
		"GEMINI_API_KEY": "", "GOOGLE_APPLICATION_CREDENTIALS": "",
	} {
		if got := systemexec.EnvironmentValue(env, key); got != want {
			t.Errorf("%s got %q, want %q", key, got, want)
		}
	}
	other := Adapter{profileID: "other", profileDirectory: t.TempDir()}
	if err := os.MkdirAll(filepath.Dir(a.profileTokenPath()), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(a.profileTokenPath(), []byte("isolated"), 0600); err != nil {
		t.Fatal(err)
	}
	if !a.profileAuthReady() || other.profileAuthReady() || other.accountAlreadyBound() {
		t.Fatal("profile credentials crossed accounts")
	}
	for _, profile := range []Adapter{other, a, {}} {
		env, err := profile.environment(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if profile.profileID == "" {
			if systemexec.EnvironmentValue(env, "AGY_CLI_FORCE_FILE_TOKEN_STORAGE") != "0" {
				t.Fatal("terminal storage changed")
			}
		} else if systemexec.EnvironmentValue(env, "GEMINI_HOME") != profile.profileDirectory || systemexec.EnvironmentValue(env, "AGY_CLI_FORCE_FILE_TOKEN_STORAGE") != "1" {
			t.Fatal("profile environment leaked")
		}
	}
	if a.Descriptor().ID != "example" {
		t.Fatal("managed profile lost its routing ID")
	}
}

func TestAntigravityProfileSharesUserConfigWhileIsolatingCredentials(t *testing.T) {
	home := t.TempDir()
	sharedGemini := filepath.Join(home, ".gemini")
	if err := os.MkdirAll(filepath.Join(sharedGemini, "config", "skills", "shared-skill"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(sharedGemini, "antigravity-cli"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sharedGemini, "AGENTS.md"), []byte("shared agents"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sharedGemini, "GEMINI.md"), []byte("shared gemini"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sharedGemini, "config", "mcp_config.json"), []byte(`{"mcpServers":{"docs":{"command":"npx","args":["docs-mcp"]}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sharedGemini, "config", "hooks.json"), []byte(`{"audit":{"PreToolUse":[{"command":"echo hi"}]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sharedGemini, "config", "skills", "shared-skill", "SKILL.md"), []byte("---\nname: shared-skill\ndescription: Shared skill\n---\nbody\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Shared account token must NEVER be linked into isolated profile.
	if err := os.WriteFile(filepath.Join(sharedGemini, "antigravity-cli", "acp_token.json"), []byte(`{"token":"shared-secret"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	profile := t.TempDir()
	// Simulate CLI-created empty placeholders inside the isolated profile.
	if err := os.MkdirAll(filepath.Join(profile, "config", "skills"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(profile, "config", "mcp_config.json"), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	syncProfileUserConfig(profile, home)

	for _, rel := range []string{
		"AGENTS.md",
		"GEMINI.md",
		filepath.Join("config", "mcp_config.json"),
		filepath.Join("config", "hooks.json"),
		filepath.Join("config", "skills"),
	} {
		dst := filepath.Join(profile, rel)
		info, err := os.Lstat(dst)
		if err != nil {
			t.Fatalf("%s missing: %v", rel, err)
		}
		if info.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("%s expected symlink, got %v", rel, info.Mode())
		}
	}
	// Token file must remain unlinked (isolated).
	if _, err := os.Lstat(filepath.Join(profile, "antigravity-cli", "acp_token.json")); !os.IsNotExist(err) {
		t.Fatalf("acp_token.json should not be linked into isolated profile, got err=%v", err)
	}

	// Runtime inspection & writes via O_NOFOLLOW must operate cleanly against userConfigDir (~/.gemini).
	r := &runtime{
		skillProfile:  profile,
		userConfigDir: userGeminiDirectory(home),
		skillHome:     home,
	}
	mcpCat, err := r.ToolServices(context.Background())
	if err != nil {
		t.Fatalf("ToolServices: %v", err)
	}
	if len(mcpCat.Services) != 1 || mcpCat.Services[0].ID != "docs" {
		t.Fatalf("unexpected MCP services: %+v", mcpCat.Services)
	}
	// Editing MCP should update ~/.gemini/config/mcp_config.json without breaking the profile symlink.
	if _, err := r.ChangeToolService(context.Background(), domain.ToolServiceChange{
		Action:    "setEnabled",
		ServiceID: "docs",
		Enabled:   false,
		Revision:  mcpCat.Revision,
	}); err != nil {
		t.Fatalf("ChangeToolService: %v", err)
	}
	if info, err := os.Lstat(filepath.Join(profile, "config", "mcp_config.json")); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("profile mcp_config.json symlink broken after edit: %v", err)
	}

	hookCat, err := r.Hooks(context.Background(), domain.LaunchContext{}, "")
	if err != nil {
		t.Fatalf("Hooks: %v", err)
	}
	if len(hookCat.Entries) != 1 || hookCat.Entries[0].Name != "audit" {
		t.Fatalf("unexpected hooks: %+v", hookCat.Entries)
	}
	if _, err := r.ChangeHook(context.Background(), domain.LaunchContext{}, domain.HookChange{
		Action:             domain.HookSetEnabled,
		ID:                 hookCat.Entries[0].ID,
		DefinitionRevision: hookCat.Entries[0].DefinitionRevision,
		Revision:           hookCat.Revision,
		Enabled:            false,
	}); err != nil {
		t.Fatalf("ChangeHook: %v", err)
	}

	skills, err := r.SkillInventory(context.Background(), domain.LaunchContext{})
	if err != nil {
		t.Fatalf("SkillInventory: %v", err)
	}
	if len(skills.Entries) != 1 || skills.Entries[0].Name != "shared-skill" {
		t.Fatalf("unexpected skills: %+v", skills.Entries)
	}

	// Removing profile directory must never delete real user files in ~/.gemini.
	if err := os.RemoveAll(profile); err != nil {
		t.Fatalf("RemoveAll profile: %v", err)
	}
	if raw, err := os.ReadFile(filepath.Join(sharedGemini, "AGENTS.md")); err != nil || string(raw) != "shared agents" {
		t.Fatalf("shared AGENTS.md damaged after profile removal: err=%v raw=%q", err, raw)
	}
}
