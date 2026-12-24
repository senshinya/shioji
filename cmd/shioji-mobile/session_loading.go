//go:build ios || android

package main

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/conversationui"
	"shioji/internal/domain"
)

// Live items can arrive before an initial history read has even been queued.
func hasLatestSessionHistory(detail domain.SessionDetail) bool {
	return detail.HasLoadedHistory() && (detail.History == nil || !detail.History.Newer)
}

// hasDisplayableLatestSessionHistory mirrors desktop session loading: once a
// session's latest history for the current thread has been loaded into memory,
// render it immediately on reopen or reconnect while fresh history loads in the
// background, instead of obscuring cached messages behind a loading wall.
func hasDisplayableLatestSessionHistory(detail domain.SessionDetail, session domain.Session) bool {
	if !hasLatestSessionHistory(detail) {
		return false
	}
	if session.ID != "" && detail.Session.ID != "" && detail.Session.ThreadID != session.ThreadID {
		return false
	}
	return true
}

// hasFreshLatestSessionHistory distinguishes an up-to-date cached tail from a
// cached visit that predates a reconnect, reset, or newer catalog state.
func hasFreshLatestSessionHistory(detail domain.SessionDetail, session domain.Session) bool {
	if !hasLatestSessionHistory(detail) {
		return false
	}
	if detail.History != nil && detail.History.Invalidated {
		return false
	}
	if session.ID != "" && detail.Session.ID != "" {
		if detail.Session.ThreadID != session.ThreadID ||
			detail.Session.Revision < session.Revision ||
			detail.Session.Status != session.Status {
			return false
		}
	}
	return true
}

func (a *mobileApp) hasReadyLatestSessionHistory(id string, session domain.Session) bool {
	if a.controller != nil && !a.model.Connected {
		return false
	}
	return hasFreshLatestSessionHistory(a.model.Details[id], session)
}

func (a *mobileApp) disconnectedSessionLoadingState(_ ui.Element) (caption, problem string, retry func()) {
	c := ui.Current()
	caption = "等待设备连接后读取会话"
	if a.disconnectedWaitStart.IsZero() {
		a.disconnectedWaitStart = c.Now()
	}
	retryFn := func() {
		a.disconnectedWaitStart = time.Now()
		a.retryConnection()
	}
	state := a.connectionPresentation()
	phase := state.phase
	if phase == app.ConnectionWorkerUnavailable {
		return caption, "所属设备执行服务未就绪", func() {
			a.disconnectedWaitStart = time.Now()
			a.checkWorkerService()
		}
	}
	if state.tailnet == deviceTailnetPaused {
		return caption, a.tailnetPausedRowLabel(), retryFn
	}
	if phase == app.ConnectionUnavailable || phase == app.ConnectionSyncFailed {
		return caption, "暂时连不上所属设备", retryFn
	}
	if state.recovering() && phase != app.ConnectionOpening {
		return caption, "", nil
	}
	elapsed := c.Now().Sub(a.disconnectedWaitStart)
	if elapsed >= sessionCatalogTimeout {
		return caption, "暂时连不上所属设备", retryFn
	}
	cancel := c.After(sessionCatalogTimeout-elapsed, func() {
		a.bump(a.signals().detailRev)
	})
	ui.OnCleanup(cancel)
	return caption, "", nil
}

// Keep the same page from catalog selection through the first history read.
// DynamicOn keys can run outside a window, so only build UI in the body.
func (a *mobileApp) openingSessionID() string {
	if opening := a.sessionOpening; opening != nil {
		return opening.location.SessionID
	}
	sid := a.sessionLoadingTarget
	if sid == "" || sid != a.model.SessionID {
		return ""
	}
	a.transcriptRev(sid).Get()
	detail := a.model.Details[sid]
	if hasDisplayableLatestSessionHistory(detail, a.session()) || a.preview && len(detail.Items) != 0 {
		return ""
	}
	return sid
}

func (a *mobileApp) openingConversation(sid string, split bool) {
	sig := a.signals()
	container := ui.Column().Key("opening-session:"+sid).Style(
		s.Width(s.Fill), s.Height(s.Fill), s.Background(mobilePalette.canvas),
		mobileFeedbackFade(120*time.Millisecond),
	)
	container.Children(func() {
		if split {
			ui.Dynamic(func() {
				sig.headerRev.Get()
				if opening := a.sessionOpening; opening != nil {
					a.conversationHeader(opening.title, opening.scope, nil, nil)
					return
				}
				session := a.session()
				a.conversationHeader(session.Title, a.conversationHeaderScope(session), nil, nil)
			})
		}
		mobileSessionLoadingPanel(true, func() mobileLoadingStatus {
			sig.detailRev.Get()
			sig.sessionsRev.Get()
			a.transcriptRev(sid).Get()
			if opening := a.sessionOpening; opening != nil {
				state := mobileLoadingStatus{caption: "等待设备连接后读取会话", problem: opening.problem}
				if opening.retry && opening.problem != "" {
					state.retry = func() {
						opening.problem, opening.retry = "", false
						a.awaitSessionListTarget(opening)
						a.retryConnection()
					}
				}
				return state
			}
			return a.entryLoadingStatus(sid, container)
		})
	})
}

type mobileLoadingStatus struct {
	caption, problem string
	reading          bool
	retry            func()
}

func (a *mobileApp) entryLoadingStatus(sid string, host ui.Element) mobileLoadingStatus {
	if !a.model.Connected {
		caption, problem, retry := a.disconnectedSessionLoadingState(host)
		return mobileLoadingStatus{caption: caption, problem: problem, retry: retry}
	}
	if read := a.model.HistoryReads[sid]; read != nil && read.Error != "" && !a.connectionPresentation().recovering() {
		return mobileLoadingStatus{problem: "无法读取会话历史", retry: func() {
			if a.controller != nil {
				a.controller.Select(sid)
			}
		}}
	}
	return mobileLoadingStatus{caption: "正在读取会话", reading: true}
}

func mobileSessionLoading(caption, problem string, reading bool, retry func()) {
	mobileSessionLoadingPanel(false, func() mobileLoadingStatus {
		return mobileLoadingStatus{caption: caption, problem: problem, reading: reading, retry: retry}
	})
}

// Only entering or leaving the loading state owns the delay and animation.
// History reads, live events and connection changes can update the copy without
// remounting the curve, skeleton or composer placeholder.
func mobileSessionLoadingPanel(composer bool, read func() mobileLoadingStatus) {
	p := mobilePalette
	// Keep retry callbacks current without replaying the error transition.
	var retry func()
	status := ui.NewSignalFunc(mobileLoadingStatus{}, func(a, b mobileLoadingStatus) bool {
		return a.caption == b.caption && a.problem == b.problem && a.reading == b.reading && (a.retry == nil) == (b.retry == nil)
	})
	ui.Effect(func() {
		next := read()
		retry = next.retry
		status.Set(next)
	})
	ui.DynamicOn(func() bool {
		st := status.Get()
		return st.problem == "" && st.caption != ""
	}, func(loading bool) {
		if !loading {
			ui.Dynamic(func() {
				st := status.Get()
				if st.problem == "" {
					return
				}
				ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Justify(s.Center), s.Padding(0, pageInset),
					s.Gap(8), s.Align(s.Center), mobileFeedbackFade(120*time.Millisecond),
				).Children(func() {
					label(st.problem, captionTextSize, p.secondary).Role(ui.RoleStatus)
					if st.retry != nil {
						action("重试", func() {
							if retry != nil {
								retry()
							}
						})
					}
				})
			})
			return
		}
		mobileLoadingSkeleton(status, composer)
	})
}

func mobileLoadingSkeleton(status ui.Reader[mobileLoadingStatus], composer bool) {
	c := ui.Current()
	p := mobilePalette
	const delay = 320 * time.Millisecond
	visibleAt := c.Now().Add(delay)
	ready := ui.NewSignal(false)
	ui.OnCleanup(c.After(delay, func() { ready.Set(true) }))
	reduced := ui.Untrack(c.Preferences).ReduceMotion
	ui.Column().Key("session-loading").Style(
		s.Width(s.Fill), s.Grow(1), s.Basis(0), s.MinHeight(0),
		s.Align(s.Center), s.Justify(s.Center), s.Overflow(s.Clip),
	).Children(func() {
		ui.Show(ready.Get, func() {
			ui.Column().Style(s.Width(s.Fill), s.MaxWidth(480), s.Padding(0, 36),
				s.Gap(20), s.Align(s.Center), mobileFeedbackFade(120*time.Millisecond)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Height(132+26), s.Gap(6), s.Align(s.Center)).Children(func() {
					ui.Box().Key("loading-curve").Style(s.Width(132), s.Height(132)).Role(ui.RoleNone).Draw(func(painter *ui.Painter, r ui.Rect) {
						conversationui.PaintSessionLoadingCurve(painter, r, p.ink, painter.Now().Sub(visibleAt), reduced)
						if !reduced && !mobileAppBackgrounded.Load() {
							painter.AnimationFrameRate(60)
						}
					})
					first := true
					ui.Dynamic(func() {
						st := status.Get()
						text := oneLine(st.caption, captionTextSize, p.secondary).Key("loading-caption").Role(ui.RoleStatus)
						if !reduced {
							text.Style(s.Exit(s.Opacity(0)), ui.Animate(&ui.Transition{
								Animation: ui.Animation{Duration: mobileReplyFade, Ease: ui.EaseOut},
								Opacity:   true,
							}))
							if !first {
								text.Style(s.Enter(s.Opacity(0)))
							}
							first = false
						}
						if st.reading {
							mobileShimmeredText(text, visibleAt)
						}
					})
				})
				ui.Column().Style(s.Width(s.Fill), s.Gap(12)).Role(ui.RoleNone).Children(func() {
					for i, width := range []float32{88, 100, 72, 42} {
						bar := ui.Box().Key(i).Style(s.Width(s.Percent(width)), s.Height(6), s.Radius(3))
						bar.Draw(func(painter *ui.Painter, r ui.Rect) {
							painter.Fill(r, mobileBreathingInk(painter, p.line, status.Get().reading && !reduced), 3)
						})
						ui.Watch(func() bool { return status.Get().reading }, func(_, _ bool) { bar.Repaint() })
					}
				})
			})
		})
	})
	if composer {
		mobileContent(conversationComposerWidth).Style(s.Padding(4, conversationComposerInset, 0)).Children(func() {
			ui.Show(ready.Get, func() {
				mobileComposerFrame(false).Style(s.Width(s.Fill), s.Height(mobileTapSize()), mobileFeedbackFade(120*time.Millisecond)).Role(ui.RoleNone).DrawOver(func(painter *ui.Painter, box ui.Rect) {
					painter.Fill(ui.Rect{X: box.X + 16, Y: box.Y + box.H/2 - 3, W: min(104, box.W/3), H: 6}, p.line, 3)
				})
			}, func() {
				ui.Box().Style(s.Width(s.Fill), s.Height(mobileTapSize()))
			})
		})
	}
}
