package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"shioji/internal/attachments"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

var linkedFileCacheMu sync.RWMutex

type LinkedFile struct {
	Resource domain.FileResource `json:"resource"`
	Path     string              `json:"-"`
	SHA256   string              `json:"sha256"`
}

func hashLinkedFile(ctx context.Context, path string, size int64) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	r := io.LimitReader(f, size+1)
	var n int64
	buffer := make([]byte, 64<<10)
	for {
		if err = ctx.Err(); err != nil {
			return "", err
		}
		count, e := r.Read(buffer)
		n += int64(count)
		h.Write(buffer[:count])
		if e == io.EOF {
			break
		}
		if e != nil {
			err = e
			break
		}
	}
	if err != nil {
		return "", err
	}
	if n != size {
		return "", errors.New("文件副本大小不匹配")
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func resolveLinkedFile(ctx context.Context, client *protocol.Client, q protocol.FileResourceQuery) (domain.FileResource, error) {
	var meta domain.FileResource
	if client.Minor < 35 {
		return meta, errors.New("请先更新此设备的执行服务以打开文件链接")
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if err := client.Call(ctx, "file.resolve", q, &meta); err != nil {
		return meta, err
	}
	return meta, validateFileResource(meta)
}

func validateFileResource(meta domain.FileResource) error {
	if !filepath.IsAbs(meta.Path) || meta.Version == "" || len(meta.Version) > 256 || meta.Size < 0 || filepath.Base(meta.Path) != meta.Name || strings.ContainsAny(meta.Path, "\x00\r\n") || meta.Name == "" || meta.Name == "." || meta.Name == ".." || len(meta.Name) > 256 || !utf8.ValidString(meta.Name) || strings.ContainsAny(meta.Name, "/\\\x00\r\n") {
		return errors.New("设备返回了无效的文件信息")
	}
	return nil
}

// InspectFile is only for an explicit file click. Background images and HTML
// assets must keep using the ordinary, directory-confined resource API.
func (t AttachmentTarget) InspectFile(ctx context.Context, session, path string) (protocol.FileChoice, error) {
	var choice protocol.FileChoice
	client, err := t.connect(ctx)
	if err != nil {
		return choice, err
	}
	defer client.Close()
	q := protocol.FileResourceQuery{WorkspaceID: t.WorkspaceID, SessionID: session, Path: path}
	if client.Minor < protocol.FileChoiceMinor {
		choice.Resource, err = resolveLinkedFile(ctx, client, q)
		return choice, err
	}
	if err = client.Call(ctx, "file.inspect", q, &choice); err != nil {
		return choice, err
	}
	return choice, validateFileResource(choice.Resource)
}

func IsHTMLFile(path string) bool {
	ext := filepath.Ext(path)
	return strings.EqualFold(ext, ".html") || strings.EqualFold(ext, ".htm")
}

// ResolveLocalHTML keeps sibling assets relative to the original document.
// Only the local worker socket may supply a path for the Mac's browser.
func (t AttachmentTarget) ResolveLocalHTML(ctx context.Context, session, path string) (string, error) {
	if t.dial != nil || t.SSH != nil || t.Directory == "" || !IsHTMLFile(path) {
		return "", errors.New("只能直接打开本机 HTML 文件")
	}
	client, err := t.connect(ctx)
	if err != nil {
		return "", err
	}
	defer client.Close()
	meta, err := resolveLinkedFile(ctx, client, protocol.FileResourceQuery{WorkspaceID: t.WorkspaceID, SessionID: session, Path: path})
	if err != nil {
		return "", err
	}
	if !IsHTMLFile(meta.Path) {
		return "", errors.New("文件不是 HTML 页面")
	}
	return meta.Path, nil
}

// FetchFile always resolves on the authenticated owning worker first. No remote
// path is interpreted or opened on the controlling Mac. Download chunks use an
// independent connection and bounded memory, separate from model attachments.
func (t AttachmentTarget) FetchFile(ctx context.Context, directory, session, path string, progress func(domain.FileResource, int64)) (LinkedFile, error) {
	return t.fetchLinkedFile(ctx, directory, session, path, nil, progress)
}

func (t AttachmentTarget) FetchChosenFile(ctx context.Context, directory, session string, choice protocol.FileChoice, progress func(domain.FileResource, int64)) (LinkedFile, error) {
	return t.fetchLinkedFile(ctx, directory, session, choice.Resource.Path, &choice, progress)
}

func (t AttachmentTarget) fetchLinkedFile(ctx context.Context, directory, session, path string, choice *protocol.FileChoice, progress func(domain.FileResource, int64)) (LinkedFile, error) {
	var result LinkedFile
	if err := ctx.Err(); err != nil {
		return result, err
	}
	client, err := t.connect(ctx)
	if err != nil {
		return result, err
	}
	defer client.Close()
	call := func(method string, q any, out any) error {
		next, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		return client.Call(next, method, q, out)
	}
	q := protocol.FileResourceQuery{WorkspaceID: t.WorkspaceID, SessionID: session, Path: path}
	var meta domain.FileResource
	outside := choice != nil && choice.Challenge != ""
	if outside {
		if client.Minor < protocol.FileChoiceMinor || client.AttachmentStreamVersion < protocol.AttachmentStreamVersion {
			return result, errors.New("请更新此设备的执行服务后重新打开")
		}
		meta = choice.Resource
		if err = validateFileResource(meta); err != nil {
			return result, err
		}
	} else {
		meta, err = resolveLinkedFile(ctx, client, q)
		if err != nil {
			return result, err
		}
		if choice != nil && choice.Resource != meta {
			return result, errors.New("文件已改变，请重新打开")
		}
	}
	if progress != nil {
		progress(meta, 0)
	}
	identity := sha256.Sum256([]byte(t.DeviceID + "\x00" + t.WorkspaceID + "\x00" + session + "\x00" + meta.Path + "\x00" + meta.Version))
	linkedFileCacheMu.RLock()
	defer linkedFileCacheMu.RUnlock()
	folder := filepath.Join(directory, hex.EncodeToString(identity[:]))
	result = LinkedFile{Resource: meta, Path: filepath.Join(folder, meta.Name)}
	manifest := filepath.Join(folder, ".resource.json")
	if result.Path == manifest {
		result.Path = filepath.Join(folder, "file-"+meta.Name)
	}
	if !outside {
		if data, e := os.ReadFile(manifest); e == nil {
			var saved LinkedFile
			if json.Unmarshal(data, &saved) == nil && saved.Resource == meta {
				if hash, e := hashLinkedFile(ctx, result.Path, meta.Size); e == nil && hash == saved.SHA256 {
					result.SHA256 = hash
					if progress != nil {
						progress(meta, meta.Size)
					}
					return result, nil
				}
			}
		}
	}
	if err = ctx.Err(); err != nil {
		return result, err
	}
	if err = os.MkdirAll(folder, 0700); err != nil {
		return result, err
	}
	f, err := os.CreateTemp(folder, ".download-*.part")
	if err != nil {
		return result, err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	h := sha256.New()
	q.Path, q.Version = meta.Path, meta.Version
	if client.AttachmentStreamVersion >= protocol.AttachmentStreamVersion {
		var resp protocol.FileReadStreamResponse
		if outside {
			err = call(protocol.FileOpenOnceMethod, protocol.FileOpenOnce{WorkspaceID: t.WorkspaceID, SessionID: session, Path: meta.Path, Version: meta.Version, Challenge: choice.Challenge}, &resp)
		} else {
			err = call(protocol.FileReadStreamMethod, q, &resp)
		}
		if err != nil {
			return result, err
		}
		if resp.Resource != meta || resp.Offset != 0 {
			return result, errors.New("文件分块回执不一致，请重新下载")
		}
		streamConn := client.StreamConn()
		stopCancel := context.AfterFunc(ctx, func() { _ = streamConn.SetDeadline(time.Now()) })
		defer stopCancel()
		streamReader := deadlineStreamReader{conn: streamConn, ctx: ctx}

		buf := make([]byte, 128<<10)
		var received int64
		for received < meta.Size {
			if err = ctx.Err(); err != nil {
				return result, err
			}
			toRead := int64(len(buf))
			if rem := meta.Size - received; rem < toRead {
				toRead = rem
			}
			n, rerr := streamReader.Read(buf[:toRead])
			if n > 0 {
				if _, err = f.Write(buf[:n]); err != nil {
					return result, err
				}
				h.Write(buf[:n])
				received += int64(n)
				if progress != nil {
					progress(meta, received)
				}
			}
			if rerr != nil {
				if errors.Is(rerr, io.EOF) && received == meta.Size {
					break
				}
				if ctx.Err() != nil {
					return result, ctx.Err()
				}
				return result, rerr
			}
		}
		var trailer [1]byte
		if _, err = io.ReadFull(streamReader, trailer[:]); err != nil {
			if ctx.Err() != nil {
				return result, ctx.Err()
			}
			return result, err
		}
		if trailer[0] != protocol.FileStreamTrailerOK {
			return result, errors.New("文件在读取期间改变，请重新打开")
		}
	} else {
		for q.Offset < meta.Size {
			if err = ctx.Err(); err != nil {
				return result, err
			}
			var chunk domain.FileResourceChunk
			if err = call("file.read", q, &chunk); err != nil {
				return result, err
			}
			n := int64(len(chunk.Data))
			if chunk.Resource != meta || n == 0 || n > attachments.ChunkSize || chunk.Offset != q.Offset+n || chunk.Offset > meta.Size || chunk.Complete != (chunk.Offset == meta.Size) {
				return result, errors.New("文件分块回执不一致，请重新下载")
			}
			if _, err = f.Write(chunk.Data); err != nil {
				return result, err
			}
			h.Write(chunk.Data)
			q.Offset = chunk.Offset
			if progress != nil {
				progress(meta, q.Offset)
			}
		}
	}
	if err = ctx.Err(); err != nil {
		return result, err
	}
	if err = f.Sync(); err != nil {
		return result, err
	}
	if err = f.Close(); err != nil {
		return result, err
	}
	if err = os.Rename(f.Name(), result.Path); err != nil {
		return result, err
	}
	result.SHA256 = hex.EncodeToString(h.Sum(nil))
	encoded, _ := json.Marshal(result)
	if err = os.WriteFile(manifest, encoded, 0600); err != nil {
		return result, err
	}
	return result, nil
}

// LinkedFileStorage is the disposable linked-resource portion of client cache.
// Only our hash-named directories are scanned; symlinks are never followed.
func LinkedFileStorage(directory string, clean bool) (domain.StorageReport, error) {
	linkedFileCacheMu.Lock()
	defer linkedFileCacheMu.Unlock()
	var report domain.StorageReport
	root, err := os.OpenRoot(directory)
	if os.IsNotExist(err) {
		return report, nil
	}
	if err != nil {
		return report, err
	}
	defer root.Close()
	dirs, err := os.ReadDir(directory)
	if err != nil {
		return report, err
	}
	for _, dir := range dirs {
		if !dir.IsDir() || len(dir.Name()) != 64 {
			continue
		}
		if _, err = hex.DecodeString(dir.Name()); err != nil {
			continue
		}
		entries, e := os.ReadDir(filepath.Join(directory, dir.Name()))
		if e != nil {
			return report, e
		}
		for _, entry := range entries {
			if entry.Type()&os.ModeSymlink != 0 || entry.IsDir() {
				continue
			}
			name := filepath.Join(dir.Name(), entry.Name())
			info, e := root.Lstat(name)
			if e != nil || !info.Mode().IsRegular() {
				continue
			}
			if clean {
				if e = root.Remove(name); e == nil {
					report.FreedBytes += info.Size()
					continue
				}
				report.Failures = append(report.Failures, domain.StorageFailure{Name: entry.Name(), Reason: e.Error()})
			}
			report.Usage.PreviewBytes += info.Size()
		}
		if clean {
			root.Remove(dir.Name())
		}
	}
	return report, nil
}
