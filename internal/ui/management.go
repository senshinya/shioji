package ui

import (
	"encoding/json"
	"github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"path"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
	"strings"
	"time"
)

type workspaceEditor struct {
	Tab, Harness            string
	GeneralScroll           *n.ScrollState
	Workspace               domain.Workspace
	HookSession             domain.Session
	Main, Connection, Error string
	Busy                    bool
	Worktree                *workspaceWorktreeState
}

func (e *workspaceEditor) generalScroll() *n.ScrollState {
	if e.GeneralScroll == nil {
		e.GeneralScroll = n.NewScrollState()
	}
	return e.GeneralScroll
}

type sessionRename struct {
	Session                  domain.Session
	Title, Connection, Error string
	Open, Busy               bool
	NaturalHeight            float32
	attempt                  uint64
}
type titleRegenState struct {
	connection      string
	workspace       string
	baseRevision    int64
	started         time.Time
	observedRunning bool
	submitted       bool
}

var moreActionsIcon = dotIcon("M4 10h.1M10 10h.1M16 10h.1")

type navVisibility struct {
	From, To float32
	Started  time.Time
}

func (s *navVisibility) value(now time.Time) float32 {
	p := min(1, float32(now.Sub(s.Started))/float32(navigationMoveDuration))
	// Keep the departing title readable while its row starts closing.
	if s.To < s.From {
		return s.From + (s.To-s.From)*n.EaseInOut(p)
	}
	return s.From + (s.To-s.From)*n.EaseOut(p)
}

func (s *navVisibility) retarget(now time.Time, target float32) float32 {
	value := s.value(now)
	if target != s.To {
		s.From, s.To, s.Started = value, target, now
	}
	return value
}

func (v *View) navigationPresence(key string, visible bool) float32 {
	c := n.Current()
	if v.navVisibility == nil {
		v.navVisibility = map[string]*navVisibility{}
	}
	target := float32(0)
	if visible {
		target = 1
	}
	state := v.navVisibility[key]
	if state == nil {
		state = &navVisibility{From: target, To: target, Started: c.Now()}
		// A first catalog is already in place. Subsequent insertions can
		// arrive before their submission receipt or from another client.
		if visible && v.navigationGeometry.hasSessions && strings.HasPrefix(key, "session:") {
			state.From = 0
		}
		v.navVisibility[key] = state
	}
	if c.Preferences().ReduceMotion {
		state.From, state.To = target, target
		return target
	}
	value := state.retarget(c.Now(), target)
	if value != target && v.navigationGeometry.startMotion != nil {
		v.navigationGeometry.startMotion()
	}
	return value
}

func (v *View) toolbarWorkspace(t *n.Theme) {
	trigger := control().Key("toolbar-workspace").Style(style.Height(26), style.Padding(0, 4, 0, 4), style.Radius(5)).Label("工作区目录").Children(func() {
		n.Text(func() string {
			_ = v.signals().sidebarRev.Get()
			_ = v.signals().route.Get()
			return v.workspaceName()
		}).Style(style.SingleLine(true), style.MaxWidth(150), style.FontSize(12), style.TextColor(style.Palette.TextMuted))
	})
	openSig := v.menuOpenSignal("workspace-directories")
	trackPopupOpen(openSig)
	n.Watch(openSig.Get, func(on, was bool) {
		if was && !on && trigger.Valid() {
			trigger.Focus()
		}
	})
	trigger.OnClick(func() {
		openSig.Set(!openSig.Peek())
	})
	n.PopoverBase(trigger, openSig, func(panel n.Element) {
		panel.Key("workspace-directories-popover").Style(workspacePopupStyle())
		compactMenuSurface(panel, t).Style(style.Width(280)).Children(func() {
			n.DynamicOn(func() any {
				return [3]any{v.signals().sidebarRev.Get(), v.signals().devicesRev.Get(), v.signals().route.Get()}
			}, func(_ any) {
				var workspace domain.Workspace
				for _, w := range v.Model.Snapshot.Workspaces {
					if w.ID == v.Model.WorkspaceID {
						workspace = w
						break
					}
				}
				n.ScrollView().Style(style.Width(style.Fill), style.MaxHeight(320)).Children(func() {
					n.Column().Style(style.Width(style.Fill), style.Gap(0)).Children(func() {
						const iconGap = 7
						font := n.Font{Family: t.Font, Size: compactMenuFontSize, Weight: 400}
						for i, folder := range workspace.Folders {
							n.Row().Key(folder).Style(style.Width(style.Fill), style.Height(compactMenuRowHeight), style.Padding(0, compactMenuRowInset, 0, compactMenuRowInset), style.Gap(iconGap), style.Align(style.Baseline)).Tooltip(folder).Children(func() {
								inlineSymbol(workspaceIcon, folder, font, compactMenuIconSize, style.Palette.TextMuted)
								n.Text(path.Base(folder)).Style(style.SingleLine(true), style.FontSize(compactMenuFontSize), style.FixedLineHeight(20), style.Grow(1))
								if i == 0 {
									n.Text("主目录").Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted))
								}
							})
						}
						if len(workspace.Folders) > 0 {
							n.Column().Style(style.Height(1), style.Width(style.Fill), style.Background(style.Palette.Border), style.Margin(3, 0, 3, 0))
						}
						action := func(key, label string, icon *n.SVG, disabled bool, onClick func()) {
							control(compactMenuRowRadius).Key(key).Style(style.Width(style.Fill), style.Height(compactMenuRowHeight), style.Padding(0, compactMenuRowInset, 0, compactMenuRowInset), style.Radius(compactMenuRowRadius), style.Justify(style.Start)).Label(label).Disabled(disabled).Children(func() {
								inlineIconText(icon, label, font, compactMenuIconSize, iconGap, style.Palette.Text)
							}).OnClick(onClick)
						}
						action("ws-settings", "工作区设置", settingsIcon, workspace.ID == "", func() {
							v.editWorkspace(workspace)
							openSig.Set(false)
						})
						if v.Model.SessionID != "" && v.Model.ArchivedContext() != "" {
							for _, s := range v.Model.Snapshot.Sessions {
								s := s
								if s.ID == v.Model.SessionID && v.canInspectSessionHooks(s) {
									action("ws-hooks", "会话 Hooks", settingsIcon, false, func() {
										v.openSessionHooks(s)
										openSig.Set(false)
									})
								}
							}
						}
						key := v.Model.WorkspaceConnection(workspace.ID)
						action("ws-import", "导入会话…", conversationImportIcon, workspace.ID == "" || workspace.Archived || !v.canImportConversations(key), func() {
							v.openConversationImport(key, workspace, false)
							openSig.Set(false)
						})
					})
				})
			})
		})
	})
}

func (v *View) canManage(key string) bool {
	if v.Controller == nil {
		return false
	}
	if len(v.Model.DeviceStates) == 0 {
		return v.Model.Connected && v.Model.WorkerMinor >= 5
	}
	state := v.Model.DeviceStates[key]
	return state != nil && state.Connected && state.WorkerMinor >= 5
}
func (v *View) workspaceMenu(menu *n.Menu, w domain.Workspace) {
	key := v.Model.WorkspaceConnection(w.ID)
	ready := v.canManage(key)
	menu.Item("新建会话").Disabled(w.Archived).OnClick(func() {
		v.Model.WorkspaceID = w.ID
		v.home()
		v.Sync()
	})
	menu.Item("打开终端").Disabled(!v.canOpenWorkspaceTerminal(w)).OnClick(func() {
		v.openWorkspaceTerminal(w)
	})
	menu.Submenu("在外部应用中打开", func(sub *n.Menu) {
		v.populateOpenInMenu(sub, w, "", 0, 0)
	})
	menu.Item("工作区设置").OnClick(func() {
		v.editWorkspace(w)
	})
	menu.Item("导入会话…").Disabled(w.Archived || !v.canImportConversations(key)).OnClick(func() {
		v.openConversationImport(key, w, false)
	})
	menu.Separator()
	label := "归档工作区"
	if w.Archived {
		label = "恢复工作区"
	}
	menu.Item(label).Disabled(!ready || v.pendingArchiveChange(w.ID, "") != nil).OnClick(func() {
		v.archiveWorkspace(w, !w.Archived)
	})
	if !ready {
		menu.Separator()
		menu.Item("需要连接并更新执行服务").Disabled(true)
	}
}
func (v *View) sessionMenu(menu *n.Menu, s domain.Session, ref app.SessionLocation) {
	v.navigationMenu(menu, s, ref)
	v.pluginCommands(menu, s)
	m := v.persistenceModel()
	caps := m.SessionReadiness(s).Capabilities
	menu.Item("分叉会话").Disabled(!v.historyReady(s) || !m.Details[s.ID].CanForkSession(caps) || v.historyBusy[s.ID]).OnClick(func() {
		v.forkSession(s, "")
	})
	menu.Item("旁路追问 (/btw)").Disabled(s.Archived || s.ID != v.Model.SessionID).OnClick(func() {
		v.openSideChatDrawer("")
	})
	menu.Item("迁移到其他工作区…").Disabled(!v.canMigrateSession(s)).OnClick(func() {
		v.openSessionMigrationDialog(s)
	})
	v.sessionReloadMenu(menu, s)
	if s.ForkedFrom != "" {
		menu.Item("查看来源会话").OnClick(func() {
			for _, origin := range v.Model.Snapshot.Sessions {
				if origin.ID == s.ForkedFrom {
					v.navigateSession(origin.ID, origin.WorkspaceID)
					v.Sync()
					break
				}
			}
		})
	}
	menu.Separator()
	key := v.Model.WorkspaceConnection(s.WorkspaceID)
	ready := v.canManage(key)

	if v.canInspectSessionHooks(s) {
		menu.Item("会话 Hooks").OnClick(func() {
			v.openSessionHooks(s)
		})
	}
	menu.Item("重命名").Disabled(!ready).OnClick(func() {
		v.rename = &sessionRename{Session: s, Title: s.Title, Connection: key, Open: true}
		v.bump(v.signals().overlayRev)
		v.Sync()
	})
	titleGenerating := v.sessionTitleGenerating(s)
	canRegen := ready && !s.Archived && !titleGenerating && v.deviceState(key).WorkerMinor >= protocol.TitleRegenerateMinor
	regenLabel := "重新生成标题"
	if titleGenerating {
		regenLabel = "正在重新生成标题…"
	}
	menu.Item(regenLabel).Disabled(!canRegen).OnClick(func() {
		v.regenerateSessionTitle(s)
	})
	if s.TitleOverride && s.SourceTitle != "" {
		menu.Item("使用来源名称").Disabled(!ready).OnClick(func() {
			v.sessionChange("session.reset-title", s, "")
		})
	}
	menu.Item("在右侧查看").Disabled(s.ID == v.splitRoot().Model.SessionID).OnClick(func() {
		v.openParallel(s.ID)
	})
	if s.ID == v.splitRoot().Model.SecondarySessionID {
		menu.Item("关闭并排会话").OnClick(func() {
			v.closeParallel()
		})
	}
	muteLabel := "静音此会话通知"
	muted := m.SessionMuted(s.ID)
	if muted {
		muteLabel = "取消静音通知"
	}
	menu.Item(muteLabel).OnClick(func() {
		m.SetSessionMuted(s.ID, !muted)
		v.bump(v.signals().sidebarRev)
		v.Sync()
	})
	menu.Separator()
	label := "归档会话"
	if s.Archived {
		label = "恢复会话"
	}
	menu.Item(label).Disabled(!ready || v.pendingArchiveChange(s.WorkspaceID, s.ID) != nil).OnClick(func() {
		v.sessionChange("session.archive", s, "")
	})
	if !ready {
		menu.Separator()
		menu.Item("需要连接并更新执行服务").Disabled(true)
	}
}
func (v *View) editWorkspace(w domain.Workspace) {
	v.splitRoot().closeSchedulePage()
	if a := v.splitRoot().archive; a != nil {
		a.open = false
		a.viewing = ""
	}
	v.skillReturn = nil
	w.Folders = append([]string(nil), w.Folders...)
	if w.Worktree != nil {
		cp := *w.Worktree
		cp.PrewarmPaths = append([]string(nil), cp.PrewarmPaths...)
		w.Worktree = &cp
	}
	main := ""
	if len(w.Folders) > 0 {
		main = w.Folders[0]
	}
	v.workspaceEditor = &workspaceEditor{Workspace: w, Main: main, Connection: v.Model.WorkspaceConnection(w.ID)}
	v.devices = false
	v.bump(v.signals().workspaceEditorRev, v.signals().devicesRev)
	v.Sync()
}
func (v *View) archiveWorkspace(w domain.Workspace, archived bool) {
	v.changeArchive(w.ID, "", archived, w.Revision)
}
func (v *View) sessionTitleGenerating(s domain.Session) bool {
	if s.ID == "" {
		return false
	}
	if s.TitleGenerating {
		return true
	}
	root := v.splitRoot()
	if root.titleRegen == nil {
		return false
	}
	_, ok := root.titleRegen[s.ID]
	return ok
}

func (v *View) sessionTitleRegenStarted(sessionID string) time.Time {
	root := v.splitRoot()
	if st := root.titleRegen[sessionID]; st != nil && !st.started.IsZero() {
		return st.started
	}
	return migrationNow()
}

func (v *View) regenerateSessionTitle(s domain.Session) {
	root := v.splitRoot()
	if root.titleRegen == nil {
		root.titleRegen = map[string]*titleRegenState{}
	}
	conn := v.Model.WorkspaceConnection(s.WorkspaceID)
	st := &titleRegenState{
		connection:   conn,
		workspace:    s.WorkspaceID,
		baseRevision: s.TitleRevision,
		started:      migrationNow(),
	}
	root.titleRegen[s.ID] = st
	v.bump(v.signals().sidebarRev, v.signals().headerRev)
	v.Sync()
	if !v.do(app.Job{
		ConnectionID: conn,
		Method:       "session.regenerate-title",
		Input:        protocol.SessionChangeInput{SessionID: s.ID, Revision: s.Revision, TitleRevision: s.TitleRevision},
		Apply: func(m *app.Model, raw json.RawMessage, err error) {
			cur := root.titleRegen[s.ID]
			if cur != st {
				return
			}
			if err != nil {
				delete(root.titleRegen, s.ID)
				root.reportFeedback(app.Feedback{
					ID:           "title-regen:" + s.ID,
					ConnectionID: conn,
					WorkspaceID:  s.WorkspaceID,
					SessionID:    s.ID,
					Kind:         app.FeedbackFailure,
					AutoDismiss:  true,
					Title:        "重新生成标题失败",
					Body:         err.Error(),
				})
				v.bump(v.signals().sidebarRev, v.signals().headerRev)
				v.Sync()
				return
			}
			st.submitted = true
			var updated domain.Session
			if len(raw) > 0 && json.Unmarshal(raw, &updated) == nil && updated.ID == s.ID {
				st.baseRevision = updated.TitleRevision
			}
			v.bump(v.signals().sidebarRev, v.signals().headerRev)
			v.Sync()
		},
	}) {
		delete(root.titleRegen, s.ID)
		v.bump(v.signals().sidebarRev, v.signals().headerRev)
		v.Sync()
	}
}

func (v *View) syncTitleRegenFeedback() {
	root := v.splitRoot()
	if len(root.titleRegen) == 0 {
		return
	}
	now := migrationNow()
	sessions := make(map[string]domain.Session, len(v.Model.Snapshot.Sessions))
	for _, s := range v.Model.Snapshot.Sessions {
		sessions[s.ID] = s
	}
	for id, st := range root.titleRegen {
		s, ok := sessions[id]
		if !ok || s.Archived {
			delete(root.titleRegen, id)
			continue
		}
		if s.TitleGenerating {
			st.observedRunning = true
			continue
		}
		if st.submitted && (st.observedRunning || s.TitleRevision > st.baseRevision) {
			delete(root.titleRegen, id)
			if s.TitleError != "" {
				root.reportFeedback(app.Feedback{
					ID:           "title-regen:" + id,
					ConnectionID: st.connection,
					WorkspaceID:  st.workspace,
					SessionID:    id,
					Kind:         app.FeedbackFailure,
					AutoDismiss:  true,
					Title:        "重新生成标题失败",
					Body:         s.TitleError,
				})
			}
			continue
		}
		if st.submitted && !st.started.IsZero() && now.Sub(st.started) >= 75*time.Second {
			delete(root.titleRegen, id)
			root.reportFeedback(app.Feedback{
				ID:           "title-regen:" + id,
				ConnectionID: st.connection,
				WorkspaceID:  st.workspace,
				SessionID:    id,
				Kind:         app.FeedbackFailure,
				AutoDismiss:  true,
				Title:        "重新生成标题超时",
				Body:         "未收到新的标题结果，请稍后重试",
			})
		}
	}
}

func (v *View) sessionChange(method string, s domain.Session, title string) {
	if method == "session.archive" {
		v.changeArchive(s.WorkspaceID, s.ID, !s.Archived, s.Revision)
		return
	}
	v.do(app.Job{ConnectionID: v.Model.WorkspaceConnection(s.WorkspaceID), Method: method, Input: protocol.SessionChangeInput{SessionID: s.ID, Revision: s.Revision, TitleRevision: s.TitleRevision, Title: title, Archived: !s.Archived}, Apply: func(m *app.Model, _ json.RawMessage, err error) {
		if err != nil {
			m.Error = err.Error()
		}
	}})
}
func (v *View) managementDialogs(t *n.Theme) {
	n.DynamicOn(func() *sessionRename {
		_ = v.signals().overlayRev.Get()
		return v.rename
	}, func(r *sessionRename) {
		if r == nil {
			return
		}
		openSig := v.boolSignal("session-rename-open:"+r.Session.ID, &r.Open)
		titleSig := v.stringSignal("session-rename-title:"+r.Session.ID, &r.Title)
		naturalHeight := n.NewSignal(r.NaturalHeight)
		initH := float32(0)
		if r.NaturalHeight > 0 {
			initH = r.NaturalHeight + compactDialogVerticalChrome
		}
		heightAnim := n.NewAnimated(initH, motionAnimation(180*time.Millisecond))
		n.Watch(naturalHeight.Get, func(h, prev float32) {
			if h <= 0 {
				heightAnim.Jump(0)
				return
			}
			target := h + compactDialogVerticalChrome
			if prev <= 0 {
				heightAnim.Jump(target)
				return
			}
			heightAnim.Animate(target, motionAnimation(180*time.Millisecond))
		})
		n.Watch(openSig.Get, func(on, was bool) {
			if was && !on {
				r.Open = false
				v.bump(v.signals().overlayRev)
				v.Sync()
			}
		})
		compactDialog(t, openSig, 380, func(panel n.Element) {
			panel.Style(style.Dynamic(func() style.Attr {
				if naturalHeight.Get() <= 0 {
					return style.Of()
				}
				return style.Height(heightAnim.Get())
			}))
			panel.Children(func() {
				content := compactDialogContent("重命名会话", func() {
					n.Column().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
						input := n.TextAreaBase(titleSig).Lines(1, 4).OnTextKey(func(k n.TextKey) bool {
							if k.Key == n.KeyEnter && k.Mods == 0 {
								text := k.Text()
								r.Title = text
								titleSig.Set(text)
								v.saveSessionName(r)
								return true
							}
							return false
						})
						input.Key("title").Style(
							style.Width(style.Fill),
							style.MinHeight(32),
							style.Padding(6, configurationFieldInset),
							style.FontSize(13),
							style.FixedLineHeight(20),
							style.Radius(configurationFieldRadius),
							style.Background(style.Palette.Surface),
							style.BorderWidth(1),
							style.BorderColor(style.Palette.Border),
						).Label("新的会话名称").AutoFocus().Disabled(func() bool {
							_ = v.signals().overlayRev.Get()
							return r.Busy
						})
						fieldFeedback(input.Element)
						n.DynamicOn(func() string {
							_ = v.signals().overlayRev.Get()
							return r.Error
						}, func(errText string) {
							if errText != "" {
								n.Text(errText).Key("rename-error").Style(
									style.Width(style.Fill),
									style.FontSize(12),
									style.FixedLineHeight(20),
									style.TextColor(style.Palette.TextMuted),
									disclosureStyle(160*time.Millisecond),
								)
							}
						})
					})
				}, func() {
					n.Show(func() bool {
						_ = v.signals().overlayRev.Get()
						return r.Error != ""
					}, func() {
						compactDialogLeadingAction("重新载入").Label("重新载入会话名称").Disabled(func() bool {
							_ = v.signals().overlayRev.Get()
							return r.Busy
						}).OnClick(func() {
							for _, current := range v.Model.Snapshot.Sessions {
								if current.ID == r.Session.ID {
									r.Session = current
									r.Title = current.Title
									r.Error = ""
									titleSig.Set(current.Title)
									v.bump(v.signals().overlayRev)
									break
								}
							}
						})
					})
					n.Spacer().Style(style.Grow(1))
					configurationAction("取消").Label("取消重命名").OnClick(func() {
						r.Open = false
						openSig.Set(false)
						v.bump(v.signals().overlayRev)
					})
					n.DynamicOn(func() bool {
						_ = v.signals().overlayRev.Get()
						return r.Busy
					}, func(busy bool) {
						label := "保存"
						if busy {
							label = "正在保存"
						}
						compactDialogPrimary(label).Key("save-name").Style(style.MinWidth(78)).Label("保存名称").Disabled(func() bool {
							_ = v.signals().overlayRev.Get()
							_ = v.signals().devicesRev.Get()
							return r.Busy || strings.TrimSpace(titleSig.Get()) == "" || !v.canManage(r.Connection)
						}).OnClick(func() {
							v.saveSessionName(r)
						})
					})
				})
				content.DrawOver(func(_ *n.Painter, bounds n.Rect) {
					if content.Valid() && r.NaturalHeight != bounds.H {
						r.NaturalHeight = bounds.H
						h := bounds.H
						v.post(func() {
							naturalHeight.Set(h)
						})
					}
				})
			})
		})
	})
}
func (v *View) saveSessionName(r *sessionRename) {
	if r.Busy || !v.canManage(r.Connection) || strings.TrimSpace(r.Title) == "" {
		return
	}
	r.Busy = true
	r.attempt++
	attempt := r.attempt
	v.bump(v.signals().overlayRev)
	if !v.do(app.Job{ConnectionID: r.Connection, Method: "session.rename", Input: protocol.SessionChangeInput{SessionID: r.Session.ID, Revision: r.Session.Revision, TitleRevision: r.Session.TitleRevision, Title: strings.TrimSpace(r.Title)}, Apply: func(m *app.Model, _ json.RawMessage, err error) {
		if v.rename != r || !r.Open || !r.Busy || attempt != r.attempt {
			return
		}
		r.Busy = false
		if err != nil {
			r.Error = err.Error()
			v.bump(v.signals().overlayRev)
			return
		}
		r.Open = false
		v.bump(v.signals().overlayRev, v.signals().sidebarRev)
		v.Sync()
	}}) {
		r.Busy = false
		r.Error = "操作繁忙，请重试"
		v.bump(v.signals().overlayRev)
	}
}
func (v *View) workspaceSettingsView(t *n.Theme) {
	n.DynamicOn(func() *workspaceEditor {
		_ = v.signals().workspaceEditorRev.Get()
		_ = v.signals().route.Get()
		return v.workspaceEditor
	}, func(e *workspaceEditor) {
		if e == nil {
			return
		}
		n.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Grow(1), style.Padding(0, configurationInset, 20, configurationInset)).Children(func() {
			if s := e.HookSession; s.ID != "" {
				n.DynamicOn(func() *hookManagementUI {
					_ = v.signals().devicesRev.Get()
					_ = v.signals().hooksRev.Get()
					_ = v.signals().sidebarRev.Get()
					return v.hookManagementFor(e.Connection, s.HarnessID, e.Workspace.ID, s.ID)
				}, func(u *hookManagementUI) {
					v.managedHooksView(t, u)
				})
				return
			}
			n.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Grow(1)).Children(func() {
				tabs := []configurationTabItem{{ID: "", Label: "常规"}, {ID: "Worktree", Label: "Worktree"}, {ID: "Skills", Label: "Skills"}, {ID: "MCP", Label: "MCP"}, {ID: "Hooks", Label: "Hooks"}}
				if v.deviceState(e.Connection).WorkerMinor >= protocol.PluginMinor && e.Workspace.ID != "" {
					tabs = append(tabs, configurationTabItem{ID: "plugins", Label: "插件"})
				}
				tabSig := v.stringSignal("ws-editor-tab:"+e.Workspace.ID, &e.Tab)
				configurationTabs(tabSig, tabs, configurationUnderline, false).Key("ws-settings-tabs")
				n.Column().Style(style.AlignSelf(style.Stretch), style.MarginEnd(-workspaceDirectoryScrollInset), style.Height(style.Fill), style.Grow(1), style.Padding(12, 0, 0, 0)).Children(func() {
					configurationTabPanel(func() (string, int) {
						tab := tabSig.Get()
						return tab, configurationTabIndex(tabs, tab)
					}, configurationPanelFill, func(tab string) {
						if tab == "" {
							v.workspaceSettingsForm(t)
							return
						}
						if tab == "Worktree" {
							v.workspaceWorktreeTab(t, e)
							return
						}
						n.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(0, workspaceDirectoryScrollInset, 0, 0)).Children(func() {
							switch tab {
							case "plugins":
								n.ScrollView().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() { n.Column().Style(style.Width(style.Fill)).Children(func() { v.workspacePlugins(e.Workspace) }) })
							case "Skills":
								v.workspaceSkills(t, e)
							case "Hooks":
								v.workspaceHooks(t, e)
							case "MCP":
								v.workspaceToolsView(t, e)
							}
						})
					}, false)
				})
			})
		})
	})
}

func (v *View) workspaceSettingsForm(t *n.Theme) {
	e := v.workspaceEditor
	if e == nil {
		return
	}
	nameSig := v.stringSignal("ws-editor-name:"+e.Workspace.ID, &e.Workspace.Name)
	mainSig := v.stringSignal("ws-editor-main:"+e.Workspace.ID, &e.Main)
	busyFn := func() bool {
		_ = v.signals().workspaceEditorRev.Get()
		return e.Busy
	}
	rowAnim := style.Of(
		disclosureStyle(180*time.Millisecond),
		n.Animate(&n.Transition{Position: true, Opacity: true, Size: true, Animation: motionAnimation(180 * time.Millisecond)}),
	)
	positionAnim := n.Animate(&n.Transition{Position: true, Animation: motionAnimation(180 * time.Millisecond)})
	n.ScrollView().Key("workspace-settings:"+e.Workspace.ID).Style(style.Width(style.Fill), style.Height(style.Fill), style.Grow(1)).TrackScroll(e.generalScroll()).Children(func() {
		n.Column().Style(style.Width(style.Fill), style.Padding(8, workspaceDirectoryScrollInset, 8, 0), style.Align(style.Start)).Children(func() {
			n.Column().Style(style.Width(style.Fill), style.Gap(20)).Children(func() {
				n.Column().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
					n.Text("名称").Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
					nameField := configurationTextField(nameSig)
					nameField.Key("ws-name").Style(style.Height(32), style.FontSize(13)).Label("工作区名称").Disabled(busyFn)
				})
				n.Column().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
					n.Text("目录").Style(style.FontSize(13))
					n.For(func() []string {
						_ = v.signals().workspaceEditorRev.Get()
						return append([]string(nil), e.Workspace.Folders...)
					}, func(folder string) string {
						return folder
					}, func(folder string) {
						n.Row().Key(folder).Style(style.Width(style.Fill), style.MinHeight(32), style.Gap(8), style.Align(style.Center), rowAnim).Children(func() {
							n.Radio(mainSig, folder, "").Style(style.Width(18), style.Height(20), style.MarginStart(workspaceDirectoryChoiceInset), style.MarginEnd(-workspaceDirectoryChoiceInset)).Label("设为主目录：" + folder).Disabled(busyFn)
							n.Row().Style(
								style.Grow(1),
								style.MinWidth(0),
								style.Gap(8),
								style.Align(style.Baseline),
								style.Y(inlineCenterOffset(folder, n.Font{Family: t.Font, Size: 12, Weight: 400})),
							).Children(func() {
								n.Text(folder).Style(style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Grow(1), style.FontSize(12)).TooltipTruncated()
								n.Show(func() bool { return mainSig.Get() == folder }, func() {
									n.Text("主目录").Key("main-folder").Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted), fadeStyle(160*time.Millisecond))
								})
							})
							iconButton(closeIcon, "移除目录："+folder).Style(style.MarginEnd(-workspaceDirectoryActionOutset)).
								Disabled(func() bool {
									_ = v.signals().workspaceEditorRev.Get()
									return e.Busy || len(e.Workspace.Folders) == 1
								}).OnClick(func() {
								next := []string{}
								for _, p := range e.Workspace.Folders {
									if p != folder {
										next = append(next, p)
									}
								}
								e.Workspace.Folders = next
								if e.Main == folder && len(next) > 0 {
									e.Main = next[0]
									mainSig.Set(next[0])
								}
								v.bump(v.signals().workspaceEditorRev)
							})
						})
					})
					n.Row().Key("add-directory").Style(style.Width(style.Fill), style.Justify(style.End), positionAnim).Children(func() {
						iconButton(plus, "添加目录").Style(style.MarginEnd(-workspaceDirectoryActionOutset)).
							Tooltip("添加文件夹").Disabled(busyFn).OnClick(func() {
							v.chooseWorkspaceDirectory(e.Connection, "选择附加目录", e.Main, true, func() bool { return v.workspaceEditor == e && !e.Busy }, func(paths []string) { v.addWorkspaceFolders(e, paths) }, func(err error) {
								e.Error = err.Error()
								v.bump(v.signals().workspaceEditorRev)
							})
						})
					})
				})
				n.DynamicOn(func() string {
					_ = v.signals().workspaceEditorRev.Get()
					return e.Error
				}, func(errText string) {
					if errText != "" {
						n.Text(errText).Key("workspace-error").Style(style.FontSize(12), style.FixedLineHeight(20), style.TextColor(style.Palette.TextMuted), rowAnim)
					}
				})
				n.Row().Key("workspace-actions").Style(style.Width(style.Fill), style.Gap(8), positionAnim).Children(func() {
					ghost("取消").Label("取消工作区编辑").OnClick(func() {
						v.workspaceEditor = nil
						v.bump(v.signals().workspaceEditorRev)
						v.Sync()
					})
					n.Show(func() bool {
						_ = v.signals().workspaceEditorRev.Get()
						return e.Error != ""
					}, func() {
						ghost("重新载入").Disabled(busyFn).OnClick(func() {
							for _, w := range v.Model.Snapshot.Workspaces {
								if w.ID == e.Workspace.ID {
									v.editWorkspace(w)
									break
								}
							}
						})
					})
					n.Spacer().Style(style.Grow(1))
					n.PrimaryButton("保存").Label("保存工作区").Style(style.Height(28), style.FontSize(12), style.Radius(6)).Disabled(func() bool {
						_ = v.signals().workspaceEditorRev.Get()
						_ = v.signals().devicesRev.Get()
						return e.Busy || strings.TrimSpace(nameSig.Get()) == "" || !v.canManage(e.Connection)
					}).OnClick(func() {
						v.saveWorkspace(e)
					})
				})
			})
		})
	})
}
func (v *View) addWorkspaceFolders(e *workspaceEditor, folders []string) {
	for _, folder := range folders {
		found := false
		for _, existing := range e.Workspace.Folders {
			found = found || existing == folder
		}
		if !found {
			e.Workspace.Folders = append(e.Workspace.Folders, folder)
		}
	}
	v.bump(v.signals().workspaceEditorRev)
	v.Sync()
}
func (v *View) saveWorkspace(e *workspaceEditor) {
	if e.Busy || !v.canManage(e.Connection) {
		return
	}
	w := e.Workspace
	w.Name = strings.TrimSpace(w.Name)
	w.Folders = []string{e.Main}
	for _, folder := range e.Workspace.Folders {
		if folder != e.Main {
			w.Folders = append(w.Folders, folder)
		}
	}
	e.Busy = true
	e.Error = ""
	v.bump(v.signals().workspaceEditorRev)
	if !v.do(app.Job{ConnectionID: e.Connection, Method: "workspace.update", Input: w, Apply: func(m *app.Model, _ json.RawMessage, err error) {
		e.Busy = false
		if v.workspaceEditor != e {
			return
		}
		if err != nil {
			e.Error = err.Error()
			v.bump(v.signals().workspaceEditorRev)
			return
		}
		v.workspaceEditor = nil
		v.bump(v.signals().workspaceEditorRev, v.signals().sidebarRev)
		v.Sync()
	}}) {
		e.Busy = false
		e.Error = "操作繁忙，请重试"
		v.bump(v.signals().workspaceEditorRev)
	}
}
