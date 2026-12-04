package domain

import (
	"fmt"
	"strings"
	"time"
)

const (
	HandoffModeFull  = "full"
	HandoffModeDelta = "delta"
)

// ContextHandoff is the harness-neutral cross-agent context payload pushed on
// the first turn after switching a session to another harness.
type ContextHandoff struct {
	Mode          string         `json:"mode"` // "full" | "delta"
	FromHarnessID string         `json:"fromHarnessId,omitempty"`
	FromHarness   string         `json:"fromHarness,omitempty"`
	ToHarnessID   string         `json:"toHarnessId,omitempty"`
	Entries       []HandoffEntry `json:"entries,omitempty"`
	ChangedFiles  []string       `json:"changedFiles,omitempty"`
	LatestPlan    *Plan          `json:"latestPlan,omitempty"`
	OmittedTurns  int            `json:"omittedTurns,omitempty"`
	MaxTurnOrder  int64          `json:"maxTurnOrder,omitempty"`
	HistoryTools  bool           `json:"historyTools,omitempty"`
}

type HandoffEntry struct {
	TurnOrder int64    `json:"turnOrder,omitempty"`
	HarnessID string   `json:"harnessId,omitempty"`
	Role      string   `json:"role"` // "user" | "assistant"
	Text      string   `json:"text"`
	Tools     []string `json:"tools,omitempty"`
}

func (h ContextHandoff) Empty() bool {
	return len(h.Entries) == 0 && len(h.ChangedFiles) == 0 && (h.LatestPlan == nil || len(h.LatestPlan.Steps) == 0) && h.OmittedTurns == 0
}

// FormatText renders a compact, provider-neutral handoff block suitable for
// injection ahead of the user's new prompt across harnesses.
func (h ContextHandoff) FormatText() string {
	if h.Empty() {
		return ""
	}
	mode := h.Mode
	if mode == "" {
		mode = HandoffModeFull
	}
	var b strings.Builder
	b.WriteString("<shioji_context_handoff mode=\"")
	b.WriteString(mode)
	b.WriteString("\"")
	if h.FromHarness != "" {
		b.WriteString(" from=\"")
		b.WriteString(h.FromHarness)
		b.WriteString("\"")
	} else if h.FromHarnessID != "" {
		b.WriteString(" from=\"")
		b.WriteString(h.FromHarnessID)
		b.WriteString("\"")
	}
	b.WriteString(">\n")
	if mode == HandoffModeDelta {
		b.WriteString("This session was temporarily handled by another agent and has now returned to you. Below are only the new turns that occurred while you were away:\n")
	} else {
		b.WriteString("This conversation is continuing from another agent in the same Shioji session. Below is the prior conversation context:\n")
	}
	if h.OmittedTurns > 0 {
		fmt.Fprintf(&b, "[%d earlier turns omitted from inline summary]\n", h.OmittedTurns)
	}
	for _, entry := range h.Entries {
		role := "Assistant"
		if entry.Role == "user" {
			role = "User"
		}
		if entry.TurnOrder > 0 {
			if entry.HarnessID != "" && entry.Role != "user" {
				fmt.Fprintf(&b, "\n[Turn %d · %s (%s)]\n", entry.TurnOrder, role, entry.HarnessID)
			} else {
				fmt.Fprintf(&b, "\n[Turn %d · %s]\n", entry.TurnOrder, role)
			}
		} else {
			fmt.Fprintf(&b, "\n[%s]\n", role)
		}
		if len(entry.Tools) > 0 {
			b.WriteString("Tools: ")
			b.WriteString(strings.Join(entry.Tools, "; "))
			b.WriteByte('\n')
		}
		if entry.Text != "" {
			b.WriteString(entry.Text)
			b.WriteByte('\n')
		}
	}
	if len(h.ChangedFiles) > 0 {
		b.WriteString("\n[Modified Files]\n")
		for _, f := range h.ChangedFiles {
			b.WriteString("- ")
			b.WriteString(f)
			b.WriteByte('\n')
		}
	}
	if h.LatestPlan != nil && len(h.LatestPlan.Steps) > 0 {
		b.WriteString("\n[Latest Plan]\n")
		if h.LatestPlan.Explanation != "" {
			b.WriteString(h.LatestPlan.Explanation)
			b.WriteByte('\n')
		}
		for _, step := range h.LatestPlan.Steps {
			fmt.Fprintf(&b, "- [%s] %s\n", step.Status, step.Text)
		}
	}
	if h.HistoryTools {
		b.WriteString("\n[History Tools Available]\n")
		b.WriteString("Read-only tools `shioji_history_list`, `shioji_history_search`, and `shioji_history_read` are available if you need full details, omitted turns, or tool outputs from earlier turns in this session.\n")
	}
	b.WriteString("</shioji_context_handoff>")
	return b.String()
}

// SessionHarnessBinding records a native thread owned by a specific harness in
// a multi-harness session so switching back can resume with a delta handoff.
type SessionHarnessBinding struct {
	SessionID           string    `json:"sessionId"`
	HarnessID           string    `json:"harnessId"`
	ThreadID            string    `json:"threadId"`
	LastSyncedTurnOrder int64     `json:"lastSyncedTurnOrder"`
	Invalidated         bool      `json:"invalidated,omitempty"`
	UpdatedAt           time.Time `json:"updatedAt"`
}

// Read-only session history query contracts shared across store, harness
// StartOptions, and concrete adapters without coupling adapters to SQLite.
type SessionHistoryListQuery struct {
	AfterOrder   int64 `json:"afterOrder,omitempty"`
	Limit        int   `json:"limit,omitempty"`
	MaxTurnOrder int64 `json:"maxTurnOrder,omitempty"`
}

type SessionHistoryTurnSummary struct {
	Order            int64          `json:"order"`
	TurnID           string         `json:"turnId"`
	HarnessID        string         `json:"harnessId,omitempty"`
	Status           ExecutionState `json:"status,omitempty"`
	UserPreview      string         `json:"userPreview,omitempty"`
	AssistantPreview string         `json:"assistantPreview,omitempty"`
	ToolCount        int            `json:"toolCount,omitempty"`
	ItemCount        int            `json:"itemCount,omitempty"`
}

type SessionHistorySearchQuery struct {
	Query        string `json:"query"`
	Limit        int    `json:"limit,omitempty"`
	MaxTurnOrder int64  `json:"maxTurnOrder,omitempty"`
}

type SessionHistorySearchHit struct {
	TurnOrder int64  `json:"turnOrder"`
	TurnID    string `json:"turnId"`
	HarnessID string `json:"harnessId,omitempty"`
	Kind      string `json:"kind"`
	ItemID    string `json:"itemId"`
	Name      string `json:"name,omitempty"`
	Snippet   string `json:"snippet"`
}

type SessionHistoryReadQuery struct {
	TurnOrder         int64 `json:"turnOrder"`
	IncludeToolOutput bool  `json:"includeToolOutput,omitempty"`
	MaxBytes          int   `json:"maxBytes,omitempty"`
	MaxTurnOrder      int64 `json:"maxTurnOrder,omitempty"`
}

type SessionHistoryTurnDetail struct {
	Order     int64                      `json:"order"`
	TurnID    string                     `json:"turnId"`
	HarnessID string                     `json:"harnessId,omitempty"`
	Status    ExecutionState             `json:"status,omitempty"`
	Items     []SessionHistoryItemDetail `json:"items,omitempty"`
	Truncated bool                       `json:"truncated,omitempty"`
}

type SessionHistoryItemDetail struct {
	ID      string   `json:"id"`
	Kind    string   `json:"kind"`
	Name    string   `json:"name,omitempty"`
	Text    string   `json:"text,omitempty"`
	Status  string   `json:"status,omitempty"`
	Summary string   `json:"summary,omitempty"`
	Files   []string `json:"files,omitempty"`
}

// HistoryReader provides session-scoped read-only access to persisted turns.
type HistoryReader interface {
	ListTurns(q SessionHistoryListQuery) ([]SessionHistoryTurnSummary, error)
	SearchHistory(q SessionHistorySearchQuery) ([]SessionHistorySearchHit, error)
	ReadTurn(q SessionHistoryReadQuery) (SessionHistoryTurnDetail, error)
}
