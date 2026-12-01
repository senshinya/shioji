package app

import (
	"errors"
	"strings"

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
