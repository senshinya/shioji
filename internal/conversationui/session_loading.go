package conversationui

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
)

const loadingCurveCycle = 6400 * time.Millisecond

// Rose Curve and Lissajous Drift from Paidax01's Math Curve Loaders:
// https://paidax01.github.io/math-curve-loaders/ . Both trails take 6.4
// seconds per lap. Only the conversation rose pulses and rotates.
type loadingCurve struct {
	point                func(progress, detail float64) (float32, float32)
	particles            int
	trail, pulses, turns float64
	stroke               float32
}

func roseCurvePoint(progress, detail float64) (float32, float32) {
	t := progress * math.Pi * 2
	r := (9.2 + .6*detail) * (.72 + .28*detail) * math.Cos(5*t) * 3.25
	return float32(50 + math.Cos(t)*r), float32(50 + math.Sin(t)*r)
}

func lissajousPoint(progress, detail float64) (float32, float32) {
	t := progress * 2 * math.Pi
	amp := 24 + 6*detail
	return float32(50 + amp*math.Sin(3*t+1.57)), float32(50 + .92*amp*math.Sin(4*t))
}

// PaintSessionLoadingCurve draws the shared Shioji conversation loader.
func PaintSessionLoadingCurve(p *n.Painter, box n.Rect, ink s.Color, elapsed time.Duration, reduced bool) {
	paintLoadingCurve(p, box, ink, elapsed, reduced, loadingCurve{
		point: roseCurvePoint, particles: 78, trail: .32, stroke: 4.5, pulses: 5.4 / 4.6, turns: 5.4 / 28,
	})
}

// PaintArtideckLoadingCurve follows a stationary 3:4 Lissajous figure.
func PaintArtideckLoadingCurve(p *n.Painter, box n.Rect, ink s.Color, elapsed time.Duration, reduced bool) {
	paintLoadingCurve(p, box, ink, elapsed, reduced, loadingCurve{
		point: lissajousPoint, particles: 68, trail: .34, stroke: 4.7,
	})
}

func paintLoadingCurve(p *n.Painter, box n.Rect, ink s.Color, elapsed time.Duration, reduced bool, curve loadingCurve) {
	cycles := max(0, elapsed.Seconds()) / loadingCurveCycle.Seconds()
	progress := math.Mod(cycles, 1)
	detail := .76
	if !reduced && curve.pulses != 0 {
		detail += .24 * math.Sin(cycles*curve.pulses*math.Pi*2+.55)
	}
	var rotation float32
	if !reduced && curve.turns != 0 {
		rotation = float32(-math.Mod(cycles*curve.turns, 1) * 360)
	}
	scale := box.W / 100
	p.Transform(n.Rotation(rotation).Around(box.X+box.W/2, box.Y+box.H/2), func() {
		var path n.Path
		for i := 0; i <= 240; i++ {
			x, y := curve.point(float64(i)/240, detail)
			if i == 0 {
				path.MoveTo(box.X+x*scale, box.Y+y*scale)
			} else {
				path.LineTo(box.X+x*scale, box.Y+y*scale)
			}
		}
		track := float32(.1)
		if reduced {
			track = .45
		}
		p.StrokePath(&path, curve.stroke*scale, ink.Alpha(track))
		if !reduced {
			for i := curve.particles - 1; i >= 0; i-- {
				offset := float64(i) / float64(curve.particles-1)
				x, y := curve.point(math.Mod(progress-offset*curve.trail+1, 1), detail)
				fade := math.Pow(1-offset, .56)
				radius := float32(.9+fade*2.7) * scale
				p.Fill(n.Rect{X: box.X + x*scale - radius, Y: box.Y + y*scale - radius, W: radius * 2, H: radius * 2}, ink.Alpha(float32(.04+fade*.96)), radius)
			}
		}
	})
}

// PaintArtideckInterruptedCurve freezes the loader with a break in its trace.
func PaintArtideckInterruptedCurve(p *n.Painter, box n.Rect, ink s.Color) {
	scale := box.W / 100
	point := func(t float64) (float32, float32) {
		x, y := lissajousPoint(t, 5.0/6)
		return box.X + x*scale, box.Y + y*scale
	}
	var track n.Path
	track.MoveTo(point(.764))
	for i := 1; i <= 240; i++ {
		track.LineTo(point(.764 + .941*float64(i)/240))
	}
	p.StrokePath(&track, 3.6*scale, ink.Alpha(.16))
	dot := func(t float64, r, opacity float32) {
		x, y := point(t)
		r *= scale
		p.Fill(n.Rect{X: x - r, Y: y - r, W: 2 * r, H: 2 * r}, ink.Alpha(opacity), r)
	}
	for i := 0; i <= 168; i++ {
		f := float32(i) / 168
		dot(.541+.164*float64(f), 1.1+1.15*f, .012+f*f*.6)
	}
	dot(.705, 2.55, 1)
	dot(.718, 1.85, .79)
	dot(.73, 1.4, .51)
	dot(.742, 1.1, .31)
}
