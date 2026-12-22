package worker

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"shioji/internal/domain"
	"shioji/internal/intelligentui"
	"shioji/internal/protocol"
	"strings"
)

func (s *Server) readPresentation(q protocol.PresentationQuery) (protocol.PresentationPage, error) {
	var out protocol.PresentationPage
	deny := errors.New("无法读取该条消息的数据")
	session, err := s.store.SessionRecord(q.SessionID)
	if err != nil || session.WorkspaceID != q.WorkspaceID || session.Origin != nil || q.Revision == "" || q.Offset < 0 {
		return out, deny
	}
	item, err := s.store.Item(q.SessionID, q.ItemID)
	if err != nil || item.Kind != "assistant" || item.Truncated || item.TurnID == "" || !strings.Contains(item.Text, "\x60\x60\x60shioji-ui v1") {
		return out, deny
	}
	src, err := s.store.Item(q.SessionID, q.SourceID)
	if err != nil || src.TurnID != item.TurnID || src.Kind != "user" && src.Kind != "tool" || src.Truncated || src.Order >= item.Order {
		return out, deny
	}
	for _, a := range src.Attachments {
		if a.SHA256 != q.Revision || a.Size <= 0 || a.Size > intelligentui.MaxDataBytes || int64(q.Offset) >= a.Size {
			continue
		}
		ext := strings.ToLower(filepath.Ext(a.Name))
		if ext != ".csv" && ext != ".json" {
			continue
		}
		f, stored, err := s.attachments.OpenComplete(q.WorkspaceID, a.ID)
		if err != nil {
			return out, deny
		}
		defer f.Close()
		if stored.SHA256 != a.SHA256 || stored.Size != a.Size {
			return out, deny
		}
		out.Total = int(a.Size)
		out.CSV = ext == ".csv"
		out.Data = make([]byte, min(64<<10, out.Total-q.Offset))
		if _, err = io.ReadFull(io.NewSectionReader(f, int64(q.Offset), int64(len(out.Data))), out.Data); err != nil {
			return protocol.PresentationPage{}, deny
		}
		return out, nil
	}
	return out, deny
}

// Feedback is advisory. Ignore stale reports after history edits, new turns
// on another device or a changed answer. Never replay a submission for it.
func (s *Server) presentationIssue(sid string, feedback domain.PresentationFeedback) domain.PresentationIssue {
	if feedback.ItemID == "" || feedback.TurnID == "" || len(feedback.Revision) != 64 {
		return ""
	}
	item, err := s.store.Item(sid, feedback.ItemID)
	if err != nil || item.Kind != "assistant" || item.Truncated || !item.Final || item.TurnID != feedback.TurnID ||
		!strings.Contains(item.Text, "```shioji-ui v1") || fmt.Sprintf("%x", sha256.Sum256([]byte(item.Text))) != feedback.Revision ||
		!s.store.IsLatestCompletedTurn(sid, item.TurnID) {
		return ""
	}
	return feedback.Issue
}
