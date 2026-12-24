//go:build (darwin && !ios) || (linux && !android)

package managedexec

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"
)

func stoppedHistory(t testing.TB, m *Manager, id string, n int) *Scope {
	t.Helper()
	s, err := m.Begin(id)
	if err != nil {
		t.Fatal(err)
	}
	st, err := s.load()
	if err != nil {
		t.Fatal(err)
	}
	for i := range n {
		key := fmt.Sprint(i)
		st.Launches[key] = true
		data, _ := json.Marshal(Ticket{ID: key, State: LaunchStopped})
		if err := os.WriteFile(s.launchPath(key), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	st.fence()
	if err := s.writeState(st); err != nil {
		t.Fatal(err)
	}
	return s
}
func TestClosedScopeReuse(t *testing.T) {
	dir := t.TempDir()
	m, _ := New(dir, "")
	s := stoppedHistory(t, m, "session", 4)
	if err := s.Terminate(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	before, _ := os.Stat(s.Directory + "/scope.json")
	m, _ = New(dir, "")
	s, err := m.Existing("session")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	if m.TicketReads() != 0 {
		t.Error("reopened stopped tickets", m.TicketReads())
	}
	after, _ := os.Stat(s.Directory + "/scope.json")
	if !os.SameFile(before, after) {
		t.Error("recovery rewrote a verified closed scope")
	}
	if err := os.Remove(s.launchPath("2")); err != nil {
		t.Fatal(err)
	}
	if s.Terminate(t.Context(), true) == nil {
		t.Fatal("missing acknowledged launch accepted")
	}
}
func BenchmarkRetireClosedHistory(b *testing.B) {
	for _, n := range []int{3110, 6000} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			m, _ := New(b.TempDir(), "")
			scopes := make([]*Scope, 60)
			for i := range scopes {
				scopes[i] = stoppedHistory(b, m, fmt.Sprint(i), (n+i)/60)
			}
			b.ResetTimer()
			for range b.N {
				start := time.Now()
				results := make(chan error, len(scopes))
				for _, s := range scopes {
					go func() { results <- s.Terminate(context.Background(), true) }()
				}
				for range scopes {
					if err := <-results; err != nil {
						b.Fatal(err)
					}
				}
				mid := time.Now()
				for _, s := range scopes {
					if err := s.Stop(context.Background()); err != nil {
						b.Fatal(err)
					}
				}
				b.Log("retire", mid.Sub(start), "recover", time.Since(mid))
			}
		})
	}
}
