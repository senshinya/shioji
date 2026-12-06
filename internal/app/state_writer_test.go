package app

import (
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestStateWriterDebounceCoalescesAndFlushWritesImmediately(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	w := NewStateWriter(path)
	defer w.Close()
	w.SetDebounce(80 * time.Millisecond)

	var invalidates atomic.Int32
	w.SetInvalidate(func() { invalidates.Add(1) })

	for i := 0; i < 10; i++ {
		w.Queue([]byte(`{"step":` + string(rune('0'+i)) + `}`))
	}
	// Duplicate queue with same payload must be a no-op.
	w.Queue([]byte(`{"step":9}`))

	// Synchronous FlushLatest must bypass debounce and write latest bytes immediately.
	if err := w.FlushLatest(); err != nil {
		t.Fatalf("FlushLatest failed: %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile failed: %v", err)
	}
	if string(got) != `{"step":9}` {
		t.Fatalf("flushed bytes = %q, want %q", string(got), `{"step":9}`)
	}

	// Subsequent debounced write must settle after quiet period.
	w.Queue([]byte(`{"step":10}`))
	w.Queue([]byte(`{"step":11}`))
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if b, err := os.ReadFile(path); err == nil && string(b) == `{"step":11}` {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	b, _ := os.ReadFile(path)
	t.Fatalf("debounced write did not settle, disk = %q", string(b))
}
