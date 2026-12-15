package worker

import (
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"

	"shioji/internal/protocol"
)

// A document never acquires the session's general file-link privileges.
// Apply the same rules on resolve and stream, including after a reconnect.
func openPreviewResource(roots []string, sessionRoots int, name string, q protocol.FileResourceQuery) (*os.File, error) {
	entry := q.PreviewEntry
	if !filepath.IsAbs(entry) {
		entry = filepath.Join(roots[0], entry)
	}
	entry = filepath.Clean(entry)
	if ext := strings.ToLower(filepath.Ext(entry)); ext != ".html" && ext != ".htm" {
		return nil, os.ErrPermission
	}
	dir := filepath.Dir(entry)
	rel, err := filepath.Rel(dir, name)
	if err != nil {
		return nil, err
	}
	outside := !filepath.IsLocal(rel)
	if name != entry && ((!q.PreviewReference && outside) || !previewAsset(name, outside)) {
		return nil, os.ErrPermission
	}
	for i, root := range roots {
		resource, err := filepath.Rel(root, name)
		if err != nil || !filepath.IsLocal(resource) || resource == "." {
			continue
		}
		if name != entry {
			// Only explicitly linked media can leave the document tree, and
			// never reach unrelated files via the general temporary roots.
			if outside && i >= sessionRoots {
				return nil, os.ErrPermission
			}
			// A loose HTML file at the workspace or temp root is not an
			// invitation to enumerate its siblings from JavaScript.
			if dir == root && !q.PreviewReference && !strings.HasPrefix(rel, "assets/") && rel != "data.json" {
				return nil, os.ErrPermission
			}
			if hiddenPreviewPath(resource) {
				return nil, os.ErrPermission
			}
		}
		return openPreviewPath(root, resource)
	}
	// Let a session-output adapter enforce its own private directory.
	// Only the entry and its in-tree assets may reach that adapter.
	if !outside && (name == entry || !hiddenPreviewPath(rel)) {
		return nil, nil
	}
	return nil, os.ErrPermission
}

func hiddenPreviewPath(rel string) bool {
	return strings.HasPrefix(rel, ".") || strings.Contains(rel, "/.")
}

func previewAsset(name string, outside bool) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".mp4", ".m4v", ".mov", ".webm", ".ogv", ".m4a", ".mp3", ".wav", ".ogg", ".flac", ".aac", ".opus", ".vtt",
		".png", ".jpg", ".jpeg", ".gif", ".webp", ".avif", ".ico", ".bmp", ".apng", ".woff", ".woff2", ".ttf", ".otf":
		return true
	case ".js", ".mjs", ".css", ".svg", ".wasm":
		return !outside
	case ".json":
		// Keep package manifests, configuration and credentials out of a
		// page's reach even when a report is generated next to source code.
		base := strings.ToLower(filepath.Base(name))
		return !outside && (base == "data.json" || strings.HasPrefix(base, "data-") || strings.HasSuffix(base, ".data.json") || filepath.Base(filepath.Dir(name)) == "data" || filepath.Base(filepath.Dir(name)) == "assets")
	}
	return false
}

// Reject links at every component. A symlink inside an authorized workspace
// can otherwise cross the substantially narrower preview boundary.
func openPreviewPath(dir, rel string) (*os.File, error) {
	const flags = unix.O_RDONLY | unix.O_CLOEXEC
	// A system root itself can be an alias (e.g. /tmp on macOS).
	name := filepath.Join(dir, rel)
	fd, err := unix.Open(dir, flags|unix.O_DIRECTORY, 0)
	if err != nil {
		return nil, err
	}
	for {
		part, tail, more := strings.Cut(rel, "/")
		mode := flags | unix.O_NOFOLLOW
		if more {
			mode |= unix.O_DIRECTORY
		} else {
			mode |= unix.O_NONBLOCK | unix.O_NOCTTY
		}
		child, err := unix.Openat(fd, part, mode, 0)
		unix.Close(fd)
		if err != nil {
			return nil, err
		}
		if !more {
			return os.NewFile(uintptr(child), name), nil
		}
		fd, rel = child, tail
	}
}
