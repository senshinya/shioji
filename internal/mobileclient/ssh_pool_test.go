package mobileclient

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"shioji/internal/transport"
)

type sshPoolFixture struct {
	listener       net.Listener
	hostKey        ssh.Signer
	clientKey      ssh.Signer
	conns          atomic.Int32
	activeConns    sync.Mutex
	serverConns    []*ssh.ServerConn
	maxConcPerConn atomic.Int32
	stallNextOpen  atomic.Bool
	dropKeepalive  atomic.Bool
	exitCode       atomic.Uint32
	sendExitCode   atomic.Bool
}

func startSSHPoolFixture(t *testing.T) *sshPoolFixture {
	t.Helper()
	clientKey := testSigner(t)
	hostKey := testSigner(t)
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f := &sshPoolFixture{
		listener:  listener,
		hostKey:   hostKey,
		clientKey: clientKey,
	}
	cfg := &ssh.ServerConfig{PublicKeyCallback: func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
		if ssh.FingerprintSHA256(key) != ssh.FingerprintSHA256(clientKey.PublicKey()) {
			return nil, errors.New("untrusted")
		}
		return nil, nil
	}}
	cfg.AddHostKey(hostKey)
	go func() {
		for {
			raw, err := listener.Accept()
			if err != nil {
				return
			}
			go f.serve(raw, cfg)
		}
	}()
	t.Cleanup(func() {
		listener.Close()
		f.closeAllServerConns()
	})
	return f
}

func (f *sshPoolFixture) endpoint() Endpoint {
	return Endpoint{
		DeviceID:        "dev-1",
		Address:         f.listener.Addr().String(),
		User:            "dev",
		WorkerPath:      DefaultWorkerPath,
		HostFingerprint: ssh.FingerprintSHA256(f.hostKey.PublicKey()),
	}
}

func (f *sshPoolFixture) closeAllServerConns() {
	f.activeConns.Lock()
	conns := append([]*ssh.ServerConn(nil), f.serverConns...)
	f.serverConns = nil
	f.activeConns.Unlock()
	for _, c := range conns {
		_ = c.Close()
	}
}

func (f *sshPoolFixture) serve(raw net.Conn, cfg *ssh.ServerConfig) {
	defer raw.Close()
	sconn, chans, reqs, err := ssh.NewServerConn(raw, cfg)
	if err != nil {
		return
	}
	connNum := f.conns.Add(1)
	f.activeConns.Lock()
	f.serverConns = append(f.serverConns, sconn)
	f.activeConns.Unlock()
	defer sconn.Close()
	go func() {
		for req := range reqs {
			if req.Type == "keepalive@openssh.com" && f.dropKeepalive.Load() {
				// Simulate a blackholed socket: never reply until connection closes.
				_ = sconn.Wait()
				return
			}
			if req.WantReply {
				_ = req.Reply(false, nil)
			}
		}
	}()

	var activeSessions atomic.Int32
	for nc := range chans {
		switch nc.ChannelType() {
		case "session":
			if connNum == 1 && f.stallNextOpen.Load() {
				// Simulate a half-open socket where the server never replies to channel open.
				_ = sconn.Wait()
				return
			}
			ch, creqs, err := nc.Accept()
			if err != nil {
				return
			}
			cur := activeSessions.Add(1)
			for {
				prev := f.maxConcPerConn.Load()
				if cur <= prev || f.maxConcPerConn.CompareAndSwap(prev, cur) {
					break
				}
			}
			go func() {
				defer activeSessions.Add(-1)
				defer ch.Close()
				for req := range creqs {
					if req.Type == "exec" {
						_ = req.Reply(true, nil)
						if f.sendExitCode.Load() {
							_, _ = ch.Stderr().Write([]byte("worker socket missing\n"))
							payload := make([]byte, 4)
							binary.BigEndian.PutUint32(payload, f.exitCode.Load())
							_, _ = ch.SendRequest("exit-status", false, payload)
							return
						}
						// Echo bytes until stdin closes, then exit 0.
						_, _ = io.Copy(ch, ch)
						payload := make([]byte, 4)
						binary.BigEndian.PutUint32(payload, 0)
						_, _ = ch.SendRequest("exit-status", false, payload)
						return
					}
					_ = req.Reply(false, nil)
				}
			}()
		case "direct-tcpip":
			var d struct {
				DestHost string
				DestPort uint32
				OrigHost string
				OrigPort uint32
			}
			if err := ssh.Unmarshal(nc.ExtraData(), &d); err != nil {
				_ = nc.Reject(ssh.Prohibited, "bad payload")
				continue
			}
			targetConn, err := net.Dial("tcp4", net.JoinHostPort(d.DestHost, strconv.Itoa(int(d.DestPort))))
			if err != nil {
				_ = nc.Reject(ssh.ConnectionFailed, err.Error())
				continue
			}
			ch, creqs, err := nc.Accept()
			if err != nil {
				targetConn.Close()
				continue
			}
			go ssh.DiscardRequests(creqs)
			go func() {
				defer ch.Close()
				defer targetConn.Close()
				go io.Copy(targetConn, ch)
				_, _ = io.Copy(ch, targetConn)
			}()
		default:
			_ = nc.Reject(ssh.UnknownChannelType, "unsupported")
		}
	}
}

func TestSSHPoolMultiplexesConcurrentAndSequentialDialRoute(t *testing.T) {
	f := startSSHPoolFixture(t)
	pool := NewSSHPool()
	defer pool.CloseAll()

	ep := f.endpoint()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Launch 5 concurrent DialRoute calls; single-flight coalescing should
	// establish only 1 SSH transport connection and multiplex all 5 streams.
	const count = 5
	conns := make([]net.Conn, count)
	errs := make([]error, count)
	var wg sync.WaitGroup
	wg.Add(count)
	for i := range count {
		go func(idx int) {
			defer wg.Done()
			conns[idx], errs[idx] = pool.DialRoute(ctx, ep, f.clientKey, nil)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("stream %d DialRoute: %v", i, err)
		}
	}
	if got := f.conns.Load(); got != 1 {
		t.Fatalf("expected 1 multiplexed SSH connection for %d concurrent dials, got %d", count, got)
	}

	// Verify each stream works independently and closing stream 0 keeps others alive.
	for i, c := range conns {
		msg := []byte("msg-" + strconv.Itoa(i))
		if _, err := c.Write(msg); err != nil {
			t.Fatalf("stream %d write: %v", i, err)
		}
		buf := make([]byte, len(msg))
		if _, err := io.ReadFull(c, buf); err != nil {
			t.Fatalf("stream %d read: %v", i, err)
		}
		if !bytes.Equal(buf, msg) {
			t.Fatalf("stream %d echo = %q, want %q", i, buf, msg)
		}
	}
	_ = conns[0].Close()

	// Remaining streams must still echo cleanly after stream 0 closes.
	for i := 1; i < count; i++ {
		msg := []byte("after-" + strconv.Itoa(i))
		if _, err := conns[i].Write(msg); err != nil {
			t.Fatalf("stream %d write after close: %v", i, err)
		}
		buf := make([]byte, len(msg))
		if _, err := io.ReadFull(conns[i], buf); err != nil {
			t.Fatalf("stream %d read after close: %v", i, err)
		}
		if !bytes.Equal(buf, msg) {
			t.Fatalf("stream %d echo = %q, want %q", i, buf, msg)
		}
		_ = conns[i].Close()
	}

	// Next sequential dial must still reuse the warm SSH connection.
	next, err := pool.DialRoute(ctx, ep, f.clientKey, nil)
	if err != nil {
		t.Fatalf("sequential DialRoute: %v", err)
	}
	_ = next.Close()
	if got := f.conns.Load(); got != 1 {
		t.Fatalf("expected sequential dial to reuse SSH connection (total 1), got %d", got)
	}
}

func TestSSHPoolSpillsOverBeyondMaxChannelsPerClient(t *testing.T) {
	f := startSSHPoolFixture(t)
	pool := NewSSHPool()
	defer pool.CloseAll()

	ep := f.endpoint()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	total := maxSSHChannelsPerClient + 2
	conns := make([]net.Conn, 0, total)
	for i := range total {
		c, err := pool.DialRoute(ctx, ep, f.clientKey, nil)
		if err != nil {
			t.Fatalf("dial %d: %v", i, err)
		}
		conns = append(conns, c)
	}
	defer func() {
		for _, c := range conns {
			_ = c.Close()
		}
	}()

	if got := f.conns.Load(); got != 2 {
		t.Fatalf("expected 2 SSH connections for %d concurrent channels (cap %d), got %d", total, maxSSHChannelsPerClient, got)
	}
	if peak := int(f.maxConcPerConn.Load()); peak > maxSSHChannelsPerClient {
		t.Fatalf("concurrent channels on one SSH client = %d, exceeds cap %d", peak, maxSSHChannelsPerClient)
	}
}

func TestSSHPoolRecoversFromDeadAndHalfOpenClient(t *testing.T) {
	f := startSSHPoolFixture(t)
	pool := NewSSHPool()
	pool.reusedSessionTimeout = 150 * time.Millisecond
	defer pool.CloseAll()

	ep := f.endpoint()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Warm connection 1.
	c1, err := pool.DialRoute(ctx, ep, f.clientKey, nil)
	if err != nil {
		t.Fatalf("warm dial: %v", err)
	}
	_ = c1.Close()

	// Simulate half-open socket on conn 1 (channel open hangs).
	f.stallNextOpen.Store(true)
	c2, err := pool.DialRoute(ctx, ep, f.clientKey, nil)
	if err != nil {
		t.Fatalf("expected transparent recovery from half-open SSH client, got: %v", err)
	}
	if _, err := c2.Write([]byte("ok")); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 2)
	if _, err := io.ReadFull(c2, buf); err != nil || string(buf) != "ok" {
		t.Fatalf("echo after half-open recovery = %q (%v)", buf, err)
	}
	_ = c2.Close()
	if got := f.conns.Load(); got != 2 {
		t.Fatalf("expected 2 total SSH connections after half-open eviction, got %d", got)
	}

	// Simulate abrupt server disconnect on conn 2.
	f.closeAllServerConns()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		c3, err := pool.DialRoute(ctx, ep, f.clientKey, nil)
		if err == nil {
			_ = c3.Close()
			if f.conns.Load() >= 3 {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("did not transparently redial after abrupt server disconnect (conns=%d)", f.conns.Load())
}

func TestSSHPoolPreservesWorkerUnavailableAndIsolatesTailnetClose(t *testing.T) {
	f := startSSHPoolFixture(t)
	pool := NewSSHPool()
	defer pool.CloseAll()

	directEp := f.endpoint()
	tailnetEp := f.endpoint()
	tailnetEp.TailnetPeerID = "peer-1"
	route := func(ctx context.Context, _, addr string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", addr)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Warm both direct and tailnet SSH clients.
	cDirect, err := pool.DialRoute(ctx, directEp, f.clientKey, nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = cDirect.Close()

	cTailnet, err := pool.DialRoute(ctx, tailnetEp, f.clientKey, route)
	if err != nil {
		t.Fatal(err)
	}
	_ = cTailnet.Close()
	if got := f.conns.Load(); got != 2 {
		t.Fatalf("expected separate SSH clients for direct and tailnet routes, got %d", got)
	}

	// CloseTailnet must close only tailnet client; direct stays warm.
	pool.CloseTailnet()
	cDirect2, err := pool.DialRoute(ctx, directEp, f.clientKey, nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = cDirect2.Close()
	if got := f.conns.Load(); got != 2 {
		t.Fatalf("CloseTailnet unexpectedly evicted direct SSH client (conns=%d)", got)
	}
	cTailnet2, err := pool.DialRoute(ctx, tailnetEp, f.clientKey, route)
	if err != nil {
		t.Fatal(err)
	}
	_ = cTailnet2.Close()
	if got := f.conns.Load(); got != 3 {
		t.Fatalf("expected fresh tailnet SSH client after CloseTailnet, got %d", got)
	}

	// Remote worker exit code 1 must still classify as ErrWorkerUnavailable
	// without tearing down the pooled SSH client.
	f.exitCode.Store(1)
	f.sendExitCode.Store(true)
	cFail, err := pool.DialRoute(ctx, directEp, f.clientKey, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = cFail.Read(make([]byte, 16))
	_ = cFail.Close()
	if !transport.IsWorkerUnavailable(err) {
		t.Fatalf("expected ErrWorkerUnavailable, got %v", err)
	}
	if got := f.conns.Load(); got != 3 {
		t.Fatalf("worker exit must not tear down healthy SSH client, conns=%d", got)
	}
}

func TestSSHPoolWorkerSSHAndDialTCPReuseClient(t *testing.T) {
	f := startSSHPoolFixture(t)
	pool := NewSSHPool()
	defer pool.CloseAll()

	echoListener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer echoListener.Close()
	go func() {
		for {
			c, err := echoListener.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				_, _ = io.Copy(c, c)
			}(c)
		}
	}()
	echoPort := echoListener.Addr().(*net.TCPAddr).Port

	ep := f.endpoint()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// 1. DialRoute warms the SSH client.
	c, err := pool.DialRoute(ctx, ep, f.clientKey, nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = c.Close()

	// 2. WorkerSSH reuses the same SSH client.
	var out bytes.Buffer
	code, err := pool.WorkerSSH(ep, f.clientKey, nil).Run(ctx, "/usr/bin/true", bytes.NewReader([]byte("hi")), &out, io.Discard)
	if err != nil || code != 0 || out.String() != "hi" {
		t.Fatalf("WorkerSSH = (%d, %v, %q)", code, err, out.String())
	}

	// 3. DialTCP reuses the same SSH client.
	tcpConn, err := pool.DialTCP(ctx, ep, f.clientKey, nil, "127.0.0.1", echoPort)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tcpConn.Write([]byte("pong")); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 4)
	if _, err := io.ReadFull(tcpConn, buf); err != nil || string(buf) != "pong" {
		t.Fatalf("DialTCP echo = %q (%v)", buf, err)
	}
	_ = tcpConn.Close()

	if got := f.conns.Load(); got != 1 {
		t.Fatalf("expected DialRoute + WorkerSSH + DialTCP to share 1 SSH connection, got %d", got)
	}
}

func TestSSHPoolKeepaliveEvictsUnresponsiveClient(t *testing.T) {
	f := startSSHPoolFixture(t)
	pool := NewSSHPool()
	pool.keepaliveInterval = 25 * time.Millisecond
	pool.keepaliveTimeout = 30 * time.Millisecond
	pool.keepaliveMaxMiss = 2
	defer pool.CloseAll()

	ep := f.endpoint()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Warm connection 1 while keepalives succeed.
	c1, err := pool.DialRoute(ctx, ep, f.clientKey, nil)
	if err != nil {
		t.Fatalf("warm dial: %v", err)
	}
	_ = c1.Close()
	if got := f.conns.Load(); got != 1 {
		t.Fatalf("expected 1 SSH connection, got %d", got)
	}

	// Let a couple of healthy keepalive cycles run without evicting conn 1.
	time.Sleep(70 * time.Millisecond)
	c1b, err := pool.DialRoute(ctx, ep, f.clientKey, nil)
	if err != nil {
		t.Fatalf("reuse after healthy keepalives: %v", err)
	}
	_ = c1b.Close()
	if got := f.conns.Load(); got != 1 {
		t.Fatalf("healthy keepalives should keep conn 1 pooled, got %d conns", got)
	}

	key, err := sshPoolKeyFor(ep, f.clientKey)
	if err != nil {
		t.Fatal(err)
	}
	// Now blackhole keepalive replies; the heartbeat must retire conn 1 proactively.
	f.dropKeepalive.Store(true)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		pool.mu.Lock()
		empty := len(pool.clients[key]) == 0
		pool.mu.Unlock()
		if empty {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	pool.mu.Lock()
	remaining := len(pool.clients[key])
	pool.mu.Unlock()
	if remaining != 0 {
		t.Fatalf("expected keepalive to evict unresponsive client, still have %d pooled", remaining)
	}

	// Restore keepalive replies and confirm next DialRoute establishes conn 2.
	f.dropKeepalive.Store(false)
	c2, err := pool.DialRoute(ctx, ep, f.clientKey, nil)
	if err != nil {
		t.Fatalf("redial after keepalive eviction: %v", err)
	}
	_ = c2.Close()
	if got := f.conns.Load(); got != 2 {
		t.Fatalf("expected fresh SSH connection after keepalive eviction, got %d", got)
	}
}

func TestBufferedBridgePipeBuffersAndHonorsDeadlines(t *testing.T) {
	a, b := newBufferedBridgePipe(1024)
	defer a.Close()
	defer b.Close()

	// Writes up to buffer capacity succeed without a concurrent reader.
	payload := bytes.Repeat([]byte("shioji"), 128) // 768 bytes < 1024
	n, err := a.Write(payload)
	if err != nil || n != len(payload) {
		t.Fatalf("buffered Write = (%d, %v), want (%d, nil)", n, err, len(payload))
	}

	// Closing writer still allows reader to drain buffered bytes cleanly before EOF.
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(b)
	if err != nil {
		t.Fatalf("ReadAll after peer close: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("drained %d bytes, want %d", len(got), len(payload))
	}

	// Verify read & write deadlines time out instead of hanging.
	c1, c2 := newBufferedBridgePipe(64)
	defer c1.Close()
	defer c2.Close()

	_ = c1.SetReadDeadline(time.Now().Add(20 * time.Millisecond))
	var buf [8]byte
	if _, err := c1.Read(buf[:]); err == nil {
		t.Fatal("expected read deadline error on empty pipe")
	} else if ne, ok := err.(net.Error); !ok || !ne.Timeout() {
		t.Fatalf("expected timeout net.Error on read, got %v", err)
	}
	_ = c1.SetReadDeadline(time.Time{})

	// Fill buffer completely, then verify next Write respects write deadline.
	if _, err := c1.Write(make([]byte, 64)); err != nil {
		t.Fatalf("fill write: %v", err)
	}
	_ = c1.SetWriteDeadline(time.Now().Add(20 * time.Millisecond))
	if _, err := c1.Write([]byte("overflow")); err == nil {
		t.Fatal("expected write deadline error on full pipe")
	} else if ne, ok := err.(net.Error); !ok || !ne.Timeout() {
		t.Fatalf("expected timeout net.Error on write, got %v", err)
	}
}

type delayedConn struct {
	net.Conn
	delay time.Duration
}

func (d *delayedConn) Write(p []byte) (int, error) {
	if d.delay > 0 {
		time.Sleep(d.delay)
	}
	return d.Conn.Write(p)
}

func BenchmarkDialRouteUnpooledVsPooledOver40msRTT(b *testing.B) {
	clientKey := testSigner(&testing.T{})
	hostKey := testSigner(&testing.T{})
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		b.Fatal(err)
	}
	defer listener.Close()

	cfg := &ssh.ServerConfig{PublicKeyCallback: func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
		if ssh.FingerprintSHA256(key) != ssh.FingerprintSHA256(clientKey.PublicKey()) {
			return nil, errors.New("untrusted")
		}
		return nil, nil
	}}
	cfg.AddHostKey(hostKey)
	go func() {
		for {
			raw, err := listener.Accept()
			if err != nil {
				return
			}
			go func(raw net.Conn) {
				defer raw.Close()
				sconn, chans, reqs, err := ssh.NewServerConn(raw, cfg)
				if err != nil {
					return
				}
				defer sconn.Close()
				go ssh.DiscardRequests(reqs)
				for nc := range chans {
					ch, creqs, err := nc.Accept()
					if err != nil {
						return
					}
					go func() {
						defer ch.Close()
						for req := range creqs {
							if req.Type == "exec" {
								_ = req.Reply(true, nil)
								_, _ = io.Copy(ch, ch)
								return
							}
							_ = req.Reply(false, nil)
						}
					}()
				}
			}(raw)
		}
	}()

	const oneWayDelay = 20 * time.Millisecond // 40ms RTT
	ep := Endpoint{
		DeviceID:        "dev-bench",
		Address:         listener.Addr().String(),
		User:            "dev",
		WorkerPath:      DefaultWorkerPath,
		HostFingerprint: ssh.FingerprintSHA256(hostKey.PublicKey()),
		TailnetPeerID:   "peer-bench",
	}
	route := func(ctx context.Context, _, addr string) (net.Conn, error) {
		time.Sleep(oneWayDelay) // TCP SYN/ACK
		c, err := (&net.Dialer{}).DialContext(ctx, "tcp", addr)
		if err != nil {
			return nil, err
		}
		return &delayedConn{Conn: c, delay: oneWayDelay}, nil
	}

	b.Run("unpooled", func(b *testing.B) {
		ctx := context.Background()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			c, err := ep.DialRoute(ctx, clientKey, route)
			if err != nil {
				b.Fatal(err)
			}
			if _, err := c.Write([]byte("ping")); err != nil {
				b.Fatal(err)
			}
			buf := make([]byte, 4)
			if _, err := io.ReadFull(c, buf); err != nil {
				b.Fatal(err)
			}
			_ = c.Close()
		}
	})

	b.Run("pooled", func(b *testing.B) {
		pool := NewSSHPool()
		defer pool.CloseAll()
		ctx := context.Background()
		// Warm the shared SSH transport (as devicePaths/Controller already has one open).
		warm, err := pool.DialRoute(ctx, ep, clientKey, route)
		if err != nil {
			b.Fatal(err)
		}
		defer warm.Close()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			c, err := pool.DialRoute(ctx, ep, clientKey, route)
			if err != nil {
				b.Fatal(err)
			}
			if _, err := c.Write([]byte("ping")); err != nil {
				b.Fatal(err)
			}
			buf := make([]byte, 4)
			if _, err := io.ReadFull(c, buf); err != nil {
				b.Fatal(err)
			}
			_ = c.Close()
		}
	})
}

func TestSSHPoolReusesBridgeOnForeground(t *testing.T) {
	f := startSSHPoolFixture(t)
	p := NewSSHPool()
	defer p.CloseAll()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	for range 31 {
		c, err := p.DialRoute(ctx, f.endpoint(), f.clientKey, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = c.Write([]byte("ok")); err != nil {
			t.Fatal(err)
		}
		var reply [2]byte
		if _, err = io.ReadFull(c, reply[:]); err != nil || string(reply[:]) != "ok" {
			t.Fatal(err)
		}
		c.Close()
		p.SetBackgrounded(true)
		p.SetBackgrounded(false)
	}
	if n := f.conns.Load(); n != 1 {
		t.Fatalf("unexpected transport count %d", n)
	}
}
