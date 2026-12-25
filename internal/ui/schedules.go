package ui

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

var scheduleClockIcon = designIcon("M12 6v6l4 2M12 4a8 8 0 1 0 0 16 8 8 0 0 0 0-16Z")
var schedulePlayIcon = svg("M5 4l11 6-11 6Z")
var schedulePauseIcon = svg("M7 4v12m6-12v12")
var scheduleMinusIcon = svg("M6 10h8")

const scheduleInspectorWidth = 328

type schedulePageState struct {
	open, busy, confirmDelete bool
	selected                  scheduleKey
	workspace                 string
	filter, session, message  string
	refreshAt                 time.Time
	timer                     *time.Timer
	sources                   map[string]*scheduleSource
	detail                    domain.ScheduleDetail
	detailLoading             bool
	detailRequest             uint64
	draft                     *scheduleDraft
	deleteTarget              domain.Schedule
	history, form             *n.ScrollState
	unconfirmedRuns           map[scheduleKey]string
}

func (g *schedulePageState) scrollStates() (*n.ScrollState, *n.ScrollState) {
	if g.history == nil {
		g.history = n.NewScrollState()
	}
	if g.form == nil {
		g.form = n.NewScrollState()
	}
	return g.history, g.form
}

type scheduleKey struct{ device, id string }

func scheduleIdentity(task domain.Schedule) scheduleKey {
	return scheduleKey{device: task.DeviceID, id: task.ID}
}

type scheduleSource struct {
	device, epoch string
	tasks         []domain.Schedule
	busy          bool
	err           string
}

type scheduleConnection struct {
	key, device, epoch string
	online             bool
	minor              int
}

func (conn scheduleConnection) needsUpgrade() bool {
	return conn.online && conn.minor < protocol.ScheduleMinor
}

func scheduleConnections(m *app.Model) []scheduleConnection {
	var result []scheduleConnection
	seen := make(map[string]bool)
	add := func(key, id string) {
		state := m.DeviceStates[key]
		if key == "local" && id == "" && state != nil {
			id = state.Snapshot.DeviceID
		}
		if key == "local" && id == "" && len(m.DeviceStates) == 0 && m.ConnectionID() == "local" {
			id = m.Snapshot.DeviceID
		}
		if id == "" || seen[id] {
			return
		}
		seen[id] = true
		src := scheduleConnection{key: key, device: id}
		if state != nil && state.Snapshot.DeviceID == id {
			src.epoch, src.online = state.ConnectionEpoch, state.Connected && state.ConnectionEpoch != ""
			src.minor = state.WorkerMinor
		} else if key == "local" && len(m.DeviceStates) == 0 && m.Snapshot.DeviceID == id && m.ConnectionID() == key {
			src.epoch, src.online = m.ConnectionEpoch, m.Connected && m.ConnectionEpoch != ""
			src.minor = m.WorkerMinor
		}
		result = append(result, src)
	}
	add("local", m.LocalDeviceID)
	for _, connection := range m.Connections {
		add(connection.ID, connection.DeviceID)
	}
	return result
}

func (v *View) schedulePageOpen() bool { return v.schedules != nil && v.schedules.open }

func (v *View) openSchedulePage() {
	if v.schedules == nil {
		v.schedules = &schedulePageState{
			sources: make(map[string]*scheduleSource),
			history: n.NewScrollState(),
			form:    n.NewScrollState(),
		}
	}
	g := v.schedules
	g.open, g.session, g.refreshAt = true, "", time.Time{}
	v.workspaceEditor, v.skillReturn = nil, nil
	v.devices, v.searchOpen = false, false
	if v.archive != nil {
		v.archive.open, v.archive.viewing = false, ""
	}
	v.Sync()
	v.bump(v.signals().schedulesRev)
}

func (v *View) closeSchedulePage() {
	if g := v.schedules; g != nil {
		g.open, g.session, g.confirmDelete = false, "", false
		if g.timer != nil {
			g.timer.Stop()
		}
		v.Sync()
		v.bump(v.signals().schedulesRev)
	}
}

func (g *schedulePageState) pick(key scheduleKey) {
	g.selected, g.message, g.detail = key, "", domain.ScheduleDetail{}
	g.detailLoading = false
	g.detailRequest++
	g.history = n.NewScrollState()
	g.refreshAt = time.Time{}
}

func scheduleWorkspace(m *app.Model, id string) (domain.Workspace, bool) {
	i := slices.IndexFunc(m.Snapshot.Workspaces, func(w domain.Workspace) bool { return w.ID == id })
	if i < 0 {
		return domain.Workspace{}, false
	}
	return m.Snapshot.Workspaces[i], true
}

func scheduleRoute(m *app.Model, device string) scheduleConnection {
	for _, src := range scheduleConnections(m) {
		if src.device == device {
			return src
		}
	}
	return scheduleConnection{}
}

func (v *View) loadSchedules(g *schedulePageState) {
	now := time.Now()
	if c := n.TryCurrent(); c != nil {
		now = c.Now()
	}
	connections := scheduleConnections(v.Model)
	for key, source := range g.sources {
		if !slices.ContainsFunc(connections, func(conn scheduleConnection) bool {
			return conn.key == key && conn.device == source.device
		}) {
			delete(g.sources, key)
		}
	}
	if g.selected.device != "" && scheduleRoute(v.Model, g.selected.device).key == "" {
		g.pick(scheduleKey{})
		g.confirmDelete = false
	}
	for _, conn := range connections {
		if state := v.Model.DeviceStates[conn.key]; state != nil && state.Snapshot.DeviceID == conn.device && g.sources[conn.key] == nil {
			g.sources[conn.key] = &scheduleSource{device: conn.device, epoch: conn.epoch, tasks: slices.Clone(state.ScheduleSummaries)}
		}
	}
	if v.Controller == nil || !g.open || v.devices || g.draft != nil || now.Before(g.refreshAt) {
		return
	}
	const refresh = 4 * time.Second
	g.refreshAt = now.Add(refresh)
	if g.timer != nil {
		g.timer.Stop()
	}
	g.timer = time.AfterFunc(refresh, func() {
		v.post(func() {
			if g.open {
				v.loadSchedules(g)
				v.bump(v.signals().schedulesRev)
			}
		})
	})
	for _, conn := range connections {
		conn := conn
		if !conn.online || conn.needsUpgrade() {
			continue
		}
		cache := g.sources[conn.key]
		if cache == nil || cache.epoch != conn.epoch {
			next := &scheduleSource{device: conn.device, epoch: conn.epoch}
			if cache != nil && cache.device == conn.device {
				next.tasks = cache.tasks
			}
			cache, g.sources[conn.key] = next, next
		}
		if cache.busy {
			continue
		}
		cache.busy = v.do(app.Job{ConnectionID: conn.key, Method: "schedule.list", Apply: func(m *app.Model, body json.RawMessage, err error) {
			cache.busy = false
			current := scheduleRoute(m, conn.device)
			if !current.online || current.epoch != conn.epoch || g.sources[conn.key] != cache {
				v.bump(v.signals().schedulesRev)
				return
			}
			var tasks []domain.Schedule
			if err == nil {
				err = json.Unmarshal(body, &tasks)
			}
			if err != nil {
				cache.err = err.Error()
				v.bump(v.signals().schedulesRev)
				return
			}
			for _, task := range tasks {
				if task.ID == "" || task.DeviceID != conn.device || task.Text != "" {
					cache.err = "设备返回了无效的定时任务列表"
					v.bump(v.signals().schedulesRev)
					return
				}
			}
			cache.tasks, cache.err = tasks, ""
			if state := m.DeviceStates[conn.key]; state != nil && state.Snapshot.DeviceID == conn.device {
				state.ScheduleSummaries = slices.Clone(tasks)
			}
			if task, ok := g.task(g.selected); ok && task.DeviceID == conn.device {
				v.loadScheduleDetail(g, task, conn)
			}
			v.bump(v.signals().schedulesRev)
		}})
	}
}

func (g *schedulePageState) task(key scheduleKey) (domain.Schedule, bool) {
	if key.id != "" {
		for _, cache := range g.sources {
			if cache.device != key.device {
				continue
			}
			for _, task := range cache.tasks {
				if task.ID == key.id {
					return task, true
				}
			}
		}
	}
	return domain.Schedule{}, false
}

func (v *View) loadScheduleDetail(g *schedulePageState, task domain.Schedule, source scheduleConnection) {
	key := scheduleIdentity(task)
	if g.selected != key || !source.online || !g.open || v.devices || g.detailLoading || g.draft != nil {
		return
	}
	g.detailRequest++
	request := g.detailRequest
	g.detailLoading = v.do(app.Job{ConnectionID: source.key, Method: "schedule.get", Input: protocol.ScheduleCommand{ID: task.ID},
		Apply: func(m *app.Model, body json.RawMessage, err error) {
			if g.detailRequest != request || g.selected != key {
				return
			}
			g.detailLoading = false
			current := scheduleRoute(m, source.device)
			if !current.online || current.epoch != source.epoch {
				v.bump(v.signals().schedulesRev)
				return
			}
			var detail domain.ScheduleDetail
			if err == nil {
				err = json.Unmarshal(body, &detail)
			}
			if err != nil {
				g.message = err.Error()
				v.bump(v.signals().schedulesRev)
				return
			}
			if detail.Schedule.ID != task.ID || detail.Schedule.DeviceID != source.device || detail.Schedule.WorkspaceID != task.WorkspaceID {
				g.message = "设备返回了无效的任务详情"
				v.bump(v.signals().schedulesRev)
				return
			}
			g.detail = detail
			v.bump(v.signals().schedulesRev)
		}})
}

func (v *View) scheduleCommand(g *schedulePageState, source scheduleConnection, method string, input any, done func(json.RawMessage)) {
	if g.busy || !source.online {
		return
	}
	g.message = ""
	g.busy = v.do(app.Job{ConnectionID: source.key, Method: method, Input: input, Apply: func(m *app.Model, body json.RawMessage, err error) {
		g.busy, g.refreshAt = false, time.Time{}
		if q, ok := input.(protocol.ScheduleCommand); ok && method == "schedule.run" {
			var remote *protocol.RemoteError
			if err == nil || errors.As(err, &remote) && remote.Code != "notSent" {
				delete(g.unconfirmedRuns, scheduleKey{device: source.device, id: q.ID})
			}
		}
		if err != nil {
			g.message = err.Error()
			v.bump(v.signals().schedulesRev)
			return
		}
		current := scheduleRoute(m, source.device)
		if !current.online || current.epoch != source.epoch {
			g.message = "设备连接已改变，请重新核对任务状态"
			v.bump(v.signals().schedulesRev)
			return
		}
		done(body)
		v.bump(v.signals().schedulesRev)
	}})
	if !g.busy {
		g.message = "操作队列繁忙，请重试"
	}
	v.bump(v.signals().schedulesRev)
}

func (v *View) schedulePage(t *n.Theme) {
	c := n.Current()
	g := v.schedules
	v.loadSchedules(g)
	n.Effect(func() {
		v.signals().schedulesRev.Get()
		v.signals().devicesRev.Get()
		if g.workspace != "" {
			if w, ok := scheduleWorkspace(v.Model, g.workspace); !ok || w.Archived || scheduleRoute(v.Model, w.DeviceID).key == "" {
				g.workspace = ""
			}
		}
		v.loadSchedules(g)
	})

	size := c.Size()
	isCompact := n.NewMemo(func() bool {
		return size.Get().Width <= 1000
	})
	insetFor := func(compact bool) float32 {
		if compact {
			return 24
		}
		return configurationInset
	}

	n.Row().Key("schedule-page").Style(s.Height(s.Fill), s.Grow(1), s.MinWidth(0)).Children(func() {
		configurationTabPanel(func() (string, int) {
			v.signals().schedulesRev.Get()
			if g.draft != nil {
				return "editor", 1
			}
			return "browse", 0
		}, configurationPanelFill, func(panel string) {
			if panel == "editor" {
				v.scheduleEditor(t, g, insetFor(isCompact.Peek()))
				return
			}
			n.DynamicOn(isCompact.Get, func(compact bool) {
				inset := insetFor(compact)
				if compact {
					selectedPanel := func() (string, int) {
						v.signals().schedulesRev.Get()
						v.signals().devicesRev.Get()
						if _, ok := g.task(g.selected); ok {
							return "detail", 1
						}
						return "catalog", 0
					}
					configurationTabPanel(selectedPanel, configurationPanelFill, func(page string) {
						if page == "detail" {
							v.scheduleInspector(t, g, inset, true)
						} else {
							v.scheduleCatalog(t, g, inset).Style(s.Width(s.Fill))
						}
					}, false).Key("schedule-compact-panel")
					return
				}
				n.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.MinWidth(0)).Children(func() {
					v.scheduleCatalog(t, g, inset).Style(n.Animate(&n.Transition{
						Animation: n.Animation{Duration: 200 * time.Millisecond, Ease: n.EaseOut},
						Size:      true,
					}))
					n.Show(func() bool {
						v.signals().schedulesRev.Get()
						v.signals().devicesRev.Get()
						_, ok := g.task(g.selected)
						return ok
					}, func() {
						n.Column().Key("schedule-inspector-column").Style(s.Height(s.Fill), s.NoShrink(true), s.Overflow(s.Clip), columnMotionStyle(scheduleInspectorWidth)).Children(func() {
							v.scheduleInspector(t, g, 16, false)
						})
					})
				})
			})
		}, false).Key("schedule-mode-panel")
	})

	v.scheduleDeleteDialog(t, g)
}

func scheduleTitle(heading string, navigation, trailing func()) {
	n.Row().Key("schedule-heading").Style(s.Width(s.Fill), s.Height(mainPageHeaderHeight), s.Padding(mainPageTopInset, 0, mainToolbarBottomInset, 0), s.Gap(6), s.Align(s.Center)).DragWindow().Children(func() {
		if navigation != nil {
			navigation()
		}
		n.Text(heading).Style(s.FontSize(20), s.FontWeight(500), s.FixedLineHeight(28), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1))
		if trailing != nil {
			trailing()
		}
	})
}

func (v *View) scheduleCatalog(t *n.Theme, g *schedulePageState, inset float32) n.Element {
	rowsSig := n.NewMemoFunc(func() []domain.Schedule {
		v.signals().schedulesRev.Get()
		v.signals().devicesRev.Get()
		return v.scheduleRows(g)
	}, nil)

	return n.Column().Key("schedule-catalog").Style(s.Height(s.Fill), s.Grow(1), s.MinWidth(0), s.Align(s.Center)).Children(func() {
		n.Column().Style(s.Width(s.Fill), s.MaxWidth(912), s.Grow(1), s.MinHeight(0), s.Padding(0, inset, 24, inset)).Children(func() {
			scheduleTitle("定时任务", nil, func() {
				scheduleAction(t, "新建任务", plus).Style(s.MarginEnd(-scheduleActionInset)).OnClick(func() {
					v.newSchedule(g)
				})
			})
			n.Row().Key("schedule-filters").Style(s.Height(40), s.Margin(8, 0, 0, 0), s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
				v.choiceMenuDyn(t, "schedule-workspace-filter", configurationChoiceFieldDyn("工作区筛选", func() string {
					v.signals().schedulesRev.Get()
					v.signals().devicesRev.Get()
					if w, ok := scheduleWorkspace(v.Model, g.workspace); ok && !w.Archived {
						return w.Name
					}
					return "全部工作区"
				}, nil).Style(s.Width(128)), func() []menuChoice {
					workspaces := []menuChoice{{id: "all", name: "全部工作区", checked: g.workspace == "", choose: func() {
						g.workspace = ""
						v.bump(v.signals().schedulesRev)
					}}}
					for _, w := range v.Model.Snapshot.Workspaces {
						w := w
						if w.Archived || scheduleRoute(v.Model, w.DeviceID).key == "" {
							continue
						}
						workspaces = append(workspaces, menuChoice{id: w.ID, name: w.Name, detail: v.Model.DeviceName(w.DeviceID), checked: g.workspace == w.ID, choose: func() {
							g.workspace = w.ID
							v.bump(v.signals().schedulesRev)
						}})
					}
					return workspaces
				})
				states := []struct{ id, label string }{{"", "全部状态"}, {"active", "已启用"}, {"paused", "已暂停"}, {"offline", "设备离线"}}
				v.choiceMenuDyn(t, "schedule-status-filter", configurationChoiceFieldDyn("状态筛选", func() string {
					v.signals().schedulesRev.Get()
					for _, state := range states {
						if g.filter == state.id {
							return state.label
						}
					}
					return states[0].label
				}, nil).Style(s.Width(102)), func() []menuChoice {
					choices := make([]menuChoice, 0, len(states))
					for _, state := range states {
						state := state
						choices = append(choices, menuChoice{id: state.id, name: state.label, checked: g.filter == state.id, choose: func() {
							g.filter = state.id
							v.bump(v.signals().schedulesRev)
						}})
					}
					return choices
				})
				n.Show(func() bool { return len(rowsSig.Get()) > 0 }, func() {
					n.Spacer().Style(s.Grow(1))
					n.Text(func() string {
						return fmt.Sprintf("%d 个任务", len(rowsSig.Get()))
					}).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
				})
			})
			n.Show(func() bool {
				v.signals().schedulesRev.Get()
				return g.message != "" && g.selected.id == ""
			}, func() {
				n.Text(func() string {
					v.signals().schedulesRev.Get()
					return g.message
				}).Style(s.FontSize(12), s.TextColor(s.Palette.Danger))
			})
			n.DynamicOn(func() [2]uint64 {
				return [2]uint64{v.signals().schedulesRev.Get(), v.signals().devicesRev.Get()}
			}, func(_ [2]uint64) {
				v.scheduleCatalogNotices(t, g)
			})
			n.Show(func() bool { return len(rowsSig.Get()) == 0 }, func() {
				n.DynamicOn(func() [2]uint64 {
					return [2]uint64{v.signals().schedulesRev.Get(), v.signals().devicesRev.Get()}
				}, func(_ [2]uint64) {
					loading, incomplete := v.scheduleCatalogNoticeState(g)
					label := "还没有定时任务"
					switch {
					case loading:
						label = "正在载入定时任务…"
					case incomplete:
						return
					case g.workspace != "" || g.filter != "":
						label = "此筛选下没有定时任务"
					}
					n.Text(label).Style(s.Margin(24, 0, 0, 0), s.FontSize(13), s.TextColor(s.Palette.TextMuted))
				})
			}, func() {
				n.Row().Key("schedule-table-title").Style(s.Height(28), s.Width(s.Fill), s.Padding(0, 8, 0, 8), s.Gap(8), s.Align(s.Center), s.BorderColor(s.Palette.Border), s.BorderWidth(0, 0, 1, 0)).Children(func() {
					n.Text("任务").Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.Grow(1.55), s.MinWidth(0))
					n.Text("工作区").Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.Grow(1), s.MinWidth(0))
					n.Text("下一次").Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.Width(96), s.NoShrink(true))
					n.Text("最近一次").Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.Width(68), s.NoShrink(true))
				})
				n.List(rowsSig, scheduleIdentity, func(task domain.Schedule, _ n.ListRow) {
					v.scheduleRow(t, g, task)
				}).Key("schedule-list").
					Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Label("定时任务列表")
			})
		})
	})
}

func (v *View) scheduleCatalogNoticeState(g *schedulePageState) (loading, incomplete bool) {
	workspace, _ := scheduleWorkspace(v.Model, g.workspace)
	var hasUpgrade, hasFailures bool
	for _, conn := range scheduleConnections(v.Model) {
		if !conn.online || (workspace.ID != "" && conn.device != workspace.DeviceID) {
			continue
		}
		if conn.needsUpgrade() {
			hasUpgrade = true
			continue
		}
		if source := g.sources[conn.key]; source != nil && source.epoch == conn.epoch {
			if source.err != "" {
				hasFailures = true
			} else if source.busy && source.tasks == nil {
				loading = true
			}
		}
	}
	return loading, hasUpgrade || hasFailures
}

func (v *View) scheduleCatalogNotices(t *n.Theme, g *schedulePageState) (loading, incomplete bool) {
	workspace, _ := scheduleWorkspace(v.Model, g.workspace)
	var upgrade, failures []string
	first := ""
	for _, conn := range scheduleConnections(v.Model) {
		if !conn.online || (workspace.ID != "" && conn.device != workspace.DeviceID) {
			continue
		}
		name := v.Model.DeviceName(conn.device)
		if conn.needsUpgrade() {
			if first == "" {
				first = conn.key
			}
			upgrade = append(upgrade, name)
			continue
		}
		if source := g.sources[conn.key]; source != nil && source.epoch == conn.epoch {
			if source.err != "" {
				failures = append(failures, name+" · "+source.err)
			} else if source.busy && source.tasks == nil {
				loading = true
			}
		}
	}
	if len(upgrade) > 0 {
		names := strings.Join(upgrade, "、")
		n.Row().Key("schedule-service-notice").Style(s.Width(s.Fill), s.NoShrink(true), s.Margin(8, 0, 8, 0), s.Padding(8, 12), s.Gap(8), s.Align(s.Start), s.Radius(8), s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border)).Children(func() {
			const title = "需更新执行服务"
			font := n.Font{Family: t.Font, Size: 13, Weight: 500}
			inlineSymbol(workerUpdateIcon, title, font, 14, s.Palette.TextMuted).Style(s.NoShrink(true))
			n.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
				n.Text(title).Style(s.FontSize(font.Size), s.FontWeight(s.Weight(font.Weight)), s.FixedLineHeight(20))
				n.Text(names).Style(s.Width(s.Fill), s.FontSize(12), s.FixedLineHeight(18), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Ellipsis("…")).TooltipTruncated()
			})
			const action = "查看设备"
			button := control().Key("schedule-upgrade-action").Style(s.Height(28), s.Padding(0, 8, 0, 8), s.NoShrink(true), s.AlignSelf(s.Center)).Label(action)
			button.Children(func() {
				n.Row().Style(s.Gap(4), s.Align(s.Baseline)).Children(func() {
					n.Text(action).Style(s.FontSize(12), s.FixedLineHeight(20))
					inlineSymbol(disclosureRight, action, n.Font{Family: t.Font, Size: 12, Weight: 400}, 12, s.Palette.TextMuted)
				})
			})
			button.OnClick(func() {
				v.deviceSelected, v.deviceTab = first, "settings"
				v.devices, v.deviceList = true, len(upgrade) > 1
				v.Sync()
			})
		})
	}
	for _, message := range failures {
		n.Text(message).Style(s.Width(s.Fill), s.Margin(4, 0, 0, 0), s.FontSize(12), s.FixedLineHeight(18), s.TextColor(s.Palette.TextMuted))
	}
	return loading, len(upgrade) > 0 || len(failures) > 0
}

func (v *View) scheduleRows(g *schedulePageState) []domain.Schedule {
	var tasks []domain.Schedule
	for _, conn := range scheduleConnections(v.Model) {
		cache := g.sources[conn.key]
		if cache == nil || cache.device != conn.device {
			continue
		}
		for _, task := range cache.tasks {
			if g.workspace != "" && g.workspace != task.WorkspaceID {
				continue
			}
			if (g.filter == "offline" && conn.online) || (g.filter == "active" && (!task.Enabled || !conn.online)) ||
				(g.filter == "paused" && (task.Enabled || !conn.online)) {
				continue
			}
			if w, ok := scheduleWorkspace(v.Model, task.WorkspaceID); ok && w.DeviceID == conn.device && !(g.filter == "active" && w.Archived) {
				tasks = append(tasks, task)
			}
		}
	}
	return tasks
}

func (v *View) scheduleRow(t *n.Theme, g *schedulePageState, task domain.Schedule) {
	source := scheduleRoute(v.Model, task.DeviceID)
	w, _ := scheduleWorkspace(v.Model, task.WorkspaceID)
	next := scheduleNext(task, source.online, w.Archived)
	nextNote := scheduleRuleLabel(task.Rule)
	if !source.online && !task.NextAt.IsZero() {
		nextNote = "原定 " + scheduleDate(task.NextAt, task.Zone, "01/02 15:04")
	}
	latest := domain.ScheduleRunState("")
	if task.Latest != nil {
		latest = task.Latest.State
	}
	key := scheduleIdentity(task)
	row := control(0).Key("schedule-row:"+key.device+":"+key.id).Style(
		s.Width(s.Fill),
		s.Height(44),
		s.Padding(0, 8, 0, 8),
		s.Radius(0),
		s.BorderWidth(0, 0, .5, 0),
		s.BorderColor(s.Palette.Border),
		s.Background(func() s.Color {
			v.signals().schedulesRev.Get()
			if key == g.selected {
				return s.Palette.SurfacePressed
			}
			return s.Transparent
		}),
	).Label(task.Name)
	row.Children(func() {
		n.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
			n.Text(task.Name).Style(s.Grow(1.55), s.MinWidth(0), s.FontSize(13), s.SingleLine(true), s.Ellipsis("…")).TooltipTruncated()
			n.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
				scheduleCell(w.Name, v.Model.DeviceName(task.DeviceID), t)
			})
			n.Column().Style(s.Width(96), s.NoShrink(true)).Children(func() { scheduleCell(next, nextNote, t) })
			n.Row().Style(s.Width(68), s.NoShrink(true), s.Align(s.Center)).Children(func() { scheduleStatus(t, latest) })
		})
	})
	row.OnClick(func() {
		if key != g.selected {
			g.pick(key)
			v.loadScheduleDetail(g, task, source)
			v.bump(v.signals().schedulesRev)
		}
	})
}

func scheduleCell(title, subtitle string, _ *n.Theme) {
	n.Text(title).Style(s.FontSize(12), s.FixedLineHeight(18), s.SingleLine(true), s.Ellipsis("…")).TooltipTruncated()
	n.Text(subtitle).Style(s.FontSize(11), s.FixedLineHeight(16), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Ellipsis("…")).TooltipTruncated()
}

func scheduleNext(task domain.Schedule, online, archived bool) string {
	switch {
	case !online:
		return "设备离线"
	case archived:
		return "工作区已归档"
	case !task.Enabled:
		return "已暂停"
	case task.NextAt.IsZero():
		return "无下一次"
	}
	return scheduleDate(task.NextAt, task.Zone, "01/02 15:04")
}

func scheduleDate(at time.Time, zone, format string) string {
	if zone != "" && zone != "Local" {
		if loc, err := time.LoadLocation(zone); err == nil {
			return at.In(loc).Format(format)
		}
	}
	return at.Local().Format(format)
}

func scheduleRuleLabel(rule domain.ScheduleRule) string {
	switch rule.Kind {
	case "once":
		return "一次"
	case "daily":
		return "每天"
	case "weekly":
		if slices.Equal(rule.Days, []time.Weekday{time.Monday, time.Tuesday, time.Wednesday, time.Thursday, time.Friday}) {
			return "每个工作日"
		}
		days := []string{"日", "一", "二", "三", "四", "五", "六"}
		text := "每周"
		for _, day := range rule.Days {
			if int(day) >= 0 && int(day) < len(days) {
				text += days[day]
			}
		}
		return text
	case "interval":
		if rule.Minutes%60 == 0 {
			return fmt.Sprintf("每 %d 小时", rule.Minutes/60)
		}
		return fmt.Sprintf("每 %d 分钟", rule.Minutes)
	}
	return "—"
}

func scheduleStatus(t *n.Theme, state domain.ScheduleRunState) {
	label, glyph, color := "未运行", scheduleMinusIcon, s.Palette.TextMuted
	switch state {
	case domain.ScheduleQueued:
		label, glyph = "待运行", scheduleClockIcon
	case domain.ScheduleStarting, domain.ScheduleRunning:
		label, glyph, color = "执行中", scheduleClockIcon, s.Palette.Text
	case domain.ScheduleApproval:
		label, glyph = "待处理", attentionIcon
	case domain.ScheduleCompleted:
		label, glyph = "已完成", check
	case domain.ScheduleFailed:
		label, glyph, color = "已失败", attentionIcon, s.Palette.Danger
	case domain.ScheduleInterrupted:
		label, glyph = "已停止", schedulePauseIcon
	case domain.ScheduleMissed:
		label = "已错过"
	case domain.ScheduleUnknown:
		label, glyph = "待核对", attentionIcon
	}
	inlineIconText(glyph, label, n.Font{Family: t.Font, Size: 12, Weight: 400}, statusIconSize, 5, color)
}

func (v *View) scheduleDeleteDialog(t *n.Theme, g *schedulePageState) {
	openSig := v.dialogOpenSignal("schedule-delete")
	n.Watch(func() bool {
		v.signals().schedulesRev.Get()
		return g.confirmDelete
	}, func(on, _ bool) {
		openSig.Set(on)
	})
	n.Watch(openSig.Get, func(on, _ bool) {
		if !on && g.confirmDelete {
			g.confirmDelete = false
			v.bump(v.signals().schedulesRev)
		}
	})
	compactDialog(t, openSig, 380, func(panel n.Element) {
		panel.Key("schedule-delete-dialog").Children(func() {
			task := g.deleteTarget
			compactDialogContent("删除定时任务？", func() {
				n.Text("「" + task.Name + "」将停止触发。已创建的会话保留在工作区。").Style(s.FontSize(13))
			}, func() {
				n.Spacer().Style(s.Grow(1))
				configurationAction("取消").OnClick(func() {
					g.confirmDelete = false
					openSig.Set(false)
					v.bump(v.signals().schedulesRev)
				})
				compactDialogPrimary("删除任务").Label("确认删除任务").OnClick(func() {
					g.confirmDelete = false
					openSig.Set(false)
					v.scheduleCommand(g, scheduleRoute(v.Model, task.DeviceID), "schedule.delete", protocol.ScheduleCommand{ID: task.ID, Revision: task.Revision}, func(_ json.RawMessage) {
						if cache := g.sources[scheduleRoute(v.Model, task.DeviceID).key]; cache != nil {
							cache.tasks = slices.DeleteFunc(cache.tasks, func(row domain.Schedule) bool { return row.ID == task.ID })
						}
						g.pick(scheduleKey{})
					})
				})
			})
		})
	})
}

func decodeSchedule(body json.RawMessage, expected domain.Schedule) (domain.Schedule, error) {
	var saved domain.Schedule
	if err := json.Unmarshal(body, &saved); err != nil {
		return saved, err
	}
	if saved.ID != expected.ID || saved.WorkspaceID != expected.WorkspaceID || saved.DeviceID != expected.DeviceID || saved.Revision != expected.Revision+1 {
		return saved, errors.New("设备返回了无效的保存回执")
	}
	return saved, nil
}
