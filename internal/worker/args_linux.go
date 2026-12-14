//go:build !android

package worker

import (
	"os"
	"strconv"
	"strings"
)

func processArgs(pid int) ([]string, error) {
	raw, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cmdline")
	if err != nil {
		return nil, err
	}
	return strings.Split(strings.TrimSuffix(string(raw), "\x00"), "\x00"), nil
}
func recoveryLaunchAgents() []string { return nil }

// There is no Darwin memory-pressure notification on a Linux host.
func nativeMemoryPressure() uint32 { return 0 }
