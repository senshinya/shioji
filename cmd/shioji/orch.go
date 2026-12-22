package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"time"

	"shioji/internal/domain"
	"shioji/internal/protocol"
)

func isOrchCLI(args []string) bool {
	return len(args) > 0 && args[0] == "orch"
}

func runOrchCLI(args []string) error {
	if len(args) == 0 {
		return errors.New("用法: shioji orch <devices|runtimes|delegate|send|inspect|stop|report> [flags]")
	}
	sub := args[0]
	fs := flag.NewFlagSet("shioji orch "+sub, flag.ContinueOnError)
	home, _ := os.UserHomeDir()
	defaultDir := filepath.Join(home, "Library", "Application Support", "Shioji", "worker")
	workerDir := fs.String("worker-state", defaultDir, "Local worker directory")
	sessionID := fs.String("session", os.Getenv("SHIOJI_SESSION_ID"), "Parent or caller session ID")
	deviceID := fs.String("device", "", "Optional target paired device ID")
	workspaceID := fs.String("workspace", "", "Optional target workspace ID")
	title := fs.String("title", "", "Child session title")
	harnessID := fs.String("harness", "", "Target harness ID")
	profileID := fs.String("profile", "", "Target Agent Profile ID")
	model := fs.String("model", "", "Optional model override")
	effort := fs.String("effort", "", "Optional reasoning effort")
	isolation := fs.String("isolation", "", "worktree or shared")
	permission := fs.String("permission", "", "Permission ceiling (<= parent)")
	prompt := fs.String("prompt", "", "Task prompt")
	taskID := fs.String("task", "", "Expected current task ID for send or stop")
	childID := fs.String("child", "", "Child session ID")
	var inspect domain.OrchestrationInspectQuery
	if sub == "inspect" {
		fs.IntVar(&inspect.WaitMS, "wait-ms", 0, "Wait up to 30000 ms for the current task")
		fs.BoolVar(&inspect.Activity, "activity", false, "Read local child activity without acknowledging results")
		fs.StringVar(&inspect.ResultRef, "result-ref", "", "Read the specified child result snapshot")
		fs.IntVar(&inspect.MaxBytes, "max-bytes", 0, "UTF-8 bytes per detail page (default 8192, maximum 65536)")
		fs.StringVar(&inspect.Cursor, "cursor", "", "Continue from the previous nextCursor")
	}
	mode := fs.String("mode", "steer", "steer, queue or task")
	text := fs.String("text", "", "Message text or summary")
	kind := fs.String("kind", "progress", "Report kind: progress|interim|completed|blocked")
	pendingWork := fs.String("pending-work", "", "Optional pending background work description")
	cascade := fs.Bool("cascade", false, "Cascade stop to descendants")
	idempotencyKey := fs.String("idempotency-key", "", "Idempotent client operation ID")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}

	sock := filepath.Join(*workerDir, "worker.sock")
	conn, err := net.DialTimeout("unix", sock, 5*time.Second)
	if err != nil {
		return fmt.Errorf("无法连接本机 shioji-worker (%s): %w", sock, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer cancel()
	client, err := protocol.Connect(ctx, conn, "")
	if err != nil {
		_ = conn.Close()
		return err
	}
	defer client.Close()

	var result any
	switch sub {
	case "devices":
		result, err = client.OrchestrationDevices(ctx, *sessionID)
	case "runtimes":
		result, err = client.OrchestrationRuntimes(ctx, *sessionID, *deviceID)
	case "delegate":
		result, err = client.OrchestrationDelegate(ctx, domain.OrchestrationDelegateInput{
			ClientOperationID: *idempotencyKey,
			ParentSessionID:   *sessionID,
			DeviceID:          *deviceID,
			WorkspaceID:       *workspaceID,
			Title:             *title,
			HarnessID:         *harnessID,
			ProfileID:         *profileID,
			Model:             *model,
			Effort:            *effort,
			Isolation:         *isolation,
			Permission:        *permission,
			Prompt:            *prompt,
		})
	case "send":
		result, err = client.OrchestrationSendReceipt(ctx, domain.OrchestrationSendInput{TaskID: *taskID,
			ClientOperationID: *idempotencyKey,
			ParentSessionID:   *sessionID,
			ChildSessionID:    *childID,
			DeviceID:          *deviceID,
			Mode:              *mode,
			Text:              *text,
		})
	case "inspect":
		inspect.ParentSessionID, inspect.ChildSessionID, inspect.DeviceID = *sessionID, *childID, *deviceID
		result, err = client.OrchestrationInspect(ctx, inspect)
	case "stop":
		result, err = client.OrchestrationStop(ctx, domain.OrchestrationStopInput{TaskID: *taskID,
			ParentSessionID: *sessionID,
			ChildSessionID:  *childID,
			DeviceID:        *deviceID,
			Cascade:         *cascade,
		})
	case "report":
		err = client.OrchestrationReport(ctx, domain.OrchestrationReportInput{
			SessionID:   *sessionID,
			Kind:        *kind,
			Summary:     *text,
			PendingWork: *pendingWork,
		})
		result = map[string]bool{"ok": err == nil}
	default:
		return fmt.Errorf("未知编排子命令: %s", sub)
	}
	if err != nil {
		return err
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(result)
}
