package ui

import (
	"context"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
)

func TestConversationLocalHTMLUsesOriginalWorkerPath(t *testing.T) {
	v, ui, root := markdownWorkerPreview(t, "# 文档")
	if err := ui.Click("关闭附件预览"); err != nil {
		t.Fatal(err)
	}
	ui.Advance(time.Second)
	path := filepath.Join(root, "docs", "验收 report.HTML")
	if err := os.WriteFile(path, []byte(`<video src="clip.mp4"></video>`), 0600); err != nil {
		t.Fatal(err)
	}
	original := openHTMLInBrowser
	defer func() { openHTMLInBrowser = original }()
	opened := make(chan string, 4)
	openHTMLInBrowser = func(ctx context.Context, address string) error {
		opened <- address
		return nil
	}
	sid := v.Model.SessionID
	v.Model.SessionID = ""
	v.Sync()
	ui.Advance(time.Second)
	d := v.Model.Details[sid]
	d.Items = []domain.Item{{ID: "report", Kind: "assistant", Text: "[查看动画验收录像](docs/验收%20report.HTML?mode=dark#tools)", Final: true}}
	v.Model.Details[sid] = d
	v.Model.SessionID = sid
	v.Sync()
	ui.Advance(time.Second)
	r, ok := ui.Find("查看动画验收录像")
	if !ok {
		t.Fatal("missing HTML link", ui.Texts())
	}
	ui.ClickAt(n.Point{X: r.X + 5, Y: r.Y + r.H/2})
	if v.fileLink == nil || v.fileLink.session != sid {
		t.Fatal("click lost owning session", v.fileLink)
	}
	if _, ok := ui.Find("文件链接"); ok {
		t.Fatal("opening a local page flashed the download dialog")
	}
	waitNative(t, ui, func() bool { return v.fileLink == nil || !v.fileLink.loading })
	want := (&url.URL{Scheme: "file", Path: path, RawQuery: "mode=dark", Fragment: "tools"}).String()
	select {
	case got := <-opened:
		if got != want || v.fileLink != nil {
			t.Fatal("browser did not receive original document", got, want, v.fileLink)
		}
	default:
		t.Fatal("click did not reach browser", v.fileLink)
	}
	if v.attachmentPreview.visible() {
		t.Fatal("HTML opened as text")
	}
}

func TestHTMLLinkReportsErrorsAndDropsStaleResults(t *testing.T) {
	v, ui, root := markdownWorkerPreview(t, "[本机页面](index.htm)")
	if err := os.WriteFile(filepath.Join(root, "docs", "index.htm"), []byte("<p>test</p>"), 0600); err != nil {
		t.Fatal(err)
	}
	original := openHTMLInBrowser
	defer func() { openHTMLInBrowser = original }()
	calls := make(chan string, 3)
	openHTMLInBrowser = func(ctx context.Context, address string) error {
		calls <- address
		return errors.New("未找到浏览器")
	}
	r, ok := ui.Find("本机页面")
	if !ok {
		t.Fatal("missing relative link")
	}
	ui.ClickAt(n.Point{X: r.X + 4, Y: r.Y + r.H/2})
	waitNative(t, ui, func() bool { return ui.HasText("无法打开网页：未找到浏览器") })
	if len(calls) != 1 {
		t.Fatal("browser not called once")
	}
	if err := ui.Click("重试"); err != nil {
		t.Fatal(err)
	}
	v.Model.ConnectionEpoch = "reconnected"
	v.Sync()
	waitNative(t, ui, func() bool { return v.fileLink == nil })
	if len(calls) != 1 {
		t.Fatal("late worker result reached the browser")
	}
}

func TestHTMLLinkFromHomeUsesDisplayedSession(t *testing.T) {
	m := layoutModel()
	m.SessionID = ""
	d := m.Details["s"]
	d.Items[0].Text = "[本地页面](/project/result.html)"
	d.Items[0].Final = true
	m.Details["s"] = d
	v := New(m, nil, "")
	ui := n.NewTester(v.View, 1240, 820)
	ui.Advance(time.Second)
	m.SessionID = "s"
	v.Sync()
	ui.Advance(time.Second)
	r, ok := ui.Find("本地页面")
	if !ok {
		t.Fatal("missing link", ui.Texts())
	}
	ui.ClickAt(n.Point{X: r.X + 5, Y: r.Y + r.H/2})
	if s := v.fileLink; s == nil || s.action != fileLinkBrowser || s.session != "s" || s.workspace != "w" {
		t.Fatal("wrong session after leaving home", s)
	}
}

func TestHTMLLinkRespectsDeviceAndSourceLocation(t *testing.T) {
	m := layoutModel()
	v := New(m, nil, "")
	source := m.Details["s"].Session
	v.startFileDestination(source, "index.html", fileLinkPreview, fileLinkPosition{Line: 12}, "index.html#L12")
	if v.fileLink.action != fileLinkPreview {
		t.Fatal("source location sent to browser")
	}
	v.startLinkResource(source, "index.html", fileLinkSave)
	if v.fileLink.action != fileLinkSave {
		t.Fatal("save opened a browser")
	}
	m.LocalDeviceID = "this-mac"
	m.Snapshot.Workspaces[0].DeviceID = "other-mac"
	m.Connections = []app.DeviceConnection{{ID: "ssh", DeviceID: "other-mac"}}
	v.startFileLink(source, "/project/result.html")
	if v.fileLink.action != fileLinkPreview {
		t.Fatal("remote document routed to local browser")
	}
}
