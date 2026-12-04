package codex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"shioji/internal/domain"
	"shioji/internal/harness"
)

// RunSideChat executes an ephemeral, strictly read-only `/btw` query in an
// isolated managedexec.Scope with tools, MCP, hooks, and workspace access
// disabled. It never mutates the session thread or blocks an active turn.
func (r *adapterRuntime) RunSideChat(ctx context.Context, input harness.SideChatInput) (string, error) {
	if input.Scope == nil {
		return "", errors.New("旁路追问需要独立的执行作用域")
	}
	if strings.TrimSpace(input.Question) == "" {
		return "", errors.New("请输入追问内容")
	}
	model, err := sideChatModel(r.Readiness().Models, input.Session.Config.Model)
	if err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp("", "shioji-sidechat-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)

	var config struct {
		Config struct {
			Servers map[string]json.RawMessage `json:"mcp_servers"`
		}
	}
	if err = r.call(ctx, "config/read", map[string]any{"cwd": dir, "includeLayers": false}, &config); err != nil {
		return "", err
	}

	output := filepath.Join(dir, "sidechat.md")
	binary := r.titleAdapter.Executable
	if binary == "" {
		binary = "codex"
	}
	env, _ := r.titleAdapter.environment(ctx)
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	binary, err = lookPathEnvironment(binary, env)
	if err != nil {
		return "", err
	}

	args := append([]string{binary}, r.titleAdapter.runtimeOptions.Arguments...)
	args = append(args,
		"exec", "--ephemeral", "--skip-git-repo-check",
		"--sandbox", "read-only",
		"--cd", dir,
		"--model", model.ID,
		"--output-last-message", output,
		"--color", "never",
	)
	for _, feature := range []string{
		"hooks", "plugins", "plugin_discovery_prefetch", "apps",
		"shell_tool", "unified_exec", "code_mode", "code_mode_host",
		"multi_agent", "memories", "image_generation", "browser_use",
		"computer_use", "view_image",
	} {
		args = append(args, "--config", "features."+feature+"=false")
	}
	args = append(args,
		"--config", "features.skip_host_skill_discovery=true",
		"--config", "web_search=\"disabled\"",
		"--config", "project_doc_max_bytes=0",
		"--config", "notify=[]",
		"--config", "developer_instructions=\"\"",
	)
	if slices.Contains(model.Efforts, "low") {
		args = append(args, "--config", "model_reasoning_effort=\"low\"")
	}
	var disabledServers []string
	for name := range config.Config.Servers {
		encoded, _ := json.Marshal(name)
		disabledServers = append(disabledServers, string(encoded)+"={enabled=false}")
	}
	if len(disabledServers) > 0 {
		slices.Sort(disabledServers)
		args = append(args, "--config", "mcp_servers={"+strings.Join(disabledServers, ",")+"}")
	}
	args = append(args, "-")

	env = desktopEnvironment(env, nil, "")
	env = slices.DeleteFunc(env, func(value string) bool {
		return strings.HasPrefix(value, "CODEX_THREAD_ID=") ||
			strings.HasPrefix(value, "CODEX_TOOL_CALL_ID=") ||
			(r.titleAdapter.Home != "" && strings.HasPrefix(value, "CODEX_HOME="))
	})
	if r.titleAdapter.Home != "" {
		env = append(env, "CODEX_HOME="+r.titleAdapter.Home)
	}

	cmd, stdin, stdout, err := input.Scope.StartOwned(ctx, "sidechat", args, env, nil)
	if err != nil {
		return "", err
	}
	stop := context.AfterFunc(ctx, func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		input.Scope.Stop(cleanup)
	})
	defer stop()

	prompt := buildSideChatPrompt(input)
	_, writeErr := io.WriteString(stdin, prompt)
	stdin.Close()
	_, readErr := io.Copy(io.Discard, stdout)
	waitErr := cmd.Wait()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err = errors.Join(writeErr, readErr, waitErr); err != nil {
		return "", errors.New("只读旁路追问请求失败")
	}
	raw, err := os.ReadFile(output)
	if err != nil {
		return "", errors.New("未能读取旁路追问结果")
	}
	answer := strings.TrimSpace(string(raw))
	if answer == "" {
		return "", errors.New("模型未返回有效回答")
	}
	return answer, nil
}

func sideChatModel(models []domain.Model, preferred string) (domain.Model, error) {
	if preferred != "" {
		for _, m := range models {
			if m.ID == preferred {
				return m, nil
			}
		}
	}
	for _, m := range models {
		if m.Default {
			return m, nil
		}
	}
	if len(models) > 0 {
		return models[0], nil
	}
	return domain.Model{}, errors.New("当前没有可用于旁路追问的模型")
}

func buildSideChatPrompt(input harness.SideChatInput) string {
	var b strings.Builder
	b.WriteString("You are answering an ephemeral, strictly read-only side question (/btw) about an ongoing coding conversation. ")
	b.WriteString("Do not attempt to invoke tools or modify files. Answer concisely and directly in the same language as the user's question, based only on the conversation snapshot and side-chat history below.\n\n")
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
	return b.String()
}

var _ harness.SideChatRunner = (*adapterRuntime)(nil)
