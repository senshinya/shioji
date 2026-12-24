package conversationui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
	"unsafe"

	"shioji/internal/domain"
)

// ToolTitleInfo is the structured single-line display projection for a tool or
// activity item shared across desktop and iOS clients.
type ToolTitleInfo struct {
	Verb       string // Short Chinese verb or MCP server name; empty for commands/system activities.
	Separator  string // Joiner between Verb and Target; defaults to " " when empty.
	Target     string // Primary subject: description, command, filename, pattern, host, or tool name.
	Meta       string // Optional secondary context without leading "·" (line range, dir, role, etc.).
	CodeTarget bool   // True when Target represents code, paths, commands, regexes, or identifiers.
	Tooltip          string // Full path, command, URL, or description for desktop hover tooltips.
	InlinePath       string // Single file path already named in the heading, used to deduplicate detail rows.
	Command          string // Normalized executable command for IsGitCommand and "copy command" actions.
	IconPresentation string // Optional semantic icon override (e.g. "file-read" / "search" for Codex commandActions).
	HideInput        bool   // True when raw JSON input in item.Text is redundant once readable output exists.

	bashParsed     bool
	bashValidJSON  bool
	bashRawCommand string
	bashHasDesc    bool
}

// Primary returns Verb + Separator + Target without secondary Meta.
func (info ToolTitleInfo) Primary() string {
	switch {
	case info.Verb != "" && info.Target != "":
		sep := info.Separator
		if sep == "" {
			sep = " "
		}
		return info.Verb + sep + info.Target
	case info.Verb != "":
		return info.Verb
	default:
		return info.Target
	}
}

// Full returns the complete single-line display title including secondary Meta.
func (info ToolTitleInfo) Full() string {
	primary := info.Primary()
	if info.Meta == "" {
		return primary
	}
	if primary == "" {
		return info.Meta
	}
	return primary + " · " + info.Meta
}

func isFilePresentation(presentation string) bool {
	return presentation == "files" || presentation == "file-read" || presentation == "file-edit"
}

func isPreservedSystemActivity(item domain.Item) bool {
	if domain.ReasoningSummary(item) || domain.ContextCompaction(item) || domain.ContinuationPresentation(item.Presentation) {
		return true
	}
	if item.Presentation == domain.AutomaticApprovalPresentation {
		return true
	}
	if item.Kind == "activity" && (item.Presentation == "agents" || item.Presentation == "review" || item.Presentation == "context") {
		return true
	}
	return false
}

// ToolCommand extracts the real executable shell command for a command-like tool
// item across Claude Code (JSON input), Codex, and Antigravity.
func ToolCommand(item domain.Item) string {
	if item.Name == "Bash" {
		if in, ok := parseBashInput(item.Text); ok {
			return strings.TrimSpace(string(in.Command))
		}
		return ""
	}
	if item.Presentation == "command" || (item.Kind == "tool" && item.Presentation == "") {
		return strings.TrimSpace(item.Name)
	}
	return ""
}

// CommandOutputText returns the monospace command output block text for a
// command tool item. For Claude Code Bash items, item.Text holds the raw JSON
// tool input while stdout/stderr lives in item.Parts; this replaces the raw
// JSON with the extracted command text when helpful and hides redundant JSON
// when the heading already displays the full single-line command alongside output.
func CommandOutputText(item domain.Item) string {
	if item.Name == "Bash" {
		in, ok := parseBashInput(item.Text)
		return bashCommandOutputText(item, strings.TrimRight(string(in.Command), "\r\n"), strings.TrimSpace(string(in.Description)) != "", ok)
	}
	return strings.TrimRight(item.Text, "\r\n")
}

// CommandOutputTextFor behaves like CommandOutputText but reuses the Bash input
// already parsed into info when available, avoiding redundant JSON decoding.
func CommandOutputTextFor(item domain.Item, info *ToolTitleInfo) string {
	if item.Name == "Bash" {
		if info != nil && info.bashParsed {
			return bashCommandOutputText(item, info.bashRawCommand, info.bashHasDesc, info.bashValidJSON)
		}
		return CommandOutputText(item)
	}
	return strings.TrimRight(item.Text, "\r\n")
}

func bashCommandOutputText(item domain.Item, rawCmd string, hasDesc bool, validJSON bool) string {
	if !validJSON {
		// Streaming incomplete JSON input: never dump partial JSON as stdout.
		if strings.HasPrefix(strings.TrimSpace(item.Text), "{") {
			return ""
		}
		return strings.TrimRight(item.Text, "\r\n")
	}
	if rawCmd == "" {
		return ""
	}
	multiline := strings.ContainsAny(strings.TrimSpace(rawCmd), "\r\n")
	hasParts := len(item.Parts) > 0 || len(item.Files) > 0
	// With description-first headings, keep the real command visible when expanded.
	if hasDesc || multiline || utf8.RuneCountInString(rawCmd) > 120 || !hasParts {
		return rawCmd
	}
	return ""
}

// ParseToolTitle derives a structured single-line title for any tool or activity
// item across Claude Code, Codex, and Antigravity.
func ParseToolTitle(item domain.Item) ToolTitleInfo {
	if isPreservedSystemActivity(item) {
		return ToolTitleInfo{Target: item.Name}
	}
	// Preserve Codex sleep / wait items (e.g. "等待") untouched so inline duration
	// alignment and tests remain exact; Claude Code Monitor is handled below.
	if item.Presentation == "wait" && item.Name != "Monitor" {
		return ToolTitleInfo{Target: item.Name}
	}
	if item.Kind == "tool" || item.Kind == "" {
		if info, ok := parseClaudeToolTitle(item); ok {
			return info
		}
		if info, ok := parseCodexToolTitle(item); ok {
			return info
		}
		if item.Presentation == "command" {
			cmd := strings.TrimSpace(item.Name)
			return ToolTitleInfo{
				Target:     singleLine(item.Name),
				CodeTarget: true,
				Tooltip:    cmd,
				Command:    cmd,
			}
		}
		if item.Presentation == "" {
			return ToolTitleInfo{
				Target:  singleLine(item.Name),
				Tooltip: strings.TrimSpace(item.Name),
				Command: strings.TrimSpace(item.Name),
			}
		}
		if info, ok := parseAntigravityToolTitle(item); ok {
			return info
		}
		if info, ok := splitChineseVerbTitle(item.Name, item.Presentation); ok {
			if len(item.Files) == 1 && item.Files[0].Path != "" {
				info.InlinePath = item.Files[0].Path
				info.Tooltip = item.Files[0].Path
			}
			return info
		}
		if item.Presentation == "result" && isASCIIIdentifier(item.Name) {
			return ToolTitleInfo{
				Verb:       "调用",
				Target:     item.Name,
				CodeTarget: true,
				Tooltip:    item.Name,
			}
		}
	}
	return ToolTitleInfo{Target: item.Name}
}

// DisambiguateToolTitles parses titles for a group of items and qualifies
// duplicate file basenames with the shortest distinguishing parent directory
// (e.g. claudecode/output.go vs codex/output.go).
func DisambiguateToolTitles(items []domain.Item) map[string]ToolTitleInfo {
	return DisambiguateToolTitlesWith(items, ParseToolTitle)
}

// DisambiguateToolTitlesWith behaves like DisambiguateToolTitles but obtains
// each item's base ToolTitleInfo from parse, allowing callers to reuse cached
// per-item title parses across frames and incremental streaming updates.
func DisambiguateToolTitlesWith(items []domain.Item, parse func(domain.Item) ToolTitleInfo) map[string]ToolTitleInfo {
	if parse == nil {
		parse = ParseToolTitle
	}
	parsed := make([]ToolTitleInfo, len(items))
	for i := range items {
		parsed[i] = parse(items[i])
	}
	overrides := distinctToolPaths(parsed)
	result := make(map[string]ToolTitleInfo, len(items))
	for i, info := range parsed {
		if target, ok := overrides[i]; ok {
			info.Target = target
		}
		result[items[i].ID] = info
	}
	return result
}

// Only duplicate basenames need a set of paths. Keep the original titles
// intact so removing a conflicting file restores the unqualified name.
func distinctToolPaths(parsed []ToolTitleInfo) map[int]string {
	var first map[string]string
	var duplicates map[string]map[string]struct{}
	for i := range parsed {
		info := &parsed[i]
		if info.InlinePath == "" || info.Target == "" {
			continue
		}
		if first == nil {
			first = make(map[string]string)
		}
		base := info.Target
		path := cleanSlashPath(info.InlinePath)
		prior, ok := first[base]
		if !ok {
			first[base] = path
			continue
		}
		if prior == path {
			continue
		}
		if duplicates == nil {
			duplicates = make(map[string]map[string]struct{})
		}
		if duplicates[base] == nil {
			duplicates[base] = map[string]struct{}{prior: {}}
		}
		duplicates[base][path] = struct{}{}
	}
	if len(duplicates) == 0 {
		return nil
	}
	resolved := make(map[string]map[string]string, len(duplicates))
	for base, paths := range duplicates {
		resolved[base] = disambiguatePathSuffixes(paths)
	}
	overrides := make(map[int]string)
	for i := range parsed {
		info := &parsed[i]
		if paths := resolved[info.Target]; paths != nil && info.InlinePath != "" {
			if suffix, ok := paths[cleanSlashPath(info.InlinePath)]; ok {
				overrides[i] = suffix
			}
		}
	}
	return overrides
}

// ToolTitle returns the single-line heading text and any inline file path that
// the detail area can omit to avoid duplication.
func ToolTitle(item domain.Item) (title, inlinePath string) {
	info := ParseToolTitle(item)
	return info.Full(), info.InlinePath
}

func ToolForDisplay(item domain.Item) domain.Item {
	if item.Presentation != "command" {
		return item
	}
	for i, part := range item.Parts {
		if part.Kind == "text" && part.Label == "工作目录" {
			item.Parts = slices.Delete(slices.Clone(item.Parts), i, i+1)
			break
		}
	}
	return item
}

// ToolResult keeps technical MCP data available behind a single disclosure and
// hides redundant raw JSON tool input when readable output or files exist.
func ToolResult(item domain.Item) (string, []domain.ContentPart, []domain.ContentPart) {
	text := item.Text
	if item.Presentation != "mcp" {
		info := ParseToolTitle(item)
		if (info.HideInput || info.InlinePath != "") && json.Valid([]byte(text)) && (len(item.Parts) > 0 || len(item.Files) > 0) {
			text = ""
		}
		return text, item.Parts, nil
	}
	var readable, raw []domain.ContentPart
	if json.Valid([]byte(text)) {
		raw = append(raw, domain.ContentPart{Kind: "code", Label: "参数", Text: text})
		text = ""
	}
	for _, part := range item.Parts {
		switch {
		case part.Kind == "resource", part.Kind == "code" && (part.Label == "结构化结果" || part.Label == "参数"):
			raw = append(raw, part)
		default:
			readable = append(readable, part)
		}
	}
	// Some servers return exactly the same object as text and structured data.
	// Keep that text accessible once, in the structured view.
	readable = slices.DeleteFunc(readable, func(part domain.ContentPart) bool {
		if part.Kind != "text" {
			return false
		}
		var plain bytes.Buffer
		if json.Compact(&plain, []byte(part.Text)) != nil {
			return false
		}
		for _, detail := range raw {
			var structured bytes.Buffer
			if detail.Label == "结构化结果" && json.Compact(&structured, []byte(detail.Text)) == nil &&
				bytes.Equal(plain.Bytes(), structured.Bytes()) {
				return true
			}
		}
		return false
	})
	return text, readable, raw
}

func parseClaudeToolTitle(item domain.Item) (ToolTitleInfo, bool) {
	switch item.Name {
	case "Bash":
		in, hasObj := parseBashInput(item.Text)
		rawCmd := strings.TrimRight(string(in.Command), "\r\n")
		cmd := strings.TrimSpace(string(in.Command))
		desc := strings.TrimSpace(string(in.Description))
		bg := bool(in.RunInBackground)
		multiline := strings.ContainsAny(cmd, "\r\n")
		var metaParts []string
		if desc != "" && multiline {
			metaParts = append(metaParts, "多行脚本")
		}
		if bg {
			metaParts = append(metaParts, "后台")
		}
		meta := strings.Join(metaParts, " · ")
		// Confirmed strategy (opt-bash-desc): description-first, fallback to command.
		if desc != "" {
			tooltip := cmd
			if tooltip == "" {
				tooltip = desc
			}
			return ToolTitleInfo{
				Target:         singleLine(desc),
				Meta:           meta,
				CodeTarget:     false,
				Tooltip:        tooltip,
				Command:        cmd,
				HideInput:      true,
				bashParsed:     true,
				bashValidJSON:  hasObj,
				bashRawCommand: rawCmd,
				bashHasDesc:    true,
			}, true
		}
		if cmd != "" {
			return ToolTitleInfo{
				Target:         singleLine(cmd),
				Meta:           meta,
				CodeTarget:     true,
				Tooltip:        cmd,
				Command:        cmd,
				HideInput:      true,
				bashParsed:     true,
				bashValidJSON:  hasObj,
				bashRawCommand: rawCmd,
			}, true
		}
		return ToolTitleInfo{
			Verb:           "执行命令",
			Meta:           meta,
			HideInput:      hasObj,
			bashParsed:     true,
			bashValidJSON:  hasObj,
			bashRawCommand: rawCmd,
		}, true

	case "Read":
		var in struct {
			FilePath jsonScalarString `json:"file_path"`
			Pages    jsonScalarString `json:"pages"`
			Offset   jsonLooseInt     `json:"offset"`
			Limit    jsonLooseInt     `json:"limit"`
		}
		hasObj := unmarshalJSONObject(item.Text, &in)
		filePath := string(in.FilePath)
		if filePath == "" && len(item.Files) == 1 {
			filePath = item.Files[0].Path
		}
		if filePath == "" {
			return ToolTitleInfo{Verb: "读取文件", HideInput: hasObj}, true
		}
		meta := ""
		if pages := strings.TrimSpace(string(in.Pages)); pages != "" {
			meta = fmt.Sprintf("第 %s 页", pages)
		} else {
			offset, hasOffset := in.Offset.val, in.Offset.ok
			limit, hasLimit := in.Limit.val, in.Limit.ok
			switch {
			case hasOffset && offset > 0 && hasLimit && limit > 0:
				meta = fmt.Sprintf("%d-%d 行", offset, offset+limit-1)
			case hasOffset && offset > 0:
				meta = fmt.Sprintf("第 %d 行起", offset)
			case hasLimit && limit > 0:
				meta = fmt.Sprintf("前 %d 行", limit)
			}
		}
		return ToolTitleInfo{
			Verb:       "读取",
			Target:     pathBase(filePath),
			Meta:       meta,
			CodeTarget: true,
			Tooltip:    filePath,
			InlinePath: filePath,
			HideInput:  true,
		}, true

	case "Edit":
		var in struct {
			FilePath jsonScalarString `json:"file_path"`
		}
		hasObj := unmarshalJSONObject(item.Text, &in)
		filePath := string(in.FilePath)
		if filePath == "" && len(item.Files) == 1 {
			filePath = item.Files[0].Path
		}
		if filePath == "" {
			return ToolTitleInfo{Verb: "编辑文件", HideInput: hasObj}, true
		}
		return ToolTitleInfo{
			Verb:       "编辑",
			Target:     pathBase(filePath),
			CodeTarget: true,
			Tooltip:    filePath,
			InlinePath: filePath,
			HideInput:  true,
		}, true

	case "Write":
		var in struct {
			FilePath jsonScalarString `json:"file_path"`
		}
		hasObj := unmarshalJSONObject(item.Text, &in)
		filePath := string(in.FilePath)
		if filePath == "" && len(item.Files) == 1 {
			filePath = item.Files[0].Path
		}
		if filePath == "" {
			return ToolTitleInfo{Verb: "写入文件", HideInput: hasObj}, true
		}
		return ToolTitleInfo{
			Verb:       "写入",
			Target:     pathBase(filePath),
			CodeTarget: true,
			Tooltip:    filePath,
			InlinePath: filePath,
			HideInput:  true,
		}, true

	case "MultiEdit":
		var in struct {
			FilePath jsonScalarString `json:"file_path"`
			Edits    jsonArrayLen     `json:"edits"`
		}
		hasObj := unmarshalJSONObject(item.Text, &in)
		filePath := string(in.FilePath)
		if filePath == "" && len(item.Files) == 1 {
			filePath = item.Files[0].Path
		}
		if filePath == "" {
			return ToolTitleInfo{Verb: "批量编辑", HideInput: hasObj}, true
		}
		meta := ""
		if in.Edits > 0 {
			meta = fmt.Sprintf("%d 处", int(in.Edits))
		}
		return ToolTitleInfo{
			Verb:       "编辑",
			Target:     pathBase(filePath),
			Meta:       meta,
			CodeTarget: true,
			Tooltip:    filePath,
			InlinePath: filePath,
			HideInput:  true,
		}, true

	case "NotebookEdit":
		var in struct {
			NotebookPath jsonScalarString `json:"notebook_path"`
		}
		hasObj := unmarshalJSONObject(item.Text, &in)
		nbPath := string(in.NotebookPath)
		if nbPath == "" && len(item.Files) == 1 {
			nbPath = item.Files[0].Path
		}
		if nbPath == "" {
			return ToolTitleInfo{Verb: "编辑笔记本", HideInput: hasObj}, true
		}
		return ToolTitleInfo{
			Verb:       "编辑笔记本",
			Target:     pathBase(nbPath),
			CodeTarget: true,
			Tooltip:    nbPath,
			InlinePath: nbPath,
			HideInput:  true,
		}, true

	case "Glob":
		var in struct {
			Pattern jsonScalarString `json:"pattern"`
			Path    jsonScalarString `json:"path"`
		}
		hasObj := unmarshalJSONObject(item.Text, &in)
		pattern := strings.TrimSpace(string(in.Pattern))
		dir := strings.TrimSpace(string(in.Path))
		if pattern == "" {
			return ToolTitleInfo{Verb: "查找文件", HideInput: hasObj}, true
		}
		tooltip := pattern
		if dir != "" {
			tooltip = pattern + " · " + dir
		}
		return ToolTitleInfo{
			Verb:       "查找文件",
			Target:     singleLine(pattern),
			Meta:       shortDir(dir),
			CodeTarget: true,
			Tooltip:    tooltip,
			HideInput:  true,
		}, true

	case "Grep":
		var in struct {
			Pattern jsonScalarString `json:"pattern"`
			Path    jsonScalarString `json:"path"`
			Glob    jsonScalarString `json:"glob"`
			Type    jsonScalarString `json:"type"`
		}
		hasObj := unmarshalJSONObject(item.Text, &in)
		pattern := strings.TrimSpace(string(in.Pattern))
		if pattern == "" {
			return ToolTitleInfo{Verb: "搜索代码", HideInput: hasObj}, true
		}
		dir := strings.TrimSpace(string(in.Path))
		glob := strings.TrimSpace(string(in.Glob))
		fileType := strings.TrimSpace(string(in.Type))
		meta := shortDir(dir)
		if meta == "" {
			meta = glob
		}
		if meta == "" {
			meta = fileType
		}
		tooltip := pattern
		if scope := firstNonEmpty(dir, glob, fileType); scope != "" {
			tooltip = pattern + " · " + scope
		}
		return ToolTitleInfo{
			Verb:       "搜索",
			Target:     quoteSnippet(pattern, 60),
			Meta:       meta,
			CodeTarget: true,
			Tooltip:    tooltip,
			HideInput:  true,
		}, true

	case "ToolSearch":
		var in struct {
			Query jsonScalarString `json:"query"`
		}
		hasObj := unmarshalJSONObject(item.Text, &in)
		query := strings.TrimSpace(string(in.Query))
		if query == "" {
			return ToolTitleInfo{Verb: "查找工具", HideInput: hasObj}, true
		}
		return ToolTitleInfo{
			Verb:       "查找工具",
			Target:     singleLine(query),
			CodeTarget: true,
			Tooltip:    query,
			HideInput:  true,
		}, true

	case "WebSearch":
		var in struct {
			Query jsonScalarString `json:"query"`
		}
		hasObj := unmarshalJSONObject(item.Text, &in)
		query := strings.TrimSpace(string(in.Query))
		if query == "" {
			return ToolTitleInfo{Verb: "搜索网页", HideInput: hasObj}, true
		}
		return ToolTitleInfo{
			Verb:      "搜索网页",
			Target:    quoteSnippet(query, 60),
			Tooltip:   query,
			HideInput: true,
		}, true

	case "WebFetch":
		var in struct {
			URL jsonScalarString `json:"url"`
		}
		hasObj := unmarshalJSONObject(item.Text, &in)
		rawURL := strings.TrimSpace(string(in.URL))
		if rawURL == "" {
			return ToolTitleInfo{Verb: "读取网页", HideInput: hasObj}, true
		}
		return ToolTitleInfo{
			Verb:       "读取网页",
			Target:     shortURL(rawURL),
			CodeTarget: true,
			Tooltip:    rawURL,
			HideInput:  true,
		}, true

	case "Agent", "Task":
		var in struct {
			Description     jsonScalarString `json:"description"`
			Prompt          jsonScalarString `json:"prompt"`
			SubagentType    jsonScalarString `json:"subagent_type"`
			RunInBackground jsonLooseBool    `json:"run_in_background"`
		}
		hasObj := unmarshalJSONObject(item.Text, &in)
		desc := strings.TrimSpace(string(in.Description))
		prompt := strings.TrimSpace(string(in.Prompt))
		agentType := strings.TrimSpace(string(in.SubagentType))
		bg := bool(in.RunInBackground)
		var metaParts []string
		if agentType != "" {
			metaParts = append(metaParts, agentType)
		}
		if bg {
			metaParts = append(metaParts, "后台")
		}
		meta := strings.Join(metaParts, " · ")
		target := singleLine(desc)
		tooltip := desc
		if target == "" && prompt != "" {
			line := firstLine(prompt)
			target = truncateRunes(line, 36)
			tooltip = line
		}
		if target == "" {
			return ToolTitleInfo{Verb: "启动子代理", Meta: meta, HideInput: hasObj}, true
		}
		return ToolTitleInfo{
			Verb:      "子代理",
			Target:    target,
			Meta:      meta,
			Tooltip:   tooltip,
			HideInput: true,
		}, true

	case "Skill":
		var in struct {
			Skill jsonScalarString `json:"skill"`
			Args  jsonScalarString `json:"args"`
		}
		hasObj := unmarshalJSONObject(item.Text, &in)
		skill := strings.TrimSpace(string(in.Skill))
		args := strings.TrimSpace(string(in.Args))
		if skill == "" {
			return ToolTitleInfo{Verb: "调用技能", HideInput: hasObj}, true
		}
		tooltip := skill
		if args != "" {
			tooltip = skill + " " + args
		}
		return ToolTitleInfo{
			Verb:       "技能",
			Target:     skill,
			Meta:       truncateRunes(singleLine(args), 32),
			CodeTarget: true,
			Tooltip:    tooltip,
			HideInput:  true,
		}, true

	case "TodoWrite":
		obj, hasObj := parseJSONObject(item.Text)
		todos, _ := obj["todos"].([]any)
		if len(todos) == 0 {
			return ToolTitleInfo{Verb: "更新任务清单", HideInput: hasObj}, true
		}
		active := 0
		for _, entry := range todos {
			if m, ok := entry.(map[string]any); ok && jsonString(m, "status") == "in_progress" {
				active++
			}
		}
		meta := ""
		if active > 0 {
			meta = fmt.Sprintf("进行中 %d", active)
		}
		return ToolTitleInfo{
			Verb:      "更新任务清单",
			Target:    fmt.Sprintf("%d 项", len(todos)),
			Meta:      meta,
			HideInput: true,
		}, true

	case "TaskCreate":
		var in struct {
			Subject jsonScalarString `json:"subject"`
		}
		hasObj := unmarshalJSONObject(item.Text, &in)
		subject := strings.TrimSpace(string(in.Subject))
		return ToolTitleInfo{
			Verb:      "创建任务",
			Target:    truncateRunes(singleLine(subject), 40),
			Tooltip:   subject,
			HideInput: hasObj,
		}, true

	case "TaskUpdate":
		var in struct {
			Subject jsonScalarString `json:"subject"`
			TaskID  jsonScalarString `json:"taskId"`
			TaskID2 jsonScalarString `json:"task_id"`
			Status  jsonScalarString `json:"status"`
		}
		hasObj := unmarshalJSONObject(item.Text, &in)
		subject := strings.TrimSpace(string(in.Subject))
		id := strings.TrimSpace(firstNonEmpty(string(in.TaskID), string(in.TaskID2)))
		target := truncateRunes(singleLine(subject), 40)
		codeTarget := false
		if target == "" && id != "" {
			target = "#" + id
			codeTarget = true
		}
		meta := taskStatusLabel(strings.TrimSpace(string(in.Status)))
		return ToolTitleInfo{
			Verb:       "更新任务",
			Target:     target,
			Meta:       meta,
			CodeTarget: codeTarget,
			Tooltip:    firstNonEmpty(subject, target),
			HideInput:  hasObj,
		}, true

	case "TaskList":
		hasObj := isJSONObject(item.Text)
		return ToolTitleInfo{Verb: "查看任务列表", HideInput: hasObj}, true

	case "TaskGet":
		var in struct {
			TaskID  jsonScalarString `json:"taskId"`
			TaskID2 jsonScalarString `json:"task_id"`
		}
		hasObj := unmarshalJSONObject(item.Text, &in)
		id := strings.TrimSpace(firstNonEmpty(string(in.TaskID), string(in.TaskID2)))
		target := ""
		if id != "" {
			target = "#" + id
		}
		return ToolTitleInfo{
			Verb:       "查看任务",
			Target:     target,
			CodeTarget: target != "",
			HideInput:  hasObj,
		}, true

	case "TaskOutput":
		var in struct {
			TaskID  jsonScalarString `json:"task_id"`
			TaskID2 jsonScalarString `json:"taskId"`
		}
		hasObj := unmarshalJSONObject(item.Text, &in)
		id := strings.TrimSpace(firstNonEmpty(string(in.TaskID), string(in.TaskID2)))
		target := ""
		if id != "" {
			target = "#" + id
		}
		return ToolTitleInfo{
			Verb:       "读取任务输出",
			Target:     target,
			CodeTarget: target != "",
			HideInput:  hasObj,
		}, true

	case "TaskStop":
		var in struct {
			TaskID  jsonScalarString `json:"task_id"`
			TaskID2 jsonScalarString `json:"taskId"`
		}
		hasObj := unmarshalJSONObject(item.Text, &in)
		id := strings.TrimSpace(firstNonEmpty(string(in.TaskID), string(in.TaskID2)))
		target := ""
		if id != "" {
			target = "#" + id
		}
		return ToolTitleInfo{
			Verb:       "停止任务",
			Target:     target,
			CodeTarget: target != "",
			HideInput:  hasObj,
		}, true

	case "EnterPlanMode":
		hasObj := isJSONObject(item.Text)
		return ToolTitleInfo{Verb: "进入计划模式", HideInput: hasObj}, true

	case "ExitPlanMode":
		hasObj := isJSONObject(item.Text)
		return ToolTitleInfo{Verb: "提交实施计划", HideInput: hasObj}, true

	case "AskUserQuestion":
		obj, hasObj := parseJSONObject(item.Text)
		question := ""
		if questions, ok := obj["questions"].([]any); ok && len(questions) > 0 {
			if first, ok := questions[0].(map[string]any); ok {
				question = strings.TrimSpace(firstNonEmpty(jsonString(first, "question"), jsonString(first, "header")))
			}
		}
		return ToolTitleInfo{
			Verb:      "向你提问",
			Target:    truncateRunes(singleLine(question), 40),
			Tooltip:   question,
			HideInput: hasObj,
		}, true

	case "Monitor":
		var in struct {
			Description jsonScalarString `json:"description"`
			Command     jsonScalarString `json:"command"`
		}
		hasObj := unmarshalJSONObject(item.Text, &in)
		desc := strings.TrimSpace(string(in.Description))
		cmd := strings.TrimSpace(string(in.Command))
		if desc != "" {
			return ToolTitleInfo{
				Verb:      "监听",
				Target:    singleLine(desc),
				Tooltip:   firstNonEmpty(cmd, desc),
				HideInput: true,
			}, true
		}
		if cmd != "" {
			return ToolTitleInfo{
				Verb:       "监听",
				Target:     singleLine(cmd),
				CodeTarget: true,
				Tooltip:    cmd,
				HideInput:  true,
			}, true
		}
		return ToolTitleInfo{Verb: "监听事件", HideInput: hasObj}, true
	}

	if strings.HasPrefix(item.Name, "mcp__") {
		if item.Name == "mcp__shioji_goal__report_goal" {
			var in struct {
				Summary jsonScalarString `json:"summary"`
				Status  jsonScalarString `json:"status"`
			}
			unmarshalJSONObject(item.Text, &in)
			summary := strings.TrimSpace(firstNonEmpty(string(in.Summary), string(in.Status)))
			return ToolTitleInfo{
				Verb:    "汇报目标进度",
				Meta:    truncateRunes(singleLine(summary), 28),
				Tooltip: summary,
			}, true
		}
		hint := extractShortArgHintFromJSON(item.Text)
		rest := strings.TrimPrefix(item.Name, "mcp__")
		server, tool, ok := strings.Cut(rest, "__")
		if ok && server != "" && tool != "" {
			return ToolTitleInfo{
				Verb:       server,
				Separator:  " · ",
				Target:     tool,
				Meta:       hint,
				CodeTarget: true,
				Tooltip:    server + " · " + tool,
			}, true
		}
		return ToolTitleInfo{
			Verb:       "MCP",
			Separator:  " · ",
			Target:     rest,
			Meta:       hint,
			CodeTarget: true,
			Tooltip:    rest,
		}, true
	}
	return ToolTitleInfo{}, false
}

func parseCodexCommandActions(item domain.Item) (ToolTitleInfo, bool) {
	if len(item.CommandActions) == 0 {
		return ToolTitleInfo{}, false
	}
	kind := item.CommandActions[0].Type
	switch kind {
	case "read", "search", "listFiles":
	default:
		return ToolTitleInfo{}, false
	}
	for _, action := range item.CommandActions[1:] {
		if action.Type != kind {
			return ToolTitleInfo{}, false
		}
	}
	cmd := strings.TrimSpace(item.Name)
	switch kind {
	case "read":
		type readEntry struct {
			path string
			name string
		}
		var unique []readEntry
		seen := map[string]struct{}{}
		for _, a := range item.CommandActions {
			p := strings.TrimSpace(a.Path)
			name := strings.TrimSpace(a.Name)
			key := cleanSlashPath(p)
			if key == "" {
				key = name
			}
			if key == "" {
				continue
			}
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			unique = append(unique, readEntry{path: p, name: name})
		}
		if len(unique) == 0 {
			return ToolTitleInfo{}, false
		}
		first := unique[0]
		target := pathBase(first.path)
		if target == "" {
			target = pathBase(first.name)
		}
		if target == "" {
			return ToolTitleInfo{}, false
		}
		info := ToolTitleInfo{
			Verb:             "读取",
			Target:           target,
			CodeTarget:       true,
			Tooltip:          firstNonEmpty(cmd, first.path, first.name),
			Command:          cmd,
			IconPresentation: "file-read",
		}
		if len(unique) == 1 {
			info.InlinePath = first.path
		} else {
			info.Meta = fmt.Sprintf("等 %d 个文件", len(unique))
		}
		return info, true

	case "search":
		type searchEntry struct {
			query string
			path  string
		}
		var unique []searchEntry
		seen := map[string]struct{}{}
		for _, a := range item.CommandActions {
			q := strings.TrimSpace(a.Query)
			p := strings.TrimSpace(a.Path)
			key := q + "\x00" + cleanSlashPath(p)
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			unique = append(unique, searchEntry{query: q, path: p})
		}
		if len(unique) == 0 {
			return ToolTitleInfo{}, false
		}
		first := unique[0]
		firstQuery := first.query
		if firstQuery == "" {
			for _, u := range unique[1:] {
				if u.query != "" {
					firstQuery = u.query
					break
				}
			}
		}
		info := ToolTitleInfo{
			Verb:             "搜索",
			Tooltip:          cmd,
			Command:          cmd,
			IconPresentation: "search",
		}
		if len(unique) == 1 {
			switch {
			case first.query != "":
				info.Target = quoteSnippet(first.query, 60)
				info.Meta = shortDir(first.path)
				info.CodeTarget = true
			case shortDir(first.path) != "":
				info.Target = shortDir(first.path)
				info.CodeTarget = true
			default:
				info.Verb = "搜索代码"
			}
			return info, true
		}
		if firstQuery != "" {
			info.Target = quoteSnippet(firstQuery, 60)
			info.CodeTarget = true
		} else if dir := shortDir(first.path); dir != "" {
			info.Target = dir
			info.CodeTarget = true
		} else {
			info.Verb = "搜索代码"
		}
		info.Meta = fmt.Sprintf("等 %d 项", len(unique))
		return info, true

	case "listFiles":
		var dirs []string
		seen := map[string]struct{}{}
		for _, a := range item.CommandActions {
			dir := shortDir(a.Path)
			if dir == "" {
				continue
			}
			if _, ok := seen[dir]; ok {
				continue
			}
			seen[dir] = struct{}{}
			dirs = append(dirs, dir)
		}
		info := ToolTitleInfo{
			Verb:             "列出文件",
			Tooltip:          cmd,
			Command:          cmd,
			IconPresentation: "search",
		}
		if len(dirs) == 1 {
			info.Target = dirs[0]
			info.CodeTarget = true
		} else if len(dirs) > 1 {
			info.Target = dirs[0]
			info.Meta = fmt.Sprintf("等 %d 个目录", len(dirs))
			info.CodeTarget = true
		}
		return info, true
	}
	return ToolTitleInfo{}, false
}

func parseCodexToolTitle(item domain.Item) (ToolTitleInfo, bool) {
	if item.Presentation == "command" && len(item.CommandActions) > 0 {
		if info, ok := parseCodexCommandActions(item); ok {
			return info, true
		}
	}

	// File changes (Codex fileChange or generic single/multi-file edits).
	if isFilePresentation(item.Presentation) && len(item.Files) > 0 {
		if len(item.Files) == 1 && item.Files[0].Path != "" {
			f := item.Files[0]
			verb := "编辑"
			meta := ""
			if item.Presentation == "files" {
				if existing, ok := splitChineseVerbTitle(item.Name, item.Presentation); ok && existing.Verb != "" {
					verb = existing.Verb
				}
			}
			switch {
			case f.Destination != "":
				verb = "移动"
				meta = "→ " + pathBase(f.Destination)
			case f.Kind == "add" && item.Presentation != "files":
				verb = "新建"
			case f.Kind == "delete":
				verb = "删除"
			case item.Presentation == "file-read":
				verb = "读取"
			}
			tooltip := f.Path
			if f.Destination != "" {
				tooltip = f.Path + " → " + f.Destination
			}
			return ToolTitleInfo{
				Verb:       verb,
				Target:     pathBase(f.Path),
				Meta:       meta,
				CodeTarget: true,
				Tooltip:    tooltip,
				InlinePath: f.Path,
			}, true
		}
		if len(item.Files) > 1 {
			meta := ""
			var allPaths []string
			for _, f := range item.Files {
				if f.Path != "" {
					allPaths = append(allPaths, f.Path)
					if meta == "" {
						meta = pathBase(f.Path) + " 等"
					}
				}
			}
			return ToolTitleInfo{
				Verb:    "编辑",
				Target:  fmt.Sprintf("%d 个文件", len(item.Files)),
				Meta:    meta,
				Tooltip: strings.Join(allPaths, "\n"),
			}, true
		}
	}

	switch item.Presentation {
	case "web":
		switch item.Name {
		case "搜索网页":
			q := findPartText(item.Parts, "查询", "")
			return ToolTitleInfo{
				Verb:    "搜索网页",
				Target:  quoteSnippet(q, 60),
				Tooltip: q,
			}, true
		case "打开网页":
			u := findPartText(item.Parts, "网页")
			return ToolTitleInfo{
				Verb:       "打开网页",
				Target:     shortURL(u),
				CodeTarget: u != "",
				Tooltip:    u,
			}, true
		case "查找页面内容", "页内查找":
			p := findPartText(item.Parts, "查找")
			return ToolTitleInfo{
				Verb:       "页内查找",
				Target:     quoteSnippet(p, 60),
				CodeTarget: p != "",
				Tooltip:    p,
			}, true
		}

	case "image":
		if rest, ok := strings.CutPrefix(item.Name, "查看图片 "); ok && strings.TrimSpace(rest) != "" {
			rest = strings.TrimSpace(rest)
			return ToolTitleInfo{
				Verb:       "查看图片",
				Target:     pathBase(rest),
				CodeTarget: true,
				Tooltip:    rest,
			}, true
		}
		if rest, ok := strings.CutPrefix(item.Name, "查看 "); ok && strings.TrimSpace(rest) != "" {
			rest = strings.TrimSpace(rest)
			return ToolTitleInfo{
				Verb:       "查看图片",
				Target:     pathBase(rest),
				CodeTarget: true,
				Tooltip:    rest,
			}, true
		}
		if item.Name == "生成图片" {
			prompt := findPartText(item.Parts, "提示词")
			return ToolTitleInfo{
				Verb:    "生成图片",
				Target:  truncateRunes(firstLine(prompt), 28),
				Tooltip: prompt,
			}, true
		}

	case "agents":
		if item.Name != "" {
			prompt := findPartText(item.Parts, "任务", "输入", "消息")
			return ToolTitleInfo{
				Verb:    item.Name,
				Target:  truncateRunes(firstLine(prompt), 36),
				Tooltip: prompt,
			}, true
		}

	case "mcp":
		if server, tool, ok := strings.Cut(item.Name, " · "); ok && server != "" && tool != "" {
			meta := extractMCPPartArgHint(item)
			return ToolTitleInfo{
				Verb:       server,
				Separator:  " · ",
				Target:     tool,
				Meta:       meta,
				CodeTarget: true,
				Tooltip:    item.Name,
			}, true
		}
		if item.Name != "" {
			return ToolTitleInfo{
				Target:     item.Name,
				Meta:       extractMCPPartArgHint(item),
				CodeTarget: isASCIIIdentifier(item.Name),
				Tooltip:    item.Name,
			}, true
		}
	}

	return ToolTitleInfo{}, false
}

func parseAntigravityToolTitle(item domain.Item) (ToolTitleInfo, bool) {
	prefixes := []struct {
		prefix string
		verb   string
		kind   string // "file", "url", "search"
	}{
		{"Read ", "读取", "file"},
		{"Edit ", "编辑", "file"},
		{"Write ", "写入", "file"},
		{"Delete ", "删除", "file"},
		{"Move ", "移动", "file"},
		{"Search ", "搜索", "search"},
		{"Fetch ", "读取网页", "url"},
	}
	for _, p := range prefixes {
		switch p.kind {
		case "file":
			if !isFilePresentation(item.Presentation) {
				continue
			}
		case "search":
			if item.Presentation != "search" {
				continue
			}
		case "url":
			if item.Presentation != "web" {
				continue
			}
		}
		if rest, ok := strings.CutPrefix(item.Name, p.prefix); ok {
			rest = strings.TrimSpace(rest)
			if rest == "" {
				continue
			}
			switch p.kind {
			case "file":
				info := ToolTitleInfo{
					Verb:       p.verb,
					Target:     pathBase(rest),
					CodeTarget: true,
					Tooltip:    rest,
				}
				if looksLikePath(rest) {
					info.InlinePath = rest
				}
				return info, true
			case "url":
				return ToolTitleInfo{
					Verb:       p.verb,
					Target:     shortURL(rest),
					CodeTarget: true,
					Tooltip:    rest,
				}, true
			case "search":
				return ToolTitleInfo{
					Verb:       p.verb,
					Target:     singleLine(rest),
					CodeTarget: true,
					Tooltip:    rest,
				}, true
			}
		}
	}
	return ToolTitleInfo{}, false
}

func splitChineseVerbTitle(name, presentation string) (ToolTitleInfo, bool) {
	verbs := []struct {
		prefix string
		code   bool
	}{
		{"读取 ", true},
		{"编辑 ", true},
		{"写入 ", true},
		{"新建 ", true},
		{"删除 ", true},
		{"移动 ", true},
		{"查找文件 ", true},
		{"查找工具 ", true},
		{"搜索 ", true},
		{"搜索网页 ", false},
		{"读取网页 ", true},
		{"打开网页 ", true},
		{"页内查找 ", true},
		{"查看图片 ", true},
		{"生成图片 ", false},
		{"子代理 ", false},
		{"技能 ", true},
	}
	for _, v := range verbs {
		if rest, ok := strings.CutPrefix(name, v.prefix); ok {
			rest = strings.TrimSpace(rest)
			if rest == "" {
				continue
			}
			return ToolTitleInfo{
				Verb:       strings.TrimSpace(v.prefix),
				Target:     rest,
				CodeTarget: v.code || isFilePresentation(presentation),
				Tooltip:    name,
			}, true
		}
	}
	return ToolTitleInfo{}, false
}

type bashToolInput struct {
	Command         jsonScalarString `json:"command"`
	Description     jsonScalarString `json:"description"`
	RunInBackground jsonLooseBool    `json:"run_in_background"`
}

func parseBashInput(raw string) (bashToolInput, bool) {
	var in bashToolInput
	ok := unmarshalJSONObject(raw, &in)
	return in, ok
}

// jsonScalarString matches jsonString's permissive conversion: JSON strings
// and numbers become strings, while null/bool/object/array decode to "".
type jsonScalarString string

func (s *jsonScalarString) UnmarshalJSON(b []byte) error {
	if len(b) == 0 {
		*s = ""
		return nil
	}
	switch b[0] {
	case '"':
		var v string
		if err := json.Unmarshal(b, &v); err != nil {
			return err
		}
		*s = jsonScalarString(v)
	case '-', '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
		var f float64
		if err := json.Unmarshal(b, &f); err != nil {
			return err
		}
		*s = jsonScalarString(strconv.FormatFloat(f, 'f', -1, 64))
	default:
		*s = ""
	}
	return nil
}

// jsonLooseInt matches jsonInt's permissive conversion from JSON numbers or
// integer strings, ignoring other value types.
type jsonLooseInt struct {
	val int
	ok  bool
}

func (i *jsonLooseInt) UnmarshalJSON(b []byte) error {
	if len(b) == 0 {
		i.val, i.ok = 0, false
		return nil
	}
	switch b[0] {
	case '"':
		var v string
		if err := json.Unmarshal(b, &v); err != nil {
			return err
		}
		n, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil {
			i.val, i.ok = 0, false
			return nil
		}
		i.val, i.ok = n, true
	case '-', '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
		var f float64
		if err := json.Unmarshal(b, &f); err != nil {
			return err
		}
		i.val, i.ok = int(f), true
	default:
		i.val, i.ok = 0, false
	}
	return nil
}

// jsonLooseBool matches jsonBool's conversion: only JSON true yields true.
type jsonLooseBool bool

func (v *jsonLooseBool) UnmarshalJSON(b []byte) error {
	*v = len(b) == 4 && b[0] == 't' && b[1] == 'r' && b[2] == 'u' && b[3] == 'e'
	return nil
}

type jsonDiscard struct{}

func (*jsonDiscard) UnmarshalJSON([]byte) error { return nil }

// jsonArrayLen counts elements of a JSON array without allocating element payloads.
type jsonArrayLen int

func (n *jsonArrayLen) UnmarshalJSON(b []byte) error {
	if len(b) == 0 || b[0] != '[' {
		*n = 0
		return nil
	}
	var elems []jsonDiscard
	if err := json.Unmarshal(b, &elems); err != nil {
		return err
	}
	*n = jsonArrayLen(len(elems))
	return nil
}

func trimmedJSONObjectBytes(raw string) ([]byte, bool) {
	trimmed := strings.TrimSpace(raw)
	if len(trimmed) < 2 || trimmed[0] != '{' || trimmed[len(trimmed)-1] != '}' {
		return nil, false
	}
	return unsafe.Slice(unsafe.StringData(trimmed), len(trimmed)), true
}

func isJSONObject(raw string) bool {
	b, ok := trimmedJSONObjectBytes(raw)
	if !ok {
		return false
	}
	return json.Valid(b)
}

func unmarshalJSONObject[T any](raw string, dst *T) bool {
	b, ok := trimmedJSONObjectBytes(raw)
	if !ok {
		return false
	}
	return json.Unmarshal(b, dst) == nil
}

func parseJSONObject(raw string) (map[string]any, bool) {
	b, ok := trimmedJSONObjectBytes(raw)
	if !ok {
		return nil, false
	}
	var obj map[string]any
	if err := json.Unmarshal(b, &obj); err != nil || obj == nil {
		return nil, false
	}
	return obj, true
}

func jsonString(obj map[string]any, key string) string {
	if obj == nil {
		return ""
	}
	v, ok := obj[key]
	if !ok || v == nil {
		return ""
	}
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case json.Number:
		return x.String()
	default:
		return ""
	}
}

func findPartText(parts []domain.ContentPart, labels ...string) string {
	for _, want := range labels {
		for _, p := range parts {
			if p.Label == want && strings.TrimSpace(p.Text) != "" {
				return strings.TrimSpace(p.Text)
			}
		}
	}
	return ""
}

func extractMCPPartArgHint(item domain.Item) string {
	if hint := extractShortArgHintFromJSON(item.Text); hint != "" {
		return hint
	}
	for _, part := range item.Parts {
		if part.Kind == "code" && part.Label == "参数" {
			if hint := extractShortArgHintFromJSON(part.Text); hint != "" {
				return hint
			}
		}
	}
	return ""
}

func extractShortArgHintFromJSON(raw string) string {
	var in struct {
		Query    jsonScalarString `json:"query"`
		Q        jsonScalarString `json:"q"`
		Path     jsonScalarString `json:"path"`
		FilePath jsonScalarString `json:"file_path"`
		Repo     jsonScalarString `json:"repo"`
		Name     jsonScalarString `json:"name"`
		ID       jsonScalarString `json:"id"`
		Issue    jsonScalarString `json:"issue"`
		PR       jsonScalarString `json:"pr"`
		URL      jsonScalarString `json:"url"`
		Title    jsonScalarString `json:"title"`
		Branch   jsonScalarString `json:"branch"`
	}
	if !unmarshalJSONObject(raw, &in) {
		return ""
	}
	candidates := [12]struct {
		key string
		val string
	}{
		{"query", string(in.Query)},
		{"q", string(in.Q)},
		{"path", string(in.Path)},
		{"file_path", string(in.FilePath)},
		{"repo", string(in.Repo)},
		{"name", string(in.Name)},
		{"id", string(in.ID)},
		{"issue", string(in.Issue)},
		{"pr", string(in.PR)},
		{"url", string(in.URL)},
		{"title", string(in.Title)},
		{"branch", string(in.Branch)},
	}
	for _, c := range candidates {
		val := strings.TrimSpace(c.val)
		if val == "" || strings.ContainsAny(val, "\r\n") {
			continue
		}
		switch c.key {
		case "path", "file_path":
			val = pathBase(val)
		case "url":
			val = shortURL(val)
		}
		if utf8.RuneCountInString(val) <= 32 {
			return val
		}
	}
	return ""
}

func taskStatusLabel(status string) string {
	switch status {
	case "pending":
		return "待开始"
	case "in_progress":
		return "进行中"
	case "completed":
		return "已完成"
	case "deleted":
		return "已删除"
	default:
		return ""
	}
}

func singleLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if idx := strings.IndexAny(s, "\r\n"); idx >= 0 {
		s = s[:idx]
	}
	return strings.TrimSpace(s)
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 || s == "" {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return strings.TrimSpace(string(runes[:maxRunes-1])) + "…"
}

func quoteSnippet(s string, maxRunes int) string {
	s = singleLine(s)
	if s == "" {
		return ""
	}
	if len(s) >= 2 && ((s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'')) {
		inner := truncateRunes(s[1:len(s)-1], maxRunes)
		return `"` + inner + `"`
	}
	return `"` + truncateRunes(s, maxRunes) + `"`
}

func cleanSlashPath(p string) string {
	p = strings.ReplaceAll(strings.TrimSpace(p), `\`, "/")
	p = strings.TrimRight(p, "/")
	if p == "" {
		return ""
	}
	return path.Clean(p)
}

func pathBase(p string) string {
	clean := cleanSlashPath(p)
	if clean == "" {
		return ""
	}
	base := path.Base(clean)
	if base == "." || base == "/" {
		return clean
	}
	return base
}

func shortDir(dir string) string {
	clean := cleanSlashPath(dir)
	if clean == "" || clean == "." || clean == "/" {
		return ""
	}
	clean = strings.TrimPrefix(clean, "./")
	parts := strings.Split(strings.TrimPrefix(clean, "/"), "/")
	if len(parts) <= 2 {
		return strings.Join(parts, "/")
	}
	return strings.Join(parts[len(parts)-2:], "/")
}

func disambiguatePathSuffixes(all map[string]struct{}) map[string]string {
	type parsedPath struct {
		raw     string
		trimmed string
		starts  []int
	}
	parsed := make([]parsedPath, 0, len(all))
	counts := make(map[string]int, len(all)*2)
	for raw := range all {
		trimmed := strings.TrimPrefix(raw, "/")
		starts := make([]int, 1, 8)
		starts[0] = 0
		for i := 0; i < len(trimmed); i++ {
			if trimmed[i] == '/' {
				starts = append(starts, i+1)
			}
		}
		parsed = append(parsed, parsedPath{raw: raw, trimmed: trimmed, starts: starts})
		for depth := 2; depth <= len(starts); depth++ {
			counts[trimmed[starts[len(starts)-depth]:]]++
		}
	}
	resolved := make(map[string]string, len(parsed))
	for _, p := range parsed {
		chosen := p.raw
		for depth := 2; depth <= len(p.starts); depth++ {
			candidate := p.trimmed[p.starts[len(p.starts)-depth]:]
			if counts[candidate] == 1 {
				chosen = candidate
				break
			}
		}
		resolved[p.raw] = chosen
	}
	return resolved
}

func shortURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		trimmed := strings.TrimPrefix(strings.TrimPrefix(raw, "https://"), "http://")
		return truncateRunes(strings.TrimRight(trimmed, "/"), 44)
	}
	host := strings.TrimPrefix(u.Host, "www.")
	p := strings.TrimRight(u.Path, "/")
	if p == "" {
		return host
	}
	return truncateRunes(host+p, 44)
}

func looksLikePath(s string) bool {
	return strings.ContainsAny(s, `/\`) || strings.Contains(s, ".")
}

func isASCIIIdentifier(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r > unicode.MaxASCII {
			return false
		}
		if !(unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-' || r == '.' || r == ':') {
			return false
		}
	}
	return true
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
