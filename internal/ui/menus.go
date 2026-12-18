package ui

import (
	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
)

// Shared with MenuStyle and the desktop menu density in design/menus.css.
const (
	compactMenuInset     = 3
	compactMenuRadius    = 7
	compactMenuRowHeight = 26
	compactMenuRowInset  = 7
	compactMenuRowRadius = 4
	compactMenuIconSize  = 14
	compactMenuFontSize  = 13
	compactChoiceWidth   = 264
)

var (
	compactMenuSurfaceStyle = s.Of(
		s.Padding(compactMenuInset),
		s.Radius(compactMenuRadius),
		s.Background(colorRaised),
		s.BorderWidth(1),
		s.BorderColor(s.Palette.Border),
		s.Shadow(s.BoxShadow{X: 0, Y: 5, Blur: 18, Spread: 0, Color: s.RGBA(0, 0, 0, .14)}),
	)
	menuChoiceRowStyle = s.Of(
		s.Width(s.Fill),
		s.MinHeight(compactMenuRowHeight),
		s.Padding(0, compactMenuRowInset),
		s.Radius(compactMenuRowRadius),
		s.Background(colorRaised),
		s.Hover(s.Background(colorMenuSelection)),
		s.FocusVisible(s.Background(colorMenuSelection)),
		controlTransition,
	)
)

func compactMenuSurface(panel n.Element, _ *n.Theme) n.Element {
	return panel.Style(compactMenuSurfaceStyle)
}

func menuSelectionSurface(t *n.Theme) s.Color {
	if t != nil && t.Dark {
		return raised(t).Mix(t.Text, .12)
	}
	if t != nil {
		return t.SurfaceHover
	}
	return s.Hex("#eeeeee")
}

type runMenuPhase uint8

const (
	runMenuClosed runMenuPhase = iota
	runMenuMain
	runMenuModels
	runMenuEfforts
	runMenuHarnesses
)

type menuChoice struct {
	icon              *n.SVG
	id, name, detail  string
	checked, disabled bool
	choose            func()
}

func compactMenuChoiceText(_ *n.Theme, name, detail string) {
	n.Text(name).Style(
		s.FontSize(compactMenuFontSize),
		s.FixedLineHeight(18),
		s.Grow(1),
		s.MinWidth(0),
		s.SingleLine(true),
		s.Ellipsis("…"),
	)
	if detail != "" {
		n.Text(detail).Style(
			s.FontSize(11),
			s.TextColor(s.Palette.TextMuted),
			s.MaxWidth(120),
			s.NoShrink(true),
			s.SingleLine(true),
			s.Ellipsis("…"),
			s.TextAlign(s.End),
		).TooltipTruncated()
	}
}

// Shared native popup density and neutral keyboard focus match menus.css.
func (v *View) choiceMenu(t *n.Theme, key string, trigger n.Element, choices []menuChoice) {
	v.choiceMenuDyn(t, key, trigger, func() []menuChoice { return choices })
}

// choiceMenuDyn evaluates choices each time the popup opens so menus always show
// current options without rebuilding their enclosing view.
func (v *View) choiceMenuDyn(t *n.Theme, key string, trigger n.Element, choices func() []menuChoice) {
	v.choiceMenuWithFooter(t, key, trigger, choices, nil)
}

func (v *View) choiceMenuWithFooter(t *n.Theme, key string, trigger n.Element, choices func() []menuChoice, footer func(dismiss func())) {
	c := n.Current()
	open := v.menuOpenSignal(key)
	n.Watch(open.Get, func(on, _ bool) {
		if v.menuOpen == nil {
			v.menuOpen = map[string]bool{}
		}
		v.menuOpen[key] = on
	})
	trigger.OnClick(func() {
		open.Set(!open.Peek())
	})
	popover(trigger, open, func(panel n.Element) {
		size := c.Size()
		items := choices()
		dismiss := func() {
			open.Set(false)
			trigger.Focus()
		}
		surface := compactMenuSurface(panel, t).Key(key).Style(s.Width(compactChoiceWidth))
		if footer == nil {
			surface.Role(n.RoleMenu)
		}
		surface.Children(func() {
			options := n.ScrollView()
			if footer != nil {
				// Keep the independent footer button outside the menu.
				options.Role(n.RoleMenu)
			}
			options.Style(
				s.Width(s.Fill),
				s.MaxHeight(func() s.Length { return s.Px(min(360, max(0, size.Get().Height-32))) }),
			).Label("菜单选项").Children(func() {
				n.Column().Style(s.Width(s.Fill)).FocusGroup(n.Vertical).Children(func() {
					first := true
					font := n.Font{Family: n.Untrack(c.Theme).Font, Size: compactMenuFontSize, Weight: 400}
					for _, choice := range items {
						ch := choice
						row := n.ButtonBase().Key(ch.id).Role(n.RoleMenuItemRadio).Checked(ch.checked).
							Style(menuChoiceRowStyle).
							Label(ch.name).Disabled(ch.disabled)
						if first && !ch.disabled {
							row.AutoFocus()
							first = false
						}
						row.Children(func() {
							n.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Baseline)).Children(func() {
								if ch.icon != nil {
									inlineSymbol(ch.icon, ch.name, font, compactMenuIconSize, s.Palette.TextMuted)
								}
								compactMenuChoiceText(t, ch.name, ch.detail)
								op := float32(0)
								if ch.checked {
									op = 1
								}
								inlineSymbol(check, ch.name, font, 12, s.Palette.Text).Style(s.Opacity(op))
							})
						})
						row.OnClick(func() {
							if ch.choose != nil {
								ch.choose()
							}
							dismiss()
						})
					}
				})
			})
			if footer != nil {
				footer(dismiss)
			}
		})
	})
}
