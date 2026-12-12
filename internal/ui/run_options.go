package ui

import (
	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
)

var planModeIcon = svg("M2.5 3.5l1.5 1.5L6.5 2M9 3.5h8.5M2.5 10l1.5 1.5L6.5 8.5M9 10h8.5M3 18h3M9 18h8.5")
var fastModeIcon = svg("M11.5 2 4.5 11h5l-1 7 7-10h-5z")

// One native switch owns the full menu row, including keyboard activation.
// Its indicator reuses the settings capsule without a nested focus target.
func runOptionToggle(label string, icon *n.SVG, value *n.Signal[bool]) n.Element {
	c := n.Current()
	e := controlFeedback(n.SwitchBase(value).Style(s.Width(s.Fill), s.Height(28), s.Padding(0, 8, 0, 8), s.Radius(4)).Label(label+" 开关"), 4)
	e.Children(func() {
		n.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
			inlineIconText(icon, label, n.Font{Family: n.Untrack(c.Theme).Font, Size: 13, Weight: 400}, 14, 8, s.Palette.Text).Style(s.Grow(1))
			configurationSwitchIndicator(n.Column().Style(s.Width(34), s.Height(20)).IgnoreInput(true), value.Get)
		})
	})
	return e
}
