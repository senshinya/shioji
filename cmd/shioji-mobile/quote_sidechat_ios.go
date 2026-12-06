package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/mobileclient"
	"shioji/internal/protocol"
)

type mobileSideChatState struct {
	open          bool
	collapsed     bool
	draft         string
	busy          bool
	err           string
	messages      []protocol.SideChatMessage
	scroll        ui.ScrollState
	lastScrollSig int
}

func (a *mobileApp) sideChatFor(sid string) *mobileSideChatState {
	root := a.splitRoot()
	if root.sideChats == nil {
		root.sideChats = map[string]*mobileSideChatState{}
	}
	st := root.sideChats[sid]
	if st == nil {
		st = &mobileSideChatState{}
		root.sideChats[sid] = st
	}
	return st
}

func (a *mobileApp) openSideChat(sid, initialQuestion string) {
	if sid == "" {
		return
	}
	st := a.sideChatFor(sid)
	st.open = true
	st.collapsed = false
	if q := strings.TrimSpace(initialQuestion); q != "" {
		st.draft = q
		a.sendSideChat(sid)
		return
	}
	a.refresh()
}

func (a *mobileApp) sendSideChat(sid string) {
	st := a.sideChatFor(sid)
	q := strings.TrimSpace(st.draft)
	if q == "" || st.busy {
		return
	}
	history := slices.Clone(st.messages)
	st.messages = append(st.messages, protocol.SideChatMessage{Role: "user", Text: q})
	st.draft = ""
	st.err = ""
	if a.preview {
		st.messages = append(st.messages, protocol.SideChatMessage{
			Role: "assistant",
			Text: "当前预览已基于最近一轮上下文生成只读旁聊结论，主会话执行与状态保持独立。",
		})
		a.refresh()
		return
	}
	if a.controller == nil || !a.model.Connected {
		st.err = "连接执行设备后再试"
		a.refresh()
		return
	}
	st.busy = true
	a.refresh()
	model := a.model
	req := protocol.SideChatAskRequest{
		SessionID: sid,
		Question:  q,
		History:   history,
	}
	if !a.controller.Do(app.Job{
		Method:          "session.side-chat",
		Input:           req,
		ConnectionEpoch: a.model.ConnectionEpoch,
		Apply: func(_ *app.Model, data json.RawMessage, err error) {
			st.busy = false
			if a.closed || a.model != model {
				return
			}
			if err != nil {
				st.err = err.Error()
				a.refresh()
				return
			}
			var res protocol.SideChatAskResult
			if decErr := json.Unmarshal(data, &res); decErr != nil {
				st.err = decErr.Error()
				a.refresh()
				return
			}
			if answer := strings.TrimSpace(res.Answer); answer != "" {
				st.messages = append(st.messages, protocol.SideChatMessage{Role: "assistant", Text: answer})
			}
			a.refresh()
		},
	}) {
		st.busy = false
		st.err = "请求繁忙，请稍后重试"
		a.refresh()
	}
}

// mobileSideChatPanel renders the docked collapsible `/btw` side-chat panel
// directly above the message composer, aligned with Shioji iOS's clean floating
// monochrome chrome: pure white surface in light mode without nested gray fills,
// compact 34pt header, native Markdown replies, and a slim 38pt integrated input.
func (a *mobileApp) mobileSideChatPanel(c *ui.Context, sid string) {
	if sid == "" {
		return
	}
	root := a.splitRoot()
	st := root.sideChats[sid]
	present := st != nil && st.open
	shell := ui.Column(c.Key("mobile-side-chat-presence:" + sid)).FillWidth().Clip().Shrink(0)
	retained := ui.Local(shell, "state", func() *mobileSideChatState { return nil })
	if present {
		*retained = st
	}
	mobilePanelPresence(c, shell, present, mobileReplyFade, func(c *ui.Context) {
		st := *retained
		if st == nil {
			return
		}
		p := palette(c)
		dark := c.Theme().Dark
		surfaceBg := p.canvas
		bubbleBg := p.panel
		borderCol := p.line
		if dark {
			surfaceBg = p.panel
			bubbleBg = p.inset
			borderCol = p.floatingEdge
		}

		compactIconBtn := func(key, title string, sym *ui.SVG, symSize float32, onClick func()) {
			btn := ui.ButtonBase(c.Key(key)).Size(28, 28).Radius(14).
				AlignItems(ui.Center).Justify(ui.Center).
				Role(ui.RoleButton).Label(title).OnClick(func() {
				mygo.Haptics.Light()
				onClick()
			})
			applyButtonPress(btn)
			btn.Children(func() {
				ui.Icon(c, sym).Size(symSize, symSize).TextColor(p.secondary).PassThrough()
			})
		}

		panel := ui.Column(c.Key("mobile-side-chat:"+sid)).FillWidth().Radius(18).
			Background(surfaceBg).Border(1, borderCol).
			Shadow(0, 2, 10, 0, p.floatingShadow).Clip().Shrink(0)
		panel.Children(func() {
			// Compact 34pt header
			ui.Row(c.Key("sc-head")).FillWidth().Height(34).Padding(0, 6, 0, 12).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, sideChatSymbol).Size(13, 13).TextColor(p.secondary).PassThrough()
				oneLine(c, "旁聊", 13, p.ink).FontWeight(600)
				oneLine(c, "/btw", 11, p.secondary).Font("monospace")
				if st.collapsed && len(st.messages) > 0 {
					rounds := (len(st.messages) + 1) / 2
					oneLine(c, fmt.Sprintf("· %d 轮", rounds), 11.5, p.secondary)
				}
				ui.Spacer(c).Grow(1)
				if !st.collapsed && len(st.messages) > 0 && !st.busy {
					clearBtn := ui.ButtonBase(c.Key("sc-clear")).Height(26).PaddingX(6).Radius(8).
						AlignItems(ui.Center).Justify(ui.Center).Role(ui.RoleButton).Label("清空旁聊").OnClick(func() {
						mygo.Haptics.Light()
						st.messages = nil
						st.err = ""
						a.refresh()
					})
					applyButtonPress(clearBtn)
					clearBtn.Children(func() {
						oneLine(c, "清空", 12, p.secondary).PassThrough()
					})
				}
				foldLabel := "收起旁聊"
				targetAngle := float32(0)
				if st.collapsed {
					foldLabel = "展开旁聊"
					targetAngle = 180
				}
				foldBtn := ui.ButtonBase(c.Key("sc-fold")).Size(28, 28).Radius(14).
					AlignItems(ui.Center).Justify(ui.Center).
					Role(ui.RoleButton).Label(foldLabel).OnClick(func() {
					mygo.Haptics.Light()
					st.collapsed = !st.collapsed
					a.refresh()
				})
				angle := foldBtn.AnimateTo("sc-chev", targetAngle, ui.Animation{Duration: mobileToolDisclosureDuration, Ease: ui.EaseOut})
				applyButtonPress(foldBtn)
				foldBtn.Children(func() {
					ui.Icon(c, downSymbol).Size(13, 13).TextColor(p.secondary).Transform(ui.Rotation(angle)).PassThrough()
				})
				compactIconBtn("sc-close", "关闭旁聊", closeSymbol, 12, func() {
					st.open = false
					a.refresh()
				})
			})
			mobileDisclosureBody(c.Key("sc-body-disclosure:"+sid), !st.collapsed, func(c *ui.Context) {
				ui.Column(c.Key("sc-body-inner")).FillWidth().Children(func() {
					ui.Row(c).FillWidth().Height(1).Background(p.line).Shrink(0)
					// Scrollable Q&A body with native Markdown rendering
					mdOpts := &markdown.Options{
						WrapCode: true,
						Theme: &markdown.Theme{
							FontSize:     13.5 * c.Preferences().TextScale,
							CodeFont:     a.codeFont(),
							BlockSpacing: 0.35,
							ItemSpacing:  0.15,
						},
					}
					scrollSig := len(st.messages) * 2
					if st.busy {
						scrollSig++
					}
					if scrollSig > st.lastScrollSig {
						st.lastScrollSig = scrollSig
						if c.Preferences().ReduceMotion {
							st.scroll.ScrollTo(0, 1e9, ui.Animation{})
						} else {
							st.scroll.ScrollTo(0, 1e9, ui.Animation{Duration: 220 * time.Millisecond, Ease: ui.EaseOut})
						}
					} else if scrollSig < st.lastScrollSig {
						st.lastScrollSig = scrollSig
					}
					ui.Scroll(c.Key("sc-scroll")).TrackScroll(&st.scroll).FillWidth().MaxHeight(256).Padding(8, 12, 8, 12).Children(func() {
						ui.Column(c.Key("sc-msgs")).FillWidth().Gap(8).Children(func() {
							if len(st.messages) == 0 && !st.busy {
								oneLine(c, "输入临时问题，随时提问", captionTextSize, p.secondary)
							}
							for i, msg := range st.messages {
								rowKey := fmt.Sprintf("sc-msg-%d", i)
								if msg.Role == "user" {
									ui.Row(c.Key(rowKey)).FillWidth().Justify(ui.End).Transition(mobileLiftFade(c, mobileReplyFade, 6)).Children(func() {
										b := ui.Column(c.Key(rowKey+":b")).MaxWidthPercent(86).Padding(6, 10).Radius(14).Background(bubbleBg)
										if !dark {
											b.Border(0.5, p.line)
										}
										b.Children(func() {
											label(c, msg.Text, 13, p.ink)
										})
									})
								} else {
									ui.Column(c.Key(rowKey)).FillWidth().Padding(1, 0).Transition(mobileLiftFade(c, mobileReplyFade, 5)).Children(func() {
										markdown.View(c.Key(rowKey+":md"), msg.Text, mdOpts).FillWidth().Selectable()
									})
								}
							}
							if st.busy {
								ui.Row(c.Key("sc-busy")).Gap(6).AlignItems(ui.Center).Transition(mobileLiftFade(c, 160*time.Millisecond, 4)).Children(func() {
									ui.Spinner(c).Size(12, 12).TextColor(p.secondary).PassThrough()
									oneLine(c, "思考中…", captionTextSize, p.secondary)
								})
							}
							if st.err != "" {
								label(c, st.err, captionTextSize, p.warning).Transition(mobileLiftFade(c, 160*time.Millisecond, 4))
							}
						})
					})
					ui.Row(c).FillWidth().Height(1).Background(p.line).Shrink(0)
					// Slim 38pt integrated input footer (transparent input, no nested gray fill)
					ui.Row(c.Key("sc-input-row")).FillWidth().Height(38).Padding(0, 6, 0, 12).Gap(8).AlignItems(ui.Center).Children(func() {
						in := ui.TextInputBase(c.Key("sc-input"), &st.draft).Placeholder("输入旁聊问题…").
							FontSize(13.5*c.Preferences().TextScale).
							TextColor(p.ink).PlaceholderColor(p.secondary).
							Height(28).Padding(0, 0).Grow(1).MinWidth(0).Disabled(st.busy).Label("旁聊问题")
						if in.Submitted() {
							a.sendSideChat(sid)
						}
						canSend := !st.busy && strings.TrimSpace(st.draft) != ""
						btnBg := p.ink
						btnFg := p.canvas
						if !canSend {
							btnBg = p.selected
							btnFg = p.secondary
						}
						sendBtn := ui.ButtonBase(c.Key("sc-send")).Size(28, 28).Radius(14).
							Disabled(!canSend).AlignItems(ui.Center).Justify(ui.Center).
							Role(ui.RoleButton).Label("发送旁聊").OnClick(func() {
							if canSend {
								mygo.Haptics.Light()
								a.sendSideChat(sid)
							}
						})
						sendBtn.Background(sendBtn.AnimateColor("sc-send-bg", btnBg, mobileNonMotion(140*time.Millisecond)))
						fg := sendBtn.AnimateColor("sc-send-fg", btnFg, mobileNonMotion(140*time.Millisecond))
						applyButtonPress(sendBtn)
						sendBtn.Children(func() {
							ui.Icon(c, sendSymbol).Size(13, 13).TextColor(fg).PassThrough()
						})
					})
				})
			})
		})
	})
}

func isMobileSelectionQuote(a domain.Attachment) bool {
	return mobileclient.IsSelectionQuote(a)
}

func (a *mobileApp) stageReplyQuote(parent *mygo.Window, sid, itemID, excerpt string) {
	if strings.TrimSpace(excerpt) == "" || itemID == "" {
		return
	}
	name := []rune(strings.Join(strings.Fields(excerpt), " "))
	if len(name) > 28 {
		name = append(name[:28], '…')
	}
	label := strings.TrimSpace(strings.NewReplacer("/", " ", "\\", " ").Replace(string(name)))
	if label == "" {
		label = "回复引用"
	}
	a.stageDraftExcerpt(parent, sid, label, "item:"+itemID, excerpt)
}

func (a *mobileApp) locateDraftQuote(parent *mygo.Window, sessionID, sourcePath string) {
	source := a.sessionByID(sessionID)
	if !a.visibleLinkSource(parent, source) {
		return
	}
	if file, ok := strings.CutPrefix(sourcePath, "item:file:"); ok {
		a.openLinkedFile(parent, source, "", &mobileLinkedPreview{target: file})
		return
	}
	item, ok := strings.CutPrefix(sourcePath, "item:")
	if !ok || item == "" {
		return
	}
	cached := slices.ContainsFunc(a.model.Details[sessionID].Items, func(row domain.Item) bool { return row.ID == item })
	if !cached && !a.model.Connected {
		return
	}
	jump := transcriptJump{session: sessionID, thread: source.ThreadID, item: item, center: true, ready: cached}
	a.openConversationFrom(parent, sessionID, jump)
}

func (a *mobileApp) draftQuoteLabel(c *ui.Context, parent *mygo.Window, editor *mobileDraftEditor, entry app.DraftAttachment) {
	status := ""
	if legacyMobileQuote(entry.Attachment) {
		status = "需重新引用"
	} else if !entry.Ready {
		status = "等待上传"
		if a.draftAttachmentUploads[draftUploadKey(editor.target, entry.Attachment.ID)] != nil {
			status = "上传中"
		} else if entry.Error != "" {
			status = "上传失败"
		}
	}
	button := ui.ButtonBase(c).Grow(1).MinWidth(0).MinHeight(28).KeepFocus().
		Label("定位引用原文").OnClick(func() {
		a.locateDraftQuote(parent, editor.target.session, entry.Attachment.SourcePath)
	})
	button.Children(func() {
		oneLine(c, entry.Attachment.Name, 12.5, palette(c).ink).Grow(1).MinWidth(0).Ellipsis("…")
		if status != "" {
			oneLine(c, status, captionTextSize, palette(c).secondary)
		}
	})
	if canRetryDraftAttachment(entry, editor.target) && a.model.Connected && a.draftAttachmentUploads[draftUploadKey(editor.target, entry.Attachment.ID)] == nil {
		action(c.Key("retry"), "重试", func() { a.uploadDraftAttachment(editor.target, entry.Attachment) }).KeepFocus()
	}
}

// mobileQuoteTray renders staged reply/selection quotes right above the
// composer. Single quote displays inline with a left accent bar; multiple
// quotes collapse into a compact multi-quote tray with expand/collapse/clear.
func (a *mobileApp) mobileQuoteTray(c *ui.Context, parent *mygo.Window, editor *mobileDraftEditor) {
	m, target := a.model, editor.target
	var quotes []app.DraftAttachment
	for _, entry := range editor.VisibleAttachments(m, target.key) {
		if isMobileSelectionQuote(entry.Attachment) {
			quotes = append(quotes, entry)
		}
	}
	present := len(quotes) > 0
	shell := ui.Column(c.Key("mobile-quote-tray-presence:" + target.key)).FillWidth().Clip().Shrink(0)
	retained := ui.Local(shell, "quotes", func() []app.DraftAttachment { return nil })
	if present {
		*retained = quotes
	}
	mobilePanelPresence(c, shell, present, mobileReplyFade, func(c *ui.Context) {
		quotes := *retained
		if len(quotes) == 0 {
			return
		}
		root := a.splitRoot()
		if root.quoteTrayExpanded == nil {
			root.quoteTrayExpanded = map[string]bool{}
		}
		expanded := root.quoteTrayExpanded[target.key]
		p := palette(c)
		accent := p.ink.Alpha(0.32)

		ui.Column(c.Key("mobile-quote-tray:"+target.key)).FillWidth().Radius(12).
			Background(p.panel).Border(1, p.line).Padding(8, 10).Gap(6).Shrink(0).Children(func() {
			if len(quotes) == 1 {
				q := quotes[0]
				ui.Row(c.Key("quote-single")).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Column(c).Width(2.5).Height(26).Radius(2).Background(accent).Shrink(0)
					ui.Column(c.Key("quote-single-text")).Grow(1).MinWidth(0).Gap(1).Children(func() {
						oneLine(c, "引用回复片段", 11, p.secondary)
						a.draftQuoteLabel(c.Key("quote-single-link"), parent, editor, q)
					})
					iconButton(c.Key("quote-single-remove"), "移除引用", closeSymbol, 12, func() {
						a.removeDraftAttachment(parent, editor, q)
					}).MinWidth(30).MinHeight(30).KeepFocus()
				})
				return
			}
			// Multi-quote tray header
			ui.Row(c.Key("quote-multi-head")).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, quoteSymbol).Size(13, 13).TextColor(p.secondary).PassThrough()
				oneLine(c, fmt.Sprintf("已引用 %d 段内容", len(quotes)), 12.5, p.ink).FontWeight(500)
				ui.Spacer(c).Grow(1)
				toggleLabel := "展开"
				if expanded {
					toggleLabel = "收起"
				}
				action(c.Key("quote-toggle"), toggleLabel, func() {
					root.quoteTrayExpanded[target.key] = !expanded
					a.refresh()
				}).PaddingX(6).MinHeight(28).KeepFocus()
				action(c.Key("quote-clear"), "清空", func() {
					for _, q := range quotes {
						a.removeDraftAttachment(parent, editor, q)
					}
				}).PaddingX(6).MinHeight(28).KeepFocus()
			})
			mobileDisclosureBody(c.Key("quote-collapsed-disclosure:"+target.key), !expanded, func(c *ui.Context) {
				latest := quotes[len(quotes)-1]
				ui.Row(c.Key("quote-collapsed-preview")).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Column(c).Width(2.5).Height(18).Radius(2).Background(accent).Shrink(0)
					oneLine(c, latest.Attachment.Name, 12.5, p.secondary).Grow(1).MinWidth(0).Ellipsis("…")
				})
			})
			mobileDisclosureBody(c.Key("quote-multi-disclosure:"+target.key), expanded, func(c *ui.Context) {
				ui.Column(c.Key("quote-multi-list")).FillWidth().Gap(6).Children(func() {
					for idx, q := range quotes {
						rowKey := fmt.Sprintf("quote-item-%d", idx)
						ui.Row(c.Key(rowKey)).FillWidth().Gap(8).Padding(5, 8).Radius(8).Background(p.inset).
							AlignItems(ui.Center).Transition(mobilePanelTransition).Children(func() {
							ui.Column(c).Width(2.5).Height(18).Radius(2).Background(accent).Shrink(0)
							a.draftQuoteLabel(c.Key(rowKey+":link"), parent, editor, q)
							iconButton(c.Key(rowKey+":rm"), "移除引用", closeSymbol, 11, func() {
								a.removeDraftAttachment(parent, editor, q)
							}).MinWidth(28).MinHeight(28).KeepFocus()
						})
					}
				})
			})
		})
	})
}

// matchingDeviceSessions returns non-archived sessions on the same device
// matching needle (excluding the active session) for `@` cross-session mentions.
func (a *mobileApp) matchingDeviceSessions(excludeSessionID, needle string) []mobileReferenceChoice {
	needle = strings.ToLower(strings.TrimSpace(needle))
	var out []mobileReferenceChoice
	for _, s := range a.model.Snapshot.Sessions {
		if s.ID == "" || s.ID == excludeSessionID || s.Archived {
			continue
		}
		ws := a.workspace(s.WorkspaceID)
		if ws.Archived {
			continue
		}
		title := strings.TrimSpace(s.Title)
		if title == "" {
			title = "未命名会话"
		}
		if needle != "" && !strings.Contains(strings.ToLower(title+" "+ws.Name), needle) {
			continue
		}
		out = append(out, mobileReferenceChoice{
			session:       s,
			workspaceName: ws.Name,
		})
		if len(out) >= 8 {
			break
		}
	}
	return out
}

// makeSessionReferenceAttachment builds a local preview/fallback attachment for
// a same-device session mention when preview mode is active.
func makeSessionReferenceAttachment(s domain.Session, workspaceName string) domain.Attachment {
	title := strings.TrimSpace(s.Title)
	if title == "" {
		title = "未命名会话"
	}
	payload := fmt.Sprintf("Session: %s (%s)", title, workspaceName)
	sum := sha256.Sum256([]byte(payload))
	return domain.Attachment{
		ID:         "session-ref-" + s.ID,
		Kind:       domain.SessionReferenceResource,
		SourcePath: "session:" + s.ID,
		Name:       title,
		MIME:       "text/plain",
		Size:       int64(len(payload)),
		SHA256:     hex.EncodeToString(sum[:]),
	}
}
