package localmcp

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"shioji/internal/domain"
	"shioji/internal/intelligentui"
)

const (
	ToolUIGuide              = "shioji_ui_guide"
	UIInstructions           = intelligentui.Instructions
	OrchestrationServiceName = "shioji_orch"
	ToolOrchDevices          = "orch_devices"
	ToolOrchRuntimes         = "orch_runtimes"
	ToolOrchDelegate         = "orch_delegate"
	ToolOrchSend             = "orch_send"
	ToolOrchInspect          = "orch_inspect"
	ToolOrchStop             = "orch_stop"
	ToolOrchReport           = "orch_report"
)

// OrchestrationToolSpecs returns the canonical agent-callable orchestration
// tools. Human-only actions (Detach, SavePolicy, WorktreeMerge) are omitted so
// models can never bypass user authority.
func OrchestrationToolSpecs() []ToolSpec {
	return []ToolSpec{
		{
			Name:        ToolUIGuide,
			Description: intelligentui.SkillDescription + " Call with {} for the guide, topic for a reference or source for validation. Use only non-sensitive unfenced source. No files are read.",
			InputSchema: map[string]any{
				"type": "object", "additionalProperties": false,
				"properties": map[string]any{
					"topic":  map[string]any{"type": "string", "enum": intelligentui.GuideTopics()},
					"source": map[string]any{"type": "string", "maxLength": intelligentui.MaxBytes},
				},
			},
		},
		{
			Name:        ToolOrchDevices,
			Description: "List this device and configured peers. Remote delegation is unavailable.",
			InputSchema: map[string]any{
				"type":                 "object",
				"properties":           map[string]any{},
				"additionalProperties": false,
			},
		},
		{
			Name:        ToolOrchRuntimes,
			Description: "List ready agent harnesses, profiles, capabilities, and human-authored usage notes on this device or a paired remote device.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"deviceId": map[string]any{"type": "string", "description": "Optional target device ID (omit for current device)."},
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        ToolOrchDelegate,
			Description: "Asynchronously delegate a subtask to a managed child session (same or different harness in this workspace, local only). Only call when the user explicitly requests delegation, cross-model/cross-device collaboration, or invokes a Team Skill playbook; do not spawn child sessions unprompted for ordinary single-session tasks. Returns immediately. When replacing a task or dropping it, call orch_stop with its original childSessionId. Unacknowledged results are sent to the current turn when possible, otherwise queued in a batch. For a wake-up, pass its resultRef, deviceId and childSessionId together to read that exact result. Avoid polling.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"clientOperationId": map[string]any{"type": "string", "description": "Idempotency key for safe retries."},
					"deviceId":          map[string]any{"type": "string", "description": "Only the current execution device is supported."},
					"workspaceId":       map[string]any{"type": "string", "description": "Must match the parent workspace."},
					"title":             map[string]any{"type": "string", "description": "Concise task title for this child session."},
					"harnessId":         map[string]any{"type": "string", "description": "Target harness ID (e.g. codex, claude, antigravity)."},
					"profileId":         map[string]any{"type": "string", "description": "Optional Agent Profile ID from orch_runtimes."},
					"model":             map[string]any{"type": "string", "description": "Optional concrete model override."},
					"effort":            map[string]any{"type": "string", "description": "Optional reasoning effort override."},
					"isolation":         map[string]any{"type": "string", "enum": []string{"worktree", "shared"}, "description": "worktree (default for write tasks) or shared (default for read-only tasks)."},
					"permission":        map[string]any{"type": "string", "description": "Permission level, strictly <= parent ceiling and supported by target harness."},
					"prompt":            map[string]any{"type": "string", "description": "Self-contained prompt for the child agent."},
				},
				"required":             []string{"title", "prompt"},
				"additionalProperties": false,
			},
		},
		{
			Name:        ToolOrchSend,
			Description: "Send to a delegated child. Use task only for independent work after completion to preserve earlier pending reports. Steer and queue replace the prior watch. delivery describes this message only: started, queued, steering (awaiting receipt), steered (accepted), rejected, or indeterminate (do not resend). Queued does not mean the running turn stopped. Acceptance does not prove the model read it. Wait for completion.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"clientOperationId": map[string]any{"type": "string"},
					"taskId":            map[string]any{"type": "string", "description": "Expected current taskId. Prevents acting on a replacement."},
					"childSessionId":    map[string]any{"type": "string"},
					"deviceId":          map[string]any{"type": "string"},
					"mode":              map[string]any{"type": "string", "enum": []string{"steer", "queue", "task"}},
					"text":              map[string]any{"type": "string"},
				},
				"required":             []string{"childSessionId", "text"},
				"additionalProperties": false,
			},
		},
		{
			Name:        ToolOrchInspect,
			Description: "Use childSessionId = child.sessionId, not the delegation id. For a local child, activity:true reads recent tool activity and queue counts without acknowledging results. Do not stop or replace a running child just because it has no answer yet or a follow-up queued. Read a forwarded message with messageRef alone, or list delegated sessions without acknowledging results. With childSessionId, reading the last page of a final result acknowledges that version and removes it from any unsent wake. For a wake-up, pass its resultRef, deviceId and childSessionId together to read that exact result. If nextCursor is present, repeat the same query with cursor set to nextCursor and concatenate detail pages until no bytes remain. Avoid polling.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"childSessionId": map[string]any{"type": "string"},
					"deviceId":       map[string]any{"type": "string"},
					"waitMs":         map[string]any{"type": "integer", "minimum": 0, "maximum": 30000, "description": "Wait for completion or a blocking request. Timeout leaves work running."},
					"activity":       map[string]any{"type": "boolean", "description": "Local child progress only. Requires childSessionId."},
					"messageRef":     map[string]any{"type": "string"},
					"resultRef":      map[string]any{"type": "string"},
					"maxBytes":       map[string]any{"type": "integer", "description": "UTF-8 byte limit per child detail page (default 8192, capped at 65536)."},
					"cursor":         map[string]any{"type": "string", "description": "The nextCursor returned for the same child result."},
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        ToolOrchStop,
			Description: "Request interruption and withdraw the selected task’s unsent notice. Only stopped confirms termination. Check cancelRequested and unconfirmed before proceeding. Use the original childSessionId for a replaced or unneeded task. Use cascade only to stop all active children.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"taskId":         map[string]any{"type": "string", "description": "Expected current taskId. Prevents acting on a replacement."},
					"childSessionId": map[string]any{"type": "string"},
					"deviceId":       map[string]any{"type": "string"},
					"cascade":        map[string]any{"type": "boolean"},
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        ToolOrchReport,
			Description: "Report progress to this child session's parent. Blocked requests attention. Completed is advisory until the worker confirms the turn has ended.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"kind":        map[string]any{"type": "string", "enum": []string{"progress", "interim", "completed", "blocked"}},
					"summary":     map[string]any{"type": "string"},
					"pendingWork": map[string]any{"type": "string"},
				},
				"required":             []string{"summary"},
				"additionalProperties": false,
			},
		},
	}
}

func IsOrchestrationTool(name string) bool {
	check := func(s string) bool {
		switch s {
		case ToolUIGuide, ToolOrchDevices, ToolOrchRuntimes, ToolOrchDelegate, ToolOrchSend, ToolOrchInspect, ToolOrchStop, ToolOrchReport:
			return true
		default:
			return false
		}
	}
	if check(name) {
		return true
	}
	prefix := "mcp__" + OrchestrationServiceName + "__"
	if strings.HasPrefix(name, prefix) {
		return check(strings.TrimPrefix(name, prefix))
	}
	return false
}

func DispatchOrchestrationTool(ctx context.Context, ctrl domain.OrchestrationController, callerSessionID, name string, rawArgs json.RawMessage) (string, bool, error) {
	if ctrl == nil {
		return "", false, errors.New("orchestration controller unavailable")
	}
	switch name {
	case ToolUIGuide:
		var args struct {
			Topic  string `json:"topic"`
			Source string `json:"source"`
		}
		if len(rawArgs) > 0 {
			decoder := json.NewDecoder(bytes.NewReader(rawArgs))
			decoder.DisallowUnknownFields()
			if !json.Valid(rawArgs) || decoder.Decode(&args) != nil || args.Topic != "" && args.Source != "" {
				return "", true, errors.New("provide either topic or unfenced source")
			}
		}
		if args.Topic != "" {
			text, ok := intelligentui.Reference(args.Topic)
			if !ok {
				return "", true, errors.New("unknown guide topic")
			}
			return text, true, nil
		}
		if args.Source == "" {
			return intelligentui.Guide(), true, nil
		}
		return intelligentui.Validate(args.Source), true, nil
	case ToolOrchDevices:
		devices, err := ctrl.ListDevices(ctx, callerSessionID)
		if err != nil {
			return "", true, err
		}
		b, err := json.Marshal(map[string]any{"devices": devices})
		return string(b), true, err
	case ToolOrchRuntimes:
		var q struct {
			DeviceID string `json:"deviceId"`
		}
		if len(rawArgs) > 0 && string(rawArgs) != "null" {
			if err := json.Unmarshal(rawArgs, &q); err != nil {
				return "", true, errors.New("invalid arguments for orch_runtimes")
			}
		}
		runtimes, err := ctrl.ListRuntimes(ctx, callerSessionID, q.DeviceID)
		if err != nil {
			return "", true, err
		}
		b, err := json.Marshal(map[string]any{"runtimes": runtimes})
		return string(b), true, err
	case ToolOrchDelegate:
		var in domain.OrchestrationDelegateInput
		if err := json.Unmarshal(rawArgs, &in); err != nil {
			return "", true, errors.New("invalid arguments for orch_delegate")
		}
		// Always enforce server-side caller identity.
		in.ParentSessionID = callerSessionID
		res, err := ctrl.Delegate(ctx, callerSessionID, in)
		if err != nil {
			return "", true, err
		}
		b, err := json.Marshal(res)
		return string(b), true, err
	case ToolOrchSend:
		var in domain.OrchestrationSendInput
		if err := json.Unmarshal(rawArgs, &in); err != nil {
			return "", true, errors.New("invalid arguments for orch_send")
		}
		in.ParentSessionID = callerSessionID
		res, err := ctrl.Send(ctx, callerSessionID, in)
		if err != nil {
			return "", true, err
		}
		b, err := json.Marshal(res)
		return string(b), true, err
	case ToolOrchInspect:
		var q domain.OrchestrationInspectQuery
		if len(rawArgs) > 0 && string(rawArgs) != "null" {
			if err := json.Unmarshal(rawArgs, &q); err != nil {
				return "", true, errors.New("invalid arguments for orch_inspect")
			}
		}
		q.ParentSessionID = callerSessionID
		res, err := ctrl.Inspect(ctx, callerSessionID, q)
		if err != nil {
			return "", true, err
		}
		b, err := json.Marshal(res)
		return string(b), true, err
	case ToolOrchStop:
		var in domain.OrchestrationStopInput
		if len(rawArgs) > 0 && string(rawArgs) != "null" {
			if err := json.Unmarshal(rawArgs, &in); err != nil {
				return "", true, errors.New("invalid arguments for orch_stop")
			}
		}
		in.ParentSessionID = callerSessionID
		res, err := ctrl.Stop(ctx, callerSessionID, in)
		if err != nil {
			return "", true, err
		}
		b, err := json.Marshal(res)
		return string(b), true, err
	case ToolOrchReport:
		var in domain.OrchestrationReportInput
		if err := json.Unmarshal(rawArgs, &in); err != nil {
			return "", true, errors.New("invalid arguments for orch_report")
		}
		in.SessionID = callerSessionID
		if err := ctrl.Report(ctx, callerSessionID, in); err != nil {
			return "", true, err
		}
		return `{"ok":true}`, true, nil
	default:
		return "", false, nil
	}
}

// OrchestrationServer serves authenticated loopback Streamable HTTP MCP tools
// for multi-agent orchestration, bound strictly to one callerSessionID.
type OrchestrationServer struct {
	URL             string
	Token           string
	callerSessionID string
	listener        net.Listener
	server          *http.Server
	ctrl            domain.OrchestrationController
}

func StartOrchestrationServer(callerSessionID string, ctrl domain.OrchestrationController) (*OrchestrationServer, error) {
	if ctrl == nil || strings.TrimSpace(callerSessionID) == "" {
		return nil, errors.New("orchestration controller and caller session ID are required")
	}
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return nil, err
	}
	token := hex.EncodeToString(raw[:])
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	s := &OrchestrationServer{
		URL:             "http://" + listener.Addr().String() + "/mcp",
		Token:           token,
		callerSessionID: callerSessionID,
		listener:        listener,
		ctrl:            ctrl,
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/mcp", s.handle)
	s.server = &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = s.server.Serve(listener) }()
	return s, nil
}

func (s *OrchestrationServer) AuthHeader() string { return "Bearer " + s.Token }

func (s *OrchestrationServer) Close() error {
	if s == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	return s.server.Shutdown(ctx)
}

func (s *OrchestrationServer) handle(w http.ResponseWriter, req *http.Request) {
	auth := req.Header.Get("Authorization")
	expected := "Bearer " + s.Token
	if subtle.ConstantTimeCompare([]byte(auth), []byte(expected)) != 1 {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if req.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	body, err := io.ReadAll(io.LimitReader(req.Body, 512<<10))
	if err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	var rpc struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Method  string          `json:"method"`
		Params  json.RawMessage `json:"params"`
	}
	if err := json.Unmarshal(body, &rpc); err != nil {
		writeRPCError(w, nil, -32700, "invalid json")
		return
	}
	if len(rpc.ID) == 0 || string(rpc.ID) == "null" {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	switch rpc.Method {
	case "initialize", "server/discover":
		writeRPCResult(w, rpc.ID, map[string]any{
			"protocolVersion": "2025-03-26",
			"capabilities": map[string]any{
				"tools": map[string]any{}, "resources": map[string]any{},
				"extensions": map[string]any{"io.modelcontextprotocol/skills": map[string]any{}},
			},
			"instructions": UIInstructions,
			"serverInfo":   map[string]any{"name": OrchestrationServiceName, "version": "1.0.0"},
		})
	case "ping":
		writeRPCResult(w, rpc.ID, map[string]any{})
	case "skills/list", "skills/get", "resources/list", "resources/templates/list", "resources/read":
		serveUISkill(w, rpc.ID, rpc.Method, rpc.Params)
	case "tools/list":
		writeRPCResult(w, rpc.ID, map[string]any{"tools": OrchestrationToolSpecs()})
	case "tools/call":
		var call struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(rpc.Params, &call); err != nil {
			writeRPCError(w, rpc.ID, -32602, "invalid params")
			return
		}
		text, found, err := DispatchOrchestrationTool(req.Context(), s.ctrl, s.callerSessionID, call.Name, call.Arguments)
		if !found {
			writeRPCError(w, rpc.ID, -32601, "unknown tool")
			return
		}
		if err != nil {
			writeRPCResult(w, rpc.ID, map[string]any{
				"isError": true,
				"content": []map[string]any{{"type": "text", "text": err.Error()}},
			})
			return
		}
		writeRPCResult(w, rpc.ID, map[string]any{
			"content": []map[string]any{{"type": "text", "text": text}},
		})
	default:
		writeRPCError(w, rpc.ID, -32601, "method not found")
	}
}
