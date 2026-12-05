package tailnet

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"tailscale.com/net/tsdial"
	"testing"
)

func TestNetstackDialNeverFallsThroughWhenPeerLeaves(t *testing.T) {
	expected := errors.New("peer no longer in network")
	calls := 0
	d := &tsdial.Dialer{UseNetstackForIP: func(netip.Addr) bool { return false }, NetstackDialTCP: func(context.Context, netip.AddrPort) (net.Conn, error) { calls++; return nil, expected }}
	_, err := dialNetstack(context.Background(), d, netip.MustParseAddrPort("100.64.0.1:22"))
	if !errors.Is(err, expected) || calls != 1 {
		t.Fatal("netstack-only boundary was bypassed", calls, err)
	}
}
