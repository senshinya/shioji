package worker

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"shioji/internal/domain"
	"shioji/internal/protocol"
	"shioji/internal/store"
)

type orchestrationCoalescer struct {
	mu      sync.Mutex
	buckets map[string]*coalesceBucket
}

type coalesceBucket struct {
	entries    []domain.DelegationReportEntry
	firstAt    time.Time
	quietTimer *time.Timer
	maxTimer   *time.Timer
}

func newOrchestrationCoalescer() *orchestrationCoalescer {
	return &orchestrationCoalescer{buckets: map[string]*coalesceBucket{}}
}

func (c *orchestrationCoalescer) stopAll() {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, b := range c.buckets {
		if b.quietTimer != nil {
			b.quietTimer.Stop()
		}
		if b.maxTimer != nil {
			b.maxTimer.Stop()
		}
	}
	c.buckets = map[string]*coalesceBucket{}
}

func (c *orchestrationCoalescer) enqueue(parentID string, entry domain.DelegationReportEntry, quiet, maxWait time.Duration, flush func(string, []domain.DelegationReportEntry, int)) {
	if quiet <= 0 {
		quiet = time.Duration(domain.DefaultCoalesceQuietMS) * time.Millisecond
	}
	if maxWait < quiet {
		maxWait = time.Duration(domain.DefaultCoalesceMaxMS) * time.Millisecond
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	b, ok := c.buckets[parentID]
	if !ok {
		b = &coalesceBucket{firstAt: time.Now()}
		c.buckets[parentID] = b
		b.maxTimer = time.AfterFunc(maxWait, func() {
			c.flush(parentID, int(quiet/time.Millisecond), flush)
		})
	}
	// Collapse repeated progress only within the same task.
	replaced := false
	for i := range b.entries {
		if b.entries[i].TaskID == entry.TaskID && b.entries[i].ParentTurnID == entry.ParentTurnID && b.entries[i].ChildSessionID == entry.ChildSessionID && b.entries[i].DeviceID == entry.DeviceID {
			b.entries[i] = entry
			replaced = true
			break
		}
	}
	if !replaced {
		b.entries = append(b.entries, entry)
	}
	if b.quietTimer != nil {
		b.quietTimer.Stop()
	}
	b.quietTimer = time.AfterFunc(quiet, func() {
		c.flush(parentID, int(quiet/time.Millisecond), flush)
	})
}

func (c *orchestrationCoalescer) flush(parentID string, windowMS int, fn func(string, []domain.DelegationReportEntry, int)) {
	c.mu.Lock()
	b, ok := c.buckets[parentID]
	if !ok {
		c.mu.Unlock()
		return
	}
	delete(c.buckets, parentID)
	if b.quietTimer != nil {
		b.quietTimer.Stop()
	}
	if b.maxTimer != nil {
		b.maxTimer.Stop()
	}
	entries := append([]domain.DelegationReportEntry(nil), b.entries...)
	c.mu.Unlock()
	if len(entries) > 0 && fn != nil {
		fn(parentID, entries, windowMS)
	}
}

type workerOrchestrationController struct {
	s *Server
}

func (s *Server) orchestrationController() domain.OrchestrationController {
	return &workerOrchestrationController{s: s}
}

func (w *workerOrchestrationController) ListDevices(_ context.Context, _ string) ([]domain.OrchestrationDeviceSummary, error) {
	return w.s.orchestrationDevices()
}

func (w *workerOrchestrationController) ListRuntimes(_ context.Context, _, deviceID string) ([]domain.OrchestrationRuntimeSummary, error) {
	return w.s.orchestrationRuntimes(deviceID)
}

func (w *workerOrchestrationController) Delegate(ctx context.Context, callerSessionID string, in domain.OrchestrationDelegateInput) (domain.OrchestrationDelegateResult, error) {
	in.ParentSessionID = callerSessionID
	return w.s.orchestrationDelegate(ctx, in)
}

func (w *workerOrchestrationController) Send(ctx context.Context, callerSessionID string, in domain.OrchestrationSendInput) (domain.OrchestrationSendResult, error) {
	in.ParentSessionID = callerSessionID
	return w.s.orchestrationSend(ctx, in)
}

func (w *workerOrchestrationController) Inspect(ctx context.Context, callerSessionID string, q domain.OrchestrationInspectQuery) (domain.OrchestrationInspectResult, error) {
	q.ParentSessionID = callerSessionID
	if q.MessageRef != "" {
		if q.WaitMS != 0 || q.Activity || q.ResultRef != "" || q.ChildSessionID != "" || q.DeviceID != "" || q.Cursor != "" {
			return domain.OrchestrationInspectResult{}, errors.New("请单独指定消息引用")
		}
		text, err := w.s.store.FollowupMessage(callerSessionID, q.MessageRef)
		return domain.OrchestrationInspectResult{Detail: text}, err
	}
	result, err := w.s.inspectOrWait(ctx, q)
	if err != nil || q.Activity || q.ChildSessionID == "" || len(result.Children) != 1 {
		return result, err
	}
	child := result.Children[0]
	if err := ctx.Err(); err != nil {
		return domain.OrchestrationInspectResult{}, err
	}
	if !child.Active() && child.State != domain.DelegatedStateUnknown && result.NextCursor == "" {
		if err := w.s.store.AcknowledgeDelegationResult(child); err != nil {
			return domain.OrchestrationInspectResult{}, err
		}
		w.s.wakeQueue()
	}
	return result, nil
}

func (w *workerOrchestrationController) Stop(ctx context.Context, callerSessionID string, in domain.OrchestrationStopInput) (domain.OrchestrationStopResult, error) {
	in.ParentSessionID = callerSessionID
	return w.s.orchestrationStop(ctx, in)
}

func (w *workerOrchestrationController) Report(_ context.Context, callerSessionID string, in domain.OrchestrationReportInput) error {
	in.SessionID = callerSessionID
	return w.s.orchestrationReport(in)
}

func (s *Server) orchestrationDevices() ([]domain.OrchestrationDeviceSummary, error) {
	pol, err := s.store.OrchestrationPolicy()
	if err != nil {
		return nil, err
	}
	out := []domain.OrchestrationDeviceSummary{
		{
			DeviceID:  s.store.DeviceID(),
			Name:      localDeviceHostname(),
			Local:     true,
			Reachable: true,
			Transport: "local",
		},
	}
	for _, peer := range pol.Peers {
		if !peer.Enabled {
			continue
		}
		out = append(out, domain.OrchestrationDeviceSummary{
			DeviceID:          peer.DeviceID,
			Name:              peer.Name,
			Local:             false,
			Reachable:         false, // No authenticated delegation transport yet.
			Transport:         peer.Transport,
			AllowedWorkspaces: append([]string(nil), peer.AllowedWorkspaces...),
		})
	}
	return out, nil
}

func localDeviceHostname() string {
	return "本机 Mac"
}

func (s *Server) orchestrationRuntimes(deviceID string) ([]domain.OrchestrationRuntimeSummary, error) {
	if deviceID != "" && deviceID != s.store.DeviceID() {
		pol, err := s.store.OrchestrationPolicy()
		if err != nil {
			return nil, err
		}
		var found bool
		for _, peer := range pol.Peers {
			if peer.DeviceID == deviceID && peer.Enabled {
				found = true
				break
			}
		}
		if !found {
			return nil, errors.New("remote_hop_denied: 目标设备未在本机显式授予对等编排权限")
		}
		// Remote runtime catalogs are queried on demand when paired transport is live;
		// never replicated onto the local worker database.
		return []domain.OrchestrationRuntimeSummary{}, nil
	}

	ready := s.runtimeReadiness()
	var out []domain.OrchestrationRuntimeSummary
	for _, h := range ready.Harnesses {
		if h.IsCustomProfileProvider() {
			continue
		}
		defaultModel := ""
		for _, m := range h.Models {
			if m.Default || defaultModel == "" {
				defaultModel = m.ID
				if m.Default {
					break
				}
			}
		}
		summary := domain.OrchestrationRuntimeSummary{
			DeviceID:     s.store.DeviceID(),
			HarnessID:    h.ID,
			Name:         h.Name,
			Ready:        h.State == domain.RuntimeReady,
			DefaultModel: defaultModel,
			Permissions:  append([]string(nil), h.Permissions...),
			Capabilities: h.Capabilities,
		}
		if h.Profile != nil {
			summary.ProfileID = h.Profile.ID
			summary.UsageNotes = h.Profile.UsageNotes
			summary.SystemPrompt = h.Profile.SystemPrompt
		}
		out = append(out, summary)
	}
	return out, nil
}

func (s *Server) orchestrationDelegate(ctx context.Context, in domain.OrchestrationDelegateInput) (domain.OrchestrationDelegateResult, error) {
	var zero domain.OrchestrationDelegateResult
	if strings.TrimSpace(in.ParentSessionID) == "" {
		return zero, errors.New("缺少父会话标识")
	}
	if strings.TrimSpace(in.Title) == "" || strings.TrimSpace(in.Prompt) == "" {
		return zero, errors.New("委派子会话需要标题与任务提示词")
	}
	if in.DeviceID != "" && in.DeviceID != s.store.DeviceID() {
		return zero, errors.New("remote_delegation_unavailable: 目标 worker 尚不支持跨设备委派接纳")
	}
	if in.ClientOperationID != "" {
		if existing, ok, err := s.store.LookupDelegationReceipt(in.ClientOperationID, in); err != nil {
			return zero, err
		} else if ok {
			return domain.OrchestrationDelegateResult{Child: existing, Idempotent: true}, nil
		}
	}

	parent, err := s.store.SessionRecord(in.ParentSessionID)
	if err != nil {
		return zero, err
	}
	targetHarness := strings.TrimSpace(in.ProfileID)
	if targetHarness == "" {
		targetHarness = strings.TrimSpace(in.HarnessID)
	}
	if targetHarness == "" {
		targetHarness = parent.HarnessID
	}

	var supportedPerms []string
	var defaultModel string
	var profileSystemPrompt string
	if in.DeviceID == "" || in.DeviceID == s.store.DeviceID() {
		ready := s.runtimeReadiness()
		if h, ok := ready.ForHarness(targetHarness); ok {
			supportedPerms = h.Permissions
			for _, m := range h.Models {
				if m.Default || defaultModel == "" {
					defaultModel = m.ID
					if m.Default {
						break
					}
				}
			}
		}
		if prof, ok := s.agentProfile(targetHarness); ok {
			profileSystemPrompt = strings.TrimSpace(prof.SystemPrompt)
		}
	}

	targetWorkspace := strings.TrimSpace(in.WorkspaceID)
	if targetWorkspace == "" {
		targetWorkspace = parent.WorkspaceID
	}

	if targetWorkspace != parent.WorkspaceID {
		return zero, errors.New("委派必须使用父会话已授权的工作区")
	}
	adm, err := s.store.CheckDelegationAdmission(
		in.ParentSessionID,
		in.DeviceID,
		targetWorkspace,
		in.Permission,
		in.Isolation,
		parent.Context.CWD,
		supportedPerms,
	)
	if err != nil {
		return zero, err
	}

	// Ensure parent is marked orchestration-enabled so its resumed runtimes mount orch tools.
	if _, err = s.store.SetSessionOrchestrationEnabled(in.ParentSessionID, true); err != nil {
		return zero, err
	}
	parentTurnID := s.store.ActiveOrLatestTurnID(parent.ID)

	// Local authoritative delegation: reuse Shioji's own Submission + Worktree pipeline!
	model := strings.TrimSpace(in.Model)
	if model == "" {
		model = defaultModel
	}
	if model == "" {
		model = parent.Config.Model
	}
	prompt := strings.TrimSpace(in.Prompt)
	if profileSystemPrompt != "" {
		prompt = profileSystemPrompt + "\n\n" + prompt
	}
	opID := in.ClientOperationID
	if opID == "" {
		opID = "orch-delegate-" + domain.NewID()
	}
	var gitChoice domain.GitChoice
	if adm.Isolation == domain.IsolationWorktree {
		status, e := s.gitStatus(protocol.GitQuery{WorkspaceID: parent.WorkspaceID, SessionID: parent.ID})
		if e != nil {
			return zero, e
		}
		baseBranch := status.Branch
		if !status.Applicable || baseBranch == "" || baseBranch != parent.GitBranch || status.Head == "" {
			return zero, errors.New("父会话实际检出与委派基线不符")
		}
		gitChoice = domain.GitChoice{
			Branch:      baseBranch,
			NewWorktree: true,
		}
	}
	sub := domain.Submission{
		OperationID: opID,
		WorkspaceID: targetWorkspace,
		HarnessID:   targetHarness,
		Title:       strings.TrimSpace(in.Title),
		Lineage: &domain.SessionLineage{
			ParentSessionID: parent.ID,
			RootSessionID:   adm.RootID,
			Depth:           adm.Depth,
		},
		Text: prompt,
		Config: domain.RunConfig{
			Model:      model,
			Effort:     in.Effort,
			Permission: adm.Permission,
		},
		Git: gitChoice,
	}
	// Hold dispatch until the child and its watch are visible, even for a
	// runtime that completes immediately on its first input.
	if err := validateSubmission(sub); err != nil {
		return zero, err
	}
	sub.Origin = domain.InputAgent
	defer s.beginInputReceipt(sub.OperationID)()
	s.dispatchMu.Lock()
	defer s.dispatchMu.Unlock()
	now := time.Now().UTC()
	child := domain.DelegatedChild{
		ID:              domain.NewID(),
		ParentSessionID: parent.ID,
		ParentTurnID:    parentTurnID,
		RootSessionID:   adm.RootID,
		Depth:           adm.Depth,
		DeviceID:        s.store.DeviceID(),
		WorkspaceID:     targetWorkspace,
		Title:           strings.TrimSpace(in.Title),
		HarnessID:       targetHarness,
		ProfileID:       in.ProfileID,
		Model:           model,
		Isolation:       adm.Isolation,
		Permission:      adm.Permission,
		State:           domain.DelegatedStateRunning,
		Phase:           "已启动受管子会话",
		LastConfirmedAt: &now,
		StartedAt:       now,
	}
	op, err := s.prepareSubmissionLocked(sub, 0, false, nil, nil, &store.DelegatedInput{Child: child, Command: &in})
	if err != nil {
		return zero, err
	}
	_, _ = s.store.SetSessionOrchestrationEnabled(op.SessionID, adm.Depth < adm.Policy.MaxDepth)
	saved, err := s.store.DelegatedChildBySession(s.store.DeviceID(), op.SessionID)
	if err != nil {
		return zero, err
	}
	s.appendDelegationGroupItem(parent.ID, parentTurnID)
	return domain.OrchestrationDelegateResult{Child: saved}, nil
}

func (s *Server) appendDelegationGroupItem(parentSessionID, turnID string) {
	children, err := s.store.DelegatedChildren(parentSessionID)
	if err != nil || len(children) == 0 {
		return
	}
	if turnID == "" {
		turnID = s.store.ActiveOrLatestTurnID(parentSessionID)
	}
	turnChildren := children
	if turnID != "" {
		var scoped []domain.DelegatedChild
		for _, ch := range children {
			if ch.ParentTurnID == turnID {
				scoped = append(scoped, ch)
			}
		}
		if len(scoped) > 0 {
			turnChildren = scoped
		}
	}
	itemID := "delegation-group-" + parentSessionID
	if turnID != "" {
		itemID = "delegation-group:" + parentSessionID + ":" + turnID
	}
	_, _ = s.store.AppendStructuredItem(parentSessionID, domain.Item{
		ID:              itemID,
		TurnID:          turnID,
		Kind:            "delegation_group",
		Text:            fmt.Sprintf("已委派 %d 个受管子会话", len(turnChildren)),
		Status:          "completed",
		DelegationGroup: &domain.DelegationGroup{Children: turnChildren},
	})
}

func (s *Server) orchestrationSend(ctx context.Context, in domain.OrchestrationSendInput) (domain.OrchestrationSendResult, error) {
	var out domain.OrchestrationSendResult
	if strings.TrimSpace(in.ChildSessionID) == "" || strings.TrimSpace(in.Text) == "" {
		return out, errors.New("需要子会话标识与发送内容")
	}
	child, err := s.store.DelegatedChildBySession(in.DeviceID, in.ChildSessionID)
	if err != nil {
		return out, errors.New("未找到受管子会话")
	}
	if in.ParentSessionID != "" && child.ParentSessionID != in.ParentSessionID {
		return out, errors.New("只能向当前会话派生的子会话发送指令")
	}
	if child.Detached {
		return out, errors.New("该子会话已提升为独立会话，不再接受父会话控制")
	}
	if child.Remote {
		return out, errors.New("跨设备子会话的交互指令须由已连接目标设备的客户端直连提交")
	}
	if in.Mode != "" && !strings.EqualFold(in.Mode, "steer") && !strings.EqualFold(in.Mode, "queue") && !strings.EqualFold(in.Mode, "task") {
		return out, errors.New("无效的续派方式")
	}
	id := in.ClientOperationID
	if id == "" {
		id = "orch-send-" + domain.NewID()
	}
	defer s.beginInputReceipt(id)()
	s.dispatchMu.Lock()
	sub, err := s.sendFollowupLocked(ctx, child, id, in)
	s.dispatchMu.Unlock()
	if err != nil {
		return out, err
	}
	// Deferred adapters can wait on a tool call. Never hold dispatchMu or
	// keep the caller waiting indefinitely for that handoff.
	ctx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	result, err := s.store.FollowupReceipt(ctx, sub, true)
	if err != nil {
		return out, err
	}
	if result == nil {
		return out, errors.New("续派回执不可用")
	}
	return *result, nil
}

func (s *Server) sendFollowupLocked(ctx context.Context, child domain.DelegatedChild, id string, in domain.OrchestrationSendInput) (domain.Submission, error) {
	session, err := s.store.SessionRecord(child.SessionID)
	if err != nil {
		return domain.Submission{}, err
	}
	sub := domain.Submission{
		OperationID: id, WorkspaceID: session.WorkspaceID, SessionID: session.ID,
		HarnessID: session.HarnessID, Text: strings.TrimSpace(in.Text), Config: session.Config,
	}
	if err := validateSubmission(sub); err != nil {
		return sub, err
	}
	sub.Origin = domain.InputFollowup
	if in.ClientOperationID != "" {
		if receipt, err := s.store.FollowupReceipt(ctx, sub, false); err != nil || receipt != nil {
			return sub, err
		}
	}
	if in.TaskID != "" && in.TaskID != child.TaskID {
		return sub, errors.New("任务已替换，无法继续原任务")
	}
	parent, err := s.store.SessionRecord(child.ParentSessionID)
	if err != nil {
		return sub, err
	}
	if parent.Archived || parent.ContextChanged || parent.WorkspaceID != session.WorkspaceID || child.CancelRequested || child.CircuitBroken || child.State == domain.DelegatedStateUnknown {
		return sub, errors.New("父会话或委派状态不允许续派")
	}
	h, ok := s.runtimeReadiness().ForHarness(session.HarnessID)
	if !ok {
		return sub, errors.New("子会话运行环境不可用")
	}
	if _, err = domain.ValidateDelegatedPermission(parent.Config.Permission, session.Config.Permission, h.Permissions); err != nil {
		return sub, err
	}
	now := time.Now().UTC()
	child.CompletedAt = nil
	child.Latest = ""
	child.ParentTurnID = s.store.ActiveOrLatestTurnID(child.ParentSessionID)
	child.LastConfirmedAt = &now
	independent := strings.EqualFold(in.Mode, "task")
	if independent && (child.Active() || session.Status.Active()) {
		return sub, errors.New("独立任务需要等待上一任务结束")
	}
	if !session.Status.Active() {
		child.State, child.Phase = domain.DelegatedStateRunning, "已收到父会话续派指令"
		_, err = s.prepareSubmissionLocked(sub, 0, false, nil, nil, &store.DelegatedInput{Child: child, Independent: independent})
		return sub, err
	}
	// Reserve in the ordinary queue first. A definite refusal can release
	// the same message without losing the watch or resending an unknown input.
	if _, err = s.enqueueWithDelegationLocked(sub, &child); err != nil {
		return sub, err
	}
	if strings.EqualFold(in.Mode, "queue") || session.Status != domain.ExecutionRunning {
		return sub, nil
	}
	rt := s.currentRuntime(child.SessionID)
	if rt == nil || !rt.Readiness().Capabilities.Steer {
		return sub, nil
	}
	target, err := s.store.ReadyFollowupSteer(child.SessionID, id)
	if err != nil || target.TurnID == "" {
		return sub, err
	}
	// A race with turn completion leaves the original queue entry intact.
	// The durable receipt below determines the actual delivery.
	_, _ = s.steerLocked(protocol.SteerInput{Input: target.Input, TurnID: target.TurnID}, target.Revision)
	return sub, nil
}

func (s *Server) orchestrationInspect(q domain.OrchestrationInspectQuery) (domain.OrchestrationInspectResult, error) {
	return s.inspectOrWait(s.ctx, q)
}
func (s *Server) inspectOrWait(ctx context.Context, q domain.OrchestrationInspectQuery) (domain.OrchestrationInspectResult, error) {
	if q.WaitMS != 0 {
		if q.WaitMS < 0 || q.WaitMS > 30000 || q.ChildSessionID == "" || q.Cursor != "" || q.ResultRef != "" || q.MessageRef != "" {
			return domain.OrchestrationInspectResult{}, errors.New("等待仅适用于单个当前委派，最长 30000 毫秒")
		}
		return s.store.WaitDelegatedChild(ctx, q)
	}
	if q.Activity && (q.ChildSessionID == "" || q.ResultRef != "" || q.Cursor != "" || q.MessageRef != "") {
		return domain.OrchestrationInspectResult{}, errors.New("活动查询需要单独指定子会话")
	}
	if q.Cursor != "" && q.ChildSessionID == "" {
		return domain.OrchestrationInspectResult{}, errors.New("续读时请指定上次读取的子会话")
	}
	if q.ResultRef != "" && (q.ChildSessionID == "" || q.DeviceID == "") {
		return domain.OrchestrationInspectResult{}, errors.New("请指定结果对应的设备和子会话")
	}
	if q.ChildSessionID != "" {
		return s.store.InspectDelegatedChild(q)
	}
	children, err := s.store.DelegatedChildren(q.ParentSessionID)
	return domain.OrchestrationInspectResult{Children: children}, err
}

func (s *Server) orchestrationStop(ctx context.Context, in domain.OrchestrationStopInput) (domain.OrchestrationStopResult, error) {
	var out domain.OrchestrationStopResult
	if in.ParentSessionID == "" || in.ChildSessionID == "" && !in.Cascade {
		return out, errors.New("请指定父会话及停止范围")
	}
	out.Unconfirmed = make(map[string]string)
	targets, err := s.store.RequestDelegationStop(in)
	if err != nil {
		return out, err
	}
	s.wakeQueue()
	for _, ch := range targets {
		if ch.Remote {
			out.Unconfirmed[ch.SessionID] = "远端未确认停止"
			continue
		}
		if in.Cascade {
			sub, e := s.orchestrationStop(ctx, domain.OrchestrationStopInput{ParentSessionID: ch.SessionID, Cascade: true})
			if e != nil {
				return out, e
			}
			out.CancelRequested = append(out.CancelRequested, sub.CancelRequested...)
			out.Stopped = append(out.Stopped, sub.Stopped...)
			for id, reason := range sub.Unconfirmed {
				out.Unconfirmed[id] = reason
			}
		}
		if !ch.CancelRequested {
			continue
		}
		sess, e := s.store.SessionRecord(ch.SessionID)
		if e == nil && (sess.Status.Active() || sess.Completion != nil && sess.Completion.Pending) {
			turn := s.store.ActiveOrLatestTurnID(ch.SessionID)
			if sess.Status == domain.ExecutionStarting {
				turn = ""
			}
			e = s.interruptCurrentTurn(ch.SessionID, turn, &ch)
		}
		current, readErr := s.store.DelegatedChildBySession(ch.DeviceID, ch.SessionID)
		switch {
		case readErr != nil:
			out.Unconfirmed[ch.SessionID] = readErr.Error()
		case current.State == domain.DelegatedStateStopped:
			out.Stopped = append(out.Stopped, ch.SessionID)
		case e != nil:
			out.Unconfirmed[ch.SessionID] = e.Error()
		case sess.Status.NeedsRecovery():
			out.Unconfirmed[ch.SessionID] = "请核对运行状态"
		case current.CancelRequested:
			out.CancelRequested = append(out.CancelRequested, ch.SessionID)
		default:
			out.Unconfirmed[ch.SessionID] = current.Phase
		}
	}
	return out, nil
}

func (s *Server) orchestrationReport(in domain.OrchestrationReportInput) error {
	if strings.TrimSpace(in.SessionID) == "" || strings.TrimSpace(in.Summary) == "" {
		return errors.New("汇报需要会话标识与摘要")
	}
	// A tool report authenticates the child session, not its input operation.
	// Only a terminal turn joined to its receipt may settle a delegation.
	state := "interim"
	if strings.EqualFold(strings.TrimSpace(in.Kind), "blocked") {
		state = "blocked"
	}
	child, err := s.store.RecordDelegationProgress(in.SessionID, strings.TrimSpace(in.Summary), state == "blocked")
	if err != nil {
		return err
	}
	if child.ID != "" {
		s.enqueueDelegationReport(child, state, strings.TrimSpace(in.PendingWork), strings.TrimSpace(in.Summary))
	}
	return nil
}

func (s *Server) enqueueDelegationReport(child domain.DelegatedChild, reportState, pendingWork, summary string) {
	if s.orchCoalescer == nil {
		return
	}
	pol, err := s.store.OrchestrationPolicy()
	if err != nil {
		pol = domain.DefaultOrchestrationPolicy()
	}
	entry := domain.DelegationReportEntry{TaskID: child.TaskID,
		ParentTurnID:   child.ParentTurnID,
		ChildSessionID: child.SessionID,
		DeviceID:       child.DeviceID,
		DeviceName:     child.DeviceName,
		Remote:         child.Remote,
		Title:          child.Title,
		HarnessID:      child.HarnessID,
		Branch:         child.Branch,
		State:          reportState,
		PendingWork:    pendingWork,
		AddedLines:     child.AddedLines,
		DeletedLines:   child.DeletedLines,
		Summary:        summary,
	}
	s.orchCoalescer.enqueue(
		child.ParentSessionID,
		entry,
		time.Duration(pol.CoalesceQuietMS)*time.Millisecond,
		time.Duration(pol.CoalesceMaxMS)*time.Millisecond,
		s.flushDelegationBatch,
	)
}

func (s *Server) flushDelegationBatch(parentID string, entries []domain.DelegationReportEntry, windowMS int) {
	if s.ctx.Err() != nil || len(entries) == 0 {
		return
	}
	// The timer is shared, but a history row belongs to exactly one parent turn.
	groups := make(map[string][]domain.DelegationReportEntry)
	var order []string
	for _, entry := range entries {
		if _, ok := groups[entry.ParentTurnID]; !ok {
			order = append(order, entry.ParentTurnID)
		}
		groups[entry.ParentTurnID] = append(groups[entry.ParentTurnID], entry)
	}
	for _, turn := range order {
		entries := groups[turn]
		report := domain.DelegationBatchReport{
			CoalesceWindowMS: windowMS,
			Events:           entries,
		}
		var lines []string
		for _, ev := range entries {
			line := fmt.Sprintf("- [%s] %s", ev.State, ev.Title)
			if ev.Branch != "" {
				line += " (" + ev.Branch + ")"
			}
			if ev.Summary != "" {
				line += ": " + ev.Summary
			}
			lines = append(lines, line)
		}
		_, err := s.store.AppendStructuredItem(parentID, domain.Item{
			ID:               "delegation-report-" + domain.NewID(),
			TurnID:           turn,
			Kind:             "delegation_batch_report",
			Text:             fmt.Sprintf("已合批接收 %d 个子会话汇报：\n%s", len(entries), strings.Join(lines, "\n")),
			Status:           "completed",
			DelegationReport: &report,
		})
		if err != nil && s.ctx.Err() == nil {
			log.Printf("save delegation report: %v", err)
		}
	}
	// A report is informational until an automatic continuation really starts.
	// Consult durable watch membership, including ACKs received during the timer.
	if changed, err := s.store.FlushDelegationResults(parentID); err != nil {
		if s.ctx.Err() == nil {
			log.Printf("flush delegation results: %v", err)
		}
	} else if changed {
		s.wakeQueue()
	}
}

func (s *Server) orchestrationWorktreeMerge(in domain.OrchestrationWorktreeActionInput) (domain.OrchestrationWorktreeActionResult, error) {
	return s.delegatedWorktreeAction(in, false)
}

func (s *Server) orchestrationWorktreeDiscard(in domain.OrchestrationWorktreeActionInput) (domain.OrchestrationWorktreeActionResult, error) {
	return s.delegatedWorktreeAction(in, true)
}

// Reserve both checkouts and their common Git directory together. A directory
// saved on a delegation is an execution path, possibly below the worktree root.
func (s *Server) delegatedWorktreeAction(in domain.OrchestrationWorktreeActionInput, discard bool) (domain.OrchestrationWorktreeActionResult, error) {
	var zero domain.OrchestrationWorktreeActionResult
	s.dispatchMu.Lock()
	defer s.dispatchMu.Unlock()
	child, err := s.store.DelegatedChildBySession(s.store.DeviceID(), in.ChildSessionID)
	if err != nil || child.ParentSessionID != in.ParentSessionID || child.Remote || child.Detached || child.Isolation != domain.IsolationWorktree || child.Branch == "" || child.WorktreePath == "" {
		return zero, errors.New("未找到当前父会话所属的本机独立工作树")
	}
	if child.Active() || child.CancelRequested || child.State == domain.DelegatedStateUnknown {
		return zero, errors.New("子会话尚未确认结束")
	}
	parent, err := s.store.SessionRecord(child.ParentSessionID)
	if err != nil {
		return zero, err
	}
	session, err := s.store.SessionRecord(child.SessionID)
	if err != nil {
		return zero, err
	}
	if parent.WorkspaceID != child.WorkspaceID || session.WorkspaceID != child.WorkspaceID || session.Context.CWD != child.WorktreePath || session.ContextChanged || parent.ContextChanged || !session.Lineage.IsDelegated() || session.Lineage.ParentSessionID != parent.ID {
		return zero, errors.New("委派的工作区或执行上下文已改变")
	}
	target := strings.TrimSpace(in.TargetBranch)
	if target == "" {
		target = parent.GitBranch
	}
	dst, err := s.queryGitOutsideDispatch(s.ctx, parent.Context.CWD)
	if err != nil {
		return zero, err
	}
	src, err := s.queryGitOutsideDispatch(s.ctx, child.WorktreePath)
	if err != nil {
		return zero, err
	}
	if !dst.Applicable || !src.Applicable || src.Checkout == dst.Checkout || src.CommonDir != dst.CommonDir || src.Branch != child.Branch || src.Head == "" || src.Dirty {
		return zero, errors.New("子工作树归属、分支或清洁状态不符合要求")
	}
	if !discard && (target == "" || target != parent.GitBranch || target != dst.Branch || dst.Head == "" || dst.Dirty) {
		return zero, errors.New("合并目标与父会话检出不一致或存在未提交改动")
	}
	release, err := s.beginGitTransition(dst.Checkout, dst.CommonDir, src.Checkout)
	if err != nil {
		return zero, err
	}
	defer release()
	owned, err := s.store.OwnedWorktrees()
	if err != nil {
		return zero, err
	}
	var record store.OwnedWorktree
	for _, w := range owned {
		if w.Path == src.Checkout && w.Branch == src.Branch && w.CommonDir == src.CommonDir && !w.Removed {
			record = w
			break
		}
	}
	if record.Path == "" || s.ownedWorktreePath(record) != nil {
		return zero, errors.New("未能验证工作树归属")
	}
	if err = s.checkoutGuard(src, ""); err != nil {
		return zero, err
	}
	if !discard {
		if err = s.checkoutGuard(dst, ""); err != nil {
			return zero, err
		}
	}
	for _, before := range []domain.GitStatus{src, dst} {
		after, e := s.queryGitOutsideDispatch(s.ctx, before.Checkout)
		if e != nil {
			return zero, e
		}
		if before.Checkout != after.Checkout || before.CommonDir != after.CommonDir || before.Branch != after.Branch || before.Head != after.Head || before.Dirty != after.Dirty {
			return zero, errors.New("工作树或提交已变化，请重新核对")
		}
	}
	current, e := s.store.DelegatedChildBySession(child.DeviceID, child.SessionID)
	if e != nil || current.ID != child.ID || current.Revision != child.Revision || current.Detached {
		return zero, errors.New("委派已变化，请重新核对")
	}
	for _, before := range []domain.Session{parent, session} {
		now, e := s.store.SessionRecord(before.ID)
		if e != nil || now.Context.CWD != before.Context.CWD || now.ContextChanged || now.ExecutionGuard != "" || now.Status.NeedsRecovery() || now.Archived != before.Archived {
			return zero, errors.New("会话执行上下文需要重新核对")
		}
	}
	if err = s.updateAdmission(); err != nil {
		return zero, err
	}
	defer s.invalidateGitDirCaches()
	out := domain.OrchestrationWorktreeActionResult{ChildSessionID: child.SessionID, Branch: src.Branch}
	if discard {
		if _, err = s.gitRunOutsideDispatch(s.ctx, dst.Checkout, "worktree", "remove", src.Checkout); err != nil {
			return zero, err
		}
		record.Head, record.Removed = src.Head, true
		if err = s.store.SaveOwnedWorktree(record); err != nil {
			return zero, fmt.Errorf("工作树已移除，保存回执失败：%w", err)
		}
		out.Cleaned, out.Message = true, "已清理独立工作树，保留分支"
		return out, nil
	}
	args := []string{"merge", "--no-ff", src.Head, "-m", fmt.Sprintf("Merge orchestrated worktree %s (%s)", src.Branch, child.Title)}
	switch strings.ToLower(in.Strategy) {
	case "", "merge":
	case "cherry-pick":
		args = []string{"cherry-pick", src.Head}
	default:
		return zero, errors.New("未知的合并策略")
	}
	if _, err = s.gitRunOutsideDispatch(s.ctx, dst.Checkout, args...); err != nil {
		return zero, fmt.Errorf("合并失败，已保留工作树供核对：%w", err)
	}
	after, err := s.queryGitOutsideDispatch(s.ctx, dst.Checkout)
	if err != nil || after.Branch != target || after.Head == "" || after.CommonDir != dst.CommonDir || after.Checkout != dst.Checkout || after.Dirty || !s.isGitAncestorOutsideDispatch(s.ctx, dst.Checkout, dst.Head, after.Head) || (args[0] == "merge" && !s.isGitAncestorOutsideDispatch(s.ctx, dst.Checkout, src.Head, after.Head)) {
		return zero, errors.New("Git 已执行，无法确认合并结果，请核对仓库后再操作")
	}
	out.TargetBranch, out.Commit = after.Branch, after.Head
	out.Message = fmt.Sprintf("已将 %s 合并至 %s", src.Branch, after.Branch)
	return out, nil
}

// orchestrationClearFinished archives and clears settled, un-detached temporary
// children for one parent session, skipping any local worktree with uncommitted
// changes (3-guard safety).
func (s *Server) orchestrationClearFinished(in domain.OrchestrationClearFinishedInput) (domain.OrchestrationClearFinishedResult, error) {
	var out domain.OrchestrationClearFinishedResult
	if strings.TrimSpace(in.ParentSessionID) == "" {
		return out, errors.New("缺少父会话标识")
	}
	children, err := s.store.DelegatedChildren(in.ParentSessionID)
	if err != nil {
		return out, err
	}
	for _, ch := range children {
		if ch.Detached || ch.Active() || ch.CircuitBroken {
			continue
		}
		if ch.State != domain.DelegatedStateCompleted && ch.State != domain.DelegatedStateStopped {
			continue
		}
		if ready, e := s.store.CanClearDelegation(ch); e != nil || !ready {
			out.Skipped = append(out.Skipped, ch.SessionID)
			continue
		}
		if !ch.Remote && ch.Isolation == domain.IsolationWorktree && ch.WorktreePath != "" {
			if _, err := s.orchestrationWorktreeDiscard(domain.OrchestrationWorktreeActionInput{
				ParentSessionID: in.ParentSessionID,
				ChildSessionID:  ch.SessionID,
			}); err != nil {
				out.Skipped = append(out.Skipped, ch.SessionID)
				continue
			}
		}
		if err := s.store.ClearFinishedDelegation(ch); err != nil {
			out.Skipped = append(out.Skipped, ch.SessionID)
			continue
		}
		out.Cleared = append(out.Cleared, ch.SessionID)
	}
	if len(out.Skipped) > 0 {
		out.Message = fmt.Sprintf("已清理 %d 个，保留 %d 个未能安全清理的子会话", len(out.Cleared), len(out.Skipped))
	} else {
		out.Message = fmt.Sprintf("已清理 %d 个已完成子会话", len(out.Cleared))
	}
	return out, nil
}
