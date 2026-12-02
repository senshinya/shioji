//go:build darwin && !ios

package mygo

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
)

const (
	darwinProcAllPids        = 1
	darwinProcPidPathMaxSize = 4096
)

var (
	darwinLibProcOnce sync.Once
	darwinProcList    func(typ, typeinfo uint32, buf unsafe.Pointer, bufsize int32) int32
	darwinProcPidPath func(pid int32, buf unsafe.Pointer, bufsize uint32) int32
	darwinLibProcOK   bool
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
	for _, pid := range pids[:n] {
		if pid <= 0 {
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

func cleanDarwinUpdateLeftovers() {
	target, err := installTarget()
	if err != nil {
		return
	}
	cleanDarwinUpdateLeftoversFor(target)
}

func cleanDarwinUpdateLeftoversFor(target string) {
	matches, _ := filepath.Glob(filepath.Join(filepath.Dir(target), workPattern(target)+"*"))
	pending := pendingUpdate.Load()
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
		_ = os.RemoveAll(work)
	}
}
