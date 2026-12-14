package conversationui

import (
	"math"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
)

func TestIndicatorCrossfadeCurvesNeverClipVisibleText(t *testing.T) {
	// Shrink case (e.g. "正在压缩上下文" -> "进行中"): width must remain >= outW
	// for every u while outAlpha > 0, and >= inW for every u while inAlpha > 0.
	outW, inW := float32(84), float32(36)
	for step := 0; step <= 100; step++ {
		u := float32(step) / 100
		w, outA, inA := IndicatorCrossfadeCurves(outW, inW, u)
		if outA > 0 && w < outW-0.01 {
			t.Fatalf("shrink u=%.2f: outgoing text clipped (w=%.2f < outW=%.2f, outA=%.3f)", u, w, outW, outA)
		}
		if inA > 0 && w < inW-0.01 {
			t.Fatalf("shrink u=%.2f: incoming text clipped (w=%.2f < inW=%.2f, inA=%.3f)", u, w, inW, inA)
		}
	}
	// Growth case (e.g. "进行中" -> "正在压缩上下文"): width grows immediately,
	// and by the time inA is visibly solid (u >= 0.55) width is already full inW.
	outW, inW = 36, 84
	wStart, _, inStart := IndicatorCrossfadeCurves(outW, inW, 0.20)
	if wStart <= outW+5 {
		t.Fatalf("growth u=0.20: expected immediate clock push-out, got w=%.2f", wStart)
	}
	if inStart != 0 {
		t.Fatalf("growth u=0.20: expected incoming text still hidden before slot widens, got inA=%.3f", inStart)
	}
	wMid, outMid, _ := IndicatorCrossfadeCurves(outW, inW, 0.55)
	if outMid != 0 {
		t.Fatalf("growth u=0.55: expected outgoing text already faded, got outA=%.3f", outMid)
	}
	if math.Abs(float64(wMid-inW)) > 0.01 {
		t.Fatalf("growth u=0.55: expected full target width %.2f, got %.2f", inW, wMid)
	}
}

func TestIndicatorShimmerGateRampsSmoothlyFromZeroAfterSuspend(t *testing.T) {
	t0 := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	var gate IndicatorShimmerGate
	if gain, anim := gate.Sample(t0, false, false); gain != 1 || anim {
		t.Fatalf("settled initial sample: got gain=%.2f anim=%v, want 1 false", gain, anim)
	}
	if gain, anim := gate.Sample(t0.Add(16*time.Millisecond), true, false); gain != 0 || anim {
		t.Fatalf("suspended sample: got gain=%.2f anim=%v, want 0 false", gain, anim)
	}
	// First frame after resume MUST start at 0 (no single-frame brightness flash).
	resumeAt := t0.Add(100 * time.Millisecond)
	if gain, anim := gate.Sample(resumeAt, false, false); gain != 0 || !anim {
		t.Fatalf("resume Frame 0: got gain=%.2f anim=%v, want 0 true", gain, anim)
	}
	midGain, midAnim := gate.Sample(resumeAt.Add(70*time.Millisecond), false, false)
	if midGain <= 0.1 || midGain >= 0.99 || !midAnim {
		t.Fatalf("resume midpoint: got gain=%.2f anim=%v", midGain, midAnim)
	}
	if gain, anim := gate.Sample(resumeAt.Add(IndicatorShimmerResume), false, false); gain != 1 || anim {
		t.Fatalf("resume end: got gain=%.2f anim=%v, want 1 false", gain, anim)
	}
	if gain, anim := gate.Sample(resumeAt.Add(200*time.Millisecond), false, true); gain != 0 || anim {
		t.Fatalf("reduceMotion: got gain=%.2f anim=%v, want 0 false", gain, anim)
	}
}

func TestIndicatorHandoffClearLabelPreservesActiveGlide(t *testing.T) {
	t0 := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	h := &IndicatorHandoff{
		Label: &IndicatorLabelCrossfade{FromLabel: "正在思考", Started: t0, Duration: IndicatorHandoffDuration},
		Glide: &IndicatorGlide{FromKind: IndicatorOwnerCompaction, OriginY: 120, Started: t0, Duration: IndicatorGlideDuration},
	}
	h.ClearLabel()
	if h.Label != nil {
		t.Fatalf("expected Label cleared")
	}
	if h.Glide == nil || !h.Active(t0.Add(50*time.Millisecond), false) {
		t.Fatalf("clearing same-label crossfade must not cancel active spatial glide")
	}
}

func TestIndicatorGlideOffsetCompensatesScrollAndGuardsOffscreen(t *testing.T) {
	// Origin painted at Y=100 when scrollY=200; now scrollY=240 so origin is at
	// viewport Y=60. Target laid out at Y=260 -> exact deltaY=200 (no 160px clamp!).
	dx, dy, ok := IndicatorGlideOffset(100, 200, 240, 80, 260, 0, 700, 0)
	if !ok {
		t.Fatalf("expected valid glide offset")
	}
	if math.Abs(float64(dx-80)) > 0.01 || math.Abs(float64(dy-(-200))) > 0.01 {
		t.Fatalf("Frame 0 offset: got (%.2f, %.2f), want (80, -200)", dx, dy)
	}
	// Off-screen origin far above viewport must degrade cleanly instead of flying in.
	_, _, ok = IndicatorGlideOffset(100, 200, 600, 0, 260, 0, 700, 0)
	if ok {
		t.Fatalf("expected off-screen origin to degrade cleanly")
	}
}

func TestIndicatorTurnStatePreservesPhaseWithinSameTurn(t *testing.T) {
	t0 := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	start := t0.Add(-2 * time.Second)
	var state IndicatorTurnState
	state.SyncTurn("s1", "e1", "t1", &start, t0)
	if !state.VisualPhase.Equal(start) {
		t.Fatalf("expected authoritative start phase %v, got %v", start, state.VisualPhase)
	}
	// Later sync within same turn (even with nil start during compaction) preserves VisualPhase.
	state.SyncTurn("s1", "e1", "t1", nil, t0.Add(5*time.Second))
	if !state.VisualPhase.Equal(start) {
		t.Fatalf("same-turn sync mutated VisualPhase: got %v, want %v", state.VisualPhase, start)
	}
	// New turn resets VisualPhase.
	state.SyncTurn("s1", "e1", "t2", nil, t0.Add(6*time.Second))
	if !state.VisualPhase.Equal(t0.Add(6 * time.Second)) {
		t.Fatalf("new turn did not reset VisualPhase: got %v", state.VisualPhase)
	}
}

func TestShortPhaseLabel(t *testing.T) {
	if got := ShortPhaseLabel("正在压缩上下文"); got != "压缩中" {
		t.Fatalf("got %q, want 压缩中", got)
	}
	if got := ShortPhaseLabel("正在执行命令"); got != "执行中" {
		t.Fatalf("got %q, want 执行中", got)
	}
	if got := ShortPhaseLabel("进行中"); got != "进行中" {
		t.Fatalf("got %q, want 进行中", got)
	}
}

func TestIndicatorPrefixRevealCurvesNeverOpensEmptyGapBeforeText(t *testing.T) {
	const targetW, gap = float32(66), float32(6)
	for step := 1; step <= 100; step++ {
		u := float32(step) / 100
		slotW, leadGap, offsetX, alpha := IndicatorPrefixRevealCurves(targetW, gap, u)
		if slotW > 1.0 && alpha <= 0 {
			t.Fatalf("u=%.2f: opened %.1fpx blank gap while prefix alpha=0", u, slotW)
		}
		if math.Abs(float64((offsetX+targetW)-slotW)) > 0.01 {
			t.Fatalf("u=%.2f: prefix right edge detached from slot right edge (offsetX+targetW=%.2f != slotW=%.2f)", u, offsetX+targetW, slotW)
		}
		if leadGap < 0 || leadGap > gap+0.01 {
			t.Fatalf("u=%.2f: leadGap out of range: %.2f", u, leadGap)
		}
	}
}

func TestIndicatorAnimatedLabelSlotSkipsInitialMountEnterAndCrossfadesChanges(t *testing.T) {
	label := n.NewSignal("1 次工具调用")
	width := n.NewSignal(float32(64))
	var seenInitial bool
	var seenEnter bool
	tester := n.NewTester(func() {
		n.Row().Style(s.Width(300), s.Height(40)).Children(func() {
			slot, _ := IndicatorAnimatedLabelSlot(20, func() (string, float32) {
				return label.Get(), width.Get()
			}, 180*time.Millisecond, false, func(r IndicatorLabelSlotRender) {
				seenInitial = r.InitialMount
				seenEnter = r.HasEnter
				n.Text(r.Label).Style(s.FontSize(11), s.FixedLineHeight(20), r.Transition)
			})
			slot.Key("slot")
		})
	}, 300, 40)
	defer tester.Close()

	tester.Frame()
	if !seenInitial || seenEnter {
		t.Fatalf("initial mount must skip Enter transition to prevent post-handoff flash: initial=%v hasEnter=%v", seenInitial, seenEnter)
	}
	// Real text change must re-enable Enter crossfade.
	label.Set("3 次工具调用")
	tester.Frame()
	if seenInitial || !seenEnter {
		t.Fatalf("subsequent label change must enable Enter transition: initial=%v hasEnter=%v", seenInitial, seenEnter)
	}
	assertTesterClean(t, tester)
}

func TestIndicatorTurnStateResolvePhaseMatchesBoundTurn(t *testing.T) {
	t0 := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	start := t0.Add(-4 * time.Second)
	var state IndicatorTurnState
	state.SyncTurn("s1", "e1", "t1", &start, t0)
	if got := state.ResolvePhase("t1", nil, t0); !got.Equal(start) {
		t.Fatalf("expected bound VisualPhase %v, got %v", start, got)
	}
	otherStart := t0.Add(-1 * time.Second)
	if got := state.ResolvePhase("t2", &otherStart, t0); !got.Equal(otherStart) {
		t.Fatalf("expected authoritative fallback %v for unbound turn, got %v", otherStart, got)
	}
}

func TestToolToProseHandoffAndClosingMorphSharedMath(t *testing.T) {
	t0 := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	h := &ToolToProseHandoff{Group: "g1", Turn: "t1", FadeAt: t0, OriginY: 120}
	if !h.Active(t0.Add(90*time.Millisecond), false) {
		t.Fatalf("expected handoff active at midpoint")
	}
	if mid := h.Fraction(t0.Add(90 * time.Millisecond)); math.Abs(float64(mid-0.5)) > 0.01 {
		t.Fatalf("expected midpoint fraction 0.5, got %.3f", mid)
	}
	if h.Active(t0.Add(IndicatorGlideDuration), false) {
		t.Fatalf("expected handoff inactive at duration end")
	}
	m := ToolClosingMorph{
		WasOpen: true, BodyNatural: 88, ClosingY0: 116, Started: t0, Duration: 260 * time.Millisecond,
		Geom: ClosingMorphGeometry{StatusBase: 24, HeadBase: 4, HeadExtra: 4, StatusTopMax: 8, StatusAndGaps: 36, BodyInset: 8},
	}
	if got := m.HeadingBottom(t0); got != 8 {
		t.Fatalf("t=0 headingBottom=%.2f, want 8", got)
	}
	if got := m.StatusReveal(t0.Add(260 * time.Millisecond)); got != 0 {
		t.Fatalf("t=end statusReveal=%.2f, want 0", got)
	}
	if got := m.ChevronAngle(t0.Add(160*time.Millisecond), 160*time.Millisecond); got != -90 {
		t.Fatalf("chevron end angle=%.2f, want -90", got)
	}
}

func TestIndicatorAnimatedLabelSlotShrinkDelaysReclamationWithoutSpin(t *testing.T) {
	label := n.NewSignal("正在压缩上下文")
	width := n.NewSignal(float32(96))
	var slotEl n.Element
	var settled func() bool

	tester := n.NewTester(func() {
		n.Row().Style(s.Width(300), s.Height(40)).Children(func() {
			slotEl, settled = IndicatorAnimatedLabelSlot(20, func() (string, float32) {
				return label.Get(), width.Get()
			}, 180*time.Millisecond, false, func(r IndicatorLabelSlotRender) {
				n.Text(r.Label).Style(s.FontSize(11), s.FixedLineHeight(20), r.Transition)
			})
		})
	}, 300, 40)
	defer tester.Close()

	if w := slotEl.LayoutBounds().W; math.Abs(float64(w-96)) > 0.5 {
		t.Fatalf("initial slot width = %g, want 96", w)
	}
	if !settled() {
		t.Fatal("initial slot should report settled")
	}

	// Shrink label: width must stay at 96 during the 180ms reclamation hold.
	label.Set("进行中")
	width.Set(40)
	tester.Frame()
	tester.Advance(100 * time.Millisecond)
	if w := slotEl.LayoutBounds().W; math.Abs(float64(w-96)) > 0.5 {
		t.Fatalf("slot shrank early during hold window: got %g, want 96", w)
	}

	// After hold + animation duration, slot settles at 40 with zero pending frames/timers.
	tester.Advance(350 * time.Millisecond)
	if w := slotEl.LayoutBounds().W; math.Abs(float64(w-40)) > 0.5 {
		t.Fatalf("slot did not settle to shrunk width: got %g, want 40", w)
	}
	if !settled() || tester.FrameRequested() || tester.Timers() > 0 {
		t.Fatalf("settled slot left active work: settled=%v frame=%v timers=%d", settled(), tester.FrameRequested(), tester.Timers())
	}
	assertTesterClean(t, tester)
}

func TestIndicatorClockTicksOnSecondBoundariesAndFinishedSchedulesNoTimer(t *testing.T) {
	now := time.Unix(1_000_000, 0)
	start := now.Add(-58 * time.Second)
	finishedAt := start.Add(12 * time.Second)
	font := n.Font{Size: 11, Weight: 400}
	metrics := IndicatorMetrics{Ascent: 10, Descent: 3, LineHeight: 20}

	// Finished clock schedules zero timers.
	finishedTester := n.NewTesterWith(func() {
		n.Row().Style(s.Width(200), s.Height(30)).Children(func() {
			IndicatorClock(start, &finishedAt, IndicatorNumberStyle{
				Font:    font,
				Metrics: metrics,
				Ink:     s.Hex("#66666e"),
				Label:   "耗时",
			})
		})
	}, 200, 30, n.TesterOptions{Now: now})
	defer finishedTester.Close()
	if finishedTester.Timers() > 0 || finishedTester.FrameRequested() {
		t.Fatalf("finished clock scheduled timers=%d frame=%v", finishedTester.Timers(), finishedTester.FrameRequested())
	}
	assertTesterClean(t, finishedTester)

	// Live clock schedules second-boundary timer and grows width crossing 59秒 -> 1分0秒.
	var clockEl n.Element
	liveTester := n.NewTesterWith(func() {
		n.Row().Style(s.Width(200), s.Height(30)).Children(func() {
			clockEl, _ = IndicatorClock(start, nil, IndicatorNumberStyle{
				Font:    font,
				Metrics: metrics,
				Ink:     s.Hex("#66666e"),
				Label:   "运行时长",
			})
		})
	}, 200, 30, n.TesterOptions{Now: now})
	defer liveTester.Close()

	w58 := clockEl.LayoutBounds().W
	if liveTester.Timers() == 0 {
		t.Fatal("live clock did not schedule second-boundary timer")
	}
	liveTester.Advance(2500 * time.Millisecond)
	w60 := clockEl.LayoutBounds().W
	if w60 <= w58 {
		t.Fatalf("live clock did not widen crossing minute boundary: 58s=%g 1m0s=%g", w58, w60)
	}
	assertTesterClean(t, liveTester)
}

func TestIndicatorDotAndReactiveChoreographyContainers(t *testing.T) {
	u := n.NewSignal(float32(0.5))
	extent := n.NewSignal(float32(0.5))
	font := n.Font{Size: 11, Weight: 400}
	metrics := IndicatorMetrics{Ascent: 10, Descent: 3, LineHeight: 20}
	var leadGap func() float32

	tester := n.NewTester(func() {
		n.Column().Style(s.Width(320), s.Height(160), s.Gap(4)).Children(func() {
			IndicatorCrossfadeBox(20, 80, 40, u.Get, func() {
				n.Text("进行中").Style(s.FontSize(11))
			}, func(alpha func() float32) {
				n.Text("正在压缩上下文").Style(s.FontSize(11), s.Opacity(alpha))
			})
			_, leadGap = IndicatorPrefixRevealBox("prefix", 20, 66, 6, u.Get, func(alpha, offsetX func() float32) {
				n.Text("2 次工具调用").Style(s.FontSize(11), s.Opacity(alpha), s.X(offsetX))
			})
			IndicatorDiscloseRideLine(20, 24, 12, u.Get, 6, "工具进度", nil, func() n.Element {
				return IndicatorDot(font, metrics, 14, 6, -3, s.Hex("#22c55e"), true, time.Time{}, nil, nil)
			}, func() {
				n.Text("正在执行命令").Style(s.FontSize(11))
			})
			IndicatorStopBadge("stop", 20, 48, extent.Get, func() {
				n.Text("正在停止").Style(s.FontSize(11))
			})
		})
	}, 320, 160)
	defer tester.Close()

	if g := leadGap(); g <= 0 || g >= 6 {
		t.Fatalf("unexpected midpoint leadGap: %g", g)
	}
	u.Set(1)
	extent.Set(0)
	tester.Frame()
	if g := leadGap(); math.Abs(float64(g-6)) > 0.01 {
		t.Fatalf("expected full leadGap 6 at u=1, got %g", g)
	}
	if tester.HasText("正在停止") {
		t.Fatal("stop badge should unmount when extent reaches 0")
	}
	assertTesterClean(t, tester)
}

func TestToolPhasePreservesSharedGlyphs(t *testing.T) {
	for _, pair := range []struct{ a, b, prefix string }{
		{"进行中", "正在思考", ""},
		{"正在思考", "正在压缩上下文", "正在"},
		{"正在执行命令", "正在执行工具", "正在执行"},
		{"执行", "执行中", "执行"},
		{"进行中", "进行中", "进行中"},
	} {
		for _, from := range []string{pair.a, pair.b} {
			to := pair.b
			if from == pair.b {
				to = pair.a
			}
			prefix, out, in := splitToolPhase(from, to)
			if prefix != pair.prefix || prefix+out != from || prefix+in != to {
				t.Fatalf("%q → %q split into %q + (%q, %q)", from, to, prefix, out, in)
			}
		}
	}
	for _, w := range []float32{33, 66, 77} {
		start, old, next := toolPhaseCurves(66, w, 0)
		end, oldEnd, nextEnd := toolPhaseCurves(66, w, 1)
		if start != 66 || end != w || old != 1 || next != 0 || oldEnd != 0 || nextEnd != 1 {
			t.Fatalf("invalid endpoints for width %v", w)
		}
		for step := range 101 {
			u := float32(step) / 100
			width, out, in := toolPhaseCurves(66, w, u)
			if width < min(66, w) || width > max(66, w) || out+in <= 0 ||
				w < 66 && u <= .5 && width != 66 || w > 66 && u >= .5 && width != w {
				t.Fatalf("target %v at %.2f: width %v, alpha %v/%v", w, u, width, out, in)
			}
		}
	}
}
