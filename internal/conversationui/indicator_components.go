package conversationui

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
)

var (
	indicatorClippedCol  = s.Of(s.NoShrink(true), s.Overflow(s.Clip))
	indicatorBaselineRow = s.Of(s.Align(s.Baseline))
	indicatorAbsoluteTL  = s.Of(s.Position(s.Absolute), s.Left(0), s.Top(0))
)

type crossfadeCurves struct {
	width    float32
	outAlpha float32
	inAlpha  float32
}

// ToolPhaseTransition shapes the unchanged prefix once. Both suffixes use the
// same baseline and origin. The host supplies its normal text sweep painter.
type ToolPhaseTransition struct {
	// During a handoff the call count is also sliding in. Use its matching
	// width timing so the clock never reverses as the old suffix disappears.
	RevealingGroup            bool
	fixed, outgoing, incoming []n.Glyph
	offset, outW, inW         float32
}

func NewToolPhaseTransition(from, to string, font n.Font, measure func(string, n.Font) float32) ToolPhaseTransition {
	prefix, out, in := splitToolPhase(from, to)
	return ToolPhaseTransition{
		fixed: n.Shape(prefix, font), outgoing: n.Shape(out, font), incoming: n.Shape(in, font),
		offset: measure(prefix, font), outW: measure(from, font), inW: measure(to, font),
	}
}

func (t ToolPhaseTransition) curves(u float32) (width, outAlpha, inAlpha float32) {
	if t.RevealingGroup {
		return IndicatorCrossfadeCurves(t.outW, t.inW, u)
	}
	return toolPhaseCurves(t.outW, t.inW, u)
}

func (t ToolPhaseTransition) Width(u float32) float32 {
	w, _, _ := t.curves(u)
	return w
}

func (t ToolPhaseTransition) Draw(p *n.Painter, x, baseline, u float32, ink s.Color, draw func(*n.Painter, []n.Glyph, float32, float32, s.Color)) {
	_, outAlpha, inAlpha := t.curves(u)
	ink = p.Theme().Resolve(ink)
	draw(p, t.fixed, x, baseline, ink)
	if outAlpha > 0 {
		draw(p, t.outgoing, x+t.offset, baseline, ink.Alpha(outAlpha))
	}
	if inAlpha > 0 {
		draw(p, t.incoming, x+t.offset, baseline, ink.Alpha(inAlpha))
	}
}

// IndicatorCrossfadeBox is the shared cross-platform container for in-place
// status label crossfades. Both macOS (ui.Text + Shader sweep) and iOS
// (per-glyph mobileInlineText sweep) plug in their own text painters while
// sharing identical non-clipping width and opacity choreography.
func IndicatorCrossfadeBox(
	lineHeight, outW, inW float32,
	u func() float32,
	renderIn func(),
	renderOut func(alpha func() float32),
) n.Element {
	curves := n.NewMemo(func() crossfadeCurves {
		w, oa, ia := IndicatorCrossfadeCurves(outW, inW, u())
		return crossfadeCurves{width: w, outAlpha: oa, inAlpha: ia}
	})
	return n.Column().Key("handoff-label-box").Style(
		indicatorClippedCol,
		s.Height(lineHeight),
		s.Width(func() s.Length { return s.Px(curves.Get().width) }),
	).Children(func() {
		n.Row().Key("handoff-in").Style(
			indicatorBaselineRow,
			s.Height(lineHeight),
			s.MinWidth(inW+1),
			s.Opacity(func() float32 { return curves.Get().inAlpha }),
		).Children(renderIn)
		if renderOut != nil {
			n.Show(func() bool { return curves.Get().outAlpha > 0 }, func() {
				renderOut(func() float32 { return curves.Get().outAlpha })
			})
		}
	})
}

// IndicatorExitTailBox is the shared cross-platform trailing-slot container for
// folded tool groups exiting live state (phase + clock -> "已完成" / "调用结束"
// while smoothly retracting the chevron). Keeping the outgoing subtree in flow
// preserves the exact caption baseline from frame 0 to 1 on both macOS and iOS.
func IndicatorExitTailBox(
	boxKey string,
	lineHeight, outW, inW float32,
	u func() float32,
	hideOutgoing bool,
	renderOut func(alpha func() float32),
	renderIn func(alpha func() float32),
) n.Element {
	curves := n.NewMemo(func() crossfadeCurves {
		w, oa, ia := IndicatorCrossfadeCurves(outW, inW, u())
		if hideOutgoing {
			oa = 0
		}
		return crossfadeCurves{width: w, outAlpha: oa, inAlpha: ia}
	})
	return n.Column().Key(boxKey).Style(
		indicatorClippedCol,
		s.Height(lineHeight),
		s.Width(func() s.Length { return s.Px(curves.Get().width) }),
	).Children(func() {
		if renderOut != nil {
			outAlpha := func() float32 { return curves.Get().outAlpha }
			n.Row().Key("exit-tail-out").Style(
				indicatorBaselineRow,
				s.Height(lineHeight),
				s.MinWidth(outW+1),
				s.Opacity(outAlpha),
			).Children(func() {
				renderOut(outAlpha)
			})
		}
		if inW > 0 && renderIn != nil {
			inAlpha := func() float32 { return curves.Get().inAlpha }
			n.Show(func() bool { return curves.Get().inAlpha > 0 }, func() {
				n.Row().Key("exit-tail-in").Style(
					indicatorAbsoluteTL,
					indicatorBaselineRow,
					s.Height(lineHeight),
					s.MinWidth(inW+1),
					s.Opacity(inAlpha),
				).Children(func() {
					renderIn(inAlpha)
				})
			})
		}
	})
}

type prefixRevealCurves struct {
	slotW   float32
	leadGap float32
	offsetX float32
	alpha   float32
}

// IndicatorPrefixRevealBox is the shared cross-platform drawer container for
// revealing a prefix label (such as "N 次工具调用") to the left of an existing
// status caption + clock during an in-place handoff. It returns the element and
// a reactive leadGap getter for the adjacent caption so both platforms move as
// one rigid ribbon with zero empty-gap delay and zero trailing-character clipping.
func IndicatorPrefixRevealBox(
	boxKey string,
	lineHeight, targetW, gap float32,
	u func() float32,
	renderPrefix func(alpha, offsetX func() float32),
) (box n.Element, leadGap func() float32) {
	curves := n.NewMemo(func() prefixRevealCurves {
		sw, lg, ox, a := IndicatorPrefixRevealCurves(targetW, gap, u())
		return prefixRevealCurves{slotW: sw, leadGap: lg, offsetX: ox, alpha: a}
	})
	box = n.Column().Key(boxKey).Style(
		indicatorClippedCol,
		s.MinHeight(lineHeight),
		s.MinWidth(0),
		s.Width(func() s.Length { return s.Px(curves.Get().slotW) }),
	).Children(func() {
		renderPrefix(
			func() float32 { return curves.Get().alpha },
			func() float32 { return curves.Get().offsetX },
		)
	})
	return box, func() float32 { return curves.Get().leadGap }
}

// IndicatorMorphTitleBox is the shared cross-platform title morph container for
// merging a standalone reasoning summary into a tool group heading (both
// closing statusHandoff cross-dissolve and general morph width interpolation).
func IndicatorMorphTitleBox(
	boxKey string,
	lineHeight, originW, targetW float32,
	morphP, elapsedU func() float32,
	statusHandoff bool,
	renderStatusHandoff func(outAlpha, inAlpha func() float32),
	renderMorph func(naturalW float32),
) n.Element {
	naturalW := max(originW, targetW)
	widthFn := func() s.Length {
		var widthProgress float32
		if statusHandoff {
			// Expand to targetW smoothly before the incoming label fades in at
			// u=0.22 so "N 次工具调用" is never clipped mid-glyph.
			widthProgress = min(1, elapsedU()/0.22)
		} else {
			widthProgress = 1 - morphP()
		}
		return s.Px(originW + (targetW-originW)*widthProgress)
	}
	return n.Column().Key(boxKey).Style(
		indicatorClippedCol,
		s.MinHeight(lineHeight),
		s.MinWidth(0),
		s.Width(widthFn),
	).Children(func() {
		if statusHandoff && renderStatusHandoff != nil {
			outAlpha := func() float32 { return max(0, min(1, (0.28-elapsedU())/0.18)) }
			inAlpha := func() float32 { return max(0, min(1, (elapsedU()-0.22)/0.18)) }
			renderStatusHandoff(outAlpha, inAlpha)
		} else if renderMorph != nil {
			renderMorph(naturalW)
		}
	})
}

type indicatorLabelTarget struct {
	label string
	width float32
}

// IndicatorLabelSlotRender describes one mounted label inside
// IndicatorAnimatedLabelSlot.
type IndicatorLabelSlotRender struct {
	Slot         n.Element
	Label        string
	NaturalWidth float32
	ShownWidth   func() float32
	InitialMount bool
	HasEnter     bool
	Transition   s.Attr
}

// IndicatorAnimatedLabelSlot is the shared cross-platform animated-width caption
// slot used by both macOS and iOS. It guarantees:
//   - immediate width expansion on growth (gliding any adjacent clock smoothly)
//   - delayed width reclamation via c.After on shrink (zero 60Hz spin, zero clipping)
//   - zero initial-mount fade flash when taking over from a completed handoff or morph
//     (InitialMount==true omits s.Enter while keeping s.Exit for future changes).
func IndicatorAnimatedLabelSlot(
	lineHeight float32,
	source func() (label string, naturalW float32),
	animDuration time.Duration,
	shrinkable bool,
	render func(IndicatorLabelSlotRender),
) (slot n.Element, settled func() bool) {
	c := n.Current()
	cur := n.NewMemo(func() indicatorLabelTarget {
		lbl, w := source()
		return indicatorLabelTarget{label: lbl, width: w}
	})
	initial := cur.Peek()
	anim := n.Animation{Duration: animDuration, Ease: n.EaseOut}
	widthAnim := n.NewAnimated(initial.width, anim)

	lastTarget := initial.width
	var cancelShrink func()
	clearShrink := func() {
		if cancelShrink != nil {
			cancelShrink()
			cancelShrink = nil
		}
	}
	n.OnCleanup(clearShrink)

	n.Watch(cur.Get, func(next, _ indicatorLabelTarget) {
		if next.width == lastTarget {
			return
		}
		lastTarget = next.width
		clearShrink()
		if c.Preferences().ReduceMotion || animDuration <= 0 {
			widthAnim.Jump(next.width)
			return
		}
		if next.width < widthAnim.Peek() {
			target := next.width
			cancelShrink = c.After(animDuration, func() {
				cancelShrink = nil
				widthAnim.Animate(target, anim)
			})
			return
		}
		widthAnim.Animate(next.width, anim)
	})

	widthAttr := s.Width(func() s.Length { return s.Px(widthAnim.Get()) })
	if shrinkable {
		slot = n.Row().Style(
			indicatorBaselineRow,
			s.MinWidth(0),
			s.Shrink(1),
			s.Overflow(s.ClipX),
			widthAttr,
		)
	} else {
		slot = n.Column().Style(
			indicatorClippedCol,
			s.Height(lineHeight),
			widthAttr,
		)
	}

	firstMount := true
	slot.Children(func() {
		n.DynamicOn(func() string { return cur.Get().label }, func(lbl string) {
			isInitial := firstMount
			firstMount = false
			trAnim := n.Animate(&n.Transition{Animation: anim, Opacity: true})
			var tr s.Attr
			if isInitial {
				tr = s.Of(s.Exit(s.Opacity(0)), trAnim)
			} else {
				tr = s.Of(s.Enter(s.Opacity(0)), s.Exit(s.Opacity(0)), trAnim)
			}
			render(IndicatorLabelSlotRender{
				Slot:         slot,
				Label:        lbl,
				NaturalWidth: cur.Peek().width,
				ShownWidth:   widthAnim.Get,
				InitialMount: isInitial,
				HasEnter:     !isInitial,
				Transition:   tr,
			})
		})
	})

	settled = func() bool {
		return math.Abs(float64(widthAnim.Get()-cur.Get().width)) < .5
	}
	return slot, settled
}

// IndicatorIconCrossfadeSlot is the shared marker-slot container that overlays
// a settled icon, an optional morph origin icon (e.g. reasoning bulb in tool
// group headings), and a live breathing green dot in the exact same optical
// slot, optionally gliding the green dot via a post-layout TransformFunc.
func IndicatorIconCrossfadeSlot(
	slotWidth, lineHeight, marginEnd float32,
	settledAlpha, originAlpha, liveWeight func() float32,
	renderSettled func(alpha func() float32),
	renderOrigin func(alpha func() float32),
	renderLiveDot func(alpha func() float32) n.Element,
	glideFn func(n.Rect) s.Transform,
) n.Element {
	slot := n.Row().Key("icon").Style(
		indicatorBaselineRow,
		s.Width(slotWidth),
		s.Height(lineHeight),
	)
	if marginEnd > 0 {
		slot.Style(s.MarginEnd(marginEnd))
	}
	return slot.Children(func() {
		if renderSettled != nil {
			renderSettled(settledAlpha)
		}
		if originAlpha != nil && renderOrigin != nil {
			n.Show(func() bool { return originAlpha() > 0 }, func() {
				renderOrigin(originAlpha)
			})
		}
		if liveWeight != nil && renderLiveDot != nil {
			n.Show(func() bool { return liveWeight() > 0 }, func() {
				dot := renderLiveDot(liveWeight).Style(indicatorAbsoluteTL)
				if glideFn != nil {
					dot.TransformFunc(glideFn)
				}
			})
		}
	})
}

// IndicatorDiscloseRideLine is the shared cross-platform continuous glide row
// used during live tool-group expand/collapse (macOS main transcript, macOS
// subagent detail, and iOS transcript). It translates dot and caption together
// on one unified [0, 1] timeline with zero 0.25 dead-zone or velocity kink.
func IndicatorDiscloseRideLine(
	lineHeight, rowStep, originX float32,
	reveal func() float32,
	gap float32,
	accessibleLabel string,
	setupLine func(line n.Element),
	renderDot func() n.Element,
	renderCaption func(),
) n.Element {
	line := n.Row().Style(
		indicatorBaselineRow,
		s.MinHeight(lineHeight),
		s.AlignSelf(s.Start),
	)
	if gap > 0 {
		line.Style(s.Gap(gap))
	}
	if accessibleLabel != "" {
		line.Label(accessibleLabel)
	}
	if setupLine != nil {
		setupLine(line)
	}
	return line.Children(func() {
		if renderDot != nil {
			dot := renderDot()
			dot.Style(n.LivePose(func() s.Transform {
				liftY := -rowStep * (1 - reveal())
				if liftY < 0 {
					return s.Transform{Y: liftY}
				}
				return s.Transform{}
			}))
		}
		captionWrap := n.Row().Key("caption-wrap").Style(
			indicatorBaselineRow,
			s.MinHeight(lineHeight),
			n.LivePose(func() s.Transform {
				r := reveal()
				liftY := -rowStep * (1 - r)
				shiftX := originX * (1 - r)
				if shiftX != 0 || liftY < 0 {
					return s.Transform{X: shiftX, Y: liftY}
				}
				return s.Transform{}
			}),
		)
		if gap > 0 {
			captionWrap.Style(s.Gap(gap))
		}
		captionWrap.Children(renderCaption)
	})
}

// IndicatorStopBadge renders the shared collapsible "正在停止 / 已停止" trailing
// badge for folded tool groups transitioning out on user Stop.
func IndicatorStopBadge(key string, lineHeight, totalWidth float32, extent func() float32, renderText func()) {
	n.Show(func() bool { return extent() > 0 }, func() {
		n.Column().Key(key).Style(
			indicatorClippedCol,
			s.Height(lineHeight),
			s.Width(func() s.Length { return s.Px(totalWidth * extent()) }),
			s.Opacity(extent),
		).Children(renderText)
	})
}
