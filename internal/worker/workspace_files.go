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

	gitStatuses := s.workspaceGitStatus(rootDir)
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
			GitStatus: gitStatuses.statusFor(entryPath),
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

const (
	workspaceGitStatusTTL      = 2 * time.Second
	workspaceGitStatusMaxCache = 32
)

type workspaceGitStatus struct {
	exact         map[string]string
	untrackedDirs []string
}

func (g workspaceGitStatus) statusFor(entryPath string) string {
	if st, ok := g.exact[entryPath]; ok {
		return st
	}
	for _, prefix := range g.untrackedDirs {
		if strings.HasPrefix(entryPath, prefix) {
			return "?"
		}
	}
	return ""
}

type workspaceGitCacheEntry struct {
	status    workspaceGitStatus
	expiresAt time.Time
}

func (s *Server) workspaceGitStatus(rootDir string) workspaceGitStatus {
	now := time.Now()
	s.workspaceGitMu.Lock()
	if entry, ok := s.workspaceGitCache[rootDir]; ok && now.Before(entry.expiresAt) {
		s.workspaceGitMu.Unlock()
		return entry.status
	}
	s.workspaceGitMu.Unlock()

	status, ok := computeWorkspaceGitStatus(rootDir)
	if !ok {
		return status
	}
	s.workspaceGitMu.Lock()
	if s.workspaceGitCache == nil {
		s.workspaceGitCache = make(map[string]workspaceGitCacheEntry, 8)
	} else if len(s.workspaceGitCache) >= workspaceGitStatusMaxCache {
		for k, v := range s.workspaceGitCache {
			if !now.Before(v.expiresAt) {
				delete(s.workspaceGitCache, k)
			}
		}
		if len(s.workspaceGitCache) >= workspaceGitStatusMaxCache {
			clear(s.workspaceGitCache)
		}
	}
	s.workspaceGitCache[rootDir] = workspaceGitCacheEntry{
		status:    status,
		expiresAt: time.Now().Add(workspaceGitStatusTTL),
	}
	s.workspaceGitMu.Unlock()
	return status
}

func computeWorkspaceGitStatus(rootDir string) (workspaceGitStatus, bool) {
	res := workspaceGitStatus{exact: map[string]string{}}
	ctx, cancel := context.WithTimeout(context.Background(), 800*time.Millisecond)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "--no-optional-locks", "-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false", "-C", rootDir, "status", "--porcelain=v1", "-unormal", "-z")
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(entry, "GIT_") && !strings.HasPrefix(entry, "LC_ALL=") {
			cmd.Env = append(cmd.Env, entry)
		}
	}
	cmd.Env = append(cmd.Env, "GIT_TERMINAL_PROMPT=0", "LC_ALL=C")
	raw, err := cmd.Output()
	if err != nil {
		return res, false
	}
	if len(raw) == 0 {
		return res, true
	}
	records := strings.Split(string(raw), "\x00")
	for i := 0; i < len(records); i++ {
		line := records[i]
		if len(line) < 4 {
			continue
		}
		x, y := line[0], line[1]
		code := strings.TrimSpace(line[:2])
		filePath := line[3:]
		if x == 'R' || x == 'C' || y == 'R' || y == 'C' {
			// Porcelain v1 -z emits "XY new\0old\0"; skip the source path token.
			i++
		}
		if filePath == "" {
			continue
		}
		isUntrackedDir := strings.Contains(code, "?") && strings.HasSuffix(filePath, "/")
		if isUntrackedDir {
			filePath = strings.TrimSuffix(filePath, "/")
			if filePath == "" {
				continue
			}
			res.untrackedDirs = append(res.untrackedDirs, filePath+"/")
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
		res.exact[filePath] = short
		// Propagate modified marker up to parent folders so collapsed trees show hints.
		dir := path.Dir(filePath)
		for dir != "." && dir != "/" && dir != "" {
			if _, exists := res.exact[dir]; !exists {
				res.exact[dir] = "M"
			}
			dir = path.Dir(dir)
		}
	}
	return res, true
}
