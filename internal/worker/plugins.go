package worker

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"regexp"
	"shioji/internal/domain"
	"shioji/internal/harness"
	"shioji/internal/plugins"
	"slices"
	"time"
)

func (s *Server) managePlugin(q domain.PluginRequest) (out domain.PluginResult, err error) {
	switch q.Action {
	case "list":
		if q.Operation != "" {
			out.Receipt = s.plugins.Receipt(q.Operation)
		}
	case "inspect":
		p, e := plugins.Inspect(q.Source)
		if e != nil {
			return out, e
		}
		out.Preview = &p
	case "models", "probe", "command":
		in := plugins.Invocation{Kind: q.Action, ID: q.CommandID, Revision: q.Revision}
		if q.Action == "command" {
			w, e := s.store.Workspace(q.WorkspaceID)
			if e != nil || w.Archived || len(w.Folders) == 0 {
				return out, errors.New("工作区不可用")
			}
			in.Workspace = w.ID
			in.Directory = w.Folders[0]
			if q.SessionID != "" {
				session, e := s.store.SessionRecord(q.SessionID)
				if e != nil || session.Archived || session.WorkspaceID != w.ID {
					return out, errors.New("会话不属于此工作区")
				}
				in.Directory = session.Context.CWD
			}
		}
		panel, e := s.plugins.Run(s.ctx, q.ID, in)
		if e != nil {
			return out, e
		}
		out.Panel = &panel
	default:
		if q.Action == "save" || q.Action == "install" || q.Action == "update" {
			if err = s.resolvePluginScopes(&q); err != nil {
				return out, err
			}
		}
		if err = s.changePlugin(q); err != nil {
			return out, err
		}
	}
	out.Plugins, err = s.plugins.List()
	return
}
func (s *Server) pluginEvent(e domain.Event) {
	if e.Session == nil || e.Session.Archived || e.Turn == nil {
		return
	}
	w, err := s.store.Workspace(e.Session.WorkspaceID)
	if err != nil || w.Archived {
		return
	}
	list, _ := s.plugins.List()
	in := plugins.Invocation{Kind: "event", Workspace: w.ID, Directory: e.Session.Context.CWD, ID: "turn." + string(e.Turn.Status), EventID: domain.NewID(), At: time.Now().UnixMilli()}
	for _, p := range list {
		if p.Allows(w.ID) && slices.Contains(p.Config.Events, in.ID) {
			in.Revision = p.Revision
			go s.plugins.Run(s.ctx, p.ID, in)
		}
	}
}

var invalidToolChars = regexp.MustCompile("[^a-zA-Z0-9_-]")

func (s *Server) pluginTools(session domain.Session) []harness.PluginTool {
	if s.plugins == nil {
		return nil
	}
	list, _ := s.plugins.List()
	var tools []harness.PluginTool
	for _, p := range list {
		if !p.Allows(session.WorkspaceID) || p.Config.Directories[session.WorkspaceID] != session.Context.CWD || !slices.Contains(p.Config.Profiles, session.HarnessID) {
			continue
		}
		for _, a := range p.Tools {
			key := invalidToolChars.ReplaceAllString(p.ID+"_"+a.ID, "_")
			digest := sha256.Sum256([]byte(p.ID + "/" + a.ID))
			tools = append(tools, harness.PluginTool{Name: fmt.Sprintf("%.48s_%x", key, digest[:5]), Description: p.Name + " · " + a.Name, Call: func(ctx context.Context, input string) (string, error) {
				current, err := s.store.SessionRecord(session.ID)
				if err != nil || current.Archived || current.WorkspaceID != session.WorkspaceID || current.Context.CWD != session.Context.CWD || current.HarnessID != session.HarnessID {
					return "", errors.New("会话执行环境已变化")
				}
				w, err := s.store.Workspace(current.WorkspaceID)
				if err != nil || w.Archived {
					return "", errors.New("工作区不可用")
				}
				panel, err := s.plugins.Run(ctx, p.ID, plugins.Invocation{Kind: "tool", ID: a.ID, Workspace: session.WorkspaceID, Directory: session.Context.CWD, Profile: session.HarnessID, Input: input, Revision: p.Revision})
				return panel.Text, err
			}})
		}
	}
	return tools
}

// Pin the directory shown at grant time. A workspace ID alone does not
// authorize a later replacement of the primary checkout.
func (s *Server) resolvePluginScopes(q *domain.PluginRequest) error {
	var old domain.PluginConfig
	list, err := s.plugins.List()
	if err != nil {
		return err
	}
	for _, p := range list {
		if p.ID == q.ID {
			old = p.Config
			break
		}
	}
	next := q.Config
	next.Workspaces = nil
	next.Profiles = nil
	next.Directories = map[string]string{}
	for _, id := range q.Config.Workspaces {
		w, e := s.store.Workspace(id)
		if e != nil || w.Archived || len(w.Folders) == 0 {
			if slices.Contains(old.Workspaces, id) {
				continue
			}
			return errors.New("工作区已不可用，请重新选择")
		}
		dir := q.Config.Directories[id]
		if dir == "" || dir != w.Folders[0] && dir != old.Directories[id] {
			return errors.New("工作区目录已变化，请重新授权")
		}
		next.Workspaces = append(next.Workspaces, id)
		next.Directories[id] = dir
	}
	for _, id := range q.Config.Profiles {
		if s.adapter(id) == nil {
			if slices.Contains(old.Profiles, id) {
				continue
			}
			return errors.New("Profile 已不可用，请重新选择")
		}
		next.Profiles = append(next.Profiles, id)
	}
	q.Config = next
	return nil
}

func (s *Server) changePlugin(q domain.PluginRequest) error {
	var release func()
	if q.Action == "remove" || q.Action == "update" || q.Action == "disable" || q.Action == "save" && !q.Config.Enabled {
		release = s.plugins.HoldProvider(q.ID)
	}
	_, err := s.plugins.Change(s.ctx, q)
	if err != nil || release == nil {
		if release != nil {
			release()
		}
		return err
	}
	// Serialize the census with acceptance. New turns see the disabled
	// provider in borrowCatalog, and saved queues require explicit resumption.
	s.dispatchMu.Lock()
	snap, err := s.store.Snapshot()
	var active []string
	if err == nil {
		for _, session := range snap.Sessions {
			profile, ok := s.agentProfile(session.HarnessID)
			if !ok || profile.PluginID != q.ID || session.Archived {
				continue
			}
			if session.Status.Active() {
				active = append(active, session.ID)
			}
			queue, e := s.store.Queue(session.ID)
			if e == nil && len(queue.Items) > 0 && !queue.Paused {
				_, e = s.store.PauseQueue(session.ID, "供应商配置已变化，请确认后继续")
			}
			if e != nil && err == nil {
				err = e
			}
		}
	}
	s.dispatchMu.Unlock()
	if len(active) == 0 {
		release()
	} else {
		go s.finishPluginTurns(active, release)
	}
	s.wakeCatalog()
	return err
}
func (s *Server) finishPluginTurns(ids []string, release func()) {
	defer release()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for len(ids) > 0 {
		select {
		case <-s.ctx.Done():
			return
		case <-ticker.C:
			ids = slices.DeleteFunc(ids, func(id string) bool {
				session, err := s.store.SessionRecord(id)
				return err != nil || !session.Status.Active()
			})
		}
	}
}
