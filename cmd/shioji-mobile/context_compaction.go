//go:build ios || android

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"

	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/mobileclient"
	"shioji/internal/protocol"
)

const mobileCompactionMinor = 30

type mobileCompactionPhase uint8

const (
	mobileCompactionReady mobileCompactionPhase = iota
	mobileCompactionSending
	mobileCompactionAccepted
	mobileCompactionUnknown
	mobileCompactionChecking
)

type mobileCompaction struct {
	phase                             mobileCompactionPhase
	input                             domain.ContextActionRequest
	thread, epoch, message, settledID string
	started                           time.Time
	afterOrder                        int64
	commandSeen                       bool
	draftKey, draft                   string
	draftDoc                          *richtext.Document
	draftVersion                      uint64
	rowKeys                           map[string]string
	liveStates                        map[string]*mobileCompactionLiveState
}

type mobileCompactionLiveState struct {
	mobileReasoningLiveState
	liveAnim        *ui.Animated
	clockAnim       *ui.Animated
	settledIconAnim *ui.Animated
	settledRowAnim  *ui.Animated
}

func mobileCompactionLiveStateFor(s *mobileCompaction, id string, initialLive bool) *mobileCompactionLiveState {
	lv, sv := float32(0), float32(1)
	if initialLive {
		lv, sv = 1, 0
	}
	fadeAnim := ui.Animation{Duration: mobileReplyFade, Ease: ui.EaseOut}
	clockAnim := ui.Animation{Duration: 80 * time.Millisecond, Ease: ui.EaseOut}
	bind := func(st *mobileCompactionLiveState, curL, curC, curSI, curSR float32) *mobileCompactionLiveState {
		st.liveAnim = ui.NewAnimated(curL, fadeAnim)
		st.clockAnim = ui.NewAnimated(curC, clockAnim)
		st.settledIconAnim = ui.NewAnimated(curSI, fadeAnim)
		st.settledRowAnim = ui.NewAnimated(curSR, fadeAnim)
		return st
	}
	if s == nil {
		return bind(&mobileCompactionLiveState{}, lv, lv, sv, sv)
	}
	if s.liveStates == nil {
		s.liveStates = make(map[string]*mobileCompactionLiveState)
	}
	st := s.liveStates[id]
	curL, curC, curSI, curSR := lv, lv, sv, sv
	if st == nil {
		if len(s.liveStates) > 64 {
			clear(s.liveStates)
		}
		st = &mobileCompactionLiveState{}
		s.liveStates[id] = st
	} else if st.liveAnim != nil {
		curL = st.liveAnim.Peek()
		curC = st.clockAnim.Peek()
		curSI = st.settledIconAnim.Peek()
		curSR = st.settledRowAnim.Peek()
	}
	return bind(st, curL, curC, curSI, curSR)
}

func (a *mobileApp) compaction(s domain.Session) *mobileCompaction {
	if a.compactions == nil {
		a.compactions = make(map[app.WorkKey]*mobileCompaction)
	}
	key := a.model.WorkKey(s.ID, "")
	state := a.compactions[key]
	if state == nil || state.thread != s.ThreadID {
		state = &mobileCompaction{thread: s.ThreadID}
		a.compactions[key] = state
	}
	m, action := a.model, s.ContextAction
	if (state.phase == mobileCompactionSending || state.phase == mobileCompactionChecking) && (state.epoch != m.ConnectionEpoch || !m.Connected) {
		state.phase, state.message = mobileCompactionUnknown, "连接已变化，压缩结果待核对"
	}
	if action == nil || action.SourceRef != s.ThreadID || action.OperationID == "" {
		return state
	}
	if action.State == domain.ExecutionUnknown && action.OperationID != state.settledID && state.phase == mobileCompactionReady {
		state.input = domain.ContextActionRequest{SessionID: s.ID, OperationID: action.OperationID, Revision: action.RequestRevision}
		state.phase = mobileCompactionUnknown
	}
	if state.input.OperationID != action.OperationID {
		return state
	}
	if action.TurnID != "" {
		if state.consume(m) {
			a.save()
		}
	}
	switch {
	case action.State == domain.ExecutionUnknown:
		if state.phase != mobileCompactionChecking {
			state.phase = mobileCompactionUnknown
		}
	case action.State.Active():
		if action.TurnID != "" {
			state.phase = mobileCompactionAccepted
		}
	default:
		state.phase, state.settledID = mobileCompactionReady, action.OperationID
		state.message = ""
	}
	return state
}

func (s *mobileCompaction) consume(m *app.Model) bool {
	if s.draftDoc == nil {
		return false
	}
	cleared := false
	if s.draftDoc.Version() == s.draftVersion && m.Drafts[s.draftKey] == s.draft &&
		len(m.Attachments[s.draftKey]) == 0 && len(m.DraftSkills[s.draftKey]) == 0 {
		m.Drafts[s.draftKey] = ""
		cleared = true
	}
	s.draftDoc = nil
	return cleared
}

func (s *mobileCompaction) action(session domain.Session) *domain.ContextAction {
	if existing := session.ContextAction; existing != nil && existing.SourceRef == session.ThreadID &&
		(s.input.OperationID == "" || existing.OperationID == s.input.OperationID || s.phase == mobileCompactionReady) {
		return existing
	}
	if s.phase == mobileCompactionSending || s.phase == mobileCompactionAccepted {
		return &domain.ContextAction{OperationID: s.input.OperationID, SourceRef: s.thread, State: domain.ExecutionStarting}
	}
	return nil
}

func (a *mobileApp) compactionReason(session domain.Session, s *mobileCompaction) string {
	m := a.model
	switch {
	case session.ID == "":
		return "开始会话后可用"
	case !m.Connected:
		return "设备已断开"
	case m.WorkerMinor < mobileCompactionMinor:
		return "更新执行服务后可用"
	case s.phase != mobileCompactionReady:
		return "正在处理压缩操作"
	case !m.SessionReadiness(session).Capabilities.CanRequestCompaction():
		return "此 Agent 暂不支持手动压缩"
	case session.Archived || session.ReadOnlyHistory() || a.workspace(session.WorkspaceID).Archived:
		return "请先恢复会话或工作区"
	case session.ContextChanged:
		return "请先确认执行分支"
	case session.ExecutionGuard != "" || !session.Status.CanSubmit() || session.ContextAction != nil && session.ContextAction.State.Active():
		return "当前回复结束并确认执行状态后可用"
	case m.HasPendingInputForSession(session.ID):
		return "上一条输入尚未确认"
	case m.ActiveQueueEdit(session.ID).ID != "" || m.HistoryEdits[session.ID].ItemID != "":
		return "请先结束消息编辑"
	}
	detail := m.Details[session.ID]
	for _, requests := range [][]domain.PendingRequest{detail.Requests, m.Snapshot.PendingRequests} {
		if slices.ContainsFunc(requests, func(r domain.PendingRequest) bool {
			return r.SessionID == session.ID && r.State.AwaitingResolution()
		}) {
			return "请先处理问题和授权"
		}
	}
	if slices.ContainsFunc(detail.Works, func(work domain.WorkActivity) bool { return work.Active() }) {
		return "请等待子 Agent 和后台任务结束"
	}
	if session.ThreadID == "" {
		return "会话尚未接纳"
	}
	if a.controller == nil && !a.preview {
		return "执行服务暂不可用"
	}
	return ""
}

func mobileCompactCommand(text string) bool {
	fields := strings.Fields(text)
	return len(fields) != 0 && fields[0] == "/compact"
}

func (a *mobileApp) tryCompactionCommand(editor *mobileDraftEditor) bool {
	m := a.model
	k := m.DraftKey()
	session := a.session()
	if editor != nil {
		k, session = editor.target.key, a.sessionByID(editor.target.session)
	}
	if !mobileCompactCommand(m.Drafts[k]) {
		return false
	}
	if editor != nil && (editor.pending() || editor.target.history || editor.target.queueEdit != "") {
		return true
	}
	if len(strings.Fields(m.Drafts[k])) != 1 {
		m.Error = "/compact 需要单独输入，不接受额外正文"
		return true
	}
	if len(m.Attachments[k]) != 0 || len(m.DraftSkills[k]) != 0 {
		m.Error = "/compact 不能携带附件或引用"
		return true
	}
	a.beginCompaction(session, editor)
	return true
}

func (a *mobileApp) beginCompaction(session domain.Session, editor *mobileDraftEditor) {
	if session.ID != a.model.SessionID && (editor == nil || editor.target != a.parallelDraftTarget()) {
		return
	}
	state := a.compaction(session)
	if reason := a.compactionReason(session, state); reason != "" {
		a.model.Error = reason
		a.refresh()
		return
	}
	m := a.model
	m.Error = ""
	state.input = domain.ContextActionRequest{OperationID: domain.NewID(), SessionID: session.ID, Revision: session.Revision}
	state.phase, state.started, state.commandSeen = mobileCompactionSending, time.Now(), false
	state.afterOrder = 0
	if items := m.Details[session.ID].Items; len(items) != 0 {
		state.afterOrder = items[len(items)-1].Order
	}
	state.message = ""
	state.draftDoc = nil
	if editor != nil {
		state.draftKey, state.draft = editor.target.key, m.Drafts[editor.target.key]
		state.draftDoc, state.draftVersion = editor.Doc, editor.Doc.Version()
	}
	a.sendCompaction(session, state, false)
}

func (a *mobileApp) queryCompaction(session domain.Session, state *mobileCompaction) {
	if state.phase == mobileCompactionUnknown && state.input.OperationID != "" && a.model.Connected {
		state.phase = mobileCompactionChecking
		a.sendCompaction(session, state, true)
	}
}

func (a *mobileApp) sendCompaction(session domain.Session, state *mobileCompaction, query bool) {
	m, controller := a.model, a.controller
	in := state.input
	epoch := m.ConnectionEpoch
	key := m.WorkKey(session.ID, "")
	state.epoch = epoch
	method := "session.context.compact"
	if query {
		method = "session.context.operation"
	}
	done := func(raw json.RawMessage, err error) {
		current := a.sessionByID(session.ID)
		if m != a.model || controller != a.controller || epoch != m.ConnectionEpoch || state != a.compactions[key] ||
			state.input != in || current.ThreadID != state.thread || current.WorkspaceID != session.WorkspaceID ||
			m.Snapshot.DeviceID != key.DeviceID {
			return
		}
		if err != nil {
			var remote *protocol.RemoteError
			if errors.As(err, &remote) && (!query && remote.Code == "notSent" || query && remote.Code == "notFound") {
				state.phase, state.settledID = mobileCompactionReady, in.OperationID
				state.input, state.draftDoc = domain.ContextActionRequest{}, nil
			} else {
				state.phase = mobileCompactionUnknown
			}
			state.message = err.Error()
			a.refresh()
			return
		}
		var receipt domain.ContextActionResult
		if json.Unmarshal(raw, &receipt) != nil || receipt.Operation.ID != in.OperationID ||
			receipt.Operation.SessionID != in.SessionID || receipt.Operation.Kind != "compact" ||
			receipt.Session.ID != in.SessionID || receipt.Session.ThreadID != current.ThreadID ||
			receipt.Session.WorkspaceID != current.WorkspaceID || receipt.Session.Context.DeviceID != key.DeviceID {
			state.phase, state.message = mobileCompactionUnknown, "压缩回执与当前操作不一致"
			a.refresh()
			return
		}
		if receipt.Session.Revision >= current.Revision {
			for i := range m.Snapshot.Sessions {
				if m.Snapshot.Sessions[i].ID == in.SessionID {
					m.Snapshot.Sessions[i] = receipt.Session
					break
				}
			}
			if detail, ok := m.Details[in.SessionID]; ok && detail.Session.Revision <= receipt.Session.Revision {
				detail.Session = receipt.Session
				m.Details[in.SessionID] = detail
			}
		}
		switch receipt.Operation.State {
		case domain.OperationConfirmed:
			state.message, state.settledID = "", in.OperationID
			state.consume(m)
			state.phase = mobileCompactionReady
			if action := a.sessionByID(session.ID).ContextAction; action != nil && action.OperationID == in.OperationID {
				if action.State.Active() {
					state.phase = mobileCompactionAccepted
				} else if action.State == domain.ExecutionUnknown {
					state.phase = mobileCompactionUnknown
				}
			}
		case domain.OperationRejected, domain.OperationAbandoned:
			state.phase, state.settledID, state.message = mobileCompactionReady, in.OperationID, receipt.Operation.Error
			state.input, state.draftDoc = domain.ContextActionRequest{}, nil
		default:
			state.phase, state.message = mobileCompactionUnknown, "压缩结果尚未确认"
		}
		a.save()
		a.refresh()
	}
	if a.preview {
		a.previewContextOperation(method, in, done)
	} else if controller == nil || !controller.Do(app.Job{Method: method, Input: in, ConnectionEpoch: epoch,
		Apply: func(_ *app.Model, raw json.RawMessage, err error) { done(raw, err) },
	}) {
		state.message = "设备繁忙，请重试"
		if query {
			state.phase = mobileCompactionUnknown
		} else {
			state.phase, state.input, state.draftDoc = mobileCompactionReady, domain.ContextActionRequest{}, nil
		}
	}
	a.refresh()
}

func (a *mobileApp) currentLiveCompaction(session domain.Session, detail domain.SessionDetail, items []domain.Item, connected bool) string {
	if !connected || session.Archived {
		return ""
	}
	if a.sessionStop(session).pending() {
		return ""
	}
	for _, requests := range [][]domain.PendingRequest{detail.Requests, a.model.Snapshot.PendingRequests} {
		if slices.ContainsFunc(requests, func(r domain.PendingRequest) bool {
			return r.SessionID == session.ID && r.WorkID == "" && r.State.AwaitingResolution()
		}) {
			return ""
		}
	}
	return mobileclient.LiveCompaction(items, detail.Turns)
}

func (s *mobileCompaction) project(items []domain.Item, session domain.Session, turns []domain.Turn, latest bool) []domain.Item {
	action := s.action(session)
	if action == nil || slices.ContainsFunc(turns, func(turn domain.Turn) bool {
		return turn.ID == action.TurnID && turn.StopReason != ""
	}) {
		return items
	}
	for _, item := range items {
		if item.ID == "context-command:"+action.OperationID && action.OperationID == s.input.OperationID {
			s.commandSeen = true
		}
		if action.TurnID != "" && item.TurnID == action.TurnID && item.Presentation == "compaction" {
			if s.rowKeys == nil {
				s.rowKeys = make(map[string]string)
			}
			s.rowKeys[item.ID] = "context-compaction:" + action.OperationID
		}
	}
	var localAfter *int64
	if !s.started.IsZero() && s.input.OperationID == action.OperationID && !s.commandSeen &&
		action.State != domain.ExecutionUnknown {
		localAfter = &s.afterOrder
	}
	return mobileclient.CompactionItems(items, action, localAfter, latest)
}

func (s *mobileCompaction) rowKey(id string) string {
	if key := s.rowKeys[id]; key != "" {
		return key
	}
	return id
}

func mobileCompactionTitle(item domain.Item, live, recovering, stopping bool) string {
	title := item.Name
	if stopping {
		title = "正在停止上下文压缩"
	} else if !item.Final && !live {
		title = "压缩状态待确认"
		if recovering {
			title = "上下文压缩"
		}
	} else if title == "" {
		title = mobileclient.ContextCompactionLabel(domain.ExecutionState(item.Status))
		if title == "" {
			title = "上下文压缩"
		}
	}
	if item.Final && item.SystemNotice != nil {
		if delta := mobileFormatTokenDelta(item.SystemNotice.BeforeTokens, item.SystemNotice.AfterTokens); delta != "" {
			title += " · " + delta
		}
	}
	return title
}

func (a *mobileApp) compactionRow(session domain.Session, item domain.Item,
	live bool, turn domain.Turn, clockStart *time.Time, interactive bool, s *mobileCompaction, timeline *mobileToolTimeline, list *mobileTranscriptList, sweepPhase time.Time, stopping bool) {
	c := ui.Current()
	title := mobileCompactionTitle(item, live, a.connectionPresentation().recovering(), stopping)
	glyph := toolCompactSymbol
	if item.Status == string(domain.ExecutionCompleted) {
		glyph = toolCheckSymbol
	}
	if clockStart == nil {
		clockStart = turn.StartedAt
	}
	font := mobileStatusFont(mobileToolTextSize)
	lineHeight := mobileStatusLineHeight(font)
	rowKey := item.ID
	if s != nil {
		rowKey = s.rowKey(item.ID)
	}
	var fh *mobileIndicatorHandoff
	var fhU float32 = 1
	if live && timeline != nil {
		fh, fhU = timeline.activeIndicatorHandoff(rowKey)
		if fh == nil && rowKey != item.ID {
			fh, fhU = timeline.activeIndicatorHandoff(item.ID)
		}
	}
	reduce := ui.Untrack(c.Preferences).ReduceMotion
	heading := ui.Row().Key("activity-heading").Style(style.MinHeight(lineHeight), style.Gap(mobileToolSummaryGap), style.Align(style.Baseline))
	if !reduce && fh == nil {
		heading.Style(
			style.Enter(style.Opacity(0)),
			ui.Animate(&ui.Transition{
				Animation: ui.Animation{Duration: 200 * time.Millisecond, Ease: ui.EaseOut},
				Opacity:   true,
			}),
		)
	}
	liveState := mobileCompactionLiveStateFor(s, rowKey, live)
	if live {
		if timeline != nil && !timeline.indicatorState.VisualPhase.IsZero() && timeline.indicatorState.TurnID == item.TurnID {
			liveState.phase = timeline.indicatorState.VisualPhase
		} else if fh != nil && !fh.VisualPhase.IsZero() {
			liveState.phase = fh.VisualPhase
		} else if !sweepPhase.IsZero() {
			liveState.phase = sweepPhase
		} else if clockStart != nil && !clockStart.IsZero() {
			liveState.phase = *clockStart
		} else if liveState.phase.IsZero() {
			liveState.phase = c.Now()
		}
		liveState.caption = title
		liveState.started = clockStart
	}
	turnStillActive := !live && item.TurnID != "" && turn.Status.Active() && !stopping && a.presentationConnected()
	target := float32(0)
	if live {
		target = 1
	}
	settledIconTarget := float32(1)
	settledRowTarget := float32(1)
	if live {
		settledIconTarget = 0
		settledRowTarget = 0
	}
	if reduce {
		liveState.liveAnim.Jump(target)
		liveState.clockAnim.Jump(target)
		liveState.settledIconAnim.Jump(settledIconTarget)
		liveState.settledRowAnim.Jump(settledRowTarget)
	} else if live {
		if fh != nil {
			liveState.liveAnim.Jump(1)
			liveState.clockAnim.Jump(1)
		} else {
			liveState.liveAnim.Animate(1, ui.Animation{Duration: mobileReplyFade, Ease: ui.EaseOut})
			liveState.clockAnim.Animate(1, ui.Animation{Duration: 80 * time.Millisecond, Ease: ui.EaseOut})
		}
		liveState.settledIconAnim.Jump(0)
		liveState.settledRowAnim.Jump(0)
	} else if turnStillActive {
		// The next live indicator glides down from this row; vacate the green
		// dot immediately and fade the settled row in cleanly behind it.
		liveState.liveAnim.Jump(0)
		liveState.clockAnim.Jump(0)
		liveState.settledIconAnim.Jump(1)
		liveState.settledRowAnim.Animate(1, ui.Animation{Duration: mobileReplyFade, Ease: ui.EaseOut})
	} else {
		liveState.liveAnim.Animate(0, ui.Animation{Duration: mobileReplyFade, Ease: ui.EaseOut})
		liveState.clockAnim.Animate(0, ui.Animation{Duration: 80 * time.Millisecond, Ease: ui.EaseOut})
		liveState.settledIconAnim.Jump(1 - liveState.liveAnim.Peek())
		liveState.settledRowAnim.Jump(1)
	}
	if timeline != nil {
		if timeline.standalone == nil {
			timeline.standalone = make(map[string]mobileStandaloneReasoning)
		}
		phase := liveState.phase
		if phase.IsZero() && clockStart != nil && !clockStart.IsZero() {
			phase = *clockStart
		}
		timeline.standalone[item.ID] = mobileStandaloneReasoning{
			itemID:      item.ID,
			turnID:      item.TurnID,
			label:       title,
			wasLive:     live,
			wasOpen:     false,
			hasBody:     false,
			phase:       phase,
			started:     clockStart,
			settledIcon: glyph,
		}
	}
	liveProgress := liveState.liveAnim.Peek()
	settledIconAlpha := liveState.settledIconAnim.Peek()
	heading.Children(func() {
		line := ui.Row().Key("heading-line").Style(style.MinWidth(0), style.MinHeight(lineHeight), style.Shrink(1), style.Gap(mobileToolSummaryGap), style.Align(style.Baseline))
		if !live && turnStillActive {
			line.Style(ui.LiveOpacity(liveState.settledRowAnim.Get))
		}
		var sweep *mobileToolSweep
		gliding := fh != nil && fh.Glide != nil && !reduce
		if gliding {
			g := fh.Glide
			line.TransformFunc(mobileIndicatorGlideTransformFunc(list, timeline, g.OriginY, g.OriginScrollY, 0, g.Fraction(c.Now(), reduce), false, reduce))
		}
		if liveProgress > 0 {
			sweep = mobileSmoothedToolSweep(line, timeline, liveState.phase, liveProgress, gliding)
		}
		line.Children(func() {
			mobileIndicatorIconCrossfade(glyph, title, font, settledIconAlpha, liveProgress, sweep, liveState.phase, nil)
			meta := ui.Row().Style(style.Align(style.Baseline), style.Gap(mobileToolSummaryGap))
			if gliding && fh.Glide.OriginX > 0 {
				meta.Style(style.X(fh.Glide.OriginX * (1 - ui.EaseOut(fh.GlideFraction(c.Now(), reduce)))))
			}
			meta.Children(func() {
				fromLabel := fh.FromLabel()
				if live && fh != nil && fromLabel != "" && fromLabel != title && fhU < 1 {
					mobileIndicatorCrossfadeLabel(fromLabel, title, mobileToolTextSize, fhU, sweep)
				} else {
					if fh != nil && fromLabel == title {
						fh.ClearLabel()
						if fh.Glide == nil && timeline != nil {
							timeline.clearIndicatorHandoff(rowKey)
						}
					}
					transition := ui.Animation{Duration: mobileReplyFade, Ease: ui.EaseOut}
					sweep.captionSized(title, mobileToolTextSize, ui.ContentTransition{Animation: transition})
				}
				effectiveStart := clockStart
				if !live {
					effectiveStart = liveState.started
				}
				if effectiveStart != nil && !effectiveStart.IsZero() {
					startCopy := *effectiveStart
					ui.Show(func() bool { return liveState.clockAnim.Get() > 0 }, func() {
						ui.Row().Key("elapsed").Style(style.Align(style.Baseline), style.Opacity(liveState.clockAnim.Get)).Children(func() {
							mobileClock(startCopy, nil, font, sweep)
						})
					})
				}
			})
		})
		if !live && interactive && (item.Status == string(domain.ExecutionFailed) || item.Status == string(domain.ExecutionInterrupted)) {
			action("重试", func() { a.beginCompaction(session, nil) }).Label("重试压缩").
				KeepFocus().Style(style.Padding(0, 4, 0, 4)).Disabled(a.compactionReason(session, s) != "")
		}
	})
}

func compactCommandChip(text string) {
	c := ui.Current()
	chip := ui.Row().Style(
		style.AlignSelf(style.End),
		style.Align(style.Center),
		style.Gap(6),
		style.Padding(4, 8),
		style.Radius(8),
		style.BorderWidth(1),
		style.BorderColor(mobilePalette.line),
		style.Background(mobilePalette.inset),
	)
	if !ui.Untrack(c.Preferences).ReduceMotion {
		chip.Style(
			style.Enter(style.Opacity(0)),
			ui.Animate(&ui.Transition{
				Animation: ui.Animation{Duration: 200 * time.Millisecond, Ease: ui.EaseOut},
				Opacity:   true,
			}),
		)
	}
	chip.Children(func() {
		alignedSymbol(compactSymbol, text, ui.Font{Family: ui.Untrack(c.Theme).Font, Size: captionTextSize * ui.Untrack(c.Preferences).TextScale}, 14, mobilePalette.secondary)
		label(text, controlTextSize, mobilePalette.ink).Selectable()
	})
}

func applyBackgroundCompaction(m *app.Model, original domain.Session, enabled bool, saved domain.Session) error {
	if saved.ID != original.ID || saved.ThreadID != original.ThreadID || saved.BackgroundCompact != enabled || saved.Revision < original.Revision {
		return errors.New("未能确认自动压缩设置")
	}
	for i, old := range m.Snapshot.Sessions {
		if old.ID == saved.ID && old.ThreadID == saved.ThreadID && old.Revision <= saved.Revision {
			m.Snapshot.Sessions[i] = saved
		}
	}
	if d, ok := m.Details[saved.ID]; ok && d.Session.ThreadID == saved.ThreadID && d.Session.Revision <= saved.Revision {
		d.Session = saved
		m.Details[saved.ID] = d
	}
	return nil
}

func (a *mobileApp) openContextUsage(parent *mygo.Window, sid string, editor *mobileDraftEditor) {
	var req mobileRequest
	var w *mygo.Window
	w = a.page("上下文用量", func() {
		mobilePageBody(func() {
			ui.Dynamic(func() {
				a.signals().sessionsRev.Get()
				a.transcriptRev(sid).Get()
				a.signals().detailRev.Get()
				a.signals().devicesRev.Get()
				req.signal().Get()
				session := a.sessionByID(sid)
				if session.ID == "" {
					mobileMessage("找不到此会话")
					return
				}
				mobileSection("当前会话 · " + session.Title)
				usage := session.ContextUsage
				if usage == nil || usage.UsedTokens == nil {
					mobileMessage("暂无上下文用量")
				} else {
					used := *usage.UsedTokens
					if usage.LimitTokens != nil && *usage.LimitTokens > 0 {
						limit := *usage.LimitTokens
						ratio := min(1, max(0, float64(used)/float64(limit)))
						label(fmt.Sprintf("%.0f%% · %s / %s tokens", 100*ratio, mobileFormatCompactTokens(used), mobileFormatCompactTokens(limit)), bodyTextSize, mobilePalette.ink)
						ui.ProgressBar(ratio).Style(style.Width(style.Fill), style.TextColor(mobilePalette.secondary))
					} else {
						mobileMessage(mobileFormatCompactTokens(used) + " tokens")
					}
				}
				mobileGroupHeading("上下文压缩")
				if a.model.WorkerMinor >= 77 && (session.BackgroundCompact || a.model.LiveSessionReadiness(session).Capabilities.BackgroundCompact && !session.Lineage.IsDelegated()) {
					enabled := ui.NewSignal(session.BackgroundCompact)
					formRow("空闲时自动压缩", func() {
						mobileSwitch("空闲时自动压缩", enabled, func() {
							in := domain.BackgroundCompactionChange{SessionID: sid, Revision: session.Revision, Enabled: enabled.Peek()}
							a.pageJob(w, &req, "session.context.background", in, decodePage(func(saved domain.Session) error {
								return applyBackgroundCompaction(a.model, session, in.Enabled, saved)
							}))
						}).Disabled(req.busy || session.Archived || !a.model.Connected || a.controller == nil || a.workspace(session.WorkspaceID).Archived)
					})
					mobileMessage("用量达到 85% 且空闲 30 秒后，由执行设备自动压缩，可能消耗模型额度。")
				} else {
					mobileMessage("此会话暂不支持自动压缩")
				}
				req.status()
				reason := a.compactionReason(session, a.compaction(session))
				if sid != a.model.SessionID && editor == nil {
					reason = "请先打开该会话"
				}
				primaryAction("立即压缩", func() {
					a.beginCompaction(a.sessionByID(sid), editor)
					a.callUIKit("showPage", map[string]uintptr{"window": parent.NativeHandle()}, nil)
				}).Disabled(req.busy || reason != "")
				if reason != "" {
					mobileMessage(reason)
				}
			})
		})
	})
	a.pushNative(parent, w)
}
