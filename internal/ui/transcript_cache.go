package ui

import (
	"slices"
	"strings"
	"time"
	"unsafe"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/conversationui"
	"shioji/internal/domain"
)

type toolTitleFileSig struct {
	path, destination, kind string
}

type toolTitlePartSig struct {
	kind, label, text string
}

type toolTitleItemSig struct {
	id, kind, name, presentation, text string
	files                              []toolTitleFileSig
	parts                              []toolTitlePartSig
	actions                            []domain.CommandAction
}

func toolTitleUsesParts(presentation string) bool {
	switch presentation {
	case "web", "image", "agents", "mcp":
		return true
	default:
		return false
	}
}

func makeToolTitleItemSig(item domain.Item) toolTitleItemSig {
	sig := toolTitleItemSig{
		id:           item.ID,
		kind:         item.Kind,
		name:         item.Name,
		presentation: item.Presentation,
		text:         item.Text,
	}
	if len(item.Files) > 0 {
		sig.files = make([]toolTitleFileSig, len(item.Files))
		for i, f := range item.Files {
			sig.files[i] = toolTitleFileSig{path: f.Path, destination: f.Destination, kind: f.Kind}
		}
	}
	if toolTitleUsesParts(item.Presentation) && len(item.Parts) > 0 {
		sig.parts = make([]toolTitlePartSig, len(item.Parts))
		for i, p := range item.Parts {
			sig.parts[i] = toolTitlePartSig{kind: p.Kind, label: p.Label, text: p.Text}
		}
	}
	if item.Presentation == "command" && len(item.CommandActions) > 0 {
		sig.actions = slices.Clone(item.CommandActions)
	}
	return sig
}

func toolTitleItemMatches(item domain.Item, sig *toolTitleItemSig) bool {
	if item.ID != sig.id || item.Kind != sig.kind || item.Name != sig.name ||
		item.Presentation != sig.presentation || item.Text != sig.text {
		return false
	}
	if len(item.Files) != len(sig.files) {
		return false
	}
	for i, f := range item.Files {
		s := sig.files[i]
		if f.Path != s.path || f.Destination != s.destination || f.Kind != s.kind {
			return false
		}
	}
	if toolTitleUsesParts(item.Presentation) {
		if len(item.Parts) != len(sig.parts) {
			return false
		}
		for i, p := range item.Parts {
			s := sig.parts[i]
			if p.Kind != s.kind || p.Label != s.label || p.Text != s.text {
				return false
			}
		}
	} else if len(sig.parts) != 0 {
		return false
	}
	if item.Presentation == "command" {
		if len(item.CommandActions) != len(sig.actions) {
			return false
		}
		for i, a := range item.CommandActions {
			if a != sig.actions[i] {
				return false
			}
		}
	} else if len(sig.actions) != 0 {
		return false
	}
	return true
}

type cachedToolItemTitle struct {
	sig  toolTitleItemSig
	info conversationui.ToolTitleInfo
}

type cachedToolGroupTitles struct {
	sigs   []toolTitleItemSig
	titles map[string]*conversationui.ToolTitleInfo
}

type toolTitleCache struct {
	sessionID string
	items     map[string]cachedToolItemTitle
	groups    map[string]*cachedToolGroupTitles
}

func newToolTitleCache(sessionID string) *toolTitleCache {
	return &toolTitleCache{
		sessionID: sessionID,
		items:     map[string]cachedToolItemTitle{},
		groups:    map[string]*cachedToolGroupTitles{},
	}
}

func (c *toolTitleCache) parseItem(item domain.Item) conversationui.ToolTitleInfo {
	if cached, ok := c.items[item.ID]; ok && toolTitleItemMatches(item, &cached.sig) {
		return cached.info
	}
	info := conversationui.ParseToolTitle(item)
	c.items[item.ID] = cachedToolItemTitle{
		sig:  makeToolTitleItemSig(item),
		info: info,
	}
	return info
}

func (c *toolTitleCache) disambiguateGroup(groupKey string, items []domain.Item) map[string]*conversationui.ToolTitleInfo {
	if cached := c.groups[groupKey]; cached != nil && len(cached.sigs) == len(items) {
		same := true
		for i := range items {
			if !toolTitleItemMatches(items[i], &cached.sigs[i]) {
				same = false
				break
			}
		}
		if same {
			return cached.titles
		}
	}
	raw := conversationui.DisambiguateToolTitlesWith(items, c.parseItem)
	titles := make(map[string]*conversationui.ToolTitleInfo, len(raw))
	for id, info := range raw {
		infoCopy := info
		titles[id] = &infoCopy
	}
	sigs := make([]toolTitleItemSig, len(items))
	for i, item := range items {
		if cached, ok := c.items[item.ID]; ok && toolTitleItemMatches(item, &cached.sig) {
			sigs[i] = cached.sig
		} else {
			sigs[i] = makeToolTitleItemSig(item)
		}
	}
	c.groups[groupKey] = &cachedToolGroupTitles{sigs: sigs, titles: titles}
	return titles
}

func (v *View) disambiguateToolTitles(groupKey string, items []domain.Item) map[string]*conversationui.ToolTitleInfo {
	if v.toolTitles == nil || v.toolTitles.sessionID != v.Model.SessionID {
		v.toolTitles = newToolTitleCache(v.Model.SessionID)
	}
	return v.toolTitles.disambiguateGroup(groupKey, items)
}

func toolCommandForTitle(item domain.Item, info conversationui.ToolTitleInfo) string {
	if item.Name == "Bash" {
		return info.Command
	}
	return conversationui.ToolCommand(item)
}

type transcriptItemSnap struct {
	id, turnID, workID, replyTo        string
	kind, presentation, name, status   string
	phase, cwd, nonExecutionKind, text string
	userFeedback                       string
	final, truncated, historySpacer    bool
	order, activityOrder               int64
	hasExitCode                        bool
	exitCode                           int
	hasDurationMS                      bool
	durationMS                         int64
	hasSentAt                          bool
	sentAt                             time.Time
	hasAutoReview                      bool
	autoReview                         domain.AutoApprovalReview
	hasMcpApp                          bool
	mcpApp                             domain.McpAppSurface
	hasPlanProposal                    bool
	planProposal                       domain.PlanProposal
	hasSystemNotice                    bool
	systemNotice                       domain.SystemNotice
	hasBeforeTokens                    bool
	beforeTokens                       int64
	hasAfterTokens                     bool
	afterTokens                        int64
	parts                              []domain.ContentPart
	files                              []domain.FileChange
	agents                             []domain.AgentActivity
	actions                            []domain.CommandAction
	locations                          []domain.ItemLocation
	searchResults                      []domain.SearchResultEntry
	attachmentCount                    int
	attachmentPtr                      *domain.Attachment
	questionCount                      int
	questionPtr                        *domain.Question
	refPosCount                        int
	refPosPtr                          *domain.ReferencePosition
	skillCount                         int
	skillPtr                           *domain.SkillReference
	delegationGroup                    *domain.DelegationGroup
	delegationReport                   *domain.DelegationBatchReport
}

func makeTranscriptItemSnap(item domain.Item) transcriptItemSnap {
	s := transcriptItemSnap{
		id:               item.ID,
		turnID:           item.TurnID,
		workID:           item.WorkID,
		replyTo:          item.ReplyTo,
		kind:             item.Kind,
		presentation:     item.Presentation,
		name:             item.Name,
		status:           item.Status,
		phase:            item.Phase,
		cwd:              item.Cwd,
		nonExecutionKind: item.NonExecutionKind,
		userFeedback:     item.UserFeedback,
		text:             item.Text,
		final:            item.Final,
		truncated:        item.Truncated,
		historySpacer:    domain.HistorySpacer(item),
		order:            item.Order,
		activityOrder:    item.ActivityOrder,
		parts:            slices.Clone(item.Parts),
		files:            slices.Clone(item.Files),
		agents:           slices.Clone(item.Agents),
		actions:          slices.Clone(item.CommandActions),
		locations:        slices.Clone(item.Locations),
		searchResults:    slices.Clone(item.SearchResults),
		attachmentCount:  len(item.Attachments),
		attachmentPtr:    unsafe.SliceData(item.Attachments),
		questionCount:    len(item.Questions),
		questionPtr:      unsafe.SliceData(item.Questions),
		refPosCount:      len(item.ReferencePositions),
		refPosPtr:        unsafe.SliceData(item.ReferencePositions),
		skillCount:       len(item.Skills),
		skillPtr:         unsafe.SliceData(item.Skills),
		delegationGroup:  item.DelegationGroup,
		delegationReport: item.DelegationReport,
	}
	if item.ExitCode != nil {
		s.hasExitCode = true
		s.exitCode = *item.ExitCode
	}
	if item.DurationMS != nil {
		s.hasDurationMS = true
		s.durationMS = *item.DurationMS
	}
	if item.SentAt != nil {
		s.hasSentAt = true
		s.sentAt = *item.SentAt
	}
	if item.AutoApprovalReview != nil {
		s.hasAutoReview = true
		s.autoReview = *item.AutoApprovalReview
	}
	if item.McpApp != nil {
		s.hasMcpApp = true
		s.mcpApp = *item.McpApp
	}
	if item.PlanProposal != nil {
		s.hasPlanProposal = true
		s.planProposal = domain.PlanProposal{
			Title:  item.PlanProposal.Title,
			Steps:  slices.Clone(item.PlanProposal.Steps),
			Files:  slices.Clone(item.PlanProposal.Files),
			Status: item.PlanProposal.Status,
		}
	}
	if item.SystemNotice != nil {
		s.hasSystemNotice = true
		s.systemNotice = *item.SystemNotice
		s.systemNotice.BeforeTokens = nil
		s.systemNotice.AfterTokens = nil
		if item.SystemNotice.BeforeTokens != nil {
			s.hasBeforeTokens = true
			s.beforeTokens = *item.SystemNotice.BeforeTokens
		}
		if item.SystemNotice.AfterTokens != nil {
			s.hasAfterTokens = true
			s.afterTokens = *item.SystemNotice.AfterTokens
		}
	}
	return s
}

func transcriptItemMatchesMeta(item domain.Item, s *transcriptItemSnap) bool {
	if item.ID != s.id || item.TurnID != s.turnID || item.WorkID != s.workID || item.ReplyTo != s.replyTo ||
		item.Kind != s.kind || item.Presentation != s.presentation || item.Name != s.name || item.Status != s.status ||
		item.Phase != s.phase || item.Cwd != s.cwd || item.NonExecutionKind != s.nonExecutionKind ||
		item.UserFeedback != s.userFeedback || item.Final != s.final ||
		item.Order != s.order || item.ActivityOrder != s.activityOrder {
		return false
	}
	if (item.ExitCode != nil) != s.hasExitCode || (s.hasExitCode && *item.ExitCode != s.exitCode) {
		return false
	}
	if (item.DurationMS != nil) != s.hasDurationMS || (s.hasDurationMS && *item.DurationMS != s.durationMS) {
		return false
	}
	if (item.SentAt != nil) != s.hasSentAt || (s.hasSentAt && !item.SentAt.Equal(s.sentAt)) {
		return false
	}
	if (item.AutoApprovalReview != nil) != s.hasAutoReview || (s.hasAutoReview && *item.AutoApprovalReview != s.autoReview) {
		return false
	}
	if (item.McpApp != nil) != s.hasMcpApp || (s.hasMcpApp && *item.McpApp != s.mcpApp) {
		return false
	}
	if (item.PlanProposal != nil) != s.hasPlanProposal {
		return false
	}
	if s.hasPlanProposal {
		pp := item.PlanProposal
		if pp.Title != s.planProposal.Title || pp.Status != s.planProposal.Status ||
			!slices.Equal(pp.Steps, s.planProposal.Steps) || !slices.Equal(pp.Files, s.planProposal.Files) {
			return false
		}
	}
	if (item.SystemNotice != nil) != s.hasSystemNotice {
		return false
	}
	if s.hasSystemNotice {
		sn := item.SystemNotice
		if sn.Category != s.systemNotice.Category || sn.Level != s.systemNotice.Level ||
			sn.Title != s.systemNotice.Title || sn.Detail != s.systemNotice.Detail ||
			sn.ActionLabel != s.systemNotice.ActionLabel || sn.ActionURL != s.systemNotice.ActionURL ||
			sn.Trigger != s.systemNotice.Trigger {
			return false
		}
		if (sn.BeforeTokens != nil) != s.hasBeforeTokens || (s.hasBeforeTokens && *sn.BeforeTokens != s.beforeTokens) {
			return false
		}
		if (sn.AfterTokens != nil) != s.hasAfterTokens || (s.hasAfterTokens && *sn.AfterTokens != s.afterTokens) {
			return false
		}
	}
	if item.DelegationGroup != s.delegationGroup || item.DelegationReport != s.delegationReport {
		return false
	}
	if len(item.Attachments) != s.attachmentCount || unsafe.SliceData(item.Attachments) != s.attachmentPtr ||
		len(item.Questions) != s.questionCount || unsafe.SliceData(item.Questions) != s.questionPtr ||
		len(item.ReferencePositions) != s.refPosCount || unsafe.SliceData(item.ReferencePositions) != s.refPosPtr ||
		len(item.Skills) != s.skillCount || unsafe.SliceData(item.Skills) != s.skillPtr {
		return false
	}
	if len(item.Parts) != len(s.parts) || (len(item.Parts) != 0 && !slices.Equal(item.Parts, s.parts)) ||
		len(item.Files) != len(s.files) || (len(item.Files) != 0 && !slices.Equal(item.Files, s.files)) ||
		len(item.Agents) != len(s.agents) || (len(item.Agents) != 0 && !slices.Equal(item.Agents, s.agents)) ||
		len(item.CommandActions) != len(s.actions) || (len(item.CommandActions) != 0 && !slices.Equal(item.CommandActions, s.actions)) ||
		len(item.Locations) != len(s.locations) || (len(item.Locations) != 0 && !slices.Equal(item.Locations, s.locations)) ||
		len(item.SearchResults) != len(s.searchResults) || (len(item.SearchResults) != 0 && !slices.Equal(item.SearchResults, s.searchResults)) {
		return false
	}
	return true
}

func transcriptItemMatches(item domain.Item, s *transcriptItemSnap) bool {
	if item.Text != s.text || item.Truncated != s.truncated {
		return false
	}
	return transcriptItemMatchesMeta(item, s)
}

type transcriptRequestSnap struct {
	id, itemID, workID string
	state              domain.RequestState
	revision           int64
	receipt            []domain.ContentPart
}

func makeTranscriptRequestSnap(r domain.PendingRequest) transcriptRequestSnap {
	return transcriptRequestSnap{
		id:       r.ID,
		itemID:   r.ItemID,
		workID:   r.WorkID,
		state:    r.State,
		revision: r.Revision,
		receipt:  slices.Clone(r.Receipt),
	}
}

func transcriptRequestMatches(r domain.PendingRequest, s *transcriptRequestSnap) bool {
	return r.ID == s.id && r.ItemID == s.itemID && r.WorkID == s.workID &&
		r.State == s.state && r.Revision == s.revision && slices.Equal(r.Receipt, s.receipt)
}

type toolGroupDisclosureSnap struct {
	key   string
	state app.ToolDisclosure
}

type toolGroupRowSpan struct {
	key        string
	headingRow int
	firstChild int
	endChild   int
	statusRow  int
	shown      bool
	opacity    float32
}

type standaloneOpenSnap struct {
	key  string
	open bool
}

type transcriptProjectionStamp struct {
	sessionID         string
	sequence          int64
	detailSeq         int64
	epoch             string
	hasHistory        bool
	historyOlder      bool
	historyNewer      bool
	historyFirst      int64
	historyLast       int64
	historyGroupCount int
	itemCount         int
	turnCount         int
	requestCount      int
	workCount         int
	connected         bool
	reduceMotion      bool
	collapseLatest    bool
	contextRowKeysLen int
	sessionStatus     domain.ExecutionState
	uncertainCount    int
}

type transcriptProjection struct {
	stamp          transcriptProjectionStamp
	items          []transcriptItemSnap
	turnsSlice     []domain.Turn
	requests       []transcriptRequestSnap
	historyGroups  []domain.HistoryToolGroup
	disclosures    []toolGroupDisclosureSnap
	groupSpans     []toolGroupRowSpan
	animatingSpans []int
	standalone     []standaloneOpenSnap
	orderedItems   []domain.Item
	rows           []transcriptRow
	turns          map[string]domain.Turn
	allOpaque      bool

	runningGroup     string
	runningReasoning string
	activityTurn     string
	hasActiveTurn    bool

	baseOutline           []outlineEntry
	mergedOutlineOK       bool
	mergedOutline         []outlineEntry
	historyOutlineSeq     int64
	historyOutlineOlder   bool
	historyOutlinePrompts []domain.HistoryPrompt
}

func (p *transcriptProjection) toolGroupOpacity(groupKey string) float32 {
	if p == nil || len(p.animatingSpans) == 0 {
		return 1
	}
	for _, idx := range p.animatingSpans {
		if p.groupSpans[idx].key == groupKey {
			return p.groupSpans[idx].opacity
		}
	}
	return 1
}

func (p *transcriptProjection) appendReveals(v *View, c *n.Context, state *n.ListState) {
	if p == nil || (p.allOpaque && len(p.animatingSpans) == 0) {
		return
	}
	for _, idx := range p.animatingSpans {
		span := p.groupSpans[idx]
		if span.opacity >= 1 {
			continue
		}
		var maxHeight float32
		var fromEnd bool
		if motion := v.toolMotions[span.key]; motion != nil {
			maxHeight = motion.maxHeight
			if maxHeight <= 0 {
				maxHeight = v.toolRevealBudget(c, state, n.Rect{}, false)
			}
			fromEnd = motion.fromEnd
		}
		if span.endChild > span.firstChild {
			state.Reveals = append(state.Reveals, n.ListReveal{
				First:     span.firstChild + 1,
				End:       span.endChild + 1,
				Progress:  span.opacity,
				MaxHeight: maxHeight,
				FromEnd:   fromEnd,
			})
		}
		if span.statusRow >= 0 {
			if span.key == v.runningGroup {
				state.Reveals = append(state.Reveals, n.ListReveal{
					First:      span.statusRow + 1,
					End:        span.statusRow + 2,
					Progress:   span.opacity,
					LayoutOnly: true,
				})
			} else if len(state.Reveals) > 0 && state.Reveals[len(state.Reveals)-1].End == span.statusRow+1 && !state.Reveals[len(state.Reveals)-1].LayoutOnly {
				state.Reveals[len(state.Reveals)-1].End = span.statusRow + 2
			} else {
				state.Reveals = append(state.Reveals, n.ListReveal{
					First:     span.statusRow + 1,
					End:       span.statusRow + 2,
					Progress:  span.opacity,
					MaxHeight: maxHeight,
					FromEnd:   fromEnd,
				})
			}
		}
	}
}

func (p *transcriptProjection) matchesBase(v *View, detail domain.SessionDetail, stamp transcriptProjectionStamp) bool {
	if p == nil || p.stamp != stamp {
		return false
	}
	if len(detail.Items) != len(p.items) || len(detail.Turns) != len(p.turnsSlice) || len(detail.Requests) != len(p.requests) {
		return false
	}
	if detail.History != nil && !slices.Equal(detail.History.Groups, p.historyGroups) {
		return false
	}
	if !slices.Equal(detail.Turns, p.turnsSlice) {
		return false
	}
	for i := range detail.Requests {
		if !transcriptRequestMatches(detail.Requests[i], &p.requests[i]) {
			return false
		}
	}
	for _, s := range p.standalone {
		if !v.activityCollapsed(s.key) != s.open {
			return false
		}
	}
	for i := len(detail.Items) - 1; i >= 0; i-- {
		if !transcriptItemMatches(detail.Items[i], &p.items[i]) {
			return false
		}
	}
	if p.hasActiveTurn {
		rp := v.runningProgress
		if rp == nil || rp.handoff != nil || rp.session != stamp.sessionID || rp.epoch != stamp.epoch {
			return false
		}
		if v.runningGroup != p.runningGroup || v.runningReasoning != p.runningReasoning || v.activityTurn != p.activityTurn {
			return false
		}
	} else if v.runningGroup != "" || v.runningReasoning != "" || v.activityTurn != "" || v.runningProgress != nil {
		return false
	}
	return true
}

func (p *transcriptProjection) matches(v *View, detail domain.SessionDetail, stamp transcriptProjectionStamp) bool {
	if !p.matchesBase(v, detail, stamp) {
		return false
	}
	for _, g := range p.disclosures {
		if v.Model.ToolDisclosure(g.key) != g.state {
			return false
		}
	}
	return true
}

// tryToolMotionUpdate updates an existing cached projection in-place during
// tool group expand/collapse animations so frames 1..N (and collapse frame 0)
// do not reallocate or rescan the full transcript row list.
func (p *transcriptProjection) tryToolMotionUpdate(v *View, detail domain.SessionDetail, stamp transcriptProjectionStamp) bool {
	if !p.matchesBase(v, detail, stamp) {
		return false
	}
	if len(p.disclosures) != len(p.groupSpans) {
		return false
	}
	matchedMotions := 0
	for i := range p.groupSpans {
		span := &p.groupSpans[i]
		cur := v.Model.ToolDisclosure(span.key)
		motion := v.toolMotions[span.key]
		if motion != nil {
			matchedMotions++
			if !span.shown {
				return false
			}
			// If a collapse motion just completed, fall back to a full rebuild
			// without mutating v.toolMotions so transcriptRows removes the rows.
			duration := motion.duration
			if v.reduceMotion {
				duration = min(duration, 60*time.Millisecond)
			}
			probe := *motion
			probe.duration = duration
			_, active := probe.sample(v.frameTime)
			if !active && cur.Closed() {
				return false
			}
		} else {
			if cur.Closed() && span.shown {
				return false
			}
			if !cur.Closed() && !span.shown {
				return false
			}
		}
	}
	if matchedMotions != len(v.toolMotions) {
		return false
	}

	v.toolsAnimating = false
	p.animatingSpans = p.animatingSpans[:0]
	for i := range p.groupSpans {
		span := &p.groupSpans[i]
		p.disclosures[i].state = v.Model.ToolDisclosure(span.key)
		motion := v.toolMotions[span.key]
		if motion != nil {
			if v.reduceMotion {
				motion.duration = min(motion.duration, 60*time.Millisecond)
			}
			opacity, active := motion.sample(v.frameTime)
			if active {
				v.toolsAnimating = true
				span.opacity = opacity
				p.rows[span.headingRow].toolReveal = opacity
				if span.statusRow >= 0 {
					p.rows[span.statusRow].opacity = opacity
				}
				p.animatingSpans = append(p.animatingSpans, i)
			} else {
				delete(v.toolMotions, span.key)
				span.opacity = 1
				p.rows[span.headingRow].toolReveal = 1
				if span.statusRow >= 0 {
					p.rows[span.statusRow].opacity = 1
				}
			}
		} else if span.shown {
			span.opacity = 1
			p.rows[span.headingRow].toolReveal = 1
			if span.statusRow >= 0 {
				p.rows[span.statusRow].opacity = 1
			}
		}
	}
	p.allOpaque = len(p.animatingSpans) == 0
	return true
}

// tryTailStreamingUpdate performs an O(1) projection update when only the tail
// streaming assistant/reasoning item's non-empty text changed and all other
// structural inputs (turns, requests, disclosures, history window, prior items)
// remain identical.
func (p *transcriptProjection) tryTailStreamingUpdate(v *View, detail domain.SessionDetail, stamp transcriptProjectionStamp) bool {
	if p == nil || len(detail.Items) == 0 || len(detail.Items) != len(p.items) ||
		len(detail.Turns) != len(p.turnsSlice) || len(detail.Requests) != len(p.requests) {
		return false
	}
	baseStamp := p.stamp
	baseStamp.sequence = stamp.sequence
	baseStamp.detailSeq = stamp.detailSeq
	if baseStamp != stamp {
		return false
	}
	lastIdx := len(detail.Items) - 1
	last := detail.Items[lastIdx]
	prev := &p.items[lastIdx]
	// Only fast-path non-final main-transcript streaming prose/reasoning that was
	// already visible (non-spacer) and remains visible, so spacer/tool-group
	// collapse transitions always take the full projection path.
	if last.Final || prev.final || last.WorkID != "" ||
		(last.Kind != "assistant" && last.Kind != "reasoning") ||
		prev.historySpacer || domain.HistorySpacer(last) ||
		strings.TrimSpace(prev.text) == "" || strings.TrimSpace(last.Text) == "" {
		return false
	}
	if !transcriptItemMatchesMeta(last, prev) {
		return false
	}
	if detail.History != nil && !slices.Equal(detail.History.Groups, p.historyGroups) {
		return false
	}
	if !slices.Equal(detail.Turns, p.turnsSlice) {
		return false
	}
	for i := range detail.Requests {
		if !transcriptRequestMatches(detail.Requests[i], &p.requests[i]) {
			return false
		}
	}
	for _, g := range p.disclosures {
		if v.Model.ToolDisclosure(g.key) != g.state {
			return false
		}
	}
	for _, s := range p.standalone {
		if !v.activityCollapsed(s.key) != s.open {
			return false
		}
	}
	if p.hasActiveTurn {
		rp := v.runningProgress
		if rp == nil || rp.handoff != nil || rp.session != stamp.sessionID || rp.epoch != stamp.epoch {
			return false
		}
		if v.runningGroup != p.runningGroup || v.runningReasoning != p.runningReasoning || v.activityTurn != p.activityTurn {
			return false
		}
	} else if v.runningGroup != "" || v.runningReasoning != "" || v.activityTurn != "" || v.runningProgress != nil {
		return false
	}
	// Verify preceding items are untouched (fast reverse check).
	for i := lastIdx - 1; i >= 0; i-- {
		if !transcriptItemMatches(detail.Items[i], &p.items[i]) {
			return false
		}
	}
	// Find matching row near the tail of p.rows.
	rowIdx := -1
	for i := len(p.rows) - 1; i >= 0 && i >= len(p.rows)-4; i-- {
		if p.rows[i].item.ID == last.ID && p.rows[i].footer == "" && len(p.rows[i].group) == 0 {
			rowIdx = i
			break
		}
	}
	if rowIdx < 0 || len(p.orderedItems) == 0 || p.orderedItems[len(p.orderedItems)-1].ID != last.ID {
		return false
	}
	p.stamp = stamp
	p.items[lastIdx].text = last.Text
	p.items[lastIdx].truncated = last.Truncated
	p.orderedItems[len(p.orderedItems)-1] = last
	p.rows[rowIdx].item = last
	if last.Kind == "assistant" {
		p.baseOutline = nil
		p.mergedOutlineOK = false
		p.mergedOutline = nil
	}
	return true
}

func (p *transcriptProjection) outlineEntriesFor(index domain.HistoryOutline, hasIndex bool) []outlineEntry {
	if !hasIndex {
		if p.baseOutline == nil {
			p.baseOutline = outlineEntries(p.rows)
		}
		return p.baseOutline
	}
	if p.mergedOutlineOK && p.historyOutlineSeq == index.Sequence && p.historyOutlineOlder == index.Older &&
		slices.Equal(p.historyOutlinePrompts, index.Prompts) {
		return p.mergedOutline
	}
	if p.baseOutline == nil {
		p.baseOutline = outlineEntries(p.rows)
	}
	entries := mergeHistoryOutline(p.baseOutline, p.rows, index)
	p.mergedOutline = entries
	p.mergedOutlineOK = true
	p.historyOutlineSeq = index.Sequence
	p.historyOutlineOlder = index.Older
	p.historyOutlinePrompts = slices.Clone(index.Prompts)
	return entries
}

func (v *View) hasQueuedSendPreview() bool {
	for _, source := range v.queueSources {
		if source.preview != nil {
			return true
		}
	}
	return false
}

func (v *View) canCacheTranscriptProjectionForToolMotion(reopening bool, heldSteer *domain.Item) bool {
	m := v.Model
	if reopening || heldSteer != nil || v.historyBaseline || v.homeSend != nil || v.historyExit != nil ||
		len(v.sessionStops) != 0 || v.toolStopTransition() != nil || v.steerFooterTransition() != nil ||
		v.contextAction() != nil || v.hasQueuedSendPreview() {
		return false
	}
	if a := v.toolArrivals; a == nil || a.session != m.SessionID || a.epoch != m.ConnectionEpoch ||
		len(a.motions) != 0 || len(a.morphs) != 0 || len(a.keepStatus) != 0 || len(a.footerHandoffs) != 0 || a.heldSteerTurn != "" || a.startingStatusKey != "" {
		return false
	}
	if rp := v.runningProgress; rp != nil && rp.handoff != nil {
		return false
	}
	return true
}

func (v *View) canCacheTranscriptProjection(reopening bool, heldSteer *domain.Item) bool {
	return len(v.toolMotions) == 0 && v.canCacheTranscriptProjectionForToolMotion(reopening, heldSteer)
}

func (v *View) makeTranscriptProjectionStamp(detail domain.SessionDetail) transcriptProjectionStamp {
	m := v.Model
	stamp := transcriptProjectionStamp{
		sessionID:         m.SessionID,
		sequence:          m.Sequence,
		detailSeq:         detail.Sequence,
		epoch:             m.ConnectionEpoch,
		itemCount:         len(detail.Items),
		turnCount:         len(detail.Turns),
		requestCount:      len(detail.Requests),
		workCount:         len(detail.Works),
		connected:         m.Connected,
		reduceMotion:      v.reduceMotion,
		collapseLatest:    m.Preferences.CollapseLatestTools,
		contextRowKeysLen: len(v.contextRowKeys),
		sessionStatus:     detail.Session.Status,
		uncertainCount:    len(m.UncertainSubmissions),
	}
	if detail.History != nil {
		stamp.hasHistory = true
		stamp.historyOlder = detail.History.Older
		stamp.historyNewer = detail.History.Newer
		stamp.historyFirst = detail.History.First
		stamp.historyLast = detail.History.Last
		stamp.historyGroupCount = len(detail.History.Groups)
	}
	return stamp
}

func (v *View) buildTranscriptProjection(c *n.Context, detail domain.SessionDetail, reopening bool, heldSteer *domain.Item) ([]domain.Item, []transcriptRow, map[string]domain.Turn, *transcriptProjection) {
	canCacheForMotion := v.canCacheTranscriptProjectionForToolMotion(reopening, heldSteer)
	stamp := v.makeTranscriptProjectionStamp(detail)
	if canCacheForMotion && v.transcriptCache != nil {
		p := v.transcriptCache
		if len(v.toolMotions) == 0 && len(p.animatingSpans) == 0 {
			if p.matches(v, detail, stamp) || p.tryTailStreamingUpdate(v, detail, stamp) {
				v.toolsAnimating = false
				return p.orderedItems, p.rows, p.turns, p
			}
		} else if p.tryToolMotionUpdate(v, detail, stamp) {
			return p.orderedItems, p.rows, p.turns, p
		}
	}

	rawItems := detail.Items
	orderedItems := withOrderedGoalContinuationItems(rawItems)
	detail.Items = orderedItems
	rows := v.transcriptRows(orderedItems)
	rows = v.contextRows(rows)
	v.syncRunningGroup(c, rows, detail)
	rows = slices.DeleteFunc(rows, func(row transcriptRow) bool {
		return row.toolStatus && row.toolParent != v.runningGroup && v.toolMotions[row.toolParent] == nil && v.outgoingSteerTool(row.toolParent) == nil
	})
	turns := make(map[string]domain.Turn, len(detail.Turns))
	hasActiveTurn := false
	for _, turn := range detail.Turns {
		turns[turn.ID] = turn
		if turn.Status.Active() {
			hasActiveTurn = true
		}
	}
	if heldSteer != nil {
		// Project the worker's cutoff without mounting its message or the next
		// running footer in the same frame as the old footer's transition.
		rows = append(rows, transcriptRow{item: *heldSteer, end: len(orderedItems)})
	}
	rows = withTurnFooters(rows, turns)
	rows = withUnlinkedActiveTurnFooter(rows, detail)
	if heldSteer != nil {
		rows = slices.DeleteFunc(rows, func(row transcriptRow) bool {
			return row.item.ID == heldSteer.ID || row.footer == heldSteer.TurnID && row.replyBefore == nil
		})
	}
	for i := range rows {
		if rows[i].footer != "" {
			if motion := v.toolArrivals.motions[rows[i].key]; motion != nil && !v.reduceMotion {
				rows[i].opacity, _ = motion.sample(v.frameTime)
			}
		}
	}
	rows = v.historyBridgeRows(rows)
	rows = v.historyRunningRows(rows)
	rows = v.homeSendRows(rows)
	rows = v.queuedSendStatusRows(rows)
	rows = v.startingSessionStatusRows(rows, detail, turns)
	rows = withToolUserGaps(rows)

	if v.canCacheTranscriptProjectionForToolMotion(reopening, heldSteer) && (!v.toolsAnimating || len(v.toolMotions) > 0) {
		// Recompute stamp after contextRows/transcriptRows in case contextRowKeys changed.
		postStamp := v.makeTranscriptProjectionStamp(domain.SessionDetail{
			Session:  detail.Session,
			Sequence: detail.Sequence,
			History:  detail.History,
			Items:    rawItems,
			Turns:    detail.Turns,
			Requests: detail.Requests,
			Works:    detail.Works,
		})
		var disclosures []toolGroupDisclosureSnap
		var groupSpans []toolGroupRowSpan
		var animatingSpans []int
		var standalone []standaloneOpenSnap
		allOpaque := true
		nonToolOpaque := true
		for i := 0; i < len(rows); i++ {
			row := rows[i]
			if row.restarting {
				nonToolOpaque = false
				break
			}
			if row.toolTitle {
				if row.opacity < 1 {
					nonToolOpaque = false
					break
				}
				disclosures = append(disclosures, toolGroupDisclosureSnap{
					key:   row.group,
					state: v.Model.ToolDisclosure(row.group),
				})
				firstChild := i + 1
				endChild := firstChild
				for endChild < len(rows) && rows[endChild].toolParent == row.group && !rows[endChild].toolStatus {
					endChild++
				}
				statusRow := -1
				if endChild < len(rows) && rows[endChild].toolStatus && rows[endChild].toolParent == row.group {
					statusRow = endChild
				}
				shown := endChild > firstChild || statusRow >= 0 || !v.Model.ToolDisclosure(row.group).Closed()
				opacity := float32(1)
				if v.toolMotions[row.group] != nil {
					opacity = row.toolReveal
					animatingSpans = append(animatingSpans, len(groupSpans))
					if opacity < 1 {
						allOpaque = false
					}
				}
				groupSpans = append(groupSpans, toolGroupRowSpan{
					key:        row.group,
					headingRow: i,
					firstChild: firstChild,
					endChild:   endChild,
					statusRow:  statusRow,
					shown:      shown,
					opacity:    opacity,
				})
				if statusRow >= 0 {
					i = statusRow
				} else {
					i = endChild - 1
				}
				continue
			}
			if row.opacity < 1 {
				nonToolOpaque = false
				break
			}
			if row.toolParent == "" && domain.ReasoningSummary(row.item) {
				actKey := "activity:" + v.Model.SessionID + "/" + row.item.ID
				standalone = append(standalone, standaloneOpenSnap{
					key:  actKey,
					open: !v.activityCollapsed(actKey),
				})
			}
		}
		if nonToolOpaque {
			prev := v.transcriptCache
			var itemSnaps []transcriptItemSnap
			if prev != nil && len(prev.items) == len(rawItems) {
				same := true
				for i := len(rawItems) - 1; i >= 0; i-- {
					if !transcriptItemMatches(rawItems[i], &prev.items[i]) {
						same = false
						break
					}
				}
				if same {
					itemSnaps = prev.items
				}
			}
			if itemSnaps == nil {
				itemSnaps = make([]transcriptItemSnap, len(rawItems))
				for i, item := range rawItems {
					itemSnaps[i] = makeTranscriptItemSnap(item)
				}
			}
			var reqSnaps []transcriptRequestSnap
			if prev != nil && len(prev.requests) == len(detail.Requests) {
				same := true
				for i := range detail.Requests {
					if !transcriptRequestMatches(detail.Requests[i], &prev.requests[i]) {
						same = false
						break
					}
				}
				if same {
					reqSnaps = prev.requests
				}
			}
			if reqSnaps == nil {
				reqSnaps = make([]transcriptRequestSnap, len(detail.Requests))
				for i, r := range detail.Requests {
					reqSnaps[i] = makeTranscriptRequestSnap(r)
				}
			}
			var turnsSlice []domain.Turn
			if prev != nil && slices.Equal(detail.Turns, prev.turnsSlice) {
				turnsSlice = prev.turnsSlice
			} else {
				turnsSlice = slices.Clone(detail.Turns)
			}
			var historyGroups []domain.HistoryToolGroup
			if detail.History != nil {
				if prev != nil && slices.Equal(detail.History.Groups, prev.historyGroups) {
					historyGroups = prev.historyGroups
				} else {
					historyGroups = slices.Clone(detail.History.Groups)
				}
			}
			p := &transcriptProjection{
				stamp:            postStamp,
				items:            itemSnaps,
				turnsSlice:       turnsSlice,
				requests:         reqSnaps,
				historyGroups:    historyGroups,
				disclosures:      disclosures,
				groupSpans:       groupSpans,
				animatingSpans:   animatingSpans,
				standalone:       standalone,
				orderedItems:     orderedItems,
				rows:             rows,
				turns:            turns,
				allOpaque:        allOpaque,
				runningGroup:     v.runningGroup,
				runningReasoning: v.runningReasoning,
				activityTurn:     v.activityTurn,
				hasActiveTurn:    hasActiveTurn,
			}
			v.transcriptCache = p
			return orderedItems, rows, turns, p
		}
	}
	v.transcriptCache = nil
	return orderedItems, rows, turns, nil
}
