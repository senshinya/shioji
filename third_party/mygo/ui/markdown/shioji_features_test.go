package markdown

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
)

func TestDecorateRangeReactiveDrawLocateAndTableScroll(t *testing.T) {
	src := "Hello alpha and beta world.\n\n```go\nfunc needle() {}\n```\n\n" +
		"| C1 | C2 | C3 | C4 | C5 | C6 | C7 | C8 |\n" +
		"| --- | --- | --- | --- | --- | --- | --- | --- |\n" +
		"| one long cell text | two long cell text | three long cell text | four long cell text | five long cell text | six long cell text | seven long cell text | target_far_right |\n"

	alphaStart := strings.Index(src, "alpha")
	betaStart := strings.Index(src, "beta")
	codeStart := strings.Index(src, "needle")
	farRightStart := strings.Index(src, "target_far_right")

	var drawn []ui.Rect
	var located []ui.Rect
	makeDec := func(start, length int) *RangeDecoration {
		return &RangeDecoration{
			Start: start,
			End:   start + length,
			Draw: func(p *ui.Painter, r ui.Rect) {
				drawn = append(drawn, r)
				p.Fill(r, style.RGBA(255, 220, 0, 0.4), 2)
			},
			Locate: func(r ui.Rect) {
				located = append(located, r)
			},
		}
	}

	dec := ui.NewSignal[*RangeDecoration](makeDec(alphaStart, len("alpha")))
	var md *ViewElement
	tt := ui.NewTester(func() {
		ui.Column().Style(style.Width(500)).Children(func() {
			md = View(src, &Options{
				DecorateRange: dec.Get,
			})
		})
	}, 520, 600)
	defer tt.Close()
	tt.Frame()

	if len(drawn) == 0 || len(located) == 0 {
		t.Fatalf("expected initial DecorateRange Draw (%d) and Locate (%d) boxes for alpha", len(drawn), len(located))
	}
	alphaBox := drawn[0]
	if alphaBox.W <= 0 || alphaBox.H <= 0 {
		t.Fatalf("expected non-empty alpha box, got %+v", alphaBox)
	}

	// Reactively move decoration from alpha to beta without rebuilding view.
	drawn, located = nil, nil
	dec.Set(makeDec(betaStart, len("beta")))
	tt.Frame()
	if len(drawn) == 0 || len(located) == 0 {
		t.Fatalf("expected reactive DecorateRange Draw (%d) and Locate (%d) boxes for beta", len(drawn), len(located))
	}
	betaBox := drawn[0]
	if betaBox.X <= alphaBox.X {
		t.Fatalf("expected beta box (X=%.1f) right of alpha box (X=%.1f)", betaBox.X, alphaBox.X)
	}

	// Move decoration into a fenced code block.
	drawn, located = nil, nil
	dec.Set(makeDec(codeStart, len("needle")))
	tt.Frame()
	if len(drawn) == 0 || len(located) == 0 {
		t.Fatalf("expected code block DecorateRange Draw (%d) and Locate (%d) boxes", len(drawn), len(located))
	}
	if drawn[0].Y <= betaBox.Y {
		t.Fatalf("expected code needle box (Y=%.1f) below prose beta box (Y=%.1f)", drawn[0].Y, betaBox.Y)
	}

	// Move decoration into far-right cell of wide table and verify horizontal auto-scroll.
	drawn, located = nil, nil
	dec.Set(makeDec(farRightStart, len("target_far_right")))
	tt.Frame()
	tt.Frame()
	var scrollX float32
	for _, row := range md.st.root.kids.Peek() {
		if row.key.kind == parser.Table && row.tab != nil && row.tab.scroll != nil {
			scrollX = row.tab.scroll.X()
		}
	}
	if scrollX <= 0 {
		t.Fatalf("expected wide table to auto-scroll horizontally to far-right decorated cell, got scrollX=%.1f", scrollX)
	}

	// Clearing decoration stops drawing.
	drawn, located = nil, nil
	dec.Set(nil)
	tt.Frame()
	if len(drawn) != 0 || len(located) != 0 {
		t.Fatalf("expected no decoration Draw/Locate after setting nil, got drawn=%d located=%d", len(drawn), len(located))
	}
	assertCleanReactive(t, tt)
}

func TestLinkUnderlineAndOrderedListTnum(t *testing.T) {
	t.Run("LinkUnderline", func(t *testing.T) {
		src := "Visit [Example](https://example.com) now."
		var plainView, underView *ViewElement

		tt1 := ui.NewTester(func() {
			plainView = View(src, &Options{Theme: &Theme{LinkUnderline: false}})
		}, 400, 120)
		defer tt1.Close()
		tt1.Frame()

		tt2 := ui.NewTester(func() {
			underView = View(src, &Options{Theme: &Theme{LinkUnderline: true}})
		}, 400, 120)
		defer tt2.Close()
		tt2.Frame()

		if plainView.st.th.LinkUnderline {
			t.Fatal("expected plainView Theme.LinkUnderline to be false")
		}
		if !underView.st.th.LinkUnderline {
			t.Fatal("expected underView Theme.LinkUnderline to be true")
		}
		// Compare the span Style of "Example": LinkUnderline: true must differ from false.
		plainSpans := plainView.st.root.kids.Peek()[0].para.spans
		underSpans := underView.st.root.kids.Peek()[0].para.spans
		if len(plainSpans) < 2 || len(underSpans) < 2 {
			t.Fatalf("unexpected span counts: plain=%d under=%d", len(plainSpans), len(underSpans))
		}
		if plainSpans[1].Style == underSpans[1].Style {
			t.Fatal("expected Theme.LinkUnderline=true to produce a distinct underlined link span style")
		}
		assertCleanReactive(t, tt1)
		assertCleanReactive(t, tt2)
	})

	t.Run("ordered list two-digit marker stays single line", func(t *testing.T) {
		var sb strings.Builder
		for i := 1; i <= 12; i++ {
			sb.WriteString(itoa(i))
			sb.WriteString(". Item ")
			sb.WriteString(itoa(i))
			sb.WriteByte('\n')
		}
		var md *ViewElement
		tt := ui.NewTester(func() {
			md = View(sb.String(), nil)
		}, 400, 600)
		defer tt.Close()
		tt.Frame()

		listRow := md.st.root.kids.Peek()[0]
		if listRow.key.kind != parser.List || !listRow.key.ordered {
			t.Fatalf("expected ordered list row, got %+v", listRow.key)
		}
		markerW := listRow.width.Peek()
		if markerW <= 0 {
			t.Fatalf("expected positive ordered list marker width, got %.1f", markerW)
		}
		// Verify item 12's row height matches item 2's (both include ItemSpacing top padding;
		// no wrapped "." on two-digit markers).
		items := listRow.kids.Peek()
		if len(items) != 12 {
			t.Fatalf("expected 12 list items, got %d", len(items))
		}
		h2 := items[1].el.Bounds().H
		h12 := items[11].el.Bounds().H
		if math.Abs(float64(h12-h2)) > 0.5 {
			t.Fatalf("expected two-digit item height (%.1f) to match single-digit item height (%.1f)", h12, h2)
		}
		assertCleanReactive(t, tt)
	})
}

func TestCustomImageGalleryClickableInlineImageAndLinkMenu(t *testing.T) {
	var renderedImages []string
	var clickedLinks []string
	var menuLinks []string

	src := ui.NewSignal("See ![chart](assets/chart.png) and [section](#intro).\n\n![solo](assets/solo.png)\n")
	done := ui.NewSignal(true)

	tt := ui.NewTester(func() {
		Stream(src, done, &Options{
			Image: func(url, desc string) {
				renderedImages = append(renderedImages, url+"|"+desc)
				ui.Text("CUSTOM:" + desc)
			},
			OnLink: func(url string) {
				clickedLinks = append(clickedLinks, url)
			},
			LinkMenu: func(m *ui.Menu, url string) {
				menuLinks = append(menuLinks, url)
				m.Item("Open " + url)
			},
		})
	}, 600, 400)
	defer tt.Close()
	tt.Frame()

	if !tt.HasText("CUSTOM:chart") {
		t.Fatalf("expected prose-embedded custom image gallery to render CUSTOM:chart, texts=%v", tt.Texts())
	}
	if !tt.HasText("CUSTOM:solo") {
		t.Fatalf("expected standalone custom image to render CUSTOM:solo, texts=%v", tt.Texts())
	}
	if len(renderedImages) != 2 {
		t.Fatalf("expected 2 custom images rendered, got %v", renderedImages)
	}
	// Clicking the inline image description [chart] should trigger OnLink.
	chartLink, ok := findAccessNode(tt, ui.RoleLink, "[chart]")
	if !ok {
		t.Fatalf("expected inline image [chart] link node in access tree, nodes=%+v", tt.Access().Nodes)
	}
	tt.ClickAt(ui.Point{
		X: float32(chartLink.Bounds.X + chartLink.Bounds.W/2),
		Y: float32(chartLink.Bounds.Y + chartLink.Bounds.H/2),
	})
	if len(clickedLinks) != 1 || clickedLinks[0] != "assets/chart.png" {
		t.Fatalf("expected OnLink(assets/chart.png), got %v", clickedLinks)
	}
	// Right-clicking #intro anchor link should invoke LinkMenu (not suppressed for #).
	secLink, ok := findAccessNode(tt, ui.RoleLink, "section")
	if !ok {
		t.Fatalf("expected section link node in access tree")
	}
	tt.RightClickAt(ui.Point{
		X: float32(secLink.Bounds.X + secLink.Bounds.W/2),
		Y: float32(secLink.Bounds.Y + secLink.Bounds.H/2),
	})
	if len(menuLinks) == 0 || menuLinks[0] != "#intro" {
		t.Fatalf("expected LinkMenu for #intro anchor link, got %v", menuLinks)
	}
	tt.CloseMenu()
	assertCleanReactive(t, tt)

	// Without custom Options.Image, standalone image placeholder should be clickable and support LinkMenu.
	var soloClicked, soloMenu string
	tt2 := ui.NewTester(func() {
		View("![photo](files/photo.png)\n", &Options{
			OnLink: func(url string) { soloClicked = url },
			LinkMenu: func(m *ui.Menu, url string) {
				soloMenu = url
				m.Item("Copy " + url)
			},
		})
	}, 400, 200)
	defer tt2.Close()
	tt2.Frame()

	if err := tt2.Click("photo"); err != nil {
		t.Fatalf("click standalone image button: %v", err)
	}
	if soloClicked != "files/photo.png" {
		t.Fatalf("expected standalone image OnLink(files/photo.png), got %q", soloClicked)
	}
	if err := tt2.RightClick("photo"); err != nil {
		t.Fatalf("right-click standalone image button: %v", err)
	}
	if soloMenu != "files/photo.png" {
		t.Fatalf("expected standalone image LinkMenu(files/photo.png), got %q", soloMenu)
	}
	tt2.CloseMenu()
	assertCleanReactive(t, tt2)
}

func TestCodeBlockCopyButtonIconOnlyAndPerCharStreamingFade(t *testing.T) {
	t.Run("icon-only copy button 28x28", func(t *testing.T) {
		src := ui.NewSignal("```go\nfmt.Println(42)\n")
		done := ui.NewSignal(false)
		tt := ui.NewTester(func() {
			Stream(src, done, &Options{Reveal: &Reveal{Unit: AtOnce}})
		}, 500, 300)
		defer tt.Close()
		tt.Frame()

		btn, ok := findAccessNode(tt, ui.RoleButton, "Copy code")
		if !ok {
			t.Fatal("expected Copy code button")
		}
		if math.Abs(btn.Bounds.W-28) > 0.5 || math.Abs(btn.Bounds.H-28) > 0.5 {
			t.Fatalf("expected 28x28 icon-only copy button, got %+v", btn.Bounds)
		}
		// Close fence and finish stream so button becomes enabled and clickable.
		src.Set("```go\nfmt.Println(42)\n```\n")
		done.Set(true)
		tt.Frame()
		if err := tt.Click("Copy code"); err != nil {
			t.Fatalf("click Copy code: %v", err)
		}
		assertCleanReactive(t, tt)
	})

	t.Run("per-character code block streaming fade settles to baseSpans", func(t *testing.T) {
		full := "```go\npackage main\nfunc main() { println(\"hello\") }\n```\n"
		src := ui.NewSignal(full)
		done := ui.NewSignal(false)
		var md *ViewElement
		tt := ui.NewTester(func() {
			md = Stream(src, done, &Options{
				Reveal: &Reveal{Unit: ByCharacter, Fade: 180 * time.Millisecond, Smooth: true},
			})
		}, 600, 300)
		defer tt.Close()

		sawFadedChunk := false
		for i := 0; i < 60; i++ {
			tt.Advance(16 * time.Millisecond)
			for _, row := range md.st.root.kids.Peek() {
				if row.key.kind == parser.CodeBlock && row.code != nil {
					for _, ch := range row.code.chunks {
						if ch.isFaded && len(ch.faded) > 0 {
							sawFadedChunk = true
						}
					}
				}
			}
		}
		if !sawFadedChunk {
			t.Fatal("expected streaming code chunk to emit per-character faded spans")
		}

		done.Set(true)
		for i := 0; i < 80; i++ {
			tt.Advance(16 * time.Millisecond)
		}
		for _, row := range md.st.root.kids.Peek() {
			if row.key.kind == parser.CodeBlock && row.code != nil {
				for _, ch := range row.code.chunks {
					if ch.isFaded {
						t.Fatal("expected settled code chunk to restore baseSpans and clear isFaded")
					}
				}
			}
		}
		assertCleanReactive(t, tt)
	})

	t.Run("InitialShown mid-stream seeding skips already-shown prefix", func(t *testing.T) {
		prefix := "```go\nprintln(1)\n```\n\n"
		full := prefix + "Tail paragraph streaming now."
		src := ui.NewSignal(full)
		done := ui.NewSignal(false)
		var md *ViewElement
		tt := ui.NewTester(func() {
			md = Stream(src, done, &Options{
				Reveal: &Reveal{
					Unit:         ByCharacter,
					Fade:         180 * time.Millisecond,
					Smooth:       true,
					InitialShown: len(prefix),
				},
			})
		}, 600, 300)
		defer tt.Close()
		tt.Frame()

		if md.st.reveal.shown < len(prefix) {
			t.Fatalf("expected InitialShown seed >= %d, got %d", len(prefix), md.st.reveal.shown)
		}
		if md.st.blockSeeded < len(prefix) {
			t.Fatalf("expected blockSeeded >= %d, got %d", len(prefix), md.st.blockSeeded)
		}
		// Seeded code block before InitialShown must NOT entrance-fade.
		for _, row := range md.st.root.kids.Peek() {
			if row.key.kind == parser.CodeBlock {
				if row.alpha.Peek() < 1 || !row.entranceDone {
					t.Fatalf("seeded code block should not entrance-fade: alpha=%.2f entranceDone=%v", row.alpha.Peek(), row.entranceDone)
				}
			}
		}
		assertCleanReactive(t, tt)
	})
}
