package supervisor

import (
	"context"
	"os"
	"path/filepath"
	"shioji/internal/domain"
	"strings"
	"testing"
	"time"
)

func TestUnresponsivePrepareDrainFailsInsteadOfLoopingForever(t *testing.T) {
	dir, options := regressionOptions(t)
	options.PrepareDrainTimeout = 80 * time.Millisecond
	options.PrepareDrainRetryInterval = 20 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h := &host{ctx: ctx, options: options, journal: journal{filepath.Join(dir, "supervisor")}, instance: "root", wake: make(chan struct{}, 1)}
	if err := h.startSelected(options.InitialPath, false, ""); err != nil {
		t.Fatal(err)
	}
	old := h.child
	defer func() {
		os.Remove(filepath.Join(dir, "hold-prepare-drain"))
		_ = h.stopExact(old, 100*time.Millisecond)
		if h.child != old {
			_ = h.stopExact(h.child, 100*time.Millisecond)
		}
	}()
	in := domain.WorkerReplacement{ID: "wedged-prepare", ExpectedBuildID: "old", BuildID: "next", Policy: "immediate", Explicit: true}
	op, err := h.journal.accept(in, h.instance, h.device)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "hold-prepare-drain"), []byte("wedged"), 0600); err != nil {
		t.Fatal(err)
	}
	h.mu.Lock()
	h.updating = true
	h.updateID = op.Input.ID
	h.mu.Unlock()

	done := make(chan struct{})
	go func() { h.update(ctx, op, old); close(done) }()

	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("unresponsive prepare-drain stayed stuck in waiting")
	}
	result, err := h.journal.load(op.Input.ID)
	if err != nil {
		t.Fatal(err)
	}
	if result.Phase != "failed" || !strings.Contains(result.Error, "未响应") {
		t.Fatalf("unexpected result phase=%q error=%q", result.Phase, result.Error)
	}
	h.mu.Lock()
	blocked, updating := h.blocked, h.updating
	h.mu.Unlock()
	if blocked || updating {
		t.Fatalf("host left in bad state blocked=%v updating=%v", blocked, updating)
	}
	if h.child != old {
		t.Fatal("failed prepare-drain should keep old child until explicitly restarted")
	}
}

func TestPrepareDrainBusyResponseDoesNotTripErrorLimit(t *testing.T) {
	dir, options := regressionOptions(t)
	options.PrepareDrainTimeout = 200 * time.Millisecond
	options.PrepareDrainRetryInterval = 20 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h := &host{ctx: ctx, options: options, journal: journal{filepath.Join(dir, "supervisor")}, instance: "root", wake: make(chan struct{}, 1)}
	if err := h.startSelected(options.InitialPath, false, ""); err != nil {
		t.Fatal(err)
	}
	old := h.child
	defer func() {
		os.Remove(filepath.Join(dir, "busy-prepare-drain"))
		_ = h.stopExact(old, 100*time.Millisecond)
		if h.child != old {
			_ = h.stopExact(h.child, 100*time.Millisecond)
		}
	}()
	in := domain.WorkerReplacement{ID: "busy-then-ready", ExpectedBuildID: "old", BuildID: "next", Policy: "when-idle"}
	op, err := h.journal.accept(in, h.instance, h.device)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "busy-prepare-drain"), []byte("busy"), 0600); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { h.update(ctx, op, old); close(done) }()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if _, err = os.Stat(filepath.Join(dir, "prepare-drain-busy-seen")); err == nil {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	// Let several busy polls pass (>3) to ensure Ready:false never trips the error limit.
	time.Sleep(120 * time.Millisecond)
	select {
	case <-done:
		res, _ := h.journal.load(op.Input.ID)
		t.Fatalf("update ended prematurely while worker reported busy: phase=%s err=%s", res.Phase, res.Error)
	default:
	}
	os.Remove(filepath.Join(dir, "busy-prepare-drain"))
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("update did not complete after worker became idle")
	}
	result, err := h.journal.load(op.Input.ID)
	if err != nil {
		t.Fatal(err)
	}
	if result.Phase != "applied" {
		t.Fatalf("expected applied after idle, got phase=%q err=%q", result.Phase, result.Error)
	}
}
