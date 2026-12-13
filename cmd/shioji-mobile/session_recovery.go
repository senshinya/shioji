//go:build ios || android

package main

import (
	"fmt"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/domain"
	"shioji/internal/protocol"
)

type mobileRecoveryState struct {
	request       mobileRequest
	checkingSince time.Time
	confirming    bool
	message       string
	retained      domain.Session
}

func (a *mobileApp) recoveryStateFor(key string) *mobileRecoveryState {
	if a.recoveryStates == nil {
		a.recoveryStates = make(map[string]*mobileRecoveryState)
	}
	st := a.recoveryStates[key]
	if st == nil {
		st = &mobileRecoveryState{}
		a.recoveryStates[key] = st
	}
	return st
}

func (a *mobileApp) recoveryControls(parent *mygo.Window, s domain.Session, editor *mobileDraftEditor) {
	c := ui.Current()
	m := a.model
	frame := ui.Column().Key("recovery-presence:"+s.ID).Style(style.Width(style.Fill), style.Overflow(style.Clip), style.NoShrink(true))
	info := s.Recovery
	canContinue := mobileCanContinueRecovery(s)
	present := s.ID != "" && !s.ReadOnlyHistory() && (s.Status.NeedsRecovery() || canContinue)
	state := a.recoveryStateFor(m.Snapshot.DeviceID + ":" + s.ID + ":" + s.ThreadID)
	checking := !canContinue && s.Status.NeedsRecovery() && (info == nil || info.Phase == domain.RecoveryChecking)
	busy := state.request.busy || state.confirming
	checkingConnected := m.Connected || a.transientConnectionDeferred()
	if checking && checkingConnected && m.WorkerMinor >= 7 && !busy && state.request.err == "" {
		if state.checkingSince.IsZero() {
			state.checkingSince = c.Now()
		}
		if wait := state.checkingSince.Add(300 * time.Millisecond).Sub(c.Now()); wait > 0 {
			cancel := c.After(wait, func() { a.bump(a.signals().composerRev, a.signals().detailRev) })
			ui.OnCleanup(cancel)
			present = false
		}
	} else {
		state.checkingSince = time.Time{}
	}

	if present {
		state.retained = s
	}
	mobilePanelPresence(frame, present, 240*time.Millisecond, func() {
		s := state.retained
		if s.ID == "" {
			return
		}
		mode := "checking"
		switch {
		case mobileCanContinueRecovery(s):
			mode = "continue"
		case s.Recovery != nil && s.Recovery.Phase != domain.RecoveryChecking:
			mode = "blocked"
		}
		ui.Column().Key(mode).Style(style.Width(style.Fill), mobileFeedbackFade(mobileReplyFade)).Children(func() {
			a.recoveryPanel(parent, s, editor, state)
		})
	})
}

func mobileCanContinueRecovery(s domain.Session) bool {
	return s.Recovery != nil && s.Recovery.CanContinue &&
		(s.Status == domain.ExecutionInterrupted || s.Status == domain.ExecutionAbandoned || s.Status == domain.ExecutionFailed)
}

func (a *mobileApp) recoveryPanel(parent *mygo.Window, s domain.Session, editor *mobileDraftEditor, state *mobileRecoveryState) {
	m := a.model
	info := s.Recovery
	canContinue := mobileCanContinueRecovery(s)
	checking := !canContinue && s.Status.NeedsRecovery() && (info == nil || info.Phase == domain.RecoveryChecking)
	busy := state.request.busy || state.confirming
	p := mobilePalette
	connected := m.Connected && m.ConnectionEpoch != "" && m.WorkerMinor >= 7
	recovering := a.connectionPresentation().recovering()
	historyReady := m.Details[s.ID].HasLoadedHistory()
	draftReady := !busy && a.draftPage == nil && historyReady &&
		!m.HasPendingInputForSession("") && m.ActiveQueueEdit(s.ID).ID == "" && !editor.pending()
	openDraft := func() { a.prepareRecoveryDraft(parent, s, editor) }
	mobileInlinePanel().Key("recovery-panel").Style(style.Padding(0, panelInset, 0, panelInset), style.Gap(panelContentGap)).Children(func() {
		if canContinue {
			title := "上次回复未完成"
			if s.Status == domain.ExecutionInterrupted {
				title = "上次回复已中断"
			}
			ready := m.SessionReadiness(s)
			continueDisabled := !connected || busy || !historyReady || ready.State != domain.RuntimeReady ||
				!ready.Capabilities.Continue || m.HasPendingInputForSession(s.ID) || s.ContextChanged
			ui.Row().Style(style.Wrap(true), style.MinHeight(mobileTapSize()), style.Gap(2), style.Align(style.Center)).Children(func() {
				recoveryHeading(title, false)
				action("继续原会话", func() {
					if _, ok := a.mobileRecoverySource(parent, s); !ok {
						return
					}
					in, err := m.BeginContinuationInSession(s.ID)
					if err != nil {
						state.request.err = err.Error()
						state.request.bump()
						return
					}
					a.deliverSubmission(in, "session.submit", "")
				}).Key("recovery-continue").Style(style.Padding(0, 4, 0, 4)).KeepFocus().Disabled(continueDisabled)
				iconButton("更多恢复操作", moreSymbol, 17, nil).Key("recovery-more").KeepFocus().
					Menu(func(menu *ui.Menu) {
						menu.Item("在新会话接续").Disabled(!draftReady).OnClick(func() {
							openDraft()
						})
					})
			})
			if continueDisabled && !busy {
				reason := ""
				switch {
				case recovering:
				case !connected:
					reason = "当前离线，连接设备后可继续原会话"
				case !historyReady:
					reason = "正在同步会话历史，稍后可继续"
				case s.ContextChanged:
					reason = "工作区上下文已变更，建议在新会话中接续"
				case m.HasPendingInputForSession(s.ID):
					reason = "存在待核对发送，请先处理"
				case a.agentReadinessPending():
					reason = "正在同步运行配置，稍后可继续"
				case ready.State != domain.RuntimeReady:
					reason = "当前 Agent 尚未就绪，请先检查配置"
				case !ready.Capabilities.Continue:
					reason = "当前 Agent 不支持直接续跑，可在新会话接续"
				}
				if reason != "" {
					ui.Row().Key("continue-hint").Style(style.Wrap(true), style.Gap(6), style.Padding(0, 0, 4, 21), style.Align(style.Center)).Children(func() {
						label(reason, captionTextSize, p.secondary).Style(style.Grow(1), style.MinWidth(0))
						if draftReady {
							action("新会话接续", openDraft).Key("recovery-new-session").Style(style.Padding(0, 4, 0, 4))
						}
					})
				}
			}
		} else if checking && state.request.err == "" {
			title := "正在恢复会话…"
			if !connected && !recovering {
				title = "连接设备后自动恢复会话"
			}
			ui.Row().Style(style.MinHeight(mobileTapSize()), style.Align(style.Center)).Children(func() { recoveryHeading(title, connected && !recovering) })
		} else {
			title := "暂时无法继续"
			if s.Status == domain.ExecutionAbandoned {
				title = "原会话暂时无法恢复"
			}
			ui.Row().Style(style.Padding(6, 0, 0), style.Align(style.Center)).Children(func() { recoveryHeading(title, false) })
			message := state.message
			if message == "" && info != nil {
				message = info.Message
			}
			if message != "" {
				label(message, captionTextSize, p.secondary).Style(style.Padding(0, 0, 0, 21))
			}
			ui.Row().Style(style.Wrap(true), style.GapX(4)).Children(func() {
				action("重试恢复", func() {
					a.reconcileMobileSession(parent, s, state, "check")
				}).Key("recovery-retry").KeepFocus().Disabled(!connected || busy)
				if info != nil && len(info.Tasks) != 0 {
					action("查看处理方法", func() { a.openRecoveryDetails(parent, s) }).Key("recovery-details").Disabled(busy)
				}
				if info != nil && info.CanEnd && !info.NeedsStop && s.Status == domain.ExecutionUnknown {
					action("结束旧轮记录…", func() {
						a.confirmEndOldTurn(parent, s, state)
					}).Key("recovery-end-turn").Disabled(!connected || busy)
				}
				if s.Status == domain.ExecutionAbandoned {
					action("在新会话接续", openDraft).Key("recovery-abandoned-new").Disabled(!draftReady)
				}
			})
		}
		if state.request.err != "" || state.request.busy && !checking {
			state.request.status()
		}
	})
}

func recoveryHeading(title string, checking bool) {
	p := mobilePalette
	ui.Row().Style(style.Grow(1), style.MinWidth(0), style.Gap(6), style.Align(style.Baseline)).Children(func() {
		font := mobileStatusFont(captionTextSize)
		transcriptSymbol(refreshSymbol, title, font, 15, p.secondary)
		text := label(title, captionTextSize, p.ink).Style(style.Font(font.Family), style.FixedLineHeight(mobileStatusLineHeight(font)), style.Shrink(1), style.MinWidth(0))
		if checking {
			mobileShimmeredText(text)
		}
	})
}

func (a *mobileApp) mobileRecoverySource(parent *mygo.Window, source domain.Session) (domain.Session, bool) {
	if !a.visibleLinkSource(parent, source) {
		return domain.Session{}, false
	}
	current := a.sessionByID(source.ID)
	w := a.workspace(current.WorkspaceID)
	return current, w.ID != "" && w.DeviceID == a.model.Snapshot.DeviceID && !w.Archived && !current.Archived && !current.ReadOnlyHistory()
}

func (a *mobileApp) prepareRecoveryDraft(parent *mygo.Window, source domain.Session, editor *mobileDraftEditor) {
	m := a.model
	if _, ok := a.mobileRecoverySource(parent, source); !ok || a.draftPage != nil ||
		!m.Details[source.ID].HasLoadedHistory() || m.HasPendingInputForSession("") ||
		m.ActiveQueueEdit(source.ID).ID != "" || editor.pending() {
		return
	}
	editor.Publish(m, editor.target.key)
	previous := m.SessionID
	if err := m.PrepareRecoveryDraft(source.ID); err != nil {
		m.Error = err.Error()
		a.refresh()
		return
	}
	// The native draft page restores the previously selected pane on cancel.
	m.SessionID = previous
	a.presentDraft(parent, true)
	a.save()
}

func (a *mobileApp) reconcileMobileSession(parent *mygo.Window, source domain.Session, state *mobileRecoveryState, action string) {
	current, ok := a.mobileRecoverySource(parent, source)
	if !ok || state.request.busy || !a.model.Connected || a.model.ConnectionEpoch == "" || a.model.WorkerMinor < 7 {
		return
	}
	if action == "end" && (current.Revision != source.Revision || current.Status != domain.ExecutionUnknown ||
		current.Recovery == nil || !current.Recovery.CanEnd || current.Recovery.NeedsStop) {
		state.request.err = "会话状态已改变，请重新核对"
		a.refresh()
		return
	}
	epoch := a.model.ConnectionEpoch
	state.message = ""
	a.pageJob(parent, &state.request, "session.reconcile", protocol.RecoveryInput{SessionID: current.ID, Revision: current.Revision, Action: action},
		decodePage(func(result protocol.RecoveryResult) error {
			if result.SessionID != current.ID {
				return fmt.Errorf("恢复回执与会话不一致，请重新核对")
			}
			if _, currentScope := a.mobileRecoverySource(parent, current); currentScope && a.model.ConnectionEpoch == epoch {
				state.message = result.Message
				a.model.Readiness = result.Readiness
			}
			return nil
		}))
}

func (a *mobileApp) confirmEndOldTurn(parent *mygo.Window, source domain.Session, state *mobileRecoveryState) {
	if _, ok := a.mobileRecoverySource(parent, source); !ok || state.confirming || state.request.busy {
		return
	}
	epoch := a.model.ConnectionEpoch
	state.confirming = true
	go func() {
		result, err := mygo.Dialog.Message(mygo.MessageOptions{
			Parent: parent, Type: mygo.MessageWarning, Message: "结束旧轮记录？",
			Detail:  "请先确认旧任务已停止。待发消息会继续暂停。",
			Buttons: []string{"取消", "结束旧轮记录"}, DestructiveButtons: []int{1},
		})
		mygo.RunOnMain(func() {
			state.confirming = false
			if _, ok := a.mobileRecoverySource(parent, source); !ok {
				return
			}
			if err == nil && result.Button == 1 {
				if a.model.ConnectionEpoch == epoch {
					a.reconcileMobileSession(parent, source, state, "end")
				} else {
					state.request.err = "连接已改变，请重新核对"
				}
			}
			a.refresh()
		})
	}()
}

func (a *mobileApp) openRecoveryDetails(parent *mygo.Window, source domain.Session) {
	if _, ok := a.mobileRecoverySource(parent, source); !ok {
		return
	}
	w := a.page("恢复详情", func() {
		mobilePageBody(func() {
			s := a.sessionByID(source.ID)
			mobilePageContext(s.Title, a.deviceName())
			if info := s.Recovery; info != nil {
				if info.Message != "" {
					mobileMessage(info.Message)
				}
				for i, task := range info.Tasks {
					if task.Command != "" {
						label(task.Command, captionTextSize, mobilePalette.secondary).Key(i).
							Style(style.Font("monospace"), style.Padding(5, 0)).Selectable()
					}
				}
			}
		})
	})
	a.pushNative(parent, w)
}
