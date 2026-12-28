package worker

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"shioji/internal/domain"
)

func countGitCalls(t *testing.T) func() int {
	t.Helper()
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	log := filepath.Join(bin, "calls")
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(`#!/bin/sh
printf '%s\n' "$*" >> "$TEST_GIT_CALLS_FILE"
exec "$TEST_GIT_REAL" "$@"
`), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TEST_GIT_REAL", realGit)
	t.Setenv("TEST_GIT_CALLS_FILE", log)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	return func() int {
		data, err := os.ReadFile(log)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Count(string(data), "\n")
	}
}

func TestOrdinarySubmissionDoesNotEnumerateBranchesOrUntrackedFiles(t *testing.T) {
	s, workspace, dir := gitTestServer(t)
	head := gitTestRun(t, dir, "rev-parse", "HEAD")
	if err := os.WriteFile(filepath.Join(dir, "untracked"), []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	calls := countGitCalls(t)
	launch, err := prepareGitForTest(s, domain.Submission{WorkspaceID: workspace.ID, Git: domain.GitChoice{Branch: "main"}}, domain.LaunchContext{CWD: dir})
	if err != nil || launch.Branch != "main" || launch.Head != head {
		t.Fatalf("same-branch input lost its checkout identity: %+v, %v", launch, err)
	}
	if n := calls(); n > 6 {
		t.Fatalf("same-branch input launched %d Git commands", n)
	}
	data, err := os.ReadFile(os.Getenv("TEST_GIT_CALLS_FILE"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "for-each-ref") || strings.Contains(string(data), "--untracked-files=all") || strings.Contains(string(data), "--untracked-files=normal") {
		t.Fatalf("same-branch input ran a full status check:\n%s", data)
	}
}

func TestGitStatusCombinesBranchHeadAndDirtyRead(t *testing.T) {
	_, _, dir := gitTestServer(t)
	head := gitTestRun(t, dir, "rev-parse", "HEAD")
	calls := countGitCalls(t)
	status, err := queryGit(context.Background(), dir)
	if err != nil || status.Branch != "main" || status.Head != head || status.Dirty {
		t.Fatalf("combined checkout status: %+v, %v", status, err)
	}
	if n := calls(); n > 5 {
		t.Fatalf("checkout status launched %d Git processes; branch, HEAD and dirty state must share one read", n)
	}
}

func TestGitStatusDoesNotRepeatNonRepositoryProbe(t *testing.T) {
	dir := t.TempDir()
	calls := countGitCalls(t)
	status, err := queryGit(context.Background(), dir)
	if err != nil || status.Applicable {
		t.Fatalf("non-repository status: %+v, %v", status, err)
	}
	if n := calls(); n != 1 {
		t.Fatalf("non-repository detection launched %d Git processes", n)
	}
}

func TestGitStatusPreservesDetachedAndHeaderLikeFileNames(t *testing.T) {
	_, _, dir := gitTestServer(t)
	head := gitTestRun(t, dir, "rev-parse", "HEAD")
	gitTestRun(t, dir, "switch", "-c", "(detached)")
	status, err := queryGit(context.Background(), dir)
	if err != nil || status.Branch != "(detached)" || status.Head != head || status.Dirty {
		t.Fatalf("literal detached branch was confused with detached HEAD: %+v, %v", status, err)
	}
	gitTestRun(t, dir, "switch", "--detach")
	status, err = queryGit(context.Background(), dir)
	if err != nil || status.Branch != "" || status.Head != head || status.Dirty {
		t.Fatalf("detached HEAD status: %+v, %v", status, err)
	}
	if err = os.WriteFile(filepath.Join(dir, "# branch.head false\nfile"), []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	status, err = queryGit(context.Background(), dir)
	if err != nil || status.Branch != "" || status.Head != head || !status.Dirty {
		t.Fatalf("untracked file affected branch headers or disappeared: %+v, %v", status, err)
	}
}

func TestGitStatusUsesNormalUntrackedDetectionForNestedFiles(t *testing.T) {
	_, _, dir := gitTestServer(t)
	nested := filepath.Join(dir, "untracked-dir", "deep")
	if err := os.MkdirAll(nested, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nested, "artifact.bin"), []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}
	calls := countGitCalls(t)
	status, err := queryGit(context.Background(), dir)
	if err != nil || !status.Applicable || !status.Dirty {
		t.Fatalf("nested untracked file was not detected as dirty: %+v, %v", status, err)
	}
	_ = calls()
	data, err := os.ReadFile(os.Getenv("TEST_GIT_CALLS_FILE"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "--untracked-files=all") || !strings.Contains(string(data), "--untracked-files=normal") {
		t.Fatalf("detailed git status should use --untracked-files=normal instead of --untracked-files=all:\n%s", data)
	}
}

func TestBranchPickerGitCallsDoNotScaleWithSessionCount(t *testing.T) {
	s, w, dir := gitTestServer(t)
	_, _, other := gitTestServer(t)
	otherWorkspace, err := s.store.CreateWorkspace("Unrelated", []string{other})
	if err != nil {
		t.Fatal(err)
	}
	id := gitTestSession(t, s, w, "main", "completed")
	var sibling, unrelated string
	for range 40 {
		sibling = gitTestSession(t, s, w, "main", "completed")
		unrelated = gitTestSession(t, s, otherWorkspace, "main", "running")
	}
	gitTestRun(t, dir, "switch", "other")
	in := map[string]string{"workspaceId": w.ID, "sessionId": id}
	calls := countGitCalls(t)
	start := time.Now()
	status, err := gitTestCall(s, "git.status", in)
	if err != nil || status["branch"] != "other" {
		t.Fatal(status, err)
	}
	n := calls()
	t.Logf("git.status: %v, %d git calls", time.Since(start), n)
	if n > 6 {
		t.Errorf("opening the branch list ran %d Git commands", n)
	}
	in["branch"], in["head"] = "other", status["head"].(string)
	start = time.Now()
	if _, err = gitTestCall(s, "git.confirm", in); err != nil {
		t.Fatal(err)
	}
	total := calls()
	t.Logf("git.confirm: %v, %d git calls", time.Since(start), total-n)
	if total-n > 6 {
		t.Errorf("confirm ran %d Git commands", total-n)
	}
	for sid, changed := range map[string]bool{id: false, sibling: true, unrelated: false} {
		record, err := s.store.SessionRecord(sid)
		if err != nil || record.ContextChanged != changed {
			t.Fatalf("session %s contextChanged=%t, want %t: %v", sid, record.ContextChanged, changed, err)
		}
	}
	in["branch"] = "main"
	start = time.Now()
	if _, err = gitTestCall(s, "git.checkout", in); err != nil {
		t.Fatal(err)
	}
	checkoutCalls := calls() - total
	t.Logf("git.checkout: %v, %d git calls", time.Since(start), checkoutCalls)
	if checkoutCalls > 15 {
		t.Errorf("switch ran %d Git commands", checkoutCalls)
	}
}

func TestGitConfirmationRejectsHeadChangedDuringSessionDetection(t *testing.T) {
	s, w, dir := gitTestServer(t)
	sid := gitTestSession(t, s, w, "main", "completed")
	gitTestRun(t, dir, "switch", "other")
	head := gitTestRun(t, dir, "rev-parse", "HEAD")
	gate, release := holdNthLifecycleGit(t, "--show-toplevel", 3)
	finished := make(chan error, 1)
	go func() {
		_, err := gitTestCall(s, "git.confirm", map[string]string{"workspaceId": w.ID, "sessionId": sid, "branch": "other", "head": head})
		finished <- err
	}()
	awaitLifecycleGit(t, gate)
	gitTestRun(t, dir, "commit", "--allow-empty", "-m", "external change")
	release()
	if err := <-finished; err == nil {
		t.Fatal("accepted obsolete HEAD after waiting for a session directory check")
	}
}
