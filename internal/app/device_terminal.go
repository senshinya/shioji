package app

import (
	"context"
	"errors"
	"net"
	"strings"

	"shioji/internal/protocol"
	"shioji/internal/transport"
)

// RemoteTerminalRoute describes the freshly resolved SSH route for opening an
// interactive terminal to a connected remote device.
type RemoteTerminalRoute struct {
	ConnectionID string
	DeviceID     string
	DeviceName   string
	SSH          transport.SSH
	RouteKind    string
	TargetLabel  string
}

// ResolveRemoteTerminal resolves the currently active SSH route for a remote
// device connection and refreshes any Tailnet private proxy socket right before
// opening or reconnecting an interactive SSH terminal.
func (c *Controller) ResolveRemoteTerminal(connectionID string, fallback DeviceConnection) (RemoteTerminalRoute, error) {
	if connectionID == "" || connectionID == "local" {
		return RemoteTerminalRoute{}, errors.New("仅支持向已连接的远程设备打开 SSH 终端")
	}
	fallback = fallback.Normalized()
	deviceID := fallback.DeviceID
	deviceName := strings.TrimSpace(fallback.Name)
	ssh := fallback.ActiveSSH()

	if c != nil && c.fleet != nil {
		c.fleet.mu.RLock()
		source := c.fleet.sources[connectionID]
		var child *Controller
		if source != nil {
			child = source.controller
			if deviceID == "" {
				deviceID = source.connection.DeviceID
			}
			if deviceName == "" {
				deviceName = strings.TrimSpace(source.connection.Name)
			}
			if ssh.Target == "" {
				ssh = source.connection.ActiveSSH()
			}
		}
		c.fleet.mu.RUnlock()
		if child != nil {
			if active := child.configuredSSH(); active != nil && active.Target != "" {
				ssh = *active
			}
		}
	}

	if ssh.Target == "" {
		return RemoteTerminalRoute{}, errors.New("未找到远程设备的 SSH 连接地址")
	}
	if c != nil {
		routed, err := c.TailnetSSH(ssh)
		if err != nil {
			return RemoteTerminalRoute{}, err
		}
		ssh = routed
	} else if ssh.TailnetPeer != "" && ssh.ProxySocket == "" {
		return RemoteTerminalRoute{}, errors.New("Tailnet 尚未启动")
	}
	if err := ssh.Validate(); err != nil {
		return RemoteTerminalRoute{}, err
	}

	kind := "直连 SSH"
	if ssh.TailnetPeer != "" {
		kind = "Tailnet"
	}
	if deviceName == "" {
		deviceName = ssh.Target
	}
	return RemoteTerminalRoute{
		ConnectionID: connectionID,
		DeviceID:     deviceID,
		DeviceName:   deviceName,
		SSH:          ssh,
		RouteKind:    kind,
		TargetLabel:  ssh.Target,
	}, nil
}

// OpenRemoteTerminalStream upgrades a fresh authenticated worker connection on
// the device's live active route into a worker-proxied interactive PTY stream.
// Returns protocol.ErrTerminalStreamUnsupported when the remote worker predates
// Minor 66 so desktop clients can fall back to direct interactive SSH.
func (c *Controller) OpenRemoteTerminalStream(ctx context.Context, connectionID string, fallback DeviceConnection, req protocol.TerminalOpenRequest) (*protocol.TerminalStream, RemoteTerminalRoute, error) {
	if connectionID == "" || connectionID == "local" {
		return nil, RemoteTerminalRoute{}, errors.New("仅支持向已连接的远程设备打开 SSH 终端")
	}
	if c == nil || c.fleet == nil {
		return nil, RemoteTerminalRoute{}, protocol.ErrTerminalStreamUnsupported
	}

	fallback = fallback.Normalized()
	c.fleet.mu.RLock()
	source := c.fleet.sources[connectionID]
	var (
		owner      *Controller
		life       context.Context
		deviceID   string
		deviceName string
		sshCfg     transport.SSH
	)
	if source != nil {
		owner = source.controller
		life = source.ctx
		deviceID = source.connection.DeviceID
		deviceName = strings.TrimSpace(source.connection.Name)
		sshCfg = source.connection.ActiveSSH()
	}
	c.fleet.mu.RUnlock()

	if owner == nil {
		return nil, RemoteTerminalRoute{}, errors.New("未找到该远程设备的活跃连接")
	}
	if deviceID == "" {
		deviceID = fallback.DeviceID
	}
	if deviceID == "" {
		deviceID = owner.ExpectedDeviceID
	}
	if deviceName == "" {
		deviceName = strings.TrimSpace(fallback.Name)
	}
	if active := owner.configuredSSH(); active != nil && active.Target != "" {
		sshCfg = *active
	} else if sshCfg.Target == "" {
		sshCfg = fallback.ActiveSSH()
	}

	kind := "直连 SSH"
	if sshCfg.TailnetPeer != "" {
		kind = "Tailnet"
	}
	if deviceName == "" {
		deviceName = sshCfg.Target
	}
	route := RemoteTerminalRoute{
		ConnectionID: connectionID,
		DeviceID:     deviceID,
		DeviceName:   deviceName,
		SSH:          sshCfg,
		RouteKind:    kind,
		TargetLabel:  sshCfg.Target,
	}

	dial := func(callCtx context.Context) (net.Conn, error) {
		streamLife := life
		if streamLife == nil {
			streamLife = context.Background()
		}
		if streamLife.Err() != nil {
			return nil, streamLife.Err()
		}
		if owner.paths != nil && owner.paths.open != nil {
			return owner.paths.dialStream(streamLife)
		}
		if owner.Dial != nil {
			return owner.Dial(streamLife)
		}
		return nil, errors.New("设备连接尚未就绪")
	}

	stream, err := protocol.OpenTerminal(ctx, dial, deviceID, req)
	if err != nil {
		return nil, route, err
	}
	return stream, route, nil
}
