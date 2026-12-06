package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"shioji/internal/attachments"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

// AskSideChat invokes the worker's isolated ephemeral read-only `/btw` RPC.
func (t AttachmentTarget) AskSideChat(ctx context.Context, sessionID, question string, history []protocol.SideChatMessage) (protocol.SideChatAskResult, error) {
	var out protocol.SideChatAskResult
	client, err := t.connect(ctx)
	if err != nil {
		return out, err
	}
	defer client.Close()
	if client.Minor < protocol.SideChatMinor {
		return out, errors.New("请先升级执行服务以使用只读旁路追问 (/btw)")
	}
	err = client.Call(ctx, "sidechat.ask", protocol.SideChatAskRequest{
		SessionID: sessionID,
		Question:  question,
		History:   history,
	}, &out)
	return out, err
}

// MigrateSession moves an idle session in-place to targetWorkspaceID on the same worker.
func (t AttachmentTarget) MigrateSession(ctx context.Context, sessionID, targetWorkspaceID string, expectedRevision int64) (domain.Session, error) {
	var out domain.Session
	client, err := t.connect(ctx)
	if err != nil {
		return out, err
	}
	defer client.Close()
	if client.Minor < protocol.SessionMigrationMinor {
		return out, errors.New("请先升级执行服务以支持跨工作区迁移")
	}
	err = client.Call(ctx, "session.migrate", protocol.SessionMigrateRequest{
		SessionID:         sessionID,
		TargetWorkspaceID: targetWorkspaceID,
		ExpectedRevision:  expectedRevision,
	}, &out)
	return out, err
}

// ExportSessionHandoff exports a portable handoff bundle for an idle session.
func (t AttachmentTarget) ExportSessionHandoff(ctx context.Context, sessionID string) (protocol.SessionHandoffBundle, error) {
	var out protocol.SessionHandoffBundle
	client, err := t.connect(ctx)
	if err != nil {
		return out, err
	}
	defer client.Close()
	if client.Minor < protocol.SessionMigrationMinor {
		return out, errors.New("请先升级来源设备的执行服务以支持跨设备迁移")
	}
	err = client.Call(ctx, "session.export", protocol.SessionExportRequest{SessionID: sessionID}, &out)
	return out, err
}

// ImportSessionHandoff creates a new session in targetWorkspaceID from a handoff bundle.
func (t AttachmentTarget) ImportSessionHandoff(ctx context.Context, targetWorkspaceID string, bundle protocol.SessionHandoffBundle) (domain.Session, error) {
	var out domain.Session
	client, err := t.connect(ctx)
	if err != nil {
		return out, err
	}
	defer client.Close()
	if client.Minor < protocol.SessionMigrationMinor {
		return out, errors.New("请先升级目标设备的执行服务以支持跨设备迁移")
	}
	err = client.Call(ctx, "session.import", protocol.SessionImportRequest{
		TargetWorkspaceID: targetWorkspaceID,
		TargetDeviceName:  strings.TrimSpace(t.DeviceName),
		Bundle:            bundle,
	}, &out)
	return out, err
}

// TransferCrossDeviceSession orchestrates a full cross-device session handoff:
// 1) export bundle from source worker,
// 2) transfer referenced attachments to target worker via existing chunked Download/Upload,
// 3) import bundle on target worker.
// Source archival is NOT performed here — the caller archives the source only
// after confirming the target import succeeded.
func TransferCrossDeviceSession(ctx context.Context, src, dst AttachmentTarget, sessionID string, progress func(string)) (domain.Session, protocol.SessionHandoffBundle, error) {
	var zero domain.Session
	if progress != nil {
		progress("正在从来源设备导出会话快照…")
	}
	bundle, err := src.ExportSessionHandoff(ctx, sessionID)
	if err != nil {
		return zero, bundle, err
	}
	if name := strings.TrimSpace(src.DeviceName); name != "" {
		bundle.SourceDeviceName = name
	} else if strings.TrimSpace(bundle.SourceDeviceName) == "" && src.SSH == nil && src.dial == nil {
		bundle.SourceDeviceName = localHostDisplayName()
	}
	if len(bundle.Attachments) > 0 {
		tmpDir, err := os.MkdirTemp("", "shioji-handoff-")
		if err != nil {
			return zero, bundle, err
		}
		defer os.RemoveAll(tmpDir)
		repo := attachments.New(tmpDir)
		for i, a := range bundle.Attachments {
			if progress != nil {
				progress(fmt.Sprintf("正在同步附件（%d/%d）：%s", i+1, len(bundle.Attachments), a.Name))
			}
			if _, err := src.Download(ctx, repo, a); err != nil {
				continue
			}
			_ = dst.Upload(ctx, repo, a)
		}
	}
	if progress != nil {
		progress("正在目标设备导入会话…")
	}
	imported, err := dst.ImportSessionHandoff(ctx, dst.WorkspaceID, bundle)
	if err != nil {
		return zero, bundle, err
	}
	return imported, bundle, nil
}

func localHostDisplayName() string {
	host, err := os.Hostname()
	if err != nil {
		return ""
	}
	host = strings.TrimSpace(host)
	host = strings.TrimSuffix(host, ".")
	if len(host) > len(".local") && strings.EqualFold(host[len(host)-len(".local"):], ".local") {
		host = host[:len(host)-len(".local")]
	}
	return strings.TrimSpace(host)
}
