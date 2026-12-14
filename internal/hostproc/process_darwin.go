//go:build !ios

package hostproc

import "golang.org/x/sys/unix"

func normalize(p unix.KinfoProc) Process {
	return Process{PID: int(p.Proc.P_pid), Parent: int(p.Eproc.Ppid), Group: int(p.Eproc.Pgid), UID: p.Eproc.Ucred.Uid, Start: StartTime{p.Proc.P_starttime.Sec, p.Proc.P_starttime.Usec}, Zombie: p.Proc.P_stat == 5, Name: unix.ByteSliceToString(p.Proc.P_comm[:])}
}
func Get(pid int) (*Process, error) {
	p, e := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if e != nil {
		return nil, e
	}
	v := normalize(*p)
	return &v, nil
}
func All() ([]Process, error) {
	ps, e := unix.SysctlKinfoProcSlice("kern.proc.all")
	if e != nil {
		return nil, e
	}
	out := make([]Process, 0, len(ps))
	for _, p := range ps {
		out = append(out, normalize(p))
	}
	return out, nil
}
func PeerUID(fd int) (uint32, error) {
	c, e := unix.GetsockoptXucred(fd, unix.SOL_LOCAL, unix.LOCAL_PEERCRED)
	if e != nil {
		return 0, e
	}
	return c.Uid, nil
}
func PeerPID(fd int) (int, error) { return unix.GetsockoptInt(fd, unix.SOL_LOCAL, unix.LOCAL_PEERPID) }
func Exchange(a, b string) error  { return unix.RenamexNp(a, b, unix.RENAME_SWAP) }
