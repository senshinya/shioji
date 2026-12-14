package worker

import (
	"bytes"
	"encoding/binary"
	"errors"
	"golang.org/x/sys/unix"
	"shioji/internal/background"
)

func processArgs(pid int) ([]string, error) {
	b, err := unix.SysctlRaw("kern.procargs2", pid)
	if err != nil || len(b) < 4 {
		return nil, errors.New("无法读取进程命令")
	}
	argc := int(binary.LittleEndian.Uint32(b[:4]))
	b = b[4:]
	i := bytes.IndexByte(b, 0) // executable path precedes argv
	if i < 0 {
		return nil, errors.New("进程参数不完整")
	}
	b = bytes.TrimLeft(b[i:], "\x00")
	args := bytes.Split(b, []byte{0})
	if argc < 1 || argc > len(args) {
		return nil, errors.New("进程参数不完整")
	}
	actual := make([]string, argc)
	for i := range actual {
		actual[i] = string(args[i])
	}
	return actual, nil
}

func recoveryLaunchAgents() []string {
	return []string{background.AppExecutionPlistName, background.AppPlistName, background.PlistName}
}
