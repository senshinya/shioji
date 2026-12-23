package domain

import "slices"

// HistoryChange pins an explicit, device-owned conversation boundary.
type HistoryChange struct {
	RequestPromptSuggestion bool `json:"requestPromptSuggestion,omitempty"`

	References  *HistoryReferences `json:"references,omitempty"`
	OperationID string             `json:"operationId"`
	SessionID   string             `json:"sessionId"`
	Revision    int64              `json:"revision"`
	TurnID      string             `json:"turnId,omitempty"`
	ItemID      string             `json:"itemId,omitempty"`
	Restart     bool               `json:"restart"`
	Text        string             `json:"text,omitempty"`
	Config      RunConfig          `json:"config"`
}

type HistoryOperation struct {
	KeepOrder  int64         `json:"keepOrder"`
	ID         string        `json:"id"`
	Input      HistoryChange `json:"input"`
	Source     Session       `json:"source"`
	Session    Session       `json:"session"`
	TurnID     string        `json:"turnId"`
	ThreadID   string        `json:"threadId,omitempty"`
	State      HistoryPhase  `json:"state"`
	Error      string        `json:"error,omitempty"`
	Submission Submission    `json:"submission"`
}

// A nil References preserves legacy history-edit behavior. An explicit empty
// object removes all references; source IDs retain their owning-device scope.
type HistoryReferences struct {
	Attachments        []Attachment        `json:"attachments,omitempty"`
	Skills             []SkillReference    `json:"skills,omitempty"`
	ReferencePositions []ReferencePosition `json:"referencePositions,omitempty"`
}

func (a HistoryChange) Equal(b HistoryChange) bool {
	left, right := a.References, b.References
	a.References, b.References = nil, nil
	if a != b || (left == nil) != (right == nil) {
		return false
	}
	return left == nil || slices.Equal(left.Attachments, right.Attachments) && slices.Equal(left.Skills, right.Skills) && slices.Equal(left.ReferencePositions, right.ReferencePositions)
}

// LatestCompactionOrder returns the highest turn order at which a completed
// compaction occurred in this session, combining store metadata and loaded items.
func (d SessionDetail) LatestCompactionOrder() int64 {
	cutoff := d.CompactedThrough
	var turnOrders map[string]int64
	for _, turn := range d.Turns {
		if turn.Presentation == "compaction" && turn.Status == ExecutionCompleted && turn.Order > cutoff {
			cutoff = turn.Order
		}
	}
	for _, item := range d.Items {
		if item.Kind == "activity" && item.Presentation == "compaction" && item.Status == string(ExecutionCompleted) && item.TurnID != "" {
			if turnOrders == nil {
				turnOrders = make(map[string]int64, len(d.Turns))
				for _, turn := range d.Turns {
					turnOrders[turn.ID] = turn.Order
				}
			}
			if order := turnOrders[item.TurnID]; order > cutoff {
				cutoff = order
			}
		}
	}
	return cutoff
}

// ForkTurnRestriction returns the user-facing reason when a specific turn
// cannot be forked, or "" when the turn itself is eligible.
func (d SessionDetail) ForkTurnRestriction(turn Turn, caps HarnessCapabilities) string {
	if turn.ID == "" || turn.Presentation == "compaction" {
		return "此轮次无法分叉"
	}
	if turn.Status != ExecutionCompleted {
		return "仅已完成的轮次支持分叉"
	}
	if caps.CompactionTruncatesHistory && !caps.PortableFork {
		crossHarness := caps.AcceptsHandoff && d.Session.HarnessID != "" && turn.HarnessID != "" && turn.HarnessID != d.Session.HarnessID
		if !crossHarness {
			if cutoff := d.LatestCompactionOrder(); cutoff > 0 && turn.Order <= cutoff {
				return "上下文压缩前的轮次无法分叉"
			}
		}
	}
	return ""
}

// CanForkSession reports whether the loaded tail of a session contains at least
// one turn eligible for Fork. When the latest tail is not loaded yet, it returns
// true so menus do not prematurely block unopened sessions.
func (d SessionDetail) CanForkSession(caps HarnessCapabilities) bool {
	if !caps.Fork {
		return false
	}
	if !d.HasLoadedHistory() || d.History != nil && d.History.Newer {
		return true
	}
	for _, turn := range d.Turns {
		if d.ForkTurnRestriction(turn, caps) == "" {
			return true
		}
	}
	return false
}

// EditItemRestriction returns the user-facing reason when a user message cannot
// be edited and restarted, or "" when the message is structurally eligible.
func (d SessionDetail) EditItemRestriction(item Item, caps HarnessCapabilities) string {
	if item.Kind != "user" || item.Status != "sent" || item.TurnID == "" {
		return "这条消息尚不能修改"
	}
	if d.Session.Archived {
		return "已归档的会话无法修改历史消息"
	}
	if !caps.Restart {
		return "当前 Agent 不支持修改历史消息"
	}
	for _, earlier := range d.Items {
		if earlier.Kind == "user" && earlier.TurnID == item.TurnID && earlier.Order < item.Order {
			return "轮次内的追加消息暂不能单独重开"
		}
	}
	for _, turn := range d.Turns {
		if turn.ID != item.TurnID {
			continue
		}
		if turn.HarnessID != "" && d.Session.HarnessID != "" && turn.HarnessID != d.Session.HarnessID {
			return "其他 Agent 产生的消息暂不能修改并重新开始"
		}
		if caps.CompactionTruncatesHistory {
			if cutoff := d.LatestCompactionOrder(); cutoff > 0 && turn.Order <= cutoff {
				return "上下文压缩前的消息无法修改并重新开始"
			}
		}
		break
	}
	return ""
}
