package tailnet

import (
	"context"
	"errors"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"tailscale.com/ipn/ipnstate"
	"tailscale.com/tsnet"
	"tailscale.com/types/key"
	"testing"
	"time"
)

func TestOutboundPeerRemovalClosesOnlyItsStreams(t *testing.T) {
	n := NewOutboundNode(t.TempDir(), nil)
	n.server = &tsnet.Server{}
	peers := []Peer{{ID: "mac", Address: "100.64.0.2", Online: true}, {ID: "other", Address: "100.64.0.3", Online: true}}
	n.publish(Snapshot{State: "Running", Peers: peers}, func(Snapshot) {})
	makeStream := func(peer Peer) (*outboundStream, net.Conn) {
		left, right := net.Pipe()
		t.Cleanup(func() { left.Close(); right.Close() })
		return n.trackOutboundLocked(left, routeKey{peer: peer.ID, address: peer.Address, port: 22}), right
	}
	_, retired := makeStream(peers[0])
	other, live := makeStream(peers[1])
	n.publish(Snapshot{State: "Running", Peers: peers[1:]}, func(Snapshot) {})
	retired.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := retired.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
		t.Fatalf("revoked stream did not close: %v", err)
	}
	live.SetReadDeadline(time.Now().Add(time.Second))
	go other.Write([]byte{'x'})
	var b [1]byte
	if _, err := io.ReadFull(live, b[:]); err != nil || b[0] != 'x' {
		t.Fatalf("unrelated connection was dropped: %q %v", b, err)
	}
	other.Close()
	if len(n.outbound) != 0 {
		t.Fatal("closed connections still retained")
	}
}

func TestTailnetPeerChangingAddressDropsOldMeasurement(t *testing.T) {
	st := &ipnstate.Status{BackendState: "Running", Peer: map[key.NodePublic]*ipnstate.PeerStatus{key.NewNode().Public(): {
		ID: "same", Online: true, InNetworkMap: true, TailscaleIPs: []netip.Addr{netip.MustParseAddr("100.64.0.3")},
	}}}
	s := snapshotFromStatus(st, map[string]peerMeasurement{"same": {address: "100.64.0.2", sample: &Measurement{Milliseconds: 19}}})
	if len(s.Peers) != 1 || s.Peers[0].Measurement != nil {
		t.Fatalf("the prior address's sample was attributed to a new route: %+v", s.Peers)
	}
}

func TestOutboundPeerDialDoesNotStartANodeOrUseSystemRouting(t *testing.T) {
	n := NewOutboundNode(t.TempDir(), nil)
	// A published peer can outlive the node's netstack during handoff.
	// Dial must fail at the netstack boundary without invoking Server.Start.
	n.server = &tsnet.Server{Dir: n.directory, Hostname: "test-mobile", ControlURL: "http://127.0.0.1:1"}
	defer n.server.Close()
	n.status = Snapshot{State: "Running", Peers: []Peer{{ID: "mac", Address: "100.64.0.2", Online: true}}}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	for _, tc := range []struct{ peer, address, want string }{
		{"mac", "100.64.0.2:22", "内嵌网络尚未就绪"},
		{"mac", "100.64.0.2:65536", "Tailnet SSH 地址无效"},
		{"mac", "100.64.0.2:ssh", "Tailnet SSH 地址无效"},
		{"other", "100.64.0.2:22", "Tailnet 设备不可达"},
		{"mac", "100.64.0.3:22", "Tailnet 设备不可达"},
	} {
		_, err := n.DialPeer(ctx, tc.peer, tc.address)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("DialPeer(%q, %q) = %v, want %q", tc.peer, tc.address, err, tc.want)
		}
	}
	if n.server.Sys() != nil {
		t.Fatal("peer dial started a new node")
	}
}

func TestPeerCatalogDoesNotInventRTTOrUseHomeRelayAsPath(t *testing.T) {
	st := &ipnstate.Status{BackendState: "Running", Peer: map[key.NodePublic]*ipnstate.PeerStatus{key.NewNode().Public(): {ID: "peer", HostName: "Air", OS: "macOS", Online: true, InNetworkMap: true, TailscaleIPs: []netip.Addr{netip.MustParseAddr("100.64.0.1")}, Relay: "tok"}}}
	s := snapshotFromStatus(st, nil)
	if len(s.Peers) != 1 {
		t.Fatal(s)
	}
	p := s.Peers[0]
	if p.Measurement != nil {
		t.Fatal("unknown latency treated as measured", p)
	}
	m := measurementFromPing(&ipnstate.PingResult{LatencySeconds: .04, DERPRegionID: 2, DERPRegionCode: "tok"}, time.Now())
	if m.Path != "derp" || m.Region != "tok" || m.Milliseconds != 40 {
		t.Fatal(m)
	}
	if measurementFromPing(&ipnstate.PingResult{Err: "offline"}, time.Now()) != nil {
		t.Fatal("failed ping treated as zero RTT")
	}
}

func TestPeersOutsideCurrentNetworkMapAreNotDiscoverable(t *testing.T) {
	s := snapshotFromStatus(&ipnstate.Status{Peer: map[key.NodePublic]*ipnstate.PeerStatus{key.NewNode().Public(): {ID: "removed", HostName: "Former peer", Online: true, TailscaleIPs: []netip.Addr{netip.MustParseAddr("100.64.0.2")}, InNetworkMap: false}}}, nil)
	if len(s.Peers) != 0 {
		t.Fatal("stale peer was offered as a current target")
	}
}

func TestDialPeerDistinguishesStartingPausedAndOfflinePeer(t *testing.T) {
	n := NewOutboundNode(t.TempDir(), nil)
	ctx := context.Background()

	// Fresh node before tsnet starts should report starting, not offline.
	if _, err := n.DialPeer(ctx, "mac", "100.64.0.2:22"); !errors.Is(err, ErrTailnetStarting) {
		t.Fatalf("initial DialPeer error = %v, want ErrTailnetStarting", err)
	}

	n.status = Snapshot{State: "Starting"}
	if _, err := n.DialPeer(ctx, "mac", "100.64.0.2:22"); !errors.Is(err, ErrTailnetStarting) {
		t.Fatalf("Starting DialPeer error = %v, want ErrTailnetStarting", err)
	}

	for _, state := range []string{"Stopped", "NotStarted", "NeedsLogin"} {
		n.status = Snapshot{State: state}
		if _, err := n.DialPeer(ctx, "mac", "100.64.0.2:22"); !errors.Is(err, ErrTailnetPaused) {
			t.Fatalf("state %q DialPeer error = %v, want ErrTailnetPaused", state, err)
		}
	}

	n.server = &tsnet.Server{}
	n.status = Snapshot{
		State: "Running",
		Peers: []Peer{{ID: "mac", Address: "100.64.0.2", Online: false}},
	}
	if _, err := n.DialPeer(ctx, "mac", "100.64.0.2:22"); !errors.Is(err, ErrTailnetPeerOffline) {
		t.Fatalf("offline peer DialPeer error = %v, want ErrTailnetPeerOffline", err)
	}
}

func TestWakeNetworkQueuesWakeAction(t *testing.T) {
	n := NewOutboundNode(t.TempDir(), nil)
	if !n.WakeNetwork() {
		t.Fatal("WakeNetwork did not enqueue action")
	}
	select {
	case a := <-n.actions:
		if a.Kind != "wake" {
			t.Fatalf("queued action kind = %q, want wake", a.Kind)
		}
	default:
		t.Fatal("expected queued wake action")
	}
}

func TestPollFailureTrackerToleratesTransientRunningErrors(t *testing.T) {
	var tracker pollFailureTracker
	transient := context.DeadlineExceeded

	// Transient failures while Running must not immediately demote to Offline.
	for i := 1; i < pollOfflineThreshold; i++ {
		if tracker.shouldMarkOffline("Running", transient) {
			t.Fatalf("attempt %d prematurely demoted Running node to Offline", i)
		}
	}

	// A successful poll resets the consecutive failure counter.
	if tracker.shouldMarkOffline("Running", nil) {
		t.Fatal("nil error should never mark Offline")
	}
	for i := 1; i < pollOfflineThreshold; i++ {
		if tracker.shouldMarkOffline("Running", transient) {
			t.Fatalf("post-reset attempt %d prematurely demoted Running node", i)
		}
	}

	// Reaching the consecutive failure threshold demotes to Offline.
	if !tracker.shouldMarkOffline("Running", transient) {
		t.Fatalf("attempt %d did not demote Running node to Offline", pollOfflineThreshold)
	}

	// Non-Running states still surface poll errors immediately.
	tracker.reset()
	if !tracker.shouldMarkOffline("Starting", transient) {
		t.Fatal("non-Running state should surface poll errors immediately")
	}
}

func TestNodeInitialSnapshotMatchesPersistedIntent(t *testing.T) {
	// Never joined -> NotStarted (no false "Starting" flash on frame 0).
	emptyDir := t.TempDir()
	if got := NewOutboundNode(emptyDir, nil).InitialSnapshot(); got.State != "NotStarted" {
		t.Fatalf("empty dir InitialSnapshot = %+v, want NotStarted", got)
	}

	// Enrolled + connected intent -> Starting immediately on frame 0.
	connectedDir := t.TempDir()
	if err := writeIntent(connectedDir, nodeIntent{Mode: "connected", Hostname: "ios-phone"}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(connectedDir, "identity"), []byte("id"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := NewOutboundNode(connectedDir, nil).InitialSnapshot(); got.State != "Starting" || got.Hostname != "ios-phone" {
		t.Fatalf("connected dir InitialSnapshot = %+v, want Starting/ios-phone", got)
	}

	// Paused intent -> Stopped immediately on frame 0.
	pausedDir := t.TempDir()
	if err := writeIntent(pausedDir, nodeIntent{Mode: "paused", Hostname: "ios-phone"}); err != nil {
		t.Fatal(err)
	}
	if got := NewOutboundNode(pausedDir, nil).InitialSnapshot(); got.State != "Stopped" {
		t.Fatalf("paused dir InitialSnapshot = %+v, want Stopped", got)
	}

	// Signed out -> NotStarted.
	signedOutDir := t.TempDir()
	if err := writeIntent(signedOutDir, nodeIntent{Mode: "signed-out"}); err != nil {
		t.Fatal(err)
	}
	if got := NewOutboundNode(signedOutDir, nil).InitialSnapshot(); got.State != "NotStarted" {
		t.Fatalf("signed-out dir InitialSnapshot = %+v, want NotStarted", got)
	}
}
