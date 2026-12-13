//go:build ios || android

package main

import (
	"cmp"
	"errors"
	"slices"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"shioji/internal/domain"
	"shioji/internal/mobileclient"
)

type transcriptJump struct {
	session, thread, item string
	center, ready         bool
	err                   string
	workSource            *domain.WorkActivity
}

func outlinePrompts(index []domain.HistoryPrompt, detail domain.SessionDetail) []domain.HistoryPrompt {
	items := mobileclient.ConversationItems(detail)
	failed := make(map[string]bool)
	for _, item := range items {
		if item.Kind == "user" && item.ID != "" && item.Status == "failed" {
			failed[item.ID] = true
		}
	}
	prompts := make([]domain.HistoryPrompt, 0, len(index))
	positions := make(map[string]int, len(index))
	for _, prompt := range index {
		if failed[prompt.ID] {
			continue
		}
		positions[prompt.ID] = len(prompts)
		prompts = append(prompts, prompt)
	}
	for _, item := range items {
		if item.Kind != "user" || item.ID == "" || item.Status == "failed" {
			continue
		}
		prompt := domain.HistoryPrompt{ID: item.ID, Order: item.Order, Text: sentMessageText(mobileclient.SentMessageRuns(item))}
		if i, ok := positions[item.ID]; ok {
			if prompt.Order == 0 {
				prompt.Order = prompts[i].Order
			}
			prompts[i] = prompt
		} else {
			positions[item.ID] = len(prompts)
			prompts = append(prompts, prompt)
		}
	}
	slices.SortStableFunc(prompts, func(a, b domain.HistoryPrompt) int {
		if a.Order == 0 || b.Order == 0 {
			switch {
			case a.Order > 0:
				return -1
			case b.Order > 0:
				return 1
			default:
				return 0
			}
		}
		return cmp.Compare(a.Order, b.Order)
	})
	return prompts
}

func outlinePromptTitle(text string) string {
	n := 0
	for i := range text {
		if n == 160 {
			text = text[:i] + "…"
			break
		}
		n++
	}
	if text = strings.Join(strings.Fields(text), " "); text != "" {
		return text
	}
	return "附件消息"
}

type mobileOutlineRow struct {
	key    string
	older  bool
	prompt domain.HistoryPrompt
}

func (a *mobileApp) openConversationOutline(parent, conversation *mygo.Window, sid string) {
	source := a.sessionByID(sid)
	if source.ID == "" || !a.pageCurrent(conversation) {
		return
	}
	model := a.model
	var page *mygo.Window
	var index []domain.HistoryPrompt
	var before int64
	var request mobileRequest
	readErr := ""
	older, located := false, false
	var anchorPromptID string
	outlineRev := ui.NewSignal(uint64(0))
	bumpOutline := func() {
		outlineRev.Update(func(v uint64) uint64 { return v + 1 })
	}
	current := func() bool {
		s := a.sessionByID(sid)
		return a.model == model && a.pageCurrent(conversation) && model.SessionID == sid &&
			s.WorkspaceID == source.WorkspaceID && s.ThreadID == source.ThreadID
	}
	load := func() {
		readErr = ""
		prevRows := outlinePrompts(index, model.Details[sid])
		var firstPrevID string
		if before > 0 && len(prevRows) > 0 {
			firstPrevID = prevRows[0].ID
		}
		q := domain.HistoryQuery{SessionID: sid, ThreadID: source.ThreadID, Generation: model.Snapshot.Generation, Before: before, Limit: 100}
		a.pageJob(page, &request, "session.outline", q, decodePage(func(out domain.HistoryOutline) error {
			defer bumpOutline()
			if !current() || out.SessionID != sid || out.ThreadID != source.ThreadID || model.Snapshot.Generation != q.Generation {
				return errors.New("会话历史已改变，请重新打开")
			}
			if out.Older {
				if len(out.Prompts) == 0 {
					return errors.New("无法继续读取更早的提问")
				}
				next := out.Prompts[len(out.Prompts)-1].Order
				if next <= 0 || q.Before > 0 && next >= q.Before {
					return errors.New("提问目录未继续推进")
				}
				before = next
			}
			index = append(index, out.Prompts...)
			older = out.Older
			if firstPrevID != "" {
				anchorPromptID = firstPrevID
			}
			return nil
		}))
		bumpOutline()
	}
	jump := func(prompt domain.HistoryPrompt) {
		if !current() {
			return
		}
		finish := func(err error) {
			if err != nil {
				readErr = err.Error()
				bumpOutline()
				return
			}
			a.historyJump = transcriptJump{session: sid, thread: source.ThreadID, item: prompt.ID}
			a.callUIKit("showPage", map[string]uintptr{"window": conversation.NativeHandle()}, nil)
			a.refresh()
		}
		detail := model.Details[sid]
		if slices.ContainsFunc(mobileclient.ConversationItems(detail), func(item domain.Item) bool { return item.ID == prompt.ID }) {
			finish(nil)
			return
		}
		readErr = ""
		bumpOutline()
		detail.Session = source
		a.requestTranscriptHistory(sid, detail, domain.HistoryQuery{AroundID: prompt.ID}, page, finish)
	}
	page = a.page("对话导航", func() {
		sig := a.signals()
		tRev := a.transcriptRev(sid)
		ui.Column().Style(
			style.Width(style.Fill),
			style.Height(style.Fill),
			style.Background(mobilePalette.canvas),
			style.Padding(pageTopInset, 0, 0, 0),
		).Children(func() {
			isCurrent := ui.NewMemo(func() bool {
				_ = outlineRev.Get()
				_ = tRev.Get()
				_ = sig.detailRev.Get()
				_ = sig.devicesRev.Get()
				return current()
			})
			ui.Show(func() bool { return !isCurrent.Get() }, func() {
				mobileContent(contentMaxWidth).Style(style.Padding(0, pageInset, 0, pageInset)).Children(func() {
					mobileMessage("会话已切换，请返回重新打开。")
				})
			})
			ui.Show(isCurrent.Get, func() {
				type outlineSnap struct {
					rows     []domain.HistoryPrompt
					selected string
					pending  bool
					older    bool
				}
				snapMemo := ui.NewMemoFunc(func() outlineSnap {
					_ = outlineRev.Get()
					_ = tRev.Get()
					_ = sig.detailRev.Get()
					_ = sig.devicesRev.Get()
					detail := model.Details[sid]
					rows := outlinePrompts(index, detail)
					selected := ""
					if anchor := model.HistoryAnchors[sid]; anchor != "" {
						if i := slices.IndexFunc(detail.Items, func(item domain.Item) bool { return item.ID == anchor }); i >= 0 {
							order := detail.Items[i].Order
							for _, prompt := range rows {
								if prompt.ID == anchor || order > 0 && prompt.Order > 0 && prompt.Order <= order {
									selected = prompt.ID
								}
							}
						}
					}
					if selected == "" && len(rows) != 0 && (detail.History == nil || !detail.History.Newer) {
						selected = rows[len(rows)-1].ID
					}
					read := model.HistoryReads[sid]
					return outlineSnap{
						rows:     rows,
						selected: selected,
						pending:  read != nil && read.Pending,
						older:    older,
					}
				}, nil)
				ui.Dynamic(func() {
					snap := snapMemo.Get()
					mobileContent(contentMaxWidth).Style(style.Padding(0, pageInset, 0, pageInset)).Children(func() {
						recovery, recovering := a.inlineConnectionRecovery()
						switch {
						case recovering:
							if recovery != "" {
								mobileMessage(recovery)
							}
						case request.busy || snap.pending:
							mobileMessage("正在读取历史…")
						case request.err != "":
							request.status()
							action("重试读取提问", load).Style(style.AlignSelf(style.Start)).Disabled(!model.Connected)
						case !a.presentationConnected() && len(index) == 0:
							label("当前已离线，仅显示本地已加载的提问", captionTextSize, mobilePalette.warning).Style(style.Padding(6, 0))
						case readErr != "":
							label(readErr, captionTextSize, mobilePalette.warning).Style(style.Padding(6, 0))
						case len(snap.rows) == 0:
							mobileMessage("没有已发送的提问")
						}
					})
				})
				listItems := ui.NewMemoFunc(func() []mobileOutlineRow {
					snap := snapMemo.Get()
					out := make([]mobileOutlineRow, 0, len(snap.rows)+1)
					if snap.older {
						out = append(out, mobileOutlineRow{key: "older", older: true})
					}
					for _, prompt := range snap.rows {
						out = append(out, mobileOutlineRow{key: prompt.ID, prompt: prompt})
					}
					return out
				}, nil)
				listEl := ui.List(listItems, func(it mobileOutlineRow) string { return it.key }, func(it mobileOutlineRow, _ ui.ListRow) {
					mobileContent(contentMaxWidth).Style(style.Padding(0, pageInset, 0, pageInset)).Children(func() {
						if it.older {
							action("加载更早提问", load).Style(style.AlignSelf(style.Start)).Disabled(func() bool {
								return request.busy || snapMemo.Get().pending || !model.Connected
							})
							return
						}
						prompt := it.prompt
						title := outlinePromptTitle(prompt.Text)
						isSelected := func() bool { return snapMemo.Get().selected == prompt.ID }
						button := mobileButton(title, func() { jump(prompt) }).Style(
							style.Width(style.Fill),
							style.Gap(10),
							style.Align(style.Center),
							style.Padding(8, 7),
							style.Dynamic(func() style.Attr {
								if isSelected() {
									return style.Of(style.Background(mobilePalette.selected), style.Radius(9))
								}
								return style.Attr{}
							}),
						).AccessSelected(isSelected).Disabled(func() bool {
							return request.busy || snapMemo.Get().pending
						})
						button.DrawOver(func(painter *ui.Painter, bounds ui.Rect) {
							if !isSelected() {
								painter.Fill(ui.Rect{X: bounds.X, Y: bounds.Y + bounds.H - 0.5, W: bounds.W, H: 0.5}, palette().line, 0)
							}
						})
						button.Children(func() {
							label(title, controlTextSize, mobilePalette.ink).Style(
								style.Grow(1),
								style.MinWidth(0),
								style.MaxLines(2),
								style.Ellipsis("…"),
							).PassThrough(true)
							ui.Show(isSelected, func() {
								ui.Icon(checkSymbol).Style(style.Width(13), style.Height(13), style.TextColor(mobilePalette.secondary)).PassThrough(true)
							})
						})
					})
				})
				listEl.Key("outline").Style(style.Grow(1), style.Basis(0), style.MinHeight(0))
				ui.Effect(func() {
					snap := snapMemo.Get()
					offset := 0
					if snap.older {
						offset = 1
					}
					if anchorPromptID != "" {
						if i := slices.IndexFunc(snap.rows, func(p domain.HistoryPrompt) bool { return p.ID == anchorPromptID }); i >= 0 {
							listEl.ScrollTo(i+offset, style.Start)
						}
						anchorPromptID = ""
					} else if !located && len(snap.rows) != 0 && !request.busy {
						if i := slices.IndexFunc(snap.rows, func(p domain.HistoryPrompt) bool { return p.ID == snap.selected }); i >= 0 {
							listEl.ScrollTo(i+offset, style.Center)
						}
						located = true
					}
				})
			})
		})
	})
	if a.preview {
		if detail := model.Details[sid]; detail.History != nil && detail.History.Older {
			index = outlinePrompts(nil, previewOlderTranscript(detail))
		}
	} else if model.Connected {
		load()
	}
	a.pushNative(parent, page)
}
