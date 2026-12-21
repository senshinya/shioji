package worker

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	"shioji/internal/attachments"
	"shioji/internal/domain"
	"shioji/internal/harness"
	"shioji/internal/protocol"
)

func fileResourceVersion(info os.FileInfo) string {
	st := info.Sys().(*syscall.Stat_t)
	digest := sha256.Sum256([]byte(fmt.Sprintf("%d:%d:%d:%d:%v:%v", st.Dev, st.Ino, info.Size(), info.Mode(), info.ModTime().UnixNano(), fileChangeTime(st))))
	return hex.EncodeToString(digest[:])
}

var errOutsideSession = errors.New("文件不在本会话可预览的目录中")

func (s *Server) openFileResource(q protocol.FileResourceQuery) (*os.File, domain.FileResource, error) {
	var meta domain.FileResource
	if q.SessionID == "" || len(q.Path) > 4096 || q.Path == "" || !utf8.ValidString(q.Path) || strings.ContainsAny(q.Path, "\x00\r\n\\") {
		return nil, meta, errors.New("文件链接无效")
	}
	roots, session, err := s.referenceScope(protocol.GitQuery{WorkspaceID: q.WorkspaceID, SessionID: q.SessionID})
	if err != nil {
		return nil, meta, err
	}
	path := q.Path
	if !filepath.IsAbs(path) {
		path = filepath.Join(roots[0], path)
	}
	path = filepath.Clean(path)
	sessionRootCount := len(roots)
	// Generated documents and media use the same device-local temporary roots as
	// tool images. Root.OpenFile confines symlinks to each permitted directory.
	for _, dir := range []string{"/tmp", os.TempDir()} {
		if !filepath.IsAbs(dir) {
			continue
		}
		roots = append(roots, filepath.Clean(dir))
		if real, e := filepath.EvalSymlinks(dir); e == nil {
			roots = append(roots, real)
		}
	}
	var f *os.File
	if q.PreviewEntry != "" {
		f, err = openPreviewResource(roots, sessionRootCount, path, q)
	} else {
		f, err = openResourcePath(roots, path)
	}
	if err != nil {
		return nil, meta, err
	}
	if f == nil {
		if provider, ok := s.adapter(session.HarnessID).(harness.SessionOutputFiles); ok {
			f, err = provider.OpenSessionOutputFile(s.ctx, session, path)
			if err != nil {
				return nil, meta, err
			}
		}
	}
	if f == nil {
		return nil, domain.FileResource{Path: path}, errOutsideSession
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		f.Close()
		return nil, meta, errors.New("只能打开普通文件")
	}
	var head [512]byte
	n, err := f.ReadAt(head[:], 0)
	if err != nil && err != io.EOF {
		f.Close()
		return nil, meta, err
	}
	typ := http.DetectContentType(head[:n])
	if ext := mime.TypeByExtension(filepath.Ext(path)); ext != "" && (typ == "application/octet-stream" || strings.HasPrefix(typ, "text/plain")) {
		typ = ext
	}
	typ, _, _ = mime.ParseMediaType(typ)
	meta = domain.FileResource{Path: path, Name: filepath.Base(path), MIME: typ, Size: info.Size(), Version: fileResourceVersion(info)}
	return f, meta, nil
}

func openResourcePath(roots []string, path string) (*os.File, error) {
	for _, dir := range roots {
		rel, e := filepath.Rel(dir, path)
		if e != nil || rel == "." || !filepath.IsLocal(rel) {
			continue
		}
		root, e := os.OpenRoot(dir)
		if e != nil {
			return nil, e
		}
		defer root.Close()
		return root.OpenFile(rel, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOCTTY, 0)
	}
	return nil, nil
}
func (s *Server) fileResourceCommand(method string, q protocol.FileResourceQuery) (any, error) {
	if method == "file.inspect" && (q.PreviewEntry != "" || q.PreviewReference) {
		return nil, os.ErrPermission
	}
	file, meta, err := s.openFileResource(q)
	if method == "file.inspect" && errors.Is(err, errOutsideSession) {
		return s.inspectOutsideFile(q, meta.Path)
	}
	if err != nil {
		return nil, err
	}
	defer file.Close()
	if method == "file.inspect" {
		return protocol.FileChoice{Resource: meta}, nil
	}
	if method == "file.resolve" {
		return meta, nil
	}
	if q.Version == "" || q.Version != meta.Version {
		return nil, errors.New("文件已改变，请重新打开")
	}
	if q.Offset < 0 || q.Offset > meta.Size {
		return nil, errors.New("文件读取位置无效")
	}
	data := make([]byte, min(int64(attachments.ChunkSize), meta.Size-q.Offset))
	n, err := file.ReadAt(data, q.Offset)
	if err != nil && err != io.EOF {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil || fileResourceVersion(info) != meta.Version || n != len(data) {
		return nil, errors.New("文件在读取期间改变，请重新打开")
	}
	offset := q.Offset + int64(n)
	return domain.FileResourceChunk{Resource: meta, Data: data, Offset: offset, Complete: offset == meta.Size}, nil
}

// Pending choices hold only metadata, not descriptors or a directory grant.
type pendingFileChoices struct {
	sync.Mutex
	byID map[string]pendingFileChoice
}
type pendingFileChoice struct {
	request  protocol.FileOpenOnce
	resource domain.FileResource
	expires  time.Time
}

func (s *Server) inspectOutsideFile(q protocol.FileResourceQuery, path string) (protocol.FileChoice, error) {
	var choice protocol.FileChoice
	// Display the actual target, then walk it without following any symlinks
	// when the user confirms. Do not sniff or transfer its contents here.
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return choice, err
	}
	if !filepath.IsAbs(real) || !utf8.ValidString(real) || strings.ContainsAny(real, "\x00\r\n\\") {
		return choice, os.ErrPermission
	}
	info, err := os.Lstat(real)
	if err != nil {
		return choice, err
	}
	if !info.Mode().IsRegular() {
		return choice, errors.New("只能打开普通文件")
	}
	typ, _, _ := mime.ParseMediaType(mime.TypeByExtension(filepath.Ext(real)))
	meta := domain.FileResource{Path: real, Name: filepath.Base(real), Size: info.Size(), MIME: typ, Version: fileResourceVersion(info)}
	choice = protocol.FileChoice{Resource: meta, Challenge: domain.NewID()}
	pending := &s.fileChoices
	pending.Lock()
	defer pending.Unlock()
	if pending.byID == nil {
		pending.byID = make(map[string]pendingFileChoice)
	}
	now := time.Now()
	var oldest string
	for id, p := range pending.byID {
		if !p.expires.After(now) {
			delete(pending.byID, id)
			continue
		}
		if oldest == "" || p.expires.Before(pending.byID[oldest].expires) {
			oldest = id
		}
	}
	if len(pending.byID) >= 128 {
		delete(pending.byID, oldest)
	}
	req := protocol.FileOpenOnce{WorkspaceID: q.WorkspaceID, SessionID: q.SessionID, Path: real, Version: meta.Version, Challenge: choice.Challenge}
	pending.byID[choice.Challenge] = pendingFileChoice{req, meta, now.Add(5 * time.Minute)}
	return choice, nil
}

func (s *Server) openOutsideFile(req protocol.FileOpenOnce) (*os.File, domain.FileResource, error) {
	pending := &s.fileChoices
	pending.Lock()
	p, ok := pending.byID[req.Challenge]
	delete(pending.byID, req.Challenge)
	pending.Unlock()
	var none domain.FileResource
	if !ok || p.request != req || !p.expires.After(time.Now()) {
		return nil, none, errors.New("本次确认已失效，请重新打开")
	}
	if _, _, err := s.referenceScope(protocol.GitQuery{WorkspaceID: req.WorkspaceID, SessionID: req.SessionID}); err != nil {
		return nil, none, err
	}
	f, err := openPreviewPath("/", strings.TrimPrefix(req.Path, "/"))
	if err != nil {
		return nil, none, err
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || fileResourceVersion(info) != req.Version {
		f.Close()
		return nil, none, errors.New("文件已改变，请重新打开")
	}
	return f, p.resource, nil
}
