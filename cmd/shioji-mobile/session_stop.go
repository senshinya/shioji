//go:build ios || android

package main

import (
	"encoding/json"
	"errors"
	"slices"

	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

// Only the transcript presentation stops on tap. The Worker still decides
// when the turn ends and whether the next message can run.
type mobileSessionStop struct {
	generation, thread string
	turn               string
	toolGroup          string
	duringTool         bool
	revision           int64
	items              map[string]domain.Item
	err                string
	problem            string
}

func (s *mobileSessionStop) pending() bool { return s != nil && s.err == "" }

func (s *mobileSessionStop) failed(err error) {
	s.err = err.Error()
	s.problem = "停止结果待确认"
	var remote *protocol.RemoteError
	if errors.As(err, &remote) {
		s.problem = "无法停止回复"
		if remote.Code == "notSent" {
			s.problem = "停止请求未发送"
		}
	}
}

func (a *mobileApp) sessionStop(session domain.Session) *mobileSessionStop {
	key := a.model.WorkKey(session.ID, "")
	stop := a.sessionStops[key]
	if stop != nil && !stop.matches(a.model.ConversationGeneration(), session, a.model.Details[session.ID].Turns) {
		delete(a.sessionStops, key)
		return nil
	}
	return stop
}

func (a *mobileApp) syncSessionStops() {
	for key, stop := range a.sessionStops {
		if key.DeviceID != a.model.Snapshot.DeviceID ||
			!stop.matches(a.model.ConversationGeneration(), a.sessionByID(key.SessionID), a.model.Details[key.SessionID].Turns) {
			delete(a.sessionStops, key)
		}
	}
}

func (s *mobileSessionStop) matches(generation string, session domain.Session, turns []domain.Turn) bool {
	if generation != s.generation || session.ID == "" || session.Archived || s.thread != "" && s.thread != session.ThreadID {
		return false
	}
	if s.turn == "" {
		return session.Status.Active()
	}
	awaiting := session.Status.Active()
	for _, turn := range turns {
		if turn.Status.Active() {
			if turn.ID != s.turn {
				return false
			}
			awaiting = true
		}
	}
	return awaiting
}

func (s *mobileSessionStop) transcript(detail domain.SessionDetail) domain.SessionDetail {
	if !s.pending() || s.turn == "" {
		return detail
	}
	items := make([]domain.Item, 0, len(detail.Items))
	for _, item := range detail.Items {
		if item.TurnID != s.turn {
			items = append(items, item)
		} else if frozen, ok := s.items[item.ID]; ok {
			items = append(items, frozen)
		}
	}
	detail.Items = items
	for i, turn := range detail.Turns {
		if turn.ID == s.turn && turn.Status.Active() {
			detail.Turns = slices.Clone(detail.Turns)
			detail.Turns[i].Status = domain.ExecutionInterrupted
			break
		}
	}
	return detail
}

func (a *mobileApp) stopSession(id string) {
	m, controller := a.model, a.controller
	session := a.sessionByID(id)
	if controller == nil || !m.Connected || m.ConnectionEpoch == "" || !session.Status.Active() ||
		!m.SessionReadiness(session).Capabilities.Interrupt || a.sessionStop(session).pending() {
		return
	}
	detail := m.Details[id]
	turn := m.ActiveTurnForSession(id)
	input := map[string]string{"sessionId": id, "turnId": turn}
	if turn == "" {
		if session.Status != domain.ExecutionStarting {
			return
		}
		for _, op := range m.Snapshot.Operations {
			if op.SessionID == id && op.Kind == "submit" &&
				(op.State == domain.OperationAccepted || op.State == domain.OperationDispatched) {
				input["operationId"] = op.ID
				break
			}
		}
	}
	key := m.WorkKey(id, "")
	stop := &mobileSessionStop{generation: m.ConversationGeneration(), thread: session.ThreadID, turn: turn, revision: session.Revision}
	if turn != "" {
		if tl := a.toolTimelines[key]; tl != nil && tl.runningTurn == turn && tl.runningGroup != "" {
			stop.toolGroup = tl.runningGroup
			stop.duringTool = true
		}
		stop.items = make(map[string]domain.Item)
		for _, item := range detail.Items {
			if item.TurnID == turn {
				stop.items[item.ID] = item
				if !item.Final && (item.Kind == "tool" || item.Kind == "activity" || item.Presentation == "compaction") &&
					(item.Status == "running" || item.Status == "starting" || item.Status == "") {
					stop.duringTool = true
				}
			}
		}
	}
	if a.sessionStops == nil {
		a.sessionStops = make(map[app.WorkKey]*mobileSessionStop)
	}
	a.sessionStops[key] = stop
	if !controller.Do(app.Job{Method: "turn.interrupt", Input: input, ConnectionEpoch: m.ConnectionEpoch,
		Apply: func(_ *app.Model, _ json.RawMessage, err error) {
			if err == nil || a.controller != controller || a.model != m || a.sessionStop(a.sessionByID(id)) != stop {
				return
			}
			latest := m.Details[id]
			ended := latest.Session.Revision > stop.revision && latest.Session.Status.CanSubmit() ||
				turn != "" && slices.ContainsFunc(latest.Turns, func(t domain.Turn) bool { return t.ID == turn && t.Status.CanSubmit() })
			if !ended {
				stop.failed(err)
			}
		},
	}) {
		stop.failed(&protocol.RemoteError{Code: "notSent", Message: "设备请求繁忙"})
	}
	a.refresh()
}
