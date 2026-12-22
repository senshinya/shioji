package codex

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"

	"shioji/internal/domain"
	"shioji/internal/harness/codex/wire"
	"shioji/internal/harness/localmcp"
)

func (r *Runtime) executionEnvironmentID() string { return "shioji-" + r.scope.Session }
func (r *Runtime) executionEnvironment(s domain.Session) []wire.ExecutionEnvironment {
	if r.executor == nil {
		return nil
	}
	return []wire.ExecutionEnvironment{{EnvironmentID: r.executionEnvironmentID(), CWD: s.Context.CWD, RuntimeWorkspaceRoots: append([]string{s.Context.CWD}, s.Context.AdditionalDirectories...)}}
}
func (r *Runtime) mountPlugins(servers map[string]any) {
	if srv := r.pluginServer; srv != nil {
		servers[localmcp.PluginServiceName] = map[string]any{"url": srv.URL, "http_headers": map[string]string{"Authorization": srv.AuthHeader()}}
	}
}
func (r *Runtime) historyServerConfig() map[string]any {
	if r.historyServer == nil {
		return nil
	}
	return map[string]any{
		"url":          r.historyServer.URL,
		"http_headers": map[string]string{"Authorization": r.historyServer.AuthHeader()},
	}
}
func (r *Runtime) orchServerConfig() map[string]any {
	if r.orchServer == nil {
		return nil
	}
	return map[string]any{
		"url":          r.orchServer.URL,
		"http_headers": map[string]string{"Authorization": r.orchServer.AuthHeader()},
	}
}
func (r *Runtime) executionConfig(ctx context.Context, s domain.Session) (map[string]any, int64, error) {
	ctxWindow := r.effectiveContextWindow(s.Config.Model)
	if r.executor == nil {
		var configuration map[string]any
		servers := map[string]any{}
		if hs := r.historyServerConfig(); hs != nil {
			servers[localmcp.HistoryServiceName] = hs
		}
		if osrv := r.orchServerConfig(); osrv != nil {
			servers[localmcp.OrchestrationServiceName] = osrv
		}
		r.mountPlugins(servers)
		if len(servers) > 0 {
			configuration = map[string]any{"mcp_servers": servers}
		}
		if ctxWindow > 0 {
			if configuration == nil {
				configuration = make(map[string]any)
			}
			configuration["model_context_window"] = ctxWindow
		}
		return configuration, ctxWindow, nil
	}
	if r.scope == nil || r.scope.Session != s.ID {
		return nil, 0, errors.New("execution environment belongs to another session")
	}
	var result struct{ Config map[string]json.RawMessage }
	if err := r.call(ctx, "config/read", map[string]any{"cwd": s.Context.CWD, "includeLayers": false}, &result); err != nil {
		return nil, 0, err
	}
	var servers map[string]map[string]json.RawMessage
	if raw := result.Config["mcp_servers"]; len(raw) > 0 {
		if err := json.Unmarshal(raw, &servers); err != nil {
			return nil, 0, err
		}
	}
	coverage := true
	overrides := map[string]any{}
	for name, config := range servers {
		var command string
		json.Unmarshal(config["command"], &command)
		if command == "" {
			continue
		}
		var enabled *bool
		json.Unmarshal(config["enabled"], &enabled)
		if enabled != nil && !*enabled {
			continue
		}
		var environment string
		json.Unmarshal(config["environment_id"], &environment)
		if environment != "" && environment != "local" && environment != r.executionEnvironmentID() {
			coverage = false
			continue
		}
		server := map[string]any{"environment_id": r.executionEnvironmentID()}
		var cwd string
		json.Unmarshal(config["cwd"], &cwd)
		if cwd == "" {
			server["cwd"] = s.Context.CWD
		}
		overrides[name] = server
	}
	// Arbitrary local hooks/plugins may start processes outside this executor.
	// Keep their execution available, but do not certify unobserved cleanup.
	for _, key := range []string{"hooks", "plugins"} {
		raw := strings.TrimSpace(string(result.Config[key]))
		if raw != "" && raw != "null" && raw != "{}" && raw != "[]" {
			coverage = false
		}
	}
	r.managedCoverage = coverage
	// This runtime belongs to one worker-owned session. Explicit unsubscribe
	// must complete its native SessionEnd hooks before process retirement.
	configuration := map[string]any{"thread_unload_delay_secs": 0}
	if hs := r.historyServerConfig(); hs != nil {
		overrides[localmcp.HistoryServiceName] = hs
	}
	if osrv := r.orchServerConfig(); osrv != nil {
		overrides[localmcp.OrchestrationServiceName] = osrv
	}
	r.mountPlugins(overrides)
	if len(overrides) > 0 {
		configuration["mcp_servers"] = overrides
	}
	if ctxWindow > 0 {
		configuration["model_context_window"] = ctxWindow
	}
	return configuration, ctxWindow, nil
}
func (r *Runtime) ManagedCoverage() bool { return r.executor != nil && r.managedCoverage }
func sourceExecutionPath(value string) string {
	if !strings.HasPrefix(value, "file:") {
		return value
	}
	u, err := url.Parse(value)
	if err != nil || (u.Host != "" && u.Host != "localhost") {
		return value
	}
	return u.Path
}
