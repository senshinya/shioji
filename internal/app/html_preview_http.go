package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	"shioji/internal/domain"
	"shioji/internal/protocol"
)

// Only HTML and CSS need rewriting. Media, scripts and data stream with
// bounded buffers regardless of the size of the file.
const maxPreviewDocument = 16 << 20

func (p *htmlPreview) serveFile(w http.ResponseWriter, r *http.Request, rel string) {
	ctx := r.Context()
	p.mu.Lock()
	name, explicit := p.refs[rel]
	p.mu.Unlock()
	if !explicit {
		name = path.Join(path.Dir(p.key.entry), rel)
	}
	q := protocol.FileResourceQuery{WorkspaceID: p.key.workspace, SessionID: p.key.session, Path: name, PreviewEntry: p.key.entry, PreviewReference: explicit}
	client, err := previewClient(ctx, p.target)
	if err != nil {
		http.Error(w, "无法连接所属设备，请恢复连接后刷新", http.StatusServiceUnavailable)
		return
	}
	defer client.Close()
	meta, err := resolveLinkedFile(ctx, client, q)
	if err != nil || meta.Path != name {
		http.NotFound(w, r)
		return
	}
	q.Version = meta.Version
	ext := strings.ToLower(path.Ext(name))
	typ := mime.TypeByExtension(ext)
	if typ == "" {
		typ = meta.MIME
	}
	w.Header().Set("Content-Type", typ)
	entry := name == p.key.entry
	if entry || ext == ".css" {
		if meta.Size > maxPreviewDocument {
			http.Error(w, "网页或样式表过大", http.StatusRequestEntityTooLarge)
			return
		}
		var buf bytes.Buffer
		q.Length = meta.Size
		if err := copyPreviewStream(ctx, client, q, meta, &buf); err != nil {
			http.Error(w, "文件读取失败，请刷新", http.StatusBadGateway)
			return
		}
		data := p.rewrite(name, buf.Bytes(), entry)
		w.Header().Set("Cache-Control", "no-store")
		http.ServeContent(w, r, meta.Name, time.Time{}, bytes.NewReader(data))
		return
	}

	// Some browsers seek without If-Range. Never combine bytes from two
	// revisions of the same media file between document loads.
	if strings.HasPrefix(typ, "video/") || strings.HasPrefix(typ, "audio/") {
		p.mu.Lock()
		version := p.mediaVersions[name]
		if version == "" {
			if p.mediaVersions == nil {
				p.mediaVersions = make(map[string]string)
			}
			p.mediaVersions[name] = meta.Version
		}
		p.mu.Unlock()
		if version != "" && version != meta.Version {
			http.Error(w, "媒体文件已更改，请刷新页面", http.StatusConflict)
			return
		}
	}
	tag := fmt.Sprintf(`"%x"`, sha256.Sum256([]byte(meta.Version)))
	w.Header().Set("ETag", tag)
	w.Header().Set("Accept-Ranges", "bytes")
	if match := r.Header.Get("If-None-Match"); match == tag || match == "*" {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	status := http.StatusOK
	q.Length = meta.Size
	if ra := r.Header.Get("Range"); ra != "" && r.Method == http.MethodGet && (r.Header.Get("If-Range") == "" || r.Header.Get("If-Range") == tag) {
		var valid bool
		q.Offset, q.Length, valid = previewRange(ra, meta.Size)
		if !valid {
			w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", meta.Size))
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
			return
		}
		status = http.StatusPartialContent
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", q.Offset, q.Offset+q.Length-1, meta.Size))
	}
	w.Header().Set("Content-Length", strconv.FormatInt(q.Length, 10))
	w.WriteHeader(status)
	if r.Method == http.MethodGet {
		if err := copyPreviewStream(ctx, client, q, meta, w); err != nil {
			// The response may already be playing. Abort instead of appending
			// an error body or letting the browser cache a truncated range.
			panic(http.ErrAbortHandler)
		}
	}
}

// Browser media requests use a single closed, open-ended or suffix range.
func previewRange(value string, size int64) (int64, int64, bool) {
	raw, ok := strings.CutPrefix(value, "bytes=")
	from, to, found := strings.Cut(raw, "-")
	if !ok || !found || size == 0 {
		return 0, 0, false
	}
	parse := func(s string) (int64, bool) {
		n, err := strconv.ParseUint(s, 10, 63)
		return int64(n), err == nil
	}
	if from == "" {
		count, ok := parse(to)
		count = min(count, size)
		return size - count, count, ok && count > 0
	}
	start, ok := parse(from)
	if !ok || start >= size {
		return 0, 0, false
	}
	if to == "" {
		return start, size - start, true
	}
	end, ok := parse(to)
	return start, min(end, size-1) - start + 1, ok && end >= start
}

func copyPreviewStream(ctx context.Context, client *protocol.Client, q protocol.FileResourceQuery, meta domain.FileResource, dst io.Writer) error {
	if q.Length == 0 {
		return nil
	}
	var resp protocol.FileReadStreamResponse
	if err := client.Call(ctx, protocol.FileReadStreamMethod, q, &resp); err != nil {
		return err
	}
	if resp.Resource != meta || resp.Offset != q.Offset {
		return errors.New("预览文件分块回执不一致")
	}
	conn := client.StreamConn()
	stop := context.AfterFunc(ctx, func() { conn.SetDeadline(time.Now()) })
	defer stop()
	reader := deadlineStreamReader{conn: conn, ctx: ctx}
	// Withhold the last byte until the worker confirms a stable revision.
	if _, err := io.CopyN(dst, reader, q.Length-1); err != nil {
		return err
	}
	var tail [2]byte
	if _, err := io.ReadFull(reader, tail[:]); err != nil {
		return err
	}
	if tail[1] != protocol.FileStreamTrailerOK {
		return errors.New("文件在预览期间改变")
	}
	_, err := dst.Write(tail[:1])
	return err
}
