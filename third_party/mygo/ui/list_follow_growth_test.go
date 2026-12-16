package ui

import (
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
)

func TestFollowAnimationMeasuresGrowthAboveFixedTrailingRows(t *testing.T) {
	items := NewSignalFunc(intRange(32), nil)
	height := NewSignal(float32(20))
	tt := NewTester(func() {
		List(items, func(i int) int { return i }, func(i int, _ ListRow) {
			switch i {
			case 30:
				Box().Style(style.Height(24))
			case 31:
				Box().Style(style.Height(100))
			default:
				el := Text(fmt.Sprint("row ", i))
				if i == 29 {
					el.Style(style.Dynamic(func() style.Attr { return style.Height(style.Length(height.Get())) }))
				} else {
					el.Style(style.Height(20))
				}
			}
		}).Style(style.Width(style.Fill), style.Height(style.Fill)).
			FollowEnd().
			FollowAnimation(Animation{Duration: 200 * time.Millisecond, Ease: Linear})
	}, 400, 300)
	tt.Advance(time.Second)
	before, _ := tt.Find("row 28")
	height.Set(height.Peek() + 40)
	tt.Frame()
	first, _ := tt.Find("row 28")
	tt.Advance(100 * time.Millisecond)
	middle, _ := tt.Find("row 28")
	tt.Advance(400 * time.Millisecond)
	end, _ := tt.Find("row 28")
	if math.Abs(float64(first.Y-before.Y)) > .5 || middle.Y >= first.Y || middle.Y <= end.Y || math.Abs(float64(before.Y-end.Y)-40) > .5 {
		t.Fatal("a static footer hides the growing content from smooth following", before, first, middle, end)
	}
}

func TestResetFollowBaselineMeasuresHistoryAndGlidesNextGrowth(t *testing.T) {
	items := NewSignalFunc(intRange(30), nil)
	var list *ListElement[int, int]
	tt := NewTester(func() {
		list = List(items, func(i int) int { return i }, func(i int, _ ListRow) {
			Text(fmt.Sprint("row ", i)).Style(style.Height(20))
		}).Style(style.Width(style.Fill), style.Height(style.Fill)).
			FollowEnd().FollowAnimation(Animation{Duration: 200 * time.Millisecond, Ease: Linear})
	}, 400, 300)
	tt.Frame()
	items.Set(intRange(31))
	tt.Frame()
	tt.Frame()
	before := list.v.followLag.value[0]
	if before <= 0 || before >= 20 {
		t.Fatalf("expected a glide in progress: lag=%g", before)
	}
	// Replace history during an ongoing glide and lay out again at the
	// same frame time. Only the pending live movement should remain.
	list.ResetFollowBaseline()
	items.Set(intRange(33))
	tt.Render()
	if lag := list.v.followLag.value[0]; math.Abs(lag-before) > .5 {
		t.Fatalf("history changed the active glide: before=%g after=%g", before, lag)
	}
	tt.Advance(time.Second)
	list.ResetFollowBaseline()
	items.Set(intRange(35))
	tt.Frame()
	if list.v.followLagActive() {
		t.Fatal("history replacement started a glide")
	}
	items.Set(intRange(36))
	tt.Frame()
	if lag := list.v.followLag.value[0]; math.Abs(lag-20) > .5 {
		t.Fatalf("next live row did not glide from hydrated history: lag=%g", lag)
	}
}

func TestFollowAnimationDoesNotAnimateHistoryInsertedAboveTheViewport(t *testing.T) {
	makeSlice := func(first, count int) []int {
		out := make([]int, count)
		for i := range out {
			out[i] = first + i
		}
		return out
	}
	items := NewSignalFunc(makeSlice(0, 60), nil)
	tt := NewTester(func() {
		List(items, func(k int) int { return k }, func(k int, _ ListRow) {
			Text(fmt.Sprint("row ", k)).Style(style.Height(20))
		}).Style(style.Width(style.Fill), style.Height(style.Fill)).
			FollowEnd().
			FollowAnimation(Animation{Duration: 200 * time.Millisecond, Ease: Linear})
	}, 400, 300)
	tt.Advance(time.Second)
	before, _ := tt.Find("row 59")
	items.Set(makeSlice(-10, 70))
	tt.Frame()
	after, _ := tt.Find("row 59")
	tt.Advance(100 * time.Millisecond)
	later, _ := tt.Find("row 59")
	if math.Abs(float64(after.Y-before.Y)) > .5 || math.Abs(float64(later.Y-before.Y)) > .5 {
		t.Fatal("older history animated an unchanged live tail", before, after, later)
	}
}

func TestFollowAnimationBoundsLagDuringRapidLargeOutput(t *testing.T) {
	items := NewSignalFunc(intRange(22), nil)
	height := NewSignal(float32(20))
	var list *ListElement[int, int]
	tt := NewTester(func() {
		dock := Column().Style(style.Position(style.Absolute), style.Left(0), style.Right(0), style.Bottom(0), style.Height(100))
		list = List(items, func(i int) int { return i }, func(i int, _ ListRow) {
			if i == 20 {
				Text("streaming").Style(style.Dynamic(func() style.Attr { return style.Height(style.Length(height.Get())) }))
			} else if i == 21 {
				Box().Style(style.Height(24))
			} else {
				Text(fmt.Sprint("row ", i)).Style(style.Height(40))
			}
		}).Style(style.Width(style.Fill), style.Height(style.Fill)).
			FollowEnd().
			FollowAnimation(Animation{Spring: SpringOptions{Duration: 240 * time.Millisecond}}).
			EndOverlay(dock)
	}, 600, 600)
	tt.Advance(time.Second)

	for step := 0; step < 40; step++ {
		height.Set(height.Peek() + 160)
		tt.Frame()
		tt.Advance(16 * time.Millisecond)
		off, total, view := list.v.bar()
		after := max(0, total-view-off)
		if !list.FollowingEnd() {
			t.Fatalf("lost FollowingEnd at step %d: after=%.1f", step, after)
		}
		if after > 160 {
			t.Fatalf("follow lag grew too far behind the live bottom at step %d: after=%.1f", step, after)
		}
	}
	tt.Advance(time.Second)
	off, total, view := list.v.bar()
	after := max(0, total-view-off)
	if !list.AtEnd() || !list.FollowingEnd() || after > 1 {
		t.Fatalf("did not settle at end: atEnd=%t following=%t after=%.1f", list.AtEnd(), list.FollowingEnd(), after)
	}
}

func TestFollowAnimationDisarmedWhileMeasuringNewRow(t *testing.T) {
	items := NewSignalFunc(intRange(32), nil)
	var list *ListElement[int, int]
	tt := NewTester(func() {
		list = List(items, func(i int) int { return i }, func(i int, _ ListRow) {
			if i == 32 {
				// The new row animates its own height during the follow pass.
				list.FollowAnimation()
			}
			Text(fmt.Sprint("row ", i)).Style(style.Height(24))
		}).Style(style.Width(style.Fill), style.Height(style.Fill)).
			FollowEnd().FollowAnimation(Animation{Duration: 200 * time.Millisecond, Ease: Linear})
	}, 400, 300)
	defer tt.Close()
	tt.Advance(time.Second)
	before, _ := tt.Find("row 31")
	items.Set(intRange(33))
	tt.Frame()
	after, ok := tt.Find("row 32")
	if !ok || !list.FollowingEnd() || math.Abs(float64(after.Y-before.Y)) > .5 {
		t.Fatalf("new row should follow immediately after disarming: before=%v after=%v", before, after)
	}
}

func TestFollowAnimationDrainsExistingLagWhenNil(t *testing.T) {
	anim := Animation{Spring: SpringOptions{Duration: 360 * time.Millisecond}}
	items := NewSignalFunc(intRange(22), nil)
	height := NewSignal(float32(40))
	var list *ListElement[int, int]
	tt := NewTester(func() {
		list = List(items, func(i int) int { return i }, func(i int, _ ListRow) {
			if i == 20 {
				Text("streaming").Style(style.Dynamic(func() style.Attr { return style.Height(style.Length(height.Get())) }))
			} else if i == 21 {
				Box().Style(style.Height(24))
			} else {
				Text(fmt.Sprint("row ", i)).Style(style.Height(40))
			}
		}).Style(style.Width(style.Fill), style.Height(style.Fill)).
			FollowEnd().
			FollowAnimation(anim)
	}, 600, 600)
	tt.Advance(time.Second)

	// Grow the streaming row to create active followLag.
	height.Set(height.Peek() + 96)
	tt.Frame()
	tt.Advance(time.Second / 60)
	before, ok := tt.Find("row 10")
	if !ok {
		t.Fatal("missing anchor row before clearing FollowAnimation")
	}
	// Clear FollowAnimation mid-glide. Existing followLag must drain smoothly rather than snapping in one frame.
	list.FollowAnimation()
	tt.frameAt(tt.now)
	cleared, _ := tt.Find("row 10")
	if jump := math.Abs(float64(cleared.Y - before.Y)); jump > 8 {
		t.Fatalf("clearing FollowAnimation snapped active followLag in one frame: before=%.1f after=%.1f (dY=%.1f)", before.Y, cleared.Y, cleared.Y-before.Y)
	}
	prev := cleared.Y
	for frame := 0; frame < 30; frame++ {
		tt.Frame()
		cur, _ := tt.Find("row 10")
		if step := math.Abs(float64(cur.Y - prev)); step > 16 {
			t.Fatalf("frame %d jumped while draining followLag: prev=%.1f cur=%.1f", frame, prev, cur.Y)
		}
		prev = cur.Y
	}
	tt.Advance(time.Second)
	off, total, view := list.v.bar()
	after := max(0, total-view-off)
	if !list.AtEnd() || !list.FollowingEnd() || after > 1 {
		t.Fatalf("followLag did not settle at end: atEnd=%t following=%t after=%.1f", list.AtEnd(), list.FollowingEnd(), after)
	}
}
