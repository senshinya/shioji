// Package claudecode runs an isolated Claude Code API profile on the owning device.
package claudecode

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"shioji/internal/domain"
	"shioji/internal/harness"
	"shioji/internal/harness/managedagent"
	"shioji/internal/harness/modelapi"
	"shioji/internal/systemexec"
)

type Adapter struct {
	State, Executable string
	subscription      bool
	id, name, home    string
}

// NewAccountAdapter creates the built-in Claude Code subscription adapter.
func NewAccountAdapter(state string) Adapter {
	return Adapter{State: state, subscription: true}
}

// NewAPIAdapter creates the custom Anthropic API profile provider adapter.
func NewAPIAdapter(state string) Adapter {
	return Adapter{State: state, subscription: false}
}

func (a Adapter) harnessID() string {
	if a.id != "" {
		return a.id
	}
	if a.subscription {
		return domain.AgentClaude
	}
	return domain.AgentAnthropic
}

// stateDir returns where Shioji stores private metadata (capabilities cache,
// history fork records, MCP/skill/hook selections, attachments). For system
// default Claude Code, this lives under worker state rather than ~/.claude.
func (a Adapter) stateDir() string {
	if a.home != "" {
		return a.home
	}
	if a.subscription && a.State != "" {
		return filepath.Join(a.State, "claude-system")
	}
	return ""
}

// claudeConfigDir returns the literal CLAUDE_CONFIG_DIR passed to Claude CLI/SDK.
// Empty for system default Claude Code so the CLI uses native ~/.claude.
func (a Adapter) claudeConfigDir() string {
	if a.home != "" {
		return a.home
	}
	return ""
}

func (a Adapter) Descriptor() domain.HarnessDescriptor {
	if a.id != "" {
		return domain.HarnessDescriptor{ID: a.id, Name: a.name, Icon: "claude"}
	}
	if a.subscription {
		return domain.HarnessDescriptor{ID: domain.AgentClaude, Name: "Claude Code", Icon: "claude"}
	}
	return domain.HarnessDescriptor{ID: domain.AgentAnthropic, Name: "Anthropic API", Icon: "claude", ProfileOnly: true}
}
func (a Adapter) ProfileModes() []domain.AgentProfileMode {
	if a.id != "" {
		return nil
	}
	if a.subscription {
		return []domain.AgentProfileMode{domain.AgentProfileAccount}
	}
	return []domain.AgentProfileMode{domain.AgentProfileAPI}
}
func (a Adapter) WithAgentProfile(id, name, home string, mode domain.AgentProfileMode) (harness.Adapter, error) {
	if !slices.Contains(a.ProfileModes(), mode) {
		return nil, harness.Unsupported("agent-profile")
	}
	a.id, a.name, a.home = id, name, home
	return a, nil
}
func (a Adapter) WithExecutable(path string) (harness.Adapter, error) {
	if a.id != "" {
		if path != "" {
			return nil, harness.Unsupported("profile-executable")
		}
		return a, nil
	}
	a.Executable = path
	return a, nil
}
func (a Adapter) Installation() domain.RuntimeInstallation {
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	binary, env, err := a.executable(ctx)
	if a.subscription {
		inst := domain.RuntimeInstallation{
			AutoInstall:   true,
			NoReSignIn:    a.id == "",
			SignInMethods: []domain.SignInMethod{domain.SignInBrowser},
			Executable:    binary,
			Override:      a.Executable,
			Configurable:  a.id == "",
			Documentation: "https://code.claude.com/docs/en/setup",
		}
		if binary != "" && a.id != "" {
			if status, known, probeErr := probeCLIAuthStatus(ctx, binary, buildSubscriptionEnv(env, a.claudeConfigDir(), false)); probeErr == nil && known {
				if _, auth := resolveSubscriptionAccount(&status, nil); auth {
					inst.SignInMethods = nil
					inst.Guide = "此 Profile 已绑定账号。使用其他账号时请新建 Profile。"
				}
			}
		}
		if err != nil || managedagent.ClaudeNode.Find(a.State) == "" || managedagent.ClaudeSDK.Find(a.State) == "" {
			inst.Issue = domain.RuntimeMissing
			if binary != "" {
				if status, known, probeErr := probeCLIAuthStatus(ctx, binary, buildSubscriptionEnv(env, a.claudeConfigDir(), false)); probeErr == nil && known {
					if _, auth := resolveSubscriptionAccount(&status, nil); auth {
						inst.CanRepair = true
					}
				}
			}
		}
		return inst
	}
	i := domain.RuntimeInstallation{APISetup: true, Executable: binary, Documentation: "https://code.claude.com/docs/en/setup"}
	if err != nil || managedagent.ClaudeNode.Find(a.State) == "" || managedagent.ClaudeSDK.Find(a.State) == "" {
		i.Issue = domain.RuntimeMissing
		if err != nil && a.Executable != "" {
			i.Issue = domain.RuntimeIncompatible
			return i
		}
		if a.id != "" {
			_, configErr := a.config()
			i.CanRepair = configErr == nil
		}
	}
	return i
}

func (a Adapter) executable(ctx context.Context) (string, []string, error) {
	env, _ := systemexec.Environment(ctx, nil)
	for _, path := range a.localExecutables(env) {
		if compatible(ctx, path, env) {
			return path, env, nil
		}
	}
	if a.Executable != "" {
		return "", nil, &harness.SetupError{Issue: domain.RuntimeIncompatible, Message: "指定的 Claude Code 可执行文件不可用或不兼容"}
	}
	if path := managedagent.Claude.Find(a.State); path != "" {
		return path, env, nil
	}
	return "", nil, &harness.SetupError{Issue: domain.RuntimeMissing, Message: "需要安装兼容的 Claude Code 运行环境"}
}

func (a Adapter) localExecutables(env []string) []string {
	name := a.Executable
	if name == "" {
		name = "claude"
	}
	candidates := []string{name}
	if a.Executable == "" {
		if home, err := os.UserHomeDir(); err == nil {
			candidates = append(candidates, filepath.Join(home, ".local/bin/claude"))
		}
		candidates = append(candidates, "/opt/homebrew/bin/claude")
	}
	var paths []string
	for _, candidate := range candidates {
		if path, err := systemexec.LookPath(candidate, env); err == nil && !slices.Contains(paths, path) {
			paths = append(paths, path)
		}
	}
	return paths
}

func (a Adapter) CatalogVersion() (string, error) {
	dir := a.stateDir()
	if dir == "" {
		return "", nil
	}
	policy, err := profileVersion(dir)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	env, _ := systemexec.Environment(ctx, nil)
	return a.runtimeVersion(policy, env), nil
}

func (a Adapter) runtimeVersion(policy string, env []string) string {
	inputs := []string{policy}
	paths := append(a.localExecutables(env), managedagent.Claude.Find(a.State),
		managedagent.ClaudeNode.Find(a.State), managedagent.ClaudeSDK.Find(a.State))
	for _, path := range paths {
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() {
			inputs = append(inputs, path)
			continue
		}
		var identity uint64
		if stat, ok := info.Sys().(*syscall.Stat_t); ok {
			identity = stat.Ino
		}
		inputs = append(inputs, fmt.Sprintf("%s:%d:%d:%d", path, info.Size(), info.ModTime().UnixNano(), identity))
	}
	return digestText(inputs...)
}

func (a Adapter) ensureToolchain(ctx context.Context, progress func(domain.RuntimeSetupProgress)) error {
	_, _, missing := a.executable(ctx)
	if missing != nil && a.Executable != "" {
		return missing
	}
	err := managedagent.EnsureClaudeToolchain(ctx, a.State, missing != nil, func(done, total int64) {
		if progress != nil {
			progress(domain.RuntimeSetupProgress{Phase: "downloading", Downloaded: done, Total: total})
		}
	})
	if err != nil {
		return setupError(err.Error())
	}
	return nil
}

func compatible(ctx context.Context, binary string, env []string) bool {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "--help")
	cmd.Env = env
	out, err := cmd.Output()
	return err == nil && strings.Contains(string(out), "--restricted") && strings.Contains(string(out), "--permission-prompts") && strings.Contains(string(out), "--replay-user-messages")
}

func (a Adapter) APIModels(ctx context.Context, in domain.APIConfiguration) ([]domain.Model, error) {
	return modelapi.Models(ctx, domain.AgentAnthropic, in)
}

type configuration struct {
	Endpoint string `json:"baseUrl"`
	Model    string `json:"model"`
	Key      string `json:"apiKey"`
}

func (a Adapter) config() (configuration, error) {
	var out configuration
	p := filepath.Join(a.home, "settings-api.json")
	stat, err := os.Lstat(p)
	if err != nil || !stat.Mode().IsRegular() || stat.Mode().Perm()&0077 != 0 || stat.Size() > 32<<10 {
		return out, setupError("请连接此 Profile 的 Anthropic API")
	}
	raw, err := os.ReadFile(p)
	if err != nil || json.Unmarshal(raw, &out) != nil || out.Model == "" || out.Key == "" {
		return out, setupError("无法读取此 Profile 的 API 配置")
	}
	if _, err := modelapi.Normalize(out.input()); err != nil {
		return out, setupError("此 Profile 的 API 配置无效")
	}
	return out, nil
}
func (c configuration) input() domain.APIConfiguration {
	return domain.APIConfiguration{Endpoint: c.Endpoint, Model: c.Model, Credential: c.Key}
}
func setupError(message string) error {
	return &harness.SetupError{Issue: domain.RuntimeSignInRequired, Message: message}
}
func (a Adapter) ConfigureAPI(ctx context.Context, in domain.APIConfiguration) (domain.Readiness, error) {
	return a.ConfigureAPIWithProgress(ctx, in, nil)
}
func (a Adapter) ConfigureAPIWithProgress(ctx context.Context, in domain.APIConfiguration, progress func(domain.RuntimeSetupProgress)) (domain.Readiness, error) {
	if a.id == "" {
		return domain.Readiness{}, harness.Unsupported("api-configuration-without-profile")
	}
	in, err := modelapi.Normalize(in)
	if err != nil {
		return domain.Readiness{}, setupError(err.Error())
	}
	if in.Credential == "" {
		return domain.Readiness{}, setupError("请输入 API Key")
	}
	in.Model, err = modelapi.ResolveDefault(ctx, domain.AgentAnthropic, in)
	if err != nil {
		return domain.Readiness{}, setupError(err.Error())
	}
	if in.InstallRuntime {
		if err := a.ensureToolchain(ctx, progress); err != nil {
			return domain.Readiness{}, err
		}
	}
	bin, env, err := a.executable(ctx)
	if err != nil {
		return domain.Readiness{}, err
	}
	node, sdk := managedagent.ClaudeNode.Find(a.State), managedagent.ClaudeSDK.Find(a.State)
	if node == "" || sdk == "" {
		return domain.Readiness{}, missingSDK()
	}
	if progress != nil {
		progress(domain.RuntimeSetupProgress{Phase: "verifying"})
	}
	if err = modelapi.Verify(ctx, domain.AgentAnthropic, in); err != nil {
		return domain.Readiness{}, setupError(err.Error())
	}
	if ctx.Err() != nil {
		return domain.Readiness{}, ctx.Err()
	}
	config := configuration{Endpoint: in.Endpoint, Model: in.Model, Key: in.Credential}
	raw, err := json.Marshal(config)
	if err != nil || savePrivate(filepath.Join(a.home, "settings-api.json"), raw) != nil {
		return domain.Readiness{}, setupError("无法保存设备上的 API 配置")
	}
	// A new credential may expose a different catalog at the same endpoint.
	_ = os.Remove(filepath.Join(a.home, capabilitiesCacheFile))
	version, _ := profileVersion(a.home)
	apiCaps, sdkCaps := a.resolveCapabilities(ctx, config, node, sdk, bin, a.runtimeVersion(version, env), true, true)
	return applyCapabilities(a.readiness(config), config, apiCaps, sdkCaps), nil
}

func missingSDK() error {
	return &harness.SetupError{Issue: domain.RuntimeMissing, Message: "需要在所属设备上安装 Claude Agent SDK"}
}

func (a Adapter) RepairAPIRuntime(ctx context.Context, progress func(domain.RuntimeSetupProgress)) (domain.Readiness, error) {
	if a.subscription {
		if err := a.ensureToolchain(ctx, progress); err != nil {
			return domain.Readiness{}, err
		}
		rt, err := a.startSubscription(ctx, harness.StartOptions{CatalogOnly: true, RefreshCatalog: true})
		if err != nil {
			return domain.Readiness{}, err
		}
		defer rt.Close(context.Background())
		return rt.Readiness(), nil
	}
	config, err := a.config()
	if err != nil {
		return domain.Readiness{}, err
	}
	if err := a.ensureToolchain(ctx, progress); err != nil {
		return domain.Readiness{}, err
	}
	bin, env, err := a.executable(ctx)
	if err != nil {
		return domain.Readiness{}, err
	}
	node, sdk := managedagent.ClaudeNode.Find(a.State), managedagent.ClaudeSDK.Find(a.State)
	version, _ := profileVersion(a.home)
	apiCaps, sdkCaps := a.resolveCapabilities(ctx, config, node, sdk, bin, a.runtimeVersion(version, env), true, false)
	return applyCapabilities(a.readiness(config), config, apiCaps, sdkCaps), nil
}

func (a Adapter) readiness(config configuration) domain.Readiness {
	permissions, choices := permissionChoices(sdkPermissionCapabilities{})
	return domain.Readiness{
		HarnessID: a.id, State: domain.RuntimeReady, Models: []domain.Model{modelapi.Model(config.input())}, Plan: true,
		Account:           &domain.RuntimeAccount{State: "configured", Mode: "api", Label: "Anthropic API", Endpoint: config.Endpoint, Model: config.Model, Credential: "configured"},
		Permissions:       permissions,
		PermissionChoices: choices,
		Capabilities: domain.HarnessCapabilities{Steer: true, Interrupt: true, Recovery: true, Resume: true, Continue: true,
			Fork: true, Restart: true, CompactionTruncatesHistory: true, CompactNeedsCheck: true, ConversationImport: true,
			ToolServices: true, ToolServiceInspection: true, Skills: true, SkillManagement: true, Goals: true, WorkerGoals: true,
			PathAttachments: true, HookManagement: true, HookInspection: true, AcceptsHandoff: true},
	}
}

func (a Adapter) subscriptionReadiness(account *domain.RuntimeAccount, sdkCaps sdkCapabilities, hasExternalHome bool) domain.Readiness {
	permissions, choices := permissionChoices(sdkCaps.Permissions)
	return domain.Readiness{
		HarnessID:         a.harnessID(),
		State:             domain.RuntimeReady,
		Models:            subscriptionModels(sdkCaps.Models),
		Plan:              true,
		Account:           account,
		Permissions:       permissions,
		PermissionChoices: choices,
		Capabilities: domain.HarnessCapabilities{
			Steer: true, Interrupt: true, Recovery: true, Resume: true, Continue: true,
			Fork: true, Restart: true, CompactionTruncatesHistory: true, CompactNeedsCheck: true, ConversationImport: hasExternalHome,
			ToolServices: true, ToolServiceInspection: true, Skills: true, SkillManagement: true, Goals: true, WorkerGoals: true,
			PathAttachments: true, HookManagement: true, HookInspection: true, AcceptsHandoff: true,
		},
	}
}

func applyCapabilities(ready domain.Readiness, config configuration, apiCaps modelapi.AnthropicCapabilities, sdkCaps sdkCapabilities) domain.Readiness {
	ready.Permissions, ready.PermissionChoices = permissionChoices(sdkCaps.Permissions)
	// Only the configured default was individually verified and probed for Fast.
	// The remaining models keep their own gateway declarations and SDK options.
	models := slices.Clone(apiCaps.Models)
	if !apiCaps.DefaultListed && !slices.ContainsFunc(models, func(m domain.Model) bool { return m.ID == config.Model }) {
		models = append(models, modelapi.Model(config.input()))
	}
	for i, declared := range models {
		model := mergeModelOptions(declared, sdkCaps.Models)
		model.Default = declared.ID == config.Model
		model.Fast = officialEndpoint(config.Endpoint) && model.Fast
		if model.Default {
			if apiCaps.Probed || apiCaps.Fast {
				model.Fast = apiCaps.Fast
			}
			if apiCaps.Efforts != nil {
				declared.Efforts, declared.DefaultEffort = apiCaps.Efforts, apiCaps.DefaultEffort
			}
			if domain.ValidContextWindow(apiCaps.ContextWindow) {
				model.ContextWindow = apiCaps.ContextWindow
			}
		}
		if declared.Efforts != nil {
			model.DefaultEffort = declared.DefaultEffort
			model = model.WithEfforts(claudeEffortLevels(declared.Efforts))
		}
		models[i] = model
	}
	ready.Models = models
	return ready
}

func (a Adapter) resolveCapabilities(ctx context.Context, config configuration, node, sdk, bin, runtimeVer string, probeAPI, forceRefresh bool) (modelapi.AnthropicCapabilities, sdkCapabilities) {
	cache, hasCache := loadCapabilitiesCache(a.home, config.Endpoint, config.Model)
	apiCaps, sdkCaps := cache.API, cache.SDK
	needSDK := forceRefresh || !hasCache || !sdkCaps.Probed || cache.RuntimeVersion != runtimeVer
	needAPI := probeAPI && (forceRefresh || !hasCache || !apiCaps.Probed)
	// An older cache may only contain the verified model. Read the list
	// without repeating the Fast probe on gateways without a catalog.
	needList := !needAPI && apiCaps.Models == nil && (probeAPI || !hasCache)
	if !needSDK && !needAPI && !needList {
		return apiCaps, sdkCaps
	}
	var wg sync.WaitGroup
	if needSDK {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sdkCaps = probeSDKCapabilities(ctx, node, sdk, bin, config.Model)
		}()
	}
	if needAPI {
		next := modelapi.ProbeAnthropic(ctx, config.input())
		if next.Models == nil {
			next.Models = apiCaps.Models
		}
		next.DefaultListed = apiCaps.DefaultListed
		apiCaps = next
	} else if needList {
		apiCaps.Models, _ = modelapi.Models(ctx, domain.AgentAnthropic, config.input())
	}
	apiCaps.DefaultListed = apiCaps.DefaultListed || slices.ContainsFunc(apiCaps.Models, func(m domain.Model) bool { return m.ID == config.Model })
	wg.Wait()
	if len(apiCaps.Models) > 0 || sdkCaps.Probed || apiCaps.Probed || apiCaps.Efforts != nil || apiCaps.ContextWindow > 0 {
		saveCapabilitiesCache(a.home, cachedCapabilities{
			Endpoint:       config.Endpoint,
			Model:          config.Model,
			RuntimeVersion: runtimeVer,
			API:            apiCaps,
			SDK:            sdkCaps,
		})
	}
	return apiCaps, sdkCaps
}

// Discovery waits for the SDK probes. Only a session starts an owned runtime.
func (Adapter) CatalogInProcess() bool { return true }

func (a Adapter) Start(ctx context.Context, opts harness.StartOptions) (harness.Runtime, error) {
	if a.subscription {
		return a.startSubscription(ctx, opts)
	}
	if a.id == "" {
		return nil, harness.Unsupported("execution-without-profile")
	}
	bin, env, err := a.executable(ctx)
	if err != nil {
		return nil, err
	}
	config, err := a.config()
	if err != nil {
		return nil, err
	}
	node, sdk := managedagent.ClaudeNode.Find(a.State), managedagent.ClaudeSDK.Find(a.State)
	if node == "" || sdk == "" {
		return nil, missingSDK()
	}
	version, err := profileVersion(a.home)
	if err != nil {
		return nil, err
	}
	userHome, _ := os.UserHomeDir()
	externalHome := ""
	if userHome != "" {
		externalHome = filepath.Join(userHome, ".claude")
	}
	if a.home != "" && externalHome != "" {
		syncProfileUserConfig(a.home, externalHome)
	}
	sharedMCPDir := ""
	if a.State != "" {
		sharedMCPDir = filepath.Join(a.State, "claude-system")
	}
	privateProfiles := a.home
	if root := filepath.Join(a.State, "agent-profiles"); filepath.IsAbs(root) && filepath.Dir(a.home) == root {
		privateProfiles = root
	}
	catalogVersion := a.runtimeVersion(version, env)
	apiCaps, sdkCaps := a.resolveCapabilities(ctx, config, node, sdk, bin, catalogVersion, opts.CatalogOnly, opts.RefreshCatalog)
	ready := applyCapabilities(a.readiness(config), config, apiCaps, sdkCaps)
	return &runtime{ready: ready, config: config, apiCaps: apiCaps, sdkCaps: sdkCaps, opts: opts, binary: bin, node: node, sdk: sdk, env: env,
		home: a.home, configDir: a.home, sharedMCPDir: sharedMCPDir, privateProfiles: privateProfiles, version: version, catalogVersion: catalogVersion,
		externalHome: externalHome, userHome: userHome, done: make(chan struct{}), approvals: map[string]approval{}}, nil
}

func (a Adapter) startSubscription(ctx context.Context, opts harness.StartOptions) (harness.Runtime, error) {
	bin, env, err := a.executable(ctx)
	if err != nil {
		return nil, err
	}
	configDir := a.claudeConfigDir()
	stateDir := a.stateDir()
	if stateDir != "" {
		if mkErr := os.MkdirAll(stateDir, 0700); mkErr != nil {
			return nil, fmt.Errorf("无法准备 Claude Code 状态目录: %w", mkErr)
		}
	}
	probeEnv := buildSubscriptionEnv(env, configDir, true)
	cliStatus, cliKnown, cliErr := probeCLIAuthStatus(ctx, bin, probeEnv)
	if cliErr != nil {
		return nil, cliErr
	}
	var cliPtr *cliAuthStatus
	if cliKnown {
		cliPtr = &cliStatus
		if account, auth := resolveSubscriptionAccount(cliPtr, nil); !auth {
			return nil, &harness.SetupError{Issue: domain.RuntimeSignInRequired, Message: "请登录 Claude Code 订阅账号"}
		} else {
			node, sdk := managedagent.ClaudeNode.Find(a.State), managedagent.ClaudeSDK.Find(a.State)
			if node == "" || sdk == "" {
				return nil, &harness.SetupError{
					Issue:   domain.RuntimeMissing,
					Account: account,
					Message: "需要在所属设备上安装 Claude Agent SDK",
				}
			}
		}
	}
	node, sdk := managedagent.ClaudeNode.Find(a.State), managedagent.ClaudeSDK.Find(a.State)
	if node == "" || sdk == "" {
		return nil, missingSDK()
	}
	version, err := profileVersion(stateDir)
	if err != nil {
		return nil, err
	}
	userHome, _ := os.UserHomeDir()
	externalHome := ""
	if userHome != "" {
		externalHome = filepath.Join(userHome, ".claude")
	}
	if configDir != "" && externalHome != "" {
		syncProfileUserConfig(configDir, externalHome)
	}
	sharedMCPDir := ""
	if a.State != "" {
		sharedMCPDir = filepath.Join(a.State, "claude-system")
	}
	privateProfiles := stateDir
	if a.home != "" {
		if root := filepath.Join(a.State, "agent-profiles"); filepath.IsAbs(root) && filepath.Dir(a.home) == root {
			privateProfiles = root
		}
	}
	catalogVersion := a.runtimeVersion(version, env)
	accountKey := ""
	if cliPtr != nil {
		accountKey = subscriptionKey(*cliPtr, configDir)
	}
	sdkCaps, modelsRead := a.resolveSubscriptionCapabilities(ctx, stateDir, accountKey, node, sdk, bin, catalogVersion, probeEnv, opts.RefreshCatalog)
	account, authenticated := resolveSubscriptionAccount(cliPtr, sdkCaps.Account)
	if !authenticated {
		return nil, &harness.SetupError{Issue: domain.RuntimeSignInRequired, Message: "请登录 Claude Code 订阅账号"}
	}
	ready := a.subscriptionReadiness(account, sdkCaps, externalHome != "")
	rt := &runtime{
		subscription: true, ready: ready, sdkCaps: sdkCaps, opts: opts, accountKey: accountKey, modelsRead: modelsRead,
		binary: bin, node: node, sdk: sdk, env: env,
		home: stateDir, configDir: configDir, sharedMCPDir: sharedMCPDir, privateProfiles: privateProfiles,
		version: version, catalogVersion: catalogVersion,
		externalHome: externalHome, userHome: userHome,
		done: make(chan struct{}), approvals: map[string]approval{},
	}
	rt.seedInitialQuota()
	return rt, nil
}

func (a Adapter) resolveSubscriptionCapabilities(ctx context.Context, stateDir, accountKey, node, sdk, bin, runtimeVer string, probeEnv []string, forceRefresh bool) (sdkCapabilities, time.Time) {
	cache, hasCache := loadAccountCapabilitiesCache(stateDir, accountKey, "subscription", "")
	fresh := hasCache && cache.SDK.Probed && cache.RuntimeVersion == runtimeVer && time.Since(cache.ProbedAt) < accountProbeTTL
	if !forceRefresh && fresh && len(cache.SDK.Models) > 0 {
		return cache.SDK, cache.ProbedAt
	}
	sdkCaps := probeAccountSDKCapabilities(ctx, node, sdk, bin, probeEnv, false)
	if sdkCaps.Probed && len(sdkCaps.Models) > 0 {
		saveCapabilitiesCache(stateDir, cachedCapabilities{
			AccountKey:     accountKey,
			Endpoint:       "subscription",
			RuntimeVersion: runtimeVer,
			SDK:            sdkCaps,
		})
		return sdkCaps, time.Now()
	}
	if hasCache && cache.SDK.Probed && cache.RuntimeVersion == runtimeVer {
		fallback := cache.SDK
		fallback.Usage = nil
		return fallback, cache.ProbedAt
	}
	return sdkCaps, time.Time{}
}

func (r *runtime) CatalogVersion() (string, error) { return r.catalogVersion, nil }

// Claude receives a per-process loopback capability. The user's API Key stays
// in the device adapter, outside Claude's tool environment and transcript.
func (c configuration) connect() (string, string, func(), error) {
	target, err := url.Parse(c.Endpoint)
	if err != nil {
		return "", "", nil, err
	}
	target.Path = strings.TrimSuffix(target.Path, "/v1")
	target.RawPath = ""
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return "", "", nil, err
	}
	token := domain.NewID() + domain.NewID()
	proxy := &httputil.ReverseProxy{Rewrite: func(req *httputil.ProxyRequest) {
		req.SetURL(target)
		req.Out.Header.Del("Authorization")
		req.Out.Header.Set("x-api-key", c.Key)
	}, ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
		http.Error(w, "Model service unavailable", http.StatusBadGateway)
	}}
	server := &http.Server{ReadHeaderTimeout: 5 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-api-key") != token && r.Header.Get("Authorization") != "Bearer "+token {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		valid := r.Method == http.MethodPost && (r.URL.Path == "/v1/messages" || r.URL.Path == "/v1/messages/count_tokens") ||
			r.Method == http.MethodGet && r.URL.Path == "/v1/models"
		if !valid {
			http.NotFound(w, r)
			return
		}
		proxy.ServeHTTP(w, r)
	})}
	go server.Serve(ln)
	return "http://" + ln.Addr().String(), token, func() { _ = server.Close() }, nil
}
