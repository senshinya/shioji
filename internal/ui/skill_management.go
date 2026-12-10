package ui

import (
	"encoding/json"
	"errors"
	n "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
	"sort"
	"strings"
	"time"
)

type skillLoad uint8

const (
	skillIdle skillLoad = iota
	skillLoading
	skillLoaded
	skillFailed
)

type skillManagementUI struct {
	slot, key, device, harness, workspace, epoch, configuration string
	workspaceRevision                                           int64
	teamOnly                                                    bool
	phase                                                       skillLoad
	catalog                                                     domain.SkillInventory
	query, message, pending, detailID, detailError              string
	confirming                                                  string
	detailLoading                                               bool
	document                                                    domain.SkillDocument
	documentRequest                                             uint64
	listScroll, detailScroll                                    n.ScrollState
	copiedUntil                                                 time.Time
	markdown                                                    markdown.Options
	editingTeam, editCreating, editSaving                       bool
	editName, editBody, editError                               string
	editScope                                                   domain.SkillScope
	editEditor                                                  *editor.State
	editEditorSeed                                              string
}
type skillManagementReturn struct {
	tab       string
	workspace *workspaceEditor
	editor    *deviceAgentEditor
	harness   string
	key       string
	teamOnly  bool
}

const defaultNewTeamSkillTemplate = `---
name: my-team
description: 描述这个团队剧本的适用场景与分工方式
---

先调用 ` + "`orch_devices`" + ` 与 ` + "`orch_runtimes`" + ` 读取可用 Agent Profile，再按以下分工通过 ` + "`orch_delegate`" + ` 派发受管子会话：

1. **分工一**：指定目标与隔离方式（` + "`isolation=\"worktree\"`" + ` 或 ` + "`isolation=\"shared\"`" + `）。
2. **分工二**：指定独立审查或并行验证角色。
3. **汇总**：整理结果与取舍交由用户确认。
`

func (r *skillManagementReturn) backLabel() string {
	if r.workspace.HookSession.ID != "" {
		return "返回会话 Hooks"
	}
	return "返回工作区 " + r.tab
}

func (v *View) skillManagementFor(key, harness, workspace string) *skillManagementUI {
	if v.skillManagement == nil {
		v.skillManagement = map[string]*skillManagementUI{}
	}
	device := v.signInDevice(key)
	state := v.deviceState(key)
	slot := device + "/" + harness + "/" + workspace
	revision := int64(0)
	configuration := ""
	for _, w := range v.Model.Snapshot.Workspaces {
		if w.ID == workspace {
			revision = w.Revision
		}
	}
	for _, h := range state.Readiness.Harnesses {
		if h.ID == harness {
			b, _ := json.Marshal(h.Installation)
			configuration = string(b)
		}
	}
	u := v.skillManagement[slot]
	if u == nil || u.epoch != state.ConnectionEpoch || u.key != key || u.workspaceRevision != revision || u.configuration != configuration {
		next := &skillManagementUI{slot: slot, key: key, device: device, harness: harness, workspace: workspace, epoch: state.ConnectionEpoch, workspaceRevision: revision, configuration: configuration, markdown: markdown.Options{ShareSelection: true, WrapCode: true}}
		if u != nil {
			next.catalog, next.query, next.listScroll, next.detailScroll, next.detailID, next.document = u.catalog, u.query, u.listScroll, u.detailScroll, u.detailID, u.document
		}
		v.skillManagement[slot] = next
		u = next
	}
	return u
}
func (v *View) deviceTeamSkillManagementFor(key string) *skillManagementUI {
	if v.skillManagement == nil {
		v.skillManagement = map[string]*skillManagementUI{}
	}
	device := v.signInDevice(key)
	state := v.deviceState(key)
	harness := ""
	if state.WorkerMinor < protocol.DeviceTeamSkillsMinor {
		for _, h := range state.Readiness.Harnesses {
			if h.Configured && h.Capabilities.SkillManagement {
				harness = h.ID
				break
			}
		}
		if harness == "" {
			for _, h := range state.Readiness.Harnesses {
				if h.Capabilities.SkillManagement {
					harness = h.ID
					break
				}
			}
		}
	}
	slot := device + "/team-skills"
	u := v.skillManagement[slot]
	if u == nil || u.epoch != state.ConnectionEpoch || u.key != key || u.harness != harness || !u.teamOnly {
		next := &skillManagementUI{
			slot:     slot,
			key:      key,
			device:   device,
			harness:  harness,
			teamOnly: true,
			epoch:    state.ConnectionEpoch,
			markdown: markdown.Options{ShareSelection: true, WrapCode: true},
		}
		if u != nil {
			next.catalog, next.query, next.listScroll, next.detailScroll, next.detailID, next.document = u.catalog, u.query, u.listScroll, u.detailScroll, u.detailID, u.document
		}
		v.skillManagement[slot] = next
		u = next
	}
	return u
}

func (v *View) skillManagementCurrent(u *skillManagementUI) bool {
	if u.teamOnly {
		return v.skillManagement[u.slot] == u && v.deviceState(u.key).ConnectionEpoch == u.epoch && v.signInDevice(u.key) == u.device && v.deviceTeamSkillManagementFor(u.key) == u
	}
	return v.skillManagement[u.slot] == u && v.deviceState(u.key).ConnectionEpoch == u.epoch && v.signInDevice(u.key) == u.device && v.skillManagementFor(u.key, u.harness, u.workspace) == u
}
func (v *View) querySkillInventory(u *skillManagementUI) {
	if u.phase == skillLoading || u.pending != "" || v.Controller == nil || !v.deviceState(u.key).Connected {
		return
	}
	if u.teamOnly && v.deviceState(u.key).WorkerMinor < protocol.DeviceTeamSkillsMinor && u.harness == "" {
		u.phase = skillFailed
		u.message = "更新执行服务或配置支持 Skills 的 Profile 后可管理 Team Skills"
		return
	}
	u.phase = skillLoading
	u.message = ""
	u.documentRequest++
	u.detailLoading = false
	if !v.do(app.Job{ConnectionID: u.key, Method: "runtime.skills.list", Input: protocol.SkillManagementInput{WorkspaceID: u.workspace, HarnessID: u.harness}, Apply: func(_ *app.Model, b json.RawMessage, err error) {
		if !v.skillManagementCurrent(u) {
			return
		}
		u.confirming = ""
		if err == nil {
			var next domain.SkillInventory
			err = json.Unmarshal(b, &next)
			if err == nil {
				u.catalog = next
			}
		}
		if err != nil {
			u.phase = skillFailed
			if u.teamOnly {
				u.message = "无法读取 Team Skills，显示上次结果。请刷新重试"
			} else {
				u.message = "无法读取 Skills，显示上次结果。请刷新重试"
			}
			return
		}
		u.phase = skillLoaded
		if u.detailID != "" {
			found := false
			for _, entry := range u.catalog.Entries {
				if entry.ID == u.detailID {
					found = true
					break
				}
			}
			if found {
				v.readManagedSkill(u, u.detailID)
			} else {
				u.document = domain.SkillDocument{}
				u.detailError = "Skill 已不在当前目录中，请返回列表"
				u.documentRequest++
			}
		}
	}}) {
		u.confirming = ""
		u.phase = skillFailed
		u.message = "设备操作繁忙，请重试"
	}
}
func (v *View) readManagedSkill(u *skillManagementUI, id string) {
	u.detailID = id
	u.detailError = ""
	u.detailLoading = true
	u.documentRequest++
	request := u.documentRequest
	if v.Controller == nil || !v.deviceState(u.key).Connected {
		u.detailLoading = false
		if u.document.ID != id {
			u.detailError = "连接设备后可读取内容"
		}
		return
	}
	if !v.do(app.Job{ConnectionID: u.key, Method: "runtime.skills.read", Input: protocol.SkillManagementInput{WorkspaceID: u.workspace, HarnessID: u.harness, SkillChange: domain.SkillChange{ID: id}}, Apply: func(_ *app.Model, b json.RawMessage, err error) {
		if !v.skillManagementCurrent(u) || u.documentRequest != request || u.detailID != id {
			return
		}
		u.detailLoading = false
		var doc domain.SkillDocument
		if err == nil {
			err = json.Unmarshal(b, &doc)
			if doc.ID != id {
				err = errors.New("Skill 内容与请求不一致")
			}
		}
		if err != nil {
			u.detailError = "无法读取 Skill 内容，请重试"
			return
		}
		u.document = doc
	}}) {
		u.detailLoading = false
		u.detailError = "设备操作繁忙，请重试"
	}
}
func (v *View) changeManagedSkill(u *skillManagementUI, entry domain.ManagedSkill) {
	if !entry.CanEnable || u.workspace != "" && entry.Scope != domain.SkillProject || u.phase != skillLoaded || u.pending != "" || !v.deviceState(u.key).Connected {
		return
	}
	u.pending = entry.ID
	u.message = ""
	in := protocol.SkillManagementInput{WorkspaceID: u.workspace, HarnessID: u.harness, SkillChange: domain.SkillChange{ID: entry.ID, Revision: u.catalog.Revision, Enabled: !entry.Enabled}}
	if !v.do(app.Job{ConnectionID: u.key, Method: "runtime.skills.change", Input: in, Apply: func(_ *app.Model, b json.RawMessage, err error) {
		if !v.skillManagementCurrent(u) || u.pending != entry.ID {
			return
		}
		u.pending = ""
		var result domain.SkillChangeResult
		if err == nil {
			err = json.Unmarshal(b, &result)
			if !result.Saved {
				err = errors.New("配置未确认")
			}
		}
		if err != nil {
			u.phase = skillFailed
			u.message = "保存未确认，原状态保留。请刷新核对"
			return
		}
		u.phase = skillIdle
		u.confirming = entry.ID
		v.querySkillInventory(u)
	}}) {
		u.pending = ""
		u.phase = skillFailed
		u.message = "设备操作繁忙，请刷新重试"
	}
}
func skillScopeName(scope domain.SkillScope) string {
	switch scope {
	case domain.SkillProject:
		return "项目级"
	case domain.SkillUser:
		return "用户级"
	case domain.SkillBuiltIn:
		return "内置"
	case domain.SkillManaged:
		return "受管理"
	default:
		return "其他来源"
	}
}
func skillScopeOrder(scope domain.SkillScope) int {
	switch scope {
	case domain.SkillProject:
		return 0
	case domain.SkillUser:
		return 1
	case domain.SkillBuiltIn:
		return 2
	case domain.SkillManaged:
		return 3
	default:
		return 4
	}
}
func (v *View) agentSkills(c *n.Context, t *n.Theme, key string, e *deviceAgentEditor, info domain.HarnessInfo) {
	if !toolServiceDraftCurrent(e, info.ID) {
		n.Text(c, "保存配置后查看 Skills").FontSize(12).TextColor(t.TextMuted)
		return
	}
	v.managedSkillsView(c, t, v.skillManagementFor(key, info.ID, ""))
}

func (v *View) deviceTeamSkills(c *n.Context, t *n.Theme, key string) {
	v.managedSkillsView(c, t, v.deviceTeamSkillManagementFor(key))
}

func (v *View) beginNewDeviceTeamSkill(key string) {
	u := v.deviceTeamSkillManagementFor(key)
	u.detailID = ""
	u.detailError = ""
	u.detailLoading = false
	u.detailScroll = n.ScrollState{}
	u.editingTeam = true
	u.editCreating = true
	u.editName = ""
	u.editScope = domain.SkillUser
	u.editBody = defaultNewTeamSkillTemplate
	u.editEditor, u.editEditorSeed = nil, ""
	u.editError = ""
}

func (v *View) managedSkillsView(c *n.Context, t *n.Theme, u *skillManagementUI) {
	connected := v.deviceState(u.key).Connected
	if u.phase == skillIdle && connected {
		v.querySkillInventory(u)
	}
	showDetail := u.detailID != "" || (u.editingTeam && u.editCreating)
	page, index := "list", 0
	if showDetail {
		page, index = "detail", 1
	}
	searchLabel := "搜索 Skills"
	refreshLabel := "刷新 Skills"
	listLabel := "Skills 列表"
	if u.teamOnly {
		searchLabel = "搜索 Team Skills"
		refreshLabel = "刷新 Team Skills"
		listLabel = "Team Skills 列表"
	}
	configurationTabPanel(c.Key("skills-navigation:"+u.slot), page, index, configurationPanelFill, func() {
		if showDetail {
			v.managedSkillDetail(c, t, u)
			return
		}
		n.Column(c).FillWidth().FillHeight().Grow(1).Children(func() {
			n.Row(c).FillWidth().Height(36).Padding(0, 0, 8).Gap(8).AlignItems(n.Center).Children(func() {
				textField(c.Key("search"), &u.query).Height(28).MaxWidth(300).Grow(1).FontSize(12).Placeholder(searchLabel).Label(searchLabel).Background(t.Background)
				n.Spacer(c).Grow(1)
				if u.workspace != "" {
					for _, info := range v.deviceState(u.key).Readiness.Harnesses {
						if info.ID == u.harness {
							inlineIconText(c, harnessIcon(domain.HarnessDescriptor{ID: info.ID, Name: info.Name, Icon: info.Icon}), info.Name, n.Font{Family: t.Font, Size: 12}, 14, 6, t.TextMuted)
							break
						}
					}
				}
				if iconButton(c, refreshIcon, refreshLabel).Disabled(!connected || u.phase == skillLoading || u.pending != "").Clicked() {
					v.querySkillInventory(u)
				}
			})
			v.skillManagementFeedback(c, t, u, false)
			n.Scroll(c.Key("list:" + u.slot)).FillWidth().FillHeight().Grow(1).TrackScroll(&u.listScroll).Label(listLabel).Children(func() { v.managedSkillRows(c, t, u) })
		})
	}, false)
}
func (v *View) skillManagementFeedback(c *n.Context, t *n.Theme, u *skillManagementUI, detail bool) {
	message := u.message
	if detail && u.detailError != "" {
		message = u.detailError
	}
	if !v.devicePresentationConnected(c, u.key) {
		message = "设备未连接，显示上次结果"
	} else if u.phase == skillLoading && u.confirming == "" {
		message = "正在读取 Skills"
		if u.teamOnly {
			message = "正在读取 Team Skills"
		}
	} else if detail && u.detailLoading {
		message = "正在读取内容"
		if u.document.ID == u.detailID {
			message = "正在更新内容，显示上次结果"
		}
	}
	frame := n.Column(c.Key("notice")).FillWidth().Clip()
	retained := n.Local(frame, "text", func() string { return message })
	if message != "" {
		*retained = message
	}
	animatedContentHeight(c, frame, message != "", 180*time.Millisecond, func() float32 {
		n.Row(c).FillWidth().Gap(8).AlignItems(n.Center).Children(func() {
			n.Text(c, *retained).FontSize(12).FixedLineHeight(20).PaddingY(4).TextColor(t.TextMuted)
			if detail && u.detailError != "" {
				if ghost(c, "重试").Disabled(!v.deviceState(u.key).Connected || u.detailLoading).Clicked() {
					v.querySkillInventory(u)
				}
			}
		})
		return 0
	})
}

func (v *View) managedSkillRows(c *n.Context, t *n.Theme, u *skillManagementUI) {
	entries := append([]domain.ManagedSkill(nil), u.catalog.Entries...)
	sort.SliceStable(entries, func(i, j int) bool {
		a, b := entries[i], entries[j]
		if a.Scope != b.Scope {
			return skillScopeOrder(a.Scope) < skillScopeOrder(b.Scope)
		}
		if a.Directory != b.Directory {
			return a.Directory < b.Directory
		}
		return a.Name < b.Name
	})
	query := strings.ToLower(strings.TrimSpace(u.query))
	count := 0
	group := ""
	teamManagementShown := false
	profileManagementShown := false
	hideTeamInProfile := !u.teamOnly && u.workspace == "" && v.deviceState(u.key).WorkerMinor >= protocol.OrchestrationMinor
	for _, entry := range entries {
		if u.teamOnly && !entry.Team {
			continue
		}
		if hideTeamInProfile && entry.Team {
			continue
		}
		if u.workspace == "" && entry.Scope == domain.SkillProject {
			continue
		}
		if !strings.Contains(strings.ToLower(entry.Name+" "+entry.Description+" "+entry.Directory+" "+skillScopeName(entry.Scope)), query) {
			continue
		}
		count++
		inherited := u.workspace != "" && entry.Scope != domain.SkillProject
		groupID := string(entry.Scope) + "\x00" + entry.Directory
		if groupID != group {
			group = groupID
			n.Row(c.Key("group:"+groupID)).FillWidth().MinHeight(28).Margin(12, 0, 0, 0).Gap(8).AlignItems(n.Baseline).Children(func() {
				inlineSymbol(c, workspaceIcon, entry.Directory, n.Font{Family: t.Font, Size: 11}, 14, t.TextMuted)
				n.Text(c, entry.Directory).FontSize(11).FixedLineHeight(20).Shrink(1).MinWidth(0).SingleLine().Ellipsis("…").TooltipWhenTruncated(entry.Directory)
				label := skillScopeName(entry.Scope)
				if inherited {
					label += " · 继承"
				}
				n.Text(c, label).FontSize(11).FixedLineHeight(18).TextColor(t.TextMuted).PaddingX(5).Radius(4).Background(t.Text.Alpha(.06))
				n.Spacer(c).Grow(1)
				if inherited && entry.Team && !teamManagementShown {
					if ghost(c, "管理").Label("在设备设置中管理 Team Skills").Height(24).FontSize(11).Clicked() {
						v.openTeamSkillDeviceManagement(u, "")
					}
					teamManagementShown = true
				} else if inherited && !entry.Team && !profileManagementShown {
					if ghost(c, "管理").Label("在设备设置中管理 Skills").Height(24).FontSize(11).Clicked() {
						v.openSkillDeviceManagement(u, "")
					}
					profileManagementShown = true
				}
			})
		}
		n.Row(c.Key(entry.ID)).FillWidth().Height(56).PaddingY(6).Gap(12).AlignItems(n.Center).BorderWidth(0, 0, .5, 0).BorderColor(t.Border).Children(func() {
			open := control(c.Key("open"), 5).Grow(1).MinWidth(0).Height(44).Padding(0, configurationHoverInset).Justify(n.Start).Label("查看 Skill：" + entry.Name)
			open.Children(func() {
				n.Column(c).FillWidth().MinWidth(0).Children(func() {
					rowIcon := skillIcon
					if entry.Team {
						rowIcon = agentActivityIcon
					}
					n.Row(c).FillWidth().Gap(6).AlignItems(n.Baseline).Children(func() {
						inlineIconText(c, rowIcon, entry.Name, n.Font{Family: t.Font, Size: 13}, 16, 8, t.Text).Shrink(1).MinWidth(0).Ellipsis("…")
						if entry.Team && !u.teamOnly {
							n.Text(c, "团队").FontSize(11).FixedLineHeight(18).TextColor(t.TextMuted).PaddingX(5).Radius(4).Background(t.Text.Alpha(.06)).Shrink(0)
						}
					})
					n.Text(c, entry.Description).FontSize(12).FixedLineHeight(18).TextColor(t.TextMuted).SingleLine().Ellipsis("…").PaddingStart(24).TooltipWhenTruncated(entry.Description)
				})
			})
			if open.Clicked() {
				u.detailScroll = n.ScrollState{}
				u.document = domain.SkillDocument{}
				u.editingTeam, u.editCreating, u.editError = false, false, ""
				v.readManagedSkill(u, entry.ID)
			}
			if entry.CanEnable && !inherited {
				v.managedSkillSwitch(c, t, u, entry)
			} else {
				label := "已停用"
				if entry.Enabled {
					label = "已启用"
				}
				n.Text(c, label).MarginEnd(configurationHoverInset).FontSize(11).TextColor(t.TextMuted).Tooltip(entry.ReadOnlyReason)
			}
		})
	}
	if count == 0 && u.phase != skillLoading {
		label := "未发现 Skills"
		if u.teamOnly {
			label = "未发现 Team Skills"
		}
		if query != "" {
			label = "没有匹配的 Skills"
			if u.teamOnly {
				label = "没有匹配的 Team Skills"
			}
		}
		n.Text(c, label).FontSize(12).TextColor(t.TextMuted).PaddingY(24)
	}
	for i, warning := range u.catalog.Warnings {
		n.Text(c.Key(i), warning).FontSize(12).FixedLineHeight(20).TextColor(t.TextMuted).PaddingY(4).Transition(disclosureMotion(c, 180*time.Millisecond))
	}
}
func (v *View) managedSkillDetail(c *n.Context, t *n.Theme, u *skillManagementUI) {
	var entry *domain.ManagedSkill
	for i := range u.catalog.Entries {
		if u.catalog.Entries[i].ID == u.detailID {
			entry = &u.catalog.Entries[i]
			break
		}
	}
	creatingNew := entry == nil && u.editingTeam && u.editCreating
	backTitle, backLabel := "Skills", "返回 Skills 列表"
	refreshLabel := "刷新 Skills"
	if u.teamOnly {
		backTitle, backLabel = "Team Skills", "返回 Team Skills 列表"
		refreshLabel = "刷新 Team Skills"
	}
	n.Column(c).FillWidth().FillHeight().Grow(1).Children(func() {
		n.Row(c).FillWidth().Height(configurationControlHeight).Margin(0, 0, configurationSubpageHeaderGap, 0).Gap(8).AlignItems(n.Center).Children(func() {
			if configurationBackAction(c.Key("back"), backTitle, backLabel).Clicked() {
				u.detailID = ""
				u.editingTeam, u.editCreating, u.editError = false, false, ""
				u.documentRequest++
				u.detailLoading = false
			}
			n.Spacer(c).Grow(1)
			if entry != nil {
				if entry.Team {
					n.Text(c, "团队").FontSize(11).FixedLineHeight(18).TextColor(t.Text).PaddingX(5).Radius(4).Background(t.Text.Alpha(.08))
				}
				n.Text(c, skillScopeName(entry.Scope)).FontSize(12).TextColor(t.TextMuted)
				if entry.Team && entry.Editable && u.document.ID == u.detailID && v.Controller != nil && !u.editingTeam {
					if ghost(c.Key("edit-team"), "编辑").Height(26).FontSize(12).Disabled(!v.deviceState(u.key).Connected || u.editSaving).Clicked() {
						u.editingTeam = true
						u.editCreating = false
						u.editName = entry.Name
						u.editBody = u.document.Text
						u.editEditor, u.editEditorSeed = nil, ""
						u.editScope = entry.Scope
						u.editError = ""
					}
					if ghost(c.Key("copy-team"), "复制为新团队").Height(26).FontSize(12).Disabled(!v.deviceState(u.key).Connected || u.editSaving).Clicked() {
						u.editingTeam = true
						u.editCreating = true
						u.editName = "my-" + entry.Name
						u.editBody = strings.Replace(u.document.Text, "name: "+entry.Name, "name: my-"+entry.Name, 1)
						u.editEditor, u.editEditorSeed = nil, ""
						u.editScope = entry.Scope
						if u.workspace != "" {
							u.editScope = domain.SkillProject
						}
						u.editError = ""
					}
				}
			}
			if !creatingNew {
				if iconButton(c, refreshIcon, refreshLabel).Disabled(!v.deviceState(u.key).Connected || u.phase == skillLoading || u.pending != "").Clicked() {
					v.querySkillInventory(u)
				}
				copyIcon := copyReplyIcon
				if c.Now().Before(u.copiedUntil) {
					copyIcon = check
					c.After(u.copiedUntil.Sub(c.Now()))
				}
				if iconButton(c, copyIcon, "复制 Skill 说明").Disabled(u.document.ID != u.detailID).Clicked() {
					c.WriteClipboard(u.document.Text)
					u.copiedUntil = c.Now().Add(2500 * time.Millisecond)
				}
			}
		})
		if !creatingNew {
			v.skillManagementFeedback(c, t, u, true)
		}
		n.Scroll(c.Key("document:" + u.slot)).FillWidth().FillHeight().Grow(1).TrackScroll(&u.detailScroll).Label("Skill 说明").Children(func() {
			if creatingNew {
				n.Row(c).FillWidth().MinHeight(28).Gap(12).AlignItems(n.Baseline).Children(func() {
					inlineIconText(c, agentActivityIcon, "新建团队剧本", n.Font{Family: t.Font, Size: 16, Weight: 500}, 16, 8, t.Text).Grow(1).MinWidth(0)
				})
				v.teamSkillEditor(c, t, u, domain.ManagedSkill{})
				return
			}
			if entry != nil {
				titleIcon := skillIcon
				if entry.Team {
					titleIcon = agentActivityIcon
				}
				n.Row(c).FillWidth().MinHeight(28).Gap(12).AlignItems(n.Baseline).Children(func() {
					inlineIconText(c, titleIcon, entry.Name, n.Font{Family: t.Font, Size: 16, Weight: 500}, 16, 8, t.Text).Grow(1).MinWidth(0)
					if u.workspace != "" && entry.Scope != domain.SkillProject && !u.editingTeam {
						if ghost(c, "在设备设置中管理").Height(28).FontSize(12).Clicked() {
							if entry.Team {
								v.openTeamSkillDeviceManagement(u, entry.ID)
							} else {
								v.openSkillDeviceManagement(u, entry.ID)
							}
						}
					} else if entry.CanEnable && !u.editingTeam {
						v.managedSkillSwitch(c, t, u, *entry)
					}
				})
				n.Text(c, entry.Description).FontSize(12).FixedLineHeight(20).TextColor(t.TextMuted).Margin(8, 0, 0, 0)
				n.Text(c, entry.Path).FontSize(11).FixedLineHeight(18).TextColor(t.TextMuted).Margin(8, 0, 0, 0).Selectable()
			}
			if u.document.ID == u.detailID {
				if u.editingTeam && entry != nil && entry.Team && entry.Editable {
					v.teamSkillEditor(c, t, u, *entry)
				} else {
					u.markdown.Theme = &markdown.Theme{LinkWeight: 500, LinkUnderline: true}
					markdown.View(c.Key("body:"+u.document.ID), u.document.Text, &u.markdown).FillWidth().FontSize(13).Margin(24, 0, 0, 0).Transition(disclosureMotion(c, 180*time.Millisecond))
				}
			}
		})
	})
}
func (v *View) managedSkillSwitch(c *n.Context, t *n.Theme, u *skillManagementUI, entry domain.ManagedSkill) {
	if u.pending == entry.ID || u.confirming == entry.ID {
		label := "正在启用"
		if entry.Enabled {
			label = "正在停用"
		}
		n.Text(c.Key("pending"), label).FontSize(11).FixedLineHeight(20).TextColor(t.TextMuted).SingleLine()
	}
	value := entry.Enabled
	if confirmedConfigurationSwitch(c.Key("enabled"), &value, entry.Enabled).MarginEnd(configurationHoverInset).
		Label("启停 Skill：" + entry.Name).Disabled(u.phase != skillLoaded || u.pending != "" || !v.deviceState(u.key).Connected).Changed() {
		v.changeManagedSkill(u, entry)
	}
}
func (v *View) openSkillDeviceManagement(u *skillManagementUI, id string) {
	if !v.openWorkspaceAgentManagement(u.key, u.harness, "Skills") {
		return
	}
	target := v.skillManagementFor(u.key, u.harness, "")
	target.detailID = id
	target.phase = skillIdle
	v.querySkillInventory(target)
}

func (v *View) openTeamSkillDeviceManagement(u *skillManagementUI, id string) {
	if v.workspaceEditor == nil {
		return
	}
	v.skillReturn = &skillManagementReturn{
		workspace: v.workspaceEditor,
		harness:   u.harness,
		key:       u.key,
		tab:       "Skills",
		teamOnly:  true,
	}
	v.devices = true
	v.deviceSelected = u.key
	v.deviceTab = "team-skills"
	target := v.deviceTeamSkillManagementFor(u.key)
	target.detailID = id
	target.editingTeam, target.editCreating, target.editError = false, false, ""
	target.phase = skillIdle
	v.querySkillInventory(target)
}

// skillMarkdownLanguage returns a Markdown code language that syntax-highlights
// leading YAML frontmatter metadata (--- / key: value / ---) in plain text.
func skillMarkdownLanguage() *editor.Language {
	base := editor.LanguageFor("SKILL.md")
	lang := &editor.Language{Name: "SkillMarkdown"}
	if base != nil {
		cp := *base
		cp.Name = "SkillMarkdown"
		lang = &cp
	}
	var baseTok editor.Tokenizer
	if base != nil {
		baseTok = base.Tokenizer
	}
	const (
		fmStart uint64 = 0
		fmIn    uint64 = 1
		fmBody  uint64 = 2 << 32
	)
	lang.Tokenizer = editor.TokenizerFunc(func(line string, state uint64, tokens []editor.Token) ([]editor.Token, uint64) {
		if state == fmStart {
			if strings.TrimSpace(line) == "---" {
				return append(tokens, editor.Token{End: len(line), Kind: editor.TokenMeta}), fmIn
			}
			state = fmBody
		}
		if state == fmIn {
			trimmed := strings.TrimSpace(line)
			switch {
			case trimmed == "---":
				return append(tokens, editor.Token{End: len(line), Kind: editor.TokenMeta}), fmBody
			case strings.HasPrefix(trimmed, "#"):
				return append(tokens, editor.Token{End: len(line), Kind: editor.TokenComment}), fmIn
			default:
				if colon := strings.IndexByte(line, ':'); colon > 0 {
					tokens = append(tokens,
						editor.Token{End: colon, Kind: editor.TokenProperty},
						editor.Token{End: colon + 1, Kind: editor.TokenPunctuation},
					)
					if colon+1 < len(line) {
						tokens = append(tokens, editor.Token{End: len(line), Kind: editor.TokenString})
					}
					return tokens, fmIn
				}
				return append(tokens, editor.Token{End: len(line), Kind: editor.TokenText}), fmIn
			}
		}
		if baseTok != nil {
			toks, next := baseTok.Tokenize(line, state&0xffffffff, tokens)
			return toks, fmBody | (next & 0xffffffff)
		}
		return append(tokens, editor.Token{End: len(line), Kind: editor.TokenText}), fmBody
	})
	return lang
}

func skillFrontmatterEndLine(text string) int {
	lines := strings.Split(text, "\n")
	if len(lines) < 3 || strings.TrimSpace(lines[0]) != "---" {
		return -1
	}
	for i := 1; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "---" {
			return i
		}
	}
	return -1
}

func (v *View) teamSkillEditor(c *n.Context, t *n.Theme, u *skillManagementUI, entry domain.ManagedSkill) {
	if u.editEditor == nil || u.editEditorSeed != u.editBody {
		buf := editor.NewBuffer(u.editBody)
		buf.SetLanguage(skillMarkdownLanguage())
		u.editEditor = &editor.State{
			Buffer:          buf,
			SoftWrap:        true,
			LineNumbers:     editor.LineNumbersOn,
			GutterDigits:    2,
			NoScrollPastEnd: true,
			NoIndentGuides:  true,
			NoFolding:       true,
			Label:           "SKILL.md 剧本源码",
		}
		u.editEditorSeed = u.editBody
	}
	u.editEditor.Font = n.Font{Family: v.Model.Preferences.CodeFont, Size: 12}
	u.editEditor.LineHeight = 1.6
	u.editEditor.Theme = editor.DefaultTheme(t)
	u.editEditor.Theme.Background = t.Background
	u.editEditor.Theme.Selection = editorSelection(t)
	if endLine := skillFrontmatterEndLine(u.editEditor.Buffer.String()); endLine >= 0 {
		u.editEditor.LineBackgrounds = []editor.LineBackground{{First: 0, Last: endLine, Color: codeSurface(t)}}
	} else {
		u.editEditor.LineBackgrounds = nil
	}

	n.Column(c.Key("team-skill-editor")).FillWidth().Margin(16, 0, 16, 0).Gap(10).Transition(disclosureMotion(c, 180*time.Millisecond)).Children(func() {
		if u.editCreating {
			n.Row(c).FillWidth().Gap(8).AlignItems(n.Center).Children(func() {
				n.Text(c, "团队名称").FontSize(12).TextColor(t.TextMuted).Width(68)
				n.TextInput(c.Key("team-name"), &u.editName).Placeholder("例如 my-release-team").Grow(1).MinWidth(0).Height(30)
			})
			if u.workspace != "" {
				n.Row(c).FillWidth().Gap(8).AlignItems(n.Center).Children(func() {
					n.Text(c, "保存位置").FontSize(12).TextColor(t.TextMuted).Width(68)
					if ghost(c.Key("scope-project"), "项目仓库 (.shioji/team-skills)").Height(26).FontSize(12).Background(whenColor(u.editScope == domain.SkillProject, t.Selection, n.Color{})).Clicked() {
						u.editScope = domain.SkillProject
					}
					if ghost(c.Key("scope-user"), "个人全局").Height(26).FontSize(12).Background(whenColor(u.editScope == domain.SkillUser, t.Selection, n.Color{})).Clicked() {
						u.editScope = domain.SkillUser
					}
				})
			}
		}
		n.Column(c.Key("team-md-box")).FillWidth().Height(330).Radius(8).Border(1, t.Border).Background(t.Background).Clip().Children(func() {
			editor.View(c.Key("team-md"), u.editEditor).FillWidth().Grow(1).MinHeight(0)
		})
		errFrame := n.Column(c.Key("team-edit-error")).FillWidth().Clip()
		animatedContentHeight(c, errFrame, u.editError != "", 180*time.Millisecond, func() float32 {
			configurationFieldError(c, u.editError)
			return 0
		})
		n.Row(c).FillWidth().Gap(8).AlignItems(n.Center).Children(func() {
			saveBtn := control(c.Key("save-team-skill"), 6).Height(configurationControlHeight).PaddingX(12).Radius(6).
				Background(t.Accent).Border(1, t.Accent).Label("保存剧本").
				Disabled(u.editSaving || !v.deviceState(u.key).Connected)
			saveBtn.Children(func() {
				n.Text(c, "保存剧本").FontSize(12).FontWeight(500).FixedLineHeight(18).TextColor(t.AccentText)
			})
			if saveBtn.Clicked() {
				u.editSaving = true
				u.editError = ""
				content := u.editEditor.Buffer.String()
				u.editBody, u.editEditorSeed = content, content
				in := domain.TeamSkillSaveInput{
					Name:        u.editName,
					Scope:       u.editScope,
					WorkspaceID: u.workspace,
					Content:     content,
				}
				v.do(v.Model.SaveTeamSkillJob(u.key, in, func(saved domain.ManagedSkill, err error) {
					u.editSaving = false
					if err != nil {
						u.editError = err.Error()
						return
					}
					u.editingTeam, u.editCreating, u.editError = false, false, ""
					u.editEditor, u.editEditorSeed = nil, ""
					u.detailID = saved.ID
					u.document = domain.SkillDocument{ID: saved.ID, Text: content}
					v.querySkillInventory(u)
				}))
			}
			if configurationAction(c.Key("cancel-edit-team"), "取消").Border(1, t.Border).Disabled(u.editSaving).Clicked() {
				u.editingTeam, u.editCreating, u.editError = false, false, ""
				u.editEditor, u.editEditorSeed = nil, ""
			}
			if entry.BuiltIn && !u.editCreating {
				if configurationAction(c.Key("reset-team-skill"), "恢复默认").Border(1, t.Border).Disabled(u.editSaving || !v.deviceState(u.key).Connected).Clicked() {
					u.editSaving = true
					u.editError = ""
					v.do(v.Model.SaveTeamSkillJob(u.key, domain.TeamSkillSaveInput{
						Name:         entry.Name,
						Scope:        entry.Scope,
						WorkspaceID:  u.workspace,
						ResetDefault: true,
					}, func(_ domain.ManagedSkill, err error) {
						u.editSaving = false
						if err != nil {
							u.editError = err.Error()
							return
						}
						u.editingTeam, u.editCreating, u.editError = false, false, ""
						v.querySkillInventory(u)
					}))
				}
			}
			if !entry.BuiltIn && !u.editCreating {
				if configurationAction(c.Key("delete-team-skill"), "删除剧本").Border(1, t.Border).TextColor(t.Danger).Disabled(u.editSaving || !v.deviceState(u.key).Connected).Clicked() {
					u.editSaving = true
					u.editError = ""
					v.do(v.Model.DeleteTeamSkillJob(u.key, domain.TeamSkillDeleteInput{
						Name:        entry.Name,
						Scope:       entry.Scope,
						WorkspaceID: u.workspace,
					}, func(err error) {
						u.editSaving = false
						if err != nil {
							u.editError = err.Error()
							return
						}
						u.detailID = ""
						u.editingTeam, u.editCreating, u.editError = false, false, ""
						v.querySkillInventory(u)
					}))
				}
			}
		})
	})
}

func whenColor(cond bool, a, b n.Color) n.Color {
	if cond {
		return a
	}
	return b
}

func (v *View) openWorkspaceAgentManagement(key, harness, tab string) bool {
	if v.workspaceEditor == nil {
		return false
	}
	state := v.deviceState(key)
	for _, info := range state.Readiness.Harnesses {
		if info.ID != harness {
			continue
		}
		if tab == "Hooks" && !info.Capabilities.HookManagement {
			return false
		}
		if tab == "MCP" && !info.Capabilities.ToolServices {
			return false
		}
		e := agentEditor(state.Readiness.Harnesses)
		e.edit(info)
		e.pageID, e.tab = info.ID, tab
		e.epoch = state.ConnectionEpoch
		v.skillReturn = &skillManagementReturn{workspace: v.workspaceEditor, editor: e, harness: info.ID, key: key, tab: tab}
		v.devices = true
		v.deviceSelected = key
		return true
	}
	return false
}
func (v *View) returnSkillWorkspace() {
	if v.skillReturn == nil {
		return
	}
	ret := v.skillReturn
	v.workspaceEditor = ret.workspace
	v.devices = false
	if ret.tab == "Hooks" {
		u := v.hookManagementFor(ret.key, ret.harness, ret.workspace.Workspace.ID, ret.workspace.HookSession.ID)
		u.phase = skillIdle
		v.queryHooks(u)
		return
	}
	if ret.tab == "MCP" {
		u := v.workspaceToolsFor(ret.workspace, ret.harness)
		u.request++
		u.phase = toolServiceIdle
		v.queryWorkspaceTools(u)
		return
	}
	u := v.skillManagementFor(ret.key, ret.harness, ret.workspace.Workspace.ID)
	u.phase = skillIdle
	v.querySkillInventory(u)
}
func (v *View) workspaceSkills(c *n.Context, t *n.Theme, e *workspaceEditor) {
	var agents []domain.HarnessInfo
	for _, info := range v.deviceState(e.Connection).Readiness.Harnesses {
		if info.Configured && info.Capabilities.SkillManagement {
			agents = append(agents, info)
		}
	}
	if len(agents) == 0 {
		n.Text(c, "此设备暂无支持 Skills 管理的 Agent").FontSize(12).TextColor(t.TextMuted)
		return
	}
	if !containsHarness(agents, e.Harness) {
		e.Harness = agents[0].ID
	}
	if len(agents) > 1 {
		n.Row(c).FillWidth().Height(32).Justify(n.End).Children(func() {
			label := e.Harness
			for _, a := range agents {
				if a.ID == e.Harness {
					label = a.Name
				}
			}
			trigger := ghost(c, label).Height(28).FontSize(12)
			var choices []menuChoice
			for _, a := range agents {
				choices = append(choices, menuChoice{id: a.ID, name: a.Name, checked: a.ID == e.Harness, choose: func() { e.Harness = a.ID }})
			}
			v.choiceMenu(c, t, "workspace-skills-agent", trigger, choices)
		})
	}
	v.managedSkillsView(c, t, v.skillManagementFor(e.Connection, e.Harness, e.Workspace.ID))
}
func containsHarness(agents []domain.HarnessInfo, id string) bool {
	for _, a := range agents {
		if a.ID == id {
			return true
		}
	}
	return false
}

func (v *View) workspaceSettingsHeader(c *n.Context, t *n.Theme) {
	e := v.workspaceEditor
	header := n.Column(c.Key("workspace-header")).FillWidth().Height(104).Padding(mainPageTopInset, configurationInset, 12)
	width, _ := c.Size()
	if width < 900 {
		header.Height(88).Padding(mainWindowTopInset, configurationInset, 12)
	}
	header.Children(func() {
		n.Column(c).FillWidth().Gap(8).Children(func() {
			back := configurationBackAction(c.Key("back"), "返回会话", "返回")
			if back.Clicked() {
				v.workspaceEditor = nil
				v.skillReturn = nil
			}
			n.Row(c).FillWidth().Height(32).Gap(16).AlignItems(n.Baseline).Children(func() {
				if s := e.HookSession; s.ID != "" {
					n.Text(c, "会话 Hooks").FontSize(configurationTitleSize).FixedLineHeight(configurationTitleLine).Shrink(0)
					n.Text(c, s.Title).FontSize(configurationValueSize).TextColor(t.TextMuted).FixedLineHeight(configurationTextLine).Grow(1).MinWidth(0).SingleLine().Ellipsis("…").TooltipWhenTruncated(s.Title)
					n.Text(c, v.Model.DeviceName(e.Workspace.DeviceID)).FontSize(configurationValueSize).TextColor(t.TextMuted).SingleLine().MaxWidth(120).Shrink(1)
					return
				}
				inlineIconText(c, workspaceIcon, e.Workspace.Name, n.Font{Family: t.Font, Size: 20}, 24, 8, t.Text).Grow(1).MinWidth(0)
				name := v.Model.DeviceName(e.Workspace.DeviceID)
				titleCenter := inlineFontMetrics(e.Workspace.Name, n.Font{Family: t.Font, Size: 20, Weight: 400}).center
				deviceCenter := inlineFontMetrics(name, n.Font{Family: t.Font, Size: 12, Weight: 400}).center
				n.Text(c, name).FontSize(12).FixedLineHeight(20).TextColor(t.TextMuted).Transform(n.Translation(0, deviceCenter-titleCenter))
			})
		})
	})
}

// The workspace return path shares the normal device editor lifecycle. Its
// navigation record is not an authoritative snapshot of Agent configuration.
func (v *View) skillDeviceManagementPage(c *n.Context, t *n.Theme, r *skillManagementReturn) {
	state := v.deviceState(r.key)
	if r.teamOnly {
		deviceName := v.Model.DeviceName(r.workspace.Workspace.DeviceID)
		width, _ := c.Size()
		top := float32(mainPageTopInset)
		if width < 900 {
			top = mainWindowTopInset
		}
		n.Column(c).FillWidth().FillHeight().Grow(1).Children(func() {
			n.Column(c.Key("device-team-skills-heading")).FillWidth().Padding(top, configurationInset, 0).DragWindow().Children(func() {
				back := configurationBackAction(c.Key("back"), r.workspace.Workspace.Name, r.backLabel())
				if width < 900 {
					back.MarginStart(60)
				}
				if back.Clicked() {
					v.returnSkillWorkspace()
					c.Services().Invalidate()
				}
				n.Row(c).FillWidth().Padding(8, 0, 0).Gap(12).AlignItems(n.Center).Children(func() {
					n.Column(c).Grow(1).MinWidth(0).Children(func() {
						n.Text(c, "Team Skills").FontSize(configurationTitleSize).FontWeight(500).
							FixedLineHeight(configurationTitleLine).SingleLine()
						n.Text(c, deviceName).FontSize(configurationValueSize).TextColor(t.TextMuted).
							FixedLineHeight(configurationTextLine).SingleLine().TooltipWhenTruncated(deviceName)
					})
					if deviceTabAction(c.Key("new-team-skill"), "新建剧本").Disabled(!state.Connected || v.Controller == nil).Clicked() {
						v.beginNewDeviceTeamSkill(r.key)
					}
				})
			})
			n.Column(c.Key("device-team-skills-body")).FillWidth().FillHeight().Grow(1).Padding(configurationSubpageHeaderGap, configurationInset, configurationSectionGap).Children(func() {
				v.deviceTeamSkills(c.Key("team-skills:"+r.key), t, r.key)
			})
		})
		return
	}
	tab := r.editor.tab
	v.syncDeviceAgents(r.key, state, &r.editor)
	for _, info := range r.editor.catalog {
		if info.ID != r.harness {
			continue
		}
		if r.editor.openID != info.ID {
			r.editor.edit(info)
			r.editor.pageID = info.ID
			r.editor.tab = tab
		}
		v.deviceAgentPage(c, t, r.key, v.Model.DeviceName(r.workspace.Workspace.DeviceID), state, r.editor, info)
		return
	}
	n.Column(c).FillWidth().Padding(mainPageTopInset, configurationInset, configurationInset).Gap(12).Children(func() {
		if ghost(c, r.backLabel()).Clicked() {
			v.returnSkillWorkspace()
		}
		n.Text(c, "此 Agent 已不可用").FontSize(12).TextColor(t.TextMuted)
	})
}
