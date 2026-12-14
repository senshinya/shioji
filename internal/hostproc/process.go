//go:build (darwin && !ios) || (linux && !android)

// Package hostproc reads native process identity and Unix socket credentials.
package hostproc

type StartTime struct {
	Sec  int64
	Usec int32
}
type Process struct {
	PID, Parent, Group int
	UID                uint32
	Start              StartTime
	Zombie             bool
	Name               string
}
