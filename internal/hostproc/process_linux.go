//go:build !android

package hostproc

import (
	"errors"
	"golang.org/x/sys/unix"
	"os"
	"strconv"
	"strings"
	"sync"
)

// Linux exports /proc/PID/stat starttime in USER_HZ (100 on amd64 and arm64).
var bootTime = sync.OnceValues(func() (int64, error) {
	raw, e := os.ReadFile("/proc/stat")
	if e != nil {
		return 0, e
	}
	for line := range strings.Lines(string(raw)) {
		if value, ok := strings.CutPrefix(line, "btime "); ok {
			return strconv.ParseInt(strings.TrimSpace(value), 10, 64)
		}
	}
	return 0, errors.New("missing /proc/stat btime")
})

func parseStat(raw string, uid uint32, boot int64) (*Process, error) {
	// comm can contain parentheses, spaces and even newlines.
	l, r := strings.IndexByte(raw, '('), strings.LastIndexByte(raw, ')')
	if l < 2 || r <= l {
		return nil, unix.EIO
	}
	f := strings.Fields(raw[r+1:])
	if len(f) < 20 {
		return nil, unix.EIO
	}
	pid, e1 := strconv.Atoi(raw[:l-1])
	parent, e2 := strconv.Atoi(f[1])
	group, e3 := strconv.Atoi(f[2])
	ticks, e4 := strconv.ParseInt(f[19], 10, 64)
	if e1 != nil || e2 != nil || e3 != nil || e4 != nil || ticks < 0 {
		return nil, unix.EIO
	}
	return &Process{PID: pid, Parent: parent, Group: group, UID: uid, Name: raw[l+1 : r], Zombie: f[0] == "Z" || f[0] == "X", Start: StartTime{boot + ticks/100, int32(ticks%100) * 10000}}, nil
}
func Get(pid int) (*Process, error) {
	boot, e := bootTime()
	if e != nil {
		return nil, e
	}
	f, e := os.Open("/proc/" + strconv.Itoa(pid))
	if errors.Is(e, os.ErrNotExist) {
		return nil, unix.ESRCH
	}
	if e != nil {
		return nil, e
	}
	defer f.Close()
	var st unix.Stat_t
	if e = unix.Fstat(int(f.Fd()), &st); e != nil {
		return nil, e
	}
	fd, e := unix.Openat(int(f.Fd()), "stat", unix.O_RDONLY|unix.O_CLOEXEC, 0)
	if e == unix.ENOENT {
		return nil, unix.ESRCH
	}
	if e != nil {
		return nil, e
	}
	defer unix.Close(fd)
	var buf [4096]byte
	n, e := unix.Read(fd, buf[:])
	if e != nil {
		return nil, e
	}
	return parseStat(string(buf[:n]), st.Uid, boot)
}
func All() ([]Process, error) {
	dirs, e := os.ReadDir("/proc")
	if e != nil {
		return nil, e
	}
	var ps []Process
	for _, d := range dirs {
		pid, e := strconv.Atoi(d.Name())
		if e != nil {
			continue
		}
		p, e := Get(pid)
		if errors.Is(e, unix.ESRCH) || errors.Is(e, unix.ENOENT) {
			continue
		}
		if e != nil {
			return nil, e
		}
		ps = append(ps, *p)
	}
	return ps, nil
}
func PeerUID(fd int) (uint32, error) {
	c, e := unix.GetsockoptUcred(fd, unix.SOL_SOCKET, unix.SO_PEERCRED)
	if e != nil {
		return 0, e
	}
	return c.Uid, nil
}
func PeerPID(fd int) (int, error) {
	c, e := unix.GetsockoptUcred(fd, unix.SOL_SOCKET, unix.SO_PEERCRED)
	if e != nil {
		return 0, e
	}
	return int(c.Pid), nil
}
func Exchange(a, b string) error {
	return unix.Renameat2(unix.AT_FDCWD, a, unix.AT_FDCWD, b, unix.RENAME_EXCHANGE)
}
