//go:build ios || android

package main

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/domain"
)

const mobileToolCallEntrance = 200 * time.Millisecond

type mobileToolCallArrivals map[string]time.Time

func (a *mobileToolCallArrivals) observe(now time.Time, tools []domain.Item, animate bool) {
	current := make(mobileToolCallArrivals, len(tools))
	for _, tool := range tools {
		var start time.Time
		if animate && *a != nil {
			var seen bool
			start, seen = (*a)[tool.ID]
			if !seen {
				start = now
			}
		}
		current[tool.ID] = start
	}
	*a = current
}

func (a mobileToolCallArrivals) progress(now time.Time, id string) float32 {
	start := a[id]
	if start.IsZero() {
		return 1
	}
	elapsed := min(1, float32(now.Sub(start))/float32(mobileToolCallEntrance))
	return ui.EaseOut(max(0, elapsed))
}

func mobileToolCallLayout(progress float32, build func(ui.Element)) {
	mobileToolCallLayoutReactive(func() float32 { return progress }, build)
}

func mobileToolCallLayoutReactive(progress func() float32, build func(ui.Element)) {
	c := ui.Current()
	slot := ui.Column().Style(s.Width(s.Fill), s.NoShrink(true))
	slot.Children(func() {
		content := ui.Column().Key("natural-call").Style(
			s.Width(s.Fill), s.NoShrink(true),
			s.Dynamic(func() s.Attr {
				if progress() < 1 && !c.Preferences().ReduceMotion {
					return s.Of(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0))
				}
				return s.Of()
			}),
		)
		slot.Style(
			s.Dynamic(func() s.Attr {
				p := progress()
				if p >= 1 {
					return s.Of()
				}
				if c.Preferences().ReduceMotion {
					return s.Opacity(p)
				}
				// The outer virtual list measures this slot. Keep the call's text
				// and controls at their natural size inside the animated clip.
				return s.Of(
					s.Height(s.Px(content.Size().Get().Height*p)),
					s.Overflow(s.ClipY),
					s.Opacity(p),
				)
			}),
		).IgnoreInput(func() bool {
			return progress() == 0 && !c.Preferences().ReduceMotion
		}).AccessHidden(func() bool {
			return progress() == 0 && !c.Preferences().ReduceMotion
		})
		build(content)
	})
}
