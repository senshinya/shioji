package app

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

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

func TestArtideckProxyManagerForwardsHTTPAndWebSocketWithAuth(t *testing.T) {
	// Fake upstream Artideck Hub verifying HTTP key injection and WS at= injection.
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
			return
		}
		if r.URL.Query().Get("key") != "hub-secret-99" {
			http.Error(w, "missing key", http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte("OK:" + r.URL.Path))
	}))
	defer upstream.Close()

	upstreamAddr := upstream.Listener.Addr().(*net.TCPAddr)
	var mgr ArtideckProxyManager
	defer mgr.Close()

	var dialer net.Dialer
	proxyPort, err := mgr.Ensure(t.Context(), "remote-1", upstreamAddr.Port, "hub-secret-99", func(ctx context.Context) (net.Conn, error) {
		return dialer.DialContext(ctx, "tcp", upstreamAddr.String())
	})
	if err != nil {
		t.Fatalf("Ensure failed: %v", err)
	}

	// 1. Key-free HTTP request through proxy succeeds because proxy injects ?key=.
	resp, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d/artboard/ABC", proxyPort))
	if err != nil {
		t.Fatalf("HTTP GET via proxy failed: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || string(body) != "OK:/artboard/ABC" {
		t.Fatalf("unexpected HTTP proxy response: status=%d body=%q", resp.StatusCode, string(body))
	}

	// 2. WebSocket upgrade without ?at= succeeds because proxy injects at=hub-secret-99.
	conn, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", proxyPort))
	if err != nil {
		t.Fatalf("WS dial failed: %v", err)
	}
	defer conn.Close()
	_, _ = fmt.Fprintf(conn, "GET /ws?at= HTTP/1.1\r\nHost: 127.0.0.1:%d\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n", proxyPort)
	br := bufio.NewReader(conn)
	statusLine, err := br.ReadString('\n')
	if err != nil || !strings.Contains(statusLine, "101 Switching Protocols") {
		t.Fatalf("WS upgrade failed: line=%q err=%v", statusLine, err)
	}
	// Drain headers and confirm payload.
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
}
