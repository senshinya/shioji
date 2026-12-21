package ui

import (
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/domain"
)

func TestMarkdownVideoCard(t *testing.T) {
	for _, mode := range []string{"poster", "no-frame", "large", "outside"} {
		t.Run(mode, func(t *testing.T) {
			v, ui, root := markdownWorkerPreview(t, "# 视频")
			if err := ui.Click("关闭附件预览"); err != nil {
				t.Fatal(err)
			}
			ui.Advance(time.Second)
			path := filepath.Join(root, "对照 1.MP4")
			dest := "对照%201.MP4"
			switch mode {
			case "poster":
				ffmpeg, err := exec.LookPath("ffmpeg")
				if err != nil {
					t.Skip("ffmpeg needed to generate an H.264 test clip")
				}
				cmd := exec.Command(ffmpeg, "-v", "error", "-f", "lavfi", "-i", "color=red:size=960x540", "-frames:v", "2", "-c:v", "libx264", path)
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatal(err, string(out))
				}
			case "outside":
				dest = "/unrelated/clip.mp4"
			default:
				if err := os.WriteFile(path, []byte("\x00\x00\x00\x18ftypmp42"), 0600); err != nil {
					t.Fatal(err)
				}
				if mode == "large" {
					if err := os.Truncate(path, (8<<20)+1); err != nil {
						t.Fatal(err)
					}
				}
			}
			sid := v.Model.SessionID
			d := v.Model.Details[sid]
			d.Items = []domain.Item{{ID: "video", Kind: "assistant", Text: "![对照视频](" + dest + ")\n\n视频后方", Final: true}}
			v.Model.Details[sid] = d
			cache := v.markdownImages
			cache.slots <- struct{}{}
			cache.slots <- struct{}{}
			v.Sync()
			ui.Advance(time.Second)
			before, ok := ui.Find("视频后方")
			<-cache.slots
			<-cache.slots
			if !ok {
				t.Fatal(ui.Texts())
			}
			waitNative(t, ui, func() bool {
				e := cache.entries[dest]
				return e != nil && e.thumbnail.phase != attachmentImageLoading
			})
			ui.Advance(time.Second)
			r, ok := ui.Find("播放视频：对照视频")
			after, found := ui.Find("视频后方")
			if !ok || !found || after.Y != before.Y || ui.HasText("图片加载失败") || len(ui.OpenedURLs()) != 0 {
				t.Fatal("video should stay in place and wait for a click", before, after, ui.Texts())
			}
			entry := cache.entries[dest]
			if mode == "poster" {
				if entry.thumbnail.Image == nil {
					t.Fatal(entry.thumbnail.Error)
				}
				w, h := n.ImageSize(entry.thumbnail.Image)
				pixel := ui.Image().RGBAAt(int(r.X+r.W/4), int(r.Y+r.H/2))
				if w > 512 || h > 512 || pixel.R < 200 || pixel.G > 50 {
					t.Fatal("missing red poster", w, h, pixel)
				}
			}
			if mode == "large" {
				if files, err := filepath.Glob(filepath.Join(v.linkedFileDirectory(), "*", filepath.Base(path))); err != nil || len(files) != 0 {
					t.Fatal("large video fetched before click")
				}
			}
			ui.ClickAt(n.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
			if mode != "outside" {
				chooseFileAction(t, ui, systemFileLabel)
			}
			waitNative(t, ui, func() bool { return len(ui.OpenedURLs()) > 0 || v.fileLink != nil && v.fileLink.error != "" })
			if mode == "outside" {
				if len(ui.OpenedURLs()) != 0 || v.fileLink == nil || v.fileLink.error == "" {
					t.Fatal("escaped owning session")
				}
				return
			}
			if len(ui.OpenedURLs()) != 1 {
				t.Fatal("missing video open", v.fileLink)
			}
			u, err := url.Parse(ui.OpenedURLs()[0])
			if err != nil || u.Scheme != "file" || !strings.HasPrefix(u.Path, v.linkedFileDirectory()+"/") || filepath.Base(u.Path) != filepath.Base(path) {
				t.Fatal("wrong playback target", u, err)
			}
		})
	}
}
