package conversationui

import (
	"math"
	"testing"
	"time"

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
	label := "1 次工具调用"
	var seenInitial bool
	var seenEnter bool
	tester := n.NewTester(func(c *n.Context) {
		n.Row(c).Size(300, 40).Children(func() {
			IndicatorAnimatedLabelSlot(c.Key("slot"), 20, label, 64, 180*time.Millisecond, false, func(_ n.Element, _ float32, initialMount bool, tr n.ElementTransition) {
				seenInitial = initialMount
				seenEnter = tr.Enter != nil
				n.Text(c.Key(label), label).FontSize(11).FixedLineHeight(20).Transition(tr)
			})
		})
	}, 300, 40)
	tester.Frame()
	if !seenInitial || seenEnter {
		t.Fatalf("initial mount must skip Enter transition to prevent post-handoff flash: initial=%v hasEnter=%v", seenInitial, seenEnter)
	}
	// Real text change must re-enable Enter crossfade.
	label = "3 次工具调用"
	tester.Frame()
	if seenInitial || !seenEnter {
		t.Fatalf("subsequent label change must enable Enter transition: initial=%v hasEnter=%v", seenInitial, seenEnter)
	}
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
