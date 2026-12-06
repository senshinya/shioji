package tailnet

import (
	"testing"
	"time"
)

func TestPeerBackoffAndSnapshotEqual(t *testing.T) {
	if got := peerBackoff(1); got != pingRefreshInterval {
		t.Fatalf("first failure backoff = %v, want %v", got, pingRefreshInterval)
	}
	if got := peerBackoff(2); got != 2*pingRefreshInterval {
		t.Fatalf("second failure backoff = %v, want %v", got, 2*pingRefreshInterval)
	}
	if got := peerBackoff(10); got != 5*time.Minute {
		t.Fatalf("capped failure backoff = %v, want %v", got, 5*time.Minute)
	}

	now := time.Now().UTC()
	m1 := &Measurement{Path: "direct", Milliseconds: 12, ObservedAt: now}
	m2 := &Measurement{Path: "direct", Milliseconds: 12, ObservedAt: now}
	a := Snapshot{
		State:    "Running",
		Hostname: "mac",
		Peers: []Peer{
			{ID: "p1", Name: "peer", Address: "100.64.0.2", Online: true, Measurement: m1},
		},
	}
	b := Snapshot{
		State:    "Running",
		Hostname: "mac",
		Peers: []Peer{
			{ID: "p1", Name: "peer", Address: "100.64.0.2", Online: true, Measurement: m2},
		},
	}
	if !snapshotEqual(a, b) {
		t.Fatal("expected identical snapshots to be equal")
	}
	b.Peers[0].Measurement = &Measurement{Path: "derp", RegionName: "Tokyo", Milliseconds: 45, ObservedAt: now}
	if snapshotEqual(a, b) {
		t.Fatal("expected changed measurement to break equality")
	}
}

func TestPublishSkipsUnchangedSnapshots(t *testing.T) {
	n := New(t.TempDir(), nil)
	calls := 0
	cb := func(Snapshot) { calls++ }
	s := Snapshot{State: "Running", Hostname: "mac", Address: "100.64.0.1"}
	n.publish(s, cb)
	n.publish(s, cb)
	if calls != 1 {
		t.Fatalf("expected 1 callback for identical snapshots, got %d", calls)
	}
	s.Address = "100.64.0.2"
	n.publish(s, cb)
	if calls != 2 {
		t.Fatalf("expected 2nd callback on snapshot change, got %d", calls)
	}
}
