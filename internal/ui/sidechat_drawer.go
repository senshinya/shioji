package ui

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

type sideChatEntry struct {
	ID          string
	Question    string
	Answer      string
	Revision    int64
	Model       string
	Pending     bool
	Error       string
	GeneratedAt time.Time
}

type sideChatDrawerState struct {
	Open             bool
	Collapsed        bool
	SessionID        string
	Entries          []sideChatEntry
	Draft            string
	draftSig         *n.Signal[string]
	Busy             bool
	FocusInput       bool
	SnapshotRevision int64
	Scroll           *n.ScrollState
	lastScrollSig    int
	pendingSince     time.Time
}

func (st *sideChatDrawerState) ensureState() {
	if st.Scroll == nil {
		st.Scroll = n.NewScrollState()
	}
	if st.draftSig == nil {
		st.draftSig = n.NewSignal(st.Draft)
	} else if st.draftSig.Peek() != st.Draft {
		st.draftSig.Set(st.Draft)
	}
}

type sideChatForkPrefill struct {
	SourceSessionID string
	Draft           string
}

func (v *View) sideChatFor(sessionID string) *sideChatDrawerState {
	if v.sideChats == nil {
		v.sideChats = map[string]*sideChatDrawerState{}
	}
	st := v.sideChats[sessionID]
	if st == nil {
		st = &sideChatDrawerState{SessionID: sessionID, Scroll: n.NewScrollState(), draftSig: n.NewSignal("")}
		v.sideChats[sessionID] = st
	}
	st.ensureState()
	return st
}

// openSideChatDrawer opens the docked `/btw` side-chat panel above the main
// composer without affecting the main transcript, inspector, or composer.
func (v *View) openSideChatDrawer(prefillQuestion string) {
	sid := v.Model.SessionID
	if sid == "" {
		return
	}
	st := v.sideChatFor(sid)
	st.Open = true
	st.Collapsed = false
	st.FocusInput = true
	if detail, ok := v.Model.Details[sid]; ok {
		st.SnapshotRevision = detail.Session.Revision
	}
	if q := strings.TrimSpace(prefillQuestion); q != "" {
		v.askSideChat(sid, q)
	}
	v.bump(v.signals().sideChatRev)
}

// tryBtwCommand intercepts `/btw` and `/btw <question>` typed in the main
// session composer, routing them to the ephemeral read-only side-chat window
// instead of submitting to the main conversation thread.
func (v *View) tryBtwCommand() bool {
	if v.Model.SessionID == "" {
		return false
	}
	key := v.Model.DraftKey()
	raw := strings.TrimSpace(v.Model.Drafts[key])
	if raw == "" {
		return false
	}
	lower := strings.ToLower(raw)
	if lower != "/btw" && !strings.HasPrefix(lower, "/btw ") && !strings.HasPrefix(lower, "/btw\n") {
		return false
	}
	question := strings.TrimSpace(raw[4:])
	v.Model.Drafts[key] = ""
	v.openSideChatDrawer(question)
	return true
}

func (v *View) askSideChat(sessionID, question string) {
	question = strings.TrimSpace(question)
	if question == "" || sessionID == "" {
		return
	}
	st := v.sideChatFor(sessionID)
	if st.Busy {
		return
	}
	var history []protocol.SideChatMessage
	for _, e := range st.Entries {
		if e.Pending || e.Error != "" {
			continue
		}
		history = append(history,
			protocol.SideChatMessage{Role: "user", Text: e.Question},
			protocol.SideChatMessage{Role: "assistant", Text: e.Answer},
		)
	}
	entryID := domain.NewID()
	st.Entries = append(st.Entries, sideChatEntry{
		ID:       entryID,
		Question: question,
		Pending:  true,
	})
	st.Draft = ""
	st.draftSig.Set("")
	st.Busy = true
	v.bump(v.signals().sideChatRev)

	if v.Controller == nil {
		v.finishSideChatEntry(sessionID, entryID, protocol.SideChatAskResult{}, errors.New("当前未连接到设备执行服务"))
		return
	}
	detail := v.Model.Details[sessionID]
	wsID := detail.Session.WorkspaceID
	if wsID == "" {
		wsID = v.Model.WorkspaceID
	}
	target, err := v.Model.AttachmentTarget(v.ControllerDirectory(), wsID)
	if err != nil {
		v.finishSideChatEntry(sessionID, entryID, protocol.SideChatAskResult{}, err)
		return
	}
	v.Controller.AttachmentTask(func() app.Update {
		ctx, cancel := context.WithTimeout(context.Background(), 95*time.Second)
		defer cancel()
		res, callErr := target.AskSideChat(ctx, sessionID, question, history)
		return func(_ *app.Model) {
			v.finishSideChatEntry(sessionID, entryID, res, callErr)
		}
	})
}

func (v *View) finishSideChatEntry(sessionID, entryID string, res protocol.SideChatAskResult, err error) {
	st := v.sideChatFor(sessionID)
	st.Busy = false
	for i := range st.Entries {
		if st.Entries[i].ID != entryID {
			continue
		}
		st.Entries[i].Pending = false
		if err != nil {
			st.Entries[i].Error = err.Error()
		} else {
			st.Entries[i].Answer = res.Answer
			st.Entries[i].Revision = res.Revision
			st.Entries[i].Model = res.Model
			st.Entries[i].GeneratedAt = res.GeneratedAt
			if res.Revision > 0 {
				st.SnapshotRevision = res.Revision
			}
		}
		break
	}
	v.bump(v.signals().sideChatRev)
}

// bringSideChatToComposer carries the side-chat Q&A conclusion into the main
// session composer so the user can review or send it on the main thread.
func (v *View) bringSideChatToComposer(entry sideChatEntry) {
	if strings.TrimSpace(entry.Answer) == "" {
		return
	}
	key := v.Model.DraftKey()
	summary := fmt.Sprintf("（旁路追问结论）\n问：%s\n答：%s\n\n", strings.TrimSpace(entry.Question), strings.TrimSpace(entry.Answer))
	existing := v.Model.Drafts[key]
	next := summary
	if strings.TrimSpace(existing) != "" {
		next = existing + "\n\n" + summary
	}
	v.Model.Drafts[key] = next
	v.focusComposer = true
}

// forkFromSideChat converts an ephemeral side-chat conclusion into an
// independent forked session at the current session state, pre-filling the
// forked composer with the side-chat question and answer.
func (v *View) forkFromSideChat(entry sideChatEntry) {
	sid := v.Model.SessionID
	detail := v.Model.Details[sid]
	source := detail.Session
	if source.ID == "" {
		return
	}
	prefill := fmt.Sprintf("基于旁路追问继续探索：\n问：%s\n答：%s\n\n请在此基础上继续：", strings.TrimSpace(entry.Question), strings.TrimSpace(entry.Answer))
	v.pendingSideChatFork = &sideChatForkPrefill{
		SourceSessionID: source.ID,
		Draft:           prefill,
	}
	m := v.persistenceModel()
	if v.historyReady(source) && m.Details[source.ID].CanForkSession(m.SessionReadiness(source).Capabilities) {
		v.forkSession(source, "")
	} else {
		v.pendingSideChatFork = nil
		v.bringSideChatToComposer(entry)
		v.reportFeedback(app.Feedback{
			ID:        "sidechat-fork-busy",
			Title:     "当前会话正在执行，暂不能分叉",
			Body:      "已将旁路追问结论带入主输入框，等待本轮结束后即可分叉或发送",
			Kind:      app.FeedbackInformation,
			Ephemeral: true,
		})
	}
}

func (v *View) applyPendingSideChatForkPrefill() {
	pf := v.pendingSideChatFork
	if pf == nil {
		return
	}
	sid := v.Model.SessionID
	if sid == "" || sid == pf.SourceSessionID {
		return
	}
	detail := v.Model.Details[sid]
	if detail.Session.ForkedFrom == pf.SourceSessionID {
		key := v.Model.DraftKey()
		if strings.TrimSpace(v.Model.Drafts[key]) == "" {
			v.Model.Drafts[key] = pf.Draft
		}
		v.focusComposer = true
		v.pendingSideChatFork = nil
	}
}

// sideChatDocked renders the collapsible `/btw` side-chat panel directly above
// the main composer inside conversation-dock. Because it participates in dock
// layout measurement (v.dockHeight), it never overlaps transcript messages,
// stays aligned with the composer width, and collapses to a single 36px strip.
func (v *View) sideChatDocked(t *n.Theme) {
	c := n.Current()
	sid := v.Model.SessionID
	if sid == "" {
		return
	}
	sig := v.signals()
	frame := n.Column().Key("sidechat-docked:"+sid).Style(s.Width(s.Fill), s.MaxWidth(760), s.Overflow(s.Clip)).Label("临时旁聊")
	animatedContentHeight(frame, func() bool {
		sig.sideChatRev.Get()
		st := v.sideChats[sid]
		return st != nil && st.Open
	}, 180*time.Millisecond, func() {
		n.DynamicOn(func() *sideChatDrawerState {
			sig.sideChatRev.Get()
			return v.sideChats[sid]
		}, func(st *sideChatDrawerState) {
			if st == nil {
				return
			}
			st.ensureState()
			headerMetaFn := func() string {
				sig.sideChatRev.Get()
				sig.composerRev.Get()
				cfg := v.Model.Config()
				ctxParts := []string{}
				if st.SnapshotRevision > 0 {
					ctxParts = append(ctxParts, fmt.Sprintf("只读快照 rev %d", st.SnapshotRevision))
				} else {
					ctxParts = append(ctxParts, "只读快照")
				}
				if modelLabel := strings.TrimSpace(cfg.Model); modelLabel != "" {
					ctxParts = append(ctxParts, modelLabel)
				}
				ctxText := strings.Join(ctxParts, " · ")

				answered := 0
				for _, e := range st.Entries {
					if !e.Pending && e.Error == "" && e.Answer != "" {
						answered++
					}
				}
				if st.Collapsed {
					if answered > 0 {
						return fmt.Sprintf("· %d 轮已答", answered)
					} else if st.Busy {
						return "· 回答中…"
					}
					return "· 点击展开"
				}
				return ctxText
			}

			panel := n.Column().Key("sidechat-panel:"+sid).
				Style(overlayHitArea, s.Width(s.Fill), s.Radius(12), s.Background(colorRaised), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Shadow(s.BoxShadow{X: 0, Y: 4, Blur: 18, Spread: 0, Color: s.RGBA(0, 0, 0, .09)}), s.Overflow(s.Clip))
			panel.Children(func() {
				// 1. Stationary header with animated collapse chevron
				n.Row().Key("sc-head").Style(
					s.Width(s.Fill), s.Height(36), s.Padding(0, 8, 0, 12), s.Gap(8),
					s.Dynamic(func() s.Attr {
						sig.sideChatRev.Get()
						if st.Collapsed {
							return s.Background(colorRaised)
						}
						return s.Background(s.Palette.Surface)
					}),
					s.Align(s.Center),
				).Children(func() {
					titleBtn := control(6).Style(s.Grow(1), s.MinWidth(0), s.Height(28), s.Padding(0, 4), s.Gap(7), s.Radius(6), s.Align(s.Center)).Label("切换临时旁聊展开状态")
					titleBtn.Children(func() {
						n.Icon(inlineTagSessionIcon).Style(s.Width(13), s.Height(13), s.TextColor(s.Palette.TextMuted), s.NoShrink(true))
						n.Text("临时旁聊").Style(s.FontSize(12), s.FontWeight(500), s.TextColor(s.Palette.Text), s.SingleLine(true))
						n.Text(headerMetaFn).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
					})
					titleBtn.OnClick(func() {
						st.Collapsed = !st.Collapsed
						if !st.Collapsed {
							st.FocusInput = true
						}
						v.bump(v.signals().sideChatRev)
					})
					foldLabelFn := func() string {
						sig.sideChatRev.Get()
						if st.Collapsed {
							return "展开旁聊"
						}
						return "收起旁聊"
					}
					foldBtn := control(6).Style(s.Width(toolbarActionSize), s.Height(toolbarActionSize), s.Align(s.Center), s.Justify(s.Center)).Label(foldLabelFn).Tooltip(foldLabelFn)
					foldBtn.Children(func() {
						n.Icon(disclosureDown).Style(
							s.Width(toolbarIconSize),
							s.Height(toolbarIconSize),
							s.TextColor(s.Palette.TextMuted),
							s.Rotate(func() float32 {
								sig.sideChatRev.Get()
								if st.Collapsed {
									return 180
								}
								return 0
							}),
							n.Animate(&n.Transition{Animation: motionAnimation(160 * time.Millisecond), Pose: true}),
						)
					})
					foldBtn.OnClick(func() {
						st.Collapsed = !st.Collapsed
						if !st.Collapsed {
							st.FocusInput = true
						}
						v.bump(v.signals().sideChatRev)
					})
					iconButton(closeIcon, "关闭并丢弃").Tooltip("关闭并丢弃").OnClick(func() {
						st.Open = false
						st.Collapsed = false
						v.bump(v.signals().sideChatRev)
					})
				})

				// 2. Real-height animated expandable body + composer
				expandable := n.Column().Key("sc-expandable").Style(s.Width(s.Fill), s.Overflow(s.Clip))
				animatedContentHeight(expandable, func() bool {
					sig.sideChatRev.Get()
					return !st.Collapsed
				}, 180*time.Millisecond, func() {
					n.Box().Style(s.Width(s.Fill), s.Height(1), s.NoShrink(true), s.Background(s.Palette.Border))

					computeScrollSig := func() int {
						sig.sideChatRev.Get()
						scrollSig := len(st.Entries) * 4
						if len(st.Entries) > 0 {
							last := st.Entries[len(st.Entries)-1]
							if last.Pending {
								if st.pendingSince.IsZero() {
									st.pendingSince = c.Now()
								}
								scrollSig += 1
							} else {
								st.pendingSince = time.Time{}
								if last.Answer != "" {
									scrollSig += 2
								}
								if last.Error != "" {
									scrollSig += 3
								}
							}
						} else {
							st.pendingSince = time.Time{}
						}
						return scrollSig
					}
					n.Watch(computeScrollSig, func(scrollSig, _ int) {
						if scrollSig != st.lastScrollSig {
							st.lastScrollSig = scrollSig
							st.Scroll.ScrollTo(0, math.MaxFloat32, motionAnimation(200*time.Millisecond))
						}
					})
					n.ScrollView().Key("sc-scroll").TrackScroll(st.Scroll).Style(s.Width(s.Fill), s.MaxHeight(188), s.Background(s.Palette.Background)).Children(func() {
						n.Column().Key("sc-body").Style(s.Width(s.Fill), s.Padding(10, 12), s.Gap(9)).Children(func() {
							n.Dynamic(func() {
								sig.sideChatRev.Get()
								curTheme := c.Theme()
								if len(st.Entries) == 0 {
									n.Text("基于当前会话只读快照快速追问。").Style(s.FontSize(12), s.FixedLineHeight(18), s.TextColor(s.Palette.TextMuted))
								}
								for _, entry := range st.Entries {
									e := entry
									n.Column().Key("sc-e:"+e.ID).Style(s.Width(s.Fill), s.Gap(7), liftFadeStyle(160*time.Millisecond, 110*time.Millisecond, 6, 0)).Children(func() {
										n.Row().Key("sc-q-row").Style(s.Width(s.Fill), s.Justify(s.End)).Children(func() {
											n.Column().Key("sc-q").Style(s.MaxWidth(560), s.Padding(6, 10), s.Radius(9), s.Background(colorUserBubble)).Children(func() {
												n.Text(e.Question).Style(s.FontSize(12), s.FixedLineHeight(17), s.TextColor(s.Palette.Text)).Selectable()
											})
										})
										if e.Pending {
											phase := st.pendingSince
											if phase.IsZero() {
												phase = c.Now()
											}
											font := n.Font{Family: curTheme.Font, Size: 12, Weight: 400}
											pendingRow := n.Row().Key("sc-pending:"+e.ID).Style(s.Height(20), s.Align(s.Baseline), s.Gap(4), fadeStyle(140*time.Millisecond))
											shimmerToolStatus(pendingRow, phase, curTheme.Text, 1)
											pendingRow.Children(func() {
												statusDot("正在基于只读快照回答…", font, curTheme.Success, true, phase).Style(s.Width(12))
												n.Text("正在基于只读快照回答…").Style(s.FontSize(12), s.FixedLineHeight(18), s.TextColor(s.Palette.TextMuted))
											})
										} else if e.Error != "" {
											n.Column().Key("sc-err").Style(s.Width(s.Fill), s.Padding(7, 9), s.Radius(7), s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Danger), fadeStyle(160*time.Millisecond)).Children(func() {
												n.Text(e.Error).Style(s.FontSize(12), s.TextColor(s.Palette.Danger))
											})
										} else {
											n.Column().Key("sc-a").Style(s.Width(s.Fill), s.Gap(7), fadeStyle(160*time.Millisecond)).Children(func() {
												v.reasoningMarkdown("sidechat:"+e.ID, domain.Item{}, e.Answer, 12, 18, false, false)
												n.Row().Key("sc-actions").Style(s.Width(s.Fill), s.Gap(6), s.Wrap(true)).Children(func() {
													bring := control(6).Style(s.Height(24), s.Padding(0, 8, 0, 8), s.Radius(6), s.Background(colorRaised), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Gap(5), s.Align(s.Center)).Label("带结论到主输入框")
													bring.Children(func() {
														n.Icon(historyReturnIcon).Style(s.Width(12), s.Height(12), s.TextColor(s.Palette.TextMuted))
														n.Text("带结论到主输入框").Style(s.FontSize(11), s.FontWeight(500), s.TextColor(s.Palette.Text), s.SingleLine(true))
													})
													bring.OnClick(func() {
														v.bringSideChatToComposer(e)
														v.Sync()
													})
													forkBtn := control(6).Style(s.Height(24), s.Padding(0, 8, 0, 8), s.Radius(6), s.Gap(5), s.Align(s.Center)).Label("转为独立会话")
													forkBtn.Children(func() {
														n.Icon(forkIcon).Style(s.Width(12), s.Height(12), s.TextColor(s.Palette.TextMuted))
														n.Text("转为独立会话").Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
													})
													forkBtn.OnClick(func() {
														v.forkFromSideChat(e)
														v.Sync()
													})
												})
											})
										}
									})
								}
							})
						})
					})

					n.Box().Style(s.Width(s.Fill), s.Height(1), s.NoShrink(true), s.Background(s.Palette.Border))

					// Compact horizontal input row
					n.Row().Key("sc-composer").Style(s.Width(s.Fill), s.Padding(7, 10), s.Gap(6), s.Background(colorRaised), s.Align(s.Center)).Children(func() {
						ed := n.TextInput(st.draftSig).Placeholder("继续旁聊追问（Enter 发送，Esc 收起）…")
						ed.Key("sc-input:"+sid).
							Style(s.Grow(1), s.MinWidth(0), s.Height(28), s.Padding(0, 9), s.Radius(7), s.Background(s.Palette.Background), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.FontSize(12)).
							Label("临时旁聊输入框")
						fieldFeedback(ed.Element)
						ed.OnChange(func() {
							st.Draft = st.draftSig.Peek()
						})
						if st.FocusInput {
							ed.AutoFocus()
							ed.Focus()
							st.FocusInput = false
						}
						n.Watch(sig.sideChatRev.Get, func(_, _ uint64) {
							if st.FocusInput && ed.Valid() {
								ed.Focus()
								st.FocusInput = false
							}
						})
						ed.OnTextKey(func(k n.TextKey) bool {
							if ed.Composing() {
								return false
							}
							if k.Key == n.KeyEscape && k.Mods == 0 {
								st.Collapsed = true
								v.bump(v.signals().sideChatRev)
								return true
							}
							if k.Key == n.KeyEnter && k.Mods == 0 {
								if strings.TrimSpace(st.Draft) != "" && !st.Busy {
									v.askSideChat(sid, st.Draft)
								}
								return true
							}
							return false
						})

						canSendFn := func() bool {
							sig.sideChatRev.Get()
							return !st.Busy && strings.TrimSpace(st.draftSig.Get()) != ""
						}
						sendBtn := controlFeedback(n.ButtonBase().Key("sc-send"), 14, true).
							Style(
								s.Width(toolbarActionSize),
								s.Height(toolbarActionSize),
								s.Radius(14),
								s.Background(func() s.Color {
									if canSendFn() {
										return s.Palette.Accent
									}
									return colorSubtle
								}),
								s.TextColor(s.Palette.AccentText),
								s.Align(s.Center),
								s.Justify(s.Center),
								n.Animate(&n.Transition{Animation: nonMotionAnimation(140 * time.Millisecond), Colors: true}),
							).Disabled(func() bool { return !canSendFn() }).Label("发送旁聊")
						sendBtn.Children(func() {
							n.Icon(arrow).Style(s.Width(toolbarIconSize), s.Height(toolbarIconSize))
						})
						sendBtn.OnClick(func() {
							v.askSideChat(sid, st.Draft)
						})
					})
				})
			})
		})
	})
}
