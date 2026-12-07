package claudecode

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"shioji/internal/domain"
	"shioji/internal/harness/localmcp"
	"shioji/internal/harness"
)

const mcpFile = ".mcp.json"
const goalService = "shioji_goal"

type mcpDocument struct {
	fields, servers map[string]json.RawMessage
	revision        string
}

type nativeMCP struct {
	Type, Command, URL string
	Args               []string
	Env, Headers       map[string]string
	Disabled           bool
}

type mcpObservation struct {
	Name, Status string
	Tools        []domain.ToolServiceDefinition
}

func (m mcpObservation) state() domain.ToolServiceState {
	switch m.Status {
	case "connected":
		return domain.ToolServiceReady
	case "needs-auth":
		return domain.ToolServiceAuthorizationRequired
	case "failed":
		return domain.ToolServiceFailed
	case "pending", "connecting":
		return domain.ToolServiceConnecting
	case "disabled":
		return domain.ToolServiceDisabled
	default:
		return domain.ToolServiceUnknown
	}
}

func readMCP(path string) (mcpDocument, error) {
	doc := mcpDocument{fields: map[string]json.RawMessage{}, servers: map[string]json.RawMessage{}}
	info, err := os.Lstat(path)
	var raw []byte
	if err == nil {
		if !info.Mode().IsRegular() || info.Size() > 1<<20 {
			return doc, errors.New("Claude Code MCP 配置文件不可读")
		}
		raw, err = os.ReadFile(path)
		if err != nil {
			return doc, err
		}
		if json.Unmarshal(raw, &doc.fields) != nil || doc.fields == nil {
			return doc, errors.New("Claude Code MCP 配置无效")
		}
		if servers := doc.fields["mcpServers"]; servers != nil && json.Unmarshal(servers, &doc.servers) != nil {
			return doc, errors.New("Claude Code MCP 服务列表无效")
		}
		if doc.servers == nil {
			doc.servers = map[string]json.RawMessage{}
		}
	} else if !os.IsNotExist(err) {
		return doc, err
	}
	hash := sha256.Sum256(append([]byte(path+"\x00"), raw...))
	doc.revision = hex.EncodeToString(hash[:])
	return doc, nil
}

func (r *runtime) editableMCPPath() string {
	if filepath.IsAbs(r.home) {
		local := filepath.Join(r.home, mcpFile)
		if _, err := os.Lstat(local); err == nil {
			return local
		}
	}
	if filepath.IsAbs(r.sharedMCPDir) {
		return filepath.Join(r.sharedMCPDir, mcpFile)
	}
	if filepath.IsAbs(r.home) {
		return filepath.Join(r.home, mcpFile)
	}
	return ""
}

func (r *runtime) mcpConfiguration() (mcpDocument, error) {
	path := r.editableMCPPath()
	if path == "" {
		return mcpDocument{}, errors.New("Claude Code API Profile 不可用")
	}
	return readMCP(path)
}

func projectMCP(id string, raw json.RawMessage) (domain.ToolService, nativeMCP) {
	state := domain.ToolService{ID: id, Name: id, State: domain.ToolServiceNotLoaded}
	var source nativeMCP
	if json.Unmarshal(raw, &source) != nil {
		state.ReadOnlyReason = "无法读取此服务配置"
		return state, source
	}
	if source.Disabled {
		state.State = domain.ToolServiceDisabled
	}
	cfg := &domain.ToolServiceConfiguration{Name: id, Enabled: !source.Disabled}
	switch source.Type {
	case "", "stdio":
		if source.Command != "" {
			cfg.Transport, cfg.Command, cfg.Arguments = "command", source.Command, source.Args
			cfg.Environment = harness.RetainedToolValues(source.Env)
		}
	case "http":
		if u, err := url.Parse(source.URL); err == nil && domain.ValidAuthorizationURL(source.URL) && u.RawQuery == "" && u.Fragment == "" {
			cfg.Transport, cfg.URL = "http", source.URL
			cfg.Headers = harness.RetainedToolValues(source.Headers)
			state.Origin = u.Scheme + "://" + u.Host
		}
	}
	if cfg.Transport == "" {
		state.ReadOnlyReason = "此连接类型或私有地址由 Claude Code 原生配置管理"
		return state, source
	}
	state.Editable, state.Configuration, state.Transport = true, cfg, cfg.Transport
	return state, source
}

func (r *runtime) ToolServices(ctx context.Context) (domain.ToolServiceCatalog, error) {
	if err := ctx.Err(); err != nil {
		return domain.ToolServiceCatalog{}, err
	}
	doc, err := r.mcpConfiguration()
	if err != nil {
		return domain.ToolServiceCatalog{}, err
	}
	out := domain.ToolServiceCatalog{Revision: doc.revision, CanAdd: true, BasicEditing: true, Services: []domain.ToolService{}}
	for _, id := range slices.Sorted(maps.Keys(doc.servers)) {
		service, _ := projectMCP(id, doc.servers[id])
		out.Services = append(out.Services, service)
	}
	return out, nil
}

func (*runtime) RefreshToolServices(context.Context) error {
	return harness.Unsupported("tool-service-live-refresh")
}

func (*runtime) BeginToolServiceAuthorization(context.Context, string) (harness.ToolServiceAuthorization, domain.SignInChallenge, error) {
	return nil, domain.SignInChallenge{}, harness.Unsupported("tool-service-authorization")
}

func (r *runtime) InspectToolServices(ctx context.Context, launch domain.LaunchContext, source string) (domain.ToolServiceInspection, error) {
	out := domain.ToolServiceInspection{Directory: launch.CWD}
	var observed map[string]mcpObservation
	var observedRevision string
	if source != "" {
		r.mu.Lock()
		matches := r.session.ThreadID == source && r.session.Context.CWD == launch.CWD
		observed = maps.Clone(r.mcp)
		observedRevision = r.mcpRevision
		r.mu.Unlock()
		if !matches {
			return out, errors.New("Claude Code 会话上下文已改变")
		}
	}
	type mcpLayer struct {
		path     string
		doc      mcpDocument
		scope    domain.ToolServiceScope
		editable bool
		readOnly string
		ignored  string
	}
	var layers []mcpLayer
	seenPaths := map[string]bool{}
	addFileLayer := func(path string, scope domain.ToolServiceScope, editable bool, readOnly, ignored string) error {
		if !filepath.IsAbs(path) {
			return nil
		}
		clean := filepath.Clean(path)
		if seenPaths[clean] {
			return nil
		}
		seenPaths[clean] = true
		if err := ctx.Err(); err != nil {
			return err
		}
		doc, err := readMCP(clean)
		if err != nil {
			return err
		}
		layers = append(layers, mcpLayer{
			path: clean, doc: doc, scope: scope, editable: editable,
			readOnly: readOnly, ignored: ignored,
		})
		return nil
	}

	editablePath := r.editableMCPPath()
	if editablePath != "" {
		if err := addFileLayer(editablePath, domain.ToolServiceUser, true, "", ""); err != nil {
			return out, err
		}
	}
	if filepath.IsAbs(r.sharedMCPDir) {
		sharedPath := filepath.Join(r.sharedMCPDir, mcpFile)
		if err := addFileLayer(sharedPath, domain.ToolServiceUser, false, "共享全局配置，请在全局配置中编辑", ""); err != nil {
			return out, err
		}
	}
	if filepath.IsAbs(r.userHome) {
		if doc := readUserClaudeJSONMCP(r.userHome); len(doc.servers) > 0 {
			layers = append(layers, mcpLayer{
				path:     filepath.Join(r.userHome, ".claude.json"),
				doc:      doc,
				scope:    domain.ToolServiceUser,
				editable: false,
				readOnly: "由 ~/.claude.json 原生配置管理",
			})
		}
	}
	for _, dir := range append([]string{launch.CWD}, launch.AdditionalDirectories...) {
		if !filepath.IsAbs(dir) {
			continue
		}
		if err := addFileLayer(filepath.Join(dir, mcpFile), domain.ToolServiceProject, false, "", "独立 API Profile 不加载项目 MCP 配置"); err != nil {
			return out, err
		}
	}

	if source != "" {
		_, activeRevision, err := r.executionMCP()
		if err == nil {
			out.RuntimeKnown = observed != nil && observedRevision == activeRevision
			if !out.RuntimeKnown && observed != nil {
				out.Warnings = append(out.Warnings, "会话尚未加载当前 MCP 配置")
			}
		}
	}

	claimedUser := map[string]bool{}
	for _, layer := range layers {
		for _, id := range slices.Sorted(maps.Keys(layer.doc.servers)) {
			service, raw := projectMCP(id, layer.doc.servers[id])
			primary := false
			if layer.scope == domain.ToolServiceUser && !claimedUser[id] {
				claimedUser[id] = true
				primary = !raw.Disabled
			}
			entry := domain.InspectedToolService{
				ToolService: service, EntryID: layer.doc.revision + ":" + id, ConfigurationPath: layer.path,
				Scope: layer.scope, EnabledConfigured: !raw.Disabled, PrimarySource: primary,
				ArgumentCount: len(raw.Args),
			}
			if !layer.editable {
				entry.Editable, entry.Configuration = false, nil
				if layer.readOnly != "" && entry.ReadOnlyReason == "" {
					entry.ReadOnlyReason = layer.readOnly
				}
				if layer.ignored != "" {
					entry.IgnoredReason = layer.ignored
				}
			}
			if layer.scope == domain.ToolServiceUser && primary {
				if obs, ok := observed[id]; out.RuntimeKnown && ok {
					entry.State = obs.state()
					entry.Tools = len(obs.Tools)
					for _, def := range obs.Tools {
						entry.Definitions = append(entry.Definitions, domain.ToolServiceDefinition{
							Name: r.redact(def.Name), Description: r.redact(def.Description),
						})
					}
				}
			}
			out.Entries = append(out.Entries, entry)
		}
	}
	return out, nil
}

func (r *runtime) ChangeToolService(ctx context.Context, change domain.ToolServiceChange) (domain.ToolServiceChangeResult, error) {
	var out domain.ToolServiceChangeResult
	doc, err := r.mcpConfiguration()
	if err != nil {
		return out, err
	}
	if change.Revision == "" || change.Revision != doc.revision {
		return out, errors.New("Claude Code MCP 配置已变化，请刷新后重试")
	}
	id := change.ServiceID
	entry := map[string]json.RawMessage{}
	var old nativeMCP
	if id != "" {
		service, native := projectMCP(id, doc.servers[id])
		if !service.Editable || json.Unmarshal(doc.servers[id], &entry) != nil {
			return out, errors.New("此 Claude Code 服务不可编辑")
		}
		old = native
	}
	switch change.Action {
	case "save":
		if change.Configuration == nil {
			return out, errors.New("缺少 Claude Code MCP 配置")
		}
		cfg := *change.Configuration
		if cfg.Name == goalService || cfg.Name == localmcp.HistoryServiceName || cfg.Name == localmcp.OrchestrationServiceName {
			return out, errors.New("此 MCP 名称由 Shioji 的内置工具使用")
		}
		if cfg.Name != id && doc.servers[cfg.Name] != nil {
			return out, errors.New("存在同名 Claude Code MCP 服务")
		}
		if err := editMCP(entry, cfg, old); err != nil {
			return out, err
		}
		delete(doc.servers, id)
		id = cfg.Name
	case "delete":
		if id == "" {
			return out, errors.New("缺少 Claude Code MCP 服务标识")
		}
		delete(doc.servers, id)
		entry = nil
	case "setEnabled":
		if id == "" {
			return out, errors.New("缺少 Claude Code MCP 服务标识")
		}
		entry["disabled"], _ = json.Marshal(!change.Enabled)
	default:
		return out, errors.New("不支持的 Claude Code MCP 配置操作")
	}
	if entry != nil {
		doc.servers[id], _ = json.Marshal(entry)
	}
	doc.fields["mcpServers"], _ = json.Marshal(doc.servers)
	body, _ := json.MarshalIndent(doc.fields, "", "  ")
	if err := ctx.Err(); err != nil {
		return out, err
	}
	targetPath := r.editableMCPPath()
	if targetPath == "" {
		return out, errors.New("Claude Code API Profile 不可用")
	}
	if err := os.MkdirAll(filepath.Dir(targetPath), 0700); err != nil {
		return out, err
	}
	if err := savePrivate(targetPath, body); err != nil {
		return out, err
	}
	return domain.ToolServiceChangeResult{ServiceID: id, Saved: true}, nil
}

func editMCP(entry map[string]json.RawMessage, cfg domain.ToolServiceConfiguration, old nativeMCP) error {
	if err := harness.ValidateToolConfiguration(cfg); err != nil {
		return err
	}
	if cfg.Directory != "" || cfg.TokenEnvironment != "" || len(cfg.InheritedEnvironment) != 0 || cfg.StartupSeconds != 0 && cfg.StartupSeconds != 10 {
		return errors.New("Claude Code SDK 不支持所选 MCP 高级设置")
	}
	set := func(k string, v any) { entry[k], _ = json.Marshal(v) }
	set("disabled", !cfg.Enabled)
	if cfg.Transport == "command" {
		changed := cfg.Command != old.Command || !slices.Equal(cfg.Arguments, old.Args)
		if changed && slices.ContainsFunc(cfg.Environment, func(v domain.ToolServiceValue) bool { return v.Retained }) {
			return errors.New("更改服务命令或参数时须重新填写私密环境变量")
		}
		env, err := harness.MergeToolValues(cfg.Environment, old.Env, false)
		if err != nil {
			return err
		}
		set("type", "stdio")
		set("command", cfg.Command)
		set("args", append([]string{}, cfg.Arguments...))
		set("env", env)
		delete(entry, "url")
		delete(entry, "headers")
		delete(entry, "oauth")
		return nil
	}
	prev, _ := url.Parse(old.URL)
	next, _ := url.Parse(cfg.URL)
	sameOrigin := prev != nil && next != nil && prev.Scheme == next.Scheme && strings.EqualFold(prev.Host, next.Host)
	if !sameOrigin && (entry["oauth"] != nil || slices.ContainsFunc(cfg.Headers, func(h domain.ToolServiceValue) bool { return h.Retained })) {
		return errors.New("更改服务来源时须重新填写私密请求头或原生授权")
	}
	headers, err := harness.MergeToolValues(cfg.Headers, old.Headers, true)
	if err != nil {
		return err
	}
	set("type", "http")
	set("url", cfg.URL)
	set("headers", headers)
	for _, k := range []string{"command", "args", "env"} {
		delete(entry, k)
	}
	return nil
}

func (r *runtime) executionMCP() (map[string]json.RawMessage, string, error) {
	if r.title || (r.home == "" && r.sharedMCPDir == "" && r.userHome == "") {
		return nil, "", nil
	}
	merged := make(map[string]json.RawMessage)
	var revisions []string

	// Lowest precedence: read-only top-level mcpServers from ~/.claude.json.
	if filepath.IsAbs(r.userHome) {
		doc := readUserClaudeJSONMCP(r.userHome)
		if doc.revision != "" {
			revisions = append(revisions, doc.revision)
		}
		for id, raw := range doc.servers {
			merged[id] = raw
		}
	}

	// Shared Shioji Claude MCP configuration (<worker>/claude-system/.mcp.json).
	if filepath.IsAbs(r.sharedMCPDir) && filepath.Clean(r.sharedMCPDir) != filepath.Clean(r.home) {
		doc, err := readMCP(filepath.Join(r.sharedMCPDir, mcpFile))
		if err != nil {
			return nil, "", err
		}
		revisions = append(revisions, doc.revision)
		for id, raw := range doc.servers {
			merged[id] = raw
		}
	}

	// Highest precedence: profile-local .mcp.json (or system stateDir .mcp.json).
	if filepath.IsAbs(r.home) {
		doc, err := readMCP(filepath.Join(r.home, mcpFile))
		if err != nil {
			return nil, "", err
		}
		revisions = append(revisions, doc.revision)
		for id, raw := range doc.servers {
			merged[id] = raw
		}
	}

	enabled := make(map[string]json.RawMessage)
	for id, raw := range merged {
		if id == goalService || id == localmcp.HistoryServiceName || id == localmcp.OrchestrationServiceName {
			continue
		}
		var native nativeMCP
		if json.Unmarshal(raw, &native) != nil || native.Disabled {
			continue
		}
		var entry map[string]json.RawMessage
		if json.Unmarshal(raw, &entry) != nil || entry == nil {
			continue
		}
		delete(entry, "disabled")
		if native.Type == "" || native.Type == "stdio" {
			if native.Env == nil {
				native.Env = map[string]string{}
			}
			native.Env["ANTHROPIC_API_KEY"], native.Env["ANTHROPIC_AUTH_TOKEN"], native.Env["ANTHROPIC_BASE_URL"] = "", "", ""
			entry["env"], _ = json.Marshal(native.Env)
		}
		enabled[id], _ = json.Marshal(entry)
	}
	return enabled, digestText(revisions...), nil
}

var _ harness.ToolServiceInspector = (*runtime)(nil)
var _ harness.ToolServiceRuntime = (*runtime)(nil)
var _ harness.ToolServiceEditor = (*runtime)(nil)
