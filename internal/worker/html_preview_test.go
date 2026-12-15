package worker

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"shioji/internal/app"
	"shioji/internal/protocol"
)

func TestRemoteHTMLPreview(t *testing.T) {
	s, w, session := resourceSession(t)
	root := w.Folders[0]
	dir := filepath.Join(root, "report")
	if err := os.MkdirAll(filepath.Join(dir, "assets"), 0700); err != nil {
		t.Fatal(err)
	}
	save := func(name string, data []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	html := []byte(fmt.Sprintf(`<!doctype html><meta charset="utf-8"><video src="../clip.mp4#t=5"></video>
        <img src="file://%s/cover%%20图.png?x=1"><link href="/assets/theme.css" rel="stylesheet">
        <script src="%s/assets/show.js"></script><script>fetch('./data.json')</script>`, dir, dir))
	save("报告 1.html", html)
	save("cover 图.png", []byte("cover"))
	save("assets/theme.css", []byte("body{background:url('../cover%20图.png')}"))
	save("assets/show.js", []byte("document.title='ok'"))
	save("data.json", []byte(`[1,2,3]`))
	movie := bytes.Repeat([]byte("1234567890"), 100000)
	save("../clip.mp4", movie)
	go s.Serve()
	c := app.NewController(s.Directory())
	life, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() { defer close(done); c.Run(life) }()
	var offline atomic.Bool
	target := app.RemoteAttachmentTarget(s.store.DeviceID(), w.ID, func(ctx context.Context) (net.Conn, error) {
		if offline.Load() {
			return nil, io.EOF
		}
		return (&net.Dialer{}).DialContext(ctx, "unix", filepath.Join(s.Directory(), "worker.sock"))
	})
	open := func(name string) *url.URL {
		t.Helper()
		ctx, stop := context.WithTimeout(life, 5*time.Second)
		defer stop()
		u, err := c.RemoteHTMLPreview(ctx, "remote", target, session.ID, name)
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	entry := open("report/报告 1.html")
	if entry.Hostname() != "127.0.0.1" || open(filepath.Join(dir, "报告 1.html")).String() != entry.String() {
		t.Fatal("document did not reuse its listener")
	}
	save("other.html", []byte("other"))
	if open("report/other.html").Host == entry.Host {
		t.Fatal("different documents share an origin")
	}
	client := http.Client{Timeout: 5 * time.Second}
	request := func(method, ref string, headers map[string]string, status int) ([]byte, http.Header) {
		t.Helper()
		u, err := entry.Parse(ref)
		if err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequest(method, u.String(), nil)
		if err != nil {
			t.Fatal(err)
		}
		for k, v := range headers {
			if k == "Host" {
				req.Host = v
			} else {
				req.Header.Set(k, v)
			}
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		data, err := io.ReadAll(resp.Body)
		if err != nil || resp.StatusCode != status {
			t.Fatalf("%s: status %d want %d, %v, %.80s", method, resp.StatusCode, status, err, data)
		}
		return data, resp.Header
	}
	body, h := request("GET", "", nil, 200)
	if !strings.Contains(h.Get("Content-Type"), "text/html") || !strings.Contains(h.Get("Content-Security-Policy"), "worker-src 'none'") || h.Get("Referrer-Policy") != "no-referrer" {
		t.Fatal("missing isolation headers")
	}
	if bytes.Contains(body, []byte(root)) || bytes.Contains(body, []byte("file://")) || !bytes.Contains(body, []byte("fetch('./data.json')")) {
		t.Fatal("broken URL rewrite")
	}
	getAttr := func(re string) string {
		t.Helper()
		parts := regexp.MustCompile(re).FindSubmatch(body)
		if len(parts) < 2 {
			t.Fatal("missing", re)
		}
		return string(parts[1])
	}
	video := getAttr(`video src="([^"]+)"`)
	for re, want := range map[string]string{`img src="([^"]+)"`: "cover", `link href="([^"]+)"`: "background", `script src="([^"]+)"`: "document.title"} {
		got, _ := request("GET", getAttr(re), nil, 200)
		if !strings.Contains(string(got), want) {
			t.Fatal("wrong asset", re)
		}
	}
	_, h = request("GET", "data.json", nil, 200)
	request("GET", "data.json", map[string]string{"If-None-Match": h.Get("ETag")}, 304)
	_, h = request("HEAD", video, nil, 200)
	if h.Get("Content-Length") != "1000000" || h.Get("Accept-Ranges") != "bytes" {
		t.Fatal(h)
	}
	for _, tc := range []struct {
		ra         string
		start, end int
	}{
		{"0-0", 0, 1}, {"300015-580000", 300015, 580001}, {"999999-", 999999, 1000000}, {"-42", 999958, 1000000}, {"999997-99999999", 999997, 1000000},
	} {
		got, h := request("GET", video, map[string]string{"Range": "bytes=" + tc.ra}, 206)
		if !bytes.Equal(got, movie[tc.start:tc.end]) || h.Get("Content-Range") != fmt.Sprintf("bytes %d-%d/1000000", tc.start, tc.end-1) {
			t.Fatal("range", tc.ra, h, len(got))
		}
	}
	request("GET", video, map[string]string{"Range": "bytes=1000000-"}, 416)
	request("GET", video, map[string]string{"Range": "bytes=2-1"}, 416)
	request("POST", "", nil, 405)
	request("GET", "/报告%201.html", nil, 404)
	for _, kv := range []map[string]string{{"Host": "other"}, {"Origin": "https://other.invalid"}, {"Sec-Fetch-Site": "cross-site"}, {"Service-Worker": "script"}} {
		request("GET", "", kv, 404)
	}
	save(".env", []byte("private"))
	save("credentials.json", []byte("private"))
	save("../private.js", []byte("private"))
	if err := os.Symlink("credentials.json", filepath.Join(dir, "confused.png")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../private.js", filepath.Join(dir, "alias.js")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("..", filepath.Join(dir, "escape")); err != nil {
		t.Fatal(err)
	}
	for _, ref := range []string{".env", "credentials.json", "confused.png", "alias.js", "escape/private.js", "%2e%2e/private.js", "other.html", "%2Fetc/passwd", "assets/../.env"} {
		request("GET", ref, nil, 404)
	}
	offline.Store(true)
	request("GET", "", nil, 503)
	offline.Store(false)
	save("../clip.mp4", []byte("updated"))
	request("GET", video, map[string]string{"Range": "bytes=0-1"}, 409)
	save("报告 1.html", append(html, []byte("updated")...))
	got, _ := request("GET", "", nil, 200)
	if !bytes.HasSuffix(got, []byte("updated")) {
		t.Fatal("refresh failed")
	}
	got, _ = request("GET", video, nil, 200)
	if string(got) != "updated" {
		t.Fatal("stale media")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("shutdown blocked")
	}
	if resp, err := client.Get(entry.String()); err == nil {
		resp.Body.Close()
		t.Fatal("preview survived controller shutdown")
	}
}

func TestHTMLPreviewScope(t *testing.T) {
	s, w, session := resourceSession(t)
	root := w.Folders[0]
	for _, name := range []string{"index.html", "cover.png", "assets/script.js", "images/other.png", "data.json", ".private/hidden.png", "settings.json"} {
		file := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	q := protocol.FileResourceQuery{WorkspaceID: w.ID, SessionID: session.ID, PreviewEntry: "index.html"}
	for _, tc := range []struct {
		name         string
		explicit, ok bool
	}{
		{"index.html", false, true}, {"cover.png", false, false}, {"cover.png", true, true}, {"assets/script.js", false, true}, {"data.json", false, true},
		{"images/other.png", false, false}, {".private/hidden.png", true, false}, {"settings.json", true, false},
	} {
		q.Path, q.PreviewReference = tc.name, tc.explicit
		f, _, err := s.openFileResource(q)
		if f != nil {
			f.Close()
		}
		if (err == nil) != tc.ok {
			t.Fatalf("%+v %v", tc, err)
		}
	}
}

func TestHTMLPreviewWorkerReadBounds(t *testing.T) {
	s, w, session := resourceSession(t)
	name := filepath.Join(w.Folders[0], "clip.mp4")
	if err := os.WriteFile(name, []byte("0123456789"), 0600); err != nil {
		t.Fatal(err)
	}
	q := protocol.FileResourceQuery{WorkspaceID: w.ID, SessionID: session.ID, Path: name, Offset: 7}
	file, meta, err := s.openFileResource(q)
	if err != nil {
		t.Fatal(err)
	}
	file.Close()
	q.Version = meta.Version
	go s.Serve()
	for _, tc := range []struct {
		length int64
		want   string
	}{{-1, ""}, {4, ""}, {1, "7"}, {0, "789"}} {
		conn, err := net.Dial("unix", filepath.Join(s.Directory(), "worker.sock"))
		if err != nil {
			t.Fatal(err)
		}
		client, err := protocol.Connect(t.Context(), conn, s.store.DeviceID())
		if err != nil {
			conn.Close()
			t.Fatal(err)
		}
		q.Length = tc.length
		var receipt protocol.FileReadStreamResponse
		err = client.Call(t.Context(), protocol.FileReadStreamMethod, q, &receipt)
		if tc.want == "" {
			client.Close()
			if err == nil || !strings.Contains(err.Error(), "读取长度无效") {
				t.Fatalf("length %d: %v", tc.length, err)
			}
			continue
		}
		if err != nil {
			client.Close()
			t.Fatal(err)
		}
		stream := client.StreamConn()
		stream.SetReadDeadline(time.Now().Add(3 * time.Second))
		got, err := io.ReadAll(stream)
		client.Close()
		if err != nil || !bytes.Equal(got, append([]byte(tc.want), protocol.FileStreamTrailerOK)) {
			t.Fatalf("length %d: %q %v", tc.length, got, err)
		}
	}
}
