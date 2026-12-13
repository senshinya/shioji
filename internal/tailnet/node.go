// Package tailnet owns the application's userspace node, never the system client.
package tailnet

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"tailscale.com/client/local"
	"tailscale.com/health"
	"tailscale.com/ipn"
	"tailscale.com/ipn/ipnstate"
	"tailscale.com/tailcfg"
	"tailscale.com/tsconst"
	"tailscale.com/tsnet"
)

type Measurement struct {
	Milliseconds             float64
	ObservedAt               time.Time
	Path, Region, RegionName string
}
type Peer struct {
	ID, Name, DNSName, Address, OS string
	Online                         bool
	Measurement                    *Measurement
}
type Snapshot struct {
	State, Hostname, Network, Address, Error string
	OperationID                              string
	Authorizing                              bool
	AuthURL                                  string `json:"-"`
	HostMigrationRequired                    bool   `json:"-"`
	Peers                                    []Peer
	Incoming                                 bool
	InboundEnabled                           bool
}
type Action struct{ Kind, Hostname, ID string }
type routeKey struct {
	peer, address string
	port          int
}
type Node struct {
	inbound               *inboundForwarder
	forwarding            bool
	outboundOnly          bool
	staging               bool
	resetting             bool
	directory             string
	secret                func() ([]byte, error)
	actions               chan Action
	mu                    sync.Mutex
	server                *tsnet.Server
	status                Snapshot
	bridges               map[routeKey]*bridge
	outbound              map[*outboundStream]routeKey
	bridgeDir             string
	startOverride         func(hostname string, staging bool) (*local.Client, error)
	healthRestartOverride func() bool
}

func New(directory string, secret func() ([]byte, error)) *Node {
	return &Node{directory: directory, secret: secret, actions: make(chan Action, 16), forwarding: true, bridges: map[routeKey]*bridge{}}
}

// NewOutboundNode is for control clients that have no inbound execution service.
func NewOutboundNode(directory string, secret func() ([]byte, error)) *Node {
	n := New(directory, secret)
	n.outboundOnly = true
	n.forwarding = false
	return n
}

// InitialSnapshot derives the immediate startup snapshot from persisted intent
// and identity files so UI callers can render the accurate initial phase on
// frame 0 without waiting for Node.Run's goroutine to publish.
func (n *Node) InitialSnapshot() Snapshot {
	intent, err := readIntent(n.directory)
	if err != nil {
		return Snapshot{State: "Offline", Error: "无法读取网络连接设置"}
	}
	hostname := intent.Hostname
	if hostname == "" {
		hostname = "shioji-mac"
	}
	_, identityErr := os.Stat(filepath.Join(n.directory, "identity"))
	hasIdentity := identityErr == nil
	switch intent.Mode {
	case "connected":
		if hasIdentity {
			return Snapshot{State: "Starting", Hostname: hostname}
		}
		return Snapshot{State: "Offline", Hostname: hostname}
	case "paused":
		return Snapshot{State: "Stopped", Hostname: hostname}
	case "signed-out":
		return Snapshot{State: "NotStarted"}
	default:
		if hasIdentity {
			return Snapshot{State: "Stopped", Hostname: hostname}
		}
		return Snapshot{State: "NotStarted"}
	}
}

var (
	// ErrTailnetStarting indicates the embedded tsnet node is still starting or
	// restoring connectivity rather than reporting that a remote peer is offline.
	ErrTailnetStarting = errors.New("内嵌网络尚未就绪")
	// ErrTailnetPaused indicates the local embedded tailnet node is paused or not
	// joined, so Tailnet routes are intentionally unavailable.
	ErrTailnetPaused = errors.New("Tailnet 已暂停或未连接")
	// ErrTailnetPeerOffline indicates the local tailnet node is running with a
	// current network map and the target peer is explicitly reported offline.
	ErrTailnetPeerOffline = errors.New("Tailnet 节点离线")
)

const (
	maxConcurrentPings       = 4
	pingRefreshInterval      = 15 * time.Second
	pollOfflineThreshold     = 3
	resetMinInterval         = 2 * time.Second
	healthRestartMinInterval = 15 * time.Second
)

type pollFailureTracker struct {
	consecutive int
}

func (t *pollFailureTracker) reset() {
	t.consecutive = 0
}

// shouldMarkOffline gates demoting a Running node to Offline (which detaches
// all active outbound streams) behind consecutive status failures so a single
// post-wake timeout does not drop every Tailnet session at once.
func (t *pollFailureTracker) shouldMarkOffline(currentState string, err error) bool {
	if err == nil {
		t.consecutive = 0
		return false
	}
	if currentState != "Running" {
		t.consecutive = 0
		return true
	}
	t.consecutive++
	return t.consecutive >= pollOfflineThreshold
}

// DialPeer opens an authorized SSH transport directly through the embedded node.
func (n *Node) DialPeer(ctx context.Context, peerID, address string) (net.Conn, error) {
	dst, err := netip.ParseAddrPort(address)
	if err != nil || dst.Port() == 0 || dst.Addr().Zone() != "" {
		return nil, errors.New("Tailnet SSH 地址无效")
	}
	host := dst.Addr().String()
	n.mu.Lock()
	server, dialErr := n.server, n.dialErrorLocked(peerID, host)
	n.mu.Unlock()
	if dialErr != nil {
		return nil, dialErr
	}
	sys := server.Sys()
	if sys == nil {
		return nil, ErrTailnetStarting
	}
	dialer, _ := sys.Dialer.GetOK()
	conn, err := dialNetstack(ctx, dialer, dst)
	if err != nil {
		return nil, err
	}
	n.mu.Lock()
	allowed := n.server == server && n.canDialPeerLocked(peerID, host)
	if allowed {
		conn = n.trackOutboundLocked(conn, routeKey{peer: peerID, address: host, port: int(dst.Port())})
	}
	n.mu.Unlock()
	if !allowed {
		conn.Close()
		return nil, errors.New("Tailnet 设备不可达或地址已改变")
	}
	return conn, nil
}

type outboundStream struct {
	net.Conn
	node *Node
}

func (s *outboundStream) Close() error {
	s.node.mu.Lock()
	delete(s.node.outbound, s)
	s.node.mu.Unlock()
	return s.Conn.Close()
}

func (n *Node) trackOutboundLocked(conn net.Conn, route routeKey) *outboundStream {
	if n.outbound == nil {
		n.outbound = make(map[*outboundStream]routeKey)
	}
	stream := &outboundStream{Conn: conn, node: n}
	n.outbound[stream] = route
	return stream
}

// Detach revoked connections under the same lock that publishes peer
// visibility. Close the underlying streams after releasing that lock.
func (n *Node) detachOutboundLocked() []net.Conn {
	var retiring []net.Conn
	for stream, route := range n.outbound {
		if n.server != nil && n.canDialPeerLocked(route.peer, route.address) {
			continue
		}
		delete(n.outbound, stream)
		retiring = append(retiring, stream.Conn)
	}
	return retiring
}

func closeOutboundStreams(streams []net.Conn) {
	for _, stream := range streams {
		stream.Close()
	}
}

func (n *Node) canDialPeerLocked(id, address string) bool {
	if id == "" || n.resetting || n.status.State != "Running" {
		return false
	}
	for _, peer := range n.status.Peers {
		if peer.ID == id && peer.Address == address && peer.Online {
			return true
		}
	}
	return false
}

func (n *Node) dialErrorLocked(id, address string) error {
	if id == "" {
		return errors.New("Tailnet 设备不可达或地址已改变")
	}
	if n.resetting {
		return ErrTailnetStarting
	}
	if n.server == nil || n.status.State != "Running" {
		switch n.status.State {
		case "", "Starting", "NoState":
			return ErrTailnetStarting
		case "Stopped", "NotStarted", "NeedsLogin", "NeedsMachineAuth":
			return ErrTailnetPaused
		default:
			return errors.New("Tailnet 设备不可达或地址已改变")
		}
	}
	for _, peer := range n.status.Peers {
		if peer.ID == id && peer.Address == address {
			if peer.Online {
				return nil
			}
			return fmt.Errorf("Tailnet 设备不可达或地址已改变：%w", ErrTailnetPeerOffline)
		}
	}
	return errors.New("Tailnet 设备不可达或地址已改变")
}

// WakeNetwork asks the embedded node to re-evaluate network interfaces and
// DERP/direct paths, e.g. when iOS returns to the foreground after suspension.
func (n *Node) WakeNetwork() bool {
	return n.Do(Action{Kind: "wake"})
}

// ResetNetwork rebuilds the embedded tsnet server in place from persisted
// credentials so wireguard-go receive loops and netmon/DERP/control sockets
// recover cleanly after OS suspension (e.g. iOS background socket reclamation).
func (n *Node) ResetNetwork() bool {
	n.mu.Lock()
	markResetting := n.server != nil && !n.staging
	if markResetting {
		n.resetting = true
	}
	n.mu.Unlock()
	if !n.Do(Action{Kind: "reset"}) {
		if markResetting {
			n.clearResetting()
		}
		return false
	}
	return true
}

type NodePhase string

const (
	NodePhaseUnenrolled NodePhase = "unenrolled"
	NodePhaseStarting   NodePhase = "starting"
	NodePhaseStaging    NodePhase = "staging"
	NodePhaseResetting  NodePhase = "resetting"
	NodePhaseRunning    NodePhase = "running"
	NodePhasePaused     NodePhase = "paused"
	NodePhaseOffline    NodePhase = "offline"
)

func (n *Node) Phase() NodePhase {
	n.mu.Lock()
	defer n.mu.Unlock()
	switch {
	case n.staging:
		return NodePhaseStaging
	case n.resetting:
		return NodePhaseResetting
	case n.status.State == "Running":
		return NodePhaseRunning
	case n.status.State == "Starting", n.status.State == "NoState":
		return NodePhaseStarting
	case n.status.State == "Stopped", n.status.State == "NeedsLogin", n.status.State == "NeedsMachineAuth":
		return NodePhasePaused
	case n.status.State == "Offline":
		return NodePhaseOffline
	default:
		return NodePhaseUnenrolled
	}
}

func (n *Node) isStaging() bool {
	n.mu.Lock()
	staging := n.staging
	n.mu.Unlock()
	return staging
}

func (n *Node) clearResetting() {
	n.mu.Lock()
	n.resetting = false
	n.mu.Unlock()
}

func (n *Node) setStaging(staging bool) {
	n.mu.Lock()
	n.staging = staging
	if staging {
		n.resetting = false
	}
	n.mu.Unlock()
}

// needsServerRestart reports whether the embedded tsnet instance has entered a
// non-recoverable socket state (such as wireguard-go's RoutineReceiveIncoming
// exiting after iOS defuncts UDP sockets in the background).
func (n *Node) needsServerRestart() bool {
	if n.healthRestartOverride != nil {
		return n.healthRestartOverride()
	}
	n.mu.Lock()
	s := n.server
	n.mu.Unlock()
	if s == nil {
		return false
	}
	sys := s.Sys()
	if sys == nil {
		return false
	}
	ht, ok := sys.HealthTracker.GetOK()
	if !ok || ht == nil {
		return false
	}
	state := ht.CurrentState()
	if state == nil {
		return false
	}
	_, broken := state.Warnings[health.WarnableCode(tsconst.HealthWarnableMagicsockReceiveFuncError)]
	return broken
}

func (n *Node) wakeNetworkStack() {
	n.mu.Lock()
	s := n.server
	n.mu.Unlock()
	if s == nil {
		return
	}
	sys := s.Sys()
	if sys == nil {
		return
	}
	nm, hasNM := sys.NetMon.GetOK()
	if ms, ok := sys.MagicSock.GetOK(); ok && ms != nil {
		anyUp := true
		if hasNM && nm != nil {
			anyUp = nm.InterfaceState().AnyInterfaceUp()
		}
		if anyUp {
			// Cycle networkUp around Rebind so defunct DERP connections are closed
			// before Rebind (avoiding stale rebind ping races) and home DERP is
			// re-established cleanly on the rebound sockets.
			ms.SetNetworkUp(false)
			ms.Rebind()
			ms.SetNetworkUp(true)
		} else {
			ms.Rebind()
		}
	}
	if hasNM && nm != nil {
		nm.InjectEvent()
	}
	if ms, ok := sys.MagicSock.GetOK(); ok && ms != nil {
		ms.ReSTUN("foreground-wake")
	}
}

func (n *Node) Do(a Action) bool {
	select {
	case n.actions <- a:
		return true
	default:
		return false
	}
}
func (n *Node) Snapshot() Snapshot {
	n.mu.Lock()
	defer n.mu.Unlock()
	s := n.status
	s.Peers = append([]Peer(nil), s.Peers...)
	return s
}

type peerMeasurement struct {
	address       string
	sample        *Measurement
	failures      int
	nextAttemptAt time.Time
	wasOnline     bool
}

func peerBackoff(failures int) time.Duration {
	if failures <= 0 {
		return pingRefreshInterval
	}
	shift := min(failures-1, 5)
	d := pingRefreshInterval << shift
	if d > 5*time.Minute {
		return 5 * time.Minute
	}
	return d
}

func measurementEqual(a, b *Measurement) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func snapshotEqual(a, b Snapshot) bool {
	if a.State != b.State || a.Network != b.Network || a.Hostname != b.Hostname || a.Address != b.Address ||
		a.AuthURL != b.AuthURL || a.Error != b.Error || a.OperationID != b.OperationID ||
		a.Authorizing != b.Authorizing || a.HostMigrationRequired != b.HostMigrationRequired ||
		a.Incoming != b.Incoming || a.InboundEnabled != b.InboundEnabled ||
		len(a.Peers) != len(b.Peers) {
		return false
	}
	for i := range a.Peers {
		pa, pb := a.Peers[i], b.Peers[i]
		if pa.ID != pb.ID || pa.Name != pb.Name || pa.DNSName != pb.DNSName || pa.Address != pb.Address ||
			pa.OS != pb.OS || pa.Online != pb.Online || !measurementEqual(pa.Measurement, pb.Measurement) {
			return false
		}
	}
	return true
}

func snapshotFromStatus(st *ipnstate.Status, measurements map[string]peerMeasurement) Snapshot {
	s := Snapshot{State: st.BackendState}
	if st.CurrentTailnet != nil {
		s.Network = st.CurrentTailnet.Name
	}
	if st.Self != nil {
		s.Hostname = st.Self.HostName
	}
	if len(st.TailscaleIPs) > 0 {
		s.Address = st.TailscaleIPs[0].String()
	}
	for _, p := range st.Peer {
		if p.ID == "" || p.ShareeNode || !p.InNetworkMap || len(p.TailscaleIPs) == 0 {
			continue
		}
		peer := Peer{ID: string(p.ID), Name: p.HostName, DNSName: strings.TrimSuffix(p.DNSName, "."), Address: p.TailscaleIPs[0].String(), OS: p.OS, Online: p.Online}
		if observed := measurements[peer.ID]; observed.address == peer.Address {
			peer.Measurement = observed.sample
		}
		s.Peers = append(s.Peers, peer)
	}
	sort.Slice(s.Peers, func(i, j int) bool {
		if s.Peers[i].Online != s.Peers[j].Online {
			return s.Peers[i].Online
		}
		return s.Peers[i].Name < s.Peers[j].Name
	})
	return s
}
func measurementFromPing(p *ipnstate.PingResult, now time.Time) *Measurement {
	if p == nil || p.Err != "" || p.IsLocalIP || p.LatencySeconds <= 0 {
		return nil
	}
	m := &Measurement{Milliseconds: p.LatencySeconds * 1000, ObservedAt: now, Path: "unknown"}
	switch {
	case p.PeerRelay != "":
		m.Path = "peer-relay"
	case p.Endpoint != "":
		m.Path = "direct"
	case p.DERPRegionID != 0:
		m.Path = "derp"
		m.Region = p.DERPRegionCode
	}
	return m
}
func (n *Node) start(hostname string, staging bool) (*local.Client, error) {
	if n.startOverride != nil {
		return n.startOverride(hostname, staging)
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.server != nil {
		return n.server.LocalClient()
	}
	if err := os.MkdirAll(n.directory, 0700); err != nil {
		return nil, err
	}
	if err := os.Chmod(n.directory, 0700); err != nil {
		return nil, err
	}
	if !staging {
		if _, err := os.Stat(filepath.Join(n.directory, "identity")); err != nil {
			return nil, fmt.Errorf("网络身份不可用：%w", ErrUserAction)
		}
	}
	key, err := n.secret()
	if err != nil {
		return nil, fmt.Errorf("无法读取 Tailnet 身份密钥：%w", ErrUserAction)
	}
	root := n.directory
	if staging {
		root = filepath.Join(root, "pending")
		if err = os.MkdirAll(root, 0700); err != nil {
			clear(key)
			return nil, err
		}
	}
	store, err := openStore(filepath.Join(root, "identity"), key)
	clear(key)
	if err != nil {
		return nil, fmt.Errorf("无法读取 Tailnet 身份：%w", ErrUserAction)
	}
	configurePrivacy()
	s := &tsnet.Server{Dir: root, Store: store, Hostname: hostname, Logf: func(string, ...any) {}, UserLogf: func(string, ...any) {}}
	if err = s.Start(); err != nil {
		s.Close()
		return nil, errors.New("无法启动内嵌 Tailnet 节点")
	}
	n.server = s
	return s.LocalClient()
}
func (n *Node) publish(s Snapshot, changed func(Snapshot)) {
	n.mu.Lock()
	if (s.State != "Running" || !n.forwarding) && n.inbound != nil {
		n.inbound.Close()
		n.inbound = nil
	}
	if s.State == "Running" && n.forwarding && n.inbound == nil && n.server != nil {
		n.inbound = newInbound(n.server.RegisterFallbackTCPHandler, n.server.TailscaleIPs)
	}
	s.Incoming = n.inbound != nil
	s.InboundEnabled = n.forwarding
	s.Peers = append([]Peer(nil), s.Peers...)
	same := n.status.State != "" && snapshotEqual(n.status, s)
	n.status = s
	for key, b := range n.bridges {
		if !n.canDialPeerLocked(key.peer, key.address) {
			b.Drop()
		}
	}
	retiring := n.detachOutboundLocked()
	n.mu.Unlock()
	closeOutboundStreams(retiring)
	if !same {
		changed(s)
	}
}
func (n *Node) Run(ctx context.Context, changed func(Snapshot)) {
	owner, err := lockIdentity(n.directory)
	if err != nil {
		n.publish(Snapshot{State: "Offline", Error: err.Error()}, changed)
		return
	}
	defer owner.Close()
	n.run(ctx, changed)
}

func (n *Node) run(ctx context.Context, changed func(Snapshot)) {
	defer n.Close()
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	intent, err := readIntent(n.directory)
	if err != nil {
		n.publish(Snapshot{State: "Offline", Error: "无法读取网络连接设置"}, changed)
		return
	}
	n.mu.Lock()
	n.forwarding = !n.outboundOnly && intent.forwardingEnabled()
	n.mu.Unlock()
	hostname := intent.Hostname
	if hostname == "" {
		hostname = "shioji-mac"
	}
	var lc *local.Client
	var last Snapshot
	operation := ""
	operationError := ""
	login := false
	measurements := map[string]peerMeasurement{}
	var retry startupRetry
	var pollFailures pollFailureTracker
	var lastRestartAt time.Time
	watchEvents := make(chan struct{}, 1)
	var watchCancel context.CancelFunc
	stopWatch := func() {
		if watchCancel != nil {
			watchCancel()
			watchCancel = nil
		}
	}
	defer stopWatch()

	type pingObservation struct {
		gen     uint64
		peerID  string
		address string
		sample  *Measurement
	}
	pingResults := make(chan pingObservation, 16)
	pingInFlight := map[string]bool{}
	var derpMu sync.Mutex
	derpRegions := map[int]string{}
	var derpFetchedAt time.Time
	lookupDERPRegion := func(call context.Context, client *local.Client, regionID int) string {
		if regionID == 0 {
			return ""
		}
		derpMu.Lock()
		if name, ok := derpRegions[regionID]; ok && time.Since(derpFetchedAt) < 5*time.Minute {
			derpMu.Unlock()
			return name
		}
		derpMu.Unlock()
		dm, err := client.CurrentDERPMap(call)
		if err != nil || dm == nil {
			return ""
		}
		fresh := make(map[int]string, len(dm.Regions))
		for id, r := range dm.Regions {
			if r != nil {
				fresh[int(id)] = r.RegionName
			}
		}
		derpMu.Lock()
		derpRegions = fresh
		derpFetchedAt = time.Now()
		name := derpRegions[regionID]
		derpMu.Unlock()
		return name
	}
	var clientGen uint64
	var lastPollAt time.Time
	setClient := func(next *local.Client) {
		if next == lc {
			return
		}
		stopWatch()
		clientGen++
		clear(pingInFlight)
		derpMu.Lock()
		clear(derpRegions)
		derpFetchedAt = time.Time{}
		derpMu.Unlock()
		pollFailures.reset()
		lc = next
		if lc != nil {
			wctx, cancel := context.WithCancel(ctx)
			watchCancel = cancel
			go watchIPNBus(wctx, lc, watchEvents)
		}
	}
	resetPeerBackoffs := func() {
		for id, m := range measurements {
			m.failures = 0
			m.nextAttemptAt = time.Time{}
			measurements[id] = m
		}
	}
	schedulePings := func(minAge time.Duration) {
		if lc == nil || last.State != "Running" {
			return
		}
		active := len(pingInFlight)
		if active >= maxConcurrentPings {
			return
		}
		client := lc
		gen := clientGen
		now := time.Now()
		for _, p := range last.Peers {
			m := measurements[p.ID]
			if !p.Online {
				if m.wasOnline {
					m.wasOnline = false
					measurements[p.ID] = m
				}
				continue
			}
			// Peer transitioned offline -> online: clear failure backoff immediately.
			if !m.wasOnline {
				m.wasOnline = true
				m.failures = 0
				m.nextAttemptAt = time.Time{}
				measurements[p.ID] = m
			}
			if active >= maxConcurrentPings {
				continue
			}
			if pingInFlight[p.ID] {
				continue
			}
			if m.address == p.Address {
				if !m.nextAttemptAt.IsZero() && now.Before(m.nextAttemptAt) {
					continue
				}
				if m.sample != nil && now.Sub(m.sample.ObservedAt) < minAge {
					continue
				}
			}
			ip, e := netip.ParseAddr(p.Address)
			if e != nil {
				continue
			}
			pingInFlight[p.ID] = true
			active++
			peerID, peerAddr := p.ID, p.Address
			go func() {
				call, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
				defer cancel()
				var sample *Measurement
				if res, e := client.Ping(call, ip, tailcfg.PingDisco); e == nil {
					if observed := measurementFromPing(res, time.Now()); observed != nil {
						if observed.Path == "derp" {
							observed.RegionName = lookupDERPRegion(call, client, int(res.DERPRegionID))
						}
						sample = observed
					}
				}
				select {
				case pingResults <- pingObservation{gen: gen, peerID: peerID, address: peerAddr, sample: sample}:
				case <-ctx.Done():
				}
			}()
		}
	}
	stopped := func() Snapshot {
		state := "NotStarted"
		if intent.Mode == "paused" {
			state = "Stopped"
		}
		return Snapshot{State: state, Hostname: hostname, OperationID: operation}
	}
	fail := func(message string) {
		operationError = message
		if n.isStaging() {
			last.State = "NeedsLogin"
		} else if lc == nil && intent.Mode == "connected" {
			last.State = "Offline"
		}
		last.Error = message
		last.AuthURL = ""
		last.Authorizing = false
		n.publish(last, changed)
	}
	poll := func() {
		if lc == nil {
			return
		}
		call, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		st, e := lc.Status(call)
		if e != nil {
			if ctx.Err() != nil {
				return
			}
			if !pollFailures.shouldMarkOffline(last.State, e) {
				return
			}
			last.State = "Offline"
			last.AuthURL = ""
			last.Error = "无法读取网络状态"
			n.publish(last, changed)
			return
		}
		pollFailures.reset()
		s := snapshotFromStatus(st, measurements)
		s.OperationID = operation
		s.Error = operationError
		s.Authorizing = login
		if login {
			s.AuthURL = st.AuthURL
		}
		if s.State == "Running" && login {
			if n.isStaging() {
				n.mu.Lock()
				store := n.server.Store.(*encryptedStore)
				n.mu.Unlock()
				if e = store.promote(filepath.Join(n.directory, "identity")); e != nil {
					fail("无法保存网络身份，请重试")
					return
				}
				n.setStaging(false)
			}
			intent = nodeIntent{Mode: "connected", Hostname: s.Hostname, Forwarding: intent.Forwarding}
			if e = writeIntent(n.directory, intent); e != nil {
				fail("无法保存网络连接设置")
				return
			}
			login = false
			s.Authorizing = false
			s.AuthURL = ""
		}
		last = s
		lastPollAt = time.Now()
		n.publish(s, changed)
	}
	restartServer := func() {
		lastRestartAt = time.Now()
		retry.clear()
		setClient(nil)
		clear(measurements)
		last = Snapshot{State: "Starting", Hostname: hostname, OperationID: operation}
		n.publish(last, changed)
		n.closeServer()
		started, startErr := n.start(hostname, false)
		if startErr != nil {
			retry.fail(startErr, time.Now())
			last.State, last.Error = "Offline", startErr.Error()
			n.publish(last, changed)
			return
		}
		operationError = ""
		setClient(started)
	}
	if intent.Mode == "connected" {
		if _, statErr := os.Stat(filepath.Join(n.directory, "identity")); statErr == nil {
			last = Snapshot{State: "Starting", Hostname: hostname}
			n.publish(last, changed)
		}
		var started *local.Client
		started, err = n.start(hostname, false)
		if err != nil {
			retry.fail(err, time.Now())
			last = Snapshot{State: "Offline", Error: err.Error()}
			n.publish(last, changed)
		} else {
			setClient(started)
			poll()
			schedulePings(pingRefreshInterval)
		}
	} else {
		last = stopped()
		if intent.Mode == "" {
			if _, e := os.Stat(filepath.Join(n.directory, "identity")); e == nil {
				last.State = "Stopped"
			}
		}
		n.publish(last, changed)
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-watchEvents:
			poll()
			schedulePings(pingRefreshInterval)
		case obs := <-pingResults:
			if obs.gen != clientGen {
				continue
			}
			delete(pingInFlight, obs.peerID)
			now := time.Now()
			prev := measurements[obs.peerID]
			peerIdx := -1
			peerOnline := false
			for i := range last.Peers {
				if last.Peers[i].ID == obs.peerID && last.Peers[i].Address == obs.address {
					peerIdx = i
					peerOnline = last.Peers[i].Online
					break
				}
			}
			if obs.sample != nil {
				measurements[obs.peerID] = peerMeasurement{
					address:       obs.address,
					sample:        obs.sample,
					failures:      0,
					nextAttemptAt: now.Add(pingRefreshInterval),
					wasOnline:     peerOnline,
				}
				if peerIdx >= 0 {
					peers := append([]Peer(nil), last.Peers...)
					peers[peerIdx].Measurement = obs.sample
					last.Peers = peers
					n.publish(last, changed)
				}
			} else {
				failures := prev.failures + 1
				if prev.address != obs.address {
					failures = 1
				}
				measurements[obs.peerID] = peerMeasurement{
					address:       obs.address,
					sample:        prev.sample,
					failures:      failures,
					nextAttemptAt: now.Add(peerBackoff(failures)),
					wasOnline:     peerOnline,
				}
			}
			schedulePings(pingRefreshInterval)
		case a := <-n.actions:
			if a.ID != "" && a.ID == operation {
				continue
			}
			if a.ID != "" {
				operation = a.ID
			}
			last.OperationID = operation
			operationError = ""
			call, cancel := context.WithTimeout(ctx, 8*time.Second)
			err = nil
			wakeFresh := false
			switch a.Kind {
			case "refresh":
				resetPeerBackoffs()
				// Refresh the existing owner below, without starting or reenrolling it.
				if lc == nil {
					n.publish(last, changed)
				}
			case "wake":
				resetPeerBackoffs()
				// Re-check interfaces and DERP/direct paths after mobile background suspension.
				// If wireguard-go's receive loop exited after OS socket reclamation, in-place
				// Rebind cannot revive it; rebuild the embedded server instead.
				if lc != nil && !n.isStaging() && intent.Mode == "connected" && n.needsServerRestart() &&
					(lastRestartAt.IsZero() || time.Since(lastRestartAt) >= healthRestartMinInterval) {
					restartServer()
					wakeFresh = true
					break
				}
				n.wakeNetworkStack()
				wakeFresh = true
				if lc == nil {
					if intent.Mode == "connected" && retry.pending() {
						restartServer()
					} else {
						n.publish(last, changed)
					}
				}
			case "reset":
				n.clearResetting()
				if n.isStaging() || intent.Mode != "connected" {
					if lc == nil {
						n.publish(last, changed)
					}
					break
				}
				if lc != nil {
					if !lastRestartAt.IsZero() && time.Since(lastRestartAt) < resetMinInterval {
						n.wakeNetworkStack()
						wakeFresh = true
						break
					}
					restartServer()
					wakeFresh = true
				} else if retry.pending() {
					restartServer()
					wakeFresh = true
				} else {
					n.publish(last, changed)
				}
			case "join":
				// A new browser enrollment gets its own provisional keys. A canceled URL
				// can never authorize a later attempt or overwrite the old enrolled node.
				setClient(nil)
				if err = n.retirePending(); err == nil {
					clear(measurements)
					hostname = a.Hostname
					if hostname == "" {
						hostname = "shioji-mac"
					}
					last = Snapshot{State: "Starting", OperationID: operation, Authorizing: true}
					n.publish(last, changed)
					n.setStaging(true)
					var started *local.Client
					started, err = n.start(hostname, true)
					if err == nil {
						setClient(started)
					}
				}
				if err == nil {
					login = true
					err = lc.StartLoginInteractive(call)
				}
			case "resume":
				retry.clear()
				if n.isStaging() {
					setClient(nil)
					err = n.retirePending()
				}
				if err == nil {
					hostname = intent.Hostname
					if hostname == "" {
						hostname = "shioji-mac"
					}
					intent = nodeIntent{Mode: "connected", Hostname: hostname, Forwarding: intent.Forwarding}
					err = writeIntent(n.directory, intent)
					if err == nil {
						last = Snapshot{State: "Starting", Hostname: hostname, OperationID: operation}
						n.publish(last, changed)
						var started *local.Client
						started, err = n.start(hostname, false)
						if err == nil {
							setClient(started)
						}
					}
				}
				if err == nil {
					_, err = lc.EditPrefs(call, &ipn.MaskedPrefs{WantRunningSet: true, Prefs: ipn.Prefs{WantRunning: true}})
					if err == nil {
						intent = nodeIntent{Mode: "connected", Hostname: hostname, Forwarding: intent.Forwarding}
						err = writeIntent(n.directory, intent)
					}
				}
			case "cancel":
				retry.clear()
				login = false
				if n.isStaging() {
					setClient(nil)
					err = n.retirePending()
				}
				if err == nil && intent.Mode == "connected" {
					var started *local.Client
					started, err = n.start(intent.Hostname, false)
					if err == nil {
						setClient(started)
					}
				}
				last = stopped()
				n.publish(last, changed)
			case "pause":
				retry.clear()
				login = false
				setClient(nil)
				if n.isStaging() {
					err = n.retirePending()
				} else {
					n.closeServer()
				}
				intent = nodeIntent{Mode: "paused", Hostname: hostname, Forwarding: intent.Forwarding}
				if err == nil {
					err = writeIntent(n.directory, intent)
				}
				last = stopped()
				n.publish(last, changed)
			case "logout":
				retry.clear()
				login = false
				clear(measurements)
				if lc != nil {
					err = lc.Logout(call)
				}
				setClient(nil)
				if n.isStaging() {
					e := n.retirePending()
					if err == nil {
						err = e
					}
				} else {
					n.closeServer()
				}
				intent = nodeIntent{Mode: "signed-out", Hostname: hostname, Forwarding: intent.Forwarding}
				if err == nil {
					err = writeIntent(n.directory, intent)
				}
				last = stopped()
				n.publish(last, changed)
			case "incoming-on", "incoming-off":
				if n.outboundOnly {
					cancel()
					continue
				}
				enabled := a.Kind == "incoming-on"
				next := intent
				next.Forwarding = &enabled
				err = writeIntent(n.directory, next)
				if err == nil {
					intent = next
					n.mu.Lock()
					n.forwarding = enabled
					n.mu.Unlock()
					n.publish(last, changed)
				}

			}
			cancel()
			if err != nil {
				if lc == nil && intent.Mode == "connected" {
					retry.fail(err, time.Now())
				}
				message := "网络操作失败，请重试"
				if a.Kind == "incoming-on" {
					message = "无法保存入站转发设置，请重试"
				}
				fail(message)
			} else if lc != nil {
				poll()
				if wakeFresh {
					schedulePings(3 * time.Second)
				} else {
					schedulePings(pingRefreshInterval)
				}
			}
		case <-ticker.C:
			n.mu.Lock()
			n.pruneBridgesLocked(time.Now())
			n.mu.Unlock()
			if lc != nil && !n.isStaging() && intent.Mode == "connected" && n.needsServerRestart() &&
				(lastRestartAt.IsZero() || time.Since(lastRestartAt) >= healthRestartMinInterval) {
				restartServer()
			}
			if lc == nil && intent.Mode == "connected" && retry.due(time.Now()) {
				var started *local.Client
				started, err = n.start(hostname, false)
				if err != nil {
					retry.fail(err, time.Now())
					last.State, last.Error = "Offline", err.Error()
					n.publish(last, changed)
				} else {
					retry.clear()
					operationError = ""
					setClient(started)
				}
			}
			if lc != nil && (last.State != "Running" || login || lastPollAt.IsZero() || time.Since(lastPollAt) >= 30*time.Second) {
				poll()
			}
			schedulePings(pingRefreshInterval)
		}
	}
}

func watchIPNBus(ctx context.Context, lc *local.Client, events chan<- struct{}) {
	mask := ipn.NotifyInitialState | ipn.NotifyInitialStatus | ipn.NotifyPeerPatches
	for ctx.Err() == nil {
		watcher, err := lc.WatchIPNBus(ctx, mask)
		if err != nil {
			select {
			case <-ctx.Done():
				return
			case <-time.After(500 * time.Millisecond):
				continue
			}
		}
		for {
			notify, err := watcher.Next()
			if err != nil {
				_ = watcher.Close()
				break
			}
			if notify.State != nil ||
				notify.LoginFinished != nil ||
				notify.SelfChange != nil ||
				notify.BrowseToURL != nil ||
				notify.InitialStatus != nil ||
				notify.ErrMessage != nil ||
				len(notify.PeersChanged) > 0 ||
				len(notify.PeerChangedPatch) > 0 ||
				len(notify.PeersRemoved) > 0 {
				select {
				case events <- struct{}{}:
				default:
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(250 * time.Millisecond):
		}
	}
}

// Route exposes only one visible peer and SSH port, never a general TCP proxy.
func (n *Node) Route(peer, address string, port int) (string, error) {
	if peer == "" || address == "" || port < 0 || port > 65535 {
		return "", errors.New("Tailnet 连接无效")
	}
	if port == 0 {
		port = 22
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.bridgeDir == "" {
		var err error
		n.bridgeDir, err = os.MkdirTemp(socketDirectory(), "shioji-tailnet-")
		if err != nil {
			return "", err
		}
	}
	key := routeKey{peer, address, port}
	n.pruneBridgesLocked(time.Now())
	if b := n.bridges[key]; b != nil {
		b.mu.Lock()
		b.lastUse = time.Now()
		b.mu.Unlock()
		return b.listener.Addr().String(), nil
	}
	if len(n.bridges) >= 128 {
		return "", errors.New("Tailnet 连接路径过多，请稍后重试")
	}
	path := filepath.Join(n.bridgeDir, "ssh-"+randomID()+".sock")
	b, err := newBridge(path, func(ctx context.Context) (net.Conn, error) {
		n.mu.Lock()
		s, st := n.server, n.status
		allowed := false
		for _, p := range st.Peers {
			if p.ID == peer && p.Address == address && p.Online {
				allowed = true
				break
			}
		}
		n.mu.Unlock()
		if s == nil || st.State != "Running" || !allowed {
			return nil, errors.New("Tailnet 设备不可达")
		}
		ip, err := netip.ParseAddr(address)
		if err != nil {
			return nil, err
		}
		return dialNetstack(ctx, s.Sys().Dialer.Get(), netip.AddrPortFrom(ip, uint16(port)))
	})
	if err != nil {
		return "", err
	}
	n.bridges[key] = b
	return path, nil
}

func (n *Node) pruneBridgesLocked(now time.Time) {
	for key, b := range n.bridges {
		if b.idleBefore(now.Add(-2 * time.Minute)) {
			b.Close()
			delete(n.bridges, key)
		}
	}
}
func (n *Node) Close() {
	n.mu.Lock()
	s := n.server
	if n.inbound != nil {
		n.inbound.Close()
		n.inbound = nil
	}
	n.server = nil
	n.resetting = false
	retiring := n.detachOutboundLocked()
	for _, b := range n.bridges {
		b.Close()
	}
	n.bridges = map[routeKey]*bridge{}
	dir := n.bridgeDir
	n.bridgeDir = ""
	n.mu.Unlock()
	closeOutboundStreams(retiring)
	if s != nil {
		s.Close()
	}
	if dir != "" {
		os.RemoveAll(dir)
	}
}
