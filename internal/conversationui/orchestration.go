package conversationui

import (
	"cmp"
	"fmt"
	"strings"

	"shioji/internal/domain"
)

// DelegationReportSummary describes the compact single-line presentation of a
// coalesced delegation batch report (either merged into a work-continuation
// row or displayed standalone for an interim milestone).
type DelegationReportSummary struct {
	Prefix    string
	Issue     string
	Suffix    string
	IssueTone string // "", "danger", "warning"
	Count     int
	Completed int
	Failed    int
	Blocked   int
	Stopped   int
	Interim   int
}

// FullText returns the plain concatenated single-line caption for accessible
// labels and font-metric measurements.
func (s DelegationReportSummary) FullText() string {
	return s.Prefix + s.Issue + s.Suffix
}

// OrderContinuationItems puts automatic continuation markers before hooks
// and compaction records that arrived before the turn was confirmed.
func OrderContinuationItems(items []domain.Item) []domain.Item {
	var markers map[string]int
	for i := range items {
		item := &items[i]
		// Process projection already ordered the entire page. Moving a
		// marker again would lift it above its own disclosure.
		if item.Kind == ProcessHeader {
			return items
		}
		if domain.ContinuationPresentation(item.Presentation) && item.TurnID != "" {
			if markers == nil {
				markers = make(map[string]int)
			}
			markers[item.TurnID] = i
		}
	}
	for i, item := range items {
		if len(markers) == 0 {
			return items
		}
		index, ok := markers[item.TurnID]
		if !ok {
			continue
		}
		if index == i {
			delete(markers, item.TurnID)
			continue
		}
		ordered := append(make([]domain.Item, 0, len(items)), items[:i]...)
		for _, entry := range items[i:] {
			if at, pending := markers[entry.TurnID]; pending {
				ordered = append(ordered, items[at])
				delete(markers, entry.TurnID)
			}
			if !domain.ContinuationPresentation(entry.Presentation) || entry.TurnID == "" {
				ordered = append(ordered, entry)
			}
		}
		return ordered
	}
	return items
}

// MergeDelegationBatchReports folds any delegation_batch_report item that is
// immediately followed (ignoring history spacers) by a WorkContinuationPresentation
// marker into that continuation item so the transcript renders a single compact,
// expandable continuation line instead of duplicate report + wakeup rows.
//
// It returns the projected items and an optional map[continuationItemID]reportItemID
// so callers can preserve arrival motion and disclosure identity across live
// report -> wakeup hydration. When no pair exists, items is returned unchanged
// with zero allocation.
func MergeDelegationBatchReports(items []domain.Item) ([]domain.Item, map[string]string) {
	if len(items) < 2 {
		return items, nil
	}
	var out []domain.Item
	var absorbed map[string]string
	skip := make(map[int]bool)

	for i := 0; i < len(items); i++ {
		if skip[i] {
			continue
		}
		it := items[i]
		if it.Kind == "delegation_batch_report" && it.DelegationReport != nil && len(it.DelegationReport.Events) > 0 {
			j := i + 1
			for j < len(items) && domain.HistorySpacer(items[j]) {
				j++
			}
			if j < len(items) && items[j].DelegationReport == nil && domain.ContinuationMarker(items[j]) && items[j].Presentation == domain.WorkContinuationPresentation {
				if out == nil {
					out = make([]domain.Item, 0, len(items)-1)
					out = append(out, items[:i]...)
				}
				if absorbed == nil {
					absorbed = make(map[string]string)
				}
				absorbed[items[j].ID] = it.ID
				// Copy any intervening spacers untouched, then emit the merged continuation item.
				for k := i + 1; k < j; k++ {
					out = append(out, items[k])
					skip[k] = true
				}
				merged := items[j]
				merged.DelegationReport = it.DelegationReport
				out = append(out, merged)
				skip[j] = true
				continue
			}
		}
		if out != nil {
			out = append(out, it)
		}
	}
	if out == nil {
		return items, nil
	}
	return out, absorbed
}

// FormatDelegationReportSummary builds the compact Option A single-line caption
// for a delegation report. When wakesParent is true, the caption merges the
// report summary with the auto-continue notice; otherwise it renders a quiet
// standalone milestone line.
func FormatDelegationReportSummary(rep *domain.DelegationBatchReport, wakesParent bool, fallbackName string) DelegationReportSummary {
	if rep == nil || len(rep.Events) == 0 {
		name := strings.TrimSpace(fallbackName)
		if name == "" {
			name = "后台任务已完成，自动继续"
		}
		return DelegationReportSummary{Prefix: name}
	}
	s := DelegationReportSummary{Count: len(rep.Events)}
	for _, ev := range rep.Events {
		switch ev.State {
		case domain.DelegatedStateCompleted:
			s.Completed++
		case domain.DelegatedStateFailed, domain.DelegatedStateCircuitBroken:
			s.Failed++
		case "blocked", domain.DelegatedStateWaiting:
			s.Blocked++
		case domain.DelegatedStateStopped:
			s.Stopped++
		default:
			s.Interim++
		}
	}

	var issueParts []string
	if s.Failed > 0 {
		issueParts = append(issueParts, fmt.Sprintf("%d 项失败", s.Failed))
		s.IssueTone = "danger"
	}
	if s.Blocked > 0 {
		issueParts = append(issueParts, fmt.Sprintf("%d 项阻塞", s.Blocked))
		if s.IssueTone == "" {
			s.IssueTone = "warning"
		}
	}
	issueText := strings.Join(issueParts, " · ")

	wakesParent = wakesParent || rep.WakesParent
	if wakesParent {
		if issueText != "" {
			s.Prefix = fmt.Sprintf("%d 个子会话回报（", s.Count)
			s.Issue = issueText
			s.Suffix = "），自动继续"
			return s
		}
		if s.Count == 1 {
			if title := strings.TrimSpace(rep.Events[0].Title); title != "" {
				s.Prefix = "受管子会话已完成，自动继续 · " + title
				return s
			}
		}
		s.Prefix = fmt.Sprintf("%d 个子会话已完成，自动继续", s.Count)
		return s
	}

	if s.Count == 1 {
		title := strings.TrimSpace(rep.Events[0].Title)
		if title != "" {
			switch {
			case s.Failed > 0:
				s.Prefix = "子会话回报 · " + title + " · "
				s.Issue = "失败"
				s.IssueTone = "danger"
			case s.Blocked > 0:
				s.Prefix = "子会话回报 · " + title + " · "
				s.Issue = "已阻塞"
				s.IssueTone = "warning"
			case s.Completed > 0:
				s.Prefix = "子会话已完成 · " + title
			case s.Stopped > 0:
				s.Prefix = "子会话已停止 · " + title
			default:
				s.Prefix = "子会话进展 · " + title
			}
			return s
		}
	}

	if issueText != "" {
		if s.Completed > 0 {
			s.Prefix = fmt.Sprintf("收到 %d 个子会话汇报 · %d 项已完成 · ", s.Count, s.Completed)
		} else {
			s.Prefix = fmt.Sprintf("收到 %d 个子会话汇报 · ", s.Count)
		}
		s.Issue = issueText
		return s
	}
	if s.Completed == s.Count {
		s.Prefix = fmt.Sprintf("收到 %d 个子会话汇报 · %d 项已完成", s.Count, s.Completed)
		return s
	}
	s.Prefix = fmt.Sprintf("收到 %d 个子会话汇报", s.Count)
	return s
}

// Only execution notices can borrow a nearby turn. Workspace migrations
// and device handoffs remain independent events even between two replies.
func processNotice(item *domain.Item) bool {
	if item.DelegationReport != nil || item.DelegationGroup != nil {
		return true
	}
	if item.SystemNotice != nil {
		switch item.SystemNotice.Category {
		case "config_warning", "mcp_signin", "mcp_startup", "model_rerouted", "informational", "persistence_warning", "compaction":
			return true
		}
	}
	return false
}

// Match reports to wakeups before a process heading can separate the pair.
func processActivities(items []domain.Item) []domain.Item {
	var out []domain.Item
	var previous string
	var continuation, late bool
	cursor := 0
	for i := range items {
		item := &items[i]
		if item.WorkID != "" {
			continue
		}
		if domain.ContinuationPresentation(item.Presentation) {
			continuation = true
		}
		// The worker links a dispatching wakeup to its turn on acceptance.
		pending := item.Presentation == domain.WorkContinuationPresentation && item.TurnID == "" && item.Status == "dispatching"
		drop := pending || domain.HiddenNotice(*item)
		turn := item.TurnID
		if !drop && processNotice(item) {
			if turn == "" {
				switch {
				case item.DelegationReport != nil && len(item.DelegationReport.Events) > 0:
					turn = item.DelegationReport.Events[0].ParentTurnID
				case item.DelegationGroup != nil && len(item.DelegationGroup.Children) > 0:
					turn = item.DelegationGroup.Children[0].ParentTurnID
				}
				turn = cmp.Or(turn, previous)
			}
			late = late || turn != "" && previous != "" && turn != previous
		} else if !drop {
			previous = turn
		}
		if !drop && turn == item.TurnID {
			continue
		}
		if out == nil {
			out = make([]domain.Item, 0, len(items))
		}
		out = append(out, items[cursor:i]...)
		if !drop {
			cp := *item
			cp.TurnID = turn
			out = append(out, cp)
		}
		cursor = i + 1
	}
	if out != nil {
		items = append(out, items[cursor:]...)
	}
	if continuation {
		items, _ = MergeDelegationBatchReports(OrderContinuationItems(items))
	}
	if late {
		items = placeLateNotices(items)
	}
	return items
}

// Reunite a delayed report with the last loaded row of its own turn.
// If that turn isn't on this page, keep the report inside the process
// where it arrived. Only the display copy borrows that turn's ID.
func placeLateNotices(items []domain.Item) []domain.Item {
	tail := make(map[string]int)
	for i := range items {
		it := &items[i]
		if it.TurnID != "" && it.WorkID == "" && (!processNotice(it) || domain.ContinuationMarker(*it)) {
			tail[it.TurnID] = i
		}
	}
	previous := -1
	var after map[int][]int
	var moved []bool
	for i := range items {
		it := &items[i]
		if it.WorkID != "" {
			continue
		}
		if !processNotice(it) || domain.ContinuationMarker(*it) {
			previous = i
			continue
		}
		if previous < 0 || items[previous].TurnID == "" || it.TurnID == items[previous].TurnID {
			continue
		}
		at, loaded := tail[it.TurnID]
		if !loaded {
			at = previous
		} else if at >= i {
			continue
		}
		if after == nil {
			after = make(map[int][]int)
			moved = make([]bool, len(items))
		}
		after[at] = append(after[at], i)
		moved[i] = true
	}
	if after == nil {
		return items
	}
	out := make([]domain.Item, 0, len(items))
	for i := range items {
		if !moved[i] {
			out = append(out, items[i])
		}
		for _, j := range after[i] {
			notice := items[j]
			notice.TurnID = items[i].TurnID
			out = append(out, notice)
		}
	}
	return out
}
