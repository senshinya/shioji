package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"shioji/internal/domain"
	"shioji/internal/protocol"
)

func TestCommandReconnectPublishesNewWorkerProtocolWithoutDroppingDevice(t *testing.T) {
	for _, versions := range [][2]int{{70, 73}, {72, 73}, {73, 74}, {74, 73}} {
		t.Run(fmt.Sprintf("%d-to-%d", versions[0], versions[1]), func(t *testing.T) {
			checkCommandReconnectWorkerProtocol(t, versions[0], versions[1])
		})
	}
}

func checkCommandReconnectWorkerProtocol(t *testing.T, before, after int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	var upgraded atomic.Bool
	c := NewController("")
	c.Dial = func(context.Context) (net.Conn, error) {
		client, worker := net.Pipe()
		minor := before
		if upgraded.Load() {
			minor = after
		}
		go func() {
			defer worker.Close()
			stop := context.AfterFunc(ctx, func() { worker.Close() })
			defer stop()
			codec := protocol.NewCodec(worker, worker)
			var hello protocol.Frame
			if codec.Read(&hello) != nil ||
				codec.Write(protocol.Frame{Type: "welcome", Major: protocol.Major, Minor: minor, Nonce: hello.Nonce,
					DeviceID: "device", Epoch: domain.NewID(), Generation: "persisted"}) != nil {
				return
			}
			for {
				var f protocol.Frame
				if codec.Read(&f) != nil {
					return
				}
				switch f.Method {
				case "snapshot":
					result(codec, f, domain.Snapshot{DeviceID: "device", Generation: "persisted"})
				case "readiness":
					result(codec, f, domain.Readiness{State: "ready"})
				case "events":
					result(codec, f, protocol.EventPage{Generation: "persisted"})
				case "events.watch":
					<-ctx.Done()
					return
				case "probe":
					if minor == before {
						upgraded.Store(true)
						return
					}
					result(codec, f, true)
				}
			}
		}()
		return client, nil
	}
	go c.Run(ctx)
	m := NewModel()
	wait := func(ready func() bool) {
		t.Helper()
		for !ready() {
			select {
			case u := <-c.Updates:
				u(m)
			case <-ctx.Done():
				t.Fatal("controller did not reach the expected state")
			}
		}
	}
	wait(func() bool { return m.Connected && m.ConnectionEpoch != "" && m.Readiness.State == "ready" })
	epoch := m.ConnectionEpoch
	var repaired bool
	if !c.Do(Job{Method: "probe", ConnectionEpoch: epoch, Apply: func(*Model, json.RawMessage, error) { repaired = true }}) {
		t.Fatal("command was not accepted")
	}
	wait(func() bool { return repaired })
	if m.WorkerMinor != after || !m.Connected || m.ConnectionEpoch != epoch {
		t.Fatalf("repaired device reported minor=%d, connected=%v, same epoch=%v", m.WorkerMinor, m.Connected, m.ConnectionEpoch == epoch)
	}
}

func TestControllerReconnectPreservesStandaloneOperationError(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	retrying, admit := make(chan struct{}), make(chan struct{})
	var attempts atomic.Int32
	c := NewController(t.TempDir())
	c.ExpectedDeviceID = "worker"
	c.Dial = func(ctx context.Context) (net.Conn, error) {
		switch attempts.Add(1) {
		case 1:
			return nil, context.DeadlineExceeded
		case 2:
			close(retrying)
			select {
			case <-admit:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return handoffPipe(ctx, "ssh"), nil
	}
	go c.Run(ctx)
	m := NewModel()
	const writeFailure = "无法保存草稿：设备空间不足"
	m.Error = writeFailure
	deadline := time.After(6 * time.Second)
	select {
	case <-retrying:
	case <-deadline:
		t.Fatal("the controller did not retry the connection")
	}
	for len(c.Updates) > 0 {
		(<-c.Updates)(m)
	}
	if m.ConnectionPhase != ConnectionUnavailable {
		t.Fatalf("the failed handshake is not visible as an unavailable connection: %v", m.ConnectionPhase)
	}
	if m.Connected || m.Error != writeFailure || m.ConnectionError != "context deadline exceeded" {
		t.Fatalf("connection failure and operation feedback were not distinct: connected=%v, connection=%q, operation=%q", m.Connected, m.ConnectionError, m.Error)
	}
	close(admit)
	sawSync := false
	for m.Snapshot.DeviceID != "worker" || m.ConnectionPhase != ConnectionIdle {
		select {
		case update := <-c.Updates:
			update(m)
			sawSync = sawSync || m.ConnectionPhase == ConnectionSyncing
		case <-deadline:
			t.Fatal("the original device did not reconnect")
		}
	}
	if !sawSync || !m.Connected {
		t.Fatal("the original device did not report catalog synchronization before becoming ready")
	}
	if m.Snapshot.DeviceID != "worker" || m.ConnectionError != "" || m.Error != writeFailure {
		t.Fatalf("recovery did not retire only its own error: device=%q, connection=%q, operation=%q", m.Snapshot.DeviceID, m.ConnectionError, m.Error)
	}
}

func TestControllerCatalogFailureKeepsTransportAndOperationSeparate(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	const catalogError = "目录正在重建"
	const operationError = "草稿写入失败"
	var snapshots atomic.Int32
	c := NewController(t.TempDir())
	c.ExpectedDeviceID = "worker"
	c.Dial = func(context.Context) (net.Conn, error) {
		client, server := net.Pipe()
		go func() {
			defer server.Close()
			stop := context.AfterFunc(ctx, func() { server.Close() })
			defer stop()
			codec, _, err := protocol.WelcomeWorker(server, "worker", "generation", domain.WorkerBuild{})
			if err != nil {
				return
			}
			for {
				var f protocol.Frame
				if codec.Read(&f) != nil {
					return
				}
				switch f.Method {
				case "snapshot":
					if snapshots.Add(1) == 1 {
						codec.Write(protocol.Frame{Type: "error", ID: f.ID, Epoch: f.Epoch, DeviceID: f.DeviceID, ErrorCode: "unavailable", Error: catalogError})
					} else {
						result(codec, f, domain.Snapshot{DeviceID: "worker", Generation: "generation"})
					}
				case "readiness":
					result(codec, f, domain.Readiness{State: "ready"})
				case "events.watch":
					<-ctx.Done()
					return
				}
			}
		}()
		return client, nil
	}
	go c.Run(ctx)
	m := NewModel()
	m.Error = operationError
	sawFailure := false
	for m.Snapshot.DeviceID != "worker" {
		select {
		case update := <-c.Updates:
			update(m)
			if m.ConnectionPhase == ConnectionSyncFailed {
				if !m.Connected || m.ConnectionError != catalogError || m.Error != operationError {
					t.Fatalf("catalog failure mixed state: connected=%v, connection=%q, operation=%q", m.Connected, m.ConnectionError, m.Error)
				}
				sawFailure = true
			}
		case <-ctx.Done():
			t.Fatal("catalog retry did not finish", m.ConnectionError)
		}
	}
	if !sawFailure || m.ConnectionPhase != ConnectionIdle || m.ConnectionError != "" || m.Error != operationError {
		t.Fatalf("catalog recovery did not preserve operation state: phase=%v, connection=%q, operation=%q", m.ConnectionPhase, m.ConnectionError, m.Error)
	}
}

func TestControllerObservesEventsWhileWatchLeavesCommandsAvailable(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "swatch-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	listener, err := net.Listen("unix", filepath.Join(dir, "worker.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	watching, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				stop := context.AfterFunc(ctx, func() { conn.Close() })
				defer stop()
				codec, _, err := protocol.Welcome(conn, "device")
				if err != nil {
					return
				}
				for {
					var f protocol.Frame
					if codec.Read(&f) != nil {
						return
					}
					switch f.Method {
					case "snapshot":
						result(codec, f, domain.Snapshot{DeviceID: "device", Generation: "g"})
					case "readiness":
						result(codec, f, domain.Readiness{State: "ready"})
					case "events.watch":
						var q protocol.EventsQuery
						json.Unmarshal(f.Body, &q)
						if q.After > 0 {
							<-ctx.Done()
							return
						}
						once.Do(func() { close(watching) })
						select {
						case <-ctx.Done():
							return
						case <-release:
						}
						result(codec, f, protocol.EventPage{Generation: "g", Events: []domain.Event{{Sequence: 1, Type: "workspace", Workspace: &domain.Workspace{ID: "live", Revision: 1}}}})
					case "probe":
						result(codec, f, "accepted")
					case "events":
						result(codec, f, protocol.EventPage{Generation: "g"})
					}
				}
			}()
		}
	}()
	c := NewController(dir)
	done := make(chan struct{})
	go func() { c.Run(ctx); close(done) }()
	defer func() {
		cancel()
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Error("controller did not cancel its watch")
		}
	}()
	select {
	case <-watching:
	case <-time.After(2 * time.Second):
		t.Fatal("controller never established an event watch")
	}
	accepted := false
	c.Do(Job{Method: "probe", Apply: func(_ *Model, body json.RawMessage, err error) { accepted = err == nil && string(body) == `"accepted"` }})
	m := NewModel()
	deadline := time.After(150 * time.Millisecond)
	for !accepted {
		select {
		case update := <-c.Updates:
			update(m)
		case <-deadline:
			t.Fatal("event watch blocked a command")
		}
	}
	close(release)
	deadline = time.After(100 * time.Millisecond)
	for len(m.Snapshot.Workspaces) == 0 {
		select {
		case update := <-c.Updates:
			update(m)
		case <-deadline:
			t.Fatal("event delivery still waits for the housekeeping tick")
		}
	}
	if m.Snapshot.Workspaces[0].ID != "live" {
		t.Fatal("wrong event projection")
	}
}

func peer(t *testing.T, serve func(*protocol.Codec, string)) *protocol.Client {
	t.Helper()
	a, b := net.Pipe()
	t.Cleanup(func() { a.Close(); b.Close() })
	go func() {
		codec, epoch, err := protocol.Welcome(b, "device")
		if err == nil {
			serve(codec, epoch)
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	c, err := protocol.Connect(ctx, a, "device")
	if err != nil {
		t.Fatal(err)
	}
	return c
}
func result(codec *protocol.Codec, request protocol.Frame, body any) {
	b, _ := json.Marshal(body)
	codec.Write(protocol.Frame{Type: "result", ID: request.ID, Epoch: request.Epoch, DeviceID: request.DeviceID, Body: b})
}
func TestStaleQueuedMutationNeverReachesReplacementConnection(t *testing.T) {
	sent := make(chan bool, 1)
	c := peer(t, func(codec *protocol.Codec, _ string) {
		var f protocol.Frame
		if codec.Read(&f) == nil {
			sent <- true
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	_, err := executeJob(ctx, c, Job{Method: "session.submit", epoch: "old-connection", Input: domain.Submission{OperationID: "op"}})
	var remote *protocol.RemoteError
	if !errors.As(err, &remote) {
		t.Fatalf("stale unsent job must be rejected locally: %v", err)
	}
	select {
	case <-sent:
		t.Fatal("mutation reached replacement connection")
	default:
	}
}
func TestDefinitelyUnsentSubmissionDoesNotPermanentlyBlockDraft(t *testing.T) {
	for _, prepare := range []func() error{nil, func() error { return errors.New("disk unavailable") }} {
		m := model()
		m.Drafts["home"] = "keep"
		in, _ := m.BeginSubmission()
		_, err := executeJob(context.Background(), nil, Job{Method: "session.submit", Prepare: prepare})
		m.SubmissionError(in, err)
		if len(m.Pending) != 0 || m.Drafts["home"] != "keep" {
			t.Fatal("definitely unsent draft is stuck")
		}
		if len(m.Feedbacks) != 1 || m.Feedbacks[0].Kind != FeedbackSubmissionFailed || m.Feedbacks[0].ID != in.OperationID || m.Feedbacks[0].WorkspaceID != in.WorkspaceID {
			t.Fatal("the known failure did not retain its original operation and scope", m.Feedbacks)
		}
	}
}
func TestHydrationReplaysFinalizationBetweenPageReads(t *testing.T) {
	c := peer(t, func(codec *protocol.Codec, _ string) {
		for i := 0; i < 3; i++ {
			var f protocol.Frame
			if codec.Read(&f) != nil {
				return
			}
			switch i {
			case 0:
				result(codec, f, domain.SessionDetail{Session: domain.Session{ID: "s"}, Sequence: 1, HasMore: true, Items: []domain.Item{{ID: "first", Order: 1, Text: "partial"}}})
			case 1:
				result(codec, f, domain.SessionDetail{Session: domain.Session{ID: "s"}, Sequence: 2, Items: []domain.Item{{ID: "second", Order: 2, Text: "second"}}})
			case 2:
				var q protocol.EventsQuery
				json.Unmarshal(f.Body, &q)
				if q.After != 1 {
					return
				}
				result(codec, f, protocol.EventPage{Events: []domain.Event{{Sequence: 2, Type: "item.upsert", SessionID: "s", Item: &domain.Item{ID: "first", Order: 1, Text: "authoritative", Final: true}}}})
			}
		}
	})
	detail, err := hydrateSession(context.Background(), c, "s")
	if err != nil {
		t.Fatal(err)
	}
	if detail.Items[0].Text != "authoritative" || !detail.Items[0].Final || detail.Sequence != 2 {
		t.Fatalf("lost page-overlap update: %+v", detail)
	}
}
func TestReconciliationRetainsQueriesThatDidNotReachWorker(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if receipts, err := reconcileOperations(ctx, nil, []protocol.OperationQuery{{ID: "op"}}); err == nil || len(receipts) != 0 {
		t.Fatal("disconnected reconciliation invented a receipt", receipts, err)
	}
}

func TestQueuedJobRetainsEpochOfTheVisibleUIState(t *testing.T) {
	c := NewController("")
	c.epoch = "replacement"
	if !c.Do(Job{Method: "session.submit", ConnectionEpoch: "visible-old"}) {
		t.Fatal("job rejected before validation")
	}
	job := <-c.Jobs
	if job.epoch != "visible-old" {
		t.Fatal("new connection silently rebound a stale UI action")
	}
}

func TestWakeConnectDoesNotDisconnectInFlightOrConnectedClient(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	dialing, admit := make(chan struct{}), make(chan struct{})
	var dials atomic.Int32
	c := NewController(t.TempDir())
	c.ExpectedDeviceID = "worker"
	c.Dial = func(call context.Context) (net.Conn, error) {
		if dials.Add(1) == 1 {
			close(dialing)
			select {
			case <-admit:
			case <-call.Done():
				return nil, call.Err()
			}
		}
		return handoffPipe(ctx, "ssh"), nil
	}
	go c.Run(ctx)
	m := NewModel()

	select {
	case <-dialing:
	case <-ctx.Done():
		t.Fatal("controller did not start initial dial")
	}

	// Simulate repeated startup wakeups (foreground activation, Tailnet Running,
	// multiple peers coming online) while the initial dial is still in flight.
	for range 4 {
		if !c.WakeConnect() {
			t.Fatal("WakeConnect rejected on running controller")
		}
	}
	close(admit)

	sawConnected := false
	for !m.Connected || m.ConnectionPhase != ConnectionIdle {
		select {
		case u := <-c.Updates:
			u(m)
			if m.Connected {
				sawConnected = true
			} else if sawConnected {
				t.Fatalf("connected state bounced back to false (phase=%v)", m.ConnectionPhase)
			}
		case <-ctx.Done():
			t.Fatal("controller did not finish connecting")
		}
	}

	// Another wake after becoming connected must also be a no-op.
	initialEpoch := m.ConnectionEpoch
	if initialEpoch == "" {
		t.Fatal("expected non-empty ConnectionEpoch after connecting")
	}
	if !c.WakeConnect() {
		t.Fatal("WakeConnect rejected while connected")
	}
	settle := time.NewTimer(350 * time.Millisecond)
	defer settle.Stop()
	for {
		select {
		case u := <-c.Updates:
			u(m)
			if !m.Connected {
				t.Fatalf("WakeConnect dropped healthy connection (phase=%v)", m.ConnectionPhase)
			}
			if m.ConnectionEpoch != initialEpoch {
				t.Fatalf("WakeConnect changed connection epoch from %q to %q", initialEpoch, m.ConnectionEpoch)
			}
		case <-settle.C:
			return
		}
	}
}

func TestStaleReconnectQueuedDuringDialDoesNotBounceNewConnection(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	dialing, admit := make(chan struct{}), make(chan struct{})
	var dials atomic.Int32
	c := NewController(t.TempDir())
	c.ExpectedDeviceID = "worker"
	c.Dial = func(call context.Context) (net.Conn, error) {
		if dials.Add(1) == 1 {
			close(dialing)
			select {
			case <-admit:
			case <-call.Done():
				return nil, call.Err()
			}
		}
		return handoffPipe(ctx, "ssh"), nil
	}
	go c.Run(ctx)
	m := NewModel()

	select {
	case <-dialing:
	case <-ctx.Done():
		t.Fatal("controller did not start initial dial")
	}

	// Queue multiple $reconnect jobs while the first dial is still in flight.
	for range 3 {
		if !c.Do(Job{Method: "$reconnect"}) {
			t.Fatal("$reconnect rejected while controller was running")
		}
	}
	close(admit)

	sawConnected := false
	for !m.Connected || m.ConnectionPhase != ConnectionIdle {
		select {
		case u := <-c.Updates:
			u(m)
			if m.Connected {
				sawConnected = true
			} else if sawConnected {
				t.Fatalf("stale $reconnect bounced newly connected state (phase=%v)", m.ConnectionPhase)
			}
		case <-ctx.Done():
			t.Fatal("controller did not reach idle")
		}
	}
	initialEpoch := m.ConnectionEpoch

	settle := time.NewTimer(350 * time.Millisecond)
	defer settle.Stop()
	for {
		select {
		case u := <-c.Updates:
			u(m)
			if !m.Connected {
				t.Fatalf("stale $reconnect disconnected healthy session (phase=%v)", m.ConnectionPhase)
			}
			if m.ConnectionEpoch != initialEpoch {
				t.Fatalf("stale $reconnect replaced epoch %q with %q", initialEpoch, m.ConnectionEpoch)
			}
		case <-settle.C:
			goto explicitReconnect
		}
	}

explicitReconnect:
	// An explicit $reconnect issued against the live connection must still
	// reconnect, while a duplicate second one queued back-to-back must not
	// bounce the replacement connection.
	prevEpoch := m.ConnectionEpoch
	c.Do(Job{Method: "$reconnect"})
	c.Do(Job{Method: "$reconnect"})
	for !m.Connected || m.ConnectionPhase != ConnectionIdle || m.ConnectionEpoch == prevEpoch {
		select {
		case u := <-c.Updates:
			u(m)
		case <-ctx.Done():
			t.Fatal("explicit $reconnect did not re-establish connection")
		}
	}
	replacedEpoch := m.ConnectionEpoch
	settle2 := time.NewTimer(350 * time.Millisecond)
	defer settle2.Stop()
	for {
		select {
		case u := <-c.Updates:
			u(m)
			if !m.Connected {
				t.Fatalf("duplicate $reconnect bounced replacement connection (phase=%v)", m.ConnectionPhase)
			}
			if m.ConnectionEpoch != replacedEpoch {
				t.Fatalf("duplicate $reconnect replaced epoch %q with %q", replacedEpoch, m.ConnectionEpoch)
			}
		case <-settle2.C:
			return
		}
	}
}

func TestRefreshCatalogRehydratesInvalidatedSessionHistory(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	var watchCalls, snapshotCalls, historyCalls atomic.Int32
	triggerSnapshotRequired := make(chan struct{})
	c := NewController(t.TempDir())
	c.ExpectedDeviceID = "worker"
	c.Dial = func(context.Context) (net.Conn, error) {
		client, server := net.Pipe()
		go func() {
			defer server.Close()
			stop := context.AfterFunc(ctx, func() { server.Close() })
			defer stop()
			codec, _, err := protocol.WelcomeWorker(server, "worker", "gen-1", domain.WorkerBuild{})
			if err != nil {
				return
			}
			for {
				var f protocol.Frame
				if codec.Read(&f) != nil {
					return
				}
				switch f.Method {
				case "snapshot":
					n := snapshotCalls.Add(1)
					seq := int64(1)
					rev := int64(1)
					if n >= 2 {
						seq = 10
						rev = 2
					}
					result(codec, f, domain.Snapshot{
						DeviceID:   "worker",
						Generation: "gen-1",
						Sequence:   seq,
						Workspaces: []domain.Workspace{{ID: "w1", DeviceID: "worker", Name: "Work"}},
						Sessions:   []domain.Session{{ID: "s1", WorkspaceID: "w1", ThreadID: "th1", Title: "Chat", Revision: rev}},
					})
				case "readiness":
					result(codec, f, domain.Readiness{State: "ready"})
				case "session.history":
					n := historyCalls.Add(1)
					seq := int64(1)
					items := []domain.Item{{ID: "i1", Order: 1, Kind: "assistant", Text: "first", Final: true}}
					if n >= 2 {
						seq = 10
						items = append(items, domain.Item{ID: "i2", Order: 2, Kind: "assistant", Text: "missed-in-bg", Final: true})
					}
					result(codec, f, domain.SessionDetail{
						Session:       domain.Session{ID: "s1", WorkspaceID: "w1", ThreadID: "th1", Title: "Chat", Revision: int64(n)},
						Sequence:      seq,
						HistoryLoaded: true,
						History:       &domain.HistoryWindow{First: 1, Last: int64(len(items)), LiveSequence: seq},
						Items:         items,
					})
				case "events.watch":
					if watchCalls.Add(1) == 1 {
						select {
						case <-triggerSnapshotRequired:
						case <-ctx.Done():
							return
						}
						_ = codec.Write(protocol.Frame{
							Type:      "error",
							ID:        f.ID,
							Epoch:     f.Epoch,
							DeviceID:  f.DeviceID,
							ErrorCode: "snapshotRequired",
							Error:     "snapshot required: cursor pruned",
						})
						continue
					}
					<-ctx.Done()
					return
				default:
					result(codec, f, map[string]any{})
				}
			}
		}()
		return client, nil
	}

	go c.Run(ctx)
	c.Select("s1")
	m := NewModel()
	for len(m.Details["s1"].Items) != 1 || m.Details["s1"].History == nil || m.Details["s1"].History.Invalidated {
		select {
		case u := <-c.Updates:
			u(m)
		case <-ctx.Done():
			t.Fatalf("initial history did not load: detail=%+v", m.Details["s1"])
		}
	}

	// Trigger refreshCatalog() via "snapshot required:" on the event stream
	// without disconnecting the healthy command channel.
	close(triggerSnapshotRequired)

	for len(m.Details["s1"].Items) != 2 || m.Details["s1"].History == nil || m.Details["s1"].History.Invalidated {
		select {
		case u := <-c.Updates:
			u(m)
		case <-ctx.Done():
			t.Fatalf("refreshCatalog did not rehydrate invalidated session history: items=%d history=%+v",
				len(m.Details["s1"].Items), m.Details["s1"].History)
		}
	}
	if got := historyCalls.Load(); got < 2 {
		t.Fatalf("expected at least 2 session.history calls, got %d", got)
	}
}

func TestCatalogReadyFetchesSelectedDetailImmediately(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var snapshotServedAt atomic.Int64
	var historyRequestedAt atomic.Int64
	admitSnapshot := make(chan struct{})

	c := NewController(t.TempDir())
	c.ExpectedDeviceID = "worker"
	c.Dial = func(call context.Context) (net.Conn, error) {
		client, server := net.Pipe()
		go func() {
			defer server.Close()
			stop := context.AfterFunc(ctx, func() { server.Close() })
			defer stop()
			codec, _, err := protocol.WelcomeWorker(server, "worker", "gen-1", domain.WorkerBuild{})
			if err != nil {
				return
			}
			for {
				var f protocol.Frame
				if codec.Read(&f) != nil {
					return
				}
				switch f.Method {
				case "snapshot":
					select {
					case <-admitSnapshot:
					case <-ctx.Done():
						return
					}
					snapshotServedAt.Store(time.Now().UnixNano())
					result(codec, f, domain.Snapshot{
						DeviceID:   "worker",
						Generation: "gen-1",
						Sequence:   1,
						Workspaces: []domain.Workspace{{ID: "w1", DeviceID: "worker", Name: "Work"}},
						Sessions:   []domain.Session{{ID: "s1", WorkspaceID: "w1", ThreadID: "th1", Title: "Chat", Revision: 1}},
					})
				case "readiness":
					result(codec, f, domain.Readiness{State: "ready"})
				case "session.history":
					historyRequestedAt.CompareAndSwap(0, time.Now().UnixNano())
					result(codec, f, domain.SessionDetail{
						Session:       domain.Session{ID: "s1", WorkspaceID: "w1", ThreadID: "th1", Title: "Chat", Revision: 1},
						Sequence:      1,
						HistoryLoaded: true,
						History:       &domain.HistoryWindow{First: 1, Last: 1, LiveSequence: 1},
						Items:         []domain.Item{{ID: "i1", Order: 1, Kind: "assistant", Text: "hello", Final: true}},
					})
				case "events.watch":
					<-ctx.Done()
					return
				default:
					result(codec, f, map[string]any{})
				}
			}
		}()
		return client, nil
	}

	c.Select("s1")
	go c.Run(ctx)

	// Wait a short moment past ticker alignment so if fetchDetail waited for
	// the 1s ticker, the delay after snapshot would be ~800ms instead of <200ms.
	time.Sleep(150 * time.Millisecond)
	close(admitSnapshot)

	m := NewModel()
	for len(m.Details["s1"].Items) != 1 {
		select {
		case u := <-c.Updates:
			u(m)
		case <-ctx.Done():
			t.Fatalf("selected detail did not load: %+v", m.Details["s1"])
		}
	}

	snapAt := snapshotServedAt.Load()
	histAt := historyRequestedAt.Load()
	if snapAt == 0 || histAt == 0 {
		t.Fatalf("missing timestamps: snap=%d hist=%d", snapAt, histAt)
	}
	if delay := time.Duration(histAt - snapAt); delay > 400*time.Millisecond {
		t.Fatalf("session.history waited too long after snapshot (%v); expected immediate fetch without waiting for 1s ticker", delay)
	}
}
