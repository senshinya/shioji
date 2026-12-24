package ui

import (
	"encoding/binary"
	"fmt"
	"hash"
	"hash/fnv"
	"hash/maphash"
	"math"
	"shioji/internal/perf"
	"slices"
	"strings"
	"sync"
	"time"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/conversationui"
	"shioji/internal/domain"
	"shioji/internal/protocol"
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
	ProcessMode         app.ProcessMode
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
	stopLabel *n.Signal[string]
	animating *n.Signal[bool]
}

// streamItemSignals feeds markdown.Stream(sig.text, sig.done, &opts) directly.
// Streaming token appends update only text (and updatedAt) without touching
// transcriptRev, sidebarRev, composerRev, or any other feature signal.
type streamItemSignals struct {
	text      *n.Signal[string]
	done      *n.Signal[bool]
	seen      bool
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
	deviceTimingRev    *n.Signal[uint64]
	deviceActionRev    uint64
	deviceHealthRev    *n.Signal[uint64]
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
	appearanceSig  *n.Signal[appearanceSnap]
	zoomToastSig   *n.Signal[string]
	sessionLoadRev *n.Signal[uint64]

	// Window context captured on mount so Sync/bump run batched inside the window context.
	postMu sync.Mutex
	uiCtx  *n.Context

	// Window-level scroll capture delegates (MyGo 1.0 ScrollEvent)
	imagePreviewScroll  func(n.ScrollEvent) bool
	artideckScrollOwner func(n.ScrollEvent) bool

	// Popups, dialogs, and pointer-backed form fields
	menuOpenSigs       map[string]*n.Signal[bool]
	dialogOpenSigs     map[string]*n.Signal[bool]
	disclosureOpenSigs map[string]*n.Signal[bool]
	stringFieldSigs    map[string]*boundStringField
	boolFieldSigs      map[string]*boundBoolField

	// Previous fingerprints for selective invalidation in View.Sync
	initialized          bool
	inSync               bool
	lastSidebarHash      uint64
	lastTranscript       map[string]transcriptFingerprint
	lastComposerHash     uint64
	lastMentionHash      uint64
	lastQueueHash        uint64
	lastHeaderHash       uint64
	lastBannerHash       uint64
	lastInspectorHash    uint64
	lastArtideckHash     uint64
	lastFindHash         uint64
	lastSearchHash       uint64
	lastBranchHash       uint64
	lastOverlayHash      uint64
	lastDevicesHash      uint64
	lastDeviceTimingHash uint64
	lastDeviceHealthHash uint64
	lastTailnetHash      uint64
	lastSkillsHash       uint64
	lastHooksHash        uint64
	lastSchedulesHash    uint64
	lastArchivesHash     uint64
	lastWorkspaceEdHash  uint64
	lastWelcomeHash      uint64
	lastQuotaHash        uint64
	lastFeedbackHash     uint64
	lastImportHash       uint64
	lastToolsHash        uint64
	lastSideChatHash     uint64
	lastRequestsHash     uint64
	lastOrchHash         uint64
	lastUndoToastSeq     uint64
	lastSettingsHash     uint64
	lastTerminalHash     uint64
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
		deviceTimingRev:    n.NewSignal(uint64(0)),
		deviceHealthRev:    n.NewSignal(uint64(0)),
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
		zoomToastSig:   n.NewSignal(""),
		sessionLoadRev: n.NewSignal(uint64(0)),

		menuOpenSigs:       map[string]*n.Signal[bool]{},
		dialogOpenSigs:     map[string]*n.Signal[bool]{},
		disclosureOpenSigs: map[string]*n.Signal[bool]{},
		stringFieldSigs:    map[string]*boundStringField{},
		boolFieldSigs:      map[string]*boundBoolField{},
		lastTranscript:     map[string]transcriptFingerprint{},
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
			stopLabel: n.NewSignal("已停止"),
			animating: n.NewSignal(false).OwnedWrite(),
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

func (v *View) disclosureOpenSig(key string, open bool) *n.Signal[bool] {
	s := v.signals()
	sig := s.disclosureOpenSigs[key]
	if sig == nil || sig.Peek() != open {
		sig = n.NewSignal(open)
		s.disclosureOpenSigs[key] = sig
	}
	return sig
}

func (v *View) setDisclosureOpen(key string, open bool) {
	s := v.signals()
	sig := s.disclosureOpenSigs[key]
	if sig == nil {
		sig = n.NewSignal(open)
		s.disclosureOpenSigs[key] = sig
		return
	}
	if sig.Peek() != open {
		if ctx := v.uiContext(); ctx != nil {
			ctx.Batch(func() { sig.Set(open) })
		} else {
			sig.Set(open)
		}
	}
}

func (v *View) hasActiveTranscriptMotion() bool {
	if v == nil {
		return false
	}
	// Sends and steer handoffs animate on their mounted rows and list.
	// Waiting for a receipt must not keep reprojecting the entire history.
	if len(v.toolMotions) > 0 {
		return true
	}
	if a := v.toolArrivals; a != nil && (len(a.motions) > 0 || len(a.morphs) > 0 || len(a.footerHandoffs) > 0 || a.toolStop != nil) {
		return true
	}
	if v.runningProgress != nil && v.runningProgress.handoff != nil {
		return true
	}
	if v.historyExit != nil && v.historyExit.phase < historyDispatched {
		return true
	}
	if v.asyncAnswers.Active(v.frameTime, v.reduceMotion) {
		return true
	}
	return false
}

// hashTranscriptRow produces a per-row structural fingerprint so n.List rows
// only re-render when their own state changes (never on unrelated rows or
// streaming prose deltas handled by streamItemSignals).
func (v *View) hashTranscriptRow(sid string, row int, rows []transcriptRow, detail domain.SessionDetail, turns map[string]domain.Turn, hasNewer bool, historyEndRow int) uint64 {
	h := fnv.New64a()
	// A retiring tool status can shift the lifted bubble by one row.
	// Its identity and contents stay the same. Actions read ListRow.Index
	// when invoked so they still anchor the correct message.
	if row <= 0 || row > len(rows) || rows[row-1].item.Kind != "user" {
		writeInt(h, row)
	}
	if row == 0 {
		if list := v.lists[sid]; list != nil {
			writeFloat32(h, list.previewInset)
		}
		writeBool(h, v.hasHistoryPageControl())
		if v.historyPage != nil {
			writeBool(h, v.historyPage.read != nil)
			writeStr(h, v.historyPage.error)
		}
		return h.Sum64()
	}
	if row == historyEndRow {
		return h.Sum64()
	}
	if hasNewer && row == len(rows)+1 {
		writeBool(h, hasNewer)
		if v.historyPage != nil {
			writeBool(h, v.historyPage.read != nil)
			writeStr(h, v.historyPage.error)
			writeBool(h, v.historyPage.readNewer)
		}
		return h.Sum64()
	}
	if row-1 < 0 || row-1 >= len(rows) {
		return h.Sum64()
	}
	entry := rows[row-1]
	item := entry.item
	if list := v.lists[sid]; list != nil && entry.footer != "" {
		if list.process.Live == entry.footer {
			writeStr(h, "process-live")
			writeBool(h, list.process.LiveAnswer)
		}
		if list.process.HasSummary(entry.footer) {
			writeStr(h, "process-summary")
		}
	}
	if item.Kind == conversationui.ProcessHeader {
		if l := v.lists[sid]; l != nil {
			writeBool(h, item.ID == l.process.LiveHeader)
			writeBool(h, l.process.Flying(item.ID))
		}
		writeStr(h, item.ID)
		writeStr(h, item.Status)
		writeStr(h, item.Text)
		// The live caption, summary and trailing gap update in place.
		return h.Sum64()
	}
	if v.isLiveOrdinaryFooter(entry, turns) {
		writeStr(h, "live-ordinary-footer")
		op := entry.opacity
		if entry.restarting {
			op = 1
		}
		writeFloat32(h, op)
		writeBool(h, row < len(rows) && rows[row].toolGap)
		return h.Sum64()
	}
	// A tool result changes the tool body, not the shape of its live
	// status line. Keep the caption's animation and clock mounted across
	// phase changes. Disclosure and morph frames still own their layout.
	if p := v.runningProgress; p != nil && v.runningGroup != "" &&
		(entry.toolTitle && entry.group == v.runningGroup || entry.toolStatus && entry.toolParent == v.runningGroup) &&
		entry.opacity == 1 && v.steerFooterTransition() == nil &&
		v.toolStopTransition() == nil && v.historyExit == nil {
		morph, _ := v.activeToolGroupMorph(v.runningGroup)
		// While an empty activity becomes an open group, the status
		// owns the glide. Only the heading and detail rows morph.
		if morph == nil && v.toolMotions[v.runningGroup] == nil ||
			entry.toolStatus && morph != nil && morph.origin.wasLive && !v.Model.ToolDisclosure(v.runningGroup).Closed() {
			writeStr(h, "live-tool")
			writeStr(h, entry.key)
			writeStr(h, p.turn)
			writeStr(h, p.epoch)
			writeInt(h, entry.count)
			writeStr(h, entry.toolResult)
			writeFloat32(h, entry.toolReveal)
			writeInt(h, int(v.Model.ToolDisclosure(v.runningGroup)))
			if p.elapsed != nil {
				writeInt64(h, p.elapsed.UnixNano())
			}
			return h.Sum64()
		}
	}
	writeStr(h, entry.key)
	writeInt(h, entry.end)
	// The list clips arriving prose. Rebuilding Markdown for each clip
	// fraction discards its measured height and restarts the reveal clock.
	if item.Kind != "assistant" || entry.group != "" || entry.toolParent != "" {
		writeFloat32(h, entry.opacity)
	}
	writeFloat32(h, entry.toolReveal)
	writeBool(h, entry.toolTitle)
	writeStr(h, entry.toolResult)
	writeStr(h, entry.toolParent)
	writeBool(h, entry.toolStatus)
	writeBool(h, entry.toolGap)
	writeStr(h, entry.group)
	writeStr(h, entry.footer)
	writeStr(h, entry.footerAfter)
	writeBool(h, entry.restarting)
	writeStr(h, entry.preparing)
	writeBool(h, entry.replyBefore != nil)
	if entry.replyBefore != nil {
		writeStr(h, entry.replyBefore.inputID)
		writeBool(h, entry.replyBefore.pending)
		writeStr(h, entry.replyBefore.after)
		sf := v.steerFooterTransition()
		writeBool(h, sf != nil && sf.input == entry.replyBefore.inputID)
	}
	writeStr(h, item.ID)
	writeStr(h, item.Kind)
	writeStr(h, item.Presentation)
	writeStr(h, item.Name)
	if item.Kind == "user" {
		// Keep user bubbles mounted across receipt/authoritative hydration and
		// later row appends so sent-message flight transitions never restart.
		// Status/time/editability in the action row update reactively via transcriptRev.
		writeBool(h, item.Status == "failed")
		writeBool(h, row < len(rows) && rows[row].toolGap)
		writeStr(h, item.Text)
		writeInt(h, len(item.Attachments))
		writeInt(h, len(item.Skills))
		writeInt(h, len(item.Parts))
		if edit, ok := v.Model.HistoryEdits[sid]; ok {
			writeBool(h, edit.ItemID == item.ID)
		}
		if v.historyExit != nil {
			isPreview := v.historyExit.in.Restart && v.historyExit.in.SessionID == sid && v.historyExit.in.ItemID == item.ID
			writeBool(h, isPreview)
			if isPreview {
				writeInt(h, int(v.historyExit.phase))
				writeStr(h, v.historyExit.in.Text)
			}
		}
		return h.Sum64()
	}
	if row < len(rows) {
		next := rows[row]
		// The same metadata row follows the assistant before and after
		// the first command. Keep a measured question card mounted.
		if item.Kind == "assistant" && next.item.Kind == conversationui.ProcessHeader {
			next = transcriptRow{footer: next.item.TurnID, opacity: 1}
		}
		writeStr(h, next.item.Kind)
		writeStr(h, next.item.Presentation)
		writeStr(h, next.toolParent)
		writeBool(h, next.toolStatus)
		writeBool(h, next.toolGap)
		writeStr(h, next.footer)
		writeBool(h, next.restarting)
		writeStr(h, next.preparing)
		writeFloat32(h, next.opacity)
		if row+1 < len(rows) && entry.opacity > next.opacity {
			writeFloat32(h, v.tailRevealGap(rows[row:]))
		}
	}
	writeStr(h, item.TurnID)
	writeInt(h, len(item.Parts))
	writeInt(h, len(item.Files))
	writeInt(h, len(item.Attachments))
	writeInt(h, len(item.Questions))
	writeBool(h, item.PlanProposal != nil)
	writeBool(h, item.Truncated)
	// For assistant items rendered by live markdown.Stream, streamItemSignals owns
	// text and completion updates without remounting the Markdown view (preserving
	// progressive reveal state across Final=true).
	stream := v.replyStreams[item.ID]
	liveAssistantStream := item.Kind == "assistant" && item.PlanProposal == nil &&
		len(item.Attachments) == 0 && len(item.Questions) == 0 &&
		stream != nil
	liveReasoningStream := domain.ReasoningSummary(item) && v.runningReasoning == item.ID && item.WorkID == "" && !item.Final && conversationui.ReasoningSummaryText(item) != ""
	if item.Kind == "assistant" {
		writeStr(h, v.replyEpoch)
		if stream != nil {
			writeBool(h, stream.stopping)
		}
	}
	if liveAssistantStream {
		writeBool(h, turns[item.TurnID].Status == domain.ExecutionInterrupted)
		for _, p := range item.Parts {
			writeStr(h, p.Kind)
			writeStr(h, p.Label)
			writeStr(h, p.Text)
		}
		if strings.Contains(item.Text, "://") {
			blocks, trailingLinks, hasInPlace := v.splitArtideckReplyBlocks(sid, item.Text, item.Final)
			writeBool(h, hasInPlace)
			if hasInPlace {
				writeInt(h, len(blocks))
				for _, blk := range blocks {
					writeBool(h, blk.Link != nil)
					if blk.Link != nil {
						writeStr(h, app.ArtideckLinkKey(*blk.Link))
					}
				}
				writeStr(h, item.Text)
				writeBool(h, item.Final)
			}
			writeInt(h, len(trailingLinks))
			for _, lk := range trailingLinks {
				writeStr(h, app.ArtideckLinkKey(lk))
			}
		}
	} else if liveReasoningStream {
		writeStr(h, item.Status)
		writeBool(h, true)
		writeBool(h, item.Final)
	} else {
		writeStr(h, item.Status)
		writeBool(h, item.Final)
		if item.Kind != "assistant" || item.Final {
			writeStr(h, item.Text)
			for _, p := range item.Parts {
				writeStr(h, p.Kind)
				writeStr(h, p.Label)
				writeStr(h, p.Text)
			}
		}
	}
	if f := v.findState(); f.mode != findClosed && f.target.id == item.ID && item.ID != "" {
		writeBool(h, true)
		writeInt(h, int(f.mode))
		writeInt(h, f.target.start)
		writeInt(h, f.target.end)
		writeUint64(h, f.version)
	}
	if entry.footer != "" {
		turn := turns[entry.footer]
		writeTurnHash(h, &turn)
		writeBool(h, v.stoppingTurn(turn.ID))
		writeBool(h, v.currentPresentationConnected())
		writeStr(h, v.runningGroup)
		writeStr(h, v.runningReasoning)
		writeStr(h, v.activityTurn)
		if turn.Status.Active() {
			act := v.runningActivity(turn)
			writeStr(h, act.label)
			writeStr(h, act.sending)
			writeStr(h, act.item)
			writeBool(h, act.waiting)
			writeStr(h, act.compaction)
			writeStr(h, act.reasoning)
			writeBool(h, act.hiddenReasoning)
			writeBool(h, act.started != nil)
		}
		if v.runningProgress != nil {
			writeStr(h, v.runningProgress.turn)
			writeStr(h, v.runningProgress.label)
			writeStr(h, v.runningProgress.captionFilter.Current)
			writeUint64(h, v.runningProgress.ensureCaptionRev().Peek())
		}
	}
	if entry.group != "" {
		writeInt(h, int(v.Model.ToolDisclosure(entry.group)))
		writeBool(h, entry.group == v.runningGroup)
		writeStr(h, v.activityTurn)
		if morph, mp := v.activeToolGroupMorph(entry.group); morph != nil && mp > 0 {
			writeFloat32(h, mp)
			if morph.keepStatus {
				writeFloat32(h, morph.closingY(v.frameTime))
			}
		}
		if v.runningProgress != nil && entry.group == v.runningGroup {
			writeStr(h, v.runningProgress.label)
			writeStr(h, v.runningProgress.captionFilter.Current)
			writeUint64(h, v.runningProgress.ensureCaptionRev().Peek())
		}
		if motion := v.toolStopTransition(); motion != nil && motion.folded && motion.stop.toolGroup == entry.group {
			writeBool(h, true)
			writeBool(h, v.pendingToolStop(sid) == nil)
			writeFloat32(h, motion.fraction(v.frameTime))
		} else {
			writeBool(h, false)
		}
	}
	if entry.toolParent != "" {
		// Only the live status changes presentation when its group closes.
		// The list clips existing command rows until the motion finishes.
		if entry.toolStatus {
			writeInt(h, int(v.Model.ToolDisclosure(entry.toolParent)))
		}
		writeBool(h, entry.toolParent == v.runningGroup)
		if morph, mp := v.activeToolGroupMorph(entry.toolParent); morph != nil && mp > 0 {
			writeFloat32(h, mp)
			if morph.keepStatus {
				writeFloat32(h, morph.closingY(v.frameTime))
			}
		}
		if entry.toolStatus && v.runningProgress != nil && entry.toolParent == v.runningGroup {
			writeStr(h, v.runningProgress.label)
			writeStr(h, v.runningProgress.captionFilter.Current)
			writeUint64(h, v.runningProgress.ensureCaptionRev().Peek())
		}
	}
	if item.Kind == "command" {
		if edit, ok := v.Model.HistoryEdits[sid]; ok {
			writeStr(h, edit.ItemID)
			writeStr(h, edit.OperationID)
		}
		writeBool(h, v.historyBusy[sid])
		writeBool(h, v.Model.Connected)
		if v.historyExit != nil {
			writeInt(h, int(v.historyExit.phase))
			writeStr(h, v.historyExit.in.ItemID)
		}
		if sm := v.motionForInput(item.ID); sm != nil {
			writeInt(h, int(sm.phase))
		}
	}
	if item.Kind == "activity" || item.Kind == "reasoning" {
		writeBool(h, item.ID == v.runningReasoning)
		// Hand the temporary crossfade back to the reactive caption once.
		fh, _ := v.activeIndicatorHandoff(item.ID)
		writeBool(h, fh != nil && fh.Glide != nil)
		writeStr(h, v.activityTurn)
		writeBool(h, v.currentPresentationConnected())
	}
	if v.historyExit != nil {
		writeInt(h, int(v.historyExit.phase))
	}
	return h.Sum64()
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
	if c := n.TryCurrent(); c != nil {
		s := v.signals()
		s.postMu.Lock()
		s.uiCtx = c
		v.postFn = c.Post
		s.postMu.Unlock()
		if v.secondary != nil {
			ss := v.secondary.signals()
			ss.postMu.Lock()
			ss.uiCtx = c
			v.secondary.postFn = c.Post
			ss.postMu.Unlock()
		}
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
	s := v.signals()
	s.postMu.Lock()
	postFn := v.postFn
	s.postMu.Unlock()
	if postFn != nil {
		postFn(run)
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
	if v.settings != nil && v.settings.postFn != nil {
		v.settings.postFn(run)
		return
	}
	if n.TryCurrent() != nil {
		run()
	}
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
func (v *View) uiContext() *n.Context {
	if v == nil {
		return nil
	}
	if v.sig != nil && v.sig.uiCtx != nil {
		return v.sig.uiCtx
	}
	if root := v.splitRoot(); root != nil && root != v && root.sig != nil {
		return root.sig.uiCtx
	}
	return nil
}

func (v *View) bump(sigs ...*n.Signal[uint64]) {
	run := func() {
		for _, sig := range sigs {
			if sig != nil {
				if v != nil && v.sig != nil && sig == v.sig.composerRev {
					v.sig.lastComposerHash = 0
				}
				if v != nil && v.sig != nil && sig == v.sig.devicesRev {
					v.sig.deviceActionRev++
				}
				sig.Set(sig.Peek() + 1)
			}
		}
	}
	if ctx := v.uiContext(); ctx != nil {
		ctx.Batch(run)
		return
	}
	run()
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
	if v.homeSend != nil || (v.Model != nil && v.Model.SessionID != "") {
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
		snap.ProcessMode = p.ProcessMode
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
	if ctx := v.uiContext(); ctx != nil {
		ctx.Batch(func() { v.syncBody(s) })
		return
	}
	v.syncBody(s)
}

func (v *View) syncBody(s *viewSignals) {
	if s.inSync {
		return
	}
	if perf.Enabled {
		defer perf.Since("ui.sync", time.Now(), nil)
	}
	s.inSync = true
	defer func() { s.inSync = false }()
	if v.Model != nil && v.Controller != nil && v.parent == nil {
		if v.Model.ConnectionID() == "local" {
			v.Controller.PreferLocalProfile(v.Model.HarnessID())
		}
		for key, ds := range v.Model.DeviceStates {
			if ds != nil && ds.Connected && ds.WorkerMinor >= protocol.PluginMinor && ds.ConnectionEpoch != "" {
				v.ensurePlugins(key)
			}
		}
	}
	var wakeSettings, wakeTerminal bool

	{
		if v.Model != nil {
			if v.parent == nil && v.Controller != nil {
				for {
					select {
					case update := <-v.Controller.Updates:
						if update != nil {
							update(v.Model)
						}
					default:
						goto drainedUpdates
					}
				}
			}
		drainedUpdates:
			// Publish the confirmed archive and retire its pending state in
			// the same sidebar revision, before computing the catalog hash.
			v.syncArchiveChanges()
			v.syncSessionStops()
			if v.parent == nil {
				v.readVisibleCompletedReplies()
			}
			v.syncQueuedMotions()
			v.syncHomeSend()
			v.syncSendMotion()
			v.syncSessionEntry()
			m := v.Model
			if s.uiCtx != nil && (v.selected != m.SessionID || v.selectedDevice != m.ConnectionID()) {
				v.closeConversationFindFor(v.selected)
				// Only mounted groups can finish their disclosure on a later frame.
				clear(v.toolMotions)
				v.pendingToolReveal = nil
				v.selected = m.SessionID
				v.selectedDevice = m.ConnectionID()
				if v.homeSend == nil || v.homeSend.session != m.SessionID {
					if state := v.lists[m.SessionID]; state != nil {
						state.ScrollToEnd()
					}
				}
				m.FoldToolHistory[m.SessionID] = true
				if v.Controller != nil {
					v.Controller.SelectDevice(m.ConnectionID(), m.SessionID)
				}
			}
			menuContext := fmt.Sprintf("%s/%s/%t", m.DraftKey(), m.WorkspaceID, v.devices)
			if menuContext != v.menuContext {
				clear(v.menuOpen)
				for _, ms := range s.menuOpenSigs {
					ms.Set(false)
				}
				v.menuContext = menuContext
			}
		}
		v.syncBoundFieldsLocked(s)

		// 1. Appearance & zoom toast
		appSnap := v.appearanceSnapshot()
		s.appearanceSig.Set(appSnap)
		if v.interfaceZoomToast {
			v.interfaceZoomToast = false
			s.zoomToastSig.Set(fmt.Sprintf("缩放 %.0f%%", appSnap.InterfaceZoom*100))
		}

		// 2. Motion & route scalars
		if v.Model != nil {
			if s.uiCtx != nil && v.Model.SessionID != "" && !v.devices {
				v.frameTime = s.uiCtx.Now()
				v.reduceMotion = s.uiCtx.Preferences().ReduceMotion || v.Model.Preferences.ReduceMotion
				v.syncReplyStreams(v.Model.Details[v.Model.SessionID])
			}
		}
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
		if v.searchOpen && v.Controller != nil {
			if query := strings.TrimSpace(v.searchText); query != "" && v.searchSent != query {
				v.requestSearch(query)
			}
		}
		s.branchOpen.Set(v.branchOpen)

		// 3. Per-session row signals (NEVER bumps sidebarRev on streaming/status change)
		if v.Model != nil {
			if !v.Model.FirstRun {
				v.syncTitleRegenFeedback()
			}
			if p := v.runningProgress; p != nil && p.label != p.lastSyncedLabel {
				p.lastSyncedLabel = p.label
				rev := p.ensureCaptionRev()
				rev.Set(rev.Peek() + 1)
			}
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
		inspectorPrev := s.lastInspectorHash
		bumpIfChanged(&s.lastInspectorHash, v.hashInspector(), s.inspectorRev)
		if s.initialized && inspectorPrev != s.lastInspectorHash && v.Model != nil {
			if ch := v.changes[v.Model.SessionID]; ch != nil {
				ch.bump()
			}
		}
		bumpIfChanged(&s.lastArtideckHash, v.hashArtideck(), s.artideckRev)
		bumpIfChanged(&s.lastFindHash, v.hashFind(), s.findRev)
		bumpIfChanged(&s.lastSearchHash, v.hashSearch(), s.searchRev)
		bumpIfChanged(&s.lastBranchHash, v.hashBranch(), s.branchRev)
		bumpIfChanged(&s.lastOverlayHash, v.hashOverlay(), s.overlayRev)
		deviceHashes := v.hashDevices()
		bumpIfChanged(&s.lastDevicesHash, deviceHashes.state, s.devicesRev)
		bumpIfChanged(&s.lastDeviceTimingHash, deviceHashes.timing, s.deviceTimingRev)
		bumpIfChanged(&s.lastDeviceHealthHash, v.hashDeviceHealth(), s.deviceHealthRev)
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
		unread := m.SessionHasUnreadCompletion(sess)
		if !m.SendingSince(sess).IsZero() {
			sess.Status, unread = domain.ExecutionStarting, false
		}
		att := reqCounts[sess.ID] > 0 || sess.Status.NeedsRecovery()
		stopping := v.sessionStopInFlight(sess.ID)
		running := sess.Status.Active() && !stopping
		stopLabel := "已停止"
		if stopping && v.pendingToolStop(sess.ID) != nil {
			stopLabel = "正在停止"
		}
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
		row.stopLabel.Set(stopLabel)
		row.animating.Set(v.sessionOutputAnimating(sess.ID))
	}
}

func isStreamingTextKind(kind string) bool {
	return kind == "assistant"
}

func (v *View) syncTranscriptsLocked(s *viewSignals) {
	m := v.Model
	now := time.Now()

	seenSIDs := make(map[string]bool, len(m.Details)+1)
	syncOne := func(sid string, detail *domain.SessionDetail) {
		seenSIDs[sid] = true
		if detail != nil {
			frozen := v.stoppingReplyDetail(*detail)
			detail = &frozen
			// 1. Update per-item streaming signals directly for assistant and reasoning items.
			for i := range detail.Items {
				it := &detail.Items[i]
				if isStreamingTextKind(it.Kind) {
					key := streamItemKey(sid, it.ID)
					sig := v.streamItemSig(key)
					sig.seen = true
					prevText := sig.text.Peek()
					if prevText != it.Text {
						sig.text.Set(it.Text)
						sig.updatedAt.Set(now)
						if p := v.transcriptCache; p != nil && p.stamp.sessionID == sid && !it.Final &&
							i == len(detail.Items)-1 && len(p.items) == len(detail.Items) && p.items[i].id == it.ID &&
							!p.items[i].historySpacer && !domain.HistorySpacer(*it) {
							p.items[i].text = it.Text
							if n := len(p.orderedItems); n > 0 && p.orderedItems[n-1].ID == it.ID {
								p.orderedItems[n-1] = *it
							}
							for ri := len(p.rows) - 1; ri >= 0 && ri >= len(p.rows)-4; ri-- {
								if p.rows[ri].item.ID == it.ID && p.rows[ri].footer == "" && len(p.rows[ri].group) == 0 {
									p.rows[ri].item = *it
									break
								}
							}
							p.baseOutline = nil
							p.mergedOutlineOK = false
							p.mergedOutline = nil
						}
					}
					sig.done.Set(it.Final)
				} else if domain.ReasoningSummary(*it) {
					key := streamItemKey(sid, it.ID)
					sig := v.streamItemSig(key)
					sig.seen = true
					rt := conversationui.ReasoningSummaryText(*it)
					if sig.text.Peek() != rt {
						sig.text.Set(rt)
						sig.updatedAt.Set(now)
					}
					sig.done.Set(it.Final)
				}
			}
		}

		// Cached history still owns its text signals. Only compute layout
		// fingerprints for visible sessions and other registered readers.
		if sid != m.SessionID && sid != m.SecondarySessionID && s.transcriptRevs[sid] == nil && m.HistoryReads[sid] == nil {
			delete(s.lastTranscript, sid)
			return
		}
		next := v.transcriptFingerprint(sid, detail)
		prev, existed := s.lastTranscript[sid]
		s.lastTranscript[sid] = next
		if s.initialized && (!existed || prev.structure != next.structure || !slices.Equal(prev.text, next.text)) {
			rev := v.transcriptRev(sid)
			rev.Set(rev.Peek() + 1)
		}
	}
	seenActive := false
	for sid, detail := range m.Details {
		if sid == m.SessionID {
			seenActive = true
		}
		d := detail
		syncOne(sid, &d)
	}
	if !seenActive {
		syncOne(m.SessionID, nil)
	}
	// 3. Evict streaming signal entries whose history items were evicted or removed
	// so large historical replies are not retained indefinitely in signal memory.
	for key, itemSig := range s.streamItems {
		if itemSig.seen {
			itemSig.seen = false
		} else {
			itemSig.text.Set("")
			itemSig.done.Set(true)
			delete(s.streamItems, key)
		}
	}
	for sid := range s.lastTranscript {
		if !seenSIDs[sid] {
			delete(s.lastTranscript, sid)
		}
	}
}

// Keep immutable string values in item/part order, independent of the
// mutable history slices. Unchanged tool output shares its backing storage,
// so equality skips the bytes while still detecting same-length edits.
type transcriptFingerprint struct {
	structure uint64
	text      []string
}

var transcriptSeed = maphash.MakeSeed()

type transcriptItemHash struct{ maphash.Hash }

func (h *transcriptItemHash) str(v string) {
	h.integer(len(v))
	h.WriteString(v)
}
func (h *transcriptItemHash) flag(v bool) {
	if v {
		h.WriteByte(1)
	} else {
		h.WriteByte(0)
	}
}
func (h *transcriptItemHash) integer(v int) { h.integer64(int64(v)) }
func (h *transcriptItemHash) integer64(v int64) {
	var buf [8]byte
	binary.LittleEndian.PutUint64(buf[:], uint64(v))
	h.Write(buf[:])
}

func (v *View) transcriptFingerprint(sid string, d *domain.SessionDetail) transcriptFingerprint {
	var text []string
	h := fnv.New64a()
	if v.Model != nil {
		writeStr(h, v.Model.ConnectionEpoch)
	}
	if d != nil {
		writeBool(h, d.HasLoadedHistory())
		writeBool(h, d.HasMore)
		writeInt64(h, d.CompactedThrough)
		writeBool(h, d.History != nil)
		if d.History != nil {
			writeInt64(h, d.History.First)
			writeInt64(h, d.History.Last)
			writeBool(h, d.History.Newer)
			writeBool(h, d.History.Older)
			writeBool(h, d.History.Invalidated)
			writeInt64(h, d.History.SummaryDirty)
		}
		writeInt(h, len(d.Items))
		// Hash the per-item fields without escaping one temporary slice per field.
		var items transcriptItemHash
		items.SetSeed(transcriptSeed)
		text = make([]string, 0, len(d.Items))
		for i := range d.Items {
			it := &d.Items[i]
			items.str(it.ID)
			items.str(it.Kind)
			items.str(it.TurnID)
			items.str(it.Status)
			items.str(it.Name)
			items.str(it.Phase)
			items.str(it.Presentation)
			items.flag(it.Final)
			items.flag(it.Truncated)
			items.integer64(it.Order)
			items.integer64(it.ActivityOrder)
			items.flag(it.SentAt != nil)
			if it.SentAt != nil {
				items.integer64(it.SentAt.UnixNano())
			}
			items.integer(len(it.Files))
			items.integer(len(it.Agents))
			items.integer(len(it.Questions))
			items.integer(len(it.Attachments))
			items.integer(len(it.Parts))
			items.integer(len(it.CommandActions))
			items.integer(len(it.SearchResults))
			items.integer(len(it.Locations))
			items.flag(it.ExitCode != nil)
			if it.ExitCode != nil {
				items.integer(*it.ExitCode)
			}
			items.flag(it.PlanProposal != nil)
			items.flag(it.SystemNotice != nil)
			items.flag(it.DelegationGroup != nil)
			items.flag(it.DelegationReport != nil)
			items.flag(it.McpApp != nil)
			items.flag(it.AutoApprovalReview != nil)
			if it.AutoApprovalReview != nil {
				items.str(it.AutoApprovalReview.Status)
			}
			// Non-streaming items compare their text & parts so edits/reasoning/tool outputs refresh.
			// Streaming assistant items exclude plain prose growth (handled by streamItemSignals),
			// but still detect empty->non-empty transition and in-place Artideck card promotion.
			if !isStreamingTextKind(it.Kind) {
				text = append(text, it.Text)
				for _, p := range it.Parts {
					items.str(p.Kind)
					text = append(text, p.Label, p.Text)
				}
			} else {
				items.flag(domain.HistorySpacer(*it))
				if strings.Contains(it.Text, "://") {
					blocks, links, inPlace := v.splitArtideckReplyBlocks(sid, it.Text, it.Final)
					items.flag(inPlace)
					if inPlace {
						items.integer(len(blocks))
						for _, blk := range blocks {
							items.flag(blk.Link != nil)
							if blk.Link != nil {
								items.str(app.ArtideckLinkKey(*blk.Link))
							}
						}
						items.str(it.Text)
					}
					items.integer(len(links))
					for _, lk := range links {
						items.str(app.ArtideckLinkKey(lk))
					}
				}
			}
		}
		writeUint64(h, items.Sum64())
		writeInt(h, len(d.Turns))
		for i := range d.Turns {
			writeTurnHash(h, &d.Turns[i])
		}
		writeInt(h, len(d.Requests))
		for i := range d.Requests {
			r := &d.Requests[i]
			writeBool(h, r.AutoApproving)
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
	}
	if v.Model != nil {
		writeBool(h, v.Model.Connected)
		writeStr(h, string(v.Model.ConnectionPhase))
		writeStr(h, v.Model.ConnectionEpoch)
		if ds := v.Model.DeviceStates[v.Model.ConnectionID()]; ds != nil {
			writeStr(h, ds.ConnectionEpoch)
		}
		if hr := v.Model.HistoryReads[sid]; hr != nil {
			writeBool(h, hr.Pending)
			writeStr(h, hr.Error)
		}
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
		writeUint64(h, v.Model.CollapsedVersion)
		writeInt(h, len(v.Model.Collapsed))
		writeBool(h, v.Model.Collapsed[sid])
		if len(v.Model.Pending) > 0 {
			pendingIDs := make([]string, 0, len(v.Model.Pending))
			for id, in := range v.Model.Pending {
				if in.SessionID == sid {
					pendingIDs = append(pendingIDs, id)
				}
			}
			slices.Sort(pendingIDs)
			writeInt(h, len(pendingIDs))
			for _, id := range pendingIDs {
				in := v.Model.Pending[id]
				writeStr(h, id)
				writeBool(h, v.Model.UncertainSubmissions[id])
				writeBool(h, in.QuestionReply != nil)
				if in.QuestionReply != nil {
					writeStr(h, in.QuestionReply.QuestionID)
				}
			}
		}
	}
	writeBool(h, v.homeSend != nil)
	if v.homeSend != nil {
		writeStr(h, v.homeSend.in.OperationID)
		writeStr(h, v.homeSend.in.SessionID)
		writeStr(h, string(v.homeSend.state))
		writeStr(h, v.homeSend.turn)
		if v.Model != nil {
			writeStr(h, v.Model.FirstSubmissionProgressLabel(v.homeSend.in.OperationID))
		}
	}
	writeBool(h, v.sent != nil)
	if v.sent != nil {
		writeStr(h, v.sent.input)
		writeInt(h, int(v.sent.phase))
	}
	for _, id := range sortedMapKeys(v.queueSources) {
		src := v.queueSources[id]
		writeStr(h, id)
		writeBool(h, src.delivered)
		writeBool(h, src.preview != nil)
		if src.preview != nil {
			writeStr(h, string(src.preview.state))
			writeStr(h, src.preview.turn)
		}
	}
	writeBool(h, v.historyExit != nil)
	if v.historyExit != nil {
		writeInt(h, int(v.historyExit.phase))
		writeStr(h, v.historyExit.in.OperationID)
		writeStr(h, v.historyExit.targetSession)
	}
	writeBool(h, v.historyBusy[sid])
	writeBool(h, v.historyInFlight[sid])
	writeBool(h, v.sessionReloads[sid] != nil)
	writeBool(h, v.sessionStops[sid] != nil)
	if st := v.sessionStops[sid]; st != nil {
		writeStr(h, st.turn)
		writeStr(h, st.problem)
		writeStr(h, st.toolGroup)
	}
	writeBool(h, v.quoteHighlight != nil)
	return transcriptFingerprint{structure: h.Sum64(), text: text}
}

func (v *View) hashSidebar() uint64 {
	h := fnv.New64a()
	writeStr(h, v.sidebarDeviceFilter)
	writeBool(h, v.sidebarNeedsExpanded)
	writeBool(h, v.sidebarRunningExpanded)
	writeBool(h, v.rename != nil)
	writeBool(h, v.navigationDrag != nil)
	writeStr(h, v.navigationSaveError)
	if len(v.collapsedWorkspaces) > 0 {
		keys := make([]string, 0, len(v.collapsedWorkspaces))
		for k, collapsed := range v.collapsedWorkspaces {
			if collapsed {
				keys = append(keys, k)
			}
		}
		slices.Sort(keys)
		writeInt(h, len(keys))
		for _, k := range keys {
			writeStr(h, k)
		}
	} else {
		writeInt(h, 0)
	}
	if len(v.collapsedGroups) > 0 {
		keys := make([]string, 0, len(v.collapsedGroups))
		for k, collapsed := range v.collapsedGroups {
			if collapsed {
				keys = append(keys, k)
			}
		}
		slices.Sort(keys)
		writeInt(h, len(keys))
		for _, k := range keys {
			writeStr(h, k)
		}
	} else {
		writeInt(h, 0)
	}
	writeInt(h, len(v.archiveChanges))
	if m := v.Model; m != nil {
		writeStr(h, m.ConnectionEpoch)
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
		// Session structural membership, sort keys, and activity buckets.
		writeInt(h, len(m.Snapshot.Sessions))
		for _, s := range m.Snapshot.Sessions {
			writeStr(h, s.ID)
			writeStr(h, s.WorkspaceID)
			writeBool(h, s.Archived)
			writeBool(h, v.sessionTitleGenerating(s))
			writeBool(h, v.sessionStops[s.ID] != nil)
			if since := m.SendingSince(s); !since.IsZero() {
				writeInt64(h, since.UnixNano())
			}
			writeBool(h, s.Status.Active())
			writeBool(h, s.Status.NeedsRecovery())
			writeBool(h, m.SessionHasUnreadCompletion(s))
			if ts, ok := m.Snapshot.SessionInputTimes[s.ID]; ok {
				writeInt64(h, ts.UnixNano())
			}
		}
		writeInt(h, len(m.Snapshot.PendingRequests))
		for _, req := range m.Snapshot.PendingRequests {
			writeStr(h, req.ID)
			writeStr(h, req.SessionID)
			writeStr(h, string(req.State))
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
			for _, sid := range wn.Sessions {
				writeStr(h, sid)
			}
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
	var prepTotal int
	for _, cnt := range v.attachmentPreparing {
		if cnt > 0 {
			prepTotal += cnt
		}
	}
	writeInt(h, prepTotal)
	writeInt(h, len(v.submissionCheckError))
	writeBool(h, v.quoteSelection != nil)
	if v.Model != nil {
		if ci := v.contextInput(); ci != nil {
			writeBool(h, ci.command)
			writeInt(h, int(ci.phase))
			writeStr(h, ci.error)
		}
	}
	if m := v.Model; m != nil {
		writeBool(h, v.sessionStops[m.SessionID] != nil)
		writeInt(h, len(v.sessionStops))
		key := m.DraftKey()
		writeStr(h, key)
		writeStr(h, v.mentionContext(key))
		writeStr(h, m.Drafts[key])
		writeInt(h, len(m.Attachments[key]))
		for _, att := range m.Attachments[key] {
			writeStr(h, att.Attachment.ID)
			writeBool(h, att.Ready)
			writeBool(h, att.UploadApproved)
			writeInt(h, att.InlinePosition)
			writeStr(h, att.Error)
		}
		writeInt(h, len(m.DraftSkills[key]))
		writeBool(h, m.Preferences.DisablePromptSuggestions)
		writeStr(h, m.PromptSuggestions[m.SessionID])
		cfg := m.Config()
		writeStr(h, cfg.Model)
		writeStr(h, cfg.Effort)
		writeStr(h, cfg.Permission)
		writeBool(h, cfg.Plan)
		writeBool(h, cfg.Fast)
		writeBool(h, m.Connected)
		writeStr(h, string(m.Readiness.State))
		run := m.RunReadiness()
		writeStr(h, run.HarnessID)
		writeStr(h, string(run.State))
		app.WriteModelCatalog(h, run.Models, nil)
		writeInt(h, len(m.Pending))
		writeInt(h, len(m.UncertainSubmissions))
		writeStr(h, m.ConnectionEpoch)
		if root := v.splitRoot(); root != nil {
			writeInt(h, len(root.goalActions))
		}
		if m.SessionID != "" {
			for _, s := range m.Snapshot.Sessions {
				if s.ID == m.SessionID {
					writeStr(h, string(s.Status))
					writeBool(h, s.Archived)
					writeBool(h, s.ContextChanged)
					writeStr(h, s.HarnessID)
					writeStr(h, s.ThreadID)
					writeStr(h, s.ExecutionGuard)
					writeBool(h, s.Goal != nil)
					if s.Goal != nil {
						writeStr(h, string(s.Goal.State))
						writeStr(h, s.Goal.Objective)
						writeInt64(h, s.Goal.ElapsedSeconds)
					}
					writeStr(h, s.AutoApprovalID)
					writeBool(h, s.BackgroundCompact)
					writeBool(h, s.ContextUsage != nil)
					if s.ContextUsage != nil {
						writeBool(h, s.ContextUsage.UsedTokens != nil)
						if s.ContextUsage.UsedTokens != nil {
							writeInt64(h, *s.ContextUsage.UsedTokens)
						}
						writeBool(h, s.ContextUsage.LimitTokens != nil)
						if s.ContextUsage.LimitTokens != nil {
							writeInt64(h, *s.ContextUsage.LimitTokens)
						}
						writeInt64(h, s.ContextUsage.UpdatedAt.UnixNano())
					}
					writeBool(h, s.ContextAction != nil)
					if s.ContextAction != nil {
						writeStr(h, s.ContextAction.OperationID)
						writeStr(h, string(s.ContextAction.State))
						writeStr(h, s.ContextAction.TurnID)
					}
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
		exp, saved := m.QueueExpanded[m.SessionID]
		writeBool(h, saved)
		writeBool(h, exp)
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
		writeBool(h, m.Connected)
		writeStr(h, string(m.ConnectionPhase))
		writeInt(h, len(m.DevicePaths))
		for _, dp := range m.DevicePaths {
			writeStr(h, dp.ID)
			writeStr(h, string(dp.Phase))
		}
		for _, s := range m.Snapshot.Sessions {
			if s.ID == m.SessionID {
				writeBool(h, s.TitleGenerating)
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
		writeInt(h, len(m.DevicePaths))
		for _, dp := range m.DevicePaths {
			writeStr(h, dp.ID)
			writeStr(h, string(dp.Phase))
		}
		if root := v.splitRoot(); root != nil {
			if stop := root.sessionStops[m.SessionID]; stop != nil {
				writeBool(h, true)
				writeStr(h, stop.problem)
				writeStr(h, stop.details)
			} else {
				writeBool(h, false)
			}
		}
		if d, ok := m.Details[m.SessionID]; ok {
			writeStr(h, string(d.Session.Status))
			writeBool(h, d.Session.Recovery != nil)
			if r := d.Session.Recovery; r != nil {
				writeStr(h, string(r.Phase))
				writeStr(h, r.Message)
				writeBool(h, r.CanContinue)
				writeBool(h, r.CanEnd)
				writeBool(h, r.NeedsStop)
				writeBool(h, r.CanStopTasks)
				writeInt(h, len(r.Tasks))
				for i := range r.Tasks {
					writeStr(h, r.Tasks[i].ID)
					writeStr(h, r.Tasks[i].State)
				}
			}
		}
		if st := v.recoveries[m.ConnectionID()+"/"+m.SessionID]; st != nil {
			writeBool(h, st.Busy)
			writeStr(h, st.Confirm)
			writeBool(h, st.Details)
			writeBool(h, st.Advanced)
			writeStr(h, st.Result.Status)
			writeStr(h, st.Result.Message)
			writeInt(h, len(st.Result.Tasks))
			writeInt(h, len(st.Selected))
		}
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
		if ch := v.changes[m.SessionID]; ch != nil {
			writeStr(h, ch.Path)
			writeBool(h, ch.loading())
			writeStr(h, ch.Error)
			writeInt(h, len(ch.Files))
		}
		writeStr(h, m.InspectorLayout.Selected)
		writeStr(h, m.InspectorLayout.First)
		writeBool(h, m.InspectorLayout.Joined)
		writeFloat32(h, m.InspectorWidth)
		writeFloat32(h, m.InspectorSplitHeight)
		writeBool(h, m.InspectorRailHidden)
		if d, ok := m.Details[m.SessionID]; ok {
			writeBool(h, d.Plan != nil)
			if d.Plan != nil {
				writeStr(h, d.Plan.TurnID)
				writeStr(h, d.Plan.Explanation)
				writeInt(h, len(d.Plan.Steps))
				for _, step := range d.Plan.Steps {
					writeStr(h, step.Status)
					writeStr(h, step.Text)
				}
				writeStr(h, d.Plan.Narrative)
			}
		}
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
	writeInt(h, len(v.artideckStages))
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
	for _, r := range v.searchResults {
		writeStr(h, r.SessionID)
		writeStr(h, r.ItemID)
		writeInt(h, r.MatchStart)
		writeInt(h, r.MatchEnd)
		writeStr(h, r.Snippet)
	}
	return h.Sum64()
}

func (v *View) hashBranch() uint64 {
	h := fnv.New64a()
	writeBool(h, v.branchOpen)
	writeStr(h, v.branchSearch)
	writeStr(h, v.feedbackGitWait)
	writeInt(h, len(v.branchCheckouts))
	writeInt(h, len(v.gitLoads))
	for _, key := range sortedMapKeys(v.gitLoads) {
		gl := v.gitLoads[key]
		writeStr(h, key)
		if gl != nil {
			writeInt(h, int(gl.phase))
			writeBool(h, gl.active != nil)
			writeStr(h, gl.problem)
			writeStr(h, gl.details)
			writeBool(h, gl.showProblem)
		}
	}
	if m := v.Model; m != nil {
		writeBool(h, m.Connected)
		writeStr(h, m.ConnectionEpoch)
		for _, key := range sortedMapKeys(m.GitEpochs) {
			writeStr(h, key)
			writeStr(h, m.GitEpochs[key])
		}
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
	if v.directoryPicker != nil {
		writeStr(h, v.directoryPicker.title)
	}
	writeBool(h, v.rename != nil)
	if v.rename != nil {
		writeBool(h, v.rename.Open)
		writeBool(h, v.rename.Busy)
		writeStr(h, v.rename.Error)
		writeStr(h, v.rename.Session.ID)
		writeStr(h, v.rename.Title)
	}
	writeBool(h, v.attachmentPreview != nil)
	if v.attachmentPreview != nil {
		p := v.attachmentPreview
		writeInt(h, int(p.presence))
		writeStr(h, p.Attachment.ID)
		writeBool(h, p.Loading)
		writeBool(h, p.Saving)
		writeStr(h, p.Error)
		writeStr(h, p.SaveError)
		writeInt(h, len(p.Text))
		writeStr(h, p.Text)
		writeBool(h, p.Image != nil)
		writeBool(h, p.LoadedImage != nil)
	}
	writeBool(h, v.imageMarkupModal != nil)
	writeBool(h, v.migrationModal != nil)
	writeBool(h, v.workerUpdateConfirm != nil)
	writeBool(h, v.remoteWorkspaceOpen)
	writeBool(h, v.workspaceCreation != nil)
	writeBool(h, v.importCompletion != nil)
	writeBool(h, v.portForward != nil)
	if v.portForward != nil {
		writeBool(h, v.portForward.open)
		writeBool(h, v.portForward.busy)
		writeStr(h, v.portForward.error)
	}
	writeBool(h, v.sshHostKey != nil)
	writeBool(h, v.sshTerminal != nil)
	if v.sshTerminal != nil {
		_, phase, _, _ := v.sshTerminal.snapshot()
		writeInt(h, int(phase))
	}
	writeBool(h, v.globalSidebar != nil)
	writeFloat32(h, v.dockHeight)
	writeBool(h, v.returnToLatestVisible)
	if len(v.attachmentImages) > 0 {
		keys := make([]string, 0, len(v.attachmentImages))
		for k := range v.attachmentImages {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		writeInt(h, len(keys))
		for _, k := range keys {
			img := v.attachmentImages[k]
			writeStr(h, k)
			if img != nil {
				writeInt(h, int(img.phase))
				writeBool(h, img.Image != nil)
				writeStr(h, img.Error)
			}
		}
	}
	return h.Sum64()
}

// Keep measurement timestamps out of the revision that drives configuration pages.
type deviceHashes struct{ state, timing uint64 }

func (v *View) hashDevices() deviceHashes {
	h, timing := fnv.New64a(), fnv.New64a()
	sample := func(t *app.DeviceTiming) {
		writeBool(timing, t != nil)
		if t != nil {
			writeFloat64(timing, t.Milliseconds)
			writeInt64(timing, t.ObservedAt.UnixNano())
		}
	}
	paths := func(paths []app.DevicePathStatus) {
		for _, path := range paths {
			writeStr(timing, path.ID)
			sample(path.Timing)
		}
	}
	writeBool(h, v.devices)
	writeStr(h, v.deviceSelected)
	writeBool(h, v.deviceList)
	writeStr(h, v.deviceTab)
	writeStr(h, v.deviceSearch)
	writeBool(h, v.deviceProfile != nil)
	if p := v.deviceProfile; p != nil {
		writeBool(h, p.systemProbing)
		writeBool(h, p.systemProbe != nil)
		writeStr(h, p.systemProbeID)
		writeStr(h, p.systemProbeError)
		writeStr(h, p.agentChoice)
		writeStr(h, string(p.draft.Mode))
		writeBool(h, p.working)
		writeStr(h, p.error)
	}
	writeBool(h, v.sshAgents != nil)
	writeInt(h, int(v.sshCheck))
	if root := v.splitRoot(); root != nil && len(root.backgroundChanges) > 0 {
		keys := make([]string, 0, len(root.backgroundChanges))
		for k := range root.backgroundChanges {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		writeInt(h, len(keys))
		for _, k := range keys {
			bc := root.backgroundChanges[k]
			writeStr(h, k)
			writeStr(h, bc.epoch)
			writeStr(h, bc.previous)
			writeBool(h, bc.enable)
		}
	}
	writeStr(h, v.sshError)
	writeStr(h, v.sshRequest)
	writeInt(h, len(v.devicePower))
	writeInt(h, len(v.agentSignIns))
	if len(v.agentSignIns) > 0 {
		keys := make([]string, 0, len(v.agentSignIns))
		for k := range v.agentSignIns {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			entry := v.agentSignIns[k]
			writeStr(h, k)
			if entry != nil {
				writeStr(h, entry.status.ID)
				writeStr(h, string(entry.status.Phase))
				writeStr(h, entry.status.Challenge.Code)
				writeStr(h, entry.status.Challenge.URL)
				writeStr(h, entry.status.Message)
				writeBool(h, entry.pending)
			}
		}
	}
	writeInt(h, len(v.servicePreparations))
	writeInt(h, len(v.workerMigrations))
	writeInt(h, len(v.deviceStorageStates))
	writeBool(h, v.deviceConnectionSave != nil)
	if m := v.Model; m != nil {
		writeStr(h, m.ActiveConnection)
		writeStr(h, m.LocalDeviceID)
		writeStr(h, m.LocalDeviceName)
		writeStr(h, string(m.LocalDeviceIcon))
		writeBool(h, m.Connected)
		writeStr(h, string(m.ConnectionPhase))
		writeStr(h, m.ConnectionError)
		writeInt(h, len(m.Connections))
		for _, c := range m.Connections {
			writeStr(h, c.ID)
			writeStr(h, c.Name)
			writeStr(h, c.DeviceID)
			writeStr(h, string(c.Icon))
			writeStr(h, c.SSH.Target)
			writeStr(h, c.RelayOwner)
			writeInt(h, len(c.Routes))
		}
		writeInt(h, len(m.DeviceStates))
		if len(m.DeviceStates) > 0 {
			keys := make([]string, 0, len(m.DeviceStates))
			for k := range m.DeviceStates {
				keys = append(keys, k)
			}
			slices.Sort(keys)
			for _, k := range keys {
				st := m.DeviceStates[k]
				writeStr(h, k)
				if st == nil {
					continue
				}
				writeDeviceState(h, st)
				writeDeviceArchivePolicy(h, m, &st.Snapshot)
				writeStr(timing, k)
				sample(st.Timing)
				paths(st.Paths)
			}
		}
		if len(m.DeviceStates) == 0 {
			writeDeviceArchivePolicy(h, m, &m.Snapshot)
		}
		sample(m.ConnectionTiming)
		paths(m.DevicePaths)
		writeInt(h, len(m.DevicePaths))
		writeInt(h, len(m.PortForwards))
	}
	return deviceHashes{state: h.Sum64(), timing: timing.Sum64()}
}

func writeDeviceArchivePolicy(h hash.Hash64, m *app.Model, snapshot *domain.Snapshot) {
	if policy := snapshot.ArchivePolicy; policy != nil {
		writeInt(h, policy.Days)
		writeInt64(h, policy.Revision)
	}
	if change, ok := m.ArchivePolicyChanges[snapshot.DeviceID]; ok {
		writeStr(h, change.ID)
		writeStr(h, change.Error)
	}
}

func writeDeviceState(h hash.Hash64, st *app.DeviceState) {
	writeBool(h, st.Connected)
	writeStr(h, st.ConnectionEpoch)
	writeStr(h, st.Snapshot.DeviceID)
	writeStr(h, string(st.ConnectionPhase))
	writeStr(h, st.ConnectionError)
	writeStr(h, st.Error)
	writeInt(h, st.WorkerMinor)
	writeStr(h, string(st.Readiness.State))
	writeInt(h, len(st.Readiness.Harnesses))
	for _, hInfo := range st.Readiness.Harnesses {
		writeStr(h, hInfo.ID)
		writeStr(h, string(hInfo.State))
		writeBool(h, hInfo.ProbeQueued)
		writeInt64(h, hInfo.ProbeRetryAt)
		writeStr(h, hInfo.Error)
		writeBool(h, hInfo.Configured)
		writeBool(h, hInfo.Capabilities.ToolServices)
		app.WriteModelCatalog(h, hInfo.Models, hInfo.ModelRefresh)
	}
	writeInt(h, len(st.Paths))
	for _, p := range st.Paths {
		writeStr(h, p.ID)
		writeStr(h, string(p.Phase))
		writeStr(h, p.Error)
	}
	writeBool(h, st.WorkerService != nil)
	if ws := st.WorkerService; ws != nil {
		writeStr(h, ws.OperationID)
		writeStr(h, ws.OperationPhase)
		writeInt(h, ws.WaitSeconds)
		writeStr(h, string(ws.Phase))
		writeStr(h, ws.Message)
		writeBool(h, ws.Build != nil)
		if ws.Build != nil {
			writeStr(h, ws.Build.BuildID)
			writeInt64(h, ws.Build.BuiltAt)
			writeBool(h, ws.Build.Managed)
		}
		writeBool(h, ws.Available != nil)
		if ws.Available != nil {
			writeStr(h, ws.Available.BuildID)
			writeInt64(h, ws.Available.BuiltAt)
		}
		if ws.Background != nil {
			writeStr(h, ws.Background.State)
			writeStr(h, ws.Background.Message)
		}
	}
}

// Explicit editor actions also cover local state such as pending operations
// that is not part of the controller's device snapshot.
func (v *View) deviceDetailRevision(key string) uint64 {
	sig := v.signals()
	sig.devicesRev.Get()
	h := fnv.New64a()
	writeUint64(h, sig.deviceActionRev)
	writeDeviceState(h, v.deviceState(key))
	writeStr(h, string(v.Model.DeviceIconChoice(key)))
	writeStr(h, v.Model.LocalDeviceID)
	for _, conn := range v.Model.Connections {
		if conn.ID == key {
			writeStr(h, conn.Name)
			writeStr(h, conn.DeviceID)
			writeStr(h, conn.RelayOwner)
			for _, route := range conn.Normalized().Routes {
				writeStr(h, route.ID)
				writeStr(h, route.SSH.Target)
				writeStr(h, route.SSH.TailnetPeer)
			}
			break
		}
	}
	return h.Sum64()
}

func (v *View) hashDeviceHealth() uint64 {
	h := fnv.New64a()
	if m := v.Model; m != nil {
		writeStr(h, m.ConnectionID())
		writeBool(h, m.Connected)
		writeStr(h, string(m.ConnectionPhase))
		writeInt(h, m.WorkerMinor)
		writeBool(h, m.DeviceHealth != nil)
		if dh := m.DeviceHealth; dh != nil {
			writeInt64(h, dh.ObservedAt.UnixNano())
			writeInt(h, len(dh.Samples))
			writeBool(h, dh.KeepAwake.Available)
			writeBool(h, dh.KeepAwake.Enabled)
			writeInt64(h, dh.KeepAwake.Revision)
			writeStr(h, dh.KeepAwake.Error)
		}
		if u := v.powerUI(); u != nil {
			writeBool(h, u.pending != nil)
			if u.pending != nil {
				writeBool(h, u.pending.Enabled)
				writeInt64(h, u.pending.Revision)
			}
			writeBool(h, u.checking)
			writeStr(h, u.error)
		}
	}
	return h.Sum64()
}

func (v *View) hashTailnet() uint64 {
	h := fnv.New64a()
	writeBool(h, v.tailnet != nil)
	writeStr(h, v.sshTailnetPeer)
	writeStr(h, v.sshError)
	if m := v.Model; m != nil {
		tn := m.Tailnet
		writeStr(h, tn.State)
		writeStr(h, tn.Hostname)
		writeStr(h, tn.Network)
		writeStr(h, tn.Address)
		writeStr(h, tn.Error)
		writeStr(h, tn.OperationID)
		writeStr(h, tn.AuthURL)
		writeBool(h, tn.Authorizing)
		writeBool(h, tn.InboundEnabled)
		writeBool(h, tn.HostMigrationRequired)
		writeInt(h, len(tn.Peers))
		for _, p := range tn.Peers {
			writeStr(h, p.ID)
			writeStr(h, p.Name)
			writeStr(h, p.Address)
			writeBool(h, p.Online)
			writeBool(h, p.Measurement != nil)
			if p.Measurement != nil {
				writeStr(h, p.Measurement.Path)
				writeStr(h, p.Measurement.Region)
				writeStr(h, p.Measurement.RegionName)
				writeFloat32(h, float32(p.Measurement.Milliseconds))
				writeInt64(h, p.Measurement.ObservedAt.UnixNano())
			}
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
	if g := v.schedules; g != nil {
		writeBool(h, g.open)
		writeStr(h, g.workspace)
		writeStr(h, g.filter)
		writeStr(h, g.selected.device)
		writeStr(h, g.selected.id)
		writeStr(h, g.detail.Schedule.ID)
		writeInt64(h, g.detail.Schedule.Revision)
		writeInt(h, len(g.detail.Runs))
		writeStr(h, g.message)
		writeBool(h, g.draft != nil)
		if g.draft != nil {
			writeStr(h, g.draft.task.Zone)
			writeBool(h, g.draft.git.Applicable)
			writeInt(h, len(g.draft.git.Branches))
		}
	}
	return h.Sum64()
}

func (v *View) hashArchives() uint64 {
	h := fnv.New64a()
	writeBool(h, v.archive != nil)
	if v.archive != nil {
		writeBool(h, v.archive.open)
		writeStr(h, v.archive.viewing)
		writeBool(h, v.archive.deletion != nil)
		if del := v.archive.deletion; del != nil {
			writeBool(h, del.open)
			writeBool(h, del.busy)
			writeStr(h, del.error)
			writeInt(h, del.next)
			writeInt(h, len(del.failed))
		}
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
		if wt := v.workspaceEditor.Worktree; wt != nil {
			writeStr(h, wt.PrewarmPathsText)
		}
	}
	return h.Sum64()
}

func (v *View) hashWelcome() uint64 {
	h := fnv.New64a()
	writeStr(h, v.sshError)
	writeBool(h, v.welcome != nil)
	if f := v.welcome; f != nil {
		writeInt(h, int(f.step))
		writeStr(h, f.key)
		writeStr(h, f.error)
		writeBool(h, f.busy)
		writeInt(h, len(f.directories))
		writeBool(h, f.agents != nil)
		if f.agents != nil {
			writeBool(h, f.agents.loading)
			writeBool(h, f.agents.busy)
			writeStr(h, f.agents.error)
			writeStr(h, f.agents.openID)
			writeStr(h, f.agents.tab)
			writeInt(h, len(f.agents.catalog))
		}
	}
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
	for _, k := range sortedMapKeys(v.workspaceTools) {
		u := v.workspaceTools[k]
		writeStr(h, k)
		if u == nil {
			continue
		}
		writeStr(h, u.detailID)
		writeStr(h, u.message)
		writeStr(h, u.sourceContext)
		writeInt(h, int(u.phase))
		writeInt(h, len(u.catalog.Entries))
		for _, e := range u.catalog.Entries {
			writeStr(h, e.EntryID)
			writeStr(h, e.ConfigurationPath)
			writeBool(h, e.Configuration != nil)
			if e.Configuration != nil {
				writeBool(h, e.Configuration.Enabled)
			}
		}
	}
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
			writeBool(h, r.AutoApproving)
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
		if len(m.WorkDetails) > 0 {
			type workHashEntry struct {
				key string
				wd  domain.WorkDetail
			}
			entries := make([]workHashEntry, 0, len(m.WorkDetails))
			for k, wd := range m.WorkDetails {
				entries = append(entries, workHashEntry{key: k.DeviceID + "\x00" + k.SessionID + "\x00" + k.ID, wd: wd})
			}
			slices.SortFunc(entries, func(a, b workHashEntry) int { return strings.Compare(a.key, b.key) })
			for _, e := range entries {
				writeStr(h, e.key)
				writeStr(h, string(e.wd.Work.State))
				writeBool(h, e.wd.Work.Retired)
				writeInt(h, len(e.wd.Items))
				for i := range e.wd.Items {
					it := &e.wd.Items[i].Item
					writeStr(h, it.ID)
					writeStr(h, it.Kind)
					writeStr(h, it.Status)
					writeBool(h, it.Final)
					writeInt(h, len(it.Text))
				}
			}
		}
		writeBool(h, m.OrchestrationPolicy != nil)
		writeInt(h, len(m.OrchestrationPolicies))
		if d, ok := m.Details[m.SessionID]; ok {
			writeInt(h, len(d.Works))
			for i := range d.Works {
				w := &d.Works[i]
				writeStr(h, w.ID)
				writeStr(h, string(w.State))
				writeBool(h, w.Retired)
				writeStr(h, w.Title)
				writeStr(h, w.Latest)
				writeStr(h, w.TurnID)
				writeStr(h, w.SourceItemID)
				writeBool(h, w.CanSteer)
				writeBool(h, w.CanContinue)
				writeInt64(h, w.Revision)
				if w.StartedAt != nil {
					writeInt64(h, w.StartedAt.UnixNano())
				}
				if w.CompletedAt != nil {
					writeInt64(h, w.CompletedAt.UnixNano())
				}
				if w.DurationMS != nil {
					writeInt64(h, *w.DurationMS)
				}
			}
			writeInt(h, len(d.DelegatedChildren))
			for i := range d.DelegatedChildren {
				ch := &d.DelegatedChildren[i]
				writeStr(h, ch.ID)
				writeStr(h, ch.SessionID)
				writeStr(h, ch.State)
				writeStr(h, ch.Phase)
				writeStr(h, ch.Latest)
				writeStr(h, ch.Title)
				writeBool(h, ch.Cleared)
			}
		}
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
		writeStr(h, string(p.ProcessMode))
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
		writeInt(h, len(m.Connections))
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

func writeFloat64(h interface{ Write([]byte) (int, error) }, v float64) {
	writeUint64(h, math.Float64bits(v))
}

func writeOptInt64(h interface{ Write([]byte) (int, error) }, v *int64) {
	writeBool(h, v != nil)
	if v != nil {
		writeInt64(h, *v)
	}
}

func writeOptTime(h interface{ Write([]byte) (int, error) }, t *time.Time) {
	writeBool(h, t != nil)
	if t != nil {
		writeInt64(h, t.UnixNano())
	}
}

func writeTurnHash(h interface{ Write([]byte) (int, error) }, t *domain.Turn) {
	writeStr(h, t.ID)
	writeStr(h, string(t.Status))
	writeStr(h, t.Error)
	writeStr(h, t.StopReason)
	writeStr(h, t.Presentation)
	writeStr(h, t.HarnessID)
	writeStr(h, t.Model)
	writeStr(h, t.Effort)
	writeStr(h, t.ServiceTier)
	writeInt64(h, t.Order)
	writeOptTime(h, t.StartedAt)
	writeOptTime(h, t.CompletedAt)
	writeOptInt64(h, t.DurationMS)
	writeOptInt64(h, t.InputTokens)
	writeOptInt64(h, t.OutputTokens)
	writeOptInt64(h, t.CachedInputTokens)
	writeOptInt64(h, t.ReasoningOutputTokens)
	writeOptInt64(h, t.CacheWriteTokens)
	writeBool(h, t.CostUSD != nil)
	if t.CostUSD != nil {
		writeFloat64(h, *t.CostUSD)
	}
	writeBool(h, t.Retry != nil)
	if t.Retry != nil {
		writeInt(h, t.Retry.Attempt)
		writeInt(h, t.Retry.MaxAttempts)
		writeInt64(h, t.Retry.DelayMS)
		writeOptTime(h, t.Retry.RetryAt)
		writeStr(h, t.Retry.Reason)
	}
	writeBool(h, t.Failure != nil)
	if t.Failure != nil {
		writeStr(h, t.Failure.Class)
		writeStr(h, t.Failure.Code)
		writeStr(h, t.Failure.Detail)
		writeStr(h, t.Failure.VerificationURL)
	}
	writeBool(h, t.UsageLimit != nil)
	if t.UsageLimit != nil {
		writeOptTime(h, t.UsageLimit.ResetAt)
	}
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
