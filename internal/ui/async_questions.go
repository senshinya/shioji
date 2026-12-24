package ui

import (
	"encoding/json"
	"strings"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/conversationui"
	"shioji/internal/domain"
)

type asyncQuestionOptionsKey struct{}

func (v *View) asyncQuestionMessage(t *n.Theme, item domain.Item) {
	c := n.Current()
	sig := v.signals()
	m := v.Model
	sessionID := m.SessionID
	statusOf := func(qID string) string {
		_ = sig.requestsRev.Get()
		_ = v.transcriptRev(sessionID).Get()
		statuses := v.asyncAnswers.Statuses(v.Model.Details[sessionID].Items, v.Model, sessionID, true)
		return statuses[qID]
	}
	canReplyOf := func() bool {
		_ = sig.requestsRev.Get()
		_ = v.transcriptRev(sessionID).Get()
		sess := v.Model.Details[sessionID].Session
		return item.Final && v.Controller != nil && v.Model.CanReplyToQuestion(sess.ID, sess.ThreadID) && !v.sessionStopInFlight(sess.ID)
	}
	entering := false
	if stream := v.replyStreams[item.ID]; stream != nil {
		entering = stream.questions.TakeEntrance()
	}
	group := domain.PendingRequest{SessionID: sessionID, ID: "async:" + item.ID, Questions: item.Questions}
	n.Column().Key(item.ID).Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
		for i, question := range item.Questions {
			i, question := i, question
			expandedMap := map[string]bool{}
			expandedRev := n.NewSignal(uint64(0))
			var source conversationui.AsyncAnswerSource
			v.asyncQuestionCard(question.ID, entering, func() {
				v.questionPrompt(t, question)
				conversationui.AsyncQuestionBody(func() string {
					return statusOf(question.ID)
				}, func(outgoing bool) {
					if question.Secret {
						n.Text("此问题需要保密输入。请在 Agent 的原生界面回答。").
							Style(s.FontSize(12), s.TextColor(s.Palette.Warning)).Role(n.RoleStatus)
						return
					}
					page := requestPage{request: group, question: i}
					n.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
						v.questionChoices(t, group, question, func() bool {
							_ = expandedRev.Get()
							return expandedMap[page.key()]
						}, func(label string, control n.Element) {
							if outgoing && v.asyncAnswers.MovingOption(item.ID, question.ID, label) {
								control.Style(s.Invisible(true))
							} else if !outgoing {
								theme := n.Untrack(c.Theme)
								source.Track(control, label, theme.Resolve(colorRaised).Mix(theme.Text, .07), 4)
							}
						})
						n.Row().Style(s.Width(s.Fill), s.Height(processingPanelActionHeight), s.Gap(8), s.Align(s.Center), s.Margin(4, 0, 0)).Children(func() {
							// Keep the same space beside Submit before and after the first choice.
							status := v.questionSelectionControls(t, page, expandedMap, expandedRev, nil)
							questionStatusText(status).Style(s.Basis(0), s.Grow(1), s.Height(18)).
								AccessHidden(func() bool { return status() == "" })
							textOf := func() string {
								_ = sig.requestsRev.Get()
								return strings.TrimSpace(strings.Join(v.questionValues(group, question), ", "))
							}
							controlFeedback(
								n.PrimaryButton("提交答案").Key("submit-answer").
									Style(s.Radius(requestRadius), s.Height(processingPanelActionHeight), s.FontSize(12)).
									Disabled(func() bool { return !canReplyOf() || textOf() == "" }),
								requestRadius,
								true,
							).OnClick(func() {
								if txt := n.Untrack(textOf); n.Untrack(canReplyOf) && txt != "" {
									sess := v.Model.Details[sessionID].Session
									v.sendAsyncQuestionReply(c, sess, item.ID, question.ID, txt, source)
									v.bump(sig.requestsRev)
									v.bump(v.transcriptRev(sessionID))
								}
							})
						})
					})
				}, func(st string) {
					label := map[string]string{"sent": "已回答", "dispatching": "正在提交答案", "unknown": "答案待核对"}[st]
					n.Text(label).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted)).Role(n.RoleStatus)
				})
			})
		}
	})
}

func (v *View) asyncQuestionCard(id string, entering bool, build func()) {
	n.Column().Key(id).Style(
		s.Width(s.Fill),
		s.Background(colorRaised),
		s.BorderWidth(1),
		s.BorderColor(s.Palette.Border),
		s.Radius(requestRadius),
		s.Overflow(s.Clip),
	).Children(func() {
		// Measure only the content so the border occupies the same space
		// in natural layout and when the animated height takes over.
		body := n.Column().Style(s.Width(s.Fill))
		v.transcriptContentHeight(body, func() bool { return true }, !entering, conversationui.AsyncQuestionCollapse, func() {
			conversationui.InlineQuestionBody(entering).Style(s.Width(s.Fill), s.Gap(8), s.Padding(10, 12)).Children(build)
		})
	})
}

func (v *View) sendAsyncQuestionReply(c *n.Context, session domain.Session, item, question, text string, origin conversationui.AsyncAnswerSource) {
	m := v.Model
	in, reply, err := m.BeginQuestionReply(session.ID, session.ThreadID, item, question, text)
	if err != nil {
		m.Error = err.Error()
		return
	}
	v.dismissSubmissionFailure(question)
	v.asyncAnswers.Begin(c, m, session, in, origin)
	var prepare func() error
	if v.Saver != nil {
		state, _ := v.persistenceModel().EncodeState()
		v.Saver.QueueEncoded(state)
		prepare = v.Saver.FlushLatest
	}
	if !v.do(app.Job{Prepare: prepare, Method: "question.reply", Input: reply, Apply: func(m *app.Model, data json.RawMessage, err error) {
		var op domain.Operation
		if err == nil {
			err = json.Unmarshal(data, &op)
		}
		if err != nil {
			m.SubmissionError(in, err)
			return
		}
		v.asyncAnswers.Receipt(op)
		m.Accepted(in, op)
	}}) {
		m.Reject(in, "操作繁忙，请重试")
	}
}
