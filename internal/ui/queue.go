package ui

import (
	"encoding/json"
	"errors"
	"fmt"
	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
	"slices"
	"strings"
	"time"
)

var queueRemoveIcon = svg("M5 5l10 10M15 5L5 15")

// Window-space text positions survive worker confirmation and queue removal.
// They belong only to the session currently on screen, never saved history.
type queuedMessageSource struct {
	item      domain.QueueItem
	bounds    n.Rect
	delivered bool
	preview   *homeSendPresentation
	motion    *sentMessageMotion
}

type queueCommandState struct {
	method, epoch string
	input         protocol.QueueInput
	editToken     string
}

func (v *View) pendingQueueCommand(sid string) *queueCommandState {
	pending := v.splitRoot().queueCommands[v.Model.WorkKey(sid, "queue")]
	if pending != nil && pending.epoch == v.Model.ConnectionEpoch {
		return pending
	}
	return nil
}

func queueItem(q domain.QueueState, id string) (domain.QueueItem, bool) {
	for _, item := range q.Items {
		if item.ID == id {
			return item, true
		}
	}
	return domain.QueueItem{}, false
}

func (p *queueCommandState) observed(q domain.QueueState) bool {
	if p == nil || q.Revision <= p.input.Revision {
		return false
	}
	item, exists := queueItem(q, p.input.ID)
	switch p.method {
	case "queue.remove", "queue.send":
		return !exists
	case "queue.edit":
		in := p.input
		return exists && item.Input.Text == in.Text && slices.Equal(item.Input.Attachments, in.Attachments) &&
			slices.Equal(item.Input.Skills, in.Skills) && slices.Equal(item.Input.ReferencePositions, in.ReferencePositions)
	case "queue.continue":
		return !q.Paused
	}
	return false
}

const queueArrivalDuration = 360 * time.Millisecond

type queuedArrivalMotion struct {
	input                  domain.Submission
	started                time.Time
	provisional, confirmed bool
}

func (v *View) beginQueueArrival(in domain.Submission) *queuedArrivalMotion {
	a := &queuedArrivalMotion{input: in, provisional: true}
	v.queueArrivals = append(v.queueArrivals, a)
	v.notify()
	return a
}

func (v *View) queueArrival(id string) *queuedArrivalMotion {
	for _, a := range v.queueArrivals {
		if a.input.OperationID == id {
			return a
		}
	}
	return nil
}

func (a *queuedArrivalMotion) animating(now time.Time) bool {
	return a != nil && !a.started.IsZero() && now.Sub(a.started) < queueArrivalDuration
}

func (v *View) cancelQueuedEdit() {
	m := v.Model
	sid := m.SessionID
	id := m.ActiveQueueEdit(sid).ID
	if id == "" {
		return
	}
	m.CancelQueueEdit(sid)
	v.focusComposer = true
	v.bump(v.signals().queueRev, v.signals().composerRev)
}

func (v *View) rememberQueuedSource(item domain.QueueItem, bounds n.Rect) {
	source := v.queueSources[item.ID]
	if source.delivered {
		return
	}
	if item.Input.OperationID != "" || source.item.Input.OperationID == "" {
		source.item = item
	}
	source.bounds = bounds
	v.queueSources[item.ID] = source
}
func (v *View) syncQueuedMotions() {
	m := v.Model
	if v.queueSourceSession != m.SessionID || v.queueSourceEpoch != m.ConversationGeneration() || v.devices {
		v.queueSources = map[string]queuedMessageSource{}
		v.queueSourceSession, v.queueSourceEpoch = m.SessionID, m.ConversationGeneration()
		v.queueArrivals = nil
		v.queueDisplay = domain.QueueState{}
	}
	if v.queueSources == nil {
		v.queueSources = map[string]queuedMessageSource{}
	}

	q := m.Queue()
	v.queueArrivals = slices.DeleteFunc(v.queueArrivals, func(a *queuedArrivalMotion) bool {
		id := a.input.OperationID
		_, pending := m.Pending[id]
		hasRow := slices.ContainsFunc(q.Items, func(item domain.QueueItem) bool { return item.ID == id })
		if hasRow {
			a.provisional = false
		} else {
			// The event stream delivers the queue write before its receipt. If
			// both arrive with a removal, never bring the departed row back.
			streamReceipt := m.Resolved[id] && slices.ContainsFunc(m.Snapshot.Operations, func(op domain.Operation) bool { return op.ID == id && op.State == domain.OperationConfirmed })
			if !a.provisional || streamReceipt || !a.confirmed && (!pending || m.UncertainSubmissions[id]) {
				return true
			}
		}
		if v.reduceMotion || m.Preferences.ReduceMotion {
			a.started = v.frameTime.Add(-queueArrivalDuration)
		}
		// Only the queue view starts the clock. Sync can run with the
		// previous model update's timestamp after a long idle.
		return hasRow && !pending && !a.started.IsZero() && !a.animating(v.frameTime)
	})
	newest := -1
	for id, source := range v.queueSources {
		queued, present := queueItem(q, id)
		if h := source.preview; h != nil {
			switch {
			case queueInputObserved(m.Details[m.SessionID], source):
				if h.turn == "" {
					// An idle send owns the pending footer until the confirmed
					// turn can take over its row in the transcript.
					h.state = domain.OperationConfirmed
				} else {
					source.preview = nil
				}
			case present && queued.State == domain.QueueItemFailed:
				v.rejectQueuedSend(&source)
			case present && queued.State == domain.QueueItemUnknown:
				h.state = domain.OperationIndeterminate
			}
		}
		if !source.delivered && source.item.Input.OperationID != "" {
			for index, item := range m.Details[m.SessionID].Items {
				if item.Kind == "user" && item.ID == "input:"+source.item.Input.OperationID {
					if index > newest {
						v.sent = v.queuedSendMotion(source)
						newest = index
					}
					source.delivered = true
					break
				}
			}
		}
		if source.motion != nil && source.motion.phase == sentAnimating && v.frameTime.Sub(source.motion.started) >= source.motion.animation().Duration+sentFooterFadeDuration {
			source.motion = nil
		}
		if !present && source.preview == nil && source.motion == nil {
			delete(v.queueSources, id)
		} else {
			v.queueSources[id] = source
		}
	}
}

func queueInputObserved(detail domain.SessionDetail, source queuedMessageSource) bool {
	return slices.ContainsFunc(detail.Items, func(item domain.Item) bool {
		return item.Kind == "user" && item.ID == "input:"+source.item.Input.OperationID
	})
}

func (v *View) queuedSendMotion(source queuedMessageSource) *sentMessageMotion {
	m := v.Model
	motion := &sentMessageMotion{input: "input:" + source.item.Input.OperationID, origin: m.SessionID, session: m.SessionID, epoch: m.ConversationGeneration(), workspace: m.WorkspaceID, queued: true, focused: true}
	motion.steer = source.preview != nil && source.preview.turn != ""
	if r := source.bounds; r.W > 0 {
		motion.source = n.Rect{X: r.X - 16, Y: r.Y - 12, W: r.W + 32, H: r.H + 24}
	}
	return motion
}

func (v *View) rejectQueuedSend(source *queuedMessageSource) {
	if v.sent == source.motion {
		v.sent = nil
	}
	source.preview, source.motion, source.delivered = nil, nil, false
}

func (v *View) projectQueuedSends(items []domain.Item) []domain.Item {
	var previews []*homeSendPresentation
	for _, source := range v.queueSources {
		if source.preview != nil {
			previews = append(previews, source.preview)
		}
	}
	slices.SortFunc(previews, func(a, b *homeSendPresentation) int { return a.sentAt.Compare(b.sentAt) })
	for _, preview := range previews {
		id := "input:" + preview.in.OperationID
		if slices.ContainsFunc(items, func(item domain.Item) bool { return item.ID == id && item.Kind == "queued" }) {
			// An owning-device snapshot may include the private queue record
			// before the actual transcript item is journaled.
			items = slices.DeleteFunc(slices.Clone(items), func(item domain.Item) bool { return item.ID == id && item.Kind == "queued" })
		}
		items = preview.projectInput(items)
	}
	return items
}

func (v *View) latestQueuedSendPreview(turn string) (string, *homeSendPresentation) {
	var id string
	var latest *homeSendPresentation
	detail := v.Model.Details[v.Model.SessionID]
	for key, source := range v.queueSources {
		if h := source.preview; h != nil && h.turn == turn && (latest == nil || h.sentAt.After(latest.sentAt)) {
			if turn != "" && queueInputObserved(detail, source) {
				continue
			}
			id, latest = key, h
		}
	}
	return id, latest
}

func (v *View) queuedSendStatusRows(rows []transcriptRow) []transcriptRow {
	id, h := v.latestQueuedSendPreview("")
	if h == nil {
		return rows
	}
	key, input := "queue-send-status:"+h.in.OperationID, "input:"+h.in.OperationID
	for _, row := range rows {
		if row.key != input {
			continue
		}
		turnID := row.item.TurnID
		if turnID == "" && len(rows) >= 2 && rows[len(rows)-2].key == input {
			turnID = trailingActiveTurnFooter(rows, v.Model.Details[v.Model.SessionID].Turns)
		}
		if v.adoptSendFooter(rows, turnID, key) {
			source := v.queueSources[id]
			source.preview = nil
			v.queueSources[id] = source
			return rows
		}
	}
	if len(rows) > 0 && rows[len(rows)-1].key == input {
		label := h.pendingLabel()
		if h.state == domain.OperationConfirmed {
			label = "进行中"
		}
		rows = append(rows, transcriptRow{key: key, preparing: label, end: -1, opacity: 1})
	}
	return rows
}

type queueViewSnapshot struct {
	q           domain.QueueState
	agentLabels map[string]string
	workerQueue domain.QueueState
	edit        app.QueueEdit
	pending     *queueCommandState
	recoverable bool
	provisional bool
	present     bool
	arriving    bool
	departure   *sentMessageMotion
}

func (v *View) queueSnapshot(sid string, now time.Time) queueViewSnapshot {
	m := v.Model
	q := m.Queue()
	if slices.ContainsFunc(q.Items, domain.IsOrchestrationWakeupQueueItem) {
		q.Items = slices.DeleteFunc(slices.Clone(q.Items), domain.IsOrchestrationWakeupQueueItem)
	}
	edit := m.ActiveQueueEdit(sid)
	pending := v.pendingQueueCommand(sid)
	workerQueue := q
	recoverable := m.QueueEdits[sid].Submitted != nil && (pending == nil || pending.epoch != m.ConnectionEpoch)
	if v.queueDrag != nil && (v.queueDrag.session != sid || v.queueDrag.epoch != m.ConnectionEpoch) {
		v.queueDrag = nil
	}
	provisional := false
	if pending != nil && pending.method == "queue.remove" {
		q.Items = slices.DeleteFunc(slices.Clone(q.Items), func(item domain.QueueItem) bool { return item.ID == pending.input.ID })
	}
	if len(v.queueSources) > 0 && slices.ContainsFunc(q.Items, func(item domain.QueueItem) bool { return v.queueSources[item.ID].delivered }) {
		q.Items = slices.DeleteFunc(slices.Clone(q.Items), func(item domain.QueueItem) bool { return v.queueSources[item.ID].delivered })
	}
	for _, a := range v.queueArrivals {
		if a.provisional {
			if !provisional {
				q.Items = slices.Clone(q.Items)
				q.SessionID = sid
				v.queueDrag = nil
				provisional = true
			}
			q.Items = append(q.Items, domain.QueueItem{ID: a.input.OperationID, Input: a.input})
		}
	}
	present := len(q.Items) > 0
	if present {
		if _, saved := m.QueueExpanded[sid]; !saved {
			m.QueueExpanded[sid] = true
		}
		v.queueDisplay = q
	} else if v.queueDisplay.SessionID == sid && len(v.queueDisplay.Items) > 0 {
		q = v.queueDisplay
		v.queueDrag = nil
	}
	arriving := false
	for _, item := range q.Items {
		if a := v.queueArrival(item.ID); a != nil {
			if a.started.IsZero() {
				if v.reduceMotion || m.Preferences.ReduceMotion {
					a.started = now.Add(-queueArrivalDuration)
				} else {
					a.started = now
					v.composerHeightUntil = now.Add(queueArrivalDuration)
				}
			}
			if a.animating(now) {
				arriving = true
			}
		}
	}
	var departure *sentMessageMotion
	if !present && len(q.Items) == 1 && !v.reduceMotion && m.Connected {
		source := v.queueSources[q.Items[0].ID]
		if motion := source.motion; motion != nil && motion == v.sent && motion.steer &&
			(motion.phase == sentAnimating || m.Active()) &&
			(source.preview == nil || source.preview.state != domain.OperationIndeterminate) {
			departure = motion
		}
	}
	return queueViewSnapshot{
		q:           q,
		agentLabels: m.QueueAgentLabels(q),
		workerQueue: workerQueue,
		edit:        edit,
		pending:     pending,
		recoverable: recoverable,
		provisional: provisional,
		present:     present,
		arriving:    arriving,
		departure:   departure,
	}
}

var queueSurfaceBg = s.LightDark(s.RGB(255, 255, 255), s.Palette.Surface)

func (v *View) queueDisclosure(t *n.Theme) {
	c := n.Current()
	sig := v.signals()

	n.DynamicOn(func() string {
		return sig.activeSessionID.Get()
	}, func(sid string) {
		if sid == "" {
			v.queueDisplay = domain.QueueState{}
			v.queueDrag = nil
			return
		}
		const backplateOverlap, bottomMargin = float32(16), float32(-17)

		snap := n.NewMemoFunc(func() queueViewSnapshot {
			_ = sig.queueRev.Get()
			_ = sig.composerRev.Get()
			_ = v.transcriptRev(sid).Get()
			return v.queueSnapshot(sid, c.Now())
		}, func(_, _ queueViewSnapshot) bool { return false })

		initSnap := snap.Peek()
		initOpacity := float32(1)
		if initSnap.edit.ID != "" {
			initOpacity = .45
		}
		initPresence := float32(0)
		if initSnap.present {
			initPresence = 1
		}
		maxBodyH := func() float32 {
			wh := c.Size().Get().Height
			if wh <= 0 {
				wh = 600
			}
			return min(float32(96), wh*.22) + 4
		}
		maxBodyHPeek := func() float32 {
			wh := c.Size().Peek().Height
			if wh <= 0 {
				wh = 600
			}
			return min(float32(96), wh*.22) + 4
		}
		arrivalProgress := func(a *queuedArrivalMotion, now time.Time) float32 {
			if a == nil {
				return 1
			}
			if v.reduceMotion || v.Model.Preferences.ReduceMotion || n.Untrack(c.Preferences).ReduceMotion {
				return 1
			}
			if !a.animating(now) {
				return 1
			}
			p := max(float32(now.Sub(a.started))/float32(queueArrivalDuration), 0)
			return composerDescentEase(p)
		}
		slotHeightFor := func(itemID string, now time.Time) float32 {
			return 32 * arrivalProgress(v.queueArrival(itemID), now)
		}
		rawRowsHeight := func(sn queueViewSnapshot, now time.Time) float32 {
			total := float32(4)
			for _, item := range sn.q.Items {
				total += slotHeightFor(item.ID, now)
			}
			return total
		}
		arrivalExtent := func(sn queueViewSnapshot, now time.Time) float32 {
			return min(rawRowsHeight(sn, now), maxBodyHPeek())
		}
		initFull := arrivalExtent(initSnap, c.Now())
		queueIsExpanded := func() bool {
			exp, saved := v.Model.QueueExpanded[sid]
			return !saved || exp
		}
		initExpanded := float32(0)
		if queueIsExpanded() {
			initExpanded = 1
		}

		contentOpacity := n.NewAnimated(initOpacity, motionAnimation(180*time.Millisecond))
		presenceAnim := n.NewAnimated(initPresence, motionAnimation(160*time.Millisecond))
		disclosure := n.Animation{Duration: 200 * time.Millisecond, Ease: toolDisclosureEase}
		expandedAnim := n.NewAnimated(initExpanded, disclosure)
		// A saved collapsed queue needs no rows until opened. Keep them
		// mounted across subsequent toggles, including fast reversals.
		rowsMounted := n.NewSignal(initExpanded > 0)
		dragPreview := n.NewSignal(-1)
		arrivalNow := n.NewSignal(c.Now())
		queueScroll := n.NewScrollState()

		frozenBodyH := initFull
		lastMeasuredBodyH := initFull
		followArrivalScroll := false

		wasArriving := initSnap.arriving
		arrivalLoop := n.OnFrame(func(f n.Frame) bool {
			arrivalNow.Set(f.Now)
			still := false
			for _, a := range v.queueArrivals {
				if a.animating(f.Now) {
					still = true
					break
				}
			}
			if !still {
				followArrivalScroll = false
				wasArriving = false
				// Retire confirmed rows once, without waking the transcript.
				v.frameTime = f.Now
				v.syncQueuedMotions()
			}
			return still
		})
		if !initSnap.arriving {
			arrivalLoop.Stop()
		}
		departureLoop := n.OnFrame(func(_ n.Frame) bool {
			sn := snap.Peek()
			if sn.departure != nil {
				if sn.departure.phase == sentAnimating {
					presenceAnim.Jump(1 - sn.departure.progress())
					return true
				}
				if sn.departure.phase == sentAwaitingRow {
					presenceAnim.Jump(1)
					return true
				}
			}
			return false
		})
		if initSnap.departure == nil {
			departureLoop.Stop()
		}

		n.Watch(arrivalNow.Get, func(now, _ time.Time) {
			if !followArrivalScroll || !v.Model.QueueExpanded[sid] {
				return
			}
			sn := snap.Peek()
			if !sn.present {
				return
			}
			wantY := max(0, rawRowsHeight(sn, now)-maxBodyHPeek())
			if wantY > 0 {
				queueScroll.ScrollTo(queueScroll.X(), wantY)
			}
		})

		type queueWatchKey struct {
			rev  uint64
			size n.Size
		}
		n.Watch(func() queueWatchKey {
			r := sig.queueRev.Get() + sig.composerRev.Get() + v.transcriptRev(sid).Get()
			sz := c.Size().Get()
			return queueWatchKey{rev: r, size: sz}
		}, func(_, _ queueWatchKey) {
			now := c.Now()
			sn := snap.Peek()
			targetOp := float32(1)
			if sn.edit.ID != "" {
				targetOp = .45
			}
			contentOpacity.Animate(targetOp, motionAnimation(180*time.Millisecond))

			targetPresence := float32(0)
			if sn.present {
				targetPresence = 1
			}
			presenceMotion := motionAnimation(160 * time.Millisecond)
			if sn.arriving {
				presenceMotion = n.Animation{Duration: queueArrivalDuration, Ease: composerDescentEase}
			}
			if sn.departure != nil {
				presenceAnim.Jump(1 - sn.departure.progress())
				departureLoop.Start()
			} else {
				presenceAnim.Animate(targetPresence, presenceMotion)
			}

			if sn.present {
				if sn.arriving {
					frozenBodyH = arrivalExtent(sn, now)
				} else if lastMeasuredBodyH > 0 {
					frozenBodyH = lastMeasuredBodyH
				} else {
					frozenBodyH = arrivalExtent(sn, now)
				}
			}

			if sn.arriving {
				if !wasArriving {
					if v.Model.QueueExpanded[sid] && (queueScroll.MaxY() <= 0 || queueScroll.MaxY()-queueScroll.Y() <= 8) {
						followArrivalScroll = true
					}
					arrivalNow.Set(now)
				}
				arrivalLoop.Start()
			}
			wasArriving = sn.arriving

			targetExp := float32(0)
			if queueIsExpanded() {
				targetExp = 1
				rowsMounted.Set(true)
			}
			expandedAnim.Set(targetExp)
		})

		n.Watch(func() bool {
			return !snap.Get().present && presenceAnim.Settled() && presenceAnim.Get() <= .001
		}, func(collapsed, _ bool) {
			if collapsed {
				v.queueDisplay = domain.QueueState{}
			}
		})

		currentBodyExtent := func() float32 {
			sn := snap.Get()
			if !sn.present {
				return frozenBodyH
			}
			return arrivalExtent(sn, arrivalNow.Get())
		}
		bodyHeight := func() float32 { return currentBodyExtent() * expandedAnim.Get() }
		surfaceHeightOf := func() float32 {
			sn := snap.Get()
			p := presenceAnim.Get()
			h := bodyHeight()
			if sn.arriving {
				return 32*p + h
			}
			return (32 + h) * p
		}
		naturalRootFlow := func() bool {
			return snap.Get().present && presenceAnim.Get() >= .999 && expandedAnim.Get() >= .999
		}

		n.Watch(func() float32 {
			sn := snap.Get()
			if sn.departure != nil && sn.departure.phase == sentAnimating {
				return max(0, surfaceHeightOf()+backplateOverlap+bottomMargin)
			}
			return -1
		}, func(rel, _ float32) {
			if rel >= 0 {
				if state := v.lists[sid]; state != nil {
					state.SetEndOverlayRelease(rel)
				}
			}
		})

		n.Show(func() bool {
			sn := snap.Get()
			return sn.recoverable && !sn.present
		}, func() {
			ghost("恢复待发编辑").
				Disabled(func() bool {
					_ = sig.queueRev.Get()
					_ = sig.composerRev.Get()
					return v.Model.HasPendingInput() || v.Model.HistoryEdits[sid].ItemID != ""
				}).
				OnClick(func() {
					v.editQueued(v.Model.QueueEdits[sid].ID)
				})
		})

		visible := func() bool {
			return snap.Get().present || presenceAnim.Get() > .001
		}

		root := n.Column().Key("queued-turns:"+sid).Label("待发送队列").
			Hidden(func() bool { return !visible() }).
			IgnoreInput(func() bool { return !snap.Get().present }).
			Style(
				s.Width(s.Fill),
				s.Gap(0),
				s.Background(queueSurfaceBg),
				s.BorderWidth(func() float32 {
					if !visible() {
						return 0
					}
					return 1
				}),
				s.BorderColor(func() s.Color {
					if !visible() {
						return s.Transparent
					}
					return s.Palette.Border
				}),
				s.MarginBottom(func() float32 {
					if !visible() {
						return 0
					}
					return bottomMargin
				}),
				s.Height(func() s.Length {
					if !visible() {
						return s.Px(0)
					}
					if naturalRootFlow() {
						return s.Auto
					}
					return s.Px(surfaceHeightOf() + backplateOverlap)
				}),
				s.Dynamic(func() s.Attr {
					if naturalRootFlow() {
						return s.Padding(0, 0, backplateOverlap-2, 0)
					}
					return s.Padding(0)
				}),
				s.Y(func() float32 {
					if !visible() {
						return 0
					}
					return backplateOverlap * (1 - presenceAnim.Get())
				}),
				s.Overflow(s.Clip),
				s.Radius(16, 16, 0, 0),
			)

		n.Show(func() bool { return dragPreview.Get() >= 0 }, func() {
			n.Shortcut(0, n.KeyEscape, func() {
				if d := v.queueDrag; d != nil && d.phase == queueDragging {
					v.queueDrag = nil
					dragPreview.Set(-1)
				}
			})
		})

		root.Children(func() {
			n.Show(visible, func() {
				n.Row().Style(
					s.Width(s.Fill),
					s.Height(32),
					s.NoShrink(true),
					s.Padding(0, 14, 0, 14),
					s.Align(s.Center),
					s.Gap(8),
					s.Opacity(contentOpacity.Get),
				).Children(func() {
					heading := n.Row().Key("queue-heading").Style(s.Height(32), s.Grow(1), s.MinWidth(0))
					heading.DrawOver(func(_ *n.Painter, r n.Rect) {
						sn := snap.Peek()
						for _, item := range sn.q.Items {
							if a := v.queueArrival(item.ID); sn.present && !v.Model.QueueExpanded[sid] && (a == nil || !a.provisional) {
								v.rememberQueuedSource(item, n.Rect{X: r.X + 20, Y: r.Y + 6, W: r.W - 20, H: 20})
							}
						}
					})
					heading.Children(func() {
						trigger := n.ButtonBase().Key("queue-disclosure").
							Style(s.Height(32), s.MinWidth(0), s.Justify(s.Start), textHoverStyle(s.Palette.Text.Alpha(.86))).
							Label(func() string { return fmt.Sprintf("待发送 %d", len(snap.Get().q.Items)) }).
							OnClick(func() {
								if snap.Peek().present {
									v.Model.QueueExpanded[sid] = !v.Model.QueueExpanded[sid]
									v.bump(sig.queueRev)
								}
							})
						trigger.Children(func() {
							font := n.Font{Family: n.Untrack(c.Theme).Font, Size: 12, Weight: 500}
							n.Row().Style(s.Gap(3), s.Align(s.Baseline), s.Y(inlineCenterOffset("待发送", font))).Children(func() {
								inlineSymbolRotated(chevron, "待发送", font, 14, subtle(t), disclosure, func() float32 {
									_ = sig.queueRev.Get()
									if v.Model.QueueExpanded[sid] {
										return 0
									}
									return -90
								}).Style(s.Width(toolbarIconSize), s.TextAlign(s.Center))
								n.Text("待发送").Style(s.FontSize(12), s.FontWeight(500), s.FixedLineHeight(18))
								n.Text(func() string { return fmt.Sprint(len(snap.Get().q.Items)) }).Style(s.FontSize(12), s.FixedLineHeight(18), s.TextColor(s.Palette.TextMuted))
							})
						})
					})
					n.Show(func() bool { return snap.Get().recoverable }, func() {
						ghost("恢复待发编辑").Style(s.FontSize(11)).
							Disabled(func() bool {
								_ = sig.queueRev.Get()
								_ = sig.composerRev.Get()
								return v.Model.HasPendingInput() || v.Model.HistoryEdits[sid].ItemID != ""
							}).
							OnClick(func() {
								v.editQueued(v.Model.QueueEdits[sid].ID)
							})
					})
					n.Show(func() bool { return snap.Get().q.Paused }, func() {
						font := n.Font{Family: n.Untrack(c.Theme).Font, Size: 11, Weight: 400}
						n.Row().Style(s.Height(18), s.Gap(8), s.Align(s.Baseline), s.Y(inlineCenterOffset("已暂停", font))).Children(func() {
							n.Text("已暂停").Style(s.FontSize(11), s.FixedLineHeight(18), s.TextColor(s.Palette.TextMuted)).Tooltip(func() string { return snap.Get().q.Reason })
							controlFeedback(n.Button(func() string {
								if p := snap.Get().pending; p != nil && p.method == "queue.continue" {
									return "正在恢复队列"
								}
								return "继续队列"
							}), n.Untrack(c.Theme).Radius).Style(
								s.FontWeight(400),
								s.Justify(s.Start),
								s.Background(s.Transparent),
								s.BorderWidth(0),
								s.BorderColor(s.Transparent),
								s.Padding(0),
								s.FontSize(11),
								s.FixedLineHeight(18),
								s.Height(18),
							).
								Disabled(func() bool {
									sn := snap.Get()
									return !v.Model.Connected || sn.pending != nil
								}).
								OnClick(func() {
									sn := snap.Peek()
									if sn.present {
										v.queueCommand("queue.continue", protocol.QueueInput{SessionID: sid, Revision: sn.q.Revision})
										v.bump(sig.queueRev)
									}
								})
						})
					})
				})

				body := n.Column().Key("queue-body").Style(
					s.Width(s.Fill),
					s.Gap(0),
					s.NoShrink(true),
					s.Overflow(s.Clip),
					s.Opacity(contentOpacity.Get),
					s.Height(func() s.Length {
						if naturalRootFlow() {
							return s.Auto
						}
						return s.Px(bodyHeight())
					}),
				)
				body.Children(func() {
					n.Show(rowsMounted, func() {
						scroll := n.ScrollView().Key("queue-scroll").TrackScroll(queueScroll).Hidden(func() bool {
							return expandedAnim.Get() <= .001
						}).Style(
							s.Width(s.Fill),
							s.NoShrink(true),
							s.MaxHeight(func() s.Length { return s.Px(maxBodyH()) }),
							s.Padding(0, 4),
						).Label("待发送消息列表")
						scroll.DrawOver(func(_ *n.Painter, r n.Rect) {
							if snap.Peek().present && expandedAnim.Peek() >= .999 && r.H > 0 {
								lastMeasuredBodyH = r.H
								frozenBodyH = r.H
							}
						})
						scroll.Children(func() {
							n.Column().Key("queue-rows").Style(s.Width(s.Fill), s.Gap(0)).Children(func() {
								itemsMemo := n.NewMemoFunc(func() []domain.QueueItem {
									return snap.Get().q.Items
								}, func(_, _ []domain.QueueItem) bool { return false })
								itemIDs := func() []string {
									list := itemsMemo.Get()
									ids := make([]string, len(list))
									for i, it := range list {
										ids[i] = it.ID
									}
									return ids
								}
								type queueRowInfo struct {
									text    string
									preview string
									status  string
									local   bool
								}
								reorderAnims := map[string]*n.Animated{}
								prevOrder := map[string]int{}
								for i, it := range itemsMemo.Peek() {
									prevOrder[it.ID] = i
								}
								n.WatchFunc(itemIDs, func(next, prev []string) {
									if len(next) == len(prev) && v.queueDrag == nil && !v.reduceMotion && !c.Preferences().ReduceMotion {
										for newIdx, id := range next {
											if oldIdx, ok := prevOrder[id]; ok && oldIdx != newIdx {
												if anim := reorderAnims[id]; anim != nil {
													anim.Jump(float32(oldIdx-newIdx) * 32)
													anim.Animate(0, motionAnimation(160*time.Millisecond))
												}
											}
										}
									}
									clear(prevOrder)
									for i, id := range next {
										prevOrder[id] = i
									}
								}, func(_, _ []string) bool { return false })
								n.For(itemIDs, func(id string) string { return id }, func(itemID string) {
									idx := func() int {
										for i, it := range itemsMemo.Get() {
											if it.ID == itemID {
												return i
											}
										}
										return -1
									}
									itemVal := func() domain.QueueItem {
										for _, it := range itemsMemo.Get() {
											if it.ID == itemID {
												return it
											}
										}
										return domain.QueueItem{ID: itemID}
									}
									reorderY := n.NewAnimated(0, motionAnimation(160*time.Millisecond))
									reorderAnims[itemID] = reorderY
									n.OnCleanup(func() { delete(reorderAnims, itemID) })
									isArriving := v.queueArrival(itemID) != nil
									slotAnim := n.Transition{
										Animation: motionAnimation(160 * time.Millisecond),
										Pose:      true,
										Opacity:   true,
										Colors:    true,
									}
									slot := n.Column().Key("queue-slot:"+itemID).Style(
										s.Width(s.Fill),
										s.NoShrink(true),
										s.Overflow(s.Clip),
										s.Height(func() s.Length {
											if isArriving {
												return s.Px(slotHeightFor(itemID, arrivalNow.Get()))
											}
											return s.Px(32)
										}),
										s.Exit(s.Collapse(true), s.Opacity(0)),
										s.Invisible(func() bool {
											sn := snap.Get()
											return sn.departure != nil && sn.departure.phase == sentAnimating
										}),
										s.Y(func() float32 {
											_ = snap.Get()
											to := dragPreview.Get()
											d := v.queueDrag
											if d == nil {
												return 0
											}
											if d.phase == queueDragSaving {
												i := idx()
												if d.id == itemID {
													return float32(d.to-d.from) * 32
												}
												if d.from < d.to && i > d.from && i <= d.to {
													return -32
												}
												if d.from > d.to && i >= d.to && i < d.from {
													return 32
												}
												return 0
											}
											if to < 0 || d.phase != queueDragging || d.id == itemID {
												return 0
											}
											i := idx()
											if d.from < to && i > d.from && i <= to {
												return -32
											}
											if d.from > to && i >= to && i < d.from {
												return 32
											}
											return 0
										}),
										n.Animate(&slotAnim),
									)
									slot.Children(func() {
										row := n.Row().Key(itemID).Group().Style(
											s.Position(s.Absolute),
											s.Left(0), s.Right(0), s.Top(0),
											s.Y(reorderY.Get),
											s.Width(s.Fill),
											s.Height(32),
											s.Padding(0, 10, 0, 10),
											s.Gap(3),
											s.Radius(5),
											s.Align(s.Center),
											s.Background(s.Transparent),
											s.Hover(s.Background(colorControlHover)),
											s.FocusWithin(s.Background(colorControlHover)),
											n.Animate(&n.Transition{Animation: motionAnimation(120 * time.Millisecond), Colors: true, Shadow: true}),
										)
										draggingSig := v.queueRowGestures(row, itemID, func() domain.QueueState { return snap.Peek().q }, idx, dragPreview)
										row.OnPointer(func(ev n.PointerEvent) {
											if ev.Kind == n.PointerRelease {
												if d := v.queueDrag; d != nil && d.id == itemID && d.phase == queueDragging {
													b := root.Bounds()
													if ev.Window.X < b.X || ev.Window.X > b.X+b.W || ev.Window.Y < b.Y || ev.Window.Y > b.Y+b.H {
														v.queueDrag = nil
														dragPreview.Set(-1)
													}
												}
											}
										})
										row.Style(
												s.Dynamic(func() s.Attr {
													if draggingSig.Get() {
														return s.Of(
															s.Background(s.Palette.SurfaceHover),
															s.Shadow(s.BoxShadow{X: 0, Y: 2, Blur: 6, Spread: 0, Color: s.RGBA(0, 0, 0, .08)}),
														)
													}
													return s.Attr{}
												}),
											)

											row.Children(func() {
												n.Text(func() string { return fmt.Sprint(idx() + 1) }).Style(
													s.Width(16),
													s.TextAlign(s.Center),
													s.Font("Menlo"),
													s.FontSize(11),
													s.FixedLineHeight(18),
													s.TextColor(colorSubtle),
												)

												rowInfo := n.NewMemo(func() queueRowInfo {
													sn := snap.Get()
													item := itemVal()
													a := v.queueArrival(item.ID)
													local := a != nil && a.provisional
													preview := item.Input.Text
													status := map[string]string{"dispatching": "正在发送", "failed": "未发送", "unknown": "待核实"}[string(item.State)]
													if sn.edit.ID == item.ID {
														preview = v.Model.Drafts["session:"+sid]
													}
													if sn.pending != nil && sn.pending.input.ID == item.ID && !sn.pending.observed(sn.workerQueue) {
														switch sn.pending.method {
														case "queue.edit":
															preview, status = sn.pending.input.Text, "正在保存"
														case "queue.send":
															status = "正在发送"
														}
													}
													text := strings.ReplaceAll(strings.TrimSpace(preview), "\n", " ")
													if len(item.Input.Attachments) > 0 {
														if text != "" {
															text += " · "
														}
														text += fmt.Sprintf("%d 个附件", len(item.Input.Attachments))
													}
													if len(item.Input.Skills) > 0 {
														if text != "" {
															text += " · "
														}
														for i, skill := range item.Input.Skills {
															if i > 0 {
																text += ", "
															}
															text += "/" + skill.Name
														}
													}
													if agent := sn.agentLabels[item.ID]; agent != "" {
														text = agent + " · " + text
														preview = agent + " · " + preview
													}
													return queueRowInfo{text: text, preview: preview, status: status, local: local}
												})

												queuedText := n.Text(func() string {
													return rowInfo.Get().text
												}).Style(
													s.Grow(1),
													s.MinWidth(0),
													s.SingleLine(true),
													s.Ellipsis("…"),
													s.FontSize(14),
													s.FixedLineHeight(20),
													s.TextColor(s.Palette.Text.Alpha(.86)),
												).Tooltip(func() string {
													return rowInfo.Get().preview
												})
												queuedText.DrawOver(func(_ *n.Painter, r n.Rect) {
													sn := snap.Peek()
													item, found := queueItem(sn.q, itemID)
													a := v.queueArrival(itemID)
													if sn.present && found && (a == nil || !a.provisional) {
														v.rememberQueuedSource(item, r)
													}
												})

												n.Show(func() bool {
													return rowInfo.Get().status != ""
												}, func() {
													n.Text(func() string {
														return rowInfo.Get().status
													}).Key("queue-status").Style(s.FontSize(11), s.TextColor(colorSubtle))
												})

												const actionsWidth = float32(3*toolbarActionSize + 2)
												alwaysShow := func() bool { return c.Size().Get().Width < 720 }
												n.Column().Key("queue-action-space").Style(
													s.NoShrink(true),
													s.Margin(0, 0, 0, -3),
													s.Width(func() s.Length {
														if alwaysShow() {
															return s.Px(actionsWidth + 3)
														}
														return s.Px(0)
													}),
													s.GroupHover(s.Width(actionsWidth+3)),
													s.GroupFocusWithin(s.Width(actionsWidth+3)),
													n.Animate(&n.Transition{Animation: motionAnimation(120 * time.Millisecond), Width: true}),
												)
												n.Row().Key("queue-actions-group").Style(
													s.Position(s.Absolute),
													s.Right(10), s.Top((32-toolbarActionSize)/2),
													s.Width(actionsWidth),
													s.Height(toolbarActionSize),
													s.Gap(1),
													s.Opacity(func() float32 {
														if alwaysShow() {
															return 1
														}
														return 0
													}),
													s.GroupHover(s.Opacity(1)),
													s.GroupFocusWithin(s.Opacity(1)),
													n.Animate(&n.Transition{Animation: motionAnimation(120 * time.Millisecond), Opacity: true}),
												).Children(func() {
													control(5).Style(s.Width(toolbarActionSize), s.Height(toolbarActionSize)).
														Label(func() string { return fmt.Sprintf("立即发送待发消息 %d", idx()+1) }).
														Tooltip(func() string { return fmt.Sprintf("立即发送待发消息 %d", idx()+1) }).
														Disabled(func() bool {
															sn := snap.Get()
															item := itemVal()
															locked := rowInfo.Get().local || !v.Model.Connected || sn.pending != nil || item.State.Reserved()
															return locked || (v.Model.Active() && (v.Model.ActiveTurn() == "" || !v.Model.CanSteerQueued(sid, item.Input))) || item.State != ""
														}).
														OnClick(func() {
															sn := snap.Peek()
															if sn.present {
																v.queueCommand("queue.send", protocol.QueueInput{SessionID: sid, ID: itemID, Revision: sn.q.Revision, TurnID: v.Model.ActiveTurn()})
																v.bump(sig.queueRev)
															}
														}).
														Children(func() { n.Icon(arrow).Style(s.Width(toolbarIconSize), s.Height(toolbarIconSize)) })

													control(5).Style(s.Width(toolbarActionSize), s.Height(toolbarActionSize)).
														Label(func() string { return fmt.Sprintf("编辑待发消息 %d", idx()+1) }).
														Tooltip(func() string { return fmt.Sprintf("编辑待发消息 %d", idx()+1) }).
														Disabled(func() bool {
															sn := snap.Get()
															item := itemVal()
															locked := rowInfo.Get().local || !v.Model.Connected || sn.pending != nil || item.State.Reserved()
															return locked || sn.edit.ID != "" || v.Model.HasPendingInput()
														}).
														OnClick(func() {
															if snap.Peek().present {
																v.editQueued(itemID)
															}
														}).
														Children(func() { n.Icon(editIcon).Style(s.Width(toolbarIconSize), s.Height(toolbarIconSize)) })

													control(5).Style(s.Width(toolbarActionSize), s.Height(toolbarActionSize)).
														Label(func() string { return fmt.Sprintf("移除待发消息 %d", idx()+1) }).
														Tooltip(func() string { return fmt.Sprintf("移除待发消息 %d", idx()+1) }).
														Disabled(func() bool {
															sn := snap.Get()
															item := itemVal()
															return rowInfo.Get().local || !v.Model.Connected || sn.pending != nil || item.State == "dispatching" || sn.edit.ID == item.ID
														}).
														OnClick(func() {
															sn := snap.Peek()
															if sn.present {
																v.queueCommand("queue.remove", protocol.QueueInput{SessionID: sid, ID: itemID, Revision: sn.q.Revision})
																v.bump(sig.queueRev)
															}
														}).
														Children(func() { n.Icon(queueRemoveIcon).Style(s.Width(toolbarIconSize), s.Height(toolbarIconSize)) })
												})
											})
										})
									})
									n.Column().Key("queue-end").Style(s.Height(4), s.NoShrink(true))
								})
							})
						})
					})
				})
			})
		})
}

func (v *View) queueEditBar(t *n.Theme) {
	sig := v.signals()
	active := func() bool {
		_ = sig.queueRev.Get()
		_ = sig.composerRev.Get()
		sid := sig.activeSessionID.Get()
		return sid != "" && v.Model.ActiveQueueEdit(sid).ID != ""
	}
	n.Show(active, func() {
		n.Row().Key("queue-edit-bar").Style(
			s.Position(s.Absolute),
			s.Left(6), s.Right(14), s.Top(10),
			s.Height(28),
			s.Padding(0, 0, 6, 10),
			s.Gap(5),
			s.Align(s.Center),
			fadeStyle(motionAnimation(180*time.Millisecond).Duration),
		).Children(func() {
			n.Icon(editIcon).Style(s.Width(12), s.Height(12), s.TextColor(s.Palette.TextMuted))
			n.Text("编辑待发消息").Style(s.FontSize(11), s.FixedLineHeight(22), s.TextColor(s.Palette.TextMuted))
			n.Spacer().Style(s.Grow(1))
			ghost("取消编辑").Style(s.Padding(0, 4), s.Height(22), s.FontSize(11)).
				Disabled(func() bool {
					_ = sig.queueRev.Get()
					return v.pendingQueueCommand(v.Model.SessionID) != nil
				}).
				OnClick(func() {
					v.cancelQueuedEdit()
				})
		})
	})
}
func (v *View) queueCommand(method string, in protocol.QueueInput) {
	m, root := v.Model, v.splitRoot()
	sid := in.SessionID
	if v.Controller == nil || v.pendingQueueCommand(sid) != nil {
		if method == "queue.reorder" {
			v.queueDrag = nil
		}
		return
	}
	key := m.WorkKey(sid, "queue")
	pending := &queueCommandState{method: method, epoch: m.ConnectionEpoch, input: in}
	if root.queueCommands == nil {
		root.queueCommands = map[app.WorkKey]*queueCommandState{}
	}
	root.queueCommands[key] = pending
	var prepare func() error
	switch method {
	case "queue.edit":
		pending.editToken = m.ActiveQueueEdit(sid).Token
		m.SuspendQueueEdit(sid)
		v.focusComposer = true
		if root.Saver != nil {
			root.queueState()
			prepare = root.Saver.FlushLatest
		}
	case "queue.send":
		if item, ok := queueItem(m.Queue(), in.ID); ok && item.Input.OperationID != "" {
			source := v.queueSources[in.ID]
			source.item = item
			source.preview = &homeSendPresentation{in: item.Input, sentAt: time.Now(), session: sid, turn: in.TurnID}
			source.motion, source.delivered = v.queuedSendMotion(source), true
			if v.queueSources == nil {
				v.queueSources = make(map[string]queuedMessageSource)
			}
			v.queueSources[in.ID], v.sent = source, source.motion
			v.notify()
		}
	}
	finish := func(m *app.Model, b json.RawMessage, err error) {
		if root.queueCommands[key] != pending {
			return
		}
		delete(root.queueCommands, key)
		if method == "queue.reorder" && v.queueDrag != nil && v.queueDrag.session == sid {
			v.queueDrag = nil
		}
		var q domain.QueueState
		if err == nil {
			err = json.Unmarshal(b, &q)
			if err == nil && (q.SessionID != sid || q.Revision < in.Revision) {
				err = fmt.Errorf("设备返回的队列状态与操作不一致")
			}
		}
		if err == nil {
			m.SetQueue(q)
		}
		current := m.Details[sid].Queue
		observed := pending.observed(current)
		if method == "queue.send" && v.Model.SessionID == sid && v.Model.ConnectionEpoch == pending.epoch {
			if source, ok := v.queueSources[in.ID]; ok && err != nil {
				observed = observed || queueInputObserved(m.Details[sid], source)
				if !observed && source.preview != nil {
					var remote *protocol.RemoteError
					if errors.As(err, &remote) {
						v.rejectQueuedSend(&source)
					} else {
						source.preview.state = domain.OperationIndeterminate
						observed = true
					}
					v.queueSources[in.ID] = source
				}
			}
		}
		if method == "queue.edit" {
			save := m.QueueEdits[sid]
			if save.Submitted != nil && save.Token == pending.editToken {
				if err == nil || observed {
					delete(m.QueueEdits, sid)
				} else if v.Model.SessionID == sid && root.focusedView() == v {
					draftKey := "session:" + sid
					// Only reopen automatically if the user has left the ordinary
					// draft alone. Otherwise its editor and selection stay live.
					if m.Drafts[draftKey] == save.Displaced && slices.Equal(m.Attachments[draftKey], save.DisplacedAttachments) &&
						slices.Equal(m.DraftSkills[draftKey], save.DisplacedSkills) && !v.Model.HasPendingInput() && m.HistoryEdits[sid].ItemID == "" {
						m.ResumeQueueEdit(sid, save.Revision)
						v.focusComposer = v.composerHadFocus
					}
				}
			}
		}
		if err != nil && !observed {
			m.Error = err.Error()
		}
	}
	if !v.do(app.Job{Method: method, Input: in, Prepare: prepare, Apply: finish}) {
		finish(m, nil, &protocol.RemoteError{Code: "notSent", Message: "设备操作繁忙，请重试"})
	}
}

func (v *View) saveQueued() {
	m := v.Model
	sid := m.SessionID
	edit := m.ActiveQueueEdit(sid)
	if _, exists := queueItem(m.Queue(), edit.ID); !exists || v.pendingQueueCommand(sid) != nil || !m.Connected || !m.HasDraftContent(m.DraftKey()) {
		return
	}
	refs, err := m.SubmissionAttachments(m.WorkspaceID)
	if err != nil {
		m.Error = err.Error()
		return
	}
	skills, err := m.SubmissionSkills()
	if err != nil {
		m.Error = err.Error()
		return
	}
	if skills == nil {
		skills = []domain.SkillReference{}
	}
	v.queueCommand("queue.edit", protocol.QueueInput{ReferencePositions: m.DraftReferencePositions(m.DraftKey()), Skills: skills, Attachments: refs,
		SessionID: sid, ID: edit.ID, Revision: edit.Revision, Text: m.Drafts[m.DraftKey()]})
}

func (v *View) submitActive(in domain.Submission, method, turn string) {
	m := v.Model
	var sent *sentMessageMotion
	var payload any = in
	var arrival *queuedArrivalMotion
	if method == "turn.enqueue" {
		arrival = v.beginQueueArrival(in)
	}
	if method == "turn.steer" {
		sent = v.beginPresentedSend(in, turn)
		payload = protocol.SteerInput{Input: in, TurnID: turn}
	}
	var prepare func() error
	if v.Saver != nil {
		state, _ := v.persistenceModel().EncodeState()
		v.Saver.QueueEncoded(state)
		v.lastQueued = state
		prepare = v.Saver.FlushLatest
	}
	if !v.do(app.Job{Method: method, Input: payload, Prepare: prepare, Apply: func(m *app.Model, b json.RawMessage, err error) {
		if err != nil {
			if arrival != nil {
				arrival.provisional = false
			}
			if sent != nil {
				v.presentedSendError(m, in, err)
			} else {
				m.SubmissionError(in, err)
			}
			return
		}
		var op domain.Operation
		if err = json.Unmarshal(b, &op); err != nil || op.ID != in.OperationID {
			err = errors.New("设备未确认本次发送")
			if arrival != nil {
				arrival.provisional = false
			}
			if sent != nil {
				v.presentedSendError(m, in, err)
			} else {
				m.SubmissionError(in, err)
			}
			return
		}
		m.Accepted(in, op)
		if sent != nil {
			v.acceptHomeSend(m, op)
		}
		if arrival != nil {
			arrival.confirmed = op.State == domain.OperationConfirmed
			if op.State.ReceiptObserved() && !arrival.confirmed {
				arrival.provisional = false
			}
		}
		if sent != nil && v.sent == sent {
			if op.State == "rejected" || op.State == "abandoned" {
				v.sent = nil
			} else {
				sent.session = op.SessionID
			}
		}
	}}) {
		if arrival != nil {
			arrival.provisional = false
		}
		if sent != nil && v.sent == sent {
			v.sent = nil
		}
		m.Reject(in, "操作繁忙，请重试")
	}
}
