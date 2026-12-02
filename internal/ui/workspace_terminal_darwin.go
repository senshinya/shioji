//go:build darwin

package ui

import (
	"strings"
	"sync"

	"github.com/ebitengine/purego"
)

const (
	cfStringEncodingUTF8 = 0x08000100
	lsRolesShell         = 0x00000008
	lsRolesAll           = 0xFFFFFFFF
)

type launchServicesAPI struct {
	err                         error
	stringCreate                func(uintptr, string, uint32) uintptr
	stringGetLength             func(uintptr) int64
	stringGetMaxSizeForEncoding func(int64, uint32) int64
	stringGetCString            func(uintptr, *byte, int64, uint32) bool
	arrayGetCount               func(uintptr) int64
	release                     func(uintptr)
	copyDefaultRoleHandler      func(uintptr, uint32) uintptr
	copyApplicationURLsForID    func(uintptr, uintptr) uintptr
}

var darwinLaunchServices = sync.OnceValue(func() *launchServicesAPI {
	a := &launchServicesAPI{}
	cf, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		a.err = err
		return a
	}
	cs, err := purego.Dlopen("/System/Library/Frameworks/CoreServices.framework/CoreServices", purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		a.err = err
		return a
	}
	purego.RegisterLibFunc(&a.stringCreate, cf, "CFStringCreateWithCString")
	purego.RegisterLibFunc(&a.stringGetLength, cf, "CFStringGetLength")
	purego.RegisterLibFunc(&a.stringGetMaxSizeForEncoding, cf, "CFStringGetMaximumSizeForEncoding")
	purego.RegisterLibFunc(&a.stringGetCString, cf, "CFStringGetCString")
	purego.RegisterLibFunc(&a.arrayGetCount, cf, "CFArrayGetCount")
	purego.RegisterLibFunc(&a.release, cf, "CFRelease")
	purego.RegisterLibFunc(&a.copyDefaultRoleHandler, cs, "LSCopyDefaultRoleHandlerForContentType")
	purego.RegisterLibFunc(&a.copyApplicationURLsForID, cs, "LSCopyApplicationURLsForBundleIdentifier")
	return a
})

func (a *launchServicesAPI) cfString(s string) uintptr {
	return a.stringCreate(0, s, cfStringEncodingUTF8)
}

func (a *launchServicesAPI) goString(ref uintptr) string {
	if ref == 0 {
		return ""
	}
	n := a.stringGetLength(ref)
	if n <= 0 {
		return ""
	}
	capBytes := a.stringGetMaxSizeForEncoding(n, cfStringEncodingUTF8) + 1
	if capBytes < 64 {
		capBytes = 64
	}
	buf := make([]byte, capBytes)
	if !a.stringGetCString(ref, &buf[0], capBytes, cfStringEncodingUTF8) {
		return ""
	}
	if i := strings.IndexByte(string(buf), 0); i >= 0 {
		return string(buf[:i])
	}
	return string(buf)
}

func (a *launchServicesAPI) roleHandler(uti string, role uint32) string {
	if a.err != nil {
		return ""
	}
	cfUTI := a.cfString(uti)
	if cfUTI == 0 {
		return ""
	}
	defer a.release(cfUTI)
	handler := a.copyDefaultRoleHandler(cfUTI, role)
	if handler == 0 {
		return ""
	}
	defer a.release(handler)
	return strings.TrimSpace(a.goString(handler))
}

func (a *launchServicesAPI) bundleInstalled(bundleID string) bool {
	if a.err != nil || strings.TrimSpace(bundleID) == "" {
		return false
	}
	cfID := a.cfString(bundleID)
	if cfID == 0 {
		return false
	}
	defer a.release(cfID)
	urls := a.copyApplicationURLsForID(cfID, 0)
	if urls == 0 {
		return false
	}
	defer a.release(urls)
	return a.arrayGetCount(urls) > 0
}

func defaultLocalTerminalBundleID() string {
	api := darwinLaunchServices()
	return resolveDefaultTerminalBundleID(api.roleHandler, api.bundleInstalled)
}
