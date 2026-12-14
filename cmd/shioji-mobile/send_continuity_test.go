//go:build ios || android

package main

import (
	"math"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestMobileSendReceiptPreservesFlightCurve(t *testing.T) {
	for _, steer := range []bool{false, true} {
		for _, footer := range []bool{false, true} {
			var send mobileSendScroll
			send.begin("op", "epoch", ui.Rect{X: 20, Y: 600, W: 280, H: 44}, steer, false)
			send.afterToolFooter = footer
			var mount *ui.Signal[int]
			var bubble ui.Element
			tt := ui.NewTester(func() {
				mount = ui.NewSignal(-1)
				ui.Dynamic(func() {
					key := mount.Get()
					if key < 0 {
						return
					}
					send.advance(ui.Element{})
					bubble = ui.Column().Key(key).Style(style.Width(120), style.Height(40))
					send.bubble(bubble, "input:op")
				})
			}, 390, 720)
			mount.Set(0)
			tt.Render()
			for frame := range 34 {
				// Receipt and authoritative item may arrive separately.
				if frame == 7 || frame == 12 {
					mount.Set(frame)
				}
				tt.Frame()
				a := send.animation()
				elapsed := min(1, float32(tt.Now().Sub(send.flightStart))/float32(a.Duration))
				want := send.source.Y * (1 - a.Ease(elapsed))
				if y := bubble.Bounds().Y; math.Abs(float64(y-want)) > 1 {
					t.Errorf("steer=%t footer=%t frame %d: y=%.1f, uninterrupted flight y=%.1f", steer, footer, frame, y, want)
					break
				}
			}
			tt.Close()
		}
	}
}
