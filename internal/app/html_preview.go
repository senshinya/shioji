package app

import (
	"context"
	"crypto/rand"
	"errors"
	"net"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync"
	"time"

	"shioji/internal/protocol"
)

const htmlPreviewIdle = 30 * time.Minute

type previewKey struct {
	device, workspace, session, entry string
}

// Owned by the device controller. Changing the visible conversation or
// reconnecting its event feed must not cancel a browser's media streams.
type htmlPreviews struct {
	mu     sync.Mutex
	pages  map[previewKey]*htmlPreview
	closed bool
}

type htmlPreview struct {
	key          previewKey
	target       AttachmentTarget
	host, prefix string
	server       *http.Server
	slots        chan struct{}

	mu            sync.Mutex
	refs          map[string]string
	mediaVersions map[string]string

	// Protected by htmlPreviews.mu.
	timer    *time.Timer
	lastUsed time.Time
	active   int
}

// HTMLPreviewAddress keeps the link's query and anchor without letting it
// replace the resolved file path or the preview server's private origin.
func HTMLPreviewAddress(page *url.URL, destination string) string {
	u := *page
	if dest, err := url.Parse(destination); err == nil {
		u.RawQuery, u.Fragment, u.RawFragment = dest.RawQuery, dest.Fragment, dest.RawFragment
	}
	return u.String()
}

// RemoteHTMLPreview resolves the clicked entry with the owning device before
// returning a loopback URL. The click context ends when the browser launches.
func (c *Controller) RemoteHTMLPreview(ctx context.Context, connection string, target AttachmentTarget, session, name string) (*url.URL, error) {
	if connection == "" || connection == "local" || target.DeviceID == "" || (target.dial == nil && target.SSH == nil) || !IsHTMLFile(name) {
		return nil, errors.New("远程网页所属设备不可用")
	}
	owner := c
	if c.fleet != nil {
		c.fleet.mu.RLock()
		src := c.fleet.sources[connection]
		c.fleet.mu.RUnlock()
		if src == nil || src.controller.ExpectedDeviceID != target.DeviceID {
			return nil, errors.New("远程网页所属设备已更改")
		}
		owner = src.controller
		// Resolve the active route and private Tailnet bridge on every dial.
		if owner.paths != nil {
			target.dial = owner.paths.dialStream
		}
	}
	if target.dial == nil {
		ssh := *target.SSH
		target.dial = func(ctx context.Context) (net.Conn, error) {
			routed, err := c.TailnetSSH(ssh)
			if err != nil {
				return nil, err
			}
			return routed.Dial(ctx)
		}
	}
	client, err := previewClient(ctx, target)
	if err != nil {
		return nil, err
	}
	defer client.Close()
	meta, err := resolveLinkedFile(ctx, client, protocol.FileResourceQuery{
		WorkspaceID: target.WorkspaceID, SessionID: session, Path: name, PreviewEntry: name,
	})
	if err != nil {
		return nil, err
	}
	if !IsHTMLFile(meta.Path) || path.Clean(meta.Path) != meta.Path || path.Base(meta.Path) != meta.Name {
		return nil, errors.New("设备返回了无效的网页路径")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	key := previewKey{target.DeviceID, target.WorkspaceID, session, meta.Path}
	return owner.htmlPreviews.open(key, target)
}

func previewClient(ctx context.Context, target AttachmentTarget) (*protocol.Client, error) {
	client, err := target.connect(ctx)
	if err != nil {
		return nil, err
	}
	if client.Minor < protocol.HTMLPreviewMinor || client.AttachmentStreamVersion < protocol.AttachmentStreamVersion {
		client.Close()
		return nil, errors.New("请先更新此设备的执行服务以预览远程网页")
	}
	return client, nil
}

func (m *htmlPreviews) open(key previewKey, target AttachmentTarget) (*url.URL, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil, context.Canceled
	}
	p := m.pages[key]
	if p == nil {
		ln, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			return nil, err
		}
		p = &htmlPreview{key: key, target: target, host: ln.Addr().String(), prefix: "/" + rand.Text() + "/", slots: make(chan struct{}, 8)}
		p.server = &http.Server{
			ReadHeaderTimeout: 5 * time.Second, IdleTimeout: time.Minute, MaxHeaderBytes: 32 << 10,
			Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				m.serve(p, w, r)
			}),
		}
		if m.pages == nil {
			m.pages = make(map[previewKey]*htmlPreview)
		}
		m.pages[key] = p
		p.timer = time.AfterFunc(htmlPreviewIdle, func() { m.expire(p) })
		go p.server.Serve(ln)
	}
	p.lastUsed = time.Now()
	return &url.URL{Scheme: "http", Host: p.host, Path: p.prefix + path.Base(key.entry)}, nil
}

func (m *htmlPreviews) expire(p *htmlPreview) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.pages[p.key] != p {
		return
	}
	if p.active > 0 {
		p.timer.Reset(htmlPreviewIdle)
	} else if remaining := htmlPreviewIdle - time.Since(p.lastUsed); remaining > 0 {
		p.timer.Reset(remaining)
	} else {
		delete(m.pages, p.key)
		p.server.Close()
	}
}

func (m *htmlPreviews) close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closed = true
	for _, p := range m.pages {
		p.timer.Stop()
		p.server.Close()
	}
	m.pages = nil
}

func (m *htmlPreviews) serve(p *htmlPreview, w http.ResponseWriter, r *http.Request) {
	// Never put a device credential in the browser. The random capability
	// only selects this document, and must not leak to external links.
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; media-src 'self' blob: data:; font-src 'self' data:; worker-src 'none'; object-src 'none'; frame-ancestors 'none'; form-action 'none'; base-uri 'self'")
	w.Header().Set("Cache-Control", "private, no-cache")
	origin := r.Header.Get("Origin")
	site := r.Header.Get("Sec-Fetch-Site")
	rel, ok := strings.CutPrefix(r.URL.Path, p.prefix)
	if !ok || r.Host != p.host || (origin != "" && origin != "http://"+p.host) ||
		(site != "" && site != "none" && site != "same-origin") || r.Header.Get("Service-Worker") != "" ||
		rel == "" || path.Clean("/"+rel) != "/"+rel || strings.ContainsAny(rel, "\\\x00\r\n") {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	select {
	case p.slots <- struct{}{}:
		defer func() { <-p.slots }()
	case <-r.Context().Done():
		return
	}
	m.mu.Lock()
	if m.pages[p.key] != p {
		m.mu.Unlock()
		http.NotFound(w, r)
		return
	}
	p.active++
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		p.active--
		p.lastUsed = time.Now()
		m.mu.Unlock()
	}()
	p.serveFile(w, r, rel)
}
