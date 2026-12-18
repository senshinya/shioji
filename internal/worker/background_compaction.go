package worker

import (
	"crypto/sha256"
	"fmt"
	"time"

	"shioji/internal/domain"
	"shioji/internal/harness"
)

func (s *Server) setBackgroundCompaction(in domain.BackgroundCompactionChange) (domain.Session, error) {
	s.dispatchMu.Lock()
	defer s.dispatchMu.Unlock()
	if err := s.updateAdmission(); err != nil {
		return domain.Session{}, err
	}
	if in.Enabled {
		r := s.currentRuntime(in.SessionID)
		if r == nil || r.Stopped() {
			session, err := s.store.SessionRecord(in.SessionID)
			if err != nil {
				return domain.Session{}, err
			}
			r = s.catalogRuntime(session.HarnessID)
		}
		if r == nil || r.Stopped() || !r.Readiness().Capabilities.BackgroundCompact {
			return domain.Session{}, harness.Unsupported("background-compaction")
		}
	}
	return s.store.SetBackgroundCompaction(in)
}

// Only live, idle sessions participate. Never start an agent in order to
// compact it, and never resubmit after an uncertain receipt or a failure.
func backgroundDue(session domain.Session, now time.Time) bool {
	u := session.ContextUsage
	if !session.BackgroundCompact || session.Archived || session.ContextChanged || session.ExecutionGuard != "" || session.Status != domain.ExecutionCompleted || session.ThreadID == "" || session.Goal.Active() || session.Lineage.IsDelegated() {
		return false
	}
	if u == nil || u.TurnID == "" || u.LimitTokens == nil || *u.LimitTokens <= 0 || u.UsedTokens == nil || u.UpdatedAt.IsZero() || now.Sub(u.UpdatedAt) < 30*time.Second {
		return false
	}
	if a := session.ContextAction; a != nil && (a.State.Active() || a.State == "unknown" || a.BeforeTurnID == u.TurnID || a.TurnID == u.TurnID) {
		return false
	}
	return float64(*u.UsedTokens) >= 0.85*float64(*u.LimitTokens)
}

func (s *Server) backgroundCompactionLoop() {
	defer s.wg.Done()
	tick := time.NewTicker(15 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case now := <-tick.C:
			s.scanBackgroundCompaction(now)
		}
	}
}

func (s *Server) scanBackgroundCompaction(now time.Time) {
	if s.updating.Load() {
		return
	}
	s.runtimeMu.RLock()
	ids := make([]string, 0, len(s.runtimes))
	for id := range s.runtimes {
		ids = append(ids, id)
	}
	s.runtimeMu.RUnlock()
	for _, id := range ids {
		if s.ctx.Err() != nil {
			return
		}
		session, err := s.store.SessionRecord(id)
		if err != nil || !backgroundDue(session, now) {
			continue
		}
		// A stable per-turn ID also deduplicates across worker restarts.
		key := sha256.Sum256([]byte(id + "\x00" + session.ThreadID + "\x00" + session.ContextUsage.TurnID))
		_, _ = s.compactContext(domain.ContextActionRequest{SessionID: id, Revision: session.Revision, Background: true, OperationID: fmt.Sprintf("idle-compact-%x", key)})
	}
}
