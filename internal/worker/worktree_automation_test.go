package worker

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"shioji/internal/domain"
	"shioji/internal/protocol"
	"shioji/internal/store"
)

func TestWorktreePrewarmAndExplicitSHA256Trust(t *testing.T) {
	ctx := context.Background()
	repo := initTestGitRepo(t)
	// Seed a node_modules directory in the source repo.
	nmDir := filepath.Join(repo, "node_modules", "pkg")
	if err := os.MkdirAll(nmDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nmDir, "index.js"), []byte("module.exports = 42;\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Write a `.shioji/worktree.json` lifecycle script config.
	if err := os.MkdirAll(filepath.Join(repo, ".shioji"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(repo, ".shioji", "worktree.json")
	cfgJSON := `{"prewarm":["node_modules","../escape"],"onCreate":["printf created > .hook-ran"]}`
	if err := os.WriteFile(cfgPath, []byte(cfgJSON), 0o644); err != nil {
		t.Fatal(err)
	}

	dest := t.TempDir()
	cloned := prewarmWorktreeDeps(ctx, repo, dest, []string{"node_modules", "../escape"})
	if len(cloned) != 1 || cloned[0] != "node_modules" {
		t.Fatalf("expected only safe node_modules cloned, got %v", cloned)
	}
	if data, err := os.ReadFile(filepath.Join(dest, "node_modules", "pkg", "index.js")); err != nil || string(data) != "module.exports = 42;\n" {
		t.Fatalf("expected prewarmed file content, got %q err=%v", string(data), err)
	}

	ws := domain.Workspace{ID: "ws-1", DeviceID: "dev-1", Name: "Repo", Folders: []string{repo}}
	// Untrusted script MUST NOT execute.
	if err := runTrustedWorktreeHook(ctx, ws, repo, dest, "shioji/test", "onCreate"); err != nil {
		t.Fatalf("untrusted hook should no-op cleanly, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(dest, ".hook-ran")); !os.IsNotExist(err) {
		t.Fatalf("expected untrusted onCreate hook NOT to run")
	}

	loaded := readWorktreeScriptConfig(repo)
	if !loaded.Exists || loaded.SHA256 == "" || loaded.ParseError != "" {
		t.Fatalf("expected valid loaded config, got %+v", loaded)
	}
	// Trust exact SHA256 -> hook executes.
	ws.Worktree = &domain.WorktreePolicy{TrustedScriptHash: loaded.SHA256}
	if err := runTrustedWorktreeHook(ctx, ws, repo, dest, "shioji/test", "onCreate"); err != nil {
		t.Fatalf("trusted hook failed: %v", err)
	}
	if got, err := os.ReadFile(filepath.Join(dest, ".hook-ran")); err != nil || string(got) != "created" {
		t.Fatalf("expected trusted onCreate hook to run, got %q err=%v", string(got), err)
	}

	// Mutating `.shioji/worktree.json` by 1 byte MUST immediately revoke trust.
	_ = os.Remove(filepath.Join(dest, ".hook-ran"))
	if err := os.WriteFile(cfgPath, []byte(cfgJSON+" "), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := runTrustedWorktreeHook(ctx, ws, repo, dest, "shioji/test", "onCreate"); err != nil {
		t.Fatalf("mutated hook should not run: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dest, ".hook-ran")); !os.IsNotExist(err) {
		t.Fatalf("expected modified .shioji/worktree.json to be blocked until re-trusted")
	}
}

func TestWorktreeThreeGuardCleanup(t *testing.T) {
	srv, _ := memoryWorker(t, memoryHarness{id: "alpha"})
	dir := srv.config.Directory
	st := srv.store

	repo := initTestGitRepo(t)
	ws, err := st.CreateWorkspace("Demo", []string{repo})
	if err != nil {
		t.Fatal(err)
	}

	baseDir := filepath.Join(dir, "worktrees")
	if err := os.MkdirAll(baseDir, 0o700); err != nil {
		t.Fatal(err)
	}
	baseDir, _ = filepath.EvalSymlinks(baseDir)

	repoStatus, err := queryGit(context.Background(), repo)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Clean + merged worktree (eligible)
	wtMerged := filepath.Join(baseDir, "wt-merged")
	if _, err := gitRun(context.Background(), repo, "worktree", "add", "-b", "shioji/merged", wtMerged, repoStatus.Branch); err != nil {
		t.Fatal(err)
	}
	stMerged, _ := queryGit(context.Background(), wtMerged)
	_ = st.SaveOwnedWorktree(store.OwnedWorktree{Path: stMerged.Checkout, CommonDir: stMerged.CommonDir, Branch: stMerged.Branch, Head: stMerged.Head, CreationBase: repoStatus.Branch})

	// 2. Dirty worktree (blocked by Guard 2)
	wtDirty := filepath.Join(baseDir, "wt-dirty")
	if _, err := gitRun(context.Background(), repo, "worktree", "add", "-b", "shioji/dirty", wtDirty, repoStatus.Branch); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wtDirty, "untracked.txt"), []byte("wip"), 0o644); err != nil {
		t.Fatal(err)
	}
	stDirty, _ := queryGit(context.Background(), wtDirty)
	_ = st.SaveOwnedWorktree(store.OwnedWorktree{Path: stDirty.Checkout, CommonDir: stDirty.CommonDir, Branch: stDirty.Branch, Head: stDirty.Head, CreationBase: repoStatus.Branch})

	// 3. Unmerged worktree (blocked by Guard 3 when RequireMerged=true)
	wtUnmerged := filepath.Join(baseDir, "wt-unmerged")
	if _, err := gitRun(context.Background(), repo, "worktree", "add", "-b", "shioji/unmerged", wtUnmerged, repoStatus.Branch); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wtUnmerged, "feature.txt"), []byte("unmerged"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := gitRun(context.Background(), wtUnmerged, "add", "feature.txt"); err != nil {
		t.Fatal(err)
	}
	if _, err := gitRun(context.Background(), wtUnmerged, "-c", "commit.gpgsign=false", "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "-m", "feat"); err != nil {
		t.Fatal(err)
	}
	stUnmerged, _ := queryGit(context.Background(), wtUnmerged)
	_ = st.SaveOwnedWorktree(store.OwnedWorktree{Path: stUnmerged.Checkout, CommonDir: stUnmerged.CommonDir, Branch: stUnmerged.Branch, Head: stUnmerged.Head, CreationBase: repoStatus.Branch})

	reqMerged := true
	res, err := srv.runWorktreeCleanup(protocol.WorktreeCleanupRequest{
		WorkspaceID:   ws.ID,
		RequireMerged: &reqMerged,
	})
	if err != nil {
		t.Fatalf("runWorktreeCleanup failed: %v", err)
	}
	if len(res.Removed) != 1 || res.Removed[0] != stMerged.Checkout {
		t.Fatalf("expected only clean+merged worktree removed, got removed=%v skipped=%+v errors=%v", res.Removed, res.Skipped, res.Errors)
	}
	if len(res.Skipped) != 2 {
		t.Fatalf("expected dirty and unmerged worktrees skipped, got %+v", res.Skipped)
	}
	if _, err := os.Stat(wtMerged); !os.IsNotExist(err) {
		t.Fatalf("expected merged worktree directory removed")
	}
	if _, err := os.Stat(wtDirty); err != nil {
		t.Fatalf("expected dirty worktree preserved: %v", err)
	}
	if _, err := os.Stat(wtUnmerged); err != nil {
		t.Fatalf("expected unmerged worktree preserved: %v", err)
	}
	_ = time.Now()
}

func initTestGitRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	ctx := context.Background()
	if _, err := gitRun(ctx, dir, "init", "-b", "main"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("# demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := gitRun(ctx, dir, "add", "README.md"); err != nil {
		t.Fatal(err)
	}
	if _, err := gitRun(ctx, dir, "-c", "commit.gpgsign=false", "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "-m", "init"); err != nil {
		t.Fatal(err)
	}
	resolved, err := filepath.EvalSymlinks(dir)
	if err == nil {
		return resolved
	}
	return dir
}
