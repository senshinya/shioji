package ui

import (
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
)

// Zero-binding adaptive semantic color tokens (follow theme light/dark automatically).
var (
	colorSubtle           = s.LightDark(s.Hex("#707070"), s.Hex("#969696"))
	colorToolVerb         = colorSubtle
	colorToolTarget       = s.LightDark(s.Hex("#2e2e2e"), s.Hex("#d4d4d4"))
	colorCodeSurface      = s.LightDark(s.Hex("#f5f5f5"), s.Hex("#1b1b1b"))
	colorEditorSelection  = s.LightDark(s.Hex("#e7e7e7"), s.Hex("#505050"))
	colorUserBubble       = s.LightDark(s.Hex("#f4f4f4"), s.Hex("#1b1b1b"))
	colorRaised           = s.LightDark(s.Hex("#ffffff"), s.Hex("#2d2d2d"))
	colorMenuSelection    = s.LightDark(s.Hex("#eeeeee"), s.Hex("#2d2d2d").Mix(s.Hex("#e9e9e9"), .12))
	colorGitAdded         = s.LightDark(s.Hex("#45634f"), s.Hex("#99ada0"))
	colorGitDeleted       = s.LightDark(s.Hex("#90564f"), s.Hex("#c39b94"))
	colorGitAddedFill     = s.LightDark(s.Hex("#f0f5f1"), s.Hex("#252e28"))
	colorGitDeletedFill   = s.LightDark(s.Hex("#faf1ef"), s.Hex("#332928"))
	colorControlHover     = s.LightDark(s.RGBA(0, 0, 0, .055), s.RGBA(255, 255, 255, .055))
	colorControlPress     = s.LightDark(s.RGBA(0, 0, 0, .11), s.RGBA(255, 255, 255, .11))
	colorPrimaryHover     = s.LightDark(s.Hex("#262626").Mix(s.Hex("#ffffff"), .055), s.Hex("#e5e5e5").Mix(s.Hex("#181818"), .055))
	colorPrimaryPress     = s.LightDark(s.Hex("#262626").Mix(s.Hex("#ffffff"), .11), s.Hex("#e5e5e5").Mix(s.Hex("#181818"), .11))
	colorFieldHoverBorder = s.LightDark(s.Hex("#e3e3e3").Mix(s.Hex("#666666"), .3), s.Hex("#343434").Mix(s.Hex("#ababab"), .3))
	colorFieldFocusBorder = s.LightDark(s.Hex("#e3e3e3").Mix(s.Hex("#666666"), .55), s.Hex("#343434").Mix(s.Hex("#ababab"), .55))
	colorCheckboxBorder   = s.LightDark(s.Hex("#e3e3e3").Mix(s.Hex("#1c1c1c"), .25), s.Hex("#343434").Mix(s.Hex("#e9e9e9"), .25))

	colorSwitchTrackOff      = s.LightDark(s.Hex("#d1d1d1"), s.Hex("#393939"))
	colorSwitchTrackOffHover = s.LightDark(s.Hex("#d1d1d1").Mix(s.Hex("#1c1c1c"), .08), s.Hex("#393939").Mix(s.Hex("#e9e9e9"), .08))
	colorSwitchTrackOffPress = s.LightDark(s.Hex("#d1d1d1").Mix(s.Hex("#1c1c1c"), .14), s.Hex("#393939").Mix(s.Hex("#e9e9e9"), .14))
	colorSwitchTrackOn       = s.LightDark(s.Hex("#333333"), s.Hex("#d0d0d0"))
	colorSwitchTrackOnHover  = s.LightDark(s.Hex("#333333").Mix(s.Hex("#1c1c1c"), .08), s.Hex("#d0d0d0").Mix(s.Hex("#e9e9e9"), .08))
	colorSwitchTrackOnPress  = s.LightDark(s.Hex("#333333").Mix(s.Hex("#1c1c1c"), .14), s.Hex("#d0d0d0").Mix(s.Hex("#e9e9e9"), .14))
	colorSwitchThumbOff      = s.LightDark(s.Hex("#ffffff"), s.Hex("#b0b0b0"))
	colorSwitchThumbOn       = s.LightDark(s.Hex("#ffffff"), s.Hex("#202020"))

	colorUndoTrack = s.LightDark(s.RGBA(0, 0, 0, .06), s.RGBA(255, 255, 255, .08))
	colorUndoFill  = s.LightDark(s.RGBA(0, 0, 0, .34), s.RGBA(255, 255, 255, .42))
)

var (
	windowMenuStyle = n.MenuStyle{
		Panel: s.Of(
			s.Background(colorRaised),
			s.BorderWidth(1),
			s.BorderColor(s.Palette.Border),
			s.Padding(compactMenuInset),
			s.Radius(compactMenuRadius),
			s.Shadow(s.BoxShadow{X: 0, Y: 5, Blur: 18, Spread: 0, Color: s.RGBA(0, 0, 0, .14)}),
		),
		Item: s.Of(
			s.MinHeight(compactMenuRowHeight),
			s.Padding(0, compactMenuRowInset),
			s.Radius(compactMenuRowRadius),
			s.FontSize(compactMenuFontSize),
		),
		Highlight: s.Of(
			s.Background(colorMenuSelection),
			s.TextColor(s.Palette.Text),
		),
		SubmenuDelay: 200 * time.Millisecond,
	}
	windowTooltipStyle = s.Of(
		s.Background(colorRaised),
		s.TextColor(s.Palette.Text),
		s.BorderWidth(1),
		s.BorderColor(s.Palette.Border),
		s.Radius(6),
		s.Padding(6, 10),
		s.FontSize(12),
		s.FixedLineHeight(18),
		s.MaxWidth(320),
	)
)

// Concrete resolved semantic colors for callers needing fixed colors (e.g. editor.Theme, Painter).
func subtle(t *n.Theme) s.Color {
	if t != nil && t.Dark {
		return s.Hex("#969696")
	}
	return s.Hex("#707070")
}

// Two-tone neutral gray hierarchy for single-line tool call headings:
// verb and secondary metadata stay muted while the primary target steps up.
func toolVerbColor(t *n.Theme) s.Color {
	return subtle(t)
}

func toolTargetColor(t *n.Theme) s.Color {
	if t != nil && t.Dark {
		return s.Hex("#d4d4d4")
	}
	return s.Hex("#2e2e2e")
}

func codeSurface(t *n.Theme) s.Color {
	if t != nil && t.Dark {
		return s.Hex("#1b1b1b")
	}
	return s.Hex("#f5f5f5")
}

// Text selections need more separation from raised editing surfaces than
// the subdued background used for selected navigation rows.
func editorSelection(t *n.Theme) s.Color {
	if t != nil && t.Dark {
		return s.Hex("#505050")
	}
	return s.Hex("#e7e7e7")
}

func userBubble(t *n.Theme) s.Color {
	if t != nil && t.Dark {
		return s.Hex("#1b1b1b")
	}
	return s.Hex("#f4f4f4")
}

func gitColors(t *n.Theme) (added, deleted, addedFill, deletedFill s.Color) {
	if t != nil && t.Dark {
		return s.Hex("#99ada0"), s.Hex("#c39b94"), s.Hex("#252e28"), s.Hex("#332928")
	}
	return s.Hex("#45634f"), s.Hex("#90564f"), s.Hex("#f0f5f1"), s.Hex("#faf1ef")
}

func buildShiojiTheme(base n.Theme, prefs app.ClientPreferences, dark bool) n.Theme {
	t := base
	t.Dark = dark
	t.FontSize = 13
	t.Font = prefs.InterfaceFont
	t.FontAntialiased = true
	t.Spacing = 3
	t.Radius = 6
	if t.Dark {
		t.Background = s.Hex("#101010")
		t.Surface = s.Hex("#202020")
		t.SurfaceHover = s.Hex("#252525")
		t.SurfacePressed = s.Hex("#363636")
		t.Border = s.Hex("#343434")
		t.Text = s.Hex("#e9e9e9")
		t.TextMuted = s.Hex("#ababab")
		t.Accent = s.Hex("#e5e5e5")
		t.AccentText = s.Hex("#181818")
		t.Selection = s.Hex("#303030")
		t.Focus = s.Hex("#8c8c90")
		t.Success = s.Hex("#32d769")
		t.Warning = s.Hex("#ff9f0a")
		t.Danger = s.Hex("#ff6257")
	} else {
		t.Background = s.Hex("#ffffff")
		t.Surface = s.Hex("#f4f4f4")
		t.SurfaceHover = s.Hex("#eeeeee")
		t.SurfacePressed = s.Hex("#e7e7e7")
		t.Border = s.Hex("#e3e3e3")
		t.Text = s.Hex("#1c1c1c")
		t.TextMuted = s.Hex("#666666")
		t.Accent = s.Hex("#262626")
		t.AccentText = s.Hex("#ffffff")
		t.Selection = s.Hex("#dfdfdf")
		t.Focus = s.Hex("#858589")
		t.Success = s.Hex("#138a43")
		t.Warning = s.Hex("#8f4c00")
		t.Danger = s.Hex("#d92d20")
	}
	t.AccentHover = t.Accent
	t.AccentPressed = t.Accent
	return t
}

func applyAppearance(prefs app.ClientPreferences) *n.Theme {
	c := n.Current()
	base := *c.Theme()
	if prefs.Appearance == "system" || prefs.Appearance == "" {
		light := buildShiojiTheme(base, prefs, false)
		dark := buildShiojiTheme(base, prefs, true)
		c.SetThemes(&light, &dark)
	} else {
		t := buildShiojiTheme(base, prefs, prefs.Appearance == "dark")
		c.SetTheme(&t)
	}
	c.SetMenuPresentation(n.PopoverMenus)
	c.SetMenuStyle(windowMenuStyle)
	c.SetTooltipStyle(windowTooltipStyle)
	if prefs.ReduceMotion {
		c.SetMotion(n.MotionReduced)
	} else {
		c.SetMotion(n.MotionSystem)
	}
	res := *c.Theme()
	return &res
}

func (v *View) applyAppearance(prefs app.ClientPreferences) *n.Theme {
	t := applyAppearance(prefs)
	if v != nil && v.reduceMotion {
		n.Current().SetMotion(n.MotionReduced)
	}
	return t
}
