package main

import (
	"encoding/json"
	"errors"
	"slices"
	"sort"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown"

	"shioji/internal/domain"
	"shioji/internal/protocol"
)

type mobileSkillScope struct {
	device, epoch, harness, installation, directory string
	revision                                        int64
	teamOnly                                        bool
}

type mobileSkillRequests struct {
	list, change mobileRequest
	detail       *mobileRequest
}

type mobileManagedSkills struct {
	workspace, harness string
	teamOnly           bool
	scope              mobileSkillScope
	requests           *mobileSkillRequests
	catalog            domain.SkillInventory
	document                      domain.SkillDocument
	detail, search                string
	standaloneDetail, editingTeam bool
	editDraft, editErr            string
	editEditor                    *editor.State
	editEditorSeed                string
	editBusy                      bool
	loaded                        bool
	listScroll         ui.ScrollState
	detailScroll       ui.ScrollState
}

func (a *mobileApp) openDeviceTeamSkills(parent *mygo.Window) {
	skills := mobileManagedSkills{teamOnly: true}
	var w *mygo.Window
	w = a.page("Team Skills", func(c *ui.Context) {
		var agent domain.HarnessInfo
		if a.model.WorkerMinor < protocol.DeviceTeamSkillsMinor {
			for _, entry := range a.model.Readiness.Harnesses {
				if entry.Configured && entry.Capabilities.SkillManagement {
					agent = entry
					break
				}
			}
			if agent.ID == "" {
				for _, entry := range a.model.Readiness.Harnesses {
					if entry.Capabilities.SkillManagement {
						agent = entry
						break
					}
				}
			}
		}
		skills.harness = agent.ID
		skills.view(a, c, w, agent, nil, false)
	})
	a.pushNativePage(parent, w, nativePageOptions{})
}

func (s *mobileManagedSkills) currentScope(a *mobileApp, agent domain.HarnessInfo) mobileSkillScope {
	if s.teamOnly {
		if a.model.WorkerMinor < protocol.OrchestrationMinor {
			return mobileSkillScope{}
		}
		if a.model.WorkerMinor >= protocol.DeviceTeamSkillsMinor {
			return mobileSkillScope{device: a.model.Snapshot.DeviceID, epoch: a.model.ConnectionEpoch, teamOnly: true}
		}
	}
	for _, entry := range a.model.Readiness.Harnesses {
		if entry.ID == agent.ID {
			agent = entry
			break
		}
	}
	if agent.ID == "" || !agent.Capabilities.SkillManagement {
		return mobileSkillScope{}
	}
	raw, _ := json.Marshal(agent.Installation)
	scope := mobileSkillScope{device: a.model.Snapshot.DeviceID, epoch: a.model.ConnectionEpoch, harness: agent.ID, installation: string(raw), teamOnly: s.teamOnly}
	if s.workspace != "" {
		ws := a.workspace(s.workspace)
		if ws.ID == "" || ws.Archived || ws.DeviceID != scope.device || len(ws.Folders) == 0 {
			return mobileSkillScope{}
		}
		scope.revision, scope.directory = ws.Revision, ws.Folders[0]
	}
	return scope
}

func (s *mobileManagedSkills) ready(a *mobileApp, w *mygo.Window, agent domain.HarnessInfo) bool {
	if s.teamOnly {
		return a.pageCurrent(w) && a.model.Connected && a.model.WorkerMinor >= protocol.OrchestrationMinor &&
			s.scope.teamOnly && s.currentScope(a, agent) == s.scope &&
			(a.model.WorkerMinor >= protocol.DeviceTeamSkillsMinor || s.scope.harness != "")
	}
	return a.pageCurrent(w) && a.model.Connected && a.model.WorkerMinor >= 25 &&
		s.harness == agent.ID && s.scope.harness != "" && s.currentScope(a, agent) == s.scope
}

func (s *mobileManagedSkills) load(a *mobileApp, w *mygo.Window, agent domain.HarnessInfo) {
	if !s.ready(a, w, agent) || s.requests.list.busy || s.requests.change.busy {
		return
	}
	req := s.requests
	req.detail = &mobileRequest{}
	s.loaded = false
	receive := func(next domain.SkillInventory) error {
		if s.requests != req || !s.ready(a, w, agent) {
			return nil
		}
		sort.SliceStable(next.Entries, func(i, j int) bool {
			a, b := next.Entries[i], next.Entries[j]
			if a.Scope != b.Scope {
				return mobileSkillScopeOrder(a.Scope) < mobileSkillScopeOrder(b.Scope)
			}
			if a.Directory != b.Directory {
				return a.Directory < b.Directory
			}
			return a.Name < b.Name
		})
		req.change.err = ""
		s.catalog, s.loaded = next, true
		s.read(a, w, agent)
		return nil
	}
	in := protocol.SkillManagementInput{WorkspaceID: s.workspace, HarnessID: agent.ID}
	if a.preview {
		req.list.err = ""
		_ = receive(a.previewSkillInventory(in))
		w.Invalidate()
		return
	}
	a.pageJob(w, &req.list, "runtime.skills.list", in, decodePage(receive))
}

func (s *mobileManagedSkills) read(a *mobileApp, w *mygo.Window, agent domain.HarnessInfo) {
	req, id := s.requests, s.detail
	if id == "" || !s.ready(a, w, agent) || !s.loaded || req.detail.busy {
		return
	}
	if !slices.ContainsFunc(s.catalog.Entries, func(e domain.ManagedSkill) bool { return e.ID == id }) {
		s.document = domain.SkillDocument{}
		req.detail.err = "此 Skill 已不在当前来源中"
		return
	}
	detail := req.detail
	receive := func(doc domain.SkillDocument) error {
		if s.requests != req || req.detail != detail || s.detail != id || !s.ready(a, w, agent) {
			return nil
		}
		if doc.ID != id {
			return errors.New("Skill 内容与当前来源不一致")
		}
		s.document = doc
		return nil
	}
	if a.preview {
		_ = receive(previewSkillDocument(id))
		w.Invalidate()
		return
	}
	in := protocol.SkillManagementInput{WorkspaceID: s.workspace, HarnessID: agent.ID, SkillChange: domain.SkillChange{ID: id}}
	a.pageJob(w, detail, "runtime.skills.read", in, decodePage(receive))
}

func (s *mobileManagedSkills) writable(entry domain.ManagedSkill) bool {
	return entry.CanEnable && (s.workspace != "" && entry.Scope == domain.SkillProject || s.workspace == "" && entry.Scope == domain.SkillUser)
}

func (s *mobileManagedSkills) change(a *mobileApp, w *mygo.Window, agent domain.HarnessInfo, entry domain.ManagedSkill, enabled bool) {
	req := s.requests
	if !s.ready(a, w, agent) || !s.writable(entry) || !s.loaded || s.catalog.Revision == "" || req.change.busy {
		return
	}
	req.change.err = ""
	in := protocol.SkillManagementInput{WorkspaceID: s.workspace, HarnessID: agent.ID,
		SkillChange: domain.SkillChange{ID: entry.ID, Revision: s.catalog.Revision, Enabled: enabled}}
	receive := func(result domain.SkillChangeResult) error {
		if s.requests != req || !s.ready(a, w, agent) {
			return nil
		}
		if !result.Saved || result.Enabled != enabled {
			return errors.New("Skill 配置未确认")
		}
		s.load(a, w, agent)
		return nil
	}
	if a.preview {
		if err := receive(a.previewChangeSkill(in)); err != nil {
			req.change.err = friendlyMobileError(err.Error())
			w.Invalidate()
		}
		return
	}
	a.pageJob(w, &req.change, "runtime.skills.change", in, decodePage(receive))
}

func (s *mobileManagedSkills) workspaceView(a *mobileApp, c *ui.Context, w *mygo.Window) {
	var agents []domain.HarnessInfo
	for _, entry := range a.model.Readiness.Harnesses {
		if entry.Configured && entry.Capabilities.SkillManagement {
			agents = append(agents, entry)
		}
	}
	var selected domain.HarnessInfo
	if len(agents) > 0 {
		selected = agents[0]
		for _, agent := range agents {
			if agent.ID == s.harness {
				selected = agent
				break
			}
		}
	}
	s.harness = selected.ID
	s.view(a, c, w, selected, agents, false)
}

func (s *mobileManagedSkills) view(a *mobileApp, c *ui.Context, w *mygo.Window, agent domain.HarnessInfo, agents []domain.HarnessInfo, unsaved bool) {
	scope := s.currentScope(a, agent)
	if scope != s.scope || s.requests == nil {
		previous := s.scope
		previous.epoch = scope.epoch
		if s.requests != nil && previous != scope {
			s.catalog, s.document = domain.SkillInventory{}, domain.SkillDocument{}
			s.detail = ""
			s.listScroll, s.detailScroll = ui.ScrollState{}, ui.ScrollState{}
		}
		s.scope, s.requests, s.loaded = scope, &mobileSkillRequests{detail: &mobileRequest{}}, false
	}
	mobileContent(c, contentMaxWidth).Grow(1).Basis(0).MinHeight(0).Padding(0, pageInset).Children(func() {
		switch {
		case unsaved:
			mobileMessage(c, "保存 Agent 配置后查看 Skills")
		case !a.model.Connected && len(s.catalog.Entries) == 0:
			mobileMessage(c, "连接执行设备后查看 Skills")
		case a.model.Connected && a.model.WorkerMinor < 25:
			mobileMessage(c, "更新设备执行服务后才能管理 Skills")
		case !s.teamOnly && scope.harness == "":
			message := "此 Agent 不支持 Skills 管理"
			if s.workspace != "" {
				message = "此工作区没有可检查的 Skills 来源"
			}
			mobileMessage(c, message)
		case s.teamOnly && !scope.teamOnly:
			mobileMessage(c, "更新设备执行服务后可管理 Team Skills")
		default:
			if !s.loaded && s.requests.list.err == "" && s.requests.change.err == "" {
				s.load(a, w, agent)
			}
			page, index := "list", 0
			if s.detail != "" {
				page, index = "detail", 1
			}
			mobileSettingsPanel(c.Key("skills-panel"), page, index, func() {
				if s.detail == "" {
					s.list(a, c, w, agent, agents)
				} else {
					s.showDetail(a, c, w, agent)
				}
			})
		}
	})
}

func (s *mobileManagedSkills) refreshButton(a *mobileApp, c *ui.Context, w *mygo.Window, agent domain.HarnessInfo) {
	action(c, "刷新", func() { s.load(a, w, agent) }).Label("刷新 Skills").KeepFocus().PaddingX(4).
		Disabled(!a.model.Connected || s.requests.list.busy || s.requests.change.busy)
}

func (s *mobileManagedSkills) notice(a *mobileApp, c *ui.Context) {
	req := s.requests
	message := ""
	warning := false
	recovery, recovering := a.inlineConnectionRecovery(c)
	switch {
	case recovering:
		message = recovery
	case !a.presentationConnected(c):
		message = "设备未连接，显示上次结果"
	case req.change.busy:
		message = "正在保存…"
	case req.list.busy:
		message = "正在读取 Skills…"
	case req.change.err != "":
		message, warning = "切换未生效："+friendlyMobileError(req.change.err), true
	case req.list.err != "":
		message, warning = "无法读取 Skills："+friendlyMobileError(req.list.err), true
	case s.detail != "" && req.detail.busy:
		message = "正在读取 Skill 内容…"
	case s.detail != "" && req.detail.err != "":
		message, warning = friendlyMobileError(req.detail.err), true
	}
	if message != "" {
		ui.Column(c.Key("skill-notice")).Transition(mobilePanelTransition).Children(func() {
			if warning {
				label(c, message, captionTextSize, palette(c).warning).Role(ui.RoleStatus).Padding(6, 0)
			} else {
				mobileMessage(c, message)
			}
		})
	}
}

func (s *mobileManagedSkills) list(a *mobileApp, c *ui.Context, w *mygo.Window, agent domain.HarnessInfo, agents []domain.HarnessInfo) {
	p := palette(c)
	ui.Row(c).AlignItems(ui.Center).Gap(6).Margin(0, 0, 8).Children(func() {
		searchKey := c.Key("search")
		mobileSearchField(searchKey, ui.Row(searchKey).Grow(1).MinWidth(0), &s.search, "搜索 Skills", "搜索 Skills", func() {
			if s.search != "" {
				iconButton(searchKey.Key("clear"), "清除 Skills 搜索", closeSymbol, 13, func() { s.search = "" }).KeepFocus().Margin(0, -9, 0, 0)
			}
		})
		if len(agents) > 1 {
			iconAction(c.Key("agent"), agent.Name, "Skills Agent", nil, 0, pickerSymbol, 12, 13, 400, nil).
				PaddingX(3).MaxWidthPercent(30).Menu(func(m *ui.Menu) {
				for _, item := range agents {
					menuChoice(m, item.Name, item.ID == agent.ID, func() { s.harness = item.ID })
				}
			})
		}
		s.refreshButton(a, c.Key("refresh"), w, agent)
	})
	s.notice(a, c)
	ui.Scroll(c.Key("inventory")).Grow(1).Basis(0).MinHeight(0).TrackScroll(&s.listScroll).Label("Skills 列表").Children(func() {
		query := strings.ToLower(strings.TrimSpace(s.search))
		group := [2]string{}
		count := 0
		hideTeamInProfile := !s.teamOnly && s.workspace == "" && a.model.WorkerMinor >= protocol.OrchestrationMinor
		for _, entry := range s.catalog.Entries {
			if s.teamOnly && !entry.Team {
				continue
			}
			if hideTeamInProfile && entry.Team {
				continue
			}
			if s.workspace == "" && entry.Scope == domain.SkillProject ||
				!strings.Contains(strings.ToLower(entry.Name+" "+entry.Description+" "+entry.Directory+" "+mobileSkillScopeTitle(entry.Scope)), query) {
				continue
			}
			key := [2]string{string(entry.Scope), entry.Directory}
			if count == 0 || key != group {
				group = key
				title := mobileSkillScopeTitle(entry.Scope)
				if s.workspace != "" && entry.Scope != domain.SkillProject {
					title += " · 继承"
				}
				ui.Row(c.Key(group)).MinHeight(32).AlignItems(ui.Center).Gap(8).Children(func() {
					oneLine(c, title, 12, p.secondary).FontWeight(600).Shrink(0)
					if entry.Directory != "" {
						oneLine(c, entry.Directory, 11, p.secondary).Grow(1).MinWidth(0).TextAlign(ui.End)
					}
				})
			}
			count++
			row := c.Key(entry.ID)
			rowDivider(ui.Row(row).MinHeight(max(contentRowHeight, mobileTapSize(c))).AlignItems(ui.Center).Gap(6), p.line).Children(func() {
				state := "已停用"
				if entry.Enabled {
					state = "已启用"
				}
				mobileButton(row, "查看 Skill："+entry.Name, func() {
					s.detail, s.document, s.detailScroll = entry.ID, domain.SkillDocument{}, ui.ScrollState{}
					s.editingTeam, s.editErr = false, ""
					s.requests.detail = &mobileRequest{}
					s.read(a, w, agent)
				}).Value(state).MinHeight(max(contentRowHeight, mobileTapSize(c))).Grow(1).MinWidth(0).AlignItems(ui.Center).KeepFocus().Gap(6).Children(func() {
					ui.Column(row).Grow(1).MinWidth(0).Gap(3).PassThrough().Children(func() {
						ui.Row(row).Gap(6).AlignItems(ui.Center).PassThrough().Children(func() {
							oneLine(row, entry.Name, bodyTextSize, p.ink).Shrink(1).MinWidth(0).PassThrough()
							if entry.Team {
								ui.Text(row, "团队").FontSize(11).TextColor(p.ink).Padding(1, 5).Radius(4).Background(p.inset).Shrink(0).PassThrough()
							}
						})
						oneLine(row, entry.Description, 12, p.secondary).PassThrough()
					})
					if !s.writable(entry) {
						oneLine(row, state, 12, p.secondary).Shrink(0).PassThrough()
					}
					ui.Icon(row, rightSymbol).Size(13, 13).TextColor(p.secondary).PassThrough()
				})
				if s.writable(entry) {
					s.toggle(a, row.Key("toggle"), w, agent, entry)
				}
			})
		}
		if count == 0 && s.loaded {
			message := "未发现 Skills"
			if query != "" {
				message = "没有匹配的 Skills"
			}
			mobileMessage(c, message)
		}
		for i, warning := range s.catalog.Warnings {
			mobileMessage(c.Key(i), warning)
		}
	})
}

func (s *mobileManagedSkills) toggle(a *mobileApp, c *ui.Context, w *mygo.Window, agent domain.HarnessInfo, entry domain.ManagedSkill) {
	enabled := entry.Enabled
	mobileSwitch(c, "启停 Skill："+entry.Name, &enabled, func() { s.change(a, w, agent, entry, enabled) }).
		Disabled(!a.model.Connected || !s.loaded || s.catalog.Revision == "" || s.requests.change.busy)
}

func mobileSkillMarkdownLanguage() *editor.Language {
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

func mobileSkillFrontmatterEndLine(text string) int {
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

func (s *mobileManagedSkills) showDetail(a *mobileApp, c *ui.Context, w *mygo.Window, agent domain.HarnessInfo) {
	p := palette(c)
	index := slices.IndexFunc(s.catalog.Entries, func(entry domain.ManagedSkill) bool { return entry.ID == s.detail })
	entry := domain.ManagedSkill{}
	if index >= 0 {
		entry = s.catalog.Entries[index]
	}
	title := entry.Name
	if title == "" {
		title = "Skill"
	}
	// When hosted inside a dedicated UIKit detail page (standaloneDetail), the
	// navigation bar already owns the single page title and native back button
	// (AGENTS.md:223 — never draw a second title row).
	if !s.standaloneDetail {
		rowDivider(ui.Row(c).MinHeight(mobileTapSize(c)).Gap(4).AlignItems(ui.Center), p.line).Children(func() {
			iconButton(c.Key("back"), "返回 Skills 列表", backSymbol, 18, func() {
				s.detail = ""
				s.editingTeam, s.editErr = false, ""
				s.editEditor, s.editEditorSeed = nil, ""
				s.requests.detail = &mobileRequest{}
			})
			oneLine(c, title, 16, p.ink).FontWeight(550).Grow(1).MinWidth(0)
			if entry.Team && entry.Editable && s.document.ID == s.detail && (a.controller != nil || a.preview) {
				btnLabel := "编辑"
				if s.editingTeam {
					btnLabel = "取消"
				}
				action(c.Key("edit-team"), btnLabel, func() {
					if !s.editingTeam {
						s.editingTeam = true
						s.editDraft = s.document.Text
						s.editEditor, s.editEditorSeed = nil, ""
						s.editErr = ""
					} else {
						s.editingTeam = false
						s.editEditor, s.editEditorSeed = nil, ""
						s.editErr = ""
					}
				}).PaddingX(3).Disabled(!a.model.Connected || s.editBusy)
			}
			if s.workspace != "" && entry.ID != "" && entry.Scope != domain.SkillProject && !s.editingTeam {
				action(c.Key("manage"), "设备管理", func() {
					a.openAgentSettingsAt(w, agent, "Skills", entry.ID, func() { s.load(a, w, agent) })
				}).Label("管理设备 Skills").PaddingX(3).Disabled(!a.model.Connected || s.requests.change.busy)
			} else if s.writable(entry) {
				s.toggle(a, c.Key("toggle"), w, agent, entry)
			}
			s.refreshButton(a, c.Key("refresh"), w, agent)
		})
	}
	s.notice(a, c)
	ui.Scroll(c.Key("document")).Grow(1).Basis(0).MinHeight(0).TrackScroll(&s.detailScroll).Label("Skill 说明").Children(func() {
		if entry.ID != "" {
			mobileMetadataField(c.Key("scope"), "来源", mobileSkillScopeTitle(entry.Scope), "")
			mobileMetadataField(c.Key("path"), "文件", entry.Path, "复制 Skill 路径")
			if entry.ReadOnlyReason != "" && (s.workspace == "" || entry.Scope == domain.SkillProject) {
				mobileMessage(c, entry.ReadOnlyReason)
			}
		}
		if s.document.ID == s.detail && s.document.Text != "" {
			if s.editingTeam && entry.Team && entry.Editable && (a.controller != nil || a.preview) {
				if s.editEditor == nil || s.editEditorSeed != s.editDraft {
					buf := editor.NewBuffer(s.editDraft)
					buf.SetLanguage(mobileSkillMarkdownLanguage())
					s.editEditor = &editor.State{
						Buffer:          buf,
						SoftWrap:        true,
						LineNumbers:     editor.LineNumbersOn,
						GutterDigits:    2,
						NoScrollPastEnd: true,
						NoIndentGuides:  true,
						NoFolding:       true,
						Label:           "SKILL.md 剧本源码",
					}
					s.editEditorSeed = s.editDraft
				}
				s.editEditor.Font = ui.Font{Family: a.codeFont(), Size: captionTextSize}
				s.editEditor.LineHeight = 1.55
				s.editEditor.Theme = editor.DefaultTheme(c.Theme())
				s.editEditor.Theme.Background = p.panel
				if endLine := mobileSkillFrontmatterEndLine(s.editEditor.Buffer.String()); endLine >= 0 {
					s.editEditor.LineBackgrounds = []editor.LineBackground{{First: 0, Last: endLine, Color: p.inset}}
				} else {
					s.editEditor.LineBackgrounds = nil
				}
				ui.Column(c.Key("team-editor-panel")).FillWidth().Transition(mobilePanelTransition).Margin(8, 0, 12, 0).Children(func() {
					ui.Column(c.Key("team-md-box")).FillWidth().Height(320).Radius(cardRadius).Border(1, p.line).Background(p.panel).Clip().Children(func() {
						editor.View(c.Key("team-md"), s.editEditor).FillWidth().Grow(1).MinHeight(0)
					})
					if s.editErr != "" {
						ui.Column(c.Key("team-edit-err")).Transition(mobilePanelTransition).Children(func() {
							label(c, s.editErr, captionTextSize, p.danger).Padding(6, 0)
						})
					}
				})
			} else {
				ui.Column(c.Key("team-preview-panel")).FillWidth().Transition(mobilePanelTransition).Children(func() {
					ui.Row(c.Key("document-actions")).Justify(ui.End).Children(func() {
						mobileCopyButton(c, "复制 Skill 说明", s.document.Text)
					})
					markdown.View(c.Key(s.detail), s.document.Text, &markdown.Options{WrapCode: true, ShareSelection: true,
						Theme: &markdown.Theme{FontSize: bodyTextSize * c.Preferences().TextScale, CodeFont: a.codeFont()},
					}).FillWidth().Selectable().Margin(0, 0, 24)
				})
			}
		}
	})
	if s.document.ID == s.detail && s.document.Text != "" && s.editingTeam && entry.Team && entry.Editable && (a.controller != nil || a.preview) {
		ui.Column(c.Key("team-edit-footer")).FillWidth().Shrink(0).Padding(10, 0).Gap(8).
			BorderWidth(1, 0, 0, 0).BorderColor(p.line).Transition(mobilePanelTransition).Children(func() {
			primaryAction(c.Key("save-team"), "保存剧本", func() {
				full := s.editDraft
				if s.editEditor != nil {
					full = s.editEditor.Buffer.String()
					s.editDraft, s.editEditorSeed = full, full
				}
				if a.controller == nil {
					s.editingTeam = false
					s.document.Text = full
					w.Invalidate()
					return
				}
				s.editBusy, s.editErr = true, ""
				in := domain.TeamSkillSaveInput{Name: entry.Name, Scope: entry.Scope, WorkspaceID: s.workspace, Content: full}
				a.controller.Do(a.model.SaveTeamSkillJob(a.model.ActiveConnection, in, func(_ domain.ManagedSkill, err error) {
					s.editBusy = false
					if err != nil {
						s.editErr = err.Error()
						w.Invalidate()
						return
					}
					s.editingTeam = false
					s.editEditor, s.editEditorSeed = nil, ""
					s.document.Text = full
					s.load(a, w, agent)
				}))
			}).FillWidth().Disabled(s.editBusy || !a.model.Connected)
			if entry.BuiltIn {
				secondaryAction(c.Key("reset-team"), "恢复默认", func() {
					if a.controller == nil {
						s.editingTeam = false
						w.Invalidate()
						return
					}
					s.editBusy, s.editErr = true, ""
					in := domain.TeamSkillSaveInput{Name: entry.Name, Scope: entry.Scope, WorkspaceID: s.workspace, ResetDefault: true}
					a.controller.Do(a.model.SaveTeamSkillJob(a.model.ActiveConnection, in, func(_ domain.ManagedSkill, err error) {
						s.editBusy = false
						if err != nil {
							s.editErr = err.Error()
							w.Invalidate()
							return
						}
						s.editingTeam = false
						s.load(a, w, agent)
					}))
				}).FillWidth().Disabled(s.editBusy || !a.model.Connected)
			}
		})
	}
}

func mobileSkillScopeOrder(scope domain.SkillScope) int {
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

func mobileSkillScopeTitle(scope domain.SkillScope) string {
	return [...]string{"项目级", "用户级", "内置", "受管理", "其他来源"}[mobileSkillScopeOrder(scope)]
}
