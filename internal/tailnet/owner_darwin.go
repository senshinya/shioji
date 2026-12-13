package tailnet

import (
	"errors"
	"golang.org/x/sys/unix"
	"net"
	"os"
)

func peerProcess(c *net.UnixConn) (int, error) {
	raw, err := c.SyscallConn()
	if err != nil {
		return 0, err
	}
	var cred *unix.Xucred
	var pid int
	var inner error
	err = raw.Control(func(fd uintptr) {
		cred, inner = unix.GetsockoptXucred(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERCRED)
		if inner == nil {
			pid, inner = unix.GetsockoptInt(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERPID)
		}
	})
	if err != nil {
		return 0, err
	}
	if inner != nil {
		return 0, inner
	}
	if cred.Uid != uint32(os.Getuid()) || pid <= 0 {
		return 0, errors.New("Tailnet 仅允许本机当前用户访问")
	}
	return pid, nil
}

func socketDirectory() string { return "/tmp" }
