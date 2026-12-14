package worker

import "golang.org/x/sys/unix"

func nativeMemoryPressure() uint32 {
	level, err := unix.SysctlUint32("kern.memorystatus_vm_pressure_level")
	if err != nil {
		return 0
	}
	return level
}
