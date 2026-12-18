//go:build ios || android

package main

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/conversationui"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

type requestPanelState struct {
	mobileRequest
	expanded, accepted bool
	file               string
	focusCustom        string
	scrollCustom       string
	scrollCustomUntil  time.Time
	feedback           string
	permissions        map[string]bool
	values             map[string][]string
	text               map[string]string
	custom             map[string]bool
	expandedSig        *ui.Signal[bool]
	fileSig            *ui.Signal[string]
	feedbackSig        *ui.Signal[string]
	textSigs           map[string]*ui.Signal[string]
	boolSigs           map[string]*ui.Signal[bool]
	revSig             *ui.Signal[uint64]
}

func (s *requestPanelState) bump() {
	if s.revSig != nil {
		s.revSig.Set(s.revSig.Peek() + 1)
	}
}

func (s *requestPanelState) textSignal(id string) *ui.Signal[string] {
	if s.textSigs == nil {
		s.textSigs = make(map[string]*ui.Signal[string])
	}
	sig := s.textSigs[id]
	if sig == nil {
		sig = ui.NewSignal(s.text[id])
		s.textSigs[id] = sig
	}
	return sig
}

func (s *requestPanelState) boolSignal(id string, initial bool) *ui.Signal[bool] {
	if s.boolSigs == nil {
		s.boolSigs = make(map[string]*ui.Signal[bool])
	}
	sig := s.boolSigs[id]
	if sig == nil {
		sig = ui.NewSignal(initial)
		s.boolSigs[id] = sig
	}
	return sig
}

type mobileRequestStateKey struct {
	device, session, work, request string
	revision                       int64
}

type mobileReceiptKey struct {
	receipt app.WorkKey
	item    string
}

type mobileReqSourceKey struct {
	sid, item string
}

var (
	mobileRequestPagers      = map[app.WorkKey]*mobileRequestPager{}
	mobileRequestPanelStates = map[mobileRequestStateKey]*requestPanelState{}
	mobileReceiptExpanded    = map[mobileReceiptKey]*ui.Signal[bool]{}
	mobileReqSourceStatuses  = map[mobileReqSourceKey]domain.RequestState{}
)

type mobileRequestReveal struct {
	scope app.WorkKey
	id    string
}

func (a *mobileApp) focusRequest(request domain.PendingRequest) {
	a.requestReveal = mobileRequestReveal{scope: a.model.WorkKey(request.SessionID, request.WorkID), id: request.ID}
}

func requestName(request domain.PendingRequest) string {
	if request.Title != "" {
		return request.Title
	}
	if len(request.Questions) != 0 || request.Kind == "form" {
		return "回答问题"
	}
	return "待处理请求"
}

func pendingRequest(request domain.PendingRequest) bool {
	return !request.AutoApproving && (request.State == "" || request.State.AwaitingResolution())
}

func (a *mobileApp) requestSource(parent *mygo.Window, sid string, item domain.Item,
	requests []domain.PendingRequest, interactive bool, progress float32, reveal func(), list ...*mobileTranscriptList) {
	status := domain.RequestState(item.Status)
	sKey := mobileReqSourceKey{sid: sid, item: item.ID}
	prevStatus, hadPrev := mobileReqSourceStatuses[sKey]
	statusChanged := hadPrev && prevStatus != status
	mobileReqSourceStatuses[sKey] = status

	glyph := toolShieldSymbol
	if item.Presentation == "questions" {
		glyph = toolQuestionSymbol
	}
	if interactive {
		for _, request := range requests {
			if request.SessionID == sid && request.WorkID == item.WorkID && item.ID == "request:"+request.ID && pendingRequest(request) {
				request := request
				title := requestName(request)
				button := transcriptRequestAction(title, "查看请求来源", glyph, rightSymbol, func() {
					a.focusRequest(request)
					if reveal != nil {
						reveal()
					}
					a.refresh()
				}).Value(title)
				transcriptDisclosure(button)
				return
			}
		}
	}
	title := item.Name
	if title == "" {
		title = item.Text
	}
	switch status {
	case domain.RequestAnswered:
		if domain.HasInlineRequestReceipt(item.Presentation) && len(item.Parts) > 0 {
			ui.Column().Key("inline-receipt").Style(
				style.Opacity(progress),
				style.Y(6*(1-progress)),
			).Children(func() {
				a.inlineRequestReceipt(parent, sid, item, title, glyph, list...)
			})
			return
		}
		title += " · 已处理"
	case domain.RequestResolved:
		title += " · 已结束"
	case domain.RequestInvalidated:
		title += " · 已失效"
	case domain.RequestSubmitting:
		title += " · 提交中"
	}
	if statusChanged {
		mobileActivityLabel(glyph, title, mobileLiftFadeStyle(mobileReceiptEntrance, 4))
	} else {
		mobileActivityLabel(glyph, title)
	}
}

func (a *mobileApp) inlineRequestReceipt(parent *mygo.Window, sid string, item domain.Item, title string, glyph *ui.SVG, list ...*mobileTranscriptList) {
	scope := a.model.WorkKey(sid, item.WorkID)
	rKey := mobileReceiptKey{receipt: scope, item: item.ID}
	expandedSig := mobileReceiptExpanded[rKey]
	if expandedSig == nil {
		expandedSig = ui.NewSignal(false)
		mobileReceiptExpanded[rKey] = expandedSig
	}
	parts := item.Parts
	if item.Presentation == "questions" {
		title = "已回答"
		if len(parts) > 1 {
			title = fmt.Sprintf("已回答 %d 个问题", len(parts))
		} else if !expandedSig.Peek() {
			if summary := strings.Join(strings.Fields(parts[0].Text), " "); summary != "" {
				title += " · " + summary
			}
		}
	} else {
		decision := strings.TrimSpace(parts[0].Text)
		if decision == "" {
			decision = "已处理"
		}
		title += " · " + decision
		parts = parts[1:]
	}
	if len(parts) == 0 {
		mobileActivityLabel(glyph, title)
		return
	}
	ui.Column().Key("request-receipt").Children(func() {
		button := transcriptRequestActionDyn(func() string {
			if item.Presentation == "questions" && len(parts) == 1 && !expandedSig.Get() {
				if summary := strings.Join(strings.Fields(parts[0].Text), " "); summary != "" {
					return "已回答 · " + summary
				}
			}
			return title
		}, title, glyph, rightSymbol, func() {
			expandedSig.Set(!expandedSig.Peek())
		}, expandedSig.Get).Expanded(expandedSig.Get)
		transcriptDisclosure(button)
		mobileDisclosureBody(expandedSig.Get, func() {
			ui.Column().Style(style.Gap(6), style.Padding(0, 0, 5, transcriptGlyphSlot+mobileToolSummaryGap)).Children(func() {
				a.contentParts(parent, a.sessionByID(sid), parts, list...)
			})
		}, list...)
	})
}

func transcriptRequestAction(title, accessible string, glyph, arrow *ui.SVG, click func(), rotated ...bool) ui.Element {
	var rotFn func() bool
	if len(rotated) > 0 {
		v := rotated[0]
		rotFn = func() bool { return v }
	}
	return transcriptRequestActionDyn(func() string { return title }, accessible, glyph, arrow, click, rotFn)
}

func transcriptRequestActionDyn(titleFn func() string, accessible string, glyph, arrow *ui.SVG, click func(), rotated func() bool) ui.Element {
	font := mobileStatusFont(mobileToolTextSize)
	initialTitle := ui.Untrack(titleFn)
	return mobileButton(accessible, click).Style(style.Align(style.Center)).Children(func() {
		ui.Row().Style(style.MinWidth(0), style.Gap(mobileToolSummaryGap), style.Align(style.Baseline)).PassThrough(true).Children(func() {
			mobileToolGlyph(glyph, initialTitle, font)
			oneLineDyn(titleFn, mobileToolTextSize, mobilePalette.ink).Style(style.Font(font.Family), style.FixedLineHeight(mobileStatusLineHeight(font)), style.Shrink(1))
			arrowEl := mobileDisclosureChevron(initialTitle, font, arrow).Style(
				style.Enter(style.Opacity(0)),
				style.Exit(style.Opacity(0)),
				ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: mobileReplyFade, Ease: ui.EaseOut}}),
			)
			if rotated != nil {
				angle := ui.AnimateTo(func() float32 {
					if rotated() {
						return 90
					}
					return 0
				}, ui.Animation{Duration: mobilePanelDuration, Ease: ui.EaseOut})
				arrowEl.Style(style.Rotate(angle.Get))
			}
		})
	})
}

func (a *mobileApp) requestPanels(parent *mygo.Window, sid, workID string, scrollOnReveal bool) {
	if parent == nil {
		return
	}
	sig := a.signals()
	scope := a.model.WorkKey(sid, workID)
	pager := mobileRequestPagers[scope]
	if pager == nil {
		pager = &mobileRequestPager{direction: 1, revSig: ui.NewSignal(uint64(0))}
		mobileRequestPagers[scope] = pager
	}
	if pager.revSig == nil {
		pager.revSig = ui.NewSignal(uint64(0))
	}

	collect := func() (requests []domain.PendingRequest, index, revealIndex int) {
		sig.requestsRev.Get()
		pager.revSig.Get()
		revealIndex = -1
		for _, request := range a.model.Snapshot.PendingRequests {
			if request.SessionID == sid && request.WorkID == workID && pendingRequest(request) {
				if request.ID == pager.selected {
					index = len(requests)
				}
				if a.requestReveal.scope == scope && request.ID == a.requestReveal.id {
					revealIndex = len(requests)
				}
				requests = append(requests, request)
			}
		}
		if len(requests) > 0 {
			pager.requests = requests
		}
		return requests, index, revealIndex
	}

	isPresent := func() bool {
		requests, _, _ := collect()
		return len(requests) > 0
	}

	frame := ui.Column().Key(scope).Style(style.Width(style.Fill), style.Overflow(style.Clip), style.NoShrink(true))
	h := conversationui.AnimatedContentHeight(frame, isPresent, ui.Untrack(isPresent), 240*time.Millisecond, func() {
		ui.Dynamic(func() {
			requests, index, revealIndex := collect()
			if len(requests) == 0 {
				requests = pager.requests
				index = min(pager.index, max(0, len(requests)-1))
			}
			if len(requests) > 0 {
				a.renderRequestPanel(parent, sid, workID, scrollOnReveal, requests, index, revealIndex, pager)
			}
		})
	})
	if workID == "" {
		mobileDockPanelGap(frame, h)
	}
}

type mobileRequestPager struct {
	requests  []domain.PendingRequest
	selected  string
	index     int
	direction float32
	revSig    *ui.Signal[uint64]
}

func (p *mobileRequestPager) bump() {
	if p.revSig != nil {
		p.revSig.Set(p.revSig.Peek() + 1)
	}
}

func (a *mobileApp) renderRequestPanel(parent *mygo.Window, sid, workID string, scrollOnReveal bool,
	requests []domain.PendingRequest, index, revealIndex int, pager *mobileRequestPager) {
	c := ui.Current()
	reveal := revealIndex >= 0
	if reveal {
		index = revealIndex
		a.requestReveal = mobileRequestReveal{}
	}
	request := requests[index]
	if request.ID != pager.selected && pager.selected != "" {
		pager.direction = 1
		if index < pager.index {
			pager.direction = -1
		}
	}
	pager.index, pager.selected = index, request.ID
	stateKey := mobileRequestStateKey{
		device:   a.model.Snapshot.DeviceID,
		session:  sid,
		work:     workID,
		request:  request.ID,
		revision: request.Revision,
	}
	state := mobileRequestPanelStates[stateKey]
	if state == nil {
		state = &requestPanelState{
			expanded:    true,
			permissions: make(map[string]bool),
			values:      make(map[string][]string),
			text:        make(map[string]string),
			custom:      make(map[string]bool),
			expandedSig: ui.NewSignal(true),
			fileSig:     ui.NewSignal(""),
			feedbackSig: ui.NewSignal(""),
			textSigs:    make(map[string]*ui.Signal[string]),
			boolSigs:    make(map[string]*ui.Signal[bool]),
			revSig:      ui.NewSignal(uint64(0)),
		}
		for _, field := range request.Fields {
			state.values[field.ID] = slices.Clone(field.Default)
			if field.Type != "boolean" && len(field.Options) == 0 && len(field.Default) == 1 {
				state.text[field.ID] = field.Default[0]
			}
		}
		if request.Kind == "permissions" {
			for _, choice := range request.Choices {
				if !choice.Restriction {
					state.permissions[choice.ID] = true
				}
			}
		}
		mobileRequestPanelStates[stateKey] = state
	}
	if reveal && !state.expanded {
		state.expanded = true
		c.Post(func() { state.expandedSig.Set(true) })
	}
	answers := func() map[string][]string {
		values := make(map[string][]string)
		for id, selection := range state.values {
			if len(selection) != 0 {
				values[id] = slices.Clone(selection)
			}
		}
		for _, field := range request.Fields {
			if field.Type == "array" && field.Required && len(values[field.ID]) == 0 {
				values[field.ID] = []string{}
			}
		}
		multiSelect := make(map[string]bool)
		for _, question := range request.Questions {
			if question.MultiSelect {
				multiSelect[question.ID] = true
			}
		}
		for id, text := range state.text {
			if request.Kind != "form" {
				text = strings.TrimSpace(text)
			}
			if text == "" {
				continue
			}
			if multiSelect[id] {
				if !slices.Contains(values[id], text) {
					values[id] = append(values[id], text)
				}
			} else {
				values[id] = []string{text}
			}
		}
		return values
	}
	selectedPermissions := func() []string {
		var selected []string
		for _, choice := range request.Choices {
			if !choice.Restriction && state.permissions[choice.ID] {
				selected = append(selected, choice.ID)
			}
		}
		return selected
	}
	respond := func(decision, suggestionID string) {
		if state.accepted || request.State == domain.RequestSubmitting {
			return
		}
		answer := domain.Answer{
			RequestID:    request.ID,
			Revision:     request.Revision,
			Decision:     decision,
			SuggestionID: suggestionID,
		}
		if request.Kind == "approval" {
			answer.Feedback = strings.TrimSpace(state.feedback)
		}
		if request.Kind == "permissions" && (decision == "turn" || decision == "session" || decision == request.AlwaysAllowDecision()) {
			answer.Answers = map[string][]string{"permissions": selectedPermissions()}
		} else if decision == "" || request.Kind == "form" && decision == "accept" {
			answer.Answers = answers()
		}
		a.runPageJobResult(nil, parent, &state.mobileRequest, "request.respond", protocol.AnswerInput{SessionID: sid, Answer: answer}, nil,
			func(_ json.RawMessage, err error) error {
				defer func() {
					state.bump()
					a.bump(a.signals().requestsRev)
				}()
				if err != nil {
					return err
				}
				state.accepted = true
				state.feedback = ""
				state.feedbackSig.Set("")
				for _, question := range request.Questions {
					if question.Secret {
						delete(state.text, question.ID)
						if ts := state.textSigs[question.ID]; ts != nil {
							ts.Set("")
						}
					}
				}
				return nil
			})
		state.bump()
	}

	panel := mobilePanel().Key("session-request").Style(style.Overflow(style.Clip))
	if reveal && scrollOnReveal {
		panel.ScrollIntoView(ui.ScrollIntoViewOptions{Animation: &ui.Smooth})
	}
	panel.Children(func() {
		ui.Row().Key("request-header").Style(style.Align(style.Center)).Children(func() {
			title, accessible := requestName(request), requestName(request)
			if request.Title == "允许执行此命令？" {
				accessible = "命令审批"
			}
			if len(request.Questions) > 0 {
				title, accessible = request.Questions[0].Header, "回答问题"
				if title == "" {
					title = requestName(request)
				}
			}
			arrowAngle := ui.AnimateTo(func() float32 {
				if state.expandedSig.Get() {
					return 0
				}
				return -180
			}, ui.Animation{Duration: mobileToolDisclosureDuration, Ease: ui.EaseOut})

			toggle := ui.ButtonBase().Key("request-toggle").Style(
				style.Grow(1),
				style.MinWidth(0),
				style.MinHeight(mobileTapSize()),
				style.Padding(10, 12),
				style.Align(style.Center),
			).Role(ui.RoleButton).Label(accessible).Expanded(state.expandedSig.Get).KeepFocus().
				OnClick(func() {
					next := !state.expandedSig.Peek()
					state.expanded = next
					state.expandedSig.Set(next)
				})
			toggle.Children(func() {
				font := mobileStatusFont(13)
				font.Weight = 630
				ui.Row().Key("title-line").Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(8), style.Align(style.Baseline)).PassThrough(true).Children(func() {
					ui.Dynamic(func() {
						symbolColor := mobilePalette.ink
						if !state.expandedSig.Get() {
							symbolColor = mobilePalette.warning
						}
						transcriptSymbol(permissionSymbol, title, font, 16, symbolColor)
					})
					label(title, 13, mobilePalette.ink).Style(style.Font(font.Family), style.FontWeight(style.Weight(font.Weight)), style.FixedLineHeight(mobileStatusLineHeight(font)), style.Grow(1), style.MinWidth(0)).PassThrough(true)
					ui.Show(func() bool { return !state.expandedSig.Get() }, func() {
						badge := "待处理"
						if len(requests) > 1 {
							badge = fmt.Sprintf("待处理 %d", len(requests))
						}
						oneLine(badge, 11, mobilePalette.warning).Style(style.FontWeight(600)).PassThrough(true)
					})
					transcriptSymbol(downSymbol, title, font, 14, mobilePalette.ink).Style(style.Rotate(arrowAngle.Get))
				})
			})
			if len(requests) > 1 {
				previous := (index + len(requests) - 1) % len(requests)
				next := (index + 1) % len(requests)
				iconButton("上一条请求", backSymbol, 14, func() {
					pager.selected, pager.direction = requests[previous].ID, -1
					pager.bump()
				}).Key("prev-req").KeepFocus()
				oneLine(fmt.Sprintf("%d/%d", index+1, len(requests)), 12, mobilePalette.secondary).
					ContentTransition(ui.ContentTransition{Numeric: true, Animation: mobileTitleMotion})
				iconButton("下一条请求", rightSymbol, 14, func() {
					pager.selected, pager.direction = requests[next].ID, 1
					pager.bump()
				}).Key("next-req").KeepFocus()
			}
		})
		distance := 100 * pager.direction
		if c != nil && ui.Untrack(func() bool { return c.Preferences().ReduceMotion }) {
			distance = 0
		}
		mobileRequestPagesDisclosure(state.expandedSig.Get, func() {
			pages := ui.Column().Key("request-page-clip").Style(style.Width(style.Fill), style.Overflow(style.Clip))
			pages.Children(func() {
				pageStyle := style.Of(
					style.Width(style.Fill),
					mobileHorizontalStyle(distance),
				)
				ui.Column().Key(request.ID).Style(pageStyle).Children(func() {
					isDisabled := func() bool {
						state.revSig.Get()
						return state.busy || state.accepted || !a.model.Connected || request.State == domain.RequestSubmitting
					}
					fileApproval := request.Title == "允许修改这些文件？" || request.Kind == "file-approval"
					extURL := mobileSafeExternalURL(request.URL)
					hasScrollableContent := fileApproval || request.Kind == "permissions" || request.Kind == "external" ||
						request.Kind == "approval" || request.Text != "" || request.URL != "" ||
						request.Notice != "" || request.SecurityWarning != "" || request.DecisionReason != "" ||
						request.BlockedPath != "" || len(request.Questions) != 0 || len(request.Fields) != 0
					if hasScrollableContent {
						var scrollBody ui.Element
						if workID == "" {
							scrollBody = ui.ScrollView().Key("request-scroll-body").Style(style.MaxHeight(func() style.Length {
								if c == nil {
									return style.Px(320)
								}
								sz := c.Size().Get()
								safe := c.SafeArea().Get()
								available := max(0, sz.Height-safe.Top-safe.Bottom)
								return style.Px(max(mobileTapSize(), min(320, available*.36)))
							}))
						} else {
							scrollBody = ui.Column().Key("request-scroll-body")
						}
						scrollBody.Children(func() {
							ui.Column().Style(style.Padding(0, panelInset, panelContentGap), style.Gap(panelContentGap)).Children(func() {
								if warning := strings.TrimSpace(request.SecurityWarning); warning != "" {
									ui.Row().Key("security-warning").Style(
										style.Width(style.Fill),
										style.Gap(6),
										style.Padding(7, 9),
										style.Radius(9),
										style.Background(mobilePalette.danger.Alpha(0.10)),
										style.BorderWidth(1),
										style.BorderColor(mobilePalette.danger.Alpha(0.28)),
										style.Align(style.Center),
									).Children(func() {
										ui.Icon(infoSymbol).Key("warn-icon").Style(style.Width(14), style.Height(14), style.TextColor(mobilePalette.danger), style.NoShrink(true)).PassThrough(true)
										label(warning, captionTextSize, mobilePalette.danger).Style(style.Grow(1), style.MinWidth(0)).Selectable()
									})
								}
								if reason, blocked := strings.TrimSpace(request.DecisionReason), strings.TrimSpace(request.BlockedPath); reason != "" || blocked != "" {
									ui.Column().Key("request-meta").Style(style.Width(style.Fill), style.Gap(4)).Children(func() {
										if reason != "" {
											label(reason, captionTextSize, mobilePalette.secondary).Selectable()
										}
										if blocked != "" {
											ui.Row().Key("blocked-path").Style(style.Width(style.Fill), style.Gap(6), style.Padding(5, 8), style.Radius(8), style.Background(mobilePalette.canvas), style.Align(style.Center)).Children(func() {
												oneLine("受限路径", mobileToolTextSize, mobilePalette.warning).Style(style.FontWeight(500), style.NoShrink(true))
												oneLine(blocked, mobileToolTextSize, mobilePalette.ink).Style(style.Font(a.codeFont()), style.Shrink(1)).Selectable()
											})
										}
									})
								}
								if fileApproval {
									label("文件变更", captionTextSize, mobilePalette.secondary)
									a.requestFiles(parent, request, state)
								}
								if request.Kind == "permissions" {
									ui.Column().Key("permission-choices").Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
										label("选择要授予的权限", captionTextSize, mobilePalette.secondary)
										for _, choice := range request.Choices {
											choice := choice
											subtitle := ""
											if choice.Restriction {
												subtitle = "受限，不可授予"
											}
											mobileMultiChoiceRow(choice.Label, subtitle, func() bool {
												state.revSig.Get()
												return !choice.Restriction && state.permissions[choice.ID]
											}, func() {
												if choice.Restriction {
													return
												}
												state.permissions[choice.ID] = !state.permissions[choice.ID]
												state.bump()
											}).Key("perm:" + choice.ID).Disabled(choice.Restriction)
										}
									})
								}
								if request.Kind == "external" && request.URL != "" {
									ui.Column().Key("external-url").Style(style.Width(style.Fill), style.Gap(4), style.Padding(8, 10), style.Radius(10), style.Background(mobilePalette.canvas)).Children(func() {
										oneLine("外部授权链接", mobileToolTextSize, mobilePalette.secondary)
										label(request.URL, captionTextSize, mobilePalette.ink).Style(style.Font(a.codeFont())).Selectable()
									})
								}
								if request.Text != "" {
									command, ctxText, _ := strings.Cut(request.Text, "\n")
									ui.ScrollView().Style(style.MaxHeight(144), style.Radius(10), style.Background(mobilePalette.canvas)).Children(func() {
										ui.Column().Style(style.Padding(8, 10), style.Gap(3)).Children(func() {
											label(command, 13, mobilePalette.ink).Style(style.Font(a.codeFont())).Selectable()
											if ctxText != "" {
												label(ctxText, 13, mobilePalette.ink).Style(style.Font("monospace")).Selectable()
											}
										})
									})
								}
								if request.AlwaysAllowDecision() != "" {
									label(conversationui.AlwaysAllowNotice, 12, mobilePalette.secondary)
								}
								if request.Notice != "" {
									label(request.Notice, 12, mobilePalette.secondary)
								}
								if request.Kind == "approval" {
									ui.TextInputBase(state.feedbackSig).
										Placeholder("补充说明或拒绝原因（可选）").Key("approval-feedback").Label("补充说明（可选）").
										Style(
											style.MinHeight(38),
											style.Padding(0, 10, 0, 10),
											style.Radius(9),
											style.Background(mobilePalette.canvas),
											style.TextColor(mobilePalette.ink),
											style.PlaceholderColor(mobilePalette.secondary),
											style.FontSize(mobileScaledSize(captionTextSize)),
										).
										OnChange(func() {
											state.feedback = state.feedbackSig.Peek()
										})
								}
								if len(request.Questions) != 0 || len(request.Fields) != 0 {
									ui.Column().Key("fields").Style(style.Gap(panelContentGap)).Children(func() {
										requestFields(request, state)
									})
								}
							})
						})
					}
					// Pin validation feedback and action buttons outside the scroll viewport so
					// primary actions are never clipped or scrolled out of reach on compact screens.
					footerTop := float32(0)
					if hasScrollableContent {
						footerTop = panelContentGap
					}
					footer := ui.Column().Key("request-footer").Style(
						style.Padding(footerTop, panelInset, panelInset),
						style.Gap(panelContentGap),
					)
					if runtime.GOOS == "android" && hasScrollableContent && workID == "" {
						footer.Style(style.BorderWidth(1, 0, 0, 0), style.BorderColor(mobilePalette.line))
					}
					footer.Children(func() {
						ui.Dynamic(func() {
							state.revSig.Get()
							disabled := isDisabled()
							if request.Kind == "form" {
								_, err := domain.FormContent(request.Fields, answers())
								if err != nil {
									label(err.Error(), captionTextSize, mobilePalette.diffRemoved).Role(ui.RoleStatus)
								}
								ui.Row().Key("form-actions").Style(style.Wrap(true), style.Gap(panelContentGap), style.Align(style.Stretch)).Children(func() {
									action("取消", func() { respond("cancel", "") }).Disabled(disabled).KeepFocus()
									action("拒绝", func() { respond("decline", "") }).Disabled(disabled).KeepFocus()
									primaryAction("确认表单", func() { respond("accept", "") }).
										Style(style.Grow(1), style.MinWidth(0), style.Radius(8)).KeepFocus().Disabled(disabled || err != nil)
								})
							} else if request.Kind == "external" {
								ui.Row().Key("external-actions").Style(style.Wrap(true), style.Gap(panelContentGap), style.Align(style.Stretch)).Children(func() {
									action("取消", func() { respond("cancel", "") }).Disabled(disabled).KeepFocus()
									action("拒绝", func() { respond("decline", "") }).Disabled(disabled).KeepFocus()
									if extURL != "" {
										primaryAction("打开外部链接", func() {
											mobileOpenExternalURL(extURL)
										}).Style(style.Grow(1), style.MinWidth(0), style.Radius(8)).KeepFocus()
									}
								})
							} else if request.Kind == "permissions" {
								hasSelected := len(selectedPermissions()) > 0
								ui.Row().Key("perm-actions").Style(style.Wrap(true), style.Gap(6), style.Align(style.Stretch)).Children(func() {
									filledAction("允许本轮", mobilePalette.ink, mobilePalette.canvas, func() { respond("turn", "") }).
										Style(style.Grow(1), style.Basis(0), style.MinWidth(96), style.Padding(8, 10), style.Radius(8)).KeepFocus().Disabled(disabled || !hasSelected)
									filledAction("本会话允许所选项", mobilePalette.canvas, mobilePalette.ink, func() { respond("session", "") }).
										Style(style.Grow(1), style.Basis(0), style.MinWidth(130), style.Padding(8, 10), style.Radius(8)).KeepFocus().Disabled(disabled || !hasSelected)
									if id := request.AlwaysAllowDecision(); id != "" {
										filledAction(conversationui.SessionAllowLabel, mobilePalette.canvas, mobilePalette.ink, func() { respond(id, "") }).
											Style(style.Grow(1), style.Basis(0), style.MinWidth(96), style.Padding(8, 10), style.Radius(8)).KeepFocus().Disabled(disabled || !hasSelected)
									}
									filledAction("拒绝", mobilePalette.canvas, mobilePalette.ink, func() { respond("decline", "") }).
										Style(style.Grow(1), style.Basis(0), style.MinWidth(84), style.Padding(8, 10), style.Radius(8)).KeepFocus().Disabled(disabled)
									if request.DenyAndStop != "" {
										filledAction(conversationui.DenyAndStopLabel, mobilePalette.canvas, mobilePalette.ink, func() { respond(request.DenyAndStop, "") }).
											Style(style.Grow(1), style.Basis(0), style.MinWidth(96), style.Padding(8, 10), style.Radius(8)).KeepFocus().Disabled(disabled)
									}
								})
							} else if len(request.Questions) != 0 {
								unanswered := false
								for _, question := range request.Questions {
									if len(state.values[question.ID]) == 0 && strings.TrimSpace(state.text[question.ID]) == "" {
										unanswered = true
									}
								}
								if unanswered {
									label("请回答全部问题", captionTextSize, mobilePalette.secondary).Role(ui.RoleStatus)
								}
								ui.Row().Key("question-actions").Style(style.Gap(panelContentGap), style.Align(style.Center)).Children(func() {
									action("暂不选择", func() {
										state.expanded = false
										state.expandedSig.Set(false)
									}).KeepFocus()
									primaryAction("提交答案", func() { respond("", "") }).
										Style(style.Grow(1), style.Basis(0), style.Radius(8)).KeepFocus().Disabled(disabled || unanswered)
								})
							}
							if request.Kind == "approval" && len(request.Suggestions) > 0 {
								ui.Row().Key("suggestions").Style(style.Width(style.Fill), style.Wrap(true), style.Gap(6)).Children(func() {
									for _, sg := range request.Suggestions {
										sg := sg
										filledAction(sg.Label, mobilePalette.canvas, mobilePalette.ink, func() {
											respond("accept", sg.ID)
										}).Style(style.MinHeight(mobileTapSize()), style.Padding(6, 10), style.Radius(8)).KeepFocus().Disabled(disabled)
									}
								})
							}
							choices := conversationui.ApprovalChoices(request)
							for first := 0; request.Kind != "form" && request.Kind != "permissions" && request.Kind != "external" && first < len(choices); {
								columns := 4
								width := panel.LayoutBounds().W
								if width <= 0 && c != nil {
									width = c.Size().Peek().Width
								}
								textScale := float32(1)
								if c != nil {
									textScale = ui.Untrack(func() float32 { return c.Preferences().TextScale })
								}
								// The first layout may not have measured the panel yet.
								if width < 460 || textScale > 1.2 {
									columns = 2
								}
								end := min(first+columns, len(choices))
								ui.Row().Key(fmt.Sprintf("choices-%d", first)).Style(style.Gap(6)).Children(func() {
									for i, choice := range choices[first:end] {
										choice := choice
										fill, ink := mobilePalette.canvas, mobilePalette.ink
										if choice.ID != request.DenyAndStop && (first+i == 0 && !fileApproval || choice.ID == "accept" || choice.ID == "turn") {
											fill, ink = mobilePalette.ink, mobilePalette.canvas
										}
										filledAction(choice.Label, fill, ink, func() { respond(choice.ID, "") }).
											Style(style.Grow(1), style.Basis(0), style.MinWidth(mobileTapSize()), style.Padding(8, 10), style.Radius(8)).KeepFocus().Disabled(disabled)
									}
								})
								first = end
							}
							ui.Column().Key("request-submit-status").Style(mobilePanelStyle).Children(func() {
								state.status()
							})
						})
					})
				})
			})
		})
	})
}

func (a *mobileApp) requestFiles(parent *mygo.Window, request domain.PendingRequest, state *requestPanelState) {
	sid := request.SessionID
	if request.WorkID == "" {
		for _, item := range a.model.Details[sid].Items {
			if item.ID != request.ItemID || item.WorkID != "" {
				continue
			}
			for _, change := range item.Files {
				path := change.Path
				button := mobileButton(filepath.Base(path), func() {
					review := &reviewState{parent: parent, session: a.sessionByID(sid)}
					if a.wide && parent == a.detail {
						a.replaceReview(review)
					}
					a.showReviewFile(review, path)
				}).Key("file:" + path).KeepFocus()
				mobileRowContent(button, filepath.Base(path), filepath.Dir(path), fileCodeSymbol, true, nil)
			}
			return
		}
		return
	}
	detail := a.model.WorkDetails[a.model.WorkKey(sid, request.WorkID)]
	for _, entry := range detail.Items {
		item := entry.Item
		if item.ID != request.ItemID || len(item.Files) == 0 {
			continue
		}
		for _, file := range item.Files {
			file := file
			if file.Patch == "" && file.Destination == "" {
				mobileRowContent(ui.Row().Key("file:"+file.Path), filepath.Base(file.Path), filepath.Dir(file.Path), fileCodeSymbol, false, nil)
				continue
			}
			isExpanded := func() bool {
				return state.fileSig.Get() == file.Path
			}
			angle := ui.AnimateTo(func() float32 {
				if isExpanded() {
					return 90
				}
				return 0
			}, ui.Animation{Duration: mobilePanelDuration, Ease: ui.EaseOut})

			btn := mobileButton(filepath.Base(file.Path), func() {
				if state.fileSig.Peek() == file.Path {
					state.file = ""
					state.fileSig.Set("")
				} else {
					state.file = file.Path
					state.fileSig.Set(file.Path)
				}
			}).Key("file-toggle:"+file.Path).Style(style.AlignSelf(style.Start), style.Padding(0, 0, 0, 0), style.Gap(6), style.Align(style.Center)).Expanded(isExpanded)
			btn.Children(func() {
				ui.Icon(fileCodeSymbol).Style(style.Width(14), style.Height(14), style.TextColor(mobilePalette.secondary)).PassThrough(true)
				oneLine(filepath.Base(file.Path), controlTextSize, mobilePalette.ink).PassThrough(true)
				ui.Icon(rightSymbol).Style(style.Width(12), style.Height(12), style.TextColor(mobilePalette.secondary), style.Rotate(angle.Get)).PassThrough(true)
			})
			mobileDisclosureBody(isExpanded, func() {
				ui.Column().Style(style.Width(style.Fill), style.Gap(4)).Children(func() {
					if file.Destination != "" {
						label(file.Destination, captionTextSize, mobilePalette.secondary).Style(style.Font("monospace")).Selectable()
					}
					a.transcriptPatch(file)
				})
			})
		}
		return
	}
	mobileMessage("此请求的文件变更尚未载入")
}

func mobileRequestPagesDisclosure(expanded func() bool, content func()) {
	opacity := ui.AnimateTo(func() float32 {
		if expanded() {
			return 1
		}
		return 0
	}, mobileNonMotion(mobilePanelDuration))

	animatingHeight := ui.NewSignal(false)
	seenExpanded := false
	ui.Watch(expanded, func(_, _ bool) {
		if !seenExpanded {
			seenExpanded = true
			return
		}
		animatingHeight.Set(true)
	})
	anim := ui.Animation{Duration: mobilePanelDuration, Ease: ui.EaseOut}
	frame := ui.Column().Style(style.Width(style.Fill), style.Overflow(style.Clip), style.NoShrink(true))
	h := conversationui.AnimatedContentHeightWith(frame, expanded, ui.Untrack(expanded), func() *ui.Animation {
		if !expanded() || animatingHeight.Get() {
			return &anim
		}
		return nil
	}, func() {
		ui.Column().Key("disclosure-opacity").Style(
			style.Width(style.Fill),
			style.NoShrink(true),
			style.Opacity(opacity.Get),
		).Children(func() {
			ui.Column().Key("disclosure-content").Style(style.Width(style.Fill)).Children(content)
		})
	})
	ui.Watch(func() bool {
		return expanded() && !h.Pending()
	}, func(settled, _ bool) {
		if settled && animatingHeight.Peek() {
			animatingHeight.Set(false)
		}
	})
}

func requestFields(request domain.PendingRequest, state *requestPanelState) {
	for i, question := range request.Questions {
		question := question
		if i != 0 && question.Header != "" {
			label(question.Header, captionTextSize, mobilePalette.secondary).Style(style.FontWeight(600), style.Padding(10, 0, 0)).Role(ui.RoleHeading)
		}
		if question.Text != "" {
			label(question.Text, bodyTextSize, mobilePalette.ink)
		}
		if question.MultiSelect {
			label("可多选", mobileToolTextSize, mobilePalette.secondary)
		}
		for _, option := range question.Options {
			option := option
			isSelected := func() bool {
				state.revSig.Get()
				return slices.Contains(state.values[question.ID], option.Label)
			}
			onToggle := func() {
				if question.MultiSelect {
					values := state.values[question.ID]
					if index := slices.Index(values, option.Label); index >= 0 {
						state.values[question.ID] = slices.Delete(values, index, index+1)
					} else {
						state.values[question.ID] = append(values, option.Label)
					}
					state.bump()
					return
				}
				state.values[question.ID] = []string{option.Label}
				delete(state.text, question.ID)
				if ts := state.textSigs[question.ID]; ts != nil {
					ts.Set("")
				}
				delete(state.custom, question.ID)
				state.bump()
			}
			if question.MultiSelect {
				mobileMultiChoiceRow(option.Label, option.Description, isSelected, onToggle).Key("opt:" + question.ID + ":" + option.Label)
			} else {
				mobileChoiceRow(option.Label, option.Description, isSelected, onToggle)
			}
			if preview := strings.TrimSpace(option.Preview); preview != "" {
				ui.Column().Key("preview:"+question.ID+":"+option.Label).Style(
					style.Width(style.Fill),
					style.Padding(6, 10),
					style.Radius(8),
					style.Background(mobilePalette.canvas),
					style.BorderWidth(1),
					style.BorderColor(mobilePalette.line),
				).Children(func() {
					label(preview, mobileToolTextSize, mobilePalette.secondary).Style(style.Font("Menlo")).Selectable()
				})
			}
		}
		showCustom := func() bool {
			state.revSig.Get()
			return state.custom[question.ID] || len(question.Options) == 0
		}
		ui.Column().Key("custom-group:" + question.ID).Style(style.Width(style.Fill)).Children(func() {
			var customInput ui.Element
			if question.Custom && len(question.Options) != 0 {
				isCustom := func() bool {
					state.revSig.Get()
					return state.custom[question.ID]
				}
				onCustom := func() {
					if question.MultiSelect {
						state.custom[question.ID] = !state.custom[question.ID]
						if state.custom[question.ID] {
							if customInput.Valid() {
								customInput.Focus(ui.FocusOptions{})
								customInput.ScrollIntoView(ui.ScrollIntoViewOptions{})
							}
						} else {
							delete(state.text, question.ID)
							if ts := state.textSigs[question.ID]; ts != nil {
								ts.Set("")
							}
						}
						state.bump()
						return
					}
					state.custom[question.ID] = true
					delete(state.values, question.ID)
					state.bump()
					if customInput.Valid() {
						customInput.Focus(ui.FocusOptions{})
						customInput.ScrollIntoView(ui.ScrollIntoViewOptions{})
					}
				}
				if question.MultiSelect {
					mobileMultiChoiceRow("自定义答案", "", isCustom, onCustom).Key("custom-opt:" + question.ID)
				} else {
					mobileChoiceRow("自定义答案", "", isCustom, onCustom)
				}
			}
			mobileDisclosureBody(showCustom, func() {
				topPad := float32(0)
				if len(question.Options) != 0 {
					topPad = 8
				}
				ui.Column().Style(style.Width(style.Fill), style.Gap(4), style.Padding(topPad, 0, 0)).Children(func() {
					textSig := state.textSignal(question.ID)
					label("答案", captionTextSize, mobilePalette.secondary).Style(style.Padding(0, 1))
					change := func() {
						state.text[question.ID] = textSig.Peek()
						if !question.MultiSelect {
							delete(state.values, question.ID)
						}
						state.bump()
					}
					if question.Secret {
						customInput = ui.TextInputBase(textSig).Placeholder("输入你的答案").
							Password(true).Key("secret:"+question.ID).Label("自定义答案内容").Style(
							style.MinHeight(mobileTapSize()),
							style.Padding(0, 10, 0, 10),
							style.FontSize(mobileScaledSize(bodyTextSize)),
							style.TextColor(mobilePalette.ink),
							style.PlaceholderColor(mobilePalette.secondary),
							style.Radius(9),
							style.Background(mobilePalette.canvas),
						).OnChange(change)
					} else {
						customInput = mobileTextArea(textSig, "自定义答案内容").
							Placeholder("输入你的答案").Key("custom:"+question.ID).
							Style(style.Height(68), style.Padding(8, 10), style.Radius(9), style.Background(mobilePalette.canvas)).
							OnChange(change)
					}
				})
			})
		})
	}
	for i, field := range request.Fields {
		field := field
		field.Title = conversationui.FormFieldTitle(request.Fields, i)
		if field.Description != "" {
			label(field.Description, 12, mobilePalette.secondary)
		}
		if hint := mobileFormFieldHint(field); hint != "" {
			label(hint, 11, mobilePalette.secondary)
		}
		if field.Type == "boolean" {
			row := formRow
			if runtime.GOOS == "ios" && i == len(request.Fields)-1 {
				row = plainFormRow
			}
			if len(field.Default) != 0 {
				boolSig := state.boolSignal(field.ID, slices.Contains(state.values[field.ID], "true"))
				row(field.Title, func() {
					mobileSwitch(field.Title, boolSig, func() {
						state.values[field.ID] = []string{strconv.FormatBool(boolSig.Peek())}
						state.bump()
					})
				}).Key("bool:" + field.ID)
				continue
			}
			names := map[string]string{"": "未填写", "true": "是", "false": "否"}
			ui.Dynamic(func() {
				state.revSig.Get()
				value := ""
				if values := state.values[field.ID]; len(values) != 0 {
					value = values[0]
				}
				items := func(menu *ui.Menu) {
					if !field.Required {
						menuChoice(menu, names[""], value == "", func() {
							delete(state.values, field.ID)
							state.bump()
						})
					}
					for _, choice := range []string{"true", "false"} {
						choice := choice
						menuChoice(menu, names[choice], value == choice, func() {
							state.values[field.ID] = []string{choice}
							state.bump()
						})
					}
				}
				row(field.Title, func() { formChoiceControl(field.Title, names[value], items) })
			})
			continue
		}
		if len(field.Options) == 0 {
			textSig := state.textSignal(field.ID)
			ui.Column().Key("field-col:"+field.ID).Style(style.Width(style.Fill), style.Gap(4)).Children(func() {
				label(field.Title, 13, mobilePalette.ink).Key("title:" + field.ID).Style(style.FontWeight(600))
				input := formInputBase(field.Title, "输入答案", textSig).Key("field:" + field.ID)
				input.Style(style.Width(style.Fill), style.Background(mobilePalette.canvas))
				input.OnChange(func() {
					state.text[field.ID] = textSig.Peek()
					delete(state.values, field.ID)
					state.bump()
				})
				// Focusing reveals the field before the keyboard shrinks the viewport.
				c := ui.Current()
				ui.Watch(func() float32 { return c.SafeArea().Get().Bottom }, func(bottom, prev float32) {
					if bottom > prev && input.Focused() {
						input.ScrollIntoView(ui.ScrollIntoViewOptions{})
					}
				})
			})
			continue
		}
		label(field.Title, 13, mobilePalette.ink).Style(style.FontWeight(600))
		if field.Type == "array" {
			label("可多选", mobileToolTextSize, mobilePalette.secondary)
		}
		for _, option := range field.Options {
			option := option
			isSelected := func() bool {
				state.revSig.Get()
				return slices.Contains(state.values[field.ID], option.Value)
			}
			onToggle := func() {
				values := state.values[field.ID]
				if field.Type != "array" {
					state.values[field.ID] = []string{option.Value}
				} else if index := slices.Index(values, option.Value); index >= 0 {
					state.values[field.ID] = slices.Delete(values, index, index+1)
				} else {
					state.values[field.ID] = append(values, option.Value)
				}
				state.bump()
			}
			if field.Type == "array" {
				mobileMultiChoiceRow(option.Label, "", isSelected, onToggle).Key("opt:" + field.ID + ":" + option.Value)
			} else {
				mobileChoiceRow(option.Label, "", isSelected, onToggle)
			}
		}
	}
}

func mobileFormFieldHint(f domain.FormField) string {
	var hints []string
	if f.Format != "" {
		hints = append(hints, "格式："+f.Format)
	}
	switch {
	case f.MinLength != nil && f.MaxLength != nil:
		hints = append(hints, fmt.Sprintf("长度 %d–%d", *f.MinLength, *f.MaxLength))
	case f.MinLength != nil:
		hints = append(hints, fmt.Sprintf("至少 %d 字", *f.MinLength))
	case f.MaxLength != nil:
		hints = append(hints, fmt.Sprintf("最多 %d 字", *f.MaxLength))
	}
	switch {
	case f.Minimum != nil && f.Maximum != nil:
		hints = append(hints, fmt.Sprintf("范围 %g–%g", *f.Minimum, *f.Maximum))
	case f.Minimum != nil:
		hints = append(hints, fmt.Sprintf("最小 %g", *f.Minimum))
	case f.Maximum != nil:
		hints = append(hints, fmt.Sprintf("最大 %g", *f.Maximum))
	}
	switch {
	case f.MinItems != nil && f.MaxItems != nil:
		hints = append(hints, fmt.Sprintf("选择 %d–%d 项", *f.MinItems, *f.MaxItems))
	case f.MinItems != nil:
		hints = append(hints, fmt.Sprintf("至少选 %d 项", *f.MinItems))
	case f.MaxItems != nil:
		hints = append(hints, fmt.Sprintf("最多选 %d 项", *f.MaxItems))
	}
	return strings.Join(hints, " · ")
}
