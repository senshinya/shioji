package conversationui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
)

// ProcessHeader exists only in the list projection. The owning turn, receipts,
// clipboard, tool arguments and history cursors always come from the worker.
const ProcessHeader = "process-header"
const ProcessDuration = 180 * time.Millisecond

type processBlock struct {
	open, manual, ended, deferred, shown bool
	hidden                               bool
	arrivedAt                            time.Time
	summary                              *processSummary
}

type processExit struct {
	turn    string
	summary *processSummary
	start   time.Time
}

type processTransition struct {
	key                 string
	start               time.Time
	from, to            float32
	fromEnd, holdAnswer bool
	first, end          int
	height              float32
	progress            *n.Signal[float32]
	receipt             string
	flight              *processFlight
}

// ProcessState belongs to one virtual list. Only the active transition
// references its mounted rows. One range owns height animation at a time.
type ProcessState struct {
	mode           app.ProcessMode
	blocks         map[string]processBlock
	answered       map[string]bool
	outstanding    map[string]bool
	summaries      map[string]bool
	motion         *processTransition
	Live           string // turn whose collapsed heading owns the indicator
	OfflineSummary string // collapsed heading that would own progress if connected
	LiveHeader     string // latest active heading, including while expanded
	LatestHeader   string // process at the transcript end, regardless of execution state
	LiveAnswer     bool
	exit           *processExit
	completion     ReplyHandoff
	paintedHeader  string
	paintedWidth   float32
	expandedY      float32
	expandedPrefix string
	expandedOwner  string
}

// StreamingAnswer identifies the prose below a collapsed live heading.
// History and expanded processes retain their ordinary row entrances.
func (p *ProcessState) StreamingAnswer(item *domain.Item) bool {
	return p.LiveAnswer && p.Live != "" && answerProse(item, p.Live)
}

func (p *ProcessState) Animating() bool { return p.motion != nil }

// Mode reports the effective mode of the last projection, including temporary
// full-history views such as conversation search.
func (p *ProcessState) Mode() app.ProcessMode { return p.mode }

func (p *ProcessState) Deferred() bool {
	for _, b := range p.blocks {
		if b.deferred {
			return true
		}
	}
	return false
}

func (p *ProcessState) HasSummary(turn string) bool {
	return p.summaries[turn]
}

func (m *processTransition) elapsed(now time.Time) float32 {
	return max(0, min(1, float32(now.Sub(m.start))/float32(ProcessDuration)))
}

func (m *processTransition) position(u float32) float32 {
	return m.from + (m.to-m.from)*n.EaseOut(u)
}

func (m *processTransition) sample(now time.Time) (float32, bool) {
	u := m.elapsed(now)
	return m.position(u), u < 1
}

func (m *processTransition) clock() func() float32 {
	if m.progress == nil {
		m.progress = n.NewSignal(m.elapsed(n.Current().Now()))
	}
	return m.progress.Get
}

// The live footer yields to the heading at the start of a manual close.
// Its remaining space and the disclosure share the list reveal's clock.
func (p *ProcessState) LiveCloseProgress() func() float32 {
	if m := p.motion; m != nil && m.key == p.LiveHeader && m.to == 0 && m.receipt == "" && p.blocks[m.key].manual {
		return m.clock()
	}
	return nil
}

// A manual disclosure lifts one live line out of the clipped body. The
// expanded row still participates in layout and supplies its true destination.
type processFlight struct {
	originY, headerY float32
	destination      func() float32
	header, edge     n.Element
	prefix           *n.Signal[string]
}

// RevealingBody identifies the single range whose disclosure owns the
// child rows. Completed turns have no live indicator flight.
func (p *ProcessState) RevealingBody(key string) bool {
	return p.motion != nil && p.motion.key == key && p.motion.receipt == ""
}

func (p *ProcessState) Flying(key string) bool {
	return p.motion != nil && p.motion.flight != nil && p.motion.key == key && p.LiveHeader == key
}

// Keep the two ends of a manual disclosure measurable, even when a
// long reveal would normally recycle the clipped destination.
func (p *ProcessState) IndicatorRows() []int {
	m := p.motion
	if m == nil || m.flight == nil || m.first >= m.end {
		return nil
	}
	return []int{m.first - 1, m.end - 1, m.end}
}

// Bind only the two layout anchors for this disclosure. The row after
// the reveal stays laid out while the destination is clipped to zero.
func (p *ProcessState) TrackRow(index int, row n.ListRow) {
	m := p.motion
	if m == nil || m.flight == nil {
		return
	}
	switch index {
	case m.first - 1:
		m.flight.header = row.Element()
		m.flight.header.Style(s.ZIndex(1))
	case m.end:
		m.flight.edge = row.Element()
	}
}

func (p *ProcessState) RetiringIndicator(key string) bool {
	return key != "" && key == p.expandedOwner && p.Flying(p.LiveHeader) && p.motion.to == 0
}

// AnchorProcessToggle returns whether to animate from the transcript end.
// A long process may require scrolling up to reach its heading. On collapse,
// keep that heading in place only until the actual end comes into view.
func AnchorProcessToggle[T any](list *n.ListElement[T, string], item domain.Item, latest string, row int, headerY float32) bool {
	if list == nil {
		return item.ID == latest
	}
	if item.ID == latest && list.FollowingEnd() {
		return true
	}
	y := headerY - list.Bounds().Y
	if item.ID == latest && item.Status == "open" {
		list.KeepRowUntilEnd(row, y)
	} else {
		list.KeepDisclosure(item.ID, row, y, item.Status != "open", ProcessDuration)
	}
	return false
}

func (p *ProcessState) ToggleHeader(key string, now time.Time, reduced, fromEnd bool, headerY float32) {
	p.Toggle(key, now, reduced, fromEnd)
	if m := p.motion; m != nil && key == p.LiveHeader {
		if m.to == 1 && m.from == 0 {
			p.expandedY, p.expandedOwner, p.expandedPrefix = headerY, "", ""
		}
		m.flight = &processFlight{originY: p.expandedY, headerY: headerY, prefix: n.NewSignal(p.expandedPrefix)}
	}
}

func (p *ProcessState) Toggle(key string, now time.Time, reduced, fromEnd bool) {
	b, ok := p.blocks[key]
	if !ok {
		return
	}
	from, to := float32(0), float32(1)
	if b.open {
		from, to = 1, 0
	}
	if m := p.motion; m != nil && m.key == key {
		if m.flight != nil && m.progress != nil {
			// A click can land between frames. Reverse from the displacement
			// actually on screen, not the next unpainted sample.
			from = m.position(m.progress.Peek())
		} else {
			from, _ = m.sample(now)
		}
	}
	b.manual, b.open, b.deferred = true, !b.open, false
	p.blocks[key] = b
	p.motion = nil
	if !reduced && from != to {
		p.motion = &processTransition{key: key, start: now, from: from, to: to, fromEnd: fromEnd}
	}
}

// Bind uses indices in the final virtual list, after nested tools and history
// controls have taken their slots. Offscreen rows never need a measurement.
func (p *ProcessState) Bind(total int, keyAt func(int) string, inBody func(int) bool, height float32) {
	m := p.motion
	if m == nil {
		return
	}
	for i := total - 1; i >= 0; i-- {
		if keyAt(i) != m.key {
			continue
		}
		m.first = i + 1
		m.end = m.first
		for m.end < total && inBody(m.end) {
			m.end++
		}
		m.height = max(1, height)
		return
	}
	m.first, m.end = 0, 0
}

// Resolve overlapping child animations at their natural size. ListReveal
// requires disjoint ranges. Never multiply two heights for the same body.
func (p *ProcessState) Reveal(base []n.ListReveal, now time.Time) []n.ListReveal {
	m := p.motion
	if m == nil || m.first >= m.end {
		return base
	}
	progress, _ := m.sample(now)
	r := n.ListReveal{First: m.first, End: m.end, Progress: progress, MaxHeight: m.height, FromEnd: m.fromEnd}
	out := make([]n.ListReveal, 0, len(base)+1)
	for _, child := range base {
		if child.End <= r.First || child.First >= r.End {
			out = append(out, child)
		}
	}
	pos := 0
	for pos < len(out) && out[pos].First < r.First {
		pos++
	}
	return slices.Insert(out, pos, r)
}

func (p *ProcessState) Advance(now time.Time) bool {
	if p.motion == nil {
		return false
	}
	progress := p.motion.elapsed(now)
	if p.motion.progress != nil {
		p.motion.progress.Set(progress)
	}
	if progress < 1 {
		return true
	}
	p.motion = nil
	return false
}

func acceptedInput(it *domain.Item) bool {
	return it.Kind == "user" && it.WorkID == "" && (it.Status == "sent" || it.Status == "")
}

// A question can use the same phase as prose. Keep the card actionable until
// every answer is accepted, including while an answer is flying to its bubble.
func (p *ProcessState) InProcess(item *domain.Item) bool {
	if item.WorkID != "" && item.Kind != "request" && item.Kind != "request_result" {
		return false
	}
	if item.TurnID == "" && !processNotice(item) && !domain.ContextCompaction(*item) {
		return false
	}
	// The switch precedes the new input but shares its turn ID.
	if item.SystemNotice != nil && item.SystemNotice.Category == "harness_switch" {
		return false
	}
	switch item.Kind {
	case "user", "command", ProcessHeader:
		return false
	case "request":
		if item.AutoApprovalReview == nil {
			return item.Status == string(domain.RequestAnswered) || item.Status == string(domain.RequestResolved) || item.Status == string(domain.RequestInvalidated)
		}
	}
	if item.PlanProposal != nil {
		return item.PlanProposal.Status != "" && item.PlanProposal.Status != "pending"
	}
	if len(item.Questions) > 0 {
		for _, q := range item.Questions {
			if !p.answered[q.ID] {
				return false
			}
		}
		return true
	}
	return !answerProse(item, item.TurnID)
}

func answerProse(item *domain.Item, turn string) bool {
	if item.Kind != "assistant" || item.TurnID != turn || item.WorkID != "" || len(item.Questions) > 0 {
		return false
	}
	if item.PlanProposal != nil || item.McpApp != nil || item.SystemNotice != nil || item.AutoApprovalReview != nil ||
		item.DelegationReport != nil || item.DelegationGroup != nil || len(item.Agents) > 0 {
		return false
	}
	return (item.Phase == "final_answer" || item.Phase == "") && !domain.HistorySpacer(*item)
}

// Keep late records with their own process. For unphased transcripts, prose
// stays inside the process while its turn is active; once the turn settles,
// only the last prose reply in a segment is the answer. Never reorder across
// an outstanding interaction, user message or turn boundary.
func (p *ProcessState) processOrder(items []domain.Item, turns map[string]domain.Turn) ([]domain.Item, map[string]bool) {
	var out []domain.Item
	var provisional map[string]bool
	cursor := 0
	for i := 0; i < len(items); {
		if !answerProse(&items[i], items[i].TurnID) {
			i++
			continue
		}
		start, turn := i, items[i].TurnID
		active := turns[turn].Status.Active()
		last, explicit := -1, false
		for i < len(items) && items[i].TurnID == turn {
			if answerProse(&items[i], turn) {
				if items[i].Phase == "final_answer" {
					explicit = true
				} else if !active {
					last = i
				}
			} else if !p.InProcess(&items[i]) {
				break
			} else if last >= 0 && (items[i].Kind == "tool" || domain.ReasoningSummary(items[i]) || items[i].Phase == "commentary") {
				// Older runtimes don't label prose. Once execution resumes,
				// the preceding text is commentary. A delayed result from
				// a tool started before the reply doesn't invalidate it.
				if items[i].ActivityOrder == 0 || items[last].ActivityOrder == 0 || items[i].ActivityOrder > items[last].ActivityOrder {
					last = -1
				}
			}
			i++
		}
		if i == start+1 && (!active || items[start].Phase == "final_answer") {
			continue
		}
		if out == nil {
			out = make([]domain.Item, 0, len(items))
		}
		out = append(out, items[cursor:start]...)
		for j := start; j < i; j++ {
			item := items[j]
			if answerProse(&item, turn) {
				if item.Phase == "final_answer" || (!explicit && j == last) {
					continue
				}
				if active && item.Phase == "" && item.ID != "" {
					if provisional == nil {
						provisional = make(map[string]bool)
					}
					provisional[item.ID] = true
				}
				item.Phase = "commentary"
			}
			out = append(out, item)
		}
		if explicit {
			for j := start; j < i; j++ {
				if items[j].Phase == "final_answer" && answerProse(&items[j], turn) {
					out = append(out, items[j])
				}
			}
		} else if last >= 0 {
			out = append(out, items[last])
		}
		cursor = i
	}
	if out == nil {
		return items, provisional
	}
	return append(out, items[cursor:]...), provisional
}

// Each category owns its roll and reveal timestamps outside the mounted row.
// New tool types must not restart the motion of existing counts.
type processStat struct {
	count    IndicatorCount
	appeared time.Time
}

const processStatSeparator = "  "

var processStatUnits = [...]string{"条命令", "次查阅", "次编辑", "次工具调用"}

type processSummary struct {
	name              string
	groups            [len(processStatUnits)]processStat
	visibilityChanged time.Time
	settleAt          time.Time
}

func (b *processBlock) observeStats(items []domain.Item, now time.Time) string {
	var commands, reads, edits, other int
	for i := range items {
		it := &items[i]
		if it.Kind != "tool" || it.NonExecutionKind != "" {
			continue
		}
		switch it.Presentation {
		case "command", "":
			commands++
		case "file-read", "search", "list-files":
			reads++
		case "file-edit", "files":
			edits++
		default:
			other++
		}
	}
	if b.summary == nil {
		if commands+reads+edits+other == 0 {
			return ""
		}
		b.summary = &processSummary{}
	}
	summary := b.summary
	if now.IsZero() {
		summary.settleAt = time.Time{}
	}
	var parts []string
	for i, total := range [...]int{commands, reads, edits, other} {
		group := &summary.groups[i]
		label := ""
		if total > 0 {
			label = fmt.Sprintf("%d %s", total, processStatUnits[i])
			parts = append(parts, label)
		}
		if now.IsZero() {
			*group = processStat{count: IndicatorCount{current: label}}
		} else if group.count.current != label {
			duration := IndicatorHandoffDuration
			if group.count.current == "" {
				group.appeared = now
			} else if label != "" {
				duration = indicatorRollDuration
			}
			if end := now.Add(duration); end.After(summary.settleAt) {
				summary.settleAt = end
			}
			group.count.Observe(label, now)
		}
	}
	if now.IsZero() || (summary.name == "") != (len(parts) == 0) {
		summary.visibilityChanged = now
	}
	summary.name = strings.Join(parts, processStatSeparator)
	return summary.name
}

func processDuration(turn domain.Turn, start, end *time.Time, first, last bool) string {
	var ms int64
	switch {
	case first && last && turn.DurationMS != nil:
		ms = *turn.DurationMS
	case start != nil && end != nil && !end.Before(*start):
		ms = end.Sub(*start).Milliseconds()
	default:
		return "查看过程"
	}
	if ms < 0 {
		return "查看过程"
	}
	if ms < 1000 {
		return "用时不足 1 秒"
	}
	if ms < 60000 {
		return fmt.Sprintf("用时 %d 秒", ms/1000)
	}
	return fmt.Sprintf("用时 %d 分 %d 秒", ms/60000, ms/1000%60)
}

// A command may settle before its journal activity arrives. Keep a single
// process identity across the fallback and the worker's authoritative row.
func CompactionProcessID(action *domain.ContextAction) string {
	return "process:context-compaction:" + action.OperationID
}

func CompactionResultLabel(state domain.ExecutionState) string {
	switch state {
	case "completed":
		return "压缩命令已结束"
	case "failed":
		return "上下文压缩失败"
	case "interrupted":
		return "上下文压缩已停止"
	case "unknown":
		return "压缩状态待核对"
	}
	return ""
}

func processCompaction(items []domain.Item, action *domain.ContextAction) []domain.Item {
	label := CompactionResultLabel(action.State)
	if label == "" || action.State == domain.ExecutionUnknown {
		return items
	}
	commandID := "context-command:" + action.OperationID
	command := -1
	for i := range items {
		it := &items[i]
		if it.ID == commandID {
			command = i
		}
		if it.TurnID == action.TurnID && domain.ContextCompaction(*it) {
			return items
		}
	}
	if command < 0 {
		return items
	}
	item := domain.Item{ID: "context-compaction:" + action.OperationID, Kind: "activity", Presentation: "compaction",
		TurnID: action.TurnID, Status: string(action.State), Name: label, Final: true}
	return slices.Insert(slices.Clone(items), command+1, item)
}

type ProcessOptions struct {
	// OnExpand runs once before previously hidden rows rejoin the list.
	// The disclosure owns their entrance, including any buffered text.
	OnExpand                             func([]domain.Item)
	Compaction                           *domain.ContextAction
	Answers                              *AsyncAnswers
	Mode                                 app.ProcessMode
	Now                                  time.Time
	Following, Reduced, Reset, Connected bool
	// HistoryRefresh suppresses arrivals when a page fills in the mounted list.
	HistoryRefresh bool
}

// Project groups turn content around user messages, outstanding interactions
// and final prose. Final marks item completion, not the assistant answer phase.
func (p *ProcessState) Project(d domain.SessionDetail, opt ProcessOptions) []domain.Item {
	items := d.Items
	p.OfflineSummary = ""
	p.LiveAnswer = false
	p.LatestHeader = ""
	reset := p.mode != opt.Mode || opt.Reset
	baseline := reset || opt.HistoryRefresh
	if reset || opt.HistoryRefresh && opt.Mode != app.ProcessFocus {
		*p = ProcessState{mode: opt.Mode}
	}
	if opt.Mode != app.ProcessFold && opt.Mode != app.ProcessFocus {
		p.blocks = nil
		clear(p.summaries)
		p.motion = nil
		p.Live, p.LiveHeader = "", ""
		return items
	}
	if opt.Reduced {
		p.motion = nil
	}
	if m := p.motion; m != nil && m.elapsed(opt.Now) == 1 {
		// A transcript update can beat the final frame. Release the mounted
		// destination's visibility binding before retiring the moving header.
		p.Advance(opt.Now)
	}
	// Attach delayed journal receipts before finding spans, so that a
	// decision cannot split the process or leave a second row after prose.
	items = ProjectRequestReceipts(d.Session.ID, items, d.Requests)
	items = processActivities(items)
	if a := opt.Compaction; a != nil && (d.History == nil || !d.History.Newer) && !slices.ContainsFunc(d.Turns, func(t domain.Turn) bool {
		return t.ID == a.TurnID && t.StopReason != ""
	}) {
		items = processCompaction(items, a)
	}
	clear(p.answered)
	for i := range items {
		item := &items[i]
		if item.ReplyTo != "" && item.WorkID == "" && item.Kind == "user" && item.Status == "sent" && (opt.Answers == nil || !opt.Answers.InFlight(item.ID, opt.Now, opt.Reduced)) {
			if p.answered == nil {
				p.answered = make(map[string]bool)
			}
			p.answered[item.ReplyTo] = true
		}
	}
	turns := make(map[string]domain.Turn, len(d.Turns))
	for _, t := range d.Turns {
		turns[t.ID] = t
	}
	var provisional map[string]bool
	items, provisional = p.processOrder(items, turns)
	clear(p.summaries)
	prev := p.blocks
	previousTurn, previousKey := p.Live, p.LiveHeader
	outstanding := p.outstanding
	p.outstanding = nil
	p.blocks = nil
	p.Live, p.LiveHeader = "", ""
	var projected []domain.Item
	cursor := 0
	var inputTurn string
	var started *time.Time
	var inserted bool
	for i := 0; i < len(items); {
		it := &items[i]
		if acceptedInput(it) || it.Kind == "command" && it.Presentation == "compact" {
			inserted = inputTurn == it.TurnID
			inputTurn, started = it.TurnID, it.SentAt
		}
		if !p.InProcess(it) {
			if len(it.Questions) > 0 || it.Kind == "request" || it.PlanProposal != nil {
				if p.outstanding == nil {
					p.outstanding = make(map[string]bool)
				}
				p.outstanding[it.ID] = true
			}
			i++
			continue
		}
		turn, ok := turns[it.TurnID]
		start := i
		released := -1
		toolsOnly, provisionalOnly, visible, compact := true, true, false, false
		for i < len(items) && items[i].TurnID == it.TurnID && p.InProcess(&items[i]) {
			if outstanding[items[i].ID] {
				released = i
			}
			if items[i].Kind != "plan" && !ProcessHistorySpacer(items[i]) {
				visible = true
				compact = compact || domain.ContextCompaction(items[i])
				toolsOnly = toolsOnly && domain.ToolGroupMember(items[i])
				provisionalOnly = provisionalOnly && provisional[items[i].ID]
			}
			i++
		}
		// A report can arrive before its owning turn is loaded. It still
		// has a disclosure, but no made-up timing or running status.
		if !ok && (processNotice(it) || compact) {
			turn.ID = it.TurnID
		} else if !ok {
			continue
		}
		if !visible || it.ID == "" {
			continue
		}
		last := i == len(items)
		var next *domain.Item
		if !last {
			next = &items[i]
		}
		answer := next != nil && answerProse(next, it.TurnID)
		// With no accepted input or phase the page may be a fragment of a
		// larger turn. Leave its existing tool disclosure intact.
		stopped := turn.Status == domain.ExecutionFailed || turn.Status == domain.ExecutionInterrupted || turn.Status == domain.ExecutionAbandoned
		if opt.Mode != app.ProcessFocus && toolsOnly && inputTurn != it.TurnID && !answer && !stopped && !compact {
			continue
		}
		key := "process:" + it.ID
		b, known := prev[key]
		if a := opt.Compaction; a != nil && a.TurnID == it.TurnID && compact {
			key = CompactionProcessID(a)
			b, known = prev[key]
		} else if !known && opt.Mode == app.ProcessFocus && len(prev) > 0 {
			// A late record can precede the original first item. Transfer a
			// manual choice only within this span, never across a user input.
			for j := start + 1; j < i; j++ {
				oldKey := "process:" + items[j].ID
				if old := prev[oldKey]; old.manual {
					b, known = old, true
					if p.motion != nil && p.motion.key == oldKey {
						p.motion.key = key
					}
					break
				}
			}
		}

		// An accepted steer also closes the preceding process segment.
		steer := next != nil && acceptedInput(next) && next.TurnID == it.TurnID
		if steer && next.ReplyTo != "" && opt.Answers != nil && opt.Answers.InFlight(next.ID, opt.Now, opt.Reduced) {
			steer = false
		}
		closeSegment := answer || steer || !ok || (stopped || turn.Status == domain.ExecutionCompleted) && (last || next.TurnID != it.TurnID)
		if !b.manual {
			alreadyVisible := b.ended
			b.open = opt.Mode != app.ProcessFocus && !closeSegment
			if closeSegment && (known || released >= 0) && (!b.ended || b.deferred) && opt.Mode != app.ProcessFocus {
				b.deferred = !opt.Following
				b.open = b.deferred
				if !b.open && !opt.Reduced && p.motion == nil {
					p.motion = &processTransition{key: key, start: opt.Now, from: 1, fromEnd: true, holdAnswer: answer && !alreadyVisible}
				}
			}
		}
		// The existing focus summary stays mounted while the one visible
		// interaction retires. Never remount the hidden process to close it.
		if opt.Mode == app.ProcessFocus && !b.open && released >= 0 && !opt.Reduced && p.motion == nil {
			p.motion = &processTransition{key: key, start: opt.Now, from: 1, receipt: items[released].ID}
		}
		if m := p.motion; m != nil && m.key == key && !b.open && answer && !b.ended && m.receipt == "" {
			// The user may already be closing this body when the answer starts.
			m.holdAnswer = true
		}
		b.ended = closeSegment
		if p.blocks == nil {
			p.blocks = map[string]processBlock{}
		}
		// A lone tool group already has a disclosure and a live indicator.
		// Unphased prose in an active turn may still be the sole reply.
		// Keep mounted rows stable until a real answer or mixed work needs a summary.
		if opt.Mode != app.ProcessFocus && !closeSegment && (toolsOnly || provisionalOnly) && !b.manual {
			p.blocks[key] = b
			continue
		}
		moving := p.motion != nil && p.motion.key == key
		live := turn.Status.Active() && turn.StopReason == "" && turn.Retry == nil && (last || answer && i == len(items)-1)
		if live {
			for _, r := range d.Requests {
				if r.WorkID == "" && (r.TurnID == turn.ID || r.TurnID == "") && r.State.AwaitingResolution() {
					live = false
					break
				}
			}
		}
		if live && !opt.Connected {
			if !b.open {
				p.OfflineSummary = turn.ID
			}
			live = false
		}
		title := "查看过程"
		showProgress := live && !b.open
		if opt.Reduced {
			b.arrivedAt = time.Time{}
		} else if !b.shown && !baseline && (live || opt.Mode == app.ProcessFocus && turn.Status.Active() && opt.Connected) {
			b.arrivedAt = opt.Now
		}
		b.shown = true
		if live {
			p.LiveHeader = key
		}
		if showProgress {
			p.Live = turn.ID
			p.LiveAnswer = answer && !(moving && p.motion.holdAnswer)
			title = "进行中"
		} else if b.open {
			title = "收起过程"
		}
		// A steer can follow the answer itself. Time the segment up to the
		// accepted message, never up to a pending or unrelated input.
		after := i
		if answer {
			after++
			for after < len(items) && items[after].Phase == "final_answer" && answerProse(&items[after], turn.ID) {
				after++
			}
		}
		// Final prose belongs to this segment. A later input or a newer
		// history window means expanding it should keep the reading position.
		if after == len(items) && (d.History == nil || !d.History.Newer) {
			p.LatestHeader = key
		}
		boundary := after < len(items) && items[after].TurnID == turn.ID && acceptedInput(&items[after])
		if boundary || !turn.Status.Active() && (after == len(items) || items[after].TurnID != turn.ID) {
			from, to := turn.StartedAt, turn.CompletedAt
			segment := inputTurn == turn.ID && inserted
			if inputTurn == turn.ID && (segment || from == nil) {
				from = started
			}
			if boundary {
				to = items[after].SentAt
			}
			title = processDuration(turn, from, to, !segment, !boundary)
			if title != "查看过程" {
				if p.summaries == nil {
					p.summaries = make(map[string]bool)
				}
				p.summaries[turn.ID] = true
			} else if b.open {
				title = "收起过程"
			}
		}
		header := domain.Item{Kind: ProcessHeader, ID: key, TurnID: turn.ID, Order: it.Order, Text: title, Final: true, Status: "closed"}
		if b.open {
			header.Status = "open"
		} else if showProgress {
			header.Status = "live"
		}
		// The expanded fold already shows its tool groups. On collapse the
		// same summary as focus takes over, including during a live answer.
		var stats []domain.Item
		if opt.Mode == app.ProcessFocus || !b.open {
			stats = items[start:i]
		}
		now := opt.Now
		if opt.Reduced || baseline || !known && b.arrivedAt.IsZero() {
			now = time.Time{}
		}
		header.Name = b.observeStats(stats, now)
		showBody := b.open || moving && p.motion.receipt == ""
		if b.hidden && showBody && opt.OnExpand != nil {
			opt.OnExpand(items[start:i])
		}
		b.hidden = !showBody
		p.blocks[key] = b
		projected = append(projected, items[cursor:start]...)
		projected = append(projected, header)
		if showBody {
			projected = append(projected, items[start:i]...)
		} else if moving {
			for j := start; j < i; j++ {
				if items[j].ID == p.motion.receipt {
					projected = append(projected, items[j])
					break
				}
			}
		}
		cursor = i
		if moving && p.motion.holdAnswer && answer {
			// The worker can keep streaming while we close. Release the current
			// authoritative answer on the first frame after the range retires.
			cursor = after
			i = cursor
		}
	}
	if m := p.motion; m != nil {
		if _, ok := p.blocks[m.key]; !ok {
			p.motion = nil
		}
	}
	// If the live segment itself vanished, the ordinary footer takes
	// over. Keep only its painted suffix, never a second indicator or button.
	if p.Live != "" || opt.Reduced || !opt.Connected || p.exit != nil && opt.Now.Sub(p.exit.start) >= IndicatorHandoffDuration {
		p.exit = nil
	} else if previousKey != "" && previousKey == p.paintedHeader && turns[previousTurn].Status.Active() {
		if _, kept := p.blocks[previousKey]; !kept {
			p.exit = &processExit{turn: previousTurn, summary: prev[previousKey].summary, start: opt.Now}
			p.paintedHeader = ""
		}
	}
	if projected == nil {
		return items
	}
	return append(projected, items[cursor:]...)
}
