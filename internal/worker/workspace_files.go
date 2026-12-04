package worker

import (
	"bytes"
	"context"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"shioji/internal/protocol"
)

const (
	maxWorkspaceFileEntries = 1000
	maxWorkspaceFileReadLen = 512 << 10
)

func (s *Server) listWorkspaceFiles(q protocol.WorkspaceFilesQuery) (protocol.WorkspaceFilesResult, error) {
	roots, _, err := s.referenceScope(protocol.GitQuery{WorkspaceID: q.WorkspaceID, SessionID: q.SessionID})
	if err != nil {
		return protocol.WorkspaceFilesResult{}, err
	}
	rootDir := roots[0]
	rel, err := cleanWorkspaceRelPath(q.Path)
	if err != nil {
		return protocol.WorkspaceFilesResult{}, err
	}
	root, err := os.OpenRoot(rootDir)
	if err != nil {
		return protocol.WorkspaceFilesResult{}, err
	}
	defer root.Close()

	openTarget := "."
	if rel != "" {
		openTarget = rel
	}
	dirFile, err := root.Open(openTarget)
	if err != nil {
		return protocol.WorkspaceFilesResult{}, err
	}
	defer dirFile.Close()
	info, err := dirFile.Stat()
	if err != nil || !info.IsDir() {
		return protocol.WorkspaceFilesResult{}, errors.New("目标路径不是目录")
	}
	rawEntries, err := dirFile.ReadDir(maxWorkspaceFileEntries + 1)
	if err != nil {
		return protocol.WorkspaceFilesResult{}, err
	}
	if len(rawEntries) > maxWorkspaceFileEntries {
		rawEntries = rawEntries[:maxWorkspaceFileEntries]
	}

	gitStatuses := workspaceGitStatusMap(rootDir)
	entries := make([]protocol.WorkspaceFileEntry, 0, len(rawEntries))
	for _, de := range rawEntries {
		name := de.Name()
		if name == ".git" {
			continue
		}
		if !q.ShowHidden && strings.HasPrefix(name, ".") {
			continue
		}
		entryPath := name
		if rel != "" {
			entryPath = path.Join(rel, name)
		}
		isDir := de.IsDir()
		var size int64
		if !isDir {
			if fi, e := de.Info(); e == nil {
				size = fi.Size()
			}
		}
		entries = append(entries, protocol.WorkspaceFileEntry{
			Name:      name,
			Path:      entryPath,
			IsDir:     isDir,
			Size:      size,
			GitStatus: gitStatuses[entryPath],
		})
	}
	slices.SortFunc(entries, func(a, b protocol.WorkspaceFileEntry) int {
		if a.IsDir != b.IsDir {
			if a.IsDir {
				return -1
			}
			return 1
		}
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return protocol.WorkspaceFilesResult{
		Root:    rootDir,
		Path:    rel,
		Entries: entries,
	}, nil
}

func (s *Server) readWorkspaceFile(q protocol.WorkspaceFileReadQuery) (protocol.WorkspaceFileContent, error) {
	roots, _, err := s.referenceScope(protocol.GitQuery{WorkspaceID: q.WorkspaceID, SessionID: q.SessionID})
	if err != nil {
		return protocol.WorkspaceFileContent{}, err
	}
	rel, err := cleanWorkspaceRelPath(q.Path)
	if err != nil || rel == "" {
		return protocol.WorkspaceFileContent{}, errors.New("文件路径无效")
	}
	root, err := os.OpenRoot(roots[0])
	if err != nil {
		return protocol.WorkspaceFileContent{}, err
	}
	defer root.Close()

	f, err := root.OpenFile(rel, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOCTTY, 0)
	if err != nil {
		return protocol.WorkspaceFileContent{}, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return protocol.WorkspaceFileContent{}, errors.New("只能预览普通文件")
	}

	limit := int64(maxWorkspaceFileReadLen)
	truncated := info.Size() > limit
	toRead := min(info.Size(), limit)
	buf := make([]byte, toRead)
	n, err := io.ReadFull(f, buf)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return protocol.WorkspaceFileContent{}, err
	}
	buf = buf[:n]

	head := buf
	if len(head) > 512 {
		head = head[:512]
	}
	typ := http.DetectContentType(head)
	if ext := mime.TypeByExtension(filepath.Ext(rel)); ext != "" && (typ == "application/octet-stream" || strings.HasPrefix(typ, "text/plain")) {
		typ = ext
	}
	typ, _, _ = mime.ParseMediaType(typ)

	binary := bytes.IndexByte(head, 0) >= 0 || (!utf8.Valid(buf) && !truncated)
	// When truncated mid-rune, trim up to 3 trailing bytes so valid UTF-8 stays intact.
	if truncated && !binary {
		for len(buf) > 0 && !utf8.Valid(buf) {
			buf = buf[:len(buf)-1]
			if len(buf) < n-4 {
				binary = true
				break
			}
		}
	}
	res := protocol.WorkspaceFileContent{
		Path:      rel,
		Name:      path.Base(rel),
		MIME:      typ,
		Size:      info.Size(),
		Binary:    binary,
		Truncated: truncated,
	}
	if !binary {
		res.Content = string(buf)
	}
	return res, nil
}

func cleanWorkspaceRelPath(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "." {
		return "", nil
	}
	if len(raw) > 4096 || !utf8.ValidString(raw) || strings.ContainsAny(raw, "\x00\r\n\\") || strings.HasPrefix(raw, "/") {
		return "", errors.New("路径无效")
	}
	cleaned := path.Clean(raw)
	if cleaned == "." {
		return "", nil
	}
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
		return "", errors.New("路径超出工作区范围")
	}
	return cleaned, nil
}

func workspaceGitStatusMap(rootDir string) map[string]string {
	out := map[string]string{}
	ctx, cancel := context.WithTimeout(context.Background(), 800*time.Millisecond)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "-C", rootDir, "status", "--porcelain=v1", "-uall")
	raw, err := cmd.Output()
	if err != nil || len(raw) == 0 {
		return out
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if len(line) < 4 {
			continue
		}
		code := strings.TrimSpace(line[:2])
		filePath := strings.TrimSpace(line[3:])
		if idx := strings.Index(filePath, " -> "); idx >= 0 {
			filePath = filePath[idx+4:]
		}
		filePath = strings.Trim(filePath, `"`)
		if filePath == "" {
			continue
		}
		short := "M"
		switch {
		case strings.Contains(code, "?"):
			short = "?"
		case strings.Contains(code, "A"):
			short = "A"
		case strings.Contains(code, "D"):
			short = "D"
		case strings.Contains(code, "R"):
			short = "R"
		}
		out[filePath] = short
		// Propagate modified marker up to parent folders so collapsed trees show hints.
		dir := path.Dir(filePath)
		for dir != "." && dir != "/" && dir != "" {
			if _, exists := out[dir]; !exists {
				out[dir] = "M"
			}
			dir = path.Dir(dir)
		}
	}
	return out
}
