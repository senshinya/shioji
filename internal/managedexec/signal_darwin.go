package managedexec

import (
	"errors"
	"golang.org/x/sys/unix"
)

func signalVerified(p ProcessInfo, sig unix.Signal) error {
	// Register a kernel exit observation before the final identity recheck.
	// Darwin has no pidfd signal operation: this narrows, not eliminates, the
	// query/signal race. We never follow a replacement PID or process group.
	kq, err := unix.Kqueue()
	if err != nil {
		return err
	}
	defer unix.Close(kq)
	change := unix.Kevent_t{Ident: uint64(p.Identity.PID), Filter: unix.EVFILT_PROC, Flags: unix.EV_ADD | unix.EV_ONESHOT, Fflags: unix.NOTE_EXIT}
	if _, err = unix.Kevent(kq, []unix.Kevent_t{change}, nil, nil); err != nil {
		return err
	}
	var events [1]unix.Kevent_t
	zero := unix.Timespec{}
	n, err := unix.Kevent(kq, nil, events[:], &zero)
	if err != nil {
		return err
	}
	if n > 0 || ProcessState(p) != "running" {
		return errors.New("发出信号前原进程已退出或身份变化")
	}
	return unix.Kill(p.Identity.PID, sig)
}

const getTermios = unix.TIOCGETA
const setTermios = unix.TIOCSETA

func duplicateInput(fd int) error { return unix.Dup2(fd, 0) }

func enterLaunchLeaf(string)        {}
func launchLeafInode(Ticket) uint64 { return 0 }
func removeLaunchLeaf(Ticket)       {}
func killLaunch(t Ticket) error     { return unix.Kill(-t.Group, unix.SIGKILL) }
