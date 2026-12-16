package chromium

import (
	"reflect"
	"testing"
)

func TestPrewarmDefersNavigationUntilOpen(t *testing.T) {
	oldAPI, oldRunning := api, running
	t.Cleanup(func() {
		discardPrepared()
		api, running = oldAPI, oldRunning
	})
	var calls []string
	api.prepare = func() uintptr { calls = append(calls, "prepare"); return 41 }
	api.theme = func(h uintptr, dark int32) {
		if h != 41 || dark != 1 {
			t.Fatal(h, dark)
		}
		calls = append(calls, "theme")
	}
	api.load = func(h uintptr, url string) { calls = append(calls, url) }
	api.create = func(url string, dark int32) uintptr { calls = append(calls, "cold"); return 42 }
	api.close = func(h uintptr) { calls = append(calls, "close") }
	running = false
	SetStandby(true)
	if len(calls) != 0 {
		t.Fatal(calls)
	}
	running = true
	SetStandby(true)
	SetStandby(true)
	if !reflect.DeepEqual(calls, []string{"prepare"}) {
		t.Fatal(calls)
	}
	staleFailure := failures[41]
	b := New("http://127.0.0.1:1234", true)
	if b == nil || b.NativeView() != 41 || failures[41] != nil {
		t.Fatal("prepared board not handed off")
	}
	staleFailure()
	second := New("https://example.test", false)
	if second == nil || second.NativeView() != 42 {
		t.Fatal("reused a navigated view")
	}
	if !reflect.DeepEqual(calls, []string{"prepare", "theme", "http://127.0.0.1:1234", "cold"}) {
		t.Fatal(calls)
	}
	b.Close()
	second.Close()
}

func TestFailedPrewarmDoesNotDisableEngine(t *testing.T) {
	oldAPI, oldRunning := api, running
	t.Cleanup(func() {
		discardPrepared()
		api, running = oldAPI, oldRunning
	})
	closed := 0
	api.prepare = func() uintptr { return 51 }
	api.create = func(string, int32) uintptr { return 52 }
	api.close = func(uintptr) { closed++ }
	running = true
	SetStandby(true)
	failures[51]()
	discardPrepared()
	if closed != 1 || failures[51] != nil {
		t.Fatal("failed canvas not released")
	}
	b := New("https://example.test", false)
	if b == nil || b.NativeView() != 52 {
		t.Fatal("cold creation unavailable")
	}
	b.Close()
}

func TestDisablingStandbyReleasesOnlyTheIdleRenderer(t *testing.T) {
	oldAPI, oldRunning := api, running
	t.Cleanup(func() {
		discardPrepared()
		api, running = oldAPI, oldRunning
	})
	running = true
	var launched, closed int
	api.prepare = func() uintptr { launched++; return 61 }
	api.close = func(uintptr) { closed++ }
	api.create = func(string, int32) uintptr { return 62 }
	SetStandby(false)
	if launched != 0 {
		t.Fatal("on-demand mode launched a renderer")
	}
	SetStandby(true)
	SetStandby(false)
	SetStandby(false)
	if launched != 1 || closed != 1 || failures[61] != nil || prepared != nil {
		t.Fatal("standby not released")
	}
	b := New("https://example.test", false)
	if b == nil || b.NativeView() != 62 {
		t.Fatal("on-demand open failed")
	}
	SetStandby(false)
	if closed != 1 {
		t.Fatal("active board was interrupted")
	}
	b.Close()
}
