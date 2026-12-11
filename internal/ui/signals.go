package ui

import (
	"fmt"
	"hash/fnv"
	"math"
	"slices"
	"time"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/domain"
)

type syncableWindow interface {
	Sync()
}

// appearanceSnap captures the appearance preferences that drive theme, typography,
// zoom and motion effects. Comparable so Signal.Set wakes readers only on change.
type appearanceSnap struct {
	Appearance          string
	InterfaceFont       string
	CodeFont            string
	ReplySize           int
	InterfaceZoom       float32
	ReduceMotion        bool
	CollapseLatestTools bool
}

// sessionRowSignals holds fine-grained per-session navigation row signals so
// streaming or status changes in session A never wake session B or sidebarRev.
type sessionRowSignals struct {
	title     *n.Signal[string]
	status    *n.Signal[domain.ExecutionState]
	unread    *n.Signal[bool]
	attention *n.Signal[bool]
	running   *n.Signal[bool]
	muted     *n.Signal[bool]
	badge     *n.Signal[string]
	sublabel  *n.Signal[string]
}

// streamItemSignals feeds markdown.Stream(sig.text, sig.done, &opts) directly.
// Streaming token appends update only text (and updatedAt) without touching
// transcriptRev, sidebarRev, composerRev, or any other feature signal.
type streamItemSignals struct {
	text      *n.Signal[string]
	done      *n.Signal[bool]
	updatedAt *n.Signal[time.Time]
}

type boundStringField struct {
	sig  *n.Signal[string]
	ptr  *string
	last string
}

type boundBoolField struct {
	sig  *n.Signal[bool]
	ptr  *bool
	last bool
}

// viewSignals is the fine-grained reactive backbone owned by a View.
// Always access via v.signals() so zero-value/test Views never nil-panic.
type viewSignals struct {
	// Navigation & route
	route              *n.Signal[string]
	activeSessionID    *n.Signal[string]
	activeSessionSel   *n.Selector[string]
	secondarySessionID *n.Signal[string]
	focusSecondary     *n.Signal[bool]
	activeWorkspaceID  *n.Signal[string]
	activeDeviceID     *n.Signal[string]
	sidebarOpen        *n.Signal[bool]
	sidebarRev         *n.Signal[uint64]

	// Per-session & per-item fine-grained signals
	sessionRows    map[string]*sessionRowSignals
	streamItems    map[string]*streamItemSignals
	transcriptRevs map[string]*n.Signal[uint64]

	// Feature-scoped signals
	composerRev   *n.Signal[uint64]
	mentionRev    *n.Signal[uint64]
	queueRev      *n.Signal[uint64]
	headerRev     *n.Signal[uint64]
	bannerRev     *n.Signal[uint64]
	inspectorOpen *n.Signal[bool]
	inspectorTab  *n.Signal[string]
	inspectorRev  *n.Signal[uint64]
	artideckRev   *n.Signal[uint64]
	findRev       *n.Signal[uint64]
	searchOpen    *n.Signal[bool]
	searchRev     *n.Signal[uint64]
	branchOpen    *n.Signal[bool]
	branchRev     *n.Signal[uint64]
	overlayRev    *n.Signal[uint64]
	undoToastRev  *n.Signal[uint64]

	// Subpage & domain slice revision signals
	devicesRev         *n.Signal[uint64]
	tailnetRev         *n.Signal[uint64]
	skillsRev          *n.Signal[uint64]
	hooksRev           *n.Signal[uint64]
	schedulesRev       *n.Signal[uint64]
	archivesRev        *n.Signal[uint64]
	workspaceEditorRev *n.Signal[uint64]
	welcomeRev         *n.Signal[uint64]
	quotaRev           *n.Signal[uint64]
	feedbackRev        *n.Signal[uint64]
	importRev          *n.Signal[uint64]
	toolsRev           *n.Signal[uint64]
	sideChatRev        *n.Signal[uint64]
	requestsRev        *n.Signal[uint64]
	orchestrationRev   *n.Signal[uint64]

	// Appearance & zoom
	appearanceSig *n.Signal[appearanceSnap]
	zoomToastSig  *n.Signal[string]

	// Window-level scroll capture delegates (MyGo 1.0 ScrollEvent)
	imagePreviewScroll  func(n.ScrollEvent) bool
	artideckScrollOwner func(n.ScrollEvent) bool

	// Popups, dialogs, and pointer-backed form fields
	menuOpenSigs    map[string]*n.Signal[bool]
	dialogOpenSigs  map[string]*n.Signal[bool]
	stringFieldSigs map[string]*boundStringField
	boolFieldSigs   map[string]*boundBoolField

	// Previous fingerprints for selective invalidation in View.Sync
	initialized         bool
	lastSidebarHash     uint64
	lastTranscriptHash  map[string]uint64
	lastComposerHash    uint64
	lastMentionHash     uint64
	lastQueueHash       uint64
	lastHeaderHash      uint64
	lastBannerHash      uint64
	lastInspectorHash   uint64
	lastArtideckHash    uint64
	lastFindHash        uint64
	lastSearchHash      uint64
	lastBranchHash      uint64
	lastOverlayHash     uint64
	lastDevicesHash     uint64
	lastTailnetHash     uint64
	lastSkillsHash      uint64
	lastHooksHash       uint64
	lastSchedulesHash   uint64
	lastArchivesHash    uint64
	lastWorkspaceEdHash uint64
	lastWelcomeHash     uint64
	lastQuotaHash       uint64
	lastFeedbackHash    uint64
	lastImportHash      uint64
	lastToolsHash       uint64
	lastSideChatHash    uint64
	lastRequestsHash    uint64
	lastOrchHash        uint64
	lastUndoToastSeq    uint64
	lastSettingsHash    uint64
	lastTerminalHash    uint64
}

func newViewSignals() *viewSignals {
	activeSessionID := n.NewSignal("")
	return &viewSignals{
		route:              n.NewSignal("home"),
		activeSessionID:    activeSessionID,
		activeSessionSel:   n.NewSelector(activeSessionID),
		secondarySessionID: n.NewSignal(""),
		focusSecondary:     n.NewSignal(false),
		activeWorkspaceID:  n.NewSignal(""),
		activeDeviceID:     n.NewSignal(""),
		sidebarOpen:        n.NewSignal(true),
		sidebarRev:         n.NewSignal(uint64(0)),

		sessionRows:    map[string]*sessionRowSignals{},
		streamItems:    map[string]*streamItemSignals{},
		transcriptRevs: map[string]*n.Signal[uint64]{},

		composerRev:   n.NewSignal(uint64(0)),
		mentionRev:    n.NewSignal(uint64(0)),
		queueRev:      n.NewSignal(uint64(0)),
		headerRev:     n.NewSignal(uint64(0)),
		bannerRev:     n.NewSignal(uint64(0)),
		inspectorOpen: n.NewSignal(false),
		inspectorTab:  n.NewSignal(""),
		inspectorRev:  n.NewSignal(uint64(0)),
		artideckRev:   n.NewSignal(uint64(0)),
		findRev:       n.NewSignal(uint64(0)),
		searchOpen:    n.NewSignal(false),
		searchRev:     n.NewSignal(uint64(0)),
		branchOpen:    n.NewSignal(false),
		branchRev:     n.NewSignal(uint64(0)),
		overlayRev:    n.NewSignal(uint64(0)),
		undoToastRev:  n.NewSignal(uint64(0)),

		devicesRev:         n.NewSignal(uint64(0)),
		tailnetRev:         n.NewSignal(uint64(0)),
		skillsRev:          n.NewSignal(uint64(0)),
		hooksRev:           n.NewSignal(uint64(0)),
		schedulesRev:       n.NewSignal(uint64(0)),
		archivesRev:        n.NewSignal(uint64(0)),
		workspaceEditorRev: n.NewSignal(uint64(0)),
		welcomeRev:         n.NewSignal(uint64(0)),
		quotaRev:           n.NewSignal(uint64(0)),
		feedbackRev:        n.NewSignal(uint64(0)),
		importRev:          n.NewSignal(uint64(0)),
		toolsRev:           n.NewSignal(uint64(0)),
		sideChatRev:        n.NewSignal(uint64(0)),
		requestsRev:        n.NewSignal(uint64(0)),
		orchestrationRev:   n.NewSignal(uint64(0)),

		appearanceSig: n.NewSignal(appearanceSnap{
			Appearance:          "system",
			ReplySize:           14,
			InterfaceZoom:       1,
			CollapseLatestTools: true,
		}),
		zoomToastSig: n.NewSignal(""),

		menuOpenSigs:       map[string]*n.Signal[bool]{},
		dialogOpenSigs:     map[string]*n.Signal[bool]{},
		stringFieldSigs:    map[string]*boundStringField{},
		boolFieldSigs:      map[string]*boundBoolField{},
		lastTranscriptHash: map[string]uint64{},
	}
}

// signals lazily initializes and returns v's reactive backbone so zero-value
// and test Views never nil-panic.
func (v *View) signals() *viewSignals {
	if v == nil {
		return newViewSignals()
	}
	if v.sig == nil {
		v.sig = newViewSignals()
	}
	return v.sig
}

func (v *View) sessionRowSig(id string) *sessionRowSignals {
	s := v.signals()
	row := s.sessionRows[id]
	if row == nil {
		row = &sessionRowSignals{
			title:     n.NewSignal(""),
			status:    n.NewSignal(domain.ExecutionState("")),
			unread:    n.NewSignal(false),
			attention: n.NewSignal(false),
			running:   n.NewSignal(false),
			muted:     n.NewSignal(false),
			badge:     n.NewSignal(""),
			sublabel:  n.NewSignal(""),
		}
		s.sessionRows[id] = row
	}
	return row
}

// streamItemKey returns the canonical per-item streaming signal key.
func streamItemKey(sessionID, itemID string) string {
	return sessionID + "\x00" + itemID
}

func (v *View) streamItemSig(key string) *streamItemSignals {
	s := v.signals()
	item := s.streamItems[key]
	if item == nil {
		item = &streamItemSignals{
			text:      n.NewSignal(""),
			done:      n.NewSignal(false),
			updatedAt: n.NewSignal(time.Time{}),
		}
		s.streamItems[key] = item
	}
	return item
}

func (v *View) transcriptRev(sessionID string) *n.Signal[uint64] {
	s := v.signals()
	rev := s.transcriptRevs[sessionID]
	if rev == nil {
		rev = n.NewSignal(uint64(0))
		s.transcriptRevs[sessionID] = rev
	}
	return rev
}

func (v *View) menuOpenSignal(key string) *n.Signal[bool] {
	s := v.signals()
	sig := s.menuOpenSigs[key]
	if sig == nil {
		initial := false
		if v != nil && v.menuOpen != nil {
			initial = v.menuOpen[key]
		}
		sig = n.NewSignal(initial)
		s.menuOpenSigs[key] = sig
	}
	return sig
}

func (v *View) dialogOpenSignal(key string) *n.Signal[bool] {
	s := v.signals()
	sig := s.dialogOpenSigs[key]
	if sig == nil {
		sig = n.NewSignal(false)
		s.dialogOpenSigs[key] = sig
	}
	return sig
}

// stringSignal returns a signal synced two-way with ptr without recreating the
// signal or dropping input focus when Sync runs.
func (v *View) stringSignal(key string, ptr *string) *n.Signal[string] {
	s := v.signals()
	entry := s.stringFieldSigs[key]
	val := ""
	if ptr != nil {
		val = *ptr
	}
	if entry == nil {
		entry = &boundStringField{
			sig:  n.NewSignal(val),
			ptr:  ptr,
			last: val,
		}
		s.stringFieldSigs[key] = entry
	} else {
		entry.ptr = ptr
		if ptr != nil && val != entry.last {
			entry.last = val
			entry.sig.Set(val)
		}
	}
	if ptr != nil && n.Current() != nil {
		n.Watch(entry.sig.Get, func(next, _ string) {
			if entry.ptr != nil {
				*entry.ptr = next
				entry.last = next
			}
		})
	}
	return entry.sig
}

// boolSignal returns a signal synced two-way with ptr.
func (v *View) boolSignal(key string, ptr *bool) *n.Signal[bool] {
	s := v.signals()
	entry := s.boolFieldSigs[key]
	val := false
	if ptr != nil {
		val = *ptr
	}
	if entry == nil {
		entry = &boundBoolField{
			sig:  n.NewSignal(val),
			ptr:  ptr,
			last: val,
		}
		s.boolFieldSigs[key] = entry
	} else {
		entry.ptr = ptr
		if ptr != nil && val != entry.last {
			entry.last = val
			entry.sig.Set(val)
		}
	}
	if ptr != nil && n.Current() != nil {
		n.Watch(entry.sig.Get, func(next, _ bool) {
			if entry.ptr != nil {
				*entry.ptr = next
				entry.last = next
			}
		})
	}
	return entry.sig
}

func (v *View) setImagePreviewScroll(fn func(n.ScrollEvent) bool) {
	v.splitRoot().signals().imagePreviewScroll = fn
}

func (v *View) setArtideckScrollOwner(fn func(n.ScrollEvent) bool) {
	v.splitRoot().signals().artideckScrollOwner = fn
}

// capturePost captures the active window's c.Post function when the root view
// mounts so background goroutines can safely mutate state and Sync on the UI thread.
func (v *View) capturePost() {
	if v == nil {
		return
	}
	if c := n.Current(); c != nil {
		v.postFn = c.Post
	}
}

// post schedules fn on the UI thread (from background goroutines) and then Syncs.
func (v *View) post(fn func()) {
	if v == nil {
		if fn != nil {
			fn()
		}
		return
	}
	run := func() {
		if fn != nil {
			fn()
		}
		v.Sync()
	}
	if v.postFn != nil {
		v.postFn(run)
		return
	}
	if v.nativeWindow != nil && !v.nativeWindow.IsDestroyed() {
		v.nativeWindow.Update(func() {
			if !v.nativeWindow.IsDestroyed() {
				run()
			}
		})
		return
	}
	run()
}

// postSync schedules a View.Sync on the UI thread.
func (v *View) postSync() {
	v.post(nil)
}

// notify synchronizes reactive signals after an in-thread state mutation.
func (v *View) notify() {
	if v == nil {
		return
	}
	v.Sync()
}

// bump increments the given revision signals. When called inside an event
// handler, c.Post, c.After, or window.Update, MyGo 1.0 automatically batches
// all signal updates before flushing reactive effects.
func (v *View) bump(sigs ...*n.Signal[uint64]) {
	for _, sig := range sigs {
		if sig != nil {
			sig.Set(sig.Peek() + 1)
		}
	}
}

func (v *View) syncSettings() {
	if v == nil || v.settings == nil {
		return
	}
	if sw, ok := any(v.settings).(syncableWindow); ok {
		sw.Sync()
		return
	}
	if v.settings.window != nil && !v.settings.window.IsDestroyed() {
		v.settings.window.Invalidate()
	}
}

func (v *View) syncRemoteTerminal() {
	if v == nil || v.remoteTerminal == nil {
		return
	}
	if sw, ok := any(v.remoteTerminal).(syncableWindow); ok {
		sw.Sync()
		return
	}
	v.remoteTerminal.Invalidate()
}

func (v *View) currentRoute() string {
	if v == nil {
		return "home"
	}
	if v.welcome != nil {
		return "welcome"
	}
	if v.devices {
		return "devices"
	}
	if v.workspaceEditor != nil {
		return "workspace-editor"
	}
	if v.schedules != nil && v.schedules.open {
		return "schedules"
	}
	if v.archive != nil && v.archive.open {
		return "archives"
	}
	if v.Model != nil && v.Model.SessionID != "" {
		return "session"
	}
	return "home"
}

func (v *View) appearanceSnapshot() appearanceSnap {
	snap := appearanceSnap{
		Appearance:          "system",
		ReplySize:           14,
		InterfaceZoom:       1,
		CollapseLatestTools: true,
	}
	if v == nil {
		return snap
	}
	if v.Model != nil {
		p := v.Model.Preferences
		if p.Appearance != "" {
			snap.Appearance = p.Appearance
		}
		snap.InterfaceFont = p.InterfaceFont
		snap.CodeFont = p.CodeFont
		if p.ReplySize > 0 {
			snap.ReplySize = p.ReplySize
		}
		if p.InterfaceZoom > 0 {
			snap.InterfaceZoom = p.InterfaceZoom
		}
		snap.ReduceMotion = v.reduceMotion || p.ReduceMotion
		snap.CollapseLatestTools = p.CollapseLatestTools
	} else {
		snap.ReduceMotion = v.reduceMotion
	}
	return snap
}

func (v *View) syncBoundFieldsLocked(s *viewSignals) {
	for _, entry := range s.stringFieldSigs {
		if entry == nil || entry.ptr == nil {
			continue
		}
		curSig := entry.sig.Peek()
		curPtr := *entry.ptr
		if curSig != entry.last && curPtr == entry.last {
			*entry.ptr = curSig
			entry.last = curSig
		} else if curPtr != entry.last {
			entry.last = curPtr
			entry.sig.Set(curPtr)
		}
	}
	for _, entry := range s.boolFieldSigs {
		if entry == nil || entry.ptr == nil {
			continue
		}
		curSig := entry.sig.Peek()
		curPtr := *entry.ptr
		if curSig != entry.last && curPtr == entry.last {
			*entry.ptr = curSig
			entry.last = curSig
		} else if curPtr != entry.last {
			entry.last = curPtr
			entry.sig.Set(curPtr)
		}
	}
}

// Sync reconciles View + Model state into fine-grained reactive signals.
// Only signals whose underlying state slice actually changed are updated;
// streaming text growth on an existing assistant/reasoning item updates ONLY
// that item's streamItemSignals without bumping transcriptRev, sidebarRev,
// composerRev, headerRev, inspectorRev, overlayRev, or waking secondary windows.
func (v *View) Sync() {
	if v == nil {
		return
	}
	s := v.signals()
	var wakeSettings, wakeTerminal bool

	{
		v.syncBoundFieldsLocked(s)

		// 1. Appearance & zoom toast
		appSnap := v.appearanceSnapshot()
		s.appearanceSig.Set(appSnap)
		if v.interfaceZoomToast {
			v.interfaceZoomToast = false
			s.zoomToastSig.Set(fmt.Sprintf("缩放 %.0f%%", appSnap.InterfaceZoom*100))
		}

		// 2. Route & navigation scalars
		s.route.Set(v.currentRoute())
		if v.Model != nil {
			m := v.Model
			s.activeSessionID.Set(m.SessionID)
			s.secondarySessionID.Set(m.SecondarySessionID)
			s.focusSecondary.Set(m.FocusSecondary)
			s.activeWorkspaceID.Set(m.WorkspaceID)
			s.activeDeviceID.Set(m.ActiveConnection)
			s.sidebarOpen.Set(!m.SidebarCollapsed)
			s.inspectorOpen.Set(m.Inspectors[m.SessionID])
			s.inspectorTab.Set(m.InspectorLayout.Selected)
		}
		s.searchOpen.Set(v.searchOpen)
		s.branchOpen.Set(v.branchOpen)

		// 3. Per-session row signals (NEVER bumps sidebarRev on streaming/status change)
		if v.Model != nil {
			v.syncSessionRowsLocked(s)
		}

		// 4. Per-item streaming signals & per-session transcript structural revs
		if v.Model != nil {
			v.syncTranscriptsLocked(s)
		}

		// 5. Selective feature revision hashes
		bumpIfChanged := func(prev *uint64, next uint64, sig *n.Signal[uint64]) {
			if !s.initialized {
				*prev = next
				return
			}
			if *prev != next {
				*prev = next
				sig.Set(sig.Peek() + 1)
			}
		}

		bumpIfChanged(&s.lastSidebarHash, v.hashSidebar(), s.sidebarRev)
		bumpIfChanged(&s.lastComposerHash, v.hashComposer(), s.composerRev)
		bumpIfChanged(&s.lastMentionHash, v.hashMention(), s.mentionRev)
		bumpIfChanged(&s.lastQueueHash, v.hashQueue(), s.queueRev)
		bumpIfChanged(&s.lastHeaderHash, v.hashHeader(), s.headerRev)
		bumpIfChanged(&s.lastBannerHash, v.hashBanner(), s.bannerRev)
		bumpIfChanged(&s.lastInspectorHash, v.hashInspector(), s.inspectorRev)
		bumpIfChanged(&s.lastArtideckHash, v.hashArtideck(), s.artideckRev)
		bumpIfChanged(&s.lastFindHash, v.hashFind(), s.findRev)
		bumpIfChanged(&s.lastSearchHash, v.hashSearch(), s.searchRev)
		bumpIfChanged(&s.lastBranchHash, v.hashBranch(), s.branchRev)
		bumpIfChanged(&s.lastOverlayHash, v.hashOverlay(), s.overlayRev)
		bumpIfChanged(&s.lastDevicesHash, v.hashDevices(), s.devicesRev)
		bumpIfChanged(&s.lastTailnetHash, v.hashTailnet(), s.tailnetRev)
		bumpIfChanged(&s.lastSkillsHash, v.hashSkills(), s.skillsRev)
		bumpIfChanged(&s.lastHooksHash, v.hashHooks(), s.hooksRev)
		bumpIfChanged(&s.lastSchedulesHash, v.hashSchedules(), s.schedulesRev)
		bumpIfChanged(&s.lastArchivesHash, v.hashArchives(), s.archivesRev)
		bumpIfChanged(&s.lastWorkspaceEdHash, v.hashWorkspaceEditor(), s.workspaceEditorRev)
		bumpIfChanged(&s.lastWelcomeHash, v.hashWelcome(), s.welcomeRev)
		bumpIfChanged(&s.lastQuotaHash, v.hashQuota(), s.quotaRev)
		bumpIfChanged(&s.lastFeedbackHash, v.hashFeedback(), s.feedbackRev)
		bumpIfChanged(&s.lastImportHash, v.hashImport(), s.importRev)
		bumpIfChanged(&s.lastToolsHash, v.hashTools(), s.toolsRev)
		bumpIfChanged(&s.lastSideChatHash, v.hashSideChat(), s.sideChatRev)
		bumpIfChanged(&s.lastRequestsHash, v.hashRequests(), s.requestsRev)
		bumpIfChanged(&s.lastOrchHash, v.hashOrchestration(), s.orchestrationRev)

		undoKey := uint64(0)
		if v.undoToast != nil {
			undoKey = v.undoToast.id
		}
		if s.initialized && s.lastUndoToastSeq != undoKey {
			s.undoToastRev.Set(s.undoToastRev.Peek() + 1)
		}
		s.lastUndoToastSeq = undoKey

		// Decoupled secondary windows: only wake when their relevant slice changed.
		settingsHash := v.hashSettingsWindow()
		if s.initialized && settingsHash != s.lastSettingsHash {
			wakeSettings = true
		}
		s.lastSettingsHash = settingsHash

		terminalHash := v.hashRemoteTerminalWindow()
		if s.initialized && terminalHash != s.lastTerminalHash {
			wakeTerminal = true
		}
		s.lastTerminalHash = terminalHash

		s.initialized = true
	}

	if v.secondary != nil {
		v.secondary.Sync()
	}
	if wakeSettings {
		v.syncSettings()
	}
	if wakeTerminal {
		v.syncRemoteTerminal()
	}
}

func (v *View) syncSessionRowsLocked(s *viewSignals) {
	m := v.Model
	reqCounts := map[string]int{}
	for _, r := range m.Snapshot.PendingRequests {
		if r.State == "" || r.State == domain.RequestPending {
			reqCounts[r.SessionID]++
		}
	}
	for _, sess := range m.Snapshot.Sessions {
		row := v.sessionRowSig(sess.ID)
		title := sess.Title
		if title == "" {
			title = "未命名会话"
		}
		unread := sess.Completion != nil && sess.Completion.Unread && !sess.Completion.Pending
		if !unread {
			if c, ok := m.CompletedReplies[sess.ID]; ok && c.Unread {
				unread = true
			}
		}
		att := reqCounts[sess.ID] > 0 || sess.Status.NeedsRecovery()
		running := sess.Status.Active()
		muted := m.SessionMuted(sess.ID)
		badge := ""
		if nReq := reqCounts[sess.ID]; nReq > 0 {
			badge = fmt.Sprintf("%d", nReq)
		}
		sublabel := sess.GitBranch

		row.title.Set(title)
		row.status.Set(sess.Status)
		row.unread.Set(unread)
		row.attention.Set(att)
		row.running.Set(running)
		row.muted.Set(muted)
		row.badge.Set(badge)
		row.sublabel.Set(sublabel)
	}
}

func isStreamingTextKind(kind string) bool {
	return kind == "assistant" || kind == "reasoning"
}

func (v *View) syncTranscriptsLocked(s *viewSignals) {
	m := v.Model
	now := time.Now()
	for sid, detail := range m.Details {
		// 1. Update per-item streaming signals directly for assistant/reasoning items.
		for i := range detail.Items {
			it := &detail.Items[i]
			if !isStreamingTextKind(it.Kind) {
				continue
			}
			key := streamItemKey(sid, it.ID)
			sig := v.streamItemSig(key)
			if sig.text.Peek() != it.Text {
				sig.text.Set(it.Text)
				sig.updatedAt.Set(now)
			}
			sig.done.Set(it.Final)
		}

		// 2. Structural fingerprint excludes streaming Text of assistant/reasoning items.
		h := v.hashTranscriptStructure(sid, &detail)
		prev, existed := s.lastTranscriptHash[sid]
		s.lastTranscriptHash[sid] = h
		if s.initialized && (!existed || prev != h) {
			rev := v.transcriptRev(sid)
			rev.Set(rev.Peek() + 1)
		}
	}
}

func (v *View) hashTranscriptStructure(sid string, d *domain.SessionDetail) uint64 {
	h := fnv.New64a()
	writeBool(h, d.HasLoadedHistory())
	writeBool(h, d.HasMore)
	writeInt64(h, d.CompactedThrough)
	writeInt(h, len(d.Items))
	for i := range d.Items {
		it := &d.Items[i]
		writeStr(h, it.ID)
		writeStr(h, it.Kind)
		writeStr(h, it.TurnID)
		writeStr(h, it.Status)
		writeStr(h, it.Name)
		writeStr(h, it.Phase)
		writeStr(h, it.Presentation)
		writeBool(h, it.Final)
		writeBool(h, it.Truncated)
		writeInt64(h, it.Order)
		writeInt(h, len(it.Files))
		writeInt(h, len(it.Agents))
		writeInt(h, len(it.Questions))
		writeInt(h, len(it.Attachments))
		writeInt(h, len(it.Parts))
		writeInt(h, len(it.CommandActions))
		writeInt(h, len(it.SearchResults))
		writeInt(h, len(it.Locations))
		writeBool(h, it.ExitCode != nil)
		if it.ExitCode != nil {
			writeInt(h, *it.ExitCode)
		}
		writeBool(h, it.PlanProposal != nil)
		writeBool(h, it.SystemNotice != nil)
		writeBool(h, it.DelegationGroup != nil)
		writeBool(h, it.DelegationReport != nil)
		writeBool(h, it.McpApp != nil)
		writeBool(h, it.AutoApprovalReview != nil)
		if it.AutoApprovalReview != nil {
			writeStr(h, it.AutoApprovalReview.Status)
		}
		// Non-streaming items hash their text so edits/tool outputs still refresh the row.
		if !isStreamingTextKind(it.Kind) {
			writeStr(h, it.Text)
		}
	}
	writeInt(h, len(d.Turns))
	for i := range d.Turns {
		t := &d.Turns[i]
		writeStr(h, t.ID)
		writeStr(h, string(t.Status))
		writeStr(h, t.Error)
		writeStr(h, t.StopReason)
		writeBool(h, t.Retry != nil)
		writeBool(h, t.Failure != nil)
		writeBool(h, t.UsageLimit != nil)
		writeBool(h, t.DurationMS != nil)
	}
	writeInt(h, len(d.Requests))
	for i := range d.Requests {
		r := &d.Requests[i]
		writeStr(h, r.ID)
		writeStr(h, string(r.State))
		writeInt64(h, r.Revision)
	}
	writeBool(h, d.Plan != nil)
	if d.Plan != nil {
		writeStr(h, d.Plan.TurnID)
		writeStr(h, d.Plan.Explanation)
		writeInt(h, len(d.Plan.Steps))
		for _, st := range d.Plan.Steps {
			writeStr(h, st.Text)
			writeStr(h, st.Status)
		}
	}
	writeInt(h, len(d.Works))
	writeInt(h, len(d.DelegatedChildren))
	if v.Model != nil {
		if edit, ok := v.Model.HistoryEdits[sid]; ok {
			writeStr(h, edit.ItemID)
			writeStr(h, edit.OperationID)
			writeStr(h, edit.SubmittedText)
		}
		if act, ok := v.Model.HistoryActions[sid]; ok {
			writeStr(h, act.OperationID)
			writeStr(h, act.ItemID)
			writeBool(h, act.Restart)
		}
		writeBool(h, v.Model.FoldToolHistory[sid])
		writeBool(h, v.Model.Collapsed[sid])
	}
	writeBool(h, v.historyExit != nil)
	writeBool(h, v.historyBusy[sid])
	writeBool(h, v.historyInFlight[sid])
	writeBool(h, v.sessionReloads[sid] != nil)
	writeBool(h, v.quoteHighlight != nil)
	return h.Sum64()
}

func (v *View) hashSidebar() uint64 {
	h := fnv.New64a()
	writeStr(h, v.sidebarDeviceFilter)
	writeBool(h, v.sidebarNeedsExpanded)
	writeBool(h, v.sidebarRunningExpanded)
	writeBool(h, v.rename != nil)
	writeBool(h, v.navigationDrag != nil)
	writeStr(h, v.navigationSaveError)
	writeInt(h, len(v.collapsedWorkspaces))
	writeInt(h, len(v.collapsedGroups))
	writeInt(h, len(v.archiveChanges))
	if m := v.Model; m != nil {
		writeBool(h, m.SidebarCollapsed)
		writeFloat32(h, m.SidebarWidth)
		writeInt(h, len(m.Snapshot.Workspaces))
		for _, w := range m.Snapshot.Workspaces {
			writeStr(h, w.ID)
			writeStr(h, w.DeviceID)
			writeStr(h, w.Name)
			writeBool(h, w.Archived)
			writeInt64(h, w.Revision)
		}
		// Only session structural membership/order/archived state — NOT streaming status!
		writeInt(h, len(m.Snapshot.Sessions))
		for _, s := range m.Snapshot.Sessions {
			writeStr(h, s.ID)
			writeStr(h, s.WorkspaceID)
			writeBool(h, s.Archived)
		}
		writeStr(h, string(m.Navigation.Grouping))
		writeInt(h, len(m.Navigation.Pinned))
		for _, p := range m.Navigation.Pinned {
			writeStr(h, p.SessionID)
		}
		writeInt(h, len(m.Navigation.Workspaces))
		for _, wn := range m.Navigation.Workspaces {
			writeStr(h, wn.WorkspaceID)
			writeInt(h, len(wn.Sessions))
		}
		writeInt(h, len(m.Connections))
		for _, c := range m.Connections {
			writeStr(h, c.ID)
			writeStr(h, c.Name)
		}
	}
	return h.Sum64()
}

func (v *View) hashComposer() uint64 {
	h := fnv.New64a()
	writeInt(h, int(v.runMenu))
	writeBool(h, v.permissionOpen)
	writeStr(h, v.draftSaveError)
	writeStr(h, v.composerEditID)
	writeInt(h, len(v.attachmentUploading))
	writeInt(h, len(v.attachmentPreparing))
	writeInt(h, len(v.submissionCheckError))
	writeBool(h, v.quoteSelection != nil)
	if m := v.Model; m != nil {
		key := m.DraftKey()
		writeStr(h, key)
		writeStr(h, m.Drafts[key])
		writeInt(h, len(m.Attachments[key]))
		writeInt(h, len(m.DraftSkills[key]))
		writeStr(h, m.PromptSuggestions[m.SessionID])
		cfg := m.Config()
		writeStr(h, cfg.Model)
		writeStr(h, cfg.Effort)
		writeStr(h, cfg.Permission)
		writeBool(h, cfg.Plan)
		writeBool(h, cfg.Fast)
		writeBool(h, m.Connected)
		writeStr(h, string(m.Readiness.State))
		writeInt(h, len(m.Readiness.Models))
		writeInt(h, len(m.Pending))
		writeInt(h, len(m.UncertainSubmissions))
		if m.SessionID != "" {
			for _, s := range m.Snapshot.Sessions {
				if s.ID == m.SessionID {
					writeStr(h, string(s.Status))
					writeBool(h, s.Archived)
					writeBool(h, s.ContextChanged)
					writeStr(h, s.HarnessID)
					break
				}
			}
		}
	}
	return h.Sum64()
}

func (v *View) hashMention() uint64 {
	h := fnv.New64a()
	writeBool(h, v.fileMention != nil)
	if v.fileMention != nil {
		writeStr(h, v.fileMention.query)
		writeInt(h, v.fileMention.selected)
		writeInt(h, int(v.fileMention.phase))
		writeInt(h, len(v.fileMention.results.Files))
		writeInt(h, len(v.fileMention.sessions))
		writeInt(h, len(v.fileMention.skills))
	}
	return h.Sum64()
}

func (v *View) hashQueue() uint64 {
	h := fnv.New64a()
	writeBool(h, v.queueDrag != nil)
	writeInt(h, len(v.queueCommands))
	if m := v.Model; m != nil && m.SessionID != "" {
		writeBool(h, m.QueueExpanded[m.SessionID])
		if d, ok := m.Details[m.SessionID]; ok {
			writeInt64(h, d.Queue.Revision)
			writeBool(h, d.Queue.Paused)
			writeStr(h, d.Queue.Reason)
			writeInt(h, len(d.Queue.Items))
			for _, it := range d.Queue.Items {
				writeStr(h, it.ID)
				writeStr(h, string(it.State))
				writeStr(h, it.Input.Text)
			}
		}
		if ed, ok := m.QueueEdits[m.SessionID]; ok {
			writeStr(h, ed.ID)
			writeInt64(h, ed.Revision)
			writeStr(h, ed.Displaced)
		}
	}
	return h.Sum64()
}

func (v *View) hashHeader() uint64 {
	h := fnv.New64a()
	writeInt(h, len(v.navHistory))
	writeInt(h, v.navHistoryIdx)
	writeBool(h, v.rename != nil)
	writeInt(h, len(v.titleRegen))
	if m := v.Model; m != nil {
		writeStr(h, m.SessionID)
		writeStr(h, m.WorkspaceID)
		writeStr(h, m.SecondarySessionID)
		writeBool(h, m.FocusSecondary)
		writeBool(h, m.SidebarCollapsed)
		writeBool(h, m.Inspectors[m.SessionID])
		for _, s := range m.Snapshot.Sessions {
			if s.ID == m.SessionID {
				writeStr(h, s.Title)
				writeBool(h, s.TitleGenerating)
				writeInt64(h, s.TitleRevision)
				writeStr(h, string(s.Status))
				writeStr(h, s.GitBranch)
				writeBool(h, s.Archived)
				break
			}
		}
		for _, w := range m.Snapshot.Workspaces {
			if w.ID == m.WorkspaceID {
				writeStr(h, w.Name)
				break
			}
		}
	}
	return h.Sum64()
}

func (v *View) hashBanner() uint64 {
	h := fnv.New64a()
	writeStr(h, v.draftSaveError)
	writeStr(h, v.navigationSaveError)
	writeStr(h, v.pathNotice.text)
	if m := v.Model; m != nil {
		writeBool(h, m.Connected)
		writeStr(h, string(m.ConnectionPhase))
		writeStr(h, m.ConnectionError)
		writeStr(h, m.Error)
		writeStr(h, string(m.Readiness.State))
		writeStr(h, m.Readiness.Error)
	}
	return h.Sum64()
}

func (v *View) hashInspector() uint64 {
	h := fnv.New64a()
	writeBool(h, v.inspectorWide)
	writeBool(h, v.resizingInspector)
	writeInt(h, len(v.changes))
	writeInt(h, len(v.embeddedTerminals))
	writeUint64(h, v.diffLocateSequence)
	if m := v.Model; m != nil {
		writeBool(h, m.Inspectors[m.SessionID])
		writeStr(h, m.InspectorLayout.Selected)
		writeStr(h, m.InspectorLayout.First)
		writeBool(h, m.InspectorLayout.Joined)
		writeFloat32(h, m.InspectorWidth)
		writeFloat32(h, m.InspectorSplitHeight)
		writeBool(h, m.InspectorRailHidden)
		writeInt(h, len(m.InspectorLayout.Groups))
		for _, g := range m.InspectorLayout.Groups {
			writeStr(h, g.Selected)
			writeInt(h, len(g.Views))
		}
	}
	return h.Sum64()
}

func (v *View) hashArtideck() uint64 {
	h := fnv.New64a()
	writeInt(h, len(v.artideckDevices))
	writeBool(h, v.artideckStage != nil)
	writeBool(h, v.artideckLibrary != nil)
	return h.Sum64()
}

func (v *View) hashFind() uint64 {
	h := fnv.New64a()
	if m := v.Model; m != nil {
		if f := v.finds[m.SessionID]; f != nil {
			writeInt(h, int(f.mode))
			writeStr(h, f.query)
			writeInt(h, f.current)
			writeInt(h, f.total)
			writeInt(h, len(f.entries))
		}
	}
	return h.Sum64()
}

func (v *View) hashSearch() uint64 {
	h := fnv.New64a()
	writeBool(h, v.searchOpen)
	writeStr(h, v.searchText)
	writeStr(h, v.searchSent)
	writeStr(h, v.searchCursor)
	writeUint64(h, v.searchRequest)
	writeInt(h, v.searchPending)
	writeInt(h, v.searchFailed)
	writeStr(h, v.searchProblem)
	writeInt(h, len(v.searchResults))
	return h.Sum64()
}

func (v *View) hashBranch() uint64 {
	h := fnv.New64a()
	writeBool(h, v.branchOpen)
	writeStr(h, v.branchSearch)
	writeInt(h, len(v.branchCheckouts))
	writeInt(h, len(v.gitLoads))
	if m := v.Model; m != nil {
		for _, key := range sortedMapKeys(m.GitStatuses) {
			st := m.GitStatuses[key]
			writeStr(h, key)
			writeStr(h, st.Branch)
			writeStr(h, st.Head)
			writeBool(h, st.Applicable)
			writeInt(h, len(st.Branches))
		}
	}
	return h.Sum64()
}

func (v *View) hashOverlay() uint64 {
	h := fnv.New64a()
	writeBool(h, v.directoryPicker != nil)
	writeBool(h, v.attachmentPreview != nil)
	writeBool(h, v.imageMarkupModal != nil)
	writeBool(h, v.migrationModal != nil)
	writeBool(h, v.workerUpdateConfirm != nil)
	writeBool(h, v.remoteWorkspaceOpen)
	writeBool(h, v.workspaceCreation != nil)
	writeBool(h, v.importCompletion != nil)
	writeBool(h, v.portForward != nil)
	writeBool(h, v.sshHostKey != nil)
	writeBool(h, v.sshTerminal != nil)
	writeBool(h, v.globalSidebar != nil)
	writeFloat32(h, v.dockHeight)
	writeBool(h, v.returnToLatestVisible)
	return h.Sum64()
}

func (v *View) hashDevices() uint64 {
	h := fnv.New64a()
	writeBool(h, v.devices)
	writeStr(h, v.deviceSelected)
	writeBool(h, v.deviceList)
	writeStr(h, v.deviceTab)
	writeStr(h, v.deviceSearch)
	writeBool(h, v.deviceProfile != nil)
	writeBool(h, v.sshAgents != nil)
	writeInt(h, int(v.sshCheck))
	writeStr(h, v.sshError)
	writeStr(h, v.sshRequest)
	writeInt(h, len(v.devicePower))
	writeInt(h, len(v.agentSignIns))
	writeInt(h, len(v.servicePreparations))
	writeInt(h, len(v.workerMigrations))
	writeInt(h, len(v.deviceStorageStates))
	writeBool(h, v.deviceConnectionSave != nil)
	if m := v.Model; m != nil {
		writeStr(h, m.ActiveConnection)
		writeStr(h, m.LocalDeviceName)
		writeBool(h, m.Connected)
		writeStr(h, string(m.ConnectionPhase))
		writeStr(h, m.ConnectionError)
		writeInt(h, len(m.Connections))
		for _, c := range m.Connections {
			writeStr(h, c.ID)
			writeStr(h, c.Name)
			writeStr(h, c.DeviceID)
			writeStr(h, c.SSH.Target)
		}
		writeInt(h, len(m.DeviceStates))
		writeInt(h, len(m.DevicePaths))
		writeBool(h, m.DeviceHealth != nil)
		writeInt(h, len(m.PortForwards))
	}
	return h.Sum64()
}

func (v *View) hashTailnet() uint64 {
	h := fnv.New64a()
	writeBool(h, v.tailnet != nil)
	writeStr(h, v.sshTailnetPeer)
	if m := v.Model; m != nil {
		tn := m.Tailnet
		writeStr(h, tn.State)
		writeStr(h, tn.Hostname)
		writeStr(h, tn.Network)
		writeStr(h, tn.Address)
		writeStr(h, tn.Error)
		writeBool(h, tn.Authorizing)
		writeInt(h, len(tn.Peers))
		for _, p := range tn.Peers {
			writeStr(h, p.ID)
			writeStr(h, p.Name)
			writeStr(h, p.Address)
			writeBool(h, p.Online)
			writeBool(h, p.Measurement != nil)
		}
	}
	return h.Sum64()
}

func (v *View) hashSkills() uint64 {
	h := fnv.New64a()
	writeInt(h, len(v.skillManagement))
	writeBool(h, v.skillReturn != nil)
	return h.Sum64()
}

func (v *View) hashHooks() uint64 {
	h := fnv.New64a()
	writeInt(h, len(v.hookManagement))
	return h.Sum64()
}

func (v *View) hashSchedules() uint64 {
	h := fnv.New64a()
	writeBool(h, v.schedules != nil)
	if v.schedules != nil {
		writeBool(h, v.schedules.open)
	}
	return h.Sum64()
}

func (v *View) hashArchives() uint64 {
	h := fnv.New64a()
	writeBool(h, v.archive != nil)
	if v.archive != nil {
		writeBool(h, v.archive.open)
	}
	writeInt(h, len(v.archiveChanges))
	writeInt(h, len(v.archivePolicyPending))
	return h.Sum64()
}

func (v *View) hashWorkspaceEditor() uint64 {
	h := fnv.New64a()
	writeBool(h, v.workspaceEditor != nil)
	if v.workspaceEditor != nil {
		writeStr(h, v.workspaceEditor.Tab)
		writeStr(h, v.workspaceEditor.Workspace.ID)
		writeStr(h, v.workspaceEditor.Workspace.Name)
		writeStr(h, v.workspaceEditor.Error)
		writeBool(h, v.workspaceEditor.Busy)
		writeInt(h, len(v.workspaceEditor.Workspace.Folders))
	}
	return h.Sum64()
}

func (v *View) hashWelcome() uint64 {
	h := fnv.New64a()
	writeBool(h, v.welcome != nil)
	if m := v.Model; m != nil {
		writeBool(h, m.FirstRun)
	}
	return h.Sum64()
}

func (v *View) hashQuota() uint64 {
	h := fnv.New64a()
	if m := v.Model; m != nil && m.Quota != nil {
		writeInt(h, len(m.Quota.Entries))
		for _, key := range sortedMapKeys(m.Quota.Entries) {
			e := m.Quota.Entries[key]
			writeStr(h, key)
			if e != nil {
				writeBool(h, e.Loading)
				writeStr(h, e.Error)
				writeBool(h, e.Snapshot != nil)
				writeInt64(h, e.LastSuccessAt.UnixNano())
			}
		}
	}
	return h.Sum64()
}

func (v *View) hashFeedback() uint64 {
	h := fnv.New64a()
	writeBool(h, v.feedback != nil)
	writeInt(h, len(v.feedbackStatuses))
	writeStr(h, v.feedbackStatusID)
	writeStr(h, v.feedbackPinnedID)
	writeStr(h, v.feedbackObservedError)
	if m := v.Model; m != nil {
		writeInt(h, len(m.Feedbacks))
		for _, f := range m.Feedbacks {
			writeStr(h, f.ID)
			writeStr(h, f.Title)
			writeStr(h, f.Body)
		}
	}
	return h.Sum64()
}

func (v *View) hashImport() uint64 {
	h := fnv.New64a()
	writeBool(h, v.conversationImport != nil)
	writeBool(h, v.importCompletion != nil)
	return h.Sum64()
}

func (v *View) hashTools() uint64 {
	h := fnv.New64a()
	writeInt(h, len(v.workspaceTools))
	writeInt(h, len(v.toolServices))
	return h.Sum64()
}

func (v *View) hashSideChat() uint64 {
	h := fnv.New64a()
	writeInt(h, len(v.sideChats))
	writeBool(h, v.pendingSideChatFork != nil)
	return h.Sum64()
}

func (v *View) hashRequests() uint64 {
	h := fnv.New64a()
	writeInt(h, len(v.requestActionsState))
	writeInt(h, len(v.contextInputs))
	if m := v.Model; m != nil {
		writeInt(h, len(m.Snapshot.PendingRequests))
		for _, r := range m.Snapshot.PendingRequests {
			writeStr(h, r.ID)
			writeStr(h, r.SessionID)
			writeStr(h, string(r.State))
			writeInt64(h, r.Revision)
		}
	}
	return h.Sum64()
}

func (v *View) hashOrchestration() uint64 {
	h := fnv.New64a()
	writeInt(h, len(v.workPanels))
	writeUint64(h, v.delegatedHighlightSeq)
	if m := v.Model; m != nil {
		writeInt(h, len(m.WorkDetails))
		writeBool(h, m.OrchestrationPolicy != nil)
		writeInt(h, len(m.OrchestrationPolicies))
	}
	return h.Sum64()
}

func (v *View) hashSettingsWindow() uint64 {
	h := fnv.New64a()
	if m := v.Model; m != nil {
		p := m.Preferences
		writeStr(h, p.Appearance)
		writeStr(h, p.InterfaceFont)
		writeStr(h, p.CodeFont)
		writeStr(h, p.TerminalFont)
		writeInt(h, p.TerminalFontSize)
		writeInt(h, p.ReplySize)
		writeFloat32(h, p.InterfaceZoom)
		writeBool(h, p.ReduceMotion)
		writeBool(h, p.CollapseLatestTools)
		writeInt(h, p.HistoryPageRounds)
		writeStr(h, p.DefaultEditor)
		writeStr(h, p.Shortcuts.Send)
		writeStr(h, p.Shortcuts.Newline)
		writeBool(h, p.Notifications != nil)
		if p.Notifications != nil {
			writeBool(h, p.Notifications.Enabled)
			writeBool(h, p.Notifications.Foreground)
			writeBool(h, p.Notifications.Completed)
			writeBool(h, p.Notifications.Attention)
			writeBool(h, p.Notifications.Failed)
			writeBool(h, p.Notifications.Sound)
		}
		writeBool(h, m.Snapshot.ArchivePolicy != nil)
		if m.Snapshot.ArchivePolicy != nil {
			writeInt(h, m.Snapshot.ArchivePolicy.Days)
			writeInt64(h, m.Snapshot.ArchivePolicy.Revision)
		}
		writeInt(h, len(m.Connections))
		writeInt(h, len(m.ArchivePolicyChanges))
	}
	return h.Sum64()
}

func (v *View) hashRemoteTerminalWindow() uint64 {
	h := fnv.New64a()
	if m := v.Model; m != nil {
		p := m.Preferences
		writeStr(h, p.Appearance)
		writeStr(h, p.TerminalFont)
		writeInt(h, p.TerminalFontSize)
		writeStr(h, p.CodeFont)
		writeInt(h, len(m.Connections))
		for _, c := range m.Connections {
			writeStr(h, c.ID)
			writeStr(h, c.Name)
			writeStr(h, c.DeviceID)
			writeStr(h, c.SSH.Target)
		}
		writeInt(h, len(m.PortForwards))
	}
	return h.Sum64()
}

// Compact FNV-1a write helpers (zero heap allocations).
func writeStr(h interface{ Write([]byte) (int, error) }, s string) {
	var sep [1]byte
	sep[0] = 0xff
	_, _ = h.Write(sep[:])
	if len(s) > 0 {
		_, _ = h.Write([]byte(s))
	}
}

func writeBool(h interface{ Write([]byte) (int, error) }, b bool) {
	var buf [1]byte
	if b {
		buf[0] = 1
	}
	_, _ = h.Write(buf[:])
}

func writeInt(h interface{ Write([]byte) (int, error) }, v int) {
	writeUint64(h, uint64(v))
}

func writeInt64(h interface{ Write([]byte) (int, error) }, v int64) {
	writeUint64(h, uint64(v))
}

func writeFloat32(h interface{ Write([]byte) (int, error) }, v float32) {
	writeUint64(h, uint64(math.Float32bits(v)))
}

func writeUint64(h interface{ Write([]byte) (int, error) }, v uint64) {
	var buf [8]byte
	buf[0] = byte(v)
	buf[1] = byte(v >> 8)
	buf[2] = byte(v >> 16)
	buf[3] = byte(v >> 24)
	buf[4] = byte(v >> 32)
	buf[5] = byte(v >> 40)
	buf[6] = byte(v >> 48)
	buf[7] = byte(v >> 56)
	_, _ = h.Write(buf[:])
}

func sortedMapKeys[V any](m map[string]V) []string {
	if len(m) == 0 {
		return nil
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
