package interactive

import (
	"math"
	"slices"
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
)

// Motion is a projection for painting only. Never feed interpolated values to
// the evaluator, accessibility tree, hit testing or the action summaries.
type glide struct {
	from, to, speed float64
	at              time.Time
	span            time.Duration
}

func (g glide) sample(now time.Time) (value, velocity float64) {
	elapsed := now.Sub(g.at)
	if elapsed >= g.span || g.span <= 0 {
		return g.to, 0
	}
	d := g.span.Seconds()
	t := max(0, elapsed.Seconds()/d)
	// Cubic Hermite, with zero terminal velocity. The carried initial velocity
	// keeps a burst of new points from repeatedly braking to a stop.
	u := 1 - t
	return g.from + (g.to-g.from)*t*t*(3-2*t) + d*g.speed*t*u*u, 6*t*u*(g.to-g.from)/d + g.speed*u*(1-3*t)
}
func (g *glide) aim(now time.Time, target float64, span time.Duration, instant bool) {
	if instant {
		*g = glide{from: target, to: target}
		return
	}
	if target == g.to {
		return
	}
	val, speed := g.sample(now)
	delta := target - val
	if delta*speed <= 0 {
		speed = 0
	} else {
		speed = math.Copysign(min(math.Abs(speed), 3*math.Abs(delta)/span.Seconds()), speed)
	}
	*g = glide{val, target, speed, now, span}
}
func (g glide) moving(now time.Time) bool { return g.span > 0 && now.Sub(g.at) < g.span }

type traceMotion struct {
	raw  [][2]float64
	y    [][2]glide
	head glide
}

func (m *traceMotion) retarget(points [][2]float64, now time.Time, instant bool) {
	if !instant && slices.Equal(m.raw, points) {
		return
	}
	if len(points) == 0 {
		*m = traceMotion{}
		return
	}
	peak := 0.
	for _, pair := range points {
		peak = max(peak, pair[0], pair[1])
	}
	if peak == 0 {
		peak = 1
	}
	// Normalizing once against the whole target keeps both series on the
	// same scale. A new peak moves existing points continuously.
	if len(points) < len(m.y) {
		m.y = m.y[:len(points)]
		instant = true
	}
	for i, pair := range points {
		fresh := i == len(m.y)
		if fresh {
			m.y = append(m.y, [2]glide{})
		}
		for j, value := range pair {
			m.y[i][j].aim(now, value/peak, 175*time.Millisecond, instant || fresh)
		}
	}
	m.raw = slices.Clone(points)
	next := float64(len(points) - 1)
	pos, _ := m.head.sample(now)
	duration := time.Duration(155+min(155., max(0., next-pos-1)*47)) * time.Millisecond
	m.head.aim(now, next, duration, instant)
}

func (m *traceMotion) paint(p *n.Painter, r n.Rect, ink s.Color, count, selected int) {
	left, top, w, h := r.X+5, r.Y+6, r.W-10, r.H-12
	gridLines(p, r, ink)
	if len(m.y) == 0 {
		return
	}
	now := p.Now()
	head, _ := m.head.sample(now)
	head = min(float64(len(m.y)-1), max(0, head))
	cursor := min(head, float64(selected))
	x := func(at float64) float32 { return left + w*float32(at)/float32(count-1) }
	moving := m.head.moving(now)
	p.Line(x(cursor), top, x(cursor), top+h, 1, ink.Alpha(.28))
	for j := 0; j < 2; j++ {
		y := func(at float64) float32 {
			i := int(at)
			a := m.y[i][j]
			moving = moving || a.moving(now)
			v, _ := a.sample(now)
			if i+1 < len(m.y) && at > float64(i) {
				b, _ := m.y[i+1][j].sample(now)
				v += (b - v) * (at - float64(i))
			}
			return top + h*float32(1-v)
		}
		color := ink
		path := new(n.Path)
		if j == 0 {
			color = ink.Alpha(.6)
			path.Dash(0, 5, 4)
		}
		path.MoveTo(x(0), y(0))
		for i := 1; i <= int(head); i++ {
			path.LineTo(x(float64(i)), y(float64(i)))
		}
		if head > math.Floor(head) {
			path.LineTo(x(head), y(head))
		}
		if head > 0 {
			p.StrokePath(path, 2, color)
		}
		p.FillPath(new(n.Path).Circle(x(cursor), y(cursor), 4), color)
	}
	if moving {
		p.AnimationFrame()
	}
}

func smooth(t float32) float32 { return t * t * (3 - 2*t) }

// Start at mount, including content inserted into an already visible row.
// Keep the same animated value across subsequent data frames.
func appear(el n.Element, index int) {
	if n.Untrack(n.Current().Preferences).ReduceMotion {
		return
	}
	fade := n.NewAnimated(0, n.Animation{Duration: 230 * time.Millisecond, Delay: time.Duration(min(index, 6)) * 32 * time.Millisecond, Ease: smooth})
	el.Style(s.Opacity(fade.Get))
	fade.Set(1)
}

// Bar endpoints and the shared zero line use the same normalized scale.
// Stagger only newly arriving groups. Edits retarget the current positions.
type barMotion struct {
	zero glide
	rows [][]glide
}

func (m *barMotion) retarget(rows [][]float64, now time.Time, instant bool) {
	lo, hi := 0., 0.
	for _, row := range rows {
		for _, value := range row {
			lo, hi = min(lo, value), max(hi, value)
		}
	}
	if hi == lo {
		hi = lo + 1
	}
	const update = 205 * time.Millisecond
	m.zero.aim(now, -lo/(hi-lo), update, instant || len(m.rows) == 0)
	base, _ := m.zero.sample(now)
	if len(m.rows) > len(rows) {
		m.rows = m.rows[:len(rows)]
	}
	first := len(m.rows)
	for i, row := range rows {
		if i == len(m.rows) {
			m.rows = append(m.rows, make([]glide, len(row)))
		}
		for j, value := range row {
			g := &m.rows[i][j]
			target := (value - lo) / (hi - lo)
			if i >= first {
				g.aim(now, base, 0, true)
				delay := time.Duration(i-first) * 110 * time.Millisecond / time.Duration(max(1, len(rows)-first-1))
				g.aim(now.Add(delay), target, 330*time.Millisecond, instant)
			} else {
				g.aim(now, target, update, instant)
			}
		}
	}
}

func gridLines(p *n.Painter, r n.Rect, ink s.Color) {
	for i := 0; i <= 3; i++ {
		yy := r.Y + 6 + (r.H-12)*float32(i)/3
		p.Line(r.X+5, yy, r.X+r.W-5, yy, 1, ink.Alpha(.10))
	}
}

const (
	barInset      = 5
	barGroupWidth = .8
)

func barShade(index, count int) float32 {
	return .24 + .76*float32(index+1)/float32(count)
}

func (m *barMotion) paint(p *n.Painter, r n.Rect, ink s.Color) {
	if len(m.rows) == 0 {
		return
	}
	r = n.Rect{X: r.X + barInset, Y: r.Y + 6, W: r.W - 2*barInset, H: r.H - 12}
	now := p.Now()
	base, _ := m.zero.sample(now)
	moving := m.zero.moving(now)
	step := r.W / float32(len(m.rows))
	for i, row := range m.rows {
		width := step * barGroupWidth / float32(len(row))
		for j, bar := range row {
			value, _ := bar.sample(now)
			moving = moving || bar.moving(now)
			height := r.H * float32(math.Abs(value-base))
			if height == 0 {
				continue
			}
			color := ink.Alpha(barShade(j, len(row)))
			center := r.X + step*(float32(i)+(1-barGroupWidth)/2) + (float32(j)+.5)*width
			barWidth := width * .92
			p.Fill(n.Rect{X: center - barWidth/2, Y: r.Y + r.H*float32(1-max(value, base)), W: barWidth, H: height}, color, 2)
		}
	}
	if moving {
		p.AnimationFrame()
	}
}
