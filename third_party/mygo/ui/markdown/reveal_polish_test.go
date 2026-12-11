package markdown

import (
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
)

func assertCleanReactive(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if got := tt.Untracked(); len(got) > 0 {
		t.Fatalf("unexpected untracked signal reads: %v", got)
	}
	if got := tt.OwnedWrites(); len(got) > 0 {
		t.Fatalf("unexpected owned-scope signal writes: %v", got)
	}
	if got := tt.StaticEffects(); len(got) > 0 {
		t.Fatalf("unexpected static effects: %v", got)
	}
}

func blockRuneAlphas(r *blockRow) (runes []rune, alphas []float32) {
	if len(r.prevRunes) > 0 {
		return slices.Clone(r.prevRunes), slices.Clone(r.prevAlphas)
	}
	for _, sp := range r.para.spans {
		if sp.Text == string(linkIconJoiner) || sp.Text == "\uFFFC" {
			continue
		}
		for _, ch := range sp.Text {
			runes = append(runes, ch)
			alphas = append(alphas, 1)
		}
	}
	return runes, alphas
}

func TestCodeBlockEntranceFadeAndRevealed(t *testing.T) {
	src := ui.NewSignal("Intro line.\n\n")
	done := ui.NewSignal(false)
	var md *ViewElement
	var active bool

	opts := &Options{
		Reveal: &Reveal{
			Unit:   ByCharacter,
			Fade:   180 * time.Millisecond,
			Smooth: true,
		},
		OnRevealState: func(a bool) { active = a },
	}

	tester := ui.NewTester(func() {
		md = Stream(src, done, opts)
	}, 600, 400)
	defer tester.Close()

	// Let the intro paragraph fully settle (> 300ms).
	for i := 0; i < 30; i++ {
		tester.Advance(16 * time.Millisecond)
	}

	// Now append a fenced Go code block.
	src.Set(src.Peek() + "```go\nfmt.Println(1)\n```\n")
	tester.Frame()
	sawCodeEntrance := false
	var prevAlpha float32
	for i := 0; i < 40; i++ {
		tester.Advance(16 * time.Millisecond)
		st := md.st
		if st == nil || st.doc == nil {
			continue
		}
		for _, row := range st.root.kids.Peek() {
			if row.key.kind != parser.CodeBlock {
				continue
			}
			if !row.born.IsZero() {
				age := st.blockNow.Sub(row.born)
				if age < st.blockFadeDur {
					sawCodeEntrance = true
					a := row.alpha.Peek()
					if a+0.001 < prevAlpha {
						t.Fatalf("code block entrance alpha regressed: %.3f -> %.3f", prevAlpha, a)
					}
					prevAlpha = a
					if !st.blockFading {
						t.Fatalf("expected blockFading=true while code block entrance age=%v < %v", age, st.blockFadeDur)
					}
					if md.Revealed().Peek() {
						t.Fatalf("expected Revealed=false while code block entrance is fading")
					}
					if !active {
						t.Fatalf("expected OnRevealState(true) while code block entrance is fading")
					}
				}
			}
		}
	}
	if !sawCodeEntrance {
		t.Fatalf("expected code block to animate its entrance over %v during streaming", blockEntranceMinFade)
	}

	// Finish stream and drain completely.
	done.Set(true)
	tester.Frame()
	for i := 0; i < 60; i++ {
		tester.Advance(16 * time.Millisecond)
	}
	if !md.Revealed().Peek() {
		t.Fatalf("expected Revealed=true after stream and entrance fade finish")
	}
	if active {
		t.Fatalf("expected OnRevealState(false) after stream and entrance fade finish")
	}
	assertCleanReactive(t, tester)
}

func TestStaticAndReduceMotionHaveNoBlockEntranceFade(t *testing.T) {
	src := "Intro\n\n```go\nfmt.Println(1)\n```\n\n| A | B |\n| --- | --- |\n| 1 | 2 |\n"

	// 1. Historical static View (never streamed) must be immediately revealed with no block fading.
	t.Run("static_view", func(t *testing.T) {
		var md *ViewElement
		opts := &Options{Reveal: &Reveal{Unit: ByCharacter, Fade: 180 * time.Millisecond, Smooth: true}}
		tester := ui.NewTester(func() {
			md = View(src, opts)
		}, 600, 400)
		defer tester.Close()
		tester.Frame()
		if md.st == nil || md.st.blockFading {
			t.Fatalf("static View should not trigger block entrance fade")
		}
		if !md.Revealed().Peek() {
			t.Fatalf("static View should be Revealed on first frame")
		}
		assertCleanReactive(t, tester)
	})

	// 2. ReduceMotion disables block entrance fade even while streaming.
	t.Run("reduce_motion", func(t *testing.T) {
		var md *ViewElement
		opts := &Options{Reveal: &Reveal{Unit: ByCharacter, Fade: 180 * time.Millisecond, Smooth: true}}
		tester := ui.NewTesterWith(func() {
			md = Stream(src, false, opts)
		}, 600, 400, ui.TesterOptions{ReduceMotion: true})
		defer tester.Close()
		for i := 0; i < 20; i++ {
			tester.Advance(16 * time.Millisecond)
			if md.st != nil && md.st.blockFading {
				t.Fatalf("ReduceMotion must disable block entrance fade")
			}
		}
		assertCleanReactive(t, tester)
	})

	// 3. AtOnce disables block entrance fade even while streaming.
	t.Run("at_once", func(t *testing.T) {
		var md *ViewElement
		opts := &Options{Reveal: &Reveal{Unit: AtOnce, Fade: 180 * time.Millisecond}}
		tester := ui.NewTester(func() {
			md = Stream(src, false, opts)
		}, 600, 400)
		defer tester.Close()
		tester.Frame()
		if md.st == nil || md.st.blockFading {
			t.Fatalf("AtOnce must disable block entrance fade")
		}
		if !md.Revealed().Peek() {
			t.Fatalf("AtOnce should be Revealed immediately")
		}
		assertCleanReactive(t, tester)
	})
}

func TestTableChromeZeroDipAndFinalRowFade(t *testing.T) {
	src := ui.NewSignal("| ColA | ColB |\n")
	done := ui.NewSignal(false)
	var md *ViewElement

	opts := &Options{
		Reveal: &Reveal{
			Unit:   ByCharacter,
			Fade:   180 * time.Millisecond,
			Smooth: true,
		},
	}

	tester := ui.NewTester(func() {
		md = Stream(src, done, opts)
	}, 600, 400)
	defer tester.Close()

	// Let header paragraph completely finish revealing & fading (> 350ms).
	for i := 0; i < 35; i++ {
		tester.Advance(16 * time.Millisecond)
	}

	// Now append separator line so Paragraph converts into Table at same b.Start = 0!
	src.Set(src.Peek() + "| --- | --- |\n")
	tester.Frame()
	sawTableTransition := false
	for i := 0; i < 30; i++ {
		if i > 0 {
			tester.Advance(16 * time.Millisecond)
		}
		st := md.st
		if st == nil || st.doc == nil {
			continue
		}
		for _, row := range st.root.kids.Peek() {
			if row.key.kind != parser.Table {
				continue
			}
			if row.born.IsZero() {
				t.Fatalf("expected Table to record a fresh entrance birth timestamp when formed from Paragraph")
			}
			if st.blockNow.Sub(row.born) < st.blockFadeDur {
				sawTableTransition = true
				if !st.blockFading {
					t.Fatalf("expected blockFading=true during Table chrome entrance")
				}
				if row.tab == nil || row.tab.chromeAlpha.Peek() >= 1 {
					t.Fatalf("expected table chromeAlpha < 1 during entrance, got %v", row.tab.chromeAlpha.Peek())
				}
				// Verify header cell text did NOT dip below full opacity!
				trows := row.kids.Peek()
				if len(trows) > 0 {
					for _, cell := range trows[0].kids.Peek() {
						_, alphas := blockRuneAlphas(cell)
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
	src.Set(src.Peek() + "| 1 | 2 |\n\nDone.")
	tester.Frame()
	done.Set(true)
	tester.Frame()
	sawClosedTableFadingRow := false
	for i := 0; i < 40; i++ {
		if i > 0 {
			tester.Advance(16 * time.Millisecond)
		}
		st := md.st
		if st == nil || st.doc == nil {
			continue
		}
		for _, row := range st.root.kids.Peek() {
			if row.key.kind != parser.Table {
				continue
			}
			b := st.doc.Block(row.i)
			if !b.Open && st.fade != nil {
				for _, tr := range row.kids.Peek() {
					if !tr.key.header && tr.alpha.Peek() < 1 {
						sawClosedTableFadingRow = true
					}
				}
			}
		}
	}
	if !sawClosedTableFadingRow {
		t.Fatalf("expected body row fade to continue smoothly even after table closes (b.Open=false)")
	}
	assertCleanReactive(t, tester)
}

func TestHealedInlineCodeAndMathPerCharFadeZeroReflash(t *testing.T) {
	full := "Run `revealCadence.smoothStep(now, src)` and $E = mc^2$ now."
	runes := []rune(full)
	cursor := 0
	src := ui.NewSignal("")
	done := ui.NewSignal(false)
	var md *ViewElement

	opts := &Options{
		Reveal: &Reveal{
			Unit:   ByCharacter,
			Fade:   180 * time.Millisecond,
			Smooth: true,
		},
	}

	tester := ui.NewTester(func() {
		md = Stream(src, done, opts)
	}, 600, 400)
	defer tester.Close()

	sawHealedCodePartialFade := false
	var prevRunes []rune
	var prevAlphas []float32

	for tick := 0; tick < 180; tick++ {
		if cursor < len(runes) && tick%2 == 0 {
			cursor = min(len(runes), cursor+2)
			src.Set(string(runes[:cursor]))
		}
		if cursor >= len(runes) && tick > 80 && !done.Peek() {
			done.Set(true)
		}
		tester.Advance(16 * time.Millisecond)
		st := md.st
		if st == nil || st.doc == nil {
			continue
		}
		kids := st.root.kids.Peek()
		if len(kids) == 0 || !kids[0].built {
			continue
		}
		row := kids[0]
		curRunes, curAlphas := blockRuneAlphas(row)

		// While the inline code span is open (before closing backtick is revealed),
		// verify its tail characters fade smoothly (< 1.0) rather than popping at 1.0!
		if st.doc.Block(row.i).Healed() && len(curRunes) > 12 {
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
	if kids := md.st.root.kids.Peek(); len(kids) > 0 && len(kids[0].prevRunes) != 0 {
		t.Fatalf("expected settled paragraph to release RestyleMatch prevRunes buffer, got len=%d", len(kids[0].prevRunes))
	}
	assertCleanReactive(t, tester)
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
			src := ui.NewSignal("")
			done := ui.NewSignal(false)
			var md *ViewElement
			opts := &Options{
				Reveal: &Reveal{
					Unit:   ByCharacter,
					Fade:   180 * time.Millisecond,
					Smooth: true,
				},
			}
			tester := ui.NewTester(func() {
				md = Stream(src, done, opts)
			}, 600, 400)
			defer tester.Close()

			var prevRunes []rune
			var prevAlphas []float32
			for tick := 0; tick < 160; tick++ {
				if cursor < len(runes) && tick%2 == 0 {
					cursor = min(len(runes), cursor+2)
					src.Set(string(runes[:cursor]))
				}
				if cursor >= len(runes) && tick > 90 && !done.Peek() {
					done.Set(true)
				}
				tester.Advance(16 * time.Millisecond)
				kids := md.st.root.kids.Peek()
				if len(kids) == 0 || !kids[0].built {
					continue
				}
				curRunes, curAlphas := blockRuneAlphas(kids[0])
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
			assertCleanReactive(t, tester)
		})
	}
}
