package testutil

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
)

// RequireNode locates an installed Node runtime for integration fixtures in
// non-interactive test shells. It never installs or invokes a version manager.
func RequireNode(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("node"); err == nil {
		return
	}
	root := os.Getenv("NVM_DIR")
	if root == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			t.Skip("Node.js required")
		}
		root = filepath.Join(home, ".nvm")
	}
	bins, _ := filepath.Glob(filepath.Join(root, "versions", "node", "v*", "bin"))
	slices.Reverse(bins)
	for _, bin := range bins {
		if !filepath.IsAbs(bin) {
			continue
		}
		if _, err := exec.LookPath(filepath.Join(bin, "node")); err == nil {
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			return
		}
	}
	t.Skip("Node.js is required for plugin process integration tests")
}
