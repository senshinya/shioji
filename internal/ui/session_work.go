package ui

import (
	"encoding/json"
	"fmt"
	n "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"shioji/internal/app"
	"shioji/internal/conversationui"
	"shioji/internal/domain"
	"shioji/internal/protocol"
	"slices"
	"strings"
	"time"
)

type workReadPhase uint8

const (
	workUnread workReadPhase = iota
	workReading
	workRead
	workReadFailed
)

type workDetailUI struct {
	history           *workHistoryUI
	latestCommand     string
	input             workInputUI
	hydrated          bool
	readSequence      int64
	streams           map[string]*replyStream
	streamEpoch       string
	latestOrder       int64
	phase             workReadPhase
	error             string
	epoch, source     string
	generation        uint64
	list              n.ListState
	scroll            n.ScrollState
	following, placed bool
	target            float32
	lastY             float32
	stopping          bool
	markdown          markdown.Options
	markdownTheme     markdown.Theme
	toolMotions       map[string]*toolDisclosureMotion
	toolSeen          map[string]bool
}
type workPanelUI struct {
	selected, requested, scopeInput, scopeTurn string
	list                                       n.ListState
	arrivals                                   map[string]time.Time
	details                                    map[string]*workDetailUI
}

func (v *View) workPanel(kind string) *workPanelUI {
	if v.workPanels == nil {
		v.workPanels = map[app.WorkKey]*workPanelUI{}
	}
	key := v.Model.WorkKey(v.Model.SessionID, kind)
	scope := currentWorkScope(v.Model.Details[v.Model.SessionID])
	if p := v.workPanels[key]; p != nil {
		if p.scopeInput != scope.input || p.scopeTurn != scope.turn {
			p.selected, p.requested = "", ""
			p.list, p.arrivals = n.ListState{}, nil
			p.scopeInput, p.scopeTurn = scope.input, scope.turn
		}
		return p
	}
	p := &workPanelUI{details: map[string]*workDetailUI{}, scopeInput: scope.input, scopeTurn: scope.turn}
	v.workPanels[key] = p
	return p
}

type workScope struct {
	input, turn string
	position    int
	inserted    bool
}

// Presentation follows accepted parent inputs, including same-turn insertions.
// Drafts, queued inputs and late output do not change this boundary.
func currentWorkScope(d domain.SessionDetail) workScope {
	scope := workScope{position: -1}
	for i := len(d.Items) - 1; i >= 0; i-- {
		item := d.Items[i]
		if item.Kind == "user" && item.WorkID == "" {
			scope.input, scope.turn, scope.position = item.ID, item.TurnID, i
			break
		}
	}
	if scope.position >= 0 {
		for _, item := range d.Items[:scope.position] {
			if item.Kind == "user" && item.WorkID == "" && item.TurnID == scope.turn {
				scope.inserted = true
				break
			}
		}
		return scope
	}
	// A history page can include the turn receipt before its user item.
	var latest domain.Turn
	for _, turn := range d.Turns {
		if turn.Presentation != "compaction" && turn.Order >= latest.Order {
			latest = turn
		}
	}
	scope.turn = latest.ID
	return scope
}

func visibleSessionWorks(d domain.SessionDetail, all []domain.WorkActivity) []domain.WorkActivity {
	scope := currentWorkScope(d)
	if scope.turn == "" {
		return nil
	}
	positions := map[string]int{}
	referenced := map[string]bool{}
	scopeTurns := map[string]bool{scope.turn: true}
	for i, item := range d.Items {
		positions[item.ID] = i
		if scope.position >= 0 && i > scope.position && item.WorkID == "" {
			if item.TurnID != "" {
				scopeTurns[item.TurnID] = true
			}
			for _, agent := range item.Agents {
				referenced[agent.ID] = true
			}
		} else if scope.position < 0 && item.TurnID == scope.turn && item.WorkID == "" {
			for _, agent := range item.Agents {
				referenced[agent.ID] = true
			}
		}
	}
	works := make([]domain.WorkActivity, 0, len(all))
	order := map[string]int{}
	for i, w := range all {
		if !scopeTurns[w.TurnID] {
			continue
		}
		source, known := positions[w.SourceItemID]
		currentReference := w.Kind == "agent" && referenced[w.Reference]
		if scope.position >= 0 && !currentReference && (known && source <= scope.position || !known && scope.inserted) {
			continue
		}
		order[w.ID] = i
		works = append(works, w)
	}
	// Source-item chronology is stable while output/revisions keep changing.
	// Unattributed records retain the worker roster's creation order in reverse.
	slices.SortStableFunc(works, func(a, b domain.WorkActivity) int {
		left, found := positions[a.SourceItemID]
		if !found {
			left = -1
		}
		right, found := positions[b.SourceItemID]
		if !found {
			right = -1
		}
		if left != right {
			return right - left
		}
		return order[b.ID] - order[a.ID]
	})
	return works
}
func (p *workPanelUI) detail(id string) *workDetailUI {
	if d := p.details[id]; d != nil {
		return d
	}
	d := &workDetailUI{following: true}
	p.details[id] = d
	return d
}
func workStateLabel(w domain.WorkActivity) string {
	switch w.State {
	case "starting":
		return "启动中"
	case "running":
		return "进行中"
	case "waiting":
		return "等待中"
	case "completed":
		return "已完成"
	case "failed":
		return "执行失败"
	case "stopped":
		return "已停止"
	}
	return "状态未知"
}
func (v *View) displayedWork(w domain.WorkActivity) domain.WorkActivity {
	parent := v.Model.Details[v.Model.SessionID].Session
	if parent.Archived || parent.ContextChanged || parent.ExecutionGuard != "" {
		w.CanSteer, w.CanContinue = false, false
	}
	if !v.Model.Connected || w.OriginRef != "" && w.OriginRef != v.Model.Details[v.Model.SessionID].Session.ThreadID {
		if w.Active() {
			w.State = "unknown"
		}
		w.CanStop = false
		w.CanSteer, w.CanContinue = false, false
	}
	return w
}
func (v *View) workStatus(c *n.Context, t *n.Theme, w domain.WorkActivity, label string, font n.Font) {
	c = c.Key("work-status")
	if r := v.pendingWorkRequest(w); r != nil {
		icon := transcriptQuestionIcon
		if r.Kind == "approval" || r.Kind == "permissions" {
			icon = transcriptShieldIcon
		}
		transcriptSymbol(c, icon, label, font, t.TextMuted)
	} else if w.Active() {
		transcriptStatusDot(c, label, font, t.Success, true)
	} else if w.State == "completed" || w.State == "stopped" {
		transcriptSymbol(c, transcriptCheckIcon, label, font, t.TextMuted)
	} else {
		transcriptStatusDot(c, label, font, t.TextMuted, false)
	}
}
func workTelemetrySummary(w domain.WorkActivity) string {
	var parts []string
	if w.Phase != "" {
		parts = append(parts, w.Phase)
	}
	if w.LastToolName != "" {
		parts = append(parts, w.LastToolName)
	}
	if w.ToolUses != nil && *w.ToolUses > 0 {
		parts = append(parts, fmt.Sprintf("%d 次工具", *w.ToolUses))
	}
	if w.TotalTokens != nil && *w.TotalTokens > 0 {
		parts = append(parts, count(w.TotalTokens)+" tokens")
	}
	return strings.Join(parts, " · ")
}

func formatWorkDurationMS(ms int64) string {
	if ms < 0 {
		return ""
	}
	s := ms / 1000
	if s >= 60 {
		return fmt.Sprintf("%d分%02d秒", s/60, s%60)
	}
	return fmt.Sprintf("%d秒", s)
}

func workDuration(w domain.WorkActivity, now time.Time) string {
	ms := int64(-1)
	if w.Active() && w.StartedAt != nil && !w.StartedAt.IsZero() {
		ms = max(int64(0), now.Sub(*w.StartedAt).Milliseconds())
	} else if w.DurationMS != nil {
		ms = *w.DurationMS
	} else if w.StartedAt != nil {
		end := now
		if w.CompletedAt != nil {
			end = *w.CompletedAt
		} else if !w.Active() {
			return ""
		}
		ms = end.Sub(*w.StartedAt).Milliseconds()
	}
	return formatWorkDurationMS(ms)
}

type workDurationAnchor struct {
	id         string
	durationMS int64
	observedAt time.Time
}

func workLiveOrigin(c *n.Context, host n.Element, w domain.WorkActivity) (time.Time, bool) {
	if !w.Active() {
		return time.Time{}, false
	}
	if w.StartedAt != nil && !w.StartedAt.IsZero() {
		return *w.StartedAt, true
	}
	if w.DurationMS != nil {
		anchor := n.Local(host, "work-duration-anchor", func() workDurationAnchor { return workDurationAnchor{} })
		if anchor.observedAt.IsZero() || anchor.id != w.ID || anchor.durationMS != *w.DurationMS {
			*anchor = workDurationAnchor{id: w.ID, durationMS: *w.DurationMS, observedAt: c.Now()}
		}
		return anchor.observedAt.Add(-time.Duration(max(anchor.durationMS, int64(0))) * time.Millisecond), true
	}
	return time.Time{}, false
}
func (v *View) sessionWorkBody(c *n.Context, t *n.Theme, kind string, all []domain.WorkActivity, width float32) {
	p := v.workPanel(kind)
	works := []domain.WorkActivity{}
	sourceKind := "agent"
	if kind == "background" {
		sourceKind = "background"
	}
	var selected domain.WorkActivity
	for _, w := range all {
		if w.Kind == sourceKind {
			w = v.displayedWork(w)
			works = append(works, w)
			if w.ID == p.selected {
				selected = w
			}
		}
	}
	if p.selected != "" && selected.ID == "" {
		// An explicit request-origin click can still inspect its source. A
		// stale selection alone must not restore work cleared by a new input.
		for _, r := range v.Model.Details[v.Model.SessionID].Requests {
			if p.requested == p.selected && r.WorkID == p.selected && r.State.AwaitingResolution() {
				selected = v.displayedWork(v.requestWork(p.selected))
				break
			}
		}
		if selected.ID == "" {
			p.selected = ""
		}
	}
	index := 0
	if p.selected != "" {
		index = 1
	}
	configurationTabPanel(c.Key("work-navigation:"+kind), fmt.Sprint(index), index, configurationPanelFill, func() {
		if index == 1 {
			v.sessionWorkDetail(c, t, kind, p, selected, width)
			return
		}
		if kind == "agents" {
			orchestratedVisible := false
			scroll := n.Scroll(c.Key("orch-scroll")).FillWidth().MinHeight(0).Label("受管编排子会话列表")
			if len(works) == 0 {
				scroll.FillHeight().Grow(1)
			} else {
				scroll.MaxHeight(280)
			}
			scroll.Children(func() {
				orchestratedVisible = v.orchestratedChildrenSection(c, t, v.Model.DelegatedChildren(v.Model.SessionID))
				if len(works) == 0 && !orchestratedVisible {
					n.Text(c, "暂无子 Agent").FontSize(12).TextColor(t.TextMuted).Padding(12)
				}
			})
			if len(works) == 0 {
				return
			}
		}
		if len(works) > 0 && v.Model.Details[v.Model.SessionID].WorksTruncated {
			n.Text(c, "仅显示最近的工作记录").FontSize(11).TextColor(t.TextMuted).Padding(4, 12)
		}
		if len(works) == 0 {
			label := "暂无子 Agent"
			if kind == "background" {
				label = "暂无后台任务"
			}
			n.Text(c, label).FontSize(12).TextColor(t.TextMuted).Padding(12)
			return
		}
		if p.arrivals == nil {
			p.arrivals = map[string]time.Time{}
			for _, w := range works {
				p.arrivals[w.ID] = time.Time{}
			}
		} else {
			for _, w := range works {
				if _, seen := p.arrivals[w.ID]; !seen {
					p.arrivals[w.ID] = c.Now()
				}
			}
		}
		p.list.Key = func(i int) any { return works[i].ID }
		n.List(c.Key("work-list:"+kind), &p.list, len(works), func(i int) {
			w := works[i]
			name := "查看" + inspectorWorkName(kind) + "：" + w.Title
			progress := float32(1)
			if at := p.arrivals[w.ID]; !at.IsZero() && !c.Preferences().ReduceMotion {
				progress = n.EaseOut(min(1, float32(c.Now().Sub(at))/float32(180*time.Millisecond)))
				if progress < 1 {
					c.AnimationFrame()
				}
			}
			pending := v.pendingWorkRequest(w)
			preview := w.Latest
			if pending != nil {
				preview = pending.Text
				if len(pending.Questions) > 0 {
					preview = pending.Questions[0].Text
				}
			} else if w.Kind == "background" {
				preview = ""
			}
			telemetry := workTelemetrySummary(w)
			preview = strings.TrimSpace(preview)
			if preview == "" {
				preview = telemetry
			} else if telemetry != "" && pending == nil {
				preview = telemetry + " · " + preview
			}
			height := float32(36)
			if preview != "" {
				height = 56
			}
			row := control(c, 5).FillWidth().AlignItems(n.Start).Opacity(progress).Clip().Padding(8, 6).Label(name)
			row.Height(row.AnimateTo("content-height", height, motionAnimation(c, 180*time.Millisecond)) * progress)
			row.Children(func() {
				n.Row(c).FillWidth().Gap(8).AlignItems(n.Start).Children(func() {
					v.workStatus(c, t, w, w.Title, n.Font{Family: t.Font, Size: transcriptCaptionSize, Weight: 400})
					n.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
						metadata := n.Row(c.Key("metadata")).FillWidth().Gap(8).AlignItems(n.Baseline)
						if (w.State == "running" || w.State == "starting") && pending == nil {
							shimmer(c, metadata, t.TextMuted, t.Text)
						}
						metadata.Children(func() {
							n.Row(c).Grow(1).MinWidth(0).Gap(6).AlignItems(n.Baseline).Children(func() {
								n.Text(c, w.Title).Grow(1).MinWidth(0).SingleLine().FontSize(transcriptCaptionSize).FixedLineHeight(20).ContentTransition(n.ContentTransition{Animation: animationPointer(c, 180*time.Millisecond)})
								v.workRequestLink(c, t, w)
							})
							if origin, live := workLiveOrigin(c, metadata, w); live {
								liveClockText(c.Key("work-duration"), n.Font{Family: "Menlo", Size: transcriptCaptionSize, Weight: 400, Features: "tnum"}, 20, t.TextMuted, true, "秒", func(now time.Time) (string, time.Duration) {
									d := max(time.Duration(0), now.Sub(origin))
									return formatWorkDurationMS(d.Milliseconds()), nextSecondTick(d)
								})
							} else if duration := workDuration(w, c.Now()); duration != "" {
								n.Text(c, duration).Font("Menlo").FontSize(transcriptCaptionSize).FixedLineHeight(20).TextColor(t.TextMuted).ContentTransition(n.ContentTransition{Numeric: true, Animation: animationPointer(c, 180*time.Millisecond)})
							}
						})
						if preview != "" {
							n.Text(c, preview).FillWidth().SingleLine().FontSize(transcriptCaptionSize).FixedLineHeight(18).TextColor(t.TextMuted).ContentTransition(n.ContentTransition{Animation: animationPointer(c, 180*time.Millisecond)}).Transition(fadeMotion(c, 180*time.Millisecond))
						}
					})
					inlineSymbol(c, transcriptChevron, w.Title, n.Font{Family: t.Font, Size: transcriptCaptionSize, Weight: 400}, 14, t.TextMuted, -90).Shrink(0)
				})
			})
			if row.Clicked() {
				p.selected = w.ID
				p.requested = ""
				if w.Kind == "agent" && v.Model.WorkerMinor >= 41 {
					u := p.detail(w.ID)
					u.cancelHistoryRead()
					u.phase, u.hydrated, u.streams = workUnread, false, nil
					u.list.ScrollToEnd()
				}
				v.readSessionWork(w, p.detail(w.ID), false)
				if h := p.detail(w.ID).history; h != nil {
					h.visible = true
				}
			}
		}).FillWidth().FillHeight().Grow(1).PaddingX(6)
	}, false)
}
func (v *View) readSessionWork(w domain.WorkActivity, u *workDetailUI, force bool) {
	if w.Kind == "agent" && v.Model.WorkerMinor >= 41 {
		v.readWorkHistory(w, u, force, 0)
		return
	}
	if w.Revision == 0 && !force || !v.Model.Connected || v.Controller == nil {
		return
	}
	sid := v.Model.SessionID
	source := v.Model.Details[sid].Session.ThreadID
	epoch := v.Model.ConnectionEpoch
	if u.epoch != epoch || u.source != source {
		u.phase = workUnread
		u.hydrated = false
		u.streams = nil
		u.epoch = epoch
		u.source = source
		u.generation++
	}
	_, cached := v.Model.WorkDetails[v.Model.WorkKey(sid, w.ID)]
	if u.phase == workReading || !force && (u.phase == workReadFailed || u.phase == workRead && cached) {
		return
	}
	v.splitRoot().Model.BeginWorkReadKey(v.Model.WorkKey(sid, w.ID))
	hydrate := !u.hydrated
	readSequence := v.Model.Sequence
	if hydrate {
		u.readSequence = readSequence
	}
	u.phase = workReading
	u.error = ""
	u.generation++
	generation := u.generation
	if !v.do(app.Job{Method: "session.work", Input: protocol.WorkQuery{SessionID: sid, ID: w.ID}, Apply: func(m *app.Model, b json.RawMessage, err error) {
		if u.generation != generation || m.ConnectionEpoch != epoch || m.Details[sid].Session.ThreadID != source {
			return
		}
		if err != nil {
			u.phase = workReadFailed
			u.error = err.Error()
			return
		}
		var detail domain.WorkDetail
		if err = json.Unmarshal(b, &detail); err != nil {
			u.phase = workReadFailed
			u.error = err.Error()
			return
		}
		if detail.SessionID != sid || detail.Work.ID != w.ID {
			u.phase = workReadFailed
			u.error = "工作详情不匹配"
			return
		}
		observed := map[string]bool{}
		if hydrate {
			for _, entry := range m.WorkDetails[m.WorkKey(sid, w.ID)].Items {
				if entry.Revision > readSequence {
					observed[entry.Item.ID] = true
				}
			}
		}
		m.MergeWorkDetail(detail)
		if hydrate {
			u.seedHistory(m.WorkDetails[m.WorkKey(sid, w.ID)], observed, epoch)
		}
		u.hydrated = true
		u.phase = workRead
	}}) {
		u.phase = workUnread
	}
}
func (v *View) refreshSelectedWork() {
	for _, kind := range []string{"agents", "background"} {
		p := v.workPanel(kind)
		d := v.Model.Details[v.Model.SessionID]
		found := false
		for _, w := range visibleSessionWorks(d, domain.SessionWorks(d)) {
			if w.ID == p.selected {
				found = true
				v.readSessionWork(w, p.detail(w.ID), true)
			}
		}
		if !found && p.selected != "" && p.requested == p.selected {
			w := v.requestWork(p.selected)
			if v.pendingWorkRequest(w) != nil {
				v.readSessionWork(w, p.detail(w.ID), true)
			}
		}
	}
}
func (v *View) sessionWorkDetail(c *n.Context, t *n.Theme, kind string, p *workPanelUI, w domain.WorkActivity, width float32) {
	u := p.detail(w.ID)
	v.readSessionWork(w, u, false)
	if u.history != nil {
		u.history.visible = true
	}
	detail, exists := v.Model.WorkDetails[v.Model.WorkKey(v.Model.SessionID, w.ID)]
	if kind == "agents" {
		detail = u.input.project(detail, c.Now())
	}
	if exists && detail.Work.Brief != "" {
		w.Brief = detail.Work.Brief
	}
	if !w.Active() {
		u.stopping = false
	}
	n.Row(c.Key("work-detail-header")).FillWidth().Shrink(0).Height(36).PaddingX(12).Gap(6).AlignItems(n.Center).Children(func() {
		back := n.ButtonBase(c.Key("work-detail-back")).Height(28).Grow(1).MinWidth(0).Justify(n.Start).Label("返回" + inspectorWorkName(kind) + "列表").Description(w.Title)
		color := textHoverColor(c, back, t.TextMuted)
		back.Children(func() {
			inlineIconText(c, workBackIcon, w.Title, n.Font{Family: t.Font, Size: 12, Weight: 400}, 16, 0, color).TextColor(t.Text).MinWidth(0).Grow(1).TooltipWhenTruncated(w.Title)
		})
		if back.Clicked() {
			u.cancelHistoryRead()
			p.selected = ""
		}
		n.Row(c.Key("work-detail-state")).Height(20).Gap(6).AlignItems(n.Baseline).Children(func() {
			text := v.workLabel(w)
			font := n.Font{Family: t.Font, Size: transcriptCaptionSize, Weight: 400}
			v.workStatus(c, t, w, text, font)
			label := n.Text(c, text).FontSize(font.Size).FontWeight(font.Weight).FixedLineHeight(20).TextColor(t.TextMuted).ContentTransition(n.ContentTransition{Animation: animationPointer(c, 180*time.Millisecond)})
			if w.Active() && v.pendingWorkRequest(w) == nil {
				shimmer(c, label, t.TextMuted, t.Text)
			}
		})
	})
	if kind == "background" && u.placed && !u.scroll.Scrolling() && u.scroll.Y != u.lastY {
		u.following = u.scroll.MaxY-u.scroll.Y < 24
	}
	var port n.Element
	terminalTheme := sshTerminalLight
	if t.Dark {
		terminalTheme = sshTerminalDark
	}
	outputColor := t.TextMuted
	outputFont := v.Model.Preferences.CodeFont
	if kind == "background" {
		port = n.Scroll(c.Key("work-detail-output:" + w.ID)).FillHeight().Grow(1).TrackScroll(&u.scroll).Label(inspectorWorkName(kind) + "内容")
		port.Width(width-24).Margin(0, 12).Radius(6).Background(terminalTheme.Background).Border(1, t.Border)
		outputColor = terminalTheme.Foreground
		outputFont += ", monospace"
	}

	if kind != "background" {
		commands := []string{}
		for _, entry := range detail.Items {
			if commandItem(entry.Item) {
				commands = append(commands, entry.Item.ID)
			}
		}
		v.syncCommandOutputs(commands, &u.latestCommand, w.ID)
	}
	u.syncStreams(c, detail, v.Model.ConnectionEpoch)
	items := detail.Items
	receipts := requestReceipts(v.Model.Details[v.Model.SessionID].Requests)
	if kind != "background" {
		filtered := make([]domain.WorkItem, 0, len(items))
		for _, entry := range items {
			receipts.recordResult(entry.Item)
			if domain.InlineRequestResultAnchor(entry.Item) == "" {
				filtered = append(filtered, entry)
			}
		}
		items = filtered
	}
	u.markdownTheme = *v.md.Theme
	u.markdownTheme.FontSize = 12
	u.markdownTheme.LineHeight = 20.0 / 12
	u.markdownTheme.CodeSize = 11.0 / 12
	u.markdownTheme.BlockSpacing = 8.0 / 12
	u.markdown.Theme = &u.markdownTheme
	v.bindMarkdownLinks(c, &u.markdown)
	u.markdown.WrapCode = true
	var failure func()
	header := func() {
		metadata := []string{}
		if w.Model != "" {
			metadata = append(metadata, w.Model)
		}
		if w.Effort != "" {
			metadata = append(metadata, w.Effort)
		}
		if w.ToolUses != nil && *w.ToolUses > 0 {
			metadata = append(metadata, fmt.Sprintf("%d 次工具", *w.ToolUses))
		}
		if w.TotalTokens != nil && *w.TotalTokens > 0 {
			metadata = append(metadata, count(w.TotalTokens)+" tokens")
		}
		if w.Active() && (w.StartedAt != nil && !w.StartedAt.IsZero() || w.DurationMS != nil) {
			metaRow := n.Row(c.Key("work-detail-meta:"+w.ID)).FillWidth().AlignItems(n.Baseline).Wrap()
			origin, _ := workLiveOrigin(c, metaRow, w)
			metaRow.Children(func() {
				if len(metadata) > 0 {
					n.Text(c, strings.Join(metadata, " · ")+" · ").FontSize(11).FontFeatures("tnum").FixedLineHeight(18).TextColor(t.TextMuted)
				}
				liveClockText(c.Key("work-detail-duration"), n.Font{Family: t.Font, Size: 11, Weight: 400, Features: "tnum"}, 18, t.TextMuted, false, "秒", func(now time.Time) (string, time.Duration) {
					d := max(time.Duration(0), now.Sub(origin))
					return formatWorkDurationMS(d.Milliseconds()), nextSecondTick(d)
				})
			})
		} else {
			if duration := workDuration(w, c.Now()); duration != "" {
				metadata = append(metadata, duration)
			}
			if len(metadata) > 0 {
				n.Text(c, strings.Join(metadata, " · ")).FontSize(11).FontFeatures("tnum").FixedLineHeight(18).TextColor(t.TextMuted)
			}
		}
		prompt := w.Brief
		if prompt == "" && kind == "agents" {
			prompt = w.Title
		}
		if prompt != "" {
			if kind == "background" {
				n.Row(c).FillWidth().Gap(8).AlignItems(n.Baseline).Children(func() {
					transcriptSymbol(c, commandActivityIcon(w.Brief), w.Brief, n.Font{Family: outputFont, Size: transcriptCaptionSize}, outputColor)
					n.Text(c, commandPreview(w.Brief)).Label(w.Brief).Tooltip(w.Brief).ContextMenu(commandCopyMenu(c, w.Brief)).Grow(1).MinWidth(0).MaxLines(2).Ellipsis("…").Font(outputFont).FontSize(transcriptCaptionSize).FixedLineHeight(18).TextColor(outputColor).Selectable()
				})
			} else if len(items) == 0 || items[0].Item.Kind != "user" || items[0].Item.Text != prompt {
				v.childUserMessage(c, t, domain.Item{ID: "brief:" + w.ID, Kind: "user", Text: prompt, Status: "sent", Final: true}, width, nil, false)
			}
		}
		if detail.History == nil && (detail.Truncated || kind == "background" && slices.ContainsFunc(detail.Items, func(entry domain.WorkItem) bool {
			return entry.Item.Truncated
		})) {
			n.Text(c, "仅显示最近的输出").FontSize(11).FixedLineHeight(18).TextColor(t.TextMuted)
		}
		if u.history != nil && u.history.before > 0 && failure != nil {
			failure()
		}
		if !exists || len(detail.Items) == 0 {
			label := "暂无输出"
			if w.Revision == 0 {
				label = "此历史记录仅包含摘要"
			} else if u.phase == workReading {
				label = "读取中…"
			}
			n.Text(c, label).FontSize(12).TextColor(t.TextMuted)
		}
	}
	backgroundEntry := func(entry domain.WorkItem) {
		item := entry.Item
		block := n.Column(c.Key("work-item:" + item.ID)).FillWidth().Gap(6).Transition(resultBlockMotion(c))
		block.Children(func() {
			if item.Presentation != "command" {
				item.ID = w.ID + "\x00" + item.ID
				v.activityItem(c, t, item, false)
				return
			}
			wrapper := n.Column(c.Key("command-content")).FillWidth().Gap(6)
			wrapper.Children(func() {
				if w.Brief == "" && item.Name != "" {
					info := conversationui.ParseToolTitle(item)
					label := info.Full()
					if label == "" {
						label = "命令"
					}
					cmd := conversationui.ToolCommand(item)
					accessibleLabel := label
					if cmd != "" && info.Verb == "" && info.CodeTarget {
						accessibleLabel = cmd
					}
					tooltip := info.Tooltip
					if tooltip == "" {
						tooltip = label
					}
					heading := n.ButtonBase(c.Key("command-heading")).AlignSelf(n.Start).MinHeight(20).Justify(n.Start).Label(accessibleLabel).Tooltip(tooltip).ContextMenu(commandCopyMenu(c, cmd))
					heading.Children(func() {
						n.Row(c).Gap(6).AlignItems(n.Baseline).Children(func() {
							cmdIcon := commandActivityIcon(cmd)
							if info.IconPresentation != "" {
								cmdIcon = activityIcon(info.IconPresentation)
							}
							transcriptSymbol(c, cmdIcon, label, n.Font{Family: t.Font, Size: transcriptCaptionSize}, t.TextMuted)
							title := n.Text(c, commandPreview(label)).Font(t.Font).FontSize(transcriptCaptionSize).FixedLineHeight(20).MinWidth(0).TextColor(toolTargetColor(t))
							if info.Verb == "" && info.CodeTarget {
								title.MaxLines(2).Ellipsis("…")
							} else {
								title.SingleLine().Ellipsis("…")
							}
						})
					})
				}
				n.Column(c).FillWidth().Gap(6).Children(func() {
					text := conversationui.CommandOutputText(item)
					if text != "" {
						resultText(c.Key("output"), text, outputColor, func(e n.Element) { e.Font(outputFont).FontSize(11).FixedLineHeight(18).Selectable() })
					}
					for i, part := range item.Parts {
						if part.Text != "" && part.Text != text {
							resultText(c.Key(fmt.Sprint("part", i)), part.Text, t.TextMuted, func(e n.Element) { e.FontSize(12).Selectable() })
						}
					}
				})
			})
		})
	}
	failure = func() {
		if u.error != "" {
			n.Text(c, u.error).FontSize(11).TextColor(t.TextMuted)
			if control(c).Padding(4, 8).Children(func() { n.Text(c, "重试").FontSize(12) }).Clicked() {
				if u.history != nil {
					v.readWorkHistory(w, u, true, u.history.before)
				} else {
					v.readSessionWork(w, u, true)
				}
			}
		}
	}
	animation := motionAnimation(c, 160*time.Millisecond)
	invalidate := c.Services().Invalidate
	if kind == "background" {
		port.Children(func() {
			n.Column(c).FillWidth().Padding(8, 12, 12, 12).Gap(12).Children(func() {
				header()
				for _, item := range detail.Items {
					backgroundEntry(item)
				}
				failure()
			})
		})
		port.DrawOver(func(_ *n.Painter, _ n.Rect) {
			u.lastY = u.scroll.Y
			if !u.following {
				return
			}
			target := u.scroll.MaxY
			if !u.placed {
				u.placed = true
				u.target = target
				if target > 0 {
					u.scroll = n.ScrollState{Handle: u.scroll.Handle, X: 0, Y: target, MaxX: u.scroll.MaxX, MaxY: u.scroll.MaxY}
					invalidate()
				}
			} else if target != u.target {
				u.target = target
				u.scroll.ScrollTo(0, target, animation)
				invalidate()
			}
		})
	} else {
		liveWork := w.Active() && v.Model.Connected && v.pendingWorkRequest(w) == nil
		childRows, replyFooters, lastReplyID := v.projectChildWorkRows(c, w, u, items, detail.History, receipts, liveWork)
		showFailure := u.error != "" && (u.history == nil || u.history.before == 0)
		// Keep offscreen history out of width reflow, and preserve a reader's
		// item anchor instead of retargeting an animated pixel offset each frame.
		u.list.FollowEnd = true
		u.list.FollowAnimation = nil
		if !v.splitRoot().resizingInspector {
			u.list.FollowAnimation = animationPointer(c, 160*time.Millisecond)
		}
		u.list.Key = func(row int) any {
			if row == 0 {
				return "header"
			}
			if row <= len(childRows) {
				return childRows[row-1].key
			}
			return "failure"
		}
		u.list.SkipAnchor = func(row int) bool {
			if row == 0 || row > len(childRows) {
				return true
			}
			r := childRows[row-1]
			return r.toolStatus || r.liveStatus
		}
		rowCount := len(childRows) + 1
		if showFailure {
			rowCount++
		}
		stage := n.Column(c.Key("work-transcript-stage:" + w.ID)).FillWidth().FillHeight().Grow(1).MinHeight(0)
		stage.Children(func() {
			port = n.List(c.Key("work-detail-output:"+w.ID), &u.list, rowCount, func(row int) {
				if row == 0 {
					bottom := float32(8)
					if len(childRows) > 0 && (w.Brief != "" || w.Title != "") && (len(items) == 0 || items[0].Item.Kind != "user") {
						bottom = 16
					}
					n.Column(c).FillWidth().Padding(8, 12, bottom, 12).Gap(8).ClipX().Children(header)
					return
				}
				if row > len(childRows) {
					n.Column(c).FillWidth().Padding(0, 12, 12, 12).Gap(8).ClipX().Children(failure)
					return
				}
				entry := childRows[row-1]
				bottom := float32(8)
				if entry.item.Kind == "user" || entry.item.Kind == "command" {
					bottom = 20
				}
				if entry.toolStatus || entry.liveStatus {
					bottom = 4
				} else if entry.toolTitle && entry.liveGroup {
					bottom = 4 + 4*entry.toolReveal
				}
				if entry.item.Kind == "assistant" && row < len(childRows) {
					next := childRows[row]
					if next.group != "" || next.liveStatus || next.item.Kind == "request" || next.item.Presentation == "compaction" || domain.ReasoningSummary(next.item) {
						bottom = v.bodyMetadataGap()
					}
				}
				if row < len(childRows) && (childRows[row].item.Kind == "user" || childRows[row].item.Kind == "command") {
					bottom = 20
				}
				if row == len(childRows) && !showFailure {
					bottom = 12
				}
				n.Column(c).FillWidth().PaddingX(12).Children(func() {
					content := n.Column(c).FillWidth().MinWidth(0).Gap(8).Padding(0, 0, bottom, 0).ClipX().Selectable()
					if entry.toolParent != "" && !entry.toolStatus {
						railX := float32(toolTimelineInset+toolGlyphSlot/2) - .5
						hasNext := row < len(childRows) && childRows[row].toolParent == entry.toolParent && !childRows[row].toolStatus
						content.Padding(0, 0, bottom, toolTimelineInset+toolGlyphSlot+toolTimelineGap).Draw(func(p *n.Painter, r n.Rect) {
							if hasNext && r.H > 20 {
								p.Fill(n.Rect{X: r.X + railX, Y: r.Y + 20, W: 1, H: r.H - 20}, t.Border, 0)
							}
						})
						if entry.opacity < 1 {
							content.Opacity(entry.opacity)
							if !v.reduceMotion {
								content.Transform(n.Translation(0, -4*(1-entry.opacity)))
							}
						}
					} else if entry.opacity < 1 && !entry.toolStatus {
						content.Opacity(entry.opacity)
					}
					content.Children(func() {
						switch {
						case entry.toolTitle:
							v.childToolGroupTitle(c, t, w, u, entry, row)
						case entry.toolStatus || entry.liveStatus:
							v.childLiveProgressLine(c, t, w, entry)
						case entry.toolParent != "":
							v.childToolTimelineItem(c, t, w, entry)
						default:
							v.childWorkEntry(c, t, w, u, entry.item, width, receipts, replyFooters, lastReplyID)
						}
					})
				})
			}).FillWidth().FillHeight().Grow(1).ScrollbarInsets(8, 0, 8, 0).Label(inspectorWorkName(kind) + "内容")
			v.workHistoryScroll(c, port, w, u, detail)
			u.following = u.list.FollowingEnd()
			if !u.following && !u.list.AtEnd() {
				v.childReturnToLatest(c, t, w, u, liveWork, animation)
			}
		})
	}
	showActions := kind == "background" || w.SourceItemID != "" || (w.CanStop && w.Active())
	if showActions {
		actionHeight := float32(28)
		actionPadBottom := float32(6)
		if kind == "background" {
			actionHeight, actionPadBottom = 36, 0
		}
		n.Row(c.Key("work-detail-actions")).FillWidth().Shrink(0).Height(actionHeight+actionPadBottom).Padding(0, 12, actionPadBottom, 12).Gap(8).AlignItems(n.Center).Children(func() {
			if w.SourceItemID != "" {
				if control(c).Padding(3, 5).Children(func() {
					inlineIconText(c, locateWorkIcon, "定位来源", n.Font{Family: t.Font, Size: 11}, 12, 5, t.TextMuted)
				}).Clicked() {
					v.locateWorkSource(c, w.SourceItemID)
				}
			}
			n.Spacer(c).Grow(1)
			if kind == "background" && !u.following && u.scroll.MaxY > 0 {
				if control(c).Padding(3, 5).Label("跟随最新输出").Children(func() {
					inlineIconText(c, workDownIcon, "最新输出", n.Font{Family: t.Font, Size: 11}, 12, 5, t.TextMuted)
				}).Clicked() {
					u.following = true
					u.target = -1
				}
			}
			if kind == "background" {
				if iconButton(c, copyReplyIcon, "复制后台输出").Clicked() {
					parts := []string{}
					for _, entry := range detail.Items {
						if entry.Item.Text != "" {
							parts = append(parts, entry.Item.Text)
						}
					}
					c.WriteClipboard(strings.Join(parts, "\n\n"))
				}
			}
			if w.CanStop && w.Active() {
				label := "停止"
				if u.stopping {
					label = "正在停止"
				}
				if control(c.Key("stop-work")).Padding(3, 6).Disabled(!v.Model.Connected || u.stopping).Label("停止" + inspectorWorkName(kind)).Children(func() {
					n.Text(c.Key("caption"), label).FontSize(11).TextColor(t.TextMuted).ContentTransition(n.ContentTransition{Animation: animationPointer(c, 120*time.Millisecond)})
				}).Clicked() {
					u.stopping = true
					sid := v.Model.SessionID
					if !v.do(app.Job{Method: "session.work.stop", Input: protocol.WorkQuery{SessionID: sid, ID: w.ID}, Apply: func(_ *app.Model, _ json.RawMessage, err error) {
						if err != nil && u.stopping {
							u.stopping = false
							u.error = err.Error()
						}
					}}) {
						u.stopping = false
					}
				}
			}
		})
	}
	if kind == "agents" {
		v.workInput(c.Key("child-input:"+w.ID), t, w, u)
	}
}

var locateWorkIcon = svg("M10 3v3M10 14v3M3 10h3M14 10h3M10 6a4 4 0 1 0 0 8 4 4 0 0 0 0-8")
var workDownIcon = svg("M10 3v13M5 11l5 5 5-5")

func (v *View) locateWorkSource(c *n.Context, id string) {
	v.workSourceTarget = v.Model.WorkKey(v.Model.SessionID, id)
	c.Services().Invalidate()
}

func (v *View) positionWorkSource(c *n.Context, state *n.ListState, rows []transcriptRow) {
	source := v.workSourceTarget
	if source.ID == "" {
		return
	}
	v.workSourceTarget = app.WorkKey{}
	if source != v.Model.WorkKey(v.Model.SessionID, source.ID) {
		return
	}
	// Resolve against the final projection, including turn receipts and local
	// rows, rather than rebuilding a second transcript with different indices.
	for i, row := range rows {
		if row.key == source.ID && row.opacity > 0 {
			state.ScrollToRowWithinContent(i+1, 112, motionAnimation(c, 240*time.Millisecond))
			return
		}
	}
	items := withOrderedGoalContinuationItems(v.Model.Details[v.Model.SessionID].Items)
	target := slices.IndexFunc(items, func(item domain.Item) bool { return item.ID == source.ID })
	if target < 0 {
		return
	}
	// A folded tool source is represented by its visible group heading.
	for i, row := range rows {
		if row.group != "" && row.opacity > 0 && row.end >= target {
			start := slices.IndexFunc(items, func(item domain.Item) bool { return item.ID == row.item.ID })
			if start >= 0 && start <= target {
				state.ScrollToRowWithinContent(i+1, 112, motionAnimation(c, 240*time.Millisecond))
				return
			}
		}
	}
}

var workBackIcon = svg("M12 4l-6 6 6 6")
