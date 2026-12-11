package ui

import (
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
)

var (
	switchHitStyle = s.Of(
		s.Width(40),
		s.Height(28),
		s.Justify(s.End),
		s.Align(s.Center),
	)
	switchTrackOffStyle = s.Of(
		s.Width(34),
		s.Height(20),
		s.Radius(10),
		s.Padding(3),
		s.Align(s.Center),
		s.Background(colorSwitchTrackOff),
		s.GroupHover(s.Background(colorSwitchTrackOffHover)),
		s.GroupFocusWithin(s.Background(colorSwitchTrackOffHover)),
		s.GroupPressed(s.Background(colorSwitchTrackOffPress)),
		n.Animate(&n.Transition{
			Animation: n.Animation{Duration: 140 * time.Millisecond, Ease: n.EaseOut},
			Colors:    true,
		}),
	)
	switchTrackOnStyle = s.Of(
		s.Background(colorSwitchTrackOn),
		s.GroupHover(s.Background(colorSwitchTrackOnHover)),
		s.GroupFocusWithin(s.Background(colorSwitchTrackOnHover)),
		s.GroupPressed(s.Background(colorSwitchTrackOnPress)),
	)
	switchThumbOffStyle = s.Of(
		s.Width(14),
		s.Height(14),
		s.Radius(7),
		s.X(0),
		s.Background(colorSwitchThumbOff),
		n.Animate(&n.Transition{
			Animation: n.Animation{Duration: 160 * time.Millisecond, Ease: n.EaseOut},
			Pose:      true,
			Colors:    true,
		}),
	)
	switchThumbOnStyle = s.Of(
		s.X(14),
		s.Background(colorSwitchThumbOn),
	)
)

// Settings switches use a flat neutral capsule, with a generous hit area.
func configurationSwitch(value *n.Signal[bool]) n.Element {
	return configurationSwitchIndicator(n.SwitchBase(value).Style(switchHitStyle), value.Get)
}

func confirmedConfigurationSwitch(value *n.Signal[bool], confirmed func() bool) n.Element {
	return configurationSwitchIndicator(n.SwitchBase(value).Style(switchHitStyle), confirmed)
}

func configurationSwitchIndicator(e n.Element, on func() bool) n.Element {
	return e.Group().Children(func() {
		n.Row().Style(switchTrackOffStyle, s.When(on, switchTrackOnStyle)).Children(func() {
			n.Box().Style(switchThumbOffStyle, s.When(on, switchThumbOnStyle))
		})
	})
}
