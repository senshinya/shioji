package ui

import (
	"encoding/json"
	"errors"
	"math"
	"time"

	"github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

type recoveryState struct {
	Result       protocol.RecoveryResult
	Busy         bool
	Confirm      string
	check        recoveryCheckPhase
	checkStarted time.Time
	Details      bool
	Advanced     bool
	Selected     map[string]bool
}

type recoveryCheckPhase uint8

const (
	recoveryCheckIdle recoveryCheckPhase = iota
	recoveryCheckWaiting
	recoveryCheckVisible
)

func (s *recoveryState) observeCheck(pending bool, now time.Time) {
	if !pending {
		s.check, s.checkStarted = recoveryCheckIdle, time.Time{}
		return
	}
	if s.check == recoveryCheckIdle {
		s.check, s.checkStarted = recoveryCheckWaiting, now
	}
	if now.Sub(s.checkStarted) >= 300*time.Millisecond {
		s.check = recoveryCheckVisible
	}
}

var recoveryIcon = svg("M16 6a7 7 0 1 0 1 7M16 2v5h-5")

type recoveryViewSnap struct {
	detail      domain.SessionDetail
	info        *domain.SessionRecovery
	state       *recoveryState
	active      bool
	mode        domain.RecoveryPhase
	busy        bool
	disabled    bool
	connected   bool
	workerMinor int
}

func (v *View) recovery(t *n.Theme, d domain.SessionDetail) {
	c := n.Current()
	sig := v.signals()
	sessionID := d.Session.ID
	key := v.Model.ConnectionID() + "/" + sessionID

	if v.recoveries == nil {
		v.recoveries = map[string]*recoveryState{}
	}
	if v.recoveries[key] == nil {
		v.recoveries[key] = &recoveryState{}
	}

	var checkCancel func()
	stopCheckTimer := func() {
		if checkCancel != nil {
			checkCancel()
			checkCancel = nil
		}
	}
	n.OnCleanup(stopCheckTimer)

	localRev := n.NewSignal(uint64(0))
	bumpLocal := func() {
		localRev.Set(localRev.Peek() + 1)
	}

	readSnap := func() recoveryViewSnap {
		sig.bannerRev.Get()
		sig.requestsRev.Get()
		sig.composerRev.Get()
		sig.feedbackRev.Get()
		localRev.Get()

		m := v.Model
		curDetail := d
		if live, ok := m.Details[sessionID]; ok && live.Session.ID != "" {
			curDetail = live
		}
		if v.feedbackStatusID != "" && v.feedbackStatusID != "recovery" {
			curDetail.Session.Status = "completed"
			curDetail.Session.Recovery = nil
		}
		st := v.recoveries[key]
		if st == nil {
			st = &recoveryState{}
			v.recoveries[key] = st
		}
		info := curDetail.Session.Recovery
		canContinue := info != nil && info.CanContinue && (curDetail.Session.Status == "abandoned" || curDetail.Session.Status == "interrupted" || curDetail.Session.Status == "failed")
		needsRecovery := curDetail.Session.Status.NeedsRecovery()
		pending := needsRecovery && m.WorkerMinor >= 7 && (info == nil || info.Phase == "checking")
		st.observeCheck(pending, c.Now())

		expanded := needsRecovery && !pending && !canContinue
		active := expanded || canContinue
		if pending {
			remaining := 300*time.Millisecond - c.Now().Sub(st.checkStarted)
			if st.check == recoveryCheckWaiting {
				if checkCancel == nil && remaining > 0 {
					checkCancel = c.After(remaining, func() {
						checkCancel = nil
						bumpLocal()
					})
				}
			} else {
				active = true
			}
		} else {
			stopCheckTimer()
		}

		mode := domain.RecoveryChecking
		if active {
			if expanded {
				mode = domain.RecoveryAttention
			}
			if canContinue {
				mode = domain.RecoveryReady
			}
		}
		busy := st.Busy || m.Connected && info != nil && info.Phase == "checking"
		disabled := busy || !m.Connected || m.WorkerMinor < 7
		return recoveryViewSnap{
			detail:      curDetail,
			info:        info,
			state:       st,
			active:      active,
			mode:        mode,
			busy:        busy,
			disabled:    disabled,
			connected:   m.Connected,
			workerMinor: m.WorkerMinor,
		}
	}

	initial := n.Untrack(readSnap)
	initialHeight := float32(26)
	if initial.active {
		if initial.mode == domain.RecoveryAttention {
			initialHeight = 88
		} else if initial.mode == domain.RecoveryReady {
			initialHeight = 44
		}
	}

	naturalHeight := n.NewSignal(initialHeight)
	retainedSession := n.NewSignalFunc(initial.detail.Session, nil)
	retainedMode := n.NewSignal(initial.mode)

	n.Watch(func() bool { return readSnap().active }, func(active, _ bool) {
		if active {
			snap := n.Untrack(readSnap)
			retainedSession.Set(snap.detail.Session)
			retainedMode.Set(snap.mode)
		}
	})
	n.Watch(func() domain.RecoveryPhase { return readSnap().mode }, func(next, _ domain.RecoveryPhase) {
		snap := n.Untrack(readSnap)
		if snap.active {
			retainedSession.Set(snap.detail.Session)
			retainedMode.Set(next)
		}
	})

	anim := motionAnimation(240 * time.Millisecond)
	shownAnim := n.NewAnimated(func() float32 {
		if initial.active {
			return initialHeight
		}
		return 0
	}(), anim)
	gapAnim := n.NewAnimated(func() float32 {
		if initial.active {
			return 8
		}
		return 0
	}(), anim)
	n.Watch(func() float32 {
		if readSnap().active {
			return naturalHeight.Get()
		}
		return 0
	}, func(target, _ float32) {
		if n.Untrack(c.Preferences).ReduceMotion {
			shownAnim.Jump(target)
			return
		}
		shownAnim.Animate(target, anim)
	})
	n.Watch(func() float32 {
		if readSnap().active {
			return 8
		}
		return 0
	}, func(target, _ float32) {
		if n.Untrack(c.Preferences).ReduceMotion {
			gapAnim.Jump(target)
			return
		}
		gapAnim.Animate(target, anim)
	})

	card := n.Column().Key("session-recovery:"+key).
		Style(
			style.Width(style.Fill),
			style.MaxWidth(768),
			style.Overflow(style.Clip),
			style.Height(func() style.Length { return style.Px(shownAnim.Get()) }),
			style.Dynamic(func() style.Attr { return style.Margin(style.Pad(0, 0, gapAnim.Get()-8, 0)) }),
			style.Background(func() style.Color {
				if retainedMode.Get() == domain.RecoveryChecking {
					return style.Palette.Background
				}
				return style.Transparent
			}),
		).
		Label("执行恢复").
		Hidden(func() bool { return shownAnim.Get() == 0 && gapAnim.Get() == 0 }).
		IgnoreInput(func() bool { return !readSnap().active }).
		AccessHidden(func() bool { return !readSnap().active })

	card.Children(func() {
		n.Show(func() bool { return shownAnim.Get() > 0 }, func() {
			n.DynamicOn(retainedMode.Get, func(mode domain.RecoveryPhase) {
				content := n.Column().Key("recovery-content:"+string(mode)).
					Style(
						style.Width(style.Fill),
						style.NoShrink(true),
						fadeStyle(180*time.Millisecond),
						n.LivePose(func() style.Transform {
							if c.Preferences().ReduceMotion {
								return style.Transform{}
							}
							presence := gapAnim.Get() / 8
							return style.Transform{Y: 8 * (1 - presence)}
						}),
					)

				if mode == domain.RecoveryChecking {
					content.Children(func() {
						n.Row().Style(style.Height(26), style.Gap(7), style.Align(style.Baseline)).Children(func() {
							textFn := func() string {
								if !readSnap().connected {
									return "连接后核对上次回复"
								}
								return "正在核对上次回复…"
							}
							inlineSymbol(recoveryIcon, "正在核对上次回复…", n.Font{Family: n.Untrack(c.Theme).Font, Size: 12, Weight: 400}, statusIconSize, style.Palette.TextMuted)
							status := n.Text(textFn).Style(style.FontSize(12), style.FixedLineHeight(20), style.TextColor(style.Palette.TextMuted), style.Grow(1))
							n.Dynamic(func() {
								sig.feedbackRev.Get()
								v.feedbackStatusPager(c.Theme(), len(v.feedbackStatuses), v.feedbackSelection)
							})
							if n.Untrack(readSnap).connected {
								shimmer(status, style.Palette.TextMuted, style.Palette.Text)
							}
						})
					})
				} else if mode == domain.RecoveryReady {
					content.Children(func() {
						processingPanelSurface(
							n.Row().Style(style.Width(style.Fill), style.Height(44), style.Padding(8, processingPanelInset), style.Gap(8), style.Align(style.Center)).Label("会话恢复提示"),
							nil,
						).Children(func() {
							labelFn := func() string {
								if retainedSession.Get().Status == "interrupted" {
									return "上次回复已中断"
								}
								return "上次回复未完成"
							}
							n.Row().Style(style.Gap(7), style.Align(style.Baseline), style.Grow(1)).Children(func() {
								inlineSymbol(recoveryIcon, "上次回复未完成", n.Font{Family: n.Untrack(c.Theme).Font, Size: 12, Weight: 400}, statusIconSize, style.Palette.TextMuted)
								n.Text(labelFn).Style(style.FontSize(12), style.FixedLineHeight(20), style.TextColor(style.Palette.TextMuted))
								n.Dynamic(func() {
									sig.feedbackRev.Get()
									v.feedbackStatusPager(c.Theme(), len(v.feedbackStatuses), v.feedbackSelection)
								})
							})
							button := ghost("继续原会话").Style(style.Height(28), style.FontSize(12), style.Padding(0, 10, 0, 10)).
								Disabled(func() bool {
									snap := readSnap()
									return snap.disabled || v.Model.RunReadiness().State != "ready" || v.continuationPending(sessionID)
								})
							button.OnClick(func() {
								v.continueSession(button.Bounds())
								v.Sync()
							})
							more := iconButton(moreActionsIcon, "更多恢复操作").Style(style.Width(28), style.Height(28)).
								Disabled(func() bool { return readSnap().busy })
							v.choiceMenuDyn(t, "recovery:"+key, more, func() []menuChoice {
								return []menuChoice{{id: "new-session", name: "在新会话接续", choose: func() {
									v.recoveryDraft(sessionID)
									v.Sync()
								}}}
							})
						})
					})
				} else {
					v.recoveryAttention(t, content, readSnap, bumpLocal)
				}

				content.DrawOver(func(_ *n.Painter, r n.Rect) {
					if r.H > 0 && math.Abs(float64(naturalHeight.Peek()-r.H)) > .5 {
						naturalHeight.Set(r.H)
					}
				})
			})
		})
	})
}

func (v *View) recoveryDraft(id string) {
	root := v.splitRoot()
	if err := root.Model.PrepareRecoveryDraft(id); err != nil {
		v.Model.Error = err.Error()
		v.Sync()
		return
	}
	root.closeParallel()
	root.home()
	root.selected = ""
	root.focusComposer = true
	root.Sync()
}

func (v *View) continuationPending(id string) bool {
	for _, input := range v.Model.Pending {
		if input.SessionID == id {
			return true
		}
	}
	return false
}

func (v *View) continueSession(origin n.Rect) {
	if v.Controller == nil {
		return
	}
	m := v.Model
	in, err := m.BeginContinuation()
	if err != nil {
		m.Error = err.Error()
		v.Sync()
		return
	}
	sent := v.beginPresentedSend(in, "")
	// The action originates in the recovery row, but its label is not the
	// message text. Keep the normal reading width throughout the transition.
	sent.source.Y = origin.Y
	var prepare func() error
	if v.Saver != nil {
		state, _ := v.persistenceModel().EncodeState()
		v.Saver.QueueEncoded(state)
		v.lastQueued = state
		prepare = v.Saver.FlushLatest
	}
	if !v.do(app.Job{Prepare: prepare, Method: "session.submit", Input: in, Apply: func(model *app.Model, b json.RawMessage, err error) {
		if err != nil {
			v.presentedSendError(model, in, err)
			return
		}
		var op domain.Operation
		if err = json.Unmarshal(b, &op); err != nil || op.ID != in.OperationID {
			v.presentedSendError(model, in, errors.New("设备未确认接续请求"))
			return
		}
		model.Accepted(in, op)
		v.acceptHomeSend(model, op)
	}}) {
		delete(m.Pending, in.OperationID)
		delete(m.PendingDevices, in.OperationID)
		v.sent = nil
		v.clearHomeSend()
	}
	v.Sync()
}

func (v *View) reconcileSession(s domain.Session, action string, state *recoveryState) {
	if state.Busy || v.Controller == nil {
		return
	}
	state.Busy = true
	connection := v.Model.ConnectionID()
	in := protocol.RecoveryInput{SessionID: s.ID, Revision: s.Revision, Action: action}
	if action == "stop-tasks" {
		for id, selected := range state.Selected {
			if selected {
				in.Targets = append(in.Targets, id)
			}
		}
	}
	if !v.do(app.Job{ConnectionID: connection, Method: "session.reconcile", Input: in, Apply: func(m *app.Model, b json.RawMessage, err error) {
		state.Busy = false
		if err != nil {
			state.Result.Message = err.Error()
			return
		}
		var result protocol.RecoveryResult
		if err = json.Unmarshal(b, &result); err != nil || result.SessionID != s.ID {
			state.Result.Message = "恢复回执与会话不一致，请重新核对"
			return
		}
		state.Result = result
		if action == "stop-tasks" {
			state.Selected = map[string]bool{}
		}
		if result.Status == "unknown" || result.Status == "active" {
			state.Details = true
		}
		if device := m.DeviceStates[connection]; device != nil {
			device.Readiness = result.Readiness
			m.RefreshDevices()
		} else if m.ConnectionID() == connection {
			m.Readiness = result.Readiness
		}
		if m.ConnectionID() == connection {
			m.Error = ""
		}
	}}) {
		state.Busy = false
	}
	v.Sync()
}
