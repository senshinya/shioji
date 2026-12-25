package transport

import (
	"context"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"shioji/internal/domain"
	"shioji/internal/supervisor"
)

// TestHelperRuntimeHostChain acts as a 3-process chain (runtime -> fixed -> writer)
// so TestCheckLocalRuntimeHost exercises real LOCAL_PEERPID, SysctlKinfoProc, and proc_pidpath.
func TestHelperRuntimeHostChain(t *testing.T) {
	role := os.Getenv("SHIOJI_TEST_RUNTIME_ROLE")
	if role == "" {
		return
	}
	dir := os.Getenv("SHIOJI_TEST_STATE_DIR")
	switch role {
	case "runtime":
		cmd := exec.Command(os.Getenv("SHIOJI_TEST_WORKER_BIN"), "-test.run=^TestHelperRuntimeHostChain$")
		cmd.Env = append(os.Environ(), "SHIOJI_TEST_RUNTIME_ROLE=fixed")
		cmd.Stderr = os.Stderr
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		_ = cmd.Wait()
	case "fixed":
		cmd := exec.Command(os.Getenv("SHIOJI_TEST_WORKER_BIN"), "-test.run=^TestHelperRuntimeHostChain$")
		cmd.Env = append(os.Environ(), "SHIOJI_TEST_RUNTIME_ROLE=writer")
		cmd.Stderr = os.Stderr
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		_ = cmd.Wait()
	case "writer":
		sock := filepath.Join(dir, "worker.sock")
		_ = os.Remove(sock)
		ln, err := net.Listen("unix", sock)
		if err != nil {
			t.Fatal(err)
		}
		defer ln.Close()
		if err := os.Chmod(sock, 0600); err != nil {
			t.Fatal(err)
		}
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				_, _ = io.Copy(io.Discard, c)
			}(conn)
		}
	}
	os.Exit(0)
}

func copyAndSignTestBinary(t *testing.T, dst string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, raw, 0755); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("/usr/bin/codesign", "--force", "--sign", "-", dst).CombinedOutput(); err != nil {
		t.Fatalf("codesign %s: %v (%s)", dst, err, out)
	}
}

func startTestRuntimeChain(t *testing.T, stateDir, runtimeBin, workerBin string) (*exec.Cmd, func()) {
	t.Helper()
	cmd := exec.Command(runtimeBin, "-test.run=^TestHelperRuntimeHostChain$")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Env = append(os.Environ(),
		"SHIOJI_TEST_RUNTIME_ROLE=runtime",
		"SHIOJI_TEST_STATE_DIR="+stateDir,
		"SHIOJI_TEST_WORKER_BIN="+workerBin,
	)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	cleanup := func() {
		if cmd.Process != nil {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			_ = cmd.Wait()
			cmd.Process = nil
		}
	}
	sock := filepath.Join(stateDir, "worker.sock")
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := workerSocketPeerPID(context.Background(), stateDir); err == nil {
			return cmd, cleanup
		}
		if _, err := os.Stat(sock); err == nil {
			time.Sleep(25 * time.Millisecond)
			continue
		}
		time.Sleep(25 * time.Millisecond)
	}
	cleanup()
	t.Fatal("test runtime chain never opened worker.sock")
	return nil, nil
}

func TestCheckLocalRuntimeHostDetectsHealthyMovedUnlinkedAndStandaloneHosts(t *testing.T) {
	root, err := os.MkdirTemp("/tmp", "shioji-rh-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	stateDir := filepath.Join(root, "state")
	if err := os.MkdirAll(stateDir, 0700); err != nil {
		t.Fatal(err)
	}

	appHost := filepath.Join(root, "Shioji.app")
	runtimeBin := filepath.Join(appHost, "Contents", "MacOS", "shioji-runtime")
	workerBin := filepath.Join(root, "shioji-worker-helper")
	copyAndSignTestBinary(t, runtimeBin)
	copyAndSignTestBinary(t, workerBin)

	cmd, stop := startTestRuntimeChain(t, stateDir, runtimeBin, workerBin)
	defer stop()

	// 1. Healthy: running Runtime matches Shioji.app on disk.
	resolveHost := func() string { return appHost }
	health := checkLocalRuntimeHost(context.Background(), stateDir, resolveHost)
	if health.NeedsHandoff {
		t.Fatalf("healthy runtime host unexpectedly flagged for handoff: %+v", health)
	}
	if health.RunningPID != cmd.Process.Pid || health.Target == "" || health.AppHostPath != appHost {
		t.Fatalf("unexpected healthy runtime metadata: %+v (want pid %d appHost %q)", health, cmd.Process.Pid, appHost)
	}
	writerPID, err := workerSocketPeerPID(context.Background(), stateDir)
	if err != nil {
		t.Fatal(err)
	}
	directHealthy := checkWorkerPIDRuntimeHost(writerPID, appHost)
	if directHealthy != health {
		t.Fatalf("checkWorkerPIDRuntimeHost = %+v, want %+v", directHealthy, health)
	}
	originalTarget := health.Target

	// 2. App updated with bundle retention: old Shioji.app moved to .Shioji.app.update-test/old.app
	// and a new Shioji.app (different inode) installed at appHost.
	retainedWork := filepath.Join(root, ".Shioji.app.update-test")
	if err := os.MkdirAll(retainedWork, 0755); err != nil {
		t.Fatal(err)
	}
	retainedApp := filepath.Join(retainedWork, "old.app")
	if err := os.Rename(appHost, retainedApp); err != nil {
		t.Fatal(err)
	}
	copyAndSignTestBinary(t, runtimeBin)

	moved := checkLocalRuntimeHost(context.Background(), stateDir, resolveHost)
	if !moved.NeedsHandoff {
		t.Fatalf("moved old.app runtime host was not detected as stale: %+v", moved)
	}
	if !strings.Contains(moved.RunningPath, ".Shioji.app.update-test") {
		t.Fatalf("expected RunningPath inside retained update dir, got %+v", moved)
	}
	if moved.Target == "" || moved.Target == originalTarget {
		t.Fatalf("expected updated Target inode after bundle swap: old=%q new=%q", originalTarget, moved.Target)
	}

	// 3. Pre-fix production bug: old bundle unlinked on disk while Runtime process stays alive.
	if err := os.RemoveAll(retainedWork); err != nil {
		t.Fatal(err)
	}
	unlinked := checkLocalRuntimeHost(context.Background(), stateDir, resolveHost)
	if !unlinked.NeedsHandoff {
		t.Fatalf("unlinked (ENOENT) runtime host was not detected as stale: %+v", unlinked)
	}
	if !strings.Contains(unlinked.Reason, "移除") && !strings.Contains(unlinked.Reason, "不存在") {
		t.Fatalf("unexpected reason for unlinked runtime host: %+v", unlinked)
	}

	// Stop the first chain and test 4: standalone Shioji Runtime.app while Shioji.app is installed.
	stop()
	stateDir2 := filepath.Join(root, "state2")
	if err := os.MkdirAll(stateDir2, 0700); err != nil {
		t.Fatal(err)
	}
	standaloneRuntime := filepath.Join(root, "Runtime", runtimeBundleName, "Contents", "MacOS", "shioji-runtime")
	copyAndSignTestBinary(t, standaloneRuntime)
	_, stop2 := startTestRuntimeChain(t, stateDir2, standaloneRuntime, workerBin)
	defer stop2()

	standalone := checkLocalRuntimeHost(context.Background(), stateDir2, resolveHost)
	if !standalone.NeedsHandoff {
		t.Fatalf("standalone runtime host was not flagged when Shioji.app is installed: %+v", standalone)
	}
	if !strings.Contains(standalone.Reason, "独立 Runtime") {
		t.Fatalf("unexpected reason for standalone runtime host: %+v", standalone)
	}
}

func TestIsAppHostGUIRunningDetectsExactBundleExecutable(t *testing.T) {
	root := t.TempDir()
	appHost := filepath.Join(root, "Shioji.app")
	guiBin := filepath.Join(appHost, "Contents", "MacOS", "shioji")
	otherBin := filepath.Join(root, "Old.app", "Contents", "MacOS", "shioji")

	copySleep := func(dst string) {
		if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile("/bin/sleep")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dst, raw, 0755); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command("/usr/bin/codesign", "--force", "--sign", "-", dst).CombinedOutput(); err != nil {
			t.Fatalf("codesign %s: %v (%s)", dst, err, out)
		}
	}
	copySleep(guiBin)
	copySleep(otherBin)

	if isAppHostGUIRunning(appHost) {
		t.Fatal("reported Shioji.app GUI running before launch")
	}

	// Running a different bundle's shioji binary must NOT match appHost.
	otherProc := exec.Command(otherBin, "60")
	if err := otherProc.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if otherProc.Process != nil {
			_ = otherProc.Process.Kill()
			_ = otherProc.Wait()
		}
	}()
	if isAppHostGUIRunning(appHost) {
		t.Fatal("matched a different bundle's shioji binary")
	}

	// Single-binary background runtime/network helper invocations of
	// Contents/MacOS/shioji must NOT be mistaken for a running desktop GUI.
	// Build a small sleeper binary at guiBin that ignores all flags so we can
	// verify real kern.procargs2 argument filtering for single-binary helpers.
	sleeperSrc := filepath.Join(root, "sleeper.go")
	if err := os.WriteFile(sleeperSrc, []byte("package main\nimport \"time\"\nfunc main(){time.Sleep(60*time.Second)}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(guiBin); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("go", "build", "-o", guiBin, sleeperSrc).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	if out, err := exec.Command("/usr/bin/codesign", "--force", "--sign", "-", guiBin).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	for _, helperArgs := range [][]string{
		{"--serve", "--state-dir", root},
		{"--network-serve", "--network-dir", root},
		{"--background-service", "--action", "status"},
		{"--mygo-apply-update"},
		{"--render-diagram-daemon", "/tmp/usvg"},
		{"orch", "inspect"},
	} {
		helperProc := exec.Command(guiBin, helperArgs...)
		if err := helperProc.Start(); err != nil {
			t.Fatal(err)
		}
		if isAppHostGUIRunning(appHost) {
			_ = helperProc.Process.Kill()
			_ = helperProc.Wait()
			t.Fatalf("helper invocation %v was mistaken for a running GUI", helperArgs)
		}
		_ = helperProc.Process.Kill()
		_ = helperProc.Wait()
	}

	// Launching appHost's own Contents/MacOS/shioji without helper flags must match.
	guiProc := exec.Command(guiBin)
	if err := guiProc.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if guiProc.Process != nil {
			_ = guiProc.Process.Kill()
			_ = guiProc.Wait()
		}
	}()
	if !isAppHostGUIRunning(appHost) {
		t.Fatal("did not detect running Shioji.app GUI process")
	}

	_ = guiProc.Process.Kill()
	_ = guiProc.Wait()
	guiProc.Process = nil
	if isAppHostGUIRunning(appHost) {
		t.Fatal("still reported Shioji.app GUI running after exit")
	}
}

func TestStartExecutionRuntimeBacksOffWhenPendingInstallationLeaseIsOwned(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	lease, err := supervisor.AcquireLease(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()

	op := supervisor.Operation{
		Legacy:   true,
		DeviceID: "dev-1",
		Phase:    "switching",
		Input: domain.WorkerReplacement{
			ID:              "handoff-1",
			Policy:          "when-idle",
			ExpectedBuildID: "build-a",
			BuildID:         "build-a",
			RuntimeHandoff:  true,
		},
	}
	if err := supervisor.SaveLegacy(dir, op); err != nil {
		t.Fatal(err)
	}
	if err := supervisor.InstallationHandoff(dir, supervisor.LegacyInstall{Operation: op, Lease: lease}); err != nil {
		t.Fatal(err)
	}

	// Because lease is still held and ExecutionRegistration is empty, StartExecutionRuntime
	// must back off cleanly instead of attempting to spawn a competing Runtime.
	if err := StartExecutionRuntime(t.Context(), dir); err != nil {
		t.Fatalf("StartExecutionRuntime did not back off while handoff lease was owned: %v", err)
	}
}

