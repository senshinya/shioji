package conversationui

import "shioji/internal/domain"

// FormFieldTitle removes the duplicated prompt from alternate answer labels
// sent by older workers.
func FormFieldTitle(fields []domain.FormField, index int) string {
	field := fields[index]
	if index > 0 && field.Type == "string" && len(field.Options) == 0 {
		previous := fields[index-1]
		if len(previous.Options) > 0 && field.Title == "其他答案 · "+previous.Title {
			return "其他答案"
		}
	}
	return field.Title
}
