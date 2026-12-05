//go:build darwin && !ios

package transport

import (
	"context"
	"encoding/binary"
	"errors"
	"os"
	"os/exec"
	"strconv"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
)

// XNU uses these csops selectors to report the signature of the running image.
const (
	codeSignStatus             = 0
	codeSignIdentifier         = 11
	codeSignTeam               = 14
	codeSignValidationCategory = 17
	codeSignValid              = 1
	codeSignDeveloperID        = 6
)

var processCodeSigning = sync.OnceValue(func() func(int32, uint32, unsafe.Pointer, uintptr) int32 {
	var call func(int32, uint32, unsafe.Pointer, uintptr) int32
	if symbol, err := purego.Dlsym(purego.RTLD_DEFAULT, "csops"); err == nil {
		purego.RegisterFunc(&call, symbol)
	}
	return call
})

func processSigningString(pid int, operation uint32) string {
	var blob [256]byte
	call := processCodeSigning()
	if call == nil || call(int32(pid), operation, unsafe.Pointer(&blob), uintptr(len(blob))) != 0 {
		return ""
	}
	// XNU returns a GenericBlob with a big-endian size and a NUL-terminated string.
	size := int(binary.BigEndian.Uint32(blob[4:8]))
	if size < 9 || size > len(blob) || blob[size-1] != 0 {
		return ""
	}
	return string(blob[8 : size-1])
}

func verifyLegacyNetworkProcess(ctx context.Context, pid int) error {
	return verifyNetworkRuntimeSignature(ctx, pid, processSigningString(os.Getpid(), codeSignTeam))
}

func verifyNetworkRuntimeSignature(ctx context.Context, pid int, team string) error {
	err := errors.New("运行中的旧 Tailnet 服务签名不匹配")
	ident := processSigningString(pid, codeSignIdentifier)
	if team == "" || processSigningString(pid, codeSignTeam) != team || (ident != "dev.shioji.runtime" && ident != appBundleID) {
		return err
	}
	call := processCodeSigning()
	var status, category uint32
	if call(int32(pid), codeSignStatus, unsafe.Pointer(&status), unsafe.Sizeof(status)) != 0 || status&codeSignValid == 0 {
		return err
	}
	if call(int32(pid), codeSignValidationCategory, unsafe.Pointer(&category), unsafe.Sizeof(category)) == 0 {
		if category == codeSignDeveloperID {
			return nil
		}
		return err
	}
	// Older kernels can verify a live PID using codesign when its signed image
	// remains on disk. A replaced or missing image must pass kernel validation.
	requirement := `identifier ` + strconv.Quote(ident) + ` and anchor apple generic and certificate leaf[field.1.2.840.113635.100.6.1.13] and certificate leaf[subject.OU] = ` + strconv.Quote(team)
	if exec.CommandContext(ctx, "/usr/bin/codesign", "--verify", "-R="+requirement, strconv.Itoa(pid)).Run() != nil {
		return err
	}
	return nil
}
