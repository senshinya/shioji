package domain

import "strings"

const DefaultHistoryRounds = 20
const MaxHistoryRounds = 100

// HistoryQuery addresses device-owned display history, never harness context.
// Before and After are exclusive; AroundID starts a window at a stable item.
type HistoryQuery struct {
	Generation  string `json:"generation,omitempty"`
	SessionID   string `json:"sessionId"`
	ThreadID    string `json:"threadId,omitempty"`
	Before      int64  `json:"before,omitempty"`
	After       int64  `json:"after,omitempty"`
	AroundID    string `json:"aroundId,omitempty"`
	Limit       int    `json:"limit,omitempty"`
	Rounds      int    `json:"rounds,omitempty"`
	WindowFirst int64  `json:"windowFirst,omitempty"`
	WindowLast  int64  `json:"windowLast,omitempty"`
	TailFirst   bool   `json:"tailFirst,omitempty"`
	SummaryOnly bool   `json:"summaryOnly,omitempty"`
}

type HistoryWindow struct {
	LiveSequence int64              `json:"-"`
	WindowFirst  int64              `json:"windowFirst,omitempty"`
	WindowLast   int64              `json:"windowLast,omitempty"`
	SummaryDirty int64              `json:"-"`
	First        int64              `json:"first"`
	Last         int64              `json:"last"`
	Older        bool               `json:"older"`
	Newer        bool               `json:"newer"`
	ContextID    string             `json:"contextId,omitempty"`
	Invalidated  bool               `json:"invalidated,omitempty"`
	Groups       []HistoryToolGroup `json:"groups,omitempty"`
}

type HistoryToolGroup struct {
	ID     string `json:"id"`
	TurnID string `json:"turnId,omitempty"`
	First  int64  `json:"first"`
	Last   int64  `json:"last"`
	Count  int    `json:"count"`
	Issues int    `json:"issues"`
}

type HistoryPrompt struct {
	ID     string `json:"id"`
	TurnID string `json:"turnId,omitempty"`
	Order  int64  `json:"order"`
	Text   string `json:"text"`
}

type HistoryOutline struct {
	SessionID string          `json:"sessionId"`
	ThreadID  string          `json:"threadId,omitempty"`
	Prompts   []HistoryPrompt `json:"prompts"`
	Older     bool            `json:"older"`
	Sequence  int64           `json:"sequence"`
}

type HistorySearchQuery struct {
	HistoryQuery
	Query string `json:"query"`
}
type HistoryMatch struct {
	ID    string `json:"id"`
	Kind  string `json:"kind,omitempty"`
	Order int64  `json:"order"`
	Count int    `json:"count"`
	Start int    `json:"start"`
	End   int    `json:"end"`
}
type HistoryMatches struct {
	Revision  int64          `json:"revision"`
	SessionID string         `json:"sessionId"`
	ThreadID  string         `json:"threadId,omitempty"`
	Query     string         `json:"query"`
	Matches   []HistoryMatch `json:"matches"`
	More      bool           `json:"more"`
	Sequence  int64          `json:"sequence"`
}

// ReasoningSummary identifies the public reasoning rows in conversation history.
func ReasoningSummary(item Item) bool {
	return item.Kind == "reasoning" || item.Kind == "activity" && item.Presentation == "reasoning"
}

// ContextCompaction identifies context-compaction status items in conversation history.
func ContextCompaction(item Item) bool {
	return item.Kind == "activity" && item.Presentation == "compaction"
}

// ToolGroupMember identifies items that can appear inside an active tool group:
// tool calls, contiguous public reasoning summaries, and automatic context
// compaction items from the same turn (including leading items immediately
// before the first tool call). Spacers can occur between members without
// becoming visible rows or adding to the call count.
func ToolGroupMember(item Item) bool {
	return item.Kind == "tool" || ReasoningSummary(item) || ContextCompaction(item)
}

const (
	AutomaticApprovalPresentation  = "automatic-approval"
	browserCompleteDirectivePrefix = "::browser-complete{"
)

// BrowserCompleteDirective reports whether text is a standalone browser
// activity completion marker (::browser-complete{title="..."}).
func BrowserCompleteDirective(text string) bool {
	trimmed := strings.TrimSpace(text)
	if !strings.HasPrefix(trimmed, browserCompleteDirectivePrefix) {
		return false
	}
	rest := trimmed[len(browserCompleteDirectivePrefix):]
	var quote byte
	escaped := false
	for i := 0; i < len(rest); i++ {
		c := rest[i]
		if c == '\n' || c == '\r' {
			return false
		}
		if quote != 0 {
			if escaped {
				escaped = false
				continue
			}
			if c == '\\' {
				escaped = true
				continue
			}
			if c == quote {
				quote = 0
			}
			continue
		}
		if c == '"' || c == '\'' {
			quote = c
			continue
		}
		if c == '}' {
			return i == len(rest)-1
		}
	}
	return false
}

// HookNotice identifies standalone lifecycle notices and context added by
// hooks. Older workers recorded injected context as a generic activity.
func HookNotice(item Item) bool {
	return item.SystemNotice != nil && item.SystemNotice.Category == "hook" ||
		item.Presentation == "hook-context" ||
		item.Kind == "activity" && item.Presentation == "context" && item.SystemNotice == nil && item.Name == "已补充工作区上下文"
}

// HiddenNotice also covers routine MCP startup rows saved by older workers
// and terminal updates that clear a previously visible startup warning.
func HiddenNotice(item Item) bool {
	return HookNotice(item) ||
		item.SystemNotice != nil && item.SystemNotice.Category == "mcp_startup" && item.Status != "failed"
}

// HistorySpacer reports invisible records that do not split a tool group.
func HistorySpacer(item Item) bool {
	if HiddenNotice(item) {
		return true
	}
	if item.PlanProposal != nil || item.SystemNotice != nil || item.AutoApprovalReview != nil || item.McpApp != nil {
		return false
	}
	return item.Kind == "assistant" && !item.Truncated && (strings.TrimSpace(item.Text) == "" || BrowserCompleteDirective(item.Text)) && len(item.Questions) == 0 && len(item.Attachments) == 0 && len(item.Parts) == 0 ||
		ReasoningSummary(item) && emptyReasoningSummary(item) ||
		item.Kind == "request_result" && len(item.Parts) == 0 && item.WorkID == "" ||
		item.Kind == "request" && item.Presentation == AutomaticApprovalPresentation ||
		InlineRequestResultAnchor(item) != ""
}

func emptyReasoningSummary(item Item) bool {
	if item.Truncated || strings.TrimSpace(item.Text) != "" || len(item.Files) != 0 || len(item.Agents) != 0 {
		return false
	}
	for _, part := range item.Parts {
		if part.Attachment != nil || strings.TrimSpace(part.Text) != "" {
			return false
		}
	}
	return true
}

func HasInlineRequestReceipt(kind string) bool {
	return kind == "questions" || kind == "approval" || kind == "permissions"
}

// InlineRequestResultAnchor links a journal receipt to its original history row.
func InlineRequestResultAnchor(item Item) string {
	if item.Kind == "request_result" && HasInlineRequestReceipt(item.Presentation) {
		if id, ok := strings.CutPrefix(item.ID, "request-result:"); ok && id != "" {
			return "request:" + id
		}
	}
	return ""
}
