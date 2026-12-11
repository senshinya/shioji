package ui

import (
	"math"
	"testing"
)

func TestTransformFuncUsesCurrentFrameLayoutBoundsOnFrameZero(t *testing.T) {
	var seenRect Rect
	var paintedY float32
	tester := NewTester(func(c *Context) {
		Column(c).Size(300, 300).Children(func() {
			Box(c.Key("spacer")).Size(300, 120)
			Box(c.Key("target")).Size(80, 20).TransformFunc(func(r Rect) Transform {
				seenRect = r
				return Translation(0, 40-r.Y)
			}).Draw(func(p *Painter, r Rect) {
				paintedY = r.Y
				p.Fill(r, RGB(0, 180, 90), 4)
			})
		})
	}, 300, 300)

	// On the very first frame (Frame 0), TransformFunc must receive the actual
	// laid-out Y (120) and visually move the element to Y=40 with zero 1-frame lag.
	if math.Abs(float64(seenRect.Y-120)) > 0.5 {
		t.Fatalf("expected Frame 0 laid-out Y=120, got %v", seenRect)
	}
	if paintedY != 120 {
		t.Fatalf("expected un-transformed draw rect Y=120, got %v", paintedY)
	}
	// Verify the green box was rasterized at Y=40..60 (NOT Y=120..140).
	img := tester.Image()
	at40 := img.RGBAAt(20, 50)
	at120 := img.RGBAAt(20, 130)
	if int(at40.G) <= int(at40.R)+40 {
		t.Fatalf("expected green pixel at translated Y=50, got %+v", at40)
	}
	if int(at120.G) > int(at120.R)+40 {
		t.Fatalf("expected no green pixel at untransformed Y=130, got %+v", at120)
	}
}
