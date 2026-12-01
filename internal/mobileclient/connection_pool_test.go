package mobileclient

import (
	"errors"
	"slices"
	"testing"

	"shioji/internal/app"
)

func TestConnectionPoolDefaultLimitAndLRUEviction(t *testing.T) {
	pool := NewConnectionPool(0)
	if pool.Limit() != app.DefaultMobileMaxConnections {
		t.Fatalf("default limit = %d, want %d", pool.Limit(), app.DefaultMobileMaxConnections)
	}
	for _, id := range []string{"d1", "d2", "d3", "d4", "d5"} {
		evicted, err := pool.TryAcquire(id, nil, nil)
		if err != nil || len(evicted) != 0 {
			t.Fatalf("acquire %s: evicted=%v err=%v", id, evicted, err)
		}
	}
	// Touch d1 so d2 becomes the least-recently-used device.
	if !pool.Touch("d1") {
		t.Fatal("expected Touch(d1) to succeed")
	}
	var closed []string
	evicted, err := pool.TryAcquire("d6", nil, func(id string) error {
		closed = append(closed, id)
		return nil
	})
	if err != nil {
		t.Fatalf("acquire d6 failed: %v", err)
	}
	if !slices.Equal(evicted, []string{"d2"}) || !slices.Equal(closed, []string{"d2"}) {
		t.Fatalf("evicted=%v closed=%v, want [d2]", evicted, closed)
	}
	want := []string{"d3", "d4", "d5", "d1", "d6"}
	if !slices.Equal(pool.Active(), want) {
		t.Fatalf("active=%v, want %v", pool.Active(), want)
	}
}

func TestConnectionPoolPriorityProtectionAndEvictFallback(t *testing.T) {
	pool := NewConnectionPool(3)
	for _, id := range []string{"d1", "d2", "d3"} {
		if _, err := pool.TryAcquire(id, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	// d1 is hard-protected (-1); d2 fails flushDrafts; d3 is priority 1 and succeeds.
	priority := func(id string) int {
		switch id {
		case "d1":
			return -1
		case "d2":
			return 0
		default:
			return 1
		}
	}
	flushErr := errors.New("draft flush failed")
	evicted, err := pool.TryAcquire("d4", priority, func(id string) error {
		if id == "d2" {
			return flushErr
		}
		return nil
	})
	if err != nil {
		t.Fatalf("expected fallback to d3, got err=%v", err)
	}
	if !slices.Equal(evicted, []string{"d3"}) {
		t.Fatalf("evicted=%v, want [d3]", evicted)
	}
	if !pool.Has("d1") || !pool.Has("d2") || !pool.Has("d4") || pool.Has("d3") {
		t.Fatalf("unexpected active pool: %v", pool.Active())
	}

	// When every remaining device is hard-protected, TryAcquire returns ErrConnectionLimitReached.
	_, err = pool.TryAcquire("d5", func(string) int { return -1 }, nil)
	if !errors.Is(err, ErrConnectionLimitReached) {
		t.Fatalf("err=%v, want ErrConnectionLimitReached", err)
	}
	if pool.Has("d5") {
		t.Fatal("d5 must not be admitted when eviction fails")
	}
}

func TestConnectionPoolLimitOneSwapAndParallelProtection(t *testing.T) {
	pool := NewConnectionPool(1)
	if _, err := pool.TryAcquire("d1", nil, nil); err != nil {
		t.Fatal(err)
	}
	// Primary focus swap allows evicting the previous focused device (priority 2).
	evicted, err := pool.TryAcquire("d2", func(id string) int {
		if id == "d1" {
			return 2
		}
		return 0
	}, nil)
	if err != nil || !slices.Equal(evicted, []string{"d1"}) {
		t.Fatalf("limit=1 focus swap: evicted=%v err=%v", evicted, err)
	}
	if !slices.Equal(pool.Active(), []string{"d2"}) {
		t.Fatalf("active=%v, want [d2]", pool.Active())
	}
	// Parallel pane hard-protects focused device d2 (-1), so admitting d1 must fail cleanly.
	_, err = pool.TryAcquire("d1", func(id string) int {
		if id == "d2" {
			return -1
		}
		return 0
	}, nil)
	if !errors.Is(err, ErrConnectionLimitReached) {
		t.Fatalf("parallel pane at limit=1: err=%v, want ErrConnectionLimitReached", err)
	}
}

func TestConnectionPoolSetLimitTrimAndFillOrder(t *testing.T) {
	pool := NewConnectionPool(5)
	for _, id := range []string{"d1", "d2", "d3", "d4", "d5"} {
		if _, err := pool.TryAcquire(id, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	// Lower limit to 2 while protecting d1 (focused) and d3 (parallel).
	evicted := pool.SetLimit(2, func(id string) int {
		if id == "d1" || id == "d3" {
			return -1
		}
		return 0
	}, nil)
	if !slices.Equal(evicted, []string{"d2", "d4", "d5"}) {
		t.Fatalf("evicted=%v, want [d2 d4 d5]", evicted)
	}
	if !slices.Equal(pool.Active(), []string{"d1", "d3"}) {
		t.Fatalf("active=%v, want [d1 d3]", pool.Active())
	}

	// Raise limit back to 4 and verify FillOrder picks recent devices first, ignoring unknown IDs.
	pool.SetLimit(4, nil, nil)
	saved := []string{"d1", "d2", "d3", "d4", "d5", "d6"}
	recent := []string{"deleted", "d5", "d3", "d4", "d2"}
	fill := pool.FillOrder(saved, recent)
	if !slices.Equal(fill, []string{"d5", "d4"}) {
		t.Fatalf("FillOrder=%v, want [d5 d4]", fill)
	}

	// SnapshotRecent puts active devices MRU-first, then recent, then remaining saved.
	snapshot := pool.SnapshotRecent(saved, recent)
	want := []string{"d3", "d1", "d5", "d4", "d2", "d6"}
	if !slices.Equal(snapshot, want) {
		t.Fatalf("SnapshotRecent=%v, want %v", snapshot, want)
	}
}
