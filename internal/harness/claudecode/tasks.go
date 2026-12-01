package claudecode

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"shioji/internal/domain"
)

const (
	maxChecklistSteps     = 64
	maxChecklistStepBytes = 1024
	maxPendingTaskCalls   = 256
	maxDiskTaskFiles      = 256
	maxDiskTaskFileBytes  = 256 << 10
)

var (
	taskCreateTextPattern  = regexp.MustCompile(`(?s)^Task #(\S+) created successfully:\s*(.*)$`)
	taskListLinePattern    = regexp.MustCompile(`^#(\S+)\s+\[([^\]]+)\]\s+(.+)$`)
	taskBlockedBySuffix    = regexp.MustCompile(`\s+\[blocked by [^\]]+\]$`)
	taskOwnerSuffix        = regexp.MustCompile(`\s+\([^()\s]+\)$`)
	taskListSanitizeRegexp = regexp.MustCompile(`[^a-zA-Z0-9_-]`)
	diskTaskFilePattern    = regexp.MustCompile(`^(\d+)\.json$`)
)

type taskEntry struct {
	ID         string
	Subject    string
	Status     string
	ActiveForm string
}

type pendingTaskCall struct {
	name   string
	turnID string
	input  json.RawMessage
}

type taskListState struct {
	loaded        bool
	order         []string
	entries       map[string]taskEntry
	calls         map[string]pendingTaskCall
	callOrder     []string
	lastTurnID    string
	lastPublished string
}

func isChecklistTool(name string) bool {
	switch name {
	case "TodoWrite", "TaskCreate", "TaskUpdate", "TaskList", "TaskGet":
		return true
	default:
		return false
	}
}

func isTrackedTaskTool(name string) bool {
	switch name {
	case "TaskCreate", "TaskUpdate", "TaskList":
		return true
	default:
		return false
	}
}

func normalizeChecklistStatus(status string) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "completed", "done":
		return "completed"
	case "in_progress", "running":
		return "running"
	default:
		return "pending"
	}
}

func (r *runtime) resetTaskState() {
	r.taskList = taskListState{}
}

func (r *runtime) rememberTaskCall(id, turnID, name string, input json.RawMessage) {
	if id == "" || !isTrackedTaskTool(name) {
		return
	}
	if r.taskList.calls == nil {
		r.taskList.calls = make(map[string]pendingTaskCall)
	}
	if _, exists := r.taskList.calls[id]; !exists {
		r.taskList.callOrder = append(r.taskList.callOrder, id)
		for len(r.taskList.callOrder) > maxPendingTaskCalls {
			evict := r.taskList.callOrder[0]
			r.taskList.callOrder = r.taskList.callOrder[1:]
			delete(r.taskList.calls, evict)
		}
	}
	r.taskList.calls[id] = pendingTaskCall{
		name:   name,
		turnID: turnID,
		input:  slices.Clone(input),
	}
}

func (r *runtime) hasTaskCall(id string) bool {
	_, ok := r.taskList.calls[id]
	return ok
}

func (r *runtime) publishTodoWrite(t *activeTurn, raw json.RawMessage) error {
	if t == nil {
		return nil
	}
	var input struct {
		Todos []struct {
			Content    string `json:"content"`
			Status     string `json:"status"`
			ActiveForm string `json:"activeForm"`
		} `json:"todos"`
	}
	if json.Unmarshal(raw, &input) != nil || input.Todos == nil {
		return nil
	}
	truncated := len(input.Todos) > maxChecklistSteps
	limit := min(len(input.Todos), maxChecklistSteps)
	steps := make([]domain.PlanStep, 0, limit)
	for _, todo := range input.Todos[:limit] {
		status := normalizeChecklistStatus(todo.Status)
		text := strings.TrimSpace(todo.Content)
		if status == "running" {
			if active := strings.TrimSpace(todo.ActiveForm); active != "" {
				text = active
			}
		} else if text == "" {
			text = strings.TrimSpace(todo.ActiveForm)
		}
		if text == "" {
			continue
		}
		redacted := r.redact(text)
		bounded := boundedText(redacted, maxChecklistStepBytes)
		truncated = truncated || len(bounded) != len(redacted)
		steps = append(steps, domain.PlanStep{Text: bounded, Status: status})
	}
	return r.emitChecklistPlan(t.turn.ID, steps, truncated)
}

func (r *runtime) observeTaskToolResult(t *activeTurn, fallbackTurnID string, block content, sidecar json.RawMessage, detaches bool) error {
	call, ok := r.taskList.calls[block.ToolUseID]
	if !ok {
		return nil
	}
	if detaches {
		return nil
	}
	delete(r.taskList.calls, block.ToolUseID)
	if block.IsError {
		return nil
	}
	if !r.applyTaskTool(call.name, call.input, block.Content, sidecar) {
		return nil
	}
	turnID := ""
	switch {
	case t != nil && t.turn.ID != "":
		turnID = t.turn.ID
	case fallbackTurnID != "":
		turnID = fallbackTurnID
	case call.turnID != "":
		turnID = call.turnID
	case r.lastResult.turnID != "":
		turnID = r.lastResult.turnID
	}
	if turnID == "" {
		return nil
	}
	steps, truncated := r.taskListSteps()
	return r.emitChecklistPlan(turnID, steps, truncated)
}

func (r *runtime) emitChecklistPlan(turnID string, steps []domain.PlanStep, truncated bool) error {
	if turnID == "" {
		return nil
	}
	if steps == nil {
		steps = []domain.PlanStep{}
	}
	encoded, _ := json.Marshal(steps)
	snapshot := string(encoded)
	if r.taskList.lastTurnID == turnID && r.taskList.lastPublished == snapshot {
		return nil
	}
	r.taskList.lastTurnID = turnID
	r.taskList.lastPublished = snapshot
	plan := domain.Plan{TurnID: turnID, Steps: steps, Truncated: truncated}
	return r.emit(domain.Event{Type: "plan", Plan: &plan})
}

func (r *runtime) taskListSteps() ([]domain.PlanStep, bool) {
	truncated := len(r.taskList.order) > maxChecklistSteps
	limit := min(len(r.taskList.order), maxChecklistSteps)
	steps := make([]domain.PlanStep, 0, limit)
	for _, id := range r.taskList.order[:limit] {
		entry, ok := r.taskList.entries[id]
		if !ok {
			continue
		}
		text := strings.TrimSpace(entry.Subject)
		if entry.Status == "running" {
			if active := strings.TrimSpace(entry.ActiveForm); active != "" {
				text = active
			}
		} else if text == "" {
			text = strings.TrimSpace(entry.ActiveForm)
		}
		if text == "" {
			continue
		}
		redacted := r.redact(text)
		bounded := boundedText(redacted, maxChecklistStepBytes)
		truncated = truncated || len(bounded) != len(redacted)
		steps = append(steps, domain.PlanStep{Text: bounded, Status: entry.Status})
	}
	return steps, truncated
}

func (s *taskListState) upsert(entry taskEntry) {
	if entry.ID == "" {
		return
	}
	if s.entries == nil {
		s.entries = make(map[string]taskEntry)
	}
	if _, exists := s.entries[entry.ID]; !exists {
		s.order = append(s.order, entry.ID)
	}
	entry.Status = normalizeChecklistStatus(entry.Status)
	s.entries[entry.ID] = entry
}

func (s *taskListState) deleteEntry(id string) bool {
	if id == "" || s.entries == nil {
		return false
	}
	if _, exists := s.entries[id]; !exists {
		return false
	}
	delete(s.entries, id)
	s.order = slices.DeleteFunc(s.order, func(existing string) bool { return existing == id })
	return true
}

func (r *runtime) applyTaskTool(name string, input, resultContent, sidecar json.RawMessage) bool {
	switch name {
	case "TaskList":
		parsed, ok := parseTaskListResult(sidecar, resultContent)
		if !ok {
			return false
		}
		previous := r.taskList.entries
		r.taskList.order = make([]string, 0, len(parsed))
		r.taskList.entries = make(map[string]taskEntry, len(parsed))
		for _, entry := range parsed {
			if entry.ActiveForm == "" {
				if prior, exists := previous[entry.ID]; exists {
					entry.ActiveForm = prior.ActiveForm
				}
			}
			r.taskList.upsert(entry)
		}
		r.taskList.loaded = true
		return true

	case "TaskCreate":
		if !r.taskList.loaded {
			r.loadTaskListFromDisk()
		}
		entry, ok := parseTaskCreateResult(input, sidecar, resultContent)
		if !ok {
			return false
		}
		r.taskList.upsert(entry)
		return true

	case "TaskUpdate":
		loadedNow := !r.taskList.loaded
		if loadedNow {
			r.loadTaskListFromDisk()
		}
		update, ok := parseTaskUpdateResult(input, sidecar, resultContent)
		if !ok {
			return false
		}
		if update.deleted {
			return r.taskList.deleteEntry(update.id) || loadedNow
		}
		if existing, exists := r.taskList.entries[update.id]; exists {
			if update.subject != "" {
				existing.Subject = update.subject
			}
			if update.activeForm != "" {
				existing.ActiveForm = update.activeForm
			}
			if update.status != "" {
				existing.Status = normalizeChecklistStatus(update.status)
			}
			r.taskList.entries[update.id] = existing
			return true
		}
		if update.subject == "" {
			return false
		}
		r.taskList.upsert(taskEntry{
			ID:         update.id,
			Subject:    update.subject,
			Status:     update.status,
			ActiveForm: update.activeForm,
		})
		return true
	default:
		return false
	}
}

func (r *runtime) loadTaskListFromDisk() {
	r.taskList.loaded = true
	if r.home == "" || r.session.ThreadID == "" {
		return
	}
	listID := taskListSanitizeRegexp.ReplaceAllString(r.session.ThreadID, "-")
	if listID == "" {
		return
	}
	dir := filepath.Join(r.home, "tasks", listID)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	type numberedFile struct {
		num  int
		name string
	}
	var files []numberedFile
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		matches := diskTaskFilePattern.FindStringSubmatch(entry.Name())
		if matches == nil {
			continue
		}
		num, err := strconv.Atoi(matches[1])
		if err != nil {
			continue
		}
		files = append(files, numberedFile{num: num, name: entry.Name()})
	}
	slices.SortFunc(files, func(a, b numberedFile) int { return a.num - b.num })
	if len(files) > maxDiskTaskFiles {
		files = files[:maxDiskTaskFiles]
	}
	for _, file := range files {
		raw, err := readTaskFile(filepath.Join(dir, file.name))
		if err != nil || len(raw) == 0 {
			continue
		}
		var disk struct {
			ID         json.RawMessage `json:"id"`
			Subject    string          `json:"subject"`
			Status     string          `json:"status"`
			ActiveForm string          `json:"activeForm"`
			Metadata   struct {
				Internal bool `json:"_internal"`
			} `json:"metadata"`
		}
		if json.Unmarshal(raw, &disk) != nil || disk.Metadata.Internal {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(disk.Status), "deleted") {
			continue
		}
		id := jsonIDString(disk.ID)
		subject := strings.TrimSpace(disk.Subject)
		if id == "" || subject == "" {
			continue
		}
		r.taskList.upsert(taskEntry{
			ID:         id,
			Subject:    subject,
			Status:     disk.Status,
			ActiveForm: strings.TrimSpace(disk.ActiveForm),
		})
	}
}

func readTaskFile(path string) ([]byte, error) {
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxDiskTaskFileBytes {
		return nil, os.ErrInvalid
	}
	raw, err := io.ReadAll(io.LimitReader(file, maxDiskTaskFileBytes+1))
	if err != nil || len(raw) > maxDiskTaskFileBytes {
		return nil, os.ErrInvalid
	}
	return raw, nil
}

type rawTaskObject struct {
	ID         json.RawMessage `json:"id"`
	TaskID     json.RawMessage `json:"taskId"`
	Subject    string          `json:"subject"`
	Status     string          `json:"status"`
	ActiveForm string          `json:"activeForm"`
}

func (o rawTaskObject) entry() (taskEntry, bool) {
	id := jsonIDString(o.ID)
	if id == "" {
		id = jsonIDString(o.TaskID)
	}
	subject := strings.TrimSpace(o.Subject)
	if id == "" || subject == "" || strings.EqualFold(strings.TrimSpace(o.Status), "deleted") {
		return taskEntry{}, false
	}
	return taskEntry{
		ID:         id,
		Subject:    subject,
		Status:     normalizeChecklistStatus(o.Status),
		ActiveForm: strings.TrimSpace(o.ActiveForm),
	}, true
}

func jsonIDString(raw json.RawMessage) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return strings.TrimSpace(s)
	}
	var n json.Number
	dec := json.NewDecoder(strings.NewReader(trimmed))
	dec.UseNumber()
	if dec.Decode(&n) == nil {
		return strings.TrimSpace(n.String())
	}
	return ""
}

func toolResultPlainText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &blocks) != nil {
		return ""
	}
	var out strings.Builder
	for _, block := range blocks {
		if block.Type == "text" && block.Text != "" {
			if out.Len() > 0 {
				out.WriteByte('\n')
			}
			out.WriteString(block.Text)
		}
	}
	return out.String()
}

func candidateJSONPayloads(sidecar, resultContent json.RawMessage) []json.RawMessage {
	var payloads []json.RawMessage
	if len(sidecar) > 0 && string(sidecar) != "null" {
		payloads = append(payloads, sidecar)
	}
	if len(resultContent) > 0 && string(resultContent) != "null" {
		trimmed := strings.TrimSpace(string(resultContent))
		if strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") {
			payloads = append(payloads, resultContent)
		}
	}
	if text := strings.TrimSpace(toolResultPlainText(resultContent)); strings.HasPrefix(text, "{") || strings.HasPrefix(text, "[") {
		payloads = append(payloads, json.RawMessage(text))
	}
	return payloads
}

func parseTaskCreateResult(input, sidecar, resultContent json.RawMessage) (taskEntry, bool) {
	var in struct {
		Subject    string `json:"subject"`
		ActiveForm string `json:"activeForm"`
		Status     string `json:"status"`
	}
	_ = json.Unmarshal(input, &in)
	inSubject := strings.TrimSpace(in.Subject)
	inActiveForm := strings.TrimSpace(in.ActiveForm)

	for _, payload := range candidateJSONPayloads(sidecar, resultContent) {
		var wrapped struct {
			Task   *rawTaskObject  `json:"task"`
			ID     json.RawMessage `json:"id"`
			TaskID json.RawMessage `json:"taskId"`
		}
		if json.Unmarshal(payload, &wrapped) != nil {
			continue
		}
		if wrapped.Task != nil {
			id := jsonIDString(wrapped.Task.ID)
			if id == "" {
				id = jsonIDString(wrapped.Task.TaskID)
			}
			subject := strings.TrimSpace(wrapped.Task.Subject)
			if subject == "" {
				subject = inSubject
			}
			activeForm := strings.TrimSpace(wrapped.Task.ActiveForm)
			if activeForm == "" {
				activeForm = inActiveForm
			}
			status := wrapped.Task.Status
			if status == "" {
				status = in.Status
			}
			if id != "" && subject != "" {
				return taskEntry{
					ID:         id,
					Subject:    subject,
					Status:     normalizeChecklistStatus(status),
					ActiveForm: activeForm,
				}, true
			}
		}
		id := jsonIDString(wrapped.ID)
		if id == "" {
			id = jsonIDString(wrapped.TaskID)
		}
		if id != "" && inSubject != "" {
			return taskEntry{
				ID:         id,
				Subject:    inSubject,
				Status:     normalizeChecklistStatus(in.Status),
				ActiveForm: inActiveForm,
			}, true
		}
	}

	text := strings.TrimSpace(toolResultPlainText(resultContent))
	if matches := taskCreateTextPattern.FindStringSubmatch(text); matches != nil {
		id := strings.TrimSpace(matches[1])
		subject := strings.TrimSpace(matches[2])
		if subject == "" {
			subject = inSubject
		}
		if id != "" && subject != "" {
			return taskEntry{
				ID:         id,
				Subject:    subject,
				Status:     normalizeChecklistStatus(in.Status),
				ActiveForm: inActiveForm,
			}, true
		}
	}
	return taskEntry{}, false
}

type parsedTaskUpdate struct {
	id         string
	subject    string
	status     string
	activeForm string
	deleted    bool
}

func parseTaskUpdateResult(input, sidecar, resultContent json.RawMessage) (parsedTaskUpdate, bool) {
	var in struct {
		TaskID     json.RawMessage `json:"taskId"`
		ID         json.RawMessage `json:"id"`
		Subject    string          `json:"subject"`
		Status     string          `json:"status"`
		ActiveForm string          `json:"activeForm"`
	}
	_ = json.Unmarshal(input, &in)
	inID := jsonIDString(in.TaskID)
	if inID == "" {
		inID = jsonIDString(in.ID)
	}
	inSubject := strings.TrimSpace(in.Subject)
	inStatus := strings.TrimSpace(in.Status)
	inActiveForm := strings.TrimSpace(in.ActiveForm)

	structuredMatched := false
	for _, payload := range candidateJSONPayloads(sidecar, resultContent) {
		var wrapped struct {
			Success      *bool           `json:"success"`
			Error        string          `json:"error"`
			TaskID       json.RawMessage `json:"taskId"`
			ID           json.RawMessage `json:"id"`
			Status       string          `json:"status"`
			Subject      string          `json:"subject"`
			ActiveForm   string          `json:"activeForm"`
			StatusChange *struct {
				To string `json:"to"`
			} `json:"statusChange"`
			Task *rawTaskObject `json:"task"`
		}
		if json.Unmarshal(payload, &wrapped) != nil {
			continue
		}
		if wrapped.Success == nil && wrapped.Task == nil && len(wrapped.TaskID) == 0 && len(wrapped.ID) == 0 && wrapped.Error == "" {
			continue
		}
		structuredMatched = true
		if wrapped.Success != nil && !*wrapped.Success || strings.TrimSpace(wrapped.Error) != "" {
			return parsedTaskUpdate{}, false
		}
		id := jsonIDString(wrapped.TaskID)
		if id == "" {
			id = jsonIDString(wrapped.ID)
		}
		if id == "" && wrapped.Task != nil {
			id = jsonIDString(wrapped.Task.ID)
			if id == "" {
				id = jsonIDString(wrapped.Task.TaskID)
			}
		}
		if id == "" {
			id = inID
		}
		if id == "" {
			return parsedTaskUpdate{}, false
		}
		subject := strings.TrimSpace(wrapped.Subject)
		status := strings.TrimSpace(wrapped.Status)
		activeForm := strings.TrimSpace(wrapped.ActiveForm)
		if wrapped.Task != nil {
			if s := strings.TrimSpace(wrapped.Task.Subject); s != "" {
				subject = s
			}
			if s := strings.TrimSpace(wrapped.Task.Status); s != "" {
				status = s
			}
			if s := strings.TrimSpace(wrapped.Task.ActiveForm); s != "" {
				activeForm = s
			}
		}
		if status == "" && wrapped.StatusChange != nil {
			status = strings.TrimSpace(wrapped.StatusChange.To)
		}
		if subject == "" {
			subject = inSubject
		}
		if status == "" {
			status = inStatus
		}
		if activeForm == "" {
			activeForm = inActiveForm
		}
		return parsedTaskUpdate{
			id:         id,
			subject:    subject,
			status:     status,
			activeForm: activeForm,
			deleted:    strings.EqualFold(status, "deleted"),
		}, true
	}

	if structuredMatched {
		return parsedTaskUpdate{}, false
	}

	text := strings.TrimSpace(toolResultPlainText(resultContent))
	if text != "" && !strings.HasPrefix(text, "Updated task #") {
		return parsedTaskUpdate{}, false
	}
	if inID == "" {
		return parsedTaskUpdate{}, false
	}
	return parsedTaskUpdate{
		id:         inID,
		subject:    inSubject,
		status:     inStatus,
		activeForm: inActiveForm,
		deleted:    strings.EqualFold(inStatus, "deleted"),
	}, true
}

func parseTaskListResult(sidecar, resultContent json.RawMessage) ([]taskEntry, bool) {
	for _, payload := range candidateJSONPayloads(sidecar, resultContent) {
		var wrapped struct {
			Tasks []rawTaskObject `json:"tasks"`
		}
		if json.Unmarshal(payload, &wrapped) == nil && wrapped.Tasks != nil {
			out := make([]taskEntry, 0, len(wrapped.Tasks))
			for _, raw := range wrapped.Tasks {
				if entry, ok := raw.entry(); ok {
					out = append(out, entry)
				}
			}
			return out, true
		}
		var list []rawTaskObject
		if json.Unmarshal(payload, &list) == nil && list != nil {
			out := make([]taskEntry, 0, len(list))
			for _, raw := range list {
				if entry, ok := raw.entry(); ok {
					out = append(out, entry)
				}
			}
			return out, true
		}
	}

	text := strings.TrimSpace(toolResultPlainText(resultContent))
	if text == "" {
		return nil, false
	}
	lower := strings.ToLower(strings.TrimSuffix(text, "."))
	if lower == "no tasks found" {
		return []taskEntry{}, true
	}
	var out []taskEntry
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		matches := taskListLinePattern.FindStringSubmatch(line)
		if matches == nil {
			continue
		}
		id := strings.TrimSpace(matches[1])
		status := strings.TrimSpace(matches[2])
		if strings.EqualFold(status, "deleted") {
			continue
		}
		subject := strings.TrimSpace(matches[3])
		subject = strings.TrimSpace(taskBlockedBySuffix.ReplaceAllString(subject, ""))
		subject = strings.TrimSpace(taskOwnerSuffix.ReplaceAllString(subject, ""))
		if id == "" || subject == "" {
			continue
		}
		out = append(out, taskEntry{
			ID:      id,
			Subject: subject,
			Status:  normalizeChecklistStatus(status),
		})
	}
	if len(out) == 0 {
		return nil, false
	}
	return out, true
}
