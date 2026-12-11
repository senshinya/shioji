package conversationui

import (
	"math"
	"time"

	n "github.com/egoist/mygo/ui"
)

// IndicatorCrossfadeBox is the shared cross-platform container for in-place
// status label crossfades. Both macOS (ui.Text + Shader sweep) and iOS
// (per-glyph mobileInlineText sweep) plug in their own text painters while
// sharing identical non-clipping width and opacity choreography.
func IndicatorCrossfadeBox(
	c *n.Context,
	lineHeight, outW, inW, u float32,
	renderIn func(),
	renderOut func(alpha float32),
) {
	width, outAlpha, inAlpha := IndicatorCrossfadeCurves(outW, inW, u)
	box := n.Column(c.Key("handoff-label-box")).Height(lineHeight).Width(width).Shrink(0).Clip()
	box.Children(func() {
		inRow := n.Row(c.Key("handoff-in")).Height(lineHeight).MinWidth(inW + 1).AlignItems(n.Baseline).Opacity(inAlpha)
		inRow.Children(renderIn)
		if outAlpha > 0 && renderOut != nil {
			renderOut(outAlpha)
		}
	})
}

// IndicatorExitTailBox is the shared cross-platform trailing-slot container for
// folded tool groups exiting live state (phase + clock -> "已完成" / "调用结束"
// while smoothly retracting the chevron). Keeping the outgoing subtree in flow
// preserves the exact caption baseline from frame 0 to 1 on both macOS and iOS.
func IndicatorExitTailBox(
	c *n.Context,
	boxKey string,
	lineHeight, outW, inW, u float32,
	hideOutgoing bool,
	renderOut func(alpha float32),
	renderIn func(alpha float32),
) {
	slotW, outAlpha, inAlpha := IndicatorCrossfadeCurves(outW, inW, u)
	if hideOutgoing {
		outAlpha = 0
	}
	box := n.Column(c.Key(boxKey)).Height(lineHeight).Width(slotW).Shrink(0).Clip()
	box.Children(func() {
		if renderOut != nil {
			n.Row(c.Key("exit-tail-out")).Height(lineHeight).MinWidth(outW + 1).AlignItems(n.Baseline).Opacity(outAlpha).Children(func() {
				renderOut(outAlpha)
			})
		}
		if inW > 0 && inAlpha > 0 && renderIn != nil {
			n.Row(c.Key("exit-tail-in")).Absolute().Left(0).Top(0).Height(lineHeight).MinWidth(inW + 1).AlignItems(n.Baseline).Opacity(inAlpha).Children(func() {
				renderIn(inAlpha)
			})
		}
	})
}

// IndicatorPrefixRevealBox is the shared cross-platform drawer container for
// revealing a prefix label (such as "N 次工具调用") to the left of an existing
// status caption + clock during an in-place handoff. It returns the synchronized
// leadGap for the adjacent caption so both platforms move as one rigid ribbon
// with zero empty-gap delay and zero trailing-character clipping.
func IndicatorPrefixRevealBox(
	c *n.Context,
	boxKey string,
	lineHeight, targetW, gap, u float32,
	renderPrefix func(alpha, offsetX float32),
) (leadGap float32) {
	slotW, leadGap, offsetX, alpha := IndicatorPrefixRevealCurves(targetW, gap, u)
	box := n.Column(c.Key(boxKey)).MinHeight(lineHeight).MinWidth(0).Shrink(0).Width(slotW).Clip()
	box.Children(func() {
		renderPrefix(alpha, offsetX)
	})
	return leadGap
}

// IndicatorMorphTitleBox is the shared cross-platform title morph container for
// merging a standalone reasoning summary into a tool group heading (both
// closing statusHandoff cross-dissolve and general morph width interpolation).
func IndicatorMorphTitleBox(
	c *n.Context,
	boxKey string,
	lineHeight, originW, targetW, morphP, elapsedU float32,
	statusHandoff bool,
	renderStatusHandoff func(outAlpha, inAlpha float32),
	renderMorph func(naturalW float32),
) {
	widthProgress := 1 - morphP
	if statusHandoff {
		// Expand to targetW smoothly before the incoming label fades in at
		// u=0.22 so "N 次工具调用" is never clipped mid-glyph.
		widthProgress = min(1, elapsedU/0.22)
	}
	naturalW := max(originW, targetW)
	box := n.Column(c.Key(boxKey)).MinHeight(lineHeight).MinWidth(0).Shrink(0).
		Width(originW + (targetW-originW)*widthProgress).Clip()
	box.Children(func() {
		if statusHandoff && renderStatusHandoff != nil {
			outAlpha := max(0, min(1, (0.28-elapsedU)/0.18))
			inAlpha := max(0, min(1, (elapsedU-0.22)/0.18))
			renderStatusHandoff(outAlpha, inAlpha)
		} else if renderMorph != nil {
			renderMorph(naturalW)
		}
	})
}

type indicatorLabelExtent struct {
	target, shown float32
	release       time.Time
	initialLabel  string
}

// IndicatorAnimatedLabelSlot is the shared cross-platform animated-width caption
// slot used by both macOS and iOS. It guarantees:
//   - immediate width expansion on growth (gliding any adjacent clock smoothly)
//   - delayed width reclamation via c.After(wait) on shrink (zero 60Hz spin, zero clipping)
//   - zero initial-mount fade flash when taking over from a completed handoff or morph
//     (initialMount==true omits Enter transition while keeping Exit for future changes).
func IndicatorAnimatedLabelSlot(
	c *n.Context,
	lineHeight float32,
	label string,
	naturalW float32,
	animDuration time.Duration,
	shrinkable bool,
	render func(slot n.Element, shownWidth float32, initialMount bool, transition n.ElementTransition),
) (settled bool) {
	var slot n.Element
	if shrinkable {
		slot = n.Row(c).MinWidth(0).Shrink(1).ClipX().AlignItems(n.Baseline)
	} else {
		slot = n.Column(c).Height(lineHeight).Shrink(0).Clip()
	}
	extent := n.Local(slot, "label-extent", func() indicatorLabelExtent {
		return indicatorLabelExtent{target: naturalW, shown: naturalW, initialLabel: label}
	})
	if extent.initialLabel != "" && extent.initialLabel != label {
		extent.initialLabel = ""
	}
	if extent.target != naturalW {
		extent.target = naturalW
		extent.release = time.Time{}
		if naturalW < extent.shown {
			extent.release = c.Now().Add(animDuration)
		}
	}
	width := naturalW
	shown := width
	reduce := c.Preferences().ReduceMotion
	if reduce {
		shown = slot.Jump("label-width", width)
	} else {
		if wait := extent.release.Sub(c.Now()); wait > 0 {
			width = max(width, extent.shown)
			c.After(wait)
		}
		shown = slot.AnimateTo("label-width", width, n.Animation{Duration: animDuration, Ease: n.EaseOut})
	}
	extent.shown = shown
	initialMount := extent.initialLabel == label
	tr := n.ElementTransition{
		Duration: animDuration,
		Ease:     n.EaseOut,
		Exit:     &n.Motion{Opacity: 0},
	}
	if !initialMount {
		tr.Enter = &n.Motion{Opacity: 0}
	}
	slot.Width(shown).Children(func() {
		render(slot, shown, initialMount, tr)
	})
	return math.Abs(float64(shown-extent.target)) < .5
}

// IndicatorIconCrossfadeSlot is the shared marker-slot container that overlays
// a settled icon, an optional morph origin icon (e.g. reasoning bulb in tool
// group headings), and a live breathing green dot in the exact same optical
// slot, optionally gliding the green dot via a post-layout TransformFunc.
func IndicatorIconCrossfadeSlot(
	c *n.Context,
	slotWidth, lineHeight, marginEnd float32,
	settledAlpha, originAlpha, liveWeight float32,
	renderSettled func(alpha float32),
	renderOrigin func(alpha float32),
	renderLiveDot func(alpha float32) n.Element,
	glideFn func(n.Rect) n.Transform,
) {
	slot := n.Row(c.Key("icon")).Width(slotWidth).Height(lineHeight).AlignItems(n.Baseline)
	if marginEnd > 0 {
		slot.MarginEnd(marginEnd)
	}
	slot.Children(func() {
		if renderSettled != nil {
			renderSettled(settledAlpha)
		}
		if originAlpha > 0 && renderOrigin != nil {
			renderOrigin(originAlpha)
		}
		if liveWeight > 0 && renderLiveDot != nil {
			dot := renderLiveDot(liveWeight).Absolute().Left(0).Top(0)
			if glideFn != nil {
				dot.TransformFunc(glideFn)
			}
		}
	})
}

// IndicatorDiscloseRideLine is the shared cross-platform continuous glide row
// used during live tool-group expand/collapse (macOS main transcript, macOS
// subagent detail, and iOS transcript). It translates dot and caption together
// on one unified [0, 1] timeline with zero 0.25 dead-zone or velocity kink.
func IndicatorDiscloseRideLine(
	c *n.Context,
	lineHeight, rowStep, originX, reveal, gap float32,
	accessibleLabel string,
	setupLine func(line n.Element),
	renderDot func() n.Element,
	renderCaption func(),
) {
	liftY := -rowStep * (1 - reveal)
	shiftX := originX * (1 - reveal)
	line := n.Row(c).MinHeight(lineHeight).AlignSelf(n.Start).AlignItems(n.Baseline)
	if gap > 0 {
		line.Gap(gap)
	}
	if accessibleLabel != "" {
		line.Label(accessibleLabel)
	}
	if setupLine != nil {
		setupLine(line)
	}
	line.Children(func() {
		if renderDot != nil {
			dot := renderDot()
			if liftY < 0 {
				dot.Transform(n.Translation(0, liftY))
			}
		}
		captionWrap := n.Row(c.Key("caption-wrap")).MinHeight(lineHeight).AlignItems(n.Baseline)
		if gap > 0 {
			captionWrap.Gap(gap)
		}
		if shiftX != 0 || liftY < 0 {
			captionWrap.Transform(n.Translation(shiftX, liftY))
		}
		captionWrap.Children(renderCaption)
	})
}

// IndicatorStopBadge renders the shared collapsible "正在停止 / 已停止" trailing
// badge for folded tool groups transitioning out on user Stop.
func IndicatorStopBadge(c *n.Context, key string, lineHeight, totalWidth, extent float32, renderText func()) {
	if extent <= 0 {
		return
	}
	n.Column(c.Key(key)).Height(lineHeight).Width(totalWidth * extent).Shrink(0).Clip().Opacity(extent).Children(renderText)
}
