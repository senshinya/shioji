package ui

import (
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/conversationui"
)

const indicatorHandoffDuration = conversationui.IndicatorHandoffDuration

// indicatorHandoff aliases the unified cross-platform conversationui.IndicatorHandoff.
type indicatorHandoff = conversationui.IndicatorHandoff

// persistentAnim stores an animation's trajectory in plain Go state so a
// component that remounts across n.DynamicOn branches can bind a fresh live
// *n.Animated owned by the current scope without losing progress or leaking a
// disposed FrameLoop.
type persistentAnim struct {
	from, to float32
	start    time.Time
	dur      time.Duration
	ease     n.Easing
	inited   bool
}

func newPersistentAnim(initial float32) persistentAnim {
	return persistentAnim{from: initial, to: initial, inited: true}
}

func (p *persistentAnim) value(now time.Time, reduce bool) float32 {
	if !p.inited || reduce || p.dur <= 0 || p.from == p.to {
		return p.to
	}
	elapsed := now.Sub(p.start)
	if elapsed <= 0 {
		return p.from
	}
	if elapsed >= p.dur {
		return p.to
	}
	u := float32(elapsed) / float32(p.dur)
	ease := p.ease
	if ease == nil {
		ease = n.EaseOut
	}
	return p.from + (p.to-p.from)*ease(u)
}

func (p *persistentAnim) jump(v float32, now time.Time) {
	p.from, p.to, p.start, p.dur, p.inited = v, v, now, 0, true
}

func (p *persistentAnim) animate(target float32, now time.Time, anim n.Animation, reduce bool) {
	if !p.inited {
		p.jump(target, now)
		return
	}
	if reduce || anim.Duration <= 0 {
		p.jump(target, now)
		return
	}
	if p.to == target && (p.dur == 0 || now.Sub(p.start) < p.dur) {
		return
	}
	cur := p.value(now, false)
	if cur == target {
		p.jump(target, now)
		return
	}
	p.from = cur
	p.to = target
	p.start = now
	p.dur = anim.Duration
	p.ease = anim.Ease
}

func (p *persistentAnim) bind(c *n.Context, reduce bool) *n.Animated {
	now := c.Now()
	cur := p.value(now, reduce)
	ease := p.ease
	if ease == nil {
		ease = n.EaseOut
	}
	rem := time.Duration(0)
	if !reduce && p.dur > 0 && p.from != p.to {
		elapsed := now.Sub(p.start)
		if elapsed < p.dur {
			rem = p.dur - max(0, elapsed)
		}
	}
	a := n.NewAnimated(cur, n.Animation{Duration: max(rem, time.Millisecond), Ease: ease})
	if rem > 0 && cur != p.to {
		a.Animate(p.to, n.Animation{Duration: rem, Ease: ease})
	}
	return a
}

// handoffProgressSignals returns reactive [0, 1] label and spatial glide
// progress getters driven by n.OnFrame in the current component scope.
func (v *View) handoffProgressSignals(fh *indicatorHandoff) (labelU func() float32, glideU func() float32) {
	c := n.Current()
	reduce := n.Untrack(c.Preferences).ReduceMotion
	if fh == nil || reduce {
		return func() float32 { return 1 }, func() float32 { return 1 }
	}
	now := c.Now()
	lInit := fh.LabelFraction(now, false)
	gInit := fh.GlideFraction(now, false)
	lSig := n.NewSignal(lInit)
	gSig := n.NewSignal(gInit)
	if lInit < 1 || gInit < 1 {
		n.OnFrame(func(f n.Frame) bool {
			if n.Untrack(c.Preferences).ReduceMotion {
				lSig.Set(1)
				gSig.Set(1)
				return false
			}
			lu := fh.LabelFraction(f.Now, false)
			gu := fh.GlideFraction(f.Now, false)
			lSig.Set(lu)
			gSig.Set(gu)
			return lu < 1 || gu < 1
		})
	}
	return lSig.Get, gSig.Get
}

func (v *View) activeIndicatorHandoff(key string) (*indicatorHandoff, float32) {
	if v.toolArrivals == nil || v.reduceMotion {
		return nil, 1
	}
	h := v.toolArrivals.footerHandoffs[key]
	if h == nil || !h.Active(v.frameTime, v.reduceMotion) {
		return nil, 1
	}
	return h, h.LabelFraction(v.frameTime, v.reduceMotion)
}

func (v *View) clearIndicatorHandoff(key string) {
	if v.toolArrivals != nil {
		delete(v.toolArrivals.footerHandoffs, key)
	}
}

func indicatorCrossfadeWidth(outW, inW, u float32) float32 {
	return conversationui.IndicatorCrossfadeWidth(outW, inW, u)
}

// Keep the whole run available to paint while its layout width moves the clock.
func (v *View) toolPhaseTransition(font n.Font, from, to string, u func() float32, revealingGroup bool) {
	phase := conversationui.NewToolPhaseTransition(from, to, font, v.singleLineTextWidth)
	phase.RevealingGroup = revealingGroup
	attr := fontStyleAttr(font)
	metrics := n.ShapeText("国", attr, 0).Lines[0]
	full := max(phase.Width(0), phase.Width(1))
	n.Column().Style(s.NoShrink(true), s.Height(20), s.Width(func() s.Length {
		return s.Px(phase.Width(u()))
	})).Children(func() {
		n.RichText(func() {
			text := n.Box().Style(s.Width(full), s.Height(metrics.Ascent+metrics.Descent), s.BaselineShift(-metrics.Descent))
			text.Draw(func(p *n.Painter, r n.Rect) {
				phase.Draw(p, r.X, r.Y+metrics.Ascent, u(), s.Palette.TextMuted, (*n.Painter).Glyphs)
			})
			n.Watch(u, func(_, _ float32) { text.Repaint() })
		}).Style(attr, s.FixedLineHeight(20), s.NoWrap(true), s.MinWidth(full+1)).Role(n.RoleText).Label(to)
	})
}

// renderIndicatorHandoffLabel crossfades an outgoing status label into the
// incoming label inside a non-clipping animated width box so any adjacent
// elapsed clock stays opaque and glides smoothly to its new x position.
func (v *View) renderIndicatorHandoffLabel(t *n.Theme, outLabel string, u func() float32, incomingLabel string, incoming func()) {
	font := n.Font{Family: t.Font, Size: transcriptCaptionSize, Weight: 400}
	outW := v.singleLineTextWidth(outLabel, font)
	inW := v.singleLineTextWidth(incomingLabel, font)
	v.renderIndicatorHandoffBox(t, outLabel, outW, inW, u, incoming)
}

// renderIndicatorHandoffBox crossfades outLabel into an arbitrary incoming
// single-line subtree of width inW using the unified cross-platform
// conversationui.IndicatorCrossfadeBox component.
func (v *View) renderIndicatorHandoffBox(_ *n.Theme, outLabel string, outW, inW float32, u func() float32, incoming func()) {
	conversationui.IndicatorCrossfadeBox(20, outW, inW, u, incoming, func(outAlpha func() float32) {
		n.Text(outLabel).Key("handoff-out").Style(
			s.FontSize(transcriptCaptionSize),
			s.FixedLineHeight(20),
			s.TextColor(s.Palette.TextMuted),
			s.SingleLine(true),
			s.MinWidth(outW+1),
			s.Position(s.Absolute),
			s.Left(0),
			s.Top(0),
			s.Opacity(outAlpha),
		)
	})
}

// animatedStatusLabelSlot renders a single-line status caption using the
// unified cross-platform conversationui.IndicatorAnimatedLabelSlot component.
func (v *View) animatedStatusLabelSlot(t *n.Theme, boxKey, textKey, label string, textColor s.Color, animDuration time.Duration, handoffKey string, fh *indicatorHandoff, fhU func() float32) (settled bool) {
	fromLabel := fh.FromLabel()
	initU := float32(1)
	if fhU != nil {
		initU = n.Untrack(fhU)
	}
	hasLabelHandoff := fh != nil && fromLabel != "" && fromLabel != label && initU < 1
	if fh != nil && fromLabel == label {
		// Clear only the label crossfade; preserve any active spatial glide!
		fh.ClearLabel()
		if fh.Glide == nil && handoffKey != "" {
			v.clearIndicatorHandoff(handoffKey)
		}
	}
	font := n.Font{Family: t.Font, Size: transcriptCaptionSize, Weight: 400}
	if hasLabelHandoff {
		v.renderIndicatorHandoffLabel(t, fromLabel, fhU, label, func() {
			n.Text(label).Key(textKey).Style(s.FontSize(transcriptCaptionSize), s.FixedLineHeight(20), s.SingleLine(true), s.NoShrink(true), s.TextColor(textColor))
		})
		return true
	}
	naturalW := v.singleLineTextWidth(label, font)
	slot, settledFn := conversationui.IndicatorAnimatedLabelSlot(20, func() (string, float32) {
		return label, naturalW
	}, animDuration, false, func(r conversationui.IndicatorLabelSlotRender) {
		n.Text(r.Label).Key(textKey).Style(
			s.FontSize(transcriptCaptionSize),
			s.FixedLineHeight(20),
			s.SingleLine(true),
			s.NoShrink(true),
			s.MinWidth(r.NaturalWidth+1),
			s.TextColor(textColor),
		).ContentTransition(n.ContentTransition{Animation: motionAnimation(animDuration)})
	})
	slot.Key(boxKey)
	return settledFn()
}

// indicatorIconCrossfade renders a settled icon and live green dot in the same
// marker slot via the unified conversationui.IndicatorIconCrossfadeSlot.
func indicatorIconCrossfade(settledIcon *n.SVG, label string, font n.Font, iconColor, dotColor s.Color, settledAlpha, liveWeight float32, pulse bool, phase time.Time, glideFn ...func(n.Rect) s.Transform) {
	indicatorIconCrossfadeReactive(settledIcon, label, font, iconColor, dotColor, func() float32 { return settledAlpha }, func() float32 { return liveWeight }, pulse, phase, glideFn...)
}

func indicatorIconCrossfadeReactive(settledIcon *n.SVG, label string, font n.Font, iconColor, dotColor s.Color, settledAlpha, liveWeight func() float32, pulse bool, phase time.Time, glideFn ...func(n.Rect) s.Transform) {
	var fn func(n.Rect) s.Transform
	if len(glideFn) > 0 {
		fn = glideFn[0]
	}
	conversationui.IndicatorIconCrossfadeSlot(
		transcriptGlyphSlot,
		20,
		6,
		settledAlpha,
		nil,
		liveWeight,
		func(a func() float32) {
			transcriptSymbol(settledIcon, label, font, iconColor).Style(s.Opacity(a))
		},
		nil,
		func(a func() float32) n.Element {
			return transcriptStatusDot(label, font, dotColor, pulse, phase).Style(s.Opacity(a))
		},
		fn,
	)
}

// smoothedIndicatorShimmer suspends the offscreen sweep shader immediately
// while layout/disclosure/glide is moving and ramps it back over 140ms from 0
// via the turn-level IndicatorShimmerGate (immune to first-mount AnimateTo jumps).
func (v *View) smoothedIndicatorShimmer(line n.Element, started time.Time, highlight s.Color, weight float32, suspend bool) {
	c := n.Current()
	if n.Untrack(c.Preferences).ReduceMotion || weight <= 0 {
		return
	}
	apply := func(now time.Time) bool {
		gain, animating := v.indicatorState.Shimmer.Sample(now, suspend, n.Untrack(c.Preferences).ReduceMotion)
		effective := weight * gain
		if effective > 0.01 {
			shimmerToolStatus(line, started, highlight, effective)
		} else {
			line.Effect(nil)
		}
		return animating
	}
	if apply(c.Now()) {
		n.OnFrame(func(f n.Frame) bool {
			return apply(f.Now)
		})
	}
}

type closingToolIndicator struct {
	motion        *toolDisclosureMotion
	dot, metadata closingToolOffset
}

type closingToolOffset struct {
	dx, dy, remaining float32
	measured          bool
}

// A retained child may reuse its painted pixels even when its parent is
// repainted. Move and invalidate the row that owns the transform itself.
func (v *View) bindIndicatorGlide(line n.Element, glide *conversationui.IndicatorGlide, progress func() float32) {
	line.TransformFunc(v.rowGlideTransform(glide, progress))
	n.Watch(progress, func(_, _ float32) { line.Repaint() })
}

// Carry the initial offset across row remounts while a preceding group
// collapses. Its height is already part of the destination's layout.
func (v *View) rowGlideTransform(glide *conversationui.IndicatorGlide, progress func() float32) func(n.Rect) s.Transform {
	c := n.Current()
	closing := v.toolMotions[glide.FromKey]
	return func(r n.Rect) s.Transform {
		u := n.Untrack(progress)
		if closing != nil && closing.from == 1 && closing.to == 0 && closing.start.Equal(glide.Started) {
			offset := &closing.indicatorOffset
			offset.remaining, _ = closing.sample(c.Now())
			if fn := v.indicatorGlideTransformFunc(glide.OriginY, glide.OriginScrollY, 0, u, false, offset); fn != nil {
				return fn(r)
			}
			return s.Transform{}
		}
		if fn := v.indicatorGlideTransformFunc(glide.OriginY, glide.OriginScrollY, 0, u, false); fn != nil {
			return fn(r)
		}
		return s.Transform{}
	}
}

// indicatorGlideTransformFunc returns a post-layout TransformFunc that glides
// an indicator element from (originX, originY @ originScrollY) to its exact
// Frame 0 laid-out position with zero 1-frame lag and zero hardcoded clamps.
func (v *View) indicatorGlideTransformFunc(originY, originScrollY, originX, u float32, includeX bool, closing ...*closingToolOffset) func(n.Rect) s.Transform {
	if originY <= 0 || u >= 1 || v.reduceMotion {
		return nil
	}
	list := v.lists[v.Model.SessionID]
	vp := v.historyViewport
	return func(r n.Rect) s.Transform {
		scrollY := v.historyScrollY
		if list != nil {
			scrollY, _ = list.ScrollEdges()
		}
		xOff := float32(0)
		if includeX {
			xOff = originX
		}
		if len(closing) != 0 {
			offset := closing[0]
			if !offset.measured {
				dx, dy, valid := conversationui.IndicatorGlideOffset(originY, originScrollY, scrollY, xOff, r.Y, vp.Y, vp.Y+vp.H, 0)
				if !valid {
					return s.Transform{}
				}
				offset.dx, offset.dy, offset.measured = dx, dy, true
			}
			// Remove the measured offset at the same rate as the tool body
			// shrinks. Retargeting against every moving footer makes the dot
			// overshoot the final footer before it settles.
			return s.Transform{X: offset.dx * offset.remaining, Y: offset.dy * offset.remaining}
		}
		dx, dy, valid := conversationui.IndicatorGlideOffset(originY, originScrollY, scrollY, xOff, r.Y, vp.Y, vp.Y+vp.H, u)
		if !valid {
			return s.Transform{}
		}
		return s.Transform{X: dx, Y: dy}
	}
}
