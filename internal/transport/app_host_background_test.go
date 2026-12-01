package transport

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"shioji/internal/domain"
	"shioji/internal/supervisor"
	"strings"
	"testing"
)

func buildStatefulServiceHelper(t *testing.T, outPath, stateFile string, requireBackgroundFlag bool) {
	t.Helper()
	src := filepath.Join(t.TempDir(), "helper.go")
	code := `package main
import ("fmt"; "os"; "strings")
func main() {
	args := os.Args[1:]
	if ` + boolLiteral(requireBackgroundFlag) + ` {
		if len(args) < 3 || args[0] != "--background-service" {
			fmt.Fprintln(os.Stderr, "missing --background-service")
			os.Exit(2)
		}
		args = args[1:]
	}
	if len(args) != 2 || args[0] != "--action" {
		fmt.Fprintln(os.Stderr, "bad args:", args)
		os.Exit(2)
	}
	action := args[1]
	statePath := ` + quoteGoString(stateFile) + `
	raw, _ := os.ReadFile(statePath)
	state := strings.TrimSpace(string(raw))
	if state == "" {
		state = "notFound"
	}
	switch action {
	case "status":
	case "register":
		state = "enabled"
		_ = os.WriteFile(statePath, []byte(state), 0600)
	case "unregister":
		state = "notRegistered"
		_ = os.WriteFile(statePath, []byte(state), 0600)
	default:
		os.Exit(2)
	}
	fmt.Printf("{\"format\":1,\"state\":%q}\n", state)
}
`
	if err := os.WriteFile(src, []byte(code), 0600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("go", "build", "-o", outPath, src).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
}

func boolLiteral(v bool) string {
	if v {
		return "true"
	}
	return "false"
}

func quoteGoString(s string) string {
	return `"` + strings.ReplaceAll(strings.ReplaceAll(s, `\`, `\\`), `"`, `\"`) + `"`
}

func createFakeAppHost(t *testing.T, bundlePath, stateFile string) {
	t.Helper()
	macos := filepath.Join(bundlePath, "Contents", "MacOS")
	agents := filepath.Join(bundlePath, "Contents", "Library", "LaunchAgents")
	if err := os.MkdirAll(macos, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(agents, 0755); err != nil {
		t.Fatal(err)
	}
	buildStatefulServiceHelper(t, filepath.Join(macos, "shioji"), stateFile, true)
	buildStatefulServiceHelper(t, filepath.Join(macos, "shioji-runtime"), stateFile, false)
	if out, err := exec.Command("/usr/bin/codesign", "--force", "--sign", "-", filepath.Join(macos, "shioji-runtime")).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	info := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>dev.shioji.app</string>
<key>CFBundleExecutable</key><string>shioji</string>
<key>CFBundlePackageType</key><string>APPL</string>
<key>CFBundleVersion</key><string>1</string>
</dict></plist>`
	if err := os.WriteFile(filepath.Join(bundlePath, "Contents", "Info.plist"), []byte(info), 0644); err != nil {
		t.Fatal(err)
	}
	plist := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>Label</key><string>dev.shioji.app.agent</string>
<key>BundleProgram</key><string>Contents/MacOS/shioji-runtime</string>
<key>ProgramArguments</key><array><string>shioji-runtime</string><string>--serve</string></array>
<key>ProcessType</key><string>Interactive</string>
</dict></plist>`
	if err := os.WriteFile(filepath.Join(agents, "dev.shioji.app.agent.plist"), []byte(plist), 0644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("/usr/bin/codesign", "--force", "--sign", "-", bundlePath).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
}

func createFakeLegacyRuntime(t *testing.T, bundlePath, stateFile string) {
	t.Helper()
	macos := filepath.Join(bundlePath, "Contents", "MacOS")
	if err := os.MkdirAll(macos, 0755); err != nil {
		t.Fatal(err)
	}
	buildStatefulServiceHelper(t, filepath.Join(macos, "shioji-runtime"), stateFile, false)
	info := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>dev.shioji.runtime</string>
<key>CFBundleExecutable</key><string>shioji-runtime</string>
<key>CFBundlePackageType</key><string>APPL</string>
<key>CFBundleVersion</key><string>1</string>
</dict></plist>`
	if err := os.WriteFile(filepath.Join(bundlePath, "Contents", "Info.plist"), []byte(info), 0644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("/usr/bin/codesign", "--force", "--sign", "-", bundlePath).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
}

func TestAppHostRejectsTransientPaths(t *testing.T) {
	if !isTransientAppPath("/Volumes/Shioji/Shioji.app") {
		t.Fatal("mounted volume app was not rejected")
	}
	if !isTransientAppPath("/private/var/folders/xx/yy/T/AppTranslocation/1234/d/Shioji.app") {
		t.Fatal("translocated app was not rejected")
	}
	if isTransientAppPath("/Applications/Shioji.app") {
		t.Fatal("standard /Applications app was rejected")
	}
}

func TestLocalAppHostMigratesLegacyRuntimeOnRegisterAndUnregister(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	prevSearch := appHostSearchDirs
	appHostSearchDirs = nil
	t.Cleanup(func() { appHostSearchDirs = prevSearch })

	workerDir := filepath.Join(home, "Library", "Application Support", "Shioji", "worker")
	appHost := filepath.Join(home, "Applications", "Shioji.app")
	legacyHost := filepath.Join(home, "Library", "Application Support", "Shioji", "Runtime", "Shioji Runtime.app")
	appStateFile := filepath.Join(home, "app.state")
	legacyStateFile := filepath.Join(home, "legacy.state")
	if err := os.WriteFile(legacyStateFile, []byte("enabled"), 0600); err != nil {
		t.Fatal(err)
	}
	createFakeAppHost(t, appHost, appStateFile)
	createFakeLegacyRuntime(t, legacyHost, legacyStateFile)

	ctx := context.Background()
	status, err := RuntimeService(ctx, workerDir, "", false)
	if err != nil || status.State != "enabled" {
		t.Fatalf("status should reflect active legacy runtime: %+v, %v", status, err)
	}
	if !HasLegacyOnlyRuntimeRegistration(ctx, workerDir, "") {
		t.Fatal("expected legacy-only registration to be detected")
	}

	reg, err := RuntimeService(ctx, workerDir, "", true)
	if err != nil || reg.State != "enabled" {
		t.Fatalf("register should migrate to Shioji.app: %+v, %v", reg, err)
	}
	if got, _ := os.ReadFile(legacyStateFile); strings.TrimSpace(string(got)) != "notRegistered" {
		t.Fatalf("legacy runtime was not unregistered before app registration: %q", string(got))
	}
	if got, _ := os.ReadFile(appStateFile); strings.TrimSpace(string(got)) != "enabled" {
		t.Fatalf("Shioji.app was not registered: %q", string(got))
	}
	if HasLegacyOnlyRuntimeRegistration(ctx, workerDir, "") {
		t.Fatal("legacy-only flag should be false after migration")
	}

	unreg, err := DisableRuntimeService(ctx, workerDir, "")
	if err != nil || unreg.State != "notRegistered" {
		t.Fatalf("unregister failed: %+v, %v", unreg, err)
	}
	if got, _ := os.ReadFile(appStateFile); strings.TrimSpace(string(got)) != "notRegistered" {
		t.Fatalf("Shioji.app was not unregistered: %q", string(got))
	}
	status, err = RuntimeService(ctx, workerDir, "", false)
	if err != nil || status.State != "notRegistered" {
		t.Fatalf("status after unregister should be notRegistered: %+v, %v", status, err)
	}
}

func TestRemoteRuntimeRegistrationPrefersAppHostAndMigratesLegacy(t *testing.T) {
	home := t.TempDir()
	appHost := filepath.Join(home, "Applications", "Shioji.app")
	legacyHost := filepath.Join(home, "Library", "Application Support", "Shioji", "Runtime", "Shioji Runtime.app")
	appStateFile := filepath.Join(home, "app.state")
	legacyStateFile := filepath.Join(home, "legacy.state")
	if err := os.WriteFile(legacyStateFile, []byte("enabled"), 0600); err != nil {
		t.Fatal(err)
	}
	createFakeAppHost(t, appHost, appStateFile)
	createFakeLegacyRuntime(t, legacyHost, legacyStateFile)

	opened := 0
	remote := RemoteWorker{
		TeamID: "not set",
		Run: func(ctx context.Context, command string, in io.Reader, out, stderr io.Writer) (int, error) {
			cmd := exec.CommandContext(ctx, "/bin/sh", "-c", command)
			cmd.Env = append(cmd.Environ(), "HOME="+home)
			cmd.Stdin, cmd.Stdout, cmd.Stderr = in, out, stderr
			err := cmd.Run()
			return cmd.ProcessState.ExitCode(), err
		},
	}
	artifact := func(ctx context.Context) (io.ReadCloser, string, error) {
		opened++
		return nil, "", os.ErrInvalid
	}

	status, err := remote.RuntimeRegistration(context.Background(), "status", artifact)
	if err != nil || status.State != "enabled" || opened != 0 {
		t.Fatalf("remote status failed: %+v, %v, opened=%d", status, err, opened)
	}
	reg, err := remote.RuntimeRegistration(context.Background(), "register", artifact)
	if err != nil || reg.State != "enabled" || opened != 0 {
		t.Fatalf("remote register did not migrate via Shioji.app: %+v, %v, opened=%d", reg, err, opened)
	}
	if got, _ := os.ReadFile(legacyStateFile); strings.TrimSpace(string(got)) != "notRegistered" {
		t.Fatalf("remote legacy runtime remained registered: %q", string(got))
	}
	if got, _ := os.ReadFile(appStateFile); strings.TrimSpace(string(got)) != "enabled" {
		t.Fatalf("remote Shioji.app was not registered: %q", string(got))
	}
	unreg, err := remote.RuntimeRegistration(context.Background(), "unregister", artifact)
	if err != nil || unreg.State != "notRegistered" || opened != 0 {
		t.Fatalf("remote unregister failed: %+v, %v, opened=%d", unreg, err, opened)
	}
}

func TestCompleteAppHostExecutionRegistrationMigratesLegacy(t *testing.T) {
	home := t.TempDir()
	workerDir := filepath.Join(home, "Library", "Application Support", "Shioji", "worker")
	if err := os.MkdirAll(workerDir, 0700); err != nil {
		t.Fatal(err)
	}
	appHost := filepath.Join(home, "Applications", "Shioji.app")
	legacyHost := filepath.Join(home, "Library", "Application Support", "Shioji", "Runtime", "Shioji Runtime.app")
	appStateFile := filepath.Join(home, "app.state")
	legacyStateFile := filepath.Join(home, "legacy.state")
	if err := os.WriteFile(legacyStateFile, []byte("enabled"), 0600); err != nil {
		t.Fatal(err)
	}
	createFakeAppHost(t, appHost, appStateFile)
	createFakeLegacyRuntime(t, legacyHost, legacyStateFile)

	op := &supervisor.Operation{
		Legacy:                true,
		DeviceID:              "dev-1",
		Input:                 domain.WorkerReplacement{ID: "op-1", BuildID: "build-next", RuntimeHandoff: true},
		ExecutionRegistration: supervisor.RefreshExecutionRegistration,
	}
	if err := completeAppHostExecutionRegistration(context.Background(), workerDir, appHost, op); err != nil {
		t.Fatalf("completeAppHostExecutionRegistration failed: %v", err)
	}
	if op.ExecutionRegistration != supervisor.ExecutionRegistrationEnabled {
		t.Fatalf("unexpected registration phase: %q", op.ExecutionRegistration)
	}
	if got, _ := os.ReadFile(legacyStateFile); strings.TrimSpace(string(got)) != "notRegistered" {
		t.Fatalf("legacy runtime was not unregistered during handoff: %q", string(got))
	}
	if got, _ := os.ReadFile(appStateFile); strings.TrimSpace(string(got)) != "enabled" {
		t.Fatalf("Shioji.app was not registered during handoff: %q", string(got))
	}
}
