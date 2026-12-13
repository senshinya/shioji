//go:build ios || android

package main

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/domain"
	"shioji/internal/protocol"
)

type reviewRefPicker struct {
	base     bool
	query    string
	querySig *ui.Signal[string]
	rev      *ui.Signal[uint64]
	rows     []reviewRefRow
}

func (p *reviewRefPicker) signal() *ui.Signal[uint64] {
	if p.rev == nil {
		p.rev = ui.NewSignal(uint64(0))
	}
	return p.rev
}

func (p *reviewRefPicker) bump() {
	if p != nil && p.rev != nil {
		p.rev.Set(p.rev.Peek() + 1)
	}
}

func (p *reviewRefPicker) querySignal() *ui.Signal[string] {
	if p.querySig == nil {
		p.querySig = ui.NewSignal(p.query)
	}
	return p.querySig
}

type reviewRefRow struct {
	heading string
	ref     domain.DiffEndpoint
}

func (p *reviewRefPicker) filter(refs []domain.DiffEndpoint) {
	needle := strings.ToLower(strings.TrimSpace(p.query))
	var groups [3][]domain.DiffEndpoint
	for _, ref := range refs {
		if !strings.Contains(strings.ToLower(comparisonEndpointName(ref)+" "+ref.Branch), needle) {
			continue
		}
		switch ref.Kind {
		case "head", "worktree", "empty":
			groups[0] = append(groups[0], ref)
		case "branch":
			groups[1] = append(groups[1], ref)
		case "remote":
			groups[2] = append(groups[2], ref)
		}
	}
	p.rows = p.rows[:0]
	for i, title := range []string{"当前仓库", "本地分支", "远程分支"} {
		if len(groups[i]) == 0 {
			continue
		}
		p.rows = append(p.rows, reviewRefRow{heading: title})
		for _, ref := range groups[i] {
			p.rows = append(p.rows, reviewRefRow{ref: ref})
		}
	}
}

func defaultReviewRefs() []domain.DiffEndpoint {
	return []domain.DiffEndpoint{{Kind: "head"}, {Kind: "worktree"}, {Kind: "empty"}}
}

func (a *mobileApp) toggleReviewRefPicker(r *reviewState, base bool) {
	if r.refPicker != nil && r.refPicker.base == base {
		r.refPicker = nil
	} else {
		if len(r.refs) == 0 {
			r.refs = defaultReviewRefs()
		}
		r.refPicker = &reviewRefPicker{base: base}
		r.refPicker.filter(r.refs)
		a.loadReviewRefs(r)
	}
	a.refresh()
}

func (a *mobileApp) loadReviewRefs(r *reviewState) {
	accept := func(catalog domain.DiffRefCatalog) error {
		refs := defaultReviewRefs()
		for _, ref := range catalog.Refs {
			switch ref.Kind {
			case "head":
				refs[0] = ref
			case "worktree":
				refs[1] = ref
			case "branch", "remote":
				refs = append(refs, ref)
			}
		}
		r.refs = refs
		if p := r.refPicker; p != nil {
			p.filter(refs)
			p.bump()
		}
		return nil
	}
	if a.preview {
		_ = accept(domain.DiffRefCatalog{Refs: []domain.DiffEndpoint{
			{Kind: "branch", Name: "main"}, {Kind: "branch", Name: "feat/reconnect"},
			{Kind: "remote", Name: "origin/main"},
		}})
		return
	}
	a.pageJob(r.parent, &r.rangeJob, "git.refs",
		protocol.GitQuery{WorkspaceID: r.session.WorkspaceID, SessionID: r.session.ID}, decodePage(accept))
}

func (a *mobileApp) reviewRefOptions(r *reviewState, picker *reviewRefPicker) {
	// Separate keys keep the native input from reusing the other endpoint's search.
	querySig := picker.querySignal()
	ui.Watch(querySig.Get, func(next, _ string) { picker.query = next })
	var listEl *ui.ListElement[reviewRefRow, [2]string]
	syncSearch := func() {
		picker.query = querySig.Peek()
		picker.filter(r.refs)
		picker.bump()
		if listEl != nil {
			listEl.ScrollTo(0, s.Start)
		}
	}
	closePicker := func() {
		r.refPicker = nil
		r.bump()
		a.refresh()
	}
	choose := func(ref domain.DiffEndpoint) {
		if r.refPicker != picker {
			return
		}
		next := r.requestedRange()
		if picker.base {
			next.Base = ref
		} else {
			next.Target = ref
		}
		r.refPicker = nil
		a.compareReview(r, unpinReviewRange(next))
		r.bump()
		a.refresh()
	}
	comparison := unpinReviewRange(r.confirmedRange())
	selected := comparison.Target
	if picker.base {
		selected = comparison.Base
	}
	mobilePageContent(0).Key(picker.base).Style(s.Grow(1), s.Basis(0), s.MinHeight(0)).Children(func() {
		ui.Row().Key("comparison-ref-search").Style(s.Gap(4), s.Align(s.Center), s.Margin(0, 0, searchResultsGap, 0)).Children(func() {
			field := mobileSearchField(ui.Row().Style(s.Grow(1), s.MinWidth(0)), querySig, "搜索比较分支", "搜索分支", func() {
				ui.Show(func() bool { return querySig.Get() != "" }, func() {
					iconButton("清除搜索", closeSymbol, 13, func() {
						picker.query = ""
						querySig.Set("")
						syncSearch()
					}).KeepFocus()
				})
			}).Autocorrect(false).Capitalize(ui.CapitalizeNone).OnChange(syncSearch)
			field.OnTextKey(func(key ui.TextKey) bool {
				switch key.Key {
				case ui.KeyEscape:
					closePicker()
					return true
				case ui.KeyEnter:
					if len(picker.rows) > 1 && key.Text() == picker.query {
						choose(picker.rows[1].ref)
					}
					return true
				}
				return false
			})
			action("取消", closePicker).Label("关闭分支选择").Style(s.NoShrink(true))
		})
		ui.Dynamic(func() {
			_ = picker.signal().Get()
			_ = r.rangeJob.signal().Get()
			if r.rangeJob.err != "" {
				ui.Row().Key("refs-error").Style(s.Align(s.Center), s.Gap(8)).Children(func() {
					label(r.rangeJob.err, captionTextSize, mobilePalette.warning).Style(s.Grow(1), s.MinWidth(0)).Role(ui.RoleStatus)
					action("重试", func() { a.loadReviewRefs(r) }).Style(s.NoShrink(true))
				})
			} else if r.rangeJob.busy {
				label("正在读取分支…", captionTextSize, mobilePalette.secondary).Role(ui.RoleStatus)
			}
			if len(picker.rows) == 0 && !r.rangeJob.busy && r.rangeJob.err == "" {
				label("没有匹配的分支", controlTextSize, mobilePalette.secondary).Style(s.Padding(10, 0)).Role(ui.RoleStatus)
			}
		})
		listEl = ui.List(func() []reviewRefRow {
			_ = picker.signal().Get()
			_ = r.rangeJob.signal().Get()
			return picker.rows
		}, func(row reviewRefRow) [2]string {
			if row.heading != "" {
				return [2]string{"section", row.heading}
			}
			return [2]string{row.ref.Kind, row.ref.Name}
		}, func(option reviewRefRow, _ ui.ListRow) {
			if option.heading != "" {
				mobileSection(option.heading)
				return
			}
			ref := option.ref
			name := comparisonEndpointName(ref)
			checked := ref.Kind == selected.Kind && name == comparisonEndpointName(selected)
			mobileButton(name, func() { choose(ref) }).Style(s.Width(s.Fill), s.MinHeight(max(contentRowHeight, mobileTapSize())), s.Padding(5, 0), s.Gap(8), s.Align(s.Center)).AccessSelected(checked).Children(func() {
				icon := branchSymbol
				if ref.Kind == "worktree" {
					icon = folderSymbol
				}
				alignedSymbol(icon, name, mobileStatusFont(bodyTextSize), inlineIconSize, mobilePalette.secondary)
				label(name, bodyTextSize, mobilePalette.ink).Style(s.Grow(1), s.MinWidth(0), s.MaxLines(2), s.Ellipsis("…")).PassThrough(true)
				if ref.Commit != "" {
					hash := ref.Commit[:min(7, len(ref.Commit))]
					oneLine(hash, captionTextSize, mobilePalette.secondary).Style(s.Font("monospace"), s.NoShrink(true)).PassThrough(true)
				}
				if checked {
					alignedSymbol(checkSymbol, name, mobileStatusFont(bodyTextSize), inlineIconSize, mobilePalette.ink)
				} else {
					ui.Spacer().Style(s.Width(inlineIconSize), s.NoShrink(true))
				}
			})
		}).Style(s.Grow(1), s.Basis(0), s.MinHeight(0))
		listEl.Key("comparison-refs")
	})
}
