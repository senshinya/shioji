package ui

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
)

func TestFlexSizingShrinkableSettlesWithoutOscillation(t *testing.T) {
	boxW := NewSignal(float32(360))
	tt := NewTester(func() {
		Row().Style(
			s.Width(func() s.Length { return s.Px(boxW.Get()) }),
			s.Height(30),
			s.Gap(4),
		).Children(func() {
			Box().Label("lead").Style(s.Width(60), s.Height(24), s.NoShrink(true))
			Box().Label("shrink-title").Style(
				s.Height(24),
				s.MinWidth(0),
				s.Shrink(1),
				Animate(&Transition{Animation: Animation{Duration: 160 * time.Millisecond, Ease: EaseOut}, Size: true}),
			).Children(func() {
				Text("A very long shrinkable toolbar title that overflows narrow containers").Style(
					s.SingleLine(true), s.MinWidth(0), s.Shrink(1), s.Ellipsis("…"),
				)
			})
			Box().Label("tail").Style(s.Width(60), s.Height(24), s.NoShrink(true))
		})
	}, 500, 100)
	defer tt.Close()
	tt.Advance(200 * time.Millisecond)

	// Shrink container so "shrink-title" must shrink well below its natural width.
	boxW.Set(220)
	for i := range 25 {
		tt.Frame()
		r, ok := tt.Find("shrink-title")
		if !ok {
			t.Fatalf("frame %d: shrink-title missing", i)
		}
		if i == 24 && r.W > 94 {
			t.Fatalf("expected shrink-title to settle <= 92px inside 220px row, got %.1f", r.W)
		}
	}
	if tt.FrameRequested() {
		t.Fatal("expected shrinking Size-transition flex item to settle with FrameRequested()==false")
	}
}
