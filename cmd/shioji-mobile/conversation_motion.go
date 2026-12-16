//go:build ios || android

package main

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/conversationui"
	"shioji/internal/mobileclient"
)

var mobileComposerMotionEase = ui.CubicBezier(.4, 0, .2, 1)

func mobileFeedbackFade(duration time.Duration) s.Attr {
	return s.Of(
		s.Enter(s.Opacity(0)),
		s.Exit(s.Opacity(0)),
		ui.Animate(&ui.Transition{
			Animation: ui.Animation{Duration: duration, Ease: ui.EaseOut},
			Opacity:   true,
		}),
	)
}

func mobilePositionMotion() ui.Animation {
	c := ui.Current()
	if ui.Untrack(c.Preferences).ReduceMotion {
		return ui.Animation{}
	}
	return ui.Animation{Duration: 240 * time.Millisecond, Ease: ui.EaseOut}
}

func mobileOutputFollowMotion() ui.Animation {
	c := ui.Current()
	if ui.Untrack(c.Preferences).ReduceMotion {
		return ui.Animation{}
	}
	return ui.Animation{Duration: 160 * time.Millisecond, Ease: ui.EaseOut}
}

// Animate the occupied layout while keeping the outgoing contents inert.
func mobilePanelPresenceReactive(frame ui.Element, visible func() bool, duration time.Duration, build func()) *conversationui.ContentHeight {
	if visible == nil {
		visible = func() bool { return false }
	}
	frame.Style(s.Overflow(s.Clip))
	return conversationui.AnimatedContentHeight(frame, visible, ui.Untrack(visible), duration, build)
}

func mobileDockPanelGap(frame ui.Element, h *conversationui.ContentHeight) {
	if h == nil {
		return
	}
	frame.Style(s.Dynamic(func() s.Attr {
		frac := h.ShownFraction()
		if frac >= 1 {
			return s.Of()
		}
		return s.Margin(0, 0, -composerPanelGap*(1-frac), 0)
	}))
}

func mobileDockPanelPresence(frame ui.Element, visible func() bool, duration time.Duration, build func()) *conversationui.ContentHeight {
	h := mobilePanelPresenceReactive(frame, visible, duration, build)
	mobileDockPanelGap(frame, h)
	return h
}

func mobilePanelPresence(frame ui.Element, visible bool, duration time.Duration, build func()) float32 {
	h := mobilePanelPresenceReactive(frame, func() bool { return visible }, duration, build)
	shown, _, _, _ := h.CollapseState()
	if shown <= 0 {
		return 0
	}
	return shown + composerPanelGap
}

type mobileActivityCaption struct {
	filter     conversationui.ActivityCaptionFilter
	tickCancel func()
}

func (m *mobileActivityCaption) update(owner, label string, onWake ...func()) string {
	c := ui.TryCurrent()
	now := time.Now()
	reduceMotion := false
	if c != nil {
		now = c.Now()
		reduceMotion = ui.Untrack(c.Preferences).ReduceMotion
	}
	shown, wait := m.filter.Update(now, owner, label, reduceMotion)
	if wait > 0 && c != nil && len(onWake) > 0 && onWake[0] != nil {
		if m.tickCancel != nil {
			m.tickCancel()
		}
		wake := onWake[0]
		m.tickCancel = c.After(wait, func() {
			m.tickCancel = nil
			wake()
		})
	}
	return shown
}

type mobileDraftHeight struct {
	text        string
	width, size float32
	height      float32
}

// Only changes to the measured multiline space start a new animation.
// Keyboard and send progress already have their own frame clocks.
func mobileComposerGrowth(send *mobileSendScroll, queued func() bool, measure func() float32) func(float32) float32 {
	extra := ui.NewAnimated(0, ui.Animation{Duration: mobileQueueArrivalDuration, Ease: mobileComposerMotionEase})
	ui.Watch(measure, func(height, _ float32) {
		if queued() {
			extra.Set(height)
		} else {
			extra.Jump(height)
		}
	})
	return func(progress float32) float32 {
		send.extraHeight = extra.Get()
		return send.extraHeight * progress
	}
}

func mobileComposerExtraHeight(width float32, draft *mobileDraftEditor, text string, baseHeight float32) float32 {
	if width <= 0 {
		return 0
	}
	c := ui.TryCurrent()
	fontFamily := ""
	textScale := float32(1)
	reduceMotion := false
	if c != nil {
		fontFamily = ui.Untrack(c.Theme).Font
		textScale = ui.Untrack(c.Preferences).TextScale
		reduceMotion = ui.Untrack(c.Preferences).ReduceMotion
	}
	font := ui.Font{Family: fontFamily, Size: bodyTextSize * textScale}
	// Never shape an unbounded pasted document just to measure the dock.
	if len(text) > 2048 {
		text = text[:2048]
	}
	send := &draft.sendScroll
	metric := &send.draftMetric
	// An empty editor changes width on every keyboard frame. It never
	// needs multiline space, but a departing message may still release it.
	if text == "" {
		metric.height = 0
		metric.text = ""
	} else if metric.text != text || metric.width != width || metric.size != font.Size {
		if c == nil {
			return send.extraHeight
		}
		metric.text, metric.width, metric.size = text, width, font.Size
		lines := min(6, len(ui.ShapeText(text, fontStyleAttr(font), width).Lines))
		metric.height = float32(lines)*composerLineHeight() + 2*mobileclient.ComposerEditorPadding
	}
	extra := max(0, min(96, metric.height-baseHeight))
	shown := extra
	if !reduceMotion && send.operation != "" && !send.queued && extra == 0 && send.extraFrom > 0 {
		// Release multiline composer height on the same timeline as the lifted message.
		target := send.extraFrom
		if send.started {
			target = send.extraFrom * (1 - send.progress)
		}
		shown = target
	}
	return shown
}
