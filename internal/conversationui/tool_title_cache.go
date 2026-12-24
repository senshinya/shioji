package conversationui

import (
	"runtime"
	"slices"
	"sync"

	"shioji/internal/domain"
)

type toolTitleFileSig struct {
	path, destination, kind string
}

type toolTitlePartSig struct {
	kind, label, text string
}

type toolTitleItemSig struct {
	id, kind, name, presentation, text string
	files                              []toolTitleFileSig
	parts                              []toolTitlePartSig
	actions                            []domain.CommandAction
}

func toolTitleUsesParts(presentation string) bool {
	switch presentation {
	case "web", "image", "agents", "mcp":
		return true
	default:
		return false
	}
}

func makeToolTitleItemSig(item domain.Item) toolTitleItemSig {
	sig := toolTitleItemSig{
		id:           item.ID,
		kind:         item.Kind,
		name:         item.Name,
		presentation: item.Presentation,
		text:         item.Text,
	}
	if len(item.Files) > 0 {
		sig.files = make([]toolTitleFileSig, len(item.Files))
		for i, f := range item.Files {
			sig.files[i] = toolTitleFileSig{path: f.Path, destination: f.Destination, kind: f.Kind}
		}
	}
	if toolTitleUsesParts(item.Presentation) && len(item.Parts) > 0 {
		sig.parts = make([]toolTitlePartSig, len(item.Parts))
		for i, p := range item.Parts {
			sig.parts[i] = toolTitlePartSig{kind: p.Kind, label: p.Label, text: p.Text}
		}
	}
	if item.Presentation == "command" && len(item.CommandActions) > 0 {
		sig.actions = slices.Clone(item.CommandActions)
	}
	return sig
}

func toolTitleItemMatches(item domain.Item, sig *toolTitleItemSig) bool {
	if item.ID != sig.id || item.Kind != sig.kind || item.Name != sig.name ||
		item.Presentation != sig.presentation || item.Text != sig.text {
		return false
	}
	if len(item.Files) != len(sig.files) {
		return false
	}
	for i, f := range item.Files {
		s := sig.files[i]
		if f.Path != s.path || f.Destination != s.destination || f.Kind != s.kind {
			return false
		}
	}
	if toolTitleUsesParts(item.Presentation) {
		if len(item.Parts) != len(sig.parts) {
			return false
		}
		for i, p := range item.Parts {
			s := sig.parts[i]
			if p.Kind != s.kind || p.Label != s.label || p.Text != s.text {
				return false
			}
		}
	} else if len(sig.parts) != 0 {
		return false
	}
	if item.Presentation == "command" {
		if len(item.CommandActions) != len(sig.actions) {
			return false
		}
		for i, a := range item.CommandActions {
			if a != sig.actions[i] {
				return false
			}
		}
	} else if len(sig.actions) != 0 {
		return false
	}
	return true
}

type cachedToolGroupTitles struct {
	sigs   []toolTitleItemSig
	parsed []ToolTitleInfo
	titles map[string]*ToolTitleInfo
}

// ToolTitleCache keeps the raw and disambiguated titles together. Replacing
// a group also releases parses for calls removed from that group.
type ToolTitleCache struct {
	SessionID string
	groups    map[string]*cachedToolGroupTitles
}

func NewToolTitleCache(sessionID string) *ToolTitleCache {
	return &ToolTitleCache{SessionID: sessionID, groups: make(map[string]*cachedToolGroupTitles)}
}

func (c *ToolTitleCache) DisambiguateGroup(groupKey string, items []domain.Item) map[string]*ToolTitleInfo {
	prev := c.groups[groupKey]
	prefix := 0
	if prev != nil {
		for prefix < len(items) && prefix < len(prev.sigs) && toolTitleItemMatches(items[prefix], &prev.sigs[prefix]) {
			prefix++
		}
		if prefix == len(items) && prefix == len(prev.sigs) {
			return prev.titles
		}
	}
	g := &cachedToolGroupTitles{
		sigs:   make([]toolTitleItemSig, len(items)),
		parsed: make([]ToolTitleInfo, len(items)),
		titles: make(map[string]*ToolTitleInfo, len(items)),
	}
	if prev != nil {
		copy(g.sigs, prev.sigs[:prefix])
		copy(g.parsed, prev.parsed[:prefix])
	}
	// Parsing reads immutable item data. Keep small groups and tail appends
	// serial, and divide large cold reads into disjoint slices. Only the
	// calling goroutine touches the title maps or publishes a result.
	parse := func(lo, hi int) {
		for i := lo; i < hi; i++ {
			if prev != nil && i < len(prev.sigs) && toolTitleItemMatches(items[i], &prev.sigs[i]) {
				g.sigs[i], g.parsed[i] = prev.sigs[i], prev.parsed[i]
				continue
			}
			g.sigs[i] = makeToolTitleItemSig(items[i])
			g.parsed[i] = ParseToolTitle(items[i])
		}
	}
	count := len(items) - prefix
	workers := min(4, runtime.GOMAXPROCS(0), count/256)
	if workers <= 1 {
		parse(prefix, len(items))
	} else {
		var wg sync.WaitGroup
		for w := 1; w < workers; w++ {
			wg.Go(func() { parse(prefix+count*w/workers, prefix+count*(w+1)/workers) })
		}
		parse(prefix, prefix+count/workers)
		wg.Wait()
	}
	overrides := distinctToolPaths(g.parsed)
	for i := range items {
		info := &g.parsed[i]
		if target, ok := overrides[i]; ok {
			qualified := *info
			qualified.Target = target
			info = &qualified
		}
		g.titles[items[i].ID] = info
	}
	c.groups[groupKey] = g
	return g.titles
}

// NeedsGroupTitles keeps path disambiguation eager, but lets a virtual
// list parse ordinary command labels only when their rows mount. A read
// action or a file tool can contribute an inline path to another title.
func NeedsGroupTitles(items []domain.Item) bool {
	for i := range items {
		item := &items[i]
		if item.Kind != "tool" || item.Presentation != "command" || len(item.CommandActions) != 0 || len(item.Files) != 0 {
			return true
		}
		switch item.Name {
		case "Read", "Edit", "Write", "MultiEdit", "NotebookEdit":
			return true
		}
	}
	return false
}
