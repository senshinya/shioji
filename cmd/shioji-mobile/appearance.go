//go:build ios || android

package main

import (
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	tapSize                      float32 = 44
	pillRadius                           = tapSize / 2
	pageInset                            = 16
	pageTopInset                         = 6
	contentMaxWidth                      = 704
	contentRowHeight                     = 48
	formRowHeight                        = 44
	cardRadius                           = 12
	panelRadius                          = 13
	bodyTextSize                         = 15
	controlTextSize                      = 14
	captionTextSize                      = 12
	conversationTitle                    = 16
	conversationTitleGap                 = 4
	transcriptItemGap                    = 4
	transcriptTurnGap                    = 8
	transcriptMetadataHeight             = 24
	transcriptLeading                    = 1.48
	footerIconSize                       = 14
	footerActionSize             float32 = 34
	footerElementGap                     = 10
	panelInset                           = 10
	panelContentGap                      = 6
	searchResultsGap                     = 12
	draftComposerWidth                   = 660
	conversationComposerWidth            = 720
	conversationComposerInset            = 16
	composerBottomGap                    = 8
	mobilePanelDuration                  = 180 * time.Millisecond
	mobileTabDuration                    = 260 * time.Millisecond
	mobileReplyFade                      = 180 * time.Millisecond
	mobileToolDisclosureDuration         = 160 * time.Millisecond
	composerPanelGap                     = 6
)

var (
	// The spring owns live geometry so a reversal continues from the visible frame.
	mobileTitleMotion  = ui.Animation{Duration: 160 * time.Millisecond}
	mobileLayoutMotion = ui.Animation{Spring: ui.SpringOptions{Duration: 500 * time.Millisecond}}

	// In-place panels animate height, position, and conditional enter/exit opacity.
	// UIKit owns navigation motion.
	mobilePanelStyle = s.Of(
		s.Enter(s.Opacity(0)),
		s.Exit(s.Opacity(0)),
		ui.Animate(&ui.Transition{
			Animation: ui.Animation{Duration: mobilePanelDuration, Ease: ui.EaseOut},
			Height:    true,
			Position:  true,
			Opacity:   true,
		}),
	)
)

func mobileHorizontalStyle(percent float32) s.Attr {
	pose := s.Pose(s.Transform{XPercent: percent})
	return s.Of(
		s.Enter(pose),
		s.Exit(pose),
		ui.Animate(&ui.Transition{
			Animation: ui.Animation{Duration: mobileTabDuration, Ease: ui.EaseOut},
			Pose:      true,
		}),
	)
}

func mobileNonMotion(d time.Duration) ui.Animation {
	return ui.Animation{Duration: d, Ease: ui.EaseOut, NonMotion: true}
}

func mobileLiftFadeStyle(dur time.Duration, y float32) s.Attr {
	if c := ui.TryCurrent(); c != nil && c.Preferences().ReduceMotion {
		return s.Of(
			s.Enter(s.Opacity(0)),
			s.Exit(s.Opacity(0)),
			ui.Animate(&ui.Transition{
				Animation: mobileNonMotion(100 * time.Millisecond),
				Opacity:   true,
			}),
		)
	}
	return s.Of(
		s.Enter(s.Opacity(0), s.Y(y)),
		s.Exit(s.Opacity(0), s.Y(y/2)),
		ui.Animate(&ui.Transition{
			Animation: ui.Animation{Duration: dur, Ease: ui.EaseOut},
			Opacity:   true,
			Pose:      true,
		}),
	)
}

type colors struct {
	canvas, panel, inset, selected, ink, secondary, line, active, warning, danger s.Color
	toolVerb, toolTarget                                                          s.Color
	floating, floatingEdge, floatingShadow, floatingContactShadow                 s.Color
	diffRemoved, diffAddedFill, diffRemovedFill                                   s.Color
}

var lightColors = colors{
	canvas: s.Hex("#ffffff"), panel: s.Hex("#f7f7f9"), inset: s.Hex("#f1f1f3"), selected: s.Hex("#ececef"),
	ink: s.Hex("#18181b"), secondary: s.Hex("#66666e"), line: s.RGBA(24, 24, 27, .09),
	active: s.Hex("#157141"), warning: s.Hex("#8f4c00"), danger: s.Hex("#b32d36"),
	toolVerb: s.Hex("#74747d"), toolTarget: s.Hex("#2e2e32"),
	floating: s.Hex("#ffffff"), floatingEdge: s.RGBA(24, 24, 27, .09).Alpha(.55),
	floatingShadow: s.Hex("#17171b").Alpha(.08), floatingContactShadow: s.Hex("#17171b").Alpha(.045),
	diffRemoved: s.Hex("#b32d36"), diffAddedFill: s.Hex("#e9f6ee"), diffRemovedFill: s.Hex("#fbecee"),
}

var darkColors = colors{
	canvas: s.Hex("#111113"), panel: s.Hex("#18181b"), inset: s.Hex("#222225"), selected: s.Hex("#36363b"),
	ink: s.Hex("#f2f2f4"), secondary: s.Hex("#a3a3ad"), line: s.RGBA(255, 255, 255, .09),
	active: s.Hex("#79d39b"), warning: s.Hex("#ff9f0a"), danger: s.Hex("#ff8086"),
	toolVerb: s.Hex("#8a8a94"), toolTarget: s.Hex("#d4d4d8"),
	floating: s.Hex("#232326"), floatingEdge: s.Hex("#ffffff").Alpha(.13),
	floatingShadow: s.Hex("#000000").Alpha(.27), floatingContactShadow: s.Hex("#000000").Alpha(.33),
	diffRemoved: s.Hex("#ff9498"), diffAddedFill: s.Hex("#182b20"), diffRemovedFill: s.Hex("#322025"),
}

// adaptiveColors holds zero-binding LightDark tokens that resolve automatically
// against the window's active appearance without rebuilding styles or views.
var adaptiveColors = colors{
	canvas:                s.LightDark(lightColors.canvas, darkColors.canvas),
	panel:                 s.LightDark(lightColors.panel, darkColors.panel),
	inset:                 s.LightDark(lightColors.inset, darkColors.inset),
	selected:              s.LightDark(lightColors.selected, darkColors.selected),
	ink:                   s.LightDark(lightColors.ink, darkColors.ink),
	secondary:             s.LightDark(lightColors.secondary, darkColors.secondary),
	line:                  s.LightDark(lightColors.line, darkColors.line),
	active:                s.LightDark(lightColors.active, darkColors.active),
	warning:               s.LightDark(lightColors.warning, darkColors.warning),
	danger:                s.LightDark(lightColors.danger, darkColors.danger),
	toolVerb:              s.LightDark(lightColors.toolVerb, darkColors.toolVerb),
	toolTarget:            s.LightDark(lightColors.toolTarget, darkColors.toolTarget),
	floating:              s.LightDark(lightColors.floating, darkColors.floating),
	floatingEdge:          s.LightDark(lightColors.floatingEdge, darkColors.floatingEdge),
	floatingShadow:        s.LightDark(lightColors.floatingShadow, darkColors.floatingShadow),
	floatingContactShadow: s.LightDark(lightColors.floatingContactShadow, darkColors.floatingContactShadow),
	diffRemoved:           s.LightDark(lightColors.diffRemoved, darkColors.diffRemoved),
	diffAddedFill:         s.LightDark(lightColors.diffAddedFill, darkColors.diffAddedFill),
	diffRemovedFill:       s.LightDark(lightColors.diffRemovedFill, darkColors.diffRemovedFill),
}

// mobilePalette aliases adaptiveColors for ergonomic zero-binding style authoring.
var mobilePalette = adaptiveColors

// palette returns concrete light or dark RGB colors for code that inspects
// channels directly (e.g., editor.Theme, markdown.Options, or custom Painters).
func palette() colors {
	if c := ui.TryCurrent(); c != nil && c.Theme().Dark {
		return darkColors
	}
	return lightColors
}

const bundledTerminalFontFamily = "Maple Mono NF"

var (
	bundledFontsOnce   sync.Once
	bundledFontsLoaded bool
)

func registerBundledFonts() {
	bundledFontsOnce.Do(func() {
		dir, err := mygo.App.Path(mygo.PathResources)
		if err != nil {
			return
		}
		loaded := 0
		for _, name := range []string{"MapleMono-NF-Regular.ttf", "MapleMono-NF-Bold.ttf"} {
			data, err := os.ReadFile(filepath.Join(dir, "fonts", name))
			if err != nil {
				continue
			}
			if ui.RegisterFont(data, bundledTerminalFontFamily) == nil {
				loaded++
			}
		}
		bundledFontsLoaded = loaded > 0
	})
}

func (a *mobileApp) codeFont() string {
	family := a.model.Preferences.CodeFont
	if family == "" || family == "SF Mono" {
		if bundledFontsLoaded {
			return "monospace, " + bundledTerminalFontFamily
		}
		return "monospace"
	}
	if bundledFontsLoaded {
		return family + ", " + bundledTerminalFontFamily + ", monospace"
	}
	return family + ", monospace"
}

func (a *mobileApp) terminalFont() string {
	family := a.model.Preferences.CodeFont
	if bundledFontsLoaded {
		if family == "" || family == "SF Mono" {
			return bundledTerminalFontFamily + ", monospace"
		}
		return family + ", " + bundledTerminalFontFamily + ", monospace"
	}
	return a.codeFont()
}

// UIKit paints outside MyGo's safe area using the same appearance.
func nativeAppearance() map[string]any {
	rgb := func(color s.Color) int { return int(color.R)<<16 | int(color.G)<<8 | int(color.B) }
	return map[string]any{
		"canvas":    [2]int{rgb(lightColors.canvas), rgb(darkColors.canvas)},
		"sidebar":   [2]int{rgb(lightColors.panel), rgb(darkColors.panel)},
		"secondary": [2]int{rgb(lightColors.secondary), rgb(darkColors.secondary)},
		"titleSize": conversationTitle,
		"scopeSize": captionTextSize,
		"titleGap":  conversationTitleGap,
	}
}

var floatingSurfaceBase = s.Of(
	s.Background(mobilePalette.floating),
	s.BorderWidth(1),
	s.BorderColor(mobilePalette.floatingEdge),
	s.Shadow(
		s.BoxShadow{X: 0, Y: 3, Blur: 13, Spread: 0, Color: mobilePalette.floatingShadow},
		s.BoxShadow{X: 0, Y: 1, Blur: 2, Spread: 0, Color: mobilePalette.floatingContactShadow},
	),
)

func floatingSurface(surface ui.Element, radius float32) ui.Element {
	return surface.Style(floatingSurfaceBase, s.Radius(radius))
}

func mobileScaledSize(size float32) func() float32 {
	c := ui.TryCurrent()
	return func() float32 {
		if c == nil {
			return size
		}
		return size * c.Preferences().TextScale
	}
}

func label(text string, size float32, color s.Color) ui.Element {
	return ui.Text(text).Style(s.FontSize(mobileScaledSize(size)), s.TextColor(color))
}

func labelDyn(text func() string, size float32, color s.Color) ui.Element {
	return ui.Text(text).Style(s.FontSize(mobileScaledSize(size)), s.TextColor(color))
}

var oneLineStyle = s.Of(s.MinWidth(0), s.MaxLines(1), s.Ellipsis("…"))

func oneLine(text string, size float32, color s.Color) ui.Element {
	return label(text, size, color).Style(oneLineStyle)
}

func oneLineDyn(text func() string, size float32, color s.Color) ui.Element {
	return labelDyn(text, size, color).Style(oneLineStyle)
}
