package ui

import (
	"time"

	"github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/conversationui"
	"shioji/internal/domain"
)

const (
	loadingCurveSize = 168
	// Keep the static skeleton for short reads. Starting a second
	// indicator just before the first chunk arrives looks like a flash.
	sessionLoadingDelay = 320 * time.Millisecond
	sessionLoadingFade  = 120 * time.Millisecond
)

var sessionLoadingEase = n.CubicBezier(.2, 0, 0, 1)

// Each pane owns only its current opening. Worker reads, execution and pending
// requests retain their existing independent lifecycle.
type sessionLoading struct {
	session, connection, epoch string
	thread                     string
	started, ready             time.Time
	finished                   bool
	error                      string
	frame, skeleton, content   float32
	history, progress, body    float32
	readyFrame, readyProgress  float32
	rev                        *n.Signal[uint64]
	frameLoop                  *n.FrameLoop
	delayCancel                func()
	pendingScrollEnd           bool
	measuring, measured        bool
}

func (s *sessionLoading) ensureRev() *n.Signal[uint64] {
	if s.rev == nil {
		s.rev = n.NewSignal(uint64(0))
	}
	return s.rev
}

func (s *sessionLoading) stopTimers() {
	if s == nil {
		return
	}
	if s.frameLoop != nil {
		s.frameLoop.Stop()
		s.frameLoop = nil
	}
	if s.delayCancel != nil {
		s.delayCancel()
		s.delayCancel = nil
	}
}

func (v *View) bumpSessionLoad() {
	sig := v.signals().sessionLoadRev
	sig.Set(sig.Peek() + 1)
}

func (v *View) clearSessionLoading() {
	if v.sessionLoad != nil {
		v.sessionLoad.stopTimers()
		v.sessionLoad = nil
		v.bumpSessionLoad()
	}
}

func loadingFraction(elapsed, duration time.Duration) float32 {
	return sessionLoadingEase(min(1, max(0, float32(elapsed)/float32(duration))))
}

func (v *View) syncSessionLoading() {
	c := n.Current()
	m := v.Model
	if m.SessionID == "" || v.homeSend != nil || v.Controller == nil || v.devices || v.workspaceEditor != nil {
		v.clearSessionLoading()
		return
	}
	d := m.Details[m.SessionID]
	thread := d.Session.ThreadID
	if s := v.sessionLoad; s != nil {
		switch {
		case s.session != m.SessionID || s.connection != m.ConnectionID():
			v.clearSessionLoading()
		case s.thread != "" && thread != "" && s.thread != thread:
			motion := v.historyExit
			if motion != nil && motion.in.Restart && motion.in.SessionID == m.SessionID && motion.phase >= historyDispatched {
				// The initiating pane already owns the replacement bubble and anchor.
				s.thread = thread
			} else {
				v.clearSessionLoading()
			}
		case s.epoch != m.ConnectionEpoch:
			if s.finished && (d.HasLoadedHistory() || len(d.Items) > 0) {
				// An already visible reader keeps its transcript across brief reconnects.
				s.epoch = m.ConnectionEpoch
			} else {
				v.clearSessionLoading()
			}
		}
	}
	// A new visit opens at latest unless search is targeting a specific message
	// inside an older paged history window.
	findTargetID := ""
	if f := v.findState(); f.mode != findClosed {
		if f.result.ItemID != "" {
			findTargetID = f.result.ItemID
		} else if f.target.id != "" {
			findTargetID = f.target.id
		}
	}
	ready := d.HasLoadedHistory() && (d.History == nil || !d.History.Newer)
	if findTargetID != "" && d.HasLoadedHistory() {
		targetLoaded := false
		for _, item := range d.Items {
			if item.ID == findTargetID {
				targetLoaded = true
				break
			}
		}
		if targetLoaded {
			ready = true
		} else if p := v.historyPage; (p != nil && p.session == m.SessionID && p.read != nil) || (m.HistoryReads[m.SessionID] != nil && m.HistoryReads[m.SessionID].Pending) {
			// Wait for the targeted AroundID page rather than flashing the latest window.
			ready = false
		} else if d.History != nil && d.History.Newer {
			ready = true
		}
	}
	read := m.HistoryReads[m.SessionID]
	preview := read != nil && read.Pending && read.Preview
	if v.sessionLoad == nil {
		if ready && !preview {
			v.sessionLoad = &sessionLoading{session: m.SessionID, connection: m.ConnectionID(), epoch: m.ConnectionEpoch, thread: thread, rev: n.NewSignal(uint64(0))}
			v.sessionLoad.finish()
			return // Cached history, including an authoritative empty history.
		}
		known := false
		for _, session := range m.Snapshot.Sessions {
			known = known || session.ID == m.SessionID
		}
		if !known {
			return
		}
		v.sessionLoad = &sessionLoading{session: m.SessionID, connection: m.ConnectionID(), epoch: m.ConnectionEpoch, thread: thread, started: c.Now(), rev: n.NewSignal(uint64(0))}
	}
	s := v.sessionLoad
	rev := s.ensureRev()
	if thread != "" {
		s.thread = thread
	}
	if s.finished {
		return // Paging and history replacement in this visit stay silent.
	}
	ensureFrameLoop := func() {
		if v.sessionLoadLoop != nil {
			v.sessionLoadLoop.Start()
			return
		}
		if s.frameLoop != nil {
			return
		}
		s.frameLoop = n.OnFrame(func(_ n.Frame) bool {
			if v.sessionLoad != s || s.finished {
				s.frameLoop = nil
				return false
			}
			v.syncSessionLoading()
			return v.sessionLoad == s && !s.finished && s.frameLoop != nil
		})
	}
	if ready && preview && s.ready.IsZero() {
		// Let the native list measure the tail behind the skeleton. A tail
		// shorter than the viewport needs leading room before it is revealed.
		if !s.measuring && !s.measured {
			s.measuring = true
			var mounted bool
			n.OnFrame(func(_ n.Frame) bool {
				if v.sessionLoad != s || m.HistoryReads[s.session] != read || !read.Pending {
					s.measuring = false
					return false
				}
				list := v.lists[s.session]
				if list == nil || list.preview != read || list.el == nil {
					return true
				}
				if !mounted {
					mounted = true
					return true
				}
				list.previewInset = max(0, list.el.Bounds().H-list.el.ContentHeight())
				list.el.ResetFollowBaseline()
				v.bump(v.transcriptRev(s.session))
				s.measured = true
				s.measuring = false
				v.syncSessionLoading()
				return false
			})
		}
		if !s.measured {
			return
		}
	}
	if ready {
		if s.ready.IsZero() {
			pendingForkGlide := v.historyExit != nil && !v.historyExit.in.Restart && v.historyExit.targetSession == m.SessionID && !v.historyExit.targetAnchored()
			if !pendingForkGlide && findTargetID == "" {
				s.pendingScrollEnd = true
				if list := v.lists[m.SessionID]; list != nil {
					list.ScrollToEnd()
				}
			}
		}
		if s.frame == 0 && s.progress == 0 || c.Preferences().ReduceMotion {
			s.finish()
			rev.Update(func(x uint64) uint64 { return x + 1 })
			v.bumpSessionLoad()
			v.bump(v.transcriptRev(m.SessionID), v.signals().composerRev)
			return
		}
		if s.ready.IsZero() {
			s.ready = c.Now()
			s.readyFrame, s.readyProgress = s.frame, s.progress
		}
		elapsed := c.Now().Sub(s.ready)
		exit := loadingFraction(elapsed, sessionLoadingFade)
		s.progress = s.readyProgress * (1 - exit)
		s.body = s.readyFrame * (1 - exit)
		s.frame = s.readyFrame + (1-s.readyFrame)*exit
		// Crossfade in the same frames. Waiting until the loader has
		// vanished leaves the whole reading area blank at the handoff.
		s.history = exit
		if s.readyProgress == 0 {
			s.skeleton = s.body
			s.content = exit
			if elapsed >= sessionLoadingFade {
				s.finish()
				v.bump(v.transcriptRev(m.SessionID), v.signals().composerRev)
			} else {
				ensureFrameLoop()
			}
			rev.Update(func(x uint64) uint64 { return x + 1 })
			v.bumpSessionLoad()
			return
		}
		s.skeleton = 1 - loadingFraction(elapsed-sessionLoadingFade, 180*time.Millisecond)
		s.content = loadingFraction(elapsed-sessionLoadingFade-20*time.Millisecond, 220*time.Millisecond)
		if elapsed >= sessionLoadingFade+240*time.Millisecond {
			s.finish()
			v.bump(v.transcriptRev(m.SessionID), v.signals().composerRev)
		} else {
			ensureFrameLoop()
		}
		rev.Update(func(x uint64) uint64 { return x + 1 })
		v.bumpSessionLoad()
		return
	}
	s.ready = time.Time{}
	s.error = ""
	if read := m.HistoryReads[m.SessionID]; read != nil && !read.Pending {
		s.error = read.Error
	}
	if p := v.historyPage; p != nil && p.session == m.SessionID && p.error != "" {
		s.error = p.error
	}
	if phase := v.currentConnectionPhase(); phase != app.ConnectionIdle {
		s.error = v.connectionBlocker()
	}
	elapsed := c.Now().Sub(s.started)
	s.frame = loadingFraction(elapsed, sessionLoadingFade)
	s.body, s.progress = s.frame, 0
	s.content, s.history = 0, 0
	if c.Preferences().ReduceMotion || s.error != "" {
		s.frame, s.body = 1, 1
	}
	s.skeleton = s.body
	if elapsed < sessionLoadingDelay && s.error == "" {
		if s.frame < 1 {
			ensureFrameLoop()
		} else {
			if s.frameLoop != nil {
				s.frameLoop.Stop()
				s.frameLoop = nil
			}
			if s.delayCancel == nil {
				s.delayCancel = c.After(sessionLoadingDelay-elapsed, func() {
					s.delayCancel = nil
					if v.sessionLoad == s && !s.finished {
						v.syncSessionLoading()
					}
				})
			}
		}
		rev.Update(func(x uint64) uint64 { return x + 1 })
		v.bumpSessionLoad()
		return
	}
	s.progress = loadingFraction(elapsed-sessionLoadingDelay, sessionLoadingFade)
	if c.Preferences().ReduceMotion || s.error != "" {
		s.progress = 1
	}
	if s.frame < 1 || s.progress < 1 {
		ensureFrameLoop()
	} else if s.frameLoop != nil {
		s.frameLoop.Stop()
		s.frameLoop = nil
	}
	rev.Update(func(x uint64) uint64 { return x + 1 })
	v.bumpSessionLoad()
}

func (s *sessionLoading) finish() {
	s.stopTimers()
	s.finished = true
	s.frame, s.content, s.history = 1, 1, 1
	s.skeleton, s.progress, s.body = 0, 0, 0
}

// Keep the first layout of a long reply out of sidebar reorders and archive
// collapses, whether the history is cached or arrives during the animation.
// The read, acknowledgement, selection and composer proceed immediately.
func (v *View) waitingForSidebar(id string) bool {
	g := &v.splitRoot().navigationGeometry
	if id == "" || v.Controller == nil || g.opening == nil || g.opening.Peek() != id {
		return false
	}
	items := v.Model.Details[id].Items
	// A short closing message can follow a large code block in the same
	// reply. Earlier prompts should not delay opening a short reply.
	for i := len(items) - 1; i >= 0; i-- {
		if items[i].Kind == "user" {
			break
		}
		if items[i].Kind == "assistant" && len(items[i].Text) >= 1024 {
			return g.opening.Get() == id
		}
	}
	return false
}

func (v *View) loadingHistoryOpacity() float32 {
	_ = v.signals().sessionLoadRev.Get()
	if s := v.sessionLoad; s != nil {
		return s.history
	}
	return 1
}

func (v *View) loadingBlocksComposer() bool {
	_ = v.signals().sessionLoadRev.Get()
	if s := v.sessionLoad; s != nil {
		return s.content == 0
	}
	return false
}

func (v *View) loadingComposerContent(content n.Element, home bool) {
	if home {
		return
	}
	rev := v.signals().sessionLoadRev
	content.Style(n.LiveOpacity(func() float32 {
		_ = rev.Get()
		if s := v.sessionLoad; s != nil {
			return s.content
		}
		return 1
	})).IgnoreInput(func() bool {
		_ = rev.Get()
		if s := v.sessionLoad; s != nil {
			return s.content == 0
		}
		return false
	}).Disabled(func() bool {
		_ = rev.Get()
		if s := v.sessionLoad; s != nil {
			return s.content == 0
		}
		return false
	})
}

func (v *View) loadingComposerSkeleton(t *n.Theme) {
	rev := v.signals().sessionLoadRev
	n.Show(func() bool {
		_ = rev.Get()
		return v.sessionLoad != nil && (v.sessionLoad.skeleton > 0 || v.sessionLoad.content == 0)
	}, func() {
		n.Column().Key("opening-composer-skeleton").Style(
			style.Position(style.Absolute),
			style.Left(0),
			style.Right(0),
			style.Top(0),
			style.Bottom(0),
			style.Opacity(func() float32 {
				_ = rev.Get()
				if s := v.sessionLoad; s != nil {
					return s.skeleton
				}
				return 0
			}),
		).IgnoreInput(true).Role(n.RoleNone).Label("发送框加载骨架").Draw(func(p *n.Painter, r n.Rect) {
			ink := t.Border.Alpha(.65)
			if t.Dark {
				ink = t.Border.Alpha(.5)
			}
			left, right := r.X+14, r.X+r.W-14
			p.Fill(n.Rect{X: left, Y: r.Y + 19, W: 64, H: 6}, ink, 3)
			p.Fill(n.Rect{X: left, Y: r.Y + 48, W: min(240, r.W*.38), H: 6}, ink, 3)
			cy := r.Y + r.H - 22
			p.Fill(n.Rect{X: left, Y: cy - 8, W: 16, H: 16}, ink, 4)
			p.Fill(n.Rect{X: left + 28, Y: cy - 3, W: min(104, (r.W-100)*.35), H: 6}, ink, 3)
			p.Fill(n.Rect{X: left + 28 + min(104, (r.W-100)*.35) + 12, Y: cy - 3, W: min(64, (r.W-100)*.22), H: 6}, ink, 3)
			p.Fill(n.Rect{X: right - 28, Y: cy - 14, W: 28, H: 28}, ink, 14)
		})
		// History hydration must not hide an already known active turn's Stop.
		n.Show(func() bool {
			_ = rev.Get()
			return v.loadingBlocksComposer() && v.Model.ActiveTurn() != "" && v.Model.Active() && !v.stoppingTurn(v.Model.ActiveTurn())
		}, func() {
			n.Column().Key("opening-stop").Style(style.Position(style.Absolute), style.Right(14), style.Bottom(8)).Children(func() {
				control(14).Style(style.Width(toolbarActionSize), style.Height(toolbarActionSize), style.Radius(14), style.Background(style.Palette.Accent), style.TextColor(style.Palette.AccentText)).Label("停止当前轮").Disabled(!v.Model.Connected || !v.Model.RunReadiness().Capabilities.Interrupt).Children(func() { n.Icon(stop).Style(style.Width(toolbarIconSize), style.Height(toolbarIconSize)) }).OnClick(func() {
					v.interrupt()
				})
			})
		})
	})
}

func (v *View) sessionLoadingOverlay(t *n.Theme) {
	rev := v.signals().sessionLoadRev
	n.Show(func() bool {
		_ = rev.Get()
		s := v.sessionLoad
		return s != nil && (s.body > 0 || s.progress > 0 || v.waitingForSidebar(s.session))
	}, func() {
		s := v.sessionLoad
		if s == nil {
			return
		}
		bottom := max(108, v.dockHeight) + 8
		n.Column().Key("session-loading:"+s.session).Style(
			style.Position(style.Absolute),
			style.Left(18),
			style.Right(18),
			style.Top(48),
			style.Bottom(bottom),
			style.Overflow(style.Clip),
			style.Align(style.Center),
			style.Justify(style.Center),
		).Children(func() {
			n.DynamicOn(func() string {
				_ = rev.Get()
				if cur := v.sessionLoad; cur != nil {
					return cur.error
				}
				return ""
			}, func(errText string) {
				if errText != "" {
					n.Column().Style(
						style.Align(style.Center),
						style.Gap(12),
						style.Opacity(func() float32 {
							_ = rev.Get()
							if cur := v.sessionLoad; cur != nil {
								return cur.progress
							}
							return 0
						}),
					).Children(func() {
						label := "无法读取会话历史"
						action := statusAction{label: "重试读取", accessibilityLabel: "重试读取会话", run: func() { v.retrySessionLoading() }}
						if blocker := v.connectionBlocker(); blocker != "" {
							label, action = blocker, v.connectionRecoveryAction()
						}
						n.Text(label).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted)).Tooltip(feedbackDetails(errText))
						n.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
							if v.currentConnectionPhase() == app.ConnectionWorkerUnavailable {
								if key := v.Model.ConnectionID(); v.canOpenRemoteTerminal(key) {
									ghost("打开终端").OnClick(func() {
										v.openRemoteTerminal(key, v.currentRemoteWorkdir(key))
									})
								}
							}
							button := ghost(action.label).Disabled(action.disabled)
							if action.accessibilityLabel != "" {
								button.Label(action.accessibilityLabel)
							}
							button.OnClick(func() {
								action.run()
							})
						})
					})
					return
				}
				n.Column().Style(style.Width(style.Fill), style.MaxWidth(560), style.Align(style.Center), style.Gap(24)).Children(func() {
					// Reserve the curve and label before their delayed entrance, so the
					// immediately visible skeleton keeps the same position throughout.
					n.Column().Style(
						style.Height(loadingCurveSize+8+20),
						style.Align(style.Center),
						style.Gap(8),
						style.Opacity(func() float32 {
							_ = rev.Get()
							if cur := v.sessionLoad; cur != nil {
								return cur.progress
							}
							return 0
						}),
					).Children(func() {
						n.Show(func() bool {
							_ = rev.Get()
							return v.sessionLoad != nil && v.sessionLoad.progress > 0
						}, func() {
							cur := v.sessionLoad
							if cur == nil {
								return
							}
							v.sessionLoadingCurve(t, cur)
							caption := "正在读取会话"
							if !v.Model.Connected || v.currentConnectionPhase() == app.ConnectionSwitching {
								caption = "等待设备连接后读取会话"
							}
							label := n.Text(caption).Style(style.FontSize(12), style.FixedLineHeight(20), style.TextColor(style.Palette.TextMuted))
							shimmer(label, t.TextMuted, t.Text, cur.started.Add(sessionLoadingDelay))
						})
					})
					n.Column().Style(
						style.Width(style.Fill),
						style.Padding(0, 8, 0, 8),
						style.Gap(12),
						style.Opacity(func() float32 {
							_ = rev.Get()
							if cur := v.sessionLoad; cur != nil {
								if v.waitingForSidebar(cur.session) {
									return cur.frame
								}
								return cur.body
							}
							return 0
						}),
					).Role(n.RoleNone).Label("会话正文加载骨架").Children(func() {
						ink := style.LightDark(style.Palette.Border.Alpha(.65), style.Palette.Border.Alpha(.5))
						for _, width := range []float32{88, 100, 72, 42} {
							n.Column().Style(style.Width(style.Percent(width)), style.Height(6), style.Radius(3), style.Background(ink))
						}
					})
				})
			})
		})
	})
}

func (v *View) retrySessionLoading() {
	if v.sessionLoad == nil {
		return
	}
	if v.Model.WorkerMinor >= 37 && v.historyPage != nil {
		v.requestHistory(domain.HistoryQuery{}, true)
	} else {
		v.Controller.SelectDevice(v.Model.ConnectionID(), v.Model.SessionID)
	}
}

func (v *View) sessionLoadingCurve(t *n.Theme, s *sessionLoading) {
	c := n.Current()
	reduced := n.Untrack(c.Preferences).ReduceMotion
	n.Column().Key("opening-rose").Style(style.Width(loadingCurveSize), style.Height(loadingCurveSize)).Role(n.RoleNone).Label("会话加载曲线").Draw(func(p *n.Painter, box n.Rect) {
		now := p.Now()
		if !s.ready.IsZero() {
			// Freeze the exit pose while the curve fades.
			now = s.ready
		}
		conversationui.PaintSessionLoadingCurve(p, box, t.Text, now.Sub(s.started.Add(sessionLoadingDelay)), reduced)
		if !reduced && s.ready.IsZero() {
			p.AnimationFrameRate(60)
		}
	})
}
