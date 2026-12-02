package ui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/internal/platform"
	"github.com/egoist/mygo/internal/text"
)

func queryTouchBackPolicy(tester *Tester, x, y float32) int {
	policy := -1
	tester.rt.event(platform.SurfaceEvent{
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

	var router Router
	router.Push("/detail")

	var wideScrollBox, narrowScrollBox Rect
	tester := NewTester(func(c *Context) {
		router.View(c, func(r *Route) {
			Column(c).Fill().Padding(0).Gap(12).Children(func() {
				if r.Path() == "/detail" {
					ws := ScrollHorizontal(c).AlignSelf(Stretch).Height(60).Children(func() {
						Row(c).Width(900).Height(60).Children(func() {
							Text(c, "wide table content").Width(900).Height(60)
						})
					})
					wideScrollBox = ws.LayoutBounds()

					ns := ScrollHorizontal(c).AlignSelf(Stretch).Height(40).Children(func() {
						Row(c).Width(120).Height(40).Children(func() {
							Text(c, "narrow").Width(120).Height(40)
						})
					})
					narrowScrollBox = ns.LayoutBounds()
				}
			})
		})
	}, 320, 240)
	tester.Frame()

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
	tester.FingerDown(220, wy)
	tester.FingerMove(160, wy)
	tester.FingerMove(80, wy)
	tester.FingerUp(80, wy)
	tester.Frame()

	// Once scrolled (scrollX > 0), even touches near the left edge must claim all
	// horizontal drags so swiping back left scrolls the table instead of popping.
	if got := queryTouchBackPolicy(tester, 10, wy); got != platform.TouchBackClaimAll {
		t.Fatalf("scrolled wide table policy at left edge = %d, want TouchBackClaimAll (%d)", got, platform.TouchBackClaimAll)
	}

	// Swiping left-to-right from the left edge on the scrolled table must scroll
	// the table back instead of triggering Router edge-back navigation.
	tester.FingerDown(10, wy)
	tester.FingerMove(60, wy)
	tester.FingerMove(130, wy)
	tester.FingerUp(130, wy)
	tester.Frame()

	if got := router.Path(); got != "/detail" {
		t.Fatalf("router popped to %q while scrolling table back left", got)
	}
}

func TestTouchBackPolicyTextSelectionAndHandles(t *testing.T) {
	prevOverscroll := overscrollKind
	overscrollKind = overscrollBounce
	t.Cleanup(func() { overscrollKind = prevOverscroll })

	inputVal := "hello world"
	var inputBox, bgBox Rect
	tester := NewTester(func(c *Context) {
		Column(c).Fill().Padding(16).Gap(16).Children(func() {
			Column(c).AlignSelf(Stretch).Selectable().Children(func() {
				Text(c, "alpha beta gamma").FontSize(18)
			})
			in := TextInput(c, &inputVal).AlignSelf(Stretch)
			inputBox = in.LayoutBounds()
			bg := Box(c).AlignSelf(Stretch).Height(40)
			bgBox = bg.LayoutBounds()
		})
	}, 320, 260)
	tester.Frame()

	// Plain background allows back navigation immediately.
	if got := queryTouchBackPolicy(tester, bgBox.X+10, bgBox.Y+bgBox.H/2); got != platform.TouchBackAllow {
		t.Fatalf("plain background policy = %d, want TouchBackAllow (%d)", got, platform.TouchBackAllow)
	}
	// Editable text input claims all horizontal drags.
	if got := queryTouchBackPolicy(tester, inputBox.X+12, inputBox.Y+inputBox.H/2); got != platform.TouchBackClaimAll {
		t.Fatalf("editable input policy = %d, want TouchBackClaimAll (%d)", got, platform.TouchBackClaimAll)
	}

	// Selectable read-only body text watches for long-press so quick swipes still go back.
	first := tester.rt.texts[0]
	caret := func(index int) (float32, float32, float32) {
		x, y, h := first.editor.layout.CaretAt(text.CaretPosition{Index: index})
		return first.x + first.editor.originX + x, first.y + first.editor.originY + y, h
	}
	bx, by, bh := caret(7)
	if got := queryTouchBackPolicy(tester, bx, by+bh/2); got != platform.TouchBackWatch {
		t.Fatalf("selectable text policy before long press = %d, want TouchBackWatch (%d)", got, platform.TouchBackWatch)
	}

	// Long-pressing selects the word; while still held down, policy is ClaimAll.
	tester.FingerDown(bx, by+bh/2)
	tester.Advance(600 * time.Millisecond)
	if got := queryTouchBackPolicy(tester, bx, by+bh/2); got != platform.TouchBackClaimAll {
		t.Fatalf("selectable text policy after long press = %d, want TouchBackClaimAll (%d)", got, platform.TouchBackClaimAll)
	}
	tester.FingerUp(bx, by+bh/2)
	tester.Frame()

	// After lifting, handles are visible and touching either handle claims all horizontal drags.
	start, end, collapsed, ok := tester.rt.handles()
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
	multiVal := "first line\nalpha beta gamma\nthird line"
	var areaBox Rect
	multiTester := NewTester(func(c *Context) {
		Column(c).Fill().Padding(24).Children(func() {
			ta := TextArea(c, &multiVal).AlignSelf(Stretch).Height(110)
			areaBox = ta.LayoutBounds()
		})
	}, 320, 180)
	multiTester.Frame()

	// Tap to focus and select "beta" on line 2 via long-press.
	line2Y := areaBox.Y + 34
	multiTester.FingerDown(areaBox.X+70, line2Y)
	multiTester.Advance(600 * time.Millisecond)
	multiTester.FingerUp(areaBox.X+70, line2Y)
	multiTester.Frame()

	a, b, collapsed, ok := multiTester.rt.handles()
	if !ok || collapsed {
		t.Fatalf("expected multiline TextArea handles after long press, got ok=%v collapsed=%v", ok, collapsed)
	}
	// Drag the Cupertino top knob horizontally left on line 2; it must stay on line 2
	// rather than jumping up onto "first line".
	topKnobX, topKnobY := float32(a.X), float32(a.Y-4)
	multiTester.FingerDown(topKnobX, topKnobY)
	multiTester.FingerMove(areaBox.X+6, topKnobY)
	multiTester.FingerUp(areaBox.X+6, topKnobY)
	multiTester.Frame()

	focused := multiTester.rt.states[multiTester.rt.focused]
	if focused == nil || focused.textAdapter == nil {
		t.Fatal("expected focused TextArea with textAdapter")
	}
	gotSel, _ := focused.textAdapter.TextForRange(focused.textAdapter.Selection().Range)
	if gotSel != "alpha beta" {
		t.Fatalf("Cupertino top knob drag on line 2 selected %q (b=%+v), want %q", gotSel, b, "alpha beta")
	}
}

func TestStretchWithHorizontalMarginFitsParentWidth(t *testing.T) {
	var parentBox, indentedBox, nestedBox Rect
	tester := NewTester(func(c *Context) {
		parent := Column(c).Width(320).Padding(0, 16).Children(func() {
			// Matches mobileToolReasoning / mobileToolCompaction with MarginStart(34).
			indented := Column(c).AlignSelf(Stretch).MinWidth(0).MarginStart(34).Children(func() {
				Text(c, "长思考摘要内容应该在父容器右边界内正确换行而不是被右侧截断").Wrap()
			})
			indentedBox = indented.LayoutBounds()

			// Matches toolResultPanel (.Clip()) containing reasoningItem with MarginLeft(8).
			panel := Column(c).AlignSelf(Stretch).MinWidth(0).Clip().Children(func() {
				nested := Column(c).AlignSelf(Stretch).MinWidth(0).Margin(0, 0, 0, 8).Children(func() {
					Text(c, "嵌套在工具面板中的长思考摘要内容也应该在右边界内正确换行").Wrap()
				})
				nestedBox = nested.LayoutBounds()
			})
			_ = panel
		})
		parentBox = parent.LayoutBounds()
	}, 360, 240)
	tester.Frame()

	contentRight := parentBox.X + parentBox.W - 16
	if indentedBox.X+indentedBox.W > contentRight+0.5 {
		t.Fatalf("indented reasoning column overflowed right edge: box=%+v contentRight=%v", indentedBox, contentRight)
	}
	if nestedBox.X+nestedBox.W > contentRight+0.5 {
		t.Fatalf("nested reasoning item overflowed right edge: box=%+v contentRight=%v", nestedBox, contentRight)
	}
}
