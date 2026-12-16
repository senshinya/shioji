//go:build darwin && !ios

package chromium

import (
	"os"
	"path/filepath"
	"testing"
)

func TestInstallSwitchAndRemoveWithoutUpdatingApp(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	root, err := Directory()
	if err != nil || !filepath.IsLocal(mustRel(t, home, root)) {
		t.Fatal(root, err)
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	install := func(version string) {
		dir := filepath.Join(t.TempDir(), BundleName)
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := Activate(root, dir, version); err != nil {
			t.Fatal(err)
		}
		if got, err := selected(root); got != version || err != nil {
			t.Fatal(got, err)
		}
	}
	const first = "156.0.8078.149"
	const next = "157.0.0.1"
	install(first)
	old := filepath.Join(root, first)
	lock := lockVersion(old, false)
	if lock == nil {
		t.Fatal("no version lock")
	}
	install(next)
	prune(root, next)
	if _, err := os.Stat(old); err != nil {
		t.Fatal(err)
	}
	lock.Close()
	prune(root, next)
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatal("old version retained")
	}
	if err := Uninstall(); err != nil {
		t.Fatal(err)
	}
	if v, err := selected(root); v != "" || err != nil {
		t.Fatal(v, err)
	}
	prune(root, "")
	if entries, _ := os.ReadDir(root); len(entries) != 0 {
		t.Fatal(entries)
	}
}
func mustRel(t *testing.T, base, path string) string {
	t.Helper()
	s, err := filepath.Rel(base, path)
	if err != nil {
		t.Fatal(err)
	}
	return s
}
