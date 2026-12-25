package worker

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"shioji/internal/domain"
	"shioji/internal/protocol"
)

const (
	teamSkillIDPrefix  = "shioji:team:"
	teamSkillRevMarker = ":team-"
	teamSkillStateFile = "state.json"
)

type teamSkillState struct {
	Disabled []string `json:"disabled,omitempty"`
	Revision int64    `json:"revision"`
}

func teamSkillStateKey(scope domain.SkillScope, root, name string) string {
	if scope == domain.SkillProject {
		return "project:" + filepath.Clean(root) + ":" + name
	}
	return "user:" + name
}

func (s *Server) teamSkillStatePath() string {
	return filepath.Join(s.config.Directory, "team-skills", teamSkillStateFile)
}

func (s *Server) loadTeamSkillState() teamSkillState {
	raw, err := os.ReadFile(s.teamSkillStatePath())
	if err != nil || len(raw) == 0 {
		return teamSkillState{}
	}
	var st teamSkillState
	if err := json.Unmarshal(raw, &st); err != nil {
		return teamSkillState{}
	}
	return st
}

func (s *Server) writeTeamSkillState(st teamSkillState) error {
	dir := filepath.Join(s.config.Directory, "team-skills")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	raw, err := json.Marshal(st)
	if err != nil {
		return err
	}
	path := s.teamSkillStatePath()
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func (st teamSkillState) isDisabled(scope domain.SkillScope, root, name string) bool {
	return slices.Contains(st.Disabled, teamSkillStateKey(scope, root, name))
}

func (s *Server) combineSkillRevision(base string) string {
	st := s.loadTeamSkillState()
	return fmt.Sprintf("%s%s%d", base, teamSkillRevMarker, st.Revision)
}

func splitCombinedSkillRevision(rev string) (base string, ok bool) {
	if idx := strings.LastIndex(rev, teamSkillRevMarker); idx >= 0 {
		return rev[:idx], true
	}
	return rev, false
}

var validTeamSkillName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

type builtInTeamSkill struct {
	Name           string
	Description    string
	Markdown       string
	LegacyMarkdown []string
}

var builtInTeamSkills = []builtInTeamSkill{
	{
		Name:        "feature-team",
		Description: "拆分前后端并行开独立 worktree 实现，完成后拉不同模型家族独立只读审查",
		Markdown: `---
name: feature-team
description: 拆分前后端并行开发，再拉独立审查员复核 Diff
---

先调用 orch_devices 与 orch_runtimes 读取可用 Agent Profile 及其适用场景，所有分工均通过 ` + "`orch_delegate`" + ` 派出受管子会话（不要用内置 ` + "`Agent`" + ` 工具替代；若 ` + "`orch_runtimes`" + ` / ` + "`orch_delegate`" + ` 不可用或调用失败，立刻停止并如实向用户汇报，严禁静默降级为内置 ` + "`Agent`" + ` 工具），按以下分工推进：

1. **后端实现（独立 worktree）**
   - 选适用场景匹配「后端 / Go」的 Profile，调用 ` + "`orch_delegate`" + ` 以 ` + "`isolation=\"worktree\"`" + ` 异步委派并要求补齐单测。
2. **前端 / 交互实现（本机或已配对设备的独立 worktree）**
   - 选适用场景匹配「UI / 前端」的 Profile，调用 ` + "`orch_delegate`" + ` 并行委派。
3. **独立只读审查（不同模型家族）**
   - 等待上述子会话通过 2s 合批汇报后，挑选与实现者不同模型家族的 Profile，调用 ` + "`orch_delegate`" + ` 以 ` + "`permission=\"read-only\"`" + `、` + "`isolation=\"shared\"`" + ` 独立审阅改动（跨仓审查时优先 ` + "`isolation=\"shared\"`" + `），严禁修改文件。
4. **收尾**
   - 汇总全部改动和审查意见交由用户确认，未经明确指令绝不合并 main。
`,
		LegacyMarkdown: []string{`---
name: feature-team
description: 拆分前后端并行开发，再拉独立审查员复核 Diff
---

先调用 orch_devices 与 orch_runtimes 读取可用 Agent Profile 及其适用场景，所有分工均通过 ` + "`orch_delegate`" + ` 派出受管子会话（不要用内置 ` + "`Agent`" + ` 工具替代），按以下分工推进：

1. **后端实现（独立 worktree）**
   - 选适用场景匹配「后端 / Go」的 Profile，调用 ` + "`orch_delegate`" + ` 以 ` + "`isolation=\"worktree\"`" + ` 异步委派并要求补齐单测。
2. **前端 / 交互实现（本机或已配对设备的独立 worktree）**
   - 选适用场景匹配「UI / 前端」的 Profile，调用 ` + "`orch_delegate`" + ` 并行委派。
3. **独立只读审查（不同模型家族）**
   - 等待上述子会话通过 2s 合批汇报后，挑选与实现者不同模型家族的 Profile，调用 ` + "`orch_delegate`" + ` 以 ` + "`permission=\"read-only\"`" + `、` + "`isolation=\"shared\"`" + ` 独立审阅改动（跨仓审查时优先 ` + "`isolation=\"shared\"`" + `），严禁修改文件。
4. **收尾**
   - 汇总全部改动和审查意见交由用户确认，未经明确指令绝不合并 main。
`, `---
name: feature-team
description: 拆分前后端并行开发，再拉独立审查员复核 Diff
---

先调用 orch_devices 与 orch_runtimes 读取可用 Agent Profile 及其适用场景，按以下分工推进：

1. **后端实现（独立 worktree）**
   - 选适用场景匹配「后端 / Go」的 Profile，使用 isolation="worktree" 异步委派并要求补齐单测。
2. **前端 / 交互实现（本机或已配对设备的独立 worktree）**
   - 选适用场景匹配「UI / 前端」的 Profile 并行委派。
3. **独立只读审查（不同模型家族）**
   - 等待上述子会话通过 2s 合批汇报后，挑选与实现者不同模型家族的 Profile，以 permission="read-only" 独立审阅改动，严禁修改文件。
4. **收尾**
   - 汇总全部改动和审查意见交由用户确认，未经明确指令绝不合并 main。
`},
	},
	{
		Name:        "committee",
		Description: "双高推理模型评审委员会：并行根因分析、互相反驳收敛方案（严格只读）",
		Markdown: `---
name: committee
description: 双高推理模型并行根因分析与辩论收敛（严格只读）
---

调用 orch_runtimes 选择两个**不同模型家族**的高推理 Profile（例如架构规划 + 独立审查）；若 ` + "`orch_runtimes`" + ` / ` + "`orch_delegate`" + ` 不可用、调用失败或当前无两个不同模型家族就绪，立刻停止并如实向用户汇报原因，严禁静默降级为内置 ` + "`Agent`" + ` 工具或退化为同模型家族重复评审：

1. 两位评审委员均必须调用 ` + "`orch_delegate`" + ` 以 ` + "`permission=\"read-only\"`" + `、` + "`isolation=\"shared\"`" + ` 并行委派同一问题（严禁编辑任何文件）；即使其中一方与当前主会话属于同一模型家族，也不要用内置 ` + "`Agent`" + ` 工具替代受管子会话。跨仓审查时优先使用 ` + "`isolation=\"shared\"`" + `。
2. 收到合批回报后，通过 ` + "`orch_send`" + `（或新一轮 ` + "`orch_delegate`" + `）将双方的核心分歧交叉转发给对方辩论 1 轮。
3. 向用户汇报最终共识、未解分歧与推荐取舍。
`,
		LegacyMarkdown: []string{`---
name: committee
description: 双高推理模型并行根因分析与辩论收敛（严格只读）
---

调用 orch_runtimes 选择两个**不同模型家族**的高推理 Profile（例如架构规划 + 独立审查）：

1. 两位评审委员均必须调用 ` + "`orch_delegate`" + ` 以 ` + "`permission=\"read-only\"`" + `、` + "`isolation=\"shared\"`" + ` 并行委派同一问题（严禁编辑任何文件）；即使其中一方与当前主会话属于同一模型家族，也不要用内置 ` + "`Agent`" + ` 工具替代受管子会话。跨仓审查时优先使用 ` + "`isolation=\"shared\"`" + `。
2. 收到合批回报后，通过 ` + "`orch_send`" + `（或新一轮 ` + "`orch_delegate`" + `）将双方的核心分歧交叉转发给对方辩论 1 轮。
3. 向用户汇报最终共识、未解分歧与推荐取舍。
`, `---
name: committee
description: 双高推理模型并行根因分析与辩论收敛（严格只读）
---

调用 orch_runtimes 选择两个**不同模型家族**的高推理 Profile（例如架构规划 + 独立审查）：

1. 并行以 permission="read-only"、isolation="shared" 委派同一问题，严禁编辑任何文件。
2. 收到合批回报后，将双方的核心分歧交叉转发给对方辩论 1 轮。
3. 向用户汇报最终共识、未解分歧与推荐取舍。
`},
	},
	{
		Name:        "advisor",
		Description: "召唤一位不同模型家族的独立顾问给出第二意见或独立审阅 Diff（严格只读）",
		Markdown: `---
name: advisor
description: 召唤一位不同模型家族的独立顾问给出第二意见（只读）
---

1. 调用 orch_runtimes 挑选与当前主会话不同模型家族的只读审查 Profile；若 ` + "`orch_runtimes`" + ` / ` + "`orch_delegate`" + ` 不可用、调用失败或没有其他模型家族就绪，立刻停止并如实向用户汇报，严禁静默降级为内置 ` + "`Agent`" + ` 工具。
2. 必须调用 ` + "`orch_delegate`" + `（` + "`isolation=\"shared\"`" + `, ` + "`permission=\"read-only\"`" + `）传入问题背景与相关文件路径，不要用内置 ` + "`Agent`" + ` 工具替代受管子会话；跨仓审查时优先使用 ` + "`isolation=\"shared\"`" + `。
3. 收到汇报后，整合顾问判断与你的分析一起汇报给用户，由用户决定下一步。
`,
		LegacyMarkdown: []string{`---
name: advisor
description: 召唤一位不同模型家族的独立顾问给出第二意见（只读）
---

1. 调用 orch_runtimes 挑选与当前主会话不同模型家族的只读审查 Profile。
2. 必须调用 ` + "`orch_delegate`" + `（` + "`isolation=\"shared\"`" + `, ` + "`permission=\"read-only\"`" + `）传入问题背景与相关文件路径，不要用内置 ` + "`Agent`" + ` 工具替代受管子会话；跨仓审查时优先使用 ` + "`isolation=\"shared\"`" + `。
3. 收到汇报后，整合顾问判断与你的分析一起汇报给用户，由用户决定下一步。
`, `---
name: advisor
description: 召唤一位不同模型家族的独立顾问给出第二意见（只读）
---

1. 调用 orch_runtimes 挑选与当前主会话不同模型家族的只读审查 Profile。
2. 使用 orch_delegate（isolation="shared", permission="read-only"）传入问题背景与相关文件路径。
3. 收到汇报后，整合顾问判断与你的分析一起汇报给用户，由用户决定下一步。
`},
	},
}

// ensureBuiltInTeamSkills writes Shioji's default team orchestration playbooks
// into <workerDir>/team-skills/<name>/SKILL.md without overwriting user edits.
// Unmodified files matching a prior built-in template are upgraded in place.
func (s *Server) ensureBuiltInTeamSkills() {
	root := filepath.Join(s.config.Directory, "team-skills")
	for _, sk := range builtInTeamSkills {
		dir := filepath.Join(root, sk.Name)
		if err := os.MkdirAll(dir, 0700); err != nil {
			continue
		}
		target := filepath.Join(dir, "SKILL.md")
		if raw, err := os.ReadFile(target); err == nil {
			if !slices.Contains(sk.LegacyMarkdown, string(raw)) {
				continue // Never overwrite user-edited Markdown team playbooks.
			}
		}
		_ = os.WriteFile(target, []byte(sk.Markdown), 0600)
	}
}

func parseSkillFrontmatterDescription(raw, fallback string) string {
	lines := strings.Split(raw, "\n")
	if len(lines) < 3 || strings.TrimSpace(lines[0]) != "---" {
		return fallback
	}
	for _, line := range lines[1:] {
		trimmed := strings.TrimSpace(line)
		if trimmed == "---" {
			break
		}
		if strings.HasPrefix(trimmed, "description:") {
			desc := strings.TrimSpace(strings.TrimPrefix(trimmed, "description:"))
			desc = strings.Trim(desc, `"'`)
			if desc != "" {
				return desc
			}
		}
	}
	return fallback
}

func scanTeamSkillsDir(root string) []domain.Skill {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var out []domain.Skill
	for _, ent := range entries {
		if !ent.IsDir() || strings.HasPrefix(ent.Name(), ".") {
			continue
		}
		name := ent.Name()
		raw, err := os.ReadFile(filepath.Join(root, name, "SKILL.md"))
		if err != nil || len(raw) == 0 || len(raw) > 64<<10 {
			continue
		}
		desc := parseSkillFrontmatterDescription(string(raw), "团队编排 Skill 剧本")
		out = append(out, domain.Skill{
			SkillReference: domain.SkillReference{
				ID:   teamSkillIDPrefix + name,
				Name: name,
			},
			Description: desc,
			Team:        true,
		})
	}
	return out
}

// teamSkillSummaries discovers project-level (<root>/.shioji/team-skills/*) and
// user-level (<workerDir>/team-skills/*) Markdown team playbooks; project-level
// definitions override same-named user-level defaults. Disabled entries are omitted
// from slash-menu discovery while remaining toggleable in Skill management.
func (s *Server) teamSkillSummaries(workspaceRoots []string) []domain.Skill {
	st := s.loadTeamSkillState()
	seen := map[string]bool{}
	var out []domain.Skill
	add := func(list []domain.Skill, scope domain.SkillScope, root string) {
		for _, sk := range list {
			if seen[sk.Name] {
				continue
			}
			seen[sk.Name] = true
			if st.isDisabled(scope, root, sk.Name) {
				continue
			}
			out = append(out, sk)
		}
	}
	for _, root := range workspaceRoots {
		if root != "" {
			add(scanTeamSkillsDir(filepath.Join(root, ".shioji", "team-skills")), domain.SkillProject, root)
		}
	}
	add(scanTeamSkillsDir(filepath.Join(s.config.Directory, "team-skills")), domain.SkillUser, "")
	return out
}

func hasTeamSkillReference(refs []domain.SkillReference) bool {
	for _, r := range refs {
		if strings.HasPrefix(r.ID, teamSkillIDPrefix) {
			return true
		}
	}
	return false
}

func (s *Server) readTeamSkillMarkdown(name string, workspaceRoots []string) string {
	if name == "" || strings.ContainsAny(name, `/\`) || name == "." || name == ".." {
		return ""
	}
	for _, root := range workspaceRoots {
		if root == "" {
			continue
		}
		if raw, err := os.ReadFile(filepath.Join(root, ".shioji", "team-skills", name, "SKILL.md")); err == nil && len(raw) <= 64<<10 {
			return strings.TrimSpace(string(raw))
		}
	}
	if raw, err := os.ReadFile(filepath.Join(s.config.Directory, "team-skills", name, "SKILL.md")); err == nil && len(raw) <= 64<<10 {
		return strings.TrimSpace(string(raw))
	}
	return ""
}

// expandTeamSkills loads any shioji:team:* Markdown playbooks into the prompt
// handed to the concrete harness adapter while stripping Shioji-owned IDs from
// passthroughSkills so adapters never fail on unknown native skill references.
func (s *Server) expandTeamSkills(text string, refs []domain.SkillReference, workspaceRoots []string) (string, []domain.SkillReference) {
	if !hasTeamSkillReference(refs) {
		return text, refs
	}
	var playbooks []string
	var passthrough []domain.SkillReference
	for _, ref := range refs {
		if strings.HasPrefix(ref.ID, teamSkillIDPrefix) {
			name := strings.TrimPrefix(ref.ID, teamSkillIDPrefix)
			if md := s.readTeamSkillMarkdown(name, workspaceRoots); md != "" {
				playbooks = append(playbooks, "[Shioji Team Skill: /"+name+"]\n"+md)
			}
			continue
		}
		passthrough = append(passthrough, ref)
	}
	if len(playbooks) == 0 {
		return text, passthrough
	}
	const replacementRule = "等待子会话完成通知。续派排队或暂无正文时，原轮次可能仍在运行，不要据此停止或重派。有疑问时用 orch_inspect 指定 childSessionId 和 activity:true 核对本机活动。替换或不再需要某个委派时，先用原 childSessionId 调用 orch_stop 撤销该任务及待发通知。有 taskId 时一并传入。cancelRequested 仍需等待确认，只有 stopped 表示已停止。只停止被替代的任务，保留其他并行评审。"
	prefix := replacementRule + "\n\n" + strings.Join(playbooks, "\n\n---\n\n")
	if strings.TrimSpace(text) == "" {
		return prefix, passthrough
	}
	return prefix + "\n\n---\n\n" + text, passthrough
}

func builtInTeamSkillTemplate(name string) (builtInTeamSkill, bool) {
	for _, sk := range builtInTeamSkills {
		if sk.Name == name {
			return sk, true
		}
	}
	return builtInTeamSkill{}, false
}

func (s *Server) managedTeamSkills(workspaceRoots []string) []domain.ManagedSkill {
	st := s.loadTeamSkillState()
	seen := map[string]bool{}
	var out []domain.ManagedSkill
	scan := func(root, wsRoot string, scope domain.SkillScope, dirLabel string) {
		entries, err := os.ReadDir(root)
		if err != nil {
			return
		}
		for _, ent := range entries {
			if !ent.IsDir() || strings.HasPrefix(ent.Name(), ".") {
				continue
			}
			name := ent.Name()
			if seen[name] {
				continue
			}
			path := filepath.Join(root, name, "SKILL.md")
			raw, err := os.ReadFile(path)
			if err != nil || len(raw) == 0 || len(raw) > 64<<10 {
				continue
			}
			seen[name] = true
			_, isBuiltIn := builtInTeamSkillTemplate(name)
			out = append(out, domain.ManagedSkill{
				SkillReference: domain.SkillReference{
					ID:   teamSkillIDPrefix + name,
					Name: name,
				},
				Description: parseSkillFrontmatterDescription(string(raw), "团队编排 Skill 剧本"),
				Scope:       scope,
				Directory:   dirLabel,
				Path:        path,
				Enabled:     !st.isDisabled(scope, wsRoot, name),
				CanEnable:   true,
				Team:        true,
				Editable:    true,
				BuiltIn:     isBuiltIn,
			})
		}
	}
	for _, root := range workspaceRoots {
		if root != "" {
			scan(filepath.Join(root, ".shioji", "team-skills"), root, domain.SkillProject, "项目团队剧本 (.shioji/team-skills)")
		}
	}
	scan(filepath.Join(s.config.Directory, "team-skills"), "", domain.SkillUser, "Shioji 团队剧本")
	return out
}

func (s *Server) changeTeamSkillEnabled(in protocol.SkillManagementInput, roots []string, expectedRevision string) (domain.SkillChangeResult, error) {
	if in.Revision == "" || in.Revision != expectedRevision {
		return domain.SkillChangeResult{}, errors.New("配置已变化，请刷新后重试")
	}
	entries := s.managedTeamSkills(roots)
	var target *domain.ManagedSkill
	for i := range entries {
		if entries[i].ID == in.ID {
			target = &entries[i]
			break
		}
	}
	if target == nil {
		return domain.SkillChangeResult{}, errors.New("团队 Skill 已不在当前目录中，请刷新")
	}
	if (in.WorkspaceID != "" && target.Scope != domain.SkillProject) || (in.WorkspaceID == "" && target.Scope == domain.SkillProject) {
		return domain.SkillChangeResult{}, errors.New("此 Skill 在当前入口只读，请在所属设备设置中管理")
	}
	wsRoot := ""
	if target.Scope == domain.SkillProject && len(roots) > 0 {
		wsRoot = roots[0]
	}
	key := teamSkillStateKey(target.Scope, wsRoot, target.Name)
	st := s.loadTeamSkillState()
	idx := slices.Index(st.Disabled, key)
	if in.Enabled {
		if idx >= 0 {
			st.Disabled = slices.Delete(st.Disabled, idx, idx+1)
		}
	} else if idx < 0 {
		st.Disabled = append(st.Disabled, key)
	}
	st.Revision++
	if err := s.writeTeamSkillState(st); err != nil {
		return domain.SkillChangeResult{}, err
	}
	return domain.SkillChangeResult{
		Enabled: in.Enabled,
		Saved:   true,
	}, nil
}

func (s *Server) teamSkillRootForScope(scope domain.SkillScope, workspaceID string) (string, string, error) {
	if scope == "" || scope == domain.SkillUser {
		return filepath.Join(s.config.Directory, "team-skills"), "Shioji 团队剧本", nil
	}
	if scope != domain.SkillProject {
		return "", "", errors.New("团队剧本仅支持个人全局（user）或项目仓库（project）作用域")
	}
	if strings.TrimSpace(workspaceID) == "" {
		return "", "", errors.New("项目级团队剧本需要所属工作区标识")
	}
	roots, err := s.referenceRoots(protocol.GitQuery{WorkspaceID: workspaceID})
	if err != nil || len(roots) == 0 {
		return "", "", errors.New("无法解析工作区目录")
	}
	return filepath.Join(roots[0], ".shioji", "team-skills"), "项目团队剧本 (.shioji/team-skills)", nil
}

func (s *Server) saveTeamSkill(in domain.TeamSkillSaveInput) (domain.ManagedSkill, error) {
	name := strings.TrimSpace(strings.ToLower(in.Name))
	if !validTeamSkillName.MatchString(name) {
		return domain.ManagedSkill{}, errors.New("团队 Skill 名称仅支持小写字母、数字、连字符和下划线（1-64 字符）")
	}
	scope := in.Scope
	if scope == "" {
		scope = domain.SkillUser
	}
	content := in.Content
	_, isBuiltIn := builtInTeamSkillTemplate(name)
	if in.ResetDefault {
		tpl, ok := builtInTeamSkillTemplate(name)
		if !ok {
			return domain.ManagedSkill{}, errors.New("只有内置团队剧本支持恢复默认")
		}
		content = tpl.Markdown
	}
	if strings.TrimSpace(content) == "" {
		return domain.ManagedSkill{}, errors.New("团队剧本 Markdown 内容不能为空")
	}
	if len(content) > 64<<10 {
		return domain.ManagedSkill{}, errors.New("团队剧本 Markdown 不能超过 64 KiB")
	}
	root, dirLabel, err := s.teamSkillRootForScope(scope, in.WorkspaceID)
	if err != nil {
		return domain.ManagedSkill{}, err
	}
	dir := filepath.Join(root, name)
	path := filepath.Join(dir, "SKILL.md")
	if in.ExpectedPath != "" && in.ExpectedPath != path {
		return domain.ManagedSkill{}, errors.New("剧本目录已变化，请刷新后重试")
	}
	if in.CreateOnly {
		if isBuiltIn || in.ResetDefault {
			return domain.ManagedSkill{}, errors.New("请使用其他名称，内置剧本不能覆盖")
		}
		if err := os.MkdirAll(root, 0700); err != nil {
			return domain.ManagedSkill{}, err
		}
		if err := os.Mkdir(dir, 0700); err != nil {
			if os.IsExist(err) {
				return domain.ManagedSkill{}, errors.New("同名剧本已存在")
			}
			return domain.ManagedSkill{}, err
		}
	} else if err := os.MkdirAll(dir, 0700); err != nil {
		return domain.ManagedSkill{}, err
	}
	tmp := path + ".tmp"
	if err = os.WriteFile(tmp, []byte(content), 0600); err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		_ = os.Remove(tmp)
		if in.CreateOnly {
			_ = os.Remove(dir)
		} // Only remove our empty reservation.
		return domain.ManagedSkill{}, err
	}
	st := s.loadTeamSkillState()
	wsRoot := ""
	if scope == domain.SkillProject {
		wsRoot = filepath.Dir(filepath.Dir(root))
	}
	return domain.ManagedSkill{
		SkillReference: domain.SkillReference{
			ID:   teamSkillIDPrefix + name,
			Name: name,
		},
		Description: parseSkillFrontmatterDescription(content, "团队编排 Skill 剧本"),
		Scope:       scope,
		Directory:   dirLabel,
		Path:        path,
		Enabled:     !st.isDisabled(scope, wsRoot, name),
		CanEnable:   true,
		Team:        true,
		Editable:    true,
		BuiltIn:     isBuiltIn,
	}, nil
}

func (s *Server) deleteTeamSkill(in domain.TeamSkillDeleteInput) error {
	name := strings.TrimSpace(strings.ToLower(in.Name))
	if !validTeamSkillName.MatchString(name) {
		return errors.New("团队 Skill 名称无效")
	}
	scope := in.Scope
	if scope == "" {
		scope = domain.SkillUser
	}
	if scope == domain.SkillUser {
		if _, isBuiltIn := builtInTeamSkillTemplate(name); isBuiltIn {
			return errors.New("内置团队剧本不可删除，可编辑或点击恢复默认")
		}
	}
	root, _, err := s.teamSkillRootForScope(scope, in.WorkspaceID)
	if err != nil {
		return err
	}
	dir := filepath.Join(root, name)
	if in.ExpectedPath != "" && in.ExpectedPath != filepath.Join(dir, "SKILL.md") {
		return errors.New("剧本目录已变化，请刷新后重试")
	}
	return os.RemoveAll(dir)
}
