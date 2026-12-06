package main

import (
	"time"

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

func (a *mobileApp) disconnectedSessionLoadingState(c *ui.Context, host ui.Element) (caption, problem string, retry func()) {
	caption = "等待设备连接后读取会话"
	waitStart := ui.Local(host, "disconnected-wait-start", c.Now)
	retryFn := func() {
		*waitStart = time.Now()
		a.retryConnection()
	}
	state := a.connectionPresentation(c)
	phase := state.phase
	if phase == app.ConnectionWorkerUnavailable {
		return caption, "所属设备执行服务未就绪", func() {
			*waitStart = time.Now()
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
	elapsed := c.Now().Sub(*waitStart)
	if elapsed >= sessionCatalogTimeout {
		return caption, "暂时连不上所属设备", retryFn
	}
	c.After(sessionCatalogTimeout - elapsed)
	return caption, "", nil
}

func (a *mobileApp) openingConversation(c *ui.Context, split bool) bool {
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
		} else if !a.connectionPresentation(c).recovering() && read != nil && read.Error != "" {
			problem = "无法读取会话历史"
			retry = func() {
				if a.controller != nil {
					a.controller.Select(sid)
				}
			}
		}
	}
	p := palette(c)
	c.Root().Background(p.canvas)
	container := ui.Column(c.Key("opening-session")).Fill().Background(p.canvas).Transition(mobileFeedbackFade(120 * time.Millisecond))
	if opening == nil && !a.model.Connected {
		caption, problem, retry = a.disconnectedSessionLoadingState(c, container)
	}
	container.Children(func() {
		if split {
			a.conversationHeader(c, title, scope, nil, nil)
		}
		mobileSessionLoading(c.Key(sid), caption, problem, opening == nil && a.model.Connected, retry)
		if problem == "" {
			const delay = 200 * time.Millisecond
			started := ui.Local(container, "composer-skeleton-started:"+sid, c.Now)
			elapsed := c.Now().Sub(*started)
			if elapsed < delay {
				c.After(delay - elapsed)
			}
			mobileContent(c, conversationComposerWidth).Padding(4, conversationComposerInset, 0).
				Children(func() {
					frame := mobileComposerFrame(c, false).FillWidth().Height(mobileTapSize(c)).Role(ui.RoleNone)
					if elapsed < delay {
						frame.Opacity(0)
					} else {
						frame.Transition(mobileFeedbackFade(120 * time.Millisecond)).
							DrawOver(func(painter *ui.Painter, box ui.Rect) {
								painter.Fill(ui.Rect{X: box.X + 16, Y: box.Y + box.H/2 - 3, W: min(104, box.W/3), H: 6}, p.line, 3)
							})
					}
				})
		}
	})
	return true
}

func mobileSessionLoading(c *ui.Context, caption, problem string, reading bool, retry func()) {
	p := palette(c)
	stack := ui.Column(c).FillWidth().Grow(1).Basis(0).MinHeight(0).AlignItems(ui.Center).Justify(ui.Center).Clip().
		Transition(mobileFeedbackFade(120 * time.Millisecond))
	stack.Children(func() {
		if problem != "" {
			ui.Column(c).PaddingX(pageInset).Gap(8).AlignItems(ui.Center).Children(func() {
				label(c, problem, captionTextSize, p.secondary).Role(ui.RoleStatus)
				if retry != nil {
					action(c, "重试", retry)
				}
			})
			return
		}
		const delay = 200 * time.Millisecond
		started := ui.Local(stack, "started", c.Now)
		elapsed := c.Now().Sub(*started)
		if elapsed < delay {
			c.After(delay - elapsed)
		}
		reduced := c.Preferences().ReduceMotion
		ui.Column(c).FillWidth().MaxWidth(480).PaddingX(36).Gap(20).AlignItems(ui.Center).Children(func() {
			ui.Column(c).Height(132 + 26).Gap(6).AlignItems(ui.Center).Children(func() {
				if elapsed < delay {
					return
				}
				ui.Box(c.Key("loading-curve")).Size(132, 132).Role(ui.RoleNone).
					Transition(mobileFeedbackFade(120 * time.Millisecond)).Draw(func(painter *ui.Painter, r ui.Rect) {
					conversationui.PaintSessionLoadingCurve(painter, r, p.ink, painter.Now().Sub(*started)-delay, reduced)
					if !reduced && !mobileAppBackgrounded.Load() {
						painter.AnimationFrameRate(60)
					}
				})
				text := oneLine(c.Key("loading-caption"), caption, captionTextSize, p.secondary).Role(ui.RoleStatus).
					Transition(mobileFeedbackFade(120 * time.Millisecond))
				if reading {
					mobileShimmeredText(c, text, started.Add(delay))
				}
			})
			ui.Column(c).FillWidth().Gap(12).Role(ui.RoleNone).Children(func() {
				if elapsed < delay {
					return
				}
				for i, width := range []float32{88, 100, 72, 42} {
					pulse := reading && !reduced
					bar := ui.Box(c.Key(i)).WidthPercent(width).Height(6).Radius(3).
						Transition(mobileFeedbackFade(140 * time.Millisecond))
					if pulse {
						bar.Draw(func(painter *ui.Painter, r ui.Rect) {
							painter.Fill(r, mobileBreathingInk(painter, p.line, true), 3)
						})
					} else {
						bar.Background(p.line)
					}
				}
			})
		})
	})
}
