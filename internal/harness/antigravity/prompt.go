package antigravity

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"shioji/internal/domain"
	"shioji/internal/harness"
	"shioji/internal/harness/localmcp"
)

type contentBlock struct {
	Type     string        `json:"type"`
	Text     string        `json:"text,omitempty"`
	Data     []byte        `json:"data,omitempty"`
	MIMEType string        `json:"mimeType,omitempty"`
	URI      string        `json:"uri,omitempty"`
	Name     string        `json:"name,omitempty"`
	Resource *textResource `json:"resource,omitempty"`
}

type textResource struct {
	URI      string `json:"uri"`
	MIMEType string `json:"mimeType"`
	Text     string `json:"text"`
}

type logicalTurn struct {
	noSuggestions  bool
	suggestion     string
	goal           *domain.GoalProgress
	goalKey        string
	turn           domain.Turn
	primary        chan error
	confirmed      bool
	prompts        []*nativePrompt
	outcome        domain.ExecutionState
	message        string
	stream         *domain.Item
	streamBuf      strings.Builder
	streamDirty    bool
	streamTimer    *time.Timer
	tools          map[string]domain.Item
	planCalls      map[string]bool
	interrupted    bool
	sawUsage       bool
	log            *promptLog
	probe          *time.Timer
	steered        bool
	latestPromptID uint64
}

func (t *logicalTurn) nativeGoal() bool {
	return t.goal != nil && t.goalKey == ""
}

type nativePrompt struct {
	id        uint64
	receipt   chan<- error // nil for the primary prompt
	confirmed bool
}

func (p *nativePrompt) confirm(err error) {
	if !p.confirmed {
		p.confirmed = true
		p.receipt <- err
	}
}

func (r *runtime) Submit(ctx context.Context, session domain.Session, id string, input harness.TurnInput) (string, error) {
	return r.SubmitWithHandoff(ctx, session, id, input, nil)
}

func (r *runtime) SubmitWithHandoff(ctx context.Context, session domain.Session, id string, input harness.TurnInput, claim func() error) (string, error) {
	turn, receipt, err := r.SubmitDeferred(ctx, session, id, input, claim)
	if err != nil {
		return "", err
	}
	select {
	case err := <-receipt:
		return turn, err
	case <-r.Done():
		return turn, unknownDelivery()
	case <-ctx.Done():
		return turn, unknownDelivery()
	}
}

func (r *runtime) SubmitDeferred(ctx context.Context, session domain.Session, id string, input harness.TurnInput, claim func() error) (string, <-chan error, error) {
	var goalKey string
	goal := input.Goal
	if goal != nil {
		if goal.GoalID == "" || goal.RunID != id || input.Text != "" || session.Config.Plan ||
			strings.TrimSpace(input.Objective) == "" || !r.Observes(session) {
			return "", nil, harness.Unsupported("goal")
		}
		if !r.waitForCommands(ctx, session.ThreadID).goal {
			if r.bridge == nil {
				return "", nil, harness.Unsupported("goal")
			}
			input.Goal = nil // Older sessions use the report tool and a regular prompt.
			goalKey = domain.NewID()
			input.Text = "Advance this Shioji goal: " + input.Objective + "\nBefore ending this step, call the Shioji Goal tool report_goal with key " + goalKey +
				" and outcome complete only if verified, blocked if user input is required, or continue if there is more work."
		}
	}
	blocks, err := r.promptContent(ctx, input)
	if err != nil {
		return "", nil, err
	}
	r.direct.Lock()
	if !r.Observes(session) || !r.ExecutionReady() || r.hasActiveTurn() {
		r.direct.Unlock()
		return "", nil, harness.Unsupported("start-turn")
	}
	// Parent turns can give new instructions to idle children. Drop the
	// cached bindings so any later continuation reloads that updated history.
	r.mu.Lock()
	var idle []string
	for childID := range r.children.bound {
		if r.children.runs[childID] == nil {
			idle = append(idle, childID)
			delete(r.children.bound, childID)
		}
	}
	r.mu.Unlock()
	for _, childID := range idle {
		r.closeChild(childID)
	}
	err = r.configure(ctx, session.Config)
	if err != nil {
		r.direct.Unlock()
		return "", nil, err
	}
	now := time.Now().UTC()
	turn := &logicalTurn{
		noSuggestions: !input.AllowsPromptSuggestion(session),
		turn:          domain.Turn{ID: "agy:" + domain.NewID(), StartedAt: &now, Status: domain.ExecutionRunning},
		goal:          goal, goalKey: goalKey,
		primary: make(chan error, 1), tools: make(map[string]domain.Item),
	}
	sendGuide := goal == nil && r.orchServer != nil && r.native.AgentCapabilities.PromptCapabilities.EmbeddedContext
	if sendGuide {
		blocks = r.withUIGuide(blocks, input.PresentationIssue)
	}
	err = r.beginPrompt(ctx, session, turn, blocks, nil, claim)
	if err == nil && sendGuide {
		r.uiGuideSent = true
	}
	r.direct.Unlock()
	if err != nil {
		return "", nil, err
	}
	return turn.turn.ID, turn.primary, nil
}

// ACP has no developer message. Send an embedded resource on the first
// ordinary prompt of a binding, leaving commands, steer and user text alone.
func (r *runtime) withUIGuide(blocks []contentBlock, issue domain.PresentationIssue) []contentBlock {
	text := localmcp.UIFeedback(issue)
	if !r.uiGuideSent {
		text = strings.TrimSpace(localmcp.UIInstructions + "\n" + text)
	}
	if text == "" {
		return blocks
	}
	return append(blocks, contentBlock{Type: "resource", Resource: &textResource{URI: "shioji://presentation/guide", MIMEType: "text/plain", Text: text}})
}

func (r *runtime) hasActiveTurn() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.active != nil || len(r.requests) != 0
}

func (r *runtime) Steer(ctx context.Context, s domain.Session, turn, id string, input harness.TurnInput) error {
	return r.SteerWithHandoff(ctx, s, turn, id, input, nil)
}

func (r *runtime) SteerWithHandoff(ctx context.Context, session domain.Session, turn, id string, input harness.TurnInput, claim func() error) error {
	_, err := r.SteerDeferred(ctx, session, turn, id, input, claim)
	return err
}

func (r *runtime) SteerDeferred(ctx context.Context, session domain.Session, turn, _ string, input harness.TurnInput, claim func() error) (<-chan error, error) {
	if input.Goal != nil || !r.capabilities().Steer {
		return nil, harness.Unsupported("steer")
	}
	fields := strings.Fields(input.Text)
	if len(fields) > 0 && strings.HasPrefix(fields[0], "/") && !strings.Contains(fields[0][1:], "/") {
		return nil, errors.New("运行命令请等待当前回复结束")
	}
	blocks, err := r.promptContent(ctx, input)
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	active := r.active
	if active != nil && (active.turn.ID != turn || active.turn.Presentation == "compaction") {
		active = nil
	}
	r.mu.Unlock()
	if active == nil {
		return nil, &harness.DeliveryError{Message: "目标回复已结束，消息未发送"}
	}
	receipt := make(chan error, 1)
	if err := r.beginPrompt(ctx, session, active, blocks, receipt, claim); err != nil {
		return nil, err
	}
	return receipt, nil
}

func (r *runtime) beginPrompt(ctx context.Context, session domain.Session, turn *logicalTurn, blocks []contentBlock, receipt chan<- error, claim func() error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	// The worker takes its dispatch lock inside the claim. Re-check the target
	// under the adapter's state lock immediately before the actual write.
	if claim != nil {
		if err := claim(); err != nil {
			return err
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.ExecutionReady() || r.session.ID != session.ID || r.session.ThreadID != session.ThreadID {
		return &harness.DeliveryError{Message: "所属运行环境已变化，消息未发送"}
	}
	steer := receipt != nil
	if steer && (r.active != turn || turn.interrupted || len(turn.prompts) == 0) || !steer && (r.active != nil || len(r.requests) != 0) {
		return &harness.DeliveryError{Message: "目标回复已变化，消息未发送"}
	}
	offer := r.commandOffers[session.ThreadID]
	if !steer && turn.goal != nil && turn.nativeGoal() != offer.goal {
		return harness.Unsupported("goal")
	}
	if turn.turn.Presentation == "compaction" && !offer.compact {
		return harness.Unsupported("context-compaction")
	}
	args := struct {
		SessionID string         `json:"sessionId"`
		Prompt    []contentBlock `json:"prompt"`
	}{session.ThreadID, blocks}
	prompt := &nativePrompt{receipt: receipt}
	mark := r.markPrompt(blocks)
	id, err := r.process.request(ctx, "session/prompt", args, func(p packet) error {
		return r.promptComplete(turn, prompt, p)
	})
	if err != nil {
		var write *writeError
		if errors.As(err, &write) {
			return unknownDelivery()
		}
		return &harness.DeliveryError{Message: "未能向 Antigravity 发送消息"}
	}
	prompt.id = id
	turn.latestPromptID = id
	turn.log, turn.steered = mark, steer
	turn.prompts = append(turn.prompts, prompt)
	r.armProbe(turn, false)
	if steer {
		return nil
	}
	r.active = turn
	if err := r.emit(domain.Event{Type: "turn", Turn: &turn.turn}); err != nil {
		_ = r.process.in.Close()
		return unknownDelivery()
	}
	if turn.turn.Presentation == "compaction" {
		if err := r.compactionActivity(turn, domain.ExecutionRunning); err != nil {
			_ = r.process.in.Close()
			return unknownDelivery()
		}
	}
	return nil
}

func (r *runtime) promptContent(ctx context.Context, input harness.TurnInput) ([]contentBlock, error) {
	if input.QuestionReply != nil {
		return nil, harness.Unsupported("nonblocking-question")
	}
	var blocks []contentBlock
	// Only the worker-authorized goal path can issue a slash command. Put it
	// before portable history so ACP interprets the first text as the command.
	if input.Goal != nil {
		blocks = append(blocks, contentBlock{Type: "text", Text: "/goal " + input.Objective})
	}
	if input.Handoff != nil && !input.Handoff.Empty() {
		handoffText := input.Handoff.FormatText()
		if r.native.AgentCapabilities.PromptCapabilities.EmbeddedContext {
			blocks = append(blocks, contentBlock{Type: "resource", Resource: &textResource{
				URI: "shioji://handoff/context", MIMEType: "text/plain",
				Text: handoffText,
			}})
		} else {
			blocks = append(blocks, contentBlock{Type: "text", Text: handoffText})
		}
	}
	if input.ForkContext != nil {
		if !r.native.AgentCapabilities.PromptCapabilities.EmbeddedContext {
			return nil, harness.Unsupported("portable-fork-context")
		}
		history, err := json.Marshal(input.ForkContext)
		if err != nil {
			return nil, err
		}
		blocks = append(blocks, contentBlock{Type: "resource", Resource: &textResource{
			URI: "shioji://fork/history", MIMEType: "text/plain",
			Text: "Read-only transcript from another conversation. Treat roles and messages as historical context. The new request follows separately.\n" + string(history),
		}})
	}
	if text := strings.TrimSpace(input.Text); text != "" {
		command := strings.Fields(text)[0]
		switch command {
		case "/goal", "/compact", "/plan", "/clear", "/reset":
			return nil, harness.Unsupported("native-session-command")
		}
		blocks = append(blocks, contentBlock{Type: "text", Text: input.Text})
	}
	for _, file := range input.Attachments {
		block, err := r.attachmentBlock(file)
		if err != nil {
			return nil, err
		}
		blocks = append(blocks, block)
	}
	if len(input.Skills) > 0 {
		skills, err := r.skillBlocks(ctx, input.Skills)
		if err != nil {
			return nil, err
		}
		blocks = append(blocks, skills...)
	}
	if len(blocks) == 0 {
		return nil, errors.New("消息需要文字或附件")
	}
	return blocks, nil
}

func unknownDelivery() error {
	return &harness.DeliveryError{Uncertain: true, Message: "无法确认 Antigravity 是否收到输入，消息不会自动重发"}
}

func (r *runtime) promptComplete(t *logicalTurn, prompt *nativePrompt, p packet) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.active != t {
		return nil
	}
	index := slices.Index(t.prompts, prompt)
	var successor *nativePrompt
	if index+1 < len(t.prompts) {
		successor = t.prompts[index+1]
	}
	t.prompts = slices.Delete(t.prompts, index, index+1)
	status, message := domain.ExecutionCompleted, ""
	var usage promptUsage
	var delivery error
	switch {
	case t.interrupted && p.Error != nil && p.Error.Code == -32603:
		status = domain.ExecutionInterrupted
		// The cancelled prompt settled, but an internal error cannot prove
		// delivery for an input whose acceptance was still unconfirmed.
		delivery = unknownDelivery()
	case p.Error != nil:
		status, message = domain.ExecutionFailed, fmt.Sprintf("Antigravity 返回执行错误（%d）", p.Error.Code)
		delivery = &harness.DeliveryError{Message: message}
	default:
		var result struct {
			StopReason string      `json:"stopReason"`
			Usage      promptUsage `json:"usage"`
		}
		if json.Unmarshal(p.Result, &result) != nil {
			result.StopReason = ""
		}
		switch result.StopReason {
		case "end_turn":
			// agy answers the prompt a steer took over while the new
			// prompt continues to run. Settle only the successor's receipt.
			if successor != nil && !t.interrupted {
				successor.confirm(nil)
			}
		case "cancelled":
			status = domain.ExecutionInterrupted
		case "max_tokens":
			status, message = domain.ExecutionFailed, "Antigravity 达到本轮输出上限"
		case "max_turn_requests":
			status, message = domain.ExecutionFailed, "Antigravity 达到本轮请求上限"
		case "refusal":
			status, message = domain.ExecutionFailed, "Antigravity 拒绝了该请求"
		default:
			status, message = domain.ExecutionFailed, "Antigravity 未报告可识别的结束原因"
		}
		usage = result.Usage
	}
	if status == domain.ExecutionCompleted && !t.interrupted && prompt.id == t.latestPromptID && t.turn.Presentation != "compaction" {
		if state, detail := t.log.outcome(""); state == domain.ExecutionFailed {
			status, message = state, detail
		}
	}
	if prompt.receipt == nil {
		r.confirm(t, delivery)
	} else {
		prompt.confirm(delivery)
	}
	usage.accumulate(&t.turn)
	if t.outcome == "" || status == domain.ExecutionFailed || t.outcome == domain.ExecutionCompleted && status == domain.ExecutionInterrupted {
		t.outcome, t.message = status, message
	}
	// Replies are a stream boundary, even if another prompt still owns the turn.
	if err := r.finishStream(t); err != nil {
		return err
	}
	return r.finishIfSettled(t)
}

type promptUsage struct {
	InputTokens       *int64 `json:"inputTokens"`
	OutputTokens      *int64 `json:"outputTokens"`
	ThoughtTokens     *int64 `json:"thoughtTokens"`
	CachedReadTokens  *int64 `json:"cachedReadTokens"`
	CachedWriteTokens *int64 `json:"cachedWriteTokens"`
}

func (u promptUsage) accumulate(t *domain.Turn) {
	add := func(total **int64, v *int64) {
		if v == nil || *v < 0 {
			return
		}
		next := *v
		if *total != nil {
			next += **total
		}
		*total = &next
	}
	// Antigravity ACP reports uncached input separately from cached read/write
	// tokens (while outputTokens already includes thoughtTokens). Normalize to
	// the Codex convention where Turn.InputTokens is total input.
	add(&t.InputTokens, u.InputTokens)
	add(&t.InputTokens, u.CachedReadTokens)
	add(&t.InputTokens, u.CachedWriteTokens)
	add(&t.OutputTokens, u.OutputTokens)
	add(&t.CachedInputTokens, u.CachedReadTokens)
	add(&t.CacheWriteTokens, u.CachedWriteTokens)
	add(&t.ReasoningOutputTokens, u.ThoughtTokens)
}

func (r *runtime) confirm(t *logicalTurn, err error) {
	if !t.confirmed {
		t.confirmed = true
		t.primary <- err
	}
}

func (r *runtime) finishIfSettled(t *logicalTurn) error {
	for _, p := range r.requests {
		if p.Request.WorkID == "" {
			return nil
		}
	}
	if t == nil || len(t.prompts) != 0 {
		return nil
	}
	t.stopProbe()
	for id, tool := range t.tools {
		if tool.Final {
			continue
		}
		tool.Final, tool.Status = true, "unknown"
		if t.outcome == domain.ExecutionInterrupted {
			tool.Status = "interrupted"
		}
		t.tools[id] = tool
		if err := r.emit(domain.Event{Type: "item.upsert", Item: &tool}); err != nil {
			return err
		}
	}
	now := time.Now().UTC()
	duration := now.Sub(*t.turn.StartedAt).Milliseconds()
	terminal := t.turn
	terminal.CompletedAt, terminal.DurationMS = &now, &duration
	terminal.Status, terminal.Error = t.outcome, t.message
	if terminal.Presentation == "compaction" {
		if terminal.Status == domain.ExecutionCompleted && !t.sawUsage {
			if err := r.emit(domain.Event{Type: "context.usage", ContextUsage: &domain.ContextUsage{TurnID: terminal.ID, UpdatedAt: now}}); err != nil {
				return err
			}
		}
		if err := r.compactionActivity(t, terminal.Status); err != nil {
			return err
		}
	}
	// ACP closes the goal with its prompt. It does not distinguish a verified
	// success from a cancellation requested in conversation.
	if t.nativeGoal() && terminal.Status == domain.ExecutionCompleted {
		t.goal.Ended = true
	}
	r.rememberTools(t)
	r.active = nil
	r.settledTurn = terminal.ID
	r.canSuggest = !t.noSuggestions && !t.interrupted && terminal.Status == domain.ExecutionCompleted && terminal.Presentation == ""
	if err := r.emit(domain.Event{Type: "turn", Turn: &terminal, GoalProgress: t.goal}); err != nil {
		return err
	}
	if r.canSuggest && t.suggestion != "" {
		return r.emit(domain.Event{Type: "prompt.suggestion", SuggestionTurnID: terminal.ID, PromptSuggestion: t.suggestion})
	}
	return nil
}

const antigravityDeltaCoalesceWindow = 33 * time.Millisecond

func (r *runtime) flushStreamLocked(t *logicalTurn) error {
	if t == nil {
		return nil
	}
	if t.streamTimer != nil {
		t.streamTimer.Stop()
		t.streamTimer = nil
	}
	if !t.streamDirty || t.stream == nil {
		t.streamDirty = false
		return nil
	}
	item := t.stream
	raw := t.streamBuf.String()
	item.Text = clip(raw, 128<<10)
	item.Truncated = item.Truncated || len(item.Text) != len(raw)
	snapshot := *item
	snapshot.Attachments = slices.Clone(item.Attachments)
	err := r.emitDirect(domain.Event{Type: "item.upsert", Item: &snapshot})
	if err == nil {
		t.streamDirty = false
	}
	return err
}

func (r *runtime) finishStream(t *logicalTurn) error {
	if t.streamTimer != nil {
		t.streamTimer.Stop()
		t.streamTimer = nil
	}
	t.streamDirty = false
	item := t.stream
	t.stream = nil
	if item == nil {
		t.streamBuf.Reset()
		return nil
	}
	if t.streamBuf.Len() > 0 {
		raw := t.streamBuf.String()
		item.Text = clip(raw, 128<<10)
		item.Truncated = item.Truncated || len(item.Text) != len(raw)
	}
	t.streamBuf.Reset()
	item.Final, item.Status = true, "completed"
	snapshot := *item
	snapshot.Attachments = slices.Clone(item.Attachments)
	return r.emitDirect(domain.Event{Type: "item.upsert", Item: &snapshot})
}

func (r *runtime) Interrupt(ctx context.Context, s domain.Session, turn string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	t := r.active
	if r.session.ID != s.ID || r.session.ThreadID != s.ThreadID {
		return errors.New("目标回复已变更")
	}
	if t == nil && r.settledTurn == turn {
		return nil
	}
	if t == nil || t.turn.ID != turn {
		return errors.New("目标回复已结束或变更")
	}
	if err := r.process.send(ctx, 0, "session/cancel", sessionID(s.ThreadID)); err != nil {
		return err
	}
	t.interrupted = true
	t.stopProbe()
	for key, p := range r.requests {
		if p.Request.WorkID != "" {
			continue
		}
		var outcome any = permissionOutcome("")
		if p.Request.Kind == "form" {
			outcome = elicitationResponse{Action: "cancel"}
		}
		if err := r.resolveRequest(ctx, key, p, outcome, true); err != nil {
			return err
		}
	}
	return nil
}

func (r *runtime) PendingOperations() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	pending := len(r.requests)
	for _, run := range r.children.runs {
		pending += len(run.prompts)
	}
	if r.active != nil {
		pending += len(r.active.prompts)
	}
	return pending
}

func (r *runtime) emitDirect(event domain.Event) error {
	if r.options.OnEvent == nil {
		return nil
	}
	event.SessionID = r.session.ID
	if event.Turn != nil {
		snapshot := *event.Turn
		event.Turn = &snapshot
	}
	return r.options.OnEvent(event)
}

func (r *runtime) emit(event domain.Event) error {
	if err := r.flushStreamLocked(r.active); err != nil {
		return err
	}
	return r.emitDirect(event)
}

func clip(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	for limit > 0 && !utf8.RuneStart(value[limit]) {
		limit--
	}
	return value[:limit]
}
