//go:build ios || android

package main

import (
	"encoding/json"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/domain"
	"shioji/internal/protocol"
)

type workspaceToolQuery struct {
	input         protocol.ToolInspectionInput
	device, epoch string
	context       string
	directory     string
	revision      int64
}

type mobileWorkspaceTools struct {
	workspaceID, harness, folder, session string
	search, detail                        string
	searchSig                             *ui.Signal[string]
	rev                                   *ui.Signal[uint64]
	query                                 workspaceToolQuery
	result                                domain.ToolServiceInspection
	request                               *mobileRequest
	loaded                                bool
	listScroll, detailScroll              *ui.ScrollState
}

func (s *mobileWorkspaceTools) signal() *ui.Signal[uint64] {
	if s.rev == nil {
		s.rev = ui.NewSignal(uint64(0))
	}
	return s.rev
}

func (s *mobileWorkspaceTools) bump() {
	if s != nil && s.rev != nil {
		s.rev.Set(s.rev.Peek() + 1)
	}
}

func (s *mobileWorkspaceTools) searchSignal() *ui.Signal[string] {
	if s.searchSig == nil {
		s.searchSig = ui.NewSignal(s.search)
	}
	return s.searchSig
}

func (s *mobileWorkspaceTools) listScrollState() *ui.ScrollState {
	if s.listScroll == nil {
		s.listScroll = ui.NewScrollState()
	}
	return s.listScroll
}

func (s *mobileWorkspaceTools) detailScrollState() *ui.ScrollState {
	if s.detailScroll == nil {
		s.detailScroll = ui.NewScrollState()
	}
	return s.detailScroll
}

func (s *mobileWorkspaceTools) sessions(a *mobileApp) []domain.Session {
	var sessions []domain.Session
	for _, entry := range a.model.Snapshot.Sessions {
		if !entry.Archived && entry.WorkspaceID == s.workspaceID && entry.HarnessID == s.harness && entry.Context.CWD != "" {
			sessions = append(sessions, entry)
		}
	}
	return sessions
}

func (s *mobileWorkspaceTools) currentQuery(a *mobileApp) workspaceToolQuery {
	ws := a.workspace(s.workspaceID)
	q := workspaceToolQuery{
		input:  protocol.ToolInspectionInput{WorkspaceID: s.workspaceID, HarnessID: s.harness, Directory: s.folder, SessionID: s.session},
		device: a.model.Snapshot.DeviceID, epoch: a.model.ConnectionEpoch, revision: ws.Revision, directory: s.folder,
	}
	if ws.ID == "" || ws.Archived || ws.DeviceID != q.device || !slices.Contains(ws.Folders, s.folder) {
		return workspaceToolQuery{}
	}
	for _, agent := range a.model.Readiness.Harnesses {
		if agent.ID != s.harness || !agent.Configured || !agent.Capabilities.ToolServiceInspection {
			continue
		}
		if s.session != "" {
			session := a.sessionByID(s.session)
			if session.Archived || session.WorkspaceID != s.workspaceID || session.HarnessID != s.harness || session.Context.CWD == "" {
				return workspaceToolQuery{}
			}
			q.input.Directory, q.directory = "", session.Context.CWD
			raw, _ := json.Marshal(session.Context)
			q.context = session.ThreadID + "\x00" + string(raw)
		}
		raw, _ := json.Marshal(agent.Installation)
		q.context += "\x00" + string(raw)
		return q
	}
	return workspaceToolQuery{}
}

func (s *mobileWorkspaceTools) load(a *mobileApp, w *mygo.Window) {
	q := s.currentQuery(a)
	req := s.request
	if q.input.WorkspaceID == "" || s.query != q || req == nil || !a.model.Connected || a.model.WorkerMinor < 26 || req.busy {
		return
	}
	if a.preview {
		s.result = previewWorkspaceTools(q, a.workspace(s.workspaceID).Folders[0])
		s.loaded = true
		return
	}
	a.pageJob(w, req, "runtime.tools.inspect", q.input, decodePage(func(result domain.ToolServiceInspection) error {
		if s.request != req || s.currentQuery(a) != q || !a.model.Connected {
			return nil
		}
		sort.SliceStable(result.Entries, func(i, j int) bool {
			a, b := result.Entries[i], result.Entries[j]
			if a.ConfigurationPath != b.ConfigurationPath {
				return a.ConfigurationPath < b.ConfigurationPath
			}
			return a.Name < b.Name
		})
		s.result, s.loaded = result, true
		s.bump()
		return nil
	}))
}

func (s *mobileWorkspaceTools) selectScope(harness, folder, session string) {
	if s.harness == harness && s.folder == folder && s.session == session {
		return
	}
	s.harness, s.folder, s.session = harness, folder, session
	s.detail = ""
	s.listScroll, s.detailScroll = ui.NewScrollState(), ui.NewScrollState()
	s.bump()
}

func (s *mobileWorkspaceTools) view(a *mobileApp, w *mygo.Window) {
	ui.Dynamic(func() {
		_ = s.signal().Get()
		if s.request != nil {
			_ = s.request.signal().Get()
		}
		var choices []domain.HarnessInfo
		var agent domain.HarnessInfo
		for _, info := range a.model.Readiness.Harnesses {
			if info.Configured && info.Capabilities.ToolServiceInspection {
				choices = append(choices, info)
				if info.ID == s.harness || agent.ID == "" {
					agent = info
				}
			}
		}
		ws := a.workspace(s.workspaceID)
		switch {
		case a.model.WorkerMinor < 26 && a.model.Connected:
			mobileContent(contentMaxWidth).Style(style.Padding(0, pageInset, 0, pageInset)).Children(func() {
				mobileMessage("更新设备执行服务后才能查看工作区 MCP")
			})
			return
		case agent.ID == "" || ws.Archived || len(ws.Folders) == 0:
			message := "此设备暂无支持 MCP 来源检查的 Agent"
			if !a.model.Connected {
				message = "连接执行设备后查看 MCP 来源"
			} else if ws.Archived || len(ws.Folders) == 0 {
				message = "此工作区没有可检查的目录"
			}
			mobileContent(contentMaxWidth).Style(style.Padding(0, pageInset, 0, pageInset)).Children(func() { mobileMessage(message) })
			return
		}
		if s.harness != agent.ID {
			s.selectScope(agent.ID, s.folder, "")
		}
		if !slices.Contains(ws.Folders, s.folder) {
			s.selectScope(agent.ID, ws.Folders[0], s.session)
		}
		if s.session != "" && !slices.ContainsFunc(s.sessions(a), func(entry domain.Session) bool { return entry.ID == s.session }) {
			s.selectScope(agent.ID, s.folder, "")
		}
		if q := s.currentQuery(a); s.query != q || s.request == nil {
			s.query, s.loaded = q, false
			s.result = domain.ToolServiceInspection{}
			s.request = &mobileRequest{}
			_ = s.request.signal().Get()
		}
		if !s.loaded && !s.request.busy && s.request.err == "" {
			s.load(a, w)
		}
		live := a.model.Connected && s.loaded && !s.request.busy && s.request.err == "" && s.result.RuntimeKnown && s.session != ""
		mobileContent(contentMaxWidth).Style(style.Grow(1), style.Basis(0), style.MinHeight(0), style.Padding(0, pageInset), style.Overflow(style.Clip)).Children(func() {
			if s.detail == "" {
				ui.Column().Key("source-list").Style(style.Width(style.Fill), style.Height(style.Fill), mobileHorizontalStyle(-100)).Children(func() {
					s.list(a, w, ws, agent, choices, live)
				})
			} else {
				ui.Column().Key("source-detail").Style(style.Width(style.Fill), style.Height(style.Fill), mobileHorizontalStyle(100)).Children(func() {
					s.showDetail(a, w, agent, live)
				})
			}
		})
	})
}

func (s *mobileWorkspaceTools) feedback(a *mobileApp) {
	recovery, recovering := a.inlineConnectionRecovery()
	switch {
	case recovering:
		if recovery != "" {
			mobileMessage(recovery)
		}
	case !a.presentationConnected():
		mobileMessage("设备未连接")
	case s.request.err != "":
		s.request.status()
	case s.request.busy:
		mobileMessage("正在检查 MCP 来源…")
	default:
		for _, warning := range s.result.Warnings {
			mobileMessage(warning)
		}
	}
}

func (s *mobileWorkspaceTools) list(a *mobileApp, w *mygo.Window, ws domain.Workspace, agent domain.HarnessInfo, agents []domain.HarnessInfo, live bool) {
	searchSig := s.searchSignal()
	ui.Watch(searchSig.Get, func(next, _ string) { s.search = next })
	ui.Row().Style(style.Align(style.Center), style.Gap(6), style.Margin(0, 0, 8, 0)).Children(func() {
		ui.TextInputBase(searchSig).Placeholder("搜索 MCP").Key("search").Label("搜索 MCP").
			Style(style.TextColor(mobilePalette.ink), style.PlaceholderColor(mobilePalette.secondary), style.FontSize(mobileScaledSize(controlTextSize)), style.MinHeight(mobileTapSize()), style.Grow(1), style.MinWidth(0), style.Padding(0, 10, 0, 10), style.Radius(10), style.Background(mobilePalette.inset))
		if len(agents) > 1 {
			iconAction(agent.Name, "MCP Agent", nil, 0, pickerSymbol, 12, 13, 400, nil).
				Style(style.Padding(0, 3, 0, 3), style.MaxWidth(style.Percent(31))).Menu(func(m *ui.Menu) {
				for _, next := range agents {
					menuChoice(m, next.Name, next.ID == agent.ID, func() { s.selectScope(next.ID, s.folder, "") })
				}
			})
		}
		action("刷新", func() { s.load(a, w) }).Label("刷新工作区 MCP").
			Disabled(!a.model.Connected || s.request.busy).KeepFocus().Style(style.Padding(0, 5, 0, 5))
	})
	sessions := s.sessions(a)
	scope := "配置来源"
	if s.session != "" {
		scope = a.sessionByID(s.session).Title
	}
	rowDivider(ui.Row().Style(style.Gap(4), style.Align(style.Center)), mobilePalette.line).Children(func() {
		iconAction(scope, "MCP 查看范围", nil, 0, pickerSymbol, 12, 13, 500, nil).
			Style(style.Padding(0, 0, 0, 0), style.Grow(1), style.MinWidth(0), style.Justify(style.Start)).Menu(func(m *ui.Menu) {
			menuChoice(m, "配置来源", s.session == "", func() { s.selectScope(s.harness, s.folder, "") })
			for _, entry := range sessions {
				menuChoice(m, entry.Title, entry.ID == s.session, func() { s.selectScope(s.harness, s.folder, entry.ID) })
			}
		})
		if s.session == "" && len(ws.Folders) > 1 {
			iconAction(path.Base(s.folder), "MCP 查询目录", folderSymbol, 15, pickerSymbol, 12, 13, 400, nil).
				Style(style.Padding(0, 0, 0, 0), style.MaxWidth(style.Percent(55))).Value(s.folder).Menu(func(m *ui.Menu) {
				for _, dir := range ws.Folders {
					menuChoice(m, dir, dir == s.folder, func() { s.selectScope(s.harness, dir, "") })
				}
			})
		} else {
			oneLine(path.Base(s.query.directory), 13, mobilePalette.secondary).Style(style.MaxWidth(style.Percent(43))).Label(s.query.directory)
		}
	})
	ui.ScrollView().Key("entries").Style(style.Grow(1), style.Basis(0), style.MinHeight(0)).TrackScroll(s.listScrollState()).Label("工作区 MCP 列表").Children(func() {
		s.feedback(a)
		ui.Dynamic(func() {
			query := strings.ToLower(strings.TrimSpace(searchSig.Get()))
			count := 0
			for _, scope := range []domain.ToolServiceScope{domain.ToolServiceProject, domain.ToolServiceUser, domain.ToolServiceManaged, domain.ToolServiceOther} {
				lastSource := ""
				showHeading := true
				for _, entry := range s.result.Entries {
					if entry.Scope != scope || (s.session != "" && !entry.PrimarySource) ||
						!strings.Contains(strings.ToLower(entry.Name+" "+entry.ConfigurationPath+" "+workspaceToolConnection(entry)), query) {
						continue
					}
					count++
					if s.session == "" && (showHeading || lastSource != entry.ConfigurationPath) {
						showHeading, lastSource = false, entry.ConfigurationPath
						ui.Row().Key([2]string{string(scope), lastSource}).Style(style.MinHeight(32), style.Align(style.Center), style.Gap(8)).Children(func() {
							oneLine(workspaceToolScopeTitle(scope), 12, mobilePalette.secondary).Style(style.FontWeight(600), style.NoShrink(true))
							if lastSource != "" {
								oneLine(lastSource, 11, mobilePalette.secondary).Style(style.Grow(1), style.MinWidth(0), style.TextAlign(style.End))
							}
						})
					}
					secondary := workspaceToolConnection(entry)
					if live && entry.State == domain.ToolServiceReady {
						secondary = strconv.Itoa(entry.Tools) + " 个工具"
					}
					status := workspaceToolDisplayState(entry, s.session != "", live)
					entryID := entry.EntryID
					rowDivider(mobileButton("查看 MCP："+entry.Name, func() {
						s.detail = entryID
						s.detailScroll = ui.NewScrollState()
						s.bump()
					}).Key(entry.EntryID).Style(style.MinHeight(max(contentRowHeight, mobileTapSize())), style.Align(style.Center), style.Gap(8), style.Padding(6, 0, 6, 0)), mobilePalette.line).
						Value(status).KeepFocus().Children(func() {
						ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).PassThrough(true).Children(func() {
							oneLine(entry.Name, bodyTextSize, mobilePalette.ink).PassThrough(true)
							if secondary != "" {
								oneLine(secondary, 12, mobilePalette.secondary).PassThrough(true)
							}
						})
						oneLine(status, 12, mobilePalette.secondary).Style(style.NoShrink(true)).PassThrough(true)
						ui.Icon(rightSymbol).Style(style.Width(13), style.Height(13), style.TextColor(mobilePalette.secondary)).PassThrough(true)
					})
				}
			}
			if count == 0 && s.loaded && !s.request.busy {
				message := "此目录没有 MCP 配置"
				if query != "" {
					message = "没有匹配的 MCP"
				}
				mobileMessage(message)
			}
		})
	})
}

func (s *mobileWorkspaceTools) showDetail(a *mobileApp, w *mygo.Window, agent domain.HarnessInfo, live bool) {
	var entry domain.InspectedToolService
	for _, candidate := range s.result.Entries {
		if candidate.EntryID == s.detail {
			entry = candidate
			break
		}
	}
	title := entry.Name
	if title == "" {
		title = "MCP 来源"
	}
	rowDivider(ui.Row().Style(style.Gap(4), style.MinHeight(mobileTapSize()), style.Align(style.Center)), mobilePalette.line).Children(func() {
		iconButton("返回 MCP 列表", backSymbol, 18, func() { s.detail = ""; s.bump() })
		ui.Row().Style(style.Grow(1), style.MinWidth(0), style.Align(style.Baseline), style.Gap(7)).Children(func() {
			oneLine(title, 16, mobilePalette.ink).Style(style.FontWeight(550), style.MinWidth(0), style.Shrink(1))
			if entry.EntryID != "" {
				oneLine(workspaceToolDisplayState(entry, s.session != "", live), 12, mobilePalette.secondary).Style(style.NoShrink(true))
			}
		})
		if entry.Scope == domain.ToolServiceUser && agent.Capabilities.ToolServices {
			action("设备管理", func() {
				a.openAgentSettingsAt(w, agent, "MCP", "", func() {
					s.request = &mobileRequest{}
					s.loaded = false
					s.load(a, w)
					s.bump()
				})
			}).Label("管理设备 MCP").Style(style.Padding(0, 3, 0, 3)).Disabled(!a.model.Connected)
		}
	})
	ui.ScrollView().Key("metadata").Style(style.Grow(1), style.Basis(0), style.MinHeight(0), style.Padding(8, 0, 8, 0)).TrackScroll(s.detailScrollState()).
		Label("MCP 来源详情").Children(func() {
		s.feedback(a)
		if entry.EntryID == "" {
			if !s.request.busy {
				mobileMessage("此服务已不在当前来源中")
			}
			return
		}
		if s.session == "" {
			mobileMetadataField("来源", workspaceToolScopeTitle(entry.Scope), "")
			mobileMetadataField("配置文件", entry.ConfigurationPath, "复制配置路径")
			mobileMetadataField("连接", workspaceToolConnection(entry), "")
			if cfg := entry.Configuration; cfg != nil && cfg.StartupSeconds > 0 {
				mobileMetadataField("启动超时", strconv.FormatFloat(cfg.StartupSeconds, 'f', -1, 64)+" 秒", "")
			}
		} else {
			for _, source := range s.result.Entries {
				if source.ID == entry.ID && source.IgnoredReason == "" {
					mobileMetadataField("当前来源", source.ConfigurationPath, "复制配置路径")
				}
			}
		}
		mobileMetadataField("未加载原因", entry.IgnoredReason, "")
		if live && entry.State == domain.ToolServiceReady {
			mobileGroupHeading("工具 · " + strconv.Itoa(entry.Tools))
			for _, tool := range entry.Definitions {
				rowDivider(ui.Column().Key(tool.Name).Style(style.Gap(4), style.Padding(8, 0, 8, 0)), mobilePalette.line).Children(func() {
					label(tool.Name, 13, mobilePalette.ink).Style(style.Font("monospace")).Selectable()
					if tool.Description != "" {
						label(tool.Description, 12, mobilePalette.secondary).Selectable()
					}
				})
			}
		}
	})
}

func workspaceToolScopeTitle(scope domain.ToolServiceScope) string {
	switch scope {
	case domain.ToolServiceProject:
		return "项目级"
	case domain.ToolServiceUser:
		return "用户级 · 继承"
	case domain.ToolServiceManaged:
		return "受管理 · 继承"
	default:
		return "其他来源"
	}
}

func workspaceToolDisplayState(entry domain.InspectedToolService, session, live bool) string {
	if entry.IgnoredReason != "" {
		return "未加载"
	}
	if !session {
		if entry.Configuration != nil && !entry.Configuration.Enabled {
			return "已停用"
		}
		return "已配置"
	}
	if !live {
		return "状态未知"
	}
	switch entry.State {
	case domain.ToolServiceReady:
		return "已连接"
	case domain.ToolServiceDisabled, domain.ToolServiceNotLoaded:
		return "未加载"
	case domain.ToolServiceAuthorizationRequired, domain.ToolServiceConnecting, domain.ToolServiceFailed:
		return mobileToolLabel(entry.ToolService)
	default:
		return "状态未知"
	}
}

func workspaceToolConnection(entry domain.InspectedToolService) string {
	if cfg := entry.Configuration; cfg != nil {
		switch cfg.Transport {
		case "http":
			if cfg.URL == "" {
				return "HTTP"
			}
			return "HTTP · " + cfg.URL
		case "command":
			parts := []string{"stdio"}
			if entry.CommandHidden {
				parts = append(parts, "命令值已隐藏")
			} else if cfg.Command != "" {
				parts = append(parts, cfg.Command)
			}
			if entry.ArgumentCount > 0 {
				parts = append(parts, strconv.Itoa(entry.ArgumentCount)+" 个参数（值已隐藏）")
			}
			return strings.Join(parts, " · ")
		}
		return "连接方式未设置"
	}
	return ""
}
