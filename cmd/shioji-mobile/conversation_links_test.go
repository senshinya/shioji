//go:build ios || android

package main

import (
	"bytes"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"shioji/internal/app"
	"shioji/internal/domain"
)

func TestConversationLinksKeepBodyInk(t *testing.T) {
	for _, dark := range []bool{false, true} {
		a := &mobileApp{model: app.NewModel()}
		const source = "[Read guide](https://example.org/guide) and [Report](https://example.org/report)"
		var hit ui.Rect
		var opened string
		u := ui.NewTesterWith(func() {
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(mobilePalette.canvas)).Children(func() {
				mark := &markdown.RangeDecoration{Start: 1, End: 11, Draw: func(_ *ui.Painter, r ui.Rect) { hit = r }}
				a.drawTranscriptMarkdown(nil, domain.Session{}, 16, mark, func(o *markdown.Options) {
					o.OnLink = func(dest string) { opened = dest }
					markdown.View(source, o).Selectable()
				})
				ui.RichText(func() {
					a.messageTextLinks(nil, domain.Session{}, "See https://example.org")
				}).Style(s.TextColor(mobilePalette.ink))
				th := a.reasoningMarkdownTheme(mobilePalette.secondary, ui.Font{Size: 12}, 18)
				if th.Link != th.Text || !th.LinkUnderline {
					t.Error("reasoning link should use the muted paragraph ink and an underline")
				}
			})
		}, 360, 120, ui.TesterOptions{Dark: dark})
		u.Advance(time.Second)
		im := u.Image()
		// A continuous line of neutral ink distinguishes an underlined link
		// from ordinary glyphs and from the default blue accent.
		underlined := false
		for y := int(hit.Y); y < int(hit.Y+hit.H); y++ {
			ink := 0
			for x := int(hit.X); x < int(hit.X+hit.W); x++ {
				p := im.RGBAAt(x, y)
				if (dark && p.R > 100 || !dark && p.R < 155) && max(p.R, p.G, p.B)-min(p.R, p.G, p.B) < 10 {
					ink++
				}
			}
			underlined = underlined || float32(ink) > hit.W*.8
		}
		if !underlined {
			t.Errorf("dark=%v: missing neutral underline in %v", dark, hit)
		}
		u.FingerDown(hit.Center())
		u.FingerUp(hit.Center())
		if opened != "https://example.org/guide" {
			t.Errorf("dark=%v: tapped link opened %q", dark, opened)
		}
		u.SetWindowActive(false)
		if !bytes.Equal(im.Pix, u.Image().Pix) {
			t.Errorf("dark=%v: links changed when the window became inactive", dark)
		}
		u.Close()
	}
}
