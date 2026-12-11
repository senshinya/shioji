package conversationui

import (
	"slices"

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

type cachedToolItemTitle struct {
	sig  toolTitleItemSig
	info ToolTitleInfo
}

type cachedToolGroupTitles struct {
	sigs   []toolTitleItemSig
	titles map[string]*ToolTitleInfo
}

// ToolTitleCache caches parsed and disambiguated tool titles per session so
// animations and streaming frames do not re-parse unchanged tool groups.
type ToolTitleCache struct {
	SessionID string
	items     map[string]cachedToolItemTitle
	groups    map[string]*cachedToolGroupTitles
}

// NewToolTitleCache constructs a session-scoped ToolTitleCache.
func NewToolTitleCache(sessionID string) *ToolTitleCache {
	return &ToolTitleCache{
		SessionID: sessionID,
		items:     map[string]cachedToolItemTitle{},
		groups:    map[string]*cachedToolGroupTitles{},
	}
}

func (c *ToolTitleCache) parseItem(item domain.Item) ToolTitleInfo {
	if cached, ok := c.items[item.ID]; ok && toolTitleItemMatches(item, &cached.sig) {
		return cached.info
	}
	info := ParseToolTitle(item)
	c.items[item.ID] = cachedToolItemTitle{
		sig:  makeToolTitleItemSig(item),
		info: info,
	}
	return info
}

// DisambiguateGroup returns cached disambiguated titles for groupKey when the
// items' title-relevant fields are unchanged.
func (c *ToolTitleCache) DisambiguateGroup(groupKey string, items []domain.Item) map[string]*ToolTitleInfo {
	if cached := c.groups[groupKey]; cached != nil && len(cached.sigs) == len(items) {
		same := true
		for i := range items {
			if !toolTitleItemMatches(items[i], &cached.sigs[i]) {
				same = false
				break
			}
		}
		if same {
			return cached.titles
		}
	}
	raw := DisambiguateToolTitlesWith(items, c.parseItem)
	titles := make(map[string]*ToolTitleInfo, len(raw))
	for id, info := range raw {
		infoCopy := info
		titles[id] = &infoCopy
	}
	sigs := make([]toolTitleItemSig, len(items))
	for i, item := range items {
		if cached, ok := c.items[item.ID]; ok && toolTitleItemMatches(item, &cached.sig) {
			sigs[i] = cached.sig
		} else {
			sigs[i] = makeToolTitleItemSig(item)
		}
	}
	c.groups[groupKey] = &cachedToolGroupTitles{sigs: sigs, titles: titles}
	return titles
}
