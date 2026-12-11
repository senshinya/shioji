package main

import (
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/richtext"

	"shioji/internal/app"
	"shioji/internal/conversationui"
	"shioji/internal/domain"
	"shioji/internal/mobileclient"
)

func (a *mobileApp) homeView(c *ui.Context) {
	p := palette(c)
	bg := p.canvas
	if a.wide {
		bg = p.panel
	}
	root := c.Root().Background(bg)
	if a.wide {
		root.BorderEndWidth(1).BorderColor(p.line)
	}
	target := float32(0)
	if a.searching {
		target = 1
		a.inlineSearch.update(c, a, a.home)
	}
	progress := root.AnimateTo("session-search", target, ui.Animation{Duration: 230 * time.Millisecond, Ease: ui.EaseOut})
	// Both panes share the root content area, including the native safe-area insets.
	ui.Column(c.Key("home-panes")).Fill().Children(func() {
		ui.Column(c.Key("session-browser")).Fill().Opacity(1 - progress).
			IgnoreInput(a.searching).AccessHidden(a.searching).Children(func() {
			a.sessionList(c)
			if a.wide {
				a.homeComposeBounds = ui.Rect{}
				a.padSidebarBar(c)
			} else if !a.prominentCompose {
				noDevice := !a.hasSavedDevices() && !a.preview
				size := mobileTapSize(c)
				button := iconButton(c.Key("home-compose"), "新建会话", composeSymbol, toolbarIconSize, func() {
					if noDevice {
						a.openPair(a.home, mobileclient.Endpoint{})
						return
					}
					a.openDraft(a.home)
				}).Disabled(noDevice)
				fab := floatingSurface(c, button.Size(size, size).Absolute().Right(16).Bottom(12), size/2)
				fab.DrawOver(func(_ *ui.Painter, bounds ui.Rect) { a.homeComposeBounds = bounds })
			} else {
				a.homeComposeBounds = ui.Rect{}
			}
		})
		if a.searching || progress > 0 {
			ui.Column(c.Key("session-search-pane")).Absolute().Top(mobileHeaderSize(c) + 6).Left(0).Right(0).Bottom(0).
				Opacity(progress).IgnoreInput(!a.searching).AccessHidden(!a.searching).Children(func() {
				a.sessionSearchResults(c)
			})
		}
	})
}

func (a *mobileApp) detailView(c *ui.Context) {
	if a.wide {
		a.padDetailView(c)
		return
	}
	left := a.focusDevice()
	a.detailQueueMenu.drawQueues(c, left, a.detail)
	p := palette(c)
	if a.wide && a.openingConversation(c, true) {
		return
	}
	findShortcut := a.takeFindShortcut(a.detail)
	if a.wide && left.model.SessionID != "" {
		a.ipadEmptyShownSidebar = false
		c.Root().Background(p.canvas)
		width, _ := c.Size()
		inspectorWidth := min(315, width*.42)
		current := left.currentSplitReview()
		showLeft := !current.right
		hasParallel := a.parallelDevice != nil || left.parallel != "" && left.parallel != left.model.SessionID
		showRight := hasParallel && (current.state == nil || current.right)
		if findShortcut {
			if showRight && (!showLeft || a.parallelFindHandle.FocusWithin(c)) {
				if pane := a.parallelDevice; pane != nil {
					pane.openConversationFind(a.detail, pane.session(), true)
				} else {
					left.openConversationFind(a.detail, left.sessionByID(left.parallel), true)
				}
			} else if showLeft {
				left.openConversationFind(a.detail, left.session(), false)
			}
		}
		ui.Row(c).Fill().Background(p.canvas).Children(func() {
			splitColumn(c.Key("primary-transcript"), showLeft, func() {
				left.conversation(c, a.detail, true)
			})
			if hasParallel {
				splitColumn(c.Key("parallel-transcript"), showRight, func() { left.parallelContent(c) })
			}
			target := float32(0)
			if current.state != nil {
				target = inspectorWidth
			}
			panel := ui.Column(c).Clip().Shrink(0).HeightPercent(100).BorderWidth(0, 0, 0, 1).BorderColor(p.line)
			reduced := c.Preferences().ReduceMotion
			var width float32
			if reduced {
				width = target
				panel.Jump("changes-panel-width", target)
			} else {
				width = panel.AnimateTo("changes-panel-width", target, ui.Animation{Spring: ui.SpringOptions{Duration: 360 * time.Millisecond}})
			}
			panel.Width(width)
			visible := ui.Local(panel, "changes-panel", func() splitReview { return splitReview{} })
			if current.state != nil {
				*visible = current
			}
			if shown := *visible; width > 0 && shown.state != nil {
				if !reduced && inspectorWidth > 0 && width < inspectorWidth {
					t := min(1, max(0, width/inspectorWidth))
					panel.Opacity(t * t * (3 - 2*t))
				}
				panel.Disabled(target == 0).Children(func() {
					ui.Column(c).Width(inspectorWidth).HeightPercent(100).Children(func() {
						shown.owner.reviewContent(c, shown.state, func() {
							if shown.owner.review == shown.state {
								shown.owner.replaceReview(nil)
								a.refresh()
							}
						})
					})
				})
			} else {
				*visible = splitReview{}
			}
		})
		return
	}
	if a.wide && !a.ipadEmptyShownSidebar {
		a.ipadEmptyShownSidebar = true
		a.callUIKit("showSidebar", nil, nil)
	}
	ui.Column(c).Fill().Background(p.canvas).Children(func() {
		if a.wide {
			ui.Row(c).MinHeight(mobileHeaderSize(c)).PaddingX(16).AlignItems(ui.Center).Children(func() {
				mobileHeaderButton(c, "显示侧栏", panelSymbol, func() { a.callUIKit("toggleSidebar", nil, nil) })
			})
		}
		ui.Column(c).Grow(1).FillWidth().AlignItems(ui.Center).Justify(ui.Center).Gap(10).Children(func() {
			label(c, "选择会话", 16, p.secondary)
		})
	})
}

func splitColumn(c *ui.Context, visible bool, render func()) {
	pane := ui.Column(c).Basis(0).MinWidth(0).HeightPercent(100).Clip()
	target := float32(0)
	if visible {
		target = 1
	}
	var weight float32
	if c.Preferences().ReduceMotion {
		weight = target
		pane.Jump("pane-width", target)
		pane.Grow(weight)
	} else {
		weight = pane.AnimateTo("pane-width", target, mobileLayoutMotion)
		pane.Grow(weight).Transition(ui.ElementTransition{Duration: 200 * time.Millisecond, Ease: ui.EaseOut,
			Colors: true, Exit: &ui.Motion{Collapse: true, Opacity: 1}})
	}
	if weight > 0 {
		pane.Disabled(!visible).Children(render)
	}
}

func (a *mobileApp) conversation(c *ui.Context, parent *mygo.Window, split bool) {
	c.Root().Background(palette(c).canvas)
	if a.openingConversation(c, split) {
		return
	}
	p := palette(c)
	s := a.session()
	if !split && a.takeFindShortcut(parent) {
		a.openConversationFind(parent, s, false)
	}
	detail := a.model.Details[s.ID]
	initial := a.initialSubmissionDetail(parent, c.Now(), s, &detail)
	// The iPad form retains its transcript while UIKit dismisses it. The
	// accepted session may already render underneath, but becomes accessible
	// only when the form has gone away.
	coveredByDraft := parent != nil && parent == a.detail && a.draftPage != nil &&
		s.ID != "" && s.ID == a.promotedDraftSession
	ui.Column(c).Fill().Background(p.canvas).AccessHidden(coveredByDraft).Children(func() {
		if split {
			a.conversationHeader(c, s.Title, a.conversationHeaderScope(s),
				func() { a.openDevice(parent) }, func() { a.openActivity(parent, s.ID) })
		}
		find := a.resolveConversationFind(c, parent, s, detail, false, func(mods ui.Modifiers, key ui.Key) bool {
			rightVisible := split && a.review == nil && (a.parallelDevice != nil || a.parallel != "")
			return (!rightVisible || !a.parallelFindHandle.FocusWithin(c)) && c.Shortcut(mods, key)
		})
		var draft *mobileDraftEditor
		if (initial.caption == "" || s.ID != "") && find == nil && !s.Archived && !a.workspace(s.WorkspaceID).Archived {
			draft = a.bindDraftEditor(c, a.draftTarget())
		}
		ui.Box(c.Key("conversation-stage")).FillWidth().Grow(1).MinHeight(0).Children(func() {
			a.conversationBody(c, parent, s, detail, find, draft, false, initial)
			a.conversationTopOverlay(c, parent, s, detail, find, false, true, true)
			if release := a.previewReleaseReceipt; a.preview && release != nil {
				action(c.Key("preview-release-receipt"), "确认测试回执", release).
					Absolute().Top(2).Right(16).ZIndex(3).KeepFocus().Background(p.panel)
			}
		})
	})
}

func (a *mobileApp) conversationHeader(c *ui.Context, title, scope string, device, activity func()) {
	p := palette(c)
	root := a.splitRoot()
	inspectorOpen := root.padInspectorOpen || a.currentSplitReview().state != nil
	padTopBar(c, "conversation-header", func() {
		mobileHeaderButton(c, "切换侧栏", panelSymbol, func() { a.callUIKit("toggleSidebar", nil, nil) })
		ui.Row(c).Grow(1).MinWidth(0).AlignItems(ui.Center).Gap(8).Children(func() {
			oneLine(c.Key("conversation-title"), title, conversationTitle, p.ink).FontWeight(650).Grow(1).Shrink(1).
				ContentTransition(ui.ContentTransition{Animation: &mobileTitleMotion})
			if scope == "" {
				return
			}
			var row ui.Element
			if device != nil {
				row = ui.ButtonBase(c.Key("conversation-scope")).MinHeight(mobileTapSize(c)).
					Role(ui.RoleButton).Label("打开设备详情").Value(scope).OnClick(device)
			} else {
				row = ui.Row(c.Key("conversation-scope"))
			}
			row.MinWidth(0).MaxWidthPercent(48).AlignItems(ui.Center).Justify(ui.End).Shrink(1).Children(func() {
				ui.Row(c).MinWidth(0).AlignItems(ui.Baseline).Gap(4).PassThrough().Children(func() {
					_, glyph := mobileDeviceIcon(a.splitRoot().savedDevice(a.endpoint.DeviceID).Icon)
					transcriptSymbol(c, glyph, scope, mobileStatusFont(c, captionTextSize), 11, p.secondary)
					oneLine(c, scope, captionTextSize, p.secondary).Shrink(1)
				})
			})
		})
		if activity != nil {
			sid := a.model.SessionID
			activeWorks, pendingCount := a.sessionActivityCounts(sid)
			inspSlot := ui.Box(c.Key("inspector-toggle-slot")).Shrink(0)
			inspSlot.Children(func() {
				btn := mobileHeaderButton(c.Key("inspector-toggle"), "切换检查器", filesSymbol, func() { root.togglePadInspector() }).
					AccessSelected(inspectorOpen)
				if inspectorOpen {
					btn.Background(p.selected)
				}
				if pendingCount > 0 || activeWorks > 0 {
					dotColor := p.active
					if pendingCount > 0 {
						dotColor = p.warning
					}
					ui.Box(c.Key("inspector-badge")).Absolute().Top(6).Right(6).Size(8, 8).Radius(4).Background(dotColor).PassThrough()
				}
			})
			mobileHeaderButton(c.Key("activity-more"), "会话活动", moreSymbol, activity)
		}
	})
}

func (a *mobileApp) sessionActivityCounts(sid string) (activeWorks, pendingRequests int) {
	if sid == "" {
		return 0, 0
	}
	for _, req := range a.model.Snapshot.PendingRequests {
		if req.SessionID == sid && req.WorkID != "" && pendingRequest(req) {
			pendingRequests++
		}
	}
	for _, work := range a.model.Details[sid].Works {
		if work.Active() {
			activeWorks++
		}
	}
	return activeWorks, pendingRequests
}

func (a *mobileApp) conversationBody(c *ui.Context, parent *mygo.Window, session domain.Session, detail domain.SessionDetail,
	find *mobileConversationFind, draft *mobileDraftEditor, right bool, initial firstSubmissionView) {
	a.prefetchMobileSessionArtideckMeta(session, detail.Items)
	ui.Column(c).Grow(1).Basis(0).MinHeight(0).Children(func() {
		dock := ui.Scroll(c.Key("conversation-dock")).Absolute().Left(0).Right(0).Bottom(0).
			MaxHeightPercent(92).ZIndex(1).PassThrough()
		latest := a.renderTranscript(c, parent, session, detail, !right, find, nil, draft, dock, initial)
		dock.Children(func() {
			a.historyStatus(c, parent, session)
			if initial.caption != "" && draft == nil {
				if session.ID == "" && a.firstSubmissionVisible(parent) {
					// The submitted input is already in the transcript. Keep the
					// read-only dock separate from the pending home draft.
					editor := ui.Local(dock, "first-submission-editor", func() mobileDraftEditor {
						var editor mobileDraftEditor
						editor.Doc = richtext.NewDocument(richtext.NewText(""))
						return editor
					})
					editor.model = a.model
					editor.target = mobileDraftTarget{workspace: a.model.WorkspaceID}
					a.drawComposer(c.Key("conversation-composer"), parent, session, editor, false, right)
				}
				return
			}
			if workspace := a.workspace(session.WorkspaceID); workspace.Archived || session.Archived {
				a.archivedConversationFooter(c, parent, session, workspace)
				return
			}
			readingImport := a.importedHistoryFooter(c, parent, session, detail)
			if readingImport || find != nil || draft == nil {
				return
			}
			if !right {
				a.conversationEditor = draft
			} else if a.isParallelPane() {
				a.parallelEditor = draft
			}
			a.drawComposer(c.Key("conversation-composer"), parent, session, draft, false, right)
		})
		if latest != nil {
			latest()
		}
	})
}

func (a *mobileApp) renderTranscript(c *ui.Context, parent *mygo.Window, session domain.Session, detail domain.SessionDetail,
	interactive bool, find *mobileConversationFind, preview *archiveTranscript, draft *mobileDraftEditor, dock ui.Element, initial firstSubmissionView) func() {
	p := palette(c)
	sid := session.ID
	var warningItem string
	if draft != nil && find == nil && preview == nil {
		_, warningItem = conversationui.ComposerWarning(detail, a.model.UsageLimitForSession(sid, c.Now()), a.model.Readiness.HarnessKind(session.HarnessID))
	}
	viewKey := sid
	if initial.key != "" {
		viewKey = initial.key
	}
	if initial.caption != "" {
		interactive = false
	}
	historyActions := interactive || preview != nil || parent != nil && parent == a.detail
	detachedEdit := historyActions && preview == nil && a.detachedHistoryEdit(sid).ItemID != ""
	var stop *mobileSessionStop
	var state *ui.ListState
	var timeline *mobileToolTimeline
	var compaction *mobileCompaction
	if preview != nil {
		state, timeline, compaction = &preview.list, &preview.timeline, &preview.compaction
	} else {
		stop = a.sessionStop(session)
		detail = stop.transcript(detail)
		if first := a.newSessionSend; first != nil && viewKey == first.operation {
			state = &first.list
		} else {
			state = a.history[sid]
			if state == nil {
				state = &ui.ListState{FollowEnd: true}
				a.history[sid] = state
			}
		}
		timeline, compaction = a.toolTimeline(session), a.compaction(session)
	}
	if jump := a.historyJump; interactive && jump.session == sid && jump.thread == session.ThreadID && jump.center && (a.model.Connected || jump.workSource != nil) {
		if !jump.ready || jump.err != "" {
			mobileContent(c.Key("locating"), contentMaxWidth).Grow(1).Padding(pageInset).Children(func() {
				if jump.err == "" {
					mobileMessage(c, "正在定位消息…")
					return
				}
				mobileMessage(c, jump.err)
				action(c, "打开最新消息", func() {
					a.historyJump = transcriptJump{}
					if a.controller != nil {
						a.controller.Select(sid)
					}
					a.refresh()
				}).AlignSelf(ui.Start).PaddingX(0)
			})
			return nil
		}
	}
	workAnchor := ""
	if jump := a.historyJump; interactive && jump.session == sid && jump.thread == session.ThreadID && jump.workSource != nil && jump.ready {
		workAnchor = mobileclient.WorkSourceAnchor(detail, *jump.workSource)
		if workAnchor == "" {
			c.AddToast(ui.Toast{ID: "missing-work-source", Title: "该任务在会话中没有可定位的消息"})
			a.historyJump = transcriptJump{}
		}
	}
	older := detail.History != nil && detail.History.Older
	newer := detail.History != nil && detail.History.Newer
	recovering := a.connectionPresentation(c).recovering()
	entryLayer := c.Key("session-entry:" + viewKey)
	var emerging bool
	if sid != "" && a.latestSessionEntry == sid && interactive && preview == nil {
		if !hasDisplayableLatestSessionHistory(detail, session) {
			loading := ui.Column(entryLayer.Key("loading")).Grow(1).Transition(mobileFeedbackFade(120 * time.Millisecond))
			loading.Children(func() {
				if !a.model.Connected {
					caption, problem, retry := a.disconnectedSessionLoadingState(c, loading)
					mobileSessionLoading(c.Key(sid), caption, problem, false, retry)
				} else if read := a.model.HistoryReads[sid]; !recovering && read != nil && read.Error != "" {
					mobileSessionLoading(c.Key(sid), "", "无法读取会话历史", false, func() {
						if a.controller != nil {
							a.controller.Select(sid)
						}
					})
				} else {
					mobileSessionLoading(c.Key(sid), "正在读取会话", "", true, nil)
				}
			})
			return nil
		}
		emerging = true
		a.latestSessionEntry = ""
	}
	var historyVisual *mobileHistoryVisual
	var historyPose conversationui.HistoryExitFrame
	if preview == nil {
		a.reduceConversationMotion = c.Preferences().ReduceMotion
		detail, historyVisual = a.historyVisualDetail(detail, sid)
		if historyVisual != nil {
			if historyVisual.started.IsZero() {
				historyVisual.started = c.Now()
			}
			historyPose = conversationui.HistoryExitAt(c.Now(), historyVisual.started, historyVisual.input.Restart, a.reduceConversationMotion)
			if !historyPose.Dispatch {
				c.AnimationFrame()
			} else if !historyVisual.sent && historyVisual.dispatch != nil {
				dispatch := historyVisual.dispatch
				dispatch()
				// A fork can replace the session as soon as it is dispatched.
				// Finish painting this source frame with its suffix still faded.
				if historyVisual.input.Restart || !historyVisual.sent {
					detail, historyVisual = a.historyVisualDetail(detail, sid)
				}
			}
			if historyVisual != nil && historyVisual.confirmed {
				if historyVisual.confirmedAt.IsZero() {
					historyVisual.confirmedAt = c.Now()
				}
				if remaining := mobileHistoryRestartWait - c.Now().Sub(historyVisual.confirmedAt); remaining > 0 {
					c.After(remaining)
				} else {
					a.historyRequest(a.model.WorkKey(sid, "")).visual = nil
					historyVisual = nil
				}
			}
		}
	}
	reopening := preview == nil && a.model.FoldToolHistory[sid]
	if reopening && (detail.HasLoadedHistory() || len(detail.Items) > 0) {
		delete(a.model.FoldToolHistory, sid)
		timeline.ResetDisclosures()
		clear(timeline.lastOpen)
		clear(timeline.bodies)
		clear(timeline.motions)
		clear(timeline.morphs)
		clear(timeline.foldedHandoff)
		clear(timeline.keepStatus)
		timeline.projection = nil
		timeline.displayValid = false
		timeline.observeValid = false
		timeline.disclosureVersion++
	}
	presentConnected := a.presentationConnected(c)
	projection := a.transcriptProjection(session, detail, compaction, timeline, !newer, interactive || preview != nil,
		!a.preview && preview == nil && historyVisual == nil && !stop.pending() && compaction.action(session) == nil, presentConnected)
	items, transcript, groups := projection.items, projection.rows, projection.groups
	liveCompaction := projection.liveCompaction
	var questionStatuses map[string]string
	if projection.hasQuestions {
		questionStatuses = asyncQuestionStatuses(items, a.model, sid, interactive && preview == nil)
	}
	if preview != nil {
		if older {
			first, last := state.Visible()
			before, _ := state.ScrollEdges()
			if len(transcript) == 0 || first == 0 && last >= 0 && before < .5 && state.AtEnd() {
				preview.fillEarlier()
			}
		}
		older, newer = false, false
	}
	frame := ui.Column(entryLayer.Key("transcript")).Grow(1).Basis(0).MinHeight(0)
	prefetch := ui.Local(frame, "history-prefetch", func() transcriptPrefetch { return transcriptPrefetch{} })
	current := func() bool {
		if interactive || a.isParallelPane() {
			return a.model.SessionID == sid
		}
		return parent == a.detail && a.parallel == sid && a.review == nil
	}
	a.reloadInvalidatedTranscript(parent, detail, prefetch, current, parent != nil && preview == nil && historyActions && historyVisual == nil)
	var submission *mobileSubmissionProgress
	if draft != nil && preview == nil && !newer {
		submission = ui.Local(frame, "submission-progress", func() mobileSubmissionProgress { return mobileSubmissionProgress{} })
		submission.update(c, a, draft, detail, items)
		draft.sendScroll.awaitingTurn = submission.caption != "" && !draft.sendScroll.steer && !draft.sendScroll.queued
	}
	submissionCaption := initial.caption
	if submission != nil && submission.caption != "" {
		submissionCaption = submission.caption
	}
	localSteerInput := ""
	if draft != nil && preview == nil && !newer {
		if draft.sendScroll.steer && !draft.sendScroll.queued {
			if op := draft.sendScroll.provisionalOperation(); op != "" {
				localSteerInput = "input:" + op
			}
		}
		failed := func(operation string) bool {
			return slices.ContainsFunc(a.operationFeedbackRecords(draft.target.workspace, sid), func(feedback app.Feedback) bool {
				return feedback.ID == operation && feedback.Kind == app.FeedbackSubmissionFailed
			})
		}
		appendInput := func(pending *domain.Item) {
			// The worker's item uses the same key and takes over this row.
			if pending.SentAt == nil || pending.SentAt.IsZero() {
				now := c.Now()
				pending.SentAt = &now
			}
			first := len(items)
			items = append(slices.Clip(items), *pending)
			at := len(transcript)
			if pending.TurnID != "" && at > 0 && transcript[at-1].Footer == pending.TurnID {
				at--
			}
			transcript = slices.Insert(slices.Clip(transcript), at, mobileclient.TranscriptRow{First: first, End: first + 1})
		}
		for _, old := range draft.sendScroll.syncPreviousInputs(a.model, items, failed) {
			appendInput(old.item)
		}
		if pending := draft.sendScroll.syncProvisional(a.model, items, submission); pending != nil {
			appendInput(pending)
		}
		if pending := draft.queueMotion.manualInput(a.model.ConversationGeneration(), items); pending != nil {
			appendInput(pending)
			submissionCaption = mobileWaitingCaption(a.model)
			if pending.TurnID != "" {
				localSteerInput = pending.ID
			}
		}
	}
	if submissionCaption == "" && !newer && preview == nil && historyVisual == nil {
		submissionCaption = a.acceptedInputProgress(session, detail, items, transcript)
	}
	if len(transcript) == 0 && !older && !newer && submissionCaption == "" {
		frame.Children(func() {
			if preview != nil {
				zoom := c.Zoom()
				label(c, "暂无会话记录", controlTextSize, p.secondary).Padding(4, pageInset, transcriptItemGap).Role(ui.RoleStatus).
					DrawOver(func(_ *ui.Painter, r ui.Rect) { preview.fitHeight((r.Y + r.H) * zoom) })
				return
			}
			read := a.model.HistoryReads[sid]
			if !recovering && read != nil && read.Error != "" {
				var retry func()
				if a.controller != nil && a.model.Connected {
					if interactive {
						retry = func() { a.controller.Select(sid) }
					} else if historyActions && a.model.WorkerMinor >= 37 {
						retry = func() {
							a.beginTranscriptHistory(sid, domain.SessionDetail{Session: session}, domain.HistoryQuery{}, parent, current, nil)
						}
					}
				}
				mobileSessionLoading(c.Key(sid), "", "无法读取会话历史", false, retry)
			} else if !detail.HasLoadedHistory() && (!a.preview || read != nil && read.Pending) && a.model.Connected {
				mobileSessionLoading(c.Key(sid), "正在读取会话", "", true, nil)
			}
		})
		return nil
	}
	dockPosition := ui.Local(frame, "dock-position", func() ui.Handle { return ui.Handle{} })
	if dock.Valid() {
		dock.Bind(dockPosition)
	}
	emergingFade := ui.Local(frame, "emerging-fade", func() bool { return false })
	if emerging {
		*emergingFade = true
		frame.Jump("emerging-opacity", 0)
	}
	if *emergingFade {
		opacity := frame.AnimateTo("emerging-opacity", 1, ui.Animation{
			Duration: 120 * time.Millisecond, Ease: ui.EaseOut, NonMotion: true,
		})
		frame.Opacity(opacity)
		if frame.Settled("emerging-opacity") {
			*emergingFade = false
		}
	}
	scope := replyHistoryScope{session: sid, thread: session.ThreadID, connection: a.model.ConnectionEpoch,
		snapshot: detail.Sequence, activation: a.replyActivation}
	// UIKit keeps a pushed page mounted while another view is in front.
	front := parent == nil || parent != a.chat || c.WindowActive()
	refreshPosition := ui.Local(frame, "history-refresh-position", func() transcriptRefreshPosition {
		return transcriptRefreshPosition{}
	})
	// The catalog and refreshed page can arrive in the same frame. Remember
	// the cached window during reconnect even if no invalidated frame is drawn.
	reconnecting := !a.model.Connected || a.connectionPhase() == app.ConnectionSyncing
	// Pause end following for the layout that installs a refreshed page with
	// appended history. The list keeps its keyed reading anchor and can follow
	// the end again once the reader scrolls to the new messages.
	state.FollowEnd = !refreshPosition.preserve(c.Now(), detail, reconnecting, a.model.Snapshot.Sequence) && !newer
	reading := a.model.HistoryReads[sid]
	motionAllowed := find == nil && !session.Archived && !session.ReadOnlyHistory() &&
		a.model.Connected && detail.HasLoadedHistory() && (detail.History == nil || !detail.History.Invalidated && !newer) &&
		(reading == nil || !reading.Pending) && front && initial.caption == "" && !c.Preferences().ReduceMotion
	canAnimate := motionAllowed && state.FollowingEnd()
	animateArrivals := interactive && canAnimate
	steer := ui.Local(frame, "steer-footer", func() steerFooterHandoff { return steerFooterHandoff{} })
	var onSteerHandoff func(string)
	if draft != nil {
		onSteerHandoff = draft.sendScroll.markAfterToolFooter
	}
	transcript = steer.project(c, scope, transcript, items, a.model.UncertainSubmissions, animateArrivals, onSteerHandoff, localSteerInput)
	turns := projection.turns

	var workTurn domain.Turn
	var workCaption string
	var workStart *time.Time
	var workLive bool
	var hiddenLiveReasoning domain.Item
	var hasHiddenLiveReasoning bool
	for _, turn := range slices.Backward(detail.Turns) {
		if turn.Status.Active() {
			workTurn = turn
			workCaption, workStart, workLive = a.liveTurnStatus(sid, turn, detail.Requests, items, presentConnected)
			if workLive {
				if empty, ok := liveEmptyReasoningItem(detail.Items, turn.ID); ok {
					hiddenLiveReasoning, hasHiddenLiveReasoning = empty, true
					workCaption = "正在思考"
				}
			}
			break
		}
	}
	var toolsShowProgress bool
	var liveToolGroupKey string
	groupOpen := make(map[string]bool, len(groups))
	for _, group := range groups {
		groupOpen[group.Key] = group.Open
	}
	localSteer := localSteerInput != "" || submission != nil && submission.operation != "" && draft.sendScroll.steer && !draft.sendScroll.queued
	if workLive && workTurn.ID != "" && (submissionCaption == "" || localSteer) {
		for first, group := range groups {
			if group.Live && items[first].TurnID == workTurn.ID {
				toolsShowProgress = true
				liveToolGroupKey = group.Key
				break
			}
		}
	}
	prevActiveTurn, prevRunningGroup, prevRunningTurn, prevRunningReasoning, prevShowingProgressRow := timeline.activeTurn, timeline.runningGroup, timeline.runningTurn, timeline.runningReasoning, timeline.showingProgressRow
	prevOwner := timeline.indicatorState.PrevOwner
	prevFooterLabel := timeline.prevFooterCaption
	timeline.syncToolStopMotion(c, stop, detail.Turns, groupOpen, canAnimate)
	if workLive && workTurn.ID != "" {
		timeline.indicatorState.SyncTurn(sid, session.ThreadID, workTurn.ID, workStart, c.Now())
	} else if !workLive && workTurn.ID == "" {
		timeline.indicatorState.PrevOwner = conversationui.IndicatorOwner{}
	}
	if toolsShowProgress {
		timeline.runningGroup, timeline.runningTurn = liveToolGroupKey, workTurn.ID
	} else {
		timeline.runningGroup, timeline.runningTurn = "", ""
	}
	compactionGrouped := false
	if liveCompaction != "" {
		for _, row := range transcript {
			if row.Footer != "" {
				continue
			}
			if _, ok := groups[row.First]; !ok {
				continue
			}
			for idx := row.First; idx < row.End; idx++ {
				if items[idx].ID == liveCompaction {
					compactionGrouped = true
					break
				}
			}
			if compactionGrouped {
				break
			}
		}
	}
	standaloneLiveCompaction := liveCompaction != "" && !compactionGrouped
	var liveReasoning string
	if workLive && !standaloneLiveCompaction && !toolsShowProgress && workTurn.ID != "" && (submissionCaption == "" || localSteer) {
		lastIdx := len(transcript) - 1
		if lastIdx >= 0 && transcript[lastIdx].Footer == workTurn.ID && transcript[lastIdx].Receipt.BeforeInput == "" {
			lastIdx--
		}
		if lastIdx >= 0 && transcript[lastIdx].Footer == "" {
			row := transcript[lastIdx]
			if row.First+1 == row.End && groups[row.First].Key == "" {
				item := items[row.First]
				if domain.ReasoningSummary(item) && !item.Final && item.TurnID == workTurn.ID && item.WorkID == "" {
					liveReasoning = item.ID
				}
			}
		}
		if liveReasoning == "" && hasHiddenLiveReasoning {
			afterToolGroup := lastIdx >= 0 && transcript[lastIdx].Footer == "" &&
				groups[transcript[lastIdx].First].Key != "" && items[transcript[lastIdx].First].TurnID == workTurn.ID
			if !afterToolGroup {
				// Cache augmented slices by (projection, hiddenLiveReasoning.ID, lastIdx)
				// so steady-state 60fps frames preserve slice pointers and hit both
				// observeTranscript and buildDisplayRows caches.
				if timeline.emptyReasonProj == projection && timeline.emptyReasonID == hiddenLiveReasoning.ID && timeline.emptyReasonIdx == lastIdx && len(timeline.emptyReasonItems) == len(items)+1 {
					items = timeline.emptyReasonItems
					transcript = timeline.emptyReasonRows
				} else {
					idx := len(items)
					nextItems := append(slices.Clone(items), hiddenLiveReasoning)
					insertAt := lastIdx + 1
					updated := make([]mobileclient.TranscriptRow, 0, len(transcript)+1)
					updated = append(updated, transcript[:insertAt]...)
					updated = append(updated, mobileclient.TranscriptRow{First: idx, End: idx + 1})
					updated = append(updated, transcript[insertAt:]...)
					timeline.emptyReasonProj = projection
					timeline.emptyReasonID = hiddenLiveReasoning.ID
					timeline.emptyReasonIdx = lastIdx
					timeline.emptyReasonItems = nextItems
					timeline.emptyReasonRows = updated
					items = nextItems
					transcript = updated
				}
				liveReasoning = hiddenLiveReasoning.ID
			}
		}
	}
	if workLive && workTurn.ID != "" {
		timeline.activeTurn = workTurn.ID
	} else {
		timeline.activeTurn = ""
	}
	timeline.runningReasoning = liveReasoning
	lastIsAssistant := false
	for i := len(transcript) - 1; i >= 0; i-- {
		if transcript[i].Footer != "" {
			continue
		}
		lastItem := items[transcript[i].First]
		lastIsAssistant = lastItem.Kind == "assistant" && lastItem.TurnID == workTurn.ID
		break
	}
	timeline.syncProgressHandoff(c, prevRunningGroup, prevRunningTurn, workTurn.ID, prevOwner, groups, toolsShowProgress, liveReasoning, lastIsAssistant, canAnimate && !stop.pending())
	captionOwner := ""
	if toolsShowProgress && liveToolGroupKey != "" {
		captionOwner = "group:" + liveToolGroupKey
	} else if liveReasoning != "" {
		captionOwner = "reasoning:" + liveReasoning
	} else if liveCompaction != "" {
		captionOwner = "compaction:" + liveCompaction
	}
	if workLive {
		caption := ui.Local(frame, "activity:"+workTurn.ID, func() mobileActivityCaption { return mobileActivityCaption{} })
		workCaption = caption.update(c, captionOwner, workCaption)
	}
	if liveCompaction != "" {
		workCaption = "正在压缩上下文"
	}
	fromReplyFooter := workLive && workTurn.ID != "" &&
		(prevOwner.Kind == conversationui.IndicatorOwnerTurnFooter ||
			((prevActiveTurn == workTurn.ID || (prevActiveTurn == "" && prevShowingProgressRow)) && prevRunningGroup == "" && prevRunningReasoning == "") ||
			(steer.active(c.Now()) && steer.toolOnly && steer.insertionTurn == workTurn.ID))
	liveEmptyReasoning := liveReasoning != "" && hasHiddenLiveReasoning && liveReasoning == hiddenLiveReasoning.ID
	var handoffKey any
	switch {
	case toolsShowProgress && liveToolGroupKey != "" && !groupOpen[liveToolGroupKey]:
		handoffKey = liveToolGroupKey
	case standaloneLiveCompaction:
		handoffKey = compaction.rowKey(liveCompaction)
	case liveEmptyReasoning:
		handoffKey = liveReasoning
	}
	var currentOwner conversationui.IndicatorOwner
	if workLive && workTurn.ID != "" && !stop.pending() {
		switch {
		case toolsShowProgress && liveToolGroupKey != "":
			if !groupOpen[liveToolGroupKey] && timeline.motions[liveToolGroupKey] == nil {
				currentOwner = conversationui.IndicatorOwner{Kind: conversationui.IndicatorOwnerFoldedTool, Key: liveToolGroupKey}
			} else {
				currentOwner = conversationui.IndicatorOwner{Kind: conversationui.IndicatorOwnerExpandedTool, Key: liveToolGroupKey}
			}
		case standaloneLiveCompaction:
			currentOwner = conversationui.IndicatorOwner{Kind: conversationui.IndicatorOwnerCompaction, Key: compaction.rowKey(liveCompaction)}
		case liveEmptyReasoning:
			currentOwner = conversationui.IndicatorOwner{Kind: conversationui.IndicatorOwnerEmptyReasoning, Key: liveReasoning}
		default:
			currentOwner = conversationui.IndicatorOwner{Kind: conversationui.IndicatorOwnerTurnFooter, Key: "turn-footer:" + workTurn.ID}
		}
	}
	timeline.indicatorState.PrevOwner = currentOwner
	clear(timeline.foldedHandoff)
	// Unified single-slot & cross-row indicator handoffs (matching macOS 26943bab):
	// never render two simultaneous green dots or two clocks via foldedHandoffFooter.
	handoffSuppressKey := any(nil)
	if canAnimate && !c.Preferences().ReduceMotion && workLive && workTurn.ID != "" && !stop.pending() {
		visualPhase := timeline.indicatorState.VisualPhase
		if visualPhase.IsZero() && !timeline.prepSweepStart.IsZero() {
			visualPhase = timeline.prepSweepStart
		}
		if visualPhase.IsZero() && workStart != nil && !workStart.IsZero() {
			visualPhase = *workStart
		}
		if visualPhase.IsZero() {
			visualPhase = c.Now()
		}
		if handoffKey != nil && (prevOwner.Key != currentOwner.Key || prevOwner.Kind != currentOwner.Kind) {
			switch prevOwner.Kind {
			case conversationui.IndicatorOwnerTurnFooter:
				if fromReplyFooter {
					outLabel := prevFooterLabel
					if outLabel == "" {
						outLabel = "进行中"
					}
					timeline.recordIndicatorHandoff(handoffKey, conversationui.NewInPlaceHandoff(
						outLabel,
						workStart,
						visualPhase,
						c.Now(),
						mobileIndicatorHandoffDuration,
					))
					handoffSuppressKey = handoffKey
				}
			case conversationui.IndicatorOwnerEmptyReasoning:
				// Empty live reasoning vanished without body -> in-place handoff into
				// folded tool or standalone compaction.
				vanished := true
				for _, it := range items {
					if it.ID == prevOwner.Key && !domain.HistorySpacer(it) {
						vanished = false
						break
					}
				}
				if vanished && prevRunningReasoning == prevOwner.Key {
					outLabel := "正在思考"
					if snap, ok := timeline.standalone[prevOwner.Key]; ok && snap.label != "" {
						outLabel = snap.label
					}
					timeline.recordIndicatorHandoff(handoffKey, conversationui.NewInPlaceHandoff(
						outLabel,
						workStart,
						visualPhase,
						c.Now(),
						mobileIndicatorHandoffDuration,
					))
					handoffSuppressKey = handoffKey
				}
			case conversationui.IndicatorOwnerCompaction:
				// Standalone live compaction settled above newly starting empty reasoning
				// or folded tool group: glide the single indicator smoothly downward.
				originY := timeline.rowBounds[prevOwner.Key].Y
				var glide *conversationui.IndicatorGlide
				if originY > 0 {
					glide = &conversationui.IndicatorGlide{
						FromKind:      conversationui.IndicatorOwnerCompaction,
						FromKey:       prevOwner.Key,
						OriginY:       originY,
						OriginScrollY: timeline.scrollY,
						Started:       c.Now(),
						Duration:      conversationui.IndicatorGlideDuration,
					}
				}
				timeline.recordIndicatorHandoff(handoffKey, conversationui.NewGlideHandoff(
					"正在压缩上下文",
					workStart,
					visualPhase,
					c.Now(),
					conversationui.IndicatorGlideDuration,
					glide,
				))
				handoffSuppressKey = handoffKey
			}
		} else if currentOwner.Kind == conversationui.IndicatorOwnerTurnFooter && prevOwner.Kind != conversationui.IndicatorOwnerTurnFooter && prevActiveTurn == workTurn.ID {
			footerKey := "turn-footer:" + workTurn.ID
			switch prevOwner.Kind {
			case conversationui.IndicatorOwnerCompaction:
				originY := timeline.rowBounds[prevOwner.Key].Y
				var glide *conversationui.IndicatorGlide
				if originY > 0 {
					glide = &conversationui.IndicatorGlide{
						FromKind:      conversationui.IndicatorOwnerCompaction,
						FromKey:       prevOwner.Key,
						OriginY:       originY,
						OriginScrollY: timeline.scrollY,
						Started:       c.Now(),
						Duration:      conversationui.IndicatorGlideDuration,
					}
				}
				timeline.recordIndicatorHandoff(footerKey, conversationui.NewGlideHandoff(
					"正在压缩上下文",
					workStart,
					visualPhase,
					c.Now(),
					conversationui.IndicatorGlideDuration,
					glide,
				))
			case conversationui.IndicatorOwnerEmptyReasoning:
				vanished := true
				for _, it := range items {
					if it.ID == prevOwner.Key && !domain.HistorySpacer(it) {
						vanished = false
						break
					}
				}
				outLabel := "正在思考"
				if snap, ok := timeline.standalone[prevOwner.Key]; ok && snap.label != "" {
					outLabel = snap.label
				}
				if vanished {
					// Empty reasoning vanished -> same-slot crossfade back into footer.
					timeline.recordIndicatorHandoff(footerKey, conversationui.NewInPlaceHandoff(
						outLabel,
						workStart,
						visualPhase,
						c.Now(),
						mobileIndicatorHandoffDuration,
					))
				} else {
					// Empty reasoning gained body (streaming OR single-packet Final):
					// glide the single indicator smoothly down from reasoning row to footer.
					originY := timeline.rowBounds[prevOwner.Key].Y
					var glide *conversationui.IndicatorGlide
					if originY > 0 {
						glide = &conversationui.IndicatorGlide{
							FromKind:      conversationui.IndicatorOwnerEmptyReasoning,
							FromKey:       prevOwner.Key,
							OriginY:       originY,
							OriginScrollY: timeline.scrollY,
							Started:       c.Now(),
							Duration:      conversationui.IndicatorGlideDuration,
						}
					}
					timeline.recordIndicatorHandoff(footerKey, conversationui.NewGlideHandoff(
						outLabel,
						workStart,
						visualPhase,
						c.Now(),
						conversationui.IndicatorGlideDuration,
						glide,
					))
				}
			}
		}
	}
	foldedHandoffFooter := -1
	recoveringDelegated := false
	recoveringToolGroupKey := ""
	if !presentConnected && recovering && workTurn.ID != "" && !stop.pending() && submissionCaption == "" &&
		!toolsShowProgress && !liveEmptyReasoning && !standaloneLiveCompaction && len(transcript) >= 2 {
		last := transcript[len(transcript)-1]
		if last.Footer == workTurn.ID && last.Receipt.BeforeInput == "" {
			if _, _, wouldBeLive := a.liveTurnStatus(sid, workTurn, detail.Requests, items, true); wouldBeLive {
				prev := transcript[len(transcript)-2]
				if prev.Footer == "" {
					if group, ok := groups[prev.First]; ok && items[prev.First].TurnID == workTurn.ID {
						if latest := mobileclient.LatestTurnActivity(items, workTurn.ID); latest != nil &&
							slices.ContainsFunc(items[prev.First:prev.End], func(item domain.Item) bool { return item.ID == latest.ID }) {
							recoveringDelegated = true
							if group.Open {
								recoveringToolGroupKey = group.Key
							}
						}
					} else if compID := a.currentLiveCompaction(session, detail, items, true); compID != "" &&
						slices.ContainsFunc(items[prev.First:prev.End], func(item domain.Item) bool { return item.ID == compID }) {
						recoveringDelegated = true
					}
				}
			}
		}
	}
	if (toolsShowProgress || liveEmptyReasoning || standaloneLiveCompaction) && !stop.pending() && len(transcript) > 0 {
		last := transcript[len(transcript)-1]
		if last.Footer == workTurn.ID && last.Receipt.BeforeInput == "" {
			if animateArrivals {
				var toolStatus, reasoningStatus *steerToolStatus
				if toolsShowProgress && liveToolGroupKey != "" {
					originKey := any(transcriptToolStatusKey(liveToolGroupKey))
					if !groupOpen[liveToolGroupKey] {
						originKey = liveToolGroupKey
					}
					originY := timeline.rowBounds[originKey].Y
					if originY <= 0 {
						originY = timeline.rowBounds[liveToolGroupKey].Y
					}
					toolStatus = &steerToolStatus{groupKey: liveToolGroupKey, phase: workCaption, started: workStart, originY: originY, originScrollY: timeline.scrollY}
				} else if liveEmptyReasoning {
					originY := timeline.rowBounds[liveReasoning].Y
					reasoningStatus = &steerToolStatus{groupKey: liveReasoning, phase: workCaption, started: workStart, originY: originY, originScrollY: timeline.scrollY}
				}
				steer.observeDelegated(workTurn.ID, last.Receipt.AfterInput, toolStatus, reasoningStatus)
			}
			// The tool group, standalone compaction, or empty live reasoning row
			// owns the single live green dot immediately (in-place or via glide).
			// Strip the trailing footer to guarantee zero dual green dots.
			transcript = transcript[:len(transcript)-1]
		}
	} else if recoveringDelegated && len(transcript) > 0 {
		// While reconnecting, the top banner owns recovery status and
		// disconnectedReplyProgress renders only an empty height placeholder.
		// Keep the trailing footer stripped when live status was delegated so
		// recovery does not append an invisible row at the bottom of the list.
		transcript = transcript[:len(transcript)-1]
	}
	// The local receipt can arrive before the Worker has published the turn.
	// Reserve its eventual footer row while the journal catches up.
	progressRow := -1
	if !newer && !toolsShowProgress && !liveEmptyReasoning && !standaloneLiveCompaction && !recoveringDelegated && !stop.pending() {
		if last := len(transcript) - 1; last >= 0 && transcript[last].Footer != "" &&
			transcript[last].Footer == workTurn.ID && transcript[last].Receipt.BeforeInput == "" {
			progressRow = last
		}
		if progressRow < 0 && historyVisual.showRunning(c.Now(), a.reduceConversationMotion) {
			insertAt := len(transcript)
			for i, row := range transcript {
				if row.Footer != "" {
					continue
				}
				id := items[row.First].ID
				if id == historyVisual.preview.ID || id == "input:"+historyVisual.input.OperationID {
					insertAt = i + 1
					break
				}
			}
			progressRow = insertAt
			transcript = slices.Insert(slices.Clone(transcript), insertAt, mobileclient.TranscriptRow{Footer: viewKey})
			if submissionCaption == "" {
				submissionCaption = "进行中"
			}
		} else if progressRow < 0 && submissionCaption != "" {
			progressRow = len(transcript)
			transcript = append(slices.Clone(transcript), mobileclient.TranscriptRow{Footer: viewKey})
		}
	}
	timeline.showingProgressRow = progressRow >= 0
	if submissionCaption != "" || historyVisual.showRunning(c.Now(), a.reduceConversationMotion) {
		if timeline.prepSweepStart.IsZero() {
			timeline.prepSweepStart = c.Now()
			if localSteer && prevActiveTurn == workTurn.ID && !timeline.liveSweepStart.IsZero() {
				timeline.prepSweepStart = timeline.liveSweepStart
			}
		}
	} else if !workLive {
		timeline.prepSweepStart = time.Time{}
	}
	var liveSweepStart time.Time
	if !timeline.indicatorState.VisualPhase.IsZero() && timeline.indicatorState.TurnID == workTurn.ID && workTurn.ID != "" {
		liveSweepStart = timeline.indicatorState.VisualPhase
	} else if !timeline.prepSweepStart.IsZero() {
		liveSweepStart = timeline.prepSweepStart
	} else if workStart != nil && !workStart.IsZero() {
		liveSweepStart = *workStart
	}
	timeline.liveSweepStart = liveSweepStart
	timeline.observeTranscript(c, projection, transcript, items, groups, toolsShowProgress, liveReasoning, liveEmptyReasoning, liveCompaction, recovering, canAnimate, fromReplyFooter, detail.Items)
	replyOrder, lastReply := projection.replyOrder, projection.lastReply

	offset := 0
	if older {
		offset = 1
	}
	target, reveal := "", false
	jumpAnchorItem := ""
	if jump := a.historyJump; interactive && jump.session == sid {
		if jump.thread != session.ThreadID {
			a.historyJump = transcriptJump{}
		} else if jump.center {
			if jump.ready && jump.err == "" {
				target, reveal = jump.item, true
				if jump.workSource != nil {
					target = workAnchor
				}
			}
			a.historyJump = transcriptJump{}
		} else {
			jumpAnchorItem = jump.item
			a.historyJump = transcriptJump{}
		}
	}
	if find != nil && find.run.mark != nil {
		reveal = find.run.mark.reveal
		if reveal {
			target = find.run.mark.item
		}
	}
	revealBaseIndex := -1
	if reveal {
		for index, entry := range transcript {
			if entry.Footer != "" {
				continue
			}
			matched := slices.IndexFunc(items[entry.First:entry.End], func(item domain.Item) bool { return item.ID == target })
			if matched < 0 {
				continue
			}
			if group, ok := groups[entry.First]; ok && !group.Open {
				timeline.Toggle(group.Key)
				group.Open = true
				groups[entry.First] = group
			}
			switch items[entry.First+matched].Kind {
			case "tool", "activity", "reasoning":
				timeline.bodies[target] = new(true)
			}
			revealBaseIndex = index
			break
		}
	}
	var steerTool *steerToolStatus
	var steerOutOpacity, steerOutSlot float32
	if steer.active(c.Now()) && steer.tool != nil {
		steerTool = steer.tool
		if steer.toolOnly {
			// Reply footer glides the single live indicator across the steer bubble
			// from frame 0; vacate the outgoing tool row's dot while shrinking space.
			steerOutOpacity = 0
		} else {
			steerOutOpacity = steer.outgoingOpacity(c)
		}
		steerOutSlot = 1 - steer.progress(c)
	}
	displayRows, baseToDisplay, toolReveals := timeline.buildDisplayRows(
		c, projection, transcript, items, groups, state, dock, workCaption, workStart, liveSweepStart, toolsShowProgress, liveCompaction, recoveringToolGroupKey, target != "", offset, preview != nil, steerTool, steerOutOpacity, steerOutSlot,
	)
	rows := len(displayRows) + offset
	if newer {
		rows++
	}
	state.EndOverlay = dock
	state.EndOverlayRelease = 0
	state.Reveals = append(state.Reveals[:0], toolReveals...)
	state.FollowAnimation = nil
	// Measure the cached tail while disconnected or awaiting history, so a
	// background refresh has a starting position. Item entrances remain live-only.
	if front && preview == nil && find == nil && initial.caption == "" && !reopening && !c.Preferences().ReduceMotion && !steer.holding(c.Now()) && timeline.toolStop == nil {
		state.FollowAnimation = &conversationui.TranscriptFollowAnimation
	}
	sendMotion := initial.motion
	if sendMotion != nil {
		if sendMotion.began.IsZero() {
			sendMotion.began = c.Now()
		}
		if !front || c.Preferences().ReduceMotion || sendMotion.source.W <= 0 {
			sendMotion.progress = 1
			sendMotion.settledAt = c.Now().Add(-mobileSendSettleGrace)
		} else if sendMotion.progress < 1 {
			if sendMotion.advance(frame) {
				for i, row := range transcript {
					if row.Footer == "" && items[row.First].ID == "input:"+sendMotion.operation {
						di := i
						if i < len(baseToDisplay) {
							di = baseToDisplay[i]
						}
						state.AnchorRow(offset+di, 100, sendMotion.animation())
						break
					}
				}
			}
			if sendMotion.progress >= 1 && sendMotion.settledAt.IsZero() {
				sendMotion.settledAt = c.Now()
			}
		} else if !sendMotion.settled(c.Now()) {
			c.After(mobileSendSettleGrace - c.Now().Sub(sendMotion.settledAt))
		}
	}
	if draft != nil && sendMotion == nil {
		sendMotion = &draft.sendScroll
		if initial := a.newSessionSend; initial != nil {
			if initial.began.IsZero() {
				initial.began = c.Now()
			}
			_, initialPending := a.model.Pending[initial.operation]
			initialExpired := false
			if !initialPending {
				if a.model.Resolved[initial.operation] {
					if initial.receiptWithoutRow.IsZero() {
						initial.receiptWithoutRow = c.Now()
					}
					initialExpired = c.Now().Sub(initial.receiptWithoutRow) > mobileSendJournalWait
				} else {
					initialExpired = c.Now().Sub(initial.began) > mobileSendJournalWait
				}
			}
			if initial.epoch != a.model.ConversationGeneration() || initialExpired {
				a.newSessionSend = nil
			} else if session.WorkspaceID == initial.workspace && slices.ContainsFunc(items, func(item domain.Item) bool {
				return item.ID == "input:"+initial.operation
			}) {
				if !initial.previewed {
					initial.from, initial.composerProgress = sendMotion.composerProgress, sendMotion.composerProgress
					*sendMotion = initial.mobileSendScroll
				}
				if a.draftPage == nil || !initial.previewed {
					a.newSessionSend = nil
				}
			}
		}
		draft.queueMotion.observe(c, detail.Queue, items, a.model.ConversationGeneration(), sendMotion, canAnimate)
		sendFailed := sendMotion.operation != "" && slices.ContainsFunc(a.operationFeedbackRecords(draft.target.workspace, draft.target.session), func(feedback app.Feedback) bool {
			return feedback.ID == sendMotion.operation && feedback.Kind == app.FeedbackSubmissionFailed
		})
		sendMotion.reveal(c, frame, state, a.model, items, transcript, baseToDisplay, offset, motionAllowed, steer.holding(c.Now()), sendFailed)
	}
	state.SkipAnchor = func(index int) bool {
		if index < offset || index-offset >= len(displayRows) {
			return true
		}
		d := displayRows[index-offset]
		return d.row.Footer != "" || d.kind == mobileRowToolStatus || d.kind == mobileRowToolGap
	}
	state.Key = func(index int) any {
		switch {
		case index < offset:
			return transcriptOlder
		case index-offset < len(displayRows):
			d := displayRows[index-offset]
			switch d.kind {
			case mobileRowToolHeading:
				if key := timeline.groupKeys[d.group.Key]; key != "" {
					return key
				}
				return d.group.Key
			case mobileRowToolItem:
				return transcriptToolItemKey(items[d.itemIndex].ID)
			case mobileRowToolStatus:
				return transcriptToolStatusKey(d.group.Key)
			case mobileRowToolGap:
				return transcriptToolGapKey(d.gapKey)
			}
			row := d.row
			if d.baseIndex == progressRow || !steer.toolOnly && steer.insertion != "" && row.Receipt.BeforeInput == steer.insertion {
				return transcriptProgressKey{}
			}
			if row.Footer != "" {
				if row.Receipt.AfterInput != "" {
					return transcriptReplyKey(row.Receipt.AfterInput)
				}
				return transcriptTurnKey(row.Footer)
			}
			return compaction.rowKey(items[row.First].ID)
		}
		return transcriptNewer
	}
	if interactive && detail.History != nil && !detail.History.Invalidated {
		first, last := state.Visible()
		if state.FollowingEnd() && !newer {
			delete(a.model.HistoryAnchors, sid)
		} else {
			for index := max(first, offset); index <= last && index-offset < len(displayRows); index++ {
				d := displayRows[index-offset]
				if d.row.Footer != "" || d.kind == mobileRowToolStatus || d.kind == mobileRowToolGap {
					continue
				}
				itemIdx := d.row.First
				if d.kind == mobileRowToolItem {
					itemIdx = d.itemIndex
				}
				item := items[itemIdx]
				if _, ok := projection.detailItemIDs[item.ID]; ok {
					a.model.HistoryAnchors[sid] = item.ID
					break
				}
			}
		}
	}
	if jumpAnchorItem != "" {
		for index, row := range transcript {
			if row.Footer == "" && items[row.First].ID == jumpAnchorItem {
				state.KeepRowWithinContent(baseToDisplay[index]+offset, 10)
				a.model.HistoryAnchors[sid] = jumpAnchorItem
				break
			}
		}
	}
	if reveal {
		if revealBaseIndex >= 0 {
			scrollRow := baseToDisplay[revealBaseIndex] + offset
			for i := baseToDisplay[revealBaseIndex]; i < len(displayRows) && displayRows[i].baseIndex == revealBaseIndex; i++ {
				if displayRows[i].kind == mobileRowToolItem && items[displayRows[i].itemIndex].ID == target {
					scrollRow = i + offset
					break
				}
			}
			state.ScrollToRowWithinContent(scrollRow, state.Bounds(c).H*.25, mobilePositionMotion(c))
			if find != nil {
				find.run.mark.row = scrollRow
				find.run.mark.reveal = false
			}
		}
		if find != nil {
			target, reveal = "", false
		}
	}
	tail := ui.Local(frame, "reply-tail", func() replyTail { return replyTail{} })
	readVisit := ui.Local(frame, "completion-read", func() [3]string { return [3]string{} })
	canReadReply := preview == nil && find == nil && parent != nil && c.WindowActive() && mygo.App.IsActive() &&
		!a.preview && a.model.Connected && detail.HasLoadedHistory() && !newer && !session.Archived && !a.workspace(session.WorkspaceID).Archived
	if !canReadReply {
		*readVisit = [3]string{}
	}
	tail.observe(c.Now(), scope, replyOrder, items, mobileReplyMotion{
		stream:   motionAllowed && preview == nil,
		arrivals: animateArrivals,
		recovering: find == nil && !c.Preferences().ReduceMotion &&
			(reconnecting || detail.History != nil && detail.History.Invalidated || reading != nil && reading.Pending),
	}, projection, steer.itemHeld, turns)
	rowArrival := tail.revealEvents(c, state, transcript, items, displayRows, baseToDisplay, offset, func(row mobileclient.TranscriptRow) bool {
		if row.Footer == "" {
			if group, ok := groups[row.First]; ok {
				if timeline.groupKeys[group.Key] != "" || timeline.motions[group.Key] != nil {
					return true
				}
				if handoffSuppressKey == group.Key || (timeline.handoffs != nil && timeline.handoffs[group.Key] != nil) {
					return true
				}
			}
			itemID := items[row.First].ID
			if handoffSuppressKey == itemID || handoffSuppressKey == compaction.rowKey(itemID) {
				return true
			}
			if timeline.handoffs != nil && (timeline.handoffs[itemID] != nil || timeline.handoffs[compaction.rowKey(itemID)] != nil) {
				return true
			}
		}
		return false
	})
	foldedHandoffRemaining := float32(0)
	_ = foldedHandoffFooter
	_ = foldedHandoffRemaining
	timeline.observeLiveArrivals(c, transcript, items, groups, canAnimate && (tail.continuous || !interactive && preview == nil), target != "", func(key string) bool {
		return !tail.arrivals[key].IsZero()
	})
	if len(state.Reveals) != 0 {
		state.FollowAnimation = nil
	}
	if historyVisual != nil {
		state.FollowAnimation = nil
		exitStart, exitEnd := -1, -1
		flushExitRange := func() {
			if exitStart >= 0 && exitEnd > exitStart {
				state.Reveals = append(state.Reveals, ui.ListReveal{First: exitStart, End: exitEnd, Progress: historyPose.Height})
			}
			exitStart, exitEnd = -1, -1
		}
		collapsing := historyPose.Height < 1 || (!historyVisual.started.IsZero() && c.Now().Sub(historyVisual.started) >= conversationui.HistoryShatterDuration)
		for i, d := range displayRows {
			index := i + offset
			if d.baseIndex != progressRow && historyVisual.rowExits(d.row, items) && historyPose.Height < 1 {
				covered := false
				for _, rv := range state.Reveals {
					if index >= rv.First && index < rv.End {
						covered = true
						break
					}
				}
				if !covered {
					if exitStart < 0 {
						exitStart, exitEnd = index, index+1
					} else if index == exitEnd {
						exitEnd = index + 1
					} else {
						flushExitRange()
						exitStart, exitEnd = index, index+1
					}
				} else {
					flushExitRange()
				}
			} else {
				flushExitRange()
			}
			if d.kind == mobileRowNormal && d.row.Footer == "" && historyVisual.input.Restart {
				id := items[d.row.First].ID
				if id == historyVisual.preview.ID && historyVisual.placed {
					if !historyVisual.bound {
						if c.Preferences().ReduceMotion || collapsing {
							state.KeepRowWithinContent(index, historyVisual.y)
							historyVisual.bounded = true
						} else {
							state.KeepRow(index, historyVisual.y)
						}
						historyVisual.bound = true
					} else if collapsing && !historyVisual.bounded {
						state.KeepRowWithinContent(index, historyVisual.y)
						historyVisual.bounded = true
					}
				}
				if id == "input:"+historyVisual.input.OperationID && !historyVisual.handedOff {
					if historyVisual.placed {
						state.AnchorRow(index, historyVisual.y)
					}
					historyVisual.handedOff = true
				}
			}
		}
		flushExitRange()
		if historyVisual.hasNewTurn(detail) {
			a.historyRequest(a.model.WorkKey(sid, "")).visual = nil
		}
	}
	slices.SortFunc(state.Reveals, func(a, b ui.ListReveal) int { return a.First - b.First })
	if jump := a.forkMotionTarget; jump.session == sid && jump.thread == session.ThreadID {
		for i, row := range transcript {
			if row.Footer == jump.turn && row.Receipt.BeforeInput == "" {
				state.ScrollToEndFromRow(baseToDisplay[i]+offset, jump.y, mobilePositionMotion(c))
				a.forkMotionTarget = mobileForkPosition{}
				break
			}
		}
	}
	var latest func()
	var startGap float32
	if preview == nil {
		// Leave room below the header in addition to the half-row gap.
		startGap = 4 + transcriptItemGap/2
	}
	timeline.applyPendingToolReveal(c, state, displayRows, offset, startGap, newer)
	endGap := float32(2)
	if draft != nil || initial.key != "" {
		endGap = 8
	}
	var userEditSource domain.Session
	userEditBase := false
	if historyActions {
		userEditSource = a.sessionByID(sid)
		userEditBase = !userEditSource.Archived && a.historyActionAvailable(userEditSource) &&
			a.model.SessionReadiness(userEditSource).Capabilities.Restart &&
			a.model.HistoryActions[sid].OperationID == "" && !detachedEdit
	}
	frame.Children(func() {
		rowBounds := make(map[any]ui.Rect, 16)
		list := ui.List(c.Key(viewKey), state, rows, func(index int) {
			if index < offset {
				a.transcriptHistoryControl(c, parent, detail, prefetch, transcriptOlder, current)
				return
			}
			displayIdx := index - offset
			if displayIdx == len(displayRows) {
				a.transcriptHistoryControl(c, parent, detail, prefetch, transcriptNewer, current)
				return
			}
			d := displayRows[displayIdx]
			entry := d.row
			baseIdx := d.baseIndex
			atEnd := !newer && displayIdx+1 == len(displayRows)
			previewTail := preview != nil && atEnd
			if d.kind == mobileRowToolGap {
				row := c.Key(state.Key(index))
				ui.Box(row).FillWidth().Height(transcriptTurnGap - transcriptItemGap).PassThrough()
				return
			}
			if d.kind == mobileRowToolHeading || d.kind == mobileRowToolItem || d.kind == mobileRowToolStatus {
				row := c.Key(state.Key(index))
				lastInGroup := displayIdx+1 >= len(displayRows) || displayRows[displayIdx+1].baseIndex != baseIdx || displayRows[displayIdx+1].kind == mobileRowToolGap
				groupBottom := float32(transcriptItemGap / 2)
				if previewTail {
					groupBottom = transcriptItemGap
				}
				closingStatusMorph := d.morph != nil && d.morph.keepStatus && !d.group.Open && d.morphP > 0
				var topPad, bottomPad float32
				switch d.kind {
				case mobileRowToolHeading:
					topPad = transcriptItemGap / 2
					if closingStatusMorph {
						bottomPad = d.morph.closingHeadingBottom(c.Now())
					} else if lastInGroup {
						bottomPad = groupBottom
					} else {
						bottomPad = transcriptItemGap / 2
					}
				case mobileRowToolItem:
					if !closingStatusMorph {
						if d.groupPos == 0 {
							topPad = mobileToolRowGap - transcriptItemGap/2
						}
						if lastInGroup {
							bottomPad = groupBottom
						}
					}
				case mobileRowToolStatus:
					if closingStatusMorph {
						topPad = d.morph.closingStatusTop(c.Now())
					} else if d.outside {
						start := float32(transcriptItemGap - transcriptItemGap/2)
						target := float32(0)
						if d.groupLen == 0 {
							target = mobileToolRowGap - transcriptItemGap/2
						}
						topPad = start + (target-start)*d.reveal
					} else if arrivalP, arriving := rowArrival[d.group.Key]; arriving && d.keepStatus {
						start := float32(transcriptItemGap / 2)
						target := float32(0)
						if d.groupLen == 0 {
							target = mobileToolRowGap - transcriptItemGap/2
						}
						topPad = start + (target-start)*arrivalP
					} else if d.groupLen == 0 {
						topPad = mobileToolRowGap - transcriptItemGap/2
					}
					if lastInGroup {
						bottomPad = groupBottom
					}
					if d.hasOutgoing {
						topPad *= d.outgoingSlot
						bottomPad *= d.outgoingSlot
					}
				}
				content := mobileContent(row, contentMaxWidth).Padding(topPad, pageInset, bottomPad)
				if d.kind == mobileRowToolHeading {
					groupKey := d.group.Key
					pad := topPad
					content.DrawOver(func(_ *ui.Painter, r ui.Rect) {
						rowBounds[groupKey] = ui.Rect{X: r.X, Y: r.Y + pad, W: r.W, H: r.H - pad}
					})
				} else if d.kind == mobileRowToolStatus {
					statusKey := transcriptToolStatusKey(d.group.Key)
					pad := topPad
					content.DrawOver(func(_ *ui.Painter, r ui.Rect) {
						rowBounds[statusKey] = ui.Rect{X: r.X, Y: r.Y + pad, W: r.W, H: r.H - pad}
					})
				}
				if arrivalP, arriving := rowArrival[d.group.Key]; arriving {
					if d.kind == mobileRowToolHeading || d.kind == mobileRowToolItem {
						content.Opacity(arrivalP)
						if d.kind == mobileRowToolItem && !c.Preferences().ReduceMotion {
							content.Transform(ui.Translation(0, -4*(1-arrivalP)))
						}
					}
				}
				if historyVisual != nil && historyVisual.rowExits(entry, items) {
					keyID := d.group.Key
					if d.kind == mobileRowToolItem {
						keyID = items[d.itemIndex].ID
					}
					historyVisual.paint(c, content, keyID, historyPose)
				}
				if previewTail {
					preview.fitTail(c, content)
				}
				content.Children(func() {
					var decorate func(domain.Item) *markdown.RangeDecoration
					if find != nil && find.run.mark != nil {
						decorate = func(item domain.Item) *markdown.RangeDecoration {
							return find.decoration(row, item, state, content.Bounds)
						}
					}
					switch d.kind {
					case mobileRowToolHeading:
						a.toolGroupHeading(row, d, timeline, state, dock, index, startGap, workCaption, workStart, toolsShowProgress)
					case mobileRowToolItem:
						a.toolGroupItem(row, parent, session, items[d.itemIndex], d, lastInGroup, timeline, state, index, topPad, liveCompaction, target, reveal, func(id string) bool { return tail.reasoningFresh[id] }, decorate)
					case mobileRowToolStatus:
						a.toolGroupStatus(row, d, timeline)
					}
				})
				return
			}
			if entry.Footer != "" {
				row := c.Key(state.Key(index))
				if baseIdx == foldedHandoffFooter {
					if foldedHandoffRemaining <= 0 {
						ui.Column(row).FillWidth().Clip().Height(0).Hidden(true)
						return
					}
					statusFont := mobileStatusFont(c, mobileToolTextSize)
					baseHeight := mobileStatusLineHeight(statusFont) + transcriptItemGap
					shell := ui.Column(row).FillWidth().Clip().Height(baseHeight * foldedHandoffRemaining).Opacity(foldedHandoffRemaining)
					shell.Children(func() {
						mobileContent(row.Key("running-footer"), contentMaxWidth).Padding(transcriptItemGap/2, pageInset, transcriptItemGap/2).Children(func() {
							turn := turns[entry.Footer]
							_, start, live := a.liveTurnStatus(sid, turn, detail.Requests, items, presentConnected)
							status := timeline.prevFooterCaption
							if status == "" {
								status = "进行中"
							}
							mobileReplyProgress(row.Key("handoff"), status, start, nil, live, liveSweepStart)
						})
					})
					return
				}
				turn := turns[entry.Footer]
				receipt := entry.Receipt
				intermediate := receipt.BeforeInput != ""
				hold := !intermediate && turn.Status == domain.ExecutionCompleted && tail.holdReceipt(row, turn.ID, "")
				settled := baseIdx != progressRow && !hold && (intermediate || !turn.Status.Active() && turn.Status != domain.ExecutionInterrupted)
				bottom := float32(transcriptItemGap / 2)
				if previewTail {
					bottom = transcriptItemGap
				} else if baseIdx != progressRow && (receipt.BeforeInput != "" || baseIdx+1 < len(transcript) && transcript[baseIdx+1].Footer == "" && items[transcript[baseIdx+1].First].Kind == "user") {
					bottom = transcriptTurnGap - transcriptItemGap/2
				}
				body := row
				if settled {
					body = row.Key("settled-footer")
				}
				footer := mobileContent(body, contentMaxWidth).Padding(transcriptItemGap/2, pageInset, bottom)
				if settled && canAnimate {
					fade := mobileFeedbackFade(mobileReplyFade)
					if delay := sendMotion.replyFooterDelay(receipt.BeforeInput); delay > 0 {
						// Give the expanding row room to paint its full status line.
						fade.Animation = &ui.Animation{Duration: fade.Duration, Delay: delay, Ease: fade.Ease}
						fade.ExitDelay = -1
					}
					footer.Transition(fade)
				}
				if previewTail {
					preview.fitTail(c, footer)
				}
				if historyVisual != nil && baseIdx != progressRow && historyVisual.rowExits(entry, items) {
					historyVisual.paint(c, footer, entry.Footer, historyPose)
				}

				if !intermediate && canReadReply && !hold {
					a.observeReadCompletion(c, footer, state, session, turn, readVisit)
				}
				footer.Children(func() {
					if baseIdx == progressRow {
						body := row.Key("running-footer")
						runTransition := ui.ElementTransition{
							Duration: mobileReplyFade, Ease: ui.EaseOut, Exit: &ui.Motion{Opacity: 0},
						}
						if canAnimate && !steer.toolOnly && timeline.handoff == nil {
							if motion := sendMotion.motionFor(entry.Receipt.AfterInput); motion != nil && motion.steer {
								if delay := sendMotion.replyFooterDelay(entry.Receipt.AfterInput); delay > 0 {
									runTransition.Enter = &ui.Motion{Opacity: 0}
									runTransition.Animation = &ui.Animation{Duration: mobileReplyFade, Delay: delay, Ease: ui.EaseOut}
									runTransition.ExitDelay = -1
								}
							}
						}
						footerKey := "turn-footer:" + workTurn.ID
						running := ui.Column(body).FillWidth().Transition(runTransition).DrawOver(func(_ *ui.Painter, bounds ui.Rect) {
							if animateArrivals && bounds.H > 0 {
								steer.observeRunning(entry)
							}
							if bounds.H > 0 {
								rowBounds[footerKey] = bounds
							}
						})
						fh, fhU := timeline.activeIndicatorHandoff(c, footerKey)
						var glideOriginY, glideOriginScrollY, glideOriginX float32
						var glideFromLabel string
						var glideU float32 = 1
						if steer.toolOnly && steer.active(c.Now()) {
							statusFont := mobileStatusFont(c, mobileToolTextSize)
							p := steer.progress(c)
							running.Height(mobileStatusLineHeight(statusFont) * p)
							glideU = p
							if steer.tool != nil {
								glideOriginY = steer.tool.originY
								glideOriginScrollY = steer.tool.originScrollY
								glideFromLabel = steer.tool.phase
							} else if steer.reasoning != nil {
								glideOriginY = steer.reasoning.originY
								glideOriginScrollY = steer.reasoning.originScrollY
								glideFromLabel = steer.reasoning.phase
							}
						} else if timeline.handoff != nil && timeline.handoff.Turn == workTurn.ID {
							glideU = timeline.handoff.Fraction(c.Now())
							glideOriginY = timeline.handoff.OriginY
							glideOriginScrollY = timeline.handoff.OriginScrollY
							glideOriginX = timeline.handoff.OriginX
							glideFromLabel = timeline.handoff.Label
						} else if fh != nil && fh.Glide != nil && fh.Glide.OriginY > 0 {
							if gu := fh.GlideFraction(c.Now(), c.Preferences().ReduceMotion); gu < 1 {
								glideU = gu
								glideOriginY = fh.Glide.OriginY
								glideOriginScrollY = fh.Glide.OriginScrollY
								glideOriginX = fh.Glide.OriginX
								glideFromLabel = fh.FromLabel()
								// Match macOS view.go: expand footer height smoothly from 0 -> lineHeight
								// in lockstep with the downward compaction/reasoning glide.
								statusFont := mobileStatusFont(c, mobileToolTextSize)
								lineH := mobileStatusLineHeight(statusFont)
								height := lineH * ui.EaseOut(gu)
								conversationui.SyncAnimatedContentHeight(running, height, lineH)
								running.MinHeight(0).Height(running.Jump("height", height))
							}
						}
						running.Children(func() {
							if !presentConnected && submissionCaption == "" {
								a.disconnectedReplyProgress(body)
								return
							}
							status, start, live := a.liveTurnStatus(sid, turn, detail.Requests, items, presentConnected)
							sweeping := live
							if live && workCaption != "" {
								status = workCaption
							}
							if submissionCaption != "" {
								status, live = submissionCaption, submissionCaption == "进行中"
								sweeping = presentConnected
							}
							timeline.prevFooterCaption = status
							mobileTranscriptProgressWithGlide(body, state, timeline, status, start, liveSweepStart, live, sweeping, footerKey, fh, fhU, glideOriginY, glideOriginScrollY, glideOriginX, glideFromLabel, glideU)
						})
						return
					}
					if intermediate {
						a.replyFooter(body, parent, sid, turn, receipt, historyActions, "", previewTail)
						return
					}
					if turn.StopReason == "" && a.toolStopFooter(body, parent, sid, turn, receipt, historyActions, previewTail, stop, timeline.toolStop) {
						return
					}
					a.turnReceipt(body, parent, sid, turn, receipt, detail.Requests, items,
						historyActions, hold, toolsShowProgress && turn.ID == workTurn.ID, previewTail, workCaption, liveSweepStart, presentConnected)
				})
				return
			}
			first, end := entry.First, entry.End
			item := items[first]
			row := c.Key(state.Key(index))
			bottom := float32(transcriptItemGap / 2)
			if previewTail {
				bottom = transcriptItemGap
			} else if end < len(items) && items[end].Kind == "user" && item.Kind != "user" &&
				baseIdx+1 < len(transcript) && transcript[baseIdx+1].Footer == "" {
				bottom = transcriptTurnGap - transcriptItemGap/2
			}
			content := mobileContent(row, contentMaxWidth).Padding(transcriptItemGap/2, pageInset, bottom)
			if item.Presentation == "compaction" || domain.ReasoningSummary(item) {
				boundKey := any(item.ID)
				if item.Presentation == "compaction" {
					boundKey = compaction.rowKey(item.ID)
				}
				const pad = float32(transcriptItemGap) / 2
				content.DrawOver(func(_ *ui.Painter, r ui.Rect) {
					rowBounds[boundKey] = ui.Rect{X: r.X, Y: r.Y + pad, W: r.W, H: r.H - pad}
				})
			}
			var historyRow *ui.Handle
			if historyActions && item.Kind == "user" {
				historyRow = ui.Local(content, "history-row", func() ui.Handle { return ui.Handle{} })
				content.Bind(historyRow)
			}
			if historyVisual != nil {
				if historyVisual.rowExits(entry, items) {
					historyVisual.paint(c, content, item.ID, historyPose)
				} else if historyVisual.bound && item.ID == historyVisual.preview.ID {
					content.DrawOver(func(_ *ui.Painter, r ui.Rect) {
						if viewport := state.Bounds(c); viewport.H > 0 && r.H > 0 {
							historyVisual.y = r.Y - viewport.Y
						}
					})
				}
			}
			if arrivalP, arriving := rowArrival[state.Key(index)]; arriving && !c.Preferences().ReduceMotion && item.Kind == "request" {
				content.Opacity(.25 + .75*arrivalP).Transform(ui.Translation(0, 4*(1-arrivalP)))
			}
			if previewTail {
				preview.fitTail(c, content)
			}
			content.Children(func() {
				var decorate func(domain.Item) *markdown.RangeDecoration
				if find != nil && find.run.mark != nil {
					decorate = func(item domain.Item) *markdown.RangeDecoration {
						return find.decoration(row, item, state, content.Bounds)
					}
				}
				if item.Presentation == domain.GoalContinuationPresentation {
					goalContinuation(row, item.Name)
					return
				}
				if item.Presentation == domain.WorkContinuationPresentation {
					if item.DelegationReport != nil && len(item.DelegationReport.Events) > 0 {
						a.mobileDelegationReportRow(row, parent, sid, item, true, state, index)
						return
					}
					workContinuation(row, item.Name)
					return
				}
				if item.DelegationReport != nil && len(item.DelegationReport.Events) > 0 {
					a.mobileDelegationReportRow(row, parent, sid, item, false, state, index)
					return
				}
				if item.Presentation == "compaction" {
					live := liveCompaction != "" && item.ID == liveCompaction
					if action := compaction.action(session); presentConnected && action != nil && action.State.Active() && !item.Final &&
						item.ID == "context-compaction:"+action.OperationID {
						live = true
					}
					turn := turns[item.TurnID]
					clockStart := workStart
					if clockStart == nil || item.TurnID != workTurn.ID {
						clockStart = turn.StartedAt
					}
					if clockStart == nil && live && !compaction.started.IsZero() {
						startedCopy := compaction.started
						clockStart = &startedCopy
					}
					compactionStopping := stop != nil && stop.pending() && stop.turn == item.TurnID
					a.compactionRow(row, session, item, live, turn, clockStart, interactive, compaction, timeline, state, liveSweepStart, compactionStopping)
					return
				}
				var mark *markdown.RangeDecoration
				if decorate != nil {
					mark = decorate(item)
				}
				switch item.Kind {
				case "user", "command":
					editing := item.Kind == "user" && historyActions && preview == nil && a.model.HistoryEdits[sid].ItemID == item.ID
					restarting := historyVisual != nil && historyVisual.input.Restart && item.ID == historyVisual.input.ItemID
					if editing && !restarting {
						fit := ui.Local(content, "history-editor-fit", func() [2]float32 { return [2]float32{} })
						content.DrawOver(func(_ *ui.Painter, r ui.Rect) {
							viewport, dockBounds := state.Bounds(c), dockPosition.Bounds(c)
							if viewport.H > 0 && r.H > 0 {
								req := a.historyRequest(a.model.WorkKey(sid, ""))
								req.anchorY, req.hasAnchor = r.Y-viewport.Y, true
							}
							if viewport.H > 0 && dockBounds.H > 0 && *fit != [2]float32{r.H, dockBounds.Y} {
								*fit = [2]float32{r.H, dockBounds.Y}
								if overflow := r.Y + r.H - dockBounds.Y; overflow > 0 {
									state.ScrollToRowWithinContent(index, max(8, r.Y-viewport.Y-overflow-8), mobilePositionMotion(c))
									c.Services().Invalidate()
								}
							}
						})
					}
					render := func(row *ui.Context, morphing bool) {
						if editing && !restarting && a.historyEditor(row, parent, session, item) {
							return
						}
						runs := mobileclient.SentMessageRuns(item)
						message := sentMessageText(runs)
						if item.Kind == "command" && item.Presentation == "compact" {
							message = "压缩上下文"
							compactCommandChip(row, message)
						} else {
							if item.Kind == "command" && item.Name != "" {
								message = item.Name
							}
							a.transcriptUserBubble(row, parent, session, item, runs, mark, sendMotion, morphing)
						}
						var edit func()
						canEdit := false
						if item.Kind == "user" && historyActions && !userEditSource.Archived {
							source := userEditSource
							canEdit = userEditBase && detail.EditItemRestriction(item, a.model.SessionReadiness(source).Capabilities) == ""
							edit = func() {
								if !a.visibleLinkSource(parent, source) || a.detachedHistoryEdit(sid).ItemID != "" {
									return
								}
								if err := a.model.BeginSessionHistoryEdit(sid, item); err != nil {
									a.model.Error = err.Error()
								} else {
									req := a.historyRequest(a.model.WorkKey(sid, ""))
									bounds := historyRow.Bounds(c)
									req.anchorY, req.hasAnchor = bounds.Y-state.Bounds(c).Y, bounds.H > 0
									if req.hasAnchor {
										state.KeepRowWithinContent(index, req.anchorY)
									}
									a.save()
								}
							}
						}
						userMessageFooter(row, message, item.SentAt, item.Kind == "user" && item.Status == "failed", edit, canEdit && !restarting, previewTail, sendMotion.actionsOpacity(item.ID))
					}
					if preview != nil || item.Kind != "user" {
						render(row, false)
					} else {
						mobileHistoryMessageHeight(row, editing, restarting, render, state)
					}
				case "assistant":
					turn, hasTurn := turns[item.TurnID]
					if item.PlanProposal != nil {
						a.mobileProposedPlanCard(row, parent, session, item, interactive && preview == nil)
					} else if len(item.Questions) != 0 {
						if preamble := mobileAssistantQuestionPreamble(item); preamble != "" {
							a.transcriptMarkdown(row.Key("question-preamble"), parent, session, preamble, float32(a.model.Preferences.ReplySize), mark)
						}
						a.asyncQuestionMessage(row, parent, session, item, questionStatuses, interactive && preview == nil, state)
					} else if item.Text != "" {
						reply := item
						if item.ID == warningItem {
							var regional bool
							reply.Text, regional = conversationui.SplitRegionalAccessWarning(item)
							if !regional {
								reply.Text, _, _ = conversationui.SplitAntigravityQuotaWarning(a.model.Readiness.HarnessKind(session.HarnessID), item)
							}
						}
						var embedDelta float32
						blocks, trailingArtideck, hasInPlace := a.splitMobileArtideckBlocks(reply.Text, item.Final)
						// Keep the same container ("artideck-reply-blocks") and stable segment key ("md:0")
						// from frame 1 so standalone link promotion never remounts preceding prose.
						ui.Column(row.Key("artideck-reply-blocks")).FillWidth().Gap(mobileArtideckReplyCardGap).Children(func() {
							if hasInPlace {
								for bi, blk := range blocks {
									if blk.Link != nil {
										slotKey := item.ID + ":" + app.ArtideckLinkKey(*blk.Link)
										a.mobileArtideckCard(row, parent, session, slotKey, *blk.Link)
										continue
									}
									segKey := fmt.Sprintf("md:%d", blk.StartOffset)
									if bi == len(blocks)-1 {
										seg := reply
										seg.Text = blk.Markdown
										a.drawTranscriptMarkdown(row.Key(segKey), parent, session, float32(a.model.Preferences.ReplySize), mark, func(body *ui.Context, options *markdown.Options) {
											tail.draw(body, seg, options, state, &embedDelta)
										}, &embedDelta)
									} else {
										a.transcriptMarkdown(row.Key(segKey), parent, session, blk.Markdown, float32(a.model.Preferences.ReplySize), mark)
									}
								}
								return
							}
							a.drawTranscriptMarkdown(row.Key("md:0"), parent, session, float32(a.model.Preferences.ReplySize), mark, func(body *ui.Context, options *markdown.Options) {
								tail.draw(body, reply, options, state, &embedDelta)
							}, &embedDelta)
						})
						if len(trailingArtideck) > 0 {
							a.mobileArtideckTrailingCards(row, parent, session, item.ID, trailingArtideck)
						}
					}
					a.contentParts(row, parent, session, item.Parts)
					for _, attachment := range item.Attachments {
						if parent == nil || attachment.InlineReference() {
							continue
						}
						if imageAttachment(attachment) {
							a.transcriptImageAttachment(row.Key("att:"+attachment.ID), parent, session, attachment, false)
							continue
						}
						att := attachment
						action(row.Key("att:"+att.ID), att.Name, func() {
							a.openAttachment(parent, a.sessionByID(session.ID), att)
						})
					}
					if item.Truncated {
						label(row.Key("truncated"), "内容过长，已截断显示", captionTextSize, p.secondary)
					}
					if item.Final && !hasTurn && (!session.Status.Active() || item.ID != lastReply.ID) {
						// A reply from old history can have a message but no turn
						// metadata. Its actions and unknown fields are still useful.
						turn.ID = item.TurnID
						footer := row.Key("reply-footer")
						ui.Column(footer).FillWidth().Margin(transcriptItemGap, 0, 0).Children(func() {
							if tail.holdReceipt(footer, turn.ID, item.ID) {
								mobileReplyProgress(footer, "正在回复", nil, nil, true)
							} else {
								receipt := mobileclient.ReplyReceipt{Reply: []string{item.Text}}
								a.replyFooter(footer, parent, sid, turn, receipt, historyActions, "", previewTail)
							}
						})
					}
				case "request":
					if item.AutoApprovalReview != nil {
						a.mobileAutoApprovalReviewCard(row, item)
					} else {
						a.requestSource(row, parent, sid, item, detail.Requests, historyActions, tail.receiptProgress(row, item.ID), nil, state)
					}
				case "request_result":
					a.requestResult(row, parent, session, item, tail.receiptProgress(c, item.ID))
				case "system":
					if item.SystemNotice != nil {
						a.mobileSystemNoticeItem(row, item)
					} else if item.Text != "" {
						label(row, item.Text, captionTextSize, p.secondary).Selectable()
					}
				case "activity", "reasoning":
					if item.SystemNotice != nil {
						a.mobileSystemNoticeItem(row, item)
						break
					}
					if item.AutoApprovalReview != nil {
						a.mobileAutoApprovalReviewCard(row, item)
						break
					}
					if item.PlanProposal != nil {
						a.mobileProposedPlanCard(row, parent, session, item, interactive && preview == nil)
						break
					}
					if item.McpApp != nil {
						a.mobileMcpAppSurfaceCard(row, item)
						break
					}
					var body *bool
					if target != "" || mark != nil {
						body = timeline.bodies[item.ID]
					}
					if domain.ReasoningSummary(item) {
						if steer.active(c.Now()) && steer.reasoning != nil && item.ID == steer.reasoning.groupKey {
							wrap := row.Key("steer-reasoning-out")
							statusFont := mobileStatusFont(c, mobileToolTextSize)
							remaining := 1 - steer.progress(c)
							outOp := steer.outgoingOpacity(c)
							if steer.toolOnly {
								outOp = 0
							}
							ui.Column(wrap).FillWidth().Clip().Height(mobileStatusLineHeight(statusFont) * remaining).Opacity(outOp).Children(func() {
								if outOp > 0 {
									a.reasoningItem(wrap, parent, session, item, body, mark, true, steer.reasoning.phase, steer.reasoning.started, state, timeline, false)
								}
							})
						} else {
							a.reasoningItem(row, parent, session, item, body, mark, item.ID == liveReasoning, workCaption, workStart, state, timeline, tail.reasoningFresh[item.ID])
						}
					} else {
						a.toolItem(row, parent, session, item, body, mark, false, state)
					}
				default:
					if item.SystemNotice != nil {
						a.mobileSystemNoticeItem(row, item)
					} else if item.AutoApprovalReview != nil {
						a.mobileAutoApprovalReviewCard(row, item)
					} else if item.PlanProposal != nil {
						a.mobileProposedPlanCard(row, parent, session, item, interactive && preview == nil)
					} else if item.McpApp != nil {
						a.mobileMcpAppSurfaceCard(row, item)
					} else {
						if item.Text != "" {
							label(row, item.Text, 13, p.secondary).Selectable()
						}
						a.contentParts(row, parent, session, item.Parts)
					}
				}
			})
		}).Grow(1).Basis(0).MinHeight(0).Padding(startGap, 0, endGap)
		list.DrawOver(func(_ *ui.Painter, r ui.Rect) {
			timeline.rowBounds = rowBounds
			timeline.scrollY, _ = state.ScrollEdges()
			timeline.viewport = r
		})
		a.prefetchTranscript(c, list, state, prefetch, parent, detail, current, parent != nil && preview == nil && historyActions && find == nil && !reveal)
		if interactive && find == nil && (newer || !state.AtEnd() && !state.FollowingEnd()) &&
			a.model.HistoryEdits[sid].ItemID == "" && historyVisual == nil {
			if !workLive {
				workCaption = "最新消息"
			}
			latestPhase := timeline.indicatorState.ResolvePhase(workTurn.ID, workStart, liveSweepStart)
			latest = func() {
				a.transcriptLatest(c.Key("return-latest"), dock, sid, detail, state, prefetch, newer, workCaption, workStart, workLive, latestPhase)
			}
		}
	})
	return latest
}

func (a *mobileApp) drawComposer(c *ui.Context, parent *mygo.Window, session domain.Session, editor *mobileDraftEditor, home, right bool) {
	m := a.model
	p := palette(c)
	targetRef := editor.target
	key, sid := targetRef.key, targetRef.session
	waitingForSession := !home && sid == ""
	draftText := editor.VisibleText(m, key)
	sending, _, uncertain := mobileclient.SubmissionPresentation(m, targetRef.workspace, sid)
	firstInput, firstPending := m.Pending[a.promotedDraftOperation]
	firstPending = firstPending && sid != "" && sid == a.promotedDraftSession
	firstUncertain := firstPending && m.UncertainSubmissions[firstInput.OperationID]
	if firstUncertain {
		uncertain = append(uncertain, firstInput)
	}
	ready := editor.readiness()
	runtimeBlocked := ready.State != domain.RuntimeReady
	var config domain.RunConfig
	if home || waitingForSession {
		config = m.Config()
	} else {
		config = m.SessionConfig(session)
	}
	modelUnavailable := ready.ModelUnavailable(config.Model)
	active := session.Status.Active()
	stop := a.sessionStop(session)
	stopping := stop.pending()
	connected := m.Connected && (!right || m.ConnectionEpoch != "")
	readyPhase := m.ConnectionPhase == app.ConnectionIdle || m.ConnectionPhase == app.ConnectionSwitching
	saveFailed := a.draftSaveFailed()
	queueEdit := m.ActiveQueueEdit(sid)
	queue := a.queueRequest(c, sid)
	compact := a.compaction(session)
	work := compact.action(session)
	manualCompaction := work != nil && work.State.Active()
	attachmentsReady := a.preview || a.draftAttachmentsReady(targetRef)
	canCompose := func() bool {
		return !waitingForSession && connected && readyPhase && !session.ContextChanged && !a.draftSaveFailed() && attachmentsReady && !firstPending && !m.HasPendingInputForSession(sid) && !m.PermissionChangePending(sid) && queueEdit.ID == "" && !editor.pending() && !editor.attachmentMenuOpen && m.HasDraftContent(key)
	}
	canSubmit := func() bool {
		return canCompose() && ((!runtimeBlocked && !modelUnavailable) || mobileCompactCommand(m.Drafts[key]))
	}
	canStop := active && !stopping && connected && (a.preview || ready.Capabilities.Interrupt)
	stopTurn := func() {
		if canStop && editor.current(a, parent) {
			a.stopSession(sid)
		}
	}
	canSteer := func() bool {
		_, goalDraft := domain.GoalCommand(m.Drafts[key])
		if !active || stopping || manualCompaction || goalDraft || mobileCompactCommand(m.Drafts[key]) || !canCompose() ||
			!ready.Capabilities.Steer || m.ActiveTurnForSession(sid) == "" ||
			(session.Config.Model != "" && session.Config.Model != config.Model) {
			return false
		}
		// A catalog refresh can retire a model while the old process still
		// accepts input for the turn it is executing.
		if live, ok := ready.Sessions[sid]; ok && live.ID == targetRef.harness {
			return live.State == domain.RuntimeReady && live.Capabilities.Steer
		}
		return ready.State == domain.RuntimeReady && !modelUnavailable
	}
	submit := func(steer bool) {
		if !editor.current(a, parent) {
			return
		}
		if steer && canSteer() || !steer && canSubmit() {
			a.submit(steer, editor)
		}
	}
	canSaveQueue := func() bool {
		return connected && !a.draftSaveFailed() && attachmentsReady && !queue.busy && !editor.pending() &&
			m.HasDraftContent(key) && editableQueueItem(m.Details[sid].Queue, queueEdit.ID)
	}
	saveQueue := func() {
		if editor.current(a, parent) && canSaveQueue() {
			a.saveQueueEdit(parent, session, editor, queue)
		}
	}
	width, inset, topInset, bottomInset := float32(conversationComposerWidth), float32(conversationComposerInset), float32(4), float32(0)
	_, _, covered, _ := c.SafeArea()
	visibleCover := covered * c.Zoom()
	keyboard := mobileclient.ComposerKeyboardVisible(visibleCover)
	root := a.splitRoot()
	var parentHandle uintptr
	if parent != nil {
		parentHandle = parent.NativeHandle()
	}
	dismissed := !home && !keyboard && editor.keyboardVisible && parentHandle != 0 && root.composerKeyboardDismissed == parentHandle
	if keyboard && editor.focused {
		editor.keyboardVisible = true
	}
	if dismissed {
		root.composerKeyboardDismissed = 0
		editor.keyboardVisible = false
	} else if !keyboard && parentHandle != 0 && root.composerKeyboardDismissed == parentHandle {
		root.composerKeyboardDismissed = 0
	}
	motion := root.keyboardMotion
	moving := !home && motion.Moving
	wasTracking := editor.trackingKeyboard
	editor.trackingKeyboard = moving && (editor.focused || editor.keyboardVisible || dismissed || wasTracking)
	if home {
		width, inset, topInset, bottomInset = draftComposerWidth, 12, 2, composerBottomGap
	} else {
		// The keyboard extends past the bottom system bar. Keep this gap in
		// the dock so the last message follows the same geometry.
		bottomInset = composerBottomGap / c.Zoom() * min(1, max(0, (visibleCover-40)/60))
	}
	// Let scrollable panels give up height before the fixed input surface.
	mobileContent(c, width).MinHeight(0).PassThrough().Padding(topInset, inset, bottomInset).Gap(composerPanelGap).Children(func() {
		if !home && !waitingForSession {
			a.requestPanels(c, parent, sid, "", false)
			a.recoveryControls(c, parent, session, editor)
			if session.ContextChanged {
				a.branchContextNotice(c.Key("branch-context"), parent, session, editor, right, connected)
			}
			a.goalControl(c.Key("session-goal"), parent, session)
			referencePanelOpen := editor.query.Marker != 0 && editor.query != editor.dismissed
			// While the inline editor owns the keyboard, give its actions room above
			// the ordinary composer. The queue resumes drawing as soon as focus leaves.
			if !keyboard || editor.focused || m.HistoryEdits[sid].ItemID == "" {
				a.queue(c, parent, session, editor, queue, !isTablet() && keyboard && referencePanelOpen)
			}
			compNoticeFrame := ui.Column(c.Key("compaction-notice-presence:" + sid)).FillWidth().Clip().Shrink(0)
			type compNoticeSnap struct {
				message string
				unknown bool
			}
			retainedComp := ui.Local(compNoticeFrame, "state", func() compNoticeSnap { return compNoticeSnap{} })
			if compact.message != "" {
				*retainedComp = compNoticeSnap{message: compact.message, unknown: compact.phase == mobileCompactionUnknown}
			}
			mobilePanelPresence(c, compNoticeFrame, compact.message != "", mobileReplyFade, func(c *ui.Context) {
				snap := *retainedComp
				if snap.message == "" {
					return
				}
				ui.Row(c.Key("compaction-notice")).AlignItems(ui.Center).Gap(6).Children(func() {
					label(c, snap.message, 12, p.warning).Grow(1).MinWidth(0)
					if snap.unknown {
						action(c, "核对压缩结果", func() { a.queryCompaction(session, compact) }).KeepFocus().Disabled(!m.Connected).PaddingX(2)
					}
				})
			})
		}
		for _, submission := range uncertain {
			a.operationReceipt(c.Key(submission.OperationID), parent, submission)
		}
		stopErrVisible := stop != nil && stop.err != ""
		stopProgVisible := !stopErrVisible && stopping && stop.turn == ""
		stopFrame := ui.Column(c.Key("stop-feedback-presence:" + sid)).FillWidth().Clip().Shrink(0)
		type stopSnap struct {
			errMsg  string
			problem string
			prog    bool
		}
		retainedStop := ui.Local(stopFrame, "state", func() stopSnap { return stopSnap{} })
		if stopErrVisible {
			msg := stop.problem
			if msg == "" {
				msg = stop.err
			}
			*retainedStop = stopSnap{errMsg: msg, problem: stop.problem}
		} else if stopProgVisible {
			*retainedStop = stopSnap{prog: true}
		}
		mobilePanelPresence(c, stopFrame, stopErrVisible || stopProgVisible, mobileReplyFade, func(c *ui.Context) {
			snap := *retainedStop
			if snap.errMsg != "" {
				mobileInlinePanel(c.Key("stop-feedback")).Padding(2, panelInset).Children(func() {
					ui.Row(c).MinHeight(mobileTapSize(c)).AlignItems(ui.Center).Gap(6).Children(func() {
						label(c, snap.errMsg, captionTextSize, p.warning).Role(ui.RoleStatus).Grow(1)
						if snap.problem == "停止结果待确认" {
							if !m.Connected {
								action(c, "重新连接", a.retryConnection).KeepFocus()
							}
						} else {
							action(c, "重试停止", func() { a.stopSession(sid) }).Disabled(!m.Connected).KeepFocus()
						}
					})
				})
			} else if snap.prog {
				mobileProgressRow(c, "正在停止…", nil, true, nil)
			}
		})
		if len(uncertain) == 0 {
			a.composerOperationError(c.Key("operation-error"), parent, editor, !right || a.isParallelPane())
		}
		prepFrame := ui.Column(c.Key("preparing-attachment-presence:" + key)).FillWidth().Clip().Shrink(0)
		mobilePanelPresence(c, prepFrame, editor.preparingAttachment, mobileReplyFade, func(c *ui.Context) {
			mobileProgressRow(c.Key("preparing-attachment"), "正在处理附件…", nil, true, nil)
		})
		attachErrFrame := ui.Column(c.Key("attachment-error-presence:" + key)).FillWidth().Clip().Shrink(0)
		retainedAttachErr := ui.Local(attachErrFrame, "err", func() string { return "" })
		if editor.attachmentError != "" {
			*retainedAttachErr = editor.attachmentError
		}
		mobilePanelPresence(c, attachErrFrame, editor.attachmentError != "", mobileReplyFade, func(c *ui.Context) {
			msg := *retainedAttachErr
			if msg == "" {
				return
			}
			mobileInlinePanel(c.Key("attachment-error-bar")).Padding(2, panelInset).Shrink(0).Children(func() {
				ui.Row(c).MinHeight(mobileTapSize(c)).AlignItems(ui.Center).Gap(6).Children(func() {
					label(c.Key("attachment-error"), msg, captionTextSize, p.warning).Grow(1).MinWidth(0).Role(ui.RoleStatus)
					iconButton(c.Key("dismiss-attachment-error"), "关闭附件提示", closeSymbol, 13, func() {
						editor.attachmentError = ""
						a.refresh()
					}).KeepFocus()
				})
			})
		})
		queueEditFrame := ui.Column(c.Key("queue-edit-banner-presence:" + sid)).FillWidth().Clip().Shrink(0)
		mobilePanelPresence(c, queueEditFrame, queueEdit.ID != "", mobileReplyFade, func(c *ui.Context) {
			mobileInlinePanel(c.Key("queue-edit-banner")).Padding(6, panelInset).Shrink(0).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
					ui.Icon(c, pencilSymbol).Size(13, 13).TextColor(p.secondary).PassThrough()
					oneLine(c, "正在编辑待发消息", captionTextSize, p.secondary).Grow(1).MinWidth(0)
				})
			})
		})
		if saveFailed {
			a.draftSaveRecovery(c.Key("draft-save"), parent, editor)
		}
		if connected && readyPhase && runtimeBlocked && !a.agentReadinessPending() {
			a.composerRuntimeStatus(c.Key("runtime-status"), parent, editor, ready.State, active)
		}
		if !home {
			limit, item := conversationui.ComposerWarning(m.Details[sid], m.UsageLimitForSession(sid, c.Now()), m.Readiness.HarnessKind(m.Details[sid].Session.HarnessID))
			canRetry := func() bool {
				return connected && readyPhase && !firstPending && !a.draftSaveFailed() && m.CanRetryMessage(sid)
			}
			var retry func(ui.Rect)
			if (limit.ID != "" || item != "") && canRetry() {
				retry = func(button ui.Rect) {
					current, currentItem := conversationui.ComposerWarning(m.Details[sid], m.UsageLimitForSession(sid, c.Now()), m.Readiness.HarnessKind(m.Details[sid].Session.HarnessID))
					if !editor.current(a, parent) || !canRetry() || current.ID != limit.ID || currentItem != item {
						return
					}
					in, err := m.BeginRetryMessage(sid)
					if err != nil {
						m.Error = err.Error()
						return
					}
					size := float32(m.Preferences.ReplySize) * c.Preferences().TextScale
					width, _ := c.MeasureText(0, ui.Span{Text: in.Text, Font: c.Theme().Font, Size: size})
					source := conversationui.MessageFlightOrigin(button, width+2*mobileUserBubbleInsetX, size*transcriptLeading+2*mobileUserBubbleInsetY)
					a.presentAndDeliverSubmission(editor, in, "session.submit", "", source)
				}
			}
			conversationui.ComposerNotice(c.Key("usage-limit:"+key), limit, item, p.panel, p.ink, p.secondary, c.Preferences().TextScale, 52, 0, mobileTapSize(c), retry)
			if !waitingForSession {
				a.mobileContextUsageStrip(c.Key("context-quota"), session)
				var suggestion string
				if !active && draftText == "" && m.PromptSuggestions != nil &&
					m.HistoryEdits[sid].ItemID == "" && a.activeHistoryVisual(sid) == nil {
					suggestion = strings.TrimSpace(m.PromptSuggestions[sid])
				}
				suggestFrame := ui.Column(c.Key("prompt-suggestion-presence:" + sid)).FillWidth().Clip().Shrink(0)
				retainedSuggestion := ui.Local(suggestFrame, "suggestion", func() string { return "" })
				if suggestion != "" {
					*retainedSuggestion = suggestion
				}
				mobilePanelPresence(c, suggestFrame, suggestion != "", mobileReplyFade, func(c *ui.Context) {
					text := *retainedSuggestion
					if text == "" {
						return
					}
					mobileButton(c.Key("prompt-suggestion"), "填入建议："+text, func() {
						if !editor.current(a, parent) {
							return
						}
						prevLen := editor.Doc.Text().Len()
						editor.Doc.Edit(func(edit *richtext.Edit) {
							edit.ReplaceString(0, prevLen, text, richtext.Attributes{})
							caret := utf8.RuneCountInString(text)
							edit.Select(caret, caret)
						})
						if editor.Publish(m, key) {
							a.save()
							a.refresh()
						}
					}).FillWidth().MinHeight(36).Padding(6, 10).Radius(panelRadius).Background(p.panel).Border(1, p.line).
						AlignItems(ui.Center).Justify(ui.Start).Gap(6).KeepFocus().Children(func() {
						oneLine(c.Key("suggest-badge"), "建议", mobileToolTextSize, p.secondary).FontWeight(500).Shrink(0)
						oneLine(c.Key("suggest-text"), text, captionTextSize, p.ink).Grow(1).MinWidth(0)
					})
				})
			}
		}
		if !home {
			a.mobileSideChatPanel(c, sid)
		}
		a.mobileQuoteTray(c, parent, editor)
		a.pathAttachmentPanel(c, parent, editor)
		a.draftReferences(c, parent, editor)
		editor.referencePanel(a, c, parent)
		needsSpace := editor.Doc.Text().Len() != 0 || len(editor.VisibleAttachments(m, key)) != 0 || queueEdit.ID != "" || modelUnavailable
		expanded := needsSpace || editor.focused
		usingKeyboardMotion := editor.trackingKeyboard && motion.Morphing && motion.Peak > motion.Bottom
		if !usingKeyboardMotion || needsSpace {
			editor.keyboardTransition = mobileclient.ComposerKeyboardTransition{}
		}
		var keyboardProgress *float32
		if !home && !needsSpace && (editor.trackingKeyboard || wasTracking || dismissed || keyboard && editor.focused) {
			progress := float32(0)
			switch {
			case usingKeyboardMotion:
				progress = editor.keyboardTransition.Progress(visibleCover, motion.Bottom, motion.Peak)
			case expanded:
				progress = 1
			}
			keyboardProgress = &progress
		}
		send := &editor.sendScroll
		releasing := send.operation != "" && !send.queued && send.started && send.progress < 1
		if editor.queueMotion.editID != queueEdit.ID {
			editor.queueMotion.editID = queueEdit.ID
			editor.queueMotion.composerHeightUntil = c.Now().Add(mobileQueueArrivalDuration)
		}
		queueResize := c.Now().Before(editor.queueMotion.composerHeightUntil) || queueEdit.ID != ""
		surface, geometry := mobileComposerSurface(c, key, home, expanded, send, keyboardProgress, queueResize)
		growth := mobileComposerExtraHeight(c, surface, editor, draftText, geometry.EditorHeight,
			geometry.ControlsProgress, queueResize)
		geometry.Height += growth
		geometry.EditorHeight += growth
		geometry.ControlsY += growth
		surface.Height(geometry.Height)
		if !home {
			if list := a.history[sid]; releasing && list != nil {
				// Aim the sent or steered message past the parts of the dock closing with it.
				settledProgress := float32(0)
				if expanded {
					settledProgress = 1
				}
				settled := mobileclient.ComposerGeometry(settledProgress, false, composerLineHeight(c), mobileTapSize(c))
				list.EndOverlayRelease += max(0, geometry.Height-settled.Height)
			}
		}
		surface.DrawOver(func(_ *ui.Painter, r ui.Rect) { editor.sendScroll.composerBounds = r })
		if editor.sendScroll.workspace != "" && editor.sendScroll.started && editor.sendScroll.composerSource.W > 0 && !c.Preferences().ReduceMotion {
			surface.Transition(ui.ElementTransition{From: &editor.sendScroll.composerSource, Duration: 400 * time.Millisecond,
				Ease: mobileComposerMotionEase, Position: true, Size: true})
		}
		if dismissed && editor.focused {
			surface.Focus(ui.FocusOptions{PreventScroll: true}).FocusRing(false)
		}
		surface.Children(func() {
			placeholder := "发消息…"
			if home {
				harness := "Agent"
				for _, entry := range m.Readiness.Harnesses {
					if entry.ID == m.HarnessID() && entry.Name != "" {
						harness = entry.Name
						break
					}
				}
				placeholder = "与 " + harness + " 一起工作…"
			}
			if send.hidingPlaceholder() {
				placeholder = ""
			}
			ui.Column(c).Margin(geometry.TextTop, geometry.TextRight, 0, geometry.TextInset).
				Padding(mobileclient.ComposerEditorPadding, 4).Height(geometry.EditorHeight).Children(func() {
				title := "消息"
				if right {
					title = "右侧会话草稿"
				}
				editor.field(a, c, parent, title, placeholder, waitingForSession, 0, func(steer bool) {
					if queueEdit.ID != "" && !steer {
						saveQueue()
					} else {
						submit(steer)
					}
				})
			})
			ui.Row(c).Absolute().Left(mobileclient.ComposerControlInset).Right(mobileclient.ComposerControlInset).
				Top(geometry.ControlsY).Height(mobileTapSize(c)).AlignItems(ui.Center).Gap(mobileclient.ComposerControlGap).PassThrough().Children(func() {
				attachmentSize := float32(17)
				if home {
					attachmentSize = 12
				}
				attachmentTitle := "添加附件"
				if right {
					attachmentTitle = "添加右侧附件"
				}
				a.composerAttachmentMenu(c, parent, editor, attachmentTitle, attachmentSize).Disabled(waitingForSession).DimDisabled(false)
				options := c.Key("run-controls")
				row := ui.Row(options).Grow(1).MinWidth(0).AlignItems(ui.Center).Gap(mobileclient.ComposerControlGap).
					Opacity(geometry.ControlsOpacity).PassThrough()
				ui.Inert(row, waitingForSession || geometry.ControlsOpacity < 1)
				row.Children(func() {
					a.runControls(options, parent, editor, ready, config, modelUnavailable, home, right)
				})
				switch {
				case queueEdit.ID != "":
					action(c, "取消", func() { m.CancelQueueEdit(sid); a.save() }).KeepFocus().Disabled(queue.busy)
					sendButton(c.Key("running-action"), "保存待发消息", checkSymbol, home, !canSaveQueue(), saveQueue).KeepFocus()
				case !active && mobileCompactCommand(m.Drafts[key]):
					title := "执行压缩命令"
					if right {
						title = "执行右侧压缩命令"
					}
					sendButton(c.Key("running-action"), title, sendSymbol, home, !canSubmit(), func() { submit(false) })
				case (sending || !home && !active && !stopping && editor.sendScroll.awaitingTurn || firstPending && !firstUncertain) && connected:
					title := "正在发送"
					if right {
						title = "正在发送右侧消息"
					}
					sendButton(c.Key("running-action"), title, nil, home, true, nil)
				case active && !stopping && (saveFailed || session.ContextChanged || runtimeBlocked && !canSteer() ||
					!m.HasDraftContent(key) || session.Status == domain.ExecutionStarting && m.HasPendingInputForSession(sid)):
					title := "停止"
					if right {
						title = "停止右侧回复"
					}
					sendButton(c.Key("running-action"), title, stopSymbol, home, !canStop, stopTurn)
				case active && !stopping && (canStop || ready.Capabilities.Steer):
					title := "发送选项"
					if right {
						title = "右侧发送选项"
					}
					isCompact := mobileCompactCommand(m.Drafts[key])
					canQueueDraft := canSubmit() && !isCompact
					sendButton(c.Key("running-action"), title, sendSymbol, home, !canQueueDraft && !canSteer() && !canStop, nil).Menu(func(menu *ui.Menu) {
						if ready.Capabilities.Steer && menu.Item("立即介入").Disabled(!canSteer()).Chosen() {
							submit(true)
						}
						queueItem := menu.Item("加入队列").Disabled(!canQueueDraft)
						if isCompact {
							queueItem.Subtitle("等待当前轮完成后再执行 /compact")
						}
						if queueItem.Chosen() {
							submit(false)
						}
						if menu.Item("停止当前").Disabled(!canStop).Chosen() {
							stopTurn()
						}
					})
				default:
					title := "发送"
					if right {
						title = "发送右侧消息"
					}
					if active && (!stopping || m.HasDraftContent(key)) || session.Goal.Active() || len(m.Details[sid].Queue.Items) > 0 {
						title = "加入待发队列"
						if right {
							title = "加入右侧待发队列"
						}
					}
					awaitingCompaction := compact.phase == mobileCompactionSending && !active
					sendButton(c.Key("running-action"), title, sendSymbol, home, !canSubmit() || awaitingCompaction, func() { submit(false) })
				}
			})
		})
	})
}

func sendButton(c *ui.Context, title string, symbol *ui.SVG, home, disabled bool, onClick func()) ui.Element {
	p := palette(c)
	size, glyph := tapSize, float32(17)
	fill, ink := p.ink, p.canvas
	if home {
		size, glyph = 30, 14
		if disabled {
			fill, ink = p.selected, p.secondary
		}
	}
	button := mobileButton(c, title, onClick).KeepFocus().Size(mobileTapSize(c), mobileTapSize(c)).Shrink(0).
		AlignItems(ui.Center).Justify(ui.Center).Disabled(disabled).DimDisabled(!home)
	if symbol == sendSymbol {
		symbol = composerSendSymbol
	}
	var arrow float32
	if !home && (symbol == stopSymbol || symbol == composerSendSymbol) {
		target := float32(0)
		if symbol == composerSendSymbol {
			target = 1
		}
		arrow = button.AnimateWith("action-glyph", target, 200*time.Millisecond, ui.EaseInOut)
		if arrow == 0 {
			symbol = stopSymbol
		} else if arrow == 1 {
			symbol = composerSendSymbol
		}
	}
	return button.Children(func() {
		ui.Column(c).Size(size, size).Radius(size / 2).AlignItems(ui.Center).Justify(ui.Center).Background(fill).
			PassThrough().Children(func() {
			switch {
			case arrow > 0 && arrow < 1:
				ui.Box(c).Size(glyph, glyph).PassThrough().DrawOver(func(p *ui.Painter, r ui.Rect) {
					drawComposerActionMorph(p, r, ink, arrow)
				})
			case symbol == nil:
				ui.Spinner(c).Size(glyph, glyph).TextColor(ink).PassThrough()
			default:
				ui.Icon(c, symbol).Size(glyph, glyph).TextColor(ink).PassThrough()
			}
		})
	})
}

func (a *mobileApp) toolStopFooter(c *ui.Context, parent *mygo.Window, sid string, turn domain.Turn, receipt mobileclient.ReplyReceipt,
	historyActions, previewTail bool, stop *mobileSessionStop, motion *mobileToolStopMotion) bool {
	isPending := stop != nil && stop.pending() && stop.turn == turn.ID && (stop.toolGroup != "" || stop.duringTool)
	if motion != nil && motion.stop.turn != turn.ID {
		motion = nil
	}
	if !isPending && (motion == nil || turn.Status != domain.ExecutionInterrupted) {
		return false
	}
	font := mobileStatusFont(c, mobileToolTextSize)
	lineHeight := mobileStatusLineHeight(font)
	frame := ui.Column(c.Key("interrupted-reply-footer")).FillWidth().Clip()
	opacity := float32(1)
	measuredHeight := ui.Local(frame, "natural-height", func() float32 { return 0 })
	animatingStop := false
	if motion != nil {
		p := motion.fraction(c.Now())
		if p < 1 {
			animatingStop = true
			height := lineHeight
			if !isPending {
				height = max(height, *measuredHeight)
				if !previewTail {
					height = max(height, mobileTapSize(c))
				}
			}
			frame.Height(height * p)
		}
		opacity = max(0, (p-.25)/.75)
	}
	if !animatingStop && !c.Preferences().ReduceMotion {
		frame.Transition(ui.ElementTransition{Height: true, Duration: mobileReplyFade, Ease: ui.EaseOut})
	}
	frame.Children(func() {
		body := ui.Column(c.Key("natural-content")).FillWidth().Shrink(0).DrawOver(func(_ *ui.Painter, r ui.Rect) {
			*measuredHeight = r.H
		})
		if opacity < 1 {
			body.Opacity(opacity)
		}
		body.Children(func() {
			if isPending {
				row := ui.Row(c.Key("tool-stop")).MinHeight(lineHeight).AlignItems(ui.Baseline)
				if !c.Preferences().ReduceMotion && motion == nil {
					row.Transition(ui.ElementTransition{Duration: mobileReplyFade, Ease: ui.EaseOut, Enter: &ui.Motion{Opacity: 0}})
				}
				row.Children(func() {
					oneLine(c, "正在停止", mobileToolTextSize, palette(c).secondary).Font(font.Family).FixedLineHeight(lineHeight).Label("回复状态：正在停止")
				})
				return
			}
			a.replyFooter(c, parent, sid, turn, receipt, historyActions, "已停止", previewTail)
		})
	})
	return true
}

func (a *mobileApp) turnReceipt(c *ui.Context, parent *mygo.Window, sid string, turn domain.Turn, receipt mobileclient.ReplyReceipt, requests []domain.PendingRequest, items []domain.Item,
	historyActions, holding, toolsShowProgress, previewTail bool, caption string, sweepPhase time.Time, showLiveTurn bool) {
	if holding {
		mobileReplyProgress(c, "正在回复", turn.StartedAt, turn.CompletedAt, true, sweepPhase)
		return
	}
	if turn.Status.Active() {
		if turn.Retry != nil {
			mobileTurnRetryBanner(c, turn.Retry)
		}
		if !showLiveTurn {
			a.disconnectedReplyProgress(c)
			return
		}
		if !toolsShowProgress {
			status, start, live := a.liveTurnStatus(sid, turn, requests, items, showLiveTurn)
			if live && caption != "" {
				status = caption
			}
			if status != "" {
				mobileReplyProgress(c, status, start, nil, live, sweepPhase)
			}
		}
		return
	}
	if turn.StopReason != "" {
		mobileTurnStopNotice(c.Key("turn-stop"), turn)
		if turn.Presentation == "compaction" {
			return
		}
	}
	status := ""
	failed := false
	switch turn.Status {
	case domain.ExecutionCompleted:
		status = "已完成"
	case domain.ExecutionInterrupted:
		if turn.StopReason == "" {
			status = "已停止"
		}
	case domain.ExecutionFailed:
		failed = true
		status = "本轮失败"
		if turn.UsageLimit != nil {
			status = "用量耗尽"
		}
	case domain.ExecutionAbandoned:
		status = "已结束 · 结果未确认"
	default:
		status = "执行状态待核实"
	}
	a.replyFooter(c, parent, sid, turn, receipt, historyActions, status, previewTail)
	if failed && turn.Failure != nil {
		mobileTurnFailureCard(c, turn.Failure)
	} else if failed && turn.Error != "" && turn.UsageLimit == nil {
		label(c, turn.Error, captionTextSize, palette(c).warning).Selectable()
	}
}

const waitingForRequest = "等待处理"

func mobileReplyProgress(c *ui.Context, status string, start, finish *time.Time, live bool, sweepPhase ...time.Time) {
	var sharedPhase time.Time
	if len(sweepPhase) > 0 {
		sharedPhase = sweepPhase[0]
	}
	font := mobileStatusFont(c, mobileToolTextSize)
	mobileProgressRowSized(c, status, start, sharedPhase, live, mobileToolTextSize, func(sweep *mobileToolSweep) {
		if start != nil && !start.IsZero() {
			clock := c.Key("elapsed")
			slot := ui.Row(clock).Shrink(0).Transition(mobileFeedbackFade(120 * time.Millisecond))
			slot.Children(func() { mobileClock(clock, *start, finish, font, sweep) })
		}
	})
}

func mobileProgressRow(c *ui.Context, status string, started *time.Time, live bool, details func(*mobileToolSweep)) {
	mobileProgressRowSized(c, status, started, time.Time{}, live, captionTextSize, details)
}

func mobileProgressRowSized(c *ui.Context, status string, started *time.Time, sweepPhase time.Time, live bool, textSize float32, details func(*mobileToolSweep)) {
	p := palette(c)
	font := mobileStatusFont(c, textSize)
	minH := float32(transcriptMetadataHeight)
	gap := float32(6)
	if textSize == mobileToolTextSize {
		minH = mobileStatusLineHeight(font)
		gap = mobileToolSummaryGap
	}
	ui.Row(c).MinHeight(minH).AlignItems(ui.Center).Children(func() {
		line := c.Key("line")
		row := ui.Row(line).MinWidth(0).MinHeight(minH).AlignSelf(ui.Start).Shrink(1).Gap(gap).AlignItems(ui.Baseline)
		var sweep *mobileToolSweep
		if live {
			phase := *ui.Local(row, "progress-sweep-start", c.Now)
			if !sweepPhase.IsZero() {
				phase = sweepPhase
			} else if started != nil && !started.IsZero() {
				phase = *started
			}
			sweep = newMobileToolSweep(line, row, phase)
		}
		row.Children(func() {
			if live {
				mobileToolStatusDotAt(line.Key("status-dot"), status, font, sweep, sweepPhase)
			} else if status == waitingForRequest {
				transcriptStatusDot(line.Key("status-dot"), status, font, p.warning, false)
			}
			sweep.captionSized(line.Key("status"), status, textSize, ui.ContentTransition{Animation: &ui.Animation{Duration: mobileReplyFade, Ease: ui.EaseOut}})
			if details != nil {
				details(sweep)
			}
		})
	})
}

func mobileClock(c *ui.Context, start time.Time, finish *time.Time, font ui.Font, sweep *mobileToolSweep) {
	metrics := ui.ShapeText("国", font, 0).Lines()[0]
	conversationui.IndicatorClock(c, start, finish, conversationui.IndicatorClockStyle{
		Font:    font,
		Metrics: conversationui.IndicatorMetrics{Ascent: metrics.Ascent, Descent: metrics.Descent, LineHeight: mobileStatusLineHeight(font)},
		Ink:     palette(c).secondary,
		Label:   "本轮计时，开始于 " + start.Local().Format("15:04:05"),
		Paint:   sweep.text,
	})
}

func liveEmptyReasoningItem(items []domain.Item, turnID string) (domain.Item, bool) {
	if turnID == "" {
		return domain.Item{}, false
	}
	var latest *domain.Item
	for i := len(items) - 1; i >= 0; i-- {
		item := items[i]
		if item.TurnID != turnID || item.WorkID != "" {
			continue
		}
		eligible := item.Kind == "tool" ||
			item.Kind == "assistant" && !(item.Final && domain.HistorySpacer(item)) && (item.ActivityOrder > 0 || strings.TrimSpace(item.Text) != "") ||
			item.Kind == "activity" && item.Presentation == "compaction" ||
			domain.ReasoningSummary(item)
		if eligible && (latest == nil || item.ActivityOrder > latest.ActivityOrder) {
			latest = &items[i]
		}
	}
	if latest != nil && domain.ReasoningSummary(*latest) && !latest.Final && domain.HistorySpacer(*latest) {
		return *latest, true
	}
	return domain.Item{}, false
}

func (a *mobileApp) liveTurnStatus(sid string, turn domain.Turn, requests []domain.PendingRequest, items []domain.Item, showLiveTurn bool) (string, *time.Time, bool) {
	if !showLiveTurn {
		return "", nil, false
	}
	waiting := func(r domain.PendingRequest) bool {
		return r.SessionID == sid && r.WorkID == "" && (r.TurnID == "" || r.TurnID == turn.ID) && pendingRequest(r)
	}
	if slices.ContainsFunc(requests, waiting) || slices.ContainsFunc(a.model.Snapshot.PendingRequests, waiting) {
		return waitingForRequest, nil, false
	}
	latest := mobileclient.LatestTurnActivity(items, turn.ID)
	start := turn.StartedAt
	for _, item := range slices.Backward(items) {
		if item.TurnID != turn.ID {
			continue
		}
		if start != nil && item.Kind == "user" && (item.Status == "" || item.Status == "sent") && item.SentAt != nil && item.SentAt.After(*start) {
			start = item.SentAt
		}
	}
	status := "进行中"
	if turn.Status == domain.ExecutionStarting {
		status = "正在准备"
	}
	if latest != nil && !latest.Final {
		switch latest.Kind {
		case "assistant":
			status = "正在回复"
		case "tool":
			status = "正在执行工具"
			if latest.Presentation == "command" || latest.Presentation == "" {
				status = "正在执行命令"
			}
		case "reasoning", "activity":
			if domain.ReasoningSummary(*latest) {
				status = "正在思考"
			} else if domain.ContextCompaction(*latest) {
				status = "正在压缩上下文"
			}
		}
	}
	return status, start, true
}

func footerMetadataHeight(c *ui.Context) float32 {
	_, height := c.MeasureText(0, ui.Span{Text: "用时 00:00", Size: captionTextSize * c.Preferences().TextScale})
	return max(transcriptMetadataHeight, height)
}

func footerMetadata(c *ui.Context) ui.Element {
	return ui.Row(c).MinHeight(footerMetadataHeight(c)).AlignItems(ui.Center).PassThrough()
}

func footerLabel(c *ui.Context, text string) {
	footerMetadata(c).Children(func() {
		oneLine(c, text, captionTextSize, palette(c).secondary).PassThrough().
			ContentTransition(ui.ContentTransition{Numeric: true, Animation: &mobileTitleMotion})
	})
}

func footerClock(c *ui.Context, stamp *time.Time, unknownLabel string) {
	text := "—"
	valid := stamp != nil && !stamp.IsZero()
	if valid {
		text = stamp.Local().Format("15:04")
	}
	footerMetadata(c).Children(func() {
		clock := oneLine(c, text, captionTextSize, palette(c).secondary).Font("monospace").PassThrough().ContentTransition(ui.ContentTransition{Numeric: true, Animation: &mobileTitleMotion})
		if !valid {
			clock.Label(unknownLabel)
		}
	})
}

func messageFooter(c *ui.Context, trailing bool) ui.Element {
	row := ui.Row(c).AlignItems(ui.Start).Wrap().GapX(footerElementGap).GapY(transcriptItemGap)
	if trailing {
		return row.AlignSelf(ui.End).MaxWidthPercent(100)
	}
	return row.FillWidth()
}

type footerAction struct {
	title    string
	icon     *ui.SVG
	copy     string
	click    func()
	disabled bool
}

func footerActionWidth(c *ui.Context) float32 {
	return footerActionSize / min(1, c.Zoom())
}

func footerActions(c *ui.Context, previewTail, atEnd bool, actions ...footerAction) {
	// User-message actions share the space beside the bubble while retaining a full vertical hit area.
	actionWidth := footerActionWidth(c)
	edgeInset := (actionWidth - footerIconSize) / 2
	lineHeight := footerMetadataHeight(c)
	targetHeight := max(mobileTapSize(c), lineHeight)
	if previewTail {
		// The preview is tapped as a card. Its last row needs only the visible footer line.
		targetHeight = lineHeight
	}
	padding := targetHeight - lineHeight
	// Preserve full targets while reserving only six points for the space
	// they share with adjacent transcript rows.
	touchOverflow := max(0, (padding-6)/2)
	if atEnd {
		touchOverflow = padding / 2
	}
	ui.Row(c).Shrink(0).Margin(-touchOverflow, -edgeInset).Children(func() {
		for _, action := range actions {
			footerActionButton(c.Key(action.title), actionWidth, targetHeight, action).
				Padding(touchOverflow, 0, padding-touchOverflow)
		}
	})
}

func footerActionButton(c *ui.Context, width, height float32, action footerAction) ui.Element {
	activate := action.click
	var copied *mobileCopyFeedback
	button := mobileButton(c, action.title, nil).MinHeight(height).Size(width, height).Shrink(0).
		AlignItems(ui.Center).Justify(ui.Center).Disabled(action.disabled)
	if action.copy != "" {
		copied = ui.Local(button, "copy-feedback", func() mobileCopyFeedback { return mobileCopyFeedback{} })
		if copied.pending {
			copied.pending = false
			copied.until = c.Now().Add(2 * time.Second)
		}
		activate = func() {
			action.click()
			mygo.Haptics.Light()
			copied.pending = true
		}
	}
	if activate != nil {
		button.OnClick(activate)
	}
	button.Children(func() {
		glyph, copiedNow := action.icon, copied != nil && c.Now().Before(copied.until)
		if copiedNow {
			glyph = checkSymbol
			c.After(copied.until.Sub(c.Now()))
		}
		alignedSymbol(c.Key(copiedNow), glyph, "00:00", mobileStatusFont(c, captionTextSize), footerIconSize, palette(c).secondary).
			Transition(mobileFeedbackFade(120 * time.Millisecond))
	})
	return button
}

func copyFooterAction(title, text string) footerAction {
	return footerAction{title: title, icon: copySymbol, copy: text, click: func() { mygo.Clipboard.WriteText(text) }}
}

func userMessageFooter(c *ui.Context, text string, stamp *time.Time, failed bool, edit func(), canEdit, previewTail bool, opacity float32) {
	footer := messageFooter(c, true).Margin(transcriptItemGap, 0, 0).Padding(0, transcriptItemGap, 0, (footerActionWidth(c)-footerIconSize)/2).Justify(ui.End)
	if opacity < 1 {
		footer.Opacity(opacity)
		ui.Inert(footer, true)
	}
	footer.Children(func() {
		if failed {
			footerMetadata(c).Children(func() {
				oneLine(c, "未送达", captionTextSize, palette(c).danger).PassThrough()
			})
		}
		copy := copyFooterAction("复制消息", text)
		if edit == nil {
			footerActions(c, previewTail, false, copy)
		} else {
			footerActions(c, previewTail, false, footerAction{title: "编辑消息", icon: pencilSymbol, click: edit, disabled: !canEdit}, copy)
		}
		footerClock(c, stamp, "发送时间未知")
	})
}

func mobileElapsed(milliseconds int64) string {
	seconds := max(0, milliseconds/1000)
	if seconds < 60 {
		return fmt.Sprintf("%d 秒", seconds)
	}
	if seconds < 3600 {
		return fmt.Sprintf("%d 分 %02d 秒", seconds/60, seconds%60)
	}
	return fmt.Sprintf("%d 小时 %02d 分", seconds/3600, seconds/60%60)
}
