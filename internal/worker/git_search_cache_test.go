package worker

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"shioji/internal/protocol"
	"shioji/internal/store"
)

func runGitTestCmd(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Test",
		"GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Test",
		"GIT_COMMITTER_EMAIL=test@example.com",
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, out)
	}
}

func TestGitHeadCacheHitsAndInvalidatesOnBranchChange(t *testing.T) {
	repo := t.TempDir()
	runGitTestCmd(t, repo, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("hi\n"), 0600); err != nil {
		t.Fatal(err)
	}
	runGitTestCmd(t, repo, "add", "README.md")
	runGitTestCmd(t, repo, "commit", "-m", "init")

	srv := &Server{}
	status, gitDir, err := readGitStatusWithDir(context.Background(), repo, false)
	if err != nil {
		t.Fatal(err)
	}
	if !status.Applicable || status.Branch != "main" || gitDir == "" {
		t.Fatalf("unexpected initial status: %+v gitDir=%q", status, gitDir)
	}
	srv.storeGitHeadCache(repo, status, gitDir)

	cached, ok := srv.cachedGitHead(repo)
	if !ok || cached.Branch != "main" || cached.Head != status.Head {
		t.Fatalf("expected cache hit for unchanged repo, got ok=%v status=%+v", ok, cached)
	}

	// Switch branch -> HEAD changes -> cache must invalidate immediately.
	runGitTestCmd(t, repo, "checkout", "-b", "feature/cache-check")
	if _, ok := srv.cachedGitHead(repo); ok {
		t.Fatal("expected git head cache to invalidate immediately after branch checkout")
	}

	status2, gitDir2, err := readGitStatusWithDir(context.Background(), repo, false)
	if err != nil {
		t.Fatal(err)
	}
	if status2.Branch != "feature/cache-check" {
		t.Fatalf("expected new branch, got %q", status2.Branch)
	}
	srv.storeGitHeadCache(repo, status2, gitDir2)

	// New commit on same branch -> loose ref changes -> cache must invalidate.
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("updated\n"), 0600); err != nil {
		t.Fatal(err)
	}
	runGitTestCmd(t, repo, "add", "README.md")
	runGitTestCmd(t, repo, "commit", "-m", "second")
	if _, ok := srv.cachedGitHead(repo); ok {
		t.Fatal("expected git head cache to invalidate after new commit on branch")
	}

	// TOCTOU race: if disk moves to another branch or commit between readGitStatusWithDir
	// and storeGitHeadCache, captureGitHeadCache must reject storing the stale status.
	staleStatus, staleGitDir, err := readGitStatusWithDir(context.Background(), repo, false)
	if err != nil {
		t.Fatal(err)
	}
	runGitTestCmd(t, repo, "switch", "main")
	srv.storeGitHeadCache(repo, staleStatus, staleGitDir)
	if cached, ok := srv.cachedGitHead(repo); ok {
		t.Fatalf("TOCTOU race poisoned git head cache with stale branch %q while disk is on main", cached.Branch)
	}

	staleCommitStatus, staleCommitGitDir, err := readGitStatusWithDir(context.Background(), repo, false)
	if err != nil {
		t.Fatal(err)
	}
	runGitTestCmd(t, repo, "commit", "--allow-empty", "-m", "race commit")
	srv.storeGitHeadCache(repo, staleCommitStatus, staleCommitGitDir)
	if cached, ok := srv.cachedGitHead(repo); ok {
		t.Fatalf("TOCTOU race poisoned git head cache with stale head %q", cached.Head)
	}
}

func TestWorkspaceGitStatusInheritsUntrackedSubfoldersAndUnicode(t *testing.T) {
	repo := t.TempDir()
	runGitTestCmd(t, repo, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "tracked.txt"), []byte("v1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	runGitTestCmd(t, repo, "add", "tracked.txt")
	runGitTestCmd(t, repo, "commit", "-m", "init")

	// Modify tracked file and create a nested untracked folder + Unicode filename.
	if err := os.WriteFile(filepath.Join(repo, "tracked.txt"), []byte("v2\n"), 0600); err != nil {
		t.Fatal(err)
	}
	nested := filepath.Join(repo, "untracked_dir", "sub")
	if err := os.MkdirAll(nested, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nested, "说明.txt"), []byte("hello\n"), 0600); err != nil {
		t.Fatal(err)
	}

	st, ok := computeWorkspaceGitStatus(repo)
	if !ok {
		t.Fatal("expected computeWorkspaceGitStatus to succeed")
	}
	if got := st.statusFor("tracked.txt"); got != "M" {
		t.Fatalf("expected M for tracked.txt, got %q", got)
	}
	if got := st.statusFor("untracked_dir"); got != "?" {
		t.Fatalf("expected ? for untracked_dir, got %q", got)
	}
	if got := st.statusFor("untracked_dir/sub"); got != "?" {
		t.Fatalf("expected inherited ? for untracked_dir/sub, got %q", got)
	}
	if got := st.statusFor("untracked_dir/sub/说明.txt"); got != "?" {
		t.Fatalf("expected inherited ? for untracked_dir/sub/说明.txt, got %q", got)
	}
}

func TestSearchFilesCachesAndTruncatesTopKRegularFiles(t *testing.T) {
	dir := t.TempDir()
	resolvedDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 55; i++ {
		name := fmt.Sprintf("file_%02d.txt", i)
		if err := os.WriteFile(filepath.Join(resolvedDir, name), []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	// Symlink must be excluded by Lstat regular-file check.
	if err := os.Symlink(filepath.Join(resolvedDir, "file_00.txt"), filepath.Join(resolvedDir, "a_symlink.txt")); err != nil {
		t.Fatal(err)
	}

	st, err := store.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	srv := &Server{store: st, ctx: context.Background()}
	ws, err := srv.store.CreateWorkspace("Files", []string{resolvedDir})
	if err != nil {
		t.Fatal(err)
	}
	res, err := srv.searchFiles(protocol.FileSearchQuery{
		GitQuery: protocol.GitQuery{WorkspaceID: ws.ID},
		Query:    "",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Truncated || len(res.Files) != fileSearchResultLimit {
		t.Fatalf("expected truncated=%v len=%d, got truncated=%v len=%d", true, fileSearchResultLimit, res.Truncated, len(res.Files))
	}
	for _, f := range res.Files {
		if f.Path == "a_symlink.txt" {
			t.Fatal("symlink leaked into file search results")
		}
	}
	// Second filtered query should hit cache and match exact file.
	res2, err := srv.searchFiles(protocol.FileSearchQuery{
		GitQuery: protocol.GitQuery{WorkspaceID: ws.ID},
		Query:    "file_49",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res2.Files) != 1 || res2.Files[0].Path != "file_49.txt" {
		t.Fatalf("expected file_49.txt, got %+v", res2.Files)
	}
}
