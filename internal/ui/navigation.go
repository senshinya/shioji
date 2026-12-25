package ui

import (
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
)

var navigationPinIcon = designIcon("m16 3 5 5-4 2-3 5-5-5 5-3 2-4ZM9 10l-3 3 5 5 3-3M8 16l-5 5")
var colorSidebarSurface = style.LightDark(style.Hex("#f4f4f4"), style.Hex("#161616"))
var colorSidebarPendingWarn = style.LightDark(style.Hex("#92400e"), style.Hex("#ff9f0a"))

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

// List remounts a row when its item changes. Keep the live session,
// its activity group and its reveal progress out of that comparison.
type navRow struct {
	key                                        navigationKey
	title, subtitle, dateLabel, harness, epoch string
	pending                                    int
	pinned, leaving, readOnly, generating      bool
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

type navigationSessionExit struct {
	session                     domain.Session
	pending                     int
	stopping, finishing, unread bool
}

type navigationGeometry struct {
	keys             []navigationKey
	tops             map[navigationKey]float32
	offsets          map[navigationKey]float32
	moveStarted      time.Time
	moveDuration     time.Duration
	remaining        float32
	mounted          map[navigationKey]n.Element
	archiveExits     map[app.SessionLocation]navigationSessionExit
	grouping         app.NavigationGrouping
	groupingSwitch   bool
	groupingFadeAt   time.Time
	groupingFadeKeys map[navigationKey]bool
	motionTick       *n.Signal[uint64]
	opening          *n.Signal[string]
	openingUntil     time.Time
	hasSessions      bool
	headingPresence  map[navigationKey]float32
	startMotion      func()
}

// Sample the whole reorder once per frame. The next reorder can then start
// from the positions actually displayed, even if a receipt arrives between frames.
func (v *View) advanceNavigationMotion(now time.Time) bool {
	g := &v.navigationGeometry
	if c := n.Current(); c != nil && n.Untrack(c.Preferences).ReduceMotion {
		g.offsets = nil
		g.groupingFadeKeys = nil
		return false
	}
	if len(g.offsets) > 0 {
		elapsed := now.Sub(g.moveStarted)
		if elapsed < g.moveDuration {
			g.remaining = 1 - n.EaseOut(float32(max(0, elapsed))/float32(g.moveDuration))
			return true
		}
		g.offsets = nil
	}
	if !g.groupingFadeAt.IsZero() && len(g.groupingFadeKeys) > 0 {
		if now.Sub(g.groupingFadeAt) < navigationHeaderFadeDuration {
			return true
		}
		g.groupingFadeAt = time.Time{}
		g.groupingFadeKeys = nil
	}
	return false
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
	v.Sync()
}

func (v *View) navigationSessionStatusGroup(s domain.Session, pending int, stopping, finishing, unread bool) string {
	if stopping {
		pending = 0
	}
	switch {
	case pending > 0:
		return navigationGroupAttention
	case !stopping && (s.Status.Active() || finishing || !v.Model.SendingSince(s).IsZero()):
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
	v.bump(v.signals().sidebarRev)
}

func (v *View) navigationOffset(key navigationKey) float32 {
	g := &v.navigationGeometry
	return g.offsets[key] * g.remaining
}

func (v *View) navigationHeaderOpacity(key navigationKey, presence float32) float32 {
	c := n.Current()
	g := &v.navigationGeometry
	if g.groupingFadeAt.IsZero() || !g.groupingFadeKeys[key] || (c != nil && n.Untrack(c.Preferences).ReduceMotion) {
		return presence
	}
	now := time.Now()
	if c != nil {
		now = c.Now()
	}
	p := min(1, float32(now.Sub(g.groupingFadeAt))/float32(navigationHeaderFadeDuration))
	if p >= 1 {
		delete(g.groupingFadeKeys, key)
		if len(g.groupingFadeKeys) == 0 {
			g.groupingFadeAt = time.Time{}
		}
		return presence
	}
	return presence * n.EaseOut(p)
}

// Fixed row heights give content coordinates independently of list virtualization
// and scrolling. Height reveals own their motion; only order changes retarget shifts.
func (v *View) prepareNavigationMotion(rows []navigationRow) {
	c := n.Current()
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
	reduceMotion := c != nil && c.Preferences().ReduceMotion
	now := time.Now()
	if c != nil {
		now = c.Now()
	}
	if g.tops != nil && (switched || !slices.Equal(g.keys, keys)) && !reduceMotion {
		g.moveDuration = navigationMoveDuration
		if switched {
			g.moveDuration = navigationGroupingMoveDuration
		}
		next := map[navigationKey]float32{}
		for _, key := range keys {
			if old, ok := g.tops[key]; ok {
				delta := old + v.navigationOffset(key) - tops[key]
				if math.Abs(float64(delta)) > .1 {
					next[key] = delta
				}
			}
		}
		g.offsets = next
		g.moveStarted, g.remaining = now, 1
		// Retained rows must start at the previous position on this frame.
		if g.motionTick != nil {
			v.bump(g.motionTick)
		}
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
				g.groupingFadeAt = now
				g.groupingFadeKeys = fadeKeys
			} else {
				g.groupingFadeAt = time.Time{}
				g.groupingFadeKeys = nil
			}
		}
	}
	if reduceMotion {
		g.offsets = nil
		g.groupingFadeAt = time.Time{}
		g.groupingFadeKeys = nil
	}
	g.keys, g.tops = keys, tops
	if !reduceMotion && g.startMotion != nil && (len(g.offsets) > 0 || len(g.groupingFadeKeys) > 0) {
		g.startMotion()
	}
}

func (v *View) navigationChange(change func(*app.Model) error) {
	v = v.splitRoot()
	m := v.Model
	before := m.Navigation.Clone()
	if err := change(m); err != nil {
		m.Error = err.Error()
		v.Sync()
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
	v.Sync()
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
	menu.Item(label).Disabled(s.Archived && !pinned).OnClick(func() {
		v.navigationChange(func(m *app.Model) error { return m.SetSessionPinned(ref, !pinned) })
		if pinned {
			v.showUndoUnpin(s, ref)
		}
	})
	if pinned {
		menu.Item("上移一位").Disabled(s.Archived).OnClick(func() {
			v.navigationMove(ref, -1)
		})
		menu.Item("下移一位").Disabled(s.Archived).OnClick(func() {
			v.navigationMove(ref, 1)
		})
	}
	menu.Separator()
}

func (v *View) navigationRows() []navigationRow {
	c := n.Current()
	m := v.navigationPreview()
	grouping := m.Navigation.EffectiveGrouping()
	now := time.Now().In(time.Local)
	if c != nil {
		now = c.Now().In(time.Local)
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
		presence[ref] = min(v.navigationPresence("session:"+s.ID, shown[ref]), v.sessionEntryProgress(s.ID, false))
		if grouping == app.NavigationGroupWorkspace && v.collapsedWorkspaces[w.ID] && shown[ref] {
			pending[w.ID] += v.pendingCount(s.ID)
		}
	}
	v.navigationGeometry.hasSessions = len(sessions) > 0
	for ref := range v.navigationGeometry.archiveExits {
		if shown[ref] || presence[ref] == 0 {
			delete(v.navigationGeometry.archiveExits, ref)
		}
	}
	rows := []navigationRow{}
	pinsVisible := slices.ContainsFunc(m.Navigation.Pinned, func(ref app.SessionLocation) bool { return shown[ref] })
	heading := v.navigationPresence("global-pinned-heading", pinsVisible)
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
		if presence[ref] <= 0 && !shown[ref] {
			continue
		}
		global[ref] = true
		rows = append(rows, navigationRow{kind: navigationSession, workspace: w, session: s, ref: ref, pinned: true, presence: presence[ref]})
	}
	rows = append(rows, navigationRow{kind: navigationWorkspaceHeading, presence: 1})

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
			if global[ref] || presence[ref] <= 0 && !shown[ref] {
				continue
			}
			updatedAt := m.SessionUpdatedAt(s)
			stopping := v.sessionStopInFlight(s.ID)
			status := s.Status
			if since := m.SendingSince(s); !since.IsZero() {
				status, updatedAt = domain.ExecutionStarting, since
			}
			finishing := status == domain.ExecutionCompleted && v.sessionRowSig(s.ID).animating.Get()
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
		open := !v.collapsedGroups[key]
		groupOpen := v.navigationPresence("group-open:"+key, open)
		if groupOpen <= 0 && !open {
			return
		}
		for _, it := range items {
			row := it.row
			row.presence = min(row.presence, groupOpen)
			rows = append(rows, row)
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

func (v *View) sidebarFixedControls(_ *n.Theme) {
	c := n.Current()
	sig := v.signals()
	size := c.Size()

	toggleLabel := func() string {
		if !sig.sidebarOpen.Get() {
			return "展开侧栏"
		}
		return "收起侧栏"
	}

	n.Row().Key("sidebar-fixed-controls").Style(
		style.Position(style.Absolute),
		style.Left(func() style.Length {
			left, _, _ := v.sidebarFixedControlsMetrics(size.Get().Width)
			return style.Offset(left)
		}),
		style.Top(mainWindowTopInset),
		style.Height(sidebarTitlebarHeight),
		style.Gap(func() float32 {
			_, gap, _ := v.sidebarFixedControlsMetrics(size.Get().Width)
			return gap
		}),
		style.Align(style.Center),
	).Children(func() {
		iconButton(leftSidebarIcon, "收起侧栏").Label(toggleLabel).Tooltip(toggleLabel).OnClick(func() {
			v.toggleSidebarCollapsed()
		})
		iconButton(navBackIcon, "后退").Disabled(func() bool {
			sig.headerRev.Get()
			sig.route.Get()
			return !v.canNavigateBack()
		}).OnClick(func() {
			v.navigateHistory(-1)
		})
		iconButton(navForwardIcon, "前进").Disabled(func() bool {
			sig.headerRev.Get()
			sig.route.Get()
			return !v.canNavigateForward()
		}).OnClick(func() {
			v.navigateHistory(1)
		})
	})
}

func (v *View) sidebar(t *n.Theme, widthFn func() float32, dragWidthSig *n.Signal[float32], resizingSig *n.Signal[bool]) {
	c := n.Current()
	sig := v.signals()
	size := c.Size()

	if v.navigationScroll == nil {
		v.navigationScroll = n.NewScrollState()
	}
	if v.navReveals == nil {
		v.navReveals = n.NewSignalFunc([]n.ListReveal(nil), nil).OwnedWrite()
	}

	// Schedule a midnight rollover tick so "今天 / 昨天 / 更早" stay accurate.
	var midnightCancel func()
	var scheduleMidnight func()
	scheduleMidnight = func() {
		now := c.Now().In(time.Local)
		nextDay := app.StartOfDay(now).AddDate(0, 0, 1)
		wait := max(time.Second, nextDay.Sub(now))
		midnightCancel = c.After(wait, func() {
			midnightCancel = nil
			v.bump(sig.sidebarRev)
			scheduleMidnight()
		})
	}
	scheduleMidnight()
	n.OnCleanup(func() {
		if midnightCancel != nil {
			midnightCancel()
		}
	})

	shell := n.Column().Key("sidebar-shell").
		Style(
			style.Width(func() style.Length { return style.Px(widthFn()) }),
			style.Height(style.Fill),
			style.NoShrink(true),
			style.Overflow(style.Clip),
			style.Background(colorSidebarSurface),
			style.BorderColor(style.Palette.Border),
			style.BorderWidth(0, 1, 0, 0),
		).
		Hidden(func() bool { return widthFn() <= 1 }).
		IgnoreInput(func() bool { return widthFn() <= 1 }).
		AccessHidden(func() bool { return widthFn() <= 1 })

	shell.Children(func() {
		// Inner container fills the exact space inside the 1px right border and keeps
		// the expanded layout width stable during collapse/expand so sidebar controls
		// (e.g. search) never slide left into the stationary toggle/back/forward group.
		card := n.Column().Style(
			style.Width(func() style.Length {
				w := widthFn()
				vw := size.Get().Width
				return style.Px(max(w-1, v.resolvedExpandedSidebarWidth(vw)-1))
			}),
			style.Height(style.Fill),
		)

		cardSize := card.Size()
		card.Children(func() {
			n.Column().Key("nav-top").
				Style(style.Width(style.Fill), style.Padding(mainWindowTopInset, sidebarListTrailingInset, 4, sidebarLeadingInset), style.Gap(4)).
				DragWindow().
				Children(func() {
					n.Row().Style(style.Width(style.Fill), style.Height(sidebarTitlebarHeight), style.Align(style.Center)).DragWindow().Children(func() {
						n.Spacer().Style(style.Grow(1))
						n.Row().Style(
							style.Gap(func() float32 {
								_, titleGap, _ := v.sidebarFixedControlsMetrics(size.Get().Width)
								return titleGap
							}),
							style.Align(style.Center),
						).Children(func() {
							v.searchControl(t)
							isHome := func() bool {
								return sig.route.Get() == "home"
							}
							iconButton(composeSessionIcon, "新建会话").
								Style(
									style.Background(func() style.Color {
										if isHome() {
											return style.Palette.SurfacePressed
										}
										return style.Transparent
									}),
									style.TextColor(func() style.Color {
										if isHome() {
											return style.Palette.Text
										}
										return style.Palette.TextMuted
									}),
								).
								OnClick(func() {
									v.home()
									v.Sync()
								})
						})
					})
				})

			navMotionTick := n.NewSignal(uint64(0)).OwnedWrite()
			g := &v.navigationGeometry
			g.motionTick = navMotionTick
			opening := n.NewSignal("").OwnedWrite()
			g.opening = opening
			n.OnCleanup(func() { opening.Set("") })
			g.headingPresence = make(map[navigationKey]float32)
			var visible []navigationRow
			var revealing bool
			navMotionLoop := n.OnFrame(func(f n.Frame) bool {
				v.frameTime = f.Now
				moving := v.advanceNavigationMotion(f.Now)
				if revealing {
					revealing = v.updateNavigationReveals(visible, f.Now)
					if !revealing {
						// Retire hidden rows once, without sorting the catalog
						// or invalidating every sidebar binding on each tick.
						v.bump(sig.sidebarRev)
					}
				}
				if id := opening.Peek(); id != "" && (!moving && !revealing || !f.Now.Before(g.openingUntil)) {
					// Present the final sidebar frame before mounting the reply.
					c.Post(func() {
						if opening.Peek() == id {
							opening.Set("")
						}
					})
				}
				v.bump(navMotionTick)
				return revealing || moving
			})
			navMotionLoop.Stop()
			g.startMotion = navMotionLoop.Start

			rowsFn := func() []navigationRow {
				sig.sidebarRev.Get()
				sig.requestsRev.Get()
				rows := v.navigationRows()
				v.lastVisibleSessions = v.lastVisibleSessions[:0]
				for _, r := range rows {
					if r.kind == navigationSession && r.presence > 0 && !r.session.Archived {
						v.lastVisibleSessions = append(v.lastVisibleSessions, r.ref)
					}
				}
				v.prepareNavigationMotion(rows)
				return rows
			}

			n.Watch(sig.sidebarRev.Get, func(_, _ uint64) {
				if v.navReveal == "" || v.navList == nil {
					return
				}
				rows := n.Untrack(rowsFn)
				for i, row := range rows {
					if row.kind == navigationSession && row.session.ID == v.navReveal {
						v.navList.ScrollTo(i, 0)
						v.navReveal = ""
						break
					}
				}
			})

			// Keep only mounted handles. A drag reads their current positions even
			// when MyGo translated the previous paint without calling DrawOver.
			mounted := make(map[navigationKey]n.Element)
			v.navigationGeometry.mounted = mounted
			items := func() []navRow {
				visible = rowsFn()
				revealing = v.updateNavigationReveals(visible, c.Now())
				if revealing {
					g.startMotion()
				}
				items := make([]navRow, len(visible))
				for i, r := range visible {
					item := navRow{key: r.key(), title: r.title, subtitle: r.subtitle, dateLabel: r.dateLabel, pending: r.pending, pinned: r.pinned}
					if r.kind == navigationSession {
						s := r.session
						// A recovered snapshot must not inherit the old
						// connection's in-flight icon transition.
						item.epoch = v.Model.ConnectionEpoch
						item.title, item.harness = s.Title, s.HarnessID
						item.readOnly, item.generating = s.ReadOnlyHistory(), v.sessionTitleGenerating(s)
						op := v.pendingArchiveChange(s.WorkspaceID, s.ID)
						item.leaving = s.Archived || op != nil && op.archived
					}
					items[i] = item
				}
				return items
			}
			list := n.List(items, func(r navRow) navigationKey { return r.key }, func(_ navRow, row n.ListRow) {
				r := visible[n.Untrack(row.Index)]
				key := r.key()
				mounted[key] = row.Element()
				n.OnCleanup(func() { delete(mounted, key) })
				v.navigationRow(t, r)
			}).
				KeepOffset(true).
				Reveals(v.navReveals).
				Style(style.Grow(1), style.Height(style.Fill), style.Margin(0, 0, 8, sidebarLeadingInset), style.Padding(0, sidebarTrailingInset, 0, 0)).
				Label("工作区与会话")
			list.ScrollbarInsets(style.Pad(4, 1, 4, 0)).TrackScroll(v.navigationScroll)
			v.navList = list
			v.navigationListGestures(list.Element, rowsFn)

			v.quickFooter(t)
			v.quickPanel(t, colorSidebarSurface, func() float32 {
				if h := cardSize.Get().Height; h > 0 {
					return h
				}
				return size.Get().Height
			})

			n.Show(func() bool {
				sig.overlayRev.Get()
				return v.quickUI().selectedSig.Get() != "" && v.portForward == nil
			}, func() {
				card.OnPressInside(func() {
					q := v.quickUI()
					if q.menuEvent {
						q.menuEvent = false
						return
					}
					q.menuOpen = false
				})
				card.OnPressOutside(func() {
					q := v.quickUI()
					if q.menuOpen {
						q.menuOpen = false
						q.menuEvent = false
						return
					}
					if q.selected != "" && v.portForward == nil {
						q.selected = ""
						q.quotaPickerOpen = false
						q.selectedSig.Set("")
						q.quotaPickerSig.Set(false)
						v.stopQuotaTimers()
						v.Sync()
					}
				})
				n.Shortcut(0, n.KeyEscape, func() {
					q := v.quickUI()
					if q.selected == "quota" && q.quotaPickerOpen {
						q.quotaPickerOpen = false
						q.quotaPickerSig.Set(false)
					} else if q.selected != "" {
						q.focus = q.selected
						q.selected = ""
						q.selectedSig.Set("")
						v.stopQuotaTimers()
					}
					v.Sync()
				})
			})
		})

		// Draggable right-edge resize splitter, kept clear of the list scrollbar gutter.
		grip := n.Column().Key("sidebar-resize").
			Style(style.Position(style.Absolute), style.Right(0), style.Top(0), style.Bottom(0), style.Width(4), style.Cursor(style.CursorResizeEW)).
			Focusable().Role(n.RoleSplitter).Label("调整左侧栏宽度")

		applySidebarWidth := func(target float32) {
			vw := size.Peek().Width
			maxW := min(sidebarMaxWidth, max(sidebarMinWidth, vw-420))
			clamped := min(max(target, sidebarMinWidth), maxW)
			v.Model.SidebarWidth = clamped
			if dragWidthSig != nil {
				dragWidthSig.Set(clamped)
			}
			v.Sync()
		}

		grip.OnPointer(func(ev n.PointerEvent) {
			root := v.splitRoot()
			switch ev.Kind {
			case n.PointerPress:
				if ev.Button != 0 {
					return
				}
				root.resizingSidebar = true
				root.sidebarDragStartX = ev.Window.X
				base := v.Model.SidebarWidth
				if base <= 0 {
					base = n.Untrack(widthFn)
				}
				root.sidebarDragStartWidth = base
				if resizingSig != nil {
					resizingSig.Set(true)
				}
			case n.PointerMove:
				if !root.resizingSidebar {
					return
				}
				dx := ev.Window.X - root.sidebarDragStartX
				applySidebarWidth(root.sidebarDragStartWidth + dx)
			case n.PointerRelease, n.PointerCancel:
				if !root.resizingSidebar {
					return
				}
				root.resizingSidebar = false
				if resizingSig != nil {
					resizingSig.Set(false)
				}
				v.Sync()
			}
		})
		grip.OnShortcut(0, n.KeyLeft, func() {
			base := v.Model.SidebarWidth
			if base <= 0 {
				base = n.Untrack(widthFn)
			}
			applySidebarWidth(base - 10)
		})
		grip.OnShortcut(0, n.KeyRight, func() {
			base := v.Model.SidebarWidth
			if base <= 0 {
				base = n.Untrack(widthFn)
			}
			applySidebarWidth(base + 10)
		})
	})
}

// Update height, section opacity and the positions used by a mid-flight
// reorder together. Only the virtual list's reveal ranges change per frame.
func (v *View) updateNavigationReveals(rows []navigationRow, now time.Time) bool {
	g := &v.navigationGeometry
	clear(g.headingPresence)
	var progress float32
	moving := false
	for i := len(rows) - 1; i >= 0; i-- {
		r := &rows[i]
		switch r.kind {
		case navigationSession:
			sessionP := r.presence
			if st := v.navVisibility["session:"+r.session.ID]; st != nil {
				sessionP = min(st.value(now), v.sessionEntryProgress(r.session.ID, false))
				moving = moving || sessionP != st.To
			}
			progress = max(progress, sessionP)
			r.presence = sessionP
			if r.groupKey != "" {
				if st := v.navVisibility["group-open:"+r.groupKey]; st != nil {
					gv := st.value(now)
					r.presence = min(r.presence, gv)
					moving = moving || gv != st.To
				}
			}
		case navigationPinnedHeading:
			if st := v.navVisibility["global-pinned-heading"]; st != nil {
				r.presence = st.value(now)
				moving = moving || r.presence != st.To
			}
		case navigationLiveHeading:
			if !v.collapsedGroups[r.groupKey] {
				r.presence = progress
				g.headingPresence[r.key()] = progress
			}
			progress = 0
		}
	}
	var reveals []n.ListReveal
	var y float32
	for i, r := range rows {
		g.tops[r.key()] = y
		y += navigationRowHeight(r)
		if r.presence < 1 {
			reveals = append(reveals, n.ListReveal{First: i, End: i + 1, Progress: r.presence, LayoutOnly: v.navigationOffset(r.key()) != 0})
		}
	}
	v.navReveals.Set(reveals)
	return moving
}

func (v *View) navigationRow(t *n.Theme, r navigationRow) {
	c := n.Current()
	m := v.Model
	rowKey := r.key()
	shiftYFn := func() float32 {
		if tick := v.navigationGeometry.motionTick; tick != nil {
			tick.Get()
		}
		return v.navigationOffset(rowKey)
	}
	headerOpacityFn := func() float32 {
		if tick := v.navigationGeometry.motionTick; tick != nil {
			tick.Get()
		}
		if p, ok := v.navigationGeometry.headingPresence[rowKey]; ok {
			return p
		}
		return v.navigationHeaderOpacity(rowKey, r.presence)
	}
	switch r.kind {
	case navigationPinnedHeading:
		pinnedOpacityFn := func() float32 {
			if tick := v.navigationGeometry.motionTick; tick != nil {
				tick.Get()
			}
			if st := v.navVisibility["global-pinned-heading"]; st != nil {
				return st.value(c.Now())
			}
			return r.presence
		}
		n.Row().Style(style.Height(26), style.Padding(6, sidebarMetadataInset, 0, sidebarHeadingInset), style.Opacity(pinnedOpacityFn), style.Y(shiftYFn)).Children(func() {
			n.Text("置顶").Style(style.FontSize(11), style.FixedLineHeight(16), style.TextColor(style.Palette.TextMuted))
		})
	case navigationLiveHeading:
		collapsible := r.groupKey == navigationGroupToday || r.groupKey == navigationGroupYesterday || r.groupKey == navigationGroupEarlier
		n.Row().Style(style.Height(26), style.Padding(6, sidebarMetadataInset, 0, sidebarHeadingInset), style.Align(style.Center), style.Opacity(headerOpacityFn), style.Y(shiftYFn)).Children(func() {
			if collapsible {
				groupKey := r.groupKey
				isCollapsed := func() bool {
					v.signals().sidebarRev.Get()
					return v.collapsedGroups[groupKey]
				}
				btn := control(4).Style(style.Height(20), style.Padding(0, 2, 0, 2), style.MarginStart(-2)).Label("分区：" + r.title).Expanded(func() bool { return !isCollapsed() }).Children(func() {
					n.Row().Style(style.Gap(4), style.Align(style.Baseline)).Children(func() {
						n.Text(r.title).Style(style.FontSize(11), style.FixedLineHeight(16), style.TextColor(style.Palette.TextMuted))
						inlineSymbolRotated(disclosureDown, r.title, n.Font{Family: n.Untrack(c.Theme).Font, Size: 11, Weight: 400}, 10, style.Palette.TextMuted.Alpha(.7), motionAnimation(180*time.Millisecond), func() float32 {
							if isCollapsed() {
								return -90
							}
							return 0
						}).Style(style.FixedLineHeight(16)).Role(n.RoleNone)
					})
				})
				btn.OnClick(func() {
					if v.collapsedGroups[groupKey] {
						delete(v.collapsedGroups, groupKey)
					} else {
						v.collapsedGroups[groupKey] = true
					}
					v.bump(v.signals().sidebarRev)
					v.Sync()
				})
				n.Spacer().Style(style.Grow(1))
			} else {
				n.Text(r.title).Style(style.FontSize(11), style.FixedLineHeight(16), style.TextColor(style.Palette.TextMuted), style.Grow(1)).Label("分区：" + r.title)
			}
			if r.pending > 0 {
				n.Text(fmt.Sprint(r.pending)).Style(style.Font("Menlo"), style.FontSize(11), style.FontFeatures("tnum"), style.TextColor(style.Palette.TextMuted.Alpha(.75))).Label("分区计数：" + r.title)
			}
		})
	case navigationNeedsMore:
		// Session row titles start at leftInset(6) + marker(16) + gap(7) = 29 DIP;
		// align button text to exact 29 DIP (23 outer + 6 inner padding).
		n.Row().Style(style.Height(26), style.Padding(0, sidebarMetadataInset, 0, 23), style.Align(style.Center), style.Opacity(r.presence), style.Y(shiftYFn)).Children(func() {
			groupKey := r.groupKey
			control(6).Style(style.Height(22), style.Padding(0, 6, 0, 6)).Label(r.title).Children(func() {
				n.Text(r.title).Style(style.FontSize(11), style.FixedLineHeight(16), style.TextColor(style.Palette.TextMuted))
			}).OnClick(func() {
				if groupKey == "live:running-more" {
					v.sidebarRunningExpanded = !v.sidebarRunningExpanded
				} else {
					v.sidebarNeedsExpanded = !v.sidebarNeedsExpanded
				}
				v.Sync()
			})
		})
	case navigationWorkspaceHeading:
		sig := v.signals()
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
		n.Row().Style(style.Height(32), style.Padding(4, 0, 0, 0), style.Gap(2), style.Align(style.Center), style.Y(shiftYFn)).Children(func() {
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
			scopeFont := n.Font{Family: n.Untrack(c.Theme).Font, Size: 12, Weight: 500}
			scopeBtn := control(6).Style(style.Height(toolbarActionSize), style.Padding(0, 6, 0, 6), style.MinWidth(0), style.Shrink(1)).Label("筛选范围：" + label).Children(func() {
				n.Row().Style(style.Gap(7), style.Align(style.Baseline), style.MinWidth(0)).Children(func() {
					inlineSymbol(quickDeviceIcon, label, scopeFont, 14, style.Palette.TextMuted).Style(style.Width(16), style.TextAlign(style.Center)).Role(n.RoleNone)
					n.Row().Style(style.Gap(4), style.Align(style.Baseline), style.MinWidth(0), style.Shrink(1)).Children(func() {
						n.Text(label).Style(style.FontSize(12), style.FontWeight(500), style.FixedLineHeight(18), style.TextColor(style.Palette.Text), style.SingleLine(true), style.MinWidth(0), style.Shrink(1), style.Ellipsis("…"))
						inlineSymbol(disclosureDown, label, scopeFont, 10, style.Palette.TextMuted).Role(n.RoleNone)
					})
				})
			})
			scopeBtn.Menu(func(menu *n.Menu) {
				menu.Item("全部设备").Checked(v.sidebarDeviceFilter == "").OnClick(func() {
					v.sidebarDeviceFilter = ""
					v.Sync()
				})
				if len(deviceIDs) > 1 {
					menu.Separator()
					for _, did := range deviceIDs {
						id := did
						menu.Item(m.DeviceName(id)).Checked(v.sidebarDeviceFilter == id).OnClick(func() {
							v.sidebarDeviceFilter = id
							v.Sync()
						})
					}
				}
				if len(activeWorkspaces) > 0 {
					menu.Separator()
					for _, w := range activeWorkspaces {
						ws := w
						menu.Item(ws.Name).Checked(v.sidebarDeviceFilter == "ws:"+ws.ID).OnClick(func() {
							v.sidebarDeviceFilter = "ws:" + ws.ID
							v.Sync()
						})
					}
				}
			})
			n.Spacer().Style(style.Grow(1))
			isSched := func() bool { return sig.route.Get() == "schedules" }
			iconButton(scheduleClockIcon, "定时任务").Style(
				style.Background(func() style.Color {
					if isSched() {
						return style.Palette.SurfacePressed
					}
					return style.Transparent
				}),
				style.TextColor(func() style.Color {
					if isSched() {
						return style.Palette.Text
					}
					return style.Palette.TextMuted
				}),
			).OnClick(func() {
				v.openSchedulePage()
				v.Sync()
			})
			isArchive := func() bool { return sig.route.Get() == "archives" }
			iconButton(archiveBoxIcon, "归档").Style(
				style.Background(func() style.Color {
					if isArchive() {
						return style.Palette.SurfacePressed
					}
					return style.Transparent
				}),
				style.TextColor(func() style.Color {
					if isArchive() {
						return style.Palette.Text
					}
					return style.Palette.TextMuted
				}),
			).OnClick(func() {
				v.openArchive()
				v.Sync()
			})
		})
	case navigationGroup:
		expanded := !v.collapsedGroups[r.groupKey]
		description := ""
		if r.pending > 0 {
			description = fmt.Sprintf("%d 项待处理", r.pending)
		}
		n.Row().Style(style.Height(30), style.Gap(3), style.Align(style.Center), style.Opacity(headerOpacityFn), style.Y(shiftYFn)).Children(func() {
			groupKey := r.groupKey
			control().Style(style.Height(24), style.Grow(1), style.MinWidth(0), style.Gap(3), style.PaddingEnd(sidebarMetadataInset), style.Justify(style.Start)).Label("分组：" + r.title).Description(description).Expanded(expanded).Children(func() {
				n.Row().Style(style.Grow(1), style.MinWidth(0), style.Gap(sidebarIconLabelGap), style.Align(style.Baseline)).Children(func() {
					inlineSymbolRotated(disclosureDown, r.title, n.Font{Family: n.Untrack(c.Theme).Font, Size: 12, Weight: 500}, 11, style.Palette.TextMuted, motionAnimation(180*time.Millisecond), func() float32 {
						v.signals().sidebarRev.Get()
						if v.collapsedGroups[groupKey] {
							return -90
						}
						return 0
					}).Style(style.Width(sidebarIconColumnWidth), style.TextAlign(style.Center))
					n.Text(r.title).Style(style.SingleLine(true), style.Grow(1), style.MinWidth(0), style.Ellipsis("…"), style.FontSize(12), style.FontWeight(500), style.FixedLineHeight(20)).TooltipTruncated()
				})
				if r.pending > 0 {
					n.Text(fmt.Sprint(r.pending)).Style(style.Font("Menlo"), style.FontSize(11), style.Width(16), style.NoShrink(true), style.TextAlign(style.End), style.TextColor(style.Palette.Warning)).Label("分组待处理：" + r.groupKey)
				}
			}).OnClick(func() {
				if v.collapsedGroups[groupKey] {
					delete(v.collapsedGroups, groupKey)
				} else {
					v.collapsedGroups[groupKey] = true
				}
				v.bump(v.signals().sidebarRev)
				v.Sync()
			})
		})
	case navigationEmpty:
		n.Row().Style(style.Height(30), style.Padding(0, sidebarMetadataInset, 0, sidebarHeadingInset), style.Align(style.Center), style.Opacity(r.presence)).Children(func() {
			n.Text(r.title).Style(style.FontSize(12), style.FixedLineHeight(20), style.TextColor(style.Palette.TextMuted))
		})
	case navigationWorkspace:
		w := r.workspace
		expanded := !v.collapsedWorkspaces[w.ID]
		description := m.DeviceName(w.DeviceID)
		if r.pending > 0 {
			description += fmt.Sprintf("，%d 项待处理", r.pending)
		}
		group := n.Row().Style(style.Height(30), style.Gap(3), style.Align(style.Center), style.Opacity(headerOpacityFn), style.Y(shiftYFn))
		v.navigationDragSource(group, r)
		group.Children(func() {
			control().Style(style.Height(24), style.Grow(1), style.MinWidth(0), style.Gap(3), style.PaddingEnd(sidebarMetadataInset), style.Justify(style.Start)).Label(w.Name).Description(description).Expanded(expanded).Children(func() {
				n.Row().Style(style.Grow(1), style.MinWidth(0), style.Gap(sidebarIconLabelGap), style.Align(style.Baseline)).Children(func() {
					wsID := w.ID
					inlineSymbolRotated(disclosureDown, w.Name, n.Font{Family: n.Untrack(c.Theme).Font, Size: 12, Weight: 500}, 11, style.Palette.TextMuted, motionAnimation(180*time.Millisecond), func() float32 {
						v.signals().sidebarRev.Get()
						if v.collapsedWorkspaces[wsID] {
							return -90
						}
						return 0
					}).Style(style.Width(sidebarIconColumnWidth), style.TextAlign(style.Center))
					n.Text(w.Name).Style(style.SingleLine(true), style.Grow(1), style.MinWidth(0), style.Ellipsis("…"), style.FontSize(12), style.FontWeight(500), style.FixedLineHeight(20)).TooltipTruncated()
				})
				n.Text(m.DeviceName(w.DeviceID)).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted), style.PaddingStart(sidebarMetadataInset))
				if operation := v.pendingArchiveChange(w.ID, ""); operation != nil {
					n.Text(operation.label()).Key("archive-pending").Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
				}
				if r.pending > 0 {
					n.Text(fmt.Sprint(r.pending)).Style(style.Font("Menlo"), style.FontSize(11), style.Width(16), style.NoShrink(true), style.TextAlign(style.End), style.TextColor(style.Palette.Warning)).Label("工作区待处理：" + w.ID)
				}
			}).ContextMenu(func(menu *n.Menu) { v.workspaceMenu(menu, w) }).OnClick(func() {
				if v.collapsedWorkspaces[w.ID] {
					delete(v.collapsedWorkspaces, w.ID)
				} else {
					v.collapsedWorkspaces[w.ID] = true
				}
				v.bump(v.signals().sidebarRev)
				v.Sync()
			})
		})
	case navigationSession:
		v.navigationSessionRow(t, r)
	}
}

// Reuse the same immutable transition and state styles when virtual rows
// enter the viewport. Distinct transition pointers defeat style interning.
func navigationHoverStyles(duration time.Duration) (style.Attr, style.Attr) {
	fade := n.Animate(&n.Transition{Animation: n.Animation{Duration: duration, Ease: n.EaseOut}, Opacity: true})
	return style.Of(style.Opacity(1), style.GroupHover(style.Opacity(0)), style.GroupFocusWithin(style.Opacity(0)), fade),
		style.Of(style.Opacity(0), style.GroupHover(style.Opacity(1)), style.GroupFocusWithin(style.Opacity(1)), fade)
}

var navigationMeta, navigationMore = navigationHoverStyles(120 * time.Millisecond)
var navigationMetaReduced, navigationMoreReduced = navigationHoverStyles(60 * time.Millisecond)

func (v *View) navigationSessionRow(t *n.Theme, r navigationRow) {
	c := n.Current()
	sig := v.signals()
	m, s := v.Model, r.session
	rowSig := v.sessionRowSig(s.ID)

	operation := v.pendingArchiveChange(s.WorkspaceID, s.ID)
	archiving := operation != nil && operation.archived
	collapsing := !r.pinned && (v.navigationGrouping() == app.NavigationGroupWorkspace && v.collapsedWorkspaces[r.workspace.ID] || r.groupKey != "" && v.collapsedGroups[r.groupKey])
	leaving := s.Archived || archiving || collapsing

	isSelectedFn := func() bool {
		if sig.route.Get() != "session" {
			return false
		}
		if sig.activeSessionSel.Is(s.ID) && !sig.focusSecondary.Get() {
			return true
		}
		if sig.focusSecondary.Get() && sig.secondarySessionID.Get() == s.ID {
			return true
		}
		return false
	}

	// The icon, label, tooltip and trailing controls share the same subscriptions.
	liveState := n.NewMemo(func() harnessMarkerState {
		sig.requestsRev.Get()
		sig.sidebarRev.Get()
		status := rowSig.status.Get()
		unread := rowSig.unread.Get()
		running := rowSig.running.Get()
		badge := rowSig.badge.Get()
		if status == "" && s.Status != "" {
			status = s.Status
			running = status.Active()
		}
		selected := isSelectedFn()
		pending := v.pendingCount(s.ID)
		if pending == 0 && badge != "" {
			pending = 1
		}
		stopping := v.sessionStopInFlight(s.ID)
		finishing := status == domain.ExecutionCompleted && rowSig.animating.Get()
		if leaving {
			g := &v.navigationGeometry
			if exit, ok := g.archiveExits[r.ref]; ok {
				status, pending, stopping, finishing, unread = exit.session.Status, exit.pending, exit.stopping, exit.finishing, exit.unread
				running = status.Active()
			} else if archiving {
				if g.archiveExits == nil {
					g.archiveExits = make(map[app.SessionLocation]navigationSessionExit)
				}
				g.archiveExits[r.ref] = navigationSessionExit{s, pending, stopping, finishing, unread}
			}
		}
		if stopping {
			status = domain.ExecutionInterrupted
			pending = 0
			running = false
		}
		stopLabel := rowSig.stopLabel.Get()
		if stopping && v.pendingToolStop(s.ID) != nil {
			stopLabel = "正在停止"
		}
		active := running || finishing
		failed := status == domain.ExecutionFailed
		rowBg := colorSidebarSurface
		if selected {
			rowBg = style.Palette.SurfacePressed
		}
		return harnessMarkerState{
			colored:   pending > 0 || active || failed || (status == domain.ExecutionCompleted && unread),
			pending:   pending,
			active:    active,
			unread:    unread,
			failed:    failed,
			stopping:  stopping,
			selected:  selected,
			status:    status,
			stopLabel: stopLabel,
			rowBg:     rowBg,
		}
	})
	readLiveState := liveState.Get

	descriptionFn := func() string {
		st := readLiveState()
		shown := s
		shown.Status = st.status
		desc := sessionNavigationDescription(shown, st.pending, st.selected, st.active && !shown.Status.Active(), st.stopLabel)
		if r.subtitle != "" {
			desc = r.subtitle + "，" + desc
		}
		if r.dateLabel != "" {
			desc += "，" + r.dateLabel
		}
		return desc
	}

	leftInset, gap := float32(6), float32(7)
	rowHeight := float32(30)
	if r.subtitle != "" {
		rowHeight = 46
	}
	rowKey := r.key()
	shiftYFn := func() float32 {
		if tick := v.navigationGeometry.motionTick; tick != nil {
			tick.Get()
		}
		return v.navigationOffset(rowKey)
	}
	presenceFn := func() float32 {
		if tick := v.navigationGeometry.motionTick; tick != nil {
			tick.Get()
		}
		p := r.presence
		if st := v.navVisibility["session:"+s.ID]; st != nil {
			p = st.value(c.Now())
		}
		if r.groupKey != "" {
			if st := v.navVisibility["group-open:"+r.groupKey]; st != nil {
				p = min(p, st.value(c.Now()))
			}
		}
		return min(p, v.sessionEntryProgress(s.ID, false))
	}
	shiftXFn := func() float32 {
		p := presenceFn()
		if p < 1 {
			return -6 * (1 - p)
		}
		return 0
	}
	titleFn := func() string {
		if title := rowSig.title.Get(); title != "" {
			return title
		}
		return s.Title
	}

	var row n.Element
	n.Row().Style(
		style.Width(style.Fill),
		style.Height(rowHeight),
		style.Margin(1, 0, 1, 0),
		style.Radius(8),
		style.X(shiftXFn),
		style.Y(shiftYFn),
		style.Opacity(presenceFn),
		style.Background(func() style.Color {
			if isSelectedFn() {
				return style.Palette.SurfacePressed
			}
			return style.Transparent
		}),
	).Children(func() {
		row = control(8).
			Group().
			Style(
				style.Width(style.Fill),
				style.Height(style.Fill),
				style.Padding(4, 0, 4, leftInset),
				style.Radius(8),
			).
			Label(titleFn).
			Description(descriptionFn).
			Disabled(leaving)
	})

	if !leaving {
		v.navigationDragSource(row, r)
	}
	// A retained row may outlive the revision it was mounted with.
	currentSession := func() domain.Session {
		for _, live := range m.Snapshot.Sessions {
			if live.ID == s.ID && live.WorkspaceID == s.WorkspaceID {
				return live
			}
		}
		return s
	}
	openMenu := func(menu *n.Menu) { v.sessionMenu(menu, currentSession(), r.ref) }
	row.ContextMenu(openMenu)

	const markerSize = 16
	metaHoverAttr, moreHoverAttr := navigationMeta, navigationMore
	if n.Untrack(c.Preferences).ReduceMotion {
		metaHoverAttr, moreHoverAttr = navigationMetaReduced, navigationMoreReduced
	}

	renderPrimaryLine := func() {
		n.Row().Style(style.Width(style.Fill), style.Gap(gap), style.Align(style.Baseline)).Children(func() {
			font := n.Font{Family: n.Untrack(c.Theme).Font, Size: 13}
			if s.ReadOnlyHistory() {
				inlineSymbol(modelEye, s.Title, font, 14, style.Palette.TextMuted).Style(style.Width(markerSize), style.TextAlign(style.Center)).Label("只读会话：" + s.ID).Tooltip("只读会话")
			} else {
				v.renderSessionHarnessMarkerReactive(t, s, font, readLiveState)
			}
			titleColorFn := func() style.Color {
				st := readLiveState()
				if st.selected || (st.status == domain.ExecutionCompleted && st.unread) || st.pending > 0 || st.active {
					return style.Palette.Text
				}
				return style.Palette.TextMuted
			}
			titleGenerating := v.sessionTitleGenerating(s)
			title := n.Text(titleFn).
				Style(
					style.SingleLine(true),
					style.Grow(1),
					style.MinWidth(0),
					style.FontSize(13),
					style.FixedLineHeight(20),
					style.TextColor(titleColorFn),
				).
				ContentTransition(n.ContentTransition{Animation: motionAnimation(160 * time.Millisecond)})
			if titleGenerating {
				title.Tooltip("正在重新生成标题…")
				shimmer(title, style.Palette.TextMuted, style.Palette.Text, v.sessionTitleRegenStarted(s.ID))
				serviceSpinner(s.Title, font, style.Palette.TextMuted).Label("正在重新生成标题").Tooltip("正在重新生成标题…")
			} else {
				title.TooltipTruncated()
			}
			if archiving {
				n.Text("正在归档").Key("archive-pending").Style(style.FontSize(11), style.FixedLineHeight(20), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
			}

			// Match the title's visible glyph center while retaining a 28px hit area.
			top := (float32(20)-28)/2 - inlineCenterOffset(s.Title, font)

			trailingKindFn := func() string {
				if archiving {
					return "archiving"
				}
				st := readLiveState()
				if v.navigationGrouping() != app.NavigationGroupTime {
					switch {
					case st.pending > 0:
						return "pending"
					case st.active:
						if _, ok := v.sessionElapsedStart(s); ok {
							return "elapsed"
						}
					case st.failed:
						return "failed"
					}
				}
				if r.dateLabel != "" || rowSig.muted.Get() {
					return "meta"
				}
				return "pin"
			}

			n.DynamicOn(trailingKindFn, func(kind string) {
				if kind == "pin" || kind == "archiving" {
					// The action slot has no text baseline when the pin is hidden. Keep
					// it out of baseline alignment so its bottom cannot lower the title.
					n.Column().Style(style.Width(28), style.Height(20), style.AlignSelf(style.Center)).Children(func() {
						if r.pinned {
							inlineSymbol(navigationPinIcon, s.Title, font, 13, style.Palette.TextMuted).
								Style(style.Width(28), style.TextAlign(style.Center), metaHoverAttr)
						}
						iconButton(moreActionsIcon, "会话菜单："+s.Title).
							Style(style.Position(style.Absolute), style.Top(top), style.Width(28), style.Height(28), moreHoverAttr).
							Disabled(leaving).
							Menu(openMenu)
					})
					return
				}

				n.Row().Key("row-meta").Style(style.Gap(4), style.Align(style.Center), style.PaddingEnd(sidebarMetadataInset), style.NoShrink(true), metaHoverAttr).Children(func() {
					n.Show(rowSig.muted, func() {
						n.Icon(bellOffIcon).Key("muted-icon").Style(style.Width(12), style.Height(12), style.TextColor(style.Palette.TextMuted.Alpha(.7))).Tooltip("已静音通知").Role(n.RoleNone)
					})
					switch kind {
					case "pending":
						n.Text("待确认").Key("date-label").Style(style.FontSize(11), style.FontFeatures("tnum"), style.FixedLineHeight(20), style.TextAlign(style.End), style.SingleLine(true), style.TextColor(colorSidebarPendingWarn))
					case "elapsed":
						if since, ok := v.sessionElapsedStart(s); ok {
							renderSidebarElapsedClock(t, since, style.Palette.TextMuted)
						}
					case "failed":
						n.Text("失败").Key("date-label").Style(style.FontSize(11), style.FontFeatures("tnum"), style.FixedLineHeight(20), style.TextAlign(style.End), style.SingleLine(true), style.TextColor(style.Palette.Danger))
					default:
						if r.dateLabel != "" {
							n.Text(r.dateLabel).Key("date-label").Style(style.FontSize(11), style.FontFeatures("tnum"), style.FixedLineHeight(20), style.TextAlign(style.End), style.SingleLine(true), style.TextColor(style.Palette.TextMuted))
						}
					}
				})
				iconButton(moreActionsIcon, "会话菜单："+s.Title).
					Style(style.Position(style.Absolute), style.Right(0), style.Top(top), style.Width(28), style.Height(28), moreHoverAttr).
					Disabled(leaving).
					Menu(openMenu)
			})
		})
	}

	row.Children(func() {
		if r.subtitle == "" {
			renderPrimaryLine()
			return
		}
		n.Column().Style(style.Width(style.Fill)).Children(func() {
			renderPrimaryLine()
			n.Text(r.subtitle).Key("session-subtitle").
				Style(style.SingleLine(true), style.Width(style.Fill), style.MinWidth(0), style.Padding(0, sidebarMetadataInset, 0, markerSize+gap), style.FontSize(11), style.FixedLineHeight(16), style.TextColor(style.Palette.TextMuted)).
				TooltipTruncated()
		})
	})

	if r.pinned {
		row.OnShortcut(n.Alt, n.KeyUp, func() {
			v.navigationMove(r.ref, -1)
		})
		row.OnShortcut(n.Alt, n.KeyDown, func() {
			v.navigationMove(r.ref, 1)
		})
	}

	startRename := func() {
		if v.canManage(m.WorkspaceConnection(s.WorkspaceID)) {
			s := currentSession()
			v.rename = &sessionRename{Session: s, Title: s.Title, Connection: m.WorkspaceConnection(s.WorkspaceID), Open: true}
			v.bump(v.signals().overlayRev)
			v.Sync()
		}
	}
	row.OnShortcut(0, n.KeyF2, startRename)
	row.OnPointer(func(ev n.PointerEvent) {
		if ev.Kind == n.PointerPress && ev.Button == 0 && ev.Clicks == 2 {
			startRename()
		}
	})
	row.OnClick(func() {
		row.Focus()
		v.workspaceEditor = nil
		v.skillReturn = nil
		if v.archive != nil && v.archive.open {
			v.closeArchive()
			if s.ID == v.focusedSessionID() {
				v.readCompletedReply(s.ID)
				v.Sync()
				return
			}
		}
		if rowSig.unread.Peek() && !r.pinned {
			v.navigateDuringSidebarMotion(s.ID, s.WorkspaceID)
			return
		}
		v.navigateSession(s.ID, s.WorkspaceID)
	})
}

// Selection and history reads start immediately. Bound the layout handoff to
// this reorder or collapse even if other sessions move in the meantime.
func (v *View) navigateDuringSidebarMotion(id, workspace string) {
	g := &v.navigationGeometry
	if g.opening != nil && !v.reduceMotion && id != v.Model.SessionID && id != v.Model.SecondarySessionID {
		g.openingUntil = v.uiContext().Now().Add(navigationMoveDuration)
		g.opening.Set(id)
		g.startMotion()
	}
	v.navigateSession(id, workspace)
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
