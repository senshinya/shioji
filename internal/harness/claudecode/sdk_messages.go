package claudecode

import (
	"encoding/json"
	"slices"
	"strings"

	"shioji/internal/domain"
)

// SDKMessage is a tagged union. In particular, a user/assistant message is
// an object and a system permission notice's message is a string.
func (f *frame) UnmarshalJSON(data []byte) error {
	var kind struct{ Type, Subtype string }
	if err := json.Unmarshal(data, &kind); err != nil {
		return err
	}
	*f = frame{Type: kind.Type, Subtype: kind.Subtype}
	switch kind.Type {
	case "system":
		switch kind.Subtype {
		case "compact_boundary", "local_command_output", "permission_denied", "status",
			"api_retry", "model_refusal_fallback", "informational", "session_writes_lost",
			"task_started", "task_updated", "task_progress", "task_notification":
		default:
			return nil
		}
	case "assistant", "user", "stream_event", "result", "rate_limit_event", "prompt_suggestion",
		"ready", "context_usage", "approval", "approval_applied", "approval_cancelled",
		"command_lifecycle", "input_refused", "interrupt_applied", "mcp_status", "work_stopped", "usage_result":
	default:
		return nil
	}
	type fields frame
	wire := struct {
		*fields
		Message json.RawMessage `json:"message"`
		Content json.RawMessage `json:"content"`
	}{fields: (*fields)(f)}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	if len(wire.Message) != 0 {
		switch {
		case f.Type == "assistant" || f.Type == "user":
			var meta struct{ Model string }
			_ = json.Unmarshal(wire.Message, &meta)
			f.MessageModel = meta.Model
			return json.Unmarshal(wire.Message, &f.Message)
		case f.Type == "system" && f.Subtype == "permission_denied":
			return json.Unmarshal(wire.Message, &f.DenialMessage)
		}
	}
	if f.Type == "system" && f.Subtype == "model_refusal_fallback" && f.UserMessageUUID == "" {
		f.UserMessageUUID = f.RefusedUserMessageUUID
	}
	if f.Type == "system" && (f.Subtype == "local_command_output" || f.Subtype == "model_refusal_fallback" || f.Subtype == "informational") && len(wire.Content) != 0 {
		return json.Unmarshal(wire.Content, &f.CommandOutput)
	}
	return nil
}

func (r *runtime) settlePermissionDenials(t *activeTurn, in frame) error {
	for _, denial := range in.PermissionDenials {
		if t.denials == nil {
			t.denials = make(map[string]string)
		}
		if _, observed := t.denials[denial.ToolUseID]; !observed {
			t.denials[denial.ToolUseID] = ""
		}
	}
	for nativeID, message := range t.denials {
		item := t.items[t.tools[nativeID]]
		if item.ID == "" || item.Final {
			continue
		}
		if message == "" {
			message = "Claude Code 拒绝了此工具调用"
		}
		item.Status, item.Final = "failed", true
		item.Parts = []domain.ContentPart{{Kind: "text", Text: boundedText(r.redact(message), 12<<10)}}
		if err := r.item(t, item, false); err != nil {
			return err
		}
	}
	return nil
}

type lateToolTurn struct {
	thread   string
	inputs   []string
	tools    map[string]domain.Item
	detached map[string]bool
}

func (r *runtime) rememberUnsettledTools(t *activeTurn) {
	var tools map[string]domain.Item
	for nativeID, id := range t.tools {
		item := t.items[id]
		if item.Status == "unknown" || item.Status == "interrupted" {
			if tools == nil {
				tools = make(map[string]domain.Item)
			}
			tools[nativeID] = item
		}
	}
	if len(tools) == 0 {
		return
	}
	inputs := []string{t.uuid}
	for uuid := range t.acceptedSteer {
		inputs = append(inputs, uuid)
	}
	r.lateToolTurns = append(r.lateToolTurns, lateToolTurn{
		thread: r.session.ThreadID, inputs: inputs, tools: tools, detached: t.detachedTools,
	})
}

func (r *runtime) observeToolResults(t *activeTurn, in frame) error {
	sidecar := singleToolResultSidecar(in.Message.Content, in.ToolUseResult)
	detaches := sidecarDetachesTool(sidecar)
	for _, block := range in.Message.Content {
		if block.Type != "tool_result" || block.ToolUseID == "" {
			continue
		}
		if in.Type == "user" && !block.IsError {
			if err := r.observeBackgroundOutputReceipt(t, in, block, sidecar); err != nil {
				return err
			}
		}
		if r.hasTaskCall(block.ToolUseID) {
			if err := r.observeTaskToolResult(t, "", block, sidecar, detaches); err != nil {
				return err
			}
			continue
		}
		if t != nil && t.ownsFrame(in) {
			if item, ok := t.items[t.tools[block.ToolUseID]]; ok {
				if !item.Final {
					if detaches {
						if t.detachedTools == nil {
							t.detachedTools = make(map[string]bool)
						}
						t.detachedTools[block.ToolUseID] = true
						continue
					}
					if err := r.item(t, r.completeTool(item, block, sidecar), false); err != nil {
						return err
					}
					delete(t.detachedTools, block.ToolUseID)
				}
				continue
			}
		}
		if detaches {
			continue
		}
		for i := len(r.lateToolTurns) - 1; i >= 0; i-- {
			owner := &r.lateToolTurns[i]
			item, ok := owner.tools[block.ToolUseID]
			if !ok || owner.thread != r.session.ThreadID || !owner.detached[block.ToolUseID] &&
				!in.matchesInput(func(id string) bool { return id != "" && slices.Contains(owner.inputs, id) }) {
				continue
			}
			item = r.redactItem(r.completeTool(item, block, sidecar))
			if err := r.emit(domain.Event{Type: "item.upsert", Item: &item}); err != nil {
				return err
			}
			delete(owner.tools, block.ToolUseID)
			if len(owner.tools) == 0 {
				r.lateToolTurns = slices.Delete(r.lateToolTurns, i, i+1)
			}
			break
		}
	}
	return nil
}

func (r *runtime) replyText(t *activeTurn, source, text string) error {
	if strings.TrimSpace(text) == "" || t.turn.Presentation == "compaction" {
		return nil
	}
	return r.item(t, domain.Item{ID: t.turn.ID + ":" + source, TurnID: t.turn.ID, Kind: "assistant",
		Text: text, Status: "completed", Final: true}, false)
}

func (t *activeTurn) hasReply() bool {
	for _, item := range t.items {
		if item.Kind == "assistant" && strings.TrimSpace(item.Text) != "" {
			return true
		}
	}
	return false
}

func terminalFailure(in frame, assistantCode string) string {
	switch {
	case in.APIErrorStatus == 429:
		return "rate_limit"
	case in.APIErrorStatus == 529:
		return "overloaded"
	case assistantCode != "":
		return assistantCode
	}
	switch in.TerminalReason {
	case "blocking_limit", "rapid_refill_breaker", "prompt_too_long", "image_error", "model_error", "api_error",
		"malformed_tool_use_exhausted", "budget_exhausted", "structured_output_retry_exhausted",
		"tool_deferred_unavailable", "turn_setup_failed", "max_turns":
		return in.TerminalReason
	default:
		return ""
	}
}

func (r *runtime) systemNotice(t *activeTurn, in frame) error {
	if r.title || in.IsReplay || in.SessionID == "" || in.UUID == "" {
		return nil
	}
	id := t.turn.ID + ":notice:" + in.UUID
	if _, exists := t.items[id]; exists {
		return nil
	}
	text := boundedText(r.redact(strings.TrimSpace(in.CommandOutput)), 4096)
	notice := &domain.SystemNotice{Category: "informational", Level: "info", Title: text}
	switch in.Subtype {
	case "model_refusal_fallback":
		from, to := strings.TrimSpace(in.OriginalModel), strings.TrimSpace(in.FallbackModel)
		if from == "" || to == "" || from == to || len(from) > 128 || len(to) > 128 || strings.ContainsAny(from+to, "\r\n\x00") || in.Direction == "revert" {
			return nil
		}
		label := "本次回复切换模型"
		if in.Scope != "local" {
			if in.Scope != "" && in.Scope != "session" || in.ParentToolUseID != "" || in.AgentID != "" {
				return nil
			}
			label = "会话模型已切换"
			t.model = r.redact(to)
		}
		notice.Category, notice.Level = "model_rerouted", "info"
		notice.Title = r.redact(label + " · " + from + " → " + to)
		notice.Detail = text
	case "informational":
		if text == "" || in.Level == "info" && !in.PreventContinuation || in.Level == "notice" && strings.HasPrefix(text, "Stop says: ") && !in.PreventContinuation {
			return nil
		}
		if in.PreventContinuation || in.Level == "warning" {
			notice.Level = "warning"
		}
	}
	return r.item(t, domain.Item{ID: id, TurnID: t.turn.ID, Kind: "activity", Presentation: "context", Name: notice.Title, Status: "completed", Final: true, SystemNotice: notice}, false)
}

// The CLI may report lost writes after its last successful result. Persist
// the warning independently, without changing delivery or the turn outcome.
func (r *runtime) writesLost(in frame) error {
	if r.title || in.IsReplay || in.SessionID == "" || in.SessionID != r.session.ThreadID || in.ParentToolUseID != "" || in.AgentID != "" {
		return nil
	}
	history := slices.Contains(in.Lost, "transcript") && slices.Contains(in.TranscriptSessions, r.session.ThreadID)
	config := slices.Contains(in.Lost, "global_config")
	if !history && !config {
		return nil
	}
	turn := r.lastResult.turnID
	if r.turn != nil {
		turn = r.turn.turn.ID
	}
	title := "Claude Code 部分设置未保存"
	if history {
		title = "Claude Code 会话历史可能不完整"
	}
	if config && history {
		title = "Claude Code 部分历史和设置未保存"
	}
	reason := "写入失败"
	switch in.WriteError {
	case "ENOSPC":
		reason = "执行设备磁盘空间不足"
	case "EDQUOT":
		reason = "执行设备磁盘配额已用尽"
	}
	if history {
		reason += "，恢复会话时可能缺少部分消息"
	}
	item := domain.Item{ID: "claude:writes-lost:" + turn + ":" + boundedText(in.UUID, 128), TurnID: turn, Kind: "activity", Presentation: "context", Name: title, Status: "completed", Final: true,
		SystemNotice: &domain.SystemNotice{Category: "persistence_warning", Level: "warning", Title: title, Detail: reason}}
	return r.emit(domain.Event{Type: "item.upsert", Item: &item})
}
