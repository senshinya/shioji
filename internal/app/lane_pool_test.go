package app

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"shioji/internal/attachments"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

func TestLanePeerPoolReuseAndKeyInvalidation(t *testing.T) {
	var pool lanePeerPool
	defer pool.closeAll()

	keyA := lanePoolKey{device: "dev-1", generation: "gen-1", epoch: "ep-1", route: "lan"}
	keyB := lanePoolKey{device: "dev-1", generation: "gen-1", epoch: "ep-2", route: "lan"}

	var cancelled1, cancelled2, cancelled3 atomic.Bool
	now := time.Now()
	_, gen := pool.take(keyA, now)
	p1 := &lanePooledPeer{key: keyA, cancel: func() { cancelled1.Store(true) }}
	p2 := &lanePooledPeer{key: keyA, cancel: func() { cancelled2.Store(true) }}
	pool.put(p1, gen, now)
	pool.put(p2, gen, now.Add(time.Millisecond))

	// LIFO: most recently put peer is returned first.
	got, gotGen := pool.take(keyA, now.Add(2*time.Millisecond))
	if got != p2 {
		t.Fatalf("expected p2 (LIFO), got %v", got)
	}
	// Switching epoch invalidates remaining p1.
	if gotB, _ := pool.take(keyB, now.Add(3*time.Millisecond)); gotB != nil {
		t.Fatalf("expected nil for mismatched key, got %v", gotB)
	}
	if !cancelled1.Load() {
		t.Fatalf("expected stale peer p1 to be closed on key mismatch")
	}
	if cancelled2.Load() {
		t.Fatalf("expected checked-out peer p2 to remain open")
	}
	// closeAll increments generation so putting p2 back with old gen closes it immediately.
	pool.closeAll()
	pool.put(p2, gotGen, now.Add(4*time.Millisecond))
	if !cancelled2.Load() {
		t.Fatalf("expected peer returned after closeAll to be closed")
	}
	// shutdown rejects all subsequent puts.
	pool.shutdown()
	p3 := &lanePooledPeer{key: keyA, cancel: func() { cancelled3.Store(true) }}
	pool.put(p3, pool.gen, now.Add(5*time.Millisecond))
	if !cancelled3.Load() {
		t.Fatalf("expected peer returned after shutdown to be closed")
	}
}

func TestModelCoalescedEventPagePreservesSequenceAndRejectsGapWithoutFlag(t *testing.T) {
	m := NewModel()
	m.ApplySnapshot(domain.Snapshot{
		DeviceID:   "dev-1",
		Generation: "gen-1",
		Sequence:   10,
		Sessions: []domain.Session{{
			ID:          "sess-1",
			WorkspaceID: "ws-1",
			Status:      domain.ExecutionRunning,
		}},
	})

	// Sequence 13 after 10 must fail when coalesced == false.
	ev := domain.Event{
		Sequence:  13,
		Type:      "session",
		SessionID: "sess-1",
		Session:   &domain.Session{ID: "sess-1", WorkspaceID: "ws-1", Title: "Coalesced", Status: domain.ExecutionIdle},
	}
	if err := m.applyEvent(ev, true); err == nil {
		t.Fatalf("expected sequence gap error for non-coalesced event")
	}

	// Same event succeeds when coalesced == true and advances m.Sequence to 13.
	if err := m.applyEventMode(ev, true, true); err != nil {
		t.Fatalf("expected coalesced event to apply cleanly, got %v", err)
	}
	if m.Sequence != 13 {
		t.Fatalf("expected sequence 13, got %d", m.Sequence)
	}
}

func TestStartLaneReusesPooledConnection(t *testing.T) {
	var gitStatusConns atomic.Int32
	var gitStatusCalls atomic.Int32
	c := NewController(t.TempDir())
	c.ExpectedDeviceID = "dev-pool"
	c.Dial = func(ctx context.Context) (net.Conn, error) {
		clientConn, serverConn := net.Pipe()
		go func() {
			defer serverConn.Close()
			codec, _, err := protocol.WelcomeWorkerWithOptions(serverConn, "dev-pool", "gen-pool", domain.WorkerBuild{}, protocol.WelcomeOptions{
				EventStreamVersion: protocol.EventStreamVersion,
			})
			if err != nil {
				return
			}
			var sawGitStatus bool
			for {
				var frame protocol.Frame
				if err := codec.Read(&frame); err != nil {
					return
				}
				switch frame.Method {
				case "snapshot":
					result(codec, frame, domain.Snapshot{
						DeviceID:   "dev-pool",
						Generation: "gen-pool",
						Sequence:   1,
						Workspaces: []domain.Workspace{{ID: "ws-1", DeviceID: "dev-pool", Name: "Repo"}},
					})
				case "readiness":
					result(codec, frame, domain.Readiness{State: "ready"})
				case "events.stream":
					result(codec, frame, map[string]any{})
					<-ctx.Done()
					return
				case "git.status":
					if !sawGitStatus {
						sawGitStatus = true
						gitStatusConns.Add(1)
					}
					gitStatusCalls.Add(1)
					result(codec, frame, map[string]string{"branch": "main"})
				default:
					result(codec, frame, map[string]any{})
				}
			}
		}()
		return clientConn, nil
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		c.Run(ctx)
	}()
	defer func() {
		cancel()
		<-done
	}()

	m := NewModel()
	deadline := time.Now().Add(5 * time.Second)
	for !(m.Connected && m.ConnectionEpoch != "") {
		if time.Now().After(deadline) {
			t.Fatalf("controller did not connect in time")
		}
		select {
		case u := <-c.Updates:
			u(m)
		case <-time.After(20 * time.Millisecond):
		}
	}

	for i := 0; i < 4; i++ {
		replyCh := make(chan error, 1)
		c.Do(Job{
			ConnectionEpoch: m.ConnectionEpoch,
			Method:          "git.status",
			Input:           protocol.GitQuery{WorkspaceID: "ws-1"},
			Apply: func(_ *Model, _ json.RawMessage, err error) {
				replyCh <- err
			},
		})
		for {
			select {
			case u := <-c.Updates:
				u(m)
			case err := <-replyCh:
				if err != nil {
					t.Fatalf("lane RPC %d failed: %v", i, err)
				}
				goto nextRPC
			case <-time.After(3 * time.Second):
				t.Fatalf("lane RPC %d timed out", i)
			}
		}
	nextRPC:
	}

	if got := gitStatusCalls.Load(); got != 4 {
		t.Fatalf("expected 4 git.status RPCs, got %d", got)
	}
	// All 4 sequential lane RPCs should reuse a single pooled lane connection
	// instead of dialing 4 separate connections.
	if got := gitStatusConns.Load(); got != 1 {
		t.Fatalf("expected 1 pooled lane connection for 4 sequential RPCs, got %d distinct connections", got)
	}
}

func TestDialPooledLanePeerMapsHandshakeExpiryToDeadlineExceeded(t *testing.T) {
	parentCtx := context.Background()
	dialCtx, cancel := context.WithTimeout(parentCtx, 40*time.Millisecond)
	defer cancel()

	key := lanePoolKey{device: "dev-1", generation: "gen-1", epoch: "ep-1"}
	_, err := dialPooledLanePeer(
		parentCtx,
		dialCtx,
		func(ctx context.Context) (net.Conn, error) {
			<-ctx.Done()
			return nil, errors.New("dial unix worker.sock: operation was canceled")
		},
		"dev-1",
		"gen-1",
		key,
		time.Second,
	)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected DeadlineExceeded when dialCtx expires, got %v", err)
	}
}

func TestStartLaneDoesNotRetryOrMisreportTimeoutOnReusedReadOnlyPeer(t *testing.T) {
	var laneDials atomic.Int32
	c := NewController(t.TempDir())
	c.ExpectedDeviceID = "dev-timeout"
	c.Dial = func(ctx context.Context) (net.Conn, error) {
		clientConn, serverConn := net.Pipe()
		go func() {
			defer serverConn.Close()
			codec, _, err := protocol.WelcomeWorkerWithOptions(serverConn, "dev-timeout", "gen-timeout", domain.WorkerBuild{}, protocol.WelcomeOptions{
				EventStreamVersion: protocol.EventStreamVersion,
			})
			if err != nil {
				return
			}
			var sawStatus bool
			for {
				var frame protocol.Frame
				if err := codec.Read(&frame); err != nil {
					return
				}
				switch frame.Method {
				case "snapshot":
					result(codec, frame, domain.Snapshot{
						DeviceID:   "dev-timeout",
						Generation: "gen-timeout",
						Sequence:   1,
					})
				case "readiness":
					result(codec, frame, domain.Readiness{State: "ready"})
				case "events.stream":
					result(codec, frame, map[string]any{})
					<-ctx.Done()
					return
				case "artideck.status":
					if !sawStatus {
						sawStatus = true
						laneDials.Add(1)
						// First call succeeds quickly so the lane peer enters the pool.
						result(codec, frame, protocol.ArtideckStatus{Installed: true})
					} else {
						// Second call on the reused pooled peer stalls past the caller's deadline.
						<-ctx.Done()
						return
					}
				default:
					result(codec, frame, map[string]any{})
				}
			}
		}()
		return clientConn, nil
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		c.Run(ctx)
	}()
	defer func() {
		cancel()
		<-done
	}()

	m := NewModel()
	deadline := time.Now().Add(5 * time.Second)
	for !(m.Connected && m.ConnectionEpoch != "") {
		if time.Now().After(deadline) {
			t.Fatalf("controller did not connect in time")
		}
		select {
		case u := <-c.Updates:
			u(m)
		case <-time.After(20 * time.Millisecond):
		}
	}

	// Prime the lane pool with one fast read-only artideck.status call.
	firstDone := make(chan error, 1)
	c.Do(Job{
		ConnectionEpoch: m.ConnectionEpoch,
		Method:          "artideck.status",
		Apply:           func(_ *Model, _ json.RawMessage, err error) { firstDone <- err },
	})
	for {
		select {
		case u := <-c.Updates:
			u(m)
		case err := <-firstDone:
			if err != nil {
				t.Fatalf("priming artideck.status failed: %v", err)
			}
			goto secondCall
		case <-time.After(3 * time.Second):
			t.Fatal("priming artideck.status timed out")
		}
	}

secondCall:
	shortCtx, shortCancel := context.WithTimeout(ctx, 80*time.Millisecond)
	defer shortCancel()
	secondDone := make(chan error, 1)
	c.Do(Job{
		Context:         shortCtx,
		ConnectionEpoch: m.ConnectionEpoch,
		Method:          "artideck.status",
		Apply:           func(_ *Model, _ json.RawMessage, err error) { secondDone <- err },
	})
	var gotErr error
	for {
		select {
		case u := <-c.Updates:
			u(m)
		case gotErr = <-secondDone:
			goto doneSecond
		case <-time.After(3 * time.Second):
			t.Fatal("second artideck.status did not finish")
		}
	}

doneSecond:
	if gotErr == nil {
		t.Fatal("expected timeout error on stalled reused peer")
	}
	var remote *protocol.RemoteError
	if errors.As(gotErr, &remote) && remote.Code == "notSent" {
		t.Fatalf("timed-out reused read-only RPC must not be misreported as notSent: %v", gotErr)
	}
	if got := laneDials.Load(); got != 1 {
		t.Fatalf("expected timed-out reused read-only RPC not to redial, got %d dials", got)
	}
}

func TestStateWriterRetriesAfterFailureAndFlushesOnClose(t *testing.T) {
	dir := t.TempDir()
	// Point path inside a regular file so WriteState fails initially.
	blocker := filepath.Join(dir, "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(blocker, "state.json")
	w := NewStateWriter(target)
	w.SetDebounce(20 * time.Millisecond)

	payload := []byte(`{"ok":true}`)
	if err := w.Flush(payload); err == nil {
		t.Fatal("expected initial Flush to fail while parent is a file")
	}
	// Replace blocker with a real directory and queue the IDENTICAL payload again.
	if err := os.Remove(blocker); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(blocker, 0700); err != nil {
		t.Fatal(err)
	}
	w.Queue(payload)
	w.Close()
	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("expected identical payload retry + Close flush to persist: %v", err)
	}
	if string(got) != string(payload) {
		t.Fatalf("got %q, want %q", string(got), string(payload))
	}
}

func TestAttachmentCacheSingleflightReelectsLeaderOnCancel(t *testing.T) {
	cacheDir := t.TempDir()
	origDir := t.TempDir()
	cache := NewAttachmentCache(cacheDir)
	originals := attachments.New(origDir)
	payload := []byte("singleflight-payload-bytes")
	att, err := attachments.Describe("photo.png", payload)
	if err != nil {
		t.Fatal(err)
	}

	var attempts atomic.Int32
	leaderStarted := make(chan struct{})
	target := AttachmentTarget{
		DeviceID:    "dev-1",
		WorkspaceID: "ws-1",
		dial: func(ctx context.Context) (net.Conn, error) {
			n := attempts.Add(1)
			if n == 1 {
				close(leaderStarted)
				<-ctx.Done()
				return nil, ctx.Err()
			}
			clientConn, serverConn := net.Pipe()
			go func() {
				defer serverConn.Close()
				codec, _, err := protocol.WelcomeWorker(serverConn, "dev-1", "gen-1", domain.WorkerBuild{})
				if err != nil {
					return
				}
				var frame protocol.Frame
				if err := codec.Read(&frame); err != nil {
					return
				}
				result(codec, frame, attachments.Receipt{
					Attachment: att,
					Offset:     att.Size,
					Complete:   true,
					Data:       payload,
				})
			}()
			return clientConn, nil
		},
	}

	leaderCtx, cancelLeader := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		_ = cache.Read(leaderCtx, target, originals, att, func(string) error { return nil })
	}()
	<-leaderStarted

	// Launch two followers concurrently; once leader is cancelled, they must
	// re-enter singleflight and elect ONE new leader (attempts == 2, not 3).
	followerErrs := make(chan error, 2)
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			followerErrs <- cache.Read(context.Background(), target, originals, att, func(path string) error {
				got, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				if string(got) != string(payload) {
					t.Errorf("got %q, want %q", string(got), string(payload))
				}
				return nil
			})
		}()
	}
	time.Sleep(30 * time.Millisecond)
	cancelLeader()
	wg.Wait()
	close(followerErrs)
	for err := range followerErrs {
		if err != nil {
			t.Fatalf("follower failed: %v", err)
		}
	}
	if got := attempts.Load(); got != 2 {
		t.Fatalf("expected 2 total download attempts (1 cancelled leader + 1 re-elected leader), got %d", got)
	}
}
