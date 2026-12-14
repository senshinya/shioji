//go:build !android

package hostproc

import (
	"golang.org/x/sys/unix"
	"os"
	"testing"
)

func TestLinuxProcessIdentity(t *testing.T) {
	p, err := parseStat("12 (a )\nb) Z 4 7 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 1234", 9, 1000)
	if err != nil || p.Name != "a )\nb" || p.PID != 12 || p.Parent != 4 || p.Group != 7 || p.UID != 9 || !p.Zombie || p.Start != (StartTime{1012, 340000}) {
		t.Fatal(p, err)
	}
	p, err = Get(os.Getpid())
	if err != nil || p.PID != os.Getpid() || p.Parent != os.Getppid() || p.Group != unix.Getpgrp() || p.UID != uint32(os.Getuid()) || p.Start.Sec == 0 {
		t.Fatal(p, err)
	}
	fds, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fds[0])
	defer unix.Close(fds[1])
	if pid, e := PeerPID(fds[0]); e != nil || pid != os.Getpid() {
		t.Fatal(pid, e)
	}
	if uid, e := PeerUID(fds[1]); e != nil || uid != uint32(os.Getuid()) {
		t.Fatal(uid, e)
	}
}
