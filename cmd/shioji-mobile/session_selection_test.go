//go:build ios || android

package main

import (
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
)

func TestSessionSelectionWhileConversationIsOpen(t *testing.T) {
	for _, wide := range []bool{false, true} {
		a := &mobileApp{mobileShared: newMobileShared(), model: app.NewModel()}
		a.preview, a.wide = true, wide
		a.seedPreview()
		a.model.SessionID = "review"
		if !wide {
			a.chat = &mygo.Window{}
		}

		tester := ui.NewTester(a.sessionList, 390, 600)
		row, ok := tester.AccessByRole(ui.RoleButton, a.session().Title)
		if !ok || row.Selected != wide {
			t.Errorf("wide=%t: found row=%t, selected=%t", wide, ok, row.Selected)
		}
	}
}
