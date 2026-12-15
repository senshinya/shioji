package app

import (
	"context"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"shioji/internal/protocol"
)

func TestHTMLPreviewRequiresScopedWorker(t *testing.T) {
	c := NewController("")
	target := RemoteAttachmentTarget("remote", "w", func(ctx context.Context) (net.Conn, error) {
		client, server := net.Pipe()
		go func() {
			defer server.Close()
			protocol.Welcome(server, "remote") // No binary stream support.
		}()
		return client, nil
	})
	if _, err := c.RemoteHTMLPreview(t.Context(), "ssh", target, "s", "index.html"); err == nil || !strings.Contains(err.Error(), "更新") {
		t.Fatal("legacy server should require update", err)
	}
	if len(c.htmlPreviews.pages) != 0 {
		t.Fatal("opened a listener without scoped reads")
	}
}

func TestHTMLPreviewKeepsActiveStreamsUntilIdle(t *testing.T) {
	var m htmlPreviews
	defer m.close()
	k := previewKey{"d", "w", "s", "/dir/index.html"}
	u, err := m.open(k, AttachmentTarget{})
	if err != nil {
		t.Fatal(err)
	}
	p := m.pages[k]
	p.active = 1
	p.lastUsed = time.Now().Add(-2 * htmlPreviewIdle)
	m.expire(p)
	if m.pages[k] != p {
		t.Fatal("active stream expired")
	}
	p.active = 0
	m.expire(p)
	if m.pages[k] != nil {
		t.Fatal("idle page still registered")
	}
	check := &http.Client{Timeout: time.Second}
	if resp, err := check.Get(u.String()); err == nil {
		resp.Body.Close()
		t.Fatal("idle listener still serving")
	}
	other, err := m.open(k, AttachmentTarget{})
	if err != nil || other.Path == u.Path {
		t.Fatal("expired capability reused", err)
	}
	m.expire(p)
	if m.pages[k] == nil {
		t.Fatal("stale expiry closed new page")
	}
}

func TestHTMLPreviewRewritesOnlyResourceURLs(t *testing.T) {
	p := htmlPreview{key: previewKey{entry: "/work/out/index.html"}, prefix: "/key/"}
	script := `<script>const s='file:///work/out/clip.mp4';fetch("./data.json")</script>`
	src := `<!doctype html><style>.a{background:url("file:///work/out/a%20b.png")}</style>` +
		`<video poster="/assets/poster.png"><source src="file:///work/out/clip.mp4?t=4#t=5"></video>` +
		`<img srcset="/assets/one.png 1x, /assets/two.png 2x"><img src="data:image/png;base64,xx"> <a href="https://example.com/">test</a>` + script
	got := string(p.rewrite(p.key.entry, []byte(src), true))
	for _, want := range []string{script, `url("/key/a%20b.png")`, `poster="/key/assets/poster.png"`, `src="/key/clip.mp4?t=4#t=5"`, `srcset="/key/assets/one.png 1x, /key/assets/two.png 2x"`, `src="data:image/png;base64,xx"`, `href="https://example.com/"`} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %s in %s", want, got)
		}
	}
	css := string(p.rewrite("/work/out/assets/theme.css", []byte(`@import "/assets/font.css";body{background:url(../../img/cover.png)}`), false))
	if !strings.Contains(css, `@import "/key/assets/font.css";`) || !strings.Contains(css, `url(/key/_media/`) {
		t.Fatal(css)
	}
}
