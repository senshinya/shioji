// Package ui renders Shioji with MyGo's native components; no WebView is used.
package ui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/richtext"
	"shioji/internal/app"
	"shioji/internal/attachments"
	"shioji/internal/conversationui"
	"shioji/internal/conversationui/interactive"
	"shioji/internal/domain"
	"shioji/internal/perf"
	"shioji/internal/protocol"
	"shioji/internal/transport"
)

type editBinding struct {
	Text      string
	LastModel string
}

type View struct {
	interactiveMemory interactive.Memory
	pluginDevices                    map[string]*pluginDevice
	pluginResult                     *pluginPresentation
	sig                              *viewSignals
	postFn                           func(func())
	goalActions                      map[app.WorkKey]bool
	schedules                        *schedulePageState
	remoteUploadJobs                 map[string]*remoteUploadJob
	remoteUploadRemember             map[string]bool
	workerUpdateConfirm              *workerUpdateConfirmation
	interfaceZoomToast               bool
	imagePreviewScroll               func(n.ScrollEvent) bool
	globalSidebar                    *quickSidebar
	portForward                      *portForwardDraft
	devicePower                      map[string]*devicePowerUI
	artideckDevices                  map[string]*artideckDeviceState
	artideckStages                   map[artideckSessionScope]*artideckStageUI
	artideckRendererStage            *artideckStageUI
	artideckEngine                   *artideckEngineUI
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
	navigationScroll                                                                                                *n.ScrollState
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
	skillChoices                                                                                                    mentionSkillCache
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
	currentTranscriptRow                                                                                            n.ListRow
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
	footerDelegation                                                                                                map[string]*footerDelegationState
	frameTime                                                                                                       time.Time
	transientDisconnect                                                                                             map[string]*disconnectWait
	toolsAnimating                                                                                                  bool
	homeSend                                                                                                        *homeSendPresentation
	previousSends                                                                                                   []presentedSend
	asyncAnswers                                                                                                    conversationui.AsyncAnswers
	sent                                                                                                            *sentMessageMotion
	sessionEntry                                                                                                    *sessionEntryMotion
	composerHadFocus                                                                                                bool
	focusComposer                                                                                                   bool
	sessionLoadLoop                                                                                                 *n.FrameLoop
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
	settleSteerComposerHeight                                                                                       func()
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
	stateEncodeDeferred                                                                                             bool
	stateEncodeScheduled                                                                                            bool
	Model                                                                                                           *app.Model
	Controller                                                                                                      *app.Controller
	StatePath                                                                                                       string
	lists                                                                                                           map[string]*transcriptList
	navList                                                                                                         *n.ListElement[navRow, navigationKey]
	navReveals                                                                                                      *n.Signal[[]n.ListReveal]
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
	relayForm                                                                                                       *relayForm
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
	searchInput                                                                                                     *n.TextInputElement
	searchText, searchSent                                                                                          string
	searchCursor                                                                                                    string
	searchRequest                                                                                                   uint64
	searchPending, searchFailed                                                                                     int
	searchProblem                                                                                                   string
	searchResults                                                                                                   []domain.SearchResult
	searchList                                                                                                      *n.ListElement[domain.SearchResult, string]
	branchOpen                                                                                                      bool
	branchSearch                                                                                                    string
	branchList                                                                                                      *n.ListElement[string, string]
	branchCheckouts                                                                                                 map[string]*branchCheckout
	gitLoads                                                                                                        map[string]*gitLoadState
	resizingInspector                                                                                               bool
	resizingSidebar                                                                                                 bool
	currentSidebarWidth                                                                                             float32
	sidebarWidthGetter                                                                                              func() float32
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
	v := &View{
		sig:                 newViewSignals(),
		historyForked:       map[string]bool{},
		historyChecked:      map[string]string{},
		historyBusy:         map[string]bool{},
		historyInFlight:     map[string]bool{},
		draftBindings:       map[string]*editBinding{},
		answerBindings:      map[string]*editBinding{},
		customBindings:      map[string]*editBinding{},
		Model:               model,
		Controller:          controller,
		StatePath:           path,
		lists:               map[string]*transcriptList{},
		collapsedWorkspaces: map[string]bool{},
		collapsedGroups:     map[string]bool{},
		md:                  markdown.Options{ShareSelection: true, WrapCode: true},
	}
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
	if v.Saver == nil {
		return
	}
	v.stateEncodeScheduled = false
	v.lastQueueEncode = time.Now()
	data, err := v.Model.EncodeState()
	if err != nil {
		return
	}
	sameData := len(data) == len(v.lastQueued) && (len(data) == 0 || &data[0] == &v.lastQueued[0])
	if !sameData && !bytes.Equal(data, v.lastQueued) {
		v.Saver.QueueEncoded(data)
		v.lastQueued = data
	}
}

func (v *View) queueStateFrame() {
	if v.Saver != nil && v.Saver.Debounce() > 0 {
		if v.toolsAnimating || len(v.toolMotions) > 0 {
			// Defer JSON state encoding until the short disclosure animation
			// finishes so click/animation frames stay free of serialization stalls.
			v.stateEncodeDeferred = true
			return
		}
		if !v.lastQueueEncode.IsZero() {
			const minInterval = 200 * time.Millisecond
			if elapsed := time.Since(v.lastQueueEncode); elapsed < minInterval {
				if !v.stateEncodeScheduled {
					c := v.uiContext()
					if c == nil {
						c = n.TryCurrent()
					}
					if c != nil {
						v.stateEncodeScheduled = true
						c.After(minInterval-elapsed, func() {
							v.stateEncodeScheduled = false
							v.queueState()
						})
					}
				}
				return
			}
		}
	}
	v.stateEncodeDeferred = false
	v.queueState()
}

func (v *View) syncStateWriterResult() {
	if v.Saver == nil {
		return
	}
	saved, err := v.Saver.Result()
	v.lastState = saved
	if !v.syncNavigationSave(saved, err) && err != nil {
		v.Model.Error = "无法保存草稿：" + err.Error()
		v.draftSaveError = err.Error()
	}
	if err == nil {
		v.draftSaveError = ""
	}
}

func (v *View) watchStateWriter() {
	if v.Saver == nil {
		return
	}
	v.syncStateWriterResult()
	v.Saver.SetInvalidate(func() {
		v.post(func() {
			v.syncStateWriterResult()
			v.Sync()
			v.syncSettings()
		})
	})
}

func svg(path string) *n.SVG {
	return n.MustParseSVG([]byte(`<svg viewBox="0 0 20 20" xmlns="http://www.w3.org/2000/svg"><path d="` + path + `" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"/></svg>`))
}

func dotIcon(path string) *n.SVG {
	return n.MustParseSVG([]byte(`<svg viewBox="0 0 20 20" xmlns="http://www.w3.org/2000/svg"><path d="` + path + `" fill="none" stroke="currentColor" stroke-width="2.1" stroke-linecap="round"/></svg>`))
}

var editIcon = svg("M11.5 5.5l3 3M5 12l-1 4 4-1 8.5-8.5-3-3L5 12z")
var plus = svg("M10 4v12M4 10h12")
var chevron = svg("M6 8l4 4 4-4")
var foldedChevron = svg("M8 6l4 4-4 4")
var monitor = svg("M3 3h14v10H3zM7 17h6M10 13v4")

var check = svg("M3 10l4.5 4.5L17 5")
var arrow = n.MustParseSVG([]byte(`<svg viewBox="0 0 24 24" xmlns="http://www.w3.org/2000/svg"><path d="M12 22V4M4 12l8-8 8 8" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg>`))
var stop = n.MustParseSVG([]byte(`<svg viewBox="0 0 24 24" xmlns="http://www.w3.org/2000/svg"><rect x="6" y="5" width="12" height="14" rx="2" fill="currentColor"/></svg>`))

const terminalIconPath = "M4 5.5l4 4-4 4M11 13.5h5"

var terminalIcon = svg(terminalIconPath)

const questionIconPath = "M17.5 13.3h-10l-5 4.2v-15h15z"

var questionIcon = svg(questionIconPath)

// Native thumb: 6 px, 2 px wider while dragged, and 3 px from the edge.
const conversationScrollbarGutter = 11

// reconcileShellState synchronizes non-streaming view/model lifecycle hooks when
// navigation, devices, sessions, or overlays change.
func (v *View) reconcileShellState(c *n.Context) {
	m := v.Model
	if v.Controller != nil {
		if items, ready := v.Controller.ForwardSnapshot(); ready {
			m.PortForwards = items
		}
	}
	v.frameTime = c.Now()
	v.reduceMotion = n.Untrack(c.Preferences).ReduceMotion
	v.currentPresentationConnected()
	v.collectBindings()
	if v.secondary != nil {
		v.secondary.collectBindings()
	}
	if v.devices || v.workspaceEditor != nil || m.SessionID == "" {
		v.sessionLoad = nil
	}
	if p := v.historyPage; p != nil && (p.session != m.SessionID || p.epoch != m.ConnectionEpoch || v.devices) {
		v.cancelPagedHistory()
	}
	v.syncDeviceConnectionSave()
	v.syncWorkspaceCreation()
	m.RefreshDevices()
	v.syncSessionStops()
	m.SyncHistoryEdits()
	v.syncHistoryExit()
	if pane := v.secondary; pane != nil {
		pane.reduceMotion = v.reduceMotion
		pane.syncHistoryExit()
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
			state.ScrollToEnd()
		}
		m.FoldToolHistory[m.SessionID] = true
		if v.Controller != nil {
			v.Controller.SelectDevice(m.ConnectionID(), m.SessionID)
		}
	}

	v.flushDiffCommentInsertions()
	v.syncTailnet()
	v.syncDeviceProfile()
	v.syncAgentSignIns()
	v.syncToolServiceAuthorizations()
	v.syncWorkerMigrations()
	v.syncServicePreparation()
	v.syncLocalTerminal()
	if v.fileLink != nil && !v.fileLinkCurrent(v.fileLink) {
		v.cancelFileLink()
	}
	if !m.FirstRun {
		v.syncConversationFeedback()
		v.syncTitleRegenFeedback()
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
	if m.SessionID != "" && !v.devices {
		v.syncReplyStreams(m.Details[m.SessionID])
	}
	v.syncNavHistory()
	if v.devices || v.schedulePageOpen() || v.archive != nil && v.archive.open || v.workspaceEditor != nil || v.skillReturn != nil {
		v.closeConversationFindFor(m.SessionID)
		if v.secondary != nil {
			v.secondary.closeConversationFindFor(v.secondary.Model.SessionID)
		}
	}
	v.updateVisibleSessions()

	// Reactive lifecycle watchers (never run on streaming prose deltas!)
	sig := v.signals()
	n.Watch(func() [4]string {
		return [4]string{sig.activeSessionID.Get(), sig.activeDeviceID.Get(), sig.route.Get(), sig.secondarySessionID.Get()}
	}, func(_, _ [4]string) {
		v.frameTime = c.Now()
		v.reduceMotion = c.Preferences().ReduceMotion || m.Preferences.ReduceMotion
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
			v.bump(v.transcriptRev(m.SessionID))
		}
		menuContext := fmt.Sprintf("%s/%s/%t", m.DraftKey(), m.WorkspaceID, v.devices)
		if menuContext != v.menuContext {
			clear(v.menuOpen)
			for _, ms := range sig.menuOpenSigs {
				ms.Set(false)
			}
			v.menuContext = menuContext
		}
		v.prepareSecondary()
		if v.archive == nil || !v.archive.open {
			v.requestGit(false)
		}
		v.syncNavHistory()
		if v.devices || v.schedulePageOpen() || v.archive != nil && v.archive.open || v.workspaceEditor != nil || v.skillReturn != nil {
			v.closeConversationFindFor(m.SessionID)
			if v.secondary != nil {
				v.secondary.closeConversationFindFor(v.secondary.Model.SessionID)
			}
		}
		v.updateVisibleSessions()
	})
	n.Watch(func() [4]uint64 {
		return [4]uint64{sig.devicesRev.Get(), sig.tailnetRev.Get(), sig.welcomeRev.Get(), sig.toolsRev.Get()}
	}, func(_, _ [4]uint64) {
		v.frameTime = c.Now()
		v.syncTailnet()
		v.syncDeviceProfile()
		v.syncAgentSignIns()
		v.syncToolServiceAuthorizations()
		v.syncWorkerMigrations()
		v.syncServicePreparation()
		v.syncLocalTerminal()
	})
	n.Watch(func() [5]uint64 {
		sid := sig.activeSessionID.Get()
		return [5]uint64{v.transcriptRev(sid).Get(), sig.queueRev.Get(), sig.bannerRev.Get(), sig.feedbackRev.Get(), sig.overlayRev.Get()}
	}, func(_, _ [5]uint64) {
		v.frameTime = c.Now()
		v.syncSessionStops()
		m.SyncHistoryEdits()
		v.syncHistoryExit()
		if pane := v.secondary; pane != nil {
			pane.reduceMotion = v.reduceMotion
			pane.syncHistoryExit()
		}
		v.syncHistoryActions()
		v.syncQueuedMotions()
		v.syncHomeSend()
		v.syncSendMotion()
		v.syncSessionEntry()
		v.flushDiffCommentInsertions()
		if v.fileLink != nil && !v.fileLinkCurrent(v.fileLink) {
			v.cancelFileLink()
		}
		if !m.FirstRun {
			v.syncConversationFeedback()
			v.syncTitleRegenFeedback()
		}
		if m.SessionID != "" && !v.devices {
			v.syncReplyStreams(m.Details[m.SessionID])
		}
	})
	v.pruneHistoryCaches()
	v.syncInlineAttachmentUploads()
	v.applyPendingSideChatForkPrefill()
	v.syncQuickSidebarSignals()
	if v.Saver != nil {
		v.queueStateFrame()
	}
}

// View mounts the retained-mode MyGo 1.0 application shell ONCE.
// Subsequent state changes propagate selectively through View.signals() without
// rebuilding the window or interrupting streaming prose.
func (v *View) View() {
	c := n.Current()
	m := v.Model
	sig := v.signals()

	v.capturePost()
	m.Preferences = m.Preferences.Normalized()
	v.frameTime = c.Now()
	v.viewportWidth = c.Size().Peek().Width
	v.reduceMotion = n.Untrack(c.Preferences).ReduceMotion || m.Preferences.ReduceMotion

	if v.Controller != nil && v.nativeWindow == nil {
		v.Controller.SetInvalidate(func() {
			v.post(func() {
				v.pumpUpdates()
			})
		})
	}
	if v.Saver != nil {
		v.watchStateWriter()
	}

	// Seed initial state and reactive signals before mounting the shell.
	v.pumpUpdates()
	v.reconcileShellState(c)
	v.Sync()
	v.syncInterfaceZoom()

	// Appearance watch: applies theme, motion preference, and markdown options
	// whenever appearance preferences or system reduce-motion change.
	// Uses n.Watch so apply runs untracked (applyAppearance reads c.Theme() and
	// calls c.SetTheme(&t), which would infinitely re-wake an n.Effect).
	type appearanceKey struct {
		app    appearanceSnap
		reduce bool
	}
	n.Watch(func() appearanceKey {
		return appearanceKey{
			app:    sig.appearanceSig.Get(),
			reduce: c.Preferences().ReduceMotion,
		}
	}, func(next, _ appearanceKey) {
		prefs := m.Preferences.Normalized()
		v.reduceMotion = next.reduce || prefs.ReduceMotion
		v.applyAppearance(prefs)
		v.md.Theme = replyTheme(prefs)
		v.bindMarkdownLinks(&v.md)
	})

	// Track window size for layout calculations & notifications without rebuilding the tree.
	size := c.Size()
	n.Watch(size.Get, func(sz, _ n.Size) {
		v.viewportWidth = sz.Width
	})

	// Reconcile non-streaming shell lifecycle when structural signals change.
	type shellReconcileKey struct {
		route              string
		activeSessionID    string
		secondarySessionID string
		activeWorkspaceID  string
		activeDeviceID     string
		devicesRev         uint64
		tailnetRev         uint64
		archivesRev        uint64
		schedulesRev       uint64
		workspaceEditorRev uint64
		composerRev        uint64
		queueRev           uint64
		overlayRev         uint64
		feedbackRev        uint64
	}
	n.Watch(func() shellReconcileKey {
		return shellReconcileKey{
			route:              sig.route.Get(),
			activeSessionID:    sig.activeSessionID.Get(),
			secondarySessionID: sig.secondarySessionID.Get(),
			activeWorkspaceID:  sig.activeWorkspaceID.Get(),
			activeDeviceID:     sig.activeDeviceID.Get(),
			devicesRev:         sig.devicesRev.Get(),
			tailnetRev:         sig.tailnetRev.Get(),
			archivesRev:        sig.archivesRev.Get(),
			schedulesRev:       sig.schedulesRev.Get(),
			workspaceEditorRev: sig.workspaceEditorRev.Get(),
			composerRev:        sig.composerRev.Get(),
			queueRev:           sig.queueRev.Get(),
			overlayRev:         sig.overlayRev.Get(),
			feedbackRev:        sig.feedbackRev.Get(),
		}
	}, func(_, _ shellReconcileKey) {
		v.reconcileShellState(c)
	})

	// Global keyboard shortcuts registered ONCE on mount.
	n.Shortcut(n.Cmd, n.KeyK, func() {
		if !m.FirstRun {
			v.toggleSearch()
		}
	})
	n.Shortcut(n.Cmd, n.KeyF, func() {
		if !m.FirstRun {
			v.focusedView().openConversationFind()
			v.Sync()
		}
	})
	n.Shortcut(n.Cmd, n.KeyG, func() {
		if !m.FirstRun {
			if pane := v.focusedView(); pane.findState().mode == findLocal {
				pane.stepConversationFind(1)
				v.Sync()
			}
		}
	})
	n.Shortcut(n.Cmd|n.Shift, n.KeyG, func() {
		if !m.FirstRun {
			if pane := v.focusedView(); pane.findState().mode == findLocal {
				pane.stepConversationFind(-1)
				v.Sync()
			}
		}
	})
	n.Shortcut(n.Cmd, n.KeyN, func() {
		if !m.FirstRun {
			v.home()
			v.Sync()
		}
	})
	n.Shortcut(n.Cmd, n.KeyBackslash, func() {
		if !m.FirstRun {
			v.toggleSidebarCollapsed()
		}
	})
	n.Shortcut(n.Cmd, n.KeyBracketLeft, func() {
		if !m.FirstRun {
			v.navigateHistory(-1)
		}
	})
	n.Shortcut(n.Cmd, n.KeyBracketRight, func() {
		if !m.FirstRun {
			v.navigateHistory(1)
		}
	})
	n.Shortcut(n.Cmd, n.KeyComma, func() {
		if !m.FirstRun && v.OpenSettings != nil {
			v.OpenSettings()
		}
	})
	n.Shortcut(n.Cmd|n.Shift, n.KeyJ, func() {
		if !m.FirstRun {
			if !v.nextAttention() {
				v.reportFeedback(app.Feedback{ID: "attention-empty", Title: "无待处理会话", Kind: app.FeedbackInformation, Ephemeral: true})
			}
			v.Sync()
		}
	})
	n.Shortcut(n.Cmd|n.Shift, n.KeyH, func() {
		if !m.FirstRun {
			if v.archive != nil && v.archive.open {
				v.closeArchive()
			} else if v.previousSession != "" {
				v.navigateSession(v.previousSession, v.previousWorkspace)
			}
			v.Sync()
		}
	})
	n.Shortcut(n.Cmd, n.KeyZ, func() {
		if !m.FirstRun && v.splitRoot().undoToast != nil && !v.splitRoot().undoToast.busy {
			v.triggerUndoToast()
		}
	})

	// Root window layout mounted ONCE.
	n.DynamicOn(func() bool {
		sig.welcomeRev.Get()
		return m.FirstRun
	}, func(firstRun bool) {
		if firstRun {
			n.Column().Key("welcome-root").Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Palette.Background)).Children(func() {
				n.DynamicOn(c.Theme, func(th *n.Theme) {
					v.welcomeView(th)
				})
			})
			n.DynamicOn(c.Theme, func(th *n.Theme) {
				v.directoryDialog(th)
				v.devicePathFeedback(th)
			})
			return
		}

		// Main shell container mounted ONCE.
		enterAttrs := []style.Attr{
			style.Width(style.Fill),
			style.Height(style.Fill),
			style.Background(style.Palette.Background),
		}
		if f := v.welcome; f != nil && f.step == welcomeDone {
			dist := size.Peek().Width
			if n.Untrack(c.Preferences).ReduceMotion {
				dist = 0
			}
			if dist > 0 {
				enterAttrs = append(enterAttrs,
					style.Enter(style.X(dist)),
					n.Animate(&n.Transition{Animation: n.Animation{Duration: 260 * time.Millisecond, Ease: n.EaseOut}, Pose: true}),
				)
			}
			c.After(260*time.Millisecond, func() {
				if v.welcome == f {
					v.welcome = nil
				}
			})
		}

		main := n.Row().Key("main-view").Style(enterAttrs...)
		main.Children(func() {
			n.DynamicOn(func() bool {
				sig.route.Get()
				sig.skillsRev.Get()
				return v.devices && v.skillReturn == nil
			}, func(showDevices bool) {
				if showDevices {
					v.deviceView(n.Untrack(c.Theme))
					return
				}

				// Sidebar width signal & animation: live drag jumps immediately,
				// collapse/expand glides smoothly with sidebarCollapseDuration.
				dragWidthSig := n.NewSignal(m.SidebarWidth)
				resizingSig := n.NewSignal(false)
				targetSidebarW := func() float32 {
					sig.sidebarOpen.Get()
					dragWidthSig.Get()
					return v.resolvedSidebarWidth(size.Get().Width)
				}
				sidebarWidthAnim := n.AnimateTo(targetSidebarW, motionAnimation(sidebarCollapseDuration))
				n.Watch(dragWidthSig.Get, func(_, _ float32) {
					if resizingSig.Peek() {
						sidebarWidthAnim.Jump(n.Untrack(targetSidebarW))
					}
				})
				sidebarWidthFn := func() float32 {
					if resizingSig.Get() {
						return targetSidebarW()
					}
					return sidebarWidthAnim.Get()
				}
				v.sidebarWidthGetter = sidebarWidthFn
				n.Effect(func() {
					v.currentSidebarWidth = sidebarWidthFn()
				})

				// 1. Mount Sidebar ONCE
				v.sidebar(n.Untrack(c.Theme), sidebarWidthFn, dragWidthSig, resizingSig)

				// 2. Main content + inspector area
				mainRouteFn := func() string {
					sig.route.Get()
					sig.skillsRev.Get()
					sig.schedulesRev.Get()
					sig.archivesRev.Get()
					sig.workspaceEditorRev.Get()
					sig.activeSessionID.Get()
					if v.schedulePageOpen() {
						return "schedules"
					}
					if v.archive != nil && v.archive.open {
						return "archives"
					}
					if v.workspaceEditor != nil || v.skillReturn != nil {
						return "workspace-editor"
					}
					if m.SessionID == "" && v.homeSend == nil {
						return "home"
					}
					return "session"
				}

				n.DynamicOn(mainRouteFn, func(route string) {
					switch route {
					case "schedules":
						n.DynamicOn(c.Theme, func(th *n.Theme) {
							v.schedulePage(th)
						})
					case "archives":
						n.DynamicOn(c.Theme, func(th *n.Theme) {
							v.archivePage(th)
						})
					case "workspace-editor":
						n.Column().Key("conversation-pane").Style(style.Height(style.Fill), style.MinWidth(0), style.Grow(1), style.Overflow(style.Clip)).Children(func() {
							configurationTabPanel(func() (string, int) {
								sig.skillsRev.Get()
								sig.route.Get()
								if v.devices && v.skillReturn != nil {
									return "device-skills", 1
								}
								return "workspace", 0
							}, configurationPanelFill, func(page string) {
								if page == "device-skills" && v.skillReturn != nil {
									n.Dynamic(func() {
										sig.skillsRev.Get()
										if r := v.skillReturn; r != nil {
											v.skillDeviceManagementPage(c.Theme(), r)
										}
									})
								} else {
									v.toolbar(n.Untrack(c.Theme), func() bool { return false })
									v.workspaceSettingsView(n.Untrack(c.Theme))
								}
							}, false)
						})
					case "home":
						n.Column().Key("conversation-pane").Style(style.Height(style.Fill), style.MinWidth(0), style.Grow(1), style.Overflow(style.Clip)).Children(func() {
							v.toolbar(n.Untrack(c.Theme), func() bool { return false })
							v.homeView(n.Untrack(c.Theme))
						})
					default:
						// "session": mount conversation panes + inspector column independently!
						v.sessionShell(n.Untrack(c.Theme), sidebarWidthFn)
					}
				})

				// 3. Stationary top-left sidebar toggle + back/forward controls mounted ONCE
				v.sidebarFixedControls(n.Untrack(c.Theme))
			})
		})

		// Global overlays & dialogs mounted ONCE outside main content!
		v.undoToastOverlay(nil)
		n.DynamicOn(c.Theme, func(th *n.Theme) {
			v.deviceDialogs(th)
			v.managementDialogs(th)
			v.archiveDialogs(th)
			v.portForwardDialog(th)
			v.fileLinkDialog(th)
			v.attachmentDialog(th)
			v.imageMarkupDialog(th)
			v.sessionMigrationDialog(th)
			v.pluginPanel(th)
			v.directoryDialog(th)
			v.conversationImportDialog(th)
			v.devicePathFeedback(th)
			v.conversationMessageOverlay(th)
		})
	})
}

func (v *View) sessionShell(t *n.Theme, sidebarWidthFn func() float32) {
	c := n.Current()
	m := v.Model
	sig := v.signals()
	size := c.Size()

	canInspectFn := func() bool {
		sig.activeSessionID.Get()
		sig.secondarySessionID.Get()
		sig.focusSecondary.Get()
		sig.route.Get()
		owner := v.focusedView()
		return owner.Model.SessionID != "" && !v.devices && v.workspaceEditor == nil && v.skillReturn == nil && (!m.FocusSecondary || m.SecondarySessionID == owner.Model.SessionID)
	}
	inspectorOpenFn := func() bool {
		sig.inspectorOpen.Get()
		sig.inspectorRev.Get()
		if !canInspectFn() {
			v.resizingInspector = false
			return false
		}
		owner := v.focusedView()
		open := m.Inspectors[owner.Model.SessionID]
		if !open {
			v.resizingInspector = false
		}
		return open
	}
	availableFn := func() float32 {
		return max(0, size.Get().Width-sidebarWidthFn())
	}
	limitInlineFn := func() (limit float32, inline bool) {
		avail := availableFn()
		limit = avail - inspectorMinConversationWidth
		inline = limit >= inspectorMinWidth
		if !inline {
			limit = avail - 16
		}
		return limit, inline
	}
	type inspectorOwner struct {
		sid       string
		secondary bool
	}
	inspectorOwnerKeyFn := func() inspectorOwner {
		if sig.focusSecondary.Get() {
			return inspectorOwner{sid: sig.secondarySessionID.Get(), secondary: true}
		}
		return inspectorOwner{sid: sig.activeSessionID.Get()}
	}

	targetPanelWFn := func() float32 {
		sig.inspectorRev.Get()
		sig.artideckRev.Get()
		avail := availableFn()
		limit, _ := limitInlineFn()
		owner := v.focusedView()
		id := inspectorOwnerKeyFn().sid
		stageOpen := owner.artideckStageOpen(id)
		stageMinW := artideckStageMinWidth(avail, limit)
		basePanelW := m.InspectorWidth
		if basePanelW <= 0 {
			basePanelW = 340
		}
		if stageOpen {
			if v.inspectorWide {
				return avail
			}
			stageW := basePanelW
			if st := owner.artideckStageFor(id); st.stageWidth > 0 {
				stageW = st.stageWidth
			}
			return min(max(stageW, stageMinW), limit)
		}
		w := min(max(basePanelW, inspectorMinWidth), min(limit, inspectorMaxWidth))
		if v.inspectorWide {
			wideCap := min(limit, inspectorMaxWidth)
			w = min(max(w+180, 560), wideCap)
		}
		return w
	}

	panelWidthAnim := n.AnimateTo(targetPanelWFn, motionAnimation(220*time.Millisecond))
	panelWidthFn := func() float32 {
		if v.resizingInspector {
			w := targetPanelWFn()
			panelWidthAnim.Jump(w)
			return w
		}
		return panelWidthAnim.Get()
	}

	openProgressAnim := n.AnimateTo(func() float32 {
		if inspectorOpenFn() {
			return 1
		}
		return 0
	}, motionAnimation(inspectorMorphDuration))
	n.Watch(inspectorOpenFn, func(open, _ bool) {
		// Reveal at the new tab's width. Interpolating from the previous
		// tab's width at the same time can push the column past its target.
		if open && openProgressAnim.Get() == 0 {
			panelWidthAnim.Jump(targetPanelWFn())
		}
	})
	n.Watch(canInspectFn, func(can, _ bool) {
		if !can {
			openProgressAnim.Jump(0)
		}
	})

	animatedColumnWFn := func() float32 {
		_, inline := limitInlineFn()
		if !inline {
			return 0
		}
		return panelWidthFn() * openProgressAnim.Get()
	}
	conversationWidthFn := func() float32 {
		return max(0, availableFn()-animatedColumnWFn())
	}

	// Conversation pane (isolated from inspector rebuilds!)
	n.Show(func() bool {
		_, inline := limitInlineFn()
		return !inline || conversationWidthFn() >= 1
	}, func() {
		conversation := n.Column().Key("conversation-pane").Style(
			style.Height(style.Fill),
			style.MinWidth(0),
			style.Overflow(style.Clip),
			style.Dynamic(func() style.Attr {
				_, inline := limitInlineFn()
				colW := animatedColumnWFn()
				if inline && colW > 1 {
					return style.Of(style.Width(conversationWidthFn()), style.Shrink(0))
				}
				return style.Grow(1)
			}),
		)
		conversation.Children(func() {
			v.parallelConversation(t, conversationWidthFn)
			n.Show(canInspectFn, func() {
				n.DynamicOn(inspectorOwnerKeyFn, func(_ inspectorOwner) {
					owner := v.focusedView()
					owner.floatingInspectorRail(openProgressAnim.Get, panelWidthFn, conversationWidthFn)
				})
			})
		})
	})

	// Inspector column & overlay (isolated from transcript streaming!)
	limitOnlyFn := func() float32 {
		limit, _ := limitInlineFn()
		return limit
	}
	n.Show(canInspectFn, func() {
		n.Show(func() bool {
			_, inline := limitInlineFn()
			return inline && animatedColumnWFn() > 1
		}, func() {
			n.Column().Key("review-column").Style(
				style.Width(func() style.Length { return style.Px(animatedColumnWFn()) }),
				style.Height(style.Fill),
				style.NoShrink(true),
				style.Overflow(style.Clip),
			).Children(func() {
				n.DynamicOn(inspectorOwnerKeyFn, func(_ inspectorOwner) {
					owner := v.focusedView()
					owner.unifiedInspector(n.Untrack(c.Theme), false, panelWidthFn, limitOnlyFn, availableFn, openProgressAnim.Get)
					if owner != v {
						n.Watch(func() uint64 { return sig.inspectorRev.Get() }, func(_, _ uint64) {
							m.InspectorWidth = owner.Model.InspectorWidth
							m.InspectorLayout = owner.Model.InspectorLayout
							m.InspectorSplitHeight = owner.Model.InspectorSplitHeight
						})
					}
				})
			})
		})

		n.Show(func() bool {
			_, inline := limitInlineFn()
			return !inline && inspectorOpenFn()
		}, func() {
			n.DynamicOn(inspectorOwnerKeyFn, func(_ inspectorOwner) {
				owner := v.focusedView()
				owner.unifiedInspector(n.Untrack(c.Theme), true, panelWidthFn, limitOnlyFn, availableFn, func() float32 { return 1 })
			})
		})

		n.Show(func() bool {
			_, inline := limitInlineFn()
			p := openProgressAnim.Get()
			return inline && p > 0 && p < 1
		}, func() {
			n.DynamicOn(inspectorOwnerKeyFn, func(_ inspectorOwner) {
				owner := v.focusedView()
				owner.inspectorMorphOverlay(n.Untrack(c.Theme), openProgressAnim.Get, func() float32 { return size.Get().Width }, panelWidthFn)
			})
		})
	})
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
	v.signals().branchOpen.Set(false)
	v.signals().searchOpen.Set(false)
	v.Sync()
}

func iconButton(icon *n.SVG, label string) n.Element {
	return control().Style(
		style.Width(toolbarActionSize),
		style.Height(toolbarActionSize),
		style.Radius(6),
		style.TextColor(style.Palette.TextMuted),
	).Label(label).Tooltip(label).Children(func() {
		n.Icon(icon).Style(style.Width(toolbarIconSize), style.Height(toolbarIconSize))
	})
}

func ghost[V n.StringValue](label V, radius ...float32) n.Element {
	c := n.Current()
	r := n.Untrack(c.Theme).Radius
	if len(radius) > 0 {
		r = radius[0]
	}
	return controlFeedback(n.Button(label).Style(style.Radius(r)), r).Style(
		style.FontWeight(400),
		style.Justify(style.Start),
		style.Background(style.Transparent),
		style.BorderWidth(0),
		style.BorderColor(style.Transparent),
		style.Height(28),
	)
}

func (v *View) toolbar(t *n.Theme, switchPane func() bool) {
	c := n.Current()
	sig := v.signals()
	size := c.Size()
	m := v.Model

	if v.workspaceEditor != nil && !v.devices {
		n.Dynamic(func() {
			sig.workspaceEditorRev.Get()
			v.workspaceSettingsHeader(c.Theme())
		})
		return
	}

	leftInsetFn := func() float32 {
		sig.sidebarOpen.Get()
		sig.sidebarRev.Get()
		leftInset := float32(24)
		if v.parent == nil {
			viewportW := size.Get().Width
			_, _, fixedRight := v.sidebarFixedControlsMetrics(viewportW)
			root := v.splitRoot()
			sidebarW := root.currentSidebarWidth
			if root.sidebarWidthGetter != nil {
				sidebarW = root.sidebarWidthGetter()
			}
			// Keep conversation toolbar content clear of the stationary top-left
			// sidebar toggle + back/forward controls throughout collapse and expand.
			if clear := fixedRight + 12 - sidebarW; clear > leftInset {
				leftInset = clear
			}
		}
		return leftInset
	}

	targetRightInsetFn := func() float32 {
		sig.activeSessionID.Get()
		sig.inspectorOpen.Get()
		sig.inspectorRev.Get()
		if m.SessionID != "" && !v.devices {
			// Controls stop before the native scrollbar's independent gutter, and
			// leave room for the collapsed top-right floating capsule rail.
			if !m.Inspectors[m.SessionID] && !m.InspectorRailHidden && v.parent == nil {
				return floatingRailClearance - conversationScrollbarGutter
			}
			return 18 - conversationScrollbarGutter
		}
		return 24
	}
	rightInsetAnim := n.AnimateTo(targetRightInsetFn, motionAnimation(inspectorMorphDuration))

	bar := n.Row().Key("session-toolbar").Style(
		style.Height(mainToolbarHeight),
		style.Width(style.Fill),
		style.Gap(6),
		style.Align(style.Center),
		style.Dynamic(func() style.Attr {
			return style.Padding(style.Pad(mainWindowTopInset, rightInsetAnim.Get(), mainToolbarBottomInset, leftInsetFn()))
		}),
	).DragWindow().Label("会话工具栏")

	bar.Children(func() {
		n.DynamicOn(func() bool {
			sig.route.Get()
			sig.devicesRev.Get()
			return v.devices
		}, func(isDevices bool) {
			th := n.Untrack(c.Theme)
			if t != nil {
				th = t
			}
			if isDevices {
				n.Text("设备").Style(style.FontSize(13), style.Grow(1))
				add := iconButton(plus, "添加设备")
				v.choiceMenu(th, "add-device", add, []menuChoice{
					{id: "ssh", name: "通过 SSH", icon: commandTerminalIcon, choose: func() { v.dismissDeviceSetup(); v.sshCheck = v.sshCheck.show(); v.Sync() }},
					{id: "tailnet", name: "通过 Tailnet", icon: tailscaleMark, disabled: true},
				})
				return
			}
			n.Dynamic(func() {
				sig.headerRev.Get()
				sig.activeSessionID.Get()
				sig.activeWorkspaceID.Get()
				sig.schedulesRev.Get()
				sig.archivesRev.Get()
				th := n.Untrack(c.Theme)
				if t != nil {
					th = t
				}
				titleAnimation := motionAnimation(160 * time.Millisecond)

				if schedules := v.splitRoot().schedules; schedules != nil && schedules.session != "" && schedules.session == m.SessionID {
					iconButton(conversationBackIcon, "返回定时任务").OnClick(func() {
						v.splitRoot().openSchedulePage()
						v.Sync()
					})
				}
				if a := v.splitRoot().archive; a != nil && a.viewing == m.SessionID && m.SessionID != "" {
					iconButton(conversationBackIcon, "返回已归档").OnClick(func() {
						v.openArchive()
						v.Sync()
					})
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
				parentID, parentTitle, parentDot, parentRunning, isDelegated := v.delegatedParentInfo(th, currentSess)
				if isDelegated {
					iconButton(conversationBackIcon, "返回父会话："+parentTitle).OnClick(func() {
						if parentID != "" {
							v.Model.SessionID = parentID
							v.Sync()
						}
					})
				}
				if m.SessionID != "" {
					sid := m.SessionID
					initP := v.sessionEntryProgress(sid, true)
					entryProg := n.NewSignal(initP)
					if initP < 1 {
						n.OnFrame(func(f n.Frame) bool {
							v.frameTime = f.Now
							p := v.sessionEntryProgress(sid, true)
							entryProg.Set(p)
							return p < 1
						})
					}
					heading := n.Row().Key("session-heading:" + sid).Style(
						style.Grow(1), style.MinWidth(0), style.Overflow(style.Clip), style.Gap(4), style.Align(style.Center),
						style.Opacity(entryProg.Get),
						style.Y(func() float32 { return 4 * (1 - entryProg.Get()) }),
					).Label("会话名称")
					heading.Children(func() {
						if currentSess.ID != "" {
							v.toolbarWorkspace(th)
							n.Text("/").Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted.Alpha(.5)), style.Margin(0, 2, 0, 2), style.NoShrink(true))
							if isDelegated {
								crumbFont := n.Font{Family: th.Font, Size: 13}
								crumb := control(6).Style(style.Height(26), style.Padding(0, 6, 0, 6), style.Shrink(1), style.MinWidth(0)).Label("返回父会话：" + parentTitle)
								crumb.Children(func() {
									n.Row().Style(style.Gap(6), style.Align(style.Center), style.MinWidth(0)).Children(func() {
										statusDot(parentTitle, crumbFont, parentDot, parentRunning)
										n.Text(parentTitle).Style(style.SingleLine(true), style.Ellipsis("…"), style.MaxWidth(180), style.FontSize(13), style.TextColor(style.Palette.TextMuted)).TooltipTruncated()
									})
								})
								crumb.OnClick(func() {
									if parentID != "" {
										v.Model.SessionID = parentID
										v.Sync()
									}
								})
								inlineSymbol(chevron, currentSess.Title, crumbFont, 12, style.Palette.TextMuted, -90).Style(style.NoShrink(true))
							}
							weight := 400
							if isDelegated {
								weight = 500
							}
							titleGenerating := v.sessionTitleGenerating(currentSess)
							rowSig := v.sessionRowSig(currentSess.ID)
							titleFn := func() string {
								if s := rowSig.title.Get(); s != "" {
									return s
								}
								return currentSess.Title
							}
							titleSizing := n.NewSignal(false)
							var stopTitleSizing func()
							n.Watch(titleFn, func(next, prev string) {
								if next == prev || next == "" || prev == "" {
									return
								}
								if stopTitleSizing != nil {
									stopTitleSizing()
								}
								titleSizing.Set(true)
								stopTitleSizing = c.After(titleAnimation.Duration+40*time.Millisecond, func() {
									stopTitleSizing = nil
									titleSizing.Set(false)
								})
							})
							n.OnCleanup(func() {
								if stopTitleSizing != nil {
									stopTitleSizing()
								}
							})
							titleTrigger := control(6).Key("session-title-menu:"+currentSess.ID).Style(
								style.Height(26),
								style.Padding(0, 6, 0, 6),
								style.MinWidth(0),
								style.Shrink(1),
								style.Dynamic(func() style.Attr {
									if titleSizing.Get() {
										return n.Animate(&n.Transition{Animation: n.Animation{Duration: titleAnimation.Duration, Ease: n.EaseOut}, Size: true})
									}
									return style.Of()
								}),
							).Label(titleFn).Children(func() {
								n.Row().Style(style.Gap(4), style.Align(style.Center), style.MinWidth(0)).Children(func() {
									titleText := n.Text(titleFn).
										Style(style.SingleLine(true), style.MinWidth(0), style.Shrink(1), style.Ellipsis("…"), style.FontSize(13), style.FontWeight(style.Weight(weight))).
										ContentTransition(n.ContentTransition{Animation: titleAnimation})
									if titleGenerating {
										titleText.Tooltip("正在重新生成标题…")
										shimmer(titleText, th.TextMuted, th.Text, v.sessionTitleRegenStarted(currentSess.ID))
										serviceSpinner(currentSess.Title, n.Font{Family: th.Font, Size: 12}, style.Palette.TextMuted).Label("正在重新生成标题")
									} else {
										titleText.TooltipTruncated()
										n.Icon(disclosureDown).Style(style.Width(10), style.Height(10), style.TextColor(style.Palette.TextMuted), style.NoShrink(true)).Role(n.RoleNone)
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
							v.toolbarBranchControl(th)
						}
					})
				} else {
					n.Spacer().Style(style.Grow(1))
				}
				if isDelegated {
					v.delegatedToolbarDetach(th, currentSess)
				}
			})
			v.currentDeviceControl(th)
			if switchPane != nil {
				n.Show(switchPane, func() {
					v.parallelSwitch(v.parent == nil)
				})
			}
			if v.parent == nil {
				v.feedbackButton(th)
			} else {
				iconButton(closeIcon, "关闭并排会话").OnClick(func() {
					v.closeParallel()
				})
			}
		})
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

func (v *View) homeView(t *n.Theme) {
	c := n.Current()
	sig := v.signals()

	n.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(0, 18, 0, 18), style.Align(style.Center)).Children(func() {
		n.Spacer().Style(style.Grow(.84))
		homeModeFn := func() string {
			sig.sidebarRev.Get()
			sig.devicesRev.Get()
			sig.bannerRev.Get()
			workspaces := v.Model.Snapshot.Workspaces
			if len(workspaces) == 0 && v.Controller != nil && v.currentConnectionPhase() != app.ConnectionIdle {
				return "loading"
			}
			if !slices.ContainsFunc(workspaces, func(w domain.Workspace) bool { return !w.Archived }) {
				return "empty"
			}
			return "ready"
		}

		n.DynamicOn(homeModeFn, func(mode string) {
			th := t
			if th == nil {
				th = n.Untrack(c.Theme)
			}
			switch mode {
			case "loading":
				n.Dynamic(func() {
					sig.bannerRev.Get()
					sig.devicesRev.Get()
					if v.connectionBlocker() != "" {
						v.notice(c.Theme())
					} else {
						n.Text("正在读取工作区").Style(style.FontSize(13), style.TextColor(style.Palette.TextMuted))
					}
				})
			case "empty":
				workspaces := v.Model.Snapshot.Workspaces
				title := "从一个工作区开始"
				hasArchived := len(workspaces) > 0
				if hasArchived {
					title = "工作区已全部归档"
				}
				n.Text(title).Style(style.FontSize(28))
				n.Row().Style(style.Margin(18, 0, 0, 0), style.Gap(8), style.Align(style.Center)).Children(func() {
					create := compactDialogPrimary("创建工作区").Disabled(v.Controller == nil)
					v.workspaceCreationMenu(th, create)
					configurationAction("添加设备").Disabled(v.Controller == nil).OnClick(func() {
						v.startAddDeviceForWorkspace()
						v.Sync()
					})
					if hasArchived {
						configurationAction("查看已归档").OnClick(func() {
							v.openArchive()
							v.Sync()
						})
					}
				})
			default:
				n.Row().Style(style.Gap(8), style.Margin(0, 0, 28, 0), style.Align(style.Center)).Children(func() {
					n.Text("想在").Style(style.FixedLineHeight(48), style.FontSize(32), style.TextColor(style.Palette.TextMuted))
					picker := control().Style(style.Height(48), style.MaxWidth(360)).Label("选择工作区").Children(func() {
						n.Text(func() string {
							sig.activeWorkspaceID.Get()
							sig.sidebarRev.Get()
							return v.workspaceName()
						}).Style(style.FixedLineHeight(48), style.FontSize(32), style.FontWeight(400), style.Underline(true), style.SingleLine(true))
					})
					n.Dynamic(func() {
						sig.activeWorkspaceID.Get()
						sig.sidebarRev.Get()
						choices := []menuChoice{}
						for _, w := range v.Model.Snapshot.Workspaces {
							if w.Archived {
								continue
							}
							ws := w
							choices = append(choices, menuChoice{
								id:      ws.ID,
								name:    ws.Name,
								detail:  v.Model.DeviceName(ws.DeviceID),
								checked: ws.ID == v.Model.WorkspaceID,
								choose: func() {
									v.Model.WorkspaceID = ws.ID
									v.home()
									v.Sync()
								},
							})
						}
						v.homeWorkspaceMenu(c.Theme(), picker, choices)
					})
					n.Text("做些什么？").Style(style.FixedLineHeight(48), style.FontSize(32), style.TextColor(style.Palette.TextMuted))
				})
				n.Column().Key("home-composer").Style(style.Width(style.Fill), style.MaxWidth(768)).Children(func() {
					v.composer(th, true)
					// Status changes must not participate in the centered home layout.
					n.Column().Key("home-notice").Style(style.Position(style.Absolute), style.Left(0), style.Right(0), style.Top(style.Percent(100)), style.Padding(8, 0, 0, 0)).Children(func() {
						n.Dynamic(func() {
							sig.bannerRev.Get()
							sig.feedbackRev.Get()
							v.notice(c.Theme())
						})
					})
				})
			}
		})
		n.Spacer().Style(style.Grow(1.16))
	})
}

func (v *View) notice(t *n.Theme) {
	v.conversationStatusPanel(t)
}

func (v *View) composer(t *n.Theme, home bool) (goalShown bool) {
	c := n.Current()
	m := v.Model
	sig := v.signals()

	curDraftKey := func() string {
		if v.homeSend != nil && m.SessionID == "" {
			return "home-send-editor:" + v.homeSend.in.OperationID
		}
		return m.DraftKey()
	}
	draftIdentity := func() string {
		sig.activeSessionID.Get()
		return curDraftKey()
	}
	stackKey := v.homeSendKey(m.DraftKey())
	binding := v.composerDocument(curDraftKey())

	bgColor := style.LightDark(style.Hex("#ffffff"), style.Hex("#202020"))
	inputHeight := float32(42)
	inputSize, inputLeading := float32(14), float32(22)
	if home {
		inputHeight = 58
		inputSize, inputLeading = 15, 26
	}

	composerHeightRev := n.NewSignal(uint64(0))

	stack := n.Column().Key("composer-stack:"+stackKey).Label("消息编辑区").
		Style(overlayHitArea, style.Width(style.Fill), style.MaxWidth(768), style.Gap(0)).
		OnFileDrop(func(files []string) {
			if len(files) > 0 && (home || m.SessionID != "") {
				v.addAttachmentFiles(m.DraftKey(), files)
				v.Sync()
			}
		})

	stack.Children(func() {
		n.DynamicOn(draftIdentity, func(key string) {
			v.remoteAttachmentsPanel(t, key)
		})
		if !home && !n.Untrack(v.loadingBlocksComposer) {
			goalShown = v.sessionGoal(t)
			noticeColor := style.LightDark(style.Hex("#f4f4f4"), style.Hex("#1b1b1b"))
			conversationui.ComposerNotice(conversationui.ComposerNoticeOptions{
				Warning: func() (domain.Turn, string) {
					sig.composerRev.Get()
					sid := sig.activeSessionID.Get()
					v.transcriptRev(sid).Get()
					return conversationui.ComposerWarning(m.Details[sid], m.UsageLimitForSession(sid, c.Now()), m.Readiness.HarnessKind(m.Details[sid].Session.HarnessID))
				},
				Surface:   noticeColor,
				Ink:       style.Palette.Text,
				Muted:     style.Palette.TextMuted,
				TideWidth: 76,
				BottomGap: 8,
				CanRetry: func() bool {
					sig.composerRev.Get()
					return v.canRetryMessage(sig.activeSessionID.Get())
				},
				OnRetry: func(button n.Rect) {
					width := c.ShapeText(app.RetryMessageText, style.Of(style.Font(c.Theme().Font), style.FontSize(userMessageFontSize)), 0).Width
					source := conversationui.MessageFlightOrigin(button, width+2*userMessagePaddingX, userMessageLeading+2*userMessagePaddingY)
					v.retryComposerWarning(m.SessionID, source)
					v.Sync()
				},
			})
		}

		// The queue backplate extends behind the editor's rounded top edge.
		v.queueDisclosure(t)
		n.Watch(func() [3]uint64 {
			sid := sig.activeSessionID.Get()
			return [3]uint64{sig.composerRev.Get(), sig.queueRev.Get(), uint64(len(sid))}
		}, func(_, _ [3]uint64) {
			k := curDraftKey()
			departed := binding.departed
			binding = v.composerDocument(k)
			if binding.departed != "" && binding.departed != departed {
				// The transcript can anchor before the editor clears. Apply
				// the empty height in this batch, even with motion disabled.
				composerHeightRev.Set(composerHeightRev.Peek() + 1)
			}
		})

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

		editorEmpty := func() bool {
			return !m.HasDraftContent(curDraftKey()) || (binding != nil && binding.departed != "" && binding.doc.Text().Len() == 0)
		}

		inputHeightAnim := n.NewAnimated(max(inputHeight, v.composerInputHeight), motionAnimation(180*time.Millisecond))
		chromeHeightAnim := n.NewAnimated(v.composerChromeHeight, motionAnimation(180*time.Millisecond))
		settleSteerComposerHeight := func() {
			if editorEmpty() {
				// Release a multiline draft at the same rate as its bubble
				// takes up space, so the old reply never reverses direction.
				if s := v.sent; s != nil && s.steerInputHeight > 0 && !v.reduceMotion {
					inputHeightAnim.Animate(inputHeight, s.animation())
				} else {
					inputHeightAnim.Jump(inputHeight)
				}
			}
		}
		v.settleSteerComposerHeight = settleSteerComposerHeight
		n.OnCleanup(func() { v.settleSteerComposerHeight = nil })

		shouldResize := func() bool {
			curEdit := m.ActiveQueueEdit(m.SessionID).ID
			queueResize := c.Now().Before(v.composerHeightUntil) || curEdit != ""
			return v.composerNaturalHeight > 0 && (queueResize || !c.Preferences().ReduceMotion)
		}

		syncComposerHeight := func() {
			curEdit := m.ActiveQueueEdit(m.SessionID).ID
			if v.composerEditID != curEdit {
				v.composerEditID = curEdit
				v.composerHeightUntil = c.Now().Add(360 * time.Millisecond)
			}
			queueResize := c.Now().Before(v.composerHeightUntil) || curEdit != ""
			resize := queueResize || !c.Preferences().ReduceMotion
			heightAnimation := motionAnimation(180 * time.Millisecond)
			if queueResize {
				heightAnimation = n.Animation{Duration: 360 * time.Millisecond, Ease: composerDescentEase}
			}
			shownIn := max(inputHeight, v.composerInputHeight)
			if editorEmpty() {
				shownIn = inputHeight
			}
			if s, h := v.sent, v.homeSend; s != nil && s.steerInputHeight > 0 && s.phase == sentAwaitingRow && s.session == m.SessionID &&
				h != nil && h.state != domain.OperationIndeterminate && m.Connected && !m.UncertainSubmissions[h.in.OperationID] && !c.Preferences().ReduceMotion {
				shownIn = max(shownIn, s.steerInputHeight)
			}
			if v.composerNaturalHeight <= 0 || !resize {
				inputHeightAnim.Jump(shownIn)
				chromeHeightAnim.Jump(v.composerChromeHeight)
				return
			}
			if chromeHeightAnim.Peek() <= 0 && v.composerChromeHeight > 0 {
				chromeHeightAnim.Jump(v.composerChromeHeight)
			} else {
				chromeHeightAnim.Animate(v.composerChromeHeight, heightAnimation)
			}
			if s := v.sent; s != nil && s.steer && !s.queued && s.session == m.SessionID && s.phase == sentAnimating && s.started.Equal(c.Now()) && editorEmpty() {
				settleSteerComposerHeight()
			} else {
				inputHeightAnim.Animate(shownIn, heightAnimation)
			}
		}

		n.Watch(func() [4]uint64 {
			sid := sig.activeSessionID.Get()
			return [4]uint64{composerHeightRev.Get(), sig.composerRev.Get(), sig.queueRev.Get(), v.transcriptRev(sid).Get()}
		}, func(_, _ [4]uint64) {
			syncComposerHeight()
		})

		attachmentHeightFn := func() float32 { return 0 }
		quoteHeightFn := func() float32 { return 0 }

		heightFrame := n.Column().Key("composer-height:"+stackKey).Label("消息编辑器").Style(
			style.Width(style.Fill),
			style.Overflow(style.Clip),
			style.Background(bgColor),
			style.BorderWidth(1),
			style.BorderColor(style.Palette.Border),
			style.Radius(16),
			style.Shadow(style.BoxShadow{X: 0, Y: 4, Blur: 14, Spread: 0, Color: style.RGBA(0, 0, 0, .04)}),
			style.Height(func() style.Length {
				composerHeightRev.Get()
				sig.queueRev.Get()
				ch := chromeHeightAnim.Get()
				if !shouldResize() || ch <= 0 {
					return style.Auto
				}
				return style.Px(ch + max(inputHeight, inputHeightAnim.Get()) + attachmentHeightFn() + quoteHeightFn())
			}),
		)

		// Only the skeleton and content fade. Keep the editor surface visible
		// across a session switch, including the first pending frame.
		heightFrame.Children(func() {
			var input composerInput
			composer := n.Column().Key("composer:"+stackKey).Style(
				style.Width(style.Fill),
				style.Padding(10, 14, 8, 6),
				style.Gap(4),
				style.Dynamic(func() style.Attr {
					composerHeightRev.Get()
					sig.queueRev.Get()
					if shouldResize() {
						return style.Of(style.Position(style.Absolute), style.Left(0), style.Right(0), style.Bottom(0))
					}
					return style.Of()
				}),
			)
			v.loadingComposerContent(composer, home)
			// The frame and its height animation survive the first receipt. Rebind
			// draft controls together when the worker assigns the session ID.
			renderDraft := func(key string) {
				waiting := !home && m.SessionID == ""
				// Only transfer focus if the outgoing editor still owns it.
				restoreFocus := input.Valid() && v.composerHadFocus
				n.Show(func() bool {
					sig.queueRev.Get()
					return m.ActiveQueueEdit(m.SessionID).ID != ""
				}, func() {
					n.Column().Style(style.Height(28))
				})
				binding = v.composerDocument(key)
				if home {
					v.branchStrip(t, true)
				}
				v.contextCommandNotice(t)
				if !waiting {
					quoteHeightFn = v.draftQuoteTrayReactive(t, key)
					attachmentHeightFn = v.draftAttachmentStripReactive(t, key, 4)
				}
				n.Column().Key("composer-input-space").Style(
					style.Height(func() style.Length { return style.Px(max(inputHeight, inputHeightAnim.Get())) }),
					style.NoShrink(true),
				)
				// A zero-height origin fixed above the footer keeps outgoing editor
				// snapshots still while the composer changes its natural height.
				n.Column().Key("composer-input-anchor").Style(
					style.Position(style.Absolute),
					style.Left(0),
					style.Right(0),
					style.Bottom(40),
					style.Height(0),
				).Children(func() {
					const textInset = 15
					currentSuggestion := func() string {
						if home || m.SessionID == "" || m.ActiveQueueEdit(m.SessionID).ID != "" || m.Preferences.DisablePromptSuggestions || m.HasPendingInput() {
							return ""
						}
						if m.Active() {
							return ""
						}
						if binding != nil && (binding.doc.Composing() || binding.doc.Text().Len() != 0) {
							return ""
						}
						key := curDraftKey()
						if len(m.Attachments[key]) != 0 || len(m.DraftSkills[key]) != 0 {
							return ""
						}
						return strings.TrimSpace(m.PromptSuggestions[m.SessionID])
					}
					th := t
					if th == nil {
						th = n.Untrack(c.Theme)
					}
					options := richtext.EditorOptions{
						Label:       v.composerLabel(),
						Placeholder: "描述任务…",
						PlaceholderFunc: func() string {
							if s := currentSuggestion(); s != "" {
								return s
							}
							return "描述任务…"
						},
						Font:            th.Font,
						FontSize:        inputSize,
						NoMarkdown:      true,
						PlainText:       true,
						MaxLines:        7,
						LineHeight:      inputLeading / inputSize,
						ExactLineHeight: true,
						Theme:           &richtext.Theme{Muted: subtle(th), Selection: editorSelection(th), Padding: [2]float32{textInset, 0}},
					}
					options.ReadOnly = waiting || !home && n.Untrack(v.loadingBlocksComposer)
					acceptSuggestion := func() bool {
						sug := currentSuggestion()
						if sug == "" || binding == nil {
							return false
						}
						prevLen := binding.doc.Text().Len()
						binding.doc.Edit(func(e *richtext.Edit) {
							e.ReplaceString(0, prevLen, sug, richtext.Attributes{})
						})
						end := binding.doc.Text().Len()
						binding.doc.SetSelection(end, end)
						key := curDraftKey()
						m.Drafts[key] = sug
						delete(m.PromptSuggestions, m.SessionID)
						v.publishComposer(key, binding)
						v.Sync()
						return true
					}
					options.OnCommand = func(name string) bool {
						if name == "pasteAndMatchStyle" {
							v.pastePlainOnce = true
						}
						return false
					}
					options.OnPaste = func(text string) bool {
						ok := v.pasteAttachments(key, text)
						if ok {
							v.Sync()
						}
						return ok
					}

					var ed n.Element
					n.DynamicOn(func() string {
						sig.activeSessionID.Get()
						sig.composerRev.Get()
						sig.queueRev.Get()
						ed := m.ActiveQueueEdit(m.SessionID)
						return curDraftKey() + ":" + ed.ID + ":" + ed.Token
					}, func(_ string) {
						activeKey := curDraftKey()
						activeEdit := m.ActiveQueueEdit(m.SessionID).ID
						activeInputKey := "input"
						if activeEdit != "" {
							activeInputKey += ":edit:" + activeEdit
						}
						activeBinding := v.composerDocument(activeKey)
						binding = activeBinding
						opts := options
						activeWaiting := v.homeSend != nil && m.SessionID == ""
						opts.ReadOnly = activeWaiting || !home && n.Untrack(v.loadingBlocksComposer)
						opts.OnKey = func(keyCode n.Key, mods n.Modifiers) bool {
							if keyCode == n.KeyV && mods == (n.Cmd|n.Shift) {
								v.pastePlainOnce = true
								return false
							}
							k := composerKey{Key: keyCode, Mods: mods, binding: activeBinding}
							v.publishComposer(activeKey, activeBinding)
							if v.mentionKey(k) {
								v.Sync()
								return true
							}
							if keyCode == n.KeyTab && mods == 0 && acceptSuggestion() {
								return true
							}
							if keyCode == n.KeyEscape && mods == 0 && m.ActiveQueueEdit(m.SessionID).ID != "" && v.pendingQueueCommand(m.SessionID) == nil && !activeBinding.doc.Composing() {
								v.cancelQueuedEdit()
								v.Sync()
								return true
							}
							if keyCode == n.KeyEscape && mods == 0 && !activeBinding.doc.Composing() && v.findState().mode != findClosed {
								v.closeConversationFind()
								v.Sync()
								return true
							}
							if keyCode == n.KeyEscape && mods == 0 && currentSuggestion() != "" {
								delete(m.PromptSuggestions, m.SessionID)
								v.Sync()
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
								if m.HasDraftContent(activeKey) {
									v.sendMessage(bind == m.Preferences.Shortcuts.Steer)
									v.Sync()
								}
							}
							return true
						}
						opts.OnChange = func() {
							v.publishComposer(activeKey, activeBinding)
							v.syncMention(composerInput{Element: ed, binding: activeBinding}, activeBinding.doc.Text().String())
							v.bump(sig.composerRev, sig.mentionRev)
						}
						n.Column().Key(activeInputKey).Style(
							style.Position(style.Absolute),
							style.Left(0),
							style.Right(0),
							style.Bottom(0),
							style.Height(func() style.Length { return style.Px(max(inputHeight, inputHeightAnim.Get())) }),
							style.Overflow(style.Clip),
							fadeStyle(180*time.Millisecond),
						).Children(func() {
							ed = richtext.EditorBase(activeBinding.doc, opts).
								Key("editor").
								FocusRing(false).
								Style(style.Position(style.Absolute), style.Left(0), style.Right(0), style.Top(0), style.MinHeight(inputHeight))
							input = composerInput{Element: ed, binding: activeBinding}
							if v.focusComposer && (home || !n.Untrack(v.loadingBlocksComposer)) {
								input.Focus()
								v.focusComposer = false
							}
							input.DrawOver(func(_ *n.Painter, r n.Rect) {
								v.inputBounds = r
								v.inputBounds.X += textInset
								v.inputBounds.W = max(0, v.inputBounds.W-2*textInset)
							})

							n.Watch(func() string {
								sig.composerRev.Get()
								v.transcriptRev(m.SessionID).Get()
								return currentSuggestion()
							}, func(_, _ string) {
								activeBinding.doc.RepaintPlaceholder()
							})
							n.Show(func() bool {
								sig.composerRev.Get()
								v.transcriptRev(m.SessionID).Get()
								return currentSuggestion() != "" && !activeWaiting
							}, func() {
								hint := controlFeedback(
									n.ButtonBase().Key("accept-prompt-suggestion").Style(
										style.Position(style.Absolute),
										style.Right(textInset),
										style.Top(1),
										style.Padding(1, 6),
										style.Background(style.Palette.Surface),
										style.BorderWidth(1),
										style.BorderColor(style.Palette.Border),
										style.Radius(4),
										fadeStyle(120*time.Millisecond),
									).Label("按 Tab 采纳建议").Tooltip("按 Tab 采纳建议输入"),
									4,
								)
								hint.Children(func() {
									n.Text("Tab").Style(
										style.Font(v.Model.Preferences.CodeFont),
										style.FontSize(transcriptCaptionSize),
										style.FixedLineHeight(16),
										style.TextColor(style.Palette.TextMuted),
									)
								})
								hint.OnClick(func() {
									acceptSuggestion()
									input.Focus()
								})
							})
						})
					})

					if (restoreFocus || v.focusComposer) && (home || !n.Untrack(v.loadingBlocksComposer)) {
						input.Focus()
						v.focusComposer = false
					}
					input.DrawOver(func(_ *n.Painter, r n.Rect) {
						v.inputBounds = r
						v.inputBounds.X += textInset
						v.inputBounds.W = max(0, v.inputBounds.W-2*textInset)
					})
					if s := v.sent; s != nil && s.origin == "" && s.session == m.SessionID && !home && !s.focused {
						if v.composerHadFocus {
							input.Focus()
						}
						s.focused = true
					}
					v.publishComposer(key, binding)
					v.diffCommentInputHover(th, input)
					v.syncMention(input, n.Untrack(binding.doc.Text).String())
					n.Watch(func() [4]uint64 {
						return [4]uint64{sig.composerRev.Get(), sig.sidebarRev.Get(), sig.findRev.Get(), sig.sessionLoadRev.Get()}
					}, func(_, _ [4]uint64) {
						v.syncMention(input, n.Untrack(binding.doc.Text).String())
						if v.focusComposer && (home || !n.Untrack(v.loadingBlocksComposer)) {
							input.Focus()
							v.focusComposer = false
						}
					})
					v.mentionPopup(n.Untrack(c.Theme), heightFrame, input)
				})

				n.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
					iconButton(plus, "添加附件").Style(style.Width(28), style.Height(28)).
						Disabled(func() bool {
							sig.composerRev.Get()
							return v.Controller == nil || v.StatePath == "" || m.WorkerMinor < 6 || waiting || v.preparingAttachments(m.DraftKey())
						}).
						OnClick(func() {
							v.pickAttachments()
							v.Sync()
						})

					permission := control().Disabled(func() bool {
						sig.queueRev.Get()
						return waiting || m.ActiveQueueEdit(m.SessionID).ID != ""
					}).Style(style.Height(28), style.Padding(0, 6, 0, 6), style.Radius(6)).Label("权限").Children(func() {
						inlineIconTextDyn(shieldIcon, func() string {
							sig.composerRev.Get()
							if _, enabled := m.DisableAutoApprovalJob(m.SessionID); enabled {
								return conversationui.SessionAllowLabel
							}
							return m.PermissionName(m.Config().Permission)
						}, n.Font{Family: n.Untrack(c.Theme).Font, Size: 12, Weight: 400}, 13, 6, style.Palette.TextMuted)
					})
					v.choiceMenuWithFooter(t, "permission:"+key, permission, func() []menuChoice {
						curCfg := m.Config()
						choices := []menuChoice{}
						for _, id := range m.RunReadiness().Permissions {
							permID := id
							choices = append(choices, menuChoice{
								id:       permID,
								name:     m.PermissionName(permID),
								detail:   m.PermissionDescription(permID),
								checked:  curCfg.Permission == permID,
								disabled: v.persistenceModel().PermissionChangePending(m.SessionID),
								choose: func() {
									v.persistenceModel().SelectPermission(key, m.RunReadiness(), curCfg, permID, v.do)
									v.Sync()
								},
							})
						}
						return choices
					}, func(dismiss func()) {
						job, enabled := m.DisableAutoApprovalJob(m.SessionID)
						if !enabled {
							return
						}
						n.Column().Style(style.Width(style.Fill), style.Padding(3, 4, 4), style.Gap(6)).Children(func() {
							processingPanelDivider(t)
							controlFeedback(n.Button("恢复逐次询问").Style(style.Radius(5)), 5).
								Style(style.Width(style.Fill), style.Height(compactMenuRowHeight), style.FontSize(compactMenuFontSize)).
								OnClick(func() {
									v.do(job)
									dismiss()
								})
						})
					})

					n.Spacer().Style(style.Grow(1))
					if !home {
						v.contextMeter(t, m.Config())
					}
					v.runControl(t, key, waiting)

					type sendButtonSnap struct {
						icon     *n.SVG
						iconKey  string
						label    string
						disabled bool
						canStop  bool
						stopped  bool
						reason   string
					}
					readSendSnap := func() sendButtonSnap {
						sig.composerRev.Get()
						sig.queueRev.Get()
						sig.bannerRev.Get()
						sig.activeSessionID.Get()
						curKey := curDraftKey()
						curBinding := v.composerDocument(curKey)
						curDraft := m.Drafts[curKey]
						curStopped := v.sessionStopInFlight(m.SessionID)
						curActive := m.Active()
						empty := strings.TrimSpace(curDraft) == "" && len(m.Attachments[curKey]) == 0 && len(m.DraftSkills[curKey]) == 0
						if curBinding.departedToQueue && !curBinding.departedEdited {
							empty = true
						}
						icon := arrow
						iconKey := "primary-send-icon"
						label := "发送"
						editing := m.ActiveQueueEdit(m.SessionID).ID != ""
						queuing := m.ShouldQueueMessage() && (!curActive || !curStopped || !empty || len(m.Queue().Items) > 0)
						presentationConnected := v.currentPresentationConnected()
						disconnected := !presentationConnected || (m.Connected && v.currentConnectionPhase() != app.ConnectionIdle)
						disabled := disconnected || m.RunReadiness().State != "ready" || m.ModelUnavailable() || m.ReadOnlyConversationReason() != "" || empty || m.HasPendingInput() || v.persistenceModel().PermissionChangePending(m.SessionID) || v.homeSendPending() || m.ArchivedContext() != "" || v.preparingAttachments(m.DraftKey())
						if queuing {
							label = "加入队列"
							disabled = disabled || m.WorkerMinor < 2
						}
						if editing {
							icon = check
							iconKey = "primary-edit-icon"
							label = "保存编辑"
							disabled = disabled || v.pendingQueueCommand(m.SessionID) != nil
						}
						if fields := strings.Fields(curDraft); !editing && len(fields) > 0 && fields[0] == "/compact" {
							label = "压缩上下文"
							disabled = v.compactReason() != ""
						}
						canStop := curActive && !curStopped && empty && !editing && (!v.homeSendPending() || m.ActiveTurn() != "")
						if canStop {
							icon = stop
							iconKey = "primary-stop-icon"
							label = "停止当前轮"
							disabled = !presentationConnected || !m.RunReadiness().Capabilities.Interrupt
						}
						return sendButtonSnap{
							icon:     icon,
							iconKey:  iconKey,
							label:    label,
							disabled: disabled || v.localHandoff() != "",
							canStop:  canStop,
							stopped:  curStopped,
							reason:   m.ReadOnlyConversationReason(),
						}
					}

					sendFillAnim := n.AnimateColorTo(func() style.Color {
						if readSendSnap().disabled {
							return colorSubtle
						}
						return style.Palette.Accent
					}, nonMotionAnimation(140*time.Millisecond))

					send := controlFeedback(n.ButtonBase(), 14, true).
						Style(
							style.Width(28),
							style.Height(28),
							style.Radius(14),
							style.TextColor(style.Palette.AccentText),
							style.Background(sendFillAnim.Get),
						).
						Label(func() string { return readSendSnap().label }).
						Disabled(func() bool { return readSendSnap().disabled }).
						Tooltip(func() string { return readSendSnap().reason })

					send.Children(func() {
						n.DynamicOn(func() string { return readSendSnap().iconKey }, func(_ string) {
							snap := n.Untrack(readSendSnap)
							morphScale := float32(.82)
							if n.Untrack(c.Preferences).ReduceMotion {
								morphScale = 1
							}
							attrs := []style.Attr{
								style.Width(toolbarIconSize),
								style.Height(toolbarIconSize),
								n.Animate(&n.Transition{
									Animation: nonMotionAnimation(120 * time.Millisecond),
									Opacity:   true,
									Pose:      true,
								}),
							}
							if !snap.stopped {
								attrs = append(attrs, style.Enter(style.Opacity(0), style.Scale(morphScale)))
							}
							if !snap.canStop {
								attrs = append(attrs, style.Exit(style.Opacity(0), style.Scale(morphScale)))
							}
							n.Icon(snap.icon).Key(snap.iconKey).Style(attrs...)
						})
					})

					send.OnClick(func() {
						snap := n.Untrack(readSendSnap)
						if snap.canStop {
							v.interrupt()
						} else {
							k := curDraftKey()
							v.publishComposer(k, binding)
							v.submit()
						}
						v.Sync()
					})
				})
			}
			composer.Children(func() {
				n.DynamicOn(draftIdentity, renderDraft)
			})

			composer.DrawOver(func(_ *n.Painter, r n.Rect) {
				v.composerBounds = r
				changed := false
				if input.Valid() {
					bounds := input.LayoutBounds()
					if bounds.H > 0 && math.Abs(float64(v.composerInputHeight-bounds.H)) > .5 {
						v.composerInputHeight = bounds.H
						changed = true
					}
				}
				if v.composerHeightKey == stackKey {
					shownIn := max(inputHeight, inputHeightAnim.Peek())
					attH := n.Untrack(attachmentHeightFn)
					qH := n.Untrack(quoteHeightFn)
					chrome := r.H + 2 - shownIn - attH - qH
					v.composerNaturalHeight = chrome + v.composerInputHeight + attH + qH
					if math.Abs(float64(v.composerChromeHeight-chrome)) > .5 {
						v.composerChromeHeight = chrome
						changed = true
					}
					if changed {
						composerHeightRev.Set(composerHeightRev.Peek() + 1)
					}
				}
			})

			n.Show(func() bool {
				sig.queueRev.Get()
				return m.ActiveQueueEdit(m.SessionID).ID != ""
			}, func() {
				// Keep expanding editor contents below the pinned edit controls.
				n.Column().Key("queue-edit-header-surface").Style(
					style.Position(style.Absolute),
					style.Left(1),
					style.Right(1),
					style.Top(1),
					style.Height(37),
					style.Background(bgColor),
					style.Radius(15, 15, 0, 0),
				).IgnoreInput(true)
			})
			n.Dynamic(func() {
				sig.queueRev.Get()
				v.queueEditBar(c.Theme())
			})
			if !home {
				v.loadingComposerSkeleton(t)
			}
			_ = chromeHeightAnim
		})
	})

	if !home {
		stack.Draw(func(p *n.Painter, r n.Rect) {
			// Continue the bottom clearance behind the editor's 16 px lower
			// corners, before its rounded surface and border are painted.
			p.Fill(n.Rect{X: r.X, Y: r.Y + r.H - 16, W: r.W, H: 16}, p.Theme().Background, 0)
		})
	}
	v.composerSendTransition(stack, home)
	n.Watch(stack.FocusWithin, func(in, _ bool) {
		v.composerHadFocus = in
	})
	return goalShown
}

func (v *View) runControl(t *n.Theme, key string, waiting bool) {
	c := n.Current()
	sig := v.signals()

	openSig := n.NewSignal(v.runMenu != runMenuClosed)
	phaseSig := n.NewSignal(v.runMenu)
	n.Watch(openSig.Get, func(on, _ bool) {
		if !on {
			v.runMenu = runMenuClosed
			phaseSig.Set(runMenuClosed)
		}
	})

	type runMetaSnap struct {
		ready          domain.Readiness
		cfg            domain.RunConfig
		missingHarness bool
		missing        bool
		canChooseAgent bool
		agent          string
		summary        string
		tip            string
		description    string
	}
	readRunMeta := func() runMetaSnap {
		sig.composerRev.Get()
		sig.activeSessionID.Get()
		ready := v.Model.RunReadiness()
		cfg := v.Model.Config()
		missingHarness := v.Model.SessionHarnessMissing(v.Model.SessionID)
		canChooseAgent := v.Model.CanSwitchHarness()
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
		if v.Model.PendingSessionHarness(v.Model.SessionID) != "" && v.Model.ActiveQueueEdit(v.Model.SessionID).ID == "" {
			tip = "下一轮使用 " + tip
		}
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
		return runMetaSnap{
			ready:          ready,
			cfg:            cfg,
			missingHarness: missingHarness,
			missing:        missing,
			canChooseAgent: canChooseAgent,
			agent:          agent,
			summary:        summary,
			tip:            tip,
			description:    description,
		}
	}

	modelColorAnim := n.AnimateColorTo(func() style.Color {
		meta := readRunMeta()
		if meta.missing || meta.missingHarness {
			return style.Palette.Danger
		}
		return style.Palette.TextMuted
	}, motionAnimation(180*time.Millisecond))

	trigger := control().Style(
		style.Height(28),
		style.MaxWidth(390),
		style.MinWidth(0),
		style.Shrink(1),
		style.Padding(0, 6, 0, 6),
		style.Radius(6),
	).Label("运行配置").
		Disabled(func() bool {
			sig.queueRev.Get()
			return waiting || v.Model.ActiveQueueEdit(v.Model.SessionID).ID != ""
		}).
		Description(func() string {
			return readRunMeta().description
		}).
		Tooltip(func() string {
			return readRunMeta().tip
		})

	trigger.Children(func() {
		n.Dynamic(func() {
			meta := readRunMeta()
			ready, cfg, missingHarness, summary := meta.ready, meta.cfg, meta.missingHarness, meta.summary
			descriptor := ready.Descriptor()
			th := c.Theme()
			font := n.Font{Family: th.Font, Size: 12, Weight: 400}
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
			n.Row().Style(style.MinWidth(0), style.Gap(6), style.Align(style.Center)).Children(func() {
				renderColoredHarnessIcon(th, descriptor.Icon, 18)
				n.RichText(func() {
					n.Text(model).Style(style.TextColor(modelColorAnim.Get))
					n.Text(strings.TrimPrefix(text, model))
				}).Style(
					style.MinWidth(0),
					style.Shrink(1),
					style.Font(font.Family),
					style.FontSize(font.Size),
					style.FixedLineHeight(20),
					style.SingleLine(true),
					style.Ellipsis("…"),
					style.TextColor(style.Palette.TextMuted),
				).Label(summary)
				if cfg.Plan && !missingHarness {
					inlineSymbol(planModeIcon, text, font, 14, style.Palette.TextMuted).Style(style.NoShrink(true))
				}
				if cfg.Fast && !missingHarness {
					inlineSymbol(fastModeIcon, text, font, 14, style.Palette.TextMuted).Style(style.NoShrink(true))
				}
			})
		})
	})

	n.Watch(func() uint64 { return sig.composerRev.Get() + sig.overlayRev.Get() }, func(_, _ uint64) {
		if v.runMenu != phaseSig.Peek() {
			phaseSig.Set(v.runMenu)
		}
		wantOpen := v.runMenu != runMenuClosed
		if wantOpen != openSig.Peek() {
			openSig.Set(wantOpen)
		}
	})

	trigger.OnClick(func() {
		meta := n.Untrack(readRunMeta)
		if !openSig.Peek() {
			next := runMenuMain
			if meta.missingHarness && meta.canChooseAgent {
				next = runMenuHarnesses
			} else if meta.missing {
				next = runMenuModels
			}
			if next == runMenuModels && v.Model.Connected && meta.ready.HarnessID != "" {
				v.do(app.ModelRefreshJob(v.Model.ConnectionID(), meta.ready.HarnessID))
			}
			v.runMenu = next
			phaseSig.Set(next)
			openSig.Set(true)
		} else {
			v.runMenu = runMenuClosed
			phaseSig.Set(runMenuClosed)
			openSig.Set(false)
		}
		v.Sync()
	})

	popover(trigger, openSig, func(panel n.Element) {
		panel.Label("运行配置菜单").Style(
			style.Width(240),
			style.Padding(4),
			style.Radius(9),
			style.Background(colorRaised),
			style.BorderWidth(1),
			style.BorderColor(style.Palette.Border),
			style.Shadow(style.BoxShadow{X: 0, Y: 5, Blur: 18, Spread: 0, Color: style.RGBA(0, 0, 0, .14)}),
		).Children(func() {
			configurationTabPanel(func() (string, int) {
				p := phaseSig.Get()
				if p == runMenuHarnesses && !v.Model.CanSwitchHarness() {
					p = runMenuMain
				}
				depth := 1
				if p == runMenuMain {
					depth = 0
				}
				return fmt.Sprint(p), depth
			}, configurationPanelFit, func(_ string) {
				phase := phaseSig.Peek()
				if phase == runMenuHarnesses && !v.Model.CanSwitchHarness() {
					phase = runMenuMain
				}
				meta := n.Untrack(readRunMeta)
				ready, cfg := meta.ready, meta.cfg
				if phase != runMenuMain {
					ghost("‹  返回").Style(style.Width(style.Fill), style.Padding(0, 8), style.TextAlign(style.Start)).OnClick(func() {
						v.runMenu = runMenuMain
						phaseSig.Set(runMenuMain)
					})
					n.ScrollView().Style(style.MaxHeight(300), style.Width(style.Fill)).Children(func() {
						if phase == runMenuHarnesses {
							for _, info := range v.Model.SwitchableHarnesses(v.Model.SessionID) {
								inf := info
								hasNotes := inf.Profile != nil && strings.TrimSpace(inf.Profile.UsageNotes) != ""
								rowHeight := float32(28)
								if hasNotes {
									rowHeight = 42
								}
								choice := control(6).Style(style.Width(style.Fill), style.Height(rowHeight), style.Padding(0, 8, 0, 8)).Label(inf.Name).Children(func() {
									n.Column().Style(style.Width(style.Fill), style.Justify(style.Center)).Children(func() {
										n.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Baseline)).Children(func() {
											n.Text(inf.Name).Style(style.MinWidth(0), style.Shrink(1), style.SingleLine(true)).TooltipTruncated()
											if inf.Profile != nil {
												n.Text("Profile").Style(style.FontSize(11), style.FixedLineHeight(18), style.TextColor(style.Palette.TextMuted), style.Padding(0, 5, 0, 5), style.Radius(4), style.Background(style.Palette.Text.Alpha(.06)), style.NoShrink(true))
											} else {
												systemProfileBadge(inf)
											}
										})
										if hasNotes {
											n.Text(inf.Profile.UsageNotes).Style(style.FontSize(11), style.FixedLineHeight(15), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.Ellipsis("…"))
										}
									})
								})
								if hasNotes {
									choice.Tooltip(inf.Profile.UsageNotes)
								} else if isSystemAgentProfile(inf) {
									choice.Description(systemProfileHelp)
								}
								choice.OnClick(func() {
									if err := v.Model.SelectHarness(inf.ID); err != nil {
										v.Model.Error = err.Error()
									}
									v.runMenu = runMenuMain
									phaseSig.Set(runMenuMain)
									v.Sync()
								})
							}
						} else if phase == runMenuModels {
							n.ForStore(func() []domain.Model {
								cur := readRunMeta().ready
								return v.Model.ModelsForMenu(v.Model.ConnectionDeviceID(v.Model.ConnectionID()), cur.HarnessID, cur.Models)
							}, func(m domain.Model) string { return m.ID }, func(row *n.Store[domain.Model]) {
								id := row.Peek().ID
								choice := ghost(func() string { return modelName(row.Get()) }).Style(style.Width(style.Fill), style.Padding(0, 8), style.TextAlign(style.Start)).Disabled(func() bool { return readRunMeta().ready.State != domain.RuntimeReady })
								choice.Tooltip(func() string {
									if modelName(row.Get()) != id {
										return id
									}
									return ""
								})
								choice.OnClick(func() {
									cur := v.Model.RunReadiness()
									if cur.State != domain.RuntimeReady || cur.ModelUnavailable(id) {
										return
									}
									curCfg := v.Model.Config()
									curCfg.Model = id
									if v.Model.Error == app.ModelUnavailableMessage {
										v.Model.Error = ""
									}
									v.Model.SetConfig(key, curCfg)
									v.Model.Config()
									v.runMenu = runMenuMain
									phaseSig.Set(runMenuMain)
									v.Sync()
								})
							})
						} else {
							for _, model := range ready.Models {
								if model.ID == cfg.Model {
									if model.DefaultEffort == "" {
										ghost("默认").Style(style.Width(style.Fill), style.Padding(0, 8), style.TextAlign(style.Start)).Disabled(ready.State != domain.RuntimeReady).OnClick(func() {
											curCfg := v.Model.Config()
											curCfg.Effort = ""
											v.Model.SetConfig(key, curCfg)
											v.runMenu = runMenuMain
											phaseSig.Set(runMenuMain)
											v.Sync()
										})
									}
									for _, eff := range model.Efforts {
										effort := eff
										ghost(effort).Style(style.Width(style.Fill), style.Padding(0, 8), style.TextAlign(style.Start)).Disabled(ready.State != domain.RuntimeReady).OnClick(func() {
											curCfg := v.Model.Config()
											curCfg.Effort = effort
											v.Model.SetConfig(key, curCfg)
											v.runMenu = runMenuMain
											phaseSig.Set(runMenuMain)
											v.Sync()
										})
									}
								}
							}
						}
					})
					return
				}

				// A turn can settle while this popover stays open. Rebuild only
				// the Agent row when its actual choice or availability changes.
				type agentRow struct {
					caption          string
					enabled, pending bool
				}
				n.DynamicOn(func() agentRow {
					sig.queueRev.Get()
					sig.requestsRev.Get()
					sig.devicesRev.Get()
					meta := readRunMeta()
					return agentRow{meta.agent, meta.canChooseAgent, v.Model.HasPendingInput()}
				}, func(row agentRow) {
					if row.enabled {
						settingRow("Agent", row.caption+" ›").Disabled(row.pending).OnClick(func() {
							v.runMenu = runMenuHarnesses
							phaseSig.Set(runMenuHarnesses)
						})
					} else {
						n.Row().Style(style.Height(28), style.Padding(0, 8, 0, 8), style.Align(style.Center)).Children(func() {
							n.Text("Agent").Style(style.Grow(1))
							n.Text(row.caption).Style(style.SingleLine(true), style.MaxWidth(160)).TooltipTruncated()
						})
					}
				})
				settingRow("模型", cfg.Model+" ›").OnClick(func() {
					if v.Model.Connected && ready.HarnessID != "" {
						v.do(app.ModelRefreshJob(v.Model.ConnectionID(), ready.HarnessID))
					}
					v.runMenu = runMenuModels
					phaseSig.Set(runMenuModels)
				})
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
					settingRow("推理强度", effort+" ›").OnClick(func() {
						v.runMenu = runMenuEfforts
						phaseSig.Set(runMenuEfforts)
					})
				}

				fastAvailable := false
				for _, model := range ready.Models {
					if model.ID == cfg.Model {
						fastAvailable = model.Fast
					}
				}
				if ready.Plan || fastAvailable {
					n.Column().Style(style.Height(1), style.Width(style.Fill), style.Background(style.Palette.Border), style.Margin(4, 0, 4, 0))
				}
				if ready.Plan {
					planSig := n.NewSignal(cfg.Plan)
					runOptionToggle("Plan", planModeIcon, planSig).OnChange(func() {
						curCfg := v.Model.Config()
						curCfg.Plan = planSig.Peek()
						v.Model.SetConfig(key, curCfg)
						v.Sync()
					})
				}
				if fastAvailable {
					fastSig := n.NewSignal(cfg.Fast)
					runOptionToggle("Fast", fastModeIcon, fastSig).OnChange(func() {
						curCfg := v.Model.Config()
						curCfg.Fast = fastSig.Peek()
						v.Model.SetConfig(key, curCfg)
						v.Sync()
					})
				}
			})
		})
	}, n.Placement{Side: n.SideTop, Align: style.End})
	_ = t
}

func settingRow(name, value string) n.Element {
	return control(5).Style(style.Width(style.Fill), style.Height(28), style.Padding(0, 8, 0, 8), style.Radius(5)).Label(name).Children(func() {
		n.Row().Style(style.Width(style.Fill), style.Align(style.Center)).Children(func() {
			n.Text(name)
			n.Spacer().Style(style.Grow(1))
			n.Text(value).Style(style.SingleLine(true), style.MaxWidth(160)).TooltipTruncated()
		})
	})
}

// The last reply and its status can reveal on different clocks. Release
// the turn gap as the furthest row advances, so it is already gone when
// the first of them finishes.
func (v *View) tailRevealGap(tail []transcriptRow) float32 {
	const gap = 8
	if v.reduceMotion {
		return gap
	}
	var progress float32
	for i := range tail {
		r := &tail[i]
		if r.opacity >= 1 || r.restarting || v.historyExit != nil && v.historySuffixRow(*r) {
			return gap
		}
		progress = max(progress, r.opacity)
	}
	return gap + (transcriptTurnGap-gap)*(1-progress)
}

func (v *View) conversation(t *n.Theme, switchPane func() bool) {
	c := n.Current()
	m := v.Model
	sig := v.signals()

	// Mount transcript, toolbar, find bar, and dock independently so streaming
	// prose updates only streamItemSig and NEVER rebuilds the toolbar, dock, or sidebar!
	// Keep the transcript view key stable across homeSend adopting its newly
	// created session ID and later clearing v.homeSend on confirmation.
	var stickyHomeKey, stickyHomeSession string
	sidFn := func() string {
		cur := sig.activeSessionID.Get()
		k := v.homeSendKey(cur)
		if h := v.homeSend; h != nil && h.in.SessionID == "" {
			stickyHomeKey = k
			if cur != "" {
				stickyHomeSession = cur
			}
			return k
		}
		if stickyHomeKey != "" && cur != "" && cur == stickyHomeSession {
			return stickyHomeKey
		}
		stickyHomeKey, stickyHomeSession = "", ""
		return k
	}

	var dockEl n.Element
	var activeHistory *n.ListElement[transcriptListItem, string]
	var activeState *transcriptList

	// 1. Virtualized Transcript List (rebuilt ONLY on session switch or structural transcriptRev)
	n.DynamicOn(sidFn, func(viewKey string) {
		sid := m.SessionID
		state := v.transcriptListFor(sid)
		if h := v.homeSend; h != nil && h.in.SessionID == "" {
			if h.list == nil {
				h.list = newTranscriptList()
			}
			state = h.list
			if sid != "" {
				v.lists[sid] = h.list
			}
		}

		// Snapshot of projected transcript state refreshed when transcriptRev(sid) bumps.
		type transcriptSnapshot struct {
			detail        domain.SessionDetail
			rows          []transcriptRow
			turns         map[string]domain.Turn
			projection    *transcriptProjection
			hasNewer      bool
			historyEndRow int
			items         []transcriptListItem
			rowByKey      map[string]int
		}

		rowBounds := map[string]n.Rect{}

		curSID := func() string { return sig.activeSessionID.Get() }
		loadLoop := n.OnFrame(func(_ n.Frame) bool {
			s := v.sessionLoad
			if s == nil || s.finished {
				return false
			}
			v.syncSessionLoading()
			return v.sessionLoad == s && !s.finished
		})
		loadLoop.Stop()
		v.sessionLoadLoop = loadLoop
		n.OnCleanup(func() {
			if v.sessionLoadLoop == loadLoop {
				v.sessionLoadLoop = nil
			}
		})
		v.syncSessionLoading()
		// A path can fail or recover without changing the connection epoch
		// or transcript. The header tracks those changes while the fades rest.
		n.Watch(func() [4]uint64 {
			sid := curSID()
			return [4]uint64{v.transcriptRev(sid).Get(), sig.findRev.Get(), sig.headerRev.Get(), uint64(len(sid))}
		}, func(_, _ [4]uint64) {
			v.syncSessionLoading()
		})

		// Keep a single FrameLoop owned by the transcript component (never inside
		// computeSnap's Memo, which disposes its cleanups on every recomputation).
		disclosureFrame := n.NewSignal(uint64(0))
		var disclosureProjection *transcriptProjection
		processLoop := n.OnFrame(func(f n.Frame) bool {
			if !state.process.Advance(f.Now) {
				v.bump(v.transcriptRev(curSID()))
				return false
			}
			if state.el != nil {
				state.el.Reveals(state.process.Reveal(state.reveals.Peek(), f.Now))
			}
			return true
		})
		processLoop.Stop()
		motionLoop := n.OnFrame(func(f n.Frame) bool {
			v.frameTime = f.Now
			v.syncSendMotion()
			v.syncQueuedMotions()
			v.syncHistoryExit()
			v.syncSessionStops()
			v.syncToolStopMotion()
			if disclosureProjection.advanceDisclosure(v, state) {
				v.bump(disclosureFrame)
				return true
			}
			v.bump(v.transcriptRev(m.SessionID))
			return v.hasActiveTranscriptMotion()
		})
		motionLoop.Stop()
		ensureMotionTicker := func() {
			motionLoop.Start()
		}

		firstProjection := true
		computeSnap := func() transcriptSnapshot {
			if perf.Enabled {
				defer perf.Since("ui.transcript", time.Now(), nil)
			}
			sid := curSID()
			v.transcriptRev(sid).Get()
			sig.appearanceSig.Get()
			sig.findRev.Get()
			disclosureProjection = nil
			if v.waitingForSidebar(sid) {
				return transcriptSnapshot{}
			}
			return n.Untrack(func() transcriptSnapshot {
			v.frameTime = c.Now()
			v.syncPagedHistory()
			v.refreshConversationFind()

			detail := v.homeSendDetail(v.stoppingReplyDetail(m.Details[sid]))
			var answerMotion bool
			if detail.Session.ID == sid {
				detail.Items, answerMotion = v.asyncAnswers.Project(c, m, detail)
			}
			detail.Items = v.projectQueuedSends(detail.Items)
			v.prefetchSessionArtideckMeta(sid, detail.Items)

			read := m.HistoryReads[sid]
			if state.preview != nil && state.preview != read {
				// The prefix replaces any temporary leading space in one layout.
				// Preserve a detached reader and suppress live-arrival animations.
				state.preview = nil
				state.previewInset = 0
				v.historyBaseline = true
			}
			if read != nil && read.Preview {
				state.preview = read
			}
			reopening := m.FoldToolHistory[sid]
			mode := m.Preferences.ProcessMode
			if v.historyExit != nil || v.finds[sid] != nil && v.finds[sid].mode != findClosed {
				mode = app.ProcessFull
			}
			modeChanged := state.process.Mode() != mode
			if modeChanged && v.toolArrivals != nil {
				// Search and history actions can expose hundreds of existing
				// groups. Seed their keys from the new projection, preserving
				// manual disclosures and any transitions already in progress.
				v.toolArrivals.seen = nil
				v.transcriptCache = nil
			}
			// Historical rows are not tail growth. Reset the measurement before
			// projection consumes the flags, without moving a detached reader.
			if (reopening || v.historyBaseline || modeChanged) && state.el != nil {
				state.el.ResetFollowBaseline()
			}
			// A closing group starts at full height, before its first reveal
			// range, and removes its children on the last frame. Keep the
			// follow spring off for both layouts as well as the frames between.
			if !v.reduceMotion && v.historyExit == nil && !answerMotion && len(v.toolMotions) == 0 {
				state.SetFollowAnimation(&conversationFollowAnimation)
			} else {
				state.ClearFollowAnimation()
			}

			var heldSteer *domain.Item
			v.syncToolStopMotion()
			detail.Items, heldSteer = v.holdSteerMessage(detail)
			detail.Items = state.process.Project(detail, conversationui.ProcessOptions{
				OnExpand: v.restoreProcessText,
				Compaction: v.contextAction(),
				Answers: &v.asyncAnswers,
				Mode: mode, Now: v.frameTime, Following: state.FollowingEnd(), Reduced: v.reduceMotion,
				Reset: reopening && firstProjection, HistoryRefresh: reopening || v.historyBaseline,
				Connected: v.currentPresentationConnected(),
			})
			firstProjection = false
			var rows []transcriptRow
			var turns map[string]domain.Turn
			var projection *transcriptProjection
			detail.Items, rows, turns, projection = v.buildTranscriptProjection(detail, reopening, heldSteer)
			disclosureProjection = projection
			if state.process.Animating() {
				disclosureProjection = nil
				state.process.Bind(len(rows)+1, func(i int) string {
					if i == 0 {
						return ""
					}
					return rows[i-1].key
				}, func(i int) bool {
					r := &rows[i-1]
					return r.toolTitle || r.toolStatus || r.toolGap || r.toolParent != "" || state.process.InProcess(&r.item)
				}, v.toolRevealBudget(state, n.Rect{}, false))
				processLoop.Start()
				state.ClearFollowAnimation()
			}
			var reveals []n.ListReveal
			if !v.reduceMotion && projection != nil {
				projection.appendReveals(v, state)
			} else if !v.reduceMotion {
				for i, row := range rows {
					if row.opacity >= 1 || row.restarting || v.historySuffixRow(row) {
						continue
					}
					if state.process.StreamingAnswer(&row.item) {
						// The reply spring and spacing already move the tail,
						// even while Markdown is waiting for its first block.
						state.ClearFollowAnimation()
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
					liveRidingStatus := row.toolStatus && owner == v.runningGroup && (v.closingStatusMorph(owner) || !v.toolArrivals.keepStatus[owner])
					if len(reveals) > 0 && owner == previousOwner && rows[i-1].opacity == row.opacity &&
						(!rows[i-1].toolTitle || !v.toolArrivals.keepStatus[owner]) &&
						!liveRidingStatus {
						reveals[len(reveals)-1].End = i + 2
					} else {
						reveal := n.ListReveal{First: i + 1, End: i + 2, Progress: row.opacity}
						if row.toolParent != "" {
							if liveRidingStatus {
								reveal.LayoutOnly = true
							} else if !v.closingStatusMorph(owner) {
								if motion := v.toolMotions[owner]; motion != nil {
									maxHeight := motion.maxHeight
									if maxHeight <= 0 {
										maxHeight = v.toolRevealBudget(state, n.Rect{}, false)
									}
									reveal.MaxHeight = maxHeight
									reveal.FromEnd = motion.fromEnd
								}
							}
						}
						reveals = append(reveals, reveal)
					}
				}
				state.SetReveals(reveals)
			} else {
				state.SetReveals(nil)
			}
			v.historySuffixReveals(state, rows)
			if answerMotion {
				var reveals []n.ListReveal
				if state.reveals != nil {
					reveals = append(reveals, state.reveals.Peek()...)
				}
				for i, row := range rows {
					item := row.item
					if row.replyBefore != nil && i+1 < len(rows) && rows[i+1].item.ID == row.replyBefore.inputID {
						// The answer and its preceding receipt take over the
						// collapsing form's height on the same clock.
						item = rows[i+1].item
					}
					reveals = v.asyncAnswers.ReserveRow(c, reveals, i+1, item)
				}
				slices.SortFunc(reveals, func(a, b n.ListReveal) int { return a.First - b.First })
				state.SetReveals(reveals)
			}
			if state.process.Animating() && state.el != nil {
				state.el.Reveals(state.process.Reveal(state.reveals.Peek(), v.frameTime))
			}
			if state.reveals != nil && len(state.reveals.Peek()) != 0 {
				state.ClearFollowAnimation()
			}
			if v.toolStopTransition() != nil || heldSteer != nil {
				state.ClearFollowAnimation()
			}

			historyEndRow := len(rows) + 1
			hasNewer := detail.History != nil && detail.History.Newer
			if hasNewer {
				historyEndRow++
			}

			rowKeyFor := func(i int) string {
				if i == 0 {
					return "history-top"
				}
				if i == historyEndRow {
					return "history-bottom"
				}
				if hasNewer && i == len(rows)+1 {
					return "history-newer"
				}
				row := &rows[i-1]
				if row.footer != "" {
					if row.replyBefore == nil {
						if key := v.toolArrivals.footerKeys[row.footer]; key != "" {
							return key
						}
					}
					if row.footerAfter != "" {
						return "reply-after:" + row.footerAfter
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

			// A stable projection keeps row identities throughout the reveal.
			// Only a structural rebuild needs a new virtual-list index.
			var items []transcriptListItem
			var rowByKey map[string]int
			if projection != nil && projection.listItems != nil {
				items, rowByKey = projection.listItems, projection.rowByKey
			} else {
				items = make([]transcriptListItem, historyEndRow+1)
				rowByKey = make(map[string]int, historyEndRow+1)
				for i := range items {
					rk := rowKeyFor(i)
					items[i] = transcriptListItem{key: rk}
					rowByKey[rk] = i
				}
				if projection != nil {
					projection.listItems, projection.rowByKey = items, rowByKey
				}
			}

			v.positionHistoryTarget(state, rows)
			v.positionWorkSource(state, rows)
			v.anchorHistoryRows(state, rows)
			v.anchorSentMessage(state, rows)
			v.positionFind(state, rows)
			v.applyPendingToolReveal(state, rows)
			v.prefetchHistory(state, rows)
			if sl := v.sessionLoad; sl != nil && sl.pendingScrollEnd && sl.session == sid && len(rows) > 0 {
				sl.pendingScrollEnd = false
				state.ScrollToEnd()
			}
			if v.stateEncodeDeferred && !v.toolsAnimating && len(v.toolMotions) == 0 {
				v.stateEncodeDeferred = false
				v.queueState()
			}
			if v.hasActiveTranscriptMotion() {
				ensureMotionTicker()
			}

			return transcriptSnapshot{
				detail:        detail,
				rows:          rows,
				turns:         turns,
				projection:    projection,
				hasNewer:      hasNewer,
				historyEndRow: historyEndRow,
				items:         items,
				rowByKey:      rowByKey,
			}
			})
		}

		var completion conversationui.ReplyHandoff
		snapMemo := n.NewMemoFunc(computeSnap, func(a, b transcriptSnapshot) bool { return false })

		listItemsFn := func() []transcriptListItem {
			return snapMemo.Get().items
		}

		renderRow := func(it transcriptListItem, listRow n.ListRow) {
			rk := it.key
			var processInset float32
			n.OnCleanup(func() {
				delete(rowBounds, rk)
			})
			n.DynamicOn(func() uint64 {
				// Only mounted rows need a fingerprint. Tool bodies bind their
				// opacity directly and stay mounted while the heading rotates.
				snap := snapMemo.Get()
				row, ok := snap.rowByKey[rk]
				if !ok {
					return 0
				}
				if row > 0 && row <= len(snap.rows) {
					entry := &snap.rows[row-1]
					if entry.toolTitle || entry.toolStatus {
						disclosureFrame.Get()
					}
				}
				return n.Untrack(func() uint64 {
					return v.hashTranscriptRow(m.SessionID, row, snap.rows, snap.detail, snap.turns, snap.hasNewer, snap.historyEndRow)
				})
			}, func(_ uint64) {
				snap := snapMemo.Peek()
				row, ok := snap.rowByKey[rk]
				if !ok {
					return
				}
				th := t
				if th == nil {
					th = n.Untrack(c.Theme)
				}
				rows := snap.rows
				detail := snap.detail
				turns := snap.turns
				hasNewer := snap.hasNewer
				historyEndRow := snap.historyEndRow

			if row == 0 {
				height := float32(transcriptStartInset) + state.previewInset
				if v.hasHistoryPageControl() {
					height = 48 + 20 + 8
				}
				n.Column().Key("transcript-top-spacer").Style(style.Width(style.Fill), style.Height(height), style.Padding(48, 18, 0, 18), style.Align(style.Center)).Children(func() {
					v.historyPageControl(th, false)
				})
				return
			}
			if row == historyEndRow {
				n.Column().Style(style.Height(0))
				return
			}
			if hasNewer && row == len(rows)+1 {
				height := float32(0)
				if v.historyPage != nil && v.historyPage.error != "" && v.historyPage.readNewer {
					height = 20 + 8
				}
				n.Column().Style(style.Width(style.Fill), style.Height(height), style.Align(style.Center)).Children(func() {
					v.historyPageControl(th, true)
				})
				return
			}
			if row-1 < 0 || row-1 >= len(rows) {
				return
			}

			entry := rows[row-1]
			state.process.TrackRow(row, listRow)
			previousInset := processInset
			processInset = 0
			if entry.footer != "" && entry.replyBefore == nil && state.process.Live == entry.footer {
				completion = conversationui.ReplyHandoff{}
				if state.process.LiveAnswer {
					// The process header has taken over from any earlier tool.
					// Its receipt must not also replay the tool's height handoff.
					delete(v.footerDelegation, entry.footer)
					// The answer already includes its gap to metadata. Match the
					// bottom edge of the top-aligned status in a full footer.
					processInset = transcriptTurnGap + replyFooterHeight - conversationui.ActivityLineHeight - v.bodyMetadataGap()
				}
				if progress := state.process.LiveCloseProgress(); progress != nil {
					from, to := rowBounds[entry.key].H, processInset
					if !state.process.LiveAnswer {
						// While the body is still mounted the header retains its
						// normal 8 DIP gap. Transfer the rest on the last frame.
						to = transcriptTurnGap - 8
					}
					n.Column().Style(style.Height(func() style.Length {
						return style.Px(from + (to-from)*n.EaseOut(progress()))
					}))
				} else if processInset > 0 && row > 1 && rows[row-2].opacity < 1 {
					// The heading trades its turn gap for a normal item gap.
					// Transfer the remaining space with the reply's entrance.
					from := transcriptTurnGap - 8 - v.bodyMetadataGap()
					to := processInset
					n.Column().Style(style.Height(func() style.Length {
						current := snapMemo.Get()
						if i := current.rowByKey[rk]; i > 1 {
							return style.Px(from + (to-from)*current.rows[i-2].opacity)
						}
						return style.Px(to)
					}))
				} else {
					n.Column().Style(style.Height(processInset))
				}
				return
			}
			if entry.toolGap {
				if row >= 2 {
					prev := rows[row-2]
					if prev.toolStatus && v.outgoingSteerTool(prev.toolParent) != nil && prev.toolParent != v.runningGroup {
						if h := v.outgoingSteerTool(prev.toolParent); h != nil {
							p := h.bindFraction()
							n.Column().Style(style.Height(func() style.Length { return style.Px((32 - 8) * p()) }))
							return
						}
					} else if prev.toolTitle {
						if h := v.steerFooterTransition(); h != nil && h.inline && h.toolGroup == prev.group {
							p := h.bindFraction()
							n.Column().Style(style.Height(func() style.Length { return style.Px((32 - 4) - 4*p()) }))
							return
						}
					}
				}
				n.Column().Style(style.Height(32 - 8))
				return
			}

			v.currentTranscriptRow = listRow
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
			if row < len(rows) && (rows[row].footer != "" || rows[row].restarting || rows[row].preparing != "") {
				bottom = 8
			}
			if row < len(rows) && (rows[row].item.Presentation == "compaction" || rows[row].item.Kind == "command") && rows[row].end < 0 {
				bottom = 8
			}
			if item.Kind == "assistant" && row < len(rows) {
				next := rows[row]
				if next.footer != "" || next.item.Kind == conversationui.ProcessHeader || next.restarting || next.preparing != "" || next.group != "" || next.item.Kind == "request" || next.item.Presentation == "compaction" || domain.ReasoningSummary(next.item) {
					bottom = v.bodyMetadataGap()
				} else if !v.reduceMotion && next.opacity < 1 && !v.historySuffixRow(next) &&
					row+1 < len(rows) && (rows[row+1].footer != "" || rows[row+1].restarting || rows[row+1].preparing != "") {
					bottom = 8 + (v.bodyMetadataGap()-8)*(1-next.opacity)
				}
			}
			if item.Kind == "user" || item.Kind == "command" {
				bottom = 32
			}
			if entry.footer != "" || entry.restarting || entry.preparing != "" {
				bottom = transcriptTurnGap
			}
			if entry.footer != "" && row < len(rows) && (domain.ContinuationPresentation(rows[row].item.Presentation) || rows[row].item.DelegationReport != nil) {
				bottom = 8
				if entry.opacity > rows[row].opacity {
					bottom = v.tailRevealGap(rows[row:])
				}
			}
			if row == len(rows) && item.Presentation == "compaction" && entry.toolParent == "" && !entry.toolTitle {
				bottom = 32
			}
			if bottom == 8 && row < len(rows) && entry.toolParent == "" && !hasToolBody && entry.footer == "" && !entry.restarting && entry.preparing == "" &&
				item.Kind != "user" && item.Kind != "command" && entry.opacity > rows[row].opacity {
				_, hasTurn := turns[item.TurnID]
				if (i >= 0 && !hasTurn) || domain.ContinuationMarker(item) || (item.Presentation == "compaction" && !entry.toolTitle) {
					bottom = v.tailRevealGap(rows[row:])
				}
			}
			if entry.toolStatus {
				bottom = 4
				if p := v.runningProgress; p != nil && p.handoff != nil && p.handoff.Group == entry.toolParent && p.handoffCollapse != nil {
					bottom = 0
				}
			} else if entry.toolTitle && state.process.RetiringIndicator(entry.group) {
				// The departing live title still owns its original row height.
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
			if item.Kind == "request" && row < len(rows) && rows[row].footer == item.TurnID && rows[row].replyBefore == nil && (item.Status == "pending" || item.Status == "submitting") && v.runningActivity(turns[item.TurnID]).waiting {
				bottom = 24 - 20
			}
			if row < len(rows) && rows[row].item.Kind == "user" {
				bottom = transcriptTurnGap
			}
			if row < len(rows) && rows[row].toolGap {
				bottom = 8
			}
			if entry.toolStatus && v.outgoingSteerTool(entry.toolParent) != nil && entry.toolParent != v.runningGroup {
				bottom = 0
			}
			if entry.toolStatus && entry.toolParent == v.runningGroup {
				if h := v.steerFooterTransition(); h != nil && h.direct && h.turn == item.TurnID {
					bottom = 0
				}
			}
			if domain.ReasoningSummary(item) && v.outgoingSteerReasoning(item.ID) != nil && v.runningReasoning != item.ID {
				bottom = 0
			}
			if item.Kind == "assistant" && !v.reduceMotion {
				if stream := v.replyStreams[item.ID]; stream != nil && stream.live() && c.Now().Before(stream.revealAfter) {
					bottom = 0
				}
			}
			var bottomSig *n.Signal[float32]
			if entry.toolTitle {
				if p := v.runningProgress; p != nil && p.handoff != nil && p.handoff.Group == entry.group && p.handoff.FromFold {
					h := p.handoff
					bottomSig = n.NewSignal(8 - 4*h.SlotExtent(c.Now()))
					n.OnFrame(func(f n.Frame) bool {
						remaining := h.SlotExtent(f.Now)
						bottomSig.Set(8 - 4*remaining)
						return remaining > 0
					})
				}
				if motion := v.toolStopTransition(); motion != nil && motion.folded && motion.stop.toolGroup == entry.group {
					bottom = 4 + 4*motion.fraction(c.Now())
				}
				if h := v.steerFooterTransition(); h != nil && h.inline && h.toolGroup == entry.group {
					curFrac := h.fraction(c.Now())
					bottom = 4 + 4*curFrac
					if curFrac < 1 {
						bSig := n.NewSignal(bottom)
						bottomSig = bSig
						hh := h
						n.OnFrame(func(f n.Frame) bool {
							frac := hh.fraction(f.Now)
							bSig.Set(4 + 4*frac)
							return frac < 1
						})
					}
				}
			}
			if hasNewer && row == len(rows) && v.historyPage != nil && v.historyPage.error != "" && v.historyPage.readNewer {
				bottom = 8
				bottomSig = nil
			}
			closingReasoningBody := entry.toolParent != "" && !entry.toolStatus && domain.ReasoningSummary(entry.item) && v.closingStatusMorph(entry.toolParent) && v.leadingReasoningMorphProgress(entry.toolParent, entry.item.ID) >= 0.99
			if closingReasoningBody {
				bottom = 0
				bottomSig = nil
			}
			closingStatusTop := float32(0)
			if entry.toolStatus && v.closingStatusMorph(entry.toolParent) {
				if morph, _ := v.activeToolGroupMorph(entry.toolParent); morph != nil {
					closingStatusTop = morph.closingStatusTop(v.frameTime)
				}
			}

			outer := n.Column().Style(style.Width(style.Fill), style.Padding(0, 18, 0, 18), style.Align(style.Center))
			if item.Presentation == "compaction" || domain.ReasoningSummary(item) {
				state.process.StandaloneIndicator(outer, 0, entry.key, v.indicatorState.PrevOwner)
			}
			build := func() {
				padAttr := style.Padding(closingStatusTop, 0, bottom, 0)
				if entry.liveProcess() {
					padAttr = style.Dynamic(func() style.Attr {
						current := snapMemo.Get()
						if i := current.rowByKey[rk]; i > 0 && i < len(current.rows) && current.rows[i].footer == item.TurnID && current.rows[i].replyBefore == nil {
							return style.Padding(0, 0, transcriptTurnGap, 0)
						}
						return style.Padding(0, 0, bottom, 0)
					})
				} else if bottomSig != nil {
					bSig := bottomSig
					padAttr = style.Dynamic(func() style.Attr {
						return style.Padding(closingStatusTop, 0, bSig.Get(), 0)
					})
				}
				contentAttrs := []style.Attr{
					style.Width(style.Fill),
					style.MinWidth(0),
					style.MaxWidth(768),
					style.Gap(8),
					padAttr,
					style.Overflow(style.ClipX),
				}
				var drawTimeline func(p *n.Painter, r n.Rect)
				if entry.toolParent != "" && !entry.toolStatus {
					morphP := v.leadingReasoningMorphProgress(entry.toolParent, entry.item.ID)
					railX := toolTimelineInset*(1-morphP) + toolGlyphSlot/2 - .5
					hasNext := row < len(rows) && rows[row].toolParent == entry.toolParent && !rows[row].toolStatus
					leftPadding := float32(toolTimelineInset + toolGlyphSlot + toolTimelineGap)
					if closingReasoningBody {
						leftPadding = transcriptGlyphSlot + 6
					}
					contentAttrs = append(contentAttrs, style.Padding(0, 0, bottom, leftPadding))
					drawTimeline = func(p *n.Painter, r n.Rect) {
						border := p.Theme().Border
						if closingReasoningBody && r.H > 2 {
							p.Fill(n.Rect{X: r.X + railX, Y: r.Y, W: 1, H: r.H - 2}, border, 0)
						} else if hasNext && r.H > 20 {
							p.Fill(n.Rect{X: r.X + railX, Y: r.Y + 20, W: 1, H: r.H - 20}, border, 0)
						}
					}
					rowOpacityFn := func() float32 {
						snapCur := snapMemo.Get()
						if snapCur.projection != nil {
							disclosureFrame.Get()
							return snapCur.projection.toolGroupOpacity(entry.toolParent)
						}
						if rIdx, ok := snapCur.rowByKey[rk]; ok && rIdx > 0 && rIdx-1 < len(snapCur.rows) {
							return snapCur.rows[rIdx-1].opacity
						}
						return entry.opacity
					}
					contentAttrs = append(contentAttrs, style.Opacity(func() float32 {
						ro := rowOpacityFn()
						if ro >= 1 {
							return 1
						}
						if closingReasoningBody {
							if morph, _ := v.activeToolGroupMorph(entry.toolParent); morph != nil {
								return morph.closingBodyOpacity(c.Now())
							}
						}
						return ro
					}))
					if !v.reduceMotion && !closingReasoningBody {
						contentAttrs = append(contentAttrs, style.Y(func() float32 {
							ro := rowOpacityFn()
							if ro >= 1 {
								return 0
							}
							return -4 * (1 - ro)
						}))
					}
				}
				if (entry.group != "" || entry.toolParent == "" && !entry.restarting && item.Kind != "assistant") && entry.opacity < 1 {
					contentAttrs = append(contentAttrs, style.Opacity(entry.opacity))
				}
				content := n.Column().Style(contentAttrs...).Selectable()
				if entry.footerAfter != "" && entry.replyBefore == nil && turns[entry.footer].Status.Active() && !v.reduceMotion {
					if motion := v.motionForInput(entry.footerAfter); motion != nil && motion.footerOriginY > 0 && motion.phase == sentAnimating {
						motion.glideFooter(content)
					}
				}
				if drawTimeline != nil {
					content.Draw(drawTimeline)
				}
				if entry.footer == "" && entry.group == "" && (item.Kind == "user" || item.Kind == "assistant" || item.Kind == "command") {
					content.SelectionItem(item.ID)
					if item.Kind == "assistant" {
						content.CopyData(markdown.CopyData)
						source := "reply"
						if item.PlanProposal != nil {
							source = "plan"
						}
						v.observeQuoteSelection(content, item, source)
					}
				}
				v.sentMessagePose(content, item)
				entryKey := entry.key
				content.DrawOver(func(_ *n.Painter, r n.Rect) {
					if b := content.Bounds(); b.W > 0 {
						r = b
					}
					rowBounds[entryKey] = r
					v.captureFindRowBounds(entryKey, r)
				})
				v.historySuffixPose(content, entry)
				content.Children(func() {
					if item.Kind == conversationui.ProcessHeader {
						v.processHeader(th, state, row, item, turns[item.TurnID].Status == domain.ExecutionCompleted, func() (domain.Turn, string) {
							current := snapMemo.Get()
							if i := current.rowByKey[rk]; i > 0 && i <= len(current.rows) {
								return current.turns[item.TurnID], current.rows[i-1].item.Name
							}
							return turns[item.TurnID], item.Name
						})
					} else if v.isLiveOrdinaryFooter(entry, turns) {
						if entry.restarting {
							if motion := v.historyExit; motion != nil && motion.visualPhase.IsZero() {
								motion.visualPhase = c.Now()
							}
						}
						v.liveReplyFooter(th, &completion, func() (domain.Turn, string) {
							curSnap := snapMemo.Get()
							if rIdx, ok := curSnap.rowByKey[rk]; ok && rIdx > 0 && rIdx-1 < len(curSnap.rows) {
								curEntry := curSnap.rows[rIdx-1]
								if curEntry.restarting {
									if motion := v.historyExit; motion != nil && motion.visualPhase.IsZero() {
										motion.visualPhase = c.Now()
									}
									return domain.Turn{}, "进行中"
								}
								if curEntry.preparing != "" {
									return domain.Turn{}, curEntry.preparing
								}
								if curEntry.footer != "" {
									return curSnap.turns[curEntry.footer], ""
								}
							}
							if entry.restarting {
								return domain.Turn{}, "进行中"
							}
							if entry.preparing != "" {
								return domain.Turn{}, entry.preparing
							}
							return turns[entry.footer], ""
						})
					} else if entry.preparing != "" {
						v.homeSendStatus(th, entry.preparing)
					} else if entry.restarting {
						if motion := v.historyExit; motion != nil && motion.visualPhase.IsZero() {
							motion.visualPhase = c.Now()
						}
						v.turnFooter(th, domain.Turn{Status: "running"})
					} else if entry.replyBefore != nil {
						v.replyBeforeInputFooter(th, turns[entry.footer], entry.replyBefore)
					} else if entry.footer != "" {
						turn := turns[entry.footer]
						if turn.Status == domain.ExecutionCompleted && !v.reduceMotion {
							fade := completion.Crossfade(turn.ID, 0, 0, func(caption, elapsed string, dotAlpha float32) {
								outgoingReplyStatus(th, caption, elapsed, dotAlpha)
							})
							n.Column().Style(style.Width(style.Fill), fade).Children(func() { v.turnFooter(th, turn) })
						} else {
							if turn.Status.Active() {
								// A delegated indicator owns its own exit.
								completion = conversationui.ReplyHandoff{}
							}
							v.turnFooter(th, turn)
						}
					} else if entry.toolTitle {
						v.toolGroupTitle(th, entry, row)
					} else if entry.toolStatus {
						if entry.toolParent == v.runningGroup {
							state.process.ExpandedIndicator(outer, closingStatusTop, "", "")
						}
						v.toolGroupProgress(th, entry)
					} else if entry.toolParent != "" {
						v.toolTimelineItem(th, entry, toolTimelineInset)
					} else {
						v.item(th, item)
					}
				})
			}
			if previousInset > 0 && turns[entry.footer].Status == domain.ExecutionCompleted && !v.reduceMotion && state.FollowingEnd() {
				outer.Style(style.Overflow(style.Clip))
				h := v.transcriptContentHeight(outer, nil, false, conversationui.ReplyHandoffDuration, func() {
					n.Column().Style(style.Width(style.Fill), style.Align(style.Center)).Children(build)
				})
				h.Sync(previousInset, previousInset)
			} else {
				outer.Children(build)
			}
			})
		}
		history := n.List(listItemsFn, func(it transcriptListItem) string { return it.key }, func(it transcriptListItem, listRow n.ListRow) {
			snap := snapMemo.Peek()
			row := snap.rowByKey[it.key]
			if row <= 0 || row > len(snap.rows) || snap.rows[row-1].item.DelegationGroup == nil {
				renderRow(it, listRow)
				return
			}
			// Later delegations grow an existing card above newer replies. Keep
			// its measured height across row rebuilds and follow each delta in
			// the same layout, without a second glide pushing replies down.
			frame := n.Column().Style(style.Width(style.Fill), style.Overflow(style.Clip))
			conversationui.AnimatedContentHeight(frame, nil, true, 180*time.Millisecond, func() {
				renderRow(it, listRow)
			}).OnDelta(func(delta float32) {
				if delta != 0 && state.el != nil {
					state.el.ResetFollowBaseline()
				}
			})
		}).
			Keep(state.process.IndicatorRows).
			FollowEnd().
			SkipAnchor(func(i int) bool {
				snap := snapMemo.Peek()
				return i == 0 || i == snap.historyEndRow || snap.hasNewer && i == len(snap.rows)+1 || i > 0 && i <= len(snap.rows) && snap.rows[i-1].toolGap
			}).
			Style(
				style.Position(style.Absolute),
				style.Left(0),
				style.Right(0),
				style.Top(0),
				style.Bottom(0),
				style.Opacity(func() float32 {
					v.transcriptRev(curSID()).Get()
					return v.loadingHistoryOpacity()
				}),
			).
			Label("对话记录")

		history.Key("history:" + viewKey).
			ScrollbarInsets(style.Pad(8, 0, 8, 0)).
			IgnoreInput(func() bool {
				v.transcriptRev(curSID()).Get()
				return v.loadingBlocksComposer()
			}).
			OnScroll(func(ev n.ScrollEvent) bool {
				if p := v.historyPage; p != nil && ev.DY != 0 {
					p.direction = ev.DY
					p.directionAt = c.Now()
					v.Sync()
				}
				return false
			}).
			VirtualTextSelection(func(key string) (string, bool) {
				for _, item := range snapMemo.Peek().detail.Items {
					if item.ID == key {
						if item.Kind == "user" || item.Kind == "command" {
							return v.messageCopyText(item), true
						}
						return item.Text, true
					}
				}
				return "", false
			}).
			DrawOver(func(_ *n.Painter, r n.Rect) {
				v.historyRowBounds = rowBounds
				v.historyScrollY, _ = state.ScrollEdges()
				v.historyViewport = r
			})

		state.attach(history)
		n.Watch(state.FollowingEnd, func(atEnd, _ bool) {
			if atEnd && state.process.Deferred() {
				v.bump(v.transcriptRev(curSID()))
			}
		})
		// The window-space toolbar belongs to this transcript, including in split view.
		v.selectionQuoteOverlay(t)
		n.OnCleanup(func() {
			if state.el == history {
				v.quoteSelection = nil
				state.el = nil
			}
		})
		state.SetEndOverlayRelease(0)
		activeHistory = history
		activeState = state
		if dockEl.Valid() && history.Valid() {
			history.EndOverlay(dockEl)
		}
		n.OnCleanup(func() {
			if activeHistory == history {
				activeHistory = nil
				activeState = nil
			}
		})

		// Own the rail motion in the pane so a new page or outline index
		// can rebuild its ticks without discarding the displayed height.
		railHeight := n.NewAnimated(outlineMinHeight, n.Animation{Duration: 260 * time.Millisecond, Ease: n.EaseInOut})
		n.DynamicOn(func() uint64 {
			snap := snapMemo.Get()
			if v.loadingBlocksComposer() {
				return 0
			}
			index, hasIndex := v.Model.HistoryOutlines[v.Model.SessionID]
			var entries []outlineEntry
			if snap.projection != nil {
				entries = snap.projection.outlineEntriesFor(index, hasIndex)
			} else {
				entries = outlineEntries(snap.rows)
				if hasIndex {
					entries = mergeHistoryOutline(entries, snap.rows, index)
				}
			}
			if len(entries) < 4 {
				return 0
			}
			h := fnv.New64a()
			writeStr(h, v.Model.SessionID)
			writeInt(h, len(entries))
			for _, e := range entries {
				writeStr(h, e.ID)
				writeInt(h, e.Row)
				writeInt64(h, e.Order)
				writeStr(h, e.Prompt)
				writeStr(h, e.Reply)
			}
			sum := h.Sum64()
			if sum == 0 {
				return 1
			}
			return sum
		}, func(key uint64) {
			if key == 0 {
				railHeight.Jump(outlineMinHeight)
				return
			}
			snap := n.Untrack(snapMemo.Get)
			v.conversationOutline(railHeight, state, snap.rows, snap.projection)
		})
	})

	// 2. Conversation Toolbar (mounted ONCE, isolated from transcript streaming)
	n.Column().Key("conversation-toolbar").Style(
		style.Position(style.Absolute),
		style.Left(0),
		style.Right(0),
		style.Top(0),
		style.Height(mainToolbarHeight),
		style.Padding(0, conversationScrollbarGutter, 0, 0),
	).Label("会话顶栏").Draw(func(p *n.Painter, r n.Rect) {
		// History is clipped to its reading column, so the gutter contains
		// only the pane background and native thumb, never overflowing text.
		p.Fill(n.Rect{X: r.X, Y: r.Y, W: max(0, r.W-conversationScrollbarGutter), H: r.H}, p.Theme().Background, 0)
	}).Children(func() {
		v.toolbar(t, switchPane)
	})

	// 3. Conversation Find Bar (mounted once per find session, isolated from keystrokes)
	type desktopFindKey struct {
		find *conversationFind
		sid  string
	}
	n.DynamicOn(func() desktopFindKey {
		sig.findRev.Get()
		sid := sig.activeSessionID.Get()
		s := v.findState()
		if s.mode != findLocal || sid == "" {
			return desktopFindKey{}
		}
		return desktopFindKey{find: s, sid: sid}
	}, func(k desktopFindKey) {
		if k.find == nil || k.sid == "" {
			return
		}
		v.conversationFindBar(n.Untrack(c.Theme), func() float32 {
			if st := v.lists[k.sid]; st != nil && st.el != nil {
				if bw := st.el.Bounds().W; bw > 0 {
					return bw
				}
			}
			w := c.Size().Get().Width
			return max(0, w-navigationSidebarWidth(w))
		})
	})

	// 4. Conversation Dock (mounted ONCE, completely isolated from transcript streaming!)
	dock := n.Column().Key("conversation-dock").Style(
		style.Position(style.Absolute),
		style.Left(0),
		style.Right(0),
		style.Bottom(8),
		style.Padding(0, 18, 0, 18),
		style.Align(style.Center),
		style.Gap(8),
	).Label("会话底部面板")
	dockEl = dock
	if activeHistory != nil && activeHistory.Valid() && dock.Valid() {
		activeHistory.EndOverlay(dock)
	}
	// Return-to-latest capsule attached above the dock
	n.DynamicOn(sidFn, func(_ string) {
		n.Show(func() bool {
			v.transcriptRev(sig.activeSessionID.Get()).Get()
			return !v.loadingBlocksComposer() && activeState != nil && dock.Valid()
		}, func() {
			v.returnToLatest(t, activeState, dock)
		})
	})
	var goalDock bool
	dock.Children(func() {
		v.notice(n.Untrack(c.Theme))
		v.pending(n.Untrack(c.Theme), m.Details[m.SessionID])
		n.DynamicOn(sig.activeSessionID.Get, func(_ string) {
			v.sideChatDocked(n.Untrack(c.Theme))
		})
		n.DynamicOn(func() struct {
			key     string
			dark    bool
			blocked bool
		} {
			sig.activeSessionID.Get()
			sig.queueRev.Get()
			sig.sessionLoadRev.Get()
			return struct {
				key     string
				dark    bool
				blocked bool
			}{
				key:     v.homeSendKey(m.SessionID),
				dark:    c.Theme().Dark,
				blocked: v.loadingBlocksComposer(),
			}
		}, func(_ struct {
			key     string
			dark    bool
			blocked bool
		}) {
			goalDock = v.composer(n.Untrack(c.Theme), false)
		})
	})
	dock.Draw(func(p *n.Painter, r n.Rect) {
		width := max(0, r.W-conversationScrollbarGutter)
		bg := p.Theme().Background
		if goalDock {
			p.Fill(n.Rect{X: r.X, Y: r.Y, W: width, H: r.H + 8}, bg, 0)
			return
		}
		p.Fill(n.Rect{X: r.X, Y: r.Y + r.H, W: width, H: 8}, bg, 0)
	})
	dockSize := dock.Size()
	n.Watch(dockSize.Get, func(sz, _ n.Size) {
		if math.Abs(float64(v.dockHeight-sz.Height)) > .5 {
			v.dockHeight = sz.Height
			v.bump(sig.overlayRev)
		}
	})

	n.DynamicOn(c.Theme, func(th *n.Theme) {
		v.sessionLoadingOverlay(th)
	})
}

func (v *View) item(t *n.Theme, item domain.Item) {
	v.itemWithTitle(t, item, nil)
}

func (v *View) itemReactive(t *n.Theme, itemFn func() domain.Item) {
	initItem := n.Untrack(itemFn)
	if (initItem.Kind == "tool" && !commandItem(initItem)) || initItem.Kind == "activity" {
		v.activityItemLive(t, itemFn)
		return
	}
	v.itemWithTitle(t, initItem, nil)
}

func (v *View) itemWithTitle(t *n.Theme, item domain.Item, titleInfo *conversationui.ToolTitleInfo) {
	if domain.HookNotice(item) {
		return
	}
	if item.SystemNotice != nil && item.Presentation != "compaction" {
		v.systemNoticeItem(t, item)
		return
	}
	if item.AutoApprovalReview != nil {
		v.autoApprovalReviewCard(t, item)
		return
	}
	if item.PlanProposal != nil {
		v.proposedPlanCard(t, item)
		return
	}
	if item.DelegationGroup != nil {
		v.delegationGroupCard(t, item)
		return
	}
	if item.DelegationReport != nil {
		v.delegationReportDisclosure(t, item, domain.ContinuationMarker(item), true)
		return
	}
	if item.McpApp != nil && item.Kind != "tool" {
		v.mcpAppSurfaceCard(t, item)
		return
	}
	switch item.Kind {
	case "user", "command":
		v.historyUserMessage(t, item)
	case "assistant":
		v.assistantReply(item)
	case "tool":
		if !commandItem(item) {
			v.activityItemWithTitle(t, item, titleInfo)
			return
		}
		item.Presentation = "command"
		item = conversationui.ToolForDisplay(item)
		n.Column().Style(style.Width(style.Fill)).Children(func() {
			key := v.commandOutputKey(item.ID, "")
			display := conversationui.CommandOutputTextFor(item, titleInfo)
			hasBody := commandHasBodyText(item, display)
			openSig := v.disclosureOpenSig(key, hasBody && v.commandOpen(key))
			heading := v.activityHeadingReactive(t, item, openSig, hasBody, titleInfo)
			listRow := v.currentTranscriptRow
			heading.OnClick(func() {
				if !hasBody {
					return
				}
				if list := v.lists[v.Model.SessionID]; len(item.Parts)+len(item.Files) > 0 && list != nil && list.el != nil {
					list.el.KeepDisclosure(key, listRow.Index(), heading.Bounds().Y-list.el.Bounds().Y, !openSig.Peek(), 180*time.Millisecond)
				}
				v.Model.SetCollapsed(key, v.commandOpen(key))
				v.setDisclosureOpen(key, hasBody && v.commandOpen(key))
				v.bump(v.transcriptRev(v.Model.SessionID))
			})
			v.commandOutputWithText(t, item, heading, display, hasBody)
		})
	case "activity", "reasoning":
		v.activityItemWithTitle(t, item, titleInfo)
	case "request_result":
		v.requestResult(t, item)
	case "request":
		v.requestSource(t, item, false, v.replyStreams[item.ID])
	default:
		n.Text(item.Text).Style(style.TextColor(style.Palette.TextMuted), style.FontSize(12)).
			ContentTransition(n.ContentTransition{Animation: motionAnimation(180 * time.Millisecond)})
	}
}

func (v *View) turnFooter(t *n.Theme, turn domain.Turn) {
	v.replyFooter(t, turn, "")
}

// turnFooterReactive mounts a reply footer whose status changes crossfade
// cleanly and whose late usage / timestamp reports blend in place without
// remounting the summary row.
func (v *View) turnFooterReactive(t *n.Theme, turnFn func() domain.Turn) {
	c := n.Current()
	stateKey := func() string {
		turn := turnFn()
		st := string(turn.Status)
		if (turn.Status == "running" || turn.Status == "starting") && !v.currentPresentationConnected() {
			st = "disconnected"
		}
		if st == "starting" {
			st = "running"
		}
		return turn.ID + ":" + st + ":" + turn.StopReason
	}
	frame := n.Column().Key("reply-footer-host").Label("回复信息").Style(style.Width(style.Fill), style.MinHeight(24), style.Overflow(style.Clip))
	frame.Children(func() {
		n.DynamicOn(stateKey, func(_ string) {
			initTurn := n.Untrack(turnFn)
			replySummary := initTurn.ID != "" && (initTurn.Status == domain.ExecutionCompleted || initTurn.Status == domain.ExecutionInterrupted || initTurn.Status == domain.ExecutionAbandoned)
			if !replySummary {
				v.replyFooter(t, initTurn, "")
				return
			}
			row := replyFooterRow(string(initTurn.Status))
			if initTurn.Status != domain.ExecutionInterrupted {
				row.Style(fadeStyle(180 * time.Millisecond))
			}
			row.Children(func() {
				label := string(initTurn.Status)
				switch initTurn.Status {
				case "interrupted":
					label = "已停止"
				case "abandoned":
					label = "已结束 · 结果未确认"
				}
				v.replyFooterSummaryReactive(t, turnFn, label)
			})
		})
	})
	_ = c
}

func (v *View) replyFooterSummaryReactive(t *n.Theme, turnFn func() domain.Turn, label string) {
	c := n.Current()
	initTurn := n.Untrack(turnFn)
	copiedSig := n.NewSignal(false)
	var copyTimerCancel func()
	n.OnCleanup(func() {
		if copyTimerCancel != nil {
			copyTimerCancel()
		}
	})
	copyBtn := n.ButtonBase().Key("copy-reply:"+initTurn.ID).
		Style(style.Width(messageFooterActionWidth), style.Height(24), style.Justify(style.Start), textHoverStyle(style.Palette.TextMuted)).
		Label("复制回复").
		Tooltip(func() string {
			if copiedSig.Get() {
				return "已复制"
			}
			return "复制回复"
		})
	copyBtn.OnClick(func() {
		items := v.stoppingReplyDetail(v.Model.Details[v.Model.SessionID]).Items
		if text := messageReplyText(items, initTurn.ID, ""); text != "" {
			c.WriteClipboard(text)
			copiedSig.Set(true)
			if copyTimerCancel != nil {
				copyTimerCancel()
			}
			copyTimerCancel = c.After(2*time.Second, func() {
				copyTimerCancel = nil
				copiedSig.Set(false)
			})
		}
	})
	copyBtn.Children(func() {
		font := n.Font{Family: n.Untrack(c.Theme).Font, Size: 11, Weight: 400}
		n.Show(copiedSig, func() {
			inlineSymbol(footerCheckIcon, "回复", font, 14, style.Palette.TextMuted)
		}, func() {
			inlineSymbol(footerCopyIcon, "回复", font, 14, style.Palette.TextMuted)
		})
	})

	endedFn := func() (string, string) {
		if endedAt := turnFn().CompletedAt; endedAt != nil {
			local := endedAt.Local()
			return local.Format("15:04"), local.Format("2006-01-02 15:04:05")
		}
		return "—", "结束时间未知"
	}
	endedField := n.Text(func() string { s, _ := endedFn(); return s }).
		Label(func() string { s, _ := endedFn(); return "结束时间：" + s }).
		Tooltip(func() string { _, exact := endedFn(); return exact }).
		Style(style.FontFeatures("tnum"), style.FontSize(11), style.FixedLineHeight(20), style.TextColor(style.Palette.TextMuted))
	if initTurn.Status != domain.ExecutionInterrupted {
		endedField.ContentTransition(n.ContentTransition{Numeric: true, Animation: motionAnimation(180 * time.Millisecond)})
	}
	if initTurn.Status != domain.ExecutionCompleted && initTurn.StopReason == "" {
		n.Text(label).Label("回复状态："+label).
			Style(style.FontSize(11), style.FixedLineHeight(20), style.TextColor(style.Palette.TextMuted)).
			ContentTransition(n.ContentTransition{Animation: motionAnimation(160 * time.Millisecond)})
	}
	if !v.hasProcessSummary(initTurn.ID) {
		durField := n.Text(func() string {
			if elapsed := turnFn().DurationMS; elapsed != nil {
				seconds := *elapsed / 1000
				return fmt.Sprintf("用时 %d分%d秒", seconds/60, seconds%60)
			}
			return "用时 —"
		}).Style(style.FontFeatures("tnum"), style.FontSize(11), style.FixedLineHeight(20), style.TextColor(style.Palette.TextMuted))
		if initTurn.Status != domain.ExecutionInterrupted {
			durField.ContentTransition(n.ContentTransition{Numeric: true, Animation: motionAnimation(180 * time.Millisecond)})
		}
	}
	v.turnUsageSummaryReactive(t, turnFn, initTurn.Status != domain.ExecutionInterrupted, true)
}

// Receipt and turn status share their full native subtree, so hydration can
// replace the label without restarting row entrance or content animation.
func (v *View) replyFooter(t *n.Theme, turn domain.Turn, preparing string) {
	c := n.Current()
	if turn.StopReason == "" && v.toolStopFooter(t, turn) {
		return
	}
	if (turn.Status.Active() || preparing != "") && v.stoppingTurn(turn.ID) {
		turn.Status = domain.ExecutionInterrupted
		preparing = ""
	}
	if turn.StopReason != "" {
		turnStopNotice(t, turn)
		if turn.Presentation == "compaction" {
			return
		}
	}
	interrupted := turn.Status == domain.ExecutionInterrupted
	frameKey := "reply-footer"
	if interrupted {
		frameKey = "interrupted-reply-footer"
	}
	if turn.Retry != nil && turn.Status.Active() {
		v.turnRetryBanner(t, turn)
	}
	frame := n.Column().Key(frameKey).Label("回复信息").Style(style.Width(style.Fill), style.MinHeight(24))
	replySummary := turn.ID != "" && (turn.Status == domain.ExecutionCompleted || turn.Status == domain.ExecutionInterrupted || turn.Status == domain.ExecutionAbandoned)
	state := string(turn.Status)
	connected := v.currentPresentationConnected()
	if (turn.Status == "running" || turn.Status == "starting") && !connected {
		state = "disconnected"
	}
	activity := v.runningActivity(turn)
	standaloneCompaction := activity.compaction != "" && !v.compactionInToolSpan(v.Model.Details[v.Model.SessionID], activity.compaction)
	liveEmptyReasoning := v.runningReasoning != "" && activity.hiddenReasoning && v.activityTurn == turn.ID
	delegated := activity.sending == "" && turn.Status.Active() && ((v.runningGroup != "" && v.activityTurn == turn.ID) || liveEmptyReasoning || connected && standaloneCompaction)
	waiting := activity.sending == "" && turn.Status.Active() && connected && activity.waiting

	if h := v.steerFooterTransition(); h != nil && h.direct && h.turn == turn.ID && turn.Status.Active() && !delegated && !waiting {
		glideSig := v.bindSteerGlide(h)
		frame.Style(
			style.MinHeight(0),
			style.Height(func() style.Length { return style.Px(24 * n.EaseOut(glideSig.Get())) }),
		).Children(func() {
			n.Column().Key("natural-content").Style(style.Width(style.Fill), style.NoShrink(true), style.Position(style.Absolute), style.Left(0), style.Right(0), style.Top(0)).Children(func() {
				replyFooterRow("running").Children(func() {
					v.runningStatusGlideReactive(t, turn, glideSig, h.originY, h.originScrollY, h.originX, h.label, nil)
				})
			})
		})
		return
	}
	if preparing != "" || turn.Status == "running" || turn.Status == "starting" {
		frame.Style(style.MinHeight(0))
	}
	if preparing != "" || state == "starting" {
		state = "running"
	}
	if p := v.runningProgress; !delegated && !standaloneCompaction && !waiting && state == "running" && p != nil && p.turn == turn.ID && p.handoff != nil {
		handoff := p.handoff
		closing := p.handoffCollapse
		glidingFromTool := handoff.OriginY > 0 && !v.reduceMotion && handoff.Active(c.Now(), v.reduceMotion)
		var glideUSig *n.Signal[float32]
		if glidingFromTool {
			glideUSig = n.NewSignal(handoff.Fraction(c.Now()))
			n.OnFrame(func(f n.Frame) bool {
				if !handoff.Active(f.Now, v.reduceMotion) {
					glideUSig.Set(1)
					return false
				}
				glideUSig.Set(handoff.Fraction(f.Now))
				return true
			})
		} else {
			frame.Style(style.Overflow(style.Clip))
		}
		if glidingFromTool && handoff.FromFold {
			frame.Style(style.Height(func() style.Length { return style.Px(24 * n.EaseOut(glideUSig.Get())) }))
		} else {
			frame.Style(style.Height(24))
		}
		frame.Children(func() {
			n.Column().Key("natural-content").Style(style.Width(style.Fill), style.NoShrink(true)).Children(func() {
				replyFooterRow("running").Style(
					style.Exit(style.Opacity(0)),
					n.Animate(&n.Transition{Animation: n.Animation{Duration: steerFooterDuration, Ease: n.EaseOut}, Opacity: true}),
				).Children(func() {
					if glidingFromTool {
						v.runningStatusGlideReactive(t, turn, glideUSig, handoff.OriginY, handoff.OriginScrollY, handoff.OriginX, handoff.Label, closing)
					} else {
						v.runningStatus(t, turn)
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
	st := v.footerDelegationStateFor(turn.ID)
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
		st.wasDelegated = true
		st.delegatedOwner = currentDelegatedOwner()
		st.glideStart = time.Time{}
		st.glideOriginY = 0
		st.glideOriginScrollY = 0
		remaining := float32(0)
		if !v.reduceMotion && v.toolArrivals != nil {
			if arrival := v.toolArrivals.motions[replacement]; arrival != nil {
				progress, _ := arrival.sample(c.Now())
				remaining = 1 - progress
			}
		}
		base := float32(24)
		if h := v.steerFooterTransition(); h != nil && h.direct && h.turn == turn.ID {
			base *= h.fraction(c.Now())
		}
		frame.Style(style.Overflow(style.Clip), style.Height(base*remaining))
		return
	}
	if delegated || waiting {
		st.wasDelegated = true
		st.delegatedOwner = currentDelegatedOwner()
		st.glideStart = time.Time{}
		st.glideOriginY = 0
		st.glideOriginScrollY = 0
	}

	duration := 180 * time.Millisecond
	if interrupted {
		duration = 0
	}
	// The footer can remount between the turn snapshot and the next
	// caption update. Retain the takeover until its label has settled.
	fh, _ := v.activeIndicatorHandoff("turn-footer:" + turn.ID)
	sameSlotTakeover := fh != nil && !delegated && !waiting
	if !delegated && !waiting && st.delegatedOwner != "" {
		prevOwner := st.delegatedOwner
		st.delegatedOwner = ""
		if state == "running" {
			if rowKey, ok := strings.CutPrefix(prevOwner, "compaction:"); ok {
				if !v.reduceMotion {
					st.glideStart = c.Now()
					st.glideOriginY = v.historyRowBounds[rowKey].Y
					st.glideOriginScrollY = v.historyScrollY
					st.glideFromLabel = "正在压缩上下文"
				} else {
					sameSlotTakeover = true
				}
			} else if id, ok := strings.CutPrefix(prevOwner, "reasoning:"); ok {
				// An empty reasoning item can disappear in the same update
				// that inserts the first visible reply below it.
				moved := false
				for _, item := range v.Model.Details[v.Model.SessionID].Items {
					if item.ID == id || item.ID == activity.item && item.Kind == "assistant" {
						moved = !domain.HistorySpacer(item)
						if moved {
							break
						}
					}
				}
				if moved && !v.reduceMotion {
					st.glideStart = c.Now()
					st.glideOriginY = v.historyRowBounds[id].Y
					st.glideOriginScrollY = v.historyScrollY
					st.glideFromLabel = fh.FromLabel()
					if st.glideFromLabel == "" {
						st.glideFromLabel = "正在思考"
					}
				} else {
					sameSlotTakeover = true
				}
			}
		}
	}
	if !delegated && !waiting && state == "running" && !st.glideStart.IsZero() {
		elapsed := c.Now().Sub(st.glideStart)
		if elapsed < conversationui.IndicatorGlideDuration && !v.reduceMotion {
			glideStart := st.glideStart
			originY, originScrollY, fromLabel := st.glideOriginY, st.glideOriginScrollY, st.glideFromLabel
			u0 := max(0, min(1, float32(elapsed)/float32(conversationui.IndicatorGlideDuration)))
			glideUSig := n.NewSignal(u0)
			n.OnFrame(func(f n.Frame) bool {
				if v.reduceMotion {
					glideUSig.Set(1)
					st.glideStart = time.Time{}
					return false
				}
				el := f.Now.Sub(glideStart)
				if el >= conversationui.IndicatorGlideDuration {
					glideUSig.Set(1)
					st.glideStart = time.Time{}
					return false
				}
				glideUSig.Set(max(0, min(1, float32(el)/float32(conversationui.IndicatorGlideDuration))))
				return true
			})
			frame.Style(style.MinHeight(0), style.Height(func() style.Length {
				return style.Px(24 * n.EaseOut(glideUSig.Get()))
			})).Children(func() {
				n.Column().Key("natural-content").Style(style.Width(style.Fill), style.NoShrink(true)).Children(func() {
					replyFooterRow("running").Style(
						style.Exit(style.Opacity(0)),
						n.Animate(&n.Transition{Animation: n.Animation{Duration: steerFooterDuration, Ease: n.EaseOut}, Opacity: true}),
					).Children(func() {
						v.runningStatusGlideReactive(t, turn, glideUSig, originY, originScrollY, 0, fromLabel, nil)
					})
				})
			})
			return
		}
		st.glideStart = time.Time{}
		st.glideOriginY = 0
		st.glideOriginScrollY = 0
		st.glideFromLabel = ""
		sameSlotTakeover = true
	}
	frame.Style(style.Overflow(style.Clip))
	if turn.Failure != nil && turn.Status == domain.ExecutionFailed {
		v.turnFailureCard(t, turn)
	}
	visible := !delegated && !waiting
	initiallyVisible := (!st.wasDelegated || sameSlotTakeover) && visible
	v.transcriptContentHeight(frame, func() bool { return visible }, initiallyVisible, duration, func() {
		row := replyFooterRow(state)
		if sameSlotTakeover {
			row.Style(
				style.Exit(style.Opacity(0)),
				n.Animate(&n.Transition{Animation: n.Animation{Duration: steerFooterDuration, Ease: n.EaseOut}, Opacity: true}),
			)
		} else if !interrupted {
			row.Style(fadeStyle(180 * time.Millisecond))
		}
		row.Children(func() {
			if delegated || waiting {
				return
			}
			if preparing != "" {
				v.progressStatus(t, runningActivity{label: preparing}, nil)
				return
			}
			if state == "disconnected" {
				n.Text("暂时无法查看回复进度").Style(style.FontSize(11), style.FixedLineHeight(20), style.TextColor(style.Palette.TextMuted))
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
				v.replyFooterSummary(t, turn, nil, label)
			} else if turn.Status == "running" || turn.Status == "starting" {
				v.runningStatus(t, turn, sameSlotTakeover)
			} else {
				ink := style.Palette.TextMuted
				if turn.Status == domain.ExecutionFailed {
					ink = style.Palette.Danger
				}
				n.Text(label).Style(style.FontSize(11), style.FixedLineHeight(20), style.TextColor(ink)).
					ContentTransition(n.ContentTransition{Animation: motionAnimation(160 * time.Millisecond)})
				if turn.Status == domain.ExecutionFailed && turn.UsageLimit != nil && turn.UsageLimit.ResetAt != nil && !turn.UsageLimit.ResetAt.IsZero() {
					resetText := "预计 " + turn.UsageLimit.ResetAt.Local().Format("15:04") + " 恢复"
					n.Text(resetText).Style(style.FontFeatures("tnum"), style.FontSize(11), style.FixedLineHeight(20), style.TextColor(style.Palette.TextMuted))
				}
				if turn.Status == domain.ExecutionFailed && turn.Error != "" && turn.UsageLimit == nil && turn.Failure == nil {
					n.Text(turn.Error).Style(style.FontSize(11), style.FixedLineHeight(20), style.TextColor(style.Palette.Danger), style.SingleLine(true), style.MaxWidth(480), fadeStyle(160*time.Millisecond)).Tooltip(turn.Error)
				}
			}
			if !replySummary && !turn.Status.Active() && turn.DurationMS != nil {
				n.Textf("%.1f 秒", float64(*turn.DurationMS)/1000).Style(style.FontFeatures("tnum"), style.FontSize(11), style.FixedLineHeight(20), style.TextColor(style.Palette.TextMuted))
			}
			if !replySummary && !turn.Status.Active() && conversationui.HasTurnUsage(turn) {
				v.turnUsageSummary(t, turn, false, false)
			}
		})
	})
}

const (
	replyFooterHeight  = 24
	steerSummaryHeight = replyFooterHeight
	transcriptTurnGap  = 32
)

func (v *View) replyBeforeInputFooter(t *n.Theme, turn domain.Turn, boundary *replyBoundary) {
	frame := n.Column().Key("reply-footer").Label("回复信息").Style(style.Width(style.Fill), style.MinHeight(steerSummaryHeight), style.Overflow(style.Clip))
	if boundary.pending {
		return
	}
	if h := v.steerFooterTransition(); h != nil && !h.direct && h.input == boundary.inputID {
		u := v.bindSteerGlide(h)
		if h.inline {
			frame.Style(style.MinHeight(0), style.Height(func() style.Length { return style.Px(steerSummaryHeight * n.EaseOut(u.Get())) }))
		}
		// Leave the first half of the glide clear of overlapping text.
		actions := func() float32 { return n.EaseOut(max(0, 2*u.Get()-1)) }
		frame.Children(func() {
			summary := replyFooterRow("reply-before-input").Style(n.LiveOpacity(actions)).IgnoreInput(true)
			if h.keepProgress {
				// Grow the actual summary above the live row so end following
				// lifts the previous reply in the same layout pass.
				summary.Style(style.MinHeight(0), style.Height(func() style.Length {
					return style.Px((steerSummaryHeight + transcriptTurnGap) * n.EaseOut(u.Get()))
				}))
			}
			summary.Children(func() {
				v.replyFooterSummary(t, turn, boundary, "")
			})
			if h.keepProgress {
				replyFooterRow("running").IgnoreInput(true).Children(func() { v.runningStatus(t, turn, true) })
			}
		})
		if h.keepProgress {
			return
		}
		running := replyFooterRow("running").Style(style.Position(style.Absolute), style.Top(steerSummaryHeight), style.Left(0)).IgnoreInput(true)
		running.Children(func() {
			v.runningStatusGlideReactive(t, turn, u, h.originY, h.originScrollY, h.originX, h.label, nil)
		})
		return
	}
	v.transcriptContentHeight(frame, func() bool { return true }, true, steerFooterDuration, func() {
		replyFooterRow("reply-before-input").Children(func() { v.replyFooterSummary(t, turn, boundary, "") })
	})
}

func replyFooterRow(state string) n.Element {
	return n.Row().Key("state:"+state).Style(style.Width(style.Fill), style.Wrap(true), style.Gap(messageFooterGap), style.MinHeight(replyFooterHeight), style.Align(style.Baseline))
}

func (v *View) replyFooterSummary(t *n.Theme, turn domain.Turn, boundary *replyBoundary, label string) {
	c := n.Current()
	before := ""
	endedAt, elapsed := turn.CompletedAt, turn.DurationMS
	if boundary != nil {
		before = boundary.inputID
		endedAt, elapsed = boundary.end, nil
		if endedAt != nil && (endedAt.IsZero() || turn.StartedAt != nil && !endedAt.After(*turn.StartedAt)) {
			endedAt = nil
		}
		if endedAt != nil && boundary.start != nil && !boundary.start.IsZero() && !endedAt.Before(*boundary.start) {
			ms := endedAt.Sub(*boundary.start).Milliseconds()
			elapsed = &ms
		}
	}
	metricText := func(text string) n.Element {
		field := n.Text(text).Style(style.FontFeatures("tnum"), style.FontSize(11), style.FixedLineHeight(20), style.TextColor(style.Palette.TextMuted))
		if boundary == nil && turn.Status != domain.ExecutionInterrupted {
			field.ContentTransition(n.ContentTransition{Numeric: true, Animation: motionAnimation(180 * time.Millisecond)})
		}
		return field
	}

	copiedSig := n.NewSignal(false)
	var copyTimerCancel func()
	n.OnCleanup(func() {
		if copyTimerCancel != nil {
			copyTimerCancel()
		}
	})

	copyBtn := n.ButtonBase().Key("copy-reply:"+turn.ID+before).
		Style(style.Width(messageFooterActionWidth), style.Height(24), style.Justify(style.Start), textHoverStyle(style.Palette.TextMuted)).
		Label("复制回复").
		Tooltip(func() string {
			if copiedSig.Get() {
				return "已复制"
			}
			return "复制回复"
		})
	copyBtn.OnClick(func() {
		items := v.stoppingReplyDetail(v.Model.Details[v.Model.SessionID]).Items
		if text := messageReplyText(items, turn.ID, before); text != "" {
			c.WriteClipboard(text)
			copiedSig.Set(true)
			if copyTimerCancel != nil {
				copyTimerCancel()
			}
			copyTimerCancel = c.After(2*time.Second, func() {
				copyTimerCancel = nil
				copiedSig.Set(false)
			})
		}
	})
	copyBtn.Children(func() {
		n.DynamicOn(copiedSig.Get, func(copied bool) {
			glyph, tip := footerCopyIcon, "复制回复"
			if copied {
				glyph, tip = footerCheckIcon, "已复制"
			}
			inlineSymbol(glyph, "回复", n.Font{Family: n.Untrack(c.Theme).Font, Size: 11, Weight: 400}, 14, style.Palette.TextMuted).
				Label(tip).
				Style(fadeStyle(100 * time.Millisecond))
		})
	})

	forking := boundary == nil && v.historyExit != nil && !v.historyExit.in.Restart && v.historyExit.in.SessionID == v.Model.SessionID &&
		v.historyExit.anchorKey == "turn-footer:"+turn.ID
	initSpinning := false
	var spinDelay time.Duration
	if forking && v.historyExit.phase == historyDispatched {
		delay := v.historyExit.started.Add(350 * time.Millisecond).Sub(c.Now())
		if delay <= 0 {
			initSpinning = true
		} else {
			spinDelay = delay
		}
	}
	spinningSig := n.NewSignal(initSpinning)
	if spinDelay > 0 {
		cancelSpin := c.After(spinDelay, func() {
			spinningSig.Set(true)
		})
		n.OnCleanup(cancelSpin)
	}

	detail := v.Model.Details[v.Model.SessionID]
	fork := n.ButtonBase().Key("fork:"+turn.ID+before).
		Style(style.Width(messageFooterActionWidth), style.Height(24), style.Justify(style.Start), textHoverStyle(style.Palette.TextMuted))
	if boundary != nil {
		fork.Label("轮次中途无法分叉").Tooltip("只支持在轮次边界分叉").Disabled(true)
	} else {
		caps := v.Model.RunReadiness().Capabilities
		reason := detail.ForkTurnRestriction(turn, caps)
		tooltip := "从这里分叉"
		if reason != "" {
			tooltip = reason
		}
		fork.Label(func() string {
			if spinningSig.Get() {
				return "正在创建分叉"
			}
			return "从这里分叉"
		}).Tooltip(func() string {
			if spinningSig.Get() {
				return "正在创建分叉"
			}
			return tooltip
		}).Disabled(reason != "" || !v.historyReady(detail.Session) || !caps.Fork || v.historyBusy[v.Model.SessionID] || forking)
		fork.OnClick(func() {
			v.forkSession(v.Model.Details[v.Model.SessionID].Session, turn.ID)
			v.Sync()
		})
	}
	fork.Children(func() {
		font := n.Font{Family: n.Untrack(c.Theme).Font, Size: 11, Weight: 400}
		n.Show(spinningSig, func() {
			serviceSpinner("回复", font, style.Palette.TextMuted).Label("正在创建分叉")
		}, func() {
			inlineSymbol(footerForkIcon, "回复", font, 14, style.Palette.TextMuted)
		})
	})

	ended, exact := "—", "结束时间未知"
	if endedAt != nil {
		local := endedAt.Local()
		ended = local.Format("15:04")
		exact = local.Format("2006-01-02 15:04:05")
	}
	metricText(ended).Label("结束时间：" + ended).Tooltip(exact)
	if boundary == nil && turn.Status != domain.ExecutionCompleted && turn.StopReason == "" {
		n.Text(label).Label("回复状态："+label).
			Style(style.FontSize(11), style.FixedLineHeight(20), style.TextColor(style.Palette.TextMuted)).
			ContentTransition(n.ContentTransition{Animation: motionAnimation(160 * time.Millisecond)})
	}
	duration := "用时 —"
	if elapsed != nil {
		seconds := *elapsed / 1000
		duration = fmt.Sprintf("用时 %d分%d秒", seconds/60, seconds%60)
	}
	if !v.hasProcessSummary(turn.ID) {
		metricText(duration)
	}
	if boundary == nil {
		v.turnUsageSummary(t, turn, turn.Status != domain.ExecutionInterrupted, true)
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
		if !r.AutoApproving && r.State.AwaitingResolution() {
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
						v.bump(v.signals().requestsRev)
					}
					break
				}
			}
		}
	}}) {
		state.busy = false
	}
	v.Sync()
}

func (v *View) submit() { v.sendMessage(false) }

func (v *View) sendMessage(steer bool) {
	if phase := v.currentConnectionPhase(); phase != app.ConnectionIdle || v.localHandoff() != "" {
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
			v.bump(v.signals().branchRev)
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
		v.Sync()
		return
	}
	v.dismissSubmissionFailure("")
	if method != "session.submit" {
		v.submitActive(in, method, turn)
		v.Sync()
		return
	}
	v.submitNewTurn(in, n.Rect{})
	v.splitRoot().Sync()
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
		v.Sync()
		return
	}
	v.dismissSubmissionFailure("")
	v.submitNewTurn(in, source)
	v.splitRoot().Sync()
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
		v.Saver.QueueEncoded(state)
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
		v.Model.SetCollapsed(s.ID, false)
		v.devices = false
		v.Sync()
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
			run := func() {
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
				v.Sync()
			}
			if root := v.splitRoot(); root != nil && root.sig != nil && root.sig.uiCtx != nil {
				root.sig.uiCtx.Batch(run)
				return
			}
			run()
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

func raised(t *n.Theme) style.Color {
	if t != nil && t.Dark {
		return style.Hex("#2d2d2d")
	}
	return style.Hex("#ffffff")
}

func questionBodyHeight() float32 {
	c := n.Current()
	h := c.Size().Peek().Height
	return min(240, h*.28)
}
