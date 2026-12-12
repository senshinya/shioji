package main

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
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
}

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
	return request.State == "" || request.State.AwaitingResolution()
}

func (a *mobileApp) requestSource(c *ui.Context, parent *mygo.Window, sid string, item domain.Item,
	requests []domain.PendingRequest, interactive bool, progress float32, reveal func(), list ...*ui.ListState) {
	p := palette(c)
	status := domain.RequestState(item.Status)
	statusState := ui.Local(c.Root(), struct {
		reqSource string
		sid       string
		item      string
	}{"req-source-status", sid, item.ID}, func() struct {
		status    domain.RequestState
		changedAt time.Time
	} {
		return struct {
			status    domain.RequestState
			changedAt time.Time
		}{status: status}
	})
	if statusState.status != status {
		statusState.status = status
		statusState.changedAt = c.Now()
	}
	if interactive {
		for _, request := range requests {
			if request.SessionID == sid && request.WorkID == item.WorkID && item.ID == "request:"+request.ID && pendingRequest(request) {
				title := requestName(request)
				button := transcriptRequestAction(c, title, "查看请求来源", permissionSymbol, rightSymbol, func() {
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
			body := c.Key("inline-receipt")
			ui.Column(body).Opacity(progress).Transform(ui.Translation(0, 6*(1-progress))).Children(func() {
				a.inlineRequestReceipt(body, parent, sid, item, title, list...)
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
	el := label(c, title, captionTextSize, p.secondary).Padding(transcriptItemGap, 0)
	if !statusState.changedAt.IsZero() && !c.Preferences().ReduceMotion {
		elapsed := c.Now().Sub(statusState.changedAt)
		if elapsed < mobileReceiptEntrance {
			sp := ui.EaseOut(max(0, min(1, float32(elapsed)/float32(mobileReceiptEntrance))))
			el.Opacity(0.3 + 0.7*sp).Transform(ui.Translation(0, 4*(1-sp)))
			c.AnimationFrame()
		}
	}
}

func (a *mobileApp) inlineRequestReceipt(c *ui.Context, parent *mygo.Window, sid string, item domain.Item, title string, list ...*ui.ListState) {
	scope := a.model.WorkKey(sid, item.WorkID)
	expanded := ui.Local(c.Root(), struct {
		receipt app.WorkKey
		item    string
	}{scope, item.ID}, func() bool { return false })
	parts, glyph := item.Parts, permissionSymbol
	if item.Presentation == "questions" {
		glyph = infoSymbol
		title = "已回答"
		if len(parts) > 1 {
			title = fmt.Sprintf("已回答 %d 个问题", len(parts))
		} else if !*expanded {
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
		ink := palette(c).secondary
		font := mobileStatusFont(c, captionTextSize)
		ui.Row(c).AlignItems(ui.Baseline).Gap(6).Padding(transcriptItemGap, 0).Children(func() {
			transcriptSymbol(c, glyph, title, font, 14, ink)
			label(c, title, captionTextSize, ink).Font(font.Family).FixedLineHeight(mobileStatusLineHeight(font)).MinWidth(0)
		})
		return
	}
	ui.Column(c.Key("request-receipt")).Children(func() {
		button := transcriptRequestAction(c.Key("summary"), title, title, glyph, rightSymbol,
			func() { *expanded = !*expanded }, *expanded).Expanded(*expanded)
		transcriptDisclosure(button)
		mobileDisclosureBody(c.Key("details"), *expanded, func(body *ui.Context) {
			ui.Column(body).Gap(6).Padding(0, 0, 5, transcriptGlyphSlot+6).Children(func() {
				a.contentParts(body, parent, a.sessionByID(sid), parts)
			})
		}, list...)
	})
}

func transcriptRequestAction(c *ui.Context, title, accessible string, glyph, arrow *ui.SVG, click func(), rotated ...bool) ui.Element {
	font := mobileStatusFont(c, captionTextSize)
	ink := palette(c)
	return mobileButton(c, accessible, click).AlignItems(ui.Center).Children(func() {
		ui.Row(c).MinWidth(0).Gap(6).AlignItems(ui.Baseline).PassThrough().Children(func() {
			transcriptSymbol(c, glyph, title, font, 14, ink.secondary)
			oneLine(c, title, captionTextSize, ink.ink).Font(font.Family).FixedLineHeight(mobileStatusLineHeight(font)).Shrink(1)
			arrowEl := transcriptSymbol(c.Key("request-source-arrow"), arrow, title, font, 12, ink.secondary).
				Transition(mobileFeedbackFade(mobileReplyFade))
			if len(rotated) > 0 {
				target := float32(0)
				if rotated[0] {
					target = 90
				}
				angle := target
				if c.Preferences().ReduceMotion {
					arrowEl.Jump("rot", target)
				} else {
					angle = arrowEl.AnimateTo("rot", target, ui.Animation{Duration: mobilePanelTransition.Duration, Ease: ui.EaseOut})
				}
				if angle != 0 {
					arrowEl.Transform(ui.Rotation(angle))
				}
			}
		})
	})
}

func (a *mobileApp) requestPanels(c *ui.Context, parent *mygo.Window, sid, workID string, scrollOnReveal bool) {
	if parent == nil {
		return
	}
	scope := a.model.WorkKey(sid, workID)
	frame := ui.Column(c.Key(scope)).FillWidth().Clip().Shrink(0)
	pager := ui.Local(frame, "requests", func() mobileRequestPager { return mobileRequestPager{direction: 1} })
	selected := &pager.selected
	requests := make([]domain.PendingRequest, 0, 1)
	index, revealIndex := 0, -1
	for _, request := range a.model.Snapshot.PendingRequests {
		if request.SessionID == sid && request.WorkID == workID && pendingRequest(request) {
			if request.ID == *selected {
				index = len(requests)
			}
			if a.requestReveal.scope == scope && request.ID == a.requestReveal.id {
				revealIndex = len(requests)
			}
			requests = append(requests, request)
		}
	}
	present := len(requests) > 0
	if present {
		pager.requests = requests
	} else {
		requests = pager.requests
		index = min(pager.index, max(0, len(requests)-1))
	}
	mobilePanelPresence(c, frame, present, 240*time.Millisecond, func(body *ui.Context) {
		if len(requests) > 0 {
			a.renderRequestPanel(body, parent, sid, workID, scrollOnReveal, requests, index, revealIndex, pager)
		}
	})
}

type mobileRequestPager struct {
	requests  []domain.PendingRequest
	selected  string
	index     int
	direction float32
}

func (a *mobileApp) renderRequestPanel(c *ui.Context, parent *mygo.Window, sid, workID string, scrollOnReveal bool,
	requests []domain.PendingRequest, index, revealIndex int, pager *mobileRequestPager) {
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
	key := struct {
		device, session, work, request string
		revision                       int64
	}{a.model.Snapshot.DeviceID, sid, workID, request.ID, request.Revision}
	state := ui.Local(c.Root(), key, func() requestPanelState {
		s := requestPanelState{
			expanded:    true,
			permissions: make(map[string]bool),
			values:      make(map[string][]string),
			text:        make(map[string]string),
			custom:      make(map[string]bool),
		}
		for _, field := range request.Fields {
			s.values[field.ID] = slices.Clone(field.Default)
			if field.Type != "boolean" && len(field.Options) == 0 && len(field.Default) == 1 {
				s.text[field.ID] = field.Default[0]
			}
		}
		if request.Kind == "permissions" {
			for _, choice := range request.Choices {
				if !choice.Restriction {
					s.permissions[choice.ID] = true
				}
			}
		}
		return s
	})
	if reveal {
		state.expanded = true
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
		if request.Kind == "permissions" && (decision == "turn" || decision == "session") {
			answer.Answers = map[string][]string{"permissions": selectedPermissions()}
		} else if decision == "" || request.Kind == "form" && decision == "accept" {
			answer.Answers = answers()
		}
		a.pageJob(parent, &state.mobileRequest, "request.respond", protocol.AnswerInput{SessionID: sid, Answer: answer}, func(_ json.RawMessage) error {
			state.accepted = true
			state.feedback = ""
			for _, question := range request.Questions {
				if question.Secret {
					delete(state.text, question.ID)
				}
			}
			return nil
		})
	}
	p := palette(c)
	row := c.Key("session-request")
	panel := mobilePanel(row).Clip()
	if reveal && scrollOnReveal {
		panel.ScrollIntoView(ui.ScrollIntoViewOptions{Animation: &ui.Smooth})
	}
	panel.Children(func() {
		ui.Row(row).AlignItems(ui.Center).Children(func() {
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
			toggle := ui.ButtonBase(row).Grow(1).MinWidth(0).MinHeight(mobileTapSize(c)).Padding(10, 12).
				AlignItems(ui.Center).Role(ui.RoleButton).Label(accessible).Expanded(state.expanded).KeepFocus().
				OnClick(func() { state.expanded = !state.expanded })
			arrowTarget := float32(-180)
			if state.expanded {
				arrowTarget = 0
			}
			arrowAngle := toggle.AnimateTo("chevron-angle", arrowTarget, ui.Animation{Duration: mobileToolDisclosureDuration, Ease: ui.EaseOut})
			toggle.Children(func() {
				font := mobileStatusFont(row, 13)
				font.Weight = 630
				symbolColor := p.ink
				if !state.expanded {
					symbolColor = p.warning
				}
				ui.Row(row.Key("title-line")).FillWidth().MinWidth(0).Gap(8).AlignItems(ui.Baseline).PassThrough().Children(func() {
					transcriptSymbol(row, permissionSymbol, title, font, 16, symbolColor)
					label(row, title, 13, p.ink).Font(font.Family).FontWeight(font.Weight).
						FixedLineHeight(mobileStatusLineHeight(font)).Grow(1).MinWidth(0).PassThrough()
					if !state.expanded {
						badge := "待处理"
						if len(requests) > 1 {
							badge = fmt.Sprintf("待处理 %d", len(requests))
						}
						oneLine(row.Key("collapsed-badge"), badge, 11, p.warning).FontWeight(600).PassThrough()
					}
					transcriptSymbol(row, downSymbol, title, font, 14, p.ink).Transform(ui.Rotation(arrowAngle))
				})
			})
			if len(requests) > 1 {
				previous := (index + len(requests) - 1) % len(requests)
				next := (index + 1) % len(requests)
				iconButton(row, "上一条请求", backSymbol, 14, func() { pager.selected, pager.direction = requests[previous].ID, -1 }).KeepFocus()
				oneLine(row.Key("request-count"), fmt.Sprintf("%d/%d", index+1, len(requests)), 12, p.secondary).
					ContentTransition(ui.ContentTransition{Numeric: true, Animation: &mobileTitleMotion})
				iconButton(row, "下一条请求", rightSymbol, 14, func() { pager.selected, pager.direction = requests[next].ID, 1 }).KeepFocus()
			}
		})
		distance := 100 * pager.direction
		if c.Preferences().ReduceMotion {
			distance = 0
		}
		mobileRequestPagesDisclosure(row.Key("request-pages"), state.expanded, request.ID, func(body *ui.Context) {
			pages := ui.Column(body.Key("request-page-clip")).FillWidth().Clip().
				ChildExit(ui.Motion{XPercent: -distance, Opacity: 1})
			pages.Children(func() {
				content := body.Key(request.ID)
				// Limit ElementTransition away from Position/Size so page-switch slides
				// do not lag behind keyboard safe-area changes or inner custom-answer disclosures.
				ui.Column(content).FillWidth().Transition(ui.ElementTransition{Duration: 240 * time.Millisecond, Ease: ui.EaseOut, Colors: true,
					Enter: &ui.Motion{XPercent: distance, Opacity: 1}, Exit: &ui.Motion{XPercent: -distance, Opacity: 1}}).Children(func() {
					disabled := state.busy || state.accepted || !a.model.Connected || request.State == domain.RequestSubmitting
					fileApproval := request.Title == "允许修改这些文件？" || request.Kind == "file-approval"
					extURL := mobileSafeExternalURL(request.URL)
					hasScrollableContent := fileApproval || request.Kind == "permissions" || request.Kind == "external" ||
						request.Kind == "approval" || request.Text != "" || request.URL != "" ||
						request.Notice != "" || request.SecurityWarning != "" || request.DecisionReason != "" ||
						request.BlockedPath != "" || len(request.Questions) != 0 || len(request.Fields) != 0
					if hasScrollableContent {
						var scrollBody ui.Element
						if workID == "" {
							_, height := c.Size()
							top, _, bottom, _ := c.SafeArea()
							available := max(0, height-top-bottom)
							scrollBody = ui.Scroll(content.Key("request-scroll-body")).MaxHeight(max(mobileTapSize(c), min(320, available*.36)))
						} else {
							scrollBody = ui.Column(content.Key("request-scroll-body"))
						}
						scrollBody.Children(func() {
							ui.Column(content).Padding(0, panelInset, panelContentGap).Gap(panelContentGap).Children(func() {
								if warning := strings.TrimSpace(request.SecurityWarning); warning != "" {
									ui.Row(content.Key("security-warning")).FillWidth().Gap(6).Padding(7, 9).Radius(9).
										Background(p.danger.Alpha(0.10)).Border(1, p.danger.Alpha(0.28)).AlignItems(ui.Center).Children(func() {
										ui.Icon(content.Key("warn-icon"), infoSymbol).Size(14, 14).TextColor(p.danger).Shrink(0).PassThrough()
										label(content.Key("warn-text"), warning, captionTextSize, p.danger).Grow(1).MinWidth(0).Selectable()
									})
								}
								if reason, blocked := strings.TrimSpace(request.DecisionReason), strings.TrimSpace(request.BlockedPath); reason != "" || blocked != "" {
									ui.Column(content.Key("request-meta")).FillWidth().Gap(4).Children(func() {
										if reason != "" {
											label(content.Key("decision-reason"), reason, captionTextSize, p.secondary).Selectable()
										}
										if blocked != "" {
											ui.Row(content.Key("blocked-path")).FillWidth().Gap(6).Padding(5, 8).Radius(8).Background(p.canvas).AlignItems(ui.Center).Children(func() {
												oneLine(content.Key("blocked-label"), "受限路径", mobileToolTextSize, p.warning).FontWeight(500).Shrink(0)
												oneLine(content.Key("blocked-value"), blocked, mobileToolTextSize, p.ink).Font(a.codeFont()).Shrink(1).Selectable()
											})
										}
									})
								}
								if fileApproval {
									label(content, "文件变更", captionTextSize, p.secondary)
									a.requestFiles(content, parent, request, state)
								}
								if request.Kind == "permissions" {
									ui.Column(content.Key("permission-choices")).FillWidth().Gap(6).Children(func() {
										label(content, "选择要授予的权限", captionTextSize, p.secondary)
										for _, choice := range request.Choices {
											choice := choice
											selected := !choice.Restriction && state.permissions[choice.ID]
											subtitle := ""
											if choice.Restriction {
												subtitle = "受限，不可授予"
											}
											mobileMultiChoiceRow(content.Key("perm:"+choice.ID), choice.Label, subtitle, selected, func() {
												if choice.Restriction {
													return
												}
												state.permissions[choice.ID] = !state.permissions[choice.ID]
											}).Disabled(choice.Restriction)
										}
									})
								}
								if request.Kind == "external" && request.URL != "" {
									ui.Column(content.Key("external-url")).FillWidth().Gap(4).Padding(8, 10).Radius(10).Background(p.canvas).Children(func() {
										oneLine(content.Key("external-label"), "外部授权链接", mobileToolTextSize, p.secondary)
										label(content.Key("external-value"), request.URL, captionTextSize, p.ink).Font(a.codeFont()).Selectable()
									})
								}
								if request.Text != "" {
									command, context, _ := strings.Cut(request.Text, "\n")
									ui.Scroll(content).MaxHeight(144).Radius(10).Background(p.canvas).Children(func() {
										ui.Column(content).Padding(8, 10).Gap(3).Children(func() {
											label(content, command, 13, p.ink).Font(a.codeFont()).Selectable()
											if context != "" {
												label(content, context, 13, p.ink).Font("monospace").Selectable()
											}
										})
									})
								}
								if request.Notice != "" {
									label(content, request.Notice, 12, p.secondary)
								}
								if request.Kind == "approval" {
									feedback := state.feedback
									ui.TextInputBase(content.Key("approval-feedback"), &feedback).
										Label("补充说明（可选）").Placeholder("补充说明或拒绝原因（可选）").
										MinHeight(38).PaddingX(10).Radius(9).Background(p.canvas).
										TextColor(p.ink).PlaceholderColor(p.secondary).
										FontSize(captionTextSize * c.Preferences().TextScale).
										OnChange(func() { state.feedback = feedback })
								}
								if len(request.Questions) != 0 || len(request.Fields) != 0 {
									ui.Column(content.Key("fields")).Gap(8).Children(func() { requestFields(content, request, state, a.keyboardMotion.Moving) })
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
					footer := ui.Column(content.Key("request-footer")).Padding(footerTop, panelInset, panelInset).Gap(panelContentGap)
					if hasScrollableContent && workID == "" {
						footer.BorderWidth(1, 0, 0, 0).BorderColor(p.line)
					}
					footer.Children(func() {
						if request.Kind == "form" {
							_, err := domain.FormContent(request.Fields, answers())
							if err != nil {
								label(content, err.Error(), captionTextSize, p.diffRemoved).Role(ui.RoleStatus)
							}
							ui.Row(content.Key("form-actions")).Wrap().Gap(panelContentGap).AlignItems(ui.Stretch).Children(func() {
								action(content.Key("cancel"), "取消", func() { respond("cancel", "") }).Disabled(disabled).KeepFocus()
								action(content.Key("decline"), "拒绝", func() { respond("decline", "") }).Disabled(disabled).KeepFocus()
								primaryAction(content.Key("confirm"), "确认表单", func() { respond("accept", "") }).
									Grow(1).MinWidth(0).Radius(8).KeepFocus().Disabled(disabled || err != nil)
							})
						} else if request.Kind == "external" {
							ui.Row(content.Key("external-actions")).Wrap().Gap(panelContentGap).AlignItems(ui.Stretch).Children(func() {
								action(content.Key("cancel"), "取消", func() { respond("cancel", "") }).Disabled(disabled).KeepFocus()
								action(content.Key("decline"), "拒绝", func() { respond("decline", "") }).Disabled(disabled).KeepFocus()
								if extURL != "" {
									primaryAction(content.Key("open-external"), "打开外部链接", func() {
										mobileOpenExternalURL(extURL)
									}).Grow(1).MinWidth(0).Radius(8).KeepFocus()
								}
							})
						} else if request.Kind == "permissions" {
							hasSelected := len(selectedPermissions()) > 0
							ui.Row(content.Key("perm-actions")).Wrap().Gap(6).AlignItems(ui.Stretch).Children(func() {
								filledAction(content.Key("decline"), "拒绝", p.canvas, p.ink, func() { respond("decline", "") }).
									Grow(1).Basis(0).MinWidth(84).Padding(8, 10).Radius(8).KeepFocus().Disabled(disabled)
								filledAction(content.Key("turn"), "允许本轮", p.ink, p.canvas, func() { respond("turn", "") }).
									Grow(1).Basis(0).MinWidth(96).Padding(8, 10).Radius(8).KeepFocus().Disabled(disabled || !hasSelected)
								filledAction(content.Key("session"), "允许本会话", p.canvas, p.ink, func() { respond("session", "") }).
									Grow(1).Basis(0).MinWidth(108).Padding(8, 10).Radius(8).KeepFocus().Disabled(disabled || !hasSelected)
							})
						} else if len(request.Questions) != 0 {
							unanswered := false
							for _, question := range request.Questions {
								if len(state.values[question.ID]) == 0 && strings.TrimSpace(state.text[question.ID]) == "" {
									unanswered = true
								}
							}
							if unanswered {
								label(content, "请回答全部问题", captionTextSize, p.secondary).Role(ui.RoleStatus)
							}
							ui.Row(content.Key("question-actions")).Gap(panelContentGap).AlignItems(ui.Center).Children(func() {
								action(content.Key("defer"), "暂不选择", func() { state.expanded = false }).KeepFocus()
								primaryAction(content.Key("submit"), "提交答案", func() { respond("", "") }).
									Grow(1).Basis(0).Radius(8).KeepFocus().Disabled(disabled || unanswered)
							})
						}
						if request.Kind == "approval" && len(request.Suggestions) > 0 {
							ui.Row(content.Key("suggestions")).FillWidth().Wrap().Gap(6).Children(func() {
								for _, s := range request.Suggestions {
									s := s
									filledAction(content.Key("suggestion:"+s.ID), s.Label, p.canvas, p.ink, func() {
										respond("accept", s.ID)
									}).MinHeight(mobileTapSize(c)).Padding(6, 10).Radius(8).KeepFocus().Disabled(disabled)
								}
							})
						}
						for first := 0; request.Kind != "form" && request.Kind != "permissions" && request.Kind != "external" && first < len(request.Choices); {
							columns := 4
							width := panel.LayoutBounds().W
							if width <= 0 {
								width = c.Root().LayoutBounds().W
							}
							if width > 0 && width < 460 || c.Preferences().TextScale > 1.2 {
								columns = 2
							}
							end := min(first+columns, len(request.Choices))
							ui.Row(content.Key(first)).Gap(6).Children(func() {
								for i, choice := range request.Choices[first:end] {
									fill, ink := p.canvas, p.ink
									if first+i == 0 && !fileApproval || choice.ID == "accept" || choice.ID == "turn" {
										fill, ink = p.ink, p.canvas
									}
									filledAction(content.Key(choice.ID), choice.Label, fill, ink, func() { respond(choice.ID, "") }).
										Grow(1).Basis(0).MinWidth(mobileTapSize(c)).Padding(8, 10).Radius(8).KeepFocus().Disabled(disabled)
								}
							})
							first = end
						}
						ui.Column(content.Key("request-submit-status")).Transition(mobilePanelTransition).Children(func() { state.status(content) })
					})
				})
			})
		})
	})
}

func (a *mobileApp) requestFiles(c *ui.Context, parent *mygo.Window, request domain.PendingRequest, state *requestPanelState) {
	sid := request.SessionID
	if request.WorkID == "" {
		for _, item := range a.model.Details[sid].Items {
			if item.ID != request.ItemID || item.WorkID != "" {
				continue
			}
			for _, change := range item.Files {
				path := change.Path
				row := c.Key(path)
				button := mobileButton(row, filepath.Base(path), func() {
					review := &reviewState{parent: parent, session: a.sessionByID(sid)}
					if a.wide && parent == a.detail {
						a.replaceReview(review)
					}
					a.showReviewFile(review, path)
				}).KeepFocus()
				mobileRowContent(row, button, filepath.Base(path), filepath.Dir(path), fileCodeSymbol, true, nil)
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
			row := c.Key(file.Path)
			if file.Patch == "" && file.Destination == "" {
				mobileRowContent(row, ui.Row(row), filepath.Base(file.Path), filepath.Dir(file.Path), fileCodeSymbol, false, nil)
				continue
			}
			expanded := state.file == file.Path
			btn := mobileButton(row, filepath.Base(file.Path), func() {
				state.file = file.Path
				if expanded {
					state.file = ""
				}
			}).AlignSelf(ui.Start).PaddingX(0).Gap(6).AlignItems(ui.Center).Expanded(expanded)
			targetAngle := float32(0)
			if expanded {
				targetAngle = 90
			}
			angle := targetAngle
			if c.Preferences().ReduceMotion {
				btn.Jump("file-chev", targetAngle)
			} else {
				angle = btn.AnimateTo("file-chev", targetAngle, ui.Animation{Duration: mobilePanelTransition.Duration, Ease: ui.EaseOut})
			}
			btn.Children(func() {
				ui.Icon(row, fileCodeSymbol).Size(14, 14).TextColor(palette(row).secondary).PassThrough()
				oneLine(row, filepath.Base(file.Path), controlTextSize, palette(row).ink).PassThrough()
				ui.Icon(row, rightSymbol).Size(12, 12).TextColor(palette(row).secondary).Transform(ui.Rotation(angle)).PassThrough()
			})
			mobileDisclosureBody(row.Key("file-proposal"), expanded, func(body *ui.Context) {
				ui.Column(body).FillWidth().Gap(4).Children(func() {
					if file.Destination != "" {
						label(body, file.Destination, captionTextSize, palette(body).secondary).Font("monospace").Selectable()
					}
					a.transcriptPatch(body.Key("proposal"), file)
				})
			})
		}
		return
	}
	mobileMessage(c, "此请求的文件变更尚未载入")
}

func mobileRequestPagesDisclosure(c *ui.Context, expanded bool, requestID string, content func(*ui.Context)) {
	frame := ui.Column(c).FillWidth().Clip().Shrink(0)
	type disclosureState struct {
		expanded      bool
		requestID     string
		animateHeight bool
		frames        int
	}
	st := ui.Local(frame, "request-pages-state", func() disclosureState {
		return disclosureState{expanded: expanded, requestID: requestID}
	})
	if st.expanded != expanded {
		st.expanded = expanded
		st.animateHeight = true
		st.frames = 0
	} else if expanded && st.requestID != requestID {
		st.animateHeight = true
		st.frames = 0
	}
	st.requestID = requestID
	targetOpacity := float32(0)
	if expanded {
		targetOpacity = 1
	}
	opacity := frame.AnimateTo("disclosure-opacity", targetOpacity, mobileNonMotion(mobilePanelTransition.Duration))
	var anim *ui.Animation
	if !expanded || st.animateHeight {
		a := ui.Animation{Duration: mobilePanelTransition.Duration, Ease: ui.EaseOut}
		anim = &a
	}
	conversationui.AnimatedContentHeightWith(c, frame, expanded, expanded, anim, func() float32 {
		inner := ui.Column(c.Key("disclosure-opacity")).FillWidth().Shrink(0)
		if opacity < 1 {
			inner.Opacity(opacity)
		}
		inner.Children(func() { content(c.Key("disclosure-content")) })
		return 0
	})
	if expanded && st.animateHeight {
		st.frames++
		if st.frames >= 2 && frame.Settled("height") && !conversationui.ContentHeightPending(frame) {
			st.animateHeight = false
		}
	}
}

func requestFields(c *ui.Context, request domain.PendingRequest, state *requestPanelState, keyboardMoving bool) {
	p := palette(c)
	for i, question := range request.Questions {
		row := c.Key(question.ID)
		if i != 0 && question.Header != "" {
			label(row, question.Header, 13, p.ink).FontWeight(600).Padding(10, 0, 0).Role(ui.RoleHeading)
		}
		if question.Text != "" {
			label(row, question.Text, 12, p.secondary)
		}
		if question.MultiSelect {
			label(row.Key("multi-hint"), "可多选", 11, p.secondary)
		}
		for _, option := range question.Options {
			choice := row.Key(option.Label)
			selected := slices.Contains(state.values[question.ID], option.Label)
			onToggle := func() {
				if question.MultiSelect {
					values := state.values[question.ID]
					if index := slices.Index(values, option.Label); index >= 0 {
						state.values[question.ID] = slices.Delete(values, index, index+1)
					} else {
						state.values[question.ID] = append(values, option.Label)
					}
					return
				}
				state.values[question.ID] = []string{option.Label}
				delete(state.text, question.ID)
				delete(state.custom, question.ID)
			}
			if question.MultiSelect {
				mobileMultiChoiceRow(choice, option.Label, option.Description, selected, onToggle)
			} else {
				mobileChoiceRow(choice, option.Label, option.Description, selected, onToggle)
			}
			if preview := strings.TrimSpace(option.Preview); preview != "" {
				ui.Column(choice.Key("preview")).FillWidth().Padding(6, 10).Radius(8).Background(p.canvas).Border(1, p.line).Children(func() {
					label(choice.Key("preview-text"), preview, mobileToolTextSize, p.secondary).Font("Menlo").Selectable()
				})
			}
		}
		showCustom := state.custom[question.ID] || len(question.Options) == 0
		ui.Column(row.Key("custom-group")).FillWidth().Children(func() {
			if question.Custom && len(question.Options) != 0 {
				onCustom := func() {
					if question.MultiSelect {
						state.custom[question.ID] = !state.custom[question.ID]
						if state.custom[question.ID] {
							state.focusCustom = question.ID
							state.scrollCustom = question.ID
							state.scrollCustomUntil = time.Time{}
						} else {
							delete(state.text, question.ID)
							if state.scrollCustom == question.ID {
								state.scrollCustom = ""
							}
						}
						return
					}
					state.custom[question.ID] = true
					state.focusCustom = question.ID
					state.scrollCustom = question.ID
					state.scrollCustomUntil = time.Time{}
					delete(state.values, question.ID)
				}
				if question.MultiSelect {
					mobileMultiChoiceRow(row.Key("custom"), "自定义答案", "", state.custom[question.ID], onCustom)
				} else {
					mobileChoiceRow(row.Key("custom"), "自定义答案", "", state.custom[question.ID], onCustom)
				}
			}
			var customInput ui.Element
			delta := mobileDisclosureBody(row.Key("custom-answer-body"), showCustom, func(body *ui.Context) {
				topPad := float32(0)
				if len(question.Options) != 0 {
					topPad = 8
				}
				ui.Column(body).FillWidth().Padding(topPad, 0, 0).Gap(4).Children(func() {
					text := state.text[question.ID]
					label(body, "答案", 12, p.secondary).Padding(0, 1)
					change := func() {
						state.text[question.ID] = text
						if !question.MultiSelect {
							delete(state.values, question.ID)
						}
					}
					if question.Secret {
						customInput = ui.TextInputBase(body, &text).Label("自定义答案内容").MinHeight(mobileTapSize(body)).Placeholder("输入你的答案").PaddingX(10).
							FontSize(bodyTextSize * body.Preferences().TextScale).TextColor(p.ink).PlaceholderColor(p.secondary).
							Password().Radius(9).Background(p.canvas).OnChange(change)
					} else {
						customInput = mobileTextArea(body, &text, "自定义答案内容").Height(68).Placeholder("输入你的答案").
							Padding(8, 10).Radius(9).Background(p.canvas).OnChange(change)
					}
					if state.focusCustom == question.ID {
						state.focusCustom = ""
						customInput.Focus(ui.FocusOptions{})
					}
				})
			})
			if state.scrollCustom == question.ID {
				if !showCustom {
					state.scrollCustom = ""
					state.scrollCustomUntil = time.Time{}
				} else if customInput.Valid() {
					if state.scrollCustomUntil.IsZero() {
						state.scrollCustomUntil = c.Now().Add(mobilePanelTransition.Duration + 320*time.Millisecond)
					}
					customInput.ScrollIntoView(ui.ScrollIntoViewOptions{})
					if !c.Now().Before(state.scrollCustomUntil) && delta == 0 && !keyboardMoving {
						state.scrollCustom = ""
						state.scrollCustomUntil = time.Time{}
					}
				}
			}
		})
	}
	for i, field := range request.Fields {
		row := c.Key(field.ID)
		field.Title = conversationui.FormFieldTitle(request.Fields, i)
		if field.Description != "" {
			label(row, field.Description, 12, p.secondary)
		}
		if hint := mobileFormFieldHint(field); hint != "" {
			label(row.Key("constraint-hint"), hint, 11, p.secondary)
		}
		if field.Type == "boolean" {
			if len(field.Default) != 0 {
				selected := slices.Contains(state.values[field.ID], "true")
				mobileToggle(row, field.Title, &selected, func() {
					state.values[field.ID] = []string{strconv.FormatBool(selected)}
				})
				continue
			}
			value := ""
			if values := state.values[field.ID]; len(values) != 0 {
				value = values[0]
			}
			names := map[string]string{"": "未填写", "true": "是", "false": "否"}
			formChoice(row, field.Title, names[value], func(menu *ui.Menu) {
				if !field.Required {
					menuChoice(menu, names[""], value == "", func() { delete(state.values, field.ID) })
				}
				for _, choice := range []string{"true", "false"} {
					menuChoice(menu, names[choice], value == choice, func() {
						state.values[field.ID] = []string{choice}
					})
				}
			})
			continue
		}
		if len(field.Options) == 0 {
			text := state.text[field.ID]
			ui.Column(row).FillWidth().Gap(4).Children(func() {
				label(row.Key("title"), field.Title, 13, p.ink).FontWeight(600)
				input := formInputBase(row.Key("input"), field.Title, "输入答案", &text).
					FillWidth().Background(p.canvas).
					OnChange(func() {
						state.text[field.ID] = text
						delete(state.values, field.ID)
					})
				// Focusing reveals the field before the keyboard shrinks the viewport.
				_, _, bottom, _ := c.SafeArea()
				lastBottom := ui.Local(input, "keyboard-inset", func() float32 { return bottom })
				if input.Focused() && bottom > *lastBottom {
					input.ScrollIntoView()
				}
				*lastBottom = bottom
			})
			continue
		}
		label(row, field.Title, 13, p.ink).FontWeight(600)
		if field.Type == "array" {
			label(row.Key("multi-hint"), "可多选", 11, p.secondary)
		}
		for _, option := range field.Options {
			selected := slices.Contains(state.values[field.ID], option.Value)
			onToggle := func() {
				values := state.values[field.ID]
				if field.Type != "array" {
					state.values[field.ID] = []string{option.Value}
				} else if index := slices.Index(values, option.Value); index >= 0 {
					state.values[field.ID] = slices.Delete(values, index, index+1)
				} else {
					state.values[field.ID] = append(values, option.Value)
				}
			}
			if field.Type == "array" {
				mobileMultiChoiceRow(row.Key(option.Value), option.Label, "", selected, onToggle)
			} else {
				mobileChoiceRow(row.Key(option.Value), option.Label, "", selected, onToggle)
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
