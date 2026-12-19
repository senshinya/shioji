package codex

import (
	"encoding/json"
	"strings"

	"shioji/internal/domain"
	"shioji/internal/harness/codex/wire"
	"shioji/internal/harness/localmcp"
)

// Observations describe execution, never the user's next submission.
type threadSelection struct{ Model, Effort, ServiceTier string }

func (n *Normalizer) activeTurn(thread string) string {
	for id, owner := range n.activeTurnThreads {
		if owner == thread {
			return id
		}
	}
	return ""
}
func (n *Normalizer) observeSelection(thread string, raw json.RawMessage) []domain.Event {
	var p struct{ ThreadSettings threadSelection }
	if json.Unmarshal(raw, &p) != nil || thread == "" {
		return nil
	}
	s := p.ThreadSettings
	s.Model = strings.TrimSpace(s.Model)
	if s.Model == "" || len(s.Model) > 128 || len(s.Effort) > 32 || len(s.ServiceTier) > 64 || strings.ContainsAny(s.Model+s.Effort+s.ServiceTier, "\r\n\x00") {
		return nil
	}
	if n.selections == nil {
		n.selections = map[string]threadSelection{}
	}
	// Notifications can precede thread/start or the owning spawn item.
	if len(n.selections) >= 256 && n.sessions[thread] == "" && n.workState().agents[thread].id == "" {
		return nil
	}
	n.selections[thread] = s
	if b, ok := n.workState().agents[thread]; ok && n.sessions[b.rootThread] == b.session {
		w := n.work.works[b.id]
		if w.Model == s.Model && w.Effort == s.Effort && w.ServiceTier == s.ServiceTier {
			return nil
		}
		w.Model, w.Effort, w.ServiceTier = s.Model, s.Effort, s.ServiceTier
		n.work.works[b.id] = w
		return []domain.Event{workEvent(b.session, w)}
	}
	id := n.activeTurn(thread)
	if id == "" {
		return nil
	}
	t := n.turns[id]
	if t.Model == s.Model && t.Effort == s.Effort && t.ServiceTier == s.ServiceTier {
		return nil
	}
	t.Model, t.Effort, t.ServiceTier = s.Model, s.Effort, s.ServiceTier
	n.turns[id] = t
	return []domain.Event{{SessionID: n.sessions[thread], Type: "turn", Turn: &t}}
}

type serverKey struct{ thread, environment, name string }
type startupNotice struct {
	status     string
	signIn     bool
	item, turn string
}

// A service may start before its owning thread is bound. Attach outstanding
// failures to the first turn. Successful background starts need no history row.
func (n *Normalizer) observeStartup(p wire.Params, raw json.RawMessage) []domain.Event {
	var v struct{ Name, EnvironmentID, Status, FailureReason, Error string }
	if p.ThreadID == "" || json.Unmarshal(raw, &v) != nil || v.Name == "" || len(v.Name) > 256 || len(v.EnvironmentID) > 512 || strings.ContainsAny(v.Name, "\r\n\x00") || v.Name == localmcp.HistoryServiceName {
		return nil
	}
	if _, child := n.workState().agents[p.ThreadID]; child {
		return nil
	}
	switch v.Status {
	case "starting", "ready", "failed", "cancelled":
	default:
		return nil
	}
	key := serverKey{p.ThreadID, v.EnvironmentID, v.Name}
	if n.startups == nil {
		n.startups = map[serverKey]startupNotice{}
	}
	prev, known := n.startups[key]
	if !known && len(n.startups) >= 256 {
		return nil
	}
	// The private reader never creates transcript rows. If startup is
	// known to be incomplete, the next follow-up must travel in full.
	if key.name == localmcp.OrchestrationServiceName {
		if v.Status == "ready" {
			delete(n.startups, key)
		} else {
			n.startups[key] = startupNotice{status: v.Status}
		}
		return nil
	}
	// A retry is not a resolution. Keep an existing warning until the
	// service reports a result, without creating a row for normal startup.
	if v.Status == "starting" {
		return nil
	}
	msg := strings.ToLower(v.Error)
	signIn := v.Status == "failed" && (v.FailureReason == "reauthenticationRequired" || strings.Contains(msg, "authorization required") || strings.Contains(msg, "authentication required"))
	if prev.status == v.Status && prev.signIn == signIn {
		return nil
	}
	prev.status, prev.signIn = v.Status, signIn
	n.startups[key] = prev
	return n.publishStartup(key, n.activeTurn(key.thread))
}

func (n *Normalizer) publishStartup(key serverKey, turn string) []domain.Event {
	if key.name == localmcp.OrchestrationServiceName {
		return nil
	}
	v := n.startups[key]
	if v.status == "ready" || v.status == "cancelled" {
		delete(n.startups, key)
		if v.item == "" {
			return nil
		}
	}
	if v.item == "" {
		if turn == "" || n.sessions[key.thread] == "" {
			return nil
		}
		v.turn, v.item = turn, "codex:mcp:"+domain.NewID()
		n.startups[key] = v
	}
	// Only a previously published failure needs a terminal update. Clients
	// hide that record in place, including when reloading older history.
	label, level, status := "启动失败", "warning", "failed"
	switch v.status {
	case "failed":
		if v.signIn {
			label = "需要重新登录"
		}
	case "ready":
		label, level, status = "已就绪", "info", "completed"
	case "cancelled":
		label, level, status = "已取消启动", "info", "interrupted"
	}
	title := "MCP · " + key.name + " " + label
	item := domain.Item{ID: v.item, TurnID: v.turn, Kind: "activity", Presentation: "context", Name: title, Status: status, Final: true, SystemNotice: &domain.SystemNotice{Category: "mcp_startup", Level: level, Title: title}}
	return []domain.Event{{SessionID: n.sessions[key.thread], Type: "item.upsert", Item: &item}}
}

func (n *Normalizer) messageReaderUnavailable(thread string) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	for key := range n.startups {
		if key.thread == thread && key.name == localmcp.OrchestrationServiceName {
			return true
		}
	}
	return false
}
