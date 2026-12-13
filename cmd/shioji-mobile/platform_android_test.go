package main

import (
	"encoding/json"
	"testing"

	"github.com/egoist/mygo/ui"
	"shioji/internal/app"
)

func TestAndroidComposerBindings(t *testing.T) {
	var prefs app.ClientPreferences
	for _, tc := range []struct {
		mods          ui.Modifiers
		label, action string
	}{
		{0, "Enter", "newline"},
		{ui.Ctrl, "Ctrl + Enter", "send"},
		{ui.Ctrl | ui.Shift, "Ctrl + Shift + Enter", "steer"},
		{ui.Super, "Meta + Enter", ""},
	} {
		binding := mobileComposerBinding(tc.mods)
		if got := mobileBindingLabel(binding); got != tc.label {
			t.Errorf("label = %q, want %q", got, tc.label)
		}
		if got := prefs.MobileShortcutAction(binding); got != tc.action {
			t.Errorf("%s = %q, want %q", tc.label, got, tc.action)
		}
	}
}

func TestAndroidNetworkSnapshotKeepsHostAddresses(t *testing.T) {
	previous := networkSnapshot.Load()
	defer networkSnapshot.Store(previous)
	s := new(androidNetwork)
	if err := json.Unmarshal([]byte(`{"sequence":2,"route":"wlan0","interfaces":[{"name":"wlan0","index":7,"mtu":1500,"addresses":["192.0.2.45/24","2001:db8::1/64","bad"]}]}`), s); err != nil {
		t.Fatal(err)
	}
	networkSnapshot.Store(s)
	got, err := androidInterfaces()
	if err != nil || len(got) != 1 || got[0].Index != 7 || len(got[0].AltAddrs) != 2 {
		t.Fatalf("network interfaces %v (%v)", got, err)
	}
	if got[0].AltAddrs[0].String() != "192.0.2.45/24" || got[0].AltAddrs[1].String() != "2001:db8::1/64" {
		t.Fatalf("lost host bits in %v", got[0].AltAddrs)
	}
}
