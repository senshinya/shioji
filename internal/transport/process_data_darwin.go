//go:build !ios

package transport

import (
	"bytes"
	"encoding/binary"
	"errors"
	"golang.org/x/sys/unix"
)

func workerProcessData(pid int) (WorkerProcessIdentity, []string, error) {
	p, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil {
		return WorkerProcessIdentity{}, nil, err
	}
	raw, err := unix.SysctlRaw("kern.procargs2", pid)
	if err != nil {
		return WorkerProcessIdentity{}, nil, err
	}
	if len(raw) < 5 {
		return WorkerProcessIdentity{}, nil, errors.New("无法核对旧服务程序")
	}
	argc := int(binary.LittleEndian.Uint32(raw[:4]))
	end := bytes.IndexByte(raw[4:], 0)
	if argc < 1 || end < 0 {
		return WorkerProcessIdentity{}, nil, errors.New("旧服务程序路径无效")
	}
	out := WorkerProcessIdentity{PID: pid, Sec: p.Proc.P_starttime.Sec, Usec: p.Proc.P_starttime.Usec, UID: p.Eproc.Ucred.Uid, Executable: string(raw[4 : 4+end])}
	at := 4 + end + 1
	for at < len(raw) && raw[at] == 0 {
		at++
	}
	for i := 0; i < argc; i++ {
		if at >= len(raw) {
			return out, nil, errors.New("旧服务启动参数不完整")
		}
		n := bytes.IndexByte(raw[at:], 0)
		if n < 0 {
			return out, nil, errors.New("旧服务启动参数无效")
		}
		out.Arguments = append(out.Arguments, string(raw[at:at+n]))
		at += n + 1
	}
	var environment []string
	for at < len(raw) && raw[at] != 0 {
		n := bytes.IndexByte(raw[at:], 0)
		if n < 0 {
			break
		}
		environment = append(environment, string(raw[at:at+n]))
		at += n + 1
	}
	return out, environment, nil
}
