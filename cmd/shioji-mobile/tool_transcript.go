//go:build ios || android

package main

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"shioji/internal/app"
	"shioji/internal/conversationui"
	"shioji/internal/domain"
	"shioji/internal/mobileclient"
)

const (
	mobileToolTextSize          = conversationui.ActivityTextSize
	mobileToolGlyphSlot         = transcriptGlyphSlot
	mobileToolTimelineInset     = 10
	mobileToolTextColumn        = mobileToolTimelineInset + mobileToolGlyphSlot + mobileToolRowGap
	mobileToolRowGap            = conversationui.ActivityDetailGap
	mobileToolSummaryGap        = conversationui.ActivityGap
	mobileToolRevealBottomInset = 8
)

func mobileToolDisclosureEase(t float32) float32 {
	u := 1 - max(0, min(1, t))
	return 1 - u*u
}

func mobileToolDisclosureEaseInverse(y float32) float32 {
	clamped := max(0, min(1, y))
	return 1 - float32(math.Sqrt(float64(1-clamped)))
}

var (
	toolThinkingSymbol = mobileToolTimelineSymbol(conversationui.ThinkingIconPath)
	toolGroupSymbol    = mobileToolTimelineSymbol(conversationui.ToolGroupIconPath)
	toolTerminalSymbol = mobileToolTimelineSymbol(conversationui.CommandIconPath)
	toolGitSymbol      = mobileToolTimelineSymbol(conversationui.GitCommandIconPath)
	toolFileReadSymbol = mobileToolTimelineSymbol(conversationui.FileReadIconPath)
	toolFileEditSymbol = mobileToolTimelineSymbol(conversationui.FileEditIconPath)
	toolSearchSymbol   = mobileToolTimelineSymbol(conversationui.SearchIconPath)
	toolWebSymbol      = mobileToolTimelineSymbol(conversationui.WebIconPath)
	toolMCPSymbol      = mobileToolTimelineSymbol(conversationui.MCPIconPath)
	toolImageSymbol    = mobileToolTimelineSymbol(conversationui.ImageIconPath)
	toolWaitSymbol     = mobileToolTimelineSymbol(conversationui.WaitIconPath)
	toolAgentsSymbol   = mobileToolTimelineSymbol(conversationui.AgentsIconPath)
	toolReviewSymbol   = mobileToolTimelineSymbol(conversationui.ReviewIconPath)
	toolWrenchSymbol   = mobileToolTimelineSymbol(conversationui.ToolWrenchIconPath)
	toolSkillSymbol    = mobileToolTimelineSymbol(conversationui.SkillIconPath)
	toolTasksSymbol    = mobileToolTimelineSymbol(conversationui.TasksIconPath)
	toolContextSymbol  = mobileToolTimelineSymbol(conversationui.ContextIconPath)
	toolCompactSymbol  = mobileToolTimelineSymbol(conversationui.CompactIconPath)
	toolGoalSymbol     = mobileToolTimelineSymbol(conversationui.GoalIconPath)
	toolShieldSymbol   = mobileToolTimelineSymbol(conversationui.ShieldIconPath)
	toolQuestionSymbol = mobileToolTimelineSymbol(conversationui.QuestionIconPath)
	toolCheckSymbol    = mobileToolTimelineSymbol(conversationui.CheckIconPath)
	toolChevronSymbol  = toolTranscriptSymbol("M6 8l4 4 4-4")
	latestMobileSymbol = toolTranscriptSymbol("M5 7.5l5 5 5-5")
)

func toolTranscriptSymbol(path string) *ui.SVG {
	return ui.MustParseSVG([]byte(`<svg viewBox="0 0 20 20" xmlns="http://www.w3.org/2000/svg"><path d="` + path + `" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"/></svg>`))
}

const mobileToolIconSlot = 14

// Normalize each monochrome path by optical area and constant stroke weight so
// narrow, square, and wide glyphs match the desktop transcript scale inside the
// 14-DIP mobile icon slot.
func mobileToolTimelineSymbol(path string) *ui.SVG {
	return conversationui.OpticalNormalize(path, conversationui.MobileTranscriptIconSpec)
}

func mobileToolTimelineIcon(presentation string) *ui.SVG {
	switch presentation {
	case "command":
		return toolTerminalSymbol
	case "file-read", "files":
		return toolFileReadSymbol
	case "file-edit":
		return toolFileEditSymbol
	case "search":
		return toolSearchSymbol
	case "web":
		return toolWebSymbol
	case "mcp":
		return toolMCPSymbol
	case "image":
		return toolImageSymbol
	case "wait":
		return toolWaitSymbol
	case "agents":
		return toolAgentsSymbol
	case "review":
		return toolReviewSymbol
	case "reasoning":
		return toolThinkingSymbol
	case "skill":
		return toolSkillSymbol
	case "tasks":
		return toolTasksSymbol
	case "context":
		return toolContextSymbol
	case "compaction":
		return toolCompactSymbol
	case domain.GoalContinuationPresentation:
		return toolGoalSymbol
	case domain.WorkContinuationPresentation:
		return toolAgentsSymbol
	case domain.AutomaticApprovalPresentation:
		return toolShieldSymbol
	default:
		return toolWrenchSymbol
	}
}

func mobileToolItemIcon(item domain.Item) *ui.SVG {
	return mobileToolItemIconWithTitle(item, conversationui.ParseToolTitle(item))
}

func mobileToolItemIconWithTitle(item domain.Item, info conversationui.ToolTitleInfo) *ui.SVG {
	if domain.ReasoningSummary(item) {
		return toolThinkingSymbol
	}
	if info.IconPresentation != "" {
		return mobileToolTimelineIcon(info.IconPresentation)
	}
	if commandTool(item) {
		if conversationui.IsGitCommand(conversationui.ToolCommand(item)) {
			return toolGitSymbol
		}
		return toolTerminalSymbol
	}
	return mobileToolTimelineIcon(item.Presentation)
}

type mobileStandaloneReasoning struct {
	itemID           string
	turnID           string
	label            string
	wasLive          bool
	wasOpen          bool
	openFraction     float32
	bodyReported     float32
	bodyNatural      float32
	collapseStarted  time.Time
	collapseDuration time.Duration
	capturedAt       time.Time
	lineHeight       float32
	hasBody          bool
	phase            time.Time
	started          *time.Time
	settledIcon      *ui.SVG
}

type mobileToolGroupMorph struct {
	origin         mobileStandaloneReasoning
	started        time.Time
	duration       time.Duration
	ease           func(float32) float32
	wasOpen        bool
	fromFraction   float32
	bodyNatural    float32
	lineHeight     float32
	closingY0      float32
	closingV0      float32
	chevronStarted time.Time
	openIDs        map[string]bool
	keepStatus     bool
}

func (m *mobileToolGroupMorph) elapsedFraction(now time.Time) float32 {
	if m == nil || m.duration <= 0 {
		return 1
	}
	elapsed := now.Sub(m.started)
	if elapsed <= 0 {
		return 0
	}
	if elapsed >= m.duration {
		return 1
	}
	return float32(elapsed) / float32(m.duration)
}

func (m *mobileToolGroupMorph) progress(now time.Time, reduce bool) float32 {
	if m == nil || reduce || m.duration <= 0 {
		return 0
	}
	elapsed := now.Sub(m.started)
	if elapsed >= m.duration {
		return 0
	}
	t := min(1, max(0, float32(elapsed)/float32(m.duration)))
	ease := m.ease
	if ease == nil {
		ease = ui.EaseInOut
	}
	return max(1e-4, 1-ease(t))
}

func (m *mobileToolGroupMorph) statusBaseHeight() float32 {
	lh := m.lineHeight
	if lh <= 0 {
		lh = 18
	}
	return lh + float32(transcriptItemGap)/2
}

func (m *mobileToolGroupMorph) closingModel() conversationui.ToolClosingMorph {
	if m == nil {
		return conversationui.ToolClosingMorph{}
	}
	s := m.statusBaseHeight()
	return conversationui.ToolClosingMorph{
		WasOpen:        m.wasOpen,
		BodyNatural:    m.bodyNatural,
		ClosingY0:      m.closingY0,
		ClosingV0:      m.closingV0,
		Started:        m.started,
		ChevronStarted: m.chevronStarted,
		Duration:       m.duration,
		Geom: conversationui.ClosingMorphGeometry{
			StatusBase:    s,
			HeadBase:      float32(transcriptItemGap) / 2,
			HeadExtra:     float32(mobileToolRowGap) - float32(transcriptItemGap)/2,
			StatusTopMax:  float32(transcriptItemGap),
			StatusAndGaps: s + float32(mobileToolRowGap) + float32(transcriptItemGap)/2,
			BodyInset:     mobileToolRowGap,
		},
	}
}

func (m *mobileToolGroupMorph) closingY(now time.Time) float32 { return m.closingModel().ClosingY(now) }
func (m *mobileToolGroupMorph) closingHeadingBottom(now time.Time) float32 {
	return m.closingModel().HeadingBottom(now)
}
func (m *mobileToolGroupMorph) closingBodyProgress(now time.Time) float32 {
	return m.closingModel().BodyProgress(now)
}
func (m *mobileToolGroupMorph) closingBodyOpacity(now time.Time) float32 {
	return m.closingModel().BodyOpacity(now)
}
func (m *mobileToolGroupMorph) closingStatusTop(now time.Time) float32 {
	return m.closingModel().StatusTop(now)
}
func (m *mobileToolGroupMorph) closingStatusReveal(now time.Time) float32 {
	return m.closingModel().StatusReveal(now)
}
func (m *mobileToolGroupMorph) closingChevronAngle(now time.Time) float32 {
	return m.closingModel().ChevronAngle(now, mobileToolDisclosureDuration)
}

type mobileToolTrailingProgress struct {
	active  bool
	phase   string
	started *time.Time
}

type mobileObserveStamp struct {
	projection         *mobileTranscriptProjection
	transcriptFirst    *mobileclient.TranscriptRow
	transcriptLen      int
	itemsFirst         *domain.Item
	itemsLen           int
	groupCount         int
	disclosureVersion  uint64
	toolsShowProgress  bool
	liveReasoning      string
	liveEmptyReasoning bool
	liveCompaction     string
	recovering         bool
	canAnimate         bool
	fromReplyFooter    bool
	reduceMotion       bool
}

type mobileDisplayRowsStamp struct {
	projection          *mobileTranscriptProjection
	transcriptFirst     *mobileclient.TranscriptRow
	transcriptLen       int
	itemsFirst          *domain.Item
	itemsLen            int
	groupCount          int
	disclosureVersion   uint64
	phase               string
	hasStarted          bool
	startedUnixNano     int64
	sweepPhaseUnix      int64
	observed            bool
	liveCompaction      string
	recoveringToolGroup string
	immediate           bool
	offset              int
	reduceMotion        bool
}

const (
	mobileProgressFadeDuration    = 140 * time.Millisecond
	mobileProgressReclaimDuration = 180 * time.Millisecond
)

// mobileProgressHandoff aliases the unified cross-platform ToolToProseHandoff.
type mobileProgressHandoff = conversationui.ToolToProseHandoff

func (t *mobileToolTimeline) toolIndicatorOrigin(prevGroup string, fromFold bool, groups map[int]mobileclient.ToolGroup) (float32, float32) {
	var originY, originX float32

	if fromFold {
		if r, ok := t.rowBounds[prevGroup]; ok && r.Y > 0 {
			originY = r.Y
		}
		for _, g := range groups {
			if g.Key == prevGroup {
				font := mobileStatusFont(mobileToolTextSize)
				originX = mobileSingleLineTextWidth(fmt.Sprintf("%d 次工具调用", g.Count), font) + mobileToolSummaryGap
				break
			}
		}
	} else {
		if r, ok := t.rowBounds[transcriptToolStatusKey(prevGroup)]; ok && r.Y > 0 {
			originY = r.Y
		} else if r, ok := t.rowBounds[prevGroup]; ok && r.Y > 0 {
			originY = r.Y
		}
	}
	return originY, originX
}

func (t *mobileToolTimeline) syncProgressHandoff(prevGroup, prevTurn, workTurn string, prevOwner conversationui.IndicatorOwner, groups map[int]mobileclient.ToolGroup, toolsShowProgress bool, liveReasoning string, lastIsAssistant, canAnimate bool) {
	c := ui.Current()
	if !canAnimate || c.Preferences().ReduceMotion || workTurn == "" || ((toolsShowProgress || liveReasoning != "") && (t.handoff == nil || t.handoff.Group == "")) {
		t.handoff = nil
		return
	}
	if t.handoff != nil && t.handoff.Turn != workTurn {
		t.handoff = nil
	}
	if t.handoff == nil && prevGroup != "" && prevTurn == workTurn && lastIsAssistant {
		t.proseOffset = nil
		fadeAt := c.Now()
		prev := t.trailing[prevGroup]
		fromKind := prevOwner.Kind
		if fromKind != conversationui.IndicatorOwnerFoldedTool && fromKind != conversationui.IndicatorOwnerExpandedTool {
			if t.motions[prevGroup] == nil {
				fromKind = conversationui.IndicatorOwnerFoldedTool
			} else {
				fromKind = conversationui.IndicatorOwnerExpandedTool
			}
		}
		fromFold := fromKind == conversationui.IndicatorOwnerFoldedTool
		originY, originX := t.toolIndicatorOrigin(prevGroup, fromFold, groups)
		originScrollY := t.scrollY
		t.handoff = &mobileProgressHandoff{
			Group:         prevGroup,
			Turn:          workTurn,
			FadeAt:        fadeAt,
			Label:         prev.phase,
			Started:       prev.started,
			OriginY:       originY,
			OriginScrollY: originScrollY,
			OriginX:       originX,
			FromFold:      fromFold,
			FromKind:      fromKind,
		}
	}
	if t.handoff != nil {
		if t.handoff.Active(c.Now(), ui.Untrack(c.Preferences).ReduceMotion) {
			t.requestFrame()
		} else {
			t.handoff = nil
		}
	}
}

func (t *mobileToolTimeline) closingProseGroup() *mobileToolDisclosure {
	h := t.handoff
	if h != nil && h.FromKind == conversationui.IndicatorOwnerExpandedTool {
		if m := t.motions[h.Group]; m != nil && m.from == 1 && m.to == 0 && m.start.Equal(h.FadeAt) {
			return m
		}
	}
	return nil
}

type mobileToolStopMotion struct {
	stop    *mobileSessionStop
	started time.Time
	folded  bool
}

func (m *mobileToolStopMotion) fraction(now time.Time) float32 {
	if m == nil || m.started.IsZero() {
		return 1
	}
	elapsed := now.Sub(m.started)
	if elapsed >= mobileReplyFade {
		return 1
	}
	return ui.EaseOut(max(0, float32(elapsed)/float32(mobileReplyFade)))
}

func (t *mobileToolTimeline) syncToolStopMotion(stop *mobileSessionStop, turns []domain.Turn, groupOpen map[string]bool, canAnimate bool) {
	c := ui.Current()
	if !canAnimate || c.Preferences().ReduceMotion {
		t.toolStop = nil
		return
	}
	if motion := t.toolStop; motion != nil {
		if motion.stop.err == "" && motion.fraction(c.Now()) < 1 {
			interrupted := slices.ContainsFunc(turns, func(turn domain.Turn) bool {
				return turn.ID == motion.stop.turn && turn.Status == domain.ExecutionInterrupted
			})
			if stop == motion.stop || interrupted {
				t.requestFrame()
				return
			}
		}
		t.toolStop = nil
	}
	if stop != nil && stop.pending() && stop.toolGroup != "" && t.runningGroup == stop.toolGroup && t.runningTurn == stop.turn {
		t.toolStop = &mobileToolStopMotion{
			stop:    stop,
			started: c.Now(),
			folded:  !groupOpen[stop.toolGroup],
		}
		t.requestFrame()
	}
}

type mobilePendingToolReveal struct {
	group    string
	headingY float32
	start    time.Time
	duration time.Duration
}

type mobileToolTimeline struct {
	thread             string
	bodies             map[string]*bool
	disclosureVersion  uint64
	projection         *mobileTranscriptProjection
	observeStamp       mobileObserveStamp
	observeValid       bool
	displayStamp       mobileDisplayRowsStamp
	displayValid       bool
	cachedDisplay      []mobileTranscriptDisplayRow
	cachedBaseToDisp   []int
	motionStamp        mobileDisplayRowsStamp
	motionDisplayValid bool
	motionDisplay      []mobileTranscriptDisplayRow
	motionBaseToDisp   []int
	hasLiveOpenGroup   bool
	activeTurn         string
	runningGroup       string
	runningTurn        string
	runningReasoning   string
	showingProgressRow bool
	prevFooterCaption  string
	proseOffset        *float32
	pinnedProse        bool
	prepSweepStart     time.Time
	liveSweepStart     time.Time
	indicatorState     conversationui.IndicatorTurnState
	phaseFade          *conversationui.IndicatorLabelCrossfade
	titleCache         *conversationui.ToolTitleCache
	rowBounds          map[any]ui.Rect
	scrollY            float32
	viewport           ui.Rect
	handoffs           map[any]*mobileIndicatorHandoff
	emptyReasonProj    *mobileTranscriptProjection
	emptyReasonID      string
	emptyReasonIdx     int
	emptyReasonItems   []domain.Item
	emptyReasonRows    []mobileclient.TranscriptRow
	foldedHandoff      map[any]bool
	handoff            *mobileProgressHandoff
	toolStop           *mobileToolStopMotion
	pendingReveal      *mobilePendingToolReveal
	keepStatus         map[string]bool
	groupKeys          map[string]string
	morphs             map[string]*mobileToolGroupMorph
	standalone         map[string]mobileStandaloneReasoning
	seenGroups         map[string]bool
	motions            map[string]*mobileToolDisclosure
	lastOpen           map[string]bool
	arrivals           map[string]mobileToolCallArrivals
	trailing           map[string]mobileToolTrailingProgress
	sweepStarts        map[string]time.Time
	lastLives          map[string]*mobileToolLiveExitState
	tick               *ui.Signal[uint64]
	ctx                *ui.Context
	frameRunning       bool
	mobileclient.ToolTimeline
}

type mobileToolLiveExitState struct {
	count     conversationui.IndicatorCount
	handedOff bool
	mobileReasoningLiveState
	exitAnim *ui.Animated
}

func (t *mobileToolTimeline) ensureTick() *ui.Signal[uint64] {
	if t.tick == nil {
		t.tick = ui.NewSignal(uint64(0))
	}
	if c := ui.TryCurrent(); c != nil {
		t.ctx = c
	}
	return t.tick
}

func (t *mobileToolTimeline) wake() {
	if t == nil || t.tick == nil {
		return
	}
	run := func() {
		t.tick.Update(func(v uint64) uint64 { return v + 1 })
	}
	if t.ctx != nil && ui.TryCurrent() == nil {
		t.ctx.Batch(run)
		return
	}
	run()
}

func (t *mobileToolTimeline) requestFrame() {
	if t == nil || t.frameRunning {
		return
	}
	t.frameRunning = true
	var done bool
	ui.OnFrame(func(_ ui.Frame) bool {
		done = true
		t.frameRunning = false
		if t.tick != nil {
			t.tick.Update(func(v uint64) uint64 { return v + 1 })
		}
		return false
	})
	ui.OnCleanup(func() {
		if !done {
			t.frameRunning = false
		}
	})
}

func (t *mobileToolTimeline) liveExitStateFor(key string, initial float32) *mobileToolLiveExitState {
	anim := ui.Animation{Duration: mobileReplyFade, Ease: ui.EaseOut}
	if t == nil {
		return &mobileToolLiveExitState{
			exitAnim: ui.NewAnimated(initial, anim),
		}
	}
	if t.lastLives == nil {
		t.lastLives = make(map[string]*mobileToolLiveExitState)
	}
	st := t.lastLives[key]
	cur := initial
	if st == nil {
		if len(t.lastLives) > 128 {
			clear(t.lastLives)
		}
		st = &mobileToolLiveExitState{}
		t.lastLives[key] = st
	} else if st.exitAnim != nil {
		cur = st.exitAnim.Peek()
	}
	st.exitAnim = ui.NewAnimated(cur, anim)
	return st
}

func mobileTranscriptListBounds(list *mobileTranscriptList) ui.Rect {
	if list == nil || list.el == nil || !list.el.Valid() {
		return ui.Rect{}
	}
	return list.el.LayoutBounds()
}

func (t *mobileToolTimeline) disambiguateGroup(groupKey string, items []domain.Item) map[string]*conversationui.ToolTitleInfo {
	if t.titleCache == nil || t.titleCache.SessionID != t.thread {
		t.titleCache = conversationui.NewToolTitleCache(t.thread)
	}
	return t.titleCache.DisambiguateGroup(groupKey, items)
}

type mobileTranscriptRowKind uint8

const (
	mobileRowNormal mobileTranscriptRowKind = iota
	mobileRowToolHeading
	mobileRowToolItem
	mobileRowToolStatus
	mobileRowToolGap
)

type mobileTranscriptDisplayRow struct {
	kind                  mobileTranscriptRowKind
	row                   mobileclient.TranscriptRow
	baseIndex             int
	group                 mobileclient.ToolGroup
	itemIndex             int
	groupPos              int
	groupLen              int
	hasTail               bool
	lastInGrp             bool
	reveal                float32
	morphP                float32
	morph                 *mobileToolGroupMorph
	outside               bool
	keepStatus            bool
	recoveringPlaceholder bool
	hasOutgoing           bool
	outgoingFade          float32
	outgoingSlot          float32
	gapKey                string
	trailing              mobileToolTrailingProgress
	sweepStart            time.Time
	titleInfo             *conversationui.ToolTitleInfo
}

type transcriptToolItemKey string
type transcriptToolStatusKey string
type transcriptToolGapKey string

func (t *mobileToolTimeline) activeMorph(groupKey string) (*mobileToolGroupMorph, float32) {
	c := ui.Current()
	if t == nil || t.morphs == nil {
		return nil, 0
	}
	m := t.morphs[groupKey]
	if m == nil {
		return nil, 0
	}
	p := m.progress(c.Now(), c.Preferences().ReduceMotion)
	if p <= 0 {
		return nil, 0
	}
	return m, p
}

func (t *mobileToolTimeline) observeTranscript(projection *mobileTranscriptProjection, transcript []mobileclient.TranscriptRow, items []domain.Item, groups map[int]mobileclient.ToolGroup, toolsShowProgress bool, liveReasoning string, liveEmptyReasoning bool, liveCompaction string, recovering, canAnimate, fromReplyFooter bool, rawItems ...[]domain.Item) {
	c := ui.Current()
	now := c.Now()
	reduce := c.Preferences().ReduceMotion
	t.advanceIndicatorHandoffs(now, reduce)
	stamp := mobileObserveStamp{
		projection:         projection,
		transcriptFirst:    firstTranscriptEntry(transcript),
		transcriptLen:      len(transcript),
		itemsFirst:         firstTranscriptEntry(items),
		itemsLen:           len(items),
		groupCount:         len(groups),
		disclosureVersion:  t.disclosureVersion,
		toolsShowProgress:  toolsShowProgress,
		liveReasoning:      liveReasoning,
		liveEmptyReasoning: liveEmptyReasoning,
		liveCompaction:     liveCompaction,
		recovering:         recovering,
		canAnimate:         canAnimate,
		fromReplyFooter:    fromReplyFooter,
		reduceMotion:       reduce,
	}
	if t.observeValid && t.observeStamp == stamp {
		for key, morph := range t.morphs {
			if morph.progress(now, reduce) <= 0 {
				delete(t.morphs, key)
			} else {
				t.requestFrame()
			}
		}
		return
	}
	presentGroups := make(map[string]bool, len(groups))
	var nextStandalone map[string]mobileStandaloneReasoning
	for _, row := range transcript {
		if row.Footer != "" {
			continue
		}
		item := items[row.First]
		group, ok := groups[row.First]
		if !ok {
			if domain.ReasoningSummary(item) {
				if nextStandalone == nil {
					nextStandalone = make(map[string]mobileStandaloneReasoning)
				}
				wasLive := liveEmptyReasoning && item.ID == liveReasoning
				if prev, exists := t.standalone[item.ID]; exists {
					prev.wasLive = wasLive
					if prev.wasOpen && prev.bodyReported > 0.5 {
						prev.wasOpen = true
					}
					nextStandalone[item.ID] = prev
				} else {
					display := conversationui.ReasoningForDisplay(item)
					label := display.Name
					if label == "" {
						label = "思考摘要"
					}
					if wasLive {
						label = "正在思考"
					}
					hasBody := display.Text != "" || len(display.Parts) != 0 || len(display.Files) != 0 || display.Truncated
					nextStandalone[item.ID] = mobileStandaloneReasoning{
						itemID:  item.ID,
						turnID:  item.TurnID,
						label:   label,
						wasLive: wasLive,
						hasBody: hasBody,
					}
				}
			} else if domain.ContextCompaction(item) {
				if nextStandalone == nil {
					nextStandalone = make(map[string]mobileStandaloneReasoning)
				}
				wasLive := liveCompaction != "" && item.ID == liveCompaction
				settledIcon := toolCompactSymbol
				if item.Status == string(domain.ExecutionCompleted) {
					settledIcon = toolCheckSymbol
				}
				if prev, exists := t.standalone[item.ID]; exists {
					prev.wasLive = wasLive
					prev.turnID = item.TurnID
					prev.label = mobileCompactionTitle(item, wasLive, recovering, false)
					prev.settledIcon = settledIcon
					nextStandalone[item.ID] = prev
				} else {
					nextStandalone[item.ID] = mobileStandaloneReasoning{
						itemID:      item.ID,
						turnID:      item.TurnID,
						label:       mobileCompactionTitle(item, wasLive, recovering, false),
						wasLive:     wasLive,
						settledIcon: settledIcon,
					}
				}
			}
			continue
		}
		presentGroups[group.Key] = true
		if t.seenGroups != nil && !t.seenGroups[group.Key] && toolsShowProgress && group.Live && group.Open && fromReplyFooter {
			if t.keepStatus == nil {
				t.keepStatus = make(map[string]bool)
			}
			t.keepStatus[group.Key] = true
		}
		if t.keepStatus[group.Key] && (!group.Open || !group.Live) {
			delete(t.keepStatus, group.Key)
		}
		if t.seenGroups != nil && !t.seenGroups[group.Key] && len(t.standalone) > 0 {
			var origin mobileStandaloneReasoning
			found := false
			if domain.ReasoningSummary(item) || domain.ContextCompaction(item) {
				origin, found = t.standalone[item.ID]
			}
			if !found {
				for k := row.First - 1; k >= 0 && items[k].TurnID == item.TurnID && domain.HistorySpacer(items[k]); k-- {
					if domain.ReasoningSummary(items[k]) {
						if prev, exists := t.standalone[items[k].ID]; exists {
							origin, found = prev, true
							break
						}
					}
				}
			}
			if !found && len(rawItems) > 0 && rawItems[0] != nil {
				raw := rawItems[0]
				if at := slices.IndexFunc(raw, func(x domain.Item) bool { return x.ID == item.ID }); at > 0 {
					for k := at - 1; k >= 0 && raw[k].TurnID == item.TurnID && domain.HistorySpacer(raw[k]); k-- {
						if domain.ReasoningSummary(raw[k]) {
							if prev, exists := t.standalone[raw[k].ID]; exists {
								origin, found = prev, true
								break
							}
						}
					}
				}
			}
			if found && (origin.turnID == "" || origin.turnID == item.TurnID) {
				if t.groupKeys == nil {
					t.groupKeys = make(map[string]string)
				}
				t.groupKeys[group.Key] = origin.itemID
				openIDs := make(map[string]bool)
				if origin.wasOpen {
					openIDs[origin.itemID] = true
				}
				for j := row.First; j < row.End; j++ {
					if prev, exists := t.standalone[items[j].ID]; exists && prev.wasOpen {
						openIDs[items[j].ID] = true
					}
				}
				keepStatus := toolsShowProgress && group.Live && !origin.wasLive && (group.Open || origin.wasOpen || fromReplyFooter)
				startFrac := origin.openFraction
				if origin.wasOpen && startFrac <= 0 {
					startFrac = 1
				}
				if !origin.wasOpen {
					startFrac = 0
				}
				if canAnimate && !reduce {
					morphEase := ui.EaseInOut
					morphDur := mobileReasoningMorph
					// The folded title and its original row share one timeline.
					if h := t.handoffs[group.Key]; origin.wasLive && !group.Open && h != nil && h.Label != nil {
						morphDur = h.Label.Duration
					}
					morphStart := now
					closingY0 := float32(0)
					closingV0 := float32(0)
					chevronStart := now
					lh := origin.lineHeight
					if lh <= 0 {
						lh = mobileStatusLineHeight(mobileStatusFont(mobileToolTextSize))
					}
					if keepStatus && !group.Open {
						bodyH := float32(0)
						if origin.wasOpen {
							bodyH = origin.bodyReported
							if bodyH <= 0 && origin.bodyNatural > 0 {
								bodyH = origin.bodyNatural * startFrac
							}
						}
						closingY0 = bodyH + lh + float32(transcriptItemGap)
						if t.rowBounds != nil {
							if footR, ok := t.rowBounds["turn-footer:"+item.TurnID]; ok && footR.Y > 0 {
								if origR, ok2 := t.rowBounds[origin.itemID]; ok2 && origR.Y > 0 && footR.Y > origR.Y {
									closingY0 = max(closingY0, footR.Y-origR.Y)
								}
							}
						}
						continuingCollapse := origin.wasOpen && !origin.collapseStarted.IsZero() && origin.collapseDuration > 0 &&
							origin.bodyNatural > 0 && origin.bodyReported > 0.5 && origin.bodyReported < origin.bodyNatural-0.5
						if continuingCollapse {
							if !origin.capturedAt.IsZero() && origin.capturedAt.Before(now) && now.Sub(origin.capturedAt) <= 50*time.Millisecond {
								morphStart = origin.capturedAt
							}
							f := max(0, min(1, origin.bodyReported/origin.bodyNatural))
							v0 := -3 * origin.bodyNatural / float32(origin.collapseDuration.Seconds()) * float32(math.Pow(float64(f), 2.0/3.0))
							closingV0 = v0
							chevronStart = origin.collapseStarted
							if absV0 := -v0; absV0 > 1 {
								idealSec := 2.6 * float64(closingY0) / float64(absV0)
								morphDur = max(160*time.Millisecond, min(280*time.Millisecond, time.Duration(idealSec*float64(time.Second))))
							}
						} else if !origin.wasOpen {
							morphDur = 220 * time.Millisecond
						}
					} else if origin.wasOpen && group.Open && startFrac < 0.99 {
						morphEase = ui.EaseOut
					}
					if t.morphs == nil {
						t.morphs = make(map[string]*mobileToolGroupMorph)
					}
					t.morphs[group.Key] = &mobileToolGroupMorph{
						origin:         origin,
						started:        morphStart,
						duration:       morphDur,
						ease:           morphEase,
						wasOpen:        origin.wasOpen,
						fromFraction:   startFrac,
						bodyNatural:    origin.bodyNatural,
						lineHeight:     lh,
						closingY0:      closingY0,
						closingV0:      closingV0,
						chevronStarted: chevronStart,
						openIDs:        openIDs,
						keepStatus:     keepStatus,
					}
					t.requestFrame()
				}
			}
		}
	}
	t.seenGroups = presentGroups
	t.standalone = nextStandalone
	for key := range t.groupKeys {
		if !presentGroups[key] {
			delete(t.groupKeys, key)
		}
	}
	for key := range t.keepStatus {
		if !presentGroups[key] {
			delete(t.keepStatus, key)
		}
	}
	for key, morph := range t.morphs {
		if !presentGroups[key] || morph.progress(now, reduce) <= 0 {
			delete(t.morphs, key)
		} else {
			t.requestFrame()
		}
	}
	t.observeStamp = stamp
	t.observeValid = true
}

func (t *mobileToolTimeline) Toggle(key string) {
	t.ToolTimeline.Toggle(key)
	t.disclosureVersion++
	t.displayValid = false
	t.wake()
}

func (t *mobileToolTimeline) ToggleAnimated(key string, toOpen bool, maxHeight float32, fromEnd bool) time.Duration {
	c := ui.Current()
	t.Toggle(key)
	target := float32(0)
	if toOpen {
		target = 1
	}
	now := c.Now()
	from := 1 - target
	if t.motions != nil {
		if m := t.motions[key]; m != nil {
			from, _ = m.position(now)
			// Keep the locked reveal budget when reversing mid-flight so the
			// visible height curve remains continuous without jumping.
			if m.maxHeight > 0 {
				maxHeight = m.maxHeight
			}
		}
	}
	if t.motions == nil {
		t.motions = make(map[string]*mobileToolDisclosure)
	}
	if c.Preferences().ReduceMotion {
		delete(t.motions, key)
		t.wake()
		return 0
	}
	distance := max(target-from, from-target)
	duration := time.Duration(float32(mobileToolDisclosureDuration) * distance)
	t.motions[key] = &mobileToolDisclosure{
		from:      from,
		to:        target,
		start:     now,
		duration:  duration,
		maxHeight: maxHeight,
		fromEnd:   fromEnd,
	}
	t.wake()
	t.requestFrame()
	return duration
}

type mobileToolDisclosure struct {
	from, to  float32
	start     time.Time
	duration  time.Duration
	maxHeight float32
	fromEnd   bool
	ease      func(float32) float32
}

func (m *mobileToolDisclosure) position(now time.Time) (float32, bool) {
	elapsed := max(0, now.Sub(m.start))
	if elapsed >= m.duration {
		return m.to, false
	}
	frac := float32(elapsed) / float32(m.duration)
	if m.ease != nil {
		sampled := m.from + (m.to-m.from)*m.ease(frac)
		return mobileToolDisclosureEaseInverse(sampled), true
	}
	return m.from + (m.to-m.from)*frac, true
}

func (m *mobileToolDisclosure) sample(now time.Time) (float32, bool) {
	if m.ease != nil {
		elapsed := max(0, now.Sub(m.start))
		if elapsed >= m.duration {
			return m.to, false
		}
		frac := float32(elapsed) / float32(m.duration)
		return m.from + (m.to-m.from)*m.ease(frac), true
	}
	position, active := m.position(now)
	return mobileToolDisclosureEase(position), active
}

func mobileToolRevealBudget(list *mobileTranscriptList, dock ui.Element, heading ui.Rect, clampedReveal bool, startInset float32) float32 {
	if list == nil {
		return 0
	}
	bounds := mobileTranscriptListBounds(list)
	if bounds.H <= 0 {
		return 0
	}
	visibleBottom := bounds.Y + bounds.H
	if dock.Valid() {
		if dockBounds := dock.Bounds(); dockBounds.H > 0 && dockBounds.Y > bounds.Y && dockBounds.Y < visibleBottom {
			visibleBottom = dockBounds.Y
		}
	}
	if heading.H <= 0 {
		return max(120, visibleBottom-bounds.Y)
	}
	headingTop := heading.Y
	if clampedReveal {
		// Opening with a clamped reveal can lift the heading up to the top safe
		// inset; budget the post-glide visible height so newly uncovered rows are
		// not clipped during the disclosure animation.
		headingTop = min(headingTop, bounds.Y+startInset)
	}
	// Cover the visible room below the tapped heading plus a small buffer so
	// trailing rows glide smoothly behind the composer without dead frames.
	room := visibleBottom - (headingTop + heading.H + mobileToolRowGap) + 12
	return min(bounds.H, max(120, room))
}

func (t *mobileToolTimeline) applyPendingToolReveal(state *mobileTranscriptList, displayRows []mobileTranscriptDisplayRow, offset int, startInset float32, newer bool) {
	c := ui.Current()
	pending := t.pendingReveal
	if pending == nil {
		return
	}
	t.pendingReveal = nil
	if state == nil {
		return
	}
	headingIdx := -1
	for i, d := range displayRows {
		if d.kind == mobileRowToolHeading && d.group.Key == pending.group {
			if !d.group.Open {
				return
			}
			headingIdx = i
			break
		}
	}
	if headingIdx < 0 {
		return
	}
	firstChild := headingIdx + 1
	endChild := firstChild
	for endChild < len(displayRows) {
		d := displayRows[endChild]
		if d.group.Key != pending.group || (d.kind != mobileRowToolItem && d.kind != mobileRowToolStatus) {
			break
		}
		endChild++
	}
	if endChild <= firstChild {
		return
	}
	// When the expanded group sits at the tail of the transcript with only its
	// turn footer (and optional separator gap) below it, include that trailing
	// footer in the reveal span so short tail groups land cleanly at the true
	// transcript end without clipping the footer or flashing "最新消息".
	revealEnd := endChild
	if !newer {
		tail := endChild
		for tail < len(displayRows) && (displayRows[tail].kind == mobileRowToolGap || displayRows[tail].row.Footer != "") {
			tail++
		}
		if tail == len(displayRows) {
			revealEnd = tail
		}
	}
	remaining := pending.duration
	if !pending.start.IsZero() {
		remaining = max(0, pending.duration-max(0, c.Now().Sub(pending.start)))
	}
	if c.Preferences().ReduceMotion {
		remaining = 0
	}
	state.KeepRowRevealWithinContent(
		headingIdx+offset,
		pending.headingY,
		firstChild+offset,
		revealEnd+offset,
		startInset,
		mobileToolRevealBottomInset,
		ui.Animation{Duration: remaining, Ease: mobileToolDisclosureEase},
	)
}

func (t *mobileToolTimeline) groupRevealProgress(group mobileclient.ToolGroup, morph *mobileToolGroupMorph, immediate bool, defaultMaxHeight float32) (float32, float32, bool) {
	c := ui.Current()
	target := float32(0)
	if group.Open {
		target = 1
	}
	if t.lastOpen == nil {
		t.lastOpen = make(map[string]bool)
	}
	if immediate || c.Preferences().ReduceMotion {
		delete(t.motions, group.Key)
		t.lastOpen[group.Key] = group.Open
		return target, 0, false
	}
	now := c.Now()
	m := t.motions[group.Key]
	if m == nil {
		if morph != nil && !morph.wasOpen && group.Open {
			if t.motions == nil {
				t.motions = make(map[string]*mobileToolDisclosure)
			}
			m = &mobileToolDisclosure{from: 0, to: 1, start: morph.started, duration: morph.duration, maxHeight: defaultMaxHeight}
			t.motions[group.Key] = m
		} else if morph != nil && morph.wasOpen && !group.Open {
			if t.motions == nil {
				t.motions = make(map[string]*mobileToolDisclosure)
			}
			m = &mobileToolDisclosure{from: 1, to: 0, start: morph.started, duration: morph.duration, maxHeight: defaultMaxHeight, ease: morph.ease}
			t.motions[group.Key] = m
		} else if morph != nil && morph.wasOpen && group.Open && morph.fromFraction < 0.99 {
			if t.motions == nil {
				t.motions = make(map[string]*mobileToolDisclosure)
			}
			m = &mobileToolDisclosure{from: morph.fromFraction, to: 1, start: morph.started, duration: morph.duration, maxHeight: defaultMaxHeight, ease: ui.EaseOut}
			t.motions[group.Key] = m
		} else if prevOpen, seen := t.lastOpen[group.Key]; seen && prevOpen != group.Open {
			if t.motions == nil {
				t.motions = make(map[string]*mobileToolDisclosure)
			}
			start := now
			// Outside a frame, successive Now calls read the wall clock.
			// The automatic collapse and its footer must share one origin.
			if h := t.handoff; !group.Open && h != nil && h.Group == group.Key && h.FromKind == conversationui.IndicatorOwnerExpandedTool {
				start = h.FadeAt
			}
			m = &mobileToolDisclosure{from: 1 - target, to: target, start: start, duration: mobileToolDisclosureDuration, maxHeight: defaultMaxHeight}
			t.motions[group.Key] = m
		}
	} else if m.to != target {
		pos, _ := m.position(now)
		distance := max(pos-target, target-pos)
		mh := m.maxHeight
		if mh <= 0 {
			mh = defaultMaxHeight
		}
		m = &mobileToolDisclosure{
			from:      pos,
			to:        target,
			start:     now,
			duration:  time.Duration(float32(mobileToolDisclosureDuration) * distance),
			maxHeight: mh,
		}
		t.motions[group.Key] = m
	}
	t.lastOpen[group.Key] = group.Open
	if m == nil {
		return target, 0, false
	}
	progress, active := m.sample(now)
	maxHeight := m.maxHeight
	if maxHeight <= 0 {
		maxHeight = defaultMaxHeight
	}
	fromEnd := m.fromEnd
	if active {
		t.requestFrame()
	} else {
		delete(t.motions, group.Key)
	}
	return progress, maxHeight, fromEnd
}

func (t *mobileToolTimeline) buildDisplayRows(projection *mobileTranscriptProjection, transcript []mobileclient.TranscriptRow, items []domain.Item,
	groups map[int]mobileclient.ToolGroup, list *mobileTranscriptList, dock ui.Element, phase string, started *time.Time, sweepPhase time.Time,
	observed bool, liveCompaction, recoveringToolGroup string, immediate bool, offset int, previewTail bool, steerTool *steerToolStatus, steerOutOpacity, steerOutSlot float32) ([]mobileTranscriptDisplayRow, []int, []ui.ListReveal) {
	c := ui.Current()
	var startedUnix, sweepPhaseUnix int64
	hasStarted := started != nil && !started.IsZero()
	if hasStarted {
		startedUnix = started.UnixNano()
	}
	if !sweepPhase.IsZero() {
		sweepPhaseUnix = sweepPhase.UnixNano()
	}
	stamp := mobileDisplayRowsStamp{
		projection:          projection,
		transcriptFirst:     firstTranscriptEntry(transcript),
		transcriptLen:       len(transcript),
		itemsFirst:          firstTranscriptEntry(items),
		itemsLen:            len(items),
		groupCount:          len(groups),
		disclosureVersion:   t.disclosureVersion,
		phase:               phase,
		hasStarted:          hasStarted,
		startedUnixNano:     startedUnix,
		sweepPhaseUnix:      sweepPhaseUnix,
		observed:            observed,
		liveCompaction:      liveCompaction,
		recoveringToolGroup: recoveringToolGroup,
		immediate:           immediate,
		offset:              offset,
		reduceMotion:        c.Preferences().ReduceMotion,
	}
	if len(t.morphs) == 0 && len(t.motions) == 0 && len(t.keepStatus) == 0 && len(t.foldedHandoff) == 0 && steerTool == nil && t.toolStop == nil && t.handoff == nil && t.displayValid && t.displayStamp == stamp {
		return t.cachedDisplay, t.cachedBaseToDisp, nil
	}
	// Fast path (aligned with macOS ce42dc98): during pure tool disclosure
	// motions with unchanged structure, update reveal progress in place without
	// reallocating display rows or re-running title disambiguation.
	if len(t.motions) > 0 && len(t.morphs) == 0 && len(t.keepStatus) == 0 && len(t.foldedHandoff) == 0 && steerTool == nil && t.toolStop == nil && t.handoff == nil && t.motionDisplayValid && t.motionStamp == stamp && !immediate && !c.Preferences().ReduceMotion {
		defaultBudget := mobileToolRevealBudget(list, dock, ui.Rect{}, false, 0)
		var reveals []ui.ListReveal
		stillAnimating := false
		for i := 0; i < len(t.motionDisplay); i++ {
			if t.motionDisplay[i].kind != mobileRowToolHeading {
				continue
			}
			group := t.motionDisplay[i].group
			progress, maxHeight, fromEnd := t.groupRevealProgress(group, nil, immediate, defaultBudget)
			if progress > 0 && progress < 1 {
				stillAnimating = true
			}
			t.motionDisplay[i].reveal = progress
			firstBody := i + 1
			itemEnd := firstBody
			statusIdx := -1
			for itemEnd < len(t.motionDisplay) && t.motionDisplay[itemEnd].baseIndex == t.motionDisplay[i].baseIndex && t.motionDisplay[itemEnd].kind == mobileRowToolItem {
				t.motionDisplay[itemEnd].reveal = progress
				itemEnd++
			}
			if itemEnd < len(t.motionDisplay) && t.motionDisplay[itemEnd].baseIndex == t.motionDisplay[i].baseIndex && t.motionDisplay[itemEnd].kind == mobileRowToolStatus {
				statusIdx = itemEnd
				t.motionDisplay[statusIdx].reveal = progress
			}
			if progress < 1 {
				live := observed && group.Live
				if live && statusIdx >= 0 && progress > 0 {
					if itemEnd > firstBody {
						reveals = append(reveals, ui.ListReveal{
							First:     firstBody + offset,
							End:       itemEnd + offset,
							Progress:  progress,
							MaxHeight: maxHeight,
							FromEnd:   fromEnd,
						})
					}
					reveals = append(reveals, ui.ListReveal{
						First:      statusIdx + offset,
						End:        statusIdx + 1 + offset,
						Progress:   progress,
						LayoutOnly: true,
					})
				} else {
					bodyEnd := itemEnd
					if statusIdx >= 0 {
						bodyEnd = statusIdx + 1
					}
					if bodyEnd > firstBody {
						reveals = append(reveals, ui.ListReveal{
							First:     firstBody + offset,
							End:       bodyEnd + offset,
							Progress:  progress,
							MaxHeight: maxHeight,
							FromEnd:   fromEnd,
						})
					}
				}
			}
		}
		if stillAnimating {
			return t.motionDisplay, t.motionBaseToDisp, reveals
		}
		t.motionDisplayValid = false
		t.motionDisplay = nil
		t.motionBaseToDisp = nil
	}
	display := make([]mobileTranscriptDisplayRow, 0, len(transcript))
	baseToDisplay := make([]int, len(transcript))
	var reveals []ui.ListReveal
	defaultBudget := mobileToolRevealBudget(list, dock, ui.Rect{}, false, 0)
	if t.trailing == nil {
		t.trailing = make(map[string]mobileToolTrailingProgress)
	}
	if t.sweepStarts == nil {
		t.sweepStarts = make(map[string]time.Time)
	}
	now := c.Now()
	hasLiveOpen := false
	for baseIdx, row := range transcript {
		baseToDisplay[baseIdx] = len(display)
		if row.Footer != "" {
			display = append(display, mobileTranscriptDisplayRow{kind: mobileRowNormal, row: row, baseIndex: baseIdx})
			continue
		}
		group, ok := groups[row.First]
		if !ok {
			display = append(display, mobileTranscriptDisplayRow{kind: mobileRowNormal, row: row, baseIndex: baseIdx})
			continue
		}
		if group.Open && group.Live {
			hasLiveOpen = true
		}
		morph, morphP := t.activeMorph(group.Key)
		progress, maxHeight, fromEnd := t.groupRevealProgress(group, morph, immediate, defaultBudget)
		live := observed && group.Live
		hasOutgoing := false
		outgoingFade := float32(0)
		outgoingSlot := float32(0)
		outgoingPhase := ""
		var outgoingStarted *time.Time
		if !live && steerTool != nil && steerTool.groupKey == group.Key && (steerOutOpacity > 0 || steerOutSlot > 0) {
			hasOutgoing = true
			outgoingFade = steerOutOpacity
			outgoingSlot = steerOutSlot
			outgoingPhase, outgoingStarted = steerTool.phase, steerTool.started
		} else if !live && t.handoff != nil && t.handoff.Group == group.Key {
			if slot := t.handoff.SlotExtent(now); slot > 0 {
				hasOutgoing = true
				// The footer owns the live dot from the first frame.
				outgoingFade = 0
				outgoingSlot = slot
				if t.pinnedProse {
					// Keep the full footer below the prose. The expanded status
					// vacates its slot, or the folded heading opens above it.
					outgoingSlot = 0
					if t.handoff.FromFold {
						i := len(display) + offset
						reveals = append(reveals, ui.ListReveal{First: i, End: i + 1, Progress: 1 - slot})
					}
				} else if t.indicatorState.PrevOwner.Kind == conversationui.IndicatorOwnerTurnFooter &&
					t.handoff.FromKind == conversationui.IndicatorOwnerExpandedTool && !group.Open && progress > 0 {
					// The list reveal already collapses the expanded status.
					outgoingSlot = 1
				}
				outgoingPhase, outgoingStarted = t.handoff.Label, t.handoff.Started
				if outgoingPhase == "" {
					outgoingPhase, outgoingStarted = phase, started
				}
			}
		} else if !live && t.toolStop != nil && t.toolStop.stop.toolGroup == group.Key {
			if frac := t.toolStop.fraction(now); frac < 1 {
				hasOutgoing = true
				outgoingFade = max(0, 1-frac/.75)
				outgoingSlot = 1 - frac
				if prev, ok := t.trailing[group.Key]; ok && prev.phase != "" {
					outgoingPhase, outgoingStarted = prev.phase, prev.started
				} else {
					outgoingPhase, outgoingStarted = phase, started
				}
			}
		}
		trailing := t.trailing[group.Key]
		if live {
			trailing = mobileToolTrailingProgress{active: true, phase: phase, started: started}
			t.trailing[group.Key] = trailing
		} else if hasOutgoing {
			trailing = mobileToolTrailingProgress{active: true, phase: outgoingPhase, started: outgoingStarted}
		} else if group.Open || progress <= 0 {
			trailing = mobileToolTrailingProgress{}
			delete(t.trailing, group.Key)
		}
		sweepStart, hasSweep := t.sweepStarts[group.Key]
		if !hasSweep {
			sweepStart = now
			t.sweepStarts[group.Key] = sweepStart
		}
		if !sweepPhase.IsZero() {
			sweepStart = sweepPhase
		} else if started != nil && !started.IsZero() {
			sweepStart = *started
		}
		if morph != nil && morph.origin.wasLive && !morph.origin.phase.IsZero() {
			sweepStart = morph.origin.phase
		}
		closingMorph := morph != nil && morph.wasOpen && !group.Open
		closingStatusMorph := morph != nil && morph.keepStatus && !group.Open && morphP > 0
		groupKeepStatus := t.keepStatus[group.Key] && group.Open || morph != nil && morph.keepStatus && group.Open
		keepTrailingOutside := trailing.active && groupKeepStatus && group.Open && progress < 1
		showBody := group.Open || progress > 0 || closingStatusMorph
		headingIdx := len(display)
		display = append(display, mobileTranscriptDisplayRow{
			kind:         mobileRowToolHeading,
			row:          row,
			baseIndex:    baseIdx,
			group:        group,
			reveal:       progress,
			morphP:       morphP,
			morph:        morph,
			keepStatus:   groupKeepStatus,
			hasOutgoing:  hasOutgoing,
			outgoingFade: outgoingFade,
			outgoingSlot: outgoingSlot,
			trailing:     trailing,
			sweepStart:   sweepStart,
		})
		if showBody {
			firstBody := len(display)
			// Reuse cached tool title disambiguation across animation/streaming frames.
			groupTitles := t.disambiguateGroup(group.Key, items[row.First:row.End])
			itemStart := len(display)
			for j := row.First; j < row.End; j++ {
				tool := items[j]
				if domain.HistorySpacer(tool) {
					continue
				}
				if live && liveCompaction != "" && tool.ID == liveCompaction {
					continue
				}
				if closingMorph && !morph.openIDs[tool.ID] {
					continue
				}
				titleInfo := groupTitles[tool.ID]
				display = append(display, mobileTranscriptDisplayRow{
					kind:       mobileRowToolItem,
					row:        row,
					baseIndex:  baseIdx,
					group:      group,
					itemIndex:  j,
					reveal:     progress,
					morphP:     morphP,
					morph:      morph,
					sweepStart: sweepStart,
					titleInfo:  titleInfo,
				})
			}
			groupLen := len(display) - itemStart
			for k := 0; k < groupLen; k++ {
				display[itemStart+k].groupPos = k
				display[itemStart+k].groupLen = groupLen
			}
			itemEnd := len(display)
			recoveringPlaceholder := !live && !hasOutgoing && recoveringToolGroup != "" && group.Key == recoveringToolGroup
			statusIdx := -1
			if (trailing.active || recoveringPlaceholder) && !keepTrailingOutside {
				statusIdx = len(display)
				display = append(display, mobileTranscriptDisplayRow{
					kind:                  mobileRowToolStatus,
					row:                   row,
					baseIndex:             baseIdx,
					group:                 group,
					groupLen:              groupLen,
					reveal:                progress,
					morphP:                morphP,
					morph:                 morph,
					keepStatus:            groupKeepStatus || closingStatusMorph,
					recoveringPlaceholder: recoveringPlaceholder,
					hasOutgoing:           hasOutgoing,
					outgoingFade:          outgoingFade,
					outgoingSlot:          outgoingSlot,
					trailing:              trailing,
					sweepStart:            sweepStart,
				})
			}
			bodyEnd := len(display)
			if keepTrailingOutside {
				display = append(display, mobileTranscriptDisplayRow{
					kind:         mobileRowToolStatus,
					row:          row,
					baseIndex:    baseIdx,
					group:        group,
					groupLen:     groupLen,
					reveal:       progress,
					morphP:       morphP,
					morph:        morph,
					outside:      true,
					keepStatus:   groupKeepStatus,
					hasOutgoing:  hasOutgoing,
					outgoingFade: outgoingFade,
					outgoingSlot: outgoingSlot,
					trailing:     trailing,
					sweepStart:   sweepStart,
				})
			}
			if len(display) > headingIdx+1 {
				display[headingIdx].hasTail = true
				display[len(display)-1].lastInGrp = true
			}
			if closingStatusMorph && !c.Preferences().ReduceMotion {
				if itemEnd > firstBody {
					if bp := morph.closingBodyProgress(now); bp < 1 {
						reveals = append(reveals, ui.ListReveal{
							First:    firstBody + offset,
							End:      itemEnd + offset,
							Progress: bp,
						})
					}
				}
				if statusIdx >= 0 {
					if sp := morph.closingStatusReveal(now); sp < 1 {
						reveals = append(reveals, ui.ListReveal{
							First:      statusIdx + offset,
							End:        statusIdx + 1 + offset,
							Progress:   sp,
							LayoutOnly: true,
						})
					}
				}
			} else if bodyEnd > firstBody && progress < 1 && !c.Preferences().ReduceMotion {
				if live && statusIdx >= 0 && !keepTrailingOutside && (progress > 0 || (morph != nil && morph.origin.wasLive && group.Open)) {
					// Split the riding status row into its own LayoutOnly reveal so
					// the single green dot glides unclipped between heading and status
					// row (matching macOS and eliminating the 0.25 dead-zone).
					if itemEnd > firstBody {
						reveals = append(reveals, ui.ListReveal{
							First:     firstBody + offset,
							End:       itemEnd + offset,
							Progress:  progress,
							MaxHeight: maxHeight,
							FromEnd:   fromEnd,
						})
					}
					reveals = append(reveals, ui.ListReveal{
						First:      statusIdx + offset,
						End:        statusIdx + 1 + offset,
						Progress:   progress,
						LayoutOnly: true,
					})
				} else {
					reveals = append(reveals, ui.ListReveal{
						First:     firstBody + offset,
						End:       bodyEnd + offset,
						Progress:  progress,
						MaxHeight: maxHeight,
						FromEnd:   fromEnd,
					})
				}
			}
		}
		if !previewTail && row.End < len(items) && items[row.End].Kind == "user" &&
			baseIdx+1 < len(transcript) && transcript[baseIdx+1].Footer == "" {
			display = append(display, mobileTranscriptDisplayRow{
				kind:      mobileRowToolGap,
				row:       row,
				baseIndex: baseIdx,
				group:     group,
				gapKey:    "tool-user-gap:" + items[row.End].ID,
			})
		}
	}
	t.hasLiveOpenGroup = hasLiveOpen
	if len(t.morphs) == 0 && len(t.motions) == 0 && len(reveals) == 0 && len(t.keepStatus) == 0 && len(t.foldedHandoff) == 0 && t.handoff == nil && steerTool == nil && t.toolStop == nil {
		t.displayStamp = stamp
		t.displayValid = true
		t.cachedDisplay = display
		t.cachedBaseToDisp = baseToDisplay
		t.motionDisplayValid = false
		t.motionDisplay = nil
		t.motionBaseToDisp = nil
	} else {
		t.displayValid = false
		t.cachedDisplay = nil
		t.cachedBaseToDisp = nil
		if len(t.motions) > 0 && len(t.morphs) == 0 && len(t.keepStatus) == 0 && len(t.foldedHandoff) == 0 && t.handoff == nil && steerTool == nil && t.toolStop == nil {
			t.motionStamp = stamp
			t.motionDisplayValid = true
			t.motionDisplay = display
			t.motionBaseToDisp = baseToDisplay
		} else {
			t.motionDisplayValid = false
			t.motionDisplay = nil
			t.motionBaseToDisp = nil
		}
	}
	return display, baseToDisplay, reveals
}

func (t *mobileToolTimeline) observeLiveArrivals(transcript []mobileclient.TranscriptRow, items []domain.Item,
	groups map[int]mobileclient.ToolGroup, canAnimate, immediate bool, arrivingGroup func(string) bool) {
	c := ui.Current()
	if immediate || (!t.hasLiveOpenGroup && len(t.morphs) == 0) {
		return
	}
	now := c.Now()
	for _, row := range transcript {
		if row.Footer != "" {
			continue
		}
		group, ok := groups[row.First]
		if !ok || !group.Open {
			continue
		}
		if arrivingGroup != nil && arrivingGroup(group.Key) {
			continue
		}
		if m := t.motions[group.Key]; m != nil {
			continue
		}
		morph, _ := t.activeMorph(group.Key)
		if !group.Live && (morph == nil || !morph.wasOpen) {
			continue
		}
		if t.arrivals == nil {
			t.arrivals = make(map[string]mobileToolCallArrivals)
		}
		arr := t.arrivals[group.Key]
		if arr == nil && morph != nil && morph.wasOpen && len(morph.openIDs) > 0 {
			arr = make(mobileToolCallArrivals, len(morph.openIDs))
			for id := range morph.openIDs {
				arr[id] = time.Time{}
			}
		}
		arr.observe(now, items[row.First:row.End], canAnimate)
		t.arrivals[group.Key] = arr
	}
}

func mobileToolReveal(header ui.Element, open, immediate bool, initialFrom ...float32) float32 {
	c := ui.Current()
	target := float32(0)
	if open {
		target = 1
	}
	if immediate || ui.Untrack(c.Preferences).ReduceMotion {
		return target
	}
	if len(initialFrom) > 0 && initialFrom[0] != target {
		anim := ui.NewAnimated(initialFrom[0], ui.Animation{Duration: mobileReasoningMorph, Ease: ui.EaseOut})
		anim.Animate(target, ui.Animation{Duration: mobileReasoningMorph, Ease: ui.EaseOut})
		return anim.Peek()
	}
	_ = header
	return target
}

func (a *mobileApp) toolTimeline(s domain.Session) *mobileToolTimeline {
	if a.toolTimelines == nil {
		a.toolTimelines = make(map[app.WorkKey]*mobileToolTimeline)
	}
	key := a.model.WorkKey(s.ID, "")
	scope := a.toolTimelines[key]
	if scope == nil {
		scope = &mobileToolTimeline{thread: s.ThreadID, bodies: make(map[string]*bool)}
		a.toolTimelines[key] = scope
		return scope
	}
	if scope.thread != s.ThreadID {
		// Preserve live tool state across mid-session harness switches (ThreadID
		// changes while history stays loaded); reset only on history invalidation
		// or before history is loaded.
		detail := a.model.Details[s.ID]
		if detail.Session.ID == "" || !detail.HasLoadedHistory() || (detail.History != nil && detail.History.Invalidated) {
			scope = &mobileToolTimeline{thread: s.ThreadID, bodies: make(map[string]*bool)}
			a.toolTimelines[key] = scope
		} else {
			scope.thread = s.ThreadID
		}
	}
	return scope
}

func (a *mobileApp) toolGroupHeading(d mobileTranscriptDisplayRow, timeline *mobileToolTimeline,
	list *mobileTranscriptList, dock ui.Element, rowIndex int, startInset float32, phase string, started *time.Time, observed bool) {
	c := ui.Current()
	group := d.group
	title := fmt.Sprintf("%d 次工具调用", group.Count)
	outcome := mobileToolOutcomeLabel(string(group.Outcome))
	live := observed && group.Live
	outgoing := !live && d.hasOutgoing
	if outgoing {
		phase, started = d.trailing.phase, d.trailing.started
	}
	inline := (live || outgoing) && !group.Open
	morph, morphP := d.morph, d.morphP
	originLive := morph != nil && morph.origin.wasLive
	suppressInline := group.Open && (d.keepStatus || morph != nil)
	font := mobileStatusFont(mobileToolTextSize)
	lineHeight := mobileStatusLineHeight(font)
	progress := d.reveal
	button := transcriptDisclosure(mobileButton(title, nil).Key("disclosure")).
		Style(style.MinHeight(lineHeight), style.Align(style.Baseline)).Expanded(group.Open)
	closingMorph := morph != nil && morph.wasOpen && !group.Open
	statusHandoff := morph != nil && morph.keepStatus && !group.Open && !originLive && morphP > 0
	disclosing := progress > 0 && progress < 1
	ridingDisclose := live && disclosing && !suppressInline && (morph == nil || (originLive && group.Open))
	handoffToProse := !live && timeline != nil && timeline.handoff != nil && timeline.handoff.Group == group.Key
	showInline := (live || outgoing) && progress < 1 && !suppressInline
	inlineOpacityWeight := float32(0)
	inlineSlotWeight := float32(0)
	if showInline {
		if ridingDisclose && morph == nil {
			// Trailing status row carries the entire live indicator continuously
			// via LayoutOnly + Translation (no 0.25 dead-zone).
			inlineOpacityWeight = 0
			inlineSlotWeight = 0
		} else {
			inlineOpacityWeight = 1 - progress
			inlineSlotWeight = 1 - progress
			if outgoing {
				inlineOpacityWeight *= d.outgoingFade
				inlineSlotWeight *= d.outgoingSlot
			}
		}
	}
	var fh *mobileIndicatorHandoff
	var fhU float32 = 1
	if live && !group.Open && (morph == nil || originLive) && !disclosing && timeline != nil {
		fh, fhU = timeline.activeIndicatorHandoff(group.Key)
	}
	originLiveFoldedMorph := fh == nil && originLive && !group.Open && morphP > 0 && morph.origin.label != ""
	inlineFactor := 1 - morphP
	if closingMorph || statusHandoff || fh != nil {
		inlineFactor = 1
	}
	dotWeight := inlineOpacityWeight * inlineFactor
	if originLive && !group.Open {
		dotWeight += morphP
	}
	thinkingWeight := float32(0)
	if morph != nil && !originLive {
		thinkingWeight = morphP
	}
	if statusHandoff {
		// The bottom green dot glides continuously up into the heading icon slot
		// via LayoutOnly + Translation, so keep the heading's own green dot hidden
		// until morph finishes (0pt handoff jump). Wait until y <= 12 (when the
		// riding status row unmounts its caption+clock) before revealing inline
		// caption+clock in the heading so strictly 1 clock exists on every frame.
		y := morph.closingY(c.Now())
		dotWeight = 0
		thinkingWeight = max(0, min(1, y/12))
		inlineReveal := max(0, min(1, (12-y)/12))
		inlineOpacityWeight = inlineReveal
		inlineSlotWeight = inlineReveal
		inlineFactor = 1
	}
	terminalWeight := max(0, 1-dotWeight-thinkingWeight)
	if statusHandoff {
		terminalWeight = 0
	}
	if ridingDisclose {
		dotWeight = 0
		terminalWeight = min(1, max(0, (progress-0.12)/0.28))
	}
	if fh != nil || originLiveFoldedMorph {
		dotWeight = 1
		terminalWeight = 0
		thinkingWeight = 0
	}
	sweepStart := d.sweepStart
	if fh != nil && !fh.VisualPhase.IsZero() {
		sweepStart = fh.VisualPhase
	}
	if sweepStart.IsZero() && originLive {
		sweepStart = morph.origin.phase
	}
	stoppingExtent := float32(0)
	stopLabel := "正在停止"
	if timeline != nil && timeline.toolStop != nil && timeline.toolStop.folded && timeline.toolStop.stop.toolGroup == group.Key {
		stoppingExtent = max(0, 1-timeline.toolStop.fraction(c.Now())/.75)
		if !timeline.toolStop.stop.pending() {
			stopLabel = "已停止"
		}
	}
	// Fit phase label cleanly on narrow iPhone / large Dynamic Type widths (L1 -> L2).
	displayPhase := phase
	if timeline != nil && timeline.viewport.W > 0 && displayPhase != "" {
		clockW := float32(0)
		if started != nil && !started.IsZero() {
			clockFont := font
			clockFont.Features = "tnum"
			clockW = mobileSingleLineTextWidth(mobileElapsed(c.Now().Sub(*started).Milliseconds()), clockFont) + mobileToolSummaryGap
		}
		avail := timeline.viewport.W - 2*pageInset - mobileToolGlyphSlot - mobileSingleLineTextWidth(title, font) - clockW - conversationui.ActivityChevronSize - 4*mobileToolSummaryGap
		if avail > 0 {
			displayPhase = mobileFitPhaseLabel(displayPhase, font, avail)
		}
	}
	liveFolded := live && !group.Open && !disclosing && !suppressInline
	liveTarget := float32(0)
	if liveFolded {
		liveTarget = 1
	}
	lastLive := timeline.liveExitStateFor(group.Key, liveTarget)
	lastLive.count.Observe(title, c.Now())
	reduce := ui.Untrack(c.Preferences).ReduceMotion
	phaseFrom, phaseU := fh.FromLabel(), fhU
	if fade := timeline.phaseFade; liveFolded && fade != nil {
		phaseFrom, phaseU = fade.FromLabel, fade.Fraction(c.Now(), reduce)
	}
	if live {
		lastLive.handedOff = false
	} else if handoffToProse {
		lastLive.handedOff = true
	}
	handoffToProse = lastLive.handedOff
	if liveFolded && displayPhase != "" {
		lastLive.caption = displayPhase
		lastLive.started = started
		lastLive.phase = sweepStart
	}
	hasExternalExit := (outgoing && !handoffToProse) || stoppingExtent > 0 || list != nil && list.process.Live != ""
	if group.Open || disclosing || hasExternalExit || reduce {
		lastLive.exitAnim.Jump(liveTarget)
	} else {
		lastLive.exitAnim.Animate(liveTarget, ui.Animation{Duration: mobileReplyFade, Ease: ui.EaseOut})
	}
	exitWeight := lastLive.exitAnim.Peek()
	exitingFoldedLive := !live && !group.Open && !disclosing && !hasExternalExit && morph == nil && exitWeight > 0 && lastLive.caption != ""
	if exitingFoldedLive {
		displayPhase, started, sweepStart = lastLive.caption, lastLive.started, lastLive.phase
		if handoffToProse {
			// Prose footer glides the single green dot smoothly downward from this
			// heading; vacate the heading dot immediately and fade the cube icon in.
			u := max(0, min(1, 1-exitWeight))
			dotWeight = 0
			terminalWeight = ui.EaseOut(max(0, min(1, (u-0.10)/0.45)))
		} else {
			dotWeight = exitWeight
			terminalWeight = 1 - exitWeight
		}
	} else if handoffToProse {
		dotWeight = 0
		terminalWeight = 1
	}
	value := ""
	if inline {
		value = displayPhase
		if started != nil && !started.IsZero() {
			value += " · 本轮计时，开始于 " + started.Local().Format("15:04:05")
		}
	} else if outcome != "" {
		value = outcome
	}
	button.Value(value).OnClick(func() {
		opening := !group.Open
		timeline.pendingReveal = nil
		var budget float32
		var fromEnd bool
		var clampedReveal bool
		var headingY float32
		if list != nil {
			budget = mobileToolRevealBudget(list, dock, ui.Rect{}, false, startInset)
			if live && list.FollowingEnd() && (!opening || float32(group.Count+2)*(lineHeight+mobileToolRowGap) <= budget) {
				// Live running groups keep bottom-follow active while expanding or
				// collapsing, keeping the reader pinned to live output above the composer.
				fromEnd = conversationui.TranscriptScrollable(list.ScrollState())
			} else {
				headingBounds := button.Bounds()
				headingY = headingBounds.Y - mobileTranscriptListBounds(list).Y - float32(transcriptItemGap)/2
				// Hold the clicked heading steady on the tap frame (and strictly
				// on collapse). When opening, applyPendingToolReveal upgrades this
				// anchor to a clamped reveal once the child rows enter layout.
				list.keepDisclosure(group.Key, rowIndex, headingY, opening)
				clampedReveal = opening
				budget = mobileToolRevealBudget(list, dock, headingBounds, clampedReveal, startInset)
			}
		}
		duration := timeline.ToggleAnimated(group.Key, opening, budget, fromEnd)
		if clampedReveal {
			timeline.pendingReveal = &mobilePendingToolReveal{
				group:    group.Key,
				headingY: headingY,
				start:    c.Now(),
				duration: duration,
			}
		}
	}).Children(func() {
		row := ui.Row().Key("line").Style(style.MinWidth(0), style.MinHeight(lineHeight), style.Shrink(1), style.Align(style.Baseline), style.Gap(mobileToolSummaryGap)).PassThrough(true)
		if liveFolded && list != nil {
			list.process.ExpandedIndicator(row, 0, group.Key, title)
		} else if list != nil && list.process.RetiringIndicator(group.Key) {
			row.Style(style.Invisible(true))
		}
		fhGlideU := fh.GlideFraction(c.Now(), reduce)
		glidingIntoFold := fh != nil && fh.Glide != nil && fh.Glide.OriginY > 0 && fhGlideU < 1 && !reduce
		var foldGlideFn func(ui.Rect) style.Transform
		if glidingIntoFold {
			foldGlideFn = mobileIndicatorGlideTransformFunc(list, timeline, fh.Glide.OriginY, fh.Glide.OriginScrollY, 0, fhGlideU, false, reduce)
		}
		sweepStrength := dotWeight
		if statusHandoff {
			sweepStrength = max(sweepStrength, inlineOpacityWeight)
		}
		sweep := mobileSmoothedToolSweep(row, timeline, sweepStart, sweepStrength, disclosing || statusHandoff || glidingIntoFold)
		row.Children(func() {
			terminalWeightFn := func() float32 { return terminalWeight }
			dotWeightFn := func() float32 { return dotWeight }
			if exitingFoldedLive {
				if handoffToProse {
					terminalWeightFn = func() float32 {
						u := max(0, min(1, 1-lastLive.exitAnim.Get()))
						return ui.EaseOut(max(0, min(1, (u-0.10)/0.45)))
					}
					dotWeightFn = func() float32 { return 0 }
				} else {
					terminalWeightFn = func() float32 { return 1 - lastLive.exitAnim.Get() }
					dotWeightFn = lastLive.exitAnim.Get
				}
			}
			conversationui.IndicatorIconCrossfadeSlot(
				mobileToolGlyphSlot,
				lineHeight,
				0,
				terminalWeightFn,
				func() float32 { return thinkingWeight },
				dotWeightFn,
				func(alpha func() float32) {
					mobileToolGlyph(toolGroupSymbol, title, font).Style(style.Opacity(alpha))
				},
				func(alpha func() float32) {
					originIcon := morph.origin.settledIcon
					if originIcon == nil {
						originIcon = toolThinkingSymbol
					}
					mobileToolGlyph(originIcon, title, font).Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Opacity(alpha))
				},
				func(alpha func() float32) ui.Element {
					return mobileToolStatusDotAt(title, font, sweep, sweepStart).Style(style.Opacity(alpha))
				},
				foldGlideFn,
			)
			if originLiveFoldedMorph {
				u := morph.elapsedFraction(c.Now())
				effPhase := displayPhase
				if effPhase == "" {
					effPhase = "进行中"
				}
				effStart := started
				if effStart == nil {
					effStart = morph.origin.started
				}
				outW := mobileSingleLineTextWidth(morph.origin.label, font)
				titleW := mobileSingleLineTextWidth(title, font)
				phaseW := mobileSingleLineTextWidth(effPhase, font)
				inW := titleW + mobileToolSummaryGap + phaseW
				ink := palette().secondary
				titleGlyphs := ui.Shape(title, font)
				phaseGlyphs := ui.Shape(effPhase, font)
				mobileIndicatorCrossfadeBox(morph.origin.label, outW, inW, u, mobileToolTextSize, sweep, func() {
					mobileInlineText(title, font, titleW, func(p *ui.Painter, r ui.Rect, baseline float32) {
						sweep.text(p, titleGlyphs, r.X, baseline, ink)
					})
					ui.Row().Key("phase").Style(style.MarginStart(mobileToolSummaryGap), style.Align(style.Baseline)).Children(func() {
						mobileInlineText(effPhase, font, phaseW, func(p *ui.Painter, r ui.Rect, baseline float32) {
							sweep.text(p, phaseGlyphs, r.X, baseline, ink)
						})
					})
				})
				if effStart != nil && !effStart.IsZero() {
					mobileClock(*effStart, nil, font, sweep)
				}
				chevronOpacity := conversationui.IndicatorChevronOpacity(u)
				ui.Row().Key("arrow-slot").Style(style.Opacity(chevronOpacity)).Children(func() {
					paintMobileToolChevron(title, font, -90, sweep)
				})
				return
			}

			var prefixLeadGapFn func() float32
			if fh != nil {
				targetW := mobileSingleLineTextWidth(title, font)
				ink := palette().secondary
				titleGlyphs := ui.Shape(title, font)
				_, prefixLeadGapFn = conversationui.IndicatorPrefixRevealBox("title-box", lineHeight, targetW, mobileToolSummaryGap, func() float32 { return fhU }, func(inAlpha, offsetX func() float32) {
					mobileInlineText(title, font, targetW, func(p *ui.Painter, r ui.Rect, baseline float32) {
						sweep.text(p, titleGlyphs, r.X, baseline, ink)
					}).Style(style.Opacity(inAlpha), style.X(offsetX))
				})
			} else if morphP > 0 && morph.origin.label != "" {
				originW := mobileSingleLineTextWidth(morph.origin.label, font)
				targetW := mobileSingleLineTextWidth(title, font)
				elapsedU := morph.elapsedFraction(c.Now())
				conversationui.IndicatorMorphTitleBox(
					"title-box",
					lineHeight,
					originW,
					targetW,
					func() float32 { return morphP },
					func() float32 { return elapsedU },
					statusHandoff,
					func(outAlpha, inAlpha func() float32) {
						sweep.captionCrossDissolve(morph.origin.label, title, mobileToolTextSize, outAlpha(), inAlpha())
					},
					func(_ float32) {
						sweep.captionMorph(morph.origin.label, title, mobileToolTextSize, morphP)
					},
				)
			} else {
				ui.Column().Key("title-box").Style(style.MinWidth(0), style.NoShrink(true)).Children(func() {
					lastLive.count.Render(mobileNumberStyle(font, sweep), func() {
						sweep.captionSized(title, mobileToolTextSize, ui.ContentTransition{})
					})
				})
			}
			inlineSlotExtent := inlineSlotWeight * inlineFactor
			inlineFadeExtent := inlineOpacityWeight * inlineFactor
			var discloseTailSpacer float32
			if exitingFoldedLive {
				// Crossfade outgoing inline phase+clock cleanly into settled outcome
				// ("已完成" / "调用结束") via the unified IndicatorExitTailBox, and unmount
				// the outgoing phase+clock once exitAnim reaches 0.
				outW := mobileSingleLineTextWidth(displayPhase, font)
				if started != nil && !started.IsZero() {
					clockFont := font
					clockFont.Features = "tnum"
					outW += mobileToolSummaryGap + mobileSingleLineTextWidth(mobileElapsed(c.Now().Sub(*started).Milliseconds()), clockFont)
				}
				inW := float32(0)
				if outcome != "" {
					inW = mobileSingleLineTextWidth(outcome, font)
				}
				ui.DynamicOn(func() bool { return lastLive.exitAnim.Get() > 0 }, func(exiting bool) {
					if !exiting {
						if outcome != "" {
							sweep.captionSized(outcome, mobileToolTextSize, ui.ContentTransition{})
						}
						return
					}
					conversationui.IndicatorExitTailBox(
						"exit-tail-box",
						lineHeight,
						outW,
						inW,
						func() float32 { return max(0, min(1, 1-lastLive.exitAnim.Get())) },
						handoffToProse,
						func(_ func() float32) {
							if handoffToProse {
								// Keep exact caption baseline without mounting a second hidden
								// clock in the accessibility tree while prose footer owns it.
								pGlyphs := ui.Shape(displayPhase, font)
								mobileInlineText(displayPhase, font, outW, func(p *ui.Painter, r ui.Rect, baseline float32) {
									p.Glyphs(pGlyphs, r.X, baseline, palette().secondary)
								})
							} else {
								ui.Row().Key("out-phase-row").Style(style.Gap(mobileToolSummaryGap), style.Align(style.Baseline)).Children(func() {
									mobileToolPhase(displayPhase, started, mobileToolTextSize, nil)
								})
							}
						},
						func(_ func() float32) {
							ink := palette().secondary
							outGlyphs := ui.Shape(outcome, font)
							mobileInlineText(outcome, font, inW, func(p *ui.Painter, r ui.Rect, baseline float32) {
								p.Glyphs(outGlyphs, r.X, baseline, ink)
							})
						},
					)
				})
			} else {
				if outcome != "" && !live && !outgoing {
					sweep.captionSized(outcome, mobileToolTextSize, ui.ContentTransition{})
				}
				if ridingDisclose && morph == nil && displayPhase != "" {
					tailW := mobileSingleLineTextWidth(displayPhase, font) + mobileToolSummaryGap
					if started != nil && !started.IsZero() {
						clockFont := font
						clockFont.Features = "tnum"
						tailW += mobileToolSummaryGap + mobileSingleLineTextWidth(mobileElapsed(c.Now().Sub(*started).Milliseconds()), clockFont)
					}
					discloseTailSpacer = tailW * (1 - progress)
				} else if inlineSlotExtent > 0 {
					if fh != nil || liveFolded && timeline.phaseFade != nil {
						phaseRow := ui.Row().Key("inline-phase").Style(style.Gap(mobileToolSummaryGap), style.Align(style.Baseline))
						if prefixLeadGapFn != nil {
							// Reclaim the old prefix at the same rate the new one
							// grows. An unchanged phase stays stationary.
							gap := prefixLeadGapFn() - mobileToolSummaryGap
							if glidingIntoFold {
								phaseRow.TransformFunc(foldGlideFn)
								gap += fh.Glide.OriginX * (1 - ui.EaseInOut(fhU))
							}
							phaseRow.Style(style.MarginStart(gap))
						}
						phaseRow.Children(func() {
							if phaseFrom != "" && phaseFrom != displayPhase && phaseU < 1 {
								mobileToolPhaseTransition(phaseFrom, displayPhase, font, phaseU, sweep, prefixLeadGapFn != nil)
							} else {
								// Keep fh alive for the full handoff duration so "N 次工具调用"
								// and the chevron finish revealing smoothly while phase + clock glide right.
								ink := palette().secondary
								pW := mobileSingleLineTextWidth(displayPhase, font)
								pGlyphs := ui.Shape(displayPhase, font)
								mobileInlineText(displayPhase, font, pW, func(p *ui.Painter, r ui.Rect, baseline float32) {
									sweep.text(p, pGlyphs, r.X, baseline, ink)
								})
							}
							if started != nil && !started.IsZero() {
								mobileClock(*started, nil, font, sweep)
							}
						})
					} else if inlineSlotExtent >= 1 && inlineFadeExtent >= 1 {
						mobileToolPhase(displayPhase, started, mobileToolTextSize, sweep)
					} else if stoppingExtent <= 0 {
						width := mobileSingleLineTextWidth(displayPhase, font)
						if started != nil && !started.IsZero() {
							clockFont := font
							clockFont.Features = "tnum"
							width += mobileSingleLineTextWidth(mobileElapsed(c.Now().Sub(*started).Milliseconds()), clockFont) + mobileToolSummaryGap
						}
						phaseRow := ui.Row().Key("inline-phase").Style(style.Gap(mobileToolSummaryGap), style.Align(style.Baseline), style.Width(width*inlineSlotExtent), style.MinWidth(0), style.Overflow(style.Clip), style.Opacity(inlineFadeExtent))
						phaseRow.Children(func() {
							if inlineFadeExtent > 0 {
								mobileToolPhase(displayPhase, started, mobileToolTextSize, sweep)
							}
						})
					}
				}
			}
			if stoppingExtent > 0 {
				stopW := mobileSingleLineTextWidth(stopLabel, font)
				ink := palette().secondary
				stopGlyphs := ui.Shape(stopLabel, font)
				ext := stoppingExtent
				conversationui.IndicatorStopBadge("stopping", lineHeight, stopW, func() float32 { return ext }, func() {
					mobileInlineText(stopLabel, font, stopW, func(p *ui.Painter, r ui.Rect, baseline float32) {
						p.Glyphs(stopGlyphs, r.X, baseline, ink)
					})
				})
			}
			chevronOpacity := float32(1)
			if fh != nil {
				chevronOpacity = conversationui.IndicatorChevronOpacity(fhU)
			} else if originLive && morphP > 0 {
				chevronOpacity = max(0, min(1, (.75-morphP)/.75))
			}
			clockOpacity := float32(0)
			if originLive && !group.Open && !showInline && morphP > 0 && morph.origin.started != nil && !morph.origin.started.IsZero() {
				clockOpacity = max(0, (morphP-.45)/.55)
			}
			chevronAngle := -90 * (1 - progress)
			if statusHandoff {
				chevronAngle = morph.closingChevronAngle(c.Now())
			}
			if reduce {
				chevronAngle = -90
				if group.Open {
					chevronAngle = 0
				}
			}
			if clockOpacity > 0 {
				trailing := ui.Row().Key("trailing-slot").Style(style.MinHeight(lineHeight), style.NoShrink(true), style.Align(style.Baseline))
				clockFont := font
				clockFont.Features = "tnum"
				clockWidth := mobileSingleLineTextWidth(mobileElapsed(c.Now().Sub(*morph.origin.started).Milliseconds()), clockFont)
				trailing.Style(style.MinWidth(clockWidth + mobileToolSummaryGap))
				trailing.Children(func() {
					ui.Row().Key("arrow-slot").Style(style.Opacity(chevronOpacity)).Children(func() {
						paintMobileToolChevron(title, font, chevronAngle, sweep)
					})
					ui.Row().Key("elapsed").Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Align(style.Baseline), style.Opacity(clockOpacity)).Children(func() {
						mobileClock(*morph.origin.started, nil, font, sweep)
					})
				})
			} else if chevronOpacity < 1 || discloseTailSpacer > 0 {
				ui.Row().Key("arrow-slot").Style(style.MarginStart(discloseTailSpacer), style.Opacity(chevronOpacity)).Children(func() {
					paintMobileToolChevron(title, font, chevronAngle, sweep)
				})
			} else {
				paintMobileToolChevron(title, font, chevronAngle, sweep)
			}
		})
	})
}

func (a *mobileApp) toolGroupItem(parent *mygo.Window, session domain.Session, tool domain.Item,
	d mobileTranscriptDisplayRow, lastInGroup bool, timeline *mobileToolTimeline, list *mobileTranscriptList, rowIndex int, topPad float32,
	liveCompaction string, target string, reveal bool, freshReasoning func(string) bool, decorate func(domain.Item) *markdown.RangeDecoration) {
	c := ui.Current()
	font := mobileStatusFont(mobileToolTextSize)
	lineHeight := mobileStatusLineHeight(font)
	group := d.group
	morph, morphP := d.morph, d.morphP
	closingMorph := morph != nil && morph.wasOpen && !group.Open
	leadMorphP := float32(0)
	if morph != nil && morphP > 0 && morph.openIDs[tool.ID] {
		if closingMorph {
			leadMorphP = 1
		} else {
			leadMorphP = morphP
		}
	}
	entrance := func() float32 { return 1 }
	// Keep the measured call mounted while it opens. Recreating the
	// absolute child every frame leaves its measured height at zero.
	if arr := timeline.arrivals[group.Key]; arr.progress(c.Now(), tool.ID) < 1 {
		list.ClearFollowAnimation()
		reveal := ui.NewSignal(arr.progress(c.Now(), tool.ID))
		entrance = reveal.Get
		ui.OnFrame(func(f ui.Frame) bool {
			p := arr.progress(f.Now, tool.ID)
			if c.Preferences().ReduceMotion {
				p = 1
			}
			reveal.Set(p)
			return p < 1
		})
	}
	closingBody := closingMorph && morph.keepStatus && domain.ReasoningSummary(tool) && leadMorphP >= 0.99
	mobileToolCallLayoutReactive(entrance, func(call ui.Element) {
		call.Key(tool.ID)
		if !lastInGroup && !closingBody {
			call.Style(style.Padding(0, 0, mobileToolRowGap, 0))
		}
		if closingBody {
			if bodyOp := morph.closingBodyOpacity(c.Now()); bodyOp < 1 {
				call.Style(ui.LiveOpacity(bodyOp))
			}
		}
		if tool.ID == target {
			call.Style(style.Background(mobilePalette.selected), style.Radius(cardRadius))
			if reveal && group.Open {
				call.ScrollIntoView(ui.ScrollIntoViewOptions{Align: style.Center})
			}
		}
		var mark *markdown.RangeDecoration
		if decorate != nil && tool.ID != target {
			mark = decorate(tool)
		}
		if closingBody {
			call.Draw(func(painter *ui.Painter, bounds ui.Rect) {
				if bounds.H > 2 {
					x := bounds.X + mobileToolGlyphSlot/2 - .5
					painter.Fill(ui.Rect{X: x, Y: bounds.Y, W: 1, H: bounds.H - 2}, palette().line, 0)
				}
			})
		} else if d.groupLen > 1 && d.groupPos+1 < d.groupLen {
			call.Draw(func(painter *ui.Painter, bounds ui.Rect) {
				x := bounds.X + mobileToolTimelineInset*(1-leadMorphP) + mobileToolGlyphSlot/2 - .5
				top := bounds.Y + lineHeight
				if bounds.Y+bounds.H > top {
					painter.Fill(ui.Rect{X: x, Y: top, W: 1, H: bounds.Y + bounds.H - top}, palette().line, 0)
				}
			})
		}
		call.Children(func() {
			if domain.ReasoningSummary(tool) {
				fresh := freshReasoning != nil && freshReasoning(tool.ID)
				a.mobileToolReasoning(parent, session, tool, font, mark, fresh, leadMorphP, closingBody)
				return
			}
			if domain.ContextCompaction(tool) {
				mobileToolCompaction(tool, liveCompaction == tool.ID, a.connectionPresentation().recovering(), font)
				return
			}
			body := timeline.bodies[tool.ID]
			if body == nil {
				body = new(bool)
				timeline.bodies[tool.ID] = body
			}
			a.toolItemWithTitle(parent, session, tool, d.titleInfo, body, mark, true, list, func() {
				list.keepDisclosure(tool.ID, rowIndex, call.Bounds().Y-mobileTranscriptListBounds(list).Y-topPad, !*body)
			})
		})
	})
}

func (a *mobileApp) toolGroupStatus(d mobileTranscriptDisplayRow, timeline *mobileToolTimeline) {
	c := ui.Current()
	font := mobileStatusFont(mobileToolTextSize)
	lineHeight := mobileStatusLineHeight(font)
	if d.recoveringPlaceholder {
		ui.Row().Key("recovering-progress").Style(style.MinHeight(lineHeight), style.Align(style.Center))
		return
	}
	trailing := d.trailing
	if !trailing.active {
		return
	}
	if d.morph != nil && d.morph.keepStatus && !d.group.Open && d.morphP > 0 {
		// Glide the green dot continuously all the way up into the heading's
		// icon slot (y_heading + Y -> y_heading + 0) while fading the bottom
		// caption out across Y in [12, 24] so it clears the heading text.
		now := c.Now()
		y := d.morph.closingY(now)
		statusBase := d.morph.statusBaseHeight()
		var liftY float32
		if d.morph.wasOpen {
			liftY = min(float32(0), y-statusBase)
		} else {
			// When absorbed preceding rows are not kept open as body rows,
			// status sits directly below the heading; place it at y_heading + y.
			laidOutOffset := statusBase + (d.morph.closingHeadingBottom(now) - float32(transcriptItemGap)/2) + d.morph.closingStatusTop(now)
			liftY = y - laidOutOffset
		}
		captionOpacity := max(0, min(1, (y-12)/12))
		status := ui.Row().Key("progress").Style(style.MinHeight(lineHeight), style.AlignSelf(style.Start), style.Gap(mobileToolSummaryGap), style.Align(style.Baseline))
		if liftY != 0 {
			status.Style(style.Y(liftY))
		}
		status.Children(func() {
			mobileToolStatusDotAt(trailing.phase, font, nil, d.sweepStart)
			if captionOpacity > 0 {
				ui.Row().Key("caption-wrap").Style(style.Align(style.Baseline), style.Opacity(captionOpacity)).Children(func() {
					mobileToolPhase(trailing.phase, trailing.started, mobileToolTextSize, nil)
				})
			}
		})
		return
	}
	disclosingStatus := !d.outside && !(d.keepStatus && d.group.Open) && !d.hasOutgoing && ((d.reveal > 0 && d.reveal < 1) || (d.reveal == 0 && d.morph != nil && d.morph.origin.wasLive && d.group.Open))
	if disclosingStatus {
		// The heading and trailing row meet at the half-gap inset.
		rowStep := lineHeight + float32(transcriptItemGap)/2
		if d.morph != nil && d.morph.origin.wasLive && d.group.Open {
			rowStep = d.morph.statusBaseHeight()
		}
		var originX float32
		if d.group.Count > 0 && (d.morph == nil || d.morphP <= 0) {
			originX = mobileSingleLineTextWidth(fmt.Sprintf("%d 次工具调用", d.group.Count), font) + mobileToolSummaryGap
		}
		displayPhase := trailing.phase
		if timeline != nil && timeline.viewport.W > 0 && displayPhase != "" {
			clockW := float32(0)
			if trailing.started != nil && !trailing.started.IsZero() {
				clockFont := font
				clockFont.Features = "tnum"
				clockW = mobileSingleLineTextWidth(mobileElapsed(c.Now().Sub(*trailing.started).Milliseconds()), clockFont) + mobileToolSummaryGap
			}
			avail := timeline.viewport.W - 2*pageInset - mobileToolGlyphSlot - clockW - 3*mobileToolSummaryGap
			if avail > 0 {
				displayPhase = mobileFitPhaseLabel(displayPhase, font, avail)
			}
		}
		revealVal := d.reveal
		conversationui.IndicatorDiscloseRideLine(
			lineHeight,
			rowStep,
			originX,
			func() float32 { return revealVal },
			mobileToolSummaryGap,
			"",
			func(status ui.Element) {
				status.Key("progress")
				mobileSmoothedToolSweep(status, timeline, d.sweepStart, 1, true)
			},
			func() ui.Element {
				return mobileToolStatusDotAt(displayPhase, font, nil, d.sweepStart)
			},
			func() {
				mobileToolPhase(displayPhase, trailing.started, mobileToolTextSize, nil)
			},
		)
		return
	}
	statusOpacity := d.reveal
	if d.outside || d.keepStatus && d.group.Open {
		statusOpacity = 1
	}
	if d.hasOutgoing {
		statusOpacity *= d.outgoingFade
	}
	paint := func() {
		status := ui.Row().Key("progress").Style(style.MinHeight(lineHeight), style.AlignSelf(style.Start), style.Gap(mobileToolSummaryGap), style.Align(style.Baseline))
		if statusOpacity < 1 {
			status.Style(ui.LiveOpacity(statusOpacity))
		}
		sweep := mobileSmoothedToolSweep(status, timeline, d.sweepStart, statusOpacity, false)
		status.Children(func() {
			mobileToolStatusDotAt(trailing.phase, font, sweep, d.sweepStart)
			if fade := timeline.phaseFade; fade != nil && d.group.Live && !d.hasOutgoing {
				mobileToolPhaseTransition(fade.FromLabel, trailing.phase, font, fade.Fraction(c.Now(), false), sweep, false)
				if trailing.started != nil && !trailing.started.IsZero() {
					mobileClock(*trailing.started, nil, font, sweep)
				}
				return
			}
			mobileToolPhase(trailing.phase, trailing.started, mobileToolTextSize, sweep)
		})
	}
	shell := ui.Column().Key("progress-slot").Style(style.Width(style.Fill))
	if d.hasOutgoing {
		shell.Style(style.Overflow(style.Clip), style.Height(lineHeight*d.outgoingSlot))
	}
	shell.Children(func() {
		if !d.hasOutgoing || statusOpacity > 0 {
			paint()
		}
	})
}

func (a *mobileApp) mobileToolReasoning(parent *mygo.Window, session domain.Session, item domain.Item, font ui.Font, mark *markdown.RangeDecoration, fresh bool, morphP float32, closingBody ...bool) ui.Element {
	body := conversationui.ReasoningSummaryText(item)
	firstLine, _, _ := strings.Cut(body, "\n")
	rs := a.reasoningStateFor(session.ID + ":" + item.ID)
	p := morphP
	closing := len(closingBody) > 0 && closingBody[0]
	marginStart := float32(mobileToolTextColumn)
	if closing {
		// Match standalone reasoning's 22pt left indent so line wrapping stays
		// pixel-identical on the merge frame with zero layout reflow.
		marginStart = mobileToolGlyphSlot + mobileToolSummaryGap
	}
	text := a.reasoningMarkdown(parent, session, &rs.presented, body, !item.Final, fresh, palette().secondary, font, mobileStatusLineHeight(font), mark).
		Style(style.AlignSelf(style.Stretch), style.MinWidth(0), style.MarginStart(marginStart))
	if p > 0 && !closing {
		const indentDelta = mobileToolTextColumn - (mobileToolGlyphSlot + mobileToolSummaryGap)
		text.Style(style.X(-indentDelta * p))
	}
	if body != "" && !closing {
		glyph := mobileToolGlyph(toolThinkingSymbol, firstLine, font).Style(style.Position(style.Absolute), style.Left(mobileToolTimelineInset), style.Top(0))
		if p > 0 {
			glyph.Style(ui.LiveOpacity(max(0, (.55-p)/.55)))
		}
	}
	return text
}

func mobileToolCompaction(item domain.Item, live, recovering bool, font ui.Font) ui.Element {
	title := mobileCompactionTitle(item, live, recovering, false)
	text := ui.Text(title).Key("compaction").Style(
		style.Font(font.Family),
		style.FontSize(font.Size),
		style.FixedLineHeight(mobileStatusLineHeight(font)),
		style.TextColor(mobilePalette.secondary),
		style.MaxLines(2),
		style.AlignSelf(style.Stretch),
		style.MinWidth(0),
		style.MarginStart(mobileToolTextColumn),
	).ContentTransition(ui.ContentTransition{Animation: ui.Animation{Duration: mobileReplyFade}})
	mobileToolGlyph(toolCompactSymbol, title, font).Style(style.Position(style.Absolute), style.Left(mobileToolTimelineInset), style.Top(0))
	return text
}

func mobileToolGlyph(symbol *ui.SVG, title string, font ui.Font) ui.Element {
	return transcriptSymbol(symbol, title, font, mobileToolIconSlot, mobilePalette.secondary)
}

func mobileToolStatusDot(title string, font ui.Font, sweep *mobileToolSweep) ui.Element {
	c := ui.Current()
	const size = 6
	ink := palette().active
	pulse := !ui.Untrack(c.Preferences).ReduceMotion
	return transcriptGlyph(title, font, transcriptGlyphSlot, size, func(p *ui.Painter, r ui.Rect) {
		p.Fill(r, mobileBreathingInk(p, sweep.color(p, r, ink), pulse), size/2)
	})
}

func paintMobileToolChevron(title string, font ui.Font, angle float32, sweep *mobileToolSweep) {
	mobileToolChevron(title, font, func() float32 { return angle }, sweep)
}

func mobileToolChevron(title string, font ui.Font, angle func() float32, sweep *mobileToolSweep) ui.Element {
	const size = conversationui.ActivityChevronSize
	ink := palette().secondary
	_, box := transcriptGlyphWithBox(title, font, size, size, func(p *ui.Painter, r ui.Rect) {
		p.Transform(ui.Rotation(ui.Untrack(angle)).Around(r.X+size/2, r.Y+size/2), func() {
			paintCenteredSymbol(p, toolChevronSymbol, r, sweep.color(p, r, ink))
		})
	})
	return box
}

func mobileToolPhase(phase string, started *time.Time, size float32, sweep *mobileToolSweep) {
	sweep.captionSized(phase, size, ui.ContentTransition{Animation: ui.Animation{Duration: mobileReplyFade}})
	if started != nil && !started.IsZero() {
		mobileClock(*started, nil, mobileStatusFont(size), sweep)
	}
}

func (a *mobileApp) transcriptLatest(dock ui.Element, sid string, detail domain.SessionDetail, list *mobileTranscriptList, prefetch *transcriptPrefetch, load bool, caption string, started *time.Time, live bool, visualPhase ...time.Time) {
	a.transcriptLatestReactive(dock, sid, detail, list, prefetch, load, func() string { return caption }, started, func() bool { return live }, visualPhase...)
}

func (a *mobileApp) transcriptLatestReactive(dock ui.Element, sid string, detail domain.SessionDetail, list *mobileTranscriptList, prefetch *transcriptPrefetch, load bool, captionFn func() string, started *time.Time, liveFn func() bool, visualPhase ...time.Time) {
	c := ui.Current()
	read := a.model.HistoryReads[sid]
	const padding, gap, border = 10, 5, 1
	minW := mobileTapSize()
	targetWidth := ui.NewMemo(func() float32 {
		caption := captionFn()
		live := liveFn()
		font := ui.Font{Family: c.Theme().Font, Size: captionTextSize * c.Preferences().TextScale}
		textWidth := ui.ShapeText(caption, fontStyleAttr(font), 0).Width
		width := 2*(padding+border) + textWidth + footerIconSize + gap
		if live {
			width += transcriptGlyphSlot + gap
		}
		return max(float32(math.Ceil(float64(width))), minW)
	})
	widthAnim := ui.AnimateTo(targetWidth.Get, mobileTitleMotion)
	ui.AttachTo(dock, ui.Placement{Side: ui.SideTop, Align: style.Center, Offset: 4}, func(panel ui.Element) {
		panel.Style(style.ZIndex(2), mobileLiftFadeStyle(160*time.Millisecond, 6))
		button := mobileButton("回到最新消息", func() {
			prefetch.stop()
			if current, ok := a.model.Details[sid]; ok && list == a.history[sid] {
				detail = current
				load = detail.History != nil && detail.History.Newer
			}
			if load {
				a.readTranscriptHistory(sid, detail, domain.HistoryQuery{})
			} else if ui.Untrack(c.Preferences).ReduceMotion {
				list.ScrollToEnd()
			} else {
				list.ScrollToEnd(ui.Animation{Duration: 320 * time.Millisecond, Ease: mobileComposerMotionEase})
			}
		}).KeepFocus().Value(captionFn).Style(
			style.Align(style.Center),
			style.Justify(style.Center),
			style.Width(widthAnim.Get),
		).Disabled(load && (!a.model.Connected || read != nil && read.Pending && prefetch.cancel == nil))
		if pane := mobileTranscriptListBounds(list); pane.W > 0 {
			button.Style(style.MaxWidth(max(mobileTapSize(), pane.W-2*pageInset)))
		}
		button.Children(func() {
			ink := palette().secondary
			font := mobileStatusFont(captionTextSize)
			lineHeight := mobileStatusLineHeight(font)
			chip := ui.Row().Key("chip").Style(
				style.Width(style.Fill),
				style.Height(max(28, lineHeight+6)),
				style.Padding(0, padding, 0, padding),
				style.Align(style.Center),
				style.Justify(style.Center),
				style.Radius(14),
				style.Background(mobilePalette.floating),
				style.BorderWidth(border),
				style.BorderColor(mobilePalette.floatingEdge),
				ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: mobilePanelDuration, Ease: ui.EaseOut}, Colors: true}),
			).PassThrough(true)
			chip.Children(func() {
				ui.DynamicOn(liveFn, func(live bool) {
					caption := ui.Untrack(captionFn)
					row := ui.Row().Key(live).Style(
						style.MinWidth(0),
						style.Shrink(1),
						style.Align(style.Baseline),
						style.Gap(gap),
						style.Y(-inkCenterOffset(caption, font)),
						mobileFeedbackFade(160*time.Millisecond),
					).PassThrough(true)
					var sweep *mobileToolSweep
					var phase time.Time
					if live {
						phase = c.Now()
						if len(visualPhase) > 0 && !visualPhase[0].IsZero() {
							phase = visualPhase[0]
						} else if started != nil && !started.IsZero() {
							phase = *started
						}
						sweep = newMobileToolSweep(row, phase)
					}
					row.Children(func() {
						arrow := func() {
							transcriptGlyph(caption, font, footerIconSize, footerIconSize, func(p *ui.Painter, r ui.Rect) {
								paintCenteredSymbol(p, latestMobileSymbol, r, sweep.color(p, r, ink))
							})
						}
						if live {
							mobileToolStatusDotAt(caption, font, sweep, phase)
						} else {
							arrow()
						}
						sweep.captionSizedReactive(captionFn, captionTextSize, ui.ContentTransition{Animation: ui.Animation{Duration: 160 * time.Millisecond}})
						if live {
							arrow()
						}
					})
				})
			})
		})
	})
}
