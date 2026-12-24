// Package perf provides opt-in local latency diagnostics. Callers pass only
// fixed stage names, never identifiers, payloads, paths or raw errors.
package perf

import (
	"context"
	"errors"
	"log"
	"os"
	"time"
)

var Enabled = os.Getenv("SHIOJI_PERF") == "1"

func Since(stage string, start time.Time, err error) {
	if !Enabled {
		return
	}
	result := "ok"
	switch {
	case errors.Is(err, context.Canceled):
		result = "canceled"
	case errors.Is(err, context.DeadlineExceeded):
		result = "timeout"
	case err != nil:
		result = "error"
	}
	log.Printf("perf stage=%s us=%d result=%s", stage, time.Since(start).Microseconds(), result)
}
func Counts(stage string, before, after int64) {
	if Enabled {
		log.Printf("perf stage=%s before=%d after=%d", stage, before, after)
	}
}
