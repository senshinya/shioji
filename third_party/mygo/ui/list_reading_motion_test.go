package ui

import (
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
)

func TestReadingScrollStartsAtTheCurrentOffsetAndKeepsRowsVirtual(t *testing.T) {
	items := NewSignalFunc(intRange(100), nil)
	built := 0
	var list *ListElement[int, int]
	tt := NewTester(func() {
		list = List(items, func(i int) int { return i }, func(i int, _ ListRow) {
			built++
			Column().Style(style.Height(40))
		}).Style(style.Width(style.Fill), style.Height(style.Fill)).FollowEnd()
	}, 400, 400)
	before := list.v.wroteY
	if before < 3000 {
		t.Fatal("fixture did not start at the end", before)
	}
	built = 0
	list.ScrollToRow(10, 80, Animation{Duration: 300 * time.Millisecond, Ease: Linear})
	tt.Frame()
	if math.Abs(list.v.wroteY-before) > 1 {
		t.Fatal("reading scroll jumped before the animation", before, list.v.wroteY)
	}
	tt.Advance(100 * time.Millisecond)
	if list.v.wroteY >= before || list.v.wroteY <= 320 || len(list.v.rows) > 30 {
		t.Fatal("reading scroll did not interpolate virtual rows", before, list.v.wroteY, len(list.v.rows))
	}
	middle := list.v.wroteY
	list.ScrollToRow(95, 80, Animation{Duration: 300 * time.Millisecond, Ease: Linear})
	tt.Frame()
	if math.Abs(list.v.wroteY-middle) > 1 {
		t.Fatal("retargeting a reading scroll jumped", middle, list.v.wroteY)
	}
	built = 0
	tt.Advance(400 * time.Millisecond)
	if math.Abs(list.v.wroteY-3720) > 1 || list.FollowingEnd() || len(list.v.rows) > 30 {
		t.Fatal("reading scroll did not finish at its stable target", list.v.wroteY, len(list.v.rows))
	}
}

func TestAnimatedScrollToEndKeepsItsPlaceAndFollowsNewRows(t *testing.T) {
	items := NewSignalFunc(intRange(1000), nil)
	var list *ListElement[int, int]
	tt := NewTester(func() {
		list = List(items, func(i int) int { return i }, func(i int, _ ListRow) {
			Column().Style(style.Height(40))
		}).Style(style.Width(style.Fill), style.Height(style.Fill)).FollowEnd()
	}, 400, 400)
	list.ScrollTo(10, style.Start)
	tt.Frame()
	before := list.v.wroteY
	list.ScrollToEnd(Animation{Duration: 300 * time.Millisecond, Ease: Linear})
	if !list.FollowingEnd() {
		t.Fatal("pending end scroll is incorrectly reported as history reading")
	}
	tt.Frame()
	if math.Abs(list.v.wroteY-before) > 1 {
		t.Fatal("animated end scroll jumps before its first frame", before, list.v.wroteY)
	}
	tt.Advance(100 * time.Millisecond)
	if !list.FollowingEnd() {
		t.Fatal("animated end scroll is incorrectly reported as history reading")
	}
	if list.v.wroteY <= before || list.AtEnd() || len(list.v.rows) > 35 {
		t.Fatal("end scroll does not interpolate virtual rows", list.v.wroteY, len(list.v.rows))
	}
	middle := list.v.wroteY
	items.Set(intRange(1003))
	tt.frameAt(tt.now)
	if math.Abs(list.v.wroteY-middle) > 1 {
		t.Fatal("new rows jump an end scroll already on its way", middle, list.v.wroteY)
	}
	tt.Advance(400 * time.Millisecond)
	if !list.AtEnd() || !list.FollowingEnd() || len(list.v.rows) > 35 {
		t.Fatal("end scroll did not hand back to following", list.v.wroteY, len(list.v.rows))
	}
	items.Set(intRange(1004))
	tt.Frame()
	if !list.AtEnd() || !list.FollowingEnd() {
		t.Fatal("settled end scroll does not follow subsequent output")
	}
}

func TestReaderInterruptsAnimatedEndFollowing(t *testing.T) {
	items := NewSignalFunc(intRange(100), nil)
	var list *ListElement[int, int]
	tt := NewTester(func() {
		list = List(items, func(i int) int { return i }, func(i int, _ ListRow) {
			Column().Style(style.Height(40))
		}).Style(style.Width(style.Fill), style.Height(style.Fill)).FollowEnd()
	}, 400, 400)
	list.ScrollTo(10, style.Start)
	tt.Frame()
	list.ScrollToEnd(Animation{Duration: 300 * time.Millisecond, Ease: Linear})
	tt.Advance(100 * time.Millisecond)
	if !list.FollowingEnd() {
		t.Fatal("animated end scroll did not resume following")
	}
	tt.Scroll(Point{200, 200}, 0, -120)
	tt.Frame()
	y := list.v.wroteY
	tt.Advance(time.Second)
	if list.FollowingEnd() || math.Abs(list.v.wroteY-y) > 1 {
		t.Fatal("reader scroll did not interrupt animated end following", y, list.v.wroteY)
	}
}

func TestAnimatedEndFollowsNewRowsAfterListRemount(t *testing.T) {
	items := NewSignalFunc(intRange(60), nil)
	mount := NewSignal("first")
	var list *ListElement[int, int]
	tt := NewTester(func() {
		Dynamic(func() {
			_ = mount.Get()
			list = List(items, func(i int) int { return i }, func(i int, _ ListRow) {
				Text(fmt.Sprint("message ", i)).Style(style.Height(40))
			}).Style(style.Width(style.Fill), style.Height(style.Fill)).FollowEnd()
		})
	}, 400, 400)
	off, _, _ := list.v.bar()
	if off == 0 || !list.AtEnd() {
		t.Fatal("fixture did not start at the bottom of a long reply")
	}

	mount.Set("conversation")
	items.Set(intRange(61))
	tt.Frame()
	list.ScrollToEnd(Animation{Duration: 300 * time.Millisecond, Ease: Linear})
	tt.Frame()
	tt.Advance(time.Second)
	followUp, visible := tt.Find("message 60")
	if !visible || followUp.Y+followUp.H > 400.5 || !list.AtEnd() || !list.FollowingEnd() {
		t.Fatalf("follow-up after remount: bounds=%+v visible=%t atEnd=%t following=%t",
			followUp, visible, list.AtEnd(), list.FollowingEnd())
	}
}

func TestAnimatedEndScrollKeepsVisibleRowsWhenPrefixEstimatesChange(t *testing.T) {
	for _, atEnd := range []bool{false, true} {
		t.Run(fmt.Sprint(atEnd), func(t *testing.T) {
			items := NewSignalFunc(intRange(1000), nil)
			var list *ListElement[int, int]
			tt := NewTester(func() {
				list = List(items, func(i int) int { return i }, func(i int, _ ListRow) {
					height := float32(24 + i%5*7)
					if i == 1000 {
						height = 180
					}
					Text(fmt.Sprint("row-", i)).Style(style.Height(style.Length(height)))
				}).Style(style.Width(style.Fill), style.Height(style.Fill)).FollowEnd()
			}, 400, 400)
			marker := "row-999"
			if !atEnd {
				list.ScrollTo(15, style.Start)
				tt.Frame()
				marker = "row-15"
			}
			tt.Advance(time.Second)
			before, ok := tt.Find(marker)
			if !ok {
				t.Fatal("missing initial marker")
			}
			items.Set(intRange(1001))
			list.ScrollToEnd(Animation{Duration: 300 * time.Millisecond, Ease: Linear})
			tt.Frame()
			first, ok := tt.Find(marker)
			if !ok || math.Abs(float64(first.Y-before.Y)) > 1 {
				t.Fatal("new estimates moved the viewport before scrolling began", before, first, ok)
			}
			tt.Advance(400 * time.Millisecond)
			if !list.AtEnd() || !list.FollowingEnd() {
				t.Fatal("end glide did not settle")
			}
		})
	}
}

func TestAnimatedScrollToEndSettlesOnDeadlineDuringContinuousFastGrowth(t *testing.T) {
	items := NewSignalFunc(intRange(40), nil)
	tailH := NewSignal(float32(40))
	var list *ListElement[int, int]
	tt := NewTester(func() {
		list = List(items, func(i int) int { return i }, func(i int, _ ListRow) {
			el := Text(fmt.Sprint("row-", i))
			if i == 38 {
				el.Style(style.Dynamic(func() style.Attr { return style.Height(style.Length(tailH.Get())) }))
			} else {
				el.Style(style.Height(40))
			}
		}).Style(style.Width(style.Fill), style.Height(style.Fill)).FollowEnd()
	}, 400, 400)
	list.ScrollTo(10, style.Start)
	tt.Frame()
	list.ScrollToEnd(Animation{Duration: 320 * time.Millisecond, Ease: CubicBezier(.4, 0, .2, 1)})
	tt.Frame()
	// Continuously grow the tail every 16ms for 600ms (well past the 320ms deadline).
	for step := 0; step < 38; step++ {
		tailH.Set(tailH.Peek() + 60)
		tt.Frame()
		tt.Advance(16 * time.Millisecond)
	}
	off, total, view := list.v.bar()
	after := max(0, total-view-off)
	if !list.AtEnd() || !list.FollowingEnd() || after > 1 {
		t.Fatalf("continuous fast growth trapped ScrollToEnd behind the bottom: atEnd=%t following=%t after=%.1f", list.AtEnd(), list.FollowingEnd(), after)
	}
}

func TestDownwardScrollDuringAnimatedEndGlideKeepsFollowing(t *testing.T) {
	items := NewSignalFunc(intRange(100), nil)
	var list *ListElement[int, int]
	tt := NewTester(func() {
		list = List(items, func(i int) int { return i }, func(i int, _ ListRow) {
			Column().Style(style.Height(40))
		}).Style(style.Width(style.Fill), style.Height(style.Fill)).FollowEnd()
	}, 400, 400)
	list.ScrollTo(10, style.Start)
	tt.Frame()
	list.ScrollToEnd(Animation{Duration: 320 * time.Millisecond, Ease: Linear})
	tt.Advance(80 * time.Millisecond)
	before := list.v.wroteY
	tt.Scroll(Point{200, 200}, 0, 120)
	tt.Frame()
	if !list.FollowingEnd() || list.v.wroteY < before {
		t.Fatalf("downward scroll toward the end cancelled following or rewound: following=%t before=%.1f after=%.1f", list.FollowingEnd(), before, list.v.wroteY)
	}
	tt.Advance(400 * time.Millisecond)
	if !list.AtEnd() || !list.FollowingEnd() {
		t.Fatalf("animated end glide did not settle after downward scroll: atEnd=%t following=%t", list.AtEnd(), list.FollowingEnd())
	}
}

func TestEndGlideIgnoresChangesInUnmeasuredPrefix(t *testing.T) {
	items := NewSignalFunc(intRange(1000), nil)
	footer := NewSignal(float32(0))
	var list *ListElement[int, int]
	tt := NewTester(func() {
		list = List(items, func(i int) int { return i }, func(i int, _ ListRow) {
			switch i {
			case 1000:
				Column().Style(style.Height(100))
				Column().Style(style.Height(func() style.Length { return style.Px(footer.Get()) }))
			case 1001:
				Column().Style(style.Height(0))
			default:
				Text(fmt.Sprint("row-", i)).Style(style.Height(40))
			}
		}).Style(style.Width(style.Fill), style.Height(style.Fill)).FollowEnd()
	}, 400, 400)
	prev, ok := tt.Find("row-999")
	if !ok {
		t.Fatal("missing initial marker")
	}
	items.Set(intRange(1002))
	list.ScrollToEnd(Animation{Duration: 320 * time.Millisecond, Ease: Linear})
	tt.Frame()
	for i := range 24 {
		footer.Set(float32(min(i+1, 8) * 4))
		tt.Frame()
		cur, ok := tt.Find("row-999")
		if !ok || cur.Y > prev.Y+0.5 || cur.Y < prev.Y-14 {
			t.Fatalf("frame %d: changing footer displaced the visible row: %v -> %v", i, prev, cur)
		}
		prev = cur
	}
	if !list.AtEnd() || math.Abs(float64(prev.Y-228)) > .5 {
		t.Fatalf("incorrect end position: %v", prev)
	}
}
