package ui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/style"
)

func TestScrollContainerBarsFollowMovementRatherThanHover(t *testing.T) {
	scroll := NewScrollState()
	tt := NewTester(func() {
		Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Hex("#ffffff"))).Children(func() {
			ScrollView().Style(style.Width(style.Fill), style.Height(style.Fill)).TrackScroll(scroll).Children(func() {
				Box().Style(style.Height(1000), style.Width(style.Fill))
			})
		})
	}, 240, 200)
	barInk := func() int {
		ink := 0
		img := tt.Image()
		for y := 5; y < 195; y++ {
			for x := 228; x < 239; x++ {
				if img.RGBAAt(x, y).R < 240 {
					ink++
				}
			}
		}
		return ink
	}
	tt.MoveTo(Point{100, 100})
	tt.Advance(time.Second)
	if ink := barInk(); ink != 0 {
		t.Fatal("hover alone reveals the scrollbar", ink)
	}
	tt.Scroll(Point{100, 100}, 0, 80)
	tt.Frame()
	if ink := barInk(); ink == 0 || scroll.Y() < 1 {
		t.Fatal("actual scrolling does not reveal its thumb", ink, scroll.Y())
	}
	// The thumb fades even if the pointer stays inside the scrollport.
	tt.Advance(2 * time.Second)
	if ink := barInk(); ink != 0 {
		t.Fatal("idle scrollbar remains visible under the pointer", ink)
	}
	tt.MoveTo(Point{260, 100})
	tt.MoveTo(Point{100, 100})
	tt.Frame()
	if ink := barInk(); ink != 0 {
		t.Fatal("re-entering replays a stale scrollbar", ink)
	}
}
