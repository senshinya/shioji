package attachments

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"shioji/internal/domain"
)

func (r *Repository) indexSHA(workspace string, a domain.Attachment) {
	if a.SHA256 == "" || a.ID == "" {
		return
	}
	if r.shaIndex == nil {
		r.shaIndex = map[string]map[string]string{}
	}
	ws := r.shaIndex[workspace]
	if ws == nil {
		ws = map[string]string{}
		r.shaIndex[workspace] = ws
	}
	ws[a.SHA256] = a.ID
}

// ensureWorkspaceIndex populates the in-memory SHA-256 index for one workspace
// from existing metadata manifests so deduplication survives worker restarts.
// Strictly scoped to a single workspace directory; never crosses workspaces.
func (r *Repository) ensureWorkspaceIndex(workspace string) map[string]string {
	if r.shaIndex == nil {
		r.shaIndex = map[string]map[string]string{}
	}
	if ws, ok := r.shaIndex[workspace]; ok {
		return ws
	}
	ws := map[string]string{}
	r.shaIndex[workspace] = ws
	dir := filepath.Join(r.Directory, workspace)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ws
	}
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".json") {
			continue
		}
		id := strings.TrimSuffix(name, ".json")
		if !validID(id) {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			continue
		}
		var stored domain.Attachment
		if json.Unmarshal(data, &stored) != nil || stored.ID != id || stored.SHA256 == "" {
			continue
		}
		if stat, err := os.Lstat(filepath.Join(dir, id)); err == nil && stat.Mode().IsRegular() && stat.Size() == stored.Size {
			ws[stored.SHA256] = id
		}
	}
	return ws
}

// PrepareStreamUpload checks whether an attachment is already complete, can be
// instantaneously deduplicated from an identical verified attachment in the SAME
// workspace via APFS clonefile/copy, or has a resumable partial upload.
func (r *Repository) PrepareStreamUpload(workspace string, a domain.Attachment) (complete bool, resumeOffset int64, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	base, err := r.base(workspace, a.ID)
	if err != nil {
		return false, 0, err
	}
	if _, busy := r.activeParts[base]; busy {
		return false, 0, errors.New("attachment stream already in progress")
	}
	if err = (domain.Submission{Attachments: []domain.Attachment{a}}).ValidateContent(); err != nil {
		return false, 0, err
	}
	if err = os.MkdirAll(filepath.Dir(base), 0700); err != nil {
		return false, 0, err
	}
	meta, readErr := os.ReadFile(base + ".json")
	if readErr == nil {
		var old domain.Attachment
		if json.Unmarshal(meta, &old) != nil || !same(old, a) {
			return false, 0, errors.New("attachment identity already used")
		}
		if stat, stErr := os.Lstat(base); stErr == nil && stat.Mode().IsRegular() && stat.Size() == a.Size {
			r.indexSHA(workspace, a)
			return true, a.Size, nil
		}
		if stat, stErr := os.Lstat(base + ".part"); stErr == nil && stat.Mode().IsRegular() && stat.Size() <= a.Size {
			return false, stat.Size(), nil
		}
		return false, 0, nil
	} else if !os.IsNotExist(readErr) {
		return false, 0, readErr
	}

	// Workspace-scoped SHA-256 dedup: never look outside `workspace`.
	if a.SHA256 != "" {
		ws := r.ensureWorkspaceIndex(workspace)
		if existingID, ok := ws[a.SHA256]; ok && existingID != a.ID {
			if cloned := r.tryCloneSameWorkspace(workspace, existingID, base, a); cloned {
				return true, a.Size, nil
			}
		}
	}

	encoded, _ := json.Marshal(a)
	if err = os.WriteFile(base+".json", encoded, 0600); err != nil {
		return false, 0, err
	}
	return false, 0, nil
}

func (r *Repository) tryCloneSameWorkspace(workspace, existingID, dstBase string, a domain.Attachment) bool {
	srcBase, err := r.base(workspace, existingID)
	if err != nil {
		return false
	}
	metaBytes, err := os.ReadFile(srcBase + ".json")
	if err != nil {
		return false
	}
	var existing domain.Attachment
	if json.Unmarshal(metaBytes, &existing) != nil {
		return false
	}
	if existing.SHA256 != a.SHA256 || existing.Size != a.Size || existing.MIME != a.MIME || existing.Kind != a.Kind {
		return false
	}
	if a.Kind != "" && !strings.EqualFold(filepath.Ext(existing.Name), filepath.Ext(a.Name)) {
		return false
	}
	stat, err := os.Lstat(srcBase)
	if err != nil || !stat.Mode().IsRegular() || stat.Size() != a.Size {
		return false
	}
	encoded, _ := json.Marshal(a)
	if err := os.WriteFile(dstBase+".json", encoded, 0600); err != nil {
		return false
	}
	if err := cloneOrCopyFile(srcBase, dstBase); err != nil {
		_ = os.Remove(dstBase + ".json")
		return false
	}
	return true
}

// PutStream writes remaining raw bytes from resumeOffset..a.Size directly into
// the attachment's .part file without holding r.mu across slow network I/O,
// then acquires r.mu to validate digest/content and atomically publish the file.
func (r *Repository) PutStream(workspace string, a domain.Attachment, resumeOffset int64, src io.Reader, ackInterval int64, onProgress func(int64) error) (Receipt, error) {
	out := Receipt{Attachment: a}
	base, err := r.base(workspace, a.ID)
	if err != nil {
		return out, err
	}
	if resumeOffset < 0 || resumeOffset > a.Size {
		return out, errors.New("invalid attachment resume offset")
	}
	r.mu.Lock()
	if st, stErr := os.Lstat(base); stErr == nil && st.Mode().IsRegular() && st.Size() == a.Size {
		r.indexSHA(workspace, a)
		r.mu.Unlock()
		out.Offset = a.Size
		out.Complete = true
		return out, nil
	}
	if r.activeParts == nil {
		r.activeParts = map[string]struct{}{}
	}
	if _, busy := r.activeParts[base]; busy {
		r.mu.Unlock()
		return out, errors.New("attachment stream already in progress")
	}
	r.activeParts[base] = struct{}{}
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		delete(r.activeParts, base)
		r.mu.Unlock()
	}()

	partPath := base + ".part"
	openFlags := os.O_RDWR
	if resumeOffset == 0 {
		openFlags |= os.O_CREATE
	}
	f, err := os.OpenFile(partPath, openFlags, 0600)
	if err != nil {
		return out, err
	}
	defer f.Close()
	stat, err := f.Stat()
	if err != nil {
		return out, err
	}
	if !stat.Mode().IsRegular() || stat.Size() != resumeOffset {
		return out, errors.New("attachment partial size changed")
	}
	if _, err = f.Seek(resumeOffset, io.SeekStart); err != nil {
		return out, err
	}

	remaining := a.Size - resumeOffset
	buf := make([]byte, 64<<10)
	written := resumeOffset
	lastAck := resumeOffset
	for remaining > 0 {
		toRead := int64(len(buf))
		if toRead > remaining {
			toRead = remaining
		}
		n, rerr := src.Read(buf[:toRead])
		if n > 0 {
			if _, werr := f.Write(buf[:n]); werr != nil {
				return out, werr
			}
			written += int64(n)
			remaining -= int64(n)
			if onProgress != nil && ackInterval > 0 && (written-lastAck >= ackInterval || remaining == 0) {
				if aerr := onProgress(written); aerr != nil {
					return out, aerr
				}
				lastAck = written
			}
		}
		if rerr != nil {
			if errors.Is(rerr, io.EOF) && remaining == 0 {
				break
			}
			return out, rerr
		}
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	// Re-check metadata and completion under repository lock.
	if st, stErr := os.Lstat(base); stErr == nil && st.Mode().IsRegular() && st.Size() == a.Size {
		_ = f.Close()
		_ = os.Remove(partPath)
		r.indexSHA(workspace, a)
		out.Offset = a.Size
		out.Complete = true
		return out, nil
	}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		return out, err
	}
	content, err := io.ReadAll(io.LimitReader(f, (8<<20)+1))
	if err != nil {
		return out, err
	}
	actual, err := describeStoredResource(a, content)
	if err != nil || actual.MIME != a.MIME || actual.SHA256 != a.SHA256 || int64(len(content)) != a.Size {
		f.Close()
		_ = os.Remove(partPath)
		return out, errors.New("attachment content or digest does not match")
	}
	if err = f.Sync(); err != nil {
		return out, err
	}
	if err = f.Close(); err != nil {
		return out, err
	}
	if err = os.Rename(partPath, base); err != nil {
		return out, err
	}
	r.indexSHA(workspace, a)
	out.Offset = a.Size
	out.Complete = true
	return out, nil
}

// OpenComplete opens an already completed attachment for streaming reads.
func (r *Repository) OpenComplete(workspace, id string) (*os.File, domain.Attachment, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var a domain.Attachment
	base, err := r.base(workspace, id)
	if err != nil {
		return nil, a, err
	}
	meta, err := os.ReadFile(base + ".json")
	if err != nil {
		return nil, a, err
	}
	if err = json.Unmarshal(meta, &a); err != nil {
		return nil, a, err
	}
	path, err := r.Path(workspace, a)
	if err != nil {
		return nil, a, err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, a, err
	}
	return f, a, nil
}

// PartialDownloadOffset returns the existing .part byte count for resuming a
// client-side download into staging without losing already-received bytes.
func (r *Repository) PartialDownloadOffset(workspace string, a domain.Attachment) int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	base, err := r.base(workspace, a.ID)
	if err != nil {
		return 0
	}
	meta, err := os.ReadFile(base + ".json")
	if err != nil {
		return 0
	}
	var old domain.Attachment
	if json.Unmarshal(meta, &old) != nil || !same(old, a) {
		return 0
	}
	stat, err := os.Stat(base + ".part")
	if err != nil || !stat.Mode().IsRegular() || stat.Size() < 0 || stat.Size() >= a.Size {
		return 0
	}
	return stat.Size()
}
