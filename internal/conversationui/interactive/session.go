package interactive

import (
	"errors"
	"github.com/egoist/mygo/ui/richtext"
	"shioji/internal/app"
	"shioji/internal/domain"
	"strings"
	"unicode/utf8"
)

func SessionHost(m *app.Model, detail domain.SessionDetail, item domain.Item, target app.AttachmentTarget) Host {
	if item.Final && !strings.Contains(item.Text, opening) {
		return Host{}
	}
	epoch := m.ConnectionEpoch
	session := detail.Session
	device := m.Snapshot.DeviceID
	if session.ID == "" || session.Origin != nil || device == "" || item.ID == "" || item.Truncated || item.Kind != "assistant" || item.PlanProposal != nil || len(item.Questions) > 0 || session.Context.DeviceID != "" && session.Context.DeviceID != device {
		return Host{}
	}
	sid := session.ID
	h := Host{Key: strings.Join([]string{device, session.WorkspaceID, sid, item.ID}, "\x00"), Target: session.Title + " · " + m.CurrentDeviceName()}
	h.Report = func(segment string, offset int, issue domain.PresentationIssue) {
		if m.ConnectionEpoch == epoch && m.Snapshot.DeviceID == device {
			m.ReportPresentation(sid, item.ID, item.TurnID, segment, offset, issue)
		}
	}
	if target.DeviceID == device && m.Connected {
		h.Load = target.PresentationLoader(detail, item)
	}
	h.Allowed = func(source string, write bool) bool {
		if m.Snapshot.DeviceID != device || source == "" || write && m.ConnectionEpoch != epoch {
			return false
		}
		cur := m.Details[sid]
		if cur.Session.ID != sid || cur.Session.WorkspaceID != session.WorkspaceID || cur.Session.Origin != nil {
			return false
		}
		if write && (cur.Session.Archived || m.ActiveQueueEdit(sid).ID != "" || m.HistoryEdits[sid].ItemID != "" || m.HasPendingInputForSession(sid)) {
			return false
		}
		for _, i := range cur.Items {
			if i.ID != item.ID {
				continue
			}
			if i.Text != source || !i.Final || i.Truncated || i.Kind != "assistant" || i.TurnID == "" || i.TurnID != item.TurnID {
				return false
			}
			for _, turn := range cur.Turns {
				if turn.ID == i.TurnID {
					return turn.Status == domain.ExecutionCompleted
				}
			}
		}
		return false
	}
	return h
}

// Append is one native edit, preserving inline file and skill attachments.
// The shortcut only undoes this exact document version.
func Append(doc *richtext.Document, text string, publish func()) (func() bool, error) {
	if doc == nil || doc.Composing() {
		return nil, errors.New("请先完成当前输入")
	}
	old := doc.Text()
	plain := old.String()
	if strings.HasSuffix(plain, text) {
		return nil, errors.New("草稿已有这段文字")
	}
	if old.Len() > 0 && !strings.HasSuffix(plain, "\n") {
		text = "\n" + text
	}
	doc.BreakUndoCoalescing()
	doc.Edit(func(e *richtext.Edit) {
		end := old.Len()
		e.ReplaceString(end, end, text, richtext.Attributes{})
		pos := end + utf8.RuneCountInString(text)
		e.Select(pos, pos)
	})
	doc.BreakUndoCoalescing()
	version := doc.Version()
	publish()
	return func() bool {
		if doc.Version() != version || doc.Composing() || !doc.CanUndo() {
			return false
		}
		doc.Undo()
		publish()
		return true
	}, nil
}
