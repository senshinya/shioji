package conversationui

import "shioji/internal/domain"

const (
	SessionAllowLabel = "本会话允许"
	DenyAndStopLabel  = "拒绝并停止"
	AlwaysAllowNotice = "「本会话允许」会自动通过当前会话的所有权限请求。"
)

// Keep one-time approval first and stop last. A native stop choice and an
// interrupt are mutually exclusive, even if the CLI offered cancel first.
func ApprovalChoices(r domain.PendingRequest) []domain.RequestChoice {
	if r.Kind != "approval" {
		return r.Choices
	}
	always := r.AlwaysAllowDecision()
	if always == "" && r.DenyAndStop == "" {
		return r.Choices
	}
	choices := make([]domain.RequestChoice, 0, len(r.Choices)+2)
	if always != "" {
		for _, c := range r.Choices {
			if c.ID == r.AllowOnce {
				choices = append(choices, c, domain.RequestChoice{ID: always, Label: SessionAllowLabel})
				break
			}
		}
	}
	for _, c := range r.Choices {
		if (always != "" && c.ID == r.AllowOnce) || c.ID == r.DenyAndStop {
			continue
		}
		choices = append(choices, c)
	}
	if r.DenyAndStop != "" {
		choices = append(choices, domain.RequestChoice{ID: r.DenyAndStop, Label: DenyAndStopLabel, Restriction: true})
	}
	return choices
}
