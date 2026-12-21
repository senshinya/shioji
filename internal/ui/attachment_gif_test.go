package ui

import (
	"bytes"
	"image"
	"image/color"
	"image/gif"
	"os"
	"path/filepath"
	"testing"
	"time"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/domain"
)

func TestConversationGIFPlayback(t *testing.T) {
	palette := color.Palette{color.RGBA{R: 240, A: 255}, color.RGBA{B: 240, A: 255}}
	first := image.NewPaletted(image.Rect(0, 0, 96, 48), palette)
	second := image.NewPaletted(image.Rect(20, 10, 76, 38), palette)
	for i := range second.Pix {
		second.Pix[i] = 1
	}
	var buf bytes.Buffer
	if err := gif.EncodeAll(&buf, &gif.GIF{Image: []*image.Paletted{first, second}, Delay: []int{12, 12}}); err != nil {
		t.Fatal(err)
	}
	for _, route := range []string{"card", "link", "attachment"} {
		t.Run(route, func(t *testing.T) {
			v, ui, root := markdownWorkerPreview(t, "# GIF")
			ui.Click("关闭附件预览")
			ui.Advance(time.Second)
			path := filepath.Join(root, "docs", "motion.gif")
			if err := os.WriteFile(path, buf.Bytes(), 0600); err != nil {
				t.Fatal(err)
			}
			d := v.Model.Details[v.Model.SessionID]
			switch route {
			case "card":
				d.Items = []domain.Item{{ID: "reply", Kind: "assistant", Text: "![动画](docs/motion.gif)", Final: true}}
				v.Model.Details[v.Model.SessionID] = d
				v.Sync()
				waitNative(t, ui, func() bool {
					entry := v.markdownImages.entries["docs/motion.gif"]
					return entry != nil && entry.thumbnail.Image != nil
				})
				ui.Advance(time.Second)
				if err := ui.Click("预览图片：动画"); err != nil {
					t.Fatal(err)
				}
			case "link":
				v.startFileLink(d.Session, path)
			case "attachment":
				a, err := v.staging().Save("motion.gif", buf.Bytes())
				if err != nil {
					t.Fatal(err)
				}
				v.openAttachment(a, d.Session.WorkspaceID, n.Rect{})
			}
			if route != "attachment" {
				chooseFileAction(t, ui, previewFileLabel)
			}
			waitNative(t, ui, func() bool {
				p := v.attachmentPreview
				return p != nil && p.open() && p.Attachment.MIME == "image/gif" && !p.Loading && ui.HasText("图片预览内容")
			})
			for frame := range 24 {
				ui.Frame()
				if r, ok := ui.Find("图片预览内容"); !ok || r.W <= 0 || r.H <= 0 {
					t.Fatalf("blank frame during poster handoff at %d: %v", frame, r)
				}
			}
			changes := 0
			var prev bool
			for i := range 24 {
				ui.Advance(32 * time.Millisecond)
				r, ok := ui.Find("图片预览内容")
				if !ok {
					t.Fatal("missing image")
				}
				im := ui.Image()
				center := im.RGBAAt(int(r.X+r.W/2), int(r.Y+r.H/2))
				edge := im.RGBAAt(int(r.X+r.W*.15), int(r.Y+r.H/2))
				if edge.R < 220 || edge.B > 25 {
					t.Fatalf("lost first frame behind partial update: %v", edge)
				}
				blue := center.B > 220 && center.R < 25
				if i > 0 && blue != prev {
					changes++
				}
				prev = blue
			}
			if changes < 3 {
				t.Fatalf("expected looping playback, got %d frame changes", changes)
			}
			if route == "card" {
				if err := ui.Click("逆时针旋转 90°"); err != nil {
					t.Fatal(err)
				}
				ui.Advance(100 * time.Millisecond)
				r, _ := ui.Find("图片预览内容")
				if r.H <= r.W || r.W <= 0 {
					t.Fatalf("rotation did not fit GIF: %v", r)
				}
				ui.Wheel(n.Point{X: r.X + r.W/2, Y: r.Y + r.H/2}, 0, 160, true, n.Cmd)
				ui.Advance(100 * time.Millisecond)
				zoomed, _ := ui.Find("图片预览内容")
				if zoomed.W >= r.W || zoomed.H >= r.H || zoomed.W <= 0 {
					t.Fatalf("GIF did not zoom out: %v -> %v", r, zoomed)
				}
			}
			if err := ui.Click("关闭附件预览"); err != nil {
				t.Fatal(err)
			}
			ui.Advance(time.Second)
			if ui.HasText("图片预览内容") || v.attachmentPreview.gif != nil {
				t.Fatal("image remained after closing")
			}
		})
	}
}

func TestPreviewGIFSingleFrameAndMemoryLimit(t *testing.T) {
	var buf bytes.Buffer
	frame := image.NewPaletted(image.Rect(0, 0, 32, 32), color.Palette{color.Black, color.White})
	if err := gif.Encode(&buf, frame, nil); err != nil {
		t.Fatal(err)
	}
	poster, animation, err := decodePreviewImage(buf.Bytes(), "image/gif")
	if err != nil || poster == nil || animation != nil {
		t.Fatal("single frame should remain static", err)
	}
	buf.Reset()
	// A large logical screen with small partial frames still needs full RGBA player buffers.
	if err := gif.EncodeAll(&buf, &gif.GIF{Config: image.Config{Width: 4000, Height: 4000}, Image: []*image.Paletted{frame, frame}, Delay: []int{10, 10}}); err != nil {
		t.Fatal(err)
	}
	if _, err := previewGIF(buf.Bytes()); err == nil {
		t.Fatal("accepted oversized playback buffers")
	}
}
