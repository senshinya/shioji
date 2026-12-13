package ui

import (
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
)

func intRange(n int) []int {
	out := make([]int, n)
	for i := range out {
		out[i] = i
	}
	return out
}

func TestListEndOverlayUsesCurrentLayoutBeforePainting(t *testing.T) {
	items := NewSignalFunc(intRange(1000), nil)
	height := NewSignal(float32(130))
	painted, built := 0, 0
	var list *ListElement[int, int]
	tt := NewTester(func() {
		list = List(items, func(i int) int { return i }, func(i int, _ ListRow) {
			built++
			Text(fmt.Sprint(i)).Style(style.Height(20)).DrawOver(func(_ *Painter, r Rect) {
				if i == 999 {
					painted++
					h := height.Peek()
					if math.Abs(float64(r.Y+r.H+h-300)) > .5 {
						t.Error("painted the end with another layout's overlay height", r, h)
					}
				}
			})
		}).Style(style.Width(style.Fill), style.Height(style.Fill)).FollowEnd()
		dock := Column().Style(
			style.Position(style.Absolute), style.Left(0), style.Right(0), style.Bottom(0),
			style.Dynamic(func() style.Attr { return style.Height(style.Length(height.Get())) }),
		)
		list.EndOverlay(dock)
	}, 400, 300)
	for _, next := range []float32{30, 170, 60} {
		built = 0
		height.Set(next)
		tt.Frame()
		last, ok := tt.Find("999")
		if !ok || math.Abs(float64(last.Y+last.H+next-300)) > .5 {
			t.Fatalf("end row did not match current overlay height: last=%v height=%v", last, next)
		}
		if !list.AtEnd() || built > 30 {
			t.Fatal("overlay measurement lost the end or virtualized rows", list.AtEnd(), built)
		}
	}
	// Removing the overlay must not leave an animation inset on the list.
	height.Set(0)
	list.FollowAnimation(Animation{Duration: 200 * time.Millisecond, Ease: Linear})
	tt.Frame()
	tt.Advance(time.Second)
	if painted < 1 {
		t.Fatal("did not inspect the painted frame", painted)
	}
}

func TestListEndOverlayRemovalAndEmptyContent(t *testing.T) {
	items := NewSignalFunc(intRange(40), nil)
	show := NewSignal(true)
	var list *ListElement[int, int]
	tt := NewTester(func() {
		list = List(items, func(i int) int { return i }, func(i int, _ ListRow) {
			Text(fmt.Sprint(i)).Style(style.Height(20))
		}).Style(style.Width(style.Fill), style.Height(style.Fill)).
			FollowEnd().
			FollowAnimation(Animation{Duration: 200 * time.Millisecond, Ease: Linear})
		Show(show, func() {
			dock := Column().Style(style.Position(style.Absolute), style.Left(0), style.Right(0), style.Bottom(0), style.Height(100))
			list.EndOverlay(dock)
		})
	}, 400, 300)
	tt.Advance(time.Second)
	show.Set(false)
	tt.Frame()
	last, _ := tt.Find("39")
	if math.Abs(float64(last.Y+last.H)-300) > .5 {
		t.Fatal("removing overlay retained its inset or animated the released space", last)
	}
	show.Set(true)
	items.Set(nil)
	tt.Resize(400, 60)
	if list.ContentHeight() != 100 {
		t.Fatal("empty list omitted the measured overlay reserve", list.ContentHeight())
	}
}

func TestListEndOverlayAndContentRetainIndependentMotion(t *testing.T) {
	items := NewSignalFunc(intRange(32), nil)
	inset := NewSignal(float32(100))
	rowHeight := NewSignal(float32(20))
	var list *ListElement[int, int]
	tt := NewTester(func() {
		list = List(items, func(i int) int { return i }, func(i int, _ ListRow) {
			el := Text(fmt.Sprint("row ", i))
			if i == 31 {
				el.Style(style.Dynamic(func() style.Attr { return style.Height(style.Length(rowHeight.Get())) }))
			} else {
				el.Style(style.Height(20))
			}
		}).Style(style.Width(style.Fill), style.Height(style.Fill)).
			FollowEnd().
			FollowAnimation(Animation{Duration: 200 * time.Millisecond, Ease: Linear})
		dock := Column().Style(
			style.Position(style.Absolute), style.Left(0), style.Right(0), style.Bottom(0),
			style.Dynamic(func() style.Attr { return style.Height(style.Length(inset.Get())) }),
		)
		list.EndOverlay(dock)
	}, 400, 300)
	tt.Advance(time.Second)
	before, _ := tt.Find("row 30")
	inset.Set(130)
	rowHeight.Set(60)
	tt.Frame()
	first, _ := tt.Find("row 30")
	tt.Advance(100 * time.Millisecond)
	middle, _ := tt.Find("row 30")
	tt.Advance(time.Second)
	end, _ := tt.Find("row 30")
	if math.Abs(float64(before.Y-first.Y)-30) > .5 || middle.Y >= first.Y || middle.Y <= end.Y || math.Abs(float64(before.Y-end.Y)-70) > .5 {
		t.Fatal("overlay growth and live content did not keep independent motion", before, first, middle, end)
	}
	tt.Scroll(Point{200, 100}, 0, -140)
	tt.Frame()
	reading, ok := tt.Find("row 25")
	if !ok || list.FollowingEnd() {
		t.Fatal("fixture did not enter reading mode")
	}
	inset.Set(40)
	tt.Frame()
	tt.Advance(time.Second)
	after, _ := tt.Find("row 25")
	if math.Abs(float64(after.Y-reading.Y)) > .5 || list.FollowingEnd() {
		t.Fatal("overlay resizing moved the history reader", reading, after)
	}
}

func TestAnimatedListEndAimsPastReleasingOverlay(t *testing.T) {
	const duration = 480 * time.Millisecond
	items := NewSignalFunc(intRange(40), nil)
	inset := NewSignal(float64(100))
	release := NewSignal(float64(0))
	var list *ListElement[int, int]
	var started time.Time
	tt := NewTester(func() {
		list = List(items, func(i int) int { return i }, func(i int, _ ListRow) {
			Text(fmt.Sprint(i)).Style(style.Height(20))
		}).Style(style.Width(style.Fill), style.Height(style.Fill)).
			FollowEnd().
			EndOverlayRelease(release)
		dock := Column().Style(
			style.Position(style.Absolute), style.Left(0), style.Right(0), style.Bottom(0),
			style.Dynamic(func() style.Attr { return style.Height(style.Length(inset.Get())) }),
		)
		list.EndOverlay(dock)
	}, 400, 300)
	before, _ := tt.Find("39")
	started = tt.now
	items.Set(intRange(48))
	inset.Set(100)
	release.Set(100)
	list.ScrollToEnd(Animation{Duration: duration, Ease: Linear})
	tt.Frame()
	first, _ := tt.Find("39")

	// Simulate the releasing dock shrinking linearly over duration.
	step := func(dt time.Duration) {
		target := tt.now.Add(dt)
		for tt.now.Before(target) {
			next := minTime(tt.now.Add(refresh), target)
			p := min(1, float64(next.Sub(started))/float64(duration))
			rem := 100 * (1 - p)
			inset.Set(rem)
			release.Set(rem)
			tt.frameAt(next)
		}
	}
	step(duration/2 + time.Millisecond)
	middle, _ := tt.Find("39")
	step(duration/2 + 20*time.Millisecond)
	last, _ := tt.Find("39")
	if math.Abs(float64(first.Y-before.Y)) > .5 || math.Abs(float64(middle.Y-(before.Y-30))) > 5 ||
		math.Abs(float64(last.Y-(before.Y-60))) > .5 || !list.AtEnd() {
		t.Fatalf("animated end should use the released inset on its original timeline: %v -> %v -> %v -> %v", before, first, middle, last)
	}
}

func TestListEndOverlayAndFollowEndRespectBottomSafeArea(t *testing.T) {
	items := NewSignalFunc(intRange(40), nil)
	dockH := NewSignal(float32(80))
	var list *ListElement[int, int]
	tt := NewTester(func() {
		Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			dock := ScrollView().Style(
				style.Position(style.Absolute), style.Left(0), style.Right(0), style.Bottom(0),
				style.Dynamic(func() style.Attr { return style.Height(style.Px(dockH.Get())) }),
			)
			list = List(items, func(i int) int { return i }, func(i int, _ ListRow) {
				Text(fmt.Sprintf("row-%d", i)).Style(style.Height(24))
			}).Style(style.Width(style.Fill), style.Grow(1), style.Basis(0), style.MinHeight(0)).
				FollowEnd().
				EndOverlay(dock)
		})
	}, 390, 844)

	// Home indicator bottom inset = 34pt.
	tt.SetInsets(100, 0, 34, 0)
	tt.Frame()
	base, ok := tt.Find("row-39")
	if !ok {
		t.Fatal("missing last row")
	}
	wantBottom := float32(844 - 34 - 80)
	if math.Abs(float64(base.Y+base.H-wantBottom)) > 1 {
		t.Fatalf("after arrange with bottom inset=34: row bottom=%.1f want=%.1f", base.Y+base.H, wantBottom)
	}

	// Trigger a dirtyWindow pass without root re-arrange (e.g. dock grows by 20pt).
	dockH.Set(100)
	tt.Frame()
	afterDock, ok := tt.Find("row-39")
	if !ok {
		t.Fatal("missing last row after dock resize")
	}
	wantAfterDock := float32(844 - 34 - 100)
	if math.Abs(float64(afterDock.Y+afterDock.H-wantAfterDock)) > 1 {
		t.Fatalf("after dirtyWindow with bottom inset=34: row bottom=%.1f want=%.1f", afterDock.Y+afterDock.H, wantAfterDock)
	}

	// Raise keyboard (bottom inset 34 -> 336) and trigger another dirtyWindow pass.
	tt.SetInsets(100, 0, 336, 0)
	tt.Frame()
	dockH.Set(120)
	tt.Frame()
	afterKB, ok := tt.Find("row-39")
	if !ok {
		t.Fatal("missing last row with keyboard open")
	}
	wantKB := float32(844 - 336 - 120)
	if math.Abs(float64(afterKB.Y+afterKB.H-wantKB)) > 1 {
		t.Fatalf("with keyboard open (inset=336, dock=120): row bottom=%.1f want=%.1f", afterKB.Y+afterKB.H, wantKB)
	}

	// Dismiss keyboard (336 -> 34): last row returns cleanly above dock.
	tt.SetInsets(100, 0, 34, 0)
	dockH.Set(80)
	tt.Frame()
	restored, ok := tt.Find("row-39")
	if !ok {
		t.Fatal("missing last row after keyboard dismiss")
	}
	if math.Abs(float64(restored.Y+restored.H-wantBottom)) > 1 || !list.AtEnd() || !list.FollowingEnd() {
		t.Fatalf("after keyboard dismiss: row bottom=%.1f want=%.1f atEnd=%v following=%v",
			restored.Y+restored.H, wantBottom, list.AtEnd(), list.FollowingEnd())
	}
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}
