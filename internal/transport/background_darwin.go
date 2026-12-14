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
	"shioji/internal/domain"
	"shioji/internal/runtimebuild"
	"shioji/internal/supervisor"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

const (
	runtimeBundleName  = "Shioji Runtime.app"
	runtimeArchiveName = "shioji-runtime.tar"
	appBundleName      = "Shioji.app"
	appBundleID        = "dev.shioji.app"
	lsRegisterPath     = "/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister"
)

var appHostSearchDirs = []string{"/Applications"}

func bundledRuntime(workerBinary string) string {
	return filepath.Clean(filepath.Join(filepath.Dir(workerBinary), "..", "Resources", runtimeBundleName))
}

func bundledRuntimeArchive(workerBinary string) string {
	return filepath.Clean(filepath.Join(filepath.Dir(workerBinary), "..", "Resources", runtimeArchiveName))
}

func darwinLSRegister(ctx context.Context, args ...string) {
	if _, err := os.Stat(lsRegisterPath); err != nil {
		return
	}
	lsCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	_ = exec.CommandContext(lsCtx, lsRegisterPath, args...).Run()
}

func bundleSigningTeam(ctx context.Context, path string) (string, error) {
	if path == "" {
		return "", errors.New("缺少签名核验路径")
	}
	out, err := exec.CommandContext(ctx, "/usr/bin/codesign", "--display", "--verbose=4", path).CombinedOutput()
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(string(out), "\n") {
		if value, ok := strings.CutPrefix(strings.TrimSpace(line), "TeamIdentifier="); ok {
			if value == "not set" {
				return "", nil
			}
			return value, nil
		}
	}
	return "", errors.New("无法读取签名团队标识")
}

func isTransientAppPath(path string) bool {
	clean := filepath.Clean(path)
	return strings.HasPrefix(clean, "/Volumes/") || strings.Contains(clean, "/AppTranslocation/")
}

func verifyAppHostBundle(ctx context.Context, path, expectedTeam string, checkTeam bool) error {
	st, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !st.IsDir() {
		return errors.New("Shioji 应用必须是普通应用目录")
	}
	if err = exec.CommandContext(ctx, "/usr/bin/codesign", "--verify", "--deep", "--strict", path).Run(); err != nil {
		return errors.New("Shioji 应用签名校验失败")
	}
	id, err := exec.CommandContext(ctx, "/usr/libexec/PlistBuddy", "-c", "Print :CFBundleIdentifier", filepath.Join(path, "Contents", "Info.plist")).Output()
	if err != nil || strings.TrimSpace(string(id)) != appBundleID {
		return errors.New("Shioji 应用身份不匹配")
	}
	if checkTeam {
		team, err := bundleSigningTeam(ctx, path)
		if err != nil || team != expectedTeam {
			return errors.New("Shioji 应用签名团队不匹配")
		}
	}
	mainBin := filepath.Join(path, "Contents", "MacOS", "shioji")
	info, err := os.Lstat(mainBin)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 {
		return errors.New("Shioji 应用缺少主执行程序")
	}
	plistPath := appHostPlist(path)
	plistInfo, err := os.Lstat(plistPath)
	if err != nil || !plistInfo.Mode().IsRegular() {
		return errors.New("Shioji 应用缺少后台服务配置")
	}
	raw, err := exec.CommandContext(ctx, "/usr/bin/plutil", "-convert", "json", "-o", "-", plistPath).Output()
	var config struct{ Label, BundleProgram, ProcessType string }
	if err != nil || json.Unmarshal(raw, &config) != nil ||
		config.Label != strings.TrimSuffix(filepath.Base(plistPath), ".plist") ||
		(config.BundleProgram != "Contents/MacOS/shioji" && config.BundleProgram != "Contents/MacOS/shioji-runtime") ||
		(filepath.Base(plistPath) == background.AppExecutionPlistName && config.BundleProgram != "Contents/MacOS/shioji") ||
		config.ProcessType != "Interactive" {
		return errors.New("Shioji 应用的后台服务配置无效")
	}
	programPath := filepath.Join(path, filepath.FromSlash(config.BundleProgram))
	progInfo, err := os.Lstat(programPath)
	if err != nil || !progInfo.Mode().IsRegular() || progInfo.Mode().Perm()&0111 == 0 {
		return errors.New("Shioji 应用缺少内嵌后台执行程序")
	}
	return nil
}

func appHostPlist(bundle string) string {
	return filepath.Join(bundle, "Contents", "Library", "LaunchAgents", background.AppExecutionPlist(bundle))
}

func appHostNetworkPlist(bundle string) string {
	return filepath.Join(bundle, "Contents", "Library", "LaunchAgents", background.AppNetworkPlistName)
}

// appHostExecutionBinary returns the verified executable inside Shioji.app
// configured by dev.shioji.app.agent.plist (Contents/MacOS/shioji in the
// unified single-binary layout, or Contents/MacOS/shioji-runtime on older
// bundles during upgrade handoff).
func appHostExecutionBinary(bundle string) string {
	plistPath := appHostPlist(bundle)
	raw, err := exec.Command("/usr/bin/plutil", "-convert", "json", "-o", "-", plistPath).Output()
	if err == nil {
		var config struct{ BundleProgram string }
		if json.Unmarshal(raw, &config) == nil &&
			(config.BundleProgram == "Contents/MacOS/shioji" || config.BundleProgram == "Contents/MacOS/shioji-runtime") {
			candidate := filepath.Join(bundle, filepath.FromSlash(config.BundleProgram))
			if info, err := os.Lstat(candidate); err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0111 != 0 {
				return candidate
			}
		}
	}
	legacy := filepath.Join(bundle, "Contents", "MacOS", "shioji-runtime")
	if info, err := os.Lstat(legacy); err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0111 != 0 {
		return legacy
	}
	return filepath.Join(bundle, "Contents", "MacOS", "shioji")
}

// verifyAppHostNetworkSupport confirms that bundle ships the unified
// dev.shioji.app.network.plist pointing at Contents/MacOS/shioji.
func verifyAppHostNetworkSupport(ctx context.Context, bundle string) error {
	plistPath := appHostNetworkPlist(bundle)
	plistInfo, err := os.Lstat(plistPath)
	if err != nil || !plistInfo.Mode().IsRegular() {
		return errors.New("Shioji 应用缺少网络后台服务配置")
	}
	raw, err := exec.CommandContext(ctx, "/usr/bin/plutil", "-convert", "json", "-o", "-", plistPath).Output()
	var config struct{ Label, BundleProgram string }
	if err != nil || json.Unmarshal(raw, &config) != nil ||
		config.Label != strings.TrimSuffix(background.AppNetworkPlistName, ".plist") ||
		config.BundleProgram != "Contents/MacOS/shioji" {
		return errors.New("Shioji 应用的网络后台服务配置无效")
	}
	return nil
}

func resolveAppHost(ctx context.Context, workerBinary string) string {
	var reference string
	if workerBinary != "" {
		reference = workerBinary
	} else {
		exe, err := os.Executable()
		if err != nil {
			return ""
		}
		reference = exe
	}
	expectedTeam, err := bundleSigningTeam(ctx, reference)
	if err != nil {
		return ""
	}
	enclosing := filepath.Clean(filepath.Join(filepath.Dir(reference), "..", ".."))
	if strings.HasSuffix(enclosing, ".app") && !isTransientAppPath(enclosing) && verifyAppHostBundle(ctx, enclosing, expectedTeam, true) == nil {
		return enclosing
	}
	candidates := make([]string, 0, len(appHostSearchDirs)+1)
	for _, dir := range appHostSearchDirs {
		if dir != "" {
			candidates = append(candidates, filepath.Join(dir, appBundleName))
		}
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		candidates = append(candidates, filepath.Join(home, "Applications", appBundleName))
	}
	for _, candidate := range candidates {
		if isTransientAppPath(candidate) {
			continue
		}
		if verifyAppHostBundle(ctx, candidate, expectedTeam, true) == nil {
			return candidate
		}
	}
	return ""
}

func verifyRuntimeBundle(ctx context.Context, path string) error {
	st, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !st.IsDir() {
		return errors.New("后台宿主必须是普通应用目录")
	}
	if err = exec.CommandContext(ctx, "/usr/bin/codesign", "--verify", "--deep", "--strict", path).Run(); err != nil {
		return errors.New("后台宿主签名校验失败")
	}
	id, err := exec.CommandContext(ctx, "/usr/libexec/PlistBuddy", "-c", "Print :CFBundleIdentifier", filepath.Join(path, "Contents", "Info.plist")).Output()
	if err != nil || strings.TrimSpace(string(id)) != "dev.shioji.runtime" {
		return errors.New("后台宿主身份不匹配")
	}
	return nil
}
func RuntimeService(ctx context.Context, directory, workerBinary string, enable bool) (domain.BackgroundService, error) {
	action := "status"
	if enable {
		action = "register"
	}
	return manageRuntimeService(ctx, directory, workerBinary, action)
}
func DisableRuntimeService(ctx context.Context, directory, workerBinary string) (domain.BackgroundService, error) {
	return manageRuntimeService(ctx, directory, workerBinary, "unregister")
}

// HasLegacyOnlyRuntimeRegistration reports whether a valid Shioji.app host is
// available on disk while the login item still uses a previous app or standalone agent.
func HasLegacyOnlyRuntimeRegistration(ctx context.Context, directory, workerBinary string) bool {
	expected, err := runtimeServiceDirectory()
	if err != nil || filepath.Clean(directory) != expected {
		return false
	}
	appHost := resolveAppHost(ctx, workerBinary)
	if appHost == "" {
		return false
	}
	appState, err := preferredAppExecutionStatus(ctx, appHost)
	if err != nil {
		return false
	}
	if background.AppExecutionPlist(appHost) == background.AppExecutionPlistName {
		old, err := runAppExecutionPlist(ctx, appHost, "status", background.AppPlistName)
		if err == nil && old.State == "enabled" {
			return true
		}
	}
	if appState.State == "enabled" || appState.State == "requiresApproval" {
		return false
	}
	legacyTarget := filepath.Join(filepath.Dir(expected), "Runtime", runtimeBundleName)
	if verifyRuntimeBundle(ctx, legacyTarget) != nil {
		return false
	}
	legacyState, err := runRuntimeHelper(ctx, filepath.Join(legacyTarget, "Contents", "MacOS", "shioji-runtime"), "status")
	return err == nil && legacyState.State == "enabled"
}

// cleanupIdleRuntimeReplaceStages removes any retained .runtime-replace-* or
// .execution-replace-* swap directories under runtimeRoot once no live process
// is executing inside them.
func cleanupIdleRuntimeReplaceStages(ctx context.Context, runtimeRoot string) {
	entries, err := os.ReadDir(runtimeRoot)
	if err != nil {
		return
	}
	for _, entry := range entries {
		name := entry.Name()
		if !entry.IsDir() || (!strings.HasPrefix(name, ".runtime-replace-") && !strings.HasPrefix(name, ".execution-replace-")) {
			continue
		}
		stagePath := filepath.Join(runtimeRoot, name)
		if hasLiveProcessUnder(stagePath) {
			continue
		}
		bundle := filepath.Join(stagePath, runtimeBundleName)
		if st, err := os.Lstat(bundle); err == nil && st.IsDir() {
			darwinLSRegister(ctx, "-u", bundle)
		}
		_ = os.RemoveAll(stagePath)
	}
}

func tryLockRuntimeInstall(runtimeRoot string) (*os.File, bool) {
	lockPath := filepath.Join(runtimeRoot, "execution-install.lock")
	fd, err := unix.Open(lockPath, unix.O_CREAT|unix.O_RDWR|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if err != nil {
		return nil, false
	}
	f := os.NewFile(uintptr(fd), "runtime cleanup lock")
	if err := unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB); err != nil {
		f.Close()
		return nil, false
	}
	return f, true
}

// cleanupIdleLegacyRuntimeBundle unregisters from LaunchServices and deletes
// ~/Library/Application Support/Shioji/Runtime/Shioji Runtime.app once no live
// process runs inside it and neither legacy login agent is still registered.
func cleanupIdleLegacyRuntimeBundle(ctx context.Context) {
	expected, err := runtimeServiceDirectory()
	if err != nil {
		return
	}
	runtimeRoot := filepath.Join(filepath.Dir(expected), "Runtime")
	if _, err := os.Lstat(runtimeRoot); err != nil {
		return
	}
	installLock, ok := tryLockRuntimeInstall(runtimeRoot)
	if !ok {
		return
	}
	defer installLock.Close()

	cleanupIdleRuntimeReplaceStages(ctx, runtimeRoot)
	legacyBundle := filepath.Join(runtimeRoot, runtimeBundleName)
	st, err := os.Lstat(legacyBundle)
	if err != nil || !st.IsDir() {
		pruneEmptyRuntimeRootLocked(runtimeRoot)
		return
	}
	if hasLiveProcessUnder(legacyBundle) {
		return
	}
	if verifyRuntimeBundle(ctx, legacyBundle) != nil {
		return
	}
	legacyBin := filepath.Join(legacyBundle, "Contents", "MacOS", "shioji-runtime")
	if execState, e := runRuntimeHelper(ctx, legacyBin, "status"); e != nil || execState.State == "enabled" || execState.State == "requiresApproval" {
		return
	}
	if netState, e := networkRegistration(ctx, legacyBin, "status"); e != nil || netState.State == "enabled" || netState.State == "requiresApproval" {
		return
	}
	if hasLiveProcessUnder(legacyBundle) {
		return
	}
	darwinLSRegister(ctx, "-u", legacyBundle)
	_ = os.RemoveAll(legacyBundle)
	pruneEmptyRuntimeRootLocked(runtimeRoot)
}

func pruneEmptyRuntimeRootLocked(runtimeRoot string) {
	entries, err := os.ReadDir(runtimeRoot)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if entry.Name() == "execution-install.lock" {
			continue
		}
		return
	}
	_ = os.Remove(filepath.Join(runtimeRoot, "execution-install.lock"))
	_ = os.Remove(runtimeRoot)
}

func pruneEmptyRuntimeRoot(runtimeRoot string) {
	if _, err := os.Lstat(runtimeRoot); err != nil {
		return
	}
	installLock, ok := tryLockRuntimeInstall(runtimeRoot)
	if !ok {
		return
	}
	defer installLock.Close()
	pruneEmptyRuntimeRootLocked(runtimeRoot)
}

// CleanupLegacyAppRuntimes performs thorough, best-effort post-upgrade cleanup
// and idle migration when running from a verified Shioji.app bundle:
//  1. Removes idle expanded legacy Runtime/Execution/<digest>/Shioji Runtime.app bundles
//     and any idle .runtime-replace-* / .execution-replace-* swap remnants.
//  2. Migrates an idle legacy dev.shioji.runtime.agent registration to dev.shioji.app.agent
//     without disturbing an actively running execution host.
//  3. Unregisters duplicate stale dev.shioji.runtime.agent / dev.shioji.network.agent
//     entries once Shioji.app owns those services, deletes superseded/idle
//     Runtime/Network/* bundles, and unregisters + deletes idle
//     Runtime/Shioji Runtime.app so only Shioji.app remains in LaunchServices.
func CleanupLegacyAppRuntimes(ctx context.Context, workerDir, networkDir, workerBinary string) {
	expectedWorker, err := runtimeServiceDirectory()
	if err != nil || filepath.Clean(workerDir) != expectedWorker {
		return
	}
	expectedNet, err := networkDefaultDirectory()
	if err != nil || filepath.Clean(networkDir) != expectedNet {
		return
	}
	runtimeRoot := filepath.Join(filepath.Dir(expectedWorker), "Runtime")
	if _, err := os.Lstat(runtimeRoot); err != nil {
		return
	}
	appHost := resolveAppHost(ctx, workerBinary)
	if appHost == "" {
		return
	}

	cleanupLegacyExecutionBundles(ctx, filepath.Join(runtimeRoot, "Execution"))
	cleanupIdleRuntimeReplaceStages(ctx, runtimeRoot)

	// Hold networkLaunchLock across both Runtime/Network cleanup and legacy
	// Shioji Runtime.app teardown so we never race with an in-flight Tailnet
	// network host startup or handoff. Query appNetState after acquiring the
	// lock so a concurrent startup migration is immediately observed.
	var netLock *os.File
	if st, err := os.Lstat(networkDir); err == nil && st.IsDir() {
		lock, lErr := networkLaunchLock(ctx, networkDir)
		if lErr == nil {
			netLock = lock
			defer netLock.Close()
		}
	}
	appExecState, _ := runAppBackgroundHelper(ctx, appHost, "status")
	var appNetState domain.BackgroundService
	if verifyAppHostNetworkSupport(ctx, appHost) == nil {
		appNetState, _ = networkRegistration(ctx, filepath.Join(appHost, "Contents", "MacOS", "shioji"), "status")
	}
	if netLock != nil {
		if appNetState.State == "enabled" {
			unregisterStaleLegacyNetworkAgents(ctx, networkDir)
			cleanupLegacyNetworkRuntimes(ctx)
		} else {
			cleanupSupersededLegacyNetworkRuntimes(ctx, networkDir)
		}
	} else if appNetState.State == "enabled" {
		if _, err := os.Lstat(networkDir); os.IsNotExist(err) {
			cleanupLegacyNetworkRuntimes(ctx)
		}
	}

	legacyBundle := filepath.Join(runtimeRoot, runtimeBundleName)
	if st, err := os.Lstat(legacyBundle); err == nil && st.IsDir() && !hasLiveProcessUnder(legacyBundle) && verifyRuntimeBundle(ctx, legacyBundle) == nil {
		legacyBin := filepath.Join(legacyBundle, "Contents", "MacOS", "shioji-runtime")
		if appNetState.State == "enabled" {
			if netState, err := networkRegistration(ctx, legacyBin, "status"); err == nil && (netState.State == "enabled" || netState.State == "requiresApproval") {
				_, _ = networkRegistration(ctx, legacyBin, "unregister")
			}
		}
		// Only migrate or unregister the legacy execution agent while no local
		// worker or installer holds the supervisor control lease.
		workerIdle := true
		var workerLease *os.File
		if wst, err := os.Lstat(workerDir); err == nil && wst.IsDir() {
			if lease, lErr := supervisor.AcquireLease(workerDir); lErr == nil {
				workerLease = lease
			} else {
				workerIdle = false
			}
		}
		if workerIdle {
			if !hasLiveProcessUnder(legacyBundle) {
				if execState, err := runRuntimeHelper(ctx, legacyBin, "status"); err == nil {
					switch {
					case execState.State == "enabled" && appExecState.State != "enabled" && appExecState.State != "requiresApproval":
						if _, mErr := manageAppBackgroundService(ctx, appHost, legacyBundle, "register"); mErr == nil {
							appExecState, _ = runAppBackgroundHelper(ctx, appHost, "status")
						}
					case (execState.State == "enabled" || execState.State == "requiresApproval") && appExecState.State == "enabled":
						_, _ = runRuntimeHelper(ctx, legacyBin, "unregister")
					}
				}
			}
			if workerLease != nil {
				workerLease.Close()
			}
		}
		cleanupIdleLegacyRuntimeBundle(ctx)
	}
	pruneEmptyRuntimeRoot(runtimeRoot)
}

// StartRuntimeService wakes the already-approved login agent without replacing
// a running instance. The caller has checked its SMAppService status.
func StartRuntimeService(ctx context.Context, directory, workerBinary string) error {
	if HasLegacyOnlyRuntimeRegistration(ctx, directory, workerBinary) {
		lease, err := supervisor.AcquireLease(directory)
		if errors.Is(err, supervisor.ErrOwned) {
			return nil
		}
		if err != nil {
			return err
		}
		defer lease.Close()
		if HasLegacyOnlyRuntimeRegistration(ctx, directory, workerBinary) {
			state, err := RuntimeService(ctx, directory, workerBinary, true)
			if err != nil {
				return err
			}
			if state.State == "requiresApproval" {
				return errors.New("请在系统设置的登录项与扩展中允许 Shioji 执行服务")
			}
			if state.State != "enabled" {
				return errors.New("后台执行服务迁移尚未启用")
			}
		}
	}
	plist := activeExecutionAgentPlist(ctx, directory, workerBinary)
	return startLaunchdService(ctx, plist, false)
}

func activeExecutionAgentPlist(ctx context.Context, directory, workerBinary string) string {
	expected, err := runtimeServiceDirectory()
	if err == nil && (directory == "" || filepath.Clean(directory) == expected) {
		if appHost := resolveAppHost(ctx, workerBinary); appHost != "" {
			if state, err := preferredAppExecutionStatus(ctx, appHost); err == nil && state.State == "enabled" {
				return background.AppExecutionPlist(appHost)
			}
		}
	}
	return background.PlistName
}

func startLaunchdService(ctx context.Context, plistName string, kill bool) error {
	label := strings.TrimSuffix(plistName, ".plist")
	target := fmt.Sprintf("gui/%d/%s", os.Getuid(), label)
	args := []string{"kickstart"}
	if kill {
		args = append(args, "-k")
	}
	args = append(args, target)
	if err := exec.CommandContext(ctx, "/bin/launchctl", args...).Run(); err != nil {
		return fmt.Errorf("无法启动系统后台执行服务：%w", err)
	}
	return nil
}

func runtimeServiceDirectory() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "Library", "Application Support", "Shioji", "worker"), nil
}

func manageAppBackgroundService(ctx context.Context, appHost, legacyTarget, action string) (domain.BackgroundService, error) {
	legacyBin := filepath.Join(legacyTarget, "Contents", "MacOS", "shioji-runtime")
	hasLegacy := verifyRuntimeBundle(ctx, legacyTarget) == nil
	switch action {
	case "status":
		appState, err := runAppBackgroundHelper(ctx, appHost, "status")
		if err != nil {
			return appState, err
		}
		if appState.State == "enabled" || appState.State == "requiresApproval" {
			return appState, nil
		}
		if hasLegacy {
			legacyState, lErr := runRuntimeHelper(ctx, legacyBin, "status")
			if lErr == nil && (legacyState.State == "enabled" || legacyState.State == "requiresApproval") {
				return legacyState, nil
			}
		}
		if appState.State == "notFound" {
			appState.State = "notRegistered"
		}
		return appState, nil
	case "register":
		if hasLegacy {
			legacyState, lErr := runRuntimeHelper(ctx, legacyBin, "status")
			if lErr != nil {
				return legacyState, lErr
			}
			if legacyState.State == "enabled" || legacyState.State == "requiresApproval" {
				legacyState, lErr = runRuntimeHelper(ctx, legacyBin, "unregister")
				if lErr != nil {
					return legacyState, lErr
				}
				if legacyState.State != "notRegistered" && legacyState.State != "notFound" {
					return legacyState, errors.New("旧后台宿主注销尚未完成，请重试")
				}
			}
		}
		state, err := runAppBackgroundHelper(ctx, appHost, "register")
		if err == nil && state.State == "enabled" {
			cleanupIdleLegacyRuntimeBundle(ctx)
		}
		return state, err
	case "unregister":
		appState, appErr := runAppBackgroundHelper(ctx, appHost, "unregister")
		if appErr != nil {
			return appState, appErr
		}
		if appState.State != "notRegistered" && appState.State != "notFound" {
			return appState, errors.New("后台服务注销尚未完成")
		}
		if hasLegacy {
			legacyState, lErr := runRuntimeHelper(ctx, legacyBin, "status")
			if lErr != nil {
				return legacyState, lErr
			}
			if legacyState.State == "enabled" || legacyState.State == "requiresApproval" {
				legacyState, lErr = runRuntimeHelper(ctx, legacyBin, "unregister")
				if lErr != nil {
					return legacyState, lErr
				}
				if legacyState.State != "notRegistered" && legacyState.State != "notFound" {
					return legacyState, errors.New("旧后台宿主注销尚未完成")
				}
			}
		}
		cleanupIdleLegacyRuntimeBundle(ctx)
		return domain.BackgroundService{Format: 1, State: "notRegistered"}, nil
	default:
		return domain.BackgroundService{Format: 1, State: "failed"}, errors.New("未知后台服务操作")
	}
}

func manageRuntimeService(ctx context.Context, directory, workerBinary, action string) (domain.BackgroundService, error) {
	enable := action == "register"
	none := domain.BackgroundService{Format: 1, State: "notInstalled", NotStarted: true}
	expected, err := runtimeServiceDirectory()
	if err != nil {
		return none, err
	}
	if filepath.Clean(directory) != expected {
		return domain.BackgroundService{Format: 1, State: "unavailable", Message: "隔离开发目录不注册系统后台服务"}, nil
	}
	root := filepath.Join(filepath.Dir(expected), "Runtime")
	target := filepath.Join(root, runtimeBundleName)
	if appHost := resolveAppHost(ctx, workerBinary); appHost != "" {
		return manageAppBackgroundService(ctx, appHost, target, action)
	}
	if _, err = os.Lstat(target); os.IsNotExist(err) {
		if !enable {
			return none, nil
		}
		source, cleanup, err := prepareBundledRuntimeSource(ctx, workerBinary)
		if err != nil {
			return none, err
		}
		defer cleanup()
		if _, err = installStandaloneRuntimeBundle(ctx, root, source); err != nil {
			return none, err
		}
	} else if err != nil {
		return none, err
	}
	if err = verifyRuntimeBundle(ctx, target); err != nil {
		return none, err
	}
	return runRuntimeHelper(ctx, filepath.Join(target, "Contents", "MacOS", "shioji-runtime"), action)
}

func runAppBackgroundHelper(ctx context.Context, appBundle, action string) (domain.BackgroundService, error) {
	return runBackgroundCommand(ctx, filepath.Join(appBundle, "Contents", "MacOS", "shioji"), background.HelperArgument, "--action", action)
}

func preferredAppExecutionStatus(ctx context.Context, appBundle string) (domain.BackgroundService, error) {
	if plist := background.AppExecutionPlist(appBundle); plist == background.AppExecutionPlistName {
		return runAppExecutionPlist(ctx, appBundle, "status", plist)
	}
	return runAppBackgroundHelper(ctx, appBundle, "status")
}

func runAppExecutionPlist(ctx context.Context, appBundle, action, plist string) (domain.BackgroundService, error) {
	return runBackgroundCommand(ctx, filepath.Join(appBundle, "Contents", "MacOS", "shioji"), background.HelperArgument, "--action", action, "--plist", plist)
}

func runRuntimeHelper(ctx context.Context, path, action string) (domain.BackgroundService, error) {
	return runBackgroundCommand(ctx, path, "--action", action)
}

func runBackgroundCommand(ctx context.Context, path string, args ...string) (domain.BackgroundService, error) {
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	var output, diagnostic bytes.Buffer
	cmd.Stdout = &boundedWriter{w: &output, remaining: 8192}
	cmd.Stderr = &boundedWriter{w: &diagnostic, remaining: 2048}
	if err := cmd.Start(); err != nil {
		return domain.BackgroundService{Format: 1, NotStarted: true}, err
	}
	err := cmd.Wait()
	var result domain.BackgroundService
	if decodeErr := json.Unmarshal(output.Bytes(), &result); decodeErr != nil {
		return result, fmt.Errorf("后台宿主未返回有效状态：%s", strings.TrimSpace(diagnostic.String()))
	}
	if result.Format != 1 {
		return result, errors.New("后台宿主格式不兼容，请先更新 Shioji")
	}
	if err != nil {
		return result, fmt.Errorf("后台服务操作失败：%s", result.Message)
	}
	return result, nil
}
func (s SSH) RuntimeService(ctx context.Context, workerBinary string, enable bool) (domain.BackgroundService, error) {
	action := "status"
	if enable {
		action = "register"
	}
	return s.manageRuntimeService(ctx, workerBinary, action)
}
func (s SSH) DisableRuntimeService(ctx context.Context, workerBinary string) (domain.BackgroundService, error) {
	return s.manageRuntimeService(ctx, workerBinary, "unregister")
}
func (s SSH) manageRuntimeService(ctx context.Context, workerBinary, action string) (domain.BackgroundService, error) {
	if !filepath.IsAbs(s.StateDirectory) || strings.ContainsAny(s.StateDirectory, "\x00\r\n") {
		return domain.BackgroundService{}, errors.New("请重新检查设备执行服务目录")
	}
	team := ""
	if t, err := bundleSigningTeam(ctx, workerBinary); err == nil {
		if t == "" {
			team = "not set"
		} else {
			team = t
		}
	}
	remote := RemoteWorker{Directory: s.StateDirectory, Worker: s.Worker, LinuxArch: s.LinuxArch, TeamID: team, Run: func(ctx context.Context, command string, input io.Reader, output, diagnostics io.Writer) (int, error) {
		cmd, err := s.command(ctx, command)
		if err != nil {
			return -1, err
		}
		cmd.Stdin, cmd.Stdout, cmd.Stderr = input, output, diagnostics
		err = cmd.Run()
		return cmd.ProcessState.ExitCode(), err
	}}
	return remote.RuntimeRegistration(ctx, action, func(ctx context.Context) (io.ReadCloser, string, error) {
		return openRuntimeArtifact(ctx, workerBinary)
	})
}

// openRuntimeArtifact streams the pre-built Resources/shioji-runtime.tar
// archive when bundled (avoiding any expanded nested .app inside Shioji.app),
// falling back to archiving Resources/Shioji Runtime.app for legacy/dev trees.
func openRuntimeArtifact(ctx context.Context, workerBinary string) (io.ReadCloser, string, error) {
	archivePath := bundledRuntimeArchive(workerBinary)
	if st, err := os.Lstat(archivePath); err == nil && st.Mode().IsRegular() {
		digest, err := runtimebuild.Digest(archivePath)
		if err != nil {
			return nil, "", err
		}
		file, err := os.Open(archivePath)
		return file, digest, err
	}
	return archiveRuntimeBundle(ctx, bundledRuntime(workerBinary))
}

func archiveRuntimeBundle(ctx context.Context, path string) (io.ReadCloser, string, error) {
	if err := verifyRuntimeBundle(ctx, path); err != nil {
		return nil, "", err
	}
	if err := filepath.WalkDir(path, func(_ string, d os.DirEntry, err error) error {
		if err == nil && d.Type()&os.ModeSymlink != 0 {
			return errors.New("后台宿主含不支持的符号链接")
		}
		return err
	}); err != nil {
		return nil, "", err
	}
	temp, err := os.CreateTemp("", "shioji-runtime-*.tar")
	if err != nil {
		return nil, "", err
	}
	defer os.Remove(temp.Name())
	temp.Close()
	if err = exec.CommandContext(ctx, "/usr/bin/tar", "-cf", temp.Name(), "-C", path, ".").Run(); err != nil {
		return nil, "", err
	}
	digest, err := runtimebuild.Digest(temp.Name())
	if err != nil {
		return nil, "", err
	}
	file, err := os.Open(temp.Name())
	return file, digest, err
}

// Called only after explicit background disable; this is a new idle owner, not a
// replay of user input. Wait for launchd's old owner to finish before returning.
func EnsureDetachedWorker(ctx context.Context, directory, binary, deviceID string, remote *SSH) error {
	for {
		var info WorkerInfo
		var err error
		if remote == nil {
			info, err = EnsureLocalWorker(ctx, directory, binary, ExistingCodex())
		} else {
			prefix := "/usr/bin/codesign --verify --strict " + shellQuote(remote.Worker) + " && "
			if remote.LinuxArch != "" {
				prefix = ""
			}
			cmd, e := remote.command(ctx, prefix+shellQuote(remote.Worker)+" --ensure --state-dir "+shellQuote(remote.StateDirectory))
			if e != nil {
				return e
			}
			data, e := cmd.Output()
			err = e
			if err == nil {
				err = json.Unmarshal(data, &info)
			}
		}
		if err == nil && info.DeviceID != deviceID {
			return errors.New("后台服务关闭后设备身份改变，请重新核对")
		}
		if err == nil && info.Build != nil && !info.Build.Managed {
			return nil
		}
		timer := time.NewTimer(150 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}
