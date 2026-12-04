package worker

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"shioji/internal/domain"
	"shioji/internal/harness"
	"shioji/internal/managedexec"
	"shioji/internal/protocol"
)

const (
	sideChatMaxHistoryTurns  = 16
	sideChatMaxContextItems  = 24
	sideChatMaxItemRunes     = 1200
	sideChatMaxSnapshotBytes = 24 << 10
	sideChatTimeout          = 90 * time.Second
)

// runSideChat executes an ephemeral, read-only `/btw` query against a snapshot
// of the session's current transcript. It uses an isolated managedexec.Scope
// and NEVER acquires dispatchMu, modifies ThreadID/revision/items, or blocks
// an active turn.
func (s *Server) runSideChat(ctx context.Context, req protocol.SideChatAskRequest) (protocol.SideChatAskResult, error) {
	var zero protocol.SideChatAskResult
	question := strings.TrimSpace(req.Question)
	if question == "" {
		return zero, errors.New("请输入追问内容")
	}
	if utf8.RuneCountInString(question) > 8000 {
		return zero, errors.New("旁路追问内容过长（最多 8000 字）")
	}
	if req.SessionID == "" {
		return zero, errors.New("缺少目标会话")
	}

	detail, err := s.store.Session(req.SessionID, 0, 200)
	if err != nil {
		return zero, err
	}
	if detail.Session.Archived {
		return zero, errors.New("已归档会话无法发起旁路追问")
	}
	ws, _ := s.store.Workspace(detail.Session.WorkspaceID)

	runCtx, cancel := context.WithTimeout(ctx, sideChatTimeout)
	defer cancel()

	rt, release, err := s.borrowCatalog(detail.Session.HarnessID)
	if err != nil {
		return zero, err
	}
	defer release()

	runner, ok := rt.(harness.SideChatRunner)
	if !ok {
		return zero, errors.New("当前 Agent 暂不支持只读旁路追问")
	}

	manager, err := managedexec.New(filepath.Join(s.config.Directory, "sidechat-executions"), s.config.LauncherExecutable)
	if err != nil {
		return zero, err
	}
	scopeID := "btw-" + domain.NewID()
	scope, err := manager.Begin(scopeID)
	if err != nil {
		return zero, err
	}
	defer func() {
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanCancel()
		_ = scope.Stop(cleanCtx)
	}()

	history := req.History
	if len(history) > sideChatMaxHistoryTurns {
		history = history[len(history)-sideChatMaxHistoryTurns:]
	}
	hHistory := make([]harness.SideChatMessage, 0, len(history))
	for _, m := range history {
		role := "user"
		if m.Role == "assistant" {
			role = "assistant"
		}
		text := strings.TrimSpace(m.Text)
		if text == "" {
			continue
		}
		hHistory = append(hHistory, harness.SideChatMessage{
			Role: role,
			Text: truncateRunes(text, 2000),
		})
	}

	snapshot := buildSideChatContextSnapshot(ws, detail)
	answer, err := runner.RunSideChat(runCtx, harness.SideChatInput{
		Session:         detail.Session,
		ContextSnapshot: snapshot,
		History:         hHistory,
		Question:        question,
		Scope:           scope,
	})
	if err != nil {
		return zero, err
	}

	return protocol.SideChatAskResult{
		Answer:      strings.TrimSpace(answer),
		Revision:    detail.Session.Revision,
		Model:       detail.Session.Config.Model,
		GeneratedAt: time.Now().UTC(),
	}, nil
}

func buildSideChatContextSnapshot(ws domain.Workspace, detail domain.SessionDetail) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Session Title: %s\n", strings.TrimSpace(detail.Session.Title))
	if ws.Name != "" {
		fmt.Fprintf(&b, "Workspace: %s\n", ws.Name)
	}
	if detail.Session.Context.CWD != "" {
		fmt.Fprintf(&b, "Working Directory: %s\n", detail.Session.Context.CWD)
	}
	if detail.Session.GitBranch != "" {
		fmt.Fprintf(&b, "Git Branch: %s\n", detail.Session.GitBranch)
	}
	fmt.Fprintf(&b, "Session Status: %s (revision %d)\n", detail.Session.Status, detail.Session.Revision)

	var relevant []domain.Item
	for _, it := range detail.Items {
		if it.Kind != "user" && it.Kind != "assistant" && it.Kind != "plan" {
			continue
		}
		if strings.TrimSpace(it.Text) == "" {
			continue
		}
		relevant = append(relevant, it)
	}
	if len(relevant) > sideChatMaxContextItems {
		relevant = relevant[len(relevant)-sideChatMaxContextItems:]
	}
	if len(relevant) > 0 {
		b.WriteString("\nConversation Excerpts:\n")
		for _, it := range relevant {
			entry := fmt.Sprintf("\n[%s]\n%s\n", it.Kind, truncateRunes(strings.TrimSpace(it.Text), sideChatMaxItemRunes))
			if b.Len()+len(entry) > sideChatMaxSnapshotBytes {
				b.WriteString("\n[...truncated]\n")
				break
			}
			b.WriteString(entry)
		}
	}
	return b.String()
}
