package ui

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

const archiveRowHeight float32 = 40
const archiveActionWidth float32 = 60 // two 28-DIP targets and their 4-DIP gap

var archiveBoxIcon = svg("M3.5 3.75h13a.75.75 0 0 1 .75.75v2a.75.75 0 0 1-.75.75h-13a.75.75 0 0 1-.75-.75v-2a.75.75 0 0 1 .75-.75ZM4.25 7.25v7.75a1.25 1.25 0 0 0 1.25 1.25h9a1.25 1.25 0 0 0 1.25-1.25V7.25M8.25 11h3.5")
var archiveDeleteIcon = svg("M4 5h12M8 2h4l1 3M5 5l1 13h8l1-13M8 8v7M12 8v7")

var archiveRowFeedbackStyle = style.Of(
	style.Hover(style.Background(style.Palette.Surface)),
	style.FocusWithin(style.Background(style.Palette.Surface)),
	style.Pressed(style.Background(style.Palette.SurfacePressed)),
	controlTransition,
)

type archiveUI struct {
	open                       bool
	tab, scope, query, viewing string
	scrolls                    map[string]*n.ScrollState
	sessionRestores            map[archiveChangeKey]*archiveSessionRestore
	deletion                   *archiveDeleteUI
	queries                    map[string]string
	returnTo                   *archiveReturn
}

type archiveReturn struct {
	session, workspace, secondary, secondaryWorkspace string
	focusSecondary                                    bool
	anchorRow                                         int
	anchorY                                           float32
	hasAnchor                                         bool
}

func (a *archiveUI) selectList(tab, scope string) {
	if a.queries == nil {
		a.queries = map[string]string{}
	}
	a.queries[a.tab+":"+a.scope] = a.query
	a.tab, a.scope = tab, scope
	a.query = a.queries[tab+":"+scope]
}

func (a *archiveUI) scrollFor(key string) *n.ScrollState {
	if a.scrolls == nil {
		a.scrolls = map[string]*n.ScrollState{}
	}
	scroll := a.scrolls[key]
	if scroll == nil {
		scroll = n.NewScrollState()
		a.scrolls[key] = scroll
	}
	return scroll
}

type archiveDeleteUI struct {
	connection string
	workspace  domain.Workspace
	session    domain.Session
	count      int
	open, busy bool
	error      string
	operation  string
	batch      bool
	workspaces bool
	targets    []archiveDeleteTarget
	failed     []archiveDeleteTarget
	warnings   []string
	next       int
}

type archiveDeleteTarget struct {
	connection, method, title string
	input                     protocol.ArchiveDeleteInput
}

type archiveChangeKey struct{ connection, workspace, session string }

type archiveChange struct {
	epoch    string
	archived bool
}

type archiveSessionRestore struct {
	source domain.Session
	motion navVisibility
}

type archiveListItem struct {
	id            string
	workspace     domain.Workspace
	session       domain.Session
	title         string
	metadata      string
	presence      float32
	isWorkspace   bool
	metadataWidth float32
	gap           float32
}

func (v *View) pendingArchiveChange(workspace, session string) *archiveChange {
	root := v.splitRoot()
	key := archiveChangeKey{root.Model.WorkspaceConnection(workspace), workspace, session}
	return root.archiveChanges[key]
}

func (p *archiveChange) label() string {
	if p.archived {
		return "正在归档"
	}
	return "正在恢复"
}

func (v *View) changeArchive(workspace, session string, archived bool, revision int64) bool {
	root := v.splitRoot()
	key := archiveChangeKey{root.Model.WorkspaceConnection(workspace), workspace, session}
	if !root.canManage(key.connection) || root.archiveChanges[key] != nil {
		return false
	}
	pending := &archiveChange{epoch: root.deviceState(key.connection).ConnectionEpoch, archived: archived}
	if root.archiveChanges == nil {
		root.archiveChanges = make(map[archiveChangeKey]*archiveChange)
	}
	root.archiveChanges[key] = pending
	job := app.Job{ConnectionID: key.connection, Method: "workspace.archive", Input: protocol.WorkspaceArchiveInput{WorkspaceID: workspace, Revision: revision, Archived: archived}}
	if session != "" {
		job.Method, job.Input = "session.archive", protocol.SessionChangeInput{SessionID: session, Revision: revision, Archived: archived}
	}
	job.Apply = func(m *app.Model, _ json.RawMessage, err error) {
		if err != nil && root.archiveChanges[key] == pending {
			root.syncArchiveChanges()
			if root.archiveChanges[key] == pending {
				delete(root.archiveChanges, key)
				m.Error = err.Error()
			}
		}
		root.Sync()
		root.bump(root.signals().archivesRev)
	}
	submitted := v.do(job)
	if !submitted {
		delete(root.archiveChanges, key)
		v.Model.Error = "设备操作繁忙，请重试"
	} else if archived && session != "" {
		var title string
		var ref app.SessionLocation
		for _, s := range root.Model.Snapshot.Sessions {
			if s.ID == session {
				title = s.Title
				ref = app.SessionLocation{WorkspaceID: s.WorkspaceID, SessionID: s.ID}
				break
			}
		}
		for _, w := range root.Model.Snapshot.Workspaces {
			if w.ID == workspace {
				ref.DeviceID = w.DeviceID
				break
			}
		}
		root.selectAdjacentAfterArchive(session)
		root.showUndoArchive(key.connection, workspace, session, title, revision+1, ref)
	}
	root.Sync()
	root.bump(root.signals().archivesRev)
	return submitted
}

func (v *View) syncArchiveChanges() {
	for key, pending := range v.archiveChanges {
		state := v.deviceState(key.connection)
		awaiting := false
		if state.Connected && state.ConnectionEpoch == pending.epoch {
			if key.session != "" {
				for _, s := range state.Snapshot.Sessions {
					awaiting = awaiting || s.ID == key.session && s.WorkspaceID == key.workspace && s.Archived != pending.archived
				}
			} else {
				for _, w := range state.Snapshot.Workspaces {
					awaiting = awaiting || w.ID == key.workspace && w.Archived != pending.archived
				}
			}
		}
		if !awaiting {
			delete(v.archiveChanges, key)
		}
	}
}

func (v *View) archiveSessionRows(a *archiveUI, scope string) ([]app.ArchivedSession, map[string]float32, bool, bool) {
	c := n.Current()
	now := time.Now()
	reduceMotion := false
	if c != nil {
		now = c.Now()
		reduceMotion = c.Preferences().ReduceMotion
	}
	m := v.Model
	var projection *app.Model
	progress := make(map[string]float32, len(a.sessionRestores))
	movingAny := false
	for key, exit := range a.sessionRestores {
		i := slices.IndexFunc(m.Snapshot.Sessions, func(s domain.Session) bool { return s.ID == key.session && s.WorkspaceID == key.workspace })
		if i < 0 || m.WorkspaceConnection(key.workspace) != key.connection {
			delete(a.sessionRestores, key)
			continue
		}
		confirmed := !m.Snapshot.Sessions[i].Archived
		target := float32(1)
		pending := v.archiveChanges[key]
		if confirmed || pending != nil && !pending.archived {
			target = 0
		}
		p := exit.motion.retarget(now, target)
		if reduceMotion {
			exit.motion.From, exit.motion.To = target, target
			p = target
		}
		if (confirmed || target == 1) && p == target {
			delete(a.sessionRestores, key)
			continue
		}
		if p != target {
			movingAny = true
		}
		progress[key.session] = p
		if !confirmed {
			continue
		}
		if projection == nil {
			copy := *m
			copy.Snapshot.Sessions = slices.Clone(m.Snapshot.Sessions)
			projection = &copy
		}
		// Keep the old row and sort position until its exit finishes.
		projection.Snapshot.Sessions[i] = exit.source
	}
	if projection != nil {
		m = projection
	}
	restoring := false
	rows := slices.DeleteFunc(m.ArchivedSessions(a.query, scope), func(row app.ArchivedSession) bool {
		p, moving := progress[row.Session.ID]
		if !moving || p > 0 {
			return false
		}
		pending := v.pendingArchiveChange(row.Workspace.ID, row.Session.ID)
		if pending != nil && !pending.archived {
			restoring = true
			return true
		}
		return false
	})
	return rows, progress, restoring, movingAny
}

func (v *View) archiveState() *archiveUI {
	root := v.splitRoot()
	if root.archive == nil {
		root.archive = &archiveUI{
			tab:             "sessions",
			scrolls:         map[string]*n.ScrollState{},
			sessionRestores: map[archiveChangeKey]*archiveSessionRestore{},
		}
	}
	return root.archive
}

func (v *View) openArchive() {
	root := v.splitRoot()
	root.closeSchedulePage()
	a := root.archiveState()
	if !a.open && a.viewing == "" {
		m := root.Model
		ret := &archiveReturn{
			session:            m.SessionID,
			workspace:          m.WorkspaceID,
			secondary:          m.SecondarySessionID,
			secondaryWorkspace: m.SecondaryWorkspaceID,
			focusSecondary:     m.FocusSecondary,
		}
		if m.SessionID != "" {
			if st := root.lists[m.SessionID]; st != nil && st.el != nil && !st.AtEnd() {
				detail := root.homeSendDetail(root.stoppingReplyDetail(m.Details[m.SessionID]))
				detail.Items = root.projectQueuedSends(detail.Items)
				_, rows, _, _ := root.buildTranscriptProjection(detail, m.FoldToolHistory[m.SessionID], nil)
				topY := root.historyViewport.Y
				if topY == 0 {
					topY = st.el.Bounds().Y
				}
				for i, row := range rows {
					if b, ok := root.historyRowBounds[row.key]; ok && b.H > 0 && b.Y+b.H > topY {
						ret.anchorRow = i + 1
						ret.anchorY = b.Y - topY
						ret.hasAnchor = true
						break
					}
				}
			}
		}
		a.returnTo = ret
	}
	a.open = true
	a.viewing = ""
	root.workspaceEditor = nil
	root.skillReturn = nil
	root.devices = false
	root.searchOpen = false
	root.Sync()
	root.bump(root.signals().archivesRev)
}

func (v *View) closeArchive() {
	root := v.splitRoot()
	a := root.archiveState()
	a.open, a.viewing = false, ""
	if source := a.returnTo; source != nil {
		m := root.Model
		if source.session != "" {
			if location, ok := m.NavigationSessionLocation(source.session); ok {
				source.workspace = location.WorkspaceID
			} else {
				source.session = ""
			}
		}
		if !slices.ContainsFunc(m.Snapshot.Workspaces, func(w domain.Workspace) bool { return w.ID == source.workspace }) {
			source.workspace = ""
		}
		if source.secondary != "" {
			if location, ok := m.NavigationSessionLocation(source.secondary); ok {
				source.secondaryWorkspace = location.WorkspaceID
			} else {
				source.secondary, source.secondaryWorkspace = "", ""
			}
		}
		if m.SessionID != source.session {
			root.cancelPagedHistory()
		}
		if m.SecondarySessionID != source.secondary && root.secondary != nil {
			root.secondary.cancelPagedHistory()
		}
		m.SessionID, m.WorkspaceID = source.session, source.workspace
		m.SecondarySessionID, m.SecondaryWorkspaceID = source.secondary, source.secondaryWorkspace
		m.FocusSecondary = source.focusSecondary && source.session != "" && source.secondary != ""
		if source.hasAnchor && source.session != "" {
			if st := root.lists[source.session]; st != nil {
				st.KeepRow(source.anchorRow, source.anchorY)
			}
		}
		a.returnTo = nil
	}
	root.Sync()
	root.bump(root.signals().archivesRev)
}

func (v *View) openArchivedSession(session domain.Session) {
	root := v.splitRoot()
	root.Model.FocusSecondary = false
	root.navigateSession(session.ID, session.WorkspaceID)
	a := root.archiveState()
	a.open = false
	a.viewing = session.ID
	root.Sync()
	root.bump(root.signals().archivesRev)
}

func (v *View) archiveSettings() {
	root := v.splitRoot()
	if root.settings != nil {
		root.settings.selectArchiveRetention()
	}
	if root.OpenSettings != nil {
		root.OpenSettings()
	}
}

func (v *View) archiveScopeWorkspace(a *archiveUI) domain.Workspace {
	if a.scope == "" {
		return domain.Workspace{}
	}
	for _, w := range v.Model.Snapshot.Workspaces {
		if w.ID == a.scope && w.Archived {
			return w
		}
	}
	a.selectList(a.tab, "")
	return domain.Workspace{}
}

func (v *View) archivePage(t *n.Theme) {
	c := n.Current()
	a := v.archiveState()
	m := v.Model
	size := c.Size()
	tabSig := n.NewSignal(a.tab)
	n.Watch(func() string {
		v.signals().archivesRev.Get()
		return a.tab
	}, func(tab, _ string) {
		if tabSig.Peek() != tab {
			tabSig.Set(tab)
		}
	})
	n.Watch(tabSig.Get, func(next, _ string) {
		if next != a.tab {
			a.selectList(next, "")
			v.bump(v.signals().archivesRev)
		}
	})

	n.Column().Key("archive-page").Style(style.Height(style.Fill), style.Grow(1), style.MinWidth(0), style.Align(style.Center)).Children(func() {
		n.Column().Key("archive-content").Style(
			style.Width(style.Fill),
			style.MaxWidth(912),
			style.Grow(1),
			style.MinHeight(0),
			style.Dynamic(func() style.Attr {
				inset := float32(configurationInset)
				if size.Get().Width <= 1000 {
					inset = 24
				}
				return style.Padding(style.Pad(0, inset, 24, inset))
			}),
		).Children(func() {
			n.DynamicOn(func() string {
				v.signals().archivesRev.Get()
				v.signals().sidebarRev.Get()
				scope := v.archiveScopeWorkspace(a)
				pending := ""
				if scope.ID != "" {
					if p := v.pendingArchiveChange(scope.ID, ""); p != nil {
						pending = p.label()
					}
				}
				return scope.ID + "|" + scope.Name + "|" + pending
			}, func(_ string) {
				scope := v.archiveScopeWorkspace(a)
				n.Row().Style(style.Width(style.Fill), style.Height(mainPageHeaderHeight), style.Padding(mainPageTopInset, 0, mainToolbarBottomInset, 0), style.Gap(8), style.Align(style.Center), style.Margin(0, 0, 12, 0)).DragWindow().Children(func() {
					title := "已归档"
					font := n.Font{Family: t.Font, Size: 20, Weight: 500}
					if scope.ID != "" {
						title = scope.Name
						const backLabel = "返回已归档工作区"
						back := control().Key("archive-back").Style(style.Width(28), style.Height(28), style.MarginStart(-5)).Label(backLabel).Tooltip(backLabel).Children(func() {
							inlineSymbol(conversationBackIcon, title, font, 16, style.Palette.TextMuted).Style(style.FixedLineHeight(28))
						})
						back.OnClick(func() {
							a.selectList("workspaces", "")
							v.bump(v.signals().archivesRev)
						})
					}
					n.Row().Style(style.Grow(1), style.MinWidth(0), style.Gap(8), style.Align(style.Baseline)).Children(func() {
						n.Text(title).Style(style.SingleLine(true), style.Ellipsis("…"), style.Font(font.Family), style.FontSize(font.Size), style.FontWeight(style.Weight(font.Weight)), style.FixedLineHeight(28), style.MinWidth(0)).TooltipTruncated()
						if scope.ID != "" {
							name := m.DeviceName(scope.DeviceID)
							n.Text(name).Style(style.SingleLine(true), style.Ellipsis("…"), style.MaxWidth(120), style.NoShrink(true), style.FontSize(12), style.FixedLineHeight(20), style.TextColor(style.Palette.TextMuted)).TooltipTruncated()
						}
					})
					button := control().Key("archive-retention-btn").Style(style.Height(28), style.Padding(0, 8, 0, 8), style.Radius(6)).Label("归档保留设置").Tooltip("查看和调整各设备的归档保留期。").Children(func() {
						inlineIconText(settingsIcon, archiveRetentionTitle, n.Font{Family: t.Font, Size: 12}, 14, 6, style.Palette.TextMuted)
					})
					button.OnClick(func() {
						v.archiveSettings()
					})
				})
				if scope.ID == "" {
					configurationTabs(tabSig, []configurationTabItem{{ID: "sessions", Label: "会话"}, {ID: "workspaces", Label: "工作区"}}, configurationUnderline, false).Key("archive-tabs")
				} else {
					n.Row().Style(style.Width(style.Fill), style.Height(36), style.Gap(8), style.Align(style.Center)).Children(func() {
						n.Text("工作区已归档").Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
						n.Spacer().Style(style.Grow(1))
						label := "恢复工作区"
						pending := v.pendingArchiveChange(scope.ID, "")
						if pending != nil {
							label = pending.label()
						}
						configurationAction(label).Key("archive-restore-workspace").Disabled(pending != nil || !v.canManage(m.WorkspaceConnection(scope.ID))).OnClick(func() {
							v.archiveWorkspace(scope, false)
						})
					})
				}
			})

			selectedPanel := func() (string, int) {
				v.signals().archivesRev.Get()
				v.signals().sidebarRev.Get()
				scope := v.archiveScopeWorkspace(a)
				index := 0
				if a.tab == "workspaces" {
					index = 1
				}
				if scope.ID != "" {
					index = 2
				}
				return a.tab + ":" + scope.ID, index
			}
			configurationTabPanel(selectedPanel, configurationPanelFill, func(panelKey string) {
				scope := v.archiveScopeWorkspace(a)
				n.Column().Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0), style.Margin(16, 0, 0, 0)).Children(func() {
					v.archiveTable(t, a, scope, panelKey)
				})
			}, false).Key("archive-panel")
		})
	})
}

func (v *View) archiveTable(t *n.Theme, a *archiveUI, scope domain.Workspace, key string) {
	c := n.Current()
	m := v.Model
	size := c.Size()
	workspaceRows := a.tab == "workspaces" && scope.ID == ""
	kind := "会话"
	placeholder := "搜索标题或工作区"
	if workspaceRows {
		kind = "工作区"
		placeholder = "搜索归档工作区"
	}
	scroll := a.scrollFor(key)
	querySig := v.stringSignal("archive-query:"+key, &a.query)

	itemsSig := n.NewSignalFunc([]archiveListItem(nil), nil)
	revealsSig := n.NewSignalFunc([]n.ListReveal(nil), nil)
	presenceSig := n.NewSignalFunc(map[string]float32(nil), nil)
	restoringSig := n.NewSignal(false)
	restoreTick := n.NewSignal(uint64(0))
	type archiveListState struct {
		items     []archiveListItem
		reveals   []n.ListReveal
		presence  map[string]float32
		restoring bool
		moving    bool
	}
	computeList := func() archiveListState {
		v.signals().archivesRev.Get()
		v.signals().sidebarRev.Get()
		v.signals().devicesRev.Get()
		querySig.Get()
		restoreTick.Get()
		metadataWidth := float32(160)
		gap := float32(16)
		if size.Get().Width <= 1000 {
			metadataWidth = 112
			gap = 8
		}
		if workspaceRows {
			workspaces := m.ArchivedWorkspaces(a.query)
			items := make([]archiveListItem, 0, len(workspaces))
			for _, w := range workspaces {
				items = append(items, archiveListItem{
					id:            w.ID,
					workspace:     w,
					title:         w.Name,
					metadata:      m.DeviceName(w.DeviceID),
					presence:      1,
					isWorkspace:   true,
					metadataWidth: metadataWidth,
					gap:           gap,
				})
			}
			return archiveListState{items: items}
		}
		sessions, progress, restoring, moving := v.archiveSessionRows(a, scope.ID)
		items := make([]archiveListItem, 0, len(sessions))
		var reveals []n.ListReveal
		for i, row := range sessions {
			p := float32(1)
			if val, ok := progress[row.Session.ID]; ok {
				p = val
				reveals = append(reveals, n.ListReveal{First: i, End: i + 1, Progress: val})
			}
			items = append(items, archiveListItem{
				id:            row.Session.ID,
				workspace:     row.Workspace,
				session:       row.Session,
				title:         row.Session.Title,
				metadata:      row.Workspace.Name,
				presence:      p,
				isWorkspace:   false,
				metadataWidth: metadataWidth,
				gap:           gap,
			})
		}
		return archiveListState{items: items, reveals: reveals, presence: progress, restoring: restoring, moving: moving}
	}

	frameLoop := n.OnFrame(func(_ n.Frame) bool {
		if len(a.sessionRestores) == 0 {
			return false
		}
		restoreTick.Set(restoreTick.Peek() + 1)
		return len(a.sessionRestores) > 0
	})
	frameLoop.Stop()

	n.WatchFunc(computeList, func(st, _ archiveListState) {
		itemsSig.Set(st.items)
		revealsSig.Set(st.reveals)
		presenceSig.Set(st.presence)
		restoringSig.Set(st.restoring)
		if st.moving {
			frameLoop.Start()
		}
	}, nil)

	n.Row().Style(style.Width(style.Fill), style.Height(28), style.Gap(12), style.Align(style.Center), style.Margin(0, 0, 8, 0)).Children(func() {
		field := fieldFeedback(n.Row().Style(style.Grow(1), style.MaxWidth(300), style.Height(28), style.Padding(0, 8, 0, 8), style.Gap(8), style.Align(style.Center), style.Radius(6), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Background(style.Palette.Background)))
		field.Children(func() {
			n.Icon(searchIcon).Style(style.Width(14), style.Height(14), style.TextColor(style.Palette.TextMuted))
			input := n.TextInputBase(querySig).Placeholder(placeholder).OnChange(func() {
				scroll.ScrollTo(0, 0)
				v.bump(v.signals().archivesRev)
			})
			input.Key("archive-search").Style(style.Grow(1), style.MinWidth(0), style.Height(26), style.FontSize(12), style.FixedLineHeight(20)).Label(placeholder)
			n.Show(func() bool { return querySig.Get() != "" }, func() {
				control(4).Style(style.Width(20), style.Height(20), style.TextColor(style.Palette.TextMuted)).Label("清除归档搜索").Tooltip("清除归档搜索").Children(func() {
					n.Icon(closeIcon).Style(style.Width(12), style.Height(12))
				}).OnClick(func() {
					a.query = ""
					querySig.Set("")
					scroll.ScrollTo(0, 0)
					input.Focus()
					v.bump(v.signals().archivesRev)
				})
			})
		})
		n.Spacer().Style(style.Grow(1))
		n.Text(func() string {
			return fmt.Sprintf("%d 个%s", len(itemsSig.Get()), kind)
		}).Style(style.FontSize(12), style.FontFeatures("tnum"), style.TextColor(style.Palette.TextMuted))
		n.Show(func() bool {
			v.signals().archivesRev.Get()
			return a.deletion != nil && a.deletion.busy
		}, func() {
			n.Text(func() string {
				v.signals().archivesRev.Get()
				d := a.deletion
				if d == nil {
					return ""
				}
				if d.batch {
					return fmt.Sprintf("删除中 %d/%d", max(0, d.next-1), len(d.targets))
				}
				return "删除中"
			}).Key("archive-delete-progress").Style(style.Padding(0, configurationHoverInset, 0, configurationHoverInset), style.SingleLine(true), style.NoShrink(true), style.FontSize(12), style.FixedLineHeight(20), style.FontFeatures("tnum"), style.TextColor(style.Palette.TextMuted))
		}, func() {
			configurationAction("删除全部").Disabled(func() bool {
				v.signals().archivesRev.Get()
				v.signals().sidebarRev.Get()
				if workspaceRows {
					return len(m.ArchivedWorkspaces("")) == 0
				}
				return !slices.ContainsFunc(m.ArchivedSessions("", a.scope), func(row app.ArchivedSession) bool {
					return v.pendingArchiveChange(row.Workspace.ID, row.Session.ID) == nil
				})
			}).Tooltip("删除此列表的全部归档" + kind + "，包含搜索未显示的内容").OnClick(func() {
				all := v.archiveDeleteTargets(a)
				a.deletion = &archiveDeleteUI{batch: true, workspaces: workspaceRows, targets: all, count: len(all), open: true}
				v.bump(v.signals().archivesRev)
			})
		})
	})

	n.Show(func() bool {
		v.signals().archivesRev.Get()
		d := a.deletion
		return d != nil && !d.open && !d.busy && d.error != ""
	}, func() {
		n.Row().Key("archive-delete-status").Style(style.Width(style.Fill), style.MinHeight(28), style.Gap(8), style.Align(style.Center), style.Margin(0, 0, 8, 0)).Children(func() {
			n.Text(func() string {
				v.signals().archivesRev.Get()
				if a.deletion == nil {
					return ""
				}
				return a.deletion.error
			}).Style(style.FontSize(12), style.FixedLineHeight(20), style.TextColor(style.Palette.Danger), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…")).TooltipTruncated()
			configurationAction("重试失败项").OnClick(func() {
				if a.deletion != nil {
					v.deleteArchive(a.deletion)
				}
			})
		})
	})

	n.Row().Key("archive-table-header").Style(
		style.Width(style.Fill),
		style.Height(28),
		style.Padding(0, 8, 0, 8),
		style.Gap(func() float32 {
			if size.Get().Width <= 1000 {
				return 8
			}
			return 16
		}),
		style.Align(style.Center),
		style.BorderColor(style.Palette.Border),
		style.BorderWidth(0, 0, 1, 0),
	).Children(func() {
		title, metadata := "标题", "工作区"
		if workspaceRows {
			title, metadata = "工作区", "设备"
		}
		n.Text(title).Style(style.Grow(1), style.FontSize(12), style.FixedLineHeight(20), style.TextColor(style.Palette.TextMuted))
		column := n.Text(metadata).Style(
			style.Width(func() style.Length {
				if size.Get().Width <= 1000 {
					return style.Px(112)
				}
				return style.Px(160)
			}),
			style.FontSize(12),
			style.FixedLineHeight(20),
			style.TextColor(style.Palette.TextMuted),
		)
		if !workspaceRows {
			column.Label("归档工作区列")
		}
		n.Spacer().Style(style.Width(archiveActionWidth), style.Grow(0), style.NoShrink(true))
	})

	n.Show(func() bool { return len(itemsSig.Get()) == 0 }, func() {
		n.Text(func() string {
			v.signals().archivesRev.Get()
			if restoringSig.Get() {
				return "正在恢复…"
			}
			if querySig.Get() != "" {
				return "没有匹配的归档内容"
			}
			return "没有已归档的" + kind
		}).Style(style.Width(style.Fill), style.TextAlign(style.Center), style.Padding(84, 0, 84, 0), style.FontSize(13), style.TextColor(style.Palette.TextMuted))
		n.Spacer().Style(style.Grow(1))
	}, func() {
		list := n.List(itemsSig, func(it archiveListItem) string { return it.id }, func(it archiveListItem, _ n.ListRow) {
			v.archiveRow(t, a, it, presenceSig)
		}).KeepOffset(true).Reveals(revealsSig).Label("已归档" + kind + "列表")
		list.TrackScroll(scroll)
		list.Key("archive-list:"+key).Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0))
	})
}

func (v *View) archiveRow(t *n.Theme, a *archiveUI, item archiveListItem, presenceSig *n.Signal[map[string]float32]) {
	c := n.Current()
	w, s, title, metadata, metadataWidth, gap, isWorkspace := item.workspace, item.session, item.title, item.metadata, item.metadataWidth, item.gap, item.isWorkspace
	connection := v.Model.WorkspaceConnection(w.ID)
	isLocked := func() bool {
		v.signals().archivesRev.Get()
		pending := v.pendingArchiveChange(w.ID, s.ID)
		exit := a.sessionRestores[archiveChangeKey{connection, w.ID, s.ID}]
		return pending != nil || exit != nil && exit.motion.To == 0
	}
	hovered := n.NewSignal(false)
	row := n.Row().Style(
		style.Width(style.Fill),
		style.Height(archiveRowHeight),
		style.Padding(0, 8, 0, 8),
		style.Gap(gap),
		style.Align(style.Center),
		style.BorderColor(style.Palette.Border),
		style.Opacity(func() float32 {
			if isWorkspace || presenceSig == nil {
				return 1
			}
			if p, ok := presenceSig.Get()[s.ID]; ok {
				return p
			}
			return 1
		}),
		style.BorderWidth(0, 0, .5, 0),
		archiveRowFeedbackStyle,
	)
	row.OnHover(hovered.Set)
	show := func() bool { return hovered.Get() || row.FocusWithin() }
	row.Children(func() {
		label := "查看归档会话：" + title
		if isWorkspace {
			label = "查看归档工作区：" + title
		}
		// Both text columns share one native baseline; actions use the same
		// measured glyph center while keeping their own 28-DIP hit rectangles.
		button := n.ButtonBase().Key("archive-title").Style(style.Grow(1), style.MinWidth(0), style.Height(archiveRowHeight), style.Justify(style.Start)).Label(label).Disabled(func() bool {
			return !isWorkspace && isLocked()
		}).Children(func() {
			n.Row().Style(style.Width(style.Fill), style.Gap(gap), style.Align(style.Baseline)).Children(func() {
				n.Text(title).Style(style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.FontSize(13), style.FixedLineHeight(20)).TooltipTruncated()
				n.Text(metadata).Key("archive-metadata").Style(style.Width(metadataWidth), style.SingleLine(true), style.Ellipsis("…"), style.FontSize(12), style.FixedLineHeight(20), style.TextColor(style.Palette.TextMuted)).TooltipTruncated().Label("归档归属：" + title)
			})
		})
		metadataLabel := "工作区："
		if isWorkspace {
			metadataLabel = "设备："
		}
		button.Description(metadataLabel + metadata)
		button.OnClick(func() {
			if isWorkspace {
				a.selectList("workspaces", w.ID)
				v.bump(v.signals().archivesRev)
			} else {
				v.openArchivedSession(s)
			}
		})
		font := n.Font{Family: t.Font, Size: 13}
		actionsOp := n.AnimateTo(func() float32 {
			if show() {
				return 1
			}
			return 0
		}, nonMotionAnimation(120*time.Millisecond))
		actions := n.Row().Key("archive-actions").Style(
			style.Width(archiveActionWidth),
			style.Height(28),
			style.Gap(4),
			style.Align(style.Center),
			style.Y(-inlineCenterOffset(title, font)),
			n.LiveOpacity(actionsOp),
		).IgnoreInput(func() bool { return !show() })
		actions.Children(func() {
			isReady := func() bool {
				v.signals().archivesRev.Get()
				v.signals().devicesRev.Get()
				if a.deletion != nil && a.deletion.busy {
					return false
				}
				return v.canManage(connection)
			}
			isRestorable := func() bool {
				return isReady() && (isWorkspace || !w.Archived)
			}
			restoreLabel := "恢复会话：" + title
			if isWorkspace {
				restoreLabel = "恢复工作区：" + title
			}
			restore := iconButton(recoveryIcon, restoreLabel).Disabled(func() bool {
				return !show() || !isRestorable() || isLocked()
			}).Tooltip(func() string {
				if !isReady() {
					return "连接所属设备后可恢复"
				}
				if !isWorkspace && w.Archived {
					return "请先恢复所属工作区"
				}
				return restoreLabel
			})
			restore.OnClick(func() {
				if isWorkspace {
					v.archiveWorkspace(w, false)
				} else if v.changeArchive(w.ID, s.ID, false, s.Revision) {
					key := archiveChangeKey{connection, w.ID, s.ID}
					if exit := a.sessionRestores[key]; exit != nil {
						exit.source = s
						exit.motion.retarget(c.Now(), 0)
					} else {
						a.sessionRestores[key] = &archiveSessionRestore{source: s, motion: navVisibility{From: 1, To: 0, Started: c.Now()}}
					}
					v.bump(v.signals().archivesRev)
				}
			})
			deleteLabel := "彻底删除会话：" + title
			if isWorkspace {
				deleteLabel = "彻底删除工作区：" + title
			}
			remove := iconButton(archiveDeleteIcon, deleteLabel).Disabled(func() bool {
				return !show() || !isReady() || isLocked() || !v.canDeleteArchive(connection)
			}).Tooltip(func() string {
				if !isReady() {
					return "连接所属设备后可彻底删除"
				}
				if !v.canDeleteArchive(connection) {
					return "更新所属设备的 worker 后可彻底删除"
				}
				return deleteLabel
			})
			remove.OnClick(func() {
				a.deletion = &archiveDeleteUI{connection: connection, workspace: w, session: s, open: true}
				if isWorkspace {
					for _, member := range v.Model.Snapshot.Sessions {
						if member.WorkspaceID == w.ID {
							a.deletion.count++
						}
					}
				}
				v.bump(v.signals().archivesRev)
			})
		})
		n.Show(func() bool {
			v.signals().archivesRev.Get()
			return isWorkspace && v.pendingArchiveChange(w.ID, s.ID) != nil
		}, func() {
			n.Text(func() string {
				v.signals().archivesRev.Get()
				if p := v.pendingArchiveChange(w.ID, s.ID); p != nil {
					return p.label()
				}
				return ""
			}).Key("archive-action-pending").Style(style.FontSize(11), style.FixedLineHeight(20), style.TextColor(style.Palette.TextMuted))
		})
	})
}

func (v *View) canDeleteArchive(key string) bool {
	if !v.canManage(key) {
		return false
	}
	if len(v.Model.DeviceStates) == 0 {
		return v.Model.WorkerMinor >= 40
	}
	state := v.Model.DeviceStates[key]
	return state != nil && state.WorkerMinor >= 40
}

func (v *View) archiveDialogs(t *n.Theme) {
	openSig := v.dialogOpenSignal("archive-delete")
	n.Watch(func() bool {
		v.signals().archivesRev.Get()
		a := v.archive
		return a != nil && a.deletion != nil && a.deletion.open
	}, func(open, _ bool) {
		openSig.Set(open)
	})
	n.Watch(openSig.Get, func(on, _ bool) {
		a := v.archive
		if !on && a != nil && a.deletion != nil && a.deletion.open {
			a.deletion.open = false
			if !a.deletion.busy && a.deletion.error == "" {
				a.deletion = nil
			}
			v.bump(v.signals().archivesRev)
		}
	})
	compactDialog(t, openSig, 380, func(panel n.Element) {
		panel.Key("archive-delete-dialog").Children(func() {
			n.DynamicOn(func() uint64 { return v.signals().archivesRev.Get() }, func(_ uint64) {
				a := v.archive
				if a == nil || a.deletion == nil {
					return
				}
				d := a.deletion
				kind := "会话"
				message := "“" + d.session.Title + "”将无法恢复。"
				if d.session.ID == "" {
					kind = "工作区"
					message = fmt.Sprintf("“%s”及其中的 %d 个会话将无法恢复。", d.workspace.Name, d.count)
				}
				if d.batch {
					kind = "全部归档会话"
					message = fmt.Sprintf("全部 %d 个归档会话将无法恢复。", d.count)
					if d.workspaces {
						kind = "全部归档工作区"
						message = fmt.Sprintf("全部 %d 个归档工作区及其中的会话将无法恢复。", d.count)
					}
				}
				compactDialogContent("彻底删除"+kind+"？", func() {
					n.Column().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
						n.Text(message).Style(style.Width(style.Fill), style.FontSize(13), style.FixedLineHeight(20))
						n.Text("中止会话任务，移除记录与附件；未完成的回收在后台重试。\n原项目文件和 Git 仓库不会删除。\n自建 worktree 备份到分支后回收，不备份被忽略的文件。").Style(style.Width(style.Fill), style.FontSize(12), style.FixedLineHeight(20), style.TextColor(style.Palette.TextMuted))
						if d.error != "" {
							n.Text(d.error).Style(style.Width(style.Fill), style.FontSize(12), style.FixedLineHeight(20), style.TextColor(style.Palette.Danger))
						}
					})
				}, func() {
					n.Spacer().Style(style.Grow(1))
					configurationAction("取消").Disabled(d.busy).OnClick(func() {
						d.open = false
						openSig.Set(false)
						v.bump(v.signals().archivesRev)
					})
					label := "彻底删除"
					if d.busy {
						label = "删除中"
					} else if d.batch && d.error != "" {
						label = "重试失败项"
					}
					compactDialogPrimary(label).Disabled(d.busy || !d.batch && !v.canDeleteArchive(d.connection)).OnClick(func() {
						v.deleteArchive(d)
					})
				})
			})
		})
	})
}

func (v *View) deleteArchive(d *archiveDeleteUI) {
	if d.busy {
		return
	}
	if d.batch {
		d.busy, d.open, d.error, d.next = true, false, "", 0
		d.failed = nil
		v.bump(v.signals().archivesRev)
		v.deleteNextArchive(d)
		return
	}
	method := "session.delete"
	input := protocol.ArchiveDeleteInput{SessionID: d.session.ID, Revision: d.session.Revision}
	if d.session.ID == "" {
		method = "workspace.delete"
		input = protocol.ArchiveDeleteInput{WorkspaceID: d.workspace.ID, Revision: d.workspace.Revision}
	}
	if d.operation == "" {
		d.operation = domain.NewID()
	}
	input.OperationID, input.CloseRuntime = d.operation, v.archiveCanCloseRuntime(d.connection)
	d.busy = true
	d.open = false
	d.error = ""
	v.bump(v.signals().archivesRev)
	if !v.do(app.Job{ConnectionID: d.connection, Method: method, Input: input, Apply: func(m *app.Model, body json.RawMessage, err error) {
		d.busy = false
		if err != nil {
			d.error = err.Error()
			v.bump(v.signals().archivesRev)
			return
		}
		var deletion domain.ArchiveDeletion
		if json.Unmarshal(body, &deletion) != nil {
			d.error = "设备返回了无效的删除回执"
			v.bump(v.signals().archivesRev)
			return
		}
		m.ApplyArchiveDeletion(deletion)
		if deletion.Warning != "" {
			m.ReportFeedback(app.Feedback{ID: "archive-delete-warning", Title: "归档已删除", Body: deletion.Warning, Kind: app.FeedbackInformation})
		}
		d.open = false
		if v.archive != nil && v.archive.deletion == d {
			v.archive.deletion = nil
		}
		v.Sync()
		v.bump(v.signals().archivesRev)
	}}) {
		d.busy = false
		d.error = "操作队列繁忙，请重试"
		d.open = true
		v.bump(v.signals().archivesRev)
	}
}

func (v *View) archiveCanCloseRuntime(connection string) bool {
	if len(v.Model.DeviceStates) == 0 {
		return v.Model.WorkerMinor >= 44
	}
	state := v.Model.DeviceStates[connection]
	return state != nil && state.WorkerMinor >= 44
}

func (v *View) archiveDeleteTargets(a *archiveUI) []archiveDeleteTarget {
	var out []archiveDeleteTarget
	if a.tab == "workspaces" && a.scope == "" {
		for _, w := range v.Model.ArchivedWorkspaces("") {
			out = append(out, archiveDeleteTarget{connection: v.Model.WorkspaceConnection(w.ID), method: "workspace.delete", title: w.Name, input: protocol.ArchiveDeleteInput{WorkspaceID: w.ID, Revision: w.Revision, OperationID: domain.NewID()}})
		}
	} else {
		for _, s := range v.Model.ArchivedSessions("", a.scope) {
			if v.pendingArchiveChange(s.Workspace.ID, s.Session.ID) != nil {
				continue
			}
			out = append(out, archiveDeleteTarget{connection: v.Model.WorkspaceConnection(s.Workspace.ID), method: "session.delete", title: s.Session.Title, input: protocol.ArchiveDeleteInput{SessionID: s.Session.ID, Revision: s.Session.Revision, OperationID: domain.NewID()}})
		}
	}
	return out
}

func (v *View) deleteNextArchive(d *archiveDeleteUI) {
	for d.next < len(d.targets) {
		target := d.targets[d.next]
		d.next++
		fail := func(message string) {
			d.failed = append(d.failed, target)
			if d.error == "" {
				d.error = target.title + "：" + message
			}
		}
		if !v.canDeleteArchive(target.connection) {
			fail("请连接所属设备并更新 worker 后重试")
			continue
		}
		target.input.CloseRuntime = v.archiveCanCloseRuntime(target.connection)
		v.bump(v.signals().archivesRev)
		if !v.do(app.Job{ConnectionID: target.connection, Method: target.method, Input: target.input, Apply: func(m *app.Model, body json.RawMessage, err error) {
			var deletion domain.ArchiveDeletion
			if err != nil {
				fail(err.Error())
			} else if json.Unmarshal(body, &deletion) != nil || deletion.DeviceID != m.Snapshot.DeviceID || target.input.SessionID != "" && !slices.Contains(deletion.SessionIDs, target.input.SessionID) || target.input.WorkspaceID != "" && deletion.WorkspaceID != target.input.WorkspaceID {
				fail("设备返回了无效的删除回执")
			} else {
				m.ApplyArchiveDeletion(deletion)
				if deletion.Warning != "" {
					d.warnings = append(d.warnings, deletion.Warning)
				}
			}
			v.deleteNextArchive(d)
		}}) {
			fail("操作队列繁忙，请重试")
			continue
		}
		return
	}
	d.busy = false
	if len(d.warnings) > 0 {
		body := d.warnings[0]
		if len(d.warnings) > 1 {
			body = fmt.Sprintf("共有 %d 项附带清理提醒：%s", len(d.warnings), d.warnings[0])
		}
		v.reportFeedback(app.Feedback{ID: "archive-delete-warning", Title: "归档已删除", Body: body, Kind: app.FeedbackInformation})
		d.warnings = nil
	}
	if len(d.failed) > 0 {
		d.error = fmt.Sprintf("%d 项未删除。%s", len(d.failed), d.error)
		d.targets = d.failed
	} else if v.archive != nil && v.archive.deletion == d {
		v.archive.deletion = nil
	}
	v.Sync()
	v.bump(v.signals().archivesRev)
}

func (v *View) syncArchivePolicies() {
	if v.parent != nil || v.Controller == nil {
		return
	}
	if v.archivePolicyPending == nil {
		v.archivePolicyPending = map[string]string{}
	}
	jobs := v.Model.ArchivePolicyJobs(func(connection, epoch string) bool {
		return strings.HasSuffix(v.archivePolicyPending[connection], "/"+epoch)
	})
	for _, job := range jobs {
		state := v.Model.DeviceStates[job.ConnectionID]
		if state == nil {
			continue
		}
		change := v.Model.ArchivePolicyChanges[state.Snapshot.DeviceID]
		token := change.ID + "/" + job.ConnectionEpoch
		if v.Saver != nil {
			v.queueState()
			job.Prepare = v.Saver.FlushLatest
		}
		apply := job.Apply
		key := job.ConnectionID
		job.Apply = func(m *app.Model, b json.RawMessage, err error) {
			if v.archivePolicyPending[key] == token {
				delete(v.archivePolicyPending, key)
			}
			apply(m, b, err)
			v.syncSettings()
		}
		if v.Controller.Do(job) {
			v.archivePolicyPending[key] = token
		}
	}
}
