package main

import (
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/conversationui"
	"shioji/internal/domain"
	"shioji/internal/mobileclient"
)

const connectionNoticeBusyDelay = mobileclient.ReconnectGraceWindow

func (a *mobileApp) connectionPhase() app.ConnectionPhase {
	phase := a.model.ConnectionPhase
	if !a.model.Connected && phase == app.ConnectionIdle {
		if a.model.ConnectionError != "" || a.preview {
			return app.ConnectionUnavailable
		}
		return app.ConnectionOpening
	}
	return phase
}

type mobileConnectionPresentation struct {
	phase   app.ConnectionPhase
	tailnet deviceTailnetAvailability
}

func (s mobileConnectionPresentation) recovering() bool {
	return isMobileTransientPhase(s.phase)
}

func (s mobileConnectionPresentation) label() string {
	if s.tailnet == deviceTailnetStarting {
		return "正在连接 Tailnet"
	}
	return mobileConnectionLabel(s.phase)
}

func (a *mobileApp) connectionPresentation(c *ui.Context) mobileConnectionPresentation {
	state := mobileConnectionPresentation{phase: a.connectionPhase()}
	if a.model.Connected || state.phase == app.ConnectionWorkerUnavailable || state.phase == app.ConnectionSyncFailed {
		return state
	}
	root := a.splitRoot()
	state.tailnet = a.deviceTailnetState(root.savedDevice(a.endpoint.DeviceID))
	recoveryRemaining := a.connectionRecoveryUntil.Sub(c.Now())
	switch state.tailnet {
	case deviceTailnetStarting:
		state.phase = app.ConnectionReconnecting
	case deviceTailnetPaused:
		// Transient Tailnet "Offline" during an active recovery window is provisional;
		// explicit user-paused or login-required states remain actionable immediately.
		if root.tailnetStatus.State == "Offline" && recoveryRemaining > 0 {
			state.tailnet = deviceTailnetStarting
			state.phase = app.ConnectionReconnecting
			c.After(recoveryRemaining)
		} else {
			state.phase = app.ConnectionUnavailable
		}
	case deviceTailnetPeerOffline:
		if recoveryRemaining > 0 {
			state.phase = app.ConnectionReconnecting
			c.After(recoveryRemaining)
		} else {
			state.phase = app.ConnectionUnavailable
		}
	default:
		// A failed dial is provisional during the existing device recovery window.
		if state.phase == app.ConnectionUnavailable && recoveryRemaining > 0 {
			state.phase = app.ConnectionReconnecting
			c.After(recoveryRemaining)
		}
	}
	return state
}

func (a *mobileApp) connectionPhaseChanged(previous app.ConnectionPhase) {
	phase := a.model.ConnectionPhase
	if phase == previous {
		return
	}
	if phase == app.ConnectionIdle && a.model.Connected {
		a.connectionRecoveryUntil = time.Time{}
	}
	if phase == app.ConnectionReconnecting &&
		(previous == app.ConnectionIdle || previous == app.ConnectionSyncing || previous == app.ConnectionOpening) &&
		(a.connectionRecoveryUntil.IsZero() || !time.Now().Before(a.connectionRecoveryUntil)) {
		a.connectionRecoveryUntil = time.Now().Add(sessionCatalogTimeout)
	}
	if phase == app.ConnectionReconnecting || phase == app.ConnectionSyncing {
		// Reads from the previous connection cannot establish the result of a fresh read.
		clear(a.model.HistoryReads)
		for _, state := range a.gitLoads {
			state.active = nil
			state.tag, state.problem, state.details = "", "", ""
		}
	}
}

func mobileConnectionLabel(phase app.ConnectionPhase) string {
	switch phase {
	case app.ConnectionOpening:
		return "正在连接"
	case app.ConnectionSyncing:
		return "正在同步会话"
	case app.ConnectionReconnecting:
		return "正在重连"
	case app.ConnectionSwitching:
		return "正在切换线路"
	case app.ConnectionUnavailable:
		return "连接不可用"
	case app.ConnectionWorkerUnavailable:
		return "服务未就绪"
	case app.ConnectionSyncFailed:
		return "会话同步受阻"
	default:
		return ""
	}
}

func (a *mobileApp) connectionNoticeDelayKey() string {
	return "connection-notice-delay:" + a.endpoint.DeviceID
}

func (a *mobileApp) connectionNoticeDeferring(phase app.ConnectionPhase) bool {
	return !a.preview && a.model.Snapshot.DeviceID != "" && isMobileTransientPhase(phase)
}

func (a *mobileApp) connectionNoticeDeferDelay(now time.Time) time.Duration {
	root := a.splitRoot()
	if !root.backgroundResyncAt.IsZero() {
		if elapsed := now.Sub(root.backgroundResyncAt); elapsed >= 0 && elapsed < backgroundCatalogGrace {
			return backgroundCatalogGrace
		}
	}
	return connectionNoticeBusyDelay
}

// transientConnectionDeferred reports whether a live session is inside the
// grace window of a transient reconnect/sync while the top connection notice
// is still hidden, so read-only execution indicators transition in lockstep
// with the connection banner instead of flashing ahead of it.
func (a *mobileApp) transientConnectionDeferred(c *ui.Context) bool {
	if a.preview || a.controller == nil || a.model.Snapshot.DeviceID == "" {
		return false
	}
	delayKey := a.connectionNoticeDelayKey()
	phase := a.connectionPresentation(c).phase
	if mobileConnectionLabel(phase) == "" {
		conversationui.DeferredNoticeVisible(c, delayKey, false, false, 0)
		return false
	}
	if !a.connectionNoticeDeferring(phase) {
		return false
	}
	return !conversationui.DeferredNoticeVisible(c, delayKey, true, true, a.connectionNoticeDeferDelay(c.Now()))
}

func isMobileTransientPhase(phase app.ConnectionPhase) bool {
	return mobileclient.IsTransientConnectionPhase(phase)
}

func (a *mobileApp) presentationConnected(c *ui.Context) bool {
	return a.model.Connected || a.transientConnectionDeferred(c)
}

func (a *mobileApp) inlineConnectionRecovery(c *ui.Context) (string, bool) {
	state := a.connectionPresentation(c)
	if !state.recovering() {
		return "", false
	}
	if a.transientConnectionDeferred(c) {
		return "", true
	}
	return state.label(), true
}

func (a *mobileApp) agentReadinessPending() bool {
	r := a.model.Readiness
	return r.State == "" && len(r.Harnesses) == 0 && r.Error == ""
}

func (a *mobileApp) connectionNotice(c *ui.Context, parent *mygo.Window) {
	delayKey := a.connectionNoticeDelayKey()
	hyst := a.reconnectHysteresisFor(a.endpoint.DeviceID)
	if a.endpoint.Address == "" && !a.preview {
		conversationui.DeferredNoticeVisible(c, delayKey, false, false, 0)
		hyst.Resolve(c.Now(), app.ConnectionIdle, "")
		return
	}
	state := a.connectionPresentation(c)
	phase, rawMessage := state.phase, state.label()
	if rawMessage == "" {
		conversationui.DeferredNoticeVisible(c, delayKey, false, false, 0)
		hyst.Resolve(c.Now(), app.ConnectionIdle, "")
		return
	}
	// Track transient start time from the first frame of disconnect so
	// 800ms..1200ms shows unified "正在恢复连接" and >=1200ms refines to substage.
	hyst.NoteTransientStart(c.Now(), phase)
	// Defer transient reconnect/sync banners briefly when cached content is
	// already on screen so fast background resumes do not push the transcript.
	deferring := a.connectionNoticeDeferring(phase)
	if !conversationui.DeferredNoticeVisible(c, delayKey, true, deferring, a.connectionNoticeDeferDelay(c.Now())) {
		return
	}
	p := palette(c)
	if state.tailnet == deviceTailnetPaused {
		hyst.Resolve(c.Now(), app.ConnectionUnavailable, a.tailnetPausedRowLabel())
		mobileOverlayCardStyle(
			ui.Row(c).Margin(3, pageInset).PaddingX(10).MinHeight(mobileTapSize(c)).Gap(7).AlignItems(ui.Center),
			p,
		).Children(func() {
			ui.Icon(c, wifiOffSymbol).Size(15, 15).TextColor(p.secondary).PassThrough()
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).PaddingY(5).Children(func() {
				label(c, a.tailnetPausedRowLabel(), captionTextSize, p.warning).Role(ui.RoleStatus)
				label(c, "前往 Tailnet 恢复连接后可重新访问此设备", captionTextSize, p.secondary).MaxLines(2).Ellipsis("…")
			})
			if parent != nil {
				action(c.Key("tailnet"), "Tailnet", func() { a.splitRoot().openTailnet(parent) }).PaddingX(2)
			}
		})
		return
	}
	message := hyst.Resolve(c.Now(), phase, rawMessage)
	if wait := hyst.NextUpdate(c.Now(), phase, rawMessage); wait > 0 {
		c.After(wait)
	}
	if message == "" {
		return
	}
	mobileOverlayCardStyle(
		ui.Row(c).Margin(3, pageInset).PaddingX(10).MinHeight(mobileTapSize(c)).Gap(7).AlignItems(ui.Center),
		p,
	).Children(func() {
		if phase == app.ConnectionWorkerUnavailable {
			ui.Icon(c, serverSymbol).Size(15, 15).TextColor(p.warning).PassThrough()
		} else if phase == app.ConnectionUnavailable || phase == app.ConnectionSyncFailed {
			ui.Icon(c, wifiOffSymbol).Size(15, 15).TextColor(p.secondary).PassThrough()
		} else {
			ui.Spinner(c).Size(15, 15).TextColor(p.secondary).PassThrough()
		}
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).PaddingY(5).Children(func() {
			tint := p.secondary
			if phase == app.ConnectionUnavailable || phase == app.ConnectionWorkerUnavailable || phase == app.ConnectionSyncFailed {
				tint = p.warning
			}
			label(c, message, captionTextSize, tint).Role(ui.RoleStatus)
			reason := friendlyMobileError(a.model.ConnectionError)
			if state.tailnet == deviceTailnetStarting {
				label(c, "内置 Tailnet 就绪后自动连接", captionTextSize, p.secondary).MaxLines(2).Ellipsis("…")
			} else if phase == app.ConnectionUnavailable {
				detail := "草稿已保留"
				if observed := a.model.Snapshot.ObservedAt; !observed.IsZero() {
					detail = "历史保留至 " + observed.Local().Format("15:04")
				}
				if reason != "" {
					detail += " · " + reason
				}
				label(c, detail, captionTextSize, p.secondary).MaxLines(2).Ellipsis("…")
			} else if phase == app.ConnectionSyncFailed && reason != "" {
				label(c, reason, captionTextSize, p.secondary).MaxLines(2).Ellipsis("…")
			}
		})
		if phase == app.ConnectionWorkerUnavailable {
			if parent != nil {
				action(c.Key("terminal"), "打开终端", func() { a.openRemoteTerminal(parent) }).PaddingX(2)
			}
			action(c.Key("check-service"), "检查服务", a.checkWorkerService).PaddingX(2)
		} else if phase == app.ConnectionUnavailable {
			action(c, "重连", a.retryConnection).PaddingX(2)
			if parent != nil {
				action(c.Key("device"), "设备详情", func() { a.openDevice(parent) }).PaddingX(2)
			}
		} else if phase == app.ConnectionSyncFailed {
			action(c.Key("retry-sync"), "重试同步", a.retryConnection).PaddingX(2)
			if parent != nil {
				action(c.Key("device"), "设备详情", func() { a.openDevice(parent) }).PaddingX(2)
			}
		}
	})
}

func (a *mobileApp) checkWorkerService() {
	if a.preview {
		a.model.Connected, a.model.ConnectionPhase = true, app.ConnectionIdle
		a.model.ConnectionError = ""
	} else if a.controller != nil && a.controller.Do(app.Job{Method: "$worker.check"}) {
		// Dispatched service check.
	} else {
		a.retryConnection()
		return
	}
	a.refresh()
}

func (a *mobileApp) wakeConnection() {
	if a.preview {
		a.model.Connected, a.model.ConnectionPhase = true, app.ConnectionIdle
		a.model.ConnectionError = ""
	} else {
		if !a.model.Connected && a.endpoint.Address != "" {
			a.connectionRecoveryUntil = time.Now().Add(sessionCatalogTimeout)
		}
		if (a.controller == nil || !a.controller.WakeConnect()) && a.endpoint.Address != "" {
			a.connect(a.endpoint)
		}
	}
	a.refresh()
}

func (a *mobileApp) retryConnection() {
	if a.preview {
		a.model.Connected, a.model.ConnectionPhase = true, app.ConnectionIdle
		a.model.ConnectionError = ""
	} else {
		a.connectionRecoveryUntil = time.Now().Add(sessionCatalogTimeout)
		root := a.splitRoot()
		if a.endpoint.TailnetPeerID != "" || deviceHasTailnetRoute(root.savedDevice(a.endpoint.DeviceID)) {
			root.wakeTailnetForForeground()
		}
		if (a.controller == nil || !a.controller.Do(app.Job{Method: "$reconnect"})) && a.endpoint.Address != "" {
			a.connect(a.endpoint)
		}
	}
	a.refresh()
}

func (a *mobileApp) collectOperationFeedback() {
	a.splitRoot().operationHistory.Collect(a.endpoint.DeviceID, a.model.Feedbacks, a.model.UncertainSubmissions)
	if a.endpoint.DeviceID != "" {
		a.model.Feedbacks = nil
	}
}

func (a *mobileApp) operationFeedbackRecords(workspace, session string) []app.Feedback {
	return a.splitRoot().operationHistory.For(a.endpoint.DeviceID, workspace, session)
}

func (a *mobileApp) openOperationHistory(parent *mygo.Window, workspace, session string) {
	var w *mygo.Window
	w = a.page("最近操作", func(c *ui.Context) {
		mobilePageBody(c, func() {
			entries := a.operationFeedbackRecords(workspace, session)
			if len(entries) == 0 {
				mobileMessage(c, "暂无操作记录")
			}
			for _, entry := range entries {
				a.operationFeedbackRow(c.Key(entry.ID), w, a.endpoint.DeviceID, entry, "", "", nil)
			}
		})
	})
	a.pushNative(parent, w)
}

func (a *mobileApp) openRecentOperations(parent *mygo.Window) {
	if a.wide && parent == a.home && a.detail != nil {
		parent = a.detail
	}
	var w *mygo.Window
	var opening app.SessionLocation
	var deadline time.Time
	var problem string
	open := func(target app.SessionLocation) {
		if !a.pageCurrent(w) || target.DeviceID == "" {
			return
		}
		dev, err := a.acquireDevice(target.DeviceID, acquireFocus)
		if err != nil {
			problem = friendlyMobileError(err.Error())
			w.Invalidate()
			return
		}
		a.setFocusedDevice(dev)
		if _, session := a.operationSource(target); session.ID != "" && dev.model.Connected && dev.model.Snapshot.DeviceID == target.DeviceID {
			dev.openSessionFrom(w, session.ID)
			return
		}
		opening, deadline, problem = target, time.Now().Add(sessionCatalogTimeout), ""
		w.Invalidate()
	}
	w = a.page("最近操作", func(c *ui.Context) {
		if opening.DeviceID != "" {
			dev := a.poolDevice(opening.DeviceID)
			if dev != nil && dev.model.Connected && dev.model.ConnectionEpoch != "" && dev.model.Snapshot.DeviceID == opening.DeviceID && dev.endpoint.DeviceID == opening.DeviceID {
				_, session := a.operationSource(opening)
				opening = app.SessionLocation{}
				if session.ID == "" {
					problem = "原会话已改变或移除"
				} else {
					mygo.RunOnMain(func() {
						a.setFocusedDevice(dev)
						dev.openSessionFrom(w, session.ID)
					})
				}
			} else if !c.Now().Before(deadline) {
				opening, problem = app.SessionLocation{}, "无法连接操作所属的设备"
			} else {
				c.After(deadline.Sub(c.Now()))
			}
		}
		mobilePageBody(c, func() {
			if opening.DeviceID != "" {
				mobileMessage(c, "正在连接操作所属的设备…")
			} else if problem != "" {
				mobileMessage(c, problem)
			}
			history := &a.operationHistory
			entries := history.Recent()
			if slices.ContainsFunc(entries, func(entry mobileclient.RecentOperation) bool { return entry.Kind != app.FeedbackSubmissionUncertain }) {
				action(c.Key("clear"), "清空已完成记录", func() { history.ClearSettled(); a.refresh() }).AlignSelf(ui.End)
			}
			if len(entries) == 0 {
				mobileMessage(c, "暂无操作记录")
			}
			for _, entry := range entries {
				ref := app.SessionLocation{DeviceID: entry.DeviceID, WorkspaceID: entry.WorkspaceID, SessionID: entry.SessionID}
				scope, session := a.operationSource(ref)
				var navigate func()
				if session.ID != "" && opening.DeviceID == "" {
					navigate = func() { open(ref) }
				}
				a.operationFeedbackRow(c.Key([4]string{entry.DeviceID, entry.WorkspaceID, entry.SessionID, entry.ID}), w,
					entry.DeviceID, entry.Feedback, scope, session.Title, navigate)
			}
		})
	})
	a.pushNative(parent, w)
}

func (a *mobileApp) operationSource(ref app.SessionLocation) (string, domain.Session) {
	catalog := a.sessionCatalog(ref.DeviceID)
	device := mobileDeviceName(catalog.Name, catalog.Address)
	if device == "" {
		if saved := a.savedDevice(ref.DeviceID); saved.Endpoint.DeviceID == ref.DeviceID {
			device = a.deviceLabel(ref.DeviceID, saved.Endpoint.Address)
		}
		if device == "" {
			device = "设备不可用"
		}
	}
	if catalog.Snapshot.DeviceID != ref.DeviceID {
		return device, domain.Session{}
	}
	for _, workspace := range catalog.Snapshot.Workspaces {
		if workspace.ID == ref.WorkspaceID && workspace.DeviceID == ref.DeviceID {
			parts := []string{device, workspace.Name}
			for _, session := range catalog.Snapshot.Sessions {
				if session.ID == ref.SessionID && session.WorkspaceID == workspace.ID &&
					(session.Context.DeviceID == "" || session.Context.DeviceID == ref.DeviceID) {
					return strings.Join(append(parts, session.Title), " · "), session
				}
			}
			return strings.Join(parts, " · "), domain.Session{}
		}
	}
	return device, domain.Session{}
}

func (a *mobileApp) operationFeedbackRow(c *ui.Context, w *mygo.Window, device string, entry app.Feedback, scope, session string, navigate func()) {
	p := palette(c)
	ui.Column(c).PaddingY(10).Gap(4).Children(func() {
		label(c.Key("title"), entry.Title, controlTextSize, p.ink).FontWeight(580)
		if scope != "" {
			label(c.Key("scope"), scope, captionTextSize, p.secondary)
		}
		if entry.Body != "" {
			label(c.Key("body"), entry.Body, captionTextSize, p.secondary)
		}
		if entry.Details != "" {
			label(c.Key("details"), entry.Details, captionTextSize, p.secondary).Selectable()
		}
		if owner := a.poolDevice(device); owner != nil && entry.Kind == app.FeedbackSubmissionUncertain {
			if in, pending := owner.model.Pending[entry.ID]; pending && in.WorkspaceID == entry.WorkspaceID && in.SessionID == entry.SessionID {
				owner.operationReceipt(c.Key("lookup"), w, in)
			}
		}
		if navigate != nil {
			action(c.Key("source"), "查看会话", navigate).Label("查看会话：" + session).AlignSelf(ui.Start).PaddingX(0)
		}
	})
}

func (a *mobileApp) composerOperationError(c *ui.Context, parent *mygo.Window, editor *mobileDraftEditor, showGeneric bool) {
	m := a.model
	history := &a.splitRoot().operationHistory
	source := app.SessionLocation{DeviceID: a.endpoint.DeviceID, WorkspaceID: editor.target.workspace, SessionID: editor.target.session}
	failure, found := history.SubmissionFailureFor(source)
	failureSource := source
	if !found && source.SessionID != "" && source.SessionID == a.promotedDraftSession {
		home := source
		home.SessionID = ""
		if first, ok := history.SubmissionFailureFor(home); ok && first.ID == a.promotedDraftOperation {
			failure, found, failureSource = first, true, home
		}
	}
	if found && !m.HasPendingInputForSession(source.SessionID) {
		a.submissionFailurePanel(c.Key(failure.ID), parent, editor, failure, func() {
			history.AcknowledgeSubmissionFailures(failureSource)
			if failureSource != source {
				a.presentDraft(parent, false)
			} else {
				editor.focusRequested = true
			}
		})
	}
	if !showGeneric || m.Error == "" || m.Error == domain.ModelUnavailableMessage || m.Error == m.ConnectionError {
		return
	}
	message := mobileclient.RedactOperationDiagnostics(m.Error)
	if _, submission := history.SubmissionFailure(source.DeviceID, message); !submission {
		label(c, message, captionTextSize, palette(c).warning).Role(ui.RoleStatus)
	}
}

func (a *mobileApp) submissionFailurePanel(c *ui.Context, parent *mygo.Window, editor *mobileDraftEditor, failure app.Feedback, returnToDraft func()) {
	p := palette(c)
	summary, _, _ := strings.Cut(failure.Details, "\n")
	const summaryLimit = 100
	if runes := []rune(summary); len(runes) > summaryLimit {
		summary = string(runes[:summaryLimit]) + "…"
	}
	hasDetails := summary != failure.Details
	panel := mobileInlinePanel(c).Padding(panelInset).Gap(panelContentGap)
	expanded := ui.Local(panel, "expanded", func() bool { return false })
	panel.Children(func() {
		label(c.Key("title"), failure.Title, controlTextSize, p.ink).FontWeight(620).Role(ui.RoleStatus)
		if summary != "" && !*expanded {
			label(c.Key("reason"), summary, captionTextSize, p.secondary).Selectable()
		}
		ui.Row(c.Key("failure-actions")).Wrap().Gap(panelContentGap).Children(func() {
			action(c.Key("return"), "返回草稿", func() {
				if editor.current(a, parent) {
					returnToDraft()
					a.refresh()
				}
			}).PaddingX(4).KeepFocus()
			if hasDetails {
				title := "查看详情"
				if *expanded {
					title = "收起详情"
				}
				action(c.Key("toggle-details"), title, func() { *expanded = !*expanded }).
					PaddingX(4).KeepFocus().Expanded(*expanded)
			}
		})
		if hasDetails {
			mobileDisclosureBody(c.Key("failure-details"), *expanded, func(body *ui.Context) {
				ui.Scroll(body).FillWidth().MaxHeight(112).Clip().Label("发送失败详情").Children(func() {
					label(body, failure.Details, captionTextSize, p.secondary).FillWidth().Selectable()
				})
			})
		}
	})
}
