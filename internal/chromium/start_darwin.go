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
	"github.com/ebitengine/purego/objc"
	"github.com/egoist/mygo"
)

// Older v1 bridges have no Prepare export. Keep their launch-only standby
// without sending a synthetic URL that would pin the wrong origin.
func prepareCanvas() uintptr {
	class := objc.ID(objc.GetClass("ShiojiCanvas"))
	launch := objc.RegisterName("launch")
	if class == 0 || !objc.Send[bool](class, objc.RegisterName("instancesRespondToSelector:"), launch) {
		return 0
	}
	view := class.Send(objc.RegisterName("new"))
	view.Send(objc.RegisterName("setWantsLayer:"), true)
	if !objc.Send[bool](view, launch) {
		view.Send(objc.RegisterName("release"))
		return 0
	}
	// ShiojiCEFClose takes ownership of the +1 reference from new.
	return uintptr(view)
}

func (b *Board) HasFrame() bool {
	return b.view != 0 && objc.ID(b.view).Send(objc.RegisterName("layer")).Send(objc.RegisterName("contents")) != 0
}

// The Artideck loading page paints a transparent frame before its CSS
// arrives. Give it the same backing color as the surrounding inspector.
func (b *Board) SetBackground(r, g, blue uint8) {
	color := objc.ID(objc.GetClass("NSColor")).Send(objc.RegisterName("colorWithSRGBRed:green:blue:alpha:"),
		float64(r)/255, float64(g)/255, float64(blue)/255, 1.0)
	layer := objc.ID(b.view).Send(objc.RegisterName("layer"))
	layer.Send(objc.RegisterName("setBackgroundColor:"), color.Send(objc.RegisterName("CGColor")))
}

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
			// The v1 bridge also calls this 15s after process launch if it
			// hasn't painted. A resident process may still be waiting for
			// its first URL. The stage times out from the visible load.
			canvas := objc.ID(view)
			task := objc.RegisterName("task")
			if objc.Send[bool](canvas, objc.RegisterName("respondsToSelector:"), task) &&
				objc.Send[bool](canvas.Send(task), objc.RegisterName("isRunning")) {
				return
			}
			failed()
		}
	})
	if api.start(root, filepath.Join(contents, "MacOS", Executable), onFailure) == 0 {
		StartupError = errors.New("Chromium 初始化失败")
		os.RemoveAll(root)
		return noop
	}
	api.prepare = prepareCanvas
	if prepare, err := purego.Dlsym(lib, "ShiojiCEFPrepare"); err == nil {
		purego.RegisterFunc(&api.prepare, prepare)
	}
	running = true
	return func() {
		discardPrepared()
		running = false
		api.stop()
		os.RemoveAll(root)
		noop()
	}
}
