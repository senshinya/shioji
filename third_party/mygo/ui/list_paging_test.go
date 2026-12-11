package ui

import (
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
)

func TestListContentAnchorKeepsWheelInertiaAcrossAPrepend(t *testing.T) {
	type rowItem struct {
		key  string
		edge bool
	}
	makeItems := func(first, count int) []rowItem {
		out := make([]rowItem, count)
		out[0] = rowItem{key: "edge", edge: true}
		for i := 1; i < count; i++ {
			out[i] = rowItem{key: fmt.Sprint("row-", first+i-1)}
		}
		return out
	}
	items := NewSignalFunc(makeItems(100, 41), nil)
	tt := NewTester(func() {
		List(items, func(it rowItem) string { return it.key }, func(it rowItem, _ ListRow) {
			if it.edge {
				Column().Style(style.Height(80))
				return
			}
			Text(it.key).Style(style.Height(60))
		}).Style(style.Width(style.Fill), style.Height(style.Fill)).
			SkipAnchor(func(i int) bool { return i == 0 })
	}, 400, 400)
	before, ok := tt.Find("row-100")
	if !ok {
		t.Fatal("missing boundary content")
	}
	items.Set(makeItems(80, 61))
	tt.Frame()
	after, ok := tt.Find("row-100")
	if !ok || math.Abs(float64(after.Y-before.Y)) > 1 {
		t.Fatal("edge spacer anchored the prepend", before, after)
	}
	tt.Wheel(Point{200, 200}, 0, -100, false, 0)
	tt.Advance(30 * time.Millisecond)
	moving, _ := tt.Find("row-100")
	items.Set(makeItems(60, 81))
	tt.frameAt(tt.now) // Same clock instant as the arriving page.
	loaded, ok := tt.Find("row-100")
	if !ok || math.Abs(float64(loaded.Y-moving.Y)) > 1 {
		t.Fatal("page arrival moved the current reading row", moving, loaded)
	}
	tt.Advance(30 * time.Millisecond)
	continued, _ := tt.Find("row-100")
	if continued.Y <= loaded.Y+1 {
		t.Fatal("page arrival stopped wheel inertia", loaded, continued)
	}
}
