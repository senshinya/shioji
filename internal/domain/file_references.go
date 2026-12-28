package domain

import (
	"path"
	"sort"
	"strings"
)

// WorkspaceFile is a device-owned path under an explicitly accepted root.
// The client returns this identity to that device, never opens it locally.
type WorkspaceFile struct {
	Root string `json:"root"`
	Path string `json:"path"`
}
type FileSearchResult struct {
	Files     []WorkspaceFile `json:"files"`
	Truncated bool            `json:"truncated,omitempty"`
}

// SortWorkspaceFiles ranks matches against slash-separated paths supplied by
// the owning device. The composer uses this order when refining a result.
func SortWorkspaceFiles(candidates []WorkspaceFile, query string) {
	rank := func(name string) int {
		if query == "" {
			return 0
		}
		base := strings.ToLower(path.Base(name))
		if strings.HasPrefix(base, query) {
			return 0
		}
		if strings.Contains(base, query) {
			return 1
		}
		return 2
	}
	sort.Slice(candidates, func(i, j int) bool {
		a, b := candidates[i], candidates[j]
		if ar, br := rank(a.Path), rank(b.Path); ar != br {
			return ar < br
		}
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		return a.Root < b.Root
	})
}
