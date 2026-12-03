package ui

import (
	"slices"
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
	id, turnID, workID, replyTo      string
	kind, presentation, name, status string
	text                             string
	final, truncated                 bool
	order, activityOrder             int64
	hasExitCode                      bool
	exitCode                         int
	hasSentAt                        bool
	sentAt                           time.Time
	parts                            []domain.ContentPart
	files                            []domain.FileChange
	agents                           []domain.AgentActivity
	actions                          []domain.CommandAction
	attachmentCount                  int
	attachmentPtr                    *domain.Attachment
	questionCount                    int
	questionPtr                      *domain.Question
	refPosCount                      int
	refPosPtr                        *domain.ReferencePosition
	skillCount                       int
	skillPtr                         *domain.SkillReference
}

func makeTranscriptItemSnap(item domain.Item) transcriptItemSnap {
	s := transcriptItemSnap{
		id:              item.ID,
		turnID:          item.TurnID,
		workID:          item.WorkID,
		replyTo:         item.ReplyTo,
		kind:            item.Kind,
		presentation:    item.Presentation,
		name:            item.Name,
		status:          item.Status,
		text:            item.Text,
		final:           item.Final,
		truncated:       item.Truncated,
		order:           item.Order,
		activityOrder:   item.ActivityOrder,
		parts:           slices.Clone(item.Parts),
		files:           slices.Clone(item.Files),
		agents:          slices.Clone(item.Agents),
		actions:         slices.Clone(item.CommandActions),
		attachmentCount: len(item.Attachments),
		attachmentPtr:   unsafe.SliceData(item.Attachments),
		questionCount:   len(item.Questions),
		questionPtr:     unsafe.SliceData(item.Questions),
		refPosCount:     len(item.ReferencePositions),
		refPosPtr:       unsafe.SliceData(item.ReferencePositions),
		skillCount:      len(item.Skills),
		skillPtr:        unsafe.SliceData(item.Skills),
	}
	if item.ExitCode != nil {
		s.hasExitCode = true
		s.exitCode = *item.ExitCode
	}
	if item.SentAt != nil {
		s.hasSentAt = true
		s.sentAt = *item.SentAt
	}
	return s
}

func transcriptItemMatches(item domain.Item, s *transcriptItemSnap) bool {
	if item.ID != s.id || item.TurnID != s.turnID || item.WorkID != s.workID || item.ReplyTo != s.replyTo ||
		item.Kind != s.kind || item.Presentation != s.presentation || item.Name != s.name || item.Status != s.status ||
		item.Text != s.text || item.Final != s.final || item.Truncated != s.truncated ||
		item.Order != s.order || item.ActivityOrder != s.activityOrder {
		return false
	}
	if (item.ExitCode != nil) != s.hasExitCode || (s.hasExitCode && *item.ExitCode != s.exitCode) {
		return false
	}
	if (item.SentAt != nil) != s.hasSentAt || (s.hasSentAt && !item.SentAt.Equal(s.sentAt)) {
		return false
	}
	if len(item.Attachments) != s.attachmentCount || unsafe.SliceData(item.Attachments) != s.attachmentPtr ||
		len(item.Questions) != s.questionCount || unsafe.SliceData(item.Questions) != s.questionPtr ||
		len(item.ReferencePositions) != s.refPosCount || unsafe.SliceData(item.ReferencePositions) != s.refPosPtr ||
		len(item.Skills) != s.skillCount || unsafe.SliceData(item.Skills) != s.skillPtr {
		return false
	}
	return slices.Equal(item.Parts, s.parts) &&
		slices.Equal(item.Files, s.files) &&
		slices.Equal(item.Agents, s.agents) &&
		slices.Equal(item.CommandActions, s.actions)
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
	stamp         transcriptProjectionStamp
	items         []transcriptItemSnap
	turnsSlice    []domain.Turn
	requests      []transcriptRequestSnap
	historyGroups []domain.HistoryToolGroup
	disclosures   []toolGroupDisclosureSnap
	standalone    []standaloneOpenSnap
	orderedItems  []domain.Item
	rows          []transcriptRow
	turns         map[string]domain.Turn
	allOpaque     bool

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

func (p *transcriptProjection) matches(v *View, detail domain.SessionDetail, stamp transcriptProjectionStamp) bool {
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
	for i := range detail.Items {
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

func (v *View) canCacheTranscriptProjection(reopening bool, heldSteer *domain.Item) bool {
	m := v.Model
	if reopening || heldSteer != nil || v.historyBaseline || v.homeSend != nil || v.historyExit != nil ||
		len(v.sessionStops) != 0 || v.toolStopTransition() != nil || v.steerFooterTransition() != nil ||
		v.contextAction() != nil || len(v.toolMotions) != 0 || v.hasQueuedSendPreview() {
		return false
	}
	if s := v.findState(); s.mode != findClosed && s.target.id != "" && s.placement == findNeedsReveal {
		return false
	}
	if a := v.toolArrivals; a == nil || a.session != m.SessionID || a.epoch != m.ConnectionEpoch ||
		len(a.motions) != 0 || len(a.morphs) != 0 || len(a.keepStatus) != 0 || a.heldSteerTurn != "" || a.startingStatusKey != "" {
		return false
	}
	if rp := v.runningProgress; rp != nil && rp.handoff != nil {
		return false
	}
	return true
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
	canCache := v.canCacheTranscriptProjection(reopening, heldSteer)
	stamp := v.makeTranscriptProjectionStamp(detail)
	if canCache && v.transcriptCache.matches(v, detail, stamp) {
		v.toolsAnimating = false
		p := v.transcriptCache
		return p.orderedItems, p.rows, p.turns, p
	}

	rawItems := detail.Items
	orderedItems := withOrderedGoalContinuationItems(rawItems)
	detail.Items = orderedItems
	rows := v.transcriptRows(orderedItems)
	rows = v.revealFindTarget(rows, reopening)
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

	if !v.toolsAnimating && v.canCacheTranscriptProjection(reopening, heldSteer) {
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
		itemSnaps := make([]transcriptItemSnap, len(rawItems))
		for i, item := range rawItems {
			itemSnaps[i] = makeTranscriptItemSnap(item)
		}
		reqSnaps := make([]transcriptRequestSnap, len(detail.Requests))
		for i, r := range detail.Requests {
			reqSnaps[i] = makeTranscriptRequestSnap(r)
		}
		var disclosures []toolGroupDisclosureSnap
		var standalone []standaloneOpenSnap
		allOpaque := true
		for _, row := range rows {
			if row.opacity < 1 || row.restarting {
				allOpaque = false
			}
			if row.toolTitle {
				disclosures = append(disclosures, toolGroupDisclosureSnap{
					key:   row.group,
					state: v.Model.ToolDisclosure(row.group),
				})
			} else if row.toolParent == "" && domain.ReasoningSummary(row.item) {
				actKey := "activity:" + v.Model.SessionID + "/" + row.item.ID
				standalone = append(standalone, standaloneOpenSnap{
					key:  actKey,
					open: !v.activityCollapsed(actKey),
				})
			}
		}
		var historyGroups []domain.HistoryToolGroup
		if detail.History != nil {
			historyGroups = slices.Clone(detail.History.Groups)
		}
		p := &transcriptProjection{
			stamp:            postStamp,
			items:            itemSnaps,
			turnsSlice:       slices.Clone(detail.Turns),
			requests:         reqSnaps,
			historyGroups:    historyGroups,
			disclosures:      disclosures,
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
	v.transcriptCache = nil
	return orderedItems, rows, turns, nil
}
