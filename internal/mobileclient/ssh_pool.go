package mobileclient

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"shioji/internal/perf"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"golang.org/x/crypto/ssh"

	"shioji/internal/protocol"
	"shioji/internal/transport"
)

const (
	// Stay safely below OpenSSH's default MaxSessions (10) on macOS while
	// multiplexing probes, command, events, health, history, and lane RPCs.
	maxSSHChannelsPerClient     = 6
	defaultSSHPoolIdleTTL       = 45 * time.Second
	defaultReusedSessionTimeout = 3 * time.Second
	// Mirror macOS OpenSSH ServerAliveInterval=10 / ServerAliveCountMax=3 so
	// half-open mobile TCP/Tailnet transports are proactively retired.
	defaultSSHKeepaliveInterval = 10 * time.Second
	defaultSSHKeepaliveTimeout  = 5 * time.Second
	defaultSSHKeepaliveMaxMiss  = 3
)

type sshPoolContextKey struct{}

// WithSSHPool attaches an SSHPool to ctx so package read helpers such as
// ReadDeviceCatalog and SearchDevice automatically reuse pooled transports.
func WithSSHPool(ctx context.Context, pool *SSHPool) context.Context {
	if pool == nil {
		return ctx
	}
	return context.WithValue(ctx, sshPoolContextKey{}, pool)
}

func sshPoolFromContext(ctx context.Context) *SSHPool {
	if ctx == nil {
		return nil
	}
	pool, _ := ctx.Value(sshPoolContextKey{}).(*SSHPool)
	return pool
}

type sshPoolKey struct {
	deviceID        string
	address         string
	user            string
	hostFingerprint string
	tailnetPeerID   string
	signerFP        string
}

type pooledSSHClient struct {
	key           sshPoolKey
	client        *ssh.Client
	active        int
	closed        bool
	idleTimer     *time.Timer
	stopKeepalive chan struct{}
	wakeKeepalive chan struct{}
}

type sshDialFlight struct {
	done    chan struct{}
	cancel  context.CancelFunc
	waiters int
	entry   *pooledSSHClient
	err     error
}

// SSHPool multiplexes SSH channels (worker bridges, one-off worker commands,
// and direct-tcpip forwards) over pooled, authenticated *ssh.Client transports.
// This eliminates repeated TCP/Tailnet + SSH KEX + Ed25519 handshakes on mobile
// and prevents concurrent stream setup from tripping macOS sshd MaxStartups.
type SSHPool struct {
	mu                   sync.Mutex
	clients              map[sshPoolKey][]*pooledSSHClient
	inflight             map[sshPoolKey][]*sshDialFlight
	allGen               uint64
	tailnetGen           uint64
	idleTTL              time.Duration
	reusedSessionTimeout time.Duration
	keepaliveInterval    time.Duration
	keepaliveTimeout     time.Duration
	keepaliveMaxMiss     int
	backgrounded         atomic.Bool
	resumed              atomic.Bool
}

// SetBackgrounded pauses proactive SSH keepalive probes while the mobile app
// is suspended in the background so OS suspension does not trigger spurious
// keepalive misses or wake the radio. Returning to the foreground immediately
// triggers a fast liveness probe on every active pooled client so half-open
// sockets killed during short background intervals retire promptly.
func (p *SSHPool) SetBackgrounded(bg bool) {
	if p == nil {
		return
	}
	wasBg := p.backgrounded.Swap(bg)
	if wasBg && !bg {
		p.resumed.Store(true)
		p.mu.Lock()
		for _, entries := range p.clients {
			for _, entry := range entries {
				if entry.closed || entry.wakeKeepalive == nil {
					continue
				}
				select {
				case entry.wakeKeepalive <- struct{}{}:
				default:
				}
			}
		}
		p.mu.Unlock()
	}
}

func NewSSHPool() *SSHPool {
	return &SSHPool{
		clients:              make(map[sshPoolKey][]*pooledSSHClient),
		inflight:             make(map[sshPoolKey][]*sshDialFlight),
		idleTTL:              defaultSSHPoolIdleTTL,
		reusedSessionTimeout: defaultReusedSessionTimeout,
		keepaliveInterval:    defaultSSHKeepaliveInterval,
		keepaliveTimeout:     defaultSSHKeepaliveTimeout,
		keepaliveMaxMiss:     defaultSSHKeepaliveMaxMiss,
	}
}

func sshPoolKeyFor(e Endpoint, signer ssh.Signer) (sshPoolKey, error) {
	if signer == nil {
		return sshPoolKey{}, errors.New("SSH 密钥尚未准备")
	}
	return sshPoolKey{
		deviceID:        e.DeviceID,
		address:         e.Address,
		user:            e.User,
		hostFingerprint: e.HostFingerprint,
		tailnetPeerID:   e.TailnetPeerID,
		signerFP:        ssh.FingerprintSHA256(signer.PublicKey()),
	}, nil
}

func (p *SSHPool) idleDuration() time.Duration {
	if p != nil && p.idleTTL > 0 {
		return p.idleTTL
	}
	return defaultSSHPoolIdleTTL
}

func (p *SSHPool) reusedTimeout() time.Duration {
	if p != nil && p.reusedSessionTimeout > 0 {
		return p.reusedSessionTimeout
	}
	return defaultReusedSessionTimeout
}

func (p *SSHPool) keepaliveDuration() time.Duration {
	if p != nil && p.keepaliveInterval > 0 {
		return p.keepaliveInterval
	}
	return defaultSSHKeepaliveInterval
}

func (p *SSHPool) keepaliveReplyTimeout() time.Duration {
	if p != nil && p.keepaliveTimeout > 0 {
		return p.keepaliveTimeout
	}
	return defaultSSHKeepaliveTimeout
}

func (p *SSHPool) keepaliveMissLimit() int {
	if p != nil && p.keepaliveMaxMiss > 0 {
		return p.keepaliveMaxMiss
	}
	return defaultSSHKeepaliveMaxMiss
}

func (p *SSHPool) runKeepalive(entry *pooledSSHClient) {
	interval := p.keepaliveDuration()
	timeout := p.keepaliveReplyTimeout()
	maxMiss := p.keepaliveMissLimit()
	if interval <= 0 || timeout <= 0 || maxMiss <= 0 || entry.stopKeepalive == nil {
		return
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		resumeProbe := false
		select {
		case <-entry.stopKeepalive:
			return
		case <-entry.wakeKeepalive:
			resumeProbe = true
		case <-ticker.C:
		}
		if p.backgrounded.Load() {
			continue
		}
		probeTimeout := timeout
		probeMaxMiss := maxMiss
		if resumeProbe {
			if probeTimeout > 2*time.Second {
				probeTimeout = 2 * time.Second
			}
			probeMaxMiss = 1
		}
		done := make(chan error, 1)
		go func() {
			_, _, err := entry.client.SendRequest("keepalive@openssh.com", true, nil)
			done <- err
		}()
		misses := 0
		for {
			timer := time.NewTimer(probeTimeout)
			select {
			case <-entry.stopKeepalive:
				timer.Stop()
				return
			case err := <-done:
				timer.Stop()
				if err != nil {
					p.retire(entry)
					return
				}
				goto nextTick
			case <-timer.C:
				if p.backgrounded.Load() {
					goto nextTick
				}
				misses++
				if misses >= probeMaxMiss {
					p.retire(entry)
					return
				}
			}
		}
	nextTick:
	}
}

// acquire reserves one channel slot on an authenticated *ssh.Client for key.
// Concurrent cold dials for the same key coalesce into one SSH handshake up to
// maxSSHChannelsPerClient waiters.
func (p *SSHPool) acquire(ctx context.Context, e Endpoint, signer ssh.Signer, route RouteDial) (*pooledSSHClient, bool, error) {
	if e.RelayID != "" {
		return nil, false, errors.New("请在中转设备上操作")
	}
	key, err := sshPoolKeyFor(e, signer)
	if err != nil {
		return nil, false, err
	}
	for {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		p.mu.Lock()
		// Prefer the least-loaded live pooled client with free channel slots.
		var chosen *pooledSSHClient
		for _, entry := range p.clients[key] {
			if entry.closed || entry.active >= maxSSHChannelsPerClient {
				continue
			}
			if chosen == nil || entry.active < chosen.active {
				chosen = entry
			}
		}
		if chosen != nil {
			chosen.active++
			if chosen.idleTimer != nil {
				chosen.idleTimer.Stop()
				chosen.idleTimer = nil
			}
			p.mu.Unlock()
			return chosen, true, nil
		}

		// Coalesce concurrent dials for the same key when an in-flight dial
		// still has capacity for another channel waiter.
		var flight *sshDialFlight
		for _, cand := range p.inflight[key] {
			if cand.waiters < maxSSHChannelsPerClient {
				flight = cand
				break
			}
		}
		if flight != nil {
			flight.waiters++
			p.mu.Unlock()
			select {
			case <-flight.done:
				p.mu.Lock()
				entry, dialErr := flight.entry, flight.err
				if dialErr != nil {
					p.mu.Unlock()
					return nil, false, dialErr
				}
				if entry != nil && !entry.closed && entry.active < maxSSHChannelsPerClient {
					entry.active++
					if entry.idleTimer != nil {
						entry.idleTimer.Stop()
						entry.idleTimer = nil
					}
					p.mu.Unlock()
					return entry, false, nil
				}
				p.mu.Unlock()
				continue
			case <-ctx.Done():
				p.mu.Lock()
				flight.waiters--
				if flight.waiters == 0 {
					flight.cancel()
				}
				p.mu.Unlock()
				return nil, false, ctx.Err()
			}
		}

		dialCtx, dialCancel := context.WithTimeout(context.Background(), 12*time.Second)
		flight = &sshDialFlight{
			done:    make(chan struct{}),
			cancel:  dialCancel,
			waiters: 1,
		}
		startAllGen := p.allGen
		startTailnetGen := p.tailnetGen
		p.inflight[key] = append(p.inflight[key], flight)
		p.mu.Unlock()

		go func() {
			defer dialCancel()
			client, stop, authErr := e.authenticate(dialCtx, signer, route)
			if authErr == nil && !stop() {
				_ = client.Close()
				authErr = dialCtx.Err()
			}
			var entry *pooledSSHClient
			p.mu.Lock()
			p.removeFlightLocked(key, flight)
			staleGen := p.allGen != startAllGen || (key.tailnetPeerID != "" && p.tailnetGen != startTailnetGen)
			if authErr == nil {
				if staleGen {
					_ = client.Close()
					authErr = net.ErrClosed
				} else {
					entry = &pooledSSHClient{
						key:           key,
						client:        client,
						stopKeepalive: make(chan struct{}),
						wakeKeepalive: make(chan struct{}, 1),
					}
					p.clients[key] = append(p.clients[key], entry)
					go func(target *pooledSSHClient) {
						_ = target.client.Wait()
						p.retire(target)
					}(entry)
					go p.runKeepalive(entry)
				}
			}
			flight.entry = entry
			flight.err = authErr
			close(flight.done)
			p.mu.Unlock()
		}()

		select {
		case <-flight.done:
			p.mu.Lock()
			entry, dialErr := flight.entry, flight.err
			if dialErr != nil {
				p.mu.Unlock()
				return nil, false, dialErr
			}
			if entry != nil && !entry.closed && entry.active < maxSSHChannelsPerClient {
				entry.active++
				if entry.idleTimer != nil {
					entry.idleTimer.Stop()
					entry.idleTimer = nil
				}
				p.mu.Unlock()
				return entry, false, nil
			}
			p.mu.Unlock()
		case <-ctx.Done():
			p.mu.Lock()
			flight.waiters--
			if flight.waiters == 0 {
				flight.cancel()
			}
			p.mu.Unlock()
			return nil, false, ctx.Err()
		}
	}
}

func (p *SSHPool) release(entry *pooledSSHClient) {
	if p == nil || entry == nil {
		return
	}
	p.mu.Lock()
	if entry.active > 0 {
		entry.active--
	}
	if entry.active == 0 && !entry.closed {
		if entry.idleTimer != nil {
			entry.idleTimer.Stop()
		}
		ttl := p.idleDuration()
		entry.idleTimer = time.AfterFunc(ttl, func() {
			p.evictIfIdle(entry)
		})
	}
	p.mu.Unlock()
}

func (p *SSHPool) evictIfIdle(entry *pooledSSHClient) {
	p.mu.Lock()
	if entry.closed || entry.active > 0 {
		p.mu.Unlock()
		return
	}
	p.removeLocked(entry)
	p.mu.Unlock()
	_ = entry.client.Close()
}

func (p *SSHPool) retire(entry *pooledSSHClient) {
	if p == nil || entry == nil {
		return
	}
	p.mu.Lock()
	if entry.closed {
		p.mu.Unlock()
		return
	}
	p.removeLocked(entry)
	p.mu.Unlock()
	_ = entry.client.Close()
}

func (p *SSHPool) removeFlightLocked(key sshPoolKey, flight *sshDialFlight) {
	list := p.inflight[key]
	for i, cand := range list {
		if cand == flight {
			list = append(list[:i], list[i+1:]...)
			break
		}
	}
	if len(list) == 0 {
		delete(p.inflight, key)
	} else {
		p.inflight[key] = list
	}
}

func (p *SSHPool) closeEntryLocked(entry *pooledSSHClient) bool {
	if entry.closed {
		return false
	}
	entry.closed = true
	if entry.stopKeepalive != nil {
		close(entry.stopKeepalive)
	}
	if entry.idleTimer != nil {
		entry.idleTimer.Stop()
		entry.idleTimer = nil
	}
	return true
}

func (p *SSHPool) removeLocked(entry *pooledSSHClient) {
	p.closeEntryLocked(entry)
	list := p.clients[entry.key]
	for i, candidate := range list {
		if candidate == entry {
			list = append(list[:i], list[i+1:]...)
			break
		}
	}
	if len(list) == 0 {
		delete(p.clients, entry.key)
	} else {
		p.clients[entry.key] = list
	}
}

// CloseTailnet closes all pooled SSH connections routed through Tailnet while
// preserving direct SSH connections. Call after rebuilding the embedded node.
func (p *SSHPool) CloseTailnet() {
	if p == nil {
		return
	}
	var toClose []*pooledSSHClient
	var cancels []context.CancelFunc
	p.mu.Lock()
	p.tailnetGen++
	for key, list := range p.clients {
		if key.tailnetPeerID == "" {
			continue
		}
		for _, entry := range list {
			if p.closeEntryLocked(entry) {
				toClose = append(toClose, entry)
			}
		}
		delete(p.clients, key)
	}
	for key, flights := range p.inflight {
		if key.tailnetPeerID == "" {
			continue
		}
		for _, flight := range flights {
			cancels = append(cancels, flight.cancel)
		}
		delete(p.inflight, key)
	}
	p.mu.Unlock()
	for _, cancel := range cancels {
		cancel()
	}
	for _, entry := range toClose {
		_ = entry.client.Close()
	}
}

// CloseAll closes every pooled SSH connection and cancels in-flight dials.
func (p *SSHPool) CloseAll() {
	if p == nil {
		return
	}
	var toClose []*pooledSSHClient
	var cancels []context.CancelFunc
	p.mu.Lock()
	p.allGen++
	for _, list := range p.clients {
		for _, entry := range list {
			if p.closeEntryLocked(entry) {
				toClose = append(toClose, entry)
			}
		}
	}
	clear(p.clients)
	for _, flights := range p.inflight {
		for _, flight := range flights {
			cancels = append(cancels, flight.cancel)
		}
	}
	clear(p.inflight)
	p.mu.Unlock()
	for _, cancel := range cancels {
		cancel()
	}
	for _, entry := range toClose {
		_ = entry.client.Close()
	}
}

type openedBridgeResult struct {
	conn net.Conn
	err  error
}

// openBridgeSession opens an SSH session channel and starts command while
// honoring ctx cancellation (since ssh.Client.NewSession has no context arg).
func openBridgeSession(ctx context.Context, client *ssh.Client, command string, onClose func()) (net.Conn, error) {
	ch := make(chan openedBridgeResult, 1)
	go func() {
		session, err := client.NewSession()
		if err != nil {
			ch <- openedBridgeResult{err: err}
			return
		}
		conn, err := startBridge(session, command, onClose)
		if err != nil {
			_ = session.Close()
			ch <- openedBridgeResult{err: err}
			return
		}
		ch <- openedBridgeResult{conn: conn}
	}()
	select {
	case res := <-ch:
		return res.conn, res.err
	case <-ctx.Done():
		go func() {
			if res := <-ch; res.conn != nil {
				_ = res.conn.Close()
			}
		}()
		return nil, ctx.Err()
	}
}

// DialRoute opens a shioji-worker --bridge stream multiplexed over a pooled
// authenticated *ssh.Client. If a reused client is dead or half-open, it is
// evicted and transparently redialed once.
func (p *SSHPool) DialRoute(ctx context.Context, e Endpoint, signer ssh.Signer, route RouteDial) (net.Conn, error) {
	if e.RelayID != "" {
		gateway := e
		gateway.DeviceID, gateway.RelayID, gateway.RelayName, gateway.TargetName = e.RelayID, "", "", ""
		return protocol.OpenRelay(ctx, p.relayDial(gateway, signer, route), e.RelayID, e.DeviceID)
	}
	return p.dialBridge(ctx, e, signer, route, false)
}
func (p *SSHPool) relayDial(e Endpoint, signer ssh.Signer, route RouteDial) protocol.RelayDial {
	return func(ctx context.Context) (net.Conn, error) { return p.dialBridge(ctx, e, signer, route, true) }
}
func (p *SSHPool) RelayTargets(ctx context.Context, e Endpoint, signer ssh.Signer, route RouteDial) ([]protocol.RelayTarget, error) {
	if e.RelayID != "" {
		return nil, errors.New("请选择直连设备")
	}
	return protocol.RelayTargets(ctx, p.relayDial(e, signer, route), e.DeviceID)
}
func (p *SSHPool) CheckRelay(ctx context.Context, gateway Endpoint, name string, target protocol.RelayTarget, signer ssh.Signer, route RouteDial) (Endpoint, error) {
	if gateway.RelayID != "" || gateway.DeviceID == "" {
		return Endpoint{}, errors.New("请选择直连设备")
	}
	e := gateway
	e.RelayID, e.RelayName, e.DeviceID, e.TargetName, e.LinuxArch = gateway.DeviceID, name, target.DeviceID, target.Name, ""
	conn, err := p.DialRoute(ctx, e, signer, route)
	if err != nil {
		return Endpoint{}, err
	}
	defer conn.Close()
	if _, err = protocol.Connect(ctx, conn, e.DeviceID); err != nil {
		return Endpoint{}, err
	}
	return e, nil
}
func (p *SSHPool) dialBridge(ctx context.Context, e Endpoint, signer ssh.Signer, route RouteDial, relay bool) (net.Conn, error) {
	if p == nil {
		return e.dialBridge(ctx, signer, route, relay)
	}
	if err := e.Validate(); err != nil {
		return nil, err
	}
	for attempt := 0; attempt < 2; attempt++ {
		start := time.Now()
		entry, reused, err := p.acquire(ctx, e, signer, route)
		if err != nil {
			return nil, err
		}
		openCtx := ctx
		var openCancel context.CancelFunc
		if reused {
			openCtx, openCancel = context.WithTimeout(ctx, p.reusedTimeout())
		} else {
			openCtx, openCancel = context.WithTimeout(ctx, 12*time.Second)
		}
		var released sync.Once
		release := func() { released.Do(func() { p.release(entry) }) }
		conn, err := openBridgeSession(openCtx, entry.client, e.bridgeCommand(relay), release)
		openErr := openCtx.Err()
		openCancel()
		stage := "mobile.bridge.cold"
		if reused {
			stage = "mobile.bridge.pooled"
		}
		if p.resumed.Swap(false) {
			stage += ".resume"
		}
		perf.Since(stage, start, err)
		if err == nil {
			return conn, nil
		}
		release()
		if reused && ctx.Err() == nil {
			// The reused SSH transport is dead or half-open; evict it and retry on a fresh transport.
			p.retire(entry)
			continue
		}
		if openErr != nil && ctx.Err() == nil {
			p.retire(entry)
			return nil, openErr
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("%w：%v", transport.ErrWorkerUnavailable, err)
	}
	return nil, errors.New("SSH 会话建立失败")
}

// DialTCP opens an SSH direct-tcpip stream multiplexed over a pooled
// authenticated *ssh.Client.
func (p *SSHPool) DialTCP(ctx context.Context, e Endpoint, signer ssh.Signer, route RouteDial, host string, port int) (net.Conn, error) {
	if p == nil {
		return e.DialTCP(ctx, signer, route, host, port)
	}
	if err := e.Validate(); err != nil {
		return nil, err
	}
	host = strings.TrimSpace(host)
	if port < 1 || port > 65535 || host == "" || strings.HasPrefix(host, "-") ||
		strings.ContainsAny(host, "/\\@?#%\x00\r\n") ||
		strings.IndexFunc(host, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
		return nil, errors.New("目标地址或端口无效")
	}
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	for attempt := 0; attempt < 2; attempt++ {
		entry, reused, err := p.acquire(ctx, e, signer, route)
		if err != nil {
			return nil, err
		}
		dialTimeout := 12 * time.Second
		if reused {
			dialTimeout = p.reusedTimeout()
		}
		dialCtx, cancel := context.WithTimeout(ctx, dialTimeout)
		conn, err := entry.client.DialContext(dialCtx, "tcp", addr)
		cancel()
		if err == nil {
			return &pooledTCPStream{Conn: conn, onClose: func() { p.release(entry) }}, nil
		}
		p.release(entry)
		if reused && ctx.Err() == nil {
			// Distinguish remote TCP refusal from a dead SSH transport:
			// ssh.OpenChannelError means the SSH connection itself answered.
			var openErr *ssh.OpenChannelError
			if !errors.As(err, &openErr) {
				p.retire(entry)
				continue
			}
		}
		return nil, err
	}
	return nil, errors.New("SSH 端口转发连接失败")
}

type pooledTCPStream struct {
	net.Conn
	once    sync.Once
	onClose func()
}

func (s *pooledTCPStream) Close() error {
	err := s.Conn.Close()
	s.once.Do(func() {
		if s.onClose != nil {
			s.onClose()
		}
	})
	return err
}

// WorkerSSH returns a RemoteWorker that executes one-off remote commands over
// the pooled SSH transport instead of opening a fresh SSH connection each time.
func (p *SSHPool) WorkerSSH(e Endpoint, signer ssh.Signer, route RouteDial) transport.RemoteWorker {
	if p == nil {
		return e.WorkerSSH(signer, route)
	}
	return transport.RemoteWorker{LinuxArch: e.LinuxArch, Directory: e.StateDirectory, Worker: e.WorkerPath, Run: func(ctx context.Context, command string, input io.Reader, output, diagnostics io.Writer) (int, error) {
		if err := e.Validate(); err != nil {
			return -1, err
		}
		for attempt := 0; attempt < 2; attempt++ {
			entry, reused, err := p.acquire(ctx, e, signer, route)
			if err != nil {
				return -1, err
			}
			sessionCh := make(chan struct {
				s   *ssh.Session
				err error
			}, 1)
			go func() {
				s, err := entry.client.NewSession()
				sessionCh <- struct {
					s   *ssh.Session
					err error
				}{s, err}
			}()
			openCtx := ctx
			var openCancel context.CancelFunc
			if reused {
				openCtx, openCancel = context.WithTimeout(ctx, p.reusedTimeout())
			} else {
				openCtx, openCancel = context.WithTimeout(ctx, 12*time.Second)
			}
			var session *ssh.Session
			select {
			case res := <-sessionCh:
				session, err = res.s, res.err
			case <-openCtx.Done():
				err = openCtx.Err()
				go func() {
					if res := <-sessionCh; res.s != nil {
						_ = res.s.Close()
					}
				}()
			}
			openCancel()
			if err != nil {
				p.release(entry)
				if reused && ctx.Err() == nil {
					p.retire(entry)
					continue
				}
				return -1, err
			}
			stop := context.AfterFunc(ctx, func() { _ = session.Close() })
			session.Stdin, session.Stdout, session.Stderr = input, output, diagnostics
			err = session.Run(command)
			stop()
			_ = session.Close()
			p.release(entry)
			if err == nil {
				return 0, nil
			}
			var status *ssh.ExitError
			if errors.As(err, &status) {
				return status.ExitStatus(), err
			}
			return -1, err
		}
		return -1, errors.New("SSH 命令通道建立失败")
	}}
}
