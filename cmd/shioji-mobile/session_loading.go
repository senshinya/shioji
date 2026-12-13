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

func (a *mobileApp) openingConversation(split bool) bool {
	c := ui.Current()
	opening := a.sessionOpening
	sid, title, scope, caption, problem := a.sessionLoadingTarget, "", "", "正在读取会话", ""
	var retry func()
	if opening != nil {
		sid, title, scope = opening.location.SessionID, opening.title, opening.scope
		caption, problem = "等待设备连接后读取会话", opening.problem
		if opening.retry && problem != "" {
			retry = func() {
				opening.problem, opening.retry = "", false
				a.awaitSessionListTarget(opening)
				a.retryConnection()
			}
		}
	} else {
		if sid == "" || a.model.SessionID != sid {
			return false
		}
		detail := a.model.Details[sid]
		read := a.model.HistoryReads[sid]
		session := a.session()
		if hasDisplayableLatestSessionHistory(detail, session) || a.preview && len(detail.Items) != 0 {
			a.sessionLoadingTarget = ""
			return false
		}
		title, scope = session.Title, a.conversationHeaderScope(session)
		if !a.model.Connected {
			caption = "等待设备连接后读取会话"
		} else if !a.connectionPresentation().recovering() && read != nil && read.Error != "" {
			problem = "无法读取会话历史"
			retry = func() {
				if a.controller != nil {
					a.controller.Select(sid)
				}
			}
		}
	}
	p := mobilePalette
	c.Root().Style(s.Background(p.canvas))
	container := ui.Column().Key("opening-session").Style(
		s.Width(s.Fill), s.Height(s.Fill), s.Background(p.canvas),
		mobileFeedbackFade(120*time.Millisecond),
	)
	if opening == nil && !a.model.Connected {
		caption, problem, retry = a.disconnectedSessionLoadingState(container)
	}
	container.Children(func() {
		if split {
			a.conversationHeader(title, scope, nil, nil)
		}
		mobileSessionLoading(caption, problem, opening == nil && a.model.Connected, retry)
		if problem == "" {
			const delay = 200 * time.Millisecond
			skeletonReady := ui.NewSignal(false)
			cancel := c.After(delay, func() { skeletonReady.Set(true) })
			ui.OnCleanup(cancel)
			mobileContent(conversationComposerWidth).Style(s.Padding(4, conversationComposerInset, 0)).
				Children(func() {
					ui.Show(skeletonReady.Get, func() {
						mobileComposerFrame(false).Style(
							s.Width(s.Fill), s.Height(mobileTapSize()),
							mobileFeedbackFade(120*time.Millisecond),
						).Role(ui.RoleNone).DrawOver(func(painter *ui.Painter, box ui.Rect) {
							painter.Fill(ui.Rect{X: box.X + 16, Y: box.Y + box.H/2 - 3, W: min(104, box.W/3), H: 6}, p.line, 3)
						})
					}, func() {
						mobileComposerFrame(false).Style(
							s.Width(s.Fill), s.Height(mobileTapSize()),
							ui.LiveOpacity(float32(0)),
						).Role(ui.RoleNone)
					})
				})
		}
	})
	return true
}

func mobileSessionLoading(caption, problem string, reading bool, retry func()) {
	c := ui.Current()
	p := mobilePalette
	stack := ui.Column().Key("session-loading").Style(
		s.Width(s.Fill), s.Grow(1), s.Basis(0), s.MinHeight(0),
		s.Align(s.Center), s.Justify(s.Center), s.Overflow(s.Clip),
		mobileFeedbackFade(120*time.Millisecond),
	)
	stack.Children(func() {
		if problem != "" {
			ui.Column().Style(s.Padding(0, pageInset, 0, pageInset), s.Gap(8), s.Align(s.Center)).Children(func() {
				label(problem, captionTextSize, p.secondary).Role(ui.RoleStatus)
				if retry != nil {
					action("重试", retry)
				}
			})
			return
		}
		const delay = 200 * time.Millisecond
		started := c.Now()
		readySig := ui.NewSignal(false)
		cancel := c.After(delay, func() { readySig.Set(true) })
		ui.OnCleanup(cancel)
		reduced := ui.Untrack(c.Preferences).ReduceMotion
		ui.Column().Style(s.Width(s.Fill), s.MaxWidth(480), s.Padding(0, 36, 0, 36), s.Gap(20), s.Align(s.Center)).Children(func() {
			ui.Column().Style(s.Height(132+26), s.Gap(6), s.Align(s.Center)).Children(func() {
				ui.Show(readySig.Get, func() {
					ui.Box().Key("loading-curve").Style(
						s.Width(132), s.Height(132),
						mobileFeedbackFade(120*time.Millisecond),
					).Role(ui.RoleNone).Draw(func(painter *ui.Painter, r ui.Rect) {
						conversationui.PaintSessionLoadingCurve(painter, r, p.ink, painter.Now().Sub(started)-delay, reduced)
						if !reduced && !mobileAppBackgrounded.Load() {
							painter.AnimationFrameRate(60)
						}
					})
					text := oneLine(caption, captionTextSize, p.secondary).Key("loading-caption").Style(
						mobileFeedbackFade(120 * time.Millisecond),
					).Role(ui.RoleStatus)
					if reading {
						mobileShimmeredText(text, started.Add(delay))
					}
				})
			})
			ui.Column().Style(s.Width(s.Fill), s.Gap(12)).Role(ui.RoleNone).Children(func() {
				ui.Show(readySig.Get, func() {
					for i, width := range []float32{88, 100, 72, 42} {
						pulse := reading && !reduced
						bgAttr := s.Of()
						if !pulse {
							bgAttr = s.Background(p.line)
						}
						bar := ui.Box().Key(i).Style(
							s.Width(s.Percent(width)), s.Height(6), s.Radius(3),
							bgAttr, mobileFeedbackFade(140*time.Millisecond),
						)
						if pulse {
							bar.Draw(func(painter *ui.Painter, r ui.Rect) {
								painter.Fill(r, mobileBreathingInk(painter, p.line, true), 3)
							})
						}
					}
				})
			})
		})
	})
}
