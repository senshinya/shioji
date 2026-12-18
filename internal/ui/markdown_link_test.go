package ui

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"shioji/internal/app"
)

// A neutral link color needs a persistent non-color cue, including while
// streaming and wrapping. Hover alone cannot make a link discoverable.
func TestMarkdownLinksAreRecognizableBeforeHover(t *testing.T) {
	for _, dark := range []bool{false, true} {
		for _, streaming := range []bool{false, true} {
			t.Run(fmt.Sprintf("dark=%v/stream=%v", dark, streaming), func(t *testing.T) {
				prefs := (app.ClientPreferences{}).Normalized()
				decorateSig := n.NewSignal((*markdown.RangeDecoration)(nil))
				doneSig := n.NewSignal(!streaming)
				options := markdown.Options{Theme: replyTheme(prefs), Reveal: &markdown.Reveal{Unit: markdown.AtOnce, Fade: -1}, DecorateRange: decorateSig.Get}
				const source = "普通正文\n\n[查看原生对比与录屏](https://example.com/preview)\n\nRead the [English report](https://example.com/report).\n\n[长链接文字会自然换行，换行后也应当清楚识别并保持可以点击](https://example.com/wrapped)\n\n[`content.go`](https://example.com/source)"
				ui := n.NewTester(func() {
					applyAppearance(prefs)
					n.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(20), s.Background(s.Palette.Background)).Children(func() {
						if streaming {
							markdown.Stream(source, doneSig, &options).Style(s.Width(s.Fill))
						} else {
							markdown.View(source, &options).Style(s.Width(s.Fill))
						}
					})
				}, 360, 300)
				ui.SetDark(dark)
				ui.Advance(time.Second)
				saveNativeSkillImage(t, ui, fmt.Sprintf("links-dark-%v-stream-%v.png", dark, streaming))
				var hit n.Rect
				for _, label := range []string{"普通正文", "查看原生对比与录屏", "English report", "长链接文字会自然换行，换行后也应当清楚识别并保持可以点击", "content.go"} {
					var boxes []n.Rect
					start := strings.Index(source, label)
					decorateSig.Set(&markdown.RangeDecoration{Start: start, End: start + len(label), Draw: func(_ *n.Painter, r n.Rect) { boxes = append(boxes, r) }})
					ui.Frame()
					if len(boxes) == 0 {
						t.Fatal("native glyph bounds missing", label)
					}
					for _, box := range boxes {
						if nativeUnderline(ui, box, dark) != (label != "普通正文") {
							t.Error("persistent underline does not distinguish links from prose", label, box)
						}
					}
					if label == "查看原生对比与录屏" {
						hit = boxes[0]
					}
				}
				decorateSig.Set(nil)
				ui.Frame()
				link, _ := ui.Find("查看原生对比与录屏")
				ui.MoveTo(n.Point{X: hit.X + hit.W/2, Y: hit.Y + hit.H/2})
				ui.Advance(200 * time.Millisecond)
				if hovered, _ := ui.Find("查看原生对比与录屏"); hovered != link {
					t.Error("hover changes link geometry", link, hovered)
				}
				ui.ClickAt(n.Point{X: hit.X + hit.W/2, Y: hit.Y + hit.H/2})
				if !slices.Equal(ui.OpenedURLs(), []string{"https://example.com/preview"}) {
					t.Error("styled link no longer opens its actual destination", ui.OpenedURLs())
				}
				// Opening the browser deactivates the whole window. Its accent
				// dims, but the links in this and other paragraphs must not.
				ui.MoveTo(n.Point{X: 4, Y: 4})
				ui.Frame()
				active := bytes.Clone(ui.Image().Pix)
				ui.SetWindowActive(false)
				if !bytes.Equal(active, ui.Image().Pix) {
					t.Error("opening a link changed the inactive transcript")
				}
				ui.SetWindowActive(true)
				doneSig.Set(true)
				ui.Frame()
				if completed, _ := ui.Find("查看原生对比与录屏"); completed != link {
					t.Error("stream completion changes link geometry", link, completed)
				}
			})
		}
	}
}

// A solid stroke spanning most of the text width distinguishes the native
// underline from disconnected glyph strokes. Inspect actual pixels, not theme
// fields, so a renderer that drops the style fails this regression.
func nativeUnderline(ui *n.Tester, box n.Rect, dark bool) bool {
	im := ui.Image()
	for y := int(box.Y); y < int(box.Y+box.H); y++ {
		ink := 0
		for x := int(box.X); x < int(box.X+box.W); x++ {
			p := im.RGBAAt(x, y)
			if dark && p.R > 120 || !dark && p.R < 140 {
				ink++
			}
		}
		if box.W > 0 && float32(ink) > box.W*.8 {
			return true
		}
	}
	return false
}

func TestStreamingLinkKeepsLabelAndOpensOnlyCompleteDestination(t *testing.T) {
	for _, dark := range []bool{false, true} {
		t.Run(fmt.Sprintf("dark=%v", dark), func(t *testing.T) {
			prefs := (app.ClientPreferences{}).Normalized()
			source := n.NewSignal("[查看报告]")
			done := n.NewSignal(false)
			var glyphs n.Rect
			decoration := &markdown.RangeDecoration{Start: 1, End: 1 + len("查看报告"), Draw: func(_ *n.Painter, r n.Rect) { glyphs = r }}
			options := markdown.Options{
				Theme:         replyTheme(prefs),
				Reveal:        &markdown.Reveal{Unit: markdown.AtOnce, Fade: -1},
				DecorateRange: func() *markdown.RangeDecoration { return decoration },
			}
			ui := n.NewTester(func() {
				applyAppearance(prefs)
				n.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(20), s.Background(s.Palette.Background)).Children(func() {
					markdown.Stream(source, done, &options).Style(s.Width(s.Fill))
				})
			}, 360, 120)
			defer ui.Close()
			ui.SetDark(dark)
			ui.Advance(time.Second)
			box := glyphs
			if box.W == 0 {
				t.Fatal(ui.Texts())
			}
			hit := n.Point{X: box.X + box.W/2, Y: box.Y + box.H/2}
			const dest = "https://example.com/report?q=1"
			for _, chunk := range []string{"(", " https://", "example.com/report", "?q=1", " \"打", "开\""} {
				source.Set(source.Peek() + chunk)
				ui.Frame()
				if glyphs != box || !slices.Equal(ui.Texts(), []string{"查看报告"}) {
					t.Fatalf("prefix %q changed the label: %v %v, want %v", source.Peek(), ui.Texts(), glyphs, box)
				}
				if !nativeUnderline(ui, box, dark) {
					t.Fatalf("prefix %q has no underline: %v", source.Peek(), box)
				}
				ui.ClickAt(hit)
				if len(ui.OpenedURLs()) != 0 {
					t.Fatal("opened partial link", ui.OpenedURLs())
				}
			}
			source.Set(source.Peek() + ")")
			ui.Frame()
			ui.ClickAt(hit)
			if !slices.Equal(ui.OpenedURLs(), []string{dest}) {
				t.Fatal("complete link not active during streaming", ui.OpenedURLs())
			}
			done.Set(true)
			ui.Frame()
			if glyphs != box {
				t.Fatal("label moved on completion", glyphs, box)
			}
		})
	}
}
