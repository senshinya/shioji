package tailnet

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestClientDoesNotRepeatNativeAuthorizationWithoutUserAction(t *testing.T) {
	dir := t.TempDir()
	if err := writeIntent(dir, nodeIntent{Mode: "connected", Hostname: "saved"}); err != nil {
		t.Fatal(err)
	}
	attempts := make(chan bool, 8)
	c := NewClient(dir, func(_ context.Context, explicit bool) error { attempts <- explicit; return ErrUserAction }, func(int) error { return nil })
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	updates := make(chan Snapshot, 16)
	go func() { defer close(done); c.Run(ctx, func(s Snapshot) { updates <- s }) }()
	defer func() { cancel(); <-done }()
	select {
	case explicit := <-attempts:
		if explicit {
			t.Fatal("restore opened an interactive prompt")
		}
	case <-time.After(time.Second):
		t.Fatal("restore not attempted")
	}
	// Allow another reconnect cycle. It may query the socket, but must not
	// invoke the native authorization/start boundary again on its own.
	<-updates
	select {
	case <-updates:
	case <-time.After(3 * time.Second):
		t.Fatal("client status updates stalled")
	}
	select {
	case <-attempts:
		t.Fatal("blocked Keychain access was automatically retried")
	default:
	}
	c.Do(Action{Kind: "resume", ID: "explicit-retry"})
	select {
	case explicit := <-attempts:
		if !explicit {
			t.Fatal("manual retry was treated as automatic restore")
		}
	case <-time.After(time.Second):
		t.Fatal("manual retry ignored")
	}
}

func TestUnavailableHostDoesNotRegisterForPauseLogoutOrSettings(t *testing.T) {
	for _, kind := range []string{"pause", "logout", "incoming-off"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			if err := writeIntent(dir, nodeIntent{Mode: "paused"}); err != nil {
				t.Fatal(err)
			}
			called := make(chan bool, 4)
			c := NewClient(dir, func(_ context.Context, explicit bool) error { called <- explicit; return ErrUserAction }, func(int) error { return nil })
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			c.Do(Action{Kind: kind, ID: "not-a-connection"})
			updated := make(chan Snapshot, 4)
			done := make(chan struct{})
			go func() { defer close(done); c.Run(ctx, func(s Snapshot) { updated <- s }) }()
			defer func() { cancel(); <-done }()
			select {
			case s := <-updated:
				if s.Error == "" || s.OperationID != "not-a-connection" {
					t.Fatal("unavailable-host operation was silently accepted", s)
				}
			case <-time.After(time.Second):
				t.Fatal("operation stalled")
			}
			select {
			case <-called:
				t.Fatal("non-connection action attempted service registration/authorization")
			default:
			}
		})
	}
}

func startMockTailnetService(t *testing.T, dir string, instance *string, mu *sync.Mutex) {
	t.Helper()
	sock := ServiceSocket(dir)
	if err := os.MkdirAll(filepath.Dir(sock), 0700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(filepath.Dir(sock)) })
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	var opID string
	var rev uint64 = 1
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				var req serviceRequest
				if json.NewDecoder(conn).Decode(&req) != nil {
					return
				}
				mu.Lock()
				inst := *instance
				if req.Kind == "action" {
					opID = req.Action.ID
					rev++
				}
				curOp, curRev := opID, rev
				mu.Unlock()
				if req.Kind == "snapshot" && req.After >= curRev {
					// Block until interrupted or closed.
					_, _ = conn.Read(make([]byte, 1))
					return
				}
				reply := serviceReply{
					Version:  serviceVersion,
					Client:   "c1",
					Instance: inst,
					Revision: curRev,
					Snapshot: Snapshot{
						State:       "Running",
						Address:     "100.64.0.9",
						OperationID: curOp,
					},
				}
				_ = json.NewEncoder(conn).Encode(reply)
			}()
		}
	}()
}

func TestClientProactivelyChecksRunningHostAndFlagsMigration(t *testing.T) {
	dir := t.TempDir()
	if err := writeIntent(dir, nodeIntent{Mode: "connected", Hostname: "mac"}); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	instance := "legacy-1"
	startMockTailnetService(t, dir, &instance, &mu)

	ensures := make(chan bool, 8)
	c := NewClient(dir, func(_ context.Context, explicit bool) error {
		ensures <- explicit
		if !explicit {
			return ErrHostMigrationRequired
		}
		mu.Lock()
		instance = "app-2"
		mu.Unlock()
		return nil
	}, func(int) error { return nil })

	ctx, cancel := context.WithCancel(context.Background())
	updates := make(chan Snapshot, 16)
	done := make(chan struct{})
	go func() { defer close(done); c.Run(ctx, func(s Snapshot) { updates <- s }) }()
	defer func() { cancel(); <-done }()

	select {
	case explicit := <-ensures:
		if explicit {
			t.Fatal("startup check should be non-interactive")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("startup did not proactively check running host")
	}

	var first Snapshot
	select {
	case first = <-updates:
	case <-time.After(2 * time.Second):
		t.Fatal("missing initial snapshot")
	}
	if first.State != "Running" || first.Error != "" || !first.HostMigrationRequired {
		t.Fatalf("expected live Running snapshot with HostMigrationRequired=true, got %+v", first)
	}

	// Ensure startup check is not repeated while still on the same instance.
	select {
	case got := <-ensures:
		t.Fatalf("unexpected repeated ensure call: explicit=%v", got)
	case <-time.After(150 * time.Millisecond):
	}

	// User clicks one-click migrate ("resume") -> explicit handoff clears flag.
	c.Do(Action{Kind: "resume", ID: "migrate-1"})
	select {
	case explicit := <-ensures:
		if !explicit {
			t.Fatal("migration click should run explicit ensure")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("explicit migration did not invoke ensure")
	}

	deadline := time.After(2 * time.Second)
	for {
		select {
		case s := <-updates:
			if s.OperationID == "migrate-1" {
				if s.State != "Running" || s.HostMigrationRequired || s.Error != "" {
					t.Fatalf("expected clean migrated snapshot, got %+v", s)
				}
				return
			}
		case <-deadline:
			t.Fatal("timed out waiting for migrated snapshot")
		}
	}
}

func TestClientProactivelyReconnectsAfterSilentStartupUpgrade(t *testing.T) {
	dir := t.TempDir()
	if err := writeIntent(dir, nodeIntent{Mode: "connected", Hostname: "mac"}); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	instance := "app-v1"
	startMockTailnetService(t, dir, &instance, &mu)

	c := NewClient(dir, func(_ context.Context, explicit bool) error {
		if explicit {
			t.Error("silent startup upgrade should not be explicit")
		}
		mu.Lock()
		instance = "app-v2"
		mu.Unlock()
		return nil
	}, func(int) error { return nil })

	ctx, cancel := context.WithCancel(context.Background())
	updates := make(chan Snapshot, 8)
	done := make(chan struct{})
	go func() { defer close(done); c.Run(ctx, func(s Snapshot) { updates <- s }) }()
	defer func() { cancel(); <-done }()

	select {
	case s := <-updates:
		if s.State != "Running" || s.HostMigrationRequired || s.Error != "" {
			t.Fatalf("expected seamless upgraded snapshot, got %+v", s)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for upgraded snapshot")
	}
	c.mu.Lock()
	gotInst := c.session.Instance
	c.mu.Unlock()
	if gotInst != "app-v2" {
		t.Fatalf("client session did not refresh to upgraded host instance: got %q", gotInst)
	}
}
