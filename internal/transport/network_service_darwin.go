//go:build darwin && !ios

package transport

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/egoist/mygo"
	"golang.org/x/sys/unix"
	"shioji/internal/background"
	"shioji/internal/diagram"
	"shioji/internal/domain"
	"shioji/internal/runtimebuild"
	"shioji/internal/tailnet"
)

type networkClientMarker struct {
	Version int
	PID     int
	Sec     int64
	Usec    int32
}

func registerNetworkClient(directory string, p WorkerProcessIdentity) (func(), error) {
	if err := os.MkdirAll(directory, 0700); err != nil {
		return nil, err
	}
	st, err := os.Lstat(directory)
	if err != nil {
		return nil, err
	}
	owner, ok := st.Sys().(*syscall.Stat_t)
	if !st.IsDir() || !ok || owner.Uid != uint32(os.Getuid()) {
		return nil, errors.New("网络身份目录不安全")
	}
	if err = os.Chmod(directory, 0700); err != nil {
		return nil, err
	}
	root := filepath.Join(directory, "clients")
	if err = os.MkdirAll(root, 0700); err != nil {
		return nil, err
	}
	st, err = os.Lstat(root)
	if err != nil || !st.IsDir() || st.Mode().Perm() != 0700 {
		return nil, errors.New("网络客户端目录不安全")
	}
	marker := networkClientMarker{1, p.PID, p.Sec, p.Usec}
	data, _ := json.Marshal(marker)
	f, err := os.CreateTemp(root, ".client-")
	if err != nil {
		return nil, err
	}
	temp := f.Name()
	defer os.Remove(temp)
	if _, err = f.Write(data); err != nil {
		f.Close()
		return nil, err
	}
	if err = f.Close(); err != nil {
		return nil, err
	}
	path := filepath.Join(root, strconv.Itoa(p.PID)+".json")
	if err = os.Rename(temp, path); err != nil {
		return nil, err
	}
	return func() { os.Remove(path) }, nil
}

func RegisterNetworkClient(directory string) (func(), error) {
	p, err := WorkerProcess(os.Getpid())
	if err != nil {
		return nil, err
	}
	return registerNetworkClient(directory, p)
}

func legacyNetworkOwner(p WorkerProcessIdentity, directory string) bool {
	name := filepath.Base(p.Executable)
	if p.UID != uint32(os.Getuid()) || !strings.HasPrefix(name, "shioji") || strings.Contains(name, "worker") || strings.Contains(name, "runtime") {
		return false
	}
	if len(p.Arguments) > 1 {
		args := p.Arguments[1:]
		if background.IsHelper(args) || background.IsRuntimeHostArgs(args) || diagram.IsHelper(args) || mygo.IsUpdateHelper(args) {
			return false
		}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return true
	}
	state := filepath.Join(home, "Library", "Application Support", "Shioji", "client", "state.json")
	for i, a := range p.Arguments {
		if (a == "--client-state" || a == "-client-state") && i+1 < len(p.Arguments) {
			state = p.Arguments[i+1]
		}
		if strings.HasPrefix(a, "--client-state=") {
			state = strings.TrimPrefix(a, "--client-state=")
		} else if strings.HasPrefix(a, "-client-state=") {
			state = strings.TrimPrefix(a, "-client-state=")
		}
	}
	// Old relative launch arguments cannot safely be interpreted in the
	// helper's CWD. Require that old process to exit rather than guessing.
	if filepath.IsAbs(state) {
		abs, _ := filepath.Abs(directory)
		if filepath.Join(filepath.Dir(state), "tailnet") != abs {
			return false
		}
	}
	path := filepath.Join(directory, "clients", strconv.Itoa(p.PID)+".json")
	var marker networkClientMarker
	f, e := os.Open(path)
	if e == nil {
		defer f.Close()
		st, e := f.Stat()
		if e == nil && st.Size() < 4096 && json.NewDecoder(f).Decode(&marker) == nil && marker.Version == 1 && marker.PID == p.PID && marker.Sec == p.Sec && marker.Usec == p.Usec {
			return false
		}
	}
	return true
}

// Older GUI versions do not participate in flock. Refuse their matching
// profile until they exit; do not take a free new lock as proof of no old node.
func CheckLegacyNetworkOwners(directory string) error {
	processes, err := unix.SysctlKinfoProcSlice("kern.proc.all")
	if err != nil {
		return err
	}
	for _, info := range processes {
		if info.Eproc.Ucred.Uid != uint32(os.Getuid()) {
			continue
		}
		p, e := WorkerProcess(int(info.Proc.P_pid))
		if e != nil {
			continue
		}
		if legacyNetworkOwner(p, directory) {
			return tailnet.ErrOwned
		}
	}
	return nil
}

func networkDefaultDirectory() (string, error) {
	home, err := os.UserHomeDir()
	return filepath.Join(home, "Library", "Application Support", "Shioji", "client", "tailnet"), err
}

func inspectNetworkRuntime(ctx context.Context, binary string) error {
	if err := exec.CommandContext(ctx, "/usr/bin/codesign", "--verify", "--strict", binary).Run(); err != nil {
		return errors.New("网络后台宿主签名校验失败")
	}
	cmd := exec.CommandContext(ctx, binary, "--network-describe")
	var output bytes.Buffer
	cmd.Stdout = &boundedWriter{w: &output, remaining: 8192}
	cmd.Stderr = io.Discard
	if err := cmd.Run(); err != nil {
		return errors.New("后台宿主不支持独立网络服务，请更新应用")
	}
	var info struct {
		Version int
		Role    string
	}
	if json.Unmarshal(output.Bytes(), &info) != nil || info.Version != 1 || info.Role != "network" {
		return errors.New("网络后台宿主版本不兼容")
	}
	return nil
}

// isAppHostNetworkBinary reports whether binary is the main executable of a
// verified Shioji.app bundle that ships dev.shioji.app.network.plist and shares
// this process's signing team.
func isAppHostNetworkBinary(ctx context.Context, binary string) bool {
	if filepath.Base(binary) != "shioji" {
		return false
	}
	bundle := filepath.Clean(filepath.Join(filepath.Dir(binary), "..", ".."))
	if binary != filepath.Join(bundle, "Contents", "MacOS", "shioji") || isTransientAppPath(bundle) {
		return false
	}
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	expectedTeam, err := bundleSigningTeam(ctx, exe)
	if err != nil {
		return false
	}
	if err := verifyAppHostBundle(ctx, bundle, expectedTeam, true); err != nil {
		return false
	}
	return verifyAppHostNetworkSupport(ctx, bundle) == nil
}

// resolveNetworkHost prefers the installed Shioji.app single binary so Tailnet
// background networking shares dev.shioji.app's Local Network privacy identity
// without duplicating or scattering extra .app bundles. When no Shioji.app
// with dev.shioji.app.network.plist is available, it falls back to installing
// the standalone Shioji Runtime.app at the fixed Runtime path via RENAME_SWAP.
func installNetworkRuntime(ctx context.Context, workerBinary string) (string, error) {
	if appHost := resolveAppHost(ctx, workerBinary); appHost != "" && verifyAppHostNetworkSupport(ctx, appHost) == nil {
		appBin := filepath.Join(appHost, "Contents", "MacOS", "shioji")
		if err := inspectNetworkRuntime(ctx, appBin); err == nil {
			return appBin, nil
		}
	}
	source, cleanup, err := prepareBundledRuntimeSource(ctx, workerBinary)
	if err != nil {
		return "", err
	}
	defer cleanup()
	sourceBin := filepath.Join(source, "Contents", "MacOS", "shioji-runtime")
	if err := inspectNetworkRuntime(ctx, sourceBin); err != nil {
		return "", err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	root := filepath.Join(home, "Library", "Application Support", "Shioji", "Runtime")
	target, err := installStandaloneRuntimeBundle(ctx, root, source)
	if err != nil {
		return "", err
	}
	return filepath.Join(target, "Contents", "MacOS", "shioji-runtime"), nil
}

// prepareBundledRuntimeSource returns a verified Shioji Runtime.app directory
// sourced either from an expanded Resources/Shioji Runtime.app (legacy/dev) or
// extracted from Resources/shioji-runtime.tar into a temporary staging folder.
func prepareBundledRuntimeSource(ctx context.Context, workerBinary string) (string, func(), error) {
	dirSource := bundledRuntime(workerBinary)
	if st, err := os.Lstat(dirSource); err == nil && st.IsDir() {
		if err := verifyRuntimeBundle(ctx, dirSource); err != nil {
			return "", nil, err
		}
		return dirSource, func() {}, nil
	}
	archivePath := bundledRuntimeArchive(workerBinary)
	st, err := os.Lstat(archivePath)
	if err != nil || !st.Mode().IsRegular() {
		return "", nil, errors.New("缺少签名后台宿主，请更新 Shioji")
	}
	tmp, err := os.MkdirTemp("", "shioji-runtime-extract-*")
	if err != nil {
		return "", nil, err
	}
	cleanup := func() { _ = os.RemoveAll(tmp) }
	bundle := filepath.Join(tmp, runtimeBundleName)
	if err := os.Mkdir(bundle, 0700); err != nil {
		cleanup()
		return "", nil, err
	}
	if err := exec.CommandContext(ctx, "/usr/bin/tar", "-xf", archivePath, "-C", bundle).Run(); err != nil {
		cleanup()
		return "", nil, errors.New("无法解压签名后台宿主")
	}
	if err := verifyRuntimeBundle(ctx, bundle); err != nil {
		cleanup()
		return "", nil, err
	}
	return bundle, cleanup, nil
}

// installStandaloneRuntimeBundle atomically installs or updates the single
// fixed Runtime/Shioji Runtime.app bundle using RENAME_SWAP and refreshes
// LaunchServices so macOS does not observe an uninstall window.
func installStandaloneRuntimeBundle(ctx context.Context, root, source string) (string, error) {
	if err := os.MkdirAll(root, 0700); err != nil {
		return "", err
	}
	target := filepath.Join(root, runtimeBundleName)
	fd, err := unix.Open(filepath.Join(root, "execution-install.lock"), unix.O_CREAT|unix.O_RDWR|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if err != nil {
		return "", err
	}
	lock := os.NewFile(uintptr(fd), "standalone runtime installation")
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
	sourceDigest, err := runtimebuild.Digest(filepath.Join(source, "Contents", "MacOS", "shioji-runtime"))
	if err != nil {
		return "", err
	}
	existing, err := os.Lstat(target)
	if err == nil {
		if !existing.IsDir() {
			return "", errors.New("后台宿主路径不是普通应用目录")
		}
		if verifyRuntimeBundle(ctx, target) == nil {
			if currentDigest, e := runtimebuild.Digest(filepath.Join(target, "Contents", "MacOS", "shioji-runtime")); e == nil && currentDigest == sourceDigest {
				return target, nil
			}
		}
	} else if !os.IsNotExist(err) {
		return "", err
	}
	stage, err := os.MkdirTemp(root, ".runtime-replace-")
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
	return target, nil
}

func networkPreflight(ctx context.Context, binary, directory string, explicit bool) error {
	args := []string{"--network-preflight", "--network-dir", directory}
	if explicit {
		args = append(args, "--network-authorize")
	}
	cmd := exec.CommandContext(ctx, binary, args...)
	var output bytes.Buffer
	cmd.Stdout = &boundedWriter{w: &output, remaining: 8192}
	cmd.Stderr = &boundedWriter{w: &output, remaining: 2048}
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("网络身份预检未完成：%w", tailnet.ErrUserAction)
	}
	var result struct {
		Version int
		Ready   bool
	}
	if json.Unmarshal(output.Bytes(), &result) != nil || result.Version != 1 || !result.Ready {
		return errors.New("网络身份预检未返回有效状态")
	}
	return nil
}

func networkAgentPlistForBinary(binary string) string {
	if filepath.Base(binary) == "shioji" {
		return background.AppNetworkPlistName
	}
	return background.NetworkPlistName
}

func networkRegistration(ctx context.Context, binary, action string) (domain.BackgroundService, error) {
	var args []string
	if filepath.Base(binary) == "shioji" {
		args = []string{background.HelperArgument, "--action", action, "--plist", background.AppNetworkPlistName}
	} else {
		args = []string{"--action", action, "--plist", background.NetworkPlistName}
	}
	cmd := exec.CommandContext(ctx, binary, args...)
	var output bytes.Buffer
	cmd.Stdout = &boundedWriter{w: &output, remaining: 8192}
	cmd.Stderr = io.Discard
	err := cmd.Run()
	var result domain.BackgroundService
	if json.Unmarshal(output.Bytes(), &result) != nil || result.Format != 1 {
		return result, errors.New("网络后台服务未返回有效状态")
	}
	if err != nil {
		return result, errors.New("网络后台服务注册失败")
	}
	return result, nil
}

func networkLaunchLock(ctx context.Context, directory string) (*os.File, error) {
	fd, err := unix.Open(filepath.Join(directory, "launch.lock"), unix.O_CREAT|unix.O_RDWR|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), "network-launch")
	for {
		if err = unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB); err == nil {
			return f, nil
		}
		if !errors.Is(err, unix.EWOULDBLOCK) {
			f.Close()
			return nil, err
		}
		timer := time.NewTimer(20 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			f.Close()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
}

func networkPeerPID(conn net.Conn) (int, error) {
	u, ok := conn.(*net.UnixConn)
	if !ok {
		return 0, errors.New("网络服务需要本机 Unix 连接")
	}
	raw, err := u.SyscallConn()
	if err != nil {
		return 0, err
	}
	var pid int
	var inner error
	err = raw.Control(func(fd uintptr) { pid, inner = unix.GetsockoptInt(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERPID) })
	if err != nil {
		return 0, err
	}
	return pid, inner
}

func networkHostProcess(p WorkerProcessIdentity, directory string) bool {
	serve := false
	for _, a := range p.Arguments {
		clean := strings.TrimLeft(a, "-")
		if clean == "network-serve" || clean == "network-serve=true" {
			serve = true
		}
	}
	if !serve {
		return false
	}
	dir := ""
	for i, a := range p.Arguments {
		clean := strings.TrimLeft(a, "-")
		if clean == "network-dir" && i+1 < len(p.Arguments) {
			dir = p.Arguments[i+1]
		}
		if strings.HasPrefix(clean, "network-dir=") {
			dir = strings.TrimPrefix(clean, "network-dir=")
		}
	}
	if dir == "" {
		dir, _ = networkDefaultDirectory()
	}
	return dir == directory
}

type networkHostSelection struct {
	Version        int
	Binary, Digest string
}

func readNetworkHostSelectionRaw(directory string) (networkHostSelection, error) {
	var selected networkHostSelection
	data, err := os.ReadFile(filepath.Join(directory, "network-host.json"))
	if err != nil {
		return selected, err
	}
	if len(data) > 4096 || json.Unmarshal(data, &selected) != nil || selected.Version != 1 || !filepath.IsAbs(selected.Binary) {
		return selected, errors.New("网络宿主记录无效")
	}
	return selected, nil
}

func readNetworkHostSelection(directory string) (networkHostSelection, error) {
	selected, err := readNetworkHostSelectionRaw(directory)
	if err != nil {
		return selected, err
	}
	digest, err := runtimebuild.Digest(selected.Binary)
	if err != nil || digest != selected.Digest {
		return selected, errors.New("网络宿主记录内容已改变")
	}
	return selected, nil
}
func saveNetworkHostSelection(directory, binary string) error {
	digest, err := runtimebuild.Digest(binary)
	if err != nil {
		return err
	}
	data, _ := json.Marshal(networkHostSelection{1, binary, digest})
	f, err := os.CreateTemp(directory, ".network-host-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	closed := f.Close()
	if err != nil {
		return err
	}
	if closed != nil {
		return closed
	}
	return os.Rename(f.Name(), filepath.Join(directory, "network-host.json"))
}
func verifyInstalledNetworkHost(ctx context.Context, binary string) error {
	if isAppHostNetworkBinary(ctx, binary) {
		return nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	runtimeRoot := filepath.Join(home, "Library", "Application Support", "Shioji", "Runtime")
	standaloneBin := filepath.Join(runtimeRoot, runtimeBundleName, "Contents", "MacOS", "shioji-runtime")
	if filepath.Clean(binary) == standaloneBin {
		return verifyRuntimeBundle(ctx, filepath.Join(runtimeRoot, runtimeBundleName))
	}
	root := filepath.Join(runtimeRoot, "Network")
	if !strings.HasPrefix(binary, root+string(os.PathSeparator)) || !strings.HasSuffix(binary, "/Shioji Runtime.app/Contents/MacOS/shioji-runtime") {
		return errors.New("网络服务程序身份不匹配")
	}
	bundle := filepath.Clean(filepath.Join(filepath.Dir(binary), "..", ".."))
	if err = verifyRuntimeBundle(ctx, bundle); err != nil {
		return err
	}
	digest, err := runtimebuild.Digest(binary)
	if err != nil || digest != filepath.Base(filepath.Dir(bundle)) {
		return errors.New("网络服务版本身份不匹配")
	}
	return nil
}

// unregisterStaleLegacyNetworkAgents unregisters any lingering
// dev.shioji.network.agent login item when migrating to Shioji.app's unified
// dev.shioji.app.network agent while no legacy network process is running.
func unregisterStaleLegacyNetworkAgents(ctx context.Context, directory string) {
	seen := map[string]bool{}
	tryUnregister := func(candidate string) {
		clean := filepath.Clean(candidate)
		if clean == "" || seen[clean] || filepath.Base(clean) != "shioji-runtime" {
			return
		}
		seen[clean] = true
		if verifyInstalledNetworkHost(ctx, clean) != nil {
			return
		}
		state, err := networkRegistration(ctx, clean, "status")
		if err != nil {
			return
		}
		if state.State == "enabled" || state.State == "requiresApproval" {
			_, _ = networkRegistration(ctx, clean, "unregister")
		}
	}
	if selected, err := readNetworkHostSelectionRaw(directory); err == nil {
		tryUnregister(selected.Binary)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return
	}
	runtimeRoot := filepath.Join(home, "Library", "Application Support", "Shioji", "Runtime")
	tryUnregister(filepath.Join(runtimeRoot, runtimeBundleName, "Contents", "MacOS", "shioji-runtime"))
	if entries, err := os.ReadDir(filepath.Join(runtimeRoot, "Network")); err == nil {
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			tryUnregister(filepath.Join(runtimeRoot, "Network", entry.Name(), runtimeBundleName, "Contents", "MacOS", "shioji-runtime"))
		}
	}
}

// cleanupLegacyNetworkRuntimes unregisters from LaunchServices and deletes idle
// Runtime/Network/<digest> directories once Shioji.app owns the network agent.
func cleanupLegacyNetworkRuntimes(ctx context.Context) {
	home, err := os.UserHomeDir()
	if err != nil {
		return
	}
	networkRoot := filepath.Join(home, "Library", "Application Support", "Shioji", "Runtime", "Network")
	entries, err := os.ReadDir(networkRoot)
	if err != nil {
		return
	}
	for _, entry := range entries {
		entryPath := filepath.Join(networkRoot, entry.Name())
		if hasLiveProcessUnder(entryPath) {
			continue
		}
		bundle := filepath.Join(entryPath, runtimeBundleName)
		if st, err := os.Lstat(bundle); err == nil && st.IsDir() {
			darwinLSRegister(ctx, "-u", bundle)
		}
		_ = os.RemoveAll(entryPath)
	}
	if remaining, err := os.ReadDir(networkRoot); err == nil && len(remaining) == 0 {
		_ = os.Remove(networkRoot)
	}
}

// cleanupSupersededLegacyNetworkRuntimes removes idle Runtime/Network/<digest>
// bundles that are neither currently selected nor holding an active legacy
// dev.shioji.network.agent registration, even before one-time Tailnet migration.
func cleanupSupersededLegacyNetworkRuntimes(ctx context.Context, directory string) {
	home, err := os.UserHomeDir()
	if err != nil {
		return
	}
	networkRoot := filepath.Join(home, "Library", "Application Support", "Shioji", "Runtime", "Network")
	entries, err := os.ReadDir(networkRoot)
	if err != nil {
		return
	}
	selectedBin := ""
	if selected, err := readNetworkHostSelectionRaw(directory); err == nil {
		selectedBin = filepath.Clean(selected.Binary)
	}
	for _, entry := range entries {
		entryPath := filepath.Join(networkRoot, entry.Name())
		if hasLiveProcessUnder(entryPath) {
			continue
		}
		bundle := filepath.Join(entryPath, runtimeBundleName)
		if selectedBin != "" && strings.HasPrefix(selectedBin, filepath.Clean(entryPath)+string(os.PathSeparator)) {
			if verifyInstalledNetworkHost(ctx, selectedBin) == nil {
				if state, err := networkRegistration(ctx, selectedBin, "status"); err == nil && (state.State == "enabled" || state.State == "requiresApproval") {
					continue
				}
			}
		}
		if st, err := os.Lstat(bundle); err == nil && st.IsDir() {
			darwinLSRegister(ctx, "-u", bundle)
		}
		_ = os.RemoveAll(entryPath)
	}
	if remaining, err := os.ReadDir(networkRoot); err == nil && len(remaining) == 0 {
		_ = os.Remove(networkRoot)
	}
}

func legacyNetworkExecutable(directory string) string {
	return filepath.Join(filepath.Dir(filepath.Dir(directory)), "Runtime", runtimeBundleName, "Contents", "MacOS", "shioji-runtime")
}

// ServiceManagement can still associate a registered network agent with the
// old shared Runtime path. Only explicit reconnect may move that registration.
// Use the last verified network bundle for unregister, since the shared
// bundle may have been replaced by an execution update since launch.
func legacyNetworkRegistration(ctx context.Context, directory string) (networkHostSelection, error) {
	registration, err := readNetworkHostSelection(directory)
	if err != nil {
		return networkHostSelection{}, fmt.Errorf("无法核对旧 Tailnet 后台注册：%w", err)
	}
	if err = verifyInstalledNetworkHost(ctx, registration.Binary); err != nil {
		return networkHostSelection{}, err
	}
	return registration, nil
}

func launchNetworkHost(ctx context.Context, binary, directory string, production, register bool) (*WorkerProcessIdentity, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if production {
		action := "status"
		if register {
			action = "register"
		}
		state, err := networkRegistration(ctx, binary, action)
		if err != nil {
			return nil, err
		}
		if state.State != "enabled" {
			return nil, networkUserActionError("请在系统设置允许 Shioji 网络后台服务")
		}
		if !register {
			_ = startLaunchdService(ctx, networkAgentPlistForBinary(binary), false)
		}
		return nil, nil
	}
	cmd := exec.Command(binary, "--network-serve", "--network-dir", directory)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	go cmd.Wait()
	owner, err := WorkerProcess(cmd.Process.Pid)
	if err != nil {
		return nil, err
	}
	return &owner, nil
}
func stopNetworkHost(ctx context.Context, owner WorkerProcessIdentity, registration, directory string, production bool) error {
	if production {
		state, err := networkRegistration(ctx, registration, "unregister")
		if err != nil {
			return err
		}
		if state.State != "notRegistered" && state.State != "notFound" {
			return errors.New("网络后台服务尚未停止")
		}
	} else if owner.PID > 0 {
		current, err := WorkerProcess(owner.PID)
		if err != nil {
			return nil
		}
		if current.Sec != owner.Sec || current.Usec != owner.Usec || current.Executable != owner.Executable || !networkHostProcess(current, directory) {
			return errors.New("网络服务进程身份已改变")
		}
		if err = syscall.Kill(owner.PID, syscall.SIGTERM); err != nil && !errors.Is(err, syscall.ESRCH) {
			return err
		}
	}
	for owner.PID > 0 {
		current, err := WorkerProcess(owner.PID)
		if err != nil || current.Sec != owner.Sec || current.Usec != owner.Usec {
			return nil
		}
		timer := time.NewTimer(20 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
	return nil
}
var errNeedDetachedSilentHandoff = errors.New("need detached silent network handoff")

func networkOperations(directory, workerBinary, developmentHost string, verifyLegacy func(context.Context, int) error) (func(int) error, func(context.Context, bool) error) {
	return networkOperationsWithOptions(directory, workerBinary, developmentHost, verifyLegacy, true)
}

func networkOperationsWithOptions(directory, workerBinary, developmentHost string, verifyLegacy func(context.Context, int) error, allowDirectCrossAgentSilent bool) (func(int) error, func(context.Context, bool) error) {
	var mu sync.Mutex
	known := map[int]WorkerProcessIdentity{}
	productionDir, _ := networkDefaultDirectory()
	production := directory == productionDir
	verify := func(pid int) error {
		p, err := WorkerProcess(pid)
		if err != nil {
			return err
		}
		if p.UID != uint32(os.Getuid()) || !networkHostProcess(p, directory) {
			return errors.New("网络服务进程身份不匹配")
		}
		mu.Lock()
		defer mu.Unlock()
		if old, ok := known[pid]; ok && old.Sec == p.Sec && old.Usec == p.Usec && old.Executable == p.Executable {
			return nil
		}
		call, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if production && p.Executable == legacyNetworkExecutable(directory) {
			err = verifyLegacy(call, pid)
			if err == nil {
				current, e := WorkerProcess(pid)
				if e != nil || current.Sec != p.Sec || current.Usec != p.Usec || current.Executable != p.Executable || current.UID != p.UID || !networkHostProcess(current, directory) {
					return errors.New("网络服务进程身份已改变")
				}
			}
		} else if production {
			err = verifyInstalledNetworkHost(call, p.Executable)
		} else {
			err = inspectNetworkRuntime(call, p.Executable)
		}
		if err != nil {
			return err
		}
		if len(known) > 8 {
			clear(known)
		}
		known[pid] = p
		return nil
	}
	waitForHost := func(ctx context.Context, expectedDigest string, spawned *WorkerProcessIdentity) error {
		for {
			if info, e := tailnet.InspectService(ctx, directory, verify); e == nil && info.Compatible && (expectedDigest == "" || info.BuildID == expectedDigest) {
				return nil
			}
			if spawned != nil {
				p, e := WorkerProcess(spawned.PID)
				if e != nil || p.Sec != spawned.Sec || p.Usec != spawned.Usec {
					return errors.New("网络后台宿主启动失败")
				}
			}
			timer := time.NewTimer(50 * time.Millisecond)
			select {
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			case <-timer.C:
			}
		}
	}
	ensure := func(ctx context.Context, explicit bool) error {
		if err := CheckLegacyNetworkOwners(directory); err != nil {
			return networkUserActionError(err.Error())
		}
		lock, err := networkLaunchLock(ctx, directory)
		if err != nil {
			return err
		}
		defer lock.Close()
		var old *WorkerProcessIdentity
		var oldRegistration string
		var oldInfo tailnet.HostInfo
		if conn, e := (&net.Dialer{}).DialContext(ctx, "unix", tailnet.ServiceSocket(directory)); e == nil {
			pid, e := networkPeerPID(conn)
			conn.Close()
			if e != nil {
				return e
			}
			owner, e := WorkerProcess(pid)
			if e != nil {
				return e
			}
			old = &owner
			if e = verify(pid); e != nil {
				return e
			}
			oldInfo, e = tailnet.InspectService(ctx, directory, verify)
			if e != nil {
				if production && explicit && owner.Executable == legacyNetworkExecutable(directory) {
					legacy, legacyErr := legacyNetworkRegistration(ctx, directory)
					if legacyErr != nil {
						return legacyErr
					}
					oldRegistration, oldInfo.BuildID = legacy.Binary, legacy.Digest
				} else {
					return e
				}
			} else {
				oldRegistration = owner.Executable
				if production && isAppHostNetworkBinary(ctx, owner.Executable) {
					if appHost := resolveAppHost(ctx, workerBinary); appHost != "" && verifyAppHostNetworkSupport(ctx, appHost) == nil {
						oldRegistration = filepath.Join(appHost, "Contents", "MacOS", "shioji")
					}
				} else if production && owner.Executable == legacyNetworkExecutable(directory) {
					if legacy, legacyErr := legacyNetworkRegistration(ctx, directory); legacyErr == nil {
						oldRegistration = legacy.Binary
					}
				}
			}
		}
		appBin := ""
		if production {
			if developmentHost != "" {
				if isAppHostNetworkBinary(ctx, developmentHost) && inspectNetworkRuntime(ctx, developmentHost) == nil {
					appBin = developmentHost
				}
			} else if appHost := resolveAppHost(ctx, workerBinary); appHost != "" && verifyAppHostNetworkSupport(ctx, appHost) == nil {
				candidate := filepath.Join(appHost, "Contents", "MacOS", "shioji")
				if inspectNetworkRuntime(ctx, candidate) == nil {
					appBin = candidate
				}
			}
		}
		var bin string
		preflightDone := false
		autoRegisterApp := false
		fallbackLegacy := ""
		if old != nil && !explicit {
			if !oldInfo.Compatible {
				return networkUserActionError("网络服务需要更新，请重新连接")
			}
			if !production || appBin == "" {
				return nil
			}
			targetDigest, digestErr := runtimebuild.Digest(appBin)
			if digestErr != nil {
				return nil
			}
			sameApp := filepath.Clean(oldRegistration) == filepath.Clean(appBin)
			if sameApp && oldInfo.BuildID == targetDigest {
				_ = saveNetworkHostSelection(directory, appBin)
				unregisterStaleLegacyNetworkAgents(ctx, directory)
				cleanupLegacyNetworkRuntimes(ctx)
				cleanupIdleLegacyRuntimeBundle(ctx)
				return nil
			}
			if preflightErr := networkPreflight(ctx, appBin, directory, false); preflightErr != nil {
				return tailnet.ErrHostMigrationRequired
			}
			preflightDone = true
			if sameApp {
				if state, stErr := networkRegistration(ctx, appBin, "status"); stErr != nil || state.State != "enabled" {
					return tailnet.ErrHostMigrationRequired
				}
				bin = appBin
			} else {
				if !allowDirectCrossAgentSilent {
					return errNeedDetachedSilentHandoff
				}
				bin = appBin
				autoRegisterApp = true
			}
		}
		if bin == "" && !explicit {
			if selected, e := readNetworkHostSelection(directory); e == nil {
				if production && appBin != "" && !isAppHostNetworkBinary(ctx, selected.Binary) {
					if networkPreflight(ctx, appBin, directory, false) == nil {
						if !allowDirectCrossAgentSilent {
							return errNeedDetachedSilentHandoff
						}
						preflightDone = true
						bin = appBin
						autoRegisterApp = true
						fallbackLegacy = selected.Binary
					} else {
						bin = selected.Binary
						err = verifyInstalledNetworkHost(ctx, bin)
						fallbackLegacy = selected.Binary
					}
				} else {
					bin = selected.Binary
					if production {
						err = verifyInstalledNetworkHost(ctx, bin)
					} else {
						err = inspectNetworkRuntime(ctx, bin)
					}
				}
			} else if production {
				if rawSelected, rawErr := readNetworkHostSelectionRaw(directory); rawErr == nil {
					if isAppHostNetworkBinary(ctx, rawSelected.Binary) {
						bin = rawSelected.Binary
						err = nil
					} else if appBin != "" {
						if networkPreflight(ctx, appBin, directory, false) == nil {
							if !allowDirectCrossAgentSilent {
								return errNeedDetachedSilentHandoff
							}
							preflightDone = true
							bin = appBin
							autoRegisterApp = true
							if verifyInstalledNetworkHost(ctx, rawSelected.Binary) == nil {
								fallbackLegacy = rawSelected.Binary
							}
						} else if verifyInstalledNetworkHost(ctx, rawSelected.Binary) == nil {
							bin = rawSelected.Binary
							err = nil
							fallbackLegacy = rawSelected.Binary
						}
					}
				}
			}
		}
		if bin == "" {
			if production {
				if developmentHost != "" {
					bin = developmentHost
					err = verifyInstalledNetworkHost(ctx, bin)
				} else {
					bin, err = installNetworkRuntime(ctx, workerBinary)
				}
			} else {
				bin = developmentHost
				if bin == "" {
					if appHost := resolveAppHost(ctx, workerBinary); appHost != "" && verifyAppHostNetworkSupport(ctx, appHost) == nil {
						bin = filepath.Join(appHost, "Contents", "MacOS", "shioji")
					} else {
						bin = filepath.Join(bundledRuntime(workerBinary), "Contents", "MacOS", "shioji-runtime")
					}
				}
				bin, err = filepath.Abs(bin)
				if err == nil {
					err = inspectNetworkRuntime(ctx, bin)
				}
			}
		}
		if err != nil {
			return err
		}
		if !preflightDone {
			if err = networkPreflight(ctx, bin, directory, explicit); err != nil {
				return err
			}
		}
		digest, err := runtimebuild.Digest(bin)
		if err != nil {
			return err
		}
		if old != nil && oldInfo.Compatible && oldInfo.BuildID == digest {
			if err := saveNetworkHostSelection(directory, bin); err != nil {
				return err
			}
			if production && isAppHostNetworkBinary(ctx, bin) {
				unregisterStaleLegacyNetworkAgents(ctx, directory)
				cleanupLegacyNetworkRuntimes(ctx)
				cleanupIdleLegacyRuntimeBundle(ctx)
			}
			return nil
		}
		var spawned *WorkerProcessIdentity
		sameAgent := production && old != nil && filepath.Clean(oldRegistration) == filepath.Clean(bin)
		restartedInPlace := false
		if sameAgent {
			if state, stErr := networkRegistration(ctx, bin, "status"); stErr == nil && state.State == "enabled" {
				if kickErr := startLaunchdService(ctx, networkAgentPlistForBinary(bin), true); kickErr == nil {
					restartedInPlace = true
				} else if !explicit {
					// Never unregister an already-enabled app host during a
					// non-interactive startup check if kickstart fails; keep the
					// running service intact.
					return kickErr
				}
			} else if !explicit {
				return tailnet.ErrHostMigrationRequired
			}
		}
		registerHost := explicit || autoRegisterApp
		if !restartedInPlace {
			if old != nil {
				if err = stopNetworkHost(ctx, *old, oldRegistration, directory, production); err != nil {
					return err
				}
			} else if explicit && production && isAppHostNetworkBinary(ctx, bin) {
				unregisterStaleLegacyNetworkAgents(ctx, directory)
			}
			spawned, err = launchNetworkHost(ctx, bin, directory, production, registerHost)
		}
		if err == nil {
			err = waitForHost(ctx, digest, spawned)
		}
		if err == nil {
			if err := saveNetworkHostSelection(directory, bin); err != nil {
				return err
			}
			if production && isAppHostNetworkBinary(ctx, bin) {
				unregisterStaleLegacyNetworkAgents(ctx, directory)
				cleanupLegacyNetworkRuntimes(ctx)
				cleanupIdleLegacyRuntimeBundle(ctx)
			}
			if fallbackLegacy != "" && filepath.Clean(bin) == filepath.Clean(fallbackLegacy) {
				return tailnet.ErrHostMigrationRequired
			}
			return nil
		}
		// If silent auto-migration from an idle legacy selection failed (e.g.
		// dev.shioji.app.network requires Login Items approval), fall back to
		// waking the intact legacy registration so Tailnet still restores.
		if old == nil && autoRegisterApp && fallbackLegacy != "" && !errors.Is(ctx.Err(), context.Canceled) {
			fallbackCtx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			if fallbackDigest, dErr := runtimebuild.Digest(fallbackLegacy); dErr == nil {
				if fallbackSpawned, lErr := launchNetworkHost(fallbackCtx, fallbackLegacy, directory, production, false); lErr == nil {
					if waitForHost(fallbackCtx, fallbackDigest, fallbackSpawned) == nil {
						return tailnet.ErrHostMigrationRequired
					}
				}
			}
		}
		// Restoring the previous signed owner is only failure recovery for a
		// handoff to a distinct host path. GUI cancellation and in-place
		// upgrades (sameAgent) skip rollback; explicit ErrUserAction skips
		// rollback, while automatic silent migration (!explicit) always rolls
		// back so startup never disconnects a working legacy host.
		if old != nil && !sameAgent && !errors.Is(ctx.Err(), context.Canceled) && (!errors.Is(err, tailnet.ErrUserAction) || !explicit) {
			rollback, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			candidate := WorkerProcessIdentity{Executable: bin}
			if spawned != nil {
				candidate = *spawned
			}
			if e := stopNetworkHost(rollback, candidate, bin, directory, production); e != nil {
				return fmt.Errorf("网络升级失败且候选宿主未退出：%w", e)
			}
			if _, e := launchNetworkHost(rollback, oldRegistration, directory, production, true); e != nil {
				return fmt.Errorf("网络升级失败，旧宿主恢复失败：%w", e)
			}
			for {
				info, e := tailnet.InspectService(rollback, directory, verify)
				if e == nil && (oldInfo.BuildID == "" || info.BuildID == oldInfo.BuildID) {
					if e = saveNetworkHostSelection(directory, oldRegistration); e != nil {
						return e
					}
					if !explicit {
						return tailnet.ErrHostMigrationRequired
					}
					return errors.New("网络服务升级未完成，已恢复原版本")
				}
				timer := time.NewTimer(50 * time.Millisecond)
				select {
				case <-rollback.Done():
					timer.Stop()
					return errors.New("网络服务升级失败，旧宿主尚未恢复，请重新连接")
				case <-timer.C:
				}
			}
		}
		return err
	}
	return verify, ensure
}

// PrepareNetworkHost runs inside the detached signed preparation host. GUI
// cancellation cannot interrupt the stop/start/rollback critical section.
func PrepareNetworkHost(ctx context.Context, directory, workerBinary, candidate string) error {
	_, ensure := networkOperations(directory, workerBinary, candidate, verifyLegacyNetworkProcess)
	return ensure(ctx, true)
}

// PrepareNetworkHostSilent runs a non-interactive legacy-to-app network host
// handoff inside the detached signed preparation host without prompting Keychain.
func PrepareNetworkHostSilent(ctx context.Context, directory, workerBinary, candidate string) error {
	_, ensure := networkOperations(directory, workerBinary, candidate, verifyLegacyNetworkProcess)
	return ensure(ctx, false)
}

func NewNetworkClient(directory, workerBinary, developmentHost string) *tailnet.Client {
	verify, direct := networkOperationsWithOptions(directory, workerBinary, developmentHost, verifyLegacyNetworkProcess, false)
	ensure := func(ctx context.Context, explicit bool) error {
		if !explicit {
			err := direct(ctx, false)
			if errors.Is(err, errNeedDetachedSilentHandoff) {
				return prepareNetworkDetachedWithMode(ctx, directory, workerBinary, developmentHost, true)
			}
			return err
		}
		return prepareNetworkDetached(ctx, directory, workerBinary, developmentHost)
	}
	return tailnet.NewClient(directory, ensure, verify)
}
