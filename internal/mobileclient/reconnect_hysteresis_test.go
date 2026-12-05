package mobileclient

import (
	"testing"
	"time"

	"shioji/internal/app"
)

func TestReconnectHysteresisLifecycleAndSupersedeSkip(t *testing.T) {
	t0 := time.Date(2026, 12, 4, 15, 0, 0, 0, time.UTC)
	var h ReconnectHysteresis

	// 0..800ms: grace tracks start time even while banner is hidden.
	h.NoteTransientStart(t0, app.ConnectionOpening)

	// 800..1200ms: unified calm recovery label.
	if got := h.Resolve(t0.Add(800*time.Millisecond), app.ConnectionOpening, "正在连接"); got != UnifiedReconnectLabel {
		t.Fatalf("at 800ms got %q, want %q", got, UnifiedReconnectLabel)
	}
	if wait := h.NextUpdate(t0.Add(800*time.Millisecond), app.ConnectionOpening, "正在连接"); wait != 500*time.Millisecond {
		t.Fatalf("at 800ms NextUpdate = %v, want 500ms", wait)
	}
	// Even if substage changes at 1000ms, stay on unified label.
	if got := h.Resolve(t0.Add(1000*time.Millisecond), app.ConnectionReconnecting, "正在重连"); got != UnifiedReconnectLabel {
		t.Fatalf("at 1000ms got %q, want %q", got, UnifiedReconnectLabel)
	}
	if wait := h.NextUpdate(t0.Add(1000*time.Millisecond), app.ConnectionReconnecting, "正在重连"); wait != 300*time.Millisecond {
		t.Fatalf("at 1000ms NextUpdate = %v, want 300ms", wait)
	}

	// At 1200ms elapsed, only 400ms has elapsed since 800ms shownAt (< 500ms min dwell),
	// so the unified label holds until 1300ms (800 + 500).
	if got := h.Resolve(t0.Add(1200*time.Millisecond), app.ConnectionReconnecting, "正在重连"); got != UnifiedReconnectLabel {
		t.Fatalf("at 1200ms (dwell 400ms) got %q, want %q", got, UnifiedReconnectLabel)
	}
	if wait := h.NextUpdate(t0.Add(1200*time.Millisecond), app.ConnectionReconnecting, "正在重连"); wait != 100*time.Millisecond {
		t.Fatalf("at 1200ms NextUpdate = %v, want 100ms", wait)
	}
	// At 1300ms (dwell 500ms), intermediate "正在重连" was superseded by "正在同步会话" —
	// supersede-skip jumps straight to "正在同步会话" without flashing "正在重连".
	if got := h.Resolve(t0.Add(1300*time.Millisecond), app.ConnectionSyncing, "正在同步会话"); got != "正在同步会话" {
		t.Fatalf("at 1300ms supersede-skip got %q, want %q", got, "正在同步会话")
	}
	if wait := h.NextUpdate(t0.Add(1300*time.Millisecond), app.ConnectionSyncing, "正在同步会话"); wait != 0 {
		t.Fatalf("at 1300ms NextUpdate = %v, want 0", wait)
	}

	// Instant Ready unlock (0ms): even 10ms after a label change, idle dismisses immediately.
	if got := h.Resolve(t0.Add(1310*time.Millisecond), app.ConnectionIdle, ""); got != "" {
		t.Fatalf("on Ready got %q, want empty", got)
	}
}

func TestReconnectHysteresisFailureBypassesDwell(t *testing.T) {
	t0 := time.Date(2026, 12, 4, 15, 0, 0, 0, time.UTC)
	var h ReconnectHysteresis

	h.NoteTransientStart(t0, app.ConnectionOpening)
	if got := h.Resolve(t0.Add(850*time.Millisecond), app.ConnectionOpening, "正在连接"); got != UnifiedReconnectLabel {
		t.Fatalf("expected unified label, got %q", got)
	}
	// Real failure surfaces immediately without waiting 500ms dwell.
	if got := h.Resolve(t0.Add(900*time.Millisecond), app.ConnectionUnavailable, "连接不可用"); got != "连接不可用" {
		t.Fatalf("expected immediate failure label, got %q", got)
	}
	if got := h.Resolve(t0.Add(920*time.Millisecond), app.ConnectionWorkerUnavailable, "服务未就绪"); got != "服务未就绪" {
		t.Fatalf("expected immediate worker failure label, got %q", got)
	}
	if got := h.Resolve(t0.Add(930*time.Millisecond), app.ConnectionReconnecting, "正在重连"); got != UnifiedReconnectLabel {
		t.Fatalf("recovery should replace the previous failure immediately, got %q", got)
	}
}

func TestReconnectHysteresisRefinesImmediatelyAfterLongBackgroundGrace(t *testing.T) {
	t0 := time.Date(2026, 12, 4, 15, 0, 0, 0, time.UTC)
	var h ReconnectHysteresis

	// Background grace can last 3s (> 1200ms); once grace expires, banner
	// starts directly on the refined substage label.
	h.NoteTransientStart(t0, app.ConnectionReconnecting)
	if got := h.Resolve(t0.Add(3100*time.Millisecond), app.ConnectionReconnecting, "正在重连"); got != "正在重连" {
		t.Fatalf("after 3.1s background grace got %q, want %q", got, "正在重连")
	}
}

func TestShouldRebuildStaleSockets(t *testing.T) {
	if ShouldRebuildStaleSockets(2*time.Second, true, true) {
		t.Fatal("should not rebuild below 3s threshold")
	}
	if ShouldRebuildStaleSockets(3*time.Second, false, false) {
		t.Fatal("should not rebuild at 3s when path is clean and all devices remain connected")
	}
	if !ShouldRebuildStaleSockets(3*time.Second, true, false) {
		t.Fatal("expected rebuild at 3s when NWPathMonitor marked path dirty")
	}
	if !ShouldRebuildStaleSockets(3*time.Second, false, true) {
		t.Fatal("expected rebuild at 3s when a pooled device dropped")
	}
	if !ShouldRebuildStaleSockets(10*time.Second, false, false) {
		t.Fatal("expected unconditional rebuild at 10s")
	}
}
