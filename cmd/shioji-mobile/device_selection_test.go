//go:build ios || android

package main

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/mobileclient"
)

func TestSingleColumnDeviceListOnlyHighlightsFirstRowOnTablet(t *testing.T) {
	a := &mobileApp{mobileShared: newMobileShared(), model: app.NewModel()}
	a.preview = true
	a.savedDevices.Devices = []savedMobileDevice{
		{Endpoint: mobileclient.Endpoint{DeviceID: "z"}, Name: "First"},
		{Endpoint: mobileclient.Endpoint{DeviceID: "a"}, Name: "Other"},
	}
	a.padSelectedDeviceID = "a"
	tester := ui.NewTester(a.devicesView, 390, 750)
	defer tester.Close()
	for name, selected := range map[string]bool{"First": isTablet(), "Other": false} {
		row, ok := tester.AccessByRole(ui.RoleButton, name)
		if !ok || row.Selected != selected {
			t.Errorf("%s: found=%t selected=%t", name, ok, row.Selected)
		}
	}
}

func TestDeviceTabReopensFirstDevice(t *testing.T) {
	for _, landscape := range []bool{true, false} {
		a := &mobileApp{mobileShared: newMobileShared(), model: app.NewModel()}
		a.preview, a.wide, a.padLandscape = true, true, landscape
		a.savedDevices.Devices = []savedMobileDevice{
			{Endpoint: mobileclient.Endpoint{DeviceID: "z"}, Name: "First"},
			{Endpoint: mobileclient.Endpoint{DeviceID: "a"}, Name: "Other"},
		}
		a.endpoint = a.savedDevices.Devices[1].Endpoint
		a.showPadDevice()
		if a.padSelectedDeviceID != "a" || a.padRoute != padRouteDevices {
			t.Fatal("a direct link must open the specified device")
		}
		a.selectPadTab(0)
		a.padDeviceQuery = "Other"
		a.selectPadTab(1)
		if a.padSelectedDeviceID != "z" || a.padDeviceQuery != "" || a.endpoint.DeviceID != "a" {
			t.Fatalf("landscape=%v selected=%q query=%q owner=%q", landscape, a.padSelectedDeviceID, a.padDeviceQuery, a.endpoint.DeviceID)
		}
		a.padSelectedDeviceID = padDeviceTailnet
		a.ensurePadDeviceSelection()
		if a.padSelectedDeviceID != padDeviceTailnet {
			t.Fatal("refresh displaced a manual selection")
		}
		a.selectPadTab(0)
		a.selectRailTab(1)
		if a.padSelectedDeviceID != "z" {
			t.Fatal("portrait rail restored the previous selection")
		}
	}
}
