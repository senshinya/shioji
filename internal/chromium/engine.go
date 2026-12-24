// Package chromium hosts Artideck's optional, independently installed macOS renderer.
// The worker never loads the framework or receives renderer preferences.
package chromium

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/native"
)

var versionPattern = regexp.MustCompile(`^[0-9]{1,9}(?:\.[0-9]{1,9}){3}$`)

func ValidVersion(version string) bool { return versionPattern.MatchString(version) }

func BundleVersion(bundle string) (string, error) {
	raw, err := os.ReadFile(filepath.Join(bundle, "Contents", "Resources", "chromium.version"))
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	version := strings.TrimSpace(string(raw))
	if !ValidVersion(version) {
		return "", os.ErrInvalid
	}
	return version, nil
}

var Version string
var StartupError error
var running bool
var failures = map[uintptr]func(){}
var prepared *Board

func Available() bool { return running }

// Main-thread only. MyGo holds the NSView while it is attached.
type Board struct{ view uintptr }

func (b *Board) NativeView() uintptr { return b.view }

// The CEF bridge rounds its viewport to whole points before rendering.
func (*Board) NativeViewRequiresIntegralSize() bool { return true }

var api struct {
	capture func(uintptr) int32
	read    func(uintptr, int32, *byte, int32) int32
	start   func(string, string, uintptr) int32
	stop    func()
	prepare func() uintptr
	create  func(string, int32) uintptr
	load    func(uintptr, string)
	reload  func(uintptr)
	theme   func(uintptr, int32)
	close   func(uintptr)
}

func flag(dark bool) int32 {
	if dark {
		return 1
	}
	return 0
}

// SetStandby keeps one empty renderer until first use. Disabling it never
// interrupts a board that has already taken ownership of the renderer.
func SetStandby(enabled bool) {
	if !enabled {
		discardPrepared()
		return
	}
	if !running || prepared != nil || api.prepare == nil {
		return
	}
	h := api.prepare()
	if h == 0 {
		return
	}
	b := &Board{view: h}
	prepared = b
	b.OnFailure(func() {
		if prepared == b {
			discardPrepared()
		}
	})
}

func takePrepared() *Board {
	b := prepared
	if b != nil {
		prepared = nil
		delete(failures, b.view)
	}
	return b
}

func discardPrepared() {
	if b := takePrepared(); b != nil {
		b.Close()
	}
}

func New(url string, dark bool) *Board {
	if !running {
		return nil
	}
	if b := takePrepared(); b != nil {
		b.Theme(dark)
		b.Load(url)
		return b
	}
	h := api.create(url, flag(dark))
	if h == 0 {
		return nil
	}
	return &Board{view: h}
}
func (b *Board) OnFailure(f func()) { failures[b.view] = f }
func (b *Board) Load(url string)    { api.load(b.view, url) }
func (b *Board) Reload()            { api.reload(b.view) }
func (b *Board) Theme(dark bool)    { api.theme(b.view, flag(dark)) }
func (b *Board) Close() {
	if b.view != 0 && running {
		delete(failures, b.view)
		native.DetachView(b.view)
		api.close(b.view)
		b.view = 0
	}
}

// CapturePage is called by the existing delayed thumbnail worker. Only the
// short native reads run on AppKit's thread; the worker waits off-thread.
func (b *Board) CapturePage() ([]byte, error) {
	var token int32
	mygo.RunOnMain(func() {
		if b.view != 0 && running {
			token = api.capture(b.view)
		}
	})
	deadline := time.Now().Add(2 * time.Second)
	for token != 0 && time.Now().Before(deadline) {
		time.Sleep(40 * time.Millisecond)
		var data []byte
		size := int32(-1)
		mygo.RunOnMain(func() {
			if b.view == 0 || !running {
				return
			}
			size = api.read(b.view, token, nil, 0)
			if size > 0 && size <= 64<<20 {
				data = make([]byte, size)
				if api.read(b.view, token, &data[0], size) != size {
					data = nil
				}
			}
		})
		if data != nil {
			return data, nil
		}
		if size != 0 {
			break
		}
	}
	return nil, errors.New("无法获取 Chromium 预览")
}
