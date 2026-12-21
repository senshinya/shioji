//go:build ios || android

package main

import (
	"encoding/json"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/mobileclient"
	"shioji/internal/protocol"
)

type mobileQueueDrag struct {
	key      app.WorkKey
	revision int64
	id       string
}

var mobileQueueRequests = map[app.WorkKey]*mobileRequest{}

func (a *mobileApp) queueRequest(sid string) *mobileRequest {
	key := a.model.WorkKey(sid, "queue-action")
	req := mobileQueueRequests[key]
	if req == nil {
		req = &mobileRequest{}
		mobileQueueRequests[key] = req
	}
	return req
}

func (a *mobileApp) queue(parent *mygo.Window, session domain.Session, editor *mobileDraftEditor, req *mobileRequest, compact bool) {
	a.queueReactive(parent, session, editor, req, func() bool { return compact })
}

func queueDimensions(paused bool, scale float32) (row, header float32) {
	row = max(mobileclient.QueueRowHeight, mobileTapSize())
	header = max(24, captionTextSize*scale+10)
	if paused {
		header = mobileTapSize()
	}
	return
}

func (a *mobileApp) queueReactive(parent *mygo.Window, session domain.Session, editor *mobileDraftEditor, req *mobileRequest, compactFn func() bool) {
	sig := a.signals()
	sid := session.ID
	motion := &editor.queueMotion
	if compactFn == nil {
		compactFn = func() bool { return false }
	}
	currentSession := func() domain.Session {
		if sid != "" && a.model != nil {
			if s := a.sessionByID(sid); s.ID != "" {
				return s
			}
		}
		return session
	}

	editInk := ui.AnimateTo(func() float32 {
		sig.queueRev.Get()
		if a.model.ActiveQueueEdit(sid).ID != "" {
			return .58
		}
		return 1
	}, mobileNonMotion(mobileReplyFade))

	type queueRenderSnap struct {
		session      domain.Session
		workerQueue  domain.QueueState
		q            domain.QueueState
		shown        domain.QueueState
		present      bool
		visible      bool
		compact      bool
		lifting      bool
		arriving     bool
		reduceMotion bool
		rowHeight    float32
		headerHeight float32
		full         float32
	}
	viewportFor := func(rowHeight float32, count int, compact bool) float32 {
		height := mobileclient.QueueViewport(count) / mobileclient.QueueRowHeight * rowHeight
		if compact {
			return min(height, 1.25*rowHeight)
		}
		return height
	}
	computeInitial := func() (queueRenderSnap, float32) {
		c := ui.TryCurrent()
		scale := float32(1)
		reduceMotion := false
		if c != nil {
			scale = ui.Untrack(func() float32 { return c.Preferences().TextScale })
			reduceMotion = ui.Untrack(func() bool { return c.Preferences().ReduceMotion })
		}
		curSession := currentSession()
		compact := ui.Untrack(compactFn)
		workerQueue := a.model.Details[sid].Queue
		if slices.ContainsFunc(workerQueue.Items, domain.IsOrchestrationWakeupQueueItem) {
			workerQueue.Items = slices.DeleteFunc(slices.Clone(workerQueue.Items), domain.IsOrchestrationWakeupQueueItem)
		}
		q := motion.projectQueue(sid, workerQueue)
		present := q.SessionID == sid && len(q.Items) > 0
		if !present {
			return queueRenderSnap{session: curSession, workerQueue: workerQueue}, 0
		}
		motion.display = q
		rowHeight, headerHeight := queueDimensions(q.Paused, scale)
		full := viewportFor(rowHeight, len(q.Items), compact) + headerHeight
		return queueRenderSnap{
			session:      curSession,
			workerQueue:  workerQueue,
			q:            q,
			shown:        q,
			present:      true,
			visible:      true,
			compact:      compact,
			reduceMotion: reduceMotion,
			rowHeight:    rowHeight,
			headerHeight: headerHeight,
			full:         full,
		}, full
	}
	initSnap, initHeight := computeInitial()
	heightAnim := ui.NewAnimated(initHeight, ui.Animation{Duration: mobileReplyFade, Ease: ui.EaseOut})
	snapSig := ui.NewSignalFunc(initSnap, nil)

	// The shared motion revision also drives the transcript and composer.
	// Only the panel and entering slots need the animation clock.
	arrivalNow := ui.NewSignal(time.Time{})
	arrivalEnd := ui.NewSignal(time.Time{})
	motionRev := motion.rev()
	send := &editor.sendScroll
	send.ensureTick()
	// The journal can deliver the sent input after the queue is already
	// empty. Re-evaluate the panel when a queued flight starts or finishes,
	// but keep its rows mounted while only the height changes.
	flight := ui.NewMemo(func() string {
		send.frames.Get()
		if send.queued && send.started && send.progress < 1 {
			return send.operation
		}
		return ""
	})
	type queueWatchKey struct {
		flight      string
		queueRev    uint64
		composerRev uint64
		motionRev   uint64
		arrivalEnd  time.Time
		detailRev   uint64
		devicesRev  uint64
		compact     bool
	}
	ui.WatchFunc(func() queueWatchKey {
		return queueWatchKey{
			flight:      flight.Get(),
			queueRev:    sig.queueRev.Get(),
			composerRev: sig.composerRev.Get(),
			motionRev:   motionRev.Get(),
			arrivalEnd:  arrivalEnd.Get(),
			detailRev:   sig.detailRev.Get(),
			devicesRev:  sig.devicesRev.Get(),
			compact:     compactFn(),
		}
	}, func(wk, _ queueWatchKey) {
		c := ui.TryCurrent()
		scale := float32(1)
		reduceMotion := false
		if c != nil {
			scale = ui.Untrack(func() float32 { return c.Preferences().TextScale })
			reduceMotion = ui.Untrack(func() bool { return c.Preferences().ReduceMotion })
		}
		curSession := currentSession()
		compact := wk.compact

		workerQueue := a.model.Details[sid].Queue
		if slices.ContainsFunc(workerQueue.Items, domain.IsOrchestrationWakeupQueueItem) {
			workerQueue.Items = slices.DeleteFunc(slices.Clone(workerQueue.Items), domain.IsOrchestrationWakeupQueueItem)
		}
		arriving := motion.syncArrivals(a.model, workerQueue)
		q := motion.projectQueue(sid, workerQueue)
		present := q.SessionID == sid && len(q.Items) > 0
		if present {
			motion.display = q
		} else if motion.display.SessionID != sid {
			heightAnim.Jump(0)
			snapSig.Set(queueRenderSnap{session: curSession, workerQueue: workerQueue})
			return
		}

		rowHeight, headerHeight := queueDimensions(motion.display.Paused, scale)
		shown := motion.display
		full := viewportFor(rowHeight, len(shown.Items), compact) + headerHeight
		target := float32(0)
		if present {
			target = viewportFor(rowHeight, len(q.Items), compact) + headerHeight
		}
		arriving = arriving && present
		var remaining float32
		var lifting, departing bool
		if !present {
			remaining, lifting, departing = motion.departure(send, curSession.Status.Active())
		}
		if departing {
			heightAnim.Jump(full * remaining)
			if lifting {
				// This watch is owned by this queue snapshot. A refill or a
				// restored row stops following the old message immediately.
				id := "input:" + shown.Items[0].Input.OperationID
				ui.Watch(func() float32 {
					send.frames.Get()
					if flight := send.motionFor(id); flight != nil {
						return 1 - flight.progress
					}
					return 0
				}, func(left, _ float32) { heightAnim.Jump(full * left) })
			}
		} else if arriving {
			updateHeight := func(now time.Time) bool {
				arrivalNow.Set(now)
				var rowsHeight, headerScale float32
				active := false
				for _, entry := range q.Items {
					p := motion.arrivalForItem(entry).progress(now)
					rowsHeight += rowHeight * p
					headerScale = max(headerScale, p)
					active = active || p < 1
				}
				heightAnim.Jump(min(full-headerHeight, rowsHeight) + headerHeight*headerScale)
				return active
			}
			updateHeight(c.Now())
			// Watch disposes this loop on a new snapshot, including receipts
			// and overlapping arrivals. Their original start times survive.
			ui.OnFrame(func(f ui.Frame) bool {
				if updateHeight(f.Now) {
					return true
				}
				arrivalEnd.Set(f.Now)
				return false
			})
		} else if reduceMotion {
			heightAnim.Jump(target)
		} else {
			heightAnim.Set(target)
		}

		if !present && heightAnim.Peek() <= 0 {
			motion.display = domain.QueueState{}
			snapSig.Set(queueRenderSnap{session: curSession, workerQueue: workerQueue})
			return
		}

		snapSig.Set(queueRenderSnap{
			session:      curSession,
			workerQueue:  workerQueue,
			q:            q,
			shown:        shown,
			present:      present,
			visible:      true,
			compact:      compact,
			lifting:      lifting,
			arriving:     arriving,
			reduceMotion: reduceMotion,
			rowHeight:    rowHeight,
			headerHeight: headerHeight,
			full:         full,
		})
	}, nil)

	type queueOverlaySample struct {
		px      float32
		dismiss bool
	}
	ui.Watch(func() queueOverlaySample {
		snap := snapSig.Get()
		h := heightAnim.Get()
		if !snap.visible {
			return queueOverlaySample{}
		}
		if !snap.present && h <= 0.01 {
			return queueOverlaySample{dismiss: true}
		}
		if !snap.lifting {
			return queueOverlaySample{}
		}
		exposed := min(1, h/max(1, snap.full))
		return queueOverlaySample{px: h + composerPanelGap*exposed}
	}, func(sample, _ queueOverlaySample) {
		if sample.dismiss {
			snap := snapSig.Peek()
			if snap.visible && !snap.present {
				motion.display = domain.QueueState{}
				snapSig.Set(queueRenderSnap{session: snap.session, workerQueue: snap.workerQueue})
			}
		}
		if list := a.history[sid]; list != nil {
			list.SetQueueOverlayRelease(sample.px)
		}
	})

	ui.Dynamic(func() {
		snap := snapSig.Get()
		workerQueue := snap.workerQueue
		a.queueEditRecovery(parent, editor, req, workerQueue)
		if !snap.visible {
			return
		}
		curSession := snap.session
		q := snap.q
		shown := snap.shown
		agentLabels := a.model.QueueAgentLabels(shown)
		present := snap.present
		lifting := snap.lifting
		arriving := snap.arriving
		reduceMotion := snap.reduceMotion
		rowHeight := snap.rowHeight
		headerHeight := snap.headerHeight
		full := snap.full
		viewport := func(count int) float32 { return viewportFor(rowHeight, count, snap.compact) }

		panel := ui.Column().Key("queue:"+sid).Style(
			s.Width(s.Fill),
			s.Background(mobilePalette.panel),
			s.Radius(16),
			s.BorderWidth(1),
			s.BorderColor(mobilePalette.line),
			s.Overflow(s.Clip),
			s.NoShrink(true),
			s.MinHeight(0),
			s.Height(func() s.Length { return s.Px(heightAnim.Get()) }),
			s.Dynamic(func() s.Attr {
				h := heightAnim.Get()
				exposed := min(1, h/max(1, full))
				return s.Margin(0, 0, -composerPanelGap*(1-exposed), 0)
			}),
		).Hidden(func() bool { return !present && heightAnim.Get() <= 0.01 }).IgnoreInput(!present).AccessHidden(!present)

		panel.Children(func() {
			ui.Column().Key("queue-stack").Style(
				s.Opacity(editInk.Get),
				s.Position(s.Absolute),
				s.Left(0),
				s.Right(0),
				s.Top(0),
			).Children(func() {
				available, reserved, _, activeTurn := a.queueAvailability(curSession, req, q)
				ui.Row().Key("queue-header").Style(s.Height(headerHeight), s.NoShrink(true), s.Padding(0, 12, 0, 12), s.Align(s.Center), s.Gap(8)).Children(func() {
					heading := fmt.Sprintf("待发队列 · %d 条", len(shown.Items))
					if shown.Paused {
						heading += " · 已暂停"
					}
					oneLine(heading, captionTextSize, mobilePalette.secondary).Style(s.FontWeight(550), s.Grow(1), s.MinWidth(0))
					if shown.Paused {
						action("恢复", func() {
							a.mutateQueue(parent, curSession, req, "queue.continue", protocol.QueueInput{SessionID: sid, Revision: q.Revision})
						}).KeepFocus().Disabled(!available || reserved)
					}
				})
				ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(mobilePalette.line)).PassThrough(true)
				list := ui.ScrollView().Key("queue-items").Style(s.Width(s.Percent(100)), s.Height(viewport(len(shown.Items))), s.NoShrink(true)).Label("待发消息列表")
				menus := mountQueueMenu(panel, list)
				list.Children(func() {
					for index, entry := range shown.Items {
						index := index
						entry := entry
						input := queueItemMessage(entry.Input)
						title := strings.Join(strings.Fields(sentMessageText(mobileclient.SentMessageRuns(input))), " ")
						if title == "" {
							title = "附件"
						}
						arr := motion.arrivalForItem(entry)
						local := arr != nil && arr.provisional
						newRow := arriving && arr != nil
						slot := ui.Column().Key(entry.ID).Style(s.Height(rowHeight), s.NoShrink(true))
						if lifting {
							slot.Style(s.Invisible(true))
						}
						if newRow {
							slot.Style(s.Overflow(s.Clip), s.Height(func() s.Length {
								return s.Px(rowHeight * arr.progress(arrivalNow.Get()))
							}))
						} else if !arriving && !reduceMotion {
							slot.Style(ui.Animate(&ui.Transition{Position: true, Animation: ui.Animation{Duration: mobileReplyFade, Ease: ui.EaseOut}}))
						}
						slot.Children(func() {
							ui.Row().Key("row-wrap").Style(s.Width(s.Fill), s.Height(rowHeight), s.NoShrink(true), s.Align(s.Center)).Children(func() {
								if index > 0 {
									ui.Box().Style(s.Position(s.Absolute), s.Top(0), s.Left(12), s.Right(12), s.Height(1), s.Background(mobilePalette.line)).PassThrough(true)
								}
								trailing := float32(12)
								if runtime.GOOS == "android" {
									trailing = 4
								}
								item := ui.ButtonBase().Style(s.Grow(1), s.MinWidth(0), s.Height(rowHeight), s.Padding(0, trailing, 0, 12), s.Align(s.Center)).KeepFocus().Label(title).Role(ui.RoleButton).
									Description("长按预览完整消息和操作")
								var editBtn, delBtn ui.Element
								item.Children(func() {
									preview := ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).PassThrough(true)
									if newRow && arr.source.W > 0 && !reduceMotion {
										preview.Style(
											s.Enter(s.Y(12), s.Opacity(0)),
											ui.Animate(&ui.Transition{Position: true, Animation: ui.Animation{Duration: mobileQueueArrivalDuration, Ease: mobileComposerMotionEase}}),
										)
									}
									preview.DrawOver(func(_ *ui.Painter, bounds ui.Rect) {
										if present && !local {
											motion.remember(entry, activeTurn, bounds)
										}
									}).Children(func() {
										if agent := agentLabels[entry.ID]; agent != "" {
											ui.Row().Style(s.Width(s.Fill), s.Align(s.Baseline), s.Gap(6)).Children(func() {
												oneLine(agent, captionTextSize, mobilePalette.secondary).Style(s.MaxWidth(s.Percent(36)), s.Ellipsis("…"))
												ui.Column().Style(s.MinWidth(0), s.Grow(1)).Children(func() { queueMessagePreview(entry.Input) })
											})
										} else {
											queueMessagePreview(entry.Input)
										}
										var firstAttachment string
										attachmentCount := 0
										for _, attachment := range entry.Input.Attachments {
											if !attachment.InlineReference() {
												if firstAttachment == "" {
													firstAttachment = attachment.Name
												}
												attachmentCount++
											}
										}
										if attachmentCount == 1 {
											oneLine(firstAttachment, captionTextSize, mobilePalette.secondary).Style(s.Ellipsis("…"))
										} else if attachmentCount > 1 {
											oneLine(fmt.Sprintf("%s 等 %d 个附件", firstAttachment, attachmentCount), captionTextSize, mobilePalette.secondary).Style(s.Ellipsis("…"))
										}
									})
								})
								if present && !local && available && !entry.State.Reserved() {
									if a.splitRoot().wide && !reserved && len(workerQueue.Items) > 1 {
										target := mobileQueueDrag{key: a.model.WorkKey(sid, "queue-order"), revision: workerQueue.Revision, id: entry.ID}
										mobileOrderGrip("拖动待发消息排序", target)
										mobileOrderDrop(item, target, func(from mobileQueueDrag) {
											a.moveQueuedMessage(parent, curSession, req, from, target)
										})
									}
									if runtime.GOOS == "android" {
										editBtn = iconButton("编辑待发消息", pencilSymbol, 14, func() {
											a.beginQueueEdit(parent, curSession, editor, req, entry.ID)
										}).KeepFocus()
										delBtn = iconButton("删除待发消息", trashSymbol, 14, func() {
											a.mutateQueue(parent, curSession, req, "queue.remove", protocol.QueueInput{SessionID: sid, Revision: q.Revision, ID: entry.ID})
										}).KeepFocus()
									}
								}
								if present && !local {
									key := fmt.Sprintf("queue:%q:%q:%q:%q:%d", a.model.Snapshot.DeviceID, sid, entry.ID, a.model.ConnectionEpoch, q.Revision)
									menu := a.queueContextTarget(parent, curSession, editor, req, q, index, input)
									menus.rows = append(menus.rows, queueMenuRow{item: item, slot: slot, edit: editBtn, remove: delBtn, key: key, target: menu})
								}
							})
						})
					}
				})
			})
		})
		if req.err != "" {
			label(req.err, captionTextSize, mobilePalette.warning).Key("queue-error").Role(ui.RoleStatus).Style(mobileLiftFadeStyle(160*time.Millisecond, 4))
		}
	})
}

func (a *mobileApp) moveQueuedMessage(parent *mygo.Window, session domain.Session, req *mobileRequest, from, to mobileQueueDrag) {
	q := a.model.Details[session.ID].Queue
	available, reserved, _, _ := a.queueAvailability(a.sessionByID(session.ID), req, q)
	if !available || reserved || from.key != to.key || to.key != a.model.WorkKey(session.ID, "queue-order") ||
		from.revision != to.revision || to.revision != q.Revision {
		return
	}
	ids := make([]string, 0, len(q.Items))
	for _, item := range q.Items {
		ids = append(ids, item.ID)
	}
	moved := moveMobileRow(ids, from.id, to.id)
	if moved == nil {
		return
	}
	in := protocol.QueueInput{SessionID: session.ID, Revision: q.Revision, ID: from.id}
	if next := slices.Index(moved, from.id) + 1; next < len(moved) {
		in.BeforeID = moved[next]
	}
	a.mutateQueue(parent, session, req, "queue.reorder", in)
}

func queueItemMessage(input domain.Submission) domain.Item {
	return domain.Item{Kind: "user", Text: input.Text, Attachments: input.Attachments, Skills: input.Skills, ReferencePositions: input.ReferencePositions}
}

func (a *mobileApp) queueAvailability(session domain.Session, req *mobileRequest, q domain.QueueState) (available, reserved, canSend bool, turn string) {
	m, sid := a.model, session.ID
	available = m.Connected && !req.busy && !a.queueSavePending(sid) && m.ActiveQueueEdit(sid).ID == "" && !a.sessionStop(session).pending()
	reserved = slices.ContainsFunc(q.Items, func(item domain.QueueItem) bool { return item.State.Reserved() })
	if !available || m.HasPendingInputForSession(sid) || session.ContextChanged || session.ExecutionGuard != "" {
		return
	}
	for _, request := range m.Snapshot.PendingRequests {
		if request.SessionID == sid && pendingRequest(request) {
			return
		}
	}
	if session.Status.Active() {
		turn = m.ActiveTurnForSession(sid)
		canSend = turn != "" && m.LiveSessionReadiness(session).Capabilities.Steer
	} else {
		canSend = session.Status.CanSubmit()
	}
	return
}

func (a *mobileApp) queueContextTarget(parent *mygo.Window, source domain.Session, editor *mobileDraftEditor,
	req *mobileRequest, q domain.QueueState, index int, message domain.Item) contextMenuTarget {
	entry := q.Items[index]
	preview := &contextMenuMessage{Text: sentMessageText(mobileclient.SentMessageRuns(message))}
	for _, attachment := range message.Attachments {
		if !attachment.InlineReference() {
			preview.Attachments = append(preview.Attachments, attachment.Name)
		}
	}
	target := contextMenuTarget{message: preview}
	available, reserved, canSend, turn := a.queueAvailability(source, req, q)
	if !available || entry.State.Reserved() {
		return target
	}

	m, epoch := a.model, a.model.ConnectionEpoch
	add := func(id, title, symbol string, destructive bool, run func()) {
		target.commands = append(target.commands, contextMenuCommand{
			ID: id, Title: title, Symbol: symbol, Destructive: destructive,
			run: func() {
				if a.model != m || m.ConnectionEpoch != epoch || !a.visibleLinkSource(parent, source) {
					return
				}
				latest := m.Details[source.ID].Queue
				if latest.Revision != q.Revision {
					req.err = "待发队列已更新，请重试"
					a.bump(a.signals().queueRev)
					return
				}
				available, reserved, canSend, currentTurn := a.queueAvailability(a.sessionByID(source.ID), req, latest)
				if !available || !editableQueueItem(latest, entry.ID) ||
					id == "send" && (!canSend || currentTurn != turn) ||
					(id == "up" || id == "down") && reserved {
					return
				}
				run()
			},
		})
	}
	in := protocol.QueueInput{SessionID: source.ID, Revision: q.Revision, ID: entry.ID}
	if canSend && (turn == "" || m.CanSteerQueued(source.ID, entry.Input)) {
		add("send", "立即发送", "arrow.up.circle", false, func() {
			motion := &editor.queueMotion
			presentation := motion.beginManual(entry, q.Revision, turn, m.ConversationGeneration(), &editor.sendScroll)
			send := in
			send.TurnID = turn
			a.mutateQueue(parent, source, req, "queue.send", send, func() {
				if motion.manual == presentation && presentation != nil {
					motion.manual = nil
					if motion.consumed == entry.Input.OperationID {
						motion.consumed = ""
					}
					if editor.sendScroll.operation == entry.Input.OperationID {
						editor.sendScroll.finishCurrent()
					}
				}
			})
		})
	}
	add("edit", "编辑", "pencil", false, func() { a.beginQueueEdit(parent, source, editor, req, entry.ID) })
	if !reserved && index > 0 {
		add("up", "上移", "arrow.up", false, func() {
			move := in
			move.BeforeID = q.Items[index-1].ID
			a.mutateQueue(parent, source, req, "queue.reorder", move)
		})
	}
	if !reserved && index+1 < len(q.Items) {
		add("down", "下移", "arrow.down", false, func() {
			move := in
			if index+2 < len(q.Items) {
				move.BeforeID = q.Items[index+2].ID
			}
			a.mutateQueue(parent, source, req, "queue.reorder", move)
		})
	}
	add("remove", "删除", "trash", true, func() { a.mutateQueue(parent, source, req, "queue.remove", in) })
	return target
}

func editableQueueItem(q domain.QueueState, id string) bool {
	return slices.ContainsFunc(q.Items, func(item domain.QueueItem) bool {
		return item.ID == id && !item.State.Reserved()
	})
}

func (a *mobileApp) queueSavePending(sid string) bool {
	_, saving := a.queueSaves[a.model.WorkKey(sid, "queue-edit")]
	return saving
}

func (a *mobileApp) queueEditRecovery(parent *mygo.Window, editor *mobileDraftEditor, req *mobileRequest, q domain.QueueState) {
	m, sid := a.model, editor.target.session
	edit := m.QueueEdits[sid]
	if edit.Submitted == nil {
		if edit.ID != "" && !editableQueueItem(q, edit.ID) {
			mobileInlinePanel().Key("queue-edit-conflict").Style(s.Padding(2, panelInset), s.NoShrink(true)).Children(func() {
				ui.Row().Style(s.MinHeight(mobileTapSize()), s.Align(s.Center), s.Wrap(true), s.Gap(6)).Children(func() {
					label("待发消息已发送或变更，当前不可保存修改", captionTextSize, mobilePalette.warning).Style(s.Grow(1), s.MinWidth(0)).Role(ui.RoleStatus)
					if draft := strings.TrimSpace(editor.VisibleText(m, editor.target.key)); draft != "" {
						action("复制内容", func() {
							copyTextWithFeedback("copy-queue-edit", draft, "已复制修改内容")
						}).Key("copy-queue-edit").Style(s.Padding(0, 4, 0, 4)).KeepFocus()
					}
					action("放弃编辑", func() {
						m.CancelQueueEdit(sid)
						a.save()
						a.refresh()
					}).Key("discard-queue-edit").Style(s.Padding(0, 4, 0, 4)).KeepFocus()
				})
			})
		}
		return
	}
	if a.queueSavePending(sid) {
		label("正在保存待发消息…", captionTextSize, mobilePalette.secondary).Role(ui.RoleStatus)
		return
	}
	canResume := func() bool {
		return !req.busy && !a.queueSavePending(sid) && !editor.pending() &&
			!m.HasPendingInputForSession(sid) && m.HistoryEdits[sid].ItemID == ""
	}
	action("恢复待发编辑", func() {
		if !editor.current(a, parent) || !canResume() || m.QueueEdits[sid].Token != edit.Token {
			return
		}
		editor.Publish(m, editor.target.key)
		req.err = ""
		revision := edit.Revision
		latest := m.Details[sid].Queue
		if m.Connected && latest.SessionID == sid && editableQueueItem(latest, edit.ID) {
			revision = max(revision, latest.Revision)
		}
		m.ResumeQueueEdit(sid, revision)
		a.save()
		a.bump(a.signals().queueRev, a.signals().composerRev)
	}).Key("resume-queue-edit").Style(s.AlignSelf(s.Start), s.Padding(0, 2, 0, 2)).KeepFocus().Disabled(!canResume())
}

func (a *mobileApp) reconcileQueueEdits() {
	m := a.model
	if !m.Connected || m.ConnectionEpoch == "" {
		return
	}
	for sid, edit := range m.QueueEdits {
		q := m.Details[sid].Queue
		if q.SessionID == sid && mobileclient.QueueEditRecorded(q, edit) {
			delete(m.QueueEdits, sid)
		}
	}
}

func (a *mobileApp) beginQueueEdit(parent *mygo.Window, session domain.Session, editor *mobileDraftEditor, req *mobileRequest, id string) {
	if !editor.current(a, parent) || editor.pending() || req.busy || !a.model.Connected {
		return
	}
	m := a.model
	editor.Publish(m, editor.target.key)
	req.err = ""
	if err := m.EditQueuedInSession(session.ID, id); err != nil {
		req.err = err.Error()
	}
	a.save()
	a.bump(a.signals().queueRev, a.signals().composerRev)
}

func (a *mobileApp) mutateQueue(parent *mygo.Window, session domain.Session, req *mobileRequest, method string, in protocol.QueueInput, onFail ...func()) {
	if !a.visibleLinkSource(parent, session) {
		return
	}
	if a.previewConversationMotion == "motion-queue" && method == "queue.send" {
		req.busy = true
		time.AfterFunc(3*time.Second, func() {
			mygo.RunOnMain(func() {
				req.busy = false
				if a.pageCurrent(parent) {
					a.previewDispatchMotion(in.SessionID, in.ID, in.TurnID)
				}
			})
		})
		a.refresh()
		return
	}
	rollback := func() {
		for _, fn := range onFail {
			if fn != nil {
				fn()
			}
		}
	}
	decode := decodePage(func(q domain.QueueState) error {
		if q.SessionID != in.SessionID || q.Revision < in.Revision {
			return fmt.Errorf("设备返回的队列状态与操作不一致")
		}
		a.model.SetQueue(q)
		return nil
	})
	a.runPageJobResult(nil, parent, req, method, in, nil, func(data json.RawMessage, err error) error {
		if err == nil {
			err = decode(data)
		}
		if err != nil {
			rollback()
		}
		a.bump(a.signals().queueRev)
		return err
	})
	a.bump(a.signals().queueRev)
}

func (a *mobileApp) saveQueueEdit(parent *mygo.Window, session domain.Session, editor *mobileDraftEditor, req *mobileRequest) {
	owner := a.controller
	if owner == nil || !editor.current(a, parent) || editor.pending() || req.busy || !a.model.Connected ||
		!a.visibleLinkSource(parent, session) {
		return
	}
	m, sid := a.model, session.ID
	editor.Publish(m, editor.target.key)
	in, err := m.QueueEditInput(sid)
	if err != nil {
		req.err = err.Error()
		a.bump(a.signals().queueRev)
		return
	}
	edit := m.ActiveQueueEdit(sid)
	if !editableQueueItem(m.Details[sid].Queue, edit.ID) {
		return
	}
	key := m.WorkKey(sid, "queue-edit")
	if a.queueSavePending(sid) {
		return
	}
	m.SuspendQueueEdit(sid)
	if err := a.save(); err != nil {
		m.ResumeQueueEdit(sid, edit.Revision)
		req.err = err.Error()
		a.bump(a.signals().queueRev)
		return
	}
	var prepare func() error
	if a.stateWriter != nil {
		prepare = a.stateWriter.FlushLatest
	}
	if a.queueSaves == nil {
		a.queueSaves = make(map[app.WorkKey]string)
	}
	a.queueSaves[key] = edit.Token
	req.err = ""
	// Settle the owning model even if the conversation page was closed.
	finish := func(current *app.Model, body json.RawMessage, err error) {
		token, saving := a.queueSaves[key]
		if current != m || a.model != m || a.controller != owner || !saving || token != edit.Token {
			return
		}
		delete(a.queueSaves, key)
		if err == nil {
			var q domain.QueueState
			err = json.Unmarshal(body, &q)
			if err == nil {
				if q.SessionID != sid || q.Revision <= in.Revision {
					err = fmt.Errorf("设备返回的队列状态与操作不一致")
				} else {
					m.SetQueue(q)
				}
			}
		}
		if saved := m.QueueEdits[sid]; saved.Token == edit.Token && saved.Submitted != nil {
			if err == nil || mobileclient.QueueEditRecorded(m.Details[sid].Queue, saved) {
				delete(m.QueueEdits, sid)
			} else {
				req.err = mobileclient.RedactOperationDiagnostics(err.Error())
			}
		}
		a.bump(a.signals().queueRev, a.signals().composerRev)
	}
	if !owner.Do(app.Job{Method: "queue.edit", Input: in, Prepare: prepare, ConnectionEpoch: m.ConnectionEpoch, Apply: finish}) {
		finish(m, nil, &protocol.RemoteError{Code: "notSent", Message: "请求繁忙，请稍后重试"})
	}
	a.refresh()
}
