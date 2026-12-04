package worker

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"shioji/internal/domain"
	"shioji/internal/protocol"
	"shioji/internal/store"
)

const (
	worktreeConfigRelPath   = ".shioji/worktree.json"
	maxWorktreeConfigBytes  = 64 << 10
	worktreeHookTimeout     = 120 * time.Second
	worktreePrewarmTimeout  = 45 * time.Second
	defaultWorktreeIdleDays = 7
)

var defaultPrewarmDirs = []string{
	"node_modules",
	".venv",
	"venv",
	"Pods",
	".pnpm-store",
	"vendor",
}

type worktreeScriptFile struct {
	Prewarm   []string `json:"prewarm,omitempty"`
	OnCreate  []string `json:"onCreate,omitempty"`
	OnCleanup []string `json:"onCleanup,omitempty"`
}

type loadedWorktreeScript struct {
	Exists     bool
	ConfigPath string
	SHA256     string
	ParseError string
	Config     worktreeScriptFile
}

func readWorktreeScriptConfig(repoRoot string) loadedWorktreeScript {
	var out loadedWorktreeScript
	repoRoot = strings.TrimSpace(repoRoot)
	if repoRoot == "" {
		return out
	}
	cfgPath := filepath.Join(repoRoot, filepath.FromSlash(worktreeConfigRelPath))
	out.ConfigPath = cfgPath
	f, err := os.Open(cfgPath)
	if err != nil {
		return out
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxWorktreeConfigBytes+1))
	if err != nil {
		out.Exists = true
		out.ParseError = err.Error()
		return out
	}
	out.Exists = true
	if len(raw) > maxWorktreeConfigBytes {
		out.ParseError = ".shioji/worktree.json 超过 64 KB 限制"
		return out
	}
	sum := sha256.Sum256(raw)
	out.SHA256 = hex.EncodeToString(sum[:])
	if err := json.Unmarshal(raw, &out.Config); err != nil {
		out.ParseError = "JSON 解析失败：" + err.Error()
		return out
	}
	return out
}

func isWorktreeScriptTrusted(ws domain.Workspace, loaded loadedWorktreeScript) bool {
	if !loaded.Exists || loaded.ParseError != "" || loaded.SHA256 == "" {
		return false
	}
	if ws.Worktree == nil || strings.TrimSpace(ws.Worktree.TrustedScriptHash) == "" {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(ws.Worktree.TrustedScriptHash), loaded.SHA256)
}

func sanitizeRelativeSubpath(repoRoot, rel string) (string, string, bool) {
	rel = strings.TrimSpace(rel)
	if rel == "" || filepath.IsAbs(rel) {
		return "", "", false
	}
	cleaned := filepath.Clean(rel)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) {
		return "", "", false
	}
	src := filepath.Join(repoRoot, cleaned)
	info, err := os.Lstat(src)
	if err != nil || info.Mode()&os.ModeSymlink != 0 {
		return "", "", false
	}
	resolvedRoot, err := filepath.EvalSymlinks(repoRoot)
	if err != nil {
		return "", "", false
	}
	resolvedSrc, err := filepath.EvalSymlinks(src)
	if err != nil || !store.WorktreeContains(resolvedRoot, resolvedSrc) {
		return "", "", false
	}
	return cleaned, src, true
}

// prewarmWorktreeDeps clones dependency caches from sourceRepoRoot into a newly
// created worktree using macOS APFS Copy-on-Write (`cp -cR`), avoiding slow
// full copies or duplicate disk usage.
func prewarmWorktreeDeps(ctx context.Context, sourceRepoRoot, destWorktreeRoot string, extraPaths []string) []string {
	if runtime.GOOS != "darwin" {
		return nil
	}
	candidates := append([]string(nil), extraPaths...)
	if len(candidates) == 0 {
		candidates = append(candidates, defaultPrewarmDirs...)
	}
	seen := map[string]bool{}
	var cloned []string
	for _, rel := range candidates {
		cleaned, src, ok := sanitizeRelativeSubpath(sourceRepoRoot, rel)
		if !ok || seen[cleaned] {
			continue
		}
		seen[cleaned] = true
		dst := filepath.Join(destWorktreeRoot, cleaned)
		if _, err := os.Lstat(dst); err == nil {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			continue
		}
		cctx, cancel := context.WithTimeout(ctx, worktreePrewarmTimeout)
		// APFS clonefile CoW copy; fails fast on non-APFS or cross-device without slow fallback.
		cmd := exec.CommandContext(cctx, "/bin/cp", "-cR", src, dst)
		err := cmd.Run()
		cancel()
		if err != nil {
			_ = os.RemoveAll(dst)
			continue
		}
		cloned = append(cloned, cleaned)
	}
	return cloned
}

// runTrustedWorktreeHook executes `.shioji/worktree.json` lifecycle commands
// strictly AFTER confirming the file's current SHA256 matches the workspace's
// explicitly user-approved TrustedScriptHash.
func runTrustedWorktreeHook(ctx context.Context, ws domain.Workspace, sourceRepoRoot, worktreePath, branch, phase string) error {
	loaded := readWorktreeScriptConfig(sourceRepoRoot)
	if !isWorktreeScriptTrusted(ws, loaded) {
		return nil
	}
	var cmds []string
	switch phase {
	case "onCreate":
		cmds = loaded.Config.OnCreate
	case "onCleanup":
		cmds = loaded.Config.OnCleanup
	default:
		return nil
	}
	if len(cmds) == 0 {
		return nil
	}
	env := append(os.Environ(),
		"SHIOJI_WORKTREE_PATH="+worktreePath,
		"SHIOJI_WORKTREE_BRANCH="+branch,
		"SHIOJI_SOURCE_REPO="+sourceRepoRoot,
	)
	for _, rawCmd := range cmds {
		rawCmd = strings.TrimSpace(rawCmd)
		if rawCmd == "" {
			continue
		}
		cctx, cancel := context.WithTimeout(ctx, worktreeHookTimeout)
		cmd := exec.CommandContext(cctx, "/bin/sh", "-lc", rawCmd)
		cmd.Dir = worktreePath
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		cancel()
		if err != nil {
			return fmt.Errorf("worktree %s 脚本执行失败（%s）：%w: %s", phase, rawCmd, err, strings.TrimSpace(string(out)))
		}
	}
	return nil
}

// runPostCreateWorktreeAutomation runs APFS CoW dependency pre-warming and any
// explicitly trusted `.shioji/worktree.json` onCreate scripts outside dispatchMu.
func (s *Server) runPostCreateWorktreeAutomation(ws domain.Workspace, sourceRepoRoot, worktreePath, branch string) {
	var extraPaths []string
	prewarm := false
	if ws.Worktree != nil {
		prewarm = ws.Worktree.PrewarmEnabled
		extraPaths = append(extraPaths, ws.Worktree.PrewarmPaths...)
	}
	loaded := readWorktreeScriptConfig(sourceRepoRoot)
	if isWorktreeScriptTrusted(ws, loaded) && len(loaded.Config.Prewarm) > 0 {
		prewarm = true
		extraPaths = append(extraPaths, loaded.Config.Prewarm...)
	}
	if prewarm {
		_ = prewarmWorktreeDeps(s.ctx, sourceRepoRoot, worktreePath, extraPaths)
	}
	if err := runTrustedWorktreeHook(s.ctx, ws, sourceRepoRoot, worktreePath, branch, "onCreate"); err != nil {
		fmt.Fprintf(os.Stderr, "shioji: %v\n", err)
	}
}

func (s *Server) workspaceRepoRoot(ws domain.Workspace) (string, string) {
	if len(ws.Folders) == 0 {
		return "", ""
	}
	st, err := queryGit(s.ctx, ws.Folders[0])
	if err != nil || st.Checkout == "" {
		return ws.Folders[0], ""
	}
	return st.Checkout, st.CommonDir
}

func (s *Server) isBranchMerged(ctx context.Context, repoDir, branch, base string) bool {
	branch = strings.TrimSpace(branch)
	if branch == "" || repoDir == "" {
		return false
	}
	bases := []string{}
	if strings.TrimSpace(base) != "" && base != branch {
		bases = append(bases, strings.TrimSpace(base))
	}
	bases = append(bases, "HEAD", "main", "master")
	for _, b := range bases {
		if b == branch {
			continue
		}
		if _, err := gitRun(ctx, repoDir, "rev-parse", "--verify", b); err != nil {
			continue
		}
		if _, err := gitRun(ctx, repoDir, "merge-base", "--is-ancestor", branch, b); err == nil {
			return true
		}
	}
	return false
}

// evaluateWorkspaceWorktrees checks all worker-owned worktrees belonging to ws
// against the 3 safety guards:
//   Guard 1: Inactive (no active session/runtime/pending request/background work, plus idle >= minIdleDays)
//   Guard 2: Clean working tree (no staged, unstaged, or untracked changes)
//   Guard 3: Branch merged into base (when requireMerged is true)
func (s *Server) evaluateWorkspaceWorktrees(ws domain.Workspace, minIdleDays int, requireMerged bool, now time.Time) ([]protocol.WorktreeCleanupCandidate, []store.OwnedWorktree, error) {
	repoRoot, commonDir := s.workspaceRepoRoot(ws)
	if commonDir == "" {
		return nil, nil, nil
	}
	records, err := s.store.OwnedWorktrees()
	if err != nil {
		return nil, nil, err
	}
	snapshot, err := s.store.Snapshot()
	if err != nil {
		return nil, nil, err
	}
	var candidates []protocol.WorktreeCleanupCandidate
	var matchedRecords []store.OwnedWorktree
	for _, w := range records {
		if w.Removed || w.CommonDir != commonDir {
			continue
		}
		if _, err := os.Lstat(w.Path); err != nil {
			continue
		}
		if err := s.ownedWorktreePath(w); err != nil {
			continue
		}
		cand := protocol.WorktreeCleanupCandidate{
			Path:   w.Path,
			Branch: w.Branch,
			Base:   w.CreationBase,
		}
		// Guard 1: Check active sessions / runtimes / pending requests / works / inactivity.
		active := false
		var lastActivity time.Time
		if info, err := os.Stat(w.Path); err == nil {
			lastActivity = info.ModTime()
		}
		for _, sess := range snapshot.Sessions {
			if !store.WorktreeSession(w, sess) {
				continue
			}
			if sess.ForkActivityAt != nil && sess.ForkActivityAt.After(lastActivity) {
				lastActivity = *sess.ForkActivityAt
			}
			if sess.Archived {
				continue
			}
			if !sess.Status.CanSubmit() || sess.Status == domain.ExecutionUnknown || sess.ExecutionGuard != "" {
				active = true
			}
			if s.sessionTransitions[sess.ID] != nil {
				active = true
			}
			if r := s.currentRuntime(sess.ID); r != nil && !r.Stopped() {
				active = true
			}
			if scope, e := s.executions.Existing(sess.ID); e == nil && scope != nil {
				if scope.VerifyStopped() != nil {
					active = true
				}
			}
			if detail, e := s.store.Session(sess.ID, 0, 1); e == nil {
				for _, req := range detail.Requests {
					if req.State == "pending" || req.State == "submitting" {
						active = true
					}
				}
				for _, wk := range detail.Works {
					if !wk.Retired && (wk.State == "running" || wk.State == "starting" || wk.State == "waiting" || wk.State == "unknown") {
						active = true
					}
				}
			}
		}
		if !lastActivity.IsZero() && now.After(lastActivity) {
			cand.IdleDays = int(now.Sub(lastActivity).Hours() / 24)
		}
		cand.Active = active

		// Guard 2: Clean working tree.
		st, gErr := queryGit(s.ctx, w.Path)
		if gErr == nil && st.Checkout != "" {
			cand.Clean = !st.Dirty
			if st.Branch != "" {
				cand.Branch = st.Branch
			}
		}
		// Guard 3: Branch merged into base.
		if cand.Branch != "" {
			cand.Merged = s.isBranchMerged(s.ctx, repoRoot, cand.Branch, w.CreationBase)
		}

		switch {
		case cand.Active:
			cand.SkipReason = "存在活跃会话或后台任务"
		case minIdleDays > 0 && cand.IdleDays < minIdleDays:
			cand.SkipReason = fmt.Sprintf("闲置 %d 天（未满 %d 天）", cand.IdleDays, minIdleDays)
		case !cand.Clean:
			cand.SkipReason = "工作区有未提交改动或未跟踪文件"
		case requireMerged && !cand.Merged:
			cand.SkipReason = "分支尚未合并到基准分支"
		default:
			cand.Eligible = true
		}
		candidates = append(candidates, cand)
		matchedRecords = append(matchedRecords, w)
	}
	return candidates, matchedRecords, nil
}

func (s *Server) worktreeStatus(workspaceID string) (protocol.WorktreeStatusResult, error) {
	var out protocol.WorktreeStatusResult
	ws, err := s.store.Workspace(workspaceID)
	if err != nil {
		return out, err
	}
	repoRoot, _ := s.workspaceRepoRoot(ws)
	loaded := readWorktreeScriptConfig(repoRoot)
	out.Exists = loaded.Exists
	out.ConfigPath = loaded.ConfigPath
	out.SHA256 = loaded.SHA256
	out.ParseError = loaded.ParseError
	out.Trusted = isWorktreeScriptTrusted(ws, loaded)
	out.Prewarm = loaded.Config.Prewarm
	out.OnCreate = loaded.Config.OnCreate
	out.OnCleanup = loaded.Config.OnCleanup
	if ws.Worktree != nil {
		out.TrustedScriptHash = ws.Worktree.TrustedScriptHash
	}
	reqMerged := true
	if ws.Worktree != nil {
		reqMerged = ws.Worktree.RequireMerged
	}
	s.dispatchMu.Lock()
	candidates, _, err := s.evaluateWorkspaceWorktrees(ws, 0, reqMerged, time.Now())
	s.dispatchMu.Unlock()
	if err != nil {
		return out, err
	}
	out.Candidates = candidates
	for _, c := range candidates {
		if c.Eligible {
			out.EligibleCount++
		}
	}
	return out, nil
}

func (s *Server) setWorktreeTrust(in protocol.WorktreeTrustRequest) (domain.Workspace, error) {
	ws, err := s.store.Workspace(in.WorkspaceID)
	if err != nil {
		return ws, err
	}
	if in.Revoke {
		return s.store.SetWorkspaceWorktreeTrust(ws.ID, "")
	}
	repoRoot, _ := s.workspaceRepoRoot(ws)
	loaded := readWorktreeScriptConfig(repoRoot)
	if !loaded.Exists {
		return ws, errors.New("当前仓库不存在 .shioji/worktree.json")
	}
	if loaded.ParseError != "" {
		return ws, errors.New(loaded.ParseError)
	}
	if strings.TrimSpace(in.SHA256) == "" || !strings.EqualFold(strings.TrimSpace(in.SHA256), loaded.SHA256) {
		return ws, errors.New(".shioji/worktree.json 内容已变更，请刷新后重新核对并信任")
	}
	return s.store.SetWorkspaceWorktreeTrust(ws.ID, loaded.SHA256)
}

func (s *Server) removeCleanOwnedWorktree(ws domain.Workspace, repoRoot string, w store.OwnedWorktree) error {
	// Re-verify working tree is still completely clean immediately prior to removal.
	st, err := queryGit(s.ctx, w.Path)
	if err != nil {
		return err
	}
	if st.Dirty {
		return errors.New("工作区已变脏，取消清理")
	}
	_ = runTrustedWorktreeHook(s.ctx, ws, repoRoot, w.Path, w.Branch, "onCleanup")
	if _, err := gitRun(s.ctx, repoRoot, "worktree", "remove", w.Path); err != nil {
		return err
	}
	w.Removed = true
	return s.store.SaveOwnedWorktree(w)
}

func (s *Server) runWorktreeCleanup(in protocol.WorktreeCleanupRequest) (protocol.WorktreeCleanupResult, error) {
	var out protocol.WorktreeCleanupResult
	ws, err := s.store.Workspace(in.WorkspaceID)
	if err != nil {
		return out, err
	}
	repoRoot, _ := s.workspaceRepoRoot(ws)
	reqMerged := true
	if ws.Worktree != nil {
		reqMerged = ws.Worktree.RequireMerged
	}
	if in.RequireMerged != nil {
		reqMerged = *in.RequireMerged
	}

	s.dispatchMu.Lock()
	candidates, records, err := s.evaluateWorkspaceWorktrees(ws, 0, reqMerged, time.Now())
	if err != nil {
		s.dispatchMu.Unlock()
		return out, err
	}
	defer s.dispatchMu.Unlock()

	filter := len(in.Paths) > 0
	for i, cand := range candidates {
		if filter && !slices.Contains(in.Paths, cand.Path) {
			continue
		}
		if !cand.Eligible {
			out.Skipped = append(out.Skipped, cand)
			continue
		}
		if in.DryRun {
			out.Removed = append(out.Removed, cand.Path)
			continue
		}
		w := records[i]
		if s.worktreeTransitions[w.Path] != nil || s.worktreeTransitions[w.CommonDir] != nil {
			cand.Eligible = false
			cand.SkipReason = "正在执行其他 Git 变更"
			out.Skipped = append(out.Skipped, cand)
			continue
		}
		release, e := s.beginGitTransition(w.Path, w.CommonDir)
		if e != nil {
			out.Errors = append(out.Errors, e.Error())
			continue
		}
		s.dispatchMu.Unlock()
		rmErr := s.removeCleanOwnedWorktree(ws, repoRoot, w)
		s.dispatchMu.Lock()
		release()
		if rmErr != nil {
			out.Errors = append(out.Errors, fmt.Sprintf("%s: %v", filepath.Base(w.Path), rmErr))
			continue
		}
		out.Removed = append(out.Removed, w.Path)
	}
	return out, nil
}

// autoCleanIdleWorktrees runs during the periodic worktree GC sweep for any
// workspace that explicitly enabled Worktree.AutoCleanup, enforcing all 3 guards.
func (s *Server) autoCleanIdleWorktrees(now time.Time) error {
	snapshot, err := s.store.Snapshot()
	if err != nil {
		return err
	}
	var result error
	for _, ws := range snapshot.Workspaces {
		if ws.Archived || ws.Worktree == nil || !ws.Worktree.AutoCleanup {
			continue
		}
		idleDays := ws.Worktree.IdleDays
		if idleDays <= 0 {
			idleDays = defaultWorktreeIdleDays
		}
		repoRoot, _ := s.workspaceRepoRoot(ws)
		candidates, records, err := s.evaluateWorkspaceWorktrees(ws, idleDays, ws.Worktree.RequireMerged, now)
		if err != nil {
			result = errors.Join(result, err)
			continue
		}
		for i, cand := range candidates {
			if !cand.Eligible {
				continue
			}
			w := records[i]
			if s.worktreeTransitions[w.Path] != nil || s.worktreeTransitions[w.CommonDir] != nil {
				continue
			}
			release, e := s.beginGitTransition(w.Path, w.CommonDir)
			if e != nil {
				result = errors.Join(result, e)
				continue
			}
			s.dispatchMu.Unlock()
			rmErr := s.removeCleanOwnedWorktree(ws, repoRoot, w)
			s.dispatchMu.Lock()
			release()
			if rmErr != nil {
				result = errors.Join(result, rmErr)
			}
		}
	}
	return result
}
