//go:build ios || android

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/conversationui"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

type mobileGoalOperation struct {
	request domain.GoalRequest
	thread  string
	message string
	busy    bool
}

func goalStatus(state domain.GoalState) string {
	switch state {
	case domain.GoalActive:
		return "执行中"
	case domain.GoalPaused:
		return "已暂停"
	case domain.GoalBlocked:
		return "已阻塞"
	case domain.GoalUsageLimited:
		return "用量受限"
	case domain.GoalBudgetLimited:
		return "已达预算"
	case domain.GoalComplete:
		return "已完成"
	default:
		return "状态未知"
	}
}

func goalElapsed(seconds int64) string {
	if seconds >= 3600 {
		return fmt.Sprintf("%d 小时 %d 分", seconds/3600, seconds%3600/60)
	}
	if seconds >= 60 {
		return fmt.Sprintf("%d 分 %d 秒", seconds/60, seconds%60)
	}
	return fmt.Sprintf("%d 秒", max(seconds, 0))
}

func mobileGoalElapsedTick(elapsed time.Duration) time.Duration {
	if elapsed < 0 {
		elapsed = 0
	}
	if elapsed >= time.Hour {
		rem := time.Minute - elapsed%time.Minute
		if rem < time.Millisecond {
			rem = time.Millisecond
		}
		return rem
	}
	return mobileNextSecondTick(elapsed)
}

type mobileGoalElapsedAnchor struct {
	id          string
	createdAt   int64
	objective   string
	state       domain.GoalState
	baseSeconds int64
	observedAt  time.Time
}

func (a *mobileApp) mobileGoalLiveOrigin(s domain.Session, goal domain.Goal, anchor *mobileGoalElapsedAnchor) (time.Time, bool) {
	c := ui.Current()
	if !goal.Active() {
		*anchor = mobileGoalElapsedAnchor{}
		return time.Time{}, false
	}
	base := max(goal.ElapsedSeconds, int64(0))
	if goal.Managed() {
		turns := a.model.Details[s.ID].Turns
		for i := len(turns) - 1; i >= 0; i-- {
			if turns[i].Status.Active() && turns[i].StartedAt != nil && !turns[i].StartedAt.IsZero() {
				return turns[i].StartedAt.Add(-time.Duration(base) * time.Second), true
			}
		}
	}
	if anchor.observedAt.IsZero() || anchor.id != goal.ID || anchor.createdAt != goal.CreatedAt ||
		anchor.objective != goal.Objective || anchor.state != goal.State || anchor.baseSeconds != base {
		*anchor = mobileGoalElapsedAnchor{
			id:          goal.ID,
			createdAt:   goal.CreatedAt,
			objective:   goal.Objective,
			state:       goal.State,
			baseSeconds: base,
			observedAt:  c.Now(),
		}
	}
	return anchor.observedAt.Add(-time.Duration(anchor.baseSeconds) * time.Second), true
}

func goalContinuation(name string) {
	if name == "" {
		name = "目标自动续跑"
	}
	p := mobilePalette
	font := mobileStatusFont(captionTextSize)
	ui.Row().Style(style.Align(style.Baseline), style.MinHeight(24), style.Gap(6)).Children(func() {
		transcriptSymbol(goalSymbol, name, font, 14, p.secondary)
		label(name, captionTextSize, p.secondary).Style(style.Font(font.Family), style.FixedLineHeight(mobileStatusLineHeight(font))).Selectable()
	})
}

func workContinuation(name string) {
	if name == "" {
		name = "后台任务已完成，自动继续"
	}
	p := mobilePalette
	font := mobileStatusFont(captionTextSize)
	ui.Row().Style(style.Align(style.Baseline), style.MinHeight(24), style.Gap(6)).Children(func() {
		transcriptSymbol(toolAgentsSymbol, name, font, 14, p.secondary)
		label(name, captionTextSize, p.secondary).Style(style.Font(font.Family), style.FixedLineHeight(mobileStatusLineHeight(font))).Selectable()
	})
}

func (a *mobileApp) canControlGoal(parent *mygo.Window, s domain.Session) bool {
	m := a.model
	return s.ThreadID != "" && a.visibleLinkSource(parent, s) && !s.Archived && !s.ReadOnlyHistory() && !a.workspace(s.WorkspaceID).Archived && m.Connected &&
		m.WorkerMinor >= protocol.GoalMinor && m.SessionReadiness(s).Capabilities.Goals && (a.controller != nil || a.preview)
}

func (a *mobileApp) canResumeGoal(s domain.Session) bool {
	if !s.Goal.CanResume() || !s.Status.CanSubmit() || s.ContextChanged || s.ExecutionGuard != "" || s.Config.Plan || a.model.HasPendingInputForSession(s.ID) {
		return false
	}
	for _, request := range a.model.Details[s.ID].Requests {
		if request.State.AwaitingResolution() {
			return false
		}
	}
	return true
}

type mobileGoalPresence struct {
	goal        domain.Goal
	clockAnchor mobileGoalElapsedAnchor
	expanded    *ui.Signal[bool]
}

func (a *mobileApp) goalPresenceFor(key app.WorkKey) *mobileGoalPresence {
	if a.goalPresences == nil {
		a.goalPresences = make(map[app.WorkKey]*mobileGoalPresence)
	}
	st := a.goalPresences[key]
	if st == nil {
		st = &mobileGoalPresence{expanded: ui.NewSignal(false)}
		a.goalPresences[key] = st
	}
	if st.expanded == nil {
		st.expanded = ui.NewSignal(false)
	}
	return st
}

func (a *mobileApp) goalControl(parent *mygo.Window, s domain.Session) {
	c := ui.Current()
	if s.ID == "" {
		return
	}
	key := a.model.WorkKey(s.ID, "")
	operation := a.goalOperations[key]
	if operation != nil && operation.thread != s.ThreadID {
		delete(a.goalOperations, key)
		operation = nil
	}
	presenceState := a.goalPresenceFor(key)
	animateEntrance := a.goalEntranceSession == key
	if animateEntrance {
		a.goalEntranceSession = app.WorkKey{}
	}
	goal := s.Goal
	active := goal != nil && strings.TrimSpace(goal.Objective) != ""
	showReceipt := operation != nil && operation.message != ""
	present := active || showReceipt
	if active {
		presenceState.goal = *goal
	} else if showReceipt {
		presenceState.goal = domain.Goal{}
		presenceState.clockAnchor = mobileGoalElapsedAnchor{}
	}
	if !present && presenceState.goal.Objective == "" {
		return
	}
	if !active && !showReceipt {
		goal = &presenceState.goal
	}
	p := mobilePalette
	frame := ui.Column().Key(fmt.Sprintf("goal:%s:%s:%s", key.SessionID, s.ThreadID, a.model.ConversationGeneration())).
		Style(style.Width(style.Fill), style.NoShrink(true), style.Overflow(style.Clip))
	initialOpen := present && !animateEntrance
	conversationui.AnimatedContentHeight(frame, func() bool { return present }, initialOpen, 180*time.Millisecond, func() {
		sectionKey := "goal-content"
		if goal != nil {
			sectionKey = fmt.Sprintf("goal-content:%d", goal.CreatedAt)
		}
		section := ui.Column().Key(sectionKey).Style(style.Width(style.Fill))
		if !active && !showReceipt {
			section.Disabled(true).DimDisabled(false)
		}
		expanded := presenceState.expanded
		section.Children(func() {
			if goal != nil && strings.TrimSpace(goal.Objective) != "" {
				canControl := a.canControlGoal(parent, s)
				pending := operation != nil && operation.request.OperationID != ""
				ui.Row().Key("goal-bar").Style(style.Width(style.Fill), style.MinHeight(mobileTapSize()), style.Padding(0, 4, 0, 4), style.Align(style.Center), style.Gap(4)).Children(func() {
					status := goalStatus(goal.State)
					chip := mobileButton("目标摘要", func() { expanded.Set(!expanded.Peek()) }).KeepFocus().
						Value(status+"，"+goal.Objective).Style(style.MinHeight(mobileTapSize()), style.Grow(1), style.MinWidth(0), style.Align(style.Center), style.Gap(6))
					chip.Children(func() {
						font := ui.Font{Size: captionTextSize * ui.Untrack(c.Preferences).TextScale}
						tint := p.secondary
						switch goal.State {
						case domain.GoalActive:
							tint = p.active
						case domain.GoalBlocked, domain.GoalUsageLimited, domain.GoalBudgetLimited:
							tint = p.warning
						}
						alignedSymbol(goalSymbol, status, font, 15, tint).Style(style.NoShrink(true)).PassThrough(true)
						oneLine(status, captionTextSize, tint).Style(style.NoShrink(true)).PassThrough(true)
						oneLine(goal.Objective, controlTextSize, p.ink).Style(style.Grow(1), style.MinWidth(0), style.Ellipsis("…")).PassThrough(true)
					})
					if active {
						if origin, live := a.mobileGoalLiveOrigin(s, *goal, &presenceState.clockAnchor); live {
							font := mobileStatusFont(captionTextSize)
							mobileLiveClock(font, p.secondary, true, func(now time.Time) (string, time.Duration) {
								d := max(time.Duration(0), now.Sub(origin))
								return goalElapsed(int64(d / time.Second)), mobileGoalElapsedTick(d)
							})
						} else {
							oneLine(goalElapsed(goal.ElapsedSeconds), captionTextSize, p.secondary).Style(style.FontFeatures("tnum"), style.NoShrink(true))
						}
					} else {
						oneLine(goalElapsed(goal.ElapsedSeconds), captionTextSize, p.secondary).Style(style.FontFeatures("tnum"), style.NoShrink(true))
					}
					if canControl && (goal.Active() || goal.CanResume()) {
						name, control := "暂停", domain.PauseGoal
						if !goal.Active() {
							name, control = "恢复", domain.ResumeGoal
						}
						action(name, func() { a.controlGoal(parent, s, control) }).Label(name + "目标").KeepFocus().
							Disabled(pending || control == domain.ResumeGoal && !a.canResumeGoal(s))
					}
					if canControl {
						iconButton("目标操作", moreSymbol, 15, nil).KeepFocus().Disabled(pending).Menu(func(menu *ui.Menu) {
							menu.Item("清除目标").Danger().OnClick(func() {
								a.confirmClearGoal(parent, s)
							})
						})
					}
				})
				mobileDisclosureBody(expanded.Get, func() {
					label(goal.Objective, controlTextSize, p.ink).Key("goal-objective").Style(style.Padding(0, 8, 8, 25)).Selectable()
				})
			}
			if operation != nil && operation.message != "" {
				ui.Row().Key("goal-receipt").Style(style.Align(style.Center), style.Padding(0, 4, 0, 4), style.Gap(6)).Children(func() {
					label(operation.message, captionTextSize, p.warning).Style(style.Grow(1), style.MinWidth(0))
					if operation.request.OperationID != "" {
						action("核对目标操作", func() { a.sendGoal(parent, key, operation, true) }).KeepFocus().Disabled(operation.busy || !a.model.Connected)
					} else {
						iconButton("关闭目标提示", closeSymbol, 14, func() {
							delete(a.goalOperations, key)
							a.refresh()
						})
					}
				})
			}
		})
	})
}

func (a *mobileApp) confirmClearGoal(parent *mygo.Window, s domain.Session) {
	model := a.model
	go func() {
		result, err := mygo.Dialog.Message(mygo.MessageOptions{Parent: parent, Type: mygo.MessageWarning,
			Message: "清除目标？", Detail: "清除后，此目标将不再自动续跑。", Buttons: []string{"取消", "清除目标"}, DestructiveButtons: []int{1}})
		if err == nil && result.Button == 1 {
			mygo.RunOnMain(func() {
				if a.model == model {
					a.controlGoal(parent, s, domain.ClearGoal)
				}
			})
		}
	}()
}

func (a *mobileApp) controlGoal(parent *mygo.Window, s domain.Session, action domain.GoalAction) {
	current := a.sessionByID(s.ID)
	if s.ThreadID != current.ThreadID || !a.canControlGoal(parent, current) || s.Goal == nil || !s.Goal.SameTarget(current.Goal) ||
		action == domain.PauseGoal && !current.Goal.Active() || action == domain.ResumeGoal && !a.canResumeGoal(current) {
		return
	}
	key := a.model.WorkKey(s.ID, "")
	if prior := a.goalOperations[key]; prior != nil && prior.thread == s.ThreadID && prior.request.OperationID != "" {
		return
	}
	request := domain.GoalRequest{OperationID: domain.NewID(), SessionID: s.ID, Target: *current.Goal, Action: action}
	state := &mobileGoalOperation{request: request, thread: s.ThreadID}
	if a.goalOperations == nil {
		a.goalOperations = make(map[app.WorkKey]*mobileGoalOperation)
	}
	a.goalOperations[key] = state
	a.sendGoal(parent, key, state, false)
}

func (a *mobileApp) sendGoal(parent *mygo.Window, key app.WorkKey, state *mobileGoalOperation, query bool) {
	m := a.model
	request := state.request
	current := a.sessionByID(key.SessionID)
	if state.busy || !m.Connected || key.DeviceID != m.Snapshot.DeviceID || current.ThreadID != state.thread || !a.visibleLinkSource(parent, current) ||
		a.goalOperations[key] != state || request.OperationID == "" {
		return
	}
	method, input := "session.goal.control", any(request)
	if query {
		method, input = "operation", map[string]string{"id": request.OperationID}
	}
	state.busy = true
	done := func(raw json.RawMessage, err error) {
		if a.goalOperations[key] != state {
			return
		}
		state.busy = false
		if err != nil {
			state.message = err.Error()
			var remote *protocol.RemoteError
			if errors.As(err, &remote) && (remote.Code == "notSent" || remote.Code == "unsupportedCapability" || query && remote.Code == "notFound") {
				state.request = domain.GoalRequest{}
			}
		} else {
			var receipt domain.Operation
			if json.Unmarshal(raw, &receipt) != nil || receipt.ID != request.OperationID || receipt.SessionID != request.SessionID || receipt.Kind != "goal" {
				state.message = "目标操作回执不一致"
			} else {
				switch receipt.State {
				case domain.OperationConfirmed:
					delete(a.goalOperations, key)
				case domain.OperationRejected, domain.OperationAbandoned:
					state.request = domain.GoalRequest{}
					state.message = receipt.Error
					if state.message == "" {
						state.message = "目标操作未完成"
					}
				default:
					state.message = "目标操作尚未确认"
				}
			}
		}
		if a.model == m {
			a.refresh()
		}
	}
	if a.preview {
		a.previewControlGoal(request, query, done)
	} else if a.controller == nil || !a.controller.Do(app.Job{Method: method, Input: input, ConnectionEpoch: m.ConnectionEpoch,
		Apply: func(_ *app.Model, raw json.RawMessage, err error) { done(raw, err) },
	}) {
		state.busy, state.message = false, "设备繁忙，请稍后重试"
		if !query {
			state.request = domain.GoalRequest{}
		}
	}
	a.refresh()
}
