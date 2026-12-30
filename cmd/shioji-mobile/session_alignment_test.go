//go:build ios || android

package main

import (
	"fmt"
	"time"

	"shioji/internal/app"
	"shioji/internal/domain"
)

func newAlignmentTestApp(session domain.Session, detail domain.SessionDetail) *mobileApp {
	m := app.NewModel()
	m.Connected = true
	m.ConnectionEpoch = "epoch-1"
	m.ConnectionPhase = app.ConnectionIdle
	m.SessionID = session.ID
	m.Snapshot = domain.Snapshot{
		DeviceID:   "dev-1",
		Generation: "gen-1",
		Sequence:   max(int64(1), detail.Sequence),
		Sessions:   []domain.Session{session},
	}
	m.Details[session.ID] = detail
	return &mobileApp{
		mobileShared: newMobileShared(),
		model:        m,
		history:      make(map[string]*mobileTranscriptList),
	}
}

func newAuditMobileApp(sid string, detail domain.SessionDetail) (*mobileApp, *mobileDraftEditor) {
	m := app.NewModel()
	m.Snapshot = domain.Snapshot{
		DeviceID: "device-audit",
		Sessions: []domain.Session{detail.Session},
	}
	m.SessionID = sid
	m.Connected = true
	m.ConnectionEpoch = "epoch-1"
	m.Details[sid] = detail
	a := &mobileApp{
		mobileShared: newMobileShared(),
		model:        m,
		history:      make(map[string]*mobileTranscriptList),
	}
	editor := &mobileDraftEditor{
		model: m,
		target: mobileDraftTarget{
			key:       m.DraftKey(),
			workspace: detail.Session.WorkspaceID,
			session:   sid,
		},
	}
	editor.Sync(m, editor.target.key, nil)
	return a, editor
}

func makeFilledAuditDetail(sid string, turnCount int, active bool) domain.SessionDetail {
	now := time.Now().Add(-30 * time.Second)
	status := domain.ExecutionCompleted
	if active {
		status = domain.ExecutionRunning
	}
	session := domain.Session{ID: sid, WorkspaceID: "work", ThreadID: "t1", Status: status}
	turns := make([]domain.Turn, 0, turnCount)
	items := make([]domain.Item, 0, turnCount*2)
	order := int64(1)
	for i := 1; i <= turnCount; i++ {
		tid := fmt.Sprintf("turn-%d", i)
		ts := domain.ExecutionCompleted
		if active && i == turnCount {
			ts = domain.ExecutionRunning
		}
		t := now.Add(time.Duration(i) * time.Second)
		turns = append(turns, domain.Turn{ID: tid, Status: ts, StartedAt: &t})
		items = append(items, domain.Item{
			ID:     fmt.Sprintf("u-%d", i),
			TurnID: tid,
			Order:  order,
			Kind:   "user",
			Text:   fmt.Sprintf("历史问题 %d：请说明会话页单主控滚动机制", i),
			Status: "sent",
			SentAt: &t,
			Final:  true,
		})
		order++
		replyFinal := ts != domain.ExecutionRunning
		items = append(items, domain.Item{
			ID:     fmt.Sprintf("a-%d", i),
			TurnID: tid,
			Order:  order,
			Kind:   "assistant",
			Text:   fmt.Sprintf("历史回复 %d：同一帧内仅允许一个几何主控推进列表位置，避免 Reveal 与 ScrollToEnd 叠加产生抖动。", i),
			Final:  replyFinal,
		})
		order++
	}
	return domain.SessionDetail{
		Session:  session,
		Sequence: 1,
		History:  &domain.HistoryWindow{First: 1, Last: order - 1},
		Turns:    turns,
		Items:    items,
	}
}
