//go:build ios

package main

import (
	"strings"
	"testing"
	"time"

	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/mobileclient"
	"shioji/internal/protocol"
)

func TestMobileMultiDeviceSyncDoesNotThrashTranscriptRevs(t *testing.T) {
	shared := newMobileShared()
	root := &mobileApp{mobileShared: shared, model: app.NewModel()}

	devA := &mobileApp{
		mobileShared: shared,
		owner:        root,
		model:        app.NewModel(),
		endpoint:     mobileclient.Endpoint{DeviceID: "dev-a", Address: "mac-a.local:22"},
	}
	devA.model.Connected = true
	devA.model.Snapshot.DeviceID = "dev-a"
	devA.model.SessionID = "sa"
	devA.model.Details["sa"] = domain.SessionDetail{
		Session: domain.Session{ID: "sa", Title: "Session A", Status: domain.ExecutionCompleted},
		Items:   []domain.Item{{ID: "a1", Kind: "assistant", Text: "hello from A", Final: true, Order: 1}},
	}

	devB := &mobileApp{
		mobileShared: shared,
		owner:        root,
		model:        app.NewModel(),
		endpoint:     mobileclient.Endpoint{DeviceID: "dev-b", Address: "mac-b.local:22"},
	}
	devB.model.Connected = false
	devB.model.Snapshot.DeviceID = "dev-b"
	devB.model.SessionID = "sb"
	devB.model.Details["sb"] = domain.SessionDetail{
		Session: domain.Session{ID: "sb", Title: "Session B", Status: domain.ExecutionCompleted},
		Items:   []domain.Item{{ID: "b1", Kind: "assistant", Text: "hello from B", Final: true, Order: 1}},
	}

	shared.poolDevices["dev-a"] = devA
	shared.poolDevices["dev-b"] = devB
	shared.focusedDeviceID = "dev-a"

	// Initial sync primes per-device hashes and signals.
	root.Sync()
	revA0 := devA.transcriptRev("sa").Peek()
	revB0 := devB.transcriptRev("sb").Peek()

	// Stationary repeated syncs across two devices must not bump either session.
	for i := range 5 {
		root.Sync()
		if got := devA.transcriptRev("sa").Peek(); got != revA0 {
			t.Fatalf("stationary sync %d bumped devA transcriptRev: got %d want %d", i+1, got, revA0)
		}
		if got := devB.transcriptRev("sb").Peek(); got != revB0 {
			t.Fatalf("stationary sync %d bumped devB transcriptRev: got %d want %d", i+1, got, revB0)
		}
	}

	// Structural update on devA must bump only devA, leaving devB untouched.
	dA := devA.model.Details["sa"]
	dA.Items = append(dA.Items, domain.Item{ID: "a2", Kind: "user", Text: "next", Final: true, Order: 2})
	devA.model.Details["sa"] = dA
	root.Sync()

	if got := devA.transcriptRev("sa").Peek(); got != revA0+1 {
		t.Fatalf("expected devA transcriptRev to increment by 1, got %d (was %d)", got, revA0)
	}
	if got := devB.transcriptRev("sb").Peek(); got != revB0 {
		t.Fatalf("devA update must not bump devB transcriptRev: got %d want %d", got, revB0)
	}
}

func TestMobileEvictedHistoryPrunesStreamItemSignalCache(t *testing.T) {
	a := &mobileApp{mobileShared: newMobileShared(), model: app.NewModel()}
	largeReply := strings.Repeat("移动端历史回复", 32*1024)
	a.model.Details["bg"] = domain.SessionDetail{
		Session: domain.Session{ID: "bg", Title: "Background", Status: domain.ExecutionCompleted},
		Items:   []domain.Item{{ID: "item-1", Kind: "assistant", Text: largeReply, Final: true, Order: 1}},
	}
	a.Sync()

	key := mobileStreamItemKey("bg", "item-1")
	sig := a.streamItems[key]
	if sig == nil || sig.text.Peek() != largeReply {
		t.Fatalf("expected streamItems[%q] to hold large reply before eviction", key)
	}

	delete(a.model.Details, "bg")
	a.Sync()

	if _, exists := a.streamItems[key]; exists {
		t.Fatalf("expected evicted streamItems[%q] to be pruned", key)
	}
	if got := sig.text.Peek(); got != "" {
		t.Fatalf("expected evicted signal text to be cleared, got len=%d", len(got))
	}
}

func TestMobileStreamingArtideckLinkBumpsTranscriptRev(t *testing.T) {
	a := &mobileApp{mobileShared: newMobileShared(), model: app.NewModel()}
	a.model.Connected = true
	a.model.WorkerMinor = protocol.ArtideckMinor
	a.model.SessionID = "s1"
	a.model.Details["s1"] = domain.SessionDetail{
		Session: domain.Session{ID: "s1", Status: domain.ExecutionRunning},
		Items: []domain.Item{{
			ID:    "a1",
			Kind:  "assistant",
			Text:  "查看画板：\nhttp://127.0.0.1:27319/artboard/ab",
			Final: false,
			Order: 1,
		}},
	}
	a.Sync()
	revBefore := a.transcriptRev("s1").Peek()

	// Complete the standalone Artideck URL line while still streaming (Final=false).
	d := a.model.Details["s1"]
	d.Items[0].Text = "查看画板：\nhttp://127.0.0.1:27319/artboard/abc123\n"
	a.model.Details["s1"] = d
	a.Sync()

	revAfterCard := a.transcriptRev("s1").Peek()
	if revAfterCard <= revBefore {
		t.Fatalf("expected transcriptRev to bump when standalone Artideck URL completes mid-stream (before=%d after=%d)", revBefore, revAfterCard)
	}

	// Additional prose streaming after the in-place card must also refresh the trailing block.
	d = a.model.Details["s1"]
	d.Items[0].Text += "后续说明文字"
	a.model.Details["s1"] = d
	a.Sync()

	if got := a.transcriptRev("s1").Peek(); got <= revAfterCard {
		t.Fatalf("expected transcriptRev to bump when prose continues after an in-place Artideck card (afterCard=%d now=%d)", revAfterCard, got)
	}

	// Ordinary streaming without Artideck links must still avoid structural bumps.
	a.model.Details["s2"] = domain.SessionDetail{
		Session: domain.Session{ID: "s2", Status: domain.ExecutionRunning},
		Items:   []domain.Item{{ID: "p1", Kind: "assistant", Text: "hello ", Final: false, Order: 1}},
	}
	a.Sync()
	plainRev := a.transcriptRev("s2").Peek()
	d2 := a.model.Details["s2"]
	d2.Items[0].Text = "hello world"
	a.model.Details["s2"] = d2
	a.Sync()
	if got := a.transcriptRev("s2").Peek(); got != plainRev {
		t.Fatalf("ordinary streaming delta should not bump transcriptRev: got %d want %d", got, plainRev)
	}
}

func TestMobileTurnUsageUpdateBumpsTranscriptRev(t *testing.T) {
	a := &mobileApp{mobileShared: newMobileShared(), model: app.NewModel()}
	a.model.SessionID = "s1"
	in1 := int64(1212)
	completed := time.Now()
	a.model.Details["s1"] = domain.SessionDetail{
		Session: domain.Session{ID: "s1", Status: domain.ExecutionCompleted},
		Turns:   []domain.Turn{{ID: "t1", Status: domain.ExecutionCompleted, CompletedAt: &completed, InputTokens: &in1}},
		Items:   []domain.Item{{ID: "a1", TurnID: "t1", Kind: "assistant", Text: "done", Final: true, Order: 1}},
	}
	a.Sync()
	revBefore := a.transcriptRev("s1").Peek()

	in2 := int64(4321)
	d := a.model.Details["s1"]
	d.Turns[0].InputTokens = &in2
	a.model.Details["s1"] = d
	a.Sync()

	if got := a.transcriptRev("s1").Peek(); got <= revBefore {
		t.Fatalf("expected transcriptRev to bump when turn InputTokens updates (before=%d after=%d)", revBefore, got)
	}
}
