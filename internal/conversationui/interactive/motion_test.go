package interactive

import (
	"math"
	"testing"
	"time"
)

func TestContinuousMotionOnBurstAndReversal(t *testing.T) {
	now := time.Unix(500, 0)
	var g glide
	g.aim(now, 1, 160*time.Millisecond, false)
	mid := now.Add(63 * time.Millisecond)
	x, v := g.sample(mid)
	if x <= 0 || x >= 1 || v <= 0 {
		t.Fatal("no intermediate frames", x, v)
	}
	g.aim(mid, 4, 190*time.Millisecond, false)
	if y, w := g.sample(mid); x != y || v != w {
		t.Fatal("restart lost position or speed", y, w)
	}
	last := x
	for ms := 1; ms <= 88; ms++ {
		y, _ := g.sample(mid.Add(time.Duration(ms) * time.Millisecond))
		if y < last || y > 4 {
			t.Fatal("burst overshot", y)
		}
		last = y
	}
	at := mid.Add(88 * time.Millisecond)
	g.aim(at, .25, 160*time.Millisecond, false)
	if y, _ := g.sample(at); y != last {
		t.Fatal("reversal jumped")
	}
	for ms := 1; ms <= 180; ms++ {
		y, _ := g.sample(at.Add(time.Duration(ms) * time.Millisecond))
		if y > last || y < .25 {
			t.Fatal("reversal overshot", y)
		}
		last = y
	}
	if last != .25 || g.moving(at.Add(time.Second)) {
		t.Fatal("paint loop never settled")
	}
}
func TestTraceMotionScaleHistoryAndReducedMotion(t *testing.T) {
	var m traceMotion
	now := time.Unix(42, 0)
	pts := [][2]float64{{100, 80}, {150, 104}, {200, 157}}
	m.retarget(pts[:1], now, false)
	m.retarget(pts, now, false)
	if m.y[0][0].from != 1 || m.y[0][0].to != .5 {
		t.Fatal("scale snapped")
	}
	last := 0.
	for i := 1; i <= 20; i++ {
		t1 := now.Add(time.Duration(i) * 16 * time.Millisecond)
		m.retarget(pts, t1, false)
		x, _ := m.head.sample(t1)
		if x < last || x > 2 || math.Abs(x-last) > .3 {
			t.Fatal("discontinuous trace", last, x)
		}
		last = x
	}
	if last != 2 {
		t.Fatal("last point missing")
	}
	m.retarget(pts[:1], now, true)
	m.retarget(pts, now, true)
	if x, _ := m.head.sample(now); x != 2 || m.head.moving(now) || m.y[0][0].moving(now) {
		t.Fatal("history or reduced motion animated")
	}
}

func TestBarMotionArrivalRetargetAndReducedMotion(t *testing.T) {
	now := time.Unix(42, 0)
	var m barMotion
	data := [][]float64{{60, 30}, {24, 12}, {24, 24}}
	m.retarget(data, now, false)
	for i, row := range m.rows {
		for _, bar := range row {
			if y, _ := bar.sample(now); y != 0 {
				t.Fatal("new bar appeared fully drawn", i, y)
			}
		}
	}
	mid := now.Add(100 * time.Millisecond)
	first, _ := m.rows[0][0].sample(mid)
	last, _ := m.rows[2][0].sample(mid)
	if first <= 0 || first >= 1 || last != 0 {
		t.Fatal("no stagger", first, last)
	}
	m.retarget(data, mid, false)
	if m.rows[0][0].at != now {
		t.Fatal("unrelated delta restarted entrance")
	}
	changed := [][]float64{{60, 20}, {24, 8}, {-10, 120}}
	m.retarget(changed, mid, false)
	if y, _ := m.rows[0][0].sample(mid); y != first {
		t.Fatal("new scale jumped", y, first)
	}
	end := mid.Add(time.Second)
	if y, _ := m.rows[2][0].sample(end); y != 0 || m.zero.to != 10./130 || m.rows[2][1].to != 1 {
		t.Fatal("negative range", m)
	}
	m.retarget(data, mid, true)
	if y, _ := m.rows[0][0].sample(mid); y != 1 || m.rows[2][1].moving(mid) || m.zero.moving(mid) {
		t.Fatal("reduced motion", m)
	}
}
