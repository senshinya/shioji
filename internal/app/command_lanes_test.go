package app

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"shioji/internal/domain"
	"shioji/internal/protocol"
	"sync/atomic"
	"testing"
	"time"
)

func TestNativeRuntimeChecksAllowTheWorkerCatalogDeadline(t *testing.T) {
	for _, method := range []string{"runtime.check", "runtime.configure", "runtime.agents"} {
		if got := commandTimeout(method); got <= 20*time.Second {
			t.Fatalf("%s has only %s to receive a 20-second worker probe", method, got)
		}
	}
}

func TestArtideckInstallUsesDedicatedLaneAndAllowsWorkerDeadline(t *testing.T) {
	if got := commandTimeout("artideck.install"); got <= 3*time.Minute {
		t.Fatalf("Artideck install has only %s for a three-minute worker operation", got)
	}
	if got := commandTimeout("artideck.status"); got <= 10*time.Second {
		t.Fatalf("artideck.status timeout %s does not exceed worker 10s probe budget", got)
	}
	if got := commandTimeout("artideck.config"); got <= 20*time.Second {
		t.Fatalf("artideck.config timeout %s does not exceed worker config+status budget", got)
	}
	if commandLane(Job{Method: "artideck.install"}) == "" || readOnlyPathQuery("artideck.install") {
		t.Fatal("Artideck install must use a dedicated lane without replay")
	}
	if got := commandTimeout("artideck.hub.ensure"); got < 35*time.Second {
		t.Fatalf("artideck.hub.ensure timeout %s too short for worker 25s startup budget", got)
	}
	if got := commandTimeout("artideck.preview.open"); got < 50*time.Second {
		t.Fatalf("artideck.preview.open timeout %s too short for worker 40s budget", got)
	}
	for _, m := range []string{"artideck.list", "artideck.thumbnail", "artideck.card"} {
		if commandLane(Job{Method: m}) == "" || !readOnlyPathQuery(m) {
			t.Fatalf("%s must use a dedicated read lane and be marked read-only", m)
		}
	}
	if commandLane(Job{Method: "artideck.hub.ensure"}) == "" || readOnlyPathQuery("artideck.hub.ensure") {
		t.Fatal("artideck.hub.ensure must use a dedicated non-readonly runtime lane")
	}
	// executeJob must gate artideck.* calls on protocol.ArtideckMinor and artideck.card on protocol.ArtideckCardMinor.
	oldClient := &protocol.Client{Epoch: "e1", Minor: protocol.ArtideckMinor - 1}
	_, err := executeJob(context.Background(), oldClient, Job{Method: "artideck.status", epoch: "e1"})
	var remote *protocol.RemoteError
	if !errors.As(err, &remote) || remote.Code != "notSent" {
		t.Fatalf("expected notSent error for artideck.* on old worker minor, got %v", err)
	}
	v73Client := &protocol.Client{Epoch: "e1", Minor: protocol.ArtideckMinor}
	_, err = executeJob(context.Background(), v73Client, Job{Method: "artideck.card", epoch: "e1"})
	if !errors.As(err, &remote) || remote.Code != "notSent" {
		t.Fatalf("expected notSent error for artideck.card on v73 worker, got %v", err)
	}
}

func TestGitStatusUsesDedicatedReadLaneAndAllowsWorkerBudget(t *testing.T) {
	if got := commandTimeout("git.status"); got <= 15*time.Second {
		t.Fatalf("git.status timeout %s does not exceed worker 15s read budget", got)
	}
	wsLane := commandLane(Job{Method: "git.status", Input: protocol.GitQuery{WorkspaceID: "w1"}})
	sessLane := commandLane(Job{Method: "git.status", Input: protocol.GitQuery{WorkspaceID: "w1", SessionID: "s1"}})
	if wsLane != "git:workspace:w1" || sessLane != "git:session:s1" {
		t.Fatalf("unexpected git.status lanes: workspace=%q session=%q", wsLane, sessLane)
	}
}

func TestGitStatusDoesNotWaitBehindSlowCommandAndDisconnectDrainsQueuedJobs(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	blockSlow := make(chan struct{})
	slowStarted := make(chan struct{}, 1)
	dropEvents := make(chan struct{})
	gitDone := make(chan domain.GitStatus, 1)
	queuedErr := make(chan error, 1)
	gitBlocked := make(chan struct{}, 1)
	gitCanceled := make(chan error, 1)
	blockSecondGit := make(chan struct{})

	var gitCalls atomic.Int32
	var offline atomic.Bool
	dial := func(callCtx context.Context) (net.Conn, error) {
		if offline.Load() {
			return nil, errors.New("offline")
		}
		client, server := net.Pipe()
		go func() {
			defer server.Close()
			stop := context.AfterFunc(callCtx, func() { server.Close() })
			defer stop()
			codec, _, err := protocol.Welcome(server, "worker")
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
					result(codec, f, domain.Snapshot{DeviceID: "worker", Generation: "gen"})
				case "readiness":
					result(codec, f, domain.Readiness{State: "ready"})
				case "events.watch":
					select {
					case <-dropEvents:
						return
					case <-callCtx.Done():
						return
					}
				case "events":
					result(codec, f, protocol.EventPage{Generation: "gen"})
				case "runtime.agents":
					select {
					case slowStarted <- struct{}{}:
					default:
					}
					select {
					case <-dropEvents:
						return
					case <-blockSlow:
						result(codec, f, map[string]any{})
					case <-callCtx.Done():
						return
					}
				case "git.status":
					if gitCalls.Add(1) == 1 {
						result(codec, f, domain.GitStatus{Applicable: true, Branch: "main", Head: "abc1234"})
						continue
					}
					select {
					case gitBlocked <- struct{}{}:
					default:
					}
					select {
					case <-blockSecondGit:
						result(codec, f, domain.GitStatus{Applicable: true, Branch: "main"})
					case <-callCtx.Done():
						return
					}
				case "git.confirm", "git.checkout":
					result(codec, f, domain.GitStatus{Applicable: true, Branch: "main"})
				case "storage.usage":
					result(codec, f, map[string]any{})
				}
			}
		}()
		return client, nil
	}

	c := NewController("")
	c.ExpectedDeviceID = "worker"
	c.Dial = dial
	go c.Run(ctx)

	m := NewModel()
	deadline := time.After(4 * time.Second)
	for !m.Connected {
		select {
		case u := <-c.Updates:
			u(m)
		case <-deadline:
			t.Fatal("controller did not connect")
		}
	}

	// Block the shared non-lane command connection with runtime.agents.
	c.Do(Job{Method: "runtime.agents", ConnectionEpoch: m.ConnectionEpoch})
	select {
	case <-slowStarted:
	case <-deadline:
		t.Fatal("slow non-lane command did not start")
	}

	// Enqueue a second non-lane job into waitingJobs while runtime.agents is busy.
	c.Do(Job{Method: "storage.usage", ConnectionEpoch: m.ConnectionEpoch, Apply: func(_ *Model, _ json.RawMessage, err error) {
		queuedErr <- err
	}})

	// git.status runs on its own lane and completes immediately without waiting for runtime.agents.
	c.Do(Job{Method: "git.status", Input: protocol.GitQuery{WorkspaceID: "w1"}, ConnectionEpoch: m.ConnectionEpoch, Apply: func(_ *Model, b json.RawMessage, err error) {
		if err != nil {
			t.Errorf("git.status failed while non-lane command blocked: %v", err)
			return
		}
		var status domain.GitStatus
		_ = json.Unmarshal(b, &status)
		gitDone <- status
	}})
	for {
		select {
		case u := <-c.Updates:
			u(m)
		case status := <-gitDone:
			if !status.Applicable || status.Branch != "main" {
				t.Fatalf("unexpected git.status result: %+v", status)
			}
			goto secondPhase
		case <-deadline:
			t.Fatal("git.status was head-of-line blocked by slow non-lane command")
		}
	}

secondPhase:
	// Start a stalled git.status on its lane, then drop the connection so disconnected() runs.
	c.Do(Job{Method: "git.status", Input: protocol.GitQuery{WorkspaceID: "w2", SessionID: "s1"}, ConnectionEpoch: m.ConnectionEpoch, Apply: func(_ *Model, _ json.RawMessage, err error) {
		gitCanceled <- err
	}})
	select {
	case <-gitBlocked:
	case <-deadline:
		t.Fatal("second git.status did not start")
	}

	// A menu refresh and an unrelated catalog read must not block an
	// explicit action. Keep it ordered with input to the same session.
	checkout := protocol.CheckoutInput{GitQuery: protocol.GitQuery{WorkspaceID: "w2", SessionID: "s1"}, Branch: "main"}
	for _, job := range []Job{
		{Method: "git.confirm", Input: protocol.ConfirmCheckoutInput{CheckoutInput: checkout, Head: "abc1234"}},
		{Method: "git.checkout", Input: checkout},
	} {
		done := make(chan error, 1)
		job.ConnectionEpoch = m.ConnectionEpoch
		job.Apply = func(_ *Model, _ json.RawMessage, err error) { done <- err }
		c.Do(job)
	waitAction:
		for {
			select {
			case u := <-c.Updates:
				u(m)
			case err := <-done:
				if err != nil {
					t.Fatal(job.Method, err)
				}
				break waitAction
			case <-deadline:
				t.Fatal(job.Method, "blocked behind catalog or refresh")
			}
		}
		if commandLane(job) != "session:s1" || readOnlyPathQuery(job.Method) {
			t.Fatalf("%s must serialize with session input and never replay", job.Method)
		}
	}

	// Force disconnect by dropping events.watch and failing subsequent dials while runtime.agents is still blocked.
	offline.Store(true)
	close(dropEvents)
	defer close(blockSlow)
	defer close(blockSecondGit)

	var gotQueued, gotGit bool
	for !gotQueued || !gotGit {
		select {
		case u := <-c.Updates:
			u(m)
		case err := <-queuedErr:
			var remote *protocol.RemoteError
			if !errors.As(err, &remote) || remote.Code != "notSent" {
				t.Fatalf("queued waitingJobs command did not reject with notSent on disconnect: %v", err)
			}
			if m.ConnectionEpoch != "" {
				t.Fatalf("queued rejection ran before disconnect cleared ConnectionEpoch: %q", m.ConnectionEpoch)
			}
			gotQueued = true
		case err := <-gitCanceled:
			if err == nil {
				t.Fatal("in-flight read-only git.status lane was not canceled on disconnect")
			}
			gotGit = true
		case <-deadline:
			t.Fatalf("timed out waiting for disconnect cleanup (gotQueued=%v gotGit=%v)", gotQueued, gotGit)
		}
	}
}
