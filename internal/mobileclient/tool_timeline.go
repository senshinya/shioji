package mobileclient

import (
	"slices"

	"shioji/internal/app"
	"shioji/internal/domain"
)

type ToolGroupOutcome string

const (
	ToolGroupCompleted ToolGroupOutcome = "completed"
	ToolGroupEnded     ToolGroupOutcome = "ended"
)

type ToolGroup struct {
	Key               string
	Count             int
	Open, Ended, Live bool
	Outcome           ToolGroupOutcome
}

type ToolTimeline struct {
	disclosures map[string]app.ToolDisclosure
}

func (t *ToolTimeline) Toggle(key string) {
	if state, ok := t.disclosures[key]; ok {
		t.disclosures[key] = state.Toggle()
	}
}

// ResetDisclosures clears remembered per-group disclosures so the next Groups
// projection folds historical tool groups and expands only the latest active one.
func (t *ToolTimeline) ResetDisclosures() {
	t.disclosures = nil
}

// Groups keeps disclosures outside virtual list rows. Completion changes the
// heading, while visible content seals a group and folds it only once.
func (t *ToolTimeline) Groups(items []domain.Item, rows []TranscriptRow, detail domain.SessionDetail, observeLatest, collapse bool) map[int]ToolGroup {
	if len(items) == 0 {
		return nil
	}
	initial := t.disclosures == nil
	if initial {
		t.disclosures = make(map[string]app.ToolDisclosure)
	}
	var activeTurn string
	turns := make(map[string]domain.ExecutionState, len(detail.Turns))
	for _, turn := range detail.Turns {
		turns[turn.ID] = turn.Status
		if turn.Status.Active() && observeLatest {
			activeTurn = turn.ID
		}
	}
	live := LatestTurnActivity(items, activeTurn)
	// Locate an empty reply or reasoning in history, but find its preceding
	// group in the visible transcript. A call moved to background work is
	// still in history and can no longer own the group's indicator by ID.
	if i := app.LatestTurnActivityIndex(detail.Items, activeTurn, true); i >= 0 && domain.HistorySpacer(detail.Items[i]) {
		for j := len(items) - 1; j >= 0; j-- {
			item := &items[j]
			if item.Order > detail.Items[i].Order || item.WorkID != "" || transcriptSpacer(*item) {
				continue
			}
			if item.TurnID == activeTurn && domain.ToolGroupMember(*item) {
				live = item
			}
			break
		}
	}
	lastContent := -1
	for _, row := range slices.Backward(rows) {
		if row.Footer != "" || row.tool.ID != "" {
			continue
		}
		for i := row.End - 1; i >= row.First; i-- {
			item := items[i]
			if !transcriptSpacer(item) && (item.Kind != "user" || acceptedReplyInput(item)) {
				lastContent = i
				break
			}
		}
		if lastContent >= 0 {
			break
		}
	}
	groups := make(map[int]ToolGroup)
	for _, row := range rows {
		span := row.tool
		if span.ID == "" {
			continue
		}
		first := items[row.First]
		group := ToolGroup{Key: "tool-group:" + span.ID, Count: span.Count}
		switch turns[first.TurnID] {
		case domain.ExecutionCompleted, domain.ExecutionFailed, domain.ExecutionInterrupted, domain.ExecutionAbandoned:
			group.Ended = true
		}
		outcome := ToolGroupCompleted
		unfinished := false
		for _, item := range items[row.First:row.End] {
			if item.Kind == "tool" {
				unfinished = unfinished || !item.Final
				if item.Status != "completed" || item.ExitCode != nil && *item.ExitCode != 0 {
					outcome = ToolGroupEnded
				}
			}
			if live != nil && live.ID == item.ID && row.End > lastContent {
				group.Live = true
			}
		}
		// Final call records cannot seal a running tail. More calls may still
		// join it until later content arrives or the turn itself ends.
		if (group.Ended || row.End <= lastContent) && !unfinished && span.Count == span.Loaded {
			group.Outcome = outcome
		}
		state, known := t.disclosures[group.Key]
		if !known {
			state = app.ToolClosedBeforeProse
			if group.Live && !collapse && (!initial || span.Unfinished) {
				state = app.ToolOpenedBeforeProse
			}
		}
		// An input steered into the running turn is not a prose reply.
		steered := row.End < len(items) && items[row.End].TurnID == first.TurnID && items[row.End].Kind == "user"
		if row.End <= lastContent && !steered {
			state = state.ObserveProse()
		}
		t.disclosures[group.Key] = state
		group.Open = !state.Closed()
		groups[row.First] = group
	}
	return groups
}

// LiveEmptyReasoningIndex locates the current thinking placeholder before
// ConversationItems removes invisible records from the display list.
func LiveEmptyReasoningIndex(items []domain.Item, turnID string) int {
	latest := app.LatestTurnActivityIndex(items, turnID, true)
	if latest >= 0 && domain.ReasoningSummary(items[latest]) && !items[latest].Final && domain.HistorySpacer(items[latest]) {
		return latest
	}
	return -1
}

func LatestTurnActivity(items []domain.Item, turnID string) *domain.Item {
	if turnID == "" {
		return nil
	}
	var latest *domain.Item
	for i, item := range slices.Backward(items) {
		if item.TurnID != turnID || item.WorkID != "" {
			continue
		}
		switch item.Kind {
		case "tool", "assistant", "reasoning", "activity":
			if latest == nil || item.ActivityOrder > latest.ActivityOrder {
				latest = &items[i]
			}
		}
	}
	return latest
}

// WorkGroups projects tool-group disclosures and outcomes for a subagent
// transcript, matching ToolTimeline.Groups for main sessions.
func (t *ToolTimeline) WorkGroups(items []domain.Item, rows []TranscriptRow, active, observeLatest, collapse bool) map[int]ToolGroup {
	if len(items) == 0 {
		return nil
	}
	initial := t.disclosures == nil
	if initial {
		t.disclosures = make(map[string]app.ToolDisclosure)
	}
	lastContent := -1
	for _, row := range slices.Backward(rows) {
		if row.Footer != "" || row.tool.ID != "" {
			continue
		}
		for i := row.End - 1; i >= row.First; i-- {
			item := items[i]
			if !transcriptSpacer(item) {
				lastContent = i
				break
			}
		}
		if lastContent >= 0 {
			break
		}
	}
	lastToolStart := -1
	for _, row := range slices.Backward(rows) {
		if row.Footer == "" && row.tool.ID != "" {
			lastToolStart = row.First
			break
		}
	}
	groups := make(map[int]ToolGroup)
	for _, row := range rows {
		span := row.tool
		if span.ID == "" {
			continue
		}
		group := ToolGroup{Key: "tool-group:" + span.ID, Count: span.Count, Ended: !active}
		outcome := ToolGroupCompleted
		unfinished := false
		for _, item := range items[row.First:row.End] {
			if item.Kind == "tool" {
				unfinished = unfinished || !item.Final
				if item.Status != "completed" || item.ExitCode != nil && *item.ExitCode != 0 {
					outcome = ToolGroupEnded
				}
			}
		}
		if active && observeLatest && row.First == lastToolStart && row.End > lastContent {
			group.Live = true
		}
		if (group.Ended || row.End <= lastContent) && !unfinished && span.Count == span.Loaded {
			group.Outcome = outcome
		}
		state, known := t.disclosures[group.Key]
		if !known {
			state = app.ToolClosedBeforeProse
			if group.Live && !collapse && (!initial || span.Unfinished) {
				state = app.ToolOpenedBeforeProse
			}
		}
		if row.End <= lastContent {
			state = state.ObserveProse()
		}
		t.disclosures[group.Key] = state
		group.Open = !state.Closed()
		groups[row.First] = group
	}
	return groups
}
