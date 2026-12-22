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
	if err == nil && s == nil {
		var result domain.PluginPanel
		err = json.Unmarshal(line, &result)
		if err == nil && out != nil {
			*out = result
		}
	} else if err == nil {
		var h struct {
			Status int
			Type   string
		}
		if json.Unmarshal(line, &h) != nil || h.Status < 200 || h.Status >= 600 {
			err = failed
		} else {
			if h.Type != "text/event-stream" {
				h.Type = "application/json"
			}
			s.head(h.Status, h.Type)
			if h.Status >= 300 {
				err = failed
			} else {
				_, err = io.Copy(s.dst, rd)
			}
		}
	}
	if err != nil {
		cancel()
	}
	wait := cmd.Wait()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return errors.New("插件执行超时")
	}
	if wait != nil || err != nil {
		return failed
	}
	return nil
}
