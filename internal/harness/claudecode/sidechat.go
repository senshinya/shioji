package claudecode

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"shioji/internal/domain"
	"shioji/internal/harness"
)

// RunSideChat executes an ephemeral, strictly read-only `/btw` query in an
// isolated probe runtime without mutating the main session thread or running tools.
func (r *runtime) RunSideChat(ctx context.Context, input harness.SideChatInput) (string, error) {
	if input.Scope == nil {
		return "", errors.New("Claude Code 旁路追问需要独立的执行作用域")
	}
	if strings.TrimSpace(input.Question) == "" {
		return "", errors.New("请输入追问内容")
	}
	dir, err := os.MkdirTemp("", "shioji-claude-sidechat-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	cwd := filepath.Join(dir, "work")
	if err := os.Mkdir(cwd, 0700); err != nil {
		return "", err
	}
	var parts []string
	outcome := make(chan domain.ExecutionState, 1)
	model := r.sideChatModel(input.Session.Config.Model)
	if model == "" {
		return "", errors.New("Claude Code 缺少可用于旁路追问的模型")
	}
	probe := &runtime{
		subscription: r.subscription,
		ready:        r.ready,
		binary:       r.binary,
		node:         r.node,
		sdk:          r.sdk,
		env:          r.env,
		config:       r.config,
		configDir:    r.configDir,
		home:         filepath.Join(dir, "profile"),
		done:         make(chan struct{}),
		title:        true,
		opts: harness.StartOptions{
			Scope: input.Scope,
			OnEvent: func(event domain.Event) error {
				if item := event.Item; item != nil && item.Kind == "assistant" && item.Final {
					parts = append(parts, item.Text)
				}
				if event.Turn != nil && !event.Turn.Status.Active() {
					select {
					case outcome <- event.Turn.Status:
					default:
					}
				}
				return nil
			},
		},
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = probe.Close(cleanup)
	}()

	session := domain.Session{
		ID:      "claude-sidechat",
		Context: domain.LaunchContext{CWD: cwd},
		Config:  domain.RunConfig{Model: model},
	}
	session.ThreadID, err = probe.Create(ctx, session)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString("You are answering an ephemeral, strictly read-only side question (/btw) about an ongoing coding conversation. ")
	b.WriteString("Do not invoke tools or modify files. Answer concisely in the user's language based only on the snapshot and side-chat history below.\n\n")
	if strings.TrimSpace(input.ContextSnapshot) != "" {
		b.WriteString("<conversation_snapshot>\n")
		b.WriteString(input.ContextSnapshot)
		b.WriteString("\n</conversation_snapshot>\n\n")
	}
	if len(input.History) > 0 {
		b.WriteString("<side_chat_history>\n")
		for _, msg := range input.History {
			role := "User"
			if msg.Role == "assistant" {
				role = "Assistant"
			}
			fmt.Fprintf(&b, "%s: %s\n", role, strings.TrimSpace(msg.Text))
		}
		b.WriteString("</side_chat_history>\n\n")
	}
	b.WriteString("User side question:\n")
	b.WriteString(strings.TrimSpace(input.Question))

	if _, err := probe.Submit(ctx, session, "", harness.TurnInput{Text: b.String()}); err != nil {
		return "", err
	}
	select {
	case status := <-outcome:
		if status != domain.ExecutionCompleted {
			return "", errors.New("Claude Code 旁路追问请求失败")
		}
	case <-probe.Done():
		return "", errors.New("Claude Code 旁路追问任务已退出")
	case <-ctx.Done():
		return "", ctx.Err()
	}
	answer := strings.TrimSpace(strings.Join(parts, "\n"))
	if answer == "" {
		return "", errors.New("Claude Code 未返回有效回答")
	}
	return answer, nil
}

func (r *runtime) sideChatModel(preferred string) string {
	if preferred != "" {
		for _, m := range r.ready.Models {
			if m.ID == preferred {
				return m.ID
			}
		}
	}
	if !r.subscription && r.config.Model != "" {
		return r.config.Model
	}
	return r.titleModel()
}

var _ harness.SideChatRunner = (*runtime)(nil)
