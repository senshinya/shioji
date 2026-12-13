//go:build ios || android

package main

import (
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func branchPickerName(branch string) string {
	if branch == "" {
		return "分离 HEAD"
	}
	return branch
}

func (a *mobileApp) openBranchPicker(parent *mygo.Window, branches []string, selected string, choose func(string) bool) {
	var w *mygo.Window
	querySig := ui.NewSignal("")
	problemSig := ui.NewSignal("")
	var listEl *ui.ListElement[string, string]
	resetList := func() {
		if listEl != nil {
			listEl.ScrollTo(0, s.Start)
		}
	}
	w = a.page("选择分支", func() {
		matches := func() []string {
			needle := strings.ToLower(strings.TrimSpace(querySig.Get()))
			if needle == "" {
				return branches
			}
			out := make([]string, 0, len(branches))
			for _, branch := range branches {
				if strings.Contains(strings.ToLower(branchPickerName(branch)), needle) {
					out = append(out, branch)
				}
			}
			return out
		}
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(mobilePalette.canvas)).Children(func() {
			mobilePageContent(0).Style(s.Grow(1), s.Basis(0), s.MinHeight(0)).Children(func() {
				mobileSearchField(ui.Row().Key("branch-search").Style(s.Margin(0, 0, searchResultsGap, 0)), querySig, "搜索分支", "搜索分支", func() {
					ui.Show(func() bool { return querySig.Get() != "" }, func() {
						iconButton("清除搜索", closeSymbol, 13, func() {
							querySig.Set("")
							resetList()
						}).KeepFocus()
					})
				}).OnChange(resetList)
				ui.Show(func() bool { return problemSig.Get() != "" }, func() {
					labelDyn(problemSig.Get, captionTextSize, mobilePalette.warning).Role(ui.RoleStatus)
				})
				ui.Show(func() bool { return len(matches()) == 0 }, func() {
					label("没有匹配的分支", controlTextSize, mobilePalette.secondary).Style(s.Padding(10, 0)).Role(ui.RoleStatus)
				}, func() {
					listEl = ui.List(matches, func(branch string) string { return branch }, func(branch string, r ui.ListRow) {
						name := branchPickerName(branch)
						button := mobileButton(name, func() {
							if !a.pageCurrent(parent) || !a.pageCurrent(w) || !choose(branch) {
								problemSig.Set("分支列表已变化，请返回后重新选择。")
								return
							}
							w.Pop()
						}).KeepFocus().Style(s.Width(s.Fill), s.MinHeight(max(contentRowHeight, mobileTapSize())), s.Align(s.Center), s.Padding(5, 0), s.Gap(8)).
							AccessSelected(branch == selected)
						button.Children(func() {
							label(name, bodyTextSize, mobilePalette.ink).Style(s.Grow(1), s.MinWidth(0), s.MaxLines(2), s.Ellipsis("…")).PassThrough(true)
							if branch == selected {
								alignedSymbol(checkSymbol, name, mobileStatusFont(bodyTextSize), inlineIconSize, mobilePalette.ink)
							}
						})
					}).Style(s.Grow(1), s.Basis(0), s.MinHeight(0))
					listEl.Key("branches")
				})
			})
		})
	})
	a.pushNative(parent, w)
}
