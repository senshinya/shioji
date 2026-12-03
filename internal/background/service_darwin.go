// Package background is the small native SMAppService bridge shared by
// Shioji.app and standalone Shioji Runtime.app.
package background

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"shioji/internal/domain"
	"strings"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

const PlistName = "dev.shioji.runtime.agent.plist"
const AppPlistName = "dev.shioji.app.agent.plist"
const AppExecutionPlistName = "dev.shioji.app.execution.plist"
const NetworkPlistName = "dev.shioji.network.agent.plist"
const AppNetworkPlistName = "dev.shioji.app.network.plist"
const HelperArgument = "--background-service"

// IsHelper must be checked before the GUI app opens user state or initializes AppKit.
func IsHelper(args []string) bool { return len(args) > 0 && args[0] == HelperArgument }

// IsRuntimeHostArgs reports whether CLI arguments invoke an embedded runtime
// or network service mode (rather than the desktop GUI).
func IsRuntimeHostArgs(args []string) bool {
	for _, arg := range args {
		if arg == "--" {
			break
		}
		clean := strings.TrimLeft(arg, "-")
		if eq := strings.IndexByte(clean, '='); eq >= 0 {
			clean = clean[:eq]
		}
		switch clean {
		case "serve",
			"execution-describe",
			"network-serve",
			"network-describe",
			"network-preflight",
			"network-prepare",
			"action":
			return true
		}
	}
	return false
}

// RunHelper executes an SMAppService action from the main app executable so
// backgroundtaskmanagementd attributes the LaunchAgent to Shioji.app.
func RunHelper(args []string) error {
	fs := flag.NewFlagSet("background-service", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	action := fs.String("action", "status", "status, register or unregister")
	plist := fs.String("plist", "", "Bundled launch agent plist name")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *plist != "" && filepath.Base(*plist) != *plist {
		return errors.New("无效的后台服务标识")
	}
	var state domain.BackgroundService
	var err error
	if *plist == "" {
		state, err = manageAppExecution(*action, Manage)
	} else {
		state, err = Manage(*action, *plist)
	}
	if err != nil && state.Message == "" {
		state.Message = err.Error()
	}
	_ = json.NewEncoder(os.Stdout).Encode(state)
	return err
}

// AppExecutionPlist selects the new service only for bundles that ship it.
func AppExecutionPlist(bundle string) string {
	if _, err := os.Lstat(filepath.Join(bundle, "Contents", "Library", "LaunchAgents", AppExecutionPlistName)); err == nil {
		return AppExecutionPlistName
	}
	return AppPlistName
}

func manageAppExecution(action string, manage func(string, string) (domain.BackgroundService, error)) (domain.BackgroundService, error) {
	current, err := manage(action, AppExecutionPlistName)
	if err != nil {
		return current, err
	}
	switch action {
	case "status":
		if current.State == "enabled" || current.State == "requiresApproval" {
			return current, nil
		}
		previous, err := manage("status", AppPlistName)
		if err != nil || previous.State == "enabled" || previous.State == "requiresApproval" {
			return previous, err
		}
		return current, nil
	case "register":
		if current.State != "enabled" {
			return current, nil
		}
	}
	// Leave the previous registration in place until the new agent is approved.
	previous, err := manage("unregister", AppPlistName)
	if err != nil {
		return previous, err
	}
	if previous.State != "notRegistered" && previous.State != "notFound" {
		return previous, errors.New("旧执行服务注册尚未确认移除")
	}
	return current, nil
}

func Manage(action, plist string) (domain.BackgroundService, error) {
	result := domain.BackgroundService{Format: 1, State: "unsupported"}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	for _, path := range []string{"/System/Library/Frameworks/Foundation.framework/Foundation", "/System/Library/Frameworks/ServiceManagement.framework/ServiceManagement"} {
		if _, err := purego.Dlopen(path, purego.RTLD_NOW|purego.RTLD_GLOBAL); err != nil {
			return result, err
		}
	}
	pool := objc.ID(objc.GetClass("NSAutoreleasePool")).Send(objc.RegisterName("new"))
	defer pool.Send(objc.RegisterName("drain"))
	cls := objc.ID(objc.GetClass("SMAppService"))
	if cls == 0 {
		return result, errors.New("此系统不支持 SMAppService")
	}
	ns := objc.ID(objc.GetClass("NSString")).Send(objc.RegisterName("stringWithUTF8String:"), plist)
	service := cls.Send(objc.RegisterName("agentServiceWithPlistName:"), ns)
	if action != "status" && action != "register" && action != "unregister" {
		return result, errors.New("未知后台服务操作")
	}
	status := func() int { return int(service.Send(objc.RegisterName("status"))) }
	current := status()
	if action == "register" && current != 1 && current != 2 || action == "unregister" && current != 0 && current != 3 {
		selector := "registerAndReturnError:"
		if action == "unregister" {
			selector = "unregisterAndReturnError:"
		}
		var nativeError objc.ID
		if service.Send(objc.RegisterName(selector), uintptr(unsafe.Pointer(&nativeError))) == 0 {
			var cString func(objc.ID, objc.SEL) string
			handle, err := purego.Dlopen("/usr/lib/libobjc.A.dylib", purego.RTLD_NOW)
			if err != nil {
				return result, err
			}
			purego.RegisterLibFunc(&cString, handle, "objc_msgSend")
			message := cString(nativeError.Send(objc.RegisterName("localizedDescription")), objc.RegisterName("UTF8String"))
			result.State = "failed"
			result.Message = message
			return result, fmt.Errorf("后台服务操作失败：%s", message)
		}
	}
	switch status() {
	case 0:
		result.State = "notRegistered"
	case 1:
		result.State = "enabled"
	case 2:
		result.State = "requiresApproval"
		result.Message = "请在系统设置的登录项与扩展中允许 Shioji 后台运行"
	case 3:
		result.State = "notFound"
	default:
		result.State = "unavailable"
	}
	return result, nil
}
