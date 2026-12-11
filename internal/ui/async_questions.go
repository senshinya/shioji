package ui

import (
	"encoding/json"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
)

type asyncQuestionOptionsKey struct{}

func (v *View) asyncQuestionMessage(t *n.Theme, item domain.Item) {
	sig := v.signals()
	m := v.Model
	session := m.SessionID
	statusOf := func(qID string) string {
		_ = sig.requestsRev.Get()
		for _, i := range v.Model.Details[session].Items {
			if i.ReplyTo == qID && (i.Status == "sent" || i.Status == "dispatching" || i.Status == "unknown") {
				return i.Status
			}
		}
		return ""
	}
	canReplyOf := func() bool {
		_ = sig.requestsRev.Get()
		return item.Final && v.Controller != nil && v.Model.CanReplyToQuestion(session, v.Model.Details[session].Session.ThreadID) && !v.sessionStopInFlight(session)
	}
	group := domain.PendingRequest{SessionID: session, ID: "async:" + item.ID, Questions: item.Questions}
	root := n.Column().Key(item.ID).Style(s.Width(s.Fill), s.Overflow(s.Clip))
	v.transcriptContentHeight(root, func() bool { return true }, true, 180*time.Millisecond, func() {
		n.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
			for i, question := range item.Questions {
				i, question := i, question
				expandedMap := map[string]bool{}
				expandedRev := n.NewSignal(uint64(0))
				card := n.Column().Key(question.ID).Style(s.Width(s.Fill), s.Gap(8), s.Padding(10, 12), s.Background(colorRaised), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Radius(requestRadius))
				card.Children(func() {
					n.DynamicOn(func() string { return statusOf(question.ID) }, func(st string) {
						switch st {
						case "sent", "dispatching", "unknown":
							n.Text(question.Text).Style(s.FontSize(13), s.FixedLineHeight(20))
							label := map[string]string{"sent": "已回答", "dispatching": "正在提交答案", "unknown": "答案待核对"}[st]
							n.Text(label).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted)).Role(n.RoleStatus)
						default:
							if question.Secret {
								n.Text(question.Text).Style(s.FontSize(13), s.FixedLineHeight(20))
								n.Text("此问题需要保密输入。请在 Agent 的原生界面回答。").
									Style(s.FontSize(12), s.TextColor(s.Palette.Warning)).Role(n.RoleStatus)
								return
							}
							page := requestPage{request: group, question: i}
							v.questionField(t, group, question, func() bool {
								_ = expandedRev.Get()
								return expandedMap[page.key()]
							})
							n.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center), s.Margin(4, 0, 0)).Children(func() {
								v.questionSelectionControls(t, page, expandedMap, expandedRev, nil)
								n.Spacer().Style(s.Grow(1))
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
									if txt := textOf(); canReplyOf() && txt != "" {
										v.sendAsyncQuestionReply(item.ID, question.ID, txt)
										v.bump(sig.requestsRev)
									}
								})
							})
						}
					})
				})
			}
		})
	})
}

func (v *View) sendAsyncQuestionReply(item, question, text string) {
	m := v.Model
	in, reply, err := m.BeginQuestionReply(m.SessionID, m.Details[m.SessionID].Session.ThreadID, item, question, text)
	if err != nil {
		m.Error = err.Error()
		return
	}
	var prepare func() error
	if v.Saver != nil {
		state, _ := v.persistenceModel().EncodeState()
		v.Saver.Queue(state)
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
		m.Accepted(in, op)
	}}) {
		m.Reject(in, "操作繁忙，请重试")
	}
}
