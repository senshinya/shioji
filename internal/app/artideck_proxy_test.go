package app

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"shioji/internal/domain"
	"shioji/internal/portforward"
	"shioji/internal/protocol"
)

func TestMatchArtideckLinkAndSanitize(t *testing.T) {
	status := protocol.ArtideckStatus{
		Installed:   true,
		HubRunning:  true,
		HubPort:     27319,
		HubHost:     "0.0.0.0",
		HubURLHost:  "10.75.224.28",
		CloudOrigin: "https://artideck.dev",
	}

	m, ok := MatchArtideckLink("http://10.75.224.28:27319/artboard/3VZr10mi5ZVmvEYYT4ABC?key=secret-123&page=desktop", status)
	if !ok || m.Kind != "artboard" || m.ArtifactID != "3VZr10mi5ZVmvEYYT4ABC" || m.Path != "/artboard/3VZr10mi5ZVmvEYYT4ABC" || m.Page != "desktop" {
		t.Fatalf("unexpected match: ok=%v m=%+v", ok, m)
	}
	if strings.Contains(m.DisplayURL, "secret-123") {
		t.Fatalf("DisplayURL leaked secret key: %s", m.DisplayURL)
	}

	// Bootstrap proxy URL sanitization must strip token and restore clean path.
	cleanProxy := SanitizeArtideckDisplayURL("http://127.0.0.1:41234/_shioji_auth?t=tok-secret&next=%2Fartboard%2FABC%3Fpage%3D1")
	if strings.Contains(cleanProxy, "tok-secret") || !strings.HasSuffix(cleanProxy, "/artboard/ABC?page=1") {
		t.Fatalf("SanitizeArtideckDisplayURL failed on bootstrap URL: %s", cleanProxy)
	}

	m2, ok := MatchArtideckLink("http://127.0.0.1:27319/document/doc-1?key=abc", status)
	if !ok || m2.Kind != "document" || m2.ArtifactID != "doc-1" {
		t.Fatalf("expected localhost document match, got ok=%v m=%+v", ok, m2)
	}

	m3, ok := MatchArtideckLink("https://artideck.dev/a/pub-999", status)
	if !ok || !m3.Cloud || m3.ArtifactID != "pub-999" {
		t.Fatalf("expected cloud match, got ok=%v m=%+v", ok, m3)
	}

	// Ordinary localhost dev server URL must NOT be misclassified as an Artideck artifact.
	if _, ok := MatchArtideckLink("http://localhost:3000/artboard/demo", status); ok {
		t.Fatal("ordinary localhost:3000 URL must not match Artideck Hub")
	}
	if _, ok := MatchArtideckLink("https://example.com/document/123", status); ok {
		t.Fatal("unrelated external URL must not match Artideck")
	}
}

func TestArtideckProxyManagerSecurityPoolingAndLifecycle(t *testing.T) {
	var dialCount atomic.Int32
	wsBlocked := make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Upstream must never see Shioji's proxy auth header or cookie.
		if r.Header.Get(artideckProxyHeaderName) != "" {
			http.Error(w, "proxy header leaked", http.StatusBadRequest)
			return
		}
		if _, err := r.Cookie(artideckProxyCookieName); err == nil {
			http.Error(w, "proxy cookie leaked", http.StatusBadRequest)
			return
		}
		if r.URL.Path == "/index.js" && r.Header.Get("Origin") != "http://"+r.Host {
			http.Error(w, "Forbidden origin", http.StatusForbidden)
			return
		}
		if r.URL.Path == "/redirect" {
			w.Header().Set("Location", "/artboard/ABC?key=hub-secret-99&page=2")
			w.Header().Set("Access-Control-Allow-Origin", "*")
			w.WriteHeader(http.StatusFound)
			return
		}
		if r.URL.Path == "/ws" {
			if r.URL.Query().Get("at") != "hub-secret-99" {
				http.Error(w, "missing ws token", http.StatusUnauthorized)
				return
			}
			hj, ok := w.(http.Hijacker)
			if !ok {
				http.Error(w, "no hijack", 500)
				return
			}
			conn, rw, err := hj.Hijack()
			if err != nil {
				return
			}
			defer conn.Close()
			_, _ = rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\nPING-OK")
			_ = rw.Flush()
			<-wsBlocked
			return
		}
		if r.URL.Query().Get("key") != "hub-secret-99" {
			http.Error(w, "missing key", http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte("OK:" + r.URL.Path))
	}))
	defer func() {
		close(wsBlocked)
		upstream.Close()
	}()

	upstreamAddr := upstream.Listener.Addr().(*net.TCPAddr)
	var mgr ArtideckProxyManager
	defer mgr.Close()

	lifeCtx, lifeCancel := context.WithCancel(t.Context())
	defer lifeCancel()

	var dialer net.Dialer
	proxyPort, authToken, err := mgr.Ensure(lifeCtx, "remote-1", "dev-1", upstreamAddr.Port, "hub-secret-99", func(ctx context.Context) (net.Conn, error) {
		dialCount.Add(1)
		return dialer.DialContext(ctx, "tcp", upstreamAddr.String())
	})
	if err != nil {
		t.Fatalf("Ensure failed: %v", err)
	}

	baseURL := fmt.Sprintf("http://127.0.0.1:%d", proxyPort)
	noRedirectClient := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}

	// 1. Unauthenticated HTTP request MUST be rejected with 401.
	resp, err := noRedirectClient.Get(baseURL + "/artboard/ABC")
	if err != nil {
		t.Fatalf("unauth GET failed: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthenticated request, got %d", resp.StatusCode)
	}

	// 2. DNS rebinding / wrong Host header MUST be rejected with 403.
	req, _ := http.NewRequest(http.MethodGet, baseURL+"/artboard/ABC", nil)
	req.Host = fmt.Sprintf("evil.example:%d", proxyPort)
	req.Header.Set(artideckProxyHeaderName, authToken)
	resp, err = noRedirectClient.Do(req)
	if err != nil {
		t.Fatalf("bad-host GET failed: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for mismatched Host, got %d", resp.StatusCode)
	}

	// 3. Cross-site Origin HTTP request MUST be rejected with 403.
	req, _ = http.NewRequest(http.MethodGet, baseURL+"/artboard/ABC", nil)
	req.Header.Set(artideckProxyHeaderName, authToken)
	req.Header.Set("Origin", "https://evil.example")
	resp, err = noRedirectClient.Do(req)
	if err != nil {
		t.Fatalf("bad-origin GET failed: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-origin HTTP request, got %d", resp.StatusCode)
	}

	// 4. Cross-site WebSocket upgrade (CSWSH) MUST be rejected with 403 even with valid cookie.
	badWS, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", proxyPort))
	if err != nil {
		t.Fatal(err)
	}
	_, _ = fmt.Fprintf(badWS, "GET /ws HTTP/1.1\r\nHost: 127.0.0.1:%d\r\nOrigin: https://evil.example\r\nCookie: %s=%s\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n", proxyPort, artideckProxyCookieName, authToken)
	badLine, _ := bufio.NewReader(badWS).ReadString('\n')
	badWS.Close()
	if !strings.Contains(badLine, "403") {
		t.Fatalf("expected 403 for cross-origin WS upgrade, got %q", badLine)
	}

	// 5. Bootstrap URL exchanges token for HttpOnly SameSite=Strict cookie and redirects cleanly.
	jar, _ := cookiejar.New(nil)
	browserClient := &http.Client{Jar: jar}
	bootURL := BuildArtideckProxyURL(proxyPort, authToken, "/artboard/ABC", "")
	resp, err = browserClient.Get(bootURL)
	if err != nil {
		t.Fatalf("bootstrap GET failed: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(body) != "OK:/artboard/ABC" {
		t.Fatalf("unexpected bootstrap response: status=%d body=%q", resp.StatusCode, string(body))
	}

	// Artideck 1.151.1 validates Origin on the viewer's module requests.
	req, _ = http.NewRequest(http.MethodGet, baseURL+"/index.js", nil)
	req.Header.Set("Origin", baseURL)
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	resp, err = browserClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected authenticated viewer module to load, got %d", resp.StatusCode)
	}

	// 6. Upstream Location key stripping and wildcard CORS stripping.
	req, _ = http.NewRequest(http.MethodGet, baseURL+"/redirect", nil)
	req.Header.Set(artideckProxyHeaderName, authToken)
	resp, err = noRedirectClient.Do(req)
	if err != nil {
		t.Fatalf("redirect GET failed: %v", err)
	}
	resp.Body.Close()
	if loc := resp.Header.Get("Location"); strings.Contains(loc, "hub-secret-99") || !strings.Contains(loc, "page=2") {
		t.Fatalf("upstream Location leaked key or lost page: %q", loc)
	}
	if acao := resp.Header.Get("Access-Control-Allow-Origin"); acao != "" {
		t.Fatalf("wildcard Access-Control-Allow-Origin must be stripped, got %q", acao)
	}

	// 7. Shared http.Transport reuses connections across sequential/concurrent requests.
	dialsBefore := dialCount.Load()
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			r, e := browserClient.Get(fmt.Sprintf("%s/asset/%d", baseURL, idx))
			if e != nil {
				t.Errorf("asset %d failed: %v", idx, e)
				return
			}
			_, _ = io.Copy(io.Discard, r.Body)
			r.Body.Close()
		}(i)
	}
	wg.Wait()
	if used := dialCount.Load() - dialsBefore; used > 8 {
		t.Fatalf("expected shared http.Transport to cap/reuse dials (<=8), got %d new dials for 12 requests", used)
	}

	// 8. Authenticated same-origin WebSocket upgrade succeeds and tears down immediately when parent life cancels.
	wsConn, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", proxyPort))
	if err != nil {
		t.Fatalf("WS dial failed: %v", err)
	}
	defer wsConn.Close()
	_, _ = fmt.Fprintf(wsConn, "GET /ws?at= HTTP/1.1\r\nHost: 127.0.0.1:%d\r\nOrigin: http://127.0.0.1:%d\r\nCookie: %s=%s\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n", proxyPort, proxyPort, artideckProxyCookieName, authToken)
	br := bufio.NewReader(wsConn)
	statusLine, err := br.ReadString('\n')
	if err != nil || !strings.Contains(statusLine, "101 Switching Protocols") {
		t.Fatalf("WS upgrade failed: line=%q err=%v", statusLine, err)
	}
	for {
		line, err := br.ReadString('\n')
		if err != nil || line == "\r\n" {
			break
		}
	}
	buf := make([]byte, 7)
	if _, err := io.ReadFull(br, buf); err != nil || string(buf) != "PING-OK" {
		t.Fatalf("WS relay payload mismatch: %q err=%v", string(buf), err)
	}

	// Cancelling device lifecycle MUST tear down both listener and active WS relay immediately.
	lifeCancel()
	_ = wsConn.SetReadDeadline(time.Now().Add(2 * time.Second))
	one := make([]byte, 1)
	if _, err := wsConn.Read(one); err == nil {
		t.Fatal("expected active WS connection to close when device lifecycle canceled")
	}
	time.Sleep(50 * time.Millisecond)
	if c2, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", proxyPort), 200*time.Millisecond); err == nil {
		c2.Close()
		t.Fatal("expected proxy listener to be closed after device lifecycle cancel")
	}
}

func TestArtideckOpenUsesRemoteTCPStreamOnStandaloneNonFleetController(t *testing.T) {
	// Simulate iOS/iPadOS standalone non-fleet Controller (ActiveConnection == "", c.fleet == nil)
	// talking to a remote Mac worker via c.Dial. Verify $artideck.open dials the worker TCP stream
	// instead of dialing the client's own 127.0.0.1.
	remoteHub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("key") != "remote-hub-key" {
			http.Error(w, "bad key", http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte("REMOTE-HUB-OK:" + r.URL.Path))
	}))
	defer remoteHub.Close()
	remoteHubAddr := remoteHub.Listener.Addr().(*net.TCPAddr)

	var tcpOpenCalls atomic.Int32
	dial := func(callCtx context.Context) (net.Conn, error) {
		clientConn, serverConn := net.Pipe()
		go func() {
			defer serverConn.Close()
			stop := context.AfterFunc(callCtx, func() { serverConn.Close() })
			defer stop()
			codec, _, err := protocol.Welcome(serverConn, "remote-mac")
			if err != nil {
				return
			}
			for {
				var f protocol.Frame
				if codec.Read(&f) != nil {
					return
				}
				switch f.Method {
				case "snapshot":
					result(codec, f, domain.Snapshot{DeviceID: "remote-mac", Generation: "gen"})
				case "readiness":
					result(codec, f, domain.Readiness{State: "ready"})
				case "events.watch":
					<-callCtx.Done()
					return
				case "events":
					result(codec, f, protocol.EventPage{Generation: "gen"})
				case "artideck.hub.ensure":
					result(codec, f, protocol.ArtideckHubResult{
						Port:         remoteHubAddr.Port,
						ListenerPort: 27319,
						Key:          "remote-hub-key",
						Path:         "/artboard/REM1",
						Version:      "1.139.1",
					})
				case protocol.TCPStreamMethod:
					tcpOpenCalls.Add(1)
					var target portforward.Target
					_ = json.Unmarshal(f.Body, &target)
					up, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", target.Port))
					if err != nil {
						return
					}
					defer up.Close()
					result(codec, f, map[string]any{})
					_ = portforward.Relay(callCtx, serverConn, up)
					return
				}
			}
		}()
		return clientConn, nil
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	c := NewController("")
	c.ExpectedDeviceID = "remote-mac"
	c.Dial = dial
	go c.Run(ctx)

	m := NewModel()
	deadline := time.After(4 * time.Second)
	for !m.Connected {
		select {
		case u := <-c.Updates:
			u(m)
		case <-deadline:
			t.Fatal("standalone remote controller did not connect")
		}
	}

	opened := make(chan ArtideckOpenResult, 1)
	openErr := make(chan error, 1)
	// Intentionally pass empty ConnectionID just like iOS/iPadOS!
	c.Do(Job{
		Method: "$artideck.open",
		Input: ArtideckOpenInput{
			WorkspaceID: "ws-1",
			SessionID:   "sess-1",
			Artifact:    "artboard/demo",
		},
		Apply: func(_ *Model, body json.RawMessage, err error) {
			if err != nil {
				openErr <- err
				return
			}
			var res ArtideckOpenResult
			_ = json.Unmarshal(body, &res)
			opened <- res
		},
	})

	var res ArtideckOpenResult
	for {
		select {
		case u := <-c.Updates:
			u(m)
		case err := <-openErr:
			t.Fatalf("$artideck.open failed: %v", err)
		case res = <-opened:
			goto verify
		case <-deadline:
			t.Fatal("timed out waiting for $artideck.open")
		}
	}

verify:
	if res.HubPort != 27319 {
		t.Fatalf("expected original Hub port for link matching, got %d", res.HubPort)
	}
	jar, _ := cookiejar.New(nil)
	resp, err := (&http.Client{Jar: jar}).Get(res.ProxyURL)
	if err != nil {
		t.Fatalf("GET via mobile remote proxy failed: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || string(body) != "REMOTE-HUB-OK:/artboard/REM1" {
		t.Fatalf("unexpected remote proxy response: status=%d body=%q", resp.StatusCode, string(body))
	}
	if tcpOpenCalls.Load() == 0 {
		t.Fatal("expected $artideck.open on standalone remote Controller to dial via protocol.OpenTCP rather than local loopback")
	}
}

func TestArtideckProxyAllowsSandboxedBoardSubresources(t *testing.T) {
	const capToken = "test-cap-token-0001"
	var sawKeyOnSubresource atomic.Bool

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/c/"+capToken+"/") {
			if strings.HasSuffix(r.URL.Path, ".css") || strings.HasSuffix(r.URL.Path, ".js") {
				if r.URL.Query().Has("key") {
					sawKeyOnSubresource.Store(true)
				}
				w.Header().Set("Access-Control-Allow-Origin", "*")
				w.Header().Set("Access-Control-Allow-Credentials", "true")
				w.Header().Set("Content-Type", "text/css; charset=utf-8")
				_, _ = w.Write([]byte(":root{--bg:#fff;}"))
				return
			}
			w.Header().Set("Content-Security-Policy", "sandbox allow-scripts")
			_, _ = w.Write([]byte("<html>board</html>"))
			return
		}
		http.NotFound(w, r)
	}))
	defer upstream.Close()
	hubAddr := upstream.Listener.Addr().(*net.TCPAddr)

	lifeCtx, lifeCancel := context.WithCancel(context.Background())
	defer lifeCancel()

	var mgr ArtideckProxyManager
	defer mgr.Close()
	proxyPort, authToken, err := mgr.Ensure(lifeCtx, "local", "dev-1", hubAddr.Port, "hub-secret-99", func(ctx context.Context) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", hubAddr.String())
	})
	if err != nil {
		t.Fatalf("Ensure failed: %v", err)
	}
	baseURL := fmt.Sprintf("http://127.0.0.1:%d", proxyPort)
	client := &http.Client{}

	// 1. Unknown capability token MUST be rejected before any authenticated load.
	req, _ := http.NewRequest(http.MethodGet, baseURL+"/c/"+capToken+"/artboard/demo/pages/tokens.css", nil)
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	req.Header.Set("Origin", "null")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for unrecorded cap token with cross-site header, got %d", resp.StatusCode)
	}

	// 2. Authenticated iframe document navigation records the capability token.
	req, _ = http.NewRequest(http.MethodGet, baseURL+"/c/"+capToken+"/artboard/demo/pages/board.html", nil)
	req.Header.Set(artideckProxyHeaderName, authToken)
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for authenticated board document, got %d", resp.StatusCode)
	}

	// 3. Sandboxed opaque-origin subresource requests (tokens.css / ryugi-icons.js)
	//    without proxy cookie and with Origin: null + Sec-Fetch-Site: cross-site MUST succeed,
	//    preserve non-credentialed ACAO:*, strip ACAC, and NOT leak hubKey upstream.
	for _, tc := range []struct {
		name      string
		origin    string
		withToken bool
	}{
		{name: "no-cookie-opaque-origin", origin: "null", withToken: false},
		{name: "no-cookie-empty-origin", origin: "", withToken: false},
		{name: "with-cookie-cross-site-opaque", origin: "null", withToken: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r2, _ := http.NewRequest(http.MethodGet, baseURL+"/c/"+capToken+"/artboard/demo/pages/tokens.css", nil)
			r2.Header.Set("Sec-Fetch-Site", "cross-site")
			if tc.origin != "" {
				r2.Header.Set("Origin", tc.origin)
			}
			if tc.withToken {
				r2.Header.Set(artideckProxyHeaderName, authToken)
			}
			out, err := client.Do(r2)
			if err != nil {
				t.Fatal(err)
			}
			body, _ := io.ReadAll(out.Body)
			out.Body.Close()
			if out.StatusCode != http.StatusOK || !strings.Contains(string(body), "--bg:#fff") {
				t.Fatalf("expected 200 CSS body, got status=%d body=%q", out.StatusCode, string(body))
			}
			if acao := out.Header.Get("Access-Control-Allow-Origin"); acao != "*" {
				t.Fatalf("expected ACAO:* preserved for sandboxed subresource, got %q", acao)
			}
			if acac := out.Header.Get("Access-Control-Allow-Credentials"); acac != "" {
				t.Fatalf("expected ACAC stripped, got %q", acac)
			}
		})
	}
	if sawKeyOnSubresource.Load() {
		t.Fatal("upstream hubKey must NOT be attached to sandboxed /c/<cap>/ subresource requests")
	}

	// 4. Real external origins and mutating methods MUST still be rejected even for a known cap.
	badOriginReq, _ := http.NewRequest(http.MethodGet, baseURL+"/c/"+capToken+"/artboard/demo/pages/tokens.css", nil)
	badOriginReq.Header.Set("Origin", "https://evil.example")
	badOriginReq.Header.Set("Sec-Fetch-Site", "cross-site")
	resp, err = client.Do(badOriginReq)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for evil external Origin, got %d", resp.StatusCode)
	}

	postReq, _ := http.NewRequest(http.MethodPost, baseURL+"/c/"+capToken+"/artboard/demo/pages/tokens.css", nil)
	postReq.Header.Set("Origin", "null")
	postReq.Header.Set("Sec-Fetch-Site", "cross-site")
	resp, err = client.Do(postReq)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for POST on sandboxed cap path, got %d", resp.StatusCode)
	}
}
