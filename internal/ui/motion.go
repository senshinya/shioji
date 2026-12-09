package ui

import (
	"math"
	"time"

	n "github.com/egoist/mygo/ui"

	"shioji/internal/conversationui"
)

var conversationFollowAnimation = conversationui.TranscriptFollowAnimation

var snappyEase = n.CubicBezier(.2, 0, 0, 1)

type toolDisclosureMotion struct {
	from, to  float32
	start     time.Time
	duration  time.Duration
	maxHeight float32
	fromEnd   bool
	ease      func(float32) float32
}

func toolDisclosureEase(t float32) float32 {
	u := 1 - max(0, min(1, t))
	return 1 - u*u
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
	return toolDisclosureEase(position), active
}

// All custom native controls share one interruptible, neutral feedback layer.
// It paints below content, preserving selected surfaces, glyph colors and layout.
func control(c *n.Context, radius ...float32) n.Element {
	r := float32(6)
	if len(radius) > 0 {
		r = radius[0]
	}
	return controlFeedback(c, n.ButtonBase(c), r)
}

func controlFeedback(c *n.Context, e n.Element, radius float32, primary ...bool) n.Element {
	alpha := float32(0)
	if e.Hovered() || e.FocusVisible() {
		alpha = .055
	}
	if e.Pressed() {
		alpha = .11
	}
	shade := n.RGBA(0, 0, 0, alpha)
	if c.Theme().Dark {
		shade = n.RGBA(255, 255, 255, alpha)
	}
	if len(primary) > 0 && primary[0] {
		ink := c.Theme().AccentText
		shade = n.RGBA(ink.R, ink.G, ink.B, alpha)
	}
	color := e.AnimateColor("control-feedback", shade, motionAnimation(c, 120*time.Millisecond))
	return e.Draw(func(p *n.Painter, r n.Rect) {
		// An exit snapshot can paint after this frame-scoped control expires.
		if e.Valid() && !e.IsDisabled() {
			p.Fill(r, color, radius)
		}
	})
}

func textHoverColor(c *n.Context, e n.Element, rest n.Color) n.Color {
	return namedTextHoverColor(c, e, "text-hover", rest)
}

func namedTextHoverColor(c *n.Context, e n.Element, key string, rest n.Color) n.Color {
	target := rest
	if e.Hovered() || e.FocusVisible() || e.Pressed() {
		target = c.Theme().Text
	}
	return e.AnimateColor(key, target, motionAnimation(c, 120*time.Millisecond))
}

func motionAnimation(c *n.Context, duration time.Duration) n.Animation {
	if c.Preferences().ReduceMotion {
		duration = min(duration, 60*time.Millisecond)
	}
	return n.Animation{Duration: duration, Ease: n.EaseOut}
}

func nonMotionAnimation(c *n.Context, duration time.Duration) n.Animation {
	if c.Preferences().ReduceMotion {
		duration = min(duration, 100*time.Millisecond)
	}
	return n.Animation{Duration: duration, Ease: n.EaseOut, NonMotion: true}
}

func liftFadeMotion(c *n.Context, enterDur, exitDur time.Duration, enterY, exitY float32) n.ElementTransition {
	if c.Preferences().ReduceMotion {
		d := min(enterDur, 60*time.Millisecond)
		return n.ElementTransition{
			Duration:     d,
			ExitDuration: d,
			Ease:         n.EaseOut,
			Colors:       true,
			Enter:        &n.Motion{Opacity: 0},
			Exit:         &n.Motion{Opacity: 0},
		}
	}
	return n.ElementTransition{
		Duration:     enterDur,
		ExitDuration: exitDur,
		Ease:         n.EaseOut,
		ExitEase:     n.EaseOut,
		Colors:       true,
		Enter:        &n.Motion{Y: enterY, Opacity: 0},
		Exit:         &n.Motion{Y: exitY, Opacity: 0},
	}
}

func fadeMotion(c *n.Context, duration time.Duration) n.ElementTransition {
	a := motionAnimation(c, duration)
	return n.ElementTransition{Duration: a.Duration, Ease: a.Ease, Colors: true, Enter: &n.Motion{Opacity: 0}, Exit: &n.Motion{Opacity: 0}}
}

func popupMotion(c *n.Context) n.ElementTransition {
	a := motionAnimation(c, 120*time.Millisecond)
	exitDur := 100 * time.Millisecond
	enter, exit := n.Motion{Scale: .92}, n.Motion{Scale: .96}
	if c.Preferences().ReduceMotion {
		enter.Scale, exit.Scale = 1, 1
		exitDur = a.Duration
	}
	return n.ElementTransition{Duration: a.Duration, ExitDuration: exitDur, Ease: a.Ease, Colors: true, AnchorOrigin: true, Enter: &enter, Exit: &exit}
}

func popover(c *n.Context, trigger n.Element, open *bool, build func(n.Element)) n.Element {
	panel := n.PopoverBase(c, trigger, open, func(panel n.Element) {
		panel.Transition(popupMotion(c))
		build(panel)
	})
	if panel.Dismissed() {
		trigger.Focus()
	}
	if open != nil && *open {
		notePopupOpen(c)
	}
	return panel
}

// Reveal the directory menu downward from its top edge. Its contents retain
// their final layout and opacity while the actual panel height opens/closes.
func workspacePopupMotion(c *n.Context) n.ElementTransition {
	if c.Preferences().ReduceMotion {
		return n.ElementTransition{Duration: -1}
	}
	pose := n.Motion{Collapse: true, Opacity: 1}
	return n.ElementTransition{Duration: 180 * time.Millisecond, Ease: n.EaseOut, Size: true, Enter: &pose, Exit: &pose}
}

func disclosureMotion(c *n.Context, duration time.Duration) n.ElementTransition {
	a := motionAnimation(c, duration)
	pose := n.Motion{Collapse: !c.Preferences().ReduceMotion}
	return n.ElementTransition{Duration: a.Duration, Ease: a.Ease, Size: !c.Preferences().ReduceMotion, Colors: true, Enter: &pose, Exit: &pose}
}

func drawerMotion(c *n.Context) n.ElementTransition {
	a := motionAnimation(c, 200*time.Millisecond)
	pose := n.Motion{X: 12}
	if c.Preferences().ReduceMotion {
		pose.X = 0
	}
	return n.ElementTransition{Duration: a.Duration, Ease: a.Ease, Position: !c.Preferences().ReduceMotion, Size: !c.Preferences().ReduceMotion, Colors: true, Enter: &pose, Exit: &pose}
}

func columnMotion(c *n.Context, width float32) n.ElementTransition {
	motion := disclosureMotion(c, 200*time.Millisecond)
	if !c.Preferences().ReduceMotion {
		motion.Position = true
		motion.Enter.X, motion.Exit.X = width, width
	}
	return motion
}

func fieldFeedback(c *n.Context, e n.Element) n.Element {
	border := c.Theme().Border
	if e.Hovered() {
		border = border.Mix(c.Theme().TextMuted, .3)
	}
	if e.FocusWithin() {
		border = border.Mix(c.Theme().TextMuted, .55)
	}
	return e.Border(1, e.AnimateColor("field-border", border, motionAnimation(c, 120*time.Millisecond)))
}

func textField(c *n.Context, value *string) n.Element {
	t := c.Theme()
	return fieldFeedback(c, n.TextInputBase(c, value).SelectionColor(editorSelection(t)).Padding(t.Space(1.5), t.Space(2.5)).Radius(t.Radius).Background(t.Surface).Border(1, t.Border))
}

type activityPulseKey struct{}

func statusDot(c *n.Context, label string, font n.Font, color n.Color, pulse bool, phase ...time.Time) n.Element {
	return statusDotSize(c, label, font, color, 6, pulse, phase...)
}
func statusDotSize(c *n.Context, label string, font n.Font, color n.Color, size float32, pulse bool, phase ...time.Time) n.Element {
	m := inlineFontMetrics(label, font)
	dot := n.RichText(c, n.Span{Text: "\uFFFC", ObjectWidth: size, ObjectHeight: m.ascent, ObjectDescent: m.descent}).
		Font(font.Family).FontSize(font.Size).FontWeight(font.Weight).FixedLineHeight(20).Role(n.RoleNone)
	if pulse {
		dot.Label("进行中状态")
	} else {
		dot.Label("任务待处理")
	}
	started := *n.Local(dot, activityPulseKey{}, func() time.Time { return c.Now() })
	if len(phase) > 0 {
		started = phase[0]
	}
	reduce := c.Preferences().ReduceMotion
	dot.DrawObjects(func(p *n.Painter, _ int, r n.Rect) {
		r.Y += m.ascent - (size/2 + m.center)
		r.W, r.H = size, size
		alpha := float32(1)
		if pulse && !reduce {
			phase := p.Now().Sub(started).Seconds() / 1.4
			alpha = .4 + .6*float32((1-math.Cos(2*math.Pi*phase))/2)
			p.AnimationFrameRate(30)
		}
		p.Fill(r, color.Alpha(alpha), size/2)
	})
	return dot
}

func animationPointer(c *n.Context, duration time.Duration) *n.Animation {
	a := motionAnimation(c, duration)
	return &a
}

// Animate the real height, not just painted bounds. Initial history mounts at
// its measured height; subsequent changes and visibility use that same clock.
func animatedContentHeight(c *n.Context, frame n.Element, visible bool, duration time.Duration, build func() float32) {
	conversationui.AnimatedContentHeight(c, frame, visible, visible, duration, build)
}

// Transcript content owns its height animation. The list must apply that
// movement directly rather than add a second live-output follow animation.
func (v *View) transcriptContentHeight(c *n.Context, frame n.Element, visible, initiallyVisible bool, duration time.Duration, build func() float32) {
	delta := conversationui.AnimatedContentHeight(c, frame, visible, initiallyVisible, duration, build)
	if delta != 0 {
		if list := v.lists[v.Model.SessionID]; list != nil {
			list.FollowAnimation = nil
		}
	}
}
