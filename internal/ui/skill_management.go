package ui

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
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
	listScroll, detailScroll                                    *n.ScrollState
	copiedUntil                                                 time.Time
	markdown                                                    markdown.Options
	editingTeam, editCreating, editSaving                       bool
	editName, editBody, editError                               string
	editScope                                                   domain.SkillScope
	editEditor                                                  *editor.State
	editEditorSeed                                              string
}

func (u *skillManagementUI) scrollStates() (*n.ScrollState, *n.ScrollState) {
	if u.listScroll == nil {
		u.listScroll = n.NewScrollState()
	}
	if u.detailScroll == nil {
		u.detailScroll = n.NewScrollState()
	}
	return u.listScroll, u.detailScroll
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
		next := &skillManagementUI{
			slot:              slot,
			key:               key,
			device:            device,
			harness:           harness,
			workspace:         workspace,
			epoch:             state.ConnectionEpoch,
			workspaceRevision: revision,
			configuration:     configuration,
			listScroll:        n.NewScrollState(),
			detailScroll:      n.NewScrollState(),
			markdown:          markdown.Options{ShareSelection: true, WrapCode: true},
		}
		if u != nil {
			ls, ds := u.scrollStates()
			next.catalog, next.query, next.listScroll, next.detailScroll, next.detailID, next.document = u.catalog, u.query, ls, ds, u.detailID, u.document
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
			slot:         slot,
			key:          key,
			device:       device,
			harness:      harness,
			teamOnly:     true,
			epoch:        state.ConnectionEpoch,
			listScroll:   n.NewScrollState(),
			detailScroll: n.NewScrollState(),
			markdown:     markdown.Options{ShareSelection: true, WrapCode: true},
		}
		if u != nil {
			ls, ds := u.scrollStates()
			next.catalog, next.query, next.listScroll, next.detailScroll, next.detailID, next.document = u.catalog, u.query, ls, ds, u.detailID, u.document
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
		v.bump(v.signals().skillsRev)
		return
	}
	u.phase = skillLoading
	u.message = ""
	u.documentRequest++
	u.detailLoading = false
	v.bump(v.signals().skillsRev)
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
			v.bump(v.signals().skillsRev)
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
		v.bump(v.signals().skillsRev)
	}}) {
		u.confirming = ""
		u.phase = skillFailed
		u.message = "设备操作繁忙，请重试"
		v.bump(v.signals().skillsRev)
	}
}

func (v *View) readManagedSkill(u *skillManagementUI, id string) {
	u.detailID = id
	u.detailError = ""
	u.detailLoading = true
	u.documentRequest++
	request := u.documentRequest
	v.bump(v.signals().skillsRev)
	if v.Controller == nil || !v.deviceState(u.key).Connected {
		u.detailLoading = false
		if u.document.ID != id {
			u.detailError = "连接设备后可读取内容"
		}
		v.bump(v.signals().skillsRev)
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
			v.bump(v.signals().skillsRev)
			return
		}
		u.document = doc
		v.bump(v.signals().skillsRev)
	}}) {
		u.detailLoading = false
		u.detailError = "设备操作繁忙，请重试"
		v.bump(v.signals().skillsRev)
	}
}

func (v *View) changeManagedSkill(u *skillManagementUI, entry domain.ManagedSkill) {
	if !entry.CanEnable || u.workspace != "" && entry.Scope != domain.SkillProject || u.phase != skillLoaded || u.pending != "" || !v.deviceState(u.key).Connected {
		return
	}
	u.pending = entry.ID
	u.message = ""
	v.bump(v.signals().skillsRev)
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
			v.bump(v.signals().skillsRev)
			return
		}
		u.phase = skillIdle
		u.confirming = entry.ID
		v.querySkillInventory(u)
	}}) {
		u.pending = ""
		u.phase = skillFailed
		u.message = "设备操作繁忙，请刷新重试"
		v.bump(v.signals().skillsRev)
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

func (v *View) agentSkills(t *n.Theme, key string, e *deviceAgentEditor, info domain.HarnessInfo) {
	n.Show(func() bool {
		v.signals().devicesRev.Get()
		v.signals().skillsRev.Get()
		return toolServiceDraftCurrent(e, info.ID)
	}, func() {
		n.DynamicOn(func() *skillManagementUI {
			_ = v.signals().devicesRev.Get()
			_ = v.signals().skillsRev.Get()
			return v.skillManagementFor(key, info.ID, "")
		}, func(u *skillManagementUI) {
			v.managedSkillsView(t, u)
		})
	}, func() {
		n.Text("保存配置后查看 Skills").Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
	})
}

func (v *View) deviceTeamSkills(t *n.Theme, key string) {
	n.DynamicOn(func() *skillManagementUI {
		_ = v.signals().devicesRev.Get()
		_ = v.signals().skillsRev.Get()
		return v.deviceTeamSkillManagementFor(key)
	}, func(u *skillManagementUI) {
		v.managedSkillsView(t, u)
	})
}

func (v *View) beginNewDeviceTeamSkill(key string) {
	u := v.deviceTeamSkillManagementFor(key)
	u.detailID = ""
	u.detailError = ""
	u.detailLoading = false
	u.detailScroll = n.NewScrollState()
	u.editingTeam = true
	u.editCreating = true
	u.editName = ""
	u.editScope = domain.SkillUser
	u.editBody = defaultNewTeamSkillTemplate
	u.editEditor, u.editEditorSeed = nil, ""
	u.editError = ""
	v.bump(v.signals().skillsRev)
}

func (v *View) managedSkillsView(t *n.Theme, u *skillManagementUI) {
	if u.phase == skillIdle && v.deviceState(u.key).Connected {
		v.querySkillInventory(u)
	}
	n.Effect(func() {
		v.signals().devicesRev.Get()
		v.signals().skillsRev.Get()
		if u.phase == skillIdle && v.deviceState(u.key).Connected {
			v.querySkillInventory(u)
		}
	})

	searchLabel := "搜索 Skills"
	refreshLabel := "刷新 Skills"
	listLabel := "Skills 列表"
	if u.teamOnly {
		searchLabel = "搜索 Team Skills"
		refreshLabel = "刷新 Team Skills"
		listLabel = "Team Skills 列表"
	}

	selectedPage := func() (string, int) {
		v.signals().skillsRev.Get()
		if u.detailID != "" || (u.editingTeam && u.editCreating) {
			return "detail", 1
		}
		return "list", 0
	}

	configurationTabPanel(selectedPage, configurationPanelFill, func(page string) {
		if page == "detail" {
			v.managedSkillDetail(t, u)
			return
		}
		listScroll, _ := u.scrollStates()
		n.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Grow(1)).Children(func() {
			n.Row().Style(style.Width(style.Fill), style.Height(36), style.Gap(8), style.Align(style.Center), style.Padding(0, 0, 8)).Children(func() {
				querySig := v.stringSignal("skill-query:"+u.slot, &u.query)
				textField(querySig).Placeholder(searchLabel).OnChange(func() {
					v.bump(v.signals().skillsRev)
				}).Key("skill-search:"+u.slot).Style(style.Height(28), style.MaxWidth(300), style.Grow(1), style.FontSize(12), style.Background(style.Palette.Background)).Label(searchLabel)
				n.Spacer().Style(style.Grow(1))
				if u.workspace != "" {
					for _, info := range v.deviceState(u.key).Readiness.Harnesses {
						if info.ID == u.harness {
							inlineIconText(harnessIcon(domain.HarnessDescriptor{ID: info.ID, Name: info.Name, Icon: info.Icon}), info.Name, n.Font{Family: t.Font, Size: 12}, 14, 6, style.Palette.TextMuted)
							break
						}
					}
				}
				iconButton(refreshIcon, refreshLabel).Disabled(func() bool {
					v.signals().skillsRev.Get()
					v.signals().devicesRev.Get()
					return !v.deviceState(u.key).Connected || u.phase == skillLoading || u.pending != ""
				}).OnClick(func() {
					v.querySkillInventory(u)
				})
			})
			v.skillManagementFeedback(t, u, false)
			n.ScrollView().Key("list:"+u.slot).Style(style.Width(style.Fill), style.Height(style.Fill), style.Grow(1)).TrackScroll(listScroll).Label(listLabel).Children(func() {
				n.DynamicOn(func() [2]uint64 {
					return [2]uint64{v.signals().skillsRev.Get(), v.signals().devicesRev.Get()}
				}, func(_ [2]uint64) {
					v.managedSkillRows(t, u)
				})
			})
		})
	}, false).Key("skills-panel:" + u.slot)
}

func (v *View) skillManagementFeedback(t *n.Theme, u *skillManagementUI, detail bool) {
	currentMessage := func() string {
		v.signals().skillsRev.Get()
		v.signals().devicesRev.Get()
		message := u.message
		if detail && u.detailError != "" {
			message = u.detailError
		}
		if !v.devicePresentationConnected(u.key) {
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
		return message
	}
	retained := n.NewSignal(n.Untrack(currentMessage))
	n.Watch(currentMessage, func(msg, _ string) {
		if msg != "" {
			retained.Set(msg)
		}
	})
	frame := n.Column().Key("notice").Style(style.Width(style.Fill), style.Overflow(style.Clip))
	animatedContentHeight(frame, func() bool { return currentMessage() != "" }, 180*time.Millisecond, func() {
		n.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
			n.Text(retained).Style(style.FontSize(12), style.FixedLineHeight(20), style.Padding(4, 0, 4, 0), style.TextColor(style.Palette.TextMuted))
			n.Show(func() bool {
				v.signals().skillsRev.Get()
				return detail && u.detailError != ""
			}, func() {
				ghost("重试").Disabled(func() bool {
					v.signals().skillsRev.Get()
					v.signals().devicesRev.Get()
					return !v.deviceState(u.key).Connected || u.detailLoading
				}).OnClick(func() {
					v.querySkillInventory(u)
				})
			})
		})
	})
}

func (v *View) managedSkillRows(t *n.Theme, u *skillManagementUI) {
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
		entry := entry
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
			n.Row().Key("group:"+groupID).Style(style.Width(style.Fill), style.MinHeight(28), style.Margin(12, 0, 0, 0), style.Gap(8), style.Align(style.Baseline)).Children(func() {
				inlineSymbol(workspaceIcon, entry.Directory, n.Font{Family: t.Font, Size: 11}, 14, style.Palette.TextMuted)
				n.Text(entry.Directory).Style(style.FontSize(11), style.FixedLineHeight(20), style.Shrink(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…")).TooltipTruncated()
				label := skillScopeName(entry.Scope)
				if inherited {
					label += " · 继承"
				}
				n.Text(label).Style(style.FontSize(11), style.FixedLineHeight(18), style.TextColor(style.Palette.TextMuted), style.Padding(0, 5, 0, 5), style.Radius(4), style.Background(style.Palette.Text.Alpha(.06)))
				n.Spacer().Style(style.Grow(1))
				if inherited && entry.Team && !teamManagementShown {
					ghost("管理").Label("在设备设置中管理 Team Skills").Style(style.Height(24), style.FontSize(11)).OnClick(func() {
						v.openTeamSkillDeviceManagement(u, "")
					})
					teamManagementShown = true
				} else if inherited && !entry.Team && !profileManagementShown {
					ghost("管理").Label("在设备设置中管理 Skills").Style(style.Height(24), style.FontSize(11)).OnClick(func() {
						v.openSkillDeviceManagement(u, "")
					})
					profileManagementShown = true
				}
			})
		}
		n.Row().Key(entry.ID).Style(style.Width(style.Fill), style.Height(56), style.Padding(6, 0, 6, 0), style.Gap(12), style.Align(style.Center), style.BorderColor(style.Palette.Border), style.BorderWidth(0, 0, .5, 0)).Children(func() {
			open := control(5).Key("open:"+entry.ID).Style(style.Grow(1), style.MinWidth(0), style.Height(44), style.Padding(0, configurationHoverInset), style.Justify(style.Start)).Label("查看 Skill：" + entry.Name)
			open.Children(func() {
				n.Column().Style(style.Width(style.Fill), style.MinWidth(0)).Children(func() {
					rowIcon := skillIcon
					if entry.Team {
						rowIcon = agentActivityIcon
					}
					n.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Baseline)).Children(func() {
						inlineIconText(rowIcon, entry.Name, n.Font{Family: t.Font, Size: 13}, 16, 8, style.Palette.Text).Style(style.Shrink(1), style.MinWidth(0), style.Ellipsis("…"))
						if entry.Team && !u.teamOnly {
							n.Text("团队").Style(style.FontSize(11), style.FixedLineHeight(18), style.TextColor(style.Palette.TextMuted), style.Padding(0, 5, 0, 5), style.Radius(4), style.Background(style.Palette.Text.Alpha(.06)), style.NoShrink(true))
						}
					})
					n.Text(entry.Description).Style(style.FontSize(12), style.FixedLineHeight(18), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.Ellipsis("…"), style.PaddingStart(24)).TooltipTruncated()
				})
			})
			open.OnClick(func() {
				u.detailScroll = n.NewScrollState()
				u.document = domain.SkillDocument{}
				u.editingTeam, u.editCreating, u.editError = false, false, ""
				v.readManagedSkill(u, entry.ID)
			})
			if entry.CanEnable && !inherited {
				v.managedSkillSwitch(t, u, entry)
			} else {
				label := "已停用"
				if entry.Enabled {
					label = "已启用"
				}
				n.Text(label).Style(style.MarginEnd(configurationHoverInset), style.FontSize(11), style.TextColor(style.Palette.TextMuted)).Tooltip(entry.ReadOnlyReason)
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
		n.Text(label).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.Padding(24, 0, 24, 0))
	}
	for i, warning := range u.catalog.Warnings {
		n.Text(warning).Key(i).Style(style.FontSize(12), style.FixedLineHeight(20), style.TextColor(style.Palette.TextMuted), style.Padding(4, 0, 4, 0), disclosureStyle(180*time.Millisecond))
	}
}

func (v *View) managedSkillDetail(t *n.Theme, u *skillManagementUI) {
	c := n.Current()
	backTitle, backLabel := "Skills", "返回 Skills 列表"
	refreshLabel := "刷新 Skills"
	if u.teamOnly {
		backTitle, backLabel = "Team Skills", "返回 Team Skills 列表"
		refreshLabel = "刷新 Team Skills"
	}
	copiedSig := n.NewSignal(false)
	var cancelCopy func()
	stopCopy := func() {
		if cancelCopy != nil {
			cancelCopy()
			cancelCopy = nil
		}
	}
	n.OnCleanup(stopCopy)

	findEntry := func() *domain.ManagedSkill {
		for i := range u.catalog.Entries {
			if u.catalog.Entries[i].ID == u.detailID {
				return &u.catalog.Entries[i]
			}
		}
		return nil
	}

	_, detailScroll := u.scrollStates()
	n.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Grow(1)).Children(func() {
		n.DynamicOn(func() [2]uint64 {
			return [2]uint64{v.signals().skillsRev.Get(), v.signals().devicesRev.Get()}
		}, func(_ [2]uint64) {
			entry := findEntry()
			creatingNew := entry == nil && u.editingTeam && u.editCreating
			n.Row().Style(style.Width(style.Fill), style.Height(configurationControlHeight), style.Margin(0, 0, configurationSubpageHeaderGap, 0), style.Gap(8), style.Align(style.Center)).Children(func() {
				configurationBackAction(backTitle, backLabel).Key("skills-back").OnClick(func() {
					u.detailID = ""
					u.editingTeam, u.editCreating, u.editError = false, false, ""
					u.documentRequest++
					u.detailLoading = false
					v.bump(v.signals().skillsRev)
				})
				n.Spacer().Style(style.Grow(1))
				if entry != nil {
					if entry.Team {
						n.Text("团队").Style(style.FontSize(11), style.FixedLineHeight(18), style.TextColor(style.Palette.Text), style.Padding(0, 5, 0, 5), style.Radius(4), style.Background(style.Palette.Text.Alpha(.08)))
					}
					n.Text(skillScopeName(entry.Scope)).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
					if entry.Team && entry.Editable && u.document.ID == u.detailID && v.Controller != nil && !u.editingTeam {
						ghost("编辑").Key("edit-team-skill").Style(style.Height(26), style.FontSize(12)).Disabled(!v.deviceState(u.key).Connected || u.editSaving).OnClick(func() {
							u.editingTeam = true
							u.editCreating = false
							u.editName = entry.Name
							u.editBody = u.document.Text
							u.editEditor, u.editEditorSeed = nil, ""
							u.editScope = entry.Scope
							u.editError = ""
							v.bump(v.signals().skillsRev)
						})
						ghost("复制为新团队").Key("copy-team-skill").Style(style.Height(26), style.FontSize(12)).Disabled(!v.deviceState(u.key).Connected || u.editSaving).OnClick(func() {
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
							v.bump(v.signals().skillsRev)
						})
					}
				}
				if !creatingNew {
					iconButton(refreshIcon, refreshLabel).Disabled(!v.deviceState(u.key).Connected || u.phase == skillLoading || u.pending != "").OnClick(func() {
						v.querySkillInventory(u)
					})
					control().Style(style.Width(toolbarActionSize), style.Height(toolbarActionSize), style.Radius(6), style.TextColor(style.Palette.TextMuted)).Label("复制 Skill 说明").Tooltip("复制 Skill 说明").Disabled(u.document.ID != u.detailID).Children(func() {
						n.Icon(func() *n.SVG {
							if copiedSig.Get() {
								return check
							}
							return copyReplyIcon
						}).Style(style.Width(16), style.Height(16))
					}).OnClick(func() {
						c.WriteClipboard(u.document.Text)
						u.copiedUntil = c.Now().Add(2500 * time.Millisecond)
						copiedSig.Set(true)
						stopCopy()
						cancelCopy = c.After(2500*time.Millisecond, func() {
							cancelCopy = nil
							copiedSig.Set(false)
						})
					})
				}
			})
			if !creatingNew {
				v.skillManagementFeedback(t, u, true)
			}
			n.ScrollView().Key("document:"+u.slot).Style(style.Width(style.Fill), style.Height(style.Fill), style.Grow(1)).TrackScroll(detailScroll).Label("Skill 说明").Children(func() {
				if creatingNew {
					n.Row().Style(style.Width(style.Fill), style.MinHeight(28), style.Gap(12), style.Align(style.Baseline)).Children(func() {
						inlineIconText(agentActivityIcon, "新建团队剧本", n.Font{Family: t.Font, Size: 16, Weight: 500}, 16, 8, style.Palette.Text).Style(style.Grow(1), style.MinWidth(0))
					})
					v.teamSkillEditor(t, u, domain.ManagedSkill{})
					return
				}
				if entry != nil {
					titleIcon := skillIcon
					if entry.Team {
						titleIcon = agentActivityIcon
					}
					n.Row().Style(style.Width(style.Fill), style.MinHeight(28), style.Gap(12), style.Align(style.Baseline)).Children(func() {
						inlineIconText(titleIcon, entry.Name, n.Font{Family: t.Font, Size: 16, Weight: 500}, 16, 8, style.Palette.Text).Style(style.Grow(1), style.MinWidth(0))
						if u.workspace != "" && entry.Scope != domain.SkillProject && !u.editingTeam {
							ghost("在设备设置中管理").Style(style.Height(28), style.FontSize(12)).OnClick(func() {
								if entry.Team {
									v.openTeamSkillDeviceManagement(u, entry.ID)
								} else {
									v.openSkillDeviceManagement(u, entry.ID)
								}
							})
						} else if entry.CanEnable && !u.editingTeam {
							v.managedSkillSwitch(t, u, *entry)
						}
					})
					n.Text(entry.Description).Style(style.FontSize(12), style.FixedLineHeight(20), style.TextColor(style.Palette.TextMuted), style.Margin(8, 0, 0, 0))
					n.Text(entry.Path).Style(style.FontSize(11), style.FixedLineHeight(18), style.TextColor(style.Palette.TextMuted), style.Margin(8, 0, 0, 0)).Selectable()
				}
				if u.document.ID == u.detailID {
					if u.editingTeam && entry != nil && entry.Team && entry.Editable {
						v.teamSkillEditor(t, u, *entry)
					} else {
						u.markdown.Theme = &markdown.Theme{LinkWeight: 500, LinkUnderline: true}
						markdown.View(u.document.Text, &u.markdown).Key("body:"+u.document.ID).Style(style.Width(style.Fill), style.FontSize(13), style.Margin(24, 0, 0, 0), disclosureStyle(180*time.Millisecond))
					}
				}
			})
		})
	})
}

func (v *View) managedSkillSwitch(_ *n.Theme, u *skillManagementUI, entry domain.ManagedSkill) {
	if u.pending == entry.ID || u.confirming == entry.ID {
		label := "正在启用"
		if entry.Enabled {
			label = "正在停用"
		}
		n.Text(label).Key("pending").Style(style.FontSize(11), style.FixedLineHeight(20), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
	}
	valSig := n.NewSignal(entry.Enabled)
	confirmedConfigurationSwitch(valSig, func() bool { return entry.Enabled }).Key("skill-switch:" + entry.ID).Style(style.MarginEnd(configurationHoverInset)).
		Label("启停 Skill：" + entry.Name).Disabled(u.phase != skillLoaded || u.pending != "" || !v.deviceState(u.key).Connected).OnChange(func() {
		v.changeManagedSkill(u, entry)
	})
}

func (v *View) openSkillDeviceManagement(u *skillManagementUI, id string) {
	if !v.openWorkspaceAgentManagement(u.key, u.harness, "Skills") {
		return
	}
	target := v.skillManagementFor(u.key, u.harness, "")
	target.detailID = id
	target.phase = skillIdle
	v.querySkillInventory(target)
	v.Sync()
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
	v.Sync()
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

func (v *View) teamSkillEditor(t *n.Theme, u *skillManagementUI, entry domain.ManagedSkill) {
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
	u.editEditor.Font = editor.Font{Family: v.Model.Preferences.CodeFont, Size: 12}
	u.editEditor.LineHeight = 1.6
	u.editEditor.Theme = editor.DefaultTheme(t)
	u.editEditor.Theme.Background = t.Background
	u.editEditor.Theme.Selection = editorSelection(t)
	if endLine := skillFrontmatterEndLine(u.editEditor.Buffer.String()); endLine >= 0 {
		u.editEditor.LineBackgrounds = []editor.LineBackground{{First: 0, Last: endLine, Color: codeSurface(t)}}
	} else {
		u.editEditor.LineBackgrounds = nil
	}

	scopeSig := n.NewSignal(u.editScope)
	n.Column().Key("team-skill-editor").Style(style.Width(style.Fill), style.Margin(16, 0, 16, 0), style.Gap(10), disclosureStyle(180*time.Millisecond)).Children(func() {
		if u.editCreating {
			n.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
				n.Text("团队名称").Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.Width(68))
				nameSig := v.stringSignal("skill-edit-name:"+u.slot, &u.editName)
				n.TextInput(nameSig).Placeholder("例如 my-release-team").Key("team-name").Style(style.Grow(1), style.MinWidth(0), style.Height(30))
			})
			if u.workspace != "" {
				n.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
					n.Text("保存位置").Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.Width(68))
					ghost("项目仓库 (.shioji/team-skills)").Key("scope-project").Style(style.Height(26), style.FontSize(12), style.Background(func() style.Color {
						if scopeSig.Get() == domain.SkillProject {
							return style.Palette.Selection
						}
						return style.Transparent
					})).OnClick(func() {
						u.editScope = domain.SkillProject
						scopeSig.Set(domain.SkillProject)
					})
					ghost("个人全局").Key("scope-user").Style(style.Height(26), style.FontSize(12), style.Background(func() style.Color {
						if scopeSig.Get() == domain.SkillUser {
							return style.Palette.Selection
						}
						return style.Transparent
					})).OnClick(func() {
						u.editScope = domain.SkillUser
						scopeSig.Set(domain.SkillUser)
					})
				})
			}
		}
		n.Column().Key("team-md-box").Style(style.Width(style.Fill), style.Height(330), style.Radius(8), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Background(style.Palette.Background), style.Overflow(style.Clip)).Children(func() {
			editor.View(u.editEditor).Key("team-md").Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0))
		})
		retainedErr := n.NewSignal(u.editError)
		n.Watch(func() string {
			v.signals().skillsRev.Get()
			return u.editError
		}, func(errText, _ string) {
			if errText != "" {
				retainedErr.Set(errText)
			}
		})
		errFrame := n.Column().Key("team-edit-error").Style(style.Width(style.Fill), style.Overflow(style.Clip))
		animatedContentHeight(errFrame, func() bool {
			v.signals().skillsRev.Get()
			return u.editError != ""
		}, 180*time.Millisecond, func() {
			n.DynamicOn(retainedErr.Get, func(msg string) {
				if msg != "" {
					configurationFieldError(msg)
				}
			})
		})
		n.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
			saveBtn := control(6).Key("save-team-skill").Style(style.Height(configurationControlHeight), style.Padding(0, 12, 0, 12), style.Radius(6), style.Background(style.Palette.Accent), style.BorderWidth(1), style.BorderColor(style.Palette.Accent)).Label("保存剧本").
				Disabled(u.editSaving || !v.deviceState(u.key).Connected)
			saveBtn.Children(func() {
				n.Text("保存剧本").Style(style.FontSize(12), style.FontWeight(500), style.FixedLineHeight(18), style.TextColor(style.Palette.AccentText))
			})
			saveBtn.OnClick(func() {
				u.editSaving = true
				u.editError = ""
				content := u.editEditor.Buffer.String()
				u.editBody, u.editEditorSeed = content, content
				v.bump(v.signals().skillsRev)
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
						v.bump(v.signals().skillsRev)
						return
					}
					u.editingTeam, u.editCreating, u.editError = false, false, ""
					u.editEditor, u.editEditorSeed = nil, ""
					u.detailID = saved.ID
					u.document = domain.SkillDocument{ID: saved.ID, Text: content}
					v.querySkillInventory(u)
				}))
			})
			configurationAction("取消").Key("cancel-team-skill").Style(style.BorderWidth(1), style.BorderColor(style.Palette.Border)).Disabled(u.editSaving).OnClick(func() {
				u.editingTeam, u.editCreating, u.editError = false, false, ""
				u.editEditor, u.editEditorSeed = nil, ""
				v.bump(v.signals().skillsRev)
			})
			if entry.BuiltIn && !u.editCreating {
				configurationAction("恢复默认").Key("reset-team-skill").Style(style.BorderWidth(1), style.BorderColor(style.Palette.Border)).Disabled(u.editSaving || !v.deviceState(u.key).Connected).OnClick(func() {
					u.editSaving = true
					u.editError = ""
					v.bump(v.signals().skillsRev)
					v.do(v.Model.SaveTeamSkillJob(u.key, domain.TeamSkillSaveInput{
						Name:         entry.Name,
						Scope:        entry.Scope,
						WorkspaceID:  u.workspace,
						ResetDefault: true,
					}, func(_ domain.ManagedSkill, err error) {
						u.editSaving = false
						if err != nil {
							u.editError = err.Error()
							v.bump(v.signals().skillsRev)
							return
						}
						u.editingTeam, u.editCreating, u.editError = false, false, ""
						v.querySkillInventory(u)
					}))
				})
			}
			if !entry.BuiltIn && !u.editCreating {
				configurationAction("删除剧本").Key("delete-team-skill").Style(style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.TextColor(style.Palette.Danger)).Disabled(u.editSaving || !v.deviceState(u.key).Connected).OnClick(func() {
					u.editSaving = true
					u.editError = ""
					v.bump(v.signals().skillsRev)
					v.do(v.Model.DeleteTeamSkillJob(u.key, domain.TeamSkillDeleteInput{
						Name:        entry.Name,
						Scope:       entry.Scope,
						WorkspaceID: u.workspace,
					}, func(err error) {
						u.editSaving = false
						if err != nil {
							u.editError = err.Error()
							v.bump(v.signals().skillsRev)
							return
						}
						u.detailID = ""
						u.editingTeam, u.editCreating, u.editError = false, false, ""
						v.querySkillInventory(u)
					}))
				})
			}
		})
	})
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
		v.Sync()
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
		v.Sync()
		return
	}
	if ret.tab == "MCP" {
		u := v.workspaceToolsFor(ret.workspace, ret.harness)
		u.request++
		u.phase = toolServiceIdle
		v.queryWorkspaceTools(u)
		v.Sync()
		return
	}
	u := v.skillManagementFor(ret.key, ret.harness, ret.workspace.Workspace.ID)
	u.phase = skillIdle
	v.querySkillInventory(u)
	v.Sync()
}

func (v *View) workspaceSkills(t *n.Theme, e *workspaceEditor) {
	n.DynamicOn(func() string {
		v.signals().devicesRev.Get()
		v.signals().skillsRev.Get()
		v.signals().workspaceEditorRev.Get()
		var ids []string
		for _, info := range v.deviceState(e.Connection).Readiness.Harnesses {
			if info.Configured && info.Capabilities.SkillManagement {
				ids = append(ids, info.ID)
			}
		}
		return fmt.Sprintf("%s|%s|%s", e.Connection, e.Harness, strings.Join(ids, ","))
	}, func(_ string) {
		var agents []domain.HarnessInfo
		for _, info := range v.deviceState(e.Connection).Readiness.Harnesses {
			if info.Configured && info.Capabilities.SkillManagement {
				agents = append(agents, info)
			}
		}
		if len(agents) == 0 {
			n.Text("此设备暂无支持 Skills 管理的 Agent").Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
			return
		}
		if !containsHarness(agents, e.Harness) {
			e.Harness = agents[0].ID
		}
		if len(agents) > 1 {
			n.Row().Style(style.Width(style.Fill), style.Height(32), style.Justify(style.End)).Children(func() {
				label := e.Harness
				for _, a := range agents {
					if a.ID == e.Harness {
						label = a.Name
					}
				}
				trigger := ghost(label).Style(style.Height(28), style.FontSize(12))
				var choices []menuChoice
				for _, a := range agents {
					a := a
					choices = append(choices, menuChoice{id: a.ID, name: a.Name, checked: a.ID == e.Harness, choose: func() {
						e.Harness = a.ID
						v.bump(v.signals().skillsRev)
					}})
				}
				v.choiceMenu(t, "workspace-skills-agent", trigger, choices)
			})
		}
		n.DynamicOn(func() *skillManagementUI {
			_ = v.signals().devicesRev.Get()
			_ = v.signals().skillsRev.Get()
			return v.skillManagementFor(e.Connection, e.Harness, e.Workspace.ID)
		}, func(u *skillManagementUI) {
			v.managedSkillsView(t, u)
		})
	})
}

func containsHarness(agents []domain.HarnessInfo, id string) bool {
	for _, a := range agents {
		if a.ID == id {
			return true
		}
	}
	return false
}

func (v *View) workspaceSettingsHeader(t *n.Theme) {
	c := n.Current()
	e := v.workspaceEditor
	size := c.Size()
	header := n.Column().Key("workspace-header").Style(
		style.Width(style.Fill),
		style.Height(func() style.Length {
			if size.Get().Width < 900 {
				return style.Px(88)
			}
			return style.Px(104)
		}),
		style.Dynamic(func() style.Attr {
			if size.Get().Width < 900 {
				return style.Padding(style.Pad(mainWindowTopInset, configurationInset, 12))
			}
			return style.Padding(style.Pad(mainPageTopInset, configurationInset, 12))
		}),
	)
	header.Children(func() {
		n.Column().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
			back := configurationBackAction("返回会话", "返回").Key("workspace-header-back")
			back.OnClick(func() {
				v.workspaceEditor = nil
				v.skillReturn = nil
				v.Sync()
			})
			n.Row().Style(style.Width(style.Fill), style.Height(32), style.Gap(16), style.Align(style.Baseline)).Children(func() {
				if s := e.HookSession; s.ID != "" {
					n.Text("会话 Hooks").Style(style.FontSize(configurationTitleSize), style.FixedLineHeight(configurationTitleLine), style.NoShrink(true))
					n.Text(s.Title).Style(style.FontSize(configurationValueSize), style.TextColor(style.Palette.TextMuted), style.FixedLineHeight(configurationTextLine), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…")).TooltipTruncated()
					n.Text(v.Model.DeviceName(e.Workspace.DeviceID)).Style(style.FontSize(configurationValueSize), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.MaxWidth(120), style.Shrink(1))
					return
				}
				inlineIconText(workspaceIcon, e.Workspace.Name, n.Font{Family: t.Font, Size: 20}, 24, 8, style.Palette.Text).Style(style.Grow(1), style.MinWidth(0))
				name := v.Model.DeviceName(e.Workspace.DeviceID)
				titleCenter := inlineFontMetrics(e.Workspace.Name, n.Font{Family: t.Font, Size: 20, Weight: 400}).center
				deviceCenter := inlineFontMetrics(name, n.Font{Family: t.Font, Size: 12, Weight: 400}).center
				n.Text(name).Style(style.FontSize(12), style.FixedLineHeight(20), style.TextColor(style.Palette.TextMuted), style.Y(deviceCenter-titleCenter))
			})
		})
	})
}

// The workspace return path shares the normal device editor lifecycle. Its
// navigation record is not an authoritative snapshot of Agent configuration.
func (v *View) skillDeviceManagementPage(t *n.Theme, r *skillManagementReturn) {
	c := n.Current()
	state := v.deviceState(r.key)
	if r.teamOnly {
		deviceName := v.Model.DeviceName(r.workspace.Workspace.DeviceID)
		size := c.Size()
		n.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Grow(1)).Children(func() {
			n.Column().Key("device-team-skills-heading").Style(
				style.Width(style.Fill),
				style.Dynamic(func() style.Attr {
					top := float32(mainPageTopInset)
					if size.Get().Width < 900 {
						top = mainWindowTopInset
					}
					return style.Padding(style.Pad(top, configurationInset, 0))
				}),
			).DragWindow().Children(func() {
				back := configurationBackAction(r.workspace.Workspace.Name, r.backLabel()).Key("device-team-skills-back").Style(
					style.MarginStart(func() float32 {
						if size.Get().Width < 900 {
							return 60
						}
						return 0
					}),
				)
				back.OnClick(func() {
					v.returnSkillWorkspace()
				})
				n.Row().Style(style.Width(style.Fill), style.Gap(12), style.Align(style.Center), style.Padding(8, 0, 0)).Children(func() {
					n.Column().Style(style.Grow(1), style.MinWidth(0)).Children(func() {
						n.Text("Team Skills").Style(style.FontSize(configurationTitleSize), style.FontWeight(500), style.FixedLineHeight(configurationTitleLine), style.SingleLine(true))
						n.Text(deviceName).Style(style.FontSize(configurationValueSize), style.TextColor(style.Palette.TextMuted), style.FixedLineHeight(configurationTextLine), style.SingleLine(true)).TooltipTruncated()
					})
					deviceTabAction("新建剧本").Key("new-team-skill").Disabled(func() bool {
						v.signals().devicesRev.Get()
						return !v.deviceState(r.key).Connected || v.Controller == nil
					}).OnClick(func() {
						v.beginNewDeviceTeamSkill(r.key)
					})
				})
			})
			n.Column().Key("device-team-skills-body").Style(style.Width(style.Fill), style.Height(style.Fill), style.Grow(1), style.Padding(configurationSubpageHeaderGap, configurationInset, configurationSectionGap)).Children(func() {
				v.deviceTeamSkills(t, r.key)
			})
		})
		return
	}
	tab := r.editor.tab
	v.syncDeviceAgents(r.key, state, &r.editor)
	n.Watch(v.signals().devicesRev.Get, func(_, _ uint64) {
		v.syncDeviceAgents(r.key, v.deviceState(r.key), &r.editor)
	})
	for _, info := range r.editor.catalog {
		if info.ID != r.harness {
			continue
		}
		if r.editor.openID != info.ID {
			r.editor.edit(info)
			r.editor.pageID = info.ID
			r.editor.tab = tab
		}
		v.deviceAgentPage(t, r.key, v.Model.DeviceName(r.workspace.Workspace.DeviceID), state, r.editor, info)
		return
	}
	n.Column().Style(style.Width(style.Fill), style.Gap(12), style.Padding(mainPageTopInset, configurationInset, configurationInset)).Children(func() {
		ghost(r.backLabel()).OnClick(func() {
			v.returnSkillWorkspace()
		})
		n.Text("此 Agent 已不可用").Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
	})
}
