package protocol

import (
	"context"
	"errors"
	"net"
	"strings"
	"time"
)

// Only the dedicated, authenticated relay bridge speaks these methods.
// An access path always terminates at another worker, never a host:port.
const RelayList = "relay.list"
const RelayOpen = "relay.open"

type RelayTarget struct {
	DeviceID string `json:"deviceId"`
	Name     string `json:"name"`
}
type RelayDial func(context.Context) (net.Conn, error)

func RelayTargets(ctx context.Context, dial RelayDial, via string) ([]RelayTarget, error) {
	if via == "" {
		return nil, errors.New("请选择中转设备")
	}
	conn, err := dial(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	client, err := Connect(ctx, conn, via)
	if err != nil {
		return nil, relayHandshakeError(err)
	}
	var targets []RelayTarget
	if err = client.Call(ctx, RelayList, nil, &targets); err != nil {
		return nil, err
	}
	return targets, nil
}

func OpenRelay(ctx context.Context, dial RelayDial, via, target string) (net.Conn, error) {
	if via == "" || target == "" || via == target {
		return nil, errors.New("中转路径无效")
	}
	conn, err := dial(ctx)
	if err != nil {
		return nil, err
	}
	handshake, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	stop := context.AfterFunc(handshake, func() { conn.Close() })
	defer stop()
	client, err := Connect(handshake, conn, via)
	if err != nil {
		conn.Close()
		return nil, relayHandshakeError(err)
	}
	if err = client.Call(handshake, RelayOpen, target, nil); err != nil {
		conn.Close()
		return nil, err
	}
	return client.StreamConn(), nil
}

// The SSH channel can open successfully even when the remote bridge exits
// before welcome. Keep its stderr (including account paths) out of the UI.
func relayHandshakeError(err error) error {
	detail := err.Error()
	switch {
	case strings.Contains(detail, "flag provided but not defined: -relay-bridge"):
		return errors.New("中转设备的执行服务版本过旧，请更新 Shioji 和执行服务")
	case strings.Contains(detail, "/via.sock:") && (strings.Contains(detail, "no such file or directory") || strings.Contains(detail, "connection refused")):
		return errors.New("请在中转设备上打开 Shioji，并为目标设备开启中转访问")
	default:
		return errors.New("无法连接中转服务，请检查中转设备上的 Shioji")
	}
}
