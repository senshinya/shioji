//go:build ios || android

package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/mobileclient"
)

type navigationOrderRow struct {
	Title  string `json:"title"`
	Detail string `json:"detail,omitempty"`
}

func (a *mobileApp) orderFile() string {
	return filepath.Join(a.rootDirectory, "navigation-order.json")
}

func (a *mobileApp) loadNavigationOrder() {
	raw, err := os.ReadFile(a.orderFile())
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	if err == nil {
		err = json.Unmarshal(raw, &a.navigationOrder)
	}
	if err != nil {
		a.navigationOrder = nil
		a.navigationOrderLoadError = err
		a.sessionListNotice = "无法读取列表顺序"
	}
}

func (a *mobileApp) saveNavigationOrder(order mobileclient.NavigationOrder) error {
	if !a.preview {
		if a.rootDirectory == "" {
			return errors.New("设备存储不可用")
		}
		if a.navigationOrderLoadError != nil {
			return a.navigationOrderLoadError
		}
		data, err := json.Marshal(order)
		if err != nil {
			return err
		}
		if err := app.WriteState(a.orderFile(), data); err != nil {
			return err
		}
	}
	a.navigationOrder = order
	return nil
}

func (a *mobileApp) observeNavigationOrder(catalog domain.Snapshot) {
	if a.preview || a.rootDirectory == "" || a.navigationOrderLoadError != nil {
		return
	}
	if order, changed := a.navigationOrder.Observe(catalog); changed {
		if err := a.saveNavigationOrder(order); err != nil {
			a.sessionListNotice = "无法保存列表顺序"
		}
	}
}

// Seed the displayed rows even in a preview or while using a cached catalog.
func (a *mobileApp) currentNavigationOrder() mobileclient.NavigationOrder {
	order := a.navigationOrder
	for _, catalog := range a.browseCatalogs() {
		order, _ = order.Observe(catalog.Snapshot)
	}
	return order
}

func (a *mobileApp) orderedWorkspaces(catalogs []mobileclient.DeviceCatalog) []sessionWorkspaceChoice {
	choices := sessionWorkspaceChoices(catalogs)
	positions := navigationRanks(a.navigationOrder.Locations())
	slices.SortStableFunc(choices, func(a, b sessionWorkspaceChoice) int {
		return navigationRank(positions, a.location) - navigationRank(positions, b.location)
	})
	return choices
}

func navigationRanks[T comparable](items []T) map[T]int {
	rank := make(map[T]int, len(items))
	for i, item := range items {
		rank[item] = i
	}
	return rank
}

func navigationRank[T comparable](ranks map[T]int, item T) int {
	if rank, ok := ranks[item]; ok {
		return rank
	}
	return len(ranks)
}

func moveMobileRow[T comparable](rows []T, from, to T) []T {
	first, last := slices.Index(rows, from), slices.Index(rows, to)
	if first < 0 || last < 0 || first == last {
		return nil
	}
	moved := slices.Clone(rows)
	moved = slices.Delete(moved, first, first+1)
	return slices.Insert(moved, last, from)
}

func mobileOrderDrop[T comparable](row ui.Element, target T, move func(T)) {
	overSig := ui.NewSignal(false)
	row.Style(s.Dynamic(func() s.Attr {
		if overSig.Get() {
			return s.Background(mobilePalette.selected)
		}
		return s.Of()
	}))
	row.OnDragOver(func(source T, over bool) {
		overSig.Set(over && source != target)
	})
	row.OnDrop(func(source T, _ ui.Point) {
		overSig.Set(false)
		if source != target {
			move(source)
		}
	})
}

func mobileOrderGrip[T comparable](title string, source T) ui.Element {
	dragging := ui.NewSignal(false)
	return iconButton(title, reorderGripSymbol, 14, nil).KeepFocus().Drag(source).OnDragging(dragging.Set).Style(
		s.Cursor(s.CursorGrab),
		ui.LiveOpacity(func() float32 {
			if dragging.Get() {
				return .4
			}
			return 1
		}),
	)
}

func (a *mobileApp) moveWorkspace(from, to mobileclient.WorkspaceLocation) {
	workspaces := a.scopedWorkspaces(a.orderedWorkspaces(a.browseCatalogs()))
	before := make([]mobileclient.WorkspaceLocation, 0, len(workspaces))
	for _, workspace := range workspaces {
		before = append(before, workspace.location)
	}
	if after := moveMobileRow(before, from, to); after != nil {
		order, err := a.currentNavigationOrder().ReorderWorkspaces(before, after)
		if err == nil {
			err = a.saveNavigationOrder(order)
		}
		if err != nil {
			a.sessionListNotice = "无法保存工作区顺序：" + err.Error()
		}
		a.refresh()
	}
}

type mobileWorkspaceSessionDrag struct{ ref app.SessionLocation }

func (a *mobileApp) moveWorkspaceSession(from, to app.SessionLocation) {
	scope := mobileclient.WorkspaceLocation{DeviceID: to.DeviceID, WorkspaceID: to.WorkspaceID}
	if from.DeviceID != scope.DeviceID || from.WorkspaceID != scope.WorkspaceID {
		return
	}
	order := a.currentNavigationOrder()
	catalog := a.sessionCatalog(scope.DeviceID).Snapshot
	active := make(map[string]bool)
	for _, session := range catalog.Sessions {
		ref := app.SessionLocation{DeviceID: scope.DeviceID, WorkspaceID: session.WorkspaceID, SessionID: session.ID}
		if session.WorkspaceID == scope.WorkspaceID && !session.Archived && !a.isSessionPinned(ref) {
			active[session.ID] = true
		}
	}
	before := slices.DeleteFunc(slices.Clone(order.SessionIDs(scope)), func(id string) bool { return !active[id] })
	if after := moveMobileRow(before, from.SessionID, to.SessionID); after != nil {
		next, err := order.ReorderSessions(scope, before, after)
		if err == nil {
			err = a.saveNavigationOrder(next)
		}
		if err != nil {
			a.sessionListNotice = "无法保存会话顺序：" + err.Error()
		}
		a.refresh()
	}
}

func (a *mobileApp) movePin(from, to app.SessionLocation) {
	var before []app.SessionLocation
	for _, entry := range a.pinnedRows() {
		before = append(before, entry.pin)
	}
	if after := moveMobileRow(before, from, to); after != nil {
		pins, err := mobileclient.ReorderVisible(a.sessionPins, before, after)
		if err == nil {
			err = a.saveSessionPins(pins)
		}
		if err != nil {
			a.sessionListNotice = "无法保存置顶会话顺序：" + err.Error()
		}
		a.refresh()
	}
}

func (a *mobileApp) arrangeWorkspaces() {
	workspaces := a.scopedWorkspaces(a.orderedWorkspaces(a.browseCatalogs()))
	var rows []navigationOrderRow
	var before []mobileclient.WorkspaceLocation
	for _, workspace := range workspaces {
		detail := workspace.device
		if a.filter.DeviceID != "" {
			detail = ""
		}
		rows = append(rows, navigationOrderRow{Title: workspace.name, Detail: detail})
		before = append(before, workspace.location)
	}
	a.presentNavigationOrdering("排列工作区", rows, func(indices []int) error {
		catalogs := a.browseCatalogs()
		valid := make(map[mobileclient.WorkspaceLocation]bool)
		for _, workspace := range sessionWorkspaceChoices(catalogs) {
			valid[workspace.location] = true
		}
		after := make([]mobileclient.WorkspaceLocation, len(indices))
		for i, index := range indices {
			after[i] = before[index]
			if !valid[after[i]] {
				return errors.New("工作区已变化，请重新排列")
			}
		}
		order, err := a.currentNavigationOrder().ReorderWorkspaces(before, after)
		if err != nil {
			return err
		}
		if err := a.saveNavigationOrder(order); err != nil {
			return err
		}
		if !slices.Equal(before, after) {
			a.setSessionGrouping(groupByWorkspace, true)
		}
		return nil
	})
}

func (a *mobileApp) arrangePins() {
	var rows []navigationOrderRow
	var before []app.SessionLocation
	for _, entry := range a.pinnedRows() {
		rows = append(rows, navigationOrderRow{
			Title: entry.session.Title, Detail: strings.Trim(entry.workspace.Name+" · "+entry.address, " ·"),
		})
		before = append(before, entry.pin)
	}
	a.presentNavigationOrdering("排列置顶会话", rows, func(indices []int) error {
		after := make([]app.SessionLocation, len(indices))
		for i, index := range indices {
			after[i] = before[index]
			if _, _, ok := mobileclient.FindUnarchivedSession(a.sessionCatalog(after[i].DeviceID).Snapshot, after[i]); !ok {
				return errors.New("置顶会话已变化，请重新排列")
			}
		}
		pins, err := mobileclient.ReorderVisible(a.sessionPins, before, after)
		if err != nil {
			return err
		}
		return a.saveSessionPins(pins)
	})
}

func (a *mobileApp) presentNavigationOrdering(title string, rows []navigationOrderRow, apply func([]int) error) {
	if a.navigationOrderingOpen || len(rows) < 2 {
		return
	}
	a.navigationOrderingOpen = true
	a.cancelSessionListOpening()
	args := map[string]any{"home": a.home.NativeHandle(), "title": title, "rows": rows}
	go func() {
		var indices []int
		err := uikit.Call(context.Background(), "reorderNavigation", args, &indices)
		mygo.RunOnMain(func() {
			a.navigationOrderingOpen = false
			if err == nil && len(indices) == 0 {
				return
			}
			if err == nil {
				if len(indices) != len(rows) || slices.ContainsFunc(indices, func(i int) bool { return i < 0 || i >= len(rows) }) {
					err = errors.New("列表顺序已变化，请重新排列")
				} else {
					a.sessionListNotice = ""
					err = apply(indices)
				}
			}
			if err != nil {
				a.sessionListNotice = "无法保存列表顺序：" + err.Error()
			}
			a.refresh()
		})
	}()
}
