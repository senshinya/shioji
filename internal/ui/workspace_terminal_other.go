//go:build !darwin

package ui

const (
	lsRolesShell = 0x00000008
	lsRolesAll   = 0xFFFFFFFF
)

func defaultLocalTerminalBundleID() string {
	return fallbackMacOSTerminalBundleID
}
