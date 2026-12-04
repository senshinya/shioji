package claudecode

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"shioji/internal/domain"
	"shioji/internal/harness"
)

type settledWorkInfo struct {
	kind, title, state string
}

type foregroundWorkInfo struct {
	runID        string
	taskType     string
	description  string
	toolUseID    string
	turnID       string
	sourceItemID string
	plan         bool
	permission   string
}

type pendingWorkNotification struct {
	taskID, kind, title, state, summary string
}

func (r *runtime) activateWork(taskID, incomingRunID, taskType, description, toolUseID, turnID, sourceItemID string, plan bool, permission string, now time.Time) (domain.WorkActivity, error) {
	if work, exists := r.work[taskID]; exists {
		// A resumed task keeps the native task ID, but a new run owns
		// a different activity and cannot inherit the old run's tools.
		work.State, work.CompletedAt, work.CanStop = "unknown", &now, false
		if err := r.settleWork(taskID, work); err != nil {
			return domain.WorkActivity{}, err
		}
	}
	if r.work == nil {
		r.work = make(map[string]domain.WorkActivity)
	}
	if r.workCalls == nil {
		r.workCalls = make(map[string]string)
	}
	if r.workPlan == nil {
		r.workPlan = make(map[string]bool)
	}
	if r.workPermission == nil {
		r.workPermission = make(map[string]string)
	}
	if incomingRunID != "" {
		if r.workRunIDs == nil {
			r.workRunIDs = make(map[string]string)
		}
		r.workRunIDs[taskID] = incomingRunID
	}
	kind := "background"
	if taskType == "local_agent" {
		kind = "agent"
	}
	title := boundedText(r.redact(description), 512)
	if title == "" {
		title = "Claude Code 后台任务"
	}
	work := domain.WorkActivity{ID: domain.NewID(), Reference: taskID, Kind: kind,
		OriginRef: r.session.ThreadID, SourceItemID: sourceItemID, TurnID: turnID,
		Title: title, StartedAt: &now, State: "running", CanStop: true}
	r.work[taskID] = work
	r.workPlan[taskID] = plan
	r.workPermission[taskID] = permission
	if toolUseID != "" {
		r.workCalls[toolUseID] = taskID
	}
	return work, nil
}

func (r *runtime) observeWork(turn *activeTurn, in frame) error {
	work, exists := r.work[in.TaskID]
	runID := r.workRunIDs[in.TaskID]
	now := time.Now().UTC()
	switch in.Subtype {
	case "task_started":
		if turn == nil || in.OwnedBySubagent ||
			runID != "" && in.RunID <= runID || exists && in.RunID == "" {
			return nil
		}
		if !in.Background && in.TaskType != "local_agent" {
			if r.foregroundWork == nil {
				r.foregroundWork = make(map[string]foregroundWorkInfo)
			}
			r.foregroundWork[in.TaskID] = foregroundWorkInfo{
				runID:        in.RunID,
				taskType:     in.TaskType,
				description:  in.Description,
				toolUseID:    in.ToolUseID,
				turnID:       turn.turn.ID,
				sourceItemID: turn.tools[in.ToolUseID],
				plan:         turn.plan,
				permission:   turn.permission,
			}
			return nil
		}
		delete(r.foregroundWork, in.TaskID)
		var err error
		work, err = r.activateWork(in.TaskID, in.RunID, in.TaskType, in.Description, in.ToolUseID, turn.turn.ID, turn.tools[in.ToolUseID], turn.plan, turn.permission, now)
		if err != nil {
			return err
		}
	case "task_updated":
		if exists || in.TaskPatch == nil {
			return nil
		}
		fg, ok := r.foregroundWork[in.TaskID]
		if !ok {
			return nil
		}
		if in.TaskPatch.Background != nil && *in.TaskPatch.Background {
			if fg.runID != "" && in.RunID != "" && in.RunID != fg.runID {
				return nil
			}
			effectiveRunID := in.RunID
			if effectiveRunID == "" {
				effectiveRunID = fg.runID
			}
			if runID != "" && effectiveRunID != "" && effectiveRunID <= runID {
				return nil
			}
			delete(r.foregroundWork, in.TaskID)
			description := fg.description
			if in.TaskPatch.Description != "" {
				description = in.TaskPatch.Description
			}
			sourceItemID := fg.sourceItemID
			if sourceItemID == "" && turn != nil && turn.turn.ID == fg.turnID && fg.toolUseID != "" {
				sourceItemID = turn.tools[fg.toolUseID]
			}
			var err error
			work, err = r.activateWork(in.TaskID, effectiveRunID, fg.taskType, description, fg.toolUseID, fg.turnID, sourceItemID, fg.plan, fg.permission, now)
			if err != nil {
				return err
			}
		} else {
			switch in.TaskPatch.Status {
			case "completed", "failed", "killed":
				delete(r.foregroundWork, in.TaskID)
			}
			return nil
		}
	case "task_progress":
		if !exists || in.RunID != runID {
			return nil
		}
		work.Latest = boundedText(r.redact(in.Description), 4096)
		if in.LastToolName != "" {
			work.LastToolName = boundedText(in.LastToolName, 128)
		}
		if in.TaskUsage != nil {
			if in.TaskUsage.TotalTokens != nil {
				work.TotalTokens = in.TaskUsage.TotalTokens
			}
			if in.TaskUsage.ToolUses != nil {
				work.ToolUses = in.TaskUsage.ToolUses
			}
			if in.TaskUsage.DurationMS != nil {
				work.DurationMS = in.TaskUsage.DurationMS
			}
		}
		r.work[in.TaskID] = work
	case "task_notification":
		if !exists || in.RunID != runID {
			if !exists {
				delete(r.foregroundWork, in.TaskID)
			}
			return nil
		}
		switch in.Status {
		case "completed", "failed":
			work.State = in.Status
		case "stopped", "cancelled", "interrupted":
			work.State = "stopped"
		default:
			return nil
		}
		work.Latest, work.CompletedAt, work.CanStop = boundedText(r.redact(in.Summary), 4096), &now, false
		if in.TaskUsage != nil {
			if in.TaskUsage.TotalTokens != nil {
				work.TotalTokens = in.TaskUsage.TotalTokens
			}
			if in.TaskUsage.ToolUses != nil {
				work.ToolUses = in.TaskUsage.ToolUses
			}
			if in.TaskUsage.DurationMS != nil {
				work.DurationMS = in.TaskUsage.DurationMS
			}
		}
		if err := r.settleWork(in.TaskID, work); err != nil {
			return err
		}
		r.rememberPendingWork(pendingWorkNotification{
			taskID:  in.TaskID,
			kind:    work.Kind,
			title:   work.Title,
			state:   work.State,
			summary: in.Summary,
		})
		return nil
	default:
		return nil
	}
	if err := r.emit(domain.Event{Type: "work.upsert", Work: &work}); err != nil {
		return err
	}
	if turn != nil && work.Kind == "background" && work.TurnID == turn.turn.ID {
		if receipt, ok := turn.backgroundPaths[in.TaskID]; ok && r.workCalls[receipt.toolUseID] == in.TaskID {
			delete(turn.backgroundPaths, in.TaskID)
			return r.startBackgroundOutput(work, receipt.path)
		}
	}
	return nil
}

func (r *runtime) settleWork(taskID string, work domain.WorkActivity) error {
	if err := r.finishBackgroundOutput(work); err != nil {
		return err
	}
	for _, item := range r.workTools[taskID] {
		if item.Final {
			continue
		}
		item.Final, item.Status = true, "unknown"
		if work.State == "stopped" {
			item.Status = "interrupted"
		}
		if err := r.emit(domain.Event{Type: "work.item", WorkID: work.ID, WorkItem: &item}); err != nil {
			return err
		}
	}
	for _, p := range r.approvals {
		if p.request.WorkID == work.ID {
			if err := r.invalidateApproval(p); err != nil {
				return err
			}
		}
	}
	if err := r.emit(domain.Event{Type: "work.upsert", Work: &work}); err != nil {
		return err
	}
	r.rememberSettledWork(taskID, work)
	delete(r.work, taskID)
	delete(r.workTools, taskID)
	delete(r.workPlan, taskID)
	delete(r.workPermission, taskID)
	for call, target := range r.workCalls {
		if target == taskID {
			delete(r.workCalls, call)
		}
	}
	return nil
}

func (r *runtime) observeWorkItem(in frame) error {
	if len(in.ErrorCode) != 0 && string(in.ErrorCode) != "null" {
		return nil
	}
	agent := in.AgentID
	if agent == "" {
		agent = r.workCalls[in.ParentToolUseID]
	}
	work, exists := r.work[agent]
	fallbackTurnID := work.TurnID
	if fallbackTurnID == "" && r.turn != nil {
		fallbackTurnID = r.turn.turn.ID
	}
	if in.Type == "user" || in.Type == "assistant" {
		sidecar := singleToolResultSidecar(in.Message.Content, in.ToolUseResult)
		detaches := sidecarDetachesTool(sidecar)
		for _, result := range in.Message.Content {
			if result.Type != "tool_result" || result.ToolUseID == "" || !r.hasTaskCall(result.ToolUseID) {
				continue
			}
			if err := r.observeTaskToolResult(r.turn, fallbackTurnID, result, sidecar, detaches); err != nil {
				return err
			}
		}
	}
	if !exists {
		if in.Type == "assistant" {
			for _, block := range in.Message.Content {
				if block.Type == "tool_use" && isTrackedTaskTool(block.Name) {
					r.rememberTaskCall(block.ID, fallbackTurnID, block.Name, block.Input)
				}
			}
		}
		return nil
	}
	tools := r.workTools[agent]
	if in.Type == "user" || in.Type == "assistant" {
		sidecar := singleToolResultSidecar(in.Message.Content, in.ToolUseResult)
		detaches := sidecarDetachesTool(sidecar)
		for _, result := range in.Message.Content {
			item, ok := tools[result.ToolUseID]
			if result.Type != "tool_result" || !ok || item.Final || detaches {
				continue
			}
			item = r.redactItem(r.completeTool(item, result, sidecar))
			tools[result.ToolUseID] = item
			if err := r.emit(domain.Event{Type: "work.item", WorkID: work.ID, WorkItem: &item}); err != nil {
				return err
			}
		}
	}
	if in.Type != "assistant" {
		return nil
	}
	// Child output is projected from completed frames only. Each frame has
	// its own UUID, even when multiple frames share the same message ID.
	source := in.UUID
	if source == "" {
		source = in.Message.ID
	}
	for i, block := range in.Message.Content {
		if block.Type == "tool_use" && isChecklistTool(block.Name) {
			if isTrackedTaskTool(block.Name) {
				r.rememberTaskCall(block.ID, fallbackTurnID, block.Name, block.Input)
			}
			continue
		}
		item := domain.Item{ID: work.ID + ":" + source + ":" + strconv.Itoa(i), WorkID: work.ID,
			TurnID: work.TurnID, Status: "completed", Final: true}
		switch block.Type {
		case "text":
			item.Kind, item.Text = "assistant", block.Text
		case "thinking":
			item.Kind, item.Presentation, item.Text = "reasoning", "reasoning", block.Thinking
		case "tool_use":
			item.Kind, item.Name, item.Text = "tool", block.Name, boundedText(string(block.Input), 8<<10)
			item.Presentation = sdkToolPresentation(block.Name)
			item.Truncated = len(item.Text) != len(block.Input)
			if block.ID != "" {
				if tools[block.ID].ID != "" {
					continue
				}
				item.Final, item.Status = false, "running"
				if r.workTools == nil {
					r.workTools = make(map[string]map[string]domain.Item)
				}
				if tools == nil {
					tools = make(map[string]domain.Item)
					r.workTools[agent] = tools
				}
				tools[block.ID] = r.redactItem(item)
			}
		default:
			continue
		}
		item = limitReplyText(r.redactItem(item))
		if err := r.emit(domain.Event{Type: "work.item", WorkID: work.ID, WorkItem: &item}); err != nil {
			return err
		}
	}
	return nil
}

func (r *runtime) StopWork(ctx context.Context, s domain.Session, id string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.mu.Lock()
	var taskID string
	if !r.closing && !r.Stopped() && r.session.ID == s.ID && r.session.ThreadID == s.ThreadID {
		for nativeID, work := range r.work {
			if work.ID == id && work.Active() && work.CanStop {
				taskID = nativeID
				break
			}
		}
	}
	if taskID == "" {
		r.mu.Unlock()
		return errors.New("未找到此会话仍在运行的 Claude Code 后台任务")
	}
	requestID, reply := domain.NewID(), make(chan bool, 1)
	if r.workReplies == nil {
		r.workReplies = map[string]chan bool{}
	}
	r.workReplies[requestID] = reply
	err := r.send(map[string]string{"type": "stop_work", "thread": s.ThreadID, "task_id": taskID, "request_id": requestID})
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		delete(r.workReplies, requestID)
		r.mu.Unlock()
	}()
	if err != nil {
		return errors.New("Claude Code 后台任务停止请求未确认")
	}
	select {
	case ok := <-reply:
		if ok {
			return nil
		}
		return errors.New("Claude Code 未确认停止此后台任务")
	case <-r.Done():
		return errors.New("Claude Code 运行环境已退出")
	case <-ctx.Done():
		return ctx.Err()
	}
}

var _ harness.WorkController = (*runtime)(nil)

func (r *runtime) rememberSettledWork(taskID string, work domain.WorkActivity) {
	if taskID == "" {
		return
	}
	if r.settledWork == nil {
		r.settledWork = make(map[string]settledWorkInfo)
	}
	if _, exists := r.settledWork[taskID]; !exists {
		r.settledWorkOrder = append(r.settledWorkOrder, taskID)
		if len(r.settledWorkOrder) > 32 {
			evict := r.settledWorkOrder[0]
			r.settledWorkOrder = r.settledWorkOrder[1:]
			delete(r.settledWork, evict)
		}
	}
	r.settledWork[taskID] = settledWorkInfo{kind: work.Kind, title: work.Title, state: work.State}
}

func (r *runtime) rememberPendingWork(entry pendingWorkNotification) {
	for i, existing := range r.pendingWork {
		if entry.taskID != "" && existing.taskID == entry.taskID {
			r.pendingWork[i] = entry
			return
		}
	}
	r.pendingWork = append(r.pendingWork, entry)
	if len(r.pendingWork) > 32 {
		r.pendingWork = r.pendingWork[len(r.pendingWork)-32:]
	}
}

func isEmptyTaskNotificationSuccess(in frame) bool {
	return in.Type == "result" &&
		in.Origin.Kind == "task-notification" &&
		in.Subtype == "success" &&
		!in.IsError &&
		in.NumTurns != nil && *in.NumTurns == 0 &&
		in.ResultText == "" &&
		in.TerminalReason != "aborted_tools" && in.TerminalReason != "aborted_streaming" &&
		terminalFailure(in, "") == ""
}

func isWorkContinuationStart(in frame) bool {
	if in.UserMessageUUID != "" || len(in.UserMessageUUIDs) > 0 {
		return false
	}
	if in.Origin.Kind != "" && in.Origin.Kind != "task-notification" {
		return false
	}
	switch in.Type {
	case "stream_event", "assistant":
		return true
	case "system":
		return in.Subtype == "compact_boundary" ||
			in.Subtype == "status" && (in.Status == "requesting" || in.Status == "compacting")
	default:
		return false
	}
}

func hasToolResult(blocks contentBlocks) bool {
	for _, block := range blocks {
		if block.Type == "tool_result" {
			return true
		}
	}
	return false
}

type taskNotificationSummary struct {
	taskID  string
	status  string
	summary string
}

func parseTaskNotifications(blocks contentBlocks) []taskNotificationSummary {
	var text strings.Builder
	for _, block := range blocks {
		if block.Type == "text" && block.Text != "" {
			if text.Len() > 0 {
				text.WriteByte('\n')
			}
			text.WriteString(block.Text)
		}
	}
	raw := text.String()
	if raw == "" {
		return nil
	}
	const openTag = "<task-notification>"
	const closeTag = "</task-notification>"
	var out []taskNotificationSummary
	for len(raw) > 0 {
		start := strings.Index(raw, openTag)
		if start < 0 {
			break
		}
		rest := raw[start+len(openTag):]
		end := strings.Index(rest, closeTag)
		var chunk string
		if end < 0 {
			chunk = rest
			raw = ""
		} else {
			chunk = rest[:end]
			raw = rest[end+len(closeTag):]
		}
		out = append(out, taskNotificationSummary{
			taskID:  xmlTagText(chunk, "task-id"),
			status:  strings.ToLower(xmlTagText(chunk, "status")),
			summary: xmlTagText(chunk, "summary"),
		})
	}
	return out
}

func xmlTagText(body, tag string) string {
	open := "<" + tag + ">"
	close := "</" + tag + ">"
	start := strings.Index(body, open)
	if start < 0 {
		return ""
	}
	rest := body[start+len(open):]
	end := strings.Index(rest, close)
	if end < 0 {
		return ""
	}
	return strings.TrimSpace(rest[:end])
}

func clipContinuationTitle(text string, limit int) string {
	clean := strings.Join(strings.Fields(text), " ")
	if clean == "" || limit <= 0 || utf8.RuneCountInString(clean) <= limit {
		return clean
	}
	runes := []rune(clean)
	return strings.TrimSpace(string(runes[:limit-1])) + "…"
}

func (r *runtime) workContinuationLabel(in frame, pending []pendingWorkNotification) string {
	notifications := parseTaskNotifications(in.Message.Content)
	allDone := len(r.work) == 0

	if len(notifications) > 1 {
		allAgents := true
		for _, n := range notifications {
			info, ok := r.settledWork[n.taskID]
			isAgent := ok && info.kind == "agent" || !ok && strings.HasPrefix(n.summary, "Agent ")
			if !isAgent {
				allAgents = false
				break
			}
		}
		if allAgents {
			if allDone {
				return "全部子代理已完成，自动继续"
			}
			return fmt.Sprintf("%d 个子代理已完成，自动继续", len(notifications))
		}
		return fmt.Sprintf("%d 个后台任务已完成，自动继续", len(notifications))
	}
	if len(notifications) == 0 && len(pending) > 1 {
		allAgents := true
		for _, n := range pending {
			if n.kind != "agent" {
				allAgents = false
				break
			}
		}
		if allAgents {
			if allDone {
				return "全部子代理已完成，自动继续"
			}
			return fmt.Sprintf("%d 个子代理已完成，自动继续", len(pending))
		}
		return fmt.Sprintf("%d 个后台任务已完成，自动继续", len(pending))
	}

	var info settledWorkInfo
	var matched bool
	var status, summary string
	if len(notifications) == 1 {
		n := notifications[0]
		status, summary = n.status, n.summary
		info, matched = r.settledWork[n.taskID]
		if matched && info.state != "" {
			status = info.state
		}
	} else if len(pending) == 1 {
		n := pending[0]
		info = settledWorkInfo{kind: n.kind, title: n.title, state: n.state}
		matched = true
		status, summary = n.state, n.summary
	} else if len(r.settledWorkOrder) > 0 {
		lastID := r.settledWorkOrder[len(r.settledWorkOrder)-1]
		info, matched = r.settledWork[lastID]
		if matched {
			status = info.state
		}
	}

	isAgent := matched && info.kind == "agent" || !matched && strings.HasPrefix(summary, "Agent ")
	var base string
	if isAgent {
		switch status {
		case "failed":
			base = "子代理执行失败，自动继续"
		case "stopped", "cancelled", "interrupted":
			base = "子代理已停止，自动继续"
		default:
			if allDone && len(r.settledWork) > 1 {
				base = "全部子代理已完成，自动继续"
			} else {
				base = "子代理已完成，自动继续"
			}
		}
	} else {
		switch status {
		case "failed":
			base = "后台任务执行失败，自动继续"
		case "stopped", "cancelled", "interrupted":
			base = "后台任务已停止，自动继续"
		default:
			base = "后台任务已完成，自动继续"
		}
	}

	title := clipContinuationTitle(r.redact(info.title), 32)
	if title != "" {
		return base + " · " + title
	}
	return base
}

func (r *runtime) beginWorkContinuation(in frame) error {
	pending := r.pendingWork
	r.pendingWork = nil
	turnID := in.UUID
	if turnID == "" {
		turnID = domain.NewID()
	}
	now := time.Now().UTC()
	t := &activeTurn{
		turn: domain.Turn{
			ID:           turnID,
			Status:       domain.ExecutionRunning,
			StartedAt:    &now,
			Presentation: domain.WorkContinuationPresentation,
		},
		uuid:             in.UUID,
		workContinuation: true,
		permission:       r.launchedPermission,
		items:            map[string]domain.Item{},
		tools:            map[string]string{},
	}
	r.turn = t
	if err := r.emit(domain.Event{Type: "turn", Turn: &t.turn}); err != nil {
		return err
	}
	marker := domain.Item{
		ID:           "work-continuation:" + t.turn.ID,
		TurnID:       t.turn.ID,
		Kind:         "activity",
		Presentation: domain.WorkContinuationPresentation,
		Name:         r.workContinuationLabel(in, pending),
		Status:       "completed",
		Final:        true,
	}
	return r.item(t, marker, false)
}
