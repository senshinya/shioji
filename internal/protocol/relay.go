package protocol

import (
	"context"
	"errors"
	"net"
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
		return nil, errors.New("无法连接中转服务，请检查中转设备上的 Shioji")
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
		return nil, errors.New("无法连接中转服务")
	}
	if err = client.Call(handshake, RelayOpen, target, nil); err != nil {
		conn.Close()
		return nil, err
	}
	return client.StreamConn(), nil
}
