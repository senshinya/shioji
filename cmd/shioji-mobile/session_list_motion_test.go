//go:build ios || android

package main

import (
	"bytes"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/mobileclient"
)

func cachedListFixture(t *testing.T) (*mobileApp, *ui.Tester) {
	t.Helper()
	a := &mobileApp{mobileShared: newMobileShared(), model: app.NewModel()}
	a.preview = true
	a.savedDevices.Devices = []savedMobileDevice{{Endpoint: mobileclient.Endpoint{DeviceID: "remote"}, Name: "Remote"}}
	a.sessionCatalogs = map[string]mobileclient.DeviceCatalog{"remote": {Snapshot: domain.Snapshot{
		DeviceID:   "remote",
		Workspaces: []domain.Workspace{{ID: "w", DeviceID: "remote", Name: "Project"}},
		Sessions: []domain.Session{
			{ID: "a", WorkspaceID: "w", Title: "A", Status: domain.ExecutionIdle, HarnessID: "codex"},
			{ID: "b", WorkspaceID: "w", Title: "B", Status: domain.ExecutionIdle, HarnessID: "codex"},
			{ID: "c", WorkspaceID: "w", Title: "C", Status: domain.ExecutionIdle, HarnessID: "codex"},
		},
	}}}
	a.Sync()
	tt := ui.NewTester(a.homeView, 390, 600)
	t.Cleanup(tt.Close)
	tt.Advance(time.Second)
	return a, tt
}

func TestSessionListCachedRefreshMovesInsertsAndRemoves(t *testing.T) {
	a, tt := cachedListFixture(t)
	before, ok := tt.Find("C")
	if !ok {
		t.Fatal("missing cached row", tt.Texts())
	}
	cat := a.sessionCatalogs["remote"]
	cat.RequestedAt = time.Now()
	rows := cat.Snapshot.Sessions
	rows[2].Status = domain.ExecutionRunning
	rows[2].Title = "Renamed"
	cat.Snapshot.Sessions = []domain.Session{rows[0], rows[2], {ID: "d", WorkspaceID: "w", Title: "New", Status: domain.ExecutionIdle}}
	a.sessionCatalogs["remote"] = cat
	a.Sync()
	tt.Render()
	start, _ := tt.Find("Renamed")
	tt.Advance(48 * time.Millisecond)
	mid, _ := tt.Find("Renamed")
	incoming, ok := tt.AccessByRole(ui.RoleButton, "New")
	if !ok || incoming.Bounds.H <= 0 || incoming.Bounds.H >= before.H-1 {
		t.Fatalf("incoming row did not unfold: %v (full %v)", incoming.Bounds, before)
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, "B"); ok {
		t.Fatal("exiting row still actionable")
	}
	tt.Advance(300 * time.Millisecond)
	end, ok := tt.Find("Renamed")
	if !ok || start.Y != before.Y || !(end.Y < mid.Y && mid.Y < before.Y) {
		t.Fatalf("move: %v -> %v -> %v -> %v", before, start, mid, end)
	}
	if _, ok := tt.Find("B"); ok {
		t.Fatal("old session still visible")
	}
}

func TestSessionListInPlaceTitleAndStatusTransition(t *testing.T) {
	a, tt := cachedListFixture(t)
	row, _ := tt.Find("A")
	// Compare the icon slot and title independently at a fixed row position.
	pixels := func(offset, width int) []byte {
		img := tt.Image()
		var pix []byte
		for y := int(row.Y); y < int(row.Y+row.H); y++ {
			i := img.PixOffset(int(row.X)+offset, y)
			pix = append(pix, img.Pix[i:i+4*width]...)
		}
		return pix
	}
	change := func(title string, status domain.ExecutionState, offset, width int) {
		t.Helper()
		before := pixels(offset, width)
		cat := a.sessionCatalogs["remote"]
		cat.Snapshot.Sessions[0].Title = title
		cat.Snapshot.Sessions[0].Status = status
		a.Sync()
		tt.Render()
		tt.Advance(48 * time.Millisecond)
		if !tt.FrameRequested() {
			t.Fatal("animation stopped before the intermediate frame")
		}
		mid := pixels(offset, width)
		tt.Advance(300 * time.Millisecond)
		end := pixels(offset, width)
		// Android's standalone Go test binary has no Java Paint host for glyphs.
		checkPixels := runtime.GOOS != "android" || status == domain.ExecutionFailed
		if checkPixels && (bytes.Equal(before, end) || bytes.Equal(before, mid) || bytes.Equal(mid, end)) {
			t.Fatalf("no intermediate paint for %q %s, row=%v", title, status, row)
		}
		after, ok := tt.AccessByRole(ui.RoleButton, title)
		if !ok || after.Bounds.Y != row.Y {
			t.Fatalf("in-place change moved or lost its button: %+v", after)
		}
		if status == domain.ExecutionFailed && !strings.Contains(after.Value, "执行失败") {
			t.Fatal(after.Value)
		}
	}
	change("Updated title", domain.ExecutionIdle, 40, 160)
	change("Updated title", domain.ExecutionFailed, 8, 24)
}

func TestSessionListRefreshReversesFromVisiblePosition(t *testing.T) {
	a, tt := cachedListFixture(t)
	rowY := func() float32 {
		t.Helper()
		r, ok := tt.Find("C")
		if !ok {
			t.Fatal("lost moving row")
		}
		return r.Y
	}
	setTime := func(stamp time.Time) {
		cat := a.sessionCatalogs["remote"]
		cat.Snapshot.SessionInputTimes = map[string]time.Time{"c": stamp}
		a.sessionCatalogs["remote"] = cat
		a.Sync()
		tt.Render()
	}
	start := rowY()
	setTime(time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC))
	tt.Advance(48 * time.Millisecond)
	mid := rowY()
	if mid >= start-1 {
		t.Fatal("new activity didn't move the row", start, mid)
	}
	setTime(time.Time{})
	if y := rowY(); y > mid+1 || y < mid-1 {
		t.Fatalf("reversal jumped from %g to %g", mid, y)
	}
	tt.Advance(300 * time.Millisecond)
	if y := rowY(); y != start {
		t.Fatalf("row settled at %g, want %g", y, start)
	}
}

func TestSessionListReducedMotionShowsWholeIncomingRow(t *testing.T) {
	a, tt := cachedListFixture(t)
	tt.SetReduceMotion(true)
	tt.Advance(time.Second)
	ref, _ := tt.Find("C")
	cat := a.sessionCatalogs["remote"]
	cat.Snapshot.Sessions[2].ID = "replacement"
	cat.Snapshot.Sessions[2].Title = "Replacement"
	a.Sync()
	tt.Frame()
	incoming, ok := tt.AccessByRole(ui.RoleButton, "Replacement")
	if !ok || incoming.Bounds.H != ref.H {
		t.Fatalf("unexpected reduced motion entry: %v, want height %g", incoming.Bounds, ref.H)
	}
}
