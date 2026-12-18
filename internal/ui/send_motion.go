package ui

import (
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
)

type composerSendMatch struct{ input string }

// T3's composer uses this curve explicitly. Its desktop message positioning
// delegates to browser smooth scrolling, whose Chromium curve is separate.
var composerDescentEase = n.CubicBezier(.4, 0, .2, 1)
var sentScrollEase = n.CubicBezier(.4, 0, 0, 1)
var steerSpaceEase = n.CubicBezier(.42, 0, .58, 1)

const sentScrollDuration = 480 * time.Millisecond
const sentFadeDuration = 300 * time.Millisecond
const sentFooterFadeDuration = 60 * time.Millisecond

// A send owns one ephemeral transition. Its input identity comes from the
// accepted operation, so history, remote-client sends and navigation cannot
// accidentally replay the entrance. Nothing here changes runtime acceptance.
type sentMessageMotion struct {
	input, origin, session, epoch, workspace string
	started                                  time.Time
	source, composerSource                   n.Rect
	steerInputHeight                         float32
	phase                                    sentMotionPhase
	focused, departed, queued, steer         bool
	fromNotice                               bool
	afterToolFooter                          bool
	opensProgressSpace                       bool
	footerOriginY, footerOffsetY             float32
}

type sentMotionPhase uint8

const (
	sentAwaitingRow sentMotionPhase = iota
	sentAnimating
)

func (v *View) beginSendMotion(in domain.Submission) *sentMessageMotion {
	s := &sentMessageMotion{input: "input:" + in.OperationID, origin: in.SessionID, epoch: v.Model.ConversationGeneration(), workspace: in.WorkspaceID, composerSource: v.composerBounds}
	if v.inputBounds.W > 0 {
		// Align the bubble text with the draft text, accounting for their
		// respective 16/12 px bubble and 9/0 px input insets.
		s.source = v.inputBounds
		s.source.X -= 7
		s.source.Y -= 12
		s.source.W += 14
		s.source.H += 24
	}
	v.sent = s
	return s
}

func (v *View) beginPresentedSend(in domain.Submission, turn string) *sentMessageMotion {
	if previous := v.homeSend; previous != nil && previous.session != "" && previous.session == in.SessionID && previous.state == domain.OperationConfirmed {
		var motion *sentMessageMotion
		if v.sent != nil && v.sent.input == "input:"+previous.in.OperationID {
			motion = v.sent
		}
		if !previous.hydrated || motion != nil {
			v.previousSends = append(v.previousSends, presentedSend{previous, motion})
		}
	}
	s := v.beginSendMotion(in)
	s.session = in.SessionID
	s.steer = turn != ""
	if state := v.lists[in.SessionID]; s.steer && state != nil && state.FollowingEnd() {
		s.steerInputHeight = v.composerInputHeight
	}
	v.homeSend = &homeSendPresentation{in: in, sentAt: time.Now(), session: in.SessionID, turn: turn}
	return s
}

func (v *View) presentedSendError(m *app.Model, in domain.Submission, err error) {
	if !m.SubmissionError(in, err) {
		return
	}
	if h := v.homeSend; h != nil && h.in.OperationID == in.OperationID && !v.homeSendPending() {
		v.clearHomeSend()
	}
	if v.sent != nil && v.sent.input == "input:"+in.OperationID && !v.homeSendPending() {
		v.sent = nil
	}
}

func (v *View) syncSendMotion() {
	s := v.sent
	if s == nil {
		return
	}
	m := v.Model
	if s.origin == "" && m.SessionID != "" && m.SessionID == s.session {
		s.departed = true
	}
	if (s.departed && m.SessionID == "") || (m.ConversationGeneration() != s.epoch && v.homeSend == nil) || v.devices || (s.origin == "" && m.WorkspaceID != s.workspace) || (m.SessionID != s.origin && m.SessionID != s.session) {
		v.sent = nil
		return
	}
	if s.phase == sentAnimating && v.frameTime.Sub(s.started) >= s.animation().Duration+sentFooterFadeDuration {
		v.sent = nil
	}
}

func (v *View) anchorSentMessage(state *transcriptList, rows []transcriptRow) {
	c := n.Current()
	anchor := func(sm *sentMessageMotion) {
		if sm == nil || sm.session != v.Model.SessionID || sm.phase == sentAnimating && !sm.opensProgressSpace {
			return
		}
		for i := len(rows) - 1; i >= 0; i-- {
			if rows[i].key != sm.input {
				continue
			}
			if sm.phase == sentAnimating {
				sm.revealSteerRows(state, rows, i)
				return
			}
			sm.started, sm.phase = c.Now(), sentAnimating
			scrollAnim := sm.animation()
			if c.Preferences().ReduceMotion {
				scrollAnim = n.Animation{}
			}
			if sm.steer && !sm.queued && v.settleSteerComposerHeight != nil {
				v.settleSteerComposerHeight()
			}
			if sm.opensProgressSpace {
				sm.revealSteerRows(state, rows, i)
			} else if sm.steer {
				// Start the measured end reveal at the previous reading position.
				// The bubble uses the same curve as the room it is entering.
				state.ScrollToEnd(scrollAnim)
			} else if !sm.queued || state.FollowingEnd() {
				// Automatic queue dispatch only follows an existing bottom reader.
				if sm.origin != "" {
					// Existing conversations settle at their measured end. Only a
					// newly created session reserves top reading space on entry.
					state.ScrollToEnd(scrollAnim)
				} else {
					state.AnchorRow(i+1, 100, scrollAnim)
				}
			}
			// A first receipt may assign a session during the flight. Wake the
			// current transcript once, even if reduced motion skipped the scroll.
			c.After(sm.animation().Duration+sentFooterFadeDuration, func() {
				if v.sent == sm {
					v.sent = nil
				} else if v.Model.SessionID != sm.session {
					return
				}
				v.bump(v.transcriptRev(v.Model.SessionID))
			})
			break
		}
	}
	for _, previous := range v.previousSends {
		anchor(previous.motion)
	}
	anchor(v.sent)
}

// The lifted bubble already paints at its flight position. After a tool
// summary, the new live footer needs room as well. Keep any streaming
// rows between them on their own height clocks.
func (sm *sentMessageMotion) revealSteerRows(list *transcriptList, rows []transcriptRow, i int) {
	p := sm.progress()
	if p >= 1 {
		return
	}
	list.ClearFollowAnimation()
	// The history header occupies list index zero.
	input, footer := i+1, -1
	reveals := append(list.reveals.Peek(), n.ListReveal{First: input, End: input + 1, Progress: p, LayoutOnly: true})
	if sm.footerOriginY > 0 {
		for j := len(rows) - 1; j > i; j-- {
			if rows[j].footerAfter == sm.input && rows[j].replyBefore == nil {
				footer = j + 1
				reveals = append(reveals, n.ListReveal{First: footer, End: footer + 1, Progress: p, LayoutOnly: true})
				break
			}
		}
	}
	slices.SortFunc(reveals, func(a, b n.ListReveal) int { return a.First - b.First })
	list.SetReveals(reveals)
	// Reprojection resolves both indices again by ID. Publish their
	// heights together so that the list only lays out one position.
	n.OnFrame(func(n.Frame) bool {
		current := list.reveals.Peek()
		p := sm.progress()
		found := false
		for i, row := range current {
			if !row.LayoutOnly || row.End != row.First+1 {
				continue
			}
			if row.First == input {
				found = true
			} else if !found || row.First != footer {
				continue
			}
			current[i].Progress = p
		}
		if !found {
			return false
		}
		list.SetReveals(current)
		return p < 1
	})
}

// Measure the distance once on the first layout of the new footer. Anchoring
// a long list can revise its estimated scroll extent without moving any of
// the visible rows. The offset travels with the row through those revisions.
func (sm *sentMessageMotion) glideFooter(content n.Element) {
	p := sm.progress()
	if p >= 1 {
		return
	}
	content.TransformFunc(func(r n.Rect) s.Transform {
		if sm.footerOffsetY == 0 {
			sm.footerOffsetY = sm.footerOriginY - r.Y
		}
		return s.Transform{Y: sm.footerOffsetY * (1 - p)}
	})
	n.OnFrame(func(n.Frame) bool {
		p = sm.progress()
		content.Repaint()
		return p < 1
	})
}

func (v *View) sentMessagePose(content n.Element, item domain.Item) {
	c := n.Current()
	sm := v.motionForInput(item.ID)
	if sm == nil || sm.phase != sentAnimating || n.Untrack(c.Preferences).ReduceMotion || sm.source.W > 0 {
		return
	}
	p0 := min(float32(c.Now().Sub(sm.started))/float32(sentFadeDuration), 1)
	kSig := n.NewSignal(n.EaseOut(max(0, p0)))
	content.Style(
		n.LiveOpacity(kSig.Get),
		s.Y(func() float32 { return 12 * (1 - kSig.Get()) }),
	)
	if p0 < 1 {
		n.OnFrame(func(f n.Frame) bool {
			p := min(float32(f.Now.Sub(sm.started))/float32(sentFadeDuration), 1)
			kSig.Set(n.EaseOut(max(0, p)))
			return p < 1
		})
	}
}

// Keep the sent words visible as they leave the editor. Only their
// bubble surface emerges; the message itself does not fade in at the top.
func (v *View) sentMessageBubble(bubble n.Element, item domain.Item) {
	c := n.Current()
	sm := v.motionForInput(item.ID)
	if sm == nil || sm.source.W <= 0 || n.Untrack(c.Preferences).ReduceMotion {
		return
	}
	if !sm.fromNotice {
		progSig := n.NewSignal(sm.progress())
		if progSig.Peek() < 1 {
			n.OnFrame(func(_ n.Frame) bool {
				p := sm.progress()
				progSig.Set(p)
				return p < 1
			})
		}
		bubble.Style(s.Background(func() s.Color {
			return colorUserBubble.Alpha(progSig.Get())
		}))
	}
	animation := sm.animation()
	bubble.Style(n.Animate(&n.Transition{
		From:      &sm.source,
		Animation: animation,
		Position:  true,
		Lift:      true,
	}))
}

func (v *View) motionForInput(id string) *sentMessageMotion {
	if v.sent != nil && v.sent.input == id {
		return v.sent
	}
	for _, previous := range v.previousSends {
		if previous.motion != nil && previous.motion.input == id {
			return previous.motion
		}
	}
	for _, source := range v.queueSources {
		if source.motion != nil && source.motion.input == id && source.motion.phase == sentAnimating {
			return source.motion
		}
	}
	return nil
}

func (s *sentMessageMotion) animation() n.Animation {
	ease := sentScrollEase
	if s.steer {
		ease = steerSpaceEase
	}
	duration := sentScrollDuration
	if s.afterToolFooter {
		duration -= steerFooterDuration
	}
	return n.Animation{Duration: duration, Ease: ease}
}

func (sm *sentMessageMotion) progress() float32 {
	c := n.Current()
	if sm.phase != sentAnimating {
		return 0
	}
	animation := sm.animation()
	p := min(max(float32(c.Now().Sub(sm.started))/float32(animation.Duration), 0), 1)
	return animation.Ease(p)
}

func (v *View) composerSendTransition(composer n.Element, home bool) {
	c := n.Current()
	composer.DrawOver(func(_ *n.Painter, r n.Rect) { v.composerBounds = r })
	sm := v.sent
	if sm == nil || sm.queued || sm.steer || n.Untrack(c.Preferences).ReduceMotion {
		return
	}
	tr := &n.Transition{
		Animation: n.Animation{Duration: 360 * time.Millisecond, Ease: n.EaseOut},
		Size:      true,
	}
	if sm.origin == "" {
		tr.Animation = n.Animation{Duration: 400 * time.Millisecond, Ease: composerDescentEase}
		if v.homeSend != nil && !home && sm.composerSource.W > 0 {
			tr.From = &sm.composerSource
		}
	}
	if sm.origin == "" && (home || sm.session == v.Model.SessionID) {
		tr.Match = composerSendMatch{sm.input}
	}
	composer.Style(n.Animate(tr))
	// The stack stays mounted after the send. Once it lands, let the queue
	// and editor own their heights without a second, lagging resize.
	n.Watch(composer.Transitioning().Get, func(moving, wasMoving bool) {
		if wasMoving && !moving {
			composer.Style(n.Animate(nil))
		}
	})
}

// The new session's navigation context may arrive after its first message.
// Keep this short entrance independent of the message's hydration timing.
type sessionEntryMotion struct {
	session, operation, workspace, epoch string
	rowAt, headingAt                     time.Time
	entered                              bool
}

const sessionEntryDuration = 320 * time.Millisecond

func (v *View) syncSessionEntry() {
	s := v.sessionEntry
	if s == nil {
		return
	}
	m := v.Model
	home := m.SessionID == "" && m.WorkspaceID == s.workspace && !s.entered
	if (!home && m.SessionID != s.session) || m.ConversationGeneration() != s.epoch || v.devices || v.reduceMotion {
		v.sessionEntry = nil
		return
	}
	if home && m.Resolved[s.operation] {
		// A confirmation on this home selects the new session. A resolved
		// operation that left it here was rejected; do not replay it later.
		v.sessionEntry = nil
		return
	}
	if m.SessionID == s.session {
		s.entered = true
	}
	// A receipt can arrive long after the last frame on an idle Home.
	now := v.frameTime
	if c := v.uiContext(); c != nil {
		now = c.Now()
	}
	for _, session := range m.Snapshot.Sessions {
		if session.ID != s.session {
			continue
		}
		if s.rowAt.IsZero() {
			s.rowAt = now
		}
		if s.entered && s.headingAt.IsZero() {
			s.headingAt = now
		}
		break
	}
	if !s.rowAt.IsZero() && !s.headingAt.IsZero() && now.Sub(s.rowAt) >= sessionEntryDuration && now.Sub(s.headingAt) >= sessionEntryDuration {
		v.sessionEntry = nil
	}
}

func (v *View) sessionEntryProgress(session string, heading bool) float32 {
	c := n.Current()
	sm := v.sessionEntry
	if sm == nil || sm.session != session {
		return 1
	}
	at := sm.rowAt
	if heading {
		at = sm.headingAt
	}
	if at.IsZero() {
		return 1
	}
	p := min(max(float32(c.Now().Sub(at))/float32(sessionEntryDuration), 0), 1)
	return composerDescentEase(p)
}

// This is only a view of a client-owned pending operation. No provisional session
// is inserted into the catalog, selected for RPCs or sent to the worker.
type homeSendPresentation struct {
	in            domain.Submission
	sentAt        time.Time
	session       string
	turn          string
	state         domain.OperationState
	hydrated      bool
	goalPresented bool
	list          *transcriptList
}

type presentedSend struct {
	presentation *homeSendPresentation
	motion       *sentMessageMotion
}

func (v *View) homeSendPending() bool {
	h := v.homeSend
	if h == nil {
		return false
	}
	_, ok := v.Model.Pending[h.in.OperationID]
	return ok
}
func (v *View) homeSendKey(fallback string) string {
	if h := v.homeSend; h != nil && h.in.SessionID == "" {
		return "home-send:" + h.in.OperationID
	}
	return fallback
}
func (v *View) syncHomeSend() {
	m := v.Model
	v.previousSends = slices.DeleteFunc(v.previousSends, func(previous presentedSend) bool {
		h := previous.presentation
		// A second send can start after the command receipt but before the
		// first input reaches the transcript. Keep that input until it hydrates.
		return v.devices || v.workspaceEditor != nil || h.session != m.SessionID || h.in.WorkspaceID != m.WorkspaceID ||
			(m.Resolved[h.in.OperationID] && h.state != domain.OperationConfirmed) ||
			h.hydrated && (previous.motion == nil || previous.motion.phase == sentAnimating && v.frameTime.Sub(previous.motion.started) >= previous.motion.animation().Duration+sentFooterFadeDuration)
	})
	h := v.homeSend
	if h == nil {
		return
	}
	if m.SessionID == "" && h.session != "" && v.selected == h.session {
		v.clearHomeSend()
		return
	}
	// Command receipts and the event stream may arrive in either order.
	for _, op := range m.Snapshot.Operations {
		if op.ID == h.in.OperationID {
			v.acceptHomeSend(m, op)
			break
		}
	}

	if h.session != "" {
		v.acceptHomeSend(m, domain.Operation{ID: h.in.OperationID, SessionID: h.session, State: h.state})
	}
	if v.devices || v.workspaceEditor != nil || m.WorkspaceID != h.in.WorkspaceID || (m.SessionID != "" && m.SessionID != h.session) {
		v.clearHomeSend()
		return
	}
	if m.SessionID == "" && m.Resolved[h.in.OperationID] {
		v.clearHomeSend()
	}
	if h.in.SessionID != "" && !v.homeSendPending() && m.Resolved[h.in.OperationID] && h.state != domain.OperationConfirmed {
		v.clearHomeSend()
	}
}
func (v *View) homeSendDetail(detail domain.SessionDetail) domain.SessionDetail {
	if h := v.homeSend; h != nil && v.Model.SessionID == "" && h.session != "" {
		detail = v.Model.Details[h.session]
	}
	if detail.HasLoadedHistory() || detail.Session.ID == "" {
		for _, previous := range v.previousSends {
			detail.Items = previous.presentation.projectInput(detail.Items)
		}
	}
	if v.homeSend != nil {
		detail.Items = v.homeSend.projectInput(detail.Items)
	}
	return detail
}

func (h *homeSendPresentation) projectInput(items []domain.Item) []domain.Item {
	if h.hydrated {
		return items
	}
	id := "input:" + h.in.OperationID
	for i := len(items) - 1; i >= 0; i-- {
		if items[i].ID == id {
			h.hydrated = true
			return items
		}
	}
	// Reserve the preview slot in the same copy that isolates worker history.
	projected := make([]domain.Item, len(items)+1)
	copy(projected, items)
	projected[len(items)] = domain.Item{ID: id, Kind: "user", TurnID: h.turn, Text: h.in.Text, Attachments: h.in.Attachments, Skills: h.in.Skills, ReferencePositions: h.in.ReferencePositions, Status: "dispatching", SentAt: &h.sentAt, Final: true}
	return projected
}
func (v *View) homeSendRows(rows []transcriptRow) []transcriptRow {
	h := v.homeSend
	if h == nil || h.turn != "" || h.in.Continue {
		return rows
	}
	key := "home-send-status:" + h.in.OperationID
	input := "input:" + h.in.OperationID
	turnID := ""
	for i := len(rows) - 1; i >= 0; i-- {
		if rows[i].key == input {
			turnID = rows[i].item.TurnID
			break
		}
	}
	if turnID == "" && len(rows) >= 2 && rows[len(rows)-2].key == input {
		sid := v.Model.SessionID
		if sid == "" {
			sid = h.session
		}
		if footer := trailingActiveTurnFooter(rows, v.Model.Details[sid].Turns); footer != "" {
			turnID = footer
		}
	}
	if v.adoptSendFooter(rows, turnID, key) {
		return rows
	}
	if !v.homeSendPending() {
		status := v.Model.Details[v.Model.SessionID].Session.Status
		if status == domain.ExecutionFailed || status == domain.ExecutionInterrupted || status == domain.ExecutionUnknown || status == domain.ExecutionAbandoned || h.state == domain.OperationRejected || h.state == domain.OperationIndeterminate {
			return rows
		}
	}
	label := "正在发送"
	if h.in.SessionID == "" {
		label = v.Model.FirstSubmissionProgressLabel(h.in.OperationID)
		if h.session != "" {
			label = "正在准备会话"
		}
	}
	if h.state == domain.OperationConfirmed || v.Model.Details[v.Model.SessionID].Session.Status == domain.ExecutionRunning {
		label = "进行中"
	}
	if h.state == domain.OperationIndeterminate || v.Model.UncertainSubmissions[h.in.OperationID] {
		return rows
	}
	if !v.Model.Connected {
		label = "等待重新连接"
	}
	if len(rows) > 0 && rows[len(rows)-1].key == input {
		rows = append(rows, transcriptRow{key: key, preparing: label, end: -1, opacity: 1})
	}
	return rows
}

func (v *View) adoptSendFooter(rows []transcriptRow, turnID, key string) bool {
	if turnID == "" {
		return false
	}
	for i, row := range rows {
		if row.footer == turnID && row.replyBefore == nil {
			if v.toolArrivals.footerKeys == nil {
				v.toolArrivals.footerKeys = map[string]string{}
			}
			v.toolArrivals.footerKeys[turnID] = key
			// If the preparing status row itself is still mid-reveal (for example when
			// an auto-continue wakeup merged onto an already-visible batch report),
			// keep the adopted footer on that same reveal clock instead of snapping.
			if m := v.toolArrivals.motions[key]; m != nil && !v.reduceMotion {
				cp := *m
				if p, active := cp.sample(v.frameTime); active {
					v.toolArrivals.motions[row.key] = &cp
					v.toolsAnimating = true
					rows[i].opacity = p
					return true
				}
			}
			// If the preceding continuation marker is still mid-reveal, keep the
			// adopted footer on that same reveal clock instead of snapping to 1.
			if i > 0 && domain.ContinuationMarker(rows[i-1].item) && rows[i-1].opacity < 1 {
				if opID, ok := strings.CutPrefix(key, "home-send-status:"); ok && rows[i-1].key == "input:"+opID {
					if m := v.toolArrivals.motions[rows[i-1].key]; m != nil {
						cp := *m
						v.toolArrivals.motions[row.key] = &cp
					}
					rows[i].opacity = rows[i-1].opacity
					return true
				}
			}
			// The pending status already occupied this output slot.
			rows[i].opacity = 1
			delete(v.toolArrivals.motions, row.key)
			return true
		}
	}
	return false
}

func trailingActiveTurnFooter(rows []transcriptRow, turns []domain.Turn) string {
	if len(rows) == 0 {
		return ""
	}
	last := rows[len(rows)-1]
	if last.footer == "" || last.replyBefore != nil {
		return ""
	}
	for _, turn := range turns {
		if turn.ID == last.footer && turn.Presentation != "compaction" && turn.Status.Active() {
			return turn.ID
		}
	}
	return ""
}

// Navigating away clears the ephemeral homeSend presentation, and other
// clients never owned one. While the owning worker has accepted the latest
// input before any active turn exists, keep a status row below that input and
// hand its native key off once the turn footer arrives.
func (v *View) startingSessionStatusRows(rows []transcriptRow, detail domain.SessionDetail, turns map[string]domain.Turn) []transcriptRow {
	if detail.History != nil && detail.History.Newer {
		return rows
	}
	activeFooter := ""
	for _, row := range rows {
		if row.footer != "" && row.replyBefore == nil && turns[row.footer].Status.Active() {
			activeFooter = row.footer
			break
		}
	}
	if v.toolArrivals != nil && v.toolArrivals.startingStatusKey != "" && activeFooter != "" {
		if v.adoptSendFooter(rows, activeFooter, v.toolArrivals.startingStatusKey) {
			v.toolArrivals.startingStatusKey = ""
			return rows
		}
	}
	if !detail.Session.Status.Active() || len(rows) == 0 || activeFooter != "" {
		if v.toolArrivals != nil {
			v.toolArrivals.startingStatusKey = ""
		}
		return rows
	}
	if detail.Session.ContextAction != nil && detail.Session.ContextAction.State.Active() {
		return rows
	}
	last := rows[len(rows)-1]
	isContinuation := domain.ContinuationMarker(last.item)
	if last.footer != "" || last.preparing != "" || last.restarting || (last.item.Kind != "user" && !isContinuation) || last.item.Status == "failed" {
		return rows
	}
	for _, req := range detail.Requests {
		if req.WorkID == "" && req.State.AwaitingResolution() {
			return rows
		}
	}
	opID, isInput := strings.CutPrefix(last.key, "input:")
	var opState domain.OperationState
	if isInput {
		if v.Model.UncertainSubmissions[opID] {
			return rows
		}
		opState = v.Model.SubmissionReceiptState(opID)
		for _, op := range v.Model.Snapshot.Operations {
			if op.ID == opID && (op.SessionID == "" || op.SessionID == detail.Session.ID) {
				opState = op.State
				break
			}
		}
		if opState == domain.OperationIndeterminate || opState == domain.OperationRejected || opState == domain.OperationAbandoned {
			return rows
		}
	}
	label := "正在准备会话"
	if len(detail.Turns) > 0 {
		label = "正在发送"
		if last.item.Status == "sent" || isContinuation {
			label = "正在准备"
		}
	}
	if detail.Session.Status == domain.ExecutionRunning || opState == domain.OperationConfirmed {
		label = "进行中"
	}
	if !v.Model.Connected {
		label = "等待重新连接"
	}
	key := "session-starting:" + detail.Session.ID
	if isInput {
		key = "home-send-status:" + opID
	}
	if v.toolArrivals != nil {
		v.toolArrivals.startingStatusKey = key
	}
	opacity := float32(1)
	if isContinuation && !v.reduceMotion && v.toolArrivals != nil {
		if v.toolArrivals.seen != nil {
			if !v.toolArrivals.seen[key] && v.toolArrivals.motions[key] == nil {
				v.toolArrivals.motions[key] = &toolDisclosureMotion{to: 1, start: v.frameTime, duration: 200 * time.Millisecond}
			}
			v.toolArrivals.seen[key] = true
		}
		if motion := v.toolArrivals.motions[key]; motion != nil {
			if p, active := motion.sample(v.frameTime); active {
				v.toolsAnimating = true
				opacity = p
			} else {
				delete(v.toolArrivals.motions, key)
			}
		}
	}
	return append(rows, transcriptRow{key: key, preparing: label, end: -1, opacity: opacity})
}

func (h *homeSendPresentation) pendingLabel() string {
	if h.state == domain.OperationIndeterminate {
		return "发送结果待核实"
	}
	if h.state == domain.OperationPreparing {
		return "正在准备会话"
	}
	return "正在发送"
}

func (v *View) presentedInputStatus(item domain.Item) string {
	if item.Kind == "user" && item.Status == "failed" {
		return "未送达"
	}
	h := v.homeSend
	if h == nil || !h.in.Continue || item.ID != "input:"+h.in.OperationID {
		return ""
	}
	if h.state == domain.OperationIndeterminate || v.Model.UncertainSubmissions[h.in.OperationID] {
		return ""
	}
	if v.homeSendPending() && h.state != domain.OperationConfirmed && item.Status != "sent" {
		return "正在发送"
	}
	return ""
}

func (v *View) steerProgressLabel(turn domain.Turn) string {
	h, m := v.homeSend, v.Model
	if h == nil || h.turn == "" || h.turn != turn.ID || h.session != m.SessionID || !turn.Status.Active() || !m.Connected ||
		h.state == domain.OperationConfirmed || !v.homeSendPending() {
		return ""
	}
	for _, item := range m.Details[m.SessionID].Items {
		if item.ID == "input:"+h.in.OperationID && (item.Status == "sent" || item.Status == "failed") {
			return ""
		}
	}
	if h.state == domain.OperationIndeterminate || m.UncertainSubmissions[h.in.OperationID] {
		return ""
	}
	return "正在发送"
}

func (v *View) homeSendStatus(t *n.Theme, label string) {
	v.replyFooter(t, domain.Turn{}, label)
}

func (v *View) acceptHomeSend(m *app.Model, op domain.Operation) {
	h := v.homeSend
	if h == nil || h.in.OperationID != op.ID {
		return
	}
	if h.state.ReceiptObserved() && !op.State.ReceiptObserved() {
		return
	}
	if op.State == domain.OperationPreparing && h.state != "" {
		return
	}
	h.state = op.State
	if op.SessionID == "" || (op.State != domain.OperationAccepted && op.State != domain.OperationDispatched && op.State != domain.OperationConfirmed) {
		return
	}
	if h.session == "" {
		h.session = op.SessionID
		if h.list != nil {
			if v.lists == nil {
				v.lists = map[string]*transcriptList{}
			}
			v.lists[op.SessionID] = h.list
		}
		v.sessionEntry = &sessionEntryMotion{session: op.SessionID, operation: op.ID, workspace: h.in.WorkspaceID, epoch: m.ConnectionEpoch}
	}
	if m.SessionID == "" && m.WorkspaceID == h.in.WorkspaceID {
		// The receipt can beat the event catalog. Keep the local preview until
		// that owning-device session is visible, so selection cannot fetch a
		// detail that the scoped model would correctly reject as unknown.
		for _, session := range m.Snapshot.Sessions {
			if session.ID == op.SessionID && session.WorkspaceID == h.in.WorkspaceID {
				m.SessionID = op.SessionID
				break
			}
		}
	}
	if m.SessionID == op.SessionID {
		delete(v.composerDocuments, "home-send-editor:"+op.ID)
	}
	if sent := v.sent; sent != nil && sent.input == "input:"+op.ID {
		sent.session = op.SessionID
	}
}

func (v *View) clearHomeSend() {
	if h := v.homeSend; h != nil {
		delete(v.composerDocuments, "home-send-editor:"+h.in.OperationID)
	}
	v.homeSend = nil
}
