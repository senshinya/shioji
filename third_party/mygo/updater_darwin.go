//go:build darwin && !ios

package mygo

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
	"golang.org/x/sys/unix"
)

const (
	darwinProcAllPids        = 1
	darwinProcPidPathMaxSize = 4096
	darwinLSRegisterPath     = "/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister"
)

var (
	darwinLibProcOnce sync.Once
	darwinProcList    func(typ, typeinfo uint32, buf unsafe.Pointer, bufsize int32) int32
	darwinProcPidPath func(pid int32, buf unsafe.Pointer, bufsize uint32) int32
	darwinLibProcOK   bool

	// updateHelperExeOverride is used by tests to exercise the native helper
	// path without needing a full GUI binary inside a fixture bundle.
	updateHelperExeOverride string
)

func loadDarwinLibProc() bool {
	darwinLibProcOnce.Do(func() {
		lib, err := purego.Dlopen("/usr/lib/libSystem.B.dylib", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			return
		}
		listSym, err := purego.Dlsym(lib, "proc_listpids")
		if err != nil {
			return
		}
		pathSym, err := purego.Dlsym(lib, "proc_pidpath")
		if err != nil {
			return
		}
		purego.RegisterFunc(&darwinProcList, listSym)
		purego.RegisterFunc(&darwinProcPidPath, pathSym)
		darwinLibProcOK = true
	})
	return darwinLibProcOK
}

func darwinPIDPath(pid int32) (string, bool) {
	if pid <= 0 || !loadDarwinLibProc() {
		return "", false
	}
	var buf [darwinProcPidPathMaxSize]byte
	n := darwinProcPidPath(pid, unsafe.Pointer(&buf[0]), uint32(len(buf)))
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

// darwinHasProcessUnder reports whether any live process currently executes
// from inside root. If process inspection fails, it returns true conservatively
// so retained bundles are never unlinked while potentially in use.
func darwinHasProcessUnder(root string) bool {
	if !loadDarwinLibProc() {
		return true
	}
	resolved := filepath.Clean(root)
	if r, err := filepath.EvalSymlinks(resolved); err == nil {
		resolved = filepath.Clean(r)
	}
	prefix := resolved + string(filepath.Separator)

	size := darwinProcList(darwinProcAllPids, 0, nil, 0)
	if size <= 0 {
		return true
	}
	// Allocate with headroom for processes spawned between the two calls.
	count := int(size)/4 + 64
	pids := make([]int32, count)
	written := darwinProcList(darwinProcAllPids, 0, unsafe.Pointer(&pids[0]), int32(len(pids)*4))
	if written <= 0 {
		return true
	}
	n := int(written) / 4
	if n > len(pids) {
		n = len(pids)
	}
	self := int32(os.Getpid())
	for _, pid := range pids[:n] {
		if pid <= 0 || pid == self {
			continue
		}
		p, ok := darwinPIDPath(pid)
		if !ok {
			continue
		}
		p = filepath.Clean(p)
		if p == resolved || strings.HasPrefix(p, prefix) {
			return true
		}
	}
	return false
}

// darwinInfoPlistString extracts a top-level string value from an XML
// Info.plist without spawning external tools.
func darwinInfoPlistString(bundle, key string) string {
	data, err := os.ReadFile(filepath.Join(bundle, "Contents", "Info.plist"))
	if err != nil {
		return ""
	}
	dec := xml.NewDecoder(strings.NewReader(string(data)))
	depth := 0
	var currentKey string
	for {
		tok, err := dec.Token()
		if err != nil {
			if err == io.EOF {
				return ""
			}
			return ""
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "dict":
				depth++
			case "key":
				if depth == 1 {
					var k string
					if dec.DecodeElement(&k, &t) == nil {
						currentKey = k
					}
				}
			case "string":
				if depth == 1 && currentKey == key {
					var v string
					if dec.DecodeElement(&v, &t) == nil {
						return strings.TrimSpace(v)
					}
				}
				if depth == 1 {
					currentKey = ""
				}
			default:
				if depth == 1 && currentKey != "" {
					currentKey = ""
				}
			}
		case xml.EndElement:
			if t.Name.Local == "dict" && depth > 0 {
				depth--
			}
		}
	}
}

func darwinSanitizeCacheKey(name string) string {
	name = strings.TrimSpace(name)
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\:`+"\x00") {
		return "mygo-app"
	}
	return name
}

// darwinStagingParent chooses a staging root outside /Applications (under
// ~/Library/Caches/<bundleID>/updates) when it resides on the same filesystem
// volume as target so RENAME_SWAP stays atomic without exposing staging or
// retained bundles to LaunchServices watchers in /Applications.
func darwinStagingParent(target string) string {
	fallback := filepath.Dir(target)
	targetDirStat, err := os.Stat(fallback)
	if err != nil {
		return fallback
	}
	targetSys, ok := targetDirStat.Sys().(*syscall.Stat_t)
	if !ok {
		return fallback
	}
	cacheRoot, err := os.UserCacheDir()
	if err != nil || cacheRoot == "" {
		return fallback
	}
	cacheKey := darwinInfoPlistString(target, "CFBundleIdentifier")
	if cacheKey == "" {
		cacheKey = strings.TrimSuffix(filepath.Base(target), ".app")
	}
	dir := filepath.Join(cacheRoot, darwinSanitizeCacheKey(cacheKey), "updates")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fallback
	}
	cacheStat, err := os.Stat(dir)
	if err != nil {
		return fallback
	}
	cacheSys, ok := cacheStat.Sys().(*syscall.Stat_t)
	if !ok || cacheSys.Dev != targetSys.Dev {
		return fallback
	}
	return dir
}

func darwinHelperCommand(pid int, target, bundle, work string) *exec.Cmd {
	exe := updateHelperExeOverride
	if exe == "" {
		if !nativeUpdateHelper.Load() {
			return nil
		}
		execName := darwinInfoPlistString(bundle, "CFBundleExecutable")
		if execName == "" || filepath.Base(execName) != execName {
			return nil
		}
		candidate := filepath.Join(bundle, "Contents", "MacOS", execName)
		info, err := os.Lstat(candidate)
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
			return nil
		}
		exe = candidate
	}
	cmd := exec.Command(exe, UpdateHelperArgument, strconv.Itoa(pid), target, bundle, work)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return cmd
}

func darwinHasInfoPlist(bundle string) bool {
	info, err := os.Lstat(filepath.Join(bundle, "Contents", "Info.plist"))
	return err == nil && info.Mode().IsRegular()
}

func darwinLSRegister(args ...string) {
	if _, err := os.Stat(darwinLSRegisterPath); err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = exec.CommandContext(ctx, darwinLSRegisterPath, args...).Run()
}

func darwinRefreshLaunchServices(oldApp, target string) {
	if oldApp != "" && darwinHasInfoPlist(oldApp) {
		darwinLSRegister("-u", oldApp)
	}
	if target != "" && darwinHasInfoPlist(target) {
		darwinLSRegister("-f", target)
	}
}

// darwinSwapBundle atomically swaps newBundle into target using APFS/HFS+
// RENAME_SWAP so target never disappears from disk (preventing LaunchServices
// and nehelper from observing an uninstall event and resetting Local Network
// privacy state). It returns the path where the displaced previous bundle now
// resides (normally oldDest inside work).
func darwinSwapBundle(newBundle, target, oldDest string) (string, error) {
	if err := unix.RenamexNp(newBundle, target, unix.RENAME_SWAP); err == nil {
		// newBundle now points to the previous bundle; relocate it to oldDest
		// inside the cache staging directory.
		if mvErr := os.Rename(newBundle, oldDest); mvErr != nil {
			// Best-effort: target is already updated, keep tracking the
			// displaced bundle at newBundle so callers do not delete it
			// prematurely while processes are still running inside it.
			return newBundle, nil
		}
		return oldDest, nil
	} else if !errors.Is(err, unix.ENOTSUP) && !errors.Is(err, unix.EINVAL) && !errors.Is(err, unix.EXDEV) && !errors.Is(err, unix.ENOSYS) {
		return "", err
	}
	// Fallback for filesystems without RENAME_SWAP support.
	if err := os.Rename(target, oldDest); err != nil {
		return "", err
	}
	if err := os.Rename(newBundle, target); err != nil {
		_ = os.Rename(oldDest, target)
		return "", err
	}
	return oldDest, nil
}

func darwinWaitPIDExit(pid int) {
	if pid <= 1 {
		return
	}
	for {
		if err := syscall.Kill(pid, 0); err != nil {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func darwinReadRelaunchArgs(work string) ([]string, bool) {
	data, err := os.ReadFile(filepath.Join(work, "relaunch.json"))
	if err != nil {
		return nil, false
	}
	var args []string
	if err := json.Unmarshal(data, &args); err != nil || len(args) == 0 {
		return nil, false
	}
	return args, true
}

func runDarwinUpdateHelper(args []string) error {
	if len(args) != 4 {
		return fmt.Errorf("mygo: update helper expects 4 arguments, got %d", len(args))
	}
	pid, err := strconv.Atoi(args[0])
	if err != nil || pid <= 0 {
		return fmt.Errorf("mygo: invalid update helper pid %q", args[0])
	}
	target, newBundle, work := args[1], args[2], args[3]
	signal.Ignore(syscall.SIGHUP)

	darwinWaitPIDExit(pid)

	oldDest := filepath.Join(work, "old.app")
	displaced, swapErr := darwinSwapBundle(newBundle, target, oldDest)
	if swapErr == nil {
		darwinRefreshLaunchServices(displaced, target)
	}

	relaunchArgs, wantRelaunch := darwinReadRelaunchArgs(work)
	_ = os.Remove(filepath.Join(work, "relaunch"))
	_ = os.Remove(filepath.Join(work, "relaunch.json"))
	if filepath.Clean(displaced) == filepath.Clean(oldDest) {
		_ = os.RemoveAll(filepath.Join(work, "app"))
	}
	_ = os.Remove(filepath.Join(work, "update.tar.gz"))
	_ = os.Remove(filepath.Join(work, "update.delta"))

	if wantRelaunch {
		cmd := exec.Command("/usr/bin/open", relaunchArgs...)
		cmd.Stdout = io.Discard
		cmd.Stderr = io.Discard
		_ = cmd.Run()
	}

	if swapErr == nil && displaced != "" {
		if info, err := os.Lstat(displaced); err == nil && info.IsDir() {
			waitStart := time.Now()
			waited := false
			for darwinHasProcessUnder(displaced) {
				waited = true
				if time.Since(waitStart) < 10*time.Second {
					time.Sleep(200 * time.Millisecond)
				} else {
					time.Sleep(1 * time.Second)
				}
			}
			if waited && darwinHasInfoPlist(displaced) {
				darwinLSRegister("-u", displaced)
			}
		}
	}
	_ = os.RemoveAll(work)
	return swapErr
}

func cleanDarwinUpdateLeftovers() {
	target, err := installTarget()
	if err != nil {
		return
	}
	cleanDarwinUpdateLeftoversFor(target)
}

func cleanDarwinUpdateLeftoversFor(target string) {
	pattern := workPattern(target) + "*"
	dirs := []string{darwinStagingParent(target)}
	if legacy := filepath.Dir(target); filepath.Clean(legacy) != filepath.Clean(dirs[0]) {
		dirs = append(dirs, legacy)
	}
	pending := pendingUpdate.Load()
	for _, dir := range dirs {
		matches, _ := filepath.Glob(filepath.Join(dir, pattern))
		for _, work := range matches {
			if pending != nil && filepath.Clean(pending.work) == filepath.Clean(work) {
				continue
			}
			oldBundle := filepath.Join(work, "old.app")
			info, err := os.Lstat(oldBundle)
			if err != nil || !info.IsDir() {
				continue
			}
			if _, err := os.Lstat(filepath.Join(work, "app")); err == nil {
				continue
			}
			if darwinHasProcessUnder(oldBundle) {
				continue
			}
			if darwinHasInfoPlist(oldBundle) {
				darwinLSRegister("-u", oldBundle)
			}
			_ = os.RemoveAll(work)
		}
	}
}
