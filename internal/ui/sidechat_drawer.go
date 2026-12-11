package ui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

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
	Busy             bool
	FocusInput       bool
	SnapshotRevision int64
	Scroll           n.ScrollState
	lastScrollSig    int
	pendingSince     time.Time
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
		st = &sideChatDrawerState{SessionID: sessionID}
		v.sideChats[sessionID] = st
	}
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
	st.Busy = true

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
func (v *View) sideChatDocked(c *n.Context, t *n.Theme) {
	sid := v.Model.SessionID
	if sid == "" {
		return
	}
	st := v.sideChats[sid]
	open := st != nil && st.Open
	frame := n.Column(c.Key("sidechat-docked:" + sid)).FillWidth().MaxWidth(760).Clip().Label("临时旁聊")
	retained := n.Local(frame, "sidechat-state", func() *sideChatDrawerState { return nil })
	if open {
		*retained = st
	}
	display := *retained
	gapTarget := float32(0)
	if open {
		gapTarget = 8
	}
	gap := frame.AnimateTo("dock-gap", gapTarget, motionAnimation(c, 180*time.Millisecond))
	frame.Margin(0, 0, gap-8, 0)
	if display == nil {
		frame.Height(0).Hidden(true)
		return
	}
	animatedContentHeight(c, frame, open, 180*time.Millisecond, func() float32 {
		st := display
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
		headerMeta := ctxText
		if st.Collapsed {
			if answered > 0 {
				headerMeta = fmt.Sprintf("· %d 轮已答", answered)
			} else if st.Busy {
				headerMeta = "· 回答中…"
			} else {
				headerMeta = "· 点击展开"
			}
		}

		panel := n.Column(c.Key("sidechat-panel:"+sid)).
			FillWidth().
			Radius(12).Background(raised(t)).Border(1, t.Border).
			Shadow(0, 4, 18, 0, n.RGBA(0, 0, 0, .09)).Clip()
		panel.Children(func() {
			// 1. Stationary header with animated collapse chevron
			headerBg := t.Surface
			if st.Collapsed {
				headerBg = raised(t)
			}
			n.Row(c.Key("sc-head")).FillWidth().Height(36).Padding(0, 8, 0, 12).Gap(8).Background(headerBg).AlignItems(n.Center).Children(func() {
				titleBtn := control(c.Key("sc-head-toggle"), 6).Grow(1).MinWidth(0).Height(28).Padding(0, 4).Gap(7).Radius(6).AlignItems(n.Center).Label("切换临时旁聊展开状态")
				titleBtn.Children(func() {
					n.Icon(c, inlineTagSessionIcon).Size(13, 13).TextColor(t.TextMuted).Shrink(0)
					n.Text(c, "临时旁聊").FontSize(12).FontWeight(500).TextColor(t.Text).SingleLine()
					n.Text(c, headerMeta).FontSize(11).TextColor(t.TextMuted).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
				})
				if titleBtn.Clicked() {
					st.Collapsed = !st.Collapsed
					if !st.Collapsed {
						st.FocusInput = true
					}
				}
				foldLabel := "收起旁聊"
				targetAngle := float32(0)
				if st.Collapsed {
					foldLabel = "展开旁聊"
					targetAngle = 180
				}
				foldBtn := control(c.Key("sc-min"), 6).Size(24, 24).AlignItems(n.Center).Justify(n.Center).Label(foldLabel).Tooltip(foldLabel)
				angle := foldBtn.AnimateTo("sc-chev", targetAngle, motionAnimation(c, 160*time.Millisecond))
				foldBtn.Children(func() {
					n.Icon(c, latestIcon).Size(13, 13).Transform(n.Rotation(angle)).TextColor(t.TextMuted)
				})
				if foldBtn.Clicked() {
					st.Collapsed = !st.Collapsed
					if !st.Collapsed {
						st.FocusInput = true
					}
				}
				if iconButton(c.Key("sc-close"), closeIcon, "关闭并丢弃").Size(24, 24).Tooltip("关闭并丢弃").Clicked() {
					st.Open = false
					st.Collapsed = false
				}
			})

			// 2. Real-height animated expandable body + composer
			expandable := n.Column(c.Key("sc-expandable")).FillWidth().Clip()
			animatedContentHeight(c, expandable, !st.Collapsed, 180*time.Millisecond, func() float32 {
				n.Box(c).FillWidth().Height(1).Shrink(0).Background(t.Border)

				// Scrollable ephemeral Q&A body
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
				if scrollSig != st.lastScrollSig {
					st.lastScrollSig = scrollSig
					st.Scroll.ScrollTo(0, st.Scroll.MaxY+10000, motionAnimation(c, 200*time.Millisecond))
				}
				n.Scroll(c.Key("sc-scroll")).TrackScroll(&st.Scroll).FillWidth().MaxHeight(188).Background(t.Background).Children(func() {
					n.Column(c.Key("sc-body")).FillWidth().Padding(10, 12).Gap(9).Children(func() {
						if len(st.Entries) == 0 {
							n.Text(c, "基于当前会话只读快照快速追问。").FontSize(12).FixedLineHeight(18).TextColor(t.TextMuted)
						}
						for _, entry := range st.Entries {
							e := entry
							n.Column(c.Key("sc-e:" + e.ID)).FillWidth().Gap(7).Transition(liftFadeMotion(c, 160*time.Millisecond, 110*time.Millisecond, 6, 0)).Children(func() {
								n.Row(c.Key("sc-q-row")).FillWidth().Justify(n.End).Children(func() {
									n.Column(c.Key("sc-q")).MaxWidth(560).Padding(6, 10).Radius(9).Background(userBubble(t)).Children(func() {
										n.Text(c, e.Question).FontSize(12).FixedLineHeight(17).TextColor(t.Text).Selectable()
									})
								})
								if e.Pending {
									phase := st.pendingSince
									if phase.IsZero() {
										phase = c.Now()
									}
									font := n.Font{Family: t.Font, Size: 12, Weight: 400}
									pendingRow := n.Row(c.Key("sc-pending:" + e.ID)).Height(20).AlignItems(n.Baseline).Gap(4).Transition(fadeMotion(c, 140*time.Millisecond))
									shimmerToolStatus(c, pendingRow, phase, t.Text, 1)
									pendingRow.Children(func() {
										statusDot(c, "正在基于只读快照回答…", font, t.Success, true, phase).Width(12)
										n.Text(c, "正在基于只读快照回答…").FontSize(12).FixedLineHeight(18).TextColor(t.TextMuted)
									})
								} else if e.Error != "" {
									n.Column(c.Key("sc-err")).FillWidth().Padding(7, 9).Radius(7).Background(t.Surface).Border(1, t.Danger).Transition(fadeMotion(c, 160*time.Millisecond)).Children(func() {
										n.Text(c, e.Error).FontSize(12).TextColor(t.Danger)
									})
								} else {
									n.Column(c.Key("sc-a")).FillWidth().Gap(7).Transition(fadeMotion(c, 160*time.Millisecond)).Children(func() {
										v.reasoningMarkdown(c.Key("sc-md:"+e.ID), "sidechat:"+e.ID, domain.Item{}, e.Answer, 12, 18, false, false)
										n.Row(c.Key("sc-actions")).FillWidth().Gap(6).Wrap().Children(func() {
											bring := control(c.Key("sc-bring:"+e.ID), 6).Height(24).PaddingX(8).Radius(6).Background(raised(t)).Border(1, t.Border).Gap(5).AlignItems(n.Center).Label("带结论到主输入框")
											bring.Children(func() {
												n.Icon(c, historyReturnIcon).Size(12, 12).TextColor(t.TextMuted)
												n.Text(c, "带结论到主输入框").FontSize(11).FontWeight(500).TextColor(t.Text).SingleLine()
											})
											if bring.Clicked() {
												v.bringSideChatToComposer(e)
											}
											forkBtn := control(c.Key("sc-fork:"+e.ID), 6).Height(24).PaddingX(8).Radius(6).Gap(5).AlignItems(n.Center).Label("转为独立会话")
											forkBtn.Children(func() {
												n.Icon(c, forkIcon).Size(12, 12).TextColor(t.TextMuted)
												n.Text(c, "转为独立会话").FontSize(11).TextColor(t.TextMuted).SingleLine()
											})
											if forkBtn.Clicked() {
												v.forkFromSideChat(e)
											}
										})
									})
								}
							})
						}
					})
				})

				n.Box(c).FillWidth().Height(1).Shrink(0).Background(t.Border)

				// Compact horizontal input row
				n.Row(c.Key("sc-composer")).FillWidth().Padding(7, 10).Gap(6).Background(raised(t)).AlignItems(n.Center).Children(func() {
					ed := n.TextInput(c.Key("sc-input:"+sid), &st.Draft).
						Grow(1).MinWidth(0).Height(28).Padding(0, 9).Radius(7).
						Background(t.Background).Border(1, t.Border).FontSize(12).
						Placeholder("继续旁聊追问（Enter 发送，Esc 收起）…").Label("临时旁聊输入框")
					fieldFeedback(c, ed)
					if st.FocusInput {
						ed.Focus()
						st.FocusInput = false
					}
					composing := ed.Composing()
					ed.OnTextKey(func(k n.TextKey) bool {
						if composing {
							return false
						}
						if k.Key == n.KeyEscape && k.Mods == 0 {
							st.Collapsed = true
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

					canSend := !st.Busy && strings.TrimSpace(st.Draft) != ""
					sendBg := t.Accent
					if !canSend {
						sendBg = subtle(t)
					}
					sendBtn := controlFeedback(c.Key("sc-send"), n.ButtonBase(c.Key("sc-send")), 13, true).
						Size(26, 26).Radius(13).TextColor(t.AccentText).
						AlignItems(n.Center).Justify(n.Center).Disabled(!canSend).Label("发送旁聊")
					sendBtn.Background(sendBtn.AnimateColor("sc-send-fill", sendBg, nonMotionAnimation(c, 140*time.Millisecond))).Children(func() {
						n.Icon(c, arrow).Size(13, 13)
					})
					if sendBtn.Clicked() {
						v.askSideChat(sid, st.Draft)
					}
				})
				return 0
			})
		})
		return 0
	})
}
