//go:build !ios

package supervisor

import "golang.org/x/sys/unix"

func legacyMarker(pid int) (string, error) {
	b, e := unix.SysctlRaw("kern.procargs2", pid)
	if e != nil {
		return "", e
	}
	return sourceInstanceFromProcargs(b), nil
}
