package interactive

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	lang "shioji/internal/intelligentui"
)

func (v *view) plot(x lang.Node) {
	a := x.A
	h := 150
	if x.Op == "Meter" {
		h = 18
	}
	if x.Op == "Drawing" {
		h = min(320, a[1].Int())
	}
	el := n.Box().Style(s.Width(s.Fill), s.Height(h), s.Overflow(s.Clip))
	width := el.Size()
	c := n.Current()
	read := func() string {
		f := v.frame.Get()
		switch x.Op {
		case "Meter":
			used := f.ValuesByID[x.ID]
			if !used.OK() {
				return "计算中"
			}
			free := a[0].N - a[1].N - used.N
			if free < 0 {
				return fmt.Sprintf("超出预算 %g %s", -free, a[3].S)
			}
			return fmt.Sprintf("总量 %g · 预留 %g · 剩余 %g %s", a[0].N, a[1].N, free, a[3].S)
		case "LineChart":
			data, i := f.Pairs(x)
			if len(data) == 0 {
				return "等待采样"
			}
			p := data[i]
			delta := fmt.Sprintf("%+g", p[1]-p[0])
			if p[0] != 0 {
				delta = fmt.Sprintf("%+.1f%%", 100*(p[1]/p[0]-1))
			}
			return fmt.Sprintf("%s · 第 %d %s　调整前 %g → 调整后 %g %s　%s", f.Resolve(a[0]).S, i, a[4].S, p[0], p[1], a[5].S, delta)
		case "Drawing":
			return a[3].S
		default:
			t := f.Tables[a[1].S]
			if len(t.Rows) == 0 {
				return "暂无数据"
			}
			label := strings.Join(a[3].Strings(), " / ")
			if a[4].S != "" {
				label += " · " + a[4].S
			}
			return label
		}
	}
	el.Label(read)
	if x.Op == "LineChart" {
		move := func(pos int) {
			pts, _ := v.frame.Peek().Pairs(x)
			if len(pts) > 0 {
				v.edit(x.State(), lang.Number(float64(max(0, min(len(pts)-1, pos)))))
			}
		}
		el.Focusable().Role(n.RoleSlider).OnPointer(func(ev n.PointerEvent) {
			if ev.Button == 0 && (ev.Kind == n.PointerPress || ev.Kind == n.PointerMove) {
				move(int(math.Round(float64((ev.X-5)/max(1, width.Get().Width-10)) * (a[3].N - 1))))
			}
		}).OnKey(func(k n.KeyEvent) bool {
			_, i := v.frame.Peek().Pairs(x)
			switch k.Key {
			case n.KeyLeft:
				move(i - 1)
			case n.KeyRight:
				move(i + 1)
			case n.KeyHome:
				move(0)
			case n.KeyEnd:
				move(a[3].Int() - 1)
			default:
				return false
			}
			return true
		})
	}
	var trace traceMotion
	var meter glide
	var bars barMotion
	var sweep glide
	var shapes []shapeMotion
	if x.Op == "Drawing" {
		shapes = make([]shapeMotion, len(x.Layout()))
	}
	var painted *lang.Frame
	n.Watch(v.frame.Get, func(_, prev *lang.Frame) { el.Repaint() })
	el.Draw(func(p *n.Painter, r n.Rect) {
		f := v.frame.Peek()
		ink := c.Theme().Text
		if f == nil || r.W < 12 || r.H < 5 {
			return
		}
		instant := p.ReduceMotion() || painted == nil && !v.live && !v.interacted
		fresh := painted != f
		painted = f
		switch x.Op {
		case "Meter":
			p.Fill(r, ink.Alpha(.07), 4)
			reserved := float32(a[1].N/a[0].N) * r.W
			if reserved > 0 {
				p.Fill(n.Rect{X: r.X, Y: r.Y, W: reserved, H: r.H}, ink.Alpha(.28), 3)
			}
			meter.aim(p.Now(), min(1., f.ValuesByID[x.ID].N/a[0].N), 180*time.Millisecond, instant)
			ratio, _ := meter.sample(p.Now())
			if meter.moving(p.Now()) {
				p.AnimationFrame()
			}
			used := float32(ratio) * r.W
			if used > 0 && reserved < r.W {
				p.Fill(n.Rect{X: r.X + reserved, Y: r.Y, W: min(used, r.W-reserved), H: r.H}, ink, 3)
			}
		case "Drawing":
			drawShapes(f, x, p, r, ink, c.Theme().Font, shapes, instant)
		case "LineChart":
			if fresh || p.ReduceMotion() {
				pts, _ := f.Pairs(x)
				trace.retarget(pts, p.Now(), instant)
			}
			trace.paint(p, r, ink, a[3].Int(), f.Resolve(a[1]).Int())
		case "Chart":
			t := f.Tables[a[1].S]
			bar := a[0].S == "bar"
			if bar {
				gridLines(p, r, ink)
				if !fresh && !p.ReduceMotion() {
					bars.paint(p, r, ink)
					return
				}
			}
			if len(t.Rows) == 0 {
				bars = barMotion{}
				sweep = glide{}
				return
			}
			vals := make([][]float64, len(t.Rows))
			for i, row := range t.Rows {
				for _, col := range a[3].List {
					vals[i] = append(vals[i], row[col.S].N)
				}
			}
			if bar {
				bars.retarget(vals, p.Now(), instant)
				bars.paint(p, r, ink)
				return
			}
			var axis []float64
			if a[0].S == "scatter" {
				for _, row := range t.Rows {
					axis = append(axis, row[a[2].S].N)
				}
			}
			sweep.aim(p.Now(), 1, 400*time.Millisecond, instant)
			progress, _ := sweep.sample(p.Now())
			if sweep.moving(p.Now()) {
				p.AnimationFrame()
			}
			graph(p, r, ink, a[0].S, vals, len(vals), axis, progress)
		}
	})
	if x.Op == "Chart" && a[0].S == "bar" {
		v.barLabels(x, width)
		return
	}
	changingText(muted(read))
	if x.Op == "Chart" {
		rows := func() []lang.Row { return v.frame.Get().Tables[a[1].S].Rows }
		dataRows(func() int { return min(6, len(rows())) }, func(i int) {
			label := muted(func() string {
				list := rows()
				if i >= len(list) {
					return ""
				}
				row := list[i]
				str := row[a[2].S].String()
				for _, col := range a[3].List {
					str += fmt.Sprintf("　%g", math.Round(row[col.S].N*10)/10)
				}
				return str
			})
			if v.live || v.interacted {
				appear(label, i)
			}
			changingText(label)
		})
	}
}
func graph(p *n.Painter, r n.Rect, ink s.Color, kind string, rows [][]float64, count int, axis []float64, progress float64) {
	if len(rows) == 0 || len(rows[0]) == 0 {
		return
	}
	if kind == "pie" || kind == "donut" {
		total := 0.
		for _, row := range rows {
			total += row[0]
		}
		if total <= 0 {
			return
		}
		radius := float64(min(r.W, r.H)/2) - 2
		cx, cy := r.X+r.W/2, r.Y+r.H/2
		start := -math.Pi / 2
		for i, row := range rows {
			end := min(start+2*math.Pi*row[0]/total, -math.Pi/2+2*math.Pi*progress)
			if start >= end {
				continue
			}
			path := new(n.Path)
			inner := 0.
			if kind == "donut" {
				inner = .56
			}
			for j := 0; j < 2; j++ {
				steps := max(1, int(math.Ceil((end-start)*20)))
				for k := 0; k <= steps; k++ {
					angle := start + (end-start)*float64(k)/float64(steps)
					rad := radius
					if j == 1 {
						angle = end - (angle - start)
						rad *= inner
					}
					x, y := cx+float32(math.Cos(angle)*rad), cy+float32(math.Sin(angle)*rad)
					if j == 0 && k == 0 {
						path.MoveTo(x, y)
					} else {
						path.LineTo(x, y)
					}
				}
			}
			p.FillPath(path.Close(), ink.Alpha(.25+.75*float32(i+1)/float32(len(rows))))
			start = end
		}
		return
	}
	low, high := 0., 0.
	for _, row := range rows {
		for _, x := range row {
			low = min(low, x)
			high = max(high, x)
		}
	}
	if high == low {
		high = low + 1
	}
	left, top, w, h := r.X+5, r.Y+6, r.W-10, r.H-12
	y := func(x float64) float32 { return top + h*float32((high-x)/(high-low)) }
	x := func(i int) float32 { return left + w*float32(i)/float32(max(1, count-1)) }
	if len(axis) > 0 {
		lo, hi := slices.Min(axis), slices.Max(axis)
		x = func(i int) float32 {
			if lo == hi {
				return left + w/2
			}
			return left + w*float32((axis[i]-lo)/(hi-lo))
		}
	}
	gridLines(p, r, ink)
	for j := range rows[0] {
		color := ink.Alpha(.24 + .76*float32(j+1)/float32(len(rows[0])))
		path := new(n.Path)
		for i, row := range rows {
			px, py := x(i), y(row[j])
			if kind == "scatter" || len(rows) == 1 {
				t := float32(min(1., max(0., progress*2-float64(i)/float64(max(1, len(rows)-1)))))
				if t > 0 {
					p.FillPath(new(n.Path).Circle(px, py, 4*smooth(t)), color.Alpha(t))
				}
				continue
			}
			if i == 0 {
				path.MoveTo(px, py)
			} else {
				path.LineTo(px, py)
			}
		}
		if kind == "scatter" || len(rows) == 1 {
			continue
		}
		if j == 0 && len(rows[0]) > 1 {
			path.Dash(0, 5, 4)
		}
		p.Clip(n.Rect{X: r.X, Y: r.Y, W: r.W * float32(progress), H: r.H}, 0, func() {
			p.StrokePath(path, 2, color)
			if kind == "area" {
				p.FillPath(path.LineTo(x(len(rows)-1), y(0)).LineTo(left, y(0)).Close(), color.Alpha(.10))
			}
		})
	}

}

type shapeMotion struct {
	coords [4]glide
	reveal glide
}

func drawShapes(f *lang.Frame, x lang.Node, p *n.Painter, r n.Rect, ink s.Color, font string, shapes []shapeMotion, instant bool) {
	scale := min(r.W/float32(x.A[0].N), r.H/float32(x.A[1].N))
	for index, ref := range x.Layout() {
		shape := f.Nodes[ref.S]
		var target [4]float64
		valid := true
		if len(shape.A) > 4 || len(shape.A) < 3 {
			continue
		}
		for i, x := range shape.A {
			if i == 2 && shape.Op == "Label" {
				break
			}
			value := f.Resolve(x)
			if value.Kind != 'n' || math.Abs(value.N) > 4096 {
				valid = false
				break
			}
			target[i] = value.N
		}
		if !valid {
			continue
		}
		// Each shape starts its clock only after its own dependencies resolve.
		m := &shapes[index]
		now := p.Now()
		var coords [4]float32
		for i, t := range target {
			g := &m.coords[i]
			g.aim(now, t, 200*time.Millisecond, instant || m.reveal.to == 0)
			val, _ := g.sample(now)
			coords[i] = float32(val) * scale
			if g.moving(now) {
				p.AnimationFrame()
			}
		}
		m.reveal.aim(now, 1, 270*time.Millisecond, instant)
		val, _ := m.reveal.sample(now)
		t := float32(val)
		if m.reveal.moving(now) {
			p.AnimationFrame()
		}
		if t <= 0 {
			continue
		}
		px, py := r.X+coords[0], r.Y+coords[1]
		switch shape.Op {
		case "Line":
			p.StrokePath(new(n.Path).MoveTo(px, py).LineTo(px+t*(coords[2]-coords[0]), py+t*(coords[3]-coords[1])), 1.5, ink)
		case "Circle":
			p.StrokePath(new(n.Path).Circle(px, py, max(0, coords[2])*t), 1.5, ink)
		case "Rect":
			p.Fill(n.Rect{X: px, Y: py, W: max(0, coords[2]), H: max(0, coords[3])}, ink.Alpha(.25*t), 2)
		case "Label":
			p.Text(p.ShapeText(f.Resolve(shape.A[2]).String(), s.Of(s.Font(font), s.FontSize(12)), r.W), px, py, ink.Alpha(t))
		}
	}
}
