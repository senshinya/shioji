//go:build darwin

package mygo

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/internal/update"
)

func TestMain(m *testing.M) {
	if IsUpdateHelper(os.Args[1:]) {
		if err := RunUpdateHelper(os.Args[2:]); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestUpdateValidationRejectsBeforeStaging(t *testing.T) {
	root := t.TempDir()
	bundle := filepath.Join(root, "new", "Shioji.app")
	os.MkdirAll(bundle, 0755)
	os.WriteFile(filepath.Join(bundle, "candidate"), []byte("new"), 0644)
	var archive bytes.Buffer
	if err := update.WriteArchive(&archive, filepath.Dir(bundle), []string{"Shioji.app"}); err != nil {
		t.Fatal(err)
	}
	pub, key, _ := ed25519.GenerateKey(rand.Reader)
	digest := sha256.Sum256(archive.Bytes())
	file := update.File{App: packageIdentifier, Kind: "archive", Target: updateTarget(), Version: "1.2.3"}
	m := update.Manifest{Version: "1.2.3", URL: "archive", Size: int64(archive.Len()), Signature2: update.SignFile(key, file, digest[:])}
	target := filepath.Join(root, "Shioji.app")
	os.Mkdir(target, 0755)
	os.WriteFile(filepath.Join(target, "original"), []byte("old"), 0644)
	called := false
	Updater.SetValidator(func(ctx context.Context, candidate, version string) error {
		called = true
		if version != "1.2.3" || filepath.Base(candidate) != "Shioji.app" {
			t.Fatalf("wrong candidate: %s %s", candidate, version)
		}
		if _, err := os.Stat(filepath.Join(candidate, "candidate")); err != nil {
			t.Fatal(err)
		}
		return errors.New("wrong signing identity")
	})
	defer Updater.SetValidator(nil)
	get := func(context.Context, string) (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(archive.Bytes())), nil
	}
	err := installUpdate(context.Background(), get, m, base64.StdEncoding.EncodeToString(pub), "1.0.0", target, nil)
	if err == nil || !called {
		t.Fatal("candidate bypassed validation", err)
	}
	if data, _ := os.ReadFile(filepath.Join(target, "original")); string(data) != "old" {
		t.Fatal("running app was changed")
	}
	if pendingUpdate.Load() != nil {
		t.Fatal("rejected update was staged")
	}
	left, _ := filepath.Glob(filepath.Join(root, ".Shioji.app.update-*"))
	if len(left) != 0 {
		t.Fatal("rejected update left staging files", left)
	}
	called = false
	m.Signature2 = base64.StdEncoding.EncodeToString(make([]byte, ed25519.SignatureSize))
	if err := installUpdate(context.Background(), get, m, base64.StdEncoding.EncodeToString(pub), "1.0.0", target, nil); err == nil || called {
		t.Fatal("unsigned archive reached validation")
	}
}

func TestUpdateDownloadRejectsInsecureRedirect(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://0.0.0.0:1/archive", http.StatusFound)
	}))
	defer server.Close()
	body, err := httpGet(context.Background(), server.URL)
	if body != nil {
		body.Close()
	}
	if err == nil || !strings.Contains(err.Error(), "HTTPS") {
		t.Fatal("update followed an insecure redirect", err)
	}
}

func TestAcceptedBundleWaitsForAppExitThenReplacesOnlyItsTarget(t *testing.T) {
	root := t.TempDir()
	bundle := filepath.Join(root, "new", "Shioji.app")
	os.MkdirAll(bundle, 0755)
	os.WriteFile(filepath.Join(bundle, "candidate"), []byte("new"), 0644)
	var archive bytes.Buffer
	if err := update.WriteArchive(&archive, filepath.Dir(bundle), []string{"Shioji.app"}); err != nil {
		t.Fatal(err)
	}
	pub, key, _ := ed25519.GenerateKey(rand.Reader)
	digest := sha256.Sum256(archive.Bytes())
	file := update.File{App: packageIdentifier, Kind: "archive", Target: updateTarget(), Version: "1.2.3"}
	m := update.Manifest{Version: "1.2.3", URL: "archive", Size: int64(archive.Len()), Signature2: update.SignFile(key, file, digest[:])}
	target := filepath.Join(root, "Shioji.app")
	os.Mkdir(target, 0755)
	os.WriteFile(filepath.Join(target, "original"), []byte("old"), 0644)
	other := filepath.Join(root, "worker-running")
	os.WriteFile(other, []byte("untouched"), 0644)
	// Stand in for an App PID. Never terminate or relaunch the real GUI.
	process := exec.Command("/bin/sleep", "60")
	if err := process.Start(); err != nil {
		t.Fatal(err)
	}
	defer process.Process.Kill()
	oldPID := appPid
	appPid = process.Process.Pid
	defer func() { appPid = oldPID }()
	Updater.SetValidator(func(context.Context, string, string) error { return nil })
	defer Updater.SetValidator(nil)
	get := func(context.Context, string) (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(archive.Bytes())), nil
	}
	if err := installUpdate(context.Background(), get, m, base64.StdEncoding.EncodeToString(pub), "1.0.0", target, nil); err != nil {
		t.Fatal(err)
	}
	staged := pendingUpdate.Load()
	if staged == nil {
		t.Fatal("valid update was not staged")
	}
	defer func() { staged.helper.Process.Kill(); pendingUpdate.Store(nil) }()
	if data, _ := os.ReadFile(filepath.Join(target, "original")); string(data) != "old" {
		t.Fatal("app replaced before exit")
	}
	process.Process.Kill()
	process.Wait()
	done := make(chan error, 1)
	go func() { done <- staged.helper.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Minute):
		t.Fatal("staging helper did not finish")
	}
	if data, _ := os.ReadFile(filepath.Join(target, "candidate")); string(data) != "new" {
		t.Fatal("verified update not installed after exit")
	}
	if data, _ := os.ReadFile(other); string(data) != "untouched" {
		t.Fatal("update changed unrelated worker state")
	}
}

func makeSignedSleepExecutable(t *testing.T, dst string) {
	t.Helper()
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

func TestUpdaterRetainsOldBundleWhileRuntimeIsRunningThenCleansAfterExit(t *testing.T) {
	root := t.TempDir()
	bundle := filepath.Join(root, "new", "Shioji.app")
	if err := os.MkdirAll(filepath.Join(bundle, "Contents", "MacOS"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bundle, "candidate"), []byte("new"), 0644); err != nil {
		t.Fatal(err)
	}
	var archive bytes.Buffer
	if err := update.WriteArchive(&archive, filepath.Dir(bundle), []string{"Shioji.app"}); err != nil {
		t.Fatal(err)
	}
	pub, key, _ := ed25519.GenerateKey(rand.Reader)
	digest := sha256.Sum256(archive.Bytes())
	file := update.File{App: packageIdentifier, Kind: "archive", Target: updateTarget(), Version: "1.2.4"}
	m := update.Manifest{Version: "1.2.4", URL: "archive", Size: int64(archive.Len()), Signature2: update.SignFile(key, file, digest[:])}

	target := filepath.Join(root, "Shioji.app")
	oldRuntime := filepath.Join(target, "Contents", "MacOS", "shioji-runtime")
	makeSignedSleepExecutable(t, oldRuntime)

	runtimeProc := exec.Command(oldRuntime, "60")
	if err := runtimeProc.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if runtimeProc.Process != nil {
			_ = runtimeProc.Process.Kill()
			_ = runtimeProc.Wait()
		}
	}()

	guiProc := exec.Command("/bin/sleep", "60")
	if err := guiProc.Start(); err != nil {
		t.Fatal(err)
	}
	defer guiProc.Process.Kill()
	oldPID := appPid
	appPid = guiProc.Process.Pid
	defer func() { appPid = oldPID }()
	Updater.SetValidator(func(context.Context, string, string) error { return nil })
	defer Updater.SetValidator(nil)
	get := func(context.Context, string) (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(archive.Bytes())), nil
	}
	if err := installUpdate(context.Background(), get, m, base64.StdEncoding.EncodeToString(pub), "1.0.0", target, nil); err != nil {
		t.Fatal(err)
	}
	staged := pendingUpdate.Load()
	if staged == nil {
		t.Fatal("valid update was not staged")
	}
	defer func() { staged.helper.Process.Kill(); pendingUpdate.Store(nil) }()

	// Exit the GUI while the background Runtime from the old bundle stays alive.
	_ = guiProc.Process.Kill()
	_ = guiProc.Wait()

	// The new Shioji.app must be swapped in promptly without waiting for Runtime exit.
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if data, err := os.ReadFile(filepath.Join(target, "candidate")); err == nil && string(data) == "new" {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if data, err := os.ReadFile(filepath.Join(target, "candidate")); err != nil || string(data) != "new" {
		t.Fatalf("new app bundle was not installed promptly while runtime ran: %q %v", data, err)
	}

	// Give the helper script time to reach the lsof wait loop, then verify the old
	// bundle is still preserved on disk and proc_pidpath still resolves cleanly.
	time.Sleep(300 * time.Millisecond)
	retainedRuntime := filepath.Join(staged.work, "old.app", "Contents", "MacOS", "shioji-runtime")
	if _, err := os.Stat(retainedRuntime); err != nil {
		t.Fatalf("old runtime executable was unlinked while still running: %v", err)
	}
	livePath, ok := darwinPIDPath(int32(runtimeProc.Process.Pid))
	if !ok {
		t.Fatal("proc_pidpath failed for running old runtime (would break macOS TCC)")
	}
	expectedResolved := retainedRuntime
	if r, err := filepath.EvalSymlinks(expectedResolved); err == nil {
		expectedResolved = r
	}
	if filepath.Clean(livePath) != filepath.Clean(expectedResolved) {
		t.Fatalf("proc_pidpath = %q, want %q", livePath, expectedResolved)
	}

	// Once the old Runtime exits, the helper script must remove the retained directory.
	_ = runtimeProc.Process.Kill()
	_ = runtimeProc.Wait()
	runtimeProc.Process = nil

	done := make(chan error, 1)
	go func() { done <- staged.helper.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("staging helper did not clean up after old runtime exited")
	}
	if _, err := os.Stat(staged.work); !os.IsNotExist(err) {
		t.Fatalf("retained work directory still exists after runtime exit: %v", err)
	}
}

func TestCleanDarwinUpdateLeftoversSkipsActiveAndRemovesOrphanedOldBundle(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "Shioji.app")

	activeWork := filepath.Join(root, ".Shioji.app.update-active")
	activeRuntime := filepath.Join(activeWork, "old.app", "Contents", "MacOS", "shioji-runtime")
	makeSignedSleepExecutable(t, activeRuntime)
	proc := exec.Command(activeRuntime, "60")
	if err := proc.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if proc.Process != nil {
			_ = proc.Process.Kill()
			_ = proc.Wait()
		}
	}()

	orphanWork := filepath.Join(root, ".Shioji.app.update-orphan")
	orphanRuntime := filepath.Join(orphanWork, "old.app", "Contents", "MacOS", "shioji-runtime")
	makeSignedSleepExecutable(t, orphanRuntime)

	stagingWork := filepath.Join(root, ".Shioji.app.update-staging")
	if err := os.MkdirAll(filepath.Join(stagingWork, "old.app"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(stagingWork, "app"), 0755); err != nil {
		t.Fatal(err)
	}

	cleanDarwinUpdateLeftoversFor(target)

	if _, err := os.Stat(activeWork); err != nil {
		t.Fatalf("cleanup removed active retained bundle: %v", err)
	}
	if _, err := os.Stat(orphanWork); !os.IsNotExist(err) {
		t.Fatalf("cleanup left orphaned idle bundle behind: %v", err)
	}
	if _, err := os.Stat(stagingWork); err != nil {
		t.Fatalf("cleanup removed in-progress staging directory: %v", err)
	}

	_ = proc.Process.Kill()
	_ = proc.Wait()
	proc.Process = nil

	cleanDarwinUpdateLeftoversFor(target)
	if _, err := os.Stat(activeWork); !os.IsNotExist(err) {
		t.Fatalf("cleanup did not remove previously active bundle after exit: %v", err)
	}
}

func TestDarwinStagingUsesCacheOutsideTargetDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	root := t.TempDir()
	target := filepath.Join(root, "Shioji.app")
	if err := os.MkdirAll(filepath.Join(target, "Contents"), 0o755); err != nil {
		t.Fatal(err)
	}
	plist := `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>dev.shioji.app</string>
<key>CFBundleExecutable</key><string>shioji</string>
</dict></plist>`
	if err := os.WriteFile(filepath.Join(target, "Contents", "Info.plist"), []byte(plist), 0o644); err != nil {
		t.Fatal(err)
	}
	staging := darwinStagingParent(target)
	want := filepath.Join(home, "Library", "Caches", "dev.shioji.app", "updates")
	if filepath.Clean(staging) != filepath.Clean(want) {
		t.Fatalf("darwinStagingParent = %q, want %q", staging, want)
	}
}

func TestNativeUpdateHelperAtomicSwapAndRetainedCleanup(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	root := t.TempDir()
	bundle := filepath.Join(root, "new", "Shioji.app")
	if err := os.MkdirAll(filepath.Join(bundle, "Contents", "MacOS"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bundle, "candidate"), []byte("new-atomic"), 0o644); err != nil {
		t.Fatal(err)
	}
	var archive bytes.Buffer
	if err := update.WriteArchive(&archive, filepath.Dir(bundle), []string{"Shioji.app"}); err != nil {
		t.Fatal(err)
	}
	pub, key, _ := ed25519.GenerateKey(rand.Reader)
	digest := sha256.Sum256(archive.Bytes())
	file := update.File{App: packageIdentifier, Kind: "archive", Target: updateTarget(), Version: "2.0.0"}
	m := update.Manifest{Version: "2.0.0", URL: "archive", Size: int64(archive.Len()), Signature2: update.SignFile(key, file, digest[:])}

	target := filepath.Join(root, "Shioji.app")
	oldRuntime := filepath.Join(target, "Contents", "MacOS", "shioji")
	makeSignedSleepExecutable(t, oldRuntime)

	runtimeProc := exec.Command(oldRuntime, "60")
	if err := runtimeProc.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if runtimeProc.Process != nil {
			_ = runtimeProc.Process.Kill()
			_ = runtimeProc.Wait()
		}
	}()

	guiProc := exec.Command("/bin/sleep", "60")
	if err := guiProc.Start(); err != nil {
		t.Fatal(err)
	}
	defer guiProc.Process.Kill()

	oldPID := appPid
	appPid = guiProc.Process.Pid
	defer func() { appPid = oldPID }()

	// Point the native update helper at the test binary (handled in TestMain).
	testExe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	prevOverride := updateHelperExeOverride
	updateHelperExeOverride = testExe
	defer func() { updateHelperExeOverride = prevOverride }()

	// An earlier download is still waiting for this same GUI to exit.
	earlierWork := filepath.Join(root, "earlier")
	earlierDir := filepath.Join(earlierWork, "app")
	if err := os.MkdirAll(filepath.Join(earlierDir, "Shioji.app"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := stageBundle(earlierWork, earlierDir, target, "1.9.0"); err != nil {
		t.Fatal(err)
	}
	earlier := pendingUpdate.Load()
	defer func() {
		if p := pendingUpdate.Swap(nil); p != nil {
			_ = p.helper.Process.Kill()
		}
	}()

	get := func(context.Context, string) (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(archive.Bytes())), nil
	}
	install := func() error {
		return installUpdate(context.Background(), get, m, base64.StdEncoding.EncodeToString(pub), "1.0.0", target, nil)
	}
	rejected := errors.New("invalid candidate")
	Updater.SetValidator(func(context.Context, string, string) error { return rejected })
	defer Updater.SetValidator(nil)
	if err := install(); !errors.Is(err, rejected) || pendingUpdate.Load() != earlier {
		t.Fatal("failed validation displaced the earlier update", err)
	}
	if _, err := os.Stat(earlier.bundle); err != nil {
		t.Fatal(err)
	}

	Updater.SetValidator(func(context.Context, string, string) error { return nil })
	if err := install(); err != nil {
		t.Fatal(err)
	}
	staged := pendingUpdate.Load()
	if staged == nil || staged == earlier || earlier.helper.ProcessState == nil {
		t.Fatal("new update did not replace the earlier helper")
	}
	if _, err := os.Stat(earlier.work); !os.IsNotExist(err) {
		t.Fatal("superseded staging directory was not removed", err)
	}

	// Confirm staging happened in Cache, not alongside target.
	if filepath.Dir(staged.work) == root {
		t.Fatalf("staging directory should be outside target dir, got %s", staged.work)
	}
	if left, _ := filepath.Glob(filepath.Join(root, ".Shioji.app.update-*")); len(left) != 0 {
		t.Fatalf("unexpected staging entries next to target: %v", left)
	}

	// Continuously probe target existence during the swap to verify RENAME_SWAP leaves zero disappearance window.
	stopProbe := make(chan struct{})
	probeDone := make(chan bool, 1)
	go func() {
		missing := false
		for {
			select {
			case <-stopProbe:
				probeDone <- missing
				return
			default:
				if _, err := os.Lstat(target); err != nil {
					missing = true
				}
			}
		}
	}()

	_ = guiProc.Process.Kill()
	_ = guiProc.Wait()

	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if data, err := os.ReadFile(filepath.Join(target, "candidate")); err == nil && string(data) == "new-atomic" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	close(stopProbe)
	if <-probeDone {
		t.Fatal("target bundle disappeared during atomic RENAME_SWAP")
	}
	if data, err := os.ReadFile(filepath.Join(target, "candidate")); err != nil || string(data) != "new-atomic" {
		t.Fatalf("new app bundle not installed via native helper: %q %v", data, err)
	}

	// Old bundle must remain intact in Cache while background process runs.
	time.Sleep(250 * time.Millisecond)
	retainedExe := filepath.Join(staged.work, "old.app", "Contents", "MacOS", "shioji")
	if _, err := os.Stat(retainedExe); err != nil {
		t.Fatalf("old executable unlinked while still running: %v", err)
	}
	livePath, ok := darwinPIDPath(int32(runtimeProc.Process.Pid))
	if !ok {
		t.Fatal("proc_pidpath failed for running old process")
	}
	expectedResolved := retainedExe
	if r, err := filepath.EvalSymlinks(expectedResolved); err == nil {
		expectedResolved = r
	}
	if filepath.Clean(livePath) != filepath.Clean(expectedResolved) {
		t.Fatalf("proc_pidpath = %q, want %q", livePath, expectedResolved)
	}

	// Once old process exits, helper cleans up staging work dir.
	_ = runtimeProc.Process.Kill()
	_ = runtimeProc.Wait()
	runtimeProc.Process = nil

	done := make(chan error, 1)
	go func() { done <- staged.helper.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("native update helper did not clean up after old process exited")
	}
	if _, err := os.Stat(staged.work); !os.IsNotExist(err) {
		t.Fatalf("retained work directory still exists after exit: %v", err)
	}
}

func TestCleanDarwinUpdateLeftoversCleansBothCacheAndLegacyTargetDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	root := t.TempDir()
	target := filepath.Join(root, "Shioji.app")

	cacheDir := darwinStagingParent(target)
	cacheOrphan := filepath.Join(cacheDir, ".Shioji.app.update-cache-orphan")
	makeSignedSleepExecutable(t, filepath.Join(cacheOrphan, "old.app", "Contents", "MacOS", "shioji"))

	legacyOrphan := filepath.Join(root, ".Shioji.app.update-legacy-orphan")
	makeSignedSleepExecutable(t, filepath.Join(legacyOrphan, "old.app", "Contents", "MacOS", "shioji-runtime"))

	cleanDarwinUpdateLeftoversFor(target)

	if _, err := os.Stat(cacheOrphan); !os.IsNotExist(err) {
		t.Fatalf("cache orphan not cleaned: %v", err)
	}
	if _, err := os.Stat(legacyOrphan); !os.IsNotExist(err) {
		t.Fatalf("legacy target-dir orphan not cleaned: %v", err)
	}
}
