package app

import (
	"testing"
	"time"
)

func TestHistoryPeerPoolRejectsStaleGenerationAndShutdownPuts(t *testing.T) {
	var pool historyPeerPool
	key := historyPoolKey{device: "dev-1", epoch: "ep-1", route: "direct"}
	now := time.Now()

	peer, gen := pool.take(key, now)
	if peer != nil {
		t.Fatal("expected empty pool on first take")
	}

	var staleClosed bool
	pool.closeAll()
	pool.put(&historyPooledPeer{
		key:    key,
		cancel: func() { staleClosed = true },
	}, gen, now)
	if !staleClosed {
		t.Fatal("expected stale-generation put after closeAll to close immediately")
	}
	if got, _ := pool.take(key, now); got != nil {
		t.Fatal("expected pool to remain empty after rejecting stale put")
	}

	// Fresh generation works after closeAll (reconnect), then rejects permanently after shutdown.
	_, nextGen := pool.take(key, now)
	var liveClosed bool
	pool.put(&historyPooledPeer{
		key:    key,
		cancel: func() { liveClosed = true },
	}, nextGen, now)
	if liveClosed {
		t.Fatal("expected current-generation put to stay pooled")
	}
	pool.shutdown()
	if !liveClosed {
		t.Fatal("expected shutdown to close pooled peer")
	}

	var afterShutdownClosed bool
	pool.put(&historyPooledPeer{
		key:    key,
		cancel: func() { afterShutdownClosed = true },
	}, nextGen, now)
	if !afterShutdownClosed {
		t.Fatal("expected put after shutdown to close immediately")
	}
}
