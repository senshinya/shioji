package ui

import (
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"
)

var shimmerShader = shader.MustCompile(`package main
var Time float
var Rest vec4
var Highlight vec4
func ColorEffect(pos vec2, color vec4) vec4 {
	width := max(14.0, rectSize().x * 0.18)
	center := fract(Time / 2.2) * (rectSize().x + width * 2.0) - width
	band := 1.0 - smoothstep(0.0, width, abs(pos.x - center))
	ink := mix(Rest.rgb, Highlight.rgb, band)
	return vec4(ink * color.a, color.a)
}`)

var colorToolSweepGreen = s.LightDark(s.RGB(1, 107, 59), s.RGB(114, 255, 165))

type shimmerEffect struct {
	ctx             *n.Context
	started         time.Time
	rest, highlight s.Color
	uniforms        map[string]any
}

func (shimmerEffect) EffectMargin() n.Point { return n.Point{} }

func (fx shimmerEffect) PaintEffect(p *n.Painter, box n.Rect, content *n.Bitmap, inset n.Point) {
	u := fx.uniforms
	if u == nil {
		u = make(map[string]any, 3)
	}
	reduce := fx.ctx != nil && n.Untrack(fx.ctx.Preferences).ReduceMotion
	if reduce {
		u["Time"] = float32(0)
		u["Rest"] = fx.rest
		u["Highlight"] = fx.rest
		shimmerShader.Effect(shader.Options{Uniforms: u}).PaintEffect(p, box, content, inset)
		return
	}
	u["Time"] = float32(p.Now().Sub(fx.started).Seconds())
	u["Rest"] = fx.rest
	u["Highlight"] = fx.highlight
	shimmerShader.Effect(shader.Options{Uniforms: u}).PaintEffect(p, box, content, inset)
	p.AnimationFrameRate(60)
}

func newShimmerEffect(rest, highlight s.Color, phase ...time.Time) n.ElementEffect {
	c := n.Current()
	if n.Untrack(c.Preferences).ReduceMotion {
		return nil
	}
	started := c.Now()
	if len(phase) > 0 && !phase[0].IsZero() {
		started = phase[0]
	}
	return shimmerEffect{
		ctx:       c,
		started:   started,
		rest:      rest,
		highlight: highlight,
		uniforms:  make(map[string]any, 3),
	}
}

func shimmer(text n.Element, rest, highlight s.Color, phase ...time.Time) n.ElementEffect {
	fx := newShimmerEffect(rest, highlight, phase...)
	text.Effect(fx)
	return fx
}

// Apply one running-clock sweep to all of the row's painted ink, including
// icons and the live timer. Preserve premultiplied alpha and the dot's hue.
var toolStatusSweepShader = shader.MustCompile(`package main
var Time float
var Strength float
var Highlight vec4
var Green vec4
func ColorEffect(pos vec2, color vec4) vec4 {
    width := max(22.0, rectSize().x * 0.23)
    center := fract(Time / 2.2) * (rectSize().x + width * 2.0) - width
    band := 1.0 - smoothstep(0.0, width, abs(pos.x - center))
    greenDominance := (color.g - max(color.r, color.b)) / max(color.a, 0.001)
    isGreen := smoothstep(0.05, 0.22, greenDominance)
    ink := mix(Highlight.rgb, Green.rgb, isGreen) * color.a
    return vec4(mix(color.rgb, ink, band * Strength), color.a)
}
`)

type toolStatusSweepEffect struct {
	ctx              *n.Context
	started          time.Time
	highlight, green s.Color
	extent           float32
	uniforms         map[string]any
}

func (toolStatusSweepEffect) EffectMargin() n.Point { return n.Point{} }

func (fx toolStatusSweepEffect) PaintEffect(p *n.Painter, box n.Rect, content *n.Bitmap, inset n.Point) {
	u := fx.uniforms
	if u == nil {
		u = make(map[string]any, 4)
	}
	reduce := fx.ctx != nil && n.Untrack(fx.ctx.Preferences).ReduceMotion
	if reduce {
		u["Time"] = float32(0)
		u["Strength"] = float32(0)
		u["Highlight"] = fx.highlight
		u["Green"] = fx.green
		toolStatusSweepShader.Effect(shader.Options{Uniforms: u}).PaintEffect(p, box, content, inset)
		return
	}
	u["Time"] = float32(p.Now().Sub(fx.started).Seconds())
	u["Strength"] = fx.extent
	u["Highlight"] = fx.highlight
	u["Green"] = fx.green
	toolStatusSweepShader.Effect(shader.Options{Uniforms: u}).PaintEffect(p, box, content, inset)
	p.AnimationFrameRate(60)
}

func newToolStatusSweepEffect(started time.Time, highlight s.Color, extent float32) n.ElementEffect {
	c := n.Current()
	if n.Untrack(c.Preferences).ReduceMotion || extent <= 0 {
		return nil
	}
	return toolStatusSweepEffect{
		ctx:       c,
		started:   started,
		highlight: highlight,
		green:     colorToolSweepGreen,
		extent:    extent,
		uniforms:  make(map[string]any, 4),
	}
}

func shimmerToolStatus(line n.Element, started time.Time, highlight s.Color, extent float32) n.ElementEffect {
	fx := newToolStatusSweepEffect(started, highlight, extent)
	line.Effect(fx)
	return fx
}
