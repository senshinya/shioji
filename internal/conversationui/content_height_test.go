package conversationui

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
)

func TestAnimatedContentHeightEmptyContentDoesNotSpinForever(t *testing.T) {
	hasBody := n.NewSignal(false)
	var measuredH float32
	tester := n.NewTester(func() {
		n.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			frame := n.Column().Key("panel").Style(s.Width(s.Fill), s.NoShrink(true), s.Overflow(s.Clip))
			AnimatedContentHeight(frame, func() bool { return true }, false, 180*time.Millisecond, func() {
				n.Show(hasBody.Get, func() {
					n.Box().Key("body").Style(s.Width(s.Fill), s.Height(60))
				})
			})
			frame.DrawOver(func(_ *n.Painter, r n.Rect) { measuredH = r.H })
		})
	}, 320, 200)
	defer tester.Close()

	if tester.FrameRequested() {
		t.Fatal("empty AnimatedContentHeight keeps requesting frames forever")
	}

	// When content later arrives after settling empty, it must still measure and animate open.
	hasBody.Set(true)
	tester.Frame()
	tester.Advance(60 * time.Millisecond)
	if measuredH <= 0 || measuredH >= 60 {
		t.Fatalf("late content did not animate smoothly from 0 to 60: mid=%g", measuredH)
	}
	tester.Advance(time.Second)
	if measuredH < 59.5 || measuredH > 60.5 {
		t.Fatalf("late content did not settle at 60: end=%g", measuredH)
	}
	if tester.FrameRequested() {
		t.Fatal("settled AnimatedContentHeight still has a pending frame")
	}
	assertTesterClean(t, tester)
}

func TestAnimatedContentHeightChildDeltaPreservesParentEasing(t *testing.T) {
	textH := n.NewSignal(float32(100))
	childH := n.NewSignal(float32(50))
	var parent *ContentHeight
	var frameH float32

	tester := n.NewTester(func() {
		n.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			frame := n.Column().Key("panel").Style(s.Width(s.Fill), s.NoShrink(true), s.Overflow(s.Clip))
			parent = AnimatedContentHeight(frame, func() bool { return true }, true, 180*time.Millisecond, func() {
				n.Box().Key("text").Style(s.Width(s.Fill), s.Height(textH))
				n.Box().Key("child").Style(s.Width(s.Fill), s.Height(childH))
			})
			frame.DrawOver(func(_ *n.Painter, r n.Rect) { frameH = r.H })
		})
	}, 320, 400)
	defer tester.Close()

	if frameH < 149.5 || frameH > 150.5 {
		t.Fatalf("initial baseline height = %g, want 150", frameH)
	}

	// Start a 180ms parent ease by growing text from 100 -> 200.
	textH.Set(200)
	tester.Frame()
	tester.Advance(60 * time.Millisecond)
	if frameH <= 150 || frameH >= 250 {
		t.Fatalf("parent should be mid-ease at 60ms, got %g", frameH)
	}

	// While the parent is easing, a child animates its own height (+10 per step for 3 steps = +30).
	for range 3 {
		childH.Update(func(v float32) float32 { return v + 10 })
		parent.AddChildDelta(10)
		tester.Frame()
		tester.Advance(16 * time.Millisecond)
	}

	// Total elapsed since text grew: 60ms + 3*16ms + 90ms = 198ms (> 180ms parent duration).
	// If child deltas did not interrupt/restart the parent's 180ms ease, frameH must have reached 280.
	tester.Advance(90 * time.Millisecond)
	if frameH < 279 {
		t.Fatalf("child delta interrupted and delayed parent easing: got height %g at 198ms, want ~280", frameH)
	}
	assertTesterClean(t, tester)
}

func TestAnimatedContentHeightSettledReflowsSynchronouslyAndCollapsesFromLiveHeight(t *testing.T) {
	colWidth := n.NewSignal(float32(420))
	visible := n.NewSignal(true)
	duration := n.NewSignal(time.Duration(0))
	text := "This settled reply wraps across multiple lines as the conversation column narrows and widens during sidebar transitions without clipping or leaving blank gaps."
	var frameH, textH float32

	tester := n.NewTester(func() {
		n.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			n.Column().Key("wrap").Style(s.Width(colWidth)).Children(func() {
				frame := n.Column().Key("panel").Style(s.Width(s.Fill), s.NoShrink(true), s.Overflow(s.Clip))
				AnimatedContentHeightWith(frame, visible.Get, true, func() *n.Animation {
					d := duration.Get()
					if d <= 0 {
						return nil
					}
					a := n.Animation{Duration: d, Ease: n.EaseOut}
					return &a
				}, func() {
					n.Text(text).Key("body").Style(s.Width(s.Fill), s.FontSize(14), s.FixedLineHeight(24)).
						DrawOver(func(_ *n.Painter, r n.Rect) { textH = r.H })
				})
				frame.DrawOver(func(_ *n.Painter, r n.Rect) { frameH = r.H })
			})
		})
	}, 500, 400)
	defer tester.Close()

	if frameH <= 0 || frameH != textH {
		t.Fatalf("initial settled height mismatch: frame=%g text=%g", frameH, textH)
	}
	wideH := frameH

	// Narrow step by step (simulating sidebar open): frame must match wrapped text on the exact same frame.
	for _, w := range []float32{360, 300, 240, 180} {
		colWidth.Set(w)
		tester.Frame()
		if frameH != textH {
			t.Fatalf("width=%g clipped or lagged on narrowing: frame=%g text=%g", w, frameH, textH)
		}
	}
	if frameH <= wideH {
		t.Fatalf("narrowed text did not wrap taller: wide=%g narrow=%g", wideH, frameH)
	}

	// Widen back (simulating sidebar close): frame must shrink on the exact same frame with zero blank tail.
	for _, w := range []float32{240, 300, 360, 420} {
		colWidth.Set(w)
		tester.Frame()
		if frameH != textH {
			t.Fatalf("width=%g lagged on widening: frame=%g text=%g", w, frameH, textH)
		}
	}
	if frameH != wideH {
		t.Fatalf("widened height did not restore baseline: got=%g want=%g", frameH, wideH)
	}

	// Transitioning out of natural flow to collapse must animate smoothly from the live height.
	duration.Set(180 * time.Millisecond)
	visible.Set(false)
	tester.Frame()
	tester.Advance(60 * time.Millisecond)
	if frameH <= 0 || frameH >= wideH {
		t.Fatalf("collapse after natural flow did not animate from live height: mid=%g wide=%g", frameH, wideH)
	}
	tester.Advance(300 * time.Millisecond)
	if frameH > 0.5 {
		t.Fatalf("collapse did not settle to zero: end=%g", frameH)
	}
	assertTesterClean(t, tester)
}

func TestAnimatedContentHeightAnimatedWidthReflowJumpsAndRecoversWhenCulled(t *testing.T) {
	colWidth := n.NewSignal(float32(360))
	offsetY := n.NewSignal(float32(0))
	text := "Streaming or disclosed content must jump to its reflowed height on width changes instead of easing, and recover even when culled above the viewport."
	var frameEl, textEl n.Element

	tester := n.NewTester(func() {
		n.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Overflow(s.Clip)).Children(func() {
			n.Column().Key("wrap").Style(
				s.Position(s.Absolute),
				s.Left(0),
				s.Top(func() s.Length { return s.Offset(offsetY.Get()) }),
				s.Width(colWidth),
			).Children(func() {
				frame := n.Column().Key("panel").Ref(&frameEl).Style(s.Width(s.Fill), s.NoShrink(true), s.Overflow(s.Clip))
				AnimatedContentHeight(frame, func() bool { return true }, true, 180*time.Millisecond, func() {
					n.Text(text).Key("body").Ref(&textEl).Style(s.Width(s.Fill), s.FontSize(14), s.FixedLineHeight(24))
				})
			})
		})
	}, 500, 200)
	defer tester.Close()

	tester.Advance(200 * time.Millisecond)
	wideH := frameEl.LayoutBounds().H
	if wideH <= 0 {
		t.Fatalf("expected positive wide height, got %g", wideH)
	}

	// Narrow width: height must converge immediately rather than taking 180ms to ease.
	colWidth.Set(180)
	tester.Frame()
	tester.Frame()
	narrowH := textEl.LayoutBounds().H
	if narrowH <= wideH {
		t.Fatalf("expected narrow content taller than wide: wide=%g narrow=%g", wideH, narrowH)
	}
	if fh := frameEl.LayoutBounds().H; fh < narrowH-0.5 || fh > narrowH+0.5 {
		t.Fatalf("width reflow started slow ease instead of jumping: frame=%g content=%g", fh, narrowH)
	}

	// Push content completely above the viewport so DrawOver is culled, then widen back.
	offsetY.Set(-narrowH - 200)
	tester.Frame()
	colWidth.Set(360)
	tester.Frame()
	tester.Frame()
	if fh := frameEl.LayoutBounds().H; fh < wideH-0.5 || fh > wideH+0.5 {
		t.Fatalf("culled width reflow left stale height: frame=%g want=%g (content=%g)", fh, wideH, textEl.LayoutBounds().H)
	}
	assertTesterClean(t, tester)
}

func TestAnimatedContentHeightWithSpringPreservesContinuityAndHandsOffToNaturalFlow(t *testing.T) {
	bodyH := n.NewSignal(float32(48))
	scrollable := n.NewSignal(false)
	var frameH float32
	var lastDelta float32

	tester := n.NewTester(func() {
		n.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			frame := n.Column().Key("panel").Style(s.Width(s.Fill), s.NoShrink(true), s.Overflow(s.Clip))
			AnimatedContentHeightWith(frame, func() bool { return true }, true, func() *n.Animation {
				if scrollable.Get() {
					return nil
				}
				return &TranscriptFollowAnimation
			}, func() {
				n.Box().Key("body").Style(s.Width(s.Fill), s.Height(bodyH))
			}).OnDelta(func(d float32) { lastDelta = d })
			frame.DrawOver(func(_ *n.Painter, r n.Rect) { frameH = r.H })
		})
	}, 320, 600)
	defer tester.Close()

	if frameH < 47.5 || frameH > 48.5 {
		t.Fatalf("initial baseline height = %g, want 48", frameH)
	}

	// Stream consecutive line-wrap increments while pre-overflow: height must
	// advance monotonically with bounded per-frame steps rather than jumping.
	prevH := frameH
	maxStep := float32(0)
	for chunk := range 4 {
		bodyH.Update(func(v float32) float32 { return v + 24 })
		tester.Frame()
		for f := range 10 {
			tester.Advance(time.Second / 60)
			step := frameH - prevH
			if step < -0.5 {
				t.Fatalf("spring height regressed on chunk %d frame %d: %g -> %g", chunk, f, prevH, frameH)
			}
			if step > maxStep {
				maxStep = step
			}
			prevH = frameH
		}
	}
	if maxStep <= 0 || maxStep > 10 {
		t.Fatalf("unexpected pre-overflow spring step: maxStep=%g finalH=%g", maxStep, frameH)
	}

	// Once the list becomes scrollable, returning nil animation switches immediately
	// to natural flow on the same layout pass and emits zero parent delta.
	lastDelta = 0
	scrollable.Set(true)
	bodyH.Update(func(v float32) float32 { return v + 48 })
	tester.Frame()
	wantH := bodyH.Peek()
	if frameH < wantH-0.5 || frameH > wantH+0.5 {
		t.Fatalf("natural flow did not match full height synchronously: got=%g want=%g", frameH, wantH)
	}
	if lastDelta != 0 {
		t.Fatalf("natural flow without child embeds reported non-zero delta %g", lastDelta)
	}
	assertTesterClean(t, tester)
}

func TestTranscriptScrollableDetectsOverflow(t *testing.T) {
	if TranscriptScrollable(nil) {
		t.Fatal("nil scroll state should not be scrollable")
	}

	items := n.NewSignalFunc([]int{0, 1}, nil)
	scroll := n.NewScrollState()
	var listEl *n.ListElement[int, int]

	tester := n.NewTester(func() {
		listEl = n.List(items, func(i int) int { return i }, func(i int, _ n.ListRow) {
			n.Box().Style(s.Width(s.Fill), s.Height(60))
		}).FollowEnd().Style(s.Width(s.Fill), s.Height(s.Fill))
		listEl.TrackScroll(scroll)
	}, 320, 300)
	defer tester.Close()
	tester.Frame()

	if TranscriptScrollable(scroll) {
		t.Fatal("short list fitting inside viewport reported scrollable")
	}

	many := make([]int, 12)
	for i := range many {
		many[i] = i
	}
	items.Set(many)
	tester.Frame()
	if !TranscriptScrollable(scroll) {
		t.Fatal("overflowing list at end did not report scrollable")
	}

	listEl.ScrollTo(0, s.Start)
	tester.Frame()
	if !TranscriptScrollable(scroll) {
		t.Fatal("overflowing list scrolled to top did not report scrollable")
	}
	assertTesterClean(t, tester)
}

func TestSyncAnimatedContentHeightResetsAllTrackedFields(t *testing.T) {
	var h *ContentHeight
	tester := n.NewTester(func() {
		n.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			frame := n.Column().Key("synced").Style(s.Width(s.Fill), s.NoShrink(true), s.Overflow(s.Clip))
			h = AnimatedContentHeight(frame, func() bool { return true }, false, 200*time.Millisecond, func() {
				n.Box().Style(s.Width(s.Fill), s.Height(40))
			})
		})
	}, 320, 200)
	defer tester.Close()

	tester.Frame()
	h.AddChildDelta(18)
	h.Sync(80, 100)
	reported, nat, _, _ := h.CollapseState()
	if nat != 100 || reported != 80 || h.childOffset.Peek() != 0 || h.lastWidth != -1 {
		t.Fatalf("Sync left stale state: nat=%g reported=%g childOffset=%g lastWidth=%g", nat, reported, h.childOffset.Peek(), h.lastWidth)
	}
	assertTesterClean(t, tester)
}

func TestContentHeightPendingNilSafeAndPreservesInitiallyVisible(t *testing.T) {
	var nilH *ContentHeight
	if nilH.Pending() {
		t.Fatal("nil ContentHeight must not report pending")
	}

	var h *ContentHeight
	var frameH float32
	tester := n.NewTester(func() {
		n.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			frame := n.Column().Key("prechecked").Style(s.Width(s.Fill), s.NoShrink(true), s.Overflow(s.Clip))
			h = AnimatedContentHeight(frame, func() bool { return true }, true, 200*time.Millisecond, func() {
				n.Box().Style(s.Width(s.Fill), s.Height(64))
			})
			frame.DrawOver(func(_ *n.Painter, r n.Rect) { frameH = r.H })
		})
	}, 320, 200)
	defer tester.Close()

	if !h.fromNatural || frameH < 63.5 || frameH > 64.5 {
		t.Fatalf("initiallyVisible baseline broken: fromNatural=%v frameH=%g", h.fromNatural, frameH)
	}
	if h.Pending() {
		t.Fatal("settled initiallyVisible frame reported pending")
	}
	assertTesterClean(t, tester)
}

func TestAnimatedContentHeightNestedChildAutomaticallyForwardsDelta(t *testing.T) {
	textH := n.NewSignal(float32(100))
	childOpen := n.NewSignal(false)
	var parentH float32

	tester := n.NewTester(func() {
		n.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			parentFrame := n.Column().Key("parent").Style(s.Width(s.Fill), s.NoShrink(true), s.Overflow(s.Clip))
			AnimatedContentHeight(parentFrame, func() bool { return true }, true, 180*time.Millisecond, func() {
				n.Box().Key("text").Style(s.Width(s.Fill), s.Height(textH))
				childFrame := n.Column().Key("child").Style(s.Width(s.Fill), s.NoShrink(true), s.Overflow(s.Clip))
				AnimatedContentHeight(childFrame, childOpen.Get, false, 120*time.Millisecond, func() {
					n.Box().Key("child-body").Style(s.Width(s.Fill), s.Height(60))
				})
			})
			parentFrame.DrawOver(func(_ *n.Painter, r n.Rect) { parentH = r.H })
		})
	}, 320, 400)
	defer tester.Close()

	if parentH < 99.5 || parentH > 100.5 {
		t.Fatalf("initial parent height = %g, want 100", parentH)
	}

	// Grow parent (100 -> 200) and open nested child (+60) concurrently.
	textH.Set(200)
	tester.Frame()
	tester.Advance(50 * time.Millisecond)
	childOpen.Set(true)
	tester.Frame()
	tester.Advance(150 * time.Millisecond)
	// Parent started at t=0 (180ms), child opened at t=50ms (120ms, finishes at t=170ms).
	// At t=200ms both must be settled at 260 without child deltas restarting parent's ease.
	if parentH < 258 || parentH > 261 {
		t.Fatalf("nested child height did not settle cleanly with parent: got %g, want 260", parentH)
	}
	assertTesterClean(t, tester)
}

func TestInlineQuestionOpensOnceAtMeasuredHeight(t *testing.T) {
	var q InlineQuestions
	q.Observe(true, false)
	q.Observe(true, true)
	if q.TakeEntrance() {
		t.Fatal("replayed a previously loaded question")
	}
	q.Observe(false, true)
	q.Observe(true, true)
	q.Observe(true, true)
	enter := q.TakeEntrance()
	if !enter || q.TakeEntrance() {
		t.Fatal("expected a single entrance for the newly appended form")
	}
	var card *ContentHeight
	tt := n.NewTester(func() {
		n.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			card = AnimatedContentHeight(n.Column().Style(s.Width(s.Fill), s.Overflow(s.Clip)), nil, !enter, AsyncQuestionCollapse, func() {
				InlineQuestionBody(enter).Style(s.Width(s.Fill), s.Height(140))
			})
		})
	}, 360, 600)
	defer tt.Close()
	tt.Frame()
	start, _, _, _ := card.CollapseState()
	for range 4 {
		tt.Frame()
	}
	middle, _, _, _ := card.CollapseState()
	tt.Advance(300 * time.Millisecond)
	end, _, _, _ := card.CollapseState()
	if start >= middle || middle >= end || end != 140 {
		t.Fatalf("form height: %v -> %v -> %v", start, middle, end)
	}
}

// A child can grow while its surroundings reflow by just a few pixels.
// Accounting for the child's height must not launch the parent's spring.
func TestChildGrowthDoesNotLaunchParentSpring(t *testing.T) {
	padding := n.NewSignal(float32(58))
	child := n.NewSignal(float32(0))
	var parent *ContentHeight
	var shown float32
	tt := n.NewTester(func() {
		n.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			frame := n.Column().Style(s.Width(s.Fill), s.NoShrink(true), s.Overflow(s.Clip))
			parent = AnimatedContentHeightWith(frame, nil, true, func() *n.Animation { return &TranscriptFollowAnimation }, func() {
				n.Box().Style(s.Width(s.Fill), s.Height(padding))
				n.Box().Style(s.Width(s.Fill), s.Height(child))
			})
			frame.DrawOver(func(_ *n.Painter, r n.Rect) { shown = r.H })
		})
	}, 320, 500)
	defer tt.Close()
	tt.Frame()
	padding.Set(56)
	var previous float32
	for _, height := range []float32{37, 68, 93, 112, 127, 138, 145, 149, 151, 151, 151, 151, 151, 151, 151, 151} {
		parent.AddChildDelta(height - previous)
		child.Set(height)
		tt.Frame()
		if shown > 58+height+.5 || shown < 56+height-.5 {
			t.Fatalf("parent height %v outside [%.1f, %.1f] after child grew to %v", shown, 56+height, 58+height, height)
		}
		previous = height
	}
	assertTesterClean(t, tt)
}
