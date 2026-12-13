package ui

import (
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
)

func TestTransformFuncUsesCurrentFrameLayoutBoundsOnFrameZero(t *testing.T) {
	var seenRect Rect
	var paintedY float32
	tester := NewTester(func() {
		Column().Style(style.Width(300), style.Height(300)).Children(func() {
			Box().Key("spacer").Style(style.Width(300), style.Height(120))
			Box().Key("target").Style(style.Width(80), style.Height(20)).TransformFunc(func(r Rect) style.Transform {
				seenRect = r
				return style.Transform{Y: 40 - r.Y}
			}).Draw(func(p *Painter, r Rect) {
				paintedY = r.Y
				p.Fill(r, style.RGB(0, 180, 90), 4)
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

func TestTransitionFromAndLiftTracksMovingDestination(t *testing.T) {
	show := NewSignal(false)
	top := NewSignal(float32(20))
	from := Rect{X: 20, Y: 200, W: 80, H: 30}
	tt := NewTester(func() {
		Column().Style(style.Width(300), style.Height(300), style.Background(style.Hex("#ffffff"))).Children(func() {
			Box().Style(style.Width(300), style.Height(120), style.Overflow(style.Clip)).Children(func() {
				Box().Style(style.Height(top.Get))
				Show(show.Get, func() {
					Box().Label("bubble").Style(
						style.Width(100), style.Height(30),
						style.Background(style.RGB(0, 180, 90)),
						Animate(&Transition{
							Animation: Animation{Duration: 200 * time.Millisecond, Ease: Linear},
							From:      &from,
							Lift:      true,
						}),
					)
				})
			})
		})
	}, 300, 300)

	show.Set(true)
	tt.Frame()
	// At start (k≈0), the lifted bubble paints at from (Y=200..230), OUTSIDE the 120px clip!
	if px := tt.Image().RGBAAt(40, 215); int(px.G) <= int(px.R)+40 {
		t.Fatalf("lifted From bubble did not paint outside clip at start Y=215: %+v", px)
	}
	// Move destination mid-flight and advance halfway.
	top.Set(60)
	tt.Advance(84 * time.Millisecond)
	r, ok := tt.Find("bubble")
	if !ok {
		t.Fatal("bubble not found mid-flight")
	}
	// Destination is Y=60, from is Y=200, at k≈0.5 midpoint is near Y=130 (between 80 and 180).
	if r.Y <= 70 || r.Y >= 190 {
		t.Fatalf("expected bubble mid-flight between 70 and 190, got %+v", r)
	}
	// Finish animation: settles at Y=60 and unlifts.
	tt.Advance(200 * time.Millisecond)
	r, _ = tt.Find("bubble")
	if math.Abs(float64(r.Y-60)) > 1 {
		t.Fatalf("expected bubble settled at Y=60, got %+v", r)
	}
	if px := tt.Image().RGBAAt(40, 75); int(px.G) <= int(px.R)+40 {
		t.Fatalf("settled bubble not painted at Y=75: %+v", px)
	}
}

func TestRelativeFromFollowsScrollWhileMoving(t *testing.T) {
	show := NewSignal(false)
	from := Rect{Y: 20, W: 200, H: 30}
	tt := NewTester(func() {
		ScrollView().Style(style.Width(200), style.Height(200)).Children(func() {
			Box().Style(style.Height(120), style.NoShrink(true))
			Show(show.Get, func() {
				Box().Label("row").Style(style.Width(200), style.Height(30), style.NoShrink(true),
					Animate(&Transition{
						Animation: Animation{Duration: 200 * time.Millisecond, Ease: Linear},
						From:      &from, RelativeFrom: true, Position: true,
					}))
			})
			Box().Style(style.Height(400), style.NoShrink(true))
		})
	}, 200, 200)
	t.Cleanup(tt.Close)
	show.Set(true)
	tt.Frame()
	tt.Advance(64 * time.Millisecond)
	before, ok := tt.Find("row")
	if !ok || before.Y <= 20 || before.Y >= 120 {
		t.Fatalf("expected a moving row, got %v", before)
	}
	tt.Scroll(Point{X: 80, Y: 100}, 0, 40)
	after, _ := tt.Find("row")
	// The linear track advances eight points in 16 ms, while the whole
	// content (including the origin) scrolls up forty.
	if math.Abs(float64(after.Y-before.Y+32)) > 1 {
		t.Fatalf("row failed to follow the scroll: %v -> %v", before, after)
	}
	tt.Advance(time.Second)
	end, _ := tt.Find("row")
	if math.Abs(float64(end.Y-80)) > 1 || tt.Animating() {
		t.Fatalf("row failed to settle at its new location: %v", end)
	}
}
