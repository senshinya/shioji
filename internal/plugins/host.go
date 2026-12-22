package plugins

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"shioji/internal/domain"
)

// The provider keeps its own loader and credentials in memory. Each invocation
// has an independent connection for cancellation and stream backpressure.
type providerHost struct {
	cmd    *exec.Cmd
	done   chan struct{}
	client http.Client
	idle   *time.Timer
}

func (m *Manager) host(node string, p domain.Plugin) (*providerHost, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil, failed
	}
	if h := m.hosts[p.ID]; h != nil {
		if h.idle != nil {
			h.idle.Stop()
			h.idle = nil
		}
		return h, nil
	}
	// A short private path also fits macOS's sockaddr_un when TMPDIR is long.
	dir, err := os.MkdirTemp("/tmp", "shioji-provider-")
	if err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "rpc")
	keep := false
	defer func() {
		if !keep {
			os.RemoveAll(dir)
		}
	}()
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return nil, err
	}
	defer listener.Close()
	listener.SetUnlinkOnClose(false)
	fd, err := listener.File()
	if err != nil {
		return nil, err
	}
	defer fd.Close()
	cmd := exec.Command(node, "--input-type=module", "-e", runner, "serve")
	cmd.Dir, cmd.Env = m.dir(p), m.env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.ExtraFiles = []*os.File{fd}
	if _, err = cmd.StdinPipe(); err != nil {
		return nil, err
	}
	if err = cmd.Start(); err != nil {
		return nil, err
	}
	keep = true
	h := &providerHost{cmd: cmd, done: make(chan struct{})}
	h.client.Transport = &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", path)
	}}
	m.hosts[p.ID] = h
	go func() {
		_ = cmd.Wait()
		os.RemoveAll(dir)
		close(h.done)
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.hosts[p.ID] == h {
			delete(m.hosts, p.ID)
		}
	}()
	return h, nil
}

func (h *providerHost) call(ctx context.Context, raw []byte) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://provider/", bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	resp, err := h.client.Do(req)
	if err != nil {
		return nil, err
	}
	return resp.Body, nil
}

func (m *Manager) stopHost(id string) {
	if h := m.hosts[id]; h != nil {
		delete(m.hosts, id)
		if h.idle != nil {
			h.idle.Stop()
		}
		select {
		case <-h.done:
		default:
			_ = syscall.Kill(-h.cmd.Process.Pid, syscall.SIGKILL)
			<-h.done
		}
	}
}

// HoldProvider protects the old generation between calls of accepted turns.
func (m *Manager) idleHost(id string) {
	h := m.hosts[id]
	if h == nil || m.active[id] > 0 || m.draining[id] > 0 {
		return
	}
	if !m.db.Installed[id].Config.Enabled {
		m.stopHost(id)
		return
	}
	if h.idle == nil {
		var timer *time.Timer
		timer = time.AfterFunc(10*time.Minute, func() {
			m.mu.Lock()
			defer m.mu.Unlock()
			if m.hosts[id] == h && h.idle == timer && m.active[id] == 0 && m.draining[id] == 0 {
				m.stopHost(id)
			}
		})
		h.idle = timer
	}
}

func (m *Manager) Close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closed = true
	for id := range m.hosts {
		m.stopHost(id)
	}
}
