//go:build darwin && !ios

package chromium

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/ebitengine/purego"
	"github.com/egoist/mygo"
)

func lockVersion(dir string, exclusive bool) *os.File {
	f, err := os.Open(dir)
	if err != nil {
		return nil
	}
	mode := syscall.LOCK_SH
	if exclusive {
		mode = syscall.LOCK_EX
	}
	if syscall.Flock(int(f.Fd()), mode|syscall.LOCK_NB) != nil {
		f.Close()
		return nil
	}
	return f
}

func Start(team string) func() {
	noop := func() {}
	var bundle string
	var lock *os.File
	if mygo.IsDev() {
		// A development host never loads unsigned files from production storage.
		bundle = os.Getenv("SHIOJI_CHROMIUM_DEV_BUNDLE")
		if bundle == "" {
			return noop
		}
		Version, StartupError = BundleVersion(bundle)
	} else {
		dir, err := Directory()
		if err != nil {
			return noop
		}
		Version, StartupError = selected(dir)
		if StartupError != nil {
			return noop
		}
		prune(dir, Version)
		if Version == "" {
			return noop
		}
		location := filepath.Join(dir, Version)
		lock = lockVersion(location, false)
		if lock == nil {
			StartupError = errors.New("无法打开 Chromium")
			return noop
		}
		noop = func() { lock.Close() }
		bundle = filepath.Join(location, BundleName)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		StartupError = Validate(ctx, bundle, Version, team)
	}
	if StartupError != nil || Version == "" {
		return noop
	}
	contents := filepath.Join(bundle, "Contents")
	lib, err := purego.Dlopen(filepath.Join(contents, "Frameworks", "libShiojiChromium.dylib"), purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		StartupError = err
		return noop
	}
	for name, fn := range map[string]any{"Capture": &api.capture, "Read": &api.read, "Start": &api.start, "Stop": &api.stop, "Create": &api.create, "Load": &api.load, "Reload": &api.reload, "Theme": &api.theme, "Close": &api.close} {
		address, err := purego.Dlsym(lib, "ShiojiCEF"+name)
		if err != nil {
			StartupError = err
			return noop
		}
		purego.RegisterFunc(fn, address)
	}
	root, err := os.MkdirTemp("", "shioji-chromium-")
	if err != nil {
		StartupError = err
		return noop
	}
	onFailure := purego.NewCallback(func(view uintptr) {
		if failed := failures[view]; failed != nil {
			failed()
		}
	})
	if api.start(root, filepath.Join(contents, "MacOS", Executable), onFailure) == 0 {
		StartupError = errors.New("Chromium 初始化失败")
		os.RemoveAll(root)
		return noop
	}
	running = true
	return func() { running = false; api.stop(); os.RemoveAll(root); noop() }
}
