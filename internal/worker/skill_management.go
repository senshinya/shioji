package worker

import (
	"context"
	"errors"
	"shioji/internal/domain"
	"shioji/internal/harness"
	"shioji/internal/protocol"
	"time"
)

func (s *Server) manageSkills(method string, in protocol.SkillManagementInput) (any, error) {
	if len(in.ID) > 4096 || len(in.Revision) > 512 {
		return nil, errors.New("Skill 管理请求无效")
	}
	var roots []string
	if in.WorkspaceID != "" {
		var e error
		roots, e = s.referenceRoots(protocol.GitQuery{WorkspaceID: in.WorkspaceID})
		if e != nil {
			return nil, e
		}
	}
	if in.HarnessID == "" {
		return s.manageTeamSkillsOnly(method, in, roots)
	}
	if method == "runtime.skills.change" {
		s.toolConfigMu.Lock()
		defer s.toolConfigMu.Unlock()
	}
	r, release, err := s.borrowCatalog(in.HarnessID)
	if err != nil {
		return nil, err
	}
	defer release()
	manager, ok := r.(harness.SkillManager)
	if !ok || !r.Readiness().Capabilities.SkillManagement {
		return nil, harness.Unsupported("skill-management")
	}
	launch := domain.LaunchContext{}
	if len(roots) > 0 {
		launch.CWD, launch.AdditionalDirectories = roots[0], roots[1:]
	}
	ctx, cancel := context.WithTimeout(s.ctx, 15*time.Second)
	defer cancel()
	if method == "runtime.skills.read" && len(in.ID) > len(teamSkillIDPrefix) && in.ID[:len(teamSkillIDPrefix)] == teamSkillIDPrefix {
		name := in.ID[len(teamSkillIDPrefix):]
		text := s.readTeamSkillMarkdown(name, roots)
		if text == "" {
			return nil, errors.New("团队 Skill 已不在当前目录中，请刷新")
		}
		return domain.SkillDocument{ID: in.ID, Text: text}, nil
	}
	if method == "runtime.skills.list" {
		inv, err := manager.SkillInventory(ctx, launch)
		if err != nil {
			return inv, err
		}
		inv.Entries = append(s.managedTeamSkills(roots), inv.Entries...)
		inv.Revision = s.combineSkillRevision(inv.Revision)
		return inv, nil
	}
	catalog, err := manager.SkillInventory(ctx, launch)
	if err != nil {
		return nil, err
	}
	expectedRevision := s.combineSkillRevision(catalog.Revision)
	if method == "runtime.skills.change" && len(in.ID) > len(teamSkillIDPrefix) && in.ID[:len(teamSkillIDPrefix)] == teamSkillIDPrefix {
		return s.changeTeamSkillEnabled(in, roots, expectedRevision)
	}
	for _, entry := range catalog.Entries {
		if entry.ID != in.ID {
			continue
		}
		if method == "runtime.skills.read" {
			return manager.ReadSkill(ctx, launch, in.ID)
		}
		if !entry.CanEnable || (in.WorkspaceID != "" && entry.Scope != domain.SkillProject) || (in.WorkspaceID == "" && entry.Scope == domain.SkillProject) {
			return nil, errors.New("此 Skill 在当前入口只读，请在所属设备设置中管理")
		}
		baseRev, hasCombined := splitCombinedSkillRevision(in.Revision)
		if in.Revision == "" || (hasCombined && in.Revision != expectedRevision) || (!hasCombined && in.Revision != catalog.Revision) {
			return nil, errors.New("配置已变化，请刷新后重试")
		}
		change := in.SkillChange
		change.Revision = baseRev
		return manager.ChangeSkill(ctx, launch, change)
	}
	return nil, errors.New("Skill 已不在当前目录中，请刷新")
}

func (s *Server) manageTeamSkillsOnly(method string, in protocol.SkillManagementInput, roots []string) (any, error) {
	switch method {
	case "runtime.skills.list":
		return domain.SkillInventory{
			Revision: s.combineSkillRevision("team"),
			Entries:  s.managedTeamSkills(roots),
		}, nil
	case "runtime.skills.read":
		if len(in.ID) <= len(teamSkillIDPrefix) || in.ID[:len(teamSkillIDPrefix)] != teamSkillIDPrefix {
			return nil, errors.New("Skill 管理请求无效")
		}
		name := in.ID[len(teamSkillIDPrefix):]
		text := s.readTeamSkillMarkdown(name, roots)
		if text == "" {
			return nil, errors.New("团队 Skill 已不在当前目录中，请刷新")
		}
		return domain.SkillDocument{ID: in.ID, Text: text}, nil
	case "runtime.skills.change":
		if len(in.ID) <= len(teamSkillIDPrefix) || in.ID[:len(teamSkillIDPrefix)] != teamSkillIDPrefix {
			return nil, errors.New("Skill 管理请求无效")
		}
		s.toolConfigMu.Lock()
		defer s.toolConfigMu.Unlock()
		return s.changeTeamSkillEnabled(in, roots, s.combineSkillRevision("team"))
	default:
		return nil, errors.New("Skill 管理请求无效")
	}
}
