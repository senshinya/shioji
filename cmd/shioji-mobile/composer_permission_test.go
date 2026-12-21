//go:build ios || android

package main

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/domain"
)

func TestRestorePromptButtonIsSeparateFromMobilePermissionChoices(t *testing.T) {
	var selected string
	var revocations int
	choices := []domain.OptionChoice{{ID: "default", Name: "默认"}, {ID: "yolo", Name: "YOLO"}}
	test := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Justify(s.End), s.Align(s.Start)).Children(func() {
			composerPermissionControl(choices, domain.RunConfig{Permission: "default"}, false, false, false,
				func() { revocations++ }, func(id string) { selected = id })
		})
	}, 375, 680)
	click := func(name string) {
		t.Helper()
		if err := test.Click(name); err != nil {
			t.Fatal(err)
		}
		test.Advance(300 * time.Millisecond)
	}
	click("权限")
	mode, ok := test.Find("YOLO")
	button, found := test.Find("恢复逐次询问")
	if !ok || !found || button.Y < mode.Y+mode.H || button.Y+button.H > 680 {
		t.Fatalf("expected a separate button below permission choices: %+v %+v", mode, button)
	}
	click("恢复逐次询问")
	if revocations != 1 || selected != "" || test.HasText("恢复逐次询问") {
		t.Fatal("restore must close the popup without selecting a new mode")
	}
	click("权限")
	click("YOLO")
	if revocations != 1 || selected != "yolo" {
		t.Fatal("selecting a mode must use the existing permission control")
	}
}
