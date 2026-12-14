package claudecode

import (
	"context"
	"errors"
	"io"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"

	"shioji/internal/domain"
	"shioji/internal/harness"
	"shioji/internal/harness/managedagent"
)

const (
	claudeAuthOutputBufferLimit = 32 << 10
	claudeAuthURLWaitTimeout    = 25 * time.Second
)

var (
	ansiEscapePattern    = regexp.MustCompile(`\x1b(?:\[[0-?]*[ -/]*[@-~]|\][^\x07\x1b]*(?:\x07|\x1b\\)|[@-Z\\-_])`)
	claudeAuthURLPattern = regexp.MustCompile(`https://[^\s"'<>]+`)
)

func isTrustedClaudeAuthURL(raw string) (string, bool) {
	candidate := strings.TrimRight(raw, "),.;")
	if len(candidate) == 0 || len(candidate) > 16<<10 {
		return "", false
	}
	parsed, err := url.Parse(candidate)
	if err != nil || parsed.Scheme != "https" || parsed.User != nil {
		return "", false
	}
	host := strings.ToLower(parsed.Hostname())
	trustedHost := host == "claude.com" || strings.HasSuffix(host, ".claude.com") ||
		host == "claude.ai" || strings.HasSuffix(host, ".claude.ai")
	if !trustedHost || !strings.Contains(parsed.Path, "/oauth/") {
		return "", false
	}
	return parsed.String(), true
}

func extractClaudeAuthURL(buf string) (string, bool) {
	cleaned := ansiEscapePattern.ReplaceAllString(buf, "")
	for _, match := range claudeAuthURLPattern.FindAllString(cleaned, -1) {
		if valid, ok := isTrustedClaudeAuthURL(match); ok {
			return valid, true
		}
	}
	return "", false
}

type claudeTerminalSignIn struct {
	adapter   Adapter
	binary    string
	env       []string
	cmd       *exec.Cmd
	input     io.WriteCloser
	done      chan struct{}
	waitErr   error
	challenge string
	mu        sync.Mutex
	sent      bool
}

var (
	_ harness.AuthenticationProvider = Adapter{}
	_ harness.SignInProgressProvider = Adapter{}
	_ harness.SignIn                 = (*claudeTerminalSignIn)(nil)
	_ harness.SignInCodeReceiver     = (*claudeTerminalSignIn)(nil)
)

func (a Adapter) BeginSignIn(ctx context.Context, method domain.SignInMethod) (harness.SignIn, domain.SignInChallenge, error) {
	return a.BeginSignInWithProgress(ctx, method, nil)
}

func (a Adapter) BeginSignInWithProgress(ctx context.Context, method domain.SignInMethod, progress func(domain.RuntimeSetupProgress)) (harness.SignIn, domain.SignInChallenge, error) {
	var none domain.SignInChallenge
	if !a.subscription || method != domain.SignInBrowser {
		return nil, none, harness.Unsupported("sign-in-method")
	}

	// Reject re-sign-in when already authenticated (system default or bound profile).
	if bin, env, err := a.executable(ctx); err == nil && bin != "" {
		if status, known, probeErr := probeCLIAuthStatus(ctx, bin, buildSubscriptionEnv(env, a.claudeConfigDir(), false)); probeErr == nil && known {
			if _, authenticated := resolveSubscriptionAccount(&status, nil); authenticated {
				return nil, none, harness.Unsupported("already-authenticated")
			}
		}
	}

	// Ensure managed toolchain (CLI if missing, plus Node & SDK) before launching login.
	_, _, binMissing := a.executable(ctx)
	if binMissing != nil || managedagent.ClaudeNode.Find(a.State) == "" || managedagent.ClaudeSDK.Find(a.State) == "" {
		if err := a.ensureToolchain(ctx, progress); err != nil {
			return nil, none, err
		}
	}
	if progress != nil {
		progress(domain.RuntimeSetupProgress{Phase: "verifying"})
	}
	if err := ctx.Err(); err != nil {
		return nil, none, err
	}

	bin, env, err := a.executable(ctx)
	if err != nil {
		return nil, none, err
	}
	loginEnv := append(buildSubscriptionEnv(env, a.claudeConfigDir(), false), "NO_COLOR=1", "BROWSER=/usr/bin/true")

	cmd := exec.Command(bin, "auth", "login", "--claudeai")
	if home, hErr := os.UserHomeDir(); hErr == nil && home != "" {
		cmd.Dir = home
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Env = loginEnv

	output, writer, err := os.Pipe()
	if err != nil {
		return nil, none, err
	}
	cmd.Stdout, cmd.Stderr = writer, writer
	input, err := cmd.StdinPipe()
	if err == nil {
		err = cmd.Start()
	}
	_ = writer.Close()
	if err != nil {
		_ = output.Close()
		if input != nil {
			_ = input.Close()
		}
		return nil, none, errors.New("无法启动设备上的 Claude Code 登录")
	}

	login := &claudeTerminalSignIn{
		adapter: a,
		binary:  bin,
		env:     loginEnv,
		cmd:     cmd,
		input:   input,
		done:    make(chan struct{}),
	}
	link := make(chan string, 1)
	go func() {
		defer output.Close()
		var window strings.Builder
		buf := make([]byte, 4096)
		for {
			n, readErr := output.Read(buf)
			if n > 0 {
				window.Write(buf[:n])
				if window.Len() > claudeAuthOutputBufferLimit {
					s := window.String()
					window.Reset()
					window.WriteString(s[len(s)-claudeAuthOutputBufferLimit:])
				}
				if found, ok := extractClaudeAuthURL(window.String()); ok {
					select {
					case link <- found:
					default:
					}
				}
			}
			if readErr != nil {
				return
			}
		}
	}()
	go func() {
		login.waitErr = cmd.Wait()
		_ = output.Close()
		close(login.done)
	}()

	waitURL := time.NewTimer(claudeAuthURLWaitTimeout)
	defer waitURL.Stop()
	select {
	case login.challenge = <-link:
		return login, domain.SignInChallenge{URL: login.challenge, ManualCode: true}, nil
	case <-login.done:
		if login.waitErr == nil {
			return login, none, nil
		}
		return nil, none, errors.New("Claude Code 登录已结束")
	case <-waitURL.C:
		_ = login.Cancel(context.Background())
		return nil, none, errors.New("等待 Claude Code 授权链接超时")
	case <-ctx.Done():
		_ = login.Cancel(context.Background())
		return nil, none, ctx.Err()
	}
}

func (l *claudeTerminalSignIn) SubmitCode(ctx context.Context, input string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.sent || l.challenge == "" {
		return errors.New("当前登录已提交授权信息")
	}
	code := strings.TrimSpace(input)
	if code == "" || len(code) > 4096 || strings.ContainsAny(input, "\r\n\x00") {
		return errors.New("请输入有效的 Claude 授权码")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case <-l.done:
		return errors.New("当前登录已结束")
	default:
	}
	if pipe, ok := l.input.(interface{ SetWriteDeadline(time.Time) error }); ok {
		_ = pipe.SetWriteDeadline(time.Now().Add(3 * time.Second))
	}
	l.sent = true
	_, err := io.WriteString(l.input, code+"\n")
	_ = l.input.Close()
	if err != nil {
		return &harness.DeliveryError{Uncertain: true, Message: "授权信息提交待核对"}
	}
	return nil
}

func (l *claudeTerminalSignIn) Wait(ctx context.Context) (domain.Readiness, error) {
	select {
	case <-ctx.Done():
		_ = l.Cancel(context.Background())
		return domain.Readiness{}, ctx.Err()
	case <-l.done:
	}
	if l.waitErr != nil {
		return domain.Readiness{}, errors.New("Claude Code 未确认授权")
	}
	status, known, err := probeCLIAuthStatus(ctx, l.binary, l.env)
	if err != nil || !known {
		return domain.Readiness{}, errors.New("Claude Code 未确认登录状态，请重新检测")
	}
	account, authenticated := resolveSubscriptionAccount(&status, nil)
	if !authenticated || account == nil {
		return domain.Readiness{}, errors.New("Claude Code 未确认此账号的登录凭据")
	}

	probeCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	rt, err := l.adapter.Start(probeCtx, harness.StartOptions{CatalogOnly: true, RefreshCatalog: true})
	if err != nil {
		return domain.Readiness{}, &harness.SetupError{
			Account: account,
			Message: "已登录，模型目录暂未确认，请重新检测",
		}
	}
	defer rt.Close(context.Background())
	return rt.Readiness(), nil
}

func (l *claudeTerminalSignIn) Cancel(ctx context.Context) error {
	select {
	case <-l.done:
		return nil
	default:
	}
	_ = l.input.Close()
	if l.cmd != nil && l.cmd.Process != nil {
		_ = syscall.Kill(-l.cmd.Process.Pid, syscall.SIGKILL)
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-l.done:
		return nil
	}
}
