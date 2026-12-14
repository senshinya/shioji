package mobileclient

import (
	"errors"
	"slices"

	"shioji/internal/domain"
)

type WorkspaceOrder struct {
	Location WorkspaceLocation `json:"location"`
}

type NavigationOrder []WorkspaceOrder

func (order NavigationOrder) Locations() []WorkspaceLocation {
	locations := make([]WorkspaceLocation, len(order))
	for i, item := range order {
		locations[i] = item.Location
	}
	return locations
}

// Observe keeps the workspace picker stable across partial or offline catalogs.
// The session list derives its sections and ordering directly from current activity.
func (order NavigationOrder) Observe(catalog domain.Snapshot) (NavigationOrder, bool) {
	if catalog.DeviceID == "" || len(catalog.Workspaces) == 0 {
		return order, false
	}
	known := make(map[WorkspaceLocation]bool, len(order))
	for _, item := range order {
		known[item.Location] = true
	}
	next := slices.Clip(order)
	for _, workspace := range catalog.Workspaces {
		if workspace.ID == "" || workspace.DeviceID != catalog.DeviceID {
			continue
		}
		location := WorkspaceLocation{DeviceID: workspace.DeviceID, WorkspaceID: workspace.ID}
		if !known[location] {
			next = append(next, WorkspaceOrder{Location: location})
			known[location] = true
		}
	}
	if len(next) == len(order) {
		return order, false
	}
	return next, true
}

// ReorderVisible replaces only the slots edited in the native list. This
// preserves missing and newly arrived rows as well as the ordinary pin positions.
func ReorderVisible[T comparable](full, before, after []T) ([]T, error) {
	stale := errors.New("列表顺序已变化，请重新排列")
	if len(before) != len(after) {
		return nil, stale
	}
	included := make(map[T]bool, len(before))
	for _, value := range before {
		included[value] = true
	}
	if len(included) != len(before) {
		return nil, stale
	}
	seen := make(map[T]bool, len(after))
	for _, value := range after {
		if !included[value] || seen[value] {
			return nil, stale
		}
		seen[value] = true
	}
	next := slices.Clone(full)
	at := 0
	for i, value := range full {
		if included[value] {
			if at >= len(before) || before[at] != value {
				return nil, stale
			}
			next[i] = after[at]
			at++
		}
	}
	if at != len(before) {
		return nil, stale
	}
	return next, nil
}
