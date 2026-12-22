package plugins

import (
	"bufio"
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"syscall"
	"time"

	"shioji/internal/domain"
	"shioji/internal/systemexec"
)

//go:embed runner.mjs
var runner string
var failed = errors.New("插件执行失败，请检查入口、依赖和设备登录状态")

func (m *Manager) Run(ctx context.Context, id string, in Invocation) (out domain.PluginPanel, err error) {
	p, done, err := m.begin(id, in)
	if err != nil {
		return out, err
	}
	defer func() { done(err != nil) }()
	err = m.invoke(ctx, m.dir(p), p, in, nil, &out)
	if err == nil && (in.Kind == "models" || in.Kind == "probe") && len(out.Models) == 0 {
		err = errors.New("供应商未返回可用模型")
	}
	return
}

type stream struct {
	head func(int, string)
	dst  io.Writer
}

func (m *Manager) Stream(ctx context.Context, id string, body []byte, head func(int, string), dst io.Writer) (err error) {
	in := Invocation{Kind: "responses", Body: string(body)}
	p, done, err := m.begin(id, in)
	if err != nil {
		return err
	}
	defer func() { done(err != nil) }()
	return m.invoke(ctx, m.dir(p), p, in, &stream{head, dst}, nil)
}
func (m *Manager) invoke(ctx context.Context, dir string, p domain.Plugin, in Invocation, s *stream, out *domain.PluginPanel) error {
	node, err := systemexec.LookPath("node", m.env)
	if err != nil {
		return errors.New("设备未找到 Node.js，请安装 Node.js 22 或更新版本")
	}
	if in.Kind != "check" {
		if err = os.MkdirAll(m.data(p.ID), 0700); err != nil {
			return err
		}
	}
	timeout := 45 * time.Second
	if s != nil {
		timeout = 30 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	raw, err := json.Marshal(map[string]any{"manifest": p.PluginManifest, "provider": p.Provider, "call": in, "data": m.data(p.ID), "settings": p.Config.Settings})
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, node, "--input-type=module", "-e", runner)
	cmd.Env = m.env
	cmd.Dir = dir
	cmd.Stdin = bytes.NewReader(raw)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err = cmd.Start(); err != nil {
		return err
	}
	rd := bufio.NewReaderSize(stdout, 512<<10)
	line, err := rd.ReadSlice('\n')
	var frame struct {
		domain.PluginPanel
		Status            int
		Type              string
		Error, UsageError *diagnostic
	}
	if err == nil {
		err = json.Unmarshal(line, &frame)
	}
	if err == nil {
		switch {
		case frame.Error != nil:
			err = &invocationError{status: frame.Status, message: m.diagnosticText(*frame.Error, failed.Error())}
		case s == nil:
			if frame.UsageError != nil {
				frame.Rows = append(frame.Rows, domain.PluginAction{ID: "额度", Name: m.diagnosticText(*frame.UsageError, "暂时无法读取")})
			}
			if out != nil {
				*out = frame.PluginPanel
			}
		case frame.Status < 200 || frame.Status >= 300:
			err = failed
		default:
			if frame.Type != "text/event-stream" {
				frame.Type = "application/json"
			}
			s.head(frame.Status, frame.Type)
			_, err = io.Copy(s.dst, rd)
		}
	}
	if err != nil {
		cancel()
	}
	wait := cmd.Wait()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return errors.New("插件执行超时")
	}
	if _, ok := err.(*invocationError); ok {
		return err
	}
	if wait != nil || err != nil {
		return failed
	}
	return nil
}
