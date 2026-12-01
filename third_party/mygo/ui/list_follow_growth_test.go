package ui

import (
	"fmt"
	"math"
	"testing"
	"time"
)

func TestFollowAnimationMeasuresGrowthAboveFixedTrailingRows(t *testing.T) {
	s := ListState{FollowEnd: true, FollowAnimation: &Animation{Duration: 200 * time.Millisecond, Ease: Linear}}
	height := float32(20)
	tt := NewTester(func(c *Context) {
		s.Key = func(i int) any { return i }
		List(c, &s, 32, func(i int) {
			switch i {
			case 30:
				Box(c).Height(24)
			case 31:
				Box(c).Height(100)
			default:
				h := float32(20)
				if i == 29 {
					h = height
				}
				Text(c, fmt.Sprint("row ", i)).Height(h)
			}
		}).Fill()
	}, 400, 300)
	tt.Advance(time.Second)
	before, _ := tt.Find("row 28")
	height += 40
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

func TestFollowAnimationDoesNotAnimateHistoryInsertedAboveTheViewport(t *testing.T) {
	s := ListState{FollowEnd: true, FollowAnimation: &Animation{Duration: 200 * time.Millisecond, Ease: Linear}}
	first, count := 0, 60
	tt := NewTester(func(c *Context) {
		s.Key = func(i int) any { return first + i }
		List(c, &s, count, func(i int) { Text(c, fmt.Sprint("row ", first+i)).Height(20) }).Fill()
	}, 400, 300)
	tt.Advance(time.Second)
	before, _ := tt.Find("row 59")
	first, count = -10, 70
	tt.Frame()
	after, _ := tt.Find("row 59")
	tt.Advance(100 * time.Millisecond)
	later, _ := tt.Find("row 59")
	if math.Abs(float64(after.Y-before.Y)) > .5 || math.Abs(float64(later.Y-before.Y)) > .5 {
		t.Fatal("older history animated an unchanged live tail", before, after, later)
	}
}

func TestFollowAnimationKeepsAnimatedDockInsetSynchronous(t *testing.T) {
	s := ListState{FollowEnd: true, FollowAnimation: &Animation{Duration: 200 * time.Millisecond, Ease: Linear}}
	inset := float32(100)
	tt := NewTester(func(c *Context) {
		s.Key = func(i int) any { return i }
		s.FollowInset = inset
		List(c, &s, 32, func(i int) {
			if i == 31 {
				Box(c).Height(inset)
			} else {
				Text(c, fmt.Sprint("row ", i)).Height(20)
			}
		}).Fill()
	}, 400, 300)
	tt.Advance(time.Second)
	before, _ := tt.Find("row 30")
	for i := 0; i < 8; i++ {
		inset += 10
		tt.Frame()
		after, ok := tt.Find("row 30")
		if !ok || math.Abs(float64(after.Y-before.Y)+float64((i+1)*10)) > .5 {
			t.Fatal("dock inset was given a second animation", i, before, after)
		}
		tt.Advance(time.Second / 60)
	}
}

func TestFollowAnimationGlidesContentWhileDockInsetMovesDirectly(t *testing.T) {
	s := ListState{FollowEnd: true, FollowAnimation: &Animation{Duration: 200 * time.Millisecond, Ease: Linear}}
	inset, height := float32(100), float32(20)
	tt := NewTester(func(c *Context) {
		s.Key = func(i int) any { return i }
		s.FollowInset = inset
		List(c, &s, 32, func(i int) {
			if i == 31 {
				Box(c).Height(inset)
			} else if i == 30 {
				Text(c, "growing row").Height(height)
			} else {
				Text(c, fmt.Sprint("row ", i)).Height(20)
			}
		}).Fill()
	}, 400, 300)
	tt.Advance(time.Second)
	before, _ := tt.Find("row 29")
	inset, height = 130, 60
	tt.Frame()
	first, _ := tt.Find("row 29")
	tt.Advance(100 * time.Millisecond)
	middle, _ := tt.Find("row 29")
	tt.Advance(400 * time.Millisecond)
	end, _ := tt.Find("row 29")
	if math.Abs(float64(before.Y-first.Y)-30) > .5 || middle.Y >= first.Y || middle.Y <= end.Y || math.Abs(float64(before.Y-end.Y)-70) > .5 {
		t.Fatal("dock and content growth did not retain independent motion", before, first, middle, end)
	}
}

func TestFollowAnimationBoundsLagDuringRapidLargeOutput(t *testing.T) {
	s := ListState{
		FollowEnd:       true,
		FollowAnimation: &Animation{Spring: SpringOptions{Duration: 240 * time.Millisecond}},
	}
	height := float32(20)
	tt := NewTester(func(c *Context) {
		s.Key = func(i int) any { return i }
		dock := Column(c.Key("dock")).Absolute().Left(0).Right(0).Bottom(0).Height(100)
		s.EndOverlay = dock
		List(c, &s, 22, func(i int) {
			if i == 20 {
				Text(c, "streaming").Height(height)
			} else if i == 21 {
				Box(c).Height(24)
			} else {
				Text(c, fmt.Sprint("row ", i)).Height(40)
			}
		}).Fill()
	}, 600, 600)
	tt.Advance(time.Second)

	for step := 0; step < 40; step++ {
		height += 160
		tt.Frame()
		tt.Advance(16 * time.Millisecond)
		_, after := s.ScrollEdges()
		if !s.FollowingEnd() {
			t.Fatalf("lost FollowingEnd at step %d: after=%.1f", step, after)
		}
		if after > 160 {
			t.Fatalf("follow lag grew too far behind the live bottom at step %d: after=%.1f", step, after)
		}
	}
	tt.Advance(time.Second)
	if _, after := s.ScrollEdges(); !s.AtEnd() || !s.FollowingEnd() || after > 1 {
		t.Fatalf("did not settle at end: atEnd=%t following=%t after=%.1f", s.AtEnd(), s.FollowingEnd(), after)
	}
}

func TestFollowAnimationDrainsExistingLagWhenNil(t *testing.T) {
	anim := Animation{Spring: SpringOptions{Duration: 360 * time.Millisecond}}
	s := ListState{
		FollowEnd:       true,
		FollowAnimation: &anim,
	}
	height := float32(40)
	tt := NewTester(func(c *Context) {
		s.Key = func(i int) any { return i }
		List(c, &s, 22, func(i int) {
			if i == 20 {
				Text(c, "streaming").Height(height)
			} else if i == 21 {
				Box(c).Height(24)
			} else {
				Text(c, fmt.Sprint("row ", i)).Height(40)
			}
		}).Fill()
	}, 600, 600)
	tt.Advance(time.Second)

	// Grow the streaming row to create active followLag.
	height += 96
	tt.Frame()
	tt.Advance(time.Second / 60)
	before, ok := tt.Find("row 10")
	if !ok {
		t.Fatal("missing anchor row before clearing FollowAnimation")
	}
	// Clear FollowAnimation mid-glide (as Shioji does when a reveal or steer hold starts).
	// Existing followLag must drain smoothly rather than snapping in one frame.
	s.FollowAnimation = nil
	tt.Frame()
	cleared, _ := tt.Find("row 10")
	if jump := math.Abs(float64(cleared.Y - before.Y)); jump > 8 {
		t.Fatalf("clearing FollowAnimation snapped active followLag in one frame: before=%.1f after=%.1f (dY=%.1f)", before.Y, cleared.Y, cleared.Y-before.Y)
	}
	prev := cleared.Y
	for frame := 0; frame < 30; frame++ {
		tt.Advance(time.Second / 60)
		cur, _ := tt.Find("row 10")
		if step := math.Abs(float64(cur.Y - prev)); step > 16 {
			t.Fatalf("frame %d jumped while draining followLag: prev=%.1f cur=%.1f", frame, prev, cur.Y)
		}
		prev = cur.Y
	}
	if _, after := s.ScrollEdges(); !s.AtEnd() || !s.FollowingEnd() || after > 1 {
		t.Fatalf("followLag did not settle at end: atEnd=%t following=%t after=%.1f", s.AtEnd(), s.FollowingEnd(), after)
	}
}
