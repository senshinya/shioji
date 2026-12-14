package updater

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/internal/wait"
)

func stagedUpdater(t *testing.T, feed func(context.Context) (*release, error)) (*updater, *session) {
	t.Helper()
	oldEnabled, oldCheck := enabled, check
	enabled, check = func() bool { return true }, feed
	t.Cleanup(func() { enabled, check = oldEnabled, oldCheck })

	opened := make(chan *session, 1)
	u := newUpdater(Options{Language: "zh-Hans"}, func(s *session) { opened <- s })
	u.loadOnce.Do(func() {})
	u.file = filepath.Join(t.TempDir(), stateFile)
	u.installed = &release{version: "1.9.0"}
	u.available = u.installed.version
	done := make(chan struct{})
	go func() {
		defer close(done)
		u.begin(true)
	}()
	s := wait.For(t, "manual check window", opened)
	t.Cleanup(func() {
		s.cancel()
		wait.For(t, "update session to end", done)
	})
	return u, s
}

func nextOffer(t *testing.T, s *session, after int) view {
	t.Helper()
	for {
		v, changed := s.Current()
		if v.Prompt > after && !v.Bar {
			return v
		}
		wait.For(t, "update prompt", changed)
	}
}

func TestManualCheckSupersedesStagedUpdate(t *testing.T) {
	for name, open := range map[string]bool{"after later": false, "ready window open": true} {
		t.Run(name, func(t *testing.T) {
			installs := 0
			newer := &release{version: "1.10.0", notes: "new release", install: func(context.Context, func(int64, int64)) error {
				installs++
				return nil
			}}
			first := true
			u, s := stagedUpdater(t, func(context.Context) (*release, error) {
				if open && first {
					first = false
					return &release{version: "1.9.0"}, nil
				}
				return newer, nil
			})
			v := nextOffer(t, s, 0)
			if open {
				if !strings.Contains(v.Message, "1.9.0") {
					t.Fatal("expected original relaunch offer", v)
				}
				u.begin(true)
				s.Respond(v.Prompt, actionLater, false) // stale click
				v = nextOffer(t, s, v.Prompt)
			}
			if v.NotesMarkdown != newer.notes || u.installed.version != "1.9.0" || installs != 0 {
				t.Fatal("expected newer release before replacing staged update", v)
			}
			s.Respond(v.Prompt, actionInstall, false)
			v = nextOffer(t, s, v.Prompt)
			if !strings.Contains(v.Message, newer.version) || u.installed != newer || installs != 1 {
				t.Fatal("expected relaunch into newer release", v)
			}
		})
	}
}

func TestManualCheckKeepsStagedUpdate(t *testing.T) {
	for _, tc := range []struct {
		name  string
		found *release
		err   error
	}{
		{"same", &release{version: "1.9.0"}, nil},
		{"older", &release{version: "1.8.0"}, nil},
		{"empty", nil, nil},
		{"offline", nil, errors.New("offline")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			u, s := stagedUpdater(t, func(context.Context) (*release, error) {
				calls++
				return tc.found, tc.err
			})
			v := nextOffer(t, s, 0)
			if (tc.err != nil) != (v.Detail != "") {
				t.Fatal("expected a warning only for a failed check", v)
			}
			if calls != 1 || !strings.Contains(v.Message, "1.9.0") || v.Checkbox || u.available != "1.9.0" {
				t.Fatal("expected one check and the original relaunch offer", calls, v)
			}
		})
	}
}

func TestFailedReplacementKeepsStagedUpdate(t *testing.T) {
	newer := &release{version: "1.10.0", install: func(context.Context, func(int64, int64)) error {
		return errors.New("invalid download")
	}}
	u, s := stagedUpdater(t, func(context.Context) (*release, error) { return newer, nil })
	v := nextOffer(t, s, 0)
	if !v.Checkbox {
		t.Fatal("expected download offer", v)
	}
	s.Respond(v.Prompt, actionInstall, false)
	v = nextOffer(t, s, v.Prompt)
	if v.Detail != "invalid download" || u.installed.version != "1.9.0" {
		t.Fatal("failed download displaced the staged update", v)
	}
}
