package antigravity

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"shioji/internal/domain"
	"shioji/internal/harness"
)

// An AGY launch is owned by its parent, not an addressable ACP session.
// Only a native idle report authorizes resuming the exact child. Cancellation
// and steering are restricted to prompts on the separately resumed session.
type childRun struct {
	prompts  []*nativePrompt
	stopping bool
	text     string
}

func (r *runtime) childByID(id string) (domain.WorkActivity, bool) {
	for _, w := range r.children.works {
		if w.ID == id && !w.Retired && w.OriginRef == r.session.ThreadID {
			return w, true
		}
	}
	return domain.WorkActivity{}, false
}

func (r *runtime) SendWork(ctx context.Context, s domain.Session, in domain.WorkInput) error {
	if !r.Observes(s) || s.ID != in.SessionID || strings.TrimSpace(in.Text) == "" {
		return harness.Unsupported("independent-work-input")
	}
	receipt := make(chan error, 1)
	r.direct.Lock()
	err := r.startChildInput(ctx, s, in, receipt)
	r.direct.Unlock()
	if err != nil {
		return err
	}
	select {
	case err := <-receipt:
		return err
	case <-ctx.Done():
		return unknownDelivery()
	case <-r.Done():
		return unknownDelivery()
	}
}
func (r *runtime) startChildInput(ctx context.Context, s domain.Session, in domain.WorkInput, receipt chan error) error {
	blocks, err := r.promptContent(ctx, harness.TurnInput{Text: in.Text})
	if err != nil {
		return err
	}
	r.mu.Lock()
	w, ok := r.childByID(in.WorkID)
	run := r.children.runs[w.Reference]
	cached, bound := r.children.bound[w.Reference]
	valid := ok && r.session.ThreadID == s.ThreadID && r.session.ID == s.ID && r.ExecutionReady()
	if in.Mode == "steer" {
		valid = valid && w.CanSteer && run != nil && !run.stopping
	} else {
		valid = valid && in.Mode == "continue" && w.CanContinue && run == nil && r.active == nil && !r.PermissionRequiresRestart(s.Config)
	}
	root := w
	for depth := 1; root.ParentID != "" && valid; depth++ {
		if depth >= 4 {
			valid = false
			break
		}
		root, valid = r.childByID(root.ParentID)
	}
	r.mu.Unlock()
	if !valid {
		return errors.New("子任务不可用或父会话仍在执行")
	}
	id := w.Reference
	if run == nil {
		// Recheck the on-disk parent chain immediately before opening the thread.
		obs := observeChildren(r.skillProfile, s.ThreadID, []string{root.Reference}, map[string]bool{"id:" + root.Reference: true})
		if !slices.ContainsFunc(obs, func(o childObservation) bool { return o.id == id && o.idle }) {
			return errors.New("没有可确认的子任务空闲记录")
		}
		// Do not attach the parent's private history, orchestration or goal tools.
		child := runtime{process: r.process, native: r.native, nativeYOLO: r.nativeYOLO}
		cfg := cached
		if !bound {
			var err error
			cfg, err = child.bind(ctx, s, id)
			if err != nil {
				return err
			}
		}
		child.session = s
		child.session.ThreadID = id
		child.cfg = cfg
		child.ready = makeReadiness(s.HarnessID, cfg, child.capabilities())
		if cfgModel, found := selectOption(cfg.ConfigOptions, "model"); found {
			s.Config.Model = cfgModel.CurrentValue
		}
		s.Config.Effort = ""
		if err := child.configure(ctx, s.Config); err != nil {
			if !bound {
				r.closeChild(id)
			}
			return err
		}
		cached = child.cfg
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	c := &r.children
	w, ok = r.childByID(in.WorkID)
	if !ok || w.Reference != id || r.session.ThreadID != s.ThreadID || c.runs[id] != run || run != nil && run.stopping || run == nil && !w.CanContinue {
		if run == nil && !bound {
			r.closeChild(id)
		}
		return errors.New("子任务状态已变化")
	}
	fresh := run == nil
	if fresh {
		run = &childRun{}
	}
	args := struct {
		SessionID string         `json:"sessionId"`
		Prompt    []contentBlock `json:"prompt"`
	}{id, blocks}
	prompt := &nativePrompt{receipt: receipt}
	_, err = r.process.request(ctx, "session/prompt", args, func(p packet) error { return r.childComplete(id, run, prompt, p) })
	if err != nil {
		if fresh && !bound {
			r.closeChild(id)
		}
		var write *writeError
		if errors.As(err, &write) {
			return unknownDelivery()
		}
		return err
	}
	run.prompts = append(run.prompts, prompt)
	if c.runs == nil {
		c.runs = make(map[string]*childRun)
	}
	c.runs[id] = run
	if fresh {
		if c.bound == nil {
			c.bound = make(map[string]sessionResponse)
		}
		c.bound[id] = cached
	}
	if c.echoes == nil {
		c.echoes = make(map[string]map[[32]byte]int)
	}
	if c.echoes[id] == nil {
		c.echoes[id] = make(map[[32]byte]int)
	}
	c.echoes[id][sha256.Sum256([]byte(clip(strings.TrimSpace(in.Text), 24<<10)))]++
	if fresh {
		now := time.Now().UTC()
		w.StartedAt, w.CompletedAt, w.DurationMS = &now, nil, nil
		w.Latest, w.State = "", "running"
		w.CanContinue, w.CanStop, w.CanSteer = false, true, verifiedConcurrentPrompt(r.native.AgentInfo.Version)
		c.works[id] = w
		c.retries = 5
		r.scheduleChildren(0)
		if err = r.emit(domain.Event{Type: "work.upsert", Work: &w}); err != nil {
			return unknownDelivery()
		}
	}
	return nil
}

func (r *runtime) closeChild(id string) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, _ = r.process.request(ctx, "session/close", sessionID(id), func(packet) error { return nil })
}

func (r *runtime) childComplete(id string, run *childRun, prompt *nativePrompt, p packet) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	c := &r.children
	if c.runs[id] != run {
		return nil
	}
	index := slices.Index(run.prompts, prompt)
	if index < 0 {
		return nil
	}
	var result struct{ StopReason string }
	state := "completed"
	if p.Error != nil || json.Unmarshal(p.Result, &result) != nil || result.StopReason == "" {
		prompt.confirm(unknownDelivery())
		state = "unknown"
		if run.stopping && p.Error != nil && p.Error.Code == -32603 {
			state = "stopped"
		}
	} else {
		prompt.confirm(nil)
		if result.StopReason == "cancelled" {
			state = "stopped"
		} else if result.StopReason != "end_turn" {
			state = "failed"
		}
		if index+1 < len(run.prompts) && !run.stopping && state == "completed" {
			run.prompts[index+1].confirm(nil)
		}
	}
	run.prompts = slices.Delete(run.prompts, index, index+1)
	if len(run.prompts) > 0 {
		return nil
	}
	delete(c.runs, id)
	w := c.works[id]
	for key, req := range r.requests {
		if req.Request.WorkID == w.ID {
			if err := r.closeRequest(key, req, true, false); err != nil {
				return err
			}
		}
	}
	now := time.Now().UTC()
	elapsed := now.Sub(*w.StartedAt).Milliseconds()
	w.CompletedAt, w.DurationMS = &now, &elapsed
	w.CanContinue, w.CanStop, w.CanSteer = state == "completed" || state == "stopped", false, false
	w.State, w.Latest = state, clip(strings.TrimSpace(run.text), 4096)
	c.works[id] = w
	c.retries = 5
	r.scheduleChildren(0)
	return r.emit(domain.Event{Type: "work.upsert", Work: &w})
}

func (r *runtime) StopWork(ctx context.Context, s domain.Session, workID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	w, ok := r.childByID(workID)
	run := r.children.runs[w.Reference]
	if !ok || r.session.ThreadID != s.ThreadID || s.ID != r.session.ID || !w.CanStop || run == nil {
		return harness.Unsupported("independent-work-stop")
	}
	if run.stopping {
		return nil
	}
	if err := r.process.send(ctx, 0, "session/cancel", sessionID(w.Reference)); err != nil {
		return err
	}
	run.stopping = true
	for key, p := range r.requests {
		if p.Request.WorkID != workID {
			continue
		}
		var outcome any = permissionOutcome("")
		if p.Request.Kind != "approval" {
			outcome = elicitationResponse{Action: "cancel"}
		}
		if err := r.resolveRequest(ctx, key, p, outcome, true); err != nil {
			return err
		}
	}
	return nil
}

func (r *runtime) WorkInputReceived(context.Context, domain.Session, domain.WorkInput) (bool, error) {
	// ACP cannot correlate an interrupted prompt with a durable operation ID.
	return false, harness.Unsupported("independent-work-receipt")
}
