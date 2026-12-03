package ui

import (
	"fmt"
	"math"
	"strconv"
	"testing"
	"time"
)

func TestListRevealDoesNotTreatEmptyRowsAsClippedContent(t *testing.T) {
	for _, fromEnd := range []bool{false, true} {
		hs := listHeights{n: 5, def: 20}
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
	s := ListState{}
	heights := []float32{20, 0, 0, 20, 40}
	tester := NewTester(func(c *Context) {
		List(c, &s, len(heights), func(i int) {
			Column(c).Height(heights[i]).Children(func() {
				if heights[i] > 0 {
					Text(c, "row"+strconv.Itoa(i))
				}
			})
		}).Fill()
	}, 300, 220)
	// Fail before entering layout on the old implementation, which otherwise
	// loops forever between rows 3 and 4 while covering the viewport upwards.
	s.Reveals = []ListReveal{{First: 0, End: 5, Progress: .875}}
	s.heights.reveals = s.Reveals
	if got := s.heights.nextVisible(2, -1); got > 2 {
		t.Fatalf("backward traversal moves forward to row %d", got)
	}
	for _, fromEnd := range []bool{false, true} {
		s.Reveals[0].FromEnd = fromEnd
		for _, progress := range []float32{.875, .5, 0, .25, 1} {
			s.Reveals[0].Progress = progress
			s.ScrollTo(4, End)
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
	s := ListState{}
	tester := NewTester(func(c *Context) {
		List(c, &s, 2, func(i int) {
			Column(c).Height(60).Children(func() {
				Text(c, "head"+strconv.Itoa(i)).Height(20)
				Box(c).Height(20)
				Text(c, "tail"+strconv.Itoa(i)).Height(20)
			})
		}).Fill()
	}, 300, 220)
	full, ok := tester.Find("tail1")
	if !ok {
		t.Fatal("missing native content before reveal")
	}
	s.Reveals = []ListReveal{{First: 0, End: 2, Progress: .5, MaxHeight: 100, FromEnd: true}}
	for i := 0; i < 5; i++ {
		tester.Frame()
		clipped, ok := tester.Find("tail1")
		if !ok || math.Abs(float64(clipped.Y-(full.Y-70))) > .5 {
			t.Fatalf("leading clipping moves the wrong part of the row or accumulates on relayout: frame=%d full=%v clipped=%v natural=%v/%v visible=%v/%v offset=%v top=%v anchor=%d inset=%v", i, full, clipped, s.heights.naturalHeight(0), s.heights.naturalHeight(1), s.heights.height(0), s.heights.height(1), s.heights.revealOffset(1), s.heights.top(2, 0), s.anchor, s.inset)
		}
	}
}

func TestListRevealCanCollapseFromItsTrailingControl(t *testing.T) {
	hs := listHeights{n: 102, def: 20, gap: 4}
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
	hs := listHeights{n: 102, def: 20, gap: 4}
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
	state := ListState{}
	source := Rect{X: 72, Y: 156, W: 100, H: 24}
	ink := RGB(205, 30, 69)
	sending := false
	tester := NewTester(func(c *Context) {
		state.Key = func(index int) any {
			if sending && index == 1 {
				return "sent"
			}
			if index == 0 {
				return "history"
			}
			return "footer"
		}
		rows := 2
		if sending {
			rows++
		}
		List(c, &state, rows, func(index int) {
			switch state.Key(index) {
			case "history":
				Box(c).Height(48)
			case "sent":
				Column(c).Height(60).Children(func() {
					Box(c).Size(100, 24).Background(ink).Transition(ElementTransition{
						From: &source, Position: true, Lift: true,
						Duration: 480 * time.Millisecond, Ease: Linear,
					})
				})
			case "footer":
				Text(c, "Footer").Height(24)
			}
		}).Fill()
	}, 260, 220)
	footer, ok := tester.Find("Footer")
	if !ok {
		t.Fatal("missing the original footer")
	}
	sending = true
	state.Reveals = []ListReveal{{First: 1, End: 2, Progress: 0, LayoutOnly: true}}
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
	state := ListState{}
	expanded := false
	progress := float32(0)
	built := 0
	const toolCount = 200
	state.Key = func(i int) any {
		if i == 0 {
			return "heading"
		}
		if expanded && i >= 1 && i <= toolCount {
			return "tool-" + strconv.Itoa(i-1)
		}
		return "footer"
	}
	tester := NewTester(func(c *Context) {
		n := 2
		state.Reveals = nil
		if expanded {
			n += toolCount
			if progress < 1 {
				state.Reveals = []ListReveal{{First: 1, End: 1 + toolCount, Progress: progress, MaxHeight: 100}}
			}
		}
		List(c, &state, n, func(i int) {
			built++
			switch state.Key(i) {
			case "heading":
				Text(c, "Heading").Height(30)
			case "footer":
				Text(c, "Footer").Height(80)
			default:
				Text(c, "tool-"+strconv.Itoa(i-1)).Height(20)
			}
		}).Fill()
	}, 320, 500)

	// Start collapsed: row 1 is "footer" (height 80).
	footerBefore, ok := tester.Find("Footer")
	if !ok {
		t.Fatal("missing collapsed footer")
	}

	// Expand at progress 0: row 1 is now "tool-0" (height 20, different key from "footer").
	// Pre-measurement must invalidate the stale key at row 1 and cap measurement to MaxHeight=100 (5 rows).
	expanded = true
	progress = 0
	built = 0
	tester.Frame()
	if built > 12 {
		t.Fatalf("frame 1 pre-measured beyond MaxHeight cap: built=%d", built)
	}
	// Verify stale 80px height from "footer" was replaced by tool-0's 20px height.
	if got := state.heights.naturalHeight(1); got != 20 {
		t.Fatalf("stale height from previous key was not re-measured: got %v, want 20", got)
	}

	// Mid-reveal (progress 0.2 -> 20px visible = 1 tool row): already-measured hidden rows
	// must NOT be rebuilt via buildLate or linked into the scene tree.
	progress = 0.2
	built = 0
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
			var state ListState
			state.FollowEnd = true
			open := false
			progress := float32(0)
			const (
				prefixCount = 14
				childCount  = 4
				topInset    = float32(48)
				bottomInset = float32(8)
				overlayH    = float32(80)
			)
			totalRows := func() int {
				n := prefixCount + 2 // prefix + heading + footer
				if open {
					n += childCount
				}
				return n
			}
			state.Key = func(i int) any {
				if i < prefixCount {
					return fmt.Sprintf("pre-%d", i)
				}
				if i == prefixCount {
					return "heading"
				}
				if open && i <= prefixCount+childCount {
					return fmt.Sprintf("child-%d", i-prefixCount-1)
				}
				return "footer"
			}
			view := func(c *Context) {
				state.Reveals = state.Reveals[:0]
				if open && !reduced && progress < 1 {
					state.Reveals = append(state.Reveals, ListReveal{
						First:    prefixCount + 1,
						End:      prefixCount + 1 + childCount,
						Progress: progress,
					})
				}
				List(c, &state, totalRows(), func(i int) {
					switch {
					case i < prefixCount:
						Text(c, fmt.Sprintf("pre-%d", i)).Height(30)
					case i == prefixCount:
						Text(c, "heading").Height(24)
					case open && i <= prefixCount+childCount:
						Text(c, fmt.Sprintf("child-%d", i-prefixCount-1)).Height(24)
					default:
						Text(c, "footer").Height(24)
					}
				}).Fill()
				state.EndOverlay = Column(c).Absolute().Left(0).Right(0).Bottom(0).Height(overlayH)
			}
			tester := NewTester(view, 320, 400)
			tester.SetPreferences(Preferences{ReduceMotion: reduced})
			tester.Frame()
			before, ok := tester.Find("heading")
			if !ok {
				t.Fatal("missing heading before open")
			}
			open = true
			progress = 0
			state.KeepRowRevealWithinContent(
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
				progress = 0.5
				tester.Advance(80 * time.Millisecond)
				tester.Frame()
				mid, _ := tester.Find("heading")
				if !(mid.Y < before.Y-10) {
					t.Fatalf("heading did not glide upward mid-reveal: before=%v mid=%v", before.Y, mid.Y)
				}
				progress = 1
				tester.Advance(100 * time.Millisecond)
				tester.Frame()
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
		var state ListState
		state.FollowEnd = true
		open := false
		progress := float32(0)
		const (
			prefixCount = 14
			childCount  = 200
			topInset    = float32(56)
			bottomInset = float32(8)
			overlayH    = float32(80)
		)
		maxBuilt := 0
		totalRows := func() int {
			n := prefixCount + 2
			if open {
				n += childCount
			}
			return n
		}
		state.Key = func(i int) any {
			if i < prefixCount {
				return fmt.Sprintf("pre-%d", i)
			}
			if i == prefixCount {
				return "heading"
			}
			if open && i <= prefixCount+childCount {
				return fmt.Sprintf("child-%d", i-prefixCount-1)
			}
			return "footer"
		}
		view := func(c *Context) {
			built := 0
			state.Reveals = state.Reveals[:0]
			if open && progress < 1 {
				state.Reveals = append(state.Reveals, ListReveal{
					First:     prefixCount + 1,
					End:       prefixCount + 1 + childCount,
					Progress:  progress,
					MaxHeight: 400 - overlayH - topInset,
				})
			}
			List(c, &state, totalRows(), func(i int) {
				built++
				if built > maxBuilt {
					maxBuilt = built
				}
				switch {
				case i < prefixCount:
					Text(c, fmt.Sprintf("pre-%d", i)).Height(30)
				case i == prefixCount:
					Text(c, "heading").Height(24)
				case open && i <= prefixCount+childCount:
					Text(c, fmt.Sprintf("child-%d", i-prefixCount-1)).Height(24)
				default:
					Text(c, "footer").Height(24)
				}
			}).Fill()
			state.EndOverlay = Column(c).Absolute().Left(0).Right(0).Bottom(0).Height(overlayH)
		}
		tester := NewTester(view, 320, 400)
		tester.Frame()
		before, _ := tester.Find("heading")
		open = true
		progress = 0
		maxBuilt = 0
		state.KeepRowRevealWithinContent(
			prefixCount, before.Y,
			prefixCount+1, prefixCount+1+childCount,
			topInset, bottomInset,
			Animation{Duration: 160 * time.Millisecond, Ease: Linear},
		)
		tester.Frame()
		if maxBuilt >= 60 {
			t.Fatalf("clamped reveal mounted offscreen rows: maxBuilt=%d", maxBuilt)
		}
		progress = 1
		tester.Advance(200 * time.Millisecond)
		tester.Frame()
		after, ok := tester.Find("heading")
		if !ok || math.Abs(float64(after.Y-topInset)) > 1 {
			t.Fatalf("long reveal did not clamp heading to topInset=%v: after=%+v", topInset, after)
		}

		// User scrolling mid-glide releases the reveal anchor immediately.
		open = false
		state.ScrollToEnd()
		tester.Frame()
		before2, _ := tester.Find("heading")
		open = true
		progress = 0.25
		state.KeepRowRevealWithinContent(
			prefixCount, before2.Y,
			prefixCount+1, prefixCount+1+childCount,
			topInset, bottomInset,
			Animation{Duration: 160 * time.Millisecond, Ease: Linear},
		)
		tester.Frame()
		tester.Advance(40 * time.Millisecond)
		tester.Frame()
		tester.Scroll(160, 200, 0, -30)
		tester.Frame()
		afterScroll, ok := tester.Find("heading")
		if !ok {
			t.Fatal("heading lost after manual scroll")
		}
		progress = 1
		tester.Advance(200 * time.Millisecond)
		tester.Frame()
		settled, ok := tester.Find("heading")
		if !ok || math.Abs(float64(settled.Y-afterScroll.Y)) > 1 {
			t.Fatalf("manual scroll did not cancel reveal glide: afterScroll=%+v settled=%+v", afterScroll, settled)
		}
	})

	t.Run("keeps-stationary-when-range-already-fits", func(t *testing.T) {
		var state ListState
		open := false
		progress := float32(0)
		view := func(c *Context) {
			count := 10
			if open {
				count += 3
			}
			state.Reveals = state.Reveals[:0]
			if open && progress < 1 {
				state.Reveals = append(state.Reveals, ListReveal{First: 4, End: 7, Progress: progress})
			}
			List(c, &state, count, func(i int) {
				switch {
				case i == 3:
					Text(c, "heading").Height(24)
				case open && i >= 4 && i < 7:
					Text(c, fmt.Sprintf("child-%d", i-4)).Height(24)
				default:
					Text(c, fmt.Sprintf("row-%d", i)).Height(30)
				}
			}).Fill()
		}
		tester := NewTester(view, 320, 500)
		tester.Frame()
		before, _ := tester.Find("heading")
		open = true
		progress = 0
		state.KeepRowRevealWithinContent(3, before.Y, 4, 7, 48, 8, Animation{Duration: 160 * time.Millisecond, Ease: Linear})
		for _, p := range []float32{0, 0.5, 1} {
			progress = p
			tester.Advance(80 * time.Millisecond)
			tester.Frame()
			current, ok := tester.Find("heading")
			if !ok || math.Abs(float64(current.Y-before.Y)) > .5 {
				t.Fatalf("fitting range moved heading at p=%v: before=%+v current=%+v", p, before, current)
			}
		}
	})
}

func TestListAtEndWithHiddenTrailingReveal(t *testing.T) {
	state := ListState{
		FollowEnd: true,
		Key:       func(i int) any { return i },
	}
	progress := float32(1)
	const heading = 20
	const total = 26
	view := func(c *Context) {
		if progress < 1 {
			state.Reveals = []ListReveal{{First: heading + 1, End: total, Progress: progress}}
		} else {
			state.Reveals = nil
		}
		List(c, &state, total, func(i int) {
			switch {
			case i == heading:
				Text(c, "heading").Height(24)
			case i > heading:
				Text(c, fmt.Sprintf("child-%d", i)).Height(36)
			default:
				Text(c, fmt.Sprintf("row-%d", i)).Height(40)
			}
		}).Fill()
	}
	tester := NewTester(view, 320, 400)
	tester.Frame()
	if !state.AtEnd() || !state.FollowingEnd() {
		t.Fatalf("list did not start at end: atEnd=%t following=%t", state.AtEnd(), state.FollowingEnd())
	}
	before, ok := tester.Find("heading")
	if !ok {
		t.Fatal("missing heading")
	}
	state.KeepRowWithinContent(heading, before.Y)
	for _, p := range []float32{0.8, 0.5, 0.2, 0.05, 0} {
		progress = p
		tester.Frame()
		if !state.AtEnd() {
			t.Fatalf("list reported AtEnd()=false while anchored at bottom with trailing hidden reveal p=%v", p)
		}
	}
}
