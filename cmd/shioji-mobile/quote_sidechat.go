//go:build ios || android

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
	"github.com/egoist/mygo/style"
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
	draftSig      *ui.Signal[string]
	busy          bool
	err           string
	messages      []protocol.SideChatMessage
	scroll        *ui.ScrollState
	lastScrollSig int
}

func (st *mobileSideChatState) scrollState() *ui.ScrollState {
	if st.scroll == nil {
		st.scroll = ui.NewScrollState()
	}
	return st.scroll
}

func (st *mobileSideChatState) draftSignal() *ui.Signal[string] {
	if st.draftSig == nil {
		st.draftSig = ui.NewSignal(st.draft)
	}
	return st.draftSig
}

func (st *mobileSideChatState) setDraft(text string) {
	st.draft = text
	if st.draftSig != nil {
		st.draftSig.Set(text)
	}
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
		st.setDraft(q)
		a.sendSideChat(sid)
		return
	}
	a.bump(a.signals().overlayRev)
}

func (a *mobileApp) sendSideChat(sid string) {
	st := a.sideChatFor(sid)
	q := strings.TrimSpace(st.draft)
	if q == "" || st.busy {
		return
	}
	defer a.bump(a.signals().overlayRev)
	history := slices.Clone(st.messages)
	st.messages = append(st.messages, protocol.SideChatMessage{Role: "user", Text: q})
	st.setDraft("")
	st.err = ""
	if a.preview {
		st.messages = append(st.messages, protocol.SideChatMessage{
			Role: "assistant",
			Text: "当前预览已基于最近一轮上下文生成只读旁聊结论，主会话执行与状态保持独立。",
		})
		return
	}
	if a.controller == nil || !a.model.Connected {
		st.err = "连接执行设备后再试"
		return
	}
	st.busy = true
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
			defer a.bump(a.signals().overlayRev)
			if err != nil {
				st.err = err.Error()
				return
			}
			var res protocol.SideChatAskResult
			if decErr := json.Unmarshal(data, &res); decErr != nil {
				st.err = decErr.Error()
				return
			}
			if answer := strings.TrimSpace(res.Answer); answer != "" {
				st.messages = append(st.messages, protocol.SideChatMessage{Role: "assistant", Text: answer})
			}
		},
	}) {
		st.busy = false
		st.err = "请求繁忙，请稍后重试"
	}
}

// mobileSideChatPanel renders the docked collapsible `/btw` side-chat panel
// directly above the message composer, aligned with Shioji iOS's clean floating
// monochrome chrome: pure white surface in light mode without nested gray fills,
// compact 34pt header, native Markdown replies, and a slim 38pt integrated input.
func (a *mobileApp) mobileSideChatPanel(sid string) {
	if sid == "" {
		return
	}
	root := a.splitRoot()
	var retained *mobileSideChatState
	visibleFn := func() bool {
		_ = a.signals().overlayRev.Get()
		st := root.sideChats[sid]
		if st != nil && st.open {
			retained = st
			return true
		}
		return false
	}
	shell := ui.Column().Key("mobile-side-chat-presence:"+sid).Style(style.Width(style.Fill), style.Overflow(style.Clip), style.NoShrink(true))
	mobileDockPanelPresence(shell, visibleFn, mobileReplyFade, func() {
		c := ui.Current()
		surfaceBg := style.LightDark(lightColors.canvas, darkColors.panel)
		bubbleBg := style.LightDark(lightColors.panel, darkColors.inset)
		borderCol := style.LightDark(lightColors.line, darkColors.floatingEdge)

		compactIconBtn := func(key, title string, sym *ui.SVG, symSize float32, onClick func()) {
			btn := ui.ButtonBase().Key(key).Style(style.Width(28), style.Height(28), style.Radius(14), style.Align(style.Center), style.Justify(style.Center)).
				Role(ui.RoleButton).Label(title).OnClick(func() {
				mygo.Haptics.Light()
				onClick()
			})
			applyButtonPress(btn)
			btn.Children(func() {
				ui.Icon(sym).Style(style.Width(symSize), style.Height(symSize), style.TextColor(mobilePalette.secondary)).PassThrough(true)
			})
		}

		panel := ui.Column().Key("mobile-side-chat:"+sid).Style(
			style.Width(style.Fill),
			style.Radius(18),
			style.Background(surfaceBg),
			style.BorderWidth(1),
			style.BorderColor(borderCol),
			style.Shadow(func() style.BoxShadow {
				return style.BoxShadow{X: 0, Y: 2, Blur: 10, Spread: 0, Color: palette().floatingShadow}
			}),
			style.Overflow(style.Clip),
			style.NoShrink(true),
		)
		panel.Children(func() {
			initialAngle := float32(0)
			if retained != nil && retained.collapsed {
				initialAngle = 180
			}
			chevAnim := ui.NewAnimated(initialAngle, ui.Animation{Duration: mobileToolDisclosureDuration, Ease: ui.EaseOut})
			ui.Watch(func() bool {
				a.signals().overlayRev.Get()
				return retained != nil && retained.collapsed
			}, func(collapsed, _ bool) {
				target := float32(0)
				if collapsed {
					target = 180
				}
				if ui.Untrack(c.Preferences).ReduceMotion {
					chevAnim.Jump(target)
				} else {
					chevAnim.Animate(target, ui.Animation{Duration: mobileToolDisclosureDuration, Ease: ui.EaseOut})
				}
			})

			// Compact 34pt header
			ui.Row().Key("sc-head").Style(style.Width(style.Fill), style.Height(34), style.Padding(0, 6, 0, 12), style.Gap(6), style.Align(style.Center)).Children(func() {
				ui.Icon(sideChatSymbol).Style(style.Width(13), style.Height(13), style.TextColor(mobilePalette.secondary)).PassThrough(true)
				oneLine("旁聊", 13, mobilePalette.ink).Style(style.FontWeight(600))
				oneLine("/btw", 11, mobilePalette.secondary).Style(style.Font("monospace"))
				ui.Show(func() bool {
					_ = a.signals().overlayRev.Get()
					return retained != nil && retained.collapsed && len(retained.messages) > 0
				}, func() {
					oneLineDyn(func() string {
						_ = a.signals().overlayRev.Get()
						if retained == nil {
							return ""
						}
						rounds := (len(retained.messages) + 1) / 2
						return fmt.Sprintf("· %d 轮", rounds)
					}, 11.5, mobilePalette.secondary)
				})
				ui.Spacer().Style(style.Grow(1))
				ui.Show(func() bool {
					_ = a.signals().overlayRev.Get()
					return retained != nil && !retained.collapsed && len(retained.messages) > 0 && !retained.busy
				}, func() {
					clearBtn := ui.ButtonBase().Key("sc-clear").Style(style.Height(26), style.Padding(0, 6, 0, 6), style.Radius(8), style.Align(style.Center), style.Justify(style.Center)).Role(ui.RoleButton).Label("清空旁聊").OnClick(func() {
						if retained == nil {
							return
						}
						mygo.Haptics.Light()
						retained.messages = nil
						retained.err = ""
						a.bump(a.signals().overlayRev)
					})
					applyButtonPress(clearBtn)
					clearBtn.Children(func() {
						oneLine("清空", 12, mobilePalette.secondary).PassThrough(true)
					})
				})
				foldBtn := ui.ButtonBase().Key("sc-fold").Style(style.Width(28), style.Height(28), style.Radius(14), style.Align(style.Center), style.Justify(style.Center)).
					Role(ui.RoleButton).Label(func() string {
					_ = a.signals().overlayRev.Get()
					if retained != nil && retained.collapsed {
						return "展开旁聊"
					}
					return "收起旁聊"
				}).OnClick(func() {
					if retained == nil {
						return
					}
					mygo.Haptics.Light()
					retained.collapsed = !retained.collapsed
					a.bump(a.signals().overlayRev)
				})
				applyButtonPress(foldBtn)
				foldBtn.Children(func() {
					ui.Icon(downSymbol).Style(style.Width(13), style.Height(13), style.TextColor(mobilePalette.secondary), style.Rotate(chevAnim.Get)).PassThrough(true)
				})
				compactIconBtn("sc-close", "关闭旁聊", closeSymbol, 12, func() {
					if retained == nil {
						return
					}
					retained.open = false
					a.bump(a.signals().overlayRev)
				})
			})
			mobileDisclosureBody(func() bool {
				_ = a.signals().overlayRev.Get()
				return retained != nil && !retained.collapsed
			}, func() {
				ui.Column().Key("sc-body-inner").Style(style.Width(style.Fill)).Children(func() {
					ui.Row().Style(style.Width(style.Fill), style.Height(1), style.Background(mobilePalette.line), style.NoShrink(true))
					ui.DynamicOn(func() *mobileSideChatState {
						_ = a.signals().overlayRev.Get()
						return retained
					}, func(st *mobileSideChatState) {
						if st == nil {
							return
						}
						scroll := st.scrollState()
						ui.Watch(func() int {
							_ = a.signals().overlayRev.Get()
							scrollSig := len(st.messages) * 2
							if st.busy {
								scrollSig++
							}
							return scrollSig
						}, func(scrollSig, _ int) {
							if scrollSig > st.lastScrollSig {
								st.lastScrollSig = scrollSig
								if ui.Untrack(c.Preferences).ReduceMotion {
									scroll.ScrollTo(0, 1e9, ui.Animation{})
								} else {
									scroll.ScrollTo(0, 1e9, ui.Animation{Duration: 220 * time.Millisecond, Ease: ui.EaseOut})
								}
							} else if scrollSig < st.lastScrollSig {
								st.lastScrollSig = scrollSig
							}
						})
						ui.ScrollView().Key("sc-scroll").TrackScroll(scroll).Style(style.Width(style.Fill), style.MaxHeight(256), style.Padding(8, 12, 8, 12)).Children(func() {
							ui.Column().Key("sc-msgs").Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
								ui.Dynamic(func() {
									_ = a.signals().appearanceSig.Get()
									dark := c.Theme().Dark
									mdOpts := &markdown.Options{
										WrapCode: true,
										Theme: mobileMarkdownTheme(markdown.Theme{
											FontSize:     13.5 * c.Preferences().TextScale,
											CodeFont:     a.codeFont(),
											BlockSpacing: 0.35,
											ItemSpacing:  0.15,
										}),
									}
									ui.Show(func() bool {
										a.signals().overlayRev.Get()
										return len(st.messages) == 0 && !st.busy
									}, func() {
										oneLine("输入临时问题，随时提问", captionTextSize, mobilePalette.secondary)
									})
									// Side chat is append-only until cleared. A new reply must not
									// restart the entrance animation of earlier Markdown rows.
									count := ui.NewMemo(func() int { a.signals().overlayRev.Get(); return len(st.messages) })
									ui.For(func() []int {
										indices := make([]int, count.Get())
										for i := range indices {
											indices[i] = i
										}
										return indices
									}, func(i int) int { return i }, func(i int) {
										msg := st.messages[i]
										rowKey := fmt.Sprintf("sc-msg-%d", i)
										if msg.Role == "user" {
											ui.Row().Key(rowKey).Style(style.Width(style.Fill), style.Justify(style.End), mobileLiftFadeStyle(mobileReplyFade, 6)).Children(func() {
												b := ui.Column().Key(rowKey+":b").Style(style.MaxWidth(style.Percent(86)), style.Padding(6, 10), style.Radius(14), style.Background(bubbleBg))
												if !dark {
													b.Style(style.BorderWidth(0.5), style.BorderColor(mobilePalette.line))
												}
												b.Children(func() {
													label(msg.Text, 13, mobilePalette.ink)
												})
											})
										} else {
											ui.Column().Key(rowKey).Style(style.Width(style.Fill), style.Padding(1, 0), mobileLiftFadeStyle(mobileReplyFade, 5)).Children(func() {
												segOpts := cloneMobileMarkdownOptions(mdOpts)
												markdown.View(msg.Text, &segOpts).Key(rowKey + ":md").Style(style.Width(style.Fill)).Selectable()
											})
										}
									})
									ui.Show(func() bool { a.signals().overlayRev.Get(); return st.busy }, func() {
										ui.Row().Key("sc-busy").Style(style.Gap(6), style.Align(style.Center), mobileLiftFadeStyle(160*time.Millisecond, 4)).Children(func() {
											ui.Spinner().Style(style.Width(12), style.Height(12), style.TextColor(mobilePalette.secondary)).PassThrough(true)
											oneLine("思考中…", captionTextSize, mobilePalette.secondary)
										})
									})
									ui.DynamicOn(func() string { a.signals().overlayRev.Get(); return st.err }, func(reason string) {
										if reason != "" {
											label(reason, captionTextSize, mobilePalette.warning).Style(mobileLiftFadeStyle(160*time.Millisecond, 4))
										}
									})
								})
							})
						})
					})
					ui.Row().Style(style.Width(style.Fill), style.Height(1), style.Background(mobilePalette.line), style.NoShrink(true))
					// Slim 38pt integrated input footer (transparent input, no nested gray fill)
					ui.DynamicOn(func() *mobileSideChatState {
						_ = a.signals().overlayRev.Get()
						return retained
					}, func(st *mobileSideChatState) {
						if st == nil {
							return
						}
						draftSig := st.draftSignal()
						ui.Row().Key("sc-input-row").Style(style.Width(style.Fill), style.Height(38), style.Padding(0, 6, 0, 12), style.Gap(8), style.Align(style.Center)).Children(func() {
							in := ui.TextInputBase(draftSig).Placeholder("输入旁聊问题…").
								OnChange(func() { st.draft = draftSig.Peek() }).
								OnSubmit(func() {
									a.sendSideChat(sid)
								})
							in.Key("sc-input").
								Style(
									style.FontSize(mobileScaledSize(13.5)),
									style.TextColor(mobilePalette.ink),
									style.PlaceholderColor(mobilePalette.secondary),
									style.Height(28),
									style.Padding(0, 0),
									style.Grow(1),
									style.MinWidth(0),
								).Disabled(func() bool {
								_ = a.signals().overlayRev.Get()
								return st.busy
							}).Label("旁聊问题")
							canSend := func() bool {
								_ = a.signals().overlayRev.Get()
								return !st.busy && strings.TrimSpace(draftSig.Get()) != ""
							}
							sendBtn := ui.ButtonBase().Key("sc-send").Style(
								style.Width(28),
								style.Height(28),
								style.Radius(14),
								style.Align(style.Center),
								style.Justify(style.Center),
								style.Background(func() style.Color {
									if canSend() {
										return mobilePalette.ink
									}
									return mobilePalette.selected
								}),
								ui.Animate(&ui.Transition{Animation: mobileNonMotion(140 * time.Millisecond), Colors: true}),
							).Disabled(func() bool { return !canSend() }).
								Role(ui.RoleButton).Label("发送旁聊").OnClick(func() {
								if canSend() {
									mygo.Haptics.Light()
									a.sendSideChat(sid)
								}
							})
							applyButtonPress(sendBtn)
							sendBtn.Children(func() {
								ui.Icon(sendSymbol).Style(
									style.Width(13),
									style.Height(13),
									style.TextColor(func() style.Color {
										if canSend() {
											return mobilePalette.canvas
										}
										return mobilePalette.secondary
									}),
									ui.Animate(&ui.Transition{Animation: mobileNonMotion(140 * time.Millisecond), Colors: true}),
								).PassThrough(true)
							})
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

func (a *mobileApp) draftQuoteLabel(parent *mygo.Window, editor *mobileDraftEditor, entry app.DraftAttachment) {
	type uploadState struct{ uploading, connected bool }
	ui.DynamicOn(func() uploadState {
		a.signals().composerRev.Get()
		a.signals().devicesRev.Get()
		return uploadState{a.draftAttachmentUploads[draftUploadKey(editor.target, entry.Attachment.ID)] != nil, a.model.Connected}
	}, func(upload uploadState) {
		status := ""
		if legacyMobileQuote(entry.Attachment) {
			status = "需重新引用"
		} else if !entry.Ready {
			status = "等待上传"
			if upload.uploading {
				status = "上传中"
			} else if entry.Error != "" {
				status = "上传失败"
			}
		}
		button := ui.ButtonBase().Style(style.Grow(1), style.MinWidth(0), style.MinHeight(28)).KeepFocus().
			Label("定位引用原文").OnClick(func() {
			a.locateDraftQuote(parent, editor.target.session, entry.Attachment.SourcePath)
		})
		button.Children(func() {
			oneLine(entry.Attachment.Name, 12.5, mobilePalette.ink).Style(style.Grow(1), style.MinWidth(0), style.Ellipsis("…"))
			if status != "" {
				oneLine(status, captionTextSize, mobilePalette.secondary)
			}
		})
		if canRetryDraftAttachment(entry, editor.target) && upload.connected && !upload.uploading {
			action("重试", func() { a.uploadDraftAttachment(editor.target, entry.Attachment) }).KeepFocus()
		}
	})
}

// mobileQuoteTray renders staged reply/selection quotes right above the
// composer. Single quote displays inline with a left accent bar; multiple
// quotes collapse into a compact multi-quote tray with expand/collapse/clear.
func (a *mobileApp) mobileQuoteTray(parent *mygo.Window, editor *mobileDraftEditor) {
	target := editor.target
	var retained []app.DraftAttachment
	currentQuotes := ui.NewMemoFunc(func() []app.DraftAttachment {
		_ = a.signals().composerRev.Get()
		var quotes []app.DraftAttachment
		for _, entry := range editor.VisibleAttachments(a.model, target.key) {
			if isMobileSelectionQuote(entry.Attachment) {
				quotes = append(quotes, entry)
			}
		}
		if len(quotes) > 0 {
			retained = quotes
		}
		return quotes
	}, slices.Equal[[]app.DraftAttachment])
	shell := ui.Column().Key("mobile-quote-tray-presence:"+target.key).Style(style.Width(style.Fill), style.Overflow(style.Clip), style.NoShrink(true))
	mobileDockPanelPresence(shell, func() bool { return len(currentQuotes.Get()) > 0 }, mobileReplyFade, func() {
		root := a.splitRoot()
		if root.quoteTrayExpanded == nil {
			root.quoteTrayExpanded = map[string]bool{}
		}
		accent := style.LightDark(lightColors.ink.Alpha(0.32), darkColors.ink.Alpha(0.32))
		ui.Dynamic(func() {
			quotes := currentQuotes.Get()
			if len(quotes) == 0 {
				quotes = retained
			}
			if len(quotes) == 0 {
				return
			}
			ui.Column().Key("mobile-quote-tray:"+target.key).Style(
				style.Width(style.Fill),
				style.Radius(12),
				style.Background(mobilePalette.panel),
				style.BorderWidth(1),
				style.BorderColor(mobilePalette.line),
				style.Padding(8, 10),
				style.Gap(6),
				style.NoShrink(true),
			).Children(func() {
				if len(quotes) == 1 {
					q := quotes[0]
					ui.Row().Key("quote-single").Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
						ui.Column().Style(style.Width(2.5), style.Height(26), style.Radius(2), style.Background(accent), style.NoShrink(true))
						ui.Column().Key("quote-single-text").Style(style.Grow(1), style.MinWidth(0), style.Gap(1)).Children(func() {
							oneLine("引用回复片段", 11, mobilePalette.secondary)
							a.draftQuoteLabel(parent, editor, q)
						})
						iconButton("移除引用", closeSymbol, 12, func() {
							a.removeDraftAttachment(parent, editor, q)
						}).Style(style.MinWidth(30), style.MinHeight(30)).KeepFocus()
					})
					return
				}
				isExpanded := func() bool {
					_ = a.signals().composerRev.Get()
					return root.quoteTrayExpanded[target.key]
				}
				// Multi-quote tray header
				ui.Row().Key("quote-multi-head").Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
					ui.Icon(quoteSymbol).Style(style.Width(13), style.Height(13), style.TextColor(mobilePalette.secondary)).PassThrough(true)
					oneLine(fmt.Sprintf("已引用 %d 段内容", len(quotes)), 12.5, mobilePalette.ink).Style(style.FontWeight(500))
					ui.Spacer().Style(style.Grow(1))
					ui.DynamicOn(isExpanded, func(expanded bool) {
						toggleLabel := "展开"
						if expanded {
							toggleLabel = "收起"
						}
						action(toggleLabel, func() {
							root.quoteTrayExpanded[target.key] = !root.quoteTrayExpanded[target.key]
							a.bump(a.signals().composerRev)
						}).Style(style.Padding(0, 6, 0, 6), style.MinHeight(28)).KeepFocus()
					})
					action("清空", func() {
						for _, q := range quotes {
							a.removeDraftAttachment(parent, editor, q)
						}
					}).Style(style.Padding(0, 6, 0, 6), style.MinHeight(28)).KeepFocus()
				})
				mobileDisclosureBody(func() bool { return !isExpanded() }, func() {
					latest := quotes[len(quotes)-1]
					ui.Row().Key("quote-collapsed-preview").Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
						ui.Column().Style(style.Width(2.5), style.Height(18), style.Radius(2), style.Background(accent), style.NoShrink(true))
						oneLine(latest.Attachment.Name, 12.5, mobilePalette.secondary).Style(style.Grow(1), style.MinWidth(0), style.Ellipsis("…"))
					})
				})
				mobileDisclosureBody(isExpanded, func() {
					ui.Column().Key("quote-multi-list").Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
						for idx, q := range quotes {
							rowKey := fmt.Sprintf("quote-item-%d", idx)
							qCopy := q
							ui.Row().Key(rowKey).Style(
								style.Width(style.Fill),
								style.Gap(8),
								style.Padding(5, 8),
								style.Radius(8),
								style.Background(mobilePalette.inset),
								style.Align(style.Center),
								mobilePanelStyle,
							).Children(func() {
								ui.Column().Style(style.Width(2.5), style.Height(18), style.Radius(2), style.Background(accent), style.NoShrink(true))
								a.draftQuoteLabel(parent, editor, qCopy)
								iconButton("移除引用", closeSymbol, 11, func() {
									a.removeDraftAttachment(parent, editor, qCopy)
								}).Style(style.MinWidth(28), style.MinHeight(28)).KeepFocus()
							})
						}
					})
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
