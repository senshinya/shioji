package markdown

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
)

func paragraphRuneAlphas(p *para) (runes []rune, alphas []float32) {
	for _, pc := range p.pieces {
		for _, sp := range pc.spans {
			// Skip invisible joiners / inline object placeholders.
			if sp.Text == string(linkIconJoiner) || sp.Text == "￼" {
				continue
			}
			a := float32(1)
			if sp.Color.A > 0 && sp.Color.A < 255 {
				a = float32(sp.Color.A) / 255
			}
			for _, r := range sp.Text {
				runes = append(runes, r)
				alphas = append(alphas, a)
			}
		}
	}
	return runes, alphas
}

func TestCodeBlockEntranceFadeAndRevealed(t *testing.T) {
	src := "Intro line.\n\n"
	streaming := true
	var lastRevealed bool
	var lastState *viewState
	var active bool

	opts := &Options{
		Reveal: &Reveal{
			Unit:   ByCharacter,
			Fade:   180 * time.Millisecond,
			Smooth: true,
		},
		OnRevealState: func(a bool) { active = a },
	}

	tester := ui.NewTester(func(c *ui.Context) {
		var el ui.Element
		if streaming {
			el = Stream(c, src, opts)
		} else {
			el = View(c, src, opts)
		}
		lastRevealed = Revealed(el)
		st := ui.Local(el, stateKey{}, func() *viewState { return nil })
		if st != nil {
			lastState = *st
		}
	}, 600, 400)

	// Let the intro paragraph fully settle (> 300ms).
	for i := 0; i < 30; i++ {
		tester.Advance(16 * time.Millisecond)
	}

	// Now append a fenced Go code block.
	src += "```go\nfmt.Println(1)\n```\n"
	tester.Frame()
	sawCodeEntrance := false
	var prevAlpha float32
	for i := 0; i < 40; i++ {
		tester.Advance(16 * time.Millisecond)
		if lastState == nil || lastState.doc == nil {
			continue
		}
		for bi := 1; bi < lastState.doc.Len(); bi++ {
			b := lastState.doc.Block(bi)
			if b.Kind == parser.CodeBlock {
				key := blockFadeKey{start: b.Start, kind: b.Kind}
				if born, ok := lastState.blockBorn[key]; ok {
					age := lastState.blockNow.Sub(born)
					if age < lastState.blockFadeDur {
						sawCodeEntrance = true
						a := max(float32(0.02), easeOut(float32(age)/float32(lastState.blockFadeDur)))
						if a+0.001 < prevAlpha {
							t.Fatalf("code block entrance alpha regressed: %.3f -> %.3f", prevAlpha, a)
						}
						prevAlpha = a
						if !lastState.blockFading {
							t.Fatalf("expected blockFading=true while code block entrance age=%v < %v", age, lastState.blockFadeDur)
						}
						if lastRevealed {
							t.Fatalf("expected Revealed=false while code block entrance is fading")
						}
						if !active {
							t.Fatalf("expected OnRevealState(true) while code block entrance is fading")
						}
					}
				}
			}
		}
	}
	if !sawCodeEntrance {
		t.Fatalf("expected code block to animate its entrance over %v during streaming", blockEntranceMinFade)
	}

	// Finish stream and drain completely.
	streaming = false
	tester.Frame()
	for i := 0; i < 60; i++ {
		tester.Advance(16 * time.Millisecond)
	}
	if !lastRevealed {
		t.Fatalf("expected Revealed=true after stream and entrance fade finish")
	}
	if active {
		t.Fatalf("expected OnRevealState(false) after stream and entrance fade finish")
	}
}

func TestStaticAndReduceMotionHaveNoBlockEntranceFade(t *testing.T) {
	src := "Intro\n\n```go\nfmt.Println(1)\n```\n\n| A | B |\n| --- | --- |\n| 1 | 2 |\n"

	// 1. Historical static View (never streamed) must be immediately revealed with no block fading.
	t.Run("static_view", func(t *testing.T) {
		var revealed bool
		var st *viewState
		opts := &Options{Reveal: &Reveal{Unit: ByCharacter, Fade: 180 * time.Millisecond, Smooth: true}}
		tester := ui.NewTester(func(c *ui.Context) {
			el := View(c, src, opts)
			revealed = Revealed(el)
			p := ui.Local(el, stateKey{}, func() *viewState { return nil })
			if p != nil {
				st = *p
			}
		}, 600, 400)
		tester.Frame()
		if st == nil || st.blockFading {
			t.Fatalf("static View should not trigger block entrance fade")
		}
		if !revealed {
			t.Fatalf("static View should be Revealed on first frame")
		}
	})

	// 2. ReduceMotion disables block entrance fade even while streaming.
	t.Run("reduce_motion", func(t *testing.T) {
		var st *viewState
		opts := &Options{Reveal: &Reveal{Unit: ByCharacter, Fade: 180 * time.Millisecond, Smooth: true}}
		tester := ui.NewTester(func(c *ui.Context) {
			el := Stream(c, src, opts)
			p := ui.Local(el, stateKey{}, func() *viewState { return nil })
			if p != nil {
				st = *p
			}
		}, 600, 400)
		tester.SetPreferences(ui.Preferences{ReduceMotion: true})
		for i := 0; i < 20; i++ {
			tester.Advance(16 * time.Millisecond)
			if st != nil && st.blockFading {
				t.Fatalf("ReduceMotion must disable block entrance fade")
			}
		}
	})

	// 3. AtOnce disables block entrance fade even while streaming.
	t.Run("at_once", func(t *testing.T) {
		var revealed bool
		var st *viewState
		opts := &Options{Reveal: &Reveal{Unit: AtOnce, Fade: 180 * time.Millisecond}}
		tester := ui.NewTester(func(c *ui.Context) {
			el := Stream(c, src, opts)
			revealed = Revealed(el)
			p := ui.Local(el, stateKey{}, func() *viewState { return nil })
			if p != nil {
				st = *p
			}
		}, 600, 400)
		tester.Frame()
		if st == nil || st.blockFading {
			t.Fatalf("AtOnce must disable block entrance fade")
		}
		if !revealed {
			t.Fatalf("AtOnce should be Revealed immediately")
		}
	})
}

func TestTableChromeZeroDipAndFinalRowFade(t *testing.T) {
	src := "| ColA | ColB |\n"
	streaming := true
	var lastEl ui.Element
	var lastState *viewState

	opts := &Options{
		Reveal: &Reveal{
			Unit:   ByCharacter,
			Fade:   180 * time.Millisecond,
			Smooth: true,
		},
	}

	tester := ui.NewTester(func(c *ui.Context) {
		if streaming {
			lastEl = Stream(c, src, opts)
		} else {
			lastEl = View(c, src, opts)
		}
		p := ui.Local(lastEl, stateKey{}, func() *viewState { return nil })
		if p != nil {
			lastState = *p
		}
	}, 600, 400)

	// Let header paragraph completely finish revealing & fading (> 350ms).
	for i := 0; i < 35; i++ {
		tester.Advance(16 * time.Millisecond)
	}

	// Now append separator line so Paragraph converts into Table at same b.Start = 0!
	src += "| --- | --- |\n"
	tester.Frame()
	sawTableTransition := false
	for i := 0; i < 30; i++ {
		if i > 0 {
			tester.Advance(16 * time.Millisecond)
		}
		if lastState == nil || lastState.doc == nil {
			continue
		}
		for bi := 1; bi < lastState.doc.Len(); bi++ {
			b := lastState.doc.Block(bi)
			if b.Kind != parser.Table {
				continue
			}
			key := blockFadeKey{start: b.Start, kind: parser.Table}
			born, ok := lastState.blockBorn[key]
			if !ok {
				t.Fatalf("expected Table to record a fresh entrance birth timestamp when formed from Paragraph")
			}
			if lastState.blockNow.Sub(born) < lastState.blockFadeDur {
				sawTableTransition = true
				if !lastState.blockFading {
					t.Fatalf("expected blockFading=true during Table chrome entrance")
				}
				// Verify header cell text did NOT dip below full opacity!
				headerRow := bi + 1
				for cell := headerRow + 1; cell < lastState.doc.Block(headerRow).Next; cell = lastState.doc.Block(cell).Next {
					if cell < len(lastState.paras) && lastState.paras[cell].ok {
						_, alphas := paragraphRuneAlphas(&lastState.paras[cell].p)
						for idx, a := range alphas {
							if a < 0.99 {
								t.Fatalf("table header cell rune %d dipped to alpha %.3f during table chrome entrance", idx, a)
							}
						}
					}
				}
			}
		}
	}
	if !sawTableTransition {
		t.Fatalf("expected to observe Table chrome entrance animation after separator arrived")
	}

	// Now append a short body row while still streaming, then end the stream so
	// smoothStep drains quickly and b.Open turns false while row.Start is
	// still within the 180ms fade window.
	src += "| 1 | 2 |\n\nDone."
	tester.Frame()
	streaming = false
	tester.Frame()
	sawClosedTableFadingRow := false
	for i := 0; i < 40; i++ {
		if i > 0 {
			tester.Advance(16 * time.Millisecond)
		}
		if lastState == nil || lastState.doc == nil {
			continue
		}
		for bi := 1; bi < lastState.doc.Len(); bi++ {
			b := lastState.doc.Block(bi)
			if b.Kind == parser.Table && !b.Open && lastState.fade != nil {
				// Check the body row's fade is still active (not snapped by b.Open == false).
				for r := bi + 1; r < b.Next; r = lastState.doc.Block(r).Next {
					row := lastState.doc.Block(r)
					if !row.Header && lastState.fade(row.Start) < 1 {
						sawClosedTableFadingRow = true
					}
				}
			}
		}
	}
	if !sawClosedTableFadingRow {
		t.Fatalf("expected body row fade to continue smoothly even after table closes (b.Open=false)")
	}
}

func TestHealedInlineCodeAndMathPerCharFadeZeroReflash(t *testing.T) {
	full := "Run `revealCadence.smoothStep(now, src)` and $E = mc^2$ now."
	runes := []rune(full)
	cursor := 0
	streaming := true
	var lastState *viewState

	opts := &Options{
		Reveal: &Reveal{
			Unit:   ByCharacter,
			Fade:   180 * time.Millisecond,
			Smooth: true,
		},
	}

	tester := ui.NewTester(func(c *ui.Context) {
		var el ui.Element
		if streaming {
			el = Stream(c, string(runes[:cursor]), opts)
		} else {
			el = View(c, string(runes[:cursor]), opts)
		}
		p := ui.Local(el, stateKey{}, func() *viewState { return nil })
		if p != nil {
			lastState = *p
		}
	}, 600, 400)

	sawHealedCodePartialFade := false
	var prevRunes []rune
	var prevAlphas []float32

	for tick := 0; tick < 180; tick++ {
		mutated := false
		if cursor < len(runes) && tick%2 == 0 {
			cursor = min(len(runes), cursor+2)
			mutated = true
		}
		if cursor >= len(runes) && tick > 80 && streaming {
			streaming = false
			mutated = true
		}
		if mutated {
			tester.Frame()
		}
		tester.Advance(16 * time.Millisecond)
		if lastState == nil || lastState.doc == nil || len(lastState.paras) < 2 {
			continue
		}
		if !lastState.paras[1].ok {
			continue
		}
		curRunes, curAlphas := paragraphRuneAlphas(&lastState.paras[1].p)

		// While the inline code span is open (before closing backtick is revealed),
		// verify its tail characters fade smoothly (< 1.0) rather than popping at 1.0!
		if lastState.doc.Block(1).Healed() && len(curRunes) > 12 {
			for k := len(curAlphas) - 1; k >= max(0, len(curAlphas)-4); k-- {
				if curAlphas[k] < 0.99 {
					sawHealedCodePartialFade = true
					break
				}
			}
		}

		// Monotonic opacity invariant (RestyleMatch): no already-revealed character
		// may ever decrease in opacity across frames, including on closing ` or $.
		n := min(len(prevRunes), len(curRunes))
		for k := 0; k < n; k++ {
			if prevRunes[k] == curRunes[k] {
				if curAlphas[k]+0.005 < prevAlphas[k] {
					t.Fatalf("tick %d: rune %d (%q) regressed opacity %.3f -> %.3f (reflash!)\nprev=%q\ncur =%q",
						tick, k, curRunes[k], prevAlphas[k], curAlphas[k], string(prevRunes), string(curRunes))
				}
			}
		}
		prevRunes, prevAlphas = curRunes, curAlphas
	}

	if !sawHealedCodePartialFade {
		t.Fatalf("expected healed open inline code span to fade tail characters smoothly instead of popping at 100%%")
	}
	if lastState != nil && len(lastState.paras) > 1 && len(lastState.paras[1].prevRunes) != 0 {
		t.Fatalf("expected settled paragraph to release RestyleMatch prevRunes buffer, got len=%d", len(lastState.paras[1].prevRunes))
	}
}

func TestRestyleMatchMonotonicAcrossSyntaxClosure(t *testing.T) {
	cases := []struct {
		name string
		text string
	}{
		{"bold_and_italic", "Check **strong emphasis** and *italic text* here."},
		{"link_closure", "See [FlowDown renderer](https://github.com/Lakr233/FlowDown) details."},
		{"spaced_code_and_entity", "Use ` foo ` with &amp; and ~~strike~~ text."},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			runes := []rune(tc.text)
			cursor := 0
			streaming := true
			var lastState *viewState
			opts := &Options{
				Reveal: &Reveal{
					Unit:   ByCharacter,
					Fade:   180 * time.Millisecond,
					Smooth: true,
				},
			}
			tester := ui.NewTester(func(c *ui.Context) {
				var el ui.Element
				if streaming {
					el = Stream(c, string(runes[:cursor]), opts)
				} else {
					el = View(c, string(runes[:cursor]), opts)
				}
				p := ui.Local(el, stateKey{}, func() *viewState { return nil })
				if p != nil {
					lastState = *p
				}
			}, 600, 400)

			var prevRunes []rune
			var prevAlphas []float32
			for tick := 0; tick < 160; tick++ {
				mutated := false
				if cursor < len(runes) && tick%2 == 0 {
					cursor = min(len(runes), cursor+2)
					mutated = true
				}
				if cursor >= len(runes) && tick > 90 && streaming {
					streaming = false
					mutated = true
				}
				if mutated {
					tester.Frame()
				}
				tester.Advance(16 * time.Millisecond)
				if lastState == nil || len(lastState.paras) < 2 || !lastState.paras[1].ok {
					continue
				}
				curRunes, curAlphas := paragraphRuneAlphas(&lastState.paras[1].p)
				// Match common prefix or after syntax delimiter collapse.
				pi := 0
				for ci, r := range curRunes {
					if pi < len(prevRunes) && prevRunes[pi] == r {
						if curAlphas[ci]+0.005 < prevAlphas[pi] {
							t.Fatalf("tick %d: rune %d (%q) dimmed %.3f -> %.3f\nprev=%q\ncur =%q",
								tick, ci, r, prevAlphas[pi], curAlphas[ci], string(prevRunes), string(curRunes))
						}
						pi++
					}
				}
				prevRunes, prevAlphas = curRunes, curAlphas
			}
		})
	}
}
