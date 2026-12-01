package ui

import (
	"encoding/json"
	"errors"

	n "github.com/egoist/mygo/ui"
	"slices"

	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

// The presentation ends the turn immediately. The model continues receiving
// execution events and the worker still governs what can run next.
type sessionStop struct {
	connection, generation, turn string
	sessionRevision              int64
	items                        map[string]domain.Item
	problem, details             string
	toolGroup                    string
	duringTool                   bool
}

func (v *View) interrupt() {
	m, root := v.Model, v.splitRoot()
	id := m.SessionID
	if id == "" || !m.Connected || !m.RunReadiness().Capabilities.Interrupt || v.sessionStopInFlight(id) {
		return
	}
	turn := m.ActiveTurn()
	input := map[string]string{"sessionId": id, "turnId": turn}
	if turn == "" {
		starting := false
		for _, session := range m.Snapshot.Sessions {
			if session.ID == id {
				starting = session.Status == domain.ExecutionStarting
				break
			}
		}
		if !starting {
			return
		}
		for _, op := range m.Snapshot.Operations {
			if op.SessionID == id && op.Kind == "submit" && (op.State == domain.OperationAccepted || op.State == domain.OperationDispatched) {
				input["operationId"] = op.ID
				break
			}
		}
	}
	connection := m.ConnectionID()
	detail := m.Details[id]
	stop := &sessionStop{connection: connection, generation: root.deviceState(connection).ConversationGeneration(), turn: turn, sessionRevision: detail.Session.Revision}
	if turn != "" && v.activityTurn == turn {
		stop.toolGroup = v.runningGroup
	}
	if current, ok := v.activeConversationTurn(); ok && current.ID == turn {
		stop.duringTool = v.runningActivity(current).tool
	}
	if turn != "" {
		stop.items = make(map[string]domain.Item)
		for _, item := range detail.Items {
			if item.TurnID == turn {
				stop.items[item.ID] = item
			}
		}
	}
	if !v.do(app.Job{Method: "turn.interrupt", Input: input, Apply: func(m *app.Model, _ json.RawMessage, err error) {
		if err != nil && root.sessionStops[id] == stop && !stop.observedEnd(m.Details[id]) {
			stop.problem = "停止结果待确认"
			var remote *protocol.RemoteError
			if errors.As(err, &remote) {
				stop.problem = "无法停止回复"
				if remote.Code == "notSent" {
					stop.problem = "停止请求未发送"
				}
			}
			stop.details = err.Error()
			stop.items = nil
		}
	}}) {
		stop.problem = "停止请求未发送"
		stop.items = nil
	}
	if root.sessionStops == nil {
		root.sessionStops = make(map[string]*sessionStop)
	}
	root.sessionStops[id] = stop
	root.services.Invalidate()
}

func (stop *sessionStop) observedEnd(detail domain.SessionDetail) bool {
	if detail.Session.Revision > stop.sessionRevision && detail.Session.Status.CanSubmit() {
		return true
	}
	return stop.turn != "" && slices.ContainsFunc(detail.Turns, func(turn domain.Turn) bool {
		return turn.ID == stop.turn && turn.Status.CanSubmit()
	})
}

func (v *View) syncSessionStops() {
	for id, stop := range v.sessionStops {
		state := v.deviceState(stop.connection)
		awaiting := false
		if state.ConversationGeneration() == stop.generation && (state.Connected || state.Snapshot.Generation != "") {
			for _, session := range v.Model.Snapshot.Sessions {
				if session.ID == id {
					awaiting = stop.awaitingSettlement(session, v.Model.Details[id].Turns)
					break
				}
			}
		}
		if !awaiting {
			delete(v.sessionStops, id)
		}
	}
}

func (stop *sessionStop) awaitingSettlement(session domain.Session, turns []domain.Turn) bool {
	if session.Archived {
		return false
	}
	awaiting := session.Status.Active()
	if stop.turn == "" {
		return awaiting
	}
	// Runtime retirement journals the turn and session separately. Keep the
	// local stop across the split, unless another turn has already started.
	for _, turn := range turns {
		if turn.Status.Active() {
			if turn.ID != stop.turn {
				return false
			}
			awaiting = true
		}
	}
	return awaiting
}

func (v *View) stoppingTurn(turn string) bool {
	stop := v.splitRoot().sessionStops[v.Model.SessionID]
	return stop != nil && stop.problem == "" && (stop.turn == turn || stop.turn == "")
}

func (v *View) pendingToolStop(session string) *sessionStop {
	stop := v.splitRoot().sessionStops[session]
	if stop == nil || stop.problem != "" || !(stop.duringTool || stop.toolGroup != "") {
		return nil
	}
	if connection := v.sessionConnection(session); connection != "" && stop.connection != connection {
		return nil
	}
	for _, turn := range v.Model.Details[session].Turns {
		if turn.ID == stop.turn && turn.Status.Active() {
			return stop
		}
	}
	return nil
}

func (v *View) sessionConnection(session string) string {
	m := v.Model
	if ws := m.Details[session].Session.WorkspaceID; ws != "" {
		if key := m.WorkspaceConnection(ws); key != "" {
			return key
		}
	}
	for _, s := range m.Snapshot.Sessions {
		if s.ID == session {
			if key := m.WorkspaceConnection(s.WorkspaceID); key != "" {
				return key
			}
			break
		}
	}
	if session == m.SessionID {
		return m.ConnectionID()
	}
	return ""
}

func (v *View) stoppingReplyDetail(detail domain.SessionDetail) domain.SessionDetail {
	stop := v.splitRoot().sessionStops[v.Model.SessionID]
	if stop == nil || stop.problem != "" || stop.turn == "" {
		return detail
	}
	items := make([]domain.Item, 0, len(detail.Items))
	for _, item := range detail.Items {
		if item.TurnID != stop.turn {
			items = append(items, item)
		} else if frozen, ok := stop.items[item.ID]; ok {
			items = append(items, frozen)
		}
	}
	detail.Items = items
	for i, turn := range detail.Turns {
		if turn.ID == stop.turn && turn.Status.Active() {
			detail.Turns = slices.Clone(detail.Turns)
			detail.Turns[i].Status = domain.ExecutionInterrupted
			break
		}
	}
	return detail
}

func (v *View) sessionStopInFlight(id string) bool {
	stop := v.splitRoot().sessionStops[id]
	return stop != nil && stop.problem == ""
}

func (v *View) stopConversationStatus() *conversationStatus {
	m := v.Model
	stop := v.splitRoot().sessionStops[m.SessionID]
	if stop == nil || stop.problem == "" || stop.connection != m.ConnectionID() {
		return nil
	}
	status := &conversationStatus{id: "stop", title: stop.problem, details: stop.details, icon: feedbackInfo, priority: 1}
	if stop.problem == "停止结果待确认" {
		if !m.Connected {
			status.body = "连接恢复后会同步这一轮的状态。"
		}
	} else {
		status.actions = []statusAction{{label: "重试停止", disabled: !m.Connected || !m.RunReadiness().Capabilities.Interrupt, run: func(*n.Context) { v.interrupt() }}}
	}
	return status
}
