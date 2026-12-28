package protocol

import (
	"sort"
	"strings"
	"time"

	"shioji/internal/domain"
)

// Match uses the same ranking on the worker and in the composer's synchronized
// catalog. The latter may contain workspaces from several devices.
func (q SessionReferenceSearchQuery) Match(snap domain.Snapshot) []SessionReferenceCandidate {
	var owner string
	for _, w := range snap.Workspaces {
		if w.ID == q.WorkspaceID && !w.Archived {
			owner = w.DeviceID
			break
		}
	}
	if owner == "" {
		return nil
	}
	wsNames := make(map[string]string)
	for _, w := range snap.Workspaces {
		if w.DeviceID == owner && !w.Archived {
			wsNames[w.ID] = w.Name
		}
	}
	limit := q.Limit
	if limit <= 0 || limit > 24 {
		limit = 12
	}
	needle := strings.ToLower(strings.TrimSpace(q.Query))
	var matches []SessionReferenceCandidate
	for _, sess := range snap.Sessions {
		wsName, owned := wsNames[sess.WorkspaceID]
		if !owned || sess.Archived {
			continue
		}
		if q.ExcludeSessionID != "" && sess.ID == q.ExcludeSessionID {
			continue
		}
		title := strings.TrimSpace(sess.Title)
		if title == "" {
			title = "未命名会话"
		}
		if needle != "" {
			hay := strings.ToLower(title + " " + wsName + " " + sess.GitBranch + " " + sess.ID)
			if !strings.Contains(hay, needle) {
				continue
			}
		}
		var updatedAt time.Time
		if sess.Completion != nil {
			updatedAt = sess.Completion.CompletedAt
		}
		matches = append(matches, SessionReferenceCandidate{
			SessionID:     sess.ID,
			WorkspaceID:   sess.WorkspaceID,
			WorkspaceName: wsName,
			Title:         title,
			Status:        string(sess.Status),
			Branch:        sess.GitBranch,
			UpdatedAt:     updatedAt,
		})
	}
	sort.Slice(matches, func(i, j int) bool {
		if matches[i].WorkspaceID == q.WorkspaceID && matches[j].WorkspaceID != q.WorkspaceID {
			return true
		}
		if matches[j].WorkspaceID == q.WorkspaceID && matches[i].WorkspaceID != q.WorkspaceID {
			return false
		}
		return matches[i].UpdatedAt.After(matches[j].UpdatedAt)
	})
	if len(matches) > limit {
		matches = matches[:limit]
	}
	return matches
}
