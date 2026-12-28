//go:build ios || android

package main

import (
	"fmt"
	"hash"
	"hash/fnv"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/domain"
)

// mobileAppearanceSnap captures the appearance preferences that drive theme,
// typography, zoom, and motion effects. Comparable so Signal.Set wakes readers
// only on actual changes.
type mobileAppearanceSnap struct {
	Appearance          string
	InterfaceFont       string
	CodeFont            string
	ReplySize           int
	InterfaceZoom       float32
	ReduceMotion        bool
	ProcessMode         app.ProcessMode
	CollapseLatestTools bool
}

// mobileSessionRowSignals holds fine-grained per-session row signals so
// streaming or status updates in one session never rebuild sibling rows or
// wake sessionsRev.
type mobileSessionRowSignals struct {
	title     *ui.Signal[string]
	status    *ui.Signal[domain.ExecutionState]
	unread    *ui.Signal[bool]
	attention *ui.Signal[bool]
	running   *ui.Signal[bool]
	muted     *ui.Signal[bool]
	badge     *ui.Signal[string]
	sublabel  *ui.Signal[string]
}

// mobileStreamItemSignals feeds markdown.Stream(sig.text, sig.done, &opts)
// directly. Streaming token appends update only text (and updatedAt) without
// bumping transcriptRev, sessionsRev, composerRev, headerRev, or any other
// feature revision signal.
type mobileStreamItemSignals struct {
	text      *ui.Signal[string]
	done      *ui.Signal[bool]
	seen      bool
	updatedAt *ui.Signal[time.Time]
}

type mobileBoundStringField struct {
	sig  *ui.Signal[string]
	ptr  *string
	last string
}

type mobileBoundBoolField struct {
	sig  *ui.Signal[bool]
	ptr  *bool
	last bool
}

// mobileSignals is the fine-grained reactive backbone shared by mobileShared
// and all pooled *mobileApp instances. Always access via a.signals() so
// zero-value and test mobileApps never nil-panic.
type mobileSignals struct {
	// Granular feature & domain revision signals
	sessionsRev   *ui.Signal[uint64]
	devicesRev    *ui.Signal[uint64]
	timingRev     *ui.Signal[uint64]
	signInRev     *ui.Signal[uint64]
	settingsRev   *ui.Signal[uint64]
	detailRev     *ui.Signal[uint64]
	headerRev     *ui.Signal[uint64]
	composerRev   *ui.Signal[uint64]
	keyboardRev   *ui.Signal[uint64]
	queueRev      *ui.Signal[uint64]
	mentionRev    *ui.Signal[uint64]
	requestsRev   *ui.Signal[uint64]
	reviewRev     *ui.Signal[uint64]
	artideckRev   *ui.Signal[uint64]
	terminalRev   *ui.Signal[uint64]
	findRev       *ui.Signal[uint64]
	schedulesRev  *ui.Signal[uint64]
	skillsRev     *ui.Signal[uint64]
	hooksRev      *ui.Signal[uint64]
	archiveRev    *ui.Signal[uint64]
	padLayoutRev  *ui.Signal[uint64]
	overlayRev    *ui.Signal[uint64]
	toastRev      *ui.Signal[uint64]
	appearanceSig *ui.Signal[mobileAppearanceSnap]

	// Scalar navigation & selection signals
	focusedDeviceID   *ui.Signal[string]
	activeSessionID   *ui.Signal[string]
	activeSessionSel  *ui.Selector[string]
	parallelSessionID *ui.Signal[string]
	activeWorkspaceID *ui.Signal[string]
	wide              *ui.Signal[bool]
	padRoute          *ui.Signal[string]
	padInspectorOpen  *ui.Signal[bool]
	padInspectorTab   *ui.Signal[string]

	// Per-session fine-grained row signals (keyed by deviceID + sessionID)
	sessionRows map[string]*mobileSessionRowSignals

	// Two-way pointer-backed form field signals
	stringFieldSigs map[string]*mobileBoundStringField
	boolFieldSigs   map[string]*mobileBoundBoolField

	// Captured UI-thread context and dispatcher (c.Post inside Tester or mounted window)
	postMu sync.Mutex
	uiCtx  *ui.Context
	postFn func(func())

	// Previous fingerprints for selective invalidation in Sync()
	initialized       bool
	lastSessionsHash  uint64
	lastDevicesHash   uint64
	lastTimingHash    uint64
	lastSignInHash    uint64
	lastSettingsHash  uint64
	lastDetailHash    uint64
	lastHeaderHash    uint64
	lastComposerHash  uint64
	lastQueueHash     uint64
	lastMentionHash   uint64
	lastRequestsHash  uint64
	lastReviewHash    uint64
	lastArtideckHash  uint64
	lastTerminalHash  uint64
	lastFindHash      uint64
	lastSchedulesHash uint64
	lastSkillsHash    uint64
	lastHooksHash     uint64
	lastArchiveHash   uint64
	lastPadLayoutHash uint64
	lastOverlayHash   uint64
	lastToastHash     uint64
}

func newMobileSignals() *mobileSignals {
	activeSessionID := ui.NewSignal("")
	return &mobileSignals{
		sessionsRev:  ui.NewSignal(uint64(0)),
		devicesRev:   ui.NewSignal(uint64(0)),
		timingRev:    ui.NewSignal(uint64(0)),
		signInRev:    ui.NewSignal(uint64(0)),
		settingsRev:  ui.NewSignal(uint64(0)),
		detailRev:    ui.NewSignal(uint64(0)),
		headerRev:    ui.NewSignal(uint64(0)),
		composerRev:  ui.NewSignal(uint64(0)),
		keyboardRev:  ui.NewSignal(uint64(0)),
		queueRev:     ui.NewSignal(uint64(0)),
		mentionRev:   ui.NewSignal(uint64(0)),
		requestsRev:  ui.NewSignal(uint64(0)),
		reviewRev:    ui.NewSignal(uint64(0)),
		artideckRev:  ui.NewSignal(uint64(0)),
		terminalRev:  ui.NewSignal(uint64(0)),
		findRev:      ui.NewSignal(uint64(0)),
		schedulesRev: ui.NewSignal(uint64(0)),
		skillsRev:    ui.NewSignal(uint64(0)),
		hooksRev:     ui.NewSignal(uint64(0)),
		archiveRev:   ui.NewSignal(uint64(0)),
		padLayoutRev: ui.NewSignal(uint64(0)),
		overlayRev:   ui.NewSignal(uint64(0)),
		toastRev:     ui.NewSignal(uint64(0)),
		appearanceSig: ui.NewSignal(mobileAppearanceSnap{
			Appearance:          "system",
			ReplySize:           14,
			InterfaceZoom:       1,
			CollapseLatestTools: true,
		}),

		focusedDeviceID:   ui.NewSignal(""),
		activeSessionID:   activeSessionID,
		activeSessionSel:  ui.NewSelector(activeSessionID),
		parallelSessionID: ui.NewSignal(""),
		activeWorkspaceID: ui.NewSignal(""),
		wide:              ui.NewSignal(false),
		padRoute:          ui.NewSignal(""),
		padInspectorOpen:  ui.NewSignal(false),
		padInspectorTab:   ui.NewSignal(""),

		sessionRows:     map[string]*mobileSessionRowSignals{},
		stringFieldSigs: map[string]*mobileBoundStringField{},
		boolFieldSigs:   map[string]*mobileBoundBoolField{},
	}
}

// signals lazily initializes and returns the shared reactive backbone so
// zero-value and test mobileApps never nil-panic.
func (a *mobileApp) signals() *mobileSignals {
	if a == nil {
		return newMobileSignals()
	}
	if a.mobileShared == nil {
		a.mobileShared = newMobileShared()
	}
	root := a.splitRoot()
	if root.mobileShared == nil {
		root.mobileShared = a.mobileShared
	}
	if root.sig == nil {
		root.sig = newMobileSignals()
	}
	return root.sig
}

// mobileSessionRowKey returns the canonical per-session row signal key.
func mobileSessionRowKey(deviceID, sessionID string) string {
	return deviceID + "\x00" + sessionID
}

func (a *mobileApp) sessionRowSig(deviceID, sessionID string) *mobileSessionRowSignals {
	sig := a.signals()
	key := mobileSessionRowKey(deviceID, sessionID)
	row := sig.sessionRows[key]
	if row == nil {
		row = &mobileSessionRowSignals{
			title:     ui.NewSignal(""),
			status:    ui.NewSignal(domain.ExecutionState("")),
			unread:    ui.NewSignal(false),
			attention: ui.NewSignal(false),
			running:   ui.NewSignal(false),
			muted:     ui.NewSignal(false),
			badge:     ui.NewSignal(""),
			sublabel:  ui.NewSignal(""),
		}
		sig.sessionRows[key] = row
	}
	return row
}

// mobileStreamItemKey returns the canonical per-item streaming signal key.
func mobileStreamItemKey(sessionID, itemID string) string {
	return sessionID + "\x00" + itemID
}

func (a *mobileApp) streamItemSig(key string) *mobileStreamItemSignals {
	return a.streamItemSigSeeded(key, "", false)
}

func (a *mobileApp) streamItemSigSeeded(key, text string, done bool) *mobileStreamItemSignals {
	if a.streamItems == nil {
		a.streamItems = map[string]*mobileStreamItemSignals{}
	}
	item := a.streamItems[key]
	if item == nil {
		item = &mobileStreamItemSignals{
			text:      ui.NewSignal(text),
			done:      ui.NewSignal(done),
			updatedAt: ui.NewSignal(time.Time{}),
		}
		a.streamItems[key] = item
	}
	return item
}

func (a *mobileApp) transcriptRev(sessionID string) *ui.Signal[uint64] {
	if a.transcriptRevs == nil {
		a.transcriptRevs = map[string]*ui.Signal[uint64]{}
	}
	rev := a.transcriptRevs[sessionID]
	if rev == nil {
		rev = ui.NewSignal(uint64(0))
		a.transcriptRevs[sessionID] = rev
	}
	return rev
}

// stringSignal returns a signal synced two-way with ptr without recreating the
// signal or dropping input focus when Sync runs.
func (a *mobileApp) stringSignal(key string, ptr *string) *ui.Signal[string] {
	sig := a.signals()
	entry := sig.stringFieldSigs[key]
	val := ""
	if ptr != nil {
		val = *ptr
	}
	if entry == nil {
		entry = &mobileBoundStringField{
			sig:  ui.NewSignal(val),
			ptr:  ptr,
			last: val,
		}
		sig.stringFieldSigs[key] = entry
	} else {
		entry.ptr = ptr
		if ptr != nil && val != entry.last {
			entry.last = val
			entry.sig.Set(val)
		}
	}
	if ptr != nil && ui.TryCurrent() != nil {
		ui.Watch(entry.sig.Get, func(next, _ string) {
			if entry.ptr != nil {
				*entry.ptr = next
				entry.last = next
			}
		})
	}
	return entry.sig
}

// boolSignal returns a signal synced two-way with ptr.
func (a *mobileApp) boolSignal(key string, ptr *bool) *ui.Signal[bool] {
	sig := a.signals()
	entry := sig.boolFieldSigs[key]
	val := false
	if ptr != nil {
		val = *ptr
	}
	if entry == nil {
		entry = &mobileBoundBoolField{
			sig:  ui.NewSignal(val),
			ptr:  ptr,
			last: val,
		}
		sig.boolFieldSigs[key] = entry
	} else {
		entry.ptr = ptr
		if ptr != nil && val != entry.last {
			entry.last = val
			entry.sig.Set(val)
		}
	}
	if ptr != nil && ui.TryCurrent() != nil {
		ui.Watch(entry.sig.Get, func(next, _ bool) {
			if entry.ptr != nil {
				*entry.ptr = next
				entry.last = next
			}
		})
	}
	return entry.sig
}

// capturePost captures the active window's context and c.Post function when a
// view mounts so background goroutines (and Tester runs) safely dispatch onto
// the UI thread and Sync/bump run batched inside the window context.
func (a *mobileApp) capturePost() {
	if a == nil {
		return
	}
	if c := ui.TryCurrent(); c != nil {
		s := a.signals()
		s.postMu.Lock()
		s.uiCtx = c
		s.postFn = c.Post
		s.postMu.Unlock()
	}
}

func (a *mobileApp) uiContext() *ui.Context {
	if a == nil {
		return nil
	}
	s := a.signals()
	s.postMu.Lock()
	ctx := s.uiCtx
	s.postMu.Unlock()
	return ctx
}

func (a *mobileApp) liveWindow() *mygo.Window {
	if a == nil {
		return nil
	}
	root := a.splitRoot()
	if root.mobileShared == nil {
		return nil
	}
	for _, w := range []*mygo.Window{root.home, root.detail, root.devices, root.settings} {
		if w != nil && !w.IsDestroyed() {
			return w
		}
	}
	for w := range root.windows {
		if w != nil && !w.IsDestroyed() {
			return w
		}
	}
	return nil
}

// post schedules fn on the UI thread (from background goroutines) and then runs
// a.Sync(). Never touches signals directly from a background goroutine if
// ui.TryCurrent() == nil && postFn == nil.
func (a *mobileApp) post(fn func()) {
	if a == nil {
		if fn != nil {
			fn()
		}
		return
	}
	run := func() {
		if fn != nil {
			fn()
		}
		a.Sync()
	}
	s := a.signals()
	s.postMu.Lock()
	postFn := s.postFn
	s.postMu.Unlock()
	if postFn != nil {
		postFn(run)
		return
	}
	if w := a.liveWindow(); w != nil {
		w.Update(func() {
			if !w.IsDestroyed() {
				run()
			}
		})
		return
	}
	if ui.TryCurrent() != nil {
		run()
	}
}

// postSync schedules a Sync on the UI thread.
func (a *mobileApp) postSync() {
	a.post(nil)
}

// bump increments the given revision signals inside uiCtx.Batch when mounted.
func (a *mobileApp) bump(sigs ...*ui.Signal[uint64]) {
	run := func() {
		for _, sig := range sigs {
			if sig != nil {
				sig.Set(sig.Peek() + 1)
			}
		}
	}
	if ctx := a.uiContext(); ctx != nil {
		ctx.Batch(run)
		return
	}
	run()
}

func (a *mobileApp) appearanceSnapshot() mobileAppearanceSnap {
	snap := mobileAppearanceSnap{
		Appearance:          "system",
		ReplySize:           14,
		InterfaceZoom:       1,
		CollapseLatestTools: true,
	}
	if a == nil || a.mobileShared == nil {
		return snap
	}
	p := a.preferences.Normalized()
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
	snap.ReduceMotion = p.ReduceMotion
	snap.ProcessMode = p.ProcessMode
	snap.CollapseLatestTools = p.CollapseLatestTools
	return snap
}

func (a *mobileApp) syncBoundFieldsLocked(sig *mobileSignals) {
	for _, entry := range sig.stringFieldSigs {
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
	for _, entry := range sig.boolFieldSigs {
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

func (a *mobileApp) activeDevicesForSync() []*mobileApp {
	root := a.splitRoot()
	devs := root.allPoolDevices()
	if len(devs) == 0 {
		if root.model != nil {
			return []*mobileApp{root}
		}
		return nil
	}
	return devs
}

func (a *mobileApp) syncFocusDevice() *mobileApp {
	root := a.splitRoot()
	if f := root.focusDevice(); f != nil {
		return f
	}
	return root
}

// Sync reconciles mobileShared + pooled mobileApp + Model state into
// fine-grained reactive signals. Only signals whose underlying state slice
// actually changed are updated; streaming text growth on an existing
// assistant/reasoning item updates ONLY that item's mobileStreamItemSignals
// without bumping transcriptRev, sessionsRev, composerRev, headerRev, or
// broadcasting w.Invalidate() across unrelated windows.
func (a *mobileApp) Sync() {
	if a == nil {
		return
	}
	root := a.splitRoot()
	sig := root.signals()
	if ctx := root.uiContext(); ctx != nil {
		ctx.Batch(func() { root.syncBody(sig) })
		return
	}
	root.syncBody(sig)
}

func (root *mobileApp) syncBody(sig *mobileSignals) {
	root.syncBoundFieldsLocked(sig)

	// 1. Appearance preferences
	sig.appearanceSig.Set(root.appearanceSnapshot())

	// 2. Scalar navigation & layout state
	focus := root.syncFocusDevice()
	sig.focusedDeviceID.Set(root.focusedDeviceID)
	sig.wide.Set(root.wide)
	sig.padRoute.Set(root.padRoute)
	sig.padInspectorOpen.Set(root.padInspectorOpen)
	sig.padInspectorTab.Set(root.padInspectorTab)
	if focus != nil && focus.model != nil {
		sig.activeSessionID.Set(focus.model.SessionID)
		sig.activeWorkspaceID.Set(focus.model.WorkspaceID)
		parallelID := focus.parallel
		if root.parallelDevice != nil && root.parallelDevice.model != nil {
			parallelID = root.parallelDevice.model.SessionID
		}
		sig.parallelSessionID.Set(parallelID)
	} else {
		sig.activeSessionID.Set("")
		sig.activeWorkspaceID.Set("")
		sig.parallelSessionID.Set("")
	}

	// 3. Per-session row signals (NEVER bumps sessionsRev on streaming/status change)
	root.syncSessionRowsLocked(sig)

	// 4. Per-item streaming signals & per-session transcript structural revs
	root.syncTranscriptsLocked(sig)

	// 5. Selective feature revision hashes
	bumpIfChanged := func(prev *uint64, next uint64, rev *ui.Signal[uint64]) {
		if !sig.initialized {
			*prev = next
			rev.Set(rev.Peek() + 1)
			return
		}
		if *prev != next {
			*prev = next
			rev.Set(rev.Peek() + 1)
		}
	}

	bumpIfChanged(&sig.lastSessionsHash, root.hashMobileSessions(), sig.sessionsRev)
	devices := root.hashMobileDevices()
	bumpIfChanged(&sig.lastDevicesHash, devices.state, sig.devicesRev)
	bumpIfChanged(&sig.lastTimingHash, devices.timing, sig.timingRev)
	bumpIfChanged(&sig.lastSignInHash, devices.signIn, sig.signInRev)
	bumpIfChanged(&sig.lastSettingsHash, root.hashMobileSettings(), sig.settingsRev)
	bumpIfChanged(&sig.lastDetailHash, root.hashMobileDetail(focus), sig.detailRev)
	bumpIfChanged(&sig.lastHeaderHash, root.hashMobileHeader(focus), sig.headerRev)
	bumpIfChanged(&sig.lastComposerHash, root.hashMobileComposer(focus), sig.composerRev)
	bumpIfChanged(&sig.lastQueueHash, root.hashMobileQueue(focus), sig.queueRev)
	bumpIfChanged(&sig.lastMentionHash, root.hashMobileMention(focus), sig.mentionRev)
	bumpIfChanged(&sig.lastRequestsHash, root.hashMobileRequests(focus), sig.requestsRev)
	bumpIfChanged(&sig.lastReviewHash, root.hashMobileReview(focus), sig.reviewRev)
	bumpIfChanged(&sig.lastArtideckHash, root.hashMobileArtideck(focus), sig.artideckRev)
	bumpIfChanged(&sig.lastTerminalHash, root.hashMobileTerminal(), sig.terminalRev)
	bumpIfChanged(&sig.lastFindHash, root.hashMobileFind(focus), sig.findRev)
	bumpIfChanged(&sig.lastSchedulesHash, root.hashMobileSchedules(focus), sig.schedulesRev)
	bumpIfChanged(&sig.lastSkillsHash, root.hashMobileSkills(focus), sig.skillsRev)
	bumpIfChanged(&sig.lastHooksHash, root.hashMobileHooks(focus), sig.hooksRev)
	bumpIfChanged(&sig.lastArchiveHash, root.hashMobileArchive(focus), sig.archiveRev)
	bumpIfChanged(&sig.lastPadLayoutHash, root.hashMobilePadLayout(focus), sig.padLayoutRev)
	bumpIfChanged(&sig.lastOverlayHash, root.hashMobileOverlay(), sig.overlayRev)
	bumpIfChanged(&sig.lastToastHash, root.hashMobileToast(), sig.toastRev)

	sig.initialized = true
}

func (a *mobileApp) syncSessionRowsLocked(_ *mobileSignals) {
	seen := make(map[string]bool)
	for _, dev := range a.activeDevicesForSync() {
		if dev == nil || dev.model == nil {
			continue
		}
		m := dev.model
		devID := m.Snapshot.DeviceID
		if devID == "" {
			devID = dev.endpoint.DeviceID
		}
		reqCounts := map[string]int{}
		for _, r := range m.Snapshot.PendingRequests {
			if r.State == "" || r.State == domain.RequestPending {
				reqCounts[r.SessionID]++
			}
		}
		for _, sess := range m.Snapshot.Sessions {
			seen[mobileSessionRowKey(devID, sess.ID)] = true
			row := a.sessionRowSig(devID, sess.ID)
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
			if !m.SendingSince(sess).IsZero() {
				sess.Status, unread = domain.ExecutionStarting, false
			}
			att := reqCounts[sess.ID] > 0 || sess.Status.NeedsRecovery()
			running := sess.Status.Active()
			muted := m.SessionMuted(sess.ID)
			badge := ""
			if nReq := reqCounts[sess.ID]; nReq > 0 {
				badge = fmt.Sprintf("%d", nReq)
			}
			row.title.Set(title)
			row.status.Set(sess.Status)
			row.unread.Set(unread)
			row.attention.Set(att)
			row.running.Set(running)
			row.muted.Set(muted)
			row.badge.Set(badge)
			row.sublabel.Set(sess.GitBranch)
		}
	}
	// Also sync catalog-only sessions for non-pooled devices.
	for devID, cat := range a.sessionCatalogs {
		for _, sess := range cat.Snapshot.Sessions {
			if seen[mobileSessionRowKey(devID, sess.ID)] {
				continue
			}
			row := a.sessionRowSig(devID, sess.ID)
			title := sess.Title
			if title == "" {
				title = "未命名会话"
			}
			unread := sess.Completion != nil && sess.Completion.Unread && !sess.Completion.Pending
			row.title.Set(title)
			row.status.Set(sess.Status)
			row.unread.Set(unread)
			row.attention.Set(sess.Status.NeedsRecovery())
			row.running.Set(sess.Status.Active())
			row.muted.Set(false)
			row.badge.Set("")
			row.sublabel.Set(sess.GitBranch)
		}
	}
}

func isMobileStreamingTextKind(kind string) bool {
	return kind == "assistant"
}

func (a *mobileApp) syncTranscriptsLocked(_ *mobileSignals) {
	now := time.Now()
	for _, dev := range a.activeDevicesForSync() {
		if dev == nil || dev.model == nil {
			continue
		}
		m := dev.model
		if dev.lastTranscriptHash == nil {
			dev.lastTranscriptHash = map[string]uint64{}
		}
		seenSIDs := make(map[string]bool, len(m.Details)+2)

		syncSID := func(sid string, detail domain.SessionDetail) {
			if seenSIDs[sid] {
				return
			}
			seenSIDs[sid] = true
			// 1. Update per-item streaming signals directly for assistant items.
			for i := range detail.Items {
				it := &detail.Items[i]
				if !isMobileStreamingTextKind(it.Kind) {
					continue
				}
				key := mobileStreamItemKey(sid, it.ID)
				itemSig := dev.streamItemSig(key)
				itemSig.seen = true
				if itemSig.text.Peek() != it.Text {
					itemSig.text.Set(it.Text)
					itemSig.updatedAt.Set(now)
				}
				itemSig.done.Set(it.Final)
			}

			// Cached history still owns its text signals. Only compute layout
			// fingerprints for visible sessions and other registered readers.
			unobserved := sid != m.SessionID && sid != dev.parallel && dev.transcriptRevs[sid] == nil && m.HistoryReads[sid] == nil
			if _, seeded := dev.lastTranscriptHash[sid]; unobserved && seeded {
				return
			}
			h := dev.hashMobileTranscriptStructure(sid, &detail)
			prev, existed := dev.lastTranscriptHash[sid]
			dev.lastTranscriptHash[sid] = h
			if !unobserved && (!existed || prev != h) {
				rev := dev.transcriptRev(sid)
				rev.Set(rev.Peek() + 1)
			}
		}
		for sid, detail := range m.Details {
			syncSID(sid, detail)
		}
		if m.SessionID != "" {
			syncSID(m.SessionID, m.Details[m.SessionID])
		}
		if dev.parallel != "" {
			syncSID(dev.parallel, m.Details[dev.parallel])
		}
		for sid := range m.HistoryReads {
			syncSID(sid, m.Details[sid])
		}
		for sid := range dev.transcriptRevs {
			if sid == "" || seenSIDs[sid] {
				continue
			}
			if _, hadHash := dev.lastTranscriptHash[sid]; hadHash {
				rev := dev.transcriptRevs[sid]
				rev.Set(rev.Peek() + 1)
				delete(dev.lastTranscriptHash, sid)
			}
		}
		// 3. Evict streaming signal entries whose items were evicted or removed from
		// this device's history cache so large historical replies are reclaimed.
		for key, itemSig := range dev.streamItems {
			if itemSig.seen {
				itemSig.seen = false
			} else {
				itemSig.text.Set("")
				itemSig.done.Set(true)
				delete(dev.streamItems, key)
			}
		}
		for sid := range dev.lastTranscriptHash {
			if !seenSIDs[sid] {
				delete(dev.lastTranscriptHash, sid)
			}
		}
	}
}

func (a *mobileApp) hashMobileTranscriptStructure(sid string, d *domain.SessionDetail) uint64 {
	h := fnv.New64a()
	mWriteBool(h, d.HasLoadedHistory())
	mWriteBool(h, d.HasMore)
	mWriteInt64(h, d.CompactedThrough)
	mWriteStr(h, d.Session.ThreadID)
	mWriteInt64(h, d.Session.Revision)
	mWriteStr(h, string(d.Session.Status))
	mWriteBool(h, d.History != nil && d.History.Invalidated)
	mWriteStr(h, a.latestSessionEntry)
	if m := a.model; m != nil {
		if hreq := a.historyRequests[m.WorkKey(sid, "")]; hreq != nil {
			mWriteBool(h, hreq.visual != nil)
			if hreq.visual != nil {
				mWriteBool(h, hreq.visual.sent)
				mWriteBool(h, hreq.visual.confirmed)
			}
		}
	}
	mWriteInt(h, len(d.Items))
	for i := range d.Items {
		it := &d.Items[i]
		mWriteStr(h, it.ID)
		mWriteStr(h, it.Kind)
		mWriteStr(h, it.TurnID)
		mWriteStr(h, it.Status)
		mWriteStr(h, it.Name)
		mWriteStr(h, it.Phase)
		mWriteStr(h, it.Presentation)
		mWriteBool(h, it.Final)
		mWriteBool(h, it.Truncated)
		mWriteInt64(h, it.Order)
		mWriteInt(h, len(it.Files))
		mWriteInt(h, len(it.Agents))
		mWriteInt(h, len(it.Questions))
		mWriteInt(h, len(it.Attachments))
		mWriteInt(h, len(it.Parts))
		mWriteInt(h, len(it.CommandActions))
		mWriteInt(h, len(it.SearchResults))
		mWriteInt(h, len(it.Locations))
		mWriteBool(h, it.ExitCode != nil)
		if it.ExitCode != nil {
			mWriteInt(h, *it.ExitCode)
		}
		mWriteBool(h, it.PlanProposal != nil)
		mWriteBool(h, it.SystemNotice != nil)
		mWriteBool(h, it.DelegationGroup != nil)
		mWriteBool(h, it.DelegationReport != nil)
		mWriteBool(h, it.McpApp != nil)
		mWriteBool(h, it.AutoApprovalReview != nil)
		if it.AutoApprovalReview != nil {
			mWriteStr(h, it.AutoApprovalReview.Status)
		}
		// Non-streaming items hash their text so edits/tool outputs refresh the row.
		if !isMobileStreamingTextKind(it.Kind) {
			mWriteStr(h, it.Text)
		} else {
			mWriteBool(h, it.Text != "")
			if strings.Contains(it.Text, "://") {
				blocks, links, inPlace := a.splitMobileArtideckBlocks(it.Text, it.Final)
				mWriteBool(h, inPlace)
				if inPlace {
					mWriteInt(h, len(blocks))
					for _, blk := range blocks {
						mWriteBool(h, blk.Link != nil)
						if blk.Link != nil {
							mWriteStr(h, app.ArtideckLinkKey(*blk.Link))
						}
					}
					mWriteStr(h, it.Text)
				}
				mWriteInt(h, len(links))
				for _, lk := range links {
					mWriteStr(h, app.ArtideckLinkKey(lk))
				}
			}
		}
	}
	mWriteInt(h, len(d.Turns))
	for i := range d.Turns {
		mWriteTurnHash(h, &d.Turns[i])
	}
	mWriteInt(h, len(d.Requests))
	for i := range d.Requests {
		r := &d.Requests[i]
		mWriteBool(h, r.AutoApproving)
		mWriteStr(h, r.ID)
		mWriteStr(h, string(r.State))
		mWriteInt64(h, r.Revision)
	}
	mWriteBool(h, d.Plan != nil)
	if d.Plan != nil {
		mWriteStr(h, d.Plan.TurnID)
		mWriteStr(h, d.Plan.Explanation)
		mWriteInt(h, len(d.Plan.Steps))
		for _, st := range d.Plan.Steps {
			mWriteStr(h, st.Text)
			mWriteStr(h, st.Status)
		}
	}
	mWriteInt(h, len(d.Works))
	mWriteInt(h, len(d.DelegatedChildren))
	if m := a.model; m != nil {
		mWriteBool(h, m.Connected)
		mWriteStr(h, string(m.ConnectionPhase))
		mWriteBool(h, m.FoldToolHistory[sid])
		mWriteInt(h, len(m.Pending))
		for _, op := range sortedMobileKeys(m.Pending) {
			if p := m.Pending[op]; p.SessionID == sid || p.SessionID == "" {
				mWriteStr(h, op)
			}
		}
		mWriteInt(h, len(m.Resolved))
		if st := a.sessionStops[m.WorkKey(sid, "")]; st != nil {
			mWriteBool(h, true)
			mWriteBool(h, st.pending())
			mWriteStr(h, st.turn)
			mWriteStr(h, st.toolGroup)
		} else {
			mWriteBool(h, false)
		}
		mWriteStr(h, m.ConnectionEpoch)
		mWriteBool(h, m.Preferences.CollapseLatestTools)
		mWriteInt(h, len(m.Pending))
		mWriteInt(h, len(m.UncertainSubmissions))
		mWriteInt(h, len(m.Resolved))
		if d.History != nil {
			mWriteBool(h, d.History.Older)
			mWriteBool(h, d.History.Newer)
			mWriteBool(h, d.History.Invalidated)
			mWriteInt64(h, d.History.First)
			mWriteInt64(h, d.History.Last)
		}
		for _, sess := range m.Snapshot.Sessions {
			if sess.ID == sid {
				mWriteStr(h, string(sess.Status))
				mWriteStr(h, sess.ThreadID)
				mWriteBool(h, sess.Archived)
				mWriteStr(h, sess.Title)
				break
			}
		}
		if edit, ok := m.HistoryEdits[sid]; ok {
			mWriteStr(h, edit.ItemID)
			mWriteStr(h, edit.OperationID)
			mWriteStr(h, edit.SubmittedText)
		}
		if act, ok := m.HistoryActions[sid]; ok {
			mWriteStr(h, act.OperationID)
			mWriteStr(h, act.ItemID)
			mWriteBool(h, act.Restart)
		}
		mWriteBool(h, m.FoldToolHistory[sid])
		mWriteBool(h, m.Collapsed[sid])
		if rd := m.HistoryReads[sid]; rd != nil {
			mWriteBool(h, rd.Pending)
			mWriteStr(h, rd.Error)
		}
	}
	// A new recovery window can replace a hard disconnect without changing
	// the controller phase or whether the live indicator is visible.
	mWriteInt64(h, a.connectionRecoveryUntil.UnixNano())
	mWriteBool(h, a.presentationConnected())
	mWriteInt(h, len(a.compactions))
	mWriteInt(h, len(a.sessionStops))
	if a.model != nil {
		if stop := a.sessionStops[a.model.WorkKey(sid, "")]; stop != nil {
			mWriteBool(h, stop.pending())
			mWriteStr(h, stop.turn)
			mWriteStr(h, stop.toolGroup)
		}
	}
	mWriteInt(h, len(a.goalOperations))
	mWriteInt(h, len(a.historyRequests))
	mWriteInt(h, len(a.importCompletions))
	mWriteBool(h, a.newSessionSend != nil)
	mWriteStr(h, a.latestSessionEntry)
	return h.Sum64()
}

func (a *mobileApp) hashMobileSessions() uint64 {
	h := fnv.New64a()
	mWriteStr(h, a.focusedDeviceID)
	mWriteBool(h, a.archive)
	mWriteBool(h, a.searching)
	mWriteStr(h, a.inlineSearchScope)
	mWriteStr(h, a.inlineSearch.query)
	mWriteStr(h, a.inlineSearch.submitted)
	mWriteStr(h, a.inlineSearch.problem)
	mWriteInt(h, a.inlineSearch.pending)
	mWriteInt(h, a.inlineSearch.failed)
	mWriteInt(h, len(a.inlineSearch.results))
	mWriteStr(h, a.filter.DeviceID)
	mWriteStr(h, a.filter.WorkspaceID)
	mWriteBool(h, a.navigationOrderingOpen)
	mWriteBool(h, a.sessionListOpening != nil)
	mWriteBool(h, a.sessionOpening != nil)
	mWriteStr(h, a.sessionLoadingTarget)
	mWriteInt(h, len(a.sessionPins))
	for _, p := range a.sessionPins {
		mWriteStr(h, p.DeviceID)
		mWriteStr(h, p.WorkspaceID)
		mWriteStr(h, p.SessionID)
	}
	mWriteInt(h, len(a.navigationOrder))
	for _, w := range a.navigationOrder {
		mWriteStr(h, w.Location.DeviceID)
		mWriteStr(h, w.Location.WorkspaceID)
	}
	// Both pooled and browse-only snapshots can change grouping or visible
	// content without changing membership. Ignore transcript deltas.
	writeCatalog := func(snapshot domain.Snapshot, live *app.Model) {
		mWriteInt(h, len(snapshot.Workspaces))
		for _, w := range snapshot.Workspaces {
			mWriteStr(h, w.ID)
			mWriteStr(h, w.Name)
			mWriteBool(h, w.Archived)
			mWriteInt64(h, w.Revision)
		}
		mWriteInt(h, len(snapshot.Sessions))
		for _, sess := range snapshot.Sessions {
			mWriteStr(h, sess.ID)
			mWriteStr(h, sess.WorkspaceID)
			mWriteBool(h, sess.Archived)
			mWriteStr(h, string(sess.Status))
			mWriteStr(h, sess.Title)
			mWriteStr(h, sess.GitBranch)
			mWriteStr(h, sess.HarnessID)
			mWriteInt64(h, app.SessionUpdatedAt(sess, snapshot.SessionInputTimes).UnixNano())
			if live != nil {
				if since := live.SendingSince(sess); !since.IsZero() {
					mWriteInt64(h, since.UnixNano())
				}
			}
			if sess.Status == domain.ExecutionCompleted {
				if live != nil {
					mWriteBool(h, live.SessionHasUnreadCompletion(sess))
				} else if c := sess.Completion; c != nil {
					mWriteBool(h, !c.Pending && c.ID != "" && c.HistoryRef == sess.ThreadID && c.Unread)
				}
			}
		}
		for _, r := range snapshot.PendingRequests {
			mWriteStr(h, r.SessionID)
			mWriteStr(h, string(r.State))
		}
	}
	for _, dev := range a.activeDevicesForSync() {
		if dev == nil || dev.model == nil {
			continue
		}
		m := dev.model
		mWriteStr(h, m.Snapshot.DeviceID)
		mWriteStr(h, m.SessionID)
		mWriteStr(h, m.WorkspaceID)
		writeCatalog(m.Snapshot, m)
	}
	for _, devID := range sortedMobileKeys(a.sessionCatalogs) {
		cat := a.sessionCatalogs[devID]
		mWriteStr(h, devID)
		mWriteBool(h, cat.RequestedAt.IsZero())
		writeCatalog(cat.Snapshot, nil)
	}
	return h.Sum64()
}

type mobileDeviceHashes struct{ state, timing, signIn uint64 }

func (a *mobileApp) hashMobileDevices() mobileDeviceHashes {
	h, timing, auth := fnv.New64a(), fnv.New64a(), fnv.New64a()
	mWriteStr(h, a.focusedDeviceID)
	mWriteStr(h, a.setupError)
	mWriteBool(h, a.networkStatusKnown)
	mWriteBool(h, a.networkOnline)
	mWriteBool(h, a.networkMetered)
	mWriteBool(h, a.forwardedPageOpen)
	mWriteStr(h, a.tailnetPending)
	mWriteStr(h, a.tailnetStatus.State)
	mWriteStr(h, a.tailnetStatus.Hostname)
	mWriteStr(h, a.tailnetStatus.Network)
	mWriteStr(h, a.tailnetStatus.Address)
	mWriteStr(h, a.tailnetStatus.Error)
	mWriteBool(h, a.tailnetStatus.Authorizing)
	mWriteInt(h, len(a.tailnetStatus.Peers))
	for _, p := range a.tailnetStatus.Peers {
		mWriteStr(h, p.ID)
		mWriteStr(h, p.Name)
		mWriteStr(h, p.Address)
		mWriteBool(h, p.Online)
		mWriteBool(h, p.Measurement != nil)
		if t := p.Measurement; t != nil {
			mWriteStr(timing, p.ID)
			mWriteStr(timing, t.Path)
			mWriteStr(timing, t.Region)
			mWriteStr(timing, t.RegionName)
			mWriteFloat64(timing, t.Milliseconds)
			mWriteInt64(timing, t.ObservedAt.UnixNano())
		}
	}
	mWriteInt(h, len(a.savedDevices.Devices))
	for _, d := range a.savedDevices.Devices {
		mWriteStr(h, d.Endpoint.DeviceID)
		mWriteStr(h, d.Endpoint.Address)
		mWriteStr(h, d.Endpoint.TailnetPeerID)
		mWriteStr(h, d.Name)
		mWriteStr(h, string(d.Icon))
	}
	for _, dev := range a.activeDevicesForSync() {
		if dev == nil || dev.model == nil {
			continue
		}
		m := dev.model
		mWriteStr(h, dev.endpoint.DeviceID)
		mWriteStr(h, m.ConnectionEpoch)
		mWriteInt64(h, dev.connectionRecoveryUntil.UnixNano())
		mWriteInt(h, m.WorkerMinor)
		mWriteStr(h, m.Snapshot.DeviceID)
		if service := m.WorkerService; service != nil {
			mWriteStr(h, string(service.Phase))
			mWriteStr(h, string(service.UploadPhase))
			mWriteStr(h, service.Message)
			if build := service.Build; build != nil {
				mWriteStr(h, build.BuildID)
				mWriteInt64(h, build.BuiltAt)
			}
			if bg := service.Background; bg != nil {
				mWriteStr(h, bg.State)
				mWriteStr(h, bg.Message)
			}
		}
		if policy := m.Snapshot.ArchivePolicy; policy != nil {
			mWriteStr(h, policy.DeviceID)
			mWriteInt(h, policy.Days)
			mWriteInt64(h, policy.Revision)
		}
		for _, path := range m.DevicePaths {
			mWriteStr(h, path.ID)
			mWriteStr(h, string(path.Phase))
			if t := path.Timing; t != nil {
				mWriteStr(timing, dev.endpoint.DeviceID)
				mWriteStr(timing, path.ID)
				mWriteFloat64(timing, t.Milliseconds)
				mWriteInt64(timing, t.ObservedAt.UnixNano())
			}
		}
		mWriteBool(h, m.Connected)
		mWriteStr(h, string(m.ConnectionPhase))
		mWriteStr(h, m.ConnectionError)
		mWriteStr(h, string(m.Readiness.State))
		mWriteStr(h, m.Readiness.Error)
		mWriteInt(h, len(m.Readiness.Harnesses))
		for _, info := range m.Readiness.Harnesses {
			mWriteStr(h, info.ID)
			mWriteStr(h, string(info.State))
			app.WriteModelCatalog(h, info.Models, info.ModelRefresh)
		}
		mWriteInt(h, len(m.DeviceStates))
		mWriteInt(h, len(m.DevicePaths))
		mWriteBool(h, m.DeviceHealth != nil)
		mWriteInt(h, len(dev.agentSignIns))
		if len(dev.agentSignIns) > 0 {
			mWriteStr(auth, dev.endpoint.DeviceID)
			ids := make([]string, 0, len(dev.agentSignIns))
			for id := range dev.agentSignIns {
				ids = append(ids, id)
			}
			slices.Sort(ids)
			for _, id := range ids {
				attempt := dev.agentSignIns[id]
				if attempt == nil {
					continue
				}
				status := attempt.status
				// Only a completed authorization changes the catalog displayed by the device.
				if status.Phase == domain.SignInCompleted {
					mWriteStr(h, id)
					mWriteStr(h, status.ID)
				}
				mWriteStr(auth, id)
				mWriteStr(auth, status.ID)
				mWriteStr(auth, string(status.Phase))
				mWriteStr(auth, status.Message)
				mWriteStr(auth, status.Challenge.Code)
				mWriteStr(auth, status.Challenge.URL)
				mWriteBool(auth, status.Challenge.ManualCode)
				mWriteStr(auth, attempt.message)
				mWriteBool(auth, attempt.pending)
				mWriteBool(auth, attempt.opening)
				if setup := status.Setup; setup != nil {
					mWriteStr(auth, setup.Phase)
					mWriteInt64(auth, setup.Downloaded)
					mWriteInt64(auth, setup.Total)
				}
			}
		}
		mWriteInt(h, len(dev.agentSettingsDrafts))
		mWriteInt(h, len(dev.mcpDrafts))
	}
	return mobileDeviceHashes{state: h.Sum64(), timing: timing.Sum64(), signIn: auth.Sum64()}
}

func (a *mobileApp) hashMobileSettings() uint64 {
	h := fnv.New64a()
	p := a.preferences.Normalized()
	mWriteStr(h, p.Appearance)
	mWriteStr(h, p.InterfaceFont)
	mWriteStr(h, p.CodeFont)
	mWriteStr(h, p.TerminalFont)
	mWriteInt(h, p.TerminalFontSize)
	mWriteInt(h, p.ReplySize)
	mWriteFloat32(h, p.InterfaceZoom)
	mWriteBool(h, p.ReduceMotion)
	mWriteStr(h, string(p.ProcessMode))
	mWriteBool(h, p.CollapseLatestTools)
	mWriteInt(h, p.HistoryPageRounds)
	mWriteInt(h, a.connectionLimit())
	mWriteStr(h, p.Shortcuts.Send)
	mWriteStr(h, p.Shortcuts.Newline)
	mWriteBool(h, p.Notifications != nil)
	if p.Notifications != nil {
		mWriteBool(h, p.Notifications.Enabled)
		mWriteBool(h, p.Notifications.Foreground)
		mWriteBool(h, p.Notifications.Completed)
		mWriteBool(h, p.Notifications.Attention)
		mWriteBool(h, p.Notifications.Failed)
		mWriteBool(h, p.Notifications.Sound)
	}
	mWriteBool(h, a.prefsEncodingFailed)
	mWriteStr(h, a.settingsQuery)
	mWriteStr(h, a.padSettingsSection)
	mWriteStr(h, a.padSettingsQuery)
	mWriteStr(h, a.reloadStorageError)
	mWriteBool(h, a.pinLoadError != nil)
	mWriteBool(h, a.navigationOrderLoadError != nil)
	mWriteBool(h, a.networkOnline)
	mWriteStr(h, a.tailnetStatus.State)
	return h.Sum64()
}

func hashMobileDetailDevice(h hash.Hash64, dev *mobileApp) {
	if dev == nil || dev.model == nil {
		mWriteBool(h, false)
		return
	}
	m := dev.model
	mWriteBool(h, true)
	mWriteStr(h, dev.endpoint.DeviceID)
	mWriteStr(h, m.Snapshot.DeviceID)
	mWriteStr(h, m.SessionID)
	mWriteStr(h, m.WorkspaceID)
	mWriteStr(h, dev.parallel)
	mWriteBool(h, m.Connected)
	mWriteStr(h, string(m.ConnectionPhase))
	mWriteStr(h, m.ConnectionError)
	mWriteStr(h, m.Error)
	mWriteStr(h, string(m.Readiness.State))
	mWriteStr(h, m.Readiness.Error)
	mWriteStr(h, m.HarnessID())
	mWriteStr(h, dev.latestSessionEntry)
	mWriteStr(h, dev.promotedDraftSession)
	mWriteStr(h, dev.promotedDraftOperation)
	if first := dev.newSessionSend; first != nil {
		mWriteBool(h, true)
		mWriteStr(h, first.operation)
		mWriteStr(h, first.session)
		mWriteStr(h, first.workspace)
		mWriteStr(h, m.FirstSubmissionProgressLabel(first.operation))
		_, pending := m.Pending[first.operation]
		mWriteBool(h, pending)
		mWriteBool(h, m.Resolved[first.operation])
		mWriteBool(h, m.UncertainSubmissions[first.operation])
	} else {
		mWriteBool(h, false)
	}
}

func (a *mobileApp) hashMobileDetail(focus *mobileApp) uint64 {
	h := fnv.New64a()
	mWriteStr(h, a.focusedDeviceID)
	mWriteBool(h, a.chat != nil)
	mWriteBool(h, a.chatPending)
	mWriteBool(h, a.draftPage != nil)
	mWriteBool(h, a.draftOwner != nil)
	mWriteBool(h, a.draftOwner != nil && a.draftOwner != focus)
	mWriteBool(h, a.parallelDevice != nil)
	mWriteBool(h, a.sessionOpening != nil)
	mWriteStr(h, a.sessionLoadingTarget)
	mWriteUint64(h, a.replyActivation)
	hashMobileDetailDevice(h, focus)
	if a.draftOwner != nil {
		hashMobileDetailDevice(h, a.draftOwner)
	}
	return h.Sum64()
}

func (a *mobileApp) hashMobileHeader(focus *mobileApp) uint64 {
	h := fnv.New64a()
	mWriteStr(h, a.chatTitle)
	mWriteStr(h, a.chatScope)
	mWriteBool(h, a.sessionOpening != nil)
	mWriteStr(h, a.sessionLoadingTarget)
	if focus != nil && focus.model != nil {
		m := focus.model
		mWriteStr(h, m.SessionID)
		mWriteStr(h, m.WorkspaceID)
		mWriteBool(h, m.Connected)
		mWriteStr(h, string(m.ConnectionPhase))
		for _, sess := range m.Snapshot.Sessions {
			if sess.ID == m.SessionID {
				mWriteStr(h, sess.Title)
				mWriteBool(h, sess.TitleGenerating)
				mWriteInt64(h, sess.TitleRevision)
				mWriteStr(h, string(sess.Status))
				mWriteStr(h, sess.GitBranch)
				mWriteBool(h, sess.Archived)
				break
			}
		}
		for _, ws := range m.Snapshot.Workspaces {
			if ws.ID == m.WorkspaceID {
				mWriteStr(h, ws.Name)
				break
			}
		}
	}
	return h.Sum64()
}

func hashMobileComposerDevice(h hash.Hash64, dev *mobileApp) {
	if dev == nil || dev.model == nil {
		mWriteBool(h, false)
		return
	}
	m := dev.model
	mWriteBool(h, true)
	mWriteStr(h, dev.endpoint.DeviceID)
	mWriteStr(h, m.WorkspaceID)
	mWriteBool(h, dev.draftSaveFailed())
	mWriteStr(h, dev.gitSendWait)
	mWriteInt(h, len(dev.draftAttachmentUploads))
	mWriteInt(h, len(dev.gitLoads))
	mWriteStr(h, m.ConnectionEpoch)
	if wsID := m.WorkspaceID; wsID != "" {
		gitKey := "workspace:" + wsID
		if gl := dev.gitLoads[gitKey]; gl != nil {
			mWriteStr(h, gl.tag)
			mWriteBool(h, gl.active != nil)
			mWriteStr(h, gl.problem)
			mWriteStr(h, gl.details)
			mWriteBool(h, gl.showProblem)
		}
		gs := m.GitStatuses[gitKey]
		mWriteBool(h, gs.Applicable)
		mWriteStr(h, gs.Repository)
		mWriteStr(h, gs.Branch)
		mWriteInt(h, len(gs.Branches))
		mWriteStr(h, m.GitEpochs[gitKey])
		gd := m.GitDrafts[wsID]
		mWriteStr(h, gd.Branch)
		mWriteBool(h, gd.NewWorktree)
	}
	key := m.DraftKey()
	mWriteStr(h, key)
	mWriteStr(h, m.Drafts[key])
	mWriteInt(h, len(m.Attachments[key]))
	mWriteInt(h, len(m.DraftSkills[key]))
	mWriteBool(h, m.Preferences.DisablePromptSuggestions)
	mWriteStr(h, m.PromptSuggestions[m.SessionID])
	if dev.parallel != "" {
		mWriteStr(h, m.PromptSuggestions[dev.parallel])
	}
	cfg := m.Config()
	mWriteStr(h, cfg.Model)
	mWriteStr(h, cfg.Effort)
	mWriteStr(h, cfg.Permission)
	mWriteBool(h, cfg.Plan)
	mWriteBool(h, cfg.Fast)
	mWriteBool(h, m.Connected)
	mWriteStr(h, string(m.Readiness.State))
	mWriteStr(h, m.HarnessID())
	run := m.RunReadiness()
	mWriteStr(h, string(run.State))
	app.WriteModelCatalog(h, run.Models, nil)
	mWriteInt(h, len(m.Pending))
	mWriteInt(h, len(m.UncertainSubmissions))
	if m.SessionID != "" {
		ha := m.HistoryActions[m.SessionID]
		mWriteStr(h, ha.OperationID)
		mWriteBool(h, ha.Restart)
		he := m.HistoryEdits[m.SessionID]
		mWriteStr(h, he.ItemID)
		if hreq := dev.historyRequests[m.WorkKey(m.SessionID, "")]; hreq != nil {
			mWriteBool(h, hreq.busy)
			mWriteStr(h, hreq.err)
			mWriteBool(h, hreq.visual != nil)
			if hreq.visual != nil {
				mWriteBool(h, hreq.visual.confirmed)
			}
		}
		for _, sess := range m.Snapshot.Sessions {
			if sess.ID == m.SessionID {
				mWriteStr(h, string(sess.Status))
				mWriteBool(h, sess.Archived)
				mWriteBool(h, sess.ContextChanged)
				mWriteStr(h, sess.AutoApprovalID)
				mWriteStr(h, sess.HarnessID)
				break
			}
		}
	}
	if ed := dev.conversationEditor; ed != nil {
		mWriteBool(h, ed.attachmentMenuOpen)
		mWriteBool(h, ed.preparingAttachment)
		mWriteStr(h, ed.attachmentError)
	}
}

func (a *mobileApp) hashMobileComposer(focus *mobileApp) uint64 {
	h := fnv.New64a()
	mWriteBool(h, a.prominentCompose)
	mWriteInt(h, len(a.quoteTrayExpanded))
	hashMobileComposerDevice(h, focus)
	if pane := a.parallelDevice; pane != nil && pane != focus {
		hashMobileComposerDevice(h, pane)
	}
	if a.draftOwner != nil && a.draftOwner != focus {
		hashMobileComposerDevice(h, a.draftOwner)
	}
	return h.Sum64()
}

func (a *mobileApp) hashMobileQueue(focus *mobileApp) uint64 {
	h := fnv.New64a()
	mWriteInt(h, a.detailQueueMenu.sequence)
	if focus != nil && focus.model != nil {
		m := focus.model
		mWriteInt(h, len(focus.queueSaves))
		if m.SessionID != "" {
			mWriteBool(h, m.QueueExpanded[m.SessionID])
			if d, ok := m.Details[m.SessionID]; ok {
				mWriteInt64(h, d.Queue.Revision)
				mWriteBool(h, d.Queue.Paused)
				mWriteStr(h, d.Queue.Reason)
				mWriteInt(h, len(d.Queue.Items))
				for _, it := range d.Queue.Items {
					mWriteStr(h, it.ID)
					mWriteStr(h, string(it.State))
					mWriteStr(h, it.Input.Text)
				}
			}
			if ed, ok := m.QueueEdits[m.SessionID]; ok {
				mWriteStr(h, ed.ID)
				mWriteInt64(h, ed.Revision)
				mWriteStr(h, ed.Displaced)
			}
		}
	}
	return h.Sum64()
}

func (a *mobileApp) hashMobileMention(focus *mobileApp) uint64 {
	h := fnv.New64a()
	hashEd := func(ed *mobileDraftEditor) {
		mWriteBool(h, ed != nil)
		if ed == nil {
			return
		}
		mWriteInt(h, int(ed.query.Marker))
		mWriteStr(h, ed.query.Needle)
		mWriteInt(h, ed.active)
		mWriteInt(h, len(ed.choices))
		mWriteInt(h, len(ed.skillCatalog))
		mWriteBool(h, ed.search != nil && ed.search.busy)
		mWriteBool(h, ed.insertion != nil && ed.insertion.busy)
	}
	if focus != nil {
		hashEd(focus.conversationEditor)
		hashEd(focus.parallelEditor)
	}
	return h.Sum64()
}

func (a *mobileApp) hashMobileRequests(focus *mobileApp) uint64 {
	h := fnv.New64a()
	if focus != nil && focus.model != nil {
		m := focus.model
		mWriteInt(h, len(m.Snapshot.PendingRequests))
		for _, r := range m.Snapshot.PendingRequests {
			mWriteStr(h, r.ID)
			mWriteStr(h, r.SessionID)
			mWriteStr(h, string(r.State))
			mWriteInt64(h, r.Revision)
		}
		if d, ok := m.Details[m.SessionID]; ok {
			mWriteInt(h, len(d.Requests))
			for _, r := range d.Requests {
				mWriteBool(h, r.AutoApproving)
				mWriteStr(h, r.ID)
				mWriteStr(h, string(r.State))
				mWriteInt64(h, r.Revision)
			}
		}
	}
	return h.Sum64()
}

func (a *mobileApp) hashMobileReview(focus *mobileApp) uint64 {
	h := fnv.New64a()
	hashState := func(r *reviewState) {
		mWriteBool(h, r != nil)
		if r == nil {
			return
		}
		mWriteStr(h, r.session.ID)
		mWriteStr(h, r.mode)
		mWriteStr(h, r.path)
		mWriteBool(h, r.loading)
		mWriteStr(h, r.err)
		mWriteBool(h, r.filesLoaded)
		mWriteInt(h, len(r.files))
		mWriteUint64(h, r.request)
		mWriteBool(h, r.showRange)
		mWriteBool(h, r.noWrap)
		mWriteBool(h, r.comparison != nil)
		mWriteBool(h, r.pendingRange != nil)
		mWriteBool(h, r.failedRange != nil)
		mWriteBool(h, r.note != nil)
		mWriteBool(h, r.linked != nil)
		mWriteBool(h, r.comment != nil)
		mWriteBool(h, r.refPicker != nil)
		mWriteBool(h, r.fileBrowser != nil)
	}
	if focus != nil {
		hashState(focus.review)
	}
	if a.parallelDevice != nil {
		hashState(a.parallelDevice.review)
	}
	return h.Sum64()
}

func (a *mobileApp) hashMobileArtideck(focus *mobileApp) uint64 {
	h := fnv.New64a()
	if focus != nil && focus.artideck != nil {
		st := focus.artideck
		mWriteStr(h, st.connKey)
		mWriteStr(h, st.epoch)
		mWriteBool(h, st.loaded)
		mWriteBool(h, st.loading)
		mWriteBool(h, st.installing)
		mWriteBool(h, st.busy)
		mWriteStr(h, st.mode)
		mWriteStr(h, st.error)
		mWriteStr(h, st.notice)
		mWriteBool(h, st.listLoaded)
		mWriteBool(h, st.listLoading)
		mWriteUint64(h, st.listSeq)
		mWriteInt(h, len(st.items))
		mWriteInt(h, len(st.cards))
		mWriteBool(h, st.previewMode)
		mWriteStr(h, st.previewURL)
	}
	return h.Sum64()
}

func (a *mobileApp) hashMobileTerminal() uint64 {
	h := fnv.New64a()
	mWriteBool(h, a.terminalPage != nil)
	mWriteBool(h, a.terminalSession != nil)
	mWriteInt(h, len(a.terminalTabs))
	mWriteInt(h, a.terminalTabSequence)
	return h.Sum64()
}

func (a *mobileApp) hashMobileFind(focus *mobileApp) uint64 {
	h := fnv.New64a()
	mWriteBool(h, a.findShortcutPage != nil)
	hashFind := func(f *mobileConversationFind) {
		mWriteBool(h, f != nil)
		if f == nil {
			return
		}
		mWriteStr(h, f.source.ID)
		mWriteStr(h, f.query)
		mWriteBool(h, f.focus)
		mWriteBool(h, f.run != nil)
		if f.run != nil {
			mWriteStr(h, f.run.term)
			mWriteBool(h, f.run.busy)
			mWriteBool(h, f.run.more)
			mWriteInt(h, f.run.total)
			mWriteInt(h, f.run.current)
			mWriteStr(h, f.run.item)
			mWriteStr(h, f.run.message)
			mWriteStr(h, f.run.readError)
			mWriteInt(h, len(f.run.matches))
		}
	}
	if focus != nil {
		hashFind(focus.find)
		hashFind(focus.parallelFind)
		mWriteInt(h, len(focus.parallelFindQueries))
	}
	return h.Sum64()
}

func (a *mobileApp) hashMobileSchedules(focus *mobileApp) uint64 {
	h := fnv.New64a()
	mWriteStr(h, a.padSelectedDeviceID)
	if focus != nil && focus.model != nil {
		m := focus.model
		mWriteBool(h, m.Connected)
		mWriteStr(h, m.ConnectionEpoch)
		mWriteInt(h, len(m.Snapshot.Workspaces))
	}
	return h.Sum64()
}

func (a *mobileApp) hashMobileSkills(focus *mobileApp) uint64 {
	h := fnv.New64a()
	mWriteInt(h, len(a.previewDisabledSkills))
	mWriteInt(h, a.previewSkillRevision)
	mWriteBool(h, a.previewSkillFailure)
	if focus != nil && focus.model != nil {
		m := focus.model
		mWriteBool(h, m.Connected)
		mWriteStr(h, m.ConnectionEpoch)
		mWriteInt(h, len(m.DraftSkills))
	}
	return h.Sum64()
}

func (a *mobileApp) hashMobileHooks(focus *mobileApp) uint64 {
	h := fnv.New64a()
	mWriteBool(h, a.previewHooks != nil)
	if focus != nil {
		mWriteInt(h, len(focus.hookReceipts))
		if focus.model != nil {
			mWriteBool(h, focus.model.Connected)
			mWriteStr(h, focus.model.ConnectionEpoch)
		}
	}
	return h.Sum64()
}

func (a *mobileApp) hashMobileArchive(focus *mobileApp) uint64 {
	h := fnv.New64a()
	mWriteBool(h, a.archive)
	mWriteInt(h, len(a.archivePages))
	mWriteBool(h, a.archiveConfirmation != nil)
	mWriteBool(h, a.archiveDeletion != nil)
	mWriteBool(h, a.workspaceArchiveRequest.busy)
	mWriteStr(h, a.workspaceArchiveRequest.err)
	mWriteBool(h, a.sessionArchiveRequest.busy)
	mWriteStr(h, a.sessionArchiveRequest.err)
	if focus != nil && focus.model != nil {
		m := focus.model
		mWriteBool(h, m.Snapshot.ArchivePolicy != nil)
		if m.Snapshot.ArchivePolicy != nil {
			mWriteInt(h, m.Snapshot.ArchivePolicy.Days)
			mWriteInt64(h, m.Snapshot.ArchivePolicy.Revision)
		}
		mWriteInt(h, len(m.ArchivePolicyChanges))
	}
	return h.Sum64()
}

func (a *mobileApp) hashMobilePadLayout(focus *mobileApp) uint64 {
	h := fnv.New64a()
	mWriteBool(h, a.wide)
	mWriteBool(h, a.widthReported)
	mWriteStr(h, a.padRoute)
	mWriteBool(h, a.padSettingsPage != nil)
	mWriteStr(h, a.padSettingsSection)
	mWriteStr(h, a.padSettingsQuery)
	mWriteStr(h, a.padSelectedDeviceID)
	mWriteStr(h, a.padDeviceQuery)
	mWriteBool(h, a.padInspectorOpen)
	mWriteStr(h, a.padInspectorTab)
	mWriteFloat32(h, a.padInspectorWidth)
	mWriteBool(h, a.padInspectorDragging)
	mWriteFloat32(h, a.padSceneWidth)
	mWriteBool(h, a.padLandscape)
	mWriteBool(h, a.padSidebarVisible)
	mWriteBool(h, a.padSidebarAutoHidden)
	mWriteBool(h, a.ipadEmptyShownSidebar)
	mWriteBool(h, a.parallelDevice != nil)
	if focus != nil {
		mWriteStr(h, focus.parallel)
	}
	return h.Sum64()
}

func (a *mobileApp) hashMobileOverlay() uint64 {
	h := fnv.New64a()
	if a.preview {
		mWriteBool(h, a.previewReleaseReceipt != nil)
	}
	mWriteInt(h, a.sessionListMenu.sequence)
	mWriteInt(h, a.detailQueueMenu.sequence)
	mWriteBool(h, a.forkConfirmation != nil)
	mWriteBool(h, a.archiveConfirmation != nil)
	mWriteBool(h, a.filePreviewTransfer != nil)
	mWriteBool(h, a.linkExport != nil)
	mWriteInt(h, len(a.sideChats))
	mWriteInt(h, len(a.imageMarkups))
	mWriteBool(h, a.navigationOrderingOpen)
	mWriteBool(h, a.forwardedPageOpen)
	mWriteBool(h, a.zoomFeedback != nil)
	return h.Sum64()
}

func (a *mobileApp) hashMobileToast() uint64 {
	h := fnv.New64a()
	mWriteBool(h, a.undoToast != nil)
	if a.undoToast != nil {
		mWriteStr(h, a.undoToast.message)
		mWriteInt64(h, a.undoToast.expiresAt.UnixNano())
		mWriteBool(h, a.undoToast.isBusy())
	}
	mWriteStr(h, a.attentionFeedback.message)
	mWriteBool(h, a.attentionFeedback.source != nil)
	mWriteStr(h, a.sessionListNotice)
	mWriteBool(h, a.sessionArchiveRequest.busy)
	mWriteStr(h, a.sessionArchiveRequest.err)
	mWriteBool(h, a.workspaceArchiveRequest.busy)
	mWriteStr(h, a.workspaceArchiveRequest.err)
	return h.Sum64()
}

// Compact FNV-1a write helpers (zero heap allocations).
func mWriteStr(h interface{ Write([]byte) (int, error) }, s string) {
	var sep [1]byte
	sep[0] = 0xff
	_, _ = h.Write(sep[:])
	if len(s) > 0 {
		_, _ = h.Write([]byte(s))
	}
}

func mWriteBool(h interface{ Write([]byte) (int, error) }, b bool) {
	var buf [1]byte
	if b {
		buf[0] = 1
	}
	_, _ = h.Write(buf[:])
}

func mWriteInt(h interface{ Write([]byte) (int, error) }, v int) {
	mWriteUint64(h, uint64(v))
}

func mWriteInt64(h interface{ Write([]byte) (int, error) }, v int64) {
	mWriteUint64(h, uint64(v))
}

func mWriteFloat32(h interface{ Write([]byte) (int, error) }, v float32) {
	mWriteUint64(h, uint64(math.Float32bits(v)))
}

func mWriteFloat64(h interface{ Write([]byte) (int, error) }, v float64) {
	mWriteUint64(h, math.Float64bits(v))
}

func mWriteOptInt64(h interface{ Write([]byte) (int, error) }, v *int64) {
	mWriteBool(h, v != nil)
	if v != nil {
		mWriteInt64(h, *v)
	}
}

func mWriteOptTime(h interface{ Write([]byte) (int, error) }, t *time.Time) {
	mWriteBool(h, t != nil)
	if t != nil {
		mWriteInt64(h, t.UnixNano())
	}
}

func mWriteTurnHash(h interface{ Write([]byte) (int, error) }, t *domain.Turn) {
	mWriteStr(h, t.ID)
	mWriteStr(h, string(t.Status))
	mWriteStr(h, t.Error)
	mWriteStr(h, t.StopReason)
	mWriteStr(h, t.Presentation)
	mWriteStr(h, t.HarnessID)
	mWriteStr(h, t.Model)
	mWriteInt64(h, t.Order)
	mWriteOptTime(h, t.StartedAt)
	mWriteOptTime(h, t.CompletedAt)
	mWriteOptInt64(h, t.DurationMS)
	mWriteOptInt64(h, t.InputTokens)
	mWriteOptInt64(h, t.OutputTokens)
	mWriteOptInt64(h, t.CachedInputTokens)
	mWriteOptInt64(h, t.ReasoningOutputTokens)
	mWriteOptInt64(h, t.CacheWriteTokens)
	mWriteBool(h, t.CostUSD != nil)
	if t.CostUSD != nil {
		mWriteFloat64(h, *t.CostUSD)
	}
	mWriteBool(h, t.Retry != nil)
	if t.Retry != nil {
		mWriteInt(h, t.Retry.Attempt)
		mWriteInt(h, t.Retry.MaxAttempts)
		mWriteInt64(h, t.Retry.DelayMS)
		mWriteOptTime(h, t.Retry.RetryAt)
		mWriteStr(h, t.Retry.Reason)
	}
	mWriteBool(h, t.Failure != nil)
	if t.Failure != nil {
		mWriteStr(h, t.Failure.Class)
		mWriteStr(h, t.Failure.Code)
		mWriteStr(h, t.Failure.Detail)
		mWriteStr(h, t.Failure.VerificationURL)
	}
	mWriteBool(h, t.UsageLimit != nil)
	if t.UsageLimit != nil {
		mWriteOptTime(h, t.UsageLimit.ResetAt)
	}
}

func mWriteUint64(h interface{ Write([]byte) (int, error) }, v uint64) {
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

func sortedMobileKeys[V any](m map[string]V) []string {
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
