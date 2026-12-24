package ui

import (
	"time"

	n "github.com/egoist/mygo/ui"
)

// A disclosure reports intermediate sizes during layout, sometimes several
// in one frame. Consume only the final measurement on the next display tick.
// Keep the existing EaseOut response to each displayed size, including the
// tail after the last measurement, without starting a tween per layout pass.
type measuredPanelHeight struct {
	shown        *n.Signal[float32]
	loop         *n.FrameLoop
	duration     time.Duration
	from, target float64
	since        time.Time
}

func newMeasuredPanelHeight(initial float32, duration time.Duration) *measuredPanelHeight {
	h := &measuredPanelHeight{
		shown:    n.NewSignal(initial).OwnedWrite(),
		from:     float64(initial),
		target:   float64(initial),
		duration: duration,
	}
	h.loop = n.OnFrame(func(f n.Frame) bool {
		if f.Now.Sub(h.since) >= h.duration || n.Current().Preferences().ReduceMotion {
			h.from = h.target
			h.shown.Set(float32(h.target))
			return false
		}
		h.shown.Set(float32(h.sample(f.Now)))
		return true
	})
	h.loop.Stop()
	return h
}

func (h *measuredPanelHeight) sample(now time.Time) float64 {
	elapsed := now.Sub(h.since)
	if elapsed >= h.duration {
		return h.target
	}
	p := n.EaseOut(float32(elapsed.Seconds() / h.duration.Seconds()))
	return h.from + (h.target-h.from)*float64(p)
}

func (h *measuredPanelHeight) jump(height float32) {
	h.loop.Stop()
	h.from, h.target = float64(height), float64(height)
	h.shown.Set(height)
}

func (h *measuredPanelHeight) measure(height float32) {
	c := n.Current()
	if n.Untrack(c.Preferences).ReduceMotion {
		h.jump(height)
		return
	}
	if float64(height) == h.target {
		return
	}
	now := c.Now()
	if !h.since.Equal(now) {
		h.from = h.sample(now)
		h.since = now
	}
	h.target = float64(height)
	if h.from == h.target {
		h.jump(height)
		return
	}
	h.loop.Start()
}
