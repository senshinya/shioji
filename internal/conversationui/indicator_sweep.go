package conversationui

import (
	"time"

	n "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"
)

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
	started          time.Time
	highlight, green n.Color
	extent           float32
	uniforms         map[string]any
}

func (toolStatusSweepEffect) EffectMargin() n.Point { return n.Point{} }

func (fx toolStatusSweepEffect) PaintEffect(p *n.Painter, box n.Rect, content *n.Bitmap, inset n.Point) {
	u := fx.uniforms
	if u == nil {
		u = make(map[string]any, 4)
	}
	u["Time"] = float32(p.Now().Sub(fx.started).Seconds())
	u["Strength"] = fx.extent
	u["Highlight"] = fx.highlight
	u["Green"] = fx.green
	toolStatusSweepShader.Effect(shader.Options{Uniforms: u}).PaintEffect(p, box, content, inset)
	p.AnimationFrameRate(60)
}

func applyIndicatorSweep(c *n.Context, line n.Element, started time.Time, highlight n.Color, extent float32) {
	if c.Preferences().ReduceMotion || extent <= 0 {
		return
	}
	green := n.RGB(1, 107, 59)
	if c.Theme().Background.R < 115 {
		green = n.RGB(114, 255, 165)
	}
	uniforms := *n.Local(line, "tool-sweep-uniforms", func() map[string]any { return make(map[string]any, 4) })
	line.Effect(toolStatusSweepEffect{started: started, highlight: highlight, green: green, extent: extent, uniforms: uniforms})
}

// IndicatorSweep suspends the offscreen shader while the marker moves and
// ramps it back in on the same phase when the new row is settled.
func IndicatorSweep(c *n.Context, line n.Element, phase time.Time, highlight n.Color, weight float32, moving bool) {
	applyIndicatorSweep(c, line, phase, highlight, IndicatorSweepGain(c, line, weight, moving))
}

// IndicatorSweepGain also drives the direct glyph renderer when a native row
// needs to report window-relative positions while the indicator moves.
func IndicatorSweepGain(c *n.Context, line n.Element, weight float32, moving bool) float32 {
	if moving || weight <= 0 || c.Preferences().ReduceMotion {
		return line.Jump("indicator-sweep", 0)
	}
	return line.AnimateTo("indicator-sweep", weight, n.Animation{Duration: 140 * time.Millisecond, Ease: n.EaseOut})
}
