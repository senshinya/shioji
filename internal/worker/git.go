package worker

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"shioji/internal/domain"
	"shioji/internal/protocol"
	"shioji/internal/store"
)

// Git output and file bodies share the IPC page budget.
type cappedOutput struct {
	bytes.Buffer
	limit int
}

func (b *cappedOutput) Write(p []byte) (int, error) {
	if b.Len()+len(p) > b.limit {
		return 0, errors.New("Git output exceeds preview limit")
	}
	return b.Buffer.Write(p)
}
func gitRun(ctx context.Context, dir string, args ...string) (string, error) {
	timeout := 10 * time.Second
	worktreeCheckout := len(args) >= 2 && args[0] == "worktree" && args[1] == "add"
	if worktreeCheckout {
		// A worktree checkout writes the entire tree, unlike Git metadata reads.
		timeout = 2 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	argv := append([]string{"--no-optional-locks", "-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false", "-C", dir}, args...)
	cmd := exec.CommandContext(ctx, "git", argv...)
	// Git filters may retain inherited output after the Git leader exits. This
	// invocation owns a private group; cancellation ends it, while WaitDelay
	// bounds pipe collection even when a descendant no longer closes its fd.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stop := func() error {
		if cmd.Process == nil {
			return os.ErrProcessDone
		}
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
	cmd.Cancel = stop
	cmd.WaitDelay = 100 * time.Millisecond
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(entry, "GIT_") && !strings.HasPrefix(entry, "LC_ALL=") {
			cmd.Env = append(cmd.Env, entry)
		}
	}
	cmd.Env = append(cmd.Env, "GIT_TERMINAL_PROMPT=0", "LC_ALL=C")
	out := &cappedOutput{limit: 512 << 10}
	diagnostic := &cappedOutput{limit: 4096}
	cmd.Stdout = out
	cmd.Stderr = diagnostic
	if err := cmd.Run(); err != nil {
		// Output-limit and inherited-pipe failures abandon this same invocation
		// too. Never leave its filter running merely because the leader exited.
		_ = stop()
		if cause := ctx.Err(); cause != nil {
			if worktreeCheckout && errors.Is(cause, context.DeadlineExceeded) {
				return "", fmt.Errorf("Git 工作树检出超时：%w", cause)
			}
			return "", cause
		}
		if errors.Is(err, exec.ErrWaitDelay) {
			return "", &protocol.RemoteError{Code: "gitOutputIncomplete", Message: "Git 未返回完整结果"}
		}
		if message := strings.TrimSpace(diagnostic.String()); message != "" {
			return "", fmt.Errorf("Git: %s (%w)", message, err)
		}
		return "", fmt.Errorf("Git: %w", err)
	}
	return out.String(), nil
}
func queryGit(ctx context.Context, cwd string) (domain.GitStatus, error) {
	return readGitStatus(ctx, cwd, true)
}

func readGitStatus(ctx context.Context, cwd string, detailed bool) (domain.GitStatus, error) {
	status, _, err := readGitStatusWithDir(ctx, cwd, detailed)
	return status, err
}

func readGitStatusWithDir(ctx context.Context, cwd string, detailed bool) (domain.GitStatus, string, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	var out domain.GitStatus
	revOut, err := gitRun(ctx, cwd, "rev-parse", "--path-format=absolute", "--show-toplevel", "--git-common-dir", "--git-dir")
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 128 && strings.Contains(err.Error(), "not a git repository") {
			return out, "", nil
		}
		return out, "", err
	}
	revLines := strings.Split(strings.TrimRight(revOut, "\r\n"), "\n")
	if len(revLines) < 3 {
		return out, "", errors.New("Git rev-parse returned incomplete repository paths")
	}
	out.Applicable = true
	out.Checkout, err = filepath.EvalSymlinks(strings.TrimSpace(revLines[0]))
	if err != nil {
		return out, "", err
	}
	out.Repository = out.Checkout
	out.CommonDir, err = filepath.EvalSymlinks(strings.TrimSpace(revLines[1]))
	if err != nil {
		return out, "", err
	}
	gitDir, err := filepath.EvalSymlinks(strings.TrimSpace(revLines[2]))
	if err != nil {
		gitDir = strings.TrimSpace(revLines[2])
	}
	// Porcelain v2 supplies branch, HEAD and dirty state in the same native
	// read. Ahead/behind counts and rename detection are not needed for admission.
	// Normal untracked reporting detects any untracked file (including nested
	// files inside untracked directories) without enumerating every file inside
	// large untracked directories.
	untracked := "--untracked-files=no"
	if detailed {
		untracked = "--untracked-files=normal"
	}
	status, err := gitRun(ctx, cwd, "status", "--porcelain=v2", "--branch", "--no-ahead-behind", "--no-renames", "-z", untracked)
	if err != nil {
		return out, "", err
	}
	branchRead, headRead := false, false
	for _, record := range strings.Split(status, "\x00") {
		switch {
		case strings.HasPrefix(record, "# branch.head "):
			out.Branch = strings.TrimPrefix(record, "# branch.head ")
			branchRead = out.Branch != ""
		case strings.HasPrefix(record, "# branch.oid "):
			out.Head = strings.TrimPrefix(record, "# branch.oid ")
			headRead = out.Head != ""
			if out.Head == "(initial)" {
				out.Head = ""
			}
		case record == "" || strings.HasPrefix(record, "# "):
		default:
			out.Dirty = true
		}
	}
	if !branchRead || !headRead {
		return out, "", errors.New("Git status omitted checkout identity")
	}
	if out.Branch == "(detached)" {
		// This is also a legal literal branch name. Disambiguate it without
		// paying for a separate branch query on the ordinary path.
		branch, e := gitRun(ctx, cwd, "branch", "--show-current")
		if e != nil {
			return out, "", e
		}
		out.Branch = strings.TrimSpace(branch)
	}
	if !detailed {
		return out, gitDir, nil
	}
	names, err := gitRun(ctx, cwd, "for-each-ref", "--count=2000", "--format=%(refname:lstrip=2)", "refs/heads/")
	if err != nil {
		return out, "", err
	}
	for _, name := range strings.Split(strings.TrimSpace(names), "\n") {
		if name != "" {
			out.Branches = append(out.Branches, name)
		}
	}
	if out.Branch != "" && !slices.Contains(out.Branches, out.Branch) {
		out.Branches = append(out.Branches, out.Branch)
	}
	defaultRef, _ := gitRun(ctx, cwd, "symbolic-ref", "--quiet", "refs/remotes/origin/HEAD")
	candidate := strings.TrimPrefix(strings.TrimSpace(defaultRef), "refs/remotes/origin/")
	if slices.Contains(out.Branches, candidate) {
		out.DefaultBranch = candidate
	} else if out.Branch != "" {
		out.DefaultBranch = out.Branch
	} else if len(out.Branches) > 0 {
		out.DefaultBranch = out.Branches[0]
	}
	return out, gitDir, nil
}

func (s *Server) gitDirectory(q protocol.GitQuery) (string, error) {
	w, err := s.store.Workspace(q.WorkspaceID)
	if err != nil {
		return "", err
	}
	dir := w.Folders[0]
	if q.SessionID != "" {
		session, err := s.store.SessionRecord(q.SessionID)
		if err != nil {
			return "", err
		}
		if session.WorkspaceID != w.ID {
			return "", errors.New("session is not in this workspace")
		}
		dir = session.Context.CWD
	}
	validated, err := s.validateFoldersOutsideDispatch([]string{dir})
	if err != nil {
		return "", err
	}
	if validated[0] != dir {
		return "", errors.New("execution directory identity changed")
	}
	return dir, nil
}

func (s *Server) gitStatus(q protocol.GitQuery) (domain.GitStatus, error) {
	s.dispatchMu.Lock()
	defer s.dispatchMu.Unlock()
	if status, removed, err := s.removedWorktreeStatus(q); removed || err != nil {
		return status, err
	}
	dir, err := s.gitDirectory(q)
	if err != nil {
		return domain.GitStatus{}, err
	}
	return s.observeGitDirectory(dir, true)
}

// Capture session identities before releasing dispatch for the Git read.
func (s *Server) observeGitDirectory(dir string, detailed bool) (domain.GitStatus, error) {
	observed, err := s.store.SessionRecords()
	if err != nil {
		return domain.GitStatus{}, err
	}
	status, gitDir, err := s.readGitOutsideDispatchWithDir(s.ctx, dir, detailed)
	if err == nil && status.Applicable {
		err = s.detectGitContext(status, gitDir, dir, observed)
	}
	return status, err
}
func sameCheckout(ctx context.Context, cwd, checkout string) bool {
	top, err := gitRun(ctx, cwd, "rev-parse", "--show-toplevel")
	if err != nil {
		return false
	}
	actual, err := filepath.EvalSymlinks(strings.TrimSpace(top))
	return err == nil && actual == checkout
}
func firstImportedExecution(session domain.Session) bool {
	return (session.Origin != nil || session.PortableFork && session.ForkedFrom != "") &&
		session.ThreadID == "" && session.Context.Repository == "" &&
		session.GitBranch == "" && session.GitHead == ""
}

func gitRebaseBranch(gitDir string) string {
	if gitDir == "" {
		return ""
	}
	for _, sub := range []string{"rebase-merge/head-name", "rebase-apply/head-name"} {
		data, exists, err := readSmallRefFile(filepath.Join(gitDir, filepath.FromSlash(sub)))
		if err != nil || !exists {
			continue
		}
		name := strings.TrimSpace(string(data))
		if branch, ok := strings.CutPrefix(name, "refs/heads/"); ok && branch != "" {
			return branch
		}
	}
	return ""
}

func (s *Server) detectGitContext(status domain.GitStatus, gitDir, observedDir string, observed ...[]domain.Session) error {
	var sessions []domain.Session
	if len(observed) > 0 {
		sessions = observed[0]
	} else {
		var err error
		sessions, err = s.store.SessionRecords()
		if err != nil {
			return err
		}
	}
	matchesCheckout := s.checkoutMatcher(status.Checkout)
	rebaseBranch := ""
	if status.Branch == "" {
		rebaseBranch = gitRebaseBranch(gitDir)
	}
	for _, session := range sessions {
		// Canonical execution paths in sibling worktrees cannot share this
		// observation. Still probe nested repositories and subdirectories.
		if session.Context.Repository != status.Checkout && session.Context.CWD != observedDir &&
			!store.WorktreeContains(status.Checkout, session.Context.CWD) {
			continue
		}
		nextChanged := session.ContextChanged
		nextHead := session.GitHead
		if session.GitBranch == "" && session.GitHead == "" {
			// A session can create a repository in its original non-Git directory.
			// Use a successful read for that directory before requesting confirmation.
			if session.ContextChanged || session.Context.CWD != observedDir || firstImportedExecution(session) {
				continue
			}
			nextChanged = true
		} else if session.GitBranch != "" {
			matches := status.Branch == session.GitBranch || (status.Branch == "" && rebaseBranch == session.GitBranch)
			if session.ContextChanged == !matches {
				continue
			}
			if !matchesCheckout(session.Context.CWD) {
				continue
			}
			nextChanged = !matches
			if matches && status.Branch == session.GitBranch && status.Head != "" {
				nextHead = status.Head
			}
		} else {
			// Detached HEAD session (GitBranch == "" && GitHead != "").
			exactMatch := status.Branch == "" && status.Head == session.GitHead
			if session.ContextChanged {
				if !exactMatch || !matchesCheckout(session.Context.CWD) {
					continue
				}
				nextChanged = false
			} else {
				if exactMatch {
					continue
				}
				if !matchesCheckout(session.Context.CWD) {
					continue
				}
				// Ordinary forward commits on the same detached HEAD advance GitHead
				// without forcing branch-change confirmation.
				if status.Branch == "" && status.Head != "" &&
					s.isGitAncestorOutsideDispatch(s.ctx, status.Checkout, session.GitHead, status.Head) {
					nextHead = status.Head
				} else {
					nextChanged = true
				}
			}
		}
		if nextChanged == session.ContextChanged && nextHead == session.GitHead {
			continue
		}
		fresh, err := s.store.SessionRecord(session.ID)
		if err != nil || fresh.ContextChanged != session.ContextChanged || fresh.ThreadID != session.ThreadID || fresh.Context.CWD != session.Context.CWD ||
			fresh.GitBranch != session.GitBranch || fresh.GitHead != session.GitHead {
			continue
		}
		fresh.ContextChanged = nextChanged
		fresh.GitHead = nextHead
		if _, err = s.store.Apply(fresh.ID, domain.Event{Type: "session.git", Session: &fresh}); err != nil {
			return err
		}
	}
	return nil
}
func (s *Server) checkoutGuard(status domain.GitStatus, own string) error {
	retired, err := s.executions.Detached()
	if err != nil {
		return err
	}
	matchesCheckout := s.checkoutMatcher(status.Checkout)
	for _, scope := range retired {
		session, e := s.store.SessionRecord(scope.Session)
		if e != nil {
			return e
		}
		if matchesCheckout(session.Context.CWD) {
			return fmt.Errorf("%s 的旧执行尚未确认停止；请等待或新建 worktree", session.Title)
		}
	}
	snap, err := s.store.Snapshot()
	if err != nil {
		return err
	}
	for _, session := range snap.Sessions {
		if !matchesCheckout(session.Context.CWD) {
			continue
		}
		busy := session.Status.BlocksCheckout() || session.Goal.Active()
		workBusy, e := s.store.HasActiveWork(session.ID)
		if e != nil {
			return e
		}
		busy = busy || workBusy
		for _, r := range snap.PendingRequests {
			if r.SessionID == session.ID && (r.State.AwaitingResolution()) {
				busy = true
			}
		}
		unsettled, e := s.store.HasUnsettledOperation(session.ID)
		if e != nil {
			return e
		}
		if busy || unsettled {
			return fmt.Errorf("%s 正在使用此目录；请等待或新建 worktree", session.Title)
		}
	}
	return nil
}
func (s *Server) checkout(in protocol.CheckoutInput) (domain.GitStatus, error) {
	return s.updateCheckout(in, nil)
}

// An observed head is supplied only for confirmation. A stale confirmation
// cannot fall through to the code that changes the shared checkout.
func (s *Server) updateCheckout(in protocol.CheckoutInput, observedHead *string) (domain.GitStatus, error) {
	s.dispatchMu.Lock()
	defer s.dispatchMu.Unlock()
	if in.SessionID == "" {
		return domain.GitStatus{}, errors.New("Home branch selection is applied only on submission")
	}
	dir, err := s.gitDirectory(in.GitQuery)
	if err != nil {
		return domain.GitStatus{}, err
	}
	// Discover drift without enumerating refs or untracked files. Session
	// checks can release dispatch, so read the full status after them and
	// after acquiring the checkout, immediately before admission.
	status, err := s.observeGitDirectory(dir, false)
	if err != nil {
		return status, err
	}
	if !status.Applicable {
		return status, errors.New("not a Git repository")
	}
	checkout, common := status.Checkout, status.CommonDir
	release, err := s.beginGitTransition(checkout, common)
	if err != nil {
		return status, err
	}
	defer release()
	status, err = s.queryGitOutsideDispatch(s.ctx, dir)
	if err != nil {
		return status, err
	}
	if !status.Applicable || status.Checkout != checkout || status.CommonDir != common ||
		observedHead != nil && (status.Branch != in.Branch || status.Head != *observedHead) {
		return status, &protocol.RemoteError{Code: "gitContextChanged", Message: "分支或提交已变化，请刷新后再确认"}
	}
	if err = s.updateAdmission(); err != nil {
		return status, err
	}
	d, err := s.store.SessionExecution(in.SessionID)
	if err != nil {
		return status, err
	}
	if d.Session.WorkspaceID != in.WorkspaceID || d.Session.Context.CWD != dir {
		return status, errors.New("会话执行目录已改变")
	}
	if observedHead != nil {
		return status, s.confirmGitContext(d.Session, status)
	}
	if d.Session.Status.BlocksCheckout() || d.Session.Goal.Active() {
		return status, errors.New("session must be idle")
	}
	for _, r := range d.Requests {
		if r.State.AwaitingResolution() {
			return status, errors.New("resolve pending requests before switching branches")
		}
	}
	if in.Branch != status.Branch && !slices.Contains(status.Branches, in.Branch) {
		return status, errors.New("branch unavailable")
	}
	if unsettled, e := s.store.HasUnsettledOperation(in.SessionID); e != nil || unsettled {
		if e != nil {
			return status, e
		}
		return status, errors.New("session has an unsettled operation")
	}
	if in.Branch != status.Branch {
		if err = s.checkoutGuard(status, in.SessionID); err != nil {
			return status, err
		}
		if status.Dirty {
			return status, dirtyBranchSwitchError(status, in.Branch)
		}
		if err = s.updateAdmission(); err != nil {
			return status, err
		}
		latest, e := s.store.SessionExecution(in.SessionID)
		if e != nil {
			return status, e
		}
		if latest.Session.ThreadID != d.Session.ThreadID || latest.Session.Context.CWD != d.Session.Context.CWD || latest.Session.Archived || (latest.Session.Status.BlocksCheckout() || latest.Session.Goal.Active()) || latest.Session.ExecutionGuard != "" {
			return status, errors.New("会话执行上下文已改变，分支未切换")
		}
		for _, req := range latest.Requests {
			if req.State.AwaitingResolution() {
				return status, errors.New("请先处理当前会话请求")
			}
		}
		workspace, e := s.store.Workspace(latest.Session.WorkspaceID)
		if e != nil {
			return status, e
		}
		if workspace.Archived {
			return status, errors.New("工作区已归档，分支未切换")
		}
		if busy, e := s.store.HasActiveWork(in.SessionID); e != nil || busy {
			if e != nil {
				return status, e
			}
			return status, errors.New("会话仍有活动工作")
		}
		if busy, e := s.store.HasUnsettledOperation(in.SessionID); e != nil || busy {
			if e != nil {
				return status, e
			}
			return status, errors.New("会话输入尚未结清")
		}

		if _, err = s.gitRunOutsideDispatch(s.ctx, status.Checkout, "switch", "--no-guess", in.Branch); err != nil {
			return status, err
		}
		s.invalidateGitDirCaches()
		var gitDir string
		status, gitDir, err = s.queryGitOutsideDispatchWithDir(s.ctx, status.Checkout)
		if err != nil {
			return status, err
		}
		if err = s.detectGitContext(status, gitDir, status.Checkout); err != nil {
			return status, err
		}
	}
	d, err = s.store.SessionExecution(in.SessionID)
	if err != nil {
		return status, err
	}
	return status, s.saveGitContext(d.Session, status)
}

func (s *Server) confirmGitContext(session domain.Session, status domain.GitStatus) error {
	if session.Archived || session.ExecutionGuard != "" || session.Status == domain.ExecutionUnknown {
		return errors.New("当前会话暂时无法确认分支")
	}
	workspace, err := s.store.Workspace(session.WorkspaceID)
	if err != nil {
		return err
	}
	if workspace.Archived {
		return errors.New("请先恢复工作区")
	}
	if err = s.sessionMaintenanceAdmission(session.ID); err != nil {
		return err
	}
	if !session.ContextChanged && session.GitBranch == status.Branch && session.GitHead == status.Head {
		return nil
	}
	return s.saveGitContext(session, status)
}

func (s *Server) saveGitContext(session domain.Session, status domain.GitStatus) error {
	s.invalidateGitDirCaches()
	session.GitBranch, session.GitHead = status.Branch, status.Head
	session.ContextChanged = false
	_, err := s.store.Apply(session.ID, domain.Event{Type: "session.git", Session: &session})
	return err
}
func (s *Server) prepareGitLocked(in domain.Submission, launch domain.LaunchContext) (domain.LaunchContext, error) {
	owner := s.sessionTransitions[in.SessionID]
	valid := func() error {
		if err := s.updateAdmission(); err != nil {
			return err
		}
		if err := s.ctx.Err(); err != nil {
			return err
		}
		if owner != nil && !owner.active() {
			return errSessionTransitionRetired
		}
		if in.WorkspaceID != "" {
			w, e := s.store.Workspace(in.WorkspaceID)
			if e != nil {
				return e
			}
			if w.Archived {
				return errors.New("工作区已归档")
			}
		}
		if in.SessionID != "" {
			d, e := s.store.SessionRecord(in.SessionID)
			if e != nil {
				return e
			}
			if d.Archived || d.Context.CWD != launch.CWD {
				return errors.New("会话执行上下文已改变")
			}
		}
		return nil
	}

	status, err := s.readGitOutsideDispatch(s.ctx, launch.CWD, false)
	if err != nil {
		return launch, err
	}
	if !status.Applicable {
		if in.Git.Branch != "" || in.Git.NewWorktree {
			return launch, errors.New("Git selection no longer applies to this directory")
		}
		return launch, nil
	}

	var release func()
	var gitDir string
	for {
		common := ""
		mutating := in.Git.NewWorktree || in.SessionID == "" && in.Git.Branch != "" && in.Git.Branch != status.Branch
		if mutating {
			common = status.CommonDir
		}
		release, err = s.beginGitTransition(status.Checkout, common)
		if err != nil {
			return launch, err
		}
		current, currentGitDir, e := s.readGitOutsideDispatchWithDir(s.ctx, launch.CWD, mutating)
		if e != nil {
			release()
			return launch, e
		}
		if current.Checkout != status.Checkout || current.CommonDir != status.CommonDir {
			release()
			return launch, errors.New("执行目录的 Git checkout 已改变，输入未发送")
		}
		if !mutating && in.SessionID == "" && in.Git.Branch != "" && in.Git.Branch != current.Branch {
			release()
			status = current
			continue
		}
		status, gitDir = current, currentGitDir
		break
	}
	defer release()
	if err = valid(); err != nil {
		return launch, err
	}
	if err = s.detectGitContext(status, gitDir, launch.CWD); err != nil {
		return launch, err
	}
	if in.SessionID != "" {
		d, e := s.store.SessionRecord(in.SessionID)
		if e != nil {
			return launch, e
		}
		if in.Git.NewWorktree {
			return launch, errors.New("existing sessions cannot be relocated")
		}
		firstImport := firstImportedExecution(d)
		if d.ContextChanged || (d.GitBranch == "" && d.GitHead == "" && !firstImport) {
			return launch, errors.New("执行分支已改变，请在分支选择中明确确认后继续")
		}
		if in.Git.Branch != "" && in.Git.Branch != status.Branch {
			return launch, errors.New("switch an existing session explicitly before submission")
		}
		if firstImport {
			// History import did not accept execution or claim the source's old
			// checkout. The first explicit input pins the current owning checkout.
			launch.Repository, launch.Branch, launch.Head = status.Repository, status.Branch, status.Head
		}
		return launch, nil
	}
	branch := in.Git.Branch
	if branch == "" {
		branch = status.Branch
	}
	if in.Git.NewWorktree {
		if !slices.Contains(status.Branches, branch) || status.Head == "" {
			return launch, errors.New("select a committed branch before creating a worktree")
		}
		sum := sha256.Sum256([]byte(in.OperationID))
		id := hex.EncodeToString(sum[:12])
		base := filepath.Join(s.config.Directory, "worktrees")
		if err = os.MkdirAll(base, 0700); err != nil {
			return launch, err
		}
		base, err = filepath.EvalSymlinks(base)
		if err != nil {
			return launch, err
		}
		sourceCheckout := status.Checkout
		dest := filepath.Join(base, id)
		err = s.prepareOwnedWorktree(in, status, dest, branch, "shioji/"+id, valid)
		if err != nil {
			return launch, err
		}
		// Preserve a subdirectory execution context within the new checkout.
		relative, err := filepath.Rel(status.Checkout, launch.CWD)
		if err != nil {
			return launch, err
		}
		launch.CWD = filepath.Join(dest, relative)
		validated, e := s.validateFoldersOutsideDispatch([]string{launch.CWD})
		if e != nil {
			return launch, e
		}
		launch.CWD = validated[0]
		status, err = s.queryGitOutsideDispatch(s.ctx, launch.CWD)
		if err != nil {
			return launch, err
		}
		if err = s.store.SaveOwnedWorktree(store.OwnedWorktree{Path: status.Checkout, CommonDir: status.CommonDir, Branch: status.Branch, Head: status.Head, CreationOperation: in.OperationID, CreationBase: branch}); err != nil {
			return launch, err
		}
		s.invalidateGitDirCaches()
		// Run APFS CoW dependency pre-warming and explicitly user-trusted
		// `.shioji/worktree.json` onCreate scripts outside dispatchMu.
		if ws, wsErr := s.store.Workspace(in.WorkspaceID); wsErr == nil {
			s.dispatchMu.Unlock()
			s.runPostCreateWorktreeAutomation(ws, sourceCheckout, status.Checkout, status.Branch)
			s.dispatchMu.Lock()
		}
	} else if branch != status.Branch {
		if !slices.Contains(status.Branches, branch) {
			return launch, errors.New("branch unavailable")
		}
		if err = s.checkoutGuard(status, ""); err != nil {
			return launch, err
		}
		if status.Dirty {
			return launch, dirtyBranchSwitchError(status, branch)
		}
		// Reject a known conflict before journaling a possible checkout mutation.
		// Git itself still guards the switch against concurrent external changes.
		ref := "refs/heads/" + branch
		occupancy, err := s.gitRunOutsideDispatch(s.ctx, status.Checkout, "for-each-ref", "--count=1", "--format=%(refname)%00%(worktreepath)", ref)
		if err != nil {
			return launch, err
		}
		name, path, _ := strings.Cut(strings.TrimSuffix(occupancy, "\n"), "\x00")
		if name == ref && path != "" && path != status.Checkout {
			return launch, fmt.Errorf("分支“%s”已在工作树“%s”中检出。勾选“新建 worktree”可基于该分支开始会话，也可以选择其他分支。", branch, path)
		}
		if err = valid(); err != nil {
			return launch, err
		}
		if err = s.store.MarkSubmissionPreparation(in.OperationID, domain.SubmissionSwitchingBranch); err != nil {
			return launch, err
		}
		if err = s.store.RecordSubmissionGit(in.OperationID, status.Checkout, status.Branch, branch); err != nil {
			return launch, err
		}
		if _, err = s.gitRunOutsideDispatch(s.ctx, status.Checkout, "switch", "--no-guess", branch); err != nil {
			return launch, err
		}
		s.invalidateGitDirCaches()
		status, gitDir, err = s.queryGitOutsideDispatchWithDir(s.ctx, launch.CWD)
		if err != nil {
			return launch, err
		}
		if err = s.detectGitContext(status, gitDir, launch.CWD); err != nil {
			return launch, err
		}
	}
	if err = valid(); err != nil {
		return launch, err
	}
	launch.Repository = status.Checkout
	launch.Branch = status.Branch
	launch.Head = status.Head
	return launch, nil
}

func dirtyBranchSwitchError(status domain.GitStatus, target string) error {
	current := status.Branch
	if current == "" {
		current = "分离 HEAD"
	}
	return fmt.Errorf("无法从“%s”切换到“%s”：当前目录有未提交的改动或未跟踪文件。选择当前分支“%s”可直接继续；如需切换，请先提交改动并处理未跟踪文件，或在新建会话时勾选“新建 worktree”。", current, target, current)
}

// --raw supplies file identity even for empty/binary files; --numstat supplies
// independent line counts. -z keeps tabs and newlines inside paths unambiguous.
func parseGitChangedFiles(text string) []domain.ChangedFile {
	files := []domain.ChangedFile{}
	kinds := map[string]string{}
	records := strings.Split(text, "\x00")
	for i := 0; i < len(records); i++ {
		record := records[i]
		if strings.HasPrefix(record, ":") && i+1 < len(records) {
			fields := strings.Fields(record)
			i++
			if len(fields) == 5 && len(fields[4]) > 0 {
				kinds[records[i]] = map[byte]string{'A': "add", 'D': "delete", 'M': "update", 'T': "update"}[fields[4][0]]
			}
			continue
		}
		parts := strings.SplitN(record, "\t", 3)
		if len(parts) != 3 {
			continue
		}
		file := domain.ChangedFile{Path: parts[2]}
		a, ae := strconv.Atoi(parts[0])
		d, de := strconv.Atoi(parts[1])
		if ae == nil && de == nil {
			file.Added, file.Removed = &a, &d
		}
		files = append(files, file)
	}
	for i := range files {
		files[i].Kind = kinds[files[i].Path]
	}
	return files
}

func (s *Server) changedFiles(q protocol.GitQuery) ([]domain.ChangedFile, error) {
	status, err := s.gitStatus(q)
	if err != nil || !status.Applicable {
		return nil, err
	}
	files := []domain.ChangedFile{}
	if status.Head != "" {
		out, e := gitRun(s.ctx, status.Checkout, "diff", "--no-ext-diff", "--no-textconv", "--no-renames", "--raw", "--numstat", "-z", status.Head, "--")
		if e != nil {
			return nil, e
		}
		files = parseGitChangedFiles(out)
	}
	args := []string{"ls-files", "--others", "--exclude-standard", "-z"}
	if status.Head == "" {
		args = []string{"ls-files", "--cached", "--others", "--exclude-standard", "-z"}
	}
	out, err := gitRun(s.ctx, status.Checkout, args...)
	if err != nil {
		return nil, err
	}
	for _, path := range strings.Split(out, "\x00") {
		if path != "" {
			files = append(files, domain.ChangedFile{Path: path, Kind: "add"})
		}
	}
	if len(files) > 500 {
		return nil, errors.New("too many changed files; narrow changes before review")
	}
	return files, nil
}
func (s *Server) fileVersions(q protocol.FileQuery) (domain.FileVersions, error) {
	if q.Comparison != nil {
		return s.comparisonFile(q)
	}
	out := domain.FileVersions{Path: q.Path}
	if !filepath.IsLocal(q.Path) || q.Path == "." {
		return out, errors.New("invalid repository path")
	}
	for _, part := range strings.Split(filepath.ToSlash(q.Path), "/") {
		if part == ".git" {
			return out, errors.New("Git metadata is outside file review")
		}
	}
	status, err := s.gitStatus(q.GitQuery)
	if err != nil {
		return out, err
	}
	if !status.Applicable {
		return out, errors.New("not a Git repository")
	}
	root, err := os.OpenRoot(status.Checkout)
	if err != nil {
		return out, err
	}
	defer root.Close()
	f, err := root.OpenFile(q.Path, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOCTTY, 0)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return out, err
	}
	if err == nil {
		defer f.Close()
		info, e := f.Stat()
		if e != nil || !info.Mode().IsRegular() {
			return out, errors.New("only regular files can be reviewed")
		}
		b, e := io.ReadAll(io.LimitReader(f, 256<<10+1))
		if e != nil {
			return out, e
		}
		if len(b) > 256<<10 {
			return out, errors.New("file exceeds preview limit")
		}
		out.New = string(b)
	}
	if status.Head != "" {
		out.Old, err = gitRun(s.ctx, status.Checkout, "show", status.Head+":"+filepath.ToSlash(q.Path))
		if err != nil {
			exists, e := gitRun(s.ctx, status.Checkout, "ls-tree", "--name-only", status.Head, "--", q.Path)
			if e != nil || strings.TrimSpace(exists) != "" {
				return out, err
			}
			out.Old = ""
		}
	}
	if strings.ContainsRune(out.Old, 0) || strings.ContainsRune(out.New, 0) || !utf8.ValidString(out.Old) || !utf8.ValidString(out.New) {
		return out, errors.New("binary files do not have a text preview")
	}
	return out, nil
}

type fileStatSig struct {
	exists    bool
	size      int64
	mtimeNano int64
	ino       uint64
}

type gitHeadCacheEntry struct {
	status         domain.GitStatus
	gitDir         string
	cwdPath        string
	cwdStat        fileStatSig
	cwdDotGitPath  string
	cwdDotGitStat  fileStatSig
	dotGitPath     string
	dotGitStat     fileStatSig
	headPath       string
	headBytes      []byte
	looseRefPath   string
	looseRefExists bool
	looseRefBytes  []byte
	packedRefsPath string
	packedRefsStat fileStatSig
}

func statFileSig(path string, lstat bool) (fileStatSig, error) {
	var info os.FileInfo
	var err error
	if lstat {
		info, err = os.Lstat(path)
	} else {
		info, err = os.Stat(path)
	}
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fileStatSig{exists: false}, nil
		}
		return fileStatSig{}, err
	}
	sig := fileStatSig{
		exists:    true,
		size:      info.Size(),
		mtimeNano: info.ModTime().UnixNano(),
	}
	if st, ok := info.Sys().(*syscall.Stat_t); ok && st != nil {
		sig.ino = st.Ino
	}
	return sig, nil
}

func readSmallRefFile(path string) ([]byte, bool, error) {
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 257))
	if err != nil {
		return nil, false, err
	}
	if len(data) > 256 {
		return nil, true, errors.New("ref file too large")
	}
	return data, true, nil
}

func captureGitHeadCache(cwd string, status domain.GitStatus, gitDir string) (gitHeadCacheEntry, bool) {
	if !status.Applicable || status.Checkout == "" || status.CommonDir == "" || gitDir == "" {
		return gitHeadCacheEntry{}, false
	}
	// Do not cache reftable repositories where refs live outside loose files/packed-refs.
	if _, err := os.Stat(filepath.Join(gitDir, "reftable")); err == nil {
		return gitHeadCacheEntry{}, false
	}
	dotGitPath := filepath.Join(status.Checkout, ".git")
	dotGitStat, err := statFileSig(dotGitPath, true)
	if err != nil || !dotGitStat.exists {
		return gitHeadCacheEntry{}, false
	}
	headPath := filepath.Join(gitDir, "HEAD")
	headBytes, headExists, err := readSmallRefFile(headPath)
	if err != nil || !headExists {
		return gitHeadCacheEntry{}, false
	}
	cachedStatus := status
	cachedStatus.Dirty = false
	entry := gitHeadCacheEntry{
		status:         cachedStatus,
		gitDir:         gitDir,
		dotGitPath:     dotGitPath,
		dotGitStat:     dotGitStat,
		headPath:       headPath,
		headBytes:      headBytes,
		packedRefsPath: filepath.Join(status.CommonDir, "packed-refs"),
	}
	if cwd != "" && cwd != status.Checkout {
		cwdStat, cerr := statFileSig(cwd, true)
		if cerr != nil || !cwdStat.exists {
			return gitHeadCacheEntry{}, false
		}
		cwdDotGitPath := filepath.Join(cwd, ".git")
		cwdDotGitStat, dgErr := statFileSig(cwdDotGitPath, true)
		if dgErr != nil {
			return gitHeadCacheEntry{}, false
		}
		entry.cwdPath = cwd
		entry.cwdStat = cwdStat
		entry.cwdDotGitPath = cwdDotGitPath
		entry.cwdDotGitStat = cwdDotGitStat
	}
	// Do not cache mid-rebase detached states so completion is observed immediately.
	if status.Branch == "" && gitRebaseBranch(gitDir) != "" {
		return gitHeadCacheEntry{}, false
	}
	line := strings.TrimRight(string(headBytes), "\r\n")
	if strings.HasPrefix(line, "ref: ") {
		refName := strings.TrimSpace(strings.TrimPrefix(line, "ref: "))
		if !strings.HasPrefix(refName, "refs/heads/") || strings.Contains(refName, "..") || filepath.IsAbs(refName) {
			return gitHeadCacheEntry{}, false
		}
		if strings.TrimPrefix(refName, "refs/heads/") != status.Branch {
			return gitHeadCacheEntry{}, false
		}
		entry.looseRefPath = filepath.Join(status.CommonDir, filepath.FromSlash(refName))
		refBytes, refExists, refErr := readSmallRefFile(entry.looseRefPath)
		if refErr != nil {
			return gitHeadCacheEntry{}, false
		}
		if refExists {
			refVal := strings.TrimSpace(string(refBytes))
			if strings.HasPrefix(refVal, "ref: ") || refVal != status.Head {
				return gitHeadCacheEntry{}, false
			}
		}
		entry.looseRefExists = refExists
		entry.looseRefBytes = refBytes
	} else if len(line) == 40 || len(line) == 64 {
		if status.Branch != "" || line != status.Head {
			return gitHeadCacheEntry{}, false
		}
	} else {
		return gitHeadCacheEntry{}, false
	}
	packedStat, err := statFileSig(entry.packedRefsPath, false)
	if err != nil {
		return gitHeadCacheEntry{}, false
	}
	if entry.looseRefPath != "" && !entry.looseRefExists && status.Head != "" && !packedStat.exists {
		return gitHeadCacheEntry{}, false
	}
	entry.packedRefsStat = packedStat
	return entry, true
}

func (e gitHeadCacheEntry) validOnDisk() bool {
	if e.cwdPath != "" {
		cwdStat, err := statFileSig(e.cwdPath, true)
		if err != nil || cwdStat != e.cwdStat {
			return false
		}
		cwdDotGitStat, err := statFileSig(e.cwdDotGitPath, true)
		if err != nil || cwdDotGitStat != e.cwdDotGitStat {
			return false
		}
	}
	dotGitStat, err := statFileSig(e.dotGitPath, true)
	if err != nil || dotGitStat != e.dotGitStat {
		return false
	}
	headBytes, headExists, err := readSmallRefFile(e.headPath)
	if err != nil || !headExists || !bytes.Equal(headBytes, e.headBytes) {
		return false
	}
	if e.looseRefPath != "" {
		refBytes, refExists, err := readSmallRefFile(e.looseRefPath)
		if err != nil || refExists != e.looseRefExists || !bytes.Equal(refBytes, e.looseRefBytes) {
			return false
		}
	}
	packedStat, err := statFileSig(e.packedRefsPath, false)
	if err != nil || packedStat != e.packedRefsStat {
		return false
	}
	return true
}

func (s *Server) invalidateGitDirCaches() {
	s.gitHeadCacheMu.Lock()
	clear(s.gitHeadCache)
	s.gitHeadCacheMu.Unlock()

	s.workspaceGitMu.Lock()
	clear(s.workspaceGitCache)
	s.workspaceGitMu.Unlock()

	s.fileSearchCacheMu.Lock()
	clear(s.fileSearchCache)
	s.fileSearchCacheMu.Unlock()
}

func (s *Server) cachedGitHead(cwd string) (domain.GitStatus, bool) {
	status, _, ok := s.cachedGitHeadWithDir(cwd)
	return status, ok
}

func (s *Server) cachedGitHeadWithDir(cwd string) (domain.GitStatus, string, bool) {
	s.gitHeadCacheMu.Lock()
	entry, ok := s.gitHeadCache[cwd]
	s.gitHeadCacheMu.Unlock()
	if !ok {
		return domain.GitStatus{}, "", false
	}
	if entry.validOnDisk() {
		return entry.status, entry.gitDir, true
	}
	s.gitHeadCacheMu.Lock()
	delete(s.gitHeadCache, cwd)
	s.gitHeadCacheMu.Unlock()
	return domain.GitStatus{}, "", false
}

func (s *Server) storeGitHeadCache(cwd string, status domain.GitStatus, gitDir string) {
	entry, ok := captureGitHeadCache(cwd, status, gitDir)
	if !ok {
		return
	}
	s.gitHeadCacheMu.Lock()
	if s.gitHeadCache == nil {
		s.gitHeadCache = make(map[string]gitHeadCacheEntry, 8)
	} else if len(s.gitHeadCache) >= 64 {
		clear(s.gitHeadCache)
	}
	s.gitHeadCache[cwd] = entry
	s.gitHeadCacheMu.Unlock()
}

func needsGitContextDetection(status domain.GitStatus, rebaseBranch, observedDir string, sessions []domain.Session) bool {
	for _, session := range sessions {
		if session.GitBranch == "" && session.GitHead == "" {
			if session.ContextChanged || session.Context.CWD != observedDir || firstImportedExecution(session) {
				continue
			}
			return true
		}
		if session.Context.Repository != "" {
			if session.Context.Repository != status.Checkout {
				continue
			}
		} else if session.Context.CWD != observedDir {
			continue
		}
		if session.GitBranch != "" {
			matches := status.Branch == session.GitBranch || (status.Branch == "" && rebaseBranch == session.GitBranch)
			if session.ContextChanged == matches {
				return true
			}
			continue
		}
		exactMatch := status.Branch == "" && status.Head == session.GitHead
		if session.ContextChanged == exactMatch {
			return true
		}
	}
	return false
}

func (s *Server) checkGitContexts() error {
	snapshot, err := s.store.Snapshot()
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, session := range snapshot.Sessions {
		if session.GitBranch == "" && session.GitHead == "" {
			continue
		}
		key := session.Context.Repository
		if key == "" {
			key = session.Context.CWD
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		cwd := session.Context.CWD
		status, gitDir, ok := s.cachedGitHeadWithDir(cwd)
		if !ok {
			var e error
			status, gitDir, e = readGitStatusWithDir(s.ctx, cwd, false)
			if e != nil {
				continue
			}
			if status.Applicable && gitDir != "" {
				s.storeGitHeadCache(cwd, status, gitDir)
			}
		}
		rebaseBranch := ""
		if status.Applicable && status.Branch == "" {
			rebaseBranch = gitRebaseBranch(gitDir)
		}
		if !status.Applicable || !needsGitContextDetection(status, rebaseBranch, cwd, snapshot.Sessions) {
			continue
		}
		s.dispatchMu.Lock()
		err = s.detectGitContext(status, gitDir, cwd, snapshot.Sessions)
		s.dispatchMu.Unlock()
		if err != nil {
			return err
		}
	}
	return nil
}
func (s *Server) monitorGit() {
	defer s.wg.Done()
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-ticker.C:
			_ = s.checkGitContexts()
		}
	}
}
