package conversationui

import "shioji/internal/domain"

const AlwaysAllowNotice = "「始终允许」会自动通过本会话的所有权限请求。"

// Keep the one-time option primary, even when the CLI puts a rule first.
func ApprovalChoices(r domain.PendingRequest) []domain.RequestChoice {
	id := r.AlwaysAllowDecision()
	if r.Kind != "approval" || id == "" {
		return r.Choices
	}
	choices := make([]domain.RequestChoice, 2, len(r.Choices)+1)
	choices[1] = domain.RequestChoice{ID: id, Label: "始终允许"}
	for _, c := range r.Choices {
		if c.ID == r.AllowOnce {
			choices[0] = c
		} else {
			choices = append(choices, c)
		}
	}
	return choices
}
