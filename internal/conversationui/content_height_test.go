package conversationui

import (
	"testing"
	"time"

	n "github.com/egoist/mygo/ui"
)

func TestAnimatedContentHeightEmptyContentDoesNotSpinForever(t *testing.T) {
	hasBody := false
	var measuredH float32
	tester := n.NewTester(func(c *n.Context) {
		n.Column(c).Fill().Children(func() {
			frame := n.Column(c.Key("panel")).FillWidth().Shrink(0).Clip()
			AnimatedContentHeight(c, frame, true, false, 180*time.Millisecond, func() float32 {
				if hasBody {
					n.Box(c.Key("body")).FillWidth().Height(60)
				}
				return 0
			})
			frame.DrawOver(func(_ *n.Painter, r n.Rect) { measuredH = r.H })
		})
	}, 320, 200)

	if tester.FramePending() {
		t.Fatal("empty AnimatedContentHeight keeps requesting frames forever")
	}

	// When content later arrives after settling empty, it must still measure and animate open.
	hasBody = true
	tester.Frame()
	tester.Advance(60 * time.Millisecond)
	if measuredH <= 0 || measuredH >= 60 {
		t.Fatalf("late content did not animate smoothly from 0 to 60: mid=%g", measuredH)
	}
	tester.Advance(time.Second)
	if measuredH < 59.5 || measuredH > 60.5 {
		t.Fatalf("late content did not settle at 60: end=%g", measuredH)
	}
	if tester.FramePending() {
		t.Fatal("settled AnimatedContentHeight still has a pending frame")
	}
}

func TestAnimatedContentHeightChildDeltaPreservesParentEasing(t *testing.T) {
	textH := float32(100)
	childH := float32(50)
	var childDelta float32
	var frameH float32

	tester := n.NewTester(func(c *n.Context) {
		n.Column(c).Fill().Children(func() {
			frame := n.Column(c.Key("panel")).FillWidth().Shrink(0).Clip()
			AnimatedContentHeight(c, frame, true, true, 180*time.Millisecond, func() float32 {
				n.Box(c.Key("text")).FillWidth().Height(textH)
				n.Box(c.Key("child")).FillWidth().Height(childH)
				d := childDelta
				childDelta = 0
				return d
			})
			frame.DrawOver(func(_ *n.Painter, r n.Rect) { frameH = r.H })
		})
	}, 320, 400)

	if frameH < 149.5 || frameH > 150.5 {
		t.Fatalf("initial baseline height = %g, want 150", frameH)
	}

	// Start a 180ms parent ease by growing text from 100 -> 200.
	textH = 200
	tester.Frame()
	tester.Advance(60 * time.Millisecond)
	if frameH <= 150 || frameH >= 250 {
		t.Fatalf("parent should be mid-ease at 60ms, got %g", frameH)
	}

	// While the parent is easing, a child animates its own height (+10 per step for 3 steps = +30).
	for i := 0; i < 3; i++ {
		childH += 10
		childDelta = 10
		tester.Frame()
		tester.Advance(16 * time.Millisecond)
	}

	// Total elapsed since text grew: 60ms + 3*16ms + 90ms = 198ms (> 180ms parent duration).
	// If child deltas did not interrupt/restart the parent's 180ms ease, frameH must have reached 280.
	tester.Advance(90 * time.Millisecond)
	if frameH < 279 {
		t.Fatalf("child delta interrupted and delayed parent easing: got height %g at 198ms, want ~280", frameH)
	}
}

func TestAnimatedContentHeightSettledReflowsSynchronouslyAndCollapsesFromLiveHeight(t *testing.T) {
	colWidth := float32(420)
	visible := true
	duration := time.Duration(0)
	text := "This settled reply wraps across multiple lines as the conversation column narrows and widens during sidebar transitions without clipping or leaving blank gaps."
	var frameH, textH float32

	tester := n.NewTester(func(c *n.Context) {
		n.Column(c).Fill().Children(func() {
			wrap := n.Column(c.Key("wrap")).Width(colWidth)
			wrap.Children(func() {
				frame := n.Column(c.Key("panel")).FillWidth().Shrink(0).Clip()
				AnimatedContentHeight(c, frame, visible, true, duration, func() float32 {
					txt := n.Text(c.Key("body"), text).FillWidth().FontSize(14).FixedLineHeight(24)
					txt.DrawOver(func(_ *n.Painter, r n.Rect) { textH = r.H })
					return 0
				})
				frame.DrawOver(func(_ *n.Painter, r n.Rect) { frameH = r.H })
			})
		})
	}, 500, 400)

	if frameH <= 0 || frameH != textH {
		t.Fatalf("initial settled height mismatch: frame=%g text=%g", frameH, textH)
	}
	wideH := frameH

	// Narrow step by step (simulating sidebar open): frame must match wrapped text on the exact same frame.
	for _, w := range []float32{360, 300, 240, 180} {
		colWidth = w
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
		colWidth = w
		tester.Frame()
		if frameH != textH {
			t.Fatalf("width=%g lagged on widening: frame=%g text=%g", w, frameH, textH)
		}
	}
	if frameH != wideH {
		t.Fatalf("widened height did not restore baseline: got=%g want=%g", frameH, wideH)
	}

	// Transitioning out of natural flow to collapse must animate smoothly from the live height.
	visible = false
	duration = 180 * time.Millisecond
	tester.Frame()
	tester.Advance(60 * time.Millisecond)
	if frameH <= 0 || frameH >= wideH {
		t.Fatalf("collapse after natural flow did not animate from live height: mid=%g wide=%g", frameH, wideH)
	}
	tester.Advance(300 * time.Millisecond)
	if frameH > 0.5 {
		t.Fatalf("collapse did not settle to zero: end=%g", frameH)
	}
}

func TestAnimatedContentHeightAnimatedWidthReflowJumpsAndRecoversWhenCulled(t *testing.T) {
	colWidth := float32(360)
	offsetY := float32(0)
	text := "Streaming or disclosed content must jump to its reflowed height on width changes instead of easing, and recover even when culled above the viewport."
	var frameLB, contentLB n.Rect

	tester := n.NewTester(func(c *n.Context) {
		n.Column(c).Fill().Clip().Children(func() {
			wrap := n.Column(c.Key("wrap")).Absolute().Left(0).Top(offsetY).Width(colWidth)
			wrap.Children(func() {
				frame := n.Column(c.Key("panel")).FillWidth().Shrink(0).Clip()
				AnimatedContentHeight(c, frame, true, true, 180*time.Millisecond, func() float32 {
					txt := n.Text(c.Key("body"), text).FillWidth().FontSize(14).FixedLineHeight(24)
					contentLB = txt.LayoutBounds()
					return 0
				})
				frameLB = frame.LayoutBounds()
			})
		})
	}, 500, 200)
	tester.Advance(200 * time.Millisecond)
	wideH := frameLB.H
	if wideH <= 0 {
		t.Fatalf("expected positive wide height, got %g", wideH)
	}

	// Narrow width: height must converge immediately rather than taking 180ms to ease.
	colWidth = 180
	tester.Frame()
	tester.Frame()
	narrowH := contentLB.H
	if narrowH <= wideH {
		t.Fatalf("expected narrow content taller than wide: wide=%g narrow=%g", wideH, narrowH)
	}
	if frameLB.H < narrowH-0.5 || frameLB.H > narrowH+0.5 {
		t.Fatalf("width reflow started slow ease instead of jumping: frame=%g content=%g", frameLB.H, narrowH)
	}

	// Push content completely above the viewport so DrawOver is culled, then widen back.
	offsetY = -narrowH - 200
	tester.Frame()
	colWidth = 360
	tester.Frame()
	tester.Frame()
	tester.Frame()
	if frameLB.H < wideH-0.5 || frameLB.H > wideH+0.5 {
		t.Fatalf("culled width reflow left stale height: frame=%g want=%g (content=%g)", frameLB.H, wideH, contentLB.H)
	}
}

func TestAnimatedContentHeightWithSpringPreservesContinuityAndHandsOffToNaturalFlow(t *testing.T) {
	bodyH := float32(48)
	scrollable := false
	var frameH float32
	var lastDelta float32

	tester := n.NewTester(func(c *n.Context) {
		n.Column(c).Fill().Children(func() {
			frame := n.Column(c.Key("panel")).FillWidth().Shrink(0).Clip()
			var anim *n.Animation
			if !scrollable {
				anim = &TranscriptFollowAnimation
			}
			lastDelta = AnimatedContentHeightWith(c, frame, true, true, anim, func() float32 {
				n.Box(c.Key("body")).FillWidth().Height(bodyH)
				return 0
			})
			frame.DrawOver(func(_ *n.Painter, r n.Rect) { frameH = r.H })
		})
	}, 320, 600)

	if frameH < 47.5 || frameH > 48.5 {
		t.Fatalf("initial baseline height = %g, want 48", frameH)
	}

	// Stream consecutive line-wrap increments while pre-overflow: height must
	// advance monotonically with bounded per-frame steps rather than jumping.
	prevH := frameH
	maxStep := float32(0)
	for chunk := 0; chunk < 4; chunk++ {
		bodyH += 24
		tester.Frame()
		for f := 0; f < 10; f++ {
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

	// Once the list becomes scrollable, passing nil animation switches immediately
	// to natural flow on the same layout pass and returns zero parent delta.
	scrollable = true
	bodyH += 48
	tester.Frame()
	if frameH < bodyH-0.5 || frameH > bodyH+0.5 {
		t.Fatalf("natural flow did not match full height synchronously: got=%g want=%g", frameH, bodyH)
	}
	if lastDelta != 0 {
		t.Fatalf("natural flow without child embeds reported non-zero delta %g", lastDelta)
	}
}

func TestTranscriptScrollableDetectsOverflow(t *testing.T) {
	if TranscriptScrollable(nil) {
		t.Fatal("nil list should not be scrollable")
	}

	count := 2
	list := n.ListState{FollowEnd: true}
	tester := n.NewTester(func(c *n.Context) {
		n.List(c, &list, count, func(i int) {
			n.Box(c.Key(i)).FillWidth().Height(60)
		}).Fill()
	}, 320, 300)
	tester.Frame()

	if TranscriptScrollable(&list) {
		t.Fatal("short list fitting inside viewport reported scrollable")
	}

	count = 12
	tester.Frame()
	if !TranscriptScrollable(&list) {
		t.Fatal("overflowing list at end did not report scrollable")
	}

	list.ScrollTo(0, n.Start)
	tester.Frame()
	if !TranscriptScrollable(&list) {
		t.Fatal("overflowing list scrolled to top did not report scrollable")
	}
}

func TestSyncAnimatedContentHeightResetsAllTrackedFields(t *testing.T) {
	syncNow := false
	var observed contentHeightState
	tester := n.NewTester(func(c *n.Context) {
		n.Column(c).Fill().Children(func() {
			frame := n.Column(c.Key("synced")).FillWidth().Shrink(0).Clip()
			if syncNow {
				s := contentHeightLocal(frame)
				s.childOffset = 18
				s.phase = contentHeightProbing
				s.lastWidth = 320
				SyncAnimatedContentHeight(frame, 80, 100)
				observed = *s
				return
			}
			AnimatedContentHeight(c, frame, true, false, 200*time.Millisecond, func() float32 {
				n.Box(c).FillWidth().Height(40)
				return 12
			})
		})
	}, 320, 200)
	tester.Frame()
	syncNow = true
	tester.Frame()
	if observed.phase != contentHeightAnimated || observed.natural != 100 || observed.reported != 80 || observed.childOffset != 0 || observed.lastWidth != -1 {
		t.Fatalf("SyncAnimatedContentHeight left stale state: %+v", observed)
	}
}

func TestContentHeightPendingBeforeMountDoesNotClobberInitiallyVisible(t *testing.T) {
	var observed contentHeightState
	tester := n.NewTester(func(c *n.Context) {
		n.Column(c).Fill().Children(func() {
			frame := n.Column(c.Key("prechecked")).FillWidth().Shrink(0).Clip()
			// Mirror streaming.go / reply_stream_ios.go calling ContentHeightPending
			// before AnimatedContentHeightWith on the element's very first frame.
			_ = ContentHeightPending(frame)
			AnimatedContentHeight(c, frame, true, true, 200*time.Millisecond, func() float32 {
				n.Box(c).FillWidth().Height(64)
				return 0
			})
			observed = *contentHeightLocal(frame)
		})
	}, 320, 200)
	tester.Frame()
	if observed.baseline != baselineFromNatural {
		t.Fatalf("ContentHeightPending clobbered initiallyVisible baseline: %+v", observed)
	}
}
