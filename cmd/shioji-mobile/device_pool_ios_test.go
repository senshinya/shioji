package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/mobileclient"
)

func newTestPoolApp(t *testing.T) *mobileApp {
	t.Helper()
	root := &mobileApp{
		mobileShared: newMobileShared(),
		model:        app.NewModel(),
		history:      make(map[string]*mobileTranscriptList),
	}
	root.rootDirectory = t.TempDir()
	return root
}

func attachTestPoolDevice(root *mobileApp, id, name string, connected bool) *mobileApp {
	ep := mobileclient.Endpoint{DeviceID: id, Address: id + ".local:22"}
	dev := &mobileApp{
		mobileShared: root.mobileShared,
		owner:        root,
		endpoint:     ep,
		model:        app.NewModel(),
		history:      make(map[string]*mobileTranscriptList),
	}
	dev.model.Snapshot.DeviceID = id
	dev.model.Connected = connected
	dev.model.Preferences = root.preferences.Normalized()
	root.savedDevices.Devices = append(root.savedDevices.Devices, savedMobileDevice{
		Slot:     id,
		Name:     name,
		Endpoint: ep,
	})
	root.poolDevices[id] = dev
	_, _ = root.devicePool.TryAcquire(id, nil, nil)
	return dev
}

func TestMobilePreferencesMigrationAndSync(t *testing.T) {
	root := newTestPoolApp(t)
	// Seed a legacy per-device state.json (no preferences.json yet).
	slotDir := filepath.Join(root.rootDirectory, "devices", "slot-a")
	if err := os.MkdirAll(slotDir, 0o700); err != nil {
		t.Fatal(err)
	}
	legacyModel := app.NewModel()
	legacyModel.Preferences.Appearance = "dark"
	legacyModel.Preferences.ReplySize = 17
	legacyModel.Preferences.MobileMaxConnections = 8
	legacyModel.Preferences.CollapseLatestTools = true
	if err := legacyModel.Save(filepath.Join(slotDir, "state.json")); err != nil {
		t.Fatal(err)
	}
	root.savedDevices = savedMobileDevices{
		Active: "dev-a",
		Devices: []savedMobileDevice{{
			Slot:     "slot-a",
			Name:     "Mac A",
			Endpoint: mobileclient.Endpoint{DeviceID: "dev-a", Address: "a.local:22"},
		}},
	}

	root.loadPreferences()
	if root.prefsWriter != nil {
		root.prefsWriter.Close()
		root.prefsWriter = nil
	}

	if root.preferences.Appearance != "dark" || root.preferences.ReplySize != 17 || !root.preferences.CollapseLatestTools {
		t.Fatalf("migrated preferences mismatch: %+v", root.preferences)
	}
	if root.connectionLimit() != 8 || root.devicePool.Limit() != 8 {
		t.Fatalf("migrated connection limit = %d / pool %d, want 8", root.connectionLimit(), root.devicePool.Limit())
	}

	// Verify preferences.json was persisted on migration.
	raw, err := os.ReadFile(filepath.Join(root.rootDirectory, "preferences.json"))
	if err != nil {
		t.Fatalf("expected preferences.json to be written on migration: %v", err)
	}
	var diskPrefs app.ClientPreferences
	if err := json.Unmarshal(raw, &diskPrefs); err != nil {
		t.Fatalf("unmarshal preferences.json: %v", err)
	}
	if diskPrefs.Appearance != "dark" || diskPrefs.MobileMaxConnections != 8 {
		t.Fatalf("persisted preferences mismatch: %+v", diskPrefs)
	}

	// Verify syncPreferences propagates changes to all pooled devices.
	devA := attachTestPoolDevice(root, "dev-a", "Mac A", true)
	devB := attachTestPoolDevice(root, "dev-b", "Mac B", false)
	root.preferences.ReplySize = 19
	root.preferences.MobileMaxConnections = 3
	if err := root.savePreferences(); err != nil {
		t.Fatalf("savePreferences: %v", err)
	}
	if devA.model.Preferences.ReplySize != 19 || devB.model.Preferences.ReplySize != 19 {
		t.Fatalf("pooled devices did not receive synced ReplySize: A=%d B=%d", devA.model.Preferences.ReplySize, devB.model.Preferences.ReplySize)
	}
	if devA.model.Preferences.MobileMaxConnections != 3 || devB.model.Preferences.MobileMaxConnections != 3 {
		t.Fatalf("pooled devices did not receive synced MobileMaxConnections: A=%d B=%d", devA.model.Preferences.MobileMaxConnections, devB.model.Preferences.MobileMaxConnections)
	}
}

func TestMobileConnectionLimitEvictionAndProtection(t *testing.T) {
	root := newTestPoolApp(t)
	root.devicePool = mobileclient.NewConnectionPool(5)

	d1 := attachTestPoolDevice(root, "d1", "Mac 1", true)
	d2 := attachTestPoolDevice(root, "d2", "Mac 2", true)
	d3 := attachTestPoolDevice(root, "d3", "Mac 3", true)
	d4 := attachTestPoolDevice(root, "d4", "Mac 4", true)
	d5 := attachTestPoolDevice(root, "d5", "Mac 5", true)

	// Protect d1 (focused), d2 (parallel pane), d3 (in-flight submission).
	// d4 and d5 are idle and eligible for eviction.
	root.focusedDeviceID = "d1"
	root.parallelDevice = d2
	d3.model.Pending["op-1"] = domain.Submission{OperationID: "op-1", SessionID: "s1", Text: "hello"}

	// Lower limit to 2: d4 and d5 (idle) should be evicted, while d1/d2/d3 remain hard-protected.
	root.setConnectionLimit(2)

	if root.connectionLimit() != 2 || root.devicePool.Limit() != 2 {
		t.Fatalf("limit = %d / pool %d, want 2", root.connectionLimit(), root.devicePool.Limit())
	}
	for _, kept := range []*mobileApp{d1, d2, d3} {
		if kept.closed || root.poolDevices[kept.endpoint.DeviceID] == nil {
			t.Fatalf("protected device %s was unexpectedly evicted (closed=%v)", kept.endpoint.DeviceID, kept.closed)
		}
	}
	for _, gone := range []*mobileApp{d4, d5} {
		if !gone.closed || root.poolDevices[gone.endpoint.DeviceID] != nil {
			t.Fatalf("idle device %s should have been evicted (closed=%v)", gone.endpoint.DeviceID, gone.closed)
		}
	}

	// Clearing in-flight work on d3 allows enforceConnectionLimit() to trim it down to limit=2.
	delete(d3.model.Pending, "op-1")
	root.enforceConnectionLimit()
	if !d3.closed || root.poolDevices["d3"] != nil {
		t.Fatalf("d3 should be evicted once in-flight work clears")
	}
	if root.devicePool.Len() != 2 {
		t.Fatalf("pool len = %d, want 2", root.devicePool.Len())
	}
}

func TestMobileEvictionPriorityTiers(t *testing.T) {
	root := newTestPoolApp(t)
	root.devicePool = mobileclient.NewConnectionPool(1)
	d1 := attachTestPoolDevice(root, "d1", "Mac 1", true)
	root.focusedDeviceID = "d1"

	// With limit=1 and d1 focused:
	// - acquireParallel hard-protects focused device d1 (-1) so TryAcquire fails with ErrConnectionLimitReached.
	if p := root.evictionPriority(acquireParallel)("d1"); p >= 0 {
		t.Fatalf("acquireParallel should hard-protect focused device, got priority %d", p)
	}
	if _, err := root.devicePool.TryAcquire("d2", root.evictionPriority(acquireParallel), root.evictPoolDevice); err != mobileclient.ErrConnectionLimitReached {
		t.Fatalf("expected ErrConnectionLimitReached for parallel acquire at limit=1, got %v", err)
	}

	// - acquireFocus assigns soft priority (>= 0) to focused device so switching focus works even at limit=1.
	if p := root.evictionPriority(acquireFocus)("d1"); p < 0 {
		t.Fatalf("acquireFocus should allow replacing focused device at limit=1, got priority %d", p)
	}

	// - An open pushed window owned by d1 hard-protects d1 during background trim.
	page := &mygo.Window{}
	root.windowOwner[page] = d1
	root.focusedDeviceID = ""
	if p := root.evictionPriority(acquireBackground)("d1"); p >= 0 {
		t.Fatalf("acquireBackground should hard-protect device with open pushed page, got priority %d", p)
	}
	delete(root.windowOwner, page)
	if p := root.evictionPriority(acquireBackground)("d1"); p != 0 {
		t.Fatalf("idle device should have background priority 0, got %d", p)
	}
}

func TestMobileTotalAttentionCountAggregatesPoolAndOverflow(t *testing.T) {
	root := newTestPoolApp(t)
	d1 := attachTestPoolDevice(root, "d1", "Mac 1", true)
	d2 := attachTestPoolDevice(root, "d2", "Mac 2", true)

	// Device 1: 1 pending request + 1 pending local send.
	d1.model.Snapshot.Workspaces = []domain.Workspace{{ID: "w1", DeviceID: "d1", Name: "WS1"}}
	d1.model.Snapshot.Sessions = []domain.Session{{ID: "s1", WorkspaceID: "w1", Title: "S1"}}
	d1.model.Snapshot.PendingRequests = []domain.PendingRequest{
		{ID: "req-1", SessionID: "s1", State: domain.RequestPending},
	}
	d1.model.Pending["op-1"] = domain.Submission{OperationID: "op-1", SessionID: "s1"}

	// Device 2 (also in pool): 2 pending requests.
	d2.model.Snapshot.Workspaces = []domain.Workspace{{ID: "w2", DeviceID: "d2", Name: "WS2"}}
	d2.model.Snapshot.Sessions = []domain.Session{{ID: "s2", WorkspaceID: "w2", Title: "S2"}}
	d2.model.Snapshot.PendingRequests = []domain.PendingRequest{
		{ID: "req-2", SessionID: "s2", State: domain.RequestPending},
		{ID: "req-3", SessionID: "s2", State: domain.RequestPending},
	}

	// Device 3 (overflow, NOT in poolDevices, only in savedDevices + sessionCatalogs): 1 pending request.
	root.savedDevices.Devices = append(root.savedDevices.Devices, savedMobileDevice{
		Slot:     "d3",
		Name:     "Mac 3",
		Endpoint: mobileclient.Endpoint{DeviceID: "d3", Address: "d3.local:22"},
	})
	root.sessionCatalogs = map[string]mobileclient.DeviceCatalog{
		"d3": {
			Name:    "Mac 3",
			Address: "d3.local:22",
			Snapshot: domain.Snapshot{
				DeviceID:   "d3",
				Workspaces: []domain.Workspace{{ID: "w3", DeviceID: "d3", Name: "WS3"}},
				Sessions:   []domain.Session{{ID: "s3", WorkspaceID: "w3", Title: "S3"}},
				PendingRequests: []domain.PendingRequest{
					{ID: "req-4", SessionID: "s3", State: domain.RequestPending},
				},
			},
		},
		// Also include d1 in sessionCatalogs to verify it isn't double-counted.
		"d1": {
			Name:     "Mac 1",
			Address:  "d1.local:22",
			Snapshot: d1.model.Snapshot,
		},
	}

	if got := root.totalAttentionCount(); got != 5 {
		t.Fatalf("totalAttentionCount() = %d, want 5 (1 req + 1 pending on d1, 2 req on d2, 1 overflow req on d3)", got)
	}
}

func TestMobileSettingsShowsAndSearchesConnectionLimit(t *testing.T) {
	root := newTestPoolApp(t)
	root.preview = true

	tester := ui.NewTester(func() {
		root.settingsView()
	}, 390, 844)
	tester.Advance(time.Second)

	if !tester.HasText("连接") || !tester.HasText("最多 5 台") {
		t.Fatalf("settingsView missing default connection limit row: texts=%v", tester.Texts())
	}

	root.setConnectionLimit(8)
	tester.Frame()
	if !tester.HasText("最多 8 台") {
		t.Fatalf("settingsView did not reflect updated connection limit 8: texts=%v", tester.Texts())
	}

	// Search settings for connection limit keywords.
	for _, query := range []string{"连接上限", "并发", "连接池"} {
		root.settingsQuery = query
		root.Sync()
		tester.Frame()
		if !tester.HasText("同时连接设备上限") {
			t.Fatalf("settings search for %q did not match 同时连接设备上限: texts=%v", query, tester.Texts())
		}
	}
}
