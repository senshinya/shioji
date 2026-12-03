package harness

import (
	"os"
	"path/filepath"
	"strings"
)

// SyncSharedConfigLinks links selected user-level configuration files and
// directories from sourceDir (for example ~/.claude or ~/.gemini) into an
// isolated profile directory so accounts remain separated while user rules,
// skills, hooks, and MCP configurations are shared.
//
// Existing non-empty files or directories owned by the profile are preserved.
// Empty placeholder files (0 bytes) or empty directories created by a prior
// CLI launch are replaced with symlinks, matching t3code's profile linking rules.
// Dangling symlinks whose source target no longer exists are removed so the
// harness can recreate directories cleanly.
func SyncSharedConfigLinks(profileDir, sourceDir string, relativePaths []string) {
	if !canLinkSharedRoot(profileDir, sourceDir) {
		return
	}
	cleanSource := filepath.Clean(sourceDir)
	for _, rel := range relativePaths {
		if rel == "" || filepath.IsAbs(rel) {
			continue
		}
		cleanRel := filepath.Clean(rel)
		if cleanRel == "." || cleanRel == ".." || strings.HasPrefix(cleanRel, ".."+string(filepath.Separator)) {
			continue
		}
		syncOneSharedLink(filepath.Join(profileDir, cleanRel), filepath.Join(cleanSource, cleanRel), cleanSource)
	}
}

// SyncSharedDirectory mirrors all non-private top-level entries from sourceDir
// into profileDir via symlinks (shadow-home style, aligned with t3code's
// CodexHomeLayout). Entries for which isExcluded(name) returns true are kept
// strictly private to profileDir.
func SyncSharedDirectory(profileDir, sourceDir string, isExcluded func(name string) bool) {
	if !canLinkSharedRoot(profileDir, sourceDir) {
		return
	}
	cleanSource := filepath.Clean(sourceDir)

	// Clean up stale or now-excluded symlinks in profileDir that point into sourceDir.
	if existing, err := os.ReadDir(profileDir); err == nil {
		for _, entry := range existing {
			name := entry.Name()
			if entry.Type()&os.ModeSymlink == 0 {
				continue
			}
			link := filepath.Join(profileDir, name)
			target, ok := resolveSymlinkTarget(link)
			if !ok || !pathInsideOrEqual(cleanSource, target) {
				continue
			}
			if isExcluded != nil && isExcluded(name) {
				_ = os.Remove(link)
				continue
			}
			if _, err := os.Stat(target); err != nil {
				_ = os.Remove(link)
			}
		}
	}

	entries, err := os.ReadDir(cleanSource)
	if err != nil {
		return
	}
	var names []string
	for _, entry := range entries {
		name := entry.Name()
		if isExcluded != nil && isExcluded(name) {
			continue
		}
		names = append(names, name)
	}
	SyncSharedConfigLinks(profileDir, cleanSource, names)
}

func canLinkSharedRoot(profileDir, sourceDir string) bool {
	if !filepath.IsAbs(profileDir) || !filepath.IsAbs(sourceDir) {
		return false
	}
	cleanProfile := filepath.Clean(profileDir)
	cleanSource := filepath.Clean(sourceDir)
	if cleanProfile == cleanSource {
		return false
	}
	resolvedProfile := cleanProfile
	if r, err := filepath.EvalSymlinks(cleanProfile); err == nil {
		resolvedProfile = r
	}
	resolvedSource := cleanSource
	if r, err := filepath.EvalSymlinks(cleanSource); err == nil {
		resolvedSource = r
	}
	if resolvedProfile == resolvedSource {
		return false
	}
	// Never create recursive links if one directory contains the other.
	if pathInsideOrEqual(resolvedSource, resolvedProfile) || pathInsideOrEqual(resolvedProfile, resolvedSource) {
		return false
	}
	return true
}

func syncOneSharedLink(link, target, sourceRoot string) {
	if _, err := os.Stat(target); err != nil {
		// Remove dangling symlink pointing into sourceRoot so harness mkdir/write won't fail.
		if existingTarget, ok := resolveSymlinkTarget(link); ok && pathInsideOrEqual(sourceRoot, existingTarget) {
			_ = os.Remove(link)
		}
		return
	}

	info, err := os.Lstat(link)
	if err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			if existingTarget, ok := resolveSymlinkTarget(link); ok {
				if filepath.Clean(existingTarget) == filepath.Clean(target) {
					return
				}
				if !pathInsideOrEqual(sourceRoot, existingTarget) {
					// Preserve user-owned custom symlinks pointing outside sourceRoot.
					return
				}
			}
			if err := os.Remove(link); err != nil {
				return
			}
		} else if info.Mode().IsRegular() && info.Size() == 0 {
			// Replace 0-byte placeholder created by a prior launch without the link.
			if err := os.Remove(link); err != nil {
				return
			}
		} else if info.IsDir() {
			// os.Remove only removes an empty directory; non-empty profile-owned dirs are preserved.
			if err := os.Remove(link); err != nil {
				return
			}
		} else {
			// Preserve non-empty user-owned profile override.
			return
		}
	} else if !os.IsNotExist(err) {
		return
	}

	if err := os.MkdirAll(filepath.Dir(link), 0700); err != nil {
		return
	}
	_ = os.Symlink(target, link)
}

func resolveSymlinkTarget(link string) (string, bool) {
	raw, err := os.Readlink(link)
	if err != nil {
		return "", false
	}
	if !filepath.IsAbs(raw) {
		raw = filepath.Join(filepath.Dir(link), raw)
	}
	return filepath.Clean(raw), true
}

func pathInsideOrEqual(base, target string) bool {
	rel, err := filepath.Rel(base, target)
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}
