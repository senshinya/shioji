package ui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/internal/scene"
	"github.com/egoist/mygo/style"
)

func TestPullToRefreshDrawsRadialSpokesAndSpins(t *testing.T) {
	before := overscrollKind
	overscrollKind = overscrollBounce
	t.Cleanup(func() { overscrollKind = before })

	refreshing := NewSignal(false)
	fired := 0
	tester := NewTester(func() {
		ScrollView().Key("list").Style(style.Width(style.Fill), style.Height(style.Fill)).
			PullToRefresh(refreshing, func() { fired++ }).
			Children(func() {
				for range 20 {
					Box().Style(style.Width(style.Fill), style.Height(44))
				}
			})
	}, 320, 480)
	tester.e.enableTouch()

	// Pull past refreshPull (60 DIPs on rubberband).
	tester.FingerDown(Point{160, 120})
	tester.FingerMove(Point{160, 140})
	tester.FingerMove(Point{160, 320})
	tester.Frame()

	countSpokes := func(s *scene.Scene) int {
		n := 0
		for _, op := range s.Ops {
			if op.Kind == scene.OpGlyphs {
				n += int(op.End - op.Start)
			}
		}
		return n
	}
	if spokes := countSpokes(tester.scene()); spokes < 8 {
		t.Fatalf("expected radial StrokePath spokes while pulling to refresh, got %d OpGlyphs", spokes)
	}

	tester.FingerUp(Point{160, 320})
	tester.Frame()
	if fired != 1 || !refreshing.Peek() {
		t.Fatalf("expected pull-to-refresh to trigger once, fired=%d refreshing=%v", fired, refreshing.Peek())
	}
	if !tester.FingersMoving() {
		t.Fatalf("expected fingersMove active while refreshing spinner turns")
	}

	// While refreshing, all 12 radial spokes should render via StrokePath masks
	// and stay alive across frames until refreshing becomes false.
	tester.Advance(100 * time.Millisecond)
	if spokes := countSpokes(tester.scene()); spokes != 12 {
		t.Fatalf("expected 12 radial spinner spokes while refreshing, got %d OpGlyphs", spokes)
	}
	if !tester.FingersMoving() {
		t.Fatalf("expected spinner to keep advancing frames while refreshing")
	}

	refreshing.Set(false)
	tester.Advance(600 * time.Millisecond)
	if spokes := countSpokes(tester.scene()); spokes != 0 {
		t.Fatalf("expected spinner to disappear after refresh completes, got %d OpGlyphs", spokes)
	}
}

func TestPullToRefreshRespectsUnderTopInset(t *testing.T) {
	before := overscrollKind
	overscrollKind = overscrollBounce
	t.Cleanup(func() { overscrollKind = before })

	refreshing := NewSignal(false)
	var scrollID nodeID
	tester := NewTester(func() {
		sv := ScrollView().Key("list").Style(style.Width(style.Fill), style.Height(style.Fill)).
			PullToRefresh(refreshing, func() {}).
			Children(func() {
				for range 20 {
					Box().Style(style.Width(style.Fill), style.Height(44))
				}
			})
		scrollID = sv.node()
	}, 320, 480)
	tester.e.enableTouch()
	// Simulate extendUnderTop() shifting the ScrollView behind an iOS nav bar.
	tester.e.x(scrollID).underTop = 100

	tester.FingerDown(Point{160, 160})
	tester.FingerMove(Point{160, 180})
	tester.FingerMove(Point{160, 360})
	tester.FingerUp(Point{160, 360})
	tester.Advance(100 * time.Millisecond)

	s := tester.scene()
	if len(s.Glyphs) == 0 {
		t.Fatalf("expected spinner glyphs while refreshing")
	}
	for _, g := range s.Glyphs {
		if g.Y < 100 {
			t.Fatalf("expected spinner glyphs below underTop=100, got glyph Y=%.1f", g.Y)
		}
	}
}
