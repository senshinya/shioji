//go:build (darwin && !ios) || (linux && !android)

package supervisor

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

// Diagnostic only. No raw errors, paths, command lines, session or account
// identifiers. A busy log is skipped and is never used as a handoff receipt.
type timing struct {
	At          time.Time `json:"at"`
	Stage       string    `json:"stage"`
	Result      string    `json:"result"`
	Elapsed     int64     `json:"ms,omitempty"`
	Ordinal     int       `json:"ordinal,omitempty"`
	Generations int       `json:"generations,omitempty"`
	TicketReads uint64    `json:"ticketReads"`
}

func Measure(directory, id, stage string) func(error) {
	start := time.Now()
	writeTiming(directory, id, timing{At: start.UTC(), Stage: stage, Result: "start"})
	return func(err error) {
		result := "ok"
		switch {
		case errors.Is(err, context.DeadlineExceeded):
			result = "timeout"
		case errors.Is(err, context.Canceled):
			result = "cancelled"
		case errors.Is(err, os.ErrNotExist):
			result = "missing"
		case err != nil:
			result = "error"
		}
		writeTiming(directory, id, timing{At: time.Now().UTC(), Stage: stage, Result: result, Elapsed: time.Since(start).Milliseconds()})
	}
}

func RecordProfileReady(directory, id string, ordinal int) {
	writeTiming(directory, id, timing{At: time.Now().UTC(), Stage: "profile-ready", Result: "ok", Ordinal: ordinal})
}

func RecordCleanup(directory, id string, generations int, reads uint64) {
	writeTiming(directory, id, timing{At: time.Now().UTC(), Stage: "cleanup", Result: "counts", Generations: generations, TicketReads: reads})
}

// Serialize the size check with the append in this process. Other processes
// use a nonblocking advisory lock so logging cannot stall a handoff.
var timingMu sync.Mutex

func writeTiming(directory, id string, event timing) {
	if !safeID(id) {
		return
	}
	dir := filepath.Join(directory, "supervisor", "timings")
	if os.MkdirAll(dir, 0700) != nil {
		return
	}
	path := filepath.Join(dir, id+".jsonl")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0600)
	if err != nil {
		return
	}
	defer f.Close()
	timingMu.Lock()
	defer timingMu.Unlock()
	if unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB) != nil {
		return
	}
	defer unix.Flock(int(f.Fd()), unix.LOCK_UN)
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return
	}
	raw, err := json.Marshal(event)
	if err != nil || info.Size()+int64(len(raw))+1 > 64<<10 {
		return
	}
	_, _ = f.Write(append(raw, '\n'))
	if info.Size() != 0 {
		return
	}
	files, _ := os.ReadDir(dir)
	var logs []os.FileInfo
	for _, entry := range files {
		if strings.HasSuffix(entry.Name(), ".jsonl") {
			if fi, e := entry.Info(); e == nil && fi.Mode().IsRegular() {
				logs = append(logs, fi)
			}
		}
	}
	slices.SortFunc(logs, func(a, b os.FileInfo) int { return b.ModTime().Compare(a.ModTime()) })
	for _, old := range logs[min(20, len(logs)):] {
		_ = os.Remove(filepath.Join(dir, old.Name()))
	}
}
