package antigravity

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"shioji/internal/domain"
)

// ACP completes invoke_subagent as soon as the launch is accepted. AGY keeps
// the actual child ID, instructions and reports in the session's own brain.
type childLaunch struct{ turn, item string }
type childMonitor struct {
	bound    map[string]sessionResponse
	runs     map[string]*childRun
	echoes   map[string]map[[32]byte]int
	history  map[string][32]byte
	launches map[string]childLaunch
	works    map[string]domain.WorkActivity
	missing  map[string]int
	retries  int
	timer    *time.Timer
}

type childMessage struct {
	Sender, Recipient, Content string
	Timestamp                  time.Time
	SourceMetadata             struct {
		ConversationID, RootConversationID string
		Tool                               struct {
			ConversationID string
			ToolCall       struct{ ID, Name string }
		}
	}
}

type childRecord struct {
	ConversationID, State string
	SubagentDescriptor    struct{ Role string }
}

type swarmMember struct {
	ConversationID string `json:"conversation_id"`
	Desired        string `json:"desired_state"`
	Wake           string `json:"wake_mode"`
	Killed         bool
	Phase, Role    string
}

type childObservation struct {
	idle                                  bool
	parent, model                         string
	items                                 []domain.Item
	id, call, title, brief, state, latest string
	start, end, instruction               time.Time
}

// Only direct regular files below the owning profile are observable. Never
// interpret a path supplied in a tool result or follow a sibling session link.
func childJSON(root *os.Root, name string, dst any) bool {
	const limit = 1 << 20
	info, err := root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return false
	}
	f, err := root.Open(name)
	if err != nil {
		return false
	}
	defer f.Close()
	actual, err := f.Stat()
	if err != nil || !os.SameFile(info, actual) {
		return false
	}
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	return err == nil && len(b) <= limit && json.Unmarshal(b, dst) == nil
}

func childFiles(root *os.Root, dir string, limit int) ([]string, bool) {
	f, err := root.Open(dir)
	if os.IsNotExist(err) {
		return nil, true
	}
	if err != nil {
		return nil, false
	}
	defer f.Close()
	entries, err := f.ReadDir(limit + 1)
	if err != nil && err != io.EOF || len(entries) > limit {
		return nil, false
	}
	var ids []string
	for _, entry := range entries {
		id, ok := strings.CutSuffix(entry.Name(), ".json")
		if ok && historyID.MatchString(id) && entry.Type().IsRegular() {
			ids = append(ids, id)
		}
	}
	return ids, true
}

func brainSession(brain *os.Root, id string) *os.Root {
	if !historyID.MatchString(id) {
		return nil
	}
	dir := filepath.Join(id, ".system_generated")
	for _, path := range []string{id, dir} {
		info, err := brain.Lstat(path)
		if err != nil || !info.IsDir() {
			return nil
		}
	}
	root, _ := brain.OpenRoot(dir)
	return root
}

func inbox(root *os.Root, recipient, parent string, visit func(childMessage)) bool {
	ids, ok := childFiles(root, "messages", 8192)
	if !ok {
		return false
	}
	for _, id := range ids {
		var m childMessage
		if !childJSON(root, "messages/"+id+".json", &m) {
			return false
		}
		if m.Recipient != "" && m.Recipient != recipient || m.Timestamp.IsZero() {
			continue
		}
		if ref := m.SourceMetadata.RootConversationID; ref != "" && ref != parent {
			continue
		}
		visit(m)
	}
	return true
}

func observeChildren(profile, parent string, ids []string, allowed map[string]bool) []childObservation {
	path := filepath.Join(profile, "antigravity-cli", "brain")
	if resolved, err := filepath.EvalSymlinks(path); err != nil || resolved != path {
		return nil
	}
	brain, err := os.OpenRoot(path)
	if err != nil {
		return nil
	}
	defer brain.Close()
	// Only descend from a child matched to an observed ACP launch or
	// previously persisted work. Each edge must also agree with the root ID.
	seen := map[string]bool{parent: true}
	var all []childObservation
	var visit func(string, []string, int)
	visit = func(owner string, keys []string, depth int) {
		if depth > 4 || len(seen) > 1024 {
			return
		}
		for _, o := range directChildren(brain, parent, owner, keys) {
			if len(seen) > 1024 {
				return
			}
			if seen[o.id] || (owner == parent && !allowed["id:"+o.id] && !allowed["call:"+o.call]) {
				continue
			}
			seen[o.id] = true
			if owner != parent {
				o.parent = owner
			}
			all = append(all, o)
			visit(o.id, nil, depth+1)
		}
	}
	visit(parent, ids, 1)
	// Reserve some history for every sibling, even when the first logs
	// already exceed the per-scan budget.
	budget := int64(16 << 20)
	for i := range all {
		share := budget / int64(len(all)-i)
		budget -= readChildHistory(brain, &all[i], share)
	}
	return all
}

func directChildren(brain *os.Root, thread, parent string, ids []string) []childObservation {
	root := brainSession(brain, parent)
	if root == nil {
		return nil
	}
	defer root.Close()
	if ids == nil {
		var ok bool
		ids, ok = childFiles(root, "subagents", 1024)
		if !ok || len(ids) == 0 {
			return nil
		}
	}
	reports := map[string]childMessage{}
	var stopped time.Time
	if !inbox(root, parent, thread, func(m childMessage) {
		id := m.Sender
		if id == "system" {
			id = m.SourceMetadata.ConversationID
			if id == "" && strings.HasPrefix(m.Content, "[Notice]") && (strings.Contains(m.Content, "stopped due to server restart") || strings.Contains(m.Content, "stopped due to user force cancellation")) && m.Timestamp.After(stopped) {
				stopped = m.Timestamp
			}
		}
		if historyID.MatchString(id) && m.Timestamp.After(reports[id].Timestamp) {
			m.Content = clip(m.Content, 4608)
			reports[id] = m
		}
	}) {
		return nil
	}
	var swarm struct{ Members map[string]swarmMember }
	childJSON(root, "swarm/members.json", &swarm)
	roster := map[string]swarmMember{}
	for _, member := range swarm.Members {
		if member.Role != "coordinator" {
			roster[member.ConversationID] = member
		}
	}
	var out []childObservation
	for _, id := range ids {
		var record childRecord
		if id == parent || !childJSON(root, "subagents/"+id+".json", &record) || record.ConversationID != id {
			continue
		}
		child := brainSession(brain, id)
		if child == nil {
			continue
		}
		obs := childObservation{id: id, title: clip(record.SubagentDescriptor.Role, 512)}

		valid := inbox(child, id, thread, func(m childMessage) {
			tool := m.SourceMetadata.Tool
			if m.Sender != parent || m.SourceMetadata.ConversationID != "" && m.SourceMetadata.ConversationID != parent || tool.ConversationID != "" && tool.ConversationID != parent {
				return
			}
			if m.Timestamp.After(obs.instruction) {
				obs.instruction = m.Timestamp
			}
			if (tool.ToolCall.Name == "invoke_subagent" || tool.ToolCall.Name == "swarm") && (obs.start.IsZero() || m.Timestamp.Before(obs.start)) {
				obs.call, obs.start, obs.brief = tool.ToolCall.ID, m.Timestamp, clip(m.Content, 8192)
			}
		})
		child.Close()
		if !valid || obs.call == "" {
			continue
		}
		report := reports[id]
		member, team := roster[id]
		switch {
		case record.State == "SUBAGENT_STATE_KILLED" || member.Killed || member.Desired == "KILLED" || member.Phase == "KILLED" || member.Desired == "STOPPED" || member.Phase == "STOPPED":
			obs.state = "stopped"
		case record.State != "SUBAGENT_STATE_ALIVE":
			continue
		case stopped.After(obs.instruction) && stopped.After(report.Timestamp):
			obs.state, obs.end = "stopped", stopped
		case team:
			switch member.Wake {
			case "mentions", "anything":
				obs.state = "waiting"
			case "working":
				obs.state = "running"
			default:
				continue
			}
		case !report.Timestamp.Before(obs.instruction):
			text := report.Content
			if report.Sender == "system" {
				obs.idle = strings.HasPrefix(text, "Subagent "+id+" has gone idle.")
				text = strings.TrimPrefix(text, "Subagent "+id+" has gone idle. This was the subagent's most recent response: ")
			}
			obs.state, obs.end, obs.latest = "completed", report.Timestamp, clip(text, 4096)
		default:
			obs.state = "running"
		}
		out = append(out, obs)
	}
	return out
}

func (r *runtime) watchChildren(update toolUpdate, item domain.Item) {
	if update.ToolCallID == "" || !filepath.IsAbs(r.skillProfile) || !historyID.MatchString(r.session.ThreadID) {
		return
	}
	c := &r.children
	switch update.Name {
	case "invoke_subagent", "swarm":
		if item.Status == "failed" || item.Status == "declined" {
			delete(c.launches, update.ToolCallID)
			return
		}
		if c.launches == nil {
			c.launches = map[string]childLaunch{}
		}
		c.launches[update.ToolCallID] = childLaunch{item.TurnID, item.ID}
	case "send_message", "manage_subagents":
		if len(c.works) == 0 {
			return
		}
	default:
		return
	}
	c.retries = 5
	r.scheduleChildren(0)
}

func (r *runtime) RestoreWork(s domain.Session, works []domain.WorkActivity) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.session.ID != s.ID || r.session.ThreadID != s.ThreadID || !historyID.MatchString(s.ThreadID) {
		return
	}
	for _, w := range works {
		if w.Kind != "agent" || w.OriginRef != s.ThreadID || !historyID.MatchString(w.Reference) || w.Retired {
			continue
		}
		if r.children.works == nil {
			r.children.works = map[string]domain.WorkActivity{}
		}
		r.children.works[w.Reference] = w
	}
	if len(r.children.works) > 0 {
		r.scheduleChildren(0)
	}
}

func (r *runtime) scheduleChildren(delay time.Duration) {
	c := &r.children
	if c.timer != nil {
		return
	}
	profile, parent := r.skillProfile, r.session.ThreadID
	// Poll each active branch under its original owner, including when
	// the parent reported earlier than its descendants.
	allowed := map[string]bool{}
	for call := range c.launches {
		allowed["call:"+call] = true
	}
	byID := map[string]domain.WorkActivity{}
	for _, w := range c.works {
		byID[w.ID] = w
	}
	var ids []string
	for _, work := range c.works {
		if !work.Active() && c.retries == 0 && work.State != "unknown" {
			continue
		}
		for depth := 0; work.ParentID != "" && depth < 4; depth++ {
			work = byID[work.ParentID]
		}
		if work.Reference != "" && work.ParentID == "" && !allowed["id:"+work.Reference] {
			allowed["id:"+work.Reference] = true
			if len(c.launches) == 0 {
				ids = append(ids, work.Reference)
			}
		}
	}
	if len(allowed) == 0 {
		return
	}
	var timer *time.Timer
	timer = time.AfterFunc(delay, func() {
		observations := observeChildren(profile, parent, ids, allowed)
		r.mu.Lock()
		defer r.mu.Unlock()
		if c.timer != timer || r.session.ThreadID != parent || r.Stopped() {
			return
		}
		c.timer = nil
		if err := r.publishChildren(observations); err != nil {
			_ = r.process.in.Close()
			return
		}
		if c.retries > 0 {
			c.retries--
			r.scheduleChildren(time.Second)
			return
		}
		clear(c.launches)
		for _, work := range c.works {
			if work.Active() {
				r.scheduleChildren(2 * time.Second)
				return
			}
		}
	})
	c.timer = timer
}

func (r *runtime) publishChildren(observations []childObservation) error {
	c := &r.children
	seen := make(map[string]bool, len(observations))
	for _, obs := range observations {
		seen[obs.id] = true
		delete(c.missing, obs.id)
		work, known := c.works[obs.id]
		if known && (c.runs[obs.id] != nil || work.CompletedAt != nil && !obs.instruction.After(*work.CompletedAt) && (work.State == "stopped" || obs.end.Before(*work.CompletedAt)) && obs.state != "stopped") {
			if err := r.publishChildItems(work, obs.items); err != nil {
				return err
			}
			continue
		}
		canContinue := obs.idle && r.native.AgentCapabilities.SessionCapabilities.Resume != nil && r.native.AgentCapabilities.SessionCapabilities.Close != nil
		var parent domain.WorkActivity
		if obs.parent != "" {
			parent = c.works[obs.parent]
			if parent.ID == "" {
				continue
			}
		}
		if known && work.ParentID != parent.ID {
			continue
		}
		if !known {
			launch, ok := c.launches[obs.call]
			if obs.parent != "" {
				launch, ok = childLaunch{turn: parent.TurnID, item: parent.SourceItemID}, true
			}
			if !ok {
				continue
			}
			title := obs.title
			if title == "" {
				title = "子 Agent"
			}
			work = domain.WorkActivity{
				ID: domain.NewID(), ParentID: parent.ID, Kind: "agent", Reference: obs.id, OriginRef: r.session.ThreadID,
				TurnID: launch.turn, SourceItemID: launch.item, Title: title, Brief: obs.brief, StartedAt: &obs.start,
			}
		} else if work.CanContinue == canContinue && work.State == obs.state && work.Latest == obs.latest && (obs.model == "" || obs.model == work.Model) && (work.CompletedAt == nil && obs.end.IsZero() || work.CompletedAt != nil && work.CompletedAt.Equal(obs.end)) {
			if err := r.publishChildItems(work, obs.items); err != nil {
				return err
			}
			continue
		}
		if obs.model != "" {
			work.Model = obs.model
		}
		work.CanContinue, work.CanSteer, work.CanStop = canContinue, false, false
		work.State, work.Latest = obs.state, obs.latest
		work.CompletedAt, work.DurationMS = nil, nil
		if !obs.end.IsZero() {
			work.CompletedAt = &obs.end
			duration := obs.end.Sub(obs.start).Milliseconds()
			work.DurationMS = &duration
		}
		if err := r.emit(domain.Event{Type: "work.upsert", Work: &work}); err != nil {
			return err
		}
		if c.works == nil {
			c.works = map[string]domain.WorkActivity{}
		}
		c.works[obs.id] = work
		if err := r.publishChildItems(work, obs.items); err != nil {
			return err
		}
	}
	// Incomplete writes are common during a scan. Persistent loss of native
	// evidence must not hold the session busy forever or fabricate success.
	for id, work := range c.works {
		if seen[id] || c.runs[id] != nil || !work.Active() {
			continue
		}
		if c.missing == nil {
			c.missing = map[string]int{}
		}
		c.missing[id]++
		if c.missing[id] < 5 {
			continue
		}
		work.State = "unknown"
		if err := r.emit(domain.Event{Type: "work.upsert", Work: &work}); err != nil {
			return err
		}
		c.works[id] = work
	}
	return nil
}

func (c *childMonitor) stop() {
	if c.timer != nil {
		c.timer.Stop()
		c.timer = nil
	}
}
