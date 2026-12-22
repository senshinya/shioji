package protocol

import (
	"context"

	"shioji/internal/domain"
)

type OrchestrationPolicyInput struct {
	Policy domain.OrchestrationPolicy `json:"policy"`
}

type OrchestrationDevicesQuery struct {
	SessionID string `json:"sessionId,omitempty"`
}

type OrchestrationDevicesResult struct {
	Devices []domain.OrchestrationDeviceSummary `json:"devices"`
}

type OrchestrationRuntimesQuery struct {
	SessionID string `json:"sessionId,omitempty"`
	DeviceID  string `json:"deviceId,omitempty"`
}

type OrchestrationRuntimesResult struct {
	Runtimes []domain.OrchestrationRuntimeSummary `json:"runtimes"`
}

type ProfileMetadataInput struct {
	ID           string `json:"id"`
	SystemPrompt string `json:"systemPrompt"`
	UsageNotes   string `json:"usageNotes"`
}

func (c *Client) OrchestrationPolicy(ctx context.Context) (domain.OrchestrationPolicy, error) {
	var out domain.OrchestrationPolicy
	err := c.Call(ctx, "orchestration.policy.get", nil, &out)
	return out, err
}

func (c *Client) SaveOrchestrationPolicy(ctx context.Context, policy domain.OrchestrationPolicy) (domain.OrchestrationPolicy, error) {
	var out domain.OrchestrationPolicy
	err := c.Call(ctx, "orchestration.policy.save", OrchestrationPolicyInput{Policy: policy}, &out)
	return out, err
}

func (c *Client) OrchestrationDevices(ctx context.Context, sessionID string) ([]domain.OrchestrationDeviceSummary, error) {
	var out OrchestrationDevicesResult
	err := c.Call(ctx, "orchestration.devices", OrchestrationDevicesQuery{SessionID: sessionID}, &out)
	return out.Devices, err
}

func (c *Client) OrchestrationRuntimes(ctx context.Context, sessionID, deviceID string) ([]domain.OrchestrationRuntimeSummary, error) {
	var out OrchestrationRuntimesResult
	err := c.Call(ctx, "orchestration.runtimes", OrchestrationRuntimesQuery{SessionID: sessionID, DeviceID: deviceID}, &out)
	return out.Runtimes, err
}

func (c *Client) OrchestrationDelegate(ctx context.Context, in domain.OrchestrationDelegateInput) (domain.OrchestrationDelegateResult, error) {
	var out domain.OrchestrationDelegateResult
	err := c.Call(ctx, "orchestration.delegate", in, &out)
	return out, err
}

func (c *Client) OrchestrationSend(ctx context.Context, in domain.OrchestrationSendInput) error {
	_, err := c.OrchestrationSendReceipt(ctx, in)
	return err
}

func (c *Client) OrchestrationSendReceipt(ctx context.Context, in domain.OrchestrationSendInput) (domain.OrchestrationSendResult, error) {
	var out domain.OrchestrationSendResult
	err := c.Call(ctx, "orchestration.send", in, &out)
	return out, err
}

func (c *Client) OrchestrationInspect(ctx context.Context, q domain.OrchestrationInspectQuery) (domain.OrchestrationInspectResult, error) {
	var out domain.OrchestrationInspectResult
	err := c.Call(ctx, "orchestration.inspect", q, &out)
	return out, err
}

func (c *Client) OrchestrationStop(ctx context.Context, in domain.OrchestrationStopInput) (domain.OrchestrationStopResult, error) {
	var out domain.OrchestrationStopResult
	err := c.Call(ctx, "orchestration.stop", in, &out)
	return out, err
}

func (c *Client) OrchestrationReport(ctx context.Context, in domain.OrchestrationReportInput) error {
	return c.Call(ctx, "orchestration.report", in, nil)
}

func (c *Client) OrchestrationDetach(ctx context.Context, in domain.OrchestrationDetachInput) (domain.Session, error) {
	var out domain.Session
	err := c.Call(ctx, "orchestration.detach", in, &out)
	return out, err
}

func (c *Client) OrchestrationResetBreaker(ctx context.Context, in domain.OrchestrationResetBreakerInput) (domain.DelegatedChild, error) {
	var out domain.DelegatedChild
	err := c.Call(ctx, "orchestration.reset_breaker", in, &out)
	return out, err
}

func (c *Client) OrchestrationWorktreeMerge(ctx context.Context, in domain.OrchestrationWorktreeActionInput) (domain.OrchestrationWorktreeActionResult, error) {
	var out domain.OrchestrationWorktreeActionResult
	err := c.Call(ctx, "orchestration.worktree.merge", in, &out)
	return out, err
}

func (c *Client) OrchestrationWorktreeDiscard(ctx context.Context, in domain.OrchestrationWorktreeActionInput) (domain.OrchestrationWorktreeActionResult, error) {
	var out domain.OrchestrationWorktreeActionResult
	err := c.Call(ctx, "orchestration.worktree.discard", in, &out)
	return out, err
}

func (c *Client) SaveProfileMetadata(ctx context.Context, in ProfileMetadataInput) (domain.AgentProfile, error) {
	var out domain.AgentProfile
	err := c.Call(ctx, "runtime.profile.metadata", in, &out)
	return out, err
}

func (c *Client) SaveTeamSkill(ctx context.Context, in domain.TeamSkillSaveInput) (domain.ManagedSkill, error) {
	var out domain.ManagedSkill
	err := c.Call(ctx, "orchestration.team_skills.save", in, &out)
	return out, err
}

func (c *Client) DeleteTeamSkill(ctx context.Context, in domain.TeamSkillDeleteInput) error {
	return c.Call(ctx, "orchestration.team_skills.delete", in, nil)
}

func (c *Client) OrchestrationClearFinished(ctx context.Context, parentSessionID string) (domain.OrchestrationClearFinishedResult, error) {
	var out domain.OrchestrationClearFinishedResult
	err := c.Call(ctx, "orchestration.clear_finished", domain.OrchestrationClearFinishedInput{ParentSessionID: parentSessionID}, &out)
	return out, err
}
