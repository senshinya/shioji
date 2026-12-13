package ui

import (
	"fmt"
	"testing"
	"time"

	n "github.com/egoist/mygo/ui"
)

func BenchmarkNavigationScroll(b *testing.B) {
	for _, count := range []int{100, 500} {
		b.Run(fmt.Sprint(count), func(b *testing.B) {
			v := New(mygo1BudgetModel(count), nil, "")
			tt := n.NewTester(v.View, 1280, 800)
			b.Cleanup(tt.Close)
			v.Sync()
			tt.Advance(time.Second)
			list, ok := tt.Find("工作区与会话")
			if !ok {
				b.Fatal("missing navigation list")
			}
			point := list.Center()
			tt.Scroll(point, 0, 112)
			if v.navigationScroll.Y() < 100 {
				b.Fatal("not scrolling")
			}
			before := tt.Stats()
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				dy := float32(28.25)
				if i/80%2 == 1 {
					dy = -dy
				}
				tt.Scroll(point, 0, dy)
			}
			b.StopTimer()
			after := tt.Stats()
			b.ReportMetric(float64(after.Made-before.Made)/float64(b.N), "nodes/op")
			b.ReportMetric(float64(after.Painted-before.Painted)/float64(b.N), "painted/op")
		})
	}
}

func TestNavigationScrollReleasesOffscreenRows(t *testing.T) {
	v := New(mygo1BudgetModel(500), nil, "")
	tt := n.NewTester(v.View, 1280, 800)
	t.Cleanup(tt.Close)
	v.Sync()
	tt.Advance(time.Second)
	list, ok := tt.Find("工作区与会话")
	if !ok {
		t.Fatal("missing navigation list")
	}
	for _, dy := range []float32{300, 8000, -100, -8000} {
		tt.Scroll(list.Center(), 0, dy)
		first, last := v.navList.Visible()
		mounted := v.navigationGeometry.mounted
		if len(mounted) == 0 || len(mounted) > last-first+8 {
			t.Fatalf("visible [%d,%d), retained %d navigation rows", first, last, len(mounted))
		}
		for key, el := range mounted {
			if !el.Valid() {
				t.Fatalf("stale navigation row %v", key)
			}
		}
	}
}
