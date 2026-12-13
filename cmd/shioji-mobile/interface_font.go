//go:build ios || android

package main

import (
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func interfaceFontName(family string) string {
	if family == "system-ui" {
		return "系统字体"
	}
	return family
}

func (a *mobileApp) openInterfaceFont(parent *mygo.Window, commit func()) {
	families := []string{"system-ui"}
	for _, font := range ui.FontFamilies() {
		if !font.Registered && font.Name != "system-ui" {
			families = append(families, font.Name)
		}
	}
	var w *mygo.Window
	querySig := ui.NewSignal("")
	var listEl *ui.ListElement[string, string]
	reset := func() {
		if listEl != nil {
			listEl.ScrollTo(0, s.Start)
		}
	}
	matches := func() []string {
		needle := strings.ToLower(strings.TrimSpace(querySig.Get()))
		if needle == "" {
			return families
		}
		var out []string
		for _, family := range families {
			if strings.Contains(strings.ToLower(interfaceFontName(family)), needle) {
				out = append(out, family)
			}
		}
		return out
	}
	selectedSig := ui.NewMemo(func() string {
		a.signals().settingsRev.Get()
		return a.preferences.Normalized().InterfaceFont
	})
	w = a.page("界面字体", func() {
		p := mobilePalette
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.canvas)).Children(func() {
			mobilePageContent(0).Style(s.Grow(1), s.Basis(0), s.MinHeight(0)).Children(func() {
				mobileSearchField(ui.Row().Key("font-search").Style(s.Margin(0, 0, searchResultsGap)), querySig, "搜索字体", "搜索字体", func() {
					ui.Show(func() bool { return querySig.Get() != "" }, func() {
						iconButton("清除搜索", closeSymbol, 13, func() {
							querySig.Set("")
							reset()
						}).KeepFocus()
					})
				}).OnChange(reset)
				ui.Show(func() bool { return len(matches()) == 0 }, func() {
					label("没有匹配的字体", controlTextSize, p.secondary).Style(s.Padding(10, 0)).Role(ui.RoleStatus)
				}, func() {
					listEl = ui.List(matches, func(family string) string { return family }, func(family string, _ ui.ListRow) {
						name := interfaceFontName(family)
						isSelected := func() bool { return selectedSig.Get() == family }
						button := mobileButton(name, func() {
							if !a.pageCurrent(parent) || !a.pageCurrent(w) {
								return
							}
							if family != selectedSig.Peek() {
								a.preferences.InterfaceFont = family
								commit()
							}
							w.Pop()
						}).Key(family).Style(s.Width(s.Fill), s.MinHeight(max(contentRowHeight, mobileTapSize())), s.Align(s.Center), s.Padding(5, 0), s.Gap(8)).
							AccessSelected(isSelected)
						button.Children(func() {
							font := mobileStatusFont(bodyTextSize)
							font.Family = family + ", system-ui"
							oneLine(name, bodyTextSize, p.ink).Style(s.Font(font.Family), s.Grow(1)).PassThrough(true)
							ui.Show(isSelected, func() {
								alignedSymbol(checkSymbol, name, font, inlineIconSize, p.ink)
							})
						})
					})
					listEl.Key("installed-fonts").Style(s.Grow(1), s.Basis(0), s.MinHeight(0))
				})
			})
		})
	})
	a.pushNative(parent, w)
}
