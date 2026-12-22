package app

import (
	"shioji/internal/domain"
	"slices"
)

// Menu preferences are client presentation, scoped to stable device identity.
// They never change a harness's authoritative catalog or accepted run config.
type ModelMenuPreferences struct {
	Hidden    []string `json:"hidden,omitempty"`
	Favorites []string `json:"favorites,omitempty"`
	Order     []string `json:"order,omitempty"`
}

func (m *Model) ModelPreference(device, harness string) ModelMenuPreferences {
	return m.ModelMenus[device][harness]
}
func (m *Model) SetModelPreferences(device, harness string, p ModelMenuPreferences) {
	if m.ModelMenus == nil {
		m.ModelMenus = map[string]map[string]ModelMenuPreferences{}
	}
	if m.ModelMenus[device] == nil {
		m.ModelMenus[device] = map[string]ModelMenuPreferences{}
	}
	p.Hidden = slices.Clone(p.Hidden)
	p.Favorites = slices.Clone(p.Favorites)
	p.Order = slices.Clone(p.Order)
	m.ModelMenus[device][harness] = p
}
func (m *Model) OrderedModels(device, harness string, models []domain.Model) []domain.Model {
	return m.ModelPreference(device, harness).Ordered(models, true)
}
func (p ModelMenuPreferences) Ordered(models []domain.Model, groupFavorites bool) []domain.Model {
	out := slices.Clone(models)
	rank := func(id string) int {
		if i := slices.Index(p.Order, id); i >= 0 {
			return i
		}
		return len(p.Order)
	}
	slices.SortStableFunc(out, func(a, b domain.Model) int {
		af, bf := slices.Contains(p.Favorites, a.ID), slices.Contains(p.Favorites, b.ID)
		if groupFavorites && af != bf {
			if af {
				return -1
			}
			return 1
		}
		return rank(a.ID) - rank(b.ID)
	})
	return out
}
func (m *Model) ModelsForMenu(device, harness string, models []domain.Model) []domain.Model {
	hidden := m.ModelPreference(device, harness).Hidden
	return slices.DeleteFunc(m.OrderedModels(device, harness, models), func(model domain.Model) bool { return slices.Contains(hidden, model.ID) })
}
func (m *Model) ConnectionDeviceID(key string) string {
	if key == "local" || key == "" {
		return m.LocalDeviceID
	}
	for _, connection := range m.Connections {
		if connection.ID == key {
			return connection.DeviceID
		}
	}
	return ""
}

// ProfileModelChoices holds the initial model menu preferences for one source.
// A manual ID is independent of whether the gateway publishes a catalog.
type ProfileModelChoices struct {
	Models []domain.Model
	Hidden []string
}

func (p ProfileModelChoices) DefaultID(requested string) string {
	if requested != "" && !slices.Contains(p.Hidden, requested) {
		return requested
	}
	for _, m := range p.Models {
		if !slices.Contains(p.Hidden, m.ID) {
			return m.ID
		}
	}
	return ""
}

func (p *ProfileModelChoices) SetVisible(id string, visible bool) {
	i := slices.Index(p.Hidden, id)
	if visible && i >= 0 {
		p.Hidden = slices.Delete(p.Hidden, i, i+1)
	}
	if !visible && i < 0 && len(p.Hidden)+1 < len(p.Models) {
		p.Hidden = append(p.Hidden, id)
	}
}

func (m *Model) ApplyProfileModelChoices(device, profile string, choices ProfileModelChoices, selected string) {
	if device == "" || profile == "" || len(choices.Models) == 0 {
		return
	}
	pref := m.ModelPreference(device, profile)
	pref.Hidden = slices.DeleteFunc(slices.Clone(choices.Hidden), func(id string) bool { return id == selected })
	m.SetModelPreferences(device, profile, pref)
}

func (p *ProfileModelChoices) Refresh(models []domain.Model) {
	p.Models = models
	known := make(map[string]bool, len(models))
	for _, m := range models {
		known[m.ID] = true
	}
	p.Hidden = slices.DeleteFunc(p.Hidden, func(id string) bool { return !known[id] })
	if len(p.Hidden) == len(p.Models) {
		p.Hidden = nil
	}
}
