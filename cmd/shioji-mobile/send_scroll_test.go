//go:build ios || android

package main

import (
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestSendBubbleRemountKeepsPositionAndLandingTime(t *testing.T) {
	var send mobileSendScroll
	send.begin("message", "epoch", ui.Rect{X: 20, Y: 600, W: 280, H: 44}, false, false)
	const id = "input:message"
	var mount *ui.Signal[int]
	var bubble ui.Element
	tester := ui.NewTester(func() {
		mount = ui.NewSignal(0)
		ui.Dynamic(func() {
			stage := mount.Get()
			send.advance(ui.Element{})
			bubble = ui.Column().Key(stage).Style(style.Width(120), style.Height(40), style.Background(style.Hex("#aaaaaa")))
			if send.bubbleActive(id) {
				send.bubble(bubble, id)
			}
		})
	}, 390, 720)
	tester.Frame()
	// The worker can replace the row more than once, including just after landing.
	for frame := 1; frame <= 32; frame++ {
		tester.Frame()
		if frame == 12 || frame == 21 || frame == 31 {
			before := bubble.Bounds().Y
			if frame == 12 && (before <= 0 || before >= send.source.Y) {
				t.Fatalf("expected the bubble in flight, y=%.1f", before)
			}
			mount.Set(frame)
			tester.Render()
			if y := bubble.Bounds().Y; y > before+1 {
				t.Errorf("frame %d replayed the flight from %.1f to %.1f", frame, before, y)
			}
		}
		if tester.Now().Sub(send.flightStart) >= 480*time.Millisecond && bubble.Bounds().Y > 1 {
			t.Fatalf("bubble missed its original landing time, y=%.1f", bubble.Bounds().Y)
		}
	}
}
