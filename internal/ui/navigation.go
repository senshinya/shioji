package ui

import (
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"shioji/internal/app"
	"shioji/internal/domain"
	"slices"
	"strings"
	"time"

	n "github.com/egoist/mygo/ui"
)

var navigationPinIcon = designIcon("m16 3 5 5-4 2-3 5-5-5 5-3 2-4ZM9 10l-3 3 5 5 3-3M8 16l-5 5")

type navigationRowKind uint8

const (
	navigationSession navigationRowKind = iota
	navigationWorkspace
	navigationPinnedHeading
	navigationLiveHeading
	navigationNeedsMore
	navigationWorkspaceHeading
	navigationGroup
	navigationEmpty
)

const (
	navigationGroupAttention = "status:attention"
	navigationGroupRunning   = "status:running"
	navigationGroupComplete  = "status:complete"
	navigationGroupRecent    = "status:recent"

	navigationGroupToday     = "time:today"
	navigationGroupYesterday = "time:yesterday"
	navigationGroupEarlier   = "time:earlier"
	navigationGroupUnknown   = "time:unknown"
)

type navigationKey struct {
	kind  navigationRowKind
	ref   app.SessionLocation
	group string
}
type navigationRow struct {
	kind      navigationRowKind
	workspace domain.Workspace
	session   domain.Session
	ref       app.SessionLocation
	groupKey  string
	title     string
	subtitle  string
	dateLabel string
	pinned    bool
	pending   int
	presence  float32
}

func (r navigationRow) key() navigationKey {
	group := ""
	if r.kind == navigationGroup || r.kind == navigationLiveHeading || r.kind == navigationNeedsMore {
		group = r.groupKey
	}
	return navigationKey{r.kind, r.ref, group}
}

const (
	navigationMoveDuration         = 180 * time.Millisecond
	navigationGroupingMoveDuration = 240 * time.Millisecond
	navigationHeaderFadeDuration   = 160 * time.Millisecond
)

type navigationSave struct {
	before, after app.NavigationPreferences
}
type navigationOffset struct {
	from     float32
	started  time.Time
	duration time.Duration
}
type navigationSessionExit struct {
	session                     domain.Session
	pending                     int
	stopping, finishing, unread bool
}
type navigationGeometry struct {
	keys             []navigationKey
	tops             map[navigationKey]float32
	offsets          map[navigationKey]navigationOffset
	bounds           map[navigationKey]n.Rect
	archiveExits     map[app.SessionLocation]navigationSessionExit
	grouping         app.NavigationGrouping
	groupingSwitch   bool
	groupingFadeAt   time.Time
	groupingFadeKeys map[navigationKey]bool
}

func navigationRowHeight(r navigationRow) float32 {
	height := float32(32)
	switch r.kind {
	case navigationPinnedHeading, navigationLiveHeading:
		height = 26
	case navigationNeedsMore:
		height = 26
	case navigationWorkspaceHeading:
		height = 32
	case navigationSession:
		if r.subtitle != "" {
			height = 48
		}
	}
	return height * r.presence
}

func (v *View) navigationGrouping() app.NavigationGrouping {
	return v.persistenceModel().Navigation.EffectiveGrouping()
}

func (v *View) setNavigationGrouping(mode app.NavigationGrouping) {
	if v.navigationGrouping() == mode {
		return
	}
	v.navigationDrag = nil
	v.navigationGeometry.groupingSwitch = true
	v.navigationChange(func(m *app.Model) error { return m.SetNavigationGrouping(mode) })
	for key := range v.navVisibility {
		if strings.HasPrefix(key, "group:") || strings.HasPrefix(key, "group-open:") {
			delete(v.navVisibility, key)
		}
	}
}

func (v *View) navigationSessionStatusGroup(s domain.Session, pending int, stopping, finishing, unread bool) string {
	if stopping {
		pending = 0
	}
	switch {
	case pending > 0:
		return navigationGroupAttention
	case !stopping && (s.Status.Active() || finishing):
		return navigationGroupRunning
	case s.Status == domain.ExecutionCompleted && unread:
		return navigationGroupComplete
	default:
		return navigationGroupRecent
	}
}

func navigationTimeGroupKey(day app.SessionInputDay) string {
	switch day {
	case app.SessionInputToday:
		return navigationGroupToday
	case app.SessionInputYesterday:
		return navigationGroupYesterday
	case app.SessionInputEarlier:
		return navigationGroupEarlier
	default:
		return navigationGroupUnknown
	}
}

func navigationSessionDateLabel(stamp, now time.Time, day app.SessionInputDay) string {
	if day == app.SessionInputUnknown {
		return ""
	}
	local := stamp.In(now.Location())
	format := "15:04"
	if day == app.SessionInputEarlier {
		format = "1月2日"
		if local.Year() != now.Year() {
			format = "2006年1月2日"
		}
	}
	return local.Format(format)
}

func navigationSessionSubtitle(m *app.Model, w domain.Workspace, multiDevice bool) string {
	subtitle := w.Name
	if multiDevice {
		if device := m.DeviceName(w.DeviceID); device != "" {
			if subtitle != "" {
				subtitle += " · " + device
			} else {
				subtitle = device
			}
		}
	}
	return subtitle
}

func (v *View) revealNavigationSession(s domain.Session) {
	v.collapsedWorkspaces[s.WorkspaceID] = false
	if v.collapsedGroups != nil {
		stopping := v.sessionStopInFlight(s.ID)
		finishing := s.Status == domain.ExecutionCompleted && v.sessionOutputAnimating(s.ID)
		unread := v.Model.HasCompletedReply(s.ID)
		delete(v.collapsedGroups, v.navigationSessionStatusGroup(s, v.pendingCount(s.ID), stopping, finishing, unread))
		now := v.frameTime
		if now.IsZero() {
			now = time.Now()
		}
		day := app.InputDay(v.Model.SessionUpdatedAt(s), now.In(time.Local))
		delete(v.collapsedGroups, navigationTimeGroupKey(day))
	}
	v.navReveal = s.ID
}
func (v *View) navigationOffset(c *n.Context, key navigationKey) float32 {
	o, ok := v.navigationGeometry.offsets[key]
	if !ok || c.Preferences().ReduceMotion {
		return 0
	}
	duration := o.duration
	if duration <= 0 {
		duration = navigationMoveDuration
	}
	p := min(1, float32(c.Now().Sub(o.started))/float32(duration))
	if p >= 1 {
		return 0
	}
	c.AnimationFrame()
	return o.from * (1 - n.EaseOut(p))
}

func (v *View) navigationHeaderOpacity(c *n.Context, key navigationKey, presence float32) float32 {
	g := &v.navigationGeometry
	if g.groupingFadeAt.IsZero() || !g.groupingFadeKeys[key] || c.Preferences().ReduceMotion {
		return presence
	}
	p := min(1, float32(c.Now().Sub(g.groupingFadeAt))/float32(navigationHeaderFadeDuration))
	if p >= 1 {
		delete(g.groupingFadeKeys, key)
		if len(g.groupingFadeKeys) == 0 {
			g.groupingFadeAt = time.Time{}
		}
		return presence
	}
	c.AnimationFrame()
	return presence * n.EaseOut(p)
}

// Fixed row heights give content coordinates independently of list virtualization
// and scrolling. Height reveals own their motion; only order changes retarget shifts.
func (v *View) prepareNavigationMotion(c *n.Context, rows []navigationRow) {
	g := &v.navigationGeometry
	grouping := v.navigationPreview().Navigation.EffectiveGrouping()
	switched := g.groupingSwitch || (g.tops != nil && g.grouping != "" && g.grouping != grouping)
	g.groupingSwitch = false
	g.grouping = grouping
	keys := make([]navigationKey, 0, len(rows))
	tops := make(map[navigationKey]float32, len(rows))
	var y float32
	for _, r := range rows {
		key := r.key()
		keys = append(keys, key)
		tops[key] = y
		y += navigationRowHeight(r)
	}
	if g.tops != nil && (switched || !slices.Equal(g.keys, keys)) && !c.Preferences().ReduceMotion {
		duration := navigationMoveDuration
		if switched {
			duration = navigationGroupingMoveDuration
		}
		next := map[navigationKey]navigationOffset{}
		for _, key := range keys {
			if old, ok := g.tops[key]; ok {
				delta := old + v.navigationOffset(c, key) - tops[key]
				if math.Abs(float64(delta)) > .1 {
					next[key] = navigationOffset{from: delta, started: c.Now(), duration: duration}
				}
			}
		}
		g.offsets = next
		if switched {
			fadeKeys := map[navigationKey]bool{}
			for _, key := range keys {
				if key.kind == navigationGroup || key.kind == navigationWorkspace {
					if _, existed := g.tops[key]; !existed {
						fadeKeys[key] = true
					}
				}
			}
			if len(fadeKeys) > 0 {
				g.groupingFadeAt = c.Now()
				g.groupingFadeKeys = fadeKeys
			} else {
				g.groupingFadeAt = time.Time{}
				g.groupingFadeKeys = nil
			}
		}
	}
	if c.Preferences().ReduceMotion {
		g.offsets = nil
		g.groupingFadeAt = time.Time{}
		g.groupingFadeKeys = nil
	}
	g.keys, g.tops = keys, tops
	g.bounds = make(map[navigationKey]n.Rect)
}

func (v *View) navigationChange(change func(*app.Model) error) {
	v = v.splitRoot()
	m := v.Model
	before := m.Navigation.Clone()
	if err := change(m); err != nil {
		m.Error = err.Error()
		return
	}
	if reflect.DeepEqual(before, m.Navigation) {
		return
	}
	if v.Saver != nil {
		if v.navigationSave == nil {
			v.navigationSave = &navigationSave{before: before}
		}
		v.navigationSave.after = m.Navigation.Clone()
	}
}
func (v *View) syncNavigationSave(saved []byte, err error) bool {
	if pending := v.navigationSave; pending != nil && len(saved) > 0 {
		var state struct {
			Navigation app.NavigationPreferences `json:"navigation"`
		}
		if json.Unmarshal(saved, &state) == nil {
			pending.before = state.Navigation.Clone()
			if err == nil && (reflect.DeepEqual(state.Navigation, pending.after) || reflect.DeepEqual(state.Navigation, v.Model.Navigation)) {
				v.navigationSave = nil
			}
		}
	}
	if err != nil && (v.navigationSave != nil || v.navigationSaveError != "") {
		if pending := v.navigationSave; pending != nil {
			v.Model.Navigation = pending.before.Clone()
			v.Model.ObserveNavigation()
			v.navigationSave = nil
		}
		v.navigationSaveError = "无法保存排列：" + err.Error()
		v.Model.Error = v.navigationSaveError
		return true
	}
	if err == nil && v.navigationSaveError != "" {
		if v.Model.Error == v.navigationSaveError {
			v.Model.Error = ""
		}
		v.navigationSaveError = ""
	}

	return false
}
func (v *View) navigationMove(ref app.SessionLocation, delta int) {
	m := v.persistenceModel()
	if !m.SessionPinned(ref) {
		return
	}
	items := slices.DeleteFunc(m.NavigationPins(), func(s domain.Session) bool { return s.Archived })
	at := -1
	for i, s := range items {
		if s.ID == ref.SessionID {
			at = i
			break
		}
	}
	if at < 0 || at+delta < 0 || at+delta >= len(items) {
		return
	}
	before := app.SessionLocation{}
	if delta < 0 {
		before, _ = m.NavigationSessionLocation(items[at-1].ID)
	} else if at+2 < len(items) {
		before, _ = m.NavigationSessionLocation(items[at+2].ID)
	}
	v.navigationChange(func(m *app.Model) error { return m.MoveNavigationSession(ref, before, true) })
}
func (v *View) navigationMenu(menu *n.Menu, s domain.Session, ref app.SessionLocation) {
	m := v.persistenceModel()
	pinned := m.SessionPinned(ref)
	label := "置顶会话"
	if pinned {
		label = "取消置顶"
	}
	if menu.Item(label).Disabled(s.Archived && !pinned).Chosen() {
		v.navigationChange(func(m *app.Model) error { return m.SetSessionPinned(ref, !pinned) })
		if pinned {
			v.showUndoUnpin(s, ref)
		}
	}
	if pinned {
		if menu.Item("上移一位").Disabled(s.Archived).Chosen() {
			v.navigationMove(ref, -1)
		}
		if menu.Item("下移一位").Disabled(s.Archived).Chosen() {
			v.navigationMove(ref, 1)
		}
	}
	menu.Separator()
}
func (v *View) navigationRows(c *n.Context) []navigationRow {
	m := v.navigationPreview()
	grouping := m.Navigation.EffectiveGrouping()
	now := c.Now().In(time.Local)
	if grouping == app.NavigationGroupTime {
		c.After(app.StartOfDay(now).AddDate(0, 0, 1).Sub(now))
	}
	workspaces := m.NavigationWorkspaces()
	byWorkspace := map[string]domain.Workspace{}
	for _, w := range workspaces {
		byWorkspace[w.ID] = w
	}
	sessions := map[app.SessionLocation]domain.Session{}
	presence := map[app.SessionLocation]float32{}
	shown := map[app.SessionLocation]bool{}
	pending := map[string]int{}
	for _, s := range m.Snapshot.Sessions {
		w, ok := byWorkspace[s.WorkspaceID]
		if !ok {
			continue
		}
		ref := app.SessionLocation{DeviceID: w.DeviceID, WorkspaceID: w.ID, SessionID: s.ID}
		sessions[ref] = s
		operation := v.pendingArchiveChange(s.WorkspaceID, s.ID)
		shown[ref] = !w.Archived && !s.Archived && !s.Lineage.IsDelegated() && (operation == nil || !operation.archived)
		presence[ref] = v.navigationPresence(c, "session:"+s.ID, shown[ref])
		if grouping == app.NavigationGroupWorkspace && v.collapsedWorkspaces[w.ID] && shown[ref] {
			pending[w.ID] += v.pendingCount(s.ID)
		}
	}
	for ref := range v.navigationGeometry.archiveExits {
		if shown[ref] || presence[ref] == 0 {
			delete(v.navigationGeometry.archiveExits, ref)
		}
	}
	rows := []navigationRow{}
	pinsVisible := slices.ContainsFunc(m.Navigation.Pinned, func(ref app.SessionLocation) bool { return shown[ref] })
	heading := v.navigationPresence(c, "global-pinned-heading", pinsVisible)
	if heading > 0 || pinsVisible {
		rows = append(rows, navigationRow{kind: navigationPinnedHeading, presence: heading})
	}
	global := map[app.SessionLocation]bool{}
	for _, ref := range m.Navigation.Pinned {
		s, ok := sessions[ref]
		if !ok || global[ref] {
			continue
		}
		w := byWorkspace[s.WorkspaceID]
		if presence[ref] <= 0 {
			continue
		}
		global[ref] = true
		rows = append(rows, navigationRow{kind: navigationSession, workspace: w, session: s, ref: ref, pinned: true, presence: presence[ref]})
	}
	rows = append(rows, navigationRow{kind: navigationWorkspaceHeading, presence: 1})
	c.After(app.StartOfDay(now).AddDate(0, 0, 1).Sub(now))

	type flatItem struct {
		row       navigationRow
		updatedAt time.Time
		day       app.SessionInputDay
		pending   bool
	}
	var attentionItems []flatItem
	var runningItems []flatItem
	var todayItems []flatItem
	var yesterdayItems []flatItem
	var earlierItems []flatItem

	for _, w := range workspaces {
		if w.Archived {
			continue
		}
		if v.sidebarDeviceFilter != "" {
			if wsID, ok := strings.CutPrefix(v.sidebarDeviceFilter, "ws:"); ok {
				if w.ID != wsID {
					continue
				}
			} else if w.DeviceID != v.sidebarDeviceFilter {
				continue
			}
		}
		for _, s := range m.NavigationSessions(w) {
			ref := app.SessionLocation{DeviceID: w.DeviceID, WorkspaceID: w.ID, SessionID: s.ID}
			if global[ref] || presence[ref] <= 0 {
				continue
			}
			updatedAt := m.SessionUpdatedAt(s)
			stopping := v.sessionStopInFlight(s.ID)
			status := s.Status
			finishing := status == domain.ExecutionCompleted && v.sessionOutputAnimating(s.ID)
			pCount := v.pendingCount(s.ID)
			unread := m.SessionHasUnreadCompletion(s)
			if exit, ok := v.navigationGeometry.archiveExits[ref]; ok {
				status, pCount, stopping, finishing, unread = exit.session.Status, exit.pending, exit.stopping, exit.finishing, exit.unread
			}
			if stopping {
				pCount = 0
			}
			item := flatItem{
				row: navigationRow{
					kind:      navigationSession,
					workspace: w,
					session:   s,
					ref:       ref,
					dateLabel: navigationSessionCompactTime(updatedAt, now),
					presence:  presence[ref],
				},
				updatedAt: updatedAt,
				day:       app.InputDay(updatedAt, now),
				pending:   pCount > 0,
			}
			switch {
			case pCount > 0:
				item.row.groupKey = "live:attention"
				attentionItems = append(attentionItems, item)
			case !stopping && (status.Active() || finishing):
				item.row.groupKey = "live:running"
				runningItems = append(runningItems, item)
			case !stopping && unread:
				item.row.groupKey = "live:attention"
				attentionItems = append(attentionItems, item)
			default:
				switch item.day {
				case app.SessionInputToday:
					item.row.groupKey = navigationGroupToday
					todayItems = append(todayItems, item)
				case app.SessionInputYesterday:
					item.row.groupKey = navigationGroupYesterday
					yesterdayItems = append(yesterdayItems, item)
				default:
					item.row.groupKey = navigationGroupEarlier
					earlierItems = append(earlierItems, item)
				}
			}
		}
	}

	sortNewest := func(items []flatItem) {
		slices.SortStableFunc(items, func(a, b flatItem) int {
			return b.updatedAt.Compare(a.updatedAt)
		})
	}
	slices.SortStableFunc(attentionItems, func(a, b flatItem) int {
		if a.pending != b.pending {
			if a.pending {
				return -1
			}
			return 1
		}
		return b.updatedAt.Compare(a.updatedAt)
	})
	sortNewest(runningItems)
	sortNewest(todayItems)
	sortNewest(yesterdayItems)
	sortNewest(earlierItems)

	// The last departing row and its section heading share the same height reveal.
	sectionPresence := func(items []flatItem) float32 {
		var progress float32
		for _, item := range items {
			progress = max(progress, item.row.presence)
		}
		return progress
	}
	if len(attentionItems) > 0 {
		rows = append(rows, navigationRow{
			kind:     navigationLiveHeading,
			groupKey: "live:attention",
			title:    "待我处理",
			pending:  len(attentionItems),
			presence: sectionPresence(attentionItems),
		})
		limit := len(attentionItems)
		if !v.sidebarNeedsExpanded && limit > sidebarNeedsPreviewCap {
			limit = sidebarNeedsPreviewCap
		}
		for _, it := range attentionItems[:limit] {
			rows = append(rows, it.row)
		}
		if len(attentionItems) > sidebarNeedsPreviewCap {
			label := fmt.Sprintf("展开其余 %d 项", len(attentionItems)-sidebarNeedsPreviewCap)
			if v.sidebarNeedsExpanded {
				label = "收起"
			}
			rows = append(rows, navigationRow{
				kind:     navigationNeedsMore,
				groupKey: "live:attention-more",
				title:    label,
				presence: 1,
			})
		}
	}
	if len(runningItems) > 0 {
		rows = append(rows, navigationRow{
			kind:     navigationLiveHeading,
			groupKey: "live:running",
			title:    "进行中",
			pending:  len(runningItems),
			presence: sectionPresence(runningItems),
		})
		limit := len(runningItems)
		if !v.sidebarRunningExpanded && limit > sidebarNeedsPreviewCap {
			limit = sidebarNeedsPreviewCap
		}
		for _, it := range runningItems[:limit] {
			rows = append(rows, it.row)
		}
		if len(runningItems) > sidebarNeedsPreviewCap {
			label := fmt.Sprintf("展开其余 %d 项", len(runningItems)-sidebarNeedsPreviewCap)
			if v.sidebarRunningExpanded {
				label = "收起"
			}
			rows = append(rows, navigationRow{
				kind:     navigationNeedsMore,
				groupKey: "live:running-more",
				title:    label,
				presence: 1,
			})
		}
	}
	appendDaySection := func(key, title string, items []flatItem) {
		if len(items) == 0 {
			return
		}
		rows = append(rows, navigationRow{
			kind:     navigationLiveHeading,
			groupKey: key,
			title:    title,
			presence: sectionPresence(items),
		})
		if v.collapsedGroups[key] {
			return
		}
		for _, it := range items {
			rows = append(rows, it.row)
		}
	}
	appendDaySection(navigationGroupToday, "今天", todayItems)
	appendDaySection(navigationGroupYesterday, "昨天", yesterdayItems)
	appendDaySection(navigationGroupEarlier, "更早", earlierItems)

	if len(attentionItems) == 0 && len(runningItems) == 0 && len(todayItems) == 0 && len(yesterdayItems) == 0 && len(earlierItems) == 0 && len(global) == 0 {
		rows = append(rows, navigationRow{kind: navigationEmpty, title: "暂无会话", presence: 1})
	}
	return rows
}

func navigationSidebarWidth(width float32) float32 {
	if width <= 980 {
		return 224
	}
	if width <= 1160 {
		return 236
	}
	return 256
}

func (v *View) sidebarFixedControls(c *n.Context, t *n.Theme, viewportWidth float32) {
	left, gap, _ := v.sidebarFixedControlsMetrics(viewportWidth)
	toggleLabel := "收起侧栏"
	if v.splitRoot().Model.SidebarCollapsed {
		toggleLabel = "展开侧栏"
	}
	n.Row(c.Key("sidebar-fixed-controls")).Absolute().Left(left).Top(mainWindowTopInset).Height(sidebarTitlebarHeight).Gap(gap).AlignItems(n.Center).Children(func() {
		if iconButton(c.Key("sidebar-toggle"), leftSidebarIcon, toggleLabel).Clicked() {
			v.toggleSidebarCollapsed()
		}
		if iconButton(c.Key("nav-back"), navBackIcon, "后退").Disabled(!v.canNavigateBack()).Clicked() {
			v.navigateHistory(-1)
		}
		if iconButton(c.Key("nav-forward"), navForwardIcon, "前进").Disabled(!v.canNavigateForward()).Clicked() {
			v.navigateHistory(1)
		}
	})
}

func (v *View) sidebar(c *n.Context, t *n.Theme, width float32) {
	m := v.Model
	color := t.Surface
	if t.Dark {
		color = n.Hex("#161616")
	}
	if width <= 1 {
		return
	}
	viewportWidth, _ := c.Size()
	maxW := min(sidebarMaxWidth, max(sidebarMinWidth, viewportWidth-420))
	n.Column(c.Key("sidebar-shell")).Width(width).FillHeight().Shrink(0).Clip().Background(color).BorderWidth(0, 1, 0, 0).BorderColor(t.Border).Children(func() {
		// Inner container fills the exact space inside the 1px right border and keeps
		// the expanded layout width stable during collapse/expand so sidebar controls
		// (e.g. search) never slide left into the stationary toggle/back/forward group.
		contentW := max(width-1, v.resolvedExpandedSidebarWidth(viewportWidth)-1)
		card := n.Column(c).Width(contentW).FillHeight()
		card.Children(func() {
			_, titleGap, _ := v.sidebarFixedControlsMetrics(viewportWidth)
			n.Column(c.Key("nav-top")).FillWidth().Padding(mainWindowTopInset, sidebarListTrailingInset, 4, sidebarLeadingInset).Gap(4).DragWindow().Children(func() {
				// Compact macOS titlebar row: shares mainWindowTopInset (8 DIP, centerY=22) with
				// WindowTrafficLightPosition ({X:16, Y:16}, right edge X=68), the conversation
				// toolbar, and the right inspector header; right edge aligns with list rows.
				// Toggle/back/forward live in sidebarFixedControls so they stay completely
				// stationary across sidebar collapse and expand.
				n.Row(c).FillWidth().Height(sidebarTitlebarHeight).AlignItems(n.Center).DragWindow().Children(func() {
					n.Spacer(c).Grow(1)
					n.Row(c).Gap(titleGap).AlignItems(n.Center).Children(func() {
						v.searchControl(c, t)
						composeBtn := iconButton(c.Key("new-session"), composeSessionIcon, "新建会话")
						if m.SessionID == "" && !v.devices && !v.schedulePageOpen() && (v.archive == nil || !v.archive.open) {
							composeBtn.Background(t.SurfacePressed).TextColor(t.Text)
						}
						if composeBtn.Clicked() {
							v.home()
						}
					})
				})
			})
			rows := v.navigationRows(c)
			v.lastVisibleSessions = v.lastVisibleSessions[:0]
			for i := range rows {
				if rows[i].kind == navigationSession {
					if rows[i].presence > 0 && !rows[i].session.Archived {
						v.lastVisibleSessions = append(v.lastVisibleSessions, rows[i].ref)
					}
					rows[i].presence = min(rows[i].presence, v.sessionEntryProgress(c, rows[i].session.ID, false))
				}
			}
			v.prepareNavigationMotion(c, rows)
			v.nav.Key = func(i int) any { return rows[i].key() }
			v.nav.KeepOffset = true
			if v.navReveal != "" {
				for i, row := range rows {
					if row.kind == navigationSession && row.session.ID == v.navReveal {
						v.nav.ScrollIntoView(i)
						v.navReveal = ""
						break
					}
				}
			}
			v.nav.Reveals = v.nav.Reveals[:0]
			for i, r := range rows {
				if r.presence < 1 {
					v.nav.Reveals = append(v.nav.Reveals, n.ListReveal{
						First:      i,
						End:        i + 1,
						Progress:   r.presence,
						LayoutOnly: v.navigationOffset(c, r.key()) != 0,
					})
				}
			}
			list := n.List(c, &v.nav, len(rows), func(i int) {
				r := rows[i]
				box := n.Column(c.Key("navigation-row-bounds")).FillWidth()
				if bounds := box.LayoutBounds(); bounds.H > 0 {
					v.navigationGeometry.bounds[r.key()] = bounds
				}
				box.Children(func() { v.navigationRow(c, t, r) })
			}).Grow(1).FillHeight().Margin(0, 0, 8, sidebarLeadingInset).
				Padding(0, sidebarTrailingInset, 0, 0).ScrollbarInsets(4, 1, 4, 0).
				Label("工作区与会话").TrackScroll(&v.navigationScroll)
			v.navigationListGestures(c, list, rows)
			v.quickFooter(c, t)
			available := card.LayoutBounds().H
			if available == 0 {
				_, available = c.Size()
			}
			v.quickPanel(c, t, color, available)
		})
		// Draggable right-edge resize splitter, kept clear of the list scrollbar gutter.
		grip := n.Column(c.Key("sidebar-resize")).Absolute().Right(0).Top(0).Bottom(0).Width(4).Cursor(n.CursorResizeEW).Focusable().Role(n.RoleSplitter).Label("调整左侧栏宽度")
		dx, _, held := grip.Dragged()
		v.splitRoot().resizingSidebar = held
		change := float32(0)
		if held {
			change = dx
		}
		if grip.Shortcut(0, n.KeyLeft) {
			change = -10
		}
		if grip.Shortcut(0, n.KeyRight) {
			change = 10
		}
		if change != 0 {
			base := m.SidebarWidth
			if base <= 0 {
				base = width
			}
			m.SidebarWidth = min(max(base+change, sidebarMinWidth), maxW)
			c.AnimationFrame()
		}
		if v.quickUI().selected != "" && v.portForward == nil {
			if card.PressedOutside() {
				v.quickUI().selected = ""
				v.quickUI().quotaPickerOpen = false
				v.stopQuotaTimers()
			}
			if c.Shortcut(0, n.KeyEscape) {
				if v.quickUI().selected == "quota" && v.quickUI().quotaPickerOpen {
					v.quickUI().quotaPickerOpen = false
				} else {
					v.quickUI().focus = v.quickUI().selected
					v.quickUI().selected = ""
					v.stopQuotaTimers()
				}
			}
		}
	})
}
func (v *View) navigationRow(c *n.Context, t *n.Theme, r navigationRow) {
	m := v.Model
	shift := n.Translation(0, v.navigationOffset(c, r.key()))
	switch r.kind {
	case navigationPinnedHeading:
		n.Row(c).Height(26).Padding(6, sidebarMetadataInset, 0, sidebarHeadingInset).Opacity(r.presence).Children(func() { n.Text(c, "置顶").FontSize(11).FixedLineHeight(16).TextColor(t.TextMuted) })
	case navigationLiveHeading:
		collapsible := r.groupKey == navigationGroupToday || r.groupKey == navigationGroupYesterday || r.groupKey == navigationGroupEarlier
		n.Row(c).Height(26).Padding(6, sidebarMetadataInset, 0, sidebarHeadingInset).AlignItems(n.Center).Opacity(r.presence).Transform(shift).Children(func() {
			if collapsible {
				collapsed := v.collapsedGroups[r.groupKey]
				btn := control(c.Key("day-head:"+r.groupKey), 4).Height(20).PaddingX(2).MarginStart(-2).Label("分区：" + r.title).Expanded(!collapsed).Children(func() {
					n.Row(c).Gap(4).AlignItems(n.Center).Children(func() {
						n.Text(c, r.title).FontSize(11).FixedLineHeight(16).TextColor(t.TextMuted)
						angle := float32(0)
						if collapsed {
							angle = -90
						}
						n.Icon(c, disclosureDown).Size(9, 9).TextColor(t.TextMuted.Alpha(.7)).Transform(n.Rotation(angle)).Role(n.RoleNone)
					})
				})
				if btn.Clicked() {
					v.collapsedGroups[r.groupKey] = !collapsed
				}
				n.Spacer(c).Grow(1)
			} else {
				n.Text(c, r.title).FontSize(11).FixedLineHeight(16).TextColor(t.TextMuted).Label("分区：" + r.title).Grow(1)
			}
			if r.pending > 0 {
				n.Text(c, fmt.Sprint(r.pending)).Font("Menlo").FontSize(11).FontFeatures("tnum").TextColor(t.TextMuted.Alpha(.75)).Label("分区计数：" + r.title)
			}
		})
	case navigationNeedsMore:
		// Session row titles start at leftInset(6) + marker(16) + gap(7) = 29 DIP;
		// align button text to exact 29 DIP (23 outer + 6 inner padding).
		n.Row(c).Height(26).Padding(0, sidebarMetadataInset, 0, 23).AlignItems(n.Center).Opacity(r.presence).Transform(shift).Children(func() {
			if control(c.Key("more:"+r.groupKey), 6).Height(22).PaddingX(6).Label(r.title).Children(func() {
				n.Text(c, r.title).FontSize(11).FixedLineHeight(16).TextColor(t.TextMuted)
			}).Clicked() {
				if r.groupKey == "live:running-more" {
					v.sidebarRunningExpanded = !v.sidebarRunningExpanded
				} else {
					v.sidebarNeedsExpanded = !v.sidebarNeedsExpanded
				}
			}
		})
	case navigationWorkspaceHeading:
		var deviceIDs []string
		seenDev := map[string]bool{}
		var activeWorkspaces []domain.Workspace
		for _, w := range m.Snapshot.Workspaces {
			if w.Archived {
				continue
			}
			activeWorkspaces = append(activeWorkspaces, w)
			if w.DeviceID != "" && !seenDev[w.DeviceID] {
				seenDev[w.DeviceID] = true
				deviceIDs = append(deviceIDs, w.DeviceID)
			}
		}
		n.Row(c).Height(32).Padding(4, 0, 0, 0).Gap(2).AlignItems(n.Center).Transform(shift).Children(func() {
			label := "全部设备"
			if wsID, ok := strings.CutPrefix(v.sidebarDeviceFilter, "ws:"); ok {
				for _, w := range activeWorkspaces {
					if w.ID == wsID {
						label = w.Name
						break
					}
				}
			} else if v.sidebarDeviceFilter != "" {
				label = m.DeviceName(v.sidebarDeviceFilter)
			}
			scopeFont := n.Font{Family: t.Font, Size: 12, Weight: 500}
			scopeBtn := control(c.Key("device-filter"), 6).Height(toolbarActionSize).PaddingX(6).MinWidth(0).Shrink(1).Label("筛选范围：" + label).Children(func() {
				n.Row(c).Gap(7).AlignItems(n.Baseline).MinWidth(0).Children(func() {
					inlineSymbol(c, quickDeviceIcon, label, scopeFont, 14, t.TextMuted).Width(16).TextAlign(n.Center).Role(n.RoleNone)
					n.Row(c).Gap(4).AlignItems(n.Baseline).MinWidth(0).Shrink(1).Children(func() {
						n.Text(c, label).FontSize(12).FontWeight(500).FixedLineHeight(18).TextColor(t.Text).SingleLine().MinWidth(0).Shrink(1).Ellipsis("…")
						inlineSymbol(c, disclosureDown, label, scopeFont, 10, t.TextMuted).Role(n.RoleNone)
					})
				})
			})
			scopeBtn.Menu(func(menu *n.Menu) {
				if menu.Item("全部设备").Checked(v.sidebarDeviceFilter == "").Chosen() {
					v.sidebarDeviceFilter = ""
				}
				if len(deviceIDs) > 1 {
					menu.Separator()
					for _, did := range deviceIDs {
						if menu.Item(m.DeviceName(did)).Checked(v.sidebarDeviceFilter == did).Chosen() {
							v.sidebarDeviceFilter = did
						}
					}
				}
				if len(activeWorkspaces) > 0 {
					menu.Separator()
					for _, w := range activeWorkspaces {
						w := w
						if menu.Item(w.Name).Checked(v.sidebarDeviceFilter == "ws:"+w.ID).Chosen() {
							v.sidebarDeviceFilter = "ws:" + w.ID
						}
					}
				}
			})
			n.Spacer(c).Grow(1)
			schedBtn := iconButton(c.Key("workspace-schedules"), scheduleClockIcon, "定时任务")
			if v.schedulePageOpen() {
				schedBtn.Background(t.SurfacePressed).TextColor(t.Text)
			}
			if schedBtn.Clicked() {
				v.openSchedulePage()
			}
			archiveBtn := iconButton(c.Key("workspace-archive"), archiveBoxIcon, "归档")
			if v.archive != nil && v.archive.open {
				archiveBtn.Background(t.SurfacePressed).TextColor(t.Text)
			}
			if archiveBtn.Clicked() {
				v.openArchive()
			}
		})
	case navigationGroup:
		expanded := !v.collapsedGroups[r.groupKey]
		description := ""
		if r.pending > 0 {
			description = fmt.Sprintf("%d 项待处理", r.pending)
		}
		n.Row(c).Height(30).Gap(3).AlignItems(n.Center).Opacity(v.navigationHeaderOpacity(c, r.key(), r.presence)).Transform(shift).Children(func() {
			if control(c.Key("group:" + r.groupKey)).Height(24).Grow(1).MinWidth(0).Gap(3).PaddingEnd(sidebarMetadataInset).Justify(n.Start).Label("分组：" + r.title).Description(description).Expanded(expanded).Children(func() {
				n.Row(c).Grow(1).MinWidth(0).Gap(sidebarIconLabelGap).AlignItems(n.Baseline).Children(func() {
					angle := float32(0)
					if !expanded {
						angle = -90
					}
					inlineSymbol(c, disclosureDown, r.title, n.Font{Family: t.Font, Size: 12, Weight: 500}, 11, t.TextMuted, angle).Width(sidebarIconColumnWidth).TextAlign(n.Center)
					n.Text(c, r.title).SingleLine().Grow(1).MinWidth(0).Ellipsis("…").TooltipWhenTruncated(r.title).FontSize(12).FontWeight(500).FixedLineHeight(20)
				})
				if r.pending > 0 {
					n.Text(c, fmt.Sprint(r.pending)).Font("Menlo").FontSize(11).Width(16).Shrink(0).TextAlign(n.End).
						TextColor(t.Warning).Label("分组待处理：" + r.groupKey)
				}
			}).Clicked() {
				v.collapsedGroups[r.groupKey] = expanded
			}
		})
	case navigationEmpty:
		n.Row(c).Height(30).Padding(0, sidebarMetadataInset, 0, sidebarHeadingInset).AlignItems(n.Center).Opacity(r.presence).Children(func() {
			n.Text(c, r.title).FontSize(12).FixedLineHeight(20).TextColor(t.TextMuted)
		})
	case navigationWorkspace:
		w := r.workspace
		expanded := !v.collapsedWorkspaces[w.ID]
		description := m.DeviceName(w.DeviceID)
		if r.pending > 0 {
			description += fmt.Sprintf("，%d 项待处理", r.pending)
		}
		group := n.Row(c).Height(30).Gap(3).AlignItems(n.Center).Opacity(v.navigationHeaderOpacity(c, r.key(), r.presence)).Transform(shift)
		v.navigationDragSource(c, group, r)
		group.Children(func() {
			if control(c.Key("workspace:" + w.ID)).Height(24).Grow(1).MinWidth(0).Gap(3).PaddingEnd(sidebarMetadataInset).Justify(n.Start).Label(w.Name).Description(description).Expanded(expanded).Children(func() {
				n.Row(c).Grow(1).MinWidth(0).Gap(sidebarIconLabelGap).AlignItems(n.Baseline).Children(func() {
					angle := float32(0)
					if v.collapsedWorkspaces[w.ID] {
						angle = -90
					}
					inlineSymbol(c, disclosureDown, w.Name, n.Font{Family: t.Font, Size: 12, Weight: 500}, 11, t.TextMuted, angle).Width(sidebarIconColumnWidth).TextAlign(n.Center)
					n.Text(c, w.Name).SingleLine().Grow(1).MinWidth(0).Ellipsis("…").FontSize(12).FontWeight(500).FixedLineHeight(20).TooltipWhenTruncated(w.Name)
				})
				n.Text(c, m.DeviceName(w.DeviceID)).FontSize(11).TextColor(t.TextMuted).PaddingStart(sidebarMetadataInset)
				if operation := v.pendingArchiveChange(w.ID, ""); operation != nil {
					n.Text(c.Key("archive-pending"), operation.label()).FontSize(11).TextColor(t.TextMuted).SingleLine()
				}
				if r.pending > 0 {
					n.Text(c, fmt.Sprint(r.pending)).Font("Menlo").FontSize(11).Width(16).Shrink(0).TextAlign(n.End).
						TextColor(t.Warning).Label("工作区待处理：" + w.ID)
				}
			}).ContextMenu(func(menu *n.Menu) { v.workspaceMenu(menu, w) }).Clicked() {
				v.collapsedWorkspaces[w.ID] = !v.collapsedWorkspaces[w.ID]
			}
		})
	case navigationSession:
		v.navigationSessionRow(c, t, r)
	}
}
func (v *View) navigationSessionRow(c *n.Context, t *n.Theme, r navigationRow) {
	m, s := v.Model, r.session
	operation := v.pendingArchiveChange(s.WorkspaceID, s.ID)
	archiving := operation != nil && operation.archived
	collapsing := !r.pinned && (v.navigationGrouping() == app.NavigationGroupWorkspace && v.collapsedWorkspaces[r.workspace.ID] || r.groupKey != "" && v.collapsedGroups[r.groupKey])
	leaving := s.Archived || archiving || collapsing
	pending := v.pendingCount(s.ID)
	stopping := v.sessionStopInFlight(s.ID)
	finishing := s.Status == "completed" && v.sessionOutputAnimating(s.ID)
	unread := m.SessionHasUnreadCompletion(s)
	if leaving {
		g := &v.navigationGeometry
		if exit, ok := g.archiveExits[r.ref]; ok {
			s, pending, stopping, finishing, unread = exit.session, exit.pending, exit.stopping, exit.finishing, exit.unread
			archiving = true
		} else if archiving {
			// The catalog can arrive while this row is still fading out.
			if g.archiveExits == nil {
				g.archiveExits = make(map[app.SessionLocation]navigationSessionExit)
			}
			g.archiveExits[r.ref] = navigationSessionExit{s, pending, stopping, finishing, unread}
		}
	}
	archiveOpen := v.archive != nil && v.archive.open
	focusedID := v.focusedSessionID()
	selected := !archiveOpen && !v.schedulePageOpen() && !v.devices && v.workspaceEditor == nil && s.ID == focusedID
	if !selected && !archiveOpen && !v.schedulePageOpen() && !v.devices && v.workspaceEditor == nil && focusedID != "" {
		// While viewing a delegated child (which stays hidden from top-level sidebar
		// rows), keep its owning parent row highlighted for clear orientation.
		for _, cur := range m.Snapshot.Sessions {
			if cur.ID == focusedID && cur.Lineage.IsDelegated() && cur.Lineage.ParentSessionID == s.ID {
				selected = true
				break
			}
		}
	}
	if finishing {
		c.AnimationFrame()
	}
	shown := s
	if stopping {
		shown.Status = domain.ExecutionInterrupted
		pending = 0
	}
	stopLabel := "已停止"
	if stopping && v.pendingToolStop(s.ID) != nil {
		stopLabel = "正在停止"
	}
	description := sessionNavigationDescription(shown, pending, selected, finishing, stopLabel)
	if r.subtitle != "" {
		description = r.subtitle + "，" + description
	}
	if r.dateLabel != "" {
		description += "，" + r.dateLabel
	}
	leftInset, gap := float32(6), float32(7)
	rowHeight := float32(30)
	if r.subtitle != "" {
		rowHeight = 46
	}
	row := control(c, 8).FillWidth().Height(rowHeight).MarginY(1).Padding(4, 0, 4, leftInset).Radius(8).Label(s.Title).Description(description).Disabled(leaving)
	shift := v.navigationOffset(c, r.key())
	row.Transform(n.Translation(0, shift))
	if p := min(r.presence, v.sessionEntryProgress(c, s.ID, false)); p < 1 {
		row.Opacity(p).Transform(n.Translation(-6*(1-p), shift))
	}
	rowBg := t.Surface
	if t.Dark {
		rowBg = n.Hex("#161616")
	}
	if selected {
		row.Background(t.SurfacePressed)
		rowBg = t.SurfacePressed
	}
	moving := !leaving && v.navigationDragSource(c, row, r)
	row.ContextMenu(func(menu *n.Menu) { v.sessionMenu(menu, s, r.ref) })
	const markerSize = 16
	muted := v.persistenceModel().SessionMuted(s.ID)
	active := shown.Status.Active() || finishing
	failed := s.Status == domain.ExecutionFailed
	renderPrimaryLine := func() {
		n.Row(c).FillWidth().Gap(gap).AlignItems(n.Baseline).Children(func() {
			font := n.Font{Family: t.Font, Size: 13}
			if s.ReadOnlyHistory() {
				inlineSymbol(c, modelEye, s.Title, font, 14, t.TextMuted).Width(markerSize).TextAlign(n.Center).Label("只读会话：" + s.ID).Tooltip("只读会话")
			} else {
				v.renderSessionHarnessMarker(c, t, s, font, pending, active, unread, failed, stopping, selected, stopLabel, rowBg)
			}
			color := t.TextMuted
			if selected || (s.Status == domain.ExecutionCompleted && unread) || pending > 0 || active {
				color = t.Text
			}
			titleGenerating := v.sessionTitleGenerating(s)
			animation := motionAnimation(c, 160*time.Millisecond)
			title := n.Text(c, s.Title).SingleLine().Grow(1).MinWidth(0).FontSize(13).FixedLineHeight(20).ContentTransition(n.ContentTransition{Animation: &animation}).TextColor(color)
			if titleGenerating {
				title.Tooltip("正在重新生成标题…")
				shimmer(c, title, t.TextMuted, t.Text, v.sessionTitleRegenStarted(s.ID))
				serviceSpinner(c.Key("title-regen"), s.Title, font, t.TextMuted).Label("正在重新生成标题").Tooltip("正在重新生成标题…")
			} else {
				title.TooltipWhenTruncated(s.Title)
			}
			if archiving {
				n.Text(c.Key("archive-pending"), "正在归档").FontSize(11).FixedLineHeight(20).TextColor(t.TextMuted).SingleLine()
			}
			// Match the title's visible glyph center while retaining a 28px hit area.
			top := (float32(20)-28)/2 - inlineCenterOffset(s.Title, font)
			moreTarget := float32(1)
			if moving || !row.Hovered() && !row.FocusWithin() && !row.MenuOpen() {
				moreTarget = 0
			}
			trailingText := r.dateLabel
			trailingColor := t.TextMuted
			var liveElapsedSince time.Time
			hasLiveElapsed := false
			if !archiving && v.navigationGrouping() != app.NavigationGroupTime {
				switch {
				case pending > 0:
					trailingText = "待确认"
					trailingColor = t.Warning
					if !t.Dark {
						trailingColor = n.Hex("#92400e")
					}
				case active:
					if since, ok := v.sessionElapsedStart(s); ok {
						liveElapsedSince = since
						hasLiveElapsed = true
						trailingText = ""
					}
				case failed:
					trailingText = "失败"
					trailingColor = t.Danger
				}
			}
			if !archiving && (trailingText != "" || hasLiveElapsed || muted) {
				meta := n.Row(c.Key("row-meta")).Gap(4).AlignItems(n.Center).PaddingEnd(sidebarMetadataInset).Shrink(0)
				meta.Opacity(meta.AnimateTo("meta-opacity", 1-moreTarget, motionAnimation(c, 120*time.Millisecond)))
				meta.Children(func() {
					if muted {
						n.Icon(c.Key("muted-icon"), bellOffIcon).Size(12, 12).TextColor(t.TextMuted.Alpha(.7)).Tooltip("已静音通知").Role(n.RoleNone)
					}
					if hasLiveElapsed {
						renderSidebarElapsedClock(c, t, liveElapsedSince, trailingColor)
					} else if trailingText != "" {
						n.Text(c.Key("date-label"), trailingText).FontSize(11).FontFeatures("tnum").FixedLineHeight(20).TextAlign(n.End).SingleLine().TextColor(trailingColor)
					}
				})
				more := iconButton(c.Key("actions"), moreActionsIcon, "会话菜单："+s.Title).Absolute().Right(0).Top(top).Size(28, 28).Disabled(leaving).Menu(func(menu *n.Menu) { v.sessionMenu(menu, s, r.ref) })
				more.Opacity(more.AnimateTo("actions-opacity", moreTarget, motionAnimation(c, 120*time.Millisecond)))
			} else {
				// The action slot has no text baseline when the pin is hidden. Keep
				// it out of baseline alignment so its bottom cannot lower the title.
				n.Column(c).Width(28).Height(20).AlignSelf(n.Center).Children(func() {
					if r.pinned && !moving && !row.Hovered() && !row.FocusWithin() && !row.MenuOpen() {
						inlineSymbol(c.Key("pin-mark"), navigationPinIcon, s.Title, font, 13, t.TextMuted).Width(28).TextAlign(n.Center).Transition(fadeMotion(c, 120*time.Millisecond))
					}
					more := iconButton(c.Key("actions"), moreActionsIcon, "会话菜单："+s.Title).Absolute().Top(top).Size(28, 28).Disabled(leaving).Menu(func(menu *n.Menu) { v.sessionMenu(menu, s, r.ref) })
					more.Opacity(more.AnimateTo("actions-opacity", moreTarget, motionAnimation(c, 120*time.Millisecond)))
				})
			}
		})
	}
	row.Children(func() {
		if r.subtitle == "" {
			renderPrimaryLine()
			return
		}
		n.Column(c).FillWidth().Children(func() {
			renderPrimaryLine()
			n.Text(c.Key("session-subtitle"), r.subtitle).SingleLine().FillWidth().MinWidth(0).Padding(0, sidebarMetadataInset, 0, markerSize+gap).FontSize(11).FixedLineHeight(16).TextColor(t.TextMuted).TooltipWhenTruncated(r.subtitle)
		})
	})
	if row.FocusWithin() && r.pinned {
		if c.Shortcut(n.Alt, n.KeyUp) {
			v.navigationMove(r.ref, -1)
		}
		if c.Shortcut(n.Alt, n.KeyDown) {
			v.navigationMove(r.ref, 1)
		}
	}
	if v.canManage(m.WorkspaceConnection(s.WorkspaceID)) && (row.DoubleClicked() || row.Focused() && c.Shortcut(0, n.KeyF2)) {
		v.rename = &sessionRename{Session: s, Title: s.Title, Connection: m.WorkspaceConnection(s.WorkspaceID), Open: true}
	}
	if row.Clicked() {
		row.Focus()
		v.workspaceEditor = nil
		v.skillReturn = nil
		if archiveOpen {
			v.closeArchive()
			if s.ID == v.focusedSessionID() {
				v.readCompletedReply(s.ID)
				return
			}
		}
		v.navigateSession(s.ID, s.WorkspaceID)
		v.devices = false
	}
}

func sessionNavigationDescription(s domain.Session, pending int, selected, finishing bool, stopLabel string) string {
	status := "已暂停"
	switch {
	case s.ReadOnlyHistory():
		status = "只读会话"
	case pending > 0:
		status = fmt.Sprintf("%d 项待处理", pending)
	case s.Status.Active() || finishing:
		status = "正在执行"
	case s.Status == domain.ExecutionCompleted:
		status = "已完成"
	case s.Status == domain.ExecutionInterrupted || s.Status == domain.ExecutionAbandoned:
		status = stopLabel
	case s.Status == domain.ExecutionFailed:
		status = "执行失败"
	case s.Status == domain.ExecutionUnknown:
		status = "执行状态待核实"
	}
	if selected {
		status = "已选中，" + status
	}
	return status
}
