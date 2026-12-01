//go:build linux && !android

package worker

import (
	"fmt"
	"os"
	"strconv"
	"syscall"
	"unsafe"
)

func openPTYMaster() (*os.File, string, error) {
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, "", fmt.Errorf("pty: %w", err)
	}
	var unlock int32
	if err := ptyIOCTL(master, syscall.TIOCSPTLCK, unsafe.Pointer(&unlock)); err != nil {
		_ = master.Close()
		return nil, "", fmt.Errorf("pty: unlocking: %w", err)
	}
	var n uint32
	if err := ptyIOCTL(master, syscall.TIOCGPTN, unsafe.Pointer(&n)); err != nil {
		_ = master.Close()
		return nil, "", fmt.Errorf("pty: %w", err)
	}
	return master, "/dev/pts/" + strconv.Itoa(int(n)), nil
}

func waitPTYReadable(master *os.File) error {
	fd := int(master.Fd())
	var r syscall.FdSet
	r.Bits[fd/64] |= 1 << (uint(fd) % 64)
	for {
		if _, err := syscall.Select(fd+1, &r, nil, nil, nil); err != syscall.EINTR {
			return err
		}
	}
}
