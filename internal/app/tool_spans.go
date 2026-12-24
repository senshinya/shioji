package app

import (
	"slices"
	"strings"

	"shioji/internal/domain"
)

// LatestTurnActivityIndex selects the latest start before invisible items
// are removed. A caption follows the active turn across insertions, while a
// hidden row can only attach to a group after the latest accepted input.
func LatestTurnActivityIndex(items []domain.Item, turnID string, afterInput bool) int {
	if turnID == "" {
		return -1
	}
	latest := -1
	for i := len(items) - 1; i >= 0; i-- {
		item := &items[i]
		if item.TurnID != turnID || item.WorkID != "" {
			continue
		}
		if afterInput && item.Kind == "user" && (item.Status == "sent" || item.Status == "") {
			break
		}
		// Scanning backwards already breaks ties in favor of the later row.
		// Once a candidate wins, older starts cannot change the caption.
		if latest >= 0 && item.ActivityOrder <= items[latest].ActivityOrder {
			continue
		}
		// Finishing an empty reply does not undo its start. Older history
		// without activity metadata falls back to visible text in display order.
		if item.Kind == "assistant" {
			if item.ActivityOrder == 0 && (strings.TrimSpace(item.Text) == "" || domain.HistorySpacer(*item)) {
				continue
			}
		} else if !domain.ToolGroupMember(*item) {
			continue
		}
		latest = i
	}
	return latest
}

// ToolSpan is a consecutive run of tool calls and contiguous public reasoning
// summaries from one turn, including leading summaries immediately before the
// first tool call (or continuing an unloaded tool group). Count includes calls
// outside the loaded window.
type ToolSpan struct {
	ID         string
	End        int
	Count      int
	Loaded     int
	Unfinished bool
}

func ToolSpans(items []domain.Item, history *domain.HistoryWindow, spacer func(domain.Item) bool) map[int]ToolSpan {
	var groups []domain.HistoryToolGroup
	if history != nil {
		for _, hint := range history.Groups {
			// An older worker can report one group across a loaded boundary.
			// Its ID and total cannot describe the distinct visible groups.
			if !slices.ContainsFunc(items, func(item domain.Item) bool {
				return item.Order >= hint.First && item.Order <= hint.Last &&
					(item.TurnID != hint.TurnID || !domain.ToolGroupMember(item) && !spacer(item))
			}) {
				groups = append(groups, hint)
			}
		}
	}
	var spans map[int]ToolSpan
	for i := 0; i < len(items); {
		first := &items[i]
		if !domain.ToolGroupMember(*first) || spacer(*first) {
			i++
			continue
		}
		span := ToolSpan{End: i}
		for span.End < len(items) {
			item := &items[span.End]
			if item.TurnID != first.TurnID || !domain.ToolGroupMember(*item) && !spacer(*item) {
				break
			}
			if item.Kind == "tool" {
				if span.ID == "" {
					span.ID = item.ID
				}
				span.Loaded++
			}
			span.Unfinished = span.Unfinished || !item.Final && !spacer(*item)
			span.End++
		}
		span.Count = span.Loaded
		if first.Order > 0 {
			identified := false
			for _, hint := range groups {
				if hint.TurnID != first.TurnID || hint.Last < first.Order || hint.First > items[span.End-1].Order {
					continue
				}
				loaded := 0
				for _, item := range items[i:span.End] {
					if item.Kind == "tool" && item.Order >= hint.First && item.Order <= hint.Last {
						loaded++
					}
				}
				span.Count += max(0, hint.Count-loaded)
				if !identified {
					span.ID = hint.ID
					identified = true
				}
			}
		}
		if span.ID != "" && span.Count > 0 {
			if spans == nil {
				spans = make(map[int]ToolSpan)
			}
			spans[i] = span
		}
		i = span.End
	}
	return spans
}
