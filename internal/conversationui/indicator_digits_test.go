package conversationui

import (
	"slices"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestIndicatorDigitsMatchWithinEachField(t *testing.T) {
	for _, c := range []struct {
		from, to string
		want     []int
	}{
		{"12 次工具调用", "13 次工具调用", []int{0, -1, 2, 3, 4, 5, 6, 7}},
		{"9 次工具调用", "10 次工具调用", []int{-1, -1, 1, 2, 3, 4, 5, 6}},
		{"59 秒", "1 分 0 秒", []int{-1, -1, -1, -1, -1, 2, 3}},
		{"1 分 9 秒", "1 分 10 秒", []int{0, 1, 2, 3, -1, -1, 5, 6}},
		{"1 分 59 秒", "2 分 0 秒", []int{-1, 1, 2, 3, -1, 6, 7}},
	} {
		if got := numberMatches(c.from, c.to); !slices.Equal(got, c.want) {
			t.Errorf("%q → %q: %v, want %v", c.from, c.to, got, c.want)
		}
	}
}

func TestIndicatorCountContinuesAcrossRowRemount(t *testing.T) {
	now := time.Unix(500, 0)
	var count IndicatorCount
	count.Observe("9 次工具调用", now)
	if count.moving(now) {
		t.Fatal("first mount rolled")
	}
	count.Observe("10 次工具调用", now)
	count.Observe("10 次工具调用", now.Add(indicatorRollDuration/2))
	if !count.moving(now.Add(indicatorRollDuration/2)) || count.moving(now.Add(indicatorRollDuration)) {
		t.Fatal("remount interrupted or replayed the roll")
	}
	count.Observe("14 次工具调用", now.Add(indicatorRollDuration))
	if count.previous != "10 次工具调用" {
		t.Fatalf("burst rolled from %q", count.previous)
	}
}

func TestIndicatorClockRollsOnlyChangedDigits(t *testing.T) {
	now := time.Unix(500, 0)
	for _, reduce := range []bool{false, true} {
		var rising, falling, stationary bool
		var baseline float32
		var clock ui.Element
		tester := ui.NewTesterWith(func() {
			clock, _ = IndicatorClock(now.Add(-12500*time.Millisecond), nil, IndicatorNumberStyle{
				Font: ui.Font{Size: 12}, Metrics: IndicatorMetrics{Ascent: 10, Descent: 3, LineHeight: 20}, Ink: s.Hex("#555555"),
				Paint: func(p *ui.Painter, gs []ui.Glyph, x, y float32, ink s.Color) {
					if p.Now().Before(now.Add(500 * time.Millisecond)) {
						baseline = y
						return
					}
					for _, g := range gs {
						if g.Cluster != 1 && y != baseline {
							t.Errorf("unchanged cluster %d moved %g", g.Cluster, y-baseline)
						}
						if g.Cluster == 1 {
							rising = rising || y < baseline
							falling = falling || y > baseline
							stationary = stationary || y == baseline
						}
					}
				},
			})
		}, 200, 32, ui.TesterOptions{Now: now, ReduceMotion: reduce})
		w := clock.LayoutBounds().W
		tester.Advance(600 * time.Millisecond)
		if rising == reduce || falling == reduce || (reduce && !stationary) {
			t.Errorf("reduce=%v: digit above/below/baseline %v/%v/%v", reduce, rising, falling, stationary)
		}
		if clock.LayoutBounds().W != w {
			t.Error("same-width tick changed layout")
		}
		if !reduce {
			stationary = false
		}
		tester.Advance(250 * time.Millisecond)
		if !stationary || tester.FrameRequested() {
			t.Error("clock didn't settle")
		}
		assertTesterClean(t, tester)
		tester.Close()
	}
}

func TestIndicatorMinuteRollKeepsSpaceBeforeSecondsUnit(t *testing.T) {
	now := time.Unix(500, 0)
	var incomingRight, unitLeft float32
	var frames int
	tester := ui.NewTesterWith(func() {
		IndicatorClock(now.Add(-59500*time.Millisecond), nil, IndicatorNumberStyle{
			Font: ui.Font{Size: 12}, Metrics: IndicatorMetrics{Ascent: 10, Descent: 3, LineHeight: 20}, Ink: s.Hex("#555555"),
			Paint: func(p *ui.Painter, gs []ui.Glyph, x, y float32, ink s.Color) {
				for _, g := range gs {
					// "1 分 0 秒": the incoming zero and retained unit have
					// different vertical offsets but share the same horizontal gap.
					switch g.Cluster {
					case 4:
						incomingRight = x + g.X + g.Advance
					case 6:
						unitLeft = x + g.X
						if incomingRight > 0 && unitLeft <= incomingRight {
							t.Errorf("incoming digit at %g overlaps unit at %g", incomingRight, unitLeft)
						}
						if incomingRight > 0 {
							frames++
						}
					}
				}
			},
		})
	}, 200, 32, ui.TesterOptions{Now: now})
	defer tester.Close()
	tester.Advance(700 * time.Millisecond)
	if frames < 3 {
		t.Fatalf("only %d frames during minute roll", frames)
	}
	assertTesterClean(t, tester)
}
