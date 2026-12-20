package worker

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"shioji/internal/domain"
	"shioji/internal/protocol"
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
	// Deduplicate by childSessionId so the latest state wins within the window.
	replaced := false
	for i := range b.entries {
		if b.entries[i].ParentTurnID == entry.ParentTurnID && b.entries[i].ChildSessionID == entry.ChildSessionID && b.entries[i].DeviceID == entry.DeviceID {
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

func (w *workerOrchestrationController) Send(ctx context.Context, callerSessionID string, in domain.OrchestrationSendInput) error {
	in.ParentSessionID = callerSessionID
	return w.s.orchestrationSend(ctx, in)
}

func (w *workerOrchestrationController) Inspect(ctx context.Context, callerSessionID string, q domain.OrchestrationInspectQuery) (domain.OrchestrationInspectResult, error) {
	q.ParentSessionID = callerSessionID
	if q.MessageRef != "" {
		if q.ResultRef != "" || q.ChildSessionID != "" || q.DeviceID != "" || q.Cursor != "" {
			return domain.OrchestrationInspectResult{}, errors.New("请单独指定消息引用")
		}
		text, err := w.s.store.FollowupMessage(callerSessionID, q.MessageRef)
		return domain.OrchestrationInspectResult{Detail: text}, err
	}
	result, err := w.s.orchestrationInspect(q)
	if err != nil || q.ChildSessionID == "" || len(result.Children) != 1 {
		return result, err
	}
	child := result.Children[0]
	if err := ctx.Err(); err != nil {
		return domain.OrchestrationInspectResult{}, err
	}
	if !child.Active() {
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
			Reachable:         peer.Address != "",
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
	_, _ = s.store.SetSessionOrchestrationEnabled(in.ParentSessionID, true)
	parentTurnID := s.store.ActiveOrLatestTurnID(parent.ID)

	if adm.Remote {
		now := time.Now().UTC()
		remoteSessionID := "remote-" + domain.NewID()
		child := domain.DelegatedChild{
			ID:              domain.NewID(),
			ParentSessionID: parent.ID,
			ParentTurnID:    parentTurnID,
			RootSessionID:   adm.RootID,
			Depth:           adm.Depth,
			DeviceID:        adm.Peer.DeviceID,
			DeviceName:      adm.Peer.Name,
			Remote:          true,
			WorkspaceID:     targetWorkspace,
			SessionID:       remoteSessionID,
			Title:           strings.TrimSpace(in.Title),
			HarnessID:       targetHarness,
			ProfileID:       in.ProfileID,
			Model:           in.Model,
			Isolation:       adm.Isolation,
			Permission:      adm.Permission,
			State:           domain.DelegatedStateStarting,
			Phase:           fmt.Sprintf("已向 %s 发起单跳跨设备委派（摘要镜像）", adm.Peer.Name),
			LastConfirmedAt: &now,
			StartedAt:       now,
		}
		saved, err := s.store.StartDelegation(child)
		if err != nil {
			return zero, err
		}
		_ = s.store.RecordDelegationReceipt(in.ClientOperationID, parent.ID, in, saved)
		s.appendDelegationGroupItem(parent.ID, parentTurnID)
		return domain.OrchestrationDelegateResult{Child: saved}, nil
	}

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
		baseBranch := strings.TrimSpace(parent.GitBranch)
		if status, statusErr := s.gitStatus(protocol.GitQuery{SessionID: parent.ID}); statusErr == nil && status.Applicable && strings.TrimSpace(status.Branch) != "" {
			baseBranch = strings.TrimSpace(status.Branch)
		}
		if baseBranch == "" {
			baseBranch = strings.TrimSpace(parent.Context.Branch)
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
	op, err := s.prepareSubmissionLocked(sub, 0, false, nil, nil, &child)
	if err != nil {
		return zero, err
	}
	_, _ = s.store.SetSessionOrchestrationEnabled(op.SessionID, adm.Depth < adm.Policy.MaxDepth)
	saved, err := s.store.DelegatedChildBySession(s.store.DeviceID(), op.SessionID)
	if err != nil {
		return zero, err
	}
	_ = s.store.RecordDelegationReceipt(in.ClientOperationID, parent.ID, in, saved)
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

func (s *Server) orchestrationSend(_ context.Context, in domain.OrchestrationSendInput) error {
	if strings.TrimSpace(in.ChildSessionID) == "" || strings.TrimSpace(in.Text) == "" {
		return errors.New("需要子会话标识与发送内容")
	}
	child, err := s.store.DelegatedChildBySession(in.DeviceID, in.ChildSessionID)
	if err != nil {
		return errors.New("未找到受管子会话")
	}
	if in.ParentSessionID != "" && child.ParentSessionID != in.ParentSessionID {
		return errors.New("只能向当前会话派生的子会话发送指令")
	}
	if child.Detached {
		return errors.New("该子会话已提升为独立会话，不再接受父会话控制")
	}
	if child.Remote {
		return errors.New("跨设备子会话的交互指令须由已连接目标设备的客户端直连提交")
	}
	childSess, err := s.store.SessionRecord(child.SessionID)
	if err != nil {
		return err
	}
	opID := in.ClientOperationID
	if opID == "" {
		opID = "orch-send-" + domain.NewID()
	}
	sub := domain.Submission{
		OperationID: opID,
		WorkspaceID: childSess.WorkspaceID,
		SessionID:   childSess.ID,
		HarnessID:   childSess.HarnessID,
		Text:        strings.TrimSpace(in.Text),
		Config:      childSess.Config,
	}
	if err := validateSubmission(sub); err != nil {
		return err
	}
	sub.Origin = domain.InputFollowup
	defer s.beginInputReceipt(sub.OperationID)()
	s.dispatchMu.Lock()
	defer s.dispatchMu.Unlock()
	now := time.Now().UTC()
	child.CompletedAt = nil
	child.Latest = ""
	child.ParentTurnID = s.store.ActiveOrLatestTurnID(child.ParentSessionID)
	child.LastConfirmedAt = &now
	if !childSess.Status.Active() || !strings.EqualFold(in.Mode, "queue") {
		child.State, child.Phase = domain.DelegatedStateRunning, "已收到父会话续派指令"
		_, err = s.prepareSubmissionLocked(sub, 0, false, nil, nil, &child)
		if err == nil || !childSess.Status.Active() {
			return err
		}
	}
	child.State, child.Phase = domain.DelegatedStateWaiting, "已排队等待继续执行"
	_, err = s.enqueueWithDelegationLocked(sub, &child)
	return err
}

func (s *Server) orchestrationInspect(q domain.OrchestrationInspectQuery) (domain.OrchestrationInspectResult, error) {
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

func (s *Server) orchestrationStop(_ context.Context, in domain.OrchestrationStopInput) (domain.OrchestrationStopResult, error) {
	children, err := s.store.DelegatedChildren(in.ParentSessionID)
	if err != nil {
		return domain.OrchestrationStopResult{}, err
	}
	// Cancel the whole selection atomically. Cancelling one watch at a time
	// could release a sibling's wake in the middle of a cascade.
	var targets []domain.DelegatedChild
	var ids []string
	for _, ch := range children {
		if ch.Detached || (in.ChildSessionID == "" && !in.Cascade) || (in.ChildSessionID != "" && ch.SessionID != in.ChildSessionID) {
			continue
		}
		targets = append(targets, ch)
		ids = append(ids, ch.SessionID)
	}
	if err := s.store.SettleDelegationWatches(in.ParentSessionID, ids, "cancelled"); err != nil {
		return domain.OrchestrationStopResult{}, err
	}
	s.wakeQueue()
	var stopped []string
	now := time.Now().UTC()
	for _, ch := range targets {
		if !ch.Remote {
			turnID := s.store.ActiveOrLatestTurnID(ch.SessionID)
			if err := s.interruptTurn(ch.SessionID, turnID); err != nil && turnID != "" {
				_ = s.interruptTurn(ch.SessionID, "")
			}
			// Recursively stop Depth 2 grandchildren when cascading.
			if in.Cascade {
				subRes, _ := s.orchestrationStop(context.Background(), domain.OrchestrationStopInput{
					ParentSessionID: ch.SessionID,
					Cascade:         true,
				})
				stopped = append(stopped, subRes.Stopped...)
			}
		}
		if ch.Active() {
			ch.State = domain.DelegatedStateStopped
			ch.Phase = "已停止"
			ch.CompletedAt = &now
			_, _ = s.store.UpsertDelegatedChild(ch)
			stopped = append(stopped, ch.SessionID)
		}
	}
	return domain.OrchestrationStopResult{Stopped: stopped}, nil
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
	entry := domain.DelegationReportEntry{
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

// Same-repo Worktree Merge & Discard (strictly forbids cross-device / cross-repo merges
// and never auto-stashes or force-resets dirty checkouts).
func (s *Server) orchestrationWorktreeMerge(in domain.OrchestrationWorktreeActionInput) (domain.OrchestrationWorktreeActionResult, error) {
	var zero domain.OrchestrationWorktreeActionResult
	child, err := s.store.DelegatedChildBySession(s.store.DeviceID(), in.ChildSessionID)
	if err != nil {
		return zero, errors.New("未找到本机受管子会话，跨设备仓库不可直接合并")
	}
	if child.Remote || child.DeviceID != s.store.DeviceID() {
		return zero, errors.New("跨设备子会话归属独立仓库，不能与本机工作区混并")
	}
	if child.Isolation != domain.IsolationWorktree || child.Branch == "" {
		return zero, errors.New("该子会话未使用独立 Worktree 分支")
	}
	parent, err := s.store.SessionRecord(child.ParentSessionID)
	if err != nil {
		return zero, err
	}
	if parent.WorkspaceID != child.WorkspaceID {
		return zero, errors.New("子会话属于不同工作区仓库，请在其所属工作区独立审阅合并")
	}
	if child.Active() {
		return zero, errors.New("子会话仍在运行，请等待其完成或先停止后再合并")
	}
	targetBranch := strings.TrimSpace(in.TargetBranch)
	if targetBranch == "" {
		targetBranch = strings.TrimSpace(parent.GitBranch)
	}
	if targetBranch == "" {
		targetBranch = strings.TrimSpace(parent.Context.Branch)
	}
	if targetBranch == "" {
		return zero, errors.New("无法确定目标合并分支")
	}
	// Verify main checkout is completely clean before merging (never auto-stash).
	statusOut, err := gitRun(s.ctx, parent.Context.CWD, "status", "--porcelain")
	if err != nil {
		return zero, fmt.Errorf("检查主工作区状态失败：%v", err)
	}
	if strings.TrimSpace(statusOut) != "" {
		return zero, errors.New("主工作区存在未提交改动，请先提交或清理后再合并（绝不自动 stash）")
	}
	cmdArgs := []string{"merge", "--no-ff", child.Branch, "-m", fmt.Sprintf("Merge orchestrated worktree %s (%s)", child.Branch, child.Title)}
	if strings.EqualFold(in.Strategy, "cherry-pick") {
		cmdArgs = []string{"cherry-pick", child.Branch}
	}
	if _, err := gitRun(s.ctx, parent.Context.CWD, cmdArgs...); err != nil {
		return zero, fmt.Errorf("合并分支 %s 冲突或失败，已保留原 worktree 供处理：%v", child.Branch, err)
	}
	headOut, _ := gitRun(s.ctx, parent.Context.CWD, "rev-parse", "--short", "HEAD")
	return domain.OrchestrationWorktreeActionResult{
		ChildSessionID: child.SessionID,
		Branch:         child.Branch,
		TargetBranch:   targetBranch,
		Commit:         strings.TrimSpace(headOut),
		Message:        fmt.Sprintf("已将 %s 合并至 %s", child.Branch, targetBranch),
	}, nil
}

func (s *Server) orchestrationWorktreeDiscard(in domain.OrchestrationWorktreeActionInput) (domain.OrchestrationWorktreeActionResult, error) {
	var zero domain.OrchestrationWorktreeActionResult
	child, err := s.store.DelegatedChildBySession(s.store.DeviceID(), in.ChildSessionID)
	if err != nil {
		return zero, errors.New("未找到本机受管子会话")
	}
	if child.Remote || child.DeviceID != s.store.DeviceID() {
		return zero, errors.New("跨设备 Worktree 须在其所属设备直接操作")
	}
	if child.Isolation != domain.IsolationWorktree || child.WorktreePath == "" {
		return zero, errors.New("该子会话没有可清理的独立 Worktree")
	}
	if child.Active() {
		return zero, errors.New("子会话仍在运行，请先停止后再丢弃 Worktree")
	}
	parent, err := s.store.SessionRecord(child.ParentSessionID)
	if err != nil {
		return zero, err
	}
	if filepath.Clean(child.WorktreePath) == filepath.Clean(parent.Context.CWD) {
		return zero, errors.New("拒绝清理主工作区目录")
	}
	if _, statErr := os.Stat(child.WorktreePath); !os.IsNotExist(statErr) {
		// Three-guard safety: refuse removing a worktree with uncommitted files silently.
		statusOut, statusErr := gitRun(s.ctx, child.WorktreePath, "status", "--porcelain")
		if statusErr == nil && strings.TrimSpace(statusOut) != "" {
			return zero, errors.New("该 Worktree 仍有未提交改动，为防误删已拒绝自动清理")
		}
		if _, err := gitRun(s.ctx, parent.Context.CWD, "worktree", "remove", child.WorktreePath); err != nil {
			return zero, fmt.Errorf("清理 Worktree 失败：%v", err)
		}
	}
	return domain.OrchestrationWorktreeActionResult{
		ChildSessionID: child.SessionID,
		Branch:         child.Branch,
		Cleaned:        true,
		Message:        "已安全清理独立 Worktree",
	}, nil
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
		if !ch.Remote && ch.Isolation == domain.IsolationWorktree && ch.WorktreePath != "" {
			if _, err := s.orchestrationWorktreeDiscard(domain.OrchestrationWorktreeActionInput{
				ParentSessionID: in.ParentSessionID,
				ChildSessionID:  ch.SessionID,
			}); err != nil {
				out.Skipped = append(out.Skipped, ch.SessionID)
				continue
			}
		}
		if !ch.Remote {
			if sess, err := s.store.SessionRecord(ch.SessionID); err == nil && !sess.Archived {
				_, _ = s.store.SetSessionArchived(sess.ID, sess.Revision, true)
			}
		}
		if err := s.store.RemoveDelegatedChild(ch.ID); err != nil {
			out.Skipped = append(out.Skipped, ch.SessionID)
			continue
		}
		out.Cleared = append(out.Cleared, ch.SessionID)
	}
	if len(out.Skipped) > 0 {
		out.Message = fmt.Sprintf("已清理 %d 个，保留 %d 个含未提交改动的子会话", len(out.Cleared), len(out.Skipped))
	} else {
		out.Message = fmt.Sprintf("已清理 %d 个已完成子会话", len(out.Cleared))
	}
	return out, nil
}
