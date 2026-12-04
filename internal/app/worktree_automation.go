package app

import (
	"context"
	"errors"

	"shioji/internal/domain"
	"shioji/internal/protocol"
)

// WorktreeStatus queries `.shioji/worktree.json` trust state and owned worktree
// cleanup candidates from the workspace's owning worker.
func (t AttachmentTarget) WorktreeStatus(ctx context.Context, workspaceID string) (protocol.WorktreeStatusResult, error) {
	var out protocol.WorktreeStatusResult
	client, err := t.connect(ctx)
	if err != nil {
		return out, err
	}
	defer client.Close()
	if client.Minor < protocol.WorktreeAutomationMinor {
		return out, errors.New("请先升级执行服务以使用 Worktree 自动化")
	}
	err = client.Call(ctx, "worktree.status", protocol.WorktreeStatusRequest{WorkspaceID: workspaceID}, &out)
	return out, err
}

// TrustWorktreeScript records or revokes explicit user trust for the current
// SHA256 digest of `.shioji/worktree.json`.
func (t AttachmentTarget) TrustWorktreeScript(ctx context.Context, workspaceID, sha256Hex string, revoke bool) (domain.Workspace, error) {
	var out domain.Workspace
	client, err := t.connect(ctx)
	if err != nil {
		return out, err
	}
	defer client.Close()
	if client.Minor < protocol.WorktreeAutomationMinor {
		return out, errors.New("请先升级执行服务以管理 Worktree 脚本信任")
	}
	err = client.Call(ctx, "worktree.trust", protocol.WorktreeTrustRequest{
		WorkspaceID: workspaceID,
		SHA256:      sha256Hex,
		Revoke:      revoke,
	}, &out)
	return out, err
}

// CleanupWorktrees runs 3-guard cleanup of owned worktrees for workspaceID.
func (t AttachmentTarget) CleanupWorktrees(ctx context.Context, workspaceID string, requireMerged bool, dryRun bool) (protocol.WorktreeCleanupResult, error) {
	var out protocol.WorktreeCleanupResult
	client, err := t.connect(ctx)
	if err != nil {
		return out, err
	}
	defer client.Close()
	if client.Minor < protocol.WorktreeAutomationMinor {
		return out, errors.New("请先升级执行服务以清理 Worktree")
	}
	reqMerged := requireMerged
	err = client.Call(ctx, "worktree.cleanup", protocol.WorktreeCleanupRequest{
		WorkspaceID:   workspaceID,
		RequireMerged: &reqMerged,
		DryRun:        dryRun,
	}, &out)
	return out, err
}
