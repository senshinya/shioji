package ui

import (
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
	"sort"
	"strings"
	"time"

	n "github.com/egoist/mygo/ui"
)

const hookManagementMinor = 46

type hookManagementUI struct {
	slot, key, device, harness, workspace, session, epoch, identity string
	phase                                                           skillLoad
	catalog                                                         domain.HookCatalog
	query, message, detailID                                        string
	pending                                                         *domain.HookRequest
	unconfirmed                                                     []domain.HookRequest
	checking                                                        bool
	quietRefresh                                                    bool
	archived                                                        bool
	review                                                          bool
	reviewSelection                                                 map[string]bool
	expanded                                                        bool
	listScroll, detailScroll, reviewScroll                          n.ScrollState
}

func (u *hookManagementUI) setCatalog(catalog domain.HookCatalog) {
	if u.catalog.Revision != catalog.Revision {
		clear(u.reviewSelection)
	}
	u.catalog = catalog
}

func (v *View) hookManagementFor(key, harness, workspace, session string) *hookManagementUI {
	if v.hookManagement == nil {
		v.hookManagement = map[string]*hookManagementUI{}
	}
	state := v.deviceState(key)
	device := v.signInDevice(key)
	slot := device + "/" + harness + "/" + workspace + "/" + session
	// Configuration, authoritative workspace revision and accepted session context
	// all invalidate writes and late responses, while preserving reading state.
	identity := struct {
		Installation      *domain.RuntimeInstallation
		Revision          int64
		Session           domain.Session
		WorkspaceArchived bool
	}{}
	for _, h := range state.Readiness.Harnesses {
		if h.ID == harness {
			identity.Installation = h.Installation
		}
	}
	for _, w := range v.Model.Snapshot.Workspaces {
		if w.ID == workspace {
			identity.Revision = w.Revision
			identity.WorkspaceArchived = w.Archived
		}
	}
	for _, s := range v.Model.Snapshot.Sessions {
		if s.ID == session {
			identity.Session = domain.Session{ID: s.ID, ThreadID: s.ThreadID, WorkspaceID: s.WorkspaceID, HarnessID: s.HarnessID, Context: s.Context, Archived: s.Archived}
		}
	}
	b, _ := json.Marshal(identity)
	u := v.hookManagement[slot]
	if u == nil || u.key != key || u.epoch != state.ConnectionEpoch || u.identity != string(b) {
		next := &hookManagementUI{slot: slot, key: key, device: device, harness: harness, workspace: workspace, session: session, epoch: state.ConnectionEpoch, identity: string(b), archived: identity.WorkspaceArchived || identity.Session.Archived}
		if u != nil {
			next.catalog = u.catalog
			next.catalog.RuntimeKnown = false
			next.query = u.query
			next.detailID = u.detailID
			next.listScroll = u.listScroll
			next.detailScroll = u.detailScroll
			next.review = u.review
			next.reviewScroll = u.reviewScroll
			next.expanded = u.expanded
			next.pending = u.pending
			next.unconfirmed = append([]domain.HookRequest(nil), u.unconfirmed...)
		}
		v.hookManagement[slot] = next
		u = next
	}
	if !state.Connected {
		u.catalog.RuntimeKnown = false
	}
	return u
}
func (v *View) hookManagementCurrent(u *hookManagementUI) bool {
	return v.hookManagement[u.slot] == u && v.hookManagementFor(u.key, u.harness, u.workspace, u.session) == u
}
func (v *View) queryHooks(u *hookManagementUI) {
	if u.phase == skillLoading || u.checking || v.Controller == nil || !v.deviceState(u.key).Connected {
		return
	}
	if v.deviceState(u.key).WorkerMinor < hookManagementMinor {
		u.phase = skillFailed
		u.message = "更新设备执行服务后可管理 Hooks"
		return
	}
	if u.pending != nil {
		v.queryHookOperation(u)
		return
	}
	v.readHookCatalog(u, false, false)
}
func (v *View) readHookCatalog(u *hookManagementUI, reconcile, quiet bool) {
	if u.phase == skillLoading || u.checking || v.Controller == nil || !v.deviceState(u.key).Connected {
		return
	}
	u.phase = skillLoading
	u.quietRefresh = quiet
	if !quiet {
		u.message = ""
	}
	in := domain.HookRequest{HarnessID: u.harness, WorkspaceID: u.workspace, SessionID: u.session}
	if !v.do(app.Job{ConnectionID: u.key, Method: "runtime.hooks.list", Input: in, Apply: func(_ *app.Model, b json.RawMessage, err error) {
		if !v.hookManagementCurrent(u) {
			return
		}
		var next domain.HookCatalog
		if err == nil {
			err = json.Unmarshal(b, &next)
		}
		if err != nil {
			u.phase = skillFailed
			u.message = "无法读取 Hooks，显示上次结果。请刷新重试"
			return
		}
		u.setCatalog(next)
		if reconcile && u.pending != nil {
			// Retain the original receipt identity, never replay its approval. A new
			// operation requires an explicit action against this freshly read catalog.
			u.unconfirmed = append(u.unconfirmed, *u.pending)
			u.pending = nil
			u.message = "上次结果未确认，请核对当前定义"
		}
		u.phase = skillLoaded
	}}) {
		u.phase = skillFailed
		u.message = "设备操作繁忙，请重试"
	}
}
func (v *View) queryHookOperation(u *hookManagementUI) {
	if u.pending == nil || u.checking || v.Controller == nil || !v.deviceState(u.key).Connected {
		return
	}
	in := *u.pending
	u.checking = true
	if !v.do(app.Job{ConnectionID: u.key, Method: "runtime.hooks.operation", Input: in, Apply: func(_ *app.Model, b json.RawMessage, err error) {
		if !v.hookManagementCurrent(u) {
			return
		}
		var remote *protocol.RemoteError
		if errors.As(err, &remote) && remote.Code == "notFound" {
			u.checking = false
			u.pending = nil
			u.phase = skillIdle
			v.queryHooks(u)
			u.message = "操作未保存，请重新审核"
			return
		}
		v.settleHookChange(u, in, b, err)
		if u.pending != nil && !u.checking {
			v.readHookCatalog(u, true, false)
		}
	}}) {
		u.checking = false
		u.phase = skillFailed
		u.message = "结果未确认，请刷新核对"
	}
}
func (v *View) settleHookChange(u *hookManagementUI, in domain.HookRequest, b json.RawMessage, err error) {
	if u.pending == nil || u.pending.OperationID != in.OperationID {
		return
	}
	u.checking = false
	var result domain.HookOperation
	if err == nil {
		err = json.Unmarshal(b, &result)
	}
	if err != nil || !result.Input.Equal(in) || result.State != domain.OperationConfirmed && result.State != domain.OperationRejected {
		u.phase = skillFailed
		u.message = "结果未确认，请刷新核对"
		return
	}
	u.pending = nil
	clear(u.reviewSelection)
	if result.State == domain.OperationRejected || !result.Saved {
		u.phase = skillFailed
		u.message = result.Message
		if u.message == "" {
			u.message = "保存失败，请刷新后重试"
		}
		return
	}
	u.message = ""
	if result.AdoptionPending {
		u.message = result.Message
	}
	if result.Catalog != nil && result.Catalog.Revision != "" && in.Observed(*result.Catalog) {
		u.setCatalog(*result.Catalog)
		u.phase = skillLoaded
		return
	}
	u.phase = skillIdle
	v.readHookCatalog(u, false, true)
}
func (v *View) changeHook(u *hookManagementUI, h domain.HookEntry, action domain.HookAction) {
	change := domain.HookChange{ID: h.ID, DefinitionRevision: h.DefinitionRevision, Action: action, Enabled: action == domain.HookSetEnabled && !h.Enabled}
	if !hookOwned(u, h) || !change.Allowed(h) {
		return
	}
	v.submitHookChange(u, change)
}

func (v *View) submitHookChange(u *hookManagementUI, change domain.HookChange) {
	if !v.hookWritable(u) {
		return
	}
	change.OperationID = domain.NewID()
	change.Revision = u.catalog.Revision
	in := domain.HookRequest{HarnessID: u.harness, WorkspaceID: u.workspace, SessionID: u.session, HookChange: change}
	u.pending = &in
	u.checking = true
	u.message = ""
	if !v.do(app.Job{ConnectionID: u.key, Method: "runtime.hooks.change", Input: in, Apply: func(_ *app.Model, b json.RawMessage, err error) {
		if v.hookManagementCurrent(u) {
			v.settleHookChange(u, in, b, err)
		}
	}}) {
		// The job did not enter the controller, so nothing was sent.
		u.pending = nil
		u.checking = false
		u.phase = skillFailed
		u.message = "设备操作繁忙，请刷新重试"
	}
}
func hookTrustLabel(trust domain.HookTrust) string {
	switch trust {
	case domain.HookTrusted:
		return "已信任"
	case domain.HookModified:
		return "已修改"
	case domain.HookNativeManaged:
		return "Agent 管理"
	case domain.HookPolicy:
		return "策略管理"
	default:
		return "待审核"
	}
}
func hookDefinition(h domain.HookEntry) string {
	if h.Kind == "command" {
		return h.Command
	}
	if h.Kind == "tool" && h.Service != "" && h.Tool != "" {
		return h.Service + " / " + h.Tool
	}
	return "无法读取完整定义"
}
func hookOwned(u *hookManagementUI, h domain.HookEntry) bool {
	return u.workspace == "" && h.Scope != domain.HookProject || u.workspace != "" && h.Scope == domain.HookProject
}
func (v *View) hookWritable(u *hookManagementUI) bool {
	return !u.archived && u.phase == skillLoaded && u.pending == nil && v.deviceState(u.key).Connected
}
func (v *View) canInspectSessionHooks(s domain.Session) bool {
	key := v.Model.WorkspaceConnection(s.WorkspaceID)
	return v.deviceState(key).WorkerMinor >= hookManagementMinor && v.Model.SessionReadiness(s).Capabilities.HookManagement
}
func (v *View) openSessionHooks(s domain.Session) {
	root := v.splitRoot()
	for _, w := range root.Model.Snapshot.Workspaces {
		if w.ID != s.WorkspaceID {
			continue
		}
		if root.schedulePageOpen() {
			root.closeSchedulePage()
		}
		if root.archive != nil {
			root.archive.open = false
		}
		root.workspaceEditor = &workspaceEditor{Workspace: w, Connection: root.Model.WorkspaceConnection(w.ID), HookSession: s}
		root.skillReturn = nil
		root.devices = false
		return
	}
}
func (v *View) agentHooks(c *n.Context, t *n.Theme, key string, e *deviceAgentEditor, info domain.HarnessInfo) {
	if !toolServiceDraftCurrent(e, info.ID) {
		n.Text(c, "保存配置后查看 Hooks").FontSize(12).TextColor(t.TextMuted)
		return
	}
	v.managedHooksView(c, t, v.hookManagementFor(key, info.ID, "", ""))
}
func (v *View) workspaceHooks(c *n.Context, t *n.Theme, e *workspaceEditor) {
	var agents []domain.HarnessInfo
	for _, info := range v.deviceState(e.Connection).Readiness.Harnesses {
		if info.Configured && info.Capabilities.HookManagement {
			agents = append(agents, info)
		}
	}
	if len(agents) == 0 {
		n.Text(c, "此设备暂无支持 Hooks 管理的 Agent").FontSize(12).TextColor(t.TextMuted)
		return
	}
	if !containsHarness(agents, e.Harness) {
		e.Harness = agents[0].ID
	}
	if len(agents) > 1 {
		n.Row(c).FillWidth().Height(32).Justify(n.End).Children(func() {
			label := e.Harness
			var choices []menuChoice
			for _, a := range agents {
				if a.ID == e.Harness {
					label = a.Name
				}
				choices = append(choices, menuChoice{id: a.ID, name: a.Name, checked: a.ID == e.Harness, choose: func() { e.Harness = a.ID }})
			}
			v.choiceMenu(c, t, "workspace-hooks-agent", ghost(c, label).Height(28).FontSize(12), choices)
		})
	}
	v.managedHooksView(c, t, v.hookManagementFor(e.Connection, e.Harness, e.Workspace.ID, ""))
}
func (v *View) hookFeedback(c *n.Context, t *n.Theme, u *hookManagementUI) {
	message := u.message
	if !v.devicePresentationConnected(c, u.key) {
		message = "设备未连接，显示上次结果"
	} else if u.phase == skillLoading && !u.quietRefresh {
		message = "正在读取 Hooks"
	}
	if u.session != "" && u.phase == skillLoaded && !u.catalog.RuntimeKnown && message == "" {
		message = "配置来源 · 当前会话尚未加载"
	}
	frame := n.Column(c.Key("hook-feedback")).FillWidth().Clip()
	retained := n.Local(frame, "text", func() string { return message })
	if message != "" {
		*retained = message
	}
	animatedContentHeight(c, frame, message != "", 180*time.Millisecond, func() float32 {
		n.Text(c, *retained).FontSize(12).FixedLineHeight(20).TextColor(t.TextMuted).PaddingY(4)
		return 0
	})
}
func (v *View) managedHooksView(c *n.Context, t *n.Theme, u *hookManagementUI) {
	if u.phase == skillIdle && v.deviceState(u.key).Connected {
		v.queryHooks(u)
	}
	page, index := "list", 0
	if u.review {
		page, index = "review", 1
	} else if u.detailID != "" {
		page, index = "detail", 1
	}
	configurationTabPanel(c.Key("hooks-navigation:"+u.slot), page, index, configurationPanelFill, func() {
		if u.review {
			v.hookReview(c, t, u)
			return
		}
		if u.detailID != "" {
			v.hookDetail(c, t, u)
			return
		}
		frame := n.Column(c.Key("hook-list-layout")).FillWidth().FillHeight().Grow(1)
		compact := n.Local(frame, "compact", func() bool { return false })
		invalidate := c.Services().Invalidate
		// Both layouts use the actual content pane width after sidebar and zoom.
		frame.DrawOver(func(_ *n.Painter, bounds n.Rect) {
			narrow := bounds.W < hookCompactWidth
			if frame.Valid() && bounds.W > 0 && *compact != narrow {
				*compact = narrow
				invalidate()
			}
		})
		frame.Children(func() {
			v.hookToolbar(c, t, u, *compact)
			v.hookFeedback(c, t, u)
			n.Scroll(c.Key("hook-list:" + u.slot)).FillWidth().FillHeight().Grow(1).TrackScroll(&u.listScroll).PaddingEnd(hookScrollGutter).Label("Hooks 列表").Children(func() { v.hookRows(c, t, u, *compact) })
		})
	}, false)
}

func (v *View) hookToolbar(c *n.Context, t *n.Theme, u *hookManagementUI, compact bool) {
	state := v.deviceState(u.key)
	var agent domain.HarnessDescriptor
	if u.workspace != "" && u.session == "" {
		for _, info := range state.Readiness.Harnesses {
			if info.ID == u.harness {
				agent = domain.HarnessDescriptor{ID: info.ID, Name: info.Name, Icon: info.Icon}
				break
			}
		}
	}
	agentLabel := func() {
		inlineIconText(c, harnessIcon(agent), agent.Name, n.Font{Family: t.Font, Size: configurationValueSize}, 14, 6, t.TextMuted).
			MinWidth(0).MaxWidth(160).Shrink(1).Ellipsis("…").TooltipWhenTruncated(agent.Name)
	}
	n.Row(c.Key("hook-toolbar")).FillWidth().Height(36).Padding(0, hookScrollGutter, 8, 0).Gap(8).AlignItems(n.Center).Children(func() {
		textField(c.Key("search"), &u.query).Height(configurationControlHeight).MinWidth(hookSearchMinWidth).MaxWidth(300).Grow(1).
			FontSize(configurationValueSize).Placeholder("搜索 Hooks").Label("搜索 Hooks").Background(t.Background)
		n.Spacer(c).Grow(1)
		if !compact && agent.ID != "" {
			agentLabel()
		}
		if state.WorkerMinor >= protocol.HookBatchMinor {
			if count := len(reviewableHooks(u)); count != 0 {
				if configurationAction(c, fmt.Sprintf("待审核（%d）", count)).Label("审核待审批 Hooks").Clicked() {
					u.review = true
					u.reviewScroll = n.ScrollState{}
					u.reviewSelection = make(map[string]bool)
				}
			}
		}
		if iconButton(c, refreshIcon, "刷新 Hooks").Disabled(!state.Connected || u.phase == skillLoading || u.checking).Clicked() {
			v.queryHooks(u)
		}
	})
	if compact && agent.ID != "" {
		n.Row(c).FillWidth().Height(configurationTextLine).PaddingEnd(hookScrollGutter).Justify(n.End).Children(agentLabel)
	}
}

func reviewableHooks(u *hookManagementUI) []domain.HookEntry {
	if u.archived {
		return nil
	}
	var entries []domain.HookEntry
	for _, h := range u.catalog.Entries {
		if h.CanTrust && hookOwned(u, h) {
			entries = append(entries, h)
		}
	}
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].Event < entries[j].Event })
	return entries
}

func (v *View) hookReview(c *n.Context, t *n.Theme, u *hookManagementUI) {
	entries := reviewableHooks(u)
	writable := v.hookWritable(u) && v.deviceState(u.key).WorkerMinor >= protocol.HookBatchMinor
	all := make([]domain.HookDefinitionRef, 0, len(entries))
	var selected []domain.HookDefinitionRef
	n.Column(c).FillWidth().FillHeight().Grow(1).Children(func() {
		v.hookSubpageHeader(c, u, func() {
			u.review = false
			clear(u.reviewSelection)
		})
		v.hookFeedback(c, t, u)
		n.Scroll(c.Key("hook-review:" + u.slot)).FillWidth().FillHeight().Grow(1).TrackScroll(&u.reviewScroll).PaddingEnd(hookScrollGutter).Label("待审核的 Hook 定义").Children(func() {
			if len(entries) == 0 {
				n.Text(c, "没有待审核的 Hooks").FontSize(12).TextColor(t.TextMuted).PaddingY(16)
			}
			for _, h := range entries {
				definition := domain.HookDefinitionRef{ID: h.ID, DefinitionRevision: h.DefinitionRevision}
				all = append(all, definition)
				n.Column(c.Key(h.ID)).FillWidth().Padding(12, 0, 16, 0).Gap(6).BorderWidth(0, 0, .5, 0).BorderColor(t.Border).Children(func() {
					n.Row(c).FillWidth().AlignItems(n.Baseline).Gap(8).Children(func() {
						checked := u.reviewSelection[h.ID]
						if configurationCheckbox(c, &checked, "", n.Font{Family: t.Font, Size: 13, Weight: 400}, h.Title()).
							Width(24).Height(28).Label("选择 Hook：" + h.Title()).Disabled(!writable).Changed() {
							if u.reviewSelection == nil {
								u.reviewSelection = make(map[string]bool)
							}
							u.reviewSelection[h.ID] = checked
						}
						if checked {
							selected = append(selected, definition)
						}
						n.Text(c, h.Title()).FontSize(14).FixedLineHeight(20).Grow(1).MinWidth(0)
						state := hookTrustLabel(h.Trust)
						if !h.Enabled {
							state += " · 已停用"
						}
						n.Text(c, state).FontSize(12).FixedLineHeight(20).TextColor(t.TextMuted)
					})
					n.Text(c, hookDefinition(h)).Font("monospace").FontSize(13).FixedLineHeight(21).FillWidth().Padding(12).Radius(5).Background(t.Surface).Selectable()
					n.Text(c, h.SourcePath).FontSize(12).FixedLineHeight(20).TextColor(t.TextMuted).Selectable()
					if h.Matcher != "" {
						hookMetadata(c, t, "匹配", h.Matcher)
					}
				})
			}
		})
		n.Row(c).FillWidth().MinHeight(48).Padding(12, 8, 0, 0).Gap(8).AlignItems(n.Center).BorderWidth(.5, 0, 0, 0).BorderColor(t.Border).Children(func() {
			n.Spacer(c).Grow(1)
			if len(all) > 0 {
				label := fmt.Sprintf("信任全部（%d）", len(all))
				if configurationAction(c.Key("trust-all"), label).Disabled(!writable).Clicked() {
					v.submitHookChange(u, domain.HookChange{Action: domain.HookTrustDefinitions, Definitions: all})
				}
			}
			label := "信任所选"
			if len(selected) != 0 {
				label = fmt.Sprintf("信任所选（%d）", len(selected))
			}
			if u.checking && u.pending != nil {
				label = "正在保存…"
			}
			font := n.Font{Family: t.Font, Size: configurationValueSize, Weight: 500}
			countSlot := strings.Repeat("8", len(fmt.Sprint(len(entries))))
			textWidth, _ := n.ShapeText("信任所选（"+countSlot+"）", font, 0).Size()
			button := n.PrimaryButton(c.Key("trust-selected"), label).Width(textWidth + 24).Height(configurationControlHeight).
				PaddingX(12).Radius(6).FontSize(font.Size).FontWeight(font.Weight).Disabled(!writable || len(selected) == 0)
			if controlFeedback(c, button, 6, true).Clicked() {
				v.submitHookChange(u, domain.HookChange{Action: domain.HookTrustDefinitions, Definitions: selected})
			}
		})
	})
}

// Stable slots share the first line. The independent 28 DIP switches and arrow
// buttons occupy that line, never the geometric centre of the two-line row.
func (v *View) hookRows(c *n.Context, t *n.Theme, u *hookManagementUI, compact bool) {
	entries := append([]domain.HookEntry(nil), u.catalog.Entries...)
	sort.SliceStable(entries, func(i, j int) bool {
		a, b := entries[i], entries[j]
		groupOrder := func(scope domain.HookScope) int {
			if scope == domain.HookProject {
				return 0
			}
			if scope == domain.HookUnknown {
				return 2
			}
			return 1
		}
		if groupOrder(a.Scope) != groupOrder(b.Scope) {
			return groupOrder(a.Scope) < groupOrder(b.Scope)
		}
		if a.Event != b.Event {
			return a.Event < b.Event
		}
		return a.ID < b.ID
	})
	query := strings.ToLower(strings.TrimSpace(u.query))
	count := 0
	group := ""
	for _, h := range entries {
		if u.workspace == "" && h.Scope == domain.HookProject {
			continue
		}
		summary := hookRowSummary(h)
		trust := hookTrustLabel(h.Trust)
		if query != "" && !strings.Contains(strings.ToLower(h.Title()+" "+h.Event+" "+summary+" "+h.SourcePath+" "+hookDefinition(h)+" "+trust), query) {
			continue
		}
		count++
		if label := hookToggleProgress(u, h.ID); label != "" {
			trust = label
		}
		inherited := u.workspace != "" && h.Scope != domain.HookProject && h.Scope != domain.HookUnknown
		if u.workspace != "" {
			name := "工作区"
			if h.Scope == domain.HookUnknown {
				name = "其他来源"
			}
			if inherited {
				name = "全局 · 继承"
			}
			if group != name {
				group = name
				n.Row(c.Key("group:" + name)).FillWidth().Height(36).AlignItems(n.Center).Children(func() {
					n.Text(c, name).FontSize(11).TextColor(t.TextMuted)
					n.Spacer(c).Grow(1)
					if inherited {
						if configurationAction(c, "前往设备设置").Label("在设备设置中管理 Hooks").Clicked() {
							v.openHookDeviceManagement(u, "")
						}
					}
				})
			}
		}
		n.Row(c.Key(h.ID)).FillWidth().Height(hookRowHeight).Padding(8, 0, 8, 0).Gap(8).AlignItems(n.Start).BorderWidth(0, 0, .5, 0).BorderColor(t.Border).Children(func() {
			open := control(c.Key("open"), 5).Grow(1).MinWidth(0).Height(48).Padding(0, 0).Justify(n.Start).Label("查看 Hook：" + h.Title())
			open.Children(func() {
				n.Column(c).FillWidth().MinWidth(0).Children(func() {
					n.Row(c).FillWidth().Height(28).Gap(12).AlignItems(n.Baseline).Children(func() {
						n.Text(c, h.Title()).FontSize(configurationLabelSize).FixedLineHeight(configurationTextLine).Grow(1).MinWidth(0).SingleLine().Ellipsis("…").TooltipWhenTruncated(h.Title())
						if !compact {
							hookColumnText(c, t, h.Title(), trust, 60)
						}
					})
					n.Row(c).FillWidth().Height(configurationTextLine).Gap(8).AlignItems(n.Baseline).Children(func() {
						n.Text(c, summary).FontSize(configurationValueSize).FixedLineHeight(configurationTextLine).Grow(1).MinWidth(0).
							SingleLine().Ellipsis("…").TextColor(t.TextMuted).TooltipWhenTruncated(summary)
						if compact {
							n.Text(c, trust).FontSize(configurationValueSize).FixedLineHeight(configurationTextLine).Shrink(0).TextColor(t.TextMuted)
						}
					})
				})
			})
			if open.Clicked() {
				u.detailID = h.ID
				u.expanded = false
				u.detailScroll = n.ScrollState{}
			}
			n.Column(c).Width(48).Height(28).Justify(n.Center).AlignItems(n.End).Transform(n.Translation(0, hookFirstLineControlOffset(h.Title(), t))).Children(func() {
				if hookOwned(u, h) && h.CanEnable {
					enabled := h.Enabled
					if confirmedConfigurationSwitch(c.Key("enabled"), &enabled, h.Enabled).Label("启停 Hook：" + h.Title()).Disabled(!v.hookWritable(u)).Changed() {
						v.changeHook(u, h, domain.HookSetEnabled)
					}
				} else {
					label := "已停用"
					if h.Enabled {
						label = "已启用"
					}
					n.Text(c, label).FontSize(11).TextColor(t.TextMuted).Tooltip(h.ReadOnlyReason)
				}
			})
			if iconButton(c, rightChevron, "查看 Hook 详情："+h.Title()).Transform(n.Translation(0, hookFirstLineControlOffset(h.Title(), t))).Clicked() {
				u.detailID = h.ID
				u.expanded = false
				u.detailScroll = n.ScrollState{}
			}
		})
	}
	if count == 0 && u.phase != skillLoading {
		label := "没有 Hook"
		if query != "" {
			label = "没有匹配的 Hook"
		}
		n.Text(c, label).FontSize(12).TextColor(t.TextMuted).PaddingY(24)
	}
	for i, warning := range u.catalog.Warnings {
		n.Text(c.Key(i), warning).FontSize(12).FixedLineHeight(20).TextColor(t.TextMuted).PaddingY(4)
	}
}

func nativeHookEvents(h domain.HookEntry) string {
	if h.Name != "" {
		return h.Event
	}
	return ""
}

func hookRowSummary(h domain.HookEntry) string {
	name := h.Plugin
	if h.Kind == "tool" && h.Service != "" && h.Tool != "" {
		name = hookDefinition(h)
	} else if name == "" && h.SourcePath != "" {
		name = path.Base(h.SourcePath)
	}
	var parts []string
	for _, part := range []string{h.Source, nativeHookEvents(h), h.Matcher, name} {
		if part != "" {
			parts = append(parts, part)
		}
	}
	return strings.Join(parts, " · ")
}

func hookColumnText(c *n.Context, t *n.Theme, primary, label string, width float32) {
	font := n.Font{Family: t.Font, Size: 13, Weight: 400}
	offset := inlineFontMetrics(label, font).center - inlineFontMetrics(primary, font).center
	n.Text(c, label).FontSize(13).FixedLineHeight(20).Width(width).SingleLine().Ellipsis("…").TextColor(t.TextMuted).Transform(n.Translation(0, offset))
}

func (v *View) hookSubpageHeader(c *n.Context, u *hookManagementUI, back func()) {
	n.Row(c).FillWidth().Height(configurationControlHeight).PaddingEnd(hookScrollGutter).
		Margin(0, 0, configurationSubpageHeaderGap, 0).Gap(8).AlignItems(n.Center).Children(func() {
		if configurationBackAction(c.Key("back"), "Hooks", "返回 Hooks 列表").Clicked() {
			back()
		}
		n.Spacer(c).Grow(1)
		if iconButton(c, refreshIcon, "刷新 Hooks").Disabled(!v.deviceState(u.key).Connected || u.phase == skillLoading || u.checking).Clicked() {
			v.queryHooks(u)
		}
	})
}

func (v *View) hookDetail(c *n.Context, t *n.Theme, u *hookManagementUI) {
	var h *domain.HookEntry
	for i := range u.catalog.Entries {
		if u.catalog.Entries[i].ID == u.detailID {
			h = &u.catalog.Entries[i]
			break
		}
	}
	n.Column(c).FillWidth().FillHeight().Grow(1).Children(func() {
		v.hookSubpageHeader(c, u, func() { u.detailID = "" })
		v.hookFeedback(c, t, u)
		n.Scroll(c.Key("hook-detail:" + u.slot)).FillWidth().FillHeight().Grow(1).TrackScroll(&u.detailScroll).PaddingEnd(hookScrollGutter).Label("Hook 定义").Children(func() {
			if h == nil {
				n.Text(c, "定义已变化，请返回列表重新审核").FontSize(12).TextColor(t.TextMuted)
				return
			}
			n.Column(c).FillWidth().PaddingEnd(0).Gap(16).Children(func() {
				n.Row(c).FillWidth().MinHeight(28).Gap(12).AlignItems(n.Baseline).Children(func() {
					n.Text(c, h.Title()).FontSize(18).FixedLineHeight(28).Grow(1).MinWidth(0)
					n.Text(c, hookTrustLabel(h.Trust)).FontSize(12).TextColor(t.TextMuted).Transform(n.Translation(0, inlineFontMetrics(hookTrustLabel(h.Trust), n.Font{Family: t.Font, Size: 12, Weight: 400}).center-inlineFontMetrics(h.Title(), n.Font{Family: t.Font, Size: 18, Weight: 400}).center))
				})
				n.Text(c, hookDefinition(*h)).Font("monospace").FontSize(13).FixedLineHeight(21).FillWidth().Padding(12).Radius(5).Background(t.Surface).Selectable()
				n.Text(c, h.SourcePath).FontSize(12).FixedLineHeight(20).TextColor(t.TextMuted).Selectable()
				if h.Matcher != "" {
					hookMetadata(c, t, "匹配", h.Matcher)
				}
				if h.StatusMessage != "" {
					n.Text(c, h.StatusMessage).FontSize(12).FixedLineHeight(20).TextColor(t.TextMuted)
				}
				const disclosureLabel = "详细信息"
				font := n.Font{Family: t.Font, Size: configurationValueSize, Weight: 400}
				disclosure := n.ButtonBase(c.Key("disclosure")).Height(configurationControlHeight).AlignSelf(n.Start).
					Justify(n.Start).Radius(4).Label(disclosureLabel).Expanded(u.expanded)
				color := textHoverColor(c, disclosure, t.TextMuted)
				disclosure.FocusRing(disclosure.FocusVisible())
				disclosure.Children(func() {
					n.Row(c).Gap(6).AlignItems(n.Baseline).Children(func() {
						angle := float32(-90)
						if u.expanded {
							angle = 0
						}
						n.Text(c, disclosureLabel).FontSize(font.Size).FontWeight(font.Weight).FixedLineHeight(configurationTextLine).TextColor(color)
						inlineSymbol(c.Key("arrow"), chevron, disclosureLabel, font, 14, color, angle)
					})
				})
				if disclosure.Clicked() {
					u.expanded = !u.expanded
				}

				frame := n.Column(c.Key("metadata")).FillWidth().Clip()
				animatedContentHeight(c, frame, u.expanded, 180*time.Millisecond, func() float32 {
					n.Column(c).FillWidth().Gap(8).Children(func() {
						hookMetadata(c, t, "设备", v.Model.DeviceName(u.device))
						if u.catalog.Directory != "" {
							hookMetadata(c, t, "执行目录", u.catalog.Directory)
						}
						kind := "未知"
						if h.Kind == "command" {
							kind = "命令"
						} else if h.Kind == "tool" {
							kind = "工具"
						}
						hookMetadata(c, t, "类型", kind)
						hookMetadata(c, t, "超时", fmt.Sprintf("%d 秒", h.TimeoutSeconds))
						mode := "同步"
						if h.Async {
							mode = "异步"
						}
						hookMetadata(c, t, "执行方式", mode)
						if h.Plugin != "" {
							hookMetadata(c, t, "插件", h.Plugin)
						}
						hookMetadata(c, t, "指纹", h.Fingerprint)
					})
					return 0
				})
			})
		})
		if h != nil {
			n.Row(c).FillWidth().MinHeight(48).Padding(12, 8, 0, 0).Gap(8).AlignItems(n.Center).BorderWidth(.5, 0, 0, 0).BorderColor(t.Border).Children(func() {
				if !hookOwned(u, *h) {
					if h.Scope == domain.HookUnknown {
						n.Text(c, h.ReadOnlyReason).FontSize(12).TextColor(t.TextMuted)
						return
					}
					n.Spacer(c).Grow(1)
					if configurationAction(c, "前往设备设置").Label("在设备设置中管理 Hooks").Clicked() {
						v.openHookDeviceManagement(u, h.ID)
					}
					return
				}
				if h.CanEnable {
					enabled := h.Enabled
					if confirmedConfigurationSwitch(c, &enabled, h.Enabled).Label("启停 Hook：" + h.Title()).Disabled(!v.hookWritable(u)).Changed() {
						v.changeHook(u, *h, domain.HookSetEnabled)
					}
					label := hookToggleProgress(u, h.ID)
					if label == "" {
						label = "启用"
					}
					n.Text(c, label).FontSize(12)
				} else {
					n.Text(c, h.ReadOnlyReason).FontSize(12).TextColor(t.TextMuted)
				}
				n.Spacer(c).Grow(1)
				if h.CanTrust {
					label := "信任此版本"
					if u.checking && u.pending != nil && u.pending.ID == h.ID && u.pending.Action == domain.HookTrustDefinition {
						label = "正在保存…"
					}
					if configurationAction(c, label).Disabled(!v.hookWritable(u)).Clicked() {
						v.changeHook(u, *h, domain.HookTrustDefinition)
					}
				}
			})
		}
	})
}
func hookToggleProgress(u *hookManagementUI, id string) string {
	if !u.checking || u.pending == nil || u.pending.ID != id || u.pending.Action != domain.HookSetEnabled {
		return ""
	}
	if u.pending.Enabled {
		return "正在启用"
	}
	return "正在停用"
}
func hookMetadata(c *n.Context, t *n.Theme, label, value string) {
	n.Row(c.Key(label)).FillWidth().Gap(12).AlignItems(n.Baseline).Children(func() {
		n.Text(c, label).Width(64).FontSize(12).FixedLineHeight(20).TextColor(t.TextMuted)
		n.Text(c, value).FontSize(12).FixedLineHeight(20).Grow(1).MinWidth(0).Selectable()
	})
}
func (v *View) openHookDeviceManagement(u *hookManagementUI, id string) {
	if !v.openWorkspaceAgentManagement(u.key, u.harness, "Hooks") {
		return
	}
	target := v.hookManagementFor(u.key, u.harness, "", "")
	target.review = false
	target.detailID = id
	target.phase = skillIdle
	v.queryHooks(target)
}

// A 20 DIP text line keeps its native baseline. Its optical centre comes from
// the shared H/国 ink metrics; controls keep their full 28 DIP hit area.
func hookFirstLineControlOffset(label string, t *n.Theme) float32 {
	return (20-configurationControlHeight)/2 - inlineCenterOffset(label, n.Font{Family: t.Font, Size: 13, Weight: 400})
}
