//go:build ios || android

package main

import (
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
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

const tailnetStartingLabel = "正在连接 Tailnet"

func (s mobileConnectionPresentation) label() string {
	if s.tailnet == deviceTailnetStarting {
		return tailnetStartingLabel
	}
	return mobileConnectionLabel(s.phase)
}

func (a *mobileApp) connectionPresentation() mobileConnectionPresentation {
	c := ui.TryCurrent()
	state := mobileConnectionPresentation{phase: a.connectionPhase()}
	if a.model.Connected || state.phase == app.ConnectionWorkerUnavailable || state.phase == app.ConnectionSyncFailed {
		return state
	}
	root := a.splitRoot()
	state.tailnet = a.deviceTailnetState(root.savedDevice(a.endpoint.DeviceID))
	scheduleRecheck := func(d time.Duration) {
		if c != nil && d > 0 {
			cancel := c.After(d, func() {
				a.bump(a.signals().devicesRev, a.signals().detailRev)
			})
			ui.OnCleanup(cancel)
		}
	}
	now := time.Now()
	if c != nil {
		now = c.Now()
	}
	recoveryRemaining := a.connectionRecoveryUntil.Sub(now)
	switch state.tailnet {
	case deviceTailnetStarting:
		state.phase = app.ConnectionReconnecting
	case deviceTailnetPaused:
		// Transient Tailnet "Offline" during an active recovery window is provisional;
		// explicit user-paused or login-required states remain actionable immediately.
		if root.tailnetStatus.State == "Offline" && recoveryRemaining > 0 {
			state.tailnet = deviceTailnetStarting
			state.phase = app.ConnectionReconnecting
			scheduleRecheck(recoveryRemaining)
		} else {
			state.phase = app.ConnectionUnavailable
		}
	case deviceTailnetPeerOffline:
		if recoveryRemaining > 0 {
			state.phase = app.ConnectionReconnecting
			scheduleRecheck(recoveryRemaining)
		} else {
			state.phase = app.ConnectionUnavailable
		}
	default:
		// A failed dial is provisional during the existing device recovery window.
		if state.phase == app.ConnectionUnavailable && recoveryRemaining > 0 {
			state.phase = app.ConnectionReconnecting
			scheduleRecheck(recoveryRemaining)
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
	now := time.Now()
	if ctx := a.uiContext(); ctx != nil {
		now = ctx.Now()
	}
	if phase == app.ConnectionReconnecting &&
		(previous == app.ConnectionIdle || previous == app.ConnectionSyncing || previous == app.ConnectionOpening) &&
		(a.connectionRecoveryUntil.IsZero() || !now.Before(a.connectionRecoveryUntil)) {
		a.connectionRecoveryUntil = now.Add(sessionCatalogTimeout)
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

type mobileDeferredNoticePhase int

const (
	mobileDeferredNoticeIdle mobileDeferredNoticePhase = iota
	mobileDeferredNoticeWaiting
	mobileDeferredNoticeVisible
)

type mobileDeferredNoticeState struct {
	phase   mobileDeferredNoticePhase
	since   time.Time
	cancel  func()
	visible *ui.Signal[bool]
}

func (a *mobileApp) deferredNoticeMap() map[string]*mobileDeferredNoticeState {
	root := a.splitRoot()
	if root.mobileShared == nil {
		root.mobileShared = newMobileShared()
	}
	if root.deferredNotices == nil {
		root.deferredNotices = map[string]*mobileDeferredNoticeState{}
	}
	return root.deferredNotices
}

func (a *mobileApp) deferredNoticeVisible(key string, active, deferring bool, delay time.Duration) bool {
	notices := a.deferredNoticeMap()
	entry := notices[key]
	if entry == nil {
		entry = &mobileDeferredNoticeState{visible: ui.NewSignal(false)}
		notices[key] = entry
	}
	clearTimer := func() {
		if entry.cancel != nil {
			entry.cancel()
			entry.cancel = nil
		}
	}
	if !active {
		clearTimer()
		entry.phase = mobileDeferredNoticeIdle
		entry.since = time.Time{}
		if entry.visible.Peek() {
			entry.visible.Set(false)
		}
		return false
	}
	if !deferring || delay <= 0 {
		clearTimer()
		entry.phase = mobileDeferredNoticeVisible
		entry.since = time.Time{}
		if !entry.visible.Peek() {
			entry.visible.Set(true)
		}
		return true
	}
	if entry.phase == mobileDeferredNoticeVisible {
		return entry.visible.Get()
	}
	c := ui.TryCurrent()
	now := time.Now()
	if c != nil {
		now = c.Now()
	}
	if entry.phase != mobileDeferredNoticeWaiting || entry.since.IsZero() {
		entry.phase = mobileDeferredNoticeWaiting
		entry.since = now
	}
	remaining := delay - now.Sub(entry.since)
	if remaining <= 0 {
		clearTimer()
		entry.phase = mobileDeferredNoticeVisible
		if !entry.visible.Peek() {
			entry.visible.Set(true)
		}
		return true
	}
	if entry.cancel == nil {
		fire := func() {
			entry.cancel = nil
			if entry.phase == mobileDeferredNoticeWaiting {
				entry.phase = mobileDeferredNoticeVisible
				entry.visible.Set(true)
				if a.model != nil && a.model.SessionID != "" {
					a.bump(a.signals().devicesRev, a.signals().detailRev, a.transcriptRev(a.model.SessionID))
				} else {
					a.bump(a.signals().devicesRev, a.signals().detailRev)
				}
			}
		}
		if c != nil {
			entry.cancel = c.After(remaining, fire)
		} else {
			t := time.AfterFunc(remaining, func() {
				a.post(fire)
			})
			entry.cancel = func() { t.Stop() }
		}
	}
	return entry.visible.Get()
}

// transientConnectionDeferred reports whether a live session is inside the
// grace window of a transient reconnect/sync while the top connection notice
// is still hidden, so read-only execution indicators transition in lockstep
// with the connection banner instead of flashing ahead of it.
func (a *mobileApp) transientConnectionDeferred() bool {
	if a.preview || a.controller == nil || a.model.Snapshot.DeviceID == "" {
		return false
	}
	now := time.Now()
	if c := ui.TryCurrent(); c != nil {
		now = c.Now()
	}
	delayKey := a.connectionNoticeDelayKey()
	phase := a.connectionPresentation().phase
	if mobileConnectionLabel(phase) == "" {
		a.deferredNoticeVisible(delayKey, false, false, 0)
		return false
	}
	if !a.connectionNoticeDeferring(phase) {
		return false
	}
	return !a.deferredNoticeVisible(delayKey, true, true, a.connectionNoticeDeferDelay(now))
}

func isMobileTransientPhase(phase app.ConnectionPhase) bool {
	return mobileclient.IsTransientConnectionPhase(phase)
}

func (a *mobileApp) presentationConnected() bool {
	return a.model.Connected || a.transientConnectionDeferred()
}

func (a *mobileApp) inlineConnectionRecovery() (string, bool) {
	state := a.connectionPresentation()
	if !state.recovering() {
		return "", false
	}
	if a.transientConnectionDeferred() {
		return "", true
	}
	return state.label(), true
}

func (a *mobileApp) agentReadinessPending() bool {
	r := a.model.Readiness
	return r.State == "" && len(r.Harnesses) == 0 && r.Error == ""
}

func (a *mobileApp) scheduleRecoveryExpiry(c *ui.Context) {
	if c == nil || a.connectionRecoveryUntil.IsZero() {
		return
	}
	if wait := a.connectionRecoveryUntil.Sub(c.Now()); wait > 0 {
		cancel := c.After(wait, func() {
			if a.model != nil && a.model.SessionID != "" {
				a.bump(a.signals().devicesRev, a.signals().detailRev, a.transcriptRev(a.model.SessionID))
			} else {
				a.bump(a.signals().devicesRev, a.signals().detailRev)
			}
		})
		ui.OnCleanup(cancel)
	}
}

type mobileConnectionNotice struct {
	phase           app.ConnectionPhase
	paused          bool
	message, detail string
}

func (a *mobileApp) resolveConnectionNotice(c *ui.Context) mobileConnectionNotice {
	a.scheduleRecoveryExpiry(c)
	delayKey := a.connectionNoticeDelayKey()
	hyst := a.reconnectHysteresisFor(a.endpoint.DeviceID)
	var state mobileConnectionPresentation
	if a.endpoint.Address != "" || a.preview {
		state = a.connectionPresentation()
	}
	phase, rawMessage := state.phase, state.label()
	now := c.Now()
	if rawMessage == "" {
		a.deferredNoticeVisible(delayKey, false, false, 0)
		hyst.Resolve(now, app.ConnectionIdle, "")
		return mobileConnectionNotice{}
	}
	// Count the silent grace period towards the time before showing a specific stage.
	hyst.NoteTransientStart(now, phase)
	if !a.deferredNoticeVisible(delayKey, true, a.connectionNoticeDeferring(phase), a.connectionNoticeDeferDelay(now)) {
		return mobileConnectionNotice{}
	}
	paused := state.tailnet == deviceTailnetPaused
	if paused {
		rawMessage = a.tailnetPausedRowLabel()
	}
	message := hyst.Resolve(now, phase, rawMessage)
	if wait := hyst.NextUpdate(now, phase, rawMessage); wait > 0 {
		cancel := c.After(wait, func() {
			a.bump(a.signals().devicesRev, a.signals().detailRev)
		})
		ui.OnCleanup(cancel)
	}

	notice := mobileConnectionNotice{phase: phase, paused: paused, message: message}
	switch {
	case paused:
		notice.detail = "前往 Tailnet 恢复连接后可重新访问此设备"
	case message == tailnetStartingLabel:
		// Keep the subtitle in step with the displayed stage during minimum dwell.
		notice.detail = "内置 Tailnet 就绪后自动连接"
	case phase == app.ConnectionUnavailable:
		notice.detail = "草稿已保留"
		if observed := a.model.Snapshot.ObservedAt; !observed.IsZero() {
			notice.detail = "历史保留至 " + observed.Local().Format("15:04")
		}
		if reason := friendlyMobileError(a.model.ConnectionError); reason != "" {
			notice.detail += " · " + reason
		}
	case phase == app.ConnectionSyncFailed:
		notice.detail = friendlyMobileError(a.model.ConnectionError)
	}
	return notice
}

func (a *mobileApp) connectionNotice(parent *mygo.Window) {
	a.capturePost()
	sig := a.signals()
	notice := ui.NewSignal(mobileConnectionNotice{})
	ui.Watch(func() [2]uint64 {
		return [2]uint64{sig.devicesRev.Get(), sig.detailRev.Get()}
	}, func(_, _ [2]uint64) {
		notice.Set(a.resolveConnectionNotice(ui.Current()))
	})

	// Replace stale failure content in place on resume. Animating the whole
	// card on a phase change would keep the old warning painted over recovery.
	type layout struct {
		phase  app.ConnectionPhase
		paused bool
	}
	noticeLayout := func() layout {
		n := notice.Get()
		if isMobileTransientPhase(n.phase) {
			return layout{phase: app.ConnectionReconnecting}
		}
		return layout{phase: n.phase, paused: n.paused}
	}
	ui.Show(func() bool { return notice.Get().phase != app.ConnectionIdle }, func() {
		mobileOverlayCardStyle(
			ui.Row().Style(style.Margin(3, pageInset), style.Padding(0, 10, 0, 10), style.MinHeight(mobileTapSize), style.Gap(7), style.Align(style.Center)),
			mobilePalette,
		).Children(func() {
			ui.DynamicOn(noticeLayout, func(kind layout) {
				phase := kind.phase
				if phase == app.ConnectionWorkerUnavailable {
					ui.Icon(serverSymbol).Style(style.Width(15), style.Height(15), style.TextColor(mobilePalette.warning)).PassThrough(true)
				} else if phase == app.ConnectionUnavailable || phase == app.ConnectionSyncFailed {
					ui.Icon(wifiOffSymbol).Style(style.Width(15), style.Height(15), style.TextColor(mobilePalette.secondary)).PassThrough(true)
				} else {
					ui.Spinner().Style(style.Width(15), style.Height(15), style.TextColor(mobilePalette.secondary)).PassThrough(true)
				}
				ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2), style.Padding(5, 0, 5, 0)).Children(func() {
					tint := mobilePalette.secondary
					if phase == app.ConnectionUnavailable || phase == app.ConnectionWorkerUnavailable || phase == app.ConnectionSyncFailed {
						tint = mobilePalette.warning
					}
					labelDyn(func() string { return notice.Get().message }, captionTextSize, tint).Role(ui.RoleStatus)
					ui.Show(func() bool { return notice.Get().detail != "" }, func() {
						labelDyn(func() string { return notice.Get().detail }, captionTextSize, mobilePalette.secondary).Style(style.MaxLines(2), style.Ellipsis("…"))
					})
				})
				if kind.paused {
					if parent != nil {
						action("Tailnet", func() { a.splitRoot().openTailnet(parent) }).Key("tailnet").Style(style.Padding(0, 2, 0, 2))
					}
				} else if phase == app.ConnectionWorkerUnavailable {
					if parent != nil {
						action("打开终端", func() { a.openRemoteTerminal(parent) }).Key("open-terminal").Style(style.Padding(0, 2, 0, 2))
					}
					action("检查服务", a.checkWorkerService).Key("check-worker").Style(style.Padding(0, 2, 0, 2))
				} else if phase == app.ConnectionUnavailable {
					action("重连", a.retryConnection).Key("retry").Style(style.Padding(0, 2, 0, 2))
					if parent != nil {
						action("设备详情", func() { a.openDevice(parent) }).Key("open-device").Style(style.Padding(0, 2, 0, 2))
					}
				} else if phase == app.ConnectionSyncFailed {
					action("重试同步", a.retryConnection).Key("retry-sync").Style(style.Padding(0, 2, 0, 2))
					if parent != nil {
						action("设备详情", func() { a.openDevice(parent) }).Key("open-device").Style(style.Padding(0, 2, 0, 2))
					}
				}
			})
		})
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
	w = a.page("最近操作", func() {
		mobilePageBody(func() {
			ui.Dynamic(func() {
				_ = a.signals().devicesRev.Get()
				_ = a.signals().detailRev.Get()
				entries := a.operationFeedbackRecords(workspace, session)
				if len(entries) == 0 {
					mobileMessage("暂无操作记录")
				}
				for _, entry := range entries {
					a.operationFeedbackRow(w, a.endpoint.DeviceID, entry, "", "", nil)
				}
			})
		})
	})
	a.pushNative(parent, w)
}

func (a *mobileApp) openRecentOperations(parent *mygo.Window) {
	if a.wide && parent == a.home && a.detail != nil {
		parent = a.detail
	}
	var w *mygo.Window
	openingSig := ui.NewSignal(app.SessionLocation{})
	problemSig := ui.NewSignal("")
	var deadline time.Time
	open := func(target app.SessionLocation) {
		if !a.pageCurrent(w) || target.DeviceID == "" {
			return
		}
		dev, err := a.acquireDevice(target.DeviceID, acquireFocus)
		if err != nil {
			problemSig.Set(friendlyMobileError(err.Error()))
			return
		}
		a.setFocusedDevice(dev)
		if _, session := a.operationSource(target); session.ID != "" && dev.model.Connected && dev.model.Snapshot.DeviceID == target.DeviceID {
			dev.openSessionFrom(w, session.ID)
			return
		}
		deadline = time.Now().Add(sessionCatalogTimeout)
		problemSig.Set("")
		openingSig.Set(target)
	}
	w = a.page("最近操作", func() {
		a.capturePost()
		type openWatchState struct {
			opening app.SessionLocation
			devRev  uint64
		}
		ui.Watch(func() openWatchState {
			return openWatchState{opening: openingSig.Get(), devRev: a.signals().devicesRev.Get()}
		}, func(next, _ openWatchState) {
			opening := next.opening
			if opening.DeviceID == "" {
				return
			}
			dev := a.poolDevice(opening.DeviceID)
			if dev != nil && dev.model.Connected && dev.model.ConnectionEpoch != "" && dev.model.Snapshot.DeviceID == opening.DeviceID && dev.endpoint.DeviceID == opening.DeviceID {
				_, session := a.operationSource(opening)
				openingSig.Set(app.SessionLocation{})
				if session.ID == "" {
					problemSig.Set("原会话已改变或移除")
				} else {
					a.post(func() {
						a.setFocusedDevice(dev)
						dev.openSessionFrom(w, session.ID)
					})
				}
			} else if !time.Now().Before(deadline) {
				openingSig.Set(app.SessionLocation{})
				problemSig.Set("无法连接操作所属的设备")
			} else if c := ui.TryCurrent(); c != nil {
				cancel := c.After(deadline.Sub(c.Now()), func() {
					if openingSig.Get().DeviceID != "" && !time.Now().Before(deadline) {
						openingSig.Set(app.SessionLocation{})
						problemSig.Set("无法连接操作所属的设备")
					}
				})
				ui.OnCleanup(cancel)
			}
		})
		mobilePageBody(func() {
			ui.Dynamic(func() {
				_ = a.signals().devicesRev.Get()
				_ = a.signals().detailRev.Get()
				opening := openingSig.Get()
				problem := problemSig.Get()
				if opening.DeviceID != "" {
					mobileMessage("正在连接操作所属的设备…")
				} else if problem != "" {
					mobileMessage(problem)
				}
				history := &a.operationHistory
				entries := history.Recent()
				if slices.ContainsFunc(entries, func(entry mobileclient.RecentOperation) bool { return entry.Kind != app.FeedbackSubmissionUncertain }) {
					action("清空已完成记录", func() { history.ClearSettled(); a.refresh() }).Key("clear-settled").Style(style.AlignSelf(style.End))
				}
				if len(entries) == 0 {
					mobileMessage("暂无操作记录")
				}
				for _, entry := range entries {
					ref := app.SessionLocation{DeviceID: entry.DeviceID, WorkspaceID: entry.WorkspaceID, SessionID: entry.SessionID}
					scope, session := a.operationSource(ref)
					var navigate func()
					if session.ID != "" && opening.DeviceID == "" {
						navigate = func() { open(ref) }
					}
					a.operationFeedbackRow(w, entry.DeviceID, entry.Feedback, scope, session.Title, navigate)
				}
			})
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

func (a *mobileApp) operationFeedbackRow(w *mygo.Window, device string, entry app.Feedback, scope, session string, navigate func()) {
	ui.Column().Key("op-fb-"+entry.ID).Style(style.Padding(10, 0, 10, 0), style.Gap(4)).Children(func() {
		label(entry.Title, controlTextSize, mobilePalette.ink).Style(style.FontWeight(580))
		if scope != "" {
			label(scope, captionTextSize, mobilePalette.secondary)
		}
		if entry.Body != "" {
			label(entry.Body, captionTextSize, mobilePalette.secondary)
		}
		if entry.Details != "" {
			label(entry.Details, captionTextSize, mobilePalette.secondary).Selectable()
		}
		if owner := a.poolDevice(device); owner != nil && entry.Kind == app.FeedbackSubmissionUncertain {
			if in, pending := owner.model.Pending[entry.ID]; pending && in.WorkspaceID == entry.WorkspaceID && in.SessionID == entry.SessionID {
				owner.operationReceipt(w, in)
			}
		}
		if navigate != nil {
			action("查看会话", navigate).Label("查看会话："+session).Style(style.AlignSelf(style.Start), style.Padding(0, 0, 0, 0))
		}
	})
}

func (a *mobileApp) composerOperationError(parent *mygo.Window, editor *mobileDraftEditor, showGeneric bool) {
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
		a.submissionFailurePanel(parent, editor, failure, func() {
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
		label(message, captionTextSize, mobilePalette.warning).Role(ui.RoleStatus)
	}
}

func (a *mobileApp) submissionFailurePanel(parent *mygo.Window, editor *mobileDraftEditor, failure app.Feedback, returnToDraft func()) {
	summary, _, _ := strings.Cut(failure.Details, "\n")
	const summaryLimit = 100
	if runes := []rune(summary); len(runes) > summaryLimit {
		summary = string(runes[:summaryLimit]) + "…"
	}
	hasDetails := summary != failure.Details
	expanded := ui.NewSignal(false)
	panel := mobileInlinePanel().Key("submission-failure-"+failure.ID).Style(style.Padding(panelInset), style.Gap(panelContentGap))
	panel.Children(func() {
		label(failure.Title, controlTextSize, mobilePalette.ink).Style(style.FontWeight(620)).Role(ui.RoleStatus)
		ui.Show(func() bool { return summary != "" && !expanded.Get() }, func() {
			label(summary, captionTextSize, mobilePalette.secondary).Selectable()
		})
		ui.Row().Key("failure-actions").Style(style.Wrap(true), style.Gap(panelContentGap)).Children(func() {
			action("返回草稿", func() {
				if editor.current(a, parent) {
					returnToDraft()
					a.refresh()
				}
			}).Style(style.Padding(0, 4, 0, 4)).KeepFocus()
			if hasDetails {
				ui.Dynamic(func() {
					exp := expanded.Get()
					title := "查看详情"
					if exp {
						title = "收起详情"
					}
					action(title, func() { expanded.Set(!expanded.Get()) }).
						Style(style.Padding(0, 4, 0, 4)).KeepFocus().Expanded(exp)
				})
			}
		})
		if hasDetails {
			mobileDisclosureBody(expanded.Get, func() {
				ui.ScrollView().Style(style.Width(style.Fill), style.MaxHeight(112)).Label("发送失败详情").Children(func() {
					label(failure.Details, captionTextSize, mobilePalette.secondary).Style(style.Width(style.Fill)).Selectable()
				})
			})
		}
	})
}
