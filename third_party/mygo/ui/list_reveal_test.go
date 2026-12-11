package ui

import (
	"fmt"
	"math"
	"strconv"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
)

func TestListRevealDoesNotTreatEmptyRowsAsClippedContent(t *testing.T) {
	for _, fromEnd := range []bool{false, true} {
		hs := rowHeights{n: 5, def: 20}
		for i, height := range []float32{20, 0, 0, 20, 40} {
			hs.set(i, height)
		}
		hs.reveals = []ListReveal{{First: 0, End: 5, Progress: .875, FromEnd: fromEnd}}
		for _, direction := range []int{-1, 1} {
			if got := hs.nextVisible(2, direction); got != 2 {
				t.Errorf("fromEnd=%v direction=%d: empty row moved to %d; clipping must not skip visible neighbours", fromEnd, direction, got)
			}
		}
	}
}

func TestListRevealKeepsEmptyRowsScrollableDuringAnimation(t *testing.T) {
	heights := []float32{20, 0, 0, 20, 40}
	items := NewSignalFunc(intRange(len(heights)), nil)
	reveals := NewSignalFunc([]ListReveal(nil), nil)
	var list *ListElement[int, int]
	tester := NewTester(func() {
		list = List(items, func(i int) int { return i }, func(i int, _ ListRow) {
			Column().Style(style.Height(style.Length(heights[i]))).Children(func() {
				if heights[i] > 0 {
					Text("row" + strconv.Itoa(i))
				}
			})
		}).Style(style.Width(style.Fill), style.Height(style.Fill)).Reveals(reveals)
	}, 300, 220)
	reveals.Set([]ListReveal{{First: 0, End: 5, Progress: .875}})
	list.v.hs.reveals = reveals.Peek()
	if got := list.v.hs.nextVisible(2, -1); got > 2 {
		t.Fatalf("backward traversal moves forward to row %d", got)
	}
	for _, fromEnd := range []bool{false, true} {
		for _, progress := range []float32{.875, .5, 0, .25, 1} {
			reveals.Set([]ListReveal{{First: 0, End: 5, Progress: progress, FromEnd: fromEnd}})
			list.ScrollTo(4, style.End)
			tester.Advance(20 * time.Millisecond)
			if progress == 1 {
				for _, name := range []string{"row0", "row3", "row4"} {
					if _, ok := tester.Find(name); !ok {
						t.Fatalf("fromEnd=%v: visible neighbour %s was skipped", fromEnd, name)
					}
				}
			}
		}
	}
}

func TestListTrailingRevealKeepsThePartialRowsBottomContent(t *testing.T) {
	items := NewSignalFunc(intRange(2), nil)
	reveals := NewSignalFunc([]ListReveal(nil), nil)
	var list *ListElement[int, int]
	tester := NewTester(func() {
		list = List(items, func(i int) int { return i }, func(i int, _ ListRow) {
			Column().Style(style.Height(60)).Children(func() {
				Text("head" + strconv.Itoa(i)).Style(style.Height(20))
				Box().Style(style.Height(20))
				Text("tail" + strconv.Itoa(i)).Style(style.Height(20))
			})
		}).Style(style.Width(style.Fill), style.Height(style.Fill)).Reveals(reveals)
	}, 300, 220)
	full, ok := tester.Find("tail1")
	if !ok {
		t.Fatal("missing native content before reveal")
	}
	reveals.Set([]ListReveal{{First: 0, End: 2, Progress: .5, MaxHeight: 100, FromEnd: true}})
	for i := 0; i < 5; i++ {
		tester.Frame()
		clipped, ok := tester.Find("tail1")
		if !ok || math.Abs(float64(clipped.Y-(full.Y-70))) > .5 {
			t.Fatalf("leading clipping moves the wrong part of the row or accumulates on relayout: frame=%d full=%v clipped=%v natural=%v/%v visible=%v/%v offset=%v top=%v anchor=%d off=%v", i, full, clipped, list.v.hs.naturalHeight(0), list.v.hs.naturalHeight(1), list.v.hs.height(0), list.v.hs.height(1), list.v.hs.revealOffset(1), list.v.hs.top(2, 0), list.v.anchor, list.v.off)
		}
	}
}

func TestListRevealCanCollapseFromItsTrailingControl(t *testing.T) {
	hs := rowHeights{n: 102, def: 20, gap: 4}
	hs.reveals = []ListReveal{{First: 1, End: 101, Progress: .5, MaxHeight: 200, FromEnd: true}}
	if got := hs.top(101, 4); got != 124 {
		t.Fatal("trailing reveal has the wrong total height", got)
	}
	// The 100-DIP suffix contains four complete 24-DIP steps and four
	// extra DIPs. Those four are the preceding gap, so row 96 is hidden.
	if hs.height(96) != 0 || hs.height(97) != 20 || hs.top(97, 4) != 28 || hs.top(100, 4) != 100 {
		t.Fatal("trailing reveal exposes the start instead of the latest rows", hs.height(96), hs.top(97, 4), hs.top(100, 4))
	}
	if hs.nextVisible(50, 1) != 97 || hs.nextVisible(50, -1) != 0 {
		t.Fatal("hidden prefix is not skipped in both directions")
	}
	hs.reveals[0].Progress = .625 // 125 DIP, including 1 DIP of row 95.
	if hs.height(95) != 1 || hs.revealOffset(95) != 19 {
		t.Fatal("partial leading row loses its clipped content offset", hs.height(95), hs.revealOffset(95))
	}
}

func TestListRevealCapsOnlyTheAnimatedPrefix(t *testing.T) {
	hs := rowHeights{n: 102, def: 20, gap: 4}
	hs.reveals = []ListReveal{{First: 1, End: 101, Progress: .5, MaxHeight: 200}}
	if got := hs.top(101, 4); got != 124 {
		t.Fatal("following rows do not use the capped animated height", got)
	}
	if got := hs.height(5); got != 4 {
		t.Fatal("last exposed row does not clip at the same prefix", got)
	}
	if hs.height(6) != 0 || hs.nextVisible(6, 1) != 101 || hs.nextVisible(90, -1) != 5 {
		t.Fatal("hidden suffix is not skipped in both directions")
	}
	for _, test := range []struct {
		progress, limit float32
		want            float64
	}{
		{0, 200, 24},
		{1, 200, 2424}, // Settled open rows retain their full scrollable extent.
		{.5, 0, 1224},  // Existing callers retain natural-height interpolation.
		{.5, 4000, 1224},
	} {
		hs.reveals[0].Progress, hs.reveals[0].MaxHeight = test.progress, test.limit
		if got := hs.top(101, 4); got != test.want {
			t.Fatalf("progress=%v limit=%v: got %v, want %v", test.progress, test.limit, got, test.want)
		}
	}
}

func TestListRevealCanReserveSpaceForALiftedRow(t *testing.T) {
	source := Rect{X: 72, Y: 156, W: 100, H: 24}
	ink := style.RGB(205, 30, 69)
	items := NewSignalFunc([]string{"history", "footer"}, nil)
	reveals := NewSignalFunc([]ListReveal(nil), nil)
	tester := NewTester(func() {
		List(items, func(s string) string { return s }, func(key string, _ ListRow) {
			switch key {
			case "history":
				Box().Style(style.Height(48))
			case "sent":
				Column().Style(style.Height(60)).Children(func() {
					Box().Style(
						style.Width(100),
						style.Height(24),
						style.Background(ink),
						Animate(&Transition{
							From:      &source,
							Position:  true,
							Lift:      true,
							Animation: Animation{Duration: 480 * time.Millisecond, Ease: Linear},
						}),
					)
				})
			case "footer":
				Text("Footer").Style(style.Height(24))
			}
		}).Style(style.Width(style.Fill), style.Height(style.Fill)).Reveals(reveals)
	}, 260, 220)
	footer, ok := tester.Find("Footer")
	if !ok {
		t.Fatal("missing the original footer")
	}
	items.Set([]string{"history", "sent", "footer"})
	reveals.Set([]ListReveal{{First: 1, End: 2, Progress: 0, LayoutOnly: true}})
	tester.Frame()
	r, g, b, _ := tester.Image().At(80, 164).RGBA()
	if r>>8 != uint32(ink.R) || g>>8 != uint32(ink.G) || b>>8 != uint32(ink.B) {
		t.Fatalf("the first frame did not paint the lifted row at its source: %02x%02x%02x", r>>8, g>>8, b>>8)
	}
	after, ok := tester.Find("Footer")
	if !ok || math.Abs(float64(after.Y-footer.Y)) > .5 {
		t.Fatalf("the lifted row moved the footer before it occupied any height: %v -> %v", footer, after)
	}
}

func TestListRevealCachesMeasuredHeightsAndRespectsMaxHeight(t *testing.T) {
	const toolCount = 200
	makeItems := func(expanded bool) []string {
		if !expanded {
			return []string{"heading", "footer"}
		}
		out := make([]string, 0, toolCount+2)
		out = append(out, "heading")
		for i := range toolCount {
			out = append(out, "tool-"+strconv.Itoa(i))
		}
		out = append(out, "footer")
		return out
	}
	items := NewSignalFunc(makeItems(false), nil)
	reveals := NewSignalFunc([]ListReveal(nil), nil)
	built := 0
	var list *ListElement[string, string]
	tester := NewTester(func() {
		list = List(items, func(k string) string { return k }, func(k string, _ ListRow) {
			built++
			switch k {
			case "heading":
				Text("Heading").Style(style.Height(30))
			case "footer":
				Text("Footer").Style(style.Height(80))
			default:
				Text(k).Style(style.Height(20))
			}
		}).Style(style.Width(style.Fill), style.Height(style.Fill)).Reveals(reveals)
	}, 320, 500)

	footerBefore, ok := tester.Find("Footer")
	if !ok {
		t.Fatal("missing collapsed footer")
	}

	// Expand at progress 0: row 1 is now "tool-0" (height 20, different key from "footer").
	// Pre-measurement must invalidate the stale key at row 1 and cap measurement to MaxHeight=100 (5 rows).
	built = 0
	items.Set(makeItems(true))
	reveals.Set([]ListReveal{{First: 1, End: 1 + toolCount, Progress: 0, MaxHeight: 100}})
	tester.Frame()
	if built > 12 {
		t.Fatalf("frame 1 pre-measured beyond MaxHeight cap: built=%d", built)
	}
	if got := list.v.hs.naturalHeight(1); got != 20 {
		t.Fatalf("stale height from previous key was not re-measured: got %v, want 20", got)
	}

	// Mid-reveal (progress 0.2 -> 20px visible = 1 tool row): already-measured hidden rows
	// must NOT be rebuilt or linked into the scene tree.
	built = 0
	reveals.Set([]ListReveal{{First: 1, End: 1 + toolCount, Progress: 0.2, MaxHeight: 100}})
	tester.Frame()
	if built > 8 {
		t.Fatalf("cached reveal rebuilt hidden rows: built=%d", built)
	}
	if _, visible := tester.Find("tool-4"); visible {
		t.Fatal("hidden cached reveal row was linked into visible layout")
	}
	footerMid, ok := tester.Find("Footer")
	if !ok || math.Abs(float64(footerMid.Y-(footerBefore.Y+20))) > .5 {
		t.Fatalf("footer did not track MaxHeight*progress accurately: before=%v mid=%v", footerBefore, footerMid)
	}
}

func TestListKeepRowRevealWithinContent(t *testing.T) {
	t.Run("glides-short-range-above-overlay", func(t *testing.T) {
		for _, reduced := range []bool{false, true} {
			const (
				prefixCount = 14
				childCount  = 4
				topInset    = float32(48)
				bottomInset = float32(8)
				overlayH    = float32(80)
			)
			makeItems := func(open bool) []string {
				out := make([]string, 0, prefixCount+childCount+2)
				for i := range prefixCount {
					out = append(out, fmt.Sprintf("pre-%d", i))
				}
				out = append(out, "heading")
				if open {
					for i := range childCount {
						out = append(out, fmt.Sprintf("child-%d", i))
					}
				}
				out = append(out, "footer")
				return out
			}
			items := NewSignalFunc(makeItems(false), nil)
			reveals := NewSignalFunc([]ListReveal(nil), nil)
			var list *ListElement[string, string]
			tester := NewTester(func() {
				list = List(items, func(k string) string { return k }, func(k string, _ ListRow) {
					switch {
					case k == "heading" || k == "footer" || len(k) >= 6 && k[:6] == "child-":
						Text(k).Style(style.Height(24))
					default:
						Text(k).Style(style.Height(30))
					}
				}).Style(style.Width(style.Fill), style.Height(style.Fill)).FollowEnd().Reveals(reveals)
				dock := Column().Style(style.Position(style.Absolute), style.Left(0), style.Right(0), style.Bottom(0), style.Height(style.Length(overlayH)))
				list.EndOverlay(dock)
			}, 320, 400)
			tester.SetReduceMotion(reduced)
			tester.Frame()
			before, ok := tester.Find("heading")
			if !ok {
				t.Fatal("missing heading before open")
			}
			items.Set(makeItems(true))
			if !reduced {
				reveals.Set([]ListReveal{{First: prefixCount + 1, End: prefixCount + 1 + childCount, Progress: 0}})
			}
			list.KeepRowRevealWithinContent(
				prefixCount, before.Y,
				prefixCount+1, prefixCount+1+childCount,
				topInset, bottomInset,
				Animation{Duration: 160 * time.Millisecond, Ease: Linear},
			)
			tester.Frame()
			if !reduced {
				start, _ := tester.Find("heading")
				if math.Abs(float64(start.Y-before.Y)) > .5 {
					t.Fatalf("reveal snapped on frame 0: before=%v start=%v", before.Y, start.Y)
				}
				reveals.Set([]ListReveal{{First: prefixCount + 1, End: prefixCount + 1 + childCount, Progress: 0.5}})
				tester.Advance(80 * time.Millisecond)
				mid, _ := tester.Find("heading")
				if !(mid.Y < before.Y-10) {
					t.Fatalf("heading did not glide upward mid-reveal: before=%v mid=%v", before.Y, mid.Y)
				}
				reveals.Set(nil)
				tester.Advance(100 * time.Millisecond)
			}
			after, ok := tester.Find("heading")
			lastChild, lastOK := tester.Find("child-3")
			if !ok || !lastOK {
				t.Fatalf("revealed range missing after settle: heading=%v lastChild=%v", ok, lastOK)
			}
			visibleBottom := float32(400) - overlayH - bottomInset
			if lastChild.Y+lastChild.H > visibleBottom+1 {
				t.Fatalf("last revealed child remains clipped below overlay: lastChild=%+v visibleBottom=%v", lastChild, visibleBottom)
			}
			if after.Y < topInset-1 {
				t.Fatalf("heading lifted above topInset: after=%+v topInset=%v", after, topInset)
			}
		}
	})

	t.Run("clamps-long-range-at-top-inset-and-scroll-cancels-glide", func(t *testing.T) {
		const (
			prefixCount = 14
			childCount  = 200
			topInset    = float32(56)
			bottomInset = float32(8)
			overlayH    = float32(80)
		)
		makeItems := func(open bool) []string {
			out := make([]string, 0, prefixCount+childCount+2)
			for i := range prefixCount {
				out = append(out, fmt.Sprintf("pre-%d", i))
			}
			out = append(out, "heading")
			if open {
				for i := range childCount {
					out = append(out, fmt.Sprintf("child-%d", i))
				}
			}
			out = append(out, "footer")
			return out
		}
		items := NewSignalFunc(makeItems(false), nil)
		reveals := NewSignalFunc([]ListReveal(nil), nil)
		built := 0
		var list *ListElement[string, string]
		tester := NewTester(func() {
			list = List(items, func(k string) string { return k }, func(k string, _ ListRow) {
				built++
				switch {
				case k == "heading" || k == "footer" || len(k) >= 6 && k[:6] == "child-":
					Text(k).Style(style.Height(24))
				default:
					Text(k).Style(style.Height(30))
				}
			}).Style(style.Width(style.Fill), style.Height(style.Fill)).FollowEnd().Reveals(reveals)
			dock := Column().Style(style.Position(style.Absolute), style.Left(0), style.Right(0), style.Bottom(0), style.Height(style.Length(overlayH)))
			list.EndOverlay(dock)
		}, 320, 400)
		tester.Frame()
		before, _ := tester.Find("heading")
		built = 0
		items.Set(makeItems(true))
		reveals.Set([]ListReveal{{
			First:     prefixCount + 1,
			End:       prefixCount + 1 + childCount,
			Progress:  0,
			MaxHeight: 400 - overlayH - topInset,
		}})
		list.KeepRowRevealWithinContent(
			prefixCount, before.Y,
			prefixCount+1, prefixCount+1+childCount,
			topInset, bottomInset,
			Animation{Duration: 160 * time.Millisecond, Ease: Linear},
		)
		tester.Frame()
		if built >= 60 {
			t.Fatalf("clamped reveal mounted offscreen rows: built=%d", built)
		}
		reveals.Set(nil)
		tester.Advance(200 * time.Millisecond)
		after, ok := tester.Find("heading")
		if !ok || math.Abs(float64(after.Y-topInset)) > 1 {
			t.Fatalf("long reveal did not clamp heading to topInset=%v: after=%+v", topInset, after)
		}

		// User scrolling mid-glide releases the reveal anchor immediately.
		items.Set(makeItems(false))
		list.ScrollToEnd()
		tester.Frame()
		before2, _ := tester.Find("heading")
		items.Set(makeItems(true))
		reveals.Set([]ListReveal{{
			First:     prefixCount + 1,
			End:       prefixCount + 1 + childCount,
			Progress:  0.25,
			MaxHeight: 400 - overlayH - topInset,
		}})
		list.KeepRowRevealWithinContent(
			prefixCount, before2.Y,
			prefixCount+1, prefixCount+1+childCount,
			topInset, bottomInset,
			Animation{Duration: 160 * time.Millisecond, Ease: Linear},
		)
		tester.Frame()
		tester.Advance(40 * time.Millisecond)
		tester.Scroll(Point{160, 200}, 0, -30)
		tester.Frame()
		afterScroll, ok := tester.Find("heading")
		if !ok {
			t.Fatal("heading lost after manual scroll")
		}
		reveals.Set(nil)
		tester.Advance(200 * time.Millisecond)
		settled, ok := tester.Find("heading")
		if !ok || math.Abs(float64(settled.Y-afterScroll.Y)) > 1 {
			t.Fatalf("manual scroll did not cancel reveal glide: afterScroll=%+v settled=%+v", afterScroll, settled)
		}
	})

	t.Run("keeps-stationary-when-range-already-fits", func(t *testing.T) {
		makeItems := func(open bool) []string {
			out := make([]string, 0, 13)
			for i := range 3 {
				out = append(out, fmt.Sprintf("row-%d", i))
			}
			out = append(out, "heading")
			if open {
				for i := range 3 {
					out = append(out, fmt.Sprintf("child-%d", i))
				}
			}
			for i := 4; i < 10; i++ {
				out = append(out, fmt.Sprintf("row-%d", i))
			}
			return out
		}
		items := NewSignalFunc(makeItems(false), nil)
		reveals := NewSignalFunc([]ListReveal(nil), nil)
		var list *ListElement[string, string]
		tester := NewTester(func() {
			list = List(items, func(k string) string { return k }, func(k string, _ ListRow) {
				switch {
				case k == "heading" || len(k) >= 6 && k[:6] == "child-":
					Text(k).Style(style.Height(24))
				default:
					Text(k).Style(style.Height(30))
				}
			}).Style(style.Width(style.Fill), style.Height(style.Fill)).Reveals(reveals)
		}, 320, 500)
		tester.Frame()
		before, _ := tester.Find("heading")
		items.Set(makeItems(true))
		reveals.Set([]ListReveal{{First: 4, End: 7, Progress: 0}})
		list.KeepRowRevealWithinContent(3, before.Y, 4, 7, 48, 8, Animation{Duration: 160 * time.Millisecond, Ease: Linear})
		for _, p := range []float32{0, 0.5, 1} {
			if p < 1 {
				reveals.Set([]ListReveal{{First: 4, End: 7, Progress: p}})
			} else {
				reveals.Set(nil)
			}
			tester.Advance(80 * time.Millisecond)
			current, ok := tester.Find("heading")
			if !ok || math.Abs(float64(current.Y-before.Y)) > .5 {
				t.Fatalf("fitting range moved heading at p=%v: before=%+v current=%+v", p, before, current)
			}
		}
	})
}

func TestListAtEndWithHiddenTrailingReveal(t *testing.T) {
	const heading = 20
	const total = 26
	items := NewSignalFunc(intRange(total), nil)
	reveals := NewSignalFunc([]ListReveal(nil), nil)
	var list *ListElement[int, int]
	tester := NewTester(func() {
		list = List(items, func(i int) int { return i }, func(i int, _ ListRow) {
			switch {
			case i == heading:
				Text("heading").Style(style.Height(24))
			case i > heading:
				Text(fmt.Sprintf("child-%d", i)).Style(style.Height(36))
			default:
				Text(fmt.Sprintf("row-%d", i)).Style(style.Height(40))
			}
		}).Style(style.Width(style.Fill), style.Height(style.Fill)).FollowEnd().Reveals(reveals)
	}, 320, 400)
	tester.Frame()
	if !list.AtEnd() || !list.FollowingEnd() {
		t.Fatalf("list did not start at end: atEnd=%t following=%t", list.AtEnd(), list.FollowingEnd())
	}
	before, ok := tester.Find("heading")
	if !ok {
		t.Fatal("missing heading")
	}
	list.KeepRowWithinContent(heading, before.Y)
	for _, p := range []float32{0.8, 0.5, 0.2, 0.05, 0} {
		reveals.Set([]ListReveal{{First: heading + 1, End: total, Progress: p}})
		tester.Frame()
		if !list.AtEnd() {
			t.Fatalf("list reported AtEnd()=false while anchored at bottom with trailing hidden reveal p=%v", p)
		}
	}
}
