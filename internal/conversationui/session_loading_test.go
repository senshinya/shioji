package conversationui

import (
	"bytes"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
)

func TestArtideckLoadingCurveRepeatsWithoutPulsing(t *testing.T) {
	frame := func(elapsed time.Duration) []byte {
		ui := n.NewTester(func() {
			n.Box().Style(s.Width(168), s.Height(168)).Draw(func(p *n.Painter, box n.Rect) {
				PaintArtideckLoadingCurve(p, box, p.Theme().Text, elapsed, false)
			})
		}, 168, 168)
		defer ui.Close()
		ui.Frame()
		return ui.Image().Pix
	}
	start := frame(0)
	if bytes.Equal(start, frame(loadingCurveCycle/4)) {
		t.Fatal("the trail must advance along the curve")
	}
	if !bytes.Equal(start, frame(loadingCurveCycle)) {
		t.Fatal("the same trail position must have the same curve size on every lap")
	}
}
