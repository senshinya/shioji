//go:build ios || android

package main

import (
	"encoding/json"
	"errors"
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown"

	"shioji/internal/domain"
	"shioji/internal/protocol"
)

type mobileSkillScope struct {
	device, epoch, workspace, harness, installation, directory string
	revision                                                   int64
	teamOnly                                                   bool
}

type mobileSkillRequests struct {
	list, change mobileRequest
	detail       *mobileRequest
}

type mobileManagedSkills struct {
	workspace, harness            string
	teamOnly                      bool
	scope                         mobileSkillScope
	requests                      *mobileSkillRequests
	catalog                       domain.SkillInventory
	document                      domain.SkillDocument
	detail, search                string
	searchSig                     *ui.Signal[string]
	rev                           *ui.Signal[uint64]
	standaloneDetail, editingTeam bool
	editDraft                     string
	editEditor                    *editor.State
	editEditorSeed                string

	loaded       bool
	listScroll   *ui.ScrollState
	detailScroll *ui.ScrollState
}

func (s *mobileManagedSkills) signal() *ui.Signal[uint64] {
	if s.rev == nil {
		s.rev = ui.NewSignal(uint64(0))
	}
	return s.rev
}

func (s *mobileManagedSkills) bump() {
	if s != nil && s.rev != nil {
		s.rev.Set(s.rev.Peek() + 1)
	}
}

func (s *mobileManagedSkills) searchSignal() *ui.Signal[string] {
	if s.searchSig == nil {
		s.searchSig = ui.NewSignal(s.search)
	} else if s.searchSig.Peek() != s.search {
		s.searchSig.Set(s.search)
	}
	return s.searchSig
}

func (s *mobileManagedSkills) listScrollState() *ui.ScrollState {
	if s.listScroll == nil {
		s.listScroll = ui.NewScrollState()
	}
	return s.listScroll
}

func (s *mobileManagedSkills) detailScrollState() *ui.ScrollState {
	if s.detailScroll == nil {
		s.detailScroll = ui.NewScrollState()
	}
	return s.detailScroll
}

func (a *mobileApp) openDeviceTeamSkills(parent *mygo.Window) {
	skills := mobileManagedSkills{teamOnly: true}
	var w *mygo.Window
	w = a.page("团队剧本", func() {
		ui.Dynamic(func() {
			_ = a.signals().devicesRev.Get()
			_ = a.signals().skillsRev.Get()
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
			if a.model.WorkerMinor >= protocol.DeviceTeamSkillsMinor {
				a.signals().sessionsRev.Get()
				mobileContent(contentMaxWidth).Style(style.Padding(0, pageInset)).Children(func() {
					ui.Show(func() bool { skills.signal().Get(); return skills.detail == "" }, func() {
						a.teamScopePicker(skills.workspace, func(id string) {
							if id != skills.workspace {
								skills.workspace = id
								a.bump(a.signals().skillsRev)
							}
						})
					})
				})
			}
			skills.view(a, w, agent, nil, false)
		})
	})
	a.pushNativePage(parent, w, nativePageOptions{})
}

func (s *mobileManagedSkills) currentScope(a *mobileApp, agent domain.HarnessInfo) mobileSkillScope {
	if s.teamOnly {
		if a.model.WorkerMinor < protocol.OrchestrationMinor {
			return mobileSkillScope{}
		}
		if a.model.WorkerMinor >= protocol.DeviceTeamSkillsMinor {
			scope := mobileSkillScope{device: a.model.Snapshot.DeviceID, epoch: a.model.ConnectionEpoch, workspace: s.workspace, teamOnly: true}
			if s.workspace != "" {
				ws := a.workspace(s.workspace)
				if ws.ID == "" || ws.Archived || ws.DeviceID != scope.device || len(ws.Folders) == 0 {
					return mobileSkillScope{}
				}
				scope.revision, scope.directory = ws.Revision, ws.Folders[0]
			}
			return scope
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
		s.bump()
		return nil
	}
	in := protocol.SkillManagementInput{WorkspaceID: s.workspace, HarnessID: agent.ID}
	if a.preview {
		req.list.err = ""
		_ = receive(a.previewSkillInventory(in))
		s.bump()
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
		req.detail.bump()
		s.bump()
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
		s.bump()
		return nil
	}
	if a.preview {
		_ = receive(previewSkillDocument(id))
		s.bump()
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
			req.change.bump()
			s.bump()
		}
		return
	}
	a.pageJob(w, &req.change, "runtime.skills.change", in, decodePage(receive))
}

func (s *mobileManagedSkills) workspaceView(a *mobileApp, w *mygo.Window) {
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
	s.view(a, w, selected, agents, false)
}

func (s *mobileManagedSkills) view(a *mobileApp, w *mygo.Window, agent domain.HarnessInfo, agents []domain.HarnessInfo, unsaved bool) {
	scope := s.currentScope(a, agent)
	if scope != s.scope || s.requests == nil {
		previous := s.scope
		previous.epoch = scope.epoch
		if s.requests != nil && previous != scope {
			s.catalog, s.document = domain.SkillInventory{}, domain.SkillDocument{}
			s.detail = ""
			s.editingTeam, s.editEditor = false, nil
			s.listScroll, s.detailScroll = ui.NewScrollState(), ui.NewScrollState()
		}
		s.scope, s.requests, s.loaded = scope, &mobileSkillRequests{detail: &mobileRequest{}}, false
	}
	mobileContent(contentMaxWidth).Style(style.Grow(1), style.Basis(0), style.MinHeight(0), style.Padding(0, pageInset)).Children(func() {
		switch {
		case unsaved:
			mobileMessage("保存 Agent 配置后查看 Skills")
		case !a.model.Connected && len(s.catalog.Entries) == 0:
			mobileMessage("连接执行设备后查看 Skills")
		case a.model.Connected && a.model.WorkerMinor < 25:
			mobileMessage("更新设备执行服务后才能管理 Skills")
		case !s.teamOnly && scope.harness == "":
			message := "此 Agent 不支持 Skills 管理"
			if s.workspace != "" {
				message = "此工作区没有可检查的 Skills 来源"
			}
			mobileMessage(message)
		case s.teamOnly && !scope.teamOnly:
			mobileMessage("更新设备执行服务后可管理 Team Skills")
		default:
			if !s.loaded && s.requests.list.err == "" && s.requests.change.err == "" {
				s.load(a, w, agent)
			}
			mobileSettingsPanel(func() (string, int) {
				_ = s.signal().Get()
				if s.detail != "" {
					return "detail", 1
				}
				return "list", 0
			}, func(page string) {
				if page == "detail" {
					ui.Dynamic(func() {
						_ = s.signal().Get()
						_ = a.signals().skillsRev.Get()
						if s.requests != nil {
							_ = s.requests.list.signal().Get()
							_ = s.requests.change.signal().Get()
							if s.requests.detail != nil {
								_ = s.requests.detail.signal().Get()
							}
						}
						s.showDetail(a, w, agent)
					})
				} else {
					s.list(a, w, agent, agents)
				}
			}).Key("skills-panel")
		}
	})
}

func (s *mobileManagedSkills) refreshButton(a *mobileApp, w *mygo.Window, agent domain.HarnessInfo) {
	action("刷新", func() { s.load(a, w, agent) }).Label("刷新 Skills").KeepFocus().Style(style.Padding(0, 4, 0, 4)).
		Disabled(!a.model.Connected || s.requests.list.busy || s.requests.change.busy)
}

func (s *mobileManagedSkills) notice(a *mobileApp) {
	req := s.requests
	message := ""
	warning := false
	recovery, recovering := a.inlineConnectionRecovery()
	switch {
	case recovering:
		message = recovery
	case !a.presentationConnected():
		message = "设备未连接，显示上次结果"
	case req.change.busy && !req.change.confirming:
		message = "正在保存…"
	case req.list.busy:
		message = "正在读取 Skills…"
	case req.change.err != "":
		message, warning = "操作未完成："+friendlyMobileError(req.change.err), true
	case req.list.err != "":
		message, warning = "无法读取 Skills："+friendlyMobileError(req.list.err), true
	case s.detail != "" && req.detail.busy:
		message = "正在读取 Skill 内容…"
	case s.detail != "" && req.detail.err != "":
		message, warning = friendlyMobileError(req.detail.err), true
	}
	if message != "" {
		ui.Column().Key("skill-notice").Style(mobilePanelStyle).Children(func() {
			if warning {
				label(message, captionTextSize, mobilePalette.warning).Role(ui.RoleStatus).Style(style.Padding(6, 0))
			} else {
				mobileMessage(message)
			}
		})
	}
}

func (s *mobileManagedSkills) list(a *mobileApp, w *mygo.Window, agent domain.HarnessInfo, agents []domain.HarnessInfo) {
	searchSig := s.searchSignal()
	ui.Watch(searchSig.Get, func(next, _ string) { s.search = next })
	ui.Row().Style(style.Align(style.Center), style.Gap(6), style.Margin(0, 0, 8, 0)).Children(func() {
		mobileSearchField(ui.Row().Key("search").Style(style.Grow(1), style.MinWidth(0)), searchSig, "搜索 Skills", "搜索 Skills", func() {
			ui.Show(func() bool { return searchSig.Get() != "" }, func() {
				iconButton("清除 Skills 搜索", closeSymbol, 13, func() {
					s.search = ""
					searchSig.Set("")
				}).KeepFocus().Style(style.Margin(0, -9, 0, 0))
			})
		})
		if len(agents) > 1 {
			iconAction(agent.Name, "Skills Agent", nil, 0, pickerSymbol, 12, 13, 400, nil).
				Style(style.Padding(0, 3, 0, 3), style.MaxWidth(style.Percent(30))).Menu(func(m *ui.Menu) {
				for _, item := range agents {
					menuChoice(m, item.Name, item.ID == agent.ID, func() {
						s.harness = item.ID
						s.bump()
						a.bump(a.signals().skillsRev)
					})
				}
			})
		}
		ui.Dynamic(func() {
			_ = s.signal().Get()
			if s.requests != nil {
				_ = s.requests.list.signal().Get()
				_ = s.requests.change.signal().Get()
			}
			if s.teamOnly || s.workspace != "" {
				action("新建剧本", func() { s.newPlaybook(a, w, agent) }).Disabled(!s.loaded || !s.ready(a, w, agent) || a.model.WorkerMinor < protocol.TeamSkillCreateMinor || s.requests.change.busy)
			}
			s.refreshButton(a, w, agent)
		})
	})
	ui.Dynamic(func() {
		_ = s.signal().Get()
		if s.requests != nil {
			_ = s.requests.list.signal().Get()
			_ = s.requests.change.signal().Get()
		}
		s.notice(a)
		if (s.teamOnly || s.workspace != "") && a.model.WorkerMinor < protocol.TeamSkillCreateMinor {
			mobileMessage("更新执行服务后可新建剧本或删除项目剧本")
		}
	})
	ui.ScrollView().Key("inventory").Style(style.Grow(1), style.Basis(0), style.MinHeight(0)).TrackScroll(s.listScrollState()).Label("Skills 列表").Children(func() {
		ui.Dynamic(func() {
			_ = s.signal().Get()
			_ = a.signals().skillsRev.Get()
			if s.requests != nil {
				_ = s.requests.list.signal().Get()
				_ = s.requests.change.signal().Get()
			}
			query := strings.ToLower(strings.TrimSpace(searchSig.Get()))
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
					ui.Row().Key(group).Style(style.MinHeight(32), style.Align(style.Center), style.Gap(8)).Children(func() {
						oneLine(title, 12, mobilePalette.secondary).Style(style.FontWeight(600), style.NoShrink(true))
						if entry.Directory != "" {
							oneLine(entry.Directory, 11, mobilePalette.secondary).Style(style.Grow(1), style.MinWidth(0), style.TextAlign(style.End))
						}
					})
				}
				count++
				rowEntry := entry
				rowDivider(ui.Row().Key(entry.ID).Style(style.MinHeight(max(contentRowHeight, mobileTapSize())), style.Align(style.Center), style.Gap(6)), mobilePalette.line).Children(func() {
					state := "已停用"
					if rowEntry.Enabled {
						state = "已启用"
					}
					mobileButton("查看 Skill："+rowEntry.Name, func() {
						s.detail, s.document, s.detailScroll = rowEntry.ID, domain.SkillDocument{}, ui.NewScrollState()
						s.editingTeam = false
						s.requests.detail = &mobileRequest{}
						s.read(a, w, agent)
						s.bump()
					}).Value(state).Style(style.MinHeight(max(contentRowHeight, mobileTapSize())), style.Grow(1), style.MinWidth(0), style.Align(style.Center), style.Gap(6)).KeepFocus().Children(func() {
						ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).PassThrough(true).Children(func() {
							ui.Row().Style(style.Gap(6), style.Align(style.Center)).PassThrough(true).Children(func() {
								oneLine(rowEntry.Name, bodyTextSize, mobilePalette.ink).Style(style.Shrink(1), style.MinWidth(0)).PassThrough(true)
								if rowEntry.Team {
									ui.Text("团队").Style(style.FontSize(11), style.TextColor(mobilePalette.ink), style.Padding(1, 5), style.Radius(4), style.Background(mobilePalette.inset), style.NoShrink(true)).PassThrough(true)
								}
							})
							oneLine(rowEntry.Description, 12, mobilePalette.secondary).PassThrough(true)
						})
						if !s.writable(rowEntry) {
							oneLine(state, 12, mobilePalette.secondary).Style(style.NoShrink(true)).PassThrough(true)
						}
						ui.Icon(rightSymbol).Style(style.Width(13), style.Height(13), style.TextColor(mobilePalette.secondary)).PassThrough(true)
					})
					if s.writable(rowEntry) {
						s.toggle(a, w, agent, rowEntry)
					}
				})
			}
			if count == 0 && s.loaded {
				message := "未发现 Skills"
				if query != "" {
					message = "没有匹配的 Skills"
				}
				mobileMessage(message)
			}
			for _, warning := range s.catalog.Warnings {
				mobileMessage(warning)
			}
		})
	})
}

func (s *mobileManagedSkills) toggle(a *mobileApp, w *mygo.Window, agent domain.HarnessInfo, entry domain.ManagedSkill) {
	enabledSig := ui.NewSignal(entry.Enabled)
	mobileSwitch("启停 Skill："+entry.Name, enabledSig, func() { s.change(a, w, agent, entry, enabledSig.Peek()) }).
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

func (s *mobileManagedSkills) showDetail(a *mobileApp, w *mygo.Window, agent domain.HarnessInfo) {
	c := ui.Current()
	p := palette()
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
		rowDivider(ui.Row().Style(style.MinHeight(mobileTapSize()), style.Gap(4), style.Align(style.Center)), mobilePalette.line).Children(func() {
			iconButton("返回 Skills 列表", backSymbol, 18, func() {
				s.detail = ""
				s.editingTeam = false
				s.editEditor, s.editEditorSeed = nil, ""
				s.requests.detail = &mobileRequest{}
				s.bump()
			})
			oneLine(title, 16, mobilePalette.ink).Style(style.FontWeight(550), style.Grow(1), style.MinWidth(0))
			if s.editablePlaybook(entry) && s.document.ID == s.detail && (a.controller != nil || a.preview) {
				btnLabel := "编辑"
				if s.editingTeam {
					btnLabel = "取消"
				}
				action(btnLabel, func() {
					if !s.editingTeam {
						s.editingTeam = true
						s.editDraft = s.document.Text
						s.editEditor, s.editEditorSeed = nil, ""
					} else {
						s.editingTeam = false
						s.editEditor, s.editEditorSeed = nil, ""
					}
					s.bump()
				}).Style(style.Padding(0, 3, 0, 3)).Disabled(!a.model.Connected || s.requests.change.busy)
			}
			if s.workspace != "" && entry.ID != "" && entry.Scope != domain.SkillProject && !s.editingTeam && !s.teamOnly {
				action("设备管理", func() {
					a.openAgentSettingsAt(w, agent, "Skills", entry.ID, func() { s.load(a, w, agent) })
				}).Label("管理设备 Skills").Style(style.Padding(0, 3, 0, 3)).Disabled(!a.model.Connected || s.requests.change.busy)
			} else if s.writable(entry) {
				s.toggle(a, w, agent, entry)
			}
			s.refreshButton(a, w, agent)
		})
	}
	s.notice(a)
	ui.ScrollView().Key("document").Style(style.Grow(1), style.Basis(0), style.MinHeight(0)).TrackScroll(s.detailScrollState()).Label("Skill 说明").Children(func() {
		if entry.ID != "" {
			mobileMetadataField("来源", mobileSkillScopeTitle(entry.Scope), "")
			mobileMetadataField("文件", entry.Path, "复制 Skill 路径")
			if entry.ReadOnlyReason != "" && (s.workspace == "" || entry.Scope == domain.SkillProject) {
				mobileMessage(entry.ReadOnlyReason)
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
				s.editEditor.Font = editor.Font{Family: a.codeFont(), Size: captionTextSize}
				s.editEditor.LineHeight = 1.55
				s.editEditor.Theme = editor.DefaultTheme(ui.Untrack(c.Theme))
				s.editEditor.Theme.Background = p.panel
				if endLine := mobileSkillFrontmatterEndLine(s.editEditor.Buffer.String()); endLine >= 0 {
					s.editEditor.LineBackgrounds = []editor.LineBackground{{First: 0, Last: endLine, Color: p.inset}}
				} else {
					s.editEditor.LineBackgrounds = nil
				}
				ui.Column().Key("team-editor-panel").Style(style.Width(style.Fill), style.Margin(8, 0, 12, 0), mobilePanelStyle).Children(func() {
					ui.Column().Key("team-md-box").Style(style.Width(style.Fill), style.Height(320), style.Radius(cardRadius), style.BorderWidth(1), style.BorderColor(mobilePalette.line), style.Background(mobilePalette.panel), style.Overflow(style.Clip)).Children(func() {
						editor.View(s.editEditor).Key("team-md").Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0))
					})

				})
			} else {
				ui.Column().Key("team-preview-panel").Style(style.Width(style.Fill), mobilePanelStyle).Children(func() {
					ui.Row().Key("document-actions").Style(style.Justify(style.End)).Children(func() {
						mobileCopyButton("复制 Skill 说明", s.document.Text)
					})
					markdown.View(s.document.Text, &markdown.Options{WrapCode: true, ShareSelection: true,
						Theme: mobileMarkdownTheme(markdown.Theme{FontSize: bodyTextSize * ui.Untrack(c.Preferences).TextScale, CodeFont: a.codeFont()}),
					}).Key(s.detail).Selectable().Style(style.Width(style.Fill), style.Margin(0, 0, 24, 0))
				})
			}
		}
	})
	if s.document.ID == s.detail && s.document.Text != "" && s.editingTeam && s.editablePlaybook(entry) && (a.controller != nil || a.preview) {
		busy := s.requests.change.busy || !a.model.Connected || s.requests.list.busy
		mobilePageFooter(func() {
			save := func(reset bool) {
				full := s.editDraft
				if s.editEditor != nil {
					full = s.editEditor.Buffer.String()
					s.editDraft, s.editEditorSeed = full, full
				}
				if a.preview {
					s.editingTeam = false
					s.document.Text = full
					s.bump()
					return
				}
				if !s.ready(a, w, agent) {
					return
				}
				in := domain.TeamSkillSaveInput{Name: entry.Name, Scope: entry.Scope, WorkspaceID: s.workspace, Content: full, ResetDefault: reset}
				if a.model.WorkerMinor >= protocol.TeamSkillCreateMinor {
					in.ExpectedPath = entry.Path
				}
				req := s.requests
				a.pageJob(w, &req.change, "orchestration.team_skills.save", in, decodePage(func(next domain.ManagedSkill) error {
					if req != s.requests || s.detail != entry.ID || !s.ready(a, w, agent) || next.ID != entry.ID || next.Path != entry.Path {
						return errors.New("剧本来源已变化，请重新读取")
					}
					s.editingTeam = false
					s.editEditor, s.editEditorSeed = nil, ""
					s.document = domain.SkillDocument{}
					s.load(a, w, agent)
					s.bump()
					return nil
				}))
			}
			ui.Row().Style(style.Width(style.Fill), style.Gap(10), style.Justify(style.End)).Children(func() {
				if entry.BuiltIn {
					secondaryAction("恢复默认", func() { save(true) }).Disabled(busy)
				} else {
					secondaryAction("删除剧本", func() {
						req := s.requests
						a.confirmDeviceAction(w, &req.change, "删除剧本？", entry.Path+"\n将删除此剧本所在目录及其中的文件，无法撤销。", "删除", true, func() {
							if s.requests != req || s.detail != entry.ID || !s.ready(a, w, agent) {
								req.change.err = "剧本来源已变化，请重新读取"
								return
							}
							in := domain.TeamSkillDeleteInput{Name: entry.Name, Scope: entry.Scope, WorkspaceID: s.workspace}
							if a.model.WorkerMinor >= protocol.TeamSkillCreateMinor {
								in.ExpectedPath = entry.Path
							}
							a.pageJob(w, &req.change, "orchestration.team_skills.delete", in, func(json.RawMessage) error {
								if s.requests == req && s.ready(a, w, agent) {
									s.detail, s.editingTeam, s.document = "", false, domain.SkillDocument{}
									s.editEditor = nil
									s.load(a, w, agent)
									s.bump()
								}
								return nil
							})
						})
					}).Disabled(busy || a.controller == nil || entry.Scope == domain.SkillProject && a.model.WorkerMinor < protocol.TeamSkillCreateMinor)
				}
				primaryAction("保存剧本", func() { save(false) }).Disabled(busy)
			})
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

func (s *mobileManagedSkills) editablePlaybook(entry domain.ManagedSkill) bool {
	if !entry.Team || !entry.Editable || !playbookName.MatchString(entry.Name) {
		return false
	}
	if entry.Scope == domain.SkillUser {
		return s.workspace == ""
	}
	return entry.Scope == domain.SkillProject && s.workspace != "" && s.scope.directory != "" && entry.Path == path.Join(s.scope.directory, ".shioji/team-skills", entry.Name, "SKILL.md")
}

func (a *mobileApp) teamScopePicker(id string, set func(string)) ui.Element {
	title := "设备 · " + a.deviceName()
	if id != "" {
		title = "项目 · " + a.workspace(id).Name
	}
	return profileFormChoice("适用范围", title, func(menu *ui.Menu) {
		menuChoice(menu, "设备 · "+a.deviceName(), id == "", func() { set("") })
		for _, ws := range a.model.Snapshot.Workspaces {
			if !ws.Archived && ws.DeviceID == a.model.Snapshot.DeviceID && len(ws.Folders) > 0 {
				menuChoice(menu, "项目 · "+ws.Name, id == ws.ID, func() { set(ws.ID) })
			}
		}
	})
}

var playbookName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

func (s *mobileManagedSkills) newPlaybook(a *mobileApp, parent *mygo.Window, agent domain.HarnessInfo) {
	var w *mygo.Window
	var req mobileRequest
	name, body, ws := ui.NewSignal(""), ui.NewSignal(""), ui.NewSignal(s.workspace)
	original := s.requests
	w = a.page("新建剧本", func() {
		ui.Dynamic(func() {
			req.signal().Get()
			id := ws.Get()
			project := a.workspace(id)
			mobilePageWithFooter(func() {
				if s.teamOnly {
					a.teamScopePicker(id, func(next string) { ws.Set(next) }).Disabled(req.busy)
				} else {
					mobilePageContext("项目 · " + a.workspace(id).Name)
				}
				mobileSection("剧本名称")
				mobileTextField(name, "剧本名称", "例如 release-check").Capitalize(ui.CapitalizeNone).Autocorrect(false).Disabled(req.busy)
				mobileMessage("使用小写字母、数字、连字符和下划线，以字母或数字开头，最多 64 个字符。")
				mobileGroupHeading("剧本内容 · Markdown")
				mobileTextArea(body, "剧本内容").Style(style.Width(style.Fill), style.Height(280)).Disabled(req.busy)
				req.status()
			}, func() {
				primaryAction("创建剧本", func() {
					in := domain.TeamSkillSaveInput{Name: strings.TrimSpace(name.Peek()), WorkspaceID: id, Content: body.Peek(), Scope: domain.SkillUser, CreateOnly: true}
					if !playbookName.MatchString(in.Name) {
						req.err = "请检查剧本名称"
						req.bump()
						return
					}
					if len(in.Content) > 64<<10 || strings.TrimSpace(in.Content) == "" {
						req.err = "请输入不超过 64 KiB 的剧本内容"
						req.bump()
						return
					}
					if s.requests != original || !s.ready(a, parent, agent) || a.model.WorkerMinor < protocol.TeamSkillCreateMinor {
						req.err = "连接已变化，请重新打开"
						req.bump()
						return
					}
					if id != "" {
						if len(project.Folders) == 0 || project.Archived || project.Revision != a.workspace(id).Revision {
							req.err = "工作区不可用"
							req.bump()
							return
						}
						in.Scope = domain.SkillProject
						in.ExpectedPath = path.Join(project.Folders[0], ".shioji/team-skills", in.Name, "SKILL.md")
					}
					a.pageJob(w, &req, "orchestration.team_skills.save", in, decodePage(func(created domain.ManagedSkill) error {
						if !created.Team || created.Name != in.Name || created.Scope != in.Scope || s.requests != original || !s.ready(a, parent, agent) {
							return errors.New("请刷新核对新建剧本")
						}
						s.search = ""
						s.searchSignal().Set("")
						if id != s.workspace {
							s.workspace = id
							a.bump(a.signals().skillsRev)
						} else {
							s.load(a, parent, agent)
							s.bump()
						}
						w.Pop()
						return nil
					}))
				}).Style(style.Width(style.Fill)).Disabled(req.busy)
			})
		})
	})
	a.pushNative(parent, w)
}
