package worker

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"shioji/internal/domain"
	"shioji/internal/protocol"
)

const (
	sessionRefMaxLimit      = 24
	sessionRefMaxItems      = 12
	sessionRefMaxItemRunes  = 600
	sessionRefMaxTotalBytes = 24 << 10
)

// searchSessionReferences searches sessions strictly owned by this worker's
// device. Cross-device sessions never exist in s.store and cannot be referenced.
func (s *Server) searchSessionReferences(q protocol.SessionReferenceSearchQuery) (protocol.SessionReferenceSearchResult, error) {
	if _, err := s.store.Workspace(q.WorkspaceID); err != nil {
		return protocol.SessionReferenceSearchResult{}, err
	}
	snap, err := s.store.Snapshot()
	if err != nil {
		return protocol.SessionReferenceSearchResult{}, err
	}
	wsNames := make(map[string]string, len(snap.Workspaces))
	wsArchived := make(map[string]bool, len(snap.Workspaces))
	for _, w := range snap.Workspaces {
		wsNames[w.ID] = w.Name
		wsArchived[w.ID] = w.Archived
	}
	limit := q.Limit
	if limit <= 0 || limit > sessionRefMaxLimit {
		limit = 12
	}
	needle := strings.ToLower(strings.TrimSpace(q.Query))
	var matches []protocol.SessionReferenceCandidate
	for _, sess := range snap.Sessions {
		if sess.Archived || wsArchived[sess.WorkspaceID] {
			continue
		}
		if q.ExcludeSessionID != "" && sess.ID == q.ExcludeSessionID {
			continue
		}
		title := strings.TrimSpace(sess.Title)
		if title == "" {
			title = "未命名会话"
		}
		wsName := wsNames[sess.WorkspaceID]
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
		matches = append(matches, protocol.SessionReferenceCandidate{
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
	return protocol.SessionReferenceSearchResult{Sessions: matches}, nil
}

// snapshotSessionReference captures an immutable bounded summary of a
// same-device session as a SessionReferenceResource stored in the requesting
// workspace's attachment repository.
func (s *Server) snapshotSessionReference(q protocol.SessionReferenceSnapshotQuery) (domain.Attachment, error) {
	w, err := s.store.Workspace(q.WorkspaceID)
	if err != nil {
		return domain.Attachment{}, err
	}
	if w.Archived {
		return domain.Attachment{}, errors.New("请先恢复工作区再引用会话")
	}
	detail, err := s.store.Session(q.TargetSessionID, 0, 200)
	if err != nil {
		return domain.Attachment{}, errors.New("仅可引用当前设备上的已有会话")
	}
	targetWS, _ := s.store.Workspace(detail.Session.WorkspaceID)
	title := strings.TrimSpace(detail.Session.Title)
	if title == "" {
		title = "未命名会话"
	}

	var b strings.Builder
	fmt.Fprintf(&b, "Referenced Session: %s\n", title)
	fmt.Fprintf(&b, "Session ID: %s\n", detail.Session.ID)
	if targetWS.Name != "" {
		fmt.Fprintf(&b, "Workspace: %s\n", targetWS.Name)
	}
	if detail.Session.GitBranch != "" {
		fmt.Fprintf(&b, "Branch: %s\n", detail.Session.GitBranch)
	}
	fmt.Fprintf(&b, "Status: %s\n", detail.Session.Status)
	fmt.Fprintf(&b, "Snapshot At: %s\n", time.Now().UTC().Format(time.RFC3339))

	// Collect up to sessionRefMaxItems most recent user/assistant messages.
	var relevant []domain.Item
	for _, it := range detail.Items {
		if it.Kind != "user" && it.Kind != "assistant" {
			continue
		}
		if strings.TrimSpace(it.Text) == "" {
			continue
		}
		relevant = append(relevant, it)
	}
	if len(relevant) > sessionRefMaxItems {
		relevant = relevant[len(relevant)-sessionRefMaxItems:]
	}
	if len(relevant) > 0 {
		b.WriteString("\nRecent Conversation Excerpts:\n")
		for _, it := range relevant {
			excerpt := truncateRunes(strings.TrimSpace(it.Text), sessionRefMaxItemRunes)
			entry := fmt.Sprintf("\n[%s]\n%s\n", it.Kind, excerpt)
			if b.Len()+len(entry) > sessionRefMaxTotalBytes {
				b.WriteString("\n[...truncated]\n")
				break
			}
			b.WriteString(entry)
		}
	}

	name := sanitizeInlineRefName("会话：" + title)
	return s.attachments.SaveInlineReferenceForWorkspace(
		q.WorkspaceID,
		domain.SessionReferenceResource,
		name,
		"session:"+detail.Session.ID,
		[]byte(b.String()),
	)
}

func truncateRunes(s string, maxRunes int) string {
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	runes := []rune(s)
	return string(runes[:maxRunes]) + "…"
}

func sanitizeInlineRefName(name string) string {
	r := strings.NewReplacer("/", " ", "\\", " ", "\r", " ", "\n", " ", "\x00", "")
	clean := strings.TrimSpace(r.Replace(name))
	if clean == "" {
		return "引用"
	}
	runes := []rune(clean)
	if len(runes) > 64 {
		clean = string(runes[:64]) + "…"
	}
	return clean
}
