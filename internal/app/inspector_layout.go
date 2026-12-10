package app

import "slices"

var InspectorViews = []string{"changes", "tasks", "agents", "background"}

// AllInspectorViews includes extended optional views such as the read-only workspace file browser
// and the embedded workspace terminal.
var AllInspectorViews = []string{"changes", "files", "tasks", "agents", "background", "terminal", "artideck"}

func IsValidInspectorView(kind string) bool {
	return slices.Contains(AllInspectorViews, kind)
}

func CloneInspectorGroups(in []InspectorGroup) []InspectorGroup {
	out := make([]InspectorGroup, len(in))
	for i, g := range in {
		out[i] = InspectorGroup{Views: slices.Clone(g.Views), Selected: g.Selected}
	}
	return out
}
func SanitizeInspectorGroups(in []InspectorGroup) []InspectorGroup {
	if len(in) == 0 {
		return nil
	}
	out := []InspectorGroup{}
	seen := map[string]bool{}
	for _, g := range in {
		if len(out) == 2 {
			break
		}
		next := InspectorGroup{Selected: g.Selected}
		for _, kind := range g.Views {
			if !IsValidInspectorView(kind) || seen[kind] {
				continue
			}
			seen[kind] = true
			next.Views = append(next.Views, kind)
		}
		if len(next.Views) > 0 {
			if !slices.Contains(next.Views, next.Selected) {
				next.Selected = next.Views[0]
			}
			out = append(out, next)
		}
	}
	if len(out) == 0 {
		return nil
	}
	for _, kind := range InspectorViews {
		if seen[kind] {
			continue
		}
		index := 0
		if len(out) == 2 && (kind == "tasks" || kind == "background") {
			index = 1
		}
		out[index].Views = append(out[index].Views, kind)
	}
	return out
}
func MoveInspectorView(in []InspectorGroup, kind string, target int) []InspectorGroup {
	return MoveInspectorViewBefore(in, kind, target, "", true)
}

func MoveInspectorViewBefore(in []InspectorGroup, kind string, target int, before string, selectMoved bool) []InspectorGroup {
	out := CloneInspectorGroups(in)
	if target < 0 || target >= len(out) || !IsValidInspectorView(kind) {
		return out
	}
	for i := range out {
		out[i].Views = slices.DeleteFunc(out[i].Views, func(k string) bool { return k == kind })
		if i != target && out[i].Selected == kind && len(out[i].Views) > 0 {
			out[i].Selected = out[i].Views[0]
		}
	}
	if at := slices.Index(out[target].Views, before); before != "" && at >= 0 {
		out[target].Views = slices.Insert(out[target].Views, at, kind)
	} else {
		out[target].Views = append(out[target].Views, kind)
	}
	if selectMoved || !slices.Contains(out[target].Views, out[target].Selected) {
		out[target].Selected = kind
	}
	return slices.DeleteFunc(out, func(g InspectorGroup) bool { return len(g.Views) == 0 })
}
func SplitInspectorView(in []InspectorGroup, kind string) []InspectorGroup {
	upper := InspectorGroup{}
	for _, g := range in {
		for _, view := range g.Views {
			if view != kind {
				upper.Views = append(upper.Views, view)
			}
		}
	}
	if len(upper.Views) == 0 {
		return CloneInspectorGroups(in)
	}
	upper.Selected = upper.Views[0]
	return []InspectorGroup{upper, {Views: []string{kind}, Selected: kind}}
}

// FlattenInspectorOrder collapses persisted single- or multi-group inspector layouts
// into one ordered tab strip while retaining every valid view's relative order.
func FlattenInspectorOrder(layout InspectorLayout, defaults []string) (views []string, selected string) {
	seen := map[string]bool{}
	for _, g := range layout.Groups {
		for _, kind := range g.Views {
			if !IsValidInspectorView(kind) || seen[kind] {
				continue
			}
			seen[kind] = true
			views = append(views, kind)
		}
		if selected == "" && IsValidInspectorView(g.Selected) {
			selected = g.Selected
		}
	}
	for _, kind := range defaults {
		if !IsValidInspectorView(kind) || seen[kind] {
			continue
		}
		seen[kind] = true
		views = append(views, kind)
	}
	if selected == "" && IsValidInspectorView(layout.Selected) && slices.Contains(views, layout.Selected) {
		selected = layout.Selected
	}
	if !slices.Contains(views, selected) && len(views) > 0 {
		selected = views[0]
	}
	return views, selected
}

// ReorderUnifiedInspectorView moves kind before beforeKind inside a single unified
// inspector group (empty beforeKind appends at the end) without splitting.
func ReorderUnifiedInspectorView(views []string, selected, kind, before string, selectMoved bool) InspectorLayout {
	if !IsValidInspectorView(kind) {
		return InspectorLayout{Groups: []InspectorGroup{{Views: slices.Clone(views), Selected: selected}}, Joined: true, Selected: selected}
	}
	next := make([]string, 0, len(views)+1)
	for _, v := range views {
		if v != kind && IsValidInspectorView(v) {
			next = append(next, v)
		}
	}
	if before != "" {
		if at := slices.Index(next, before); at >= 0 {
			next = slices.Insert(next, at, kind)
		} else {
			next = append(next, kind)
		}
	} else {
		next = append(next, kind)
	}
	if selectMoved || !slices.Contains(next, selected) {
		selected = kind
	}
	return InspectorLayout{
		Groups:   []InspectorGroup{{Views: next, Selected: selected}},
		Joined:   true,
		Selected: selected,
	}
}
