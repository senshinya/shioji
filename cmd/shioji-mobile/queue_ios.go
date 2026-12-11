package main

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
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

func (a *mobileApp) queueRequest(c *ui.Context, sid string) *mobileRequest {
	return ui.Local(c.Root(), a.model.WorkKey(sid, "queue-action"), func() mobileRequest { return mobileRequest{} })
}

func (a *mobileApp) queue(c *ui.Context, parent *mygo.Window, session domain.Session, editor *mobileDraftEditor, req *mobileRequest, compact bool) {
	p := palette(c)
	sid := session.ID
	workerQueue := a.model.Details[sid].Queue
	if slices.ContainsFunc(workerQueue.Items, domain.IsOrchestrationWakeupQueueItem) {
		workerQueue.Items = slices.DeleteFunc(slices.Clone(workerQueue.Items), domain.IsOrchestrationWakeupQueueItem)
	}
	motion := &editor.queueMotion
	a.queueEditRecovery(c, parent, editor, req, workerQueue)
	arriving := motion.syncArrivals(c, a.model, workerQueue)
	q := motion.projectQueue(sid, workerQueue)
	panel := ui.Column(c.Key("queue:"+sid)).Background(p.panel).Radius(16).Border(1, p.line).Clip().Shrink(0)
	present := q.SessionID == sid && len(q.Items) > 0
	if present {
		motion.display = q
	} else if motion.display.SessionID != sid {
		// Keep the layout channel mounted at zero before the first queued input.
		panel.Jump("queue-height", 0)
		panel.Hidden(true)
		return
	}

	rowHeight := max(mobileclient.QueueRowHeight, mobileTapSize(c))
	viewport := func(count int) float32 {
		height := mobileclient.QueueViewport(count) / mobileclient.QueueRowHeight * rowHeight
		if compact {
			return min(height, 1.25*rowHeight)
		}
		return height
	}
	headerHeight := max(float32(24), captionTextSize*c.Preferences().TextScale+10)
	if motion.display.Paused {
		headerHeight = mobileTapSize(c)
	}
	shown := motion.display
	full := viewport(len(shown.Items)) + headerHeight
	target := float32(0)
	if present {
		target = viewport(len(q.Items)) + headerHeight
	}
	arriving = arriving && present
	height := float32(0)
	var remaining float32
	var lifting, departing bool
	if !present {
		remaining, lifting, departing = motion.departure(c, &editor.sendScroll, session.Status.Active())
	}
	if departing {
		height = panel.Jump("queue-height", full*remaining)
	} else if arriving {
		var rowsHeight float32
		maxP := float32(0)
		arrivingCount := 0
		for _, entry := range q.Items {
			p := float32(1)
			if arr := motion.arrivalForItem(entry); arr != nil {
				p = arr.progress(c)
				if p < 1 {
					arrivingCount++
				}
				if p > maxP {
					maxP = p
				}
			}
			rowsHeight += rowHeight * p
		}
		headerScale := float32(1)
		if len(q.Items) == arrivingCount {
			headerScale = maxP
		}
		desired := min(viewport(len(q.Items)), rowsHeight) + headerHeight*headerScale
		height = panel.Jump("queue-height", desired)
	} else if c.Preferences().ReduceMotion {
		height = panel.Jump("queue-height", target)
	} else {
		height = panel.AnimateTo("queue-height", target, ui.Animation{Duration: mobileReplyFade, Ease: ui.EaseOut})
	}
	if !present && height <= 0 {
		motion.display = domain.QueueState{}
		panel.Hidden(true)
		return
	}
	exposed := min(1, height/max(1, full))
	if lifting {
		if list := a.history[sid]; list != nil {
			// The panel's negative margin cancels the unoccupied share of its gap.
			list.EndOverlayRelease += height + composerPanelGap*exposed
		}
	}
	panel.Height(height).MinHeight(0).Margin(0, 0, -composerPanelGap*(1-exposed)).
		IgnoreInput(!present).AccessHidden(!present)
	editing := a.model.ActiveQueueEdit(sid).ID != ""
	ink := panel.AnimateTo("queue-edit-content", map[bool]float32{true: .58, false: 1}[editing],
		ui.Animation{Duration: mobileReplyFade, Ease: ui.EaseOut})
	panel.Children(func() {
		ui.Column(c.Key("queue-stack")).Opacity(ink).Absolute().Left(0).Right(0).Top(0).Children(func() {
			available, reserved, _, activeTurn := a.queueAvailability(session, req, q)
			ui.Row(c.Key("queue-header")).Height(headerHeight).Shrink(0).PaddingX(12).AlignItems(ui.Center).Gap(8).Children(func() {
				heading := fmt.Sprintf("待发队列 · %d 条", len(shown.Items))
				if shown.Paused {
					heading += " · 已暂停"
				}
				oneLine(c, heading, captionTextSize, p.secondary).FontWeight(550).Grow(1).MinWidth(0)
				if shown.Paused {
					action(c, "恢复", func() {
						a.mutateQueue(parent, session, req, "queue.continue", protocol.QueueInput{SessionID: sid, Revision: q.Revision})
					}).KeepFocus().Disabled(!available || reserved)
				}
			})
			ui.Box(c).FillWidth().Height(1).Background(p.line).PassThrough()
			list := ui.Scroll(c.Key("queue-items")).WidthPercent(100).Height(viewport(len(shown.Items))).Shrink(0).
				Clip().Label("待发消息列表")
			list.Children(func() {
				for index, entry := range shown.Items {
					row := c.Key(entry.ID)
					input := queueItemMessage(entry.Input)
					title := strings.Join(strings.Fields(sentMessageText(mobileclient.SentMessageRuns(input))), " ")
					if title == "" {
						title = "附件"
					}
					slotHeight := rowHeight
					arr := motion.arrivalForItem(entry)
					local := arr != nil && arr.provisional
					newRow := arriving && arr != nil
					if newRow {
						slotHeight *= arr.progress(c)
					}
					slot := ui.Column(row).Height(slotHeight).Shrink(0)
					if lifting {
						slot.Invisible()
					}
					if newRow {
						slot.Clip()
					} else if !arriving && !c.Preferences().ReduceMotion {
						slot.Transition(ui.ElementTransition{Position: true, Duration: mobileReplyFade, Ease: ui.EaseOut})
					}
					slot.Children(func() {
						ui.Row(row.Key("row-wrap")).FillWidth().Height(rowHeight).Shrink(0).AlignItems(ui.Center).Children(func() {
							if index > 0 {
								ui.Box(row).Absolute().Top(0).Left(12).Right(12).Height(1).Background(p.line).PassThrough()
							}
							item := ui.ButtonBase(row).Grow(1).MinWidth(0).Height(rowHeight).
								Padding(0, 4, 0, 12).AlignItems(ui.Center).KeepFocus().Label(title).Role(ui.RoleButton).
								Description("长按预览完整消息和操作")
							if present && !local {
								key := fmt.Sprintf("queue:%q:%q:%q:%q:%d", a.model.Snapshot.DeviceID, sid, entry.ID, a.model.ConnectionEpoch, q.Revision)
								menu := a.queueContextTarget(parent, session, editor, req, q, index, input)
								queueContextMenuFrame(c).add(item, key, menu, panel, list, slot)
							}
							item.Children(func() {
								preview := ui.Column(row).Grow(1).MinWidth(0).Gap(2).PassThrough()
								if newRow && arr.source.W > 0 && !c.Preferences().ReduceMotion {
									preview.Transition(ui.ElementTransition{From: &arr.source, Duration: mobileQueueArrivalDuration,
										Ease: mobileComposerMotionEase, Position: true, Lift: true})
								}
								preview.DrawOver(func(_ *ui.Painter, bounds ui.Rect) {
									if present && !local {
										motion.remember(entry, activeTurn, bounds)
									}
								}).Children(func() {
									queueMessagePreview(row, entry.Input)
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
										oneLine(row, firstAttachment, captionTextSize, p.secondary).Ellipsis("…")
									} else if attachmentCount > 1 {
										oneLine(row, fmt.Sprintf("%s 等 %d 个附件", firstAttachment, attachmentCount), captionTextSize, p.secondary).Ellipsis("…")
									}
								})
							})
							if present && !local && available && !entry.State.Reserved() {
								if a.splitRoot().wide && !reserved && len(workerQueue.Items) > 1 {
									target := mobileQueueDrag{key: a.model.WorkKey(sid, "queue-order"), revision: workerQueue.Revision, id: entry.ID}
									mobileOrderGrip(row.Key("reorder"), "拖动待发消息排序", target)
									mobileOrderDrop(row, item, target, func(from mobileQueueDrag) {
										a.moveQueuedMessage(parent, session, req, from, target)
									})
								}
								editBtn := iconButton(row.Key("quick-edit"), "编辑待发消息", pencilSymbol, 14, func() {
									a.beginQueueEdit(parent, session, editor, req, entry.ID)
								}).KeepFocus()
								delBtn := iconButton(row.Key("quick-delete"), "删除待发消息", trashSymbol, 14, func() {
									a.mutateQueue(parent, session, req, "queue.remove", protocol.QueueInput{SessionID: sid, Revision: q.Revision, ID: entry.ID})
								}).KeepFocus()
								queueContextMenuFrame(c).exclude(editBtn)
								queueContextMenuFrame(c).exclude(delBtn)
							}
						})
					})
				}
			})
		})
	})
	if req.err != "" {
		label(c.Key("queue-error"), req.err, captionTextSize, p.warning).Role(ui.RoleStatus).Transition(mobileLiftFade(c, 160*time.Millisecond, 4))
	}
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
		canSend = turn != "" && m.SessionReadiness(session).Capabilities.Steer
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
					parent.Invalidate()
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
	if canSend {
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

func (a *mobileApp) queueEditRecovery(c *ui.Context, parent *mygo.Window, editor *mobileDraftEditor, req *mobileRequest, q domain.QueueState) {
	m, sid := a.model, editor.target.session
	edit := m.QueueEdits[sid]
	if edit.Submitted == nil {
		if edit.ID != "" && !editableQueueItem(q, edit.ID) {
			mobileInlinePanel(c.Key("queue-edit-stale")).Padding(2, panelInset).Shrink(0).Children(func() {
				ui.Row(c).MinHeight(mobileTapSize(c)).AlignItems(ui.Center).Wrap().Gap(6).Children(func() {
					label(c, "待发消息已发送或变更，当前不可保存修改", captionTextSize, palette(c).warning).Grow(1).MinWidth(0).Role(ui.RoleStatus)
					if draft := strings.TrimSpace(editor.VisibleText(m, editor.target.key)); draft != "" {
						action(c.Key("copy-queue-edit"), "复制内容", func() {
							copyTextWithFeedback(c, "copy-queue-edit", draft, "已复制修改内容")
						}).PaddingX(4).KeepFocus()
					}
					action(c.Key("discard-queue-edit"), "放弃编辑", func() {
						m.CancelQueueEdit(sid)
						a.save()
						a.refresh()
					}).PaddingX(4).KeepFocus()
				})
			})
		}
		return
	}
	if a.queueSavePending(sid) {
		label(c, "正在保存待发消息…", captionTextSize, palette(c).secondary).Role(ui.RoleStatus)
		return
	}
	canResume := func() bool {
		return !req.busy && !a.queueSavePending(sid) && !editor.pending() &&
			!m.HasPendingInputForSession(sid) && m.HistoryEdits[sid].ItemID == ""
	}
	action(c.Key("resume-queue-edit"), "恢复待发编辑", func() {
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
	}).AlignSelf(ui.Start).PaddingX(2).KeepFocus().Disabled(!canResume())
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
	parent.Invalidate()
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
		return err
	})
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
	}
	if !owner.Do(app.Job{Method: "queue.edit", Input: in, Prepare: prepare, ConnectionEpoch: m.ConnectionEpoch, Apply: finish}) {
		finish(m, nil, &protocol.RemoteError{Code: "notSent", Message: "请求繁忙，请稍后重试"})
	}
	a.refresh()
}
