package main

import (
	"slices"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/conversationui"
	"shioji/internal/domain"
)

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

func (a *mobileApp) asyncQuestionMessage(c *ui.Context, parent *mygo.Window, session domain.Session, item domain.Item, statuses map[string]string, interactive bool, list ...*ui.ListState) {
	p := palette(c)
	m := a.model
	editable := interactive && item.Final && !session.Archived && !session.ReadOnlyHistory() && !a.workspace(session.WorkspaceID).Archived
	canSend := editable && a.controller != nil && m.CanReplyToQuestion(session.ID, session.ThreadID) &&
		!a.sessionStop(session).pending() && !a.draftSaveFailed()
	ui.Column(c.Key("async-questions")).FillWidth().Gap(transcriptTurnGap).Children(func() {
		for _, question := range item.Questions {
			question := question
			row := c.Key(question.ID)
			card := ui.Column(row).FillWidth().Radius(panelRadius).Background(p.panel).Clip()
			delta := conversationui.AnimatedContentHeight(row, card, true, true, mobilePanelTransition.Duration, func() float32 {
				var childDelta float32
				ui.Column(row.Key("card-body")).FillWidth().Gap(panelContentGap).Padding(panelInset).Children(func() {
				if header := strings.TrimSpace(question.Header); header != "" {
					oneLine(row.Key("header"), header, captionTextSize, p.secondary).FontWeight(600)
				}
				label(row.Key("question"), question.Text, bodyTextSize, p.ink).Selectable()
				switch statuses[question.ID] {
				case "sent":
					label(row.Key("status"), "已回答", captionTextSize, p.secondary).Role(ui.RoleStatus)
					return
				case "dispatching":
					label(row.Key("status"), "正在提交答案", captionTextSize, p.secondary).Role(ui.RoleStatus)
					return
				case "unknown":
					label(row.Key("status"), "答案待核对", captionTextSize, p.secondary).Role(ui.RoleStatus)
					return
				}
				if !editable {
					for i, option := range question.Options {
						label(row.Key(i), option.Label, controlTextSize, p.secondary)
					}
					return
				}
				answerKey := app.QuestionAnswerKey(m.Snapshot.DeviceID, session.ID, session.ThreadID, item.ID, question.ID)
				sourceKey := "source:" + answerKey
				customKey := "custom:" + answerKey

				type asyncMultiState struct {
					selected    []string
					customOn    bool
					customVal   string
					secretVal   string
					focusCustom bool
				}
				localState := ui.Local(c.Root(), "async-q:"+answerKey, func() asyncMultiState {
					return asyncMultiState{}
				})

				if question.Secret {
					secret := localState.secretVal
					ui.TextInputBase(row.Key("secret-answer"), &secret).
						Label("敏感答案内容").Height(mobileTapSize(c)).Placeholder("输入敏感内容").
						PaddingX(10).Password().Radius(9).Background(p.canvas).
						TextColor(p.ink).PlaceholderColor(p.secondary).
						FontSize(bodyTextSize * c.Preferences().TextScale).
						OnChange(func() { localState.secretVal = secret })
					primaryAction(row.Key("submit"), "提交答案", func() {
						if a.model != m || !a.visibleLinkSource(parent, session) || a.sessionStop(session).pending() || a.draftSaveFailed() {
							return
						}
						value := localState.secretVal
						input, reply, err := m.BeginQuestionReply(session.ID, session.ThreadID, item.ID, question.ID, value)
						if err != nil {
							m.Error = err.Error()
							a.refresh()
							return
						}
						localState.secretVal = ""
						a.deliverInput(input, "question.reply", reply, "答案未发送，请重新填写")
					}).KeepFocus().Disabled(!canSend || strings.TrimSpace(localState.secretVal) == "")
					return
				}

				if question.MultiSelect {
					label(row.Key("multi-hint"), "可多选", mobileToolTextSize, p.secondary)
					for i, option := range question.Options {
						option := option
						checked := slices.Contains(localState.selected, option.Label)
						mobileMultiChoiceRow(row.Key(i), option.Label, option.Description, checked, func() {
							if idx := slices.Index(localState.selected, option.Label); idx >= 0 {
								localState.selected = slices.Delete(localState.selected, idx, idx+1)
							} else {
								localState.selected = append(localState.selected, option.Label)
							}
						})
						if preview := strings.TrimSpace(option.Preview); preview != "" {
							ui.Column(row.Key(i).Key("preview")).FillWidth().Padding(6, 10).Radius(8).Background(p.canvas).Border(1, p.line).Children(func() {
								label(row.Key(i).Key("preview-text"), preview, mobileToolTextSize, p.secondary).Font("Menlo").Selectable()
							})
						}
					}
					showCustom := localState.customOn || len(question.Options) == 0
					ui.Column(row.Key("custom-group")).FillWidth().Children(func() {
						if question.Custom && len(question.Options) != 0 {
							mobileMultiChoiceRow(row.Key("custom"), "自定义答案", "", localState.customOn, func() {
								localState.customOn = !localState.customOn
								if localState.customOn {
									localState.focusCustom = true
								} else {
									localState.customVal = ""
								}
							})
						}
						childDelta += mobileDisclosureBody(row.Key("custom-answer-body"), showCustom, func(body *ui.Context) {
							topPad := float32(0)
							if len(question.Options) != 0 {
								topPad = panelContentGap
							}
							ui.Column(body).FillWidth().Padding(topPad, 0, 0).Children(func() {
								custom := localState.customVal
								input := mobileTextArea(body.Key("answer"), &custom, "自定义答案内容").Height(68).Placeholder("输入你的答案").
									Padding(8, 10).Radius(9).Background(p.canvas).OnChange(func() { localState.customVal = custom })
								if localState.focusCustom {
									localState.focusCustom = false
									input.Focus(ui.FocusOptions{})
								}
							})
						})
					})
					combined := slices.Clone(localState.selected)
					if trimmed := strings.TrimSpace(localState.customVal); trimmed != "" && !slices.Contains(combined, trimmed) {
						combined = append(combined, trimmed)
					}
					submitText := strings.TrimSpace(strings.Join(combined, ", "))
					primaryAction(row.Key("submit"), "提交答案", func() {
						if a.model != m || !a.visibleLinkSource(parent, session) || a.sessionStop(session).pending() || a.draftSaveFailed() {
							return
						}
						input, reply, err := m.BeginQuestionReply(session.ID, session.ThreadID, item.ID, question.ID, submitText)
						if err != nil {
							m.Error = err.Error()
							a.refresh()
							return
						}
						a.deliverInput(input, "question.reply", reply, "答案未发送，填写内容已保留")
					}).KeepFocus().Disabled(!canSend || submitText == "")
					return
				}

				answer, source := m.Answers[answerKey], m.Answers[sourceKey]
				update := func(value, source string) {
					if a.model != m || !a.visibleLinkSource(parent, session) {
						return
					}
					m.Answers[answerKey], m.Answers[sourceKey] = value, source
					if source == "custom" {
						m.Answers[customKey] = value
					}
					a.save()
				}
				for i, option := range question.Options {
					option := option
					mobileChoiceRow(row.Key(i), option.Label, option.Description, source == "preset" && answer == option.Label,
						func() { update(option.Label, "preset") })
					if preview := strings.TrimSpace(option.Preview); preview != "" {
						ui.Column(row.Key(i).Key("preview")).FillWidth().Padding(6, 10).Radius(8).Background(p.canvas).Border(1, p.line).Children(func() {
							label(row.Key(i).Key("preview-text"), preview, mobileToolTextSize, p.secondary).Font("Menlo").Selectable()
						})
					}
				}
				showCustom := source == "custom" || len(question.Options) == 0
				ui.Column(row.Key("custom-group")).FillWidth().Children(func() {
					if question.Custom && len(question.Options) != 0 {
						mobileChoiceRow(row.Key("custom"), "自定义答案", "", source == "custom", func() {
							if source != "custom" {
								localState.focusCustom = true
								update(m.Answers[customKey], "custom")
							}
						})
					}
					childDelta += mobileDisclosureBody(row.Key("custom-answer-body"), showCustom, func(body *ui.Context) {
						topPad := float32(0)
						if len(question.Options) != 0 {
							topPad = panelContentGap
						}
						ui.Column(body).FillWidth().Padding(topPad, 0, 0).Children(func() {
							input := mobileTextArea(body.Key("answer"), &answer, "自定义答案内容").Height(68).Placeholder("输入你的答案").
								Padding(8, 10).Radius(9).Background(p.canvas).OnChange(func() { update(answer, "custom") })
							if localState.focusCustom {
								localState.focusCustom = false
								input.Focus(ui.FocusOptions{})
							}
						})
					})
				})
				primaryAction(row.Key("submit"), "提交答案", func() {
					if a.model != m || !a.visibleLinkSource(parent, session) || a.sessionStop(session).pending() || a.draftSaveFailed() {
						return
					}
					input, reply, err := m.BeginQuestionReply(session.ID, session.ThreadID, item.ID, question.ID, answer)
					if err != nil {
						m.Error = err.Error()
						a.refresh()
						return
					}
					a.deliverInput(input, "question.reply", reply, "答案未发送，填写内容已保留")
				}).KeepFocus().Disabled(!canSend || strings.TrimSpace(answer) == "")
				})
				return childDelta
			})
			if delta != 0 && len(list) > 0 && list[0] != nil {
				list[0].FollowAnimation = nil
			}
		}
	})
}
