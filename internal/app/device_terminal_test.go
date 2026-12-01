package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"shioji/internal/tailnet"
	"shioji/internal/transport"
)

type terminalRouteTailnet struct {
	socket string
	err    error
	calls  int
	peer   string
	addr   string
	port   int
}

func (n *terminalRouteTailnet) Run(context.Context, func(tailnet.Snapshot)) {}
func (n *terminalRouteTailnet) Do(tailnet.Action) bool                      { return true }
func (n *terminalRouteTailnet) Route(peer, address string, port int) (string, error) {
	n.calls++
	n.peer, n.addr, n.port = peer, address, port
	if n.err != nil {
		return "", n.err
	}
	return n.socket, nil
}

func TestResolveRemoteTerminalUsesActiveDevicePathAndRefreshesTailnetProxy(t *testing.T) {
	direct := transport.SSH{Target: "shinya@192.168.1.20", Port: 2222, Worker: "/usr/local/bin/shioji-worker"}
	tail := transport.SSH{TailnetPeer: "peer-air", Target: "shinya@100.88.0.102", Port: 22, Worker: "/usr/local/bin/shioji-worker"}
	conn := DeviceConnection{
		ID:       "air",
		Name:     "MacBook Air",
		DeviceID: "device-air",
		SSH:      direct,
		OtherSSH: []transport.SSH{tail},
	}.Normalized()

	root := NewDeviceController("", "local-id", []DeviceConnection{conn}, "", nil)
	tn := &terminalRouteTailnet{socket: "/tmp/shioji-tailnet/air.sock"}
	root.AttachTailnet(tn)

	// Activate the Tailnet route on the live child controller paths.
	child := root.fleet.sources["air"].controller
	tailRouteID := conn.Routes[1].ID
	child.paths.activate(tailRouteID, time.Now())

	route, err := root.ResolveRemoteTerminal("air", conn)
	if err != nil {
		t.Fatal(err)
	}
	if route.RouteKind != "Tailnet" || route.SSH.ProxySocket != "/tmp/shioji-tailnet/air.sock" {
		t.Fatalf("expected active tailnet route with fresh proxy socket, got %+v", route)
	}
	if tn.calls != 1 || tn.peer != "peer-air" || tn.addr != "100.88.0.102" || tn.port != 22 {
		t.Fatalf("unexpected tailnet route call: %+v", tn)
	}

	// Switch active route back to direct SSH and verify no Tailnet call is made.
	directRouteID := conn.Routes[0].ID
	child.paths.activate(directRouteID, time.Now())
	route, err = root.ResolveRemoteTerminal("air", conn)
	if err != nil {
		t.Fatal(err)
	}
	if route.RouteKind != "直连 SSH" || route.SSH.Target != "shinya@192.168.1.20" || route.SSH.Port != 2222 || route.SSH.ProxySocket != "" {
		t.Fatalf("expected direct ssh route, got %+v", route)
	}
	if tn.calls != 1 {
		t.Fatalf("direct route should not invoke tailnet bridge, calls=%d", tn.calls)
	}
}

func TestResolveRemoteTerminalRejectsLocalAndPropagatesTailnetFailure(t *testing.T) {
	root := NewDeviceController("", "local-id", nil, "", nil)
	if _, err := root.ResolveRemoteTerminal("local", DeviceConnection{}); err == nil {
		t.Fatal("local device must be rejected")
	}
	tn := &terminalRouteTailnet{err: errors.New("Tailnet 离线")}
	root.AttachTailnet(tn)
	conn := DeviceConnection{
		ID:       "air",
		Name:     "MacBook Air",
		DeviceID: "device-air",
		SSH:      transport.SSH{TailnetPeer: "peer-air", Target: "shinya@100.88.0.102"},
	}
	if _, err := root.ResolveRemoteTerminal("air", conn); err == nil {
		t.Fatal("expected tailnet resolution error to propagate")
	}
}
