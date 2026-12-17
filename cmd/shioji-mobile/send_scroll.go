//go:build ios || android

package main

import (
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/conversationui"
	"shioji/internal/domain"
	"shioji/internal/mobileclient"
)

var (
	mobileSendEase             = ui.CubicBezier(.4, 0, 0, 1)
	mobileSendScrollAnimation  = ui.Animation{Duration: 480 * time.Millisecond, Ease: mobileSendEase}
	mobileSteerScrollAnimation = ui.Animation{Duration: 480 * time.Millisecond, Ease: ui.CubicBezier(.42, 0, .58, 1)}
	mobileSendHandoffAnimation = ui.Animation{Duration: mobileReplyFade, Ease: ui.EaseOut}
)

const (
	mobileSentActionsFade = 120 * time.Millisecond
	// Keep the lifted From transition registered briefly after progress reaches 1
	// so MyGo's animateRetainedSources finishes settling r.fromMoving cleanly.
	mobileSendSettleGrace = 60 * time.Millisecond
	mobileSendJournalWait = 15 * time.Second
)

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
	awaitingTurn           bool
	opensProgressSpace     bool
	source, composerSource ui.Rect
	composerBounds         ui.Rect
	began                  time.Time
	flightStart            time.Time
	settledAt              time.Time
	bubbleDuration         time.Duration
	provisional            *domain.Item
	provisionalEpoch       string
	receiptWithoutRow      time.Time
	previous               []*mobileSendScroll
	previousInputs         []mobileProvisionalInput
	draftMetric            mobileDraftHeight
	// Only geometry and paint bindings follow frames. The transcript and
	// composer controls observe tick for completion and timed handoffs.
	tick         *ui.Signal[uint64]
	frames       *ui.Signal[struct{}]
	ctx          *ui.Context
	frameRunning bool
	afterCancel  func()
}

type mobileProvisionalInput struct {
	item       *domain.Item
	generation string
}

// On iOS the first bubble flies to the row's natural position. An extra
// scroll offset would be lost when the submission status remounts the list.
func (s *mobileSendScroll) anchorFirstRow(list *mobileTranscriptList, index int) {
	if runtime.GOOS == "android" {
		list.AnchorRow(index, 100, s.animation())
	}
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
		archived.provisionalEpoch = ""
		archived.previousInputs = nil
		archived.frameRunning = false
		archived.afterCancel = nil
		prev = append(prev, &archived)
		if len(prev) > 4 {
			prev = prev[len(prev)-4:]
		}
	}
	provisional, provisionalEpoch := s.provisional, s.provisionalEpoch
	tick, frames, ctx, afterCancel := s.tick, s.frames, s.ctx, s.afterCancel
	*s = mobileSendScroll{
		operation: operation, epoch: epoch,
		composerProgress: s.composerProgress, from: s.composerProgress,
		extraHeight: s.extraHeight, extraFrom: s.extraHeight,
		composerSource: s.composerBounds, composerBounds: s.composerBounds,
		steer: steer, queued: queued,
		provisional:      provisional,
		provisionalEpoch: provisionalEpoch,
		previous:         prev,
		previousInputs:   s.previousInputs,
		tick:             tick,
		ctx:              ctx,
		frames:           frames,
		afterCancel:      afterCancel,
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

func (s *mobileSendScroll) setProvisional(item *domain.Item, epoch string) {
	if s.provisional != nil && s.provisional.ID != item.ID {
		s.previousInputs = append(s.previousInputs, mobileProvisionalInput{s.provisional, s.provisionalEpoch})
	}
	s.provisional = item
	s.provisionalEpoch = epoch
}

func (s *mobileSendScroll) provisionalOperation() string {
	if s == nil || s.provisional == nil {
		return ""
	}
	return strings.TrimPrefix(s.provisional.ID, "input:")
}

// syncProvisional keeps the client-projected user message visible across the
// entire pending/journal-handoff window independently of the 480ms flight motion.
func (s *mobileSendScroll) syncProvisional(model *app.Model, items []domain.Item, submission *mobileSubmissionProgress) *domain.Item {
	if s == nil || s.provisional == nil {
		return nil
	}
	op := s.provisionalOperation()
	if op == "" {
		s.provisional, s.provisionalEpoch = nil, ""
		return nil
	}
	epoch := s.provisionalEpoch
	if epoch == "" {
		epoch = s.epoch
	}
	if model != nil && ((epoch != "" && model.ConversationGeneration() != epoch) || model.UncertainSubmissions[op]) {
		s.provisional, s.provisionalEpoch = nil, ""
		return nil
	}
	if slices.ContainsFunc(items, func(item domain.Item) bool { return item.ID == s.provisional.ID }) {
		s.provisional, s.provisionalEpoch = nil, ""
		return nil
	}
	pending := model != nil && model.Pending[op].OperationID != ""
	tracking := submission != nil && submission.operation == op && submission.caption != ""
	if !pending && !tracking {
		s.provisional, s.provisionalEpoch = nil, ""
		return nil
	}
	return s.provisional
}

func (s *mobileSendScroll) syncPreviousInputs(model *app.Model, items []domain.Item, failed func(string) bool) []mobileProvisionalInput {
	s.previousInputs = slices.DeleteFunc(s.previousInputs, func(input mobileProvisionalInput) bool {
		op := strings.TrimPrefix(input.item.ID, "input:")
		return input.generation != model.ConversationGeneration() || model.UncertainSubmissions[op] || failed(op) ||
			(!model.Resolved[op] && model.Pending[op].OperationID == "") ||
			slices.ContainsFunc(items, func(item domain.Item) bool { return item.ID == input.item.ID })
	})
	return s.previousInputs
}

func (s *mobileSendScroll) settled(now time.Time) bool {
	if s == nil || !s.started || s.progress < 1 {
		return false
	}
	if s.bubbleDuration <= 0 {
		return true
	}
	return !s.settledAt.IsZero() && now.Sub(s.settledAt) >= mobileSendSettleGrace
}

func (s *mobileSendScroll) ensureTick() *ui.Signal[uint64] {
	if s.tick == nil {
		s.tick = ui.NewSignal(uint64(0))
		s.frames = ui.NewSignal(struct{}{})
	}
	if c := ui.TryCurrent(); c != nil {
		s.ctx = c
	}
	return s.tick
}

func (s *mobileSendScroll) bumpTick() {
	if s == nil || s.tick == nil {
		return
	}
	run := func() {
		s.tick.Update(func(v uint64) uint64 { return v + 1 })
		// A timeout can release the composer without a final animation frame.
		s.frames.Notify()
	}
	if s.ctx != nil && ui.TryCurrent() == nil {
		s.ctx.Batch(run)
		return
	}
	run()
}

func (s *mobileSendScroll) scheduleAfter(c *ui.Context, d time.Duration) {
	if d <= 0 {
		return
	}
	if s.afterCancel != nil {
		s.afterCancel()
	}
	s.afterCancel = c.After(d, func() {
		s.afterCancel = nil
		s.bumpTick()
	})
}

func (s *mobileSendScroll) sampleProgress(now time.Time) float32 {
	if s == nil || !s.started {
		return 0
	}
	if s.flightStart.IsZero() {
		return s.progress
	}
	animation := s.animation()
	if animation.Duration <= 0 {
		s.elapsed, s.progress = 1, 1
		return 1
	}
	s.elapsed = min(max(float32(now.Sub(s.flightStart))/float32(animation.Duration), 0), 1)
	s.progress = animation.Ease(s.elapsed)
	return s.progress
}

func (s *mobileSendScroll) finishCurrent() {
	if s == nil {
		return
	}
	// Only end the ephemeral flight motion; provisional item retention is owned
	// by syncProvisional until the authoritative item arrives or the send fails.
	if s.afterCancel != nil {
		s.afterCancel()
		s.afterCancel = nil
	}
	s.operation = ""
	s.started = false
	s.frameRunning = false
	s.afterToolFooter = false
	s.flightStart = time.Time{}
	s.settledAt = time.Time{}
	s.bubbleDuration = 0
	s.receiptWithoutRow = time.Time{}
}

func (s *mobileSendScroll) reveal(reveals *[]ui.ListReveal, frame ui.Element, list *mobileTranscriptList, model *app.Model,
	items []domain.Item, rows []mobileclient.TranscriptRow, baseToDisplay []int, offset int, enabled, steerHolding, failed bool) {
	c := ui.Current()
	if s.tick != nil {
		_ = s.tick.Get()
	}
	s.advancePrevious(frame, model, items, rows, enabled)
	if s.operation == "" {
		return
	}
	if s.started && s.progress >= 1 {
		if s.settledAt.IsZero() {
			s.settledAt = c.Now()
		}
		if s.settled(c.Now()) {
			s.finishCurrent()
		} else {
			s.scheduleAfter(c, mobileSendSettleGrace-c.Now().Sub(s.settledAt))
		}
		return
	}
	if s.began.IsZero() {
		s.began = c.Now()
	}
	_, pending := model.Pending[s.operation]
	if ui.Untrack(c.Preferences).ReduceMotion || model.ConversationGeneration() != s.epoch || model.UncertainSubmissions[s.operation] ||
		failed || (!s.started && !pending && !model.Resolved[s.operation] && c.Now().Sub(s.began) > mobileSendJournalWait) {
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
				if item.Status != "" && ((!pending && !s.queued) || item.Status != "dispatching") {
					if item.Status != "dispatching" {
						s.finishCurrent()
					}
					return
				}
			} else {
				if !s.started && s.provisional == nil && !s.queued {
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
			if s.steer && list.FollowingEnd() {
				last := rows[len(rows)-1]
				full := conversationui.TranscriptScrollable(list.ScrollState())
				direct := !s.afterToolFooter && !s.keyboardComposer && s.source.W > 0 && i+2 == len(rows)
				s.opensProgressSpace = last.Footer == item.TurnID && last.Receipt.BeforeInput == "" && (full || direct)
			}
			switch {
			case s.opensProgressSpace:
				// The growing row owns the room under the flying bubble.
				// End following can use that measured height directly.
			case s.steer:
				list.ScrollToEnd(anim)
			case s.workspace != "":
				s.anchorFirstRow(list, offset+di)
			case !s.queued || list.FollowingEnd():
				// Automatic queue dispatch only follows an existing bottom reader.
				list.ScrollToEnd(anim)
			}
		}
		if s.started && s.progress < 1 {
			if s.opensProgressSpace && reveals != nil {
				index := offset + di
				*reveals = append(*reveals, ui.ListReveal{
					First: index, End: index + 1, Progress: s.progress, LayoutOnly: true,
				})
				// This watch belongs to the snapshot that resolved the row index.
				// A new projection replaces it, including on receipt or reordering.
				ui.Watch(func() float32 {
					s.frames.Get()
					return s.progress
				}, func(progress, _ float32) {
					current := list.Reveals()
					for i, r := range current {
						if r.LayoutOnly && r.First == index && r.Progress != progress {
							next := slices.Clone(current)
							next[i].Progress = progress
							list.reveals.Set(next)
							break
						}
					}
				})
			}
			// Keep single-owner scroll control while send/steer flight is active.
			list.ClearFollowAnimation()
		} else if s.started && s.progress >= 1 {
			if s.settledAt.IsZero() {
				s.settledAt = c.Now()
			}
			if s.settled(c.Now()) {
				s.finishCurrent()
			} else {
				s.scheduleAfter(c, mobileSendSettleGrace-c.Now().Sub(s.settledAt))
			}
		}
		return
	}
	// The preceding progress row can become a taller reply footer before the
	// new message is visible. Let the list follow that height change unless a
	// steer footer handoff owns the transition (which drains followLag cleanly).
	if !steerHolding {
		list.SetFollowAnimation(&mobileSendHandoffAnimation)
	}
	for _, item := range items {
		if item.ID == input {
			// The prior running footer may still be handing off to its summary.
			return
		}
	}
	if pending {
		return
	}
	// A receipt can arrive well before its journal row under weak network. Wait
	// up to journalWait for confirmed sends, while bounding unconfirmed ones.
	if s.receiptWithoutRow.IsZero() {
		s.receiptWithoutRow = c.Now()
	}
	wait := mobileReplyFade
	if model.Resolved[s.operation] {
		wait = mobileSendJournalWait
	}
	if remaining := wait - c.Now().Sub(s.receiptWithoutRow); remaining <= 0 {
		s.finishCurrent()
		return
	} else {
		s.scheduleAfter(c, remaining)
	}
}

func (s *mobileSendScroll) advancePrevious(frame ui.Element, model *app.Model,
	items []domain.Item, rows []mobileclient.TranscriptRow, enabled bool) {
	c := ui.Current()
	if len(s.previous) == 0 {
		return
	}
	reduce := ui.Untrack(c.Preferences).ReduceMotion
	s.previous = slices.DeleteFunc(s.previous, func(prev *mobileSendScroll) bool {
		if prev == nil || prev.operation == "" || reduce || model.ConversationGeneration() != prev.epoch ||
			model.UncertainSubmissions[prev.operation] {
			return true
		}
		if prev.began.IsZero() {
			prev.began = c.Now()
		}
		_, pending := model.Pending[prev.operation]
		if !prev.started && !pending {
			if model.Resolved[prev.operation] {
				if prev.receiptWithoutRow.IsZero() {
					prev.receiptWithoutRow = c.Now()
				}
				if c.Now().Sub(prev.receiptWithoutRow) > mobileSendJournalWait {
					return true
				}
			} else if c.Now().Sub(prev.began) > mobileSendJournalWait {
				return true
			}
		}
		if !enabled {
			return false
		}
		if prev.started {
			if prev.progress < 1 {
				prev.advance(frame)
			}
			if prev.progress >= 1 {
				if prev.settledAt.IsZero() {
					prev.settledAt = c.Now()
				}
				if prev.settled(c.Now()) {
					return true
				}
				s.scheduleAfter(c, mobileSendSettleGrace-c.Now().Sub(prev.settledAt))
			}
			return false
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
				if prev.progress >= 1 {
					if prev.settledAt.IsZero() {
						prev.settledAt = c.Now()
					}
					return prev.settled(c.Now())
				}
				return false
			}
			if item.Status != "dispatching" {
				return true
			}
			return false
		}
		return false
	})
}

func (s *mobileSendScroll) advance(_ ui.Element) bool {
	c := ui.Current()
	starting := !s.started
	if starting {
		s.flightStart = c.Now()
		s.started = true
	}
	animation := s.animation()
	if animation.Duration <= 0 {
		s.elapsed, s.progress = 1, 1
		return starting
	}
	s.sampleProgress(c.Now())
	if s.elapsed < 1 && !s.frameRunning {
		s.ensureTick()
		s.frameRunning = true
		op := s.operation
		ui.OnFrame(func(f ui.Frame) bool {
			if s.operation != op || !s.started {
				return false
			}
			s.sampleProgress(f.Now)
			if s.elapsed < 1 {
				s.frames.Notify()
				return true
			}
			s.frameRunning = false
			s.bumpTick()
			return false
		})
		ui.OnCleanup(func() {
			if s.operation == op {
				s.frameRunning = false
			}
		})
	}
	return starting
}

func (s *mobileSendScroll) flying(id string) bool {
	motion := s.motionFor(id)
	return motion != nil && motion.operation != "" && motion.started && motion.progress < 1 && motion.source.W > 0
}

func (s *mobileSendScroll) hidingPlaceholder() bool {
	if s == nil || s.operation == "" || s.queued || s.source.W <= 0 {
		return false
	}
	if s.started {
		return s.progress < 1
	}
	return s.steer
}

func (s *mobileSendScroll) bubbleActive(id string) bool {
	motion := s.motionFor(id)
	if motion == nil || motion.operation == "" || !motion.started || motion.source.W <= 0 {
		return false
	}
	return motion.progress < 1 || motion.workspace == "" && motion.bubbleDuration > 0
}

func (s *mobileSendScroll) actionsOpacity(id string) float32 {
	motion := s.motionFor(id)
	if motion != nil && motion.started && motion.progress < 1 {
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

func (s *mobileSendScroll) bubble(bubble ui.Element, id string) {
	c := ui.Current()
	motion := s.motionFor(id)
	if motion == nil || !motion.started {
		return
	}
	s.ensureTick()
	progress := func() float32 {
		s.frames.Get()
		if current := s.motionFor(id); current != nil {
			return current.progress
		}
		return 1
	}
	if motion.source.W <= 0 {
		if motion.progress < 1 && !ui.Untrack(c.Preferences).ReduceMotion {
			bubble.Style(
				ui.LiveOpacity(progress),
				style.Y(func() float32 { return 12 * (1 - progress()) }),
			)
		}
		return
	}
	// The settle grace keeps an existing lift alive, but a newly mounted
	// row must never start another one after the flight has landed.
	if motion.progress >= 1 {
		return
	}
	animation := motion.animation()
	remaining := time.Duration((1 - motion.elapsed) * float32(animation.Duration))
	motion.bubbleDuration = max(time.Millisecond, remaining)
	if !motion.fromNotice {
		bubble.Style(style.Background(func() style.Color {
			return palette().inset.Alpha(progress())
		}))
	}
	// A receipt can remount the row. Sample the original flight, including
	// its velocity, instead of easing from rest over the remaining time.
	from := motion.source
	bubble.Style(ui.Animate(&ui.Transition{
		From:      &from,
		FromStart: motion.flightStart,
		Animation: animation,
		Position:  true,
		Lift:      true,
	}))
}
