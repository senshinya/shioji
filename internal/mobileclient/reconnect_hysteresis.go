package mobileclient

import (
	"time"

	"shioji/internal/app"
)

const (
	// Anti-flicker reconnect hysteresis timings (#19):
	//  - 0..800ms: silent grace window on transient disconnects
	//  - 800..1200ms: unified calm recovery copy ("正在恢复连接")
	//  - >= 1200ms: refine to concrete substage with 500ms min dwell + supersede-skip
	//  - Ready/Idle: instant 0ms unlock & dismiss
	ReconnectGraceWindow     = 800 * time.Millisecond
	ReconnectRefineThreshold = 1200 * time.Millisecond
	ReconnectMinDwell        = 500 * time.Millisecond
	StaleSocketThreshold     = 3 * time.Second
	UnifiedReconnectLabel    = "正在恢复连接"
)

// IsTransientConnectionPhase reports whether a connection phase represents an
// in-flight transient reconnect/sync step rather than a terminal failure.
func IsTransientConnectionPhase(phase app.ConnectionPhase) bool {
	switch phase {
	case app.ConnectionOpening, app.ConnectionSyncing, app.ConnectionReconnecting, app.ConnectionSwitching:
		return true
	}
	return false
}

type hysteresisPhase int

const (
	hysteresisIdle hysteresisPhase = iota
	hysteresisGrace
	hysteresisUnified
	hysteresisRefined
)

// ReconnectHysteresis prevents rapid stage-label flicker when mobile
// connections bounce across Tailnet/SSH/Sync substages in quick succession.
type ReconnectHysteresis struct {
	phase      hysteresisPhase
	startedAt  time.Time
	shownLabel string
	shownAt    time.Time
}

// NoteTransientStart records the start of a transient disconnect even while
// the UI banner is still hidden inside the grace window so elapsed time is
// measured from the real start of recovery.
func (h *ReconnectHysteresis) NoteTransientStart(now time.Time, phase app.ConnectionPhase) {
	if IsTransientConnectionPhase(phase) && h.phase == hysteresisIdle {
		h.phase = hysteresisGrace
		h.startedAt = now
	}
}

// Resolve applies anti-flicker hysteresis to transient reconnect labels while
// guaranteeing instant 0ms dismissal when connected/idle and immediate
// surfacing for actionable failures (unavailable / worker / sync failed).
func (h *ReconnectHysteresis) Resolve(now time.Time, phase app.ConnectionPhase, rawLabel string) string {
	if phase == app.ConnectionIdle {
		*h = ReconnectHysteresis{}
		return ""
	}
	// The dwell applies only between recovery stages.
	if rawLabel == "" || !IsTransientConnectionPhase(phase) {
		*h = ReconnectHysteresis{}
		return rawLabel
	}
	if h.startedAt.IsZero() {
		h.startedAt = now
	}
	elapsed := now.Sub(h.startedAt)
	targetPhase := hysteresisRefined
	target := rawLabel
	if elapsed < ReconnectRefineThreshold {
		targetPhase = hysteresisUnified
		target = UnifiedReconnectLabel
	}
	if h.phase == hysteresisIdle || h.phase == hysteresisGrace {
		h.phase = targetPhase
		h.shownLabel = target
		h.shownAt = now
		return h.shownLabel
	}
	if h.shownLabel == target {
		h.phase = targetPhase
		return h.shownLabel
	}
	// Hold current transient label for at least ReconnectMinDwell (500ms);
	// once dwell elapses, jump directly to the latest target (supersede-skip),
	// never replaying stale intermediate stages.
	if now.Sub(h.shownAt) < ReconnectMinDwell {
		return h.shownLabel
	}
	h.phase = targetPhase
	h.shownLabel = target
	h.shownAt = now
	return h.shownLabel
}

// NextUpdate reports how long the caller should wait before re-evaluating
// Resolve so a transient label held by ReconnectRefineThreshold or
// ReconnectMinDwell transitions without waiting for another state change.
func (h *ReconnectHysteresis) NextUpdate(now time.Time, phase app.ConnectionPhase, rawLabel string) time.Duration {
	if rawLabel == "" || !IsTransientConnectionPhase(phase) || h.phase < hysteresisUnified || h.shownLabel == rawLabel {
		return 0
	}
	var wait time.Duration
	if !h.startedAt.IsZero() && h.phase == hysteresisUnified {
		if refineWait := ReconnectRefineThreshold - now.Sub(h.startedAt); refineWait > wait {
			wait = refineWait
		}
	}
	if !h.shownAt.IsZero() {
		if dwellWait := ReconnectMinDwell - now.Sub(h.shownAt); dwellWait > wait {
			wait = dwellWait
		}
	}
	return wait
}

// ShouldRebuildStaleSockets reports whether foreground resumption after an
// away duration should aggressively rebuild stale mobile sockets (>= 3s when
// network path changed or any pooled device dropped, or >= 10s unconditionally).
func ShouldRebuildStaleSockets(away time.Duration, pathDirty, anyDisconnected bool) bool {
	if away >= 10*time.Second {
		return true
	}
	return away >= StaleSocketThreshold && (pathDirty || anyDisconnected)
}
