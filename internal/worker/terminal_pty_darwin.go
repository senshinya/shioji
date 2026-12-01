//go:build darwin && !ios

package worker

import (
	"bytes"
	"fmt"
	"os"
	"syscall"
	"unsafe"
)

const (
	workerTIOCPTYGRANT = 0x20007454 // _IO('t', 84)
	workerTIOCPTYUNLK  = 0x20007452 // _IO('t', 82)
	workerTIOCPTYGNAME = 0x40807453 // _IOC(IOC_OUT, 't', 83, 128)
)

func openPTYMaster() (*os.File, string, error) {
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, "", fmt.Errorf("pty: %w", err)
	}
	var name [128]byte
	for _, step := range []struct {
		req uintptr
		arg unsafe.Pointer
	}{{workerTIOCPTYGRANT, nil}, {workerTIOCPTYUNLK, nil}, {workerTIOCPTYGNAME, unsafe.Pointer(&name[0])}} {
		if err := ptyIOCTL(master, step.req, step.arg); err != nil {
			_ = master.Close()
			return nil, "", fmt.Errorf("pty: %w", err)
		}
	}
	n := bytes.IndexByte(name[:], 0)
	if n < 0 {
		n = len(name)
	}
	return master, string(name[:n]), nil
}

func waitPTYReadable(master *os.File) error {
	fd := int(master.Fd())
	var r syscall.FdSet
	r.Bits[fd/32] |= 1 << (uint(fd) % 32)
	for {
		if err := syscall.Select(fd+1, &r, nil, nil, nil); err != syscall.EINTR {
			return err
		}
	}
}
