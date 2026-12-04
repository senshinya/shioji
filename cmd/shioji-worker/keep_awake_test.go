package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"shioji/internal/devicehealth"
	"shioji/internal/domain"
)

func TestKeepAwakeHandoffSurvivesWorkerExit(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "shioji-worker")
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	if out, err := exec.CommandContext(ctx, "go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	service := fmt.Sprintf("user/%d/dev.shioji.keep-awake.%x", os.Getuid(), sha256.Sum256([]byte(dir)))
	t.Cleanup(func() { _ = exec.Command("/bin/launchctl", "bootout", service).Run() })

	// Start with the saved setting and assertions of an old worker.
	old := devicehealth.New(dir)
	t.Cleanup(func() { _ = old.Close() })
	if _, err := old.SetKeepAwake(true, 0); err != nil {
		t.Fatal(err)
	}
	syncPower := func() domain.KeepAwakeState {
		t.Helper()
		out, err := exec.CommandContext(ctx, bin, "--state-dir", dir, "--keep-awake", "prepare").CombinedOutput()
		if err != nil {
			t.Fatalf("power handoff: %v\n%s", err, out)
		}
		var state domain.KeepAwakeState
		if err := json.Unmarshal(out, &state); err != nil {
			t.Fatalf("power status: %v\n%s", err, out)
		}
		return state
	}
	if got := syncPower(); !got.Enabled || got.Revision != 1 {
		t.Fatalf("handoff did not protect the existing setting: %+v", got)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	// No replacement worker starts. The independent process must still hold
	// both native assertions on behalf of the saved selection.
	job, err := exec.Command("/bin/launchctl", "print", service).Output()
	if err != nil {
		t.Fatalf("independent power service unavailable: %v", err)
	}
	var pid int
	for _, line := range strings.Split(string(job), "\n") {
		if _, err := fmt.Sscanf(strings.TrimSpace(line), "pid = %d", &pid); err == nil {
			break
		}
	}
	if pid == 0 {
		t.Fatalf("power service has no process:\n%s", job)
	}
	assertions := func() string {
		t.Helper()
		out, err := exec.Command("/usr/bin/pmset", "-g", "assertions").Output()
		if err != nil {
			t.Fatal(err)
		}
		var owned strings.Builder
		for _, line := range strings.Split(string(out), "\n") {
			if strings.HasPrefix(strings.TrimSpace(line), fmt.Sprintf("pid %d(", pid)) {
				fmt.Fprintln(&owned, line)
			}
		}
		return owned.String()
	}
	if got := assertions(); !strings.Contains(got, "PreventUserIdleSystemSleep") || !strings.Contains(got, "PreventSystemSleep") {
		t.Fatalf("assertions lost after old worker exited:\n%s", got)
	}
	// The replacement can publish and change the same device setting without
	// taking ownership of the native assertions itself.
	replacement := devicehealth.NewManaged(dir, bin)
	t.Cleanup(func() { _ = replacement.Close() })
	if got := replacement.Snapshot().KeepAwake; !got.Enabled || got.Revision != 1 {
		t.Fatalf("replacement did not observe the handoff: %+v", got)
	}
	got, err := replacement.SetKeepAwake(false, 1)
	if err != nil || got.KeepAwake.Enabled || got.KeepAwake.Revision != 2 {
		t.Fatalf("explicit off was not applied: %+v, %v", got.KeepAwake, err)
	}
	if got := assertions(); strings.Contains(got, "Shioji keep awake") {
		t.Fatalf("assertions retained after explicit off:\n%s", got)
	}
}
