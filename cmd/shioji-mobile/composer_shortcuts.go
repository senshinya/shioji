//go:build ios || android

package main

import (
	"runtime"

	"github.com/egoist/mygo/ui"
)

func mobileComposerBinding(mods ui.Modifiers) string {
	// Keep the persisted shortcut names distinct. Android's primary
	// accelerator is Ctrl, and the optional Meta key stays assignable.
	if runtime.GOOS == "android" {
		switch mods {
		case ui.Ctrl, ui.Ctrl | ui.Shift:
			mods = (mods &^ ui.Ctrl) | ui.Super
		case ui.Super:
			mods = ui.Ctrl
		}
	}
	switch mods {
	case 0:
		return "Enter"
	case ui.Shift:
		return "Shift+Enter"
	case ui.Super:
		return "Cmd+Enter"
	case ui.Super | ui.Shift:
		return "Cmd+Shift+Enter"
	case ui.Ctrl:
		return "Ctrl+Enter"
	case ui.Alt:
		return "Alt+Enter"
	default:
		return ""
	}
}
