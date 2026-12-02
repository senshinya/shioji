package main

import (
	"slices"
	"time"

	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/mobileclient"
)

var (
	mobileSendEase             = ui.CubicBezier(.4, 0, 0, 1)
	mobileSendScrollAnimation  = ui.Animation{Duration: 480 * time.Millisecond, Ease: mobileSendEase}
	mobileSteerScrollAnimation = ui.Animation{Duration: 480 * time.Millisecond, Ease: ui.CubicBezier(.42, 0, .58, 1)}
	mobileSendHandoffAnimation = ui.Animation{Duration: mobileReplyFade, Ease: ui.EaseOut}
)

const mobileSentActionsFade = 120 * time.Millisecond

// Only the composer that submitted the message may hold its space. A remote
// client submitting to the same turn must not resize this client's composer.
type mobileSendScroll struct {
	operation, epoch       string
	workspace              string
	composerProgress, from float32
	extraHeight, extraFrom float32
	progress, elapsed      float32
	started                bool
	steer, queued          bool
	afterToolFooter        bool
	fromNotice             bool
	keyboardComposer       bool
	source, composerSource ui.Rect
	composerBounds         ui.Rect
	began                  time.Time
	provisional            *domain.Item
	receiptWithoutRow      time.Time
	previous               []*mobileSendScroll
}

func (s *mobileSendScroll) animation() ui.Animation {
	anim := mobileSendScrollAnimation
	if s.steer {
		anim = mobileSteerScrollAnimation
	}
	if s.afterToolFooter {
		anim.Duration = max(0, anim.Duration-mobileReplyFade)
	}
	return anim
}

func (s *mobileSendScroll) begin(operation, epoch string, source ui.Rect, steer, queued bool) {
	prev := s.previous
	if s.operation != "" && s.operation != operation && (!s.started || s.progress < 1) {
		archived := *s
		archived.previous = nil
		archived.provisional = nil
		prev = append(prev, &archived)
		if len(prev) > 4 {
			prev = prev[len(prev)-4:]
		}
	}
	*s = mobileSendScroll{
		operation: operation, epoch: epoch,
		composerProgress: s.composerProgress, from: s.composerProgress,
		extraHeight: s.extraHeight, extraFrom: s.extraHeight,
		composerSource: s.composerBounds, composerBounds: s.composerBounds,
		steer: steer, queued: queued,
		previous: prev,
	}
	s.setSource(source)
}

func (s *mobileSendScroll) setSource(source ui.Rect) {
	if source.W > 0 && source.H > 0 {
		s.source = ui.Rect{X: source.X - 13, Y: source.Y - 9, W: source.W + 26, H: source.H + 18}
	} else if !s.queued {
		s.source = s.composerBounds
	}
}

func (s *mobileSendScroll) motionFor(id string) *mobileSendScroll {
	if s == nil || id == "" {
		return nil
	}
	if s.operation != "" && "input:"+s.operation == id {
		return s
	}
	for _, prev := range slices.Backward(s.previous) {
		if prev != nil && prev.operation != "" && "input:"+prev.operation == id {
			return prev
		}
	}
	return nil
}

func (s *mobileSendScroll) markAfterToolFooter(id string) {
	if motion := s.motionFor(id); motion != nil && !motion.started {
		motion.afterToolFooter = true
	}
}

func (s *mobileSendScroll) finishCurrent() {
	if s == nil {
		return
	}
	s.operation = ""
	s.provisional = nil
	s.started = false
	s.afterToolFooter = false
	s.receiptWithoutRow = time.Time{}
}

func (s *mobileSendScroll) reveal(c *ui.Context, frame ui.Element, list *ui.ListState, model *app.Model,
	items []domain.Item, rows []mobileclient.TranscriptRow, baseToDisplay []int, offset int, enabled, steerHolding bool) {
	s.advancePrevious(c, frame, model, items, rows, enabled)
	if s.operation == "" {
		return
	}
	if s.started && s.progress >= 1 {
		s.finishCurrent()
		return
	}
	if s.began.IsZero() {
		s.began = c.Now()
	}
	if c.Preferences().ReduceMotion || model.ConnectionEpoch != s.epoch || model.UncertainSubmissions[s.operation] ||
		(!s.started && c.Now().Sub(s.began) > 15*time.Second) {
		s.finishCurrent()
		return
	}
	if !enabled {
		return
	}

	input := "input:" + s.operation
	for i, row := range rows {
		if row.Footer != "" {
			continue
		}
		item := items[row.First]
		if item.ID != input {
			continue
		}
		if item.Status != "sent" {
			if s.steer {
				// Steered messages wait until accepted by the harness so the prior
				// footer can complete its handoff before mounting the user row.
				if item.Status != "" {
					if item.Status != "dispatching" {
						s.finishCurrent()
					}
					return
				}
			} else {
				if s.provisional == nil {
					continue
				}
				if item.Status != "dispatching" && item.Status != "" {
					s.finishCurrent()
					return
				}
			}
		}
		di := i
		if i < len(baseToDisplay) {
			di = baseToDisplay[i]
		}
		if s.advance(frame) {
			anim := s.animation()
			switch {
			case s.steer:
				list.ScrollToEnd(anim)
			case s.workspace != "":
				list.AnchorRow(offset+di, 100, anim)
			case !s.queued || list.AtEnd():
				// Automatic queue dispatch only follows an existing bottom reader.
				list.ScrollToEnd(anim)
			}
		}
		if s.started && s.progress < 1 {
			// Keep single-owner scroll control while send/steer flight is active.
			list.FollowAnimation = nil
		}
		return
	}
	// The preceding progress row can become a taller reply footer before the
	// new message is visible. Let the list follow that height change unless a
	// steer footer handoff owns the transition (which drains followLag cleanly).
	if !steerHolding {
		list.FollowAnimation = &mobileSendHandoffAnimation
	}
	for _, item := range items {
		if item.ID == input {
			// The prior running footer may still be handing off to its summary.
			return
		}
	}
	if _, pending := model.Pending[s.operation]; pending {
		return
	}
	// A receipt can arrive a frame before its journal row. Bound that visual
	// hold so a rejected or interrupted send does not retain the old geometry.
	if s.receiptWithoutRow.IsZero() {
		s.receiptWithoutRow = c.Now()
	}
	if c.Now().Sub(s.receiptWithoutRow) >= mobileReplyFade {
		s.finishCurrent()
		return
	}
	c.AnimationFrame()
}

func (s *mobileSendScroll) advancePrevious(c *ui.Context, frame ui.Element, model *app.Model,
	items []domain.Item, rows []mobileclient.TranscriptRow, enabled bool) {
	if len(s.previous) == 0 {
		return
	}
	reduce := c.Preferences().ReduceMotion
	s.previous = slices.DeleteFunc(s.previous, func(prev *mobileSendScroll) bool {
		if prev == nil || prev.operation == "" || reduce || model.ConnectionEpoch != prev.epoch ||
			model.UncertainSubmissions[prev.operation] {
			return true
		}
		if prev.began.IsZero() {
			prev.began = c.Now()
		}
		if !prev.started && c.Now().Sub(prev.began) > 15*time.Second {
			return true
		}
		if !enabled {
			return false
		}
		if prev.started {
			prev.advance(frame)
			return prev.progress >= 1
		}
		input := "input:" + prev.operation
		for _, row := range rows {
			if row.Footer != "" {
				continue
			}
			item := items[row.First]
			if item.ID != input {
				continue
			}
			if item.Status == "" || item.Status == "sent" {
				prev.advance(frame)
				return prev.progress >= 1
			}
			if item.Status != "dispatching" {
				return true
			}
			return false
		}
		return false
	})
}

func (s *mobileSendScroll) advance(frame ui.Element) bool {
	motionKey := "accepted-message:" + s.operation
	starting := !s.started
	if starting {
		frame.Jump(motionKey, 0)
		s.started = true
	}
	animation := s.animation()
	if animation.Duration <= 0 {
		s.elapsed, s.progress = 1, 1
		return starting
	}
	s.elapsed = frame.AnimateTo(motionKey, 1, ui.Animation{Duration: animation.Duration, Ease: ui.Linear})
	s.progress = animation.Ease(s.elapsed)
	return starting
}

func (s *mobileSendScroll) flying(id string) bool {
	motion := s.motionFor(id)
	return motion != nil && motion.operation != "" && motion.started && motion.progress < 1 && motion.source.W > 0
}

func (s *mobileSendScroll) actionsOpacity(id string) float32 {
	motion := s.motionFor(id)
	if motion != nil && motion.started && motion.progress < 1 && motion.source.W > 0 {
		dur := motion.animation().Duration
		if dur <= 0 {
			return 1
		}
		fade := float32(mobileSentActionsFade) / float32(dur)
		return ui.EaseOut(max(0, (motion.elapsed-(1-fade))/fade))
	}
	return 1
}

func (s *mobileSendScroll) replyFooterDelay(id string) time.Duration {
	motion := s.motionFor(id)
	if motion == nil || !motion.started || motion.progress >= 1 || motion.source.W <= 0 {
		return 0
	}
	remaining := time.Duration((1 - motion.elapsed) * float32(motion.animation().Duration))
	return max(0, remaining-mobileReplyFade)
}

func (s *mobileSendScroll) bubble(c *ui.Context, bubble ui.Element, id string) {
	motion := s.motionFor(id)
	if motion != nil && motion.started && motion.progress < 1 && motion.source.W > 0 {
		animation := motion.animation()
		if !motion.fromNotice {
			bubble.Background(palette(c).inset.Alpha(motion.progress))
		}
		bubble.Transition(ui.ElementTransition{From: &motion.source, Duration: animation.Duration,
			Ease: animation.Ease, Position: true, Lift: true})
	}
}
