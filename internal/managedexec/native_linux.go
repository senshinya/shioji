//go:build !android

package managedexec

import (
	"errors"
	"golang.org/x/sys/unix"
)

const getTermios = unix.TCGETS
const setTermios = unix.TCSETS

func duplicateInput(fd int) error {
	if fd == 0 {
		return nil
	}
	return unix.Dup3(fd, 0, 0)
}
func signalVerified(p ProcessInfo, sig unix.Signal) error {
	fd, e := unix.PidfdOpen(p.Identity.PID, 0)
	if e != nil {
		return e
	}
	defer unix.Close(fd)
	if ProcessState(p) != "running" {
		return errors.New("发出信号前原进程已退出或身份变化")
	}
	return unix.PidfdSendSignal(fd, sig, nil, 0)
}
