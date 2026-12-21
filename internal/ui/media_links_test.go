package ui

import (
	"image"
	"image/png"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/domain"
)

func TestLinkCopyWithoutSelectionAfterLeavingHome(t *testing.T) {
	for _, tc := range []struct{ kind, dest, want string }{
		{"assistant", "/project/验收%20页面.html#tools", "/project/验收 页面.html"},
		{"assistant", "docs/video%20demo.mp4", "docs/video demo.mp4"},
		{"assistant", "https://example.com/test?a=1#page", "https://example.com/test?a=1#page"},
		{"user", "file:///tmp/photo%20one.png", "/tmp/photo one.png"},
		{"user", "https://example.com/a%2Fb", "https://example.com/a%2Fb"},
	} {
		t.Run(tc.dest, func(t *testing.T) {
			m := layoutModel()
			m.SessionID = ""
			d := m.Details["s"]
			text, label := "[查看文件]("+tc.dest+")", "查看文件"
			if tc.kind == "user" {
				text, label = tc.dest, tc.dest
			}
			d.Items = []domain.Item{{ID: "link", Kind: tc.kind, Text: text, Final: true, Status: "sent"}}
			m.Details["s"] = d
			v := New(m, nil, "")
			ui := n.NewTester(v.View, 1240, 820)
			m.SessionID = "s"
			v.Sync()
			ui.Advance(time.Second)
			r, ok := ui.Find(label)
			if !ok {
				t.Fatal("missing link")
			}
			ui.RightClickAt(n.Point{X: r.X + 4, Y: r.Y + r.H/2})
			if err := ui.Click("Copy"); err != nil || ui.Clipboard() != tc.want {
				t.Fatalf("Copy: %v, got %q, want %q, menu %v", err, ui.Clipboard(), tc.want, ui.Menu())
			}
			if v.fileLink != nil || len(ui.OpenedURLs()) > 0 {
				t.Fatal("copy opened a file")
			}
		})
	}
}

func TestMediaLinkAfterSwitchingSession(t *testing.T) {
	for _, tc := range []struct {
		name        string
		lateHistory bool
	}{
		{"clip.mp4", false},
		{"pic.png", false},
		{"queue-comparison.mp4", true},
	} {
		name := tc.name
		t.Run(name, func(t *testing.T) {
			v, ui, root := markdownWorkerPreview(t, "# 文档")
			if err := ui.Click("关闭附件预览"); err != nil {
				t.Fatal(err)
			}
			ui.Advance(time.Second)
			path := filepath.Join(root, name)
			if name == "pic.png" {
				f, err := os.Create(path)
				if err != nil {
					t.Fatal(err)
				}
				if err = png.Encode(f, image.NewRGBA(image.Rect(0, 0, 120, 80))); err != nil {
					t.Fatal(err)
				}
				f.Close()
			} else if err := os.WriteFile(path, []byte("\x00\x00\x00\x18ftypmp42"), 0600); err != nil {
				t.Fatal(err)
			}
			sid := v.Model.SessionID
			d := v.Model.Details[sid]
			d.Items = []domain.Item{{ID: "media", Kind: "assistant", Text: "[查看媒体](" + name + ")", Final: true}}
			if tc.lateHistory {
				delete(v.Model.Details, sid)
			} else {
				v.Model.Details[sid] = d
			}
			// Mount a new window on Home, then navigate to the existing session.
			v.Model.SessionID = ""
			v = New(v.Model, v.Controller, v.StatePath)
			defer v.Saver.Close()
			defer v.CloseTransient()
			ui = n.NewTester(v.View, 1240, 820)
			ui.Advance(time.Second)
			v.Model.SessionID = sid
			v.Sync()
			ui.Advance(time.Second)
			if tc.lateHistory {
				// The sidebar selected the session before its first history page arrived.
				v.Model.Details[sid] = d
				v.Sync()
				ui.Advance(time.Second)
			}
			r, ok := ui.Find("查看媒体")
			if !ok {
				t.Fatal("missing media link", ui.Texts())
			}
			ui.ClickAt(n.Point{X: r.X + 5, Y: r.Y + r.H/2})
			if v.fileLink == nil || v.fileLink.session != sid {
				t.Fatal("lost displayed session", v.fileLink)
			}
			if name == "pic.png" {
				chooseFileAction(t, ui, previewFileLabel)
			} else {
				chooseFileAction(t, ui, systemFileLabel)
			}
			waitNative(t, ui, func() bool {
				return v.attachmentPreview != nil || len(ui.OpenedURLs()) > 0 || v.fileLink != nil && v.fileLink.error != ""
			})
			if name == "pic.png" {
				p := v.attachmentPreview
				if p == nil || p.LoadedImage == nil || p.SourcePath != path || p.SourceSessionID != sid {
					t.Fatal("lost native photo preview", v.fileLink)
				}
			} else {
				urls := ui.OpenedURLs()
				if len(urls) != 1 {
					t.Fatal("missing video open", urls, v.fileLink)
				}
				u, err := url.Parse(urls[0])
				if err != nil || u.Scheme != "file" || !strings.HasPrefix(u.Path, v.linkedFileDirectory()+"/") || filepath.Base(u.Path) != name {
					t.Fatal("not the verified movie copy", urls)
				}
			}
		})
	}
}

func TestLinkCopyPrefersSelectedText(t *testing.T) {
	v := New(layoutModel(), nil, "")
	ui := n.NewTester(func() {
		n.Current().SetMenuPresentation(n.PopoverMenus)
		menu := v.forwardLinkMenu(v.Model.Details["s"].Session)
		n.Column().Selectable().Children(func() {
			n.RichText(func() {
				n.Text("before ")
				n.Link("report", "").ContextMenu(func(m *n.Menu) { menu(m, "docs/report.html") })
				n.Text(" after")
			}).Label("paragraph")
		})
	}, 480, 280)
	p, _ := ui.Find("paragraph")
	ui.ClickAt(n.Point{X: p.X + 3, Y: p.Y + p.H/2})
	ui.Key(n.Cmd, n.KeyA)
	r, _ := ui.Find("report")
	ui.RightClickAt(n.Point{X: r.X + 3, Y: r.Y + r.H/2})
	if err := ui.Click("Copy"); err != nil || ui.Clipboard() != "before report after" {
		t.Fatal("selection lost", err, ui.Clipboard())
	}
}
