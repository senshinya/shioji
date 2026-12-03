package harness

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSyncSharedConfigLinksCreatesUpdatesPreservesAndCleansUp(t *testing.T) {
	source := t.TempDir()
	profile := t.TempDir()

	// Seed source files and directories.
	if err := os.WriteFile(filepath.Join(source, "AGENTS.md"), []byte("global rules"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(source, "config", "skills", "demo"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "config", "mcp_config.json"), []byte(`{"mcpServers":{}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "GEMINI.md"), []byte("global gemini"), 0600); err != nil {
		t.Fatal(err)
	}

	// Pre-populate profile with:
	// 1. 0-byte placeholder mcp_config.json -> should be replaced with symlink
	// 2. empty config/skills directory -> should be replaced with symlink
	// 3. non-empty GEMINI.md -> should be preserved
	if err := os.MkdirAll(filepath.Join(profile, "config", "skills"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(profile, "config", "mcp_config.json"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(profile, "GEMINI.md"), []byte("profile override"), 0600); err != nil {
		t.Fatal(err)
	}

	paths := []string{
		"AGENTS.md",
		"GEMINI.md",
		filepath.Join("config", "mcp_config.json"),
		filepath.Join("config", "skills"),
		filepath.Join("config", "missing.json"),
	}
	SyncSharedConfigLinks(profile, source, paths)

	// AGENTS.md, mcp_config.json, config/skills should be symlinked.
	for _, rel := range []string{"AGENTS.md", filepath.Join("config", "mcp_config.json"), filepath.Join("config", "skills")} {
		link := filepath.Join(profile, rel)
		info, err := os.Lstat(link)
		if err != nil || info.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("expected symlink at %s, got info=%v err=%v", rel, info, err)
		}
		target, err := os.Readlink(link)
		if err != nil || target != filepath.Join(source, rel) {
			t.Fatalf("symlink %s target = %q (err=%v), want %q", rel, target, err, filepath.Join(source, rel))
		}
	}

	// Non-empty profile-owned GEMINI.md must stay intact.
	geminiInfo, err := os.Lstat(filepath.Join(profile, "GEMINI.md"))
	if err != nil || geminiInfo.Mode()&os.ModeSymlink != 0 {
		t.Fatalf("non-empty GEMINI.md should not be replaced by symlink: %v %v", geminiInfo, err)
	}
	data, _ := os.ReadFile(filepath.Join(profile, "GEMINI.md"))
	if string(data) != "profile override" {
		t.Fatalf("GEMINI.md content changed: %q", string(data))
	}

	// Missing source target must not create a dangling symlink.
	if _, err := os.Lstat(filepath.Join(profile, "config", "missing.json")); !os.IsNotExist(err) {
		t.Fatalf("missing source should not create symlink, err=%v", err)
	}

	// Removing source AGENTS.md and re-syncing must remove the dangling symlink.
	if err := os.Remove(filepath.Join(source, "AGENTS.md")); err != nil {
		t.Fatal(err)
	}
	SyncSharedConfigLinks(profile, source, paths)
	if _, err := os.Lstat(filepath.Join(profile, "AGENTS.md")); !os.IsNotExist(err) {
		t.Fatalf("dangling symlink was not cleaned up: %v", err)
	}

	// Deleting the profile directory must never delete the real source files.
	if err := os.RemoveAll(profile); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(source, "config", "mcp_config.json")); err != nil {
		t.Fatalf("deleting profile removed source file: %v", err)
	}
}

func TestSyncSharedDirectoryExcludesPrivateEntriesAndCleansStaleLinks(t *testing.T) {
	source := t.TempDir()
	profile := t.TempDir()

	for _, name := range []string{"AGENTS.md", "hooks.json", "config.toml", "auth.json", "models_cache.json"} {
		if err := os.WriteFile(filepath.Join(source, name), []byte("src-"+name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(source, "skills", "s1"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(source, "sessions"), 0700); err != nil {
		t.Fatal(err)
	}

	excluded := func(name string) bool {
		switch name {
		case "auth.json", "models_cache.json", "sessions":
			return true
		default:
			return false
		}
	}

	// Pre-create a stale private symlink for models_cache.json to confirm cleanup.
	if err := os.Symlink(filepath.Join(source, "models_cache.json"), filepath.Join(profile, "models_cache.json")); err != nil {
		t.Fatal(err)
	}

	SyncSharedDirectory(profile, source, excluded)

	for _, shared := range []string{"AGENTS.md", "hooks.json", "config.toml", "skills"} {
		info, err := os.Lstat(filepath.Join(profile, shared))
		if err != nil || info.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("expected %s to be symlinked, got %v %v", shared, info, err)
		}
	}
	for _, priv := range []string{"auth.json", "models_cache.json", "sessions"} {
		if _, err := os.Lstat(filepath.Join(profile, priv)); !os.IsNotExist(err) {
			t.Fatalf("expected private entry %s not to be symlinked, got err=%v", priv, err)
		}
	}

	// Custom user-owned symlink pointing outside sourceDir must be preserved.
	customDir := t.TempDir()
	customTarget := filepath.Join(customDir, "AGENTS.md")
	if err := os.WriteFile(customTarget, []byte("custom-override"), 0600); err != nil {
		t.Fatal(err)
	}
	profile2 := t.TempDir()
	if err := os.Symlink(customTarget, filepath.Join(profile2, "AGENTS.md")); err != nil {
		t.Fatal(err)
	}
	SyncSharedConfigLinks(profile2, source, []string{"AGENTS.md"})
	gotTarget, err := os.Readlink(filepath.Join(profile2, "AGENTS.md"))
	if err != nil || gotTarget != customTarget {
		t.Fatalf("custom symlink was overwritten: target=%q err=%v", gotTarget, err)
	}
}
