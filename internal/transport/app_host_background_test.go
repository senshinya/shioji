package transport

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"shioji/internal/domain"
	"shioji/internal/runtimebuild"
	"shioji/internal/supervisor"
	"shioji/internal/tailnet"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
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

func TestRuntimeHandoffRecognizesPreviousAppExecutionAgent(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	search := appHostSearchDirs
	appHostSearchDirs = nil
	t.Cleanup(func() { appHostSearchDirs = search })
	workerDir := filepath.Join(home, "Library", "Application Support", "Shioji", "worker")
	bundle := filepath.Join(home, "Applications", "Shioji.app")
	oldState := filepath.Join(home, "old-execution.state")
	if err := os.WriteFile(oldState, []byte("enabled"), 0600); err != nil {
		t.Fatal(err)
	}
	createFakeSingleBinaryAppHost(t, bundle, oldState, filepath.Join(home, "network.state"))
	addCurrentExecutionAgent(t, bundle)
	worker := filepath.Join(bundle, "Contents", "MacOS", "shioji")
	if !HasLegacyOnlyRuntimeRegistration(context.Background(), workerDir, worker) {
		t.Fatal("the enabled previous app agent must trigger a registration handoff")
	}

	// A v0.11.5 installation recorded no registration refresh. Resume the
	// same operation and stop at the new agent's real approval boundary.
	if err := os.WriteFile(oldState+".current", []byte("requiresApproval"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	lease, err := supervisor.AcquireLease(workerDir)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()
	input := domain.WorkerReplacement{ID: "already-installing", BuildID: "build-next", Policy: "when-idle", RuntimeHandoff: true}
	op, err := supervisor.AcceptLegacy(workerDir, input, "test-device")
	if err != nil {
		t.Fatal(err)
	}
	op.Phase = "switching"
	if err := supervisor.InstallationHandoff(workerDir, supervisor.LegacyInstall{Operation: op, Lease: lease}); err != nil {
		t.Fatal(err)
	}
	if err := lease.Close(); err != nil {
		t.Fatal(err)
	}
	if err := StartExecutionRuntime(ctx, workerDir); err == nil || !strings.Contains(err.Error(), "允许 Shioji 执行服务") {
		t.Fatalf("resuming a previous installation must surface approval: %v", err)
	}
	op, pending, err := supervisor.PendingInstallation(workerDir)
	if err != nil || !pending || op.Input != input || op.ExecutionRegistration != supervisor.RefreshExecutionRegistration {
		t.Fatalf("original installation was not made resumable: %+v, pending=%t, err=%v", op, pending, err)
	}
	if got, err := os.ReadFile(oldState); err != nil || string(got) != "enabled" {
		t.Fatalf("previous agent registration changed before approval: %q, %v", got, err)
	}
}

func TestRemoteWorkerUpgradePreflightUsesInstalledAppAgent(t *testing.T) {
	for _, tc := range []struct{ name, plist, program string }{
		{"older helper", "dev.shioji.app.agent.plist", "shioji-runtime"},
		{"v0.11.5 app", "dev.shioji.app.agent.plist", "shioji"},
		{"updated app", "dev.shioji.app.execution.plist", "shioji"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			search := appHostSearchDirs
			appHostSearchDirs = nil
			t.Cleanup(func() { appHostSearchDirs = search })
			support := filepath.Join(home, "Library", "Application Support", "Shioji")
			workerDir := filepath.Join(support, "worker")
			bundle := filepath.Join(home, "Applications", "Shioji.app")
			state := filepath.Join(home, "execution.state")
			if tc.program == "shioji-runtime" {
				createFakeAppHost(t, bundle, state)
			} else {
				createFakeSingleBinaryAppHost(t, bundle, state, filepath.Join(home, "network.state"))
			}
			if tc.plist == "dev.shioji.app.execution.plist" {
				addCurrentExecutionAgent(t, bundle)
				if err := os.WriteFile(state+".current", []byte("enabled"), 0600); err != nil {
					t.Fatal(err)
				}
			} else if err := os.WriteFile(state, []byte("enabled"), 0600); err != nil {
				t.Fatal(err)
			}

			// This is the preflight invoked by the detached installer on the
			// execution Mac. There is no standalone runtime artifact on disk.
			if err := CheckInstallationRuntime(t.Context(), workerDir, strings.Repeat("a", 64)); err != nil {
				t.Fatal(err)
			}
			if plist := activeExecutionAgentPlist(t.Context(), workerDir, ""); plist != tc.plist {
				t.Fatalf("worker upgrade would start %q, want %q", plist, tc.plist)
			}
			if program := filepath.Base(appHostExecutionBinary(bundle)); program != tc.program {
				t.Fatalf("app execution entry = %q, want %q", program, tc.program)
			}
			if _, err := os.Stat(filepath.Join(support, "Runtime")); !os.IsNotExist(err) {
				t.Fatalf("app-managed upgrade created a standalone Runtime: %v", err)
			}
		})
	}
}

func addCurrentExecutionAgent(t *testing.T, bundle string) {
	t.Helper()
	agents := filepath.Join(bundle, "Contents", "Library", "LaunchAgents")
	plist, err := os.ReadFile(filepath.Join(agents, "dev.shioji.app.agent.plist"))
	if err != nil {
		t.Fatal(err)
	}
	updated := strings.ReplaceAll(string(plist), "dev.shioji.app.agent", "dev.shioji.app.execution")
	if err := os.WriteFile(filepath.Join(agents, "dev.shioji.app.execution.plist"), []byte(updated), 0644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("/usr/bin/codesign", "--force", "--sign", "-", bundle).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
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

func TestSingleBinaryAppHostVerificationAndNetworkSupport(t *testing.T) {
	root := t.TempDir()
	appHost := filepath.Join(root, "Shioji.app")
	macos := filepath.Join(appHost, "Contents", "MacOS")
	agents := filepath.Join(appHost, "Contents", "Library", "LaunchAgents")
	if err := os.MkdirAll(macos, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(agents, 0755); err != nil {
		t.Fatal(err)
	}
	stateFile := filepath.Join(root, "app.state")
	buildStatefulServiceHelper(t, filepath.Join(macos, "shioji"), stateFile, true)

	info := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>dev.shioji.app</string>
<key>CFBundleExecutable</key><string>shioji</string>
<key>CFBundlePackageType</key><string>APPL</string>
<key>CFBundleVersion</key><string>1</string>
</dict></plist>`
	if err := os.WriteFile(filepath.Join(appHost, "Contents", "Info.plist"), []byte(info), 0644); err != nil {
		t.Fatal(err)
	}
	agentPlist := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>Label</key><string>dev.shioji.app.agent</string>
<key>BundleProgram</key><string>Contents/MacOS/shioji</string>
<key>ProgramArguments</key><array><string>shioji</string><string>--serve</string></array>
<key>ProcessType</key><string>Interactive</string>
</dict></plist>`
	if err := os.WriteFile(filepath.Join(agents, "dev.shioji.app.agent.plist"), []byte(agentPlist), 0644); err != nil {
		t.Fatal(err)
	}
	networkPlist := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>Label</key><string>dev.shioji.app.network</string>
<key>BundleProgram</key><string>Contents/MacOS/shioji</string>
<key>ProgramArguments</key><array><string>shioji</string><string>--network-serve</string></array>
<key>ProcessType</key><string>Background</string>
</dict></plist>`
	if err := os.WriteFile(filepath.Join(agents, "dev.shioji.app.network.plist"), []byte(networkPlist), 0644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("/usr/bin/codesign", "--force", "--sign", "-", appHost).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}

	ctx := context.Background()
	if err := verifyAppHostBundle(ctx, appHost, "", true); err != nil {
		t.Fatalf("single-binary Shioji.app failed verifyAppHostBundle: %v", err)
	}
	if err := verifyAppHostNetworkSupport(ctx, appHost); err != nil {
		t.Fatalf("single-binary Shioji.app failed verifyAppHostNetworkSupport: %v", err)
	}
	wantBin := filepath.Join(appHost, "Contents", "MacOS", "shioji")
	if got := appHostExecutionBinary(appHost); got != wantBin {
		t.Fatalf("appHostExecutionBinary = %q, want %q", got, wantBin)
	}
	if !isAppHostNetworkBinary(ctx, wantBin) {
		t.Fatal("isAppHostNetworkBinary returned false for verified single-binary Shioji.app")
	}

	// Verify upgraded Shioji.app binary whose digest no longer matches
	// network-host.json still parses via readNetworkHostSelectionRaw and passes
	// isAppHostNetworkBinary so auto-connect does not stall after an app update.
	netDir := filepath.Join(root, "tailnet")
	if err := os.MkdirAll(netDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(netDir, "network-host.json"), []byte(`{"Version":1,"Binary":`+quoteGoString(wantBin)+`,"Digest":"stale-old-digest"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := readNetworkHostSelection(netDir); err == nil {
		t.Fatal("expected strict digest check to detect stale digest")
	}
	rawSel, err := readNetworkHostSelectionRaw(netDir)
	if err != nil || rawSel.Binary != wantBin || !isAppHostNetworkBinary(ctx, rawSel.Binary) {
		t.Fatalf("upgraded Shioji.app selection was not accepted: sel=%+v err=%v", rawSel, err)
	}
}

func buildMultiPlistServiceHelper(t *testing.T, outPath, execStateFile, netStateFile string, requireBackgroundFlag bool) {
	t.Helper()
	src := filepath.Join(t.TempDir(), "multi_helper.go")
	code := `package main
import ("fmt"; "os"; "strings")
func main() {
	args := os.Args[1:]
	if len(args) > 0 && args[0] == "--network-describe" {
		fmt.Println("{\"Version\":1,\"Role\":\"network\"}")
		return
	}
	if len(args) > 0 && args[0] == "--network-preflight" {
		if p := os.Getenv("SHIOJI_TEST_APP_PREFLIGHT_READY"); p != "" {
			if _, err := os.Stat(p); err != nil {
				os.Exit(1)
			}
			fmt.Println("{\"Version\":1,\"Ready\":true}")
			return
		}
		os.Exit(1)
	}
	if ` + boolLiteral(requireBackgroundFlag) + ` {
		if len(args) < 3 || args[0] != "--background-service" {
			fmt.Fprintln(os.Stderr, "missing --background-service")
			os.Exit(2)
		}
		args = args[1:]
	}
	var action, plist string
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--action":
			if i+1 < len(args) {
				action = args[i+1]
				i++
			}
		case "--plist":
			if i+1 < len(args) {
				plist = args[i+1]
				i++
			}
		}
	}
	statePath := ` + quoteGoString(execStateFile) + `
	if strings.Contains(plist, "network") {
		statePath = ` + quoteGoString(netStateFile) + `
	}
	if plist == "dev.shioji.app.execution.plist" {
		statePath += ".current"
	} else if plist == "" && action == "status" {
		if raw, _ := os.ReadFile(statePath + ".current"); strings.TrimSpace(string(raw)) == "enabled" {
			statePath += ".current"
		}
	}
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

func createFakeSingleBinaryAppHost(t *testing.T, bundlePath, execStateFile, netStateFile string) {
	t.Helper()
	macos := filepath.Join(bundlePath, "Contents", "MacOS")
	agents := filepath.Join(bundlePath, "Contents", "Library", "LaunchAgents")
	if err := os.MkdirAll(macos, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(agents, 0755); err != nil {
		t.Fatal(err)
	}
	buildMultiPlistServiceHelper(t, filepath.Join(macos, "shioji"), execStateFile, netStateFile, true)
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
	agentPlist := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>Label</key><string>dev.shioji.app.agent</string>
<key>BundleProgram</key><string>Contents/MacOS/shioji</string>
<key>ProgramArguments</key><array><string>shioji</string><string>--serve</string></array>
<key>ProcessType</key><string>Interactive</string>
</dict></plist>`
	if err := os.WriteFile(filepath.Join(agents, "dev.shioji.app.agent.plist"), []byte(agentPlist), 0644); err != nil {
		t.Fatal(err)
	}
	networkPlist := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>Label</key><string>dev.shioji.app.network</string>
<key>BundleProgram</key><string>Contents/MacOS/shioji</string>
<key>ProgramArguments</key><array><string>shioji</string><string>--network-serve</string></array>
<key>ProcessType</key><string>Background</string>
</dict></plist>`
	if err := os.WriteFile(filepath.Join(agents, "dev.shioji.app.network.plist"), []byte(networkPlist), 0644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("/usr/bin/codesign", "--force", "--sign", "-", bundlePath).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
}

func TestCleanupLegacyAppRuntimesRemovesIdleLegacyBundlesAndMigratesIdleAgent(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	prevSearch := appHostSearchDirs
	appHostSearchDirs = nil
	t.Cleanup(func() { appHostSearchDirs = prevSearch })

	support := filepath.Join(home, "Library", "Application Support", "Shioji")
	workerDir := filepath.Join(support, "worker")
	networkDir := filepath.Join(support, "client", "tailnet")
	runtimeRoot := filepath.Join(support, "Runtime")
	if err := os.MkdirAll(workerDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(networkDir, 0700); err != nil {
		t.Fatal(err)
	}

	appExecState := filepath.Join(home, "app-exec.state")
	appNetState := filepath.Join(home, "app-net.state")
	legacyExecState := filepath.Join(home, "legacy-exec.state")
	legacyNetState := filepath.Join(home, "legacy-net.state")
	if err := os.WriteFile(legacyExecState, []byte("enabled"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(appNetState, []byte("enabled"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacyNetState, []byte("enabled"), 0600); err != nil {
		t.Fatal(err)
	}

	appHost := filepath.Join(home, "Applications", "Shioji.app")
	createFakeSingleBinaryAppHost(t, appHost, appExecState, appNetState)

	// Create idle legacy Runtime/Shioji Runtime.app supporting both execution and network plist queries.
	legacyHost := filepath.Join(runtimeRoot, runtimeBundleName)
	if err := os.MkdirAll(filepath.Join(legacyHost, "Contents", "MacOS"), 0755); err != nil {
		t.Fatal(err)
	}
	buildMultiPlistServiceHelper(t, filepath.Join(legacyHost, "Contents", "MacOS", "shioji-runtime"), legacyExecState, legacyNetState, false)
	legacyInfo := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>dev.shioji.runtime</string>
<key>CFBundleExecutable</key><string>shioji-runtime</string>
<key>CFBundlePackageType</key><string>APPL</string>
<key>CFBundleVersion</key><string>1</string>
</dict></plist>`
	if err := os.WriteFile(filepath.Join(legacyHost, "Contents", "Info.plist"), []byte(legacyInfo), 0644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("/usr/bin/codesign", "--force", "--sign", "-", legacyHost).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}

	// Create idle legacy expanded Execution and Network runtime bundles.
	legacyExecBundle := filepath.Join(runtimeRoot, "Execution", "old-digest", runtimeBundleName)
	legacyNetBundle := filepath.Join(runtimeRoot, "Network", "old-net-digest", runtimeBundleName)
	for _, b := range []string{legacyExecBundle, legacyNetBundle} {
		if err := os.MkdirAll(filepath.Join(b, "Contents"), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(b, "Contents", "Info.plist"), []byte(legacyInfo), 0644); err != nil {
			t.Fatal(err)
		}
	}

	CleanupLegacyAppRuntimes(context.Background(), workerDir, networkDir, "")

	if got, _ := os.ReadFile(appExecState); strings.TrimSpace(string(got)) != "enabled" {
		t.Fatalf("idle legacy execution agent was not migrated to Shioji.app: %q", string(got))
	}
	if got, _ := os.ReadFile(legacyExecState); strings.TrimSpace(string(got)) != "notRegistered" {
		t.Fatalf("legacy execution agent was not unregistered: %q", string(got))
	}
	if got, _ := os.ReadFile(legacyNetState); strings.TrimSpace(string(got)) != "notRegistered" {
		t.Fatalf("duplicate legacy network agent was not unregistered: %q", string(got))
	}
	if _, err := os.Lstat(legacyExecBundle); !os.IsNotExist(err) {
		t.Fatalf("legacy expanded Execution bundle was not removed: %v", err)
	}
	if _, err := os.Lstat(legacyNetBundle); !os.IsNotExist(err) {
		t.Fatalf("legacy Network bundle was not removed: %v", err)
	}
	if _, err := os.Lstat(legacyHost); !os.IsNotExist(err) {
		t.Fatalf("idle legacy Runtime/Shioji Runtime.app was not removed: %v", err)
	}
	if _, err := os.Lstat(runtimeRoot); !os.IsNotExist(err) {
		t.Fatalf("empty Runtime directory was not pruned: %v", err)
	}
}

func TestEnsureNetworkHostFlagsLegacyMigrationWhenAppHostInstalled(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	prevSearch := appHostSearchDirs
	appHostSearchDirs = nil
	t.Cleanup(func() { appHostSearchDirs = prevSearch })

	support := filepath.Join(home, "Library", "Application Support", "Shioji")
	dir := filepath.Join(support, "client", "tailnet")
	runtimeRoot := filepath.Join(support, "Runtime")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	// Mark any live GUI processes so CheckLegacyNetworkOwners ignores them under temp HOME.
	processes, err := unix.SysctlKinfoProcSlice("kern.proc.all")
	if err != nil {
		t.Fatal(err)
	}
	for _, process := range processes {
		owner, e := WorkerProcess(int(process.Proc.P_pid))
		if e == nil && legacyNetworkOwner(owner, dir) {
			remove, e := registerNetworkClient(dir, owner)
			if e != nil {
				t.Fatal(e)
			}
			t.Cleanup(remove)
		}
	}

	// Build a verified single-binary Shioji.app whose silent preflight initially fails.
	appHost := filepath.Join(home, "Applications", "Shioji.app")
	createFakeSingleBinaryAppHost(t, appHost, filepath.Join(home, "app-exec.state"), filepath.Join(home, "app-net.state"))
	preflightReady := filepath.Join(home, "app-preflight-ready")
	t.Setenv("SHIOJI_TEST_APP_PREFLIGHT_READY", preflightReady)

	// Build and start a legacy Runtime/Network/<digest>/Shioji Runtime.app network host.
	legacySrc := filepath.Join(home, "legacy_net.go")
	legacyCode := `package main
import ("encoding/json"; "fmt"; "net"; "os")
func main() {
	listener, err := net.Listen("unix", os.Getenv("SHIOJI_TEST_LEGACY_NET_SOCK"))
	if err != nil { panic(err) }
	for {
		conn, err := listener.Accept()
		if err != nil { return }
		go func() {
			defer conn.Close()
			var req struct{ Kind string }
			if json.NewDecoder(conn).Decode(&req) == nil {
				fmt.Fprintln(conn, "{\"Version\":1,\"Client\":\"c1\",\"Instance\":\"legacy-net\",\"BuildID\":\"legacy-build\",\"Snapshot\":{\"State\":\"Running\",\"Address\":\"100.64.0.2\"}}")
			}
		}()
	}
}`
	if err := os.WriteFile(legacySrc, []byte(legacyCode), 0600); err != nil {
		t.Fatal(err)
	}
	tmpBin := filepath.Join(home, "shioji-runtime")
	if out, err := exec.Command("go", "build", "-o", tmpBin, legacySrc).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	stagingBundle := filepath.Join(home, "staging-runtime.app")
	if err := os.MkdirAll(filepath.Join(stagingBundle, "Contents", "MacOS"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmpBin, filepath.Join(stagingBundle, "Contents", "MacOS", "shioji-runtime")); err != nil {
		t.Fatal(err)
	}
	legacyPlist := `<?xml version="1.0"?><plist version="1.0"><dict><key>CFBundleIdentifier</key><string>dev.shioji.runtime</string><key>CFBundleExecutable</key><string>shioji-runtime</string><key>CFBundlePackageType</key><string>APPL</string></dict></plist>`
	if err := os.WriteFile(filepath.Join(stagingBundle, "Contents", "Info.plist"), []byte(legacyPlist), 0644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("/usr/bin/codesign", "--force", "--sign", "-", stagingBundle).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	digest, err := runtimebuild.Digest(filepath.Join(stagingBundle, "Contents", "MacOS", "shioji-runtime"))
	if err != nil {
		t.Fatal(err)
	}
	netBundle := filepath.Join(runtimeRoot, "Network", digest, runtimeBundleName)
	if err := os.MkdirAll(filepath.Dir(netBundle), 0700); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("/usr/bin/ditto", stagingBundle, netBundle).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	netBin := filepath.Join(netBundle, "Contents", "MacOS", "shioji-runtime")
	sock := tailnet.ServiceSocket(dir)
	if err := os.MkdirAll(filepath.Dir(sock), 0700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(filepath.Dir(sock)) })
	host := exec.Command(netBin, "--network-serve")
	host.Env = append(host.Environ(), "SHIOJI_TEST_LEGACY_NET_SOCK="+sock)
	if err := host.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = host.Process.Signal(syscall.SIGTERM)
		_ = host.Wait()
	})
	deadline := time.Now().Add(5 * time.Second)
	for {
		conn, e := net.Dial("unix", sock)
		if e == nil {
			conn.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("legacy network host did not listen:", e)
		}
		time.Sleep(10 * time.Millisecond)
	}

	_, ensure := networkOperationsWithOptions(dir, "", "", verifyLegacyNetworkProcess, false)
	// When silent preflight fails, ensure(false) must return ErrHostMigrationRequired
	// while keeping the running legacy host alive.
	if err := ensure(t.Context(), false); !errors.Is(err, tailnet.ErrHostMigrationRequired) {
		t.Fatalf("expected ErrHostMigrationRequired when legacy host runs alongside Shioji.app, got %v", err)
	}
	conn, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatalf("ensure(false) disconnected working legacy host: %v", err)
	}
	conn.Close()

	// Once silent preflight succeeds (e.g. Keychain already migrated), non-detached
	// ensure(false) signals errNeedDetachedSilentHandoff so NewNetworkClient triggers
	// automatic detached silent migration without waiting for user clicks.
	if err := os.WriteFile(preflightReady, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := ensure(t.Context(), false); !errors.Is(err, errNeedDetachedSilentHandoff) {
		t.Fatalf("expected errNeedDetachedSilentHandoff once silent preflight passes, got %v", err)
	}
}

func TestCleanupLegacyAppRuntimesRespectsActiveWorkerLease(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	prevSearch := appHostSearchDirs
	appHostSearchDirs = nil
	t.Cleanup(func() { appHostSearchDirs = prevSearch })

	support := filepath.Join(home, "Library", "Application Support", "Shioji")
	workerDir := filepath.Join(support, "worker")
	networkDir := filepath.Join(support, "client", "tailnet")
	runtimeRoot := filepath.Join(support, "Runtime")
	if err := os.MkdirAll(workerDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(networkDir, 0700); err != nil {
		t.Fatal(err)
	}

	appExecState := filepath.Join(home, "app-exec.state")
	appNetState := filepath.Join(home, "app-net.state")
	legacyExecState := filepath.Join(home, "legacy-exec.state")
	legacyNetState := filepath.Join(home, "legacy-net.state")
	if err := os.WriteFile(legacyExecState, []byte("enabled"), 0600); err != nil {
		t.Fatal(err)
	}

	appHost := filepath.Join(home, "Applications", "Shioji.app")
	createFakeSingleBinaryAppHost(t, appHost, appExecState, appNetState)

	legacyHost := filepath.Join(runtimeRoot, runtimeBundleName)
	if err := os.MkdirAll(filepath.Join(legacyHost, "Contents", "MacOS"), 0755); err != nil {
		t.Fatal(err)
	}
	buildMultiPlistServiceHelper(t, filepath.Join(legacyHost, "Contents", "MacOS", "shioji-runtime"), legacyExecState, legacyNetState, false)
	legacyInfo := `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>dev.shioji.runtime</string>
<key>CFBundleExecutable</key><string>shioji-runtime</string>
<key>CFBundlePackageType</key><string>APPL</string>
<key>CFBundleVersion</key><string>1</string>
</dict></plist>`
	if err := os.WriteFile(filepath.Join(legacyHost, "Contents", "Info.plist"), []byte(legacyInfo), 0644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("/usr/bin/codesign", "--force", "--sign", "-", legacyHost).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}

	// Hold the supervisor control lease to simulate an active worker or handoff.
	lease, err := supervisor.AcquireLease(workerDir)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()

	CleanupLegacyAppRuntimes(context.Background(), workerDir, networkDir, "")

	if got, _ := os.ReadFile(legacyExecState); strings.TrimSpace(string(got)) != "enabled" {
		t.Fatalf("CleanupLegacyAppRuntimes touched legacy execution registration while worker lease was held: %q", string(got))
	}
	if _, err := os.Lstat(legacyHost); err != nil {
		t.Fatalf("CleanupLegacyAppRuntimes removed legacy bundle while worker lease was held: %v", err)
	}
}

func TestInstallStandaloneRuntimeBundleRetainsActiveDisplacedStage(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	runtimeRoot := filepath.Join(root, "Runtime")

	buildSignedRuntime := func(dir, marker string) string {
		bundle := filepath.Join(dir, runtimeBundleName)
		macos := filepath.Join(bundle, "Contents", "MacOS")
		if err := os.MkdirAll(macos, 0755); err != nil {
			t.Fatal(err)
		}
		src := filepath.Join(dir, "main.go")
		code := `package main
import ("fmt"; "os"; "time")
func main() {
	if len(os.Args) > 1 && os.Args[1] == "--sleep" {
		time.Sleep(60 * time.Second)
		return
	}
	fmt.Println(` + quoteGoString(marker) + `)
}`
		if err := os.WriteFile(src, []byte(code), 0600); err != nil {
			t.Fatal(err)
		}
		bin := filepath.Join(macos, "shioji-runtime")
		if out, err := exec.Command("go", "build", "-o", bin, src).CombinedOutput(); err != nil {
			t.Fatal(err, string(out))
		}
		plist := `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>dev.shioji.runtime</string>
<key>CFBundleExecutable</key><string>shioji-runtime</string>
<key>CFBundlePackageType</key><string>APPL</string>
<key>CFBundleVersion</key><string>1</string>
</dict></plist>`
		if err := os.WriteFile(filepath.Join(bundle, "Contents", "Info.plist"), []byte(plist), 0644); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command("/usr/bin/codesign", "--force", "--sign", "-", bundle).CombinedOutput(); err != nil {
			t.Fatal(err, string(out))
		}
		return bundle
	}

	v1 := buildSignedRuntime(filepath.Join(root, "src-v1"), "v1")
	v2 := buildSignedRuntime(filepath.Join(root, "src-v2"), "v2")

	installed, err := installStandaloneRuntimeBundle(t.Context(), runtimeRoot, v1)
	if err != nil {
		t.Fatal(err)
	}
	proc := exec.Command(filepath.Join(installed, "Contents", "MacOS", "shioji-runtime"), "--sleep")
	if err := proc.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if proc.Process != nil {
			_ = proc.Process.Kill()
			_ = proc.Wait()
		}
	})

	// Swap v2 into place while v1 process is running: displaced stage must be retained.
	if _, err := installStandaloneRuntimeBundle(t.Context(), runtimeRoot, v2); err != nil {
		t.Fatal(err)
	}
	stages, _ := filepath.Glob(filepath.Join(runtimeRoot, ".runtime-replace-*"))
	if len(stages) != 1 {
		t.Fatalf("expected 1 retained active replace stage, got %v", stages)
	}

	// Once the v1 process exits, subsequent install/cleanup removes the idle stage.
	_ = proc.Process.Kill()
	_ = proc.Wait()
	proc.Process = nil

	if _, err := installStandaloneRuntimeBundle(t.Context(), runtimeRoot, v2); err != nil {
		t.Fatal(err)
	}
	stages, _ = filepath.Glob(filepath.Join(runtimeRoot, ".runtime-replace-*"))
	if len(stages) != 0 {
		t.Fatalf("expected idle replace stages to be cleaned up, got %v", stages)
	}
}
