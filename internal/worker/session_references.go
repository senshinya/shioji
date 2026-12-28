package worker

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"shioji/internal/domain"
	"shioji/internal/protocol"
)

const (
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
	return protocol.SessionReferenceSearchResult{Sessions: q.Match(snap)}, nil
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
	detail, err := s.store.SessionExcerpt(q.TargetSessionID, sessionRefMaxItems)
	if err != nil {
		return domain.Attachment{}, errors.New("仅可引用当前设备上的已有会话")
	}
	targetWS, err := s.store.Workspace(detail.Session.WorkspaceID)
	if err != nil || detail.Session.Archived || targetWS.Archived {
		return domain.Attachment{}, errors.New("引用的会话已归档或不可用")
	}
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

	if len(detail.Items) > 0 {
		b.WriteString("\nRecent Conversation Excerpts:\n")
		for _, it := range detail.Items {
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
