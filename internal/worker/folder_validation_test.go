package worker

import (
	"encoding/json"
	"os"
	"path/filepath"
	"shioji/internal/domain"
	"shioji/internal/protocol"
	"shioji/internal/supervisor"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestBlockedFolderValidationDoesNotHoldDispatchOrBlockDrain(t *testing.T) {
	s, w := memoryWorker(t, idleHarness{})
	s.dispatchMu.Lock()
	s.config.ServiceInstance = "folder-probe-instance"
	s.dispatchMu.Unlock()

	target := w.Folders[0]
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	var calls atomic.Int32

	prevProbe := folderProbeFn
	prevTimeout := folderValidationTimeout
	folderValidationTimeout = 5 * time.Second
	folderProbeFn = func(path string) (string, error) {
		if path == target {
			calls.Add(1)
			select {
			case entered <- struct{}{}:
			default:
			}
			<-release
		}
		return prevProbe(path)
	}
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
		folderProbeFn = prevProbe
		folderValidationTimeout = prevTimeout
	})

	err1 := make(chan error, 1)
	go func() {
		_, err := s.gitStatus(protocol.GitQuery{WorkspaceID: w.ID})
		err1 <- err
	}()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("folder probe was not entered")
	}

	// Second concurrent validation on the same blocked directory must share the
	// single in-flight probe instead of spawning additional blocked threads.
	err2 := make(chan error, 1)
	go func() {
		_, err := s.gitStatus(protocol.GitQuery{WorkspaceID: w.ID})
		err2 <- err
	}()
	time.Sleep(40 * time.Millisecond)
	if got := calls.Load(); got != 1 {
		t.Fatalf("expected deduplicated single in-flight probe, got %d", got)
	}

	// Private prepare-drain must NOT block on dispatchMu while folder probing is wedged.
	drainDone := make(chan error, 1)
	go func() {
		body, _ := json.Marshal(supervisor.Control{
			Instance:    "folder-probe-instance",
			Replacement: domain.WorkerReplacement{Policy: "immediate", Explicit: true},
		})
		_, err := s.serviceControl("worker.prepare-drain", body)
		drainDone <- err
	}()
	select {
	case err := <-drainDone:
		if err != nil {
			t.Fatalf("prepare-drain failed while folder probe blocked: %v", err)
		}
	case <-time.After(300 * time.Millisecond):
		t.Fatal("blocked folder validation held dispatchMu and blocked worker.prepare-drain")
	}

	// Server.Close must still complete promptly even while the underlying open(2)
	// probe remains blocked.
	closed := make(chan error, 1)
	go func() {
		closed <- s.Close()
	}()
	select {
	case err := <-closed:
		if err != nil {
			t.Fatalf("server close failed while folder probe blocked: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Server.Close hung while folder probe was blocked")
	}
	for i, ch := range []chan error{err1, err2} {
		select {
		case err := <-ch:
			if err == nil {
				t.Fatalf("expected canceled error for caller %d", i+1)
			}
		case <-time.After(time.Second):
			t.Fatalf("caller %d did not unblock on server shutdown", i+1)
		}
	}
	close(release)
}

func TestFolderValidationTimesOutCleanlyAndRecoversAfterUnblock(t *testing.T) {
	dir := t.TempDir()
	canonical, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(canonical); err != nil {
		t.Fatal(err)
	}
	release := make(chan struct{})
	var blocked atomic.Bool
	blocked.Store(true)

	prevProbe := folderProbeFn
	prevTimeout := folderValidationTimeout
	folderValidationTimeout = 60 * time.Millisecond
	folderProbeFn = func(path string) (string, error) {
		if path == dir && blocked.Load() {
			<-release
		}
		return prevProbe(path)
	}
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
		folderProbeFn = prevProbe
		folderValidationTimeout = prevTimeout
	})

	_, err = validateFolders([]string{dir})
	if err == nil || !strings.Contains(err.Error(), "超时") {
		t.Fatalf("expected timeout error, got %v", err)
	}

	blocked.Store(false)
	close(release)
	// Wait briefly for the detached probe goroutine to clear its in-flight entry.
	deadline := time.Now().Add(time.Second)
	for {
		got, err := validateFolders([]string{dir})
		if err == nil && len(got) == 1 && got[0] == canonical {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("folder validation did not recover after unblock: got=%v err=%v", got, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
