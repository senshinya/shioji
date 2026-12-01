//go:build (darwin && !ios) || (linux && !android)

package worker

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"shioji/internal/protocol"
)

type workerPTY struct {
	master *os.File
	cmd    *exec.Cmd
}

func startWorkerPTY(req protocol.TerminalOpenRequest) (*workerPTY, error) {
	shell := strings.TrimSpace(os.Getenv("SHELL"))
	if shell == "" {
		if runtime.GOOS == "darwin" {
			shell = "/bin/zsh"
		} else {
			shell = "/bin/sh"
		}
	}
	if _, err := os.Stat(shell); err != nil {
		shell = "/bin/sh"
	}

	dir := req.Workdir
	if dir != "" {
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			dir = ""
		}
	}
	if dir == "" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			dir = home
		}
	}

	master, slaveName, err := openPTYMaster()
	if err != nil {
		return nil, err
	}
	slave, err := os.OpenFile(slaveName, os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		_ = master.Close()
		return nil, fmt.Errorf("pty: opening %s: %w", slaveName, err)
	}
	defer slave.Close()

	widthPx := req.Cols * req.CellWidth
	heightPx := req.Rows * req.CellHeight
	if err := setPTYSize(master, req.Cols, req.Rows, widthPx, heightPx); err != nil {
		_ = master.Close()
		return nil, err
	}

	env := buildWorkerPTYEnv(req.Term)
	cmd := &exec.Cmd{
		Path:   shell,
		Args:   []string{"-" + filepath.Base(shell)},
		Dir:    dir,
		Env:    env,
		Stdin:  slave,
		Stdout: slave,
		Stderr: slave,
		SysProcAttr: &syscall.SysProcAttr{
			Setsid:  true,
			Setctty: true,
			Ctty:    0,
		},
	}
	if err := cmd.Start(); err != nil {
		_ = master.Close()
		return nil, err
	}
	return &workerPTY{master: master, cmd: cmd}, nil
}

func buildWorkerPTYEnv(term string) []string {
	base := os.Environ()
	out := make([]string, 0, len(base)+3)
	hasLang := false
	for _, entry := range base {
		switch {
		case strings.HasPrefix(entry, "TERM="),
			strings.HasPrefix(entry, "COLORTERM="):
			continue
		case strings.HasPrefix(entry, "LANG="),
			strings.HasPrefix(entry, "LC_ALL="):
			hasLang = true
		}
		out = append(out, entry)
	}
	out = append(out, "TERM="+term, "COLORTERM=truecolor")
	if !hasLang {
		out = append(out, "LANG=en_US.UTF-8")
	}
	return out
}

func (p *workerPTY) Read(b []byte) (int, error) {
	for {
		n, err := p.master.Read(b)
		if n > 0 {
			return n, nil
		}
		if err == nil {
			return 0, nil
		}
		if errors.Is(err, syscall.EAGAIN) || errors.Is(err, syscall.EINTR) {
			if werr := waitPTYReadable(p.master); werr != nil {
				return 0, werr
			}
			continue
		}
		if errors.Is(err, syscall.EIO) || errors.Is(err, os.ErrClosed) {
			return 0, io.EOF
		}
		return 0, err
	}
}

func (p *workerPTY) Write(b []byte) (int, error) {
	return p.master.Write(b)
}

func (p *workerPTY) Resize(cols, rows, widthPx, heightPx int) error {
	return setPTYSize(p.master, cols, rows, widthPx, heightPx)
}

func (p *workerPTY) Wait() int {
	err := p.cmd.Wait()
	if err == nil {
		return 0
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		if ws, ok := exitErr.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			return 128 + int(ws.Signal())
		}
		return exitErr.ExitCode()
	}
	return 1
}

func (p *workerPTY) Hangup() {
	if p.cmd != nil && p.cmd.Process != nil {
		_ = syscall.Kill(-p.cmd.Process.Pid, syscall.SIGHUP)
	}
	_ = p.master.Close()
}

func (p *workerPTY) Kill() {
	if p.cmd != nil && p.cmd.Process != nil {
		if err := syscall.Kill(-p.cmd.Process.Pid, syscall.SIGKILL); err != nil {
			_ = p.cmd.Process.Kill()
		}
	}
}

func setPTYSize(f *os.File, cols, rows, widthPx, heightPx int) error {
	ws := struct{ row, col, xpixel, ypixel uint16 }{
		row:    clampPTYUint16(rows),
		col:    clampPTYUint16(cols),
		xpixel: clampPTYUint16(widthPx),
		ypixel: clampPTYUint16(heightPx),
	}
	return ptyIOCTL(f, syscall.TIOCSWINSZ, unsafe.Pointer(&ws))
}

func clampPTYUint16(v int) uint16 {
	if v < 0 {
		return 0
	}
	if v > 0xFFFF {
		return 0xFFFF
	}
	return uint16(v)
}

func ptyIOCTL(f *os.File, req uintptr, arg unsafe.Pointer) error {
	c, err := f.SyscallConn()
	if err != nil {
		return err
	}
	var errno syscall.Errno
	if err := c.Control(func(fd uintptr) {
		_, _, errno = syscall.Syscall(syscall.SYS_IOCTL, fd, req, uintptr(arg))
	}); err != nil {
		return err
	}
	if errno != 0 {
		return errno
	}
	return nil
}
