package app

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"shioji/internal/domain"
	"shioji/internal/protocol"
)

func enabledNotificationsPreferences() ClientPreferences {
	p := (ClientPreferences{}).Normalized()
	p.Notifications.Enabled = true
	return p
}

func completionEvent(seq int64, sessionID, completionID string, rev int64, completedAt time.Time) domain.Event {
	return domain.Event{
		Sequence:  seq,
		Type:      "session",
		SessionID: sessionID,
		Session: &domain.Session{
			ID:          sessionID,
			WorkspaceID: "ws-1",
			Title:       "Alpha",
			Status:      domain.ExecutionIdle,
			Revision:    rev,
			Completion: &domain.ReplyCompletion{
				ID:          completionID,
				TurnID:      "turn-" + completionID,
				Unread:      true,
				CompletedAt: completedAt,
			},
		},
	}
}

func baseBackgroundSnapshot(seq int64, rev int64, status domain.ExecutionState, completion *domain.ReplyCompletion) domain.Snapshot {
	return domain.Snapshot{
		DeviceID:   "audit-device",
		Generation: "audit-journal",
		Sequence:   seq,
		ObservedAt: time.Now().UTC(),
		Workspaces: []domain.Workspace{{ID: "ws-1", DeviceID: "audit-device", Name: "Repo", Revision: 1}},
		Sessions: []domain.Session{{
			ID:          "sess-1",
			WorkspaceID: "ws-1",
			Title:       "Alpha",
			Status:      status,
			Revision:    rev,
			Completion:  completion,
		}},
	}
}

func TestSameJournalReconnectFallsBackToSnapshotWhenBacklogExceedsPage(t *testing.T) {
	var unavailable, cut atomic.Bool
	var snapshots atomic.Int32
	watchAfter := make(chan int64, 8)
	linkDown := make(chan struct{})
	cutNow := make(chan struct{})
	now := time.Now().UTC().Add(time.Second)

	_, c, m, wait := auditController(t, func(codec *protocol.Codec, f protocol.Frame) bool {
		switch f.Method {
		case "snapshot":
			if snapshots.Add(1) == 1 {
				result(codec, f, baseBackgroundSnapshot(1, 1, domain.ExecutionRunning, nil))
			} else {
				result(codec, f, baseBackgroundSnapshot(250, 10, domain.ExecutionIdle, &domain.ReplyCompletion{
					ID: "comp-final", TurnID: "turn-final", Unread: true, CompletedAt: now,
				}))
			}
		case "readiness":
			result(codec, f, domain.Readiness{State: "ready"})
		case "events.watch":
			var q protocol.EventsQuery
			if json.Unmarshal(f.Body, &q) != nil {
				return false
			}
			watchAfter <- q.After
			if cut.CompareAndSwap(false, true) {
				select {
				case <-cutNow:
				case <-time.After(5 * time.Second):
					return false
				}
				unavailable.Store(true)
				close(linkDown)
			} else {
				time.Sleep(2 * time.Second)
			}
			return false
		case "probe-outage":
			return false
		case "events":
			// First page only reaches sequence 3 while the worker journal is at 250.
			result(codec, f, protocol.EventPage{
				Generation: "audit-journal",
				Sequence:   250,
				Events: []domain.Event{
					completionEvent(2, "sess-1", "comp-old-1", 2, now),
					completionEvent(3, "sess-1", "comp-old-2", 3, now),
				},
			})
		}
		return true
	}, unavailable.Load)
	m.Preferences = enabledNotificationsPreferences()

	select {
	case seq := <-watchAfter:
		if seq != 1 {
			t.Fatalf("expected initial watch after 1, got %d", seq)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("missing initial watch")
	}

	close(cutNow)
	<-linkDown
	c.Do(Job{Method: "probe-outage"})
	wait(func() bool { return !m.Connected })
	unavailable.Store(false)
	wait(func() bool { return m.Connected && m.ConnectionEpoch != "" && m.Sequence == 250 })

	select {
	case got := <-watchAfter:
		if got != 250 {
			t.Fatalf("expected watch after snapshot sequence 250, got %d", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("missing watch after snapshot fallback")
	}
	if snapshots.Load() != 2 {
		t.Fatalf("expected snapshot fallback on deep backlog, got %d snapshot reads", snapshots.Load())
	}
	if len(m.Notifications) != 0 {
		t.Fatalf("expected zero historical notifications after snapshot fallback, got %+v", m.Notifications)
	}
	if len(m.Snapshot.Sessions) != 1 || m.Snapshot.Sessions[0].Revision != 10 {
		t.Fatalf("expected latest session revision 10, got %+v", m.Snapshot.Sessions)
	}
}

func TestEventWatchRefreshesLaggingModelWithoutDisconnect(t *testing.T) {
	for _, coalesced := range []bool{false, true} {
		name := "continuous"
		if coalesced {
			name = "coalesced"
		}
		t.Run(name, func(t *testing.T) {
			var snapshots atomic.Int32
			_, _, m, wait := auditController(t, func(codec *protocol.Codec, f protocol.Frame) bool {
				switch f.Method {
				case "snapshot":
					if snapshots.Add(1) == 1 {
						result(codec, f, baseBackgroundSnapshot(10, 1, domain.ExecutionRunning, nil))
					} else {
						result(codec, f, baseBackgroundSnapshot(12, 3, domain.ExecutionIdle, nil))
					}
				case "readiness":
					result(codec, f, domain.Readiness{State: "ready"})
				case "events.watch":
					var q protocol.EventsQuery
					if json.Unmarshal(f.Body, &q) != nil {
						return false
					}
					if q.After == 10 || q.After == 12 {
						seq := q.After + 1
						result(codec, f, protocol.EventPage{Generation: "audit-journal", FromSequence: q.After,
							Coalesced: coalesced, Sequence: seq, Events: []domain.Event{{Sequence: seq, Type: "archive.redacted"}}})
					}
				}
				return true
			}, nil)
			epoch := m.ConnectionEpoch
			// The watch has the right cursor, but the UI lost the last commit.
			m.Sequence, m.Snapshot.Sequence = 9, 9
			wait(func() bool {
				if !m.Connected || m.ConnectionEpoch != epoch {
					t.Fatalf("lost healthy command channel: %s", m.ConnectionError)
				}
				if m.Sequence == 11 {
					t.Fatal("applied an event over a missing page")
				}
				return m.Sequence == 13
			})
			if snapshots.Load() != 2 || m.Snapshot.Sessions[0].Revision != 3 {
				t.Fatalf("expected one snapshot refresh, got %d total snapshots", snapshots.Load())
			}
		})
	}
}

func TestEventWatchBacklogSwitchesToSnapshotWithoutNotifications(t *testing.T) {
	var snapshots atomic.Int32
	var watchCalls atomic.Int32
	watchAfter := make(chan int64, 8)
	now := time.Now().UTC().Add(time.Second)

	_, _, m, wait := auditController(t, func(codec *protocol.Codec, f protocol.Frame) bool {
		switch f.Method {
		case "snapshot":
			if snapshots.Add(1) == 1 {
				result(codec, f, baseBackgroundSnapshot(1, 1, domain.ExecutionRunning, nil))
			} else {
				result(codec, f, baseBackgroundSnapshot(400, 12, domain.ExecutionIdle, &domain.ReplyCompletion{
					ID: "comp-400", TurnID: "turn-400", Unread: true, CompletedAt: now,
				}))
			}
		case "readiness":
			result(codec, f, domain.Readiness{State: "ready"})
		case "events.watch":
			var q protocol.EventsQuery
			if json.Unmarshal(f.Body, &q) != nil {
				return false
			}
			watchAfter <- q.After
			switch watchCalls.Add(1) {
			case 1:
				// Return a deeply lagged page (398 events still queued beyond this page).
				result(codec, f, protocol.EventPage{
					Generation: "audit-journal",
					Sequence:   400,
					Events:     []domain.Event{completionEvent(2, "sess-1", "comp-stale", 2, now)},
				})
				time.Sleep(2 * time.Second)
				return false
			default:
				time.Sleep(2 * time.Second)
				return false
			}
		}
		return true
	}, nil)
	m.Preferences = enabledNotificationsPreferences()

	wait(func() bool { return m.Connected && m.Sequence == 400 })
	if snapshots.Load() != 2 {
		t.Fatalf("expected snapshot refresh on lagged watch page, got %d snapshots", snapshots.Load())
	}
	if len(m.Notifications) != 0 {
		t.Fatalf("expected zero notifications when switching lagged watch to snapshot, got %+v", m.Notifications)
	}
	if len(m.Snapshot.Sessions) != 1 || m.Snapshot.Sessions[0].Revision != 12 {
		t.Fatalf("expected session revision 12 from snapshot, got %+v", m.Snapshot.Sessions)
	}
}

func TestEventWatchReconnectAfterDelaySuppressesHistoricalNotifications(t *testing.T) {
	prevThreshold := eventReconnectReplayThreshold
	eventReconnectReplayThreshold = 200 * time.Millisecond
	t.Cleanup(func() { eventReconnectReplayThreshold = prevThreshold })

	var watchCalls atomic.Int32
	now := time.Now().UTC().Add(time.Second)

	_, _, m, wait := auditController(t, func(codec *protocol.Codec, f protocol.Frame) bool {
		switch f.Method {
		case "snapshot":
			result(codec, f, baseBackgroundSnapshot(1, 1, domain.ExecutionRunning, nil))
		case "readiness":
			result(codec, f, domain.Readiness{State: "ready"})
		case "events.watch":
			var q protocol.EventsQuery
			if json.Unmarshal(f.Body, &q) != nil {
				return false
			}
			switch watchCalls.Add(1) {
			case 1:
				// Simulate the watch stream dropping while backgrounded.
				return false
			case 2:
				// First reconnect attempt (after 1s retry backoff, > 200ms threshold)
				// delivers catch-up completion events in a single page.
				result(codec, f, protocol.EventPage{
					Generation: "audit-journal",
					Sequence:   2,
					Events:     []domain.Event{completionEvent(2, "sess-1", "comp-missed", 2, now)},
				})
				return true
			case 3:
				// Subsequent live event after catch-up must still notify.
				result(codec, f, protocol.EventPage{
					Generation: "audit-journal",
					Sequence:   3,
					Events:     []domain.Event{completionEvent(3, "sess-1", "comp-live", 3, now.Add(time.Second))},
				})
				time.Sleep(2 * time.Second)
				return false
			default:
				time.Sleep(2 * time.Second)
				return false
			}
		}
		return true
	}, nil)
	m.Preferences = enabledNotificationsPreferences()

	wait(func() bool { return m.Sequence == 3 })
	if len(m.Notifications) != 1 {
		t.Fatalf("expected only the post-reconnect live notification, got %+v", m.Notifications)
	}
	if m.Notifications[0].ID != "local:audit-journal:sess-1:completion:comp-live" {
		t.Fatalf("expected live notification comp-live, got %+v", m.Notifications)
	}
}

func TestResumeFromBackgroundForcesSnapshotWithoutReplayingNotifications(t *testing.T) {
	var snapshots atomic.Int32
	var eventsRPC atomic.Int32
	var watchCalls atomic.Int32
	initialWatch := make(chan struct{})
	now := time.Now().UTC().Add(time.Second)

	_, c, m, wait := auditController(t, func(codec *protocol.Codec, f protocol.Frame) bool {
		switch f.Method {
		case "snapshot":
			if snapshots.Add(1) == 1 {
				result(codec, f, baseBackgroundSnapshot(1, 1, domain.ExecutionRunning, nil))
			} else {
				result(codec, f, baseBackgroundSnapshot(120, 8, domain.ExecutionIdle, &domain.ReplyCompletion{
					ID: "comp-bg", TurnID: "turn-bg", Unread: true, CompletedAt: now,
				}))
			}
		case "readiness":
			result(codec, f, domain.Readiness{State: "ready"})
		case "events":
			eventsRPC.Add(1)
			result(codec, f, protocol.EventPage{
				Generation: "audit-journal",
				Sequence:   120,
				Events:     []domain.Event{completionEvent(2, "sess-1", "comp-should-not-use", 2, now)},
			})
		case "events.watch":
			var q protocol.EventsQuery
			if json.Unmarshal(f.Body, &q) != nil {
				return false
			}
			call := watchCalls.Add(1)
			if call == 1 {
				close(initialWatch)
				time.Sleep(5 * time.Second)
				return false
			}
			if q.After == 120 {
				// Deliver one new live completion after the snapshot resync.
				result(codec, f, protocol.EventPage{
					Generation: "audit-journal",
					Sequence:   121,
					Events:     []domain.Event{completionEvent(121, "sess-1", "comp-after-resume", 9, now.Add(time.Second))},
				})
			}
			time.Sleep(2 * time.Second)
			return false
		}
		return true
	}, nil)
	m.Preferences = enabledNotificationsPreferences()

	select {
	case <-initialWatch:
	case <-time.After(2 * time.Second):
		t.Fatal("missing initial watch")
	}

	c.ResumeFromBackground()
	wait(func() bool { return m.Connected && m.Sequence == 121 })

	if snapshots.Load() != 2 {
		t.Fatalf("expected second snapshot after ResumeFromBackground, got %d", snapshots.Load())
	}
	if eventsRPC.Load() != 0 {
		t.Fatalf("expected ResumeFromBackground to bypass events cursor resume, got %d events calls", eventsRPC.Load())
	}
	if len(m.Notifications) != 1 || m.Notifications[0].ID != "local:audit-journal:sess-1:completion:comp-after-resume" {
		t.Fatalf("expected only post-resume live notification, got %+v", m.Notifications)
	}
}

func TestPreparePathRejectsDeepEventBacklog(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := NewAuthenticatedDeviceController(t.TempDir(), "audit-device", "r1", []AuthenticatedDevicePath{{
		ID: "r1",
		Dial: func(context.Context) (net.Conn, error) {
			client, worker := net.Pipe()
			go func() {
				defer worker.Close()
				codec, _, err := protocol.WelcomeWorker(worker, "audit-device", "audit-journal", domain.WorkerBuild{})
				if err != nil {
					return
				}
				var f protocol.Frame
				if codec.Read(&f) != nil {
					return
				}
				if f.Method == "events" {
					result(codec, f, protocol.EventPage{
						Generation: "audit-journal",
						Sequence:   500,
						Events: []domain.Event{
							{Sequence: 2, Type: "workspace", Workspace: &domain.Workspace{ID: "ws-1", Revision: 2}},
						},
					})
				}
			}()
			return client, nil
		},
	}})

	next, _, _, _, err := c.preparePath(ctx, "r1", "audit-journal", 1, protocol.ReadinessQuery{})
	if next != nil {
		next.Close()
	}
	if err == nil {
		t.Fatal("expected preparePath to reject multi-page event backlog")
	}
}

func TestResumeAndWakeFromUnavailablePublishReconnecting(t *testing.T) {
	for _, tc := range []struct {
		name    string
		trigger func(*Controller)
	}{
		{name: "resume", trigger: func(c *Controller) { c.ResumeFromBackground() }},
		{name: "wake", trigger: func(c *Controller) { c.WakeConnect() }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			c := NewController(t.TempDir())
			dialBlocked := make(chan struct{}, 1)
			var attempt atomic.Int32
			c.Dial = func(dialCtx context.Context) (net.Conn, error) {
				if attempt.Add(1) == 1 {
					return nil, errors.New("network unreachable")
				}
				select {
				case dialBlocked <- struct{}{}:
				default:
				}
				<-dialCtx.Done()
				return nil, dialCtx.Err()
			}
			go c.Run(ctx)
			m := NewModel()
			drainUntil := func(cond func() bool, msg string) {
				t.Helper()
				deadline := time.After(3 * time.Second)
				for !cond() {
					select {
					case u := <-c.Updates:
						u(m)
					case <-deadline:
						t.Fatalf("%s (phase=%v connected=%v)", msg, m.ConnectionPhase, m.Connected)
					}
				}
			}
			drainUntil(func() bool { return m.ConnectionPhase == ConnectionUnavailable }, "expected initial ConnectionUnavailable")
			tc.trigger(c)
			drainUntil(func() bool { return m.ConnectionPhase == ConnectionReconnecting }, "expected ConnectionReconnecting after "+tc.name)
			select {
			case <-dialBlocked:
			case <-time.After(3 * time.Second):
				t.Fatalf("expected %s to start a fresh dial attempt", tc.name)
			}
		})
	}
}

func TestDeviceHandoffSuppressesHistoricalNotifications(t *testing.T) {
	prevThreshold := eventReconnectReplayThreshold
	eventReconnectReplayThreshold = 200 * time.Millisecond
	t.Cleanup(func() { eventReconnectReplayThreshold = prevThreshold })
	retried := make(chan struct{})
	ctx, cancel := context.WithCancel(t.Context())
	completed := time.Now().UTC().Add(time.Second)
	var watches atomic.Int32
	serve := func(life context.Context, id string, conn net.Conn) {
		defer conn.Close()
		stop := context.AfterFunc(life, func() { conn.Close() })
		defer stop()
		codec, _, err := protocol.WelcomeWorker(conn, "audit-device", "audit-journal", domain.WorkerBuild{})
		if err != nil {
			return
		}
		for {
			var f protocol.Frame
			if codec.Read(&f) != nil {
				return
			}
			switch f.Method {
			case "device.ping":
				result(codec, f, map[string]string{"deviceId": "audit-device"})
			case "snapshot":
				result(codec, f, baseBackgroundSnapshot(1, 1, domain.ExecutionRunning, nil))
			case "readiness":
				result(codec, f, domain.Readiness{State: "ready"})
			case "events.watch":
				if id == "lan" {
					if watches.Add(1) == 2 {
						close(retried)
					}
					return
				}
				var q protocol.EventsQuery
				if json.Unmarshal(f.Body, &q) != nil {
					return
				}
				if q.After == 2 {
					result(codec, f, protocol.EventPage{
						Generation: "audit-journal", Sequence: 3,
						Events: []domain.Event{completionEvent(3, "sess-1", "comp-live", 3, time.Now().UTC())},
					})
				} else {
					<-life.Done()
					return
				}
			case "events":
				result(codec, f, protocol.EventPage{
					Generation: "audit-journal", Sequence: 2,
					Events: []domain.Event{completionEvent(2, "sess-1", "comp-missed", 2, completed)},
				})
			default:
				result(codec, f, struct{}{})
			}
		}
	}
	route := func(id string) AuthenticatedDevicePath {
		return AuthenticatedDevicePath{ID: id, Dial: func(life context.Context) (net.Conn, error) {
			client, server := net.Pipe()
			go serve(life, id, server)
			return client, nil
		}}
	}
	lan, mesh := route("lan"), route("mesh")
	c := NewAuthenticatedDeviceController("", "audit-device", "lan", []AuthenticatedDevicePath{lan})
	done := make(chan struct{})
	go func() { defer close(done); c.Run(ctx) }()
	defer func() { cancel(); <-done }()
	m := NewModel()
	m.Preferences = enabledNotificationsPreferences()
	deadline := time.After(6 * time.Second)
	wait := func(check func() bool) {
		for !check() {
			select {
			case u := <-c.Updates:
				u(m)
			case <-deadline:
				t.Fatalf("wait timeout: phase=%v err=%s paths=%+v seq=%v", m.ConnectionPhase, m.ConnectionError, m.DevicePaths, m.Sequence)
			}
		}
	}
	wait(func() bool { return m.Connected })
	// Let the event stream fail and retry while the command connection stays healthy.
	select {
	case <-retried:
	case <-deadline:
		t.Fatal("event stream did not retry before handoff")
	}
	c.UpdateAuthenticatedDevicePaths([]AuthenticatedDevicePath{lan, mesh})
	wait(func() bool { return len(m.DevicePaths) == 2 && m.DevicePaths[1].Phase == PathReady })
	c.paths.record("lan", 0, time.Now(), net.ErrClosed)
	wait(func() bool { return m.Sequence == 3 && c.paths.active() == "mesh" })
	if len(m.Notifications) != 1 || m.Notifications[0].ID != "local:audit-journal:sess-1:completion:comp-live" {
		t.Fatalf("expected only the live completion after handoff, got %+v", m.Notifications)
	}
}
