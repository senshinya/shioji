package ui

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"

	"shioji/internal/conversationui"
)

var conversationFollowAnimation = conversationui.TranscriptFollowAnimation

var snappyEase = n.CubicBezier(.2, 0, 0, 1)

type toolDisclosureMotion struct {
	indicatorOffset closingToolOffset
	from, to        float32
	start           time.Time
	duration        time.Duration
	maxHeight       float32
	fromEnd         bool
	scrolling       bool
	ease            func(float32) float32
}

func toolDisclosureEase(t float32) float32 {
	u := 1 - max(0, min(1, t))
	return 1 - u*u
}

// The list and the clipped body share this curve. Zero velocity at both
// ends avoids landing at peak speed when a tall group closes against the dock.
func toolScrollEase(t float32) float32 {
	t = max(0, min(1, t))
	return t * t * (3 - 2*t)
}

func toolDisclosureEaseInverse(y float32) float32 {
	clamped := max(0, min(1, y))
	return 1 - float32(math.Sqrt(float64(1-clamped)))
}

// Move through the same uneased position in either direction so collapsing
// retraces the opening curve, including when interrupted partway through.
func (m *toolDisclosureMotion) position(now time.Time) (float32, bool) {
	elapsed := now.Sub(m.start)
	if elapsed >= m.duration {
		return m.to, false
	}
	fraction := float32(max(0, elapsed)) / float32(m.duration)
	if m.ease != nil {
		sampled := m.from + (m.to-m.from)*m.ease(fraction)
		return toolDisclosureEaseInverse(sampled), true
	}
	return m.from + (m.to-m.from)*fraction, true
}

func (m *toolDisclosureMotion) sample(now time.Time) (float32, bool) {
	if m.ease != nil {
		elapsed := now.Sub(m.start)
		if elapsed >= m.duration {
			return m.to, false
		}
		fraction := float32(max(0, elapsed)) / float32(m.duration)
		return m.from + (m.to-m.from)*m.ease(fraction), true
	}
	position, active := m.position(now)
	if m.scrolling {
		return toolScrollEase(position), active
	}
	return toolDisclosureEase(position), active
}

// Shared zero-binding interactive styles and transitions.
var (
	controlTransition = n.Animate(&n.Transition{
		Animation: n.Animation{Duration: 120 * time.Millisecond, Ease: n.EaseOut},
		Colors:    true,
	})
	controlFeedbackStyle = s.Of(
		s.Hover(s.Background(colorControlHover)),
		s.FocusVisible(s.Background(colorControlHover)),
		s.Pressed(s.Background(colorControlPress)),
		controlTransition,
	)
	primaryFeedbackStyle = s.Of(
		s.Hover(s.Background(colorPrimaryHover)),
		s.FocusVisible(s.Background(colorPrimaryHover)),
		s.Pressed(s.Background(colorPrimaryPress)),
		controlTransition,
	)
	fieldFeedbackStyle = s.Of(
		s.BorderWidth(1),
		s.BorderColor(s.Palette.Border),
		s.Hover(s.BorderColor(colorFieldHoverBorder)),
		s.FocusWithin(s.BorderColor(colorFieldFocusBorder)),
		controlTransition,
	)
	textFieldStyle = s.Of(
		s.SelectionColor(colorEditorSelection),
		s.Padding(4.5, 7.5),
		s.Radius(6),
		s.Background(s.Palette.Surface),
		fieldFeedbackStyle,
	)
	popupMotionAttr = s.Of(
		s.Enter(s.Scale(.92), s.Opacity(0)),
		s.Exit(s.Scale(.96), s.Opacity(0)),
		n.Animate(&n.Transition{
			Animation:    n.Animation{Duration: 120 * time.Millisecond, Ease: n.EaseOut},
			ExitDuration: 100 * time.Millisecond,
			ExitEase:     n.EaseOut,
			Pose:         true,
			Opacity:      true,
			Colors:       true,
			Flip:         true,
		}),
	)
	workspacePopupAttr = s.Of(
		s.Enter(s.ClipInset(s.Inset{Bottom: 100, Percent: true})),
		s.Exit(s.ClipInset(s.Inset{Bottom: 100, Percent: true})),
		n.Animate(&n.Transition{
			Animation: n.Animation{Duration: 180 * time.Millisecond, Ease: n.EaseOut},
			ClipInset: true,
		}),
	)
	drawerMotionAttr = s.Of(
		s.Enter(s.X(12), s.Opacity(0)),
		s.Exit(s.X(12), s.Opacity(0)),
		n.Animate(&n.Transition{
			Animation: n.Animation{Duration: 200 * time.Millisecond, Ease: n.EaseOut},
			Position:  true,
			Size:      true,
			Pose:      true,
			Opacity:   true,
			Colors:    true,
		}),
	)
)

// All custom native controls share one interruptible, neutral feedback layer
// expressed purely with MyGo 1.0 state styles and transitions (zero bindings).
func control(radius ...float32) n.Element {
	r := float32(6)
	if len(radius) > 0 {
		r = radius[0]
	}
	return controlFeedback(n.ButtonBase(), r)
}

func controlFeedback(e n.Element, radius float32, primary ...bool) n.Element {
	if len(primary) > 0 && primary[0] {
		return e.Style(s.Radius(radius), primaryFeedbackStyle)
	}
	return e.Style(s.Radius(radius), controlFeedbackStyle)
}

func textHoverStyle(rest s.Color) s.Attr {
	return s.Of(
		s.TextColor(rest),
		s.Hover(s.TextColor(s.Palette.Text)),
		s.FocusVisible(s.TextColor(s.Palette.Text)),
		s.Pressed(s.TextColor(s.Palette.Text)),
		controlTransition,
	)
}

func motionAnimation(duration time.Duration) n.Animation {
	if c := n.TryCurrent(); c != nil && n.Untrack(c.Preferences).ReduceMotion {
		duration = min(duration, 60*time.Millisecond)
	}
	return n.Animation{Duration: duration, Ease: n.EaseOut}
}

func nonMotionAnimation(duration time.Duration) n.Animation {
	if c := n.TryCurrent(); c != nil && n.Untrack(c.Preferences).ReduceMotion {
		duration = min(duration, 100*time.Millisecond)
	}
	return n.Animation{Duration: duration, Ease: n.EaseOut, NonMotion: true}
}

func liftFadeStyle(enterDur, exitDur time.Duration, enterY, exitY float32) s.Attr {
	return s.Of(
		s.Enter(s.Y(enterY), s.Opacity(0)),
		s.Exit(s.Y(exitY), s.Opacity(0)),
		n.Animate(&n.Transition{
			Animation:    n.Animation{Duration: enterDur, Ease: n.EaseOut},
			ExitDuration: exitDur,
			ExitEase:     n.EaseOut,
			Pose:         true,
			Opacity:      true,
			Colors:       true,
		}),
	)
}

func fadeStyle(duration time.Duration) s.Attr {
	return s.Of(
		s.Enter(s.Opacity(0)),
		s.Exit(s.Opacity(0)),
		n.Animate(&n.Transition{
			Animation: n.Animation{Duration: duration, Ease: n.EaseOut},
			Opacity:   true,
			Colors:    true,
		}),
	)
}

func popupMotionStyle() s.Attr {
	return popupMotionAttr
}

// Reveal the directory menu downward from its top edge. Its contents retain
// their final layout and opacity while the actual panel height opens/closes.
func workspacePopupStyle() s.Attr {
	if c := n.TryCurrent(); c != nil && n.Untrack(c.Preferences).ReduceMotion {
		return s.Of()
	}
	return workspacePopupAttr
}

func disclosureStyle(duration time.Duration) s.Attr {
	return s.Of(
		s.Enter(s.Collapse(true), s.Opacity(0)),
		s.Exit(s.Collapse(true), s.Opacity(0)),
		n.Animate(&n.Transition{
			Animation: n.Animation{Duration: duration, Ease: n.EaseOut},
			Size:      true,
			Opacity:   true,
			Colors:    true,
		}),
	)
}

func drawerMotionStyle() s.Attr {
	return drawerMotionAttr
}

func columnMotionStyle(width float32) s.Attr {
	_ = width
	return s.Of(
		s.Enter(s.Collapse(true), s.Opacity(0)),
		s.Exit(s.Collapse(true), s.Opacity(0)),
		n.Animate(&n.Transition{
			Animation: n.Animation{Duration: 200 * time.Millisecond, Ease: n.EaseOut},
			Position:  true,
			Size:      true,
			Pose:      true,
			Opacity:   true,
			Colors:    true,
		}),
	)
}

func popover(trigger n.Element, open *n.Signal[bool], build func(n.Element), place ...n.Placement) {
	trackPopupOpen(open)
	n.Watch(open.Get, func(on, was bool) {
		if was && !on && trigger.Valid() {
			trigger.Focus()
		}
	})
	n.PopoverBase(trigger, open, func(panel n.Element) {
		panel.Style(popupMotionStyle())
		build(panel)
	}, place...)
}

func fieldFeedback(e n.Element) n.Element {
	return e.Style(fieldFeedbackStyle)
}

// textField returns a styled *n.TextInputElement so callers can chain
// .Placeholder(...), .OnSubmit(...), .Password(...) before .Style(...).
func textField(value *n.Signal[string]) *n.TextInputElement {
	ed := n.TextInputBase(value)
	ed.Style(textFieldStyle)
	return ed
}

type activityPulseKey struct{}

func statusDot(label string, font n.Font, color s.Color, pulse bool, phase ...time.Time) n.Element {
	return statusDotSize(label, font, color, 6, pulse, phase...)
}

func statusDotSize(label string, font n.Font, color s.Color, size float32, pulse bool, phase ...time.Time) n.Element {
	m := inlineFontMetrics(label, font)
	var started time.Time
	if len(phase) > 0 {
		started = phase[0]
	}
	dot := conversationui.IndicatorDot(
		font,
		conversationui.IndicatorMetrics{Ascent: m.ascent, Descent: m.descent, LineHeight: 20},
		size,
		size,
		-m.center,
		color,
		pulse,
		started,
		nil,
		nil,
	)
	if pulse {
		dot.Label("进行中状态")
	} else {
		dot.Label("任务待处理")
	}
	return dot
}

func animationPointer(duration time.Duration) *n.Animation {
	a := motionAnimation(duration)
	return &a
}

// Animate the real height, not just painted bounds. Initial history mounts at
// its measured height; subsequent changes and visibility use that same clock.
func animatedContentHeight(frame n.Element, visible func() bool, duration time.Duration, build func()) *conversationui.ContentHeight {
	initial := true
	if visible != nil {
		initial = n.Untrack(visible)
	}
	return conversationui.AnimatedContentHeight(frame, visible, initial, duration, build)
}

// Transcript content owns its height animation. Callers may attach .OnDelta(...)
// on the returned *conversationui.ContentHeight to coordinate scroll follow.
func (v *View) transcriptContentHeight(frame n.Element, visible func() bool, initiallyVisible bool, duration time.Duration, build func()) *conversationui.ContentHeight {
	ch := conversationui.AnimatedContentHeight(frame, visible, initiallyVisible, duration, build)
	ch.OnDelta(func(delta float32) {
		if delta != 0 {
			if list := v.lists[v.Model.SessionID]; list != nil {
				list.ClearFollowAnimation()
			}
		}
	})
	return ch
}
