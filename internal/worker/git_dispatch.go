package worker

import (
	"context"
	"shioji/internal/domain"
)

// These helpers require dispatchMu. The caller keeps checkout ownership while
// native Git waits, then revalidates its captured admission before committing.
func (s *Server) queryGitOutsideDispatch(ctx context.Context, dir string) (out domain.GitStatus, err error) {
	return s.readGitOutsideDispatch(ctx, dir, true)
}
func (s *Server) queryGitOutsideDispatchWithDir(ctx context.Context, dir string) (out domain.GitStatus, gitDir string, err error) {
	return s.readGitOutsideDispatchWithDir(ctx, dir, true)
}
func (s *Server) readGitOutsideDispatch(ctx context.Context, dir string, detailed bool) (out domain.GitStatus, err error) {
	out, _, err = s.readGitOutsideDispatchWithDir(ctx, dir, detailed)
	return out, err
}
func (s *Server) readGitOutsideDispatchWithDir(ctx context.Context, dir string, detailed bool) (out domain.GitStatus, gitDir string, err error) {
	s.dispatchMu.Unlock()
	defer s.dispatchMu.Lock()
	return readGitStatusWithDir(ctx, dir, detailed)
}
func (s *Server) gitRunOutsideDispatch(ctx context.Context, dir string, args ...string) (string, error) {
	s.dispatchMu.Unlock()
	defer s.dispatchMu.Lock()
	return gitRun(ctx, dir, args...)
}
func (s *Server) isGitAncestorOutsideDispatch(ctx context.Context, checkout, ancestor, descendant string) bool {
	s.dispatchMu.Unlock()
	defer s.dispatchMu.Lock()
	_, err := gitRun(ctx, checkout, "merge-base", "--is-ancestor", ancestor, descendant)
	return err == nil
}

// All keys are acquired together under dispatchMu. Never wait while retaining
// one key: a worktree and its shared Git directory must not deadlock each other.
func (s *Server) beginGitTransition(checkout, common string, others ...string) (func(), error) {
	keys := append([]string{checkout}, others...)
	if common != "" && common != checkout {
		keys = append(keys, common)
	}
	for {
		busy := ""
		for _, key := range keys {
			if s.worktreeTransitions[key] != nil {
				busy = key
				break
			}
		}
		if busy == "" {
			break
		}
		if err := s.waitWorktreeTransition(busy); err != nil {
			return nil, err
		}
	}
	var releases []func()
	for _, key := range keys {
		releases = append(releases, s.beginWorktreeTransition(key))
	}
	return func() {
		for i := len(releases) - 1; i >= 0; i-- {
			releases[i]()
		}
	}, nil
}

// One native probe per distinct directory within this pass. Never reuse a
// result across observations, guards or a switch, even on the same branch.
func (s *Server) checkoutMatcher(checkout string) func(string) bool {
	seen := make(map[string]bool)
	return func(cwd string) bool {
		if match, ok := seen[cwd]; ok {
			return match
		}
		s.dispatchMu.Unlock()
		defer s.dispatchMu.Lock()
		match := sameCheckout(s.ctx, cwd, checkout)
		seen[cwd] = match
		return match
	}
}
