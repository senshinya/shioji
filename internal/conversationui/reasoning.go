package conversationui

import (
	"strings"
	"unicode"

	"shioji/internal/domain"
)

// ThinkingIconPath is shared by the native tool timelines.
const ThinkingIconPath = "M10 6.37C9.44 4.94 8.23 3.95 6.93 3.95C5.26 3.95 4.23 5.27 4.33 7.14C2.75 7.91 2.56 10.88 4.05 11.98C3.86 14.18 5.35 16.05 7.21 16.05C8.42 16.05 9.35 15.5 10 14.29C10.65 15.5 11.58 16.05 12.79 16.05C14.65 16.05 16.14 14.18 15.95 11.98C17.44 10.88 17.25 7.91 15.67 7.14C15.77 5.27 14.74 3.95 13.07 3.95C11.77 3.95 10.56 4.94 10 6.37V14.29M4.33 7.14c1.21-0.11 2.23 0.77 2.42 1.98M15.67 7.14c-1.21-0.11-2.23 0.77-2.42 1.98M4.05 11.98c1.21 0.44 2.23-0.11 2.7-1.1M15.95 11.98c-1.21 0.44-2.23-0.11-2.7-1.1"

// ReasoningSummaryText reads both streamed summary text and structured
// summary paragraphs. It leaves the journal text available for search.
func ReasoningSummaryText(item domain.Item) string {
	paragraphs := make([]string, 0, 1+len(item.Parts))
	if text := trimTrailingLineBreaks(item.Text); strings.TrimSpace(text) != "" {
		paragraphs = append(paragraphs, text)
	}
	for _, part := range item.Parts {
		if part.Attachment == nil {
			if text := trimTrailingLineBreaks(part.Text); strings.TrimSpace(text) != "" {
				paragraphs = append(paragraphs, text)
			}
		}
	}
	if item.Truncated {
		paragraphs = append(paragraphs, "内容过长，已截断显示")
	}
	return strings.Join(paragraphs, "\n\n")
}

// ReasoningForDisplay drops trailing line breaks from each rendered summary
// block while leaving the recorded text and its interior line breaks intact.
func ReasoningForDisplay(item domain.Item) domain.Item {
	if !domain.ReasoningSummary(item) {
		return item
	}
	item.Text = trimTrailingLineBreaks(item.Text)
	if len(item.Parts) == 0 {
		return item
	}
	parts := make([]domain.ContentPart, 0, len(item.Parts))
	for _, part := range item.Parts {
		if part.Attachment == nil && (part.Kind == "text" || part.Kind == "") {
			part.Text = trimTrailingLineBreaks(part.Text)
			if part.Text == "" && part.Label == "" {
				continue
			}
		}
		parts = append(parts, part)
	}
	item.Parts = parts
	return item
}

func trimTrailingLineBreaks(text string) string {
	content := strings.TrimRightFunc(text, unicode.IsSpace)
	if content == "" {
		return ""
	}
	lineBreak := strings.IndexAny(text[len(content):], "\r\n")
	if lineBreak < 0 {
		return text
	}
	return text[:len(content)+lineBreak]
}
