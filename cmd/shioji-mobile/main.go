//go:build ios || android

package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"golang.org/x/crypto/ssh"

	"shioji/internal/app"
	"shioji/internal/conversationui"
	"shioji/internal/conversationui/interactive"
	"shioji/internal/domain"
	"shioji/internal/mobileclient"
	"shioji/internal/portforward"
	"shioji/internal/protocol"
	"shioji/internal/tailnet"
)

type mobileShared struct {
	quotaProfiles             []mobileQuotaSelection
	sig                       *mobileSignals
	deferredNotices           map[string]*mobileDeferredNoticeState
	rootDirectory             string
	preferences               app.ClientPreferences
	prefsWriter               *app.StateWriter
	prefsEncodingFailed       bool
	devicePool                *mobileclient.ConnectionPool
	sshPool                   *mobileclient.SSHPool
	poolDevices               map[string]*mobileApp
	evictedDetails            map[string]map[string]domain.SessionDetail
	evictedDetailsOrder       []string
	focusedDeviceID           string
	savedDevices              savedMobileDevices
	sessionPins               []app.SessionLocation
	pinLoadError              error
	navigationOrder           mobileclient.NavigationOrder
	navigationOrderLoadError  error
	navigationOrderingOpen    bool
	sessionCatalogs           map[string]mobileclient.DeviceCatalog
	sessionCatalogCancels     map[string]context.CancelFunc
	sessionCatalogSeq         map[string]uint64
	catalogNextRefresh        time.Time
	sessionListNotice         string
	workspaceArchiveRequest   mobileRequest
	sessionArchiveRequest     mobileRequest
	operationHistory          mobileclient.OperationFeedbackHistory
	sessionListOpening        *sessionListTarget
	sessionOpening            *sessionListTarget
	sessionLoadingTarget      string
	attentionShortcut         *attentionShortcutScan
	attentionFeedback         attentionShortcutFeedback
	sessionListMenu           mobileContextMenu
	detailQueueMenu           mobileContextMenu
	previewLinkedResource     app.LinkedFile
	previewLatestHistory      *domain.SessionDetail
	notifications             mobileNotifications
	tailnetNode               *tailnet.Node
	tailnetStatus             tailnet.Snapshot
	tailnetLastPeers          []tailnet.Peer
	tailnetPending            string
	forwards                  *portforward.Manager
	forwardedPageOpen         bool
	linkExport                *mobileLinkExport
	filePreviewTransfer       *mobileFileTransfer
	forkConfirmation          *mygo.Window
	sessionReloads            map[mobileclient.SessionReloadTarget]*mobileSessionReload
	reloadStorageError        string
	windows                   map[*mygo.Window]bool
	windowOwner               map[*mygo.Window]*mobileApp
	home                      *mygo.Window
	devices                   *mygo.Window
	settings                  *mygo.Window
	settingsQuery             string
	appUpdate                 mobileAppUpdate
	detail                    *mygo.Window
	chat                      *mygo.Window
	chatOwner                 *mobileApp
	chatPending               bool
	chatTitle, chatScope      string
	homeComposeBounds         ui.Rect
	ipadEmptyShownSidebar     bool
	inlineSearchScope         string // "" = all, "device" = current device/scope, "active" = exclude archive
	lastConversation          app.SessionLocation
	previousConversation      app.SessionLocation
	draftPage                 *mygo.Window
	draftIsForm               bool
	draftFromRail             bool
	draftFromOtherTab         bool
	terminalPage              *mygo.Window
	terminalSession           *mobileTerminalSession
	terminalTabs              []*mobileTerminalSession
	terminalTabSequence       int
	draftOwner                *mobileApp
	draftReturnSession        string
	draftReturnOwner          *mobileApp
	parallelDevice            *mobileApp
	signer                    ssh.Signer
	setupError                string
	archive                   bool
	archivePages              map[uintptr]*mygo.Window
	archivePreviewCache       *archivePreviewCache
	archiveConfirmation       *mygo.Window
	archiveDeletion           *mobileArchiveDeletion
	filter                    mobileclient.WorkspaceLocation
	inlineSearch              mobileContentSearch
	searching                 bool
	searchAfterDetailBlur     bool
	prominentCompose          bool
	reduceConversationMotion  bool
	composerKeyboardDismissed uintptr
	keyboardMotion            mobileKeyboardMotion
	searchAnchor              ui.Rect
	replyActivation           uint64
	backgroundedAt            time.Time
	backgroundResyncAt        time.Time
	networkStatusKnown        bool
	networkOnline             bool
	networkMetered            bool
	networkPathDirty          bool
	networkPathChangedAt      time.Time
	reconnectHysteresis       map[string]*mobileclient.ReconnectHysteresis
	sideChats                 map[string]*mobileSideChatState
	quoteTrayExpanded         map[string]bool
	imageMarkups              map[string]*mobileImageMarkupCache
	undoToast                 *mobileUndoToast
	sessionListBusy           sessionListBusyDelayState
	sessionGroupExpanded      map[string]*ui.Signal[bool]
	findShortcutPage          *mygo.Window
	parallelFindEl            ui.Element
	preview                   bool
	previewRoute              string
	previewDeviceName         string
	previewSessionOpening     bool
	previewConversationMotion string
	previewReleaseReceipt     func()
	previewReviewBoard        bool
	previewDisabledSkills     map[string]bool
	previewSkillRevision      int
	previewSkillFailure       bool
	previewHooks              *mobilePreviewHooks
	previewCompaction         *mobilePreviewCompaction
	previewReload             *mobilePreviewReload
	previewFind               bool
	previewReferenceKeyboard  bool
	uiConfigured              bool
	widthReported             bool
	wide                      bool
	padLayoutState
	zoomFeedback *mygo.Window
}

type mobileApp struct {
	interactiveMemory interactive.Memory
	*mobileShared
	owner                   *mobileApp
	closed                  bool
	model                   *app.Model
	connectionRecoveryUntil time.Time
	disconnectedWaitStart   time.Time
	recoveryStates          map[string]*mobileRecoveryState
	goalPresences           map[app.WorkKey]*mobileGoalPresence
	operationReceipts       map[string]*mobileOperationReceiptState
	firstSubmissionEditor   *mobileDraftEditor
	transcriptRuntime       map[string]*mobileTranscriptRuntime
	controller              *app.Controller
	cancel                  context.CancelFunc
	directory               string
	endpoint                mobileclient.Endpoint
	stateWriter             *app.StateWriter
	draftEncodingFailed     bool
	catalogWriter           *app.StateWriter
	lastUpdateSave          time.Time
	updateSaveTimer         *time.Timer
	cachedGeneration        string
	cachedSequence          int64
	previewResources        *previewImageResources
	agentSignIns            map[string]*mobileAgentSignIn
	agentSettingsDrafts     map[[2]string]*mobileAgentSettingsDraft
	mcpDrafts               map[[2]string]*mobileToolEditor
	artideck                *mobileArtideckState
	hookReceipts            map[mobileHookSlot]*mobileHookReceipts
	compactions             map[app.WorkKey]*mobileCompaction
	sessionStops            map[app.WorkKey]*mobileSessionStop
	queueSaves              map[app.WorkKey]string
	goalOperations          map[app.WorkKey]*mobileGoalOperation
	goalEntranceSession     app.WorkKey
	newSessionSend          *mobileFirstSubmission
	asyncAnswers            conversationui.AsyncAnswers
	promotedDraftSession    string
	promotedDraftOperation  string
	review                  *reviewState
	stackReview             *reviewState
	conversationEditor      *mobileDraftEditor
	parallel                string
	parallelEditor          *mobileDraftEditor
	draftAttachmentUploads  map[mobileDraftUploadKey]*mobileDraftUpload
	history                 map[string]*mobileTranscriptList
	importCompletions       map[app.WorkKey]*mobileImportCompletion
	historyJump             transcriptJump
	latestSessionEntry      string
	forkMotionTarget        mobileForkPosition
	find                    *mobileConversationFind
	parallelFind            *mobileConversationFind
	parallelFindQueries     map[mobileFindLocation]string
	toolTimelines           map[app.WorkKey]*mobileToolTimeline
	historyRequests         map[app.WorkKey]*mobileHistoryRequest
	gitLoads                map[string]*mobileGitLoadState
	gitSendWait             string
	transcriptImages        *mobileImageCache
	displayAttachmentCaches map[string]*app.AttachmentCache
	requestReveal           mobileRequestReveal
	streamItems             map[string]*mobileStreamItemSignals
	transcriptRevs          map[string]*ui.Signal[uint64]
	lastTranscriptHash      map[string]uint64
}

func main() {
	var a *mobileApp
	var initialNotification string
	mygo.App.OnNotificationClick(func(id string) {
		if a == nil {
			initialNotification = id
			return
		}
		a.notifications.toOpen = id
		a.openQueuedNotification()
	})
	mygo.App.WhenReady(func() {
		a = &mobileApp{
			mobileShared: newMobileShared(),
			model:        app.NewModel(),
			history:      map[string]*mobileTranscriptList{},
		}
		a.notifications.toOpen = initialNotification
		base, err := os.UserConfigDir()
		if err == nil {
			a.directory = filepath.Join(base, "ShiojiMobile")
			err = os.MkdirAll(a.directory, 0700)
		}
		if err != nil {
			a.setupError = err.Error()
			a.directory = ""
		}
		a.rootDirectory = a.directory
		if arg := previewArgument(); strings.HasPrefix(arg, "--preview") {
			a.preview = true
			a.previewRoute = strings.TrimPrefix(arg, "--preview-")
			a.seedPreview()
			a.preferences = a.model.Preferences.Normalized()
		} else if a.directory != "" {
			a.loadLegacyEndpoint()
			a.loadSavedDevices()
			a.loadPreferences()
			a.loadSessionPins()
			a.loadSessionBrowsing()
			a.loadTailnetLastPeers()
			a.loadSessionReloads()
			a.loadNotificationRoutes()
			if len(a.savedDevices.Devices) == 0 && a.endpoint.Address != "" {
				a.loadDeviceFiles()
				a.model.Preferences = a.preferences.Normalized()
				a.stateWriter = a.newDraftWriter()
				a.catalogWriter = app.NewStateWriter(filepath.Join(a.directory, "catalog.json"))
			}
		}
		registerBundledFonts()
		mygo.Theme.SetSource(mygo.ThemeSource(a.preferences.Appearance))
		a.start()
	})
	mygo.App.Run()
}

const mobileBackgroundResyncThreshold = 10 * time.Second

var mobileAppBackgrounded atomic.Bool

func (a *mobileApp) handleForegroundResume(now time.Time) {
	mobileAppBackgrounded.Store(false)
	a.splitRoot().sshPool.SetBackgrounded(false)
	defer a.refresh()
	if a.backgroundedAt.IsZero() {
		return
	}
	away := now.Sub(a.backgroundedAt)
	a.backgroundedAt = time.Time{}
	pathDirty := a.networkPathDirty
	a.networkPathDirty = false
	if mobileclient.ShouldRebuildStaleSockets(away, pathDirty, a.anyPoolDeviceDisconnected()) {
		a.backgroundResyncAt = now
		a.cancelSessionCatalogRefreshes()
		if a.tailnetNeedsBackgroundReset() {
			a.resetTailnetForForeground()
		} else {
			a.wakePoolRoutes()
		}
		a.resyncPoolDevicesAfterBackground()
		return
	}
	// A brief suspension keeps direct SSH sockets. Cover the first foreground
	// frame before DidBecomeActive wakes any disconnected controllers.
	for _, dev := range a.allPoolDevices() {
		if !dev.preview && !dev.model.Connected && dev.endpoint.Address != "" {
			dev.connectionRecoveryUntil = now.Add(sessionCatalogTimeout)
		}
	}
	if a.tailnetNeedsBackgroundReset() {
		a.backgroundResyncAt = now
		a.cancelSessionCatalogRefreshes()
		a.resetTailnetForForeground()
		a.resyncTailnetPoolDevicesAfterBackground()
	}
}

func (a *mobileApp) handleDidBecomeActive() {
	mobileAppBackgrounded.Store(false)
	a.splitRoot().sshPool.SetBackgrounded(false)
	active := a.focusDevice()
	if active == nil {
		active = a
	}
	if active.model == nil || !active.model.Connected || active.model.ConnectionEpoch == "" {
		a.replyActivation++
	}
	if a.backgroundResyncAt.IsZero() || time.Since(a.backgroundResyncAt) >= 2*time.Second {
		a.wakeTailnetForForeground()
		a.retryDisconnectedPoolDevices()
	}
	a.refreshSessionCatalogs()
	a.refresh()
}

func (a *mobileApp) start() {
	preparePlatform(a)
	a.startTailnet()
	mygo.Network.OnChanged(a.handleNetworkPathChanged)
	mygo.Power.OnSuspend(func() {
		mobileAppBackgrounded.Store(true)
		a.splitRoot().sshPool.SetBackgrounded(true)
		a.backgroundedAt = time.Now().Round(0)
		a.flushAllDraftsOnSuspend()
	})
	mygo.Power.OnResume(func() {
		a.handleForegroundResume(time.Now().Round(0))
	})
	mygo.App.OnDidBecomeActive(a.handleDidBecomeActive)
	a.home = a.page("", a.homeView)
	a.sessionListMenu.listen(a, a.home)
	a.devices = a.page("", a.devicesView)
	a.settings = a.page("", a.settingsView)
	mygo.SetBarItems(a.devices, mygo.BarItem{Title: "添加设备", Icon: toolbarImage(plusSymbol), OnClick: func() {
		a.openPair(a.devices, mobileclient.Endpoint{})
	}})
	if _, err := mygo.NewTabs(
		mygo.TabItem{Title: "会话", Icon: tabIconImage(conversationsSymbol), Window: a.home},
		mygo.TabItem{Title: "设备", Icon: tabIconImage(deviceSymbol), Window: a.devices},
		mygo.TabItem{Title: "设置", Icon: tabIconImage(gearSymbol), Window: a.settings},
	); err != nil {
		log.Fatal(err)
	}
	if !a.preview {
		if len(a.savedDevices.Devices) > 0 {
			a.fillConnectionPool()
		} else if a.endpoint.Address != "" {
			a.connect(a.endpoint)
		}
		a.forwards = portforward.New(context.Background(), func(_ []portforward.Mapping) { mygo.RunOnMain(a.refresh) })
	}
	a.configureUIKit()
}

func (a *mobileApp) page(title string, draw func()) *mygo.Window {
	var w *mygo.Window
	w = mygo.NewWindow(mygo.WindowOptions{Title: title, Content: ui.View(func() {
		c := ui.Current()
		a.capturePost()
		sig := a.signals()
		ui.Watch(func() mobileAppearanceSnap {
			return sig.appearanceSig.Get()
		}, func(snap, _ mobileAppearanceSnap) {
			c.SetZoom(snap.InterfaceZoom * mobileBaselineZoom)
			if snap.ReduceMotion {
				c.SetMotion(ui.MotionReduced)
			} else {
				c.SetMotion(ui.MotionSystem)
			}
			if font := snap.InterfaceFont; font != "" && font != "system-ui" {
				light := *ui.LightTheme()
				dark := *ui.DarkTheme()
				light.Font = font + ", system-ui"
				dark.Font = font + ", system-ui"
				c.SetThemes(&light, &dark)
			} else {
				c.SetThemes(ui.LightTheme(), ui.DarkTheme())
			}
		})
		c.Root().Style(style.Background(mobilePalette.canvas))
		ui.Show(func() bool {
			sig.devicesRev.Get()
			sig.detailRev.Get()
			return w != nil && !a.pageCurrent(w)
		}, func() {
			mobilePageBody(func() { mobileMessage("设备连接已释放，请返回重新打开此页面。") })
		}, func() {
			draw()
		})
		ui.Dynamic(func() {
			sig.overlayRev.Get()
			a.fileTransferDialog(w)
		})
		a.showZoomFeedback(w)
		ui.Watch(func() uint64 {
			return sig.detailRev.Get()
		}, func(_, _ uint64) {
			if a.searchAfterDetailBlur && w == a.detail {
				a.searchAfterDetailBlur = false
				c.Root().Focus(ui.FocusOptions{PreventScroll: true})
				a.showSessionSearch()
			}
		})
		ui.Watch(func() uint64 {
			return sig.toastRev.Get()
		}, func(_, _ uint64) {
			if a.attentionFeedback.source == w && a.attentionFeedback.message != "" {
				message := a.attentionFeedback.message
				a.attentionFeedback = attentionShortcutFeedback{}
				c.AddToast(ui.Toast{ID: "attention-shortcut", Title: message, Timeout: 2500 * time.Millisecond})
			}
		})
	}), Hidden: true})
	a.windows[w] = true
	a.windowOwner[w] = a
	w.OnClosed(func() {
		delete(a.windows, w)
		delete(a.windowOwner, w)
		a.enforceConnectionLimit()
	})
	return w
}

func (a *mobileApp) rootPage(w *mygo.Window) bool {
	return w != nil && (w == a.home || w == a.devices || w == a.settings || w == a.detail)
}

func (a *mobileApp) pageCurrent(w *mygo.Window) bool {
	if w == nil || a.closed {
		return false
	}
	if !a.windows[w] {
		return false
	}
	if a.rootPage(w) || w == a.chat || w == a.draftPage || a.archivePages[w.NativeHandle()] == w {
		return true
	}
	owner := a.windowOwner[w]
	return owner == nil || !owner.closed
}

func (a *mobileApp) resetDeviceNavigation(done func(error)) {
	roots := []uintptr{a.home.NativeHandle(), a.devices.NativeHandle(), a.settings.NativeHandle()}
	if a.detail != nil {
		roots = append(roots, a.detail.NativeHandle())
	}
	a.callUIKit("resetDeviceNavigation", map[string][]uintptr{"roots": roots}, done)
}

func (a *mobileApp) refresh() {
	root := a.splitRoot()
	for _, dev := range root.allPoolDevices() {
		dev.collectOperationFeedback()
	}
	if len(root.poolDevices) == 0 {
		root.collectOperationFeedback()
	}
	root.Sync()
}

func (a *mobileApp) selectSession(id string) {
	a.selectConversation(id, transcriptJump{})
}

func (a *mobileApp) positionConversationEntry(id string) {
	if state := a.history[id]; state != nil {
		state.ScrollToEnd()
	}
}

func (a *mobileApp) selectConversation(id string, jump transcriptJump) {
	a.cancelSessionListOpening()
	session := a.sessionByID(id)
	if session.ID != "" {
		location := app.SessionLocation{DeviceID: a.model.Snapshot.DeviceID, WorkspaceID: session.WorkspaceID, SessionID: session.ID}
		if location != a.lastConversation {
			a.previousConversation, a.lastConversation = a.lastConversation, location
		}
	}
	if a.model.SessionID != id {
		if jump.item == "" && id != a.parallel {
			a.positionConversationEntry(id)
			a.model.FoldToolHistory[id] = true
		}
		a.closeConversationFind()
		if a.isParallelPane() {
			a.suspendParallelFind()
		}
		a.historyJump = transcriptJump{}
		if old := a.model.SessionID; old != "" && old != a.parallel {
			a.releaseMarkdownImages(old)
		}
		delete(a.toolTimelines, a.model.WorkKey(id, ""))
		a.model.PruneHistoryCache(id, a.parallel)
		a.replaceReview(nil)
		if !a.isParallelPane() {
			if pane := a.parallelDevice; pane != nil {
				pane.replaceReview(nil)
			}
		}
		a.model.SessionID = id
		if session.ID != "" {
			a.model.WorkspaceID = session.WorkspaceID
		}
		if id == a.parallel {
			a.setParallel("")
		}
		a.save()
		if a.controller != nil && jump.item == "" {
			a.controller.Select(id)
		}
	}
	if jump.item != "" {
		a.closeConversationFind()
		jump.ready = jump.ready || a.controller == nil
		a.historyJump = jump
		if a.controller != nil && !jump.ready {
			model := a.model
			a.controller.SelectHistory(id, jump.thread, jump.item, func(err error) {
				active := &a.historyJump
				if a.model != model || active.session != id || active.thread != jump.thread || active.item != jump.item {
					return
				}
				active.ready = true
				if err != nil {
					active.err = err.Error()
				}
				a.refresh()
			})
		}
	}
	a.refresh()
}

func (a *mobileApp) openSession(id string) { a.openSessionFrom(a.home, id) }

func (a *mobileApp) openSessionFrom(parent *mygo.Window, id string) {
	a.openConversationFrom(parent, id, transcriptJump{})
}

func (a *mobileApp) openConversationFrom(parent *mygo.Window, id string, jump transcriptJump) {
	session := a.sessionByID(id)
	if !a.pageCurrent(parent) || session.ID == "" {
		return
	}
	if jump.item != "" || a.latestSessionEntry != id {
		a.latestSessionEntry = ""
	}
	entering := a.model.SessionID != id || !a.wide && a.chat == nil
	if entering && jump.item == "" && id != a.parallel {
		fresh := a.hasReadyLatestSessionHistory(id, session)
		displayable := hasDisplayableLatestSessionHistory(a.model.Details[id], session)
		if a.model.SessionID == id {
			a.positionConversationEntry(id)
			a.model.FoldToolHistory[id] = true
			read := a.model.HistoryReads[id]
			if a.controller != nil && (!fresh || (read != nil && read.Error != "")) {
				a.controller.Select(id)
			}
		}
		a.latestSessionEntry = ""
		if !displayable && (!a.preview || session.Status.Active()) {
			a.latestSessionEntry = id
			if preview := a.previewLatestHistory; preview != nil && preview.Session.ID == id {
				a.previewLatestHistory = nil
				time.AfterFunc(2*time.Second, func() {
					mygo.RunOnMain(func() {
						a.model.Details[id] = *preview
						a.refresh()
					})
				})
			}
		}
	}
	if a.wide && parent == a.home && id == a.model.SessionID {
		if review := a.currentSplitReview(); review.right {
			review.owner.replaceReview(nil)
		}
	}
	if a.wide {
		if parent == a.home {
			a.padReturnToList = false
			if a.draftPage == nil {
				a.draftOwner, a.draftReturnOwner, a.draftReturnSession = nil, nil, ""
			}
			a.splitRoot().revealPadDetail()
		}
		a.splitRoot().padRoute = padRouteSessions
	}
	a.setFocusedDevice(a)
	a.selectConversation(id, jump)
	if a.chat != nil {
		a.chatOwner = a
		a.updateChatHeader()
		if !a.chatPending && a.sessionLoadingTarget != id {
			a.callUIKit("showPage", map[string]uintptr{"window": a.chat.NativeHandle()}, nil)
		}
		return
	}
	if a.wide && parent == a.home {
		return
	}
	a.pushConversation(parent)
}

func (a *mobileApp) updateChatHeader() {
	if a.chat == nil || a.sessionOpening != nil {
		return
	}
	cur := a.chatOwner
	if cur == nil {
		cur = a.focusDevice()
	}
	s := cur.session()
	scope := cur.conversationHeaderScope(s)
	if s.Title == "" || s.Title == a.chatTitle && scope == a.chatScope {
		return
	}
	if s.Title != a.chatTitle {
		a.chat.SetTitle(s.Title)
	}
	a.chatTitle, a.chatScope = s.Title, scope
	a.callUIKit("conversationTitle", nativePageOptions{Window: a.chat.NativeHandle(), Title: s.Title, Subtitle: scope, InlineScope: isTablet(), ReduceMotion: a.preferences.ReduceMotion}, nil)
}

func (a *mobileApp) pushConversation(parent *mygo.Window) {
	a.pushConversationPage(parent, false, nil)
}

func (a *mobileApp) pushConversationPage(parent *mygo.Window, resizing bool, onPushed func()) {
	if !resizing {
		delete(a.toolTimelines, a.model.WorkKey(a.model.SessionID, ""))
	}
	session := a.session()
	title, scope := session.Title, a.conversationHeaderScope(session)
	opening := a.sessionOpening
	if opening != nil {
		title, scope = opening.title, opening.scope
	}
	var menu mobileContextMenu
	w := a.splitRoot().page(title, func() {
		a.watchConversationFocus()
		sig := a.signals()
		ui.DynamicOn(func() *mobileApp {
			sig.detailRev.Get()
			cur := a.chatOwner
			if cur == nil {
				cur = a.focusDevice()
			}
			return cur
		}, func(cur *mobileApp) {
			if cur == nil {
				return
			}
			menu.drawQueues(cur, a.chat)
			cur.conversation(a.chat, false)
		})
	})
	menu.listen(a.splitRoot(), w)
	a.chatPending = true
	a.mountConversationPage(w, title, scope, opening)
	a.configureNativePage(w, nativePageOptions{Title: title, Subtitle: scope, InlineScope: isTablet(), SlideTabBarWithRoot: true}, func(err error) {
		if a.chat == w {
			a.chatPending = false
		}
		if err != nil || a.chat != w || (a.wide && parent == a.home) {
			w.Close()
		} else {
			if resizing && a.portraitRail {
				parent.PushWithoutAnimation(w)
			} else {
				parent.Push(w)
			}
			a.updateChatHeader()
			if onPushed != nil {
				onPushed()
			}
			if resizing {
				a.collapseInspector(w)
			}
			if isTablet() {
				a.callUIKit("tabsHidden", map[string]bool{"hidden": true, "reduceMotion": a.preferences.ReduceMotion}, nil)
			}
		}
	})
}

func (a *mobileApp) mountConversationPage(w *mygo.Window, title, scope string, opening *sessionListTarget) {
	a.chat, a.chatOwner, a.chatTitle, a.chatScope = w, a, title, scope
	w.OnClosed(func() {
		if cur := a.chatOwner; cur != nil && cur.find != nil && cur.find.owner == w {
			cur.closeConversationFind()
		}
		if a.chat == w {
			a.chat, a.chatOwner, a.chatPending, a.chatTitle, a.chatScope = nil, nil, false, "", ""
		}
		for _, dev := range a.allPoolDevices() {
			dev.promotedDraftSession, dev.promotedDraftOperation = "", ""
		}
		a.sessionLoadingTarget = ""
		if opening != nil && a.sessionOpening == opening {
			a.sessionOpening = nil
			a.cancelSessionListOpening()
		}
		if isTablet() {
			a.callUIKit("tabsHidden", map[string]bool{"hidden": false, "reduceMotion": a.preferences.ReduceMotion}, nil)
		}
		a.refresh()
	})
	mygo.SetBarItems(w,
		mygo.BarItem{Title: "会话活动", Icon: toolbarImage(moreSymbol), OnClick: func() {
			if a.sessionOpening == nil {
				cur := a.chatOwner
				if cur == nil {
					cur = a.focusDevice()
				}
				cur.openActivity(w, cur.model.SessionID)
			}
		}},
	)
}

func (a *mobileApp) openDraft(parent *mygo.Window) {
	a.cancelSessionListOpening()
	if a.draftPage == nil && (parent == a.home || a.isOtherPhoneTab(parent)) && a.filter.DeviceID != "" {
		workspaceID := a.filter.WorkspaceID
		if workspaceID == "" {
			if dev := a.poolDevice(a.filter.DeviceID); dev != nil {
				if ws := dev.workspace(dev.model.WorkspaceID); ws.ID != "" && !ws.Archived {
					workspaceID = ws.ID
				}
			}
		}
		if workspaceID == "" {
			for _, ws := range a.orderedWorkspaces(a.browseCatalogs()) {
				if ws.location.DeviceID == a.filter.DeviceID {
					workspaceID = ws.location.WorkspaceID
					break
				}
			}
		}
		if workspaceID != "" {
			a.openSessionListTarget(sessionListTarget{
				draftParent: parent,
				location:    app.SessionLocation{DeviceID: a.filter.DeviceID, WorkspaceID: workspaceID},
			})
			return
		}
	}
	target := a.focusDevice()
	if a.owner != nil {
		target = a
	}
	if !target.hasActiveWorkspace() {
		for _, ws := range a.orderedWorkspaces(a.browseCatalogs()) {
			if dev, err := a.acquireDevice(ws.location.DeviceID, acquireDraft); err == nil {
				dev.model.WorkspaceID = ws.location.WorkspaceID
				target = dev
				break
			}
		}
	}
	target.presentDraft(parent, false)
}

func (a *mobileApp) hasActiveWorkspace() bool {
	for _, ws := range a.model.Snapshot.Workspaces {
		if !ws.Archived {
			return true
		}
	}
	return false
}

func (a *mobileApp) presentDraft(parent *mygo.Window, startAtTop bool) {
	if a.draftPage != nil {
		return
	}
	if a.wide && a.detail != nil {
		a.enterPadInlineDraft()
		return
	}
	current := a.workspace(a.model.WorkspaceID)
	if current.ID == "" || current.Archived {
		a.model.WorkspaceID = ""
		for _, ws := range a.model.Snapshot.Workspaces {
			if !ws.Archived {
				a.model.WorkspaceID = ws.ID
				break
			}
		}
	}
	restoring := a.portraitRail && a.draftOwner == a
	if !restoring {
		a.draftReturnOwner = a
		a.draftReturnSession = a.model.SessionID
	}
	a.draftOwner = a
	a.closeConversationFind()
	a.model.SessionID = ""
	a.rebindHomeDraftAttachments()
	a.gitSendWait = ""
	if ws := a.model.WorkspaceID; ws != "" && !a.model.HasDraftContent("home") && !a.model.HasPendingInputForSession("") {
		key := "workspace:" + ws
		delete(a.model.GitEpochs, key)
		if state := a.gitLoads[key]; state != nil {
			state.tag = ""
		}
	}
	a.loadGit(a.model.WorkspaceID)
	var w *mygo.Window
	w = a.splitRoot().page("新建会话", func() {
		type draftPageKey struct {
			promoted bool
			owner    *mobileApp
		}
		sig := a.signals()
		ui.DynamicOn(func() draftPageKey {
			sig.detailRev.Get()
			if a.chat == w {
				cur := a.chatOwner
				if cur == nil {
					cur = a.focusDevice()
				}
				return draftPageKey{promoted: true, owner: cur}
			}
			cur := a.draftOwner
			if cur == nil {
				cur = a.focusDevice()
			}
			return draftPageKey{promoted: false, owner: cur}
		}, func(k draftPageKey) {
			if k.owner == nil {
				return
			}
			if k.promoted {
				k.owner.watchConversationFocus()
				k.owner.conversation(w, false)
				return
			}
			k.owner.newConversationView(startAtTop)
			startAtTop = false
		})
	})
	a.draftPage = w
	w.OnClosed(func() {
		if a.draftPage != w {
			return
		}
		owner := a.draftOwner
		retOwner := a.draftReturnOwner
		retSession := a.draftReturnSession
		a.draftPage, a.draftOwner, a.draftReturnOwner, a.draftReturnSession = nil, nil, nil, ""
		if retOwner != nil && !retOwner.closed && retOwner.model.SessionID == "" && retSession != "" {
			retOwner.selectSession(retSession)
		}
		if owner != nil && !owner.closed {
			owner.gitSendWait = ""
			owner.save()
		}
		a.refresh()
	})
	a.draftFromRail = a.portraitRail
	a.draftFromOtherTab = a.isOtherPhoneTab(parent)
	a.draftIsForm = isTablet() && !a.draftFromRail
	if a.draftIsForm {
		a.callUIKit("presentForm", map[string]uintptr{"window": w.NativeHandle()}, func(err error) {
			if err != nil {
				w.Close()
			}
		})
	} else {
		if a.portraitRail && parent == a.home && a.chat != nil {
			parent = a.chat
		}
		// The first submission can promote this page in place to a conversation.
		options := nativePageOptions{SlideTabBarWithRoot: true}
		if restoring {
			a.configureNativePage(w, options, func(err error) {
				if err == nil && !a.wide && a.draftPage == w && a.pageCurrent(parent) {
					parent.PushWithoutAnimation(w)
				} else {
					w.Close()
				}
			})
		} else {
			a.pushNativePage(parent, w, options)
		}
	}
}

func (a *mobileApp) session() domain.Session { return a.sessionByID(a.model.SessionID) }

func (a *mobileApp) sessionByID(id string) domain.Session {
	for _, session := range a.model.Snapshot.Sessions {
		if session.ID == id {
			return session
		}
	}
	return domain.Session{}
}

func (a *mobileApp) workspace(id string) domain.Workspace {
	for _, ws := range a.model.Snapshot.Workspaces {
		if ws.ID == id {
			return ws
		}
	}
	return domain.Workspace{}
}

type cachedCatalog struct {
	Snapshot  domain.Snapshot
	Readiness domain.Readiness
}

func readCachedCatalog(directory, deviceID string) cachedCatalog {
	var cached cachedCatalog
	if deviceID != "" {
		if data, err := os.ReadFile(filepath.Join(directory, "catalog.json")); err == nil &&
			json.Unmarshal(data, &cached) == nil && cached.Snapshot.DeviceID == deviceID {
			cached.Readiness = redactRuntimeReadiness(cached.Readiness)
			return cached
		}
	}
	return cachedCatalog{}
}

func (a *mobileApp) loadLegacyEndpoint() {
	data, err := os.ReadFile(filepath.Join(a.directory, "device.json"))
	if err == nil {
		err = json.Unmarshal(data, &a.endpoint)
	}
	if err != nil && !os.IsNotExist(err) {
		a.setupError = err.Error()
	}
}

func (a *mobileApp) loadDeviceFiles() {
	if err := a.model.Load(filepath.Join(a.directory, "state.json")); err != nil && !os.IsNotExist(err) {
		a.setupError = err.Error()
	}
	if cached := readCachedCatalog(a.directory, a.endpoint.DeviceID); cached.Snapshot.DeviceID != "" {
		observed := cached.Snapshot.ObservedAt
		// A dated disk cache must not set this launch's worker clock.
		cached.Snapshot.ObservedAt = time.Time{}
		a.model.ApplySnapshot(cached.Snapshot)
		a.model.Snapshot.ObservedAt = observed
		a.model.Readiness = cached.Readiness
	}
}

func (a *mobileApp) newDraftWriter() *app.StateWriter {
	writer := app.NewStateWriter(filepath.Join(a.directory, "state.json"))
	writer.SetDebounce(350 * time.Millisecond)
	var failed atomic.Bool
	writer.SetInvalidate(func() {
		_, err := writer.Result()
		next := err != nil
		if failed.Swap(next) == next {
			return
		}
		// A synchronous flush can be waiting for the writer on the UI thread.
		go mygo.RunOnMain(func() {
			if a.stateWriter == writer {
				a.refresh()
			}
		})
	})
	return writer
}

func (a *mobileApp) draftSaveFailed() bool {
	if a.draftEncodingFailed {
		return true
	}
	if a.stateWriter == nil {
		return false
	}
	_, err := a.stateWriter.Result()
	return err != nil
}

func (a *mobileApp) save() error {
	if a.stateWriter == nil {
		return nil
	}
	for _, state := range a.model.DeviceStates {
		state.Readiness = redactRuntimeReadiness(state.Readiness)
	}
	data, err := a.model.EncodeState()
	if a.draftEncodingFailed != (err != nil) {
		a.draftEncodingFailed = err != nil
		a.refresh()
	}
	if err != nil {
		return err
	}
	a.stateWriter.Queue(data)
	return nil
}

func (a *mobileApp) flushDrafts() error {
	if a.updateSaveTimer != nil {
		a.updateSaveTimer.Stop()
		a.updateSaveTimer = nil
		a.saveCatalog()
	}
	if err := a.save(); err != nil {
		return err
	}
	if a.stateWriter == nil {
		return nil
	}
	return a.stateWriter.FlushLatest()
}

func (a *mobileApp) flushAllDraftsOnSuspend() {
	root := a.splitRoot()
	if root.prefsWriter != nil {
		_ = root.prefsWriter.FlushLatest()
	}
	if root.stateWriter != nil {
		_ = root.flushDrafts()
	}
	for _, dev := range root.poolDevices {
		if dev != nil && dev.stateWriter != nil {
			_ = dev.flushDrafts()
		}
	}
}

func (a *mobileApp) identity() (ssh.Signer, error) {
	if a.signer != nil {
		return a.signer, nil
	}
	secrets := mygo.Secrets.Service("ai.shioji.mobile")
	const keyID = "execution-device-key"
	privateKey, err := secrets.Get(keyID)
	if err != nil && !errors.Is(err, mygo.ErrSecretNotFound) {
		return nil, err
	}
	if len(privateKey) == 0 {
		_, key, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return nil, err
		}
		if err := secrets.Set(keyID, key); err != nil {
			return nil, err
		}
		privateKey = key
	}
	if len(privateKey) != ed25519.PrivateKeySize {
		return nil, fmt.Errorf("钥匙串中的 SSH 密钥格式不正确")
	}
	a.signer, err = ssh.NewSignerFromKey(ed25519.PrivateKey(privateKey))
	return a.signer, err
}

func (a *mobileApp) connect(endpoint mobileclient.Endpoint) {
	signer, err := a.identity()
	if err != nil {
		a.setupError = err.Error()
		return
	}
	if a.cancel != nil {
		a.cancel()
	}
	a.releaseMarkdownImages("")
	a.retireAgentSignIns()
	a.queueSaves = nil
	a.gitLoads = nil
	a.gitSendWait = ""
	a.model.Connected = false
	a.model.ConnectionPhase = app.ConnectionOpening
	a.model.ConnectionError = ""
	a.model.DevicePaths = nil
	clear(a.model.HistoryReads)
	var c *app.Controller
	if paths := a.authenticatedPaths(a.savedDevice(endpoint.DeviceID), signer); endpoint.DeviceID != "" && len(paths) != 0 {
		c = app.NewAuthenticatedDeviceController(a.directory, endpoint.DeviceID, endpoint.RouteID(), paths)
		if endpoint.LinuxArch != "" {
			c.AuthenticatedWorkerArtifact = mobileclient.LinuxWorkerArtifact(endpoint.LinuxArch)
		}
	} else {
		c = app.NewController(a.directory)
		c.ExpectedDeviceID = endpoint.DeviceID
		route := a.routeDial()
		pool := a.splitRoot().sshPool
		c.Dial = func(ctx context.Context) (net.Conn, error) { return pool.DialRoute(ctx, endpoint, signer, route) }
	}
	c.RestoreOperations = a.model.RestoredSubmissionQueries()["local"]
	a.controller = c
	ctx, cancel := context.WithCancel(context.Background())
	a.cancel = cancel
	var queued atomic.Bool
	c.SetInvalidate(func() {
		// Let the controller keep accepting events while the UI is busy.
		// Clear before draining so arrivals during the drain get a wake too.
		if !queued.CompareAndSwap(false, true) {
			return
		}
		go mygo.RunOnMain(func() {
			queued.Store(false)
			if a.controller == c && len(c.Updates) != 0 {
				a.applyUpdates(c)
			}
		})
	})
	if a.model.SessionID != "" {
		c.Select(a.model.SessionID)
	}
	if a.parallel != "" {
		c.Do(app.Job{Method: "$visible", Input: []string{a.parallel}})
	}
	go c.Run(ctx)
}

func (a *mobileApp) applyUpdates(controller *app.Controller) {
	oldID := a.model.SessionID
	oldEpoch := a.model.ConnectionEpoch
	for {
		select {
		case update := <-controller.Updates:
			previous := a.model.ConnectionPhase
			update(a.model)
			a.connectionPhaseChanged(previous)
		default:
			a.model.Readiness = redactRuntimeReadiness(a.model.Readiness)
			a.model.Snapshot.PendingRequests = mobileclient.LivePendingRequests(a.model)
			a.model.Preferences = a.preferences.Normalized()
			if oldEpoch != a.model.ConnectionEpoch {
				a.resetMarkdownImageFetches()
				a.gitSendWait = ""
			}
			if a.activeDraftWindow() != nil && (a.draftOwner == nil || a.draftOwner == a) && a.model.SessionID == "" && a.model.WorkspaceID != "" {
				a.requestGit(a.model.WorkspaceID, false)
			}
			if oldID != "" && a.model.SessionID == "" && a.sessionByID(oldID).ID == "" {
				controller.Select("")
				if a.chat != nil && a.chatOwner == a && a.sessionOpening == nil {
					a.callUIKit("popPage", map[string]uintptr{"window": a.chat.NativeHandle()}, nil)
				}
			}
			if a.endpoint.DeviceID == "" && a.model.Connected && a.model.Snapshot.DeviceID != "" {
				a.endpoint.DeviceID = a.model.Snapshot.DeviceID
				a.storeEndpoint(a.endpoint)
				if e := a.rememberDevice(a.endpoint, true); e != nil {
					a.setupError = e.Error()
				} else if a.owner == nil {
					a.poolDevices[a.endpoint.DeviceID] = a
					_, _ = a.devicePool.TryAcquire(a.endpoint.DeviceID, nil, nil)
					if a.focusedDeviceID == "" {
						a.focusedDeviceID = a.endpoint.DeviceID
					}
				}
			}
			if a.model.Connected && a.endpoint.DeviceID != "" && a.model.Snapshot.DeviceID == a.endpoint.DeviceID {
				a.splitRoot().observeNavigationOrder(a.model.Snapshot)
				a.splitRoot().updateArchivedBrowseScope(a.model.Snapshot)
			}
			a.selectAcceptedFirstSubmission()
			if a.model.SessionID != oldID && a.model.SessionID != "" {
				controller.Select(a.model.SessionID)
				a.completeDraftSubmission(a.model.SessionID)
			}
			a.resumeAgentSignIns()
			a.reconcileQueueEdits()
			a.queueUpdateSave()
			a.deliverNotifications()
			a.completeSessionListOpening()
			a.syncSessionStops()
			a.updateChatHeader()
			a.refresh()
			return
		}
	}
}

// Throttle encoding from the event pump only. Explicit draft saves and
// operation persistence stay synchronous, including the flush on suspend.
func (a *mobileApp) queueUpdateSave() {
	if a.updateSaveTimer != nil || a.stateWriter == nil && a.catalogWriter == nil {
		return
	}
	if delay := 200*time.Millisecond - time.Since(a.lastUpdateSave); delay > 0 {
		a.updateSaveTimer = time.AfterFunc(delay, func() {
			mygo.RunOnMain(func() {
				if !a.closed && a.updateSaveTimer != nil {
					a.saveUpdates()
				}
			})
		})
		return
	}
	a.saveUpdates()
}

func (a *mobileApp) saveUpdates() {
	if a.updateSaveTimer != nil {
		a.updateSaveTimer.Stop()
		a.updateSaveTimer = nil
	}
	a.lastUpdateSave = time.Now()
	a.save()
	a.saveCatalog()
}

func (a *mobileApp) saveCatalog() {
	if a.catalogWriter == nil || !a.model.Connected || a.endpoint.DeviceID == "" {
		return
	}
	snapshot := a.model.Snapshot
	if snapshot.DeviceID != a.endpoint.DeviceID ||
		snapshot.Generation == a.cachedGeneration && a.model.Sequence == a.cachedSequence {
		return
	}
	cached := cachedCatalog{Snapshot: snapshot, Readiness: redactRuntimeReadiness(a.model.Readiness)}
	cached.Snapshot.Operations = nil
	cached.Snapshot.Sequence = a.model.Sequence
	if data, err := json.Marshal(cached); err == nil {
		a.cachedGeneration, a.cachedSequence = snapshot.Generation, cached.Snapshot.Sequence
		a.catalogWriter.Queue(data)
	}
}

func (a *mobileApp) storeEndpoint(endpoint mobileclient.Endpoint) bool {
	if a.directory == "" {
		a.setupError = "无法保存设备配置"
		return false
	}
	data, err := json.Marshal(endpoint)
	if err == nil {
		path := filepath.Join(a.directory, "device.json")
		temp := path + ".tmp"
		err = os.WriteFile(temp, data, 0600)
		if err == nil {
			err = os.Rename(temp, path)
		}
	}
	if err != nil {
		a.setupError = err.Error()
		return false
	}
	a.endpoint = endpoint
	return true
}

func (a *mobileApp) submit(steer bool, editor *mobileDraftEditor) {
	if a.draftSaveFailed() {
		return
	}
	m := a.model
	target := a.draftTarget()
	parallel := editor != nil && editor.target.session != target.session
	if parallel {
		target = a.parallelDraftTarget()
	}
	if editor != nil && (editor.model != m || target.key == "" || editor.target != target || editor.pending()) {
		return
	}
	if editor != nil && editor.Publish(m, target.key) {
		a.save()
	}
	if a.tryCompactionCommand(editor) {
		return
	}
	if session := a.sessionByID(target.session); session.ID != "" {
		compact := a.compaction(session)
		if compact.phase == mobileCompactionSending && !session.Status.Active() {
			m.Error = "压缩操作接纳后即可发送"
			return
		}
		if work := compact.action(session); steer && work != nil && work.State.Active() {
			m.Error = "压缩期间可以将消息加入待发队列"
			return
		}
	}
	if !parallel && target.session == "" && m.Connected && a.controller != nil && m.HasDraftContent(target.key) && a.gitBlocksSend(target.workspace) {
		a.requestGit(target.workspace, true)
		if a.gitLoading(target.workspace) {
			a.gitSendWait = "workspace:" + target.workspace
		}
		if m.Error == mobileGitCheckingSubmissionError {
			m.Error = ""
		}
		a.refresh()
		return
	}
	begin := m.BeginMessage
	if parallel {
		begin = func(steer bool) (domain.Submission, string, string, error) {
			return m.BeginMessageInSession(target.session, steer)
		}
	}
	in, method, turn, err := begin(steer)
	if err != nil {
		m.Error = err.Error()
		return
	}
	a.presentAndDeliverSubmission(editor, in, method, turn, ui.Rect{})
}

func (a *mobileApp) presentAndDeliverSubmission(editor *mobileDraftEditor, in domain.Submission, method, turn string, source ui.Rect) {
	m := a.model
	var arrival *mobileQueueArrival
	if editor != nil {
		switch method {
		case "turn.enqueue":
			arrival = editor.queueMotion.enqueueSubmission(in, editor.inputBounds)
		case "turn.steer", "session.submit":
			send := &editor.sendScroll
			send.begin(in.OperationID, m.ConversationGeneration(), editor.inputBounds, method == "turn.steer", false)
			if source.W > 0 {
				send.source = source
				send.fromNotice = true
			}
			send.keyboardComposer = editor.keyboardVisible || editor.trackingKeyboard
			if in.SessionID != "" && !in.Continue && !m.SubmissionKeepsDraft(in.OperationID) {
				editor.Depart(in.OperationID)
			}
			if in.SessionID == "" {
				motion := editor.sendScroll
				motion.workspace = in.WorkspaceID
				motion.began = time.Now()
				a.newSessionSend = &mobileFirstSubmission{mobileSendScroll: motion, input: in}
				editor.sendScroll.finishCurrent()
			} else if !in.Continue {
				send.setProvisional(&domain.Item{
					ID: "input:" + in.OperationID, TurnID: turn, Kind: "user", Status: "dispatching", Final: true,
					Text: in.Text, Attachments: in.Attachments, Skills: in.Skills, ReferencePositions: in.ReferencePositions,
				}, m.ConversationGeneration())
			}
		}
	}
	if a.previewConversationMotion != "" {
		a.previewAcceptMotion(in, method, turn)
		return
	}
	a.deliverSubmissionWithArrival(in, method, turn, arrival)
}

func (a *mobileApp) deliverSubmission(in domain.Submission, method, turn string) {
	a.deliverSubmissionWithArrival(in, method, turn, nil)
}

func (a *mobileApp) deliverSubmissionWithArrival(in domain.Submission, method, turn string, arrival *mobileQueueArrival) {
	var input any = in
	if method == "turn.steer" {
		input = protocol.SteerInput{Input: in, TurnID: turn}
	}
	a.deliverInputWithArrival(in, method, input, "消息未发送，草稿已保留", arrival)
}

func (a *mobileApp) deliverInput(in domain.Submission, method string, input any, unsent string) {
	a.deliverInputWithArrival(in, method, input, unsent, nil)
}

func (a *mobileApp) deliverInputWithArrival(in domain.Submission, method string, input any, unsent string, arrival *mobileQueueArrival) {
	m := a.model
	a.splitRoot().operationHistory.AcknowledgeSubmissionFailures(app.SessionLocation{
		DeviceID: a.endpoint.DeviceID, WorkspaceID: in.WorkspaceID, SessionID: in.SessionID,
	})
	if err := a.save(); err != nil {
		if arrival != nil {
			arrival.provisional = false
		}
		m.Reject(in, unsent)
		a.refresh()
		return
	}
	job := app.Job{Method: method, Input: input, ConnectionEpoch: m.ConnectionEpoch, Apply: func(m *app.Model, data json.RawMessage, err error) {
		var operation domain.Operation
		if err == nil {
			err = json.Unmarshal(data, &operation)
		}
		if err != nil {
			if arrival != nil {
				arrival.provisional = false
			}
			m.SubmissionError(in, err)
		} else {
			if in.QuestionReply != nil {
				a.asyncAnswers.Receipt(operation)
			}
			m.Accepted(in, operation)
			if arrival != nil {
				arrival.confirmed = operation.State == domain.OperationConfirmed
				if operation.State.ReceiptObserved() && !arrival.confirmed {
					arrival.provisional = false
				}
			}
			if m == a.model {
				a.noteFirstSubmissionReceipt(operation)
			}
		}
	}}
	controller, writer := a.controller, a.stateWriter
	if controller == nil || writer == nil {
		if arrival != nil {
			arrival.provisional = false
		}
		m.Reject(in, "执行设备暂时无法接纳提交")
		a.save()
		a.refresh()
		return
	}
	a.refresh()
	go func() {
		err := writer.FlushLatest()
		mygo.RunOnMain(func() {
			switch {
			case err != nil:
				if arrival != nil {
					arrival.provisional = false
				}
				m.Reject(in, unsent)
			case a.controller != controller || !m.Connected || !controller.Do(job):
				if arrival != nil {
					arrival.provisional = false
				}
				m.Reject(in, "执行设备暂时无法接纳提交")
			default:
				return
			}
			a.save()
			a.refresh()
		})
	}()
}
