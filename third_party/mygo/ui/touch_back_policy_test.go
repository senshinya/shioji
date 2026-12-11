package ui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/internal/platform"
	"github.com/egoist/mygo/internal/text"
	"github.com/egoist/mygo/style"
)

func queryTouchBackPolicy(tester *Tester, x, y float32) int {
	tester.e.enableTouch()
	policy := -1
	tester.e.event(platform.SurfaceEvent{
		Kind:       platform.TouchBackPolicyAt,
		X:          float64(x),
		Y:          float64(y),
		BackPolicy: &policy,
	})
	return policy
}

func TestTouchBackPolicyHorizontalScroll(t *testing.T) {
	prevOverscroll := overscrollKind
	overscrollKind = overscrollBounce
	t.Cleanup(func() { overscrollKind = prevOverscroll })

	router := NewRouter("/")
	router.Push("/detail")

	var ws, ns Element
	tester := NewTester(func() {
		router.View(func(r *Route) {
			Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(0), style.Gap(12)).Children(func() {
				if r.Path() == "/detail" {
					ws = ScrollView().Style(style.Overflow(style.ScrollX), style.AlignSelf(style.Stretch), style.Height(60)).Children(func() {
						Row().Style(style.Width(900), style.Height(60)).Children(func() {
							Text("wide table content").Style(style.Width(900), style.Height(60))
						})
					})
					ns = ScrollView().Style(style.Overflow(style.ScrollX), style.AlignSelf(style.Stretch), style.Height(40)).Children(func() {
						Row().Style(style.Width(120), style.Height(40)).Children(func() {
							Text("narrow").Style(style.Width(120), style.Height(40))
						})
					})
				}
			})
		})
	}, 320, 240)
	tester.e.enableTouch()
	tester.Frame()

	wideScrollBox := tester.e.absRect(ws.id)
	narrowScrollBox := tester.e.absRect(ns.id)

	wy := wideScrollBox.Y + wideScrollBox.H/2
	// Unscrolled wide table claims non-edge content drags while allowing left-edge back.
	if got := queryTouchBackPolicy(tester, 120, wy); got != platform.TouchBackClaimContent {
		t.Fatalf("unscrolled wide table policy = %d, want TouchBackClaimContent (%d)", got, platform.TouchBackClaimContent)
	}
	// Narrow non-overflowing horizontal scroll container does not block back navigation.
	ny := narrowScrollBox.Y + narrowScrollBox.H/2
	if got := queryTouchBackPolicy(tester, 40, ny); got != platform.TouchBackAllow {
		t.Fatalf("narrow horizontal scroller policy = %d, want TouchBackAllow (%d)", got, platform.TouchBackAllow)
	}

	// Scroll the wide table to the right (finger drags right-to-left).
	tester.FingerDown(Point{220, wy})
	tester.FingerMove(Point{160, wy})
	tester.FingerMove(Point{80, wy})
	tester.FingerUp(Point{80, wy})
	tester.Frame()

	// Once scrolled (scrollX > 0), even touches near the left edge must claim all
	// horizontal drags so swiping back left scrolls the table instead of popping.
	if got := queryTouchBackPolicy(tester, 10, wy); got != platform.TouchBackClaimAll {
		t.Fatalf("scrolled wide table policy at left edge = %d, want TouchBackClaimAll (%d)", got, platform.TouchBackClaimAll)
	}

	// Swiping left-to-right from the left edge on the scrolled table must scroll
	// the table back instead of triggering Router edge-back navigation.
	tester.FingerDown(Point{10, wy})
	tester.FingerMove(Point{60, wy})
	tester.FingerMove(Point{130, wy})
	tester.FingerUp(Point{130, wy})
	tester.Frame()

	if got := router.Path(); got != "/detail" {
		t.Fatalf("router popped to %q while scrolling table back left", got)
	}
}

func TestTouchBackPolicyTextSelectionAndHandles(t *testing.T) {
	prevOverscroll := overscrollKind
	overscrollKind = overscrollBounce
	t.Cleanup(func() { overscrollKind = prevOverscroll })

	inputVal := NewSignal("hello world")
	var firstText, inEl, bgEl Element
	tester := NewTester(func() {
		Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(16), style.Gap(16)).Children(func() {
			Column().Style(style.AlignSelf(style.Stretch)).Selectable().Children(func() {
				firstText = Text("alpha beta gamma").Style(style.FontSize(18))
			})
			inEl = TextInput(inputVal).Style(style.AlignSelf(style.Stretch))
			bgEl = Box().Style(style.AlignSelf(style.Stretch), style.Height(40))
		})
	}, 320, 260)
	tester.e.enableTouch()
	tester.Frame()

	inputBox := tester.e.absRect(inEl.id)
	bgBox := tester.e.absRect(bgEl.id)

	// Plain background allows back navigation immediately.
	if got := queryTouchBackPolicy(tester, bgBox.X+10, bgBox.Y+bgBox.H/2); got != platform.TouchBackAllow {
		t.Fatalf("plain background policy = %d, want TouchBackAllow (%d)", got, platform.TouchBackAllow)
	}
	// Editable text input claims all horizontal drags.
	if got := queryTouchBackPolicy(tester, inputBox.X+12, inputBox.Y+inputBox.H/2); got != platform.TouchBackClaimAll {
		t.Fatalf("editable input policy = %d, want TouchBackClaimAll (%d)", got, platform.TouchBackClaimAll)
	}

	// Selectable read-only body text watches for long-press so quick swipes still go back.
	caret := func(id nodeID, index int) (float32, float32, float32) {
		r := tester.e.absRect(id)
		l, top, rr, _ := tester.e.style(id).edges()
		lay := tester.e.shape(id, max(r.W-l-rr, 0))
		x, y, h := lay.CaretAt(text.CaretPosition{Index: index})
		return r.X + l + x, r.Y + top + y, h
	}
	bx, by, bh := caret(firstText.id, 7)
	if got := queryTouchBackPolicy(tester, bx, by+bh/2); got != platform.TouchBackWatch {
		t.Fatalf("selectable text policy before long press = %d, want TouchBackWatch (%d)", got, platform.TouchBackWatch)
	}

	// Long-pressing selects the word; while still held down, policy is ClaimAll.
	tester.FingerDown(Point{bx, by + bh/2})
	tester.Advance(600 * time.Millisecond)
	if got := queryTouchBackPolicy(tester, bx, by+bh/2); got != platform.TouchBackClaimAll {
		t.Fatalf("selectable text policy after long press = %d, want TouchBackClaimAll (%d)", got, platform.TouchBackClaimAll)
	}
	tester.FingerUp(Point{bx, by + bh/2})
	tester.Frame()

	// After lifting, handles are visible and touching either handle claims all horizontal drags.
	f := tester.e.touch.(*fingers)
	_, start, end, collapsed, ok := f.handles()
	if !ok || collapsed {
		t.Fatalf("expected non-collapsed handles after long press, got ok=%v collapsed=%v", ok, collapsed)
	}
	if got := queryTouchBackPolicy(tester, float32(start.X), float32(start.Y-4)); got != platform.TouchBackClaimAll {
		t.Fatalf("start handle policy = %d, want TouchBackClaimAll (%d)", got, platform.TouchBackClaimAll)
	}
	if got := queryTouchBackPolicy(tester, float32(end.X), float32(end.Y+end.H+4)); got != platform.TouchBackClaimAll {
		t.Fatalf("end handle policy = %d, want TouchBackClaimAll (%d)", got, platform.TouchBackClaimAll)
	}

	// Verify Cupertino top-knob drag on multiline TextArea keeps line alignment via grabDY.
	multiVal := NewSignal("first line\nalpha beta gamma\nthird line")
	var taEl Element
	multiTester := NewTester(func() {
		Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(24)).Children(func() {
			taEl = TextArea(multiVal).Style(style.AlignSelf(style.Stretch), style.Height(110))
		})
	}, 320, 180)
	multiTester.e.enableTouch()
	multiTester.Frame()

	areaBox := multiTester.e.absRect(taEl.id)
	// Tap to focus and select "beta" on line 2 via long-press.
	line2Y := areaBox.Y + 34
	multiTester.FingerDown(Point{areaBox.X + 70, line2Y})
	multiTester.Advance(600 * time.Millisecond)
	multiTester.FingerUp(Point{areaBox.X + 70, line2Y})
	multiTester.Frame()

	mf := multiTester.e.touch.(*fingers)
	c, a, b, collapsed, ok := mf.handles()
	if !ok || collapsed || c == nil {
		t.Fatalf("expected multiline TextArea handles after long press, got ok=%v collapsed=%v c=%v", ok, collapsed, c)
	}
	// Drag the Cupertino top knob horizontally left on line 2; it must stay on line 2
	// rather than jumping up onto "first line".
	topKnobX, topKnobY := float32(a.X), float32(a.Y-4)
	multiTester.FingerDown(Point{topKnobX, topKnobY})
	multiTester.FingerMove(Point{areaBox.X + 6, topKnobY})
	multiTester.FingerUp(Point{areaBox.X + 6, topKnobY})
	multiTester.Frame()

	gotSel, _ := c.TextForRange(c.Selection().Range)
	if gotSel != "alpha beta" {
		t.Fatalf("Cupertino top knob drag on line 2 selected %q (b=%+v), want %q", gotSel, b, "alpha beta")
	}
}
