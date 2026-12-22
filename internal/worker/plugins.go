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
	case "inspect":
		p, e := plugins.Inspect(q.Source)
		if e != nil {
			return out, e
		}
		out.Preview = &p
	case "models", "command":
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
		for _, id := range q.Config.Workspaces {
			w, e := s.store.Workspace(id)
			if e != nil || w.Archived {
				return out, errors.New("工作区已不可用，请重新选择")
			}
		}
		for _, id := range q.Config.Profiles {
			if s.adapter(id) == nil {
				return out, errors.New("Profile 已不可用，请重新选择")
			}
		}
		if _, err = s.plugins.Change(s.ctx, q); err != nil {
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
	in := plugins.Invocation{Kind: "event", Workspace: w.ID, ID: "turn." + string(e.Turn.Status), EventID: domain.NewID(), At: time.Now().UnixMilli()}
	for _, p := range list {
		if p.Allows(w.ID) && slices.Contains(p.Config.Events, in.ID) {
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
		if !p.Allows(session.WorkspaceID) || !slices.Contains(p.Config.Profiles, session.HarnessID) {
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
