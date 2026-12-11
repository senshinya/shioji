package conversationui

import (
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
			if j < len(items) && domain.ContinuationMarker(items[j]) && items[j].Presentation == domain.WorkContinuationPresentation {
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
				if merged.DelegationReport == nil {
					cp := *it.DelegationReport
					merged.DelegationReport = &cp
				}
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
