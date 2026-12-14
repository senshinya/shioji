//go:build !android

package devicehealth

import (
	"context"
	"errors"
	"fmt"
	"os"
	"shioji/internal/domain"
	"strings"
)

func platform() (func() reading, func() (func() error, error)) {
	var before [4]uint32
	var known bool
	return func() (r reading) {
		if b, e := os.ReadFile("/proc/stat"); e == nil {
			var user, nice, system, idle, wait, irq, soft, steal uint64
			if n, _ := fmt.Sscanf(string(b), "cpu %d %d %d %d %d %d %d %d", &user, &nice, &system, &idle, &wait, &irq, &soft, &steal); n == 8 {
				current := [4]uint32{uint32(user + nice), uint32(system + irq + soft), uint32(idle + wait), uint32(steal)}
				if known {
					r.CPU = cpuPercent(before, current)
				}
				before, known = current, true
			}
		}
		if b, e := os.ReadFile("/proc/meminfo"); e == nil {
			var total, available uint64
			var found bool
			for line := range strings.Lines(string(b)) {
				if strings.HasPrefix(line, "MemTotal:") {
					fmt.Sscanf(line, "MemTotal: %d kB", &total)
				}
				if strings.HasPrefix(line, "MemAvailable:") {
					n, _ := fmt.Sscanf(line, "MemAvailable: %d kB", &available)
					found = n == 1
					break
				}
			}
			if found && total > 0 && available <= total {
				r.Memory = &domain.DeviceMemory{UsedBytes: (total - available) * 1024, TotalBytes: total * 1024}
			}
		}
		return
	}, nil
}

type PowerService struct{ Directory, Executable string }

var errPower = errors.New("Linux 执行设备不支持保持唤醒")

func (PowerService) Current(context.Context) (domain.KeepAwakeState, error) {
	return domain.KeepAwakeState{}, nil
}
func (PowerService) prepareSaved(context.Context, savedPower) (domain.KeepAwakeState, error) {
	return domain.KeepAwakeState{}, errPower
}
func (PowerService) PrepareUpgrade(context.Context) (domain.KeepAwakeState, error) {
	return domain.KeepAwakeState{}, nil
}
func ServePower(context.Context, string) error { return errPower }
