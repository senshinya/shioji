package codex

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"shioji/internal/domain"
)

func TestCodexAccountProfileShadowLinksSharedConfigAndIsolatesPrivateEntries(t *testing.T) {
	home := t.TempDir()
	sharedCodex := filepath.Join(home, ".codex")
	for _, dir := range []string{
		filepath.Join(sharedCodex, "skills", "shared-skill"),
		filepath.Join(sharedCodex, "plugins"),
		filepath.Join(sharedCodex, "rules"),
		filepath.Join(sharedCodex, "sessions"),
		filepath.Join(sharedCodex, "log"),
		filepath.Join(sharedCodex, "memories"),
	} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	files := map[string]string{
		"AGENTS.md":                    "global instructions",
		"AGENTS.override.md":           "override instructions",
		"hooks.json":                   `{"hooks":[]}`,
		"config.toml":                  "model = \"gpt-5\"\n[mcp_servers.docs]\ncommand = \"npx\"\n",
		"skills/shared-skill/SKILL.md": "---\nname: shared-skill\n---\n",
		"auth.json":                    `{"token":"primary-secret"}`,
		"auth.lock":                    "lock",
		"models_cache.json":            `{}`,
		"models_cache.extra.json":      `{}`,
		"history.jsonl":                "{}\n",
		"state_5.sqlite":               "db",
		"state_5.sqlite-wal":           "wal",
		"effort-overrides.json":        "{}",
		"shioji-meta.json":             "{}",
	}
	for rel, content := range files {
		if err := os.WriteFile(filepath.Join(sharedCodex, rel), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	profileDir := t.TempDir()
	adapter := Adapter{
		Home:        profileDir,
		profileID:   "acct-2",
		profileMode: domain.AgentProfileAccount,
	}
	adapter.syncProfileSharedConfig([]string{"HOME=" + home})

	for _, sharedName := range []string{"AGENTS.md", "AGENTS.override.md", "hooks.json", "config.toml", "skills", "plugins", "rules"} {
		info, err := os.Lstat(filepath.Join(profileDir, sharedName))
		if err != nil {
			t.Fatalf("expected shared entry %s to exist: %v", sharedName, err)
		}
		if info.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("expected %s to be a symlink, got %v", sharedName, info.Mode())
		}
	}
	for _, privateName := range []string{
		"auth.json", "auth.lock", "models_cache.json", "models_cache.extra.json",
		"sessions", "log", "memories", "history.jsonl",
		"state_5.sqlite", "state_5.sqlite-wal", "effort-overrides.json", "shioji-meta.json",
	} {
		if _, err := os.Lstat(filepath.Join(profileDir, privateName)); !os.IsNotExist(err) {
			t.Fatalf("private entry %s must not be linked into account profile (err=%v)", privateName, err)
		}
	}

	// Deleting the profile must never delete real user files in ~/.codex.
	if err := os.RemoveAll(profileDir); err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(filepath.Join(sharedCodex, "AGENTS.md")); err != nil || string(raw) != "global instructions" {
		t.Fatalf("shared AGENTS.md damaged after profile removal: err=%v raw=%q", err, raw)
	}
}

func TestDeepSeekProfileSyncKeepsSQLiteStatePrivate(t *testing.T) {
	home := t.TempDir()
	shared := filepath.Join(home, ".codex")
	if err := os.Mkdir(shared, 0o700); err != nil {
		t.Fatal(err)
	}
	profile := t.TempDir()
	database := filepath.Join(profile, "goals_1.sqlite")
	if err := os.WriteFile(database, []byte("profile database"), 0o600); err != nil {
		t.Fatal(err)
	}
	staleLinks := []string{"goals_1.sqlite-wal", "goals_1.sqlite-shm"}
	sharedFiles := append([]string{"logs_2.sqlite", "queue_1.sqlite-journal"}, staleLinks...)
	for _, name := range sharedFiles {
		if err := os.WriteFile(filepath.Join(shared, name), []byte("user state"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range staleLinks {
		if err := os.Symlink(filepath.Join(shared, name), filepath.Join(profile, name)); err != nil {
			t.Fatal(err)
		}
	}
	adapter, err := NewDeepSeekAdapter("").WithAgentProfile("api-1", "deepseek", profile, domain.AgentProfileAPI)
	if err != nil {
		t.Fatal(err)
	}
	adapter.(Adapter).syncProfileSharedConfig([]string{"HOME=" + home})

	for _, name := range sharedFiles {
		if _, err := os.Lstat(filepath.Join(profile, name)); !os.IsNotExist(err) {
			t.Errorf("%s must not be shared with the profile: %v", name, err)
		}
		if raw, err := os.ReadFile(filepath.Join(shared, name)); err != nil || string(raw) != "user state" {
			t.Errorf("sync changed the default Codex home file %s: %v", name, err)
		}
	}
	if raw, err := os.ReadFile(database); err != nil || string(raw) != "profile database" {
		t.Fatalf("sync changed the profile database: %v", err)
	}
}

func TestSharedMCPResyncPreservesTablesInsertedByCodex(t *testing.T) {
	profile, source := t.TempDir(), t.TempDir()
	path := filepath.Join(profile, "config.toml")
	// config/batchWrite appends the provider before the trailing END comment.
	const root = `model_provider = "shioji-responses"
model = "test-model"
`
	const private = `[model_providers.shioji-responses]
name = "Custom API"
experimental_bearer_token = "profile-only"

[model_providers.shioji-responses.http_headers]
Example = "private"
`
	const initial = root + sharedMCPBlockStart + `
[mcp_servers.example]
command = "old"

` + private + `
[mcp_servers.example.env]
EXAMPLE = "old"
` + sharedMCPBlockEnd + "\n"
	if err := os.WriteFile(path, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, shared := range []string{"[mcp_servers.example]\ncommand = \"new\"\n", ""} {
		if err := os.WriteFile(filepath.Join(source, "config.toml"), []byte(shared), 0o600); err != nil {
			t.Fatal(err)
		}
		want := root + private
		if shared != "" {
			want += "\n" + sharedMCPBlockStart + "\n" + shared + sharedMCPBlockEnd + "\n"
		}
		for range 2 {
			syncSharedMCPConfig(profile, source)
			got, err := os.ReadFile(path)
			if err != nil || string(got) != want {
				t.Fatalf("unexpected profile after sync: %v\n%s", err, got)
			}
		}
	}
}

func TestSharedMCPMarkerBoundaries(t *testing.T) {
	const instructions = `developer_instructions = """
# BEGIN SHIOJI SHARED MCP
[mcp_servers.example]
# END SHIOJI SHARED MCP
"""
`
	const shared = `# BEGIN SHIOJI SHARED MCP
[mcp_servers.actual]
args = ["""
# END SHIOJI SHARED MCP
[model_providers.fake]
"""]
# END SHIOJI SHARED MCP
`
	if got, ok := stripManagedMCPBlock(instructions + shared); !ok || got != instructions {
		t.Fatalf("treated multiline text as TOML structure: %q", got)
	}
	for _, broken := range []string{sharedMCPBlockStart, sharedMCPBlockEnd, sharedMCPBlockStart + "\n" + shared} {
		if _, ok := stripManagedMCPBlock(broken); ok {
			t.Fatalf("accepted unbalanced markers: %q", broken)
		}
	}
}

func TestCodexAPIProfileKeepsPrivateConfigAndSyncsSharedMCP(t *testing.T) {
	home := t.TempDir()
	sharedCodex := filepath.Join(home, ".codex")
	if err := os.MkdirAll(filepath.Join(sharedCodex, "skills"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sharedCodex, "AGENTS.md"), []byte("shared agents"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sharedCodex, "hooks.json"), []byte(`{"hooks":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	sharedConfig := `model = "gpt-5"
developer_instructions = """
[mcp_servers.fake_inside_multiline]
command = "nope"
"""

[mcp_servers.docs]
command = "npx"
args = ["docs-mcp"]

[mcp_servers."my.api"]
url = "https://mcp.example.com"

[mcp_servers."my.api".http_headers]
Authorization = "Bearer secret"

[mcp_servers.custom]
command = "from-shared"
`
	if err := os.WriteFile(filepath.Join(sharedCodex, "config.toml"), []byte(sharedConfig), 0o600); err != nil {
		t.Fatal(err)
	}

	profileDir := t.TempDir()
	profileConfigPath := filepath.Join(profileDir, "config.toml")
	profileConfig := `model_provider = "deepseek"
model = "deepseek-chat"

[model_providers.deepseek]
base_url = "https://api.deepseek.com/v1"
experimental_bearer_token = "sk-profile-only"

[mcp_servers.custom]
command = "from-profile"
`
	if err := os.WriteFile(profileConfigPath, []byte(profileConfig), 0o600); err != nil {
		t.Fatal(err)
	}

	adapter := Adapter{
		Home:        profileDir,
		profileID:   "api-1",
		profileMode: domain.AgentProfileAPI,
	}
	adapter.syncProfileSharedConfig([]string{"HOME=" + home})

	// AGENTS.md, hooks.json, skills are symlinked; config.toml remains a regular 0600 file.
	for _, linked := range []string{"AGENTS.md", "hooks.json", "skills"} {
		info, err := os.Lstat(filepath.Join(profileDir, linked))
		if err != nil || info.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("expected %s to be symlinked: info=%v err=%v", linked, info, err)
		}
	}
	cfgInfo, err := os.Lstat(profileConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	if cfgInfo.Mode()&os.ModeSymlink != 0 {
		t.Fatal("API profile config.toml must not be a symlink")
	}
	if cfgInfo.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 permissions, got %o", cfgInfo.Mode().Perm())
	}

	gotBytes, err := os.ReadFile(profileConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	got := string(gotBytes)
	if !strings.Contains(got, `experimental_bearer_token = "sk-profile-only"`) {
		t.Fatalf("profile provider config lost:\n%s", got)
	}
	if !strings.Contains(got, `[mcp_servers.docs]`) || !strings.Contains(got, `[mcp_servers."my.api".http_headers]`) {
		t.Fatalf("expected shared MCP servers synced:\n%s", got)
	}
	if strings.Contains(got, `fake_inside_multiline`) {
		t.Fatalf("multiline string mistaken for MCP table:\n%s", got)
	}
	if strings.Contains(got, `command = "from-shared"`) || !strings.Contains(got, `command = "from-profile"`) {
		t.Fatalf("profile-defined MCP server should not be overridden or duplicated:\n%s", got)
	}

	// Removing shared MCP servers cleans up the managed block on next sync.
	if err := os.WriteFile(filepath.Join(sharedCodex, "config.toml"), []byte("model = \"gpt-5\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	adapter.syncProfileSharedConfig([]string{"HOME=" + home})
	afterBytes, err := os.ReadFile(profileConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	after := string(afterBytes)
	if strings.Contains(after, sharedMCPBlockStart) || strings.Contains(after, `[mcp_servers.docs]`) {
		t.Fatalf("managed block should have been removed:\n%s", after)
	}
	if !strings.Contains(after, `command = "from-profile"`) {
		t.Fatalf("profile MCP server lost after managed block cleanup:\n%s", after)
	}
}
