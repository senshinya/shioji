package ui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/internal/platform"
	"github.com/egoist/mygo/style"
)

func TestTouchOnlyConsumesTapsInsideDeceleratingList(t *testing.T) {
	var inside, outside int
	items := make([]int, 60)
	for i := range items {
		items[i] = i
	}
	tester := NewTester(func() {
		Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			List(items, func(i int) int { return i }, func(index int, _ ListRow) {
				ButtonBase().Style(style.Width(style.Fill), style.Height(44)).OnClick(func() { inside++ })
			}).Style(style.Grow(1), style.MinHeight(0))
			ButtonBase().Key("outside").Style(style.Width(style.Fill), style.Height(44)).OnClick(func() { outside++ })
		})
	}, 240, 200)
	tester.e.enableTouch()
	f := tester.e.touch.(*fingers)
	target, _ := f.panTarget(60, 20, panY)
	if target == 0 {
		t.Fatal("fixture has no scrollable list")
	}
	startFling := func() {
		f.fl = fling{on: true, target: target, x: 60, y: 20, vy: 200, at: tester.now}
	}
	startFling()
	tester.FingerDown(Point{60, 20})
	tester.FingerUp(Point{60, 20})
	if inside != 0 || f.fl.on {
		t.Fatal("tap on moving list should stop it without activating its row")
	}
	startFling()
	tester.FingerDown(Point{60, 177})
	tester.FingerUp(Point{60, 177})
	if outside != 1 || f.fl.on {
		t.Fatalf("tap on a separate control should activate it and stop the list: taps=%d fling=%v", outside, f.fl.on)
	}
}

func TestTouchCanContinueDraggingDeceleratingList(t *testing.T) {
	items := make([]int, 60)
	for i := range items {
		items[i] = i
	}
	tester := NewTester(func() {
		List(items, func(i int) int { return i }, func(index int, _ ListRow) {
			Box().Style(style.Width(style.Fill), style.Height(44))
		}).Style(style.Width(style.Fill), style.Height(style.Fill))
	}, 240, 260)
	tester.e.enableTouch()
	f := tester.e.touch.(*fingers)
	target, _ := f.panTarget(60, 170, panY)
	if target == 0 {
		t.Fatal("fixture has no scrollable list")
	}
	f.fl = fling{on: true, target: target, x: 60, y: 170, vy: 600, at: tester.now}
	tester.FingerDown(Point{60, 170})
	tester.FingerMove(Point{60, 150})
	tester.FingerMove(Point{60, 70})
	off, _, _ := tester.e.ext[target].virt.bar()
	if off < 70 {
		t.Fatalf("second swipe stopped moving after catching the list: offset %.1f", off)
	}
	tester.FingerUp(Point{60, 70})
}

func TestTouchKeepsFlingAndBounceWhenEventsAreDeliveredTogether(t *testing.T) {
	before := overscrollKind
	overscrollKind = overscrollBounce
	t.Cleanup(func() { overscrollKind = before })
	items := make([]int, 12)
	for i := range items {
		items[i] = i
	}
	for _, virtual := range []bool{false, true} {
		tester := NewTester(func() {
			if virtual {
				List(items, func(i int) int { return i }, func(index int, _ ListRow) {
					Box().Style(style.Width(style.Fill), style.Height(44))
				}).Style(style.Width(style.Fill), style.Height(style.Fill))
				return
			}
			ScrollView().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
				Box().Style(style.Height(528))
			})
		}, 240, 245)
		tester.e.enableTouch()
		f := tester.e.touch.(*fingers)
		id, _ := f.panTarget(60, 210, panY)
		if id == 0 {
			t.Fatal("fixture has no scrollable content")
		}
		offsetOf := func() (off, maxOff float64) {
			xe := tester.e.ext[id]
			if xe.virt != nil {
				o, c, v := xe.virt.bar()
				return o, max(0, c-v)
			}
			return float64(xe.scrollY), max(0, float64(xe.contentH-tester.e.n(id).h))
		}
		// A busy rendering thread can receive the gesture in one batch.
		for _, event := range []struct {
			kind platform.SurfaceEventKind
			y    float64
			at   float64
		}{
			{platform.PointerDown, 210, 1.0},
			{platform.PointerMove, 192, 1.015},
			{platform.PointerMove, 110, 1.035},
			{platform.PointerUp, 100, 1.040},
		} {
			tester.e.event(platform.SurfaceEvent{Kind: event.kind, X: 60, Y: event.y, Touch: true, TouchTime: event.at})
		}
		released, _ := offsetOf()
		tester.Advance(30 * time.Millisecond)
		after, _ := offsetOf()
		if after <= released {
			t.Fatalf("virtual=%v: content stopped at the release point %.1f", virtual, released)
		}
		tester.Advance(120 * time.Millisecond)
		o := f.overOf(id)
		if o == nil || o.over[1] <= 0 {
			t.Fatalf("virtual=%v: fling stopped at the edge instead of springing past it", virtual)
		}
		tester.Advance(time.Second)
		settled, maxOff := offsetOf()
		if o.over[1] != 0 || settled < maxOff-1 {
			t.Fatalf("virtual=%v: rebound did not settle at the edge, offset=%v max=%v over=%v", virtual, settled, maxOff, o.over[1])
		}
	}
}

func TestFlingHandsItsLastStepToTheSpringAtEitherEndOfTheTranscript(t *testing.T) {
	before := overscrollKind
	overscrollKind = overscrollBounce
	t.Cleanup(func() { overscrollKind = before })
	items := make([]int, 38)
	for i := range items {
		items[i] = i
	}
	tester := NewTester(func() {
		Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			List(items, func(i int) int { return i }, func(index int, _ ListRow) {
				Box().Style(style.Width(style.Fill), style.Height(30+float32(index%5)*8))
			}).FollowEnd().Style(style.Grow(1), style.MinHeight(0))
		})
	}, 240, 300)
	tester.e.enableTouch()
	f := tester.e.touch.(*fingers)
	id, _ := f.panTarget(60, 150, panY)
	if id == 0 {
		t.Fatal("fixture has no scrollable transcript")
	}
	xe := tester.e.ext[id]
	for _, direction := range []float32{-1, 1} {
		if direction < 0 {
			f.pan(id, panY, 60, 150, 0, -100000, true)
			f.pan(id, panY, 60, 150, 0, 0.25, true)
		} else {
			f.pan(id, panY, 60, 150, 0, 100000, true)
			f.pan(id, panY, 60, 150, 0, -0.25, true)
		}
		f.fl = fling{on: true, target: id, x: 60, y: 150, vy: 21 * direction, at: tester.now}
		f.flingStep(tester.now.Add(50 * time.Millisecond))
		o := f.overOf(id)
		if o == nil || o.v[1]*direction <= 0 {
			off, _, _ := xe.virt.bar()
			t.Fatalf("edge %v swallowed the remaining fling at offset %v", direction, off)
		}
		o.over, o.v = [2]float32{}, [2]float32{}
		f.bouncing = nil
	}
}
