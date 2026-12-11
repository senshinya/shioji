package main

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"shioji/internal/app"
	"shioji/internal/conversationui"
	"shioji/internal/domain"
	"shioji/internal/mobileclient"
)

const (
	mobileToolTextSize          = 11
	mobileToolGlyphSlot         = transcriptGlyphSlot
	mobileToolTimelineInset     = 10
	mobileToolTextColumn        = mobileToolTimelineInset + mobileToolGlyphSlot + 8
	mobileToolRowGap            = 8
	mobileToolSummaryGap        = 6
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

func (t *mobileToolTimeline) syncProgressHandoff(c *ui.Context, prevGroup, prevTurn, workTurn string, prevOwner conversationui.IndicatorOwner, groups map[int]mobileclient.ToolGroup, toolsShowProgress bool, liveReasoning string, lastIsAssistant, canAnimate bool) {
	if !canAnimate || c.Preferences().ReduceMotion || workTurn == "" || toolsShowProgress || liveReasoning != "" {
		t.handoff = nil
		return
	}
	if t.handoff != nil && t.handoff.Turn != workTurn {
		t.handoff = nil
	}
	if t.handoff == nil && prevGroup != "" && prevTurn == workTurn && lastIsAssistant {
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
		var originY, originX float32
		originScrollY := t.scrollY
		if fromFold {
			if r, ok := t.rowBounds[prevGroup]; ok && r.Y > 0 {
				originY = r.Y
			}
			for _, g := range groups {
				if g.Key == prevGroup {
					font := mobileStatusFont(c, mobileToolTextSize)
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
		if t.handoff.Active(c.Now(), c.Preferences().ReduceMotion) {
			c.AnimationFrame()
		} else {
			t.handoff = nil
		}
	}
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

func (t *mobileToolTimeline) syncToolStopMotion(c *ui.Context, stop *mobileSessionStop, turns []domain.Turn, groupOpen map[string]bool, canAnimate bool) {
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
				c.AnimationFrame()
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
		c.AnimationFrame()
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
	prepSweepStart     time.Time
	liveSweepStart     time.Time
	indicatorState     conversationui.IndicatorTurnState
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
	mobileclient.ToolTimeline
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

func (t *mobileToolTimeline) activeMorph(c *ui.Context, groupKey string) (*mobileToolGroupMorph, float32) {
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

func (t *mobileToolTimeline) observeTranscript(c *ui.Context, projection *mobileTranscriptProjection, transcript []mobileclient.TranscriptRow, items []domain.Item, groups map[int]mobileclient.ToolGroup, toolsShowProgress bool, liveReasoning string, liveEmptyReasoning bool, liveCompaction string, recovering, canAnimate, fromReplyFooter bool, rawItems ...[]domain.Item) {
	now := c.Now()
	reduce := c.Preferences().ReduceMotion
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
				c.AnimationFrame()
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
					morphStart := now
					closingY0 := float32(0)
					closingV0 := float32(0)
					chevronStart := now
					lh := origin.lineHeight
					if lh <= 0 {
						lh = mobileStatusLineHeight(mobileStatusFont(c, mobileToolTextSize))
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
					c.AnimationFrame()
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
			c.AnimationFrame()
		}
	}
	t.observeStamp = stamp
	t.observeValid = true
}

func (t *mobileToolTimeline) Toggle(key string) {
	t.ToolTimeline.Toggle(key)
	t.disclosureVersion++
	t.displayValid = false
}

func (t *mobileToolTimeline) ToggleAnimated(c *ui.Context, key string, toOpen bool, maxHeight float32, fromEnd bool) time.Duration {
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
	c.AnimationFrame()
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

func mobileToolRevealBudget(c *ui.Context, list *ui.ListState, dock ui.Element, heading ui.Rect, clampedReveal bool, startInset float32) float32 {
	if list == nil {
		return 0
	}
	bounds := list.Bounds(c)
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

func (t *mobileToolTimeline) applyPendingToolReveal(c *ui.Context, state *ui.ListState, displayRows []mobileTranscriptDisplayRow, offset int, startInset float32, newer bool) {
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

func (t *mobileToolTimeline) groupRevealProgress(c *ui.Context, group mobileclient.ToolGroup, morph *mobileToolGroupMorph, immediate bool, defaultMaxHeight float32) (float32, float32, bool) {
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
			m = &mobileToolDisclosure{from: 1 - target, to: target, start: now, duration: mobileToolDisclosureDuration, maxHeight: defaultMaxHeight}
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
		c.AnimationFrame()
	} else {
		delete(t.motions, group.Key)
	}
	return progress, maxHeight, fromEnd
}

func (t *mobileToolTimeline) buildDisplayRows(c *ui.Context, projection *mobileTranscriptProjection, transcript []mobileclient.TranscriptRow, items []domain.Item,
	groups map[int]mobileclient.ToolGroup, list *ui.ListState, dock ui.Element, phase string, started *time.Time, sweepPhase time.Time,
	observed bool, liveCompaction, recoveringToolGroup string, immediate bool, offset int, previewTail bool, steerTool *steerToolStatus, steerOutOpacity, steerOutSlot float32) ([]mobileTranscriptDisplayRow, []int, []ui.ListReveal) {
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
		defaultBudget := mobileToolRevealBudget(c, list, dock, ui.Rect{}, false, 0)
		var reveals []ui.ListReveal
		stillAnimating := false
		for i := 0; i < len(t.motionDisplay); i++ {
			if t.motionDisplay[i].kind != mobileRowToolHeading {
				continue
			}
			group := t.motionDisplay[i].group
			progress, maxHeight, fromEnd := t.groupRevealProgress(c, group, nil, immediate, defaultBudget)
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
	defaultBudget := mobileToolRevealBudget(c, list, dock, ui.Rect{}, false, 0)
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
		morph, morphP := t.activeMorph(c, group.Key)
		progress, maxHeight, fromEnd := t.groupRevealProgress(c, group, morph, immediate, defaultBudget)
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
				// The prose footer glides the single live green dot downward from
				// frame 0; vacate the outgoing tool row's dot immediately while
				// keeping its layout slot collapsing smoothly.
				outgoingFade = 0
				outgoingSlot = slot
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

func (t *mobileToolTimeline) observeLiveArrivals(c *ui.Context, transcript []mobileclient.TranscriptRow, items []domain.Item,
	groups map[int]mobileclient.ToolGroup, canAnimate, immediate bool, arrivingGroup func(string) bool) {
	if !canAnimate || immediate || (!t.hasLiveOpenGroup && len(t.morphs) == 0) {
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
		morph, _ := t.activeMorph(c, group.Key)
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
		arr.observe(now, items[row.First:row.End], true)
		t.arrivals[group.Key] = arr
	}
}

func mobileToolReveal(c *ui.Context, header ui.Element, open, immediate bool, initialFrom ...float32) float32 {
	target := float32(0)
	if open {
		target = 1
	}
	motion := ui.Local(header, "tool-disclosure", func() mobileToolDisclosure {
		if len(initialFrom) > 0 && !immediate && !c.Preferences().ReduceMotion && initialFrom[0] != target {
			return mobileToolDisclosure{from: initialFrom[0], to: target, start: c.Now(), duration: mobileReasoningMorph}
		}
		return mobileToolDisclosure{to: target}
	})
	if immediate || c.Preferences().ReduceMotion {
		*motion = mobileToolDisclosure{to: target}
		return target
	}
	now := c.Now()
	position, active := motion.position(now)
	if motion.to != target {
		distance := max(position-target, target-position)
		*motion = mobileToolDisclosure{from: position, to: target, start: now,
			duration: time.Duration(float32(mobileToolDisclosureDuration) * distance)}
		active = motion.duration > 0
	}
	if active {
		c.AnimationFrame()
	}
	return ui.EaseOut(position)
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

func (a *mobileApp) toolGroupHeading(c *ui.Context, d mobileTranscriptDisplayRow, timeline *mobileToolTimeline,
	list *ui.ListState, dock ui.Element, rowIndex int, startInset float32, phase string, started *time.Time, observed bool) {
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
	header := c.Key("disclosure")
	font := mobileStatusFont(c, mobileToolTextSize)
	lineHeight := mobileStatusLineHeight(font)
	progress := d.reveal
	button := transcriptDisclosure(mobileButton(header, title, nil)).
		MinHeight(lineHeight).AlignItems(ui.Baseline).Expanded(group.Open)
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
	if live && !group.Open && morph == nil && !disclosing && timeline != nil {
		fh, fhU = timeline.activeIndicatorHandoff(c, group.Key)
	}
	originLiveFoldedMorph := originLive && !group.Open && morphP > 0 && morph.origin.label != ""
	inlineFactor := 1 - morphP
	if closingMorph || statusHandoff {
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
		avail := timeline.viewport.W - 2*pageInset - mobileToolGlyphSlot - mobileSingleLineTextWidth(title, font) - clockW - 14 - 4*mobileToolSummaryGap
		if avail > 0 {
			displayPhase = mobileFitPhaseLabel(displayPhase, font, avail)
		}
	}
	lastLive := ui.Local(button, "tool-live-state", func() mobileReasoningLiveState { return mobileReasoningLiveState{} })
	liveFolded := live && !group.Open && !disclosing && !suppressInline
	if liveFolded && displayPhase != "" {
		lastLive.caption = displayPhase
		lastLive.started = started
		lastLive.phase = sweepStart
	}
	hasExternalExit := (outgoing && !handoffToProse) || stoppingExtent > 0
	liveTarget := float32(0)
	if liveFolded {
		liveTarget = 1
	}
	var exitWeight float32
	if group.Open || disclosing || hasExternalExit || c.Preferences().ReduceMotion {
		exitWeight = button.Jump("tool-live-exit", liveTarget)
	} else {
		exitWeight = button.AnimateTo("tool-live-exit", liveTarget, ui.Animation{Duration: mobileReplyFade, Ease: ui.EaseOut})
	}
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
			if live && list.FollowingEnd() {
				// Live running groups keep bottom-follow active while expanding or
				// collapsing, keeping the reader pinned to live output above the composer.
				budget = mobileToolRevealBudget(c, list, dock, ui.Rect{}, false, startInset)
				fromEnd = conversationui.TranscriptScrollable(list)
			} else {
				headingBounds := button.Bounds()
				headingY = headingBounds.Y - list.Bounds(c).Y - float32(transcriptItemGap)/2
				// Hold the clicked heading steady on the tap frame (and strictly
				// on collapse). When opening, applyPendingToolReveal upgrades this
				// anchor to a clamped reveal once the child rows enter layout.
				list.KeepRowWithinContent(rowIndex, headingY)
				clampedReveal = opening
				budget = mobileToolRevealBudget(c, list, dock, headingBounds, clampedReveal, startInset)
			}
		}
		duration := timeline.ToggleAnimated(c, group.Key, opening, budget, fromEnd)
		if clampedReveal {
			timeline.pendingReveal = &mobilePendingToolReveal{
				group:    group.Key,
				headingY: headingY,
				start:    c.Now(),
				duration: duration,
			}
		}
	}).Children(func() {
		line := header.Key("line")
		row := ui.Row(line).MinWidth(0).MinHeight(lineHeight).Shrink(1).AlignItems(ui.Baseline).Gap(mobileToolSummaryGap).PassThrough()
		fhGlideU := fh.GlideFraction(c.Now(), c.Preferences().ReduceMotion)
		glidingIntoFold := fh != nil && fh.Glide != nil && fh.Glide.OriginY > 0 && fhGlideU < 1 && !c.Preferences().ReduceMotion
		var foldGlideFn func(ui.Rect) ui.Transform
		if glidingIntoFold {
			foldGlideFn = mobileIndicatorGlideTransformFunc(list, timeline, fh.Glide.OriginY, fh.Glide.OriginScrollY, 0, fhGlideU, false, c.Preferences().ReduceMotion)
		}
		sweepStrength := dotWeight
		if statusHandoff {
			sweepStrength = max(sweepStrength, inlineOpacityWeight)
		}
		sweep := mobileSmoothedToolSweep(line, row, timeline, sweepStart, sweepStrength, disclosing || statusHandoff || glidingIntoFold)
		row.Children(func() {
			conversationui.IndicatorIconCrossfadeSlot(
				line,
				mobileToolGlyphSlot,
				lineHeight,
				0,
				terminalWeight,
				thinkingWeight,
				dotWeight,
				func(a float32) {
					mobileToolGlyph(line.Key("terminal"), toolGroupSymbol, title, font).Opacity(a)
				},
				func(a float32) {
					originIcon := morph.origin.settledIcon
					if originIcon == nil {
						originIcon = toolThinkingSymbol
					}
					mobileToolGlyph(line.Key("summary"), originIcon, title, font).Absolute().Left(0).Top(0).Opacity(a)
				},
				func(a float32) ui.Element {
					return mobileToolStatusDotAt(line.Key("live"), title, font, sweep, sweepStart).Opacity(a)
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
				ink := palette(c).secondary
				titleGlyphs := ui.Shape(title, font)
				phaseGlyphs := ui.Shape(effPhase, font)
				mobileIndicatorCrossfadeBox(line.Key("morph-box"), morph.origin.label, outW, inW, u, mobileToolTextSize, sweep, func() {
					mobileInlineText(line.Key("title"), title, font, titleW, func(p *ui.Painter, r ui.Rect, baseline float32) {
						sweep.text(p, titleGlyphs, r.X, baseline, ink)
					})
					ui.Row(line.Key("phase")).MarginStart(mobileToolSummaryGap).AlignItems(ui.Baseline).Children(func() {
						mobileInlineText(line.Key("phase-text"), effPhase, font, phaseW, func(p *ui.Painter, r ui.Rect, baseline float32) {
							sweep.text(p, phaseGlyphs, r.X, baseline, ink)
						})
					})
				})
				if effStart != nil && !effStart.IsZero() {
					mobileClock(line.Key("elapsed"), *effStart, nil, font, sweep)
				}
				chevronOpacity := ui.EaseOut(max(0, min(1, (u-0.25)/0.75)))
				ui.Row(line.Key("arrow-slot")).Opacity(chevronOpacity).Children(func() {
					paintMobileToolChevron(line.Key("arrow"), title, font, -90, sweep)
				})
				return
			}
			numeric := ui.ContentTransition{Numeric: true, Animation: &ui.Animation{Duration: mobileReplyFade}}
			var prefixLeadGap float32 = mobileToolSummaryGap
			if fh != nil {
				targetW := mobileSingleLineTextWidth(title, font)
				ink := palette(c).secondary
				titleGlyphs := ui.Shape(title, font)
				prefixLeadGap = conversationui.IndicatorPrefixRevealBox(line, "title-box", lineHeight, targetW, mobileToolSummaryGap, fhU, func(inAlpha, offsetX float32) {
					el := mobileInlineText(line.Key("title"), title, font, targetW, func(p *ui.Painter, r ui.Rect, baseline float32) {
						sweep.text(p, titleGlyphs, r.X, baseline, ink)
					}).Opacity(inAlpha)
					if offsetX != 0 {
						el.Transform(ui.Translation(offsetX, 0))
					}
				})
			} else if morphP > 0 && morph.origin.label != "" {
				originW := mobileSingleLineTextWidth(morph.origin.label, font)
				targetW := mobileSingleLineTextWidth(title, font)
				conversationui.IndicatorMorphTitleBox(
					line,
					"title-box",
					lineHeight,
					originW,
					targetW,
					morphP,
					morph.elapsedFraction(c.Now()),
					statusHandoff,
					func(outAlpha, inAlpha float32) {
						sweep.captionCrossDissolve(line.Key("title"), morph.origin.label, title, mobileToolTextSize, outAlpha, inAlpha)
					},
					func(_ float32) {
						sweep.captionMorph(line.Key("title"), morph.origin.label, title, mobileToolTextSize, morphP)
					},
				)
			} else {
				ui.Column(line.Key("title-box")).MinWidth(0).Shrink(0).Children(func() {
					sweep.captionSized(line.Key("title"), title, mobileToolTextSize, numeric)
				})
			}
			inlineSlotExtent := inlineSlotWeight * inlineFactor
			inlineFadeExtent := inlineOpacityWeight * inlineFactor
			var discloseTailSpacer float32
			if exitingFoldedLive {
				// Crossfade outgoing inline phase+clock cleanly into settled outcome
				// ("已完成" / "调用结束") via the unified IndicatorExitTailBox.
				u := max(0, min(1, 1-exitWeight))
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
				conversationui.IndicatorExitTailBox(
					line,
					"exit-tail-box",
					lineHeight,
					outW,
					inW,
					u,
					handoffToProse,
					func(_ float32) {
						if handoffToProse {
							// Keep exact caption baseline without mounting a second hidden
							// clock in the accessibility tree while prose footer owns it.
							pGlyphs := ui.Shape(displayPhase, font)
							mobileInlineText(line.Key("out-phase"), displayPhase, font, outW, func(p *ui.Painter, r ui.Rect, baseline float32) {
								p.Glyphs(pGlyphs, r.X, baseline, palette(c).secondary)
							})
						} else {
							ui.Row(line.Key("out-phase-row")).Gap(mobileToolSummaryGap).AlignItems(ui.Baseline).Children(func() {
								mobileToolPhase(line.Key("out-phase"), displayPhase, started, mobileToolTextSize, nil)
							})
						}
					},
					func(_ float32) {
						ink := palette(c).secondary
						outGlyphs := ui.Shape(outcome, font)
						mobileInlineText(line.Key("outcome"), outcome, font, inW, func(p *ui.Painter, r ui.Rect, baseline float32) {
							p.Glyphs(outGlyphs, r.X, baseline, ink)
						})
					},
				)
			} else {
				if outcome != "" && !live && !outgoing {
					sweep.captionSized(line.Key("outcome"), outcome, mobileToolTextSize, numeric)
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
					phaseKey := line.Key("inline-phase")
					if fh != nil {
						phaseRow := ui.Row(phaseKey).Gap(mobileToolSummaryGap).AlignItems(ui.Baseline)
						if gapDelta := prefixLeadGap - mobileToolSummaryGap; gapDelta < 0 {
							// Cancel row's static 6pt gap at u=0 so "进行中" never jumps
							// right by 6pt on Frame 0 before "N 次工具调用" slides out.
							phaseRow.MarginStart(gapDelta)
						}
						if glidingIntoFold && foldGlideFn != nil {
							phaseRow.TransformFunc(foldGlideFn)
						}
						phaseRow.Children(func() {
							fromLabel := fh.FromLabel()
							if fromLabel != "" && fromLabel != displayPhase && fhU < 1 {
								mobileIndicatorCrossfadeLabel(phaseKey.Key("phase"), fromLabel, displayPhase, mobileToolTextSize, fhU, sweep)
							} else {
								// Keep fh alive for the full handoff duration so "N 次工具调用"
								// and the chevron finish revealing smoothly while phase + clock glide right.
								ink := palette(c).secondary
								pW := mobileSingleLineTextWidth(displayPhase, font)
								pGlyphs := ui.Shape(displayPhase, font)
								mobileInlineText(phaseKey.Key("phase"), displayPhase, font, pW, func(p *ui.Painter, r ui.Rect, baseline float32) {
									sweep.text(p, pGlyphs, r.X, baseline, ink)
								})
							}
							if started != nil && !started.IsZero() {
								mobileClock(phaseKey.Key("elapsed"), *started, nil, font, sweep)
							}
						})
					} else if inlineSlotExtent >= 1 && inlineFadeExtent >= 1 {
						mobileToolPhase(phaseKey, displayPhase, started, mobileToolTextSize, sweep)
					} else if stoppingExtent <= 0 {
						width := mobileSingleLineTextWidth(displayPhase, font)
						if started != nil && !started.IsZero() {
							clockFont := font
							clockFont.Features = "tnum"
							width += mobileSingleLineTextWidth(mobileElapsed(c.Now().Sub(*started).Milliseconds()), clockFont) + mobileToolSummaryGap
						}
						phaseRow := ui.Row(phaseKey).Gap(mobileToolSummaryGap).AlignItems(ui.Baseline).
							Width(width * inlineSlotExtent).MinWidth(0).Clip().Opacity(inlineFadeExtent)
						phaseRow.Children(func() {
							if inlineFadeExtent > 0 {
								mobileToolPhase(phaseKey, displayPhase, started, mobileToolTextSize, sweep)
							}
						})
					}
				}
			}
			if stoppingExtent > 0 {
				stopW := mobileSingleLineTextWidth(stopLabel, font)
				ink := palette(c).secondary
				stopGlyphs := ui.Shape(stopLabel, font)
				conversationui.IndicatorStopBadge(line, "stopping", lineHeight, stopW, stoppingExtent, func() {
					mobileInlineText(line.Key("stop-label"), stopLabel, font, stopW, func(p *ui.Painter, r ui.Rect, baseline float32) {
						p.Glyphs(stopGlyphs, r.X, baseline, ink)
					})
				})
			}
			chevronOpacity := float32(1)
			if fh != nil {
				chevronOpacity = ui.EaseOut(max(0, min(1, (fhU-0.25)/0.75)))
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
			if c.Preferences().ReduceMotion {
				chevronAngle = -90
				if group.Open {
					chevronAngle = 0
				}
			}
			if clockOpacity > 0 {
				trailing := ui.Row(line.Key("trailing-slot")).MinHeight(lineHeight).Shrink(0).AlignItems(ui.Baseline)
				clockFont := font
				clockFont.Features = "tnum"
				clockWidth := mobileSingleLineTextWidth(mobileElapsed(c.Now().Sub(*morph.origin.started).Milliseconds()), clockFont)
				trailing.MinWidth(clockWidth + mobileToolSummaryGap)
				trailing.Children(func() {
					ui.Row(line.Key("arrow-slot")).Opacity(chevronOpacity).Children(func() {
						paintMobileToolChevron(line.Key("arrow"), title, font, chevronAngle, sweep)
					})
					clockKey := line.Key("elapsed")
					slot := ui.Row(clockKey).Absolute().Left(0).Top(0).AlignItems(ui.Baseline).Opacity(clockOpacity)
					slot.Children(func() { mobileClock(clockKey, *morph.origin.started, nil, font, sweep) })
				})
			} else if chevronOpacity < 1 || discloseTailSpacer > 0 {
				ui.Row(line.Key("arrow-slot")).MarginStart(discloseTailSpacer).Opacity(chevronOpacity).Children(func() {
					paintMobileToolChevron(line.Key("arrow"), title, font, chevronAngle, sweep)
				})
			} else {
				paintMobileToolChevron(line.Key("arrow"), title, font, chevronAngle, sweep)
			}
		})
	})
}

func (a *mobileApp) toolGroupItem(c *ui.Context, parent *mygo.Window, session domain.Session, tool domain.Item,
	d mobileTranscriptDisplayRow, lastInGroup bool, timeline *mobileToolTimeline, list *ui.ListState, rowIndex int, topPad float32,
	liveCompaction string, target string, reveal bool, freshReasoning func(string) bool, decorate func(domain.Item) *markdown.RangeDecoration) {
	p := palette(c)
	font := mobileStatusFont(c, mobileToolTextSize)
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
	entrance := float32(1)
	if timeline.arrivals != nil {
		if arr := timeline.arrivals[group.Key]; arr != nil {
			entrance = arr.progress(c.Now(), tool.ID)
			if entrance < 1 {
				// The measured row already moves the followed viewport.
				list.FollowAnimation = nil
				c.AnimationFrame()
			}
		}
	}
	row := c.Key(tool.ID)
	closingBody := closingMorph && morph.keepStatus && domain.ReasoningSummary(tool) && leadMorphP >= 0.99
	mobileToolCallLayout(row, entrance, func(call ui.Element) {
		if !lastInGroup && !closingBody {
			call.Padding(0, 0, mobileToolRowGap, 0)
		}
		if closingBody {
			if bodyOp := morph.closingBodyOpacity(c.Now()); bodyOp < 1 {
				call.Opacity(bodyOp)
			}
		}
		if tool.ID == target {
			call.Background(p.selected).Radius(cardRadius)
			if reveal && group.Open {
				call.ScrollIntoView(ui.ScrollIntoViewOptions{Block: ui.ScrollCenter})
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
					painter.Fill(ui.Rect{X: x, Y: bounds.Y, W: 1, H: bounds.H - 2}, p.line, 0)
				}
			})
		} else if d.groupLen > 1 && d.groupPos+1 < d.groupLen {
			call.Draw(func(painter *ui.Painter, bounds ui.Rect) {
				x := bounds.X + mobileToolTimelineInset*(1-leadMorphP) + mobileToolGlyphSlot/2 - .5
				top := bounds.Y + lineHeight
				if bounds.Y+bounds.H > top {
					painter.Fill(ui.Rect{X: x, Y: top, W: 1, H: bounds.Y + bounds.H - top}, p.line, 0)
				}
			})
		}
		keepItemPosition := func() {
			list.KeepRowWithinContent(rowIndex, call.Bounds().Y-list.Bounds(c).Y-topPad)
		}
		call.Children(func() {
			if domain.ReasoningSummary(tool) {
				fresh := freshReasoning != nil && freshReasoning(tool.ID)
				a.mobileToolReasoning(row, parent, session, tool, font, mark, fresh, leadMorphP, closingBody)
				return
			}
			if domain.ContextCompaction(tool) {
				mobileToolCompaction(row, tool, liveCompaction == tool.ID, a.connectionPresentation(row).recovering(), font)
				return
			}
			body := timeline.bodies[tool.ID]
			if body == nil {
				body = new(bool)
				timeline.bodies[tool.ID] = body
			}
			a.toolItemWithTitle(row, parent, session, tool, d.titleInfo, body, mark, true, list, keepItemPosition)
		})
	})
}

func (a *mobileApp) toolGroupStatus(c *ui.Context, d mobileTranscriptDisplayRow, timeline *mobileToolTimeline) {
	font := mobileStatusFont(c, mobileToolTextSize)
	lineHeight := mobileStatusLineHeight(font)
	if d.recoveringPlaceholder {
		ui.Row(c.Key("recovering-progress")).MinHeight(lineHeight).AlignItems(ui.Center)
		return
	}
	trailing := d.trailing
	if !trailing.active {
		return
	}
	row := c.Key("progress")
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
		status := ui.Row(row).MinHeight(lineHeight).AlignSelf(ui.Start).Gap(mobileToolSummaryGap).AlignItems(ui.Baseline)
		if liftY != 0 {
			status.Transform(ui.Translation(0, liftY))
		}
		status.Children(func() {
			mobileToolStatusDotAt(row, trailing.phase, font, nil, d.sweepStart)
			if captionOpacity > 0 {
				ui.Row(row.Key("caption-wrap")).AlignItems(ui.Baseline).Opacity(captionOpacity).Children(func() {
					mobileToolPhase(row.Key("phase"), trailing.phase, trailing.started, mobileToolTextSize, nil)
				})
			}
		})
		return
	}
	disclosingStatus := !d.outside && !(d.keepStatus && d.group.Open) && !d.hasOutgoing && ((d.reveal > 0 && d.reveal < 1) || (d.reveal == 0 && d.morph != nil && d.morph.origin.wasLive && d.group.Open))
	if disclosingStatus {
		rowStep := lineHeight + float32(transcriptItemGap)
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
		conversationui.IndicatorDiscloseRideLine(
			row,
			lineHeight,
			rowStep,
			originX,
			d.reveal,
			mobileToolSummaryGap,
			"",
			func(status ui.Element) {
				mobileSmoothedToolSweep(row, status, timeline, d.sweepStart, 1, true)
			},
			func() ui.Element {
				return mobileToolStatusDotAt(row.Key("dot"), displayPhase, font, nil, d.sweepStart)
			},
			func() {
				mobileToolPhase(row.Key("phase"), displayPhase, trailing.started, mobileToolTextSize, nil)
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
	paint := func(target *ui.Context) {
		status := ui.Row(target).MinHeight(lineHeight).AlignSelf(ui.Start).Gap(mobileToolSummaryGap).AlignItems(ui.Baseline)
		if statusOpacity < 1 {
			status.Opacity(statusOpacity)
		}
		sweep := mobileSmoothedToolSweep(target, status, timeline, d.sweepStart, statusOpacity, false)
		status.Children(func() {
			mobileToolStatusDotAt(target, trailing.phase, font, sweep, d.sweepStart)
			mobileToolPhase(target, trailing.phase, trailing.started, mobileToolTextSize, sweep)
		})
	}
	shell := ui.Column(c.Key("progress-slot")).FillWidth()
	if d.hasOutgoing {
		shell.Clip().Height(lineHeight * d.outgoingSlot)
	}
	shell.Children(func() {
		if !d.hasOutgoing || statusOpacity > 0 {
			paint(row)
		}
	})
}

func (a *mobileApp) mobileToolReasoning(c *ui.Context, parent *mygo.Window, session domain.Session, item domain.Item, font ui.Font, mark *markdown.RangeDecoration, fresh bool, morphP float32, closingBody ...bool) ui.Element {
	body := conversationui.ReasoningSummaryText(item)
	firstLine, _, _ := strings.Cut(body, "\n")
	rs := ui.Local(c.Root(), "reasoning-state:"+session.ID+":"+item.ID, func() mobileReasoningState { return mobileReasoningState{} })
	p := morphP
	closing := len(closingBody) > 0 && closingBody[0]
	marginStart := float32(mobileToolTextColumn)
	if closing {
		// Match standalone reasoning's 22pt left indent so line wrapping stays
		// pixel-identical on the merge frame with zero layout reflow.
		marginStart = mobileToolGlyphSlot + 6
	}
	text := a.reasoningMarkdown(c.Key("reasoning"), parent, session, &rs.presented, body, !item.Final, fresh, palette(c).secondary, font, mobileStatusLineHeight(font), mark).
		AlignSelf(ui.Stretch).MinWidth(0).MarginStart(marginStart)
	if p > 0 && !closing {
		const indentDelta = mobileToolTextColumn - (mobileToolGlyphSlot + 6)
		text.Transform(ui.Translation(-indentDelta*p, 0))
	}
	if body != "" && !closing {
		glyph := mobileToolGlyph(c.Key("timeline-icon"), toolThinkingSymbol, firstLine, font).Absolute().Left(mobileToolTimelineInset).Top(0)
		if p > 0 {
			glyph.Opacity(max(0, (.55-p)/.55))
		}
	}
	return text
}

func mobileToolCompaction(c *ui.Context, item domain.Item, live, recovering bool, font ui.Font) ui.Element {
	title := mobileCompactionTitle(item, live, recovering, false)
	text := ui.Text(c.Key("compaction"), title).Font(font.Family).FontSize(font.Size).
		FixedLineHeight(mobileStatusLineHeight(font)).TextColor(palette(c).secondary).
		MaxLines(2).AlignSelf(ui.Stretch).MinWidth(0).MarginStart(mobileToolTextColumn).
		ContentTransition(ui.ContentTransition{Animation: &ui.Animation{Duration: mobileReplyFade}})
	mobileToolGlyph(c.Key("timeline-icon"), toolCompactSymbol, title, font).Absolute().Left(mobileToolTimelineInset).Top(0)
	return text
}

func mobileToolGlyph(c *ui.Context, symbol *ui.SVG, title string, font ui.Font) ui.Element {
	return transcriptSymbol(c, symbol, title, font, mobileToolIconSlot, palette(c).secondary)
}

func mobileToolStatusDot(c *ui.Context, title string, font ui.Font, sweep *mobileToolSweep) ui.Element {
	const size = 6
	ink := palette(c).active
	pulse := !c.Preferences().ReduceMotion
	return transcriptGlyph(c, title, font, transcriptGlyphSlot, size, func(p *ui.Painter, r ui.Rect) {
		p.Fill(r, mobileBreathingInk(p, sweep.color(p, r, ink), pulse), size/2)
	})
}

func paintMobileToolChevron(c *ui.Context, title string, font ui.Font, angle float32, sweep *mobileToolSweep) {
	const size = 14
	ink := palette(c).secondary
	transcriptGlyph(c, title, font, size, size, func(p *ui.Painter, r ui.Rect) {
		p.Transform(ui.Rotation(angle), r.X+size/2, r.Y+size/2, func() {
			paintCenteredSymbol(p, toolChevronSymbol, r, sweep.color(p, r, ink))
		})
	})
}

func mobileToolPhase(c *ui.Context, phase string, started *time.Time, size float32, sweep *mobileToolSweep) {
	sweep.captionSized(c.Key("phase"), phase, size, ui.ContentTransition{Animation: &ui.Animation{Duration: mobileReplyFade}})
	if started != nil && !started.IsZero() {
		mobileClock(c.Key("elapsed"), *started, nil, mobileStatusFont(c, size), sweep)
	}
}

func (a *mobileApp) transcriptLatest(c *ui.Context, dock ui.Element, sid string, detail domain.SessionDetail, list *ui.ListState, prefetch *transcriptPrefetch, load bool, caption string, started *time.Time, live bool, visualPhase ...time.Time) {
	p := palette(c)
	read := a.model.HistoryReads[sid]
	button := mobileButton(c, "回到最新消息", func() {
		prefetch.stop()
		if load {
			a.readTranscriptHistory(sid, detail, domain.HistoryQuery{})
		} else if c.Preferences().ReduceMotion {
			list.ScrollToEnd()
		} else {
			list.ScrollToEnd(ui.Animation{Duration: 320 * time.Millisecond, Ease: mobileComposerMotionEase})
		}
	}).KeepFocus().Value(caption).AlignItems(ui.Center).Justify(ui.Center).
		AttachTo(dock, ui.AnchorTop, ui.AnchorBottom).Margin(0, 0, 4, 0).ZIndex(2).
		Transition(mobileLiftFade(c, 160*time.Millisecond, 6)).
		Disabled(load && (!a.model.Connected || read != nil && read.Pending && prefetch.cancel == nil))
	const padding, gap, border = 10, 5, 1
	font := mobileStatusFont(c, captionTextSize)
	textWidth, _ := ui.ShapeText(caption, font, 0).Size()
	width := 2*(padding+border) + textWidth + footerIconSize + gap
	if live {
		width += transcriptGlyphSlot + gap
	}
	target := max(float32(math.Ceil(float64(width))), mobileTapSize(c))
	shown := button.AnimateTo("latest-width", target, mobileTitleMotion)
	button.Width(shown)
	if pane := list.Bounds(c); pane.W > 0 {
		button.MaxWidth(max(mobileTapSize(c), pane.W-2*pageInset))
	}
	button.Children(func() {
		ink := p.secondary
		lineHeight := mobileStatusLineHeight(font)
		chip := ui.Row(c.Key("chip")).FillWidth().Height(max(28, lineHeight+6)).PaddingX(padding).
			AlignItems(ui.Center).Justify(ui.Center).Radius(14).Background(p.floating).Border(border, p.floatingEdge).
			PassThrough().Transition(ui.ElementTransition{Colors: true, Duration: mobilePanelTransition.Duration, Ease: ui.EaseOut})
		chip.Children(func() {
			line := c.Key("content")
			row := ui.Row(line.Key(live)).MinWidth(0).Shrink(1).AlignItems(ui.Baseline).Gap(gap).PassThrough().Transition(mobileFeedbackFade(160 * time.Millisecond)).
				Transform(ui.Translation(0, -inkCenterOffset(caption, font)))
			var sweep *mobileToolSweep
			var phase time.Time
			if live {
				phase = *ui.Local(row, "latest-sweep-start", c.Now)
				if len(visualPhase) > 0 && !visualPhase[0].IsZero() {
					phase = visualPhase[0]
				} else if started != nil && !started.IsZero() {
					phase = *started
				}
				sweep = newMobileToolSweep(line, row, phase)
			}
			row.Children(func() {
				arrow := func() {
					transcriptGlyph(line.Key("arrow"), caption, font, footerIconSize, footerIconSize, func(p *ui.Painter, r ui.Rect) {
						paintCenteredSymbol(p, latestMobileSymbol, r, sweep.color(p, r, ink))
					})
				}
				if live {
					mobileToolStatusDotAt(line.Key("dot"), caption, font, sweep, phase)
				} else {
					arrow()
				}
				sweep.caption(line.Key("caption"), caption, ui.ContentTransition{Animation: &ui.Animation{Duration: 160 * time.Millisecond}})
				if live {
					arrow()
				}
			})
		})
	})
}
