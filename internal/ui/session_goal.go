package ui

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"

	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

func goalTagRange(text string) (start, end int, ok bool) {
	trimmed := strings.TrimLeftFunc(text, unicode.IsSpace)
	if _, goal := domain.GoalCommand(trimmed); !goal || len(trimmed) == len(slashGoal) {
		return 0, 0, false
	}
	start = utf8.RuneCountInString(text[:len(text)-len(trimmed)])
	return start, start + len(slashGoal), true
}

func goalTagAttributes() richtext.Attributes {
	tag := inlineTagAttachment(string(slashGoal), inlineTagGoalIcon, 14)
	tag.Data = slashGoal
	return richtext.Attributes{Attachment: tag}
}

const goalTargetIconPath = "M12.9 5.25a6.16 6.16 0 1 0 2.73 3.17M9.56 7.27a3.08 3.08 0 1 0 3.17 3.17M9.56 10.44 16.16 3.84m-3.52 0h3.52v3.52"

var goalTargetIcon = svg(goalTargetIconPath)

const (
	goalRowHeight     = 32
	goalTopGap        = 1
	goalBottomGap     = 2
	goalDockHeight    = goalRowHeight + goalTopGap + goalBottomGap
	goalControlHeight = 28
	goalLineHeight    = 20
	goalIconSize      = 16
	goalActionInset   = 7
	goalActionWidth   = 24 + 2*goalActionInset
	// A one-DIP optical correction brings the icon and text ink to the editor's guides.
	goalContentInset = processingPanelInset - 1
)

func goalElapsed(seconds int64) string {
	if seconds < 0 {
		seconds = 0
	}
	if seconds >= 3600 {
		return fmt.Sprintf("%d 小时 %d 分", seconds/3600, seconds%3600/60)
	}
	if seconds >= 60 {
		return fmt.Sprintf("%d 分 %d 秒", seconds/60, seconds%60)
	}
	return fmt.Sprintf("%d 秒", seconds)
}

func goalElapsedTick(elapsed time.Duration) time.Duration {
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
	return nextSecondTick(elapsed)
}

type goalElapsedAnchor struct {
	id          string
	createdAt   int64
	objective   string
	state       domain.GoalState
	baseSeconds int64
	observedAt  time.Time
}

func (v *View) goalLiveOrigin(session domain.Session, goal domain.Goal, anchor *goalElapsedAnchor) (time.Time, bool) {
	c := n.Current()
	if !goal.Active() {
		*anchor = goalElapsedAnchor{}
		return time.Time{}, false
	}
	base := max(goal.ElapsedSeconds, int64(0))
	if goal.Managed() {
		turns := v.Model.Details[session.ID].Turns
		for i := len(turns) - 1; i >= 0; i-- {
			if turns[i].Status.Active() && turns[i].StartedAt != nil && !turns[i].StartedAt.IsZero() {
				return turns[i].StartedAt.Add(-time.Duration(base) * time.Second), true
			}
		}
	}
	if anchor.observedAt.IsZero() || anchor.id != goal.ID || anchor.createdAt != goal.CreatedAt ||
		anchor.objective != goal.Objective || anchor.state != goal.State || anchor.baseSeconds != base {
		*anchor = goalElapsedAnchor{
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

func goalStatusLabel(state domain.GoalState) string {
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

type goalRowMotion struct {
	goal        domain.Goal
	presence    *n.Animated
	actions     *n.Animated
	hovered     *n.Signal[bool]
	clockAnchor goalElapsedAnchor
}

type goalRowStateKey struct {
	view *View
	key  string
}

var goalRowStates = map[goalRowStateKey]*goalRowMotion{}

func (v *View) goalRowStateFor(key string, initialPresence float32) *goalRowMotion {
	sk := goalRowStateKey{view: v, key: key}
	if st := goalRowStates[sk]; st != nil {
		return st
	}
	if len(goalRowStates) > 64 {
		clear(goalRowStates)
	}
	st := &goalRowMotion{
		presence: n.NewAnimated(initialPresence, motionAnimation(180*time.Millisecond)),
		actions:  n.NewAnimated(0, motionAnimation(160*time.Millisecond)),
		hovered:  n.NewSignal(false),
	}
	goalRowStates[sk] = st
	return st
}

// sessionGoal reports whether the dock still needs to cover history behind the row.
func (v *View) sessionGoal(t *n.Theme) bool {
	c := n.Current()
	sig := v.signals()
	m := v.Model

	readMeta := func() (domain.Session, app.WorkKey, string, bool) {
		session := v.contextSession()
		key := m.WorkKey(session.ID, "")
		frameKey := "goal-presence:" + key.DeviceID + ":" + key.SessionID + ":" + session.ThreadID + ":" + m.ConversationGeneration()
		active := session.Goal != nil && strings.TrimSpace(session.Goal.Objective) != ""
		return session, key, frameKey, active
	}

	initSession, initKey, initFrameKey, initActive := readMeta()
	initialPresence := float32(0)
	if initActive {
		initialPresence = 1
	}
	state := v.goalRowStateFor(initFrameKey, initialPresence)
	activeSig := n.NewSignal(initActive)
	goalRev := n.NewSignal(uint64(0))

	syncGoal := func(initial bool) {
		session, _, frameKey, active := readMeta()
		if frameKey != initFrameKey {
			if next := v.goalRowStateFor(frameKey, state.presence.Peek()); next != state {
				goalRowStates[goalRowStateKey{view: v, key: frameKey}] = state
			}
			initFrameKey = frameKey
		}
		target := float32(0)
		if active {
			target = 1
			if send := v.homeSend; send != nil && !send.goalPresented && send.session == session.ID && send.in.GoalObjective == session.Goal.Objective {
				// The new thread and its first goal can arrive before the dock is mounted.
				if state.goal.Objective == "" {
					state.presence.Jump(0)
				}
				send.goalPresented = true
			}
			state.goal = *session.Goal
		}
		if n.Untrack(c.Preferences).ReduceMotion {
			state.presence.Jump(target)
		} else {
			state.presence.Animate(target, motionAnimation(180*time.Millisecond))
		}
		if !active && state.presence.Peek() == 0 {
			state.goal = domain.Goal{}
			state.clockAnchor = goalElapsedAnchor{}
		}
		if !initial {
			activeSig.Set(active)
			goalRev.Set(goalRev.Peek() + 1)
		}
	}
	syncGoal(true)

	n.Watch(func() [4]uint64 {
		sid := sig.activeSessionID.Get()
		return [4]uint64{sig.composerRev.Get(), sig.headerRev.Get(), sig.sidebarRev.Get(), v.transcriptRev(sid).Get()}
	}, func(_, _ [4]uint64) {
		syncGoal(false)
	})
	_ = initSession
	_ = initKey

	frame := n.Column().Key(initFrameKey).Style(
		s.Width(s.Fill),
		s.Overflow(s.Clip),
		s.Height(func() s.Length { return s.Px(goalDockHeight * state.presence.Get()) }),
	).Hidden(func() bool { return state.presence.Get() == 0 }).
		IgnoreInput(func() bool { return !activeSig.Get() }).
		AccessHidden(func() bool { return !activeSig.Get() })
	frame.Children(func() {
		n.Show(func() bool { return state.presence.Get() > 0 }, func() {
			v.goalRowReactive(t, state, activeSig, goalRev)
		})
	})
	return initActive || state.presence.Peek() > 0
}

func (v *View) goalRowReactive(t *n.Theme, state *goalRowMotion, activeSig *n.Signal[bool], goalRev *n.Signal[uint64]) {
	m := v.Model
	root := v.splitRoot()
	initSession := v.contextSession()
	initKey := m.WorkKey(initSession.ID, "")
	rowKey := "goal-row:" + initKey.DeviceID + ":" + initKey.SessionID
	row := n.Row().Key(rowKey).Style(
		s.Width(s.Fill),
		s.Height(goalRowHeight),
		s.NoShrink(true),
		s.Padding(0, goalContentInset, 0, goalContentInset),
		s.Margin(goalTopGap, 0, goalBottomGap, 0),
		s.Align(s.Center),
		s.Gap(8),
		s.Background(s.Palette.Background),
		n.LiveOpacity(state.presence.Get),
		s.Y(func() float32 {
			p := state.presence.Get()
			if p >= 1 {
				return 0
			}
			return -goalDockHeight * (1 - p) / 2
		}),
	).KeepFocus().Label("目标状态行")
	row.OnHover(func(in bool) {
		state.hovered.Set(in)
	})
	controllableFn := func() bool {
		_ = goalRev.Get()
		session := v.contextSession()
		return m.WorkerMinor >= protocol.GoalMinor && m.Connected && v.Controller != nil &&
			m.RunReadiness().Capabilities.Goals && !session.Archived && m.ArchivedContext() == ""
	}
	showFn := func() bool {
		return activeSig.Get() && controllableFn() && (state.hovered.Get() || row.FocusWithin())
	}
	n.Watch(showFn, func(show, _ bool) {
		if !activeSig.Peek() {
			return
		}
		target := float32(0)
		if show {
			target = 1
		}
		if n.Untrack(n.Current().Preferences).ReduceMotion {
			state.actions.Jump(target)
		} else {
			state.actions.Animate(target, motionAnimation(160*time.Millisecond))
		}
	})
	row.Children(func() {
		n.DynamicOn(func() struct {
			state    domain.GoalState
			obj      string
			elapsed  int64
			active   bool
			busy     bool
			ctrl     bool
			resDis   bool
		} {
			_ = goalRev.Get()
			session := v.contextSession()
			key := m.WorkKey(session.ID, "")
			goal := state.goal
			busy := root.goalActions[key]
			ctrl := m.WorkerMinor >= protocol.GoalMinor && m.Connected && v.Controller != nil &&
				m.RunReadiness().Capabilities.Goals && !session.Archived && m.ArchivedContext() == ""
			resDis := busy || !session.Status.CanSubmit() || session.ContextChanged || session.ExecutionGuard != "" || m.HasPendingInput()
			return struct {
				state   domain.GoalState
				obj     string
				elapsed int64
				active  bool
				busy    bool
				ctrl    bool
				resDis  bool
			}{
				state:   goal.State,
				obj:     goal.Objective,
				elapsed: goal.ElapsedSeconds,
				active:  activeSig.Get(),
				busy:    busy,
				ctrl:    ctrl,
				resDis:  resDis,
			}
		}, func(snap struct {
			state   domain.GoalState
			obj     string
			elapsed int64
			active  bool
			busy    bool
			ctrl    bool
			resDis  bool
		}) {
			session := v.contextSession()
			key := m.WorkKey(session.ID, "")
			goal := state.goal
			canResume := goal.CanResume()
			canPause := goal.Active()
			width := float32(goalActionWidth)
			if canPause {
				width += goalActionWidth
			}
			status := goalStatusLabel(goal.State)
			font := n.Font{Family: t.Font, Size: 12, Weight: 400}
			summary := n.Column().Key("summary").Style(s.Grow(1), s.MinWidth(0), s.Height(goalControlHeight), s.Justify(s.Center), s.Radius(6)).
				Focusable().FocusRing(true).Label("目标摘要").Description(status + "，" + goal.Objective).Tooltip(goal.Objective)
			summary.Children(func() {
				n.Row().Style(s.Width(s.Fill), s.Height(goalLineHeight), s.Align(s.Baseline), s.Gap(6), s.Overflow(s.Clip)).Children(func() {
					inlineSymbol(goalTargetIcon, "目标", font, goalIconSize, s.Palette.Text).Style(s.NoShrink(true), s.MarginEnd(-3))
					n.Text("目标").Style(s.FontSize(12), s.FixedLineHeight(goalLineHeight), s.TextColor(s.Palette.Text), s.NoShrink(true)).Role(n.RoleNone)
					n.Text(status).Style(s.FontSize(12), s.FixedLineHeight(goalLineHeight), s.TextColor(s.Palette.TextMuted), s.NoShrink(true)).Role(n.RoleNone)
					n.Text("·").Style(s.FontSize(12), s.FixedLineHeight(goalLineHeight), s.TextColor(s.Palette.TextMuted), s.NoShrink(true)).Role(n.RoleNone)
					n.Text(goal.Objective).Style(s.FontSize(12), s.FixedLineHeight(goalLineHeight), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Grow(1), s.MinWidth(0), s.MarginStart(4)).Role(n.RoleNone)
				})
			})
			// Align the rightmost label with the composer while letting its hover surface extend past the text guide.
			n.Row().Style(s.NoShrink(true), s.MarginEnd(-goalActionInset), s.Align(s.Center)).Children(func() {
				if snap.active {
					if origin, live := v.goalLiveOrigin(session, goal, &state.clockAnchor); live {
						clockFont := n.Font{Family: t.Font, Size: 12, Weight: 400, Features: "tnum"}
						liveClockText(clockFont, goalLineHeight, s.Palette.TextMuted, true, "秒", func(now time.Time) (string, time.Duration) {
							d := max(time.Duration(0), now.Sub(origin))
							return goalElapsed(int64(d / time.Second)), goalElapsedTick(d)
						}).Style(s.MarginEnd(goalActionInset))
					} else {
						n.Text(goalElapsed(goal.ElapsedSeconds)).Style(s.FontSize(12), s.FixedLineHeight(goalLineHeight), s.FontFeatures("tnum"), s.TextColor(s.Palette.TextMuted), s.NoShrink(true), s.MarginEnd(goalActionInset))
					}
				} else {
					n.Text(goalElapsed(goal.ElapsedSeconds)).Style(s.FontSize(12), s.FixedLineHeight(goalLineHeight), s.FontFeatures("tnum"), s.TextColor(s.Palette.TextMuted), s.NoShrink(true), s.MarginEnd(goalActionInset))
				}
				if canResume {
					goalButton(t, "恢复", !snap.ctrl || snap.resDis).OnClick(func() {
						if activeSig.Peek() {
							v.controlGoal(key, session, domain.ResumeGoal)
						}
					})
				}
				n.Show(func() bool { return state.actions.Get() > 0 }, func() {
					actions := n.Column().Key("actions").Style(
						s.Width(func() s.Length { return s.Px(width * state.actions.Get()) }),
						s.Height(goalControlHeight),
						s.NoShrink(true),
						s.Dynamic(func() s.Attr {
							if state.actions.Get() < 1 {
								return s.Overflow(s.Clip)
							}
							return s.Of()
						}),
					).IgnoreInput(func() bool { return !showFn() }).AccessHidden(func() bool { return !showFn() })
					actions.Children(func() {
						n.Row().Style(
							s.Position(s.Absolute),
							s.Left(0),
							s.Top(0),
							s.Width(width),
							s.Height(goalControlHeight),
							s.Align(s.Center),
							s.X(func() float32 { return 14 * (1 - state.actions.Get()) }),
						).Children(func() {
							if canPause {
								goalButton(t, "暂停", snap.busy).OnClick(func() {
									if activeSig.Peek() {
										v.controlGoal(key, session, domain.PauseGoal)
									}
								})
							}
							goalButton(t, "清除", snap.busy).OnClick(func() {
								if activeSig.Peek() {
									v.controlGoal(key, session, domain.ClearGoal)
								}
							})
						})
					})
				})
			})
		})
	})
}

func goalButton(_ *n.Theme, label string, disabled bool) n.Element {
	const verticalInset = (goalControlHeight - goalLineHeight) / 2
	ink := s.Palette.Text
	if disabled {
		ink = s.Palette.TextMuted
	}
	return control().Style(s.Width(goalActionWidth), s.Height(goalControlHeight), s.NoShrink(true), s.Justify(s.Center), s.Align(s.Baseline), s.Padding(verticalInset, goalActionInset)).Disabled(disabled).Label(label).Children(func() {
		n.Text(label).Style(s.FontSize(12), s.FixedLineHeight(goalLineHeight), s.TextColor(ink)).Role(n.RoleNone)
	})
}

func (v *View) controlGoal(key app.WorkKey, session domain.Session, action domain.GoalAction) {
	root := v.splitRoot()
	if root.goalActions == nil {
		root.goalActions = make(map[app.WorkKey]bool)
	}
	if root.goalActions[key] {
		return
	}
	root.goalActions[key] = true
	v.Sync()
	connection := v.Model.ConnectionID()
	in := domain.GoalRequest{OperationID: domain.NewID(), SessionID: session.ID, Target: *session.Goal, Action: action}
	if !v.do(app.Job{Method: "session.goal.control", Input: in, Apply: func(m *app.Model, b json.RawMessage, err error) {
		defer v.Sync()
		delete(root.goalActions, key)
		message := "目标操作尚未确认"
		if err != nil {
			message = err.Error()
		} else {
			var op domain.Operation
			if json.Unmarshal(b, &op) == nil && op.ID == in.OperationID && op.SessionID == in.SessionID {
				if op.State == domain.OperationConfirmed {
					return
				}
				if op.Error != "" {
					message = op.Error
				}
			}
		}
		m.ReportFeedback(app.Feedback{ID: in.OperationID, ConnectionID: connection, WorkspaceID: session.WorkspaceID, SessionID: session.ID, AutoDismiss: true, Title: "目标操作未完成", Body: message})
	}}) {
		delete(root.goalActions, key)
		v.Sync()
	}
}
