//go:build !android

package transport

import (
	"errors"
	"os"
	"shioji/internal/hostproc"
	"strconv"
	"strings"
)

func workerProcessData(pid int) (WorkerProcessIdentity, []string, error) {
	var none WorkerProcessIdentity
	p, err := hostproc.Get(pid)
	if err != nil {
		return none, nil, err
	}
	if p.UID != uint32(os.Getuid()) || p.Zombie {
		return none, nil, errors.New("执行服务用户或状态已变化")
	}
	dir := "/proc/" + strconv.Itoa(pid)
	exe, err := os.Readlink(dir + "/exe")
	if err != nil {
		return none, nil, err
	}
	args, err := os.ReadFile(dir + "/cmdline")
	if err != nil {
		return none, nil, err
	}
	env, err := os.ReadFile(dir + "/environ")
	if err != nil {
		return none, nil, err
	}
	now, err := hostproc.Get(pid)
	if err != nil || now.Start != p.Start || now.UID != p.UID {
		return none, nil, errors.New("执行服务身份已变化")
	}
	split := func(b []byte) []string { return strings.Split(strings.TrimSuffix(string(b), "\x00"), "\x00") }
	return WorkerProcessIdentity{PID: pid, UID: p.UID, Sec: p.Start.Sec, Usec: p.Start.Usec, Executable: exe, Arguments: split(args)}, split(env), nil
}
