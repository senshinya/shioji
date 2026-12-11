package app

import (
	"context"
	"net"
	"sync"
	"time"

	"shioji/internal/protocol"
)

const (
	lanePoolMaxIdle       = 4
	lanePoolIdleTTL       = 45 * time.Second
	laneMutationPingAfter = 10 * time.Second
)

type lanePoolKey struct {
	device     string
	generation string
	epoch      string
	route      string
}

type lanePooledPeer struct {
	key      lanePoolKey
	client   *protocol.Client
	cancel   context.CancelFunc
	lastUsed time.Time
}

func (p *lanePooledPeer) close() {
	if p == nil {
		return
	}
	if p.client != nil {
		_ = p.client.Close()
	}
	if p.cancel != nil {
		p.cancel()
	}
}

// lanePeerPool caches authenticated, same-generation worker connections for
// concurrent command lanes and receipt reconciliation, avoiding per-RPC SSH
// forks and protocol handshakes on steady-state interactions.
type lanePeerPool struct {
	mu     sync.Mutex
	gen    uint64
	closed bool
	peers  []*lanePooledPeer
	timer  *time.Timer
}

func (p *lanePeerPool) take(key lanePoolKey, now time.Time) (*lanePooledPeer, uint64) {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil, 0
	}
	gen := p.gen
	var chosen *lanePooledPeer
	var stale []*lanePooledPeer
	kept := p.peers[:0]
	for _, entry := range p.peers {
		if now.Sub(entry.lastUsed) >= lanePoolIdleTTL || entry.key != key {
			stale = append(stale, entry)
			continue
		}
		kept = append(kept, entry)
	}
	// Prefer the most recently used connection (LIFO) so the warmest socket is reused first.
	if n := len(kept); n > 0 {
		chosen = kept[n-1]
		kept = kept[:n-1]
	}
	p.peers = kept
	p.rescheduleLocked(now)
	p.mu.Unlock()
	for _, entry := range stale {
		entry.close()
	}
	return chosen, gen
}

func (p *lanePeerPool) put(entry *lanePooledPeer, expectedGen uint64, now time.Time) {
	if entry == nil {
		return
	}
	entry.lastUsed = now
	p.mu.Lock()
	if p.closed || p.gen != expectedGen {
		p.mu.Unlock()
		entry.close()
		return
	}
	var evicted []*lanePooledPeer
	kept := p.peers[:0]
	for _, existing := range p.peers {
		if now.Sub(existing.lastUsed) >= lanePoolIdleTTL || existing.key != entry.key {
			evicted = append(evicted, existing)
			continue
		}
		kept = append(kept, existing)
	}
	kept = append(kept, entry)
	for len(kept) > lanePoolMaxIdle {
		evicted = append(evicted, kept[0])
		kept = kept[1:]
	}
	p.peers = kept
	p.rescheduleLocked(now)
	p.mu.Unlock()
	for _, old := range evicted {
		old.close()
	}
}

func (p *lanePeerPool) rescheduleLocked(now time.Time) {
	if p.timer != nil {
		p.timer.Stop()
		p.timer = nil
	}
	if p.closed || len(p.peers) == 0 {
		return
	}
	oldest := p.peers[0].lastUsed
	for _, entry := range p.peers[1:] {
		if entry.lastUsed.Before(oldest) {
			oldest = entry.lastUsed
		}
	}
	wait := max(time.Second, lanePoolIdleTTL-now.Sub(oldest))
	p.timer = time.AfterFunc(wait, p.evictExpired)
}

func (p *lanePeerPool) evictExpired() {
	now := time.Now()
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	var expired []*lanePooledPeer
	kept := p.peers[:0]
	for _, entry := range p.peers {
		if now.Sub(entry.lastUsed) >= lanePoolIdleTTL {
			expired = append(expired, entry)
			continue
		}
		kept = append(kept, entry)
	}
	p.peers = kept
	p.rescheduleLocked(now)
	p.mu.Unlock()
	for _, entry := range expired {
		entry.close()
	}
}

func (p *lanePeerPool) closeAll() {
	p.mu.Lock()
	p.gen++
	all := p.peers
	p.peers = nil
	if p.timer != nil {
		p.timer.Stop()
		p.timer = nil
	}
	p.mu.Unlock()
	for _, entry := range all {
		entry.close()
	}
}

func (p *lanePeerPool) shutdown() {
	p.mu.Lock()
	p.closed = true
	p.gen++
	all := p.peers
	p.peers = nil
	if p.timer != nil {
		p.timer.Stop()
		p.timer = nil
	}
	p.mu.Unlock()
	for _, entry := range all {
		entry.close()
	}
}

func dialPooledLanePeer(
	parentCtx, dialCtx context.Context,
	dial func(context.Context) (net.Conn, error),
	device, generation string,
	key lanePoolKey,
	handshakeTimeout time.Duration,
) (*lanePooledPeer, error) {
	handshakeCtx := dialCtx
	var handshakeCancel context.CancelFunc
	if handshakeTimeout > 0 {
		handshakeCtx, handshakeCancel = context.WithTimeout(dialCtx, handshakeTimeout)
	}
	connCtx, connCancel := context.WithCancel(parentCtx)
	stopDialTimeout := context.AfterFunc(handshakeCtx, connCancel)
	peer, err := connectWorkerGenerationWithTimeout(
		handshakeCtx,
		func(context.Context) (net.Conn, error) { return dial(connCtx) },
		device,
		generation,
		handshakeTimeout,
	)
	timedOut := !stopDialTimeout()
	if handshakeCancel != nil {
		handshakeCancel()
	}
	if err != nil {
		connCancel()
		if timedOut && parentCtx.Err() == nil {
			if dialCtx.Err() != nil {
				return nil, dialCtx.Err()
			}
			return nil, context.DeadlineExceeded
		}
		return nil, err
	}
	if timedOut {
		_ = peer.Close()
		connCancel()
		if dialCtx.Err() != nil {
			return nil, dialCtx.Err()
		}
		return nil, context.DeadlineExceeded
	}
	return &lanePooledPeer{
		key:      key,
		client:   peer,
		cancel:   connCancel,
		lastUsed: time.Now(),
	}, nil
}
