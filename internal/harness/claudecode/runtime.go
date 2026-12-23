package claudecode

import (
	"bufio"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/google/uuid"

	"shioji/internal/artideckcallback"
	"shioji/internal/domain"
	"shioji/internal/harness"
	"shioji/internal/harness/localmcp"
	"shioji/internal/harness/modelapi"
)

//go:embed agent-sdk.mjs
var agentSDKBridge string

type runtime struct {
	opts                  harness.StartOptions
	subscription          bool
	catalogModels         atomic.Pointer[[]domain.Model]
	apiCaps               modelapi.AnthropicCapabilities
	accountKey            string
	modelsRead            time.Time
	ready                 domain.Readiness
	config                configuration
	sdkCaps               sdkCapabilities
	binary, home          string
	configDir             string
	sharedMCPDir          string
	externalHome          string
	userHome              string
	privateProfiles       string
	version               string
	catalogVersion        string
	node, sdk             string
	env                   []string
	title                 bool
	titleModels           apiTitleModels
	mu                    sync.Mutex
	writeMu               sync.Mutex
	process               *exec.Cmd
	input                 io.WriteCloser
	stopProxy             func()
	done                  chan struct{}
	stopOnce              sync.Once
	session               domain.Session
	launchedPermission    string
	launchedContextWindow int64
	turn                  *activeTurn
	lastResult            completedResult
	canCompact            atomic.Bool
	approvals             map[string]approval
	closing               bool
	flushErr              error
	mcp                   map[string]mcpObservation
	mcpRevision           string
	goalServer            *goalServer
	historyServer         *localmcp.HistoryServer
	orchServer            *localmcp.OrchestrationServer
	interactiveGuide      atomic.Bool
	callback              *artideckcallback.Bridge
	work                  map[string]domain.WorkActivity
	workRunIDs            map[string]string
	foregroundWork        map[string]foregroundWorkInfo
	workCalls             map[string]string
	workPlan              map[string]bool
	workPermission        map[string]string
	workTools             map[string]map[string]domain.Item
	workOutputs           map[string]*backgroundOutput
	pollingWorkOutput     bool
	workOutputFailed      bool
	workReplies           map[string]chan bool
	settledWork           map[string]settledWorkInfo
	settledWorkOrder      []string
	pendingWork           []pendingWorkNotification
	lateToolTurns         []lateToolTurn
	taskList              taskListState
	lastQuota             *domain.QuotaSnapshot
	overageIncludedName   string
	usageReplies          map[string]chan json.RawMessage
}

var _ harness.LivePermissionRuntime = (*runtime)(nil)
var _ harness.ConfigReloadRuntime = (*runtime)(nil)

type activeTurn struct {
	noSuggestions    bool
	turn             domain.Turn
	uuid             string
	operation        string
	workContinuation bool
	plan             bool
	permission       string
	stopping         bool
	interrupted      bool
	receipt          chan error
	messageID        string
	assistantNext    map[string]int
	items            map[string]domain.Item
	itemBuilders     map[string]*strings.Builder
	pendingDeltaID   string
	deltaTimer       *time.Timer
	tools            map[string]string
	detachedTools    map[string]bool
	backgroundPaths  map[string]backgroundOutputReceipt
	denials          map[string]string
	errorCode        string
	limit            *domain.UsageLimit
	compacted        bool
	pendingSteer     map[string]steerInput
	acceptedSteer    map[string]string
	heldResult       *frame
	segmentUsage     *inputUsage
	goal             *domain.GoalProgress
	goalKey          string
	planEmitted      map[string]bool
	model            string
}

type completedResult struct {
	canSuggest       bool
	nativeID, turnID string
}

type inputUsage struct {
	Input      int64 `json:"input_tokens"`
	Output     int64 `json:"output_tokens"`
	CacheRead  int64 `json:"cache_read_input_tokens"`
	CacheWrite int64 `json:"cache_creation_input_tokens"`
}

type approval struct {
	request     domain.PendingRequest
	native      string
	agent       string
	questions   []nativeQuestion
	suggestions map[string]json.RawMessage
	receipt     chan error
}
type content struct {
	Type, ID, Name, Text, Thinking string
	ToolUseID                      string `json:"tool_use_id"`
	Input                          json.RawMessage
	Content                        json.RawMessage
	IsError                        bool `json:"is_error"`
}

// Native command records can carry a plain string instead of content blocks.
type contentBlocks []content

func (blocks *contentBlocks) UnmarshalJSON(data []byte) error {
	if len(data) != 0 && data[0] == '"' {
		var text string
		if err := json.Unmarshal(data, &text); err != nil {
			return err
		}
		*blocks = contentBlocks{{Type: "text", Text: text}}
		return nil
	}
	return json.Unmarshal(data, (*[]content)(blocks))
}

type taskPatch struct {
	Status      string `json:"status"`
	Description string `json:"description"`
	Background  *bool  `json:"is_backgrounded"`
}

type frame struct {
	WriteError                   string   `json:"error_code"`
	Lost                         []string `json:"lost"`
	TranscriptSessions           []string `json:"transcript_session_ids"`
	OriginalModel                string   `json:"original_model"`
	FallbackModel                string   `json:"fallback_model"`
	RefusedUserMessageUUID       string   `json:"refused_user_message_uuid"`
	PreventContinuation          bool     `json:"prevent_continuation"`
	Scope, Direction, Level      string
	Type, Subtype, UUID          string
	OK                           bool
	SessionID                    string   `json:"session_id"`
	RequestID                    string   `json:"request_id"`
	IsReplay                     bool     `json:"isReplay"`
	UserMessageUUID              string   `json:"user_message_uuid"`
	UserMessageUUIDs             []string `json:"user_message_uuids"`
	CommandUUID                  string   `json:"command_uuid"`
	State                        string
	Reason                       string
	TaskID                       string     `json:"task_id"`
	RunID                        string     `json:"run_id"`
	AgentID                      string     `json:"agent_id"`
	ParentToolUseID              string     `json:"parent_tool_use_id"`
	TaskType                     string     `json:"task_type"`
	Background                   bool       `json:"is_backgrounded"`
	OwnedBySubagent              bool       `json:"owned_by_subagent"`
	TaskPatch                    *taskPatch `json:"patch"`
	Status, Description, Summary string
	Origin                       struct{ Kind string }
	NumTurns                     *int   `json:"num_turns"`
	IsError                      bool   `json:"is_error"`
	TerminalReason               string `json:"terminal_reason"`
	APIErrorStatus               int    `json:"api_error_status"`
	LocalCommand                 string `json:"local_command"`
	CommandOutput                string `json:"content"`
	ResultText                   string `json:"result"`
	PermissionDenials            []struct {
		ToolUseID string `json:"tool_use_id"`
	} `json:"permission_denials"`
	ErrorCode        json.RawMessage        `json:"error"`
	UsedTokens       *int64                 `json:"used_tokens"`
	LimitTokens      *int64                 `json:"limit_tokens"`
	RateLimit        claudeRateLimitPayload `json:"rate_limit_info"`
	QuotaUsage       json.RawMessage        `json:"quota_usage"`
	ToolName         string                 `json:"tool_name"`
	ToolUseID        string                 `json:"tool_use_id"`
	Input            json.RawMessage        `json:"input"`
	DecisionReason   string                 `json:"decision_reason"`
	BlockedPath      string                 `json:"blocked_path"`
	Suggestions      []json.RawMessage      `json:"suggestions"`
	TotalCostUSD     *float64               `json:"total_cost_usd"`
	PromptSuggestion string                 `json:"suggestion"`
	CompactMetadata  *struct {
		Trigger    string `json:"trigger"`
		PreTokens  *int64 `json:"pre_tokens"`
		PostTokens *int64 `json:"post_tokens"`
	} `json:"compact_metadata"`
	RetryAttempt int    `json:"attempt"`
	MaxRetries   int    `json:"max_retries"`
	RetryDelayMS int64  `json:"retry_delay_ms"`
	LastToolName string `json:"last_tool_name"`
	TaskUsage    *struct {
		TotalTokens *int64 `json:"total_tokens"`
		ToolUses    *int   `json:"tool_uses"`
		DurationMS  *int64 `json:"duration_ms"`
	} `json:"usage_summary"`
	ToolUseResult json.RawMessage `json:"tool_use_result"`
	ReadyCommands []string        `json:"ready_commands"`
	Servers       []mcpObservation
	MCPRevision   string `json:"mcp_revision"`
	DenialMessage string `json:"-"`
	MessageModel  string `json:"-"`
	Message       struct {
		ID      string
		Content contentBlocks
	}
	Event struct {
		Type         string
		Index        int
		Message      struct{ ID string }
		ContentBlock content `json:"content_block"`
		Delta        struct{ Type, Text, Thinking string }
	}
	Usage *inputUsage
}

func (r *runtime) Readiness() domain.Readiness {
	ready := r.ready
	if models := r.catalogModels.Load(); models != nil {
		ready.Models = *models
	}
	ready.Capabilities.InteractiveGuideV1 = r.interactiveGuide.Load()
	ready.Capabilities.Compact = r.canCompact.Load()
	ready.Capabilities.BackgroundCompact = ready.Capabilities.Compact
	return harness.ApplyProfileContextWindows(r.home, harness.ApplyProfileEfforts(r.home, ready))
}
func (r *runtime) Done() <-chan struct{} { return r.done }
func (r *runtime) Stopped() bool {
	select {
	case <-r.done:
		return true
	default:
		return false
	}
}
func (r *runtime) ManagedCoverage() bool { return r.opts.Scope != nil }
func (r *runtime) ExecutionReady() bool  { return !r.opts.CatalogOnly && !r.Stopped() }
func (r *runtime) allowsPermission(permission string) bool {
	if len(r.ready.Permissions) == 0 {
		return permission == permissionDefault
	}
	return slices.Contains(r.ready.Permissions, permission)
}
func (r *runtime) Validate(c domain.RunConfig) error {
	invalid := errors.New("此 Claude Code Profile 不支持所选运行配置")
	if !r.allowsPermission(normalizePermission(c.Permission)) {
		return invalid
	}
	id := r.resolvedModelID(c.Model)
	models := r.Readiness().Models
	if !r.subscription && len(models) == 0 && id == r.config.Model && !c.Fast && c.Effort == "" {
		return nil
	}
	for _, model := range models {
		if model.ID == id && (!c.Fast || model.Fast) && (c.Effort == "" || slices.Contains(model.Efforts, c.Effort)) {
			return nil
		}
	}
	return invalid
}
func (r *runtime) resolvedModelID(model string) string {
	if model != "" {
		return model
	}
	if !r.subscription {
		return r.config.Model
	}
	models := r.ready.Models
	if current := r.catalogModels.Load(); current != nil {
		models = *current
	}
	if len(models) > 0 {
		return models[0].ID
	}
	return ""
}
func (r *runtime) effectiveContextWindow(model string) int64 {
	return domain.EffectiveContextWindow(r.Readiness().Models, r.resolvedModelID(model))
}
func (r *runtime) NeedsConfigReload(config domain.RunConfig) bool {
	r.mu.Lock()
	process, launched, launchedModel := r.process, r.launchedContextWindow, r.session.Config.Model
	r.mu.Unlock()
	if process == nil {
		return false
	}
	// Custom aliases and subagent models are process environment values.
	return !r.subscription && r.resolvedModelID(config.Model) != r.resolvedModelID(launchedModel) || r.effectiveContextWindow(config.Model) != launched
}
func (r *runtime) PermissionRequiresRestart(config domain.RunConfig) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.process == nil || r.launchedPermission == "" {
		return false
	}
	return normalizePermission(config.Permission) != r.launchedPermission
}
func (r *runtime) ChangePermission(ctx context.Context, s domain.Session, permission string, accept func() error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.Stopped() || r.closing || r.session.ID != s.ID || r.session.ThreadID != s.ThreadID || r.process == nil {
		return errors.New("所属运行环境已变化，权限未更改")
	}
	next := normalizePermission(permission)
	if !r.allowsPermission(next) {
		return errors.New("此 Claude Code Profile 不支持所选权限模式")
	}
	if r.launchedPermission != "" && next != r.launchedPermission {
		return errors.New("请等待当前会话空闲后更改权限")
	}
	if err := accept(); err != nil {
		return err
	}
	r.session.Config.Permission = next
	return nil
}
func (r *runtime) Create(ctx context.Context, s domain.Session) (string, error) {
	s.ThreadID = domain.NewID()
	return s.ThreadID, r.start(ctx, s, false)
}
func (r *runtime) Resume(ctx context.Context, s domain.Session) error {
	if !nativeUUID.MatchString(s.ThreadID) {
		return errors.New("Claude Code 会话标识无效")
	}
	if saved, err := r.forkRecord(s.ThreadID); err == nil && saved.Empty {
		// A rewritten first message has no history until native delivery.
		// The SDK can only resume after that transcript exists.
		var history []historyRecord
		if err := r.runHistorySDK(ctx, historyRequest{Action: "boundaries", Thread: s.ThreadID, Directory: s.Context.CWD}, &history); err != nil {
			return err
		}
		if len(history) == 0 {
			return r.start(ctx, s, false)
		}
	}
	if !r.Observes(s) {
		if err := r.checkTranscript(ctx, s); err != nil {
			return err
		}
	}
	return r.start(ctx, s, true)
}
func (r *runtime) Observes(s domain.Session) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return !r.Stopped() && r.session.ID == s.ID && r.session.ThreadID == s.ThreadID && r.process != nil
}

func (r *runtime) start(ctx context.Context, s domain.Session, resume bool) error {
	if err := r.Validate(s.Config); err != nil {
		return err
	}
	if !r.ExecutionReady() || !filepath.IsAbs(s.Context.CWD) {
		return harness.Unsupported("claude-execution")
	}
	if !r.title && r.configDir != "" && r.externalHome != "" {
		syncProfileUserConfig(r.configDir, r.externalHome)
	}
	tools, revision, err := r.executionMCP()
	if err != nil {
		return err
	}
	var sharedSettings map[string]any
	var hooks map[string][]hookSetting
	if !r.title {
		sharedSettings, err = r.sharedExternalSettings()
		if err != nil {
			return err
		}
		// Restricted SDK launches do not pick up profile-local Hooks from
		// settings.json. Forward only the definitions explicitly trusted here.
		if !r.subscription || r.effectiveConfigDir() == "" {
			hooks, err = r.executionHooks()
			if err != nil {
				return err
			}
		}
	}
	r.mu.Lock()
	if r.process != nil {
		matches := r.session.ID == s.ID && r.session.ThreadID == s.ThreadID
		r.mu.Unlock()
		if matches {
			return nil
		}
		return errors.New("Claude Code 运行环境已绑定其他会话")
	}
	var stopProxy func()
	var export []string
	if r.subscription {
		export = buildSubscriptionEnv(r.env, r.configDir, false)
		export = append(export, "CLAUDE_CODE_RESUME_INTERRUPTED_TURN=0")
	} else {
		var endpoint, token string
		endpoint, token, stopProxy, err = r.config.connect()
		if err != nil {
			r.mu.Unlock()
			return errors.New("无法准备 Claude Code 的模型连接")
		}
		export = slices.DeleteFunc(slices.Clone(r.env), func(entry string) bool {
			name, _, _ := strings.Cut(entry, "=")
			return strings.HasPrefix(name, "ANTHROPIC_") || strings.HasPrefix(name, "CLAUDE_") ||
				strings.HasPrefix(name, "NODE_") || name == "DISABLE_AUTOUPDATER" || name == "CI"
		})
		export = append(export, "CLAUDE_CONFIG_DIR="+r.home, "ANTHROPIC_BASE_URL="+endpoint, "ANTHROPIC_API_KEY="+token,
			"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1", "DISABLE_AUTOUPDATER=1", "CLAUDE_CODE_RESUME_INTERRUPTED_TURN=0")
		if model := r.resolvedModelID(s.Config.Model); model != "" {
			export = append(export,
				"ANTHROPIC_DEFAULT_OPUS_MODEL="+model,
				"ANTHROPIC_DEFAULT_SONNET_MODEL="+model,
				"ANTHROPIC_DEFAULT_HAIKU_MODEL="+model,
				"ANTHROPIC_SMALL_FAST_MODEL="+model,
				"CLAUDE_CODE_SUBAGENT_MODEL="+model,
			)
		}
	}
	ctxWindow := r.effectiveContextWindow(s.Config.Model)
	if ctxWindow > 0 {
		export = slices.DeleteFunc(export, func(entry string) bool {
			name, _, _ := strings.Cut(entry, "=")
			return name == "CLAUDE_CODE_MAX_CONTEXT_TOKENS"
		})
		export = append(export, "CLAUDE_CODE_MAX_CONTEXT_TOKENS="+strconv.FormatInt(ctxWindow, 10))
	}
	var callback *artideckcallback.Bridge
	if !r.title && r.opts.OnMessage != nil {
		sessionKey := r.opts.CallerSessionID
		if sessionKey == "" {
			sessionKey = s.ID
		}
		callback, err = artideckcallback.Start(artideckcallback.Config{
			AgentName:  "Claude Code",
			SessionKey: sessionKey,
			OpPrefix:   "claude-callback:",
			Identity: func() (string, string) {
				r.mu.Lock()
				defer r.mu.Unlock()
				return r.session.ID, r.session.ThreadID
			},
			OnMessage: r.opts.OnMessage,
		})
		if err != nil {
			if stopProxy != nil {
				stopProxy()
			}
			r.mu.Unlock()
			return errors.New("无法启动 Claude Code 会话回调入口")
		}
	}
	export = artideckcallback.AppendEnv(export, callback)
	allowed := append([]string{s.Context.CWD}, s.Context.AdditionalDirectories...)
	readable := slices.Clone(allowed)
	additional := slices.Clone(s.Context.AdditionalDirectories)
	denyRead := []string{"/Users"}
	readOnlyDenyRead := []string{}
	var protected, rules []string
	privateProfiles := r.privateProfiles
	if privateProfiles == "" {
		privateProfiles = r.home
	}
	if filepath.IsAbs(privateProfiles) {
		denyRead = append(denyRead, privateProfiles)
		readOnlyDenyRead = append(readOnlyDenyRead, privateProfiles)
		protected = append(protected, privateProfiles)
		glob := "(//" + strings.TrimPrefix(privateProfiles, "/") + "/**)"
		rules = append(rules, "Read"+glob, "Edit"+glob)
	}
	if !r.title {
		attachments := r.attachmentDirectory(s)
		if err := os.MkdirAll(attachments, 0700); err != nil {
			if callback != nil {
				_ = callback.Close()
			}
			if stopProxy != nil {
				stopProxy()
			}
			r.mu.Unlock()
			return errors.New("无法准备 Claude Code 附件目录")
		}
		readable, additional = append(readable, attachments), append(additional, attachments)
		protected = append(protected, attachments)
		glob := "(//" + strings.TrimPrefix(attachments, "/") + "/**)"
		rules = append(rules, "Edit"+glob)
	}
	permission := normalizePermission(s.Config.Permission)
	settings := map[string]any{}
	for k, v := range sharedSettings {
		settings[k] = v
	}
	switch permission {
	case permissionReadOnly:
		denyWrite := append([]string{"/Users"}, append(slices.Clone(protected), allowed...)...)
		rules = append(rules, "Write", "Edit")
		settings["sandbox"] = map[string]any{
			"enabled": true, "failIfUnavailable": true, "allowUnsandboxedCommands": false, "autoAllowBashIfSandboxed": true,
			"filesystem": map[string]any{"denyRead": readOnlyDenyRead, "allowRead": readable, "allowWrite": []string{}, "denyWrite": denyWrite},
		}
	case permissionAutoApprove:
		settings["sandbox"] = map[string]any{
			"enabled": true, "failIfUnavailable": true, "allowUnsandboxedCommands": false, "autoAllowBashIfSandboxed": true,
			"filesystem": map[string]any{"denyRead": denyRead, "allowRead": readable, "allowWrite": allowed, "denyWrite": protected},
		}
	case permissionYOLO:
		settings["sandbox"] = map[string]any{
			"enabled": false, "allowUnsandboxedCommands": true,
		}
	default:
		settings["sandbox"] = map[string]any{
			"enabled": true, "failIfUnavailable": true, "allowUnsandboxedCommands": false, "autoAllowBashIfSandboxed": false,
			"filesystem": map[string]any{"denyRead": denyRead, "allowRead": readable, "allowWrite": allowed, "denyWrite": protected},
		}
	}
	if len(rules) > 0 {
		settings["permissions"] = map[string]any{"deny": rules}
	}
	if len(hooks) > 0 {
		if shared, ok := settings["hooks"].(map[string][]hookSetting); ok {
			for event, entries := range shared {
				hooks[event] = append(hooks[event], entries...)
			}
		}
		settings["hooks"] = hooks
	}
	args := []string{r.node, "--input-type=module", "--eval", agentSDKBridge, "--", r.sdk}
	var process *exec.Cmd
	var input io.WriteCloser
	var output io.Reader
	if r.opts.Scope != nil {
		argv := append([]string{"/bin/sh", "-c", `cd "$1" && shift && exec "$@"`, "shioji-claude-sdk", s.Context.CWD}, args...)
		process, input, output, err = r.opts.Scope.StartOwned(ctx, s.ID, argv, export, r.opts.OnStart)
	} else {
		process = exec.Command(args[0], args[1:]...)
		process.Dir, process.Env, process.Stderr = s.Context.CWD, export, io.Discard
		process.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		input, err = process.StdinPipe()
		if err == nil {
			output, err = process.StdoutPipe()
		}
		if err == nil {
			err = process.Start()
		}
	}
	if err != nil {
		if callback != nil {
			_ = callback.Close()
		}
		if stopProxy != nil {
			stopProxy()
		}
		r.mu.Unlock()
		return errors.New("无法启动 Claude Code")
	}
	r.process, r.input, r.session, r.launchedPermission, r.launchedContextWindow, r.stopProxy, r.callback = process, input, s, permission, ctxWindow, stopProxy, callback
	tools = r.withHistoryMCPLocked(tools)
	guide := ""
	if !r.title && r.orchServer != nil {
		guide = localmcp.UIInstructions
	}
	r.interactiveGuide.Store(guide != "")
	r.mu.Unlock()

	model := r.resolvedModelID(s.Config.Model)
	ready := make(chan error, 1)
	go r.receive(output, ready)
	if err = r.send(map[string]any{
		"type": "start", "binary": r.binary, "thread": s.ThreadID, "resume": resume,
		"title": r.title, "uiGuide": guide, "configuration": claudeTurnConfig(s.Config),
		"accept_edits": r.sdkCaps.Permissions.AcceptEdits, "bypass_restricted": r.sdkCaps.Permissions.BypassRestricted,
		"strict_mcp_config": !hasManagedMCPConfig(),
		"model":             model, "directories": additional, "settings": settings,
		"mcp": tools, "mcp_revision": revision,
	}); err != nil {
		_ = r.Close(ctx)
		return errors.New("无法初始化 Claude Agent SDK")
	}
	select {
	case err = <-ready:
	case <-r.done:
		err = errors.New("Claude Agent SDK 初始化时退出")
	case <-ctx.Done():
		err = ctx.Err()
	}
	if err != nil {
		_ = r.Close(ctx)
	}
	return err
}

const maxClaudeFrame = 24 << 20

func encodeFrame(value any) ([]byte, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	if len(data) >= maxClaudeFrame {
		return nil, errors.New("Claude Code 消息超出协议大小限制")
	}
	return append(data, '\n'), nil
}

func (r *runtime) writeFrame(data []byte) error {
	r.writeMu.Lock()
	defer r.writeMu.Unlock()
	if r.input == nil {
		return io.ErrClosedPipe
	}
	if pipe, ok := r.input.(interface{ SetWriteDeadline(time.Time) error }); ok {
		if pipe.SetWriteDeadline(time.Now().Add(5*time.Second)) == nil {
			defer pipe.SetWriteDeadline(time.Time{})
		}
	}
	n, err := r.input.Write(data)
	if err == nil && n != len(data) {
		err = io.ErrShortWrite
	}
	return err
}

func (r *runtime) send(value any) error {
	data, err := encodeFrame(value)
	if err != nil {
		return err
	}
	return r.writeFrame(data)
}

func (r *runtime) Submit(ctx context.Context, s domain.Session, id string, in harness.TurnInput) (string, error) {
	return r.SubmitWithHandoff(ctx, s, id, in, nil)
}

func (r *runtime) SubmitWithHandoff(ctx context.Context, s domain.Session, id string, in harness.TurnInput, claim func() error) (string, error) {
	ref, receipt, err := r.SubmitDeferred(ctx, s, id, in, claim)
	if err != nil {
		return ref, err
	}
	select {
	case err = <-receipt:
		return ref, err
	case <-ctx.Done():
		return ref, deliveryUnknown()
	}
}

func deliveryUnknown() error {
	return &harness.DeliveryError{Uncertain: true, Message: "Claude Code 输入接纳结果待核对"}
}

func (r *runtime) SubmitDeferred(ctx context.Context, s domain.Session, operation string, in harness.TurnInput, claim func() error) (string, <-chan error, error) {
	if err := ctx.Err(); err != nil {
		return "", nil, err
	}
	input, err := r.prepareInput(ctx, s, in)
	if err != nil {
		return "", nil, err
	}
	if !r.Observes(s) {
		return "", nil, errors.New("Claude Code 会话未连接")
	}
	if claim != nil {
		if err := claim(); err != nil {
			return "", nil, err
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.session.ID != s.ID || r.session.ThreadID != s.ThreadID || r.process == nil {
		return "", nil, &harness.DeliveryError{Message: "Claude Code 会话已变化，输入未发送"}
	}
	if note := localmcp.UIFeedback(in.PresentationIssue); note != "" && r.interactiveGuide.Load() && input.Command == "" {
		input.Blocks = append(input.Blocks, map[string]any{"type": "text", "text": note})
	}
	input.noSuggestions = !in.AllowsPromptSuggestion(s)
	return r.beginPrompt(ctx, operation, input, "", s.Config)
}

// The caller holds mu through local admission and the transport write.
func (r *runtime) beginPrompt(ctx context.Context, operation string, input preparedInput, presentation string, config domain.RunConfig) (string, <-chan error, error) {
	if err := ctx.Err(); err != nil {
		return "", nil, err
	}
	if r.turn != nil || r.Stopped() || r.closing {
		return "", nil, &harness.DeliveryError{Message: "Claude Code 运行环境当前无法接纳新输入"}
	}
	if err := r.Validate(config); err != nil {
		return "", nil, &harness.DeliveryError{Message: err.Error()}
	}
	permission := normalizePermission(config.Permission)
	if r.launchedPermission != "" && permission != r.launchedPermission {
		return "", nil, &harness.DeliveryError{Message: "权限模式已变化，需在会话空闲后重新加载"}
	}
	if r.version != "" {
		version, err := profileVersion(r.home)
		if err != nil || version != r.version {
			return "", nil, &harness.DeliveryError{Message: "Claude Code Profile 已变化，需在空闲后重新加载"}
		}
	}
	tools, revision, err := r.executionMCP()
	if err != nil {
		return "", nil, &harness.DeliveryError{Message: err.Error()}
	}
	tools = r.withHistoryMCPLocked(tools)
	if input.Goal != nil && r.goalServer == nil {
		r.goalServer, err = r.openGoalServer()
		if err != nil {
			return "", nil, &harness.DeliveryError{Message: "无法准备 Claude Code 目标进度工具"}
		}
	}
	now := time.Now().UTC()
	inputID := nativeInputID(r.session.ThreadID, operation)
	t := &activeTurn{turn: domain.Turn{ID: inputID, Status: domain.ExecutionRunning, StartedAt: &now, Presentation: presentation},
		uuid: inputID, operation: operation, plan: config.Plan, permission: permission, receipt: make(chan error, 1), items: map[string]domain.Item{}, tools: map[string]string{}}
	t.noSuggestions = input.noSuggestions || presentation != "" || config.Plan
	t.goal, t.goalKey = input.Goal, input.GoalKey
	if t.goal != nil && strings.HasPrefix(operation, domain.GoalContinuationPrefix) {
		t.turn.Presentation = domain.GoalContinuationPresentation
	}
	event := map[string]any{"type": "prompt", "thread": r.session.ThreadID, "uuid": t.uuid, "content": input.Blocks, "configuration": claudeTurnConfig(config)}
	event["disable_suggestions"] = t.noSuggestions
	addSkillCommand(event, input)
	if revision != "" {
		event["mcp"], event["mcp_revision"] = tools, revision
	}
	if input.GoalKey != "" {
		event["goal_key"], event["goal_server"] = input.GoalKey, r.goalServer.config
	}
	data, err := encodeFrame(event)
	if err != nil {
		return "", nil, &harness.DeliveryError{Message: err.Error()}
	}
	r.foregroundWork = nil
	r.settledWork = nil
	r.settledWorkOrder = nil
	r.pendingWork = nil
	r.turn = t
	if err := r.writeFrame(data); err != nil {
		if r.input != nil {
			_ = r.input.Close()
		}
		return t.turn.ID, nil, deliveryUnknown()
	}
	if err := r.emit(domain.Event{Type: "turn", Turn: &t.turn}); err != nil {
		return t.turn.ID, nil, deliveryUnknown()
	}
	if presentation == "compaction" {
		if err := r.compactionActivity(t, domain.ExecutionRunning); err != nil {
			return t.turn.ID, nil, deliveryUnknown()
		}
	}
	return t.turn.ID, t.receipt, nil
}

func claudeTurnConfig(config domain.RunConfig) map[string]any {
	return map[string]any{"model": config.Model, "permission": normalizePermission(config.Permission), "plan": config.Plan, "effort": config.Effort, "fast": config.Fast}
}

func nativeInputID(thread, operation string) string {
	if operation == "" {
		return domain.NewID()
	}
	// The same durable worker operation addresses the same native prompt even
	// after restarting the adapter. Distinct native threads stay isolated.
	return uuid.NewSHA1(uuid.NameSpaceOID, []byte("shioji.claude.input\x00"+thread+"\x00"+operation)).String()
}

func (r *runtime) Interrupt(ctx context.Context, s domain.Session, turn string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.turn == nil || r.turn.turn.ID != turn || r.session.ID != s.ID || r.session.ThreadID != s.ThreadID {
		return errors.New("回复已结束")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if r.turn.stopping {
		return nil
	}
	if err := r.send(map[string]string{"type": "interrupt", "thread": s.ThreadID, "uuid": r.turn.uuid}); err != nil {
		return &harness.DeliveryError{Uncertain: true, Message: "Claude Code 停止请求待核对"}
	}
	r.turn.stopping = true
	return nil
}

func (r *runtime) Respond(a domain.Answer) error {
	receipt, err := r.submitApproval(a)
	if err != nil {
		return err
	}
	timer := time.NewTimer(8 * time.Second)
	defer timer.Stop()
	select {
	case err := <-receipt:
		return err
	case <-r.done:
	case <-timer.C:
	}
	select {
	case err := <-receipt:
		return err
	default:
		return &harness.DeliveryError{Uncertain: true, Message: "Claude Code 审批结果待核对"}
	}
}

func (r *runtime) submitApproval(a domain.Answer) (<-chan error, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, ok := r.approvals[a.RequestID]
	if !ok || p.request.Revision != a.Revision || !r.canAnswer(p) {
		return nil, errors.New("审批已失效")
	}
	if p.receipt != nil {
		return nil, &harness.DeliveryError{Uncertain: true, Message: "Claude Code 审批仍待确认"}
	}
	if len(p.questions) > 0 {
		if a.Decision != "" && a.Decision != "accept" && a.Decision != "decline" && a.Decision != "cancel" {
			return nil, errors.New("审批选项不可用")
		}
	} else if a.Decision != "accept" && a.Decision != "decline" {
		return nil, errors.New("审批选项不可用")
	}
	allow := a.Decision == "accept" || (len(p.questions) > 0 && a.Decision == "")
	var answers map[string]string
	if allow && len(p.questions) > 0 {
		var err error
		answers, err = questionAnswers(p, a.Answers)
		if err != nil {
			return nil, err
		}
	}
	p.receipt = make(chan error, 1)
	r.approvals[a.RequestID] = p
	var updatedPermissions []json.RawMessage
	if allow && a.SuggestionID != "" {
		if raw, ok := p.suggestions[a.SuggestionID]; ok {
			updatedPermissions = []json.RawMessage{raw}
		}
	}
	if err := r.replyWithOptions(p.native, allow, answers, updatedPermissions, strings.TrimSpace(a.Feedback)); err != nil {
		return nil, &harness.DeliveryError{Uncertain: true, Message: "Claude Code 审批结果待核对"}
	}
	return p.receipt, nil
}

func (r *runtime) canAnswer(p approval) bool {
	if r.closing || r.Stopped() {
		return false
	}
	if p.agent == "" {
		return r.turn != nil && r.turn.turn.ID == p.request.TurnID && !r.turn.stopping
	}
	work, ok := r.work[p.agent]
	return ok && work.ID == p.request.WorkID && work.Active() &&
		(r.turn == nil || r.turn.turn.ID != work.TurnID || !r.turn.stopping)
}

func (r *runtime) reply(id string, allow bool, answers map[string]string) error {
	return r.replyWithOptions(id, allow, answers, nil, "")
}

func (r *runtime) replyWithOptions(id string, allow bool, answers map[string]string, updatedPermissions []json.RawMessage, feedback string) error {
	payload := map[string]any{"type": "approval", "request_id": id, "allow": allow, "answers": answers}
	if len(updatedPermissions) > 0 {
		payload["updated_permissions"] = updatedPermissions
	}
	if feedback != "" {
		payload["feedback"] = feedback
	}
	return r.send(payload)
}

func (r *runtime) resolve(p approval) error {
	delete(r.approvals, p.request.ID)
	p.request.State = domain.RequestResolved
	err := r.emit(domain.Event{Type: "request.resolve", Request: &p.request})
	p.receipt <- err
	return err
}

func (r *runtime) invalidateApproval(p approval) error {
	delete(r.approvals, p.request.ID)
	p.request.State = domain.RequestInvalidated
	p.request.Revision++
	if p.receipt != nil {
		p.receipt <- errors.New("Claude Code 已撤回此审批")
	}
	return r.emit(domain.Event{Type: "request.resolve", Request: &p.request})
}

func (r *runtime) Close(ctx context.Context) error {
	r.mu.Lock()
	if r.Stopped() {
		r.mu.Unlock()
		return nil
	}
	r.closing = true
	if r.turn != nil && r.turn.deltaTimer != nil {
		r.turn.deltaTimer.Stop()
		r.turn.deltaTimer = nil
	}
	process, input := r.process, r.input
	var historyServer *localmcp.HistoryServer
	var orchServer *localmcp.OrchestrationServer
	var callback *artideckcallback.Bridge
	if process == nil {
		historyServer = r.historyServer
		r.historyServer = nil
		orchServer = r.orchServer
		r.orchServer = nil
		callback = r.callback
		r.callback = nil
	}
	r.mu.Unlock()
	if process == nil {
		if historyServer != nil {
			_ = historyServer.Close()
		}
		if orchServer != nil {
			_ = orchServer.Close()
		}
		if callback != nil {
			_ = callback.Close()
		}
		r.stopOnce.Do(func() { close(r.done) })
		return nil
	}
	_ = input.Close()
	if r.opts.Scope != nil {
		if err := r.opts.Scope.Terminate(ctx, true); err != nil {
			return err
		}
	}
	select {
	case <-r.done:
		return nil
	case <-ctx.Done():
		if r.opts.Scope == nil {
			// EOF lets the SDK close and reap its CLI before we return.
			// Force the private process group down only if it fails to exit.
			_ = syscall.Kill(-process.Process.Pid, syscall.SIGKILL)
		}
		return ctx.Err()
	}
}

func (r *runtime) withHistoryMCPLocked(tools map[string]json.RawMessage) map[string]json.RawMessage {
	if r.title {
		return tools
	}
	out := tools
	copied := false
	ensureOut := func() {
		if !copied {
			m := make(map[string]json.RawMessage, len(tools)+2)
			for k, v := range tools {
				m[k] = v
			}
			out = m
			copied = true
		}
	}
	if r.opts.HistoryReader != nil {
		if r.historyServer == nil {
			if srv, err := localmcp.StartHistoryServer(r.opts.HistoryReader); err == nil {
				r.historyServer = srv
			}
		}
		if r.historyServer != nil {
			if raw, err := json.Marshal(map[string]any{
				"type":    "http",
				"url":     r.historyServer.URL,
				"headers": map[string]string{"Authorization": r.historyServer.AuthHeader()},
			}); err == nil {
				ensureOut()
				out[localmcp.HistoryServiceName] = raw
			}
		}
	}
	if r.opts.Orchestration != nil && r.opts.CallerSessionID != "" {
		if r.orchServer == nil {
			if srv, err := localmcp.StartOrchestrationServer(r.opts.CallerSessionID, r.opts.Orchestration); err == nil {
				r.orchServer = srv
			}
		}
		if r.orchServer != nil {
			if raw, err := json.Marshal(map[string]any{
				"type":    "http",
				"url":     r.orchServer.URL,
				"headers": map[string]string{"Authorization": r.orchServer.AuthHeader()},
			}); err == nil {
				ensureOut()
				out[localmcp.OrchestrationServiceName] = raw
			}
		}
	}
	return out
}

const claudeDeltaCoalesceWindow = 33 * time.Millisecond

func (r *runtime) emitDirect(e domain.Event) error {
	e.SessionID = r.session.ID
	if r.opts.OnEvent != nil {
		return r.opts.OnEvent(e)
	}
	return nil
}

func (r *runtime) flushPendingDeltaLocked(t *activeTurn) error {
	if t == nil {
		return nil
	}
	if t.deltaTimer != nil {
		t.deltaTimer.Stop()
		t.deltaTimer = nil
	}
	id := t.pendingDeltaID
	if id == "" {
		return nil
	}
	t.pendingDeltaID = ""
	item, ok := t.items[id]
	if !ok {
		return nil
	}
	if b := t.itemBuilders[id]; b != nil {
		item.Text = b.String()
	}
	item = limitReplyText(r.redactItem(item))
	t.items[id] = item
	if item.Truncated {
		delete(t.itemBuilders, id)
	}
	return r.emitDirect(domain.Event{Type: "item.upsert", Item: &item})
}

func (r *runtime) emit(e domain.Event) error {
	if err := r.flushPendingDeltaLocked(r.turn); err != nil {
		return err
	}
	return r.emitDirect(e)
}

func (r *runtime) receive(output io.Reader, ready chan<- error) {
	scanner := bufio.NewScanner(output)
	scanner.Buffer(make([]byte, 64<<10), maxClaudeFrame)
	var decodeErr, eventErr error
	for scanner.Scan() {
		var in frame
		if decodeErr = json.Unmarshal(scanner.Bytes(), &in); decodeErr != nil {
			break
		}
		if in.Type == "ready" && ready != nil {
			r.canCompact.Store(slices.Contains(in.ReadyCommands, "compact") || slices.Contains(in.ReadyCommands, "/compact"))
			ready <- nil
			ready = nil
			continue
		}
		r.mu.Lock()
		if r.flushErr != nil {
			eventErr = r.flushErr
		} else {
			eventErr = r.processFrame(in)
		}
		if eventErr != nil {
			// Fence new inputs while the pipe drains. Runtime loss still
			// reconciles any input whose execution could not be persisted.
			r.closing = true
		}
		r.mu.Unlock()
		if eventErr != nil {
			break
		}
	}
	_ = r.input.Close()
	if eventErr != nil {
		// Do not log raw SDK or store error text, which can include private data.
		log.Print("Claude Code could not apply a runtime observation")
		r.waitAfterEventFailure(output)
	} else {
		if decodeErr != nil || scanner.Err() != nil {
			log.Print("Claude Code received an invalid bridge frame")
			r.killBridge()
		}
		_ = r.process.Wait()
	}
	if r.stopProxy != nil {
		r.stopProxy()
	}

	r.mu.Lock()
	if eventErr == nil && r.flushErr != nil {
		eventErr = r.flushErr
	}
	if r.turn != nil && !r.closing && eventErr == nil {
		if err := r.flushPendingDeltaLocked(r.turn); err != nil {
			eventErr = err
		}
	}
	if r.turn != nil && r.turn.deltaTimer != nil {
		r.turn.deltaTimer.Stop()
		r.turn.deltaTimer = nil
	}
	if r.goalServer != nil {
		_ = r.goalServer.server.Close()
	}
	if r.historyServer != nil {
		_ = r.historyServer.Close()
		r.historyServer = nil
	}
	if r.orchServer != nil {
		_ = r.orchServer.Close()
		r.orchServer = nil
	}
	if r.callback != nil {
		_ = r.callback.Close()
		r.callback = nil
	}

	unexpected, bound := !r.closing || eventErr != nil || r.workOutputFailed, r.session.ID != ""
	if r.turn != nil {
		r.confirm(r.turn, deliveryUnknown())
		r.finishSteers(r.turn)
	}
	if unexpected {
		for id, work := range r.work {
			work.State, work.CanStop = "unknown", false
			_ = r.finishBackgroundOutput(work)
			_ = r.emit(domain.Event{Type: "work.upsert", Work: &work})
			delete(r.work, id)
		}
		for _, p := range r.approvals {
			_ = r.invalidateApproval(p)
		}
	}
	r.stopOnce.Do(func() { close(r.done) })
	r.mu.Unlock()
	if unexpected {
		if bound && r.opts.OnEvent != nil {
			_ = r.emitDirect(domain.Event{Type: "runtime.lost"})
		} else if r.opts.OnLost != nil {
			_ = r.opts.OnLost()
		}
	}
}

func (r *runtime) waitAfterEventFailure(output io.Reader) {
	// The bridge can still be writing buffered observations while it
	// handles EOF. Drain those bytes without applying more state.
	go func() { _, _ = io.Copy(io.Discard, output) }()
	exited := make(chan struct{})
	go func() {
		_ = r.process.Wait()
		close(exited)
	}()
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	select {
	case <-exited:
	case <-timer.C:
		r.killBridge()
		<-exited
	}
}

func (r *runtime) killBridge() {
	if r.opts.Scope != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = r.opts.Scope.Terminate(ctx, true)
	} else {
		_ = syscall.Kill(-r.process.Process.Pid, syscall.SIGKILL)
	}
	_ = r.process.Process.Kill()
}

func (r *runtime) confirm(t *activeTurn, err error) {
	if t.receipt != nil {
		if err == nil {
			observed := t.turn
			observed.Status = domain.ExecutionUnknown
			r.recordReceipt(t.operation, observed)
		}
		t.receipt <- err
		t.receipt = nil
	}
}

func (r *runtime) processFrame(in frame) error {
	t := r.turn
	if !r.title && in.SessionID != "" && in.SessionID != r.session.ThreadID {
		return nil
	}
	// The SDK delivers at most one suggestion *after* result. Never attach
	// a late message to a new turn, a child query or replayed history.
	if in.Type == "prompt_suggestion" {
		if t == nil && r.lastResult.canSuggest && !in.IsReplay && in.ParentToolUseID == "" && in.AgentID == "" {
			r.lastResult.canSuggest = false
			if suggestion := strings.TrimSpace(r.redact(in.PromptSuggestion)); suggestion != "" {
				return r.emit(domain.Event{Type: "prompt.suggestion", SuggestionTurnID: r.lastResult.turnID, PromptSuggestion: boundedText(suggestion, 512)})
			}
		}
		return nil
	}
	if in.Type == "system" && in.Subtype == "session_writes_lost" {
		return r.writesLost(in)
	}
	if in.Type == "work_stopped" {
		if reply := r.workReplies[in.RequestID]; reply != nil {
			select {
			case reply <- in.OK:
			default:
			}
		}
		return nil
	}
	if in.Type == "usage_result" {
		if reply := r.usageReplies[in.RequestID]; reply != nil {
			select {
			case reply <- in.QuotaUsage:
			default:
			}
		}
		return nil
	}
	if in.Type == "rate_limit_event" {
		if r.subscription && (r.ready.Account == nil || r.ready.Account.Mode != "api") {
			base := r.lastQuota
			if base == nil {
				plan := ""
				if r.ready.Account != nil {
					plan = r.ready.Account.Subscription
				}
				base = &domain.QuotaSnapshot{
					HarnessID: r.ready.HarnessID,
					Kind:      domain.QuotaKindClaude,
					PlanType:  plan,
				}
			}
			if updated, ok := applyClaudeRateLimitEvent(base, in.RateLimit, r.overageIncludedName, time.Now().UTC()); ok {
				cloned := updated.Clone()
				r.lastQuota = &cloned
				if err := r.emit(domain.Event{Type: "quota.updated", Quota: &updated}); err != nil {
					return err
				}
			}
		}
		if t != nil && t.ownsFrame(in) && in.RateLimit.Status == "rejected" {
			t.limit = &domain.UsageLimit{}
			if in.RateLimit.ResetsAt > 0 {
				reset := time.Unix(in.RateLimit.ResetsAt, 0).UTC()
				t.limit.ResetAt = &reset
			}
		}
		return nil
	}
	if in.Type == "system" && in.TaskID != "" {
		return r.observeWork(t, in)
	}
	if in.ParentToolUseID != "" || in.AgentID != "" && (in.Type == "user" || in.Type == "assistant" || in.Type == "stream_event") {
		return r.observeWorkItem(in)
	}
	if isEmptyTaskNotificationSuccess(in) {
		return nil
	}
	if in.Origin.Kind == "task-notification" {
		if in.Type == "user" {
			if t == nil && !r.title {
				return r.beginWorkContinuation(in)
			}
			return nil
		}
		if t == nil && !r.title && (in.Type == "result" || isWorkContinuationStart(in)) {
			if err := r.beginWorkContinuation(in); err != nil {
				return err
			}
			t = r.turn
		} else if t == nil || !t.ownsFrame(in) {
			return nil
		}
	}
	if in.Type == "mcp_status" {
		r.mcp = make(map[string]mcpObservation)
		r.mcpRevision = in.MCPRevision
		for _, status := range in.Servers {
			r.mcp[status.Name] = status
		}
		return nil
	}
	if in.Type == "approval" {
		// This callback can also belong to queued or delegated work. It
		// does not identify the user input that started the current turn.
		return r.openApproval(t, in)
	}
	if in.Type == "approval_cancelled" || in.Type == "approval_applied" {
		for _, p := range r.approvals {
			if p.native == in.RequestID {
				if in.Type == "approval_cancelled" {
					return r.invalidateApproval(p)
				}
				if p.receipt != nil {
					return r.resolve(p)
				}
				return nil
			}
		}
		return nil
	}
	if in.Type == "context_usage" {
		// The SDK can answer after the result was streamed. Ignore older
		// results after another turn starts so the meter can't move backward.
		if t == nil && in.UUID != "" && in.UUID == r.lastResult.nativeID {
			if in.UsedTokens != nil && *in.UsedTokens < 0 {
				in.UsedTokens = nil
			}
			if in.LimitTokens != nil && *in.LimitTokens <= 0 {
				in.LimitTokens = nil
			}
			if in.UsedTokens != nil || in.LimitTokens != nil {
				return r.emit(domain.Event{Type: "context.usage", ContextUsage: &domain.ContextUsage{
					TurnID: r.lastResult.turnID, UsedTokens: in.UsedTokens, LimitTokens: in.LimitTokens, UpdatedAt: time.Now().UTC(),
				}})
			}
		}
		return nil
	}
	if t == nil && !r.title && len(r.pendingWork) > 0 && isWorkContinuationStart(in) {
		if err := r.beginWorkContinuation(in); err != nil {
			return err
		}
		t = r.turn
	}
	if in.Type == "user" && !in.IsReplay || in.Type == "assistant" {
		if err := r.observeToolResults(t, in); err != nil {
			return err
		}
	}
	if t == nil || !t.ownsFrame(in) {
		return nil
	}
	if err := r.observeSteers(t, in); err != nil {
		return err
	}
	if r.turn != t {
		return nil
	}
	switch in.Type {
	case "interrupt_applied":
		if t.stopping && in.UUID == t.uuid {
			t.interrupted = true
		}
	case "command_lifecycle":
		if in.CommandUUID == t.uuid && in.State == "started" {
			r.confirm(t, nil)
		}
	case "input_refused":
		if in.UUID == t.uuid {
			t.operation = ""
			switch in.Reason {
			case "skill_not_loaded", "goal_tool_unavailable", "model_restore_failed":
				t.errorCode = in.Reason
			default:
				t.errorCode = "skill_not_loaded"
				if t.goal != nil {
					t.errorCode = "goal_tool_unavailable"
				}
			}
			r.confirm(t, &harness.DeliveryError{Message: claudeFailure(t.errorCode)})
			return r.processFrame(frame{Type: "result", IsError: true})
		}
	case "system":
		switch in.Subtype {
		case "model_refusal_fallback", "informational":
			return r.systemNotice(t, in)
		case "permission_denied":
			if in.ToolUseID != "" {
				if t.denials == nil {
					t.denials = make(map[string]string)
				}
				t.denials[in.ToolUseID] = in.DenialMessage
			}
		case "local_command_output":
			return r.replyText(t, "local:"+in.UUID, in.CommandOutput)
		case "compact_boundary":
			if t.turn.Presentation == "compaction" {
				t.compacted = true
				return nil
			}
			id := t.turn.ID + ":compact:" + in.UUID
			if _, exists := t.items[id]; !exists {
				notice := &domain.SystemNotice{Category: "compaction", Level: "info", Title: "上下文已压缩"}
				if in.CompactMetadata != nil {
					notice.Trigger = boundedText(in.CompactMetadata.Trigger, 64)
					notice.BeforeTokens = in.CompactMetadata.PreTokens
					notice.AfterTokens = in.CompactMetadata.PostTokens
				}
				return r.item(t, domain.Item{ID: id, TurnID: t.turn.ID, Kind: "activity",
					Presentation: "compaction", Name: "上下文已压缩", Status: "completed", Final: true, SystemNotice: notice}, false)
			}
		case "api_retry":
			var retryAt *time.Time
			if in.RetryDelayMS > 0 {
				at := time.Now().UTC().Add(time.Duration(in.RetryDelayMS) * time.Millisecond)
				retryAt = &at
			}
			t.turn.Retry = &domain.TurnRetry{
				Attempt:     in.RetryAttempt,
				MaxAttempts: in.MaxRetries,
				DelayMS:     in.RetryDelayMS,
				RetryAt:     retryAt,
				Reason:      boundedText(r.redact(in.Reason), 512),
			}
			turnSnapshot := t.turn
			return r.emit(domain.Event{Type: "turn", Turn: &turnSnapshot})
		}
	case "user":
		if in.UUID == t.uuid && in.IsReplay {
			r.confirm(t, nil)
		}
		if !in.IsReplay && hasToolResult(in.Message.Content) {
			r.pendingWork = nil
		}
	case "stream_event":
		r.confirm(t, nil)
		if t.turn.Presentation == "compaction" {
			return nil
		}
		switch in.Event.Type {
		case "message_start":
			t.messageID = in.Event.Message.ID
		case "message_stop":
			t.messageID = ""
		case "content_block_start":
			if t.messageID == "" {
				return nil
			}
			return r.block(t, t.messageID, in.Event.Index, in.Event.ContentBlock, false)
		case "content_block_delta":
			if t.messageID == "" {
				return nil
			}
			id := blockID(t, t.messageID, in.Event.Index)
			item, ok := t.items[id]
			if !ok || item.Final || item.Truncated {
				return nil
			}
			if delta := in.Event.Delta.Type; delta != "text_delta" && delta != "thinking_delta" {
				return nil
			}
			if t.pendingDeltaID != "" && t.pendingDeltaID != id {
				if err := r.flushPendingDeltaLocked(t); err != nil {
					return err
				}
			}
			if t.itemBuilders == nil {
				t.itemBuilders = make(map[string]*strings.Builder)
			}
			b := t.itemBuilders[id]
			if b == nil {
				b = &strings.Builder{}
				b.WriteString(item.Text)
				t.itemBuilders[id] = b
			}
			b.WriteString(in.Event.Delta.Text)
			b.WriteString(in.Event.Delta.Thinking)
			t.pendingDeltaID = id
			if t.deltaTimer == nil {
				var timer *time.Timer
				timer = time.AfterFunc(claudeDeltaCoalesceWindow, func() {
					r.mu.Lock()
					defer r.mu.Unlock()
					if r.turn != t || t.deltaTimer != timer || r.closing {
						return
					}
					if err := r.flushPendingDeltaLocked(t); err != nil {
						r.flushErr = err
						r.closing = true
						if input := r.input; input != nil {
							go func() { _ = input.Close() }()
						}
					}
				})
				t.deltaTimer = timer
			}
			return nil
		}
	case "assistant":
		r.confirm(t, nil)
		var code string
		if json.Unmarshal(in.ErrorCode, &code) == nil && code != "" {
			t.errorCode = code
			return nil // Provider error content may include private configuration.
		}
		t.errorCode = ""
		if in.MessageModel != "" {
			t.model = boundedText(in.MessageModel, 128)
		}
		if t.turn.Presentation == "compaction" {
			return nil
		}
		// Claude Code delivers completed blocks in separate assistant frames
		// with the same message ID. Their indexes continue across those frames.
		message := in.Message.ID
		index := t.assistantNext[message]
		for _, block := range in.Message.Content {
			if err := r.block(t, message, index, block, true); err != nil {
				return err
			}
			index++
		}
		if t.assistantNext == nil {
			t.assistantNext = make(map[string]int)
		}
		t.assistantNext[message] = index
	case "result":
		if err := r.flushPendingDeltaLocked(t); err != nil {
			return err
		}
		r.confirm(t, nil)
		t.interrupted = t.interrupted || in.TerminalReason == "aborted_tools" || in.TerminalReason == "aborted_streaming"
		if len(t.pendingSteer) > 0 && !t.interrupted {
			held := in
			t.heldResult = &held
			r.watchSteerDisposition(t, &held)
			return nil
		}
		r.finishSteers(t)
		if err := r.settlePermissionDenials(t, in); err != nil {
			return err
		}
		for _, p := range r.approvals {
			if p.agent == "" && p.request.TurnID == t.turn.ID {
				if err := r.invalidateApproval(p); err != nil {
					return err
				}
			}
		}
		for _, item := range t.items {
			if !item.Final {
				item.Final = true
				if t.interrupted {
					item.Status = "interrupted"
				} else if item.Kind == "tool" {
					item.Status = "unknown"
				} else {
					item.Status = "completed"
				}
				if err := r.item(t, item, false); err != nil {
					return err
				}
			}
		}
		now := time.Now().UTC()
		duration := now.Sub(*t.turn.StartedAt).Milliseconds()
		terminal := t.turn
		terminal.Retry = nil
		if t.model != "" {
			terminal.Model = t.model
		}
		if in.TotalCostUSD != nil && *in.TotalCostUSD >= 0 {
			cost := *in.TotalCostUSD
			terminal.CostUSD = &cost
		}
		terminal.CompletedAt, terminal.DurationMS = &now, &duration
		accumulateUsage(&t.segmentUsage, in.Usage)
		if t.segmentUsage != nil {
			// Anthropic API reports uncached input separately from cache read
			// and cache creation tokens (while output_tokens already includes
			// thinking). Normalize to the Codex convention where InputTokens is
			// total input.
			totalInput := t.segmentUsage.Input + t.segmentUsage.CacheRead + t.segmentUsage.CacheWrite
			output, cached := t.segmentUsage.Output, t.segmentUsage.CacheRead
			terminal.InputTokens, terminal.OutputTokens, terminal.CachedInputTokens = &totalInput, &output, &cached
			if t.segmentUsage.CacheWrite > 0 {
				cw := t.segmentUsage.CacheWrite
				terminal.CacheWriteTokens = &cw
			}
		}
		terminal.Status = domain.ExecutionCompleted
		failure := terminalFailure(in, t.errorCode)
		if t.interrupted {
			terminal.Status = domain.ExecutionInterrupted
		} else if in.IsError || in.Subtype != "success" || failure != "" {
			terminal.Status, terminal.Error = domain.ExecutionFailed, claudeFailure(failure)
			if failure == "authentication_failed" && in.APIErrorStatus == 403 {
				if detail := strings.TrimSpace(r.redact(in.ResultText)); detail != "" {
					terminal.Error = boundedText(detail, 512)
				}
			}
			if failure != "" || in.APIErrorStatus > 0 {
				code := failure
				if in.APIErrorStatus > 0 && !r.title {
					code = fmt.Sprintf("%d", in.APIErrorStatus)
				}
				class := claudeFailureClass(failure)
				if failure == "authentication_failed" && in.APIErrorStatus == 403 {
					class = "error"
				}
				terminal.Failure = &domain.TurnFailure{
					Class: class,
					Code:  code,
				}
			}
			if failure == "rate_limit" || in.APIErrorStatus == 0 && t.errorCode == "" && t.limit != nil {
				terminal.Error = claudeFailure("rate_limit")
				terminal.UsageLimit = t.limit
				if terminal.UsageLimit == nil {
					terminal.UsageLimit = &domain.UsageLimit{}
				}
			}
		}
		if terminal.Status == domain.ExecutionCompleted && in.LocalCommand != "compact" && !t.hasReply() {
			if err := r.replyText(t, "result:"+in.UUID, in.ResultText); err != nil {
				return err
			}
		}
		if terminal.Presentation == "compaction" {
			if terminal.Status == domain.ExecutionCompleted && !t.compacted {
				terminal.Status, terminal.Error = domain.ExecutionFailed, "Claude Code 未确认上下文已压缩"
			}
			if err := r.compactionActivity(t, terminal.Status); err != nil {
				return err
			}
		}
		r.lastResult = completedResult{nativeID: in.UUID, turnID: t.turn.ID,
			canSuggest: !r.title && !t.noSuggestions && !t.workContinuation && !t.plan && t.goal == nil && terminal.Status == domain.ExecutionCompleted}
		r.recordReceipt(t.operation, terminal)
		for _, operation := range t.acceptedSteer {
			r.recordReceipt(operation, terminal)
		}
		r.rememberUnsettledTools(t)
		if terminal.Status == domain.ExecutionInterrupted {
			r.pendingWork = nil
		}
		r.turn = nil
		return r.emit(domain.Event{Type: "turn", Turn: &terminal, GoalProgress: t.goal})
	}
	return nil
}

func claudeFailure(code string) string {
	switch code {
	case "authentication_failed", "oauth_org_not_allowed", "cloud_credential_error":
		return "Claude Code 模型服务认证失败，请检查设备上的 Profile"
	case "account_on_hold", "billing_error":
		return "Claude Code 模型服务账号或账单不可用"
	case "rate_limit":
		return "Claude Code 已达到模型服务的用量限制"
	case "overloaded", "server_error":
		return "Claude Code 模型服务暂时不可用"
	case "model_not_found":
		return "Claude Code 找不到该 Profile 选择的模型"
	case "max_output_tokens":
		return "Claude Code 回复达到了模型的输出长度限制"
	case "skill_not_loaded":
		return "Claude Code 未加载所选 Skill"
	case "model_restore_failed":
		return "Claude Code 无法切换到所选模型，消息未发送"
	case "goal_tool_unavailable":
		return "Claude Code 未加载目标进度工具"
	default:
		return "Claude Code 未能完成本轮，请检查模型服务或设备设置"
	}
}

func claudeFailureClass(code string) string {
	switch code {
	case "rate_limit":
		return "rate_limit"
	case "prompt_too_long", "max_output_tokens":
		return "context_window"
	case "authentication_failed", "account_on_hold", "billing_error":
		return "auth"
	case "overloaded", "server_error", "api_error":
		return "network"
	default:
		return "error"
	}
}

func blockID(t *activeTurn, message string, index int) string {
	return fmt.Sprintf("%s:%s:%d", t.turn.ID, message, index)
}
func (r *runtime) block(t *activeTurn, message string, index int, c content, final bool) error {
	id := blockID(t, message, index)
	item := domain.Item{ID: id, TurnID: t.turn.ID, Status: "running", Final: final}
	switch c.Type {
	case "text":
		item.Kind, item.Text = "assistant", c.Text
	case "thinking":
		item.Kind, item.Presentation, item.Text = "reasoning", "reasoning", c.Thinking
	case "tool_use":
		if isChecklistTool(c.Name) {
			if !final {
				return nil
			}
			if c.Name == "TodoWrite" {
				return r.publishTodoWrite(t, c.Input)
			}
			r.rememberTaskCall(c.ID, t.turn.ID, c.Name, c.Input)
			return nil
		}
		if t.items[id].Final {
			return nil
		}
		item.Presentation = sdkToolPresentation(c.Name)
		if c.Name == "ExitPlanMode" && final {
			if err := r.publishPlan(t, c.ID, c.Input); err != nil {
				return err
			}
		}
		if c.ID != "" {
			t.tools[c.ID] = id
		}
		item.Kind, item.Name, item.Final = "tool", c.Name, false
		if len(c.Input) > 0 {
			item.Text = boundedText(string(c.Input), 8<<10)
			item.Truncated = len(item.Text) != len(c.Input)
		}
	default:
		return nil
	}
	if item.Final {
		item.Status = "completed"
	}
	_, exists := t.items[id]
	return r.item(t, item, !exists)
}
func (r *runtime) item(t *activeTurn, item domain.Item, start bool) error {
	if err := r.flushPendingDeltaLocked(t); err != nil {
		return err
	}
	delete(t.itemBuilders, item.ID)
	item = limitReplyText(r.redactItem(item))
	t.items[item.ID] = item
	return r.emitDirect(domain.Event{Type: "item.upsert", Item: &item, ActivityStart: start})
}

// Each upsert is its own journal record. Leave room for JSON escaping and
// envelope overhead even when the provider returns a complete block at once.
func limitReplyText(item domain.Item) domain.Item {
	if item.Kind == "assistant" || item.Kind == "reasoning" {
		text := domain.ClipDisplayText(item.Text, 160<<10)
		item.Text, item.Truncated = text, item.Truncated || text != item.Text
	}
	return item
}

func (r *runtime) redactItem(item domain.Item) domain.Item {
	if r.config.Key != "" {
		item.Text, item.Name = r.redact(item.Text), r.redact(item.Name)
		for i := range item.Files {
			item.Files[i].Path = r.redact(item.Files[i].Path)
			item.Files[i].Patch = r.redact(item.Files[i].Patch)
		}
		for i := range item.Parts {
			item.Parts[i].Text, item.Parts[i].Label = r.redact(item.Parts[i].Text), r.redact(item.Parts[i].Label)
		}
	}
	return item
}

var _ harness.Runtime = (*runtime)(nil)
var _ harness.DeferredInputRuntime = (*runtime)(nil)
