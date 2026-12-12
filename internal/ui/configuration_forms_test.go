package ui

import (
	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"testing"
)

func TestSharedConfigurationFieldPreservesNativeSelectionAndUndo(t *testing.T) {
	value := n.NewSignal("check")
	ui := n.NewTester(func() {
		n.Column().Style(s.Width(320)).Children(func() { configurationTextField(value).Label("配置输入") })
	}, 400, 160)
	ui.Click("配置输入")
	ui.Key(n.Cmd, n.KeyA)
	ui.Type("design")
	if value.Get() != "design" {
		t.Fatal("native selection was not replaced", value.Get())
	}
	ui.Key(n.Cmd, n.KeyZ)
	if value.Get() != "check" {
		t.Fatal("native undo history was lost", value.Get())
	}
}
