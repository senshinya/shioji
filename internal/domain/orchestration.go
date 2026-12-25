package domain

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"
)

const (
	DefaultOrchestrationMaxDepth       = 2
	MinOrchestrationMaxDepth           = 1
	MaxOrchestrationMaxDepth           = 4
	DefaultOrchestrationMaxFanout      = 6
	MinOrchestrationMaxFanout          = 1
	MaxOrchestrationMaxFanout          = 16
	DefaultOrchestrationCircuitBreaker = 3
	MinOrchestrationCircuitBreaker     = 1
	MaxOrchestrationCircuitBreaker     = 10
	DefaultCoalesceQuietMS             = 2000
	DefaultCoalesceMaxMS               = 8000
	MaxOrchestrationSystemPromptBytes  = 16 << 10
	MaxOrchestrationUsageNotesBytes    = 1024
)

// DelegationIsolation defines how a delegated child shares or isolates files.
const (
	IsolationWorktree = "worktree"
	IsolationShared   = "shared"
)

// DelegatedChildState tracks an orchestrated child session's projected status.
const (
	DelegatedStateStarting      = "starting"
	DelegatedStateRunning       = "running"
	DelegatedStateWaiting       = "waiting"
	DelegatedStateApproval      = "approval"
	DelegatedStateCompleted     = "completed"
	DelegatedStateFailed        = "failed"
	DelegatedStateStopped       = "stopped"
	DelegatedStateCircuitBroken = "circuit_broken"
	DelegatedStateUnknown       = "unknown"
)

// RemoteSessionRef identifies a session authoritatively owned by another device.
type RemoteSessionRef struct {
	DeviceID    string `json:"deviceId"`
	SessionID   string `json:"sessionId"`
	WorkspaceID string `json:"workspaceId,omitempty"`
}

// SessionLineage records parent-child orchestration ownership on a real Session.
// DetachedFrom preserves historical provenance after an explicit human Detach.
type SessionLineage struct {
	ParentSessionID string            `json:"parentSessionId,omitempty"`
	RootSessionID   string            `json:"rootSessionId,omitempty"`
	Depth           int               `json:"depth"`
	DetachedFrom    string            `json:"detachedFrom,omitempty"`
	RemoteParent    *RemoteSessionRef `json:"remoteParent,omitempty"`
}

func (l *SessionLineage) IsDelegated() bool {
	return l != nil && (l.ParentSessionID != "" || l.RemoteParent != nil)
}

// DelegatedChild is a worker-maintained projection of one orchestrated child
// session (local or single-hop remote). For remote children, this is a read-only
// mirror; mutations and approvals always route directly to the target device.
type DelegatedChild struct {
	TaskID              string     `json:"taskId,omitempty"`
	CancelRequested     bool       `json:"cancelRequested,omitempty"`
	ID                  string     `json:"id"` // stable dispatch/link ID
	ParentSessionID     string     `json:"parentSessionId"`
	ParentTurnID        string     `json:"parentTurnId,omitempty"`
	RootSessionID       string     `json:"rootSessionId"`
	Depth               int        `json:"depth"`
	DeviceID            string     `json:"deviceId"` // owning device ID
	DeviceName          string     `json:"deviceName,omitempty"`
	Remote              bool       `json:"remote,omitempty"`
	WorkspaceID         string     `json:"workspaceId"`
	WorkspaceName       string     `json:"workspaceName,omitempty"`
	SessionID           string     `json:"sessionId"`
	Title               string     `json:"title"`
	HarnessID           string     `json:"harnessId"`
	ProfileID           string     `json:"profileId,omitempty"`
	Model               string     `json:"model,omitempty"`
	Branch              string     `json:"branch,omitempty"`
	WorktreePath        string     `json:"worktreePath,omitempty"`
	Isolation           string     `json:"isolation"` // worktree or shared
	Permission          string     `json:"permission"`
	State               string     `json:"state"`
	Phase               string     `json:"phase,omitempty"`
	Latest              string     `json:"latest,omitempty"`
	PendingRequestCount int        `json:"pendingRequestCount,omitempty"`
	ConsecutiveFailures int        `json:"consecutiveFailures,omitempty"`
	CircuitBroken       bool       `json:"circuitBroken,omitempty"`
	Detached            bool       `json:"detached,omitempty"`
	Cleared             bool       `json:"cleared,omitempty"`
	AddedLines          int        `json:"addedLines,omitempty"`
	DeletedLines        int        `json:"deletedLines,omitempty"`
	LastConfirmedAt     *time.Time `json:"lastConfirmedAt,omitempty"`
	StartedAt           time.Time  `json:"startedAt"`
	UpdatedAt           time.Time  `json:"updatedAt"`
	CompletedAt         *time.Time `json:"completedAt,omitempty"`
	Revision            int64      `json:"revision"`
}

func (c DelegatedChild) Active() bool {
	if c.Detached {
		return false
	}
	switch c.State {
	case DelegatedStateStarting, DelegatedStateRunning, DelegatedStateWaiting, DelegatedStateApproval:
		return true
	default:
		return false
	}
}

// DelegationWatch tracks one delegation attempt independently of the parent
// process. State follows execution, Delivery follows the result notification.
// OperationID identifies the actual dispatch, including for queued submissions.
type DelegationWatch struct {
	RestorePrevious bool       `json:"restorePrevious,omitempty"`
	PreviousID      string     `json:"previousId,omitempty"`
	Independent     bool       `json:"independent,omitempty"`
	FollowupID      string     `json:"followupId,omitempty"` // stable parent command, independent of dispatch attempts
	Background      bool       `json:"background,omitempty"`
	OperationID     string     `json:"operationId,omitempty"`
	TurnID          string     `json:"turnId,omitempty"`
	ParentTurnID    string     `json:"parentTurnId,omitempty"`
	ResultRevision  int64      `json:"resultRevision,omitempty"`
	DeferUntilIdle  bool       `json:"deferUntilIdle,omitempty"` // Steer declined for this result revision
	Delivery        string     `json:"delivery,omitempty"`       // pending, claimed, acknowledged, delivered, disposed
	QueueID         string     `json:"queueId,omitempty"`
	ID              string     `json:"id"`
	ParentSessionID string     `json:"parentSessionId"`
	ChildSessionID  string     `json:"childSessionId"`
	ChildDeviceID   string     `json:"childDeviceId"`
	Remote          bool       `json:"remote,omitempty"`
	State           string     `json:"state"` // watching, interim, settled, cancelled
	PendingWork     string     `json:"pendingWork,omitempty"`
	LastInterimAt   *time.Time `json:"lastInterimAt,omitempty"`
	CreatedAt       time.Time  `json:"createdAt"`
	UpdatedAt       time.Time  `json:"updatedAt"`
}

// OrchestrationWakeupOperationPrefix identifies worker-synthesized parent
// auto-continuation submissions triggered after delegated children settle.
const OrchestrationWakeupOperationPrefix = "orch-wakeup-"

func IsDelegationSteer(op Operation) bool {
	return op.Kind == "steer" && strings.HasPrefix(op.ID, OrchestrationWakeupOperationPrefix)
}

// IsOrchestrationWakeupQueueItem reports whether a queued entry is an internal
// orchestration auto-continue wakeup rather than a user-authored queued prompt.
func IsOrchestrationWakeupQueueItem(item QueueItem) bool {
	return strings.HasPrefix(item.ID, OrchestrationWakeupOperationPrefix) ||
		strings.HasPrefix(item.Input.OperationID, OrchestrationWakeupOperationPrefix)
}

// DelegationGroup renders a compact parent transcript card for dispatched children.
type DelegationGroup struct {
	Children []DelegatedChild `json:"children"`
}

// DelegationReportEntry captures one child's status inside a coalesced wake-up.
type DelegationReportEntry struct {
	TaskID         string `json:"taskId,omitempty"`
	ParentTurnID   string `json:"parentTurnId,omitempty"`
	ChildSessionID string `json:"childSessionId"`
	DeviceID       string `json:"deviceId"`
	DeviceName     string `json:"deviceName,omitempty"`
	Remote         bool   `json:"remote,omitempty"`
	Title          string `json:"title"`
	HarnessID      string `json:"harnessId,omitempty"`
	Branch         string `json:"branch,omitempty"`
	State          string `json:"state"` // completed, failed, interim, stopped, circuit_broken
	PendingWork    string `json:"pendingWork,omitempty"`
	AddedLines     int    `json:"addedLines,omitempty"`
	DeletedLines   int    `json:"deletedLines,omitempty"`
	Summary        string `json:"summary,omitempty"`
}

// DelegationBatchReport is a structured parent transcript item delivered after
// the 2s quiet / 8s max coalescing window (never smuggled inside XML prose).
type DelegationBatchReport struct {
	CoalesceWindowMS int                     `json:"coalesceWindowMs"`
	WakesParent      bool                    `json:"wakesParent,omitempty"`
	Events           []DelegationReportEntry `json:"events"`
}

// OrchestrationPeerGrant explicitly pairs one remote device for single-hop
// outbound delegation from this device's worker. Remote workers never inherit
// a client's connection list and cannot hop a second time (B -> C denied).
type OrchestrationPeerGrant struct {
	DeviceID           string    `json:"deviceId"`
	Name               string    `json:"name"`
	Address            string    `json:"address,omitempty"`
	Transport          string    `json:"transport,omitempty"` // ssh or tailnet
	HostKeyFingerprint string    `json:"hostKeyFingerprint,omitempty"`
	AllowedWorkspaces  []string  `json:"allowedWorkspaces,omitempty"`
	Enabled            bool      `json:"enabled"`
	AddedAt            time.Time `json:"addedAt,omitempty"`
}

// OrchestrationPolicy holds host-owned orchestration guardrails and peer grants.
// Only human desktop/device settings may modify it; agents can never mutate it.
type OrchestrationPolicy struct {
	MaxDepth            int                      `json:"maxDepth"`
	MaxFanout           int                      `json:"maxFanout"`
	CircuitBreakerLimit int                      `json:"circuitBreakerLimit"`
	CoalesceQuietMS     int                      `json:"coalesceQuietMs"`
	CoalesceMaxMS       int                      `json:"coalesceMaxMs"`
	Peers               []OrchestrationPeerGrant `json:"peers,omitempty"`
	Revision            int64                    `json:"revision"`
}

func DefaultOrchestrationPolicy() OrchestrationPolicy {
	return OrchestrationPolicy{
		MaxDepth:            DefaultOrchestrationMaxDepth,
		MaxFanout:           DefaultOrchestrationMaxFanout,
		CircuitBreakerLimit: DefaultOrchestrationCircuitBreaker,
		CoalesceQuietMS:     DefaultCoalesceQuietMS,
		CoalesceMaxMS:       DefaultCoalesceMaxMS,
	}
}

func (p OrchestrationPolicy) Normalized() OrchestrationPolicy {
	out := p
	if out.MaxDepth == 0 {
		out.MaxDepth = DefaultOrchestrationMaxDepth
	}
	if out.MaxFanout == 0 {
		out.MaxFanout = DefaultOrchestrationMaxFanout
	}
	if out.CircuitBreakerLimit == 0 {
		out.CircuitBreakerLimit = DefaultOrchestrationCircuitBreaker
	}
	if out.CoalesceQuietMS == 0 {
		out.CoalesceQuietMS = DefaultCoalesceQuietMS
	}
	if out.CoalesceMaxMS == 0 {
		out.CoalesceMaxMS = DefaultCoalesceMaxMS
	}
	return out
}

func (p OrchestrationPolicy) Validate() error {
	if p.MaxDepth < MinOrchestrationMaxDepth || p.MaxDepth > MaxOrchestrationMaxDepth {
		return errors.New("编排嵌套深度上限必须在 1 到 4 之间")
	}
	if p.MaxFanout < MinOrchestrationMaxFanout || p.MaxFanout > MaxOrchestrationMaxFanout {
		return errors.New("单父并发子会话上限必须在 1 到 16 之间")
	}
	if p.CircuitBreakerLimit < MinOrchestrationCircuitBreaker || p.CircuitBreakerLimit > MaxOrchestrationCircuitBreaker {
		return errors.New("连续失败熔断次数必须在 1 到 10 之间")
	}
	if p.CoalesceQuietMS < 200 || p.CoalesceQuietMS > 30000 {
		return errors.New("合批静默窗口必须在 200ms 到 30000ms 之间")
	}
	if p.CoalesceMaxMS < p.CoalesceQuietMS || p.CoalesceMaxMS > 60000 {
		return errors.New("合批最大等待时间无效")
	}
	seen := map[string]bool{}
	for _, peer := range p.Peers {
		id := strings.TrimSpace(peer.DeviceID)
		if id == "" || len(id) > 128 {
			return errors.New("对等编排设备标识无效")
		}
		if seen[id] {
			return errors.New("存在重复的对等编排设备配置")
		}
		seen[id] = true
	}
	return nil
}

// PermissionRank maps canonical Shioji permission IDs to an explicit ceiling
// rank. Unknown or harness-private permission IDs return ok=false so callers
// never silently treat an unclassified mode as safe.
func PermissionRank(permission string) (int, bool) {
	switch strings.TrimSpace(strings.ToLower(permission)) {
	case "read-only":
		return 0, true
	case "plan":
		return 0, true
	case "default":
		return 1, true
	case "auto-approve":
		return 2, true
	case "yolo":
		return 3, true
	default:
		return -1, false
	}
}

// ValidateDelegatedPermission enforces Shioji's non-total heterogeneous
// permission ceiling:
//  1. The target harness MUST explicitly declare support for requestedPermission
//     (e.g., if a read-only parent targets a harness without read-only support,
//     delegation is rejected rather than silently relaxed to default).
//  2. requestedPermission's rank MUST NOT exceed parentPermission's rank.
func ValidateDelegatedPermission(parentPermission, requestedPermission string, targetSupported []string) (string, error) {
	parentRank, ok := PermissionRank(parentPermission)
	if !ok {
		return "", errors.New("父会话权限等级无法识别，拒绝委派")
	}
	req := strings.TrimSpace(requestedPermission)
	if req == "" {
		req = parentPermission
	}
	reqRank, ok := PermissionRank(req)
	if !ok {
		return "", errors.New("目标子会话权限等级无效")
	}
	if reqRank > parentRank {
		return "", errors.New("permission_escalation_denied: 子会话权限不能高于父会话上限")
	}
	if len(targetSupported) > 0 && !slices.Contains(targetSupported, req) {
		return "", errors.New("permission_unsupported: 目标 Agent 不支持所请求的权限等级，严禁静默放宽")
	}
	return req, nil
}

// OrchestrationDeviceSummary describes one local or explicitly paired device
// visible to orch_devices.
type OrchestrationDeviceSummary struct {
	DeviceID          string   `json:"deviceId"`
	Name              string   `json:"name"`
	Local             bool     `json:"local,omitempty"`
	Reachable         bool     `json:"reachable"`
	Transport         string   `json:"transport,omitempty"`
	AllowedWorkspaces []string `json:"allowedWorkspaces,omitempty"`
}

// OrchestrationRuntimeSummary describes one ready Harness/Profile returned by
// orch_runtimes, including optional human-authored UsageNotes for delegation.
type OrchestrationRuntimeSummary struct {
	DeviceID     string              `json:"deviceId"`
	HarnessID    string              `json:"harnessId"`
	ProfileID    string              `json:"profileId,omitempty"`
	Name         string              `json:"name"`
	Ready        bool                `json:"ready"`
	DefaultModel string              `json:"defaultModel,omitempty"`
	Permissions  []string            `json:"permissions,omitempty"`
	Capabilities HarnessCapabilities `json:"capabilities"`
	UsageNotes   string              `json:"usageNotes,omitempty"`
	SystemPrompt string              `json:"systemPrompt,omitempty"`
}

// OrchestrationDelegateInput starts an asynchronous orchestrated child session.
type OrchestrationDelegateInput struct {
	ClientOperationID string `json:"clientOperationId"`
	ParentSessionID   string `json:"parentSessionId,omitempty"` // bound server-side for agents
	DeviceID          string `json:"deviceId,omitempty"`        // empty = owning device
	WorkspaceID       string `json:"workspaceId,omitempty"`     // empty = parent's workspace
	Title             string `json:"title"`
	HarnessID         string `json:"harnessId,omitempty"`
	ProfileID         string `json:"profileId,omitempty"`
	Model             string `json:"model,omitempty"`
	Effort            string `json:"effort,omitempty"`
	Isolation         string `json:"isolation,omitempty"` // default: worktree for write, shared for read-only
	Permission        string `json:"permission,omitempty"`
	Prompt            string `json:"prompt"`
}

type OrchestrationDelegateResult struct {
	Child      DelegatedChild `json:"child"`
	Idempotent bool           `json:"idempotent,omitempty"`
}

type OrchestrationSendInput struct {
	TaskID            string `json:"taskId,omitempty"`
	ClientOperationID string `json:"clientOperationId,omitempty"`
	ParentSessionID   string `json:"parentSessionId,omitempty"`
	ChildSessionID    string `json:"childSessionId"`
	DeviceID          string `json:"deviceId,omitempty"`
	Mode              string `json:"mode,omitempty"` // steer or queue (default steer)
	Text              string `json:"text"`
}

// Delivery describes this message, never the execution state of the whole child.
// A confirmed handoff does not prove that the model read the message.
type OrchestrationSendResult struct {
	TaskID         string `json:"taskId,omitempty"`
	OK             bool   `json:"ok"`
	OperationID    string `json:"operationId"`
	ChildSessionID string `json:"childSessionId"`
	Delivery       string `json:"delivery"` // started, queued, steering, steered, rejected, indeterminate
	TurnID         string `json:"turnId,omitempty"`
	ReadStatus     string `json:"readStatus"` // unknown or notSent
}

type DelegationProgress struct {
	WorkState        string                   `json:"workState"`
	PendingChildren  int                      `json:"pendingChildren"`
	PendingQuestions int                      `json:"pendingQuestions"`
	PendingApprovals int                      `json:"pendingApprovals"`
	Followup         *OrchestrationSendResult `json:"followup,omitempty"`
	TurnID           string                   `json:"turnId,omitempty"`
	TurnStatus       ExecutionState           `json:"turnStatus,omitempty"`
	LastActivityAt   *time.Time               `json:"lastActivityAt,omitempty"`
	QueuedCount      int                      `json:"queuedCount"`
	QueuePaused      bool                     `json:"queuePaused,omitempty"`
	ToolCount        int                      `json:"toolCount"`
	RunningTools     int                      `json:"runningTools"`
	RecentTools      []DelegationToolActivity `json:"recentTools,omitempty"`
}

type DelegationToolActivity struct {
	Name       string     `json:"name"`
	Status     string     `json:"status"`
	ObservedAt *time.Time `json:"observedAt,omitempty"`
}

type OrchestrationInspectQuery struct {
	WaitMS          int    `json:"waitMs,omitempty"`
	Activity        bool   `json:"activity,omitempty"`
	MessageRef      string `json:"messageRef,omitempty"`
	ResultRef       string `json:"resultRef,omitempty"`
	ParentSessionID string `json:"parentSessionId,omitempty"`
	ChildSessionID  string `json:"childSessionId,omitempty"`
	DeviceID        string `json:"deviceId,omitempty"`
	MaxBytes        int    `json:"maxBytes,omitempty"`
	Cursor          string `json:"cursor,omitempty"`
}

type OrchestrationInspectResult struct {
	WaitTimedOut   bool                `json:"waitTimedOut,omitempty"`
	Progress       *DelegationProgress `json:"progress,omitempty"`
	Children       []DelegatedChild    `json:"children"`
	Detail         string              `json:"detail,omitempty"`
	RemainingBytes int                 `json:"remainingBytes,omitempty"`
	NextCursor     string              `json:"nextCursor,omitempty"`
}

type OrchestrationStopInput struct {
	TaskID          string `json:"taskId,omitempty"`
	ParentSessionID string `json:"parentSessionId,omitempty"`
	ChildSessionID  string `json:"childSessionId,omitempty"` // empty with Cascade=true stops all children
	DeviceID        string `json:"deviceId,omitempty"`
	Cascade         bool   `json:"cascade,omitempty"`
}

type OrchestrationStopResult struct {
	CancelRequested []string          `json:"cancelRequested,omitempty"`
	Unconfirmed     map[string]string `json:"unconfirmed,omitempty"`
	Stopped         []string          `json:"stopped"`
}

// OrchestrationReportInput lets a child proactively emit a structured progress
// milestone or interim note to its parent's DelegationWatch without blocking.
type OrchestrationReportInput struct {
	SessionID   string `json:"sessionId,omitempty"` // bound server-side
	Kind        string `json:"kind,omitempty"`      // progress, interim, completed, blocked
	Summary     string `json:"summary"`
	PendingWork string `json:"pendingWork,omitempty"`
}

// OrchestrationDetachInput is strictly human-initiated (never exposed to agents).
type OrchestrationDetachInput struct {
	SessionID string `json:"sessionId"`
	Revision  int64  `json:"revision"`
}

// OrchestrationResetBreakerInput resets a circuit-broken child so a human can retry.
type OrchestrationResetBreakerInput struct {
	ParentSessionID string `json:"parentSessionId"`
	ChildSessionID  string `json:"childSessionId"`
	Abandon         bool   `json:"abandon,omitempty"`
}

// OrchestrationWorktreeActionInput merges or discards one same-repo child worktree.
type OrchestrationWorktreeActionInput struct {
	ParentSessionID string `json:"parentSessionId"`
	ChildSessionID  string `json:"childSessionId"`
	TargetBranch    string `json:"targetBranch,omitempty"` // default: parent's launch branch
	Strategy        string `json:"strategy,omitempty"`     // merge or cherry-pick
}

type OrchestrationWorktreeActionResult struct {
	ChildSessionID string `json:"childSessionId"`
	Branch         string `json:"branch,omitempty"`
	TargetBranch   string `json:"targetBranch,omitempty"`
	Commit         string `json:"commit,omitempty"`
	Cleaned        bool   `json:"cleaned,omitempty"`
	Message        string `json:"message,omitempty"`
}

// TeamSkillSaveInput creates, updates, or resets an in-app editable team
// orchestration Skill Markdown playbook (SKILL.md).
type TeamSkillSaveInput struct {
	CreateOnly   bool       `json:"createOnly,omitempty"`
	ExpectedPath string     `json:"expectedPath,omitempty"`
	Name         string     `json:"name"`
	Scope        SkillScope `json:"scope"`                 // user or project
	WorkspaceID  string     `json:"workspaceId,omitempty"` // required when Scope == project
	Content      string     `json:"content"`
	ResetDefault bool       `json:"resetDefault,omitempty"`
}

type TeamSkillDeleteInput struct {
	ExpectedPath string     `json:"expectedPath,omitempty"`
	Name         string     `json:"name"`
	Scope        SkillScope `json:"scope"`
	WorkspaceID  string     `json:"workspaceId,omitempty"`
}

// OrchestrationClearFinishedInput archives and clears settled, un-detached
// temporary child sessions whose worktrees pass Shioji's 3-guard safety check.
type OrchestrationClearFinishedInput struct {
	ParentSessionID string `json:"parentSessionId"`
}

type OrchestrationClearFinishedResult struct {
	Cleared []string `json:"cleared,omitempty"`
	Skipped []string `json:"skipped,omitempty"`
	Message string   `json:"message,omitempty"`
}

// OrchestrationController is the harness-neutral interface mounted behind
// localmcp.OrchestrationServer (the 7 agent-callable primitives).
// Human-only operations (Detach, SavePolicy, WorktreeMerge) are intentionally
// absent from this interface so models can never invoke them.
type OrchestrationController interface {
	ListDevices(ctx context.Context, callerSessionID string) ([]OrchestrationDeviceSummary, error)
	ListRuntimes(ctx context.Context, callerSessionID, deviceID string) ([]OrchestrationRuntimeSummary, error)
	Delegate(ctx context.Context, callerSessionID string, in OrchestrationDelegateInput) (OrchestrationDelegateResult, error)
	Send(ctx context.Context, callerSessionID string, in OrchestrationSendInput) (OrchestrationSendResult, error)
	Inspect(ctx context.Context, callerSessionID string, q OrchestrationInspectQuery) (OrchestrationInspectResult, error)
	Stop(ctx context.Context, callerSessionID string, in OrchestrationStopInput) (OrchestrationStopResult, error)
	Report(ctx context.Context, callerSessionID string, in OrchestrationReportInput) error
}
