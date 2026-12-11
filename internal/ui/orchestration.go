package ui

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/conversationui"
	"shioji/internal/domain"
)

type delegatedChildHighlight struct {
	SessionID      string
	ChildID        string
	ChildSessionID string
	Sequence       uint64
	Started        time.Time
	Until          time.Time
	PendingReveal  bool
}

const (
	delegatedHighlightDuration        = 1080 * time.Millisecond
	delegatedHighlightReducedDuration = 1000 * time.Millisecond
)

// delegatedHighlightPulse computes a clean two-flash highlight envelope in [0, 1]:
// Pulse 1 (0..440ms), brief breath (440..500ms), Pulse 2 (500..1080ms).
func delegatedHighlightPulse(elapsed time.Duration) float32 {
	ms := float32(elapsed) / float32(time.Millisecond)
	switch {
	case ms < 0:
		return 0
	case ms < 130:
		return n.EaseOut(ms / 130)
	case ms < 230:
		return 1
	case ms < 440:
		return 1 - n.EaseInOut((ms-230)/210)
	case ms < 500:
		return 0
	case ms < 630:
		return n.EaseOut((ms - 500) / 130)
	case ms < 750:
		return 1
	case ms < 1080:
		return 1 - n.EaseOut((ms-750)/330)
	default:
		return 0
	}
}

// focusDelegatedChildInInspector opens (or focuses) the right inspector's
// "子 Agent" view, returns from any native subagent detail to the list, and
// scrolls + highlights the clicked orchestrated child card.
func (v *View) focusDelegatedChildInInspector(c *n.Context, ch domain.DelegatedChild) {
	m := v.Model
	sid := m.SessionID
	if sid == "" {
		return
	}
	m.Inspectors[sid] = true
	state := v.changesFor(sid)
	groups := m.InspectorLayout.Groups
	if len(groups) == 0 {
		groups = state.WorkGroups
	}
	if len(groups) == 0 {
		plan := m.Details[sid].Plan
		hasTasks := plan != nil && (len(plan.Steps) > 0 || plan.Narrative != "")
		groups = workDockGroups(m.InspectorLayout, false, hasTasks)
	}
	groups = app.CloneInspectorGroups(groups)
	foundAgents := false
	for i := range groups {
		if slices.Contains(groups[i].Views, "agents") {
			groups[i].Selected = "agents"
			foundAgents = true
		}
	}
	if !foundAgents && len(groups) > 0 {
		groups[0].Views = append(groups[0].Views, "agents")
		groups[0].Selected = "agents"
	}
	m.InspectorLayout.Groups = groups
	state.WorkGroups = app.CloneInspectorGroups(groups)

	p := v.workPanel("agents")
	p.selected = ""
	p.requested = ""

	now := c.Now()
	duration := delegatedHighlightDuration
	if c.Preferences().ReduceMotion {
		duration = delegatedHighlightReducedDuration
	}
	v.delegatedHighlightSeq++
	v.delegatedHighlight = &delegatedChildHighlight{
		SessionID:      sid,
		ChildID:        ch.ID,
		ChildSessionID: ch.SessionID,
		Sequence:       v.delegatedHighlightSeq,
		Started:        now,
		Until:          now.Add(duration),
		PendingReveal:  true,
	}
	c.AnimationFrame()
}

func (v *View) delegatedChildHighlightStrength(c *n.Context, ch domain.DelegatedChild, card n.Element) float32 {
	h := v.delegatedHighlight
	if h == nil || h.SessionID != v.Model.SessionID {
		return 0
	}
	matches := (h.ChildID != "" && ch.ID == h.ChildID) || (h.ChildSessionID != "" && ch.SessionID == h.ChildSessionID)
	if !matches {
		return 0
	}
	now := c.Now()
	reduced := c.Preferences().ReduceMotion
	if h.PendingReveal {
		card.ScrollIntoView(n.ScrollIntoViewOptions{
			Block:     n.ScrollNearest,
			Animation: animationPointer(c, 220*time.Millisecond),
		})
		h.PendingReveal = false
		h.Started = now
		if reduced {
			h.Until = now.Add(delegatedHighlightReducedDuration)
		} else {
			h.Until = now.Add(delegatedHighlightDuration)
		}
	}
	if !now.Before(h.Until) {
		v.delegatedHighlight = nil
		return 0
	}
	if reduced {
		c.After(h.Until.Sub(now))
		return 1
	}
	c.AnimationFrame()
	return delegatedHighlightPulse(now.Sub(h.Started))
}

func (v *View) delegatedHarnessLabel(ch domain.DelegatedChild) string {
	id := strings.TrimSpace(ch.ProfileID)
	if id == "" {
		id = strings.TrimSpace(ch.HarnessID)
	}
	if id != "" {
		for _, info := range v.Model.Readiness.Harnesses {
			if info.ID == id && strings.TrimSpace(info.Name) != "" {
				return strings.TrimSpace(info.Name)
			}
		}
	}
	if strings.TrimSpace(ch.Model) != "" {
		return strings.TrimSpace(ch.Model)
	}
	return strings.TrimSpace(ch.HarnessID)
}

func delegatedStatusColor(t *n.Theme, state string) n.Color {
	switch state {
	case domain.DelegatedStateRunning, domain.DelegatedStateStarting, "interim", "progress":
		return t.Success
	case domain.DelegatedStateApproval, domain.DelegatedStateWaiting, "blocked":
		return t.Warning
	case domain.DelegatedStateFailed, domain.DelegatedStateCircuitBroken:
		return t.Danger
	default:
		return t.TextMuted
	}
}

func delegatedStateLabel(state string) string {
	switch state {
	case domain.DelegatedStateStarting:
		return "启动中"
	case domain.DelegatedStateRunning:
		return "运行中"
	case "interim", "progress":
		return "进行中"
	case domain.DelegatedStateWaiting:
		return "等待中"
	case "blocked":
		return "已阻塞"
	case domain.DelegatedStateApproval:
		return "待审批"
	case domain.DelegatedStateCompleted:
		return "已完成"
	case domain.DelegatedStateFailed:
		return "失败"
	case domain.DelegatedStateStopped:
		return "已停止"
	case domain.DelegatedStateCircuitBroken:
		return "已熔断"
	default:
		return "未知"
	}
}

func delegatedPriorityRank(ch domain.DelegatedChild) int {
	switch ch.State {
	case domain.DelegatedStateApproval:
		return 0
	case domain.DelegatedStateCircuitBroken, domain.DelegatedStateFailed:
		return 1
	case domain.DelegatedStateRunning, domain.DelegatedStateStarting, domain.DelegatedStateWaiting:
		return 2
	default:
		return 3
	}
}

func delegatedIsRunning(state string) bool {
	return state == domain.DelegatedStateRunning || state == domain.DelegatedStateStarting
}

// orchActionButton renders one uniform compact button for inspector child rows
// (consistent 24px height, 11px label, 5px radius, 120ms hover transition).
func orchActionButton(c *n.Context, t *n.Theme, label string, primary, danger bool) n.Element {
	btn := control(c, 5).Height(24).PaddingX(8).Radius(5).Label(label)
	fg := t.Text
	bg := t.Background
	border := t.Border
	if primary {
		fg = t.AccentText
		bg = t.Accent
		border = t.Accent
	} else if danger {
		fg = t.Danger
	}
	if btn.Hovered() && !primary {
		bg = t.SurfaceHover
	}
	btn.Background(btn.AnimateColor("orch-btn-bg", bg, motionAnimation(c, 120*time.Millisecond))).Border(1, border)
	btn.Children(func() {
		n.Text(c, label).FontSize(11).FixedLineHeight(16).TextColor(fg).SingleLine()
	})
	return btn
}

// orderDelegatedChildren sorts children by urgency unless frozen (hover/focus
// gesture hold, inspired by Orca's useWorkerDockGestureHeld), preventing rows
// from jumping under the user's cursor while still updating row contents live.
func orderDelegatedChildren(children []domain.DelegatedChild, heldIDs []string, frozen bool) ([]domain.DelegatedChild, []string) {
	if len(children) == 0 {
		return nil, nil
	}
	if frozen && len(heldIDs) > 0 {
		byID := make(map[string]domain.DelegatedChild, len(children))
		for _, ch := range children {
			byID[ch.ID] = ch
		}
		out := make([]domain.DelegatedChild, 0, len(children))
		seen := make(map[string]bool, len(children))
		for _, id := range heldIDs {
			if ch, ok := byID[id]; ok {
				out = append(out, ch)
				seen[id] = true
			}
		}
		for _, ch := range children {
			if !seen[ch.ID] {
				out = append(out, ch)
			}
		}
		ids := make([]string, len(out))
		for i, ch := range out {
			ids[i] = ch.ID
		}
		return out, ids
	}
	sorted := append([]domain.DelegatedChild(nil), children...)
	sort.SliceStable(sorted, func(i, j int) bool {
		ri, rj := delegatedPriorityRank(sorted[i]), delegatedPriorityRank(sorted[j])
		if ri != rj {
			return ri < rj
		}
		return sorted[i].StartedAt.Before(sorted[j].StartedAt)
	})
	ids := make([]string, len(sorted))
	for i, ch := range sorted {
		ids[i] = ch.ID
	}
	return sorted, ids
}

// delegatedParentInfo resolves the parent session metadata for a delegated
// child session so the conversation toolbar can render a breadcrumb back-link.
func (v *View) delegatedParentInfo(t *n.Theme, sess domain.Session) (parentID, parentTitle string, dot n.Color, running bool, ok bool) {
	if sess.Lineage == nil || !sess.Lineage.IsDelegated() {
		return "", "", n.Color{}, false, false
	}
	parentID = sess.Lineage.ParentSessionID
	parentTitle = "父会话"
	dot = t.TextMuted
	for _, s := range v.Model.Snapshot.Sessions {
		if s.ID == parentID {
			if strings.TrimSpace(s.Title) != "" {
				parentTitle = s.Title
			}
			switch s.Status {
			case domain.ExecutionRunning, domain.ExecutionStarting:
				dot = t.Success
				running = true
			case domain.ExecutionFailed:
				dot = t.Danger
			}
			break
		}
	}
	return parentID, parentTitle, dot, running, true
}

// delegatedToolbarDetach renders the quiet "提升独立" action inside the
// conversation toolbar for an active delegated child session.
func (v *View) delegatedToolbarDetach(c *n.Context, t *n.Theme, sess domain.Session) {
	if sess.Lineage == nil || !sess.Lineage.IsDelegated() || v.Controller == nil {
		return
	}
	if ghost(c.Key("toolbar-detach"), "提升独立").Height(26).FontSize(12).Clicked() {
		ch := domain.DelegatedChild{
			DeviceID:        v.Model.Snapshot.DeviceID,
			SessionID:       sess.ID,
			ParentSessionID: sess.Lineage.ParentSessionID,
		}
		if job, err := v.Model.DetachDelegatedSessionJob(ch, sess.Revision, nil); err == nil {
			v.do(job)
		}
	}
	n.Column(c).Size(1, 14).Background(t.Border).MarginX(2)
}

// delegationGroupCard renders a compact, monochrome structured delegation group
// card inside the parent transcript. Uses AlignItems(n.Start) on multi-line
// rows so statusDot aligns optically with the first line (AGENTS.md).
func (v *View) delegationGroupCard(c *n.Context, t *n.Theme, item domain.Item) {
	group := item.DelegationGroup
	if group == nil || len(group.Children) == 0 {
		return
	}
	titleFont := n.Font{Family: t.Font, Size: 12, Weight: 600}
	n.Column(c.Key("delegation-group:"+item.ID)).FillWidth().Radius(requestRadius).Background(raised(t)).Border(1, t.Border).Padding(10, 12).Gap(8).
		Children(func() {
		n.Row(c.Key("head")).FillWidth().AlignItems(n.Center).Justify(n.SpaceBetween).Children(func() {
			n.Text(c, fmt.Sprintf("已委派 %d 个受管子会话", len(group.Children))).FontSize(12).FontWeight(500).FixedLineHeight(18).TextColor(t.Text)
			n.Text(c, "点击在右侧检查器查看").FontSize(11).FixedLineHeight(16).TextColor(t.TextMuted)
		})
		for _, ch := range group.Children {
			ch := ch
			row := n.Row(c.Key("child:"+ch.ID)).FillWidth().Radius(6).Padding(7, 9).Gap(8).AlignItems(n.Start).Border(1, t.Border).Cursor(n.CursorPointer).Label("查看受管子会话：" + ch.Title)
			bg := t.Surface
			if row.Hovered() {
				bg = t.SurfaceHover
			}
			row.Background(row.AnimateColor("row-hover", bg, motionAnimation(c, 120*time.Millisecond)))
			row.Children(func() {
				statusDot(c, ch.Title, titleFont, delegatedStatusColor(t, ch.State), delegatedIsRunning(ch.State))
				n.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
					n.Row(c).Gap(6).AlignItems(n.Baseline).Children(func() {
						n.Text(c, ch.Title).FontSize(12).FontWeight(500).FixedLineHeight(18).TextColor(t.Text).SingleLine().Ellipsis("…")
						if hLabel := v.delegatedHarnessLabel(ch); hLabel != "" {
							n.Text(c, hLabel).FontSize(11).FixedLineHeight(18).TextColor(t.TextMuted)
						}
						if ch.Remote && ch.DeviceName != "" {
							n.Text(c, ch.DeviceName).FontSize(11).FixedLineHeight(18).FontWeight(500).TextColor(t.Text)
						}
					})
					sub := strings.TrimSpace(ch.Phase)
					if ch.Branch != "" {
						if sub != "" {
							sub += " · " + ch.Branch
						} else {
							sub = ch.Branch
						}
					}
					if sub != "" {
						n.Text(c, sub).FontSize(11).FixedLineHeight(16).TextColor(t.TextMuted).SingleLine().Ellipsis("…")
					}
				})
				n.Text(c, delegatedStateLabel(ch.State)).FontSize(11).FixedLineHeight(18).TextColor(delegatedStatusColor(t, ch.State)).Shrink(0).
					ContentTransition(n.ContentTransition{Animation: animationPointer(c, 180*time.Millisecond)})
			})
			if row.Clicked() {
				v.focusDelegatedChildInInspector(c, ch)
			}
		}
	})
}

func (v *View) resolveDelegatedChild(ev domain.DelegationReportEntry) domain.DelegatedChild {
	for _, ch := range v.Model.DelegatedChildren(v.Model.SessionID) {
		if ch.SessionID == ev.ChildSessionID && (ev.DeviceID == "" || ch.DeviceID == ev.DeviceID) {
			return ch
		}
	}
	return domain.DelegatedChild{
		ParentSessionID: v.Model.SessionID,
		DeviceID:        ev.DeviceID,
		DeviceName:      ev.DeviceName,
		Remote:          ev.Remote,
		SessionID:       ev.ChildSessionID,
		Title:           ev.Title,
		HarnessID:       ev.HarnessID,
		Branch:          ev.Branch,
		State:           ev.State,
	}
}

// delegationReportDisclosure renders a coalesced delegation report (either merged
// with its auto-continue marker or standalone for an interim milestone) as one
// compact, borderless 20 DIP disclosure line. Expanding reveals a lightweight
// indented child-status timeline without repeating long summary paragraphs.
func (v *View) delegationReportDisclosure(c *n.Context, t *n.Theme, item domain.Item, wakesParent bool, transcriptAnchor ...bool) {
	rep := item.DelegationReport
	if rep == nil || len(rep.Events) == 0 {
		return
	}
	key := "delegation-report:" + v.Model.SessionID + "/" + item.ID
	collapsed := v.activityCollapsed(key)
	summary := conversationui.FormatDelegationReportSummary(rep, wakesParent, item.Name)
	fullText := summary.FullText()
	font := n.Font{Family: t.Font, Size: transcriptCaptionSize, Weight: 400}

	elemID := item.ID
	if v.toolArrivals != nil && v.toolArrivals.reportKeys[item.ID] != "" {
		elemID = v.toolArrivals.reportKeys[item.ID]
	}
	n.Column(c.Key("delegation-report:" + elemID)).FillWidth().Gap(0).Children(func() {
		heading := n.ButtonBase(c.Key("toggle")).FillWidth().Justify(n.Start).Cursor(n.CursorPointer).Label(fullText)
		ink := t.TextMuted
		if heading.Hovered() || !collapsed {
			ink = t.Text.Alpha(.84)
		}
		issueInk := ink
		switch summary.IssueTone {
		case "danger":
			issueInk = t.Danger
		case "warning":
			issueInk = t.Warning
		}
		angle := float32(-90)
		if !collapsed {
			angle = 0
		}
		heading.Children(func() {
			n.Row(c).Gap(5).AlignItems(n.Baseline).Children(func() {
				transcriptSymbol(c, transcriptAgentIcon, fullText, font, ink)
				if summary.Issue == "" {
					n.Text(c, summary.Prefix).FontSize(font.Size).FixedLineHeight(20).SingleLine().Ellipsis("…").TextColor(ink).
						ContentTransition(n.ContentTransition{Animation: animationPointer(c, 180*time.Millisecond)})
				} else {
					n.RichText(c,
						n.Span{Text: summary.Prefix, Color: ink},
						n.Span{Text: summary.Issue, Color: issueInk},
						n.Span{Text: summary.Suffix, Color: ink},
					).Font(font.Family).FontSize(font.Size).FixedLineHeight(20).SingleLine().Ellipsis("…").
						ContentTransition(n.ContentTransition{Animation: animationPointer(c, 180*time.Millisecond)})
				}
				inlineSymbol(c.Key("chev"), transcriptChevron, fullText, font, 12, subtle(t), angle).
					Transition(n.ElementTransition{Position: !c.Preferences().ReduceMotion, Duration: 180 * time.Millisecond, Ease: n.EaseOut})
			})
		})
		if heading.Clicked() {
			if list := v.lists[v.Model.SessionID]; list != nil && !list.FollowingEnd() && (len(transcriptAnchor) == 0 || transcriptAnchor[0]) {
				list.KeepRowWithinContent(v.currentTranscriptRow, heading.Bounds().Y-list.Bounds(c).Y)
			}
			collapsed = !collapsed
			v.Model.Collapsed[key] = collapsed
		}

		bodyFrame := n.Column(c.Key("body")).FillWidth().Clip()
		v.transcriptContentHeight(c, bodyFrame, !collapsed, !collapsed, 180*time.Millisecond, func() float32 {
			railX := float32(transcriptGlyphSlot)/2 - 0.5
			n.Column(c.Key("rail")).FillWidth().Padding(4, 0, 2, transcriptGlyphSlot+6).Gap(2).Draw(func(p *n.Painter, r n.Rect) {
				if r.H > 6 {
					p.Fill(n.Rect{X: r.X + railX, Y: r.Y + 4, W: 1, H: r.H - 6}, t.Border, 0)
				}
			}).Children(func() {
				rowFont := n.Font{Family: t.Font, Size: 12, Weight: 500}
				for i, ev := range rep.Events {
					ev := ev
					row := n.Row(c.Key(fmt.Sprintf("ev-%d-%s", i, ev.ChildSessionID))).FillWidth().Padding(3, 6).Radius(5).Gap(7).AlignItems(n.Baseline).Cursor(n.CursorPointer).Label("查看受管子会话：" + ev.Title)
					bg := n.Transparent
					if row.Hovered() {
						bg = t.SurfaceHover
					}
					row.Background(row.AnimateColor("ev-hover", bg, motionAnimation(c, 120*time.Millisecond)))
					row.Children(func() {
						statusDot(c, ev.Title, rowFont, delegatedStatusColor(t, ev.State), false)
						n.Text(c, ev.Title).FontSize(12).FontWeight(500).FixedLineHeight(20).TextColor(t.Text).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
						if ev.Branch != "" {
							n.Text(c, ev.Branch).Font("Menlo").FontSize(11).FixedLineHeight(20).TextColor(subtle(t)).SingleLine().Ellipsis("…").MaxWidth(160).Shrink(1)
						}
						n.Text(c, delegatedStateLabel(ev.State)).FontSize(11).FixedLineHeight(20).TextColor(delegatedStatusColor(t, ev.State)).Shrink(0)
						inlineSymbol(c.Key("go"), transcriptChevron, ev.Title, rowFont, 11, subtle(t), -90)
					})
					if row.Clicked() {
						v.focusDelegatedChildInInspector(c, v.resolveDelegatedChild(ev))
					}
				}
			})
			return 0
		})
	})
}

type orchExitingChild struct {
	child   domain.DelegatedChild
	started time.Time
	height  float32
}

type orchArrivalTracker struct {
	session     string
	arrivals    map[string]time.Time
	heights     map[string]float32
	prevOrder   []domain.DelegatedChild
	exiting     map[string]*orchExitingChild
	headerExit  time.Time
	headerH     float32
	clearing    bool
	notice      string
	noticeUntil time.Time
}

const orchRowExitDuration = 180 * time.Millisecond

// orchestratedChildrenSection renders orchestrated child sessions inside the
// existing right inspector's "子 Agent" tab, cleanly above native subagents.
// Removed/cleared rows animate real layout height and opacity out over 180ms
// EaseOut (skipping exit animation when Reduce Motion is active).
func (v *View) orchestratedChildrenSection(c *n.Context, t *n.Theme, children []domain.DelegatedChild) bool {
	host := n.Column(c.Key("orchestrated-children-host:" + v.Model.SessionID)).FillWidth()
	heldIDs := n.Local(host, "held-order", func() []string { return nil })
	tracker := n.Local(host, "arrivals", func() orchArrivalTracker { return orchArrivalTracker{} })
	now := c.Now()
	reduced := c.Preferences().ReduceMotion

	if tracker.session != v.Model.SessionID || tracker.arrivals == nil {
		tracker.session = v.Model.SessionID
		tracker.arrivals = make(map[string]time.Time, len(children))
		tracker.heights = make(map[string]float32, len(children))
		tracker.exiting = make(map[string]*orchExitingChild)
		tracker.headerExit = time.Time{}
		tracker.clearing = false
		tracker.notice = ""
		tracker.noticeUntil = time.Time{}
		for _, ch := range children {
			tracker.arrivals[ch.ID] = time.Time{} // Baseline: no entrance replay.
		}
	} else {
		present := make(map[string]bool, len(children))
		for _, ch := range children {
			present[ch.ID] = true
			if _, seen := tracker.arrivals[ch.ID]; !seen {
				tracker.arrivals[ch.ID] = now
			}
			delete(tracker.exiting, ch.ID)
		}
		// Any child present on the previous frame (same session) that disappeared
		// (e.g. cleared finished or detached) smoothly collapses out.
		if !reduced {
			for _, prev := range tracker.prevOrder {
				if !present[prev.ID] {
					if _, already := tracker.exiting[prev.ID]; !already {
						h := tracker.heights[prev.ID]
						if h <= 0 {
							h = 74
						}
						tracker.exiting[prev.ID] = &orchExitingChild{child: prev, started: now, height: h}
					}
				}
			}
			if len(tracker.prevOrder) > 0 && len(children) == 0 && tracker.headerExit.IsZero() {
				tracker.headerExit = now
			}
		} else {
			clear(tracker.exiting)
			tracker.headerExit = time.Time{}
		}
		if len(children) > 0 {
			tracker.headerExit = time.Time{}
		}
	}

	// Expire completed exit animations.
	for id, ex := range tracker.exiting {
		if reduced || now.Sub(ex.started) >= orchRowExitDuration {
			delete(tracker.exiting, id)
			delete(tracker.arrivals, id)
			delete(tracker.heights, id)
		}
	}
	if !tracker.headerExit.IsZero() && (reduced || now.Sub(tracker.headerExit) >= orchRowExitDuration) {
		tracker.headerExit = time.Time{}
	}

	if len(children) == 0 && len(tracker.exiting) == 0 && tracker.headerExit.IsZero() {
		tracker.prevOrder = nil
		*heldIDs = nil
		return false
	}

	frozen := host.Hovered()
	ordered, nextIDs := orderDelegatedChildren(children, *heldIDs, frozen)
	*heldIDs = nextIDs

	// Build unified display sequence preserving exiting items at their original
	// slot order so remaining cards glide smoothly upward without reordering jitter.
	type displayItem struct {
		child   domain.DelegatedChild
		exiting *orchExitingChild
	}
	display := make([]displayItem, 0, len(ordered)+len(tracker.exiting))
	emitted := make(map[string]bool, len(ordered)+len(tracker.exiting))
	byID := make(map[string]domain.DelegatedChild, len(ordered))
	for _, ch := range ordered {
		byID[ch.ID] = ch
	}
	if len(tracker.exiting) > 0 {
		for _, prev := range tracker.prevOrder {
			if cur, ok := byID[prev.ID]; ok {
				display = append(display, displayItem{child: cur})
				emitted[prev.ID] = true
			} else if ex, ok := tracker.exiting[prev.ID]; ok {
				display = append(display, displayItem{child: ex.child, exiting: ex})
				emitted[prev.ID] = true
			}
		}
		for _, ch := range ordered {
			if !emitted[ch.ID] {
				display = append(display, displayItem{child: ch})
				emitted[ch.ID] = true
			}
		}
		for id, ex := range tracker.exiting {
			if !emitted[id] {
				display = append(display, displayItem{child: ex.child, exiting: ex})
				emitted[id] = true
			}
		}
	} else {
		for _, ch := range ordered {
			display = append(display, displayItem{child: ch})
		}
	}
	tracker.prevOrder = append(tracker.prevOrder[:0], ordered...)

	finishedCount := 0
	for _, ch := range ordered {
		if !ch.Detached && !ch.Active() && !ch.CircuitBroken &&
			(ch.State == domain.DelegatedStateCompleted || ch.State == domain.DelegatedStateStopped) {
			finishedCount++
		}
	}

	sectionProgress := float32(1)
	if !tracker.headerExit.IsZero() && !reduced {
		p := min(1, max(0, float32(now.Sub(tracker.headerExit))/float32(orchRowExitDuration)))
		sectionProgress = 1 - n.EaseOut(p)
		if sectionProgress > 0 {
			c.AnimationFrame()
		}
	}

	titleFont := n.Font{Family: t.Font, Size: 12, Weight: 600}
	host.Children(func() {
		padY := 8 * sectionProgress
		container := n.Column(c.Key("orchestrated-children")).FillWidth().Padding(padY, 12).Gap(0)
		container.Children(func() {
			connID := v.Model.ConnectionID()
			headerWrap := n.Column(c.Key("orch-header-wrap")).FillWidth().Clip()
			if !tracker.headerExit.IsZero() {
				h := tracker.headerH
				if h <= 0 {
					h = 26
				}
				headerWrap.Height((h + 8) * sectionProgress).Opacity(sectionProgress).IgnoreInput(true)
			} else {
				headerWrap.Padding(0, 0, 8, 0)
			}
			headerWrap.Children(func() {
				hdr := n.Row(c.Key("orch-header")).FillWidth().AlignItems(n.Center).Justify(n.SpaceBetween)
				if tracker.headerExit.IsZero() {
					hdr.DrawOver(func(_ *n.Painter, r n.Rect) {
						if r.H > 0 {
							tracker.headerH = r.H
						}
					})
				}
				hdr.Children(func() {
					n.Text(c, fmt.Sprintf("受管编排子会话（%d）", len(ordered))).FontSize(11).FontWeight(500).FixedLineHeight(18).TextColor(t.TextMuted)
					if finishedCount > 0 && v.Controller != nil {
						btnLabel := fmt.Sprintf("清理已完成 (%d)", finishedCount)
						if tracker.clearing {
							btnLabel = "正在清理…"
						}
						if ghost(c.Key("clear-finished"), btnLabel).Height(22).FontSize(11).Disabled(tracker.clearing).Transition(fadeMotion(c, 180*time.Millisecond)).Clicked() {
							tracker.clearing = true
							sid := v.Model.SessionID
							v.do(v.Model.ClearFinishedDelegatedChildrenJob(connID, sid, func(res domain.OrchestrationClearFinishedResult, err error) {
								tracker.clearing = false
								if err != nil {
									v.reportFeedback(app.Feedback{ID: "orch-clear:" + sid, Title: "清理已完成子会话失败", Details: err.Error(), Kind: app.FeedbackFailure, AutoDismiss: true})
								} else if res.Message != "" {
									tracker.notice = res.Message
									tracker.noticeUntil = v.frameTime.Add(4 * time.Second)
								}
							}))
						}
					}
				})
				if tracker.notice != "" {
					if remaining := tracker.noticeUntil.Sub(now); remaining <= 0 {
						tracker.notice = ""
						tracker.noticeUntil = time.Time{}
					} else {
						c.After(remaining)
						n.Text(c.Key("orch-inline-notice"), tracker.notice).FontSize(11).FixedLineHeight(16).TextColor(t.TextMuted).Padding(4, 0, 0, 0).Transition(fadeMotion(c, 180*time.Millisecond))
					}
				}
			})

			for idx, item := range display {
				ch := item.child
				isLast := idx == len(display)-1
				rowGap := float32(8)
				if isLast {
					rowGap = 0
				}

				if ex := item.exiting; ex != nil {
					p := n.EaseOut(min(1, max(0, float32(now.Sub(ex.started))/float32(orchRowExitDuration))))
					remain := 1 - p
					if remain > 0 {
						c.AnimationFrame()
					}
					totalH := (ex.height + rowGap) * remain
					slot := n.Column(c.Key("orch-exit:"+ch.ID)).FillWidth().Height(totalH).Clip().Opacity(remain).Transform(n.Translation(0, -4*p)).IgnoreInput(true)
					slot.Children(func() {
						v.delegatedChildCard(c, t, ch, titleFont, connID, false, nil, nil)
					})
					continue
				}

				progress := float32(1)
				if at := tracker.arrivals[ch.ID]; !at.IsZero() && !reduced {
					progress = n.EaseOut(min(1, float32(now.Sub(at))/float32(orchRowExitDuration)))
					if progress < 1 {
						c.AnimationFrame()
					}
				}
				slot := n.Column(c.Key("orch-slot:"+ch.ID)).FillWidth().Padding(0, 0, rowGap, 0).Opacity(progress)
				if progress < 1 {
					slot.Transform(n.Translation(0, 4*(1-progress)))
				}
				slot.Children(func() {
					v.delegatedChildCard(c, t, ch, titleFont, connID, true, func(h float32) {
						if h > 0 {
							tracker.heights[ch.ID] = h
						}
					}, func(msg string) {
						tracker.notice = msg
						tracker.noticeUntil = v.frameTime.Add(4 * time.Second)
					})
				})
			}
		})
	})
	return true
}

func (v *View) delegatedChildCard(c *n.Context, t *n.Theme, ch domain.DelegatedChild, titleFont n.Font, connID string, interactive bool, onMeasure func(float32), onNotice func(string)) n.Element {
	_, connected := v.Model.DirectConnectionForDevice(ch.DeviceID)
	card := n.Column(c.Key("orch-row:"+ch.ID)).FillWidth().Radius(7).Padding(8, 10).Gap(5).Label("受管子会话：" + ch.Title)
	strength := float32(0)
	if interactive {
		strength = v.delegatedChildHighlightStrength(c, ch, card)
	}
	bg := t.Surface
	border := t.Border
	if strength > 0 {
		if t.Dark {
			bg = t.Surface.Mix(n.Hex("#2e2e32"), strength)
			border = t.Border.Mix(n.Hex("#686870"), strength)
		} else {
			bg = t.Surface.Mix(n.Hex("#e6e6ea"), strength)
			border = t.Border.Mix(n.Hex("#b8b8c0"), strength)
		}
	}
	card.Background(bg).Border(1, border)
	if onMeasure != nil || (t.Dark && strength > 0) {
		dark := t.Dark
		card.DrawOver(func(p *n.Painter, r n.Rect) {
			if onMeasure != nil {
				onMeasure(r.H)
			}
			if dark && strength > 0 && r.W > 16 && r.H > 16 {
				p.Fill(n.Rect{X: r.X + 7, Y: r.Y + 1, W: r.W - 14, H: 1}, n.RGBA(1, 1, 1, 0.08*strength), 0)
			}
		})
	}
	card.Children(func() {
		n.Row(c).FillWidth().AlignItems(n.Start).Justify(n.SpaceBetween).Gap(6).Children(func() {
			n.Row(c).Gap(6).AlignItems(n.Start).Grow(1).MinWidth(0).Children(func() {
				statusDot(c, ch.Title, titleFont, delegatedStatusColor(t, ch.State), delegatedIsRunning(ch.State))
				n.Text(c, ch.Title).FontSize(12).FontWeight(500).FixedLineHeight(18).TextColor(t.Text).SingleLine().Ellipsis("…")
			})
			n.Text(c, delegatedStateLabel(ch.State)).FontSize(11).FixedLineHeight(18).TextColor(delegatedStatusColor(t, ch.State)).Shrink(0).
				ContentTransition(n.ContentTransition{Animation: animationPointer(c, 180*time.Millisecond)})
		})
		meta := v.delegatedHarnessLabel(ch)
		if ch.Remote && ch.DeviceName != "" {
			meta += " · " + ch.DeviceName
		}
		if ch.Branch != "" {
			meta += " · " + ch.Branch
		}
		if meta != "" {
			n.Text(c, meta).FontSize(11).FixedLineHeight(16).TextColor(t.TextMuted).SingleLine().Ellipsis("…")
		}
		if ch.Remote && !connected {
			n.Text(c, "未连接目标设备 · 仅展示只读摘要（零越权代理）").FontSize(11).FixedLineHeight(16).TextColor(t.Warning)
		}
		n.Row(c).Wrap().Gap(6).AlignItems(n.Center).Children(func() {
			if !ch.Remote {
				if orchActionButton(c.Key("open:"+ch.ID), t, "进入会话", false, false).Clicked() && interactive {
					v.Model.SessionID = ch.SessionID
				}
			}
			if ch.CircuitBroken && v.Controller != nil {
				if orchActionButton(c.Key("reset:"+ch.ID), t, "重试", true, false).Clicked() && interactive {
					v.do(v.Model.ResetDelegatedBreakerJob(connID, ch.ParentSessionID, ch.SessionID, false, func(_ domain.DelegatedChild, err error) {
						if err != nil {
							v.reportFeedback(app.Feedback{ID: "orch-reset:" + ch.ID, Title: "重置熔断失败", Details: err.Error(), Kind: app.FeedbackFailure, AutoDismiss: true})
						}
					}))
				}
				if orchActionButton(c.Key("abandon:"+ch.ID), t, "放弃", false, true).Clicked() && interactive {
					v.do(v.Model.ResetDelegatedBreakerJob(connID, ch.ParentSessionID, ch.SessionID, true, func(_ domain.DelegatedChild, err error) {
						if err != nil {
							v.reportFeedback(app.Feedback{ID: "orch-abandon:" + ch.ID, Title: "放弃子会话失败", Details: err.Error(), Kind: app.FeedbackFailure, AutoDismiss: true})
						}
					}))
				}
			}
			if ch.Active() && v.Controller != nil {
				if orchActionButton(c.Key("stop:"+ch.ID), t, "停止", false, true).Clicked() && interactive {
					v.do(v.Model.StopDelegatedChildJob(connID, ch.ParentSessionID, ch.SessionID, false, func(err error) {
						if err != nil {
							v.reportFeedback(app.Feedback{ID: "orch-stop:" + ch.ID, Title: "停止子会话失败", Details: err.Error(), Kind: app.FeedbackFailure, AutoDismiss: true})
						}
					}))
				}
			}
			if !ch.Detached && connected && v.Controller != nil {
				if orchActionButton(c.Key("detach:"+ch.ID), t, "提升独立", false, false).Clicked() && interactive {
					if job, err := v.Model.DetachDelegatedSessionJob(ch, 0, func(_ domain.Session, err error) {
						if err != nil {
							v.reportFeedback(app.Feedback{ID: "orch-detach:" + ch.ID, Title: "提升为独立会话失败", Details: err.Error(), Kind: app.FeedbackFailure, AutoDismiss: true})
						}
					}); err == nil {
						v.do(job)
					}
				}
			}
			if !ch.Remote && ch.State == domain.DelegatedStateCompleted && ch.Isolation == domain.IsolationWorktree && ch.Branch != "" && v.Controller != nil {
				if orchActionButton(c.Key("merge:"+ch.ID), t, "合并", true, false).Clicked() && interactive {
					v.do(v.Model.MergeDelegatedWorktreeJob(connID, ch.ParentSessionID, ch.SessionID, "merge", func(res domain.OrchestrationWorktreeActionResult, err error) {
						if err != nil {
							v.reportFeedback(app.Feedback{ID: "orch-merge:" + ch.ID, Title: "合并分支失败", Details: err.Error(), Kind: app.FeedbackFailure, AutoDismiss: true})
						} else if res.Message != "" && onNotice != nil {
							onNotice(res.Message)
						}
					}))
				}
				if orchActionButton(c.Key("discard:"+ch.ID), t, "丢弃", false, false).Clicked() && interactive {
					v.do(v.Model.DiscardDelegatedWorktreeJob(connID, ch.ParentSessionID, ch.SessionID, func(res domain.OrchestrationWorktreeActionResult, err error) {
						if err != nil {
							v.reportFeedback(app.Feedback{ID: "orch-discard:" + ch.ID, Title: "丢弃 Worktree 失败", Details: err.Error(), Kind: app.FeedbackFailure, AutoDismiss: true})
						} else if res.Message != "" && onNotice != nil {
							onNotice(res.Message)
						}
					}))
				}
			}
		})
	})
	return card
}
