// Package ui renders Shioji with MyGo's native components; no WebView is used.
package ui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/egoist/mygo"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	n "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/richtext"
	"shioji/internal/app"
	"shioji/internal/attachments"
	"shioji/internal/conversationui"
	"shioji/internal/domain"
	"shioji/internal/protocol"
	"shioji/internal/transport"
)

type editBinding struct {
	Text      string
	LastModel string
}

type View struct {
	goalActions                      map[app.WorkKey]bool
	schedules                        *schedulePageState
	remoteUploadJobs                 map[string]*remoteUploadJob
	remoteUploadRemember             map[string]bool
	workerUpdateConfirm              *workerUpdateConfirmation
	interfaceZoomToast               bool
	imagePreviewScroll               func(n.InputEvent) bool
	globalSidebar                    *quickSidebar
	portForward                      *portForwardDraft
	devicePower                      map[string]*devicePowerUI
	artideckDevices                  map[string]*artideckDeviceState
	artideckStage                    *artideckStageUI
	artideckLibrary                  *artideckLibraryUI
	backgroundChanges                map[string]backgroundChange
	feedback                         *conversationFeedback
	feedbackScope                    feedbackSource
	feedbackSelection                int
	feedbackDetail, feedbackOriginal bool
	feedbackStatusID                 string
	feedbackPinnedID                 string
	feedbackStatuses                 []conversationStatus
	feedbackGitWait                  string
	feedbackObservedError            string
	submissionCheckError             map[string]string
	draftSaveError                   string
	historyPage                      *conversationHistory
	sessionLoad                      *sessionLoading
	sessionStops                     map[string]*sessionStop
	historyBaseline                  bool
	historyTarget                    string
	workSourceTarget                 app.WorkKey
	deviceConnectionSave             *deviceConnectionSave
	pathNotice                       devicePathNotice
	sshExpectedDevice                string
	tailnet                          *tailnetUI
	sshTailnetPeer                   string
	commentTagEntries                map[string]time.Time

	pendingCommentInsertions []diffCommentInsertion

	commentResources     map[string]*diffCommentResource
	commentTagBounds     map[*richtext.Attachment]n.Rect
	nextCommentTagBounds map[*richtext.Attachment]n.Rect
	diffLocateSequence   uint64

	navigationSave                                                                                                  *navigationSave
	navigationSaveError                                                                                             string
	navigationGeometry                                                                                              navigationGeometry
	navigationDrag                                                                                                  *navigationDragState
	navigationScroll                                                                                                n.ScrollState
	conversationImport                                                                                              *conversationImportUI
	runningProgress                                                                                                 *runningProgress
	runningGroup, runningReasoning, activityTurn                                                                    string
	reasoningStreams                                                                                                map[string]*reasoningStreamEntry
	contextInputs                                                                                                   map[app.WorkKey]*contextInputUI
	contextRowKeys                                                                                                  map[app.WorkKey]string
	requestActionsState                                                                                             map[app.WorkKey]*requestActionState
	workPanels                                                                                                      map[app.WorkKey]*workPanelUI
	delegatedHighlight                                                                                              *delegatedChildHighlight
	delegatedHighlightSeq                                                                                           uint64
	workspaceTools                                                                                                  map[string]*workspaceToolsUI
	hookManagement                                                                                                  map[string]*hookManagementUI
	skillManagement                                                                                                 map[string]*skillManagementUI
	skillReturn                                                                                                     *skillManagementReturn
	directoryPicker                                                                                                 *directoryPicker
	toolServices                                                                                                    map[string]*toolServicesUI
	servicePreparations                                                                                             map[string]*servicePreparationUI
	servicePreparationRestored                                                                                      bool
	workerMigrations                                                                                                map[string]*workerMigrationUI
	workerMigrationRestored                                                                                         bool
	sshHostKey                                                                                                      *transport.SSHHostKey
	sshTerminal                                                                                                     *sshSetupTerminal
	remoteTerminal                                                                                                  *RemoteTerminalWindow
	localTerminalOpener                                                                                             func(string) error
	localTerminalErrors                                                                                             chan error
	agentSignIns                                                                                                    map[string]*agentSignInUI
	welcome                                                                                                         *welcomeFlow
	composerDocuments                                                                                               map[string]*composerDocument
	fileMention                                                                                                     *fileMention
	finds                                                                                                           map[string]*conversationFind
	searchResultsQuery                                                                                              string
	historyRowBounds                                                                                                map[string]n.Rect
	historyScrollY                                                                                                  float32
	historyViewport                                                                                                 n.Rect
	indicatorState                                                                                                  conversationui.IndicatorTurnState
	historyExit                                                                                                     *historyRestartMotion
	historyFocus                                                                                                    string
	historyForked                                                                                                   map[string]bool
	historyChecked                                                                                                  map[string]string
	historyBusy                                                                                                     map[string]bool
	historyInFlight                                                                                                 map[string]bool
	sessionReloads                                                                                                  map[string]*sessionReloadUI
	notificationDeliveries                                                                                          []nativeNotificationDelivery
	nativeWindow                                                                                                    *mygo.Window
	settings                                                                                                        *Settings
	notificationContext                                                                                             context.Context
	cancelNotifications                                                                                             context.CancelFunc
	viewportWidth                                                                                                   float32
	previousSession, previousWorkspace                                                                              string
	OpenSettings                                                                                                    func()
	services                                                                                                        n.Services
	recoveries                                                                                                      map[string]*recoveryState
	paneFocusVersion                                                                                                uint64
	outline                                                                                                         *conversationOutline
	toolTitles                                                                                                      *conversationui.ToolTitleCache
	transcriptCache                                                                                                 *transcriptProjection
	bodyGapCache                                                                                                    bodyMetadataGapCache
	labelWidthCache                                                                                                 map[textWidthKey]float32
	parent, secondary                                                                                               *View
	visibleSessions                                                                                                 map[string]string
	visibleCompletions                                                                                              map[string]app.CompletedReply
	attachmentStore                                                                                                 *attachments.Repository
	attachmentCache                                                                                                 *app.AttachmentCache
	attachmentImages                                                                                                map[string]*attachmentImage
	markdownImages                                                                                                  *markdownImageCache
	attachmentUploading                                                                                             map[string]bool
	attachmentPreparing                                                                                             map[string]int
	attachmentPreview                                                                                               *attachmentPreview
	navVisibility                                                                                                   map[string]*navVisibility
	workspaceEditor                                                                                                 *workspaceEditor
	rename                                                                                                          *sessionRename
	titleRegen                                                                                                      map[string]*titleRegenState
	archive                                                                                                         *archiveUI
	archivePolicyPending                                                                                            map[string]string
	archiveChanges                                                                                                  map[archiveChangeKey]*archiveChange
	undoToast                                                                                                       *undoToastState
	undoToastSeq                                                                                                    uint64
	lastVisibleSessions                                                                                             []app.SessionLocation
	pastePlainOnce                                                                                                  bool
	quoteSelection                                                                                                  *quoteSelectionState
	quoteHighlight                                                                                                  *quoteHighlightState
	quoteExcerpts                                                                                                   map[string]string
	expandedSentQuotes                                                                                              map[string]bool
	imageMarkups                                                                                                    map[string]*imageMarkupSidecar
	imageMarkupModal                                                                                                *imageMarkupEditorState
	sideChats                                                                                                       map[string]*sideChatDrawerState
	pendingSideChatFork                                                                                             *sideChatForkPrefill
	migrationModal                                                                                                  *sessionMigrationModalState
	currentTranscriptRow                                                                                            int
	activityMarkdown                                                                                                markdown.Options
	secretAnswers                                                                                                   map[string]string
	secretBindings                                                                                                  map[string]*editBinding
	activityPatches                                                                                                 map[string]*activityPatch
	replyStreams                                                                                                    map[string]*replyStream
	replySource                                                                                                     replyHistorySource
	replyEpoch                                                                                                      string
	replyFrame                                                                                                      uint64
	replyLatestOrder                                                                                                int64
	replyCatchupAfter                                                                                               int64
	toolMotions                                                                                                     map[string]*toolDisclosureMotion
	pendingToolReveal                                                                                               *pendingToolReveal
	toolArrivals                                                                                                    *toolArrivalState
	frameTime                                                                                                       time.Time
	transientDisconnect                                                                                             map[string]time.Time
	toolsAnimating                                                                                                  bool
	homeSend                                                                                                        *homeSendPresentation
	previousSends                                                                                                   []presentedSend
	sent                                                                                                            *sentMessageMotion
	sessionEntry                                                                                                    *sessionEntryMotion
	composerHadFocus                                                                                                bool
	focusComposer                                                                                                   bool
	queueCommands                                                                                                   map[app.WorkKey]*queueCommandState
	queueDrag                                                                                                       *queuedRowDrag
	queueSources                                                                                                    map[string]queuedMessageSource
	queueSourceSession                                                                                              string
	queueSourceEpoch                                                                                                string
	queueArrivals                                                                                                   []*queuedArrivalMotion
	queueDisplay                                                                                                    domain.QueueState
	composerHeightKey                                                                                               string
	composerInputHeight                                                                                             float32
	composerNaturalHeight                                                                                           float32
	composerChromeHeight                                                                                            float32
	composerEditID                                                                                                  string
	composerHeightUntil                                                                                             time.Time
	composerBounds                                                                                                  n.Rect
	inputBounds                                                                                                     n.Rect
	reduceMotion                                                                                                    bool
	draftBindings                                                                                                   map[string]*editBinding
	answerBindings                                                                                                  map[string]*editBinding
	customBindings                                                                                                  map[string]*editBinding
	Saver                                                                                                           *app.StateWriter
	lastQueued                                                                                                      []byte
	lastState                                                                                                       []byte
	lastQueueEncode                                                                                                 time.Time
	Model                                                                                                           *app.Model
	Controller                                                                                                      *app.Controller
	StatePath                                                                                                       string
	lists                                                                                                           map[string]*n.ListState
	nav                                                                                                             n.ListState
	navReveal                                                                                                       string
	fileLink                                                                                                        *fileLinkState
	md                                                                                                              markdown.Options
	mermaid                                                                                                         *mermaidCache
	permissionOpen                                                                                                  bool
	runMenu                                                                                                         runMenuPhase
	devices                                                                                                         bool
	selected                                                                                                        string
	selectedDevice                                                                                                  string
	deviceSelected                                                                                                  string
	deviceList                                                                                                      bool
	deviceTab                                                                                                       string
	deviceProfile                                                                                                   *deviceProfileEditor
	deviceSearch                                                                                                    string
	deviceStorageStates                                                                                             map[string]*deviceStorageState
	clientStorageState                                                                                              *deviceStorageState
	sshCheck                                                                                                        sshCheckPhase
	sshSetup                                                                                                        app.DeviceSetupCheck
	sshAgents                                                                                                       *deviceAgentEditor
	sshName, sshTarget, sshPort, sshError, sshRequest                                                               string
	remoteWorkspaceOpen                                                                                             bool
	remoteWorkspaceConnection, remoteWorkspaceName, remoteWorkspacePath, remoteWorkspaceExtra, remoteWorkspaceError string
	remoteWorkspaceRequest                                                                                          string
	remoteWorkspaceBusy                                                                                             bool
	createdWorkspaceID, createdWorkspaceName, createdWorkspaceKey                                                   string
	workspaceCreation                                                                                               *workspaceCreation
	importCompletion                                                                                                *conversationImportCompletion
	collapsedWorkspaces, collapsedGroups                                                                            map[string]bool
	dockHeight                                                                                                      float32
	returnToLatestVisible                                                                                           bool
	searchOpen                                                                                                      bool
	searchInput                                                                                                     n.Handle
	searchText, searchSent                                                                                          string
	searchCursor                                                                                                    string
	searchRequest                                                                                                   uint64
	searchPending, searchFailed                                                                                     int
	searchProblem                                                                                                   string
	searchResults                                                                                                   []domain.SearchResult
	searchList                                                                                                      n.ListState
	branchOpen                                                                                                      bool
	branchSearch                                                                                                    string
	branchList                                                                                                      n.ListState
	branchCheckouts                                                                                                 map[string]*branchCheckout
	gitLoads                                                                                                        map[string]*gitLoadState
	resizingInspector                                                                                               bool
	resizingSidebar                                                                                                 bool
	currentSidebarWidth                                                                                             float32
	sidebarDragStartX                                                                                               float32
	sidebarDragStartWidth                                                                                           float32
	sidebarDeviceFilter                                                                                             string
	sidebarNeedsExpanded                                                                                            bool
	sidebarRunningExpanded                                                                                          bool
	navHistory                                                                                                      []navHistoryEntry
	navHistoryIdx                                                                                                   int
	navHistoryApplying                                                                                              bool
	inspectorWide                                                                                                   bool
	inspectorFocus                                                                                                  inspectorTabDrag
	changes                                                                                                         map[string]*changesState
	embeddedTerminals                                                                                               map[string]*embeddedTerminalPanel
	menuOpen                                                                                                        map[string]bool
	menuContext                                                                                                     string
}

func New(model *app.Model, controller *app.Controller, path string) *View {
	v := &View{historyForked: map[string]bool{}, historyChecked: map[string]string{}, historyBusy: map[string]bool{}, historyInFlight: map[string]bool{}, draftBindings: map[string]*editBinding{}, answerBindings: map[string]*editBinding{}, customBindings: map[string]*editBinding{}, Model: model, Controller: controller, StatePath: path, lists: map[string]*n.ListState{}, collapsedWorkspaces: map[string]bool{}, collapsedGroups: map[string]bool{}, md: markdown.Options{ShareSelection: true, WrapCode: true}}
	if path != "" {
		v.Saver = app.NewStateWriter(path)
	}
	return v
}
func (v *View) collectBindings() {
	for _, b := range v.composerDocuments {
		edit := v.Model.ActiveQueueEdit(strings.TrimPrefix(b.key, "session:"))
		if b.editToken == edit.Token {
			v.publishComposer(b.key, b)
		}
	}
	for key, b := range v.draftBindings {
		if b.Text != b.LastModel {
			v.Model.Drafts[key] = b.Text
			b.LastModel = b.Text
		}
	}
	for key, b := range v.answerBindings {
		if b.Text != b.LastModel {
			v.Model.Answers[key] = b.Text
			v.Model.Answers["source:"+key] = "preset"
			b.LastModel = b.Text
		}
	}
	for key, b := range v.customBindings {
		if b.Text != b.LastModel {
			v.useCustomQuestionAnswer(key, b.Text)
			b.LastModel = b.Text
		}
	}

}
func (v *View) Flush() error {
	root := v.splitRoot()
	root.collectBindings()
	if root.secondary != nil {
		root.secondary.collectBindings()
	}
	if root.Saver == nil {
		return nil
	}
	data, err := root.Model.EncodeState()
	if err != nil {
		return err
	}
	return root.Saver.Flush(data)
}

func (v *View) queueState() {
	v.lastQueueEncode = time.Now()
	data, err := v.Model.EncodeState()
	if err == nil && !bytes.Equal(data, v.lastQueued) {
		v.Saver.Queue(data)
		v.lastQueued = data
	}
}

func (v *View) queueStateFrame(c *n.Context) {
	if v.Saver != nil && v.Saver.Debounce() > 0 {
		if v.toolsAnimating || len(v.toolMotions) > 0 {
			// Defer JSON state encoding until the short disclosure animation
			// finishes so click/animation frames stay free of serialization stalls.
			c.After(toolDisclosureDuration)
			return
		}
		if !v.lastQueueEncode.IsZero() {
			const minInterval = 200 * time.Millisecond
			if elapsed := time.Since(v.lastQueueEncode); elapsed < minInterval {
				c.After(minInterval - elapsed)
				return
			}
		}
	}
	v.queueState()
}

func (v *View) watchStateWriter() {
	mainServices := v.services
	settingsServices := n.Services{}
	if v.settings != nil {
		settingsServices = v.settings.services
	}
	v.Saver.SetInvalidate(func() { mainServices.Invalidate(); settingsServices.Invalidate() })
}

func svg(path string) *n.SVG {
	return n.MustParseSVG([]byte(`<svg viewBox="0 0 20 20" xmlns="http://www.w3.org/2000/svg"><path d="` + path + `" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"/></svg>`))
}

var plus = svg("M10 4v12M4 10h12")
var chevron = svg("M6 8l4 4 4-4")
var monitor = svg("M3 3h14v10H3zM7 17h6M10 13v4")

const checkPath = "M4 10l4 4 8-9"

var check = svg(checkPath)
var attention = svg("M10 3l8 14H2zM10 7v4M10 14v.2")
var arrow = n.MustParseSVG([]byte(`<svg viewBox="0 0 24 24" xmlns="http://www.w3.org/2000/svg"><path d="M12 21V3M4 11l8-8 8 8" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg>`))
var stop = n.MustParseSVG([]byte(`<svg viewBox="0 0 24 24" xmlns="http://www.w3.org/2000/svg"><rect x="6" y="5" width="12" height="14" rx="2" fill="currentColor"/></svg>`))

const terminalIconPath = "M4 6l4 4-4 4M11 14h5"

var terminalIcon = svg(terminalIconPath)

const questionIconPath = "M17.5 13.3h-10l-5 4.2v-15h15z"

var questionIcon = svg(questionIconPath)

// Native thumb: 6 px, 2 px wider while dragged, and 3 px from the edge.
const conversationScrollbarGutter = 11

func (v *View) View(c *n.Context) {
	m := v.Model
	if v.Controller != nil {
		if items, ready := v.Controller.ForwardSnapshot(); ready {
			m.PortForwards = items
		}
	}
	m.Preferences = m.Preferences.Normalized()
	v.syncInterfaceZoom(c)
	c.ReduceMotion(m.Preferences.ReduceMotion)
	v.services = c.Services()
	v.viewportWidth, _ = c.Size()
	v.frameTime, v.reduceMotion = c.Now(), c.Preferences().ReduceMotion
	v.currentPresentationConnected(c)
	if v.Controller != nil && v.nativeWindow == nil {
		v.Controller.SetInvalidate(c.Services().Invalidate)
	}
	v.collectBindings()
	if v.secondary != nil {
		v.secondary.collectBindings()
	}
	v.pumpUpdates()
	if v.devices || v.workspaceEditor != nil || m.SessionID == "" {
		v.sessionLoad = nil
	}
	v.beginWorkHistoryFrame()
	defer v.cancelHiddenWorkHistory()
	if p := v.historyPage; p != nil && (p.session != m.SessionID || p.epoch != m.ConnectionEpoch || v.devices) {
		v.cancelPagedHistory()
	}
	v.syncDeviceConnectionSave()
	v.syncWorkspaceCreation(c)
	m.RefreshDevices()
	v.syncArchiveChanges()
	v.syncSessionStops()
	m.SyncHistoryEdits()
	v.syncHistoryExit(c)
	if pane := v.secondary; pane != nil {
		// A confirmed action must finish even if the split was hidden or closed.
		pane.reduceMotion = v.reduceMotion
		pane.syncHistoryExit(c)
	}
	v.syncHistoryActions()
	v.syncQueuedMotions()
	v.syncHomeSend()
	v.syncSendMotion()
	v.syncSessionEntry()
	if v.selected != m.SessionID || v.selectedDevice != m.ConnectionID() {
		v.closeConversationFindFor(v.selected)
		v.selected = m.SessionID
		v.selectedDevice = m.ConnectionID()
		if state := v.lists[m.SessionID]; state != nil {
			// Position cached history before its first visible layout. Waiting
			// for the worker read exposes the previous visit's reading position.
			state.ScrollToEnd()
		}
		m.FoldToolHistory[m.SessionID] = true
		if v.Controller != nil {
			v.Controller.SelectDevice(m.ConnectionID(), m.SessionID)
		}
	}
	v.commentTagBounds = v.nextCommentTagBounds
	v.nextCommentTagBounds = map[*richtext.Attachment]n.Rect{}
	t := *applyAppearance(c, m.Preferences)
	for id, born := range v.commentTagEntries {
		if c.Now().Sub(born) >= 180*time.Millisecond {
			delete(v.commentTagEntries, id)
		}
	}
	v.flushDiffCommentInsertions(c)
	v.syncTailnet()
	v.syncDeviceProfile()
	v.syncAgentSignIns(c)
	v.syncToolServiceAuthorizations(c)
	v.syncWorkerMigrations(c)
	v.syncServicePreparation(c)
	v.syncLocalTerminal()
	// Keep the overlay parent alive so popup entrance and exit both have a
	// persistent parent, even when no popup is currently open.
	beginPopupFrame(c)
	n.Overlay(c, func() {})
	v.md.Theme = replyTheme(m.Preferences)
	v.md.TableExportCSV = v.exportMarkdownTableCSV
	v.bindMarkdownLinks(c, &v.md)
	if v.fileLink != nil && !v.fileLinkCurrent(v.fileLink) {
		v.cancelFileLink()
	}
	if v.Saver != nil {
		v.watchStateWriter()
		saved, err := v.Saver.Result()
		v.lastState = saved
		if !v.syncNavigationSave(saved, err) && err != nil {
			m.Error = "无法保存草稿：" + err.Error()
			v.draftSaveError = err.Error()
		}
		if err == nil {
			v.draftSaveError = ""
		}
		defer v.queueStateFrame(c)
	}
	if !m.FirstRun {
		v.syncConversationFeedback(c)
		v.syncTitleRegenFeedback()
	}

	if m.FirstRun {
		v.welcomeView(c, &t)
		v.directoryDialog(c, &t)
		v.devicePathFeedback(c, &t)
		return
	}

	menuContext := fmt.Sprintf("%s/%s/%t", m.DraftKey(), m.WorkspaceID, v.devices)
	if menuContext != v.menuContext {
		clear(v.menuOpen)
		v.menuContext = menuContext
	}
	v.prepareSecondary()
	if v.archive == nil || !v.archive.open {
		v.requestGit(false)
	}
	if c.Shortcut(n.Cmd, n.KeyK) {
		v.toggleSearch(c)
	}
	if c.Shortcut(n.Cmd, n.KeyF) {
		v.focusedView().openConversationFind()
	}
	if c.Shortcut(n.Cmd, n.KeyG) {
		if pane := v.focusedView(); pane.findState().mode == findLocal {
			pane.stepConversationFind(1)
		}
	}
	if c.Shortcut(n.Cmd|n.Shift, n.KeyG) {
		if pane := v.focusedView(); pane.findState().mode == findLocal {
			pane.stepConversationFind(-1)
		}
	}
	if c.Shortcut(n.Cmd, n.KeyN) {
		v.home()
	}
	if c.Shortcut(n.Cmd, n.KeyBackslash) {
		v.toggleSidebarCollapsed()
	}
	if c.Shortcut(n.Cmd, n.KeyBracketLeft) {
		v.navigateHistory(-1)
	}
	if c.Shortcut(n.Cmd, n.KeyBracketRight) {
		v.navigateHistory(1)
	}
	if c.Shortcut(n.Cmd, n.KeyComma) && v.OpenSettings != nil {
		v.OpenSettings()
	}
	if c.Shortcut(n.Cmd|n.Shift, n.KeyJ) {
		if !v.nextAttention() {
			v.reportFeedback(app.Feedback{ID: "attention-empty", Title: "无待处理会话", Kind: app.FeedbackInformation, Ephemeral: true})
		}
	}
	if c.Shortcut(n.Cmd|n.Shift, n.KeyH) {
		if v.archive != nil && v.archive.open {
			v.closeArchive()
		} else if v.previousSession != "" {
			v.navigateSession(v.previousSession, v.previousWorkspace)
		}
	}
	if v.splitRoot().undoToast != nil && !v.splitRoot().undoToast.busy && c.Shortcut(n.Cmd, n.KeyZ) {
		v.triggerUndoToast()
	}
	if m.SessionID != "" && !v.devices {
		v.syncReplyStreams(m.Details[m.SessionID])
	}
	owner := v
	v.returnToLatestVisible = false
	main := n.Row(c.Key("main-view")).Fill().Background(t.Background)
	if f := v.welcome; f != nil && f.step == welcomeDone {
		distance, _ := c.Size()
		duration := 260 * time.Millisecond
		if c.Preferences().ReduceMotion {
			distance = 0
			duration = -1
		}
		main.Transition(n.ElementTransition{Duration: duration, Ease: n.EaseOut, Enter: &n.Motion{X: distance, Opacity: 1}})
		if c.Now().Sub(f.changed) > 260*time.Millisecond {
			v.welcome = nil
		}
	}
	v.syncNavHistory()
	if v.devices || v.schedulePageOpen() || v.archive != nil && v.archive.open || v.workspaceEditor != nil || v.skillReturn != nil {
		v.closeConversationFindFor(m.SessionID)
		if v.secondary != nil {
			v.secondary.closeConversationFindFor(v.secondary.Model.SessionID)
		}
	}
	main.Children(func() {
		if v.devices && v.skillReturn == nil {
			v.deviceView(c, &t)
			return
		}
		width, _ := c.Size()
		targetSidebarW := v.resolvedSidebarWidth(width)
		var navigationWidth float32
		if v.resizingSidebar {
			navigationWidth = main.Jump("sidebar-w", targetSidebarW)
		} else {
			navigationWidth = main.AnimateTo("sidebar-w", targetSidebarW, motionAnimation(c, sidebarCollapseDuration))
		}
		v.currentSidebarWidth = navigationWidth
		v.sidebar(c, &t, navigationWidth)
		defer v.sidebarFixedControls(c, &t, width)
		if v.schedulePageOpen() {
			v.schedulePage(c, &t)
			return
		}
		if v.archive != nil && v.archive.open {
			v.archivePage(c, &t)
			return
		}
		owner = v.focusedView()
		canInspect := owner.Model.SessionID != "" && !v.devices && v.workspaceEditor == nil && v.skillReturn == nil && (!m.FocusSecondary || m.SecondarySessionID == owner.Model.SessionID)
		open := canInspect && m.Inspectors[owner.Model.SessionID]
		if !open {
			v.resizingInspector = false
		}
		available := width - navigationWidth
		limit := available - inspectorMinConversationWidth
		inline := limit >= inspectorMinWidth
		if !inline {
			limit = available - 16
		}
		stageOpen := owner.artideckStageOpen(owner.Model.SessionID)
		stageMinW := artideckStageMinWidth(available, limit)
		basePanelW := m.InspectorWidth
		if basePanelW <= 0 {
			basePanelW = 340
		}
		var targetPanelW float32
		if stageOpen {
			if v.inspectorWide {
				targetPanelW = available
			} else {
				stageW := basePanelW
				if st := v.artideckStage; st != nil && st.stageWidth > 0 {
					stageW = st.stageWidth
				}
				targetPanelW = min(max(stageW, stageMinW), limit)
			}
		} else {
			targetPanelW = min(max(basePanelW, inspectorMinWidth), min(limit, inspectorMaxWidth))
			if v.inspectorWide {
				wideCap := min(limit, inspectorMaxWidth)
				targetPanelW = min(max(targetPanelW+180, 560), wideCap)
			}
		}
		var panelWidth float32
		if v.resizingInspector {
			panelWidth = main.Jump("insp-panel-w", targetPanelW)
		} else {
			panelWidth = main.AnimateTo("insp-panel-w", targetPanelW, motionAnimation(c, 220*time.Millisecond))
		}
		openTarget := float32(0)
		if open {
			openTarget = 1
		}
		openProgress := main.AnimateTo("inspector-open", openTarget, motionAnimation(c, inspectorMorphDuration))
		if !canInspect {
			openProgress = main.Jump("inspector-open", 0)
		}
		animatedColumnW := float32(0)
		if inline {
			animatedColumnW = panelWidth * openProgress
		}
		conversationWidth := max(float32(0), available-animatedColumnW)
		if !inline || conversationWidth >= 1 {
			conversation := n.Column(c.Key("conversation-pane")).FillHeight().MinWidth(0).Clip()
			if inline && animatedColumnW > 1 {
				conversation.Width(conversationWidth).Shrink(0)
			} else {
				conversation.Grow(1)
			}
			conversation.Children(func() {
				if v.workspaceEditor != nil || v.skillReturn != nil {
					page, depth := "workspace", 0
					if v.devices && v.skillReturn != nil {
						page, depth = "device-skills", 1
					}
					configurationTabPanel(c.Key("workspace-navigation"), page, depth, configurationPanelFill, func() {
						if v.devices && v.skillReturn != nil {
							r := v.skillReturn
							v.skillDeviceManagementPage(c, &t, r)
						} else {
							v.toolbar(c, &t, false)
							v.workspaceSettingsView(c, &t)
						}
					}, false)
				} else if m.SessionID == "" && v.homeSend == nil {
					v.toolbar(c, &t, false)
					v.homeView(c, &t)
				} else {
					v.parallelConversation(c, &t, conversationWidth)
				}
				if canInspect {
					owner.floatingInspectorRail(c, &t, openProgress, panelWidth, conversationWidth)
				}
			})
		}
		if canInspect {
			if inline && animatedColumnW > 1 {
				column := n.Column(c.Key("review-column")).Width(animatedColumnW).FillHeight().Shrink(0).Clip()
				column.Children(func() { owner.unifiedInspector(c, &t, false, panelWidth, limit, available, openProgress) })
			} else if !inline && open {
				owner.unifiedInspector(c, &t, true, panelWidth, limit, available, 1)
			}
			if inline {
				owner.inspectorMorphOverlay(c, &t, openProgress, width, panelWidth)
			}
		}
	})
	if v.selected != m.SessionID || v.selectedDevice != m.ConnectionID() {
		v.closeConversationFindFor(v.selected)
		v.selected = m.SessionID
		v.selectedDevice = m.ConnectionID()
		if state := v.lists[m.SessionID]; state != nil {
			state.ScrollToEnd()
		}
		m.FoldToolHistory[m.SessionID] = true
		if v.Controller != nil {
			v.Controller.SelectDevice(m.ConnectionID(), m.SessionID)
		}
		c.After(0)
	}
	if owner != v {
		m.InspectorWidth = owner.Model.InspectorWidth
		m.InspectorLayout = owner.Model.InspectorLayout
		m.InspectorSplitHeight = owner.Model.InspectorSplitHeight
	}
	v.updateVisibleSessions()
	v.pruneHistoryCaches()
	v.deviceDialogs(c, &t)
	v.managementDialogs(c, &t)
	v.archiveDialogs(c, &t)
	v.portForwardDialog(c, &t)
	v.fileLinkDialog(c, &t)
	v.attachmentDialog(c, &t)
	v.imageMarkupDialog(c, &t)
	v.sessionMigrationDialog(c, &t)
	v.directoryDialog(c, &t)
	v.conversationImportDialog(c, &t)
	v.devicePathFeedback(c, &t)
	v.conversationMessageOverlay(c, &t)
	v.selectionQuoteOverlay(c, &t)
	v.undoToastOverlay(c, &t)
	v.syncInlineAttachmentUploads()
	v.applyPendingSideChatForkPrefill()
}

func (v *View) home() {
	v.closeSchedulePage()
	if a := v.splitRoot().archive; a != nil {
		a.open = false
		a.viewing = ""
	}
	v.focusedView().cancelPagedHistory()
	if v.homeSend != nil {
		v.sent = nil
	}
	v.clearHomeSend()
	if v.Model.SessionID != "" {
		v.previousSession, v.previousWorkspace = v.Model.SessionID, v.Model.WorkspaceID
	}
	v.workspaceEditor = nil
	v.skillReturn = nil
	v.Model.PrepareNewSession()
	v.focusComposer = true
	v.feedbackGitWait = ""
	// An empty new-session composer starts from the owning checkout again.
	// Keep explicit branch intent while an unsent draft or receipt is pending.
	if !v.Model.HasDraftContent("home") && !v.Model.HasPendingInput() {
		key, _ := v.gitQuery()
		delete(v.Model.GitEpochs, key)
		if state := v.gitLoads[key]; state != nil {
			state.tag = ""
		}
	}
	v.Model.FocusSecondary = false
	v.devices = false
	v.runMenu = runMenuClosed
	v.permissionOpen = false
	v.branchOpen = false
	v.searchOpen = false
}
func iconButton(c *n.Context, icon *n.SVG, label string) n.Element {
	return control(c).Size(toolbarActionSize, toolbarActionSize).Radius(6).Label(label).Tooltip(label).TextColor(c.Theme().TextMuted).Children(func() { n.Icon(c, icon).Size(16, 16) })
}
func ghost(c *n.Context, label string, radius ...float32) n.Element {
	r := c.Theme().Radius
	if len(radius) > 0 {
		r = radius[0]
	}
	return controlFeedback(c, n.Button(c, label).Radius(r), r).FontWeight(400).Justify(n.Start).Background(n.Transparent).Border(0, n.Transparent).Height(28)
}
func (v *View) exportMarkdownTableCSV(csv string) {
	home, err := os.UserHomeDir()
	if err != nil {
		v.reportFeedback(app.Feedback{ID: "export-csv", Title: "无法确定下载目录", Kind: app.FeedbackFailure, AutoDismiss: true})
		return
	}
	dir := filepath.Join(home, "Downloads")
	_ = os.MkdirAll(dir, 0o755)
	name := "shioji-table-" + time.Now().Format("20060102-150405") + ".csv"
	target := filepath.Join(dir, name)
	if err := os.WriteFile(target, []byte(csv), 0o644); err != nil {
		v.reportFeedback(app.Feedback{ID: "export-csv", Title: "导出 CSV 失败", Body: err.Error(), Kind: app.FeedbackFailure, AutoDismiss: true})
		return
	}
	v.reportFeedback(app.Feedback{ID: "export-csv", Title: "已导出 " + name, Body: target, Kind: app.FeedbackInformation})
}

func (v *View) toolbar(c *n.Context, t *n.Theme, switchPane bool) {
	if v.workspaceEditor != nil && !v.devices {
		v.workspaceSettingsHeader(c, t)
		return
	}
	titleAnimation := motionAnimation(c, 160*time.Millisecond)
	m := v.Model
	leftInset := float32(24)
	topInset := float32(mainWindowTopInset)
	bottomInset := float32(mainToolbarBottomInset)
	if v.parent == nil {
		viewportW, _ := c.Size()
		_, _, fixedRight := v.sidebarFixedControlsMetrics(viewportW)
		// Keep conversation toolbar content clear of the stationary top-left
		// sidebar toggle + back/forward controls throughout collapse and expand.
		if clear := fixedRight + 12 - v.splitRoot().currentSidebarWidth; clear > leftInset {
			leftInset = clear
		}
	}
	targetRightInset := float32(24)
	if m.SessionID != "" && !v.devices {
		// Controls stop before the native scrollbar's independent gutter, and
		// leave room for the collapsed top-right floating capsule rail.
		if !m.Inspectors[m.SessionID] && !m.InspectorRailHidden && v.parent == nil {
			targetRightInset = floatingRailClearance - conversationScrollbarGutter
		} else {
			targetRightInset = 18 - conversationScrollbarGutter
		}
	}
	bar := n.Row(c.Key("session-toolbar")).Height(mainToolbarHeight).FillWidth().Gap(6).AlignItems(n.Center).DragWindow().Label("会话工具栏")
	rightInset := bar.AnimateTo("tb-right-inset", targetRightInset, motionAnimation(c, inspectorMorphDuration))
	bar.Padding(topInset, rightInset, bottomInset, leftInset).Children(func() {
		if schedules := v.splitRoot().schedules; schedules != nil && schedules.session != "" && schedules.session == m.SessionID {
			if iconButton(c, conversationBackIcon, "返回定时任务").Clicked() {
				v.splitRoot().openSchedulePage()
			}
		}
		if a := v.splitRoot().archive; a != nil && a.viewing == m.SessionID && m.SessionID != "" {
			if iconButton(c, conversationBackIcon, "返回已归档").Clicked() {
				v.openArchive()
			}
		}
		var currentSess domain.Session
		if m.SessionID != "" && !v.devices {
			for _, s := range m.Snapshot.Sessions {
				if s.ID == m.SessionID {
					currentSess = s
					break
				}
			}
		}
		parentID, parentTitle, parentDot, parentRunning, isDelegated := v.delegatedParentInfo(t, currentSess)
		if isDelegated {
			if iconButton(c.Key("back-to-parent"), conversationBackIcon, "返回父会话："+parentTitle).Clicked() && parentID != "" {
				v.Model.SessionID = parentID
			}
		}
		if v.devices {
			n.Text(c, "设备").FontSize(13).Grow(1)
			add := iconButton(c, plus, "添加设备")
			v.choiceMenu(c, t, "add-device", add, []menuChoice{{id: "ssh", name: "通过 SSH", icon: commandTerminalIcon, choose: func() { v.dismissDeviceSetup(); v.sshCheck = v.sshCheck.show() }}, {id: "tailnet", name: "通过 Tailnet", icon: tailscaleMark, disabled: true}})
			return
		} else if m.SessionID != "" {
			heading := n.Row(c.Key("session-heading:" + m.SessionID)).Grow(1).MinWidth(0).Gap(4).AlignItems(n.Center).Label("会话名称")
			if progress := v.sessionEntryProgress(c, m.SessionID, true); progress < 1 {
				heading.Opacity(progress).Transform(n.Translation(0, 4*(1-progress)))
			}
			heading.Children(func() {
				if currentSess.ID != "" {
					v.toolbarWorkspace(c, t)
					n.Text(c, "/").FontSize(12).TextColor(t.TextMuted.Alpha(.5)).MarginX(2).Shrink(0)
					if isDelegated {
						crumbFont := n.Font{Family: t.Font, Size: 13}
						crumb := control(c.Key("parent-crumb"), 6).Height(26).PaddingX(6).Shrink(1).MinWidth(0).Label("返回父会话：" + parentTitle)
						crumb.Children(func() {
							n.Row(c).Gap(6).AlignItems(n.Center).MinWidth(0).Children(func() {
								statusDot(c, parentTitle, crumbFont, parentDot, parentRunning)
								n.Text(c, parentTitle).SingleLine().Ellipsis("…").MaxWidth(180).FontSize(13).TextColor(t.TextMuted).TooltipWhenTruncated(parentTitle)
							})
						})
						if crumb.Clicked() && parentID != "" {
							v.Model.SessionID = parentID
						}
						inlineSymbol(c, chevron, currentSess.Title, crumbFont, 12, t.TextMuted, -90).Shrink(0)
					}
					weight := 400
					if isDelegated {
						weight = 500
					}
					titleGenerating := v.sessionTitleGenerating(currentSess)
					titleTip := currentSess.Title
					if titleGenerating {
						titleTip = "正在重新生成标题…"
					}
					titleTrigger := control(c.Key("session-title-menu:"+currentSess.ID), 6).Height(26).PaddingX(6).MinWidth(0).Shrink(1).Label(currentSess.Title).
						Transition(n.ElementTransition{Size: true, Duration: titleAnimation.Duration, Ease: n.EaseOut}).Children(func() {
						n.Row(c).Gap(4).AlignItems(n.Center).MinWidth(0).Children(func() {
							titleText := n.Text(c, currentSess.Title).SingleLine().MinWidth(0).Shrink(1).Ellipsis("…").FontSize(13).FontWeight(weight).ContentTransition(n.ContentTransition{Animation: &titleAnimation})
							if titleGenerating {
								titleText.Tooltip(titleTip)
								shimmer(c, titleText, t.TextMuted, t.Text, v.sessionTitleRegenStarted(currentSess.ID))
								serviceSpinner(c.Key("title-regen-spinner"), currentSess.Title, n.Font{Family: t.Font, Size: 12}, t.TextMuted).Label("正在重新生成标题")
							} else {
								titleText.TooltipWhenTruncated(currentSess.Title)
								n.Icon(c, disclosureDown).Size(10, 10).TextColor(t.TextMuted).Shrink(0).Role(n.RoleNone)
							}
						})
					})
					deviceID := ""
					for _, w := range m.Snapshot.Workspaces {
						if w.ID == currentSess.WorkspaceID {
							deviceID = w.DeviceID
							break
						}
					}
					ref := app.SessionLocation{DeviceID: deviceID, WorkspaceID: currentSess.WorkspaceID, SessionID: currentSess.ID}
					titleTrigger.Menu(func(menu *n.Menu) { v.sessionMenu(menu, currentSess, ref) })
					v.toolbarBranchControl(c, t)
				}
			})
		} else {
			n.Spacer(c).Grow(1)
		}
		if isDelegated {
			v.delegatedToolbarDetach(c, t, currentSess)
		}
		v.currentDeviceControl(c, t)
		if switchPane {
			v.parallelSwitch(c, v.parent == nil)
		}
		if v.parent == nil {
			v.feedbackButton(c, t)
		} else if iconButton(c, closeIcon, "关闭并排会话").Clicked() {
			v.closeParallel()
		}
	})
}
func (v *View) workspaceName() string {
	for _, w := range v.Model.Snapshot.Workspaces {
		if w.ID == v.Model.WorkspaceID {
			return w.Name
		}
	}
	return "工作区"
}
func (v *View) homeView(c *n.Context, t *n.Theme) {
	n.Column(c).Fill().PaddingX(18).AlignItems(n.Center).Children(func() {
		n.Spacer(c).Grow(.84)
		workspaces := v.Model.Snapshot.Workspaces
		if len(workspaces) == 0 && v.Controller != nil && v.currentConnectionPhase() != app.ConnectionIdle {
			if v.connectionBlocker() != "" {
				v.notice(c, t)
			} else {
				label := "正在读取工作区"
				n.Text(c, label).FontSize(13).TextColor(t.TextMuted)
			}
		} else if !slices.ContainsFunc(workspaces, func(w domain.Workspace) bool { return !w.Archived }) {
			title := "从一个工作区开始"
			hasArchived := len(workspaces) > 0
			if hasArchived {
				title = "工作区已全部归档"
			}
			n.Text(c, title).FontSize(28)
			n.Row(c).Margin(18, 0, 0, 0).Gap(8).AlignItems(n.Center).Children(func() {
				create := compactDialogPrimary(c, "创建工作区").Disabled(v.Controller == nil)
				v.workspaceCreationMenu(c, t, create)
				if configurationAction(c, "添加设备").Disabled(v.Controller == nil).Clicked() {
					v.startAddDeviceForWorkspace()
				}
				if hasArchived && configurationAction(c, "查看已归档").Clicked() {
					v.openArchive()
				}
			})
		} else {
			n.Row(c).Gap(8).Margin(0, 0, 28, 0).AlignItems(n.Center).Children(func() {
				n.Text(c, "想在").FixedLineHeight(48).FontSize(32).TextColor(t.TextMuted)
				picker := control(c).Height(48).MaxWidth(360).Label("选择工作区").Children(func() {
					n.Text(c, v.workspaceName()).FixedLineHeight(48).FontSize(32).FontWeight(400).Underline().SingleLine()
				})
				choices := []menuChoice{}
				for _, w := range v.Model.Snapshot.Workspaces {
					if w.Archived {
						continue
					}
					w := w
					choices = append(choices, menuChoice{id: w.ID, name: w.Name, detail: v.Model.DeviceName(w.DeviceID), checked: w.ID == v.Model.WorkspaceID, choose: func() { v.Model.WorkspaceID = w.ID; v.home() }})
				}

				v.homeWorkspaceMenu(c, t, picker, choices)
				n.Text(c, "做些什么？").FixedLineHeight(48).FontSize(32).TextColor(t.TextMuted)
			})
			n.Column(c.Key("home-composer")).FillWidth().MaxWidth(768).Children(func() {
				v.composer(c, t, true)
				// Status changes must not participate in the centered home layout.
				n.Column(c.Key("home-notice")).Absolute().Left(0).Right(0).TopPercent(100).Padding(8, 0, 0, 0).Children(func() {
					v.notice(c, t)
				})
			})
		}
		n.Spacer(c).Grow(1.16)
	})
}
func (v *View) notice(c *n.Context, t *n.Theme) {
	v.conversationStatusPanel(c, t)
}
func (v *View) composer(c *n.Context, t *n.Theme, home bool) (goalShown bool) {
	m := v.Model
	key := m.DraftKey()
	waiting := v.homeSend != nil && m.SessionID == ""
	if waiting {
		key = "home-send-editor:" + v.homeSend.in.OperationID
	}
	stackKey := key
	if m.SessionID != "" {
		stackKey = "session:" + m.SessionID
	}
	stackKey = v.homeSendKey(stackKey)
	binding := v.composerDocument(c, key)
	draft := m.Drafts[key]
	cfg := m.Config()
	stopped := v.sessionStopInFlight(m.SessionID)
	active := m.Active()
	bg := t.Background
	if t.Dark {
		bg = t.Surface
	}
	inputHeight := float32(42)
	inputSize, inputLeading := float32(14), float32(22)
	if home {
		inputHeight = 58
		inputSize, inputLeading = 15, 26
	}
	stack := n.Column(c.Key("composer-stack:" + stackKey)).Label("消息编辑区").FillWidth().MaxWidth(768).Gap(0).Children(func() {
		v.remoteAttachmentsPanel(c, t, key)
		if !home && !v.loadingBlocksComposer() {
			goalShown = v.sessionGoal(c, t)
			notice := t.Surface
			if t.Dark {
				notice = codeSurface(t)
			}
			sid := m.SessionID
			limit, item := conversationui.ComposerWarning(m.Details[sid], m.UsageLimitForSession(sid, c.Now()), m.Readiness.HarnessKind(m.Details[sid].Session.HarnessID))
			var retry func(n.Rect)
			if (limit.ID != "" || item != "") && v.canRetryMessage(sid) {
				retry = func(button n.Rect) {
					current, currentItem := conversationui.ComposerWarning(m.Details[sid], m.UsageLimitForSession(sid, c.Now()), m.Readiness.HarnessKind(m.Details[sid].Session.HarnessID))
					if current.ID == limit.ID && currentItem == item {
						width, _ := c.MeasureText(0, n.Span{Text: app.RetryMessageText, Font: t.Font, Size: userMessageFontSize})
						source := conversationui.MessageFlightOrigin(button, width+2*userMessagePaddingX, userMessageLeading+2*userMessagePaddingY)
						v.retryComposerWarning(sid, source)
					}
				}
			}
			conversationui.ComposerNotice(c.Key("usage-limit"), limit, item, notice, t.Text, t.TextMuted, 1, 76, 8, 28, retry)
		}
		// The queue backplate extends behind the editor's rounded top edge.
		v.queueDisclosure(c, t)
		binding = v.composerDocument(c, key)

		editID := m.ActiveQueueEdit(m.SessionID).ID
		if v.composerHeightKey != stackKey {
			v.composerHeightKey, v.composerNaturalHeight, v.composerEditID = stackKey, 0, editID
			v.composerChromeHeight = 0
			v.composerHeightUntil = time.Time{}
			v.composerInputHeight = inputHeight
		}
		if v.composerEditID != editID {
			v.composerEditID = editID
			v.composerHeightUntil = c.Now().Add(360 * time.Millisecond)
		}
		heightFrame := n.Column(c.Key("composer-height:"+stackKey)).Label("消息编辑器").FillWidth().Clip().Background(bg).Border(1, t.Border).Radius(16).Shadow(0, 4, 14, 0, n.RGBA(0, 0, 0, .04))
		queueResize := c.Now().Before(v.composerHeightUntil) || editID != ""
		resize := queueResize || !c.Preferences().ReduceMotion
		heightAnimation := motionAnimation(c, 180*time.Millisecond)
		if queueResize {
			heightAnimation = n.Animation{Duration: 360 * time.Millisecond, Ease: composerDescentEase}
		}
		// The editor viewport supplies the same animated height to the dock
		// and to the text clip. The attachment strip animates its own height.
		shownInputHeight, shownChromeHeight := v.composerInputHeight, v.composerChromeHeight
		if s, h := v.sent, v.homeSend; s != nil && s.steerInputHeight > 0 && s.phase == sentAwaitingRow && s.session == m.SessionID &&
			h != nil && h.state != domain.OperationIndeterminate && m.Connected && !m.UncertainSubmissions[h.in.OperationID] && !c.Preferences().ReduceMotion {
			// Keep the previous viewport through the reply-footer handoff. If
			// the empty editor shrinks first, the transcript follows it down
			// before scrolling up again for the inserted message.
			shownInputHeight = max(shownInputHeight, s.steerInputHeight)
		}
		if v.composerNaturalHeight > 0 {
			if resize {
				if s := v.sent; s != nil && s.steer && !s.queued && s.session == m.SessionID && s.phase == sentAnimating && s.started.Equal(c.Now()) && !m.HasDraftContent(key) {
					// The list is measuring its end this frame. Give it the
					// empty editor's height before positioning the new input.
					shownInputHeight = inputHeight
					heightFrame.Jump("input-height", shownInputHeight)
				} else {
					shownInputHeight = heightFrame.AnimateTo("input-height", shownInputHeight, heightAnimation)
				}
				shownChromeHeight = heightFrame.AnimateTo("chrome-height", shownChromeHeight, heightAnimation)
			} else {
				heightFrame.Jump("input-height", shownInputHeight)
				heightFrame.Jump("chrome-height", shownChromeHeight)
			}
		}
		attachmentHeight := float32(0)
		quoteHeight := float32(0)
		if !home {
			v.loadingComposerFrame(heightFrame)
		}
		heightFrame.Children(func() {
			var input composerInput
			composer := n.Column(c.Key("composer:"+stackKey)).FillWidth().Padding(10, 14, 8, 6).Gap(4)
			v.loadingComposerContent(composer, home)
			composer.Children(func() {
				if m.ActiveQueueEdit(m.SessionID).ID != "" {
					n.Column(c).Height(28)
				}
				binding = v.composerDocument(c, key)
				if home {
					v.branchStrip(c, t, true)
				}
				v.contextCommandNotice(c, t)
				if !waiting {
					quoteHeight = v.draftQuoteTray(c, t, key)
					attachmentHeight = v.draftAttachmentStrip(c, t)
				}
				n.Column(c.Key("composer-input-space")).Height(shownInputHeight).Shrink(0)
				// A zero-height origin fixed above the footer keeps outgoing editor
				// snapshots still while the composer changes its natural height.
				n.Column(c.Key("composer-input-anchor")).Absolute().Left(0).Right(0).Bottom(40).Height(0).Children(func() {
					// Put the scrollbar in the right inset and wrap the text
					// between matching insets inside the border.
					const textInset = 15
					inputKey := "input"
					if editID != "" {
						inputKey += ":edit:" + editID
					}
					suggestion := ""
					if !home && !active && editID == "" && !waiting && strings.TrimSpace(draft) == "" && len(m.Attachments[key]) == 0 && len(m.DraftSkills[key]) == 0 {
						suggestion = strings.TrimSpace(m.PromptSuggestions[m.SessionID])
					}
					placeholder := "描述任务…"
					if suggestion != "" {
						placeholder = suggestion
					}
					options := richtext.EditorOptions{
						Label: v.composerLabel(), Placeholder: placeholder,
						Font:       n.Font{Family: t.Font, Size: inputSize, Weight: 400},
						NoMarkdown: true, PlainText: true, MaxLines: 7, LineHeight: inputLeading,
						Theme: &richtext.Theme{Muted: subtle(t), Selection: editorSelection(t), Padding: [2]float32{textInset, 0}},
					}
					options.ReadOnly = waiting || !home && v.loadingBlocksComposer()
					acceptSuggestion := func() bool {
						if suggestion == "" || binding.doc.Composing() || strings.TrimSpace(binding.doc.Text().String()) != "" {
							return false
						}
						prevLen := binding.doc.Text().Len()
						binding.doc.Edit(func(e *richtext.Edit) {
							e.ReplaceString(0, prevLen, suggestion, richtext.Attributes{})
						})
						end := binding.doc.Text().Len()
						binding.doc.SetSelection(end, end)
						m.Drafts[key] = suggestion
						delete(m.PromptSuggestions, m.SessionID)
						v.publishComposer(key, binding)
						return true
					}
					options.OnKey = func(keyCode n.Key, mods n.Modifiers) bool {
						if keyCode == n.KeyV && mods == (n.Cmd|n.Shift) {
							v.pastePlainOnce = true
							return false
						}
						k := composerKey{Key: keyCode, Mods: mods, binding: binding}
						v.publishComposer(key, binding)
						if v.mentionKey(k) {
							return true
						}
						if keyCode == n.KeyTab && mods == 0 && acceptSuggestion() {
							return true
						}
						if keyCode == n.KeyEscape && mods == 0 && editID != "" && v.pendingQueueCommand(m.SessionID) == nil && !binding.doc.Composing() {
							v.cancelQueuedEdit()
							return true
						}
						if keyCode != n.KeyEnter {
							return false
						}
						bind := composerBinding(mods)
						if bind == m.Preferences.Shortcuts.Newline {
							return false
						}
						if bind == m.Preferences.Shortcuts.Send || bind == m.Preferences.Shortcuts.Steer {
							if m.HasDraftContent(key) {
								v.sendMessage(bind == m.Preferences.Shortcuts.Steer)
							}
						}
						return true
					}
					options.OnCommand = func(name string) bool {
						if name == "pasteAndMatchStyle" {
							v.pastePlainOnce = true
						}
						return false
					}
					options.OnPaste = func(text string) bool { return v.pasteAttachments(key, text) }
					if s := v.sent; s != nil && s.source.W > 0 && s.session == m.SessionID && !s.queued && !home && !c.Preferences().ReduceMotion {
						options.Theme.Muted = subtle(t).Alpha(s.progress(c))
					}
					// Keep existing lines at the top as the viewport grows or
					// shrinks. The editor still lays out at its natural height
					// so transient clipping does not trigger internal scrolling.
					n.Column(c.Key(inputKey)).Absolute().Left(0).Right(0).Bottom(0).Height(shownInputHeight).Clip().
						Transition(n.ElementTransition{Colors: true, Duration: motionAnimation(c, 180*time.Millisecond).Duration, Enter: &n.Motion{Opacity: 0}, Exit: &n.Motion{Opacity: 0}}).
						Children(func() {
							input = composerInput{Element: richtext.EditorBase(c.Key("editor"), binding.doc, options).FocusRing(false).Absolute().Left(0).Right(0).Top(0).MinHeight(inputHeight), binding: binding}
							if suggestion != "" && !waiting {
								hint := controlFeedback(c, n.ButtonBase(c.Key("accept-prompt-suggestion")).Absolute().Right(textInset).Top(1).Padding(1, 6).Background(t.Surface).Border(1, t.Border).Radius(4).Label("按 Tab 采纳建议").Tooltip("按 Tab 采纳建议输入").Transition(fadeMotion(c, 120*time.Millisecond)), 4)
								hint.Children(func() {
									n.Text(c, "Tab").Font(v.Model.Preferences.CodeFont).FontSize(transcriptCaptionSize).FixedLineHeight(16).TextColor(t.TextMuted)
								})
								if hint.Clicked() {
									acceptSuggestion()
									input.Focus()
								}
							}
						})

					if v.focusComposer && (home || !v.loadingBlocksComposer()) {
						input.Focus()
						v.focusComposer = false
					}
					input.Changed()
					// The send animation starts from the text column.
					v.inputBounds = input.Bounds()
					v.inputBounds.X += textInset
					v.inputBounds.W = max(0, v.inputBounds.W-2*textInset)
					if s := v.sent; s != nil && s.origin == "" && s.session == m.SessionID && !home && !s.focused {
						if v.composerHadFocus {
							input.Focus()
						}
						s.focused = true
					}
					v.publishComposer(key, binding)
					draft = m.Drafts[key]
					v.diffCommentInputHover(c, t, input)
					v.syncMention(c, input, binding.doc.Text().String())
					v.mentionPopup(c, t, heightFrame, input)
				})
				n.Row(c).FillWidth().Gap(6).AlignItems(n.Center).Children(func() {
					if iconButton(c, plus, "添加附件").Size(28, 28).Disabled(v.Controller == nil || v.StatePath == "" || m.WorkerMinor < 6 || waiting || v.preparingAttachments(m.DraftKey())).Clicked() {
						v.pickAttachments()
					}
					permission := control(c.Key("permission-trigger:" + key)).Height(28).PaddingX(6).Radius(6).Label("权限").Children(func() {
						inlineIconText(c, shieldIcon, m.PermissionName(cfg.Permission), n.Font{Family: c.Theme().Font, Size: 12, Weight: 400}, 13, 6, t.TextMuted)
					})
					choices := []menuChoice{}
					for _, id := range m.RunReadiness().Permissions {
						id := id
						detail := m.PermissionDescription(id)
						choices = append(choices, menuChoice{id: id, name: m.PermissionName(id), detail: detail, checked: cfg.Permission == id,
							disabled: v.persistenceModel().PermissionChangePending(m.SessionID), choose: func() {
								v.persistenceModel().SelectPermission(key, m.RunReadiness(), cfg, id, v.do)
							}})
					}
					v.choiceMenu(c, t, "permission:"+key, permission, choices)
					n.Spacer(c).Grow(1)
					if !home {
						v.contextMeter(c, t, cfg)
					}
					v.runControl(c, t, key, cfg)
					empty := strings.TrimSpace(draft) == "" && len(m.Attachments[key]) == 0 && len(m.DraftSkills[key]) == 0
					if binding.departedToQueue && !binding.departedEdited {
						empty = true
					}
					icon := arrow
					iconSize := float32(28.0 * 14 / 24)
					iconKey := "primary-send-icon"
					label := "发送"
					editing := m.ActiveQueueEdit(m.SessionID).ID != ""
					queuing := len(m.Queue().Items) > 0 || active && (!stopped || !empty)
					presentationConnected := v.currentPresentationConnected(c)
					disconnected := !presentationConnected || (m.Connected && v.currentConnectionPhase() != app.ConnectionIdle)
					disabled := disconnected || m.RunReadiness().State != "ready" || m.ModelUnavailable() || m.ReadOnlyConversationReason() != "" || empty || m.HasPendingInput() || v.persistenceModel().PermissionChangePending(m.SessionID) || v.homeSendPending() || m.ArchivedContext() != "" || v.preparingAttachments(m.DraftKey())
					if queuing {
						label = "加入队列"
						disabled = disabled || m.WorkerMinor < 2
					}
					if editing {
						icon = check
						iconSize = 18
						iconKey = "primary-edit-icon"
						label = "保存编辑"
						disabled = disabled || v.pendingQueueCommand(m.SessionID) != nil
					}
					if fields := strings.Fields(draft); !editing && len(fields) > 0 && fields[0] == "/compact" {
						label = "压缩上下文"
						disabled = v.compactReason() != ""
					}
					canStop := active && !stopped && empty && !editing && (!v.homeSendPending() || m.ActiveTurn() != "")
					if canStop {
						icon = stop
						iconSize = 18
						iconKey = "primary-stop-icon"
						label = "停止当前轮"
						disabled = !presentationConnected || !m.RunReadiness().Capabilities.Interrupt
					}
					fill := t.Accent
					if disabled {
						fill = subtle(t)
					}
					send := controlFeedback(c, n.ButtonBase(c), 14, true).Size(28, 28).Radius(14).TextColor(t.AccentText).Label(label).Disabled(disabled)
					send.Background(send.AnimateColor("send-fill", fill, nonMotionAnimation(c, 140*time.Millisecond))).Children(func() {
						morphScale := float32(.82)
						if c.Preferences().ReduceMotion {
							morphScale = 1
						}
						motion := n.ElementTransition{Duration: nonMotionAnimation(c, 120*time.Millisecond).Duration, Ease: n.EaseOut, Enter: &n.Motion{Opacity: 0, Scale: morphScale}, Exit: &n.Motion{Opacity: 0, Scale: morphScale}}
						if canStop {
							motion.Exit = nil
						}
						if stopped {
							motion.Enter = nil
						}
						n.Icon(c.Key(iconKey), icon).Size(iconSize, iconSize).Transition(motion)
					})
					if reason := m.ReadOnlyConversationReason(); reason != "" {
						send.Tooltip(reason)
					}
					if send.Clicked() {
						if canStop {
							v.interrupt()
						} else {
							m.Drafts[key] = draft
							v.submit()
						}
					}
				})
			})

			if v.composerNaturalHeight > 0 && resize {
				composer.Absolute().Left(0).Right(0).Bottom(0)
			}
			invalidate := c.Services().Invalidate
			composer.DrawOver(func(_ *n.Painter, r n.Rect) {
				changed := false
				if input.Valid() {
					// Measure the live editor even when its viewport clips it
					// or its entry transition has zero opacity.
					bounds := input.LayoutBounds()
					if bounds.H > 0 && math.Abs(float64(v.composerInputHeight-bounds.H)) > .5 {
						v.composerInputHeight = bounds.H
						changed = true
					}
				}
				if v.composerHeightKey == stackKey {
					chrome := r.H + 2 - shownInputHeight - attachmentHeight - quoteHeight
					v.composerNaturalHeight = chrome + v.composerInputHeight + attachmentHeight + quoteHeight
					if math.Abs(float64(v.composerChromeHeight-chrome)) > .5 {
						v.composerChromeHeight = chrome
						changed = true
					}
					if changed {
						invalidate()
					}
				}
			})
			if m.ActiveQueueEdit(m.SessionID).ID != "" {
				// Keep expanding editor contents below the pinned edit controls.
				n.Column(c.Key("queue-edit-header-surface")).Absolute().Left(1).Right(1).Top(1).Height(37).Radius(15, 15, 0, 0).Background(bg).IgnoreInput(true)
			}
			v.queueEditBar(c, t)
			if !home {
				v.loadingComposerSkeleton(c, t)
			}
		})
		if v.composerNaturalHeight > 0 && resize {
			heightFrame.Height(shownChromeHeight + shownInputHeight + attachmentHeight + quoteHeight)
		}
	})
	if !home {
		stack.Draw(func(p *n.Painter, r n.Rect) {
			// Continue the bottom clearance behind the editor's 16 px lower
			// corners, before its rounded surface and border are painted.
			p.Fill(n.Rect{X: r.X, Y: r.Y + r.H - 16, W: r.W, H: 16}, t.Background, 0)
		})
	}
	if files := stack.DroppedFiles(); len(files) > 0 {
		v.addAttachmentFiles(key, files)
	}
	v.composerSendTransition(c, stack, home)
	v.composerHadFocus = stack.FocusWithin()
	return goalShown
}
func (v *View) runControl(c *n.Context, t *n.Theme, key string, cfg domain.RunConfig) {
	ready := v.Model.RunReadiness()
	descriptor := ready.Descriptor()
	missingHarness := v.Model.SessionHarnessMissing(v.Model.SessionID)
	agent := runAgentCaption(ready)
	if missingHarness {
		agent = "Profile 已删除"
	}
	summary := cfg.Model
	if summary == "" {
		summary = "未选择模型"
	}
	if missingHarness {
		summary = "Profile 已删除"
	}
	if cfg.Effort != "" && !missingHarness {
		summary += " · " + cfg.Effort
	}
	if cfg.Plan && !missingHarness {
		summary += " · Plan"
	}
	if cfg.Fast && !missingHarness {
		summary += " · Fast"
	}
	missing := v.Model.ModelUnavailable()
	tip := agent + " · " + summary
	description := tip
	if missingHarness {
		tip = "此会话关联的 Profile 已删除，请切换其他 Agent"
		description = tip
	} else if missing {
		tip = cfg.Model + " 已不可用，请更换模型"
		description += "，模型已不可用，请更换模型"
	} else if !v.Model.Connected {
		description += "，设备未连接"
	} else if ready.State != domain.RuntimeReady {
		reason := "运行配置暂不可用"
		if ready.Error != "" {
			reason = feedbackDetails(ready.Error)
		} else if ready.State == domain.RuntimeRefreshing {
			reason = "正在刷新运行配置"
		}
		description += "，" + reason
	}
	trigger := control(c.Key("run-trigger:" + key)).Height(28).MaxWidth(390).MinWidth(0).Shrink(1).PaddingX(6).Radius(6).Label("运行配置").Description(description).Tooltip(tip)
	modelColor := t.TextMuted
	if missing || missingHarness {
		modelColor = t.Danger
	}
	modelColor = trigger.AnimateColor("model-availability", modelColor, motionAnimation(c, 180*time.Millisecond))
	trigger.Children(func() {
		font := n.Font{Family: c.Theme().Font, Size: 12, Weight: 400}
		model := cfg.Model
		if model == "" {
			model = "选择模型"
		}
		if missingHarness {
			model = "Profile 已删除"
		}
		text := model
		if cfg.Effort != "" && !missingHarness {
			text += " · " + cfg.Effort
		}
		n.Row(c).MinWidth(0).Gap(6).AlignItems(n.Center).Children(func() {
			renderColoredHarnessIcon(c, t, descriptor.Icon, 18)
			n.RichText(c, n.Span{Text: model, Color: modelColor}, n.Span{Text: strings.TrimPrefix(text, model)}).
				MinWidth(0).Shrink(1).Font(font.Family).FontSize(font.Size).FixedLineHeight(20).SingleLine().
				Ellipsis("…").TextColor(t.TextMuted).Label(summary)
			if cfg.Plan && !missingHarness {
				inlineSymbol(c, planModeIcon, text, font, 14, t.TextMuted).Shrink(0)
			}
			if cfg.Fast && !missingHarness {
				inlineSymbol(c, fastModeIcon, text, font, 14, t.TextMuted).Shrink(0)
			}
		})
	})
	canChooseAgent := v.Model.CanSwitchHarness()
	if trigger.Clicked() {
		if v.runMenu == runMenuClosed {
			v.runMenu = runMenuMain
			if missingHarness && canChooseAgent {
				v.runMenu = runMenuHarnesses
			} else if missing {
				v.runMenu = runMenuModels
			}
		} else {
			v.runMenu = runMenuClosed
		}
	}
	if v.runMenu == runMenuHarnesses && !canChooseAgent {
		v.runMenu = runMenuMain
	}
	open := v.runMenu != runMenuClosed
	popover(c.Key("run-panel:"+key), trigger, &open, func(panel n.Element) {
		phase := v.runMenu
		depth := 1
		if phase == runMenuMain {
			depth = 0
		}
		panel.AttachTo(trigger, n.AnchorTopEnd, n.AnchorBottomEnd)
		panel.Label("运行配置菜单").Width(240).Padding(4).Radius(9).Background(raised(t)).Border(1, t.Border).Shadow(0, 5, 18, 0, n.RGBA(0, 0, 0, .14)).Children(func() {
			configurationTabPanel(c.Key("run-menu-pages"), fmt.Sprint(phase), depth, configurationPanelFit, func() {
				if phase != runMenuMain {
					if ghost(c, "‹  返回").FillWidth().Padding(0, 8).TextAlign(n.Start).Clicked() {
						v.runMenu = runMenuMain
					}
					n.Scroll(c).MaxHeight(300).FillWidth().Children(func() {
						if phase == runMenuHarnesses {
							for _, info := range v.Model.SwitchableHarnesses(v.Model.SessionID) {
								hasNotes := info.Profile != nil && strings.TrimSpace(info.Profile.UsageNotes) != ""
								rowHeight := float32(28)
								if hasNotes {
									rowHeight = 42
								}
								choice := control(c.Key(info.ID), 6).FillWidth().Height(rowHeight).PaddingX(8).Label(info.Name).Children(func() {
									n.Column(c).FillWidth().Justify(n.Center).Children(func() {
										n.Row(c).FillWidth().Gap(6).AlignItems(n.Baseline).Children(func() {
											n.Text(c, info.Name).MinWidth(0).Shrink(1).SingleLine().TooltipWhenTruncated(info.Name)
											if info.Profile != nil {
												n.Text(c, "Profile").FontSize(11).FixedLineHeight(18).TextColor(t.TextMuted).PaddingX(5).Radius(4).Background(t.Text.Alpha(.06)).Shrink(0)
											} else {
												systemProfileBadge(c, info)
											}
										})
										if hasNotes {
											n.Text(c, info.Profile.UsageNotes).FontSize(11).FixedLineHeight(15).TextColor(t.TextMuted).SingleLine().Ellipsis("…")
										}
									})
								})
								if hasNotes {
									choice.Tooltip(info.Profile.UsageNotes)
								} else if isSystemAgentProfile(info) {
									choice.Description(systemProfileHelp)
								}
								if choice.Clicked() {
									if err := v.Model.SelectHarness(info.ID); err != nil {
										v.Model.Error = err.Error()
									}
									v.runMenu = runMenuMain
								}
							}
						} else if phase == runMenuModels {
							for _, model := range v.Model.ModelsForMenu(v.Model.ConnectionDeviceID(v.Model.ConnectionID()), ready.HarnessID, ready.Models) {
								label := model.Name
								if label == "" {
									label = model.ID
								}
								choice := ghost(c, label).FillWidth().Padding(0, 8).TextAlign(n.Start).Disabled(ready.State != domain.RuntimeReady)
								if label != model.ID {
									choice.Tooltip(model.ID)
								}
								if choice.Clicked() {
									cfg.Model = model.ID
									if v.Model.Error == app.ModelUnavailableMessage {
										v.Model.Error = ""
									}
									v.Model.SetConfig(key, cfg)
									v.Model.Config()
									v.runMenu = runMenuMain
								}
							}
						} else {
							for _, model := range ready.Models {
								if model.ID == cfg.Model {
									if model.DefaultEffort == "" && ghost(c, "默认").FillWidth().Padding(0, 8).TextAlign(n.Start).Disabled(ready.State != domain.RuntimeReady).Clicked() {
										cfg.Effort = ""
										v.Model.SetConfig(key, cfg)
										v.runMenu = runMenuMain
									}
									for _, effort := range model.Efforts {
										if ghost(c, effort).FillWidth().Padding(0, 8).TextAlign(n.Start).Disabled(ready.State != domain.RuntimeReady).Clicked() {
											cfg.Effort = effort
											v.Model.SetConfig(key, cfg)
											v.runMenu = runMenuMain
										}
									}
								}
							}
						}
					})
					return
				}
				if canChooseAgent {
					if settingRow(c, "Agent", agent+" ›").Disabled(v.Model.HasPendingInput()).Clicked() {
						v.runMenu = runMenuHarnesses
					}
				} else {
					n.Row(c).Height(28).PaddingX(8).AlignItems(n.Center).Children(func() {
						n.Text(c, "Agent").Grow(1)
						n.Text(c, agent).SingleLine().MaxWidth(160).TooltipWhenTruncated(agent)
					})
				}
				if settingRow(c, "模型", cfg.Model+" ›").Clicked() {
					v.runMenu = runMenuModels
				}
				effortsAvailable := false
				for _, model := range ready.Models {
					if model.ID == cfg.Model {
						effortsAvailable = len(model.Efforts) > 0
					}
				}
				if effortsAvailable {
					effort := cfg.Effort
					if effort == "" {
						effort = "默认"
					}
					if settingRow(c, "推理强度", effort+" ›").Clicked() {
						v.runMenu = runMenuEfforts
					}
				}

				fastAvailable := false
				for _, model := range ready.Models {
					if model.ID == cfg.Model {
						fastAvailable = model.Fast
					}
				}
				if ready.Plan || fastAvailable {
					n.Column(c).Height(1).FillWidth().Background(t.Border).MarginY(4)
				}
				if ready.Plan {
					plan := cfg.Plan
					if runOptionToggle(c, "Plan", planModeIcon, &plan).Changed() {
						cfg.Plan = plan
						v.Model.SetConfig(key, cfg)
					}
				}
				if fastAvailable {
					fast := cfg.Fast
					if runOptionToggle(c, "Fast", fastModeIcon, &fast).Changed() {
						cfg.Fast = fast
						v.Model.SetConfig(key, cfg)
					}
				}
			})
		})
	})
	if !open {
		v.runMenu = runMenuClosed
	}
}
func settingRow(c *n.Context, name, value string) n.Element {
	return control(c, 5).FillWidth().Height(28).PaddingX(8).Radius(5).Label(name).Children(func() {
		n.Row(c).FillWidth().AlignItems(n.Center).Children(func() {
			n.Text(c, name)
			n.Spacer(c).Grow(1)
			n.Text(c, value).SingleLine().MaxWidth(160).TooltipWhenTruncated(value)
		})
	})
}
func (v *View) conversation(c *n.Context, t *n.Theme, switchPane bool) {
	m := v.Model
	v.syncPagedHistory(c)
	v.syncSessionLoading(c)
	v.refreshConversationFind(c)
	// An empty detail keeps the dock mounted through first-turn hydration.
	// Its zero Session.ID also keeps the history-fold barrier unconsumed.
	detail := v.homeSendDetail(v.stoppingReplyDetail(m.Details[m.SessionID]))
	detail.Items = v.projectQueuedSends(detail.Items)
	v.prefetchSessionArtideckMeta(m.SessionID, detail.Items)
	viewKey := v.homeSendKey(m.SessionID)
	state := v.lists[m.SessionID]
	if h := v.homeSend; h != nil && h.in.SessionID == "" {
		if h.list == nil {
			h.list = &n.ListState{FollowEnd: true}
		}
		state = h.list
	}
	if state == nil {
		state = &n.ListState{FollowEnd: true}
	}
	if m.SessionID != "" {
		v.lists[m.SessionID] = state
	}
	// Follow measured layout, including the reveal tail after execution ends.
	// ListState owns interruption/reading anchors and stops itself when settled;
	// authoritative turn completion must not cut off an in-progress glide.
	reopening := m.FoldToolHistory[m.SessionID]
	if !v.reduceMotion && !reopening && v.historyExit == nil {
		state.FollowAnimation = &conversationFollowAnimation
	} else {
		state.FollowAnimation = nil
	}
	var heldSteer *domain.Item
	v.syncToolStopMotion(c)
	detail.Items, heldSteer = v.holdSteerMessage(c, detail)
	var rows []transcriptRow
	var turns map[string]domain.Turn
	var projection *transcriptProjection
	detail.Items, rows, turns, projection = v.buildTranscriptProjection(c, detail, reopening, heldSteer)
	if v.toolsAnimating {
		c.AnimationFrame()
	}
	state.Reveals = state.Reveals[:0]
	if !v.reduceMotion && projection != nil {
		projection.appendReveals(v, c, state)
	} else if !v.reduceMotion {
		for i, row := range rows {
			if row.opacity >= 1 || row.restarting || v.historySuffixRow(row) {
				continue
			}
			owner := row.toolParent
			if owner == "" {
				owner = row.group
			}
			if owner == "" {
				owner = row.key
			}
			previousOwner := ""
			if i > 0 {
				previousOwner = rows[i-1].toolParent
				if previousOwner == "" {
					previousOwner = rows[i-1].group
				}
			}
			// When the status already has its full height, reveal the heading
			// and tool body together so the heading cannot consume the whole reveal.
			// During live tool expand/collapse or a closing morph, keep the riding
			// status row in its own LayoutOnly reveal so the single green dot glides
			// unclipped between the heading icon slot and bottom status row.
			liveRidingStatus := row.toolStatus && owner == v.runningGroup && (v.closingStatusMorph(owner) || !v.toolArrivals.keepStatus[owner])
			if len(state.Reveals) > 0 && owner == previousOwner && rows[i-1].opacity == row.opacity &&
				(!rows[i-1].toolTitle || !v.toolArrivals.keepStatus[owner]) &&
				!liveRidingStatus {
				state.Reveals[len(state.Reveals)-1].End = i + 2
			} else {
				reveal := n.ListReveal{First: i + 1, End: i + 2, Progress: row.opacity}
				if row.toolParent != "" {
					if liveRidingStatus {
						reveal.LayoutOnly = true
					} else if v.closingStatusMorph(owner) {
						// During a unified closing morph, keep natural heights uncapped so
						// r1 + status sum identically to Y(t).
					} else if motion := v.toolMotions[owner]; motion != nil {
						// Animate the visible prefix below the heading rather than
						// racing through offscreen rows behind the composer.
						maxHeight := motion.maxHeight
						if maxHeight <= 0 {
							maxHeight = v.toolRevealBudget(c, state, n.Rect{}, false)
						}
						reveal.MaxHeight = maxHeight
						reveal.FromEnd = motion.fromEnd
					}
				}
				state.Reveals = append(state.Reveals, reveal)
			}
		}
	}
	v.historySuffixReveals(c, state, rows)
	if len(state.Reveals) != 0 {
		// Reveals own the frame-by-frame row height curve; keep the list
		// locked directly to the bottom instead of stacking a lagging follow
		// glide on top of the reveal animation.
		state.FollowAnimation = nil
	}
	if v.toolStopTransition() != nil || heldSteer != nil {
		state.FollowAnimation = nil
	}
	historyEndRow := len(rows) + 1
	hasNewer := detail.History != nil && detail.History.Newer
	if hasNewer {
		historyEndRow++
	}
	state.Key = func(i int) any {
		if i == 0 {
			return "history-top"
		}
		if i == historyEndRow {
			return "history-bottom"
		}
		if hasNewer && i == len(rows)+1 {
			return "history-newer"
		}
		row := rows[i-1]
		if row.footer != "" {
			if row.footerAfter != "" {
				return "reply-after:" + row.footerAfter
			}
			if key := v.toolArrivals.footerKeys[row.footer]; key != "" {
				return key
			}
			return "turn-footer:" + row.footer
		}
		if row.toolTitle {
			if key := v.toolArrivals.groupKeys[row.group]; key != "" {
				return key
			}
		} else if row.toolParent != "" && !row.toolStatus {
			return "tool-item:" + row.key
		} else if key := v.toolArrivals.reportKeys[row.key]; key != "" {
			return key
		}
		return row.key
	}
	state.SkipAnchor = func(i int) bool {
		return i == 0 || i == historyEndRow || hasNewer && i == len(rows)+1 || i > 0 && i <= len(rows) && rows[i-1].toolGap
	}
	state.FollowEnd = !hasNewer
	v.positionHistoryTarget(state, rows)
	v.positionWorkSource(c, state, rows)
	v.anchorHistoryRows(c, state, rows)
	v.anchorSentMessage(c, state, rows)
	v.positionFind(c, state, rows)
	v.applyPendingToolReveal(c, state, rows)
	tailRevealing := func(from int) bool {
		if v.reduceMotion || from < 0 || from >= len(rows) {
			return false
		}
		for k := from; k < len(rows); k++ {
			if rows[k].opacity >= 1 || rows[k].restarting || v.historySuffixRow(rows[k]) {
				return false
			}
		}
		return true
	}
	rowBounds := map[string]n.Rect{}
	history := n.List(c.Key("history:"+viewKey), state, historyEndRow+1, func(row int) {
		if row == 0 {
			height := float32(transcriptStartInset)
			if v.hasHistoryPageControl() {
				height = 48 + 20 + 8
			}
			n.Column(c.Key("transcript-top-spacer")).FillWidth().Height(height).Padding(48, 18, 0, 18).AlignItems(n.Center).Children(func() {
				v.historyPageControl(c, t, false)
			})
			return
		}
		if row == historyEndRow {
			// Keep the structural key/index stable; the list measures the dock
			// into its end padding in this layout, before the first paint.
			n.Column(c).Height(0)
			return
		}
		if hasNewer && row == len(rows)+1 {
			height := float32(0)
			if v.historyPage != nil && v.historyPage.error != "" && v.historyPage.readNewer {
				height = 20 + 8
			}
			n.Column(c).FillWidth().Height(height).AlignItems(n.Center).Children(func() { v.historyPageControl(c, t, true) })
			return
		}
		entry := rows[row-1]
		if entry.toolGap {
			gap := float32(32 - 8)
			if row >= 2 {
				prev := rows[row-2]
				if prev.toolStatus && v.outgoingSteerTool(prev.toolParent) != nil && prev.toolParent != v.runningGroup {
					if h := v.outgoingSteerTool(prev.toolParent); h != nil {
						// Expand the gap on the same clock as the outgoing status shrinks so
						// the steered user message destination stays fixed.
						gap = (32 - 8) * h.fraction(c.Now())
					}
				} else if prev.toolTitle {
					if h := v.steerFooterTransition(); h != nil && h.tool != nil && h.tool.inline && h.tool.group == prev.group {
						// Compensate for the folded heading bottom clearance growing 4 -> 8 DIP.
						gap = (32 - 4) - 4*h.fraction(c.Now())
					}
				}
			}
			n.Column(c).Height(gap)
			return
		}
		v.currentTranscriptRow = row
		i := entry.end
		item := entry.item
		bottom := float32(8)
		hasToolBody := entry.toolTitle && row < len(rows) && rows[row].toolParent == entry.group
		if !hasToolBody && i >= 0 && (i == len(detail.Items)-1 || (item.TurnID != "" && detail.Items[i+1].TurnID != item.TurnID)) {
			bottom = 32
			if _, ok := turns[item.TurnID]; ok {
				bottom = 8
			}
		}
		// Receipt spacing follows the rendered next row, including the local
		// waiting receipt before the accepted input receives its turn identity.
		if row < len(rows) && (rows[row].footer != "" || rows[row].restarting || rows[row].preparing != "") {
			bottom = 8
		}
		// Local compaction rows already occupy their place while the command
		// and source journal events catch up. Keep the same inter-item spacing.
		if row < len(rows) && (rows[row].item.Presentation == "compaction" || rows[row].item.Kind == "command") && rows[row].end < 0 {
			bottom = 8
		}
		// Metadata uses a smaller line box than prose. Match the visible
		// paragraph gap rather than reusing only its outer 8 DIP padding.
		if item.Kind == "assistant" && row < len(rows) {
			next := rows[row]
			if next.footer != "" || next.restarting || next.preparing != "" || next.group != "" || next.item.Kind == "request" || next.item.Presentation == "compaction" || domain.ReasoningSummary(next.item) {
				bottom = v.bodyMetadataGap()
			} else if !v.reduceMotion && next.opacity < 1 && !v.historySuffixRow(next) &&
				row+1 < len(rows) && (rows[row+1].footer != "" || rows[row+1].restarting || rows[row+1].preparing != "") {
				bottom = 8 + (v.bodyMetadataGap()-8)*(1-next.opacity)
			}
		}
		// Waiting is the first output slot. Keep the same user-to-output gap
		// when the status line gives way to real prose, tools or a request.
		if item.Kind == "user" || item.Kind == "command" {
			bottom = 32
		}
		if entry.footer != "" || entry.restarting || entry.preparing != "" {
			bottom = 32
		}
		if entry.footer != "" && row < len(rows) && (domain.ContinuationPresentation(rows[row].item.Presentation) || rows[row].item.DelegationReport != nil) {
			bottom = 8
			if tailRevealing(row) && entry.opacity > rows[row].opacity {
				bottom = 8 + 24*(1-rows[row].opacity)
			}
		}
		// A standalone compaction at the end of the transcript has no reply footer to
		// provide reading clearance above the dock.
		if row == len(rows) && item.Presentation == "compaction" && entry.toolParent == "" && !entry.toolTitle {
			bottom = 32
		}
		// When a trailing row's 32 DIP dock clearance compresses to 8 DIP because
		// a new tail row (such as a delegation report, continuation marker, or
		// turn footer) begins revealing below it, hand off that 24 DIP on the
		// arriving row's reveal clock so the transcript never jerks upward first.
		if bottom == 8 && row < len(rows) && entry.toolParent == "" && !hasToolBody && entry.footer == "" && !entry.restarting && entry.preparing == "" &&
			item.Kind != "user" && item.Kind != "command" && tailRevealing(row) && entry.opacity > rows[row].opacity {
			_, hasTurn := turns[item.TurnID]
			if (i >= 0 && !hasTurn) || domain.ContinuationMarker(item) || (item.Presentation == "compaction" && !entry.toolTitle) {
				bottom = 8 + 24*(1-rows[row].opacity)
			}
		}
		// Inline and trailing live status use the same 24 DIP reading slot.
		// Keep its extra clearance on the disclosure clock.
		if entry.toolStatus {
			bottom = 4
		} else if entry.toolTitle && entry.group == v.runningGroup {
			if morph, _ := v.activeToolGroupMorph(entry.group); morph != nil && morph.keepStatus {
				if !v.Model.ToolDisclosure(entry.group).Closed() {
					bottom = 8
				} else {
					bottom = morph.closingHeadingBottom(v.frameTime)
				}
			} else {
				bottom = 4 + 4*entry.toolReveal
			}
		}
		if entry.toolParent == "" && !entry.toolTitle && item.Presentation == "compaction" && row < len(rows) && rows[row].footer == item.TurnID && rows[row].replyBefore == nil && v.Model.Connected {
			turn := turns[item.TurnID]
			if turn.Status.Active() && v.runningActivity(turn).compaction == item.ID {
				bottom = 24 - 20
			}
		}
		if domain.ReasoningSummary(item) && v.runningReasoning == item.ID && domain.HistorySpacer(item) && row < len(rows) && rows[row].footer == item.TurnID && rows[row].replyBefore == nil && v.Model.Connected {
			bottom = 24 - 20
		}
		// A pending source takes the running footer's 24 DIP slot. Its
		// 20 DIP line needs only the remaining clearance, just like compaction.
		if item.Kind == "request" && row < len(rows) && rows[row].footer == item.TurnID && rows[row].replyBefore == nil && (item.Status == "pending" || item.Status == "submitting") && v.runningActivity(turns[item.TurnID]).waiting {
			bottom = 24 - 20
		}
		// A user message begins a new reading block even when steering keeps
		// the protocol turn identity. Match ordinary turn-to-user spacing.
		if row < len(rows) && rows[row].item.Kind == "user" {
			bottom = 32
		}
		if row < len(rows) && rows[row].toolGap {
			bottom = 8
		}
		if entry.toolStatus && v.outgoingSteerTool(entry.toolParent) != nil && entry.toolParent != v.runningGroup {
			// The outgoing row carries its clearance on the same clock.
			bottom = 0
		}
		if entry.toolStatus && entry.toolParent == v.runningGroup {
			if h := v.steerFooterTransition(); h != nil && h.toolOnly && h.turn == item.TurnID {
				bottom = 0
			}
		}
		if domain.ReasoningSummary(item) && v.outgoingSteerReasoning(item.ID) != nil && v.runningReasoning != item.ID {
			bottom = 0
		}
		if entry.toolTitle {
			if motion := v.toolStopTransition(); motion != nil && motion.folded && motion.stop.toolGroup == entry.group {
				bottom = 4 + 4*motion.fraction(c.Now())
			}
			if h := v.steerFooterTransition(); h != nil && h.tool != nil && h.tool.inline && h.tool.group == entry.group {
				bottom = 4 + 4*h.fraction(c.Now())
			}
		}
		if hasNewer && row == len(rows) && v.historyPage != nil && v.historyPage.error != "" && v.historyPage.readNewer {
			bottom = 8
		}
		// During a closing morph of a leading reasoning block, tool-item:r1's natural
		// height equals its pure text height (bottom=0) while the 8 DIP gap below the
		// clipped text moves to the top of tool-group:status. That matches standalone
		// activityBodyDisclosure's clip geometry pixel-for-pixel with zero pop-back.
		closingReasoningBody := entry.toolParent != "" && !entry.toolStatus && domain.ReasoningSummary(entry.item) && v.closingStatusMorph(entry.toolParent) && v.leadingReasoningMorphProgress(entry.toolParent, entry.item.ID) >= 0.99
		if closingReasoningBody {
			bottom = 0
		}
		closingStatusTop := float32(0)
		if entry.toolStatus && v.closingStatusMorph(entry.toolParent) {
			if morph, _ := v.activeToolGroupMorph(entry.toolParent); morph != nil {
				closingStatusTop = morph.closingStatusTop(v.frameTime)
			}
		}
		n.Column(c).FillWidth().PaddingX(18).AlignItems(n.Center).Children(func() {
			content := n.Column(c).FillWidth().MinWidth(0).MaxWidth(768).Gap(8).Padding(closingStatusTop, 0, bottom, 0).ClipX().Selectable()
			if entry.footer == "" && entry.group == "" && (item.Kind == "user" || item.Kind == "assistant" || item.Kind == "command") {
				n.SelectionItem(content, item.ID)
			}
			v.sentMessagePose(c, content, item)
			if entry.toolParent != "" && !entry.toolStatus {
				morphP := v.leadingReasoningMorphProgress(entry.toolParent, entry.item.ID)
				railX := toolTimelineInset*(1-morphP) + toolGlyphSlot/2 - .5
				hasNext := row < len(rows) && rows[row].toolParent == entry.toolParent && !rows[row].toolStatus
				leftPadding := float32(toolTimelineInset + toolGlyphSlot + toolTimelineGap)
				if closingReasoningBody {
					// Match standalone reasoning's 22 DIP indent (16 + 6) so the
					// text keeps its exact wrap width with zero reflow on merge.
					leftPadding = transcriptGlyphSlot + 6
				}
				content.Padding(0, 0, bottom, leftPadding).Draw(func(p *n.Painter, r n.Rect) {
					if closingReasoningBody && r.H > 2 {
						// Preserve standalone reasoning's vertical rail while folding out.
						p.Fill(n.Rect{X: r.X + railX, Y: r.Y, W: 1, H: r.H - 2}, t.Border, 0)
					} else if hasNext && r.H > 20 {
						p.Fill(n.Rect{X: r.X + railX, Y: r.Y + 20, W: 1, H: r.H - 20}, t.Border, 0)
					}
				})
				rowOpacity := entry.opacity
				if projection != nil {
					rowOpacity = projection.toolGroupOpacity(entry.toolParent)
				}
				if rowOpacity < 1 {
					paintOpacity := rowOpacity
					if closingReasoningBody {
						// Keep full text contrast while height collapses, gently fading
						// only over the final 20 DIP (last line) as it tucks away.
						if morph, _ := v.activeToolGroupMorph(entry.toolParent); morph != nil {
							paintOpacity = morph.closingBodyOpacity(v.frameTime)
						}
					}
					content.Opacity(paintOpacity)
					if !v.reduceMotion && !closingReasoningBody {
						content.Transform(n.Translation(0, -4*(1-rowOpacity)))
					}
				}
			}
			if (entry.group != "" || entry.toolParent == "" && !entry.restarting) && entry.opacity < 1 {
				content.Opacity(entry.opacity)
			}
			if motion := v.motionForInput(entry.footerAfter); entry.footerAfter != "" && motion != nil && motion.afterToolFooter && motion.phase == sentAnimating &&
				entry.replyBefore == nil && turns[entry.footer].Status.Active() && !v.reduceMotion {
				// Its layout is already part of the flight destination. Reveal
				// the new running caption only once the bubble reaches it.
				elapsed := c.Now().Sub(motion.started) - motion.animation().Duration
				content.Opacity(n.EaseOut(min(1, max(0, float32(elapsed)/float32(60*time.Millisecond)))))
				c.AnimationFrame()
			}
			content.DrawOver(func(_ *n.Painter, r n.Rect) {
				rowBounds[entry.key] = r
				v.captureFindRowBounds(entry.key, r)
			})
			v.historySuffixPose(c, content, entry)
			content.Children(func() {
				if entry.preparing != "" {
					v.homeSendStatus(c, t, entry.preparing)
				} else if entry.restarting {
					if motion := v.historyExit; motion != nil && motion.visualPhase.IsZero() {
						motion.visualPhase = c.Now()
					}
					v.turnFooter(c, t, domain.Turn{Status: "running"})
				} else if entry.replyBefore != nil {
					v.replyBeforeInputFooter(c, t, turns[entry.footer], entry.replyBefore)
				} else if entry.footer != "" {
					v.turnFooter(c, t, turns[entry.footer])
				} else if entry.toolTitle {
					v.toolGroupTitle(c, t, entry, row)
				} else if entry.toolStatus {
					v.toolGroupProgress(c, t, entry)
				} else if entry.toolParent != "" {
					v.toolTimelineItem(c, t, entry, toolTimelineInset)
				} else {
					v.item(c, t, item)
				}
			})
		})
	}).Absolute().Left(0).Right(0).Top(0).Bottom(0).ScrollbarInsets(8, 0, 8, 0).Label("对话记录").Opacity(v.loadingHistoryOpacity()).IgnoreInput(v.loadingBlocksComposer())
	history.DrawOver(func(_ *n.Painter, r n.Rect) {
		v.historyRowBounds = rowBounds
		v.historyScrollY, _ = state.ScrollEdges()
		v.historyViewport = r
	})
	history.HandleInput(v.historyInput)
	n.VirtualTextSelection(history, func(key string) (string, bool) {
		for _, item := range detail.Items {
			if item.ID == key {
				if item.Kind == "user" || item.Kind == "command" {
					return v.messageCopyText(item), true
				}
				return item.Text, true
			}
		}
		return "", false
	})
	if !v.loadingBlocksComposer() {
		v.conversationOutline(c, t, state, rows, projection)
	}
	v.prefetchHistory(c, state, rows)
	n.Column(c.Key("conversation-toolbar")).Absolute().Left(0).Right(0).Top(0).Height(mainToolbarHeight).Padding(0, conversationScrollbarGutter, 0, 0).Label("会话顶栏").Draw(func(p *n.Painter, r n.Rect) {
		// History is clipped to its reading column, so the gutter contains
		// only the pane background and native thumb, never overflowing text.
		p.Fill(n.Rect{X: r.X, Y: r.Y, W: max(0, r.W-conversationScrollbarGutter), H: r.H}, t.Background, 0)
	}).Children(func() { v.toolbar(c, t, switchPane) })
	paneWidth := state.Bounds(c).W
	if paneWidth <= 0 {
		w, _ := c.Size()
		paneWidth = max(0, w-navigationSidebarWidth(w))
	}
	v.conversationFindBar(c, t, paneWidth)
	state.EndOverlayRelease = 0
	dock := n.Column(c.Key("conversation-dock")).Absolute().Left(0).Right(0).Bottom(8).PaddingX(18).AlignItems(n.Center).Gap(8).Label("会话底部面板")
	var goalDock bool
	dock.Children(func() {
		v.notice(c, t)
		v.pending(c, t, detail)
		v.sideChatDocked(c, t)
		goalDock = v.composer(c, t, false)
	})
	dock.Draw(func(p *n.Painter, r n.Rect) {
		width := max(0, r.W-conversationScrollbarGutter)
		if goalDock {
			// Cover the fixed stack while leaving history visible beside the
			// separately attached return control above it.
			p.Fill(n.Rect{X: r.X, Y: r.Y, W: width, H: r.H + 8}, t.Background, 0)
			return
		}
		// Cards paint their own opaque rounded surfaces; the composer also
		// covers its lower corners. Continue that cover to the pane bottom,
		// leaving the native scrollbar gutter uncovered.
		p.Fill(n.Rect{X: r.X, Y: r.Y + r.H, W: width, H: 8}, t.Background, 0)
	})
	// Native wrapping and question disclosure determine the complete dock height.
	invalidate := c.Services().Invalidate
	dock.DrawOver(func(_ *n.Painter, r n.Rect) {
		if math.Abs(float64(v.dockHeight-r.H)) > .5 {
			v.dockHeight = r.H
			invalidate()
		}
	})
	state.EndOverlay = dock
	v.sessionLoadingOverlay(c, t)
	if !v.loadingBlocksComposer() {
		v.returnToLatest(c, t, state, dock)
	}
}

func (v *View) item(c *n.Context, t *n.Theme, item domain.Item) {
	v.itemWithTitle(c, t, item, nil)
}

func (v *View) itemWithTitle(c *n.Context, t *n.Theme, item domain.Item, titleInfo *conversationui.ToolTitleInfo) {
	if domain.HookNotice(item) {
		return
	}
	if item.SystemNotice != nil && item.Presentation != "compaction" {
		v.systemNoticeItem(c, t, item)
		return
	}
	if item.AutoApprovalReview != nil {
		v.autoApprovalReviewCard(c, t, item)
		return
	}
	if item.PlanProposal != nil {
		v.proposedPlanCard(c, t, item)
		return
	}
	if item.DelegationGroup != nil {
		v.delegationGroupCard(c, t, item)
		return
	}
	if item.DelegationReport != nil {
		v.delegationReportDisclosure(c, t, item, domain.ContinuationMarker(item), true)
		return
	}
	if item.McpApp != nil && item.Kind != "tool" {
		v.mcpAppSurfaceCard(c, t, item)
		return
	}
	switch item.Kind {
	case "user", "command":
		v.historyUserMessage(c, t, item)
	case "assistant":
		v.assistantReply(c, item)
	case "tool":
		if !commandItem(item) {
			v.activityItemWithTitle(c, t, item, titleInfo)
			return
		}
		item.Presentation = "command"
		item = conversationui.ToolForDisplay(item)
		n.Column(c).FillWidth().Children(func() {
			key := v.commandOutputKey(item.ID, "")
			display := conversationui.CommandOutputTextFor(item, titleInfo)
			hasBody := commandHasBodyText(item, display)
			heading := v.activityHeading(c, t, item, v.Model.Collapsed[key], hasBody, titleInfo)
			if heading.Clicked() && hasBody {
				if list := v.lists[v.Model.SessionID]; len(item.Parts)+len(item.Files) > 0 && list != nil {
					list.KeepRowWithinContent(v.currentTranscriptRow, heading.Bounds().Y-list.Bounds(c).Y)
				}
				v.Model.Collapsed[key] = !v.Model.Collapsed[key]
			}
			v.commandOutputWithText(c, t, item, heading, display, hasBody)
		})
	case "activity", "reasoning":
		v.activityItemWithTitle(c, t, item, titleInfo)
	case "request_result":
		v.requestResult(c, t, item)
	case "request":
		v.requestSource(c, t, item, false, v.replyStreams[item.ID])
	default:
		n.Text(c, item.Text).TextColor(t.TextMuted).FontSize(12).ContentTransition(n.ContentTransition{Animation: animationPointer(c, 180*time.Millisecond)})
	}
}
func (v *View) turnFooter(c *n.Context, t *n.Theme, turn domain.Turn) {
	v.replyFooter(c, t, turn, "")
}

// Receipt and turn status share their full native subtree, so hydration can
// replace the label without restarting row entrance or content animation.
func (v *View) replyFooter(c *n.Context, t *n.Theme, turn domain.Turn, preparing string) {
	if turn.StopReason == "" && v.toolStopFooter(c, t, turn) {
		return
	}
	if (turn.Status.Active() || preparing != "") && v.stoppingTurn(turn.ID) {
		turn.Status = domain.ExecutionInterrupted
		preparing = ""
	}
	if turn.StopReason != "" {
		turnStopNotice(c.Key("turn-stop"), t, turn)
		if turn.Presentation == "compaction" {
			return
		}
	}
	interrupted := turn.Status == domain.ExecutionInterrupted
	frameKey := "reply-footer"
	if interrupted {
		// Removing the running footer's parent also removes its exit layers.
		frameKey = "interrupted-reply-footer"
	}
	if turn.Retry != nil && turn.Status.Active() {
		v.turnRetryBanner(c, t, turn)
	}
	frame := n.Column(c.Key(frameKey)).Label("回复信息").FillWidth().MinHeight(24)
	glideStart := n.Local(frame, "glide-start", func() time.Time { return time.Time{} })
	glideOriginY := n.Local(frame, "glide-origin-y", func() float32 { return 0 })
	glideOriginScrollY := n.Local(frame, "glide-origin-scroll-y", func() float32 { return 0 })
	glideFromLabel := n.Local(frame, "glide-from-label", func() string { return "" })
	replySummary := turn.ID != "" && (turn.Status == domain.ExecutionCompleted || turn.Status == domain.ExecutionInterrupted || turn.Status == domain.ExecutionAbandoned)
	state := string(turn.Status)
	connected := v.currentPresentationConnected(c)
	if (turn.Status == "running" || turn.Status == "starting") && !connected {
		state = "disconnected"
	}
	activity := v.runningActivity(turn)
	standaloneCompaction := activity.compaction != "" && !v.compactionInToolSpan(v.Model.Details[v.Model.SessionID], activity.compaction)
	liveEmptyReasoning := v.runningReasoning != "" && activity.hiddenReasoning && v.activityTurn == turn.ID
	delegated := activity.sending == "" && turn.Status.Active() && ((v.runningGroup != "" && v.activityTurn == turn.ID) || liveEmptyReasoning || connected && standaloneCompaction)
	waiting := activity.sending == "" && turn.Status.Active() && connected && activity.waiting
	if h := v.steerFooterTransition(); h != nil && h.toolOnly && h.turn == turn.ID && turn.Status.Active() && !delegated && !waiting {
		p := h.fraction(c.Now())
		height := 24 * p
		conversationui.SyncAnimatedContentHeight(frame, height, 24)
		frame.MinHeight(0).Height(height).Children(func() {
			n.Column(c.Key("natural-content")).FillWidth().Shrink(0).Absolute().Left(0).Right(0).Top(0).Children(func() {
				replyFooterRow(c, "running").Children(func() {
					fromLabel := ""
					if h.tool != nil {
						fromLabel = h.tool.label
					} else if h.reasoning != nil {
						fromLabel = h.reasoning.label
					}
					v.runningStatusGlide(c, t, turn, h.glideFraction(c.Now()), h.originY, h.originScrollY, h.originX, fromLabel, nil)
				})
			})
		})
		return
	}
	if preparing != "" || turn.Status == "running" || turn.Status == "starting" {
		frame.MinHeight(0)
	}
	if preparing != "" || state == "starting" {
		state = "running"
	}
	// A tool-to-prose handoff already has its final footer height. A second
	// entrance/height animation would clip the new dot and move it on screen.
	if p := v.runningProgress; !delegated && !standaloneCompaction && !waiting && state == "running" && p != nil && p.turn == turn.ID && p.handoff != nil {
		conversationui.SyncAnimatedContentHeight(frame, 24, 24)
		glidingFromTool := p.handoff.OriginY > 0 && !v.reduceMotion
		var glideU float32 = 1
		if glidingFromTool {
			if p.handoff.Active(c.Now(), v.reduceMotion) {
				glideU = p.handoff.Fraction(c.Now())
				c.AnimationFrame()
			} else {
				glidingFromTool = false
			}
		}
		if !glidingFromTool {
			frame.Clip()
		}
		frame.Height(24).Children(func() {
			n.Column(c.Key("natural-content")).FillWidth().Children(func() {
				// Retain the running row's exit for a later insertion, with no
				// second entrance during the tool-to-prose handoff.
				replyFooterRow(c, "running").Transition(n.ElementTransition{
					Duration: steerFooterDuration, Ease: n.EaseOut, Exit: &n.Motion{Opacity: 0},
				}).Children(func() {
					if glidingFromTool {
						v.runningStatusGlide(c, t, turn, glideU, p.handoff.OriginY, p.handoff.OriginScrollY, p.handoff.OriginX, p.handoff.Label, p.handoffCollapse)
					} else {
						v.runningStatus(c, t, turn)
					}
				})
			})
		})
		return
	}
	replacement := ""
	if waiting {
		items := v.Model.Details[v.Model.SessionID].Items
		for i := len(items) - 1; i >= 0; i-- {
			item := items[i]
			if item.TurnID != turn.ID || item.WorkID != "" || domain.HistorySpacer(item) {
				continue
			}
			if item.Kind == "request" && (item.Status == "pending" || item.Status == "submitting") {
				replacement = item.ID
			}
			break
		}
	}
	if delegated && !waiting {
		if v.runningGroup != "" && v.activityTurn == turn.ID {
			morph, _ := v.activeToolGroupMorph(v.runningGroup)
			closedIdle := v.Model.ToolDisclosure(v.runningGroup).Closed() && v.toolMotions[v.runningGroup] == nil
			if morph != nil && morph.keepStatus || v.toolArrivals != nil && v.toolArrivals.keepStatus[v.runningGroup] {
				replacement = v.runningGroup + ":status"
			} else if closedIdle && (morph == nil || morph.origin.wasLive) {
				replacement = v.runningGroup
			}
		} else if standaloneCompaction {
			replacement = activity.compaction
			if key := v.contextRowKeys[v.Model.WorkKey(v.Model.SessionID, replacement)]; key != "" {
				replacement = key
			}
		} else if liveEmptyReasoning {
			replacement = v.runningReasoning
		}
	}
	wasDelegated := n.Local(frame, "was-delegated", func() bool { return false })
	delegatedOwner := n.Local(frame, "delegated-owner", func() string { return "" })
	currentDelegatedOwner := func() string {
		if !delegated || waiting {
			return ""
		}
		if liveEmptyReasoning {
			return "reasoning:" + v.runningReasoning
		}
		if standaloneCompaction {
			key := activity.compaction
			if mapped := v.contextRowKeys[v.Model.WorkKey(v.Model.SessionID, key)]; mapped != "" {
				key = mapped
			}
			return "compaction:" + key
		}
		return ""
	}
	if replacement != "" {
		*wasDelegated = true
		*delegatedOwner = currentDelegatedOwner()
		*glideStart = time.Time{}
		*glideOriginY = 0
		*glideOriginScrollY = 0
		frame.Clip()
		// The replacement summary already reveals its actual height. Give up
		// the old slot on that same clock, so status ownership alone cannot
		// change the transcript height or trigger bottom-follow scrolling.
		remaining := float32(0)
		if !v.reduceMotion && v.toolArrivals != nil {
			if arrival := v.toolArrivals.motions[replacement]; arrival != nil {
				progress, _ := arrival.sample(c.Now())
				remaining = 1 - progress
			}
		}
		base := float32(24)
		if h := v.steerFooterTransition(); h != nil && h.toolOnly && h.turn == turn.ID {
			base *= h.fraction(c.Now())
		}
		frame.Height(frame.Jump("height", base*remaining))
		return
	}
	if delegated || waiting {
		*wasDelegated = true
		*delegatedOwner = currentDelegatedOwner()
		*glideStart = time.Time{}
		*glideOriginY = 0
		*glideOriginScrollY = 0
	}
	duration := 180 * time.Millisecond
	if interrupted {
		duration = 0
	}
	sameSlotTakeover := false
	if !delegated && !waiting && *delegatedOwner != "" {
		prevOwner := *delegatedOwner
		*delegatedOwner = ""
		if state == "running" {
			if rowKey, ok := strings.CutPrefix(prevOwner, "compaction:"); ok {
				// Settled compaction stays above; glide the entire indicator
				// smoothly down from the compaction row into this footer.
				if !v.reduceMotion {
					*glideStart = c.Now()
					*glideOriginY = v.historyRowBounds[rowKey].Y
					*glideOriginScrollY = v.historyScrollY
					*glideFromLabel = "正在压缩上下文"
				} else {
					sameSlotTakeover = true
				}
			} else if id, ok := strings.CutPrefix(prevOwner, "reasoning:"); ok {
				vanished := true
				hasBody := false
				for _, item := range v.Model.Details[v.Model.SessionID].Items {
					if item.ID == id {
						if !domain.HistorySpacer(item) {
							vanished = false
							hasBody = true
						}
						break
					}
				}
				if vanished {
					sameSlotTakeover = true
				} else if hasBody {
					// Glide down for both streaming reasoning AND single-packet
					// Final reasoning summaries while the turn remains active.
					if !v.reduceMotion {
						*glideStart = c.Now()
						*glideOriginY = v.historyRowBounds[id].Y
						*glideOriginScrollY = v.historyScrollY
						*glideFromLabel = "正在思考"
						if v.toolArrivals != nil && v.toolArrivals.standalone != nil {
							if snap, ok := v.toolArrivals.standalone[id]; ok && snap.label != "" && snap.wasLive {
								*glideFromLabel = snap.label
							}
						}
					} else {
						sameSlotTakeover = true
					}
				}
			}
		}
	}
	if !delegated && !waiting && state == "running" && !glideStart.IsZero() {
		elapsed := c.Now().Sub(*glideStart)
		if elapsed < conversationui.IndicatorGlideDuration && !v.reduceMotion {
			u := max(0, min(1, float32(elapsed)/float32(conversationui.IndicatorGlideDuration)))
			height := 24 * n.EaseOut(u)
			conversationui.SyncAnimatedContentHeight(frame, height, 24)
			frame.MinHeight(0).Height(frame.Jump("height", height)).Children(func() {
				n.Column(c.Key("natural-content")).FillWidth().Shrink(0).Children(func() {
					replyFooterRow(c, "running").Transition(n.ElementTransition{
						Duration: steerFooterDuration, Ease: n.EaseOut, Exit: &n.Motion{Opacity: 0},
					}).Children(func() {
						v.runningStatusGlide(c, t, turn, u, *glideOriginY, *glideOriginScrollY, 0, *glideFromLabel, nil)
					})
				})
			})
			c.AnimationFrame()
			return
		}
		*glideStart = time.Time{}
		*glideOriginY = 0
		*glideOriginScrollY = 0
		*glideFromLabel = ""
		sameSlotTakeover = true
	}
	frame.Clip()
	if sameSlotTakeover {
		conversationui.SyncAnimatedContentHeight(frame, 24, 24)
	}
	initiallyVisible := (!*wasDelegated || sameSlotTakeover) && !delegated && !waiting
	if turn.Failure != nil && turn.Status == domain.ExecutionFailed {
		v.turnFailureCard(c, t, turn)
	}
	v.transcriptContentHeight(c, frame, !delegated && !waiting, initiallyVisible, duration, func() float32 {
		row := replyFooterRow(c, state)
		if sameSlotTakeover {
			row.Transition(n.ElementTransition{
				Duration: steerFooterDuration, Ease: n.EaseOut, Exit: &n.Motion{Opacity: 0},
			})
		} else if !interrupted {
			row.Transition(fadeMotion(c, 180*time.Millisecond))
		}

		row.Children(func() {
			if delegated || waiting {
				return
			}
			if preparing != "" {
				v.progressStatus(c, t, runningActivity{label: preparing}, nil)
				return
			}
			if state == "disconnected" {
				n.Text(c, "暂时无法查看回复进度").FontSize(11).FixedLineHeight(20).TextColor(t.TextMuted)
				return
			}
			label := string(turn.Status)
			switch turn.Status {
			case "running":
				label = "进行中"
			case "interrupted":
				label = "已停止"
			case "failed":
				label = "本轮失败"
				if turn.UsageLimit != nil {
					label = "用量耗尽"
				}
			case "abandoned":
				label = "已结束 · 结果未确认"
			case "unknown":
				label = "执行状态待核实"
			}
			if replySummary {
				v.replyFooterSummary(c, t, turn, nil, label)
			} else if turn.Status == "running" || turn.Status == "starting" {
				v.runningStatus(c, t, turn, sameSlotTakeover)
			} else {
				animation := motionAnimation(c, 160*time.Millisecond)
				ink := t.TextMuted
				if turn.Status == domain.ExecutionFailed {
					ink = t.Danger
				}
				n.Text(c, label).FontSize(11).FixedLineHeight(20).TextColor(ink).ContentTransition(n.ContentTransition{Animation: &animation})
				if turn.Status == domain.ExecutionFailed && turn.UsageLimit != nil && turn.UsageLimit.ResetAt != nil && !turn.UsageLimit.ResetAt.IsZero() {
					resetText := "预计 " + turn.UsageLimit.ResetAt.Local().Format("15:04") + " 恢复"
					n.Text(c, resetText).FontFeatures("tnum").FontSize(11).FixedLineHeight(20).TextColor(t.TextMuted)
				}
				if turn.Status == domain.ExecutionFailed && turn.Error != "" && turn.UsageLimit == nil && turn.Failure == nil {
					n.Text(c, turn.Error).FontSize(11).FixedLineHeight(20).TextColor(t.Danger).SingleLine().MaxWidth(480).Tooltip(turn.Error).
						Transition(fadeMotion(c, 160*time.Millisecond))
				}
			}
			if !replySummary && !turn.Status.Active() && turn.DurationMS != nil {
				n.Text(c, fmt.Sprintf("%.1f 秒", float64(*turn.DurationMS)/1000)).FontFeatures("tnum").FontSize(11).FixedLineHeight(20).TextColor(t.TextMuted)
			}
			if !replySummary && !turn.Status.Active() && conversationui.HasTurnUsage(turn) {
				v.turnUsageSummary(c, t, turn, false, false)
			}
		})
		return 0
	})
}

func (v *View) replyBeforeInputFooter(c *n.Context, t *n.Theme, turn domain.Turn, boundary *replyBoundary) {
	frame := n.Column(c.Key("reply-footer")).Label("回复信息").FillWidth().MinHeight(24).Clip()
	handoff := v.steerFooterTransition()
	if handoff != nil && handoff.input == boundary.inputID && handoff.tool != nil && handoff.tool.inline {
		p := handoff.fraction(c.Now())
		height := 24 * p
		conversationui.SyncAnimatedContentHeight(frame, height, 24)
		frame.MinHeight(0).Height(height).Children(func() {
			n.Column(c.Key("natural-content")).FillWidth().Shrink(0).Absolute().Left(0).Right(0).Top(0).Children(func() {
				replyFooterRow(c, "reply-before-input").Opacity(p).IgnoreInput(true).Children(func() {
					v.replyFooterSummary(c, t, turn, boundary, "")
				})
			})
		})
		return
	}
	v.transcriptContentHeight(c, frame, true, true, steerFooterDuration, func() float32 {
		row := replyFooterRow(c, "reply-before-input")
		if h := v.steerFooterTransition(); h != nil && h.input == boundary.inputID {
			if tool := h.tool; tool != nil {
				p := h.fraction(c.Now())
				row.Opacity(p).IgnoreInput(true)
				if !tool.inline {
					n.Column(c.Key("outgoing-tool-progress")).Absolute().Top(0).Left(0).Right(0).Opacity(1 - p).IgnoreInput(true).Children(func() {
						v.toolProgressLine(c, t, tool.label, tool.elapsed, tool.shimmerAt, 1)
					})
				}
			} else {
				row.Transition(fadeMotion(c, steerFooterDuration)).IgnoreInput(true)
			}
		}
		row.Children(func() { v.replyFooterSummary(c, t, turn, boundary, "") })
		return 0
	})
}

func replyFooterRow(c *n.Context, state string) n.Element {
	return n.Row(c.Key("state:" + state)).FillWidth().Wrap().Gap(messageFooterGap).MinHeight(24).AlignItems(n.Baseline)
}

func (v *View) replyFooterSummary(c *n.Context, t *n.Theme, turn domain.Turn, boundary *replyBoundary, label string) {
	before := ""
	endedAt, elapsed := turn.CompletedAt, turn.DurationMS
	if boundary != nil {
		before = boundary.inputID
		endedAt, elapsed = boundary.end, nil
		// Imported history can only report the turn's opening timestamp for
		// these inputs. It cannot establish a later insertion time.
		if endedAt != nil && (endedAt.IsZero() || turn.StartedAt != nil && !endedAt.After(*turn.StartedAt)) {
			endedAt = nil
		}
		if endedAt != nil && boundary.start != nil && !boundary.start.IsZero() && !endedAt.Before(*boundary.start) {
			ms := endedAt.Sub(*boundary.start).Milliseconds()
			elapsed = &ms
		}
	}
	metricText := func(text string) n.Element {
		field := n.Text(c, text).FontFeatures("tnum").FontSize(11).FixedLineHeight(20).TextColor(t.TextMuted)
		if boundary == nil && turn.Status != domain.ExecutionInterrupted {
			field.ContentTransition(n.ContentTransition{Numeric: true, Animation: animationPointer(c, 180*time.Millisecond)})
		}
		return field
	}
	copy := n.ButtonBase(c.Key("copy-reply:"+turn.ID+before)).Size(messageFooterActionWidth, 24).Justify(n.Start).Label("复制回复")
	copiedUntil := n.Local(copy, "copied-until", func() time.Time { return time.Time{} })
	if copy.Clicked() {
		items := v.stoppingReplyDetail(v.Model.Details[v.Model.SessionID]).Items
		if text := messageReplyText(items, turn.ID, before); text != "" {
			c.WriteClipboard(text)
			*copiedUntil = c.Now().Add(2 * time.Second)
		}
	}
	glyph, glyphKey, tooltip := footerCopyIcon, "copy-icon", "复制回复"
	if c.Now().Before(*copiedUntil) {
		glyph, glyphKey, tooltip = footerCheckIcon, "copied-icon", "已复制"
		c.After(copiedUntil.Sub(c.Now()))
	}
	copy.Tooltip(tooltip)
	color := textHoverColor(c, copy, t.TextMuted)
	copy.Children(func() {
		inlineSymbol(c.Key(glyphKey), glyph, "回复", n.Font{Family: c.Theme().Font, Size: 11, Weight: 400}, 14, color).
			Label(tooltip).Transition(n.ElementTransition{Colors: true, Duration: motionAnimation(c, 100*time.Millisecond).Duration, Enter: &n.Motion{Opacity: 0}, Exit: &n.Motion{Opacity: 0}})
	})
	forking := boundary == nil && v.historyExit != nil && !v.historyExit.in.Restart && v.historyExit.in.SessionID == v.Model.SessionID &&
		v.historyExit.anchorKey == "turn-footer:"+turn.ID
	spinning := false
	if forking && v.historyExit.phase == historyDispatched {
		delay := v.historyExit.started.Add(350 * time.Millisecond).Sub(c.Now())
		spinning = delay <= 0
		if !spinning {
			c.After(delay)
		}
	}
	detail := v.Model.Details[v.Model.SessionID]
	fork := n.ButtonBase(c.Key("fork:"+turn.ID+before)).Size(messageFooterActionWidth, 24).Justify(n.Start)
	if boundary != nil {
		fork.Label("轮次中途无法分叉").Tooltip("只支持在轮次边界分叉").Disabled(true)
	} else {
		caps := v.Model.RunReadiness().Capabilities
		reason := detail.ForkTurnRestriction(turn, caps)
		tooltip := "从这里分叉"
		if reason != "" {
			tooltip = reason
		}
		fork.Label("从这里分叉").Tooltip(tooltip).
			Disabled(reason != "" || !v.historyReady(detail.Session) || !caps.Fork || v.historyBusy[v.Model.SessionID] || forking)
	}
	forkColor := textHoverColor(c, fork, t.TextMuted)
	fork.Children(func() {
		font := n.Font{Family: t.Font, Size: 11, Weight: 400}
		if spinning {
			serviceSpinner(c.Key("pending"), "回复", font, forkColor).Label("正在创建分叉")
		} else {
			inlineSymbol(c, footerForkIcon, "回复", font, 14, forkColor)
		}
	})
	if spinning {
		fork.Label("正在创建分叉").Tooltip("正在创建分叉")
	}
	if boundary == nil && fork.Clicked() {
		v.forkSession(v.Model.Details[v.Model.SessionID].Session, turn.ID)
	}
	ended, exact := "—", "结束时间未知"
	if endedAt != nil {
		local := endedAt.Local()
		ended = local.Format("15:04")
		exact = local.Format("2006-01-02 15:04:05")
	}
	metricText(ended).Label("结束时间：" + ended).Tooltip(exact)
	if boundary == nil && turn.Status != domain.ExecutionCompleted && turn.StopReason == "" {
		animation := motionAnimation(c, 160*time.Millisecond)
		n.Text(c, label).Label("回复状态：" + label).FontSize(11).FixedLineHeight(20).TextColor(t.TextMuted).ContentTransition(n.ContentTransition{Animation: &animation})
	}
	duration := "用时 —"
	if elapsed != nil {
		seconds := *elapsed / 1000
		duration = fmt.Sprintf("用时 %d分%d秒", seconds/60, seconds%60)
	}
	metricText(duration)
	if boundary == nil {
		v.turnUsageSummary(c, t, turn, turn.Status != domain.ExecutionInterrupted, true)
	}
}

func formatTurnUsageSummary(turn domain.Turn) string {
	return conversationui.TurnUsageSummary(turn)
}

func messageReplyText(items []domain.Item, turnID, before string) string {
	end := len(items)
	if before != "" {
		end = slices.IndexFunc(items, func(item domain.Item) bool { return item.ID == before })
		if end < 0 {
			return ""
		}
	}
	var parts []string
	for i := end - 1; i >= 0; i-- {
		item := items[i]
		if item.TurnID != turnID || item.WorkID != "" {
			continue
		}
		if acceptedReplyInput(item) {
			break
		}
		if item.Kind == "assistant" && item.Phase != "commentary" && strings.TrimSpace(item.Text) != "" && !domain.HistorySpacer(item) {
			parts = append(parts, item.Text)
		}
	}
	slices.Reverse(parts)
	return strings.Join(parts, "\n\n")
}

func count(value *int64) string {
	return conversationui.CompactTokenCount(value)
}
func (v *View) pendingCount(session string) int {
	count := 0
	for _, r := range v.Model.Details[session].Requests {
		if r.State.AwaitingResolution() {
			count++
		}
	}
	return count
}

const requestRadius = 8

func (v *View) respond(r domain.PendingRequest, answer domain.Answer) {
	if v.Controller == nil || !v.Model.Connected || r.State != "pending" {
		return
	}
	state := v.requestAction(r)
	if state.busy {
		return
	}
	state.busy, state.err, state.decision = true, "", answer.Decision
	if !v.do(app.Job{Method: "request.respond", Input: protocol.AnswerInput{SessionID: r.SessionID, Answer: answer}, Apply: func(m *app.Model, _ json.RawMessage, err error) {
		if err != nil {
			for _, current := range m.Details[r.SessionID].Requests {
				if current.ID == r.ID && current.Revision == r.Revision {
					if current.State == "pending" || current.Kind == "questions" && current.State == "submitting" {
						state.busy = false
						state.err = err.Error()
					}
					break
				}
			}
		}
	}}) {
		state.busy = false
	}
}
func (v *View) submit() { v.sendMessage(false) }
func (v *View) sendMessage(steer bool) {
	if phase := v.currentConnectionPhase(); phase != app.ConnectionIdle {
		return
	}
	if v.parent != nil && v.parent.Model.SecondarySessionID != v.Model.SessionID {
		return
	}
	if v.tryBtwCommand() {
		return
	}
	if v.tryContextCommand() {
		return
	}
	if a := v.contextAction(); a != nil && a.State.Active() {
		if !v.Model.Active() {
			return
		}
		steer = false
	}
	if v.Model.HasPendingInput() || v.homeSendPending() {
		return
	}
	if v.preparingAttachments(v.Model.DraftKey()) {
		return
	}
	if v.Model.ActiveQueueEdit(v.Model.SessionID).ID != "" {
		v.saveQueued()
		return
	}
	key, _ := v.gitQuery()
	if v.gitBlocksSend(key) {
		v.requestGit(true)
		if v.gitLoading(key) {
			v.feedbackGitWait = key
		}
		return
	}
	if v.Controller == nil {
		return
	}
	m := v.Model
	in, method, turn, err := m.BeginMessage(steer && !v.sessionStopInFlight(m.SessionID))
	if err != nil {
		m.Error = err.Error()
		return
	}
	v.dismissSubmissionFailure()
	if method != "session.submit" {
		v.submitActive(in, method, turn)
		return
	}
	v.submitNewTurn(in, n.Rect{})
}

func (v *View) canRetryMessage(sid string) bool {
	return v.Controller != nil && v.currentConnectionPhase() == app.ConnectionIdle &&
		(v.parent == nil || v.parent.Model.SecondarySessionID == sid) &&
		!v.homeSendPending() && v.Model.CanRetryMessage(sid)
}

func (v *View) retryComposerWarning(sid string, source n.Rect) {
	m := v.Model
	if m.SessionID != sid || !v.canRetryMessage(sid) {
		return
	}
	in, err := m.BeginRetryMessage(sid)
	if err != nil {
		m.Error = err.Error()
		return
	}
	v.dismissSubmissionFailure()
	v.submitNewTurn(in, source)
}

func (v *View) submitNewTurn(in domain.Submission, source n.Rect) {
	m := v.Model
	sent := v.beginPresentedSend(in, "")
	if source.W > 0 {
		sent.source = source
		sent.fromNotice = true
	}
	var prepare func() error
	if v.Saver != nil {
		state, _ := v.persistenceModel().EncodeState()
		v.Saver.Queue(state)
		v.lastQueued = state
		prepare = v.Saver.FlushLatest
	}
	if !v.do(app.Job{Prepare: prepare, Method: "session.submit", Input: in, Apply: func(m *app.Model, b json.RawMessage, err error) {
		if err != nil {
			v.presentedSendError(m, in, err)
			return
		}

		var op domain.Operation
		if err = json.Unmarshal(b, &op); err != nil || op.ID != in.OperationID {
			v.presentedSendError(m, in, errors.New("设备未确认本次发送"))
			return
		}
		m.Accepted(in, op)
		v.acceptHomeSend(m, op)
		if op.State == "rejected" || op.State == "indeterminate" {
			if v.sent == sent {
				v.sent = nil
			}
			return
		}
		if v.sent == sent {
			sent.session = op.SessionID
			if sent.origin == "" && op.SessionID != "" && v.homeSend == nil {
				v.sessionEntry = &sessionEntryMotion{session: op.SessionID, operation: in.OperationID, workspace: in.WorkspaceID, epoch: sent.epoch}
			}
		}
	}}) {
		if v.sent == sent {
			v.sent = nil
		}
		m.Reject(in, "操作繁忙，请重试")
	}
}
func (v *View) nextAttention() bool {
	if s, ok := v.attentionSession(); ok {
		v.navigateSession(s.ID, s.WorkspaceID)
		v.revealNavigationSession(s)
		v.Model.Collapsed[s.ID] = false
		v.devices = false
		return true
	}
	return false
}
func (v *View) do(job app.Job) bool {
	if v.parent != nil && v.parent.Model.SecondarySessionID != v.Model.SessionID {
		return false
	}
	if v.Controller == nil {
		return false
	}
	if job.ConnectionID == "" {
		job.ConnectionID = v.Model.ConnectionID()
	}
	job.ConnectionEpoch = v.Model.ConnectionEpoch
	if state := v.Model.DeviceStates[job.ConnectionID]; state != nil {
		job.ConnectionEpoch = state.ConnectionEpoch
	}
	if job.Apply != nil {
		apply := job.Apply
		source := v.feedbackSource()
		source.connection = job.ConnectionID
		switch in := job.Input.(type) {
		case domain.Submission:
			source.session, source.workspace = in.SessionID, in.WorkspaceID
		case domain.HistoryChange:
			source.session = in.SessionID
		case protocol.HistoryOperationQuery:
			source.session = in.SessionID
		case protocol.AnswerInput:
			source.session = in.SessionID
		}
		for _, s := range v.persistenceModel().Snapshot.Sessions {
			if s.ID == source.session {
				source.workspace = s.WorkspaceID
				break
			}
		}
		job.Apply = func(model *app.Model, body json.RawMessage, err error) {
			previous := model.Error
			if v.parent != nil {
				model.Error = ""
			}
			feedbackCount := len(model.Feedbacks)
			apply(model, body, err)
			message := model.Error
			late := source.session != model.SessionID || source.workspace != model.WorkspaceID
			if message != "" && message != app.ModelUnavailableMessage && (message != previous || v.parent != nil) {
				title := actionFailureTitle(job.Method)
				if len(model.Feedbacks) == feedbackCount && (!v.feedbackErrorCovered(model, source) || late) && (title != "" || !isFeedbackTimeout(message)) {
					model.ReportFeedback(app.Feedback{ConnectionID: source.connection, SessionID: source.session, WorkspaceID: source.workspace, Title: title, Details: message})
				}
				if source == v.feedbackSource() {
					v.feedbackObservedError = message
				}
			}
			if v.parent != nil && v.Model.SessionID == source.session {
				v.Model.Error = model.Error
			}
			if v.parent != nil || late {
				model.Error = previous
			}
		}
	}
	return v.Controller.Do(job)
}

func textBinding(bindings map[string]*editBinding, key, value string) *editBinding {
	b := bindings[key]
	if b == nil {
		b = &editBinding{Text: value, LastModel: value}
		bindings[key] = b
	} else if value != b.LastModel {
		b.Text = value
		b.LastModel = value
	}
	return b
}

func raised(t *n.Theme) n.Color {
	if t.Dark {
		return n.Hex("#2d2d2d")
	}
	return n.Hex("#ffffff")
}
func questionBodyHeight(c *n.Context) float32 { _, h := c.Size(); return min(240, h*.28) }
