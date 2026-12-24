// Package transport opens authenticated byte streams to device-owned workers.
package transport

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

type SSH struct {
	RelayID        string `json:"relayId,omitempty"`
	RelayName      string `json:"relayName,omitempty"`
	RelayTarget    string `json:"relayTarget,omitempty"`
	LinuxArch      string `json:"linuxArch,omitempty"`
	TailnetPeer    string `json:"tailnetPeer,omitempty"`
	ProxySocket    string `json:"-"`
	Target         string `json:"target"`
	Port           int    `json:"port,omitempty"`
	Worker         string `json:"worker"`
	StateDirectory string `json:"stateDirectory,omitempty"`
}

var sshTarget = regexp.MustCompile(`^[A-Za-z0-9_.@:%\[\]-]+$`)

func (s SSH) Validate() error {
	if s.RelayID != "" {
		return errors.New("请在中转设备上操作")
	}
	if s.Target == "" || len(s.Target) > 255 || strings.HasPrefix(s.Target, "-") || !sshTarget.MatchString(s.Target) {
		return errors.New("SSH 地址应为用户名@主机或 SSH 别名")
	}
	if s.Port < 0 || s.Port > 65535 {
		return errors.New("SSH 端口必须在 1–65535 之间")
	}
	return nil
}
func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'" }
func (s SSH) command(ctx context.Context, remote string) (*exec.Cmd, error) {
	args, err := s.arguments()
	if err != nil {
		return nil, err
	}
	args = append(args, "--", s.Target, remote)
	return exec.CommandContext(ctx, "/usr/bin/ssh", args...), nil
}
func (s SSH) arguments() ([]string, error) {
	if err := s.Validate(); err != nil {
		return nil, err
	}
	route, err := s.proxyArguments()
	if err != nil {
		return nil, err
	}
	args := append(route, []string{"-T", "-o", "BatchMode=yes", "-o", "StrictHostKeyChecking=yes", "-o", "ClearAllForwardings=yes", "-o", "ForwardAgent=no", "-o", "ConnectTimeout=8", "-o", "ServerAliveInterval=10", "-o", "ServerAliveCountMax=3", "-o", "LogLevel=ERROR"}...)
	if s.Port != 0 {
		args = append(args, "-p", strconv.Itoa(s.Port))
	}
	return args, nil
}

// ErrWorkerUnavailable indicates that the SSH transport, host verification, and
// authentication succeeded, while the remote shioji-worker bridge command failed.
var ErrWorkerUnavailable = errors.New("远端执行服务未响应")

func IsWorkerUnavailable(err error) bool {
	return errors.Is(err, ErrWorkerUnavailable)
}

func workerUnavailableError(stderr string, cause error) error {
	detail := strings.TrimSpace(stderr)
	if detail != "" {
		if cause != nil {
			return fmt.Errorf("%w：%s (%v)", ErrWorkerUnavailable, detail, cause)
		}
		return fmt.Errorf("%w：%s", ErrWorkerUnavailable, detail)
	}
	if cause != nil {
		return fmt.Errorf("%w (%v)", ErrWorkerUnavailable, cause)
	}
	return ErrWorkerUnavailable
}

const DefaultMacWorkerPath = "/Applications/Shioji.app/Contents/MacOS/shioji-worker"

// StableWorkerPath keeps a Mac's discovered build out of saved SSH routes.
// Only recognize Shioji's own content-addressed paths, relative to the
// verified state directory. Custom executables and Linux entries stay intact.
func StableWorkerPath(worker, directory string) string {
	if worker == DefaultMacWorkerPath || !path.IsAbs(directory) || !strings.HasSuffix(worker, "/shioji-worker") {
		return worker
	}
	digest := path.Base(path.Dir(worker))
	staged, err := StagedWorkerPath(directory, digest)
	if err != nil {
		return worker
	}
	if worker == staged || (strings.HasSuffix(directory, "/Library/Application Support/Shioji/worker") &&
		worker == path.Join(path.Dir(directory), "Runtime/development", digest, "shioji-worker")) {
		return DefaultMacWorkerPath
	}
	return worker
}

// WorkerBridgeCommand is shared by OpenSSH and mobile SSH. A Mac can also
// run without an installed app. Resolve that case on the owning device,
// without running --ensure or changing the worker selection.
func WorkerBridgeCommand(worker, directory string, relay bool) string {
	mode := " --bridge"
	if relay {
		mode = " --relay-bridge"
	}
	worker = StableWorkerPath(worker, directory)
	if directory == "" {
		return shellQuote(worker) + mode
	}
	if worker != DefaultMacWorkerPath {
		return shellQuote(worker) + mode + " --state-dir " + shellQuote(directory)
	}
	script := "set -eu\ndirectory=" + shellQuote(directory) + `
use_worker() {
  [ -f "$1" ] && [ ! -L "$1" ] || exit 1
  /usr/bin/codesign --verify --strict "$1"
  exec "$1"` + mode + ` --state-dir "$directory"
}
[ -d "$directory" ] && [ ! -L "$directory" ] || exit 1
[ "$(/usr/bin/stat -f %u:%Lp "$directory")" = "$(/usr/bin/id -u):700" ]
` + selectedMacWorker + `
if [ -x ` + DefaultMacWorkerPath + ` ]; then use_worker ` + DefaultMacWorkerPath + `; fi
` + runningMacWorker + `
use_worker "$HOME/Applications/Shioji.app/Contents/MacOS/shioji-worker"`
	return "/bin/sh -c " + shellQuote(script)
}

func (s SSH) Dial(ctx context.Context) (net.Conn, error) {
	return s.dialBridge(ctx, false)
}
func (s SSH) DialRelay(ctx context.Context) (net.Conn, error) {
	return s.dialBridge(ctx, true)
}
func (s SSH) dialBridge(ctx context.Context, relay bool) (net.Conn, error) {
	if !strings.HasPrefix(s.Worker, "/") || strings.ContainsAny(s.Worker+s.StateDirectory, "\x00\r\n") {
		return nil, errors.New("远端 worker 路径无效，请重新检查设备")
	}
	remote := WorkerBridgeCommand(s.Worker, s.StateDirectory, relay)
	cmd, err := s.command(ctx, remote)
	if err != nil {
		return nil, err
	}
	conn, err := dialProcess(cmd)
	if err != nil {
		return nil, err
	}
	conn.classifySSH = true
	return conn, nil
}

type processConn struct {
	input, output *os.File
	cmd           *exec.Cmd
	done          chan struct{}
	err           error
	stderr        bytes.Buffer
	once          sync.Once
	classifySSH   bool
}

func dialProcess(cmd *exec.Cmd) (*processConn, error) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setpgid = true
	cmd.WaitDelay = 2 * time.Second
	if cmd.Cancel != nil {
		cmd.Cancel = func() error {
			if cmd.Process == nil {
				return os.ErrProcessDone
			}
			return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
	}
	input, writer, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	reader, output, err := os.Pipe()
	if err != nil {
		input.Close()
		writer.Close()
		return nil, err
	}
	c := &processConn{input: writer, output: reader, cmd: cmd, done: make(chan struct{})}
	cmd.Stdin = input
	cmd.Stdout = output
	cmd.Stderr = &boundedWriter{w: &c.stderr, remaining: 8192}
	err = cmd.Start()
	input.Close()
	output.Close()
	if err != nil {
		writer.Close()
		reader.Close()
		return nil, err
	}
	go func() { c.err = cmd.Wait(); close(c.done) }()
	return c, nil
}
func (c *processConn) classifyErr(err error) error {
	if c.classifySSH && !os.IsTimeout(err) {
		timer := time.NewTimer(350 * time.Millisecond)
		select {
		case <-c.done:
			timer.Stop()
			if c.err != nil {
				var exitErr *exec.ExitError
				// OpenSSH exits 255 for transport, host-key, or authentication
				// failures; exit codes 1..254 are returned by the remote command.
				if errors.As(c.err, &exitErr) && exitErr.ExitCode() > 0 && exitErr.ExitCode() != 255 {
					return workerUnavailableError(c.stderr.String(), c.err)
				}
				return fmt.Errorf("SSH 连接失败：%s (%w)", strings.TrimSpace(c.stderr.String()), c.err)
			}
			return workerUnavailableError(c.stderr.String(), err)
		case <-timer.C:
		}
		return err
	}
	select {
	case <-c.done:
		if c.err != nil {
			return fmt.Errorf("SSH 连接失败：%s (%w)", strings.TrimSpace(c.stderr.String()), c.err)
		}
	default:
	}
	return err
}

func (c *processConn) Read(p []byte) (int, error) {
	n, err := c.output.Read(p)
	if err != nil {
		err = c.classifyErr(err)
	}
	return n, err
}
func (c *processConn) Write(p []byte) (int, error) {
	n, err := c.input.Write(p)
	if err != nil {
		err = c.classifyErr(err)
	}
	return n, err
}
func (c *processConn) CloseWrite() error { return c.input.Close() }
func (c *processConn) Close() error {
	c.once.Do(func() { c.input.Close(); c.output.Close(); syscall.Kill(-c.cmd.Process.Pid, syscall.SIGKILL); <-c.done })
	return nil
}
func (c *processConn) LocalAddr() net.Addr  { return &net.UnixAddr{Name: "ssh-stdin", Net: "pipe"} }
func (c *processConn) RemoteAddr() net.Addr { return &net.UnixAddr{Name: "ssh-stdout", Net: "pipe"} }
func (c *processConn) SetDeadline(t time.Time) error {
	return errors.Join(c.SetReadDeadline(t), c.SetWriteDeadline(t))
}
func (c *processConn) SetReadDeadline(t time.Time) error  { return c.output.SetReadDeadline(t) }
func (c *processConn) SetWriteDeadline(t time.Time) error { return c.input.SetWriteDeadline(t) }

type boundedWriter struct {
	w         io.Writer
	remaining int
}

func (w *boundedWriter) Write(p []byte) (int, error) {
	n := len(p)
	if len(p) > w.remaining {
		p = p[:w.remaining]
	}
	written, err := w.w.Write(p)
	w.remaining -= written
	return n, err
}

// Tailnet routes fail closed. Multiplexing and jump hosts must never bypass the
// private proxy, even when present in a user's OpenSSH configuration.
func (s SSH) proxyArguments() ([]string, error) {
	if s.TailnetPeer == "" {
		if s.ProxySocket != "" {
			return nil, errors.New("Tailnet 私有桥缺少设备节点标识，请重新连接网络")
		}
		return nil, nil
	}
	if !strings.HasPrefix(s.ProxySocket, "/") || strings.ContainsAny(s.ProxySocket, "\x00\r\n%") {
		return nil, errors.New("Tailnet 连接尚未准备，请重新连接网络")
	}
	port := s.Port
	if port == 0 {
		port = 22
	}
	return []string{"-o", "Port=" + strconv.Itoa(port), "-o", "ProxyCommand=/usr/bin/nc -U " + shellQuote(s.ProxySocket), "-o", "ProxyJump=none", "-o", "ControlMaster=no", "-o", "ControlPath=none"}, nil
}

// InteractiveShellCommand builds an interactive OpenSSH command for a remote
// terminal PTY. Host verification stays strict, forwarding and local command
// execution stay disabled, and Tailnet routes fail closed through ProxySocket.
func (s SSH) InteractiveShellCommand(workdir string) ([]string, error) {
	if err := s.Validate(); err != nil {
		return nil, err
	}
	route, err := s.proxyArguments()
	if err != nil {
		return nil, err
	}
	workdir = strings.TrimSpace(workdir)
	if strings.ContainsAny(workdir, "\x00\r\n") {
		return nil, errors.New("远端工作区路径无效")
	}
	args := []string{"/usr/bin/ssh", "-tt"}
	args = append(args, route...)
	args = append(args,
		"-o", "StrictHostKeyChecking=yes",
		"-o", "PermitLocalCommand=no",
		"-o", "ClearAllForwardings=yes",
		"-o", "ForwardAgent=no",
		"-o", "RemoteCommand=none",
		"-o", "ConnectTimeout=8",
		"-o", "ServerAliveInterval=10",
		"-o", "ServerAliveCountMax=3",
	)
	if s.Port != 0 {
		args = append(args, "-p", strconv.Itoa(s.Port))
	}
	args = append(args, "--", s.Target)
	if workdir != "" {
		args = append(args, "cd -- "+shellQuote(workdir)+" || cd ~; exec \"${SHELL:-/bin/sh}\" -l")
	}
	return args, nil
}
