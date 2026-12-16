package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"shioji/internal/domain"
	"shioji/internal/protocol"
	"shioji/internal/transport"
)

// The GUI owns the outbound SSH process so the same aliases, agent and
// enterprise login environment apply as when connecting from this Mac.
type relayGrant struct {
	target protocol.RelayTarget
	ssh    transport.SSH
	open   func(context.Context, transport.SSH) (net.Conn, error)
	ctx    context.Context
	cancel context.CancelFunc
}
type relayHost struct {
	owner    string
	listener net.Listener
	grants   map[string]*relayGrant // guarded by deviceFleet.mu
}

func (d DeviceConnection) DirectSSH() (transport.SSH, bool) {
	if s := d.ActiveSSH(); s.RelayID == "" && s.Target != "" {
		return s, true
	}
	for _, r := range d.Normalized().Routes {
		if r.SSH.RelayID == "" && r.SSH.Target != "" {
			return r.SSH, true
		}
	}
	return transport.SSH{}, false
}

func (c *Controller) relaySSH(via string) (transport.SSH, error) {
	c.fleet.mu.RLock()
	defer c.fleet.mu.RUnlock()
	for _, src := range c.fleet.sources {
		if src.connection.DeviceID != via || via == "" {
			continue
		}
		if paths := src.controller.paths; paths != nil {
			if s, ok := paths.ssh(paths.active()); ok && s.RelayID == "" {
				return c.TailnetSSH(s)
			}
		}
		if s, ok := src.connection.DirectSSH(); ok {
			return c.TailnetSSH(s)
		}
	}
	return transport.SSH{}, errors.New("中转设备不可用")
}
func (c *Controller) relayDial(via string) protocol.RelayDial {
	return func(ctx context.Context) (net.Conn, error) {
		s, err := c.relaySSH(via)
		if err != nil {
			return nil, err
		}
		return s.DialRelay(ctx)
	}
}
func (c *Controller) RelayTargets(ctx context.Context, via string) ([]protocol.RelayTarget, error) {
	return protocol.RelayTargets(ctx, c.relayDial(via), via)
}
func (c *Controller) CheckRelay(ctx context.Context, via, name string, target protocol.RelayTarget) (DeviceConnection, error) {
	conn, err := protocol.OpenRelay(ctx, c.relayDial(via), via, target.DeviceID)
	if err != nil {
		return DeviceConnection{}, err
	}
	defer conn.Close()
	if _, err = protocol.Connect(ctx, conn, target.DeviceID); err != nil {
		return DeviceConnection{}, err
	}
	s := transport.SSH{RelayID: via, RelayName: name, RelayTarget: target.DeviceID}
	return DeviceConnection{ID: domain.NewID(), DeviceID: target.DeviceID, Name: target.Name, SSH: s}.Normalized(), nil
}

func listenRelay(dir string) (net.Listener, error) {
	info, err := os.Stat(dir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return nil, errors.New("中转需要私有的执行服务目录")
	}
	path := filepath.Join(dir, "via.sock")
	l, err := net.Listen("unix", path)
	if errors.Is(err, syscall.EADDRINUSE) {
		// Only reclaim an abandoned socket, never another running instance.
		if st, e := os.Lstat(path); e == nil && st.Mode()&os.ModeSocket != 0 {
			probe, e := net.DialTimeout("unix", path, time.Second)
			if e == nil {
				probe.Close()
			} else if errors.Is(e, syscall.ECONNREFUSED) && os.Remove(path) == nil {
				return net.Listen("unix", path)
			}
		}
	}
	return l, err
}

// Called serially by runDevices. Revoke the entire generation on disable
// or route replacement, including stream opens still waiting for SSH.
func (c *Controller) configureRelay(ctx context.Context, d DeviceConnection) error {
	f := c.fleet
	f.mu.Lock()
	defer f.mu.Unlock()
	h := &f.relay
	s, direct := d.DirectSSH()
	allowed := direct && d.DeviceID != "" && d.RelayOwner != "" && d.RelayOwner != d.DeviceID
	if old := h.grants[d.DeviceID]; old != nil {
		if allowed && d.RelayOwner == h.owner && old.ssh == s {
			old.target.Name = d.Name
			return nil
		}
		old.cancel()
		delete(h.grants, d.DeviceID)
	}
	if !allowed {
		return nil
	}
	if h.listener == nil {
		l, err := listenRelay(c.Directory)
		if err != nil {
			return err
		}
		h.listener = l
		h.owner = d.RelayOwner
		h.grants = make(map[string]*relayGrant)
		go func() {
			defer l.Close()
			stop := context.AfterFunc(ctx, func() { l.Close() })
			defer stop()
			for {
				conn, err := l.Accept()
				if err != nil {
					return
				}
				go c.serveRelay(ctx, conn, d.RelayOwner)
			}
		}()
	}
	if h.owner != d.RelayOwner {
		return errors.New("中转设备身份已变化")
	}
	source := f.sources[d.ID]
	if source == nil || source.connection.DeviceID != d.DeviceID || source.controller.paths == nil || source.controller.paths.open == nil {
		return errors.New("设备连接已变化")
	}
	life, cancel := context.WithCancel(ctx)
	h.grants[d.DeviceID] = &relayGrant{protocol.RelayTarget{DeviceID: d.DeviceID, Name: d.Name}, s, source.controller.paths.open, life, cancel}
	return nil
}

func (c *Controller) serveRelay(ctx context.Context, conn net.Conn, owner string) {
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	codec, epoch, err := protocol.Welcome(conn, owner)
	if err != nil {
		return
	}
	conn.SetDeadline(time.Now().Add(15 * time.Second))
	var req protocol.Frame
	if codec.Read(&req) != nil || req.DeviceID != owner || req.Epoch != epoch || req.ID == "" || req.Type != "command" {
		return
	}
	res := protocol.Frame{Type: "result", ID: req.ID, Epoch: epoch, DeviceID: owner}
	f := c.fleet
	switch req.Method {
	case protocol.RelayList:
		var targets []protocol.RelayTarget
		f.mu.RLock()
		for _, grant := range f.relay.grants {
			targets = append(targets, grant.target)
		}
		f.mu.RUnlock()
		sort.Slice(targets, func(i, j int) bool {
			if targets[i].Name == targets[j].Name {
				return targets[i].DeviceID < targets[j].DeviceID
			}
			return targets[i].Name < targets[j].Name
		})
		res.Body, _ = json.Marshal(targets)
		codec.Write(res)
	case protocol.RelayOpen:
		var id string
		if json.Unmarshal(req.Body, &id) != nil {
			return
		}
		f.mu.RLock()
		grant := f.relay.grants[id]
		f.mu.RUnlock()
		if grant == nil {
			res.Error = "中转访问已关闭"
			codec.Write(res)
			return
		}
		end := context.AfterFunc(grant.ctx, func() { conn.Close() })
		defer end()
		target, err := grant.open(grant.ctx, grant.ssh)
		if err != nil {
			res.Error = "无法连接目标设备"
			codec.Write(res)
			return
		}
		defer target.Close()
		if codec.Write(res) != nil {
			return
		}
		pipeRelay(codec.UnwrapConn(conn), target, id)
	}
}
func pipeRelay(client, target net.Conn, id string) {
	// Bind the first inner handshake to the granted worker before switching to
	// opaque forwarding (including compressed events and binary attachments).
	deadline := time.Now().Add(15 * time.Second)
	client.SetDeadline(deadline)
	target.SetDeadline(deadline)
	front, back := protocol.NewCodec(client, client), protocol.NewCodec(target, target)
	var hello, welcome protocol.Frame
	if front.Read(&hello) != nil || hello.Type != "hello" || hello.DeviceID != id || back.Write(hello) != nil {
		return
	}
	if err := back.Read(&welcome); err != nil {
		front.Write(protocol.Frame{Type: "error", ErrorCode: relayFailure(err), Nonce: hello.Nonce})
		return
	}
	if welcome.Type != "welcome" || welcome.DeviceID != id || welcome.Nonce != hello.Nonce || front.Write(welcome) != nil {
		return
	}
	client.SetDeadline(time.Time{})
	target.SetDeadline(time.Time{})
	in, out := front.UnwrapConn(client), back.UnwrapConn(target)
	go func() { io.Copy(out, in); target.Close() }()
	io.Copy(in, out)
}

// RelayMessage keeps transport diagnostics out of the compact device row.
func RelayMessage(detail string) string {
	for _, message := range []string{"中转访问已关闭", "请在中转设备上重新登录", "目标设备执行服务未响应", "中转设备无法连接目标设备"} {
		if strings.Contains(detail, message) {
			return message
		}
	}
	return "请检查中转设备的连接"
}

func relayFailure(err error) string {
	if transport.IsWorkerUnavailable(err) {
		return "relayWorker"
	}
	if strings.Contains(strings.ToLower(err.Error()), "permission denied (") {
		return "relayAuth"
	}
	return "relayUnavailable"
}
