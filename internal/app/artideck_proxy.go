package app

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"time"

	"shioji/internal/portforward"
	"shioji/internal/protocol"
)

// ArtideckOpenInput asks the controller to ensure the owning device's Artideck
// Hub (or Live Preview) is running, bind a local 127.0.0.1 reverse proxy tunnel
// over the active transport (local, SSH, or embedded Tailnet), and return a
// key-free localhost URL safe for embedding in MyGo ui.WebView.
type ArtideckOpenInput struct {
	ConnectionID string `json:"connectionId,omitempty"`
	DeviceID     string `json:"deviceId,omitempty"`
	WorkspaceID  string `json:"workspaceId,omitempty"`
	ProjectDir   string `json:"projectDir,omitempty"`
	Artifact     string `json:"artifact,omitempty"`
	Path         string `json:"path,omitempty"`
	Page         string `json:"page,omitempty"`
	PreviewURL   string `json:"previewUrl,omitempty"`
	PreviewID    string `json:"previewId,omitempty"`
	Restart      bool   `json:"restart,omitempty"`
}

// ArtideckOpenResult intentionally omits the upstream Artideck secret key.
// The loopback proxy attaches key/at transparently on upstream requests.
type ArtideckOpenResult struct {
	ConnectionID string `json:"connectionId"`
	ProxyURL     string `json:"proxyUrl"`
	ProxyPort    int    `json:"proxyPort"`
	HubPort      int    `json:"hubPort"`
	Artifact     string `json:"artifact,omitempty"`
	ArtifactID   string `json:"artifactId,omitempty"`
	Path         string `json:"path,omitempty"`
	Version      string `json:"version,omitempty"`
}

// ArtideckLinkMatch describes a recognized Artideck URL found in a transcript
// or user interaction.
type ArtideckLinkMatch struct {
	Kind       string // "artboard", "document", "verify", "whiteboard", "html", "slides", "report", "storyboard", "preview", "cloud"
	ArtifactID string
	Path       string
	Page       string
	Cloud      bool
	DisplayURL string
}

var artideckPathKinds = map[string]bool{
	"artboard":   true,
	"document":   true,
	"verify":     true,
	"whiteboard": true,
	"html":       true,
	"slides":     true,
	"report":     true,
	"storyboard": true,
	"preview":    true,
}

// SanitizeArtideckDisplayURL removes the secret ?key= / ?at= query parameters
// before rendering any Artideck link in the UI or logs.
func SanitizeArtideckDisplayURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return raw
	}
	q := u.Query()
	if q.Has("key") || q.Has("at") {
		q.Del("key")
		q.Del("at")
		u.RawQuery = q.Encode()
	}
	return u.String()
}

// MatchArtideckLink classifies a URL against the owning device's Artideck Hub
// identity (and Artideck Cloud origin). Arbitrary localhost dev servers such as
// localhost:3000 are never misclassified as Artideck artifact links.
func MatchArtideckLink(raw string, status protocol.ArtideckStatus) (ArtideckLinkMatch, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return ArtideckLinkMatch{}, false
	}
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	segs := strings.Split(strings.Trim(u.Path, "/"), "/")

	// Cloud artifact links (e.g. https://artideck.dev/a/<id>).
	cloudHost := "artideck.dev"
	if status.CloudOrigin != "" {
		if cu, err := url.Parse(status.CloudOrigin); err == nil && cu.Hostname() != "" {
			cloudHost = strings.ToLower(cu.Hostname())
		}
	}
	if host == cloudHost && len(segs) >= 2 && segs[0] == "a" && segs[1] != "" {
		return ArtideckLinkMatch{
			Kind:       "cloud",
			ArtifactID: segs[1],
			Path:       u.Path,
			Page:       u.Query().Get("page"),
			Cloud:      true,
			DisplayURL: SanitizeArtideckDisplayURL(raw),
		}, true
	}

	// Local / LAN Hub artifact links: require recognized artifact path AND
	// matching hub host/port (or standard Artideck ports 27319-27321).
	if len(segs) < 2 || !artideckPathKinds[segs[0]] || segs[1] == "" {
		return ArtideckLinkMatch{}, false
	}
	portOK := false
	if status.HubPort > 0 && port == fmt.Sprintf("%d", status.HubPort) {
		portOK = true
	} else if port == "27319" || port == "27320" || port == "27321" {
		portOK = true
	}
	if !portOK {
		return ArtideckLinkMatch{}, false
	}
	hostOK := host == "127.0.0.1" || host == "localhost" || host == "::1"
	if !hostOK && status.HubURLHost != "" && host == strings.ToLower(status.HubURLHost) {
		hostOK = true
	}
	if !hostOK && status.HubHost != "" && status.HubHost != "0.0.0.0" && host == strings.ToLower(status.HubHost) {
		hostOK = true
	}
	// Also recognize links carrying Artideck's ?key= query on a private LAN IP.
	if !hostOK && u.Query().Get("key") != "" {
		if ip := net.ParseIP(host); ip != nil && (ip.IsPrivate() || ip.IsLoopback()) {
			hostOK = true
		}
	}
	if !hostOK {
		return ArtideckLinkMatch{}, false
	}
	return ArtideckLinkMatch{
		Kind:       segs[0],
		ArtifactID: segs[1],
		Path:       "/" + segs[0] + "/" + segs[1],
		Page:       u.Query().Get("page"),
		DisplayURL: SanitizeArtideckDisplayURL(raw),
	}, true
}

type artideckDialFunc func(context.Context) (net.Conn, error)

type artideckProxyEntry struct {
	key        string
	hubPort    int
	mu         sync.RWMutex
	hubKey     string
	dial       artideckDialFunc
	listener   net.Listener
	server     *http.Server
	proxyPort  int
	ctx        context.Context
	cancel     context.CancelFunc
}

// ArtideckProxyManager owns loopback HTTP+WebSocket reverse proxies mapping
// local 127.0.0.1:<ephemeral> to each device's 127.0.0.1:<hubPort>.
type ArtideckProxyManager struct {
	mu      sync.Mutex
	entries map[string]*artideckProxyEntry
	closed  bool
}

func (m *ArtideckProxyManager) Ensure(parent context.Context, connKey string, hubPort int, hubKey string, dial artideckDialFunc) (int, error) {
	if hubPort <= 0 {
		return 0, errors.New("Artideck Hub 端口无效")
	}
	if dial == nil {
		return 0, errors.New("Artideck 隧道拨号器未就绪")
	}
	mapKey := fmt.Sprintf("%s:%d", connKey, hubPort)
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return 0, errors.New("Artideck 代理服务已关闭")
	}
	if m.entries == nil {
		m.entries = map[string]*artideckProxyEntry{}
	}
	if existing := m.entries[mapKey]; existing != nil {
		existing.mu.Lock()
		if hubKey != "" {
			existing.hubKey = hubKey
		}
		existing.dial = dial
		existing.mu.Unlock()
		port := existing.proxyPort
		m.mu.Unlock()
		return port, nil
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		m.mu.Unlock()
		return 0, fmt.Errorf("无法创建本机 Artideck 环回代理：%w", err)
	}
	ctx, cancel := context.WithCancel(parent)
	entry := &artideckProxyEntry{
		key:       mapKey,
		hubPort:   hubPort,
		hubKey:    hubKey,
		dial:      dial,
		listener:  ln,
		proxyPort: ln.Addr().(*net.TCPAddr).Port,
		ctx:       ctx,
		cancel:    cancel,
	}
	entry.server = &http.Server{
		Handler:           entry,
		ReadHeaderTimeout: 15 * time.Second,
	}
	m.entries[mapKey] = entry
	m.mu.Unlock()

	go func() {
		_ = entry.server.Serve(ln)
	}()
	return entry.proxyPort, nil
}

func (m *ArtideckProxyManager) Close() {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	entries := m.entries
	m.entries = nil
	m.mu.Unlock()

	for _, e := range entries {
		e.cancel()
		_ = e.listener.Close()
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		_ = e.server.Shutdown(ctx)
		cancel()
	}
}

func (e *artideckProxyEntry) snapshot() (string, artideckDialFunc) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.hubKey, e.dial
}

func (e *artideckProxyEntry) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	hubKey, dialFn := e.snapshot()
	if isWebSocketUpgrade(r) {
		e.serveWebSocket(w, r, hubKey, dialFn)
		return
	}
	upstream := &url.URL{
		Scheme: "http",
		Host:   fmt.Sprintf("127.0.0.1:%d", e.hubPort),
	}
	proxy := &httputil.ReverseProxy{
		Director: func(req *http.Request) {
			req.URL.Scheme = upstream.Scheme
			req.URL.Host = upstream.Host
			req.Host = upstream.Host
			if hubKey != "" {
				q := req.URL.Query()
				if q.Get("key") == "" {
					q.Set("key", hubKey)
				}
				if strings.HasPrefix(req.URL.Path, "/ws") && q.Get("at") == "" {
					q.Set("at", hubKey)
				}
				req.URL.RawQuery = q.Encode()
			}
		},
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return dialFn(ctx)
			},
			MaxIdleConns:          16,
			IdleConnTimeout:       30 * time.Second,
			ResponseHeaderTimeout: 30 * time.Second,
		},
		ErrorHandler: func(rw http.ResponseWriter, _ *http.Request, err error) {
			http.Error(rw, "Artideck tunnel unavailable: "+err.Error(), http.StatusBadGateway)
		},
	}
	proxy.ServeHTTP(w, r)
}

func isWebSocketUpgrade(r *http.Request) bool {
	if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		return false
	}
	for _, tok := range strings.Split(r.Header.Get("Connection"), ",") {
		if strings.EqualFold(strings.TrimSpace(tok), "upgrade") {
			return true
		}
	}
	return false
}

func (e *artideckProxyEntry) serveWebSocket(w http.ResponseWriter, r *http.Request, hubKey string, dialFn artideckDialFunc) {
	hj, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "websocket hijack unsupported", http.StatusInternalServerError)
		return
	}
	dialCtx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	upstream, err := dialFn(dialCtx)
	cancel()
	if err != nil {
		http.Error(w, "Artideck websocket dial failed: "+err.Error(), http.StatusBadGateway)
		return
	}
	defer upstream.Close()

	clientConn, clientBuf, err := hj.Hijack()
	if err != nil {
		return
	}
	defer clientConn.Close()

	// Rewrite request URI with hub auth token and upstream loopback host.
	reqCopy := r.Clone(r.Context())
	q := reqCopy.URL.Query()
	if hubKey != "" {
		if q.Get("at") == "" {
			q.Set("at", hubKey)
		}
		if q.Get("key") == "" {
			q.Set("key", hubKey)
		}
	}
	reqCopy.URL.RawQuery = q.Encode()
	reqCopy.Host = fmt.Sprintf("127.0.0.1:%d", e.hubPort)
	reqCopy.Header.Set("Origin", fmt.Sprintf("http://127.0.0.1:%d", e.hubPort))
	if err := reqCopy.Write(upstream); err != nil {
		return
	}

	// Flush any buffered bytes from the client before relaying raw TCP.
	if clientBuf != nil && clientBuf.Reader.Buffered() > 0 {
		if _, err := io.CopyN(upstream, clientBuf.Reader, int64(clientBuf.Reader.Buffered())); err != nil {
			return
		}
	}
	_ = portforward.Relay(e.ctx, clientConn, upstream)
}

func isArtideckProxyJob(method string) bool {
	return method == "$artideck.open"
}

func (c *Controller) finishArtideckJob(ctx context.Context, job Job, body json.RawMessage, err error) {
	if job.Apply != nil {
		c.postContext(ctx, func(m *Model) {
			job.Apply(m, body, err)
		})
	} else if err != nil {
		c.postContext(ctx, func(m *Model) { m.Error = err.Error() })
	}
}

func (c *Controller) runArtideckJob(ctx context.Context, job Job) {
	in, ok := job.Input.(ArtideckOpenInput)
	if !ok {
		c.finishArtideckJob(ctx, job, nil, errors.New("Artideck 打开参数无效"))
		return
	}
	connKey := in.ConnectionID
	if connKey == "" {
		connKey = job.ConnectionID
	}
	if connKey == "" {
		connKey = "local"
	}

	source := &deviceSource{ctx: ctx, controller: c}
	if c.fleet != nil {
		source = c.fleet.sources[connKey]
	}
	if source == nil || source.controller == nil {
		c.finishArtideckJob(ctx, job, nil, errors.New("目标设备尚未连接，无法打开 Artideck"))
		return
	}
	owner, life := source.controller, source.ctx
	deviceID := in.DeviceID
	if deviceID == "" {
		deviceID = owner.ExpectedDeviceID
	}

	callCtx := ctx
	if job.Context != nil {
		callCtx = job.Context
	}

	go func() {
		rpcCtx, cancel := context.WithTimeout(callCtx, 30*time.Second)
		defer cancel()

		var hubPort int
		var hubKey, hubPath, artifactID, version string

		if strings.TrimSpace(in.PreviewURL) != "" {
			prevRes, err := callOwnerRPC[protocol.ArtideckPreviewResult](rpcCtx, owner, connKey, "artideck.preview.open", protocol.ArtideckPreviewInput{
				WorkspaceID: in.WorkspaceID,
				ProjectDir:  in.ProjectDir,
				URL:         in.PreviewURL,
				ID:          in.PreviewID,
			})
			if err != nil {
				c.finishArtideckJob(ctx, job, nil, err)
				return
			}
			hubPort, hubKey, hubPath = prevRes.Port, prevRes.Key, prevRes.Path
		} else {
			hubRes, err := callOwnerRPC[protocol.ArtideckHubResult](rpcCtx, owner, connKey, "artideck.hub.ensure", protocol.ArtideckHubInput{
				WorkspaceID: in.WorkspaceID,
				ProjectDir:  in.ProjectDir,
				Artifact:    in.Artifact,
				Restart:     in.Restart,
			})
			if err != nil {
				c.finishArtideckJob(ctx, job, nil, err)
				return
			}
			hubPort, hubKey, hubPath, artifactID, version = hubRes.Port, hubRes.Key, hubRes.Path, hubRes.ArtifactID, hubRes.Version
		}

		if in.Path != "" {
			hubPath = in.Path
		}
		if hubPath == "" {
			hubPath = "/"
		}
		if !strings.HasPrefix(hubPath, "/") {
			hubPath = "/" + hubPath
		}

		var dial artideckDialFunc
		if connKey == "local" {
			var nd net.Dialer
			dial = func(call context.Context) (net.Conn, error) {
				return nd.DialContext(call, "tcp", fmt.Sprintf("127.0.0.1:%d", hubPort))
			}
		} else {
			target := portforward.Target{Host: "127.0.0.1", Port: hubPort}
			dial = func(call context.Context) (net.Conn, error) {
				return owner.dialPortForwardTCP(call, life, deviceID, target)
			}
		}

		proxyPort, err := c.artideckProxies.Ensure(ctx, connKey, hubPort, hubKey, dial)
		if err != nil {
			c.finishArtideckJob(ctx, job, nil, err)
			return
		}
		proxyURL := fmt.Sprintf("http://127.0.0.1:%d%s", proxyPort, hubPath)
		if in.Page != "" {
			sep := "?"
			if strings.Contains(proxyURL, "?") {
				sep = "&"
			}
			proxyURL += sep + "page=" + url.QueryEscape(in.Page)
		}
		res := ArtideckOpenResult{
			ConnectionID: connKey,
			ProxyURL:     proxyURL,
			ProxyPort:    proxyPort,
			HubPort:      hubPort,
			Artifact:     in.Artifact,
			ArtifactID:   artifactID,
			Path:         hubPath,
			Version:      version,
		}
		raw, _ := json.Marshal(res)
		c.finishArtideckJob(ctx, job, raw, nil)
	}()
}

func callOwnerRPC[T any](ctx context.Context, owner *Controller, connKey, method string, input any) (T, error) {
	var zero T
	type reply struct {
		body json.RawMessage
		err  error
	}
	ch := make(chan reply, 1)
	accepted := owner.Do(Job{
		Context:      ctx,
		ConnectionID: connKey,
		Method:       method,
		Input:        input,
		Apply: func(_ *Model, body json.RawMessage, err error) {
			ch <- reply{body: body, err: err}
		},
	})
	if !accepted {
		return zero, errors.New("设备任务队列繁忙，请重试")
	}
	select {
	case r := <-ch:
		if r.err != nil {
			return zero, r.err
		}
		var out T
		if err := json.Unmarshal(r.body, &out); err != nil {
			return zero, err
		}
		return out, nil
	case <-ctx.Done():
		return zero, ctx.Err()
	}
}

// Keep bufio imported check happy if unused elsewhere.
var _ = bufio.NewReader
