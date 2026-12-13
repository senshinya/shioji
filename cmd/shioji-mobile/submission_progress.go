//go:build ios || android

package main

import (
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/mobileclient"
)

type transcriptProgressKey struct{}

type mobileSubmissionProgress struct {
	operation, epoch string
	caption          string
}

func (s *mobileSubmissionProgress) update(a *mobileApp, draft *mobileDraftEditor, detail domain.SessionDetail, items []domain.Item) {
	m := a.model
	send := &draft.sendScroll
	generation := m.ConversationGeneration()
	if s.epoch != generation {
		*s = mobileSubmissionProgress{epoch: generation}
	}
	if !send.queued && send.epoch == generation && send.operation != "" && send.operation != s.operation &&
		!(send.started && send.progress >= 1) {
		*s = mobileSubmissionProgress{operation: send.operation, epoch: generation}
	} else if s.operation == "" && send.provisional != nil {
		// Under ReduceMotion or when flight finishes immediately, keep tracking the
		// pending provisional operation so its row and status stay visible until ack.
		if op := send.provisionalOperation(); op != "" && (send.provisionalEpoch == "" || send.provisionalEpoch == generation) {
			if _, pending := m.Pending[op]; (pending || m.Resolved[op]) && !m.UncertainSubmissions[op] {
				*s = mobileSubmissionProgress{operation: op, epoch: generation}
			}
		}
	}
	s.caption = ""
	if s.operation == "" {
		return
	}
	id := s.operation
	if m.UncertainSubmissions[id] {
		s.operation = ""
		return
	}
	itemSent := false
	for _, item := range items {
		if item.ID != "input:"+id {
			continue
		}
		if item.Status == "failed" {
			s.operation = ""
			return
		}
		if item.Status == "" || item.Status == "sent" {
			itemSent = true
			// CompleteInput commits item.Status = "sent" with TurnID before the
			// harness emits turn.started. Keep the progress row alive until that
			// turn appears in detail.Turns so the footer never blinks out and back.
			turnPresent := item.TurnID != "" && slices.ContainsFunc(detail.Turns, func(t domain.Turn) bool {
				return t.ID == item.TurnID
			})
			turnSettled := item.TurnID == "" && !detail.Session.Status.Active()
			if turnPresent || turnSettled {
				// Keep the handoff scoped to this insertion until its message motion ends.
				if send.operation != id || send.started && send.progress >= 1 {
					s.operation = ""
				}
				return
			}
		}
		break
	}
	if _, pending := m.Pending[id]; pending && !itemSent {
		s.caption = mobileWaitingCaption(m)
		return
	}
	// Confirmation can precede its journal row. A rejected send already has
	// inline feedback and returns to the underlying turn immediately.
	for _, feedback := range a.operationFeedbackRecords(draft.target.workspace, draft.target.session) {
		if feedback.ID == id && feedback.Kind == app.FeedbackSubmissionFailed {
			s.operation = ""
			return
		}
	}
	if !m.Resolved[id] && !itemSent {
		s.operation = ""
		return
	}
	s.caption = "进行中"
	if !m.Connected {
		s.caption = mobileWaitingCaption(m)
	}
}

func mobileWaitingCaption(m *app.Model) string {
	if !m.Connected {
		return "等待重新连接"
	}
	return "正在发送"
}

// Recover a preparation row from worker state when the composer has been
// remounted or this device did not send the message.
func (a *mobileApp) acceptedInputProgress(session domain.Session, detail domain.SessionDetail, items []domain.Item, rows []mobileclient.TranscriptRow) string {
	if !session.Status.Active() || len(rows) == 0 || detail.Session.ContextAction != nil && detail.Session.ContextAction.State.Active() {
		return ""
	}
	row := rows[len(rows)-1]
	if row.Footer != "" || slices.ContainsFunc(detail.Requests, func(req domain.PendingRequest) bool {
		return req.WorkID == "" && req.State.AwaitingResolution()
	}) {
		return ""
	}
	item := items[row.First]
	if item.Kind != "user" || item.Status == "failed" {
		return ""
	}
	op, isInput := strings.CutPrefix(item.ID, "input:")
	m := a.model
	state := m.SubmissionReceiptState(op)
	if isInput {
		for _, opState := range m.Snapshot.Operations {
			if opState.ID == op && (opState.SessionID == "" || opState.SessionID == session.ID) {
				state = opState.State
				break
			}
		}
		if m.UncertainSubmissions[op] || state == domain.OperationIndeterminate || state == domain.OperationRejected || state == domain.OperationAbandoned {
			return ""
		}
	}
	if !m.Connected {
		return mobileWaitingCaption(m)
	}
	if session.Status == domain.ExecutionRunning || state == domain.OperationConfirmed {
		return "进行中"
	}
	if len(detail.Turns) == 0 {
		return "正在准备会话"
	}
	if item.Status == "sent" {
		return "正在准备"
	}
	return "正在发送"
}

func (a *mobileApp) disconnectedReplyProgress() {
	a.capturePost()
	font := mobileStatusFont(mobileToolTextSize)
	lineHeight := mobileStatusLineHeight(font)
	row := ui.Row().Key("disconnected-progress").Style(style.MinHeight(lineHeight), style.Align(style.Center))
	row.Children(func() {
		ui.Dynamic(func() {
			_ = a.signals().devicesRev.Get()
			_ = a.signals().detailRev.Get()
			a.scheduleRecoveryExpiry(ui.Current())
			// The top banner reports recovery. Keep the footer's height until the connection settles.
			if a.connectionPresentation().recovering() {
				return
			}
			oneLine("暂时无法查看回复进度", mobileToolTextSize, mobilePalette.secondary).Style(style.Font(font.Family), style.FixedLineHeight(lineHeight)).Role(ui.RoleStatus)
		})
	})
}

// Sending, preparation and execution reuse the exact status typography, height,
// dot slot and sweep phase as toolGroupStatus (matching macOS progressStatus)
// so handoff into a live tool group has zero height, font or shimmer jump.
func mobileTranscriptProgress(caption string, started *time.Time, sweepPhase time.Time, live, sweeping bool) {
	mobileTranscriptProgressWithGlide(nil, nil, caption, started, sweepPhase, live, sweeping, "", nil, 1, 0, 0, 0, "", 1)
}

func mobileTranscriptProgressWithGlide(
	list *mobileTranscriptList,
	timeline *mobileToolTimeline,
	caption string,
	started *time.Time,
	sweepPhase time.Time,
	live, sweeping bool,
	handoffKey any,
	fh *mobileIndicatorHandoff,
	fhU float32,
	originY, originScrollY, originX float32,
	glideFromLabel string,
	glideU float32,
	reactive ...any,
) {
	c := ui.Current()
	var captionFn func() string
	var liveFn func() bool
	for _, r := range reactive {
		switch v := r.(type) {
		case func() string:
			captionFn = v
		case func() bool:
			liveFn = v
		}
	}
	if caption == "" {
		return
	}
	reduce := ui.Untrack(c.Preferences).ReduceMotion
	p := palette()
	font := mobileStatusFont(mobileToolTextSize)
	lineHeight := mobileStatusLineHeight(font)
	ui.Row().Style(style.MinHeight(lineHeight), style.Align(style.Center)).Children(func() {
		row := ui.Row().Key("line").Style(style.MinWidth(0), style.MinHeight(lineHeight), style.AlignSelf(style.Start), style.Shrink(1), style.Gap(mobileToolSummaryGap), style.Align(style.Baseline))
		phase := c.Now()
		if !sweepPhase.IsZero() {
			phase = sweepPhase
		} else if timeline != nil && !timeline.indicatorState.VisualPhase.IsZero() {
			phase = timeline.indicatorState.VisualPhase
		} else if started != nil && !started.IsZero() {
			phase = *started
		}
		gliding := glideU < 1 && originY > 0 && !reduce
		var sweep *mobileToolSweep
		if sweeping {
			sweep = mobileSmoothedToolSweep(row, timeline, phase, 1, gliding)
		}
		var dotGlideFn, metaGlideFn func(ui.Rect) style.Transform
		if gliding {
			dotGlideFn = mobileIndicatorGlideTransformFunc(list, timeline, originY, originScrollY, 0, glideU, false, reduce)
			metaGlideFn = mobileIndicatorGlideTransformFunc(list, timeline, originY, originScrollY, originX, glideU, true, reduce)
		}
		row.Children(func() {
			dot := transcriptGlyph(caption, font, transcriptGlyphSlot, 6, func(painter *ui.Painter, bounds ui.Rect) {
				curLive := live
				curCap := caption
				if liveFn != nil {
					curLive = ui.Untrack(liveFn)
				}
				if captionFn != nil {
					if v := ui.Untrack(captionFn); v != "" {
						curCap = v
					}
				}
				curInk := p.secondary
				if curLive {
					curInk = p.active
				} else if curCap == waitingForRequest {
					curInk = p.warning
				}
				painter.Fill(bounds, mobileBreathingInkAt(painter, sweep.color(painter, bounds, curInk), curLive && !reduce, phase), 3)
			})
			if gliding && dotGlideFn != nil {
				dot.TransformFunc(dotGlideFn)
			}
			meta := ui.Row().Key("activity-metadata").Style(style.MinWidth(0), style.Shrink(1), style.Gap(mobileToolSummaryGap), style.Align(style.Baseline))
			if gliding && metaGlideFn != nil {
				meta.TransformFunc(metaGlideFn)
			}
			meta.Children(func() {
				effectiveFrom := ""
				effectiveU := float32(1)
				fromLabel := fh.FromLabel()
				if gliding && glideFromLabel != "" && glideFromLabel != caption {
					effectiveFrom = glideFromLabel
					effectiveU = glideU
				} else if fh != nil && fromLabel != "" && fromLabel != caption && fhU < 1 {
					effectiveFrom = fromLabel
					effectiveU = fhU
				} else if fh != nil && fromLabel == caption {
					fh.ClearLabel()
					if fh.Glide == nil && timeline != nil && handoffKey != nil {
						timeline.clearIndicatorHandoff(handoffKey)
					}
				}
				settled := true
				if effectiveFrom != "" {
					mobileIndicatorCrossfadeLabel(effectiveFrom, caption, mobileToolTextSize, effectiveU, sweep)
				} else {
					transition := ui.Animation{Duration: mobileReplyFade, Ease: ui.EaseOut}
					if captionFn != nil {
						settled = sweep.captionSizedReactive(func() string {
							if v := captionFn(); v != "" {
								return v
							}
							return caption
						}, mobileToolTextSize, ui.ContentTransition{Animation: transition})
					} else {
						settled = sweep.captionSized(caption, mobileToolTextSize, ui.ContentTransition{Animation: transition})
					}
				}
				if started != nil && !started.IsZero() {
					// Match macOS running_activity.go: wait for a shrinking preparation
					// caption to settle before fading the newly available clock in over 120ms.
					clockSlot := ui.Row().Key("elapsed").Style(style.Align(style.Baseline))
					if fh == nil && !gliding && !reduce && !settled {
						clockSlot.Style(mobileFeedbackFade(120 * time.Millisecond))
					}
					clockSlot.Children(func() {
						mobileClock(*started, nil, font, sweep)
					})
				}
			})
		})
	})
}
