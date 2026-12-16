package app

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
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

const (
	artideckProxyCookieName = "shioji_artideck_auth"
	artideckProxyHeaderName = "X-Shioji-Proxy-Token"
	artideckProxyAuthPath   = "/_shioji_auth"
	maxArtideckWSConns      = 16
	maxArtideckContentCaps  = 64
)

type artideckSandboxCapContextKey struct{}

// artideckContentCap extracts the capability token from an Artideck sandboxed
// content path (/c/<cap>/<rest>). Upstream serves board HTML under
// `CSP: sandbox allow-scripts` (opaque origin `null`), so subresources under
// the same capability path cannot send SameSite=Strict proxy cookies or a
// same-origin Sec-Fetch-Site header.
func artideckContentCap(p string) (string, bool) {
	if !strings.HasPrefix(p, "/c/") {
		return "", false
	}
	rest := p[len("/c/"):]
	capToken, tail, ok := strings.Cut(rest, "/")
	if !ok || tail == "" || len(capToken) < 16 || len(capToken) > 128 {
		return "", false
	}
	for i := 0; i < len(capToken); i++ {
		c := capToken[i]
		isAlphaNum := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
		if !isAlphaNum && c != '-' && c != '_' {
			return "", false
		}
	}
	return capToken, true
}

// ArtideckOpenInput asks the controller to ensure the owning device's Artideck
// Hub (or Live Preview) is running, bind a local 127.0.0.1 reverse proxy tunnel
// over the active transport (local, SSH, or embedded Tailnet), and return a
// key-free localhost URL safe for embedding in MyGo ui.WebView.
type ArtideckOpenInput struct {
	ConnectionID string `json:"connectionId,omitempty"`
	DeviceID     string `json:"deviceId,omitempty"`
	WorkspaceID  string `json:"workspaceId,omitempty"`
	SessionID    string `json:"sessionId,omitempty"`
	ProjectDir   string `json:"projectDir,omitempty"`
	Artifact     string `json:"artifact,omitempty"`
	Path         string `json:"path,omitempty"`
	Page         string `json:"page,omitempty"`
	PreviewURL   string `json:"previewUrl,omitempty"`
	PreviewID    string `json:"previewId,omitempty"`
	Restart      bool   `json:"restart,omitempty"`
}

// ArtideckOpenResult intentionally omits the upstream Artideck secret key.
// The loopback proxy attaches key/at transparently on upstream requests after
// authenticating the local viewer.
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
	Label      string // Optional plain-text label captured from Markdown [label](url).
}

// ArtideckLinkKey returns a stable deduplication and UI identity key for a
// recognized Artideck link, distinguishing explicit page targets.
func ArtideckLinkKey(m ArtideckLinkMatch) string {
	key := m.Kind + ":" + m.ArtifactID
	if m.Page != "" {
		key += ":" + m.Page
	}
	return key
}

// ArtideckCardShowsHero reports whether a card kind reserves a fixed-height
// visual preview hero from frame 1 so image hydration never shifts layout height.
// Document, verify, preview, and Cloud links stay compact 2-row cards.
func ArtideckCardShowsHero(kind string, cloud bool) bool {
	if cloud {
		return false
	}
	switch kind {
	case "artboard", "whiteboard", "slides", "report", "storyboard", "html":
		return true
	}
	return false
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

// SanitizeArtideckDisplayURL removes secret ?key= / ?at= / ?t= query parameters
// before rendering or copying any Artideck link in the UI or logs.
func SanitizeArtideckDisplayURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return raw
	}
	if u.Path == artideckProxyAuthPath {
		if next := u.Query().Get("next"); strings.HasPrefix(next, "/") && !strings.HasPrefix(next, "//") {
			if nextURL, err := url.Parse(next); err == nil {
				u.Path = nextURL.Path
				u.RawQuery = nextURL.RawQuery
				u.Fragment = nextURL.Fragment
			}
		}
	}
	q := u.Query()
	if q.Has("key") || q.Has("at") || q.Has("t") {
		q.Del("key")
		q.Del("at")
		q.Del("t")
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
	key          string
	connKey      string
	deviceID     string
	hubPort      int
	authToken    string
	proxyPort    int
	expectedHost string
	expectedOrig string

	mu        sync.RWMutex
	hubKey    string
	dial      artideckDialFunc
	listener  net.Listener
	server    *http.Server
	transport *http.Transport
	proxy     *httputil.ReverseProxy

	wsMu    sync.Mutex
	wsConns map[net.Conn]struct{}

	capMu     sync.RWMutex
	capOrder  []string
	capTokens map[string]struct{}

	life      context.Context
	ctx       context.Context
	cancel    context.CancelFunc
	stopWatch func() bool
	closeOnce sync.Once
}

// ArtideckProxyManager owns loopback HTTP+WebSocket reverse proxies mapping
// authenticated local 127.0.0.1:<ephemeral> viewers to each device's
// 127.0.0.1:<hubPort>.
type ArtideckProxyManager struct {
	mu      sync.Mutex
	entries map[string]*artideckProxyEntry
	closed  bool
}

func randomArtideckProxyToken() (string, error) {
	var buf [32]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf[:]), nil
}

// Ensure creates or reuses an authenticated loopback proxy bound to the given
// device connection lifetime and Hub port, returning (proxyPort, authToken).
// If the Hub port or parent lifetime changed for the same connection/device,
// the previous listener and active connections are closed cleanly.
func (m *ArtideckProxyManager) Ensure(parent context.Context, connKey, deviceID string, hubPort int, hubKey string, dial artideckDialFunc) (int, string, error) {
	if hubPort <= 0 || hubPort > 65535 {
		return 0, "", errors.New("Artideck Hub 端口无效")
	}
	if dial == nil {
		return 0, "", errors.New("Artideck 隧道拨号器未就绪")
	}
	if parent == nil {
		parent = context.Background()
	}
	if parent.Err() != nil {
		return 0, "", parent.Err()
	}
	entryKey := connKey + "|" + deviceID

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return 0, "", errors.New("Artideck 代理服务已关闭")
	}
	if m.entries == nil {
		m.entries = map[string]*artideckProxyEntry{}
	}
	var stale *artideckProxyEntry
	if existing := m.entries[entryKey]; existing != nil {
		if existing.hubPort == hubPort && existing.life == parent && existing.ctx.Err() == nil {
			existing.mu.Lock()
			if hubKey != "" {
				existing.hubKey = hubKey
			}
			existing.dial = dial
			existing.mu.Unlock()
			existing.transport.CloseIdleConnections()
			port, token := existing.proxyPort, existing.authToken
			m.mu.Unlock()
			return port, token, nil
		}
		stale = existing
		delete(m.entries, entryKey)
	}

	token, err := randomArtideckProxyToken()
	if err != nil {
		m.mu.Unlock()
		if stale != nil {
			go stale.close()
		}
		return 0, "", fmt.Errorf("无法生成 Artideck 代理令牌：%w", err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		m.mu.Unlock()
		if stale != nil {
			go stale.close()
		}
		return 0, "", fmt.Errorf("无法创建本机 Artideck 环回代理：%w", err)
	}

	proxyPort := ln.Addr().(*net.TCPAddr).Port
	ctx, cancel := context.WithCancel(parent)
	entry := &artideckProxyEntry{
		key:          entryKey,
		connKey:      connKey,
		deviceID:     deviceID,
		hubPort:      hubPort,
		authToken:    token,
		proxyPort:    proxyPort,
		expectedHost: fmt.Sprintf("127.0.0.1:%d", proxyPort),
		expectedOrig: fmt.Sprintf("http://127.0.0.1:%d", proxyPort),
		hubKey:       hubKey,
		dial:         dial,
		listener:     ln,
		wsConns:      map[net.Conn]struct{}{},
		capTokens:    map[string]struct{}{},
		life:         parent,
		ctx:          ctx,
		cancel:       cancel,
	}
	entry.transport = &http.Transport{
		DialContext: func(dialCtx context.Context, _, _ string) (net.Conn, error) {
			_, dialFn := entry.snapshot()
			return dialFn(dialCtx)
		},
		MaxIdleConns:          16,
		MaxIdleConnsPerHost:   8,
		MaxConnsPerHost:       8,
		IdleConnTimeout:       30 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
	}
	upstreamHost := fmt.Sprintf("127.0.0.1:%d", hubPort)
	entry.proxy = &httputil.ReverseProxy{
		Director: func(req *http.Request) {
			curKey, _ := entry.snapshot()
			sandboxCap, _ := req.Context().Value(artideckSandboxCapContextKey{}).(bool)
			req.URL.Scheme = "http"
			req.URL.Host = upstreamHost
			req.Host = upstreamHost
			// The Hub checks Origin against its own listener, not the viewer's port.
			if !sandboxCap && req.Header.Get("Origin") == entry.expectedOrig {
				req.Header.Set("Origin", "http://"+upstreamHost)
			}
			stripProxyAuthHeaders(req)
			// Never attach the upstream hubKey to capability-scoped sandboxed
			// subresource requests; upstream authenticates /c/<cap>/... solely
			// by the capability token in the path.
			if curKey != "" && !sandboxCap {
				q := req.URL.Query()
				if q.Get("key") == "" {
					q.Set("key", curKey)
				}
				if strings.HasPrefix(req.URL.Path, "/ws") && q.Get("at") == "" {
					q.Set("at", curKey)
				}
				req.URL.RawQuery = q.Encode()
			}
		},
		Transport: entry.transport,
		ModifyResponse: func(resp *http.Response) error {
			if loc := resp.Header.Get("Location"); loc != "" {
				resp.Header.Set("Location", sanitizeProxyLocation(loc))
			}
			sandboxCap := false
			if resp.Request != nil {
				sandboxCap, _ = resp.Request.Context().Value(artideckSandboxCapContextKey{}).(bool)
			}
			// Never expose wildcard or cross-origin CORS from upstream Hub through
			// the loopback proxy, except non-credentialed ACAO:* on sandboxed
			// /c/<cap>/... content assets required by opaque-origin iframes
			// (ES modules / <ryugi-icon> fetch under CSP: sandbox allow-scripts).
			if acao := strings.TrimSpace(resp.Header.Get("Access-Control-Allow-Origin")); acao != "" && acao != entry.expectedOrig {
				resp.Header.Del("Access-Control-Allow-Credentials")
				if !(sandboxCap && acao == "*") {
					resp.Header.Del("Access-Control-Allow-Origin")
				}
			}
			return nil
		},
		ErrorHandler: func(rw http.ResponseWriter, _ *http.Request, err error) {
			http.Error(rw, "Artideck tunnel unavailable: "+err.Error(), http.StatusBadGateway)
		},
	}
	entry.server = &http.Server{
		Handler:           entry,
		ReadHeaderTimeout: 15 * time.Second,
	}
	entry.stopWatch = context.AfterFunc(parent, func() {
		m.removeAndClose(entryKey, entry)
	})
	m.entries[entryKey] = entry
	m.mu.Unlock()

	if stale != nil {
		go stale.close()
	}
	go func() {
		_ = entry.server.Serve(ln)
	}()
	return proxyPort, token, nil
}

// BuildArtideckProxyURL constructs the initial loopback bootstrap URL that
// exchanges the per-entry token for an HttpOnly SameSite=Strict cookie and
// redirects cleanly to targetPath (keeping credentials out of the address bar).
func BuildArtideckProxyURL(proxyPort int, authToken, targetPath, page string) string {
	if targetPath == "" || !strings.HasPrefix(targetPath, "/") || strings.HasPrefix(targetPath, "//") {
		targetPath = "/"
	}
	next := targetPath
	if page != "" {
		sep := "?"
		if strings.Contains(next, "?") {
			sep = "&"
		}
		next += sep + "page=" + url.QueryEscape(page)
	}
	q := url.Values{}
	q.Set("t", authToken)
	q.Set("next", next)
	return fmt.Sprintf("http://127.0.0.1:%d%s?%s", proxyPort, artideckProxyAuthPath, q.Encode())
}

func (m *ArtideckProxyManager) removeAndClose(entryKey string, target *artideckProxyEntry) {
	m.mu.Lock()
	if m.entries != nil && m.entries[entryKey] == target {
		delete(m.entries, entryKey)
	}
	m.mu.Unlock()
	target.close()
}

// CloseConnection tears down any Artideck proxy listeners belonging to connKey.
func (m *ArtideckProxyManager) CloseConnection(connKey string) {
	m.mu.Lock()
	var victims []*artideckProxyEntry
	for k, e := range m.entries {
		if e.connKey == connKey {
			victims = append(victims, e)
			delete(m.entries, k)
		}
	}
	m.mu.Unlock()
	for _, e := range victims {
		e.close()
	}
}

// CloseDevice tears down any Artideck proxy listeners belonging to deviceID.
func (m *ArtideckProxyManager) CloseDevice(deviceID string) {
	if deviceID == "" {
		return
	}
	m.mu.Lock()
	var victims []*artideckProxyEntry
	for k, e := range m.entries {
		if e.deviceID == deviceID {
			victims = append(victims, e)
			delete(m.entries, k)
		}
	}
	m.mu.Unlock()
	for _, e := range victims {
		e.close()
	}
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
		e.close()
	}
}

func (e *artideckProxyEntry) close() {
	e.closeOnce.Do(func() {
		if e.stopWatch != nil {
			e.stopWatch()
		}
		e.cancel()
		_ = e.listener.Close()
		if e.transport != nil {
			e.transport.CloseIdleConnections()
		}
		e.wsMu.Lock()
		for conn := range e.wsConns {
			_ = conn.Close()
		}
		clear(e.wsConns)
		e.wsMu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		_ = e.server.Shutdown(ctx)
		cancel()
	})
}

func (e *artideckProxyEntry) snapshot() (string, artideckDialFunc) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.hubKey, e.dial
}

func (e *artideckProxyEntry) tokenMatches(candidate string) bool {
	if candidate == "" || e.authToken == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(candidate), []byte(e.authToken)) == 1
}

func (e *artideckProxyEntry) hasValidCookie(r *http.Request) bool {
	c, err := r.Cookie(artideckProxyCookieName)
	return err == nil && e.tokenMatches(c.Value)
}

func (e *artideckProxyEntry) hasValidHeaderToken(r *http.Request) bool {
	return e.tokenMatches(r.Header.Get(artideckProxyHeaderName))
}

func (e *artideckProxyEntry) isAuthorized(r *http.Request) bool {
	return e.hasValidCookie(r) || e.hasValidHeaderToken(r)
}

func (e *artideckProxyEntry) rememberContentCap(capToken string) {
	if capToken == "" {
		return
	}
	e.capMu.Lock()
	defer e.capMu.Unlock()
	if e.capTokens == nil {
		e.capTokens = map[string]struct{}{}
	}
	if _, exists := e.capTokens[capToken]; exists {
		return
	}
	for len(e.capOrder) >= maxArtideckContentCaps {
		evicted := e.capOrder[0]
		e.capOrder = e.capOrder[1:]
		delete(e.capTokens, evicted)
	}
	e.capOrder = append(e.capOrder, capToken)
	e.capTokens[capToken] = struct{}{}
}

func (e *artideckProxyEntry) isAllowedContentCap(capToken string) bool {
	if capToken == "" {
		return false
	}
	e.capMu.RLock()
	defer e.capMu.RUnlock()
	_, ok := e.capTokens[capToken]
	return ok
}

func (e *artideckProxyEntry) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// 1. Strict Host validation prevents DNS rebinding attacks.
	if r.Host != e.expectedHost {
		http.Error(w, "forbidden host", http.StatusForbidden)
		return
	}

	// 2. Bootstrap route exchanges per-entry token for an HttpOnly SameSite=Strict cookie.
	if r.URL.Path == artideckProxyAuthPath {
		e.serveAuthBootstrap(w, r)
		return
	}

	origin := strings.TrimSpace(r.Header.Get("Origin"))
	secFetchSite := strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")))

	// 3. Allow read-only subresource requests from sandboxed Artideck board iframes
	//    (CSP: sandbox allow-scripts -> opaque origin "null", Sec-Fetch-Site: cross-site,
	//    and/or omitted SameSite=Strict cookie) ONLY for capability tokens previously
	//    observed on an authenticated same-origin request to this proxy. Upstream
	//    hubKey is NOT attached to these requests.
	if !isWebSocketUpgrade(r) && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
		if capToken, ok := artideckContentCap(r.URL.Path); ok {
			isOpaqueOrigin := origin == "" || origin == "null"
			needsSandboxPass := !e.isAuthorized(r) || origin == "null" || secFetchSite == "cross-site" || secFetchSite == "same-site"
			if isOpaqueOrigin && needsSandboxPass && e.isAllowedContentCap(capToken) {
				req := r.WithContext(context.WithValue(r.Context(), artideckSandboxCapContextKey{}, true))
				e.proxy.ServeHTTP(w, req)
				return
			}
		}
	}

	// 4. Reject cross-origin / cross-site requests before touching upstream credentials.
	if secFetchSite == "cross-site" || secFetchSite == "same-site" {
		http.Error(w, "forbidden cross-site request", http.StatusForbidden)
		return
	}

	if isWebSocketUpgrade(r) {
		// WebSocket upgrades MUST come from our exact loopback origin (or carry explicit
		// proxy token header with no Origin for non-browser programmatic clients).
		if origin != "" {
			if origin != e.expectedOrig {
				http.Error(w, "forbidden websocket origin", http.StatusForbidden)
				return
			}
		} else if !e.hasValidHeaderToken(r) {
			http.Error(w, "missing websocket origin", http.StatusForbidden)
			return
		}
		if !e.isAuthorized(r) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		hubKey, dialFn := e.snapshot()
		e.serveWebSocket(w, r, hubKey, dialFn)
		return
	}

	if origin != "" && origin != e.expectedOrig {
		http.Error(w, "forbidden origin", http.StatusForbidden)
		return
	}
	if !e.isAuthorized(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	if capToken, ok := artideckContentCap(r.URL.Path); ok {
		e.rememberContentCap(capToken)
	}

	e.proxy.ServeHTTP(w, r)
}

func (e *artideckProxyEntry) serveAuthBootstrap(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if sfs := strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site"))); sfs == "cross-site" || sfs == "same-site" {
		http.Error(w, "forbidden cross-site bootstrap", http.StatusForbidden)
		return
	}
	if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" && origin != e.expectedOrig {
		http.Error(w, "forbidden origin", http.StatusForbidden)
		return
	}
	if !e.tokenMatches(r.URL.Query().Get("t")) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	next := r.URL.Query().Get("next")
	if next == "" || !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") || strings.HasPrefix(next, "/\\") {
		next = "/"
	}
	http.SetCookie(w, &http.Cookie{
		Name:     artideckProxyCookieName,
		Value:    e.authToken,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
	})
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, next, http.StatusFound)
}

func stripProxyAuthHeaders(req *http.Request) {
	req.Header.Del(artideckProxyHeaderName)
	cookies := req.Cookies()
	if len(cookies) == 0 {
		return
	}
	kept := make([]string, 0, len(cookies))
	removed := false
	for _, c := range cookies {
		if c.Name == artideckProxyCookieName {
			removed = true
			continue
		}
		kept = append(kept, c.String())
	}
	if removed {
		if len(kept) == 0 {
			req.Header.Del("Cookie")
		} else {
			req.Header.Set("Cookie", strings.Join(kept, "; "))
		}
	}
}

func sanitizeProxyLocation(loc string) string {
	u, err := url.Parse(loc)
	if err != nil {
		return loc
	}
	q := u.Query()
	if q.Has("key") || q.Has("at") {
		q.Del("key")
		q.Del("at")
		u.RawQuery = q.Encode()
	}
	return u.String()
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

func (e *artideckProxyEntry) trackWS(c1, c2 net.Conn) bool {
	e.wsMu.Lock()
	defer e.wsMu.Unlock()
	if e.ctx.Err() != nil || len(e.wsConns)/2 >= maxArtideckWSConns {
		return false
	}
	e.wsConns[c1] = struct{}{}
	e.wsConns[c2] = struct{}{}
	return true
}

func (e *artideckProxyEntry) untrackWS(c1, c2 net.Conn) {
	e.wsMu.Lock()
	delete(e.wsConns, c1)
	delete(e.wsConns, c2)
	e.wsMu.Unlock()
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

	if !e.trackWS(clientConn, upstream) {
		return
	}
	defer e.untrackWS(clientConn, upstream)

	// Rewrite request URI with hub auth token and upstream loopback host only after
	// inbound Host, Origin, and viewer auth checks have passed.
	reqCopy := r.Clone(r.Context())
	stripProxyAuthHeaders(reqCopy)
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
	_ = upstream.SetWriteDeadline(time.Now().Add(10 * time.Second))
	if err := reqCopy.Write(upstream); err != nil {
		return
	}
	if clientBuf != nil && clientBuf.Reader.Buffered() > 0 {
		if _, err := io.CopyN(upstream, clientBuf.Reader, int64(clientBuf.Reader.Buffered())); err != nil {
			return
		}
	}
	_ = upstream.SetWriteDeadline(time.Time{})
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
		c.fleet.mu.Lock()
		source = c.fleet.sources[connKey]
		c.fleet.mu.Unlock()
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

	// Determine whether owner talks to a remote device rather than assuming connKey == "local"
	// (iOS/iPadOS runs standalone non-fleet Controllers whose ActiveConnection is empty).
	isRemote := owner.paths != nil || owner.Dial != nil || owner.configuredSSH() != nil || (c.fleet != nil && connKey != "local")

	callCtx := ctx
	if job.Context != nil {
		callCtx = job.Context
	}

	go func() {
		rpcCtx, cancel := context.WithTimeout(callCtx, 55*time.Second)
		defer cancel()

		var hubPort, listenerPort int
		var hubKey, hubPath, artifactID, version string

		if strings.TrimSpace(in.PreviewURL) != "" {
			prevRes, err := callOwnerRPC[protocol.ArtideckPreviewResult](rpcCtx, owner, connKey, "artideck.preview.open", protocol.ArtideckPreviewInput{
				WorkspaceID: in.WorkspaceID,
				SessionID:   in.SessionID,
				ProjectDir:  in.ProjectDir,
				URL:         in.PreviewURL,
				ID:          in.PreviewID,
			})
			if err != nil {
				c.finishArtideckJob(ctx, job, nil, err)
				return
			}
			listenerPort = prevRes.ListenerPort
			hubPort, hubKey, hubPath = prevRes.Port, prevRes.Key, prevRes.Path
		} else {
			hubRes, err := callOwnerRPC[protocol.ArtideckHubResult](rpcCtx, owner, connKey, "artideck.hub.ensure", protocol.ArtideckHubInput{
				WorkspaceID: in.WorkspaceID,
				SessionID:   in.SessionID,
				ProjectDir:  in.ProjectDir,
				Artifact:    in.Artifact,
				Restart:     in.Restart,
			})
			if err != nil {
				c.finishArtideckJob(ctx, job, nil, err)
				return
			}
			listenerPort = hubRes.ListenerPort
			hubPort, hubKey, hubPath, artifactID, version = hubRes.Port, hubRes.Key, hubRes.Path, hubRes.ArtifactID, hubRes.Version
		}

		if listenerPort == 0 {
			listenerPort = hubPort // Older workers expose only the Hub port.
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
		if !isRemote {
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

		proxyPort, authToken, err := c.artideckProxies.Ensure(life, connKey, deviceID, hubPort, hubKey, dial)
		if err != nil {
			c.finishArtideckJob(ctx, job, nil, err)
			return
		}
		proxyURL := BuildArtideckProxyURL(proxyPort, authToken, hubPath, in.Page)
		res := ArtideckOpenResult{
			ConnectionID: connKey,
			ProxyURL:     proxyURL,
			ProxyPort:    proxyPort,
			HubPort:      listenerPort,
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
