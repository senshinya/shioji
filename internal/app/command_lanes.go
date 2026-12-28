package app

import (
	"strings"
	"time"

	"shioji/internal/domain"
	"shioji/internal/protocol"
)

func urgentLane(job Job) bool {
	return job.Method == "turn.interrupt" || job.Method == "request.respond" || job.Method == "operation"
}

func commandLane(job Job) string {
	switch job.Method {
	case "plugins.manage":
		return "plugins:device"
	case "artideck.status", "artideck.install", "artideck.config":
		return "artideck:configuration"
	case "artideck.hub.ensure", "artideck.preview.open":
		return "artideck:runtime"
	case "artideck.list", "artideck.thumbnail", "artideck.card":
		return "artideck:read"
	case "conversation.list", "conversation.preview":
		return "conversation:read"
	case "git.status":
		if in, ok := job.Input.(protocol.GitQuery); ok {
			if in.SessionID != "" {
				return "git:session:" + in.SessionID
			}
			if in.WorkspaceID != "" {
				return "git:workspace:" + in.WorkspaceID
			}
		}
		return "git:status"
	case "runtime.quota":
		if in, ok := job.Input.(protocol.QuotaQuery); ok && in.HarnessID != "" {
			return "quota:" + in.HarnessID
		}
		return "quota"
	}
	switch in := job.Input.(type) {
	case domain.Submission:
		if in.SessionID == "" {
			return "workspace:" + in.WorkspaceID
		}
		return "session:" + in.SessionID
	case protocol.CheckoutInput:
		return "session:" + in.SessionID
	case protocol.ConfirmCheckoutInput:
		return "session:" + in.SessionID
	case protocol.SteerInput:
		return "session:" + in.Input.SessionID
	case protocol.AnswerInput:
		return "response:" + in.SessionID
	case protocol.QueueInput:
		return "session:" + in.SessionID
	case domain.ContextActionRequest:
		return "session:" + in.SessionID
	case domain.GoalRequest:
		return "session:" + in.SessionID
	case domain.SessionReloadRequest:
		return "session:" + in.SessionID
	case domain.WorkInput:
		return "work:" + in.SessionID
	case domain.HistoryChange:
		return "session:" + in.SessionID
	case protocol.RecoveryInput:
		return "session:" + in.SessionID
	case protocol.OperationQuery:
		return "receipt:" + in.ID
	}
	if job.Method == "turn.interrupt" {
		in, _ := job.Input.(map[string]string)
		return "stop:" + in["sessionId"]
	}
	return ""
}

func commandTimeout(method string) time.Duration {
	switch method {
	case "plugins.manage":
		return time.Minute
	case "artideck.install":
		return 3*time.Minute + 20*time.Second
	case "artideck.config":
		// Worker runs config write (10s) followed by status refresh (10s) plus transport headroom.
		return 25 * time.Second
	case "artideck.status":
		// Allow worker's 10s status probe budget plus remote transport headroom.
		return 15 * time.Second
	case "artideck.preview.open":
		// Allow worker's 25s hub ensure + 15s preview open plus remote transport headroom.
		return 50 * time.Second
	case "artideck.hub.ensure":
		// Allow worker's 25s hub startup plus remote transport headroom.
		return 35 * time.Second
	case "artideck.list":
		return 20 * time.Second
	case "artideck.thumbnail":
		return 15 * time.Second
	case "artideck.card":
		return 12 * time.Second
	case "conversation.list", "conversation.preview":
		// Allow the worker's 20-second read plus probe cleanup and transport time.
		return 35 * time.Second
	case "git.status":
		// Allow the worker's 15-second Git status budget plus SSH dial and RTT headroom.
		return 20 * time.Second
	case "conversation.import":
		return 60 * time.Second
	case "session.reconcile":
		return 25 * time.Second
	case "runtime.check", "runtime.configure", "runtime.profile.create", "runtime.profile.edit":
		return 30 * time.Second
	case "runtime.quota":
		// Worker enforces a 20s per-query timeout; allow transport headroom.
		return 25 * time.Second
	case "runtime.agents":
		return 60 * time.Second
	case "session.fork", "session.restart":
		return 45 * time.Second
	}
	if strings.HasPrefix(method, "runtime.tools.") {
		return 45 * time.Second
	}
	return 10 * time.Second
}
