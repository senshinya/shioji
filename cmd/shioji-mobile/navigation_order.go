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
