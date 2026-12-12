package ui

import (
	"encoding/json"
	"github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"math"
	"path"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
	"sort"
	"strconv"
	"strings"
	"time"
)

type workspaceToolsUI struct {
	slot, key, device, harness, workspace, epoch, installation string
	revision                                                   int64
	directory, session, query, detailID, message               string
	sourceContext                                              string
	phase                                                      toolServiceLoad
	request                                                    uint64
	catalog                                                    domain.ToolServiceInspection
	listScroll, detailScroll                                   *n.ScrollState
}

func (u *workspaceToolsUI) scrollList() *n.ScrollState {
	if u.listScroll == nil {
		u.listScroll = n.NewScrollState()
	}
	return u.listScroll
}

func (u *workspaceToolsUI) scrollDetail() *n.ScrollState {
	if u.detailScroll == nil {
		u.detailScroll = n.NewScrollState()
	}
	return u.detailScroll
}

func (v *View) workspaceToolsFor(e *workspaceEditor, harness string) *workspaceToolsUI {
	if v.workspaceTools == nil {
		v.workspaceTools = map[string]*workspaceToolsUI{}
	}
	state := v.deviceState(e.Connection)
	device := v.signInDevice(e.Connection)
	slot := device + "/" + harness + "/" + e.Workspace.ID
	revision := int64(0)
	main := ""
	for _, w := range v.Model.Snapshot.Workspaces {
		if w.ID == e.Workspace.ID {
			revision = w.Revision
			if len(w.Folders) > 0 {
				main = w.Folders[0]
			}
		}
	}
	installation := ""
	for _, info := range state.Readiness.Harnesses {
		if info.ID == harness {
			b, _ := json.Marshal(info.Installation)
			installation = string(b)
		}
	}
	u := v.workspaceTools[slot]
	if u == nil || u.epoch != state.ConnectionEpoch || u.key != e.Connection || u.revision != revision || u.installation != installation {
		next := &workspaceToolsUI{slot: slot, key: e.Connection, device: device, harness: harness, workspace: e.Workspace.ID, epoch: state.ConnectionEpoch, revision: revision, installation: installation, directory: main}
		if u != nil {
			for _, w := range v.Model.Snapshot.Workspaces {
				if w.ID == u.workspace {
					for _, dir := range w.Folders {
						if dir == u.directory {
							next.directory = dir
						}
					}
				}
			}
			next.session = u.session
			next.query = u.query
			next.catalog = u.catalog
			next.detailID = u.detailID
			next.listScroll = u.listScroll
			next.detailScroll = u.detailScroll
			next.catalog.RuntimeKnown = false
		}
		v.workspaceTools[slot] = next
		u = next
	}
	if !state.Connected {
		u.catalog.RuntimeKnown = false
	}
	return u
}

func (v *View) workspaceToolSessionContext(u *workspaceToolsUI) string {
	if u.session == "" {
		return ""
	}
	for _, s := range v.Model.Snapshot.Sessions {
		if s.ID == u.session && s.WorkspaceID == u.workspace && s.HarnessID == u.harness && !s.Archived {
			b, _ := json.Marshal(struct {
				Ref     string
				Context domain.LaunchContext
			}{s.ThreadID, s.Context})
			return string(b)
		}
	}
	return "unavailable"
}
func (v *View) workspaceToolsCurrent(u *workspaceToolsUI) bool {
	if v.workspaceTools[u.slot] != u || v.deviceState(u.key).ConnectionEpoch != u.epoch || v.signInDevice(u.key) != u.device {
		return false
	}
	for _, w := range v.Model.Snapshot.Workspaces {
		if w.ID == u.workspace && w.Revision == u.revision {
			for _, info := range v.deviceState(u.key).Readiness.Harnesses {
				if info.ID == u.harness {
					b, _ := json.Marshal(info.Installation)
					return string(b) == u.installation
				}
			}
		}
	}
	return false
}
func (v *View) selectWorkspaceToolScope(u *workspaceToolsUI, session, directory string) {
	u.request++
	u.session = session
	if directory != "" {
		u.directory = directory
	}
	u.phase = toolServiceIdle
	u.catalog = domain.ToolServiceInspection{}
	u.detailID = ""
	u.message = ""
	u.listScroll = n.NewScrollState()
	u.detailScroll = n.NewScrollState()
	v.bump(v.signals().toolsRev, v.signals().workspaceEditorRev)
}
func (v *View) queryWorkspaceTools(u *workspaceToolsUI) {
	if u.phase == toolServiceLoading || v.Controller == nil || !v.deviceState(u.key).Connected {
		return
	}
	if v.deviceState(u.key).WorkerMinor < 26 {
		u.phase = toolServiceLoadFailed
		u.message = "更新设备执行服务后才能查看工作区 MCP"
		v.bump(v.signals().toolsRev)
		return
	}
	u.request++
	request := u.request
	sourceContext := v.workspaceToolSessionContext(u)
	u.sourceContext = sourceContext
	u.phase = toolServiceLoading
	u.message = ""
	v.bump(v.signals().toolsRev)
	in := protocol.ToolInspectionInput{HarnessID: u.harness, WorkspaceID: u.workspace, Directory: u.directory, SessionID: u.session}
	if in.SessionID != "" {
		in.Directory = ""
	}
	if !v.do(app.Job{ConnectionID: u.key, Method: "runtime.tools.inspect", Input: in, Apply: func(_ *app.Model, b json.RawMessage, err error) {
		if !v.workspaceToolsCurrent(u) || u.request != request {
			return
		}
		if v.workspaceToolSessionContext(u) != sourceContext {
			u.phase = toolServiceIdle
			u.catalog.RuntimeKnown = false
			v.queryWorkspaceTools(u)
			return
		}
		var result domain.ToolServiceInspection
		if err == nil {
			err = json.Unmarshal(b, &result)
		}
		if err != nil {
			u.phase = toolServiceLoadFailed
			u.message = "无法核对 MCP，显示上次结果。请刷新重试"
			v.bump(v.signals().toolsRev)
			return
		}
		u.catalog = result
		u.phase = toolServiceLoaded
		v.bump(v.signals().toolsRev)
	}}) {
		u.phase = toolServiceLoadFailed
		u.message = "设备操作繁忙，请重试"
		v.bump(v.signals().toolsRev)
	}
}

func (v *View) workspaceToolsView(t *n.Theme, e *workspaceEditor) {
	n.DynamicOn(func() any {
		_ = v.signals().devicesRev.Get()
		_ = v.signals().workspaceEditorRev.Get()
		state := v.deviceState(e.Connection)
		if state.WorkerMinor < 26 {
			return "old-worker"
		}
		var ids []string
		for _, info := range state.Readiness.Harnesses {
			if info.Configured && info.Capabilities.ToolServiceInspection {
				ids = append(ids, info.ID)
			}
		}
		if len(ids) == 0 {
			return "no-agents"
		}
		harness := e.Harness
		if !containsHarness(state.Readiness.Harnesses, harness) {
			harness = ids[0]
		}
		return "ready:" + harness + ":" + strings.Join(ids, ",")
	}, func(_ any) {
		c := n.Current()
		if v.deviceState(e.Connection).WorkerMinor < 26 {
			n.Text("更新设备执行服务后才能查看工作区 MCP").Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
			return
		}
		var agents []domain.HarnessInfo
		for _, info := range v.deviceState(e.Connection).Readiness.Harnesses {
			if info.Configured && info.Capabilities.ToolServiceInspection {
				agents = append(agents, info)
			}
		}
		if len(agents) == 0 {
			n.Text("此设备暂无支持 MCP 来源检查的 Agent").Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
			return
		}
		if !containsHarness(agents, e.Harness) {
			e.Harness = agents[0].ID
		}
		u := v.workspaceToolsFor(e, e.Harness)
		querySig := v.stringSignal("ws-tools-query:"+u.slot, &u.query)
		if context := v.workspaceToolSessionContext(u); context != u.sourceContext {
			u.sourceContext = context
			u.request++
			u.phase = toolServiceIdle
			u.catalog.RuntimeKnown = false
		}
		if u.phase == toolServiceIdle {
			v.queryWorkspaceTools(u)
		}
		n.Watch(func() uint64 {
			return v.signals().toolsRev.Get() + v.signals().devicesRev.Get() + v.signals().sidebarRev.Get()
		}, func(_, _ uint64) {
			cur := v.workspaceToolsFor(e, e.Harness)
			if cur != u {
				return
			}
			if ctx := v.workspaceToolSessionContext(u); ctx != u.sourceContext {
				u.sourceContext = ctx
				u.request++
				u.phase = toolServiceIdle
				u.catalog.RuntimeKnown = false
			}
			if u.phase == toolServiceIdle {
				v.queryWorkspaceTools(u)
			}
		})
		configurationTabPanel(func() (string, int) {
			_ = v.signals().toolsRev.Get()
			if u.detailID != "" {
				return "detail", 1
			}
			return "list", 0
		}, configurationPanelFill, func(page string) {
			if page == "detail" {
				v.workspaceToolDetail(t, u)
				return
			}
			n.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Grow(1)).Children(func() {
				n.Row().Style(style.Width(style.Fill), style.Height(36), style.Gap(8), style.Align(style.Center), style.Padding(0, 0, 8, 0)).Children(func() {
					tf := textField(querySig).Placeholder("搜索 MCP")
					tf.Key("tools-search").Style(style.Height(28), style.MaxWidth(300), style.Grow(1), style.FontSize(12), style.Background(style.Palette.Background)).Label("搜索 MCP")
					n.Spacer().Style(style.Grow(1))
					for _, info := range agents {
						if info.ID == e.Harness {
							trigger := control(5).Key("harness-picker").Style(style.Height(28), style.Padding(0)).Label("MCP Agent").Children(func() {
								inlineIconText(harnessIcon(domain.HarnessDescriptor{ID: info.ID, Name: info.Name, Icon: info.Icon}), info.Name, n.Font{Family: t.Font, Size: 12}, 14, 6, style.Palette.TextMuted)
							})
							if len(agents) > 1 {
								var choices []menuChoice
								for _, a := range agents {
									a := a
									choices = append(choices, menuChoice{id: a.ID, name: a.Name, checked: a.ID == e.Harness, choose: func() {
										e.Harness = a.ID
										v.bump(v.signals().workspaceEditorRev, v.signals().toolsRev)
									}})
								}
								v.choiceMenu(t, "workspace-tools-harness", trigger, choices)
							}
						}
					}
					angle := n.NewSignal(float32(0))
					n.Watch(func() bool {
						_ = v.signals().toolsRev.Get()
						return u.phase == toolServiceLoading && !c.Preferences().ReduceMotion
					}, func(loading, _ bool) {
						if !loading {
							angle.Set(0)
							return
						}
						started := c.Now()
						n.OnFrame(func(f n.Frame) bool {
							if u.phase != toolServiceLoading || c.Preferences().ReduceMotion {
								angle.Set(0)
								return false
							}
							angle.Set(float32(math.Mod(f.Now.Sub(started).Seconds()/1.3, 1) * 360))
							return true
						})
					})
					refresh := control(6).Key("refresh-tools").Style(style.Width(28), style.Height(28), style.MarginEnd(-6)).Label("刷新工作区 MCP").Disabled(func() bool {
						_ = v.signals().toolsRev.Get()
						_ = v.signals().devicesRev.Get()
						return u.phase == toolServiceLoading || !v.deviceState(u.key).Connected
					}).Children(func() {
						n.Icon(refreshIcon).Key("glyph").Style(style.Width(16), style.Height(16), style.Rotate(angle.Get))
					})
					refresh.OnClick(func() {
						v.queryWorkspaceTools(u)
					})
				})
				v.workspaceToolScope(t, u)
				v.workspaceToolFeedback(t, u)
				n.ScrollView().Key("list:"+u.slot).Style(style.Width(style.Fill), style.Height(style.Fill), style.Grow(1)).TrackScroll(u.scrollList()).Label("工作区 MCP 列表").Children(func() {
					n.DynamicOn(func() any {
						return [3]any{v.signals().toolsRev.Get(), v.signals().devicesRev.Get(), querySig.Get()}
					}, func(_ any) {
						v.workspaceToolRows(t, u)
					})
				})
			})
		}, false)
	})
}
func (v *View) workspaceToolScope(t *n.Theme, u *workspaceToolsUI) {
	n.DynamicOn(func() any {
		return [3]uint64{v.signals().toolsRev.Get(), v.signals().devicesRev.Get(), v.signals().sidebarRev.Get()}
	}, func(_ any) {
		n.Row().Style(style.Width(style.Fill), style.Height(36), style.Margin(0, 0, 8, 0), style.Gap(8), style.Align(style.Center)).Children(func() {
			label := "配置来源"
			if u.session != "" {
				label = "会话已不可用"
			}
			var choices []menuChoice
			choices = append(choices, menuChoice{id: "config", name: "配置来源", checked: u.session == "", choose: func() { v.selectWorkspaceToolScope(u, "", "") }})
			for _, s := range v.Model.Snapshot.Sessions {
				if s.WorkspaceID == u.workspace && s.HarnessID == u.harness && !s.Archived {
					s := s
					if s.ID == u.session {
						label = s.Title
					}
					choices = append(choices, menuChoice{id: s.ID, name: s.Title, checked: s.ID == u.session, choose: func() { v.selectWorkspaceToolScope(u, s.ID, "") }})
				}
			}
			trigger := control(5).Key("scope-trigger").Style(style.Height(28), style.Padding(0), style.MaxWidth(300)).Label("MCP 查看范围").Children(func() {
				n.Row().Style(style.Gap(4), style.Align(style.Baseline)).Children(func() {
					n.Text(label).Style(style.FontSize(12), style.FixedLineHeight(20), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1), style.MinWidth(0))
					inlineSymbol(chevron, label, n.Font{Family: t.Font, Size: 12}, 12, style.Palette.TextMuted)
				})
			})
			v.choiceMenu(t, "workspace-tools-view:"+u.slot, trigger, choices)
			n.Spacer().Style(style.Grow(1))
			if u.session == "" {
				label := path.Base(u.directory)
				trigger := control(5).Key("dir-trigger").Style(style.Height(28), style.MaxWidth(240), style.Padding(0)).Label("MCP 查询目录").Tooltip(u.directory).Children(func() {
					n.Row().Style(style.Gap(6), style.Align(style.Baseline)).Children(func() {
						inlineIconText(workspaceIcon, label, n.Font{Family: t.Font, Size: 12}, 14, 6, style.Palette.TextMuted).Style(style.MinWidth(0), style.Shrink(1), style.SingleLine(true), style.Ellipsis("…"))
						inlineSymbol(chevron, label, n.Font{Family: t.Font, Size: 12}, 12, style.Palette.TextMuted)
					})
				})
				var dirs []menuChoice
				for _, w := range v.Model.Snapshot.Workspaces {
					if w.ID == u.workspace {
						for _, folder := range w.Folders {
							folder := folder
							dirs = append(dirs, menuChoice{id: folder, name: path.Base(folder), detail: folder, checked: folder == u.directory, choose: func() { v.selectWorkspaceToolScope(u, "", folder) }})
						}
					}
				}
				v.choiceMenu(t, "workspace-tools-directory:"+u.slot, trigger, dirs)
			} else {
				n.Text(u.catalog.Directory).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1), style.MinWidth(0)).TooltipTruncated()
			}
		})
	})
}
func (v *View) workspaceToolFeedback(t *n.Theme, u *workspaceToolsUI) {
	toolConfigurationFeedbackDyn(t, func() string {
		_ = v.signals().toolsRev.Get()
		_ = v.signals().devicesRev.Get()
		message := u.message
		if !v.devicePresentationConnected(u.key) {
			message = "设备未连接，显示上次结果"
		}
		if message == "" && len(u.catalog.Warnings) > 0 {
			message = strings.Join(u.catalog.Warnings, "\n")
		}
		return message
	})
}
func workspaceToolScopeName(scope domain.ToolServiceScope) string {
	switch scope {
	case domain.ToolServiceProject:
		return "项目级"
	case domain.ToolServiceUser:
		return "用户级"
	case domain.ToolServiceManaged:
		return "受管理"
	default:
		return "其他来源"
	}
}
func workspaceToolState(u *workspaceToolsUI, e domain.InspectedToolService) string {
	if e.IgnoredReason != "" {
		return "未加载"
	}
	if u.session == "" {
		if e.Configuration != nil && !e.Configuration.Enabled {
			return "已停用"
		}
		return "已配置"
	}
	if u.phase != toolServiceLoaded || !u.catalog.RuntimeKnown {
		return "状态未知"
	}
	switch e.State {
	case domain.ToolServiceReady:
		return "已连接"
	case domain.ToolServiceDisabled, domain.ToolServiceNotLoaded:
		return "未加载"
	case domain.ToolServiceAuthorizationRequired:
		return "需要授权"
	case domain.ToolServiceConnecting:
		return "连接中"
	case domain.ToolServiceFailed:
		return "连接失败"
	default:
		return "状态未知"
	}
}
func toolConnectionLabel(e domain.InspectedToolService) string {
	cfg := e.Configuration
	if cfg == nil {
		return ""
	}
	if cfg.Transport == "http" {
		return "HTTP · " + cfg.URL
	}
	if cfg.Transport == "command" {
		label := "stdio · " + cfg.Command
		if e.CommandHidden {
			label = "stdio · 命令值已隐藏"
		}
		if e.ArgumentCount > 0 {
			label += " · " + strconv.Itoa(e.ArgumentCount) + " 个参数"
		}
		return label
	}
	return "连接方式未设置"
}

func (v *View) workspaceToolCanManage(u *workspaceToolsUI) bool {
	for _, info := range v.deviceState(u.key).Readiness.Harnesses {
		if info.ID == u.harness {
			return info.Capabilities.ToolServices
		}
	}
	return false
}
func (v *View) workspaceToolRows(t *n.Theme, u *workspaceToolsUI) {
	entries := append([]domain.InspectedToolService(nil), u.catalog.Entries...)
	order := func(s domain.ToolServiceScope) int {
		switch s {
		case domain.ToolServiceProject:
			return 0
		case domain.ToolServiceUser:
			return 1
		case domain.ToolServiceManaged:
			return 2
		default:
			return 3
		}
	}
	sort.SliceStable(entries, func(i, j int) bool {
		a, b := entries[i], entries[j]
		if a.Scope != b.Scope {
			return order(a.Scope) < order(b.Scope)
		}
		if a.ConfigurationPath != b.ConfigurationPath {
			return a.ConfigurationPath < b.ConfigurationPath
		}
		return a.Name < b.Name
	})
	group := ""
	count := 0
	query := strings.ToLower(strings.TrimSpace(u.query))
	for _, entry := range entries {
		entry := entry
		if u.session != "" && !entry.PrimarySource {
			continue
		}
		if !strings.Contains(strings.ToLower(entry.Name+" "+entry.ConfigurationPath+" "+toolConnectionLabel(entry)), query) {
			continue
		}
		count++
		if u.session == "" && string(entry.Scope)+entry.ConfigurationPath != group {
			group = string(entry.Scope) + entry.ConfigurationPath
			n.Row().Key("group:"+group).Style(style.Width(style.Fill), style.Height(36), style.Margin(12, 0, 0, 0), style.Gap(7), style.Align(style.Baseline)).Children(func() {
				inlineSymbol(workspaceIcon, entry.ConfigurationPath, n.Font{Family: t.Font, Size: 11}, 14, style.Palette.TextMuted)
				n.Text(entry.ConfigurationPath).Style(style.FontSize(11), style.FixedLineHeight(20), style.MinWidth(0), style.Shrink(1), style.SingleLine(true), style.Ellipsis("…")).TooltipTruncated()
				n.Spacer().Style(style.Grow(1))
				name := workspaceToolScopeName(entry.Scope)
				if entry.Scope != domain.ToolServiceProject {
					name += " · 继承"
				}
				n.Text(name).Style(style.FontSize(11), style.FixedLineHeight(20), style.TextColor(style.Palette.TextMuted))
				if entry.Scope == domain.ToolServiceUser && v.workspaceToolCanManage(u) {
					ghost("管理").Label("在设备设置中管理 MCP").Style(style.Height(28), style.FontSize(11), style.MarginEnd(-8), style.Padding(0, 8)).Disabled(!v.deviceState(u.key).Connected).OnClick(func() {
						v.openWorkspaceAgentManagement(u.key, u.harness, "MCP")
					})
				}
			})
		}
		n.Row().Key(entry.EntryID).Style(style.Width(style.Fill), style.Height(56), style.Gap(12), style.Align(style.Center), style.BorderColor(style.Palette.Border), style.BorderWidth(.5, 0, 0, 0)).Children(func() {
			open := control(5).Key("open").Style(style.Grow(1), style.MinWidth(0), style.Height(52), style.Padding(0, configurationHoverInset), style.Justify(style.Start)).Label("查看 MCP：" + entry.Name)
			open.Children(func() {
				n.Column().Style(style.Width(style.Fill), style.MinWidth(0)).Children(func() {
					inlineIconText(toolServiceIcon, entry.Name, n.Font{Family: t.Font, Size: 13}, 16, 8, style.Palette.Text).Style(style.Width(style.Fill), style.Ellipsis("…"))
					detail := toolConnectionLabel(entry)
					if u.session != "" && u.catalog.RuntimeKnown && entry.State == domain.ToolServiceReady {
						detail = strconv.Itoa(entry.Tools) + " 个工具"
					}
					n.Text(detail).Style(style.FontSize(11), style.FixedLineHeight(18), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.Ellipsis("…"), style.PaddingStart(24)).TooltipTruncated()
				})
			})
			open.OnClick(func() {
				u.detailID = entry.EntryID
				u.detailScroll = n.NewScrollState()
				v.bump(v.signals().toolsRev)
			})
			n.Text(workspaceToolState(u, entry)).Style(style.MarginEnd(configurationHoverInset), style.FontSize(12), style.FixedLineHeight(20), style.TextColor(style.Palette.TextMuted)).ContentTransition(n.ContentTransition{Animation: motionAnimation(160 * time.Millisecond)})
		})
	}
	if count == 0 && u.phase != toolServiceLoading {
		label := "此目录没有 MCP 配置"
		if query != "" {
			label = "没有匹配的 MCP"
		}
		n.Text(label).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.Padding(24, 0, 24, 0))
	}
}

var toolServiceIcon = svg("M7 3v5M13 3v5M4 8h12v3a6 6 0 0 1-12 0zM10 17v2")

func (v *View) workspaceToolDetail(t *n.Theme, u *workspaceToolsUI) {
	c := n.Current()
	n.DynamicOn(func() any {
		return [2]uint64{v.signals().toolsRev.Get(), v.signals().devicesRev.Get()}
	}, func(_ any) {
		var entry *domain.InspectedToolService
		for i := range u.catalog.Entries {
			if u.catalog.Entries[i].EntryID == u.detailID {
				entry = &u.catalog.Entries[i]
				break
			}
		}
		n.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Grow(1)).Children(func() {
			v.workspaceToolFeedback(t, u)
			n.ScrollView().Key("detail:"+u.slot).Style(style.Width(style.Fill), style.Height(style.Fill), style.Grow(1)).TrackScroll(u.scrollDetail()).Label("MCP 来源详情").Children(func() {
				name := "MCP"
				if entry != nil {
					name = entry.Name
				}
				n.Row().Style(style.Width(style.Fill), style.MinHeight(28), style.Gap(8), style.Align(style.Baseline), style.Padding(0, 0, 20, 0), style.BorderColor(style.Palette.Border), style.Margin(0, 0, 20, 0), style.BorderWidth(0, 0, .5, 0)).Children(func() {
					back := control(5).Key("back").Style(style.Width(28), style.Height(28), style.Padding(0), style.MarginStart(-6), style.MarginEnd(-6)).Label("返回 MCP 列表").Tooltip("返回 MCP 列表").Children(func() {
						inlineSymbol(deviceBackIcon, name, n.Font{Family: t.Font, Size: 16, Weight: 500}, 16, style.Palette.TextMuted).Style(style.FixedLineHeight(28))
					})
					back.OnClick(func() {
						u.detailID = ""
						v.bump(v.signals().toolsRev)
					})
					n.Text(name).Style(style.FontSize(16), style.FontWeight(500), style.FixedLineHeight(28), style.MinWidth(0), style.Shrink(1), style.SingleLine(true), style.Ellipsis("…"))
					if entry != nil {
						n.Text(workspaceToolState(u, *entry)).Style(style.FontSize(12), style.FixedLineHeight(20), style.MarginStart(8), style.TextColor(style.Palette.TextMuted)).ContentTransition(n.ContentTransition{Animation: motionAnimation(160 * time.Millisecond)})
					}
					n.Spacer().Style(style.Grow(1))
					if entry != nil && entry.Scope == domain.ToolServiceUser && v.workspaceToolCanManage(u) {
						configurationAction("在设备设置中管理").Label("在设备设置中管理 MCP").Style(style.MarginEnd(-8)).Disabled(!v.deviceState(u.key).Connected).OnClick(func() {
							v.openWorkspaceAgentManagement(u.key, u.harness, "MCP")
						})
					}
				})
				if entry == nil {
					n.Text("服务已不在当前来源中，请返回列表").Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
					return
				}
				n.Column().Key("metadata").Style(style.Width(style.Fill), style.Gap(4)).Children(func() {
					field := func(key, label, value string, code, copyPath bool) {
						n.Row().Key(key).Style(style.Width(style.Fill), style.MinHeight(36), style.Padding(4, 0, 4, 0), style.Gap(16), style.Align(style.Start)).Children(func() {
							n.Text(label).Style(style.Width(88), style.FontSize(12), style.FixedLineHeight(28), style.TextColor(style.Palette.TextMuted))
							textAttrs := []style.Attr{style.FontSize(13), style.FixedLineHeight(28), style.Grow(1), style.MinWidth(0)}
							if code {
								textAttrs = append(textAttrs, style.Font("monospace"), style.FontSize(12))
							}
							n.Text(value).Style(textAttrs...).Selectable()
							if !copyPath {
								n.Spacer().Style(style.Width(28))
								return
							}
							copied := n.NewSignal(false)
							var cancel func()
							n.OnCleanup(func() {
								if cancel != nil {
									cancel()
								}
							})
							copyBtn := control(6).Key("copy").Style(style.Width(28), style.Height(28), style.MarginEnd(-6)).Label("复制 MCP 配置路径").Tooltip("复制配置路径")
							copyBtn.Children(func() {
								n.DynamicOn(copied.Get, func(isCopied bool) {
									glyph := copyReplyIcon
									if isCopied {
										glyph = check
									}
									inlineSymbol(glyph, value, n.Font{Family: "monospace", Size: 12}, 16, style.Palette.TextMuted).Style(style.FixedLineHeight(28))
								})
							})
							copyBtn.OnClick(func() {
								c.WriteClipboard(value)
								copied.Set(true)
								if cancel != nil {
									cancel()
								}
								cancel = c.After(2500*time.Millisecond, func() {
									copied.Set(false)
								})
							})
						})
					}
					source := func(item domain.InspectedToolService) {
						if u.session == "" {
							field("scope:"+item.EntryID, "来源", workspaceToolScopeName(item.Scope), false, false)
						}
						if item.ConfigurationPath != "" {
							n.Column().Key("source:" + item.EntryID).Style(style.Width(style.Fill)).Label("MCP 配置来源路径").Children(func() {
								label := "配置文件"
								if u.session != "" {
									label = "当前来源"
								}
								field("path", label, item.ConfigurationPath, true, true)
							})
						}
					}
					if u.session == "" {
						source(*entry)
					} else {
						for _, item := range u.catalog.Entries {
							if item.ID == entry.ID && item.IgnoredReason == "" {
								source(item)
							}
						}
					}
					if entry.Configuration != nil && u.session == "" {
						cfg := entry.Configuration
						switch cfg.Transport {
						case "command":
							field("transport", "连接", "stdio", false, false)
							if entry.CommandHidden {
								field("command", "命令", "值已隐藏", false, false)
							} else if cfg.Command != "" {
								field("command", "命令", cfg.Command, true, false)
							}
						case "http":
							field("transport", "连接", "HTTP", false, false)
							if cfg.URL != "" {
								field("url", "地址", cfg.URL, true, false)
							}
						}
						if entry.ArgumentCount > 0 {
							field("arguments", "参数", strconv.Itoa(entry.ArgumentCount)+" 个（值已隐藏）", false, false)
						}
						if cfg.StartupSeconds > 0 {
							field("timeout", "启动超时", strconv.FormatFloat(cfg.StartupSeconds, 'f', -1, 64)+" 秒", false, false)
						}
					}
					if entry.IgnoredReason != "" {
						field("ignored", "未加载原因", entry.IgnoredReason, false, false)
					}
				})
				if u.session != "" && u.catalog.RuntimeKnown && u.phase == toolServiceLoaded && entry.State == domain.ToolServiceReady {
					n.Text("工具 · "+strconv.Itoa(entry.Tools)).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.Margin(24, 0, 8, 0))
					for _, tool := range entry.Definitions {
						n.Column().Key(tool.Name).Style(style.Width(style.Fill), style.Padding(8, 0, 8, 0), style.Gap(4), style.BorderColor(style.Palette.Border), style.BorderWidth(.5, 0, 0, 0)).Children(func() {
							n.Text(tool.Name).Style(style.Font("monospace"), style.FontSize(12), style.FixedLineHeight(20)).Selectable()
							if tool.Description != "" {
								n.Text(tool.Description).Style(style.FontSize(12), style.FixedLineHeight(18), style.TextColor(style.Palette.TextMuted))
							}
						})
					}
				}
			})
		})
	})
}
