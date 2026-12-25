//go:build ios || android

package main

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"path"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui/markdown"

	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

func TestMobileConversationHTMLRouting(t *testing.T) {
	parent := &mygo.Window{}
	source := domain.Session{ID: "s", WorkspaceID: "w"}
	a := &mobileApp{mobileShared: newMobileShared(), model: app.NewModel()}
	a.detail, a.wide, a.windows[parent] = parent, true, true
	a.model.SessionID = source.ID
	a.model.Snapshot.Sessions = []domain.Session{source}
	var options markdown.Options
	a.bindMobileFileLinks(parent, source, "/work/docs/guide.md", &options)
	// Offline launches must use the webpage error, not start a single-file transfer.
	for _, dest := range []string{"../report/index.html?mode=full#chart", "file:///work/report/index.HTM"} {
		a.model.Error = ""
		options.OnLink(dest)
		if a.model.Error != "连接会话所属设备后再打开网页" || a.filePreviewTransfer != nil {
			t.Fatalf("wrong route for %s: %q", dest, a.model.Error)
		}
	}
	a.model.Error = ""
	options.OnLink("../report/index.html#L20-L25")
	if a.model.Error != "" || a.filePreviewTransfer != nil || a.review == nil || a.review.linked == nil || a.review.linked.position.Line != 20 || a.review.linked.position.LastLine != 25 {
		t.Fatal("source location opened a browser or started a download")
	}
}

// Exercise the mobile stream dialer and a real loopback listener. The peer
// only serves the selected session and requires a scoped read for every asset.
func TestMobileConversationHTMLPreview(t *testing.T) {
	const entry = "/work/report/图 表.HTM"
	const dest = "../report/图%20表.HTM?filter=a%2Bb#part%2F2"
	files := map[string]string{
		entry:                          `<script src="./assets/chart.js"></script>`,
		"/work/report/assets/chart.js": "document.title='loaded'",
	}
	source := domain.Session{ID: "s", WorkspaceID: "w"}
	c := app.NewController(t.TempDir())
	c.Dial = func(ctx context.Context) (net.Conn, error) {
		client, peer := net.Pipe()
		go func() {
			defer peer.Close()
			codec, epoch, err := protocol.WelcomeWorkerWithOptions(peer, "device", "generation", domain.WorkerBuild{}, protocol.WelcomeOptions{AttachmentStreamVersion: protocol.AttachmentStreamVersion})
			if err != nil {
				return
			}
			for {
				var f protocol.Frame
				if codec.Read(&f) != nil {
					return
				}
				var q protocol.FileResourceQuery
				if json.Unmarshal(f.Body, &q) != nil || q.WorkspaceID != source.WorkspaceID || q.SessionID != source.ID || q.PreviewEntry != entry {
					return
				}
				data, ok := files[q.Path]
				if !ok {
					return
				}
				meta := domain.FileResource{Path: q.Path, Name: path.Base(q.Path), Size: int64(len(data)), Version: "v1"}
				f.Type, f.Epoch = "result", epoch
				switch f.Method {
				case "file.resolve":
					f.Body, _ = json.Marshal(meta)
					if codec.Write(f) != nil {
						return
					}
				case protocol.FileReadStreamMethod:
					f.Body, _ = json.Marshal(protocol.FileReadStreamResponse{Resource: meta})
					if codec.Write(f) == nil {
						peer.Write(append([]byte(data), protocol.FileStreamTrailerOK))
					}
					return
				default:
					return
				}
			}
		}()
		return client, nil
	}
	life, stop := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		c.Run(life)
	}()
	defer func() { stop(); <-done }()
	target, pos, err := mobileFileLinkTarget("/work/docs/guide.md", dest)
	if err != nil || pos.Line != 0 || target != entry {
		t.Fatal(target, pos, err)
	}
	page := conversationPage{dest: dest, htmlPath: target}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	address, err := page.previewHTML(ctx, c, "route", "device", source)
	cancel()
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" || u.RawQuery != "filter=a%2Bb" || u.EscapedFragment() != "part%2F2" {
		t.Fatal("missing private origin, query or anchor")
	}
	client := http.Client{Timeout: 5 * time.Second}
	for _, check := range []struct{ relative, name, mime string }{
		{"", entry, "text/html"},
		{"./assets/chart.js", "/work/report/assets/chart.js", "javascript"},
	} {
		ref, err := u.Parse(check.relative)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := client.Get(ref.String())
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		typ := resp.Header.Get("Content-Type")
		if err != nil || resp.StatusCode != http.StatusOK || string(body) != files[check.name] || !strings.Contains(typ, check.mime) {
			t.Fatalf("%s: %d %s %q %v", check.name, resp.StatusCode, typ, body, err)
		}
	}
}
