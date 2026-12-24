package ui

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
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
func (v *View) focusDelegatedChildInInspector(ch domain.DelegatedChild) {
	c := n.Current()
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
	v.bump(v.signals().inspectorRev, v.signals().orchestrationRev)
}

func (v *View) delegatedChildHighlightStrength(ch domain.DelegatedChild, card n.Element) func() float32 {
	c := n.Current()
	sig := v.signals()
	strengthSig := n.NewSignal(float32(0))
	var cancelTimer func()
	stopTimer := func() {
		if cancelTimer != nil {
			cancelTimer()
			cancelTimer = nil
		}
	}
	n.OnCleanup(stopTimer)

	evaluate := func() bool {
		h := v.delegatedHighlight
		if h == nil || h.SessionID != v.Model.SessionID {
			strengthSig.Set(0)
			return false
		}
		matches := (h.ChildID != "" && ch.ID == h.ChildID) || (h.ChildSessionID != "" && ch.SessionID == h.ChildSessionID)
		if !matches {
			strengthSig.Set(0)
			return false
		}
		now := c.Now()
		reduced := c.Preferences().ReduceMotion
		if h.PendingReveal {
			if card.Valid() {
				card.ScrollIntoView(n.ScrollIntoViewOptions{
					Animation: animationPointer(220 * time.Millisecond),
				})
			}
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
			strengthSig.Set(0)
			return false
		}
		if reduced {
			strengthSig.Set(1)
			stopTimer()
			cancelTimer = c.After(h.Until.Sub(now), func() {
				cancelTimer = nil
				if v.delegatedHighlight == h {
					v.delegatedHighlight = nil
				}
				strengthSig.Set(0)
			})
			return false
		}
		strengthSig.Set(delegatedHighlightPulse(now.Sub(h.Started)))
		return true
	}

	var loop *n.FrameLoop
	start := func() {
		if evaluate() {
			if loop == nil {
				loop = n.OnFrame(func(_ n.Frame) bool {
					return evaluate()
				})
			} else {
				loop.Start()
			}
		}
	}
	start()
	n.Watch(sig.orchestrationRev.Get, func(_, _ uint64) { start() })
	return strengthSig.Get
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

func delegatedStatusColor(t *n.Theme, state string) style.Color {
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
func orchActionButton(_ *n.Theme, label string, primary, danger bool) n.Element {
	fg := style.Palette.Text
	bg := style.Palette.Background
	border := style.Palette.Border
	hoverBg := style.Palette.SurfaceHover
	if primary {
		fg = style.Palette.AccentText
		bg = style.Palette.Accent
		border = style.Palette.Accent
		hoverBg = style.Palette.Accent
	} else if danger {
		fg = style.Palette.Danger
	}
	btn := control(5).Style(
		style.Height(24),
		style.Padding(0, 8, 0, 8),
		style.Radius(5),
		style.Background(bg),
		style.Hover(style.Background(hoverBg)),
		style.BorderWidth(1),
		style.BorderColor(border),
		n.Animate(&n.Transition{Animation: motionAnimation(120 * time.Millisecond), Colors: true}),
	).Label(label)
	btn.Children(func() {
		n.Text(label).Style(style.FontSize(11), style.FixedLineHeight(16), style.TextColor(fg), style.SingleLine(true))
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
func (v *View) delegatedParentInfo(t *n.Theme, sess domain.Session) (parentID, parentTitle string, dot style.Color, running bool, ok bool) {
	if sess.Lineage == nil || !sess.Lineage.IsDelegated() {
		return "", "", style.Transparent, false, false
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
func (v *View) delegatedToolbarDetach(t *n.Theme, sess domain.Session) {
	if sess.Lineage == nil || !sess.Lineage.IsDelegated() || v.Controller == nil {
		return
	}
	ghost("提升独立").Style(style.Height(26), style.FontSize(12)).OnClick(func() {
		ch := domain.DelegatedChild{
			DeviceID:        v.Model.Snapshot.DeviceID,
			SessionID:       sess.ID,
			ParentSessionID: sess.Lineage.ParentSessionID,
		}
		if job, err := v.Model.DetachDelegatedSessionJob(ch, sess.Revision, nil); err == nil {
			v.do(job)
			v.bump(v.signals().orchestrationRev)
		}
	})
	n.Column().Style(style.Width(1), style.Height(14), style.Background(style.Palette.Border), style.Margin(0, 2, 0, 2))
}

func delegatedStatusToken(state string) style.Color {
	switch state {
	case domain.DelegatedStateRunning, domain.DelegatedStateStarting, "interim", "progress":
		return style.Palette.Success
	case domain.DelegatedStateApproval, domain.DelegatedStateWaiting, "blocked":
		return style.Palette.Warning
	case domain.DelegatedStateFailed, domain.DelegatedStateCircuitBroken:
		return style.Palette.Danger
	default:
		return style.Palette.TextMuted
	}
}

func delegatedStatusDot(t *n.Theme, titleFont n.Font, child func() domain.DelegatedChild) {
	n.DynamicOn(func() string { return child().State }, func(state string) {
		statusDot(child().Title, titleFont, delegatedStatusColor(t, state), delegatedIsRunning(state))
	})
}

func delegatedStatusText(child func() domain.DelegatedChild) {
	n.Text(func() string { return delegatedStateLabel(child().State) }).Style(
		style.FontSize(11),
		style.FixedLineHeight(18),
		style.TextColor(func() style.Color { return delegatedStatusToken(child().State) }),
		style.NoShrink(true),
	).ContentTransition(n.ContentTransition{Animation: motionAnimation(180 * time.Millisecond)})
}

// delegationGroupCard renders a compact, monochrome structured delegation group
// card inside the parent transcript. Uses AlignItems(n.Start) on multi-line
// rows so statusDot aligns optically with the first line (AGENTS.md).
func (v *View) delegationGroupCard(t *n.Theme, item domain.Item) {
	group := item.DelegationGroup
	if group == nil || len(group.Children) == 0 {
		return
	}
	// The item fixes membership and order at dispatch. Status changes arrive
	// separately, even while this transcript row stays mounted.
	sid := v.Model.SessionID
	sig := v.signals()
	live := n.NewMemoFunc(func() []domain.DelegatedChild {
		sig.orchestrationRev.Get()
		return v.Model.DelegatedChildren(sid)
	}, slices.Equal)
	titleFont := n.Font{Family: t.Font, Size: 12, Weight: 600}
	n.Column().Key("delegation-group:"+item.ID).Style(
		style.Width(style.Fill),
		style.Radius(requestRadius),
		style.Background(colorRaised),
		style.BorderWidth(1),
		style.BorderColor(style.Palette.Border),
		style.Padding(10, 12),
		style.Gap(8),
	).Children(func() {
		n.Row().Key("head").Style(style.Width(style.Fill), style.Align(style.Center), style.Justify(style.SpaceBetween)).Children(func() {
			n.Textf("已委派 %d 个受管子会话", len(group.Children)).Style(style.FontSize(12), style.FontWeight(500), style.FixedLineHeight(18), style.TextColor(style.Palette.Text))
			n.Text("点击在右侧检查器查看").Style(style.FontSize(11), style.FixedLineHeight(16), style.TextColor(style.Palette.TextMuted))
		})
		for _, ch := range group.Children {
			current := n.NewMemo(func() domain.DelegatedChild {
				for _, child := range live.Get() {
					if ch.ID != "" && child.ID == ch.ID ||
						ch.SessionID != "" && child.DeviceID == ch.DeviceID && child.SessionID == ch.SessionID {
						return child
					}
				}
				// Cleared children can leave a running snapshot in history.
				fallback := ch
				if fallback.Active() && fallback.SessionID != "" {
					fallback.State, fallback.Phase = domain.DelegatedStateUnknown, ""
				}
				return fallback
			})
			row := n.Row().Key("child:"+ch.ID).Style(
				style.Width(style.Fill),
				style.Radius(6),
				style.Padding(7, 9),
				style.Gap(8),
				style.Align(style.Start),
				style.BorderWidth(1),
				style.BorderColor(style.Palette.Border),
				style.Background(style.Palette.Surface),
				style.Hover(style.Background(style.Palette.SurfaceHover)),
				style.Cursor(style.CursorPointer),
				n.Animate(&n.Transition{Animation: motionAnimation(120 * time.Millisecond), Colors: true}),
			).Label("查看受管子会话：" + ch.Title)
			row.Children(func() {
				delegatedStatusDot(t, titleFont, current.Get)
				n.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
					n.Row().Style(style.Gap(6), style.Align(style.Baseline)).Children(func() {
						n.Text(ch.Title).Style(style.FontSize(12), style.FontWeight(500), style.FixedLineHeight(18), style.TextColor(style.Palette.Text), style.SingleLine(true), style.Ellipsis("…"))
						if hLabel := v.delegatedHarnessLabel(ch); hLabel != "" {
							n.Text(hLabel).Style(style.FontSize(11), style.FixedLineHeight(18), style.TextColor(style.Palette.TextMuted))
						}
						if ch.Remote && ch.DeviceName != "" {
							n.Text(ch.DeviceName).Style(style.FontSize(11), style.FixedLineHeight(18), style.FontWeight(500), style.TextColor(style.Palette.Text))
						}
					})
					subtitle := func() string {
						child := current.Get()
						phase := strings.TrimSpace(child.Phase)
						if ch.Branch == "" {
							return phase
						}
						if phase == "" || phase == delegatedStateLabel(child.State) {
							return ch.Branch
						}
						return phase + " · " + ch.Branch
					}
					n.Show(func() bool { return subtitle() != "" }, func() {
						n.Text(subtitle).Style(style.FontSize(11), style.FixedLineHeight(16), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.Ellipsis("…"))
					})
				})
				delegatedStatusText(current.Get)
			})
			row.OnClick(func() {
				v.focusDelegatedChildInInspector(ch)
			})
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
func (v *View) delegationReportDisclosure(t *n.Theme, item domain.Item, wakesParent bool, transcriptAnchor ...bool) {
	rep := item.DelegationReport
	if rep == nil || len(rep.Events) == 0 {
		return
	}
	key := "delegation-report:" + v.Model.SessionID + "/" + item.ID
	collapsedSig := n.NewSignal(v.activityCollapsed(key))
	hoveredSig := n.NewSignal(false)
	summary := conversationui.FormatDelegationReportSummary(rep, wakesParent, item.Name)
	fullText := summary.FullText()
	font := n.Font{Family: t.Font, Size: transcriptCaptionSize, Weight: 400}

	elemID := item.ID
	if v.toolArrivals != nil && v.toolArrivals.reportKeys[item.ID] != "" {
		elemID = v.toolArrivals.reportKeys[item.ID]
	}
	inkOf := func() style.Color {
		if hoveredSig.Get() || !collapsedSig.Get() {
			return style.Palette.Text.Alpha(.84)
		}
		return style.Palette.TextMuted
	}
	issueInkOf := func() style.Color {
		switch summary.IssueTone {
		case "danger":
			return style.Palette.Danger
		case "warning":
			return style.Palette.Warning
		default:
			return inkOf()
		}
	}

	n.Column().Key("delegation-report:"+elemID).Style(style.Width(style.Fill), style.Gap(0)).Children(func() {
		var heading n.Element
		heading = n.ButtonBase().Ref(&heading).Key("toggle").
			Style(style.Width(style.Fill), style.MinHeight(conversationui.ActivityLineHeight), style.Justify(style.Start), style.Cursor(style.CursorPointer)).
			Label(fullText).
			OnHover(func(in bool) { hoveredSig.Set(in) })
		heading.Children(func() {
			n.Row().Style(style.MinWidth(0), style.Shrink(1), style.Gap(toolSummaryGap), style.Align(style.Baseline)).Children(func() {
				transcriptSymbol(transcriptAgentIcon, fullText, font, t.TextMuted)
				if summary.Issue == "" {
					n.Text(summary.Prefix).Style(style.FontSize(font.Size), style.FixedLineHeight(conversationui.ActivityLineHeight), style.MinWidth(0), style.Shrink(1), style.SingleLine(true), style.Ellipsis("…"), style.TextColor(inkOf)).
						ContentTransition(n.ContentTransition{Animation: motionAnimation(180 * time.Millisecond)})
				} else {
					n.RichText(func() {
						n.Text(summary.Prefix).Style(style.TextColor(inkOf))
						n.Text(summary.Issue).Style(style.TextColor(issueInkOf))
						n.Text(summary.Suffix).Style(style.TextColor(inkOf))
					}).Style(style.Font(font.Family), style.FontSize(font.Size), style.FixedLineHeight(conversationui.ActivityLineHeight), style.MinWidth(0), style.Shrink(1), style.SingleLine(true), style.Ellipsis("…")).
						ContentTransition(n.ContentTransition{Animation: motionAnimation(180 * time.Millisecond)})
				}
				inlineSymbolRotated(transcriptChevron, fullText, font, conversationui.ActivityChevronSize, subtle(t), motionAnimation(180*time.Millisecond), func() float32 {
					if collapsedSig.Get() {
						return -90
					}
					return 0
				})
			})
		})
		listRow := v.currentTranscriptRow
		heading.OnClick(func() {
			if list := v.lists[v.Model.SessionID]; list != nil && list.el != nil && !list.FollowingEnd() && (len(transcriptAnchor) == 0 || transcriptAnchor[0]) {
				list.KeepRowWithinContent(listRow.Index(), heading.Bounds().Y-list.el.Bounds().Y)
			}
			next := !collapsedSig.Peek()
			collapsedSig.Set(next)
			v.Model.SetCollapsed(key, next)
		})

		bodyFrame := n.Column().Key("body").Style(style.Width(style.Fill), style.Overflow(style.Clip))
		v.transcriptContentHeight(bodyFrame, func() bool { return !collapsedSig.Get() }, !collapsedSig.Peek(), 180*time.Millisecond, func() {
			railX := float32(transcriptGlyphSlot)/2 - 0.5
			n.Column().Key("rail").Style(style.Width(style.Fill), style.Padding(4, 0, 2, transcriptGlyphSlot+toolSummaryGap), style.Gap(2)).Draw(func(p *n.Painter, r n.Rect) {
				if r.H > 6 {
					p.Fill(n.Rect{X: r.X + railX, Y: r.Y + 4, W: 1, H: r.H - 6}, p.Theme().Border, 0)
				}
			}).Children(func() {
				rowFont := n.Font{Family: t.Font, Size: 12, Weight: 500}
				for i, ev := range rep.Events {
					ev := ev
					row := n.Row().Key(fmt.Sprintf("ev-%d-%s", i, ev.ChildSessionID)).Style(
						style.Width(style.Fill),
						style.Padding(3, 6),
						style.Radius(5),
						style.Gap(7),
						style.Align(style.Baseline),
						style.Background(style.Transparent),
						style.Hover(style.Background(style.Palette.SurfaceHover)),
						style.Cursor(style.CursorPointer),
						n.Animate(&n.Transition{Animation: motionAnimation(120 * time.Millisecond), Colors: true}),
					).Label("查看受管子会话：" + ev.Title)
					row.Children(func() {
						statusDot(ev.Title, rowFont, delegatedStatusColor(t, ev.State), false)
						n.Text(ev.Title).Style(style.FontSize(12), style.FontWeight(500), style.FixedLineHeight(20), style.TextColor(style.Palette.Text), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))
						if ev.Branch != "" {
							n.Text(ev.Branch).Style(style.Font("Menlo"), style.FontSize(11), style.FixedLineHeight(20), style.TextColor(colorSubtle), style.SingleLine(true), style.Ellipsis("…"), style.MaxWidth(160), style.Shrink(1))
						}
						n.Text(delegatedStateLabel(ev.State)).Style(style.FontSize(11), style.FixedLineHeight(20), style.TextColor(delegatedStatusToken(ev.State)), style.NoShrink(true))
						inlineSymbol(transcriptChevron, ev.Title, rowFont, 11, subtle(t), -90)
					})
					row.OnClick(func() {
						v.focusDelegatedChildInInspector(v.resolveDelegatedChild(ev))
					})
				}
			})
		})
	})
}

const orchRowExitDuration = 180 * time.Millisecond

// orchestratedChildrenSection renders orchestrated child sessions inside the
// existing right inspector's "子 Agent" tab, cleanly above native subagents.
// Removed/cleared rows animate real layout height and opacity out over 180ms
// EaseOut (skipping exit animation when Reduce Motion is active).
func (v *View) orchestratedChildrenSection(t *n.Theme, children []domain.DelegatedChild) bool {
	c := n.Current()
	sig := v.signals()
	sid := v.Model.SessionID

	currentChildren := func() []domain.DelegatedChild {
		_ = sig.orchestrationRev.Get()
		if cur := v.Model.DelegatedChildren(sid); len(cur) > 0 || sid != "" {
			return cur
		}
		return children
	}
	if len(children) == 0 && len(v.Model.DelegatedChildren(sid)) == 0 {
		return false
	}

	hoveredSig := n.NewSignal(false)
	clearingSig := n.NewSignal(false)
	noticeSig := n.NewSignal("")
	var heldIDs []string
	var noticeCancel func()
	stopNotice := func() {
		if noticeCancel != nil {
			noticeCancel()
			noticeCancel = nil
		}
	}
	n.OnCleanup(stopNotice)
	showNotice := func(msg string) {
		noticeSig.Set(msg)
		stopNotice()
		if msg != "" {
			noticeCancel = c.After(4*time.Second, func() {
				noticeCancel = nil
				noticeSig.Set("")
			})
		}
	}

	orderedMemo := n.NewMemoFunc(func() []domain.DelegatedChild {
		list := currentChildren()
		if len(list) == 0 && len(children) > 0 && v.Model.SessionID == "" {
			list = children
		}
		ordered, nextIDs := orderDelegatedChildren(list, heldIDs, hoveredSig.Get())
		heldIDs = nextIDs
		return ordered
	}, func(_, _ []domain.DelegatedChild) bool { return false })

	childIDs := func() []string {
		list := orderedMemo.Get()
		ids := make([]string, len(list))
		for i, ch := range list {
			ids[i] = ch.ID
		}
		return ids
	}

	finishedCountOf := func() int {
		count := 0
		for _, ch := range orderedMemo.Get() {
			if !ch.Detached && !ch.Active() && !ch.CircuitBroken &&
				(ch.State == domain.DelegatedStateCompleted || ch.State == domain.DelegatedStateStopped) {
				count++
			}
		}
		return count
	}

	titleFont := n.Font{Family: t.Font, Size: 12, Weight: 600}
	host := n.Column().Key("orchestrated-children-host:" + sid).Style(style.Width(style.Fill)).OnHover(func(in bool) { hoveredSig.Set(in) })
	host.Children(func() {
		n.Show(func() bool { return len(orderedMemo.Get()) > 0 }, func() {
			connID := v.Model.ConnectionID()
			n.Column().Key("orchestrated-children").Style(
				style.Width(style.Fill),
				style.Padding(8, 12),
				style.Gap(8),
				disclosureStyle(orchRowExitDuration),
			).Children(func() {
				n.Column().Key("orch-header-wrap").Style(style.Width(style.Fill), style.Overflow(style.Clip)).Children(func() {
					n.Row().Key("orch-header").Style(style.Width(style.Fill), style.Align(style.Center), style.Justify(style.SpaceBetween)).Children(func() {
						n.Text(func() string { return fmt.Sprintf("受管编排子会话（%d）", len(orderedMemo.Get())) }).Style(style.FontSize(11), style.FontWeight(500), style.FixedLineHeight(18), style.TextColor(style.Palette.TextMuted))
						n.Show(func() bool { return finishedCountOf() > 0 && v.Controller != nil }, func() {
							controlFeedback(n.Button(func() string {
								if clearingSig.Get() {
									return "正在清理…"
								}
								return fmt.Sprintf("清理已完成 (%d)", finishedCountOf())
							}), n.Untrack(c.Theme).Radius).Style(
								style.FontWeight(400),
								style.Justify(style.Start),
								style.Background(style.Transparent),
								style.BorderWidth(0),
								style.BorderColor(style.Transparent),
								style.Height(22),
								style.FontSize(11),
								fadeStyle(180*time.Millisecond),
							).Disabled(clearingSig.Get).OnClick(func() {
								clearingSig.Set(true)
								curSid := v.Model.SessionID
								v.do(v.Model.ClearFinishedDelegatedChildrenJob(connID, curSid, func(res domain.OrchestrationClearFinishedResult, err error) {
									v.post(func() {
										clearingSig.Set(false)
										if err != nil {
											v.reportFeedback(app.Feedback{ID: "orch-clear:" + curSid, Title: "清理已完成子会话失败", Details: err.Error(), Kind: app.FeedbackFailure, AutoDismiss: true})
										} else if res.Message != "" {
											showNotice(res.Message)
										}
									})
								}))
							})
						})
					})
					n.Show(func() bool { return noticeSig.Get() != "" }, func() {
						n.Text(noticeSig.Get).Key("orch-inline-notice").Style(
							style.FontSize(11),
							style.FixedLineHeight(16),
							style.TextColor(style.Palette.TextMuted),
							style.Padding(4, 0, 0, 0),
							fadeStyle(180*time.Millisecond),
						)
					})
				})

				n.For(childIDs, func(id string) string { return id }, func(chID string) {
					var lastChild domain.DelegatedChild
					childOf := func() domain.DelegatedChild {
						for _, ch := range orderedMemo.Get() {
							if ch.ID == chID {
								lastChild = ch
								return ch
							}
						}
						if lastChild.ID != "" {
							return lastChild
						}
						return domain.DelegatedChild{ID: chID}
					}
					lastChild = n.Untrack(childOf)
					slot := n.Column().Key("orch-slot:"+chID).Style(
						style.Width(style.Fill),
						style.Overflow(style.Clip),
						style.Enter(style.Collapse(true), style.Y(4), style.Opacity(0)),
						style.Exit(style.Collapse(true), style.Y(-4), style.Opacity(0)),
						n.Animate(&n.Transition{
							Animation: motionAnimation(orchRowExitDuration),
							Size:      true,
							Position:  !n.Untrack(c.Preferences).ReduceMotion,
							Pose:      true,
							Opacity:   true,
						}),
					)
					slot.Children(func() {
						v.delegatedChildCard(t, childOf, titleFont, connID, true, showNotice)
					})
				})
			})
		})
	})
	return true
}

func (v *View) delegatedChildCard(t *n.Theme, childFn func() domain.DelegatedChild, titleFont n.Font, connID string, interactive bool, onNotice func(string)) n.Element {
	sig := v.signals()
	initCh := childFn()
	var card n.Element
	card = n.Column().Ref(&card).Key("orch-row:"+initCh.ID).Style(
		style.Width(style.Fill),
		style.Radius(7),
		style.Padding(8, 10),
		style.Gap(5),
		style.BorderWidth(1),
	).Label(func() string { return "受管子会话：" + childFn().Title })

	var strengthOf func() float32
	if interactive {
		strengthOf = v.delegatedChildHighlightStrength(initCh, card)
	} else {
		strengthOf = func() float32 { return 0 }
	}
	card.Style(
		style.Background(func() style.Color {
			st := strengthOf()
			th := n.Current().Theme()
			if st <= 0 {
				return th.Surface
			}
			if th.Dark {
				return th.Surface.Mix(style.Hex("#2e2e32"), st)
			}
			return th.Surface.Mix(style.Hex("#e6e6ea"), st)
		}),
		style.BorderColor(func() style.Color {
			st := strengthOf()
			th := n.Current().Theme()
			if st <= 0 {
				return th.Border
			}
			if th.Dark {
				return th.Border.Mix(style.Hex("#686870"), st)
			}
			return th.Border.Mix(style.Hex("#b8b8c0"), st)
		}),
	)
	card.DrawOver(func(p *n.Painter, r n.Rect) {
		st := strengthOf()
		if p.Theme().Dark && st > 0 && r.W > 16 && r.H > 16 {
			p.Fill(n.Rect{X: r.X + 7, Y: r.Y + 1, W: r.W - 14, H: 1}, style.RGBA(1, 1, 1, 0.08*st), 0)
		}
	})

	connectedOf := func() bool {
		ch := childFn()
		_, connected := v.Model.DirectConnectionForDevice(ch.DeviceID)
		return connected
	}

	card.Children(func() {
		n.Row().Style(style.Width(style.Fill), style.Align(style.Start), style.Justify(style.SpaceBetween), style.Gap(6)).Children(func() {
			n.Row().Style(style.Gap(6), style.Align(style.Start), style.Grow(1), style.MinWidth(0)).Children(func() {
				delegatedStatusDot(t, titleFont, childFn)
				n.Text(func() string { return childFn().Title }).Style(style.FontSize(12), style.FontWeight(500), style.FixedLineHeight(18), style.TextColor(style.Palette.Text), style.SingleLine(true), style.Ellipsis("…"))
			})
			delegatedStatusText(childFn)
		})

		metaOf := func() string {
			ch := childFn()
			meta := v.delegatedHarnessLabel(ch)
			if ch.Remote && ch.DeviceName != "" {
				meta += " · " + ch.DeviceName
			}
			if ch.Branch != "" {
				meta += " · " + ch.Branch
			}
			return meta
		}
		n.Show(func() bool { return metaOf() != "" }, func() {
			n.Text(metaOf).Style(style.FontSize(11), style.FixedLineHeight(16), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.Ellipsis("…"))
		})
		n.Show(func() bool { return childFn().Remote && !connectedOf() }, func() {
			n.Text("未连接目标设备 · 仅展示只读摘要（零越权代理）").Style(style.FontSize(11), style.FixedLineHeight(16), style.TextColor(style.Palette.Warning))
		})

		n.Row().Style(style.Wrap(true), style.Gap(6), style.Align(style.Center)).Children(func() {
			n.Show(func() bool { return !childFn().Remote }, func() {
				orchActionButton(t, "进入会话", false, false).OnClick(func() {
					if interactive {
						v.Model.SessionID = childFn().SessionID
						v.Sync()
					}
				})
			})
			n.Show(func() bool { return childFn().CircuitBroken && v.Controller != nil }, func() {
				orchActionButton(t, "重试", true, false).OnClick(func() {
					if !interactive {
						return
					}
					ch := childFn()
					v.do(v.Model.ResetDelegatedBreakerJob(connID, ch.ParentSessionID, ch.SessionID, false, func(_ domain.DelegatedChild, err error) {
						if err != nil {
							v.post(func() {
								v.reportFeedback(app.Feedback{ID: "orch-reset:" + ch.ID, Title: "重置熔断失败", Details: err.Error(), Kind: app.FeedbackFailure, AutoDismiss: true})
							})
						}
					}))
				})
				orchActionButton(t, "放弃", false, true).OnClick(func() {
					if !interactive {
						return
					}
					ch := childFn()
					v.do(v.Model.ResetDelegatedBreakerJob(connID, ch.ParentSessionID, ch.SessionID, true, func(_ domain.DelegatedChild, err error) {
						if err != nil {
							v.post(func() {
								v.reportFeedback(app.Feedback{ID: "orch-abandon:" + ch.ID, Title: "放弃子会话失败", Details: err.Error(), Kind: app.FeedbackFailure, AutoDismiss: true})
							})
						}
					}))
				})
			})
			n.Show(func() bool { return childFn().Active() && v.Controller != nil }, func() {
				orchActionButton(t, "停止", false, true).OnClick(func() {
					if !interactive {
						return
					}
					ch := childFn()
					v.do(v.Model.StopDelegatedChildJob(connID, ch.ParentSessionID, ch.SessionID, false, func(err error) {
						if err != nil {
							v.post(func() {
								v.reportFeedback(app.Feedback{ID: "orch-stop:" + ch.ID, Title: "停止子会话失败", Details: err.Error(), Kind: app.FeedbackFailure, AutoDismiss: true})
							})
						}
					}))
				})
			})
			n.Show(func() bool { return !childFn().Detached && connectedOf() && v.Controller != nil }, func() {
				orchActionButton(t, "提升独立", false, false).OnClick(func() {
					if !interactive {
						return
					}
					ch := childFn()
					if job, err := v.Model.DetachDelegatedSessionJob(ch, 0, func(_ domain.Session, err error) {
						if err != nil {
							v.post(func() {
								v.reportFeedback(app.Feedback{ID: "orch-detach:" + ch.ID, Title: "提升为独立会话失败", Details: err.Error(), Kind: app.FeedbackFailure, AutoDismiss: true})
							})
						}
					}); err == nil {
						v.do(job)
						v.bump(sig.orchestrationRev)
					}
				})
			})
			n.Show(func() bool {
				ch := childFn()
				return !ch.Remote && ch.State == domain.DelegatedStateCompleted && ch.Isolation == domain.IsolationWorktree && ch.Branch != "" && v.Controller != nil
			}, func() {
				orchActionButton(t, "合并", true, false).OnClick(func() {
					if !interactive {
						return
					}
					ch := childFn()
					v.do(v.Model.MergeDelegatedWorktreeJob(connID, ch.ParentSessionID, ch.SessionID, "merge", func(res domain.OrchestrationWorktreeActionResult, err error) {
						v.post(func() {
							if err != nil {
								v.reportFeedback(app.Feedback{ID: "orch-merge:" + ch.ID, Title: "合并分支失败", Details: err.Error(), Kind: app.FeedbackFailure, AutoDismiss: true})
							} else if res.Message != "" && onNotice != nil {
								onNotice(res.Message)
							}
						})
					}))
				})
				orchActionButton(t, "丢弃", false, false).OnClick(func() {
					if !interactive {
						return
					}
					ch := childFn()
					v.do(v.Model.DiscardDelegatedWorktreeJob(connID, ch.ParentSessionID, ch.SessionID, func(res domain.OrchestrationWorktreeActionResult, err error) {
						v.post(func() {
							if err != nil {
								v.reportFeedback(app.Feedback{ID: "orch-discard:" + ch.ID, Title: "丢弃 Worktree 失败", Details: err.Error(), Kind: app.FeedbackFailure, AutoDismiss: true})
							} else if res.Message != "" && onNotice != nil {
								onNotice(res.Message)
							}
						})
					}))
				})
			})
		})
	})
	return card
}
