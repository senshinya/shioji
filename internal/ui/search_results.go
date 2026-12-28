package ui

import "slices"

// For a refresh of the same query, keep surviving choices in their slots.
// Fill vacancies in device order. All values, including details, come from
// the fresh response; the next query uses the normal ranking again.
func stableSearchResults[T, K comparable](shown, fresh []T, key func(T) K) []T {
	if len(shown) == 0 || len(fresh) == 0 || slices.Equal(shown, fresh) {
		return fresh
	}
	slots := make(map[K]int, min(len(shown), len(fresh)))
	for i, item := range shown[:min(len(shown), len(fresh))] {
		slots[key(item)] = i
	}
	rows := make([]T, len(fresh))
	filled := make([]bool, len(fresh))
	var pending []T
	for _, item := range fresh {
		if i, ok := slots[key(item)]; ok && !filled[i] {
			rows[i], filled[i] = item, true
		} else {
			pending = append(pending, item)
		}
	}
	for i, taken := range filled {
		if !taken {
			rows[i], pending = pending[0], pending[1:]
		}
	}
	return rows
}
