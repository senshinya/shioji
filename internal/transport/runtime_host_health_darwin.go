//go:build darwin && !ios

package transport

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/egoist/mygo"
	"golang.org/x/sys/unix"
	"shioji/internal/background"
	"shioji/internal/diagram"
)

const (
	procAllPIDs        = 1
	procPidPathMaxSize = 4096
)

var processListPIDsCall = sync.OnceValue(func() func(uint32, uint32, unsafe.Pointer, int32) int32 {
	var call func(uint32, uint32, unsafe.Pointer, int32) int32
	if symbol, err := purego.Dlsym(purego.RTLD_DEFAULT, "proc_listpids"); err == nil {
		purego.RegisterFunc(&call, symbol)
	}
	return call
})

var processPIDPathCall = sync.OnceValue(func() func(int32, unsafe.Pointer, uint32) int32 {
	var call func(int32, unsafe.Pointer, uint32) int32
	if symbol, err := purego.Dlsym(purego.RTLD_DEFAULT, "proc_pidpath"); err == nil {
		purego.RegisterFunc(&call, symbol)
	}
	return call
})

var checkAppHostGUIRunning = isAppHostGUIRunning

// These entry points return before the desktop GUI opens its profile.
func isAppHelperProcess(argv []string) bool {
	if len(argv) < 2 {
		return false
	}
	args := argv[1:]
	return background.IsHelper(args) || background.IsRuntimeHostArgs(args) || mygo.IsUpdateHelper(args) ||
		diagram.IsHelper(args) || diagram.IsDaemonHelper(args) || args[0] == "orch"
}

// isAppHostGUIRunning reports whether the verified Shioji.app GUI executable
// (Contents/MacOS/shioji) is currently running as a live process for this user.
func isAppHostGUIRunning(appHost string) bool {
	if appHost == "" {
		return false
	}
	expectedGUI := filepath.Join(appHost, "Contents", "MacOS", "shioji")
	if resolved, err := filepath.EvalSymlinks(expectedGUI); err == nil {
		expectedGUI = resolved
	}
	expectedInfo, err := os.Stat(expectedGUI)
	if err != nil || !expectedInfo.Mode().IsRegular() {
		return false
	}
	listCall := processListPIDsCall()
	if listCall == nil {
		return false
	}
	size := listCall(procAllPIDs, 0, nil, 0)
	if size <= 0 {
		return false
	}
	pids := make([]int32, int(size)/4+64)
	written := listCall(procAllPIDs, 0, unsafe.Pointer(&pids[0]), int32(len(pids)*4))
	if written <= 0 {
		return false
	}
	n := int(written) / 4
	if n > len(pids) {
		n = len(pids)
	}
	uid := uint32(os.Getuid())
	for _, pid := range pids[:n] {
		if pid <= 1 {
			continue
		}
		p, ok := procPIDPath(int(pid))
		if !ok || filepath.Base(p) != "shioji" {
			continue
		}
		info, err := os.Stat(p)
		if err != nil || !os.SameFile(info, expectedInfo) {
			continue
		}
		proc, err := unix.SysctlKinfoProc("kern.proc.pid", int(pid))
		if err != nil || proc.Eproc.Ucred.Uid != uid || proc.Proc.P_stat == 5 {
			continue
		}
		if procInfo, err := WorkerProcess(int(pid)); err == nil && isAppHelperProcess(procInfo.Arguments) {
			continue
		}
		return true
	}
	return false
}

// hasLiveProcessUnder reports whether any live process owned by the current
// user is executing an image located inside dir.
func hasLiveProcessUnder(dir string) bool {
	if dir == "" {
		return false
	}
	root := filepath.Clean(dir)
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		root = resolved
	}
	prefix := root + string(filepath.Separator)
	listCall := processListPIDsCall()
	if listCall == nil {
		return false
	}
	size := listCall(procAllPIDs, 0, nil, 0)
	if size <= 0 {
		return false
	}
	pids := make([]int32, int(size)/4+64)
	written := listCall(procAllPIDs, 0, unsafe.Pointer(&pids[0]), int32(len(pids)*4))
	if written <= 0 {
		return false
	}
	n := int(written) / 4
	if n > len(pids) {
		n = len(pids)
	}
	uid := uint32(os.Getuid())
	for _, pid := range pids[:n] {
		if pid <= 1 {
			continue
		}
		p, ok := procPIDPath(int(pid))
		if !ok {
			continue
		}
		clean := filepath.Clean(p)
		if !strings.HasPrefix(clean, prefix) && clean != root {
			continue
		}
		proc, err := unix.SysctlKinfoProc("kern.proc.pid", int(pid))
		if err != nil || proc.Eproc.Ucred.Uid != uid || proc.Proc.P_stat == 5 {
			continue
		}
		return true
	}
	return false
}

func procPIDPath(pid int) (string, bool) {
	if pid <= 0 {
		return "", false
	}
	call := processPIDPathCall()
	if call == nil {
		return "", false
	}
	var buf [procPidPathMaxSize]byte
	n := call(int32(pid), unsafe.Pointer(&buf[0]), uint32(len(buf)))
	if n <= 0 {
		return "", false
	}
	if int(n) > len(buf) {
		n = int32(len(buf))
	}
	path := string(buf[:n])
	if nul := strings.IndexByte(path, 0); nul >= 0 {
		path = path[:nul]
	}
	if path == "" {
		return "", false
	}
	return path, true
}

// RuntimeHostHealth describes whether the locally running execution Runtime
// matches the installed Shioji.app host on disk.
type RuntimeHostHealth struct {
	NeedsHandoff bool
	Reason       string
	Target       string
	AppHostPath  string
	RunningPID   int
	RunningPath  string
	ExpectedPath string
}

// IsCurrentProcessInsideAppHost reports whether the current executable lives
// inside the verified Shioji.app bundle.
func IsCurrentProcessInsideAppHost(ctx context.Context) bool {
	appHost := resolveAppHost(ctx, "")
	return appHost != "" && isProcessInsideApp(appHost)
}

func workerSocketPeerPID(ctx context.Context, directory string) (int, error) {
	path := filepath.Join(directory, "worker.sock")
	info, err := os.Lstat(path)
	if err != nil {
		return 0, err
	}
	if info.Mode()&os.ModeSocket == 0 {
		return 0, fmt.Errorf("invalid worker socket %s", path)
	}
	dialCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(dialCtx, "unix", path)
	if err != nil {
		return 0, err
	}
	defer conn.Close()
	raw, err := conn.(*net.UnixConn).SyscallConn()
	if err != nil {
		return 0, err
	}
	var pid int
	var peer *unix.Xucred
	var inner error
	err = raw.Control(func(fd uintptr) {
		peer, inner = unix.GetsockoptXucred(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERCRED)
		if inner == nil {
			pid, inner = unix.GetsockoptInt(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERPID)
		}
	})
	if err != nil {
		return 0, err
	}
	if inner != nil {
		return 0, inner
	}
	if peer.Uid != uint32(os.Getuid()) || pid <= 1 {
		return 0, fmt.Errorf("unexpected worker socket peer pid=%d uid=%d", pid, peer.Uid)
	}
	return pid, nil
}

// CheckLocalRuntimeHost inspects the live local worker process chain
// (shioji-runtime -> fixed shioji-worker -> business writer serving worker.sock)
// and compares the Runtime host's live executable vnode against the verified
// Shioji.app bundle on disk.
func CheckLocalRuntimeHost(ctx context.Context, directory, workerBinary string) RuntimeHostHealth {
	return checkLocalRuntimeHost(ctx, directory, func() string { return resolveAppHost(ctx, workerBinary) })
}

// CheckCurrentWorkerRuntimeHost inspects the current worker business process's
// own ancestry (shioji-runtime -> fixed shioji-worker -> current writer) against
// the verified Shioji.app bundle on disk. This enables headless self-healing and
// remote staleness reporting when the macOS GUI is not running.
func CheckCurrentWorkerRuntimeHost(ctx context.Context) RuntimeHostHealth {
	appHost := resolveAppHost(ctx, "")
	return checkWorkerPIDRuntimeHost(os.Getpid(), appHost)
}

func checkLocalRuntimeHost(ctx context.Context, directory string, resolveHost func() string) RuntimeHostHealth {
	if directory == "" {
		return RuntimeHostHealth{}
	}
	writerPID, err := workerSocketPeerPID(ctx, directory)
	if err != nil {
		return RuntimeHostHealth{}
	}
	return checkWorkerPIDRuntimeHost(writerPID, resolveHost())
}

func checkWorkerPIDRuntimeHost(writerPID int, appHost string) RuntimeHostHealth {
	if writerPID <= 1 || appHost == "" {
		return RuntimeHostHealth{}
	}
	expectedRuntime := appHostExecutionBinary(appHost)
	if resolved, err := filepath.EvalSymlinks(expectedRuntime); err == nil {
		expectedRuntime = resolved
	}
	expectedRuntime = filepath.Clean(expectedRuntime)
	expectedInfo, err := os.Stat(expectedRuntime)
	if err != nil || !expectedInfo.Mode().IsRegular() {
		return RuntimeHostHealth{}
	}
	target := expectedRuntime
	if st, ok := expectedInfo.Sys().(*syscall.Stat_t); ok {
		target = fmt.Sprintf("%s#%d:%d", expectedRuntime, st.Dev, st.Ino)
	}

	uid := uint32(os.Getuid())
	writerProc, err := unix.SysctlKinfoProc("kern.proc.pid", writerPID)
	if err != nil || writerProc.Eproc.Ucred.Uid != uid || writerProc.Proc.P_stat == 5 {
		return RuntimeHostHealth{}
	}

	fixedPID := int(writerProc.Eproc.Ppid)
	if fixedPID <= 1 {
		return RuntimeHostHealth{
			NeedsHandoff: true,
			Reason:       "后台执行服务缺少有效 Runtime 宿主，将在空闲时安全切换",
			Target:       target,
			AppHostPath:  appHost,
			ExpectedPath: expectedRuntime,
		}
	}
	fixedProc, err := unix.SysctlKinfoProc("kern.proc.pid", fixedPID)
	if err != nil || fixedProc.Proc.P_stat == 5 {
		return RuntimeHostHealth{}
	}
	if fixedProc.Eproc.Ucred.Uid != uid {
		return RuntimeHostHealth{
			NeedsHandoff: true,
			Reason:       "后台执行服务缺少有效 Runtime 宿主，将在空闲时安全切换",
			Target:       target,
			AppHostPath:  appHost,
			ExpectedPath: expectedRuntime,
		}
	}

	runtimePID := int(fixedProc.Eproc.Ppid)
	if runtimePID <= 1 {
		return RuntimeHostHealth{
			NeedsHandoff: true,
			Reason:       "后台执行服务未由当前 Shioji Runtime 托管，将在空闲时安全切换",
			Target:       target,
			AppHostPath:  appHost,
			ExpectedPath: expectedRuntime,
		}
	}
	runtimeProc, err := unix.SysctlKinfoProc("kern.proc.pid", runtimePID)
	if err != nil || runtimeProc.Proc.P_stat == 5 {
		return RuntimeHostHealth{}
	}
	if runtimeProc.Eproc.Ucred.Uid != uid {
		return RuntimeHostHealth{
			NeedsHandoff: true,
			Reason:       "后台执行服务未由当前 Shioji Runtime 托管，将在空闲时安全切换",
			Target:       target,
			AppHostPath:  appHost,
			RunningPID:   runtimePID,
			ExpectedPath: expectedRuntime,
		}
	}

	runningPath, ok := procPIDPath(runtimePID)
	if !ok {
		alive, err := unix.SysctlKinfoProc("kern.proc.pid", runtimePID)
		if err != nil || alive.Proc.P_stat == 5 || alive.Proc.P_starttime != runtimeProc.Proc.P_starttime {
			return RuntimeHostHealth{}
		}
		return RuntimeHostHealth{
			NeedsHandoff: true,
			Reason:       "当前后台 Runtime 的应用文件已被移除，将在空闲时安全切换到新版",
			Target:       target,
			AppHostPath:  appHost,
			RunningPID:   runtimePID,
			ExpectedPath: expectedRuntime,
		}
	}
	runningPath = filepath.Clean(runningPath)
	runningInfo, statErr := os.Stat(runningPath)
	if statErr != nil {
		return RuntimeHostHealth{
			NeedsHandoff: true,
			Reason:       "当前后台 Runtime 的应用文件已不存在，将在空闲时安全切换到新版",
			Target:       target,
			AppHostPath:  appHost,
			RunningPID:   runtimePID,
			RunningPath:  runningPath,
			ExpectedPath: expectedRuntime,
		}
	}
	if os.SameFile(runningInfo, expectedInfo) {
		return RuntimeHostHealth{
			NeedsHandoff: false,
			Target:       target,
			AppHostPath:  appHost,
			RunningPID:   runtimePID,
			RunningPath:  runningPath,
			ExpectedPath: expectedRuntime,
		}
	}

	reason := "Shioji 应用已更新，后台 Runtime 将在空闲时安全切换"
	switch {
	case strings.Contains(runningPath, ".update-"), strings.Contains(runningPath, "/.Trash/"), isTransientAppPath(runningPath):
		reason = "Shioji 已更新，旧版后台 Runtime 将在空闲时安全切换"
	case strings.Contains(runningPath, runtimeBundleName):
		reason = "后台执行服务正在使用独立 Runtime，将在空闲时安全切换到 Shioji.app"
	case filepath.Base(runningPath) != "shioji" && filepath.Base(runningPath) != "shioji-runtime":
		reason = "后台执行服务未由当前 Shioji Runtime 托管，将在空闲时安全切换"
	}
	return RuntimeHostHealth{
		NeedsHandoff: true,
		Reason:       reason,
		Target:       target,
		AppHostPath:  appHost,
		RunningPID:   runtimePID,
		RunningPath:  runningPath,
		ExpectedPath: expectedRuntime,
	}
}
