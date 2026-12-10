package conversationui

import (
	"math"
	"time"

	"github.com/egoist/mygo/ui"
)

const IndicatorHandoffDuration = 200 * time.Millisecond

// IndicatorSlotWidth grows with the incoming label and gives the outgoing
// label time to fade before reclaiming space beside the clock.
func IndicatorSlotWidth(from, to, fraction float32) float32 {
	if to < from {
		fraction = max(0, min(1, (fraction-.35)/.65))
	}
	return from + (to-from)*ui.EaseOut(fraction)
}

// IndicatorCaptionPose is shared by the native desktop and mobile caption
// renderers. The elapsed clock sits outside this fade.
type IndicatorCaptionPose struct {
	Width, OutgoingOpacity, IncomingOpacity float32
}

func IndicatorCaptionAt(fromWidth, toWidth, fraction float32) IndicatorCaptionPose {
	return IndicatorCaptionPose{
		Width:           IndicatorSlotWidth(fromWidth, toWidth, fraction),
		OutgoingOpacity: max(0, 1-fraction/.45),
		IncomingOpacity: ui.EaseOut(max(0, min(1, (fraction-.15)/.75))),
	}
}

// IndicatorToolTitleArrival moves the title and chevron into the available
// space beside an incoming live indicator. The title reaches a readable width
// before its ink fades in.
func IndicatorToolTitleArrival(width, fraction float32) (IndicatorCaptionPose, float32) {
	return IndicatorCaptionPose{
		Width:           width * ui.EaseOut(fraction),
		IncomingOpacity: ui.EaseOut(max(0, min(1, (fraction-.10)/.75))),
	}, ui.EaseOut(max(0, min(1, (fraction-.25)/.75)))
}

// IndicatorToolTitleClosing keeps the old summary visible while the Tool
// Group's title takes over the heading on a shared morph clock.
func IndicatorToolTitleClosing(fromWidth, toWidth, fraction float32) IndicatorCaptionPose {
	return IndicatorCaptionPose{
		Width:           fromWidth + (toWidth-fromWidth)*min(1, fraction/.22),
		OutgoingOpacity: max(0, min(1, (.28-fraction)/.18)),
		IncomingOpacity: max(0, min(1, (fraction-.22)/.18)),
	}
}

// IndicatorFraction samples the handoff independently of which transcript
// row currently paints it.
func IndicatorFraction(now, start time.Time, duration time.Duration, reduce bool) float32 {
	if start.IsZero() || duration <= 0 || reduce {
		return 1
	}
	return max(0, min(1, float32(now.Sub(start))/float32(duration)))
}

// IndicatorGlideOffset places the new row's indicator at its previous visual
// position and moves it back to its natural layout position.
func IndicatorGlideOffset(from, to ui.Point, fraction float32) ui.Point {
	remaining := 1 - ui.EaseOut(fraction)
	return ui.Point{X: (from.X - to.X) * remaining, Y: (from.Y - to.Y) * remaining}
}

type indicatorCaptionState struct {
	current, outgoing string
	changedAt         time.Time
}

// StatusCaption renders the same native status-caption slot on Mac and iOS.
// The caption has its own clock because activity debouncing can outlast the
// start of a row-to-row handoff. The caller lays out the opaque clock next to it.
func StatusCaption(c *ui.Context, label, origin string, font ui.Font, height, gap float32, draw func(*ui.Context, string, float32) ui.Element) bool {
	slot := ui.Row(c).Height(height).AlignItems(ui.Baseline).Shrink(0)
	state := ui.Local(slot, "indicator-caption", func() indicatorCaptionState {
		if origin == "" {
			origin = label
		}
		return indicatorCaptionState{current: origin}
	})
	if c.Preferences().ReduceMotion {
		state.current, state.outgoing = label, ""
	} else if state.current != label {
		state.outgoing, state.current, state.changedAt = state.current, label, c.Now()
	}
	inWidth, _ := ui.ShapeText(label, font, 0).Size()
	pose := IndicatorCaptionPose{Width: inWidth, IncomingOpacity: 1}
	outWidth := float32(0)
	if state.outgoing != "" {
		progress := IndicatorFraction(c.Now(), state.changedAt, IndicatorHandoffDuration, false)
		if progress == 1 {
			state.outgoing = ""
		} else {
			outWidth, _ = ui.ShapeText(state.outgoing, font, 0).Size()
			pose = IndicatorCaptionAt(outWidth, inWidth, progress)
			if gap > 0 {
				pose.IncomingOpacity *= max(0, min(1, 1-(inWidth-pose.Width)/gap))
			}
			c.AnimationFrame()
		}
	}
	slot.Width(pose.Width).MinWidth(pose.Width).Children(func() {
		draw(c.Key("incoming"), label, inWidth).MinWidth(inWidth + 1).Shrink(0).Opacity(pose.IncomingOpacity)
		if pose.OutgoingOpacity > 0 {
			draw(c.Key("outgoing"), state.outgoing, outWidth).MinWidth(outWidth + 1).Shrink(0).Absolute().Left(0).Top(0).Opacity(pose.OutgoingOpacity)
		}
	})
	return state.outgoing == ""
}

// IndicatorHandoff is the outgoing indicator captured before a native
// transcript row gives up its slot.
type IndicatorHandoff struct {
	Label       string
	Started     *time.Time
	Phase       time.Time
	At          time.Time
	Duration    time.Duration
	Origin      ui.Point
	Prefix      float32
	GlideDeltaY float32
}

func (h *IndicatorHandoff) Fraction(now time.Time, reduce bool) float32 {
	if h == nil {
		return 1
	}
	return IndicatorFraction(now, h.At, h.Duration, reduce)
}

// IndicatorCaptionFilter prevents a brief tool or reasoning phase from
// flashing. Both platform projections feed the same visible-caption state.
type IndicatorCaptionFilter struct {
	Current, Candidate string
	Since, HoldUntil   time.Time
}

func (s *IndicatorCaptionFilter) Update(c *ui.Context, label string) string {
	if s.Current == label {
		s.Candidate = ""
		return label
	}
	now := c.Now()
	transient := label == "正在思考" || label == "正在执行工具" || label == "正在执行命令"
	if !transient {
		s.Candidate = ""
	} else if s.Candidate != label {
		s.Candidate, s.Since = label, now
	}
	wait := s.HoldUntil
	if transient && s.Since.Add(180*time.Millisecond).After(wait) {
		wait = s.Since.Add(180 * time.Millisecond)
	}
	if now.Before(wait) {
		c.After(wait.Sub(now))
		return s.Current
	}
	s.Current, s.Candidate = label, ""
	if transient {
		hold := 500 * time.Millisecond
		if !c.Preferences().ReduceMotion {
			hold += 180 * time.Millisecond
		}
		s.HoldUntil = now.Add(hold)
	}
	return label
}

const ToolDisclosureDuration = 160 * time.Millisecond

func ToolDisclosureEase(t float32) float32 {
	u := 1 - max(0, min(1, t))
	return 1 - u*u
}

// ToolDisclosurePosition returns the uneased position for a reverse gesture,
// or the visible position when sampling the current disclosure.
func ToolDisclosurePosition(from, to float32, start time.Time, duration time.Duration, ease func(float32) float32, now time.Time, visible bool) (float32, bool) {
	if now.Sub(start) >= duration {
		return to, false
	}
	fraction := IndicatorFraction(now, start, duration, false)
	if ease != nil {
		position := from + (to-from)*ease(fraction)
		if !visible {
			position = 1 - float32(math.Sqrt(float64(1-max(0, min(1, position)))))
		}
		return position, true
	}
	position := from + (to-from)*fraction
	if visible {
		position = ToolDisclosureEase(position)
	}
	return position, true
}

func IndicatorDisclosureLift(distance, reveal float32, fromEnd bool) float32 {
	if fromEnd {
		return -distance * (1 - reveal)
	}
	return -distance * max(0, 1-reveal/.25)
}

const IndicatorGlideDuration = 180 * time.Millisecond

type IndicatorExitPose struct {
	Caption                           IndicatorCaptionPose
	MarkerOpacity, SettledIconOpacity float32
}

// IndicatorExitAt releases the folded slot while either settling in place or
// yielding the entire live marker and clock to another row.
func IndicatorExitAt(fromWidth, toWidth, liveWeight float32, transfers bool) IndicatorExitPose {
	u := max(0, min(1, 1-liveWeight))
	pose := IndicatorExitPose{
		Caption: IndicatorCaptionPose{
			Width:           IndicatorSlotWidth(fromWidth, toWidth, u),
			OutgoingOpacity: max(0, 1-u/.45),
			IncomingOpacity: ui.EaseOut(max(0, min(1, (u-.25)/.75))),
		},
		MarkerOpacity:      liveWeight,
		SettledIconOpacity: u,
	}
	if transfers {
		pose.Caption.OutgoingOpacity = 0
		pose.MarkerOpacity = 0
		pose.SettledIconOpacity = ui.EaseOut(max(0, min(1, (u-.10)/.45)))
	}
	return pose
}
