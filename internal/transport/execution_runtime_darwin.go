//go:build darwin && !ios

package transport

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"shioji/internal/background"
	"shioji/internal/runtimebuild"
	"shioji/internal/supervisor"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// Execution hosts are verified signed runtime archives, separate from the
// registered login host and the network host. Preparing one changes neither
// registration nor a running process and leaves no expanded .app copy under
// Runtime/Execution/. When running inside or alongside a verified Shioji.app,
// local upgrades use Shioji.app directly and skip standalone archive staging.
func PrepareExecutionRuntime(ctx context.Context, directory, workerBinary string) error {
	if appHost := resolveAppHost(ctx, workerBinary); appHost != "" && (isProcessInsideApp(appHost) || checkAppHostGUIRunning(appHost)) {
		return nil
	}
	remote := RemoteWorker{Directory: directory, Run: func(ctx context.Context, command string, input io.Reader, output, diagnostics io.Writer) (int, error) {
		cmd := exec.CommandContext(ctx, "/bin/sh", "-c", command)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = input, output, diagnostics
		err := cmd.Run()
		if cmd.ProcessState == nil {
			return -1, err
		}
		return cmd.ProcessState.ExitCode(), err
	}}
	return remote.PrepareExecutionRuntime(ctx, func(ctx context.Context) (io.ReadCloser, string, error) {
		return openRuntimeArtifact(ctx, workerBinary)
	})
}

func verifyExecutionRuntimeBundle(ctx context.Context, bundle string) error {
	if err := verifyRuntimeBundle(ctx, bundle); err != nil {
		return err
	}
	output, err := exec.CommandContext(ctx, filepath.Join(bundle, "Contents", "MacOS", "shioji-runtime"), "--execution-describe").Output()
	var description struct {
		Version int
		Role    string
	}
	if err != nil || json.Unmarshal(output, &description) != nil || description.Version != 1 || description.Role != "execution" {
		return errors.New("执行 Runtime 不支持升级接管，请更新 Shioji")
	}
	return nil
}

func prepareExecutionRuntimeSource(ctx context.Context, directory string) (string, string, func(), error) {
	var selected struct {
		Archive string
		Digest  string
		Bundle  string
	}
	raw, err := os.ReadFile(filepath.Join(directory, "execution-host.json"))
	if err != nil || json.Unmarshal(raw, &selected) != nil {
		return "", "", nil, errors.New("缺少执行 Runtime，请先从新版 Shioji 准备设备执行服务")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", "", nil, err
	}
	runtimeRoot := filepath.Join(home, "Library", "Application Support", "Shioji", "Runtime")
	execRoot := filepath.Join(runtimeRoot, "Execution")
	if selected.Archive != "" {
		digest := selected.Digest
		if digest == "" {
			digest = filepath.Base(filepath.Dir(selected.Archive))
		}
		if _, err := StagedWorkerPath("/", digest); err != nil || selected.Archive != filepath.Join(execRoot, digest, runtimeArchiveName) {
			return "", "", nil, errors.New("执行 Runtime 路径不匹配")
		}
		actual, err := runtimebuild.Digest(selected.Archive)
		if err != nil || actual != digest {
			return "", "", nil, errors.New("执行 Runtime 归档摘要不匹配")
		}
		stage, err := os.MkdirTemp("", "shioji-exec-runtime-*")
		if err != nil {
			return "", "", nil, err
		}
		bundle := filepath.Join(stage, runtimeBundleName)
		if err := os.Mkdir(bundle, 0700); err != nil {
			_ = os.RemoveAll(stage)
			return "", "", nil, err
		}
		if err := exec.CommandContext(ctx, "/usr/bin/tar", "-xf", selected.Archive, "-C", bundle).Run(); err != nil {
			_ = os.RemoveAll(stage)
			return "", "", nil, errors.New("无法解压执行 Runtime 归档")
		}
		if err := verifyExecutionRuntimeBundle(ctx, bundle); err != nil {
			_ = os.RemoveAll(stage)
			return "", "", nil, err
		}
		return bundle, runtimeRoot, func() { _ = os.RemoveAll(stage) }, nil
	}
	if selected.Bundle == "" {
		return "", "", nil, errors.New("缺少执行 Runtime，请先从新版 Shioji 准备设备执行服务")
	}
	digest := filepath.Base(filepath.Dir(selected.Bundle))
	if _, err := StagedWorkerPath("/", digest); err != nil || selected.Bundle != filepath.Join(execRoot, digest, runtimeBundleName) {
		return "", "", nil, errors.New("执行 Runtime 路径不匹配")
	}
	if err := verifyExecutionRuntimeBundle(ctx, selected.Bundle); err != nil {
		return "", "", nil, err
	}
	return selected.Bundle, runtimeRoot, func() {}, nil
}

func executionRuntime(ctx context.Context, directory string) (string, error) {
	bundle, _, cleanup, err := prepareExecutionRuntimeSource(ctx, directory)
	if err != nil {
		return "", err
	}
	cleanup()
	return bundle, nil
}

// cleanupLegacyExecutionBundles removes expanded Shioji Runtime.app copies left
// under Runtime/Execution/<digest>/ by older versions so LaunchServices does
// not keep indexing duplicate dev.shioji.runtime bundles.
func cleanupLegacyExecutionBundles(ctx context.Context, execRoot string) {
	entries, err := os.ReadDir(execRoot)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		oldBundle := filepath.Join(execRoot, entry.Name(), runtimeBundleName)
		st, err := os.Lstat(oldBundle)
		if err != nil || !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
			continue
		}
		if hasLiveProcessUnder(oldBundle) {
			continue
		}
		darwinLSRegister(ctx, "-u", oldBundle)
		_ = os.RemoveAll(oldBundle)
		digestDir := filepath.Join(execRoot, entry.Name())
		if remaining, err := os.ReadDir(digestDir); err == nil && len(remaining) == 0 {
			_ = os.Remove(digestDir)
		}
	}
	if remaining, err := os.ReadDir(execRoot); err == nil && len(remaining) == 0 {
		_ = os.Remove(execRoot)
	}
}

// AppHostResponsibleEnv is set exclusively by StartSchemaUpgrade when launched
// directly from inside a verified Shioji.app bundle so the detached upgrade
// helper knows it inherited Shioji.app's TCC responsibility for unmanaged handoffs.
const AppHostResponsibleEnv = "SHIOJI_APP_HOST_RESPONSIBLE"

func withoutEnv(env []string, key string) []string {
	prefix := key + "="
	out := make([]string, 0, len(env))
	for _, entry := range env {
		if strings.HasPrefix(entry, prefix) {
			continue
		}
		out = append(out, entry)
	}
	return out
}

func isProcessInsideApp(appBundle string) bool {
	if appBundle == "" {
		return false
	}
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	root := filepath.Clean(appBundle)
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		root = resolved
	}
	prefix := filepath.Join(root, "Contents") + string(filepath.Separator)
	return strings.HasPrefix(filepath.Clean(exe), prefix)
}

// CheckInstallationRuntime runs before source drain, not after stopping it.
func CheckInstallationRuntime(ctx context.Context, directory, registrationBuild string) error {
	managed, err := executionRuntimeManaged(ctx, directory)
	if err != nil {
		return err
	}
	if appHost := resolveAppHost(ctx, ""); appHost != "" && (managed || isProcessInsideApp(appHost) || checkAppHostGUIRunning(appHost)) {
		return nil
	}
	_, err = prepareExecutionRuntimeHost(ctx, directory, registrationBuild)
	return err
}

func executionRuntimePlist(bundle string) string {
	return filepath.Join(bundle, "Contents", "Library", "LaunchAgents", background.PlistName)
}

func verifyInteractiveExecutionRuntime(ctx context.Context, bundle, build string) error {
	actual, err := runtimebuild.Digest(filepath.Join(bundle, "Contents", "MacOS", "shioji-worker"))
	if err != nil || actual != build {
		return errors.New("签名执行 Runtime 与接管候选构建不一致")
	}
	raw, err := exec.CommandContext(ctx, "/usr/bin/plutil", "-convert", "json", "-o", "-", executionRuntimePlist(bundle)).Output()
	var config struct{ Label, ProcessType string }
	if err != nil || json.Unmarshal(raw, &config) != nil || config.Label != strings.TrimSuffix(background.PlistName, ".plist") || config.ProcessType != "Interactive" {
		return errors.New("签名执行 Runtime 的服务标识或调度配置无效")
	}
	return nil
}

// Replace only the signed bundle on disk, without unregistering its login item
// or stopping any execution/network process. launchd's next invocation uses the
// new entry point at the registered path and keeps the existing identity.
func prepareExecutionRuntimeHost(ctx context.Context, directory, registrationBuild string) (string, error) {
	source, root, cleanup, err := prepareExecutionRuntimeSource(ctx, directory)
	if err != nil {
		return "", err
	}
	defer cleanup()
	if registrationBuild != "" {
		if err := verifyInteractiveExecutionRuntime(ctx, source, registrationBuild); err != nil {
			return "", err
		}
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return "", err
	}
	target := filepath.Join(root, runtimeBundleName)
	fd, err := unix.Open(filepath.Join(root, "execution-install.lock"), unix.O_CREAT|unix.O_RDWR|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if err != nil {
		return "", err
	}
	lock := os.NewFile(uintptr(fd), "execution Runtime installation")
	defer lock.Close()
	for {
		if err := unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB); err == nil {
			break
		} else if !errors.Is(err, unix.EWOULDBLOCK) {
			return "", err
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(25 * time.Millisecond):
		}
	}
	cleanupIdleRuntimeReplaceStages(ctx, root)
	existing, err := os.Lstat(target)
	if err == nil {
		if !existing.IsDir() {
			return "", errors.New("后台宿主路径不是普通应用目录")
		}
		if err := verifyRuntimeBundle(ctx, target); err != nil {
			return "", err
		}
		before, err := runtimebuild.Digest(filepath.Join(target, "Contents", "MacOS", "shioji-runtime"))
		if err != nil {
			return "", err
		}
		after, err := runtimebuild.Digest(filepath.Join(source, "Contents", "MacOS", "shioji-runtime"))
		if err != nil {
			return "", err
		}
		oldPlist, oldErr := os.ReadFile(executionRuntimePlist(target))
		newPlist, newErr := os.ReadFile(executionRuntimePlist(source))
		if before == after && oldErr == nil && newErr == nil && bytes.Equal(oldPlist, newPlist) {
			if registrationBuild == "" || verifyInteractiveExecutionRuntime(ctx, target, registrationBuild) == nil {
				cleanupLegacyExecutionBundles(ctx, filepath.Join(root, "Execution"))
				return target, nil
			}
		}
	} else if !os.IsNotExist(err) {
		return "", err
	}
	stage, err := os.MkdirTemp(root, ".execution-replace-")
	if err != nil {
		return "", err
	}
	retainStage := false
	defer func() {
		if !retainStage {
			_ = os.RemoveAll(stage)
		}
	}()
	copied := filepath.Join(stage, runtimeBundleName)
	if err := exec.CommandContext(ctx, "/usr/bin/ditto", source, copied).Run(); err != nil {
		return "", err
	}
	if err := verifyRuntimeBundle(ctx, copied); err != nil {
		return "", err
	}
	if existing == nil {
		err = os.Rename(copied, target)
	} else {
		err = unix.RenamexNp(copied, target, unix.RENAME_SWAP)
		if err == nil && hasLiveProcessUnder(copied) {
			retainStage = true
		}
	}
	if err != nil {
		return "", err
	}
	darwinLSRegister(ctx, "-f", target)
	cleanupLegacyExecutionBundles(ctx, filepath.Join(root, "Execution"))
	return target, nil
}

func executionRuntimeManaged(ctx context.Context, directory string) (bool, error) {
	state, err := RuntimeService(ctx, directory, "", false)
	if err != nil {
		return false, err
	}
	switch state.State {
	case "enabled":
		return true, nil
	case "notInstalled", "notRegistered", "notFound":
		return false, nil
	case "unavailable":
		expected, err := runtimeServiceDirectory()
		if err == nil && filepath.Clean(directory) != expected {
			return false, nil // isolated development state has no login registration
		}
		return false, errors.New("执行设备的后台项目状态不可用，请先检查系统设置")
	default:
		return false, errors.New("请先在执行设备允许 Shioji 后台项目，再继续更新")
	}
}

func StartExecutionRuntime(ctx context.Context, directory string) error {
	op, pending, err := supervisor.PendingInstallation(directory)
	if err != nil {
		return err
	}
	if !pending {
		return startExecutionRuntime(ctx, directory, false, nil)
	}
	lease, err := supervisor.AcquireLease(directory)
	if errors.Is(err, supervisor.ErrOwned) {
		return nil // The installer or the newly started Runtime owns the handoff.
	}
	if err != nil {
		return err
	}
	latest, pending, err := supervisor.PendingInstallation(directory)
	if err != nil || !pending || latest.Input != op.Input {
		_ = lease.Close()
		return err
	}
	if latest.ExecutionRegistration == "" && HasLegacyOnlyRuntimeRegistration(ctx, directory, "") {
		latest.ExecutionRegistration = supervisor.RefreshExecutionRegistration
		if err := supervisor.SaveLegacy(directory, latest); err != nil {
			_ = lease.Close()
			return err
		}
	}
	if latest.ExecutionRegistration != "" {
		defer lease.Close()
		return startExecutionRuntime(ctx, directory, true, &latest)
	}
	_ = lease.Close()
	return startExecutionRuntime(ctx, directory, false, nil)
}

func startExecutionRuntime(ctx context.Context, directory string, replaceIdleHost bool, registration *supervisor.Operation) error {
	registrationBuild := ""
	if registration != nil {
		expected, err := runtimeServiceDirectory()
		if err != nil {
			return err
		}
		if filepath.Clean(directory) != expected {
			return errors.New("隔离开发目录不能刷新系统执行服务注册")
		}
		registrationBuild = registration.Input.BuildID
	}
	appHost := resolveAppHost(ctx, "")
	if registration != nil {
		if appHost != "" {
			if err := completeAppHostExecutionRegistration(ctx, directory, appHost, registration); err != nil {
				registration.Error = err.Error()
				return errors.Join(err, supervisor.SaveLegacy(directory, *registration))
			}
			return startLaunchdService(ctx, background.AppExecutionPlist(appHost), false)
		}
		bundle, err := prepareExecutionRuntimeHost(ctx, directory, registrationBuild)
		if err != nil {
			return err
		}
		if err = completeExecutionRegistration(ctx, directory, bundle, registration); err != nil {
			registration.Error = err.Error()
			return errors.Join(err, supervisor.SaveLegacy(directory, *registration))
		}
		return startLaunchdService(ctx, background.PlistName, false)
	}
	// LaunchServices gives standalone Runtime its responsibility identity. A
	// direct exec from SSH would retain sshd's TCC, whereas Shioji.app already
	// carries the unified dev.shioji.app identity for both managed and local runs.
	managed, err := executionRuntimeManaged(ctx, directory)
	if err != nil {
		return err
	}
	if managed {
		if !replaceIdleHost && HasLegacyOnlyRuntimeRegistration(ctx, directory, "") {
			return StartRuntimeService(ctx, directory, "")
		}
		plist := activeExecutionAgentPlist(ctx, directory, "")
		if plist == background.PlistName {
			if _, err := prepareExecutionRuntimeHost(ctx, directory, registrationBuild); err != nil {
				return err
			}
		}
		if replaceIdleHost {
			// The installer still owns supervisor.lock and has confirmed the
			// source writer/fixed host exited. Replace an old registered host
			// that may only be waiting on that lease; never use -k on reconnect.
			if err := startLaunchdService(ctx, plist, true); err != nil {
				return fmt.Errorf("无法接续执行 Runtime：%w", err)
			}
			return nil
		}
		return startLaunchdService(ctx, plist, false)
	}
	if appHost != "" && (isProcessInsideApp(appHost) || os.Getenv(AppHostResponsibleEnv) == "1") {
		cmd := exec.Command(appHostExecutionBinary(appHost), "--serve", "--state-dir", directory, "--on-demand")
		cmd.Env = withoutEnv(os.Environ(), AppHostResponsibleEnv)
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		if err := cmd.Start(); err != nil {
			return fmt.Errorf("无法启动执行 Runtime：%w", err)
		}
		_ = cmd.Process.Release()
		return nil
	}
	if appHost != "" && checkAppHostGUIRunning(appHost) {
		// An unmanaged remote handoff while Shioji.app GUI is already open lets
		// the running Shioji.app consume PendingInstallation via EnsureWorker so
		// the new --on-demand Runtime inherits Shioji.app's TCC identity rather
		// than detouring through standalone Shioji Runtime.app.
		return nil
	}
	bundle, err := prepareExecutionRuntimeHost(ctx, directory, registrationBuild)
	if err != nil {
		return err
	}
	args := []string{"-n", "-g", "-a", bundle, "--args", "--serve", "--state-dir", directory}
	args = append(args, "--on-demand")
	if err := exec.CommandContext(ctx, "/usr/bin/open", args...).Run(); err != nil {
		return fmt.Errorf("无法启动执行 Runtime：%w", err)
	}
	return nil
}

// completeAppHostExecutionRegistration migrates or refreshes the execution
// LaunchAgent onto Shioji.app while the caller holds the handoff lease.
func completeAppHostExecutionRegistration(ctx context.Context, directory, appHost string, op *supervisor.Operation) error {
	usesNewAgent := background.AppExecutionPlist(appHost) == background.AppExecutionPlistName
	appState, err := preferredAppExecutionStatus(ctx, appHost)
	if err != nil {
		return err
	}
	if appState.State == "requiresApproval" {
		return errors.New("请在系统设置的登录项与扩展中允许 Shioji 执行服务")
	}
	legacyTarget := filepath.Join(filepath.Dir(directory), "Runtime", runtimeBundleName)
	legacyBin := filepath.Join(legacyTarget, "Contents", "MacOS", "shioji-runtime")
	hasLegacy := verifyRuntimeBundle(ctx, legacyTarget) == nil
	if op.ExecutionRegistration == supervisor.RefreshExecutionRegistration {
		if hasLegacy {
			legacyState, lErr := runRuntimeHelper(ctx, legacyBin, "status")
			if lErr != nil {
				return lErr
			}
			if legacyState.State == "enabled" || legacyState.State == "requiresApproval" {
				legacyState, lErr = runRuntimeHelper(ctx, legacyBin, "unregister")
				if lErr != nil {
					return lErr
				}
				if legacyState.State != "notRegistered" && legacyState.State != "notFound" {
					return errors.New("旧执行服务注册尚未确认移除")
				}
			}
		}
		if !usesNewAgent {
			if appState.State == "enabled" {
				appState, err = runAppBackgroundHelper(ctx, appHost, "unregister")
				if err != nil {
					return err
				}
			}
			if appState.State != "notRegistered" && appState.State != "notFound" {
				return errors.New("旧执行服务注册尚未确认移除")
			}
		}
		op.ExecutionRegistration = supervisor.RestoreExecutionRegistration
		if err = supervisor.SaveLegacy(directory, *op); err != nil {
			return err
		}
	}
	if op.ExecutionRegistration == supervisor.RestoreExecutionRegistration {
		if usesNewAgent || appState.State == "notRegistered" || appState.State == "notFound" {
			appState, err = runAppBackgroundHelper(ctx, appHost, "register")
			if err != nil {
				return err
			}
		}
		if appState.State == "requiresApproval" {
			return errors.New("请在系统设置的登录项与扩展中允许 Shioji 执行服务")
		}
		if appState.State != "enabled" {
			return errors.New("执行服务注册尚未确认启用")
		}
		op.ExecutionRegistration = supervisor.ExecutionRegistrationEnabled
		op.Error = ""
		return supervisor.SaveLegacy(directory, *op)
	}
	if op.ExecutionRegistration != supervisor.ExecutionRegistrationEnabled || appState.State != "enabled" {
		return errors.New("执行服务注册状态已变化")
	}
	return nil
}

// The caller holds the handoff lease and has verified the signed Runtime.
// Each phase is recorded before the next SMAppService action can run.
func completeExecutionRegistration(ctx context.Context, directory, bundle string, op *supervisor.Operation) error {
	binary := filepath.Join(bundle, "Contents", "MacOS", "shioji-runtime")
	state, err := runRuntimeHelper(ctx, binary, "status")
	if err != nil {
		return err
	}
	if state.State == "requiresApproval" {
		return errors.New("请在系统设置的登录项与扩展中允许 Shioji 执行服务")
	}
	if op.ExecutionRegistration == supervisor.RefreshExecutionRegistration {
		if state.State == "enabled" {
			state, err = runRuntimeHelper(ctx, binary, "unregister")
			if err != nil {
				return err
			}
		}
		if state.State != "notRegistered" && state.State != "notFound" {
			return errors.New("旧执行服务注册尚未确认移除")
		}
		op.ExecutionRegistration = supervisor.RestoreExecutionRegistration
		if err = supervisor.SaveLegacy(directory, *op); err != nil {
			return err
		}
	}
	if op.ExecutionRegistration == supervisor.RestoreExecutionRegistration {
		if state.State == "notRegistered" || state.State == "notFound" {
			state, err = runRuntimeHelper(ctx, binary, "register")
			if err != nil {
				return err
			}
		}
		if state.State == "requiresApproval" {
			return errors.New("请在系统设置的登录项与扩展中允许 Shioji 执行服务")
		}
		if state.State != "enabled" {
			return errors.New("执行服务注册尚未确认启用")
		}
		op.ExecutionRegistration = supervisor.ExecutionRegistrationEnabled
		op.Error = ""
		return supervisor.SaveLegacy(directory, *op)
	}
	if op.ExecutionRegistration != supervisor.ExecutionRegistrationEnabled || state.State != "enabled" {
		return errors.New("执行服务注册状态已变化")
	}
	return nil
}

func HandoffWorkerInstallation(ctx context.Context, directory string, install supervisor.LegacyInstall) error {
	if install.Operation.ExecutionRegistration == "" && HasLegacyOnlyRuntimeRegistration(ctx, directory, "") {
		install.Operation.ExecutionRegistration = supervisor.RefreshExecutionRegistration
	}
	if err := supervisor.InstallationHandoff(directory, install); err != nil {
		return err
	}
	// Start before releasing control: Runtime waits for the unchanged lease,
	// while a failed native launch leaves the installer holding it for recovery.
	launch, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	var registration *supervisor.Operation
	if install.Operation.ExecutionRegistration != "" {
		op, pending, err := supervisor.PendingInstallation(directory)
		if err != nil {
			return err
		}
		if !pending || op.Input != install.Operation.Input {
			return errors.New("执行 Runtime 接管记录已变化")
		}
		registration = &op
	}
	if err := startExecutionRuntime(launch, directory, true, registration); err != nil {
		return err
	}
	return install.Lease.Close()
}
