package ui

import (
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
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
	listScroll, detailScroll, reviewScroll                          *n.ScrollState
}

func (u *hookManagementUI) scrollStates() (*n.ScrollState, *n.ScrollState, *n.ScrollState) {
	if u.listScroll == nil {
		u.listScroll = n.NewScrollState()
	}
	if u.detailScroll == nil {
		u.detailScroll = n.NewScrollState()
	}
	if u.reviewScroll == nil {
		u.reviewScroll = n.NewScrollState()
	}
	return u.listScroll, u.detailScroll, u.reviewScroll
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
		next := &hookManagementUI{
			slot:         slot,
			key:          key,
			device:       device,
			harness:      harness,
			workspace:    workspace,
			session:      session,
			epoch:        state.ConnectionEpoch,
			identity:     string(b),
			archived:     identity.WorkspaceArchived || identity.Session.Archived,
			listScroll:   n.NewScrollState(),
			detailScroll: n.NewScrollState(),
			reviewScroll: n.NewScrollState(),
		}
		if u != nil {
			ls, ds, rs := u.scrollStates()
			next.catalog = u.catalog
			next.catalog.RuntimeKnown = false
			next.query = u.query
			next.detailID = u.detailID
			next.listScroll = ls
			next.detailScroll = ds
			next.review = u.review
			next.reviewScroll = rs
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
		v.bump(v.signals().hooksRev)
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
	v.bump(v.signals().hooksRev)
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
			v.bump(v.signals().hooksRev)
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
		v.bump(v.signals().hooksRev)
	}}) {
		u.phase = skillFailed
		u.message = "设备操作繁忙，请重试"
		v.bump(v.signals().hooksRev)
	}
}

func (v *View) queryHookOperation(u *hookManagementUI) {
	if u.pending == nil || u.checking || v.Controller == nil || !v.deviceState(u.key).Connected {
		return
	}
	in := *u.pending
	u.checking = true
	v.bump(v.signals().hooksRev)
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
			v.bump(v.signals().hooksRev)
			return
		}
		v.settleHookChange(u, in, b, err)
		if u.pending != nil && !u.checking {
			v.readHookCatalog(u, true, false)
		}
		v.bump(v.signals().hooksRev)
	}}) {
		u.checking = false
		u.phase = skillFailed
		u.message = "结果未确认，请刷新核对"
		v.bump(v.signals().hooksRev)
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
		v.bump(v.signals().hooksRev)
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
		v.bump(v.signals().hooksRev)
		return
	}
	u.message = ""
	if result.AdoptionPending {
		u.message = result.Message
	}
	if result.Catalog != nil && result.Catalog.Revision != "" && in.Observed(*result.Catalog) {
		u.setCatalog(*result.Catalog)
		u.phase = skillLoaded
		v.bump(v.signals().hooksRev)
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
	v.bump(v.signals().hooksRev)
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
		v.bump(v.signals().hooksRev)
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
		root.Sync()
		return
	}
}

func (v *View) agentHooks(t *n.Theme, key string, e *deviceAgentEditor, info domain.HarnessInfo) {
	n.Show(func() bool {
		v.signals().devicesRev.Get()
		v.signals().hooksRev.Get()
		return toolServiceDraftCurrent(e, info.ID)
	}, func() {
		n.DynamicOn(func() *hookManagementUI {
			_ = v.signals().devicesRev.Get()
			_ = v.signals().hooksRev.Get()
			_ = v.signals().sidebarRev.Get()
			return v.hookManagementFor(key, info.ID, "", "")
		}, func(u *hookManagementUI) {
			v.managedHooksView(t, u)
		})
	}, func() {
		n.Text("保存配置后查看 Hooks").Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
	})
}

func (v *View) workspaceHooks(t *n.Theme, e *workspaceEditor) {
	n.DynamicOn(func() string {
		v.signals().devicesRev.Get()
		v.signals().hooksRev.Get()
		v.signals().workspaceEditorRev.Get()
		var ids []string
		for _, info := range v.deviceState(e.Connection).Readiness.Harnesses {
			if info.Configured && info.Capabilities.HookManagement {
				ids = append(ids, info.ID)
			}
		}
		return fmt.Sprintf("%s|%s|%s", e.Connection, e.Harness, strings.Join(ids, ","))
	}, func(_ string) {
		var agents []domain.HarnessInfo
		for _, info := range v.deviceState(e.Connection).Readiness.Harnesses {
			if info.Configured && info.Capabilities.HookManagement {
				agents = append(agents, info)
			}
		}
		if len(agents) == 0 {
			n.Text("此设备暂无支持 Hooks 管理的 Agent").Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
			return
		}
		if !containsHarness(agents, e.Harness) {
			e.Harness = agents[0].ID
		}
		if len(agents) > 1 {
			n.Row().Style(style.Width(style.Fill), style.Height(32), style.Justify(style.End)).Children(func() {
				label := e.Harness
				var choices []menuChoice
				for _, a := range agents {
					a := a
					if a.ID == e.Harness {
						label = a.Name
					}
					choices = append(choices, menuChoice{id: a.ID, name: a.Name, checked: a.ID == e.Harness, choose: func() {
						e.Harness = a.ID
						v.bump(v.signals().hooksRev)
					}})
				}
				v.choiceMenu(t, "workspace-hooks-agent", ghost(label).Style(style.Height(28), style.FontSize(12)), choices)
			})
		}
		n.DynamicOn(func() *hookManagementUI {
			_ = v.signals().devicesRev.Get()
			_ = v.signals().hooksRev.Get()
			_ = v.signals().sidebarRev.Get()
			return v.hookManagementFor(e.Connection, e.Harness, e.Workspace.ID, "")
		}, func(u *hookManagementUI) {
			v.managedHooksView(t, u)
		})
	})
}

func (v *View) hookFeedback(_ *n.Theme, u *hookManagementUI) {
	currentMessage := func() string {
		v.signals().hooksRev.Get()
		v.signals().devicesRev.Get()
		message := u.message
		if !v.devicePresentationConnected(u.key) {
			message = "设备未连接，显示上次结果"
		} else if u.phase == skillLoading && !u.quietRefresh {
			message = "正在读取 Hooks"
		}
		if u.session != "" && u.phase == skillLoaded && !u.catalog.RuntimeKnown && message == "" {
			message = "配置来源 · 当前会话尚未加载"
		}
		return message
	}
	retained := n.NewSignal(n.Untrack(currentMessage))
	n.Watch(currentMessage, func(msg, _ string) {
		if msg != "" {
			retained.Set(msg)
		}
	})
	frame := n.Column().Key("hook-feedback").Style(style.Width(style.Fill), style.Overflow(style.Clip))
	animatedContentHeight(frame, func() bool { return currentMessage() != "" }, 180*time.Millisecond, func() {
		n.Text(retained).Style(style.FontSize(12), style.FixedLineHeight(20), style.TextColor(style.Palette.TextMuted), style.Padding(4, 0, 4, 0))
	})
}

func (v *View) managedHooksView(t *n.Theme, u *hookManagementUI) {
	if u.phase == skillIdle && v.deviceState(u.key).Connected {
		v.queryHooks(u)
	}
	n.Effect(func() {
		v.signals().hooksRev.Get()
		v.signals().devicesRev.Get()
		if u.phase == skillIdle && v.deviceState(u.key).Connected {
			v.queryHooks(u)
		}
	})

	selectedPage := func() (string, int) {
		v.signals().hooksRev.Get()
		if u.review {
			return "review", 1
		}
		if u.detailID != "" {
			return "detail", 1
		}
		return "list", 0
	}

	configurationTabPanel(selectedPage, configurationPanelFill, func(page string) {
		if page == "review" {
			v.hookReview(t, u)
			return
		}
		if page == "detail" {
			v.hookDetail(t, u)
			return
		}
		listScroll, _, _ := u.scrollStates()
		frame := n.Column().Key("hook-list-layout").Style(style.Width(style.Fill), style.Height(style.Fill), style.Grow(1))
		frameSize := frame.Size()
		compact := n.NewMemo(func() bool {
			w := frameSize.Get().Width
			return w > 0 && w < hookCompactWidth
		})
		frame.Children(func() {
			v.hookToolbar(t, u, compact)
			v.hookFeedback(t, u)
			n.ScrollView().Key("hook-list:"+u.slot).Style(style.Width(style.Fill), style.Height(style.Fill), style.Grow(1), style.PaddingEnd(hookScrollGutter)).TrackScroll(listScroll).Label("Hooks 列表").Children(func() {
				n.DynamicOn(func() [3]uint64 {
					var c uint64
					if compact.Get() {
						c = 1
					}
					return [3]uint64{v.signals().hooksRev.Get(), v.signals().devicesRev.Get(), c}
				}, func(_ [3]uint64) {
					v.hookRows(t, u, compact.Peek())
				})
			})
		})
	}, false).Key("hooks-panel:" + u.slot)
}

func (v *View) hookToolbar(t *n.Theme, u *hookManagementUI, compact *n.Memo[bool]) {
	getAgent := func() domain.HarnessDescriptor {
		var agent domain.HarnessDescriptor
		if u.workspace != "" && u.session == "" {
			for _, info := range v.deviceState(u.key).Readiness.Harnesses {
				if info.ID == u.harness {
					agent = domain.HarnessDescriptor{ID: info.ID, Name: info.Name, Icon: info.Icon}
					break
				}
			}
		}
		return agent
	}
	agentLabel := func() {
		agent := getAgent()
		if agent.ID == "" {
			return
		}
		inlineIconText(harnessIcon(agent), agent.Name, n.Font{Family: t.Font, Size: configurationValueSize}, 14, 6, style.Palette.TextMuted).
			Style(style.MinWidth(0), style.MaxWidth(160), style.Shrink(1), style.Ellipsis("…")).TooltipTruncated()
	}
	n.Row().Key("hook-toolbar").Style(style.Width(style.Fill), style.Height(36), style.Padding(0, hookScrollGutter, 8, 0), style.Gap(8), style.Align(style.Center)).Children(func() {
		querySig := v.stringSignal("hook-query:"+u.slot, &u.query)
		textField(querySig).Placeholder("搜索 Hooks").OnChange(func() {
			v.bump(v.signals().hooksRev)
		}).Key("hook-search:"+u.slot).Style(style.Height(configurationControlHeight), style.MinWidth(hookSearchMinWidth), style.MaxWidth(300), style.Grow(1), style.FontSize(configurationValueSize), style.Background(style.Palette.Background)).Label("搜索 Hooks")
		n.Spacer().Style(style.Grow(1))
		n.Show(func() bool {
			v.signals().devicesRev.Get()
			return !compact.Get() && getAgent().ID != ""
		}, agentLabel)
		n.DynamicOn(func() int {
			v.signals().hooksRev.Get()
			v.signals().devicesRev.Get()
			if v.deviceState(u.key).WorkerMinor < protocol.HookBatchMinor {
				return 0
			}
			return len(reviewableHooks(u))
		}, func(count int) {
			if count == 0 {
				return
			}
			configurationAction(fmt.Sprintf("待审核（%d）", count)).Key("hook-review-open").Label("审核待审批 Hooks").OnClick(func() {
				u.review = true
				u.reviewScroll = n.NewScrollState()
				u.reviewSelection = make(map[string]bool)
				v.bump(v.signals().hooksRev)
			})
		})
		iconButton(refreshIcon, "刷新 Hooks").Disabled(func() bool {
			v.signals().hooksRev.Get()
			v.signals().devicesRev.Get()
			return !v.deviceState(u.key).Connected || u.phase == skillLoading || u.checking
		}).OnClick(func() {
			v.queryHooks(u)
		})
	})
	n.Show(func() bool {
		v.signals().devicesRev.Get()
		return compact.Get() && getAgent().ID != ""
	}, func() {
		n.Row().Style(style.Width(style.Fill), style.Height(configurationTextLine), style.PaddingEnd(hookScrollGutter), style.Justify(style.End)).Children(agentLabel)
	})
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

func (v *View) hookReview(t *n.Theme, u *hookManagementUI) {
	_, _, reviewScroll := u.scrollStates()
	n.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Grow(1)).Children(func() {
		v.hookSubpageHeader(u, func() {
			u.review = false
			clear(u.reviewSelection)
			v.bump(v.signals().hooksRev)
		})
		v.hookFeedback(t, u)
		n.DynamicOn(func() [2]uint64 {
			return [2]uint64{v.signals().hooksRev.Get(), v.signals().devicesRev.Get()}
		}, func(_ [2]uint64) {
			entries := reviewableHooks(u)
			writable := v.hookWritable(u) && v.deviceState(u.key).WorkerMinor >= protocol.HookBatchMinor
			all := make([]domain.HookDefinitionRef, 0, len(entries))
			var selected []domain.HookDefinitionRef
			n.ScrollView().Key("hook-review:"+u.slot).Style(style.Width(style.Fill), style.Height(style.Fill), style.Grow(1), style.PaddingEnd(hookScrollGutter)).TrackScroll(reviewScroll).Label("待审核的 Hook 定义").Children(func() {
				if len(entries) == 0 {
					n.Text("没有待审核的 Hooks").Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.Padding(16, 0, 16, 0))
				}
				for _, h := range entries {
					h := h
					definition := domain.HookDefinitionRef{ID: h.ID, DefinitionRevision: h.DefinitionRevision}
					all = append(all, definition)
					checked := u.reviewSelection[h.ID]
					if checked {
						selected = append(selected, definition)
					}
					n.Column().Key(h.ID).Style(style.Width(style.Fill), style.Padding(12, 0, 16, 0), style.Gap(6), style.BorderColor(style.Palette.Border), style.BorderWidth(0, 0, .5, 0)).Children(func() {
						n.Row().Style(style.Width(style.Fill), style.Align(style.Baseline), style.Gap(8)).Children(func() {
							checkedSig := n.NewSignal(checked)
							configurationCheckbox(checkedSig, "", n.Font{Family: t.Font, Size: 13, Weight: 400}, h.Title()).
								Style(style.Width(24), style.Height(28)).Label("选择 Hook：" + h.Title()).Disabled(!writable).OnChange(func() {
								if u.reviewSelection == nil {
									u.reviewSelection = make(map[string]bool)
								}
								u.reviewSelection[h.ID] = checkedSig.Peek()
								v.bump(v.signals().hooksRev)
							})
							n.Text(h.Title()).Style(style.FontSize(14), style.FixedLineHeight(20), style.Grow(1), style.MinWidth(0))
							state := hookTrustLabel(h.Trust)
							if !h.Enabled {
								state += " · 已停用"
							}
							n.Text(state).Style(style.FontSize(12), style.FixedLineHeight(20), style.TextColor(style.Palette.TextMuted))
						})
						n.Text(hookDefinition(h)).Style(style.Font("monospace"), style.FontSize(13), style.FixedLineHeight(21), style.Width(style.Fill), style.Padding(12), style.Radius(5), style.Background(style.Palette.Surface)).Selectable()
						n.Text(h.SourcePath).Style(style.FontSize(12), style.FixedLineHeight(20), style.TextColor(style.Palette.TextMuted)).Selectable()
						if h.Matcher != "" {
							hookMetadata(t, "匹配", h.Matcher)
						}
					})
				}
			})
			n.Row().Style(style.Width(style.Fill), style.MinHeight(48), style.Padding(12, 8, 0, 0), style.Gap(8), style.Align(style.Center), style.BorderColor(style.Palette.Border), style.BorderWidth(.5, 0, 0, 0)).Children(func() {
				n.Spacer().Style(style.Grow(1))
				if len(all) > 0 {
					label := fmt.Sprintf("信任全部（%d）", len(all))
					configurationAction(label).Key("trust-all").Disabled(!writable).OnClick(func() {
						v.submitHookChange(u, domain.HookChange{Action: domain.HookTrustDefinitions, Definitions: all})
					})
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
				textWidth := n.ShapeText("信任所选（"+countSlot+"）", fontStyleAttr(font), 0).Width
				button := n.PrimaryButton(label).Key("trust-selected").Style(style.Width(textWidth+24), style.Height(configurationControlHeight), style.Padding(0, 12, 0, 12), style.Radius(6), style.FontSize(font.Size), style.FontWeight(style.Weight(font.Weight))).Disabled(!writable || len(selected) == 0)
				controlFeedback(button, 6, true).OnClick(func() {
					v.submitHookChange(u, domain.HookChange{Action: domain.HookTrustDefinitions, Definitions: selected})
				})
			})
		})
	})
}

// Stable slots share the first line. The independent 28 DIP switches and arrow
// buttons occupy that line, never the geometric centre of the two-line row.
func (v *View) hookRows(t *n.Theme, u *hookManagementUI, compact bool) {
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
		h := h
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
				n.Row().Key("group:"+name).Style(style.Width(style.Fill), style.Height(36), style.Align(style.Center)).Children(func() {
					n.Text(name).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted))
					n.Spacer().Style(style.Grow(1))
					if inherited {
						configurationAction("前往设备设置").Label("在设备设置中管理 Hooks").OnClick(func() {
							v.openHookDeviceManagement(u, "")
						})
					}
				})
			}
		}
		n.Row().Key(h.ID).Style(style.Width(style.Fill), style.Height(hookRowHeight), style.Padding(8, 0, 8, 0), style.Gap(8), style.Align(style.Start), style.BorderColor(style.Palette.Border), style.BorderWidth(0, 0, .5, 0)).Children(func() {
			open := control(5).Key("hook-open:"+h.ID).Style(style.Grow(1), style.MinWidth(0), style.Height(48), style.Padding(0, 0), style.Justify(style.Start)).Label("查看 Hook：" + h.Title())
			open.Children(func() {
				n.Column().Style(style.Width(style.Fill), style.MinWidth(0)).Children(func() {
					n.Row().Style(style.Width(style.Fill), style.Height(28), style.Gap(12), style.Align(style.Baseline)).Children(func() {
						n.Text(h.Title()).Style(style.FontSize(configurationLabelSize), style.FixedLineHeight(configurationTextLine), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…")).TooltipTruncated()
						if !compact {
							hookColumnText(t, h.Title(), trust, 76)
						}
					})
					n.Row().Style(style.Width(style.Fill), style.Height(configurationTextLine), style.Gap(8), style.Align(style.Baseline)).Children(func() {
						n.Text(summary).Style(style.FontSize(configurationValueSize), style.FixedLineHeight(configurationTextLine), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"), style.TextColor(style.Palette.TextMuted)).TooltipTruncated()
						if compact {
							n.Text(trust).Style(style.FontSize(configurationValueSize), style.FixedLineHeight(configurationTextLine), style.NoShrink(true), style.TextColor(style.Palette.TextMuted))
						}
					})
				})
			})
			openDetail := func() {
				u.detailID = h.ID
				u.expanded = false
				u.detailScroll = n.NewScrollState()
				v.bump(v.signals().hooksRev)
			}
			open.OnClick(openDetail)
			firstLineOffset := hookFirstLineControlOffset(h.Title(), t)
			n.Column().Style(style.Width(48), style.Height(28), style.Justify(style.Center), style.Align(style.End), style.Y(firstLineOffset)).Children(func() {
				if hookOwned(u, h) && h.CanEnable {
					enabledSig := n.NewSignal(h.Enabled)
					confirmedConfigurationSwitch(enabledSig, func() bool { return h.Enabled }).Key("hook-switch:" + h.ID).Label("启停 Hook：" + h.Title()).Disabled(!v.hookWritable(u)).OnChange(func() {
						v.changeHook(u, h, domain.HookSetEnabled)
					})
				} else {
					label := "已停用"
					if h.Enabled {
						label = "已启用"
					}
					n.Text(label).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted)).Tooltip(h.ReadOnlyReason)
				}
			})
			iconButton(rightChevron, "查看 Hook 详情："+h.Title()).Style(style.Y(firstLineOffset)).OnClick(openDetail)
		})
	}
	if count == 0 && u.phase != skillLoading {
		label := "没有 Hook"
		if query != "" {
			label = "没有匹配的 Hook"
		}
		n.Text(label).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.Padding(24, 0, 24, 0))
	}
	for i, warning := range u.catalog.Warnings {
		n.Text(warning).Key(i).Style(style.FontSize(12), style.FixedLineHeight(20), style.TextColor(style.Palette.TextMuted), style.Padding(4, 0, 4, 0))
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

func hookColumnText(t *n.Theme, primary, label string, width float32) {
	font := n.Font{Family: t.Font, Size: 13, Weight: 400}
	offset := inlineFontMetrics(label, font).center - inlineFontMetrics(primary, font).center
	n.Text(label).Style(style.FontSize(13), style.FixedLineHeight(20), style.Width(width), style.SingleLine(true), style.Ellipsis("…"), style.TextColor(style.Palette.TextMuted), style.Y(offset))
}

func (v *View) hookSubpageHeader(u *hookManagementUI, back func()) {
	n.Row().Style(style.Width(style.Fill), style.Height(configurationControlHeight), style.PaddingEnd(hookScrollGutter), style.Margin(0, 0, configurationSubpageHeaderGap, 0), style.Gap(8), style.Align(style.Center)).Children(func() {
		configurationBackAction("Hooks", "返回 Hooks 列表").Key("hooks-back").OnClick(func() {
			back()
		})
		n.Spacer().Style(style.Grow(1))
		iconButton(refreshIcon, "刷新 Hooks").Disabled(func() bool {
			v.signals().hooksRev.Get()
			v.signals().devicesRev.Get()
			return !v.deviceState(u.key).Connected || u.phase == skillLoading || u.checking
		}).OnClick(func() {
			v.queryHooks(u)
		})
	})
}

func (v *View) hookDetail(t *n.Theme, u *hookManagementUI) {
	_, detailScroll, _ := u.scrollStates()
	expandedSig := n.NewSignal(u.expanded)
	n.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Grow(1)).Children(func() {
		v.hookSubpageHeader(u, func() {
			u.detailID = ""
			v.bump(v.signals().hooksRev)
		})
		v.hookFeedback(t, u)
		n.DynamicOn(func() [2]uint64 {
			return [2]uint64{v.signals().hooksRev.Get(), v.signals().devicesRev.Get()}
		}, func(_ [2]uint64) {
			var h *domain.HookEntry
			for i := range u.catalog.Entries {
				if u.catalog.Entries[i].ID == u.detailID {
					h = &u.catalog.Entries[i]
					break
				}
			}
			n.ScrollView().Key("hook-detail:"+u.slot).Style(style.Width(style.Fill), style.Height(style.Fill), style.Grow(1), style.PaddingEnd(hookScrollGutter)).TrackScroll(detailScroll).Label("Hook 定义").Children(func() {
				if h == nil {
					n.Text("定义已变化，请返回列表重新审核").Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
					return
				}
				n.Column().Style(style.Width(style.Fill), style.PaddingEnd(0), style.Gap(16)).Children(func() {
					n.Row().Style(style.Width(style.Fill), style.MinHeight(28), style.Gap(12), style.Align(style.Baseline)).Children(func() {
						n.Text(h.Title()).Style(style.FontSize(18), style.FixedLineHeight(28), style.Grow(1), style.MinWidth(0))
						trustOffset := inlineFontMetrics(hookTrustLabel(h.Trust), n.Font{Family: t.Font, Size: 12, Weight: 400}).center - inlineFontMetrics(h.Title(), n.Font{Family: t.Font, Size: 18, Weight: 400}).center
						n.Text(hookTrustLabel(h.Trust)).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.Y(trustOffset))
					})
					n.Text(hookDefinition(*h)).Style(style.Font("monospace"), style.FontSize(13), style.FixedLineHeight(21), style.Width(style.Fill), style.Padding(12), style.Radius(5), style.Background(style.Palette.Surface)).Selectable()
					n.Text(h.SourcePath).Style(style.FontSize(12), style.FixedLineHeight(20), style.TextColor(style.Palette.TextMuted)).Selectable()
					if h.Matcher != "" {
						hookMetadata(t, "匹配", h.Matcher)
					}
					if h.StatusMessage != "" {
						n.Text(h.StatusMessage).Style(style.FontSize(12), style.FixedLineHeight(20), style.TextColor(style.Palette.TextMuted))
					}
					const disclosureLabel = "详细信息"
					font := n.Font{Family: t.Font, Size: configurationValueSize, Weight: 400}
					disclosure := n.ButtonBase().Key("disclosure").Style(style.Height(configurationControlHeight), style.AlignSelf(style.Start), style.Justify(style.Start), style.Radius(4), textHoverStyle(style.Palette.TextMuted)).Label(disclosureLabel).Expanded(expandedSig)
					disclosure.Children(func() {
						n.Row().Style(style.Gap(6), style.Align(style.Baseline)).Children(func() {
							n.Text(disclosureLabel).Style(style.FontSize(font.Size), style.FontWeight(style.Weight(font.Weight)), style.FixedLineHeight(configurationTextLine))
							inlineSymbolRotated(chevron, disclosureLabel, font, 14, style.Palette.TextMuted, motionAnimation(180*time.Millisecond), func() float32 {
								if expandedSig.Get() {
									return 0
								}
								return -90
							}).Key("disclosure-chevron")
						})
					})
					disclosure.OnClick(func() {
						u.expanded = !u.expanded
						expandedSig.Set(u.expanded)
					})

					frame := n.Column().Key("metadata").Style(style.Width(style.Fill), style.Overflow(style.Clip))
					animatedContentHeight(frame, expandedSig.Get, 180*time.Millisecond, func() {
						n.Column().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
							hookMetadata(t, "设备", v.Model.DeviceName(u.device))
							if u.catalog.Directory != "" {
								hookMetadata(t, "执行目录", u.catalog.Directory)
							}
							kind := "未知"
							if h.Kind == "command" {
								kind = "命令"
							} else if h.Kind == "tool" {
								kind = "工具"
							}
							hookMetadata(t, "类型", kind)
							hookMetadata(t, "超时", fmt.Sprintf("%d 秒", h.TimeoutSeconds))
							mode := "同步"
							if h.Async {
								mode = "异步"
							}
							hookMetadata(t, "执行方式", mode)
							if h.Plugin != "" {
								hookMetadata(t, "插件", h.Plugin)
							}
							hookMetadata(t, "指纹", h.Fingerprint)
						})
					})
				})
			})
			if h != nil {
				n.Row().Style(style.Width(style.Fill), style.MinHeight(48), style.Padding(12, 8, 0, 0), style.Gap(8), style.Align(style.Center), style.BorderColor(style.Palette.Border), style.BorderWidth(.5, 0, 0, 0)).Children(func() {
					if !hookOwned(u, *h) {
						if h.Scope == domain.HookUnknown {
							n.Text(h.ReadOnlyReason).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
							return
						}
						n.Spacer().Style(style.Grow(1))
						configurationAction("前往设备设置").Label("在设备设置中管理 Hooks").OnClick(func() {
							v.openHookDeviceManagement(u, h.ID)
						})
						return
					}
					if h.CanEnable {
						enabledSig := n.NewSignal(h.Enabled)
						confirmedConfigurationSwitch(enabledSig, func() bool { return h.Enabled }).Key("hook-detail-switch:" + h.ID).Label("启停 Hook：" + h.Title()).Disabled(!v.hookWritable(u)).OnChange(func() {
							v.changeHook(u, *h, domain.HookSetEnabled)
						})
						label := hookToggleProgress(u, h.ID)
						if label == "" {
							label = "启用"
						}
						n.Text(label).Style(style.FontSize(12))
					} else {
						n.Text(h.ReadOnlyReason).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
					}
					n.Spacer().Style(style.Grow(1))
					if h.CanTrust {
						label := "信任此版本"
						if u.checking && u.pending != nil && u.pending.ID == h.ID && u.pending.Action == domain.HookTrustDefinition {
							label = "正在保存…"
						}
						configurationAction(label).Disabled(!v.hookWritable(u)).OnClick(func() {
							v.changeHook(u, *h, domain.HookTrustDefinition)
						})
					}
				})
			}
		})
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

func hookMetadata(_ *n.Theme, label, value string) {
	n.Row().Key(label).Style(style.Width(style.Fill), style.Gap(12), style.Align(style.Baseline)).Children(func() {
		n.Text(label).Style(style.Width(64), style.FontSize(12), style.FixedLineHeight(20), style.TextColor(style.Palette.TextMuted))
		n.Text(value).Style(style.FontSize(12), style.FixedLineHeight(20), style.Grow(1), style.MinWidth(0)).Selectable()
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
	v.Sync()
}

// A 20 DIP text line keeps its native baseline. Its optical centre comes from
// the shared H/国 ink metrics; controls keep their full 28 DIP hit area.
func hookFirstLineControlOffset(label string, t *n.Theme) float32 {
	return (20-configurationControlHeight)/2 - inlineCenterOffset(label, n.Font{Family: t.Font, Size: 13, Weight: 400})
}
