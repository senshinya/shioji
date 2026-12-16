package mobileclient

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestSavedDeviceMergesRoutesWithoutDuplicatingWorker(t *testing.T) {
	var device SavedDevice
	if err := json.Unmarshal([]byte(`{"slot":"work","endpoint":{"deviceID":"worker","address":"mac.local:22","user":"alice","hostFingerprint":"direct-pin"}}`), &device); err != nil {
		t.Fatal(err)
	}
	lan := device.Endpoint
	mesh := Endpoint{DeviceID: "worker", Address: "100.64.0.2:22", User: "bob", HostFingerprint: "mesh-pin", TailnetPeerID: "peer"}
	next, err := device.WithRoute(mesh)
	if err != nil {
		t.Fatal(err)
	}
	if next.Slot != "work" || next.Endpoint != lan || len(next.Routes) != 2 || next.Routes[0] != lan || next.Routes[1] != mesh {
		t.Fatalf("did not preserve the existing route and device slot: %+v", next)
	}
	if mesh.RouteID() == lan.RouteID() || mesh.RouteID() == "" {
		t.Fatal("routes do not have distinct, stable IDs")
	}
	newTrust := mesh
	newTrust.HostFingerprint = "new-mesh-pin"
	repaired, err := next.WithRoute(newTrust)
	if err != nil || len(repaired.Routes) != 2 || repaired.Routes[1] != newTrust || repaired.Routes[0] != lan || next.Routes[1] != mesh {
		t.Fatal("reverification failed to replace exactly one scoped route", repaired, err)
	}
	other := mesh
	other.DeviceID = "different-worker"
	if _, err := repaired.WithRoute(other); err == nil {
		t.Fatal("foreign Worker was merged into this device")
	}
	raw, err := json.Marshal(repaired)
	if err != nil || json.Unmarshal(raw, &device) != nil || device.Routes[1].RouteID() != newTrust.RouteID() {
		t.Fatal("routes did not survive persistence", err)
	}
}

func TestSavedDeviceRemovesOnlyVerifiedRouteAndPromotesReplacement(t *testing.T) {
	first := Endpoint{DeviceID: "worker", Address: "mac.local:22", User: "alice", HostFingerprint: "direct-pin"}
	second := Endpoint{DeviceID: "worker", Address: "100.64.0.2:22", User: "bob", HostFingerprint: "tailnet-pin", TailnetPeerID: "peer"}
	device := SavedDevice{Slot: "worker-slot", Endpoint: first, Routes: []Endpoint{first, second}, Name: "Build Mac"}
	next, err := device.WithoutRoute(first.RouteID(), second.RouteID())
	if err != nil || next.Endpoint != second || next.Slot != device.Slot || next.Name != device.Name ||
		len(next.Endpoints()) != 1 || next.Endpoints()[0] != second || len(device.Endpoints()) != 2 || device.Endpoints()[0] != first {
		t.Fatalf("unexpected route or device changes: %+v (%v)", next, err)
	}
	if _, err := next.WithoutRoute(second.RouteID(), ""); err == nil {
		t.Fatal("removed the last enrolled route")
	}
	edited := first
	edited.HostFingerprint = "new-pin"
	if _, err := device.WithoutRoute(edited.RouteID(), second.RouteID()); err == nil {
		t.Fatal("a route with changed trust settings was removed")
	}
}

func TestSavedMacRoutesMigrateBuildPathsWithoutChangingTrust(t *testing.T) {
	const dir = "/Users/test/Library/Application Support/Shioji/worker"
	ep := Endpoint{User: "work", Address: "work:22", StateDirectory: dir, DeviceID: "mac", HostFingerprint: "pin", TailnetPeerID: "peer"}
	ep.WorkerPath = dir + "/updates/" + strings.Repeat("a", 64) + "/shioji-worker"
	gateway := ep
	gateway.RelayID, gateway.DeviceID = ep.DeviceID, "box"
	saved := SavedDevice{Slot: "keep", Endpoint: ep, Routes: []Endpoint{ep, gateway}}
	raw, err := json.Marshal(saved)
	if err != nil {
		t.Fatal(err)
	}
	var loaded SavedDevice
	if err = json.Unmarshal(raw, &loaded); err != nil {
		t.Fatal(err)
	}
	want, via := ep, gateway
	want.WorkerPath, via.WorkerPath = DefaultWorkerPath, DefaultWorkerPath
	if loaded.Slot != "keep" || loaded.Endpoint != want || len(loaded.Routes) != 2 || loaded.Routes[0] != want || loaded.Routes[1] != via {
		t.Fatal("migration changed route identity or trust", loaded)
	}
	ep.WorkerPath = dir + "/updates/" + strings.Repeat("b", 64) + "/shioji-worker"
	if ep.RouteID() != want.RouteID() {
		t.Fatal("worker replacement changed route ID")
	}
	if b, err := json.Marshal(loaded); err != nil || strings.Contains(string(b), "/updates/") {
		t.Fatal("re-saved a pinned path", err)
	}
}
