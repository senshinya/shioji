package app

import (
	"bytes"
	"encoding/json"
	"sync"
	"time"
)

type stateWrite struct {
	version uint64
	data    []byte
	layout  map[string]bool
}

// StateWriter coalesces local saves independently of IPC. Version ordering also
// prevents an older asynchronous save from overwriting the final close flush.
type StateWriter struct {
	path       string
	mu         sync.Mutex
	ioMu       sync.Mutex
	debounce   time.Duration
	latest     stateWrite
	written    uint64
	lastData   []byte
	lastErr    error
	invalidate func()
	wake       chan struct{}
	stop       chan struct{}
	done       chan struct{}
	once       sync.Once
}

func NewStateWriter(path string) *StateWriter {
	w := &StateWriter{path: path, wake: make(chan struct{}, 1), stop: make(chan struct{}), done: make(chan struct{})}
	go w.run()
	return w
}

// SetDebounce coalesces rapid Queue calls into a single disk write + fsync
// after the specified quiet window. Flush, FlushLatest, and Close always write
// immediately without waiting for the debounce timer.
func (w *StateWriter) SetDebounce(d time.Duration) {
	if d < 0 {
		d = 0
	}
	w.mu.Lock()
	w.debounce = d
	w.mu.Unlock()
}

func (w *StateWriter) Debounce() time.Duration {
	w.mu.Lock()
	d := w.debounce
	w.mu.Unlock()
	return d
}

func (w *StateWriter) SetInvalidate(fn func()) { w.mu.Lock(); w.invalidate = fn; w.mu.Unlock() }
func (w *StateWriter) Queue(data []byte) {
	w.QueueEncoded(bytes.Clone(data))
}

// QueueEncoded takes immutable bytes returned by Model.EncodeState.
func (w *StateWriter) QueueEncoded(data []byte) { w.queue(stateWrite{data: data}) }
func (w *StateWriter) queue(next stateWrite) {
	w.mu.Lock()
	if next.layout == nil && w.latest.version > 0 && w.lastErr == nil && bytes.Equal(next.data, w.latest.data) {
		w.mu.Unlock()
		return
	}
	next.version = w.latest.version + 1
	w.latest = next
	w.mu.Unlock()
	select {
	case w.wake <- struct{}{}:
	default:
	}
}
func (w *StateWriter) run() {
	defer close(w.done)
	for {
		select {
		case <-w.stop:
			return
		case <-w.wake:
			if d := w.Debounce(); d > 0 {
				maxWait := max(d, 2*time.Second)
				timer := time.NewTimer(d)
				maxTimer := time.NewTimer(maxWait)
				for {
					select {
					case <-w.stop:
						timer.Stop()
						maxTimer.Stop()
						return
					case <-w.wake:
						if !timer.Stop() {
							select {
							case <-timer.C:
							default:
							}
						}
						timer.Reset(d)
					case <-timer.C:
						maxTimer.Stop()
						goto flush
					case <-maxTimer.C:
						timer.Stop()
						goto flush
					}
				}
			}
		flush:
			w.FlushLatest()
		}
	}
}
func (w *StateWriter) Flush(data []byte) error { w.Queue(data); return w.FlushLatest() }
func (w *StateWriter) FlushLatest() error {
	w.ioMu.Lock()
	defer w.ioMu.Unlock()
	w.mu.Lock()
	request := w.latest
	if request.version <= w.written {
		w.mu.Unlock()
		return nil
	}
	w.mu.Unlock()
	var err error
	if request.layout != nil {
		request.data, err = json.Marshal(request.layout)
	}
	if err == nil {
		err = WriteState(w.path, request.data)
	}
	w.mu.Lock()
	if err == nil {
		w.written = request.version
		w.lastData = request.data
	}
	w.lastErr = err
	invalidate := w.invalidate
	w.mu.Unlock()
	if invalidate != nil {
		invalidate()
	}
	return err
}
func (w *StateWriter) Result() ([]byte, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.lastData, w.lastErr
}
func (w *StateWriter) Close() { w.once.Do(func() { close(w.stop); <-w.done; _ = w.FlushLatest() }) }
