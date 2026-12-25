package app

import (
	"context"
	"errors"
	"net"
	"testing"
	"testing/synctest"
	"time"

	"shioji/internal/protocol"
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

func TestOpenRemoteTerminalStreamUpgradesAndReportsLegacyWorker(t *testing.T) {
	conn := DeviceConnection{
		ID:       "air",
		Name:     "MacBook Air",
		DeviceID: "device-air",
		SSH:      transport.SSH{Target: "shinya@192.168.1.20", Port: 2222, Worker: "/usr/local/bin/shioji-worker"},
	}.Normalized()

	root := NewDeviceController("", "local-id", []DeviceConnection{conn}, "", nil)
	source := root.fleet.sources["air"]
	source.ctx = context.Background()

	// 1. Modern worker advertising TerminalStreamVersion == 1 upgrades cleanly.
	var transportCtx context.Context
	source.controller.Dial = func(ctx context.Context) (net.Conn, error) {
		transportCtx = ctx
		c1, c2 := net.Pipe()
		go func() {
			defer c2.Close()
			codec, epoch, err := protocol.Welcome(c2, "device-air")
			if err != nil {
				return
			}
			var f protocol.Frame
			if codec.Read(&f) != nil || f.Method != protocol.TerminalStreamMethod {
				return
			}
			_ = codec.Write(protocol.Frame{Type: "result", ID: f.ID, Epoch: epoch, DeviceID: "device-air"})
			_ = protocol.WriteTerminalFrame(c2, protocol.TerminalFrameData, []byte("ok"))
			exit := protocol.EncodeTerminalExit(0)
			_ = protocol.WriteTerminalFrame(c2, protocol.TerminalFrameExit, exit[:])
		}()
		return c1, nil
	}
	attempt, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	stream, route, err := root.OpenRemoteTerminalStream(attempt, "air", conn, protocol.TerminalOpenRequest{Cols: 80, Rows: 24})
	cancel()
	if err != nil {
		t.Fatalf("expected worker terminal stream to open: %v", err)
	}
	if route.DeviceID != "device-air" || route.RouteKind != "直连 SSH" {
		t.Fatalf("unexpected route: %+v", route)
	}
	if transportCtx.Err() != nil {
		t.Fatal("canceling the successful attempt killed the terminal")
	}
	buf := make([]byte, 8)
	n, err := stream.Read(buf)
	if err != nil || string(buf[:n]) != "ok" {
		t.Fatalf("unexpected read: n=%d data=%q err=%v", n, string(buf[:n]), err)
	}
	_ = stream.Close()
	if transportCtx.Err() == nil {
		t.Fatal("closing the terminal left its transport alive")
	}

	// 2. Legacy worker (no TerminalStreamVersion) returns ErrTerminalStreamUnsupported.
	source.controller.Dial = func(context.Context) (net.Conn, error) {
		c1, c2 := net.Pipe()
		go func() {
			defer c2.Close()
			codec := protocol.NewCodec(c2, c2)
			var hello protocol.Frame
			if codec.Read(&hello) != nil {
				return
			}
			_ = codec.Write(protocol.Frame{Type: "welcome", Major: protocol.Major, Minor: 65, Nonce: hello.Nonce, DeviceID: "device-air", Epoch: "ep-old"})
		}()
		return c1, nil
	}
	_, _, err = root.OpenRemoteTerminalStream(context.Background(), "air", conn, protocol.TerminalOpenRequest{})
	if !errors.Is(err, protocol.ErrTerminalStreamUnsupported) {
		t.Fatalf("expected ErrTerminalStreamUnsupported, got %v", err)
	}
}

func TestOpenRemoteTerminalStreamBoundsDial(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		conn := DeviceConnection{ID: "air", DeviceID: "device-air", SSH: transport.SSH{Target: "air"}}.Normalized()
		root := NewDeviceController("", "local-id", []DeviceConnection{conn}, "", nil)
		src := root.fleet.sources["air"]
		life, closeLife := context.WithTimeout(t.Context(), time.Minute)
		defer closeLife()
		src.ctx = life
		p := src.controller.paths
		p.record(p.active(), time.Millisecond, time.Now(), nil)
		p.open = func(ctx context.Context, _ transport.SSH) (net.Conn, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		}
		start := time.Now()
		attempt, cancel := context.WithTimeout(life, 12*time.Second)
		defer cancel()
		_, _, err := root.OpenRemoteTerminalStream(attempt, "air", conn, protocol.TerminalOpenRequest{Cols: 100, Rows: 32})
		if elapsed := time.Since(start); elapsed != 12*time.Second || !errors.Is(err, context.DeadlineExceeded) || life.Err() != nil {
			t.Fatalf("terminal call returned after %s (budget 12s), err=%v", elapsed, err)
		}
	})
}
