package worker

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"shioji/internal/domain"
	"shioji/internal/managedexec"
	"shioji/internal/store"
	"strings"
	"syscall"
	"testing"
	"time"

	"shioji/internal/protocol"
)

func gitTestRun(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1")
	b, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %s %v", args, b, err)
	}
	return strings.TrimSpace(string(b))
}
func gitTestServer(t *testing.T) (*Server, domain.Workspace, string) {
	t.Helper()
	dir := t.TempDir()
	dir, _ = filepath.EvalSymlinks(dir)
	gitTestRun(t, dir, "init", "-b", "main")
	gitTestRun(t, dir, "config", "user.name", "Test")
	gitTestRun(t, dir, "config", "user.email", "test@example.invalid")
	os.WriteFile(filepath.Join(dir, "file.txt"), []byte("original\n"), 0600)
	gitTestRun(t, dir, "add", ".")
	gitTestRun(t, dir, "commit", "-m", "initial")
	gitTestRun(t, dir, "branch", "other")
	db, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	w, _ := db.CreateWorkspace("Git", []string{dir})
	stateDir := t.TempDir()
	manager, err := managedexec.New(filepath.Join(stateDir, "executions"), os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	return &Server{store: db, ctx: context.Background(), executions: manager, config: Config{Directory: stateDir}}, w, dir
}
func gitTestCall(s *Server, method string, in any) (map[string]any, error) {
	body, _ := json.Marshal(in)
	out, err := s.handle(method, body)
	b, _ := json.Marshal(out)
	var m map[string]any
	json.Unmarshal(b, &m)
	return m, err
}
func gitTestSession(t *testing.T, s *Server, w domain.Workspace, branch, status string) string {
	t.Helper()
	op, err := s.store.Accept(domain.Submission{HarnessID: "codex", OperationID: domain.NewID(), WorkspaceID: w.ID, Text: "test"})
	if err != nil {
		t.Fatal(err)
	}
	d, _ := s.store.Session(op.SessionID, 0, 1)
	b, _ := json.Marshal(d.Session)
	var m map[string]any
	json.Unmarshal(b, &m)
	m["status"] = status
	m["gitBranch"] = branch
	m["context"].(map[string]any)["branch"] = branch
	m["context"].(map[string]any)["repository"] = w.Folders[0]
	b, _ = json.Marshal(m)
	var sess domain.Session
	json.Unmarshal(b, &sess)
	if _, err = s.store.Apply(sess.ID, domain.Event{Type: "session", Session: &sess}); err != nil {
		t.Fatal(err)
	}
	s.store.Apply(sess.ID, domain.Event{Type: "session.git", Session: &sess})
	s.store.SetOperation(op.ID, "confirmed", "")
	return sess.ID
}
func TestGitStatusAndExplicitCheckoutProtectsSharedCheckout(t *testing.T) {
	s, w, dir := gitTestServer(t)
	out, err := gitTestCall(s, "git.status", map[string]any{"workspaceId": w.ID})
	if err != nil || out["branch"] != "main" {
		t.Fatalf("real Git status: %v %v", out, err)
	}
	a := gitTestSession(t, s, w, "main", "completed")
	b := gitTestSession(t, s, w, "main", "running")
	in := map[string]any{"workspaceId": w.ID, "sessionId": a, "branch": "other"}
	if _, err = gitTestCall(s, "git.checkout", in); err == nil {
		t.Fatal("checkout while another agent runs")
	}
	if gitTestRun(t, dir, "branch", "--show-current") != "main" {
		t.Fatal("busy checkout mutated")
	}
	d, _ := s.store.Session(b, 0, 1)
	d.Session.Status = "completed"
	s.store.Apply(b, domain.Event{Type: "session", Session: &d.Session})
	os.WriteFile(filepath.Join(dir, "untracked"), []byte("keep"), 0600)
	if _, err = gitTestCall(s, "git.checkout", in); err == nil {
		t.Fatal("dirty checkout allowed")
	}
	os.Remove(filepath.Join(dir, "untracked"))
	if _, err = gitTestCall(s, "git.checkout", in); err != nil {
		t.Fatal(err)
	}
	d, _ = s.store.Session(b, 0, 1)
	data, _ := json.Marshal(d.Session)
	if !strings.Contains(string(data), `"contextChanged":true`) {
		t.Fatalf("other idle session did not require confirmation: %s", data)
	}
	d, _ = s.store.Session(a, 0, 1)
	if d.Session.Context.CWD != dir {
		t.Fatal("existing session relocated")
	}
	data, _ = json.Marshal(d.Session.Context)
	if !strings.Contains(string(data), `"branch":"main"`) {
		t.Fatal("original launch context was rewritten")
	}
}
func TestGitFileRejectsEscapingSymlinkAndReturnsRealChanges(t *testing.T) {
	s, w, dir := gitTestServer(t)
	os.WriteFile(filepath.Join(dir, "file.txt"), []byte("changed\n"), 0600)
	out, err := gitTestCall(s, "git.file", map[string]any{"workspaceId": w.ID, "path": "file.txt"})
	if err != nil || out["old"] != "original\n" || out["new"] != "changed\n" {
		t.Fatalf("diff contents %v %v", out, err)
	}
	outside := filepath.Join(t.TempDir(), "private")
	os.WriteFile(outside, []byte("secret"), 0600)
	os.Symlink(outside, filepath.Join(dir, "escape"))
	for _, p := range []string{"escape", "../private", outside, ".git/config"} {
		if _, err = gitTestCall(s, "git.file", map[string]any{"workspaceId": w.ID, "path": p}); err == nil {
			t.Fatalf("read escaped scope: %s", p)
		}
	}
}

func TestCheckoutRejectsPendingAndUnsettledOperationsEvenWhenIdle(t *testing.T) {
	s, w, _ := gitTestServer(t)
	id := gitTestSession(t, s, w, "main", "completed")
	query := map[string]any{"workspaceId": w.ID, "sessionId": id, "branch": "other"}
	req := domain.PendingRequest{ID: "pending", State: "pending", Kind: "questions"}
	s.store.Apply(id, domain.Event{Type: "request.open", Request: &req})
	if _, err := gitTestCall(s, "git.checkout", query); err == nil {
		t.Fatal("pending question allowed checkout")
	}
	req.State = "resolved"
	s.store.Apply(id, domain.Event{Type: "request.resolve", Request: &req})
	snap, _ := s.store.Snapshot()
	s.store.SetOperation(snap.Operations[0].ID, "indeterminate", "")
	query["branch"] = "main"
	if _, err := gitTestCall(s, "git.checkout", query); err == nil {
		t.Fatal("indeterminate operation allowed context confirmation")
	}
}

func TestGitMonitorMarksExternalChangesWithoutSubmitting(t *testing.T) {
	s, w, dir := gitTestServer(t)
	id := gitTestSession(t, s, w, "main", "completed")
	gitTestRun(t, dir, "switch", "other")
	if err := s.checkGitContexts(); err != nil {
		t.Fatal(err)
	}
	d, _ := s.store.Session(id, 0, 1)
	if !d.Session.ContextChanged {
		t.Fatal("external branch change was invisible before next submission")
	}
}

func TestExistingSessionRequiresConfirmationWhenGitAppears(t *testing.T) {
	for _, method := range []string{"git.status", "submission"} {
		t.Run(method, func(t *testing.T) {
			s, _, source := gitTestServer(t)
			dir, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			w, err := s.store.CreateWorkspace("Clone target", []string{dir})
			if err != nil {
				t.Fatal(err)
			}
			in := domain.Submission{OperationID: domain.NewID(), WorkspaceID: w.ID, HarnessID: "codex", Text: "Clone the repository"}
			launch, err := prepareGitForTest(s, in, domain.LaunchContext{CWD: dir})
			if err != nil || launch.Repository != "" {
				t.Fatalf("non-Git launch: %+v, %v", launch, err)
			}
			op, err := s.store.Accept(in, launch)
			if err != nil {
				t.Fatal(err)
			}
			in.SessionID, in.OperationID, in.Text = op.SessionID, domain.NewID(), "Continue"
			q := protocol.GitQuery{WorkspaceID: w.ID, SessionID: op.SessionID}
			if status, err := s.gitStatus(q); err != nil || status.Applicable {
				t.Fatalf("empty directory reported a Git checkout: %+v, %v", status, err)
			}
			gitTestRun(t, dir, "clone", "--quiet", source, ".")
			head := gitTestRun(t, dir, "rev-parse", "HEAD")
			if method == "git.status" {
				if status, err := s.gitStatus(q); err != nil || !status.Applicable || status.Branch != "main" {
					t.Fatalf("cloned checkout was not visible: %+v, %v", status, err)
				}
			} else if _, err := prepareGitForTest(s, in, launch); err == nil {
				t.Fatal("submission proceeded before confirming the new checkout")
			}
			session, err := s.store.SessionRecord(op.SessionID)
			if err != nil || !session.ContextChanged || session.GitBranch != "" || session.GitHead != "" {
				t.Fatalf("worker did not publish a pending confirmation: %+v, %v", session, err)
			}
			if _, err := s.updateCheckout(protocol.CheckoutInput{GitQuery: q, Branch: "main"}, &head); err != nil {
				t.Fatal(err)
			}
			session, err = s.store.SessionRecord(op.SessionID)
			if err != nil || session.ContextChanged || session.GitBranch != "main" || session.GitHead != head || session.Context.Repository != "" {
				t.Fatalf("confirmation did not record the new Git baseline and preserve the launch context: %+v, %v", session, err)
			}
			if _, err := prepareGitForTest(s, in, launch); err != nil {
				t.Fatalf("confirmed checkout still blocked input: %v", err)
			}
		})
	}
}

func TestGitConfirmationClearsContextChangeDuringAnActiveTurn(t *testing.T) {
	s, w, dir := gitTestServer(t)
	id := gitTestSession(t, s, w, "main", "running")
	turn := domain.Turn{ID: "active", Status: "running"}
	if _, err := s.store.Apply(id, domain.Event{Type: "turn", Turn: &turn}); err != nil {
		t.Fatal(err)
	}
	queued := domain.Submission{OperationID: domain.NewID(), WorkspaceID: w.ID, SessionID: id, HarnessID: "codex", Text: "Keep the queued task"}
	if _, err := s.store.Enqueue(queued); err != nil {
		t.Fatal(err)
	}
	gitTestRun(t, dir, "switch", "other")
	head := gitTestRun(t, dir, "rev-parse", "HEAD")
	query := map[string]string{"workspaceId": w.ID, "sessionId": id, "branch": "other", "head": head}
	if _, err := gitTestCall(s, "git.confirm", query); err != nil {
		t.Fatalf("confirm checkout during active turn: %v", err)
	}
	d, err := s.store.Session(id, 0, 1)
	if err != nil || d.Session.ContextChanged || d.Session.GitBranch != "other" || d.Session.GitHead != head ||
		d.Session.Context.Branch != "main" || d.Session.Status != "running" || len(d.Turns) != 1 || d.Turns[0].Status != "running" {
		t.Fatalf("confirmation did not preserve the active turn: %+v %v", d, err)
	}
	if !d.Queue.Paused || len(d.Queue.Items) != 1 || d.Queue.Items[0].ID != queued.OperationID {
		t.Fatalf("confirmation released the queued task: %+v", d.Queue)
	}
	query["branch"] = "main"
	if _, err = gitTestCall(s, "git.checkout", query); err == nil {
		t.Fatal("confirmation allowed switching an active checkout")
	}
	if got := gitTestRun(t, dir, "branch", "--show-current"); got != "other" {
		t.Fatalf("checkout changed to %q", got)
	}
}

func TestGitConfirmationVerifiesTheObservedCheckoutWithoutChangingIt(t *testing.T) {
	s, w, dir := gitTestServer(t)
	id := gitTestSession(t, s, w, "main", "completed")
	const queued = "Keep the queued task"
	if _, err := s.store.Enqueue(domain.Submission{OperationID: domain.NewID(), WorkspaceID: w.ID, SessionID: id, HarnessID: "codex", Text: queued}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.store.PauseQueue(id, "user paused"); err != nil {
		t.Fatal(err)
	}
	gitTestRun(t, dir, "switch", "other")
	gitTestRun(t, dir, "commit", "--allow-empty", "-m", "observed")
	observed := gitTestRun(t, dir, "rev-parse", "HEAD")
	gitTestRun(t, dir, "commit", "--allow-empty", "-m", "replaced observation")
	latest := gitTestRun(t, dir, "rev-parse", "HEAD")
	confirm := func(branch, head string) (map[string]any, error) {
		return gitTestCall(s, "git.confirm", map[string]any{"workspaceId": w.ID, "sessionId": id, "branch": branch, "head": head})
	}
	for _, test := range []struct{ branch, head string }{{"main", latest}, {"other", observed}, {"other", ""}} {
		if _, err := confirm(test.branch, test.head); err == nil {
			t.Fatalf("accepted a confirmation for another checkout: %+v", test)
		}
		if got := gitTestRun(t, dir, "branch", "--show-current"); got != "other" {
			t.Fatalf("confirmation switched the checkout to %q", got)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "untracked"), []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	status, err := confirm("other", latest)
	if err != nil || status["branch"] != "other" || status["head"] != latest || status["dirty"] != true {
		t.Fatalf("dirty checkout was not confirmed: %v %v", status, err)
	}
	d, err := s.store.Session(id, 0, 1)
	if err != nil || d.Session.ContextChanged || d.Session.GitBranch != "other" || d.Session.GitHead != latest ||
		d.Session.Context.Branch != "main" || d.Session.Context.CWD != dir {
		t.Fatalf("wrong observed context: %+v %v", d.Session, err)
	}
	queue, err := s.store.Queue(id)
	if err != nil || !queue.Paused || len(queue.Items) != 1 || queue.Items[0].Input.Text != queued {
		t.Fatalf("confirmation affected the paused queue: %+v %v", queue, err)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "untracked")); err != nil || string(data) != "keep" {
		t.Fatalf("confirmation affected untracked data: %q %v", data, err)
	}
}

func TestGitMonitorDoesNotTreatFailedReadAsCheckoutChange(t *testing.T) {
	for _, tc := range []struct {
		name, probe, branch string
	}{
		{name: "checkout identity read on main", probe: "--porcelain=v2", branch: "main"},
		{name: "checkout identity read while detached", probe: "--porcelain=v2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, w, dir := gitTestServer(t)
			head := gitTestRun(t, dir, "rev-parse", "HEAD")
			if tc.branch == "" {
				gitTestRun(t, dir, "switch", "--detach")
			}
			var ids []string
			for range 2 {
				id := gitTestSession(t, s, w, tc.branch, "completed")
				d, err := s.store.Session(id, 0, 1)
				if err != nil {
					t.Fatal(err)
				}
				d.Session.GitHead = head
				if _, err = s.store.Apply(id, domain.Event{Type: "session.git", Session: &d.Session}); err != nil {
					t.Fatal(err)
				}
				ids = append(ids, id)
			}

			realGit, err := exec.LookPath("git")
			if err != nil {
				t.Fatal(err)
			}
			bin := t.TempDir()
			if err := os.WriteFile(filepath.Join(bin, "git"), []byte(`#!/bin/sh
for arg in "$@"; do
    if [ "$arg" = "$TEST_GIT_FAILED_PROBE" ]; then
        echo "temporary Git read failure" >&2
        exit 128
    fi
done
exec "$TEST_GIT_REAL" "$@"
`), 0700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("TEST_GIT_FAILED_PROBE", tc.probe)
			t.Setenv("TEST_GIT_REAL", realGit)
			t.Setenv("PATH", bin+":"+os.Getenv("PATH"))

			if err := s.checkGitContexts(); err != nil {
				t.Fatal(err)
			}
			for _, id := range ids {
				d, err := s.store.Session(id, 0, 1)
				if err != nil {
					t.Fatal(err)
				}
				if d.Session.ContextChanged {
					t.Error("failed Git read was recorded as a checkout change for session", id)
				}
			}
			if _, err := gitTestCall(s, "git.status", map[string]string{"workspaceId": w.ID}); err == nil {
				t.Fatal("Git status reported success with an unreadable checkout")
			}
			t.Setenv("TEST_GIT_FAILED_PROBE", "")
			out, err := gitTestCall(s, "git.status", map[string]string{"workspaceId": w.ID})
			if err != nil || out["head"] != head || (tc.branch == "" && out["branch"] != nil) || (tc.branch != "" && out["branch"] != tc.branch) {
				t.Fatalf("Git status did not recover: %v %v", out, err)
			}
		})
	}
}

func TestGitStatusBeforeFirstCommit(t *testing.T) {
	dir := t.TempDir()
	gitTestRun(t, dir, "init", "-b", "main")
	status, err := queryGit(context.Background(), dir)
	if err != nil || !status.Applicable || status.Branch != "main" || status.Head != "" {
		t.Fatalf("unborn checkout status: %+v %v", status, err)
	}
}

func TestFileReviewRejectsFIFOBeforeItCanBlockDispatch(t *testing.T) {
	s, w, dir := gitTestServer(t)
	path := filepath.Join(dir, "pipe")
	if err := syscall.Mkfifo(path, 0600); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := gitTestCall(s, "git.file", map[string]any{"workspaceId": w.ID, "path": "pipe"})
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("FIFO accepted as a regular file")
		}
	case <-time.After(2 * time.Second):
		f, _ := os.OpenFile(path, os.O_WRONLY|syscall.O_NONBLOCK, 0600)
		if f != nil {
			f.Close()
		}
		<-done
		t.Fatal("FIFO review blocked waiting for a writer")
	}
	if _, err := gitTestCall(s, "git.status", map[string]any{"workspaceId": w.ID}); err != nil {
		t.Fatalf("dispatch stayed blocked: %v", err)
	}
}

func TestCheckoutWaitsForActiveChildOfCompletedParent(t *testing.T) {
	s, w, dir := gitTestServer(t)
	id := gitTestSession(t, s, w, "main", "completed")
	work := domain.WorkActivity{ID: "child", Kind: "agent", TurnID: "t", Title: "child", State: "running"}
	if _, err := s.store.Apply(id, domain.Event{Type: "work.upsert", Work: &work}); err != nil {
		t.Fatal(err)
	}
	in := map[string]any{"workspaceId": w.ID, "sessionId": id, "branch": "other"}
	if _, err := gitTestCall(s, "git.checkout", in); err == nil {
		t.Fatal("active child lost checkout ownership")
	}
	if gitTestRun(t, dir, "branch", "--show-current") != "main" {
		t.Fatal("busy child checkout mutated")
	}
	work.State = "completed"
	s.store.Apply(id, domain.Event{Type: "work.upsert", Work: &work})
	if _, err := gitTestCall(s, "git.checkout", in); err != nil {
		t.Fatal("completed work still blocks checkout", err)
	}
}

func TestDirtyBranchSwitchExplainsCheckoutAndPreservesFiles(t *testing.T) {
	for _, existing := range []bool{false, true} {
		t.Run(fmt.Sprint("existing=", existing), func(t *testing.T) {
			s, w, dir := gitTestServer(t)
			if err := os.WriteFile(filepath.Join(dir, "untracked"), []byte("keep"), 0600); err != nil {
				t.Fatal(err)
			}
			var err error
			if existing {
				id := gitTestSession(t, s, w, "main", "completed")
				_, err = gitTestCall(s, "git.checkout", map[string]any{"workspaceId": w.ID, "sessionId": id, "branch": "other"})
			} else {
				_, err = prepareGitForTest(s, domain.Submission{Git: domain.GitChoice{Branch: "other"}}, domain.LaunchContext{CWD: dir})
			}
			if err == nil {
				t.Fatal("dirty branch switch was allowed")
			}
			for _, detail := range []string{"main", "other", "未提交", "当前分支", "worktree"} {
				if !strings.Contains(err.Error(), detail) {
					t.Fatalf("checkout error omitted %q: %v", detail, err)
				}
			}
			if gitTestRun(t, dir, "branch", "--show-current") != "main" {
				t.Fatal("rejection switched the checkout")
			}
			if b, e := os.ReadFile(filepath.Join(dir, "untracked")); e != nil || string(b) != "keep" {
				t.Fatal("rejection changed untracked files", e)
			}
			if !existing {
				if _, err = prepareGitForTest(s, domain.Submission{Git: domain.GitChoice{Branch: "main"}}, domain.LaunchContext{CWD: dir}); err != nil {
					t.Fatal("same-branch session requires a clean checkout", err)
				}
			}
		})
	}
}

func TestGitContextChangedClearsAutomaticallyWhenBranchSwitchesBack(t *testing.T) {
	for _, status := range []string{"running", "completed"} {
		t.Run(status, func(t *testing.T) {
			s, w, dir := gitTestServer(t)
			id := gitTestSession(t, s, w, "main", status)
			if _, err := s.store.Enqueue(domain.Submission{
				OperationID: domain.NewID(),
				WorkspaceID: w.ID,
				SessionID:   id,
				HarnessID:   "codex",
				Text:        "Queued turn",
			}); err != nil {
				t.Fatal(err)
			}

			gitTestRun(t, dir, "switch", "other")
			if err := s.checkGitContexts(); err != nil {
				t.Fatal(err)
			}
			d, err := s.store.Session(id, 0, 1)
			if err != nil || !d.Session.ContextChanged {
				t.Fatalf("expected ContextChanged=true after switching away: %+v %v", d.Session, err)
			}
			if !d.Queue.Paused {
				t.Fatal("expected queue paused when branch changed")
			}

			// Switch back to the session's original branch.
			gitTestRun(t, dir, "switch", "main")
			if err := s.checkGitContexts(); err != nil {
				t.Fatal(err)
			}
			d, err = s.store.Session(id, 0, 1)
			if err != nil || d.Session.ContextChanged || d.Session.GitBranch != "main" {
				t.Fatalf("expected ContextChanged=false after switching back to main: %+v %v", d.Session, err)
			}
			if !d.Queue.Paused {
				t.Fatal("paused queue should not auto-resume silently after branch returns")
			}
		})
	}
}

func TestGitRebaseOnSameBranchDoesNotTriggerContextChanged(t *testing.T) {
	s, w, dir := gitTestServer(t)
	id := gitTestSession(t, s, w, "main", "running")
	gitDir := filepath.Join(dir, ".git")

	// Simulate mid-rebase detached HEAD on main.
	gitTestRun(t, dir, "switch", "--detach")
	rebaseDir := filepath.Join(gitDir, "rebase-merge")
	if err := os.MkdirAll(rebaseDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rebaseDir, "head-name"), []byte("refs/heads/main\n"), 0600); err != nil {
		t.Fatal(err)
	}

	if err := s.checkGitContexts(); err != nil {
		t.Fatal(err)
	}
	d, err := s.store.Session(id, 0, 1)
	if err != nil || d.Session.ContextChanged {
		t.Fatalf("in-progress rebase on same branch should not mark ContextChanged: %+v %v", d.Session, err)
	}
	if _, ok := s.cachedGitHead(dir); ok {
		t.Fatal("mid-rebase state should not be cached in gitHeadCache")
	}

	// Rebasing a different branch still marks ContextChanged.
	if err := os.WriteFile(filepath.Join(rebaseDir, "head-name"), []byte("refs/heads/other\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.checkGitContexts(); err != nil {
		t.Fatal(err)
	}
	d, err = s.store.Session(id, 0, 1)
	if err != nil || !d.Session.ContextChanged {
		t.Fatalf("rebase of another branch should mark ContextChanged: %+v %v", d.Session, err)
	}

	// Rebase finishes back on main -> ContextChanged clears automatically.
	_ = os.RemoveAll(rebaseDir)
	gitTestRun(t, dir, "switch", "main")
	if err := s.checkGitContexts(); err != nil {
		t.Fatal(err)
	}
	d, err = s.store.Session(id, 0, 1)
	if err != nil || d.Session.ContextChanged {
		t.Fatalf("expected ContextChanged to clear after returning to main: %+v %v", d.Session, err)
	}
}

func TestDetachedHeadForwardCommitDoesNotTriggerContextChanged(t *testing.T) {
	s, w, dir := gitTestServer(t)
	gitTestRun(t, dir, "switch", "--detach")
	baseHead := gitTestRun(t, dir, "rev-parse", "HEAD")

	id := gitTestSession(t, s, w, "", "completed")
	d, err := s.store.Session(id, 0, 1)
	if err != nil {
		t.Fatal(err)
	}
	d.Session.GitHead = baseHead
	if _, err := s.store.Apply(id, domain.Event{Type: "session.git", Session: &d.Session}); err != nil {
		t.Fatal(err)
	}

	// Ordinary forward commit on detached HEAD advances GitHead without ContextChanged.
	gitTestRun(t, dir, "commit", "--allow-empty", "-m", "detached forward commit")
	newHead := gitTestRun(t, dir, "rev-parse", "HEAD")
	if err := s.checkGitContexts(); err != nil {
		t.Fatal(err)
	}
	d, err = s.store.Session(id, 0, 1)
	if err != nil || d.Session.ContextChanged || d.Session.GitHead != newHead {
		t.Fatalf("forward commit on detached HEAD should advance GitHead without ContextChanged: %+v %v", d.Session, err)
	}

	// Switching away to a named branch marks ContextChanged, and switching back clears it.
	gitTestRun(t, dir, "switch", "other")
	if err := s.checkGitContexts(); err != nil {
		t.Fatal(err)
	}
	d, err = s.store.Session(id, 0, 1)
	if err != nil || !d.Session.ContextChanged {
		t.Fatalf("expected ContextChanged after switching away from detached HEAD: %+v %v", d.Session, err)
	}

	gitTestRun(t, dir, "switch", "--detach", newHead)
	if err := s.checkGitContexts(); err != nil {
		t.Fatal(err)
	}
	d, err = s.store.Session(id, 0, 1)
	if err != nil || d.Session.ContextChanged {
		t.Fatalf("expected ContextChanged to clear after returning to detached HEAD: %+v %v", d.Session, err)
	}
}
