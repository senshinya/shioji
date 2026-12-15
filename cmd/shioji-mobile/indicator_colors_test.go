//go:build ios || android

package main

import (
	"image/color"
	"runtime"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestMobileIndicatorColorsFollowAppearance(t *testing.T) {
	const scale = 2
	var starts [2]time.Time
	tester := ui.NewTesterWith(func() {
		starts[0] = ui.Current().Now().Add(-4 * time.Second)
		starts[1] = starts[0].Add(-time.Second)
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(mobilePalette.canvas), style.Padding(8), style.Gap(12)).Children(func() {
			mobileTranscriptProgress("进行中", &starts[0], starts[0], true, true)
			mobileReplyProgress("正在执行工具", &starts[1], nil, true, starts[1])
		})
	}, 320, 110, ui.TesterOptions{ReduceMotion: true})
	tester.SetScale(scale)
	for _, dark := range []bool{false, true, false} {
		tester.SetDark(dark)
		tester.Advance(400 * time.Millisecond)
		img := tester.Image()
		dots := detectMobileGreenDots2D(img, 0, 320, 0, 110, scale)
		if len(dots) != 2 {
			t.Fatalf("expected two running indicators, got %v", dots)
		}
		wantDot := color.RGBA{0x13, 0x8a, 0x43, 255}
		wantClock := color.RGBA{0x66, 0x66, 0x66, 255}
		if dark {
			wantDot = color.RGBA{0x32, 0xd7, 0x69, 255}
			wantClock = color.RGBA{0xab, 0xab, 0xab, 255}
		}
		for _, dot := range dots {
			if got := img.RGBAAt(int(dot.xCenter*scale), int(dot.yCenter*scale)); got != wantDot {
				t.Errorf("dark=%v dot %v want %v", dark, got, wantDot)
			}
		}
		// Android's standalone Go tests do not have the Activity text renderer.
		if runtime.GOOS == "android" {
			continue
		}
		for _, start := range starts {
			clock, ok := tester.Find("本轮计时，开始于 " + start.Local().Format("15:04:05"))
			if !ok {
				t.Fatal("missing running clock")
			}
			found := false
			for y := int(clock.Y * scale); y < int((clock.Y+clock.H)*scale); y++ {
				for x := int(clock.X * scale); x < int((clock.X+clock.W)*scale); x++ {
					if img.RGBAAt(x, y) == wantClock {
						found = true
						break
					}
				}
			}
			if !found {
				t.Errorf("dark=%v missing clock color %v at %v", dark, wantClock, clock)
			}
		}
	}
}
