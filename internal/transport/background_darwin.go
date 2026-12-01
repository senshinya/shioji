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
	"strings"
	"syscall"
	"time"
)

const (
	runtimeBundleName = "Shioji Runtime.app"
	appBundleName     = "Shioji.app"
	appBundleID       = "dev.shioji.app"
)

var appHostSearchDirs = []string{"/Applications"}

func bundledRuntime(workerBinary string) string {
	return filepath.Clean(filepath.Join(filepath.Dir(workerBinary), "..", "Resources", runtimeBundleName))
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
	for _, rel := range []string{
		filepath.Join("Contents", "MacOS", "shioji"),
		filepath.Join("Contents", "MacOS", "shioji-runtime"),
	} {
		entry := filepath.Join(path, rel)
		info, err := os.Lstat(entry)
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 {
			return errors.New("Shioji 应用缺少内嵌后台执行程序")
		}
	}
	plistPath := appHostPlist(path)
	plistInfo, err := os.Lstat(plistPath)
	if err != nil || !plistInfo.Mode().IsRegular() {
		return errors.New("Shioji 应用缺少后台服务配置")
	}
	raw, err := exec.CommandContext(ctx, "/usr/bin/plutil", "-convert", "json", "-o", "-", plistPath).Output()
	var config struct{ Label, BundleProgram, ProcessType string }
	if err != nil || json.Unmarshal(raw, &config) != nil ||
		config.Label != strings.TrimSuffix(background.AppPlistName, ".plist") ||
		config.BundleProgram != "Contents/MacOS/shioji-runtime" ||
		config.ProcessType != "Interactive" {
		return errors.New("Shioji 应用的后台服务配置无效")
	}
	return nil
}

func appHostPlist(bundle string) string {
	return filepath.Join(bundle, "Contents", "Library", "LaunchAgents", background.AppPlistName)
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
// available on disk while the active login item is still registered solely under
// the legacy standalone Shioji Runtime.app bundle.
func HasLegacyOnlyRuntimeRegistration(ctx context.Context, directory, workerBinary string) bool {
	expected, err := runtimeServiceDirectory()
	if err != nil || filepath.Clean(directory) != expected {
		return false
	}
	appHost := resolveAppHost(ctx, workerBinary)
	if appHost == "" {
		return false
	}
	appState, err := runAppBackgroundHelper(ctx, appHost, "status")
	if err != nil || appState.State == "enabled" || appState.State == "requiresApproval" {
		return false
	}
	legacyTarget := filepath.Join(filepath.Dir(expected), "Runtime", runtimeBundleName)
	if verifyRuntimeBundle(ctx, legacyTarget) != nil {
		return false
	}
	legacyState, err := runRuntimeHelper(ctx, filepath.Join(legacyTarget, "Contents", "MacOS", "shioji-runtime"), "status")
	return err == nil && legacyState.State == "enabled"
}

// StartRuntimeService wakes the already-approved login agent without replacing
// a running instance. The caller has checked its SMAppService status.
func StartRuntimeService(ctx context.Context, directory, workerBinary string) error {
	plist := activeExecutionAgentPlist(ctx, directory, workerBinary)
	return startLaunchdService(ctx, plist, false)
}

func activeExecutionAgentPlist(ctx context.Context, directory, workerBinary string) string {
	expected, err := runtimeServiceDirectory()
	if err == nil && (directory == "" || filepath.Clean(directory) == expected) {
		if appHost := resolveAppHost(ctx, workerBinary); appHost != "" {
			if state, err := runAppBackgroundHelper(ctx, appHost, "status"); err == nil && state.State == "enabled" {
				return background.AppPlistName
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
		return runAppBackgroundHelper(ctx, appHost, "register")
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
		source := bundledRuntime(workerBinary)
		if err = verifyRuntimeBundle(ctx, source); err != nil {
			return none, err
		}
		if err = os.MkdirAll(root, 0700); err != nil {
			return none, err
		}
		st, err := os.Lstat(root)
		if err != nil || !st.IsDir() {
			return none, errors.New("后台宿主目录不安全")
		}
		stage, err := os.MkdirTemp(root, ".runtime-*")
		if err != nil {
			return none, err
		}
		defer os.RemoveAll(stage)
		copied := filepath.Join(stage, runtimeBundleName)
		if err = exec.CommandContext(ctx, "/usr/bin/ditto", source, copied).Run(); err != nil {
			return none, err
		}
		if err = verifyRuntimeBundle(ctx, copied); err != nil {
			return none, err
		}
		if _, e := os.Lstat(target); !os.IsNotExist(e) {
			return none, errors.New("后台宿主已变化，请重新检测")
		}
		if err = os.Rename(copied, target); err != nil {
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
	remote := RemoteWorker{Directory: s.StateDirectory, Worker: s.Worker, TeamID: team, Run: func(ctx context.Context, command string, input io.Reader, output, diagnostics io.Writer) (int, error) {
		cmd, err := s.command(ctx, command)
		if err != nil {
			return -1, err
		}
		cmd.Stdin, cmd.Stdout, cmd.Stderr = input, output, diagnostics
		err = cmd.Run()
		return cmd.ProcessState.ExitCode(), err
	}}
	return remote.RuntimeRegistration(ctx, action, func(ctx context.Context) (io.ReadCloser, string, error) {
		return archiveRuntimeBundle(ctx, bundledRuntime(workerBinary))
	})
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
			cmd, e := remote.command(ctx, "/usr/bin/codesign --verify --strict "+shellQuote(remote.Worker)+" && "+shellQuote(remote.Worker)+" --ensure --state-dir "+shellQuote(remote.StateDirectory))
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
