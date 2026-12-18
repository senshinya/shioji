package ui

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"shioji/internal/app"
	"shioji/internal/conversationui"
	"shioji/internal/domain"
	"shioji/internal/protocol"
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
	streamSigs        map[string]*streamItemSignals
	mountedStreams    map[string]bool
	streamEpoch       string
	latestOrder       int64
	phase             workReadPhase
	error             string
	epoch, source     string
	generation        uint64
	list              *transcriptList
	scroll            *n.ScrollState
	following, placed bool
	target            float32
	lastY             float32
	stopping          bool
	markdown          markdown.Options
	markdownTheme     markdown.Theme
	toolMotions       map[string]*toolDisclosureMotion
	toolCounts        map[string]*conversationui.IndicatorCount
	savedAnchorRow    int
	savedAnchorSet    bool
}

func (u *workDetailUI) ensureList() *transcriptList {
	if u.list == nil {
		u.list = newTranscriptList()
	}
	return u.list
}

func (u *workDetailUI) ensureScroll() *n.ScrollState {
	if u.scroll == nil {
		u.scroll = n.NewScrollState()
	}
	return u.scroll
}

func (u *workDetailUI) streamSig(id, text string, done bool) *streamItemSignals {
	if u.streamSigs == nil {
		u.streamSigs = map[string]*streamItemSignals{}
	}
	sig := u.streamSigs[id]
	if sig == nil {
		sig = &streamItemSignals{
			text: n.NewSignal(text),
			done: n.NewSignal(done),
		}
		u.streamSigs[id] = sig
		return sig
	}
	if sig.text.Peek() != text || sig.done.Peek() != done {
		type streamState struct {
			text string
			done bool
		}
		target := streamState{text: text, done: done}
		n.Watch(func() streamState { return target }, func(next, _ streamState) {
			if sig.text.Peek() != next.text {
				sig.text.Set(next.text)
			}
			if sig.done.Peek() != next.done {
				sig.done.Set(next.done)
			}
		})
	}
	return sig
}

type workPanelUI struct {
	selected, requested, scopeInput, scopeTurn string
	arrivals                                   map[string]time.Time
	rowHeights                                 map[string]*n.Animated
	durationAnchors                            map[string]*workDurationAnchor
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
			p.arrivals, p.rowHeights, p.durationAnchors = nil, nil, nil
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
func (v *View) workStatus(t *n.Theme, w domain.WorkActivity, label string, font n.Font) {
	if r := v.pendingWorkRequest(w); r != nil {
		icon := questionIcon
		if r.Kind == "approval" || r.Kind == "permissions" {
			icon = shieldIcon
		}
		taskStatusSymbol(icon, label, font, style.Palette.TextMuted).Key("work-status")
	} else if w.Active() {
		transcriptStatusDot(label, font, style.Palette.Success, true).Key("work-status")
	} else if w.State == "completed" || w.State == "stopped" {
		taskStatusSymbol(check, label, font, style.Palette.TextMuted).Key("work-status")
	} else {
		transcriptStatusDot(label, font, style.Palette.TextMuted, false).Key("work-status")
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

func (p *workPanelUI) workLiveOrigin(w domain.WorkActivity) (time.Time, bool) {
	return p.workLiveOriginAt(w, n.Current().Now())
}

func (p *workPanelUI) workLiveOriginAt(w domain.WorkActivity, now time.Time) (time.Time, bool) {
	if !w.Active() {
		return time.Time{}, false
	}
	if w.StartedAt != nil && !w.StartedAt.IsZero() {
		return *w.StartedAt, true
	}
	if w.DurationMS != nil {
		if p.durationAnchors == nil {
			p.durationAnchors = map[string]*workDurationAnchor{}
		}
		anchor := p.durationAnchors[w.ID]
		if anchor == nil {
			anchor = &workDurationAnchor{}
			p.durationAnchors[w.ID] = anchor
		}
		if anchor.observedAt.IsZero() || anchor.id != w.ID || anchor.durationMS != *w.DurationMS {
			*anchor = workDurationAnchor{id: w.ID, durationMS: *w.DurationMS, observedAt: now}
		}
		return anchor.observedAt.Add(-time.Duration(max(anchor.durationMS, int64(0))) * time.Millisecond), true
	}
	return time.Time{}, false
}

// Keep the existing recency order among siblings and show an orphan as a
// root when its parent is outside the current history window.
func workTree(works []domain.WorkActivity) ([]domain.WorkActivity, map[string]int) {
	children := make(map[string][]domain.WorkActivity)
	present := make(map[string]bool, len(works))
	for _, w := range works {
		present[w.ID] = true
		if w.ParentID != "" {
			children[w.ParentID] = append(children[w.ParentID], w)
		}
	}
	if len(children) == 0 {
		return works, nil
	}
	ordered := make([]domain.WorkActivity, 0, len(works))
	depths := make(map[string]int, len(works))
	var visit func(domain.WorkActivity, int)
	visit = func(w domain.WorkActivity, depth int) {
		if _, seen := depths[w.ID]; seen {
			return
		}
		depths[w.ID] = depth
		ordered = append(ordered, w)
		for _, child := range children[w.ID] {
			visit(child, depth+1)
		}
	}
	for _, w := range works {
		if !present[w.ParentID] {
			visit(w, 0)
		}
	}
	// Malformed cycles must not hide rows or prevent navigation.
	if len(ordered) < len(works) {
		for _, w := range works {
			visit(w, 0)
		}
	}
	return ordered, depths
}

func (v *View) sessionWorkBody(t *n.Theme, kind string, all []domain.WorkActivity, width float32) {
	c := n.Current()
	p := v.workPanel(kind)
	sourceKind := "agent"
	if kind == "background" {
		sourceKind = "background"
	}
	type bodySnap struct {
		depths   map[string]int
		works    []domain.WorkActivity
		selected domain.WorkActivity
		tabKey   string
		tabIdx   int
	}
	readSnap := func() bodySnap {
		_ = v.signals().orchestrationRev.Get()
		_ = v.signals().inspectorRev.Get()
		_ = v.signals().requestsRev.Get()
		_ = v.signals().devicesRev.Get()
		_ = v.signals().composerRev.Get()
		_ = v.transcriptRev(v.Model.SessionID).Get()
		p = v.workPanel(kind)
		source := all
		if detail := v.Model.Details[v.Model.SessionID]; source == nil || (len(detail.Works) > 0 && (currentWorkScope(detail).turn != "" || currentWorkScope(detail).position >= 0)) {
			source = visibleSessionWorks(detail, domain.SessionWorks(detail))
		}
		works := make([]domain.WorkActivity, 0, len(source))
		var selected domain.WorkActivity
		for _, w := range source {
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
		if p.selected != "" {
			return bodySnap{works: works, selected: selected, tabKey: "detail:" + p.selected, tabIdx: 1}
		}
		works, depths := workTree(works)
		return bodySnap{works: works, depths: depths, tabKey: "list", tabIdx: 0}
	}
	snapMemo := n.NewMemoFunc(readSnap, func(_, _ bodySnap) bool { return false })
	configurationTabPanel(func() (string, int) {
		snap := snapMemo.Get()
		return snap.tabKey, snap.tabIdx
	}, configurationPanelFill, func(tabKey string) {
		if strings.HasPrefix(tabKey, "detail:") {
			snap := n.Untrack(snapMemo.Get)
			v.sessionWorkDetail(t, kind, p, snap.selected, width)
			return
		}
		if kind == "agents" {
			scroll := n.ScrollView().Key("orch-scroll").Style(
				style.Width(style.Fill),
				style.MinHeight(0),
				style.MaxHeight(func() style.Length {
					if len(snapMemo.Get().works) == 0 {
						return style.Auto
					}
					return style.Px(280)
				}),
				style.Grow(func() float32 {
					if len(snapMemo.Get().works) == 0 {
						return 1
					}
					return 0
				}),
			).Label("受管编排子会话列表")
			scroll.Children(func() {
				orchestratedVisible := v.orchestratedChildrenSection(t, v.Model.DelegatedChildren(v.Model.SessionID))
				n.Show(func() bool {
					return len(snapMemo.Get().works) == 0 && !orchestratedVisible && len(v.Model.DelegatedChildren(v.Model.SessionID)) == 0
				}, func() {
					n.Text("暂无子 Agent").Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.Padding(12))
				})
			})
		}
		n.Show(func() bool {
			return len(snapMemo.Get().works) > 0 && v.Model.Details[v.Model.SessionID].WorksTruncated
		}, func() {
			n.Text("仅显示最近的工作记录").Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted), style.Padding(4, 12))
		})
		n.Show(func() bool { return kind != "agents" && len(snapMemo.Get().works) == 0 }, func() {
			label := "暂无子 Agent"
			if kind == "background" {
				label = "暂无后台任务"
			}
			n.Text(label).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.Padding(12))
		})
		n.Show(func() bool { return len(snapMemo.Get().works) > 0 }, func() {
			initWorks := n.Untrack(snapMemo.Get).works
			if p.arrivals == nil {
				p.arrivals = map[string]time.Time{}
				for _, w := range initWorks {
					p.arrivals[w.ID] = time.Time{}
				}
			} else {
				for _, w := range initWorks {
					if _, seen := p.arrivals[w.ID]; !seen {
						p.arrivals[w.ID] = c.Now()
					}
				}
			}
			if p.rowHeights == nil {
				p.rowHeights = map[string]*n.Animated{}
			}
			workIDsFn := func() []string {
				ws := snapMemo.Get().works
				if p.arrivals == nil {
					p.arrivals = map[string]time.Time{}
				}
				ids := make([]string, len(ws))
				for i, w := range ws {
					ids[i] = w.ID
					if _, seen := p.arrivals[w.ID]; !seen {
						p.arrivals[w.ID] = c.Now()
					}
				}
				return ids
			}
			n.List(workIDsFn, func(id string) string { return id }, func(wID string, _ n.ListRow) {
				currentWork := func() domain.WorkActivity {
					for _, item := range snapMemo.Get().works {
						if item.ID == wID {
							return item
						}
					}
					return domain.WorkActivity{ID: wID, Kind: sourceKind}
				}
				w := n.Untrack(currentWork)
				initialProgress := float32(1)
				at := p.arrivals[wID]
				animatingArrival := !at.IsZero() && !n.Untrack(c.Preferences).ReduceMotion
				if animatingArrival {
					initialProgress = n.EaseOut(min(1, float32(c.Now().Sub(at))/float32(180*time.Millisecond)))
				}
				progressSig := n.NewSignal(initialProgress)
				if animatingArrival && initialProgress < 1 {
					n.OnFrame(func(f n.Frame) bool {
						next := n.EaseOut(min(1, float32(f.Now.Sub(at))/float32(180*time.Millisecond)))
						progressSig.Set(next)
						return next < 1
					})
				}
				previewMemo := n.NewMemo(func() string {
					cur := currentWork()
					pending := v.pendingWorkRequest(cur)
					preview := cur.Latest
					if pending != nil {
						preview = pending.Text
						if len(pending.Questions) > 0 {
							preview = pending.Questions[0].Text
						}
					} else if cur.Kind == "background" {
						preview = ""
					}
					telemetry := workTelemetrySummary(cur)
					preview = strings.TrimSpace(preview)
					if preview == "" {
						preview = telemetry
					} else if telemetry != "" && pending == nil {
						preview = telemetry + " · " + preview
					}
					return preview
				})
				targetHeightFor := func(preview string) float32 {
					if preview != "" {
						return 56
					}
					return 36
				}
				initPreview := n.Untrack(previewMemo.Get)
				height := targetHeightFor(initPreview)
				heightAnim := n.NewAnimated(height, motionAnimation(180*time.Millisecond))
				n.Watch(previewMemo.Get, func(next, _ string) {
					target := targetHeightFor(next)
					if heightAnim.Target() != target {
						heightAnim.Animate(target, motionAnimation(180*time.Millisecond))
					}
				})
				row := control(5).Style(
					style.Width(style.Fill),
					style.Align(style.Start),
					style.Opacity(progressSig.Get),
					style.Overflow(style.Clip),
					style.Padding(func() style.Edges { return style.Pad(8, 6, 8, 6+12*float32(min(4, snapMemo.Get().depths[wID]))) }),
					style.Height(func() style.Length { return style.Px(heightAnim.Get() * progressSig.Get()) }),
				).Label(func() string {
					return "查看" + inspectorWorkName(kind) + "：" + currentWork().Title
				})
				row.Children(func() {
					n.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Start)).Children(func() {
						type workStatusKey struct {
							state       string
							pendingID   string
							pendingKind string
							title       string
						}
						n.DynamicOn(func() workStatusKey {
							cur := currentWork()
							pending := v.pendingWorkRequest(cur)
							k := workStatusKey{state: cur.State, title: cur.Title}
							if pending != nil {
								k.pendingID, k.pendingKind = pending.ID, pending.Kind
							}
							return k
						}, func(_ workStatusKey) {
							cur := n.Untrack(currentWork)
							v.workStatus(t, cur, cur.Title, n.Font{Family: t.Font, Size: transcriptCaptionSize, Weight: 400})
						})
						n.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
							metadata := n.Row().Key("metadata").Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Baseline))
							pending := v.pendingWorkRequest(w)
							if (w.State == "running" || w.State == "starting") && pending == nil {
								shimmer(metadata, style.Palette.TextMuted, style.Palette.Text)
							}
							metadata.Children(func() {
								n.Row().Style(style.Grow(1), style.MinWidth(0), style.Gap(6), style.Align(style.Baseline)).Children(func() {
									n.Text(func() string { return currentWork().Title }).Style(style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.FontSize(transcriptCaptionSize), style.FixedLineHeight(20)).ContentTransition(n.ContentTransition{Animation: motionAnimation(180 * time.Millisecond)})
									type workLinkKey struct {
										pendingID   string
										pendingKind string
										title       string
									}
									n.DynamicOn(func() workLinkKey {
										cur := currentWork()
										pending := v.pendingWorkRequest(cur)
										k := workLinkKey{title: cur.Title}
										if pending != nil {
											k.pendingID, k.pendingKind = pending.ID, pending.Kind
										}
										return k
									}, func(_ workLinkKey) {
										v.workRequestLink(t, n.Untrack(currentWork))
									})
								})
								type workDurationKey struct {
									live     bool
									originNS int64
									text     string
								}
								n.DynamicOn(func() workDurationKey {
									cur := currentWork()
									if origin, live := p.workLiveOriginAt(cur, c.Now()); live {
										return workDurationKey{live: true, originNS: origin.UnixNano()}
									}
									return workDurationKey{text: workDuration(cur, c.Now())}
								}, func(k workDurationKey) {
									if k.live {
										origin := time.Unix(0, k.originNS)
										liveClockText(n.Font{Family: "Menlo", Size: transcriptCaptionSize, Weight: 400, Features: "tnum"}, 20, style.Palette.TextMuted, true, "秒", func(now time.Time) (string, time.Duration) {
											d := max(time.Duration(0), now.Sub(origin))
											return formatWorkDurationMS(d.Milliseconds()), nextSecondTick(d)
										})
									} else if k.text != "" {
										n.Text(k.text).Style(style.Font("Menlo"), style.FontSize(transcriptCaptionSize), style.FixedLineHeight(20), style.TextColor(style.Palette.TextMuted)).ContentTransition(n.ContentTransition{Numeric: true, Animation: motionAnimation(180 * time.Millisecond)})
									}
								})
							})
							n.Show(func() bool { return previewMemo.Get() != "" }, func() {
								n.Text(previewMemo.Get).Style(
									style.Width(style.Fill),
									style.SingleLine(true),
									style.FontSize(transcriptCaptionSize),
									style.FixedLineHeight(18),
									style.TextColor(style.Palette.TextMuted),
									fadeStyle(180*time.Millisecond),
								).ContentTransition(n.ContentTransition{Animation: motionAnimation(180 * time.Millisecond)})
							})
						})
						inlineSymbol(transcriptChevron, w.Title, n.Font{Family: t.Font, Size: transcriptCaptionSize, Weight: 400}, 14, style.Palette.TextMuted, -90).Style(style.NoShrink(true))
					})
				})
				row.OnClick(func() {
					p = v.workPanel(kind)
					curW := n.Untrack(currentWork)
					p.selected = curW.ID
					p.requested = ""
					if curW.Kind == "agent" && v.Model.WorkerMinor >= 41 {
						u := p.detail(curW.ID)
						u.cancelHistoryRead()
						u.phase, u.hydrated, u.streams, u.streamSigs, u.mountedStreams = workUnread, false, nil, nil, nil
						u.ensureList().ScrollToEnd()
					}
					v.readSessionWork(curW, p.detail(curW.ID), false)
					if h := p.detail(curW.ID).history; h != nil {
						h.visible = true
					}
					v.bump(v.signals().orchestrationRev)
				})
			}).Key("work-list:"+kind).
				Style(style.Width(style.Fill), style.Height(style.Fill), style.Grow(1), style.Padding(0, 6, 0, 6))
		})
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
			v.bump(v.signals().orchestrationRev)
			return
		}
		var detail domain.WorkDetail
		if err = json.Unmarshal(b, &detail); err != nil {
			u.phase = workReadFailed
			u.error = err.Error()
			v.bump(v.signals().orchestrationRev)
			return
		}
		if detail.SessionID != sid || detail.Work.ID != w.ID {
			u.phase = workReadFailed
			u.error = "工作详情不匹配"
			v.bump(v.signals().orchestrationRev)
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
		v.bump(v.signals().orchestrationRev)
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
func (v *View) sessionWorkDetail(t *n.Theme, kind string, p *workPanelUI, w domain.WorkActivity, width float32) {
	c := n.Current()
	sid := v.Model.SessionID
	wID := w.ID
	workKey := v.Model.WorkKey(sid, wID)
	u := p.detail(w.ID)
	v.readSessionWork(w, u, false)
	if u.history != nil {
		u.history.visible = true
	}
	n.OnCleanup(func() {
		if u.history == nil {
			return
		}
		if !v.Model.Inspectors[sid] || (v.parent != nil && v.parent.Model.SecondarySessionID != sid) || p.selected != wID {
			u.cancelHistoryRead()
			v.splitRoot().Model.ReleaseWorkHistory(workKey)
			u.history, u.streams = nil, nil
			u.phase, u.hydrated, u.list = workUnread, false, nil
		}
	})
	currentDetailWork := func() domain.WorkActivity {
		cur := w
		for _, item := range visibleSessionWorks(v.Model.Details[sid], domain.SessionWorks(v.Model.Details[sid])) {
			if item.ID == wID {
				cur = item
				break
			}
		}
		if d, ok := v.Model.WorkDetails[workKey]; ok && d.Work.Brief != "" {
			cur.Brief = d.Work.Brief
		}
		cur = v.displayedWork(cur)
		if !cur.Active() {
			u.stopping = false
		}
		return cur
	}
	detail, exists := v.Model.WorkDetails[workKey]
	if kind == "agents" {
		detail = u.input.project(detail, c.Now())
	}
	if exists && detail.Work.Brief != "" {
		w.Brief = detail.Work.Brief
	}
	if !w.Active() {
		u.stopping = false
	}
	n.Row().Key("work-detail-header").Style(style.Width(style.Fill), style.NoShrink(true), style.Height(36), style.Padding(0, 12, 0, 12), style.Gap(6), style.Align(style.Center)).Children(func() {
		back := n.ButtonBase().Key("work-detail-back").Style(
			style.Height(28),
			style.Grow(1),
			style.MinWidth(0),
			style.Justify(style.Start),
			textHoverStyle(style.Palette.TextMuted),
		).Label("返回" + inspectorWorkName(kind) + "列表").Description(func() string {
			_ = v.signals().orchestrationRev.Get()
			return currentDetailWork().Title
		})
		back.Children(func() {
			n.DynamicOn(func() string {
				_ = v.signals().orchestrationRev.Get()
				return currentDetailWork().Title
			}, func(title string) {
				inlineIconText(workBackIcon, title, n.Font{Family: t.Font, Size: 12, Weight: 400}, 16, 0, style.Palette.TextMuted).Style(style.TextColor(style.Palette.Text), style.MinWidth(0), style.Grow(1)).Tooltip(title).TooltipTruncated()
			})
		})
		back.OnClick(func() {
			u.cancelHistoryRead()
			p.selected = ""
			v.bump(v.signals().orchestrationRev)
		})
		n.Row().Key("work-detail-state").Style(style.Height(20), style.Gap(6), style.Align(style.Baseline)).Children(func() {
			n.Dynamic(func() {
				_ = v.signals().orchestrationRev.Get()
				_ = v.signals().devicesRev.Get()
				_ = v.signals().composerRev.Get()
				_ = v.signals().requestsRev.Get()
				curW := currentDetailWork()
				text := v.workLabel(curW)
				font := n.Font{Family: t.Font, Size: transcriptCaptionSize, Weight: 400}
				v.workStatus(t, curW, text, font)
				label := n.Text(text).Style(style.FontSize(font.Size), style.FontWeight(style.Weight(font.Weight)), style.FixedLineHeight(20), style.TextColor(style.Palette.TextMuted)).ContentTransition(n.ContentTransition{Animation: motionAnimation(180 * time.Millisecond)})
				if curW.Active() && v.pendingWorkRequest(curW) == nil {
					shimmer(label, style.Palette.TextMuted, style.Palette.Text)
				}
			})
		})
	})
	scroll := u.ensureScroll()
	followSig := n.NewSignal(u.following)
	var port n.Element
	terminalBg := style.LightDark(sshTerminalLight.Background, sshTerminalDark.Background)
	terminalFg := style.LightDark(sshTerminalLight.Foreground, sshTerminalDark.Foreground)
	outputColor := style.Palette.TextMuted
	outputFont := v.Model.Preferences.CodeFont
	if kind == "background" {
		port = n.ScrollView().Key("work-detail-output:"+w.ID).Style(
			style.Height(style.Fill),
			style.Grow(1),
			style.Width(width-24),
			style.Margin(0, 12),
			style.Radius(6),
			style.Background(terminalBg),
			style.BorderWidth(1),
			style.BorderColor(style.Palette.Border),
		).TrackScroll(scroll).Label(inspectorWorkName(kind) + "内容").OnScroll(func(ev n.ScrollEvent) bool {
			if ev.DY < 0 {
				u.following = false
				followSig.Set(false)
			} else if ev.DY > 0 && scroll.MaxY()-scroll.Y() < 24 {
				u.following = true
				followSig.Set(true)
			}
			return false
		})
		outputColor = terminalFg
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
	u.syncStreams(detail, v.Model.ConnectionEpoch)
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
	u.markdownTheme.FontSize = childMessageFontSize
	u.markdownTheme.LineHeight = childMessageLeading / childMessageFontSize
	u.markdownTheme.CodeSize = transcriptCaptionSize / childMessageFontSize
	u.markdownTheme.BlockSpacing = toolTimelineGap / childMessageFontSize
	u.markdown.Theme = &u.markdownTheme
	v.bindMarkdownLinks(&u.markdown)
	u.markdown.WrapCode = true
	var failure func()
	header := func() {
		curW := currentDetailWork()
		curDetail, curExists := v.Model.WorkDetails[workKey]
		if kind == "agents" {
			curDetail = u.input.project(curDetail, c.Now())
		}
		curItems := curDetail.Items
		if kind != "background" {
			filtered := make([]domain.WorkItem, 0, len(curItems))
			for _, entry := range curItems {
				if domain.InlineRequestResultAnchor(entry.Item) == "" {
					filtered = append(filtered, entry)
				}
			}
			curItems = filtered
		}
		metadata := []string{}
		if curW.Model != "" {
			metadata = append(metadata, curW.Model)
		}
		if curW.Effort != "" {
			metadata = append(metadata, curW.Effort)
		}
		if curW.ServiceTier != "" {
			metadata = append(metadata, curW.ServiceTier)
		}
		if curW.ToolUses != nil && *curW.ToolUses > 0 {
			metadata = append(metadata, fmt.Sprintf("%d 次工具", *curW.ToolUses))
		}
		if curW.TotalTokens != nil && *curW.TotalTokens > 0 {
			metadata = append(metadata, count(curW.TotalTokens)+" tokens")
		}
		if curW.Active() && (curW.StartedAt != nil && !curW.StartedAt.IsZero() || curW.DurationMS != nil) {
			metaRow := n.Row().Key("work-detail-meta:"+curW.ID).Style(style.Width(style.Fill), style.Align(style.Baseline), style.Wrap(true))
			origin, _ := p.workLiveOriginAt(curW, c.Now())
			metaRow.Children(func() {
				if len(metadata) > 0 {
					n.Text(strings.Join(metadata, " · ")+" · ").Style(style.FontSize(11), style.FontFeatures("tnum"), style.FixedLineHeight(18), style.TextColor(style.Palette.TextMuted))
				}
				liveClockText(n.Font{Family: t.Font, Size: 11, Weight: 400, Features: "tnum"}, 18, style.Palette.TextMuted, false, "秒", func(now time.Time) (string, time.Duration) {
					d := max(time.Duration(0), now.Sub(origin))
					return formatWorkDurationMS(d.Milliseconds()), nextSecondTick(d)
				})
			})
		} else {
			if duration := workDuration(curW, c.Now()); duration != "" {
				metadata = append(metadata, duration)
			}
			if len(metadata) > 0 {
				n.Text(strings.Join(metadata, " · ")).Style(style.FontSize(11), style.FontFeatures("tnum"), style.FixedLineHeight(18), style.TextColor(style.Palette.TextMuted))
			}
		}
		prompt := curW.Brief
		if prompt == "" && kind == "agents" {
			prompt = curW.Title
		}
		if prompt != "" {
			if kind == "background" {
				n.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Baseline)).Children(func() {
					transcriptSymbol(commandActivityIcon(curW.Brief), curW.Brief, n.Font{Family: outputFont, Size: transcriptCaptionSize}, outputColor)
					n.Text(commandPreview(curW.Brief)).Label(curW.Brief).Tooltip(curW.Brief).ContextMenu(commandCopyMenu(curW.Brief)).Style(style.Grow(1), style.MinWidth(0), style.MaxLines(2), style.Ellipsis("…"), style.Font(outputFont), style.FontSize(transcriptCaptionSize), style.FixedLineHeight(18), style.TextColor(outputColor)).Selectable()
				})
			} else if len(curItems) == 0 || curItems[0].Item.Kind != "user" || curItems[0].Item.Text != prompt {
				v.childUserMessage(t, domain.Item{ID: "brief:" + curW.ID, Kind: "user", Text: prompt, Status: "sent", Final: true}, width, nil, false)
			}
		}
		if curDetail.History == nil && (curDetail.Truncated || kind == "background" && slices.ContainsFunc(curDetail.Items, func(entry domain.WorkItem) bool {
			return entry.Item.Truncated
		})) {
			n.Text("仅显示最近的输出").Style(style.FontSize(11), style.FixedLineHeight(18), style.TextColor(style.Palette.TextMuted))
		}
		if u.history != nil && u.history.before > 0 && failure != nil {
			failure()
		}
		if !curExists || len(curDetail.Items) == 0 {
			label := "暂无输出"
			if curW.Revision == 0 {
				label = "此历史记录仅包含摘要"
			} else if u.phase == workReading {
				label = "读取中…"
			}
			n.Text(label).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
		}
	}
	backgroundEntry := func(entry domain.WorkItem) {
		item := entry.Item
		block := n.Column().Key("work-item:"+item.ID).Style(style.Width(style.Fill), style.Gap(6), resultBlockMotion())
		block.Children(func() {
			if item.Presentation != "command" {
				item.ID = w.ID + "\x00" + item.ID
				v.activityItem(t, item, false)
				return
			}
			wrapper := n.Column().Key("command-content").Style(style.Width(style.Fill), style.Gap(6))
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
					heading := n.ButtonBase().Key("command-heading").Style(style.AlignSelf(style.Start), style.MinHeight(20), style.Justify(style.Start)).Label(accessibleLabel).Tooltip(tooltip).ContextMenu(commandCopyMenu(cmd))
					heading.Children(func() {
						n.Row().Style(style.Gap(6), style.Align(style.Baseline)).Children(func() {
							cmdIcon := commandActivityIcon(cmd)
							if info.IconPresentation != "" {
								cmdIcon = activityIcon(info.IconPresentation)
							}
							transcriptSymbol(cmdIcon, label, n.Font{Family: t.Font, Size: transcriptCaptionSize}, style.Palette.TextMuted)
							title := n.Text(commandPreview(label)).Style(style.Font(t.Font), style.FontSize(transcriptCaptionSize), style.FixedLineHeight(20), style.MinWidth(0), style.TextColor(toolTargetColor(t)))
							if info.Verb == "" && info.CodeTarget {
								title.Style(style.MaxLines(2), style.Ellipsis("…"))
							} else {
								title.Style(style.SingleLine(true), style.Ellipsis("…"))
							}
						})
					})
				}
				n.Column().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
					text := conversationui.CommandOutputText(item)
					if text != "" {
						resultText(text, outputColor, func(e n.Element) {
							e.Style(style.Font(outputFont), style.FontSize(11), style.FixedLineHeight(18)).Selectable()
						})
					}
					for _, part := range item.Parts {
						if part.Text != "" && part.Text != text {
							resultText(part.Text, style.Palette.TextMuted, func(e n.Element) {
								e.Style(style.FontSize(12)).Selectable()
							})
						}
					}
				})
			})
		})
	}
	failure = func() {
		if u.error != "" {
			n.Text(u.error).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted))
			control().Style(style.Padding(4, 8)).Children(func() { n.Text("重试").Style(style.FontSize(12)) }).OnClick(func() {
				if u.history != nil {
					v.readWorkHistory(w, u, true, u.history.before)
				} else {
					v.readSessionWork(w, u, true)
				}
				v.bump(v.signals().orchestrationRev)
			})
		}
	}
	animation := motionAnimation(160 * time.Millisecond)
	if kind == "background" {
		port.Children(func() {
			n.Column().Style(style.Width(style.Fill), style.Padding(8, 12, 12, 12), style.Gap(12)).Children(func() {
				n.Dynamic(func() {
					_ = v.signals().orchestrationRev.Get()
					curDetail := v.Model.WorkDetails[v.Model.WorkKey(sid, wID)]
					header()
					for _, item := range curDetail.Items {
						backgroundEntry(item)
					}
					failure()
				})
			})
		})
		followTo := func(target float32) bool {
			if !u.following {
				return false
			}
			if !u.placed {
				u.placed = true
				u.target = target
				if target > 0 {
					scroll.ScrollTo(0, target)
					return true
				}
				return false
			}
			if target != u.target {
				u.target = target
				scroll.ScrollTo(0, target, animation)
				return true
			}
			return false
		}
		n.Watch(func() float32 { return scroll.MaxY() }, func(target, _ float32) {
			followTo(target)
		})
		port.DrawOver(func(p *n.Painter, _ n.Rect) {
			u.lastY = scroll.Y()
			if followTo(scroll.MaxY()) {
				p.RepaintNext()
			}
		})
	} else {
		listHandle := u.ensureList()
		stage := n.Column().Key("work-transcript-stage:"+w.ID).Style(style.Width(style.Fill), style.Height(style.Fill), style.Grow(1), style.MinHeight(0))
		stage.Children(func() {
			type childTranscriptSnap struct {
				rows         []childTranscriptRow
				rowByKey     map[string]childTranscriptRow
				listItems    []transcriptListItem
				replyFooters map[string]string
				lastReplyID  string
				receipts     requestReceiptIndex
				liveWork     bool
				showFailure  bool
				itemsLen     int
				firstIsUser  bool
			}
			toolMotionLoop := n.OnFrame(func(_ n.Frame) bool {
				v.bump(v.signals().orchestrationRev)
				return len(u.toolMotions) > 0
			})
			toolMotionLoop.Stop()

			snapMemo := n.NewMemoFunc(func() childTranscriptSnap {
				_ = v.signals().orchestrationRev.Get()
				_ = v.signals().devicesRev.Get()
				_ = v.signals().composerRev.Get()
				_ = v.signals().requestsRev.Get()
				curW := currentDetailWork()
				curDetail, _ := v.Model.WorkDetails[workKey]
				if kind == "agents" {
					curDetail = u.input.project(curDetail, c.Now())
				}
				commands := []string{}
				for _, entry := range curDetail.Items {
					if commandItem(entry.Item) {
						commands = append(commands, entry.Item.ID)
					}
				}
				v.syncCommandOutputs(commands, &u.latestCommand, wID)
				u.syncStreams(curDetail, v.Model.ConnectionEpoch)
				curReceipts := requestReceipts(v.Model.Details[sid].Requests)
				curItems := make([]domain.WorkItem, 0, len(curDetail.Items))
				for _, entry := range curDetail.Items {
					curReceipts.recordResult(entry.Item)
					if domain.InlineRequestResultAnchor(entry.Item) == "" {
						curItems = append(curItems, entry)
					}
				}
				liveWork := curW.Active() && v.Model.Connected && v.pendingWorkRequest(curW) == nil
				childRows, replyFooters, lastReplyID := v.projectChildWorkRows(curW, u, curItems, curDetail.History, curReceipts, liveWork)
				if len(u.toolMotions) > 0 {
					toolMotionLoop.Start()
				} else {
					toolMotionLoop.Stop()
				}
				showFailure := u.error != "" && (u.history == nil || u.history.before == 0)
				rowCount := len(childRows) + 1
				if showFailure {
					rowCount++
				}
				listItems := make([]transcriptListItem, rowCount)
				listItems[0] = transcriptListItem{key: "header", idx: 0}
				rowByKey := make(map[string]childTranscriptRow, len(childRows))
				for i, cr := range childRows {
					listItems[i+1] = transcriptListItem{key: cr.key, idx: i + 1}
					rowByKey[cr.key] = cr
				}
				if showFailure {
					listItems[rowCount-1] = transcriptListItem{key: "failure", idx: rowCount - 1}
				}
				return childTranscriptSnap{
					rows:         childRows,
					rowByKey:     rowByKey,
					listItems:    listItems,
					replyFooters: replyFooters,
					lastReplyID:  lastReplyID,
					receipts:     curReceipts,
					liveWork:     liveWork,
					showFailure:  showFailure,
					itemsLen:     len(curItems),
					firstIsUser:  len(curItems) > 0 && curItems[0].Item.Kind == "user",
				}
			}, func(_, _ childTranscriptSnap) bool { return false })

			listEl := n.List(func() []transcriptListItem { return snapMemo.Get().listItems }, func(it transcriptListItem) string { return it.key }, func(it transcriptListItem, lr n.ListRow) {
				if it.key == "header" {
					n.Dynamic(func() {
						snap := snapMemo.Get()
						curW := currentDetailWork()
						bottom := float32(8)
						if len(snap.rows) > 0 && (curW.Brief != "" || curW.Title != "") && !snap.firstIsUser {
							bottom = 16
						}
						n.Column().Style(style.Width(style.Fill), style.Padding(8, 12, bottom, 12), style.Gap(8), style.Overflow(style.ClipX)).Children(header)
					})
					return
				}
				if it.key == "failure" {
					n.Dynamic(func() {
						_ = snapMemo.Get()
						n.Column().Style(style.Width(style.Fill), style.Padding(0, 12, 12, 12), style.Gap(8), style.Overflow(style.ClipX)).Children(failure)
					})
					return
				}
				initSnap := n.Untrack(snapMemo.Get)
				initEntry, ok := initSnap.rowByKey[it.key]
				if !ok {
					return
				}
				currentEntry := func() (childTranscriptSnap, childTranscriptRow, bool) {
					snap := snapMemo.Get()
					e, exists := snap.rowByKey[it.key]
					return snap, e, exists
				}
				bottomPad := func() float32 {
					snap, entry, exists := currentEntry()
					if !exists {
						return 0
					}
					row := lr.Index()
					bottom := float32(8)
					if entry.item.Kind == "user" || entry.item.Kind == "command" {
						bottom = 20
					}
					if entry.toolStatus || entry.liveStatus {
						bottom = 4
					} else if entry.toolTitle && entry.liveGroup {
						bottom = 4 + 4*entry.toolReveal
					}
					if entry.item.Kind == "assistant" && row < len(snap.rows) {
						next := snap.rows[row]
						if next.group != "" || next.liveStatus || next.item.Kind == "request" || next.item.Presentation == "compaction" || domain.ReasoningSummary(next.item) {
							bottom = v.bodyMetadataGap()
						}
					}
					if row < len(snap.rows) && (snap.rows[row].item.Kind == "user" || snap.rows[row].item.Kind == "command") {
						bottom = 20
					}
					if row == len(snap.rows) && !snap.showFailure {
						bottom = 12
					}
					return bottom
				}
				n.Column().Style(style.Width(style.Fill), style.Padding(0, 12, 0, 12)).Children(func() {
					content := n.Column().Style(
						style.Width(style.Fill),
						style.MinWidth(0),
						style.Gap(8),
						style.PaddingBottom(bottomPad),
						style.Overflow(style.ClipX),
					).Selectable()
					if initEntry.toolParent != "" && !initEntry.toolStatus {
						railX := float32(toolTimelineInset+toolGlyphSlot/2) - .5
						content.Style(
							style.PaddingLeft(float32(toolTimelineInset+toolGlyphSlot+toolTimelineGap)),
							style.Opacity(func() float32 {
								_, e, exists := currentEntry()
								if !exists {
									return 1
								}
								return e.opacity
							}),
							style.Y(func() float32 {
								if v.reduceMotion {
									return 0
								}
								_, e, exists := currentEntry()
								if !exists {
									return 0
								}
								return -4 * (1 - e.opacity)
							}),
						).Draw(func(p *n.Painter, r n.Rect) {
							snap := n.Untrack(snapMemo.Get)
							e, exists := snap.rowByKey[it.key]
							row := lr.Index()
							hasNext := exists && row < len(snap.rows) && snap.rows[row].toolParent == e.toolParent && !snap.rows[row].toolStatus
							if hasNext && r.H > 20 {
								p.Fill(n.Rect{X: r.X + railX, Y: r.Y + 20, W: 1, H: r.H - 20}, style.Palette.Border, 0)
							}
						})
					} else if !initEntry.toolStatus {
						content.Style(style.Opacity(func() float32 {
							_, e, exists := currentEntry()
							if !exists {
								return 1
							}
							return e.opacity
						}))
					}
					content.Children(func() {
						switch {
						case initEntry.toolTitle:
							n.Dynamic(func() {
								_, e, exists := currentEntry()
								if !exists {
									return
								}
								v.childToolGroupTitle(t, currentDetailWork(), u, e, lr.Index())
							})
						case initEntry.toolStatus || initEntry.liveStatus:
							n.Dynamic(func() {
								_, e, exists := currentEntry()
								if !exists {
									return
								}
								v.childLiveProgressLine(t, currentDetailWork(), e)
							})
						case initEntry.toolParent != "":
							type childToolKey struct {
								id           string
								kind         string
								status       string
								final        bool
								presentation string
								name         string
								textLen      int
								partsCount   int
							}
							n.DynamicOn(func() childToolKey {
								_, e, exists := currentEntry()
								if !exists {
									return childToolKey{}
								}
								return childToolKey{
									id:           e.item.ID,
									kind:         e.item.Kind,
									status:       e.item.Status,
									final:        e.item.Final,
									presentation: e.item.Presentation,
									name:         e.item.Name,
									textLen:      len(e.item.Text),
									partsCount:   len(e.item.Parts),
								}
							}, func(k childToolKey) {
								if k.id == "" {
									return
								}
								snap := n.Untrack(snapMemo.Get)
								e, exists := snap.rowByKey[it.key]
								if !exists {
									return
								}
								v.childToolTimelineItem(t, currentDetailWork(), e)
							})
						default:
							type childEntryKey struct {
								id               string
								kind             string
								status           string
								final            bool
								presentation     string
								partsCount       int
								firstPart        string
								questionsCount   int
								attachmentsCount int
								truncated        bool
								hasFooter        bool
								revealed         bool
								textLen          int
							}
							n.DynamicOn(func() childEntryKey {
								snap, e, exists := currentEntry()
								if !exists {
									return childEntryKey{}
								}
								curW := currentDetailWork()
								attached := snap.receipts.attach(e.item)
								stream := u.streams[attached.ID]
								liveStream := attached.Kind == "assistant" && (u.streamSigs[attached.ID] != nil || (stream != nil && stream.live()))
								revealed := !(attached.Kind == "assistant" && stream != nil && stream.live() && !n.Untrack(c.Preferences).ReduceMotion && c.Now().Before(stream.revealAfter))
								k := childEntryKey{
									id:               attached.ID,
									kind:             attached.Kind,
									status:           attached.Status,
									presentation:     attached.Presentation,
									partsCount:       len(attached.Parts),
									questionsCount:   len(attached.Questions),
									attachmentsCount: len(attached.Attachments),
									truncated:        attached.Truncated,
									hasFooter:        snap.replyFooters[attached.ID] != "" && (attached.ID != snap.lastReplyID || !curW.Active()),
									revealed:         revealed,
								}
								if len(attached.Parts) > 0 {
									k.firstPart = attached.Parts[0].Text
								}
								if !liveStream {
									k.final = attached.Final
									k.textLen = len(attached.Text)
								}
								return k
							}, func(k childEntryKey) {
								if k.id == "" {
									return
								}
								snap := n.Untrack(snapMemo.Get)
								e, exists := snap.rowByKey[it.key]
								if !exists {
									return
								}
								v.childWorkEntry(t, currentDetailWork(), u, e.item, width, snap.receipts, snap.replyFooters, snap.lastReplyID)
							})
						}
					})
				})
			})
			listEl.Key("work-detail-output:" + w.ID)
			listEl.FollowEnd()
			listEl.SkipAnchor(func(row int) bool {
				snap := n.Untrack(snapMemo.Get)
				if row == 0 || row > len(snap.rows) {
					return true
				}
				r := snap.rows[row-1]
				return r.toolStatus || r.liveStatus
			})
			listEl.Style(style.Width(style.Fill), style.Height(style.Fill), style.Grow(1)).ScrollbarInsets(style.Pad(8, 0, 8, 0))
			listEl.Label(inspectorWorkName(kind) + "内容")
			listHandle.attach(listEl)
			if u.savedAnchorSet {
				listHandle.ScrollTo(u.savedAnchorRow, style.Start)
			}
			n.OnCleanup(func() {
				if listHandle.el != nil {
					if !listHandle.FollowingEnd() {
						first, _ := listHandle.Visible()
						u.savedAnchorRow = first
						u.savedAnchorSet = true
					} else {
						u.savedAnchorSet = false
					}
				}
			})
			if !v.splitRoot().resizingInspector {
				listHandle.SetFollowAnimation(&animation)
			} else {
				listHandle.ClearFollowAnimation()
			}
			port = listEl.Element
			v.workHistoryScroll(port, w, u, detail)
			n.Show(func() bool {
				following := listHandle.FollowingEnd()
				u.following = following
				return conversationui.ShowLatest(listHandle.ScrollState(), following, false)
			}, func() {
				v.childReturnToLatest(t, w, u, n.Untrack(snapMemo.Get).liveWork, animation)
			})
		})
	}
	showActions := func() bool {
		_ = v.signals().orchestrationRev.Get()
		_ = v.signals().devicesRev.Get()
		_ = v.signals().composerRev.Get()
		curW := currentDetailWork()
		return kind == "background" || curW.SourceItemID != "" || (curW.CanStop && curW.Active())
	}
	n.Show(showActions, func() {
		actionHeight := float32(28)
		actionPadBottom := float32(6)
		if kind == "background" {
			actionHeight, actionPadBottom = 36, 0
		}
		n.Row().Key("work-detail-actions").Style(style.Width(style.Fill), style.NoShrink(true), style.Height(actionHeight+actionPadBottom), style.Padding(0, 12, actionPadBottom, 12), style.Gap(8), style.Align(style.Center)).Children(func() {
			n.Show(func() bool {
				_ = v.signals().orchestrationRev.Get()
				return currentDetailWork().SourceItemID != ""
			}, func() {
				control().Style(style.Padding(3, 5)).Children(func() {
					inlineIconText(locateWorkIcon, "定位来源", n.Font{Family: t.Font, Size: 11}, 12, 5, style.Palette.TextMuted)
				}).OnClick(func() {
					v.locateWorkSource(currentDetailWork().SourceItemID)
				})
			})
			n.Spacer().Style(style.Grow(1))
			n.Show(func() bool {
				return kind == "background" && !followSig.Get() && scroll.MaxY() > 0
			}, func() {
				control().Style(style.Padding(3, 5)).Label("跟随最新输出").Children(func() {
					inlineIconText(workDownIcon, "最新输出", n.Font{Family: t.Font, Size: 11}, 12, 5, style.Palette.TextMuted)
				}).OnClick(func() {
					u.following = true
					followSig.Set(true)
					u.target = -1
					scroll.ScrollTo(0, math.MaxFloat32, animation)
					v.bump(v.signals().orchestrationRev)
				})
			})
			if kind == "background" {
				iconButton(copyReplyIcon, "复制后台输出").OnClick(func() {
					curDetail := v.Model.WorkDetails[workKey]
					parts := []string{}
					for _, entry := range curDetail.Items {
						if entry.Item.Text != "" {
							parts = append(parts, entry.Item.Text)
						}
					}
					c.WriteClipboard(strings.Join(parts, "\n\n"))
				})
			}
			n.Show(func() bool {
				_ = v.signals().orchestrationRev.Get()
				_ = v.signals().devicesRev.Get()
				_ = v.signals().composerRev.Get()
				curW := currentDetailWork()
				return curW.CanStop && curW.Active()
			}, func() {
				control().Key("stop-work").Style(style.Padding(3, 6)).Disabled(func() bool {
					_ = v.signals().orchestrationRev.Get()
					_ = v.signals().devicesRev.Get()
					_ = currentDetailWork()
					return !v.Model.Connected || u.stopping
				}).Label("停止" + inspectorWorkName(kind)).Children(func() {
					n.Text(func() string {
						_ = v.signals().orchestrationRev.Get()
						_ = currentDetailWork()
						if u.stopping {
							return "正在停止"
						}
						return "停止"
					}).Key("caption").Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted)).ContentTransition(n.ContentTransition{Animation: motionAnimation(120 * time.Millisecond)})
				}).OnClick(func() {
					u.stopping = true
					v.bump(v.signals().orchestrationRev)
					curSid := v.Model.SessionID
					if !v.do(app.Job{Method: "session.work.stop", Input: protocol.WorkQuery{SessionID: curSid, ID: wID}, Apply: func(_ *app.Model, _ json.RawMessage, err error) {
						if err != nil && u.stopping {
							u.stopping = false
							u.error = err.Error()
							v.bump(v.signals().orchestrationRev)
						}
					}}) {
						u.stopping = false
						v.bump(v.signals().orchestrationRev)
					}
				})
			})
		})
	})
	if kind == "agents" {
		v.workInput(t, w, u)
	}
}

var locateWorkIcon = svg("M10 3v3M10 14v3M3 10h3M14 10h3M10 6a4 4 0 1 0 0 8 4 4 0 0 0 0-8")
var workDownIcon = svg("M10 3v13M5 11l5 5 5-5")

func (v *View) locateWorkSource(id string) {
	v.workSourceTarget = v.Model.WorkKey(v.Model.SessionID, id)
	v.bump(v.transcriptRev(v.Model.SessionID))
}

func (v *View) positionWorkSource(state *transcriptList, rows []transcriptRow) {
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
			state.ScrollToRowWithinContent(i+1, 112, motionAnimation(240*time.Millisecond))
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
				state.ScrollToRowWithinContent(i+1, 112, motionAnimation(240*time.Millisecond))
				return
			}
		}
	}
}

var workBackIcon = svg("M12 4l-6 6 6 6")
