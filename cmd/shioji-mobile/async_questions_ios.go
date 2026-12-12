package main

import (
	"slices"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/conversationui"
	"shioji/internal/domain"
)

type mobileAsyncQuestionState struct {
	selected  []string
	customOn  bool
	customSig *ui.Signal[string]
	secretSig *ui.Signal[string]
	answerSig *ui.Signal[string]
	revSig    *ui.Signal[uint64]
}

func (st *mobileAsyncQuestionState) bump() {
	if st.revSig != nil {
		st.revSig.Set(st.revSig.Peek() + 1)
	}
}

var mobileAsyncQuestionStates = map[string]*mobileAsyncQuestionState{}

func asyncQuestionStateFor(key, initialAnswer string) *mobileAsyncQuestionState {
	st := mobileAsyncQuestionStates[key]
	if st == nil {
		st = &mobileAsyncQuestionState{
			customSig: ui.NewSignal(""),
			secretSig: ui.NewSignal(""),
			answerSig: ui.NewSignal(initialAnswer),
			revSig:    ui.NewSignal(uint64(0)),
		}
		mobileAsyncQuestionStates[key] = st
	}
	return st
}

func asyncQuestionStatuses(items []domain.Item, model *app.Model, session string, interactive bool) map[string]string {
	statuses := make(map[string]string)
	for _, item := range items {
		if item.ReplyTo != "" && (item.Status == "sent" || item.Status == "dispatching" || item.Status == "unknown") {
			statuses[item.ReplyTo] = item.Status
		}
	}
	if interactive {
		for _, input := range model.Pending {
			if input.SessionID != session || input.QuestionReply == nil || statuses[input.QuestionReply.QuestionID] == "sent" {
				continue
			}
			status := "dispatching"
			if model.UncertainSubmissions[input.OperationID] {
				status = "unknown"
			}
			statuses[input.QuestionReply.QuestionID] = status
		}
	}
	return statuses
}

func (a *mobileApp) asyncQuestionMessage(parent *mygo.Window, session domain.Session, item domain.Item, statuses map[string]string, interactive bool, list ...*mobileTranscriptList) {
	a.asyncQuestionMessageReactive(parent, session, item, func(qid string) string {
		return statuses[qid]
	}, interactive, list...)
}

func (a *mobileApp) asyncQuestionMessageReactive(parent *mygo.Window, session domain.Session, item domain.Item, statusFn func(string) string, interactive bool, list ...*mobileTranscriptList) {
	m := a.model
	editable := interactive && item.Final && !session.Archived && !session.ReadOnlyHistory() && !a.workspace(session.WorkspaceID).Archived
	canSend := editable && a.controller != nil && m.CanReplyToQuestion(session.ID, session.ThreadID) &&
		!a.sessionStop(session).pending() && !a.draftSaveFailed()

	ui.Column().Key("async-questions").Style(s.Width(s.Fill), s.Gap(transcriptTurnGap)).Children(func() {
		for _, question := range item.Questions {
			question := question
			card := ui.Column().Key(question.ID).Style(s.Width(s.Fill), s.Radius(panelRadius), s.Background(mobilePalette.panel), s.Overflow(s.Clip))
			ch := conversationui.AnimatedContentHeight(card, func() bool { return true }, true, mobilePanelDuration, func() {
				ui.Column().Key("card-body").Style(s.Width(s.Fill), s.Gap(panelContentGap), s.Padding(panelInset)).Children(func() {
					if header := strings.TrimSpace(question.Header); header != "" {
						oneLine(header, captionTextSize, mobilePalette.secondary).Style(s.FontWeight(600))
					}
					label(question.Text, bodyTextSize, mobilePalette.ink).Selectable()
					ui.DynamicOn(func() string {
						if statusFn == nil {
							return ""
						}
						return statusFn(question.ID)
					}, func(status string) {
						switch status {
						case "sent":
							label("已回答", captionTextSize, mobilePalette.secondary).Role(ui.RoleStatus)
							return
						case "dispatching":
							label("正在提交答案", captionTextSize, mobilePalette.secondary).Role(ui.RoleStatus)
							return
						case "unknown":
							label("答案待核对", captionTextSize, mobilePalette.secondary).Role(ui.RoleStatus)
							return
						}
						if !editable {
							for _, option := range question.Options {
								label(option.Label, controlTextSize, mobilePalette.secondary)
							}
							return
						}
						answerKey := app.QuestionAnswerKey(m.Snapshot.DeviceID, session.ID, session.ThreadID, item.ID, question.ID)
						sourceKey := "source:" + answerKey
						customKey := "custom:" + answerKey
						localState := asyncQuestionStateFor("async-q:"+answerKey, m.Answers[answerKey])

						if question.Secret {
							ui.TextInputBase(localState.secretSig).
								Placeholder("输入敏感内容").
								Password(true).Key("secret-answer").Label("敏感答案内容").Style(
								s.Height(mobileTapSize()),
								s.Padding(0, 10, 0, 10),
								s.Radius(9),
								s.Background(mobilePalette.canvas),
								s.TextColor(mobilePalette.ink),
								s.PlaceholderColor(mobilePalette.secondary),
								s.FontSize(mobileScaledSize(bodyTextSize)),
							)
							primaryAction("提交答案", func() {
								if a.model != m || !a.visibleLinkSource(parent, session) || a.sessionStop(session).pending() || a.draftSaveFailed() {
									return
								}
								value := localState.secretSig.Peek()
								input, reply, err := m.BeginQuestionReply(session.ID, session.ThreadID, item.ID, question.ID, value)
								if err != nil {
									m.Error = err.Error()
									a.refresh()
									return
								}
								localState.secretSig.Set("")
								a.deliverInput(input, "question.reply", reply, "答案未发送，请重新填写")
							}).KeepFocus().Disabled(func() bool {
								return !canSend || strings.TrimSpace(localState.secretSig.Get()) == ""
							})
							return
						}

						if question.MultiSelect {
							label("可多选", mobileToolTextSize, mobilePalette.secondary)
							for i, option := range question.Options {
								option := option
								mobileMultiChoiceRow(option.Label, option.Description, func() bool {
									localState.revSig.Get()
									return slices.Contains(localState.selected, option.Label)
								}, func() {
									if idx := slices.Index(localState.selected, option.Label); idx >= 0 {
										localState.selected = slices.Delete(localState.selected, idx, idx+1)
									} else {
										localState.selected = append(localState.selected, option.Label)
									}
									localState.bump()
								}).Key("opt:" + option.Label)
								if preview := strings.TrimSpace(option.Preview); preview != "" {
									ui.Column().Key(i).Style(
										s.Width(s.Fill),
										s.Padding(6, 10),
										s.Radius(8),
										s.Background(mobilePalette.canvas),
										s.BorderWidth(1),
										s.BorderColor(mobilePalette.line),
									).Children(func() {
										label(preview, mobileToolTextSize, mobilePalette.secondary).Style(s.Font("Menlo")).Selectable()
									})
								}
							}
							showCustom := func() bool {
								localState.revSig.Get()
								return localState.customOn || len(question.Options) == 0
							}
							ui.Column().Key("custom-group").Style(s.Width(s.Fill)).Children(func() {
								var customEl *ui.TextAreaElement
								if question.Custom && len(question.Options) != 0 {
									mobileMultiChoiceRow("自定义答案", "", func() bool {
										localState.revSig.Get()
										return localState.customOn
									}, func() {
										localState.customOn = !localState.customOn
										if localState.customOn {
											if customEl != nil {
												customEl.Focus(ui.FocusOptions{})
											}
										} else {
											localState.customSig.Set("")
										}
										localState.bump()
									}).Key("custom-opt")
								}
								mobileDisclosureBody(showCustom, func() {
									topPad := float32(0)
									if len(question.Options) != 0 {
										topPad = panelContentGap
									}
									ui.Column().Style(s.Width(s.Fill), s.Padding(topPad, 0, 0)).Children(func() {
										customEl = mobileTextArea(localState.customSig, "自定义答案内容").Placeholder("输入你的答案")
										customEl.Key("custom-multi").Style(s.Height(68), s.Padding(8, 10), s.Radius(9), s.Background(mobilePalette.canvas))
									})
								}, list...)
							})
							combinedText := func() string {
								localState.revSig.Get()
								combined := slices.Clone(localState.selected)
								if trimmed := strings.TrimSpace(localState.customSig.Get()); trimmed != "" && !slices.Contains(combined, trimmed) {
									combined = append(combined, trimmed)
								}
								return strings.TrimSpace(strings.Join(combined, ", "))
							}
							primaryAction("提交答案", func() {
								if a.model != m || !a.visibleLinkSource(parent, session) || a.sessionStop(session).pending() || a.draftSaveFailed() {
									return
								}
								submitText := ui.Untrack(combinedText)
								input, reply, err := m.BeginQuestionReply(session.ID, session.ThreadID, item.ID, question.ID, submitText)
								if err != nil {
									m.Error = err.Error()
									a.refresh()
									return
								}
								a.deliverInput(input, "question.reply", reply, "答案未发送，填写内容已保留")
							}).KeepFocus().Disabled(func() bool {
								return !canSend || combinedText() == ""
							})
							return
						}

						update := func(value, source string) {
							if a.model != m || !a.visibleLinkSource(parent, session) {
								return
							}
							m.Answers[answerKey], m.Answers[sourceKey] = value, source
							if source == "custom" {
								m.Answers[customKey] = value
							}
							if localState.answerSig.Peek() != value {
								localState.answerSig.Set(value)
							}
							localState.bump()
							a.save()
						}
						for i, option := range question.Options {
							option := option
							mobileChoiceRow(option.Label, option.Description, func() bool {
								localState.revSig.Get()
								return m.Answers[sourceKey] == "preset" && m.Answers[answerKey] == option.Label
							}, func() { update(option.Label, "preset") })
							if preview := strings.TrimSpace(option.Preview); preview != "" {
								ui.Column().Key(i).Style(
									s.Width(s.Fill),
									s.Padding(6, 10),
									s.Radius(8),
									s.Background(mobilePalette.canvas),
									s.BorderWidth(1),
									s.BorderColor(mobilePalette.line),
								).Children(func() {
									label(preview, mobileToolTextSize, mobilePalette.secondary).Style(s.Font("Menlo")).Selectable()
								})
							}
						}
						showCustom := func() bool {
							localState.revSig.Get()
							return m.Answers[sourceKey] == "custom" || len(question.Options) == 0
						}
						ui.Column().Key("custom-group").Style(s.Width(s.Fill)).Children(func() {
							var customEl *ui.TextAreaElement
							if question.Custom && len(question.Options) != 0 {
								mobileChoiceRow("自定义答案", "", func() bool {
									localState.revSig.Get()
									return m.Answers[sourceKey] == "custom"
								}, func() {
									if m.Answers[sourceKey] != "custom" {
										update(m.Answers[customKey], "custom")
										if customEl != nil {
											customEl.Focus(ui.FocusOptions{})
										}
									}
								})
							}
							mobileDisclosureBody(showCustom, func() {
								topPad := float32(0)
								if len(question.Options) != 0 {
									topPad = panelContentGap
								}
								ui.Column().Style(s.Width(s.Fill), s.Padding(topPad, 0, 0)).Children(func() {
									customEl = mobileTextArea(localState.answerSig, "自定义答案内容").Placeholder("输入你的答案")
									customEl.Key("custom-single").
										Style(s.Height(68), s.Padding(8, 10), s.Radius(9), s.Background(mobilePalette.canvas)).
										OnChange(func() { update(localState.answerSig.Peek(), "custom") })
								})
							}, list...)
						})
						primaryAction("提交答案", func() {
							if a.model != m || !a.visibleLinkSource(parent, session) || a.sessionStop(session).pending() || a.draftSaveFailed() {
								return
							}
							input, reply, err := m.BeginQuestionReply(session.ID, session.ThreadID, item.ID, question.ID, localState.answerSig.Peek())
							if err != nil {
								m.Error = err.Error()
								a.refresh()
								return
							}
							a.deliverInput(input, "question.reply", reply, "答案未发送，填写内容已保留")
						}).KeepFocus().Disabled(func() bool {
							localState.revSig.Get()
							return !canSend || strings.TrimSpace(localState.answerSig.Get()) == ""
						})
					})
				})
			})
			if len(list) > 0 && list[0] != nil {
				targetList := list[0]
				ch.OnDelta(func(float32) {
					targetList.ClearFollowAnimation()
				})
			}
		}
	})
}
