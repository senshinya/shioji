//go:build (darwin && !ios) || (linux && !android)

package managedexec

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"golang.org/x/sys/unix"
	"maps"
	"os"
	"path/filepath"
	"strings"
)

// The worker is the sole writer. A fenced generation cannot register again.
// Bind the proof to the exact acknowledged set and file identities, including
// in-place edits. Prepared, orphaned, detached and manual records never qualify.
func (s *Scope) closedKey(st scopeState) string {
	if st.Active || st.Maintenance || st.Detached || st.Manual != nil {
		return ""
	}
	dir := filepath.Join(s.Directory, s.Generation, "launches")
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != len(st.Launches) {
		return ""
	}
	h := sha256.New()
	fmt.Fprintf(h, "%s/%s\n", s.Session, s.Generation)
	for _, entry := range entries {
		name := entry.Name()
		id, ok := strings.CutSuffix(name, ".json")
		if !ok || !st.Launches[id] {
			return ""
		}
		var info unix.Stat_t
		if unix.Lstat(filepath.Join(dir, name), &info) != nil || info.Mode&unix.S_IFMT != unix.S_IFREG {
			return ""
		}
		fmt.Fprintf(h, "%q:%d:%d:%d:%v\n", id, info.Dev, info.Ino, info.Size, info.Ctim)
	}
	return fmt.Sprintf("v1:%x", h.Sum(nil))
}

func (s *Scope) hasLive() bool {
	for _, l := range s.manager.live {
		if l.scope.Generation == s.Generation && l.scope.Session == s.Session {
			return true
		}
	}
	return false
}

// Collect outside the manager lock. Recheck the fence before acting on the
// census. Only registration can add lifetimes and it shares the fence lock.
func (s *Scope) retirementTickets() ([]Ticket, scopeState, error) {
	st, err := s.load()
	if err != nil {
		return nil, st, err
	}
	reused := st.Closed != "" && st.Closed == s.closedKey(st)
	var records []Ticket
	if !reused {
		records, err = s.tickets()
		if err != nil {
			return nil, st, err
		}
	}
	s.manager.mu.Lock()
	defer s.manager.mu.Unlock()
	current, err := s.load()
	if err != nil {
		return nil, st, err
	}
	if st.Active || current.Active {
		return nil, st, errors.New("managed generation changed during retirement")
	}
	// Concurrent cleanup may have completed or detached the same generation.
	// Discard the optimistic census and verify the current records under lock.
	if !maps.Equal(st.Launches, current.Launches) || current.Detached != st.Detached || current.Closed != st.Closed || reused && (s.hasLive() || current.Manual != nil) {
		st = current
		records, err = s.tickets()
		reused = false
	}
	if !reused {
		st.Closed = ""
	}
	return records, st, err
}

// Call only after all captured groups disappeared and stopped tickets were
// persisted. Failure to publish the optional proof leaves full verification.
func (s *Scope) finishRetirement(st scopeState, records []Ticket) error {
	if st.Closed != "" {
		return nil
	}
	key := s.closedKey(st)
	s.manager.mu.Lock()
	defer s.manager.mu.Unlock()
	current, err := s.load()
	if err != nil {
		return err
	}
	if current.Active || !maps.Equal(st.Launches, current.Launches) {
		return errors.New("managed generation reopened during retirement")
	}
	for _, t := range records {
		if l, ok := s.manager.live[t.ID]; ok && l.scope.Generation == s.Generation && l.ticket.Root == t.Root && l.ticket.Anchor == t.Anchor {
			delete(s.manager.live, t.ID)
		}
	}
	if key != "" && current.Manual == nil && !current.Detached && !s.hasLive() {
		current.Closed = key
		_ = s.writeState(current)
	}
	return nil
}
